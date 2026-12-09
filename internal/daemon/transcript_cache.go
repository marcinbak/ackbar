package daemon

import (
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"ackbar/internal/agent"
	"ackbar/internal/agents/claude"
)

const maxTranscriptCacheEntries = 128

type transcriptCacheEntry struct {
	agent              string
	nativeID           string
	cwd                string
	filePath           string
	fileSize           int64
	modTimeUnixNano    int64
	header128          [128]byte
	hasHeader          bool
	messages           []TranscriptMessage
	toolNames          map[string]string
	checklistItems     []agent.ChecklistItem
	checklistCleared   bool
	checklistHighWater int
	cachedAt           time.Time
}

type subagentDiskCacheEntry struct {
	subagents []SubagentInfo
	cachedAt  time.Time
}

// ParseClaudeCodeJSONL parses lines from an io.Reader into TranscriptMessages, coalescing onto base.
func ParseClaudeCodeJSONL(r io.Reader, filterUser func(raw map[string]interface{}, text string) (string, bool), base []TranscriptMessage) ([]TranscriptMessage, error) {
	return claude.ParseJSONL(r, filterUser, base)
}

func resolveTranscriptFileStat(home, agent, nativeID, cwd string) (string, int64, int64, error) {
	if nativeID == "" {
		return "", 0, 0, fmt.Errorf("nativeID cannot be empty")
	}

	var filePath string
	switch {
	case agent == "claude-code" || strings.HasPrefix(agent, "claude"):
		filePath = findClaudeTranscriptPath(home, nativeID, cwd)
	}

	if filePath == "" {
		return "", 0, 0, os.ErrNotExist
	}

	size, modTimeNano, err := statTranscriptFile(agent, filePath)
	if err != nil {
		return "", 0, 0, err
	}
	return filePath, size, modTimeNano, nil
}

func statTranscriptFile(agent, filePath string) (int64, int64, error) {
	_ = agent
	st, err := os.Stat(filePath)
	if err != nil {
		return 0, 0, err
	}
	return st.Size(), st.ModTime().UnixNano(), nil
}

func (s *Server) resolveTranscriptStat(home, agent, nativeID, cwd string) (string, int64, int64, error) {
	if s != nil && s.PluginRegistry() != nil {
		if st, ok := s.PluginRegistry().AsTranscriptStatter(agent); ok {
			return st.StatTranscript(home, cwd, nativeID)
		}
	}
	return resolveTranscriptFileStat(home, agent, nativeID, cwd)
}

func cloneTranscriptMessages(src []TranscriptMessage) []TranscriptMessage {
	if src == nil {
		return nil
	}
	dst := make([]TranscriptMessage, len(src))
	for i, m := range src {
		dst[i] = m
		if len(m.ToolCalls) > 0 {
			tc := make([]string, len(m.ToolCalls))
			copy(tc, m.ToolCalls)
			dst[i].ToolCalls = tc
		}
		dst[i].Checklist = agent.CloneChecklist(m.Checklist)
	}
	return dst
}

func extractChecklistSeedFromMessages(msgs []TranscriptMessage) ([]agent.ChecklistItem, bool, int) {
	if len(msgs) == 0 {
		return nil, false, 0
	}
	var items []agent.ChecklistItem
	cleared := false
	highWater := 0
	for _, m := range msgs {
		if m.ChecklistHighWater > highWater {
			highWater = m.ChecklistHighWater
		}
		if m.ChecklistCleared {
			items = nil
			cleared = true
		} else if len(m.Checklist) > 0 {
			items = agent.CloneChecklist(m.Checklist)
			cleared = false
		}
	}
	return items, cleared, highWater
}

func (s *Server) deleteTranscriptCacheEntryIfSame(key string, entry *transcriptCacheEntry) {
	if s == nil {
		return
	}
	s.transcriptCacheMu.Lock()
	if cur, ok := s.transcriptCache[key]; ok && cur == entry {
		delete(s.transcriptCache, key)
	}
	s.transcriptCacheMu.Unlock()
}

