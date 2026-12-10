package daemon

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newTestNotesServer(t *testing.T) (*Server, *DB) {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "ackbard.db")
	db, err := InitDB(dbPath)
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return NewServer(db), db
}

func TestNotes_CRUDAndArchive(t *testing.T) {
	srv, _ := newTestNotesServer(t)
	mux := srv.Mux()

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/notes", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /v1/notes status=%d body=%s", rec.Code, rec.Body.String())
	}
	if strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatalf("expected [], got %q", rec.Body.String())
	}

	createPayload := Note{
		ID:     "11111111-1111-4111-8111-111111111111",
		Title:  "Release checklist",
		Kind:   "checklist",
		Color:  "blue",
		Pinned: true,
		Items: []NoteChecklistItem{
			{ID: "a", Text: "Run verify-t0", Checked: false},
			{ID: "b", Text: "Check themes", Checked: true},
		},
	}
	body, _ := json.Marshal(createPayload)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/notes", bytes.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /v1/notes status=%d body=%s", rec.Code, rec.Body.String())
	}
	var saved Note
	if err := json.Unmarshal(rec.Body.Bytes(), &saved); err != nil {
		t.Fatalf("decode saved note: %v", err)
	}
	if saved.ID != createPayload.ID || !saved.Pinned || len(saved.Items) != 2 {
		t.Fatalf("unexpected saved note: %+v", saved)
	}

	saved.Archived = true
	body, _ = json.Marshal(saved)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/notes", bytes.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("update POST status=%d", rec.Code)
	}

	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/notes", nil))
	var active []Note
	_ = json.Unmarshal(rec.Body.Bytes(), &active)
	if len(active) != 0 {
		t.Fatalf("expected 0 active notes, got %d", len(active))
	}

	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/notes?include_archived=true", nil))
	var all []Note
	_ = json.Unmarshal(rec.Body.Bytes(), &all)
	if len(all) != 1 || !all[0].Archived {
		t.Fatalf("expected 1 archived note, got %+v", all)
	}

	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/v1/notes?id="+saved.ID, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE /v1/notes status=%d body=%s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/notes?include_archived=true", nil))
	all = nil
	_ = json.Unmarshal(rec.Body.Bytes(), &all)
	if len(all) != 0 {
		t.Fatalf("expected 0 notes after delete, got %d", len(all))
	}
}

func TestNotes_ValidationBounds(t *testing.T) {
	srv, _ := newTestNotesServer(t)
	mux := srv.Mux()

	cases := []struct {
		name string
		note Note
	}{
		{"title too long", Note{Title: strings.Repeat("a", MaxNoteTitleRunes+1)}},
		{"body too long", Note{Body: strings.Repeat("b", MaxNoteBodyRunes+1)}},
		{"invalid color", Note{Color: "neon-pink"}},
		{"invalid kind", Note{Kind: "markdown"}},
		{"too many items", Note{Kind: "checklist", Items: make([]NoteChecklistItem, MaxNoteItems+1)}},
		{"item text too long", Note{Kind: "checklist", Items: []NoteChecklistItem{{Text: strings.Repeat("c", MaxNoteItemTextRunes+1)}}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, _ := json.Marshal(tc.note)
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/notes", bytes.NewReader(raw)))
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("expected 400 for %s, got %d (%s)", tc.name, rec.Code, rec.Body.String())
			}
		})
	}
}

func TestNotes_LWWPeerSync(t *testing.T) {
	_, dbA := newTestNotesServer(t)
	_, dbB := newTestNotesServer(t)

	t1 := time.Date(2026, 12, 5, 1, 0, 0, 0, time.UTC)
	t2 := t1.Add(10 * time.Second)
	t3 := t1.Add(20 * time.Second)

	nA := &Note{ID: "sync-1", Title: "Initial", Kind: "text", Body: "from A", UpdatedAt: t1, CreatedAt: t1}
	if err := dbA.UpsertNote(nA); err != nil {
		t.Fatalf("UpsertNote A: %v", err)
	}

	stateA, err := dbA.GetSyncStateSince(time.Time{}, "host-a")
	if err != nil {
		t.Fatalf("GetSyncStateSince: %v", err)
	}
	if len(stateA.Notes) != 1 {
		t.Fatalf("expected 1 note in sync payload, got %d", len(stateA.Notes))
	}
	if _, err := dbB.ApplySyncState(stateA); err != nil {
		t.Fatalf("ApplySyncState B: %v", err)
	}

	nB := &Note{ID: "sync-1", Title: "Updated on B", Kind: "text", Body: "newer", UpdatedAt: t2, CreatedAt: t1}
	if err := dbB.UpsertNote(nB); err != nil {
		t.Fatalf("UpsertNote B: %v", err)
	}

	// Stale push from A (t1) must NOT overwrite B (t2)
	if _, err := dbB.ApplySyncState(stateA); err != nil {
		t.Fatalf("stale ApplySyncState: %v", err)
	}
	gotB, _ := dbB.GetNote("sync-1")
	if gotB == nil || gotB.Title != "Updated on B" {
		t.Fatalf("stale sync overwrote newer note: %+v", gotB)
	}

	if _, err := dbB.SoftDeleteNote("sync-1", t3); err != nil {
		t.Fatalf("SoftDeleteNote B: %v", err)
	}
	stateB, _ := dbB.GetSyncStateSince(t1, "host-b")
	if _, err := dbA.ApplySyncState(stateB); err != nil {
		t.Fatalf("ApplySyncState A: %v", err)
	}
	listA, _ := dbA.ListNotes(true, "", "")
	if len(listA) != 0 {
		t.Fatalf("expected tombstone to hide note on A, got %d", len(listA))
	}
}

