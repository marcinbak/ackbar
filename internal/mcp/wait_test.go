package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestParseWaitStates(t *testing.T) {
	def, err := ParseWaitStates(nil)
	if err != nil {
		t.Fatalf("ParseWaitStates(nil): %v", err)
	}
	if strings.Join(def, ",") != "blocked,idle,done,error" {
		t.Fatalf("unexpected default wait states: %v", def)
	}

	got, err := ParseWaitStates([]string{" BLOCKED, idle ", "done", "IDLE", "Error"})
	if err != nil {
		t.Fatalf("ParseWaitStates valid: %v", err)
	}
	if strings.Join(got, ",") != "blocked,idle,done,error" {
		t.Fatalf("unexpected parsed wait states: %v", got)
	}

	allValid, err := ParseWaitStates([]string{"working,blocked,idle,done,ended,failed,error,deleted"})
	if err != nil {
		t.Fatalf("ParseWaitStates allValid: %v", err)
	}
	if len(allValid) != 8 {
		t.Fatalf("expected 8 unique valid states, got %d: %v", len(allValid), allValid)
	}

	if _, err := ParseWaitStates([]string{""}); err == nil {
		t.Fatal("expected error for empty wait state slice")
	}
	if _, err := ParseWaitStates([]string{"bogus"}); err == nil {
		t.Fatal("expected error for invalid wait state")
	}
}

func TestWaitForSession_ImmediateMatchVariants(t *testing.T) {
	cases := []struct {
		name     string
		session  map[string]any
		until    []string
		targetID string
		wantHost string
	}{
		{
			name: "numeric blocked",
			session: map[string]any{
				"id":      "claude-code:local:s1",
				"host":    "local",
				"agent":   "claude-code",
				"state":   2,
				"blocked": map[string]any{"kind": "question", "question": "Proceed?"},
			},
			until:    []string{"blocked"},
			targetID: "claude-code:local:s1",
		},
		{
			name: "string idle via native uuid alias",
			session: map[string]any{
				"id":        "codex:local:12345678-1234-4234-8234-1234567890ab",
				"native_id": "12345678-1234-4234-8234-1234567890ab",
				"host":      "local",
				"state":     "idle",
			},
			until:    []string{"idle"},
			targetID: "12345678-1234-4234-8234-1234567890ab",
		},
		{
			name: "done via is_done true while state idle",
			session: map[string]any{
				"id":      "s-done",
				"host":    "local",
				"state":   3,
				"is_done": true,
			},
			until:    []string{"done"},
			targetID: "s-done",
		},
		{
			name: "done via ended state",
			session: map[string]any{
				"id":    "s-ended",
				"host":  "local",
				"state": 4,
			},
			until:    []string{"done"},
			targetID: "s-ended",
		},
		{
			name: "error alias matches failed numeric state 5",
			session: map[string]any{
				"id":    "s-failed",
				"host":  "local",
				"state": 5,
			},
			until:    []string{"error"},
			targetID: "s-failed",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var sseOpened atomic.Bool
			var snapshotCalls atomic.Int32

			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/v1/events":
					if !r.URL.Query().Has("include_archived") || !r.URL.Query().Has("include_done") {
						t.Errorf("SSE missing archive/done query params: %s", r.URL.RawQuery)
					}
					sseOpened.Store(true)
					w.Header().Set("Content-Type", "text/event-stream")
					w.WriteHeader(http.StatusOK)
					if f, ok := w.(http.Flusher); ok {
						f.Flush()
					}
					<-r.Context().Done()
				case "/v1/sessions":
					if !sseOpened.Load() {
						t.Errorf("snapshot queried before SSE opened")
					}
					snapshotCalls.Add(1)
					w.Header().Set("Content-Type", "application/json")
					_ = json.NewEncoder(w).Encode([]map[string]any{tc.session})
				default:
					http.NotFound(w, r)
				}
			}))
			defer ts.Close()

			client := &DaemonClient{BaseURL: ts.URL, HTTPClient: ts.Client()}
			res, err := WaitForSession(context.Background(), client, WaitOptions{
				SessionID: tc.targetID,
				Until:     tc.until,
				Timeout:   2 * time.Second,
			})
			if err != nil {
				t.Fatalf("WaitForSession error: %v", err)
			}
			if !res.Matched || res.Reason != "matched" {
				t.Fatalf("expected matched result, got %+v", res)
			}
			if snapshotCalls.Load() != 1 {
				t.Fatalf("expected 1 snapshot call, got %d", snapshotCalls.Load())
			}
		})
	}
}

