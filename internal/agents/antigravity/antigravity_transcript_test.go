package antigravity

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ackbar/internal/agent"
)

func TestTitlesMetadataAndWorkspaceDocs(t *testing.T) {
	p := New()
	home := t.TempDir()
	convID := "11111111-2222-3333-4444-555555555555"

	logDir := filepath.Join(home, ".gemini", "antigravity", "brain", convID, ".system_generated", "logs")
	_ = os.MkdirAll(logDir, 0o755)
	_ = os.WriteFile(filepath.Join(logDir, "transcript.jsonl"), []byte(`{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","content":"Refactor plugin layer"}`+"\n"), 0o644)
	if got := p.ResolveSessionTitle(home, "", convID); got != "Refactor plugin layer" {
		t.Fatalf("tier 4 prompt title = %q", got)
	}

	annoDir := filepath.Join(home, ".gemini", "antigravity", "annotations")
	_ = os.MkdirAll(annoDir, 0o755)
	_ = os.WriteFile(filepath.Join(annoDir, convID+".pbtxt"), []byte(`title: "Annotated Title"`), 0o644)
	meta := p.ReadSessionMetadata(home, "", convID)
	if meta == nil || meta.Title != "Annotated Title" || meta.AITitle != "Annotated Title" {
		t.Fatalf("expected annotation metadata, got %+v", meta)
	}

	_ = os.WriteFile(filepath.Join(home, ".gemini", "antigravity", "brain", convID, "implementation_plan.md"), []byte("# Plan"), 0o644)
	docs := p.ListWorkspaceDocuments(home, "", convID)
	if len(docs) != 1 || docs[0].Category != "plan" {
		t.Fatalf("unexpected workspace docs: %+v", docs)
	}
}

func TestTranscriptExtractStatUsageRewindAndClean(t *testing.T) {
	p := New()
	home := t.TempDir()
	convID := "22222222-2222-3333-4444-555555555555"
	logDir := filepath.Join(home, ".gemini", "antigravity", "brain", convID, ".system_generated", "logs")
	_ = os.MkdirAll(logDir, 0o755)

	compact := strings.Join([]string{
		`{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","content":"<USER_REQUEST>Build feature</USER_REQUEST>","input_tokens":500,"cache_read_tokens":100}`,
		`{"step_index":1,"type":"PLANNER_RESPONSE","status":"DONE","content":"short","truncated_fields":["content"],"input_tokens":1000,"cache_read_tokens":200,"output_tokens":50}`,
	}, "\n") + "\n"
	full := `{"step_index":1,"type":"PLANNER_RESPONSE","status":"DONE","content":"Hydrated full response","tool_calls":[{"name":"generate_image"}]}` + "\n"
	_ = os.WriteFile(filepath.Join(logDir, "transcript.jsonl"), []byte(compact), 0o644)
	_ = os.WriteFile(filepath.Join(logDir, "transcript_full.jsonl"), []byte(full), 0o644)

	tr, err := p.ExtractTranscript(home, "", convID)
	if err != nil || len(tr.Messages) != 2 || tr.Messages[0].Content != "Build feature" || tr.Messages[1].Content != "Hydrated full response" {
		t.Fatalf("unexpected hydrated transcript: %+v err=%v", tr, err)
	}
	_, size, _, err := p.StatTranscript(home, "", convID)
	if err != nil || size != int64(len(compact)+len(full)) {
		t.Fatalf("StatTranscript size = %d (want %d) err=%v", size, len(compact)+len(full), err)
	}
	usage, ok := p.ComputeTranscriptUsage(home, "", convID, 200000)
	if !ok || usage.ContextLimitTokens != 1000000 || usage.TurnCount != 1 || usage.InputTokens != 1500 || usage.CacheReadTokens != 300 || usage.OutputTokens != 50 || usage.LastTurnContextTokens != 1200 {
		t.Fatalf("unexpected usage: %+v ok=%v", usage, ok)
	}
	turns, err := p.ListRewindTurns(home, "", convID)
	if err != nil || len(turns) != 1 || turns[0].RawPrompt != "Build feature" {
		t.Fatalf("unexpected rewind turns: %+v err=%v", turns, err)
	}
	if cloned, err := p.CloneTranscriptBeforeTurn(home, "", convID, 1, "new-id"); err != nil || cloned {
		t.Fatalf("expected CloneTranscriptBeforeTurn=(false,nil), got %v %v", cloned, err)
	}
	if err := p.CleanSessionFiles(home, "", convID); err != nil {
		t.Fatalf("CleanSessionFiles failed: %v", err)
	}
	if p.HasConversationArtifacts(home, convID) {
		t.Fatal("expected conversation artifacts removed after CleanSessionFiles")
	}
}

