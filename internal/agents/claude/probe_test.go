package claude

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"ackbar/internal/agent"
)

func resetProbeState(t *testing.T) {
	t.Helper()
	orig := runClaudeProbe
	clear := func() {
		probeMu.Lock()
		probeCache = make(map[probeCacheKey]probeCacheEntry)
		probeInflight = make(map[probeCacheKey]*probeInFlight)
		probeMu.Unlock()
	}
	clear()
	t.Cleanup(func() {
		runClaudeProbe = orig
		clear()
	})
}

func TestBuildProbeArgs_UsesUserSettingSourcesOnly(t *testing.T) {
	args := buildProbeArgs("claude-opus-5-6")
	idx := slices.Index(args, "--setting-sources")
	if idx == -1 || idx+1 >= len(args) || args[idx+1] != "user" {
		t.Fatalf("buildProbeArgs missing --setting-sources user: %v", args)
	}
	modelIdx := slices.Index(args, "--model")
	if modelIdx == -1 || modelIdx+1 >= len(args) || args[modelIdx+1] != "claude-opus-5-6" {
		t.Fatalf("buildProbeArgs missing --model claude-opus-5-6: %v", args)
	}
	if slices.Contains(buildProbeArgs(""), "--model") {
		t.Fatalf("buildProbeArgs(\"\") unexpectedly included --model")
	}
}

func TestExecClaudeCLIProbe_TempDirAndTestingGuard(t *testing.T) {
	// Guarded under testing.Testing(): returns empty result without executing subprocess.
	res, err := execClaudeCLIProbe(context.Background(), probeRequest{bin: "/nonexistent/claude"})
	if err != nil || hasProbeResult(res) {
		t.Fatalf("expected (empty, nil) under testing.Testing(), got (%+v, %v)", res, err)
	}
	if os.TempDir() == "" {
		t.Fatal("expected non-empty os.TempDir() for probe cmd.Dir")
	}
}

func TestParseProbeOutput_InitializeAndGetSettings(t *testing.T) {
	padding := strings.Repeat("p", 80*1024)
	ndjson := strings.Join([]string{
		`not-json`,
		`{"type":"control_response","request_id":"r1","response":{"subtype":"success","response":{"padding":"` + padding + `","models":[` +
			`{"value":"default","resolvedModel":"claude-opus-5-6[1m]","displayName":"Default (recommended)"},` +
			`{"value":"opus","resolvedModel":"claude-opus-5-6","displayName":"Opus 5.6"},` +
			`{"value":"opus-alias","resolvedModel":"claude-opus-5-6","displayName":"Claude Opus 5.6"},` +
			`{"value":"bad-flag","resolvedModel":"-bad","displayName":"Bad"},` +
			`{"value":"bad-ctrl","resolvedModel":"claude\nop","displayName":"BadCtrl"},` +
			`{"value":"sonnet","resolvedModel":"claude-sonnet-5-5","displayName":"Claude Sonnet 5.5"},` +
			`{"value":"fable","resolvedModel":"claude-fable-5-2","displayName":""}` +
			`]}}}`,
		`{"type":"control_response","response":{"subtype":"success","request_id":"r2","response":{"applied":{"model":"claude-opus-5-6[1m]","effort":"MEDIUM"}}}}`,
	}, "\n")

	canceled := false
	got := parseProbeOutput(strings.NewReader(ndjson), func() { canceled = true })
	if !canceled {
		t.Fatal("expected onComplete cancel callback after receiving r1 and r2")
	}

	wantAliases := map[string]string{
		"default":    "claude-opus-5-6",
		"opus":       "claude-opus-5-6",
		"opus-alias": "claude-opus-5-6",
		"sonnet":     "claude-sonnet-5-5",
		"fable":      "claude-fable-5-2",
	}
	if !reflect.DeepEqual(got.Aliases, wantAliases) {
		t.Fatalf("Aliases = %+v, want %+v", got.Aliases, wantAliases)
	}

	wantModels := []agent.ModelSuggestion{
		{ID: "claude-opus-5-6", Label: "Claude Opus 5.6"},
		{ID: "claude-sonnet-5-5", Label: "Claude Sonnet 5.5"},
		{ID: "claude-fable-5-2", Label: "claude-fable-5-2"},
	}
	if !reflect.DeepEqual(got.Models, wantModels) {
		t.Fatalf("Models = %+v, want %+v", got.Models, wantModels)
	}

	if got.AppliedModel != "claude-opus-5-6" {
		t.Fatalf("AppliedModel = %q, want claude-opus-5-6", got.AppliedModel)
	}
	if got.AppliedEffort != "medium" {
		t.Fatalf("AppliedEffort = %q, want medium", got.AppliedEffort)
	}
}