func TestWaitForSession_LiveSSEAndRaceWindowAndNoiseFiltering(t *testing.T) {
	var sseReady = make(chan struct{})
	var snapshotDone = make(chan struct{})
	var sseCount atomic.Int32

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/events":
			n := sseCount.Add(1)
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			f := w.(http.Flusher)
			f.Flush()
			if n == 1 {
				close(sseReady)
			}
			// Emit transition inside snapshot window so SSE catches it even if snapshot returns stale working state.
			<-snapshotDone
			_, _ = fmt.Fprintf(w, ": keepalive\n\n")
			_, _ = fmt.Fprintf(w, "event: notes_changed\ndata: {\"id\":\"n1\"}\n\n")
			_, _ = fmt.Fprintf(w, "event: workspaces_updated\ndata: {\"id\":\"w1\"}\n\n")
			_, _ = fmt.Fprintf(w, "data: {\"id\":\"other-session\",\"state\":3}\n\n")
			_, _ = fmt.Fprintf(w, "data: {\"id\":\"claude-code:local:s-live\",\"state\":2,\"blocked\":{\"kind\":\"question\",\"question\":\"Ship it?\"}}\n\n")
			f.Flush()
			<-r.Context().Done()
		case "/v1/sessions":
			<-sseReady
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"id": "claude-code:local:s-live", "host": "local", "state": 1, "activity": "Working"},
			})
			close(snapshotDone)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	// Ensure unary HTTPClient.Timeout smaller than wait duration does not abort streaming SSE.
	client := &DaemonClient{
		BaseURL:    ts.URL,
		HTTPClient: &http.Client{Timeout: 40 * time.Millisecond},
	}

	res, err := WaitForSession(context.Background(), client, WaitOptions{
		SessionID: "claude-code:local:s-live",
		Until:     []string{"blocked"},
		Timeout:   3 * time.Second,
	})
	if err != nil {
		t.Fatalf("WaitForSession error: %v", err)
	}
	if !res.Matched || res.Reason != "matched" || res.State != "blocked" {
		t.Fatalf("expected blocked match, got %+v", res)
	}
	if res.Blocked == nil || res.Blocked["question"] != "Ship it?" {
		t.Fatalf("expected blocked payload preserved, got %+v", res.Blocked)
	}
}

func TestWaitForSession_RaceWindowBufferedDuringSnapshot(t *testing.T) {
	sseSubscribed := make(chan struct{})
	sseBuffered := make(chan struct{})

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/events":
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			f := w.(http.Flusher)
			f.Flush()
			close(sseSubscribed)
			// Push the transition event onto SSE BEFORE the snapshot handler writes its stale response.
			_, _ = fmt.Fprintf(w, "data: {\"id\":\"s-race\",\"state\":3}\n\n")
			f.Flush()
			close(sseBuffered)
			<-r.Context().Done()
		case "/v1/sessions":
			<-sseSubscribed
			<-sseBuffered
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"id": "s-race", "host": "local", "state": 1},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	res, err := WaitForSession(context.Background(), &DaemonClient{BaseURL: ts.URL}, WaitOptions{
		SessionID: "s-race",
		Until:     []string{"idle"},
		Timeout:   2 * time.Second,
	})
	if err != nil {
		t.Fatalf("WaitForSession: %v", err)
	}
	if !res.Matched || res.Reason != "matched" || res.State != "idle" {
		t.Fatalf("expected race transition matched via SSE buffer, got %+v", res)
	}
}

