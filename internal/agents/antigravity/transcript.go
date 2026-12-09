package antigravity

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"ackbar/internal/agent"
	"ackbar/internal/agentutil"
)

type transcriptEntry struct {
	StepIndex       int      `json:"step_index"`
	Source          string   `json:"source"`
	Type            string   `json:"type"`
	Status          string   `json:"status"`
	CreatedAt       string   `json:"created_at"`
	Content         string   `json:"content"`
	Thinking        string   `json:"thinking"`
	TruncatedFields []string `json:"truncated_fields"`
	Media           []struct {
		MimeType string `json:"mime_type"`
		URI      string `json:"uri"`
	} `json:"media"`
	ToolCalls []struct {
		Name string                 `json:"name"`
		Args map[string]interface{} `json:"args"`
	} `json:"tool_calls"`
}

func (p *Plugin) ExtractTranscript(homeDir, _, nativeID string) (*agent.Transcript, error) {
	if !agentutil.IsSafeSessionID(nativeID) {
		return nil, fmt.Errorf("invalid conversation ID %q", nativeID)
	}
	home := effectiveHome(homeDir)
	var file *os.File
	var openedDir string
	var openedFullFile bool
	var openErr error
	for _, dir := range transcriptCandidateDirs(home, nativeID) {
		for _, name := range []string{"transcript.jsonl", "transcript_full.jsonl"} {
			file, openErr = os.Open(filepath.Join(dir, name))
			if openErr == nil {
				openedDir = dir
				openedFullFile = name == "transcript_full.jsonl"
				break
			}
		}
		if file != nil {
			break
		}
	}
	if file == nil {
		return nil, fmt.Errorf("antigravity log not found for conversation %s: %w", nativeID, openErr)
	}
	defer file.Close()

	var entries []transcriptEntry
	var neededSteps map[int]struct{}
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 1024*1024), 10*1024*1024)

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		isGenericMedia := strings.Contains(line, `"GENERIC"`) && strings.Contains(line, `"media"`)
		if !strings.Contains(line, `"USER_INPUT"`) && !strings.Contains(line, `"PLANNER_RESPONSE"`) && !strings.Contains(line, `"CHECKPOINT"`) && !isGenericMedia {
			continue
		}
		var entry transcriptEntry
		if json.Unmarshal([]byte(line), &entry) != nil {
			continue
		}
		if !openedFullFile && hasRelevantTruncatedField(entry.TruncatedFields) {
			if neededSteps == nil {
				neededSteps = make(map[int]struct{})
			}
			neededSteps[entry.StepIndex] = struct{}{}
		}
		entries = append(entries, entry)
	}

	var fullSteps map[int]string
	if len(neededSteps) > 0 {
		fullSteps = loadFullSteps(openedDir, neededSteps)
	}

	messages := make([]agent.TranscriptMessage, 0, len(entries))
	lastPlannerHadImageGenTool := false
	for _, entry := range entries {
		if !openedFullFile && hasRelevantTruncatedField(entry.TruncatedFields) {
			if fullLine, ok := fullSteps[entry.StepIndex]; ok {
				var fullEntry transcriptEntry
				if json.Unmarshal([]byte(fullLine), &fullEntry) == nil {
					entry = fullEntry
				}
			}
		}
		ts := parseStepTimestamp(entry.CreatedAt)
		if ts.IsZero() {
			ts = time.Now()
		}

		switch entry.Type {
		case "USER_INPUT":
			lastPlannerHadImageGenTool = false
			if entry.Source != "" && !strings.EqualFold(entry.Source, "USER_EXPLICIT") && !strings.EqualFold(entry.Source, "USER") {
				continue
			}
			cleanContent, _ := p.FilterUserEntry(nil, entry.Content)
			for _, m := range entry.Media {
				if m.URI != "" {
					cleanURI := strings.TrimPrefix(m.URI, "file://")
					att := fmt.Sprintf("[Attached file: %q]", cleanURI)
					if cleanContent != "" {
						cleanContent += "\n\n" + att
					} else {
						cleanContent = att
					}
				}
			}
			if cleanContent != "" {
				messages = append(messages, agent.TranscriptMessage{Role: "user", Content: cleanContent, Timestamp: ts})
			}

		case "PLANNER_RESPONSE":
			lastPlannerHadImageGenTool = hasImageGenTool(&entry)
			appendPlannerResponse(&messages, &entry, ts)

		case "CHECKPOINT":
			if strings.Contains(entry.Content, "CHECKPOINT") {
				messages = append(messages, agent.TranscriptMessage{Role: "system", Content: strings.TrimSpace(entry.Content), Timestamp: ts})
			}

		case "GENERIC":
			if !lastPlannerHadImageGenTool || len(messages) == 0 || messages[len(messages)-1].Role != "assistant" {
				continue
			}
			if strings.Contains(entry.Content, "Showing binary file of type ") || strings.Contains(entry.Content, "The following is the entire, complete content of the requested file.") {
				continue
			}
			appendGenericMedia(&messages[len(messages)-1], &entry)
		}
	}
	return &agent.Transcript{SessionID: nativeID, Messages: messages}, nil
}