func (s *Server) getCachedTranscriptEntry(agentName, nativeID, cwd string) (*transcriptCacheEntry, bool) {
	if s == nil {
		return nil, false
	}

	key := agentName + ":" + nativeID + ":" + cwd
	s.transcriptCacheMu.RLock()
	if s.transcriptCache == nil {
		s.transcriptCacheMu.RUnlock()
		return nil, false
	}
	entry, exists := s.transcriptCache[key]
	if !exists || entry == nil || entry.filePath == "" {
		s.transcriptCacheMu.RUnlock()
		return nil, false
	}
	filePath := entry.filePath
	entrySize := entry.fileSize
	entryModTime := entry.modTimeUnixNano
	entryHead := entry.header128
	entryHasHead := entry.hasHeader
	cachedMsgs := entry.messages
	entryToolNames := entry.toolNames
	s.transcriptCacheMu.RUnlock()

	var curPath string
	var curSize, curModTime int64
	var err error
	if st, ok := s.PluginRegistry().AsTranscriptStatter(agentName); ok {
		curPath, curSize, curModTime, err = st.StatTranscript(s.effectiveHomeDir(), cwd, nativeID)
	} else {
		curPath = filePath
		curSize, curModTime, err = statTranscriptFile(agentName, filePath)
	}
	if err != nil {
		s.deleteTranscriptCacheEntryIfSame(key, entry)
		return nil, false
	}

	if curPath == filePath && curSize == entrySize && curModTime == entryModTime {
		return entry, true
	}

	if curPath != filePath || curSize < entrySize || (curSize == entrySize && curModTime != entryModTime) {
		s.deleteTranscriptCacheEntryIfSame(key, entry)
		return nil, false
	}

	isClaude := agentName == "claude-code" || strings.HasPrefix(agentName, "claude")
	var updatedToolNames map[string]string
	var appendFn func(r io.Reader, existing []TranscriptMessage) ([]TranscriptMessage, error)
	if isClaude {
		filterFn := (ClaudeAgentAdapter{}).FilterUserEntry
		if tr, ok := s.PluginRegistry().AsTranscript(agentName); ok {
			filterFn = tr.FilterUserEntry
		}
		appendFn = func(r io.Reader, existing []TranscriptMessage) ([]TranscriptMessage, error) {
			msgs, nextNames, err := claude.ParseJSONLWithToolNames(r, filterFn, existing, entryToolNames)
			updatedToolNames = nextNames
			return msgs, err
		}
	} else if inc, ok := s.PluginRegistry().AsIncrementalTranscript(agentName); ok {
		appendFn = inc.AppendTranscript
	}

	if appendFn != nil && curPath == filePath && curSize > entrySize && entrySize > 0 {
		f, ferr := openRegularFile(filePath)
		if ferr == nil {
			defer f.Close()
			if fStat, stErr := f.Stat(); stErr == nil && fStat.Size() >= curSize {
				var head [128]byte
				n, rerr := io.ReadFull(f, head[:])
				var prevByte, endByte [1]byte
				_, prevErr := f.ReadAt(prevByte[:], entrySize-1)
				_, endErr := f.ReadAt(endByte[:], curSize-1)
				if rerr == nil && n == 128 && entryHasHead && head == entryHead && prevErr == nil && prevByte[0] == '\n' && endErr == nil && endByte[0] == '\n' {
					if _, serr := f.Seek(entrySize, io.SeekStart); serr == nil {
						deltaReader := io.LimitReader(f, curSize-entrySize)
						updatedMsgs, perr := appendFn(deltaReader, cloneTranscriptMessages(cachedMsgs))
						if perr == nil && len(updatedMsgs) >= len(cachedMsgs) {
							storedMsgs := cloneTranscriptMessages(updatedMsgs)
							checkItems, checkCleared, checkHigh := extractChecklistSeedFromMessages(storedMsgs)
							newEntry := &transcriptCacheEntry{
								agent:              agentName,
								nativeID:           nativeID,
								cwd:                cwd,
								filePath:           filePath,
								fileSize:           curSize,
								modTimeUnixNano:    curModTime,
								header128:          entryHead,
								hasHeader:          entryHasHead,
								messages:           storedMsgs,
								toolNames:          updatedToolNames,
								checklistItems:     checkItems,
								checklistCleared:   checkCleared,
								checklistHighWater: checkHigh,
								cachedAt:           time.Now(),
							}
							s.transcriptCacheMu.Lock()
							s.transcriptCache[key] = newEntry
							s.transcriptCacheMu.Unlock()

							return newEntry, true
						}
					}
				} else if rerr == nil && n == 128 && entryHasHead && head != entryHead {
					s.deleteTranscriptCacheEntryIfSame(key, entry)
				}
			}
		}
	}

	return nil, false
}

func (s *Server) getCachedTranscript(agentName, nativeID, cwd string) ([]TranscriptMessage, bool) {
	entry, ok := s.getCachedTranscriptEntry(agentName, nativeID, cwd)
	if !ok {
		return nil, false
	}
	return cloneTranscriptMessages(entry.messages), true
}