func TestWaitForSession_SSEDropAndReconnectRecovery(t *testing.T) {
	var eventAttempts atomic.Int32
	var snapshotCalls atomic.Int32

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/events":
			attempt := eventAttempts.Add(1)
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			f := w.(http.Flusher)
			f.Flush()
			if attempt == 1 {
				// Drop first SSE stream unexpectedly after a brief moment.
				time.Sleep(25 * time.Millisecond)
				return
			}
			// Second stream delivers target transition.
			time.Sleep(20 * time.Millisecond)
			_, _ = fmt.Fprintf(w, "data: {\"id\":\"s-reconn\",\"state\":3}\n\n")
			f.Flush()
			<-r.Context().Done()
		case "/v1/sessions":
			snapshotCalls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"id": "s-reconn", "host": "local", "state": 1},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	res, err := WaitForSession(context.Background(), &DaemonClient{BaseURL: ts.URL}, WaitOptions{
		SessionID: "s-reconn",
		Until:     []string{"idle"},
		Timeout:   3 * time.Second,
	})
	if err != nil {
		t.Fatalf("WaitForSession reconnect failed: %v", err)
	}
	if !res.Matched || res.Reason != "matched" || res.State != "idle" {
		t.Fatalf("unexpected result after reconnect: %+v", res)
	}
	if eventAttempts.Load() < 2 {
		t.Fatalf("expected >= 2 SSE attempts, got %d", eventAttempts.Load())
	}
	if snapshotCalls.Load() < 2 {
		t.Fatalf("expected snapshot re-check on reconnect (>=2), got %d", snapshotCalls.Load())
	}
}

func TestWaitForSession_DeletedAbortVsTarget(t *testing.T) {
	makeServer := func() *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/v1/events":
				w.Header().Set("Content-Type", "text/event-stream")
				w.WriteHeader(http.StatusOK)
				f := w.(http.Flusher)
				f.Flush()
				time.Sleep(20 * time.Millisecond)
				_, _ = fmt.Fprintf(w, "data: {\"id\":\"s-del\",\"state\":1,\"deleted\":true}\n\n")
				f.Flush()
				<-r.Context().Done()
			case "/v1/sessions":
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode([]map[string]any{
					{"id": "s-del", "host": "local", "state": 1},
				})
			}
		}))
	}

	ts1 := makeServer()
	defer ts1.Close()

	resAbort, err := WaitForSession(context.Background(), &DaemonClient{BaseURL: ts1.URL}, WaitOptions{
		SessionID: "s-del",
		Until:     []string{"idle", "done"},
		Timeout:   2 * time.Second,
	})
	if err != nil {
		t.Fatalf("deleted abort err: %v", err)
	}
	if resAbort.Matched || resAbort.Reason != "deleted" || !resAbort.Deleted {
		t.Fatalf("expected Matched=false Reason=deleted, got %+v", resAbort)
	}

	ts2 := makeServer()
	defer ts2.Close()

	resTarget, err := WaitForSession(context.Background(), &DaemonClient{BaseURL: ts2.URL}, WaitOptions{
		SessionID: "s-del",
		Until:     []string{"deleted"},
		Timeout:   2 * time.Second,
	})
	if err != nil {
		t.Fatalf("deleted target err: %v", err)
	}
	if !resTarget.Matched || resTarget.Reason != "matched" || !resTarget.Deleted {
		t.Fatalf("expected Matched=true Reason=matched when deleted is targeted, got %+v", resTarget)
	}
}

