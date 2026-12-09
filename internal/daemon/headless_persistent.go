package daemon

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"ackbar/internal/agent"
)

type warmWorkerHandle struct {
	WorkerID, SessionID, NativeID, SocketPath, WorkerMetaPath string
	ConfigFingerprint, ConfigFingerprintNoModel               string
	ImmutableFingerprint, MCPFingerprint, Bin                 string
	Args                                                      []string
	WorkerPID, ChildPID                                       int
	rotateAfterTurn                                           bool
	restartChildAfterTurn                                     bool
}

func (h *HeadlessRunner) findWarmHandleLocked(sess *Session) (string, *warmWorkerHandle) {
	if h == nil || sess == nil {
		return "", nil
	}
	if sess.ID != "" {
		if wh := h.warmWorkers[sess.ID]; wh != nil {
			return sess.ID, wh
		}
	}
	if sess.OldID != "" {
		if wh := h.warmWorkers[sess.OldID]; wh != nil {
			return sess.OldID, wh
		}
	}
	if sess.NativeID != "" {
		if wh := h.warmWorkers[sess.NativeID]; wh != nil {
			return sess.NativeID, wh
		}
		for k, wh := range h.warmWorkers {
			if wh != nil && (strings.HasSuffix(k, ":"+sess.NativeID) || wh.NativeID == sess.NativeID) {
				return k, wh
			}
		}
	}
	return "", nil
}

func (h *HeadlessRunner) SetIdleTTL(d time.Duration) {
	if h != nil {
		h.mu.Lock()
		h.idleTTL = d
		h.mu.Unlock()
	}
}

