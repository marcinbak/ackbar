package daemon

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"ackbar/internal/agent"
	"ackbar/internal/tmux"
)

var (
	chatAttachmentMarkdownRegex = regexp.MustCompile(`!\[Attachment\]\([^)]+\)`)
	chatAttachedFileNoticeRegex = regexp.MustCompile(`\[Attached file:\s*"[^"]+"\](?:\s*Please inspect the attached file\.)?`)
)

func cleanActivePromptWithRegistry(reg *agent.Registry, agentName, raw string) string {
	if reg != nil && strings.TrimSpace(agentName) != "" {
		if tr, ok := reg.AsTranscript(agentName); ok {
			cleaned, _ := tr.FilterUserEntry(nil, raw)
			if strings.TrimSpace(cleaned) != "" {
				return cleaned
			}
			return strings.TrimSpace(raw)
		}
	}
	cleaned := CleanClaudePrompt(raw)
	if strings.TrimSpace(cleaned) == "" {
		cleaned = strings.TrimSpace(raw)
	}
	return cleaned
}

func cleanActivePromptForAgent(agentName, raw string) string {
	return cleanActivePromptWithRegistry(nil, agentName, raw)
}

func (s *Server) cleanActivePromptForAgent(agentName, raw string) string {
	var reg *agent.Registry
	if s != nil {
		reg = s.PluginRegistry()
	}
	return cleanActivePromptWithRegistry(reg, agentName, raw)
}

func normalizePromptComparisonText(raw string) string {
	s := chatAttachmentMarkdownRegex.ReplaceAllString(raw, "")
	s = chatAttachedFileNoticeRegex.ReplaceAllString(s, "")
	return strings.Join(strings.Fields(s), " ")
}

func promptsMatchActiveTurn(msgContent, activeContent string) bool {
	normMsg := normalizePromptComparisonText(msgContent)
	normActive := normalizePromptComparisonText(activeContent)
	if normMsg == "" || normActive == "" {
		return false
	}
	if normMsg == normActive {
		return true
	}
	shorter, longer := normMsg, normActive
	if len(shorter) > len(longer) {
		shorter, longer = normActive, normMsg
	}
	return strings.HasPrefix(longer, shorter) && (strings.HasPrefix(shorter, "/") || len(shorter) >= 64)
}

func (s *Server) reportHeadlessTurnError(sess *Session, err error) {
	if sess == nil || err == nil {
		return
	}
	log.Printf("[Headless] RunTurn failed for session %s: %v", sess.ID, err)
	if s.headless != nil {
		s.headless.Emit(sess.ID, ChatStreamEvent{
			SessionID: sess.ID,
			Type:      "error",
			Text:      err.Error(),
			IsError:   true,
			Timestamp: time.Now().UTC(),
		})
	}
	if s.headless == nil || !s.headless.IsRunning(sess.ID) {
		cur := sess
		if s.db != nil {
			if dbSess, dbErr := s.db.GetSession(sess.ID); dbErr == nil && dbSess != nil {
				cur = dbSess
			}
		}
		if cur != nil && (cur.State == StateWorking || cur.State == StateIdle) {
			cur.State = StateIdle
			cur.PID = 0
			cur.Activity = fmt.Sprintf("Error: %v", err)
			cur.LastEventAt = time.Now()
			cur.LastStateChangeAt = time.Now()
			if s.db != nil {
				_ = s.db.SaveSession(cur)
			}
			s.broadcast(cur)
		}
	}
}

func (s *Server) dispatchHeadlessPrompt(sess *Session, promptText string) {
	if s.headless == nil || sess == nil {
		return
	}
	err := s.headless.RunTurn(context.Background(), sess, promptText)
	if err == nil {
		return
	}
	if errors.Is(err, ErrTurnInProgress) {
		s.headless.EnqueuePrompt(sess.ID, promptText)
		s.headless.EmitQueueUpdate(sess.ID)
		// Drain immediately if the competing turn finished before EnqueuePrompt ran.
		if !s.headless.IsRunning(sess.ID) {
			targetSess := sess
			if s.db != nil {
				if dbSess, dbErr := s.db.GetSession(sess.ID); dbErr == nil && dbSess != nil {
					targetSess = dbSess
				}
			}
			if targetSess != nil && !targetSess.Deleted && !targetSess.IsDone {
				if _, dErr := s.headless.DispatchNextQueuedPrompt(context.Background(), targetSess); dErr != nil && !errors.Is(dErr, ErrTurnInProgress) {
					s.reportHeadlessTurnError(targetSess, dErr)
				}
			}
		}
		return
	}
	s.reportHeadlessTurnError(sess, err)
}

