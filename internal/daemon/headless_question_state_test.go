package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"ackbar/internal/agent"
	"ackbar/internal/agents/antigravity"
	"ackbar/internal/agents/claude"
)

func TestGetInFlightTurnSnapshot_BlockedAndTerminalStates(t *testing.T) {
	tmpHome := t.TempDir()
	t.Setenv("HOME", tmpHome)
	db, err := InitDB(filepath.Join(t.TempDir(), "snap.db"))
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	defer db.Close()
	srv, err := NewServerWithPlugins(db, antigravity.New(), claude.New())
	if err != nil {
		t.Fatalf("NewServerWithPlugins: %v", err)
	}

	now := time.Now().UTC()
	sessID := "claude-code:local:11111111-2222-4333-8444-555555555555"
	nativeID := "11111111-2222-4333-8444-555555555555"
	sess := newTestHeadlessSession(sessID, nativeID, tmpHome, StateBlocked)
	sess.Blocked = &Blocked{Kind: BlockQuestion, Question: "Pick storage?", Options: []string{"SQLite", "Postgres"}, Since: now}

	t.Run("live blocked stdio-control spool keeps IsActive false", func(t *testing.T) {
		runDir := t.TempDir()
		turnID := "turn_blocked_1"
		spoolPath := filepath.Join(runDir, turnID+".ndjson")
		metaPath := filepath.Join(runDir, turnID+".meta.json")
		w, err := OpenTurnSpoolWriter(spoolPath, turnID)
		if err != nil {
			t.Fatalf("OpenTurnSpoolWriter: %v", err)
		}
		_, _ = w.Append(ChatStreamEvent{SessionID: sessID, TurnID: turnID, Type: "turn_start", Text: "Choose DB", Timestamp: now})
		_, _ = w.Append(ChatStreamEvent{SessionID: sessID, TurnID: turnID, Type: "interactive_block", ToolName: "AskUserQuestion", Blocked: sess.Blocked, Timestamp: now.Add(time.Second)})
		_ = w.Close()

		meta := &TurnSpoolMeta{
			TurnID: turnID, SessionID: sessID, NativeID: nativeID, Agent: "claude-code", Prompt: "Choose DB",
			SpoolPath: spoolPath, MetaPath: metaPath, StartedAt: now, Status: "blocked",
			PendingControl: &PendingControlRequest{RequestID: "req_1", ToolName: "AskUserQuestion", Blocked: sess.Blocked},
		}
		_ = WriteTurnSpoolMeta(metaPath, meta)

		srv.headless.mu.Lock()
		srv.headless.sessionSpools[sessID] = meta
		srv.headless.activeTurns[sessID] = true
		srv.headless.blockedControlTurns[sessID] = true
		srv.headless.interactiveBlocks[sessID] = sess.Blocked
		srv.headless.mu.Unlock()
		t.Cleanup(func() {
			srv.headless.mu.Lock()
			delete(srv.headless.sessionSpools, sessID)
			delete(srv.headless.activeTurns, sessID)
			delete(srv.headless.blockedControlTurns, sessID)
			delete(srv.headless.interactiveBlocks, sessID)
			srv.headless.mu.Unlock()
		})

		snap := srv.headless.GetInFlightTurnSnapshot(sess, sessID, nativeID, "claude-code")
		if snap == nil || snap.IsActive || snap.Blocked == nil || snap.Blocked.Question != "Pick storage?" || snap.LastSeq != 2 {
			t.Fatalf("expected IsActive=false, Blocked populated, LastSeq=2, got %+v", snap)
		}
	})

	t.Run("fallback populates Blocked when spool lacked interactive_block", func(t *testing.T) {
		runDir := t.TempDir()
		turnID := "turn_blocked_fallback"
		spoolPath := filepath.Join(runDir, turnID+".ndjson")
		metaPath := filepath.Join(runDir, turnID+".meta.json")
		w, err := OpenTurnSpoolWriter(spoolPath, turnID)
		if err != nil {
			t.Fatalf("OpenTurnSpoolWriter: %v", err)
		}
		_, _ = w.Append(ChatStreamEvent{SessionID: sessID, TurnID: turnID, Type: "turn_start", Text: "Choose DB", Timestamp: now})
		_ = w.Close()

		meta := &TurnSpoolMeta{
			TurnID: turnID, SessionID: sessID, NativeID: nativeID, Agent: "claude-code", Prompt: "Choose DB",
			SpoolPath: spoolPath, MetaPath: metaPath, StartedAt: now, Status: "running",
		}
		_ = WriteTurnSpoolMeta(metaPath, meta)

		srv.headless.mu.Lock()
		srv.headless.sessionSpools[sessID] = meta
		srv.headless.activeTurns[sessID] = true
		srv.headless.mu.Unlock()
		t.Cleanup(func() {
			srv.headless.mu.Lock()
			delete(srv.headless.sessionSpools, sessID)
			delete(srv.headless.activeTurns, sessID)
			srv.headless.mu.Unlock()
		})

		snap := srv.headless.GetInFlightTurnSnapshot(sess, sessID, nativeID, "claude-code")
		if snap == nil || snap.IsActive || snap.Blocked == nil || snap.Blocked.Question != "Pick storage?" {
			t.Fatalf("expected fallback Blocked from sess with IsActive=false, got %+v", snap)
		}
	})

	t.Run("terminal spool keeps IsActive false even while activeTurns still true", func(t *testing.T) {
		runDir := t.TempDir()
		turnID := "turn_terminal_empty"
		spoolPath := filepath.Join(runDir, turnID+".ndjson")
		metaPath := filepath.Join(runDir, turnID+".meta.json")
		w, err := OpenTurnSpoolWriter(spoolPath, turnID)
		if err != nil {
			t.Fatalf("OpenTurnSpoolWriter: %v", err)
		}
		_, _ = w.Append(ChatStreamEvent{SessionID: sessID, TurnID: turnID, Type: "turn_start", Text: "Run task", Timestamp: now})
		_, _ = w.Append(ChatStreamEvent{SessionID: sessID, TurnID: turnID, Type: "turn_complete", Timestamp: now.Add(time.Second)})
		_ = w.Close()

		meta := &TurnSpoolMeta{
			TurnID: turnID, SessionID: sessID, NativeID: nativeID, Agent: "claude-code", Prompt: "Run task",
			SpoolPath: spoolPath, MetaPath: metaPath, StartedAt: now, Status: "running",
		}
		_ = WriteTurnSpoolMeta(metaPath, meta)

		srv.headless.mu.Lock()
		srv.headless.sessionSpools[sessID] = meta
		srv.headless.activeTurns[sessID] = true
		srv.headless.mu.Unlock()
		t.Cleanup(func() {
			srv.headless.mu.Lock()
			delete(srv.headless.sessionSpools, sessID)
			delete(srv.headless.activeTurns, sessID)
			srv.headless.mu.Unlock()
		})

		idleSess := newTestHeadlessSession(sessID, nativeID, tmpHome, StateWorking)
		snap := srv.headless.GetInFlightTurnSnapshot(idleSess, sessID, nativeID, "claude-code")
		if snap == nil || snap.IsActive {
			t.Fatalf("expected terminal spool to force IsActive=false, got %+v", snap)
		}
	})

	t.Run("superseded blocked turn forces IsActive false and Blocked nil", func(t *testing.T) {
		runDir := t.TempDir()
		turnID := "turn_superseded_blk"
		spoolPath := filepath.Join(runDir, turnID+".ndjson")
		metaPath := filepath.Join(runDir, turnID+".meta.json")
		w, err := OpenTurnSpoolWriter(spoolPath, turnID)
		if err != nil {
			t.Fatalf("OpenTurnSpoolWriter: %v", err)
		}
		_, _ = w.Append(ChatStreamEvent{SessionID: sessID, TurnID: turnID, Type: "turn_start", Text: "Old prompt", Timestamp: now})
		_, _ = w.Append(ChatStreamEvent{SessionID: sessID, TurnID: turnID, Type: "interactive_block", Blocked: sess.Blocked, Timestamp: now.Add(time.Second)})
		_ = w.Close()

		meta := &TurnSpoolMeta{
			TurnID: turnID, SessionID: sessID, NativeID: nativeID, Agent: "claude-code", Prompt: "Old prompt",
			SpoolPath: spoolPath, MetaPath: metaPath, StartedAt: now, Status: "blocked",
			PendingControl: &PendingControlRequest{RequestID: "req_old", ToolName: "AskUserQuestion", Blocked: sess.Blocked},
		}
		_ = WriteTurnSpoolMeta(metaPath, meta)

		srv.headless.mu.Lock()
		srv.headless.sessionSpools[sessID] = meta
		srv.headless.supersededTurns[turnID] = true
		srv.headless.blockedControlTurns[sessID] = true
		srv.headless.mu.Unlock()
		t.Cleanup(func() {
			srv.headless.mu.Lock()
			delete(srv.headless.sessionSpools, sessID)
			delete(srv.headless.supersededTurns, turnID)
			delete(srv.headless.blockedControlTurns, sessID)
			srv.headless.mu.Unlock()
		})

		snap := srv.headless.GetInFlightTurnSnapshot(sess, sessID, nativeID, "claude-code")
		if snap == nil || snap.IsActive || snap.Blocked != nil {
			t.Fatalf("expected superseded turn to clear Blocked and keep IsActive=false, got %+v", snap)
		}
	})

	t.Run("completed non-stdio spool without active block owner clears historical Blocked", func(t *testing.T) {
		runDir := t.TempDir()
		turnID := "turn_completed_after_block"
		spoolPath := filepath.Join(runDir, turnID+".ndjson")
		metaPath := filepath.Join(runDir, turnID+".meta.json")
		w, err := OpenTurnSpoolWriter(spoolPath, turnID)
		if err != nil {
			t.Fatalf("OpenTurnSpoolWriter: %v", err)
		}
		_, _ = w.Append(ChatStreamEvent{SessionID: sessID, TurnID: turnID, Type: "turn_start", Text: "Old prompt", Timestamp: now})
		_, _ = w.Append(ChatStreamEvent{SessionID: sessID, TurnID: turnID, Type: "interactive_block", Blocked: sess.Blocked, Timestamp: now.Add(time.Second)})
		_ = w.Close()

		meta := &TurnSpoolMeta{
			TurnID: turnID, SessionID: sessID, NativeID: nativeID, Agent: "claude-code", Prompt: "Old prompt",
			SpoolPath: spoolPath, MetaPath: metaPath, StartedAt: now, FinishedAt: now.Add(2 * time.Second), Status: "completed",
		}
		_ = WriteTurnSpoolMeta(metaPath, meta)

		srv.headless.mu.Lock()
		srv.headless.sessionSpools[sessID] = meta
		srv.headless.mu.Unlock()
		t.Cleanup(func() {
			srv.headless.mu.Lock()
			delete(srv.headless.sessionSpools, sessID)
			srv.headless.mu.Unlock()
		})

		idleSess := newTestHeadlessSession(sessID, nativeID, tmpHome, StateIdle)
		snap := srv.headless.GetInFlightTurnSnapshot(idleSess, sessID, nativeID, "claude-code")
		if snap == nil || snap.IsActive || snap.Blocked != nil {
			t.Fatalf("expected dismissed/completed spool without owner to clear historical Blocked, got %+v", snap)
		}
	})

	t.Run("scheduled rate limit session block overrides stale spool options and reset time", func(t *testing.T) {
		runDir := t.TempDir()
		turnID := "turn_rl_scheduled"
		spoolPath := filepath.Join(runDir, turnID+".ndjson")
		metaPath := filepath.Join(runDir, turnID+".meta.json")
		oldReset := now.Add(10 * time.Minute)
		newReset := now.Add(1 * time.Hour)
		spoolRL := &Blocked{
			Kind: BlockRateLimit, Reason: "Quota limit", ResetAt: &oldReset,
			Options: []string{"Resume at old", "Resume in 1h"}, Since: now,
		}
		w, err := OpenTurnSpoolWriter(spoolPath, turnID)
		if err != nil {
			t.Fatalf("OpenTurnSpoolWriter: %v", err)
		}
		_, _ = w.Append(ChatStreamEvent{SessionID: sessID, TurnID: turnID, Type: "turn_start", Text: "Run", Timestamp: now})
		_, _ = w.Append(ChatStreamEvent{SessionID: sessID, TurnID: turnID, Type: "interactive_block", Blocked: spoolRL, Timestamp: now.Add(time.Second)})
		_ = w.Close()

		meta := &TurnSpoolMeta{
			TurnID: turnID, SessionID: sessID, NativeID: nativeID, Agent: "claude-code", Prompt: "Run",
			SpoolPath: spoolPath, MetaPath: metaPath, StartedAt: now, Status: "completed",
		}
		_ = WriteTurnSpoolMeta(metaPath, meta)

		srv.headless.mu.Lock()
		srv.headless.sessionSpools[sessID] = meta
		srv.headless.mu.Unlock()
		t.Cleanup(func() {
			srv.headless.mu.Lock()
			delete(srv.headless.sessionSpools, sessID)
			srv.headless.mu.Unlock()
		})

		schedSess := newTestHeadlessSession(sessID, nativeID, tmpHome, StateBlocked)
		schedSess.Blocked = &Blocked{Kind: BlockRateLimit, Reason: "Quota limit", ResetAt: &newReset, Options: nil, Since: now}
		snap := srv.headless.GetInFlightTurnSnapshot(schedSess, sessID, nativeID, "claude-code")
		if snap == nil || snap.IsActive || snap.Blocked == nil {
			t.Fatalf("expected scheduled rate-limit snap, got %+v", snap)
		}
		if len(snap.Blocked.Options) != 0 || snap.Blocked.ResetAt == nil || !snap.Blocked.ResetAt.Equal(newReset) {
			t.Fatalf("expected updated sess.Blocked (empty options, newReset), got options=%v resetAt=%v", snap.Blocked.Options, snap.Blocked.ResetAt)
		}
	})
}

