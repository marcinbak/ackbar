package claude

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"ackbar/internal/agent"
)

const testUUID = "11111111-2222-4333-8444-555555555555"

func TestIdentityBrandingAndCapabilities(t *testing.T) {
	p := New()
	if p.Key() != "claude-code" || p.DisplayName() != "Claude Code" || p.BrandColor() != "#D97706" {
		t.Fatalf("unexpected identity: %s / %s / %s", p.Key(), p.DisplayName(), p.BrandColor())
	}
	if !slices.Equal(p.Aliases(), []string{"claude"}) {
		t.Fatalf("unexpected aliases: %v", p.Aliases())
	}
	if !strings.Contains(p.IconSVG(), "claude-logo") {
		t.Fatalf("missing IconSVG")
	}
	var asAny any = p
	if _, ok := asAny.(agent.StreamParserFactory); ok {
		t.Fatal("claude.Plugin must intentionally NOT implement StreamParserFactory")
	}
	caps := p.Capabilities()
	if caps.NativeIDStrategy != agent.NativeIDEagerUUID || !caps.SupportsNativeHooks || caps.SupportsHookShim || !caps.SupportsEffortLevel {
		t.Fatalf("unexpected capabilities: %+v", caps)
	}
}

func TestHeadlessBuildTurnSpecAndControls(t *testing.T) {
	p := New()
	home := t.TempDir()
	spec, err := p.BuildTurnSpec(agent.HeadlessTurnInput{
		HomeDir: home,
		Session: &agent.Session{
			NativeID: testUUID, Cwd: "/repo", Model: "claude-sonnet-4-6", Effort: "high",
			PermissionMode: "plan", ExtraDirs: []string{"/extra/a"}, IsSupervisor: true,
		},
		SystemPrompt: "SUP",
	})
	if err != nil {
		t.Fatalf("BuildTurnSpec persistent: %v", err)
	}
	if !slices.Contains(spec.Env, "CLAUDE_CODE_ARTIFACT=1") {
		t.Fatalf("BuildTurnSpec persistent missing CLAUDE_CODE_ARTIFACT=1: %v", spec.Env)
	}
	if !slices.Contains(spec.Env, "MCP_CONNECTION_NONBLOCKING=0") {
		t.Fatalf("BuildTurnSpec persistent missing MCP_CONNECTION_NONBLOCKING=0: %v", spec.Env)
	}
	for _, want := range []string{"--input-format", "stdio", "--include-partial-messages", "--allow-dangerously-skip-permissions", "--permission-mode", "plan", "--session-id", testUUID, "--model", "claude-sonnet-4-6", "--effort", "high", "--append-system-prompt", "SUP", "--add-dir", "/extra/a"} {
		if !slices.Contains(spec.Args, want) {
			t.Fatalf("persistent args missing %q: %v", want, spec.Args)
		}
	}
	if vIdx := slices.Index(spec.Args, "--verbose"); vIdx == -1 || vIdx+1 >= len(spec.Args) || spec.Args[vIdx+1] != "--include-partial-messages" {
		t.Fatalf("persistent args missing --include-partial-messages immediately after --verbose: %v", spec.Args)
	}

	oneshot, err := p.BuildTurnSpec(agent.HeadlessTurnInput{
		HomeDir:    home,
		Prompt:     "Fix bug",
		IsExisting: true,
		Session:    &agent.Session{NativeID: testUUID, Cwd: "/repo", PermissionMode: "dontAsk"},
	})
	if err != nil {
		t.Fatalf("BuildTurnSpec oneshot: %v", err)
	}
	if !slices.Contains(oneshot.Env, "CLAUDE_CODE_ARTIFACT=1") {
		t.Fatalf("BuildTurnSpec oneshot missing CLAUDE_CODE_ARTIFACT=1: %v", oneshot.Env)
	}
	if !slices.Contains(oneshot.Env, "MCP_CONNECTION_NONBLOCKING=0") {
		t.Fatalf("BuildTurnSpec oneshot missing MCP_CONNECTION_NONBLOCKING=0: %v", oneshot.Env)
	}
	if !slices.Contains(oneshot.Args, "-p") || !slices.Contains(oneshot.Args, "Fix bug") || !slices.Contains(oneshot.Args, "--resume") || !slices.Contains(oneshot.Args, "default") {
		t.Fatalf("unexpected oneshot args: %v", oneshot.Args)
	}
	if vIdx := slices.Index(oneshot.Args, "--verbose"); vIdx == -1 || vIdx+1 >= len(oneshot.Args) || oneshot.Args[vIdx+1] != "--include-partial-messages" {
		t.Fatalf("oneshot args missing --include-partial-messages immediately after --verbose: %v", oneshot.Args)
	}
	if slices.Contains(oneshot.Args, "--permission-prompt-tool") {
		t.Fatalf("oneshot should not include stdio permission tool: %v", oneshot.Args)
	}

	stdinTurn, err := p.FormatStdinTurn(agent.PersistentTurnInput{Prompt: "hello"})
	if err != nil || !strings.Contains(stdinTurn, `"type":"user"`) || !strings.Contains(stdinTurn, "hello") {
		t.Fatalf("FormatStdinTurn = %q err=%v", stdinTurn, err)
	}
	setModel, ok := p.FormatSetModel("claude-opus-4-6")
	if !ok || !strings.Contains(setModel, `"subtype":"set_model"`) {
		t.Fatalf("FormatSetModel = %q %v", setModel, ok)
	}
	for _, k := range []string{"plugins", "agents", "doctor", "mcp_login"} {
		if args, ok := p.InspectSubcommandArgs(k); !ok || len(args) == 0 {
			t.Fatalf("InspectSubcommandArgs(%q) failed", k)
		}
	}
	evts, err := p.ParseStreamEvent([]byte(`{"type":"assistant","message":{"model":"claude-opus-4-6","content":[{"type":"text","text":"hi"}]}}`))
	if err != nil || len(evts) < 2 {
		t.Fatalf("ParseStreamEvent = %+v err=%v", evts, err)
	}
}

