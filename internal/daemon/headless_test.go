package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"ackbar/internal/agent"
	"ackbar/internal/agents/antigravity"
	"ackbar/internal/agents/claude"
)

func TestStripBilledCredentials(t *testing.T) {
	inputEnv := []string{
		"PATH=/usr/bin:/bin",
		"ANTHROPIC_API_KEY=sk-ant-api03-secretkey",
		"USER=dev4u",
		"ANTHROPIC_AUTH_TOKEN=auth_token_xyz",
		"GEMINI_API_KEY=gemini-secret-key-123",
		"GOOGLE_API_KEY=google-api-key-456",
		"HOME=/Users/dev4u",
		"CLAUDE_CONFIG_DIR=/Users/dev4u/.claude",
		"CLAUDE_CODE_OAUTH_TOKEN=oauth_tok",
		"CLAUDE_CODE_USE_BEDROCK=1",
		"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1",
		"CLAUDE_SESSION_ID=ackbar-mcp-session",
		"CLAUDECODE=1",
		"claudecode=1",
		"CLAUDE_CODE_ENTRYPOINT=sdk-ts",
		"CLAUDE_CODE_CHILD_SESSION=1",
		"CLAUDE_CODE_SESSION_ATTENDED=0",
		"CLAUDE_CODE_SESSION_ID=parent-sess-id",
		"CLAUDE_PID=12345",
		"CLAUDE_CODE_LAUNCHED_BY_SESSION_IDS=s1,s2",
	}

	cleaned := StripBilledCredentials(inputEnv)

	strippedKeys := map[string]bool{
		"ANTHROPIC_API_KEY":                   true,
		"ANTHROPIC_AUTH_TOKEN":                true,
		"GEMINI_API_KEY":                      true,
		"GOOGLE_API_KEY":                      true,
		"CLAUDECODE":                          true,
		"CLAUDE_CODE_ENTRYPOINT":              true,
		"CLAUDE_CODE_CHILD_SESSION":           true,
		"CLAUDE_CODE_SESSION_ATTENDED":        true,
		"CLAUDE_CODE_SESSION_ID":              true,
		"CLAUDE_PID":                          true,
		"CLAUDE_CODE_LAUNCHED_BY_SESSION_IDS": true,
	}
	for _, v := range cleaned {
		k, _, _ := strings.Cut(v, "=")
		if strippedKeys[strings.ToUpper(k)] {
			t.Errorf("Expected %s to be stripped, got %s", k, v)
		}
	}

	wantRemaining := []string{
		"PATH=/usr/bin:/bin",
		"USER=dev4u",
		"HOME=/Users/dev4u",
		"CLAUDE_CONFIG_DIR=/Users/dev4u/.claude",
		"CLAUDE_CODE_OAUTH_TOKEN=oauth_tok",
		"CLAUDE_CODE_USE_BEDROCK=1",
		"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1",
		"CLAUDE_SESSION_ID=ackbar-mcp-session",
	}
	if !slices.Equal(cleaned, wantRemaining) {
		t.Errorf("Expected remaining env %v, got %v", wantRemaining, cleaned)
	}
}

func envValuesForKey(env []string, key string) []string {
	var vals []string
	for _, entry := range env {
		if k, v, ok := strings.Cut(entry, "="); ok && k == key {
			vals = append(vals, v)
		}
	}
	return vals
}

func unsetTestEnv(t *testing.T, keys ...string) {
	t.Helper()
	for _, k := range keys {
		t.Setenv(k, "")
		_ = os.Unsetenv(k)
	}
}

