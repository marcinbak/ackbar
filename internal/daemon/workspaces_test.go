package daemon

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"
)

func TestWorkspaceMigration_DeterministicAcrossHostsAndBackfillsFKs(t *testing.T) {
	seedLegacyDB := func(t *testing.T, dbPath string) {
		t.Helper()
		db, err := InitDB(dbPath)
		if err != nil {
			t.Fatalf("InitDB seed: %v", err)
		}
		defer db.Close()

		stmts := []string{
			`DELETE FROM settings WHERE key = 'workspace_hierarchy_migrated_v1';`,
			`DELETE FROM subprojects;`,
			`DELETE FROM projects;`,
			`DELETE FROM workspaces;`,
			`INSERT INTO tree_nodes (path, project_dir, git_url, created_at, updated_at) VALUES
				('Modemobile', '', '', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z'),
				('Modemobile/mode-mobile-app', '/work/app', 'github.com/mode/app', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z'),
				('Modemobile/mode-mobile-app/ios', '/work/app/ios', 'github.com/mode/ios', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z'),
				('Modemobile/mode-mobile-app/services/billing', '/work/app/billing', '', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z');`,
			`INSERT INTO tasks (id, title, group_name, project_name, subproject_name, workspace_id, project_id, subproject_id, status, substatus, created_at, updated_at) VALUES
				('tsk_1', 'Fix billing', 'Modemobile', 'mode-mobile-app', 'ios', '', '', '', 'NEW', 'ready', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z');`,
			`INSERT INTO node_host_paths (node_path, host, project_dir, git_remote, workspace_id, project_id, subproject_id, updated_at) VALUES
				('Modemobile/mode-mobile-app/ios', 'mac', '/work/app/ios', 'github.com/mode/ios', '', '', '', '2026-01-01T00:00:00Z');`,
		}
		for _, stmt := range stmts {
			if _, err := db.db.Exec(stmt); err != nil {
				t.Fatalf("seed legacy stmt failed: %v\nstmt: %s", err, stmt)
			}
		}
		if err := db.SaveSession(&Session{
			ID:          "claude-code:mac:s1",
			Agent:       "claude-code",
			Host:        "mac",
			NativeID:    "s1",
			Cwd:         "/work/app/ios",
			ProjectKey:  "github.com/mode/ios",
			State:       StateIdle,
			Managed:     true,
			NodePath:    "Modemobile/mode-mobile-app/ios",
			StartedAt:   time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
			LastEventAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		}); err != nil {
			t.Fatalf("seed SaveSession: %v", err)
		}
		_, _ = db.db.Exec(`UPDATE sessions SET workspace_id = '', project_id = '', subproject_id = '' WHERE id = 'claude-code:mac:s1';`)
	}

	dbPathA := filepath.Join(t.TempDir(), "host_a.db")
	dbPathB := filepath.Join(t.TempDir(), "host_b.db")
	seedLegacyDB(t, dbPathA)
	seedLegacyDB(t, dbPathB)

	dbA, err := InitDB(dbPathA)
	if err != nil {
		t.Fatalf("NewDB host A: %v", err)
	}
	defer dbA.Close()

	dbB, err := InitDB(dbPathB)
	if err != nil {
		t.Fatalf("NewDB host B: %v", err)
	}
	defer dbB.Close()

	wsA, err := dbA.ListWorkspaces(true)
	if err != nil {
		t.Fatalf("ListWorkspaces A: %v", err)
	}
	wsB, err := dbB.ListWorkspaces(true)
	if err != nil {
		t.Fatalf("ListWorkspaces B: %v", err)
	}
	if len(wsA) != 1 || len(wsB) != 1 {
		t.Fatalf("expected 1 workspace on both hosts, got A=%d B=%d", len(wsA), len(wsB))
	}
	if wsA[0].ID != wsB[0].ID {
		t.Fatalf("workspace IDs diverged across hosts: A=%q B=%q", wsA[0].ID, wsB[0].ID)
	}
	if len(wsA[0].Projects) != 1 || wsA[0].Projects[0].ID != wsB[0].Projects[0].ID {
		t.Fatalf("project IDs diverged across hosts: A=%+v B=%+v", wsA[0].Projects, wsB[0].Projects)
	}
	subsA := wsA[0].Projects[0].Subprojects
	subsB := wsB[0].Projects[0].Subprojects
	if len(subsA) != 2 || len(subsB) != 2 {
		t.Fatalf("expected 2 subprojects (ios + flattened services-billing), got A=%+v B=%+v", subsA, subsB)
	}
	for i := range subsA {
		if subsA[i].ID != subsB[i].ID || subsA[i].Name != subsB[i].Name {
			t.Fatalf("subproject %d diverged: A=%+v B=%+v", i, subsA[i], subsB[i])
		}
	}

	// Verify session FK backfill
	sess, err := dbA.GetSession("claude-code:mac:s1")
	if err != nil || sess == nil {
		t.Fatalf("GetSession failed: %v", err)
	}
	if sess.WorkspaceID != wsA[0].ID || sess.ProjectID != wsA[0].Projects[0].ID || sess.SubprojectID == "" {
		t.Fatalf("expected session FKs backfilled, got ws=%q proj=%q sub=%q", sess.WorkspaceID, sess.ProjectID, sess.SubprojectID)
	}

	// Verify task and node_host_paths FK backfill
	var taskWS, taskProj, taskSub string
	if err := dbA.db.QueryRow(`SELECT workspace_id, project_id, subproject_id FROM tasks WHERE id = 'tsk_1';`).Scan(&taskWS, &taskProj, &taskSub); err != nil {
		t.Fatalf("query task FKs: %v", err)
	}
	if taskWS != wsA[0].ID || taskProj != wsA[0].Projects[0].ID || taskSub == "" {
		t.Fatalf("expected task FKs backfilled, got ws=%q proj=%q sub=%q", taskWS, taskProj, taskSub)
	}

	var hpWS, hpProj, hpSub string
	if err := dbA.db.QueryRow(`SELECT workspace_id, project_id, subproject_id FROM node_host_paths WHERE node_path = 'Modemobile/mode-mobile-app/ios' AND host = 'mac';`).Scan(&hpWS, &hpProj, &hpSub); err != nil {
		t.Fatalf("query node_host_paths FKs: %v", err)
	}
	if hpWS != wsA[0].ID || hpProj != wsA[0].Projects[0].ID || hpSub == "" {
		t.Fatalf("expected node_host_paths FKs backfilled, got ws=%q proj=%q sub=%q", hpWS, hpProj, hpSub)
	}

	// Verify ListSessionsFiltered preserves hierarchy FKs
	listed, err := dbA.ListSessionsFiltered(true, true)
	if err != nil || len(listed) != 1 || listed[0].WorkspaceID != wsA[0].ID || listed[0].ProjectID != wsA[0].Projects[0].ID {
		t.Fatalf("ListSessionsFiltered dropped hierarchy FKs: %+v err=%v", listed, err)
	}

	// Verify deleting a workspace is NOT resurrected on daemon restart
	if err := dbA.DeleteWorkspace(wsA[0].ID); err != nil {
		t.Fatalf("DeleteWorkspace: %v", err)
	}
	_ = dbA.Close()
	dbAReopened, err := InitDB(dbPathA)
	if err != nil {
		t.Fatalf("reopen dbA: %v", err)
	}
	defer dbAReopened.Close()
	if afterRestart, _ := dbAReopened.ListWorkspaces(false); len(afterRestart) != 0 {
		t.Fatalf("deleted workspace was resurrected on restart: %+v", afterRestart)
	}
}