func TestModelsCatalogAndResolution(t *testing.T) {
	p := New()
	home := t.TempDir()
	binDir := filepath.Join(home, "bin")
	_ = os.MkdirAll(binDir, 0o755)
	_ = os.WriteFile(filepath.Join(binDir, "agy"), []byte("#!/bin/sh\necho 'gemini-4-carbon-high Gemini 4 Carbon (High)'\n"), 0o755)
	t.Setenv("PATH", binDir+":"+os.Getenv("PATH"))

	models := p.CollectModels(home)
	if len(models) != 1 || models[0].ID != "gemini-4-carbon-high" {
		t.Fatalf("expected collected models from agy CLI, got %+v", models)
	}
	if norm := p.NormalizeModelID("Gemini 4 Carbon (High)"); norm != "gemini-4-carbon-high" {
		t.Fatalf("NormalizeModelID = %q", norm)
	}
	if !p.ValidateModelID("gemini-4-carbon-high") || p.ValidateModelID("--bad flag") {
		t.Fatal("unexpected ValidateModelID result")
	}
	settingsDir := filepath.Join(home, ".gemini", "antigravity-cli")
	_ = os.MkdirAll(settingsDir, 0o755)
	_ = os.WriteFile(filepath.Join(settingsDir, "settings.json"), []byte(`{"model":{"name":"Gemini 4 Argon (High)"}}`), 0o644)
	if got := p.ResolveConfiguredModel(home, nil); got != "gemini-4-argon-high" {
		t.Fatalf("ResolveConfiguredModel = %q", got)
	}
}

func TestTranscriptSubagentFallbackAndHydration(t *testing.T) {
	p := New()
	home := t.TempDir()
	convID := "33333333-2222-3333-4444-555555555555"
	sub1 := "bbbbbbbb-1111-2222-3333-444444444444"
	sub2 := "cccccccc-1111-2222-3333-444444444444"

	logDir := filepath.Join(home, ".gemini", "antigravity", "brain", convID, ".system_generated", "logs")
	_ = os.MkdirAll(logDir, 0o755)
	compact := strings.Join([]string{
		`{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","content":"Audit auth"}`,
		`{"step_index":1,"type":"PLANNER_RESPONSE","status":"RUNNING","truncated_fields":["tool_calls"]}`,
		`{"step_index":2,"type":"SYSTEM","content":"Created the following subagents:\n\"conversationId\": \"` + sub1 + `\"\n\"conversationId\": \"` + sub2 + `\""}`,
		`{"step_index":3,"type":"SYSTEM","content":"Message from sender=` + sub1 + ` completed"}`,
	}, "\n") + "\n"
	full := `{"step_index":1,"type":"PLANNER_RESPONSE","status":"RUNNING","tool_calls":[{"name":"invoke_subagent","args":{"Subagents":[{"Role":"Security","TypeName":"sec","Prompt":"Audit tokens"},{"Role":"Tests","TypeName":"qa","Prompt":"Write tests"}]}}]}` + "\n"
	_ = os.WriteFile(filepath.Join(logDir, "transcript.jsonl"), []byte(compact), 0o644)
	_ = os.WriteFile(filepath.Join(logDir, "transcript_full.jsonl"), []byte(full), 0o644)

	subs, err := p.ListSubagents(home, "", convID)
	if err != nil || len(subs) != 1 || subs[0].ID != sub2 || subs[0].Name != "Tests" || subs[0].State != "running" {
		t.Fatalf("expected only active hydrated sub2, got %+v err=%v", subs, err)
	}
	active, err := p.ListActiveSubagents(home, "", convID)
	if err != nil || len(active) != 1 || active[0].ID != sub2 {
		t.Fatalf("unexpected ListActiveSubagents: %+v err=%v", active, err)
	}
}

