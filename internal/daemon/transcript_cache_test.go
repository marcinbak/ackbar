package daemon

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"ackbar/internal/agent"
	"ackbar/internal/agents/antigravity"
	"ackbar/internal/agents/claude"
)

func TestTranscriptCache_HitWithoutDiskRead(t *testing.T) {
	db, err := InitDB(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("InitDB failed: %v", err)
	}
	defer db.Close()

	server := NewServer(db)
	_ = server.RegisterPlugin(antigravity.New())
	tempHome := t.TempDir()
	server.homeDir = tempHome

	origHome := os.Getenv("HOME")
	os.Setenv("HOME", tempHome)
	defer os.Setenv("HOME", origHome)

	convID := "conv-cache-test"
	logDir := filepath.Join(tempHome, ".gemini", "antigravity", "brain", convID, ".system_generated", "logs")
	if err := os.MkdirAll(logDir, 0755); err != nil {
		t.Fatalf("MkdirAll failed: %v", err)
	}

	jsonl := `{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","status":"DONE","created_at":"2026-11-12T00:00:00Z","content":"<USER_REQUEST>Initial prompt</USER_REQUEST>"}
{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","created_at":"2026-11-12T00:00:01Z","content":"Initial reply"}
`
	logPath := filepath.Join(logDir, "transcript.jsonl")
	if err := os.WriteFile(logPath, []byte(jsonl), 0644); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}

	// First extraction: cold load, populates cache
	t1, err := server.ExtractTranscript("antigravity", convID, "/workspace")
	if err != nil {
		t.Fatalf("ExtractTranscript cold failed: %v", err)
	}
	if len(t1.Messages) != 2 {
		t.Fatalf("expected 2 messages, got %d", len(t1.Messages))
	}

	// Verify it was placed into server transcript cache
	cached, ok := server.getCachedTranscript("antigravity", convID, "/workspace")
	if !ok || len(cached) != 2 {
		t.Fatalf("expected 2 cached messages, got ok=%v len=%d", ok, len(cached))
	}

	// Overwrite underlying file with corrupt content while preserving exact file size and modTime
	info, err := os.Stat(logPath)
	if err != nil {
		t.Fatalf("Stat failed: %v", err)
	}
	corruptBytes := make([]byte, info.Size())
	for i := range corruptBytes {
		corruptBytes[i] = 'X'
	}
	if err := os.WriteFile(logPath, corruptBytes, 0644); err != nil {
		t.Fatalf("Write corrupt file failed: %v", err)
	}
	_ = os.Chtimes(logPath, info.ModTime(), info.ModTime())

	// Second extraction: should hit cache and succeed without reading corrupt disk content
	t2, err := server.ExtractTranscript("antigravity", convID, "/workspace")
	if err != nil {
		t.Fatalf("ExtractTranscript warm failed: %v", err)
	}
	if len(t2.Messages) != 2 || t2.Messages[0].Content != "Initial prompt" {
		t.Fatalf("expected cached transcript, got: %+v", t2.Messages)
	}
}

func TestTranscriptCache_IncrementalClaudeAppend(t *testing.T) {
	db, err := InitDB(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("InitDB failed: %v", err)
	}
	defer db.Close()

	server := NewServer(db)
	_ = server.RegisterPlugin(antigravity.New())
	tempHome := t.TempDir()
	server.homeDir = tempHome

	origHome := os.Getenv("HOME")
	os.Setenv("HOME", tempHome)
	defer os.Setenv("HOME", origHome)

	nativeID := "claude-sess-incr-1"
	cwd := "/Users/test/project"
	sanitizedDir := "-Users-test-project"
	logDir := filepath.Join(tempHome, ".claude", "projects", sanitizedDir)
	if err := os.MkdirAll(logDir, 0755); err != nil {
		t.Fatalf("MkdirAll failed: %v", err)
	}
	logPath := filepath.Join(logDir, nativeID+".jsonl")

	initialLines := `{"type":"user","message":{"role":"user","content":"First question"}}
{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"First answer"}]}}
`
	if err := os.WriteFile(logPath, []byte(initialLines), 0644); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}

	t1, err := server.ExtractTranscript("claude-code", nativeID, cwd)
	if err != nil {
		t.Fatalf("ExtractTranscript failed: %v", err)
	}
	if len(t1.Messages) != 2 {
		t.Fatalf("expected 2 messages, got %d", len(t1.Messages))
	}

	// Sleep briefly so file modtime strictly advances
	time.Sleep(20 * time.Millisecond)

	appendLines := `{"type":"user","message":{"role":"user","content":"Second question"}}
{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"Second answer"}]}}
`
	f, err := os.OpenFile(logPath, os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		t.Fatalf("OpenFile append failed: %v", err)
	}
	if _, err := f.WriteString(appendLines); err != nil {
		t.Fatalf("WriteString failed: %v", err)
	}
	_ = f.Close()

	t2, err := server.ExtractTranscript("claude-code", nativeID, cwd)
	if err != nil {
		t.Fatalf("ExtractTranscript incremental failed: %v", err)
	}
	if len(t2.Messages) != 4 {
		t.Fatalf("expected 4 messages after append, got %d", len(t2.Messages))
	}
	if t2.Messages[2].Content != "Second question" || t2.Messages[3].Content != "Second answer" {
		t.Fatalf("unexpected appended messages: %+v", t2.Messages[2:])
	}

	// Sleep briefly so file modtime strictly advances
	time.Sleep(20 * time.Millisecond)

	// Append a synthetic meta line and a valid third exchange; the meta line must be filtered out
	appendSynthetic := `{"type":"user","isMeta":true,"message":{"role":"user","content":"<task-notification>synthetic</task-notification>"}}
{"type":"user","message":{"role":"user","content":"Third question"}}
{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"Third answer"}]}}
`
	f2, err := os.OpenFile(logPath, os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		t.Fatalf("OpenFile append 2 failed: %v", err)
	}
	if _, err := f2.WriteString(appendSynthetic); err != nil {
		t.Fatalf("WriteString failed: %v", err)
	}
	_ = f2.Close()

	t3, err := server.ExtractTranscript("claude-code", nativeID, cwd)
	if err != nil {
		t.Fatalf("ExtractTranscript incremental 2 failed: %v", err)
	}
	if len(t3.Messages) != 6 {
		t.Fatalf("expected 6 messages after filtering synthetic meta line, got %d", len(t3.Messages))
	}
	if t3.Messages[4].Content != "Third question" || t3.Messages[5].Content != "Third answer" {
		t.Fatalf("unexpected appended messages: %+v", t3.Messages[4:])
	}
}