func TestMergeInFlightSpoolIntoTranscript_LiveBlockedEmitsBlockedWithoutWorking(t *testing.T) {
	tmpHome := t.TempDir()
	t.Setenv("HOME", tmpHome)
	db, err := InitDB(filepath.Join(t.TempDir(), "transcript.db"))
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	defer db.Close()
	srv, err := NewServerWithPlugins(db, antigravity.New(), claude.New())
	if err != nil {
		t.Fatalf("NewServerWithPlugins: %v", err)
	}

	now := time.Now().UTC()
	nativeID := "22222222-3333-4444-8555-666666666666"
	sessID := "claude-code:local:" + nativeID
	cwd := filepath.Join(tmpHome, "repo")
	_ = os.MkdirAll(cwd, 0o755)
	blocked := &Blocked{
		Kind:     BlockQuestion,
		Question: "Which DB engine?",
		Options:  []string{"SQLite", "Postgres"},
		Questions: []BlockedQuestion{
			{Question: "Which DB engine?", Header: "DB", Options: []string{"SQLite", "Postgres"}},
		},
		Since: now,
	}
	sess := newTestHeadlessSession(sessID, nativeID, cwd, StateBlocked)
	sess.Blocked = blocked
	if err := db.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}

	runDir := t.TempDir()
	turnID := "turn_blocked_replay"
	spoolPath := filepath.Join(runDir, turnID+".ndjson")
	metaPath := filepath.Join(runDir, turnID+".meta.json")
	w, err := OpenTurnSpoolWriter(spoolPath, turnID)
	if err != nil {
		t.Fatalf("OpenTurnSpoolWriter: %v", err)
	}
	_, _ = w.Append(ChatStreamEvent{SessionID: sessID, TurnID: turnID, Type: "turn_start", Text: "Set up persistence", Timestamp: now})
	_, _ = w.Append(ChatStreamEvent{SessionID: sessID, TurnID: turnID, Type: "text_delta", Text: "Let me ask you first.", Timestamp: now.Add(10 * time.Millisecond)})
	_, _ = w.Append(ChatStreamEvent{
		SessionID: sessID, TurnID: turnID, Type: "tool_start", ToolName: "AskUserQuestion",
		ToolInput: map[string]any{"questions": []any{map[string]any{"question": "Which DB engine?"}}},
		Timestamp: now.Add(20 * time.Millisecond),
	})
	_, _ = w.Append(ChatStreamEvent{SessionID: sessID, TurnID: turnID, Type: "interactive_block", ToolName: "AskUserQuestion", Blocked: blocked, Timestamp: now.Add(30 * time.Millisecond)})
	_ = w.Close()

	meta := &TurnSpoolMeta{
		TurnID: turnID, SessionID: sessID, NativeID: nativeID, Agent: "claude-code", Cwd: cwd, Prompt: "Set up persistence",
		SpoolPath: spoolPath, MetaPath: metaPath, StartedAt: now, Status: "blocked",
		PendingControl: &PendingControlRequest{RequestID: "req_db", ToolName: "AskUserQuestion", Blocked: blocked},
	}
	_ = WriteTurnSpoolMeta(metaPath, meta)

	srv.headless.mu.Lock()
	srv.headless.sessionSpools[sessID] = meta
	srv.headless.activeTurns[sessID] = true
	srv.headless.blockedControlTurns[sessID] = true
	srv.headless.interactiveBlocks[sessID] = blocked
	srv.headless.mu.Unlock()

	t.Run("synthetic empty transcript emits in_flight_turn with blocked and active=false", func(t *testing.T) {
		rec := httptest.NewRecorder()
		srv.handleSessionTranscript(rec, httptest.NewRequest(http.MethodGet, "/v1/sessions/transcript?id="+sessID+"&format=json", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
		var resp map[string]interface{}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if resp["active_prompt"] != nil {
			t.Fatalf("expected no active_prompt when blocked, got %+v", resp["active_prompt"])
		}
		ift, ok := resp["in_flight_turn"].(map[string]interface{})
		if !ok || ift["active"] != false || ift["turn_id"] != turnID || ift["last_seq"] != float64(4) || ift["blocked"] == nil {
			t.Fatalf("unexpected in_flight_turn: %+v", resp["in_flight_turn"])
		}
	})

	t.Run("flushed jsonl pre-question content still emits blocked in_flight_turn in json and ndjson", func(t *testing.T) {
		projDir := filepath.Join(tmpHome, ".claude", "projects", strings.ReplaceAll(cwd, "/", "-"))
		_ = os.MkdirAll(projDir, 0o755)
		ts := now.Format(time.RFC3339)
		jsonl := fmt.Sprintf(
			"{\"type\":\"user\",\"sessionId\":%q,\"timestamp\":%q,\"message\":{\"role\":\"user\",\"content\":\"Set up persistence\"}}\n"+
				"{\"type\":\"assistant\",\"sessionId\":%q,\"timestamp\":%q,\"message\":{\"content\":[{\"type\":\"text\",\"text\":\"Let me ask you first.\"},{\"type\":\"tool_use\",\"name\":\"AskUserQuestion\",\"input\":{\"questions\":[{\"question\":\"Which DB engine?\"}]}}]}}\n",
			nativeID, ts, nativeID, ts,
		)
		_ = os.WriteFile(filepath.Join(projDir, nativeID+".jsonl"), []byte(jsonl), 0o644)

		recJSON := httptest.NewRecorder()
		srv.handleSessionTranscript(recJSON, httptest.NewRequest(http.MethodGet, "/v1/sessions/transcript?id="+sessID+"&format=json", nil))
		var resp map[string]interface{}
		_ = json.Unmarshal(recJSON.Body.Bytes(), &resp)
		if resp["active_prompt"] != nil {
			t.Fatalf("expected no active_prompt, got %+v", resp["active_prompt"])
		}
		ift, ok := resp["in_flight_turn"].(map[string]interface{})
		if !ok || ift["active"] != false || ift["turn_id"] != turnID || ift["last_seq"] != float64(4) || ift["blocked"] == nil {
			t.Fatalf("expected in_flight_turn even with flushed jsonl, got %+v", resp["in_flight_turn"])
		}
		msgs, _ := resp["messages"].([]interface{})
		if len(msgs) != 2 {
			t.Fatalf("expected 2 deduplicated messages, got %d (%+v)", len(msgs), msgs)
		}
		asstMsg := msgs[1].(map[string]interface{})
		if inF, _ := asstMsg["in_flight"].(bool); inF {
			t.Fatalf("expected assistant message in_flight=false when blocked")
		}

		recND := httptest.NewRecorder()
		srv.handleSessionTranscript(recND, httptest.NewRequest(http.MethodGet, "/v1/sessions/transcript?id="+sessID+"&format=ndjson", nil))
		firstLine := strings.SplitN(recND.Body.String(), "\n", 2)[0]
		var ndMeta map[string]interface{}
		if err := json.Unmarshal([]byte(firstLine), &ndMeta); err != nil {
			t.Fatalf("decode ndjson meta: %v", err)
		}
		if ndMeta["active_prompt"] != nil {
			t.Fatalf("expected no active_prompt in ndjson meta, got %+v", ndMeta["active_prompt"])
		}
		ndIFT, ok := ndMeta["in_flight_turn"].(map[string]interface{})
		if !ok || ndIFT["active"] != false || ndIFT["turn_id"] != turnID || ndIFT["last_seq"] != float64(4) || ndIFT["blocked"] == nil {
			t.Fatalf("unexpected ndjson in_flight_turn: %+v", ndMeta["in_flight_turn"])
		}
	})

	t.Run("newer completed turn on disk suppresses stale blocked spool", func(t *testing.T) {
		laterTS := now.Add(10 * time.Second)
		disk := &Transcript{
			SessionID: sessID,
			Agent:     "claude-code",
			Messages: []TranscriptMessage{
				{Role: "user", Content: "Newer turn prompt", Timestamp: laterTS},
				{Role: "assistant", Content: "Completed newer turn.", Timestamp: laterTS.Add(time.Second)},
			},
		}
		_, payload := srv.mergeInFlightSpoolIntoTranscript(disk, sess, sessID, nativeID, "claude-code", cwd)
		if payload != nil {
			t.Fatalf("expected stale blocked payload suppressed after newer completed turn on disk, got %+v", payload)
		}
	})

	t.Run("dismissed or unowned spool does not emit blocked in empty transcript payload", func(t *testing.T) {
		runDir2 := t.TempDir()
		turn2 := "turn_dismissed_auth"
		spool2 := filepath.Join(runDir2, turn2+".ndjson")
		meta2Path := filepath.Join(runDir2, turn2+".meta.json")
		w2, err := OpenTurnSpoolWriter(spool2, turn2)
		if err != nil {
			t.Fatalf("OpenTurnSpoolWriter: %v", err)
		}
		_, _ = w2.Append(ChatStreamEvent{SessionID: sessID, TurnID: turn2, Type: "turn_start", Text: "Run auth step", Timestamp: now})
		_, _ = w2.Append(ChatStreamEvent{
			SessionID: sessID, TurnID: turn2, Type: "interactive_block",
			Blocked:   &Blocked{Kind: BlockAuth, Reason: "Auth needed", Since: now},
			Timestamp: now.Add(time.Second),
		})
		_ = w2.Close()

		meta2 := &TurnSpoolMeta{
			TurnID: turn2, SessionID: sessID, NativeID: nativeID, Agent: "claude-code", Cwd: cwd, Prompt: "Run auth step",
			SpoolPath: spool2, MetaPath: meta2Path, StartedAt: now, Status: "running",
		}
		_ = WriteTurnSpoolMeta(meta2Path, meta2)

		srv.headless.mu.Lock()
		srv.headless.sessionSpools[sessID] = meta2
		delete(srv.headless.activeTurns, sessID)
		delete(srv.headless.blockedControlTurns, sessID)
		delete(srv.headless.interactiveBlocks, sessID)
		srv.headless.mu.Unlock()

		idleSess := newTestHeadlessSession(sessID, nativeID, cwd, StateIdle)
		_, payload := srv.mergeInFlightSpoolIntoTranscript(&Transcript{SessionID: sessID, Agent: "claude-code", Messages: []TranscriptMessage{}}, idleSess, sessID, nativeID, "claude-code", cwd)
		if payload != nil && payload["blocked"] != nil {
			t.Fatalf("expected payload blocked to be nil when !liveBlocked, got %+v", payload)
		}
	})
}

func TestDaemonBlockPreservation_SubagentHooksAndScannerGrace(t *testing.T) {
	tmpHome := t.TempDir()
	t.Setenv("HOME", tmpHome)
	db, err := InitDB(filepath.Join(t.TempDir(), "preserve.db"))
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	defer db.Close()
	srv, err := NewServerWithPlugins(db, antigravity.New(), claude.New())
	if err != nil {
		t.Fatalf("NewServerWithPlugins: %v", err)
	}

	now := time.Now()
	parentNative := "33333333-4444-4555-8666-777777777777"
	subNative := "44444444-5555-4666-8777-888888888888"
	cwd := filepath.Join(tmpHome, "repo")
	_ = os.MkdirAll(cwd, 0o755)
	parentID := "antigravity:" + srv.HostName() + ":" + parentNative
	parentBlock := &Blocked{Kind: BlockQuestion, Question: "Confirm?", Since: now}
	parentSess := newTestHeadlessSession(parentID, parentNative, cwd, StateBlocked)
	parentSess.Agent = "antigravity"
	parentSess.Host = srv.HostName()
	parentSess.Blocked = parentBlock
	parentSess.Activity = "Waiting for user response"
	parentSess.LastStateChangeAt = now
	if err := db.SaveSession(parentSess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}

	// Create Antigravity subagent artifact on disk so IsSubagentSession, ResolveSubagentParent, and ListActiveSubagents detect subNative.
	parentBrain := filepath.Join(tmpHome, ".gemini", "antigravity", "brain", parentNative)
	_ = os.MkdirAll(filepath.Join(parentBrain, ".system_generated", "logs"), 0o755)
	_ = os.MkdirAll(filepath.Join(parentBrain, ".system_generated", "subagents"), 0o755)
	_ = os.WriteFile(filepath.Join(parentBrain, ".system_generated", "logs", "transcript.jsonl"),
		[]byte(`{"step_index":0,"type":"USER_INPUT","source":"USER_EXPLICIT","content":"Main task","created_at":"`+now.UTC().Format(time.RFC3339)+`"}`+"\n"), 0o644)
	_ = os.WriteFile(filepath.Join(parentBrain, ".system_generated", "subagents", subNative+".json"),
		[]byte(`{"conversationId":"`+subNative+`","subagentDescriptor":{"typeName":"explore","role":"Explore"},"state":"RUNNING"}`), 0o644)
	subLogs := filepath.Join(tmpHome, ".gemini", "antigravity", "brain", subNative, ".system_generated", "logs")
	_ = os.MkdirAll(subLogs, 0o755)
	_ = os.WriteFile(filepath.Join(subLogs, "transcript.jsonl"), []byte(`{"step_index":1,"type":"PLANNER_RESPONSE","content":"reading"}`+"\n"), 0o644)

	subCh := make(chan *Session, 4)
	srv.subMutex.Lock()
	srv.subscribers[subCh] = true
	srv.subMutex.Unlock()
	defer func() {
		srv.subMutex.Lock()
		delete(srv.subscribers, subCh)
		srv.subMutex.Unlock()
	}()

	// Subagent sends non-blocked PostToolUse while parent itself owns StateBlocked (not in blockedBySubagent)
	srv.processParsedHookEvent(&Event{
		Agent:       "antigravity",
		NativeID:    subNative,
		Cwd:         cwd,
		EventName:   "PostToolUse",
		ToolName:    "Read",
		State:       StateWorking,
		Activity:    "Reading file",
		LastEventAt: time.Now(),
	}, "PostToolUse", srv.HostName(), "", false)

	var bcastParent *Session
	select {
	case bcastParent = <-subCh:
	default:
		t.Fatal("expected broadcasted parent session")
	}
	if bcastParent.RunningSubagents != 1 {
		t.Fatalf("expected RunningSubagents=1 on broadcasted parent, got %d", bcastParent.RunningSubagents)
	}

	gotParent, err := db.GetSession(parentID)
	if err != nil || gotParent == nil {
		t.Fatalf("GetSession: %v", err)
	}
	if gotParent.State != StateBlocked || gotParent.Blocked == nil || gotParent.Blocked.Question != "Confirm?" || gotParent.Activity != "Waiting for user response" {
		t.Fatalf("expected parent block preserved across subagent hook, got state=%v blocked=%+v activity=%q", gotParent.State, gotParent.Blocked, gotParent.Activity)
	}

	// Subagent-owned block in blockedBySubagent still clears back to StateWorking when that subagent resumes
	srv.blockedBySubagent.Store(parentID, subNative)
	srv.processParsedHookEvent(&Event{
		Agent:       "antigravity",
		NativeID:    subNative,
		Cwd:         cwd,
		EventName:   "PostToolUse",
		ToolName:    "Read",
		State:       StateWorking,
		Activity:    "Reading file",
		LastEventAt: time.Now(),
	}, "PostToolUse", srv.HostName(), "", false)
	gotSubCleared, _ := db.GetSession(parentID)
	if gotSubCleared.State != StateWorking || gotSubCleared.Blocked != nil {
		t.Fatalf("expected subagent-owned block to clear when blocking subagent resumes, got state=%v blocked=%+v", gotSubCleared.State, gotSubCleared.Blocked)
	}
	gotSubCleared.State = StateBlocked
	gotSubCleared.Blocked = parentBlock
	gotSubCleared.Activity = "Waiting for user response"
	_ = db.SaveSession(gotSubCleared)

	// applyHookStateTransition preserves StateBlocked when HasInteractiveBlock is true (even if IsBlockedControl is false)
	srv.headless.setInteractiveBlock(parentID, parentBlock)
	srv.headless.mu.Lock()
	srv.headless.activeTurns[parentID] = true
	srv.headless.mu.Unlock()
	srv.processParsedHookEvent(&Event{
		Agent:       "antigravity",
		NativeID:    parentNative,
		Cwd:         cwd,
		EventName:   "PostToolUse",
		ToolName:    "Read",
		State:       StateWorking,
		Activity:    "Thinking...",
		LastEventAt: time.Now(),
	}, "PostToolUse", srv.HostName(), "", false)
	gotParent2, _ := db.GetSession(parentID)
	if gotParent2.State != StateBlocked || gotParent2.Blocked == nil {
		t.Fatalf("expected HasInteractiveBlock to preserve StateBlocked across PostToolUse hook, got state=%v blocked=%+v", gotParent2.State, gotParent2.Blocked)
	}

	// verifyHeadlessLiveness preserves StateBlocked when HasInteractiveBlock is true
	srv.verifyHeadlessLiveness([]*Session{gotParent2})
	if gotParent2.State != StateBlocked {
		t.Fatalf("expected verifyHeadlessLiveness to preserve StateBlocked with HasInteractiveBlock, got %v", gotParent2.State)
	}

	// Clear HasInteractiveBlock & verify 5s PreToolUse grace window in verifyHeadlessLiveness and refreshExistingSessions
	srv.headless.takeInteractiveBlock(parentID)
	gotParent2.Blocked = &Blocked{Kind: BlockQuestion, Question: "Grace?", Since: time.Now()}
	gotParent2.LastStateChangeAt = gotParent2.Blocked.Since
	gotParent2.State = StateBlocked
	srv.verifyHeadlessLiveness([]*Session{gotParent2})
	if gotParent2.State != StateBlocked {
		t.Fatalf("expected 5s grace window in verifyHeadlessLiveness to preserve StateBlocked, got %v", gotParent2.State)
	}

	// Once >5s passes without IsBlockedControl or HasInteractiveBlock, scanner restores StateWorking
	scanState := &ScanState{
		hostName:         srv.HostName(),
		existingSessions: []*Session{gotParent2},
	}
	srv.refreshExistingSessions(t.Context(), scanState)
	if gotParent2.State != StateBlocked {
		t.Fatalf("expected 5s grace window in refreshExistingSessions to preserve StateBlocked, got %v", gotParent2.State)
	}

	gotParent2.Blocked.Since = time.Now().Add(-10 * time.Second)
	gotParent2.LastStateChangeAt = gotParent2.Blocked.Since
	_ = db.SaveSession(gotParent2)
	srv.refreshExistingSessions(t.Context(), scanState)
	if gotParent2.State != StateWorking {
		t.Fatalf("expected expired grace window in refreshExistingSessions to transition to StateWorking, got %v", gotParent2.State)
	}
}

func TestHandleRespond_StaleRequestIDRejectsBeforeAuthBrokerCancel(t *testing.T) {
	tmpHome := t.TempDir()
	t.Setenv("HOME", tmpHome)
	db, err := InitDB(filepath.Join(t.TempDir(), "respond.db"))
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	defer db.Close()
	srv, err := NewServerWithPlugins(db, antigravity.New(), claude.New())
	if err != nil {
		t.Fatalf("NewServerWithPlugins: %v", err)
	}

	now := time.Now().UTC()
	cases := []struct {
		name     string
		nativeID string
		engine   string
		tmuxName string
		blocked  *Blocked
		action   string
		value    string
	}{
		{
			name:     "BlockAuth",
			nativeID: "aaaaaaaa-1111-4111-8111-111111111111",
			engine:   EngineHeadless,
			blocked:  &Blocked{Kind: BlockAuth, Reason: "Auth needed", RequestID: "req_auth_cur", Since: now},
			action:   "dismiss",
			value:    "",
		},
		{
			name:     "BlockRateLimit",
			nativeID: "bbbbbbbb-2222-4222-8222-222222222222",
			engine:   EngineHeadless,
			blocked:  &Blocked{Kind: BlockRateLimit, Reason: "Rate limited", RequestID: "req_rl_cur", Options: []string{"Resume in 1h"}, Since: now},
			action:   "resume",
			value:    "Resume in 1h",
		},
		{
			name:     "NonHeadlessTmux",
			nativeID: "cccccccc-3333-4333-8333-333333333333",
			engine:   EngineTmux,
			tmuxName: "",
			blocked:  &Blocked{Kind: BlockQuestion, Question: "Proceed?", RequestID: "req_tmux_cur", Options: []string{"Yes"}, Since: now},
			action:   "answer",
			value:    "Yes",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sessID := "claude-code:local:" + tc.nativeID
			sess := newTestHeadlessSession(sessID, tc.nativeID, tmpHome, StateBlocked)
			sess.EngineType = tc.engine
			sess.Managed = tc.engine == EngineHeadless
			sess.TmuxName = tc.tmuxName
			sess.Blocked = tc.blocked
			if err := db.SaveSession(sess); err != nil {
				t.Fatalf("SaveSession: %v", err)
			}

			cancelled := false
			srv.authBroker.mu.Lock()
			srv.authBroker.activeFlows[sessID] = &AuthFlow{cancel: func() { cancelled = true }}
			srv.authBroker.mu.Unlock()

			staleBody := fmt.Sprintf(`{"id":%q,"action":%q,"value":%q,"request_id":"req_stale"}`, sessID, tc.action, tc.value)
			recStale := httptest.NewRecorder()
			srv.handleRespond(recStale, httptest.NewRequest(http.MethodPost, "/v1/sessions/respond", strings.NewReader(staleBody)))
			if recStale.Code != http.StatusConflict {
				t.Fatalf("expected 409 Conflict for stale request_id, got %d (%s)", recStale.Code, recStale.Body.String())
			}
			if cancelled {
				t.Fatalf("authBroker.CancelSession must NOT run when returning 409 Conflict")
			}

			validBody := fmt.Sprintf(`{"id":%q,"action":%q,"value":%q,"request_id":%q}`, sessID, tc.action, tc.value, tc.blocked.RequestID)
			recValid := httptest.NewRecorder()
			srv.handleRespond(recValid, httptest.NewRequest(http.MethodPost, "/v1/sessions/respond", strings.NewReader(validBody)))
			if recValid.Code != http.StatusOK {
				t.Fatalf("expected 200 OK for matching request_id, got %d (%s)", recValid.Code, recValid.Body.String())
			}
			if !cancelled {
				t.Fatalf("expected authBroker.CancelSession to run after valid request_id")
			}
		})
	}
}