func TestExtractTranscript_QuestionToolSummary(t *testing.T) {
	p := New()
	home := t.TempDir()
	convID := "44444444-2222-3333-4444-555555555555"
	logDir := filepath.Join(home, ".gemini", "antigravity", "brain", convID, ".system_generated", "logs")
	_ = os.MkdirAll(logDir, 0o755)
	compact := strings.Join([]string{
		`{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","content":"Pick auth mode"}`,
		`{"step_index":1,"type":"PLANNER_RESPONSE","status":"DONE","truncated_fields":["tool_calls"]}`,
	}, "\n") + "\n"
	full := `{"step_index":1,"type":"PLANNER_RESPONSE","status":"DONE","tool_calls":[{"name":"ask_question","args":{"question":"Enable\nOAuth2 PKCE flow?","options":["Yes","No"]}}]}` + "\n"
	_ = os.WriteFile(filepath.Join(logDir, "transcript.jsonl"), []byte(compact), 0o644)
	_ = os.WriteFile(filepath.Join(logDir, "transcript_full.jsonl"), []byte(full), 0o644)

	tr, err := p.ExtractTranscript(home, "", convID)
	if err != nil || len(tr.Messages) != 2 || len(tr.Messages[1].ToolCalls) != 1 {
		t.Fatalf("unexpected transcript: %+v err=%v", tr, err)
	}
	if tr.Messages[1].ToolCalls[0] != "ask_question: Enable OAuth2 PKCE flow?" {
		t.Fatalf("expected ask_question summary, got %q", tr.Messages[1].ToolCalls[0])
	}
}

func TestExtractStepIndex(t *testing.T) {
	cases := []struct {
		name   string
		line   string
		want   int
		wantOK bool
	}{
		{
			name:   "first_key_zero",
			line:   `{"step_index":0,"type":"USER_INPUT"}`,
			want:   0,
			wantOK: true,
		},
		{
			name:   "later_key_with_whitespace",
			line:   `{"type": "PLANNER_RESPONSE", "step_index" : 42, "status": "DONE"}`,
			want:   42,
			wantOK: true,
		},
		{
			name:   "ignores_escaped_and_nested_step_index",
			line:   `{"content":"literal \"step_index\": 999","tool_calls":[{"args":{"step_index":888}}],"step_index":7}`,
			want:   7,
			wantOK: true,
		},
		{
			name:   "negative_integer",
			line:   `{"step_index":-3,"type":"SYSTEM"}`,
			want:   -3,
			wantOK: true,
		},
		{
			name:   "unicode_escaped_key_fallback",
			line:   `{"step\u005findex":15,"type":"PLANNER_RESPONSE"}`,
			want:   15,
			wantOK: true,
		},
		{
			name:   "missing_top_level_step_index",
			line:   `{"content":"\"step_index\":12","nested":{"step_index":12}}`,
			want:   0,
			wantOK: false,
		},
		{
			name:   "invalid_non_object",
			line:   `[1,2,3]`,
			want:   0,
			wantOK: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := extractStepIndex([]byte(tc.line))
			if ok != tc.wantOK || got != tc.want {
				t.Fatalf("extractStepIndex(%s) = (%d, %v), want (%d, %v)", tc.line, got, ok, tc.want, tc.wantOK)
			}
		})
	}
}