func TestWorkspaceHTTP_CRUD_Validation_And_RenameStability(t *testing.T) {
	db, err := InitDB(filepath.Join(t.TempDir(), "ws_crud.db"))
	if err != nil {
		t.Fatalf("NewDB: %v", err)
	}
	defer db.Close()

	srv := NewServer(db)
	mux := srv.Mux()

	doJSON := func(method, path string, body any) *httptest.ResponseRecorder {
		t.Helper()
		var buf bytes.Buffer
		if body != nil {
			_ = json.NewEncoder(&buf).Encode(body)
		}
		req := httptest.NewRequest(method, path, &buf)
		req.Header.Set("Content-Type", "application/json")
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, req)
		return rr
	}

	// Invalid name rejected with 400
	resp := doJSON(http.MethodPost, "/v1/workspaces", map[string]any{"name": "bad/name"})
	if resp.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for slash in workspace name, got %d", resp.Code)
	}

	// Create workspace with defaults
	resp = doJSON(http.MethodPost, "/v1/workspaces", map[string]any{
		"name":           "Modemobile",
		"default_agent":  "claude-code",
		"agent_accounts": map[string]string{"claude-code": "claude-code:work"},
	})
	var createdWS Workspace
	_ = json.NewDecoder(resp.Body).Decode(&createdWS)
	if resp.Code != http.StatusCreated || createdWS.ID == "" {
		t.Fatalf("create workspace failed: status=%d ws=%+v", resp.Code, createdWS)
	}

	// Duplicate workspace name rejected with 409
	resp = doJSON(http.MethodPost, "/v1/workspaces", map[string]any{"name": "modemobile"})
	if resp.Code != http.StatusConflict {
		t.Fatalf("expected 409 for duplicate workspace name, got %d", resp.Code)
	}

	// Create project & subproject
	resp = doJSON(http.MethodPost, "/v1/workspaces/"+createdWS.ID+"/projects", map[string]any{
		"name":        "mode-mobile-app",
		"project_dir": "/work/app",
	})
	var createdProj Project
	_ = json.NewDecoder(resp.Body).Decode(&createdProj)
	if resp.Code != http.StatusCreated || createdProj.ID == "" {
		t.Fatalf("create project failed: status=%d proj=%+v", resp.Code, createdProj)
	}

	resp = doJSON(http.MethodPost, "/v1/projects/"+createdProj.ID+"/subprojects", map[string]any{
		"name": "android",
	})
	var createdSub Subproject
	_ = json.NewDecoder(resp.Body).Decode(&createdSub)
	if resp.Code != http.StatusCreated || createdSub.ID == "" {
		t.Fatalf("create subproject failed: status=%d sub=%+v", resp.Code, createdSub)
	}

	// Attach a session and verify O(1) workspace rename preserves session linkage
	sess := &Session{
		ID:           "claude-code:local:s1",
		Agent:        "claude-code",
		Host:         "local",
		NativeID:     "s1",
		Managed:      true,
		WorkspaceID:  createdWS.ID,
		ProjectID:    createdProj.ID,
		SubprojectID: createdSub.ID,
		StartedAt:    time.Now().UTC(),
		LastEventAt:  time.Now().UTC(),
	}
	if err := db.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}

	resp = doJSON(http.MethodPut, "/v1/workspaces/"+createdWS.ID, map[string]any{
		"name": "Mode Mobile Inc",
	})
	if resp.Code != http.StatusOK {
		t.Fatalf("rename workspace failed: status=%d", resp.Code)
	}

	reloadedSess, _ := db.GetSession(sess.ID)
	if reloadedSess.WorkspaceID != createdWS.ID || reloadedSess.ProjectID != createdProj.ID || reloadedSess.SubprojectID != createdSub.ID {
		t.Fatalf("session FKs changed after rename: %+v", reloadedSess)
	}
	if got := db.ResolveHierarchyNodePath(reloadedSess.WorkspaceID, reloadedSess.ProjectID, reloadedSess.SubprojectID); got != "Mode Mobile Inc/mode-mobile-app/android" {
		t.Fatalf("ResolveHierarchyNodePath = %q, want %q", got, "Mode Mobile Inc/mode-mobile-app/android")
	}

	// Cascade soft-delete workspace clears session FKs
	resp = doJSON(http.MethodDelete, "/v1/workspaces/"+createdWS.ID, nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("delete workspace failed: status=%d", resp.Code)
	}
	reloadedSess, _ = db.GetSession(sess.ID)
	if reloadedSess.WorkspaceID != "" || reloadedSess.ProjectID != "" || reloadedSess.SubprojectID != "" {
		t.Fatalf("expected session FKs cleared on workspace delete, got %+v", reloadedSess)
	}
}

