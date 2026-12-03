package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ackbar/internal/agents"
	"ackbar/internal/tmux"
)

func setupTestServer(t *testing.T) (*Server, *DB) {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "server_test.db")
	db, err := InitDB(dbPath)
	if err != nil {
		t.Fatalf("InitDB failed: %v", err)
	}

	srv, err := NewServerWithPlugins(db, agents.DefaultPlugins()...)
	if err != nil {
		t.Fatalf("NewServerWithPlugins failed: %v", err)
	}
	srv.restartDaemonFn = func() {}
	srv.shutdownExitFn = func(int) {}
	srv.RegisterProvider(&MockProvider{})
	t.Cleanup(func() {
		if srv.headless != nil {
			srv.headless.ShutdownAllWorkers(2 * time.Second)
		}
	})
	return srv, db
}

func TestServer_SpawnHeadlessSession(t *testing.T) {
	srv, db := setupTestServer(t)

	payload := map[string]string{
		"agent":       "claude-code",
		"cwd":         "/tmp",
		"name":        "My Headless Task",
		"engine_type": EngineHeadless,
	}
	body, _ := json.Marshal(payload)

	req := httptest.NewRequest(http.MethodPost, "/v1/sessions/spawn", bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()

	srv.Mux().ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK, got %d: %s", w.Code, w.Body.String())
	}

	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("Failed to parse response: %v", err)
	}

	if resp["status"] != "spawned" || resp["engine_type"] != EngineHeadless {
		t.Errorf("Unexpected response: %+v", resp)
	}

	sessionID, _ := resp["session_id"].(string)
	fullID := "claude-code:local:" + sessionID

	sess, err := db.GetSession(fullID)
	if err != nil || sess == nil {
		t.Fatalf("Expected session in db, err: %v", err)
	}

	if sess.EngineType != EngineHeadless {
		t.Errorf("Expected EngineType == 'headless', got: %s", sess.EngineType)
	}
	if sess.CustomTitle != "My Headless Task" {
		t.Errorf("Expected CustomTitle == 'My Headless Task', got: %s", sess.CustomTitle)
	}
	if sess.State != StateIdle {
		t.Errorf("Expected State == StateIdle, got: %v", sess.State)
	}
}

func TestServer_PromptAndChatStream(t *testing.T) {
	srv, db := setupTestServer(t)

	sess := &Session{
		ID:          "claude-code:local:uuid-test-prompt",
		Agent:       "claude-code",
		Host:        "local",
		NativeID:    "uuid-test-prompt",
		Cwd:         "/tmp",
		State:       StateIdle,
		EngineType:  EngineHeadless,
		StartedAt:   time.Now(),
		LastEventAt: time.Now(),
	}
	_ = db.SaveSession(sess)

	// Test chat stream connection
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	streamReq := httptest.NewRequest(http.MethodGet, "/v1/sessions/chat/stream?session_id="+sess.ID, nil).WithContext(ctx)
	streamRecorder := httptest.NewRecorder()

	doneCh := make(chan bool)
	go func() {
		srv.Mux().ServeHTTP(streamRecorder, streamReq)
		doneCh <- true
	}()

	// Wait a moment for connection
	time.Sleep(50 * time.Millisecond)

	// Emit a mock event via headless runner
	srv.headless.Emit(sess.ID, ChatStreamEvent{
		SessionID: sess.ID,
		Type:      "text_delta",
		Text:      "Streaming test chunk",
	})

	time.Sleep(50 * time.Millisecond)
	cancel() // Close stream

	select {
	case <-doneCh:
	case <-time.After(1 * time.Second):
		t.Fatalf("Stream did not close after context cancel")
	}

	bodyStr := streamRecorder.Body.String()
	if !strings.Contains(bodyStr, "connected") {
		t.Errorf("Expected stream to contain initial connected event, got: %s", bodyStr)
	}
	if !strings.Contains(bodyStr, "Streaming test chunk") {
		t.Errorf("Expected stream to contain emitted chunk, got: %s", bodyStr)
	}
}

func TestServer_CancelTurn(t *testing.T) {
	srv, db := setupTestServer(t)

	sess := &Session{
		ID:          "claude-code:local:uuid-test-cancel",
		Agent:       "claude-code",
		Host:        "local",
		NativeID:    "uuid-test-cancel",
		Cwd:         "/tmp",
		State:       StateWorking,
		EngineType:  EngineHeadless,
		StartedAt:   time.Now(),
		LastEventAt: time.Now(),
	}
	_ = db.SaveSession(sess)

	payload := map[string]string{
		"session_id": sess.ID,
	}
	body, _ := json.Marshal(payload)

	req := httptest.NewRequest(http.MethodPost, "/v1/sessions/cancel", bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()

	srv.Mux().ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK, got %d: %s", w.Code, w.Body.String())
	}

	var resp map[string]string
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	if resp["status"] != "cancelled" {
		t.Errorf("Expected status == 'cancelled', got: %s", resp["status"])
	}

	updated, _ := db.GetSession(sess.ID)
	if updated.State != StateIdle {
		t.Errorf("Expected session to be reset to StateIdle, got: %v", updated.State)
	}
}

