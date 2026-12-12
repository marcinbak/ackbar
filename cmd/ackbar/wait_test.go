package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"ackbar/internal/mcp"
)

func TestExecuteWaitCmd_UsageAndValidationErrors(t *testing.T) {
	var out, errBuf bytes.Buffer

	if code := executeWaitCmd(context.Background(), []string{"help"}, &out, &errBuf); code != 0 {
		t.Fatalf("expected exit 0 for bare help, got %d", code)
	}
	out.Reset()
	errBuf.Reset()
	if code := executeWaitCmd(context.Background(), []string{"--help"}, &out, &errBuf); code != 0 {
		t.Fatalf("expected exit 0 for --help, got %d", code)
	}
	if !strings.Contains(out.String(), "Usage: ackbar wait") {
		t.Fatalf("expected wait usage on stdout, got %q", out.String())
	}

	cases := [][]string{
		{},
		{"--bogus-flag", "s1"},
		{"s1", "extra"},
		{"s1", "--until", "invalidstate"},
		{"s1", "--until", "help"},
		{"s1", "--until", ""},
		{"s1", "--timeout", "-1s"},
	}
	for _, args := range cases {
		out.Reset()
		errBuf.Reset()
		if code := executeWaitCmd(context.Background(), args, &out, &errBuf); code != 1 {
			t.Errorf("args %v: expected exit 1, got %d (stdout=%q stderr=%q)", args, code, out.String(), errBuf.String())
		}
	}
}