type flushRecorder struct {
	*httptest.ResponseRecorder
	flushed chan struct{}
}

func (f *flushRecorder) Flush() {
	f.ResponseRecorder.Flush()
	select {
	case f.flushed <- struct{}{}:
	default:
	}
}

func TestNotes_SSEBroadcast(t *testing.T) {
	srv, _ := newTestNotesServer(t)
	mux := srv.Mux()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	rec := &flushRecorder{
		ResponseRecorder: httptest.NewRecorder(),
		flushed:          make(chan struct{}, 8),
	}
	req := httptest.NewRequest(http.MethodGet, "/v1/events", nil).WithContext(ctx)

	done := make(chan struct{})
	go func() {
		defer close(done)
		mux.ServeHTTP(rec, req)
	}()

	select {
	case <-rec.flushed:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for initial SSE flush")
	}

	raw, _ := json.Marshal(Note{Title: "SSE test", Body: "hello"})
	postRec := httptest.NewRecorder()
	mux.ServeHTTP(postRec, httptest.NewRequest(http.MethodPost, "/v1/notes", bytes.NewReader(raw)))
	if postRec.Code != http.StatusOK {
		t.Fatalf("POST /v1/notes status=%d", postRec.Code)
	}

	select {
	case <-rec.flushed:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for notes_changed flush")
	}
	cancel()
	<-done

	found := false
	scanner := bufio.NewScanner(bytes.NewReader(rec.Body.Bytes()))
	for scanner.Scan() {
		if strings.HasPrefix(scanner.Text(), "event: notes_changed") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected event: notes_changed in SSE stream, got:\n%s", rec.Body.String())
	}
}

func TestNotes_WorkspaceScopingAndValidation(t *testing.T) {
	srv, db := newTestNotesServer(t)
	mux := srv.Mux()

	wsWork := &Workspace{ID: "ws_work", Name: "Work"}
	wsPersonal := &Workspace{ID: "ws_personal", Name: "Personal"}
	if err := db.CreateWorkspace(wsWork); err != nil {
		t.Fatalf("CreateWorkspace work: %v", err)
	}
	if err := db.CreateWorkspace(wsPersonal); err != nil {
		t.Fatalf("CreateWorkspace personal: %v", err)
	}

	// Empty workspace_id defaults to Personal.
	raw, _ := json.Marshal(Note{ID: "note-default", Title: "Default WS"})
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/notes", bytes.NewReader(raw)))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST default ws status=%d body=%s", rec.Code, rec.Body.String())
	}
	var saved Note
	_ = json.Unmarshal(rec.Body.Bytes(), &saved)
	if saved.WorkspaceID != "ws_personal" {
		t.Fatalf("expected default workspace ws_personal, got %q", saved.WorkspaceID)
	}

	// Explicit workspace_id assigned on create.
	raw, _ = json.Marshal(Note{ID: "note-work", Title: "Work note", WorkspaceID: "ws_work"})
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/notes", bytes.NewReader(raw)))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST work ws status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Editing with empty workspace_id preserves existing workspace_id.
	raw, _ = json.Marshal(Note{ID: "note-work", Title: "Work note edited", WorkspaceID: ""})
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/notes", bytes.NewReader(raw)))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST edit preserve status=%d body=%s", rec.Code, rec.Body.String())
	}
	var preserved Note
	_ = json.Unmarshal(rec.Body.Bytes(), &preserved)
	if preserved.WorkspaceID != "ws_work" {
		t.Fatalf("expected preserved workspace ws_work, got %q", preserved.WorkspaceID)
	}

	// Filter GET /v1/notes?workspace_id=...
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/notes?workspace_id=ws_work", nil))
	var workNotes []Note
	_ = json.Unmarshal(rec.Body.Bytes(), &workNotes)
	if len(workNotes) != 1 || workNotes[0].ID != "note-work" {
		t.Fatalf("expected only note-work, got %+v", workNotes)
	}

	// Move note between workspaces.
	raw, _ = json.Marshal(Note{ID: "note-work", Title: "Moved to personal", WorkspaceID: "ws_personal"})
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/notes", bytes.NewReader(raw)))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST move status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/notes?workspace_id=ws_personal", nil))
	var personalNotes []Note
	_ = json.Unmarshal(rec.Body.Bytes(), &personalNotes)
	if len(personalNotes) != 2 {
		t.Fatalf("expected 2 personal notes after move, got %d", len(personalNotes))
	}

	// Unknown workspace returns 400.
	raw, _ = json.Marshal(Note{Title: "Bad WS", WorkspaceID: "ws_missing"})
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/notes", bytes.NewReader(raw)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unknown workspace, got %d (%s)", rec.Code, rec.Body.String())
	}
}