func TestLoadFullSteps_NeededOnlyAndLastWins(t *testing.T) {
	dir := t.TempDir()
	full := strings.Join([]string{
		`{"step_index":0,"type":"USER_INPUT","content":"ignored zero"}`,
		`{"step_index":5,"type":"PLANNER_RESPONSE","content":"first attempt"}`,
		`{"step_index":6,"type":"PLANNER_RESPONSE","content":"ignored six"}`,
		`{"step_index":5,"type":"PLANNER_RESPONSE","content":"final attempt"}`,
		`{"content":"\"step_index\":9","nested":{"step_index":9}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(dir, "transcript_full.jsonl"), []byte(full), 0o644); err != nil {
		t.Fatal(err)
	}

	needed := map[int]struct{}{5: {}, 9: {}}
	got := loadFullSteps(dir, needed)
	if len(got) != 1 {
		t.Fatalf("expected only step 5 retained, got %d entries: %+v", len(got), got)
	}
	if !strings.Contains(got[5], `"final attempt"`) {
		t.Fatalf("expected last-wins entry for step 5, got %q", got[5])
	}
	if _, hasZero := got[0]; hasZero {
		t.Fatal("unneeded step 0 must not be retained")
	}
	if _, hasNine := got[9]; hasNine {
		t.Fatal("nested/string step_index 9 must not match")
	}
}

func TestExtractTranscript_NonTruncatedSkipsFullFile(t *testing.T) {
	p := New()
	home := t.TempDir()
	convID := "55555555-2222-3333-4444-555555555555"
	logDir := filepath.Join(home, ".gemini", "antigravity", "brain", convID, ".system_generated", "logs")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		t.Fatal(err)
	}

	compact := strings.Join([]string{
		`{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","content":"Quick check"}`,
		`{"step_index":1,"type":"PLANNER_RESPONSE","status":"DONE","content":"Compact answer"}`,
		`{"step_index":2,"type":"PLANNER_RESPONSE","status":"DONE","content":"Metadata only truncated","truncated_fields":["metadata"]}`,
	}, "\n") + "\n"
	// Make transcript_full.jsonl a directory so opening it would fail if attempted, and embed different content
	if err := os.WriteFile(filepath.Join(logDir, "transcript.jsonl"), []byte(compact), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(logDir, "transcript_full.jsonl"), []byte("CORRUPT{{{NOT_JSON\n"), 0o000); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(filepath.Join(logDir, "transcript_full.jsonl"), 0o644) }()

	tr, err := p.ExtractTranscript(home, "", convID)
	if err != nil {
		t.Fatalf("ExtractTranscript failed: %v", err)
	}
	if len(tr.Messages) != 2 {
		t.Fatalf("expected 2 messages, got %d: %+v", len(tr.Messages), tr.Messages)
	}
	if !strings.Contains(tr.Messages[1].Content, "Compact answer") {
		t.Fatalf("expected compact answer, got %q", tr.Messages[1].Content)
	}
}

func TestComputeTranscriptUsageCachedMultiTurn(t *testing.T) {
	p := New()
	home := t.TempDir()
	convID := "66666666-2222-3333-4444-555555555555"
	logDir := filepath.Join(home, ".gemini", "antigravity", "brain", convID, ".system_generated", "logs")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		t.Fatal(err)
	}
	lines := strings.Join([]string{
		`{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","content":"Start"}`,
		`{"step_index":1,"type":"PLANNER_RESPONSE","status":"DONE","input_tokens":17204,"cache_read_tokens":0,"output_tokens":100}`,
		`{"step_index":2,"source":"USER_EXPLICIT","type":"USER_INPUT","content":"Next"}`,
		`{"step_index":3,"type":"PLANNER_RESPONSE","status":"DONE","input_tokens":4802,"cache_read_tokens":17205,"output_tokens":200}`,
		`{"step_index":4,"source":"USER_EXPLICIT","type":"USER_INPUT","content":"Third"}`,
		`{"step_index":5,"type":"PLANNER_RESPONSE","status":"DONE","input_tokens":4895,"cache_read_tokens":26751,"cache_creation_input_tokens":500,"output_tokens":300}`,
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(logDir, "transcript.jsonl"), []byte(lines), 0o644); err != nil {
		t.Fatal(err)
	}

	usage, ok := p.ComputeTranscriptUsage(home, "", convID, 1000000)
	if !ok {
		t.Fatal("expected ComputeTranscriptUsage ok=true")
	}
	wantInput := 17204 + 4802 + 4895
	wantCacheRead := 17205 + 26751
	wantCacheWrite := 500
	wantOutput := 600
	wantLastCtx := 4895 + 26751 + 500
	wantCost := (float64(wantInput)*3.0 + float64(wantOutput)*15.0 + float64(wantCacheRead)*0.30 + float64(wantCacheWrite)*3.75) / 1000000.0
	if usage.InputTokens != wantInput || usage.CacheReadTokens != wantCacheRead || usage.CacheWriteTokens != wantCacheWrite ||
		usage.OutputTokens != wantOutput || usage.LastTurnContextTokens != wantLastCtx || usage.TurnCount != 3 {
		t.Fatalf("unexpected multi-turn usage: %+v", usage)
	}
	if math.Abs(usage.CostUSD-wantCost) > 1e-9 {
		t.Fatalf("CostUSD = %v, want %v", usage.CostUSD, wantCost)
	}
}

