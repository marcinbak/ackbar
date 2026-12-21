package claude

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"ackbar/internal/agent"
)

func resetModelCatalogCache() {
	modelCatalogCacheMu.Lock()
	modelCatalogCache = cachedModelCatalog{}
	modelCatalogCacheMu.Unlock()
}

func writeFakeClaude(t *testing.T, dir, body string) string {
	t.Helper()
	path := filepath.Join(dir, "claude")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatalf("write fake claude: %v", err)
	}
	return path
}

func TestParseInitializeModels(t *testing.T) {
	padding := strings.Repeat("x", 70*1024)
	ndjson := strings.Join([]string{
		`not-json-at-all`,
		`{"type":"system","subtype":"init","padding":"` + padding + `"}`,
		`{"type":"control_response","response":{"subtype":"error","error":"boom"}}`,
		`{"type":"control_response","response":{"subtype":"success","response":{"models":[]}}}`,
		`{"type":"control_response","response":{"subtype":"success","response":{"models":[` +
			`{"value":"default","resolvedModel":"claude-opus-5-5","displayName":"Default (recommended)","description":"Opus 5.5 · Best for everyday tasks"},` +
			`{"value":"fable","resolvedModel":"claude-fable-5-2[1m]","displayName":"Fable 5.2","description":"Fable 5.2 · For your toughest challenges"},` +
			`{"value":"opus","resolvedModel":"claude-opus-5-5","displayName":"Opus","description":"Claude Opus 5.5 · Fast and capable"},` +
			`{"value":"sonnet","resolvedModel":"claude-sonnet-5-5","displayName":"Sonnet 5.5","description":"· No leading segment"},` +
			`{"value":"claude-haiku-5-5","resolvedModel":"","displayName":"","description":""},` +
			`{"value":"fable-dup","resolvedModel":"claude-fable-5-2","displayName":"Fable Duplicate","description":"Fable Dup · Duplicate ID"},` +
			`{"value":"--bad-flag","resolvedModel":"","displayName":"Bad","description":"Bad · Invalid ID"},` +
			`{"value":"  ","resolvedModel":"","displayName":"Empty","description":"Empty"}` +
			`]}}}`,
	}, "\n")

	got := ParseInitializeModels([]byte(ndjson))
	want := []agent.ModelSuggestion{
		{ID: "claude-fable-5-2", Label: "Claude Fable 5.2"},
		{ID: "claude-opus-5-5", Label: "Claude Opus 5.5"},
		{ID: "claude-sonnet-5-5", Label: "Claude Sonnet 5.5"},
		{ID: "claude-haiku-5-5", Label: "claude-haiku-5-5"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ParseInitializeModels() = %+v, want %+v", got, want)
	}

	if empty := ParseInitializeModels([]byte("garbage\n{\"type\":\"assistant\"}\n")); len(empty) != 0 {
		t.Fatalf("expected nil/empty for invalid payload, got %+v", empty)
	}
}

func TestCollectModels_DynamicDiscoveryAnd24hCache(t *testing.T) {
	resetModelCatalogCache()
	t.Cleanup(resetModelCatalogCache)

	binDir := t.TempDir()
	argsFile := filepath.Join(binDir, "args.txt")
	stdinFile := filepath.Join(binDir, "stdin.txt")
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	payloadA := `{"type":"control_response","response":{"subtype":"success","response":{"models":[{"value":"fable","resolvedModel":"claude-fable-5-2","displayName":"Fable","description":"Fable 5.2 · Toughest"},{"value":"haiku","resolvedModel":"claude-haiku-5-5","displayName":"Haiku","description":"Haiku 5.5 · Fastest"}]}}}`
	writeFakeClaude(t, binDir,
		"printf '%s\\n' \"$@\" > '"+argsFile+"'\n"+
			"cat > '"+stdinFile+"'\n"+
			"printf '%s\\n' '"+payloadA+"'",
	)

	p := New()
	got := p.CollectModels("")
	wantA := []agent.ModelSuggestion{
		{ID: "claude-fable-5-2", Label: "Claude Fable 5.2"},
		{ID: "claude-haiku-5-5", Label: "Claude Haiku 5.5"},
	}
	if !reflect.DeepEqual(got, wantA) {
		t.Fatalf("first CollectModels() = %+v, want %+v", got, wantA)
	}

	argsBytes, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatalf("read args file: %v", err)
	}
	wantArgs := "-p\n--input-format\nstream-json\n--output-format\nstream-json\n--verbose\n--no-session-persistence\n--bare\n"
	if string(argsBytes) != wantArgs {
		t.Fatalf("cli args = %q, want %q", string(argsBytes), wantArgs)
	}

	stdinBytes, err := os.ReadFile(stdinFile)
	if err != nil {
		t.Fatalf("read stdin file: %v", err)
	}
	if string(stdinBytes) != initializeRequestPayload {
		t.Fatalf("cli stdin = %q, want %q", string(stdinBytes), initializeRequestPayload)
	}

	modelCatalogCacheMu.Lock()
	ttlRemaining := time.Until(modelCatalogCache.expiresAt)
	modelCatalogCacheMu.Unlock()
	if ttlRemaining <= 23*time.Hour || ttlRemaining > modelCatalogTTL {
		t.Fatalf("cache TTL remaining = %v, want in (23h, 24h]", ttlRemaining)
	}

	// Mutating returned slice must not mutate cached catalog.
	got[0].Label = "MUTATED"

	payloadB := `{"type":"control_response","response":{"subtype":"success","response":{"models":[{"value":"opus","resolvedModel":"claude-opus-6-0","displayName":"Opus 6.0","description":"Opus 6.0 · Next"}]}}}`
	writeFakeClaude(t, binDir, "printf '%s\\n' '"+payloadB+"'")

	cached := p.CollectModels("")
	if !reflect.DeepEqual(cached, wantA) {
		t.Fatalf("cached CollectModels() = %+v, want %+v", cached, wantA)
	}

	modelCatalogCacheMu.Lock()
	modelCatalogCache.expiresAt = time.Now().Add(-time.Second)
	modelCatalogCacheMu.Unlock()

	refreshed := p.CollectModels("")
	wantB := []agent.ModelSuggestion{{ID: "claude-opus-6-0", Label: "Claude Opus 6.0"}}
	if !reflect.DeepEqual(refreshed, wantB) {
		t.Fatalf("refreshed CollectModels() = %+v, want %+v", refreshed, wantB)
	}
}

func TestCollectModels_FallbackDoesNotCacheFailures(t *testing.T) {
	p := New()
	defaults := p.DefaultModels()

	for _, id := range []string{"claude-fable-5-2", "claude-fable-5-1", "claude-haiku-5-5"} {
		found := false
		for _, m := range defaults {
			if m.ID == id {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("DefaultModels() missing %s: %+v", id, defaults)
		}
	}

	cases := []struct {
		name string
		body string
	}{
		{name: "exit error", body: "exit 1"},
		{name: "empty output", body: "cat >/dev/null"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resetModelCatalogCache()
			t.Cleanup(resetModelCatalogCache)

			binDir := t.TempDir()
			t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
			writeFakeClaude(t, binDir, tc.body)

			got := p.CollectModels("")
			if !reflect.DeepEqual(got, defaults) {
				t.Fatalf("CollectModels() = %+v, want defaults %+v", got, defaults)
			}

			modelCatalogCacheMu.Lock()
			cachedLen := len(modelCatalogCache.models)
			modelCatalogCacheMu.Unlock()
			if cachedLen != 0 {
				t.Fatalf("expected failure not to be cached, got %d cached models", cachedLen)
			}
		})
	}
}
