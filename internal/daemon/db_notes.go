package daemon

import (
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	MaxNoteTitleRunes    = 200
	MaxNoteBodyRunes     = 20000
	MaxNoteItems         = 200
	MaxNoteItemTextRunes = 500
	MaxNoteIDLen         = 128
)

var allowedNoteColors = map[string]bool{
	"":       true,
	"blue":   true,
	"cyan":   true,
	"green":  true,
	"yellow": true,
	"orange": true,
	"red":    true,
}

type NoteChecklistItem struct {
	ID      string `json:"id"`
	Text    string `json:"text"`
	Checked bool   `json:"checked"`
	Order   int    `json:"order"`
}

type Note struct {
	ID          string              `json:"id"`
	Title       string              `json:"title"`
	Kind        string              `json:"kind"`
	Body        string              `json:"body"`
	Items       []NoteChecklistItem `json:"items"`
	Color       string              `json:"color"`
	Pinned      bool                `json:"pinned"`
	Archived    bool                `json:"archived"`
	WorkspaceID string              `json:"workspace_id"`
	ProjectID   string              `json:"project_id"`
	CreatedAt   time.Time           `json:"created_at"`
	UpdatedAt   time.Time           `json:"updated_at"`
	DeletedAt   *time.Time          `json:"deleted_at,omitempty"`
}

func generateNoteUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func validateOptionalNoteHierarchyID(val, field string) (string, error) {
	val = strings.TrimSpace(val)
	if val == "" {
		return "", nil
	}
	if len(val) > MaxNoteIDLen {
		return "", fmt.Errorf("invalid %s", field)
	}
	for _, r := range val {
		if unicode.IsSpace(r) || unicode.IsControl(r) || r == '/' || r == '\\' {
			return "", fmt.Errorf("invalid %s", field)
		}
	}
	return val, nil
}

func ValidateAndNormalizeNote(n *Note) error {
	if n == nil {
		return fmt.Errorf("note payload is required")
	}
	n.ID = strings.TrimSpace(n.ID)
	if n.ID == "" {
		n.ID = generateNoteUUID()
	} else if len(n.ID) > MaxNoteIDLen || strings.ContainsAny(n.ID, " \t\r\n/\\") {
		return fmt.Errorf("invalid note id")
	}

	var err error
	if n.WorkspaceID, err = validateOptionalNoteHierarchyID(n.WorkspaceID, "workspace_id"); err != nil {
		return err
	}
	if n.ProjectID, err = validateOptionalNoteHierarchyID(n.ProjectID, "project_id"); err != nil {
		return err
	}

	n.Kind = strings.ToLower(strings.TrimSpace(n.Kind))
	if n.Kind == "" {
		n.Kind = "text"
	}
	if n.Kind != "text" && n.Kind != "checklist" {
		return fmt.Errorf("invalid note kind: must be 'text' or 'checklist'")
	}

	n.Color = strings.ToLower(strings.TrimSpace(n.Color))
	if !allowedNoteColors[n.Color] {
		return fmt.Errorf("invalid note color: %q", n.Color)
	}

	if utf8.RuneCountInString(n.Title) > MaxNoteTitleRunes {
		return fmt.Errorf("note title exceeds %d characters", MaxNoteTitleRunes)
	}
	if utf8.RuneCountInString(n.Body) > MaxNoteBodyRunes {
		return fmt.Errorf("note body exceeds %d characters", MaxNoteBodyRunes)
	}
	if len(n.Items) > MaxNoteItems {
		return fmt.Errorf("checklist exceeds %d items", MaxNoteItems)
	}
	if n.Items == nil {
		n.Items = []NoteChecklistItem{}
	}
	for i := range n.Items {
		if utf8.RuneCountInString(n.Items[i].Text) > MaxNoteItemTextRunes {
			return fmt.Errorf("checklist item %d exceeds %d characters", i+1, MaxNoteItemTextRunes)
		}
		n.Items[i].ID = strings.TrimSpace(n.Items[i].ID)
		if n.Items[i].ID == "" {
			n.Items[i].ID = generateNoteUUID()
		} else if len(n.Items[i].ID) > MaxNoteIDLen || strings.ContainsAny(n.Items[i].ID, " \t\r\n/\\") {
			return fmt.Errorf("invalid checklist item id")
		}
		n.Items[i].Order = i
	}
	return nil
}