func TestServer_TakeWheel(t *testing.T) {
	srv, db := setupTestServer(t)

	sess := &Session{
		ID:          "claude-code:local:uuid-test-takewheel",
		Agent:       "claude-code",
		Host:        "local",
		NativeID:    "uuid-test-takewheel",
		Cwd:         t.TempDir(),
		State:       StateIdle,
		EngineType:  EngineHeadless,
		StartedAt:   time.Now(),
		LastEventAt: time.Now(),
	}
	_ = db.SaveSession(sess)

	payload := map[string]string{
		"session_id": sess.ID,
	}
	body, _ := json.Marshal(payload)

	req := httptest.NewRequest(http.MethodPost, "/v1/sessions/take-wheel", bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()

	srv.Mux().ServeHTTP(w, req)

	if w.Code == http.StatusOK {
		var resp map[string]string
		_ = json.Unmarshal(w.Body.Bytes(), &resp)
		if resp["status"] != "ok" {
			t.Errorf("Expected status == 'ok', got: %s", resp["status"])
		}

		updated, _ := db.GetSession(sess.ID)
		if updated.EngineType != EngineTmux {
			t.Errorf("Expected EngineType to be updated to tmux, got: %s", updated.EngineType)
		}
		if updated.TmuxName == "" {
			t.Errorf("Expected TmuxName to be set")
		}
		_ = tmux.Kill(context.Background(), updated.TmuxName)
	}
}

func TestServer_TakeWheel_AliasResolution(t *testing.T) {
	srv, db := setupTestServer(t)

	sess := &Session{
		ID:          "claude-code:macbook:uuid-alias-test",
		Agent:       "claude-code",
		Host:        "macbook",
		NativeID:    "uuid-alias-test",
		Cwd:         t.TempDir(),
		State:       StateIdle,
		EngineType:  EngineHeadless,
		StartedAt:   time.Now(),
		LastEventAt: time.Now(),
	}
	_ = db.SaveSession(sess)

	// Call take-wheel using "local" host alias instead of "macbook"
	payload := map[string]string{
		"session_id": "claude-code:local:uuid-alias-test",
	}
	body, _ := json.Marshal(payload)

	req := httptest.NewRequest(http.MethodPost, "/v1/sessions/take-wheel", bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()

	srv.Mux().ServeHTTP(w, req)
	defer func() {
		_ = tmux.Kill(context.Background(), "ackbar-claude-code-uuid-alias-test")
	}()

	// In test environment without real tmux, it should not fail with 404
	if w.Code == http.StatusNotFound {
		t.Fatalf("Expected session to be found via alias resolution, got 404: %s", w.Body.String())
	}
}

func TestServer_TakeWheel_Idempotent(t *testing.T) {
	srv, db := setupTestServer(t)

	sess := &Session{
		ID:          "claude-code:macbook:uuid-idempotent-test",
		Agent:       "claude-code",
		Host:        "macbook",
		NativeID:    "uuid-idempotent-test",
		Cwd:         t.TempDir(),
		State:       StateIdle,
		EngineType:  EngineTmux,
		TmuxName:    "ackbar-claude-code-uuid-idempotent-test",
		StartedAt:   time.Now(),
		LastEventAt: time.Now(),
	}
	_ = db.SaveSession(sess)

	payload := map[string]string{
		"session_id": sess.ID,
	}
	body, _ := json.Marshal(payload)

	req := httptest.NewRequest(http.MethodPost, "/v1/sessions/take-wheel", bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()

	srv.Mux().ServeHTTP(w, req)
	defer func() {
		_ = tmux.Kill(context.Background(), "ackbar-claude-code-uuid-idempotent-test")
	}()

	// In test environment without tmux running, it tries to spawn or reuse
	// It should never 404 or panic
	if w.Code == http.StatusNotFound {
		t.Fatalf("Expected session to be found, got 404")
	}
}

func TestServer_TakeWheel_CancelsActiveTurn(t *testing.T) {
	srv, db := setupTestServer(t)

	sess := &Session{
		ID:          "claude-code:local:uuid-cancel-takewheel",
		Agent:       "claude-code",
		Host:        "local",
		NativeID:    "uuid-cancel-takewheel",
		Cwd:         t.TempDir(),
		State:       StateWorking,
		EngineType:  EngineHeadless,
		StartedAt:   time.Now(),
		LastEventAt: time.Now(),
	}
	_ = db.SaveSession(sess)

	// Simulate an active headless turn
	srv.headless.mu.Lock()
	srv.headless.processes[sess.ID] = nil
	srv.headless.mu.Unlock()

	payload := map[string]string{
		"session_id": sess.ID,
	}
	body, _ := json.Marshal(payload)

	req := httptest.NewRequest(http.MethodPost, "/v1/sessions/take-wheel", bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()

	srv.Mux().ServeHTTP(w, req)
	defer func() {
		_ = tmux.Kill(context.Background(), "ackbar-claude-code-uuid-cancel-takewheel")
	}()

	if w.Code == http.StatusConflict {
		t.Fatalf("Expected take-wheel to cancel active turn instead of returning 409 Conflict: %s", w.Body.String())
	}
	if srv.headless.IsRunning(sess.ID) {
		t.Errorf("Expected active headless turn to be stopped by take-wheel")
	}
}

func TestServer_SwitchHeadless(t *testing.T) {
	srv, db := setupTestServer(t)

	sess := &Session{
		ID:          "claude-code:local:uuid-switch-headless",
		Agent:       "claude-code",
		Host:        "local",
		NativeID:    "uuid-switch-headless",
		Cwd:         t.TempDir(),
		State:       StateWorking,
		EngineType:  EngineTmux,
		TmuxName:    "ackbar-claude-code-uuid-switch-headless",
		PID:         4242,
		Managed:     true,
		StartedAt:   time.Now(),
		LastEventAt: time.Now(),
	}
	_ = db.SaveSession(sess)

	payload := map[string]string{
		"session_id": sess.ID,
	}
	body, _ := json.Marshal(payload)

	req := httptest.NewRequest(http.MethodPost, "/v1/sessions/switch-headless", bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()

	srv.Mux().ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK from switch-headless, got %d: %s", w.Code, w.Body.String())
	}

	var resp map[string]string
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	if resp["status"] != "ok" || resp["engine_type"] != EngineHeadless {
		t.Errorf("Unexpected response: %+v", resp)
	}

	updated, err := db.GetSession(sess.ID)
	if err != nil || updated == nil {
		t.Fatalf("Expected session in DB, got err=%v", err)
	}
	if updated.EngineType != EngineHeadless {
		t.Errorf("Expected EngineType == 'headless', got %q", updated.EngineType)
	}
	if updated.TmuxName != "" {
		t.Errorf("Expected TmuxName == '', got %q", updated.TmuxName)
	}
	if updated.PID != 0 {
		t.Errorf("Expected PID == 0, got %d", updated.PID)
	}
	if updated.State != StateIdle {
		t.Errorf("Expected State == StateIdle, got %v", updated.State)
	}

	// Verify unsupported agent (e.g. codex) is rejected with 400 Bad Request before killing tmux
	unsupportedSess := &Session{
		ID:          "codex:local:uuid-codex-tmux",
		Agent:       "codex",
		Host:        "local",
		NativeID:    "uuid-codex-tmux",
		Cwd:         t.TempDir(),
		State:       StateWorking,
		EngineType:  EngineTmux,
		TmuxName:    "ackbar-codex-uuid-codex-tmux",
		Managed:     true,
		StartedAt:   time.Now(),
		LastEventAt: time.Now(),
	}
	_ = db.SaveSession(unsupportedSess)

	unsupportedBody, _ := json.Marshal(map[string]string{"session_id": unsupportedSess.ID})
	reqUnsupported := httptest.NewRequest(http.MethodPost, "/v1/sessions/switch-headless", bytes.NewBuffer(unsupportedBody))
	reqUnsupported.Header.Set("Content-Type", "application/json")
	wUnsupported := httptest.NewRecorder()
	srv.Mux().ServeHTTP(wUnsupported, reqUnsupported)

	if wUnsupported.Code != http.StatusBadRequest {
		t.Errorf("Expected 400 Bad Request for unsupported agent, got %d", wUnsupported.Code)
	}
	stillTmux, _ := db.GetSession(unsupportedSess.ID)
	if stillTmux == nil || stillTmux.EngineType != EngineTmux || stillTmux.TmuxName == "" {
		t.Errorf("Expected unsupported session to remain in tmux mode, got %+v", stillTmux)
	}
}

func TestServer_PromptQueueEndpoints(t *testing.T) {
	srv, db := setupTestServer(t)

	sess := &Session{
		ID:          "claude-code:local:test-queue-endpoints",
		Agent:       "claude-code",
		Host:        "local",
		NativeID:    "test-queue-endpoints",
		Cwd:         t.TempDir(),
		State:       StateIdle,
		EngineType:  EngineHeadless,
		StartedAt:   time.Now(),
		LastEventAt: time.Now(),
	}
	_ = db.SaveSession(sess)

	ch, cleanup := srv.headless.Subscribe(sess.ID)
	defer cleanup()

	// 1. First prompt while idle -> status: "running"
	body1, _ := json.Marshal(map[string]string{
		"session_id": sess.ID,
		"prompt":     "Prompt 1",
	})
	req1 := httptest.NewRequest(http.MethodPost, "/v1/sessions/prompt", bytes.NewBuffer(body1))
	req1.Header.Set("Content-Type", "application/json")
	w1 := httptest.NewRecorder()
	srv.Mux().ServeHTTP(w1, req1)
	if w1.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK for first prompt, got %d: %s", w1.Code, w1.Body.String())
	}
	var resp1 map[string]string
	_ = json.Unmarshal(w1.Body.Bytes(), &resp1)
	if resp1["status"] != "running" {
		t.Errorf("Expected status running, got %+v", resp1)
	}

	// Wait for the async dispatch goroutine to settle before marking a dummy running process.
	select {
	case <-ch:
	case <-time.After(2 * time.Second):
		t.Fatalf("Timed out waiting for initial prompt dispatch goroutine")
	}

	// 2. Mark session as running by registering a dummy process
	srv.headless.mu.Lock()
	srv.headless.processes[sess.ID] = nil
	srv.headless.mu.Unlock()

	// 3. Second prompt while running -> status: "queued"
	body2, _ := json.Marshal(map[string]string{
		"session_id": sess.ID,
		"prompt":     "Queued Prompt 2",
	})
	req2 := httptest.NewRequest(http.MethodPost, "/v1/sessions/prompt", bytes.NewBuffer(body2))
	req2.Header.Set("Content-Type", "application/json")
	w2 := httptest.NewRecorder()
	srv.Mux().ServeHTTP(w2, req2)
	if w2.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK for queued prompt, got %d: %s", w2.Code, w2.Body.String())
	}
	var resp2 map[string]interface{}
	_ = json.Unmarshal(w2.Body.Bytes(), &resp2)
	if resp2["status"] != "queued" || resp2["id"] == "" {
		t.Errorf("Expected status queued with id, got %+v", resp2)
	}
	queuedID := resp2["id"].(string)

	// 4. GET queue
	reqGet := httptest.NewRequest(http.MethodGet, "/v1/sessions/prompt/queue?session_id="+sess.ID, nil)
	wGet := httptest.NewRecorder()
	srv.Mux().ServeHTTP(wGet, reqGet)
	if wGet.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK for GET queue, got %d: %s", wGet.Code, wGet.Body.String())
	}
	var getResp struct {
		Items []struct {
			ID   string `json:"id"`
			Text string `json:"text"`
		} `json:"items"`
		Paused bool `json:"paused"`
	}
	_ = json.Unmarshal(wGet.Body.Bytes(), &getResp)
	if len(getResp.Items) != 1 || getResp.Items[0].ID != queuedID || getResp.Items[0].Text != "Queued Prompt 2" {
		t.Errorf("Unexpected GET queue response: %+v", getResp)
	}
	if getResp.Paused {
		t.Errorf("Expected queue not paused")
	}

	// 5. DELETE item from queue
	reqDel := httptest.NewRequest(http.MethodDelete, "/v1/sessions/prompt/queue?session_id="+sess.ID+"&item_id="+queuedID, nil)
	wDel := httptest.NewRecorder()
	srv.Mux().ServeHTTP(wDel, reqDel)
	if wDel.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK for DELETE queue item, got %d: %s", wDel.Code, wDel.Body.String())
	}

	// Verify queue is now empty
	itemsAfterDel, _ := srv.headless.GetPromptQueue(sess.ID)
	if len(itemsAfterDel) != 0 {
		t.Errorf("Expected queue to be empty after delete, got %d items", len(itemsAfterDel))
	}

	// 6. Test pause & resume
	srv.headless.EnqueuePrompt(sess.ID, "Prompt to resume")
	srv.headless.SetQueuePaused(sess.ID, true)

	reqResume := httptest.NewRequest(http.MethodPost, "/v1/sessions/prompt/queue/resume?session_id="+sess.ID, nil)
	wResume := httptest.NewRecorder()
	srv.Mux().ServeHTTP(wResume, reqResume)
	if wResume.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK for resume, got %d: %s", wResume.Code, wResume.Body.String())
	}
	if srv.headless.IsQueuePaused(sess.ID) {
		t.Errorf("Expected queue to be unpaused after resume")
	}
}

