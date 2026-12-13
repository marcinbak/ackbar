package antigravity

import (
	"bufio"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"ackbar/internal/agent"
	"ackbar/internal/agentutil"
)

const maxSafeTokenInt = math.MaxInt / 4

func isRegularNonSymlink(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode().IsRegular()
}

func safeTokenInt(v float64) int {
	if v <= 0 || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	if v >= float64(maxSafeTokenInt) {
		return maxSafeTokenInt
	}
	return int(v)
}

func addClampedTokens(sum, delta int) int {
	if delta <= 0 {
		return sum
	}
	if sum >= math.MaxInt-delta {
		return math.MaxInt
	}
	return sum + delta
}

var metaCacheMu sync.Mutex

func (*Plugin) StatTranscript(homeDir, _, nativeID string) (string, int64, int64, error) {
	if !agentutil.IsSafeSessionID(nativeID) {
		return "", 0, 0, os.ErrNotExist
	}
	home := effectiveHome(homeDir)
	for _, dir := range transcriptCandidateDirs(home, nativeID) {
		for _, name := range []string{"transcript.jsonl", "transcript_full.jsonl"} {
			cand := filepath.Join(dir, name)
			st, err := os.Stat(cand)
			if err != nil || st.IsDir() {
				continue
			}
			size, modNano := st.Size(), st.ModTime().UnixNano()
			if name == "transcript.jsonl" {
				if fst, ferr := os.Stat(filepath.Join(dir, "transcript_full.jsonl")); ferr == nil && !fst.IsDir() {
					size += fst.Size()
					if fm := fst.ModTime().UnixNano(); fm > modNano {
						modNano = fm
					}
				}
			}
			return cand, size, modNano, nil
		}
	}
	return "", 0, 0, os.ErrNotExist
}

func (*Plugin) ComputeTranscriptUsage(homeDir, _, nativeID string, defaultLimit int) (agent.TranscriptUsage, bool) {
	limitTokens := defaultLimit
	if limitTokens < 1000000 {
		limitTokens = 1000000
	}
	if !agentutil.IsSafeSessionID(nativeID) {
		if nativeID == "" {
			return agent.TranscriptUsage{ContextLimitTokens: limitTokens}, true
		}
		return agent.TranscriptUsage{}, false
	}
	var logFile string
	if home := effectiveHome(homeDir); home != "" {
		for _, dir := range transcriptCandidateDirs(home, nativeID) {
			c := filepath.Join(dir, "transcript.jsonl")
			if isRegularNonSymlink(c) {
				logFile = c
				break
			}
		}
	}
	if logFile == "" {
		return agent.TranscriptUsage{ContextLimitTokens: limitTokens}, true
	}

	f, err := os.Open(logFile)
	if err != nil {
		return agent.TranscriptUsage{ContextLimitTokens: limitTokens}, true
	}
	defer f.Close()
	if info, statErr := f.Stat(); statErr != nil || !info.Mode().IsRegular() {
		return agent.TranscriptUsage{ContextLimitTokens: limitTokens}, true
	}
	var sumInput, output, cacheRead, cacheWrite, turnCount, lastTurnContext int
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1024*1024), 10*1024*1024)
	for sc.Scan() {
		var raw map[string]interface{}
		if json.Unmarshal([]byte(sc.Text()), &raw) != nil {
			continue
		}
		msgType, _ := raw["type"].(string)
		// Antigravity emits input_tokens as uncached input separate from cache_read_tokens and cache_creation_input_tokens.
		var inTokens, crTokens, cInTokens int
		if inT, ok := raw["input_tokens"].(float64); ok {
			inTokens = safeTokenInt(inT)
			sumInput = addClampedTokens(sumInput, inTokens)
		}
		if crT, ok := raw["cache_read_tokens"].(float64); ok {
			crTokens = safeTokenInt(crT)
			cacheRead = addClampedTokens(cacheRead, crTokens)
		}
		if cIn, ok := raw["cache_creation_input_tokens"].(float64); ok {
			cInTokens = safeTokenInt(cIn)
			cacheWrite = addClampedTokens(cacheWrite, cInTokens)
		}
		if msgType == "PLANNER_RESPONSE" && inTokens+crTokens+cInTokens > 0 {
			lastTurnContext = inTokens + crTokens + cInTokens
		}
		if outT, ok := raw["output_tokens"].(float64); ok {
			output = addClampedTokens(output, safeTokenInt(outT))
		}
		if raw["source"] == "USER" || raw["type"] == "USER_INPUT" {
			turnCount++
		}
	}

	costUSD := (float64(sumInput)*3.0 + float64(output)*15.0 + float64(cacheRead)*0.30 + float64(cacheWrite)*3.75) / 1000000.0
	return agent.TranscriptUsage{
		InputTokens:           sumInput,
		OutputTokens:          output,
		CacheReadTokens:       cacheRead,
		CacheWriteTokens:      cacheWrite,
		LastTurnContextTokens: lastTurnContext,
		ContextLimitTokens:    limitTokens,
		TurnCount:             turnCount,
		CostUSD:               costUSD,
	}, true
}