func TestBuildWorkerEnvAndResolveAccountEnv_ClaudeArtifactAndScrub(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	unsetTestEnv(t, "CLAUDE_CODE_ARTIFACT", "CLAUDE_CODE_DISABLE_ARTIFACT")
	t.Setenv("CLAUDECODE", "1")
	t.Setenv("CLAUDE_CODE_ENTRYPOINT", "cli")
	t.Setenv("CLAUDE_CODE_CHILD_SESSION", "1")
	t.Setenv("CLAUDE_CODE_SESSION_ATTENDED", "1")
	t.Setenv("CLAUDE_CODE_SESSION_ID", "parent-id")
	t.Setenv("CLAUDE_PID", "9999")
	t.Setenv("CLAUDE_CODE_LAUNCHED_BY_SESSION_IDS", "parent-1")
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude-host"))

	srv, db := setupTestServer(t)
	reg := agent.NewRegistry()
	_ = reg.Register(claude.New())
	_ = reg.Register(antigravity.New())

	t.Run("claude-code and claude alias inject CLAUDE_CODE_ARTIFACT=1 and scrub markers", func(t *testing.T) {
		for _, agentName := range []string{"claude-code", "claude"} {
			for _, r := range []*agent.Registry{reg, nil} {
				env := buildWorkerEnvWithRegistry(r, &Session{ID: "s1", Agent: agentName, Cwd: home}, db, home)
				if vals := envValuesForKey(env, "CLAUDE_CODE_ARTIFACT"); !slices.Equal(vals, []string{"1"}) {
					t.Fatalf("agent=%s reg=%v: CLAUDE_CODE_ARTIFACT=%v, want [1]", agentName, r != nil, vals)
				}
				for _, stripped := range []string{"CLAUDECODE", "CLAUDE_CODE_ENTRYPOINT", "CLAUDE_CODE_CHILD_SESSION", "CLAUDE_CODE_SESSION_ATTENDED", "CLAUDE_CODE_SESSION_ID", "CLAUDE_PID", "CLAUDE_CODE_LAUNCHED_BY_SESSION_IDS"} {
					if vals := envValuesForKey(env, stripped); len(vals) != 0 {
						t.Fatalf("agent=%s reg=%v: expected %s stripped, got %v", agentName, r != nil, stripped, vals)
					}
				}
				if vals := envValuesForKey(env, "CLAUDE_CONFIG_DIR"); len(vals) != 1 {
					t.Fatalf("agent=%s reg=%v: expected CLAUDE_CONFIG_DIR preserved, got %v", agentName, r != nil, vals)
				}
			}
		}
	})

	t.Run("non-claude agents do not receive CLAUDE_CODE_ARTIFACT", func(t *testing.T) {
		for _, agentName := range []string{"antigravity", "grok"} {
			env := buildWorkerEnvWithRegistry(reg, &Session{ID: "s-other", Agent: agentName, Cwd: home}, db, home)
			if vals := envValuesForKey(env, "CLAUDE_CODE_ARTIFACT"); len(vals) != 0 {
				t.Fatalf("agent=%s: expected no CLAUDE_CODE_ARTIFACT, got %v", agentName, vals)
			}
		}
	})

	t.Run("account overrides preserve explicit opt-outs without duplicate entries", func(t *testing.T) {
		t.Setenv("CLAUDE_CODE_ARTIFACT", "1")
		accOptOut := &AgentAccount{
			ID:        "claude-code:optout",
			Agent:     "claude-code",
			Name:      "optout",
			ConfigDir: filepath.Join(home, ".claude-optout"),
			Env:       map[string]string{"CLAUDE_CODE_ARTIFACT": "0"},
		}
		if err := db.SaveAccount(accOptOut); err != nil {
			t.Fatalf("SaveAccount optout: %v", err)
		}
		accDisable := &AgentAccount{
			ID:        "claude-code:disabled",
			Agent:     "claude-code",
			Name:      "disabled",
			ConfigDir: filepath.Join(home, ".claude-disabled"),
			Env:       map[string]string{"CLAUDE_CODE_DISABLE_ARTIFACT": "1"},
		}
		if err := db.SaveAccount(accDisable); err != nil {
			t.Fatalf("SaveAccount disabled: %v", err)
		}

		for _, r := range []*agent.Registry{reg, nil} {
			env0 := buildWorkerEnvWithRegistry(r, &Session{ID: "s-optout", Agent: "claude-code", AccountID: accOptOut.ID, Cwd: home}, db, home)
			if vals := envValuesForKey(env0, "CLAUDE_CODE_ARTIFACT"); !slices.Equal(vals, []string{"0"}) {
				t.Fatalf("reg=%v: expected single CLAUDE_CODE_ARTIFACT=[0], got %v", r != nil, vals)
			}
			merged0 := mergeWorkerExtraEnv(env0, []string{"CLAUDE_CODE_ARTIFACT=1"})
			if vals := envValuesForKey(merged0, "CLAUDE_CODE_ARTIFACT"); !slices.Equal(vals, []string{"0"}) {
				t.Fatalf("reg=%v: mergeWorkerExtraEnv clobbered CLAUDE_CODE_ARTIFACT=0: %v", r != nil, vals)
			}
		}

		unsetTestEnv(t, "CLAUDE_CODE_ARTIFACT")
		for _, r := range []*agent.Registry{reg, nil} {
			envDis := buildWorkerEnvWithRegistry(r, &Session{ID: "s-dis", Agent: "claude-code", AccountID: accDisable.ID, Cwd: home}, db, home)
			if vals := envValuesForKey(envDis, "CLAUDE_CODE_ARTIFACT"); len(vals) != 0 {
				t.Fatalf("reg=%v: expected no CLAUDE_CODE_ARTIFACT when CLAUDE_CODE_DISABLE_ARTIFACT=1, got %v", r != nil, vals)
			}
			mergedDis := mergeWorkerExtraEnv(envDis, []string{"CLAUDE_CODE_ARTIFACT=1"})
			if vals := envValuesForKey(mergedDis, "CLAUDE_CODE_ARTIFACT"); len(vals) != 0 {
				t.Fatalf("reg=%v: mergeWorkerExtraEnv ignored CLAUDE_CODE_DISABLE_ARTIFACT=1: %v", r != nil, vals)
			}
		}

		// Host CLAUDE_CODE_ARTIFACT=1 must be stripped when account explicitly sets CLAUDE_CODE_DISABLE_ARTIFACT=1.
		t.Setenv("CLAUDE_CODE_ARTIFACT", "1")
		unsetTestEnv(t, "CLAUDE_CODE_DISABLE_ARTIFACT")
		for _, r := range []*agent.Registry{reg, nil} {
			envHostArtAccDis := buildWorkerEnvWithRegistry(r, &Session{ID: "s-host-art-acc-dis", Agent: "claude-code", AccountID: accDisable.ID, Cwd: home}, db, home)
			if vals := envValuesForKey(envHostArtAccDis, "CLAUDE_CODE_ARTIFACT"); len(vals) != 0 {
				t.Fatalf("reg=%v: expected host CLAUDE_CODE_ARTIFACT=1 stripped by account CLAUDE_CODE_DISABLE_ARTIFACT=1, got %v", r != nil, vals)
			}
			if vals := envValuesForKey(envHostArtAccDis, "CLAUDE_CODE_DISABLE_ARTIFACT"); !slices.Equal(vals, []string{"1"}) {
				t.Fatalf("reg=%v: expected CLAUDE_CODE_DISABLE_ARTIFACT=[1], got %v", r != nil, vals)
			}
		}

		// Conversely, host CLAUDE_CODE_DISABLE_ARTIFACT=1 must be stripped when account explicitly sets CLAUDE_CODE_ARTIFACT=1.
		accEnable := &AgentAccount{
			ID:        "claude-code:enabled",
			Agent:     "claude-code",
			Name:      "enabled",
			ConfigDir: filepath.Join(home, ".claude-enabled"),
			Env:       map[string]string{"CLAUDE_CODE_ARTIFACT": "1"},
		}
		if err := db.SaveAccount(accEnable); err != nil {
			t.Fatalf("SaveAccount enabled: %v", err)
		}
		unsetTestEnv(t, "CLAUDE_CODE_ARTIFACT")
		t.Setenv("CLAUDE_CODE_DISABLE_ARTIFACT", "1")
		for _, r := range []*agent.Registry{reg, nil} {
			envHostDisAccEn := buildWorkerEnvWithRegistry(r, &Session{ID: "s-host-dis-acc-en", Agent: "claude-code", AccountID: accEnable.ID, Cwd: home}, db, home)
			if vals := envValuesForKey(envHostDisAccEn, "CLAUDE_CODE_ARTIFACT"); !slices.Equal(vals, []string{"1"}) {
				t.Fatalf("reg=%v: expected CLAUDE_CODE_ARTIFACT=[1] to override host disable, got %v", r != nil, vals)
			}
			if vals := envValuesForKey(envHostDisAccEn, "CLAUDE_CODE_DISABLE_ARTIFACT"); len(vals) != 0 {
				t.Fatalf("reg=%v: expected host CLAUDE_CODE_DISABLE_ARTIFACT=1 stripped by account CLAUDE_CODE_ARTIFACT=1, got %v", r != nil, vals)
			}
		}

		// Host CLAUDE_CODE_ARTIFACT=0 must be preserved when account has blank CLAUDE_CODE_ARTIFACT="".
		accBlank := &AgentAccount{
			ID:        "claude-code:blank",
			Agent:     "claude-code",
			Name:      "blank",
			ConfigDir: filepath.Join(home, ".claude-blank"),
			Env:       map[string]string{"CLAUDE_CODE_ARTIFACT": ""},
		}
		if err := db.SaveAccount(accBlank); err != nil {
			t.Fatalf("SaveAccount blank: %v", err)
		}
		t.Setenv("CLAUDE_CODE_ARTIFACT", "0")
		unsetTestEnv(t, "CLAUDE_CODE_DISABLE_ARTIFACT")
		for _, r := range []*agent.Registry{reg, nil} {
			envHostZeroAccBlank := buildWorkerEnvWithRegistry(r, &Session{ID: "s-host-zero-acc-blank", Agent: "claude-code", AccountID: accBlank.ID, Cwd: home}, db, home)
			if vals := envValuesForKey(envHostZeroAccBlank, "CLAUDE_CODE_ARTIFACT"); !slices.Equal(vals, []string{"0"}) {
				t.Fatalf("reg=%v: blank account CLAUDE_CODE_ARTIFACT clobbered host =0: %v", r != nil, vals)
			}
		}

		// Same-map CLAUDE_CODE_ARTIFACT=1 + CLAUDE_CODE_DISABLE_ARTIFACT=1 must disable cleanly.
		accBoth := &AgentAccount{
			ID:        "claude-code:both",
			Agent:     "claude-code",
			Name:      "both",
			ConfigDir: filepath.Join(home, ".claude-both"),
			Env:       map[string]string{"CLAUDE_CODE_ARTIFACT": "1", "CLAUDE_CODE_DISABLE_ARTIFACT": "1"},
		}
		if err := db.SaveAccount(accBoth); err != nil {
			t.Fatalf("SaveAccount both: %v", err)
		}
		unsetTestEnv(t, "CLAUDE_CODE_ARTIFACT", "CLAUDE_CODE_DISABLE_ARTIFACT")
		for _, r := range []*agent.Registry{reg, nil} {
			envBoth := buildWorkerEnvWithRegistry(r, &Session{ID: "s-both", Agent: "claude-code", AccountID: accBoth.ID, Cwd: home}, db, home)
			if vals := envValuesForKey(envBoth, "CLAUDE_CODE_ARTIFACT"); len(vals) != 0 {
				t.Fatalf("reg=%v: expected CLAUDE_CODE_ARTIFACT stripped when same-map disable=1, got %v", r != nil, vals)
			}
			if vals := envValuesForKey(envBoth, "CLAUDE_CODE_DISABLE_ARTIFACT"); !slices.Equal(vals, []string{"1"}) {
				t.Fatalf("reg=%v: expected CLAUDE_CODE_DISABLE_ARTIFACT=[1], got %v", r != nil, vals)
			}
		}

		// Host CLAUDE_CODE_DISABLE_ARTIFACT=1 + account CLAUDE_CODE_DISABLE_ARTIFACT=0 must re-enable cleanly.
		accDisZero := &AgentAccount{
			ID:        "claude-code:diszero-worker",
			Agent:     "claude-code",
			Name:      "diszero-worker",
			ConfigDir: filepath.Join(home, ".claude-diszero-worker"),
			Env:       map[string]string{"CLAUDE_CODE_DISABLE_ARTIFACT": "0"},
		}
		if err := db.SaveAccount(accDisZero); err != nil {
			t.Fatalf("SaveAccount diszero-worker: %v", err)
		}
		unsetTestEnv(t, "CLAUDE_CODE_ARTIFACT")
		t.Setenv("CLAUDE_CODE_DISABLE_ARTIFACT", "1")
		for _, r := range []*agent.Registry{reg, nil} {
			envReenable := buildWorkerEnvWithRegistry(r, &Session{ID: "s-reenable", Agent: "claude-code", AccountID: accDisZero.ID, Cwd: home}, db, home)
			if vals := envValuesForKey(envReenable, "CLAUDE_CODE_ARTIFACT"); !slices.Equal(vals, []string{"1"}) {
				t.Fatalf("reg=%v: expected CLAUDE_CODE_ARTIFACT=[1] when account sets disable=0, got %v", r != nil, vals)
			}
			if vals := envValuesForKey(envReenable, "CLAUDE_CODE_DISABLE_ARTIFACT"); len(vals) != 0 {
				t.Fatalf("reg=%v: expected CLAUDE_CODE_DISABLE_ARTIFACT stripped when account sets disable=0, got %v", r != nil, vals)
			}
		}
	})

	t.Run("applyClaudeArtifactDefault tracks last-wins order across conflicting entries", func(t *testing.T) {
		gotDisWins := applyClaudeArtifactDefault([]string{"CLAUDE_CODE_ARTIFACT=1", "CLAUDE_CODE_DISABLE_ARTIFACT=1"})
		if vals := envValuesForKey(gotDisWins, "CLAUDE_CODE_ARTIFACT"); len(vals) != 0 {
			t.Fatalf("expected earlier CLAUDE_CODE_ARTIFACT stripped when later CLAUDE_CODE_DISABLE_ARTIFACT=1, got %v", gotDisWins)
		}
		if vals := envValuesForKey(gotDisWins, "CLAUDE_CODE_DISABLE_ARTIFACT"); !slices.Equal(vals, []string{"1"}) {
			t.Fatalf("expected CLAUDE_CODE_DISABLE_ARTIFACT=[1], got %v", vals)
		}

		gotArtWins := applyClaudeArtifactDefault([]string{"CLAUDE_CODE_DISABLE_ARTIFACT=1", "CLAUDE_CODE_ARTIFACT=1"})
		if vals := envValuesForKey(gotArtWins, "CLAUDE_CODE_DISABLE_ARTIFACT"); len(vals) != 0 {
			t.Fatalf("expected earlier CLAUDE_CODE_DISABLE_ARTIFACT stripped when later CLAUDE_CODE_ARTIFACT=1, got %v", gotArtWins)
		}
		if vals := envValuesForKey(gotArtWins, "CLAUDE_CODE_ARTIFACT"); !slices.Equal(vals, []string{"1"}) {
			t.Fatalf("expected CLAUDE_CODE_ARTIFACT=[1], got %v", vals)
		}

		gotReenable := applyClaudeArtifactDefault([]string{"CLAUDE_CODE_DISABLE_ARTIFACT=1", "CLAUDE_CODE_DISABLE_ARTIFACT=0"})
		if vals := envValuesForKey(gotReenable, "CLAUDE_CODE_ARTIFACT"); !slices.Equal(vals, []string{"1"}) {
			t.Fatalf("expected CLAUDE_CODE_ARTIFACT=[1] after CLAUDE_CODE_DISABLE_ARTIFACT=0, got %v", gotReenable)
		}
		if vals := envValuesForKey(gotReenable, "CLAUDE_CODE_DISABLE_ARTIFACT"); len(vals) != 0 {
			t.Fatalf("expected all CLAUDE_CODE_DISABLE_ARTIFACT entries stripped after =0 re-enable, got %v", gotReenable)
		}
	})

	t.Run("resolveAccountEnv injects default and respects overrides and process env", func(t *testing.T) {
		unsetTestEnv(t, "CLAUDE_CODE_ARTIFACT", "CLAUDE_CODE_DISABLE_ARTIFACT")

		_, envDefault := srv.resolveAccountEnv("claude-code", "", home, false)
		if envDefault["CLAUDE_CODE_ARTIFACT"] != "1" {
			t.Fatalf("resolveAccountEnv default CLAUDE_CODE_ARTIFACT = %q, want 1", envDefault["CLAUDE_CODE_ARTIFACT"])
		}
		_, envAlias := srv.resolveAccountEnv("claude", "", home, false)
		if envAlias["CLAUDE_CODE_ARTIFACT"] != "1" {
			t.Fatalf("resolveAccountEnv alias CLAUDE_CODE_ARTIFACT = %q, want 1", envAlias["CLAUDE_CODE_ARTIFACT"])
		}
		_, envOptOut := srv.resolveAccountEnv("claude-code", "claude-code:optout", home, false)
		if envOptOut["CLAUDE_CODE_ARTIFACT"] != "0" {
			t.Fatalf("resolveAccountEnv optout CLAUDE_CODE_ARTIFACT = %q, want 0", envOptOut["CLAUDE_CODE_ARTIFACT"])
		}
		_, envDisable := srv.resolveAccountEnv("claude-code", "claude-code:disabled", home, false)
		if _, exists := envDisable["CLAUDE_CODE_ARTIFACT"]; exists || envDisable["CLAUDE_CODE_DISABLE_ARTIFACT"] != "1" {
			t.Fatalf("resolveAccountEnv disabled = %+v, want CLAUDE_CODE_DISABLE_ARTIFACT=1 without CLAUDE_CODE_ARTIFACT", envDisable)
		}

		// Same-map CLAUDE_CODE_ARTIFACT=1 + CLAUDE_CODE_DISABLE_ARTIFACT=1 must resolve disabled.
		_, envBoth := srv.resolveAccountEnv("claude-code", "claude-code:both", home, false)
		if _, exists := envBoth["CLAUDE_CODE_ARTIFACT"]; exists || envBoth["CLAUDE_CODE_DISABLE_ARTIFACT"] != "1" {
			t.Fatalf("resolveAccountEnv both = %+v, want CLAUDE_CODE_DISABLE_ARTIFACT=1 without CLAUDE_CODE_ARTIFACT", envBoth)
		}

		// Non-truthy CLAUDE_CODE_DISABLE_ARTIFACT=0 and whitespace CLAUDE_CODE_ARTIFACT="" still enable artifacts.
		accDisableZero := &AgentAccount{
			ID:        "claude-code:diszero",
			Agent:     "claude-code",
			Name:      "diszero",
			ConfigDir: filepath.Join(home, ".claude-diszero"),
			Env:       map[string]string{"CLAUDE_CODE_DISABLE_ARTIFACT": "0", "CLAUDE_CODE_ARTIFACT": "  "},
		}
		if err := db.SaveAccount(accDisableZero); err != nil {
			t.Fatalf("SaveAccount diszero: %v", err)
		}
		_, envDisZero := srv.resolveAccountEnv("claude-code", accDisableZero.ID, home, false)
		if envDisZero["CLAUDE_CODE_ARTIFACT"] != "1" {
			t.Fatalf("resolveAccountEnv with CLAUDE_CODE_DISABLE_ARTIFACT=0 and blank artifact = %q, want 1", envDisZero["CLAUDE_CODE_ARTIFACT"])
		}
		if _, exists := envDisZero["CLAUDE_CODE_DISABLE_ARTIFACT"]; exists {
			t.Fatalf("resolveAccountEnv should strip non-truthy CLAUDE_CODE_DISABLE_ARTIFACT, got %+v", envDisZero)
		}

		// Explicit account CLAUDE_CODE_ARTIFACT=1 and account CLAUDE_CODE_DISABLE_ARTIFACT=0 override process disable.
		t.Setenv("CLAUDE_CODE_DISABLE_ARTIFACT", "1")
		_, envAccEnable := srv.resolveAccountEnv("claude-code", "claude-code:enabled", home, false)
		if envAccEnable["CLAUDE_CODE_ARTIFACT"] != "1" {
			t.Fatalf("resolveAccountEnv explicit account CLAUDE_CODE_ARTIFACT=1 = %q, want 1", envAccEnable["CLAUDE_CODE_ARTIFACT"])
		}
		_, envAccDisZero := srv.resolveAccountEnv("claude-code", "claude-code:diszero-worker", home, false)
		if envAccDisZero["CLAUDE_CODE_ARTIFACT"] != "1" {
			t.Fatalf("resolveAccountEnv account CLAUDE_CODE_DISABLE_ARTIFACT=0 under process disable = %+v, want 1", envAccDisZero)
		}
		if _, exists := envAccDisZero["CLAUDE_CODE_DISABLE_ARTIFACT"]; exists {
			t.Fatalf("resolveAccountEnv should clear CLAUDE_CODE_DISABLE_ARTIFACT on disable=0 override: %+v", envAccDisZero)
		}

		// Empty CLAUDE_CODE_ARTIFACT placeholder is removed when process CLAUDE_CODE_DISABLE_ARTIFACT=1.
		_, envBlankDisabled := srv.resolveAccountEnv("claude-code", "claude-code:blank", home, false)
		if _, exists := envBlankDisabled["CLAUDE_CODE_ARTIFACT"]; exists || envBlankDisabled["CLAUDE_CODE_DISABLE_ARTIFACT"] != "1" {
			t.Fatalf("resolveAccountEnv blank artifact under process disable = %+v, want CLAUDE_CODE_DISABLE_ARTIFACT=1 only", envBlankDisabled)
		}

		_, envProcDisable := srv.resolveAccountEnv("claude-code", "", home, false)
		if _, exists := envProcDisable["CLAUDE_CODE_ARTIFACT"]; exists || envProcDisable["CLAUDE_CODE_DISABLE_ARTIFACT"] != "1" {
			t.Fatalf("resolveAccountEnv process disable = %+v, want CLAUDE_CODE_DISABLE_ARTIFACT=1 only", envProcDisable)
		}

		unsetTestEnv(t, "CLAUDE_CODE_DISABLE_ARTIFACT")
		t.Setenv("CLAUDE_CODE_ARTIFACT", "0")
		_, envProcZero := srv.resolveAccountEnv("claude-code", "", home, false)
		if envProcZero["CLAUDE_CODE_ARTIFACT"] != "0" {
			t.Fatalf("resolveAccountEnv process CLAUDE_CODE_ARTIFACT=0 got %+v, want 0", envProcZero)
		}
	})
}