func (s *Server) handlePrompt(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		SessionID    string `json:"session_id"`
		Prompt       string `json:"prompt"`
		DelaySeconds int    `json:"delay_seconds,omitempty"`
		DeliverAt    string `json:"deliver_at,omitempty"`
		ClientTurnID string `json:"client_turn_id,omitempty"`
	}
	bodyBytes, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "Failed to read request body", http.StatusBadRequest)
		return
	}
	if err := json.Unmarshal(bodyBytes, &req); err != nil {
		http.Error(w, "Invalid payload", http.StatusBadRequest)
		return
	}

	req.ClientTurnID = strings.TrimSpace(req.ClientTurnID)
	if len(req.ClientTurnID) > 128 {
		http.Error(w, "client_turn_id exceeds 128 characters", http.StatusBadRequest)
		return
	}

	if req.SessionID == "" || req.Prompt == "" {
		http.Error(w, "Missing session_id or prompt", http.StatusBadRequest)
		return
	}

	sess, handled := s.resolveSessionOrProxy(w, r.Method, req.SessionID, "application/json", bytes.NewReader(bodyBytes), func(_ *Session) string {
		return "/v1/sessions/prompt"
	})
	if handled {
		return
	}

	var reservation *DedupReservation
	if req.ClientTurnID != "" {
		if s.promptDedup == nil {
			s.promptDedup = newPromptDedup()
		}
		key := sess.ID + "\x00" + req.ClientTurnID
		res, dup, err := s.promptDedup.Reserve(r.Context(), key)
		if err != nil {
			http.Error(w, err.Error(), http.StatusRequestTimeout)
			return
		}
		if dup != nil {
			resp := map[string]interface{}{
				"status":       "running",
				"deduplicated": true,
			}
			if s.headless != nil {
				if q, _ := s.headless.GetPromptQueue(sess.ID); len(q) > 0 {
					resp["queue_depth"] = len(q)
				}
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(resp)
			return
		}
		reservation = res
		defer reservation.Abort()
	}

	promptText := req.Prompt
	var targetDeliverAt *time.Time
	if dur, remainingPrompt, ok := ParseSlashDelayCommand(promptText); ok {
		if remainingPrompt == "" {
			remainingPrompt = "Continue"
		}
		t := time.Now().Add(dur)
		targetDeliverAt = &t
		promptText = remainingPrompt
	} else if req.DelaySeconds > 0 {
		t := time.Now().Add(time.Duration(req.DelaySeconds) * time.Second)
		targetDeliverAt = &t
	} else if req.DeliverAt != "" {
		if t, err := time.Parse(time.RFC3339, req.DeliverAt); err == nil && t.After(time.Now()) {
			targetDeliverAt = &t
		}
	}

	if targetDeliverAt != nil {
		if s.headless != nil {
			item := s.headless.EnqueueDelayedPrompt(sess.ID, promptText, targetDeliverAt)
			if sess.State == StateBlocked && sess.Blocked != nil && sess.Blocked.Kind == BlockRateLimit {
				sess.Activity = fmt.Sprintf("Scheduled resume at %s", targetDeliverAt.Local().Format("15:04"))
				_ = s.db.SaveSession(sess)
				s.broadcast(sess)
			}
			s.headless.EmitQueueUpdate(sess.ID)
			if reservation != nil {
				reservation.Commit("scheduled")
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"status":     "scheduled",
				"id":         item.ID,
				"deliver_at": targetDeliverAt.Format(time.RFC3339),
			})
			return
		}
	}

	if sess.EngineType == EngineHeadless {
		if s.headless != nil && s.headless.IsRunning(sess.ID) {
			item := s.headless.EnqueuePrompt(sess.ID, promptText)
			s.headless.EmitQueueUpdate(sess.ID)
			if reservation != nil {
				reservation.Commit("queued")
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"status": "queued",
				"id":     item.ID,
			})
			return
		}
		if s.headless != nil {
			if sess.State == StateBlocked && sess.Blocked != nil && sess.Blocked.Kind == BlockRateLimit {
				sess.Blocked = nil
				sess.State = StateIdle
				s.headless.SetQueuePaused(sess.ID, false)
				_ = s.db.SaveSession(sess)
				s.broadcast(sess)
				s.headless.EmitQueueUpdate(sess.ID)
			}
			go s.dispatchHeadlessPrompt(sess, promptText)
		}
		if reservation != nil {
			reservation.Commit("running")
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{
			"status": "running",
		})
		return
	}

	// Tmux session prompt injection
	if sess.TmuxName == "" {
		http.Error(w, "Session has no active tmux process", http.StatusBadRequest)
		return
	}

	if err := tmux.SendInput(r.Context(), sess.TmuxName, promptText, true); err != nil {
		http.Error(w, fmt.Sprintf("Failed to send prompt to tmux: %v", err), http.StatusInternalServerError)
		return
	}

	if reservation != nil {
		reservation.Commit("sent")
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{
		"status": "sent",
	})
}

