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
	agent           string
	nativeID        string
	cwd             string
	filePath        string
	fileSize        int64
	modTimeUnixNano int64
	header128       [128]byte
	hasHeader       bool
	messages        []TranscriptMessage
	toolNames       map[string]string
	cachedAt        time.Time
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

func (s *Server) getCachedTranscript(agent, nativeID, cwd string) ([]TranscriptMessage, bool) {
	if s == nil {
		return nil, false
	}

	key := agent + ":" + nativeID + ":" + cwd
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
	if st, ok := s.PluginRegistry().AsTranscriptStatter(agent); ok {
		curPath, curSize, curModTime, err = st.StatTranscript(s.effectiveHomeDir(), cwd, nativeID)
	} else {
		curPath = filePath
		curSize, curModTime, err = statTranscriptFile(agent, filePath)
	}
	if err != nil {
		s.transcriptCacheMu.Lock()
		delete(s.transcriptCache, key)
		s.transcriptCacheMu.Unlock()
		return nil, false
	}

	if curPath == filePath && curSize == entrySize && curModTime == entryModTime {
		return cloneTranscriptMessages(cachedMsgs), true
	}

	isClaude := agent == "claude-code" || strings.HasPrefix(agent, "claude")
	var updatedToolNames map[string]string
	var appendFn func(r io.Reader, existing []TranscriptMessage) ([]TranscriptMessage, error)
	if isClaude {
		filterFn := (ClaudeAgentAdapter{}).FilterUserEntry
		if tr, ok := s.PluginRegistry().AsTranscript(agent); ok {
			filterFn = tr.FilterUserEntry
		}
		appendFn = func(r io.Reader, existing []TranscriptMessage) ([]TranscriptMessage, error) {
			msgs, nextNames, err := claude.ParseJSONLWithToolNames(r, filterFn, existing, entryToolNames)
			updatedToolNames = nextNames
			return msgs, err
		}
	} else if inc, ok := s.PluginRegistry().AsIncrementalTranscript(agent); ok {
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
							newEntry := &transcriptCacheEntry{
								agent:           agent,
								nativeID:        nativeID,
								cwd:             cwd,
								filePath:        filePath,
								fileSize:        curSize,
								modTimeUnixNano: curModTime,
								header128:       entryHead,
								hasHeader:       entryHasHead,
								messages:        storedMsgs,
								toolNames:       updatedToolNames,
								cachedAt:        time.Now(),
							}
							s.transcriptCacheMu.Lock()
							s.transcriptCache[key] = newEntry
							s.transcriptCacheMu.Unlock()

							return cloneTranscriptMessages(storedMsgs), true
						}
					}
				}
			}
		}
	}

	return nil, false
}

func (s *Server) setCachedTranscript(agent, nativeID, cwd, filePath string, fileSize, modTimeNano int64, msgs []TranscriptMessage) {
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
		if (agent == "claude-code" || strings.HasPrefix(agent, "claude")) && fileSize > 0 {
			if _, serr := f.Seek(0, io.SeekStart); serr == nil {
				toolNames = claude.ExtractToolNames(io.LimitReader(f, fileSize))
			}
		}
		f.Close()
	}

	key := agent + ":" + nativeID + ":" + cwd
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

	s.transcriptCache[key] = &transcriptCacheEntry{
		agent:           agent,
		nativeID:        nativeID,
		cwd:             cwd,
		filePath:        filePath,
		fileSize:        fileSize,
		modTimeUnixNano: modTimeNano,
		header128:       head,
		hasHeader:       hasHeader,
		messages:        storedMsgs,
		toolNames:       toolNames,
		cachedAt:        time.Now(),
	}
}