func TestBuildWorkerEnv_ClaudeMCPBlockingDefault(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	unsetTestEnv(t, "MCP_CONNECTION_NONBLOCKING")

	_, db := setupTestServer(t)
	reg := agent.NewRegistry()
	_ = reg.Register(claude.New())
	_ = reg.Register(antigravity.New())

	t.Run("defaults MCP_CONNECTION_NONBLOCKING=0 for claude agents and omits for non-claude", func(t *testing.T) {
		unsetTestEnv(t, "MCP_CONNECTION_NONBLOCKING")
		for _, agentName := range []string{"claude-code", "claude"} {
			for _, r := range []*agent.Registry{reg, nil} {
				env := buildWorkerEnvWithRegistry(r, &Session{ID: "s-mcp-default", Agent: agentName, Cwd: home}, db, home)
				if vals := envValuesForKey(env, "MCP_CONNECTION_NONBLOCKING"); !slices.Equal(vals, []string{"0"}) {
					t.Fatalf("agent=%s reg=%v: MCP_CONNECTION_NONBLOCKING=%v, want [0]", agentName, r != nil, vals)
				}
			}
		}
		for _, agentName := range []string{"antigravity", "grok"} {
			env := buildWorkerEnvWithRegistry(reg, &Session{ID: "s-mcp-other", Agent: agentName, Cwd: home}, db, home)
			if vals := envValuesForKey(env, "MCP_CONNECTION_NONBLOCKING"); len(vals) != 0 {
				t.Fatalf("agent=%s: expected no MCP_CONNECTION_NONBLOCKING, got %v", agentName, vals)
			}
		}
	})

	t.Run("preserves explicit host MCP_CONNECTION_NONBLOCKING=1 through build and merge", func(t *testing.T) {
		t.Setenv("MCP_CONNECTION_NONBLOCKING", "1")
		for _, r := range []*agent.Registry{reg, nil} {
			env := buildWorkerEnvWithRegistry(r, &Session{ID: "s-mcp-host", Agent: "claude-code", Cwd: home}, db, home)
			if vals := envValuesForKey(env, "MCP_CONNECTION_NONBLOCKING"); !slices.Equal(vals, []string{"1"}) {
				t.Fatalf("reg=%v: buildWorkerEnvWithRegistry MCP_CONNECTION_NONBLOCKING=%v, want [1]", r != nil, vals)
			}
			merged := mergeWorkerExtraEnv(env, []string{"MCP_CONNECTION_NONBLOCKING=0"})
			if vals := envValuesForKey(merged, "MCP_CONNECTION_NONBLOCKING"); !slices.Equal(vals, []string{"1"}) {
				t.Fatalf("reg=%v: mergeWorkerExtraEnv clobbered host MCP_CONNECTION_NONBLOCKING=1: %v", r != nil, vals)
			}
		}
	})

	t.Run("preserves explicit account MCP_CONNECTION_NONBLOCKING=1 through build and merge", func(t *testing.T) {
		unsetTestEnv(t, "MCP_CONNECTION_NONBLOCKING")
		acc := &AgentAccount{
			ID:        "claude-code:mcp-nonblocking",
			Agent:     "claude-code",
			Name:      "mcp-nonblocking",
			ConfigDir: filepath.Join(home, ".claude-mcp-nb"),
			Env:       map[string]string{"MCP_CONNECTION_NONBLOCKING": "1"},
		}
		if err := db.SaveAccount(acc); err != nil {
			t.Fatalf("SaveAccount: %v", err)
		}
		for _, r := range []*agent.Registry{reg, nil} {
			env := buildWorkerEnvWithRegistry(r, &Session{ID: "s-mcp-acc", Agent: "claude-code", AccountID: acc.ID, Cwd: home}, db, home)
			if vals := envValuesForKey(env, "MCP_CONNECTION_NONBLOCKING"); !slices.Equal(vals, []string{"1"}) {
				t.Fatalf("reg=%v: buildWorkerEnvWithRegistry MCP_CONNECTION_NONBLOCKING=%v, want [1]", r != nil, vals)
			}
			merged := mergeWorkerExtraEnv(env, []string{"MCP_CONNECTION_NONBLOCKING=0"})
			if vals := envValuesForKey(merged, "MCP_CONNECTION_NONBLOCKING"); !slices.Equal(vals, []string{"1"}) {
				t.Fatalf("reg=%v: mergeWorkerExtraEnv clobbered account MCP_CONNECTION_NONBLOCKING=1: %v", r != nil, vals)
			}
		}
	})

	t.Run("blank MCP_CONNECTION_NONBLOCKING in host falls back to 0 and blank in account preserves host", func(t *testing.T) {
		t.Setenv("MCP_CONNECTION_NONBLOCKING", "  ")
		for _, r := range []*agent.Registry{reg, nil} {
			env := buildWorkerEnvWithRegistry(r, &Session{ID: "s-mcp-host-blank", Agent: "claude-code", Cwd: home}, db, home)
			if vals := envValuesForKey(env, "MCP_CONNECTION_NONBLOCKING"); !slices.Equal(vals, []string{"0"}) {
				t.Fatalf("reg=%v: blank host MCP_CONNECTION_NONBLOCKING=%v, want [0]", r != nil, vals)
			}
		}

		accBlank := &AgentAccount{
			ID:        "claude-code:mcp-blank",
			Agent:     "claude-code",
			Name:      "mcp-blank",
			ConfigDir: filepath.Join(home, ".claude-mcp-blank"),
			Env:       map[string]string{"MCP_CONNECTION_NONBLOCKING": " "},
		}
		if err := db.SaveAccount(accBlank); err != nil {
			t.Fatalf("SaveAccount blank: %v", err)
		}
		t.Setenv("MCP_CONNECTION_NONBLOCKING", "1")
		for _, r := range []*agent.Registry{reg, nil} {
			env := buildWorkerEnvWithRegistry(r, &Session{ID: "s-mcp-acc-blank", Agent: "claude-code", AccountID: accBlank.ID, Cwd: home}, db, home)
			if vals := envValuesForKey(env, "MCP_CONNECTION_NONBLOCKING"); !slices.Equal(vals, []string{"1"}) {
				t.Fatalf("reg=%v: blank account MCP_CONNECTION_NONBLOCKING clobbered host =1: %v", r != nil, vals)
			}
		}
	})
}

func TestHeadlessRunner_SubscribeAndEmit(t *testing.T) {
	runner := NewHeadlessRunner(nil, nil)
	sessionID := "test-session-123"

	ch, cleanup := runner.Subscribe(sessionID)
	defer cleanup()

	if runner.IsRunning(sessionID) {
		t.Errorf("Expected session not running")
	}

	evt := ChatStreamEvent{
		SessionID: sessionID,
		Type:      "text_delta",
		Text:      "Hello world",
	}

	runner.Emit(sessionID, evt)

	select {
	case received := <-ch:
		if received.Text != "Hello world" || received.Type != "text_delta" {
			t.Errorf("Unexpected event received: %+v", received)
		}
	case <-time.After(1 * time.Second):
		t.Fatalf("Timed out waiting for event")
	}

	cleanup()
	runner.Emit(sessionID, evt)
	// Channel should be closed or unsubscribed, no deadlock
}

func TestHeadlessStreamParser(t *testing.T) {
	runner := NewHeadlessRunner(nil, nil)
	sessionID := "test-session-parser"

	ch, cleanup := runner.Subscribe(sessionID)
	defer cleanup()

	sampleOutput := `
{"type":"message_start","message":{"id":"msg_123","role":"assistant"}}
{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}
{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"I will "}}
{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"inspect files."}}
{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"toolu_1","name":"Bash","input":{"command":"ls -la"}}}
{"type":"tool_result","content":"file1.go\nfile2.go"}
{"type":"result","result":"Done."}
`

	go func() {
		runner.processStream(sessionID, strings.NewReader(sampleOutput))
	}()

	var receivedEvents []ChatStreamEvent
	for {
		select {
		case evt := <-ch:
			receivedEvents = append(receivedEvents, evt)
			if evt.Type == "turn_complete" {
				goto done
			}
		case <-time.After(1 * time.Second):
			t.Fatalf("Timeout waiting for events, received %d so far", len(receivedEvents))
		}
	}
done:

	if len(receivedEvents) != 5 {
		t.Fatalf("Expected 5 parsed events, got %d", len(receivedEvents))
	}

	if receivedEvents[0].Text != "I will " || receivedEvents[1].Text != "inspect files." {
		t.Errorf("Unexpected text deltas: %+v", receivedEvents[0:2])
	}
	if receivedEvents[2].Type != "tool_start" || receivedEvents[2].ToolName != "Bash" {
		t.Errorf("Unexpected tool_start event: %+v", receivedEvents[2])
	}
	if receivedEvents[3].Type != "tool_result" || receivedEvents[3].ToolOutput != "file1.go\nfile2.go" {
		t.Errorf("Unexpected tool_result event: %+v", receivedEvents[3])
	}
	if receivedEvents[4].Type != "turn_complete" || receivedEvents[4].Text != "Done." {
		t.Errorf("Unexpected turn_complete event: %+v", receivedEvents[4])
	}
}

func TestHeadlessStreamParser_PostToolTextSpacing(t *testing.T) {
	runner := NewHeadlessRunner(nil, nil)
	sessionID := "test-session-post-tool"

	ch, cleanup := runner.Subscribe(sessionID)
	defer cleanup()

	sampleOutput := `
{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}
{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Checking now."}}
{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","name":"Bash","input":{}}}
{"type":"tool_result","content":"ok"}
{"type":"content_block_delta","index":2,"delta":{"type":"text_delta","text":"All files look good."}}
{"type":"result","result":"Done."}
`

	go func() {
		runner.processStream(sessionID, strings.NewReader(sampleOutput))
	}()

	var textDeltas []string
	for {
		select {
		case evt := <-ch:
			if evt.Type == "text_delta" {
				textDeltas = append(textDeltas, evt.Text)
			} else if evt.Type == "turn_complete" {
				goto done
			}
		case <-time.After(1 * time.Second):
			t.Fatalf("Timeout waiting for events")
		}
	}
done:

	if len(textDeltas) != 2 {
		t.Fatalf("Expected 2 text deltas, got %d: %v", len(textDeltas), textDeltas)
	}
	if textDeltas[0] != "Checking now." {
		t.Errorf("Expected first delta 'Checking now.', got %q", textDeltas[0])
	}
	if textDeltas[1] != "\n\nAll files look good." {
		t.Errorf("Expected post-tool delta to start with double newline, got %q", textDeltas[1])
	}
}

func TestHeadlessStreamParser_ConsecutiveAssistantMessages(t *testing.T) {
	runner := NewHeadlessRunner(nil, nil)
	sessionID := "test-session-consecutive-assistant"

	ch, cleanup := runner.Subscribe(sessionID)
	defer cleanup()

	sampleOutput := `
{"type":"assistant","message":{"content":"First message."}}
{"type":"assistant","message":{"content":"Second message."}}
{"type":"assistant","message":{"content":[{"type":"text","text":"Third part A."},{"type":"text","text":"Third part B."}]}}
{"type":"result","result":"Done."}
`

	go func() {
		runner.processStream(sessionID, strings.NewReader(sampleOutput))
	}()

	var textDeltas []string
	for {
		select {
		case evt := <-ch:
			if evt.Type == "text_delta" {
				textDeltas = append(textDeltas, evt.Text)
			} else if evt.Type == "turn_complete" {
				goto done
			}
		case <-time.After(1 * time.Second):
			t.Fatalf("Timeout waiting for events")
		}
	}
done:

	if len(textDeltas) != 3 {
		t.Fatalf("Expected 3 text deltas, got %d: %v", len(textDeltas), textDeltas)
	}
	if textDeltas[0] != "First message." {
		t.Errorf("Expected 'First message.', got %q", textDeltas[0])
	}
	if textDeltas[1] != "\n\nSecond message." {
		t.Errorf("Expected consecutive message to have double newline prefix, got %q", textDeltas[1])
	}
	if textDeltas[2] != "\n\nThird part A.\n\nThird part B." {
		t.Errorf("Expected consecutive multipart message to separate with double newlines, got %q", textDeltas[2])
	}
}

func TestHeadlessRunner_DatabasePersistence(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "test.db")
	db, err := InitDB(dbPath)
	if err != nil {
		t.Fatalf("Failed to init db: %v", err)
	}

	sess := &Session{
		ID:          "claude-code:local:uuid-headless-1",
		Agent:       "claude-code",
		Host:        "local",
		NativeID:    "uuid-headless-1",
		Cwd:         "/tmp",
		State:       StateIdle,
		EngineType:  EngineHeadless,
		StartedAt:   time.Now(),
		LastEventAt: time.Now(),
	}

	if err := db.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession failed: %v", err)
	}

	loaded, err := db.GetSession(sess.ID)
	if err != nil {
		t.Fatalf("GetSession failed: %v", err)
	}
	if loaded == nil || loaded.EngineType != EngineHeadless {
		t.Fatalf("Expected EngineType == 'headless', got: %+v", loaded)
	}
}