func TestReadSessionMetadataContextPctAndComputeUsage(t *testing.T) {
	p := New()
	home := t.TempDir()
	t.Setenv("HOME", home)

	convWithTitle := "77777777-2222-3333-4444-555555555555"
	logDirWithTitle := filepath.Join(home, ".gemini", "antigravity", "brain", convWithTitle, ".system_generated", "logs")
	if err := os.MkdirAll(logDirWithTitle, 0o755); err != nil {
		t.Fatal(err)
	}
	contentWithTitle := strings.Join([]string{
		`{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","content":"Build context bar"}`,
		`{"step_index":1,"type":"PLANNER_RESPONSE","status":"DONE","input_tokens":50000,"cache_read_tokens":200000,"output_tokens":100}`,
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(logDirWithTitle, "transcript.jsonl"), []byte(contentWithTitle), 0o644); err != nil {
		t.Fatal(err)
	}

	meta := p.ReadSessionMetadata(home, "", convWithTitle)
	if meta == nil || meta.Title != "Build context bar" || meta.ContextPct != 25 {
		t.Fatalf("expected title and ContextPct=25, got %+v", meta)
	}

	usage, ok := p.ComputeUsage(convWithTitle, "", "")
	if !ok || usage.InputTokens != 50000 || usage.CacheReadTokens != 200000 || usage.LastTurnContextTokens != 250000 || usage.ContextLimitTokens != 1000000 {
		t.Fatalf("ComputeUsage delegation mismatch: %+v ok=%v", usage, ok)
	}

	convNoTitle := "88888888-2222-3333-4444-555555555555"
	logDirNoTitle := filepath.Join(home, ".gemini", "antigravity", "brain", convNoTitle, ".system_generated", "logs")
	if err := os.MkdirAll(logDirNoTitle, 0o755); err != nil {
		t.Fatal(err)
	}
	contentNoTitle := `{"step_index":0,"type":"PLANNER_RESPONSE","status":"DONE","input_tokens":100000,"cache_read_tokens":50000,"cache_creation_input_tokens":20000}` + "\n"
	if err := os.WriteFile(filepath.Join(logDirNoTitle, "transcript.jsonl"), []byte(contentNoTitle), 0o644); err != nil {
		t.Fatal(err)
	}
	metaNoTitle := p.ReadSessionMetadata(home, "", convNoTitle)
	if metaNoTitle == nil || metaNoTitle.Title != "" || metaNoTitle.ContextPct != 17 {
		t.Fatalf("expected ContextPct=17 without title, got %+v", metaNoTitle)
	}
}

func TestInspectStatusUpdatesContextPctFromTranscript(t *testing.T) {
	p := New()
	home := t.TempDir()
	t.Setenv("HOME", home)

	convID := "99999999-2222-3333-4444-555555555555"
	logDir := filepath.Join(home, ".gemini", "antigravity", "brain", convID, ".system_generated", "logs")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		t.Fatal(err)
	}
	transcript := strings.Join([]string{
		`{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","content":"Check usage"}`,
		`{"step_index":1,"type":"PLANNER_RESPONSE","status":"DONE","input_tokens":40000,"cache_read_tokens":280000,"output_tokens":50}`,
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(logDir, "transcript.jsonl"), []byte(transcript), 0o644); err != nil {
		t.Fatal(err)
	}

	sess := &agent.Session{
		ID:       "antigravity:local:" + convID,
		Agent:    "antigravity",
		NativeID: convID,
		State:    agent.StateIdle,
	}
	if !p.InspectStatus(context.Background(), sess) {
		t.Fatal("expected InspectStatus to report changed=true")
	}
	if sess.ContextPct != 32 {
		t.Fatalf("sess.ContextPct = %d, want 32", sess.ContextPct)
	}
}

func TestComputeTranscriptUsageProfileAndCompositeSessionID(t *testing.T) {
	p := New()
	home := t.TempDir()
	t.Setenv("HOME", home)

	convID := "aaaaaaaa-1111-2222-3333-444444444444"
	logDir := filepath.Join(home, ".gemini-profiles", "work", "brain", convID, ".system_generated", "logs")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		t.Fatal(err)
	}
	transcript := strings.Join([]string{
		`{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","content":"Profile task"}`,
		`{"step_index":1,"type":"PLANNER_RESPONSE","status":"DONE","input_tokens":12000,"cache_read_tokens":88000,"output_tokens":400}`,
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(logDir, "transcript.jsonl"), []byte(transcript), 0o644); err != nil {
		t.Fatal(err)
	}

	usage, ok := p.ComputeTranscriptUsage(home, "", convID, 1000000)
	if !ok || usage.InputTokens != 12000 || usage.CacheReadTokens != 88000 || usage.LastTurnContextTokens != 100000 || usage.OutputTokens != 400 {
		t.Fatalf("profile ComputeTranscriptUsage mismatch: %+v ok=%v", usage, ok)
	}

	compUsage, ok := p.ComputeUsage("antigravity:myhost:"+convID, "", "")
	if !ok || compUsage.InputTokens != 12000 || compUsage.CacheReadTokens != 88000 || compUsage.LastTurnContextTokens != 100000 {
		t.Fatalf("composite ComputeUsage mismatch: %+v ok=%v", compUsage, ok)
	}
}

func TestTranscriptSymlinkRejectedAndHugeTokenClamped(t *testing.T) {
	p := New()
	home := t.TempDir()

	targetFile := filepath.Join(home, "outside.jsonl")
	if err := os.WriteFile(targetFile, []byte(`{"step_index":0,"type":"PLANNER_RESPONSE","input_tokens":200000,"cache_read_tokens":300000}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	symConvID := "bbbbbbbb-1111-2222-3333-444444444444"
	symLogDir := filepath.Join(home, ".gemini", "antigravity", "brain", symConvID, ".system_generated", "logs")
	if err := os.MkdirAll(symLogDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(targetFile, filepath.Join(symLogDir, "transcript.jsonl")); err != nil {
		t.Fatal(err)
	}

	symUsage, ok := p.ComputeTranscriptUsage(home, "", symConvID, 1000000)
	if !ok || symUsage.InputTokens != 0 || symUsage.CacheReadTokens != 0 || symUsage.LastTurnContextTokens != 0 {
		t.Fatalf("expected symlink transcript rejected in ComputeTranscriptUsage, got %+v ok=%v", symUsage, ok)
	}
	if symMeta := p.ReadSessionMetadata(home, "", symConvID); symMeta != nil && symMeta.ContextPct != 0 {
		t.Fatalf("expected symlink transcript rejected in ReadSessionMetadata, got %+v", symMeta)
	}

	hugeConvID := "cccccccc-1111-2222-3333-444444444444"
	hugeLogDir := filepath.Join(home, ".gemini", "antigravity", "brain", hugeConvID, ".system_generated", "logs")
	if err := os.MkdirAll(hugeLogDir, 0o755); err != nil {
		t.Fatal(err)
	}
	hugeLine := `{"step_index":0,"type":"PLANNER_RESPONSE","input_tokens":1e20,"cache_read_tokens":1e20,"cache_creation_input_tokens":1e20,"output_tokens":100}` + "\n"
	if err := os.WriteFile(filepath.Join(hugeLogDir, "transcript.jsonl"), []byte(hugeLine), 0o644); err != nil {
		t.Fatal(err)
	}

	hugeMeta := p.ReadSessionMetadata(home, "", hugeConvID)
	if hugeMeta == nil || hugeMeta.ContextPct != 100 {
		t.Fatalf("expected ContextPct=100 for huge token values, got %+v", hugeMeta)
	}
	hugeUsage, ok := p.ComputeTranscriptUsage(home, "", hugeConvID, 1000000)
	if !ok || hugeUsage.InputTokens <= 0 || hugeUsage.LastTurnContextTokens <= 0 || hugeUsage.CostUSD <= 0 || math.IsNaN(hugeUsage.CostUSD) || math.IsInf(hugeUsage.CostUSD, 0) {
		t.Fatalf("expected positive clamped usage for huge token values, got %+v ok=%v", hugeUsage, ok)
	}
}
