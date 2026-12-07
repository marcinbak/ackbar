package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestEffectiveRunningSubagents_BroadcastAndHandleSessions(t *testing.T) {
	tmpDir := t.TempDir()
	db, err := InitDB(filepath.Join(tmpDir, "test.db"))
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	defer db.Close()

	srv := NewServer(db)
	defer srv.headless.ShutdownAllWorkers(time.Second)

	idleSess := &Session{
		ID:          "claude-code:" + srv.HostName() + ":wait-1",
		Agent:       "claude-code",
		Host:        srv.HostName(),
		NativeID:    "wait-1",
		Cwd:         tmpDir,
		State:       StateIdle,
		Managed:     true,
		EngineType:  EngineHeadless,
		StartedAt:   time.Now().UTC(),
		LastEventAt: time.Now().UTC(),
	}
	endedSess := &Session{
		ID:               "claude-code:" + srv.HostName() + ":ended-1",
		Agent:            "claude-code",
		Host:             srv.HostName(),
		NativeID:         "ended-1",
		Cwd:              tmpDir,
		State:            StateEnded,
		RunningSubagents: 3,
		Managed:          true,
		EngineType:       EngineHeadless,
		StartedAt:        time.Now().UTC(),
		LastEventAt:      time.Now().UTC(),
	}
	if err := db.SaveSession(idleSess); err != nil {
		t.Fatalf("SaveSession idle: %v", err)
	}
	if err := db.SaveSession(endedSess); err != nil {
		t.Fatalf("SaveSession ended: %v", err)
	}

	if got := srv.effectiveRunningSubagents(endedSess); got != 0 {
		t.Fatalf("expected StateEnded effectiveRunningSubagents=0, got %d", got)
	}

	srv.headless.setBgTaskCount(idleSess.ID, idleSess.NativeID, 2)
	srv.headless.setBgTaskCount(endedSess.ID, endedSess.NativeID, 2)

	if got := srv.effectiveRunningSubagents(endedSess); got != 0 {
		t.Fatalf("expected StateEnded effectiveRunningSubagents=0 even with bgTaskCount, got %d", got)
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

	// DB-loaded session has RunningSubagents == 0; broadcast must populate live count.
	dbLoaded, err := db.GetSession(idleSess.ID)
	if err != nil || dbLoaded == nil {
		t.Fatalf("GetSession: %v", err)
	}
	srv.broadcast(dbLoaded)
	select {
	case got := <-subCh:
		if got.RunningSubagents != 2 {
			t.Fatalf("expected broadcast RunningSubagents=2, got %d", got.RunningSubagents)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for broadcast")
	}

	// handleSessions must populate effectiveRunningSubagents for non-ended local sessions.
	req := httptest.NewRequest(http.MethodGet, "/v1/sessions", nil)
	rec := httptest.NewRecorder()
	srv.handleSessions(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("handleSessions status=%d body=%s", rec.Code, rec.Body.String())
	}
	var listed []Session
	if err := json.Unmarshal(rec.Body.Bytes(), &listed); err != nil {
		t.Fatalf("unmarshal sessions: %v", err)
	}
	foundIdle := false
	for _, s := range listed {
		if s.ID == idleSess.ID {
			foundIdle = true
			if s.RunningSubagents != 2 {
				t.Fatalf("expected handleSessions RunningSubagents=2 for idle session, got %d", s.RunningSubagents)
			}
		}
		if s.ID == endedSess.ID && s.RunningSubagents != 0 {
			t.Fatalf("expected handleSessions RunningSubagents=0 for ended session, got %d", s.RunningSubagents)
		}
	}
	if !foundIdle {
		t.Fatal("idle session missing from handleSessions response")
	}
}

func TestSyncSessionTaskWorker_WaitingBgStaysActiveAndStallsWhenCleared(t *testing.T) {
	tmpDir := t.TempDir()
	db, err := InitDB(filepath.Join(tmpDir, "test.db"))
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	defer db.Close()

	srv := NewServer(db)
	defer srv.headless.ShutdownAllWorkers(time.Second)

	sess := &Session{
		ID:            "claude-code:" + srv.HostName() + ":worker-wait",
		Agent:         "claude-code",
		Host:          srv.HostName(),
		NativeID:      "worker-wait",
		Cwd:           tmpDir,
		State:         StateIdle,
		Managed:       true,
		EngineType:    EngineHeadless,
		CurrentTaskID: "task-wait-1",
		StartedAt:     time.Now().UTC(),
		LastEventAt:   time.Now().UTC(),
	}
	if err := db.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}

	task := &Task{
		ID:          "task-wait-1",
		Title:       "Background Waiting Task",
		GroupName:   "Personal",
		ProjectName: "Ackbar",
		Status:      "IN_PROGRESS",
		Substatus:   "active",
		TaskKind:    "code",
		Workers: []TaskWorker{
			{
				TaskID:       "task-wait-1",
				SessionID:    sess.ID,
				Agent:        sess.Agent,
				Host:         sess.Host,
				IsActive:     true,
				WorkflowNode: "N4",
				AssignedAt:   time.Now().UTC(),
			},
		},
	}
	if err := db.CreateTask(task); err != nil {
		t.Fatalf("CreateTask: %v", err)
	}

	// Start background task while idle: task must stay active (not stalled).
	srv.headless.setBgTaskCount(sess.ID, sess.NativeID, 1)
	srv.SyncSessionTaskWorker(sess)
	got, err := db.GetTaskByID(task.ID)
	if err != nil || got == nil {
		t.Fatalf("GetTaskByID: %v", err)
	}
	if got.Status != "IN_PROGRESS" || got.Substatus != "active" {
		t.Fatalf("expected IN_PROGRESS/active while bg=1, got %s/%s", got.Status, got.Substatus)
	}

	// Background tasks drop to 0 while idle: onBgTaskCountChanged must flip task to stalled.
	srv.headless.setBgTaskCount(sess.ID, sess.NativeID, 0)
	got, err = db.GetTaskByID(task.ID)
	if err != nil || got == nil {
		t.Fatalf("GetTaskByID after bg=0: %v", err)
	}
	if got.Status != "IN_PROGRESS" || got.Substatus != "stalled" {
		t.Fatalf("expected IN_PROGRESS/stalled after bg=0, got %s/%s", got.Status, got.Substatus)
	}

	// Background task starts again while idle: onBgTaskCountChanged must recover stalled -> active.
	srv.headless.setBgTaskCount(sess.ID, sess.NativeID, 2)
	got, err = db.GetTaskByID(task.ID)
	if err != nil || got == nil {
		t.Fatalf("GetTaskByID after bg=2: %v", err)
	}
	if got.Status != "IN_PROGRESS" || got.Substatus != "active" {
		t.Fatalf("expected IN_PROGRESS/active after bg=2 recovery, got %s/%s", got.Status, got.Substatus)
	}
}

func TestWorkflowWatcherAndServerTasks_RespectLiveBgTaskCount(t *testing.T) {
	tmpDir := t.TempDir()
	db, err := InitDB(filepath.Join(tmpDir, "test.db"))
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	defer db.Close()

	srv := NewServer(db)
	srv.homeDir = tmpDir
	defer srv.headless.ShutdownAllWorkers(time.Second)

	sess := &Session{
		ID:          "claude-code:" + srv.HostName() + ":wf-wait",
		Agent:       "claude-code",
		Host:        srv.HostName(),
		NativeID:    "wf-wait",
		Cwd:         tmpDir,
		State:       StateIdle,
		Managed:     true,
		EngineType:  EngineHeadless,
		StartedAt:   time.Now().UTC(),
		LastEventAt: time.Now().UTC(),
	}
	if err := db.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	srv.headless.setBgTaskCount(sess.ID, sess.NativeID, 1)

	// 1. handleTasks (create) with workflow_node=N5 and idle worker with bgTaskCount=1 -> active.
	createPayload := map[string]any{
		"id":            "task-wf-bg",
		"title":         "BG Task Create",
		"group_name":    "Personal",
		"project_name":  "Ackbar",
		"branch":        "feat/bg-wait",
		"workflow_node": "N5",
		"workers": []map[string]any{
			{
				"session_id": sess.ID,
				"agent":      sess.Agent,
				"host":       sess.Host,
				"is_active":  true,
			},
		},
	}
	body, _ := json.Marshal(createPayload)
	req := httptest.NewRequest(http.MethodPost, "/v1/tasks", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	srv.handleTasks(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create task status=%d body=%s", rec.Code, rec.Body.String())
	}
	var created Task
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("unmarshal created task: %v", err)
	}
	if created.Status != "IN_PROGRESS" || created.Substatus != "active" {
		t.Fatalf("expected created task IN_PROGRESS/active with live bg=1, got %s/%s", created.Status, created.Substatus)
	}

	// 2. handleTasks (update) advancing to N6 while idle with bgTaskCount=1 -> active.
	updatePayload := map[string]any{
		"id":            "task-wf-bg",
		"workflow_node": "N6",
	}
	uBody, _ := json.Marshal(updatePayload)
	uReq := httptest.NewRequest(http.MethodPost, "/v1/tasks", bytes.NewReader(uBody))
	uRec := httptest.NewRecorder()
	srv.handleTasks(uRec, uReq)
	if uRec.Code != http.StatusOK {
		t.Fatalf("update task status=%d body=%s", uRec.Code, uRec.Body.String())
	}
	var updated Task
	if err := json.Unmarshal(uRec.Body.Bytes(), &updated); err != nil {
		t.Fatalf("unmarshal updated task: %v", err)
	}
	if updated.Status != "IN_PROGRESS" || updated.Substatus != "active" {
		t.Fatalf("expected updated task IN_PROGRESS/active with live bg=1, got %s/%s", updated.Status, updated.Substatus)
	}

	// 3. workflow_watcher ingesting N7 run file while idle with bgTaskCount=1 -> active.
	runsDir := filepath.Join(tmpDir, ".claude", "dev-workflow-runs")
	if err := os.MkdirAll(runsDir, 0755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	runJSON := `{"ticket":"task-wf-bg","repo":"Ackbar","branch":"feat/bg-wait","node":"N7"}`
	if err := os.WriteFile(filepath.Join(runsDir, "run-bg.json"), []byte(runJSON), 0644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if err := srv.IngestDevWorkflowRuns(); err != nil {
		t.Fatalf("IngestDevWorkflowRuns: %v", err)
	}
	watched, err := db.GetTaskByID("task-wf-bg")
	if err != nil || watched == nil {
		t.Fatalf("GetTaskByID after watcher: %v", err)
	}
	if watched.Status != "IN_PROGRESS" || watched.Substatus != "active" {
		t.Fatalf("expected watcher task IN_PROGRESS/active with live bg=1, got %s/%s", watched.Status, watched.Substatus)
	}
}

func TestSessionJSON_AlwaysSerializesZeroRunningSubagents(t *testing.T) {
	raw, err := json.Marshal(&Session{
		ID:               "claude-code:local:zero-bg",
		State:            StateIdle,
		RunningSubagents: 0,
	})
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	if !strings.Contains(string(raw), `"running_subagents":0`) {
		t.Fatalf("expected JSON to include \"running_subagents\":0, got %s", string(raw))
	}
}

func TestSweepAutoDoneSessions_SkipsWaitingBackgroundSessions(t *testing.T) {
	tmpDir := t.TempDir()
	db, err := InitDB(filepath.Join(tmpDir, "test.db"))
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	defer db.Close()

	srv := NewServer(db)
	defer srv.headless.ShutdownAllWorkers(time.Second)

	_ = db.SetSetting("auto_done_enabled", "true")
	_ = db.SetSetting("auto_done_hours", "1")

	oldTime := time.Now().UTC().Add(-48 * time.Hour)
	waitingSess := &Session{
		ID:                "claude-code:" + srv.HostName() + ":old-wait",
		Agent:             "claude-code",
		Host:              srv.HostName(),
		NativeID:          "old-wait",
		Cwd:               tmpDir,
		State:             StateIdle,
		Managed:           true,
		EngineType:        EngineHeadless,
		StartedAt:         oldTime,
		LastEventAt:       oldTime,
		UpdatedAt:         oldTime,
		MetadataUpdatedAt: oldTime,
	}
	pureIdleSess := &Session{
		ID:                "claude-code:" + srv.HostName() + ":old-idle",
		Agent:             "claude-code",
		Host:              srv.HostName(),
		NativeID:          "old-idle",
		Cwd:               tmpDir,
		State:             StateIdle,
		Managed:           true,
		EngineType:        EngineHeadless,
		StartedAt:         oldTime,
		LastEventAt:       oldTime,
		UpdatedAt:         oldTime,
		MetadataUpdatedAt: oldTime,
	}
	if err := db.SaveSession(waitingSess); err != nil {
		t.Fatalf("SaveSession waitingSess: %v", err)
	}
	if err := db.SaveSession(pureIdleSess); err != nil {
		t.Fatalf("SaveSession pureIdleSess: %v", err)
	}

	srv.headless.setBgTaskCount(waitingSess.ID, waitingSess.NativeID, 1)
	srv.sweepAutoDoneSessions(context.Background())

	gotWaiting, err := db.GetSession(waitingSess.ID)
	if err != nil || gotWaiting == nil {
		t.Fatalf("GetSession waitingSess: %v", err)
	}
	if gotWaiting.IsDone {
		t.Fatalf("expected old idle session with bgTaskCount=1 to be skipped by sweepAutoDoneSessions")
	}

	gotIdle, err := db.GetSession(pureIdleSess.ID)
	if err != nil || gotIdle == nil {
		t.Fatalf("GetSession pureIdleSess: %v", err)
	}
	if !gotIdle.IsDone {
		t.Fatalf("expected old idle session with bgTaskCount=0 to be marked IsDone by sweepAutoDoneSessions")
	}
}

func TestCompleteAndCloseTaskSession_N15IdleDoesNotRecurseOrSpamBroadcasts(t *testing.T) {
	tmpDir := t.TempDir()
	db, err := InitDB(filepath.Join(tmpDir, "test.db"))
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	defer db.Close()

	srv := NewServer(db)
	defer srv.headless.ShutdownAllWorkers(time.Second)

	sess := &Session{
		ID:            "claude-code:" + srv.HostName() + ":n15-idle",
		Agent:         "claude-code",
		Host:          srv.HostName(),
		NativeID:      "n15-idle",
		Cwd:           tmpDir,
		State:         StateIdle,
		Managed:       true,
		EngineType:    EngineHeadless,
		CurrentTaskID: "task-n15-loop",
		StartedAt:     time.Now().UTC(),
		LastEventAt:   time.Now().UTC(),
	}
	if err := db.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}

	task := &Task{
		ID:          "task-n15-loop",
		Title:       "N15 Recursion Regression",
		GroupName:   "Personal",
		ProjectName: "Ackbar",
		Status:      "IN_PROGRESS",
		Substatus:   "active",
		TaskKind:    "code",
		Workers: []TaskWorker{
			{
				TaskID:       "task-n15-loop",
				SessionID:    sess.ID,
				Agent:        sess.Agent,
				Host:         sess.Host,
				IsActive:     true,
				WorkflowNode: "N15",
				AssignedAt:   time.Now().UTC(),
			},
		},
	}
	if err := db.CreateTask(task); err != nil {
		t.Fatalf("CreateTask: %v", err)
	}

	subCh := make(chan *Session, 32)
	srv.subMutex.Lock()
	srv.subscribers[subCh] = true
	srv.subMutex.Unlock()
	defer func() {
		srv.subMutex.Lock()
		delete(srv.subscribers, subCh)
		srv.subMutex.Unlock()
	}()

	// Reproduces workflow_watcher calling completeAndCloseTaskSession before UpdateTask persists DONE.
	task.Status = "DONE"
	task.Substatus = "completed"
	srv.completeAndCloseTaskSession(task, nil)

	gotSess, err := db.GetSession(sess.ID)
	if err != nil || gotSess == nil {
		t.Fatalf("GetSession: %v", err)
	}
	if !gotSess.IsDone || gotSess.State != StateEnded || gotSess.RunningSubagents != 0 {
		t.Fatalf("expected IsDone=true StateEnded RunningSubagents=0, got IsDone=%v State=%s RunningSubagents=%d",
			gotSess.IsDone, gotSess.State, gotSess.RunningSubagents)
	}
	if gotSess.Activity != "Completed (N15)" {
		t.Fatalf("expected Activity='Completed (N15)', got %q", gotSess.Activity)
	}

	drainCount := func() int {
		n := 0
		for {
			select {
			case <-subCh:
				n++
			default:
				return n
			}
		}
	}
	if count := drainCount(); count != 1 {
		t.Fatalf("expected exactly 1 broadcast on first N15 close, got %d", count)
	}

	// Second call must skip already-done ended session with zero broadcasts.
	srv.completeAndCloseTaskSession(task, nil)
	if count := drainCount(); count != 0 {
		t.Fatalf("expected 0 broadcasts on repeat N15 close, got %d", count)
	}
}
