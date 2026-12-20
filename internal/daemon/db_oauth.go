package daemon

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

var (
	ErrOAuthCodeInvalid    = errors.New("invalid or expired authorization code")
	ErrOAuthTokenInvalid   = errors.New("invalid refresh token")
	ErrOAuthTokenExpired   = errors.New("expired refresh token")
	ErrOAuthTokenReused    = errors.New("refresh token reuse detected")
	ErrOAuthClientCapacity = errors.New("oauth client registration capacity reached")
)

type OAuthClient struct {
	ClientID                string
	ClientName              string
	RedirectURIs            []string
	TokenEndpointAuthMethod string
	CreatedAt               int64
}

type OAuthAuthCode struct {
	CodeHash          string
	ClientID          string
	RedirectURI       string
	Scope             string
	CodeChallenge     string
	Resource          string
	AllowedWorkspaces []string
	Label             string
	CredentialID      string
	ExpiresAt         int64
	Used              bool
}

type OAuthToken struct {
	TokenHash         string
	FamilyID          string
	TokenType         string
	ClientID          string
	Scope             string
	Resource          string
	AllowedWorkspaces []string
	Label             string
	CredentialID      string
	ExpiresAt         int64
	Revoked           bool
	CreatedAt         int64
	LastUsedAt        int64
}

type MCPCredential struct {
	ID                string   `json:"id"`
	TokenPrefix       string   `json:"token_prefix"`
	Label             string   `json:"label"`
	Scope             string   `json:"scope"`
	AllowedWorkspaces []string `json:"allowed_workspaces"`
	Revoked           bool     `json:"revoked"`
	CreatedAt         int64    `json:"created_at"`
	LastUsedAt        int64    `json:"last_used_at"`
}

type OAuthGrantSummary struct {
	FamilyID          string   `json:"family_id"`
	ClientID          string   `json:"client_id"`
	ClientName        string   `json:"client_name"`
	Label             string   `json:"label"`
	CredentialID      string   `json:"credential_id,omitempty"`
	Scope             string   `json:"scope"`
	AllowedWorkspaces []string `json:"allowed_workspaces"`
	CreatedAt         int64    `json:"created_at"`
	LastUsedAt        int64    `json:"last_used_at"`
	ExpiresAt         int64    `json:"expires_at"`
}