func TestHandleRespond_HeadlessQuestionDismiss(t *testing.T) {
	t.Run("non-control headless BlockQuestion dismiss clears block without RunTurn and rejects stale request_id", func(t *testing.T) {
		tmpHome := t.TempDir()
		t.Setenv("HOME", tmpHome)
		runMarker := filepath.Join(tmpHome, "run_turn_called")
		installScriptMockClaude(t, fmt.Sprintf("touch %q\n", runMarker))

		db, err := InitDB(filepath.Join(t.TempDir(), "dismiss_q.db"))
		if err != nil {
			t.Fatalf("InitDB: %v", err)
		}
		defer db.Close()
		srv := NewServer(db)
		defer srv.headless.ShutdownAllWorkers(time.Second)

		now := time.Now().UTC()
		nativeID := "dddddddd-4444-4444-8444-444444444444"
		sessID := "claude-code:local:" + nativeID
		sess := newTestHeadlessSession(sessID, nativeID, tmpHome, StateBlocked)
		sess.IsUnread = true
		sess.Blocked = &Blocked{
			Kind:      BlockQuestion,
			Question:  "Pick storage engine?",
			Options:   []string{"SQLite", "Postgres"},
			RequestID: "req_q_nonctrl",
			Since:     now,
		}
		if err := db.SaveSession(sess); err != nil {
			t.Fatalf("SaveSession: %v", err)
		}
		srv.headless.setInteractiveBlock(sessID, sess.Blocked)
		srv.headless.SetQueuePaused(sessID, true)

		staleBody := fmt.Sprintf(`{"id":%q,"action":"dismiss","answer":"","request_id":"req_q_stale"}`, sessID)
		recStale := httptest.NewRecorder()
		srv.handleRespond(recStale, httptest.NewRequest(http.MethodPost, "/v1/sessions/respond", strings.NewReader(staleBody)))
		if recStale.Code != http.StatusConflict {
			t.Fatalf("expected 409 Conflict for stale request_id, got %d (%s)", recStale.Code, recStale.Body.String())
		}

		validBody := fmt.Sprintf(`{"id":%q,"action":"dismiss","answer":"","request_id":"req_q_nonctrl"}`, sessID)
		recValid := httptest.NewRecorder()
		srv.handleRespond(recValid, httptest.NewRequest(http.MethodPost, "/v1/sessions/respond", strings.NewReader(validBody)))
		if recValid.Code != http.StatusOK {
			t.Fatalf("expected 200 OK for dismiss, got %d (%s)", recValid.Code, recValid.Body.String())
		}

		var resp map[string]interface{}
		if err := json.Unmarshal(recValid.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode response: %v", err)
		}
		if resp["status"] != "dismissed" || resp["action"] != "dismiss" || resp["state"] != "idle" {
			t.Fatalf("unexpected response payload: %+v", resp)
		}

		cur, err := db.GetSession(sessID)
		if err != nil || cur == nil {
			t.Fatalf("GetSession: %v", err)
		}
		if cur.State != StateIdle || cur.Blocked != nil || cur.Activity != "Question dismissed" || cur.IsUnread {
			t.Fatalf("unexpected persisted session after dismiss: state=%v blocked=%+v activity=%q unread=%v", cur.State, cur.Blocked, cur.Activity, cur.IsUnread)
		}
		if srv.headless.HasInteractiveBlock(sessID) {
			t.Fatalf("expected interactive block cleared after dismiss")
		}
		if srv.headless.IsQueuePaused(sessID) {
			t.Fatalf("expected queue unpaused after dismiss")
		}
		if srv.headless.IsRunning(sessID) {
			t.Fatalf("dismiss must not launch RunTurn")
		}
		time.Sleep(50 * time.Millisecond)
		if _, err := os.Stat(runMarker); err == nil {
			t.Fatalf("RunTurn spawned claude CLI despite dismiss action")
		}
	})

	t.Run("active stdio control AskUserQuestion dismiss sends deny with Question dismissed by user.", func(t *testing.T) {
		tmpDir := t.TempDir()
		t.Setenv("HOME", tmpDir)
		stdinLog := filepath.Join(tmpDir, "q_dismiss.log")
		installScriptMockClaude(t, fmt.Sprintf(`
read -r turn1
echo "$turn1" >> %q
echo '{"type":"control_request","request_id":"req_q_ctrl_dismiss","request":{"subtype":"can_use_tool","tool_name":"AskUserQuestion","tool_use_id":"tu_q_d","input":{"questions":[{"question":"Proceed?"}]}}}'
read -r ctrl1
echo "$ctrl1" >> %q
echo '{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Dismissed."}}'
echo '{"type":"result","result":"Dismissed.","is_error":false}'
read -r hold_line
`, stdinLog, stdinLog))

		db, err := InitDB(filepath.Join(tmpDir, "test.db"))
		if err != nil {
			t.Fatalf("InitDB: %v", err)
		}
		defer db.Close()
		srv := NewServer(db)
		defer srv.headless.ShutdownAllWorkers(time.Second)

		sess := newTestHeadlessSession("claude-code:local:q-ctrl-dismiss", "q-ctrl-dismiss", tmpDir, StateIdle)
		_ = db.SaveSession(sess)
		if err := srv.headless.RunTurn(context.Background(), sess, "Ask me"); err != nil {
			t.Fatalf("RunTurn: %v", err)
		}
		waitForWorkerCond(t, 5*time.Second, "blocked on AskUserQuestion", func() bool {
			cur, _ := db.GetSession(sess.ID)
			return cur != nil && cur.State == StateBlocked && cur.Blocked != nil && cur.Blocked.Kind == BlockQuestion
		})

		rec := postSessionRespond(t, srv, map[string]string{
			"id":         sess.ID,
			"action":     "dismiss",
			"request_id": "req_q_ctrl_dismiss",
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("dismiss /respond status %d: %s", rec.Code, rec.Body.String())
		}
		var resp map[string]interface{}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode response: %v", err)
		}
		if resp["mode"] != "stdio_control" {
			t.Fatalf("expected stdio_control mode response, got %+v", resp)
		}

		waitForWorkerCond(t, 5*time.Second, "turn finalized", func() bool {
			cur, _ := db.GetSession(sess.ID)
			return cur != nil && cur.State == StateIdle && !srv.headless.IsRunning(sess.ID)
		})
		raw := mustReadFile(t, stdinLog)
		if !strings.Contains(raw, `"request_id":"req_q_ctrl_dismiss"`) ||
			!strings.Contains(raw, `"behavior":"deny"`) ||
			!strings.Contains(raw, `"message":"Question dismissed by user."`) {
			t.Fatalf("expected dismiss on AskUserQuestion to send deny with Question dismissed by user., got %s", raw)
		}
	})

	t.Run("AskUserQuestion dismiss codec produces deny Question dismissed by user.", func(t *testing.T) {
		blocked := &Blocked{Kind: BlockQuestion, Question: "Proceed?", RequestID: "req_codec_dismiss"}
		if resolveRespondApproval(blocked, "dismiss", "") {
			t.Fatalf("expected resolveRespondApproval to return false for dismiss")
		}
		ctrl := &PendingControlRequest{
			RequestID: "req_codec_dismiss",
			ToolName:  "AskUserQuestion",
			Blocked:   blocked,
		}
		raw, err := buildControlResponseJSON(ctrl, false, "")
		if err != nil {
			t.Fatalf("buildControlResponseJSON: %v", err)
		}
		s := string(raw)
		if !strings.Contains(s, `"behavior":"deny"`) || !strings.Contains(s, `"message":"Question dismissed by user."`) {
			t.Fatalf("unexpected control_response JSON: %s", s)
		}
	})
}