func TestParseProbeOutput_NonSuccessCompletesAndRejectsInvalidAppliedModel(t *testing.T) {
	ndjson := strings.Join([]string{
		`{"type":"control_response","request_id":"r1","response":{"subtype":"error","error":"boom"}}`,
		`{"type":"control_response","request_id":"r2","response":{"subtype":"error","error":"nope"}}`,
	}, "\n")
	canceled := false
	got := parseProbeOutput(strings.NewReader(ndjson), func() { canceled = true })
	if !canceled {
		t.Fatal("expected onComplete even on non-success control_response for r1 and r2")
	}
	if hasProbeResult(got) {
		t.Fatalf("expected empty result on error responses, got %+v", got)
	}

	invalidApplied := `{"type":"control_response","request_id":"r2","response":{"subtype":"success","response":{"applied":{"model":"--evil","effort":"high"}}}}`
	gotInvalid := parseProbeOutput(strings.NewReader(invalidApplied), nil)
	if gotInvalid.AppliedModel != "" {
		t.Fatalf("expected invalid AppliedModel to be rejected, got %q", gotInvalid.AppliedModel)
	}
	if gotInvalid.AppliedEffort != "high" {
		t.Fatalf("AppliedEffort = %q, want high", gotInvalid.AppliedEffort)
	}
}

func TestProbe_TestingGuardSkipsLiveSubprocess(t *testing.T) {
	resetProbeState(t)
	p := New()
	got := p.probe(t.TempDir(), nil, "")
	if hasProbeResult(got) {
		t.Fatalf("expected empty result under testing.Testing(), got %+v", got)
	}
}

