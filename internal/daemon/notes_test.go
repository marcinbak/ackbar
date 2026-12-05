package daemon

import (
	"bufio"
	"bytes"
	"context"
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
	listA, _ := dbA.ListNotes(true)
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
