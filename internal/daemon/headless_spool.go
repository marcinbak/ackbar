package daemon

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"ackbar/internal/agent"
)

// TurnSpoolMeta persists worker sidecar metadata at 0600 without environment variables or secrets.
type TurnSpoolMeta struct {
	TurnID                 string                 `json:"turn_id"`
	SessionID              string                 `json:"session_id"`
	OrigSessionID          string                 `json:"orig_session_id,omitempty"`
	NativeID               string                 `json:"native_id"`
	Agent                  string                 `json:"agent"`
	Cwd                    string                 `json:"cwd,omitempty"`
	Prompt                 string                 `json:"prompt"`
	Bin                    string                 `json:"bin"`
	Args                   []string               `json:"args,omitempty"`
	SocketPath             string                 `json:"socket_path"`
	SocketTempDir          string                 `json:"socket_temp_dir,omitempty"`
	SpoolPath              string                 `json:"spool_path"`
	MetaPath               string                 `json:"meta_path,omitempty"`
	WorkerID               string                 `json:"worker_id,omitempty"`
	WorkerMetaPath         string                 `json:"worker_meta_path,omitempty"`
	WorkerPID              int                    `json:"worker_pid,omitempty"`
	ChildPID               int                    `json:"child_pid,omitempty"`
	StartedAt              time.Time              `json:"started_at"`
	FinishedAt             time.Time              `json:"finished_at,omitempty"`
	Status                 string                 `json:"status"`
	ExitCode               int                    `json:"exit_code"`
	StderrTail             string                 `json:"stderr_tail,omitempty"`
	FinalizedByDaemon      bool                   `json:"finalized_by_daemon,omitempty"`
	IsSynthetic            bool                   `json:"is_synthetic,omitempty"`
	PendingControl         *PendingControlRequest `json:"pending_control,omitempty"`
	SeedChecklist          []agent.ChecklistItem  `json:"seed_checklist,omitempty"`
	SeedChecklistCleared   bool                   `json:"seed_checklist_cleared,omitempty"`
	SeedChecklistHighWater int                    `json:"seed_checklist_high_water,omitempty"`
}

type InFlightTurnSnapshot struct {
	TurnID                      string
	SessionID                   string
	NativeID                    string
	UserPrompt                  string
	UserTimestamp               time.Time
	AssistantText               string
	ThinkingText                string
	ToolCalls                   []string
	PostControlThinking         string
	PostControlToolCalls        []string
	PostControlHasChecklist     bool
	PostControlChecklistCleared bool
	Checklist                   []agent.ChecklistItem
	HasChecklist                bool
	ChecklistCleared            bool
	ResultText                  string
	LastTurnText                string
	LastErrorText               string
	Blocked                     *Blocked
	StreamHadError              bool
	WasCancelled                bool
	IsSynthetic                 bool
	IsTerminal                  bool
	SawControlResolved          bool
	LastSeq                     int64
	IsActive                    bool
	FinishedAt                  time.Time
	UpdatedAt                   time.Time
	ActivityStartedAt           time.Time
	ActivityKind                string
}

func DefaultHeadlessRunDir(dbPath string) string {
	trimmed := strings.TrimSpace(dbPath)
	if trimmed == "" || trimmed == ":memory:" || strings.HasPrefix(trimmed, "file:") {
		return ""
	}
	clean := filepath.Clean(trimmed)
	dir := filepath.Dir(clean)
	// Relative working-directory test DBs use an ephemeral temp run dir to avoid polluting the repo.
	if dir == "." {
		return ""
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if clean == filepath.Join(home, ".config", "ackbar", "ackbard.db") || clean == filepath.Join(home, ".ackbard.db") {
			return filepath.Join(home, ".config", "ackbar", "run")
		}
	}
	return filepath.Join(dir, "run")
}

