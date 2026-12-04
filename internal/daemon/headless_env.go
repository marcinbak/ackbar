package daemon

import (
	"os"
	"sort"
	"strings"
)

var (
	billedCredentialVars = map[string]bool{
		"ANTHROPIC_API_KEY":    true,
		"ANTHROPIC_AUTH_TOKEN": true,
		"GEMINI_API_KEY":       true,
		"GOOGLE_API_KEY":       true,
	}

	// Ephemeral parent-process Claude markers cause spawned sessions to enter nested SDK/child mode if inherited.
	claudeParentSessionVars = map[string]bool{
		"CLAUDECODE":                          true,
		"CLAUDE_CODE_ENTRYPOINT":              true,
		"CLAUDE_CODE_CHILD_SESSION":           true,
		"CLAUDE_CODE_SESSION_ATTENDED":        true,
		"CLAUDE_CODE_SESSION_ID":              true,
		"CLAUDE_PID":                          true,
		"CLAUDE_CODE_LAUNCHED_BY_SESSION_IDS": true,
	}
)

// StripBilledCredentials removes API keys, billed auth tokens, and parent-shell Claude
// session markers so spawned workers use subscription OAuth without downgrading into child mode.
func StripBilledCredentials(env []string) []string {
	var clean []string
	for _, e := range env {
		key, _, _ := strings.Cut(e, "=")
		if billedCredentialVars[key] || claudeParentSessionVars[strings.ToUpper(key)] {
			continue
		}
		clean = append(clean, e)
	}
	return clean
}

func isClaudeAgentName(agentName string) bool {
	trimmed := strings.TrimSpace(agentName)
	return strings.EqualFold(trimmed, "claude-code") || strings.EqualFold(trimmed, "claude")
}

func isTruthyEnvValue(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func isFalsyEnvValue(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "0", "false", "no", "off":
		return true
	default:
		return false
	}
}

func isClaudeArtifactDisabledInProcessEnv() bool {
	if isTruthyEnvValue(os.Getenv("CLAUDE_CODE_DISABLE_ARTIFACT")) {
		return true
	}
	if v := strings.TrimSpace(os.Getenv("CLAUDE_CODE_ARTIFACT")); v != "" && isFalsyEnvValue(v) {
		return true
	}
	return false
}

func stripEnvKey(env []string, key string) []string {
	prefix := key + "="
	out := make([]string, 0, len(env))
	for _, e := range env {
		if strings.HasPrefix(e, prefix) {
			continue
		}
		out = append(out, e)
	}
	return out
}

// upsertEnv replaces any prior key= entries so libc getenv always reads the override value.
func upsertEnv(env []string, key, value string) []string {
	out := stripEnvKey(env, key)
	return append(out, key+"="+value)
}

func applyAccountEnvMap(env []string, vars map[string]string, skipKeys ...string) []string {
	if len(vars) == 0 {
		return env
	}
	skip := make(map[string]bool, len(skipKeys))
	for _, k := range skipKeys {
		skip[k] = true
	}
	keys := make([]string, 0, len(vars))
	for k := range vars {
		if !skip[k] {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		env = upsertEnv(env, k, vars[k])
	}
	nonEmptyArt := strings.TrimSpace(vars["CLAUDE_CODE_ARTIFACT"]) != ""
	truthyDis := isTruthyEnvValue(vars["CLAUDE_CODE_DISABLE_ARTIFACT"])
	if truthyDis && !nonEmptyArt {
		env = stripEnvKey(env, "CLAUDE_CODE_ARTIFACT")
	}
	if nonEmptyArt && !truthyDis {
		env = stripEnvKey(env, "CLAUDE_CODE_DISABLE_ARTIFACT")
	}
	return env
}

func scanClaudeArtifactEnv(env []string) (lastArtIdx, artCount int, lastArtVal string, lastDisIdx int, lastDisVal string) {
	lastArtIdx, lastDisIdx = -1, -1
	for i, e := range env {
		k, v, ok := strings.Cut(e, "=")
		if !ok {
			continue
		}
		switch k {
		case "CLAUDE_CODE_ARTIFACT":
			artCount++
			if strings.TrimSpace(v) != "" {
				lastArtIdx = i
				lastArtVal = v
			} else {
				lastArtIdx = -1
				lastArtVal = ""
			}
		case "CLAUDE_CODE_DISABLE_ARTIFACT":
			lastDisIdx = i
			lastDisVal = v
		}
	}
	return lastArtIdx, artCount, lastArtVal, lastDisIdx, lastDisVal
}

func hasExplicitClaudeArtifactSetting(env []string) bool {
	lastArtIdx, _, _, _, lastDisVal := scanClaudeArtifactEnv(env)
	return lastArtIdx >= 0 || isTruthyEnvValue(lastDisVal)
}

func applyClaudeArtifactDefault(env []string) []string {
	lastArtIdx, artCount, lastArtVal, lastDisIdx, lastDisVal := scanClaudeArtifactEnv(env)
	if isTruthyEnvValue(lastDisVal) {
		if lastArtIdx > lastDisIdx {
			out := stripEnvKey(env, "CLAUDE_CODE_DISABLE_ARTIFACT")
			return upsertEnv(out, "CLAUDE_CODE_ARTIFACT", lastArtVal)
		}
		if artCount > 0 {
			return stripEnvKey(env, "CLAUDE_CODE_ARTIFACT")
		}
		return env
	}
	if lastArtIdx >= 0 {
		if artCount > 1 {
			return upsertEnv(env, "CLAUDE_CODE_ARTIFACT", lastArtVal)
		}
		return env
	}
	return upsertEnv(env, "CLAUDE_CODE_ARTIFACT", "1")
}

func mergeWorkerExtraEnv(cleanEnv, extraEnv []string) []string {
	if len(extraEnv) == 0 {
		return cleanEnv
	}
	out := cleanEnv
	for _, entry := range extraEnv {
		k, v, ok := strings.Cut(entry, "=")
		if !ok || k == "" {
			continue
		}
		if k == "CLAUDE_CODE_ARTIFACT" && hasExplicitClaudeArtifactSetting(out) {
			continue
		}
		out = upsertEnv(out, k, v)
	}
	return out
}
