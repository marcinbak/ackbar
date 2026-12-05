package agentutil

import "strings"

// ClaudeArtifactDecision encodes the resolved Claude Artifact tool environment state.
// When DisabledByFlag is true, CLAUDE_CODE_DISABLE_ARTIFACT=1 is emitted and CLAUDE_CODE_ARTIFACT is cleared;
// otherwise CLAUDE_CODE_ARTIFACT is emitted with ArtifactValue and CLAUDE_CODE_DISABLE_ARTIFACT is cleared.
type ClaudeArtifactDecision struct {
	DisabledByFlag bool
	ArtifactValue  string
}

func IsTruthyEnv(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func IsFalsyEnv(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "0", "false", "no", "off":
		return true
	default:
		return false
	}
}

func EvalClaudeArtifactMap(m map[string]string) (ClaudeArtifactDecision, bool) {
	if len(m) == 0 {
		return ClaudeArtifactDecision{}, false
	}
	// Truthy disable takes precedence over CLAUDE_CODE_ARTIFACT in the same map to match Claude Code.
	if IsTruthyEnv(m["CLAUDE_CODE_DISABLE_ARTIFACT"]) {
		return ClaudeArtifactDecision{DisabledByFlag: true}, true
	}
	if v := strings.TrimSpace(m["CLAUDE_CODE_ARTIFACT"]); v != "" {
		if IsFalsyEnv(v) {
			return ClaudeArtifactDecision{ArtifactValue: "0"}, true
		}
		return ClaudeArtifactDecision{ArtifactValue: v}, true
	}
	if v := strings.TrimSpace(m["CLAUDE_CODE_DISABLE_ARTIFACT"]); v != "" && IsFalsyEnv(v) {
		return ClaudeArtifactDecision{ArtifactValue: "1"}, true
	}
	return ClaudeArtifactDecision{}, false
}

func EvalClaudeArtifactSlice(env []string) (ClaudeArtifactDecision, bool) {
	var dec ClaudeArtifactDecision
	decided := false
	for _, e := range env {
		k, v, ok := strings.Cut(e, "=")
		if !ok || strings.TrimSpace(v) == "" {
			continue
		}
		switch k {
		case "CLAUDE_CODE_DISABLE_ARTIFACT":
			if IsTruthyEnv(v) {
				dec = ClaudeArtifactDecision{DisabledByFlag: true}
				decided = true
			} else if IsFalsyEnv(v) {
				dec = ClaudeArtifactDecision{ArtifactValue: "1"}
				decided = true
			}
		case "CLAUDE_CODE_ARTIFACT":
			if IsFalsyEnv(v) {
				dec = ClaudeArtifactDecision{ArtifactValue: "0"}
				decided = true
			} else {
				dec = ClaudeArtifactDecision{ArtifactValue: strings.TrimSpace(v)}
				decided = true
			}
		}
	}
	return dec, decided
}

func ResolveClaudeArtifactEnv(overrides map[string]string, baseEnv []string) ClaudeArtifactDecision {
	if dec, ok := EvalClaudeArtifactMap(overrides); ok {
		return dec
	}
	if dec, ok := EvalClaudeArtifactSlice(baseEnv); ok {
		return dec
	}
	return ClaudeArtifactDecision{ArtifactValue: "1"}
}