func (h *HeadlessRunner) resolveRunDir(create bool) (string, error) {
	var runDir string
	if h.db != nil {
		runDir = DefaultHeadlessRunDir(h.db.Path())
	}
	if runDir == "" {
		h.mu.Lock()
		if h.fallbackRunDir == "" && create {
			td, err := os.MkdirTemp("", "ackbar-headless-run-*")
			if err != nil {
				h.mu.Unlock()
				return "", err
			}
			_ = os.Chmod(td, 0700)
			h.fallbackRunDir = td
		}
		runDir = h.fallbackRunDir
		h.mu.Unlock()
	}
	if runDir == "" {
		return "", nil
	}
	if create {
		if err := os.MkdirAll(runDir, 0700); err != nil {
			return "", err
		}
		return runDir, os.Chmod(runDir, 0700)
	}
	if _, err := os.Stat(runDir); err != nil {
		return "", nil
	}
	return runDir, nil
}

func cleanupTurnSocketArtifacts(meta *TurnSpoolMeta) {
	if meta == nil {
		return
	}
	if meta.SocketPath != "" {
		_ = os.Remove(meta.SocketPath)
	}
	if meta.SocketTempDir != "" {
		_ = os.RemoveAll(meta.SocketTempDir)
	}
}

func removeTurnSpoolFiles(metaPath string, meta *TurnSpoolMeta) {
	if meta == nil || meta.WorkerMetaPath == "" || !fileExists(meta.WorkerMetaPath) {
		cleanupTurnSocketArtifacts(meta)
	}
	if meta != nil {
		if meta.SpoolPath != "" {
			_ = os.Remove(meta.SpoolPath)
		}
		if meta.MetaPath != "" {
			_ = os.Remove(meta.MetaPath)
		}
	}
	if metaPath != "" {
		_ = os.Remove(metaPath)
	}
}

func WriteTurnSpoolMeta(metaPath string, meta *TurnSpoolMeta) error {
	if metaPath == "" || meta == nil {
		return fmt.Errorf("invalid meta path or nil meta")
	}
	data, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(metaPath), ".meta-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if err := tmp.Chmod(0600); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, metaPath); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return os.Chmod(metaPath, 0600)
}

func ReadTurnSpoolMeta(metaPath string) (*TurnSpoolMeta, error) {
	data, err := os.ReadFile(metaPath)
	if err != nil {
		return nil, err
	}
	var meta TurnSpoolMeta
	if err := json.Unmarshal(data, &meta); err != nil {
		return nil, err
	}
	if meta.MetaPath == "" {
		meta.MetaPath = metaPath
	}
	return &meta, nil
}

type TurnSpoolWriter struct {
	mu     sync.Mutex
	file   *os.File
	path   string
	turnID string
	seq    int64
	closed bool
	subs   map[chan ChatStreamEvent]struct{}
}

func OpenTurnSpoolWriter(spoolPath, turnID string) (*TurnSpoolWriter, error) {
	_, maxSeq, _ := ReadTurnSpoolAfter(spoolPath, 0)
	f, err := os.OpenFile(spoolPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return nil, err
	}
	_ = f.Chmod(0600)
	return &TurnSpoolWriter{file: f, path: spoolPath, turnID: turnID, seq: maxSeq, subs: make(map[chan ChatStreamEvent]struct{})}, nil
}

func (w *TurnSpoolWriter) Append(evt ChatStreamEvent) (ChatStreamEvent, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return evt, os.ErrClosed
	}
	w.seq++
	evt.Seq = w.seq
	if evt.TurnID == "" {
		evt.TurnID = w.turnID
	}
	if evt.Timestamp.IsZero() {
		evt.Timestamp = time.Now().UTC()
	}
	line, err := json.Marshal(evt)
	if err != nil {
		return evt, err
	}
	if _, err := w.file.Write(append(line, '\n')); err != nil {
		return evt, err
	}
	for ch := range w.subs {
		select {
		case ch <- evt:
		default:
		}
	}
	return evt, nil
}

// SubscribeFrom atomically reads sequenced events after afterSeq and registers a live channel under the writer lock.
func (w *TurnSpoolWriter) SubscribeFrom(afterSeq int64) ([]ChatStreamEvent, chan ChatStreamEvent, func(), error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	events, _, err := ReadTurnSpoolAfter(w.path, afterSeq)
	if err != nil {
		return nil, nil, func() {}, err
	}
	ch := make(chan ChatStreamEvent, 2048)
	if w.closed {
		close(ch)
		return events, ch, func() {}, nil
	}
	w.subs[ch] = struct{}{}
	return events, ch, func() {
		w.mu.Lock()
		if _, ok := w.subs[ch]; ok {
			delete(w.subs, ch)
			close(ch)
		}
		w.mu.Unlock()
	}, nil
}