func TestProvisionAndInstallHooks(t *testing.T) {
	p := New()
	home := t.TempDir()
	if err := p.InstallHooks(home); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected os.ErrNotExist when settings missing, got %v", err)
	}
	if err := os.MkdirAll(filepath.Join(home, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".claude.json"), []byte(`{"theme":"dark","hooks":{"Stop":[]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := p.Provision(context.Background(), home); err != nil {
		t.Fatalf("Provision: %v", err)
	}
	st := p.CheckStatus(context.Background(), home)
	if !st.Detected || !st.MCPInstalled || !st.SkillInstalled || !st.RulesInstalled || st.DriftDetected {
		t.Fatalf("unexpected status after Provision: %+v", st)
	}
	_ = os.WriteFile(filepath.Join(home, ".claude", "settings.json"), []byte(`{"permissions":{"allow":["Write(~/.memories/log/**)"]}}`), 0o644)
	if err := p.InstallHooks(home); err != nil {
		t.Fatalf("InstallHooks: %v", err)
	}
	rawSettings, _ := os.ReadFile(filepath.Join(home, ".claude", "settings.json"))
	if !strings.Contains(string(rawSettings), "Edit(~/.memories/log/**)") || !strings.Contains(string(rawSettings), "SubagentStart") {
		t.Fatalf("unexpected settings after InstallHooks:\n%s", rawSettings)
	}
	rawClaudeJSON, _ := os.ReadFile(filepath.Join(home, ".claude.json"))
	var parsed map[string]any
	_ = json.Unmarshal(rawClaudeJSON, &parsed)
	if _, hasLegacy := parsed["hooks"]; hasLegacy {
		t.Fatalf("expected legacy hooks deleted from .claude.json: %s", rawClaudeJSON)
	}

	// Malformed JSON must not be overwritten.
	bad := `{"broken":`
	_ = os.WriteFile(filepath.Join(home, ".claude.json"), []byte(bad), 0o600)
	if err := p.Provision(context.Background(), home); err == nil {
		t.Fatal("expected error provisioning malformed .claude.json")
	}
	afterBad, _ := os.ReadFile(filepath.Join(home, ".claude.json"))
	if string(afterBad) != bad {
		t.Fatalf("malformed .claude.json was altered: %s", afterBad)
	}
}

func TestAccountsAndModelsPrecedence(t *testing.T) {
	p := New()
	home := t.TempDir()
	cfgDir, err := p.SetupProfileDir(home, "work profile", "")
	if err != nil {
		t.Fatalf("SetupProfileDir: %v", err)
	}
	cfgData, _ := os.ReadFile(filepath.Join(cfgDir, "settings.json"))
	if !strings.Contains(string(cfgData), "work+profile") {
		t.Fatalf("expected URL-escaped account in profile hook URL: %s", cfgData)
	}
	acct := &agent.AgentAccount{Name: "work", ConfigDir: cfgDir, Env: map[string]string{"ANTHROPIC_MODEL": "claude-opus-4-6[1m]"}}
	if !p.IsAccountLoggedIn(home, acct) {
		t.Fatal("expected profile with settings.json logged in")
	}
	cwd := t.TempDir()
	_ = os.MkdirAll(filepath.Join(cwd, ".claude"), 0o755)
	_ = os.WriteFile(filepath.Join(cwd, ".claude", "settings.json"), []byte(`{"model":"claude-sonnet-4-6[1m]"}`), 0o644)
	if got := p.ResolveWorkspaceModel(home, cwd, acct); got != "claude-sonnet-4-6" {
		t.Fatalf("ResolveWorkspaceModel = %q, want claude-sonnet-4-6", got)
	}
	fifo := filepath.Join(cwd, ".claude", "settings.local.json")
	if err := syscall.Mkfifo(fifo, 0o600); err == nil {
		done := make(chan string, 1)
		go func() { done <- p.ResolveWorkspaceModel(home, cwd, acct) }()
		select {
		case got := <-done:
			if got != "claude-sonnet-4-6" {
				t.Fatalf("FIFO fallback got %q", got)
			}
		case <-time.After(time.Second):
			t.Fatal("ResolveWorkspaceModel hung on FIFO")
		}
	}
}

func TestHooksAndTmuxLaunch(t *testing.T) {
	p := New()
	ev, err := p.ParseHook("PreToolUse", []byte(`{"session_id":"`+testUUID+`","hook_event_name":"PreToolUse","tool_name":"ExitPlanMode","tool_input":{"plan":"Step 1"}}`))
	if err != nil || ev == nil || ev.State != agent.StateBlocked || ev.Blocked.Kind != agent.BlockApproval {
		t.Fatalf("ExitPlanMode ParseHook = %+v err=%v", ev, err)
	}
	custEv, err := p.ParseHook("CustomEvent", []byte(`{"session_id":"`+testUUID+`"}`))
	if err != nil || custEv == nil || custEv.Activity != "Event: CustomEvent" {
		t.Fatalf("default evtName activity = %+v err=%v", custEv, err)
	}

	t.Setenv("CLAUDE_CODE_ARTIFACT", "")
	_ = os.Unsetenv("CLAUDE_CODE_ARTIFACT")
	t.Setenv("CLAUDE_CODE_DISABLE_ARTIFACT", "")
	_ = os.Unsetenv("CLAUDE_CODE_DISABLE_ARTIFACT")

	spec, err := p.BuildLaunchSpec(agent.LaunchInput{TempUUID: testUUID, Prompt: "hello", Env: map[string]string{"X": "1"}})
	if err != nil || !spec.PromptInCommand || !strings.Contains(spec.CommandLine, `--session-id `+testUUID+` "$ACKBAR_INIT_PROMPT"`) || strings.Contains(spec.CommandLine, ` -- `) {
		t.Fatalf("BuildLaunchSpec normal = %+v err=%v", spec, err)
	}
	if spec.Env["CLAUDE_CODE_ARTIFACT"] != "1" {
		t.Fatalf("BuildLaunchSpec default CLAUDE_CODE_ARTIFACT = %q, want 1", spec.Env["CLAUDE_CODE_ARTIFACT"])
	}
	optOutSpec, err := p.BuildLaunchSpec(agent.LaunchInput{TempUUID: testUUID, Env: map[string]string{"CLAUDE_CODE_ARTIFACT": "0"}})
	if err != nil || optOutSpec.Env["CLAUDE_CODE_ARTIFACT"] != "0" {
		t.Fatalf("BuildLaunchSpec opt-out = %+v err=%v", optOutSpec, err)
	}
	disabledSpec, err := p.BuildLaunchSpec(agent.LaunchInput{TempUUID: testUUID, Env: map[string]string{"CLAUDE_CODE_DISABLE_ARTIFACT": "1"}})
	if err != nil {
		t.Fatalf("BuildLaunchSpec disable err=%v", err)
	}
	if _, exists := disabledSpec.Env["CLAUDE_CODE_ARTIFACT"]; exists || disabledSpec.Env["CLAUDE_CODE_DISABLE_ARTIFACT"] != "1" {
		t.Fatalf("BuildLaunchSpec disable=1 = %+v, want CLAUDE_CODE_DISABLE_ARTIFACT=1 only", disabledSpec.Env)
	}
	bothSpec, err := p.BuildLaunchSpec(agent.LaunchInput{TempUUID: testUUID, Env: map[string]string{"CLAUDE_CODE_ARTIFACT": "1", "CLAUDE_CODE_DISABLE_ARTIFACT": "1"}})
	if err != nil {
		t.Fatalf("BuildLaunchSpec both err=%v", err)
	}
	if _, exists := bothSpec.Env["CLAUDE_CODE_ARTIFACT"]; exists || bothSpec.Env["CLAUDE_CODE_DISABLE_ARTIFACT"] != "1" {
		t.Fatalf("BuildLaunchSpec same-map disable=1 must beat artifact=1: %+v", bothSpec.Env)
	}
	disableZeroSpec, err := p.BuildLaunchSpec(agent.LaunchInput{TempUUID: testUUID, Env: map[string]string{"CLAUDE_CODE_DISABLE_ARTIFACT": "0", "CLAUDE_CODE_ARTIFACT": ""}})
	if err != nil || disableZeroSpec.Env["CLAUDE_CODE_ARTIFACT"] != "1" {
		t.Fatalf("BuildLaunchSpec disable=0 + blank artifact = %+v err=%v", disableZeroSpec.Env, err)
	}
	if _, exists := disableZeroSpec.Env["CLAUDE_CODE_DISABLE_ARTIFACT"]; exists {
		t.Fatalf("BuildLaunchSpec should clear CLAUDE_CODE_DISABLE_ARTIFACT on disable=0: %+v", disableZeroSpec.Env)
	}
	blankDisabledSpec, err := p.BuildLaunchSpec(agent.LaunchInput{TempUUID: testUUID, Env: map[string]string{"CLAUDE_CODE_DISABLE_ARTIFACT": "1", "CLAUDE_CODE_ARTIFACT": "  "}})
	if err != nil {
		t.Fatalf("BuildLaunchSpec blank+disable err=%v", err)
	}
	if _, exists := blankDisabledSpec.Env["CLAUDE_CODE_ARTIFACT"]; exists || blankDisabledSpec.Env["CLAUDE_CODE_DISABLE_ARTIFACT"] != "1" {
		t.Fatalf("BuildLaunchSpec should delete empty CLAUDE_CODE_ARTIFACT when disabled: %+v", blankDisabledSpec.Env)
	}
	t.Setenv("CLAUDE_CODE_DISABLE_ARTIFACT", "1")
	procDisabledSpec, err := p.BuildLaunchSpec(agent.LaunchInput{TempUUID: testUUID, Env: map[string]string{"X": "1"}})
	if err != nil {
		t.Fatalf("BuildLaunchSpec proc disable err=%v", err)
	}
	if _, exists := procDisabledSpec.Env["CLAUDE_CODE_ARTIFACT"]; exists || procDisabledSpec.Env["CLAUDE_CODE_DISABLE_ARTIFACT"] != "1" {
		t.Fatalf("BuildLaunchSpec should respect process CLAUDE_CODE_DISABLE_ARTIFACT=1: %+v", procDisabledSpec.Env)
	}
	explicitEnableSpec, err := p.BuildLaunchSpec(agent.LaunchInput{TempUUID: testUUID, Env: map[string]string{"CLAUDE_CODE_ARTIFACT": "1"}})
	if err != nil || explicitEnableSpec.Env["CLAUDE_CODE_ARTIFACT"] != "1" {
		t.Fatalf("BuildLaunchSpec explicit CLAUDE_CODE_ARTIFACT=1 under process disable = %+v err=%v", explicitEnableSpec.Env, err)
	}
	if _, exists := explicitEnableSpec.Env["CLAUDE_CODE_DISABLE_ARTIFACT"]; exists {
		t.Fatalf("BuildLaunchSpec explicit enable should delete CLAUDE_CODE_DISABLE_ARTIFACT: %+v", explicitEnableSpec.Env)
	}
	disableZeroUnderProcSpec, err := p.BuildLaunchSpec(agent.LaunchInput{TempUUID: testUUID, Env: map[string]string{"CLAUDE_CODE_DISABLE_ARTIFACT": "0"}})
	if err != nil || disableZeroUnderProcSpec.Env["CLAUDE_CODE_ARTIFACT"] != "1" {
		t.Fatalf("BuildLaunchSpec disable=0 under process disable = %+v err=%v", disableZeroUnderProcSpec.Env, err)
	}
	if _, exists := disableZeroUnderProcSpec.Env["CLAUDE_CODE_DISABLE_ARTIFACT"]; exists {
		t.Fatalf("BuildLaunchSpec disable=0 should clear CLAUDE_CODE_DISABLE_ARTIFACT: %+v", disableZeroUnderProcSpec.Env)
	}
	_ = os.Unsetenv("CLAUDE_CODE_DISABLE_ARTIFACT")
	dashSpec, err := p.BuildLaunchSpec(agent.LaunchInput{TempUUID: testUUID, Prompt: " --dangerously-skip-permissions", Env: map[string]string{"X": "1"}})
	if err != nil || !dashSpec.PromptInCommand || !strings.Contains(dashSpec.CommandLine, `--session-id `+testUUID+` -- "$ACKBAR_INIT_PROMPT"`) {
		t.Fatalf("BuildLaunchSpec leading dash = %+v err=%v", dashSpec, err)
	}

	aliasSess := &agent.Session{Agent: "claude", EngineType: agent.EngineTmux, TmuxName: "ackbar-claude-nonexistent-alias-test"}
	if !p.InspectStatus(context.Background(), aliasSess) || aliasSess.State != agent.StateEnded {
		t.Fatalf("InspectStatus should accept 'claude' alias, got %+v", aliasSess)
	}

	// Tail 8 MiB history.jsonl read (n2): entry after >8 MiB of noise must still resolve.
	home := t.TempDir()
	_ = os.MkdirAll(filepath.Join(home, ".claude"), 0o755)
	histPath := filepath.Join(home, ".claude", "history.jsonl")
	hf, err := os.OpenFile(histPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	padLine := strings.Repeat("x", 1024)
	for i := 0; i < 8400; i++ {
		_, _ = hf.WriteString(`{"sessionId":"00000000-0000-4000-8000-000000000000","display":"` + padLine + `"}` + "\n")
	}
	histID := "99999999-8888-4777-8666-555555555555"
	_, _ = hf.WriteString(`{"sessionId":"` + histID + `","display":"Tail History Title"}` + "\n")
	_ = hf.Close()
	if got := p.ResolveSessionTitle(home, "/repo", histID); got != "Tail History Title" {
		t.Fatalf("ResolveSessionTitle tail >8MiB = %q, want Tail History Title", got)
	}
}

func TestParseStreamEvent_StreamEventUnwrapAndSidechain(t *testing.T) {
	p := New()

	evts, err := p.ParseStreamEvent([]byte(`{"type":"stream_event","event":{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"hello"}}}`))
	if err != nil || len(evts) != 1 || evts[0].Type != "text_delta" || evts[0].Text != "hello" {
		t.Fatalf("wrapped text_delta = (%+v, %v)", evts, err)
	}

	evts, err = p.ParseStreamEvent([]byte(`{"type":"stream_event","event":{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"plan"}}}`))
	if err != nil || len(evts) != 1 || evts[0].Type != "thought_delta" || evts[0].Thinking != "plan" {
		t.Fatalf("wrapped thinking_delta = (%+v, %v)", evts, err)
	}

	evts, err = p.ParseStreamEvent([]byte(`{"type":"stream_event","event":{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"t1","name":"TodoWrite","input":{"todos":[{"content":"Inspect","status":"in_progress"}]}}}}`))
	if err != nil || len(evts) != 1 || evts[0].Type != "tool_start" || len(evts[0].Checklist) != 1 {
		t.Fatalf("wrapped tool_start = (%+v, %v)", evts, err)
	}

	for _, emptyInteractive := range []string{
		`{"type":"stream_event","event":{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"tu_p","name":"ExitPlanMode","input":{}}}}`,
		`{"type":"stream_event","event":{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"tu_q","name":"AskUserQuestion","input":{}}}}`,
	} {
		evts, err = p.ParseStreamEvent([]byte(emptyInteractive))
		if err != nil || len(evts) != 1 || evts[0].Type != "tool_start" {
			t.Fatalf("expected only tool_start without premature blocked for %s, got (%+v, %v)", emptyInteractive, evts, err)
		}
	}

	for _, sidechainLine := range []string{
		`{"type":"stream_event","parent_tool_use_id":"toolu_sub_1","event":{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"leak"}}}`,
		`{"type":"stream_event","isSidechain":true,"event":{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"leak"}}}`,
		`{"type":"stream_event","agentId":"agent-7","event":{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"t2","name":"Bash","input":{"command":"pwd"}}}}`,
		`{"type":"assistant","isSidechain":true,"message":{"content":[{"type":"text","text":"leak"}]}}`,
		`{"type":"stream_event","event":null}`,
	} {
		evts, err = p.ParseStreamEvent([]byte(sidechainLine))
		if err != nil || len(evts) != 0 {
			t.Fatalf("expected empty events for %s, got (%+v, %v)", sidechainLine, evts, err)
		}
	}
}