type transcriptMockProvider struct {
	MockProvider
	agentName string
	messages  []TranscriptMessage
}

func (p *transcriptMockProvider) Agent() string {
	return p.agentName
}

func (p *transcriptMockProvider) ExtractTranscript(home, cwd, nativeID string) ([]TranscriptMessage, error) {
	return p.messages, nil
}

func TestHandleSessionTranscript_NDJSONReverseOrder(t *testing.T) {
	db, err := InitDB(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("InitDB failed: %v", err)
	}
	defer db.Close()

	server := NewServer(db)
	_ = server.RegisterPlugin(antigravity.New())
	mockMsgs := []TranscriptMessage{
		{Role: "user", Content: "Prompt 0"},
		{Role: "assistant", Content: "Answer 1"},
		{Role: "user", Content: "Prompt 2"},
	}
	server.RegisterProvider(&transcriptMockProvider{
		agentName: "mock-stream",
		messages:  mockMsgs,
	})

	sessID := "mock-stream:local:stream-sess-1"
	if err := db.SaveSession(&Session{
		ID:       sessID,
		Agent:    "mock-stream",
		Host:     "local",
		NativeID: "stream-sess-1",
		Cwd:      "/tmp",
	}); err != nil {
		t.Fatalf("SaveSession failed: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/v1/sessions/transcript?id="+sessID+"&format=ndjson", nil)
	w := httptest.NewRecorder()
	server.Mux().ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	contentType := w.Header().Get("Content-Type")
	if !strings.Contains(contentType, "application/x-ndjson") {
		t.Fatalf("expected application/x-ndjson content type, got %s", contentType)
	}

	lines := strings.Split(strings.TrimSpace(w.Body.String()), "\n")
	if len(lines) != 4 {
		t.Fatalf("expected 4 NDJSON lines (1 meta + 3 msgs), got %d: %s", len(lines), w.Body.String())
	}

	// Line 1: Meta
	var meta map[string]interface{}
	if err := json.Unmarshal([]byte(lines[0]), &meta); err != nil {
		t.Fatalf("failed to unmarshal meta: %v", err)
	}
	if meta["type"] != "meta" || int(meta["total"].(float64)) != 3 {
		t.Fatalf("unexpected meta: %+v", meta)
	}

	// Lines 2-4: Messages in reverse order (msg 2, msg 1, msg 0)
	expectedIndices := []int{2, 1, 0}
	for i, expIdx := range expectedIndices {
		var item struct {
			Type    string            `json:"type"`
			Index   int               `json:"index"`
			Message TranscriptMessage `json:"message"`
		}
		if err := json.Unmarshal([]byte(lines[i+1]), &item); err != nil {
			t.Fatalf("failed to unmarshal item %d: %v", i, err)
		}
		if item.Type != "msg" || item.Index != expIdx {
			t.Fatalf("line %d: expected msg index %d, got %d (%+v)", i+1, expIdx, item.Index, item)
		}
		if item.Message.Content != mockMsgs[expIdx].Content {
			t.Fatalf("line %d: expected content %q, got %q", i+1, mockMsgs[expIdx].Content, item.Message.Content)
		}
	}
}

func TestHandleSessionTranscript_IncludeFormats(t *testing.T) {
	db, err := InitDB(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("InitDB failed: %v", err)
	}
	defer db.Close()

	server := NewServer(db)
	_ = server.RegisterPlugin(antigravity.New())
	server.RegisterProvider(&transcriptMockProvider{
		agentName: "mock-formats",
		messages: []TranscriptMessage{
			{Role: "user", Content: "Hello world"},
		},
	})

	sessID := "mock-formats:local:sess-formats"
	_ = db.SaveSession(&Session{
		ID:       sessID,
		Agent:    "mock-formats",
		Host:     "local",
		NativeID: "sess-formats",
		Cwd:      "/tmp",
	})

	// include_formats=false
	req1 := httptest.NewRequest(http.MethodGet, "/v1/sessions/transcript?id="+sessID+"&format=json&include_formats=false", nil)
	w1 := httptest.NewRecorder()
	server.Mux().ServeHTTP(w1, req1)

	var payload1 map[string]interface{}
	if err := json.Unmarshal(w1.Body.Bytes(), &payload1); err != nil {
		t.Fatalf("Unmarshal payload1 failed: %v", err)
	}
	if ansi, _ := payload1["ansi"].(string); ansi != "" {
		t.Fatalf("expected empty ansi when include_formats=false, got %q", ansi)
	}
	if md, _ := payload1["markdown"].(string); md != "" {
		t.Fatalf("expected empty markdown when include_formats=false, got %q", md)
	}

	// include_formats omitted (default true)
	req2 := httptest.NewRequest(http.MethodGet, "/v1/sessions/transcript?id="+sessID+"&format=json", nil)
	w2 := httptest.NewRecorder()
	server.Mux().ServeHTTP(w2, req2)

	var payload2 map[string]interface{}
	if err := json.Unmarshal(w2.Body.Bytes(), &payload2); err != nil {
		t.Fatalf("Unmarshal payload2 failed: %v", err)
	}
	if ansi, _ := payload2["ansi"].(string); !strings.Contains(ansi, "Hello world") {
		t.Fatalf("expected formatted ansi, got %q", ansi)
	}
}

func TestResolveGitBranch_PureGo(t *testing.T) {
	// 1. Missing directory -> empty string immediately
	missingDir := filepath.Join(t.TempDir(), "does-not-exist-dir")
	if branch := ResolveGitBranch(missingDir); branch != "" {
		t.Fatalf("expected empty branch for missing dir, got %q", branch)
	}

	// 2. Non-git directory -> empty string
	nonGitDir := t.TempDir()
	if branch := ResolveGitBranch(nonGitDir); branch != "" {
		t.Fatalf("expected empty branch for non-git dir, got %q", branch)
	}

	// 3. Regular git directory with ref: refs/heads/feature-alpha
	gitRepoDir := t.TempDir()
	dotGit := filepath.Join(gitRepoDir, ".git")
	if err := os.MkdirAll(dotGit, 0755); err != nil {
		t.Fatalf("MkdirAll failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dotGit, "HEAD"), []byte("ref: refs/heads/feature-alpha\n"), 0644); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}
	subDir := filepath.Join(gitRepoDir, "sub", "pkg")
	if err := os.MkdirAll(subDir, 0755); err != nil {
		t.Fatalf("MkdirAll sub failed: %v", err)
	}
	if branch := ResolveGitBranch(subDir); branch != "feature-alpha" {
		t.Fatalf("expected feature-alpha from ancestor .git walk, got %q", branch)
	}

	// 4. Git worktree with gitdir reference
	wtDir := t.TempDir()
	adminGitDir := filepath.Join(t.TempDir(), "main-repo", ".git", "worktrees", "wt-1")
	if err := os.MkdirAll(adminGitDir, 0755); err != nil {
		t.Fatalf("MkdirAll adminGitDir failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(adminGitDir, "HEAD"), []byte("ref: refs/heads/perf/wt-test\n"), 0644); err != nil {
		t.Fatalf("WriteFile admin HEAD failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(wtDir, ".git"), []byte("gitdir: "+adminGitDir+"\n"), 0644); err != nil {
		t.Fatalf("WriteFile worktree .git failed: %v", err)
	}
	if branch := ResolveGitBranch(wtDir); branch != "perf/wt-test" {
		t.Fatalf("expected perf/wt-test from worktree gitdir, got %q", branch)
	}
}

func TestGetSessionByAlias(t *testing.T) {
	db, err := InitDB(filepath.Join(t.TempDir(), "alias-test.db"))
	if err != nil {
		t.Fatalf("InitDB failed: %v", err)
	}
	defer db.Close()

	uuidPart := "88887777-6666-5555-4444-333322221111"
	fullID := "antigravity:local:" + uuidPart
	s := &Session{
		ID:       fullID,
		Agent:    "antigravity",
		Host:     "local",
		NativeID: "native-conv-999",
		OldID:    "old-conv-555",
	}
	if err := db.SaveSession(s); err != nil {
		t.Fatalf("SaveSession failed: %v", err)
	}

	// Lookup by exact ID
	s1, err := db.GetSessionByAlias(fullID)
	if err != nil || s1 == nil || s1.ID != fullID {
		t.Fatalf("lookup by full ID failed: %v, %+v", err, s1)
	}

	// Lookup by NativeID
	s2, err := db.GetSessionByAlias("native-conv-999")
	if err != nil || s2 == nil || s2.ID != fullID {
		t.Fatalf("lookup by NativeID failed: %v, %+v", err, s2)
	}

	// Lookup by OldID
	s3, err := db.GetSessionByAlias("old-conv-555")
	if err != nil || s3 == nil || s3.ID != fullID {
		t.Fatalf("lookup by OldID failed: %v, %+v", err, s3)
	}

	// Lookup by suffix UUID
	s4, err := db.GetSessionByAlias(uuidPart)
	if err != nil || s4 == nil || s4.ID != fullID {
		t.Fatalf("lookup by UUID suffix failed: %v, %+v", err, s4)
	}
}

func TestRemoteHostProxy_SuggestionsAndConfig_NoPanic(t *testing.T) {
	db, err := InitDB(filepath.Join(t.TempDir(), "proxy-test.db"))
	if err != nil {
		t.Fatalf("InitDB failed: %v", err)
	}
	defer db.Close()

	peerServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/config") {
			_, _ = w.Write([]byte(`{"agent":"claude-code","model":"claude-3-5-sonnet"}`))
		} else if strings.HasSuffix(r.URL.Path, "/suggestions") {
			_, _ = w.Write([]byte(`{"suggestions":["deploy","test"]}`))
		} else {
			http.NotFound(w, r)
		}
	}))
	defer peerServer.Close()

	if err := db.SaveHost(&HostRecord{
		Name: "remote-box",
		URL:  peerServer.URL,
	}); err != nil {
		t.Fatalf("SaveHost failed: %v", err)
	}

	server := NewServer(db)
	_ = server.RegisterPlugin(antigravity.New())

	remoteSessionID := "claude-code:remote-box:11111111-1111-1111-1111-111111111111"

	reqConfig := httptest.NewRequest(http.MethodPost, "/v1/sessions/"+remoteSessionID+"/config", strings.NewReader(`{"model":"claude-3-5-sonnet"}`))
	wConfig := httptest.NewRecorder()
	server.Mux().ServeHTTP(wConfig, reqConfig)
	if wConfig.Code != http.StatusOK {
		t.Fatalf("config proxy expected 200, got %d: %s", wConfig.Code, wConfig.Body.String())
	}
	if !strings.Contains(wConfig.Body.String(), "claude-3-5-sonnet") {
		t.Fatalf("config proxy unexpected body: %s", wConfig.Body.String())
	}

	reqSug := httptest.NewRequest(http.MethodGet, "/v1/sessions/"+remoteSessionID+"/suggestions?kind=prompt", nil)
	wSug := httptest.NewRecorder()
	server.Mux().ServeHTTP(wSug, reqSug)
	if wSug.Code != http.StatusOK {
		t.Fatalf("suggestions proxy expected 200, got %d: %s", wSug.Code, wSug.Body.String())
	}
	if !strings.Contains(wSug.Body.String(), "deploy") {
		t.Fatalf("suggestions proxy unexpected body: %s", wSug.Body.String())
	}
}

func TestTranscriptCache_ConcurrentExtractTranscript_Race(t *testing.T) {
	db, err := InitDB(filepath.Join(t.TempDir(), "race-test.db"))
	if err != nil {
		t.Fatalf("InitDB failed: %v", err)
	}
	defer db.Close()

	server := NewServer(db)
	_ = server.RegisterPlugin(antigravity.New())
	tempHome := t.TempDir()
	server.homeDir = tempHome

	origHome := os.Getenv("HOME")
	os.Setenv("HOME", tempHome)
	defer os.Setenv("HOME", origHome)

	nativeID := "claude-race-sess-1"
	cwd := "/Users/test/race-project"
	sanitizedDir := "-Users-test-race-project"
	logDir := filepath.Join(tempHome, ".claude", "projects", sanitizedDir)
	if err := os.MkdirAll(logDir, 0755); err != nil {
		t.Fatalf("MkdirAll failed: %v", err)
	}
	logPath := filepath.Join(logDir, nativeID+".jsonl")

	initial := `{"type":"user","message":{"role":"user","content":"Initial prompt"}}
{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"Initial response"}]}}
`
	if err := os.WriteFile(logPath, []byte(initial), 0644); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}

	const numReaders = 8
	var wg sync.WaitGroup
	stopCh := make(chan struct{})

	for i := 0; i < numReaders; i++ {
		wg.Add(1)
		go func(readerID int) {
			defer wg.Done()
			for {
				select {
				case <-stopCh:
					return
				default:
					res, err := server.ExtractTranscript("claude-code", nativeID, cwd)
					if err != nil {
						t.Errorf("reader %d: ExtractTranscript failed: %v", readerID, err)
						return
					}
					if len(res.Messages) < 2 {
						t.Errorf("reader %d: expected >= 2 messages, got %d", readerID, len(res.Messages))
						return
					}
					for _, m := range res.Messages {
						_ = m.Role
						_ = m.Content
						for _, tc := range m.ToolCalls {
							_ = tc
						}
					}
					time.Sleep(1 * time.Millisecond)
				}
			}
		}(i)
	}

	for round := 0; round < 10; round++ {
		time.Sleep(10 * time.Millisecond)
		appendData := fmt.Sprintf(`{"type":"user","message":{"role":"user","content":"User prompt %d"}}
{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"Assistant reply %d"}]}}
`, round, round)
		f, err := os.OpenFile(logPath, os.O_APPEND|os.O_WRONLY, 0644)
		if err == nil {
			_, _ = f.WriteString(appendData)
			_ = f.Close()
		}
	}

	close(stopCh)
	wg.Wait()
}

