package daemon

import (
	"sort"
	"strings"

	"ackbar/internal/agentutil"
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

func applyClaudeArtifactDecisionToSlice(env []string, dec agentutil.ClaudeArtifactDecision) []string {
	if dec.DisabledByFlag {
		return upsertEnv(stripEnvKey(env, "CLAUDE_CODE_ARTIFACT"), "CLAUDE_CODE_DISABLE_ARTIFACT", "1")
	}
	return upsertEnv(stripEnvKey(env, "CLAUDE_CODE_DISABLE_ARTIFACT"), "CLAUDE_CODE_ARTIFACT", dec.ArtifactValue)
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
	for k, v := range vars {
		if skip[k] {
			continue
		}
		// Blank account artifact and MCP blocking entries have no opinion and must not clobber host settings.
		if (k == "CLAUDE_CODE_ARTIFACT" || k == "CLAUDE_CODE_DISABLE_ARTIFACT" || k == "MCP_CONNECTION_NONBLOCKING") && strings.TrimSpace(v) == "" {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		env = upsertEnv(env, k, vars[k])
	}
	if dec, ok := agentutil.EvalClaudeArtifactMap(vars); ok {
		env = applyClaudeArtifactDecisionToSlice(env, dec)
	}
	return env
}

func hasExplicitEnvSetting(env []string, key string) bool {
	prefix := key + "="
	for i := len(env) - 1; i >= 0; i-- {
		if strings.HasPrefix(env[i], prefix) {
			return strings.TrimSpace(strings.TrimPrefix(env[i], prefix)) != ""
		}
	}
	return false
}

func applyClaudeMCPBlockingDefault(env []string) []string {
	if !hasExplicitEnvSetting(env, "MCP_CONNECTION_NONBLOCKING") {
		return upsertEnv(env, "MCP_CONNECTION_NONBLOCKING", "0")
	}
	return env
}

func hasExplicitClaudeArtifactSetting(env []string) bool {
	_, ok := agentutil.EvalClaudeArtifactSlice(env)
	return ok
}

func applyClaudeArtifactDefault(env []string) []string {
	return applyClaudeArtifactDecisionToSlice(env, agentutil.ResolveClaudeArtifactEnv(nil, env))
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
		if k == "MCP_CONNECTION_NONBLOCKING" && hasExplicitEnvSetting(out, "MCP_CONNECTION_NONBLOCKING") {
			continue
		}
		out = upsertEnv(out, k, v)
	}
	return out
}