func (h *HeadlessRunner) getIdleTTL() time.Duration {
	if h == nil {
		return DefaultHeadlessIdleTTL
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	if h.idleTTL > 0 {
		return h.idleTTL
	}
	return ResolveHeadlessIdleTTL(0)
}

func (h *HeadlessRunner) getSessionTurnMu(sessionID string) *sync.Mutex {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.sessionTurnMu == nil {
		h.sessionTurnMu = make(map[string]*sync.Mutex)
	}
	mu, ok := h.sessionTurnMu[sessionID]
	if !ok {
		mu = &sync.Mutex{}
		h.sessionTurnMu[sessionID] = mu
	}
	return mu
}

func (h *HeadlessRunner) initTurnSpool(runDir, turnID, sessID, nativeID, agentName, cwd, prompt, bin string, args []string, sockPath, sockTempDir, workerID, workerMetaPath string, turnStart time.Time) (*TurnSpoolMeta, ChatStreamEvent, error) {
	spoolPath, metaPath := filepath.Join(runDir, turnID+".ndjson"), filepath.Join(runDir, turnID+".meta.json")
	var seedSess *Session
	if h.db != nil && sessID != "" {
		seedSess, _ = h.db.GetSession(sessID)
	}
	if seedSess == nil {
		seedSess = &Session{ID: sessID, NativeID: nativeID, Agent: agentName, Cwd: cwd}
	}
	seedItems, seedCleared, seedHigh := h.seedChecklistFromTranscript(seedSess)
	meta := &TurnSpoolMeta{
		TurnID: turnID, SessionID: sessID, OrigSessionID: sessID, NativeID: nativeID,
		Agent: agentName, Cwd: cwd, Prompt: prompt, Bin: bin, Args: args,
		SocketPath: sockPath, SocketTempDir: sockTempDir, SpoolPath: spoolPath, MetaPath: metaPath,
		WorkerID: workerID, WorkerMetaPath: workerMetaPath, StartedAt: turnStart, Status: "starting",
		SeedChecklist: seedItems, SeedChecklistCleared: seedCleared, SeedChecklistHighWater: seedHigh,
	}
	initSpool, err := OpenTurnSpoolWriter(spoolPath, turnID)
	if err != nil {
		return nil, ChatStreamEvent{}, err
	}
	evt, aErr := initSpool.Append(ChatStreamEvent{SessionID: sessID, TurnID: turnID, Type: "turn_start", Text: prompt, Timestamp: turnStart})
	_ = initSpool.Close()
	if aErr != nil || WriteTurnSpoolMeta(metaPath, meta) != nil {
		removeTurnSpoolFiles(metaPath, meta)
		return nil, ChatStreamEvent{}, errors.New("failed to initialize turn spool files")
	}
	return meta, evt, nil
}

func cloneBlockedForHeadless(b *Blocked) *Blocked {
	if b == nil {
		return nil
	}
	cp := *b
	cp.Options = slices.Clone(b.Options)
	if len(b.Questions) > 0 {
		cp.Questions = make([]BlockedQuestion, len(b.Questions))
		for i, q := range b.Questions {
			cp.Questions[i] = q
			cp.Questions[i].Options = slices.Clone(q.Options)
		}
	}
	if b.ResetAt != nil {
		t := *b.ResetAt
		cp.ResetAt = &t
	}
	return &cp
}

func cloneSessionForHeadless(sess *Session) *Session {
	if sess == nil {
		return nil
	}
	cp := *sess
	cp.Roots = slices.Clone(sess.Roots)
	cp.ExtraDirs = slices.Clone(sess.ExtraDirs)
	cp.Blocked = cloneBlockedForHeadless(sess.Blocked)
	return &cp
}

func (h *HeadlessRunner) recordTurnActive(sess *Session, prompt, turnID string, turnStart time.Time, meta *TurnSpoolMeta, pid int, startEvt ChatStreamEvent, cmd *exec.Cmd) {
	trackedCmd := cmd
	if trackedCmd == nil {
		trackedCmd = &exec.Cmd{}
	}
	sess.State, sess.Blocked, sess.Activity, sess.LastEventAt, sess.PID = StateWorking, nil, "Thinking...", turnStart, pid
	if sess.FirstPrompt == "" {
		sess.FirstPrompt = prompt
	}
	sess.LastPrompt = prompt
	bcastSess := cloneSessionForHeadless(sess)

	h.mu.Lock()
	h.activeTurns[sess.ID] = true
	if turnID != "" {
		h.monitoredTurns[turnID] = true
	}
	h.activeSessions[sess.ID] = sess
	if prev := h.sessionSpools[sess.ID]; prev != nil && prev.TurnID != "" && prev.TurnID != turnID && !prev.FinalizedByDaemon {
		h.supersededTurns[prev.TurnID] = true
	}
	h.sessionSpools[sess.ID] = meta
	h.activePrompts[sess.ID] = TranscriptMessage{Role: "user", Content: prompt, Timestamp: turnStart, TurnID: turnID, InFlight: true}
	h.processes[sess.ID] = trackedCmd
	if cmd != nil {
		h.ownedWorkers[turnID] = cmd
	}
	h.activeMonitors++
	h.mu.Unlock()
	h.syncSleepInhibitor()

	if h.db != nil {
		_ = h.db.SaveSession(sess)
	}
	if h.broadcast != nil {
		h.broadcast(bcastSess)
	}
	h.Emit(sess.ID, startEvt)
	go h.monitorWorkerTurn(sess, sess.ID, meta, trackedCmd, startEvt.Seq)
}

func (h *HeadlessRunner) RunTurn(ctx context.Context, sess *Session, prompt string) error {
	_ = ctx
	reg := h.pluginRegistry()
	isACP := isACPHeadlessAgent(reg, sess.Agent)
	isPersPlugin := isPersistentHeadlessAgent(reg, sess.Agent)
	if sess.Agent != "claude-code" && !isACP && !isPersPlugin {
		if reg != nil {
			if hd, ok := reg.AsHeadlessDriver(sess.Agent); ok && hd.Mode() == agent.HeadlessModeOneShot {
				return h.runOneShotPluginTurn(sess, prompt, hd)
			}
		}
		return ErrAgentUnsupported
	}
	sessionMu := h.getSessionTurnMu(sess.ID)
	sessionMu.Lock()
	defer sessionMu.Unlock()

	runDir, err := h.resolveRunDir(true)
	exePath, eErr := os.Executable()
	if err != nil || eErr != nil {
		return fmt.Errorf("init error: %v %v", err, eErr)
	}

	var (
		hCfgFP, hMCPFP, hBin, hSock, hWorkerID, hWorkerMetaPath string
		hRotate, hRestartChild                                  bool
		hArgs                                                   []string
	)
	h.mu.Lock()
	if _, running := h.processes[sess.ID]; running || h.activeTurns[sess.ID] {
		h.mu.Unlock()
		return ErrTurnInProgress
	}
	delete(h.respondedWhileStopping, sess.ID)
	if sess.OldID != "" {
		delete(h.respondedWhileStopping, sess.OldID)
	}
	h.clearBlockedControlTurnsLocked(sess.ID, sess.OldID, sess.NativeID)
	h.clearInteractiveBlocksLocked(sess.ID, sess.OldID, sess.NativeID)
	if sess.NativeID == "" {
		sess.NativeID = generateUUID()
	}
	if sc, ok := reg.AsScanner(sess.Agent); ok && !sc.IsValidNativeID(sess.NativeID) {
		h.mu.Unlock()
		return fmt.Errorf("unsafe %s session ID: %q", sess.Agent, sess.NativeID)
	}
	sess.IsDone = false
	handleKey, handle := h.findWarmHandleLocked(sess)
	if handle != nil {
		if handleKey != sess.ID && sess.ID != "" {
			delete(h.warmWorkers, handleKey)
			handle.SessionID = sess.ID
			if sess.NativeID != "" {
				handle.NativeID = sess.NativeID
			}
			h.warmWorkers[sess.ID] = handle
		}
		hCfgFP = handle.ConfigFingerprint
		hRotate = handle.rotateAfterTurn
		hMCPFP = handle.MCPFingerprint
		hRestartChild = handle.restartChildAfterTurn
		hBin = handle.Bin
		hArgs = slices.Clone(handle.Args)
		hSock = handle.SocketPath
		hWorkerID = handle.WorkerID
		hWorkerMetaPath = handle.WorkerMetaPath
	}
	h.mu.Unlock()

	home, _ := os.UserHomeDir()
	isExisting := sess.FirstPrompt != "" || sess.LastPrompt != "" || hasConversationOnDiskWithRegistry(reg, sess, home, h.db)
	fp := ConfigFingerprintWithRegistry(reg, sess)
	fpNoModel := ConfigFingerprintWithoutModelWithRegistry(reg, sess)
	mcpFP := MCPFingerprint(sess, h.db, home)

	if handle != nil {
		if isACP && hCfgFP != fp && !hRotate && !hRestartChild && (hMCPFP == "" || hMCPFP == mcpFP) {
			if tryLiveUpdateACPWarmWorker(h, sess, handle, fp, fpNoModel) {
				hCfgFP = fp
				h.mu.RLock()
				hArgs = slices.Clone(handle.Args)
				h.mu.RUnlock()
			}
		}
		if hCfgFP != fp || hRotate {
			h.ShutdownSessionWorker(sess.ID, sess.NativeID, 3*time.Second)
			handle, isExisting = nil, true
		} else {
			if (hMCPFP != "" && hMCPFP != mcpFP) || hRestartChild {
				if ok := h.restartHandleChild(sess, handle, isExisting, fp, mcpFP, home, 3*time.Second); !ok {
					h.ShutdownSessionWorker(sess.ID, sess.NativeID, 500*time.Millisecond)
					handle, isExisting = nil, true
				} else {
					h.mu.RLock()
					hBin = handle.Bin
					hArgs = slices.Clone(handle.Args)
					h.mu.RUnlock()
				}
			}
			if handle != nil {
				var stdinLine string
				var fErr error
				ipcTimeout := 500 * time.Millisecond
				if isACP {
					ipcTimeout = 2500 * time.Millisecond
				} else {
					var warmSysPrompt string
					if sess.IsSupervisor {
						warmSysPrompt = BuildSupervisorSystemPrompt(sess.ID)
					}
					stdinLine, fErr = formatPersistentStdinTurnWithRegistry(reg, agent.PersistentTurnInput{
						Agent:        sess.Agent,
						SessionID:    sess.ID,
						NativeID:     sess.NativeID,
						Prompt:       prompt,
						SystemPrompt: warmSysPrompt,
						IsSupervisor: sess.IsSupervisor,
						IsFirstTurn:  false,
					})
				}
				if fErr == nil {
					turnStart := time.Now().UTC()
					turnID := fmt.Sprintf("turn_%d_%s", turnStart.UnixNano(), generateUUID()[:8])
					meta, startEvt, sErr := h.initTurnSpool(runDir, turnID, sess.ID, sess.NativeID, sess.Agent, sess.Cwd, prompt, hBin, hArgs, hSock, "", hWorkerID, hWorkerMetaPath, turnStart)
					if sErr == nil {
						h.mu.Lock()
						h.monitoredTurns[turnID] = true
						h.mu.Unlock()
						resp, cErr := callWorkerSocket(hSock, workerIPCReq{
							Op: "send_turn", MetaPath: meta.MetaPath, TurnID: turnID, StdinLine: stdinLine, Prompt: prompt,
							SessionID: sess.ID, NativeID: sess.NativeID,
						}, ipcTimeout)
						if cErr == nil && resp != nil && resp.OK {
							h.mu.Lock()
							handle.ChildPID = resp.ChildPID
							h.mu.Unlock()
							meta.WorkerPID, meta.ChildPID, meta.Status = resp.WorkerPID, resp.ChildPID, "running"
							h.recordTurnActive(sess, prompt, turnID, turnStart, meta, resp.ChildPID, startEvt, nil)
							return nil
						}
						h.mu.Lock()
						delete(h.monitoredTurns, turnID)
						h.mu.Unlock()
						removeTurnSpoolFiles(meta.MetaPath, meta)
						if cErr == nil && resp != nil && !resp.OK && (resp.ErrCode == "busy" || resp.State == "running_turn" || resp.State == "blocked_control") {
							if resp.TurnID != "" {
								go h.maybeAttachObservedTurn(sess.ID, hWorkerMetaPath, *resp)
							}
							return ErrTurnInProgress
						}
					}
					h.ShutdownSessionWorker(sess.ID, sess.NativeID, 300*time.Millisecond)
					handle, isExisting = nil, true
				}
			}
		}
	}

	cleanEnv := buildWorkerEnvWithRegistry(h.pluginRegistry(), sess, h.db, home)
	turnStart := time.Now().UTC()
	workerID, turnID := fmt.Sprintf("w_%d_%s", turnStart.UnixNano(), generateUUID()[:8]), fmt.Sprintf("turn_%d_%s", turnStart.UnixNano(), generateUUID()[:8])
	h.pruneCompletedSpoolsForSession(runDir, sess.ID, sess.NativeID, turnID)

	sockPath, sockTempDir, err := allocateWorkerSocketPath(runDir, workerID)
	if err != nil {
		return fmt.Errorf("failed to allocate worker socket: %w", err)
	}
	workerMetaPath := filepath.Join(runDir, workerID+".worker.json")
	bin, args, extraEnv, sysPrompt, bErr := buildPersistentOrACPArgs(h.pluginRegistry(), sess, home, h.db, isExisting)
	if bErr != nil {
		_ = os.Remove(sockPath)
		if sockTempDir != "" {
			_ = os.RemoveAll(sockTempDir)
		}
		return bErr
	}
	cleanEnv = mergeWorkerExtraEnv(cleanEnv, extraEnv)
	immFP := acpImmutableFingerprint(sess)
	meta, startEvt, sErr := h.initTurnSpool(runDir, turnID, sess.ID, sess.NativeID, sess.Agent, sess.Cwd, prompt, bin, args, sockPath, sockTempDir, workerID, workerMetaPath, turnStart)
	if sErr != nil {
		_ = os.Remove(sockPath)
		if sockTempDir != "" {
			_ = os.RemoveAll(sockTempDir)
		}
		return sErr
	}

	dur := h.getIdleTTL()
	workerMeta := &SessionWorkerMeta{
		WorkerID: workerID, SessionID: sess.ID, OrigSessionID: sess.ID, NativeID: sess.NativeID,
		Agent: sess.Agent, Cwd: sess.Cwd, IsSupervisor: sess.IsSupervisor, ConfigFingerprint: fp, ConfigFingerprintNoModel: fpNoModel,
		ImmutableFingerprint: immFP, MCPFingerprint: mcpFP, IsExisting: isExisting, SystemPrompt: sysPrompt, PermissionMode: sess.PermissionMode,
		Model: normalizeACPConfigValue(sess.Model), Effort: normalizeACPConfigValue(sess.Effort),
		Bin: bin, Args: args, SocketPath: sockPath, SocketTempDir: sockTempDir, WorkerMetaPath: workerMetaPath,
		State: "starting", ActiveTurnID: turnID, ActiveMetaPath: meta.MetaPath, IdleTTLNs: dur, StartedAt: turnStart, UpdatedAt: turnStart,
	}
	if err := WriteSessionWorkerMeta(workerMetaPath, workerMeta); err != nil {
		removeTurnSpoolFiles(meta.MetaPath, meta)
		return fmt.Errorf("failed to write worker meta: %w", err)
	}

	workerCmd := exec.Command(exePath, "--headless-worker", "--worker-spec", workerMetaPath, "--spec", meta.MetaPath, "--idle-ttl", dur.String())
	workerCmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	workerCmd.Env = cleanEnv
	if sess.Cwd != "" {
		workerCmd.Dir = sess.Cwd
	}
	devNullR, _ := os.Open(os.DevNull)
	devNullW, _ := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if devNullR != nil {
		workerCmd.Stdin = devNullR
		defer devNullR.Close()
	}
	if devNullW != nil {
		workerCmd.Stdout, workerCmd.Stderr = devNullW, devNullW
		defer devNullW.Close()
	}
	h.mu.Lock()
	h.monitoredTurns[turnID] = true
	h.mu.Unlock()
	startErr := workerCmd.Start()
	if startErr != nil {
		h.mu.Lock()
		delete(h.monitoredTurns, turnID)
		h.mu.Unlock()
		removeTurnSpoolFiles(meta.MetaPath, meta)
		cleanupWorkerArtifacts(workerMeta)
		return fmt.Errorf("failed to start headless worker: %w", startErr)
	}

	meta.WorkerPID = workerCmd.Process.Pid

	handle = &warmWorkerHandle{
		WorkerID: workerID, SessionID: sess.ID, NativeID: sess.NativeID, SocketPath: sockPath,
		WorkerMetaPath: workerMetaPath, ConfigFingerprint: fp, ConfigFingerprintNoModel: fpNoModel,
		ImmutableFingerprint: immFP, MCPFingerprint: mcpFP, Bin: bin, Args: args, WorkerPID: workerCmd.Process.Pid,
	}
	h.mu.Lock()
	h.warmWorkers[sess.ID] = handle
	h.mu.Unlock()
	h.ensureWarmWatcher(handle)

	go func(tid string, c *exec.Cmd) {
		_ = c.Wait()
		h.mu.Lock()
		if h.ownedWorkers[tid] == c {
			delete(h.ownedWorkers, tid)
		}
		h.mu.Unlock()
	}(turnID, workerCmd)

	h.recordTurnActive(sess, prompt, turnID, turnStart, meta, workerCmd.Process.Pid, startEvt, workerCmd)
	return nil
}

func (h *HeadlessRunner) killWorkerMeta(m *SessionWorkerMeta, timeout time.Duration) {
	if m == nil {
		return
	}
	var verifiedResp *workerIPCResp
	if m.SocketPath != "" {
		if resp, err := callWorkerSocket(m.SocketPath, workerIPCReq{Op: "shutdown"}, timeout); err == nil && resp != nil {
			verifiedResp = resp
		}
	}
	isOwned := false
	if m.WorkerPID > 1 {
		h.mu.RLock()
		for _, cmd := range h.ownedWorkers {
			if cmd != nil && cmd.Process != nil && cmd.Process.Pid == m.WorkerPID {
				isOwned = true
				break
			}
		}
		h.mu.RUnlock()
	}
	killPIDs := func(child, worker int) {
		if child > 1 && isProcessAlive(child) {
			_ = syscall.Kill(-child, syscall.SIGKILL)
			_ = syscall.Kill(child, syscall.SIGKILL)
		}
		if worker > 1 && isProcessAlive(worker) {
			_ = syscall.Kill(worker, syscall.SIGKILL)
			for d := time.Now().Add(250 * time.Millisecond); time.Now().Before(d) && isProcessAlive(worker); {
				time.Sleep(5 * time.Millisecond)
			}
		}
	}
	if verifiedResp != nil {
		killPIDs(verifiedResp.ChildPID, verifiedResp.WorkerPID)
	} else if isOwned {
		killPIDs(m.ChildPID, m.WorkerPID)
	}
	cleanupWorkerArtifacts(m)
}

func (h *HeadlessRunner) forEachWorkerMeta(sessID, nativeID string, fn func(*SessionWorkerMeta)) {
	runDir, _ := h.resolveRunDir(false)
	if runDir == "" {
		return
	}
	entries, err := os.ReadDir(runDir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".worker.json") {
			if wm, err := ReadSessionWorkerMeta(filepath.Join(runDir, e.Name())); err == nil && wm != nil {
				if sessID == "" || wm.SessionID == sessID || wm.OrigSessionID == sessID || (nativeID != "" && wm.NativeID == nativeID) {
					fn(wm)
				}
			}
		}
	}
}

