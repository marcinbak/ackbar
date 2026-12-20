package daemon

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ackbar/internal/mcp"
)

func TestMCPWorkspaceScopeEnforcement(t *testing.T) {
	t.Setenv("ACKBAR_TOKEN", "")
	db, err := InitDB(":memory:")
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	defer db.Close()

	wsPersonal := &Workspace{ID: "ws_personal", Name: "Personal"}
	if err := db.CreateWorkspace(wsPersonal); err != nil {
		t.Fatalf("CreateWorkspace Personal: %v", err)
	}
	wsWork := &Workspace{ID: "ws_work", Name: "Work"}
	if err := db.CreateWorkspace(wsWork); err != nil {
		t.Fatalf("CreateWorkspace Work: %v", err)
	}

	projPersonal := &Project{
		ID:          "proj_personal_ackbar",
		WorkspaceID: wsPersonal.ID,
		Name:        "Ackbar",
		ProjectDir:  "/tmp/personal/ackbar",
	}
	if err := db.CreateProject(projPersonal); err != nil {
		t.Fatalf("CreateProject Personal/Ackbar: %v", err)
	}
	projWork := &Project{
		ID:          "proj_work_secret",
		WorkspaceID: wsWork.ID,
		Name:        "SecretApp",
		ProjectDir:  "/tmp/work/secretapp",
	}
	if err := db.CreateProject(projWork); err != nil {
		t.Fatalf("CreateProject Work/SecretApp: %v", err)
	}

	now := time.Now().UTC()
	sessPersonal := &Session{
		ID:          "sess-personal-1",
		Agent:       "claude-code",
		Host:        "local",
		NativeID:    "nat-p1",
		Name:        "Personal Coding Session",
		Cwd:         "/tmp/personal/ackbar",
		WorkspaceID: wsPersonal.ID,
		ProjectID:   projPersonal.ID,
		NodePath:    "Personal/Ackbar",
		State:       StateIdle,
		Managed:     true,
		StartedAt:   now,
		LastEventAt: now,
	}
	sessWork := &Session{
		ID:          "sess-work-1",
		Agent:       "claude-code",
		Host:        "local",
		NativeID:    "nat-w1",
		Name:        "Work Confidential Session",
		Cwd:         "/tmp/work/secretapp",
		WorkspaceID: wsWork.ID,
		ProjectID:   projWork.ID,
		NodePath:    "Work/SecretApp",
		State:       StateIdle,
		Managed:     true,
		StartedAt:   now,
		LastEventAt: now,
	}
	if err := db.SaveSession(sessPersonal); err != nil {
		t.Fatalf("SaveSession personal: %v", err)
	}
	if err := db.SaveSession(sessWork); err != nil {
		t.Fatalf("SaveSession work: %v", err)
	}

	taskPersonal := &Task{
		ID:          "task-personal-1",
		Title:       "Ship Personal Feature",
		GroupName:   "Personal",
		ProjectName: "Ackbar",
		Status:      "IN_PROGRESS",
		Substatus:   "active",
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	taskWork := &Task{
		ID:          "task-work-1",
		Title:       "Work Secret Roadmap",
		GroupName:   "Work",
		ProjectName: "SecretApp",
		Status:      "IN_PROGRESS",
		Substatus:   "active",
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := db.CreateTask(taskPersonal); err != nil {
		t.Fatalf("CreateTask personal: %v", err)
	}
	if err := db.CreateTask(taskWork); err != nil {
		t.Fatalf("CreateTask work: %v", err)
	}

	delPersonal := &TaskDeliverable{
		ID:        "del-personal-1",
		TaskID:    taskPersonal.ID,
		Kind:      "retro",
		Title:     "Personal Retro",
		Host:      "local",
		ContentMD: "# Personal Retro\nAll good.",
		CreatedAt: now,
		UpdatedAt: now,
	}
	delWork := &TaskDeliverable{
		ID:        "del-work-1",
		TaskID:    taskWork.ID,
		Kind:      "retro",
		Title:     "Work Confidential Retro",
		Host:      "local",
		ContentMD: "# Work Retro\nTop secret.",
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := db.InsertTaskDeliverable(delPersonal); err != nil {
		t.Fatalf("InsertTaskDeliverable personal: %v", err)
	}
	if err := db.InsertTaskDeliverable(delWork); err != nil {
		t.Fatalf("InsertTaskDeliverable work: %v", err)
	}

	const daemonToken = "scope-test-master-token"
	srv := NewServer(db)
	srv.SetToken(daemonToken)
	ts := httptest.NewServer(srv.Mux())
	defer ts.Close()

	// Seed a Personal-only MCP credential and a Personal-only OAuth access token.
	mcpToken := "ackbar_mcp_personal_only_0123456789abcdef0123456789abcdef"
	if err := db.CreateMCPCredential(mcpToken, &MCPCredential{
		ID:                "cred_personal_1",
		TokenPrefix:       mcpToken[:16],
		Label:             "Personal MCP",
		Scope:             OAuthDefaultScopes,
		AllowedWorkspaces: []string{wsPersonal.ID},
		CreatedAt:         now.Unix(),
	}); err != nil {
		t.Fatalf("CreateMCPCredential: %v", err)
	}

	oauthPersonalToken := "ackbar_at_personal_only_token"
	future := int64(4102444800)
	if err := db.SaveOAuthTokenPairScoped(
		oauthPersonalToken, "ackbar_rt_personal_only",
		"fam_personal", "cli_test", OAuthDefaultScopes, "",
		[]string{wsPersonal.ID}, "Personal OAuth", "",
		future, future, now.Unix(),
	); err != nil {
		t.Fatalf("SaveOAuthTokenPairScoped: %v", err)
	}

	callTool := func(bearer, toolName string, args map[string]any) mcp.CallToolResult {
		t.Helper()
		payload := map[string]any{
			"jsonrpc": "2.0",
			"id":      1,
			"method":  "tools/call",
			"params": map[string]any{
				"name":      toolName,
				"arguments": args,
			},
		}
		raw, _ := json.Marshal(payload)
		req, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/mcp", bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+bearer)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("HTTP %s failed: %v", toolName, err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("tools/call %s: expected 200, got %d: %s", toolName, resp.StatusCode, string(body))
		}
		var env struct {
			Result mcp.CallToolResult `json:"result"`
		}
		if err := json.Unmarshal(body, &env); err != nil {
			t.Fatalf("unmarshal %s: %v (%s)", toolName, err, string(body))
		}
		return env.Result
	}

	resultText := func(res mcp.CallToolResult) string {
		if len(res.Content) == 0 {
			return ""
		}
		return res.Content[0].Text
	}

	// Test both the direct ackbar_mcp_ token and the workspace-bound OAuth token.
	for _, tokenCase := range []struct {
		name  string
		token string
	}{
		{"mcp_credential", mcpToken},
		{"oauth_token", oauthPersonalToken},
	} {
		t.Run(tokenCase.name, func(t *testing.T) {
			tok := tokenCase.token

			// 1. list_hosts succeeds
			res := callTool(tok, "list_hosts", map[string]any{})
			if res.IsError {
				t.Fatalf("list_hosts failed: %s", resultText(res))
			}

			// 2. list_workspaces returns ONLY Personal
			res = callTool(tok, "list_workspaces", map[string]any{})
			txt := resultText(res)
			if res.IsError || !strings.Contains(txt, "Personal") || strings.Contains(txt, "Work") || strings.Contains(txt, "SecretApp") {
				t.Fatalf("list_workspaces leaked or missed workspace: err=%v text=%s", res.IsError, txt)
			}

			// 3. list_sessions returns ONLY Personal session
			res = callTool(tok, "list_sessions", map[string]any{"federated": false})
			txt = resultText(res)
			if res.IsError || !strings.Contains(txt, "sess-personal-1") || strings.Contains(txt, "sess-work-1") || strings.Contains(txt, "Work Confidential") {
				t.Fatalf("list_sessions leaked or missed session: err=%v text=%s", res.IsError, txt)
			}

			// 4. list_tasks returns ONLY Personal task
			res = callTool(tok, "list_tasks", map[string]any{})
			txt = resultText(res)
			if res.IsError || !strings.Contains(txt, "task-personal-1") || strings.Contains(txt, "task-work-1") || strings.Contains(txt, "Work Secret") {
				t.Fatalf("list_tasks leaked or missed task: err=%v text=%s", res.IsError, txt)
			}

			// 5. list_retros returns ONLY Personal retro and blocks explicit Work filter
			res = callTool(tok, "list_retros", map[string]any{})
			txt = resultText(res)
			if res.IsError || !strings.Contains(txt, "del-personal-1") || strings.Contains(txt, "del-work-1") {
				t.Fatalf("list_retros leaked or missed retro: err=%v text=%s", res.IsError, txt)
			}
			res = callTool(tok, "list_retros", map[string]any{"node_path": "Work/SecretApp"})
			if !res.IsError || !strings.Contains(resultText(res), "forbidden_workspace") {
				t.Fatalf("expected forbidden_workspace for list_retros Work/SecretApp, got: %+v", res)
			}

			// 6. get_standup_report auto-scopes to Personal and rejects Work
			res = callTool(tok, "get_standup_report", map[string]any{})
			txt = resultText(res)
			if res.IsError || strings.Contains(txt, "Work Secret Roadmap") {
				t.Fatalf("get_standup_report leaked Work task: err=%v text=%s", res.IsError, txt)
			}
			res = callTool(tok, "get_standup_report", map[string]any{"group": "Work"})
			if !res.IsError || !strings.Contains(resultText(res), "forbidden_workspace") {
				t.Fatalf("expected forbidden_workspace for standup group=Work, got: %+v", res)
			}

			// 7. Target-session tools blocked on Work session
			for _, tc := range []struct {
				tool string
				args map[string]any
			}{
				{"get_session_output", map[string]any{"session_id": sessWork.ID}},
				{"send_session_input", map[string]any{"session_id": sessWork.ID, "input": "hello"}},
				{"control_session", map[string]any{"session_id": sessWork.ID, "action": "done"}},
				{"wait_for_session", map[string]any{"session_id": sessWork.ID, "timeout_seconds": 1}},
			} {
				res = callTool(tok, tc.tool, tc.args)
				if !res.IsError || !strings.Contains(resultText(res), "forbidden_workspace") {
					t.Fatalf("expected forbidden_workspace for %s on Work session, got: %+v", tc.tool, res)
				}
			}

			// Target-session tool allowed on Personal session (control_session done succeeds)
			res = callTool(tok, "control_session", map[string]any{"session_id": sessPersonal.ID, "action": "done"})
			if strings.Contains(resultText(res), "forbidden_workspace") {
				t.Fatalf("control_session on Personal session unexpectedly forbidden: %s", resultText(res))
			}

			// 8. Target-task & deliverable tools blocked on Work, allowed on Personal
			for _, tc := range []struct {
				tool string
				args map[string]any
			}{
				{"update_task", map[string]any{"task_id": taskWork.ID, "notes": "hack"}},
				{"update_task", map[string]any{"task_id": taskPersonal.ID, "group_name": "Work"}},
				{"report_blocker", map[string]any{"task_id": taskWork.ID, "question": "?"}},
				{"clear_blocker", map[string]any{"task_id": taskWork.ID}},
				{"get_deliverable", map[string]any{"deliverable_id": delWork.ID}},
				{"get_deliverable", map[string]any{"task_id": taskWork.ID}},
			} {
				res = callTool(tok, tc.tool, tc.args)
				if !res.IsError || !strings.Contains(resultText(res), "forbidden_workspace") {
					t.Fatalf("expected forbidden_workspace for %s, got: %+v", tc.tool, res)
				}
			}

			res = callTool(tok, "get_deliverable", map[string]any{"deliverable_id": delPersonal.ID})
			if res.IsError || !strings.Contains(resultText(res), "Personal Retro") {
				t.Fatalf("get_deliverable on Personal failed: %+v", res)
			}
			res = callTool(tok, "update_task", map[string]any{"task_id": taskPersonal.ID, "notes": "updated in scope"})
			if res.IsError {
				t.Fatalf("update_task on Personal failed: %s", resultText(res))
			}

			// 9. spawn_session: fail-closed when target omitted or outside Personal
			for _, args := range []map[string]any{
				{"agent": "claude-code"},
				{"workspace_id": wsWork.ID},
				{"project_id": projWork.ID},
				{"node_path": "Work/SecretApp"},
				{"directory": "/tmp/work/secretapp"},
				{"directory": "/etc"},
			} {
				res = callTool(tok, "spawn_session", args)
				if !res.IsError || !strings.Contains(resultText(res), "forbidden_workspace") {
					t.Fatalf("expected forbidden_workspace for spawn_session %v, got: %+v", args, res)
				}
			}

			// 10. create_task: fail-closed on omitted/Work target, succeeds on Personal
			for _, args := range []map[string]any{
				{"title": "No target"},
				{"title": "Work task", "group_name": "Work", "project_name": "SecretApp"},
				{"title": "Work repo", "repos": []string{"Work/SecretApp"}},
			} {
				res = callTool(tok, "create_task", args)
				if !res.IsError || !strings.Contains(resultText(res), "forbidden_workspace") {
					t.Fatalf("expected forbidden_workspace for create_task %v, got: %+v", args, res)
				}
			}
			res = callTool(tok, "create_task", map[string]any{
				"title":             "Allowed Personal Task",
				"project_node_path": "Personal/Ackbar",
			})
			if res.IsError {
				t.Fatalf("create_task on Personal failed: %s", resultText(res))
			}

			// 11. create_note: fail-closed on omitted/Work target, succeeds on Personal
			for _, args := range []map[string]any{
				{"title": "Unscoped note", "body": "hello"},
				{"title": "Work note", "body": "hello", "workspace_id": wsWork.ID},
				{"title": "Work path note", "body": "hello", "project_node_path": "Work/SecretApp"},
			} {
				res = callTool(tok, "create_note", args)
				if !res.IsError || !strings.Contains(resultText(res), "forbidden_workspace") {
					t.Fatalf("expected forbidden_workspace for create_note %v, got: %+v", args, res)
				}
			}
			res = callTool(tok, "create_note", map[string]any{
				"title":             "Personal Note",
				"body":              "in-scope body",
				"project_node_path": "Personal/Ackbar",
			})
			if res.IsError {
				t.Fatalf("create_note on Personal failed: %s", resultText(res))
			}
		})
	}

	// Verify static ACKBAR_TOKEN remains unrestricted and sees BOTH workspaces.
	res := callTool(daemonToken, "list_workspaces", map[string]any{})
	txt := resultText(res)
	if res.IsError || !strings.Contains(txt, "Personal") || !strings.Contains(txt, "Work") {
		t.Fatalf("unrestricted master token should see both workspaces, got: %s", txt)
	}
}

func TestMCPReviewFixes_WorkspaceScopeHardening(t *testing.T) {
	t.Setenv("ACKBAR_TOKEN", "")
	db, err := InitDB(":memory:")
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	defer db.Close()

	tmpBase := t.TempDir()
	personalDir := filepath.Join(tmpBase, "personal", "ackbar")
	workDir := filepath.Join(tmpBase, "work", "secretapp")
	outsideDir := filepath.Join(tmpBase, "outside")
	for _, d := range []string{personalDir, workDir, outsideDir} {
		if err := os.MkdirAll(d, 0755); err != nil {
			t.Fatalf("MkdirAll %s: %v", d, err)
		}
	}
	// Symlink inside personalDir pointing outside
	escapeLink := filepath.Join(personalDir, "escape_link")
	if err := os.Symlink(outsideDir, escapeLink); err != nil {
		t.Fatalf("Symlink: %v", err)
	}
	personalDoc := filepath.Join(personalDir, "plan.md")
	_ = os.WriteFile(personalDoc, []byte("# Plan"), 0644)
	outsideDoc := filepath.Join(outsideDir, "secret.md")
	_ = os.WriteFile(outsideDoc, []byte("# Secret"), 0644)

	wsPersonal := &Workspace{ID: "ws_personal", Name: "Personal"}
	if err := db.CreateWorkspace(wsPersonal); err != nil {
		t.Fatalf("CreateWorkspace Personal: %v", err)
	}
	wsWork := &Workspace{ID: "ws_work", Name: "Work"}
	if err := db.CreateWorkspace(wsWork); err != nil {
		t.Fatalf("CreateWorkspace Work: %v", err)
	}

	projPersonal := &Project{
		ID:          "proj_personal_ackbar",
		WorkspaceID: wsPersonal.ID,
		Name:        "Ackbar",
		ProjectDir:  personalDir,
	}
	if err := db.CreateProject(projPersonal); err != nil {
		t.Fatalf("CreateProject Personal/Ackbar: %v", err)
	}
	projManaged := &Project{
		ID:          "proj_personal_managed",
		WorkspaceID: wsPersonal.ID,
		Name:        "ManagedProj",
		ProjectDir:  "",
	}
	if err := db.CreateProject(projManaged); err != nil {
		t.Fatalf("CreateProject Personal/ManagedProj: %v", err)
	}
	projWork := &Project{
		ID:          "proj_work_secret",
		WorkspaceID: wsWork.ID,
		Name:        "SecretApp",
		ProjectDir:  workDir,
	}
	if err := db.CreateProject(projWork); err != nil {
		t.Fatalf("CreateProject Work/SecretApp: %v", err)
	}

	now := time.Now().UTC()
	sessPersonal := &Session{
		ID:          "claude-code:local:nat-p1",
		Agent:       "claude-code",
		Host:        "local",
		NativeID:    "nat-p1",
		Name:        "Personal Session",
		Cwd:         personalDir,
		WorkspaceID: wsPersonal.ID,
		ProjectID:   projPersonal.ID,
		NodePath:    "Personal/Ackbar",
		State:       StateIdle,
		Managed:     true,
		StartedAt:   now,
		LastEventAt: now,
	}
	sessWork := &Session{
		ID:          "claude-code:local:nat-w1",
		Agent:       "claude-code",
		Host:        "local",
		NativeID:    "nat-w1",
		Name:        "Work Session",
		Cwd:         workDir,
		WorkspaceID: wsWork.ID,
		ProjectID:   projWork.ID,
		NodePath:    "Work/SecretApp",
		State:       StateIdle,
		Managed:     true,
		StartedAt:   now,
		LastEventAt: now,
	}
	sessUnboundForeign := &Session{
		ID:          "sess-unbound-foreign",
		Agent:       "claude-code",
		Host:        "local",
		NativeID:    "nat-uf1",
		Cwd:         workDir,
		State:       StateIdle,
		Managed:     true,
		StartedAt:   now,
		LastEventAt: now,
	}
	sessUnboundGlobalSup := &Session{
		ID:           "sess-unbound-sup",
		Agent:        "claude-code",
		Host:         "local",
		NativeID:     "nat-us1",
		Cwd:          personalDir,
		IsSupervisor: true,
		State:        StateIdle,
		Managed:      true,
		StartedAt:    now,
		LastEventAt:  now,
	}
	sessUnboundPersonal := &Session{
		ID:          "sess-unbound-personal",
		Agent:       "claude-code",
		Host:        "local",
		NativeID:    "nat-up1",
		Cwd:         personalDir,
		State:       StateIdle,
		Managed:     true,
		StartedAt:   now,
		LastEventAt: now,
	}
	for _, sRec := range []*Session{sessPersonal, sessWork, sessUnboundForeign, sessUnboundGlobalSup, sessUnboundPersonal} {
		if err := db.SaveSession(sRec); err != nil {
			t.Fatalf("SaveSession %s: %v", sRec.ID, err)
		}
	}

	taskPersonal := &Task{
		ID:           "task-p1",
		Title:        "Shared Bug Title",
		GroupName:    "Personal",
		ProjectName:  "Ackbar",
		WorktreePath: personalDir,
		Status:       "IN_PROGRESS",
		Substatus:    "active",
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	taskWork := &Task{
		ID:           "task-w1",
		Title:        "Work Secret Task",
		GroupName:    "Work",
		ProjectName:  "SecretApp",
		WorktreePath: workDir,
		Status:       "IN_PROGRESS",
		Substatus:    "active",
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	taskWorkDup := &Task{
		ID:          "task-w-dup",
		Title:       "Cross Workspace Dedup Test",
		GroupName:   "Work",
		ProjectName: "General",
		Status:      "NEW",
		Substatus:   "discovered",
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	for _, tk := range []*Task{taskPersonal, taskWork, taskWorkDup} {
		if err := db.CreateTask(tk); err != nil {
			t.Fatalf("CreateTask %s: %v", tk.ID, err)
		}
	}

	// Fix #10 setup: 1 older Personal retro + 2 newer Work retros
	retros := []*TaskDeliverable{
		{ID: "del-p-old", TaskID: taskPersonal.ID, Kind: "retro", Title: "Personal Old Retro", Host: "local", ContentMD: "p", CreatedAt: now.Add(-3 * time.Hour), UpdatedAt: now.Add(-3 * time.Hour)},
		{ID: "del-w-new1", TaskID: taskWork.ID, Kind: "retro", Title: "Work New Retro 1", Host: "local", ContentMD: "w1", CreatedAt: now.Add(-2 * time.Hour), UpdatedAt: now.Add(-2 * time.Hour)},
		{ID: "del-w-new2", TaskID: taskWork.ID, Kind: "retro", Title: "Work New Retro 2", Host: "local", ContentMD: "w2", CreatedAt: now.Add(-1 * time.Hour), UpdatedAt: now.Add(-1 * time.Hour)},
	}
	for _, d := range retros {
		if err := db.InsertTaskDeliverable(d); err != nil {
			t.Fatalf("InsertTaskDeliverable %s: %v", d.ID, err)
		}
	}

	const daemonToken = "hardening-master-token"
	srv := NewServer(db)
	srv.SetToken(daemonToken)
	ts := httptest.NewServer(srv.Mux())
	defer ts.Close()

	mcpToken := "ackbar_mcp_hardening_0123456789abcdef0123456789abcdef01234567"
	if err := db.CreateMCPCredential(mcpToken, &MCPCredential{
		ID:                "cred_hardening_1",
		TokenPrefix:       mcpToken[:16],
		Label:             "Hardening Personal",
		Scope:             OAuthDefaultScopes,
		AllowedWorkspaces: []string{wsPersonal.ID},
		CreatedAt:         now.Unix(),
	}); err != nil {
		t.Fatalf("CreateMCPCredential: %v", err)
	}

	callToolWithHeader := func(bearer, toolName string, args map[string]any, headerSessID string) mcp.CallToolResult {
		t.Helper()
		payload := map[string]any{
			"jsonrpc": "2.0",
			"id":      1,
			"method":  "tools/call",
			"params":  map[string]any{"name": toolName, "arguments": args},
		}
		raw, _ := json.Marshal(payload)
		req, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/mcp", bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+bearer)
		if headerSessID != "" {
			req.Header.Set("X-Ackbar-Session-ID", headerSessID)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("HTTP %s failed: %v", toolName, err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		var env struct {
			Result mcp.CallToolResult `json:"result"`
		}
		_ = json.Unmarshal(body, &env)
		return env.Result
	}
	callTool := func(toolName string, args map[string]any) mcp.CallToolResult {
		return callToolWithHeader(mcpToken, toolName, args, "")
	}
	resText := func(res mcp.CallToolResult) string {
		if len(res.Content) == 0 {
			return ""
		}
		return res.Content[0].Text
	}

	// Fix #1: attach_deliverable rejects foreign file_path, symlink escape, and remote host; allows local personal file
	for _, args := range []map[string]any{
		{"task_id": taskPersonal.ID, "file_path": outsideDoc},
		{"task_id": taskPersonal.ID, "file_path": filepath.Join(escapeLink, "secret.md")},
		{"task_id": taskPersonal.ID, "file_path": filepath.Join(escapeLink, "nonexistent.md")},
		{"task_id": taskPersonal.ID, "content_md": "ok", "host": "remote-host"},
	} {
		res := callTool("attach_deliverable", args)
		if !res.IsError || !strings.Contains(resText(res), "forbidden_workspace") {
			t.Fatalf("Fix #1: expected forbidden_workspace for attach_deliverable %v, got: %+v", args, res)
		}
	}
	res := callTool("attach_deliverable", map[string]any{"task_id": taskPersonal.ID, "file_path": personalDoc, "host": "local"})
	if res.IsError {
		t.Fatalf("Fix #1: expected in-scope attach_deliverable to succeed, got: %s", resText(res))
	}

	// Fix #2: get_standup_report query injection blocked / routed safely
	res = callTool("get_standup_report", map[string]any{"group": "Personal", "days": "1&group=Work"})
	if res.IsError || strings.Contains(resText(res), "Work Secret Task") {
		t.Fatalf("Fix #2: standup leaked Work task or errored: err=%v text=%s", res.IsError, resText(res))
	}

	// Fix #3: project_name / project validation on update_task, create_task, propose_task
	for _, tc := range []struct {
		tool string
		args map[string]any
	}{
		{"update_task", map[string]any{"task_id": taskPersonal.ID, "project_name": "SecretApp"}},
		{"update_task", map[string]any{"task_id": taskPersonal.ID, "project": "Work/SecretApp"}},
		{"create_task", map[string]any{"title": "T", "group_name": "Personal", "project_name": "SecretApp"}},
		{"propose_task", map[string]any{"title": "T", "group_name": "Personal", "project_name": "SecretApp"}},
	} {
		res = callTool(tc.tool, tc.args)
		if !res.IsError || !strings.Contains(resText(res), "forbidden_workspace") {
			t.Fatalf("Fix #3: expected forbidden_workspace for %s %v, got: %+v", tc.tool, tc.args, res)
		}
	}

	// Fix #4: bind_supervisor_session rejects unbound foreign-cwd & global supervisor; allows unbound personal cwd
	for _, sid := range []string{sessUnboundForeign.ID, sessUnboundGlobalSup.ID} {
		res = callTool("bind_supervisor_session", map[string]any{"session_id": sid, "node_path": "Personal/Ackbar"})
		if !res.IsError || !strings.Contains(resText(res), "forbidden_workspace") {
			t.Fatalf("Fix #4: expected forbidden_workspace for bind_supervisor_session %s, got: %+v", sid, res)
		}
	}
	res = callTool("bind_supervisor_session", map[string]any{"session_id": sessUnboundPersonal.ID, "node_path": "Personal/Ackbar"})
	if strings.Contains(resText(res), "forbidden_workspace") {
		t.Fatalf("Fix #4: expected unbound personal-dir session to pass workspace check, got: %s", resText(res))
	}
	// X-Ackbar-Session-ID targeting Work session rejected
	res = callToolWithHeader(mcpToken, "list_hosts", map[string]any{}, sessWork.ID)
	if !res.IsError || !strings.Contains(resText(res), "forbidden_workspace") {
		t.Fatalf("Fix #4: expected forbidden_workspace for X-Ackbar-Session-ID=%s, got: %+v", sessWork.ID, res)
	}

	// Fix #5: symlink escape, is_supervisor, task_id-only spawn, auto_start without repo/project target, managed checkout path
	for _, args := range []map[string]any{
		{"node_path": "Personal/Ackbar", "is_supervisor": true},
		{"task_id": taskPersonal.ID},
		{"directory": escapeLink},
		{"directory": filepath.Join(escapeLink, "sub")},
	} {
		res = callTool("spawn_session", args)
		if !res.IsError || !strings.Contains(resText(res), "forbidden_workspace") {
			t.Fatalf("Fix #5: expected forbidden_workspace for spawn_session %v, got: %+v", args, res)
		}
	}
	res = callTool("create_task", map[string]any{"title": "AutoStart Only Group", "group_name": "Personal", "auto_start": true})
	if !res.IsError || !strings.Contains(resText(res), "forbidden_workspace") {
		t.Fatalf("Fix #5: expected forbidden_workspace for auto_start with group_name only, got: %+v", res)
	}
	wsRoot, _ := srv.workspacesRoot()
	enforcer := newMCPWorkspaceEnforcer(db, []string{wsPersonal.ID}, wsRoot)
	if wsRoot != "" && !enforcer.matchesDirectory(filepath.Join(wsRoot, "Personal", "ManagedProj")) {
		t.Fatalf("Fix #5: expected managed checkout path under workspacesRoot to be allowed")
	}

	// Fix #7: remote-qualified session_id does not collide with local native_id
	if enforcer.resolveSessionAllowed(t.Context(), srv, ts.URL, "claude-code:remotebox:nat-p1") {
		t.Fatalf("Fix #7: expected remote-qualified session_id to skip local native_id match")
	}

	// Fix #8: propose_task does not deduplicate across different workspaces
	res = callTool("propose_task", map[string]any{
		"title":        "Cross Workspace Dedup Test",
		"group_name":   "Personal",
		"project_name": "General",
	})
	if res.IsError {
		t.Fatalf("Fix #8: propose_task failed: %s", resText(res))
	}
	if strings.Contains(resText(res), taskWorkDup.ID) || !strings.Contains(resText(res), `"group_name": "Personal"`) {
		t.Fatalf("Fix #8: propose_task deduplicated against Work task instead of creating Personal task: %s", resText(res))
	}

	// Fix #10: list_retros with limit=1 returns Personal retro even when 2 newer Work retros exist
	res = callTool("list_retros", map[string]any{"limit": 1})
	if res.IsError || !strings.Contains(resText(res), "del-p-old") || strings.Contains(resText(res), "del-w-new") {
		t.Fatalf("Fix #10: expected list_retros(limit=1) to return Personal retro, got: err=%v text=%s", res.IsError, resText(res))
	}

	// Fix #11: get_current_task rejects omitted worktree_path+session_id and foreign worktree_path; allows personal worktree_path
	res = callTool("get_current_task", map[string]any{})
	if !res.IsError || !strings.Contains(resText(res), "forbidden_workspace") {
		t.Fatalf("Fix #11: expected forbidden_workspace for get_current_task without worktree_path/session_id, got: %+v", res)
	}
	res = callTool("get_current_task", map[string]any{"worktree_path": workDir})
	if !res.IsError || !strings.Contains(resText(res), "forbidden_workspace") {
		t.Fatalf("Fix #11: expected forbidden_workspace for get_current_task with workDir, got: %+v", res)
	}
	res = callTool("get_current_task", map[string]any{"worktree_path": personalDir})
	if res.IsError || !strings.Contains(resText(res), taskPersonal.ID) {
		t.Fatalf("Fix #11: expected get_current_task with personalDir to return %s, got: %+v", taskPersonal.ID, res)
	}

	// mark_retros_analyzed workspace scope enforcement
	res = callTool("mark_retros_analyzed", map[string]any{"ids": []any{}})
	if !res.IsError || !strings.Contains(resText(res), "forbidden_workspace") {
		t.Fatalf("expected forbidden_workspace for mark_retros_analyzed with empty ids, got: %+v", res)
	}
	res = callTool("mark_retros_analyzed", map[string]any{"ids": []any{"del-w-new-1"}})
	if !res.IsError || !strings.Contains(resText(res), "forbidden_workspace") {
		t.Fatalf("expected forbidden_workspace for mark_retros_analyzed on Work retro, got: %+v", res)
	}
	res = callTool("mark_retros_analyzed", map[string]any{"ids": []any{"del-p-old", "del-w-new-1"}})
	if !res.IsError || !strings.Contains(resText(res), "forbidden_workspace") {
		t.Fatalf("expected forbidden_workspace for mixed Personal+Work ids, got: %+v", res)
	}
	res = callTool("mark_retros_analyzed", map[string]any{"ids": []any{"del-p-old"}})
	if res.IsError || !strings.Contains(resText(res), "del-p-old") {
		t.Fatalf("expected mark_retros_analyzed on Personal retro to succeed, got: %+v", res)
	}
}