func TestHeadless_ClearStaleBlockedControlTurns(t *testing.T) {
	tmpHome := t.TempDir()
	t.Setenv("HOME", tmpHome)
	db, err := InitDB(filepath.Join(t.TempDir(), "stale_ctrl.db"))
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	defer db.Close()
	srv, err := NewServerWithPlugins(db, antigravity.New(), claude.New())
	if err != nil {
		t.Fatalf("NewServerWithPlugins: %v", err)
	}

	nativeID := "dddddddd-4444-4444-8444-444444444444"
	sessID := "claude-code:local:" + nativeID
	suffixedID := "claude-code:remote:" + nativeID

	t.Run("clearBlockedControlTurnsLocked clears full ID, bare nativeID, and suffixed keys", func(t *testing.T) {
		srv.headless.setControlBlockState(sessID)
		srv.headless.mu.Lock()
		srv.headless.blockedControlTurns[suffixedID] = true
		srv.headless.mu.Unlock()

		if !srv.headless.IsBlockedControl(sessID) || !srv.headless.IsBlockedControl(nativeID) || !srv.headless.IsBlockedControl(suffixedID) {
			t.Fatal("expected IsBlockedControl true before clear")
		}

		srv.headless.mu.Lock()
		srv.headless.clearBlockedControlTurnsLocked(sessID)
		srv.headless.mu.Unlock()

		if srv.headless.IsBlockedControl(sessID) || srv.headless.IsBlockedControl(nativeID) || srv.headless.IsBlockedControl(suffixedID) {
			t.Fatal("expected IsBlockedControl false after clearBlockedControlTurnsLocked")
		}
	})

	t.Run("finalizeTurnFromSpool clears bare nativeID from blockedControlTurns", func(t *testing.T) {
		runDir := t.TempDir()
		turnID := "turn_finalize_clears_native"
		spoolPath := filepath.Join(runDir, turnID+".ndjson")
		metaPath := filepath.Join(runDir, turnID+".meta.json")
		w, err := OpenTurnSpoolWriter(spoolPath, turnID)
		if err != nil {
			t.Fatalf("OpenTurnSpoolWriter: %v", err)
		}
		_, _ = w.Append(ChatStreamEvent{SessionID: sessID, TurnID: turnID, Type: "turn_start", Text: "Hello", Timestamp: time.Now()})
		_, _ = w.Append(ChatStreamEvent{SessionID: sessID, TurnID: turnID, Type: "turn_complete", Timestamp: time.Now()})
		_ = w.Close()

		meta := &TurnSpoolMeta{
			TurnID: turnID, SessionID: sessID, NativeID: nativeID, Agent: "claude-code",
			SpoolPath: spoolPath, MetaPath: metaPath, StartedAt: time.Now(), Status: "completed",
		}
		_ = WriteTurnSpoolMeta(metaPath, meta)

		sess := newTestHeadlessSession(sessID, nativeID, tmpHome, StateWorking)
		if err := db.SaveSession(sess); err != nil {
			t.Fatalf("SaveSession: %v", err)
		}

		srv.headless.setControlBlockState(sessID)
		srv.headless.mu.Lock()
		srv.headless.activeTurns[sessID] = true
		srv.headless.sessionSpools[sessID] = meta
		srv.headless.mu.Unlock()

		srv.headless.finalizeTurnFromSpool(sess, sessID, meta, nil)

		if srv.headless.IsBlockedControl(sessID) || srv.headless.IsBlockedControl(nativeID) {
			t.Fatal("expected finalizeTurnFromSpool to clear both sessID and bare nativeID from blockedControlTurns")
		}
	})

	t.Run("ClearInteractiveBlockAndWait rate-limit fast path clears blockedControlTurns", func(t *testing.T) {
		rlNative := "eeeeeeee-5555-4555-8555-555555555555"
		rlSessID := "claude-code:local:" + rlNative
		sess := newTestHeadlessSession(rlSessID, rlNative, tmpHome, StateBlocked)
		sess.Blocked = &Blocked{Kind: BlockRateLimit, Reason: "Rate limited", Since: time.Now()}
		if err := db.SaveSession(sess); err != nil {
			t.Fatalf("SaveSession: %v", err)
		}

		srv.headless.setControlBlockState(rlSessID)
		srv.headless.setInteractiveBlock(rlSessID, sess.Blocked)
		srv.headless.mu.Lock()
		srv.headless.warmWorkers[rlSessID] = &warmWorkerHandle{SessionID: rlSessID, NativeID: rlNative}
		srv.headless.mu.Unlock()

		srv.headless.ClearInteractiveBlockAndWait(rlSessID, time.Second)

		if srv.headless.IsBlockedControl(rlSessID) || srv.headless.IsBlockedControl(rlNative) {
			t.Fatal("expected rate-limit fast path to clear blockedControlTurns for sessionID and nativeID")
		}
		if srv.headless.HasInteractiveBlock(rlSessID) {
			t.Fatal("expected rate-limit fast path to clear interactiveBlocks")
		}
	})

	t.Run("migrateSessionKey cleans old bare nativeID when nativeID changes", func(t *testing.T) {
		oldNative := "ffffffff-6666-4666-8666-666666666666"
		newNative := "99999999-7777-4777-8777-777777777777"
		oldID := "claude-code:local:" + oldNative
		newID := "claude-code:local:" + newNative

		srv.headless.setControlBlockState(oldID)
		srv.headless.MigrateSession(oldID, newID)

		if srv.headless.IsBlockedControl(oldID) || srv.headless.IsBlockedControl(oldNative) {
			t.Fatal("expected oldID and oldNative cleared after migration")
		}
		if !srv.headless.IsBlockedControl(newID) || !srv.headless.IsBlockedControl(newNative) {
			t.Fatal("expected newID and newNative marked blocked after migration")
		}
		srv.headless.clearControlBlockState(newID)
	})

	t.Run("RunTurn clears stale blockedControlTurns before launching turn", func(t *testing.T) {
		tmpDir := t.TempDir()
		installScriptMockClaude(t, `
read -r turn1
sleep 0.2
echo '{"type":"result","result":"done","is_error":false}'
`)
		rtNative := "aaaaaaaa-9999-4999-8999-999999999999"
		rtSessID := "claude-code:local:" + rtNative
		sess := newTestHeadlessSession(rtSessID, rtNative, tmpDir, StateIdle)
		if err := db.SaveSession(sess); err != nil {
			t.Fatalf("SaveSession: %v", err)
		}
		defer srv.headless.ShutdownAllWorkers(time.Second)

		srv.headless.setControlBlockState(rtSessID)
		srv.headless.setInteractiveBlock(rtSessID, &Blocked{Kind: BlockQuestion, Question: "Stale?", Since: time.Now()})
		if !srv.headless.IsBlockedControl(rtSessID) || !srv.headless.IsBlockedControl(rtNative) || !srv.headless.HasInteractiveBlock(rtSessID) {
			t.Fatal("expected IsBlockedControl and HasInteractiveBlock true before RunTurn")
		}
		if err := srv.headless.RunTurn(t.Context(), sess, "New turn"); err != nil {
			t.Fatalf("RunTurn: %v", err)
		}
		if srv.headless.IsBlockedControl(rtSessID) || srv.headless.IsBlockedControl(rtNative) || srv.headless.HasInteractiveBlock(rtSessID) {
			t.Fatal("expected RunTurn to clear stale blockedControlTurns and interactiveBlocks immediately on turn start")
		}
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) && srv.headless.IsRunning(rtSessID) {
			time.Sleep(20 * time.Millisecond)
		}
	})

	t.Run("finalizeCrashedTurnSpool clears blockedControlTurns and interactiveBlocks after spool replay", func(t *testing.T) {
		runDir := t.TempDir()
		crashNative := "bbbbbbbb-8888-4888-8888-888888888888"
		crashSessID := "claude-code:local:" + crashNative
		origID := "claude-code:local:orig-" + crashNative
		turnID := "turn_crashed_block"
		spoolPath := filepath.Join(runDir, turnID+".ndjson")
		metaPath := filepath.Join(runDir, turnID+".meta.json")
		w, err := OpenTurnSpoolWriter(spoolPath, turnID)
		if err != nil {
			t.Fatalf("OpenTurnSpoolWriter: %v", err)
		}
		_, _ = w.Append(ChatStreamEvent{SessionID: crashSessID, TurnID: turnID, Type: "turn_start", Text: "Crash", Timestamp: time.Now()})
		_, _ = w.Append(ChatStreamEvent{
			SessionID: crashSessID,
			TurnID:    turnID,
			Type:      "interactive_block",
			Blocked:   &Blocked{Kind: BlockPermission, Reason: "Allow?", Since: time.Now()},
			Timestamp: time.Now(),
		})
		_ = w.Close()

		meta := &TurnSpoolMeta{
			TurnID: turnID, SessionID: crashSessID, OrigSessionID: origID, NativeID: crashNative,
			Agent: "claude-code", SpoolPath: spoolPath, MetaPath: metaPath, StartedAt: time.Now(), Status: "running",
		}
		_ = WriteTurnSpoolMeta(metaPath, meta)
		sess := newTestHeadlessSession(crashSessID, crashNative, tmpHome, StateWorking)
		if err := db.SaveSession(sess); err != nil {
			t.Fatalf("SaveSession: %v", err)
		}

		srv.headless.finalizeCrashedTurnSpool(sess, meta, func(*Session, *TurnSpoolMeta) {})

		if srv.headless.IsBlockedControl(crashSessID) || srv.headless.IsBlockedControl(origID) || srv.headless.IsBlockedControl(crashNative) {
			t.Fatal("expected finalizeCrashedTurnSpool to clear blockedControlTurns for session, origID, and nativeID")
		}
		if srv.headless.HasInteractiveBlock(crashSessID) || srv.headless.HasInteractiveBlock(origID) {
			t.Fatal("expected finalizeCrashedTurnSpool to clear interactiveBlocks for session and origID")
		}
	})

	t.Run("finalizeTurnFromSpool clears interactiveBlocks on IsDone early exit and drains origSessionID on normal exit", func(t *testing.T) {
		runDir := t.TempDir()
		doneNative := "cccccccc-7777-4777-8777-777777777777"
		doneSessID := "claude-code:local:" + doneNative
		doneOrigID := "claude-code:local:orig-" + doneNative
		meta := &TurnSpoolMeta{
			TurnID: "turn_done_early", SessionID: doneSessID, OrigSessionID: doneOrigID, NativeID: doneNative,
			Agent: "claude-code", SpoolPath: filepath.Join(runDir, "done.ndjson"), MetaPath: filepath.Join(runDir, "done.meta.json"),
			StartedAt: time.Now(), Status: "completed",
		}
		doneSess := newTestHeadlessSession(doneSessID, doneNative, tmpHome, StateWorking)
		doneSess.IsDone = true
		if err := db.SaveSession(doneSess); err != nil {
			t.Fatalf("SaveSession: %v", err)
		}
		srv.headless.setInteractiveBlock(doneSessID, &Blocked{Kind: BlockQuestion, Question: "Done?", Since: time.Now()})
		srv.headless.setInteractiveBlock(doneOrigID, &Blocked{Kind: BlockQuestion, Question: "Done?", Since: time.Now()})

		srv.headless.finalizeTurnFromSpool(doneSess, doneOrigID, meta, nil)

		if srv.headless.HasInteractiveBlock(doneSessID) || srv.headless.HasInteractiveBlock(doneOrigID) {
			t.Fatal("expected IsDone early exit to clear interactiveBlocks")
		}

		normNative := "cdcdcdcd-6666-4666-8666-666666666666"
		normSessID := "claude-code:local:" + normNative
		normOrigID := "claude-code:local:orig-" + normNative
		normSpool := filepath.Join(runDir, "norm.ndjson")
		normMetaPath := filepath.Join(runDir, "norm.meta.json")
		w, err := OpenTurnSpoolWriter(normSpool, "turn_norm_drain")
		if err != nil {
			t.Fatalf("OpenTurnSpoolWriter: %v", err)
		}
		_, _ = w.Append(ChatStreamEvent{SessionID: normSessID, TurnID: "turn_norm_drain", Type: "turn_start", Text: "Hi", Timestamp: time.Now()})
		_ = w.Close()
		normMeta := &TurnSpoolMeta{
			TurnID: "turn_norm_drain", SessionID: normSessID, OrigSessionID: normOrigID, NativeID: normNative,
			Agent: "claude-code", SpoolPath: normSpool, MetaPath: normMetaPath, StartedAt: time.Now(), Status: "completed",
		}
		_ = WriteTurnSpoolMeta(normMetaPath, normMeta)
		normSess := newTestHeadlessSession(normSessID, normNative, tmpHome, StateWorking)
		if err := db.SaveSession(normSess); err != nil {
			t.Fatalf("SaveSession: %v", err)
		}
		srv.headless.setInteractiveBlock(normSessID, &Blocked{Kind: BlockQuestion, Question: "Primary?", Since: time.Now()})
		srv.headless.setInteractiveBlock(normOrigID, &Blocked{Kind: BlockQuestion, Question: "Orig?", Since: time.Now()})

		srv.headless.finalizeTurnFromSpool(normSess, normOrigID, normMeta, nil)

		if srv.headless.HasInteractiveBlock(normSessID) || srv.headless.HasInteractiveBlock(normOrigID) {
			t.Fatal("expected normal completion to drain both sessID and origSessionID from interactiveBlocks")
		}
	})

	t.Run("superseded turn hitting finalizeTurnFromSpool does not wipe Turn 2 live interactiveBlocks", func(t *testing.T) {
		runDir := t.TempDir()
		supNative := "dededede-5555-4555-8555-555555555555"
		supSessID := "claude-code:local:" + supNative
		supSess := newTestHeadlessSession(supSessID, supNative, tmpHome, StateBlocked)
		if err := db.SaveSession(supSess); err != nil {
			t.Fatalf("SaveSession: %v", err)
		}

		turn1Meta := &TurnSpoolMeta{
			TurnID: "turn_1", SessionID: supSessID, NativeID: supNative, Agent: "claude-code",
			SpoolPath: filepath.Join(runDir, "turn_1.ndjson"), MetaPath: filepath.Join(runDir, "turn_1.meta.json"),
			StartedAt: time.Now(), Status: "cancelled",
		}
		turn2Meta := &TurnSpoolMeta{
			TurnID: "turn_2", SessionID: supSessID, NativeID: supNative, Agent: "claude-code",
			SpoolPath: filepath.Join(runDir, "turn_2.ndjson"), MetaPath: filepath.Join(runDir, "turn_2.meta.json"),
			StartedAt: time.Now(), Status: "blocked",
		}
		turn2Block := &Blocked{Kind: BlockQuestion, Question: "Turn 2 question?", Since: time.Now()}

		srv.headless.mu.Lock()
		srv.headless.supersededTurns["turn_1"] = true
		srv.headless.sessionSpools[supSessID] = turn2Meta
		srv.headless.interactiveBlocks[supSessID] = turn2Block
		srv.headless.mu.Unlock()

		srv.headless.finalizeTurnFromSpool(supSess, supSessID, turn1Meta, nil)

		gotBlk := srv.headless.GetInteractiveBlock(supSessID)
		if gotBlk == nil || gotBlk.Question != "Turn 2 question?" {
			t.Fatalf("expected Turn 2 interactiveBlock preserved, got %+v", gotBlk)
		}
		srv.headless.clearControlBlockState(supSessID)
	})
}