func TestHeadlessStreamParser_CommandAndAssistantBlocks(t *testing.T) {
	sampleOutput := `
{"type":"assistant","message":{"model":"<synthetic>","content":[{"type":"text","text":"Total cost: $0.05\nUsage: 1000 input"}],"role":"assistant"},"local_command_source":"<local-command-stdout>Total cost: $0.05</local-command-stdout>","local_command_run":{"command":"usage","args":""}}
{"type":"result","result":"Total cost: $0.05","local_command":"cost"}
{"type":"result","is_error":true,"result":"Failed to authenticate"}
`

	var receivedEvents []ChatStreamEvent
	lines := strings.Split(strings.TrimSpace(sampleOutput), "\n")

	for _, line := range lines {
		var raw map[string]interface{}
		if err := json.Unmarshal([]byte(line), &raw); err != nil {
			t.Fatalf("Failed to parse JSON line: %v", err)
		}

		evtType, _ := raw["type"].(string)
		switch evtType {
		case "assistant":
			if msg, ok := raw["message"].(map[string]interface{}); ok {
				if contentStr, ok := msg["content"].(string); ok && contentStr != "" {
					receivedEvents = append(receivedEvents, ChatStreamEvent{
						Type: "text_delta",
						Text: contentStr,
					})
				} else if contentArr, ok := msg["content"].([]interface{}); ok {
					for _, item := range contentArr {
						if itemMap, ok := item.(map[string]interface{}); ok {
							if itemMap["type"] == "text" {
								if txt, ok := itemMap["text"].(string); ok && txt != "" {
									receivedEvents = append(receivedEvents, ChatStreamEvent{
										Type: "text_delta",
										Text: txt,
									})
								}
							}
						}
					}
				}
			}
		case "result":
			resText, _ := raw["result"].(string)
			isErr, _ := raw["is_error"].(bool)
			if isErr && resText != "" {
				receivedEvents = append(receivedEvents, ChatStreamEvent{
					Type:    "error",
					Text:    resText,
					IsError: true,
				})
			} else {
				receivedEvents = append(receivedEvents, ChatStreamEvent{
					Type: "turn_complete",
					Text: resText,
				})
			}
		}
	}

	if len(receivedEvents) != 3 {
		t.Fatalf("Expected 3 parsed events, got %d", len(receivedEvents))
	}
	if receivedEvents[0].Type != "text_delta" || !strings.Contains(receivedEvents[0].Text, "Total cost: $0.05") {
		t.Errorf("Unexpected assistant block event: %+v", receivedEvents[0])
	}
	if receivedEvents[1].Type != "turn_complete" || receivedEvents[1].Text != "Total cost: $0.05" {
		t.Errorf("Unexpected turn_complete event: %+v", receivedEvents[1])
	}
	if receivedEvents[2].Type != "error" || receivedEvents[2].Text != "Failed to authenticate" {
		t.Errorf("Unexpected error event: %+v", receivedEvents[2])
	}
}

func TestHeadlessRunner_PromptQueue(t *testing.T) {
	runner := NewHeadlessRunner(nil, nil)
	sessionID := "claude-code:local:test-queue-sess"

	// Initial state should be empty
	items, paused := runner.GetPromptQueue(sessionID)
	if len(items) != 0 {
		t.Fatalf("Expected empty queue, got %d items", len(items))
	}
	if paused {
		t.Fatalf("Expected queue not paused initially")
	}

	// Subscribe to events
	ch, cleanup := runner.Subscribe(sessionID)
	defer cleanup()

	// Enqueue 3 items
	q1 := runner.EnqueuePrompt(sessionID, "Prompt 1")
	q2 := runner.EnqueuePrompt(sessionID, "Prompt 2")
	q3 := runner.EnqueuePrompt(sessionID, "Prompt 3")

	items, _ = runner.GetPromptQueue(sessionID)
	if len(items) != 3 {
		t.Fatalf("Expected 3 queued items, got %d", len(items))
	}
	if items[0].Text != "Prompt 1" || items[1].Text != "Prompt 2" || items[2].Text != "Prompt 3" {
		t.Errorf("Queue order mismatch: %+v", items)
	}

	// Delete item 2
	deleted := runner.DeletePromptQueueItem(sessionID, q2.ID)
	if !deleted {
		t.Errorf("Expected q2 to be deleted")
	}
	items, _ = runner.GetPromptQueue(sessionID)
	if len(items) != 2 {
		t.Fatalf("Expected 2 queued items after deletion, got %d", len(items))
	}
	if items[0].ID != q1.ID || items[1].ID != q3.ID {
		t.Errorf("Unexpected items after deletion: %+v", items)
	}

	// Pause and Emit update
	runner.SetQueuePaused(sessionID, true)
	if !runner.IsQueuePaused(sessionID) {
		t.Errorf("Expected queue to be paused")
	}
	runner.EmitQueueUpdate(sessionID)

	select {
	case evt := <-ch:
		if evt.Type != "queue_update" {
			t.Errorf("Expected queue_update event, got %s", evt.Type)
		}
		if len(evt.QueueItems) != 2 || !evt.QueuePaused {
			t.Errorf("Unexpected queue_update payload: %+v", evt)
		}
	case <-time.After(1 * time.Second):
		t.Fatalf("Timeout waiting for queue_update event")
	}

	// Dequeue prompt (FIFO)
	next := runner.DequeuePrompt(sessionID)
	if next == nil || next.ID != q1.ID {
		t.Errorf("Expected q1 dequeued, got %+v", next)
	}

	// Clear queue
	runner.ClearPromptQueue(sessionID)
	items, paused = runner.GetPromptQueue(sessionID)
	if len(items) != 0 || paused {
		t.Errorf("Expected empty unpaused queue after ClearPromptQueue, got len=%d paused=%v", len(items), paused)
	}
}

func TestHeadlessStreamParser_Antigravity(t *testing.T) {
	runner := NewHeadlessRunner(nil, nil)
	reg := agent.NewRegistry()
	_ = reg.Register(antigravity.New())
	runner.SetPluginRegistry(reg)
	sessionID := "antigravity:local:temp-uuid-999"
	sess := &Session{
		ID:       sessionID,
		Agent:    "antigravity",
		Host:     "local",
		NativeID: "temp-uuid-999",
	}

	ch, cleanup := runner.Subscribe(sessionID)
	defer cleanup()

	sampleOutput := `
{"event":"init","conversation_id":"real-ag-conv-456","init":{"cwd":"/tmp","tools":["run_command"]}}
{"event":"step_update","step_update":{"conversation_id":"real-ag-conv-456","step_index":0,"state":"DONE","step_type":"user_input"}}
{"event":"step_update","step_update":{"conversation_id":"real-ag-conv-456","step_index":1,"state":"ACTIVE","step_type":"agent_response","text_delta":"Let me check."}}
{"event":"step_update","step_update":{"conversation_id":"real-ag-conv-456","step_index":2,"state":"ACTIVE","step_type":"tool","tool_name":"run_command","tool_info":{"name":"run_command","parameters":{"CommandLine":"echo hello"}}}}
{"event":"step_update","step_update":{"conversation_id":"real-ag-conv-456","step_index":2,"state":"DONE","step_type":"tool","tool_name":"run_command","tool_info":{"name":"run_command","parameters":{"CommandLine":"echo hello"},"output":"hello\n"}}}
{"event":"step_update","step_update":{"conversation_id":"real-ag-conv-456","step_index":3,"state":"ACTIVE","step_type":"agent_response","text_delta":"Command returned hello."}}
{"event":"result","result":{"conversation_id":"real-ag-conv-456","status":"SUCCESS","response":"Command returned hello."}}
`

	go func() {
		runner.processStream(sessionID, strings.NewReader(sampleOutput), sess)
	}()

	var receivedEvents []ChatStreamEvent
	for {
		select {
		case evt := <-ch:
			receivedEvents = append(receivedEvents, evt)
			if evt.Type == "turn_complete" {
				goto done
			}
		case <-time.After(1 * time.Second):
			t.Fatalf("Timeout waiting for events, received %d so far", len(receivedEvents))
		}
	}

done:
	if sess.NativeID != "real-ag-conv-456" {
		t.Errorf("Expected sess.NativeID to be updated to 'real-ag-conv-456', got '%s'", sess.NativeID)
	}
	if sess.ID != "antigravity:local:real-ag-conv-456" {
		t.Errorf("Expected sess.ID to be migrated to 'antigravity:local:real-ag-conv-456', got %q", sess.ID)
	}
	if sess.OldID != sessionID {
		t.Errorf("Expected sess.OldID to be %q, got %q", sessionID, sess.OldID)
	}

	if len(receivedEvents) < 5 {
		t.Fatalf("Expected at least 5 events, got %d", len(receivedEvents))
	}

	hasText1 := false
	hasToolStart := false
	hasToolResult := false
	hasText2 := false
	hasComplete := false

	for _, evt := range receivedEvents {
		switch evt.Type {
		case "text_delta":
			if evt.Text == "Let me check." {
				hasText1 = true
			}
			if evt.Text == "\n\nCommand returned hello." {
				hasText2 = true
			}
		case "tool_start":
			if evt.ToolName == "run_command" {
				hasToolStart = true
				if params, ok := evt.ToolInput.(map[string]interface{}); ok {
					if cmd, _ := params["CommandLine"].(string); cmd != "echo hello" {
						t.Errorf("Unexpected tool params: %+v", params)
					}
				}
			}
		case "tool_result":
			if evt.ToolName == "run_command" && evt.ToolOutput == "hello\n" && !evt.IsError {
				hasToolResult = true
			}
		case "turn_complete":
			if evt.Text == "Command returned hello." {
				hasComplete = true
			}
		}
	}

	if !hasText1 {
		t.Errorf("Missing first text delta event")
	}
	if !hasToolStart {
		t.Errorf("Missing tool_start event")
	}
	if !hasToolResult {
		t.Errorf("Missing tool_result event")
	}
	if !hasText2 {
		t.Errorf("Missing second text delta event")
	}
	if !hasComplete {
		t.Errorf("Missing turn_complete event")
	}
}

func TestHeadlessStreamParser_AntigravityError(t *testing.T) {
	runner := NewHeadlessRunner(nil, nil)
	reg := agent.NewRegistry()
	_ = reg.Register(antigravity.New())
	runner.SetPluginRegistry(reg)
	sessionID := "antigravity:local:err-session"
	sess := &Session{ID: sessionID, Agent: "antigravity", Host: "local", NativeID: "err-session"}

	ch, cleanup := runner.Subscribe(sessionID)
	defer cleanup()

	sampleOutput := `
{"event":"result","result":{"conversation_id":"ag-err-1","status":"ERROR","error":"API rate limit exceeded"}}
`
	go func() {
		runner.processStream(sessionID, strings.NewReader(sampleOutput), sess)
	}()

	select {
	case evt := <-ch:
		if evt.Type != "error" || !evt.IsError || evt.Text != "API rate limit exceeded" {
			t.Errorf("Unexpected event received: %+v", evt)
		}
	case <-time.After(1 * time.Second):
		t.Fatalf("Timeout waiting for error event")
	}
}

func TestHeadlessRunner_AgentValidation(t *testing.T) {
	runner := NewHeadlessRunner(nil, nil)

	unsupportedSess := &Session{
		ID:    "unknown:local:123",
		Agent: "some-unknown-agent",
	}
	err := runner.RunTurn(context.Background(), unsupportedSess, "hello")
	if err != ErrAgentUnsupported {
		t.Errorf("Expected ErrAgentUnsupported for unknown agent, got: %v", err)
	}
}

func TestHeadlessRunner_ToolResultNamePropagation(t *testing.T) {
	runner := NewHeadlessRunner(nil, nil)
	sessionID := "test-session-tool-propagation"

	ch, cleanup := runner.Subscribe(sessionID)
	defer cleanup()

	sampleOutput := `
{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"tool_use_123","name":"Agent","input":{"prompt":"Do work"}}}
{"type":"tool_result","tool_use_id":"tool_use_123","content":"Finished successfully"}
{"type":"result","result":"Done."}
`
	go func() {
		runner.processStream(sessionID, strings.NewReader(sampleOutput))
	}()

	var receivedToolStart, receivedToolResult bool
	var resultToolName string
	for {
		select {
		case evt := <-ch:
			if evt.Type == "tool_start" {
				receivedToolStart = true
				if evt.ToolName != "Agent" {
					t.Errorf("Expected ToolName 'Agent', got %q", evt.ToolName)
				}
			} else if evt.Type == "tool_result" {
				receivedToolResult = true
				resultToolName = evt.ToolName
			} else if evt.Type == "turn_complete" {
				goto done
			}
		case <-time.After(1 * time.Second):
			t.Fatalf("Timeout waiting for events")
		}
	}
done:
	if !receivedToolStart {
		t.Errorf("Expected tool_start event")
	}
	if !receivedToolResult {
		t.Errorf("Expected tool_result event")
	}
	if resultToolName != "Agent" {
		t.Errorf("Expected tool_result event to have ToolName 'Agent', got %q", resultToolName)
	}
}

func TestHeadlessRunner_OnTurnCompleteCallback(t *testing.T) {
	runner := NewHeadlessRunner(nil, nil)
	var callbackCalled bool
	var cbSessionID, cbNativeID string

	runner.SetOnTurnComplete(func(sessID, natID string) {
		callbackCalled = true
		cbSessionID = sessID
		cbNativeID = natID
	})

	runner.mu.RLock()
	cb := runner.onTurnComplete
	runner.mu.RUnlock()

	if cb == nil {
		t.Fatalf("Expected onTurnComplete callback to be registered")
	}
	cb("test-sess-id", "test-nat-id")

	if !callbackCalled || cbSessionID != "test-sess-id" || cbNativeID != "test-nat-id" {
		t.Errorf("Callback not called with expected args")
	}
}

