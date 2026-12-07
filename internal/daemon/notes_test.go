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
	listA, _ := dbA.ListNotes(true, "")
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