type mockDiscovererProvider struct {
	MockProvider
}

func (m *mockDiscovererProvider) Agent() string { return "claude-code" }
func (m *mockDiscovererProvider) ListSubagents(home, cwd, nativeID string) ([]*ActiveSubagent, error) {
	return nil, nil
}

func TestServer_GetRunningSubagents_ReconciliationPruning(t *testing.T) {
	srv, db := setupTestServer(t)
	srv.RegisterProvider(&mockDiscovererProvider{})

	sess := &Session{
		ID:          "claude-code:local:test-stale-subagent",
		Agent:       "claude-code",
		Host:        "local",
		NativeID:    "test-stale-subagent",
		Cwd:         t.TempDir(),
		State:       StateWorking,
		EngineType:  EngineHeadless,
		StartedAt:   time.Now(),
		LastEventAt: time.Now(),
	}
	_ = db.SaveSession(sess)

	// Add an in-memory subagent with StartedAt 10 minutes ago
	srv.subagentsMu.Lock()
	srv.activeSubagents[sess.ID] = []*SubagentInfo{
		{
			ID:        "sub-stale-1",
			Name:      "Stale Worker",
			Role:      "Worker",
			State:     "running",
			StartedAt: time.Now().Add(-10 * time.Minute),
		},
	}
	srv.subagentsMu.Unlock()

	// getRunningSubagents should reconcile against disk, find 0 on disk, and prune the stale in-memory subagent
	running := srv.getRunningSubagents(sess.ID, sess.NativeID, sess.Agent, sess.Cwd)
	if len(running) != 0 {
		t.Errorf("Expected stale subagent to be pruned, got %d running subagents", len(running))
	}

	// Verify in-memory map was pruned
	srv.subagentsMu.RLock()
	inMem := srv.activeSubagents[sess.ID]
	srv.subagentsMu.RUnlock()
	if len(inMem) != 0 {
		t.Errorf("Expected activeSubagents map to be cleaned, got %d entries", len(inMem))
	}
}