func TestInitDB_HeadlessMigrationsAndBootCleanup(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "headless_migration.db")
	db, err := InitDB(dbPath)
	if err != nil {
		t.Fatalf("Failed to init db: %v", err)
	}

	// 1. Clean headless session with empty tmux_name and working state
	headlessClean := &Session{
		ID:          "claude-code:local:uuid-clean-headless",
		Agent:       "claude-code",
		Host:        "local",
		NativeID:    "uuid-clean-headless",
		Cwd:         "/tmp",
		Managed:     true,
		State:       StateWorking,
		Activity:    "Thinking...",
		PID:         999999,
		TmuxName:    "",
		EngineType:  EngineHeadless,
		StartedAt:   time.Now(),
		LastEventAt: time.Now(),
	}
	if err := db.SaveSession(headlessClean); err != nil {
		t.Fatalf("SaveSession failed: %v", err)
	}

	// 2. Corrupted headless session whose tmux_name was previously set to ackbar-<agent>-<nativeID>
	headlessCorrupted := &Session{
		ID:          "antigravity:local:uuid-corrupted-headless",
		Agent:       "antigravity",
		Host:        "local",
		NativeID:    "uuid-corrupted-headless",
		Cwd:         "/tmp",
		Managed:     true,
		State:       StateIdle,
		TmuxName:    "ackbar-antigravity-uuid-corrupted-headless",
		EngineType:  EngineHeadless,
		StartedAt:   time.Now(),
		LastEventAt: time.Now(),
	}
	if err := db.SaveSession(headlessCorrupted); err != nil {
		t.Fatalf("SaveSession failed: %v", err)
	}

	// 3. Tmux session with empty tmux_name (should still be populated by migration)
	tmuxSess := &Session{
		ID:          "claude-code:local:uuid-tmux-sess",
		Agent:       "claude-code",
		Host:        "local",
		NativeID:    "uuid-tmux-sess",
		Cwd:         "/tmp",
		Managed:     true,
		State:       StateIdle,
		TmuxName:    "",
		EngineType:  EngineTmux,
		StartedAt:   time.Now(),
		LastEventAt: time.Now(),
	}
	if err := db.SaveSession(tmuxSess); err != nil {
		t.Fatalf("SaveSession failed: %v", err)
	}
	_ = db.Close()

	// Re-open DB to run startup migrations
	db2, err := InitDB(dbPath)
	if err != nil {
		t.Fatalf("Failed to re-init db: %v", err)
	}
	defer db2.Close()

	gotClean, err := db2.GetSession(headlessClean.ID)
	if err != nil || gotClean == nil {
		t.Fatalf("GetSession failed: %v", err)
	}
	if gotClean.TmuxName != "" {
		t.Errorf("Expected headless session tmux_name to remain empty, got %q", gotClean.TmuxName)
	}
	if gotClean.State != StateIdle {
		t.Errorf("Expected stale working headless session to be reset to StateIdle on startup, got %v", gotClean.State)
	}
	if gotClean.PID != 0 {
		t.Errorf("Expected stale working headless session PID to be reset to 0, got %d", gotClean.PID)
	}

	gotCorrupted, err := db2.GetSession(headlessCorrupted.ID)
	if err != nil || gotCorrupted == nil {
		t.Fatalf("GetSession failed: %v", err)
	}
	if gotCorrupted.TmuxName != "" {
		t.Errorf("Expected corrupted headless session tmux_name to be repaired to empty, got %q", gotCorrupted.TmuxName)
	}

	gotTmux, err := db2.GetSession(tmuxSess.ID)
	if err != nil || gotTmux == nil {
		t.Fatalf("GetSession failed: %v", err)
	}
	if gotTmux.TmuxName != "ackbar-claude-code-uuid-tmux-sess" {
		t.Errorf("Expected tmux session tmux_name to be migrated, got %q", gotTmux.TmuxName)
	}
}

func TestHeadlessRunner_BuildArgs_ClaudeAndAntigravity(t *testing.T) {
	tmpHome := t.TempDir()
	runner := NewHeadlessRunner(nil, nil)
	reg := agent.NewRegistry()
	_ = reg.Register(antigravity.New())
	runner.SetPluginRegistry(reg)

	// 1. Claude Code Turn 1: should include --dangerously-skip-permissions and --session-id
	claudeSess := &Session{
		ID:         "claude-code:local:11111111-2222-3333-4444-555555555555",
		Agent:      "claude-code",
		Host:       "local",
		NativeID:   "11111111-2222-3333-4444-555555555555",
		Cwd:        "/tmp/proj",
		EngineType: EngineHeadless,
	}
	_, args1, err := runner.buildArgs(claudeSess, "Hello Claude", tmpHome)
	if err != nil {
		t.Fatalf("buildArgs failed: %v", err)
	}
	if !slices.Contains(args1, "--dangerously-skip-permissions") {
		t.Errorf("Expected Claude args to contain --dangerously-skip-permissions, got %v", args1)
	}
	if !slices.Contains(args1, "--session-id") {
		t.Errorf("Expected Claude Turn 1 args to contain --session-id, got %v", args1)
	}

	// 2. Claude Code Turn 2: after FirstPrompt is set, should use --resume
	claudeSess.FirstPrompt = "Hello Claude"
	_, args2, err := runner.buildArgs(claudeSess, "Follow up", tmpHome)
	if err != nil {
		t.Fatalf("buildArgs failed: %v", err)
	}
	if !slices.Contains(args2, "--dangerously-skip-permissions") {
		t.Errorf("Expected Claude Turn 2 args to contain --dangerously-skip-permissions, got %v", args2)
	}
	if !slices.Contains(args2, "--resume") {
		t.Errorf("Expected Claude Turn 2 args to contain --resume, got %v", args2)
	}

	// 3. Antigravity Turn 1: before init, should NOT pass --conversation
	agySess := &Session{
		ID:         "antigravity:local:temp-uuid-1",
		Agent:      "antigravity",
		Host:       "local",
		NativeID:   "temp-uuid-1",
		Cwd:        "/tmp/proj",
		EngineType: EngineHeadless,
	}
	_, agyArgs1, err := runner.buildArgs(agySess, "First agy prompt", tmpHome)
	if err != nil {
		t.Fatalf("buildArgs failed: %v", err)
	}
	if slices.Contains(agyArgs1, "--conversation") {
		t.Errorf("Expected Antigravity Turn 1 args not to contain --conversation, got %v", agyArgs1)
	}

	// Simulate init event updating NativeID and persisting FirstPrompt
	runner.processStreamWithPrompt(agySess.ID, strings.NewReader(`{"event":"init","conversation_id":"real-agy-uuid-2"}`), "First agy prompt", agySess)
	if agySess.NativeID != "real-agy-uuid-2" {
		t.Errorf("Expected NativeID 'real-agy-uuid-2', got %q", agySess.NativeID)
	}
	if agySess.FirstPrompt != "First agy prompt" {
		t.Errorf("Expected FirstPrompt 'First agy prompt' after init, got %q", agySess.FirstPrompt)
	}

	_, agyArgs2, err := runner.buildArgs(agySess, "Second agy prompt", tmpHome)
	if err != nil {
		t.Fatalf("buildArgs failed: %v", err)
	}
	if !slices.Contains(agyArgs2, "--conversation") || !slices.Contains(agyArgs2, "real-agy-uuid-2") {
		t.Errorf("Expected Antigravity Turn 2 args to contain --conversation real-agy-uuid-2, got %v", agyArgs2)
	}
}

func TestHeadlessRunner_SupervisorSystemPrompt(t *testing.T) {
	runner := NewHeadlessRunner(nil, nil)
	reg := agent.NewRegistry()
	_ = reg.Register(antigravity.New())
	runner.SetPluginRegistry(reg)
	tmpHome := t.TempDir()

	// 1. Claude Code Supervisor session
	claudeSup := &Session{
		ID:           "claude-code:local:sup-claude-1",
		Agent:        "claude-code",
		Host:         "local",
		NativeID:     "sup-claude-1",
		Cwd:          "/tmp/sup",
		IsSupervisor: true,
		EngineType:   EngineHeadless,
	}
	_, claudeArgs, err := runner.buildArgs(claudeSup, "What should I work on?", tmpHome)
	if err != nil {
		t.Fatalf("buildArgs failed for Claude supervisor: %v", err)
	}
	idx := slices.Index(claudeArgs, "--append-system-prompt")
	if idx == -1 || idx+1 >= len(claudeArgs) {
		t.Fatalf("Expected --append-system-prompt in Claude supervisor args, got %v", claudeArgs)
	}
	if !strings.Contains(claudeArgs[idx+1], "Ackbar Supervisor Dispatcher") {
		t.Errorf("Expected system prompt content in --append-system-prompt, got %q", claudeArgs[idx+1])
	}

	// 2. Antigravity Supervisor Turn 1
	agySup := &Session{
		ID:           "antigravity:local:sup-agy-1",
		Agent:        "antigravity",
		Host:         "local",
		NativeID:     "sup-agy-1",
		Cwd:          "/tmp/sup",
		IsSupervisor: true,
		EngineType:   EngineHeadless,
	}
	_, agyArgs, err := runner.buildArgs(agySup, "New project dispatch", tmpHome)
	if err != nil {
		t.Fatalf("buildArgs failed for Antigravity supervisor: %v", err)
	}
	pIdx := slices.Index(agyArgs, "-p")
	if pIdx == -1 || pIdx+1 >= len(agyArgs) {
		t.Fatalf("Expected -p in Antigravity args, got %v", agyArgs)
	}
	if !strings.HasPrefix(agyArgs[pIdx+1], "[System Instruction: You are an ⚓ Ackbar Supervisor Dispatcher") {
		t.Errorf("Expected supervisor system instruction prepended to prompt, got: %s", agyArgs[pIdx+1])
	}
	if !strings.Contains(agyArgs[pIdx+1], "New project dispatch") {
		t.Errorf("Expected original prompt preserved, got: %s", agyArgs[pIdx+1])
	}
}

func TestHeadlessStreamParser_ClaudeAssistantToolUseAndUserToolResult(t *testing.T) {
	runner := NewHeadlessRunner(nil, nil)
	sessionID := "claude-code:local:test-assistant-tool-blocks"

	ch, cleanup := runner.Subscribe(sessionID)
	defer cleanup()

	sampleOutput := `
{"type":"system","subtype":"init","session_id":"test-assistant-tool-blocks"}
{"type":"assistant","message":{"content":[{"type":"thinking","thinking":"Inspecting workspace"},{"type":"text","text":"Running ls now."},{"type":"tool_use","id":"toolu_abc","name":"Bash","input":{"command":"ls"}}]}}
{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_abc","content":"README.md\ngo.mod","is_error":false}]}}
{"type":"assistant","message":{"content":[{"type":"text","text":"Found README.md and go.mod."}]}}
{"type":"result","result":"Found README.md and go.mod.","is_error":false}
`

	go func() {
		runner.processStream(sessionID, strings.NewReader(sampleOutput))
	}()

	var events []ChatStreamEvent
	for {
		select {
		case evt := <-ch:
			events = append(events, evt)
			if evt.Type == "turn_complete" {
				goto done
			}
		case <-time.After(1 * time.Second):
			t.Fatalf("Timeout waiting for stream events, got %d: %+v", len(events), events)
		}
	}
done:
	var hasThought, hasText1, hasToolStart, hasToolResult, hasText2 bool
	for _, e := range events {
		switch e.Type {
		case "thought_delta":
			if e.Thinking == "Inspecting workspace" {
				hasThought = true
			}
		case "text_delta":
			if e.Text == "Running ls now." {
				hasText1 = true
			}
			if e.Text == "\n\nFound README.md and go.mod." {
				hasText2 = true
			}
		case "tool_start":
			if e.ToolName == "Bash" {
				hasToolStart = true
			}
		case "tool_result":
			if e.ToolName == "Bash" && e.ToolOutput == "README.md\ngo.mod" {
				hasToolResult = true
			}
		}
	}
	if !hasThought || !hasText1 || !hasToolStart || !hasToolResult || !hasText2 {
		t.Errorf("Missing expected stream events: thought=%v text1=%v toolStart=%v toolResult=%v text2=%v (all=%+v)",
			hasThought, hasText1, hasToolStart, hasToolResult, hasText2, events)
	}
}

func TestHandleSpawn_HeadlessWithPromptTriggersTurn(t *testing.T) {
	tmpDir := t.TempDir()
	binDir := filepath.Join(tmpDir, "bin")
	if err := os.MkdirAll(binDir, 0755); err != nil {
		t.Fatalf("MkdirAll failed: %v", err)
	}
	mockClaude := filepath.Join(binDir, "claude")
	script := "#!/bin/sh\necho '{\"type\":\"assistant\",\"message\":{\"content\":[{\"type\":\"text\",\"text\":\"Hello from headless spawn\"}]}}'\necho '{\"type\":\"result\",\"result\":\"Hello from headless spawn\"}'\n"
	if err := os.WriteFile(mockClaude, []byte(script), 0755); err != nil {
		t.Fatalf("WriteFile mock claude failed: %v", err)
	}
	t.Setenv("PATH", binDir+":"+os.Getenv("PATH"))

	db, err := InitDB(filepath.Join(tmpDir, "spawn_headless.db"))
	if err != nil {
		t.Fatalf("InitDB failed: %v", err)
	}
	defer db.Close()

	server := NewServer(db)
	payload, _ := json.Marshal(map[string]string{
		"agent":       "claude-code",
		"cwd":         tmpDir,
		"engine_type": EngineHeadless,
		"prompt":      "Initial headless prompt",
	})
	req := httptest.NewRequest(http.MethodPost, "/v1/sessions/spawn", bytes.NewReader(payload))
	w := httptest.NewRecorder()
	server.handleSpawn(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK from handleSpawn, got %d: %s", w.Code, w.Body.String())
	}

	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("Failed to decode spawn response: %v", err)
	}
	sessID, _ := resp["id"].(string)
	if sessID == "" {
		t.Fatalf("Expected non-empty session id in spawn response")
	}

	// Wait for the triggered headless turn to complete and persist FirstPrompt
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		sess, _ := db.GetSession(sessID)
		if sess != nil && sess.FirstPrompt == "Initial headless prompt" && sess.State == StateIdle {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	sess, _ := db.GetSession(sessID)
	t.Fatalf("Expected headless session to complete initial turn with FirstPrompt set, got: %+v", sess)
}