func TestNotes_WorkspaceBackfillMigration(t *testing.T) {
	t.Run("prefers Personal case-insensitively without bumping updated_at", func(t *testing.T) {
		dbPath := filepath.Join(t.TempDir(), "ackbard.db")
		db, err := InitDB(dbPath)
		if err != nil {
			t.Fatalf("InitDB 1: %v", err)
		}
		origUpd := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
		if err := db.UpsertNote(&Note{ID: "legacy-1", Title: "Legacy", UpdatedAt: origUpd, CreatedAt: origUpd}); err != nil {
			t.Fatalf("UpsertNote: %v", err)
		}
		if err := db.CreateWorkspace(&Workspace{ID: "ws_alpha", Name: "Alpha"}); err != nil {
			t.Fatalf("CreateWorkspace alpha: %v", err)
		}
		if err := db.CreateWorkspace(&Workspace{ID: "ws_pers", Name: "pErSoNaL"}); err != nil {
			t.Fatalf("CreateWorkspace personal: %v", err)
		}
		_ = db.Close()

		db2, err := InitDB(dbPath)
		if err != nil {
			t.Fatalf("InitDB 2: %v", err)
		}
		defer db2.Close()

		got, err := db2.GetNote("legacy-1")
		if err != nil || got == nil {
			t.Fatalf("GetNote: %v, %+v", err, got)
		}
		if got.WorkspaceID != "ws_pers" {
			t.Fatalf("expected backfill to ws_pers, got %q", got.WorkspaceID)
		}
		if !got.UpdatedAt.Equal(origUpd) {
			t.Fatalf("backfill bumped updated_at: got %v want %v", got.UpdatedAt, origUpd)
		}
	})

	t.Run("falls back alphabetically when Personal does not exist", func(t *testing.T) {
		dbPath := filepath.Join(t.TempDir(), "ackbard.db")
		db, err := InitDB(dbPath)
		if err != nil {
			t.Fatalf("InitDB 1: %v", err)
		}
		origUpd := time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC)
		if err := db.UpsertNote(&Note{ID: "legacy-2", Title: "Legacy 2", UpdatedAt: origUpd, CreatedAt: origUpd}); err != nil {
			t.Fatalf("UpsertNote: %v", err)
		}
		if err := db.CreateWorkspace(&Workspace{ID: "ws_zeta", Name: "Zeta"}); err != nil {
			t.Fatalf("CreateWorkspace zeta: %v", err)
		}
		if err := db.CreateWorkspace(&Workspace{ID: "ws_beta", Name: "Beta"}); err != nil {
			t.Fatalf("CreateWorkspace beta: %v", err)
		}
		_ = db.Close()

		db2, err := InitDB(dbPath)
		if err != nil {
			t.Fatalf("InitDB 2: %v", err)
		}
		defer db2.Close()

		got, err := db2.GetNote("legacy-2")
		if err != nil || got == nil {
			t.Fatalf("GetNote: %v, %+v", err, got)
		}
		if got.WorkspaceID != "ws_beta" {
			t.Fatalf("expected alphabetical fallback ws_beta, got %q", got.WorkspaceID)
		}
		if !got.UpdatedAt.Equal(origUpd) {
			t.Fatalf("backfill bumped updated_at: got %v want %v", got.UpdatedAt, origUpd)
		}
	})
}

func TestNotes_LegacyDBUpgradeWithoutWorkspaceIDColumn(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "legacy.db")
	rawDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	origUpd := time.Date(2026, 11, 10, 8, 30, 0, 0, time.UTC)
	legacyDDL := []string{
		`CREATE TABLE settings (key TEXT PRIMARY KEY, value TEXT NOT NULL);`,
		`INSERT INTO settings (key, value) VALUES ('workspace_hierarchy_migrated_v1', '1');`,
		`CREATE TABLE workspaces (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			default_agent TEXT NOT NULL DEFAULT '',
			agent_accounts TEXT NOT NULL DEFAULT '{}',
			created_at TIMESTAMP NOT NULL,
			updated_at TIMESTAMP NOT NULL,
			deleted_at TIMESTAMP
		);`,
		`CREATE TABLE notes (
			id TEXT PRIMARY KEY,
			title TEXT DEFAULT '',
			kind TEXT DEFAULT 'text',
			body TEXT DEFAULT '',
			items_json TEXT DEFAULT '[]',
			color TEXT DEFAULT '',
			pinned INTEGER DEFAULT 0,
			archived INTEGER DEFAULT 0,
			created_at TIMESTAMP,
			updated_at TIMESTAMP,
			deleted_at TIMESTAMP
		);`,
	}
	for _, stmt := range legacyDDL {
		if _, err := rawDB.Exec(stmt); err != nil {
			_ = rawDB.Close()
			t.Fatalf("legacy DDL failed: %v", err)
		}
	}
	if _, err := rawDB.Exec(`INSERT INTO workspaces (id, name, created_at, updated_at) VALUES ('ws_personal', 'Personal', ?, ?);`, origUpd, origUpd); err != nil {
		_ = rawDB.Close()
		t.Fatalf("insert workspace: %v", err)
	}
	if _, err := rawDB.Exec(`INSERT INTO notes (id, title, body, created_at, updated_at) VALUES ('old-note', 'Legacy note', 'hello', ?, ?);`, origUpd, origUpd); err != nil {
		_ = rawDB.Close()
		t.Fatalf("insert note: %v", err)
	}
	_ = rawDB.Close()

	db, err := InitDB(dbPath)
	if err != nil {
		t.Fatalf("InitDB on legacy DB failed: %v", err)
	}
	defer db.Close()

	got, err := db.GetNote("old-note")
	if err != nil || got == nil {
		t.Fatalf("GetNote: %v, %+v", err, got)
	}
	if got.WorkspaceID != "ws_personal" {
		t.Fatalf("expected backfilled workspace ws_personal, got %q", got.WorkspaceID)
	}
	if !got.UpdatedAt.Equal(origUpd) {
		t.Fatalf("expected updated_at preserved (%v), got %v", origUpd, got.UpdatedAt)
	}
}

