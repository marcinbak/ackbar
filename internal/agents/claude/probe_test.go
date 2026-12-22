package claude

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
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

func TestParseProbeOutput_InitializeAndGetSettings(t *testing.T) {
	padding := strings.Repeat("p", 80*1024)
	ndjson := strings.Join([]string{
		`not-json`,
		`{"type":"control_response","request_id":"r1","response":{"subtype":"success","response":{"padding":"` + padding + `","models":[` +
			`{"value":"default","resolvedModel":"claude-opus-5-6[1m]","displayName":"Default (recommended)"},` +
			`{"value":"opus","resolvedModel":"claude-opus-5-6","displayName":"Opus 5.6"},` +
			`{"value":"opus-alias","resolvedModel":"claude-opus-5-6","displayName":"Claude Opus 5.6"},` +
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

func TestProbe_TestingGuardSkipsLiveSubprocess(t *testing.T) {
	resetProbeState(t)
	p := New()
	got := p.probe(t.TempDir(), "", nil, "")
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

	// Empty settings falls back to applied.model.
	if got := p.ResolveWorkspaceModel(home, "", nil); got != "claude-opus-5-6" {
		t.Fatalf("empty settings model = %q, want claude-opus-5-6", got)
	}

	// Alias in settings expands via probe aliases map.
	settingsPath := filepath.Join(claudeDir, "settings.json")
	if err := os.WriteFile(settingsPath, []byte(`{"model":"opus"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := p.ResolveWorkspaceModel(home, "", nil); got != "claude-opus-5-6" {
		t.Fatalf("alias settings model = %q, want claude-opus-5-6", got)
	}

	// Explicit alias expansion via ResolveModelAlias.
	if got := p.ResolveModelAlias(home, "", nil, "opus"); got != "claude-opus-5-6" {
		t.Fatalf("ResolveModelAlias(opus) = %q, want claude-opus-5-6", got)
	}
	// Non-alias skips probe.
	prevCalls := calls.Load()
	if got := p.ResolveModelAlias(home, "", nil, "claude-fable-5-2[1m]"); got != "claude-fable-5-2" {
		t.Fatalf("ResolveModelAlias(concrete) = %q, want claude-fable-5-2", got)
	}
	if calls.Load() != prevCalls {
		t.Fatalf("non-alias unexpectedly triggered probe: got %d calls, want %d", calls.Load(), prevCalls)
	}

	// Fallback to aliases["default"] when applied.model is empty.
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

func TestResolveWorkspaceEffort_ProbeAndModelOverride(t *testing.T) {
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

	// Concrete modelSettings match avoids probing.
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
	defer mu.Unlock()
	if len(seenOverrides) != 2 {
		t.Fatalf("modelSettings unexpectedly triggered probe: seenOverrides = %v", seenOverrides)
	}
}

func TestProbe_SingleflightEffectiveCwdAndInvalidation(t *testing.T) {
	resetProbeState(t)
	p := New()
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("ANTHROPIC_MODEL", "")
	t.Setenv("CLAUDE_CODE_EFFORT_LEVEL", "")

	var calls atomic.Int32
	var seenCwds []string
	var mu sync.Mutex
	runClaudeProbe = func(_ context.Context, req probeRequest) (probeResult, error) {
		calls.Add(1)
		mu.Lock()
		seenCwds = append(seenCwds, req.effectiveCwd)
		mu.Unlock()
		time.Sleep(50 * time.Millisecond)
		return probeResult{AppliedModel: "claude-opus-5-6", AppliedEffort: "medium"}, nil
	}

	home := t.TempDir()
	wsNoSettingsA := t.TempDir()
	wsNoSettingsB := t.TempDir()

	// Concurrent callers across workspaces without project settings share one singleflight probe.
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		cwd := wsNoSettingsA
		if i%2 == 1 {
			cwd = wsNoSettingsB
		}
		go func(dir string) {
			defer wg.Done()
			res := p.probe(home, dir, nil, "")
			if res.AppliedModel != "claude-opus-5-6" {
				t.Errorf("got AppliedModel %q, want claude-opus-5-6", res.AppliedModel)
			}
		}(cwd)
	}
	wg.Wait()
	if got := calls.Load(); got != 1 {
		t.Fatalf("singleflight calls = %d, want 1", got)
	}

	// Workspace with project settings gets its own effectiveCwd cache entry.
	wsWithSettings := t.TempDir()
	wsClaudeDir := filepath.Join(wsWithSettings, ".claude")
	if err := os.MkdirAll(wsClaudeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	wsSettings := filepath.Join(wsClaudeDir, "settings.json")
	if err := os.WriteFile(wsSettings, []byte(`{"effortLevel":"low"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	p.probe(home, wsWithSettings, nil, "")
	if got := calls.Load(); got != 2 {
		t.Fatalf("project override calls = %d, want 2", got)
	}

	// Updating settings.json mtime invalidates cache immediately.
	future := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(wsSettings, future, future); err != nil {
		t.Fatal(err)
	}
	p.probe(home, wsWithSettings, nil, "")
	if got := calls.Load(); got != 3 {
		t.Fatalf("post-mtime-change calls = %d, want 3", got)
	}

	mu.Lock()
	defer mu.Unlock()
	if !reflect.DeepEqual(seenCwds, []string{"", wsWithSettings, wsWithSettings}) {
		t.Fatalf("seenCwds = %v, want [\"\" %q %q]", seenCwds, wsWithSettings, wsWithSettings)
	}
}

func TestBuildProbeEnv(t *testing.T) {
	t.Setenv("ACKBAR_TOKEN", "secret")
	t.Setenv("CLAUDECODE", "1")
	t.Setenv("CLAUDE_CODE_SESSION_ID", "parent-session")
	t.Setenv("CLAUDE_CODE_EFFORT_LEVEL", "high")

	env := buildProbeEnv(probeRequest{
		homeDir:   "/tmp/fake-home",
		configDir: "/tmp/fake-cfg",
		acctEnv:   map[string]string{"ANTHROPIC_MODEL": "opus", "CUSTOM_KEY": "val"},
	})
	joined := "\n" + strings.Join(env, "\n") + "\n"
	for _, stripped := range []string{"\nACKBAR_TOKEN=", "\nCLAUDECODE=", "\nCLAUDE_CODE_SESSION_ID="} {
		if strings.Contains(joined, stripped) {
			t.Fatalf("env leaked %q", stripped)
		}
	}
	for _, want := range []string{
		"\nHOME=/tmp/fake-home\n",
		"\nCLAUDE_CONFIG_DIR=/tmp/fake-cfg\n",
		"\nCLAUDE_CODE_EFFORT_LEVEL=high\n",
		"\nANTHROPIC_MODEL=opus\n",
		"\nCUSTOM_KEY=val\n",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("env missing %q in %v", want, env)
		}
	}
}