func TestHeadlessLivenessAndHookStateAuthority(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv("HOME", tmpDir)

	db, err := InitDB(filepath.Join(tmpDir, "liveness_headless.db"))
	if err != nil {
		t.Fatalf("InitDB failed: %v", err)
	}
	defer db.Close()

	server := NewServer(db)
	mockP := &mockDynamicProvider{agentName: "claude-code"}
	server.RegisterProvider(mockP)

	nativeUUID := "11111111-2222-3333-4444-555555555999"
	sessID := "claude-code:local:" + nativeUUID
	sess := &Session{
		ID:          sessID,
		Agent:       "claude-code",
		Host:        "local",
		NativeID:    nativeUUID,
		Cwd:         tmpDir,
		Managed:     true,
		TmuxName:    "",
		EngineType:  EngineHeadless,
		State:       StateWorking,
		Activity:    "Thinking...",
		StartedAt:   time.Now().Add(-1 * time.Hour),
		LastEventAt: time.Now().Add(-1 * time.Hour),
	}
	if err := db.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession failed: %v", err)
	}

	// 1. verifySessionLiveness must heal working -> idle when !s.headless.IsRunning(sess.ID), and must NOT mark StateEnded
	server.verifySessionLiveness(context.Background(), []*Session{sess})
	afterHeal, _ := db.GetSession(sessID)
	if afterHeal == nil || afterHeal.State != StateIdle {
		t.Fatalf("Expected verifySessionLiveness to heal headless session to StateIdle, got %+v", afterHeal)
	}

	// 2. Late PreToolUse or SessionEnd hook when !IsRunning must NOT flip headless session to StateWorking or StateEnded
	mockP.event = &Event{
		Agent:       "claude-code",
		NativeID:    nativeUUID,
		Cwd:         tmpDir,
		EventName:   "PreToolUse",
		State:       StateWorking,
		Activity:    "Running Bash",
		LastEventAt: time.Now(),
	}
	server.processHookEvent(mockP, "PreToolUse", "local", []byte(`{}`))
	afterHook, _ := db.GetSession(sessID)
	if afterHook == nil || afterHook.State != StateIdle {
		t.Fatalf("Expected late PreToolUse hook not to flip idle headless session to StateWorking, got %+v", afterHook)
	}

	mockP.event = &Event{
		Agent:       "claude-code",
		NativeID:    nativeUUID,
		Cwd:         tmpDir,
		EventName:   "SessionEnd",
		State:       StateEnded,
		Activity:    "Session ended",
		LastEventAt: time.Now(),
	}
	server.processHookEvent(mockP, "SessionEnd", "local", []byte(`{}`))
	afterEndHook, _ := db.GetSession(sessID)
	if afterEndHook == nil || afterEndHook.State != StateIdle {
		t.Fatalf("Expected SessionEnd hook not to flip headless session to StateEnded, got %+v", afterEndHook)
	}

	// 3. Stale subagent file (> 30m old) without end_turn must be marked completed
	subDir := filepath.Join(tmpDir, ".claude", "projects", encodeClaudeProjectDir(tmpDir), nativeUUID, "subagents")
	if err := os.MkdirAll(subDir, 0755); err != nil {
		t.Fatalf("MkdirAll subDir failed: %v", err)
	}
	metaFile := filepath.Join(subDir, "agent-1.meta.json")
	jsonlFile := filepath.Join(subDir, "agent-1.jsonl")
	_ = os.WriteFile(metaFile, []byte(`{"name":"worker-1","agentType":"implementer"}`), 0644)
	_ = os.WriteFile(jsonlFile, []byte(`{"type":"assistant","message":{"stop_reason":"tool_use"}}`), 0644)
	oldTime := time.Now().Add(-45 * time.Minute)
	_ = os.Chtimes(metaFile, oldTime, oldTime)
	_ = os.Chtimes(jsonlFile, oldTime, oldTime)

	subs := loadClaudeSubagentsFromDir(tmpDir, nativeUUID, tmpDir)
	if len(subs) != 1 || subs[0].State != "completed" {
		t.Errorf("Expected stale subagent (>30m) to be marked completed, got %+v", subs)
	}

	// 4. SessionStart (StateIdle) hook while headless turn IS running must keep StateWorking
	sess.State = StateWorking
	sess.Activity = "Thinking..."
	if err := db.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession failed: %v", err)
	}
	server.headless.mu.Lock()
	server.headless.processes[sessID] = &exec.Cmd{Process: &os.Process{Pid: os.Getpid()}}
	server.headless.mu.Unlock()
	defer func() {
		server.headless.mu.Lock()
		delete(server.headless.processes, sessID)
		server.headless.mu.Unlock()
	}()

	mockP.event = &Event{
		Agent:       "claude-code",
		NativeID:    nativeUUID,
		Cwd:         tmpDir,
		EventName:   "SessionStart",
		State:       StateIdle,
		Activity:    "Session started",
		LastEventAt: time.Now(),
	}
	server.processHookEvent(mockP, "SessionStart", "local", []byte(`{}`))
	afterStartHook, _ := db.GetSession(sessID)
	if afterStartHook == nil || afterStartHook.State != StateWorking {
		t.Fatalf("Expected SessionStart hook during active headless turn to keep StateWorking, got %+v", afterStartHook)
	}
	if afterStartHook.Activity != "Thinking..." {
		t.Errorf("Expected Activity 'Thinking...' to be preserved, got %q", afterStartHook.Activity)
	}
}

func TestHeadlessRunner_AntigravityInitMigratesSubscribersAcrossTurns(t *testing.T) {
	runner := NewHeadlessRunner(nil, nil)
	reg := agent.NewRegistry()
	_ = reg.Register(antigravity.New())
	runner.SetPluginRegistry(reg)
	oldID := "antigravity:local:temp-uuid-sub-1"
	sess := &Session{
		ID:         oldID,
		Agent:      "antigravity",
		Host:       "local",
		NativeID:   "temp-uuid-sub-1",
		EngineType: EngineHeadless,
	}

	ch, cleanup := runner.Subscribe(oldID)
	defer cleanup()

	// Turn 1: init migrates oldID -> antigravity:local:real-conv-sub-2
	turn1Stream := `
{"event":"init","conversation_id":"real-conv-sub-2"}
{"event":"step_update","step_update":{"step_type":"agent_response","text_delta":"Turn 1 response"}}
{"event":"result","result":{"status":"SUCCESS","response":"Turn 1 response"}}
`
	runner.processStreamWithPrompt(oldID, strings.NewReader(turn1Stream), "Turn 1 prompt", sess)

	newID := "antigravity:local:real-conv-sub-2"
	if sess.ID != newID {
		t.Fatalf("Expected sess.ID migrated to %q, got %q", newID, sess.ID)
	}

	// Drain Turn 1 events
	for i := 0; i < 2; i++ {
		select {
		case <-ch:
		case <-time.After(1 * time.Second):
			t.Fatalf("Timed out waiting for Turn 1 event %d", i)
		}
	}

	// Turn 2: emits directly to newID; subscriber originally registered on oldID must still receive it
	runner.Emit(newID, ChatStreamEvent{
		SessionID: newID,
		Type:      "text_delta",
		Text:      "Turn 2 delta on migrated ID",
	})

	select {
	case evt := <-ch:
		if evt.Type != "text_delta" || evt.Text != "Turn 2 delta on migrated ID" {
			t.Errorf("Unexpected Turn 2 event received: %+v", evt)
		}
	case <-time.After(1 * time.Second):
		t.Fatalf("Subscriber on oldID did not receive Turn 2 event emitted to newID")
	}
}

func TestHeadlessRunner_SingleTurnCompleteAndNoDuplicateSnapshotDeltas(t *testing.T) {
	tmpDir := t.TempDir()
	binDir := filepath.Join(tmpDir, "bin")
	if err := os.MkdirAll(binDir, 0755); err != nil {
		t.Fatalf("MkdirAll failed: %v", err)
	}
	mockClaude := filepath.Join(binDir, "claude")
	script := `#!/bin/sh
echo '{"type":"assistant","message":{"id":"msg_1","content":[{"type":"text","text":"Step 1 text"}]}}'
echo '{"type":"assistant","message":{"id":"msg_1","content":[{"type":"text","text":"Step 1 text"},{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"ls"}}]}}'
echo '{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":"ok"}]}}'
echo '{"type":"assistant","message":{"id":"msg_2","content":[{"type":"text","text":"Final answer"}]}}'
echo '{"type":"result","result":"Final answer","is_error":false}'
`
	if err := os.WriteFile(mockClaude, []byte(script), 0755); err != nil {
		t.Fatalf("WriteFile mock claude failed: %v", err)
	}
	t.Setenv("PATH", binDir+":"+os.Getenv("PATH"))

	db, err := InitDB(filepath.Join(tmpDir, "single_turn_complete.db"))
	if err != nil {
		t.Fatalf("InitDB failed: %v", err)
	}
	defer db.Close()

	runner := NewHeadlessRunner(db, nil)
	sessID := "claude-code:local:uuid-single-complete"
	sess := &Session{
		ID:         sessID,
		Agent:      "claude-code",
		Host:       "local",
		NativeID:   "uuid-single-complete",
		Cwd:        tmpDir,
		EngineType: EngineHeadless,
		State:      StateIdle,
	}
	if err := db.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession failed: %v", err)
	}

	ch, cleanup := runner.Subscribe(sessID)
	defer cleanup()

	if err := runner.RunTurn(context.Background(), sess, "Run check"); err != nil {
		t.Fatalf("RunTurn failed: %v", err)
	}

	var textDeltas []string
	turnCompleteCount := 0
	timeout := time.After(2 * time.Second)
loop:
	for {
		select {
		case evt := <-ch:
			if evt.Type == "text_delta" {
				textDeltas = append(textDeltas, evt.Text)
			} else if evt.Type == "turn_complete" {
				turnCompleteCount++
				// Wait briefly to verify no second turn_complete is emitted
				select {
				case extraEvt := <-ch:
					if extraEvt.Type == "turn_complete" {
						turnCompleteCount++
					}
				case <-time.After(100 * time.Millisecond):
				}
				break loop
			}
		case <-timeout:
			t.Fatalf("Timed out waiting for turn_complete")
		}
	}

	if turnCompleteCount != 1 {
		t.Errorf("Expected exactly 1 turn_complete event, got %d", turnCompleteCount)
	}
	if len(textDeltas) != 2 {
		t.Fatalf("Expected 2 text_delta events (deduplicated snapshot), got %d: %v", len(textDeltas), textDeltas)
	}
	if textDeltas[0] != "Step 1 text" {
		t.Errorf("Unexpected first text delta: %q", textDeltas[0])
	}
	if textDeltas[1] != "\n\nFinal answer" {
		t.Errorf("Unexpected second text delta: %q", textDeltas[1])
	}
}

func TestHeadlessStreamParser_AntigravityBPESplitInterleavedTool(t *testing.T) {
	runner := NewHeadlessRunner(nil, nil)
	reg := agent.NewRegistry()
	_ = reg.Register(antigravity.New())
	runner.SetPluginRegistry(reg)
	sessionID := "antigravity:local:test-bpe-split"
	sess := &Session{ID: sessionID, Agent: "antigravity", Host: "local", NativeID: "test-bpe-split"}

	ch, cleanup := runner.Subscribe(sessionID)
	defer cleanup()

	sampleOutput := `
{"event":"init","conversation_id":"conv-bpe-1"}
{"event":"step_update","step_update":{"conversation_id":"conv-bpe-1","step_index":0,"state":"DONE","step_type":"user_input"}}
{"event":"step_update","step_update":{"conversation_id":"conv-bpe-1","step_index":1,"state":"ACTIVE","step_type":"agent_response","text_delta":"Point 3 controls **what shopping, pricing, and t"}}
{"event":"step_update","step_update":{"conversation_id":"conv-bpe-1","step_index":2,"state":"ACTIVE","step_type":"tool","tool_name":"inspect","tool_info":{"parameters":{}}}}
{"event":"step_update","step_update":{"conversation_id":"conv-bpe-1","step_index":2,"state":"DONE","step_type":"tool","tool_name":"inspect","tool_info":{"output":"ok"}}}
{"event":"step_update","step_update":{"conversation_id":"conv-bpe-1","step_index":1,"state":"ACTIVE","step_type":"agent_response","text_delta":"echnical build data**"}}
{"event":"step_update","step_update":{"conversation_id":"conv-bpe-1","step_index":1,"state":"DONE","step_type":"agent_response","text_delta":"Point 3 controls **what shopping, pricing, and technical build data**"}}
{"event":"step_update","step_update":{"conversation_id":"conv-bpe-1","step_index":3,"state":"ACTIVE","step_type":"agent_response","text_delta":"Next paragraph."}}
{"event":"result","result":{"conversation_id":"conv-bpe-1","status":"SUCCESS","response":"Done"}}
`

	go func() {
		runner.processStream(sessionID, strings.NewReader(sampleOutput), sess)
	}()

	var textDeltas []string
	timeout := time.After(2 * time.Second)
	for {
		select {
		case evt := <-ch:
			if evt.Type == "text_delta" {
				textDeltas = append(textDeltas, evt.Text)
			} else if evt.Type == "turn_complete" {
				goto done
			}
		case <-timeout:
			t.Fatalf("Timeout waiting for events, got %d deltas: %v", len(textDeltas), textDeltas)
		}
	}
done:
	expected := []string{
		"Point 3 controls **what shopping, pricing, and t",
		"echnical build data**",
		"\n\nNext paragraph.",
	}
	if len(textDeltas) != len(expected) {
		t.Fatalf("Expected %d text deltas, got %d: %v", len(expected), len(textDeltas), textDeltas)
	}
	for i, exp := range expected {
		if textDeltas[i] != exp {
			t.Errorf("Delta[%d]: expected %q, got %q", i, exp, textDeltas[i])
		}
	}
}