func parseContextPctFromTranscriptLines(lines []string, limitTokens int) int {
	if limitTokens < 1000000 {
		limitTokens = 1000000
	}
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if line == "" {
			continue
		}
		var entry struct {
			Type                     string  `json:"type"`
			InputTokens              float64 `json:"input_tokens"`
			CacheReadTokens          float64 `json:"cache_read_tokens"`
			CacheCreationInputTokens float64 `json:"cache_creation_input_tokens"`
		}
		if json.Unmarshal([]byte(line), &entry) != nil || entry.Type != "PLANNER_RESPONSE" {
			continue
		}
		total := safeTokenInt(entry.InputTokens) + safeTokenInt(entry.CacheReadTokens) + safeTokenInt(entry.CacheCreationInputTokens)
		if total <= 0 {
			continue
		}
		if total >= limitTokens {
			return 100
		}
		if total > math.MaxInt/100 {
			pct := int((float64(total) * 100.0) / float64(limitTokens))
			if pct > 100 {
				return 100
			}
			return pct
		}
		return (total * 100) / limitTokens
	}
	return 0
}

func readTranscriptContextPct(homeDir, nativeID string, defaultLimit int) int {
	if !agentutil.IsSafeSessionID(nativeID) {
		return 0
	}
	home := effectiveHome(homeDir)
	for _, dir := range transcriptCandidateDirs(home, nativeID) {
		logPath := filepath.Join(dir, "transcript.jsonl")
		if !isRegularNonSymlink(logPath) {
			continue
		}
		data, err := agentutil.ReadTail(logPath, 256*1024)
		if err != nil || len(data) == 0 {
			continue
		}
		return parseContextPctFromTranscriptLines(strings.Split(string(data), "\n"), defaultLimit)
	}
	return 0
}

func (p *Plugin) ListRewindTurns(homeDir, cwd, nativeID string) ([]agent.RewindTurn, error) {
	t, err := p.ExtractTranscript(homeDir, cwd, nativeID)
	if err != nil || t == nil || len(t.Messages) == 0 {
		return nil, nil
	}
	var turns []agent.RewindTurn
	for _, m := range t.Messages {
		if m.Role == "user" && strings.TrimSpace(m.Content) != "" {
			preview := strings.TrimSpace(m.Content)
			if len(preview) > 120 {
				preview = preview[:120] + "..."
			}
			turns = append(turns, agent.RewindTurn{
				Turn: len(turns) + 1, Timestamp: m.Timestamp, Preview: preview, RawPrompt: m.Content,
			})
		}
	}
	return turns, nil
}

func (*Plugin) CloneTranscriptBeforeTurn(_, _, _ string, _ int, _ string) (bool, error) {
	return false, nil
}

