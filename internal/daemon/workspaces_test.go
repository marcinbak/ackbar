package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ackbar/internal/tmux"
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
	agent, accID, _ := srv.resolveWorkspaceSpawnDefaults(ws.ID, "", "", "", "", "")
	if agent != "claude-code" || accID != "claude-code:work" {
		t.Fatalf("got agent=%q acc=%q, want claude-code / claude-code:work", agent, accID)
	}

	// 2. Explicit account override wins
	agent, accID, _ = srv.resolveWorkspaceSpawnDefaults(ws.ID, "", "", "", "claude-code", "claude-code:override")
	if agent != "claude-code" || accID != "claude-code:override" {
		t.Fatalf("explicit override failed: agent=%q acc=%q", agent, accID)
	}

	// 3. Resolved via project_id, subproject_id, or node_path when workspace_id is empty
	proj := &Project{WorkspaceID: ws.ID, Name: "ngl-app"}
	if err := db.CreateProject(proj); err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	sub := &Subproject{ProjectID: proj.ID, Name: "ios"}
	if err := db.CreateSubproject(sub); err != nil {
		t.Fatalf("CreateSubproject: %v", err)
	}
	for _, tc := range []struct {
		name         string
		projectID    string
		subprojectID string
		nodePath     string
	}{
		{name: "project_id", projectID: proj.ID},
		{name: "subproject_id", subprojectID: sub.ID},
		{name: "node_path", nodePath: "Modemobile/ngl-app"},
		{name: "project_id beats unmatched node_path", projectID: proj.ID, nodePath: "Unknown/foo"},
	} {
		gotAgent, gotAcc, gotWS := srv.resolveWorkspaceSpawnDefaults("", tc.projectID, tc.subprojectID, tc.nodePath, "", "")
		if gotAgent != "claude-code" || gotAcc != "claude-code:work" || gotWS == nil || gotWS.ID != ws.ID {
			t.Fatalf("%s: got agent=%q acc=%q ws=%+v", tc.name, gotAgent, gotAcc, gotWS)
		}
	}

	// 4. Explicit nonexistent workspace_id does not fall through; project_id beats subproject_id when workspace_id is empty.
	wsOther := &Workspace{Name: "Other", DefaultAgent: "grok"}
	if err := db.CreateWorkspace(wsOther); err != nil {
		t.Fatalf("CreateWorkspace other: %v", err)
	}
	projOther := &Project{WorkspaceID: wsOther.ID, Name: "svc"}
	if err := db.CreateProject(projOther); err != nil {
		t.Fatalf("CreateProject other: %v", err)
	}
	subOther := &Subproject{ProjectID: projOther.ID, Name: "web"}
	if err := db.CreateSubproject(subOther); err != nil {
		t.Fatalf("CreateSubproject other: %v", err)
	}
	if gotAgent, gotAcc, gotWS := srv.resolveWorkspaceSpawnDefaults("ws_missing", proj.ID, sub.ID, "Modemobile/ngl-app", "", ""); gotAgent != "" || gotAcc != "" || gotWS != nil {
		t.Fatalf("missing workspace_id fell through: agent=%q acc=%q ws=%+v", gotAgent, gotAcc, gotWS)
	}
	if gotAgent, _, gotWS := srv.resolveWorkspaceSpawnDefaults("", proj.ID, subOther.ID, "", "", ""); gotAgent != "claude-code" || gotWS == nil || gotWS.ID != ws.ID {
		t.Fatalf("expected project_id to beat subproject_id, got agent=%q ws=%+v", gotAgent, gotWS)
	}

	// 5. Missing account profile falls back to empty (letting resolveAccountEnv use host default)
	ws.AgentAccounts["claude-code"] = "claude-code:nonexistent"
	_ = db.UpdateWorkspace(ws)
	_, accID, _ = srv.resolveWorkspaceSpawnDefaults(ws.ID, "", "", "", "claude-code", "")
	if accID != "" {
		t.Fatalf("expected empty account fallback for missing profile, got %q", accID)
	}
}