func TestNotes_DeleteWorkspaceClearsNotes(t *testing.T) {
	t.Run("reassigns to default remaining workspace when another exists", func(t *testing.T) {
		_, db := newTestNotesServer(t)
		if err := db.CreateWorkspace(&Workspace{ID: "ws_personal", Name: "Personal"}); err != nil {
			t.Fatalf("CreateWorkspace personal: %v", err)
		}
		if err := db.CreateWorkspace(&Workspace{ID: "ws_del", Name: "Temp"}); err != nil {
			t.Fatalf("CreateWorkspace temp: %v", err)
		}
		origUpd := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
		if err := db.UpsertNote(&Note{ID: "n-del", Title: "In temp", WorkspaceID: "ws_del", CreatedAt: origUpd, UpdatedAt: origUpd}); err != nil {
			t.Fatalf("UpsertNote: %v", err)
		}
		if err := db.DeleteWorkspace("ws_del"); err != nil {
			t.Fatalf("DeleteWorkspace: %v", err)
		}
		got, err := db.GetNote("n-del")
		if err != nil || got == nil {
			t.Fatalf("GetNote: %v, %+v", err, got)
		}
		if got.WorkspaceID != "ws_personal" {
			t.Fatalf("expected note reassigned to ws_personal, got %q", got.WorkspaceID)
		}
		if !got.UpdatedAt.After(origUpd) {
			t.Fatalf("expected updated_at bumped after DeleteWorkspace, got %v", got.UpdatedAt)
		}
	})

	t.Run("clears workspace_id when last workspace is deleted", func(t *testing.T) {
		_, db := newTestNotesServer(t)
		if err := db.CreateWorkspace(&Workspace{ID: "ws_only", Name: "Only"}); err != nil {
			t.Fatalf("CreateWorkspace: %v", err)
		}
		origUpd := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
		if err := db.UpsertNote(&Note{ID: "n-only", Title: "In only", WorkspaceID: "ws_only", CreatedAt: origUpd, UpdatedAt: origUpd}); err != nil {
			t.Fatalf("UpsertNote: %v", err)
		}
		if err := db.DeleteWorkspace("ws_only"); err != nil {
			t.Fatalf("DeleteWorkspace: %v", err)
		}
		got, err := db.GetNote("n-only")
		if err != nil || got == nil {
			t.Fatalf("GetNote: %v, %+v", err, got)
		}
		if got.WorkspaceID != "" {
			t.Fatalf("expected workspace_id cleared when 0 workspaces remain, got %q", got.WorkspaceID)
		}
		if !got.UpdatedAt.After(origUpd) {
			t.Fatalf("expected updated_at bumped after DeleteWorkspace, got %v", got.UpdatedAt)
		}
	})
}

