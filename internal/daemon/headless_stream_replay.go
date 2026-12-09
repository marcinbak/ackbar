package daemon

import (
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	agentpkg "ackbar/internal/agent"
)

func parseChatStreamReplayCursor(r *http.Request) (string, int64) {
	reqTurnID := strings.TrimSpace(r.URL.Query().Get("turn_id"))
	var afterSeq int64
	if rawAfter := strings.TrimSpace(r.URL.Query().Get("after_seq")); rawAfter != "" {
		if parsed, err := strconv.ParseInt(rawAfter, 10, 64); err == nil && parsed >= 0 {
			afterSeq = parsed
		}
	}
	if lastEventID := strings.TrimSpace(r.Header.Get("Last-Event-ID")); afterSeq == 0 && lastEventID != "" {
		if idx := strings.LastIndexByte(lastEventID, ':'); idx >= 0 {
			if parsed, err := strconv.ParseInt(strings.TrimSpace(lastEventID[idx+1:]), 10, 64); err == nil && parsed >= 0 {
				afterSeq = parsed
				if reqTurnID == "" && idx > 0 {
					reqTurnID = strings.TrimSpace(lastEventID[:idx])
				}
			}
		} else if parsed, err := strconv.ParseInt(lastEventID, 10, 64); err == nil && parsed >= 0 {
			afterSeq = parsed
		}
	}
	return reqTurnID, afterSeq
}

// SubscribeWithReplay subscribes to live events BEFORE reading the turn spool and deduplicates by Seq so reconnects never miss or duplicate deltas.
func (h *HeadlessRunner) SubscribeWithReplay(sessionID, reqTurnID string, afterSeq int64, streamAgent string) (chan ChatStreamEvent, func()) {
	liveCh, liveCleanup := h.Subscribe(sessionID)
	reg := h.pluginRegistry()

	h.mu.RLock()
	meta := h.findSpoolForSessionLocked(sessionID, "")
	h.mu.RUnlock()
	if meta != nil && meta.MetaPath != "" {
		if dm, err := ReadTurnSpoolMeta(meta.MetaPath); err == nil && dm != nil {
			meta = dm
		}
	}

	var replayEvents []ChatStreamEvent
	var replayTurnID string
	var maxReplayedSeq int64

	if meta != nil {
		isActive := (isActiveTurnStatus(meta.Status) && h.isSpoolWorkerLive(meta)) || h.IsRunning(sessionID)
		shouldReplay := false
		readAfter := afterSeq
		if reqTurnID != "" {
			if meta.TurnID == reqTurnID {
				shouldReplay = true
			} else if isActive {
				shouldReplay = true
				readAfter = 0
			}
		} else if afterSeq > 0 || isActive {
			shouldReplay = true
		}
		if shouldReplay {
			replayTurnID = meta.TurnID
			if events, maxSeq, err := ReadTurnSpoolAfter(meta.SpoolPath, readAfter); err == nil {
				replayEvents = events
				if maxSeq > maxReplayedSeq {
					maxReplayedSeq = maxSeq
				}
			}
		}
	} else if reqTurnID == "" && afterSeq == 0 {
		if activeMsg, ok := h.GetActiveTurnPrompt(sessionID); ok && strings.TrimSpace(activeMsg.Content) != "" {
			replayEvents = []ChatStreamEvent{{
				SessionID: sessionID,
				TurnID:    activeMsg.TurnID,
				Type:      "turn_start",
				Text:      cleanActivePromptWithRegistry(reg, streamAgent, activeMsg.Content),
				Timestamp: activeMsg.Timestamp,
			}}
		}
	}

	outCh := make(chan ChatStreamEvent, 2048)
	done := make(chan struct{})
	var closeOnce sync.Once
	cleanup := func() {
		closeOnce.Do(func() {
			close(done)
			liveCleanup()
		})
	}

	go func() {
		defer close(outCh)
		for _, evt := range replayEvents {
			if evt.Type == "session_init" || evt.Type == "model_detected" || evt.Type == "effort_detected" {
				continue
			}
			if evt.Type == "turn_start" && evt.Text != "" {
				evt.Text = cleanActivePromptWithRegistry(reg, streamAgent, evt.Text)
			}
			select {
			case outCh <- evt:
			case <-done:
				return
			}
		}
		for {
			select {
			case <-done:
				return
			case evt, ok := <-liveCh:
				if !ok {
					return
				}
				if evt.Type == "session_init" || evt.Type == "model_detected" || evt.Type == "effort_detected" {
					continue
				}
				if replayTurnID != "" && evt.TurnID == replayTurnID && evt.Seq > 0 && evt.Seq <= maxReplayedSeq {
					continue
				}
				if evt.TurnID != "" && evt.Seq > 0 {
					if evt.TurnID != replayTurnID {
						replayTurnID, maxReplayedSeq = evt.TurnID, evt.Seq
					} else if evt.Seq > maxReplayedSeq {
						maxReplayedSeq = evt.Seq
					}
				}
				if evt.Type == "turn_start" && evt.Text != "" {
					evt.Text = cleanActivePromptWithRegistry(reg, streamAgent, evt.Text)
				}
				select {
				case outCh <- evt:
				case <-done:
					return
				}
			}
		}
	}()
	return outCh, cleanup
}