func TestHandleSpawn_WorkspaceDefaultAgentAndFallback(t *testing.T) {
	db, err := InitDB(filepath.Join(t.TempDir(), "spawn_default_agent.db"))
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	defer db.Close()

	_ = db.SaveAccount(&AgentAccount{ID: "codex:work", Agent: "codex", Name: "work"})
	_ = db.SaveAccount(&AgentAccount{ID: "antigravity:alt", Agent: "antigravity", Name: "alt"})
	_ = db.SaveAccount(&AgentAccount{ID: "claude-code:sup", Agent: "claude-code", Name: "sup"})

	wsWithDefault := &Workspace{
		Name:          "Alpha",
		DefaultAgent:  "codex",
		AgentAccounts: map[string]string{"codex": "codex:work"},
	}
	if err := db.CreateWorkspace(wsWithDefault); err != nil {
		t.Fatalf("CreateWorkspace alpha: %v", err)
	}
	projAlpha := &Project{WorkspaceID: wsWithDefault.ID, Name: "api"}
	if err := db.CreateProject(projAlpha); err != nil {
		t.Fatalf("CreateProject alpha: %v", err)
	}
	subAlpha := &Subproject{ProjectID: projAlpha.ID, Name: "svc"}
	if err := db.CreateSubproject(subAlpha); err != nil {
		t.Fatalf("CreateSubproject alpha: %v", err)
	}

	wsNoDefault := &Workspace{
		Name:          "Beta",
		AgentAccounts: map[string]string{"antigravity": "antigravity:alt", "claude-code": "claude-code:sup"},
	}
	if err := db.CreateWorkspace(wsNoDefault); err != nil {
		t.Fatalf("CreateWorkspace beta: %v", err)
	}

	var forwarded map[string]any
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		forwarded = nil
		_ = json.NewDecoder(r.Body).Decode(&forwarded)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "fwd-1", "host": "remote-box"})
	}))
	defer remote.Close()

	if err := db.SaveHost(&HostRecord{Name: "remote-box", URL: remote.URL}); err != nil {
		t.Fatalf("SaveHost: %v", err)
	}
	srv := NewServer(db)

	cases := []struct {
		name        string
		body        map[string]any
		wantCode    int
		wantAgent   string
		wantAccount string
		wantWSID    string
	}{
		{
			name:        "project_id resolves workspace default_agent over fallback_agent",
			body:        map[string]any{"host": "remote-box", "project_id": projAlpha.ID, "fallback_agent": "claude-code"},
			wantCode:    http.StatusOK,
			wantAgent:   "codex",
			wantAccount: "codex:work",
			wantWSID:    wsWithDefault.ID,
		},
		{
			name:        "subproject_id resolves workspace default_agent",
			body:        map[string]any{"host": "remote-box", "subproject_id": subAlpha.ID},
			wantCode:    http.StatusOK,
			wantAgent:   "codex",
			wantAccount: "codex:work",
			wantWSID:    wsWithDefault.ID,
		},
		{
			name:        "node_path resolves workspace default_agent before supervisor fallback",
			body:        map[string]any{"host": "remote-box", "node_path": "Alpha/api", "is_supervisor": true},
			wantCode:    http.StatusOK,
			wantAgent:   "codex",
			wantAccount: "codex:work",
			wantWSID:    wsWithDefault.ID,
		},
		{
			name:      "explicit agent overrides workspace default_agent",
			body:      map[string]any{"host": "remote-box", "workspace_id": wsWithDefault.ID, "agent": "grok"},
			wantCode:  http.StatusOK,
			wantAgent: "grok",
			wantWSID:  wsWithDefault.ID,
		},
		{
			name:        "unset workspace default uses fallback_agent and resolves its account",
			body:        map[string]any{"host": "remote-box", "workspace_id": wsNoDefault.ID, "fallback_agent": "antigravity"},
			wantCode:    http.StatusOK,
			wantAgent:   "antigravity",
			wantAccount: "antigravity:alt",
			wantWSID:    wsNoDefault.ID,
		},
		{
			name:        "unset workspace default falls back to claude-code for supervisor and resolves account",
			body:        map[string]any{"host": "remote-box", "workspace_id": wsNoDefault.ID, "is_supervisor": true},
			wantCode:    http.StatusOK,
			wantAgent:   "claude-code",
			wantAccount: "claude-code:sup",
			wantWSID:    wsNoDefault.ID,
		},
		{
			name:     "direct API caller without agent or fallback gets 400 Missing agent",
			body:     map[string]any{"host": "remote-box", "workspace_id": wsNoDefault.ID},
			wantCode: http.StatusBadRequest,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			forwarded = nil
			raw, _ := json.Marshal(tc.body)
			req := httptest.NewRequest(http.MethodPost, "/v1/sessions/spawn", strings.NewReader(string(raw)))
			w := httptest.NewRecorder()
			srv.handleSpawn(w, req)
			if w.Code != tc.wantCode {
				t.Fatalf("status=%d (%s), want %d", w.Code, w.Body.String(), tc.wantCode)
			}
			if tc.wantCode != http.StatusOK {
				if !strings.Contains(w.Body.String(), "Missing agent") {
					t.Fatalf("expected Missing agent error, got %q", w.Body.String())
				}
				return
			}
			if forwarded["agent"] != tc.wantAgent {
				t.Errorf("agent=%v, want %q", forwarded["agent"], tc.wantAgent)
			}
			if tc.wantAccount != "" && forwarded["account_id"] != tc.wantAccount {
				t.Errorf("account_id=%v, want %q", forwarded["account_id"], tc.wantAccount)
			}
			if tc.wantWSID != "" && forwarded["workspace_id"] != tc.wantWSID {
				t.Errorf("workspace_id=%v, want %q", forwarded["workspace_id"], tc.wantWSID)
			}
		})
	}
}