func TestNotes_PeerSyncDeletedWorkspaceNotResurrected(t *testing.T) {
	_, dbA := newTestNotesServer(t)
	_, dbB := newTestNotesServer(t)

	for _, db := range []*DB{dbA, dbB} {
		if err := db.CreateWorkspace(&Workspace{ID: "ws_personal", Name: "Personal"}); err != nil {
			t.Fatalf("CreateWorkspace personal: %v", err)
		}
		if err := db.CreateWorkspace(&Workspace{ID: "ws_temp", Name: "Temp"}); err != nil {
			t.Fatalf("CreateWorkspace temp: %v", err)
		}
	}

	t1 := time.Date(2026, 12, 5, 1, 0, 0, 0, time.UTC)
	if err := dbB.UpsertNote(&Note{ID: "n-sync-del", Title: "On B", WorkspaceID: "ws_temp", CreatedAt: t1, UpdatedAt: t1}); err != nil {
		t.Fatalf("UpsertNote B: %v", err)
	}

	// Delete ws_temp on A and sync workspace tombstone to B.
	if err := dbA.DeleteWorkspace("ws_temp"); err != nil {
		t.Fatalf("DeleteWorkspace A: %v", err)
	}
	stateA, err := dbA.GetSyncStateSince(time.Time{}, "host-a")
	if err != nil {
		t.Fatalf("GetSyncStateSince A: %v", err)
	}
	if _, err := dbB.ApplySyncState(stateA); err != nil {
		t.Fatalf("ApplySyncState B: %v", err)
	}
	gotB, _ := dbB.GetNote("n-sync-del")
	if gotB == nil || gotB.WorkspaceID != "ws_personal" {
		t.Fatalf("expected workspace tombstone sync to reassign note to ws_personal, got %+v", gotB)
	}

	// A stale peer sends a newer note edit still pointing at deleted ws_temp -> must not resurrect ws_temp.
	future := time.Now().UTC().Add(time.Minute)
	stalePeerPayload := &SyncStatePayload{
		Notes: []Note{{ID: "n-sync-del", Title: "Edited on stale peer", Kind: "text", WorkspaceID: "ws_temp", CreatedAt: t1, UpdatedAt: future}},
	}
	if _, err := dbB.ApplySyncState(stalePeerPayload); err != nil {
		t.Fatalf("ApplySyncState stale peer: %v", err)
	}
	gotB, _ = dbB.GetNote("n-sync-del")
	if gotB == nil || gotB.Title != "Edited on stale peer" || gotB.WorkspaceID != "ws_personal" {
		t.Fatalf("expected deleted workspace_id not resurrected, got %+v", gotB)
	}
}

func TestNotes_LWWPeerSyncWorkspaceScenarios(t *testing.T) {
	_, dbA := newTestNotesServer(t)
	_, dbB := newTestNotesServer(t)

	for _, db := range []*DB{dbA, dbB} {
		if err := db.CreateWorkspace(&Workspace{ID: "ws_personal", Name: "Personal"}); err != nil {
			t.Fatalf("CreateWorkspace personal: %v", err)
		}
		if err := db.CreateWorkspace(&Workspace{ID: "ws_work", Name: "Work"}); err != nil {
			t.Fatalf("CreateWorkspace work: %v", err)
		}
	}

	t1 := time.Date(2026, 12, 5, 1, 0, 0, 0, time.UTC)
	t2 := t1.Add(10 * time.Second)
	t3 := t1.Add(20 * time.Second)

	// 1. Equal-timestamp adoption when local has empty workspace_id.
	if err := dbB.UpsertNote(&Note{ID: "sync-ws", Title: "Same", WorkspaceID: "", CreatedAt: t1, UpdatedAt: t1}); err != nil {
		t.Fatalf("UpsertNote B: %v", err)
	}
	if err := dbA.UpsertNote(&Note{ID: "sync-ws", Title: "Same", WorkspaceID: "ws_personal", CreatedAt: t1, UpdatedAt: t1}); err != nil {
		t.Fatalf("UpsertNote A: %v", err)
	}
	stateA, _ := dbA.GetSyncStateSince(time.Time{}, "host-a")
	if _, err := dbB.ApplySyncState(stateA); err != nil {
		t.Fatalf("ApplySyncState equal-ts: %v", err)
	}
	gotB, _ := dbB.GetNote("sync-ws")
	if gotB == nil || gotB.WorkspaceID != "ws_personal" {
		t.Fatalf("expected equal-timestamp adoption of ws_personal, got %+v", gotB)
	}

	// 2. Move propagation (newer timestamp with new workspace_id).
	if err := dbA.UpsertNote(&Note{ID: "sync-ws", Title: "Moved", WorkspaceID: "ws_work", CreatedAt: t1, UpdatedAt: t2}); err != nil {
		t.Fatalf("UpsertNote A move: %v", err)
	}
	stateA, _ = dbA.GetSyncStateSince(t1, "host-a")
	if _, err := dbB.ApplySyncState(stateA); err != nil {
		t.Fatalf("ApplySyncState move: %v", err)
	}
	gotB, _ = dbB.GetNote("sync-ws")
	if gotB == nil || gotB.WorkspaceID != "ws_work" {
		t.Fatalf("expected moved workspace ws_work, got %+v", gotB)
	}

	// 3. Un-upgraded peer sends newer edit with empty workspace_id -> preserves local workspace_id.
	legacyPayload := &SyncStatePayload{
		Notes: []Note{{ID: "sync-ws", Title: "Legacy peer edit", Kind: "text", WorkspaceID: "", CreatedAt: t1, UpdatedAt: t3}},
	}
	if _, err := dbB.ApplySyncState(legacyPayload); err != nil {
		t.Fatalf("ApplySyncState legacy peer: %v", err)
	}
	gotB, _ = dbB.GetNote("sync-ws")
	if gotB == nil || gotB.Title != "Legacy peer edit" || gotB.WorkspaceID != "ws_work" {
		t.Fatalf("expected preserved ws_work on legacy peer edit, got %+v", gotB)
	}
}