func buildInFlightTurnPayload(snap *InFlightTurnSnapshot, assistantContent string, includePrompt bool) map[string]interface{} {
	payload := map[string]interface{}{
		"turn_id":             snap.TurnID,
		"last_seq":            snap.LastSeq,
		"active":              snap.IsActive,
		"assistant_text":      assistantContent,
		"thinking":            snap.ThinkingText,
		"tool_calls":          snap.ToolCalls,
		"timestamp":           snap.UserTimestamp,
		"activity_started_at": snap.ActivityStartedAt,
		"activity_kind":       snap.ActivityKind,
	}
	if includePrompt {
		payload["prompt"] = snap.UserPrompt
	}
	if snap.Blocked != nil {
		payload["blocked"] = snap.Blocked
	}
	if snap.ChecklistCleared {
		payload["checklist_cleared"] = true
	} else if snap.HasChecklist {
		payload["checklist"] = agentpkg.CloneChecklist(snap.Checklist)
	}
	return payload
}

func isMarkdownImageRefParagraph(p string) bool {
	p = strings.TrimSpace(p)
	if !strings.HasPrefix(p, "![") || !strings.HasSuffix(p, ")") {
		return false
	}
	return strings.Contains(p, "](")
}

func stripPreAnswerAssistantPrefix(spoolText string, msgs []TranscriptMessage, matchedUserIdx, lastMidTurnUserIdx int) string {
	rem := strings.TrimSpace(spoolText)
	if rem == "" || matchedUserIdx < 0 || lastMidTurnUserIdx <= matchedUserIdx {
		return spoolText
	}
	for i := matchedUserIdx + 1; i < lastMidTurnUserIdx; i++ {
		if msgs[i].Role != "assistant" {
			continue
		}
		seg := strings.TrimSpace(msgs[i].Content)
		if seg == "" {
			continue
		}
		if strings.HasPrefix(rem, seg) {
			rem = strings.TrimSpace(rem[len(seg):])
			continue
		}
		parts := strings.Split(seg, "\n\n")
		for _, p := range parts {
			p = strings.TrimSpace(p)
			if p == "" {
				continue
			}
			if strings.HasPrefix(rem, p) {
				rem = strings.TrimSpace(rem[len(p):])
				continue
			}
			// Disk parser appends markdown image refs from tool_result blocks that do not
			// exist in the live text_delta spool; skip them without aborting prefix stripping.
			if isMarkdownImageRefParagraph(p) {
				continue
			}
			break
		}
	}
	return rem
}