func TestHandleSpawn_FallbackAgentReEvaluatesWorkspaceDefaultFromCwd(t *testing.T) {
	srv, db := setupTestServer(t)
	defer db.Close()

	_ = db.SaveAccount(&AgentAccount{ID: "grok:work", Agent: "grok", Name: "work"})
	wsGrok := &Workspace{
		Name:          "GrokWS",
		DefaultAgent:  "grok",
		AgentAccounts: map[string]string{"grok": "grok:work"},
	}
	wsCodex := &Workspace{Name: "CodexWS", DefaultAgent: "codex"}
	wsAgy := &Workspace{Name: "AgyWS", DefaultAgent: "antigravity"}
	for _, ws := range []*Workspace{wsGrok, wsCodex, wsAgy} {
		if err := db.CreateWorkspace(ws); err != nil {
			t.Fatalf("CreateWorkspace %s: %v", ws.Name, err)
		}
	}

	grokDir := t.TempDir()
	codexDir := t.TempDir()
	agyDir := t.TempDir()
	for _, p := range []*Project{
		{WorkspaceID: wsGrok.ID, Name: "svc", ProjectDir: grokDir},
		{WorkspaceID: wsCodex.ID, Name: "cli", ProjectDir: codexDir},
		{WorkspaceID: wsAgy.ID, Name: "app", ProjectDir: agyDir},
	} {
		if err := db.CreateProject(p); err != nil {
			t.Fatalf("CreateProject %s: %v", p.Name, err)
		}
	}

	var forwarded map[string]any
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		forwarded = nil
		_ = json.NewDecoder(r.Body).Decode(&forwarded)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "fwd-1", "host": "remote-box"})
	}))
	defer remote.Close()
	if err := db.SaveHost(&HostRecord{Name: "remote-box", URL: remote.URL}); err != nil {
		t.Fatalf("SaveHost: %v", err)
	}

	defer func() {
		if sessions, err := db.ListSessions(); err == nil {
			for _, s := range sessions {
				if s.TmuxName != "" {
					_ = tmux.Kill(context.Background(), s.TmuxName)
				}
			}
		}
	}()

	postSpawn := func(body map[string]any) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPost, "/v1/sessions/spawn", strings.NewReader(string(raw)))
		w := httptest.NewRecorder()
		srv.handleSpawn(w, req)
		return w
	}

	t.Run("resolves grok model, account, headless engine, and permission_mode from cwd before validation", func(t *testing.T) {
		w := postSpawn(map[string]any{
			"cwd":            grokDir,
			"fallback_agent": "claude-code",
			"engine_type":    EngineHeadless,
			"model":          "grok-2",
		})
		if w.Code != http.StatusOK {
			t.Fatalf("status=%d (%s), want 200", w.Code, w.Body.String())
		}
		var resp struct {
			EngineType string `json:"engine_type"`
			Session    struct {
				Agent          string `json:"agent"`
				AccountID      string `json:"account_id"`
				WorkspaceID    string `json:"workspace_id"`
				PermissionMode string `json:"permission_mode"`
			} `json:"session"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if resp.EngineType != EngineHeadless {
			t.Errorf("engine_type=%q, want %q", resp.EngineType, EngineHeadless)
		}
		if resp.Session.Agent != "grok" || resp.Session.AccountID != "grok:work" || resp.Session.WorkspaceID != wsGrok.ID {
			t.Errorf("got %+v, want agent=grok account=grok:work ws=%s", resp.Session, wsGrok.ID)
		}
		wantPM := defaultSessionPermissionModeWithRegistry(srv.PluginRegistry(), "grok")
		if resp.Session.PermissionMode != wantPM {
			t.Errorf("permission_mode=%q, want %q", resp.Session.PermissionMode, wantPM)
		}
	})

	t.Run("degrades engine_type headless to tmux for codex resolved from cwd", func(t *testing.T) {
		w := postSpawn(map[string]any{
			"cwd":            codexDir,
			"fallback_agent": "claude-code",
			"engine_type":    EngineHeadless,
		})
		if w.Code != http.StatusOK {
			t.Fatalf("status=%d (%s), want 200", w.Code, w.Body.String())
		}
		var resp struct {
			EngineType string `json:"engine_type"`
			Session    struct {
				Agent string `json:"agent"`
			} `json:"session"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if resp.Session.Agent != "codex" || resp.EngineType != EngineTmux {
			t.Errorf("got agent=%q engine_type=%q, want codex/tmux", resp.Session.Agent, resp.EngineType)
		}
	})

	t.Run("rejects dontAsk permission_mode for antigravity resolved from cwd", func(t *testing.T) {
		w := postSpawn(map[string]any{
			"cwd":             agyDir,
			"fallback_agent":  "claude-code",
			"permission_mode": "dontAsk",
		})
		if w.Code != http.StatusBadRequest {
			t.Fatalf("status=%d (%s), want 400", w.Code, w.Body.String())
		}
		if !strings.Contains(w.Body.String(), "dontAsk") || !strings.Contains(w.Body.String(), "antigravity") {
			t.Errorf("unexpected error: %q", w.Body.String())
		}
	})

	t.Run("skips local cwd lookup when target_host is remote", func(t *testing.T) {
		forwarded = nil
		w := postSpawn(map[string]any{
			"cwd":            grokDir,
			"target_host":    "remote-box",
			"fallback_agent": "claude-code",
		})
		if w.Code != http.StatusOK {
			t.Fatalf("status=%d (%s), want 200", w.Code, w.Body.String())
		}
		if forwarded["agent"] != "claude-code" {
			t.Errorf("expected remote spawn to use fallback claude-code, got %+v", forwarded)
		}
	})

	t.Run("host auto routing locally resolves cwd workspace defaults before validation", func(t *testing.T) {
		wGrok := postSpawn(map[string]any{
			"host":           "auto",
			"cwd":            grokDir,
			"fallback_agent": "claude-code",
			"engine_type":    EngineHeadless,
			"model":          "grok-2",
		})
		if wGrok.Code != http.StatusOK {
			t.Fatalf("grok auto status=%d (%s), want 200", wGrok.Code, wGrok.Body.String())
		}
		var grokResp struct {
			EngineType string `json:"engine_type"`
			Session    struct {
				Agent       string `json:"agent"`
				AccountID   string `json:"account_id"`
				WorkspaceID string `json:"workspace_id"`
			} `json:"session"`
		}
		if err := json.Unmarshal(wGrok.Body.Bytes(), &grokResp); err != nil {
			t.Fatalf("unmarshal grok auto: %v", err)
		}
		if grokResp.EngineType != EngineHeadless || grokResp.Session.Agent != "grok" || grokResp.Session.AccountID != "grok:work" || grokResp.Session.WorkspaceID != wsGrok.ID {
			t.Errorf("got %+v, want headless grok / grok:work / %s", grokResp, wsGrok.ID)
		}

		wCodex := postSpawn(map[string]any{
			"host":           "auto",
			"cwd":            codexDir,
			"fallback_agent": "claude-code",
			"engine_type":    EngineHeadless,
		})
		if wCodex.Code != http.StatusOK {
			t.Fatalf("codex auto status=%d (%s), want 200", wCodex.Code, wCodex.Body.String())
		}
		var codexResp struct {
			EngineType string `json:"engine_type"`
			Session    struct {
				Agent string `json:"agent"`
			} `json:"session"`
		}
		if err := json.Unmarshal(wCodex.Body.Bytes(), &codexResp); err != nil {
			t.Fatalf("unmarshal codex auto: %v", err)
		}
		if codexResp.Session.Agent != "codex" || codexResp.EngineType != EngineTmux {
			t.Errorf("got %+v, want codex/tmux", codexResp)
		}

		wAgy := postSpawn(map[string]any{
			"host":            "auto",
			"cwd":             agyDir,
			"fallback_agent":  "claude-code",
			"permission_mode": "dontAsk",
		})
		if wAgy.Code != http.StatusBadRequest {
			t.Fatalf("agy auto status=%d (%s), want 400", wAgy.Code, wAgy.Body.String())
		}
		if !strings.Contains(wAgy.Body.String(), "dontAsk") || !strings.Contains(wAgy.Body.String(), "antigravity") {
			t.Errorf("unexpected error: %q", wAgy.Body.String())
		}
	})

	t.Run("required_capabilities routing to remote skips local cwd workspace defaults", func(t *testing.T) {
		var gpuForwarded map[string]any
		gpuRemote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewDecoder(r.Body).Decode(&gpuForwarded)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "fwd-gpu", "host": "gpu-box"})
		}))
		defer gpuRemote.Close()
		if err := db.SaveHost(&HostRecord{
			Name:                 "gpu-box",
			URL:                  gpuRemote.URL,
			PolicyTags:           []string{"24/7"},
			RoutingWeight:        100,
			HasExplicitWeight:    true,
			DetectedCapabilities: []string{"gpu", "agent:claude-code"},
		}); err != nil {
			t.Fatalf("SaveHost gpu-box: %v", err)
		}
		srv.updateHostHealthWithTelemetry("gpu-box", true, "1.0.0", "GPU Box", 5,
			[]string{"gpu", "agent:claude-code"},
			[]string{"24/7"}, 100, &HostLoadSnapshot{RAMFreeGB: 32.0, RAMTotalGB: 64.0})

		w := postSpawn(map[string]any{
			"cwd":                   grokDir,
			"required_capabilities": []string{"gpu"},
			"fallback_agent":        "claude-code",
		})
		if w.Code != http.StatusOK {
			t.Fatalf("status=%d (%s), want 200", w.Code, w.Body.String())
		}
		if gpuForwarded == nil {
			t.Fatalf("expected request forwarded to gpu-box")
		}
		if gpuForwarded["agent"] != "claude-code" {
			t.Errorf("agent=%v, want claude-code", gpuForwarded["agent"])
		}
		if gpuForwarded["account_id"] != "" {
			t.Errorf("account_id=%v, want empty (no local leak)", gpuForwarded["account_id"])
		}
		if gpuForwarded["workspace_id"] != "" {
			t.Errorf("workspace_id=%v, want empty (no local leak)", gpuForwarded["workspace_id"])
		}
	})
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
