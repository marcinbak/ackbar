package daemon

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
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
