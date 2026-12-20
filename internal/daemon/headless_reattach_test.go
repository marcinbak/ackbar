package daemon

import (
	"bufio"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestMonitorWorkerTurn_SurvivesTransientProbeFailureWhileWorkerAlive(t *testing.T) {
	tmpHome := t.TempDir()
	t.Setenv("HOME", tmpHome)
	db, err := InitDB(filepath.Join(t.TempDir(), "ackbard.db"))
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	defer db.Close()

	sess := &Session{
		ID:         "claude-code:local:reattach-transient",
		NativeID:   "reattach-transient",
		Agent:      "claude-code",
		EngineType: "headless",
		Cwd:        tmpHome,
		State:      StateWorking,
	}
	if err := db.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}

	sockDir, err := os.MkdirTemp("", "ackbar-reattach-*")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
	sockPath := filepath.Join(sockDir, "worker.sock")

	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("listen unix: %v", err)
	}
	defer ln.Close()

	metaDir := t.TempDir()
	metaPath := filepath.Join(metaDir, "turn.meta.json")
	spoolPath := filepath.Join(metaDir, "turn.spool.jsonl")
	meta := &TurnSpoolMeta{
		TurnID:        "turn-transient-1",
		SessionID:     sess.ID,
		OrigSessionID: sess.ID,
		NativeID:      sess.NativeID,
		Agent:         sess.Agent,
		Cwd:           tmpHome,
		SocketPath:    sockPath,
		MetaPath:      metaPath,
		SpoolPath:     spoolPath,
		WorkerPID:     os.Getpid(),
		Status:        "running",
		StartedAt:     time.Now().UTC(),
	}
	if err := WriteTurnSpoolMeta(metaPath, meta); err != nil {
		t.Fatalf("WriteTurnSpoolMeta: %v", err)
	}

	var subCount atomic.Int32
	var pingCount atomic.Int32
	var prematureFinalized atomic.Bool

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				sc := bufio.NewScanner(c)
				if !sc.Scan() {
					return
				}
				var req workerIPCReq
				if err := json.Unmarshal(sc.Bytes(), &req); err != nil {
					return
				}
				switch req.Op {
				case "subscribe":
					n := subCount.Add(1)
					if n == 1 {
						b, _ := json.Marshal(ChatStreamEvent{
							Seq:       1,
							SessionID: sess.ID,
							TurnID:    meta.TurnID,
							Type:      "text_delta",
							Text:      "Part 1",
						})
						_, _ = c.Write(append(b, '\n'))
						return
					}
					if dm, err := ReadTurnSpoolMeta(metaPath); err == nil && dm != nil && dm.FinalizedByDaemon {
						prematureFinalized.Store(true)
					}
					b2, _ := json.Marshal(ChatStreamEvent{
						Seq:       2,
						SessionID: sess.ID,
						TurnID:    meta.TurnID,
						Type:      "text_delta",
						Text:      "Part 2",
					})
					_, _ = c.Write(append(b2, '\n'))
					b3, _ := json.Marshal(ChatStreamEvent{
						Seq:       3,
						SessionID: sess.ID,
						TurnID:    meta.TurnID,
						Type:      "turn_complete",
						Text:      "Part 1Part 2",
					})
					_, _ = c.Write(append(b3, '\n'))

					completedMeta := *meta
					completedMeta.Status = "completed"
					_ = WriteTurnSpoolMeta(metaPath, &completedMeta)
				case "ping":
					p := pingCount.Add(1)
					if p == 1 {
						// Simulate a transient socket probe failure on the first attempt.
						return
					}
					_ = json.NewEncoder(c).Encode(workerIPCResp{
						OK:        true,
						TurnID:    meta.TurnID,
						WorkerPID: os.Getpid(),
						State:     "running_turn",
					})
				}
			}(conn)
		}
	}()

	h := NewHeadlessRunner(db, nil)
	h.mu.Lock()
	h.activeMonitors = 1
	h.sessionSpools[sess.ID] = meta
	h.mu.Unlock()

	subCh, cleanup := h.Subscribe(sess.ID)
	defer cleanup()

	done := make(chan struct{})
	go func() {
		defer close(done)
		h.monitorWorkerTurn(sess, sess.ID, meta, nil, 0)
	}()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for monitorWorkerTurn to finish")
	}

	var gotPart1, gotPart2 bool
	for {
		select {
		case evt := <-subCh:
			if evt.Type == "text_delta" && evt.Text == "Part 1" {
				gotPart1 = true
			}
			if evt.Type == "text_delta" && evt.Text == "Part 2" {
				gotPart2 = true
			}
		default:
			goto drained
		}
	}