func scanNoteRow(scanner interface{ Scan(dest ...any) error }) (*Note, error) {
	var n Note
	var itemsJSON string
	var pinnedInt, archivedInt int
	var createdAt, updatedAt sql.NullTime
	var deletedAt sql.NullTime

	if err := scanner.Scan(
		&n.ID, &n.Title, &n.Kind, &n.Body, &itemsJSON, &n.Color,
		&pinnedInt, &archivedInt, &n.WorkspaceID, &n.ProjectID, &createdAt, &updatedAt, &deletedAt,
	); err != nil {
		return nil, err
	}
	n.Pinned = pinnedInt != 0
	n.Archived = archivedInt != 0
	if createdAt.Valid {
		n.CreatedAt = createdAt.Time.UTC()
	}
	if updatedAt.Valid {
		n.UpdatedAt = updatedAt.Time.UTC()
	}
	if deletedAt.Valid {
		t := deletedAt.Time.UTC()
		n.DeletedAt = &t
	}
	n.Items = []NoteChecklistItem{}
	if strings.TrimSpace(itemsJSON) != "" {
		_ = json.Unmarshal([]byte(itemsJSON), &n.Items)
		if n.Items == nil {
			n.Items = []NoteChecklistItem{}
		}
	}
	if n.Kind == "" {
		n.Kind = "text"
	}
	return &n, nil
}

func (d *DB) ResolveDefaultNoteWorkspaceID() string {
	return resolveDefaultNoteWorkspaceID(d.db)
}

func (d *DB) isWorkspaceDeleted(id string) bool {
	id = strings.TrimSpace(id)
	if id == "" {
		return false
	}
	var marker int
	return d.db.QueryRow(`SELECT 1 FROM workspaces WHERE id = ? AND deleted_at IS NOT NULL LIMIT 1;`, id).Scan(&marker) == nil
}

func (d *DB) isProjectDeleted(id string) bool {
	id = strings.TrimSpace(id)
	if id == "" {
		return false
	}
	var marker int
	return d.db.QueryRow(`SELECT 1 FROM projects WHERE id = ? AND deleted_at IS NOT NULL LIMIT 1;`, id).Scan(&marker) == nil
}

func (d *DB) ListNotes(includeArchived bool, workspaceID, projectID string) ([]Note, error) {
	query := `
		SELECT id, title, kind, body, items_json, color, pinned, archived, COALESCE(workspace_id, ''), COALESCE(project_id, ''), created_at, updated_at, deleted_at
		FROM notes
		WHERE deleted_at IS NULL
	`
	var args []any
	if !includeArchived {
		query += " AND archived = 0"
	}
	workspaceID = strings.TrimSpace(workspaceID)
	if workspaceID != "" {
		query += " AND workspace_id = ?"
		args = append(args, workspaceID)
	}
	projectID = strings.TrimSpace(projectID)
	if projectID != "" {
		query += " AND project_id = ?"
		args = append(args, projectID)
	}
	query += " ORDER BY pinned DESC, updated_at DESC;"

	rows, err := d.db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to list notes: %w", err)
	}
	defer rows.Close()

	notes := []Note{}
	for rows.Next() {
		n, err := scanNoteRow(rows)
		if err != nil {
			return nil, err
		}
		notes = append(notes, *n)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return notes, nil
}

func (d *DB) GetNote(id string) (*Note, error) {
	row := d.db.QueryRow(`
		SELECT id, title, kind, body, items_json, color, pinned, archived, COALESCE(workspace_id, ''), COALESCE(project_id, ''), created_at, updated_at, deleted_at
		FROM notes WHERE id = ?;
	`, id)
	n, err := scanNoteRow(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return n, err
}

func (d *DB) UpsertNote(n *Note) error {
	if err := ValidateAndNormalizeNote(n); err != nil {
		return err
	}
	now := time.Now().UTC()
	if n.UpdatedAt.IsZero() {
		n.UpdatedAt = now
	} else {
		n.UpdatedAt = n.UpdatedAt.UTC()
	}
	if n.CreatedAt.IsZero() {
		n.CreatedAt = n.UpdatedAt
	} else {
		n.CreatedAt = n.CreatedAt.UTC()
	}

	itemsBytes, err := json.Marshal(n.Items)
	if err != nil {
		return fmt.Errorf("failed to marshal note items: %w", err)
	}

	pinnedInt := 0
	if n.Pinned {
		pinnedInt = 1
	}
	archivedInt := 0
	if n.Archived {
		archivedInt = 1
	}

	var delAt sql.NullTime
	if n.DeletedAt != nil {
		delAt = sql.NullTime{Time: n.DeletedAt.UTC(), Valid: true}
	}

	query := `
		INSERT INTO notes (id, title, kind, body, items_json, color, pinned, archived, workspace_id, project_id, created_at, updated_at, deleted_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			title = excluded.title,
			kind = excluded.kind,
			body = excluded.body,
			items_json = excluded.items_json,
			color = excluded.color,
			pinned = excluded.pinned,
			archived = excluded.archived,
			workspace_id = excluded.workspace_id,
			project_id = excluded.project_id,
			updated_at = excluded.updated_at,
			deleted_at = excluded.deleted_at;
	`
	_, err = d.db.Exec(
		query,
		n.ID, n.Title, n.Kind, n.Body, string(itemsBytes), n.Color,
		pinnedInt, archivedInt, n.WorkspaceID, n.ProjectID, n.CreatedAt, n.UpdatedAt, delAt,
	)
	if err != nil {
		return fmt.Errorf("failed to upsert note: %w", err)
	}
	return nil
}

func (d *DB) SoftDeleteNote(id string, deletedAt time.Time) (*Note, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, fmt.Errorf("note id is required")
	}
	if deletedAt.IsZero() {
		deletedAt = time.Now().UTC()
	} else {
		deletedAt = deletedAt.UTC()
	}

	existing, err := d.GetNote(id)
	if err != nil {
		return nil, err
	}
	if existing == nil {
		return nil, nil
	}

	_, err = d.db.Exec("UPDATE notes SET deleted_at = ?, updated_at = ? WHERE id = ?;", deletedAt, deletedAt, id)
	if err != nil {
		return nil, fmt.Errorf("failed to soft-delete note: %w", err)
	}
	existing.DeletedAt = &deletedAt
	existing.UpdatedAt = deletedAt
	return existing, nil
}

