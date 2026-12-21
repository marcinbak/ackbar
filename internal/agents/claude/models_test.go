package claude

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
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

func countLines(t *testing.T, path string) int {
	t.Helper()
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return 0
	}
	if err != nil {
		t.Fatalf("read counter file: %v", err)
	}
	return strings.Count(string(data), "x")
}

func TestParseInitializeModels(t *testing.T) {
	padding := strings.Repeat("x", 70*1024)
	longDesc := strings.Repeat("A", 160) + " · Overlong label"
	ndjson := strings.Join([]string{
		`not-json-at-all`,
		`{"type":"system","subtype":"init","padding":"` + padding + `"}`,
		`{"type":"control_response","response":{"subtype":"error","error":"boom"}}`,
		`{"type":"control_response","response":{"subtype":"success","response":{"models":[]}}}`,
		`{"type":"control_response","response":{"subtype":"success","response":{"models":[` +
			`{"value":"default","resolvedModel":"claude-opus-5-5","displayName":"Default (recommended)","description":"Opus 5.5 · Best for everyday tasks"},` +
			`{"value":"fable","resolvedModel":"claude-fable-5-2[1m]","displayName":"Fable 5.2","description":"Fable 5.2\u001b\u009b\n\u007f · For your toughest challenges"},` +
			`{"value":"opus","resolvedModel":"claude-opus-5-5","displayName":"Opus 5.5","description":"Best for everyday tasks"},` +
			`{"value":"sonnet","resolvedModel":"claude-sonnet-5-5","displayName":"Sonnet 5.5","description":"· No leading segment"},` +
			`{"value":"claude-haiku-5-5","resolvedModel":"","displayName":"","description":""},` +
			`{"value":"claude-opus-4-20250514","resolvedModel":"","displayName":"","description":""},` +
			`{"value":"custom-model-v1","resolvedModel":"","displayName":"","description":""},` +
			`{"value":"long","resolvedModel":"claude-opus-7-0","displayName":"Opus 7.0","description":"` + longDesc + `"},` +
			`{"value":"fable-dup","resolvedModel":"claude-fable-5-2","displayName":"Fable Duplicate","description":"Fable Dup · Duplicate ID"},` +
			`{"value":"--bad-flag","resolvedModel":"","displayName":"Bad","description":"Bad · Invalid ID"},` +
			`{"value":"  ","resolvedModel":"","displayName":"Empty","description":"Empty"}` +
			`]}}}`,
	}, "\n")

	got := ParseInitializeModels([]byte(ndjson))
	wantLongLabel := "Claude " + strings.Repeat("A", modelCatalogMaxLabelBytes-len("Claude "))
	want := []agent.ModelSuggestion{
		{ID: "claude-fable-5-2", Label: "Claude Fable 5.2"},
		{ID: "claude-opus-5-5", Label: "Claude Opus 5.5"},
		{ID: "claude-sonnet-5-5", Label: "Claude Sonnet 5.5"},
		{ID: "claude-haiku-5-5", Label: "Claude Haiku 5.5"},
		{ID: "claude-opus-4-20250514", Label: "claude-opus-4-20250514"},
		{ID: "custom-model-v1", Label: "custom-model-v1"},
		{ID: "claude-opus-7-0", Label: wantLongLabel},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ParseInitializeModels() = %+v, want %+v", got, want)
	}
	for _, m := range got {
		if len(m.Label) > modelCatalogMaxLabelBytes {
			t.Fatalf("label exceeds %d bytes: %q (%d)", modelCatalogMaxLabelBytes, m.Label, len(m.Label))
		}
		if strings.ContainsAny(m.Label, "\x1b\n\r\t\x7f\u009b") {
			t.Fatalf("label contains control char: %q", m.Label)
		}
	}

	if empty := ParseInitializeModels([]byte("garbage\n{\"type\":\"assistant\"}\n")); len(empty) != 0 {
		t.Fatalf("expected nil/empty for invalid payload, got %+v", empty)
	}

	var many []string
	for i := 0; i < modelCatalogMaxEntries+20; i++ {
		many = append(many, fmt.Sprintf(`{"value":"m-%d","resolvedModel":"m-%d","displayName":"Model %d","description":""}`, i, i, i))
	}
	capped := ParseInitializeModels([]byte(`{"type":"control_response","response":{"subtype":"success","response":{"models":[` + strings.Join(many, ",") + `]}}}`))
	if len(capped) != modelCatalogMaxEntries {
		t.Fatalf("len(capped) = %d, want %d", len(capped), modelCatalogMaxEntries)
	}
}

