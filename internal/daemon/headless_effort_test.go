package daemon

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPopulateResolvedEffort_PrecedenceAndGuards(t *testing.T) {
	srv, _ := setupTestServer(t)
	tmpHome := t.TempDir()
	srv.homeDir = tmpHome
	cwd := t.TempDir()
	t.Setenv("CLAUDE_CODE_EFFORT_LEVEL", "")
	t.Setenv("CLAUDE_CONFIG_DIR", "")

	// Level 4: settings.json
	claudeDir := filepath.Join(cwd, ".claude")
	if err := os.MkdirAll(claudeDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(claudeDir, "settings.json"), []byte(`{"effortLevel":"low"}`), 0644); err != nil {
		t.Fatal(err)
	}

	nativeID := "55555555-5555-4555-8555-555555555555"
	sess := &Session{
		ID:         "claude-code:local:" + nativeID,
		NativeID:   nativeID,
		Agent:      "claude-code",
		Host:       "local",
		Cwd:        cwd,
		EngineType: EngineHeadless,
	}

	srv.populateResolvedModel(sess)
	if sess.ResolvedEffort != "low" {
		t.Fatalf("settings effort: got %q, want low", sess.ResolvedEffort)
	}

	// Level 3: transcript tail overrides settings
	projDir := filepath.Join(tmpHome, ".claude", "projects", encodeClaudeProjectDir(cwd))
	if err := os.MkdirAll(projDir, 0755); err != nil {
		t.Fatal(err)
	}
	transcriptPath := filepath.Join(projDir, nativeID+".jsonl")
	if err := os.WriteFile(transcriptPath, []byte(`{"type":"assistant","effort":"medium"}`+"\n"), 0644); err != nil {
		t.Fatal(err)
	}

	srv.populateResolvedModel(sess)
	if sess.ResolvedEffort != "medium" {
		t.Fatalf("transcript effort: got %q, want medium", sess.ResolvedEffort)
	}

	// Post-reset guard: MetadataUpdatedAt newer than transcript prefers settings
	sess.MetadataUpdatedAt = time.Now().Add(time.Minute)
	srv.populateResolvedModel(sess)
	if sess.ResolvedEffort != "low" {
		t.Fatalf("post-reset guard: got %q, want low", sess.ResolvedEffort)
	}
	sess.MetadataUpdatedAt = time.Time{}

	// Level 2: runtime effort overrides transcript
	srv.headless.SetRuntimeEffort(sess.ID, "high")
	srv.populateResolvedModel(sess)
	if sess.ResolvedEffort != "high" {
		t.Fatalf("runtime effort: got %q, want high", sess.ResolvedEffort)
	}

	// NotifyConfigChanged clears runtime effort
	srv.headless.NotifyConfigChanged(sess)
	srv.populateResolvedModel(sess)
	if sess.ResolvedEffort != "medium" {
		t.Fatalf("after NotifyConfigChanged: got %q, want medium", sess.ResolvedEffort)
	}

	// Level 1: explicit sess.Effort overrides everything
	srv.headless.SetRuntimeEffort(sess.ID, "high")
	sess.Effort = "xhigh"
	srv.populateResolvedModel(sess)
	if sess.ResolvedEffort != "xhigh" {
		t.Fatalf("explicit effort: got %q, want xhigh", sess.ResolvedEffort)
	}
}

func TestHeadlessRunner_MigrateSessionMigratesRuntimeEffort(t *testing.T) {
	h := NewHeadlessRunner(nil, nil)
	oldID := "claude-code:local:old-1"
	newID := "claude-code:local:new-1"
	h.SetRuntimeEffort(oldID, "xhigh")

	h.MigrateSession(oldID, newID)
	if got := h.GetRuntimeEffort(oldID); got != "" {
		t.Fatalf("oldID effort = %q, want empty", got)
	}
	if got := h.GetRuntimeEffort(newID); got != "xhigh" {
		t.Fatalf("newID effort = %q, want xhigh", got)
	}
}

func TestParseHeadlessStream_DetectsEffort(t *testing.T) {
	stream := strings.Join([]string{
		`{"type":"system","subtype":"init","model":"claude-opus-4-6","effortLevel":"medium"}`,
		`{"type":"assistant","perTurnEffort":"high","message":{"model":"claude-opus-4-6","content":"hi"}}`,
		`{"type":"assistant","effort":"xhigh","message":{"model":"claude-opus-4-6","content":"done"}}`,
		`{"type":"system","subtype":"init","effort":"default","effortLevel":"high"}`,
		`{"type":"assistant","effort":"default","perTurnEffort":"medium","message":{"model":"claude-opus-4-6","content":"ok"}}`,
		`{"type":"assistant","effort":"invalid-tier","perTurnEffort":"low","message":{"model":"claude-opus-4-6","content":"ok2"}}`,
		`{"type":"assistant","effort":"default","message":{"model":"claude-opus-4-6","content":"noop"}}`,
	}, "\n")

	var detected []string
	parseHeadlessStream("claude-code:local:s1", strings.NewReader(stream), streamParseHooks{
		onEffortDetected: func(e string) {
			detected = append(detected, e)
		},
	})

	want := []string{"medium", "high", "xhigh", "high", "medium", "low"}
	if len(detected) != len(want) {
		t.Fatalf("detected = %v, want %v", detected, want)
	}
	for i := range want {
		if detected[i] != want[i] {
			t.Fatalf("detected[%d] = %q, want %q", i, detected[i], want[i])
		}
	}
}

func TestPopulateResolvedEffort_AntigravityAndRemote(t *testing.T) {
	srv, _ := setupTestServer(t)

	agy := &Session{
		ID:             "antigravity:local:a1",
		Agent:          "antigravity",
		Host:           "local",
		Effort:         "high",
		ResolvedEffort: "high",
	}
	srv.populateResolvedModel(agy)
	if agy.ResolvedEffort != "" {
		t.Fatalf("antigravity ResolvedEffort = %q, want empty", agy.ResolvedEffort)
	}

	remote := &Session{
		ID:             "claude-code:remote-box:r1",
		Agent:          "claude-code",
		Host:           "remote-box",
		ResolvedEffort: "xhigh",
	}
	srv.populateResolvedModel(remote)
	if remote.ResolvedEffort != "xhigh" {
		t.Fatalf("remote ResolvedEffort = %q, want xhigh preserved", remote.ResolvedEffort)
	}
}