func (s *Server) handlePromptQueue(w http.ResponseWriter, r *http.Request) {
	sessionID := r.URL.Query().Get("session_id")
	if sessionID == "" {
		sessionID = r.URL.Query().Get("id")
	}

	var bodyBytes []byte
	if r.Body != nil {
		bodyBytes, _ = io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(bodyBytes))
	}

	if sessionID == "" && len(bodyBytes) > 0 {
		var postReq struct {
			SessionID string `json:"session_id"`
		}
		_ = json.Unmarshal(bodyBytes, &postReq)
		sessionID = postReq.SessionID
	}

	if sessionID == "" {
		http.Error(w, "Missing session_id parameter", http.StatusBadRequest)
		return
	}

	sess := s.resolveSession(sessionID)
	if sess == nil {
		parts := strings.Split(sessionID, ":")
		if len(parts) >= 2 {
			if hostRec := s.resolveHost(parts[1]); hostRec != nil && hostRec.URL != "" {
				targetURL := fmt.Sprintf("%s/v1/sessions/prompt/queue?%s", strings.TrimSuffix(hostRec.URL, "/"), r.URL.RawQuery)
				fwdReq, err := http.NewRequest(r.Method, targetURL, r.Body)
				if err == nil {
					fwdReq.Header.Set("Content-Type", r.Header.Get("Content-Type"))
					if resp, err := http.DefaultClient.Do(fwdReq); err == nil {
						defer resp.Body.Close()
						w.Header().Set("Content-Type", resp.Header.Get("Content-Type"))
						w.WriteHeader(resp.StatusCode)
						_, _ = io.Copy(w, resp.Body)
						return
					}
				}
			}
		}
		http.Error(w, "Session not found", http.StatusNotFound)
		return
	}

	if hostRec := s.resolveHost(sess.Host); hostRec != nil && hostRec.URL != "" {
		targetURL := fmt.Sprintf("%s/v1/sessions/prompt/queue?%s", strings.TrimSuffix(hostRec.URL, "/"), r.URL.RawQuery)
		fwdReq, err := http.NewRequest(r.Method, targetURL, r.Body)
		if err == nil {
			fwdReq.Header.Set("Content-Type", r.Header.Get("Content-Type"))
			if resp, err := http.DefaultClient.Do(fwdReq); err == nil {
				defer resp.Body.Close()
				w.Header().Set("Content-Type", resp.Header.Get("Content-Type"))
				w.WriteHeader(resp.StatusCode)
				_, _ = io.Copy(w, resp.Body)
				return
			}
		}
	}

	if s.headless == nil {
		http.Error(w, "Headless engine not available", http.StatusInternalServerError)
		return
	}

	switch r.Method {
	case http.MethodGet:
		items, paused := s.headless.GetPromptQueue(sess.ID)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"items":  items,
			"paused": paused,
		})

	case http.MethodDelete:
		itemID := r.URL.Query().Get("item_id")
		if itemID != "" {
			s.headless.DeletePromptQueueItem(sess.ID, itemID)
		} else {
			s.headless.ClearPromptQueue(sess.ID)
		}
		s.headless.EmitQueueUpdate(sess.ID)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok"})

	case http.MethodPost:
		var postReq struct {
			SessionID string `json:"session_id"`
			ItemID    string `json:"item_id"`
			Action    string `json:"action"`
		}
		if len(bodyBytes) > 0 {
			_ = json.Unmarshal(bodyBytes, &postReq)
		} else if r.Body != nil {
			_ = json.NewDecoder(r.Body).Decode(&postReq)
		}
		if postReq.ItemID == "" {
			postReq.ItemID = r.URL.Query().Get("item_id")
		}
		if postReq.Action == "" {
			postReq.Action = r.URL.Query().Get("action")
		}
		if postReq.Action == "send_now" && postReq.ItemID != "" {
			item := s.headless.TriggerPromptQueueItemNow(sess.ID, postReq.ItemID)
			if item != nil {
				if sess.State == StateBlocked && sess.Blocked != nil && sess.Blocked.Kind == BlockRateLimit {
					sess.Blocked = nil
					sess.State = StateIdle
					s.headless.SetQueuePaused(sess.ID, false)
					_ = s.db.SaveSession(sess)
					s.broadcast(sess)
				}
				sessID := sess.ID
				if sess.State == StateIdle {
					if sess.EngineType == EngineHeadless {
						if !s.headless.IsRunning(sessID) {
							if claimed := s.headless.ClaimPromptByID(sessID, item.ID); claimed != nil {
								go func(targetSess *Session, targetSessID string, qItem *PromptQueueItem) {
									if err := s.headless.RunTurn(context.Background(), targetSess, qItem.Text); err != nil {
										s.headless.AbortPromptDispatch(qItem.ID)
										return
									}
									s.headless.SetQueuePaused(targetSessID, false)
									s.headless.CommitPromptQueueItem(targetSessID, qItem.ID)
								}(sess, sessID, claimed)
							}
						}
					} else if sess.EngineType == EngineTmux || sess.TmuxName != "" {
						if sess.TmuxName != "" {
							if claimed := s.headless.ClaimPromptByID(sessID, item.ID); claimed != nil {
								if err := tmux.SendInput(r.Context(), sess.TmuxName, claimed.Text, true); err != nil {
									s.headless.AbortPromptDispatch(claimed.ID)
									http.Error(w, fmt.Sprintf("Failed to send prompt to tmux: %v", err), http.StatusInternalServerError)
									return
								}
								s.headless.CommitPromptQueueItem(sessID, claimed.ID)
								sess.State = StateWorking
								sess.Activity = "Processing prompt"
								sess.LastEventAt = time.Now()
								_ = s.db.SaveSession(sess)
								s.broadcast(sess)
							}
						}
					}
				}
				s.headless.EmitQueueUpdate(sessID)
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]interface{}{
					"status": "triggered",
					"id":     item.ID,
				})
				return
			}
			http.Error(w, "Queue item not found", http.StatusNotFound)
			return
		}
		http.Error(w, "Unsupported queue action", http.StatusBadRequest)

	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handlePromptQueueResume(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	sessionID := r.URL.Query().Get("session_id")
	if sessionID == "" {
		sessionID = r.URL.Query().Get("id")
	}
	if sessionID == "" {
		var req struct {
			SessionID string `json:"session_id"`
		}
		if bodyBytes, err := io.ReadAll(r.Body); err == nil && len(bodyBytes) > 0 {
			_ = json.Unmarshal(bodyBytes, &req)
			sessionID = req.SessionID
		}
	}
	if sessionID == "" {
		http.Error(w, "Missing session_id", http.StatusBadRequest)
		return
	}

	sess := s.resolveSession(sessionID)
	if sess == nil {
		parts := strings.Split(sessionID, ":")
		if len(parts) >= 2 {
			if hostRec := s.resolveHost(parts[1]); hostRec != nil && hostRec.URL != "" {
				targetURL := fmt.Sprintf("%s/v1/sessions/prompt/queue/resume?session_id=%s", strings.TrimSuffix(hostRec.URL, "/"), url.QueryEscape(sessionID))
				if s.proxyToRemoteHost(w, r.Method, targetURL, "", nil) {
					return
				}
			}
		}
		http.Error(w, "Session not found", http.StatusNotFound)
		return
	}

	if hostRec := s.resolveHost(sess.Host); hostRec != nil && hostRec.URL != "" {
		targetURL := fmt.Sprintf("%s/v1/sessions/prompt/queue/resume?session_id=%s", strings.TrimSuffix(hostRec.URL, "/"), url.QueryEscape(sess.ID))
		if s.proxyToRemoteHost(w, r.Method, targetURL, "", nil) {
			return
		}
	}

	if s.headless == nil {
		http.Error(w, "Headless engine not available", http.StatusInternalServerError)
		return
	}

	s.headless.SetQueuePaused(sess.ID, false)
	s.headless.EmitQueueUpdate(sess.ID)

	// If runner is not currently running, trigger next queued prompt
	sessID := sess.ID
	if !s.headless.IsRunning(sessID) {
		if claimed := s.headless.ClaimReadyPrompt(sessID); claimed != nil {
			go func(targetSess *Session, targetSessID string, qItem *PromptQueueItem) {
				if err := s.headless.RunTurn(context.Background(), targetSess, qItem.Text); err != nil {
					s.headless.AbortPromptDispatch(qItem.ID)
					return
				}
				s.headless.CommitPromptQueueItem(targetSessID, qItem.ID)
			}(sess, sessID, claimed)
		}
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"status": "resumed"})
}