func (w *TurnSpoolWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return nil
	}
	w.closed = true
	for ch := range w.subs {
		delete(w.subs, ch)
		close(ch)
	}
	return w.file.Close()
}

const maxSpoolLineBytes = 4 * 1024 * 1024

func readBoundedSpoolLine(reader *bufio.Reader) ([]byte, bool, error) {
	var lineBuf []byte
	oversized := false
	for {
		frag, err := reader.ReadSlice('\n')
		if !oversized {
			if len(lineBuf)+len(frag) > maxSpoolLineBytes {
				oversized = true
				lineBuf = nil
			} else if len(lineBuf) == 0 && err != bufio.ErrBufferFull {
				lineBuf = frag
			} else {
				lineBuf = append(lineBuf, frag...)
			}
		}
		if err == bufio.ErrBufferFull {
			continue
		}
		return lineBuf, oversized, err
	}
}

func forEachTurnSpoolEvent(spoolPath string, afterSeq int64, fn func(ChatStreamEvent)) (int64, error) {
	f, err := os.Open(spoolPath)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	defer f.Close()
	reader := bufio.NewReaderSize(f, 64*1024)
	var maxSeq int64
	for {
		line, oversized, readErr := readBoundedSpoolLine(reader)
		// Ignore oversized lines and trailing incomplete lines written concurrently before '\n'.
		if !oversized && len(line) > 0 && line[len(line)-1] == '\n' {
			if trimmed := bytes.TrimSpace(line); len(trimmed) > 0 {
				var evt ChatStreamEvent
				if json.Unmarshal(trimmed, &evt) == nil {
					if evt.Seq > maxSeq {
						maxSeq = evt.Seq
					}
					if evt.Seq > afterSeq && fn != nil {
						fn(evt)
					}
				}
			}
		}
		if readErr != nil {
			if readErr == io.EOF {
				break
			}
			return maxSeq, readErr
		}
	}
	return maxSeq, nil
}

func ReadTurnSpoolAfter(spoolPath string, afterSeq int64) ([]ChatStreamEvent, int64, error) {
	var out []ChatStreamEvent
	maxSeq, err := forEachTurnSpoolEvent(spoolPath, afterSeq, func(evt ChatStreamEvent) {
		out = append(out, evt)
	})
	return out, maxSeq, err
}

func isTerminalTurnStatus(status string) bool {
	return status == "completed" || status == "cancelled" || status == "failed"
}

func SynthesizeInFlightTurn(meta *TurnSpoolMeta, streamAgent string) (*InFlightTurnSnapshot, error) {
	return SynthesizeInFlightTurnWithRegistry(nil, meta, streamAgent)
}

func applySpoolChecklistEvent(snap *InFlightTurnSnapshot, tracker agent.ChecklistTracker, evt ChatStreamEvent) bool {
	if evt.ChecklistCleared {
		snap.Checklist = nil
		snap.HasChecklist = true
		snap.ChecklistCleared = true
		if tracker != nil {
			_, _, high := tracker.Snapshot()
			tracker.Seed(nil, true, high)
		}
		return true
	} else if len(evt.Checklist) > 0 {
		snap.Checklist = agent.CloneChecklist(evt.Checklist)
		snap.HasChecklist = true
		snap.ChecklistCleared = false
		if tracker != nil {
			_, _, high := tracker.Snapshot()
			tracker.Seed(evt.Checklist, false, high)
		}
		return true
	} else if tracker != nil && evt.ToolInput != nil {
		if items, cleared, matched := tracker.Apply(evt.ToolName, evt.ToolInput); matched {
			snap.Checklist = items
			snap.HasChecklist = true
			snap.ChecklistCleared = cleared
			return true
		}
	}
	return false
}

func isPlainApprovalAnswer(text string) bool {
	switch strings.ToLower(strings.TrimSpace(text)) {
	case "", "allow", "allow once", "allow always", "always allow",
		"approve", "approve plan", "approve and execute", "yes", "y", "ok":
		return true
	}
	return false
}