drained:

	if !gotPart1 || !gotPart2 {
		t.Fatalf("expected both Part 1 and Part 2 events, got part1=%v part2=%v", gotPart1, gotPart2)
	}
	if subCount.Load() < 2 {
		t.Fatalf("expected monitor to re-subscribe after transient probe failure, got subCount=%d", subCount.Load())
	}
	if pingCount.Load() < 2 {
		t.Fatalf("expected at least 2 probe attempts, got pingCount=%d", pingCount.Load())
	}
	if prematureFinalized.Load() {
		t.Fatal("monitor prematurely set FinalizedByDaemon=true before turn completed")
	}

	finalMeta, err := ReadTurnSpoolMeta(metaPath)
	if err != nil || finalMeta == nil {
		t.Fatalf("ReadTurnSpoolMeta: %v", err)
	}
	if finalMeta.Status != "completed" || !finalMeta.FinalizedByDaemon {
		t.Fatalf("expected completed & finalized meta, got status=%q finalized=%v", finalMeta.Status, finalMeta.FinalizedByDaemon)
	}

	gotSess, err := db.GetSession(sess.ID)
	if err != nil || gotSess == nil {
		t.Fatalf("GetSession: %v", err)
	}
	if gotSess.State != StateIdle {
		t.Fatalf("expected final session state Idle, got %v", gotSess.State)
	}
}

func TestMonitorWorkerTurn_FinalizesImmediatelyWhenCompleted(t *testing.T) {
	tmpHome := t.TempDir()
	t.Setenv("HOME", tmpHome)
	db, err := InitDB(filepath.Join(t.TempDir(), "ackbard.db"))
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	defer db.Close()

	sess := &Session{
		ID:         "claude-code:local:reattach-immediate",
		NativeID:   "reattach-immediate",
		Agent:      "claude-code",
		EngineType: "headless",
		Cwd:        tmpHome,
		State:      StateWorking,
	}
	if err := db.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}

	sockDir, err := os.MkdirTemp("", "ackbar-reattach-imm-*")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
	sockPath := filepath.Join(sockDir, "worker.sock")

	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("listen unix: %v", err)
	}
	defer ln.Close()

	metaDir := t.TempDir()
	metaPath := filepath.Join(metaDir, "turn.meta.json")
	spoolPath := filepath.Join(metaDir, "turn.spool.jsonl")
	meta := &TurnSpoolMeta{
		TurnID:        "turn-immediate-1",
		SessionID:     sess.ID,
		OrigSessionID: sess.ID,
		NativeID:      sess.NativeID,
		Agent:         sess.Agent,
		Cwd:           tmpHome,
		SocketPath:    sockPath,
		MetaPath:      metaPath,
		SpoolPath:     spoolPath,
		WorkerPID:     os.Getpid(),
		Status:        "running",
		StartedAt:     time.Now().UTC(),
	}
	if err := WriteTurnSpoolMeta(metaPath, meta); err != nil {
		t.Fatalf("WriteTurnSpoolMeta: %v", err)
	}

	var pingCount atomic.Int32
	subRan := make(chan struct{}, 1)

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				sc := bufio.NewScanner(c)
				if !sc.Scan() {
					return
				}
				var req workerIPCReq
				if err := json.Unmarshal(sc.Bytes(), &req); err != nil {
					return
				}
				switch req.Op {
				case "subscribe":
					b, _ := json.Marshal(ChatStreamEvent{
						Seq:       1,
						SessionID: sess.ID,
						TurnID:    meta.TurnID,
						Type:      "turn_complete",
						Text:      "All done",
					})
					_, _ = c.Write(append(b, '\n'))
					completedMeta := *meta
					completedMeta.Status = "completed"
					_ = WriteTurnSpoolMeta(metaPath, &completedMeta)
					subRan <- struct{}{}
				case "ping":
					pingCount.Add(1)
				}
			}(conn)
		}
	}()

	h := NewHeadlessRunner(db, nil)
	h.mu.Lock()
	h.activeMonitors = 1
	h.sessionSpools[sess.ID] = meta
	h.mu.Unlock()

	h.monitorWorkerTurn(sess, sess.ID, meta, nil, 0)

	select {
	case <-subRan:
	case <-time.After(2 * time.Second):
		t.Fatal("expected subscribe handler to run and close")
	}
	if pingCount.Load() != 0 {
		t.Fatalf("expected 0 probe pings after completed status, got %d", pingCount.Load())
	}

	finalMeta, err := ReadTurnSpoolMeta(metaPath)
	if err != nil || finalMeta == nil || !finalMeta.FinalizedByDaemon {
		t.Fatalf("expected FinalizedByDaemon=true, got %+v (err=%v)", finalMeta, err)
	}
}