func (s *Server) handleChatStream(w http.ResponseWriter, r *http.Request) {
	sessionID := r.URL.Query().Get("session_id")
	if sessionID == "" {
		sessionID = r.URL.Query().Get("id")
	}
	if sessionID == "" {
		http.Error(w, "Missing session_id query parameter", http.StatusBadRequest)
		return
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "Streaming unsupported", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	flusher.Flush()

	if s.headless == nil {
		return
	}

	targetID := sessionID
	streamAgent := "claude-code"
	if sess := s.resolveSession(sessionID); sess != nil {
		targetID = sess.ID
		if sess.Agent != "" {
			streamAgent = sess.Agent
		}
	} else if parts := strings.Split(sessionID, ":"); len(parts) >= 1 && parts[0] != "" {
		streamAgent = parts[0]
	}

	reqTurnID, afterSeq := parseChatStreamReplayCursor(r)
	ch, cleanup := s.headless.SubscribeWithReplay(targetID, reqTurnID, afterSeq, streamAgent)
	defer cleanup()

	initEvt, _ := json.Marshal(ChatStreamEvent{
		SessionID: targetID,
		Type:      "status",
		Text:      "connected",
		Timestamp: time.Now(),
	})
	_, _ = fmt.Fprintf(w, "data: %s\n\n", initEvt)
	flusher.Flush()

	items, paused := s.headless.GetPromptQueue(targetID)
	if len(items) > 0 || paused {
		qEvt, _ := json.Marshal(ChatStreamEvent{
			SessionID:   targetID,
			Type:        "queue_update",
			QueueItems:  items,
			QueuePaused: paused,
			Timestamp:   time.Now(),
		})
		_, _ = fmt.Fprintf(w, "data: %s\n\n", qEvt)
		flusher.Flush()
	}

	notify := r.Context().Done()
	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()

	for {
		select {
		case <-notify:
			return
		case <-heartbeat.C:
			_, _ = fmt.Fprintf(w, ": keepalive\n\n")
			flusher.Flush()
		case evt, ok := <-ch:
			if !ok {
				return
			}
			data, err := json.Marshal(evt)
			if err != nil {
				continue
			}
			if evt.Seq > 0 && evt.TurnID != "" {
				_, _ = fmt.Fprintf(w, "id: %s:%d\ndata: %s\n\n", evt.TurnID, evt.Seq, data)
			} else if evt.Seq > 0 {
				_, _ = fmt.Fprintf(w, "id: %d\ndata: %s\n\n", evt.Seq, data)
			} else {
				_, _ = fmt.Fprintf(w, "data: %s\n\n", data)
			}
			flusher.Flush()
		}
	}
}

func (s *Server) handleCancelTurn(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		SessionID string `json:"session_id"`
	}
	bodyBytes, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "Failed to read request body", http.StatusBadRequest)
		return
	}
	if err := json.Unmarshal(bodyBytes, &req); err != nil {
		req.SessionID = r.URL.Query().Get("session_id")
		if req.SessionID == "" {
			req.SessionID = r.URL.Query().Get("id")
		}
	}
	if req.SessionID == "" {
		http.Error(w, "Missing session_id", http.StatusBadRequest)
		return
	}

	sess, handled := s.resolveSessionOrProxy(w, r.Method, req.SessionID, "application/json", bytes.NewReader(bodyBytes), func(_ *Session) string {
		return "/v1/sessions/cancel"
	})
	if handled {
		return
	}

	if sess.EngineType == EngineHeadless {
		if s.headless != nil {
			_ = s.headless.CancelTurn(sess.ID)
		}
		sess.State = StateIdle
		sess.Activity = "Turn cancelled"
		_ = s.db.SaveSession(sess)
		s.broadcast(sess)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "cancelled"})
		return
	}

	if sess.TmuxName != "" {
		_ = tmux.SendKeys(r.Context(), sess.TmuxName, "C-c")
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"status": "cancelled"})
}

func (s *Server) handleSessionHandover(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		ID                string `json:"id"`
		SessionID         string `json:"session_id"`
		Strategy          string `json:"strategy"` // "in_place" (default) or "new_session"
		CustomInstruction string `json:"custom_instruction"`
		Instructions      string `json:"instructions"`
		Sync              bool   `json:"sync"`
	}

	bodyBytes, err := io.ReadAll(r.Body)
	if err == nil && len(bodyBytes) > 0 {
		_ = json.Unmarshal(bodyBytes, &req)
	}

	if req.CustomInstruction == "" && req.Instructions != "" {
		req.CustomInstruction = req.Instructions
	}

	if req.ID == "" {
		req.ID = req.SessionID
	}
	if req.ID == "" {
		req.ID = r.URL.Query().Get("id")
		if req.ID == "" {
			req.ID = r.URL.Query().Get("session_id")
		}
	}
	if req.ID == "" {
		parts := strings.Split(r.URL.Path, "/")
		if len(parts) >= 5 && strings.EqualFold(parts[4], "handover") {
			req.ID = parts[3]
		}
	}
	if req.Strategy == "" {
		req.Strategy = r.URL.Query().Get("strategy")
	}
	if req.Strategy == "" {
		req.Strategy = "in_place"
	}
	if req.CustomInstruction == "" {
		req.CustomInstruction = r.URL.Query().Get("custom_instruction")
	}
	if !req.Sync && r.URL.Query().Get("sync") == "true" {
		req.Sync = true
	}

	if req.ID == "" {
		http.Error(w, "Missing session ID", http.StatusBadRequest)
		return
	}

	payload, _ := json.Marshal(req)
	sess, handled := s.resolveSessionOrProxy(w, r.Method, req.ID, "application/json", bytes.NewReader(payload), func(_ *Session) string {
		return "/v1/sessions/handover"
	})
	if handled {
		return
	}

	if sess.EngineType == EngineHeadless {
		s.executeHeadlessHandover(w, r, sess, req.Strategy, req.CustomInstruction)
		return
	}

	// Validation constraints
	if !sess.Managed && sess.TmuxName == "" && sess.EngineType != EngineHeadless {
		http.Error(w, "Cannot perform handover on unmanaged session without process supervisor", http.StatusBadRequest)
		return
	}

	if sess.State == StateWorking {
		http.Error(w, "Cannot perform handover while session is actively working. Wait for turn to complete or cancel it first.", http.StatusConflict)
		return
	}

	if sess.State == StateEnded || sess.Deleted {
		http.Error(w, "Cannot perform handover on ended or deleted session", http.StatusBadRequest)
		return
	}

	briefingPrompt := "Please generate a concise, structured handover briefing for a fresh session continuing this work:\n" +
		"1. **Core Objective:** What is the primary task?\n" +
		"2. **Completed Milestones:** What has been implemented, verified, or tested?\n" +
		"3. **Current State:** Active git branch, modified files, uncommitted changes.\n" +
		"4. **Immediate Next Steps:** Exact next steps for the incoming turn to pick up.\n" +
		"Format your response clearly so it can be ingested by the next agent turn."

	if req.CustomInstruction != "" {
		briefingPrompt += "\n\nAdditional instructions for the next session:\n" + req.CustomInstruction
	}

	if req.Sync {
		if err := s.executeSessionHandover(r.Context(), sess, req.Strategy, req.CustomInstruction, briefingPrompt); err != nil {
			http.Error(w, fmt.Sprintf("Handover execution failed: %v", err), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"status":   "completed",
			"id":       sess.ID,
			"strategy": req.Strategy,
			"message":  "Handover executed successfully",
		})
		return
	}

	// Asynchronous background execution
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		_ = s.executeSessionHandover(ctx, sess, req.Strategy, req.CustomInstruction, briefingPrompt)
	}()

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"status":   "handover_initiated",
		"id":       sess.ID,
		"strategy": req.Strategy,
		"message":  "Generating handover briefing and rotating context...",
	})
}