func findJSONStringEnd(b []byte, start int) int {
	i := start + 1
	for i < len(b) {
		rel := bytes.IndexByte(b[i:], '"')
		if rel < 0 {
			return -1
		}
		pos := i + rel
		bs := 0
		for j := pos - 1; j > start && b[j] == '\\'; j-- {
			bs++
		}
		if bs%2 == 0 {
			return pos
		}
		i = pos + 1
	}
	return -1
}

func skipJSONWhitespace(b []byte, i int) int {
	for i < len(b) {
		switch b[i] {
		case ' ', '\t', '\r', '\n':
			i++
		default:
			return i
		}
	}
	return i
}

func extractStepIndexFallback(line []byte) (int, bool) {
	var idxOnly struct {
		StepIndex *int `json:"step_index"`
	}
	if json.Unmarshal(line, &idxOnly) == nil && idxOnly.StepIndex != nil {
		return *idxOnly.StepIndex, true
	}
	return 0, false
}

func extractStepIndex(line []byte) (int, bool) {
	b := bytes.TrimSpace(line)
	if len(b) < 2 || b[0] != '{' {
		return 0, false
	}
	depth := 1
	i := 1
	for i < len(b) {
		switch b[i] {
		case '"':
			end := findJSONStringEnd(b, i)
			if end < 0 {
				return extractStepIndexFallback(b)
			}
			if depth == 1 {
				key := b[i+1 : end]
				next := skipJSONWhitespace(b, end+1)
				if next < len(b) && b[next] == ':' {
					if bytes.IndexByte(key, '\\') >= 0 {
						return extractStepIndexFallback(b)
					}
					if string(key) == "step_index" {
						valStart := skipJSONWhitespace(b, next+1)
						valEnd := valStart
						if valEnd < len(b) && b[valEnd] == '-' {
							valEnd++
						}
						digitsStart := valEnd
						for valEnd < len(b) && b[valEnd] >= '0' && b[valEnd] <= '9' {
							valEnd++
						}
						if valEnd > digitsStart && (valEnd == len(b) || b[valEnd] == ',' || b[valEnd] == '}' || b[valEnd] == ' ' || b[valEnd] == '\t' || b[valEnd] == '\r' || b[valEnd] == '\n') {
							if idx, err := strconv.Atoi(string(b[valStart:valEnd])); err == nil {
								return idx, true
							}
						}
						return extractStepIndexFallback(b)
					}
				}
			}
			i = end + 1
		case '{', '[':
			depth++
			i++
		case '}', ']':
			depth--
			i++
			if depth <= 0 {
				return 0, false
			}
		default:
			i++
		}
	}
	return 0, false
}

func loadFullSteps(openedDir string, needed map[int]struct{}) map[int]string {
	if len(needed) == 0 || openedDir == "" {
		return nil
	}
	fullFile, err := os.Open(filepath.Join(openedDir, "transcript_full.jsonl"))
	if err != nil {
		return nil
	}
	defer fullFile.Close()

	fullSteps := make(map[int]string, len(needed))
	scanner := bufio.NewScanner(fullFile)
	scanner.Buffer(make([]byte, 1024*1024), 20*1024*1024)
	for scanner.Scan() {
		raw := bytes.TrimSpace(scanner.Bytes())
		if len(raw) == 0 || !bytes.Contains(raw, []byte(`"step_index"`)) {
			continue
		}
		stepIdx, ok := extractStepIndex(raw)
		if !ok {
			continue
		}
		if _, want := needed[stepIdx]; want {
			fullSteps[stepIdx] = string(raw)
		}
	}
	return fullSteps
}