func TestApplyHookStateTransition_StaleBlockedControlWithoutPayload(t *testing.T) {
	tmpHome := t.TempDir()
	t.Setenv("HOME", tmpHome)
	db, err := InitDB(filepath.Join(t.TempDir(), "hook_stale.db"))
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	defer db.Close()

	var ntfyCount atomic.Int32
	mockNtfy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		ntfyCount.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer mockNtfy.Close()

	srv, err := NewServerWithPlugins(db, antigravity.New(), claude.New())
	if err != nil {
		t.Fatalf("NewServerWithPlugins: %v", err)
	}
	srv.SetNtfyConfig(mockNtfy.URL, "test-topic")

	nativeID := "12121212-3434-4567-8901-232323232323"
	sessID := "claude-code:local:" + nativeID
	sess := newTestHeadlessSession(sessID, nativeID, tmpHome, StateWorking)
	sess.Activity = "Thinking..."
	sess.Blocked = nil
	if err := db.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}

	srv.headless.setControlBlockState(sessID)
	srv.headless.mu.Lock()
	srv.headless.activeTurns[sessID] = true
	srv.headless.mu.Unlock()

	srv.processParsedHookEvent(&Event{
		Agent:       "claude-code",
		NativeID:    nativeID,
		Cwd:         tmpHome,
		EventName:   "PostToolUse",
		ToolName:    "Read",
		State:       StateWorking,
		Activity:    "Reading file",
		LastEventAt: time.Now(),
	}, "PostToolUse", srv.HostName(), "", false)

	got, err := db.GetSession(sessID)
	if err != nil || got == nil {
		t.Fatalf("GetSession: %v", err)
	}
	if got.State != StateWorking {
		t.Fatalf("expected session to stay StateWorking when Blocked and interactiveBlock are nil, got %v", got.State)
	}
	if got.Blocked != nil {
		t.Fatalf("expected nil Blocked, got %+v", got.Blocked)
	}
	time.Sleep(100 * time.Millisecond)
	if gotCount := ntfyCount.Load(); gotCount != 0 {
		t.Fatalf("expected 0 ntfy notifications for stale blockedControlTurns without payload, got %d", gotCount)
	}
}

