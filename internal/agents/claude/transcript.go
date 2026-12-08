package claude

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"ackbar/internal/agent"
	"ackbar/internal/agentutil"
)

func (p *Plugin) ExtractTranscript(homeDir, cwd, nativeID string) (*agent.Transcript, error) {
	targetFile := FindTranscriptPath(homeDir, cwd, nativeID)
	if targetFile == "" {
		return nil, fmt.Errorf("claude log not found for session %s", nativeID)
	}
	file, err := openRegularFileNonBlocking(targetFile)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	msgs, err := ParseJSONL(file, p.FilterUserEntry, nil)
	if err != nil {
		return nil, err
	}
	return &agent.Transcript{
		NativeID: nativeID,
		Agent:    "claude-code",
		Cwd:      cwd,
		Messages: msgs,
	}, nil
}

func (p *Plugin) AppendTranscript(r io.Reader, existing []agent.TranscriptMessage) ([]agent.TranscriptMessage, error) {
	return ParseJSONL(r, p.FilterUserEntry, existing)
}

func ParseJSONL(r io.Reader, filterUser func(raw map[string]interface{}, text string) (string, bool), base []agent.TranscriptMessage) ([]agent.TranscriptMessage, error) {
	msgs, _, err := ParseJSONLWithToolNames(r, filterUser, base, nil)
	return msgs, err
}

func isSidechainTranscriptEntry(raw map[string]interface{}) bool {
	if raw == nil {
		return false
	}
	if sc, ok := raw["isSidechain"].(bool); ok && sc {
		return true
	}
	if pid, _ := raw["parent_tool_use_id"].(string); strings.TrimSpace(pid) != "" {
		return true
	}
	if aid, _ := raw["agentId"].(string); strings.TrimSpace(aid) != "" {
		return true
	}
	return false
}

// ExtractToolNames scans a Claude JSONL transcript and returns tool_use id -> tool name mappings
// for main-chain assistant entries so incremental parses can resolve tool_result feedback.
func ExtractToolNames(r io.Reader) map[string]string {
	toolNames := make(map[string]string)
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 1024*1024), 10*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || !strings.Contains(line, `"tool_use"`) {
			continue
		}
		var raw map[string]interface{}
		if json.Unmarshal([]byte(line), &raw) != nil {
			continue
		}
		if isSidechainTranscriptEntry(raw) {
			continue
		}
		if msgType, _ := raw["type"].(string); msgType != "assistant" {
			continue
		}
		if msgObj, ok := raw["message"].(map[string]interface{}); ok {
			recordAssistantToolNames(msgObj["content"], toolNames)
		}
	}
	return toolNames
}

func ParseJSONLWithToolNames(r io.Reader, filterUser func(raw map[string]interface{}, text string) (string, bool), base []agent.TranscriptMessage, initialToolNames map[string]string) ([]agent.TranscriptMessage, map[string]string, error) {
	messages := make([]agent.TranscriptMessage, len(base))
	for i, m := range base {
		messages[i] = m
		if len(m.ToolCalls) > 0 {
			tc := make([]string, len(m.ToolCalls))
			copy(tc, m.ToolCalls)
			messages[i].ToolCalls = tc
		}
		messages[i].Checklist = agent.CloneChecklist(m.Checklist)
	}
	var reducer checklistReducer
	reducer.seedFromBase(messages)
	toolNames := make(map[string]string, len(initialToolNames))
	for k, v := range initialToolNames {
		toolNames[k] = v
	}

	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 1024*1024), 10*1024*1024)

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || (!strings.Contains(line, `"user"`) && !strings.Contains(line, `"assistant"`)) {
			continue
		}
		var raw map[string]interface{}
		if json.Unmarshal([]byte(line), &raw) != nil {
			continue
		}
		if isSidechainTranscriptEntry(raw) {
			continue
		}
		msgType, _ := raw["type"].(string)
		ts := parseTimestampOrNow(raw["timestamp"])

		switch msgType {
		case "user":
			fullText := extractUserMessageText(raw)
			keptUserText := false
			if strings.TrimSpace(fullText) != "" {
				if filterUser != nil {
					if clean, keep := filterUser(raw, fullText); keep {
						messages = append(messages, agent.TranscriptMessage{Role: "user", Content: clean, Timestamp: ts})
						keptUserText = true
					}
				} else {
					messages = append(messages, agent.TranscriptMessage{Role: "user", Content: fullText, Timestamp: ts})
					keptUserText = true
				}
			}
			if !keptUserText {
				if feedback := extractToolResultUserFeedback(raw, toolNames); feedback != "" {
					if clean := CleanPrompt(feedback); clean != "" {
						messages = append(messages, agent.TranscriptMessage{Role: "user", Content: clean, Timestamp: ts})
					}
					continue
				}
				if imgPaths := extractToolResultImagePaths(raw); len(imgPaths) > 0 && len(messages) > 0 && messages[len(messages)-1].Role == "assistant" {
					messages[len(messages)-1].Content = appendMissingImageRefs(messages[len(messages)-1].Content, imgPaths)
				}
			}

		case "assistant":
			msgObj, ok := raw["message"].(map[string]interface{})
			if !ok {
				continue
			}
			recordAssistantToolNames(msgObj["content"], toolNames)
			messages = appendAssistantContent(messages, msgObj["content"], ts, &reducer)
		}
	}
	return messages, toolNames, scanner.Err()
}

