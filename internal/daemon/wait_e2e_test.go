package daemon

import (
	"context"
	"net/http/httptest"
	"path/filepath"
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