func (h *HeadlessRunner) ShutdownSessionWorker(sessionID, nativeID string, timeout time.Duration) {
	if h == nil {
		return
	}
	h.ClearRuntimeModel(sessionID)
	h.ClearRuntimeEffort(sessionID)
	h.stopWarmWatchersForSession(sessionID, nativeID)
	h.mu.Lock()
	for k := range h.warmWorkers {
		if k == sessionID || (nativeID != "" && (k == nativeID || strings.HasSuffix(k, ":"+nativeID))) {
			delete(h.warmWorkers, k)
		}
	}
	delete(h.bgTaskCounts, sessionID)
	h.mu.Unlock()
	h.forEachWorkerMeta(sessionID, nativeID, func(m *SessionWorkerMeta) { h.killWorkerMeta(m, timeout) })
}

func (h *HeadlessRunner) ShutdownSpecificWorker(workerID string, timeout time.Duration) {
	if h == nil || workerID == "" {
		return
	}
	h.mu.Lock()
	if c := h.warmWatchCancels[workerID]; c != nil {
		delete(h.warmWatchCancels, workerID)
		c()
	}
	for k, wh := range h.warmWorkers {
		if wh != nil && wh.WorkerID == workerID {
			delete(h.warmWorkers, k)
			delete(h.bgTaskCounts, wh.SessionID)
		}
	}
	h.mu.Unlock()
	h.forEachWorkerMeta("", "", func(m *SessionWorkerMeta) {
		if m != nil && m.WorkerID == workerID {
			h.killWorkerMeta(m, timeout)
		}
	})
}