// isUserBubbleControlResolved returns true only for control resolutions that produce a
// mid-turn user entry on disk (AskUserQuestion answers or explicit non-approval rejection
// feedback), excluding plain permission/plan approvals that write no user bubble.
func isUserBubbleControlResolved(evt ChatStreamEvent, lastBlocked *Blocked) bool {
	if strings.EqualFold(strings.TrimSpace(evt.ToolName), "AskUserQuestion") {
		return true
	}
	if lastBlocked != nil && lastBlocked.Kind == BlockQuestion {
		return true
	}
	answer := strings.TrimSpace(evt.Text)
	if isPlainApprovalAnswer(answer) {
		return false
	}
	if lastBlocked != nil && (lastBlocked.Kind == BlockPermission || lastBlocked.Kind == BlockApproval) {
		lower := strings.ToLower(answer)
		if strings.HasPrefix(lower, "allow ") || strings.HasPrefix(lower, "approve ") {
			return false
		}
	}
	return true
}

func SynthesizeInFlightTurnWithRegistry(reg *agent.Registry, meta *TurnSpoolMeta, streamAgent string) (*InFlightTurnSnapshot, error) {
	if meta == nil {
		return nil, nil
	}
	agentName := streamAgent
	if agentName == "" {
		agentName = meta.Agent
	}
	userPrompt := cleanActivePromptWithRegistry(reg, agentName, meta.Prompt)
	if meta.IsSynthetic {
		userPrompt = ""
	}
	snap := &InFlightTurnSnapshot{
		TurnID: meta.TurnID, SessionID: meta.SessionID, NativeID: meta.NativeID,
		UserPrompt: userPrompt, UserTimestamp: meta.StartedAt, IsSynthetic: meta.IsSynthetic,
		IsActive:   meta.Status == "starting" || meta.Status == "running",
		IsTerminal: isTerminalTurnStatus(meta.Status),
		FinishedAt: meta.FinishedAt, UpdatedAt: meta.StartedAt,
		ActivityStartedAt: meta.StartedAt,
		ActivityKind:      "thinking",
	}
	if meta.Status == "blocked" && meta.PendingControl != nil && meta.PendingControl.Blocked != nil {
		snap.Blocked = meta.PendingControl.Blocked
	}
	var tracker agent.ChecklistTracker
	if reg != nil {
		if ce, ok := reg.AsChecklistExtractor(agentName); ok {
			tracker = ce.NewChecklistTracker()
			tracker.Seed(meta.SeedChecklist, meta.SeedChecklistCleared, meta.SeedChecklistHighWater)
		}
	}
	needsParaBreak := false
	sawUserBubbleControlResolved := false
	maxSeq, err := forEachTurnSpoolEvent(meta.SpoolPath, 0, func(evt ChatStreamEvent) {
		if !evt.Timestamp.IsZero() {
			snap.UpdatedAt = evt.Timestamp
		}
		switch evt.Type {
		case "session_init":
			if evt.NativeID != "" {
				snap.NativeID = evt.NativeID
			}
		case "turn_start":
			snap.ActivityKind = "thinking"
			if evt.Text != "" {
				snap.UserPrompt = cleanActivePromptWithRegistry(reg, agentName, evt.Text)
			}
			if !evt.Timestamp.IsZero() {
				snap.UserTimestamp = evt.Timestamp
				snap.ActivityStartedAt = evt.Timestamp
			}
		case "text_delta":
			snap.ActivityKind = "streaming"
			if needsParaBreak && snap.AssistantText != "" {
				if !strings.HasSuffix(snap.AssistantText, "\n\n") && !strings.HasPrefix(evt.Text, "\n\n") {
					if strings.HasSuffix(snap.AssistantText, "\n") || strings.HasPrefix(evt.Text, "\n") {
						snap.AssistantText += "\n"
					} else {
						snap.AssistantText += "\n\n"
					}
				}
			}
			needsParaBreak = false
			snap.AssistantText += evt.Text
			snap.LastTurnText += evt.Text
		case "thought_delta":
			if snap.ActivityKind != "thinking" {
				snap.ActivityKind = "thinking"
				if !evt.Timestamp.IsZero() {
					snap.ActivityStartedAt = evt.Timestamp
				}
			}
			snap.ThinkingText += evt.Thinking
			if sawUserBubbleControlResolved {
				snap.PostControlThinking += evt.Thinking
			}
		case "tool_start":
			snap.ActivityKind = "tool"
			if !evt.Timestamp.IsZero() {
				snap.ActivityStartedAt = evt.Timestamp
			}
			toolSummary := FormatSpoolToolSummary(evt.ToolName, evt.ToolInput)
			snap.ToolCalls = append(snap.ToolCalls, toolSummary)
			if sawUserBubbleControlResolved {
				snap.PostControlToolCalls = append(snap.PostControlToolCalls, toolSummary)
			}
			if applySpoolChecklistEvent(snap, tracker, evt) && sawUserBubbleControlResolved {
				snap.PostControlHasChecklist = true
				snap.PostControlChecklistCleared = snap.ChecklistCleared
			}
		case "checklist_update":
			if applySpoolChecklistEvent(snap, tracker, evt) && sawUserBubbleControlResolved {
				snap.PostControlHasChecklist = true
				snap.PostControlChecklistCleared = snap.ChecklistCleared
			}
		case "tool_result":
			snap.ActivityKind = "processing"
			if !evt.Timestamp.IsZero() {
				snap.ActivityStartedAt = evt.Timestamp
			}
			if evt.ToolInput != nil && len(snap.ToolCalls) > 0 && snap.ToolCalls[len(snap.ToolCalls)-1] == "call_mcp_tool" {
				resolved := FormatSpoolToolSummary(evt.ToolName, evt.ToolInput)
				snap.ToolCalls[len(snap.ToolCalls)-1] = resolved
				if sawUserBubbleControlResolved && len(snap.PostControlToolCalls) > 0 && snap.PostControlToolCalls[len(snap.PostControlToolCalls)-1] == "call_mcp_tool" {
					snap.PostControlToolCalls[len(snap.PostControlToolCalls)-1] = resolved
				}
			}
		case "interactive_block":
			snap.Blocked = evt.Blocked
			if snap.Blocked == nil && meta.PendingControl != nil && meta.PendingControl.Blocked != nil {
				snap.Blocked = meta.PendingControl.Blocked
			}
			snap.IsActive = false
			snap.IsTerminal = false
			snap.SawControlResolved = false
		case "control_resolved":
			prevBlocked := snap.Blocked
			snap.Blocked = nil
			snap.IsActive = true
			snap.IsTerminal = false
			snap.SawControlResolved = true
			if isUserBubbleControlResolved(evt, prevBlocked) {
				sawUserBubbleControlResolved = true
				snap.PostControlThinking = ""
				snap.PostControlToolCalls = nil
				snap.PostControlHasChecklist = false
				snap.PostControlChecklistCleared = false
			}
			needsParaBreak = true
		case "error":
			snap.StreamHadError, snap.IsActive, snap.IsTerminal = true, false, true
			if t := strings.TrimSpace(evt.Text); t != "" {
				snap.LastErrorText = t
			}
			if evt.Text != "" {
				snap.LastTurnText += "\n" + evt.Text
			}
		case "turn_cancelled":
			snap.WasCancelled, snap.IsActive, snap.IsTerminal = true, false, true
		case "turn_complete":
			snap.ResultText, snap.IsActive, snap.IsTerminal = evt.Text, false, true
			if evt.Text != "" {
				snap.LastTurnText += "\n" + evt.Text
				if snap.AssistantText == "" {
					snap.AssistantText = evt.Text
				}
			}
		}
	})
	snap.LastSeq = maxSeq
	if err != nil {
		return snap, err
	}
	return snap, nil
}

