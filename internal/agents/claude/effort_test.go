package claude

import (
	"os"
	"path/filepath"
	"testing"

	"ackbar/internal/agent"
)

func TestResolveArtifactEffort_TranscriptTypes(t *testing.T) {
	p := New()
	home := t.TempDir()
	cwd := "/workspace/effort-app"
	encoded := encodeProjectDir(cwd)
	projDir := filepath.Join(home, ".claude", "projects", encoded)
	if err := os.MkdirAll(projDir, 0755); err != nil {
		t.Fatal(err)
	}

	t.Run("assistant top-level effort", func(t *testing.T) {
		id := "11111111-1111-4111-8111-111111111111"
		path := filepath.Join(projDir, id+".jsonl")
		data := `{"type":"assistant","effort":"low"}` + "\n" +
			`{"type":"assistant","effort":"XHIGH"}` + "\n"
		if err := os.WriteFile(path, []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
		got, mod := p.ResolveArtifactEffort(home, "", cwd, id)
		if got != "xhigh" || mod.IsZero() {
			t.Fatalf("got (%q, %v), want (xhigh, non-zero)", got, mod)
		}
	})

	t.Run("assistant perTurnEffort fallback", func(t *testing.T) {
		id := "22222222-2222-4222-8222-222222222222"
		path := filepath.Join(projDir, id+".jsonl")
		data := `{"type":"assistant","effort":"default","perTurnEffort":"medium"}` + "\n"
		if err := os.WriteFile(path, []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
		got, _ := p.ResolveArtifactEffort(home, "", cwd, id)
		if got != "medium" {
			t.Fatalf("got %q, want medium", got)
		}
	})

	t.Run("api-request output_config effort", func(t *testing.T) {
		id := "33333333-3333-4333-8333-333333333333"
		path := filepath.Join(projDir, id+".jsonl")
		data := `{"type":"api-request","params":{"output_config":{"effort":"high"}}}` + "\n"
		if err := os.WriteFile(path, []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
		got, _ := p.ResolveArtifactEffort(home, "", cwd, id)
		if got != "high" {
			t.Fatalf("got %q, want high", got)
		}
	})

	t.Run("invalid effort ignored", func(t *testing.T) {
		id := "44444444-4444-4444-8444-444444444444"
		path := filepath.Join(projDir, id+".jsonl")
		data := `{"type":"assistant","effort":"max"}` + "\n" +
			`{"type":"assistant","effort":"bogus-tier"}` + "\n"
		if err := os.WriteFile(path, []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
		got, _ := p.ResolveArtifactEffort(home, "", cwd, id)
		if got != "max" {
			t.Fatalf("got %q, want max", got)
		}
	})
}

func TestResolveWorkspaceEffort_PrecedenceAndModelSettings(t *testing.T) {
	p := New()
	home := t.TempDir()
	cwd := t.TempDir()
	acctCfgDir := t.TempDir()
	claudeCfgDir := t.TempDir()

	writeSettings := func(dir, name, content string) {
		t.Helper()
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}

	// Level 7: process env
	t.Setenv("CLAUDE_CODE_EFFORT_LEVEL", "minimal")
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	if got := p.ResolveWorkspaceEffort(home, cwd, nil, "claude-opus-4-6"); got != "minimal" {
		t.Fatalf("level 7 env: got %q, want minimal", got)
	}

	// Level 6: home/.claude/settings.json (env.CLAUDE_CODE_EFFORT_LEVEL < effortLevel < modelSettings)
	writeSettings(filepath.Join(home, ".claude"), "settings.json", `{
		"env": {"CLAUDE_CODE_EFFORT_LEVEL": "low"},
		"effortLevel": "medium",
		"modelSettings": {
			"claude-opus-4-6": {"effortLevel": "xhigh"}
		}
	}`)
	if got := p.ResolveWorkspaceEffort(home, cwd, nil, "claude-opus-4-6"); got != "xhigh" {
		t.Fatalf("level 6 modelSettings: got %q, want xhigh", got)
	}
	if got := p.ResolveWorkspaceEffort(home, cwd, nil, "claude-sonnet-4-6"); got != "medium" {
		t.Fatalf("level 6 top-level effortLevel: got %q, want medium", got)
	}

	// Level 5: CLAUDE_CONFIG_DIR/settings.json
	t.Setenv("CLAUDE_CONFIG_DIR", claudeCfgDir)
	writeSettings(claudeCfgDir, "settings.json", `{"env":{"CLAUDE_CODE_EFFORT_LEVEL":"low"}}`)
	if got := p.ResolveWorkspaceEffort(home, cwd, nil, "claude-opus-4-6"); got != "low" {
		t.Fatalf("level 5 CLAUDE_CONFIG_DIR: got %q, want low", got)
	}

	// Level 4: acct.ConfigDir/settings.json
	acct := &agent.AgentAccount{ConfigDir: acctCfgDir}
	writeSettings(acctCfgDir, "settings.json", `{"effortLevel":"high"}`)
	if got := p.ResolveWorkspaceEffort(home, cwd, acct, "claude-opus-4-6"); got != "high" {
		t.Fatalf("level 4 acct.ConfigDir: got %q, want high", got)
	}

	// Level 3: acct.Env["CLAUDE_CODE_EFFORT_LEVEL"]
	acct.Env = map[string]string{"CLAUDE_CODE_EFFORT_LEVEL": "max"}
	if got := p.ResolveWorkspaceEffort(home, cwd, acct, "claude-opus-4-6"); got != "max" {
		t.Fatalf("level 3 acct.Env: got %q, want max", got)
	}

	// Level 2: cwd/.claude/settings.json
	writeSettings(filepath.Join(cwd, ".claude"), "settings.json", `{"effortLevel":"low"}`)
	if got := p.ResolveWorkspaceEffort(home, cwd, acct, "claude-opus-4-6"); got != "low" {
		t.Fatalf("level 2 cwd settings.json: got %q, want low", got)
	}

	// Level 1: cwd/.claude/settings.local.json
	writeSettings(filepath.Join(cwd, ".claude"), "settings.local.json", `{"effortLevel":"medium"}`)
	if got := p.ResolveWorkspaceEffort(home, cwd, acct, "claude-opus-4-6"); got != "medium" {
		t.Fatalf("level 1 cwd settings.local.json: got %q, want medium", got)
	}
}