func TestInspectClaudeStatus_SessionNotFoundError(t *testing.T) {
	sess := &Session{
		ID:          "claude-code:local:test-sess-not-found",
		Agent:       "claude-code",
		Host:        "local",
		NativeID:    "test-sess-not-found",
		Cwd:         t.TempDir(),
		State:       StateWorking,
		EngineType:  EngineTmux,
		TmuxName:    "ackbar-claude-code-test-sess-not-found",
		StartedAt:   time.Now(),
		LastEventAt: time.Now(),
	}

	// In test environment without tmux running, InspectClaudeStatus should transition to StateEnded
	changed := InspectClaudeStatus(context.Background(), sess)
	if !changed {
		t.Errorf("Expected InspectClaudeStatus to return changed=true when pane is absent or ended")
	}
	if sess.State != StateEnded {
		t.Errorf("Expected sess.State to be StateEnded, got: %s", sess.State)
	}
}

type mockInFlightTranscriptProvider struct {
	MockProvider
	agent    string
	messages []TranscriptMessage
}

func (m *mockInFlightTranscriptProvider) Agent() string {
	if m.agent != "" {
		return m.agent
	}
	return "claude-code"
}

func (m *mockInFlightTranscriptProvider) ExtractTranscript(home, cwd, nativeID string) ([]TranscriptMessage, error) {
	if len(m.messages) == 0 {
		return nil, os.ErrNotExist
	}
	return m.messages, nil
}

