package daemon

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"time"
	"unicode"
)

var (
	ErrHierarchyConflict = errors.New("hierarchy name conflict")
	ErrHierarchyNotFound = errors.New("hierarchy entity not found")
	ErrHierarchyInvalid  = errors.New("invalid hierarchy name")
)

type Workspace struct {
	ID            string            `json:"id"`
	Name          string            `json:"name"`
	DefaultAgent  string            `json:"default_agent,omitempty"`
	AgentAccounts map[string]string `json:"agent_accounts,omitempty"`
	CreatedAt     time.Time         `json:"created_at"`
	UpdatedAt     time.Time         `json:"updated_at"`
	DeletedAt     *time.Time        `json:"deleted_at,omitempty"`
	Projects      []Project         `json:"projects,omitempty"`
}

type Project struct {
	ID          string       `json:"id"`
	WorkspaceID string       `json:"workspace_id"`
	Name        string       `json:"name"`
	ProjectDir  string       `json:"project_dir,omitempty"`
	GitURL      string       `json:"git_url,omitempty"`
	CreatedAt   time.Time    `json:"created_at"`
	UpdatedAt   time.Time    `json:"updated_at"`
	DeletedAt   *time.Time   `json:"deleted_at,omitempty"`
	Subprojects []Subproject `json:"subprojects,omitempty"`
}