func TestExecuteWaitCmd_ExitCodesAndJSONAndHumanOutput(t *testing.T) {
	var mode atomic.Value
	mode.Store("matched")

	var lastAuth atomic.Value
	var queryHadToken atomic.Bool

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lastAuth.Store(r.Header.Get("Authorization"))
		if r.URL.Query().Get("token") != "" {
			queryHadToken.Store(true)
		}
		curMode, _ := mode.Load().(string)
		if curMode == "unauth" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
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
				_ = json.NewEncoder(w).Encode([]map[string]any{{
					"id":      "s1",
					"host":    "local",
					"state":   2,
					"blocked": map[string]any{"question": "Deploy now?"},
				}})
			case "timeout", "deleted", "cancel":
				_ = json.NewEncoder(w).Encode([]map[string]any{{"id": "s1", "host": "local", "state": 1}})
			case "not_found":
				_, _ = w.Write([]byte(`[]`))
			}
		}
	}))
	defer ts.Close()

	// 1. Matched with positional ID BEFORE flags and --json single-line output + --token
	mode.Store("matched")
	var out, errBuf bytes.Buffer
	code := executeWaitCmd(context.Background(), []string{
		"s1", "--until", "blocked", "--timeout", "2s", "--json", "--daemon", ts.URL, "--token", "tok-123",
	}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("matched --json: expected exit 0, got %d (stderr=%s)", code, errBuf.String())
	}
	trimmed := strings.TrimSuffix(out.String(), "\n")
	if strings.Contains(trimmed, "\n") {
		t.Fatalf("expected single-line JSON output, got %q", out.String())
	}
	var res mcp.WaitResult
	if err := json.Unmarshal([]byte(trimmed), &res); err != nil {
		t.Fatalf("invalid JSON output: %v (%q)", err, trimmed)
	}
	if !res.Matched || res.Reason != "matched" || res.State != "blocked" {
		t.Fatalf("unexpected WaitResult: %+v", res)
	}
	if gotAuth, _ := lastAuth.Load().(string); gotAuth != "Bearer tok-123" {
		t.Fatalf("expected Bearer tok-123 header, got %q", gotAuth)
	}
	if queryHadToken.Load() {
		t.Fatal("token must never appear in query string")
	}

	// 2. Matched with flags BEFORE positional ID and human summary output
	out.Reset()
	errBuf.Reset()
	code = executeWaitCmd(context.Background(), []string{
		"--daemon", ts.URL, "--until", "blocked", "s1",
	}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("matched human: expected exit 0, got %d", code)
	}
	if !strings.Contains(out.String(), "Matched: session s1 is blocked") || !strings.Contains(out.String(), "Question: Deploy now?") {
		t.Fatalf("unexpected human output: %q", out.String())
	}

	// 3. Timeout -> exit 2
	mode.Store("timeout")
	out.Reset()
	errBuf.Reset()
	code = executeWaitCmd(context.Background(), []string{
		"--daemon", ts.URL, "--timeout", "50ms", "--json", "s1",
	}, &out, &errBuf)
	if code != 2 {
		t.Fatalf("timeout: expected exit 2, got %d (out=%s err=%s)", code, out.String(), errBuf.String())
	}

	// 4. Not found -> exit 3
	mode.Store("not_found")
	out.Reset()
	errBuf.Reset()
	code = executeWaitCmd(context.Background(), []string{
		"--daemon", ts.URL, "missing",
	}, &out, &errBuf)
	if code != 3 {
		t.Fatalf("not_found: expected exit 3, got %d (out=%s err=%s)", code, out.String(), errBuf.String())
	}

	// 5. Deleted -> exit 4
	mode.Store("deleted")
	out.Reset()
	errBuf.Reset()
	code = executeWaitCmd(context.Background(), []string{
		"--daemon", ts.URL, "--until", "idle", "s1",
	}, &out, &errBuf)
	if code != 4 {
		t.Fatalf("deleted: expected exit 4, got %d (out=%s err=%s)", code, out.String(), errBuf.String())
	}

	// 6. Canceled -> exit 130
	mode.Store("cancel")
	out.Reset()
	errBuf.Reset()
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(40 * time.Millisecond)
		cancel()
	}()
	code = executeWaitCmd(ctx, []string{
		"--daemon", ts.URL, "--timeout", "5s", "s1",
	}, &out, &errBuf)
	if code != 130 {
		t.Fatalf("canceled: expected exit 130, got %d (out=%s err=%s)", code, out.String(), errBuf.String())
	}

	// 7. Auth error -> exit 1 and no token leakage
	mode.Store("unauth")
	out.Reset()
	errBuf.Reset()
	code = executeWaitCmd(context.Background(), []string{
		"--daemon", ts.URL, "--token", "secret-cli-tok", "s1",
	}, &out, &errBuf)
	if code != 1 {
		t.Fatalf("unauth: expected exit 1, got %d", code)
	}
	if strings.Contains(errBuf.String(), "secret-cli-tok") {
		t.Fatalf("token leaked in CLI stderr: %s", errBuf.String())
	}

	// 8. --token help passes "help" as token rather than printing usage
	mode.Store("matched")
	out.Reset()
	errBuf.Reset()
	code = executeWaitCmd(context.Background(), []string{
		"s1", "--daemon", ts.URL, "--until", "blocked", "--token", "help",
	}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("--token help: expected exit 0, got %d (out=%q err=%q)", code, out.String(), errBuf.String())
	}
	if gotAuth, _ := lastAuth.Load().(string); gotAuth != "Bearer help" {
		t.Fatalf("expected Bearer help header, got %q", gotAuth)
	}

	// 9. --timeout 0 disables timeout and blocks until match or cancel
	out.Reset()
	errBuf.Reset()
	code = executeWaitCmd(context.Background(), []string{
		"s1", "--daemon", ts.URL, "--until", "blocked", "--timeout", "0",
	}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("--timeout 0 match: expected exit 0, got %d (err=%s)", code, errBuf.String())
	}

	mode.Store("cancel")
	out.Reset()
	errBuf.Reset()
	ctxNoTimeout, cancelNoTimeout := context.WithCancel(context.Background())
	go func() {
		time.Sleep(40 * time.Millisecond)
		cancelNoTimeout()
	}()
	code = executeWaitCmd(ctxNoTimeout, []string{
		"s1", "--daemon", ts.URL, "--timeout", "0",
	}, &out, &errBuf)
	if code != 130 {
		t.Fatalf("--timeout 0 cancel: expected exit 130, got %d", code)
	}
}