func TestServer_HeadlessInFlightPrompt(t *testing.T) {
	srv, db := setupTestServer(t)

	sess := &Session{
		ID:          "mock-agent:local:uuid-inflight-turn",
		Agent:       "mock-agent",
		Host:        "local",
		NativeID:    "uuid-inflight-turn",
		Cwd:         t.TempDir(),
		State:       StateWorking,
		EngineType:  EngineHeadless,
		StartedAt:   time.Now(),
		LastEventAt: time.Now(),
	}
	if err := db.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession failed: %v", err)
	}

	srv.headless.mu.Lock()
	srv.headless.processes[sess.ID] = &exec.Cmd{Process: &os.Process{Pid: os.Getpid()}}
	srv.headless.activePrompts[sess.ID] = TranscriptMessage{
		Role:      "user",
		Content:   "Implement headless in-flight prompts",
		Timestamp: time.Now(),
	}
	srv.headless.mu.Unlock()

	defer func() {
		srv.headless.mu.Lock()
		delete(srv.headless.processes, sess.ID)
		delete(srv.headless.activePrompts, sess.ID)
		srv.headless.mu.Unlock()
	}()

	if nativePrompt, ok := srv.headless.GetActiveTurnPrompt(sess.NativeID); !ok || !strings.Contains(nativePrompt.Content, "Implement headless in-flight prompts") {
		t.Fatalf("Expected GetActiveTurnPrompt with bare nativeID to find prompt, got: %+v, ok=%v", nativePrompt, ok)
	}

	req := httptest.NewRequest(http.MethodGet, "/v1/sessions/transcript?id="+sess.ID+"&format=json", nil)
	w := httptest.NewRecorder()
	srv.Mux().ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK when transcript is empty but turn is active, got %d: %s", w.Code, w.Body.String())
	}

	var respA map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &respA); err != nil {
		t.Fatalf("Failed to parse transcript json: %v", err)
	}
	msgsA, _ := respA["messages"].([]interface{})
	if len(msgsA) != 1 {
		t.Fatalf("Expected 1 in-flight message, got %d", len(msgsA))
	}
	firstMsg, _ := msgsA[0].(map[string]interface{})
	if firstMsg["role"] != "user" || !strings.Contains(firstMsg["content"].(string), "Implement headless in-flight prompts") {
		t.Errorf("Unexpected in-flight message content: %+v", firstMsg)
	}

	priorProvider := &mockInFlightTranscriptProvider{
		agent: "mock-agent",
		messages: []TranscriptMessage{
			{Role: "user", Content: "First prompt", Timestamp: time.Now().Add(-1 * time.Minute)},
			{Role: "assistant", Content: "First answer", Timestamp: time.Now().Add(-30 * time.Second)},
		},
	}
	srv.RegisterProvider(priorProvider)

	wB := httptest.NewRecorder()
	srv.Mux().ServeHTTP(wB, req)

	if wB.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK with prior messages, got %d: %s", wB.Code, wB.Body.String())
	}

	var respB map[string]interface{}
	if err := json.Unmarshal(wB.Body.Bytes(), &respB); err != nil {
		t.Fatalf("Failed to parse transcript json: %v", err)
	}
	msgsB, _ := respB["messages"].([]interface{})
	if len(msgsB) != 3 {
		t.Fatalf("Expected 3 messages (2 prior + 1 in-flight), got %d: %+v", len(msgsB), msgsB)
	}
	lastMsg, _ := msgsB[2].(map[string]interface{})
	if lastMsg["role"] != "user" || !strings.Contains(lastMsg["content"].(string), "Implement headless in-flight prompts") {
		t.Errorf("Expected in-flight prompt at tail, got: %+v", lastMsg)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	streamReq := httptest.NewRequest(http.MethodGet, "/v1/sessions/chat/stream?session_id="+sess.ID, nil).WithContext(ctx)
	streamRec := httptest.NewRecorder()

	streamDone := make(chan bool)
	go func() {
		srv.Mux().ServeHTTP(streamRec, streamReq)
		streamDone <- true
	}()

	time.Sleep(50 * time.Millisecond)
	cancel()

	select {
	case <-streamDone:
	case <-time.After(1 * time.Second):
		t.Fatalf("Stream did not finish after cancellation")
	}

	streamBody := streamRec.Body.String()
	if !strings.Contains(streamBody, `"type":"turn_start"`) || !strings.Contains(streamBody, "Implement headless in-flight prompts") {
		t.Errorf("Expected stream to emit turn_start with active prompt upon mid-turn connection, got: %s", streamBody)
	}

	// 4. Verify that a new prompt starting with prior turn's short prompt is NOT suppressed
	srv.headless.mu.Lock()
	srv.headless.activePrompts[sess.ID] = TranscriptMessage{
		Role:      "user",
		Content:   "run all benchmarks",
		Timestamp: time.Now(),
	}
	srv.headless.mu.Unlock()

	priorPrefixProvider := &mockInFlightTranscriptProvider{
		agent: "mock-agent",
		messages: []TranscriptMessage{
			{Role: "user", Content: "run", Timestamp: time.Now().Add(-2 * time.Second)},
			{Role: "assistant", Content: "done", Timestamp: time.Now().Add(-1 * time.Second)},
		},
	}
	srv.RegisterProvider(priorPrefixProvider)

	wC := httptest.NewRecorder()
	srv.Mux().ServeHTTP(wC, req)
	if wC.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK, got %d", wC.Code)
	}
	var respC map[string]interface{}
	if err := json.Unmarshal(wC.Body.Bytes(), &respC); err != nil {
		t.Fatalf("Failed to parse json: %v", err)
	}
	msgsC, _ := respC["messages"].([]interface{})
	if len(msgsC) != 3 {
		t.Fatalf("Expected 3 messages (not suppressed by prefix match), got %d: %+v", len(msgsC), msgsC)
	}
	tailMsg, _ := msgsC[2].(map[string]interface{})
	if tailMsg["content"] != "run all benchmarks" {
		t.Errorf("Expected 'run all benchmarks', got %v", tailMsg["content"])
	}
	if activePrompt, ok := respC["active_prompt"].(map[string]interface{}); !ok || activePrompt["text"] != "run all benchmarks" {
		t.Errorf("Expected active_prompt metadata in transcript response, got %+v", respC["active_prompt"])
	}

	// 5. Verify that an in-flight prompt with attachment notice and partial assistant + system messages on disk is NOT duplicated
	turnStart := time.Now().Add(-20 * time.Second)
	srv.headless.mu.Lock()
	srv.headless.activePrompts[sess.ID] = TranscriptMessage{
		Role:      "user",
		Content:   "Fix layout\n\n[Attached file: \"/tmp/mock.png\"]\nPlease inspect the attached file.",
		Timestamp: turnStart,
	}
	srv.headless.mu.Unlock()

	attachmentProvider := &mockInFlightTranscriptProvider{
		agent: "mock-agent",
		messages: []TranscriptMessage{
			{Role: "user", Content: "Fix layout\n\n[Attached file: \"/tmp/mock.png\"]", Timestamp: turnStart},
			{Role: "assistant", Content: "", Thinking: "Inspecting image...", ToolCalls: []string{"Read (/tmp/mock.png)"}, Timestamp: turnStart.Add(2 * time.Second)},
			{Role: "system", Content: "CHECKPOINT", Timestamp: turnStart.Add(3 * time.Second)},
		},
	}
	srv.RegisterProvider(attachmentProvider)

	wD := httptest.NewRecorder()
	srv.Mux().ServeHTTP(wD, req)
	if wD.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK, got %d", wD.Code)
	}
	var respD map[string]interface{}
	if err := json.Unmarshal(wD.Body.Bytes(), &respD); err != nil {
		t.Fatalf("Failed to parse json: %v", err)
	}
	msgsD, _ := respD["messages"].([]interface{})
	if len(msgsD) != 3 {
		t.Fatalf("Expected 3 messages without duplicating attachment prompt, got %d: %+v", len(msgsD), msgsD)
	}
}