func (s *Server) executeSessionHandover(ctx context.Context, sess *Session, strategy, customInstruction, prompt string) error {
	// 1. Mark session as generating briefing
	sess.Activity = "Handover: Generating briefing..."
	sess.State = StateWorking
	sess.LastEventAt = time.Now()
	_ = s.db.SaveSession(sess)
	s.broadcast(sess)

	// 2. Dispatch briefing generation prompt
	if sess.EngineType == EngineHeadless && s.headless != nil {
		go func() {
			_ = s.headless.RunTurn(ctx, sess, prompt)
		}()
	} else if sess.TmuxName != "" {
		if err := tmux.SendInput(ctx, sess.TmuxName, prompt, true); err != nil {
			sess.Activity = fmt.Sprintf("Handover failed: %v", err)
			sess.State = StateIdle
			_ = s.db.SaveSession(sess)
			s.broadcast(sess)
			return err
		}
	}

	// 3. Wait for briefing turn completion (up to 90s)
	pollTicker := time.NewTicker(500 * time.Millisecond)
	defer pollTicker.Stop()

	briefingDone := false
	startTime := time.Now()
	for !briefingDone {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-pollTicker.C:
			current := s.resolveSession(sess.ID)
			if current == nil {
				return fmt.Errorf("session disappeared during handover")
			}
			if (current.State == StateIdle || current.State == StateBlocked) && current.Activity != "Handover: Generating briefing..." {
				briefingDone = true
				sess = current
				break
			}
			if time.Since(startTime) > 90*time.Second {
				briefingDone = true
				sess = current
				break
			}
		}
	}

	// 4. Extract generated briefing from transcript
	var briefingContent string
	if transcript, err := s.ExtractTranscript(sess.Agent, sess.NativeID, sess.Cwd); err == nil && transcript != nil && len(transcript.Messages) > 0 {
		for i := len(transcript.Messages) - 1; i >= 0; i-- {
			if transcript.Messages[i].Role == "assistant" && strings.TrimSpace(transcript.Messages[i].Content) != "" {
				briefingContent = strings.TrimSpace(transcript.Messages[i].Content)
				break
			}
		}
	}

	if briefingContent == "" {
		briefingContent = fmt.Sprintf("Handover briefing for %s in %s (branch: %s).\nPlease inspect latest changes and continue with pending tasks.",
			sess.Name, sess.Cwd, sess.GitBranch)
	}

	// 5. Build continuation / reseeding prompt
	var reseedingPrompt strings.Builder
	reseedingPrompt.WriteString("Continuing work from previous session handover:\n\n")
	reseedingPrompt.WriteString(briefingContent)
	if customInstruction != "" {
		reseedingPrompt.WriteString("\n\n**Additional instructions for this turn:**\n")
		reseedingPrompt.WriteString(customInstruction)
	}
	reseedingPrompt.WriteString("\n\nPlease review the briefing above and continue with the immediate next steps.")

	// 6. Context Rotation based on strategy
	resetCmd := s.agentAdapter(sess.Agent).GetResetCommand()
	if resetCmd == "" {
		resetCmd = "/clear"
	}

	if strategy == "new_session" {
		if s.headless != nil {
			s.headless.ShutdownSessionWorker(sess.ID, sess.NativeID, 3*time.Second)
		}
		sess.Managed = false
		sess.State = StateEnded
		sess.Activity = "Handover complete (rotated to new session)"
		_ = s.db.SaveSession(sess)
		s.broadcast(sess)

		newUUID := generateUUID()
		newTmuxName := fmt.Sprintf("ackbar-%s-%s", sess.Agent, newUUID)
		now := time.Now()
		newSess := &Session{
			ID:             fmt.Sprintf("%s:%s:%s", sess.Agent, sess.Host, newUUID),
			Agent:          sess.Agent,
			Host:           sess.Host,
			NativeID:       newUUID,
			Cwd:            sess.Cwd,
			NodePath:       sess.NodePath,
			ProjectKey:     sess.ProjectKey,
			Name:           fmt.Sprintf("%s (Handover)", sess.Name),
			IsSupervisor:   sess.IsSupervisor,
			CurrentTaskID:  sess.CurrentTaskID,
			Managed:        true,
			TmuxName:       newTmuxName,
			State:          StateWorking,
			Activity:       "Seeding fresh handover turn...",
			StartedAt:      now,
			LastEventAt:    now,
			AccountID:      sess.AccountID,
			Model:          sess.Model,
			Effort:         sess.Effort,
			PermissionMode: sess.PermissionMode,
			ExtraDirs:      sess.ExtraDirs,
		}
		launchCmd, envVars := s.buildHandoverSpawnSpec(sess, newSess, newUUID)
		if err := tmux.SpawnWithEnv(ctx, newTmuxName, sess.Cwd, launchCmd, envVars); err != nil {
			return fmt.Errorf("failed to spawn new handover session: %w", err)
		}
		_ = s.db.SaveSession(newSess)
		s.broadcast(newSess)

		time.Sleep(1500 * time.Millisecond)
		_ = tmux.SendInput(ctx, newTmuxName, reseedingPrompt.String(), true)
		newSess.Activity = "Handover briefing reseeded"
		_ = s.db.SaveSession(newSess)
		s.broadcast(newSess)
		return nil
	}

	// In-place turn rotation (/clear or /reset)
	if sess.TmuxName != "" {
		sess.Activity = "Handover: Resetting context window..."
		_ = s.db.SaveSession(sess)
		s.broadcast(sess)

		_ = tmux.SendInput(ctx, sess.TmuxName, resetCmd, true)

		time.Sleep(1500 * time.Millisecond)

		_ = tmux.SendInput(ctx, sess.TmuxName, reseedingPrompt.String(), true)

		sess.Activity = "Handover: Briefing reseeded into fresh turn"
		_ = s.db.SaveSession(sess)
		s.broadcast(sess)
	}

	return nil
}