func ensureOAuthTableColumn(db *sql.DB, table, column, definition string) error {
	rows, err := db.Query(fmt.Sprintf(`PRAGMA table_info(%s)`, table))
	if err != nil {
		return err
	}
	defer rows.Close()

	for rows.Next() {
		var cid int
		var name, ctype string
		var notNull int
		var dfltValue sql.NullString
		var pk int
		if err := rows.Scan(&cid, &name, &ctype, &notNull, &dfltValue, &pk); err != nil {
			return err
		}
		if strings.EqualFold(name, column) {
			return nil
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	_, err = db.Exec(fmt.Sprintf(`ALTER TABLE %s ADD COLUMN %s %s`, table, column, definition))
	return err
}

func marshalAllowedWorkspaces(ids []string) string {
	cleaned := normalizeWorkspaceIDList(ids)
	if len(cleaned) == 0 {
		return "[]"
	}
	b, err := json.Marshal(cleaned)
	if err != nil {
		return "[]"
	}
	return string(b)
}

func unmarshalAllowedWorkspaces(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "[]" || raw == "null" {
		return []string{}
	}
	var ids []string
	if err := json.Unmarshal([]byte(raw), &ids); err != nil {
		return []string{}
	}
	return normalizeWorkspaceIDList(ids)
}

func normalizeWorkspaceIDList(ids []string) []string {
	if len(ids) == 0 {
		return []string{}
	}
	seen := make(map[string]bool, len(ids))
	out := make([]string, 0, len(ids))
	for _, raw := range ids {
		id := strings.TrimSpace(raw)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

func migrateOAuth(db *sql.DB) error {
	const ddl = `
CREATE TABLE IF NOT EXISTS oauth_clients (
	client_id TEXT PRIMARY KEY,
	client_name TEXT,
	redirect_uris_json TEXT NOT NULL,
	token_endpoint_auth_method TEXT NOT NULL,
	created_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS oauth_auth_codes (
	code_hash TEXT PRIMARY KEY,
	client_id TEXT NOT NULL,
	redirect_uri TEXT NOT NULL,
	scope TEXT NOT NULL,
	code_challenge TEXT NOT NULL,
	resource TEXT,
	expires_at INTEGER NOT NULL,
	used INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS oauth_tokens (
	token_hash TEXT PRIMARY KEY,
	family_id TEXT NOT NULL,
	token_type TEXT NOT NULL,
	client_id TEXT NOT NULL,
	scope TEXT NOT NULL,
	resource TEXT,
	expires_at INTEGER NOT NULL,
	revoked INTEGER NOT NULL DEFAULT 0,
	created_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS mcp_credentials (
	id TEXT PRIMARY KEY,
	token_hash TEXT UNIQUE NOT NULL,
	token_prefix TEXT NOT NULL,
	label TEXT NOT NULL,
	scope TEXT NOT NULL,
	allowed_workspaces_json TEXT NOT NULL DEFAULT '[]',
	revoked INTEGER NOT NULL DEFAULT 0,
	created_at INTEGER NOT NULL,
	last_used_at INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_oauth_tokens_family ON oauth_tokens(family_id);
CREATE INDEX IF NOT EXISTS idx_oauth_tokens_expires ON oauth_tokens(expires_at);
`
	if _, err := db.Exec(ddl); err != nil {
		return fmt.Errorf("failed to create oauth tables: %w", err)
	}

	colMigrations := []struct {
		table, column, def string
	}{
		{"oauth_auth_codes", "allowed_workspaces_json", "TEXT NOT NULL DEFAULT '[]'"},
		{"oauth_auth_codes", "label", "TEXT NOT NULL DEFAULT ''"},
		{"oauth_auth_codes", "credential_id", "TEXT NOT NULL DEFAULT ''"},
		{"oauth_tokens", "allowed_workspaces_json", "TEXT NOT NULL DEFAULT '[]'"},
		{"oauth_tokens", "label", "TEXT NOT NULL DEFAULT ''"},
		{"oauth_tokens", "credential_id", "TEXT NOT NULL DEFAULT ''"},
		{"oauth_tokens", "last_used_at", "INTEGER NOT NULL DEFAULT 0"},
	}
	for _, m := range colMigrations {
		if err := ensureOAuthTableColumn(db, m.table, m.column, m.def); err != nil {
			return fmt.Errorf("failed to migrate %s.%s: %w", m.table, m.column, err)
		}
	}
	if _, err := db.Exec(`CREATE INDEX IF NOT EXISTS idx_oauth_tokens_credential ON oauth_tokens(credential_id)`); err != nil {
		return fmt.Errorf("failed to create idx_oauth_tokens_credential: %w", err)
	}
	return nil
}

func hashOAuthSecret(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func (d *DB) SaveOAuthClient(c *OAuthClient, maxClients int, now int64) error {
	if d == nil || d.db == nil {
		return errors.New("database not initialized")
	}
	urisJSON, err := json.Marshal(c.RedirectURIs)
	if err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()

	tx, err := d.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if maxClients > 0 {
		var count int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM oauth_clients`).Scan(&count); err != nil {
			return err
		}
		if count >= maxClients {
			toEvict := count - maxClients + 1
			if _, err := tx.Exec(
				`DELETE FROM oauth_clients WHERE client_id IN (
					SELECT c.client_id FROM oauth_clients c
					WHERE NOT EXISTS (
						SELECT 1 FROM oauth_tokens t
						WHERE t.client_id = c.client_id AND t.revoked = 0 AND t.expires_at >= ?
					)
					ORDER BY c.created_at ASC
					LIMIT ?
				)`,
				now, toEvict,
			); err != nil {
				return err
			}
			if err := tx.QueryRow(`SELECT COUNT(*) FROM oauth_clients`).Scan(&count); err != nil {
				return err
			}
			if count >= maxClients {
				return ErrOAuthClientCapacity
			}
		}
	}

	if _, err := tx.Exec(
		`INSERT OR REPLACE INTO oauth_clients (client_id, client_name, redirect_uris_json, token_endpoint_auth_method, created_at)
		 VALUES (?, ?, ?, ?, ?)`,
		c.ClientID, c.ClientName, string(urisJSON), c.TokenEndpointAuthMethod, c.CreatedAt,
	); err != nil {
		return err
	}

	return tx.Commit()
}

func (d *DB) GetOAuthClient(clientID string) (*OAuthClient, error) {
	if d == nil || d.db == nil || clientID == "" {
		return nil, nil
	}
	var c OAuthClient
	var urisJSON string
	err := d.db.QueryRow(
		`SELECT client_id, COALESCE(client_name, ''), redirect_uris_json, token_endpoint_auth_method, created_at
		 FROM oauth_clients WHERE client_id = ?`,
		clientID,
	).Scan(&c.ClientID, &c.ClientName, &urisJSON, &c.TokenEndpointAuthMethod, &c.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(urisJSON), &c.RedirectURIs); err != nil {
		return nil, err
	}
	return &c, nil
}

func (d *DB) SaveOAuthAuthCode(rawCode string, code *OAuthAuthCode, now int64) error {
	if d == nil || d.db == nil {
		return errors.New("database not initialized")
	}
	codeHash := hashOAuthSecret(rawCode)
	wsJSON := marshalAllowedWorkspaces(code.AllowedWorkspaces)
	d.mu.Lock()
	defer d.mu.Unlock()

	_, _ = d.db.Exec(`DELETE FROM oauth_auth_codes WHERE expires_at < ?`, now)
	_, err := d.db.Exec(
		`INSERT INTO oauth_auth_codes (code_hash, client_id, redirect_uri, scope, code_challenge, resource, allowed_workspaces_json, label, credential_id, expires_at, used)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0)`,
		codeHash, code.ClientID, code.RedirectURI, code.Scope, code.CodeChallenge, code.Resource, wsJSON, code.Label, code.CredentialID, code.ExpiresAt,
	)
	return err
}

// ConsumeOAuthAuthCode atomically marks an unused, unexpired authorization code as used.
func (d *DB) ConsumeOAuthAuthCode(rawCode string, now int64) (*OAuthAuthCode, error) {
	if d == nil || d.db == nil {
		return nil, errors.New("database not initialized")
	}
	codeHash := hashOAuthSecret(rawCode)
	d.mu.Lock()
	defer d.mu.Unlock()

	tx, err := d.db.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.Exec(
		`UPDATE oauth_auth_codes SET used = 1 WHERE code_hash = ? AND used = 0 AND expires_at >= ?`,
		codeHash, now,
	)
	if err != nil {
		return nil, err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return nil, err
	}
	if affected != 1 {
		return nil, ErrOAuthCodeInvalid
	}

	var rec OAuthAuthCode
	var resource sql.NullString
	var wsJSON string
	err = tx.QueryRow(
		`SELECT code_hash, client_id, redirect_uri, scope, code_challenge, resource, COALESCE(allowed_workspaces_json, '[]'), COALESCE(label, ''), COALESCE(credential_id, ''), expires_at
		 FROM oauth_auth_codes WHERE code_hash = ?`,
		codeHash,
	).Scan(&rec.CodeHash, &rec.ClientID, &rec.RedirectURI, &rec.Scope, &rec.CodeChallenge, &resource, &wsJSON, &rec.Label, &rec.CredentialID, &rec.ExpiresAt)
	if err != nil {
		return nil, err
	}
	rec.Resource = resource.String
	rec.AllowedWorkspaces = unmarshalAllowedWorkspaces(wsJSON)
	rec.Used = true

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &rec, nil
}

func (d *DB) SaveOAuthTokenPair(accessRaw, refreshRaw, familyID, clientID, scope, resource string, accessExp, refreshExp, now int64) error {
	return d.SaveOAuthTokenPairScoped(accessRaw, refreshRaw, familyID, clientID, scope, resource, nil, "", "", accessExp, refreshExp, now)
}

func (d *DB) SaveOAuthTokenPairScoped(accessRaw, refreshRaw, familyID, clientID, scope, resource string, allowedWorkspaces []string, label, credentialID string, accessExp, refreshExp, now int64) error {
	if d == nil || d.db == nil {
		return errors.New("database not initialized")
	}
	accessHash := hashOAuthSecret(accessRaw)
	refreshHash := hashOAuthSecret(refreshRaw)
	wsJSON := marshalAllowedWorkspaces(allowedWorkspaces)

	d.mu.Lock()
	defer d.mu.Unlock()

	tx, err := d.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	// Keep expired revoked refresh tokens for 24h to detect replay before pruning.
	_, _ = tx.Exec(`DELETE FROM oauth_tokens WHERE expires_at < ?`, now-86400)

	if _, err := tx.Exec(
		`INSERT INTO oauth_tokens (token_hash, family_id, token_type, client_id, scope, resource, allowed_workspaces_json, label, credential_id, expires_at, revoked, created_at, last_used_at)
		 VALUES (?, ?, 'access', ?, ?, ?, ?, ?, ?, ?, 0, ?, 0)`,
		accessHash, familyID, clientID, scope, resource, wsJSON, label, credentialID, accessExp, now,
	); err != nil {
		return err
	}

	if _, err := tx.Exec(
		`INSERT INTO oauth_tokens (token_hash, family_id, token_type, client_id, scope, resource, allowed_workspaces_json, label, credential_id, expires_at, revoked, created_at, last_used_at)
		 VALUES (?, ?, 'refresh', ?, ?, ?, ?, ?, ?, ?, 0, ?, 0)`,
		refreshHash, familyID, clientID, scope, resource, wsJSON, label, credentialID, refreshExp, now,
	); err != nil {
		return err
	}

	return tx.Commit()
}

func (d *DB) ValidateOAuthAccessToken(rawToken string, now int64) (*OAuthToken, error) {
	if d == nil || d.db == nil || rawToken == "" {
		return nil, nil
	}
	tokenHash := hashOAuthSecret(rawToken)
	var tok OAuthToken
	var resource sql.NullString
	var wsJSON string
	err := d.db.QueryRow(
		`SELECT token_hash, family_id, token_type, client_id, scope, resource, COALESCE(allowed_workspaces_json, '[]'), COALESCE(label, ''), COALESCE(credential_id, ''), expires_at, created_at, COALESCE(last_used_at, 0)
		 FROM oauth_tokens
		 WHERE token_hash = ? AND token_type = 'access' AND revoked = 0 AND expires_at >= ?`,
		tokenHash, now,
	).Scan(&tok.TokenHash, &tok.FamilyID, &tok.TokenType, &tok.ClientID, &tok.Scope, &resource, &wsJSON, &tok.Label, &tok.CredentialID, &tok.ExpiresAt, &tok.CreatedAt, &tok.LastUsedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	tok.Resource = resource.String
	tok.AllowedWorkspaces = unmarshalAllowedWorkspaces(wsJSON)
	return &tok, nil
}

// RotateOAuthRefreshToken validates and rotates a refresh token.
// Reusing an already-revoked refresh token revokes the entire token family.
func (d *DB) RotateOAuthRefreshToken(rawRefresh, newAccessRaw, newRefreshRaw string, accessExp, refreshExp, now int64) (*OAuthToken, error) {
	if d == nil || d.db == nil {
		return nil, errors.New("database not initialized")
	}
	oldHash := hashOAuthSecret(rawRefresh)
	newAccessHash := hashOAuthSecret(newAccessRaw)
	newRefreshHash := hashOAuthSecret(newRefreshRaw)

	d.mu.Lock()
	defer d.mu.Unlock()

	tx, err := d.db.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	var tok OAuthToken
	var resource sql.NullString
	var wsJSON string
	var revokedInt int
	err = tx.QueryRow(
		`SELECT family_id, client_id, scope, resource, COALESCE(allowed_workspaces_json, '[]'), COALESCE(label, ''), COALESCE(credential_id, ''), expires_at, revoked
		 FROM oauth_tokens WHERE token_hash = ? AND token_type = 'refresh'`,
		oldHash,
	).Scan(&tok.FamilyID, &tok.ClientID, &tok.Scope, &resource, &wsJSON, &tok.Label, &tok.CredentialID, &tok.ExpiresAt, &revokedInt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrOAuthTokenInvalid
	}
	if err != nil {
		return nil, err
	}
	tok.Resource = resource.String
	tok.AllowedWorkspaces = unmarshalAllowedWorkspaces(wsJSON)

	if revokedInt != 0 {
		if _, err := tx.Exec(`UPDATE oauth_tokens SET revoked = 1 WHERE family_id = ?`, tok.FamilyID); err != nil {
			return nil, err
		}
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		return nil, ErrOAuthTokenReused
	}

	if tok.ExpiresAt < now {
		return nil, ErrOAuthTokenExpired
	}

	res, err := tx.Exec(`UPDATE oauth_tokens SET revoked = 1 WHERE token_hash = ? AND revoked = 0`, oldHash)
	if err != nil {
		return nil, err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return nil, err
	}
	if affected != 1 {
		_, _ = tx.Exec(`UPDATE oauth_tokens SET revoked = 1 WHERE family_id = ?`, tok.FamilyID)
		_ = tx.Commit()
		return nil, ErrOAuthTokenReused
	}

	if _, err := tx.Exec(
		`INSERT INTO oauth_tokens (token_hash, family_id, token_type, client_id, scope, resource, allowed_workspaces_json, label, credential_id, expires_at, revoked, created_at, last_used_at)
		 VALUES (?, ?, 'access', ?, ?, ?, ?, ?, ?, ?, 0, ?, 0)`,
		newAccessHash, tok.FamilyID, tok.ClientID, tok.Scope, tok.Resource, wsJSON, tok.Label, tok.CredentialID, accessExp, now,
	); err != nil {
		return nil, err
	}

	if _, err := tx.Exec(
		`INSERT INTO oauth_tokens (token_hash, family_id, token_type, client_id, scope, resource, allowed_workspaces_json, label, credential_id, expires_at, revoked, created_at, last_used_at)
		 VALUES (?, ?, 'refresh', ?, ?, ?, ?, ?, ?, ?, 0, ?, 0)`,
		newRefreshHash, tok.FamilyID, tok.ClientID, tok.Scope, tok.Resource, wsJSON, tok.Label, tok.CredentialID, refreshExp, now,
	); err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &tok, nil
}

func (d *DB) RevokeOAuthToken(rawToken string) error {
	if d == nil || d.db == nil || rawToken == "" {
		return nil
	}
	tokenHash := hashOAuthSecret(rawToken)
	d.mu.Lock()
	defer d.mu.Unlock()

	var familyID, tokenType string
	err := d.db.QueryRow(
		`SELECT family_id, token_type FROM oauth_tokens WHERE token_hash = ?`,
		tokenHash,
	).Scan(&familyID, &tokenType)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}

	if tokenType == "refresh" {
		_, err = d.db.Exec(`UPDATE oauth_tokens SET revoked = 1 WHERE family_id = ?`, familyID)
		return err
	}
	_, err = d.db.Exec(`UPDATE oauth_tokens SET revoked = 1 WHERE token_hash = ?`, tokenHash)
	return err
}

func (d *DB) RevokeAllOAuthTokens(clientID string) (int64, error) {
	if d == nil || d.db == nil {
		return 0, errors.New("database not initialized")
	}
	d.mu.Lock()
	defer d.mu.Unlock()

	var res sql.Result
	var err error
	if clientID != "" {
		res, err = d.db.Exec(`UPDATE oauth_tokens SET revoked = 1 WHERE revoked = 0 AND client_id = ?`, clientID)
	} else {
		res, err = d.db.Exec(`UPDATE oauth_tokens SET revoked = 1 WHERE revoked = 0`)
	}
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (d *DB) CreateMCPCredential(rawToken string, cred *MCPCredential) error {
	if d == nil || d.db == nil {
		return errors.New("database not initialized")
	}
	tokenHash := hashOAuthSecret(rawToken)
	wsJSON := marshalAllowedWorkspaces(cred.AllowedWorkspaces)
	cred.AllowedWorkspaces = unmarshalAllowedWorkspaces(wsJSON)

	d.mu.Lock()
	defer d.mu.Unlock()

	_, err := d.db.Exec(
		`INSERT INTO mcp_credentials (id, token_hash, token_prefix, label, scope, allowed_workspaces_json, revoked, created_at, last_used_at)
		 VALUES (?, ?, ?, ?, ?, ?, 0, ?, 0)`,
		cred.ID, tokenHash, cred.TokenPrefix, cred.Label, cred.Scope, wsJSON, cred.CreatedAt,
	)
	return err
}

func (d *DB) ValidateMCPCredential(rawToken string, now int64) (*MCPCredential, error) {
	if d == nil || d.db == nil || rawToken == "" {
		return nil, nil
	}
	tokenHash := hashOAuthSecret(rawToken)

	d.mu.Lock()
	defer d.mu.Unlock()

	var cred MCPCredential
	var wsJSON string
	var revokedInt int
	err := d.db.QueryRow(
		`SELECT id, token_prefix, label, scope, COALESCE(allowed_workspaces_json, '[]'), revoked, created_at, COALESCE(last_used_at, 0)
		 FROM mcp_credentials
		 WHERE token_hash = ? AND revoked = 0`,
		tokenHash,
	).Scan(&cred.ID, &cred.TokenPrefix, &cred.Label, &cred.Scope, &wsJSON, &revokedInt, &cred.CreatedAt, &cred.LastUsedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	cred.AllowedWorkspaces = unmarshalAllowedWorkspaces(wsJSON)
	cred.Revoked = revokedInt != 0
	if now > 0 {
		_, _ = d.db.Exec(`UPDATE mcp_credentials SET last_used_at = ? WHERE id = ?`, now, cred.ID)
		cred.LastUsedAt = now
	}
	return &cred, nil
}

func (d *DB) ListMCPCredentials() ([]*MCPCredential, error) {
	if d == nil || d.db == nil {
		return nil, errors.New("database not initialized")
	}
	rows, err := d.db.Query(
		`SELECT id, token_prefix, label, scope, COALESCE(allowed_workspaces_json, '[]'), revoked, created_at, COALESCE(last_used_at, 0)
		 FROM mcp_credentials
		 WHERE revoked = 0
		 ORDER BY created_at DESC`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]*MCPCredential, 0)
	for rows.Next() {
		var cred MCPCredential
		var wsJSON string
		var revokedInt int
		if err := rows.Scan(&cred.ID, &cred.TokenPrefix, &cred.Label, &cred.Scope, &wsJSON, &revokedInt, &cred.CreatedAt, &cred.LastUsedAt); err != nil {
			return nil, err
		}
		cred.AllowedWorkspaces = unmarshalAllowedWorkspaces(wsJSON)
		cred.Revoked = revokedInt != 0
		out = append(out, &cred)
	}
	return out, rows.Err()
}

func (d *DB) RevokeMCPCredential(id string) (bool, int64, error) {
	if d == nil || d.db == nil {
		return false, 0, errors.New("database not initialized")
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return false, 0, nil
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	tx, err := d.db.Begin()
	if err != nil {
		return false, 0, err
	}
	defer func() { _ = tx.Rollback() }()

	var exists int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM mcp_credentials WHERE id = ?`, id).Scan(&exists); err != nil {
		return false, 0, err
	}
	if exists == 0 {
		return false, 0, nil
	}

	if _, err := tx.Exec(`UPDATE mcp_credentials SET revoked = 1 WHERE id = ?`, id); err != nil {
		return false, 0, err
	}
	if _, err := tx.Exec(`UPDATE oauth_auth_codes SET used = 1 WHERE credential_id = ?`, id); err != nil {
		return false, 0, err
	}
	res, err := tx.Exec(`UPDATE oauth_tokens SET revoked = 1 WHERE revoked = 0 AND credential_id = ?`, id)
	if err != nil {
		return false, 0, err
	}
	revokedOAuth, err := res.RowsAffected()
	if err != nil {
		return false, 0, err
	}

	if err := tx.Commit(); err != nil {
		return false, 0, err
	}
	return true, revokedOAuth, nil
}

func (d *DB) IsMCPCredentialActive(id string) (bool, error) {
	if d == nil || d.db == nil {
		return false, errors.New("database not initialized")
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return false, nil
	}
	var count int
	if err := d.db.QueryRow(`SELECT COUNT(*) FROM mcp_credentials WHERE id = ? AND revoked = 0`, id).Scan(&count); err != nil {
		return false, err
	}
	return count > 0, nil
}

func (d *DB) TouchOAuthTokenLastUsed(tokenHash string, now int64) {
	if d == nil || d.db == nil || tokenHash == "" || now <= 0 {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	_, _ = d.db.Exec(`UPDATE oauth_tokens SET last_used_at = ? WHERE token_hash = ?`, now, tokenHash)
}

func (d *DB) ListActiveOAuthGrants(now int64) ([]*OAuthGrantSummary, error) {
	if d == nil || d.db == nil {
		return nil, errors.New("database not initialized")
	}
	rows, err := d.db.Query(
		`SELECT
			t.family_id,
			t.client_id,
			COALESCE(c.client_name, ''),
			MAX(COALESCE(t.label, '')),
			MAX(COALESCE(t.credential_id, '')),
			MAX(t.scope),
			MAX(COALESCE(t.allowed_workspaces_json, '[]')),
			MIN(t.created_at),
			MAX(COALESCE(t.last_used_at, 0)),
			MAX(t.expires_at)
		 FROM oauth_tokens t
		 LEFT JOIN oauth_clients c ON c.client_id = t.client_id
		 WHERE t.revoked = 0 AND t.expires_at >= ?
		 GROUP BY t.family_id, t.client_id, COALESCE(c.client_name, '')
		 ORDER BY MIN(t.created_at) DESC`,
		now,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]*OAuthGrantSummary, 0)
	for rows.Next() {
		var g OAuthGrantSummary
		var wsJSON string
		if err := rows.Scan(
			&g.FamilyID,
			&g.ClientID,
			&g.ClientName,
			&g.Label,
			&g.CredentialID,
			&g.Scope,
			&wsJSON,
			&g.CreatedAt,
			&g.LastUsedAt,
			&g.ExpiresAt,
		); err != nil {
			return nil, err
		}
		g.AllowedWorkspaces = unmarshalAllowedWorkspaces(wsJSON)
		out = append(out, &g)
	}
	return out, rows.Err()
}

func (d *DB) RevokeOAuthGrantFamily(familyID string) (int64, error) {
	if d == nil || d.db == nil {
		return 0, errors.New("database not initialized")
	}
	familyID = strings.TrimSpace(familyID)
	if familyID == "" {
		return 0, nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	res, err := d.db.Exec(`UPDATE oauth_tokens SET revoked = 1 WHERE revoked = 0 AND family_id = ?`, familyID)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
