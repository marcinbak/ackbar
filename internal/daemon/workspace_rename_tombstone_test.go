package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"
)

func TestHierarchyRenameProjectionAndCascade(t *testing.T) {
	db, err := InitDB(filepath.Join(t.TempDir(), "rename_cascade.db"))
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	defer db.Close()

	srv := NewServer(db)
	mux := srv.Mux()
	now := time.Now().UTC()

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

	ws := &Workspace{Name: "DungeonKeeper", CreatedAt: now, UpdatedAt: now}
	if err := db.CreateWorkspace(ws); err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}
	proj := &Project{WorkspaceID: ws.ID, Name: "old-app", CreatedAt: now, UpdatedAt: now}
	if err := db.CreateProject(proj); err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	sub := &Subproject{ProjectID: proj.ID, Name: "old-sub", CreatedAt: now, UpdatedAt: now}
	if err := db.CreateSubproject(sub); err != nil {
		t.Fatalf("CreateSubproject: %v", err)
	}

	if err := db.SaveNode(&TreeNode{Path: "DungeonKeeper", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatalf("SaveNode ws: %v", err)
	}
	if err := db.SaveNode(&TreeNode{Path: "DungeonKeeper/old-app", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatalf("SaveNode proj: %v", err)
	}
	if err := db.SaveNode(&TreeNode{Path: "DungeonKeeper/old-app/old-sub", ProjectDir: "/work/dk", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatalf("SaveNode sub: %v", err)
	}
	if err := db.SaveNodeHostPath(&NodeHostPath{
		NodePath:     "DungeonKeeper/old-app/old-sub",
		Host:         "mac",
		ProjectDir:   "/work/dk",
		WorkspaceID:  ws.ID,
		ProjectID:    proj.ID,
		SubprojectID: sub.ID,
		UpdatedAt:    now,
	}); err != nil {
		t.Fatalf("SaveNodeHostPath: %v", err)
	}

	fkSess := &Session{
		ID:           "claude-code:local:fk-1",
		Agent:        "claude-code",
		Host:         "local",
		NativeID:     "fk-1",
		Managed:      true,
		NodePath:     "Stale/Old/Path",
		WorkspaceID:  ws.ID,
		ProjectID:    proj.ID,
		SubprojectID: sub.ID,
		StartedAt:    now,
		LastEventAt:  now,
	}
	legacySess := &Session{
		ID:          "claude-code:local:legacy-1",
		Agent:       "claude-code",
		Host:        "local",
		NativeID:    "legacy-1",
		Managed:     true,
		NodePath:    "DungeonKeeper/old-app/old-sub",
		StartedAt:   now,
		LastEventAt: now,
	}
	if err := db.SaveSession(fkSess); err != nil {
		t.Fatalf("SaveSession fk: %v", err)
	}
	if err := db.SaveSession(legacySess); err != nil {
		t.Fatalf("SaveSession legacy: %v", err)
	}

	// Read-time projection overrides stale node_path in GetSession, ListSessionsFiltered, and broadcast.
	if got, _ := db.GetSession(fkSess.ID); got == nil || got.NodePath != "DungeonKeeper/old-app/old-sub" {
		t.Fatalf("GetSession projected NodePath = %+v, want DungeonKeeper/old-app/old-sub", got)
	}
	list, err := db.ListSessionsFiltered(true, true)
	if err != nil {
		t.Fatalf("ListSessionsFiltered: %v", err)
	}
	var foundFK bool
	for _, s := range list {
		if s.ID == fkSess.ID {
			foundFK = true
			if s.NodePath != "DungeonKeeper/old-app/old-sub" {
				t.Fatalf("ListSessionsFiltered NodePath = %q, want DungeonKeeper/old-app/old-sub", s.NodePath)
			}
		}
	}
	if !foundFK {
		t.Fatalf("fk session missing from ListSessionsFiltered")
	}

	subCh := make(chan *Session, 16)
	srv.subMutex.Lock()
	srv.subscribers[subCh] = true
	srv.subMutex.Unlock()
	defer func() {
		srv.subMutex.Lock()
		delete(srv.subscribers, subCh)
		srv.subMutex.Unlock()
	}()

	deletedCopy := *fkSess
	deletedCopy.Deleted = true
	deletedCopy.NodePath = "Deleted/Path"
	srv.broadcast(&deletedCopy)
	select {
	case ev := <-subCh:
		if ev.NodePath != "Deleted/Path" {
			t.Fatalf("broadcast overwrote deleted session NodePath: got %q", ev.NodePath)
		}
	default:
		t.Fatalf("expected deleted broadcast event")
	}

	// Rename subproject via HTTP and verify cascade + broadcast.
	if rr := doJSON(http.MethodPut, "/v1/subprojects/"+sub.ID, map[string]any{"name": "new-sub"}); rr.Code != http.StatusOK {
		t.Fatalf("rename subproject failed: %d %s", rr.Code, rr.Body.String())
	}
	if got, _ := db.GetSession(legacySess.ID); got == nil || got.NodePath != "DungeonKeeper/old-app/new-sub" || got.SubprojectID != sub.ID || got.ProjectID != proj.ID || got.WorkspaceID != ws.ID {
		t.Fatalf("legacy session after subproject rename = %+v", got)
	}
	if oldNode, _ := db.GetNode("DungeonKeeper/old-app/old-sub"); oldNode != nil {
		t.Fatalf("expected old subproject tree_node soft-deleted, got %+v", oldNode)
	}
	if newNode, _ := db.GetNode("DungeonKeeper/old-app/new-sub"); newNode == nil {
		t.Fatalf("expected new subproject tree_node to exist")
	}
	drainBroadcast := func(wantPath string) {
		t.Helper()
		seen := false
		for len(subCh) > 0 {
			ev := <-subCh
			if ev.ID == fkSess.ID && ev.NodePath == wantPath {
				seen = true
			}
		}
		if !seen {
			t.Fatalf("expected broadcast for %s with NodePath=%q", fkSess.ID, wantPath)
		}
	}
	drainBroadcast("DungeonKeeper/old-app/new-sub")

	// Rename project via HTTP.
	if rr := doJSON(http.MethodPut, "/v1/projects/"+proj.ID, map[string]any{"name": "new-app"}); rr.Code != http.StatusOK {
		t.Fatalf("rename project failed: %d %s", rr.Code, rr.Body.String())
	}
	drainBroadcast("DungeonKeeper/new-app/new-sub")

	// Rename workspace via HTTP.
	if rr := doJSON(http.MethodPut, "/v1/workspaces/"+ws.ID, map[string]any{"name": "KeeperV2"}); rr.Code != http.StatusOK {
		t.Fatalf("rename workspace failed: %d %s", rr.Code, rr.Body.String())
	}
	drainBroadcast("KeeperV2/new-app/new-sub")

	if oldWSNode, _ := db.GetNode("DungeonKeeper"); oldWSNode != nil {
		t.Fatalf("expected old workspace tree_node soft-deleted, got %+v", oldWSNode)
	}
	if newWSNode, _ := db.GetNode("KeeperV2/new-app/new-sub"); newWSNode == nil {
		t.Fatalf("expected renamed leaf tree_node KeeperV2/new-app/new-sub")
	}
	if hps, _ := db.ListNodeHostPaths("KeeperV2/new-app/new-sub"); len(hps) != 1 || hps[0].Host != "mac" {
		t.Fatalf("expected renamed node_host_paths entry, got %+v", hps)
	}
	if got, _ := db.GetSession(legacySess.ID); got == nil || got.NodePath != "KeeperV2/new-app/new-sub" {
		t.Fatalf("legacy session after workspace rename = %+v", got)
	}

	// MoveSessionNode to an unregistered path clears FKs without creating a workspace.
	if err := db.MoveSessionNode(fkSess.ID, "External/Folder"); err != nil {
		t.Fatalf("MoveSessionNode external: %v", err)
	}
	if got, _ := db.GetSession(fkSess.ID); got == nil || got.NodePath != "External/Folder" || got.WorkspaceID != "" || got.ProjectID != "" || got.SubprojectID != "" {
		t.Fatalf("expected cleared FKs after moving to external path, got %+v", got)
	}
	if orphan, _ := db.GetWorkspaceByName("External"); orphan != nil {
		t.Fatalf("MoveSessionNode should not create orphan workspace: %+v", orphan)
	}

	// HTTP move control updates FKs without subsequent SaveSession restoring stale values.
	if rr := doJSON(http.MethodPost, "/v1/sessions/control?id="+fkSess.ID+"&action=move", map[string]any{"node_path": "KeeperV2/new-app/new-sub"}); rr.Code != http.StatusOK {
		t.Fatalf("control move failed: %d %s", rr.Code, rr.Body.String())
	}
	if got, _ := db.GetSession(fkSess.ID); got == nil || got.WorkspaceID != ws.ID || got.ProjectID != proj.ID || got.SubprojectID != sub.ID || got.NodePath != "KeeperV2/new-app/new-sub" {
		t.Fatalf("expected synced FKs after control move, got %+v", got)
	}
}

func TestSessionTombstoneGuards(t *testing.T) {
	db, err := InitDB(filepath.Join(t.TempDir(), "tombstone_guards.db"))
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	defer db.Close()

	srv := NewServer(db)
	mux := srv.Mux()
	now := time.Now().UTC()

	sess := &Session{
		ID:          "claude-code:local:t-1",
		Agent:       "claude-code",
		Host:        "local",
		NativeID:    "t-1",
		OldID:       "claude-code:local:temp-t-1",
		Managed:     true,
		StartedAt:   now,
		LastEventAt: now,
	}
	if err := db.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/v1/sessions/control?id="+sess.ID+"&action=delete", nil)
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("delete failed: %d %s", rr.Code, rr.Body.String())
	}

	for _, id := range []string{sess.ID, sess.NativeID, sess.OldID} {
		if !db.IsSessionDeleted(id) {
			t.Fatalf("expected %q to be tombstoned", id)
		}
	}

	// SaveSession refuses tombstoned ID or NativeID.
	if err := db.SaveSession(&Session{
		ID:          sess.ID,
		Agent:       "claude-code",
		Host:        "local",
		NativeID:    "fresh-native",
		StartedAt:   now,
		LastEventAt: now,
	}); err != nil {
		t.Fatalf("SaveSession tombstoned ID returned error: %v", err)
	}
	if err := db.SaveSession(&Session{
		ID:          "claude-code:local:other-id",
		Agent:       "claude-code",
		Host:        "local",
		NativeID:    sess.NativeID,
		StartedAt:   now,
		LastEventAt: now,
	}); err != nil {
		t.Fatalf("SaveSession tombstoned NativeID returned error: %v", err)
	}
	if list, _ := db.ListSessionsFiltered(true, true); len(list) != 0 {
		t.Fatalf("expected no sessions saved for tombstoned IDs, got %+v", list)
	}

	// Raw SQL insert with tombstoned id or native_id is still excluded by ListSessionsFiltered.
	if _, err := db.db.Exec(`INSERT INTO sessions (id, agent, host, native_id, cwd, roots, project_key, state, activity, started_at, last_event_at, managed, tmux_name, pid, archived) VALUES (?, 'claude-code', 'local', ?, '', '[]', '', 0, '', ?, ?, 1, '', 0, 0)`, "claude-code:local:raw-1", sess.NativeID, now, now); err != nil {
		t.Fatalf("raw insert failed: %v", err)
	}
	if list, _ := db.ListSessionsFiltered(true, true); len(list) != 0 {
		t.Fatalf("ListSessionsFiltered returned tombstoned native_id row: %+v", list)
	}

	// resolveOrAdoptHookSession rejects tombstoned sessionID, NativeID, or resolved session row.
	if got, ok := srv.resolveOrAdoptHookSession(&Event{Agent: "claude-code", NativeID: sess.NativeID}, "local", "claude-code:local:other-2", ""); ok || got != nil {
		t.Fatalf("resolveOrAdoptHookSession accepted tombstoned native ID: %+v", got)
	}
	if got, ok := srv.resolveOrAdoptHookSession(&Event{Agent: "claude-code", NativeID: "raw-native"}, "local", "claude-code:local:raw-1", ""); ok || got != nil {
		t.Fatalf("resolveOrAdoptHookSession accepted session row with tombstoned native_id: %+v", got)
	}

	// old_id tombstone guard in SaveSession and ListSessionsFiltered.
	if err := db.SaveSession(&Session{
		ID:          "claude-code:local:fresh-from-old",
		Agent:       "claude-code",
		Host:        "local",
		NativeID:    "fresh-native-old",
		OldID:       sess.OldID,
		StartedAt:   now,
		LastEventAt: now,
	}); err != nil {
		t.Fatalf("SaveSession tombstoned OldID returned error: %v", err)
	}
	if list, _ := db.ListSessionsFiltered(true, true); len(list) != 0 {
		t.Fatalf("expected SaveSession to skip tombstoned old_id, got %+v", list)
	}
	if _, err := db.db.Exec(`INSERT INTO sessions (id, agent, host, native_id, old_id, cwd, roots, project_key, state, activity, started_at, last_event_at, managed, tmux_name, pid, archived) VALUES (?, 'claude-code', 'local', 'raw-native-2', ?, '', '[]', '', 0, '', ?, ?, 1, '', 0, 0)`, "claude-code:local:raw-old-1", sess.OldID, now, now); err != nil {
		t.Fatalf("raw old_id insert failed: %v", err)
	}
	if list, _ := db.ListSessionsFiltered(true, true); len(list) != 0 {
		t.Fatalf("ListSessionsFiltered returned tombstoned old_id row: %+v", list)
	}

	// reconcileAntigravityTmuxSession skips tombstoned sID.
	oldAgy := &Session{
		ID:          "antigravity:local:temp-agy-del",
		Agent:       "antigravity",
		Host:        "local",
		NativeID:    "temp-agy-del",
		TmuxName:    "ackbar-antigravity-temp-agy-del",
		Managed:     true,
		StartedAt:   now,
		LastEventAt: now,
	}
	_ = db.SaveSession(oldAgy)
	_ = db.MarkSessionDeleted("real-agy-del")
	state := &ScanState{
		hostName:        "local",
		knownIDs:        map[string]*Session{oldAgy.ID: oldAgy},
		knownByNativeID: map[string]*Session{oldAgy.NativeID: oldAgy},
		knownByTmux:     map[string]*Session{oldAgy.TmuxName: oldAgy},
	}
	gotTmux, gotNative := srv.reconcileAntigravityTmuxSession(context.Background(), state, "antigravity", oldAgy.TmuxName, oldAgy.NativeID, "real-agy-del", 0)
	if gotTmux != oldAgy.TmuxName || gotNative != oldAgy.NativeID {
		t.Fatalf("reconcileAntigravityTmuxSession reconciled tombstoned session: (%q, %q)", gotTmux, gotNative)
	}
	if _, ok := state.knownIDs["antigravity:local:real-agy-del"]; ok {
		t.Fatalf("reconcileAntigravityTmuxSession resurrected tombstoned session in state")
	}

	// Unmanaged tmux sessions must never be killed when skipping tombstoned targets.
	if skip, kill := srv.evaluateDeletedTmuxTarget("antigravity", "local", "my-personal-tmux", "temp-agy-del", "real-agy-del"); !skip || kill {
		t.Fatalf("evaluateDeletedTmuxTarget unmanaged = (skip=%v, kill=%v), want (true, false)", skip, kill)
	}
	if skip, kill := srv.evaluateDeletedTmuxTarget("antigravity", "local", "ackbar-antigravity-temp-agy-del", "temp-agy-del", "real-agy-del"); !skip || !kill {
		t.Fatalf("evaluateDeletedTmuxTarget managed = (skip=%v, kill=%v), want (true, true)", skip, kill)
	}

	// SaveSession refuses updating an existing row whose persisted old_id is tombstoned even when incoming s.OldID is empty.
	if _, err := db.db.Exec(`INSERT INTO sessions (id, agent, host, native_id, old_id, cwd, roots, project_key, state, activity, started_at, last_event_at, managed, tmux_name, pid, archived) VALUES (?, 'claude-code', 'local', 'live-native-existing', ?, '', '[]', '', 0, 'before', ?, ?, 1, '', 0, 0)`, "claude-code:local:existing-old-id", sess.OldID, now, now); err != nil {
		t.Fatalf("insert existing old_id row failed: %v", err)
	}
	if err := db.SaveSession(&Session{
		ID:          "claude-code:local:existing-old-id",
		Agent:       "claude-code",
		Host:        "local",
		NativeID:    "live-native-existing",
		Activity:    "after-should-skip",
		StartedAt:   now,
		LastEventAt: now,
	}); err != nil {
		t.Fatalf("SaveSession existing tombstoned OldID returned error: %v", err)
	}
	var persistedActivity string
	if err := db.db.QueryRow(`SELECT activity FROM sessions WHERE id = ?`, "claude-code:local:existing-old-id").Scan(&persistedActivity); err != nil {
		t.Fatalf("query existing old_id activity: %v", err)
	}
	if persistedActivity != "before" {
		t.Fatalf("SaveSession updated row with tombstoned existing.OldID: activity=%q, want %q", persistedActivity, "before")
	}
	if err := db.SaveSession(&Session{
		ID:          "claude-code:local:existing-old-id",
		Agent:       "claude-code",
		Host:        "local",
		NativeID:    "live-native-existing",
		OldID:       "claude-code:local:different-clean-old-id",
		Activity:    "after-should-skip-different-old-id",
		StartedAt:   now,
		LastEventAt: now,
	}); err != nil {
		t.Fatalf("SaveSession different non-tombstoned OldID returned error: %v", err)
	}
	if err := db.db.QueryRow(`SELECT activity FROM sessions WHERE id = ?`, "claude-code:local:existing-old-id").Scan(&persistedActivity); err != nil {
		t.Fatalf("query existing old_id activity after different OldID: %v", err)
	}
	if persistedActivity != "before" {
		t.Fatalf("SaveSession overwrote row with tombstoned existing.OldID using different s.OldID: activity=%q, want %q", persistedActivity, "before")
	}
}

func TestHierarchyPartialFKPreservesTrailingSegments(t *testing.T) {
	db, err := InitDB(filepath.Join(t.TempDir(), "partial_fk.db"))
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	defer db.Close()

	srv := NewServer(db)
	now := time.Now().UTC()

	ws := &Workspace{Name: "OldKeeper", CreatedAt: now, UpdatedAt: now}
	if err := db.CreateWorkspace(ws); err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}
	proj := &Project{WorkspaceID: ws.ID, Name: "old-app", CreatedAt: now, UpdatedAt: now}
	if err := db.CreateProject(proj); err != nil {
		t.Fatalf("CreateProject: %v", err)
	}

	wsOnly := &Session{
		ID:          "claude-code:local:ws-only",
		Agent:       "claude-code",
		Host:        "local",
		NativeID:    "ws-only",
		NodePath:    "OldKeeper/scratch",
		WorkspaceID: ws.ID,
		StartedAt:   now,
		LastEventAt: now,
	}
	projOnly := &Session{
		ID:          "claude-code:local:proj-only",
		Agent:       "claude-code",
		Host:        "local",
		NativeID:    "proj-only",
		NodePath:    "OldKeeper/old-app/scratch",
		WorkspaceID: ws.ID,
		ProjectID:   proj.ID,
		StartedAt:   now,
		LastEventAt: now,
	}
	if err := db.SaveSession(wsOnly); err != nil {
		t.Fatalf("SaveSession wsOnly: %v", err)
	}
	if err := db.SaveSession(projOnly); err != nil {
		t.Fatalf("SaveSession projOnly: %v", err)
	}

	// Rename workspace and project; trailing /scratch segment must survive everywhere.
	ws.Name = "Keeper"
	if err := db.UpdateWorkspace(ws); err != nil {
		t.Fatalf("UpdateWorkspace: %v", err)
	}
	proj.Name = "new-app"
	if err := db.UpdateProject(proj); err != nil {
		t.Fatalf("UpdateProject: %v", err)
	}

	if got, _ := db.GetSession(wsOnly.ID); got == nil || got.NodePath != "Keeper/scratch" {
		t.Fatalf("GetSession wsOnly NodePath = %+v, want Keeper/scratch", got)
	}
	if got, _ := db.GetSession(projOnly.ID); got == nil || got.NodePath != "Keeper/new-app/scratch" {
		t.Fatalf("GetSession projOnly NodePath = %+v, want Keeper/new-app/scratch", got)
	}

	list, err := db.ListSessionsFiltered(true, true)
	if err != nil {
		t.Fatalf("ListSessionsFiltered: %v", err)
	}
	gotByID := map[string]string{}
	for _, s := range list {
		gotByID[s.ID] = s.NodePath
	}
	if gotByID[wsOnly.ID] != "Keeper/scratch" || gotByID[projOnly.ID] != "Keeper/new-app/scratch" {
		t.Fatalf("ListSessionsFiltered paths = %+v", gotByID)
	}

	ch := make(chan *Session, 4)
	srv.subMutex.Lock()
	srv.subscribers[ch] = true
	srv.subMutex.Unlock()
	defer func() {
		srv.subMutex.Lock()
		delete(srv.subscribers, ch)
		srv.subMutex.Unlock()
	}()
	staleProj := *projOnly
	staleProj.NodePath = "Stale/Path/scratch"
	srv.broadcast(&staleProj)
	select {
	case ev := <-ch:
		if ev.NodePath != "Keeper/new-app/scratch" {
			t.Fatalf("broadcast NodePath = %q, want Keeper/new-app/scratch", ev.NodePath)
		}
	default:
		t.Fatalf("expected broadcast event")
	}

	// Verify stale non-cascaded DB row still preserves trailing segment on read.
	if _, err := db.db.Exec(`UPDATE sessions SET node_path = 'Other/Old/scratch' WHERE id = ?`, projOnly.ID); err != nil {
		t.Fatalf("update stale node_path: %v", err)
	}
	if got, _ := db.GetSession(projOnly.ID); got == nil || got.NodePath != "Keeper/new-app/scratch" {
		t.Fatalf("GetSession stale trailing segment = %+v, want Keeper/new-app/scratch", got)
	}

	// Leading/trailing/double slashes are normalized so empty segments do not distort depth.
	if got := mergeProjectedNodePath("/OldWS/old-app", "Keeper/new-app"); got != "Keeper/new-app" {
		t.Fatalf("mergeProjectedNodePath leading slash = %q, want Keeper/new-app", got)
	}
	if got := mergeProjectedNodePath("/OldWS//old-app/scratch/", "Keeper/new-app"); got != "Keeper/new-app/scratch" {
		t.Fatalf("mergeProjectedNodePath double slash trailing = %q, want Keeper/new-app/scratch", got)
	}
}