func (*Plugin) CleanSessionFiles(homeDir, _, nativeID string) error {
	home := effectiveHome(homeDir)
	if home == "" || !agentutil.IsSafeSessionID(nativeID) {
		return nil
	}
	seen := make(map[string]bool)
	for _, baseDir := range baseDirs(home) {
		if seen[baseDir] {
			continue
		}
		seen[baseDir] = true
		_ = os.RemoveAll(filepath.Join(baseDir, "brain", nativeID))
		for _, sub := range []string{"conversations", "annotations", "presence"} {
			if matches, err := filepath.Glob(filepath.Join(baseDir, sub, nativeID+".*")); err == nil {
				for _, match := range matches {
					_ = os.Remove(match)
				}
			}
			_ = os.Remove(filepath.Join(baseDir, sub, nativeID))
		}
		pruneMetadataCacheEntry(filepath.Join(baseDir, "cache", "conversation_metadata.json"), nativeID)
	}
	return nil
}

func pruneMetadataCacheEntry(metaPath, nativeID string) {
	metaCacheMu.Lock()
	defer metaCacheMu.Unlock()
	data, err := os.ReadFile(metaPath)
	if err != nil {
		return
	}
	var root map[string]interface{}
	if json.Unmarshal(data, &root) != nil || root == nil {
		return
	}
	convs, ok := root["conversations"].(map[string]interface{})
	if !ok || convs == nil {
		return
	}
	if _, exists := convs[nativeID]; !exists {
		return
	}
	delete(convs, nativeID)
	out, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return
	}
	_ = agentutil.WriteFileAtomic(metaPath, out, 0o644)
}

func (*Plugin) ListWorkspaceDocuments(homeDir, _, nativeID string) []agent.WorkspaceDoc {
	if !agentutil.IsSafeSessionID(nativeID) {
		return nil
	}
	home := effectiveHome(homeDir)
	if home == "" {
		return nil
	}
	var docs []agent.WorkspaceDoc
	for _, bDir := range []string{
		filepath.Join(home, ".gemini", "antigravity", "brain", nativeID),
		filepath.Join(home, ".gemini", "antigravity-cli", "brain", nativeID),
		filepath.Join(home, ".antigravity", "brain", nativeID),
	} {
		files, err := os.ReadDir(bDir)
		if err != nil {
			continue
		}
		for _, f := range files {
			if !f.IsDir() && strings.HasSuffix(f.Name(), ".md") {
				cat, label, prio := classifyDoc(f.Name())
				if cat == "other" {
					cat, label = "plan", "Antigravity Plan"
				}
				docs = append(docs, agent.WorkspaceDoc{
					FullPath:      filepath.Join(bDir, f.Name()),
					Title:         fmt.Sprintf("⚡ %s", f.Name()),
					RelPath:       f.Name(),
					Category:      cat,
					CategoryLabel: label,
					Priority:      prio + 5,
				})
			}
		}
	}
	return docs
}

func classifyDoc(name string) (category, label string, priority int) {
	nl := strings.ToLower(name)
	switch {
	case nl == "task.md" || nl == "implementation_plan.md" || nl == "walkthrough.md":
		return "plan", "Active Plan", 10
	case strings.Contains(nl, "plan") || strings.Contains(nl, "todo") || strings.Contains(nl, "backlog"):
		return "plan", "Plan / Task", 8
	case nl == "agents.md" || nl == "claude.md" || nl == "architecture.md":
		return "guidelines", "Guidelines", 7
	case nl == "readme.md" || strings.HasPrefix(nl, "readme"):
		return "project", "Readme", 5
	case strings.Contains(nl, "prd") || strings.Contains(nl, "rfc") || strings.Contains(nl, "spec"):
		return "project", "Specification", 6
	case strings.Contains(nl, "guide") || strings.Contains(nl, "handover"):
		return "guidelines", "Guide", 6
	default:
		return "other", "Document", 2
	}
}