func TestAntigravityInitMigratesHeadlessActiveTurnAndPreservesWorkingOnHook(t *testing.T) {
	srv, db := setupTestServer(t)
	cwd := t.TempDir()
	host := srv.HostName()
	spawningID := "mock-agent:" + host + ":pending-12345"
	sess := &Session{
		ID:          spawningID,
		Agent:       "mock-agent",
		Host:        host,
		NativeID:    "pending-12345",
		Cwd:         cwd,
		Managed:     true,
		EngineType:  EngineHeadless,
		State:       StateWorking,
		StartedAt:   time.Now(),
		LastEventAt: time.Now(),
	}
	if err := db.SaveSession(sess); err != nil {
		t.Fatalf("Failed to save spawning session: %v", err)
	}

	fakeCmd := exec.Command("sleep", "5")
	if err := fakeCmd.Start(); err != nil {
		t.Fatalf("Failed to start fake process: %v", err)
	}
	defer func() {
		_ = fakeCmd.Process.Kill()
		_ = fakeCmd.Wait()
	}()

	turnStart := time.Now()
	srv.headless.mu.Lock()
	srv.headless.processes[spawningID] = fakeCmd
	srv.headless.activeSessions[spawningID] = sess
	srv.headless.activeTurns[spawningID] = true
	srv.headless.activePrompts[spawningID] = TranscriptMessage{
		Role:      "user",
		Content:   "Investigate duplicate prompt",
		Timestamp: turnStart,
	}
	srv.headless.mu.Unlock()

	realConvID := "real-conv-uuid-999"
	adoptedID := "mock-agent:" + host + ":" + realConvID
	defer func() {
		srv.headless.mu.Lock()
		delete(srv.headless.processes, spawningID)
		delete(srv.headless.processes, adoptedID)
		delete(srv.headless.activeSessions, spawningID)
		delete(srv.headless.activeSessions, adoptedID)
		delete(srv.headless.activeTurns, spawningID)
		delete(srv.headless.activeTurns, adoptedID)
		delete(srv.headless.activePrompts, spawningID)
		delete(srv.headless.activePrompts, adoptedID)
		srv.headless.mu.Unlock()
	}()

	srv.headless.handleAntigravityInit(sess, realConvID, "Investigate duplicate prompt")

	srv.processParsedHookEvent(&Event{
		Agent:     "mock-agent",
		NativeID:  realConvID,
		Cwd:       cwd,
		State:     StateIdle,
		EventName: "SessionStart",
	}, "SessionStart", host, "", false)

	adoptedSess, err := db.GetSession(adoptedID)
	if err != nil || adoptedSess == nil {
		t.Fatalf("Expected adopted session %s in DB, got %+v (err=%v)", adoptedID, adoptedSess, err)
	}
	if adoptedSess.State != StateWorking {
		t.Errorf("Expected adopted session to remain StateWorking while headless process is running, got %v", adoptedSess.State)
	}
	if !srv.headless.IsRunning(adoptedID) {
		t.Errorf("Expected headless.IsRunning(%s) to be true after hook adoption", adoptedID)
	}
	if promptMsg, ok := srv.headless.GetActiveTurnPrompt(adoptedID); !ok || promptMsg.Content != "Investigate duplicate prompt" {
		t.Errorf("Expected active prompt to be migrated to %s, got %+v (ok=%v)", adoptedID, promptMsg, ok)
	}
}

