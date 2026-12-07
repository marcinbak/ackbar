package claude

import (
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

var (
	systemReminderRegex   = regexp.MustCompile(`(?s)<system-reminder>[\s\S]*?</system-reminder>`)
	localCmdCaveatRegex   = regexp.MustCompile(`(?s)<local-command-caveat>[\s\S]*?</local-command-caveat>`)
	ideOpenedFileRegex    = regexp.MustCompile(`(?s)<ide_opened_file>[\s\S]*?</ide_opened_file>`)
	ideSelectionRegex     = regexp.MustCompile(`(?s)<ide_selection>[\s\S]*?</ide_selection>`)
	commandMsgRegex       = regexp.MustCompile(`(?s)<command-message>[\s\S]*?</command-message>`)
	commandNameRegex      = regexp.MustCompile(`(?s)<command-name>([^<]+)</command-name>`)
	commandArgsRegex      = regexp.MustCompile(`(?s)<command-args>([^<]*)</command-args>`)
	bashInputRegex        = regexp.MustCompile(`(?s)<bash-input>([\s\S]*?)</bash-input>`)
	bashStdoutRegex       = regexp.MustCompile(`(?s)<bash-stdout>([\s\S]*?)</bash-stdout>`)
	bashStderrRegex       = regexp.MustCompile(`(?s)<bash-stderr>([\s\S]*?)</bash-stderr>`)
	localCmdStdoutRegex   = regexp.MustCompile(`(?s)<local-command-stdout>([\s\S]*?)</local-command-stdout>`)
	taskNotificationRegex = regexp.MustCompile(`(?s)<task-notification>([\s\S]*?)</task-notification>`)
	taskSummaryRegex      = regexp.MustCompile(`(?s)<summary>([\s\S]*?)</summary>`)
	taskStatusRegex       = regexp.MustCompile(`(?s)<status>([\s\S]*?)</status>`)
	multiNewlinesRegex    = regexp.MustCompile(`\n{3,}`)
	toolResultImageRe     = regexp.MustCompile(`(?i)(?:^|[\s"'(\[=])(/[A-Za-z0-9._/@~+-]+\.(?:png|jpe?g|webp|gif|svg))`)
)

func CleanPrompt(raw string) string {
	if raw == "" {
		return ""
	}
	result := systemReminderRegex.ReplaceAllString(raw, "")
	result = localCmdCaveatRegex.ReplaceAllString(result, "")
	result = ideOpenedFileRegex.ReplaceAllString(result, "")
	result = ideSelectionRegex.ReplaceAllString(result, "")
	result = commandMsgRegex.ReplaceAllString(result, "")

	if cmdMatch := commandNameRegex.FindStringSubmatch(result); len(cmdMatch) > 1 {
		cmdName := strings.TrimSpace(cmdMatch[1])
		cmdArgs := ""
		if argsMatch := commandArgsRegex.FindStringSubmatch(result); len(argsMatch) > 1 {
			cmdArgs = strings.TrimSpace(argsMatch[1])
		}
		result = commandNameRegex.ReplaceAllString(result, "")
		result = commandArgsRegex.ReplaceAllString(result, "")

		formattedCmd := "/" + strings.TrimPrefix(cmdName, "/")
		if cmdArgs != "" {
			formattedCmd += " " + cmdArgs
		}
		if trimmedRemaining := strings.TrimSpace(result); trimmedRemaining != "" {
			result = formattedCmd + "\n\n" + trimmedRemaining
		} else {
			result = formattedCmd
		}
	}

	result = bashInputRegex.ReplaceAllStringFunc(result, func(match string) string {
		if sub := bashInputRegex.FindStringSubmatch(match); len(sub) > 1 {
			if input := strings.TrimSpace(sub[1]); input != "" {
				return fmt.Sprintf("```bash\n$ %s\n```", input)
			}
		}
		return ""
	})

	formatOutputBlock := func(match string, re *regexp.Regexp) string {
		if sub := re.FindStringSubmatch(match); len(sub) > 1 {
			if out := strings.TrimSpace(sub[1]); out != "" {
				return fmt.Sprintf("```\n%s\n```", out)
			}
		}
		return ""
	}
	result = bashStdoutRegex.ReplaceAllStringFunc(result, func(m string) string { return formatOutputBlock(m, bashStdoutRegex) })
	result = bashStderrRegex.ReplaceAllStringFunc(result, func(m string) string { return formatOutputBlock(m, bashStderrRegex) })
	result = localCmdStdoutRegex.ReplaceAllStringFunc(result, func(m string) string { return formatOutputBlock(m, localCmdStdoutRegex) })

	result = taskNotificationRegex.ReplaceAllStringFunc(result, func(match string) string {
		if sub := taskNotificationRegex.FindStringSubmatch(match); len(sub) > 1 {
			inner := sub[1]
			var summary, status string
			if sm := taskSummaryRegex.FindStringSubmatch(inner); len(sm) > 1 {
				summary = strings.TrimSpace(sm[1])
			}
			if stm := taskStatusRegex.FindStringSubmatch(inner); len(stm) > 1 {
				status = strings.TrimSpace(stm[1])
			}
			if summary != "" && status != "" {
				return fmt.Sprintf("[Task %s: %s]", status, summary)
			}
			if summary != "" {
				return fmt.Sprintf("[Task: %s]", summary)
			}
		}
		return ""
	})

	result = multiNewlinesRegex.ReplaceAllString(result, "\n\n")
	result = strings.ReplaceAll(result, "```\n```", "```\n\n```")
	return strings.TrimSpace(result)
}

func IsSyntheticUserEntry(raw map[string]interface{}, content string) bool {
	isExplicitHuman := false
	if raw != nil {
		for _, k := range []string{"isMeta", "isCompactSummary", "isVisibleInTranscriptOnly", "turnCompanion"} {
			if b, _ := raw[k].(bool); b {
				return true
			}
		}
		if origin, ok := raw["origin"].(map[string]interface{}); ok {
			if kind, _ := origin["kind"].(string); kind != "" {
				if kind != "human" {
					return true
				}
				isExplicitHuman = true
			}
		}
	}
	trimmed := strings.TrimSpace(content)
	if trimmed == "" || isExplicitHuman {
		return false
	}
	if strings.Contains(trimmed, "<EXTREMELY_IMPORTANT>") {
		return true
	}
	for _, prefix := range []string{
		"<task-notification>",
		"<teammate-message",
		"<cross-session-message",
		"Another Claude session sent a message:",
		"[Image: original ",
		"[Cross-session ",
		"[Request interrupted by user",
		"Background task notification received.",
	} {
		if strings.HasPrefix(trimmed, prefix) {
			return true
		}
	}
	return false
}

func (*Plugin) FilterUserEntry(raw map[string]interface{}, content string) (string, bool) {
	if IsSyntheticUserEntry(raw, content) {
		return "", false
	}
	clean := CleanPrompt(content)
	if clean == "" || IsSyntheticUserEntry(raw, clean) {
		return "", false
	}
	return clean, true
}

func extractUserMessageText(raw map[string]interface{}) string {
	if msgObj, ok := raw["message"].(map[string]interface{}); ok {
		if contentStr, ok := msgObj["content"].(string); ok {
			return contentStr
		}
		if contentArr, ok := msgObj["content"].([]interface{}); ok {
			var parts []string
			for _, item := range contentArr {
				if cMap, ok := item.(map[string]interface{}); ok {
					if cType, _ := cMap["type"].(string); cType == "text" {
						if txt, _ := cMap["text"].(string); txt != "" {
							parts = append(parts, txt)
						}
					}
				} else if s, ok := item.(string); ok && s != "" {
					parts = append(parts, s)
				}
			}
			return strings.Join(parts, "\n")
		}
	}
	if s, ok := raw["content"].(string); ok {
		return s
	}
	if s, ok := raw["text"].(string); ok {
		return s
	}
	return ""
}

const maxToolResultImagesPerEntry = 6

func extractToolResultContentText(rawContent interface{}) string {
	switch v := rawContent.(type) {
	case string:
		return v
	case []interface{}:
		var parts []string
		for _, item := range v {
			if m, ok := item.(map[string]interface{}); ok {
				if t, _ := m["type"].(string); t == "text" {
					if txt, _ := m["text"].(string); txt != "" {
						parts = append(parts, txt)
					}
				}
			} else if s, ok := item.(string); ok && s != "" {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, "\n")
	}
	return ""
}

// extractToolResultUserFeedback recovers user answers to AskUserQuestion and
// user-provided rejection/feedback messages stored in Claude Code tool_result
// user entries so reloads preserve Q&A and split surrounding assistant bubbles.
func extractToolResultUserFeedback(raw map[string]interface{}, toolNames map[string]string) string {
	if raw == nil {
		return ""
	}
	if isMeta, _ := raw["isMeta"].(bool); isMeta {
		return ""
	}

	// 1. Prefer structured top-level toolUseResult.answers (AskUserQuestion).
	if tur, ok := raw["toolUseResult"].(map[string]interface{}); ok {
		if answers, ok := tur["answers"].(map[string]interface{}); ok && len(answers) > 0 {
			keys := make([]string, 0, len(answers))
			for k := range answers {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			var lines []string
			for _, q := range keys {
				a := strings.TrimSpace(fmt.Sprint(answers[q]))
				if a == "" {
					continue
				}
				qTrim := strings.TrimSpace(q)
				if qTrim != "" {
					lines = append(lines, fmt.Sprintf("**%s**\n%s", qTrim, a))
				} else {
					lines = append(lines, a)
				}
			}
			if len(lines) > 0 {
				return strings.Join(lines, "\n\n")
			}
		}
	}

	// 2. Fall back to tool_result blocks inside message.content.
	msgObj, ok := raw["message"].(map[string]interface{})
	if !ok {
		return ""
	}
	contentArr, ok := msgObj["content"].([]interface{})
	if !ok {
		return ""
	}

	var feedbackParts []string
	for _, item := range contentArr {
		cMap, ok := item.(map[string]interface{})
		if !ok {
			continue
		}
		if cType, _ := cMap["type"].(string); cType != "tool_result" {
			continue
		}
		toolUseID, _ := cMap["tool_use_id"].(string)
		toolName := ""
		if toolNames != nil && toolUseID != "" {
			toolName = toolNames[toolUseID]
		}
		isError, _ := cMap["is_error"].(bool)
		text := strings.TrimSpace(extractToolResultContentText(cMap["content"]))
		if text == "" {
			continue
		}

		if isQuestionToolName(toolName) || (toolName == "" && strings.HasPrefix(text, "User has answered your questions:")) {
			cleaned := strings.TrimPrefix(text, "User has answered your questions:")
			if idx := strings.Index(cleaned, ". You can now continue"); idx >= 0 {
				cleaned = cleaned[:idx]
			}
			cleaned = strings.TrimSpace(cleaned)
			if cleaned != "" {
				feedbackParts = append(feedbackParts, cleaned)
			}
			continue
		}

		if isError {
			if reason := extractRejectionReason(text); reason != "" {
				feedbackParts = append(feedbackParts, reason)
			}
		}
	}
	return strings.Join(feedbackParts, "\n\n")
}

func isQuestionToolName(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	return lower == "askuserquestion" || lower == "ask_question" || lower == "ask_user_question"
}

func extractRejectionReason(text string) string {
	markers := []string{
		"The user provided the following reason for the rejection:",
		"User rejected tool use with message:",
		"The user rejected this action with the following feedback:",
		"rejected with feedback:",
	}
	for _, m := range markers {
		if idx := strings.Index(text, m); idx >= 0 {
			reason := strings.TrimSpace(text[idx+len(m):])
			if reason != "" {
				return reason
			}
		}
	}
	return ""
}

// extractToolResultImagePaths scans non-feedback tool_result outputs for local
// image paths so image previews shown during live streaming survive reload
// without persisting full tool_output payloads.
func extractToolResultImagePaths(raw map[string]interface{}) []string {
	if raw == nil {
		return nil
	}
	msgObj, ok := raw["message"].(map[string]interface{})
	if !ok {
		return nil
	}
	contentArr, ok := msgObj["content"].([]interface{})
	if !ok {
		return nil
	}
	seen := make(map[string]struct{})
	var paths []string
	for _, item := range contentArr {
		cMap, ok := item.(map[string]interface{})
		if !ok {
			continue
		}
		if cType, _ := cMap["type"].(string); cType != "tool_result" {
			continue
		}
		text := extractToolResultContentText(cMap["content"])
		if text == "" {
			continue
		}
		offset := 0
		for offset < len(text) {
			loc := toolResultImageRe.FindStringSubmatchIndex(text[offset:])
			if len(loc) < 4 {
				break
			}
			start := offset + loc[2]
			end := offset + loc[3]
			offset = end
			// Verify trailing boundary without consuming it so adjacent paths still match.
			if end < len(text) {
				nextCh := text[end]
				if !strings.ContainsRune(" \t\r\n\"')].,;:!?", rune(nextCh)) {
					continue
				}
			}
			p := strings.TrimSpace(text[start:end])
			// Reject protocol-relative URLs (//...) and path traversal segments (..).
			if p == "" || strings.HasPrefix(p, "//") || strings.Contains(p, "/../") || strings.HasSuffix(p, "/..") {
				continue
			}
			if _, exists := seen[p]; exists {
				continue
			}
			seen[p] = struct{}{}
			paths = append(paths, p)
			if len(paths) >= maxToolResultImagesPerEntry {
				return paths
			}
		}
	}
	return paths
}

func appendMissingImageRefs(content string, paths []string) string {
	if len(paths) == 0 {
		return content
	}
	var refs []string
	for _, p := range paths {
		if strings.Contains(content, p) {
			continue
		}
		name := filepath.Base(p)
		if name == "" || name == "." || name == "/" {
			name = "image"
		}
		refs = append(refs, fmt.Sprintf("![%s](%s)", name, p))
	}
	if len(refs) == 0 {
		return content
	}
	block := strings.Join(refs, "\n")
	if strings.TrimSpace(content) == "" {
		return block
	}
	return content + "\n\n" + block
}