func TestNotes_ProjectScopingValidationAndFilter(t *testing.T) {
	srv, db := newTestNotesServer(t)
	mux := srv.Mux()

	wsPersonal := &Workspace{ID: "ws_personal", Name: "Personal"}
	wsWork := &Workspace{ID: "ws_work", Name: "Work"}
	if err := db.CreateWorkspace(wsPersonal); err != nil {
		t.Fatalf("CreateWorkspace personal: %v", err)
	}
	if err := db.CreateWorkspace(wsWork); err != nil {
		t.Fatalf("CreateWorkspace work: %v", err)
	}
	projAckbar := &Project{ID: "prj_ackbar", WorkspaceID: "ws_personal", Name: "Ackbar"}
	projNgl := &Project{ID: "prj_ngl", WorkspaceID: "ws_work", Name: "NGL"}
	if err := db.CreateProject(projAckbar); err != nil {
		t.Fatalf("CreateProject ackbar: %v", err)
	}
	if err := db.CreateProject(projNgl); err != nil {
		t.Fatalf("CreateProject ngl: %v", err)
	}

	// Create with project_id and omitted workspace_id auto-derives workspace_id.
	raw, _ := json.Marshal(Note{ID: "note-proj-1", Title: "Ackbar note", ProjectID: "prj_ackbar"})
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/notes", bytes.NewReader(raw)))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST with project_id status=%d body=%s", rec.Code, rec.Body.String())
	}
	var saved Note
	_ = json.Unmarshal(rec.Body.Bytes(), &saved)
	if saved.ProjectID != "prj_ackbar" || saved.WorkspaceID != "ws_personal" {
		t.Fatalf("expected prj_ackbar / ws_personal, got %+v", saved)
	}

	// Create second note in Work/NGL and third note with no project.
	raw, _ = json.Marshal(Note{ID: "note-proj-2", Title: "NGL note", WorkspaceID: "ws_work", ProjectID: "prj_ngl"})
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/notes", bytes.NewReader(raw)))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST note-proj-2 status=%d body=%s", rec.Code, rec.Body.String())
	}
	raw, _ = json.Marshal(Note{ID: "note-unscoped", Title: "General personal", WorkspaceID: "ws_personal"})
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/notes", bytes.NewReader(raw)))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST note-unscoped status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Filter GET /v1/notes?project_id=...
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/notes?project_id=prj_ackbar", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET filter status=%d", rec.Code)
	}
	var filtered []Note
	_ = json.Unmarshal(rec.Body.Bytes(), &filtered)
	if len(filtered) != 1 || filtered[0].ID != "note-proj-1" {
		t.Fatalf("expected only note-proj-1, got %+v", filtered)
	}

	// Update existing note to another workspace's project with omitted workspace_id re-derives workspace_id.
	raw, _ = json.Marshal(Note{ID: "note-proj-1", Title: "Moved to NGL", ProjectID: "prj_ngl"})
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/notes", bytes.NewReader(raw)))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST move project status=%d body=%s", rec.Code, rec.Body.String())
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &saved)
	if saved.ProjectID != "prj_ngl" || saved.WorkspaceID != "ws_work" {
		t.Fatalf("expected prj_ngl / ws_work, got %+v", saved)
	}

	// Explicit empty project_id clears project_id while preserving existing workspace_id.
	raw, _ = json.Marshal(Note{ID: "note-proj-1", Title: "Cleared project", ProjectID: ""})
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/notes", bytes.NewReader(raw)))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST clear project status=%d body=%s", rec.Code, rec.Body.String())
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &saved)
	if saved.ProjectID != "" || saved.WorkspaceID != "ws_work" {
		t.Fatalf("expected empty project_id / ws_work, got %+v", saved)
	}

	// Unknown project_id returns 400.
	raw, _ = json.Marshal(Note{Title: "Missing proj", ProjectID: "prj_missing"})
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/notes", bytes.NewReader(raw)))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "project not found") {
		t.Fatalf("expected 400 project not found, got %d (%s)", rec.Code, rec.Body.String())
	}

	// Mismatched project_id and workspace_id returns 400.
	raw, _ = json.Marshal(Note{Title: "Mismatch", WorkspaceID: "ws_personal", ProjectID: "prj_ngl"})
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/notes", bytes.NewReader(raw)))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "project does not belong to workspace") {
		t.Fatalf("expected 400 mismatch, got %d (%s)", rec.Code, rec.Body.String())
	}

	// Invalid project_id syntax returns 400.
	raw, _ = json.Marshal(Note{Title: "Bad ID", ProjectID: "prj/bad"})
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/notes", bytes.NewReader(raw)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid project_id, got %d (%s)", rec.Code, rec.Body.String())
	}
}

