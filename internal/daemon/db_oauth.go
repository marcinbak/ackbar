package daemon

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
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
	CodeHash      string
	ClientID      string
	RedirectURI   string
	Scope         string
	CodeChallenge string
	Resource      string
	ExpiresAt     int64
	Used          bool
}

type OAuthToken struct {
	TokenHash string
	FamilyID  string
	TokenType string
	ClientID  string
	Scope     string
	Resource  string
	ExpiresAt int64
	Revoked   bool
	CreatedAt int64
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
CREATE INDEX IF NOT EXISTS idx_oauth_tokens_family ON oauth_tokens(family_id);
CREATE INDEX IF NOT EXISTS idx_oauth_tokens_expires ON oauth_tokens(expires_at);
`
	if _, err := db.Exec(ddl); err != nil {
		return fmt.Errorf("failed to create oauth tables: %w", err)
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
	d.mu.Lock()
	defer d.mu.Unlock()

	_, _ = d.db.Exec(`DELETE FROM oauth_auth_codes WHERE expires_at < ?`, now)
	_, err := d.db.Exec(
		`INSERT INTO oauth_auth_codes (code_hash, client_id, redirect_uri, scope, code_challenge, resource, expires_at, used)
		 VALUES (?, ?, ?, ?, ?, ?, ?, 0)`,
		codeHash, code.ClientID, code.RedirectURI, code.Scope, code.CodeChallenge, code.Resource, code.ExpiresAt,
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
	err = tx.QueryRow(
		`SELECT code_hash, client_id, redirect_uri, scope, code_challenge, resource, expires_at
		 FROM oauth_auth_codes WHERE code_hash = ?`,
		codeHash,
	).Scan(&rec.CodeHash, &rec.ClientID, &rec.RedirectURI, &rec.Scope, &rec.CodeChallenge, &resource, &rec.ExpiresAt)
	if err != nil {
		return nil, err
	}
	rec.Resource = resource.String
	rec.Used = true

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &rec, nil
}

func (d *DB) SaveOAuthTokenPair(accessRaw, refreshRaw, familyID, clientID, scope, resource string, accessExp, refreshExp, now int64) error {
	if d == nil || d.db == nil {
		return errors.New("database not initialized")
	}
	accessHash := hashOAuthSecret(accessRaw)
	refreshHash := hashOAuthSecret(refreshRaw)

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
		`INSERT INTO oauth_tokens (token_hash, family_id, token_type, client_id, scope, resource, expires_at, revoked, created_at)
		 VALUES (?, ?, 'access', ?, ?, ?, ?, 0, ?)`,
		accessHash, familyID, clientID, scope, resource, accessExp, now,
	); err != nil {
		return err
	}

	if _, err := tx.Exec(
		`INSERT INTO oauth_tokens (token_hash, family_id, token_type, client_id, scope, resource, expires_at, revoked, created_at)
		 VALUES (?, ?, 'refresh', ?, ?, ?, ?, 0, ?)`,
		refreshHash, familyID, clientID, scope, resource, refreshExp, now,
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
	err := d.db.QueryRow(
		`SELECT token_hash, family_id, token_type, client_id, scope, resource, expires_at, created_at
		 FROM oauth_tokens
		 WHERE token_hash = ? AND token_type = 'access' AND revoked = 0 AND expires_at >= ?`,
		tokenHash, now,
	).Scan(&tok.TokenHash, &tok.FamilyID, &tok.TokenType, &tok.ClientID, &tok.Scope, &resource, &tok.ExpiresAt, &tok.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	tok.Resource = resource.String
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
	var revokedInt int
	err = tx.QueryRow(
		`SELECT family_id, client_id, scope, resource, expires_at, revoked
		 FROM oauth_tokens WHERE token_hash = ? AND token_type = 'refresh'`,
		oldHash,
	).Scan(&tok.FamilyID, &tok.ClientID, &tok.Scope, &resource, &tok.ExpiresAt, &revokedInt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrOAuthTokenInvalid
	}
	if err != nil {
		return nil, err
	}
	tok.Resource = resource.String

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
		`INSERT INTO oauth_tokens (token_hash, family_id, token_type, client_id, scope, resource, expires_at, revoked, created_at)
		 VALUES (?, ?, 'access', ?, ?, ?, ?, 0, ?)`,
		newAccessHash, tok.FamilyID, tok.ClientID, tok.Scope, tok.Resource, accessExp, now,
	); err != nil {
		return nil, err
	}

	if _, err := tx.Exec(
		`INSERT INTO oauth_tokens (token_hash, family_id, token_type, client_id, scope, resource, expires_at, revoked, created_at)
		 VALUES (?, ?, 'refresh', ?, ?, ?, ?, 0, ?)`,
		newRefreshHash, tok.FamilyID, tok.ClientID, tok.Scope, tok.Resource, refreshExp, now,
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