type Subproject struct {
	ID         string     `json:"id"`
	ProjectID  string     `json:"project_id"`
	Name       string     `json:"name"`
	ProjectDir string     `json:"project_dir,omitempty"`
	GitURL     string     `json:"git_url,omitempty"`
	Subpath    string     `json:"subpath,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
	DeletedAt  *time.Time `json:"deleted_at,omitempty"`
}

func ValidateHierarchyName(name string) error {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return fmt.Errorf("%w: name cannot be empty", ErrHierarchyInvalid)
	}
	if trimmed == "." {
		return fmt.Errorf("%w: name cannot be '.'", ErrHierarchyInvalid)
	}
	if len([]rune(trimmed)) > 64 {
		return fmt.Errorf("%w: name exceeds 64 characters", ErrHierarchyInvalid)
	}
	if strings.Contains(trimmed, "/") || strings.Contains(trimmed, "\\") || strings.Contains(trimmed, "..") {
		return fmt.Errorf("%w: name cannot contain slashes or '..'", ErrHierarchyInvalid)
	}
	for _, r := range trimmed {
		if unicode.IsControl(r) {
			return fmt.Errorf("%w: name cannot contain control characters", ErrHierarchyInvalid)
		}
	}
	return nil
}

func deterministicHierarchyID(prefix, normalizedPath string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(normalizedPath))))
	return prefix + "_" + hex.EncodeToString(sum[:])[:12]
}

func newRandomHierarchyID(prefix string) string {
	id := strings.ReplaceAll(generateUUID(), "-", "")
	if len(id) > 12 {
		id = id[:12]
	}
	return prefix + "_" + id
}

func marshalAgentAccounts(m map[string]string) string {
	if len(m) == 0 {
		return "{}"
	}
	b, err := json.Marshal(m)
	if err != nil {
		return "{}"
	}
	return string(b)
}

func unmarshalAgentAccounts(raw string) map[string]string {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "{}" {
		return nil
	}
	var m map[string]string
	if err := json.Unmarshal([]byte(raw), &m); err != nil || len(m) == 0 {
		return nil
	}
	return m
}

func validateHierarchyID(id string) error {
	trimmed := strings.TrimSpace(id)
	if trimmed == "" || len([]rune(trimmed)) > 64 {
		return fmt.Errorf("%w: invalid id", ErrHierarchyInvalid)
	}
	if strings.Contains(trimmed, "/") || strings.Contains(trimmed, "\\") || strings.Contains(trimmed, "..") {
		return fmt.Errorf("%w: id cannot contain path separators", ErrHierarchyInvalid)
	}
	for _, r := range trimmed {
		if unicode.IsControl(r) {
			return fmt.Errorf("%w: id cannot contain control characters", ErrHierarchyInvalid)
		}
	}
	return nil
}

func validateHierarchyMeta(projectDir, gitURL string) error {
	for _, s := range []string{projectDir, gitURL} {
		if len([]rune(s)) > 1024 {
			return fmt.Errorf("%w: metadata exceeds 1024 characters", ErrHierarchyInvalid)
		}
		for _, r := range s {
			if unicode.IsControl(r) {
				return fmt.Errorf("%w: metadata cannot contain control characters", ErrHierarchyInvalid)
			}
		}
	}
	if projectDir != "" {
		for _, seg := range strings.FieldsFunc(projectDir, func(r rune) bool { return r == '/' || r == '\\' }) {
			if seg == ".." {
				return fmt.Errorf("%w: project_dir cannot contain '..' segments", ErrHierarchyInvalid)
			}
		}
	}
	if gitURL != "" {
		if err := validateGitCloneURL(gitURL); err != nil {
			return fmt.Errorf("%w: %w", ErrHierarchyInvalid, err)
		}
	}
	return nil
}

func validateSubpath(raw string) (string, error) {
	if len([]rune(raw)) > 1024 {
		return "", fmt.Errorf("%w: subpath exceeds 1024 characters", ErrHierarchyInvalid)
	}
	for _, r := range raw {
		if unicode.IsControl(r) {
			return "", fmt.Errorf("%w: subpath cannot contain control characters", ErrHierarchyInvalid)
		}
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	if strings.Contains(trimmed, "\\") {
		return "", fmt.Errorf("%w: subpath cannot contain backslashes", ErrHierarchyInvalid)
	}
	if strings.HasPrefix(trimmed, "/") || filepath.IsAbs(trimmed) || (len(trimmed) >= 2 && trimmed[1] == ':') {
		return "", fmt.Errorf("%w: subpath must be relative", ErrHierarchyInvalid)
	}
	for _, seg := range strings.Split(trimmed, "/") {
		if seg == ".." {
			return "", fmt.Errorf("%w: subpath cannot contain '..' segments", ErrHierarchyInvalid)
		}
	}
	cleaned := path.Clean(trimmed)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "/") || strings.HasPrefix(cleaned, "../") {
		return "", fmt.Errorf("%w: invalid subpath", ErrHierarchyInvalid)
	}
	return cleaned, nil
}

func isUniqueConstraintErr(err error) bool {
	if err == nil {
		return false
	}
	return strings.Contains(strings.ToLower(err.Error()), "unique constraint")
}

// migrateWorkspaceHierarchy creates the 3-level relational hierarchy tables, adds FK columns
// to sessions/tasks/node_host_paths, and runs a deterministic idempotent migration from tree_nodes.
func migrateWorkspaceHierarchy(db *sql.DB) error {
	ddl := []string{
		`CREATE TABLE IF NOT EXISTS workspaces (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			default_agent TEXT NOT NULL DEFAULT '',
			agent_accounts TEXT NOT NULL DEFAULT '{}',
			created_at TIMESTAMP NOT NULL,
			updated_at TIMESTAMP NOT NULL,
			deleted_at TIMESTAMP
		);`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_workspaces_active_name ON workspaces(LOWER(name)) WHERE deleted_at IS NULL;`,
		`CREATE INDEX IF NOT EXISTS idx_workspaces_updated_at ON workspaces(updated_at);`,

		`CREATE TABLE IF NOT EXISTS projects (
			id TEXT PRIMARY KEY,
			workspace_id TEXT NOT NULL REFERENCES workspaces(id),
			name TEXT NOT NULL,
			project_dir TEXT DEFAULT '',
			git_url TEXT DEFAULT '',
			created_at TIMESTAMP NOT NULL,
			updated_at TIMESTAMP NOT NULL,
			deleted_at TIMESTAMP
		);`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_projects_active_name ON projects(workspace_id, LOWER(name)) WHERE deleted_at IS NULL;`,
		`CREATE INDEX IF NOT EXISTS idx_projects_workspace ON projects(workspace_id);`,
		`CREATE INDEX IF NOT EXISTS idx_projects_updated_at ON projects(updated_at);`,

		`CREATE TABLE IF NOT EXISTS subprojects (
			id TEXT PRIMARY KEY,
			project_id TEXT NOT NULL REFERENCES projects(id),
			name TEXT NOT NULL,
			project_dir TEXT DEFAULT '',
			git_url TEXT DEFAULT '',
			subpath TEXT DEFAULT '',
			created_at TIMESTAMP NOT NULL,
			updated_at TIMESTAMP NOT NULL,
			deleted_at TIMESTAMP
		);`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_subprojects_active_name ON subprojects(project_id, LOWER(name)) WHERE deleted_at IS NULL;`,
		`CREATE INDEX IF NOT EXISTS idx_subprojects_project ON subprojects(project_id);`,
		`CREATE INDEX IF NOT EXISTS idx_subprojects_updated_at ON subprojects(updated_at);`,
	}
	for _, stmt := range ddl {
		if _, err := db.Exec(stmt); err != nil {
			return fmt.Errorf("failed workspace hierarchy DDL: %w", err)
		}
	}

	alterStmts := []string{
		"ALTER TABLE sessions ADD COLUMN workspace_id TEXT DEFAULT '';",
		"ALTER TABLE sessions ADD COLUMN project_id TEXT DEFAULT '';",
		"ALTER TABLE sessions ADD COLUMN subproject_id TEXT DEFAULT '';",
		"ALTER TABLE tasks ADD COLUMN workspace_id TEXT DEFAULT '';",
		"ALTER TABLE tasks ADD COLUMN project_id TEXT DEFAULT '';",
		"ALTER TABLE tasks ADD COLUMN subproject_id TEXT DEFAULT '';",
		"ALTER TABLE node_host_paths ADD COLUMN workspace_id TEXT DEFAULT '';",
		"ALTER TABLE node_host_paths ADD COLUMN project_id TEXT DEFAULT '';",
		"ALTER TABLE node_host_paths ADD COLUMN subproject_id TEXT DEFAULT '';",
		"ALTER TABLE subprojects ADD COLUMN subpath TEXT DEFAULT '';",
		"ALTER TABLE notes ADD COLUMN workspace_id TEXT NOT NULL DEFAULT '';",
		"ALTER TABLE notes ADD COLUMN project_id TEXT NOT NULL DEFAULT '';",
	}
	for _, stmt := range alterStmts {
		_, _ = db.Exec(stmt)
	}
	_, _ = db.Exec("CREATE INDEX IF NOT EXISTS idx_sessions_workspace_id ON sessions(workspace_id);")
	_, _ = db.Exec("CREATE INDEX IF NOT EXISTS idx_tasks_workspace_id ON tasks(workspace_id);")
	_, _ = db.Exec("CREATE INDEX IF NOT EXISTS idx_notes_workspace_id ON notes(workspace_id);")
	_, _ = db.Exec("CREATE INDEX IF NOT EXISTS idx_notes_project_id ON notes(project_id);")

	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("failed to begin workspace migration tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	// Gate one-time legacy tree_nodes migration so deleted workspaces are never resurrected on restart.
	var migrated string
	_ = tx.QueryRow(`SELECT value FROM settings WHERE key = 'workspace_hierarchy_migrated_v1';`).Scan(&migrated)
	if migrated != "1" {
		if err := migrateTreeNodesTx(tx); err != nil {
			return err
		}
		if err := backfillHierarchyIDsTx(tx); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO settings (key, value) VALUES ('workspace_hierarchy_migrated_v1', '1') ON CONFLICT(key) DO UPDATE SET value = '1';`); err != nil {
			return fmt.Errorf("mark workspace migration complete: %w", err)
		}
	}
	if err := backfillNotesWorkspaceTx(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func resolveDefaultNoteWorkspaceID(q interface{ QueryRow(string, ...any) *sql.Row }) string {
	var id string
	_ = q.QueryRow(`SELECT id FROM workspaces WHERE deleted_at IS NULL AND LOWER(name) = 'personal' LIMIT 1;`).Scan(&id)
	if id != "" {
		return id
	}
	_ = q.QueryRow(`SELECT id FROM workspaces WHERE deleted_at IS NULL ORDER BY LOWER(name) ASC LIMIT 1;`).Scan(&id)
	return id
}

func resolveDefaultNoteWorkspaceIDTx(tx *sql.Tx) string {
	return resolveDefaultNoteWorkspaceID(tx)
}

// Separate migration key because workspace_hierarchy_migrated_v1 is already '1' on existing DBs.
func backfillNotesWorkspaceTx(tx *sql.Tx) error {
	var backfilled string
	_ = tx.QueryRow(`SELECT value FROM settings WHERE key = 'notes_workspace_backfilled_v1';`).Scan(&backfilled)
	if backfilled == "1" {
		return nil
	}
	defaultWSID := resolveDefaultNoteWorkspaceIDTx(tx)
	if defaultWSID == "" {
		return nil
	}
	// Preserve updated_at so backfilled notes do not trigger unnecessary LWW churn across peers.
	if _, err := tx.Exec(`UPDATE notes SET workspace_id = ? WHERE COALESCE(workspace_id, '') = '';`, defaultWSID); err != nil {
		return fmt.Errorf("backfill notes workspace_id: %w", err)
	}
	if _, err := tx.Exec(`INSERT INTO settings (key, value) VALUES ('notes_workspace_backfilled_v1', '1') ON CONFLICT(key) DO UPDATE SET value = '1';`); err != nil {
		return fmt.Errorf("mark notes workspace backfill complete: %w", err)
	}
	return nil
}

func splitLegacyPath(raw string) (wsName, projName, subName string) {
	cleaned := strings.Trim(strings.TrimSpace(raw), "/")
	if cleaned == "" {
		return "", "", ""
	}
	rawParts := strings.Split(cleaned, "/")
	var parts []string
	for _, p := range rawParts {
		if t := strings.TrimSpace(p); t != "" {
			parts = append(parts, t)
		}
	}
	switch len(parts) {
	case 0:
		return "", "", ""
	case 1:
		return parts[0], "", ""
	case 2:
		return parts[0], parts[1], ""
	case 3:
		return parts[0], parts[1], parts[2]
	default:
		return parts[0], parts[1], strings.Join(parts[2:], "-")
	}
}

func ensureMigratedPathTx(tx *sql.Tx, rawPath, projectDir, gitURL string, createdAt, updatedAt time.Time) (wsID, projID, subID string, err error) {
	wsName, projName, subName := splitLegacyPath(rawPath)
	if wsName == "" {
		return "", "", "", nil
	}
	now := time.Now().UTC()
	if createdAt.IsZero() {
		createdAt = now
	}
	if updatedAt.IsZero() {
		updatedAt = createdAt
	}

	wsID = deterministicHierarchyID("ws", wsName)
	var existingWSID string
	err = tx.QueryRow(`SELECT id FROM workspaces WHERE LOWER(name) = LOWER(?) AND deleted_at IS NULL LIMIT 1;`, wsName).Scan(&existingWSID)
	if err == nil && existingWSID != "" {
		wsID = existingWSID
	} else {
		_, err = tx.Exec(`
			INSERT INTO workspaces (id, name, default_agent, agent_accounts, created_at, updated_at, deleted_at)
			VALUES (?, ?, '', '{}', ?, ?, NULL)
			ON CONFLICT(id) DO NOTHING;
		`, wsID, wsName, createdAt, updatedAt)
		if err != nil {
			return "", "", "", fmt.Errorf("migrate workspace %q: %w", wsName, err)
		}
	}

	if projName == "" {
		return wsID, "", "", nil
	}

	projID = deterministicHierarchyID("prj", wsName+"/"+projName)
	var existingProjID string
	err = tx.QueryRow(`SELECT id FROM projects WHERE workspace_id = ? AND LOWER(name) = LOWER(?) AND deleted_at IS NULL LIMIT 1;`, wsID, projName).Scan(&existingProjID)
	if err == nil && existingProjID != "" {
		projID = existingProjID
		if subName == "" && (projectDir != "" || gitURL != "") {
			_, _ = tx.Exec(`UPDATE projects SET project_dir = CASE WHEN project_dir = '' THEN ? ELSE project_dir END, git_url = CASE WHEN git_url = '' THEN ? ELSE git_url END WHERE id = ?;`, projectDir, gitURL, projID)
		}
	} else {
		pDir, gURL := "", ""
		if subName == "" {
			pDir, gURL = projectDir, gitURL
		}
		_, err = tx.Exec(`
			INSERT INTO projects (id, workspace_id, name, project_dir, git_url, created_at, updated_at, deleted_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, NULL)
			ON CONFLICT(id) DO NOTHING;
		`, projID, wsID, projName, pDir, gURL, createdAt, updatedAt)
		if err != nil {
			return "", "", "", fmt.Errorf("migrate project %q/%q: %w", wsName, projName, err)
		}
	}

	if subName == "" {
		return wsID, projID, "", nil
	}

	// Flatten depth >= 4 slugs deterministically; resolve rare collisions with hash suffix.
	subID = deterministicHierarchyID("sub", wsName+"/"+projName+"/"+subName)
	var existingSubID string
	err = tx.QueryRow(`SELECT id FROM subprojects WHERE project_id = ? AND LOWER(name) = LOWER(?) AND deleted_at IS NULL LIMIT 1;`, projID, subName).Scan(&existingSubID)
	if err == nil && existingSubID != "" {
		subID = existingSubID
		if projectDir != "" || gitURL != "" {
			_, _ = tx.Exec(`UPDATE subprojects SET project_dir = CASE WHEN project_dir = '' THEN ? ELSE project_dir END, git_url = CASE WHEN git_url = '' THEN ? ELSE git_url END WHERE id = ?;`, projectDir, gitURL, subID)
		}
	} else {
		if len([]rune(subName)) > 64 {
			subName = string([]rune(subName)[:58]) + "-" + subID[4:9]
		}
		_, err = tx.Exec(`
			INSERT INTO subprojects (id, project_id, name, project_dir, git_url, created_at, updated_at, deleted_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, NULL)
			ON CONFLICT(id) DO NOTHING;
		`, subID, projID, subName, projectDir, gitURL, createdAt, updatedAt)
		if err != nil {
			return "", "", "", fmt.Errorf("migrate subproject %q/%q/%q: %w", wsName, projName, subName, err)
		}
	}

	return wsID, projID, subID, nil
}

func migrateTreeNodesTx(tx *sql.Tx) error {
	rows, err := tx.Query(`SELECT path, COALESCE(project_dir, ''), COALESCE(git_url, ''), created_at, updated_at FROM tree_nodes WHERE deleted_at IS NULL ORDER BY LENGTH(path) ASC, path ASC;`)
	if err != nil {
		return nil
	}
	type legacyNode struct {
		path, pDir, gURL   string
		createdAt, updated time.Time
	}
	var nodes []legacyNode
	for rows.Next() {
		var ln legacyNode
		var cAt, uAt sql.NullTime
		if err := rows.Scan(&ln.path, &ln.pDir, &ln.gURL, &cAt, &uAt); err == nil {
			if cAt.Valid {
				ln.createdAt = cAt.Time
			}
			if uAt.Valid {
				ln.updated = uAt.Time
			}
			nodes = append(nodes, ln)
		}
	}
	rows.Close()

	for _, ln := range nodes {
		if _, _, _, err := ensureMigratedPathTx(tx, ln.path, ln.pDir, ln.gURL, ln.createdAt, ln.updated); err != nil {
			return err
		}
	}
	return nil
}

func backfillHierarchyIDsTx(tx *sql.Tx) error {
	now := time.Now().UTC()

	// 1. Backfill sessions
	sRows, err := tx.Query(`SELECT id, COALESCE(node_path, '') FROM sessions WHERE COALESCE(workspace_id, '') = '' AND COALESCE(node_path, '') != '';`)
	if err == nil {
		type sItem struct{ id, nodePath string }
		var items []sItem
		for sRows.Next() {
			var it sItem
			if err := sRows.Scan(&it.id, &it.nodePath); err == nil {
				items = append(items, it)
			}
		}
		sRows.Close()
		for _, it := range items {
			wsID, projID, subID, err := ensureMigratedPathTx(tx, it.nodePath, "", "", now, now)
			if err == nil && wsID != "" {
				_, _ = tx.Exec(`UPDATE sessions SET workspace_id = ?, project_id = ?, subproject_id = ? WHERE id = ?;`, wsID, projID, subID, it.id)
			}
		}
	}

	// 2. Backfill tasks
	tRows, err := tx.Query(`SELECT id, COALESCE(group_name, ''), COALESCE(project_name, ''), COALESCE(subproject_name, '') FROM tasks WHERE COALESCE(workspace_id, '') = '' AND COALESCE(group_name, '') != '';`)
	if err == nil {
		type tItem struct{ id, g, p, sp string }
		var items []tItem
		for tRows.Next() {
			var it tItem
			if err := tRows.Scan(&it.id, &it.g, &it.p, &it.sp); err == nil {
				items = append(items, it)
			}
		}
		tRows.Close()
		for _, it := range items {
			path := it.g
			if it.p != "" {
				path += "/" + it.p
				if it.sp != "" {
					path += "/" + it.sp
				}
			}
			wsID, projID, subID, err := ensureMigratedPathTx(tx, path, "", "", now, now)
			if err == nil && wsID != "" {
				_, _ = tx.Exec(`UPDATE tasks SET workspace_id = ?, project_id = ?, subproject_id = ? WHERE id = ?;`, wsID, projID, subID, it.id)
			}
		}
	}

	// 3. Backfill node_host_paths
	hpRows, err := tx.Query(`SELECT node_path, host, COALESCE(project_dir, ''), COALESCE(git_remote, '') FROM node_host_paths WHERE COALESCE(workspace_id, '') = '' AND COALESCE(node_path, '') != '';`)
	if err == nil {
		type hpItem struct{ nodePath, host, pDir, gRem string }
		var items []hpItem
		for hpRows.Next() {
			var it hpItem
			if err := hpRows.Scan(&it.nodePath, &it.host, &it.pDir, &it.gRem); err == nil {
				items = append(items, it)
			}
		}
		hpRows.Close()
		for _, it := range items {
			wsID, projID, subID, err := ensureMigratedPathTx(tx, it.nodePath, it.pDir, it.gRem, now, now)
			if err == nil && wsID != "" {
				_, _ = tx.Exec(`UPDATE node_host_paths SET workspace_id = ?, project_id = ?, subproject_id = ? WHERE node_path = ? AND host = ?;`, wsID, projID, subID, it.nodePath, it.host)
			}
		}
	}

	return nil
}

// --- Workspace CRUD ---

func (d *DB) ListWorkspaces(includeTree bool) ([]Workspace, error) {
	rows, err := d.db.Query(`SELECT id, name, default_agent, agent_accounts, created_at, updated_at, deleted_at FROM workspaces WHERE deleted_at IS NULL ORDER BY LOWER(name) ASC;`)
	if err != nil {
		return nil, fmt.Errorf("list workspaces: %w", err)
	}
	defer rows.Close()

	var list []Workspace
	for rows.Next() {
		var w Workspace
		var accountsRaw string
		var delAt sql.NullTime
		if err := rows.Scan(&w.ID, &w.Name, &w.DefaultAgent, &accountsRaw, &w.CreatedAt, &w.UpdatedAt, &delAt); err != nil {
			return nil, err
		}
		w.AgentAccounts = unmarshalAgentAccounts(accountsRaw)
		if delAt.Valid {
			w.DeletedAt = &delAt.Time
		}
		list = append(list, w)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if !includeTree || len(list) == 0 {
		return list, nil
	}

	for i := range list {
		projs, err := d.ListProjects(list[i].ID, true)
		if err == nil {
			list[i].Projects = projs
		}
	}
	return list, nil
}

func (d *DB) GetWorkspace(id string) (*Workspace, error) {
	var w Workspace
	var accountsRaw string
	var delAt sql.NullTime
	err := d.db.QueryRow(`SELECT id, name, default_agent, agent_accounts, created_at, updated_at, deleted_at FROM workspaces WHERE id = ? AND deleted_at IS NULL;`, id).
		Scan(&w.ID, &w.Name, &w.DefaultAgent, &accountsRaw, &w.CreatedAt, &w.UpdatedAt, &delAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get workspace: %w", err)
	}
	w.AgentAccounts = unmarshalAgentAccounts(accountsRaw)
	if delAt.Valid {
		w.DeletedAt = &delAt.Time
	}
	return &w, nil
}

func (d *DB) GetWorkspaceByName(name string) (*Workspace, error) {
	var w Workspace
	var accountsRaw string
	var delAt sql.NullTime
	err := d.db.QueryRow(`SELECT id, name, default_agent, agent_accounts, created_at, updated_at, deleted_at FROM workspaces WHERE LOWER(name) = LOWER(?) AND deleted_at IS NULL;`, strings.TrimSpace(name)).
		Scan(&w.ID, &w.Name, &w.DefaultAgent, &accountsRaw, &w.CreatedAt, &w.UpdatedAt, &delAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get workspace by name: %w", err)
	}
	w.AgentAccounts = unmarshalAgentAccounts(accountsRaw)
	if delAt.Valid {
		w.DeletedAt = &delAt.Time
	}
	return &w, nil
}

func (d *DB) CreateWorkspace(w *Workspace) error {
	if err := ValidateHierarchyName(w.Name); err != nil {
		return err
	}
	w.Name = strings.TrimSpace(w.Name)
	now := time.Now().UTC()
	if w.ID == "" {
		w.ID = newRandomHierarchyID("ws")
	}
	if w.CreatedAt.IsZero() {
		w.CreatedAt = now
	}
	if w.UpdatedAt.IsZero() {
		w.UpdatedAt = now
	}
	_, err := d.db.Exec(`
		INSERT INTO workspaces (id, name, default_agent, agent_accounts, created_at, updated_at, deleted_at)
		VALUES (?, ?, ?, ?, ?, ?, NULL);
	`, w.ID, w.Name, strings.TrimSpace(w.DefaultAgent), marshalAgentAccounts(w.AgentAccounts), w.CreatedAt, w.UpdatedAt)
	if err != nil {
		if isUniqueConstraintErr(err) {
			return fmt.Errorf("%w: workspace %q already exists", ErrHierarchyConflict, w.Name)
		}
		return fmt.Errorf("create workspace: %w", err)
	}
	return nil
}

func (d *DB) UpdateWorkspace(w *Workspace) error {
	if err := ValidateHierarchyName(w.Name); err != nil {
		return err
	}
	w.Name = strings.TrimSpace(w.Name)
	if w.UpdatedAt.IsZero() {
		w.UpdatedAt = time.Now().UTC()
	}
	tx, err := d.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var oldName string
	if err := tx.QueryRow(`SELECT name FROM workspaces WHERE id = ? AND deleted_at IS NULL;`, w.ID).Scan(&oldName); err != nil {
		if err == sql.ErrNoRows {
			return ErrHierarchyNotFound
		}
		return fmt.Errorf("load workspace for update: %w", err)
	}
	_, err = tx.Exec(`
		UPDATE workspaces
		SET name = ?, default_agent = ?, agent_accounts = ?, updated_at = ?
		WHERE id = ? AND deleted_at IS NULL;
	`, w.Name, strings.TrimSpace(w.DefaultAgent), marshalAgentAccounts(w.AgentAccounts), w.UpdatedAt, w.ID)
	if err != nil {
		if isUniqueConstraintErr(err) {
			return fmt.Errorf("%w: workspace %q already exists", ErrHierarchyConflict, w.Name)
		}
		return fmt.Errorf("update workspace: %w", err)
	}
	if oldName != "" && oldName != w.Name {
		if err := cascadeRenameSessionsTx(tx, "workspace", w.ID, "", "", oldName, w.Name, w.UpdatedAt); err != nil {
			return err
		}
		if err := cascadeRenameNodesAndHostPathsTx(tx, oldName, w.Name, w.UpdatedAt); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (d *DB) DeleteWorkspace(id string) error {
	now := time.Now().UTC()
	tx, err := d.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.Exec(`UPDATE workspaces SET deleted_at = ?, updated_at = ? WHERE id = ? AND deleted_at IS NULL;`, now, now, id)
	if err != nil {
		return fmt.Errorf("delete workspace: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrHierarchyNotFound
	}
	_, _ = tx.Exec(`UPDATE subprojects SET deleted_at = ?, updated_at = ? WHERE project_id IN (SELECT id FROM projects WHERE workspace_id = ?) AND deleted_at IS NULL;`, now, now, id)
	_, _ = tx.Exec(`UPDATE projects SET deleted_at = ?, updated_at = ? WHERE workspace_id = ? AND deleted_at IS NULL;`, now, now, id)
	_, _ = tx.Exec(`UPDATE sessions SET workspace_id = '', project_id = '', subproject_id = '', metadata_updated_at = ? WHERE workspace_id = ?;`, now, id)
	fallbackWS := resolveDefaultNoteWorkspaceIDTx(tx)
	_, _ = tx.Exec(`UPDATE notes SET workspace_id = ?, project_id = '', updated_at = ? WHERE workspace_id = ?;`, fallbackWS, now, id)
	return tx.Commit()
}

// --- Project CRUD ---

func (d *DB) ListProjects(workspaceID string, includeSubprojects bool) ([]Project, error) {
	rows, err := d.db.Query(`SELECT id, workspace_id, name, COALESCE(project_dir, ''), COALESCE(git_url, ''), created_at, updated_at, deleted_at FROM projects WHERE workspace_id = ? AND deleted_at IS NULL ORDER BY LOWER(name) ASC;`, workspaceID)
	if err != nil {
		return nil, fmt.Errorf("list projects: %w", err)
	}
	defer rows.Close()

	var list []Project
	for rows.Next() {
		var p Project
		var delAt sql.NullTime
		if err := rows.Scan(&p.ID, &p.WorkspaceID, &p.Name, &p.ProjectDir, &p.GitURL, &p.CreatedAt, &p.UpdatedAt, &delAt); err != nil {
			return nil, err
		}
		if delAt.Valid {
			p.DeletedAt = &delAt.Time
		}
		list = append(list, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if !includeSubprojects || len(list) == 0 {
		return list, nil
	}
	for i := range list {
		subs, err := d.ListSubprojects(list[i].ID)
		if err == nil {
			list[i].Subprojects = subs
		}
	}
	return list, nil
}

func (d *DB) GetProject(id string) (*Project, error) {
	var p Project
	var delAt sql.NullTime
	err := d.db.QueryRow(`SELECT id, workspace_id, name, COALESCE(project_dir, ''), COALESCE(git_url, ''), created_at, updated_at, deleted_at FROM projects WHERE id = ? AND deleted_at IS NULL;`, id).
		Scan(&p.ID, &p.WorkspaceID, &p.Name, &p.ProjectDir, &p.GitURL, &p.CreatedAt, &p.UpdatedAt, &delAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get project: %w", err)
	}
	if delAt.Valid {
		p.DeletedAt = &delAt.Time
	}
	return &p, nil
}

func (d *DB) CreateProject(p *Project) error {
	if err := ValidateHierarchyName(p.Name); err != nil {
		return err
	}
	if err := validateHierarchyMeta(p.ProjectDir, p.GitURL); err != nil {
		return err
	}
	ws, err := d.GetWorkspace(p.WorkspaceID)
	if err != nil {
		return err
	}
	if ws == nil {
		return fmt.Errorf("%w: workspace %q not found", ErrHierarchyNotFound, p.WorkspaceID)
	}
	p.Name = strings.TrimSpace(p.Name)
	now := time.Now().UTC()
	if p.ID == "" {
		p.ID = newRandomHierarchyID("prj")
	}
	if p.CreatedAt.IsZero() {
		p.CreatedAt = now
	}
	if p.UpdatedAt.IsZero() {
		p.UpdatedAt = now
	}
	_, err = d.db.Exec(`
		INSERT INTO projects (id, workspace_id, name, project_dir, git_url, created_at, updated_at, deleted_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, NULL);
	`, p.ID, p.WorkspaceID, p.Name, p.ProjectDir, p.GitURL, p.CreatedAt, p.UpdatedAt)
	if err != nil {
		if isUniqueConstraintErr(err) {
			return fmt.Errorf("%w: project %q already exists in workspace", ErrHierarchyConflict, p.Name)
		}
		return fmt.Errorf("create project: %w", err)
	}
	return nil
}

func (d *DB) UpdateProject(p *Project) error {
	if err := ValidateHierarchyName(p.Name); err != nil {
		return err
	}
	if err := validateHierarchyMeta(p.ProjectDir, p.GitURL); err != nil {
		return err
	}
	p.Name = strings.TrimSpace(p.Name)
	if p.UpdatedAt.IsZero() {
		p.UpdatedAt = time.Now().UTC()
	}
	tx, err := d.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var wsID, oldName string
	if err := tx.QueryRow(`SELECT workspace_id, name FROM projects WHERE id = ? AND deleted_at IS NULL;`, p.ID).Scan(&wsID, &oldName); err != nil {
		if err == sql.ErrNoRows {
			return ErrHierarchyNotFound
		}
		return fmt.Errorf("load project for update: %w", err)
	}
	var wsName string
	_ = tx.QueryRow(`SELECT name FROM workspaces WHERE id = ? AND deleted_at IS NULL;`, wsID).Scan(&wsName)

	_, err = tx.Exec(`
		UPDATE projects
		SET name = ?, project_dir = ?, git_url = ?, updated_at = ?
		WHERE id = ? AND deleted_at IS NULL;
	`, p.Name, p.ProjectDir, p.GitURL, p.UpdatedAt, p.ID)
	if err != nil {
		if isUniqueConstraintErr(err) {
			return fmt.Errorf("%w: project %q already exists in workspace", ErrHierarchyConflict, p.Name)
		}
		return fmt.Errorf("update project: %w", err)
	}
	if wsName != "" && oldName != "" && oldName != p.Name {
		oldPath := wsName + "/" + oldName
		newPath := wsName + "/" + p.Name
		if err := cascadeRenameSessionsTx(tx, "project", wsID, p.ID, "", oldPath, newPath, p.UpdatedAt); err != nil {
			return err
		}
		if err := cascadeRenameNodesAndHostPathsTx(tx, oldPath, newPath, p.UpdatedAt); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (d *DB) DeleteProject(id string) error {
	now := time.Now().UTC()
	tx, err := d.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.Exec(`UPDATE projects SET deleted_at = ?, updated_at = ? WHERE id = ? AND deleted_at IS NULL;`, now, now, id)
	if err != nil {
		return fmt.Errorf("delete project: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrHierarchyNotFound
	}
	_, _ = tx.Exec(`UPDATE subprojects SET deleted_at = ?, updated_at = ? WHERE project_id = ? AND deleted_at IS NULL;`, now, now, id)
	_, _ = tx.Exec(`UPDATE sessions SET project_id = '', subproject_id = '', metadata_updated_at = ? WHERE project_id = ?;`, now, id)
	_, _ = tx.Exec(`UPDATE notes SET project_id = '', updated_at = ? WHERE project_id = ?;`, now, id)
	return tx.Commit()
}

// --- Subproject CRUD ---

func (d *DB) ListSubprojects(projectID string) ([]Subproject, error) {
	rows, err := d.db.Query(`SELECT id, project_id, name, COALESCE(project_dir, ''), COALESCE(git_url, ''), COALESCE(subpath, ''), created_at, updated_at, deleted_at FROM subprojects WHERE project_id = ? AND deleted_at IS NULL ORDER BY LOWER(name) ASC;`, projectID)
	if err != nil {
		return nil, fmt.Errorf("list subprojects: %w", err)
	}
	defer rows.Close()

	var list []Subproject
	for rows.Next() {
		var sp Subproject
		var delAt sql.NullTime
		if err := rows.Scan(&sp.ID, &sp.ProjectID, &sp.Name, &sp.ProjectDir, &sp.GitURL, &sp.Subpath, &sp.CreatedAt, &sp.UpdatedAt, &delAt); err != nil {
			return nil, err
		}
		if delAt.Valid {
			sp.DeletedAt = &delAt.Time
		}
		list = append(list, sp)
	}
	return list, rows.Err()
}

func (d *DB) GetSubproject(id string) (*Subproject, error) {
	var sp Subproject
	var delAt sql.NullTime
	err := d.db.QueryRow(`SELECT id, project_id, name, COALESCE(project_dir, ''), COALESCE(git_url, ''), COALESCE(subpath, ''), created_at, updated_at, deleted_at FROM subprojects WHERE id = ? AND deleted_at IS NULL;`, id).
		Scan(&sp.ID, &sp.ProjectID, &sp.Name, &sp.ProjectDir, &sp.GitURL, &sp.Subpath, &sp.CreatedAt, &sp.UpdatedAt, &delAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get subproject: %w", err)
	}
	if delAt.Valid {
		sp.DeletedAt = &delAt.Time
	}
	return &sp, nil
}

func (d *DB) getProjectByName(workspaceID, name string) (*Project, error) {
	var p Project
	var delAt sql.NullTime
	err := d.db.QueryRow(`SELECT id, workspace_id, name, COALESCE(project_dir, ''), COALESCE(git_url, ''), created_at, updated_at, deleted_at FROM projects WHERE workspace_id = ? AND LOWER(name) = LOWER(?) AND deleted_at IS NULL LIMIT 1;`, workspaceID, strings.TrimSpace(name)).
		Scan(&p.ID, &p.WorkspaceID, &p.Name, &p.ProjectDir, &p.GitURL, &p.CreatedAt, &p.UpdatedAt, &delAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get project by name: %w", err)
	}
	if delAt.Valid {
		p.DeletedAt = &delAt.Time
	}
	return &p, nil
}

func (d *DB) getSubprojectByName(projectID, name string) (*Subproject, error) {
	var sp Subproject
	var delAt sql.NullTime
	err := d.db.QueryRow(`SELECT id, project_id, name, COALESCE(project_dir, ''), COALESCE(git_url, ''), COALESCE(subpath, ''), created_at, updated_at, deleted_at FROM subprojects WHERE project_id = ? AND LOWER(name) = LOWER(?) AND deleted_at IS NULL LIMIT 1;`, projectID, strings.TrimSpace(name)).
		Scan(&sp.ID, &sp.ProjectID, &sp.Name, &sp.ProjectDir, &sp.GitURL, &sp.Subpath, &sp.CreatedAt, &sp.UpdatedAt, &delAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get subproject by name: %w", err)
	}
	if delAt.Valid {
		sp.DeletedAt = &delAt.Time
	}
	return &sp, nil
}

func (d *DB) CreateSubproject(sp *Subproject) error {
	if err := ValidateHierarchyName(sp.Name); err != nil {
		return err
	}
	if err := validateHierarchyMeta(sp.ProjectDir, sp.GitURL); err != nil {
		return err
	}
	cleanSubpath, err := validateSubpath(sp.Subpath)
	if err != nil {
		return err
	}
	sp.Subpath = cleanSubpath
	proj, err := d.GetProject(sp.ProjectID)
	if err != nil {
		return err
	}
	if proj == nil {
		return fmt.Errorf("%w: project %q not found", ErrHierarchyNotFound, sp.ProjectID)
	}
	sp.Name = strings.TrimSpace(sp.Name)
	now := time.Now().UTC()
	if sp.ID == "" {
		sp.ID = newRandomHierarchyID("sub")
	}
	if sp.CreatedAt.IsZero() {
		sp.CreatedAt = now
	}
	if sp.UpdatedAt.IsZero() {
		sp.UpdatedAt = now
	}
	_, err = d.db.Exec(`
		INSERT INTO subprojects (id, project_id, name, project_dir, git_url, subpath, created_at, updated_at, deleted_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, NULL);
	`, sp.ID, sp.ProjectID, sp.Name, sp.ProjectDir, sp.GitURL, sp.Subpath, sp.CreatedAt, sp.UpdatedAt)
	if err != nil {
		if isUniqueConstraintErr(err) {
			return fmt.Errorf("%w: subproject %q already exists in project", ErrHierarchyConflict, sp.Name)
		}
		return fmt.Errorf("create subproject: %w", err)
	}
	return nil
}

func (d *DB) UpdateSubproject(sp *Subproject) error {
	if err := ValidateHierarchyName(sp.Name); err != nil {
		return err
	}
	if err := validateHierarchyMeta(sp.ProjectDir, sp.GitURL); err != nil {
		return err
	}
	cleanSubpath, err := validateSubpath(sp.Subpath)
	if err != nil {
		return err
	}
	sp.Subpath = cleanSubpath
	sp.Name = strings.TrimSpace(sp.Name)
	if sp.UpdatedAt.IsZero() {
		sp.UpdatedAt = time.Now().UTC()
	}
	tx, err := d.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var projID, oldName string
	if err := tx.QueryRow(`SELECT project_id, name FROM subprojects WHERE id = ? AND deleted_at IS NULL;`, sp.ID).Scan(&projID, &oldName); err != nil {
		if err == sql.ErrNoRows {
			return ErrHierarchyNotFound
		}
		return fmt.Errorf("load subproject for update: %w", err)
	}
	var wsID, projName, wsName string
	if err := tx.QueryRow(`SELECT workspace_id, name FROM projects WHERE id = ? AND deleted_at IS NULL;`, projID).Scan(&wsID, &projName); err == nil {
		_ = tx.QueryRow(`SELECT name FROM workspaces WHERE id = ? AND deleted_at IS NULL;`, wsID).Scan(&wsName)
	}

	_, err = tx.Exec(`
		UPDATE subprojects
		SET name = ?, project_dir = ?, git_url = ?, subpath = ?, updated_at = ?
		WHERE id = ? AND deleted_at IS NULL;
	`, sp.Name, sp.ProjectDir, sp.GitURL, sp.Subpath, sp.UpdatedAt, sp.ID)
	if err != nil {
		if isUniqueConstraintErr(err) {
			return fmt.Errorf("%w: subproject %q already exists in project", ErrHierarchyConflict, sp.Name)
		}
		return fmt.Errorf("update subproject: %w", err)
	}
	if wsName != "" && projName != "" && oldName != "" && oldName != sp.Name {
		oldPath := wsName + "/" + projName + "/" + oldName
		newPath := wsName + "/" + projName + "/" + sp.Name
		if err := cascadeRenameSessionsTx(tx, "subproject", wsID, projID, sp.ID, oldPath, newPath, sp.UpdatedAt); err != nil {
			return err
		}
		if err := cascadeRenameNodesAndHostPathsTx(tx, oldPath, newPath, sp.UpdatedAt); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (d *DB) DeleteSubproject(id string) error {
	now := time.Now().UTC()
	tx, err := d.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.Exec(`UPDATE subprojects SET deleted_at = ?, updated_at = ? WHERE id = ? AND deleted_at IS NULL;`, now, now, id)
	if err != nil {
		return fmt.Errorf("delete subproject: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrHierarchyNotFound
	}
	_, _ = tx.Exec(`UPDATE sessions SET subproject_id = '', metadata_updated_at = ? WHERE subproject_id = ?;`, now, id)
	return tx.Commit()
}

// DeleteHierarchyByPath soft-deletes the exact scoped Workspace, Project, or Subproject
// matching rawPath without affecting identically named projects/subprojects in other workspaces.
func (d *DB) DeleteHierarchyByPath(rawPath string) error {
	wsName, projName, subName := splitLegacyPath(rawPath)
	if wsName == "" {
		return nil
	}
	ws, err := d.GetWorkspaceByName(wsName)
	if err != nil || ws == nil {
		return err
	}
	if projName == "" {
		return d.DeleteWorkspace(ws.ID)
	}
	var projID string
	err = d.db.QueryRow(`SELECT id FROM projects WHERE workspace_id = ? AND LOWER(name) = LOWER(?) AND deleted_at IS NULL LIMIT 1;`, ws.ID, projName).Scan(&projID)
	if err == sql.ErrNoRows || projID == "" {
		return nil
	}
	if err != nil {
		return err
	}
	if subName == "" {
		return d.DeleteProject(projID)
	}
	var subID string
	err = d.db.QueryRow(`SELECT id FROM subprojects WHERE project_id = ? AND LOWER(name) = LOWER(?) AND deleted_at IS NULL LIMIT 1;`, projID, subName).Scan(&subID)
	if err == sql.ErrNoRows || subID == "" {
		return nil
	}
	if err != nil {
		return err
	}
	return d.DeleteSubproject(subID)
}

type hierarchyQuerier interface {
	Query(query string, args ...any) (*sql.Rows, error)
}

type hierarchyProjEntry struct {
	workspaceID string
	name        string
}

type hierarchySubEntry struct {
	projectID string
	name      string
}

type hierarchyMaps struct {
	wsNames map[string]string
	projs   map[string]hierarchyProjEntry
	subs    map[string]hierarchySubEntry
}

func loadHierarchyMaps(q hierarchyQuerier) (hierarchyMaps, error) {
	m := hierarchyMaps{
		wsNames: make(map[string]string),
		projs:   make(map[string]hierarchyProjEntry),
		subs:    make(map[string]hierarchySubEntry),
	}
	rows, err := q.Query(`SELECT id, name FROM workspaces WHERE deleted_at IS NULL;`)
	if err != nil {
		return hierarchyMaps{}, fmt.Errorf("load workspaces map: %w", err)
	}
	for rows.Next() {
		var id, name string
		if err := rows.Scan(&id, &name); err != nil {
			rows.Close()
			return hierarchyMaps{}, fmt.Errorf("scan workspace map row: %w", err)
		}
		m.wsNames[id] = name
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return hierarchyMaps{}, fmt.Errorf("iterate workspaces map: %w", err)
	}
	rows.Close()

	rows, err = q.Query(`SELECT id, workspace_id, name FROM projects WHERE deleted_at IS NULL;`)
	if err != nil {
		return hierarchyMaps{}, fmt.Errorf("load projects map: %w", err)
	}
	for rows.Next() {
		var id, wsID, name string
		if err := rows.Scan(&id, &wsID, &name); err != nil {
			rows.Close()
			return hierarchyMaps{}, fmt.Errorf("scan project map row: %w", err)
		}
		m.projs[id] = hierarchyProjEntry{workspaceID: wsID, name: name}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return hierarchyMaps{}, fmt.Errorf("iterate projects map: %w", err)
	}
	rows.Close()

	rows, err = q.Query(`SELECT id, project_id, name FROM subprojects WHERE deleted_at IS NULL;`)
	if err != nil {
		return hierarchyMaps{}, fmt.Errorf("load subprojects map: %w", err)
	}
	for rows.Next() {
		var id, projID, name string
		if err := rows.Scan(&id, &projID, &name); err != nil {
			rows.Close()
			return hierarchyMaps{}, fmt.Errorf("scan subproject map row: %w", err)
		}
		m.subs[id] = hierarchySubEntry{projectID: projID, name: name}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return hierarchyMaps{}, fmt.Errorf("iterate subprojects map: %w", err)
	}
	rows.Close()

	return m, nil
}

func (m hierarchyMaps) resolve(workspaceID, projectID, subprojectID string) string {
	if projectID == "" && subprojectID != "" {
		if sp, ok := m.subs[subprojectID]; ok {
			projectID = sp.projectID
		}
	}
	if workspaceID == "" && projectID != "" {
		if p, ok := m.projs[projectID]; ok {
			workspaceID = p.workspaceID
		}
	}
	if workspaceID == "" {
		return ""
	}
	wsName, ok := m.wsNames[workspaceID]
	if !ok || wsName == "" {
		return ""
	}
	if projectID == "" {
		return wsName
	}
	proj, ok := m.projs[projectID]
	if !ok || proj.workspaceID != workspaceID {
		return wsName
	}
	if subprojectID == "" {
		return wsName + "/" + proj.name
	}
	sub, ok := m.subs[subprojectID]
	if !ok || sub.projectID != projectID {
		return wsName + "/" + proj.name
	}
	return wsName + "/" + proj.name + "/" + sub.name
}

func (m hierarchyMaps) findProjectByName(workspaceID, name string) string {
	var match string
	for id, p := range m.projs {
		if p.workspaceID == workspaceID && strings.EqualFold(p.name, name) {
			if match != "" {
				return ""
			}
			match = id
		}
	}
	return match
}

func (m hierarchyMaps) findSubprojectByName(projectID, name string) string {
	var match string
	for id, sp := range m.subs {
		if sp.projectID == projectID && strings.EqualFold(sp.name, name) {
			if match != "" {
				return ""
			}
			match = id
		}
	}
	return match
}

func splitNonEmptyPathSegments(raw string) []string {
	var parts []string
	for _, seg := range strings.Split(raw, "/") {
		if t := strings.TrimSpace(seg); t != "" {
			parts = append(parts, t)
		}
	}
	return parts
}

func mergeProjectedNodePath(existingNodePath, canonicalPath string) string {
	canonParts := splitNonEmptyPathSegments(canonicalPath)
	if len(canonParts) == 0 {
		return existingNodePath
	}
	canonical := strings.Join(canonParts, "/")
	existingParts := splitNonEmptyPathSegments(existingNodePath)
	if len(existingParts) > len(canonParts) {
		return canonical + "/" + strings.Join(existingParts[len(canonParts):], "/")
	}
	return canonical
}

func (d *DB) loadHierarchyMaps() (hierarchyMaps, error) {
	if d == nil || d.db == nil {
		return hierarchyMaps{}, nil
	}
	return loadHierarchyMaps(d.db)
}

func (d *DB) projectSessionNodePaths(sessions []*Session) {
	if d == nil || d.db == nil {
		return
	}
	hasHierarchyFK := false
	for _, s := range sessions {
		if s != nil && (s.WorkspaceID != "" || s.ProjectID != "" || s.SubprojectID != "") {
			hasHierarchyFK = true
			break
		}
	}
	if !hasHierarchyFK {
		return
	}
	maps, err := d.loadHierarchyMaps()
	if err != nil {
		return
	}
	for _, s := range sessions {
		if s == nil || (s.WorkspaceID == "" && s.ProjectID == "" && s.SubprojectID == "") {
			continue
		}
		if canonical := maps.resolve(s.WorkspaceID, s.ProjectID, s.SubprojectID); canonical != "" {
			s.NodePath = mergeProjectedNodePath(s.NodePath, canonical)
		}
	}
}

func replaceHierarchyPathPrefix(fullPath, oldPath, newPath string) (string, bool) {
	if oldPath == "" || fullPath == "" {
		return fullPath, false
	}
	oldParts := strings.Split(oldPath, "/")
	fullParts := strings.Split(fullPath, "/")
	if len(fullParts) < len(oldParts) {
		return fullPath, false
	}
	for i := range oldParts {
		if !strings.EqualFold(fullParts[i], oldParts[i]) {
			return fullPath, false
		}
	}
	if len(fullParts) == len(oldParts) {
		return newPath, true
	}
	return newPath + "/" + strings.Join(fullParts[len(oldParts):], "/"), true
}

func cascadeRenameSessionsTx(tx *sql.Tx, scope, wsID, projID, subID, oldPath, newPath string, now time.Time) error {
	maps, err := loadHierarchyMaps(tx)
	if err != nil {
		return err
	}
	var rows *sql.Rows
	switch scope {
	case "workspace":
		rows, err = tx.Query(`
			SELECT id, COALESCE(node_path, ''), COALESCE(workspace_id, ''), COALESCE(project_id, ''), COALESCE(subproject_id, '')
			FROM sessions
			WHERE workspace_id = ?
			   OR (COALESCE(workspace_id, '') = '' AND (LOWER(node_path) = LOWER(?) OR SUBSTR(LOWER(node_path), 1, LENGTH(?) + 1) = LOWER(?) || '/'));
		`, wsID, oldPath, oldPath, oldPath)
	case "project":
		rows, err = tx.Query(`
			SELECT id, COALESCE(node_path, ''), COALESCE(workspace_id, ''), COALESCE(project_id, ''), COALESCE(subproject_id, '')
			FROM sessions
			WHERE project_id = ?
			   OR (COALESCE(project_id, '') = '' AND (COALESCE(workspace_id, '') = '' OR workspace_id = ?) AND (LOWER(node_path) = LOWER(?) OR SUBSTR(LOWER(node_path), 1, LENGTH(?) + 1) = LOWER(?) || '/'));
		`, projID, wsID, oldPath, oldPath, oldPath)
	case "subproject":
		rows, err = tx.Query(`
			SELECT id, COALESCE(node_path, ''), COALESCE(workspace_id, ''), COALESCE(project_id, ''), COALESCE(subproject_id, '')
			FROM sessions
			WHERE subproject_id = ?
			   OR (COALESCE(subproject_id, '') = '' AND (COALESCE(project_id, '') = '' OR project_id = ?) AND (COALESCE(workspace_id, '') = '' OR workspace_id = ?) AND (LOWER(node_path) = LOWER(?) OR SUBSTR(LOWER(node_path), 1, LENGTH(?) + 1) = LOWER(?) || '/'));
		`, subID, projID, wsID, oldPath, oldPath, oldPath)
	default:
		return nil
	}
	if err != nil {
		return fmt.Errorf("query sessions for %s rename: %w", scope, err)
	}

	type sessRow struct {
		id, nodePath, wsID, projID, subID string
	}
	var items []sessRow
	for rows.Next() {
		var r sessRow
		if err := rows.Scan(&r.id, &r.nodePath, &r.wsID, &r.projID, &r.subID); err == nil {
			items = append(items, r)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	for _, r := range items {
		nextPath, nextWS, nextProj, nextSub := r.nodePath, r.wsID, r.projID, r.subID
		rewritten, matchedPath := replaceHierarchyPathPrefix(r.nodePath, oldPath, newPath)
		if matchedPath {
			nextPath = rewritten
			parts := strings.Split(rewritten, "/")
			switch scope {
			case "workspace":
				if nextWS == "" {
					nextWS = wsID
					if nextProj == "" && len(parts) >= 2 {
						nextProj = maps.findProjectByName(wsID, parts[1])
					}
					if nextProj != "" && nextSub == "" && len(parts) >= 3 {
						nextSub = maps.findSubprojectByName(nextProj, parts[2])
					}
				}
			case "project":
				if nextProj == "" {
					if nextWS == "" {
						nextWS = wsID
					}
					nextProj = projID
					if nextSub == "" && len(parts) >= 3 {
						nextSub = maps.findSubprojectByName(projID, parts[2])
					}
				}
			case "subproject":
				if nextSub == "" {
					if nextWS == "" {
						nextWS = wsID
					}
					if nextProj == "" {
						nextProj = projID
					}
					nextSub = subID
				}
			}
		}

		canonical := maps.resolve(nextWS, nextProj, nextSub)
		if canonical != "" && (nextPath == "" || (scope == "subproject" && r.subID == subID) || (scope == "project" && r.projID == projID) || (scope == "workspace" && r.wsID == wsID)) {
			nextPath = mergeProjectedNodePath(nextPath, canonical)
		}
		if nextPath != r.nodePath || nextWS != r.wsID || nextProj != r.projID || nextSub != r.subID {
			if _, err := tx.Exec(`UPDATE sessions SET node_path = ?, workspace_id = ?, project_id = ?, subproject_id = ?, metadata_updated_at = ? WHERE id = ?;`, nextPath, nextWS, nextProj, nextSub, now, r.id); err != nil {
				return fmt.Errorf("update session %s for %s rename: %w", r.id, scope, err)
			}
		}
	}
	return nil
}

func cascadeRenameNodesAndHostPathsTx(tx *sql.Tx, oldPath, newPath string, now time.Time) error {
	rows, err := tx.Query(`
		SELECT path, COALESCE(project_dir, ''), COALESCE(git_url, ''), created_at
		FROM tree_nodes
		WHERE deleted_at IS NULL
		  AND (LOWER(path) = LOWER(?) OR SUBSTR(LOWER(path), 1, LENGTH(?) + 1) = LOWER(?) || '/');
	`, oldPath, oldPath, oldPath)
	if err != nil {
		return fmt.Errorf("query tree_nodes for rename: %w", err)
	}
	type nodeItem struct {
		oldPath, newPath, projectDir, gitURL string
		createdAt                            time.Time
	}
	var nodeItems []nodeItem
	for rows.Next() {
		var it nodeItem
		if err := rows.Scan(&it.oldPath, &it.projectDir, &it.gitURL, &it.createdAt); err == nil {
			if np, ok := replaceHierarchyPathPrefix(it.oldPath, oldPath, newPath); ok && np != it.oldPath {
				it.newPath = np
				nodeItems = append(nodeItems, it)
			}
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	for _, it := range nodeItems {
		if _, err := tx.Exec(`UPDATE tree_nodes SET deleted_at = ?, updated_at = ? WHERE path = ?;`, now, now, it.oldPath); err != nil {
			return fmt.Errorf("soft-delete renamed tree_node %q: %w", it.oldPath, err)
		}
		if _, err := tx.Exec(`
			INSERT INTO tree_nodes (path, project_dir, git_url, created_at, updated_at, deleted_at)
			VALUES (?, ?, ?, ?, ?, NULL)
			ON CONFLICT(path) DO UPDATE SET
				project_dir=excluded.project_dir,
				git_url=excluded.git_url,
				updated_at=excluded.updated_at,
				deleted_at=NULL;
		`, it.newPath, it.projectDir, it.gitURL, it.createdAt, now); err != nil {
			return fmt.Errorf("upsert renamed tree_node %q: %w", it.newPath, err)
		}
	}

	hpRows, err := tx.Query(`
		SELECT node_path, host, COALESCE(project_dir, ''), COALESCE(git_remote, ''), COALESCE(capabilities, ''), COALESCE(workspace_id, ''), COALESCE(project_id, ''), COALESCE(subproject_id, '')
		FROM node_host_paths
		WHERE LOWER(node_path) = LOWER(?) OR SUBSTR(LOWER(node_path), 1, LENGTH(?) + 1) = LOWER(?) || '/';
	`, oldPath, oldPath, oldPath)
	if err != nil {
		return fmt.Errorf("query node_host_paths for rename: %w", err)
	}
	type hpItem struct {
		oldPath, newPath, host, projectDir, gitRemote, capabilities, wsID, projID, subID string
	}
	var hpItems []hpItem
	for hpRows.Next() {
		var it hpItem
		if err := hpRows.Scan(&it.oldPath, &it.host, &it.projectDir, &it.gitRemote, &it.capabilities, &it.wsID, &it.projID, &it.subID); err == nil {
			if np, ok := replaceHierarchyPathPrefix(it.oldPath, oldPath, newPath); ok && np != it.oldPath {
				it.newPath = np
				hpItems = append(hpItems, it)
			}
		}
	}
	hpRows.Close()
	if err := hpRows.Err(); err != nil {
		return err
	}

	for _, it := range hpItems {
		if _, err := tx.Exec(`DELETE FROM node_host_paths WHERE node_path = ? AND host = ?;`, it.oldPath, it.host); err != nil {
			return fmt.Errorf("delete renamed node_host_path %q/%q: %w", it.oldPath, it.host, err)
		}
		if _, err := tx.Exec(`
			INSERT INTO node_host_paths (node_path, host, project_dir, git_remote, capabilities, updated_at, workspace_id, project_id, subproject_id)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(node_path, host) DO UPDATE SET
				project_dir=excluded.project_dir,
				git_remote=excluded.git_remote,
				capabilities=excluded.capabilities,
				updated_at=excluded.updated_at,
				workspace_id=COALESCE(NULLIF(excluded.workspace_id, ''), node_host_paths.workspace_id),
				project_id=COALESCE(NULLIF(excluded.project_id, ''), node_host_paths.project_id),
				subproject_id=COALESCE(NULLIF(excluded.subproject_id, ''), node_host_paths.subproject_id);
		`, it.newPath, it.host, it.projectDir, it.gitRemote, it.capabilities, now, it.wsID, it.projID, it.subID); err != nil {
			return fmt.Errorf("upsert renamed node_host_path %q/%q: %w", it.newPath, it.host, err)
		}
	}
	return nil
}

// ResolveHierarchyIDsByNodePath resolves existing hierarchy FKs without creating missing rows.
func (d *DB) ResolveHierarchyIDsByNodePath(nodePath string) (workspaceID, projectID, subprojectID string) {
	if d == nil || d.db == nil {
		return "", "", ""
	}
	wsName, projName, subName := splitLegacyPath(nodePath)
	if wsName == "" {
		return "", "", ""
	}
	ws, err := d.GetWorkspaceByName(wsName)
	if err != nil || ws == nil {
		return "", "", ""
	}
	workspaceID = ws.ID
	if projName == "" {
		return workspaceID, "", ""
	}
	proj, err := d.getProjectByName(ws.ID, projName)
	if err != nil || proj == nil {
		return workspaceID, "", ""
	}
	projectID = proj.ID
	if subName == "" {
		return workspaceID, projectID, ""
	}
	sub, err := d.getSubprojectByName(proj.ID, subName)
	if err != nil || sub == nil {
		return workspaceID, projectID, ""
	}
	return workspaceID, projectID, sub.ID
}

// ResolveHierarchyNodePath computes the display slash path for a (workspaceID, projectID, subprojectID) tuple.
func (d *DB) ResolveHierarchyNodePath(workspaceID, projectID, subprojectID string) string {
	if d == nil || d.db == nil {
		return ""
	}
	if projectID == "" && subprojectID != "" {
		if sp, _ := d.GetSubproject(subprojectID); sp != nil {
			projectID = sp.ProjectID
		}
	}
	if workspaceID == "" && projectID != "" {
		if p, _ := d.GetProject(projectID); p != nil {
			workspaceID = p.WorkspaceID
		}
	}
	if workspaceID == "" {
		return ""
	}
	ws, _ := d.GetWorkspace(workspaceID)
	if ws == nil {
		return ""
	}
	if projectID == "" {
		return ws.Name
	}
	proj, _ := d.GetProject(projectID)
	if proj == nil || proj.WorkspaceID != ws.ID {
		return ws.Name
	}
	if subprojectID == "" {
		return ws.Name + "/" + proj.Name
	}
	sub, _ := d.GetSubproject(subprojectID)
	if sub == nil || sub.ProjectID != proj.ID {
		return ws.Name + "/" + proj.Name
	}
	return ws.Name + "/" + proj.Name + "/" + sub.Name
}

// --- Sync Helpers (LWW + Tombstones) ---

func (d *DB) exportHierarchyForSync(since time.Time) ([]Workspace, []Project, []Subproject) {
	var workspaces []Workspace
	if rows, err := d.db.Query(`SELECT id, name, default_agent, agent_accounts, created_at, updated_at, deleted_at FROM workspaces;`); err == nil {
		for rows.Next() {
			var w Workspace
			var accRaw string
			var delAt sql.NullTime
			if err := rows.Scan(&w.ID, &w.Name, &w.DefaultAgent, &accRaw, &w.CreatedAt, &w.UpdatedAt, &delAt); err == nil {
				w.AgentAccounts = unmarshalAgentAccounts(accRaw)
				if delAt.Valid {
					w.DeletedAt = &delAt.Time
				}
				if since.IsZero() || w.UpdatedAt.After(since) {
					workspaces = append(workspaces, w)
				}
			}
		}
		rows.Close()
	}

	var projects []Project
	if rows, err := d.db.Query(`SELECT id, workspace_id, name, COALESCE(project_dir, ''), COALESCE(git_url, ''), created_at, updated_at, deleted_at FROM projects;`); err == nil {
		for rows.Next() {
			var p Project
			var delAt sql.NullTime
			if err := rows.Scan(&p.ID, &p.WorkspaceID, &p.Name, &p.ProjectDir, &p.GitURL, &p.CreatedAt, &p.UpdatedAt, &delAt); err == nil {
				if delAt.Valid {
					p.DeletedAt = &delAt.Time
				}
				if since.IsZero() || p.UpdatedAt.After(since) {
					projects = append(projects, p)
				}
			}
		}
		rows.Close()
	}

	var subprojects []Subproject
	if rows, err := d.db.Query(`SELECT id, project_id, name, COALESCE(project_dir, ''), COALESCE(git_url, ''), COALESCE(subpath, ''), created_at, updated_at, deleted_at FROM subprojects;`); err == nil {
		for rows.Next() {
			var sp Subproject
			var delAt sql.NullTime
			if err := rows.Scan(&sp.ID, &sp.ProjectID, &sp.Name, &sp.ProjectDir, &sp.GitURL, &sp.Subpath, &sp.CreatedAt, &sp.UpdatedAt, &delAt); err == nil {
				if delAt.Valid {
					sp.DeletedAt = &delAt.Time
				}
				if since.IsZero() || sp.UpdatedAt.After(since) {
					subprojects = append(subprojects, sp)
				}
			}
		}
		rows.Close()
	}

	return workspaces, projects, subprojects
}

func (d *DB) applyHierarchySync(workspaces []Workspace, projects []Project, subprojects []Subproject) {
	// Reconcile in FK order (workspaces -> projects -> subprojects), applying tombstones before active rows
	// within each tier so peer delete+recreate of the same LOWER(name) does not hit the partial unique index.
	var deletedWorkspaces []Workspace
	applyWorkspace := func(incoming Workspace) {
		if err := validateHierarchyID(incoming.ID); err != nil {
			return
		}
		if err := ValidateHierarchyName(incoming.Name); err != nil {
			return
		}
		var existingUpd sql.NullTime
		err := d.db.QueryRow(`SELECT updated_at FROM workspaces WHERE id = ?;`, incoming.ID).Scan(&existingUpd)
		if err == nil && existingUpd.Valid && !incoming.UpdatedAt.After(existingUpd.Time) {
			return
		}
		if incoming.CreatedAt.IsZero() {
			incoming.CreatedAt = incoming.UpdatedAt
		}
		if _, err := d.db.Exec(`
			INSERT INTO workspaces (id, name, default_agent, agent_accounts, created_at, updated_at, deleted_at)
			VALUES (?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET
				name = excluded.name,
				default_agent = excluded.default_agent,
				agent_accounts = excluded.agent_accounts,
				updated_at = excluded.updated_at,
				deleted_at = excluded.deleted_at;
		`, incoming.ID, strings.TrimSpace(incoming.Name), strings.TrimSpace(incoming.DefaultAgent), marshalAgentAccounts(incoming.AgentAccounts), incoming.CreatedAt, incoming.UpdatedAt, incoming.DeletedAt); err != nil {
			log.Printf("[Sync] applyWorkspace(%s) failed: %v", incoming.ID, err)
			return
		}
		if incoming.DeletedAt != nil {
			_, _ = d.db.Exec(`UPDATE sessions SET workspace_id = '', project_id = '', subproject_id = '', metadata_updated_at = ? WHERE workspace_id = ? AND (metadata_updated_at IS NULL OR metadata_updated_at < ?);`, incoming.UpdatedAt, incoming.ID, incoming.UpdatedAt)
			deletedWorkspaces = append(deletedWorkspaces, incoming)
		}
	}
	for _, incoming := range workspaces {
		if incoming.DeletedAt != nil {
			applyWorkspace(incoming)
		}
	}
	for _, incoming := range workspaces {
		if incoming.DeletedAt == nil {
			applyWorkspace(incoming)
		}
	}
	if len(deletedWorkspaces) > 0 {
		fallbackWS := d.ResolveDefaultNoteWorkspaceID()
		for _, deleted := range deletedWorkspaces {
			_, _ = d.db.Exec(
				`UPDATE notes SET workspace_id = ?, project_id = '', updated_at = CASE WHEN updated_at IS NULL OR updated_at < ? THEN ? ELSE updated_at END WHERE workspace_id = ?;`,
				fallbackWS, deleted.UpdatedAt, deleted.UpdatedAt, deleted.ID,
			)
		}
	}

	applyProject := func(incoming Project) {
		if err := validateHierarchyID(incoming.ID); err != nil {
			return
		}
		if err := validateHierarchyID(incoming.WorkspaceID); err != nil {
			return
		}
		if err := ValidateHierarchyName(incoming.Name); err != nil {
			return
		}
		if err := validateHierarchyMeta(incoming.ProjectDir, incoming.GitURL); err != nil {
			return
		}
		var existingUpd sql.NullTime
		err := d.db.QueryRow(`SELECT updated_at FROM projects WHERE id = ?;`, incoming.ID).Scan(&existingUpd)
		if err == nil && existingUpd.Valid && !incoming.UpdatedAt.After(existingUpd.Time) {
			return
		}
		if incoming.CreatedAt.IsZero() {
			incoming.CreatedAt = incoming.UpdatedAt
		}
		if _, err := d.db.Exec(`
			INSERT INTO projects (id, workspace_id, name, project_dir, git_url, created_at, updated_at, deleted_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET
				workspace_id = excluded.workspace_id,
				name = excluded.name,
				project_dir = excluded.project_dir,
				git_url = excluded.git_url,
				updated_at = excluded.updated_at,
				deleted_at = excluded.deleted_at;
		`, incoming.ID, incoming.WorkspaceID, strings.TrimSpace(incoming.Name), incoming.ProjectDir, incoming.GitURL, incoming.CreatedAt, incoming.UpdatedAt, incoming.DeletedAt); err != nil {
			log.Printf("[Sync] applyProject(%s) failed: %v", incoming.ID, err)
			return
		}
		if incoming.DeletedAt != nil {
			_, _ = d.db.Exec(`UPDATE sessions SET project_id = '', subproject_id = '', metadata_updated_at = ? WHERE project_id = ? AND (metadata_updated_at IS NULL OR metadata_updated_at < ?);`, incoming.UpdatedAt, incoming.ID, incoming.UpdatedAt)
			_, _ = d.db.Exec(`UPDATE notes SET project_id = '', updated_at = CASE WHEN updated_at IS NULL OR updated_at < ? THEN ? ELSE updated_at END WHERE project_id = ?;`, incoming.UpdatedAt, incoming.UpdatedAt, incoming.ID)
		}
	}
	for _, incoming := range projects {
		if incoming.DeletedAt != nil {
			applyProject(incoming)
		}
	}
	for _, incoming := range projects {
		if incoming.DeletedAt == nil {
			applyProject(incoming)
		}
	}

	applySubproject := func(incoming Subproject) {
		if err := validateHierarchyID(incoming.ID); err != nil {
			return
		}
		if err := validateHierarchyID(incoming.ProjectID); err != nil {
			return
		}
		if err := ValidateHierarchyName(incoming.Name); err != nil {
			return
		}
		if err := validateHierarchyMeta(incoming.ProjectDir, incoming.GitURL); err != nil {
			return
		}
		cleanSubpath, err := validateSubpath(incoming.Subpath)
		if err != nil {
			return
		}
		var existingUpd sql.NullTime
		err = d.db.QueryRow(`SELECT updated_at FROM subprojects WHERE id = ?;`, incoming.ID).Scan(&existingUpd)
		if err == nil && existingUpd.Valid && !incoming.UpdatedAt.After(existingUpd.Time) {
			return
		}
		if incoming.CreatedAt.IsZero() {
			incoming.CreatedAt = incoming.UpdatedAt
		}
		if _, err := d.db.Exec(`
			INSERT INTO subprojects (id, project_id, name, project_dir, git_url, subpath, created_at, updated_at, deleted_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET
				project_id = excluded.project_id,
				name = excluded.name,
				project_dir = excluded.project_dir,
				git_url = excluded.git_url,
				subpath = excluded.subpath,
				updated_at = excluded.updated_at,
				deleted_at = excluded.deleted_at;
		`, incoming.ID, incoming.ProjectID, strings.TrimSpace(incoming.Name), incoming.ProjectDir, incoming.GitURL, cleanSubpath, incoming.CreatedAt, incoming.UpdatedAt, incoming.DeletedAt); err != nil {
			log.Printf("[Sync] applySubproject(%s) failed: %v", incoming.ID, err)
			return
		}
		if incoming.DeletedAt != nil {
			_, _ = d.db.Exec(`UPDATE sessions SET subproject_id = '', metadata_updated_at = ? WHERE subproject_id = ? AND (metadata_updated_at IS NULL OR metadata_updated_at < ?);`, incoming.UpdatedAt, incoming.ID, incoming.UpdatedAt)
		}
	}
	for _, incoming := range subprojects {
		if incoming.DeletedAt != nil {
			applySubproject(incoming)
		}
	}
	for _, incoming := range subprojects {
		if incoming.DeletedAt == nil {
			applySubproject(incoming)
		}
	}
}

func (d *DB) BackfillHierarchyGitURLs(localHost string) (int, error) {
	if d == nil || d.db == nil {
		return 0, nil
	}
	homeDir, _ := os.UserHomeDir()
	wsNames := make(map[string]string)
	if rows, err := d.db.Query(`SELECT id, name FROM workspaces WHERE deleted_at IS NULL;`); err == nil {
		for rows.Next() {
			var id, name string
			if rows.Scan(&id, &name) == nil {
				wsNames[id] = name
			}
		}
		rows.Close()
	}

	type projItem struct {
		id, workspaceID, name, projectDir string
	}
	var projects []projItem
	pRows, err := d.db.Query(`SELECT id, workspace_id, name, COALESCE(project_dir, '') FROM projects WHERE deleted_at IS NULL AND COALESCE(TRIM(git_url), '') = '';`)
	if err != nil {
		return 0, fmt.Errorf("query projects for git_url backfill: %w", err)
	}
	for pRows.Next() {
		var p projItem
		if pRows.Scan(&p.id, &p.workspaceID, &p.name, &p.projectDir) == nil {
			projects = append(projects, p)
		}
	}
	pRows.Close()

	updated := 0
	for _, p := range projects {
		nodePath := ""
		if wsName := wsNames[p.workspaceID]; wsName != "" {
			nodePath = wsName + "/" + p.name
		}
		gitURL := d.resolveBackfillGitURL(p.id, "", nodePath, p.projectDir, localHost, homeDir)
		if gitURL == "" {
			continue
		}
		now := time.Now().UTC()
		res, err := d.db.Exec(`UPDATE projects SET git_url = ?, updated_at = ? WHERE id = ? AND deleted_at IS NULL AND COALESCE(TRIM(git_url), '') = '';`, gitURL, now, p.id)
		if err == nil {
			if n, _ := res.RowsAffected(); n > 0 {
				updated += int(n)
			}
		}
	}

	type subItem struct {
		id, projectID, workspaceID, projectName, name, projectDir, parentDir, parentGitURL string
	}
	var subs []subItem
	sRows, err := d.db.Query(`
		SELECT s.id, s.project_id, p.workspace_id, p.name, s.name, COALESCE(s.project_dir, ''), COALESCE(p.project_dir, ''), COALESCE(p.git_url, '')
		FROM subprojects s
		JOIN projects p ON p.id = s.project_id
		WHERE s.deleted_at IS NULL AND p.deleted_at IS NULL
		  AND COALESCE(TRIM(s.git_url), '') = ''
		  AND COALESCE(TRIM(s.subpath), '') = '';
	`)
	if err != nil {
		return updated, fmt.Errorf("query subprojects for git_url backfill: %w", err)
	}
	for sRows.Next() {
		var s subItem
		if sRows.Scan(&s.id, &s.projectID, &s.workspaceID, &s.projectName, &s.name, &s.projectDir, &s.parentDir, &s.parentGitURL) == nil {
			subs = append(subs, s)
		}
	}
	sRows.Close()

	for _, s := range subs {
		wsName := wsNames[s.workspaceID]
		nodePath := ""
		parentNodePath := ""
		if wsName != "" {
			parentNodePath = wsName + "/" + s.projectName
			nodePath = parentNodePath + "/" + s.name
		}
		if subDir := d.resolveDirOnDisk(s.projectDir, "", s.id, nodePath, localHost, homeDir); subDir != "" {
			originURL, topLevel, isTopLevel := probeGitRepoOrigin(subDir)
			if topLevel != "" && !isTopLevel {
				// Never promote a monorepo root remote onto a subdirectory subproject.
				sameRepo := false
				if parentDir := d.resolveDirOnDisk(s.parentDir, s.projectID, "", parentNodePath, localHost, homeDir); parentDir != "" {
					if _, pTop, _ := probeGitRepoOrigin(parentDir); pTop != "" && pTop == topLevel {
						sameRepo = true
					}
				}
				if !sameRepo && originURL != "" && s.parentGitURL != "" {
					if stripHTTPGitCredentials(originURL) == stripHTTPGitCredentials(s.parentGitURL) {
						sameRepo = true
					}
				}
				if sameRepo {
					if rel, err := filepath.Rel(topLevel, resolveCleanDir(subDir)); err == nil {
						if cleanSub, vErr := validateSubpath(filepath.ToSlash(rel)); vErr == nil && cleanSub != "" {
							now := time.Now().UTC()
							res, err := d.db.Exec(`UPDATE subprojects SET subpath = ?, updated_at = ? WHERE id = ? AND deleted_at IS NULL AND COALESCE(TRIM(subpath), '') = '' AND COALESCE(TRIM(git_url), '') = '';`, cleanSub, now, s.id)
							if err == nil {
								if n, _ := res.RowsAffected(); n > 0 {
									updated += int(n)
								}
							}
						}
					}
				}
				continue
			}
		}

		gitURL := d.resolveBackfillGitURL("", s.id, nodePath, s.projectDir, localHost, homeDir)
		if gitURL == "" {
			continue
		}
		now := time.Now().UTC()
		res, err := d.db.Exec(`UPDATE subprojects SET git_url = ?, updated_at = ? WHERE id = ? AND deleted_at IS NULL AND COALESCE(TRIM(git_url), '') = '';`, gitURL, now, s.id)
		if err == nil {
			if n, _ := res.RowsAffected(); n > 0 {
				updated += int(n)
			}
		}
	}

	return updated, nil
}

func stripHTTPGitCredentials(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	if (strings.EqualFold(u.Scheme, "http") || strings.EqualFold(u.Scheme, "https")) && u.User != nil {
		u.User = nil
		return u.String()
	}
	return raw
}

func expandExistingDir(raw, homeDir string) string {
	dir := strings.TrimSpace(raw)
	if dir == "" {
		return ""
	}
	if strings.HasPrefix(dir, "~/") && homeDir != "" {
		dir = filepath.Join(homeDir, dir[2:])
	}
	dir = filepath.Clean(dir)
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return ""
	}
	return dir
}

func (d *DB) candidateDirsOnDisk(projectDir, projectID, subprojectID, nodePath, localHost, homeDir string) []string {
	var rawCandidates []string
	if projectDir != "" {
		rawCandidates = append(rawCandidates, projectDir)
	}
	if nhpDir := d.lookupNodeHostProjectDir(projectID, subprojectID, nodePath, localHost); nhpDir != "" {
		rawCandidates = append(rawCandidates, nhpDir)
	}
	rawCandidates = append(rawCandidates, d.lookupLocalSessionDirs(projectID, subprojectID, nodePath, localHost)...)

	seen := make(map[string]struct{}, len(rawCandidates))
	var dirs []string
	for _, raw := range rawCandidates {
		dir := expandExistingDir(raw, homeDir)
		if dir == "" {
			continue
		}
		if _, dup := seen[dir]; dup {
			continue
		}
		seen[dir] = struct{}{}
		dirs = append(dirs, dir)
	}
	return dirs
}

func (d *DB) resolveDirOnDisk(projectDir, projectID, subprojectID, nodePath, localHost, homeDir string) string {
	dirs := d.candidateDirsOnDisk(projectDir, projectID, subprojectID, nodePath, localHost, homeDir)
	if len(dirs) == 0 {
		return ""
	}
	// Prefer a candidate inside a git repo so an empty managed dir never shadows a real checkout.
	for _, dir := range dirs {
		if _, topLevel, _ := probeGitRepoOrigin(dir); topLevel != "" {
			return dir
		}
	}
	return dirs[0]
}

func (d *DB) resolveBackfillGitURL(projectID, subprojectID, nodePath, projectDir, localHost, homeDir string) string {
	if remote := d.lookupNodeHostGitRemote(projectID, subprojectID, nodePath, localHost); remote != "" {
		sanitized := stripHTTPGitCredentials(remote)
		if validateGitCloneURL(sanitized) == nil && validateHierarchyMeta("", sanitized) == nil {
			return sanitized
		}
	}
	for _, dir := range d.candidateDirsOnDisk(projectDir, projectID, subprojectID, nodePath, localHost, homeDir) {
		if cand := probeGitOriginURL(dir); cand != "" {
			sanitized := stripHTTPGitCredentials(cand)
			if validateGitCloneURL(sanitized) == nil && validateHierarchyMeta("", sanitized) == nil {
				return sanitized
			}
		}
	}
	return ""
}

func (d *DB) lookupLocalSessionDirs(projectID, subprojectID, nodePath, localHost string) []string {
	if strings.TrimSpace(localHost) == "" {
		return nil
	}
	var rows *sql.Rows
	var err error
	if subprojectID != "" {
		rows, err = d.db.Query(`
			SELECT TRIM(cwd) FROM sessions
			WHERE COALESCE(TRIM(cwd), '') != ''
			  AND (LOWER(TRIM(host)) = LOWER(?) OR COALESCE(TRIM(host), '') = '' OR LOWER(TRIM(host)) = 'local')
			  AND (subproject_id = ? OR (COALESCE(subproject_id, '') = '' AND ? != '' AND LOWER(node_path) = LOWER(?)))
			GROUP BY TRIM(cwd)
			ORDER BY MAX(CASE WHEN COALESCE(last_event_at, '') >= COALESCE(started_at, '') THEN COALESCE(last_event_at, '') ELSE COALESCE(started_at, '') END) DESC
			LIMIT 10;
		`, localHost, subprojectID, nodePath, nodePath)
	} else if projectID != "" || nodePath != "" {
		rows, err = d.db.Query(`
			SELECT TRIM(cwd) FROM sessions
			WHERE COALESCE(TRIM(cwd), '') != ''
			  AND (LOWER(TRIM(host)) = LOWER(?) OR COALESCE(TRIM(host), '') = '' OR LOWER(TRIM(host)) = 'local')
			  AND ((? != '' AND project_id = ? AND COALESCE(subproject_id, '') = '') OR (COALESCE(project_id, '') = '' AND COALESCE(subproject_id, '') = '' AND ? != '' AND LOWER(node_path) = LOWER(?)))
			GROUP BY TRIM(cwd)
			ORDER BY MAX(CASE WHEN COALESCE(last_event_at, '') >= COALESCE(started_at, '') THEN COALESCE(last_event_at, '') ELSE COALESCE(started_at, '') END) DESC
			LIMIT 10;
		`, localHost, projectID, projectID, nodePath, nodePath)
	} else {
		return nil
	}
	if err != nil {
		return nil
	}
	defer rows.Close()

	var dirs []string
	for rows.Next() {
		var raw string
		if rows.Scan(&raw) == nil {
			if trimmed := strings.TrimSpace(raw); trimmed != "" {
				dirs = append(dirs, trimmed)
			}
		}
	}
	return dirs
}

func (d *DB) lookupNodeHostGitRemote(projectID, subprojectID, nodePath, localHost string) string {
	var raw string
	var err error
	if subprojectID != "" {
		err = d.db.QueryRow(`
			SELECT TRIM(git_remote) FROM node_host_paths
			WHERE COALESCE(TRIM(git_remote), '') != ''
			  AND (subproject_id = ? OR (COALESCE(subproject_id, '') = '' AND ? != '' AND LOWER(node_path) = LOWER(?)))
			ORDER BY CASE WHEN ? != '' AND LOWER(host) = LOWER(?) THEN 0 ELSE 1 END, updated_at DESC
			LIMIT 1;
		`, subprojectID, nodePath, nodePath, localHost, localHost).Scan(&raw)
	} else {
		err = d.db.QueryRow(`
			SELECT TRIM(git_remote) FROM node_host_paths
			WHERE COALESCE(TRIM(git_remote), '') != ''
			  AND ((project_id = ? AND COALESCE(subproject_id, '') = '') OR (COALESCE(project_id, '') = '' AND COALESCE(subproject_id, '') = '' AND ? != '' AND LOWER(node_path) = LOWER(?)))
			ORDER BY CASE WHEN ? != '' AND LOWER(host) = LOWER(?) THEN 0 ELSE 1 END, updated_at DESC
			LIMIT 1;
		`, projectID, nodePath, nodePath, localHost, localHost).Scan(&raw)
	}
	if err != nil {
		return ""
	}
	return strings.TrimSpace(raw)
}

func (d *DB) lookupNodeHostProjectDir(projectID, subprojectID, nodePath, localHost string) string {
	if strings.TrimSpace(localHost) == "" {
		return ""
	}
	var raw string
	var err error
	if subprojectID != "" {
		err = d.db.QueryRow(`
			SELECT TRIM(project_dir) FROM node_host_paths
			WHERE COALESCE(TRIM(project_dir), '') != '' AND LOWER(host) = LOWER(?)
			  AND (subproject_id = ? OR (COALESCE(subproject_id, '') = '' AND ? != '' AND LOWER(node_path) = LOWER(?)))
			ORDER BY updated_at DESC
			LIMIT 1;
		`, localHost, subprojectID, nodePath, nodePath).Scan(&raw)
	} else {
		err = d.db.QueryRow(`
			SELECT TRIM(project_dir) FROM node_host_paths
			WHERE COALESCE(TRIM(project_dir), '') != '' AND LOWER(host) = LOWER(?)
			  AND ((project_id = ? AND COALESCE(subproject_id, '') = '') OR (COALESCE(project_id, '') = '' AND COALESCE(subproject_id, '') = '' AND ? != '' AND LOWER(node_path) = LOWER(?)))
			ORDER BY updated_at DESC
			LIMIT 1;
		`, localHost, projectID, nodePath, nodePath).Scan(&raw)
	}
	if err != nil {
		return ""
	}
	return strings.TrimSpace(raw)
}

func resolveCleanDir(p string) string {
	clean := filepath.Clean(p)
	if resolved, err := filepath.EvalSymlinks(clean); err == nil {
		return filepath.Clean(resolved)
	}
	return clean
}

func probeGitRepoOrigin(dir string) (originURL, topLevel string, isTopLevel bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	topCmd := exec.CommandContext(ctx, "git", "-C", dir, "rev-parse", "--show-toplevel")
	topOut, err := topCmd.Output()
	if err != nil {
		return "", "", false
	}
	topLevel = resolveCleanDir(strings.TrimSpace(string(topOut)))
	if topLevel == "" {
		return "", "", false
	}
	isTopLevel = resolveCleanDir(dir) == topLevel

	urlCmd := exec.CommandContext(ctx, "git", "-C", dir, "config", "--get", "remote.origin.url")
	urlOut, err := urlCmd.Output()
	if err != nil {
		return "", topLevel, isTopLevel
	}
	return strings.TrimSpace(string(urlOut)), topLevel, isTopLevel
}

func probeGitOriginURL(dir string) string {
	originURL, _, isTopLevel := probeGitRepoOrigin(dir)
	if !isTopLevel {
		return ""
	}
	return originURL
}