func TestWorkspaceSync_LWWAndTombstones(t *testing.T) {
	dbA, err := InitDB(filepath.Join(t.TempDir(), "sync_a.db"))
	if err != nil {
		t.Fatalf("NewDB A: %v", err)
	}
	defer dbA.Close()

	dbB, err := InitDB(filepath.Join(t.TempDir(), "sync_b.db"))
	if err != nil {
		t.Fatalf("NewDB B: %v", err)
	}
	defer dbB.Close()

	ws := &Workspace{
		Name:          "Enuialabs",
		DefaultAgent:  "claude-code",
		AgentAccounts: map[string]string{"claude-code": "claude-code:enuia"},
	}
	if err := dbA.CreateWorkspace(ws); err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}
	proj := &Project{WorkspaceID: ws.ID, Name: "platform"}
	if err := dbA.CreateProject(proj); err != nil {
		t.Fatalf("CreateProject: %v", err)
	}

	payload, err := dbA.GetSyncStateSince(time.Time{}, "host-a")
	if err != nil {
		t.Fatalf("GetSyncStateSince: %v", err)
	}
	if _, err := dbB.ApplySyncState(payload); err != nil {
		t.Fatalf("ApplySyncState: %v", err)
	}

	gotB, err := dbB.GetWorkspace(ws.ID)
	if err != nil || gotB == nil || gotB.Name != "Enuialabs" || gotB.AgentAccounts["claude-code"] != "claude-code:enuia" {
		t.Fatalf("workspace did not sync to host B: %+v err=%v", gotB, err)
	}

	// Delete on A and propagate tombstone to B
	time.Sleep(5 * time.Millisecond)
	if err := dbA.DeleteWorkspace(ws.ID); err != nil {
		t.Fatalf("DeleteWorkspace: %v", err)
	}
	payload2, _ := dbA.GetSyncStateSince(time.Time{}, "host-a")
	_, _ = dbB.ApplySyncState(payload2)

	if afterDel, _ := dbB.GetWorkspace(ws.ID); afterDel != nil {
		t.Fatalf("expected workspace deleted on host B after tombstone sync, got %+v", afterDel)
	}
}