func TestTranscriptCache_IncrementalAppendPreservesToolNamesForAskUserQuestion(t *testing.T) {
	db, err := InitDB(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("InitDB failed: %v", err)
	}
	defer db.Close()

	server := NewServer(db)
	tempHome := t.TempDir()
	server.homeDir = tempHome

	origHome := os.Getenv("HOME")
	os.Setenv("HOME", tempHome)
	defer os.Setenv("HOME", origHome)

	nativeID := "claude-sess-qa-incr-1"
	cwd := "/Users/test/project-qa"
	sanitizedDir := "-Users-test-project-qa"
	logDir := filepath.Join(tempHome, ".claude", "projects", sanitizedDir)
	if err := os.MkdirAll(logDir, 0755); err != nil {
		t.Fatalf("MkdirAll failed: %v", err)
	}
	logPath := filepath.Join(logDir, nativeID+".jsonl")

	now := time.Now().UTC().Format(time.RFC3339)
	initialLines := strings.Join([]string{
		`{"type":"user","timestamp":"` + now + `","message":{"role":"user","content":"Set up storage"}}`,
		`{"type":"assistant","timestamp":"` + now + `","message":{"role":"assistant","content":[{"type":"text","text":"Before question"},{"type":"tool_use","id":"toolu_q_inc","name":"AskUserQuestion","input":{"questions":[{"question":"Which DB?"}]}}]}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(logPath, []byte(initialLines), 0644); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}

	t1, err := server.ExtractTranscript("claude-code", nativeID, cwd)
	if err != nil {
		t.Fatalf("ExtractTranscript initial failed: %v", err)
	}
	if len(t1.Messages) != 2 {
		t.Fatalf("expected 2 initial messages, got %d: %+v", len(t1.Messages), t1.Messages)
	}

	time.Sleep(20 * time.Millisecond)

	appendLines := strings.Join([]string{
		`{"type":"user","timestamp":"` + now + `","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_q_inc","content":"User has answered your questions: \"Which DB?\"=\"Postgres\". You can now continue."}]},"toolUseResult":{"answers":{"Which DB?":"Postgres"}}}`,
		`{"type":"assistant","timestamp":"` + now + `","message":{"role":"assistant","content":[{"type":"text","text":"After question"}]}}`,
	}, "\n") + "\n"
	f, err := os.OpenFile(logPath, os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		t.Fatalf("OpenFile append failed: %v", err)
	}
	if _, err := f.WriteString(appendLines); err != nil {
		t.Fatalf("WriteString failed: %v", err)
	}
	_ = f.Close()

	t2, err := server.ExtractTranscript("claude-code", nativeID, cwd)
	if err != nil {
		t.Fatalf("ExtractTranscript incremental failed: %v", err)
	}
	if len(t2.Messages) != 4 {
		t.Fatalf("expected 4 messages (prompt, pre-Q, answer, post-Q), got %d: %+v", len(t2.Messages), t2.Messages)
	}
	if t2.Messages[1].Role != "assistant" || t2.Messages[1].Content != "Before question" {
		t.Fatalf("unexpected pre-question bubble: %+v", t2.Messages[1])
	}
	if t2.Messages[2].Role != "user" || !strings.Contains(t2.Messages[2].Content, "Postgres") {
		t.Fatalf("expected recovered AskUserQuestion answer user bubble, got: %+v", t2.Messages[2])
	}
	if t2.Messages[3].Role != "assistant" || t2.Messages[3].Content != "After question" {
		t.Fatalf("expected separate post-question assistant bubble, got: %+v", t2.Messages[3])
	}
}

type countingClaudePlugin struct {
	*claude.Plugin
	extractCalls atomic.Int32
	statCalls    atomic.Int32
}

func (p *countingClaudePlugin) StatTranscript(homeDir, cwd, nativeID string) (string, int64, int64, error) {
	p.statCalls.Add(1)
	return p.Plugin.StatTranscript(homeDir, cwd, nativeID)
}

func (p *countingClaudePlugin) ExtractTranscript(homeDir, cwd, nativeID string) (*agent.Transcript, error) {
	p.extractCalls.Add(1)
	return p.Plugin.ExtractTranscript(homeDir, cwd, nativeID)
}

func TestTranscriptCache_ChecklistSeeder(t *testing.T) {
	db, err := InitDB(filepath.Join(t.TempDir(), "checklist-seed.db"))
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	defer db.Close()

	spy := &countingClaudePlugin{Plugin: claude.New()}
	srv, err := NewServerWithPlugins(db, spy)
	if err != nil {
		t.Fatalf("NewServerWithPlugins: %v", err)
	}
	tempHome := t.TempDir()
	srv.homeDir = tempHome
	t.Setenv("HOME", tempHome)

	cwd := filepath.Join(tempHome, "repo")
	projDir := filepath.Join(tempHome, ".claude", "projects", encodeClaudeProjectDir(cwd))
	if err := os.MkdirAll(projDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// 1. Brand-new session ENOENT fast-path: Stat fails -> 0 ExtractTranscript calls.
	newNativeID := "11111111-1111-4111-8111-111111111111"
	newSess := &Session{ID: "claude-code:local:" + newNativeID, Agent: "claude-code", NativeID: newNativeID, Cwd: cwd}
	items, cleared, high := srv.headless.seedChecklistFromTranscript(newSess)
	if len(items) != 0 || cleared || high != 0 {
		t.Fatalf("new session seed = (%+v, %v, %d), want empty", items, cleared, high)
	}
	if spy.statCalls.Load() == 0 || spy.extractCalls.Load() != 0 {
		t.Fatalf("expected ENOENT fast-path stat>0 extract=0, got stat=%d extract=%d", spy.statCalls.Load(), spy.extractCalls.Load())
	}

	// 2. Cold miss + cache population.
	nativeID := "22222222-2222-4222-8222-222222222222"
	logPath := filepath.Join(projDir, nativeID+".jsonl")
	now := time.Now().UTC().Format(time.RFC3339)
	turn1 := strings.Join([]string{
		`{"type":"user","timestamp":"` + now + `","message":{"role":"user","content":"Start work with a detailed checklist"}}`,
		`{"type":"assistant","timestamp":"` + now + `","message":{"content":[{"type":"tool_use","id":"tc_1","name":"TaskCreate","input":{"subject":"Alpha"}},{"type":"tool_use","id":"tc_2","name":"TaskCreate","input":{"subject":"Beta"}},{"type":"tool_use","id":"tu_del","name":"TaskUpdate","input":{"taskId":"2","status":"deleted"}}]}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(logPath, []byte(turn1), 0o644); err != nil {
		t.Fatal(err)
	}

	sess := &Session{ID: "claude-code:local:" + nativeID, Agent: "claude-code", NativeID: nativeID, Cwd: cwd}
	items, cleared, high = srv.headless.seedChecklistFromTranscript(sess)
	if len(items) != 1 || items[0].ID != "1" || items[0].Title != "Alpha" || cleared || high != 2 {
		t.Fatalf("cold seed = (%+v, %v, %d)", items, cleared, high)
	}
	if got := spy.extractCalls.Load(); got != 1 {
		t.Fatalf("expected 1 cold ExtractTranscript call, got %d", got)
	}

	// 3. Warm exact hit (zero re-parse) + returned slice clone safety.
	items2, cleared2, high2 := srv.headless.seedChecklistFromTranscript(sess)
	if len(items2) != 1 || items2[0].Title != "Alpha" || cleared2 || high2 != 2 || spy.extractCalls.Load() != 1 {
		t.Fatalf("warm seed = (%+v, %v, %d) extract=%d", items2, cleared2, high2, spy.extractCalls.Load())
	}
	items2[0].Title = "MutatedTitle"
	itemsCheck, _, _, hit := srv.getCachedTranscriptChecklist("claude-code", nativeID, cwd)
	if !hit || len(itemsCheck) != 1 || itemsCheck[0].Title != "Alpha" {
		t.Fatalf("cache checklist must be cloned: hit=%v items=%+v", hit, itemsCheck)
	}

	// 4. Incremental append hit (zero full ExtractTranscript).
	time.Sleep(20 * time.Millisecond)
	turn2 := strings.Join([]string{
		`{"type":"user","timestamp":"` + now + `","message":{"role":"user","content":"Continue"}}`,
		`{"type":"assistant","timestamp":"` + now + `","message":{"content":[{"type":"tool_use","id":"tu_done","name":"TaskUpdate","input":{"taskId":"1","status":"completed"}},{"type":"tool_use","id":"tc_3","name":"TaskCreate","input":{"subject":"Gamma"}}]}}`,
	}, "\n") + "\n"
	f, err := os.OpenFile(logPath, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(turn2); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()

	items3, cleared3, high3 := srv.headless.seedChecklistFromTranscript(sess)
	if spy.extractCalls.Load() != 1 {
		t.Fatalf("incremental append must not trigger full ExtractTranscript, got %d", spy.extractCalls.Load())
	}
	if len(items3) != 2 || items3[0].Status != agent.ChecklistDone || items3[1].ID != "3" || items3[1].Title != "Gamma" || cleared3 || high3 != 3 {
		t.Fatalf("incremental seed = (%+v, %v, %d)", items3, cleared3, high3)
	}

	// 5a. Rewind/truncation back to turn1 invalidates cache and re-parses cleanly.
	time.Sleep(20 * time.Millisecond)
	if err := os.WriteFile(logPath, []byte(turn1), 0o644); err != nil {
		t.Fatal(err)
	}
	items4, cleared4, high4 := srv.headless.seedChecklistFromTranscript(sess)
	if spy.extractCalls.Load() != 2 {
		t.Fatalf("truncation rewind must re-parse once, got extract=%d", spy.extractCalls.Load())
	}
	if len(items4) != 1 || items4[0].ID != "1" || cleared4 || high4 != 2 {
		t.Fatalf("rewind seed = (%+v, %v, %d)", items4, cleared4, high4)
	}

	// 5b. Truncation to empty file evicts cache without returning stale checklist.
	time.Sleep(20 * time.Millisecond)
	if err := os.WriteFile(logPath, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	items5, cleared5, high5 := srv.headless.seedChecklistFromTranscript(sess)
	if len(items5) != 0 || cleared5 || high5 != 0 {
		t.Fatalf("empty truncated file should return empty seed, got (%+v, %v, %d)", items5, cleared5, high5)
	}

	// 6. Custom AccountID fallback delegates to accCfgDir loop.
	accDir := filepath.Join(tempHome, "custom-claude-acct")
	accProjDir := filepath.Join(accDir, "projects", encodeClaudeProjectDir(cwd))
	if err := os.MkdirAll(accProjDir, 0o755); err != nil {
		t.Fatal(err)
	}
	accNativeID := "33333333-3333-4333-8333-333333333333"
	accJSONL := strings.Join([]string{
		`{"type":"user","timestamp":"` + now + `","message":{"role":"user","content":"Account task"}}`,
		`{"type":"assistant","timestamp":"` + now + `","message":{"content":[{"type":"tool_use","id":"tc_acc","name":"TaskCreate","input":{"subject":"AccountTask"}}]}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(accProjDir, accNativeID+".jsonl"), []byte(accJSONL), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveAccount(&AgentAccount{ID: "claude-code:work", Agent: "claude-code", Name: "work", ConfigDir: accDir}); err != nil {
		t.Fatal(err)
	}
	accSess := &Session{ID: "claude-code:local:" + accNativeID, Agent: "claude-code", NativeID: accNativeID, Cwd: cwd, AccountID: "claude-code:work"}
	accItems, accCleared, accHigh := srv.headless.seedChecklistFromTranscript(accSess)
	if len(accItems) != 1 || accItems[0].Title != "AccountTask" || accCleared || accHigh != 1 {
		t.Fatalf("custom AccountID fallback seed = (%+v, %v, %d)", accItems, accCleared, accHigh)
	}
}

type subagentSpyMockProvider struct {
	MockProvider
	agentName    string
	messages     []TranscriptMessage
	subagentHits atomic.Int32
}

func (p *subagentSpyMockProvider) Agent() string {
	return p.agentName
}

func (p *subagentSpyMockProvider) ExtractTranscript(home, cwd, nativeID string) ([]TranscriptMessage, error) {
	return p.messages, nil
}

func (p *subagentSpyMockProvider) ListSubagents(home, cwd, nativeID string) ([]*ActiveSubagent, error) {
	p.subagentHits.Add(1)
	return []*ActiveSubagent{
		{ID: "sub-1", Name: "Worker", State: "running"},
	}, nil
}

func TestHandleSessionTranscript_NDJSONTailBeforeAndIncludeSubagents(t *testing.T) {
	db, err := InitDB(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("InitDB failed: %v", err)
	}
	defer db.Close()

	server := NewServer(db)
	_ = server.RegisterPlugin(antigravity.New())

	const totalMsgs = 60
	longContent := strings.Repeat("Z", 12000)
	msgs := make([]TranscriptMessage, totalMsgs)
	for i := 0; i < totalMsgs; i++ {
		role := "user"
		if i%2 == 1 {
			role = "assistant"
		}
		content := fmt.Sprintf("Message %d", i)
		if i == totalMsgs-1 || i == 15 {
			content = fmt.Sprintf("Long %d %s", i, longContent)
		}
		msgs[i] = TranscriptMessage{Role: role, Content: content}
	}

	spy := &subagentSpyMockProvider{
		agentName: "mock-paged",
		messages:  msgs,
	}
	server.RegisterProvider(spy)

	sessID := "mock-paged:local:paged-1"
	if err := db.SaveSession(&Session{
		ID:       sessID,
		Agent:    "mock-paged",
		Host:     "local",
		NativeID: "paged-1",
		Cwd:      "/tmp",
	}); err != nil {
		t.Fatalf("SaveSession failed: %v", err)
	}

	parseNDJSON := func(body string) (map[string]interface{}, []int, []TranscriptMessage) {
		t.Helper()
		lines := strings.Split(strings.TrimSpace(body), "\n")
		if len(lines) < 1 {
			t.Fatalf("empty NDJSON response")
		}
		var meta map[string]interface{}
		if err := json.Unmarshal([]byte(lines[0]), &meta); err != nil {
			t.Fatalf("invalid meta JSON: %v", err)
		}
		indices := make([]int, 0, len(lines)-1)
		outMsgs := make([]TranscriptMessage, 0, len(lines)-1)
		for _, line := range lines[1:] {
			var item struct {
				Type    string            `json:"type"`
				Index   int               `json:"index"`
				Message TranscriptMessage `json:"message"`
			}
			if err := json.Unmarshal([]byte(line), &item); err != nil {
				t.Fatalf("invalid msg JSON: %v", err)
			}
			indices = append(indices, item.Index)
			outMsgs = append(outMsgs, item.Message)
		}
		return meta, indices, outMsgs
	}

	// 1. tail=25 & include_subagents=false: skips ListSubagents, omits subagent keys, streams 59..35 untruncated
	reqTail := httptest.NewRequest(http.MethodGet, "/v1/sessions/transcript?id="+sessID+"&format=ndjson&tail=25&include_subagents=false", nil)
	wTail := httptest.NewRecorder()
	server.Mux().ServeHTTP(wTail, reqTail)
	if wTail.Code != http.StatusOK {
		t.Fatalf("tail status = %d: %s", wTail.Code, wTail.Body.String())
	}
	if spy.subagentHits.Load() != 0 {
		t.Fatalf("include_subagents=false must not invoke ListSubagents, got %d", spy.subagentHits.Load())
	}
	metaTail, idxTail, msgsTail := parseNDJSON(wTail.Body.String())
	if int(metaTail["total"].(float64)) != 60 || int(metaTail["window_start"].(float64)) != 35 || int(metaTail["window_end"].(float64)) != 60 || metaTail["has_more"] != true {
		t.Fatalf("unexpected tail meta: %+v", metaTail)
	}
	if _, hasSub := metaTail["running_subagents"]; hasSub {
		t.Fatalf("expected running_subagents omitted when include_subagents=false")
	}
	if _, hasSub := metaTail["subagents"]; hasSub {
		t.Fatalf("expected subagents omitted when include_subagents=false")
	}
	if len(idxTail) != 25 || idxTail[0] != 59 || idxTail[len(idxTail)-1] != 35 {
		t.Fatalf("unexpected tail indices: len=%d first=%d last=%d", len(idxTail), idxTail[0], idxTail[len(idxTail)-1])
	}
	if len(msgsTail[0].Content) <= 10000 {
		t.Fatalf("expected long tail message untruncated (>10000 chars), got len=%d", len(msgsTail[0].Content))
	}

	// 2. before=35 & limit=25 & include_subagents=false: streams 34..10 without char truncation
	reqBefore1 := httptest.NewRequest(http.MethodGet, "/v1/sessions/transcript?id="+sessID+"&format=ndjson&before=35&limit=25&include_subagents=false", nil)
	wBefore1 := httptest.NewRecorder()
	server.Mux().ServeHTTP(wBefore1, reqBefore1)
	if wBefore1.Code != http.StatusOK {
		t.Fatalf("before1 status = %d", wBefore1.Code)
	}
	if spy.subagentHits.Load() != 0 {
		t.Fatalf("include_subagents=false on before page must not invoke ListSubagents")
	}
	metaB1, idxB1, msgsB1 := parseNDJSON(wBefore1.Body.String())
	if int(metaB1["total"].(float64)) != 60 || int(metaB1["window_start"].(float64)) != 10 || int(metaB1["window_end"].(float64)) != 35 || metaB1["has_more"] != true {
		t.Fatalf("unexpected before1 meta: %+v", metaB1)
	}
	if len(idxB1) != 25 || idxB1[0] != 34 || idxB1[len(idxB1)-1] != 10 {
		t.Fatalf("unexpected before1 indices: %v", idxB1)
	}
	// Message 15 is at offset 34 - 15 = 19
	if len(msgsB1[19].Content) <= 10000 {
		t.Fatalf("expected long message 15 untruncated (>10000 chars), got len=%d", len(msgsB1[19].Content))
	}

	// 3. before=10 & limit=25: streams remaining 9..0 with has_more=false
	reqBefore2 := httptest.NewRequest(http.MethodGet, "/v1/sessions/transcript?id="+sessID+"&format=ndjson&before=10&limit=25&include_subagents=false", nil)
	wBefore2 := httptest.NewRecorder()
	server.Mux().ServeHTTP(wBefore2, reqBefore2)
	metaB2, idxB2, _ := parseNDJSON(wBefore2.Body.String())
	if int(metaB2["window_start"].(float64)) != 0 || int(metaB2["window_end"].(float64)) != 10 || metaB2["has_more"] != false {
		t.Fatalf("unexpected before2 meta: %+v", metaB2)
	}
	if len(idxB2) != 10 || idxB2[0] != 9 || idxB2[len(idxB2)-1] != 0 {
		t.Fatalf("unexpected before2 indices: %v", idxB2)
	}

	// 4. JSON with include_subagents=false omits subagent keys and skips ListSubagents
	reqJSONNoSub := httptest.NewRequest(http.MethodGet, "/v1/sessions/transcript?id="+sessID+"&format=json&include_subagents=false", nil)
	wJSONNoSub := httptest.NewRecorder()
	server.Mux().ServeHTTP(wJSONNoSub, reqJSONNoSub)
	var jsonNoSub map[string]interface{}
	if err := json.Unmarshal(wJSONNoSub.Body.Bytes(), &jsonNoSub); err != nil {
		t.Fatalf("unmarshal jsonNoSub failed: %v", err)
	}
	if _, hasSub := jsonNoSub["running_subagents"]; hasSub {
		t.Fatalf("JSON include_subagents=false must omit running_subagents")
	}
	if spy.subagentHits.Load() != 0 {
		t.Fatalf("expected 0 ListSubagents calls after include_subagents=false requests, got %d", spy.subagentHits.Load())
	}

	// 5. Default NDJSON (no tail/before, default include_subagents=true) streams full history and populates subagents
	reqDefault := httptest.NewRequest(http.MethodGet, "/v1/sessions/transcript?id="+sessID+"&format=ndjson", nil)
	wDefault := httptest.NewRecorder()
	server.Mux().ServeHTTP(wDefault, reqDefault)
	metaDef, idxDef, _ := parseNDJSON(wDefault.Body.String())
	if int(metaDef["total"].(float64)) != 60 || int(metaDef["window_start"].(float64)) != 0 || int(metaDef["window_end"].(float64)) != 60 || metaDef["has_more"] != false {
		t.Fatalf("unexpected default meta: %+v", metaDef)
	}
	if len(idxDef) != 60 || idxDef[0] != 59 || idxDef[59] != 0 {
		t.Fatalf("expected full 59..0 stream on default NDJSON, got len=%d", len(idxDef))
	}
	if _, hasSub := metaDef["running_subagents"]; !hasSub {
		t.Fatalf("expected running_subagents present by default")
	}
	if spy.subagentHits.Load() == 0 {
		t.Fatalf("expected default NDJSON request to invoke ListSubagents")
	}

	// 6. Legacy params (max_chars/offset) combined with tail/before must not double-slice after PaginateTranscriptMessages
	reqLegacyTail := httptest.NewRequest(http.MethodGet, "/v1/sessions/transcript?id="+sessID+"&format=ndjson&tail=3&offset=0&limit=8&max_chars=50000", nil)
	wLegacyTail := httptest.NewRecorder()
	server.Mux().ServeHTTP(wLegacyTail, reqLegacyTail)
	metaLT, idxLT, _ := parseNDJSON(wLegacyTail.Body.String())
	if int(metaLT["total"].(float64)) != 8 || int(metaLT["window_start"].(float64)) != 0 || int(metaLT["window_end"].(float64)) != 8 || len(idxLT) != 8 {
		t.Fatalf("expected all 8 paginated messages without tail double-slicing, got meta=%+v len=%d", metaLT, len(idxLT))
	}

	reqLegacyBefore := httptest.NewRequest(http.MethodGet, "/v1/sessions/transcript?id="+sessID+"&format=ndjson&before=2&offset=0&limit=6&max_chars=50000", nil)
	wLegacyBefore := httptest.NewRecorder()
	server.Mux().ServeHTTP(wLegacyBefore, reqLegacyBefore)
	metaLB, idxLB, _ := parseNDJSON(wLegacyBefore.Body.String())
	if int(metaLB["total"].(float64)) != 6 || int(metaLB["window_start"].(float64)) != 0 || int(metaLB["window_end"].(float64)) != 6 || len(idxLB) != 6 {
		t.Fatalf("expected all 6 paginated messages without before double-slicing, got meta=%+v len=%d", metaLB, len(idxLB))
	}
}