func metaMatchesSession(meta *TurnSpoolMeta, sessionID, nativeID string) bool {
	if meta == nil {
		return false
	}
	if sessionID != "" && (meta.SessionID == sessionID || meta.OrigSessionID == sessionID) {
		return true
	}
	if nativeID != "" && meta.NativeID == nativeID {
		return true
	}
	if parts := strings.Split(sessionID, ":"); len(parts) == 3 && parts[2] != "" {
		return meta.NativeID == parts[2] || strings.HasSuffix(meta.SessionID, ":"+parts[2])
	}
	return false
}

func (h *HeadlessRunner) findSpoolForSessionLocked(sessionID, nativeID string) *TurnSpoolMeta {
	if sessionID != "" && h.sessionSpools[sessionID] != nil {
		return h.sessionSpools[sessionID]
	}
	for k, m := range h.sessionSpools {
		if metaMatchesSession(m, sessionID, nativeID) || (nativeID != "" && strings.HasSuffix(k, ":"+nativeID)) {
			return m
		}
	}
	return nil
}

func (h *HeadlessRunner) GetInFlightTurnSnapshot(sess *Session, sessionID, nativeID, streamAgent string) *InFlightTurnSnapshot {
	if h == nil {
		return nil
	}
	reg := h.pluginRegistry()
	h.mu.RLock()
	meta := h.findSpoolForSessionLocked(sessionID, nativeID)
	if meta == nil && sess != nil && sess.ID != "" {
		meta = h.findSpoolForSessionLocked(sess.ID, sess.NativeID)
	}
	h.mu.RUnlock()

	sessID := ""
	if sess != nil {
		sessID = sess.ID
	}
	isBlockedCtrl := h.IsBlockedControl(sessionID) ||
		(sessID != "" && h.IsBlockedControl(sessID)) ||
		(nativeID != "" && h.IsBlockedControl(nativeID))
	var interactiveBlock *Blocked
	for _, cand := range []string{sessionID, sessID, nativeID} {
		if cand != "" {
			if b := h.GetInteractiveBlock(cand); b != nil {
				interactiveBlock = b
				break
			}
		}
	}

	if meta != nil {
		if meta.MetaPath != "" {
			if dm, err := ReadTurnSpoolMeta(meta.MetaPath); err == nil && dm != nil {
				meta = dm
			}
		}
		if snap, err := SynthesizeInFlightTurnWithRegistry(reg, meta, streamAgent); err == nil && snap != nil {
			// Superseded or terminal spools without an active block owner override historical interactive_block events.
			hasSessBlock := sess != nil && sess.State == StateBlocked && sess.Blocked != nil
			isSuperseded := h.isTurnSuperseded(meta.TurnID)
			isTerminal := snap.IsTerminal || isSuperseded || (isTerminalTurnStatus(meta.Status) && !isBlockedCtrl && interactiveBlock == nil && !hasSessBlock)
			isBlocked := !isTerminal && (snap.Blocked != nil || meta.Status == "blocked" || isBlockedCtrl || interactiveBlock != nil || (hasSessBlock && !snap.SawControlResolved))
			if isBlocked {
				snap.IsActive = false
				if hasSessBlock && sess.Blocked.Kind == BlockRateLimit && len(sess.Blocked.Options) == 0 {
					snap.Blocked = sess.Blocked
				} else if snap.Blocked == nil {
					if meta.PendingControl != nil && meta.PendingControl.Blocked != nil {
						snap.Blocked = meta.PendingControl.Blocked
					} else if interactiveBlock != nil {
						snap.Blocked = interactiveBlock
					} else if hasSessBlock {
						snap.Blocked = sess.Blocked
					}
				}
			} else if isTerminal {
				snap.IsActive = false
				snap.Blocked = nil
			} else if h.IsRunning(sessionID) || (sessID != "" && h.IsRunning(sessID)) {
				snap.IsActive = true
			} else {
				snap.IsActive = isActiveTurnStatus(meta.Status) && h.isSpoolWorkerLive(meta)
			}
			return snap
		}
	}

	for _, candidate := range []string{sessionID, sessID, nativeID} {
		if candidate != "" {
			if msg, ok := h.GetActiveTurnPrompt(candidate); ok && strings.TrimSpace(msg.Content) != "" {
				var blocked *Blocked
				if interactiveBlock != nil {
					blocked = interactiveBlock
				} else if sess != nil && sess.State == StateBlocked && sess.Blocked != nil {
					blocked = sess.Blocked
				}
				isBlocked := isBlockedCtrl || blocked != nil
				return &InFlightTurnSnapshot{
					TurnID:            msg.TurnID,
					SessionID:         sessionID,
					NativeID:          nativeID,
					UserPrompt:        cleanActivePromptWithRegistry(reg, streamAgent, msg.Content),
					UserTimestamp:     msg.Timestamp,
					Blocked:           blocked,
					IsActive:          !isBlocked,
					UpdatedAt:         msg.Timestamp,
					ActivityStartedAt: msg.Timestamp,
					ActivityKind:      "thinking",
				}
			}
		}
	}
	return nil
}