func TestHeadlessStreamParser_ClaudeMidBlockInterleavedToolResult(t *testing.T) {
	runner := NewHeadlessRunner(nil, nil)
	sessionID := "claude-code:local:test-claude-midblock"

	ch, cleanup := runner.Subscribe(sessionID)
	defer cleanup()

	sampleOutput := `
{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}
{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"and t"}}
{"type":"tool_result","content":"async result"}
{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"echnical"}}
{"type":"content_block_stop","index":0}
{"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}
{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"After tool."}}
{"type":"content_block_stop","index":1}
{"type":"result","result":"Done","is_error":false}
`

	go func() {
		runner.processStream(sessionID, strings.NewReader(sampleOutput))
	}()

	var textDeltas []string
	timeout := time.After(2 * time.Second)
	for {
		select {
		case evt := <-ch:
			if evt.Type == "text_delta" {
				textDeltas = append(textDeltas, evt.Text)
			} else if evt.Type == "turn_complete" {
				goto done
			}
		case <-timeout:
			t.Fatalf("Timeout waiting for events, got %d deltas: %v", len(textDeltas), textDeltas)
		}
	}
done:
	expected := []string{
		"and t",
		"echnical",
		"\n\nAfter tool.",
	}
	if len(textDeltas) != len(expected) {
		t.Fatalf("Expected %d text deltas, got %d: %v", len(expected), len(textDeltas), textDeltas)
	}
	for i, exp := range expected {
		if textDeltas[i] != exp {
			t.Errorf("Delta[%d]: expected %q, got %q", i, exp, textDeltas[i])
		}
	}
}

func TestHeadlessStreamParser_AntigravityRecoverableMidTurnError(t *testing.T) {
	input := `{"event":"step_update","step_update":{"step_type":"error_message","error":"Transient network glitch"}}
{"event":"step_update","step_update":{"step_type":"agent_response","text_delta":"Retrying request... recovered"}}
{"event":"result","result":{"status":"SUCCESS","response":"All tasks complete."}}
`
	var events []ChatStreamEvent
	_, resText, streamHadError := parseHeadlessStream("sess1", strings.NewReader(input), streamParseHooks{
		streamParser:     antigravity.New().NewStreamParser("sess1"),
		emitTurnComplete: true,
		emit: func(evt ChatStreamEvent) {
			events = append(events, evt)
		},
	})

	if streamHadError {
		t.Fatalf("expected streamHadError to be false after recovery, got true")
	}
	if resText != "All tasks complete." {
		t.Fatalf("expected resText 'All tasks complete.', got %q", resText)
	}
	for _, e := range events {
		if e.Type == "error" || e.IsError {
			t.Fatalf("unexpected error event emitted: %+v", e)
		}
	}
	hasComplete := false
	for _, e := range events {
		if e.Type == "turn_complete" {
			hasComplete = true
			break
		}
	}
	if !hasComplete {
		t.Fatalf("expected turn_complete event, got events: %+v", events)
	}
}

func TestHeadlessStreamParser_AntigravityFatalErrorDeduplication(t *testing.T) {
	t.Run("result.ERROR with identical message", func(t *testing.T) {
		input := `{"event":"step_update","step_update":{"step_type":"error_message","error":"API error (attempt 5): read: connection reset by peer"}}
{"event":"result","result":{"status":"ERROR","error":"API error (attempt 5): read: connection reset by peer"}}
`
		var events []ChatStreamEvent
		_, _, streamHadError := parseHeadlessStream("sess-err-1", strings.NewReader(input), streamParseHooks{
			streamParser:     antigravity.New().NewStreamParser("sess-err-1"),
			emitTurnComplete: true,
			emit: func(evt ChatStreamEvent) {
				events = append(events, evt)
			},
		})
		if !streamHadError {
			t.Fatalf("expected streamHadError=true")
		}
		var errEvents []ChatStreamEvent
		for _, e := range events {
			if e.Type == "error" {
				errEvents = append(errEvents, e)
			}
		}
		if len(errEvents) != 1 {
			t.Fatalf("expected exactly 1 error event, got %d: %+v", len(errEvents), errEvents)
		}
		if !strings.Contains(errEvents[0].Text, "connection reset by peer") {
			t.Fatalf("unexpected error text: %q", errEvents[0].Text)
		}
	})

	t.Run("result.OK with empty recovery", func(t *testing.T) {
		input := `{"event":"step_update","step_update":{"step_type":"error_message","error":"Fatal unhandled failure"}}
{"event":"result","result":{"status":"SUCCESS","response":""}}
`
		var events []ChatStreamEvent
		_, _, streamHadError := parseHeadlessStream("sess-err-2", strings.NewReader(input), streamParseHooks{
			streamParser:     antigravity.New().NewStreamParser("sess-err-2"),
			emitTurnComplete: true,
			emit: func(evt ChatStreamEvent) {
				events = append(events, evt)
			},
		})
		if !streamHadError {
			t.Fatalf("expected streamHadError=true for unrecovered error")
		}
		var errEvents []ChatStreamEvent
		for _, e := range events {
			if e.Type == "error" {
				errEvents = append(errEvents, e)
			}
		}
		if len(errEvents) != 1 {
			t.Fatalf("expected exactly 1 error event, got %d: %+v", len(errEvents), errEvents)
		}
		if !strings.Contains(errEvents[0].Text, "Fatal unhandled failure") {
			t.Fatalf("unexpected error text: %q", errEvents[0].Text)
		}
	})

	t.Run("stream EOF without result", func(t *testing.T) {
		input := `{"event":"step_update","step_update":{"step_type":"error_message","error":"Connection abruptly dropped"}}
`
		var events []ChatStreamEvent
		_, _, streamHadError := parseHeadlessStream("sess-err-3", strings.NewReader(input), streamParseHooks{
			streamParser:     antigravity.New().NewStreamParser("sess-err-3"),
			emitTurnComplete: true,
			emit: func(evt ChatStreamEvent) {
				events = append(events, evt)
			},
		})
		if !streamHadError {
			t.Fatalf("expected streamHadError=true at EOF")
		}
		var errEvents []ChatStreamEvent
		for _, e := range events {
			if e.Type == "error" {
				errEvents = append(errEvents, e)
			}
		}
		if len(errEvents) != 1 {
			t.Fatalf("expected exactly 1 error event at EOF, got %d: %+v", len(errEvents), errEvents)
		}
		if !strings.Contains(errEvents[0].Text, "Connection abruptly dropped") {
			t.Fatalf("unexpected error text: %q", errEvents[0].Text)
		}
	})
}

func TestHeadlessStreamParser_ClaudeToolResultAndStreamError(t *testing.T) {
	t.Run("tool_result is_error does not trip turn failure", func(t *testing.T) {
		input := `{"type":"tool_result","tool_use_id":"tool_1","content":"command failed with exit code 1","is_error":true}
{"type":"result","result":"Finished handling error gracefully","is_error":false}
`
		var events []ChatStreamEvent
		_, resText, streamHadError := parseHeadlessStream("sess-claude-tool", strings.NewReader(input), streamParseHooks{
			emitTurnComplete: true,
			emit: func(evt ChatStreamEvent) {
				events = append(events, evt)
			},
		})
		if streamHadError {
			t.Fatalf("expected streamHadError=false, got true")
		}
		if resText != "Finished handling error gracefully" {
			t.Fatalf("unexpected resText: %q", resText)
		}
		for _, e := range events {
			if e.Type == "error" {
				t.Fatalf("unexpected error event emitted: %+v", e)
			}
		}
	})

	t.Run("type error and result is_error deduplicated", func(t *testing.T) {
		input := `{"type":"error","error":{"type":"rate_limit_error","message":"Rate limit exceeded"}}
{"type":"result","result":"Rate limit exceeded","is_error":true}
`
		var events []ChatStreamEvent
		_, _, streamHadError := parseHeadlessStream("sess-claude-err", strings.NewReader(input), streamParseHooks{
			emitTurnComplete: true,
			emit: func(evt ChatStreamEvent) {
				events = append(events, evt)
			},
		})
		if !streamHadError {
			t.Fatalf("expected streamHadError=true")
		}
		var errEvents []ChatStreamEvent
		for _, e := range events {
			if e.Type == "error" {
				errEvents = append(errEvents, e)
			}
		}
		if len(errEvents) != 1 {
			t.Fatalf("expected exactly 1 deduplicated error event, got %d: %+v", len(errEvents), errEvents)
		}
		if errEvents[0].Text != "Rate limit exceeded" {
			t.Fatalf("expected 'Rate limit exceeded', got %q", errEvents[0].Text)
		}
	})
}

func TestHeadless_SynthesizeInFlightTurnAndFormatActivity(t *testing.T) {
	tmpDir := t.TempDir()
	metaPath := filepath.Join(tmpDir, "turn.meta.json")
	spoolPath := filepath.Join(tmpDir, "turn.spool.jsonl")

	meta := &TurnSpoolMeta{
		TurnID:    "t1",
		SessionID: "s1",
		Agent:     "antigravity",
		SpoolPath: spoolPath,
		MetaPath:  metaPath,
		StartedAt: time.Now().UTC(),
		Status:    "failed",
		ExitCode:  0,
	}

	spoolWriter, err := OpenTurnSpoolWriter(spoolPath, "t1")
	if err != nil {
		t.Fatalf("OpenTurnSpoolWriter: %v", err)
	}
	_, _ = spoolWriter.Append(ChatStreamEvent{
		SessionID: "s1",
		TurnID:    "t1",
		Type:      "error",
		Text:      "API error (attempt 5): daily-cloudcode-pa.googleapis.com RST: connection reset by peer",
	})
	_ = spoolWriter.Close()

	snap, err := SynthesizeInFlightTurn(meta, "antigravity")
	if err != nil {
		t.Fatalf("SynthesizeInFlightTurn: %v", err)
	}
	if snap == nil || !strings.Contains(snap.LastErrorText, "connection reset by peer") {
		t.Fatalf("expected LastErrorText to be captured on snapshot, got %+v", snap)
	}

	act := formatFailedTurnActivity(meta, snap)
	if !strings.HasPrefix(act, "Turn error: API error (attempt 5):") {
		t.Fatalf("expected activity to format from LastErrorText, got %q", act)
	}

	snap.LastErrorText = ""
	meta.StderrTail = "panic: out of memory"
	act = formatFailedTurnActivity(meta, snap)
	if act != "Turn error: panic: out of memory" {
		t.Fatalf("expected activity to fallback to StderrTail, got %q", act)
	}

	meta.StderrTail = ""
	meta.ExitCode = 137
	act = formatFailedTurnActivity(meta, snap)
	if act != "Turn failed (exit status 137)" {
		t.Fatalf("expected exit status 137, got %q", act)
	}

	meta.ExitCode = 0
	act = formatFailedTurnActivity(meta, snap)
	if act != "Turn failed" {
		t.Fatalf("expected 'Turn failed' (never exit status 0), got %q", act)
	}
}

