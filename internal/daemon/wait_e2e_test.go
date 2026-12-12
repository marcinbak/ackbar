package daemon

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"ackbar/internal/mcp"
)

func TestWaitForSession_RealDaemonSSEAndBroadcast(t *testing.T) {
	const tok = "daemon-e2e-wait-token"
	t.Setenv("ACKBAR_TOKEN", tok)

	db, err := InitDB(filepath.Join(t.TempDir(), "wait-e2e.db"))
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	defer db.Close()

	srv := NewServer(db)
	srv.SetToken(tok)

	ts := httptest.NewServer(srv.Mux())
	defer ts.Close()

	sess := &Session{
		ID:       "claude-code:local:e2e-wait-1",
		NativeID: "e2e-wait-1",
		Agent:    "claude-code",
		Host:     srv.HostName(),
		State:    StateWorking,
		Activity: "Running tests",
	}
	if err := db.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}

	client := &mcp.DaemonClient{
		BaseURL: ts.URL,
		Token:   tok,
	}

	type waitOut struct {
		res *mcp.WaitResult
		err error
	}
	ch := make(chan waitOut, 1)
	go func() {
		res, err := mcp.WaitForSession(context.Background(), client, mcp.WaitOptions{
			SessionID: "e2e-wait-1",
			Until:     []string{"idle", "blocked"},
			Timeout:   3 * time.Second,
		})
		ch <- waitOut{res: res, err: err}
	}()

	time.Sleep(80 * time.Millisecond)

	updated := *sess
	updated.State = StateIdle
	updated.Activity = "Completed"
	if err := db.SaveSession(&updated); err != nil {
		t.Fatalf("SaveSession updated: %v", err)
	}
	srv.BroadcastSession(&updated)

	out := <-ch
	if out.err != nil {
		t.Fatalf("WaitForSession failed: %v", out.err)
	}
	if !out.res.Matched || out.res.Reason != "matched" || out.res.State != "idle" {
		t.Fatalf("expected matched idle result, got %+v", out.res)
	}
	if out.res.SessionID != sess.ID {
		t.Fatalf("expected resolved SessionID %q, got %q", sess.ID, out.res.SessionID)
	}
}

func TestWaitForSession_InitialFalseSuppressesStaleIdleFrame(t *testing.T) {
	db, err := InitDB(filepath.Join(t.TempDir(), "wait-initial-false.db"))
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	defer db.Close()

	srv := NewServer(db)
	srv.SetToken("")

	sess := &Session{
		ID:       "claude-code:local:e2e-stale-1",
		NativeID: "e2e-stale-1",
		Agent:    "claude-code",
		Host:     srv.HostName(),
		State:    StateIdle,
		Activity: "Waiting for next turn",
	}
	if err := db.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}

	mux := srv.Mux()
	// Verify default /v1/events still sends initial session frames for existing clients.
	reqDefault, cancelDefault := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancelDefault()
	tsDefault := httptest.NewServer(mux)
	defer tsDefault.Close()

	httpReq, _ := http.NewRequestWithContext(reqDefault, http.MethodGet, tsDefault.URL+"/v1/events", nil)
	respDef, err := tsDefault.Client().Do(httpReq)
	if err != nil {
		t.Fatalf("GET /v1/events default: %v", err)
	}
	sc := bufio.NewScanner(respDef.Body)
	foundInitialData := false
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "data:") && strings.Contains(line, sess.ID) {
			foundInitialData = true
			break
		}
	}
	_ = respDef.Body.Close()
	if !foundInitialData {
		t.Fatal("expected default /v1/events to emit initial session snapshot frames")
	}

	// Simulate an idle -> working transition occurring between SSE subscribe and snapshot fetch.
	var transitioned atomic.Bool
	var readyToFinish atomic.Bool
	wrapped := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/sessions" && !transitioned.Swap(true) {
			working := *sess
			working.State = StateWorking
			working.Activity = "Started new turn"
			if err := db.SaveSession(&working); err != nil {
				t.Errorf("SaveSession working: %v", err)
			}
		}
		mux.ServeHTTP(w, r)
	})
	ts := httptest.NewServer(wrapped)
	defer ts.Close()

	client := &mcp.DaemonClient{BaseURL: ts.URL}
	type waitOut struct {
		res *mcp.WaitResult
		err error
	}
	ch := make(chan waitOut, 1)
	go func() {
		res, err := mcp.WaitForSession(context.Background(), client, mcp.WaitOptions{
			SessionID: sess.ID,
			Until:     []string{"idle"},
			Timeout:   3 * time.Second,
		})
		ch <- waitOut{res: res, err: err}
	}()

	// Wait longer than SSE/snapshot setup; WaitForSession must NOT falsely match stale idle.
	select {
	case premature := <-ch:
		t.Fatalf("WaitForSession falsely matched stale initial idle state: %+v", premature)
	case <-time.After(100 * time.Millisecond):
	}

	readyToFinish.Store(true)
	doneSess := *sess
	doneSess.State = StateIdle
	doneSess.Activity = "Finished new turn"
	if err := db.SaveSession(&doneSess); err != nil {
		t.Fatalf("SaveSession finished: %v", err)
	}
	srv.BroadcastSession(&doneSess)

	out := <-ch
	if out.err != nil {
		t.Fatalf("WaitForSession failed: %v", out.err)
	}
	if !out.res.Matched || out.res.Reason != "matched" || out.res.State != "idle" || !readyToFinish.Load() {
		t.Fatalf("expected live idle transition match after broadcast, got %+v", out.res)
	}
}