func TestCollectModels_DynamicDiscoveryAnd24hCache(t *testing.T) {
	resetModelCatalogCache()
	t.Cleanup(resetModelCatalogCache)

	binDir := t.TempDir()
	argsFile := filepath.Join(binDir, "args.txt")
	stdinFile := filepath.Join(binDir, "stdin.txt")
	countFile := filepath.Join(binDir, "count.txt")
	envFile := filepath.Join(binDir, "env.txt")
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("ACKBAR_SECRET", "should-strip")
	t.Setenv("TYPESAFE_API_KEY", "should-strip")
	t.Setenv("CLAUDECODE", "1")
	t.Setenv("CLAUDE_CODE_SESSION_ID", "should-strip")
	t.Setenv("CLAUDE_CODE_USE_BEDROCK", "1")
	t.Setenv("CLAUDE_CODE_USE_VERTEX", "1")
	t.Setenv("CLAUDE_CODE_USE_FOUNDRY", "1")
	t.Setenv("ACKBAR_TEST_KEEP_CHECK", "should-strip")
	t.Setenv("KEEP_PROBE_VAR", "kept-value")

	payloadA := `{"type":"control_response","response":{"subtype":"success","response":{"models":[{"value":"fable","resolvedModel":"claude-fable-5-2","displayName":"Fable","description":"Fable 5.2 · Toughest"},{"value":"haiku","resolvedModel":"claude-haiku-5-5","displayName":"Haiku","description":"Haiku 5.5 · Fastest"}]}}}`
	scriptPath := writeFakeClaude(t, binDir,
		"printf 'x' >> '"+countFile+"'\n"+
			"printf '%s\\n' \"$@\" > '"+argsFile+"'\n"+
			"env > '"+envFile+"'\n"+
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
	if c := countLines(t, countFile); c != 1 {
		t.Fatalf("invocation count = %d, want 1", c)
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

	envBytes, err := os.ReadFile(envFile)
	if err != nil {
		t.Fatalf("read env file: %v", err)
	}
	envText := string(envBytes)
	for _, stripped := range []string{"ACKBAR_SECRET=", "TYPESAFE_API_KEY=", "CLAUDECODE=", "CLAUDE_CODE_SESSION_ID=", "ACKBAR_TEST_KEEP_CHECK="} {
		if strings.Contains(envText, stripped) {
			t.Fatalf("probe env leaked %s", stripped)
		}
	}
	for _, kept := range []string{"KEEP_PROBE_VAR=kept-value", "CLAUDE_CODE_USE_BEDROCK=1", "CLAUDE_CODE_USE_VERTEX=1", "CLAUDE_CODE_USE_FOUNDRY=1"} {
		if !strings.Contains(envText, kept) {
			t.Fatalf("probe env dropped %s", kept)
		}
	}

	modelCatalogCacheMu.Lock()
	ttlRemaining := time.Until(modelCatalogCache.expiresAt)
	modelCatalogCacheMu.Unlock()
	if ttlRemaining <= 23*time.Hour || ttlRemaining > modelCatalogTTL {
		t.Fatalf("cache TTL remaining = %v, want in (23h, 24h]", ttlRemaining)
	}

	// Mutating returned slice must not mutate cached catalog.
	got[0].Label = "MUTATED"

	// Unchanged binary hits cache without re-invoking fake claude.
	cached := p.CollectModels("")
	if !reflect.DeepEqual(cached, wantA) {
		t.Fatalf("cached CollectModels() = %+v, want %+v", cached, wantA)
	}
	if c := countLines(t, countFile); c != 1 {
		t.Fatalf("cache hit re-invoked claude: count = %d, want 1", c)
	}

	// In-place binary upgrade invalidates cache immediately via size/mtime check.
	payloadB := `{"type":"control_response","response":{"subtype":"success","response":{"models":[{"value":"opus","resolvedModel":"claude-opus-6-0","displayName":"Opus 6.0","description":"Opus 6.0 · Next"}]}}}`
	writeFakeClaude(t, binDir,
		"printf 'x' >> '"+countFile+"'\n"+
			"printf '%s\\n' '"+payloadB+"'",
	)
	future := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(scriptPath, future, future); err != nil {
		t.Fatalf("chtimes fake claude: %v", err)
	}

	upgraded := p.CollectModels("")
	wantB := []agent.ModelSuggestion{{ID: "claude-opus-6-0", Label: "Claude Opus 6.0"}}
	if !reflect.DeepEqual(upgraded, wantB) {
		t.Fatalf("upgraded CollectModels() = %+v, want %+v", upgraded, wantB)
	}
	if c := countLines(t, countFile); c != 2 {
		t.Fatalf("upgrade invocation count = %d, want 2", c)
	}

	modelCatalogCacheMu.Lock()
	modelCatalogCache.expiresAt = time.Now().Add(-time.Second)
	modelCatalogCacheMu.Unlock()

	refreshed := p.CollectModels("")
	if !reflect.DeepEqual(refreshed, wantB) {
		t.Fatalf("refreshed CollectModels() = %+v, want %+v", refreshed, wantB)
	}
	if c := countLines(t, countFile); c != 3 {
		t.Fatalf("expiry invocation count = %d, want 3", c)
	}
}

func TestCollectModels_CoalescesConcurrentCalls(t *testing.T) {
	resetModelCatalogCache()
	t.Cleanup(resetModelCatalogCache)

	binDir := t.TempDir()
	countFile := filepath.Join(binDir, "count.txt")
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	payload := `{"type":"control_response","response":{"subtype":"success","response":{"models":[{"value":"fable","resolvedModel":"claude-fable-5-2","displayName":"Fable","description":"Fable 5.2 · Toughest"}]}}}`
	writeFakeClaude(t, binDir,
		"printf 'x' >> '"+countFile+"'\n"+
			"sleep 0.15\n"+
			"printf '%s\\n' '"+payload+"'",
	)

	p := New()
	want := []agent.ModelSuggestion{{ID: "claude-fable-5-2", Label: "Claude Fable 5.2"}}
	const workers = 6
	var wg sync.WaitGroup
	results := make([][]agent.ModelSuggestion, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			results[idx] = p.CollectModels("")
		}(i)
	}
	wg.Wait()

	for i, res := range results {
		if !reflect.DeepEqual(res, want) {
			t.Fatalf("worker %d got %+v, want %+v", i, res, want)
		}
	}
	if c := countLines(t, countFile); c != 1 {
		t.Fatalf("concurrent invocation count = %d, want 1", c)
	}
}

func TestCollectModels_FallbackAndBackoff(t *testing.T) {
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
			countFile := filepath.Join(binDir, "count.txt")
			t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
			scriptPath := writeFakeClaude(t, binDir, "printf 'x' >> '"+countFile+"'\n"+tc.body)

			got := p.CollectModels("")
			if !reflect.DeepEqual(got, defaults) {
				t.Fatalf("CollectModels() = %+v, want defaults %+v", got, defaults)
			}
			if c := countLines(t, countFile); c != 1 {
				t.Fatalf("first failure count = %d, want 1", c)
			}

			modelCatalogCacheMu.Lock()
			cachedLen := len(modelCatalogCache.models)
			retryRemaining := time.Until(modelCatalogCache.retryAfter)
			modelCatalogCacheMu.Unlock()
			if cachedLen != 0 {
				t.Fatalf("expected failure not to cache models, got %d", cachedLen)
			}
			if retryRemaining <= 0 || retryRemaining > modelCatalogFailureBackoff {
				t.Fatalf("retryAfter remaining = %v, want in (0, %v]", retryRemaining, modelCatalogFailureBackoff)
			}

			// Repeated call during backoff does not re-spawn claude.
			if again := p.CollectModels(""); !reflect.DeepEqual(again, defaults) {
				t.Fatalf("backoff CollectModels() = %+v, want defaults %+v", again, defaults)
			}
			if c := countLines(t, countFile); c != 1 {
				t.Fatalf("backoff re-invoked claude: count = %d, want 1", c)
			}

			// Updating binary in place clears failure backoff immediately.
			payload := `{"type":"control_response","response":{"subtype":"success","response":{"models":[{"value":"haiku","resolvedModel":"claude-haiku-5-5","displayName":"Haiku 5.5","description":""}]}}}`
			writeFakeClaude(t, binDir, "printf 'x' >> '"+countFile+"'\nprintf '%s\\n' '"+payload+"'")
			future := time.Now().Add(2 * time.Second)
			if err := os.Chtimes(scriptPath, future, future); err != nil {
				t.Fatalf("chtimes fake claude: %v", err)
			}
			recovered := p.CollectModels("")
			want := []agent.ModelSuggestion{{ID: "claude-haiku-5-5", Label: "Claude Haiku 5.5"}}
			if !reflect.DeepEqual(recovered, want) {
				t.Fatalf("recovered CollectModels() = %+v, want %+v", recovered, want)
			}
			if c := countLines(t, countFile); c != 2 {
				t.Fatalf("post-upgrade count = %d, want 2", c)
			}

			// Backoff expiry retries when failure recurs.
			modelCatalogCacheMu.Lock()
			modelCatalogCache.models = nil
			modelCatalogCache.retryAfter = time.Now().Add(-time.Second)
			modelCatalogCacheMu.Unlock()

			retried := p.CollectModels("")
			if !reflect.DeepEqual(retried, want) {
				t.Fatalf("retried CollectModels() = %+v, want %+v", retried, want)
			}
			if c := countLines(t, countFile); c != 3 {
				t.Fatalf("post-backoff-expiry count = %d, want 3", c)
			}
		})
	}
}

func TestLimitedBuffer_CapsOutput(t *testing.T) {
	lb := &limitedBuffer{limit: 16}
	n, err := lb.Write([]byte("0123456789abcdefXXXX"))
	if err != nil || n != 20 {
		t.Fatalf("Write() = (%d, %v), want (20, nil)", n, err)
	}
	if got := lb.buf.String(); got != "0123456789abcdef" {
		t.Fatalf("buf = %q, want capped 16 bytes", got)
	}
}