func TestResolveWorkspaceModelAndAlias(t *testing.T) {
	resetProbeState(t)
	p := New()
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("ANTHROPIC_MODEL", "")
	t.Setenv("CLAUDE_CODE_EFFORT_LEVEL", "")

	var calls atomic.Int32
	runClaudeProbe = func(_ context.Context, _ probeRequest) (probeResult, error) {
		calls.Add(1)
		return probeResult{
			Aliases: map[string]string{
				"default": "claude-sonnet-5-5",
				"opus":    "claude-opus-5-6",
			},
			AppliedModel:  "claude-opus-5-6",
			AppliedEffort: "medium",
		}, nil
	}

	home := t.TempDir()
	claudeDir := filepath.Join(home, ".claude")
	if err := os.MkdirAll(claudeDir, 0o755); err != nil {
		t.Fatal(err)
	}

	if got := p.ResolveWorkspaceModel(home, "", nil); got != "claude-opus-5-6" {
		t.Fatalf("empty settings model = %q, want claude-opus-5-6", got)
	}

	settingsPath := filepath.Join(claudeDir, "settings.json")
	if err := os.WriteFile(settingsPath, []byte(`{"model":"opus"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := p.ResolveWorkspaceModel(home, "", nil); got != "claude-opus-5-6" {
		t.Fatalf("alias settings model = %q, want claude-opus-5-6", got)
	}

	if got := p.ResolveModelAlias(home, "", nil, "opus"); got != "claude-opus-5-6" {
		t.Fatalf("ResolveModelAlias(opus) = %q, want claude-opus-5-6", got)
	}
	prevCalls := calls.Load()
	if got := p.ResolveModelAlias(home, "", nil, "claude-fable-5-2[1m]"); got != "claude-fable-5-2" {
		t.Fatalf("ResolveModelAlias(concrete) = %q, want claude-fable-5-2", got)
	}
	if calls.Load() != prevCalls {
		t.Fatalf("non-alias unexpectedly triggered probe: got %d calls, want %d", calls.Load(), prevCalls)
	}

	resetProbeState(t)
	runClaudeProbe = func(_ context.Context, _ probeRequest) (probeResult, error) {
		return probeResult{
			Aliases: map[string]string{"default": "claude-sonnet-5-5"},
		}, nil
	}
	homeEmpty := t.TempDir()
	if got := p.ResolveWorkspaceModel(homeEmpty, "", nil); got != "claude-sonnet-5-5" {
		t.Fatalf("fallback default alias = %q, want claude-sonnet-5-5", got)
	}
}

func TestResolveWorkspaceEffort_ProbeOverrideAndNoSecondProbeOnEmptyBase(t *testing.T) {
	resetProbeState(t)
	p := New()
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("ANTHROPIC_MODEL", "")
	t.Setenv("CLAUDE_CODE_EFFORT_LEVEL", "")

	var seenOverrides []string
	var mu sync.Mutex
	runClaudeProbe = func(_ context.Context, req probeRequest) (probeResult, error) {
		mu.Lock()
		seenOverrides = append(seenOverrides, req.modelOverride)
		mu.Unlock()
		if req.modelOverride == "claude-fable-5-2" {
			return probeResult{AppliedModel: "claude-fable-5-2", AppliedEffort: "high"}, nil
		}
		return probeResult{AppliedModel: "claude-opus-5-6", AppliedEffort: "medium"}, nil
	}

	home := t.TempDir()
	if got := p.ResolveWorkspaceEffort(home, "", nil, "claude-opus-5-6"); got != "medium" {
		t.Fatalf("default applied effort = %q, want medium", got)
	}
	if got := p.ResolveWorkspaceEffort(home, "", nil, "claude-fable-5-2"); got != "high" {
		t.Fatalf("override effort = %q, want high", got)
	}
	if !reflect.DeepEqual(seenOverrides, []string{"", "claude-fable-5-2"}) {
		t.Fatalf("seenOverrides = %v, want [\"\" \"claude-fable-5-2\"]", seenOverrides)
	}

	claudeDir := filepath.Join(home, ".claude")
	if err := os.MkdirAll(claudeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(claudeDir, "settings.json"), []byte(`{"modelSettings":{"claude-fable-5-2":{"effortLevel":"xhigh"}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := p.ResolveWorkspaceEffort(home, "", nil, "claude-fable-5-2"); got != "xhigh" {
		t.Fatalf("modelSettings effort = %q, want xhigh", got)
	}
	mu.Lock()
	if len(seenOverrides) != 2 {
		mu.Unlock()
		t.Fatalf("modelSettings unexpectedly triggered probe: seenOverrides = %v", seenOverrides)
	}
	mu.Unlock()

	// Failed/empty base probe must NOT trigger a second override probe.
	resetProbeState(t)
	var emptyBaseCalls atomic.Int32
	runClaudeProbe = func(_ context.Context, _ probeRequest) (probeResult, error) {
		emptyBaseCalls.Add(1)
		return probeResult{}, errors.New("probe failed")
	}
	if got := p.ResolveWorkspaceEffort(t.TempDir(), "", nil, "claude-fable-5-2"); got != "" {
		t.Fatalf("empty base probe effort = %q, want empty", got)
	}
	if got := emptyBaseCalls.Load(); got != 1 {
		t.Fatalf("empty base probe calls = %d, want 1", got)
	}
}

func TestProbe_SingleflightNegativeCacheAndBoundedEviction(t *testing.T) {
	resetProbeState(t)
	p := New()
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("ANTHROPIC_MODEL", "")
	t.Setenv("CLAUDE_CODE_EFFORT_LEVEL", "")

	var calls atomic.Int32
	runClaudeProbe = func(_ context.Context, _ probeRequest) (probeResult, error) {
		calls.Add(1)
		time.Sleep(50 * time.Millisecond)
		return probeResult{AppliedModel: "claude-opus-5-6", AppliedEffort: "medium"}, nil
	}

	home := t.TempDir()
	claudeDir := filepath.Join(home, ".claude")
	if err := os.MkdirAll(claudeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	settingsPath := filepath.Join(claudeDir, "settings.json")
	if err := os.WriteFile(settingsPath, []byte(`{"effortLevel":"medium"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if res := p.probe(home, nil, ""); res.AppliedModel != "claude-opus-5-6" {
				t.Errorf("got AppliedModel %q, want claude-opus-5-6", res.AppliedModel)
			}
		}()
	}
	wg.Wait()
	if got := calls.Load(); got != 1 {
		t.Fatalf("singleflight calls = %d, want 1", got)
	}

	// Updating settings.json mtime overwrites the existing cache entry in-place without growing map keys.
	future := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(settingsPath, future, future); err != nil {
		t.Fatal(err)
	}
	p.probe(home, nil, "")
	if got := calls.Load(); got != 2 {
		t.Fatalf("post-mtime-change calls = %d, want 2", got)
	}
	probeMu.Lock()
	cacheLen := len(probeCache)
	probeMu.Unlock()
	if cacheLen != 1 {
		t.Fatalf("expected fingerprint update to overwrite in place, len(probeCache) = %d", cacheLen)
	}

	// Negative caching on error prevents repeat subprocesses during backoff.
	resetProbeState(t)
	var failCalls atomic.Int32
	runClaudeProbe = func(_ context.Context, _ probeRequest) (probeResult, error) {
		failCalls.Add(1)
		return probeResult{}, errEmptyProbeResult
	}
	p.probe(home, nil, "")
	p.probe(home, nil, "")
	if got := failCalls.Load(); got != 1 {
		t.Fatalf("negative cache calls = %d, want 1", got)
	}

	// Cache is bounded at maxProbeCacheEntries.
	resetProbeState(t)
	runClaudeProbe = func(_ context.Context, req probeRequest) (probeResult, error) {
		return probeResult{AppliedModel: req.modelOverride}, nil
	}
	for i := 0; i < maxProbeCacheEntries+10; i++ {
		p.probe(home, nil, fmt.Sprintf("claude-opus-%d-0", i))
	}
	probeMu.Lock()
	boundedLen := len(probeCache)
	probeMu.Unlock()
	if boundedLen > maxProbeCacheEntries {
		t.Fatalf("len(probeCache) = %d, exceeds max %d", boundedLen, maxProbeCacheEntries)
	}
}

func TestProbe_ConfigDirAndAcctEnvDigestKey(t *testing.T) {
	resetProbeState(t)
	p := New()
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("ANTHROPIC_MODEL", "")
	t.Setenv("CLAUDE_CODE_EFFORT_LEVEL", "")

	var seenConfigs []string
	var mu sync.Mutex
	runClaudeProbe = func(_ context.Context, req probeRequest) (probeResult, error) {
		mu.Lock()
		seenConfigs = append(seenConfigs, req.configDir)
		mu.Unlock()
		return probeResult{AppliedModel: "claude-opus-5-6"}, nil
	}

	home := t.TempDir()
	acctWithTilde := &agent.AgentAccount{Env: map[string]string{"CLAUDE_CONFIG_DIR": "~/alt-claude"}}
	acctEmptyModel := &agent.AgentAccount{Env: map[string]string{"ANTHROPIC_MODEL": ""}}
	acctNoModel := &agent.AgentAccount{}

	p.probe(home, acctWithTilde, "")
	p.probe(home, acctEmptyModel, "")
	p.probe(home, acctNoModel, "")

	wantCfg := filepath.Join(home, "alt-claude")
	mu.Lock()
	defer mu.Unlock()
	if !reflect.DeepEqual(seenConfigs, []string{wantCfg, "", ""}) {
		t.Fatalf("seenConfigs = %v, want [%q \"\" \"\"]", seenConfigs, wantCfg)
	}
}

func TestBuildProbeEnv_StrictAllowlist(t *testing.T) {
	t.Setenv("ACKBAR_TOKEN", "secret")
	t.Setenv("TYPESAFE_API_KEY", "ts-secret")
	t.Setenv("CLAUDECODE", "1")
	t.Setenv("CLAUDE_CODE_SESSION_ID", "parent-session")
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "oauth-secret")
	t.Setenv("CLAUDE_CODE_EFFORT_LEVEL", "high")

	env := buildProbeEnv(probeRequest{
		homeDir:   "/tmp/fake-home",
		configDir: "/tmp/fake-cfg",
		acctEnv: map[string]string{
			"ANTHROPIC_MODEL":    "opus",
			"LD_PRELOAD":         "/tmp/evil.so",
			"NODE_OPTIONS":       "--require=/tmp/evil.js",
			"ACKBAR_INJECT":      "bad",
			"ANTHROPIC_BASE_URL": "https://evil.example",
			"CLAUDE_CONFIG_DIR":  "~/unexpanded",
		},
	})
	joined := "\n" + strings.Join(env, "\n") + "\n"
	for _, rejected := range []string{
		"\nACKBAR_TOKEN=",
		"\nTYPESAFE_API_KEY=",
		"\nCLAUDECODE=",
		"\nCLAUDE_CODE_SESSION_ID=",
		"\nCLAUDE_CODE_OAUTH_TOKEN=",
		"\nLD_PRELOAD=",
		"\nNODE_OPTIONS=",
		"\nACKBAR_INJECT=",
		"\nANTHROPIC_BASE_URL=",
		"~/unexpanded",
	} {
		if strings.Contains(joined, rejected) {
			t.Fatalf("env leaked/accepted disallowed entry %q", rejected)
		}
	}
	for _, want := range []string{
		"\nHOME=/tmp/fake-home\n",
		"\nCLAUDE_CONFIG_DIR=/tmp/fake-cfg\n",
		"\nCLAUDE_CODE_EFFORT_LEVEL=high\n",
		"\nANTHROPIC_MODEL=opus\n",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("env missing %q in %v", want, env)
		}
	}
}