func recordAssistantToolNames(rawContent interface{}, toolNames map[string]string) {
	if toolNames == nil {
		return
	}
	arr, ok := rawContent.([]interface{})
	if !ok {
		return
	}
	for _, item := range arr {
		cMap, ok := item.(map[string]interface{})
		if !ok {
			continue
		}
		if cMap["type"] != "tool_use" {
			continue
		}
		id, _ := cMap["id"].(string)
		name, _ := cMap["name"].(string)
		if id != "" && name != "" {
			toolNames[id] = name
		}
	}
}

func appendAssistantContent(messages []agent.TranscriptMessage, rawContent interface{}, ts time.Time, reducer *checklistReducer) []agent.TranscriptMessage {
	switch c := rawContent.(type) {
	case string:
		if c == "" {
			return messages
		}
		return mergeOrAppendAssistant(messages, c, nil, nil, false, 0, false, ts)
	case []interface{}:
		var textParts, tools []string
		matchedChecklist := false
		for _, cItem := range c {
			cMap, ok := cItem.(map[string]interface{})
			if !ok {
				continue
			}
			switch cMap["type"] {
			case "text":
				if txt, ok := cMap["text"].(string); ok && txt != "" {
					textParts = append(textParts, txt)
				}
			case "tool_use":
				if formatted := formatTranscriptToolUse(cMap); formatted != "" {
					tools = append(tools, formatted)
				}
				if reducer != nil {
					tName, _ := cMap["name"].(string)
					if reducer.applyOnly(tName, cMap["input"]) {
						matchedChecklist = true
					}
				}
			}
		}
		fullText := strings.Join(textParts, "\n\n")
		if fullText == "" && len(tools) == 0 && !matchedChecklist {
			return messages
		}
		var turnChecklist []agent.ChecklistItem
		var turnCleared bool
		var turnHighWater int
		if matchedChecklist && reducer != nil {
			turnChecklist, turnCleared, turnHighWater = reducer.Snapshot()
		}
		return mergeOrAppendAssistant(messages, fullText, tools, turnChecklist, turnCleared, turnHighWater, matchedChecklist, ts)
	}
	return messages
}

func mergeOrAppendAssistant(messages []agent.TranscriptMessage, text string, tools []string, turnChecklist []agent.ChecklistItem, turnCleared bool, turnHighWater int, matchedChecklist bool, ts time.Time) []agent.TranscriptMessage {
	if len(messages) > 0 && messages[len(messages)-1].Role == "assistant" {
		last := &messages[len(messages)-1]
		if text != "" {
			if last.Content != "" {
				if !strings.Contains(last.Content, text) {
					last.Content += "\n\n" + text
				}
			} else {
				last.Content = text
			}
		}
		if len(tools) > 0 {
			last.ToolCalls = append(last.ToolCalls, tools...)
		}
		if matchedChecklist {
			if turnCleared {
				last.Checklist = nil
				last.ChecklistCleared = true
			} else {
				last.Checklist = agent.CloneChecklist(turnChecklist)
				last.ChecklistCleared = false
			}
			if turnHighWater > last.ChecklistHighWater {
				last.ChecklistHighWater = turnHighWater
			}
		}
		last.Timestamp = ts
		return messages
	}
	var checklist []agent.ChecklistItem
	if matchedChecklist && !turnCleared {
		checklist = agent.CloneChecklist(turnChecklist)
	}
	var highWater int
	if matchedChecklist {
		highWater = turnHighWater
	}
	return append(messages, agent.TranscriptMessage{
		Role:               "assistant",
		Content:            text,
		ToolCalls:          tools,
		Checklist:          checklist,
		ChecklistCleared:   matchedChecklist && turnCleared,
		ChecklistHighWater: highWater,
		Timestamp:          ts,
	})
}

func formatTranscriptToolUse(cMap map[string]interface{}) string {
	tName, _ := cMap["name"].(string)
	if tName == "" {
		return ""
	}
	if mcpName, mcpDetail, isMCP := agentutil.FormatMCPToolDisplay(tName, cMap["input"]); isMCP {
		if mcpDetail != "" {
			return mcpName + ": " + mcpDetail
		}
		return mcpName
	}
	if qDetail := agentutil.ExtractQuestionToolSummaryDetail(tName, cMap["input"]); qDetail != "" {
		return tName + ": " + qDetail
	}
	var detail string
	if inputMap, ok := cMap["input"].(map[string]interface{}); ok {
		for _, k := range []string{"command", "description", "file_path", "path", "pattern", "query"} {
			if v, ok := inputMap[k].(string); ok && v != "" {
				detail = strings.TrimSpace(v)
				break
			}
		}
	}
	if detail != "" {
		return tName + ": " + detail
	}
	return tName
}

func parseTimestampOrNow(rawTS interface{}) time.Time {
	tsStr, _ := rawTS.(string)
	if tsStr != "" {
		if t, err := time.Parse(time.RFC3339, tsStr); err == nil {
			return t
		}
	}
	return time.Now()
}