func (s *Server) buildHandoverSpawnSpec(sess, newSess *Session, newUUID string) (string, map[string]string) {
	home := s.effectiveHomeDir()
	envVars := s.buildTmuxSessionEnv(newSess, home)
	launchCmd := ""
	if td, ok := s.PluginRegistry().AsTMuxDriver(sess.Agent); ok {
		if spec, err := td.BuildLaunchSpec(agent.LaunchInput{
			SessionID:      newSess.ID,
			NativeID:       newUUID,
			TempUUID:       newUUID,
			Resume:         false,
			Cwd:            sess.Cwd,
			Model:          sess.Model,
			Effort:         sess.Effort,
			PermissionMode: sess.PermissionMode,
			ExtraDirs:      sess.ExtraDirs,
			Env:            envVars,
		}); err == nil && spec.CommandLine != "" {
			launchCmd = spec.CommandLine
			if len(spec.Env) > 0 {
				envVars = spec.Env
			}
		}
	}
	if launchCmd == "" {
		launchCmd = s.getSpawnCmd(sess.Agent, newUUID)
	}
	return launchCmd, envVars
}

func proxyGETWithAuth(w http.ResponseWriter, r *http.Request, targetURL string) bool {
	fwdReq, err := http.NewRequestWithContext(r.Context(), http.MethodGet, targetURL, nil)
	if err != nil {
		return false
	}
	if auth := r.Header.Get("Authorization"); auth != "" {
		fwdReq.Header.Set("Authorization", auth)
	}
	if tok := r.Header.Get("X-Ackbar-Token"); tok != "" {
		fwdReq.Header.Set("X-Ackbar-Token", tok)
	}
	resp, err := peerProxyHTTPClient.Do(fwdReq)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	w.Header().Set("Content-Type", resp.Header.Get("Content-Type"))
	w.WriteHeader(resp.StatusCode)

	flusher, canFlush := w.(http.Flusher)
	buf := make([]byte, 4096)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			_, _ = w.Write(buf[:n])
			if canFlush {
				flusher.Flush()
			}
		}
		if rerr != nil {
			break
		}
	}
	return true
}

func CoalesceTranscriptMessagesForWire(msgs []TranscriptMessage) []TranscriptMessage {
	if len(msgs) == 0 {
		return nil
	}
	normComp := func(s string) string {
		return strings.TrimSpace(strings.Join(strings.Fields(s), " "))
	}
	coalesced := make([]TranscriptMessage, 0, len(msgs))
	for _, msg := range msgs {
		if len(coalesced) > 0 {
			last := &coalesced[len(coalesced)-1]
			if last.Role == "assistant" && msg.Role == "assistant" {
				if msg.Content != "" {
					if last.Content != "" {
						lastComp := normComp(last.Content)
						msgComp := normComp(msg.Content)
						if msgComp != "" && !strings.Contains(lastComp, msgComp) {
							if strings.Contains(msgComp, lastComp) {
								last.Content = msg.Content
							} else {
								last.Content += "\n\n" + msg.Content
							}
						}
					} else {
						last.Content = msg.Content
					}
				}
				if msg.Thinking != "" && last.Thinking == "" {
					last.Thinking = msg.Thinking
				}
				if len(msg.ToolCalls) > 0 {
					last.ToolCalls = append(last.ToolCalls, msg.ToolCalls...)
				}
				if msg.ChecklistCleared {
					last.Checklist = nil
					last.ChecklistCleared = true
				} else if len(msg.Checklist) > 0 {
					last.Checklist = agent.CloneChecklist(msg.Checklist)
					last.ChecklistCleared = false
				}
				if msg.ChecklistHighWater > last.ChecklistHighWater {
					last.ChecklistHighWater = msg.ChecklistHighWater
				}
				if !msg.Timestamp.IsZero() {
					last.Timestamp = msg.Timestamp
				}
				if msg.TurnID != "" && last.TurnID == "" {
					last.TurnID = msg.TurnID
				}
				if msg.InFlight {
					last.InFlight = true
				}
				continue
			} else if last.Role == "user" && msg.Role == "user" {
				sameTurn := last.TurnID != "" && msg.TurnID != "" && last.TurnID == msg.TurnID
				lastText := normComp(last.Content)
				currText := normComp(msg.Content)
				if sameTurn || (lastText != "" && currText != "" && lastText == currText) {
					if msg.TurnID != "" && last.TurnID == "" {
						last.TurnID = msg.TurnID
					}
					if msg.InFlight {
						last.InFlight = true
					}
					continue
				}
			}
		}
		var tcCopy []string
		if len(msg.ToolCalls) > 0 {
			tcCopy = make([]string, len(msg.ToolCalls))
			copy(tcCopy, msg.ToolCalls)
		}
		coalesced = append(coalesced, TranscriptMessage{
			Role:               msg.Role,
			Content:            msg.Content,
			Thinking:           msg.Thinking,
			ToolCalls:          tcCopy,
			Checklist:          agent.CloneChecklist(msg.Checklist),
			ChecklistCleared:   msg.ChecklistCleared,
			ChecklistHighWater: msg.ChecklistHighWater,
			TurnID:             msg.TurnID,
			InFlight:           msg.InFlight,
			Timestamp:          msg.Timestamp,
		})
	}
	return coalesced
}