func (h *HeadlessRunner) ShutdownAllWorkers(timeout time.Duration) {
	if h == nil {
		return
	}
	waitDur := timeout
	if waitDur < time.Second {
		waitDur = time.Second
	}
	h.stopAllWarmWatchers()
	h.mu.Lock()
	clear(h.warmWorkers)
	clear(h.bgTaskCounts)
	var owned []*exec.Cmd
	for _, cmd := range h.ownedWorkers {
		if cmd != nil && cmd.Process != nil && cmd.Process.Pid > 1 {
			owned = append(owned, cmd)
		}
	}
	h.mu.Unlock()
	h.forEachWorkerMeta("", "", func(m *SessionWorkerMeta) { h.killWorkerMeta(m, timeout) })
	deadline := time.Now().Add(waitDur)
	for _, cmd := range owned {
		pid := cmd.Process.Pid
		if isProcessAlive(pid) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	}
	watchDone := make(chan struct{})
	go func() {
		h.watchWG.Wait()
		close(watchDone)
	}()
	for time.Now().Before(deadline) {
		allDead := true
		for _, cmd := range owned {
			if isProcessAlive(cmd.Process.Pid) {
				allDead = false
				break
			}
		}
		h.mu.RLock()
		monitors := h.activeMonitors
		h.mu.RUnlock()
		watchExited := false
		select {
		case <-watchDone:
			watchExited = true
		default:
		}
		if allDead && monitors == 0 && watchExited {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func canLiveSetPersistentModel(reg *agent.Registry, agentName string) bool {
	if pd, ok := persistentDriverForAgent(reg, agentName); ok {
		_, sup := pd.FormatSetModel("default")
		return sup
	}
	return strings.EqualFold(agentName, "claude-code")
}

func (h *HeadlessRunner) setHandleModelLive(sess *Session, handle *warmWorkerHandle, isExisting bool, fp, home string, timeout time.Duration) bool {
	reg := h.pluginRegistry()
	if h == nil || sess == nil || handle == nil || !canLiveSetPersistentModel(reg, sess.Agent) {
		return false
	}
	h.mu.RLock()
	sockPath := handle.SocketPath
	h.mu.RUnlock()
	if sockPath == "" {
		return false
	}
	_, nextArgs, _, _, err := buildPersistentOrACPArgs(reg, sess, home, h.db, isExisting)
	if err != nil {
		return false
	}
	fpNoModel := ConfigFingerprintWithoutModelWithRegistry(reg, sess)
	resp, cErr := callWorkerSocket(sockPath, workerIPCReq{
		Op:                       "set_model",
		Model:                    sess.Model,
		Args:                     nextArgs,
		ConfigFingerprint:        fp,
		ConfigFingerprintNoModel: fpNoModel,
	}, timeout)
	if cErr != nil || resp == nil || !resp.OK {
		return false
	}
	h.mu.Lock()
	handle.Args = nextArgs
	handle.ConfigFingerprint = fp
	handle.ConfigFingerprintNoModel = fpNoModel
	handle.rotateAfterTurn = false
	handle.ChildPID = resp.ChildPID
	h.mu.Unlock()
	return true
}

func (h *HeadlessRunner) NotifyConfigChanged(sess *Session) {
	if h == nil || sess == nil {
		return
	}
	if sess.ID != "" {
		// Match RunTurn's lock order (sessionMu -> h.mu) so config updates never race RunTurn's startup window.
		sessionMu := h.getSessionTurnMu(sess.ID)
		sessionMu.Lock()
		defer sessionMu.Unlock()
	}
	h.ClearRuntimeModel(sess.ID)
	h.ClearRuntimeEffort(sess.ID)
	if sess.OldID != "" {
		h.ClearRuntimeModel(sess.OldID)
		h.ClearRuntimeEffort(sess.OldID)
	}

	home, _ := os.UserHomeDir()
	reg := h.pluginRegistry()
	isACP := isACPHeadlessAgent(reg, sess.Agent)
	canLiveSet := canLiveSetPersistentModel(reg, sess.Agent)
	isExisting := sess.FirstPrompt != "" || sess.LastPrompt != "" || hasConversationOnDiskWithRegistry(reg, sess, home, h.db)
	newFP := ConfigFingerprintWithRegistry(reg, sess)
	newNoModelFP := ConfigFingerprintWithoutModelWithRegistry(reg, sess)
	mcpFP := MCPFingerprint(sess, h.db, home)

	h.mu.Lock()
	handleKey, handle := h.findWarmHandleLocked(sess)
	if handle != nil && handleKey != sess.ID && sess.ID != "" {
		delete(h.warmWorkers, handleKey)
		handle.SessionID = sess.ID
		if sess.NativeID != "" {
			handle.NativeID = sess.NativeID
		}
		h.warmWorkers[sess.ID] = handle
	}
	isActive := h.activeTurns[sess.ID] || (sess.OldID != "" && h.activeTurns[sess.OldID])
	if handle != nil {
		if handle.ConfigFingerprint == newFP {
			handle.rotateAfterTurn = false
			h.mu.Unlock()
			return
		}
		canLiveSetModel := canLiveSet && handle.ConfigFingerprintNoModel != "" && handle.ConfigFingerprintNoModel == newNoModelFP
		workerID := handle.WorkerID
		h.mu.Unlock()

		if isACP && tryLiveUpdateACPWarmWorker(h, sess, handle, newFP, newNoModelFP) {
			return
		}
		if canLiveSetModel && h.setHandleModelLive(sess, handle, isExisting, newFP, home, 2*time.Second) {
			return
		}

		h.mu.Lock()
		stillActive := h.activeTurns[sess.ID] || (sess.OldID != "" && h.activeTurns[sess.OldID])
		if stillActive {
			handle.rotateAfterTurn = true
			h.mu.Unlock()
			return
		}
		h.mu.Unlock()

		if h.restartHandleChild(sess, handle, isExisting, newFP, mcpFP, home, 3*time.Second) {
			return
		}
		h.ShutdownSpecificWorker(workerID, 3*time.Second)
		return
	}
	h.mu.Unlock()

	seenWorkers := make(map[string]bool)
	inspectMeta := func(wm *SessionWorkerMeta) {
		if wm == nil || wm.WorkerID == "" || seenWorkers[wm.WorkerID] {
			return
		}
		seenWorkers[wm.WorkerID] = true
		if wm.ConfigFingerprint == newFP {
			return
		}
		tmpHandle := &warmWorkerHandle{
			WorkerID: wm.WorkerID, SessionID: sess.ID, NativeID: sess.NativeID,
			SocketPath: wm.SocketPath, WorkerMetaPath: wm.WorkerMetaPath,
			ConfigFingerprint: wm.ConfigFingerprint, ConfigFingerprintNoModel: wm.ConfigFingerprintNoModel,
			ImmutableFingerprint: wm.ImmutableFingerprint, MCPFingerprint: wm.MCPFingerprint, Bin: wm.Bin, Args: wm.Args,
			WorkerPID: wm.WorkerPID, ChildPID: wm.ChildPID,
		}
		if isACP && tryLiveUpdateACPWarmWorker(h, sess, tmpHandle, newFP, newNoModelFP) {
			h.mu.Lock()
			if h.warmWorkers[sess.ID] == nil {
				h.warmWorkers[sess.ID] = tmpHandle
			}
			h.mu.Unlock()
			h.ensureWarmWatcher(tmpHandle)
			return
		}
		if canLiveSet && wm.ConfigFingerprintNoModel != "" && wm.ConfigFingerprintNoModel == newNoModelFP {
			if h.setHandleModelLive(sess, tmpHandle, isExisting, newFP, home, 2*time.Second) {
				h.mu.Lock()
				if h.warmWorkers[sess.ID] == nil {
					h.warmWorkers[sess.ID] = tmpHandle
				}
				h.mu.Unlock()
				h.ensureWarmWatcher(tmpHandle)
				return
			}
		}
		if !isActive {
			if h.restartHandleChild(sess, tmpHandle, isExisting, newFP, mcpFP, home, 3*time.Second) {
				h.mu.Lock()
				if h.warmWorkers[sess.ID] == nil {
					h.warmWorkers[sess.ID] = tmpHandle
				}
				h.mu.Unlock()
				h.ensureWarmWatcher(tmpHandle)
				return
			}
			h.killWorkerMeta(wm, 3*time.Second)
		}
	}
	h.forEachWorkerMeta(sess.ID, sess.NativeID, inspectMeta)
	if sess.OldID != "" {
		h.forEachWorkerMeta(sess.OldID, sess.NativeID, inspectMeta)
	}
}

func (h *HeadlessRunner) ScheduleChildRestartAfterTurn(sessionID string) {
	if h == nil || sessionID == "" {
		return
	}
	h.mu.Lock()
	if handle := h.warmWorkers[sessionID]; handle != nil {
		handle.restartChildAfterTurn = true
	}
	h.mu.Unlock()
}

func (h *HeadlessRunner) restartHandleChild(sess *Session, handle *warmWorkerHandle, isExisting bool, fp, mcpFP, home string, timeout time.Duration) bool {
	if h == nil || sess == nil || handle == nil {
		return false
	}
	h.mu.RLock()
	sockPath := handle.SocketPath
	h.mu.RUnlock()
	if sockPath == "" {
		return false
	}
	reg := h.pluginRegistry()
	bin, args, extraEnv, _, err := buildPersistentOrACPArgs(reg, sess, home, h.db, isExisting)
	if err != nil {
		return false
	}
	fpNoModel := ConfigFingerprintWithoutModelWithRegistry(reg, sess)
	immFP := acpImmutableFingerprint(sess)
	cleanEnv := buildWorkerEnvWithRegistry(reg, sess, h.db, home)
	cleanEnv = mergeWorkerExtraEnv(cleanEnv, extraEnv)
	resp, cErr := callWorkerSocket(sockPath, workerIPCReq{
		Op:                       "restart_child",
		SessionID:                sess.ID,
		NativeID:                 sess.NativeID,
		Model:                    normalizeACPConfigValue(sess.Model),
		Effort:                   normalizeACPConfigValue(sess.Effort),
		PermissionMode:           strings.TrimSpace(sess.PermissionMode),
		Bin:                      bin,
		Args:                     args,
		Env:                      cleanEnv,
		ConfigFingerprint:        fp,
		ConfigFingerprintNoModel: fpNoModel,
		ImmutableFingerprint:     immFP,
		MCPFingerprint:           mcpFP,
		IsExisting:               isExisting,
	}, timeout)
	if cErr != nil || resp == nil || !resp.OK {
		return false
	}
	h.mu.Lock()
	handle.Bin = bin
	handle.Args = args
	handle.ChildPID = resp.ChildPID
	handle.ConfigFingerprint = fp
	handle.ConfigFingerprintNoModel = fpNoModel
	handle.ImmutableFingerprint = immFP
	handle.MCPFingerprint = mcpFP
	handle.rotateAfterTurn = false
	handle.restartChildAfterTurn = false
	h.mu.Unlock()
	return true
}

func (h *HeadlessRunner) RestartSessionChild(sess *Session, timeout time.Duration) bool {
	if h == nil || sess == nil {
		return false
	}
	if sess.ID != "" {
		// Match RunTurn's lock order (sessionMu -> h.mu) so restarts serialize cleanly with RunTurn and finalization.
		sessionMu := h.getSessionTurnMu(sess.ID)
		sessionMu.Lock()
		defer sessionMu.Unlock()
	}
	home, _ := os.UserHomeDir()
	reg := h.pluginRegistry()
	isExisting := sess.FirstPrompt != "" || sess.LastPrompt != "" || hasConversationOnDiskWithRegistry(reg, sess, home, h.db)
	fp := ConfigFingerprintWithRegistry(reg, sess)
	mcpFP := MCPFingerprint(sess, h.db, home)

	h.mu.Lock()
	delete(h.interactiveBlocks, sess.ID)
	if sess.NativeID != "" {
		delete(h.interactiveBlocks, sess.NativeID)
	}
	if curSpool := h.findSpoolForSessionLocked(sess.ID, sess.NativeID); curSpool != nil && curSpool.TurnID != "" && !curSpool.FinalizedByDaemon {
		h.supersededTurns[curSpool.TurnID] = true
	}
	if h.activeTurns[sess.ID] || h.processes[sess.ID] != nil {
		h.respondedWhileStopping[sess.ID] = true
		delete(h.activeTurns, sess.ID)
		delete(h.activePrompts, sess.ID)
		delete(h.processes, sess.ID)
	}
	handle := h.warmWorkers[sess.ID]
	if handle == nil && sess.NativeID != "" {
		for k, cand := range h.warmWorkers {
			if k == sess.NativeID || strings.HasSuffix(k, ":"+sess.NativeID) {
				handle = cand
				break
			}
		}
	}
	h.mu.Unlock()
	h.clearControlBlockState(sess.ID, sess.NativeID)
	h.setBgTaskCount(sess.ID, sess.NativeID, 0)
	h.SetQueuePaused(sess.ID, false)
	h.syncSleepInhibitor()

	if handle != nil {
		if h.restartHandleChild(sess, handle, isExisting, fp, mcpFP, home, timeout) {
			return true
		}
		h.ShutdownSessionWorker(sess.ID, sess.NativeID, 500*time.Millisecond)
		return false
	}

	var restarted bool
	h.forEachWorkerMeta(sess.ID, sess.NativeID, func(m *SessionWorkerMeta) {
		if m == nil || m.SocketPath == "" {
			return
		}
		tmpHandle := &warmWorkerHandle{
			WorkerID: m.WorkerID, SessionID: sess.ID, NativeID: sess.NativeID,
			SocketPath: m.SocketPath, WorkerMetaPath: m.WorkerMetaPath, WorkerPID: m.WorkerPID,
		}
		if h.restartHandleChild(sess, tmpHandle, isExisting, fp, mcpFP, home, timeout) {
			h.mu.Lock()
			h.warmWorkers[sess.ID] = tmpHandle
			h.mu.Unlock()
			h.ensureWarmWatcher(tmpHandle)
			restarted = true
		} else {
			h.killWorkerMeta(m, 500*time.Millisecond)
		}
	})
	return restarted
}

func callWorkerTurnSocket(meta *TurnSpoolMeta, op string, timeout time.Duration) (*workerIPCResp, error) {
	if meta == nil || meta.TurnID == "" {
		return nil, errors.New("nil meta")
	}
	canWait, deadline := timeout > 0 && meta.Status == "starting" && !meta.StartedAt.IsZero() && time.Since(meta.StartedAt) < 3*time.Second, time.Now().Add(timeout)
	for {
		cur := meta
		if meta.MetaPath != "" {
			if dm, err := ReadTurnSpoolMeta(meta.MetaPath); err == nil && dm != nil && dm.TurnID == meta.TurnID {
				cur = dm
			}
		}
		if cur.SocketPath != "" {
			if resp, err := callWorkerSocket(cur.SocketPath, workerIPCReq{Op: op, TurnID: meta.TurnID}, 250*time.Millisecond); err == nil && resp != nil && resp.OK && resp.TurnID == meta.TurnID {
				return resp, nil
			}
		}
		if !canWait || time.Now().After(deadline) || !isActiveTurnStatus(cur.Status) {
			return nil, errors.New("worker socket unreachable")
		}
		time.Sleep(15 * time.Millisecond)
	}
}

func probeLiveWorker(meta *TurnSpoolMeta, waitIfStarting time.Duration) (*workerIPCResp, bool) {
	resp, err := callWorkerTurnSocket(meta, "ping", waitIfStarting)
	return resp, err == nil
}

func pingWorkerSocket(meta *TurnSpoolMeta) bool {
	_, ok := probeLiveWorker(meta, 0)
	return ok
}

func sendWorkerCancelResp(meta *TurnSpoolMeta) (*workerIPCResp, error) {
	return callWorkerTurnSocket(meta, "cancel", 350*time.Millisecond)
}

func sendWorkerCancel(meta *TurnSpoolMeta) error {
	_, err := sendWorkerCancelResp(meta)
	return err
}

func (h *HeadlessRunner) isOwnedProcessLocked(cmd *exec.Cmd) bool {
	if h == nil || cmd == nil || cmd.Process == nil || cmd.Process.Pid <= 1 {
		return false
	}
	for _, oc := range h.ownedWorkers {
		if oc == cmd {
			return true
		}
	}
	return false
}

func (h *HeadlessRunner) isOwnedProcess(cmd *exec.Cmd) bool {
	if h == nil || cmd == nil || cmd.Process == nil || cmd.Process.Pid <= 1 {
		return false
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.isOwnedProcessLocked(cmd)
}

func (h *HeadlessRunner) isTurnWorkerOwnedAlive(turnID string) bool {
	if h == nil || turnID == "" {
		return false
	}
	h.mu.RLock()
	oc := h.ownedWorkers[turnID]
	h.mu.RUnlock()
	return oc != nil && oc.Process != nil && oc.Process.Pid > 1
}

func (h *HeadlessRunner) isSpoolWorkerLive(meta *TurnSpoolMeta) bool {
	if meta == nil || meta.TurnID == "" {
		return false
	}
	if h.isTurnWorkerOwnedAlive(meta.TurnID) {
		return true
	}
	_, ok := probeLiveWorker(meta, 150*time.Millisecond)
	return ok
}

func (h *HeadlessRunner) terminateVerifiedWorker(meta *TurnSpoolMeta, sig syscall.Signal) {
	if meta == nil || meta.TurnID == "" {
		return
	}
	if resp, ok := probeLiveWorker(meta, 150*time.Millisecond); ok {
		if resp.ChildPID > 1 {
			_ = syscall.Kill(-resp.ChildPID, sig)
			_ = syscall.Kill(resp.ChildPID, sig)
		}
		if resp.WorkerPID > 1 {
			_ = syscall.Kill(resp.WorkerPID, sig)
		}
		return
	}
	if h != nil {
		h.mu.RLock()
		ownedCmd := h.ownedWorkers[meta.TurnID]
		h.mu.RUnlock()
		if ownedCmd != nil && ownedCmd.Process != nil && ownedCmd.Process.Pid > 1 {
			_ = ownedCmd.Process.Signal(sig)
		}
	}
}
