package daemon

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

func (s *Server) broadcastNotesChanged(noteID, action string) {
	payload, err := json.Marshal(map[string]string{
		"note_id": noteID,
		"action":  action,
	})
	if err != nil {
		return
	}
	msg := string(payload)

	s.subMutex.Lock()
	defer s.subMutex.Unlock()

	for ch := range s.noteSubscribers {
		select {
		case ch <- msg:
		default:
			// slow consumer, drop event
		}
	}
}

func (s *Server) handleNotes(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		if r.URL.Query().Get("federated") == "true" {
			s.PullFromPeersWithTimeout(r.Context(), 1500*time.Millisecond)
		}
		includeArchived := r.URL.Query().Get("include_archived") == "true"
		workspaceID := strings.TrimSpace(r.URL.Query().Get("workspace_id"))
		projectID := strings.TrimSpace(r.URL.Query().Get("project_id"))
		notes, err := s.db.ListNotes(includeArchived, workspaceID, projectID)
		if err != nil {
			http.Error(w, "Failed to list notes: "+err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(notes)

	case http.MethodPost:
		r.Body = http.MaxBytesReader(w, r.Body, 256*1024)
		var note Note
		if err := json.NewDecoder(r.Body).Decode(&note); err != nil {
			http.Error(w, "Invalid note payload: "+err.Error(), http.StatusBadRequest)
			return
		}
		if err := ValidateAndNormalizeNote(&note); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		note.UpdatedAt = time.Now().UTC()
		note.DeletedAt = nil
		var proj *Project
		if note.ProjectID != "" {
			var err error
			proj, err = s.db.GetProject(note.ProjectID)
			if err != nil {
				http.Error(w, "Failed to verify project: "+err.Error(), http.StatusInternalServerError)
				return
			}
			if proj == nil {
				http.Error(w, "project not found", http.StatusBadRequest)
				return
			}
			if note.WorkspaceID == "" {
				note.WorkspaceID = proj.WorkspaceID
			}
		}
		if existing, err := s.db.GetNote(note.ID); err == nil && existing != nil {
			note.CreatedAt = existing.CreatedAt
			if note.WorkspaceID == "" && existing.WorkspaceID != "" {
				note.WorkspaceID = existing.WorkspaceID
			}
		}
		if note.WorkspaceID == "" {
			note.WorkspaceID = s.db.ResolveDefaultNoteWorkspaceID()
		}
		if proj != nil && note.WorkspaceID != "" && proj.WorkspaceID != note.WorkspaceID {
			http.Error(w, "project does not belong to workspace", http.StatusBadRequest)
			return
		}
		if note.WorkspaceID != "" {
			ws, err := s.db.GetWorkspace(note.WorkspaceID)
			if err != nil {
				http.Error(w, "Failed to verify workspace: "+err.Error(), http.StatusInternalServerError)
				return
			}
			if ws == nil {
				http.Error(w, "workspace not found", http.StatusBadRequest)
				return
			}
		}
		if err := s.db.UpsertNote(&note); err != nil {
			http.Error(w, "Failed to save note: "+err.Error(), http.StatusInternalServerError)
			return
		}
		s.broadcastNotesChanged(note.ID, "upsert")
		s.pushSyncPayload(&SyncStatePayload{Notes: []Note{note}})

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(note)

	case http.MethodDelete:
		id := strings.TrimSpace(r.URL.Query().Get("id"))
		if id == "" {
			http.Error(w, "Missing note id", http.StatusBadRequest)
			return
		}
		tombstone, err := s.db.SoftDeleteNote(id, time.Now().UTC())
		if err != nil {
			http.Error(w, "Failed to delete note: "+err.Error(), http.StatusInternalServerError)
			return
		}
		if tombstone == nil {
			http.Error(w, "Note not found", http.StatusNotFound)
			return
		}
		s.broadcastNotesChanged(id, "delete")
		s.pushSyncPayload(&SyncStatePayload{Notes: []Note{*tombstone}})

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{
			"status": "deleted",
			"id":     id,
		})

	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}