func TestWaitForSession_NotFoundTimeoutCancelAndAuth(t *testing.T) {
	t.Run("not_found", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/v1/events":
				w.Header().Set("Content-Type", "text/event-stream")
				w.WriteHeader(http.StatusOK)
				if f, ok := w.(http.Flusher); ok {
					f.Flush()
				}
				<-r.Context().Done()
			case "/v1/sessions":
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`[]`))
			}
		}))
		defer ts.Close()

		res, err := WaitForSession(context.Background(), &DaemonClient{BaseURL: ts.URL}, WaitOptions{
			SessionID: "missing-id",
			Timeout:   2 * time.Second,
		})
		if err != nil {
			t.Fatalf("unexpected error for not_found: %v", err)
		}
		if res.Matched || res.Reason != "not_found" {
			t.Fatalf("expected Reason=not_found, got %+v", res)
		}
	})

	t.Run("timeout", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/v1/events":
				w.Header().Set("Content-Type", "text/event-stream")
				w.WriteHeader(http.StatusOK)
				if f, ok := w.(http.Flusher); ok {
					f.Flush()
				}
				<-r.Context().Done()
			case "/v1/sessions":
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode([]map[string]any{
					{"id": "s-slow", "host": "local", "state": 1},
				})
			}
		}))
		defer ts.Close()

		res, err := WaitForSession(context.Background(), &DaemonClient{BaseURL: ts.URL}, WaitOptions{
			SessionID: "s-slow",
			Until:     []string{"idle"},
			Timeout:   60 * time.Millisecond,
		})
		if err != nil {
			t.Fatalf("unexpected error on timeout: %v", err)
		}
		if res.Matched || res.Reason != "timeout" {
			t.Fatalf("expected timeout result, got %+v", res)
		}
	})

	t.Run("context cancel", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/v1/events":
				w.Header().Set("Content-Type", "text/event-stream")
				w.WriteHeader(http.StatusOK)
				if f, ok := w.(http.Flusher); ok {
					f.Flush()
				}
				<-r.Context().Done()
			case "/v1/sessions":
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode([]map[string]any{
					{"id": "s-cancel", "host": "local", "state": 1},
				})
			}
		}))
		defer ts.Close()

		ctx, cancel := context.WithCancel(context.Background())
		go func() {
			time.Sleep(40 * time.Millisecond)
			cancel()
		}()

		res, err := WaitForSession(ctx, &DaemonClient{BaseURL: ts.URL}, WaitOptions{
			SessionID: "s-cancel",
			Until:     []string{"idle"},
			Timeout:   5 * time.Second,
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got err=%v res=%+v", err, res)
		}
	})

	t.Run("auth header no query leak and no secret in error", func(t *testing.T) {
		const secret = "super-secret-bearer-token-xyz"
		var mu sync.Mutex
		var seenAuth []string
		var seenQueryToken bool

		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			seenAuth = append(seenAuth, r.Header.Get("Authorization"))
			if r.URL.Query().Get("token") != "" {
				seenQueryToken = true
			}
			mu.Unlock()
			http.Error(w, "unauthorized for "+secret, http.StatusUnauthorized)
		}))
		defer ts.Close()

		_, err := WaitForSession(context.Background(), &DaemonClient{BaseURL: ts.URL, Token: secret}, WaitOptions{
			SessionID: "s1",
			Timeout:   time.Second,
		})
		if err == nil {
			t.Fatal("expected auth error")
		}
		if strings.Contains(err.Error(), secret) {
			t.Fatalf("token leaked in error message: %v", err)
		}
		if seenQueryToken {
			t.Fatal("token must never be sent in query string")
		}
		if len(seenAuth) == 0 || seenAuth[0] != "Bearer "+secret {
			t.Fatalf("expected Bearer authorization header, got %v", seenAuth)
		}
	})
}

func TestWaitForSession_RemoteHostPollingFallback(t *testing.T) {
	var polls atomic.Int32
	var sseOpen atomic.Bool

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/events":
			sseOpen.Store(true)
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			<-r.Context().Done()
		case "/v1/version":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"version":      "20261212.02",
				"host":         "macmini",
				"display_name": "Mac Mini",
			})
		case "/v1/sessions":
			n := polls.Add(1)
			state := 1
			if n >= 3 {
				state = 3
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"id": "claude-code:legion:r1", "host": "legion", "state": state},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	res, err := WaitForSession(context.Background(), &DaemonClient{BaseURL: ts.URL}, WaitOptions{
		SessionID:    "claude-code:legion:r1",
		Until:        []string{"idle"},
		Timeout:      2 * time.Second,
		PollInterval: 15 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("remote polling WaitForSession failed: %v", err)
	}
	if !sseOpen.Load() {
		t.Fatal("expected SSE to open prior to snapshot")
	}
	if !res.Matched || res.Reason != "matched" || res.Host != "legion" {
		t.Fatalf("expected remote host match, got %+v", res)
	}
	if polls.Load() < 3 {
		t.Fatalf("expected >= 3 snapshot polls, got %d", polls.Load())
	}
}