func TestResolveWorkspaceSpawnDefaults(t *testing.T) {
	db, err := InitDB(filepath.Join(t.TempDir(), "spawn_defaults.db"))
	if err != nil {
		t.Fatalf("NewDB: %v", err)
	}
	defer db.Close()

	_ = db.SaveAccount(&AgentAccount{
		ID:        "claude-code:work",
		Agent:     "claude-code",
		Name:      "work",
		IsDefault: false,
	})
	ws := &Workspace{
		Name:          "Modemobile",
		DefaultAgent:  "claude-code",
		AgentAccounts: map[string]string{"claude-code": "claude-code:work"},
	}
	if err := db.CreateWorkspace(ws); err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}

	srv := NewServer(db)

	// 1. Omitted agent & account resolved from workspace
	agent, accID, _ := srv.resolveWorkspaceSpawnDefaults(ws.ID, "", "", "")
	if agent != "claude-code" || accID != "claude-code:work" {
		t.Fatalf("got agent=%q acc=%q, want claude-code / claude-code:work", agent, accID)
	}

	// 2. Explicit account override wins
	agent, accID, _ = srv.resolveWorkspaceSpawnDefaults(ws.ID, "", "claude-code", "claude-code:override")
	if agent != "claude-code" || accID != "claude-code:override" {
		t.Fatalf("explicit override failed: agent=%q acc=%q", agent, accID)
	}

	// 3. Missing account profile falls back to empty (letting resolveAccountEnv use host default)
	ws.AgentAccounts["claude-code"] = "claude-code:nonexistent"
	_ = db.UpdateWorkspace(ws)
	_, accID, _ = srv.resolveWorkspaceSpawnDefaults(ws.ID, "", "claude-code", "")
	if accID != "" {
		t.Fatalf("expected empty account fallback for missing profile, got %q", accID)
	}
}

func TestDeleteNode_ScopedToSingleWorkspace(t *testing.T) {
	db, err := InitDB(filepath.Join(t.TempDir(), "delete_scoped.db"))
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	defer db.Close()

	for _, p := range []string{
		"Personal/github.com",
		"Modemobile/github.com",
		"EnuiaLabs/github.com",
	} {
		if err := db.SaveNode(&TreeNode{Path: p}); err != nil {
			t.Fatalf("SaveNode(%s): %v", p, err)
		}
	}

	// Deleting Personal/github.com must NOT affect Modemobile/github.com or EnuiaLabs/github.com
	if err := db.DeleteNode("Personal/github.com"); err != nil {
		t.Fatalf("DeleteNode: %v", err)
	}

	wsPersonal, _ := db.GetWorkspaceByName("Personal")
	wsMode, _ := db.GetWorkspaceByName("Modemobile")
	wsEnuia, _ := db.GetWorkspaceByName("EnuiaLabs")

	pPersonal, _ := db.ListProjects(wsPersonal.ID, false)
	pMode, _ := db.ListProjects(wsMode.ID, false)
	pEnuia, _ := db.ListProjects(wsEnuia.ID, false)

	if len(pPersonal) != 0 {
		t.Fatalf("expected Personal/github.com deleted, got %+v", pPersonal)
	}
	if len(pMode) != 1 || pMode[0].Name != "github.com" {
		t.Fatalf("expected Modemobile/github.com preserved, got %+v", pMode)
	}
	if len(pEnuia) != 1 || pEnuia[0].Name != "github.com" {
		t.Fatalf("expected EnuiaLabs/github.com preserved, got %+v", pEnuia)
	}
}