func TestParseHeadlessStream_IgnoresSidechainEvents(t *testing.T) {
	stream := strings.Join([]string{
		`{"type":"system","subtype":"task_started","task_id":"sub-1","is_backgrounded":true}`,
		`{"type":"content_block_delta","parent_tool_use_id":"toolu_sub_1","index":0,"delta":{"type":"text_delta","text":"Subagent leaked delta"}}`,
		`{"type":"content_block_start","isSidechain":true,"index":1,"content_block":{"type":"tool_use","id":"toolu_sc","name":"Read","input":{"file_path":"a.go"}}}`,
		`{"type":"tool_result","agentId":"agent-42","tool_use_id":"toolu_sc","content":"sidechain output"}`,
		`{"type":"assistant","parent_tool_use_id":"toolu_sub_1","message":{"content":[{"type":"text","text":"Subagent assistant snapshot"}]}}`,
		`{"type":"user","isSidechain":true,"message":{"content":"Sidechain user prompt"}}`,
		`{"type":"assistant","message":{"content":[{"type":"text","text":"Main session reply"}]}}`,
		`{"type":"result","result":"Main session reply","is_error":false}`,
	}, "\n") + "\n"

	var emitted []ChatStreamEvent
	var systemEvents int
	var turnContentCalls int
	lastText, resText, hadErr := parseHeadlessStream("claude-code:local:sidechain-1", strings.NewReader(stream), streamParseHooks{
		emitTurnComplete: true,
		emit: func(evt ChatStreamEvent) {
			emitted = append(emitted, evt)
		},
		onSystemEvent: func(raw map[string]interface{}) {
			systemEvents++
		},
		onTurnContent: func() {
			turnContentCalls++
		},
	})
	if hadErr {
		t.Fatalf("expected hadErr=false")
	}
	if systemEvents != 1 {
		t.Fatalf("expected 1 system event preserved, got %d", systemEvents)
	}
	if turnContentCalls != 2 {
		t.Fatalf("expected onTurnContent only for main assistant + result (2), got %d", turnContentCalls)
	}
	if !strings.Contains(lastText, "Main session reply") || resText != "Main session reply" {
		t.Fatalf("expected main session reply preserved, got last=%q res=%q", lastText, resText)
	}
	if strings.Contains(lastText, "Subagent") || strings.Contains(lastText, "Sidechain") {
		t.Fatalf("expected sidechain text excluded from lastText, got %q", lastText)
	}
	var textDeltas []string
	for _, evt := range emitted {
		if evt.Type == "tool_start" || evt.Type == "tool_result" {
			t.Fatalf("unexpected sidechain tool event emitted: %+v", evt)
		}
		if evt.Type == "text_delta" {
			textDeltas = append(textDeltas, evt.Text)
		}
	}
	if len(textDeltas) != 1 || textDeltas[0] != "Main session reply" {
		t.Fatalf("expected main assistant text_delta emitted (not suppressed by sidechain delta), got %+v", textDeltas)
	}
}