func TestExecuteWaitForSessionTool(t *testing.T) {
	var mode atomic.Value
	mode.Store("matched")
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		curMode, _ := mode.Load().(string)
		switch r.URL.Path {
		case "/v1/events":
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			f := w.(http.Flusher)
			f.Flush()
			if curMode == "deleted" {
				time.Sleep(15 * time.Millisecond)
				_, _ = fmt.Fprintf(w, "data: {\"id\":\"s1\",\"state\":1,\"deleted\":true}\n\n")
				f.Flush()
			}
			<-r.Context().Done()
		case "/v1/sessions":
			w.Header().Set("Content-Type", "application/json")
			switch curMode {
			case "matched":
				_ = json.NewEncoder(w).Encode([]map[string]any{{"id": "s1", "host": "local", "state": 3}})
			case "timeout", "deleted":
				_ = json.NewEncoder(w).Encode([]map[string]any{{"id": "s1", "host": "local", "state": 1}})
			case "not_found":
				_, _ = w.Write([]byte(`[]`))
			}
		}
	}))
	defer ts.Close()

	client := &DaemonClient{BaseURL: ts.URL}

	// 1. Invalid inputs -> IsError: true
	for _, args := range []map[string]any{
		{},
		{"session_id": "s1", "until": "badstate"},
		{"session_id": "s1", "until": []any{123}},
		{"session_id": "s1", "timeout_seconds": 0},
		{"session_id": "s1", "timeout_seconds": -5},
		{"session_id": "s1", "timeout_seconds": "nope"},
	} {
		res, err := ExecuteTool(context.Background(), client, "wait_for_session", args)
		if err != nil {
			t.Fatalf("ExecuteTool unexpected err: %v", err)
		}
		if !res.IsError {
			t.Fatalf("expected IsError=true for invalid args %v", args)
		}
	}

	// 2. Matched with comma-separated until and >3600 timeout_seconds clamped cleanly
	mode.Store("matched")
	res, err := ExecuteTool(context.Background(), client, "wait_for_session", map[string]any{
		"session_id":      "s1",
		"until":           "blocked, idle",
		"timeout_seconds": 9999,
	})
	if err != nil {
		t.Fatalf("ExecuteTool matched err: %v", err)
	}
	if res.IsError {
		t.Fatalf("expected IsError=false on match, got %s", res.Content[0].Text)
	}
	var parsed WaitResult
	if err := json.Unmarshal([]byte(res.Content[0].Text), &parsed); err != nil {
		t.Fatalf("unmarshal WaitResult: %v", err)
	}
	if !parsed.Matched || parsed.Reason != "matched" {
		t.Fatalf("unexpected WaitResult: %+v", parsed)
	}

	// 3. Timeout -> IsError: false
	mode.Store("timeout")
	res, err = ExecuteTool(context.Background(), client, "wait_for_session", map[string]any{
		"session_id":      "s1",
		"until":           []string{"idle"},
		"timeout_seconds": 0.04,
	})
	if err != nil || res.IsError {
		t.Fatalf("expected IsError=false on timeout, got err=%v res=%+v", err, res)
	}
	if err := json.Unmarshal([]byte(res.Content[0].Text), &parsed); err != nil || parsed.Reason != "timeout" {
		t.Fatalf("expected timeout WaitResult, got err=%v res=%s", err, res.Content[0].Text)
	}

	// 4. Deleted abort -> IsError: false
	mode.Store("deleted")
	res, err = ExecuteTool(context.Background(), client, "wait_for_session", map[string]any{
		"session_id":      "s1",
		"timeout_seconds": 2,
	})
	if err != nil || res.IsError {
		t.Fatalf("expected IsError=false on deleted, got err=%v res=%+v", err, res)
	}
	if err := json.Unmarshal([]byte(res.Content[0].Text), &parsed); err != nil || parsed.Reason != "deleted" {
		t.Fatalf("expected deleted WaitResult, got err=%v res=%s", err, res.Content[0].Text)
	}

	// 5. Not found -> IsError: true with WaitResult JSON
	mode.Store("not_found")
	res, err = ExecuteTool(context.Background(), client, "wait_for_session", map[string]any{
		"session_id": "missing",
	})
	if err != nil || !res.IsError {
		t.Fatalf("expected IsError=true on not_found, got err=%v res=%+v", err, res)
	}
	if err := json.Unmarshal([]byte(res.Content[0].Text), &parsed); err != nil || parsed.Reason != "not_found" {
		t.Fatalf("expected not_found WaitResult JSON, got err=%v res=%s", err, res.Content[0].Text)
	}
}