func (s *Server) handleSessionTranscript(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	sessionID := r.URL.Query().Get("id")
	if sessionID == "" {
		sessionID = r.URL.Query().Get("session_id")
	}
	if sessionID == "" {
		http.Error(w, "Missing id parameter", http.StatusBadRequest)
		return
	}

	format := strings.ToLower(r.URL.Query().Get("format")) // "json", "ndjson", "ansi", "markdown"
	if format == "" {
		format = "json"
	}

	if hostRec := s.remoteHostForSession(sessionID, nil); hostRec != nil && hostRec.URL != "" {
		targetURL := fmt.Sprintf("%s/v1/sessions/transcript?%s", strings.TrimSuffix(hostRec.URL, "/"), r.URL.RawQuery)
		if proxyGETWithAuth(w, r, targetURL) {
			return
		}
	}

	sess := s.resolveSession(sessionID)
	if sess == nil {
		parts := strings.Split(sessionID, ":")
		if len(parts) >= 2 {
			if hostRec := s.resolveHost(parts[1]); hostRec != nil && hostRec.URL != "" {
				targetURL := fmt.Sprintf("%s/v1/sessions/transcript?%s", strings.TrimSuffix(hostRec.URL, "/"), r.URL.RawQuery)
				if proxyGETWithAuth(w, r, targetURL) {
					return
				}
			}
		}
	} else if hostRec := s.resolveHost(sess.Host); hostRec != nil && hostRec.URL != "" {
		targetURL := fmt.Sprintf("%s/v1/sessions/transcript?%s", strings.TrimSuffix(hostRec.URL, "/"), r.URL.RawQuery)
		if proxyGETWithAuth(w, r, targetURL) {
			return
		}
	}

	agent := "claude-code"
	nativeID := sessionID
	cwd := ""
	title := ""
	effectiveSessionID := sessionID
	if sess != nil {
		effectiveSessionID = sess.ID
		agent = sess.Agent
		nativeID = sess.NativeID
		cwd = sess.Cwd
		title = sess.Name
	} else {
		parts := strings.Split(sessionID, ":")
		if len(parts) >= 3 {
			agent = parts[0]
			nativeID = parts[2]
		}
	}

	var inFlightPayload map[string]interface{}
	transcript, err := s.ExtractTranscript(agent, nativeID, cwd)
	if err != nil {
		transcript, inFlightPayload = s.mergeInFlightSpoolIntoTranscript(nil, sess, effectiveSessionID, nativeID, agent, cwd)
	} else {
		transcript, inFlightPayload = s.mergeInFlightSpoolIntoTranscript(transcript, sess, effectiveSessionID, nativeID, agent, cwd)
	}

	transcriptSource := ""
	if transcript == nil || len(transcript.Messages) == 0 {
		if sess != nil && sess.TmuxName != "" && sess.TmuxName != "(deleted)" && s.isLocalHost(sess.Host) {
			if captured, err := tmux.CapturePane(r.Context(), sess.TmuxName, 500); err == nil {
				if trimmed := strings.TrimSpace(captured); trimmed != "" {
					if transcript == nil {
						transcript = &Transcript{
							NativeID: nativeID,
							Agent:    agent,
							Cwd:      cwd,
						}
					}
					transcript.Messages = []TranscriptMessage{
						{
							Role:      "assistant",
							Content:   trimmed,
							Timestamp: sess.LastEventAt,
						},
					}
					transcriptSource = "tmux_capture"
				}
			}
		}
	}

	if transcript == nil {
		http.Error(w, fmt.Sprintf("Failed to extract transcript: %v", err), http.StatusNotFound)
		return
	}

	if title != "" {
		transcript.Title = title
	} else if sess != nil {
		transcript.Title = sess.Name
	}

	query := r.URL.Query()
	includeSubagents := strings.ToLower(strings.TrimSpace(query.Get("include_subagents"))) != "false"
	isNDJSONFormat := format == "ndjson" || format == "x-ndjson"

	tailVal, hasTail := 0, false
	if tailStr := strings.TrimSpace(query.Get("tail")); tailStr != "" {
		if v, err := strconv.Atoi(tailStr); err == nil && v > 0 {
			tailVal = v
			hasTail = true
		}
	}
	beforeVal, hasBefore := 0, false
	if beforeStr := strings.TrimSpace(query.Get("before")); beforeStr != "" {
		if v, err := strconv.Atoi(beforeStr); err == nil && v >= 0 {
			beforeVal = v
			hasBefore = true
		}
	}
	ndjsonLimit := 0
	if limitStr := strings.TrimSpace(query.Get("limit")); limitStr != "" {
		if v, err := strconv.Atoi(limitStr); err == nil && v > 0 {
			ndjsonLimit = v
		}
	}
	hasLegacyPaginationParams := strings.TrimSpace(query.Get("max_chars")) != "" ||
		strings.TrimSpace(query.Get("char_offset")) != "" ||
		strings.TrimSpace(query.Get("role")) != ""
	useNDJSONWindow := isNDJSONFormat && (hasTail || hasBefore) && !hasLegacyPaginationParams

	opts := ParseTranscriptPaginationOptions(query)
	var pagination *TranscriptPagination
	if opts.HasPagination && !useNDJSONWindow {
		transcript.Messages, pagination = PaginateTranscriptMessages(transcript.Messages, opts)
	}

	switch format {
	case "ndjson", "x-ndjson":
		w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("X-Content-Type-Options", "nosniff")

		flusher, canFlush := w.(http.Flusher)

		msgs := CoalesceTranscriptMessagesForWire(transcript.Messages)
		totalMsgs := len(msgs)

		windowStart := 0
		windowEnd := totalMsgs
		if useNDJSONWindow && hasBefore {
			windowEnd = beforeVal
			if windowEnd > totalMsgs {
				windowEnd = totalMsgs
			}
			limit := ndjsonLimit
			if limit <= 0 {
				limit = 25
			}
			windowStart = windowEnd - limit
			if windowStart < 0 {
				windowStart = 0
			}
		} else if useNDJSONWindow && hasTail {
			windowEnd = totalMsgs
			windowStart = totalMsgs - tailVal
			if windowStart < 0 {
				windowStart = 0
			}
		}

		meta := map[string]interface{}{
			"type":         "meta",
			"session_id":   effectiveSessionID,
			"native_id":    nativeID,
			"agent":        agent,
			"title":        transcript.Title,
			"cwd":          transcript.Cwd,
			"total":        totalMsgs,
			"window_start": windowStart,
			"window_end":   windowEnd,
			"has_more":     windowStart > 0,
		}
		if includeSubagents {
			runningSubs := s.getRunningSubagents(effectiveSessionID, nativeID, agent, cwd)
			meta["running_subagents"] = runningSubs
			meta["subagents"] = runningSubs
		}
		if sess != nil && sess.OldID != "" {
			meta["old_id"] = sess.OldID
		}
		if transcriptSource != "" {
			meta["source"] = transcriptSource
		}
		if inFlightPayload != nil {
			meta["in_flight_turn"] = inFlightPayload
			if active, _ := inFlightPayload["active"].(bool); active {
				if promptText, _ := inFlightPayload["prompt"].(string); strings.TrimSpace(promptText) != "" {
					meta["active_prompt"] = map[string]interface{}{
						"text":      promptText,
						"timestamp": inFlightPayload["timestamp"],
						"turn_id":   inFlightPayload["turn_id"],
					}
				}
			}
		}
		metaBytes, _ := json.Marshal(meta)
		_, _ = w.Write(append(metaBytes, '\n'))
		if canFlush {
			flusher.Flush()
		}

		for sentIdx, msgIdx := 0, windowEnd-1; msgIdx >= windowStart; sentIdx, msgIdx = sentIdx+1, msgIdx-1 {
			item := map[string]interface{}{
				"type":    "msg",
				"index":   msgIdx,
				"message": msgs[msgIdx],
			}
			itemBytes, _ := json.Marshal(item)
			_, _ = w.Write(append(itemBytes, '\n'))

			if canFlush && (sentIdx == 0 || sentIdx == 5 || sentIdx == 24 || msgIdx == windowStart) {
				flusher.Flush()
			}
		}

	case "ansi":
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte(FormatTranscriptANSI(transcript)))
	case "markdown", "md":
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		_, _ = w.Write([]byte(FormatTranscriptMarkdown(transcript)))
	default:
		includeFormats := strings.ToLower(query.Get("include_formats")) != "false"
		var ansiStr, mdStr string
		if includeFormats {
			ansiStr = FormatTranscriptANSI(transcript)
			mdStr = FormatTranscriptMarkdown(transcript)
		}
		payload := map[string]interface{}{
			"session_id": effectiveSessionID,
			"native_id":  nativeID,
			"agent":      agent,
			"title":      transcript.Title,
			"cwd":        transcript.Cwd,
			"messages":   transcript.Messages,
			"ansi":       ansiStr,
			"markdown":   mdStr,
		}
		if includeSubagents {
			runningSubs := s.getRunningSubagents(effectiveSessionID, nativeID, agent, cwd)
			payload["running_subagents"] = runningSubs
			payload["subagents"] = runningSubs
		}
		if sess != nil && sess.OldID != "" {
			payload["old_id"] = sess.OldID
		}
		if transcriptSource != "" {
			payload["source"] = transcriptSource
		}
		if opts.HasPagination && pagination != nil {
			payload["truncated"] = pagination.Truncated
			payload["pagination"] = pagination
		}
		if inFlightPayload != nil {
			payload["in_flight_turn"] = inFlightPayload
			if active, _ := inFlightPayload["active"].(bool); active {
				if promptText, _ := inFlightPayload["prompt"].(string); strings.TrimSpace(promptText) != "" {
					payload["active_prompt"] = map[string]interface{}{
						"text":      promptText,
						"timestamp": inFlightPayload["timestamp"],
						"turn_id":   inFlightPayload["turn_id"],
					}
				}
			}
		}
		w.Header().Set("Content-Type", "application/json")
		payloadBytes, _ := json.Marshal(payload)
		if len(payloadBytes) > 2048 && strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			w.Header().Set("Content-Encoding", "gzip")
			gz := gzip.NewWriter(w)
			_, _ = gz.Write(payloadBytes)
			_ = gz.Close()
		} else {
			_, _ = w.Write(payloadBytes)
		}
	}
}