func TestNotes_DeleteProjectAndWorkspaceClearsProjectID(t *testing.T) {
	_, db := newTestNotesServer(t)
	if err := db.CreateWorkspace(&Workspace{ID: "ws_personal", Name: "Personal"}); err != nil {
		t.Fatalf("CreateWorkspace personal: %v", err)
	}
	if err := db.CreateWorkspace(&Workspace{ID: "ws_temp", Name: "Temp"}); err != nil {
		t.Fatalf("CreateWorkspace temp: %v", err)
	}
	if err := db.CreateProject(&Project{ID: "prj_p1", WorkspaceID: "ws_personal", Name: "P1"}); err != nil {
		t.Fatalf("CreateProject p1: %v", err)
	}
	if err := db.CreateProject(&Project{ID: "prj_t1", WorkspaceID: "ws_temp", Name: "T1"}); err != nil {
		t.Fatalf("CreateProject t1: %v", err)
	}

	t1 := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	if err := db.UpsertNote(&Note{ID: "n-p1", Title: "P1 note", WorkspaceID: "ws_personal", ProjectID: "prj_p1", CreatedAt: t1, UpdatedAt: t1}); err != nil {
		t.Fatalf("UpsertNote n-p1: %v", err)
	}
	if err := db.UpsertNote(&Note{ID: "n-t1", Title: "T1 note", WorkspaceID: "ws_temp", ProjectID: "prj_t1", CreatedAt: t1, UpdatedAt: t1}); err != nil {
		t.Fatalf("UpsertNote n-t1: %v", err)
	}

	if err := db.DeleteProject("prj_p1"); err != nil {
		t.Fatalf("DeleteProject: %v", err)
	}
	gotP1, _ := db.GetNote("n-p1")
	if gotP1 == nil || gotP1.ProjectID != "" || gotP1.WorkspaceID != "ws_personal" {
		t.Fatalf("expected prj_p1 cleared and ws_personal preserved, got %+v", gotP1)
	}
	if !gotP1.UpdatedAt.After(t1) {
		t.Fatalf("expected updated_at bumped after DeleteProject, got %v", gotP1.UpdatedAt)
	}

	if err := db.DeleteWorkspace("ws_temp"); err != nil {
		t.Fatalf("DeleteWorkspace: %v", err)
	}
	gotT1, _ := db.GetNote("n-t1")
	if gotT1 == nil || gotT1.ProjectID != "" || gotT1.WorkspaceID != "ws_personal" {
		t.Fatalf("expected prj_t1 cleared and workspace reassigned to ws_personal, got %+v", gotT1)
	}
}

func TestNotes_LWWPeerSyncProjectScenarios(t *testing.T) {
	_, dbA := newTestNotesServer(t)
	_, dbB := newTestNotesServer(t)

	for _, db := range []*DB{dbA, dbB} {
		if err := db.CreateWorkspace(&Workspace{ID: "ws_personal", Name: "Personal"}); err != nil {
			t.Fatalf("CreateWorkspace: %v", err)
		}
		if err := db.CreateProject(&Project{ID: "prj_a", WorkspaceID: "ws_personal", Name: "Ackbar"}); err != nil {
			t.Fatalf("CreateProject prj_a: %v", err)
		}
		if err := db.CreateProject(&Project{ID: "prj_b", WorkspaceID: "ws_personal", Name: "Beta"}); err != nil {
			t.Fatalf("CreateProject prj_b: %v", err)
		}
	}

	t1 := time.Date(2026, 12, 5, 1, 0, 0, 0, time.UTC)
	t2 := t1.Add(10 * time.Second)
	t3 := t1.Add(20 * time.Second)

	// 1. Equal-timestamp adoption when local has empty project_id.
	if err := dbB.UpsertNote(&Note{ID: "sync-proj", Title: "Same", WorkspaceID: "ws_personal", ProjectID: "", CreatedAt: t1, UpdatedAt: t1}); err != nil {
		t.Fatalf("UpsertNote B: %v", err)
	}
	if err := dbA.UpsertNote(&Note{ID: "sync-proj", Title: "Same", WorkspaceID: "ws_personal", ProjectID: "prj_a", CreatedAt: t1, UpdatedAt: t1}); err != nil {
		t.Fatalf("UpsertNote A: %v", err)
	}
	stateA, _ := dbA.GetSyncStateSince(time.Time{}, "host-a")
	if _, err := dbB.ApplySyncState(stateA); err != nil {
		t.Fatalf("ApplySyncState equal-ts project: %v", err)
	}
	gotB, _ := dbB.GetNote("sync-proj")
	if gotB == nil || gotB.ProjectID != "prj_a" {
		t.Fatalf("expected equal-timestamp adoption of prj_a, got %+v", gotB)
	}

	// 2. Clearing project_id on newer edit replicates across peers.
	if err := dbA.UpsertNote(&Note{ID: "sync-proj", Title: "Cleared", WorkspaceID: "ws_personal", ProjectID: "", CreatedAt: t1, UpdatedAt: t2}); err != nil {
		t.Fatalf("UpsertNote A clear: %v", err)
	}
	stateA, _ = dbA.GetSyncStateSince(t1, "host-a")
	if _, err := dbB.ApplySyncState(stateA); err != nil {
		t.Fatalf("ApplySyncState clear project: %v", err)
	}
	gotB, _ = dbB.GetNote("sync-proj")
	if gotB == nil || gotB.ProjectID != "" {
		t.Fatalf("expected project_id cleared across sync, got %+v", gotB)
	}

	// 3. Project deletion tombstone sync clears project_id and ignores stale peer edits pointing to deleted project.
	if err := dbB.UpsertNote(&Note{ID: "sync-proj-del", Title: "On B", WorkspaceID: "ws_personal", ProjectID: "prj_b", CreatedAt: t1, UpdatedAt: t1}); err != nil {
		t.Fatalf("UpsertNote sync-proj-del: %v", err)
	}
	if err := dbA.DeleteProject("prj_b"); err != nil {
		t.Fatalf("DeleteProject A: %v", err)
	}
	stateDel, _ := dbA.GetSyncStateSince(time.Time{}, "host-a")
	if _, err := dbB.ApplySyncState(stateDel); err != nil {
		t.Fatalf("ApplySyncState project delete: %v", err)
	}
	gotDel, _ := dbB.GetNote("sync-proj-del")
	if gotDel == nil || gotDel.ProjectID != "" {
		t.Fatalf("expected project tombstone sync to clear project_id, got %+v", gotDel)
	}

	// Stale peer sends newer edit referencing deleted prj_b -> project_id must stay empty.
	future := time.Now().UTC().Add(time.Minute)
	if _, err := dbB.ApplySyncState(&SyncStatePayload{
		Notes: []Note{{ID: "sync-proj-del", Title: "Stale edit", Kind: "text", WorkspaceID: "ws_personal", ProjectID: "prj_b", CreatedAt: t1, UpdatedAt: future}},
	}); err != nil {
		t.Fatalf("ApplySyncState stale project peer: %v", err)
	}
	gotDel, _ = dbB.GetNote("sync-proj-del")
	if gotDel == nil || gotDel.Title != "Stale edit" || gotDel.ProjectID != "" {
		t.Fatalf("expected deleted project_id not resurrected, got %+v", gotDel)
	}

	// 4. applyProject tombstone respects LWW updated_at guard (does not downgrade newer note updated_at).
	if err := dbA.CreateProject(&Project{ID: "prj_lww", WorkspaceID: "ws_personal", Name: "LWW", CreatedAt: t1, UpdatedAt: t1}); err != nil {
		t.Fatalf("CreateProject prj_lww: %v", err)
	}
	if err := dbB.CreateProject(&Project{ID: "prj_lww", WorkspaceID: "ws_personal", Name: "LWW", CreatedAt: t1, UpdatedAt: t1}); err != nil {
		t.Fatalf("CreateProject prj_lww B: %v", err)
	}
	if err := dbB.UpsertNote(&Note{ID: "sync-lww-guard", Title: "Newer", WorkspaceID: "ws_personal", ProjectID: "prj_lww", CreatedAt: t1, UpdatedAt: t3}); err != nil {
		t.Fatalf("UpsertNote sync-lww-guard: %v", err)
	}
	delTime := t2
	if _, err := dbB.ApplySyncState(&SyncStatePayload{
		Projects: []Project{{ID: "prj_lww", WorkspaceID: "ws_personal", Name: "LWW", CreatedAt: t1, UpdatedAt: delTime, DeletedAt: &delTime}},
	}); err != nil {
		t.Fatalf("ApplySyncState older project tombstone: %v", err)
	}
	gotLWW, _ := dbB.GetNote("sync-lww-guard")
	if gotLWW == nil || gotLWW.ProjectID != "" || !gotLWW.UpdatedAt.Equal(t3) {
		t.Fatalf("expected project_id cleared while preserving newer updated_at=%v, got %+v", t3, gotLWW)
	}
}