func (s *Server) mergeInFlightSpoolIntoTranscript(transcript *Transcript, sess *Session, sessionID, nativeID, agent, cwd string) (*Transcript, map[string]interface{}) {
	if s.headless == nil {
		return transcript, nil
	}
	snap := s.headless.GetInFlightTurnSnapshot(sess, sessionID, nativeID, agent)
	if transcript == nil {
		if snap != nil || (sess != nil && sess.EngineType == EngineHeadless) {
			transcript = &Transcript{
				SessionID: sessionID,
				NativeID:  nativeID,
				Agent:     agent,
				Cwd:       cwd,
				Messages:  make([]TranscriptMessage, 0),
			}
		} else {
			return nil, nil
		}
	}
	if snap == nil {
		return transcript, nil
	}

	msgs := transcript.Messages
	n := len(msgs)
	threshold := snap.UserTimestamp.Add(-5 * time.Second)
	lastUserIdx := -1
	matchedUserIdx := -1
	for i := n - 1; i >= 0; i-- {
		if msgs[i].Role == "user" {
			if lastUserIdx < 0 {
				lastUserIdx = i
			}
			if strings.TrimSpace(snap.UserPrompt) != "" &&
				promptsMatchActiveTurn(msgs[i].Content, snap.UserPrompt) &&
				(i == n-1 || !msgs[i].Timestamp.Before(threshold) || !msgs[n-1].Timestamp.Before(threshold)) {
				matchedUserIdx = i
				break
			}
			// Keep scanning past mid-turn Q&A/feedback user entries within the turn window.
			if !snap.UserTimestamp.IsZero() && msgs[i].Timestamp.Before(threshold) {
				break
			}
		}
	}

	hasNewerCompletedTurnOnDisk := false
	if matchedUserIdx < 0 && lastUserIdx >= 0 && n-1 > lastUserIdx && msgs[n-1].Role == "assistant" {
		refTS := snap.UserTimestamp
		if refTS.IsZero() {
			refTS = snap.UpdatedAt
		}
		if refTS.IsZero() && snap.Blocked != nil {
			refTS = snap.Blocked.Since
		}
		if !refTS.IsZero() && msgs[lastUserIdx].Timestamp.After(refTS.Add(2*time.Second)) {
			hasNewerCompletedTurnOnDisk = true
		}
	}

	sessID := sessionID
	if sess != nil && sess.ID != "" {
		sessID = sess.ID
	}
	isLiveBlockOwner := s.headless.IsRunning(sessionID) ||
		s.headless.IsBlockedControl(sessionID) ||
		s.headless.HasInteractiveBlock(sessionID) ||
		(sessID != "" && (s.headless.IsRunning(sessID) || s.headless.IsBlockedControl(sessID) || s.headless.HasInteractiveBlock(sessID))) ||
		(nativeID != "" && (s.headless.IsRunning(nativeID) || s.headless.IsBlockedControl(nativeID) || s.headless.HasInteractiveBlock(nativeID))) ||
		(sess != nil && sess.State == StateBlocked)
	liveBlocked := snap.Blocked != nil && isLiveBlockOwner && !hasNewerCompletedTurnOnDisk
	if liveBlocked {
		snap.IsActive = false
	} else {
		snap.Blocked = nil
	}

	if !snap.IsSynthetic && strings.TrimSpace(snap.UserPrompt) == "" && !liveBlocked {
		return transcript, nil
	}

	hasError := snap.StreamHadError || strings.TrimSpace(snap.LastErrorText) != ""
	errText := strings.TrimSpace(snap.LastErrorText)
	hasStreamedAssistant := strings.TrimSpace(snap.AssistantText) != "" || strings.TrimSpace(snap.ThinkingText) != "" || len(snap.ToolCalls) > 0 || snap.HasChecklist || errText != ""
	assistantContent := snap.AssistantText
	if errText != "" {
		if strings.TrimSpace(assistantContent) == "" {
			assistantContent = errText
		} else if !strings.Contains(assistantContent, errText) {
			assistantContent = strings.TrimRight(assistantContent, "\n") + "\n\n" + errText
		}
	}

	if (snap.IsSynthetic || liveBlocked) && strings.TrimSpace(snap.UserPrompt) == "" {
		if !hasStreamedAssistant && !liveBlocked {
			return transcript, nil
		}
		if hasStreamedAssistant {
			sameSyntheticAssistant := n > 0 && msgs[n-1].Role == "assistant" &&
				((snap.TurnID != "" && msgs[n-1].TurnID == snap.TurnID) ||
					(msgs[n-1].TurnID == "" && !snap.UserTimestamp.IsZero() &&
						(!msgs[n-1].Timestamp.Before(snap.UserTimestamp) ||
							(!msgs[n-1].Timestamp.Before(snap.UserTimestamp.Add(-100*time.Millisecond)) &&
								strings.TrimSpace(assistantContent) != "" &&
								strings.TrimSpace(msgs[n-1].Content) == strings.TrimSpace(assistantContent)))))
			if !snap.IsActive && !liveBlocked {
				if !snap.FinishedAt.IsZero() && time.Since(snap.FinishedAt) > 10*time.Second {
					return transcript, nil
				}
				if sameSyntheticAssistant {
					return transcript, nil
				}
			}
			if sameSyntheticAssistant {
				msgs[n-1].InFlight = snap.IsActive
				if snap.TurnID != "" {
					msgs[n-1].TurnID = snap.TurnID
				}
				if len(assistantContent) > len(msgs[n-1].Content) {
					msgs[n-1].Content = assistantContent
				}
				if len(snap.ThinkingText) > len(msgs[n-1].Thinking) {
					msgs[n-1].Thinking = snap.ThinkingText
				}
				if len(snap.ToolCalls) > len(msgs[n-1].ToolCalls) {
					msgs[n-1].ToolCalls = snap.ToolCalls
				}
				if snap.ChecklistCleared {
					msgs[n-1].Checklist = nil
					msgs[n-1].ChecklistCleared = true
				} else if snap.HasChecklist {
					msgs[n-1].Checklist = agentpkg.CloneChecklist(snap.Checklist)
					msgs[n-1].ChecklistCleared = false
				}
			} else {
				msgs = append(msgs, TranscriptMessage{
					Role:             "assistant",
					Content:          assistantContent,
					Thinking:         snap.ThinkingText,
					ToolCalls:        snap.ToolCalls,
					Checklist:        agentpkg.CloneChecklist(snap.Checklist),
					ChecklistCleared: snap.ChecklistCleared,
					Timestamp:        snap.UpdatedAt,
					TurnID:           snap.TurnID,
					InFlight:         snap.IsActive,
				})
			}
		}
		transcript.Messages = msgs
		return transcript, buildInFlightTurnPayload(snap, assistantContent, false)
	}

	asstIdx := -1
	lastMidTurnUserIdx := -1
	if matchedUserIdx >= 0 {
		for i := n - 1; i > matchedUserIdx; i-- {
			if msgs[i].Role == "assistant" && asstIdx < 0 {
				asstIdx = i
			}
			if msgs[i].Role == "user" && lastMidTurnUserIdx < 0 {
				lastMidTurnUserIdx = i
			}
		}
	}
	hasUnhandledError := errText != "" && (asstIdx <= matchedUserIdx || !strings.Contains(msgs[asstIdx].Content, errText))

	// Suppress spool synthesis once the provider transcript on disk covers the completed turn.
	if !snap.IsActive && !liveBlocked {
		if hasNewerCompletedTurnOnDisk {
			return transcript, nil
		}
		spoolText := strings.TrimSpace(snap.AssistantText)
		diskTextLen := 0
		diskCombined := ""
		if matchedUserIdx >= 0 && asstIdx > matchedUserIdx {
			var parts []string
			for i := matchedUserIdx + 1; i < len(msgs); i++ {
				if msgs[i].Role == "assistant" {
					if c := strings.TrimSpace(msgs[i].Content); c != "" {
						parts = append(parts, c)
					}
				}
			}
			diskCombined = strings.Join(parts, "\n\n")
			diskTextLen = len(diskCombined)
		}
		diskHasChecklist := asstIdx > matchedUserIdx && (len(msgs[asstIdx].Checklist) > 0 || msgs[asstIdx].ChecklistCleared)
		diskCoversText := spoolText == "" || (diskTextLen > 0 && (diskTextLen >= len(spoolText) || strings.Contains(diskCombined, spoolText)))
		diskHasContent := asstIdx > matchedUserIdx && ((diskTextLen > 0 && diskCoversText) || (spoolText == "" && diskHasChecklist))
		diskMatchesChecklist := !snap.HasChecklist ||
			(asstIdx > matchedUserIdx && ((snap.ChecklistCleared && msgs[asstIdx].ChecklistCleared) || (!snap.ChecklistCleared && len(msgs[asstIdx].Checklist) > 0)))
		if matchedUserIdx >= 0 && !hasUnhandledError && ((diskHasContent && diskMatchesChecklist) || !hasStreamedAssistant) {
			if snap.TurnID != "" {
				msgs[matchedUserIdx].TurnID = snap.TurnID
				if asstIdx > matchedUserIdx {
					msgs[asstIdx].TurnID = snap.TurnID
				}
			}
			transcript.Messages = msgs
			return transcript, nil
		}
		if matchedUserIdx < 0 && !hasError && (snap.WasCancelled || (!snap.FinishedAt.IsZero() && time.Since(snap.FinishedAt) > 10*time.Second)) {
			return transcript, nil
		}
		if matchedUserIdx < 0 && hasError && n > 0 && !snap.FinishedAt.IsZero() && msgs[n-1].Timestamp.After(snap.FinishedAt) {
			return transcript, nil
		}
	}

	effectiveAssistantContent := assistantContent
	if matchedUserIdx < 0 {
		msgs = append(msgs, TranscriptMessage{
			Role:      "user",
			Content:   snap.UserPrompt,
			Timestamp: snap.UserTimestamp,
			TurnID:    snap.TurnID,
			InFlight:  snap.IsActive,
		})
		if hasStreamedAssistant {
			msgs = append(msgs, TranscriptMessage{
				Role:             "assistant",
				Content:          assistantContent,
				Thinking:         snap.ThinkingText,
				ToolCalls:        snap.ToolCalls,
				Checklist:        agentpkg.CloneChecklist(snap.Checklist),
				ChecklistCleared: snap.ChecklistCleared,
				Timestamp:        snap.UpdatedAt,
				TurnID:           snap.TurnID,
				InFlight:         snap.IsActive,
			})
		}
	} else if lastMidTurnUserIdx > matchedUserIdx {
		if snap.TurnID != "" {
			msgs[matchedUserIdx].TurnID = snap.TurnID
		}
		// Mid-turn Q&A/feedback user bubble is already on disk: keep pre-answer
		// assistant bubbles intact and only reconcile the post-answer remainder.
		postText := stripPreAnswerAssistantPrefix(snap.AssistantText, msgs, matchedUserIdx, lastMidTurnUserIdx)
		postContent := postText
		if errText != "" {
			if strings.TrimSpace(postContent) == "" {
				postContent = errText
			} else if !strings.Contains(postContent, errText) {
				postContent = strings.TrimRight(postContent, "\n") + "\n\n" + errText
			}
		}
		effectiveAssistantContent = postContent
		postThinking := snap.PostControlThinking
		postToolCalls := snap.PostControlToolCalls
		postAsstIdx := -1
		for i := n - 1; i > lastMidTurnUserIdx; i-- {
			if msgs[i].Role == "assistant" {
				postAsstIdx = i
				break
			}
		}
		if postAsstIdx > lastMidTurnUserIdx {
			if snap.TurnID != "" {
				msgs[postAsstIdx].TurnID = snap.TurnID
			}
			if snap.IsActive {
				msgs[postAsstIdx].InFlight = true
			} else if liveBlocked {
				msgs[postAsstIdx].InFlight = false
			}
			if len(postText) > len(msgs[postAsstIdx].Content) {
				msgs[postAsstIdx].Content = postText
			}
			if errText != "" && !strings.Contains(msgs[postAsstIdx].Content, errText) {
				trimmed := strings.TrimRight(msgs[postAsstIdx].Content, "\n")
				if trimmed == "" {
					msgs[postAsstIdx].Content = errText
				} else {
					msgs[postAsstIdx].Content = trimmed + "\n\n" + errText
				}
			}
			if len(postThinking) > len(msgs[postAsstIdx].Thinking) {
				msgs[postAsstIdx].Thinking = postThinking
			}
			if (len(msgs[postAsstIdx].ToolCalls) == 0 && len(postToolCalls) > 0) || (liveBlocked && len(postToolCalls) > len(msgs[postAsstIdx].ToolCalls)) {
				msgs[postAsstIdx].ToolCalls = postToolCalls
			}
			if snap.PostControlChecklistCleared {
				msgs[postAsstIdx].Checklist = nil
				msgs[postAsstIdx].ChecklistCleared = true
			} else if snap.PostControlHasChecklist {
				msgs[postAsstIdx].Checklist = agentpkg.CloneChecklist(snap.Checklist)
				msgs[postAsstIdx].ChecklistCleared = false
			}
		} else if strings.TrimSpace(postContent) != "" || strings.TrimSpace(postThinking) != "" || len(postToolCalls) > 0 || snap.PostControlHasChecklist || errText != "" {
			var postChecklist []agentpkg.ChecklistItem
			if snap.PostControlHasChecklist && !snap.PostControlChecklistCleared {
				postChecklist = agentpkg.CloneChecklist(snap.Checklist)
			}
			msgs = append(msgs, TranscriptMessage{
				Role:             "assistant",
				Content:          postContent,
				Thinking:         postThinking,
				ToolCalls:        postToolCalls,
				Checklist:        postChecklist,
				ChecklistCleared: snap.PostControlChecklistCleared,
				Timestamp:        snap.UpdatedAt,
				TurnID:           snap.TurnID,
				InFlight:         snap.IsActive,
			})
		}
	} else {
		if snap.TurnID != "" {
			msgs[matchedUserIdx].TurnID = snap.TurnID
		}
		if asstIdx > matchedUserIdx {
			if snap.TurnID != "" {
				msgs[asstIdx].TurnID = snap.TurnID
			}
			if snap.IsActive {
				msgs[asstIdx].InFlight = true
			} else if liveBlocked {
				msgs[asstIdx].InFlight = false
			}
			if len(snap.AssistantText) > len(msgs[asstIdx].Content) {
				msgs[asstIdx].Content = snap.AssistantText
			}
			if errText != "" && !strings.Contains(msgs[asstIdx].Content, errText) {
				trimmed := strings.TrimRight(msgs[asstIdx].Content, "\n")
				if trimmed == "" {
					msgs[asstIdx].Content = errText
				} else {
					msgs[asstIdx].Content = trimmed + "\n\n" + errText
				}
			}
			if len(snap.ThinkingText) > len(msgs[asstIdx].Thinking) {
				msgs[asstIdx].Thinking = snap.ThinkingText
			}
			if (len(msgs[asstIdx].ToolCalls) == 0 && len(snap.ToolCalls) > 0) || (liveBlocked && len(snap.ToolCalls) > len(msgs[asstIdx].ToolCalls)) {
				msgs[asstIdx].ToolCalls = snap.ToolCalls
			}
			if snap.ChecklistCleared {
				msgs[asstIdx].Checklist = nil
				msgs[asstIdx].ChecklistCleared = true
			} else if snap.HasChecklist {
				msgs[asstIdx].Checklist = agentpkg.CloneChecklist(snap.Checklist)
				msgs[asstIdx].ChecklistCleared = false
			}
		} else if hasStreamedAssistant {
			msgs = append(msgs, TranscriptMessage{
				Role:             "assistant",
				Content:          assistantContent,
				Thinking:         snap.ThinkingText,
				ToolCalls:        snap.ToolCalls,
				Checklist:        agentpkg.CloneChecklist(snap.Checklist),
				ChecklistCleared: snap.ChecklistCleared,
				Timestamp:        snap.UpdatedAt,
				TurnID:           snap.TurnID,
				InFlight:         snap.IsActive,
			})
		}
	}
	transcript.Messages = msgs
	return transcript, buildInFlightTurnPayload(snap, effectiveAssistantContent, true)
}