func TestMonitorWorkerTurn_FinalizesPromptlyWhenWorkerDead(t *testing.T) {
	tmpHome := t.TempDir()
	t.Setenv("HOME", tmpHome)
	db, err := InitDB(filepath.Join(t.TempDir(), "ackbard.db"))
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	defer db.Close()

	sess := &Session{
		ID:         "claude-code:local:reattach-dead",
		NativeID:   "reattach-dead",
		Agent:      "claude-code",
		EngineType: "headless",
		Cwd:        tmpHome,
		State:      StateWorking,
	}
	if err := db.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}

	// Spawn and wait for a trivial command to guarantee a non-running PID.
	deadCmd := exec.Command("true")
	if err := deadCmd.Run(); err != nil {
		t.Fatalf("deadCmd.Run: %v", err)
	}
	deadPID := deadCmd.Process.Pid

	metaDir := t.TempDir()
	metaPath := filepath.Join(metaDir, "turn.meta.json")
	spoolPath := filepath.Join(metaDir, "turn.spool.jsonl")
	meta := &TurnSpoolMeta{
		TurnID:        "turn-dead-1",
		SessionID:     sess.ID,
		OrigSessionID: sess.ID,
		NativeID:      sess.NativeID,
		Agent:         sess.Agent,
		Cwd:           tmpHome,
		SocketPath:    filepath.Join(metaDir, "missing-worker.sock"),
		MetaPath:      metaPath,
		SpoolPath:     spoolPath,
		WorkerPID:     deadPID,
		Status:        "running",
		StartedAt:     time.Now().UTC(),
	}
	if err := WriteTurnSpoolMeta(metaPath, meta); err != nil {
		t.Fatalf("WriteTurnSpoolMeta: %v", err)
	}

	h := NewHeadlessRunner(db, nil)
	h.mu.Lock()
	h.activeMonitors = 1
	h.sessionSpools[sess.ID] = meta
	h.mu.Unlock()

	start := time.Now()
	h.monitorWorkerTurn(sess, sess.ID, meta, nil, 0)
	if elapsed := time.Since(start); elapsed >= monitorWorkerProbeBackoff {
		t.Fatalf("expected dead worker to finalize without probe retry backoff, took %v", elapsed)
	}

	finalMeta, err := ReadTurnSpoolMeta(metaPath)
	if err != nil || finalMeta == nil || !finalMeta.FinalizedByDaemon {
		t.Fatalf("expected FinalizedByDaemon=true, got %+v (err=%v)", finalMeta, err)
	}

	gotSess, err := db.GetSession(sess.ID)
	if err != nil || gotSess == nil {
		t.Fatalf("GetSession: %v", err)
	}
	if gotSess.State != StateIdle {
		t.Fatalf("expected final session state Idle, got %v", gotSess.State)
	}
}