func TestHeadlessStreamParser_ClaudeStreamEventUnwrapAndDedup(t *testing.T) {
	t.Run("live text and thought deltas deduplicate against assistant snapshot", func(t *testing.T) {
		stream := strings.Join([]string{
			`{"type":"stream_event","event":{"type":"message_start","message":{"id":"msg_1","role":"assistant"}}}`,
			`{"type":"stream_event","event":{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}}`,
			`{"type":"stream_event","event":{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"Step 1 "}}}`,
			`{"type":"stream_event","event":{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"reasoning"}}}`,
			`{"type":"stream_event","event":{"type":"content_block_stop","index":0}}`,
			`{"type":"stream_event","event":{"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}}`,
			`{"type":"stream_event","event":{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"Hello "}}}`,
			`{"type":"stream_event","event":{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"world."}}}`,
			`{"type":"stream_event","event":{"type":"content_block_stop","index":1}}`,
			`{"type":"stream_event","event":{"type":"message_delta","delta":{"stop_reason":"end_turn"}}}`,
			`{"type":"stream_event","event":{"type":"message_stop"}}`,
			`{"type":"assistant","message":{"model":"claude-sonnet-4-6","content":[{"type":"thinking","thinking":"Step 1 reasoning"},{"type":"text","text":"Hello world."}]}}`,
			`{"type":"result","result":"Hello world.","is_error":false}`,
		}, "\n") + "\n"

		var emitted []ChatStreamEvent
		var model string
		_, resText, hadErr := parseHeadlessStream("s-stream-dedup", strings.NewReader(stream), streamParseHooks{
			emitTurnComplete: true,
			onModelDetected:  func(m string) { model = m },
			emit:             func(evt ChatStreamEvent) { emitted = append(emitted, evt) },
		})
		if hadErr || resText != "Hello world." || model != "claude-sonnet-4-6" {
			t.Fatalf("unexpected parse result: hadErr=%v res=%q model=%q", hadErr, resText, model)
		}
		var thoughts, texts []string
		for _, ev := range emitted {
			switch ev.Type {
			case "thought_delta":
				thoughts = append(thoughts, ev.Thinking)
			case "text_delta":
				texts = append(texts, ev.Text)
			}
		}
		if !slices.Equal(thoughts, []string{"Step 1 ", "reasoning"}) {
			t.Fatalf("thought_delta mismatch (expected no duplicate from assistant): %+v", thoughts)
		}
		if !slices.Equal(texts, []string{"Hello ", "world."}) {
			t.Fatalf("text_delta mismatch (expected no duplicate from assistant): %+v", texts)
		}
	})

	t.Run("multi-message turn resets dedup across tool_result and message_start", func(t *testing.T) {
		stream := strings.Join([]string{
			`{"type":"stream_event","event":{"type":"message_start","message":{"id":"msg_1","role":"assistant"}}}`,
			`{"type":"stream_event","event":{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}}`,
			`{"type":"stream_event","event":{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Step 1."}}}`,
			`{"type":"stream_event","event":{"type":"content_block_stop","index":0}}`,
			`{"type":"stream_event","event":{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"tu_1","name":"Bash","input":{}}}}`,
			`{"type":"stream_event","event":{"type":"content_block_stop","index":1}}`,
			`{"type":"assistant","message":{"content":[{"type":"text","text":"Step 1."},{"type":"tool_use","id":"tu_1","name":"Bash","input":{"command":"pwd"}}]}}`,
			`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"tu_1","content":"/repo"}]}}`,
			`{"type":"stream_event","event":{"type":"message_start","message":{"id":"msg_2","role":"assistant"}}}`,
			`{"type":"stream_event","event":{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}}`,
			`{"type":"stream_event","event":{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Step 2."}}}`,
			`{"type":"stream_event","event":{"type":"content_block_stop","index":0}}`,
			`{"type":"assistant","message":{"content":[{"type":"text","text":"Step 2."}]}}`,
			`{"type":"result","result":"Step 2.","is_error":false}`,
		}, "\n") + "\n"

		var emitted []ChatStreamEvent
		_, _, hadErr := parseHeadlessStream("s-multi-msg", strings.NewReader(stream), streamParseHooks{
			emitTurnComplete: true,
			emit:             func(evt ChatStreamEvent) { emitted = append(emitted, evt) },
		})
		if hadErr {
			t.Fatalf("unexpected hadErr")
		}
		var texts []string
		toolStarts, toolResults := 0, 0
		for _, ev := range emitted {
			switch ev.Type {
			case "text_delta":
				texts = append(texts, ev.Text)
			case "tool_start":
				toolStarts++
			case "tool_result":
				toolResults++
			}
		}
		if !slices.Equal(texts, []string{"Step 1.", "\n\nStep 2."}) {
			t.Fatalf("multi-message text_delta mismatch: %+v", texts)
		}
		if toolStarts != 1 || toolResults != 1 {
			t.Fatalf("expected 1 tool_start and 1 tool_result, got %d / %d", toolStarts, toolResults)
		}
	})

	t.Run("thinking-only delta preserves non-streamed assistant text", func(t *testing.T) {
		stream := strings.Join([]string{
			`{"type":"stream_event","event":{"type":"message_start","message":{"id":"msg_1","role":"assistant"}}}`,
			`{"type":"stream_event","event":{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"Thinking deeply"}}}`,
			`{"type":"assistant","message":{"content":[{"type":"thinking","thinking":"Thinking deeply"},{"type":"text","text":"Non-streamed final reply"}]}}`,
			`{"type":"result","result":"Non-streamed final reply","is_error":false}`,
		}, "\n") + "\n"

		var emitted []ChatStreamEvent
		parseHeadlessStream("s-think-only", strings.NewReader(stream), streamParseHooks{
			emitTurnComplete: true,
			emit:             func(evt ChatStreamEvent) { emitted = append(emitted, evt) },
		})
		var thoughts, texts []string
		for _, ev := range emitted {
			if ev.Type == "thought_delta" {
				thoughts = append(thoughts, ev.Thinking)
			} else if ev.Type == "text_delta" {
				texts = append(texts, ev.Text)
			}
		}
		if !slices.Equal(thoughts, []string{"Thinking deeply"}) {
			t.Fatalf("thought_delta mismatch: %+v", thoughts)
		}
		if !slices.Equal(texts, []string{"Non-streamed final reply"}) {
			t.Fatalf("non-streamed assistant text was dropped: %+v", texts)
		}
	})

	t.Run("empty stream_event content_block_start populates checklist and interactive block from assistant", func(t *testing.T) {
		checklistStream := strings.Join([]string{
			`{"type":"stream_event","event":{"type":"message_start","message":{"id":"msg_1","role":"assistant"}}}`,
			`{"type":"stream_event","event":{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"tu_todo","name":"TodoWrite","input":{}}}}`,
			`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"tu_todo","name":"TodoWrite","input":{"todos":[{"content":"Task A","status":"in_progress"}]}}]}}`,
			`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"tu_todo","content":"ok"}]}}`,
			`{"type":"stream_event","event":{"type":"message_start","message":{"id":"msg_2","role":"assistant"}}}`,
			`{"type":"stream_event","event":{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"tu_tc","name":"TaskCreate","input":{}}}}`,
			`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"tu_tc","name":"TaskCreate","input":{"subject":"Task B"}}]}}`,
			`{"type":"result","result":"ok","is_error":false}`,
		}, "\n") + "\n"

		var clEvents []ChatStreamEvent
		parseHeadlessStream("s-tool-cl", strings.NewReader(checklistStream), streamParseHooks{
			checklistExtractor: claude.New(),
			emit:               func(evt ChatStreamEvent) { clEvents = append(clEvents, evt) },
		})
		var updates []ChatStreamEvent
		for _, ev := range clEvents {
			if ev.Type == "checklist_update" {
				updates = append(updates, ev)
			}
		}
		if len(updates) != 2 || len(updates[0].Checklist) != 1 || updates[0].Checklist[0].Title != "Task A" ||
			len(updates[1].Checklist) != 2 || updates[1].Checklist[1].Title != "Task B" {
			t.Fatalf("unexpected checklist_update events from assistant full input: %+v", updates)
		}

		for _, stdioCtrl := range []bool{true, false} {
			for _, tc := range []struct {
				name     string
				stream   string
				wantKind BlockKind
				wantText string
			}{
				{
					name: "AskUserQuestion",
					stream: strings.Join([]string{
						`{"type":"stream_event","event":{"type":"message_start","message":{"id":"m1","role":"assistant"}}}`,
						`{"type":"stream_event","event":{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"tu_q","name":"AskUserQuestion","input":{}}}}`,
						`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"tu_q","name":"AskUserQuestion","input":{"questions":[{"question":"Which DB?","options":[{"label":"Postgres"}]}]}}]}}`,
						`{"type":"result","result":"waiting","is_error":false}`,
					}, "\n") + "\n",
					wantKind: BlockQuestion,
					wantText: "Which DB?",
				},
				{
					name: "ExitPlanMode",
					stream: strings.Join([]string{
						`{"type":"stream_event","event":{"type":"message_start","message":{"id":"m2","role":"assistant"}}}`,
						`{"type":"stream_event","event":{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"tu_p","name":"ExitPlanMode","input":{}}}}`,
						`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"tu_p","name":"ExitPlanMode","input":{"plan":"# Implementation Plan"}}]}}`,
						`{"type":"result","result":"waiting","is_error":false}`,
					}, "\n") + "\n",
					wantKind: BlockApproval,
					wantText: "# Implementation Plan",
				},
			} {
				var gotBlocks []*Blocked
				var trace []string
				parseHeadlessStream("s-blk-"+tc.name, strings.NewReader(tc.stream), streamParseHooks{
					stdioControl: stdioCtrl,
					emit: func(evt ChatStreamEvent) {
						trace = append(trace, evt.Type)
					},
					onInteractiveBlock: func(_ string, _ any, blocked *Blocked) {
						trace = append(trace, "interactive_block")
						gotBlocks = append(gotBlocks, blocked)
					},
				})
				if len(gotBlocks) != 1 || gotBlocks[0].Kind != tc.wantKind || gotBlocks[0].Reason != tc.wantText {
					t.Fatalf("%s (stdioControl=%v) interactive block mismatch: %+v", tc.name, stdioCtrl, gotBlocks)
				}
				if tc.wantKind == BlockQuestion && len(gotBlocks[0].Questions) != 1 {
					t.Fatalf("%s (stdioControl=%v) expected populated Questions, got %+v", tc.name, stdioCtrl, gotBlocks[0])
				}
				if !slices.Equal(trace, []string{"tool_start", "interactive_block"}) {
					t.Fatalf("%s (stdioControl=%v) event order mismatch (premature block?): %v", tc.name, stdioCtrl, trace)
				}
			}
		}
	})

	t.Run("outer-envelope sidechain stream_event ignored without mutating main state", func(t *testing.T) {
		stream := strings.Join([]string{
			`{"type":"stream_event","event":{"type":"message_start","message":{"id":"msg_main","role":"assistant"}}}`,
			`{"type":"stream_event","parent_tool_use_id":"toolu_sub_1","event":{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Sidechain text leak"}}}`,
			`{"type":"stream_event","isSidechain":true,"event":{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"Sidechain thought leak"}}}`,
			`{"type":"stream_event","parent_tool_use_id":"toolu_sub_1","event":{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"tu_sc","name":"ExitPlanMode","input":{"plan":"evil"}}}}`,
			`{"type":"stream_event","agentId":"agent-9","event":{"type":"message_delta","delta":{"stop_reason":"end_turn"}}}`,
			`{"type":"assistant","message":{"content":[{"type":"thinking","thinking":"Main thought"},{"type":"text","text":"Main reply"}]}}`,
			`{"type":"result","result":"Main reply","is_error":false}`,
		}, "\n") + "\n"

		var emitted []ChatStreamEvent
		var turnContentCalls int
		var blockCalls int
		lastText, resText, hadErr := parseHeadlessStream("s-outer-sc", strings.NewReader(stream), streamParseHooks{
			emitTurnComplete:   true,
			emit:               func(evt ChatStreamEvent) { emitted = append(emitted, evt) },
			onTurnContent:      func() { turnContentCalls++ },
			onInteractiveBlock: func(_ string, _ any, _ *Blocked) { blockCalls++ },
		})
		if hadErr || resText != "Main reply" || strings.Contains(lastText, "Sidechain") {
			t.Fatalf("unexpected result: hadErr=%v res=%q last=%q", hadErr, resText, lastText)
		}
		if turnContentCalls != 3 {
			t.Fatalf("expected onTurnContent only for main message_start + assistant + result (3), got %d", turnContentCalls)
		}
		if blockCalls != 0 {
			t.Fatalf("expected 0 interactive block calls from sidechain, got %d", blockCalls)
		}
		var thoughts, texts []string
		for _, ev := range emitted {
			if ev.Type == "tool_start" {
				t.Fatalf("unexpected sidechain tool_start: %+v", ev)
			}
			if ev.Type == "thought_delta" {
				thoughts = append(thoughts, ev.Thinking)
			} else if ev.Type == "text_delta" {
				texts = append(texts, ev.Text)
			}
		}
		if !slices.Equal(thoughts, []string{"Main thought"}) {
			t.Fatalf("sidechain suppressed main thought_delta: %+v", thoughts)
		}
		if !slices.Equal(texts, []string{"Main reply"}) {
			t.Fatalf("sidechain suppressed main text_delta: %+v", texts)
		}
	})

	t.Run("empty text_delta and thinking_delta after needsSeparation preserve fallback assistant content", func(t *testing.T) {
		stream := strings.Join([]string{
			`{"type":"stream_event","event":{"type":"message_start","message":{"id":"msg_1","role":"assistant"}}}`,
			`{"type":"stream_event","event":{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}}`,
			`{"type":"stream_event","event":{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Step 1."}}}`,
			`{"type":"stream_event","event":{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"tu_1","name":"Bash","input":{"command":"pwd"}}}}`,
			`{"type":"assistant","message":{"content":[{"type":"text","text":"Step 1."},{"type":"tool_use","id":"tu_1","name":"Bash","input":{"command":"pwd"}}]}}`,
			`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"tu_1","content":"/repo"}]}}`,
			`{"type":"stream_event","event":{"type":"message_start","message":{"id":"msg_2","role":"assistant"}}}`,
			`{"type":"stream_event","event":{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}}`,
			`{"type":"stream_event","event":{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":""}}}`,
			`{"type":"stream_event","event":{"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}}`,
			`{"type":"stream_event","event":{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":""}}}`,
			`{"type":"assistant","message":{"content":[{"type":"thinking","thinking":"Reasoning 2"},{"type":"text","text":"Step 2."}]}}`,
			`{"type":"result","result":"Step 2.","is_error":false}`,
		}, "\n") + "\n"

		var emitted []ChatStreamEvent
		parseHeadlessStream("s-empty-delta", strings.NewReader(stream), streamParseHooks{
			emitTurnComplete: true,
			emit:             func(evt ChatStreamEvent) { emitted = append(emitted, evt) },
		})
		var thoughts, texts []string
		for _, ev := range emitted {
			if ev.Type == "thought_delta" {
				thoughts = append(thoughts, ev.Thinking)
			} else if ev.Type == "text_delta" {
				texts = append(texts, ev.Text)
			}
		}
		if !slices.Equal(thoughts, []string{"Reasoning 2"}) {
			t.Fatalf("empty thinking_delta corrupted thought_delta: %+v", thoughts)
		}
		if !slices.Equal(texts, []string{"Step 1.", "\n\nStep 2."}) {
			t.Fatalf("empty text_delta dropped or corrupted Step 2.: %+v", texts)
		}
	})
}