func TestNotes_DeleteProjectEmitsNotesChangedSSE(t *testing.T) {
	srv, db := newTestNotesServer(t)
	mux := srv.Mux()

	if err := db.CreateWorkspace(&Workspace{ID: "ws_sse", Name: "SSEWS"}); err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}
	if err := db.CreateProject(&Project{ID: "prj_sse", WorkspaceID: "ws_sse", Name: "SSEProj"}); err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	if err := db.UpsertNote(&Note{ID: "n-sse", Title: "Attached", WorkspaceID: "ws_sse", ProjectID: "prj_sse"}); err != nil {
		t.Fatalf("UpsertNote: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	rec := &flushRecorder{
		ResponseRecorder: httptest.NewRecorder(),
		flushed:          make(chan struct{}, 8),
	}
	req := httptest.NewRequest(http.MethodGet, "/v1/events", nil).WithContext(ctx)

	done := make(chan struct{})
	go func() {
		defer close(done)
		mux.ServeHTTP(rec, req)
	}()

	select {
	case <-rec.flushed:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for initial SSE flush")
	}

	delRec := httptest.NewRecorder()
	mux.ServeHTTP(delRec, httptest.NewRequest(http.MethodDelete, "/v1/projects/prj_sse", nil))
	if delRec.Code != http.StatusOK {
		t.Fatalf("DELETE /v1/projects/prj_sse status=%d body=%s", delRec.Code, delRec.Body.String())
	}

	deadline := time.After(2 * time.Second)
	for i := 0; i < 2; i++ {
		select {
		case <-rec.flushed:
		case <-deadline:
			cancel()
			<-done
			t.Fatalf("timed out waiting for SSE flushes (%d/2), got:\n%s", i, rec.Body.String())
		}
	}
	cancel()
	<-done

	body := rec.Body.String()
	if !strings.Contains(body, "event: notes_changed") || !strings.Contains(body, `"action":"project_delete"`) {
		t.Fatalf("expected notes_changed project_delete SSE event, got:\n%s", body)
	}
}