func (d *DB) listNotesForSync(since time.Time) ([]Note, error) {
	rows, err := d.db.Query(`
		SELECT id, title, kind, body, items_json, color, pinned, archived, COALESCE(workspace_id, ''), COALESCE(project_id, ''), created_at, updated_at, deleted_at
		FROM notes;
	`)
	if err != nil {
		return nil, fmt.Errorf("failed to query notes for sync: %w", err)
	}
	defer rows.Close()

	var result []Note
	for rows.Next() {
		n, err := scanNoteRow(rows)
		if err != nil {
			continue
		}
		if since.IsZero() || n.UpdatedAt.After(since) {
			result = append(result, *n)
		}
	}
	return result, rows.Err()
}

func (d *DB) applySyncedNotes(incomingNotes []Note) int {
	applied := 0
	for i := range incomingNotes {
		incoming := incomingNotes[i]
		if strings.TrimSpace(incoming.ID) == "" {
			continue
		}
		if err := ValidateAndNormalizeNote(&incoming); err != nil {
			continue
		}
		if incoming.WorkspaceID != "" && d.isWorkspaceDeleted(incoming.WorkspaceID) {
			incoming.WorkspaceID = ""
		}
		if incoming.ProjectID != "" && d.isProjectDeleted(incoming.ProjectID) {
			incoming.ProjectID = ""
		}
		var existingUpdAt sql.NullTime
		var existingWS, existingProj string
		err := d.db.QueryRow("SELECT updated_at, COALESCE(workspace_id, ''), COALESCE(project_id, '') FROM notes WHERE id = ?;", incoming.ID).Scan(&existingUpdAt, &existingWS, &existingProj)
		if err == nil && existingUpdAt.Valid {
			if incoming.UpdatedAt.Equal(existingUpdAt.Time) {
				updated := false
				newWS := existingWS
				newProj := existingProj
				if existingWS == "" && incoming.WorkspaceID != "" {
					newWS = incoming.WorkspaceID
					updated = true
				}
				if existingProj == "" && incoming.ProjectID != "" {
					if newWS == "" {
						newProj = incoming.ProjectID
						updated = true
					} else if proj, pErr := d.GetProject(incoming.ProjectID); pErr == nil && (proj == nil || proj.WorkspaceID == newWS) {
						newProj = incoming.ProjectID
						updated = true
					}
				}
				if updated {
					if _, uErr := d.db.Exec("UPDATE notes SET workspace_id = ?, project_id = ? WHERE id = ?;", newWS, newProj, incoming.ID); uErr == nil {
						applied++
					}
				}
				continue
			}
			if !incoming.UpdatedAt.After(existingUpdAt.Time) {
				continue
			}
		}
		if incoming.WorkspaceID == "" {
			if err == nil && existingWS != "" && !d.isWorkspaceDeleted(existingWS) {
				incoming.WorkspaceID = existingWS
			} else {
				incoming.WorkspaceID = d.ResolveDefaultNoteWorkspaceID()
			}
		}
		if incoming.WorkspaceID != "" && incoming.ProjectID != "" {
			if proj, pErr := d.GetProject(incoming.ProjectID); pErr == nil && proj != nil && proj.WorkspaceID != incoming.WorkspaceID {
				incoming.ProjectID = ""
			}
		}
		if err := d.UpsertNote(&incoming); err == nil {
			applied++
		}
	}
	return applied
}