func TestMergeInFlightSpoolIntoTranscript_MidTurnQuestionPreservesPreAndPostBubbles(t *testing.T) {
	tmpHome := t.TempDir()
	t.Setenv("HOME", tmpHome)
	db, err := InitDB(filepath.Join(t.TempDir(), "midturn.db"))
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	defer db.Close()
	srv, err := NewServerWithPlugins(db, antigravity.New(), claude.New())
	if err != nil {
		t.Fatalf("NewServerWithPlugins: %v", err)
	}

	now := time.Now().UTC()
	nativeID := "33333333-4444-4555-8666-777777777777"
	sessID := "claude-code:local:" + nativeID
	cwd := filepath.Join(tmpHome, "repo")
	_ = os.MkdirAll(cwd, 0o755)
	sess := newTestHeadlessSession(sessID, nativeID, cwd, StateWorking)

	runDir := t.TempDir()
	turnID := "turn_mid_qa"
	spoolPath := filepath.Join(runDir, turnID+".ndjson")
	metaPath := filepath.Join(runDir, turnID+".meta.json")
	w, err := OpenTurnSpoolWriter(spoolPath, turnID)
	if err != nil {
		t.Fatalf("OpenTurnSpoolWriter: %v", err)
	}
	_, _ = w.Append(ChatStreamEvent{SessionID: sessID, TurnID: turnID, Type: "turn_start", Text: "Set up storage", Timestamp: now})
	_, _ = w.Append(ChatStreamEvent{SessionID: sessID, TurnID: turnID, Type: "text_delta", Text: "Before question", Timestamp: now.Add(10 * time.Millisecond)})
	_, _ = w.Append(ChatStreamEvent{SessionID: sessID, TurnID: turnID, Type: "text_delta", Text: "\n\nAfter question full", Timestamp: now.Add(50 * time.Millisecond)})
	_ = w.Close()

	meta := &TurnSpoolMeta{
		TurnID: turnID, SessionID: sessID, NativeID: nativeID, Agent: "claude-code", Cwd: cwd, Prompt: "Set up storage",
		SpoolPath: spoolPath, MetaPath: metaPath, StartedAt: now, Status: "running",
	}
	_ = WriteTurnSpoolMeta(metaPath, meta)

	srv.headless.mu.Lock()
	srv.headless.sessionSpools[sessID] = meta
	srv.headless.activeTurns[sessID] = true
	srv.headless.mu.Unlock()

	t.Run("appends post-answer assistant bubble without overwriting pre-question bubble", func(t *testing.T) {
		base := &Transcript{
			SessionID: sessID, NativeID: nativeID, Agent: "claude-code", Cwd: cwd,
			Messages: []TranscriptMessage{
				{Role: "user", Content: "Set up storage", Timestamp: now},
				{Role: "assistant", Content: "Before question", Timestamp: now.Add(10 * time.Millisecond)},
				{Role: "user", Content: "Which DB? -> Postgres", Timestamp: now.Add(30 * time.Millisecond)},
			},
		}
		merged, payload := srv.mergeInFlightSpoolIntoTranscript(base, sess, sessID, nativeID, "claude-code", cwd)
		if len(merged.Messages) != 4 {
			t.Fatalf("expected 4 messages, got %d: %+v", len(merged.Messages), merged.Messages)
		}
		if merged.Messages[1].Content != "Before question" {
			t.Fatalf("pre-question bubble was overwritten: %q", merged.Messages[1].Content)
		}
		if merged.Messages[3].Role != "assistant" || merged.Messages[3].Content != "After question full" || !merged.Messages[3].InFlight {
			t.Fatalf("unexpected post-question bubble: %+v", merged.Messages[3])
		}
		if payload == nil || payload["assistant_text"] != "After question full" {
			t.Fatalf("expected payload assistant_text to be post-answer remainder, got %+v", payload)
		}
	})

	t.Run("updates partial post-answer bubble without duplicating pre-question text", func(t *testing.T) {
		base := &Transcript{
			SessionID: sessID, NativeID: nativeID, Agent: "claude-code", Cwd: cwd,
			Messages: []TranscriptMessage{
				{Role: "user", Content: "Set up storage", Timestamp: now},
				{Role: "assistant", Content: "Before question", Timestamp: now.Add(10 * time.Millisecond)},
				{Role: "user", Content: "Which DB? -> Postgres", Timestamp: now.Add(30 * time.Millisecond)},
				{Role: "assistant", Content: "After", Timestamp: now.Add(40 * time.Millisecond)},
			},
		}
		merged, payload := srv.mergeInFlightSpoolIntoTranscript(base, sess, sessID, nativeID, "claude-code", cwd)
		if len(merged.Messages) != 4 {
			t.Fatalf("expected 4 messages, got %d: %+v", len(merged.Messages), merged.Messages)
		}
		if merged.Messages[1].Content != "Before question" {
			t.Fatalf("pre-question bubble was overwritten: %q", merged.Messages[1].Content)
		}
		if merged.Messages[3].Content != "After question full" {
			t.Fatalf("expected post-question bubble updated without duplicating pre-question text, got %q", merged.Messages[3].Content)
		}
		if payload == nil || payload["assistant_text"] != "After question full" {
			t.Fatalf("expected payload assistant_text to be post-answer remainder, got %+v", payload)
		}
	})

	t.Run("pre-answer thinking and tools do not create phantom post-answer bubble", func(t *testing.T) {
		qaTurnID := "turn_mid_qa_pre_only"
		qaSpool := filepath.Join(runDir, qaTurnID+".ndjson")
		qaMetaPath := filepath.Join(runDir, qaTurnID+".meta.json")
		qw, err := OpenTurnSpoolWriter(qaSpool, qaTurnID)
		if err != nil {
			t.Fatalf("OpenTurnSpoolWriter: %v", err)
		}
		_, _ = qw.Append(ChatStreamEvent{SessionID: sessID, TurnID: qaTurnID, Type: "turn_start", Text: "Set up storage", Timestamp: now})
		_, _ = qw.Append(ChatStreamEvent{SessionID: sessID, TurnID: qaTurnID, Type: "thought_delta", Thinking: "Pre-question thinking", Timestamp: now.Add(5 * time.Millisecond)})
		_, _ = qw.Append(ChatStreamEvent{SessionID: sessID, TurnID: qaTurnID, Type: "text_delta", Text: "Before question", Timestamp: now.Add(10 * time.Millisecond)})
		_, _ = qw.Append(ChatStreamEvent{SessionID: sessID, TurnID: qaTurnID, Type: "tool_start", ToolName: "AskUserQuestion", ToolInput: map[string]any{"question": "Which DB?"}, Timestamp: now.Add(15 * time.Millisecond)})
		_, _ = qw.Append(ChatStreamEvent{SessionID: sessID, TurnID: qaTurnID, Type: "control_resolved", ToolName: "AskUserQuestion", Text: "Postgres", Timestamp: now.Add(30 * time.Millisecond)})
		_ = qw.Close()

		qaMeta := &TurnSpoolMeta{
			TurnID: qaTurnID, SessionID: sessID, NativeID: nativeID, Agent: "claude-code", Cwd: cwd, Prompt: "Set up storage",
			SpoolPath: qaSpool, MetaPath: qaMetaPath, StartedAt: now, Status: "running",
		}
		_ = WriteTurnSpoolMeta(qaMetaPath, qaMeta)
		srv.headless.mu.Lock()
		srv.headless.sessionSpools[sessID] = qaMeta
		srv.headless.mu.Unlock()

		base := &Transcript{
			SessionID: sessID, NativeID: nativeID, Agent: "claude-code", Cwd: cwd,
			Messages: []TranscriptMessage{
				{Role: "user", Content: "Set up storage", Timestamp: now},
				{Role: "assistant", Content: "Before question", Timestamp: now.Add(10 * time.Millisecond)},
				{Role: "user", Content: "Which DB? -> Postgres", Timestamp: now.Add(30 * time.Millisecond)},
			},
		}
		merged, _ := srv.mergeInFlightSpoolIntoTranscript(base, sess, sessID, nativeID, "claude-code", cwd)
		if len(merged.Messages) != 3 {
			t.Fatalf("expected no phantom post-answer bubble from pre-answer thinking/tools, got %d: %+v", len(merged.Messages), merged.Messages)
		}
	})

	t.Run("post-answer-only tool call is preserved and pre-question image ref does not break prefix strip", func(t *testing.T) {
		qaTurnID := "turn_mid_qa_post_tool"
		qaSpool := filepath.Join(runDir, qaTurnID+".ndjson")
		qaMetaPath := filepath.Join(runDir, qaTurnID+".meta.json")
		qw, err := OpenTurnSpoolWriter(qaSpool, qaTurnID)
		if err != nil {
			t.Fatalf("OpenTurnSpoolWriter: %v", err)
		}
		_, _ = qw.Append(ChatStreamEvent{SessionID: sessID, TurnID: qaTurnID, Type: "turn_start", Text: "Set up storage", Timestamp: now})
		_, _ = qw.Append(ChatStreamEvent{SessionID: sessID, TurnID: qaTurnID, Type: "text_delta", Text: "Before question", Timestamp: now.Add(10 * time.Millisecond)})
		_, _ = qw.Append(ChatStreamEvent{SessionID: sessID, TurnID: qaTurnID, Type: "tool_start", ToolName: "AskUserQuestion", ToolInput: map[string]any{"question": "Which DB?"}, Timestamp: now.Add(15 * time.Millisecond)})
		_, _ = qw.Append(ChatStreamEvent{SessionID: sessID, TurnID: qaTurnID, Type: "control_resolved", ToolName: "AskUserQuestion", Text: "Postgres", Timestamp: now.Add(30 * time.Millisecond)})
		_, _ = qw.Append(ChatStreamEvent{SessionID: sessID, TurnID: qaTurnID, Type: "tool_start", ToolName: "Bash", ToolInput: map[string]any{"command": "createdb app"}, Timestamp: now.Add(40 * time.Millisecond)})
		_, _ = qw.Append(ChatStreamEvent{SessionID: sessID, TurnID: qaTurnID, Type: "control_resolved", ToolName: "Bash", Text: "", Timestamp: now.Add(45 * time.Millisecond)})
		_ = qw.Close()

		qaMeta := &TurnSpoolMeta{
			TurnID: qaTurnID, SessionID: sessID, NativeID: nativeID, Agent: "claude-code", Cwd: cwd, Prompt: "Set up storage",
			SpoolPath: qaSpool, MetaPath: qaMetaPath, StartedAt: now, Status: "running",
		}
		_ = WriteTurnSpoolMeta(qaMetaPath, qaMeta)
		srv.headless.mu.Lock()
		srv.headless.sessionSpools[sessID] = qaMeta
		srv.headless.mu.Unlock()

		base := &Transcript{
			SessionID: sessID, NativeID: nativeID, Agent: "claude-code", Cwd: cwd,
			Messages: []TranscriptMessage{
				{Role: "user", Content: "Set up storage", Timestamp: now},
				{Role: "assistant", Content: "Before question\n\n![shot.png](/tmp/shot.png)", Timestamp: now.Add(10 * time.Millisecond)},
				{Role: "user", Content: "Which DB? -> Postgres", Timestamp: now.Add(30 * time.Millisecond)},
			},
		}
		merged, _ := srv.mergeInFlightSpoolIntoTranscript(base, sess, sessID, nativeID, "claude-code", cwd)
		if len(merged.Messages) != 4 {
			t.Fatalf("expected post-answer tool bubble appended, got %d: %+v", len(merged.Messages), merged.Messages)
		}
		if merged.Messages[3].Content != "" {
			t.Fatalf("expected empty post-answer content (pre-question text stripped despite image ref), got %q", merged.Messages[3].Content)
		}
		if len(merged.Messages[3].ToolCalls) != 1 || !strings.Contains(merged.Messages[3].ToolCalls[0], "Bash") {
			t.Fatalf("expected only post-answer Bash tool call, got %+v", merged.Messages[3].ToolCalls)
		}
	})

	t.Run("pre-question checklist does not create phantom post-answer bubble", func(t *testing.T) {
		qaTurnID := "turn_mid_qa_pre_checklist"
		qaSpool := filepath.Join(runDir, qaTurnID+".ndjson")
		qaMetaPath := filepath.Join(runDir, qaTurnID+".meta.json")
		qw, err := OpenTurnSpoolWriter(qaSpool, qaTurnID)
		if err != nil {
			t.Fatalf("OpenTurnSpoolWriter: %v", err)
		}
		_, _ = qw.Append(ChatStreamEvent{SessionID: sessID, TurnID: qaTurnID, Type: "turn_start", Text: "Set up storage", Timestamp: now})
		_, _ = qw.Append(ChatStreamEvent{
			SessionID: sessID, TurnID: qaTurnID, Type: "checklist_update",
			Checklist: []agent.ChecklistItem{{ID: "1", Title: "Pick DB", Status: "in_progress"}},
			Timestamp: now.Add(5 * time.Millisecond),
		})
		_, _ = qw.Append(ChatStreamEvent{SessionID: sessID, TurnID: qaTurnID, Type: "text_delta", Text: "Before question", Timestamp: now.Add(10 * time.Millisecond)})
		_, _ = qw.Append(ChatStreamEvent{SessionID: sessID, TurnID: qaTurnID, Type: "control_resolved", ToolName: "AskUserQuestion", Text: "Postgres", Timestamp: now.Add(30 * time.Millisecond)})
		_ = qw.Close()

		qaMeta := &TurnSpoolMeta{
			TurnID: qaTurnID, SessionID: sessID, NativeID: nativeID, Agent: "claude-code", Cwd: cwd, Prompt: "Set up storage",
			SpoolPath: qaSpool, MetaPath: qaMetaPath, StartedAt: now, Status: "running",
		}
		_ = WriteTurnSpoolMeta(qaMetaPath, qaMeta)
		srv.headless.mu.Lock()
		srv.headless.sessionSpools[sessID] = qaMeta
		srv.headless.mu.Unlock()

		base := &Transcript{
			SessionID: sessID, NativeID: nativeID, Agent: "claude-code", Cwd: cwd,
			Messages: []TranscriptMessage{
				{Role: "user", Content: "Set up storage", Timestamp: now},
				{Role: "assistant", Content: "Before question", Timestamp: now.Add(10 * time.Millisecond)},
				{Role: "user", Content: "Which DB? -> Postgres", Timestamp: now.Add(30 * time.Millisecond)},
			},
		}
		merged, _ := srv.mergeInFlightSpoolIntoTranscript(base, sess, sessID, nativeID, "claude-code", cwd)
		if len(merged.Messages) != 3 {
			t.Fatalf("expected pre-question checklist not to create phantom post-answer bubble, got %d: %+v", len(merged.Messages), merged.Messages)
		}
	})

	t.Run("permission approval with Allow text does not wipe post-answer thinking and tools", func(t *testing.T) {
		qaTurnID := "turn_mid_qa_perm_allow"
		qaSpool := filepath.Join(runDir, qaTurnID+".ndjson")
		qaMetaPath := filepath.Join(runDir, qaTurnID+".meta.json")
		qw, err := OpenTurnSpoolWriter(qaSpool, qaTurnID)
		if err != nil {
			t.Fatalf("OpenTurnSpoolWriter: %v", err)
		}
		_, _ = qw.Append(ChatStreamEvent{SessionID: sessID, TurnID: qaTurnID, Type: "turn_start", Text: "Set up storage", Timestamp: now})
		_, _ = qw.Append(ChatStreamEvent{SessionID: sessID, TurnID: qaTurnID, Type: "text_delta", Text: "Before question", Timestamp: now.Add(10 * time.Millisecond)})
		_, _ = qw.Append(ChatStreamEvent{SessionID: sessID, TurnID: qaTurnID, Type: "tool_start", ToolName: "AskUserQuestion", ToolInput: map[string]any{"question": "Which DB?"}, Timestamp: now.Add(15 * time.Millisecond)})
		_, _ = qw.Append(ChatStreamEvent{SessionID: sessID, TurnID: qaTurnID, Type: "control_resolved", ToolName: "AskUserQuestion", Text: "Postgres", Timestamp: now.Add(30 * time.Millisecond)})
		_, _ = qw.Append(ChatStreamEvent{SessionID: sessID, TurnID: qaTurnID, Type: "thought_delta", Thinking: "Post-answer reasoning", Timestamp: now.Add(35 * time.Millisecond)})
		_, _ = qw.Append(ChatStreamEvent{SessionID: sessID, TurnID: qaTurnID, Type: "tool_start", ToolName: "Bash", ToolInput: map[string]any{"command": "createdb app"}, Timestamp: now.Add(40 * time.Millisecond)})
		_, _ = qw.Append(ChatStreamEvent{SessionID: sessID, TurnID: qaTurnID, Type: "interactive_block", ToolName: "Bash", Blocked: &Blocked{Kind: BlockPermission, ToolName: "Bash", Reason: "Run createdb app", Since: now.Add(42 * time.Millisecond)}, Timestamp: now.Add(42 * time.Millisecond)})
		_, _ = qw.Append(ChatStreamEvent{SessionID: sessID, TurnID: qaTurnID, Type: "control_resolved", ToolName: "Bash", Text: "Allow", Timestamp: now.Add(50 * time.Millisecond)})
		_ = qw.Close()

		qaMeta := &TurnSpoolMeta{
			TurnID: qaTurnID, SessionID: sessID, NativeID: nativeID, Agent: "claude-code", Cwd: cwd, Prompt: "Set up storage",
			SpoolPath: qaSpool, MetaPath: qaMetaPath, StartedAt: now, Status: "running",
		}
		_ = WriteTurnSpoolMeta(qaMetaPath, qaMeta)
		srv.headless.mu.Lock()
		srv.headless.sessionSpools[sessID] = qaMeta
		srv.headless.mu.Unlock()

		snap, err := SynthesizeInFlightTurn(qaMeta, "claude-code")
		if err != nil || snap == nil {
			t.Fatalf("SynthesizeInFlightTurn: snap=%+v err=%v", snap, err)
		}
		if snap.PostControlThinking != "Post-answer reasoning" {
			t.Fatalf("expected PostControlThinking preserved across Bash Allow approval, got %q", snap.PostControlThinking)
		}
		if len(snap.PostControlToolCalls) != 1 || !strings.Contains(snap.PostControlToolCalls[0], "Bash") {
			t.Fatalf("expected PostControlToolCalls preserved across Bash Allow approval, got %+v", snap.PostControlToolCalls)
		}
	})
}