func (s *Server) getCachedTranscriptChecklist(agentName, nativeID, cwd string) ([]agent.ChecklistItem, bool, int, bool) {
	entry, ok := s.getCachedTranscriptEntry(agentName, nativeID, cwd)
	if !ok {
		return nil, false, 0, false
	}
	return agent.CloneChecklist(entry.checklistItems), entry.checklistCleared, entry.checklistHighWater, true
}

func (s *Server) setCachedTranscript(agentName, nativeID, cwd, filePath string, fileSize, modTimeNano int64, msgs []TranscriptMessage) {
	if s == nil || filePath == "" {
		return
	}

	var head [128]byte
	hasHeader := false
	var toolNames map[string]string
	if f, err := openRegularFile(filePath); err == nil {
		n, _ := io.ReadFull(f, head[:])
		if n == 128 {
			hasHeader = true
		}
		if (agentName == "claude-code" || strings.HasPrefix(agentName, "claude")) && fileSize > 0 {
			if _, serr := f.Seek(0, io.SeekStart); serr == nil {
				toolNames = claude.ExtractToolNames(io.LimitReader(f, fileSize))
			}
		}
		f.Close()
	}

	key := agentName + ":" + nativeID + ":" + cwd
	s.transcriptCacheMu.Lock()
	defer s.transcriptCacheMu.Unlock()

	if s.transcriptCache == nil {
		s.transcriptCache = make(map[string]*transcriptCacheEntry)
	}

	if len(s.transcriptCache) >= maxTranscriptCacheEntries {
		var oldestKey string
		var oldestTime time.Time
		for k, v := range s.transcriptCache {
			if oldestTime.IsZero() || v.cachedAt.Before(oldestTime) {
				oldestTime = v.cachedAt
				oldestKey = k
			}
		}
		if oldestKey != "" {
			delete(s.transcriptCache, oldestKey)
		}
	}

	storedMsgs := cloneTranscriptMessages(msgs)
	checkItems, checkCleared, checkHigh := extractChecklistSeedFromMessages(storedMsgs)

	s.transcriptCache[key] = &transcriptCacheEntry{
		agent:              agentName,
		nativeID:           nativeID,
		cwd:                cwd,
		filePath:           filePath,
		fileSize:           fileSize,
		modTimeUnixNano:    modTimeNano,
		header128:          head,
		hasHeader:          hasHeader,
		messages:           storedMsgs,
		toolNames:          toolNames,
		checklistItems:     checkItems,
		checklistCleared:   checkCleared,
		checklistHighWater: checkHigh,
		cachedAt:           time.Now(),
	}
}

func (s *Server) seedChecklistFromCache(sess *Session) ([]agent.ChecklistItem, bool, int, bool) {
	if s == nil || sess == nil || sess.NativeID == "" {
		return nil, false, 0, false
	}
	home := s.effectiveHomeDir()
	if resolveSessionAccountConfigDir(sess, home, s.db) != "" {
		return nil, false, 0, false
	}
	reg := s.PluginRegistry()
	if reg == nil {
		return nil, false, 0, false
	}
	tr, ok := reg.AsTranscript(sess.Agent)
	if !ok {
		return nil, false, 0, false
	}
	if items, cleared, highWater, hit := s.getCachedTranscriptChecklist(sess.Agent, sess.NativeID, sess.Cwd); hit {
		return items, cleared, highWater, true
	}

	prePath, preSize, preModTime, preErr := s.resolveTranscriptStat(home, sess.Agent, sess.NativeID, sess.Cwd)
	_, hasStatter := reg.AsTranscriptStatter(sess.Agent)
	isClaude := sess.Agent == "claude-code" || strings.HasPrefix(sess.Agent, "claude")
	if preErr != nil && (hasStatter || isClaude) {
		return nil, false, 0, true
	}

	t, err := tr.ExtractTranscript(home, sess.Cwd, sess.NativeID)
	if err != nil || t == nil {
		return nil, false, 0, true
	}
	if preErr == nil && len(t.Messages) > 0 {
		postPath, postSize, postModTime, postErr := s.resolveTranscriptStat(home, sess.Agent, sess.NativeID, sess.Cwd)
		if postErr == nil && postPath == prePath && postSize == preSize && postModTime == preModTime {
			s.setCachedTranscript(sess.Agent, sess.NativeID, sess.Cwd, postPath, postSize, postModTime, t.Messages)
		}
	}
	if len(t.Messages) == 0 {
		return nil, false, 0, true
	}
	items, cleared, highWater := extractChecklistSeedFromMessages(t.Messages)
	return items, cleared, highWater, true
}