func TestHeadlessInFlightTurn_ActivityStartedAtAndKind(t *testing.T) {
	tempDir := t.TempDir()
	spoolPath := filepath.Join(tempDir, "turn_test.ndjson")

	baseTime := time.Date(2026, 11, 12, 12, 0, 0, 0, time.UTC)
	t0 := baseTime
	t1 := baseTime.Add(2 * time.Second)
	t2 := baseTime.Add(4 * time.Second)
	t3 := baseTime.Add(6 * time.Second)
	t4 := baseTime.Add(8 * time.Second)
	t5 := baseTime.Add(10 * time.Second)

	events := []ChatStreamEvent{
		{Seq: 1, Type: "turn_start", Text: "Hello assistant", Timestamp: t0},
		{Seq: 2, Type: "thought_delta", Thinking: "Thinking step 1...", Timestamp: t1},
		{Seq: 3, Type: "thought_delta", Thinking: "Thinking step 2...", Timestamp: t2},
	}

	writeSpool := func(evts []ChatStreamEvent) {
		f, err := os.OpenFile(spoolPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
		if err != nil {
			t.Fatalf("failed to open spool file: %v", err)
		}
		defer f.Close()
		for _, e := range evts {
			data, err := json.Marshal(e)
			if err != nil {
				t.Fatalf("failed to marshal event: %v", err)
			}
			if _, err := f.Write(append(data, '\n')); err != nil {
				t.Fatalf("failed to write event: %v", err)
			}
		}
	}

	meta := &TurnSpoolMeta{
		TurnID:    "turn-123",
		SessionID: "claude-code:local:uuid-activity-test",
		NativeID:  "uuid-activity-test",
		Agent:     "claude-code",
		Prompt:    "Hello assistant",
		SpoolPath: spoolPath,
		StartedAt: t0,
		Status:    "running",
	}

	writeSpool(events)

	snap, err := SynthesizeInFlightTurn(meta, "claude-code")
	if err != nil {
		t.Fatalf("SynthesizeInFlightTurn failed: %v", err)
	}
	if snap.ActivityKind != "thinking" {
		t.Fatalf("expected activity kind 'thinking', got %q", snap.ActivityKind)
	}
	if !snap.ActivityStartedAt.Equal(t0) {
		t.Fatalf("expected ActivityStartedAt anchored to %v, got %v", t0, snap.ActivityStartedAt)
	}

	// Tool execution advances phase and timestamp
	events = append(events, ChatStreamEvent{
		Seq:       4,
		Type:      "tool_start",
		ToolName:  "view_file",
		ToolInput: `{"path": "main.go"}`,
		Timestamp: t3,
	})
	writeSpool(events)

	snap, err = SynthesizeInFlightTurn(meta, "claude-code")
	if err != nil {
		t.Fatalf("SynthesizeInFlightTurn failed: %v", err)
	}
	if snap.ActivityKind != "tool" {
		t.Fatalf("expected activity kind 'tool', got %q", snap.ActivityKind)
	}
	if !snap.ActivityStartedAt.Equal(t3) {
		t.Fatalf("expected ActivityStartedAt %v, got %v", t3, snap.ActivityStartedAt)
	}

	// Tool completion sets processing phase
	events = append(events, ChatStreamEvent{
		Seq:       5,
		Type:      "tool_result",
		ToolName:  "view_file",
		Timestamp: t4,
	})
	writeSpool(events)

	snap, err = SynthesizeInFlightTurn(meta, "claude-code")
	if err != nil {
		t.Fatalf("SynthesizeInFlightTurn failed: %v", err)
	}
	if snap.ActivityKind != "processing" {
		t.Fatalf("expected activity kind 'processing', got %q", snap.ActivityKind)
	}
	if !snap.ActivityStartedAt.Equal(t4) {
		t.Fatalf("expected ActivityStartedAt %v, got %v", t4, snap.ActivityStartedAt)
	}

	// Subsequent thought chunk after tool resets thinking start timestamp
	events = append(events, ChatStreamEvent{
		Seq:       6,
		Type:      "thought_delta",
		Thinking:  "Thinking step 3...",
		Timestamp: t5,
	})
	writeSpool(events)

	snap, err = SynthesizeInFlightTurn(meta, "claude-code")
	if err != nil {
		t.Fatalf("SynthesizeInFlightTurn failed: %v", err)
	}
	if snap.ActivityKind != "thinking" {
		t.Fatalf("expected activity kind 'thinking', got %q", snap.ActivityKind)
	}
	if !snap.ActivityStartedAt.Equal(t5) {
		t.Fatalf("expected ActivityStartedAt %v, got %v", t5, snap.ActivityStartedAt)
	}

	srv, _ := setupTestServer(t)
	srv.headless.sessionSpools[meta.SessionID] = meta

	tr, inFlightMap := srv.mergeInFlightSpoolIntoTranscript(nil, &Session{
		ID:         meta.SessionID,
		NativeID:   meta.NativeID,
		Agent:      meta.Agent,
		EngineType: EngineHeadless,
	}, meta.SessionID, meta.NativeID, meta.Agent, "")

	if tr == nil || inFlightMap == nil {
		t.Fatalf("expected transcript and in_flight_turn map, got tr=%v map=%v", tr, inFlightMap)
	}
	if inFlightMap["activity_kind"] != "thinking" {
		t.Fatalf("expected in_flight_turn.activity_kind 'thinking', got %v", inFlightMap["activity_kind"])
	}
	startedAt, ok := inFlightMap["activity_started_at"].(time.Time)
	if !ok || !startedAt.Equal(t5) {
		t.Fatalf("expected in_flight_turn.activity_started_at %v, got %v", t5, inFlightMap["activity_started_at"])
	}
}

func TestServer_HandlePrompt_ErrTurnInProgressAndErrorRecovery(t *testing.T) {
	t.Run("enqueues prompt when RunTurn returns ErrTurnInProgress while turn stays running", func(t *testing.T) {
		srv, db := setupTestServer(t)
		sess := newTestHeadlessSession("claude-code:local:22222222-2222-4222-8222-222222222222", "22222222-2222-4222-8222-222222222222", t.TempDir(), StateIdle)
		if err := db.SaveSession(sess); err != nil {
			t.Fatalf("SaveSession: %v", err)
		}

		ch, cleanup := srv.headless.Subscribe(sess.ID)
		defer cleanup()

		// Hold per-session turn lock across handlePrompt so IsRunning() is false at pre-check, then flip activeTurns before RunTurn checks it.
		turnMu := srv.headless.getSessionTurnMu(sess.ID)
		turnMu.Lock()

		body, _ := json.Marshal(map[string]string{
			"session_id": sess.ID,
			"prompt":     "queued via busy race",
		})
		req := httptest.NewRequest(http.MethodPost, "/v1/sessions/prompt", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		srv.Mux().ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			turnMu.Unlock()
			t.Fatalf("expected 200 OK, got %d: %s", w.Code, w.Body.String())
		}

		srv.headless.mu.Lock()
		srv.headless.activeTurns[sess.ID] = true
		srv.headless.mu.Unlock()
		defer func() {
			srv.headless.mu.Lock()
			delete(srv.headless.activeTurns, sess.ID)
			srv.headless.mu.Unlock()
		}()
		turnMu.Unlock()

		var queueEvt ChatStreamEvent
		deadline := time.After(2 * time.Second)
		for queueEvt.Type != "queue_update" {
			select {
			case evt := <-ch:
				if evt.Type == "queue_update" {
					queueEvt = evt
				}
			case <-deadline:
				t.Fatalf("timed out waiting for queue_update SSE event")
			}
		}

		q, _ := srv.headless.GetPromptQueue(sess.ID)
		if len(q) != 1 || q[0].Text != "queued via busy race" {
			t.Fatalf("expected prompt enqueued after ErrTurnInProgress, got %+v", q)
		}
	})

	t.Run("drains immediately when competing turn finishes right before EnqueuePrompt", func(t *testing.T) {
		tmpHome := t.TempDir()
		t.Setenv("HOME", tmpHome)
		installMockClaude(t, `echo '{"type":"result","result":"drained","is_error":false}'`)

		srv, db := setupTestServer(t)
		sess := newTestHeadlessSession("claude-code:local:11111111-1111-4111-8111-111111111111", "11111111-1111-4111-8111-111111111111", tmpHome, StateIdle)
		if err := db.SaveSession(sess); err != nil {
			t.Fatalf("SaveSession: %v", err)
		}

		deadCmd := exec.Command("true")
		if err := deadCmd.Run(); err != nil {
			t.Fatalf("deadCmd.Run: %v", err)
		}

		turnMu := srv.headless.getSessionTurnMu(sess.ID)
		turnMu.Lock()

		body, _ := json.Marshal(map[string]string{
			"session_id": sess.ID,
			"prompt":     "drain after busy",
		})
		req := httptest.NewRequest(http.MethodPost, "/v1/sessions/prompt", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		srv.Mux().ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			turnMu.Unlock()
			t.Fatalf("expected 200 OK, got %d: %s", w.Code, w.Body.String())
		}

		// Populate a dead process entry so RunTurn observes ErrTurnInProgress, then IsRunning() clears it and triggers immediate drain.
		srv.headless.mu.Lock()
		srv.headless.processes[sess.ID] = deadCmd
		srv.headless.mu.Unlock()
		turnMu.Unlock()

		waitForWorkerCond(t, 4*time.Second, "drained turn started and completed", func() bool {
			if srv.headless.IsRunning(sess.ID) {
				return false
			}
			q, _ := srv.headless.GetPromptQueue(sess.ID)
			cur, _ := db.GetSession(sess.ID)
			return len(q) == 0 && cur != nil && cur.LastPrompt == "drain after busy"
		})
	})

	t.Run("emits error event and clears working state on non-busy RunTurn error", func(t *testing.T) {
		srv, db := setupTestServer(t)
		sess := newTestHeadlessSession("unsupported:local:uuid-prompt-err", "uuid-prompt-err", t.TempDir(), StateWorking)
		sess.Agent = "unsupported-agent"
		if err := db.SaveSession(sess); err != nil {
			t.Fatalf("SaveSession: %v", err)
		}

		ch, cleanup := srv.headless.Subscribe(sess.ID)
		defer cleanup()

		body, _ := json.Marshal(map[string]string{
			"session_id": sess.ID,
			"prompt":     "trigger error",
		})
		req := httptest.NewRequest(http.MethodPost, "/v1/sessions/prompt", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		srv.Mux().ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("expected 200 OK, got %d: %s", w.Code, w.Body.String())
		}

		var errEvt ChatStreamEvent
		deadline := time.After(2 * time.Second)
		for errEvt.Type != "error" {
			select {
			case evt := <-ch:
				if evt.Type == "error" {
					errEvt = evt
				}
			case <-deadline:
				t.Fatalf("timed out waiting for error ChatStreamEvent")
			}
		}
		if !errEvt.IsError || !strings.Contains(errEvt.Text, ErrAgentUnsupported.Error()) {
			t.Errorf("unexpected error event: %+v", errEvt)
		}

		waitForWorkerCond(t, 2*time.Second, "session cleared from StateWorking", func() bool {
			cur, err := db.GetSession(sess.ID)
			return err == nil && cur != nil && cur.State == StateIdle && cur.PID == 0
		})
	})

	t.Run("updates activity and broadcasts session update on early error from StateIdle", func(t *testing.T) {
		srv, db := setupTestServer(t)
		sess := newTestHeadlessSession("unsupported:local:uuid-prompt-idle-err", "uuid-prompt-idle-err", t.TempDir(), StateIdle)
		sess.Agent = "unsupported-agent"
		if err := db.SaveSession(sess); err != nil {
			t.Fatalf("SaveSession: %v", err)
		}

		subCh := make(chan *Session, 8)
		srv.subMutex.Lock()
		srv.subscribers[subCh] = true
		srv.subMutex.Unlock()
		defer func() {
			srv.subMutex.Lock()
			delete(srv.subscribers, subCh)
			srv.subMutex.Unlock()
		}()

		body, _ := json.Marshal(map[string]string{
			"session_id": sess.ID,
			"prompt":     "trigger idle error",
		})
		req := httptest.NewRequest(http.MethodPost, "/v1/sessions/prompt", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		srv.Mux().ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("expected 200 OK, got %d: %s", w.Code, w.Body.String())
		}

		var bcast *Session
		deadline := time.After(2 * time.Second)
		for bcast == nil {
			select {
			case sEvt := <-subCh:
				if sEvt != nil && sEvt.ID == sess.ID && strings.HasPrefix(sEvt.Activity, "Error: ") {
					bcast = sEvt
				}
			case <-deadline:
				t.Fatalf("timed out waiting for error session broadcast on StateIdle")
			}
		}
		if bcast.State != StateIdle || bcast.PID != 0 {
			t.Errorf("expected StateIdle with PID 0, got state=%v pid=%d", bcast.State, bcast.PID)
		}
		cur, err := db.GetSession(sess.ID)
		if err != nil || cur == nil || !strings.HasPrefix(cur.Activity, "Error: ") {
			t.Errorf("expected error activity persisted in DB, got %+v (err=%v)", cur, err)
		}
	})
}