func (s *Server) ExtractTranscript(agent, nativeID, cwd string) (*Transcript, error) {
	if s != nil {
		if cachedMsgs, ok := s.getCachedTranscript(agent, nativeID, cwd); ok {
			return &Transcript{
				NativeID: nativeID,
				Agent:    agent,
				Cwd:      cwd,
				Messages: cachedMsgs,
			}, nil
		}
	}

	home := s.effectiveHomeDir()
	if home == "" {
		return nil, fmt.Errorf("failed to get home dir")
	}

	t := &Transcript{
		NativeID: nativeID,
		Agent:    agent,
		Cwd:      cwd,
		Messages: make([]TranscriptMessage, 0),
	}

	cacheIfStable := func(cacheAgent string, msgs []TranscriptMessage, prePath string, preSize, preModTime int64, preErr error) {
		if s == nil || preErr != nil {
			return
		}
		postPath, postSize, postModTime, postErr := s.resolveTranscriptStat(home, cacheAgent, nativeID, cwd)
		if postErr == nil && postPath == prePath && postSize == preSize && postModTime == preModTime {
			s.setCachedTranscript(cacheAgent, nativeID, cwd, postPath, postSize, postModTime, msgs)
		}
	}

	if s != nil {
		prePath, preSize, preModTime, preErr := s.resolveTranscriptStat(home, agent, nativeID, cwd)
		if p, ok := s.resolveProvider(agent); ok {
			msgs, perr := p.ExtractTranscript(home, cwd, nativeID)
			if perr == nil && len(msgs) > 0 {
				t.Messages = msgs
				cacheIfStable(agent, msgs, prePath, preSize, preModTime, preErr)
				return t, nil
			}
		} else if tr, ok := s.PluginRegistry().AsTranscript(agent); ok {
			if pt, perr := tr.ExtractTranscript(home, cwd, nativeID); perr == nil && pt != nil && len(pt.Messages) > 0 {
				t.Messages = pt.Messages
				if pt.Title != "" {
					t.Title = pt.Title
				}
				cacheIfStable(agent, pt.Messages, prePath, preSize, preModTime, preErr)
				return t, nil
			}
		}

		for _, p := range s.snapshotProviders() {
			pAgent := p.Agent()
			pPrePath, pPreSize, pPreMod, pPreErr := s.resolveTranscriptStat(home, pAgent, nativeID, cwd)
			msgs, perr := p.ExtractTranscript(home, cwd, nativeID)
			if perr == nil && len(msgs) > 0 {
				t.Messages = msgs
				t.Agent = pAgent
				cacheIfStable(t.Agent, msgs, pPrePath, pPreSize, pPreMod, pPreErr)
				return t, nil
			}
		}
	}

	var legacyPrePath string
	var legacyPreSize, legacyPreMod int64
	var legacyPreErr error
	if s != nil {
		legacyPrePath, legacyPreSize, legacyPreMod, legacyPreErr = s.resolveTranscriptStat(home, agent, nativeID, cwd)
	}
	legacyT, lerr := extractTranscriptWithHome(home, agent, nativeID, cwd)
	if lerr == nil && legacyT != nil && len(legacyT.Messages) > 0 && s != nil {
		cacheIfStable(agent, legacyT.Messages, legacyPrePath, legacyPreSize, legacyPreMod, legacyPreErr)
	}
	return legacyT, lerr
}
