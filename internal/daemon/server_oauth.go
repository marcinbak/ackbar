package daemon

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

const (
	OAuthScopeRead     = "ackbar:read"
	OAuthScopeControl  = "ackbar:control"
	OAuthDefaultScopes = OAuthScopeRead + " " + OAuthScopeControl

	oauthAuthCodeTTL           = 5 * time.Minute
	oauthAccessTokenTTL        = 1 * time.Hour
	oauthRefreshTokenTTL       = 30 * 24 * time.Hour
	oauthCSRFTTL               = 10 * time.Minute
	oauthMaxClients            = 100
	oauthMaxBodyBytes          = 64 << 10
	oauthProxyMaxResponseBytes = 2 << 20
	oauthCSRFCookieName        = "ackbar_oauth_csrf"
)

type oauthContextKey int

const (
	ctxKeyAuthPrincipal oauthContextKey = iota
)

type authPrincipal struct {
	scopes            string
	allowedWorkspaces []string
	isOAuth           bool
	credentialID      string
}

func withAuthPrincipal(ctx context.Context, p authPrincipal) context.Context {
	return context.WithValue(ctx, ctxKeyAuthPrincipal, p)
}

func withAuthScopes(ctx context.Context, scopes string, isOAuth bool) context.Context {
	return withAuthPrincipal(ctx, authPrincipal{
		scopes:  scopes,
		isOAuth: isOAuth,
	})
}

func authHasScope(ctx context.Context, required string) bool {
	p, ok := ctx.Value(ctxKeyAuthPrincipal).(authPrincipal)
	if !ok {
		// Unset context occurs in tokenless mode or direct handler tests.
		return true
	}
	return scopeContains(p.scopes, required)
}

func authAllowedWorkspaces(ctx context.Context) []string {
	p, ok := ctx.Value(ctxKeyAuthPrincipal).(authPrincipal)
	if !ok || len(p.allowedWorkspaces) == 0 {
		return nil
	}
	out := make([]string, len(p.allowedWorkspaces))
	copy(out, p.allowedWorkspaces)
	return out
}

func scopeContains(scopes, required string) bool {
	for _, sc := range strings.Fields(scopes) {
		if sc == required {
			return true
		}
	}
	return false
}

func intersectOAuthScopes(requested, allowed string) string {
	if scopeContains(requested, OAuthScopeControl) && scopeContains(allowed, OAuthScopeControl) {
		return OAuthScopeRead + " " + OAuthScopeControl
	}
	return OAuthScopeRead
}

func intersectStringSlices(a, b []string) []string {
	if len(a) == 0 || len(b) == 0 {
		return nil
	}
	setB := make(map[string]bool, len(b))
	for _, v := range b {
		setB[v] = true
	}
	seen := make(map[string]bool, len(a))
	out := make([]string, 0, len(a))
	for _, v := range a {
		if setB[v] && !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max])
}

func constantTimeEqual(a, b string) bool {
	if len(a) == 0 || len(b) == 0 {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

func (s *Server) activeToken() string {
	if tok := os.Getenv("ACKBAR_TOKEN"); tok != "" {
		return tok
	}
	return s.configuredToken
}

func (s *Server) SetPublicURL(raw string) {
	s.publicURL = strings.TrimRight(strings.TrimSpace(raw), "/")
}

func isLoopbackRemoteAddr(r *http.Request) bool {
	if r == nil {
		return false
	}
	host := strings.TrimSpace(r.RemoteAddr)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func isValidHTTPHost(host string) bool {
	if host == "" {
		return false
	}
	for i := 0; i < len(host); i++ {
		c := host[i]
		if c <= 0x20 || c == 0x7f || c == '/' || c == '\\' || c == '@' || c == '?' || c == '#' {
			return false
		}
	}
	return true
}

func isValidMCPResource(origin, raw string) bool {
	trimmed := strings.TrimRight(strings.TrimSpace(raw), "/")
	if trimmed == "" {
		return true
	}
	base := strings.TrimRight(strings.TrimSpace(origin), "/")
	return trimmed == base+"/v1/mcp" || trimmed == base
}

func (s *Server) publicOrigin(r *http.Request) string {
	configured := strings.TrimRight(strings.TrimSpace(s.publicURL), "/")
	if configured == "" {
		configured = strings.TrimRight(strings.TrimSpace(os.Getenv("ACKBAR_PUBLIC_URL")), "/")
	}
	if configured != "" {
		if u, err := url.Parse(configured); err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" {
			return u.Scheme + "://" + u.Host
		}
	}

	scheme := "http"
	if r != nil {
		if r.TLS != nil {
			scheme = "https"
		}
		// Only trust X-Forwarded-Proto when proxied through loopback, reading the rightmost hop.
		if isLoopbackRemoteAddr(r) {
			if xfp := strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")); xfp != "" {
				parts := strings.Split(xfp, ",")
				proto := strings.ToLower(strings.TrimSpace(parts[len(parts)-1]))
				if proto == "https" || proto == "http" {
					scheme = proto
				}
			}
		}
		if host := strings.TrimSpace(r.Host); isValidHTTPHost(host) {
			return scheme + "://" + host
		}
	}
	return scheme + "://127.0.0.1:7777"
}

func (s *Server) requireOAuthEnabled(w http.ResponseWriter) bool {
	if s.activeToken() == "" {
		writeOAuthError(w, http.StatusForbidden, "oauth_disabled", "OAuth requires ACKBAR_TOKEN to be configured")
		return false
	}
	return true
}

func writeOAuthError(w http.ResponseWriter, status int, code, desc string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{
		"error":             code,
		"error_description": desc,
	})
}

func randomOAuthHex(nBytes int) (string, error) {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// oauthRateLimiter enforces bounded per-IP sliding-window limits on OAuth endpoints.
type oauthRateLimiter struct {
	mu      sync.Mutex
	entries map[string][]time.Time
}

func newOAuthRateLimiter() *oauthRateLimiter {
	return &oauthRateLimiter{entries: make(map[string][]time.Time)}
}

func (l *oauthRateLimiter) allow(bucket, ip string, limit int, window time.Duration) bool {
	if l == nil {
		return true
	}
	now := time.Now()
	cutoff := now.Add(-window)
	key := bucket + "|" + ip

	l.mu.Lock()
	defer l.mu.Unlock()

	if len(l.entries) >= 1024 {
		for k, times := range l.entries {
			if len(times) == 0 || times[len(times)-1].Before(cutoff) {
				delete(l.entries, k)
			}
		}
	}
	if _, exists := l.entries[key]; !exists && len(l.entries) >= 4096 {
		key = bucket + "|overflow"
	}

	times := l.entries[key]
	kept := times[:0]
	for _, ts := range times {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	if len(kept) >= limit {
		l.entries[key] = kept
		return false
	}
	l.entries[key] = append(kept, now)
	return true
}

func requestClientIP(r *http.Request) string {
	if isLoopbackRemoteAddr(r) {
		if cfIP := strings.TrimSpace(r.Header.Get("CF-Connecting-IP")); cfIP != "" {
			if ip := net.ParseIP(cfIP); ip != nil {
				return ip.String()
			}
		}
		if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
			parts := strings.Split(xff, ",")
			for i := len(parts) - 1; i >= 0; i-- {
				if ip := net.ParseIP(strings.TrimSpace(parts[i])); ip != nil && !ip.IsLoopback() {
					return ip.String()
				}
			}
		}
	}
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err == nil && host != "" {
		return host
	}
	return strings.TrimSpace(r.RemoteAddr)
}

type oauthCSRFEntry struct {
	binding   string
	expiresAt time.Time
}

// oauthCSRFStore tracks bounded single-use CSRF tokens bound to an authorization request.
type oauthCSRFStore struct {
	mu     sync.Mutex
	tokens map[string]oauthCSRFEntry
}

func newOAuthCSRFStore() *oauthCSRFStore {
	return &oauthCSRFStore{tokens: make(map[string]oauthCSRFEntry)}
}

func oauthCSRFBinding(clientID, redirectURI, codeChallenge string) string {
	return clientID + "\x00" + redirectURI + "\x00" + codeChallenge
}

func (c *oauthCSRFStore) issue(binding string) (string, error) {
	tok, err := randomOAuthHex(32)
	if err != nil {
		return "", err
	}
	now := time.Now()

	c.mu.Lock()
	defer c.mu.Unlock()

	for k, entry := range c.tokens {
		if entry.expiresAt.Before(now) {
			delete(c.tokens, k)
		}
	}
	if len(c.tokens) >= 512 {
		var oldestKey string
		var oldestTime time.Time
		for k, entry := range c.tokens {
			if oldestKey == "" || entry.expiresAt.Before(oldestTime) {
				oldestKey = k
				oldestTime = entry.expiresAt
			}
		}
		if oldestKey != "" {
			delete(c.tokens, oldestKey)
		}
	}
	c.tokens[tok] = oauthCSRFEntry{
		binding:   binding,
		expiresAt: now.Add(oauthCSRFTTL),
	}
	return tok, nil
}

func (c *oauthCSRFStore) consume(tok, binding string) bool {
	if tok == "" {
		return false
	}
	now := time.Now()
	c.mu.Lock()
	defer c.mu.Unlock()

	entry, ok := c.tokens[tok]
	if !ok {
		return false
	}
	if entry.expiresAt.Before(now) {
		delete(c.tokens, tok)
		return false
	}
	if !constantTimeEqual(entry.binding, binding) {
		return false
	}
	delete(c.tokens, tok)
	return true
}

func validateOAuthRedirectURI(raw string) bool {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.Contains(raw, "#") {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || !u.IsAbs() {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	if scheme == "https" {
		return host != ""
	}
	if scheme == "http" {
		return host == "localhost" || host == "127.0.0.1" || host == "::1"
	}
	return false
}

func normalizeOAuthScopes(raw string) string {
	hasRead := false
	hasControl := false
	for _, tok := range strings.Fields(raw) {
		switch tok {
		case OAuthScopeRead:
			hasRead = true
		case OAuthScopeControl:
			hasControl = true
			hasRead = true
		}
	}
	if !hasRead && !hasControl {
		return OAuthDefaultScopes
	}
	if hasControl {
		return OAuthScopeRead + " " + OAuthScopeControl
	}
	return OAuthScopeRead
}

func verifyPKCES256(verifier, challenge string) bool {
	if len(verifier) < 43 || len(verifier) > 128 || challenge == "" {
		return false
	}
	sum := sha256.Sum256([]byte(verifier))
	computed := base64.RawURLEncoding.EncodeToString(sum[:])
	return constantTimeEqual(computed, challenge)
}

func (s *Server) handleOAuthProtectedResource(w http.ResponseWriter, r *http.Request) {
	if !s.requireOAuthEnabled(w) {
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET, OPTIONS")
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	origin := s.publicOrigin(r)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"resource":                 origin + "/v1/mcp",
		"authorization_servers":    []string{origin},
		"scopes_supported":         []string{OAuthScopeRead, OAuthScopeControl},
		"bearer_methods_supported": []string{"header"},
	})
}

func (s *Server) handleOAuthAuthorizationServer(w http.ResponseWriter, r *http.Request) {
	if !s.requireOAuthEnabled(w) {
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET, OPTIONS")
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	origin := s.publicOrigin(r)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"issuer":                                origin,
		"authorization_endpoint":                origin + "/oauth/authorize",
		"token_endpoint":                        origin + "/oauth/token",
		"registration_endpoint":                 origin + "/oauth/register",
		"revocation_endpoint":                   origin + "/oauth/revoke",
		"response_types_supported":              []string{"code"},
		"grant_types_supported":                 []string{"authorization_code", "refresh_token"},
		"code_challenge_methods_supported":      []string{"S256"},
		"token_endpoint_auth_methods_supported": []string{"none"},
		"scopes_supported":                      []string{OAuthScopeRead, OAuthScopeControl},
	})
}

func (s *Server) handleOAuthRegister(w http.ResponseWriter, r *http.Request) {
	if !s.requireOAuthEnabled(w) {
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST, OPTIONS")
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.oauthLimiter.allow("register", requestClientIP(r), 20, time.Minute) {
		writeOAuthError(w, http.StatusTooManyRequests, "rate_limit_exceeded", "Too many registration requests")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, oauthMaxBodyBytes)
	var req struct {
		ClientName              string   `json:"client_name"`
		RedirectURIs            []string `json:"redirect_uris"`
		TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeOAuthError(w, http.StatusBadRequest, "invalid_client_metadata", "Invalid JSON payload")
		return
	}
	if len(req.RedirectURIs) == 0 || len(req.RedirectURIs) > 16 {
		writeOAuthError(w, http.StatusBadRequest, "invalid_redirect_uri", "redirect_uris must contain 1 to 16 valid URIs")
		return
	}
	cleanURIs := make([]string, 0, len(req.RedirectURIs))
	for _, u := range req.RedirectURIs {
		if !validateOAuthRedirectURI(u) {
			writeOAuthError(w, http.StatusBadRequest, "invalid_redirect_uri", "Redirect URI must use https or localhost http without fragment")
			return
		}
		cleanURIs = append(cleanURIs, strings.TrimSpace(u))
	}

	authMethod := strings.TrimSpace(req.TokenEndpointAuthMethod)
	if authMethod == "" {
		authMethod = "none"
	}
	if authMethod != "none" {
		writeOAuthError(w, http.StatusBadRequest, "invalid_client_metadata", "Only token_endpoint_auth_method 'none' is supported")
		return
	}

	clientName := strings.TrimSpace(req.ClientName)
	if len(clientName) > 128 {
		clientName = clientName[:128]
	}

	hexID, err := randomOAuthHex(16)
	if err != nil {
		writeOAuthError(w, http.StatusInternalServerError, "server_error", "Failed to generate client_id")
		return
	}

	now := time.Now().Unix()
	client := &OAuthClient{
		ClientID:                "ackbar_cli_" + hexID,
		ClientName:              clientName,
		RedirectURIs:            cleanURIs,
		TokenEndpointAuthMethod: authMethod,
		CreatedAt:               now,
	}
	if err := s.db.SaveOAuthClient(client, oauthMaxClients, now); err != nil {
		if errors.Is(err, ErrOAuthClientCapacity) {
			writeOAuthError(w, http.StatusTooManyRequests, "rate_limit_exceeded", "Client registration capacity reached")
			return
		}
		writeOAuthError(w, http.StatusInternalServerError, "server_error", "Failed to persist client")
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"client_id":                  client.ClientID,
		"client_name":                client.ClientName,
		"redirect_uris":              client.RedirectURIs,
		"token_endpoint_auth_method": client.TokenEndpointAuthMethod,
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
		"client_id_issued_at":        client.CreatedAt,
	})
}

type oauthWorkspaceOption struct {
	ID      string
	Name    string
	Checked bool
}

type oauthConsentView struct {
	ClientName          string
	ClientID            string
	RedirectHost        string
	RedirectURI         string
	ResponseType        string
	State               string
	CodeChallenge       string
	CodeChallengeMethod string
	Resource            string
	CSRFToken           string
	DefaultReadOnly     bool
	Workspaces          []oauthWorkspaceOption
	AllWorkspaces       bool
	Label               string
	ErrorMessage        string
}

var oauthConsentTemplate = template.Must(template.New("oauth_consent").Parse(`<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Authorize Ackbar Remote MCP</title>
<style>
  body { font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, sans-serif; background: #141413; color: #f5f3ee; display: flex; align-items: center; justify-content: center; min-height: 100vh; margin: 0; padding: 16px; }
  .card { background: #1e1d1b; border: 1px solid #33312d; border-radius: 12px; max-width: 440px; width: 100%; padding: 24px; box-sizing: border-box; }
  h1 { font-size: 20px; margin: 0 0 8px 0; }
  .meta { color: #b5b0a6; font-size: 14px; margin: 0 0 20px 0; line-height: 1.45; }
  .error { background: #3b1c1c; border: 1px solid #7f2d2d; color: #ffb4b4; padding: 10px 12px; border-radius: 8px; font-size: 13px; margin-bottom: 16px; }
  .field { margin-bottom: 16px; }
  label.section { display: block; font-size: 13px; font-weight: 600; margin-bottom: 8px; color: #d7d2c8; }
  .radio-opt { display: block; border: 1px solid #33312d; border-radius: 8px; padding: 10px 12px; margin-bottom: 8px; cursor: pointer; font-size: 14px; }
  .radio-opt small { display: block; color: #a5a096; font-size: 12px; margin-top: 2px; }
  .ws-list { display: flex; flex-direction: column; gap: 6px; margin-top: 8px; padding-left: 8px; }
  .ws-opt { display: flex; align-items: center; gap: 8px; font-size: 13px; color: #e5e1d8; cursor: pointer; }
  input[type="text"], input[type="password"] { width: 100%; box-sizing: border-box; padding: 10px 12px; border-radius: 8px; border: 1px solid #3d3a35; background: #141413; color: #f5f3ee; font-size: 14px; }
  .actions { display: flex; flex-direction: row-reverse; gap: 10px; margin-top: 20px; }
  button { flex: 1; padding: 10px 14px; border-radius: 8px; font-size: 14px; font-weight: 600; cursor: pointer; border: none; }
  button.approve { background: #d97757; color: #141413; }
  button.deny { background: #2d2b28; color: #f5f3ee; border: 1px solid #44413c; }
</style>
</head>
<body>
<div class="card">
  <h1>Authorize Ackbar MCP</h1>
  <p class="meta"><strong>{{.ClientName}}</strong> requests access to your Ackbar daemon and will redirect to <code>{{.RedirectHost}}</code>.</p>
  {{if .ErrorMessage}}<div class="error">{{.ErrorMessage}}</div>{{end}}
  <form method="POST" action="/oauth/authorize">
    <input type="hidden" name="client_id" value="{{.ClientID}}">
    <input type="hidden" name="redirect_uri" value="{{.RedirectURI}}">
    <input type="hidden" name="response_type" value="{{.ResponseType}}">
    <input type="hidden" name="state" value="{{.State}}">
    <input type="hidden" name="code_challenge" value="{{.CodeChallenge}}">
    <input type="hidden" name="code_challenge_method" value="{{.CodeChallengeMethod}}">
    <input type="hidden" name="resource" value="{{.Resource}}">
    <input type="hidden" name="csrf_token" value="{{.CSRFToken}}">
    <div class="field">
      <label class="section" for="label">Grant Label (optional)</label>
      <input id="label" name="label" type="text" maxlength="100" value="{{.Label}}" placeholder="e.g. Gemini Phone, Claude Desktop">
    </div>
    <div class="field">
      <label class="section">Permission Scope</label>
      <label class="radio-opt">
        <input type="radio" name="scope" value="ackbar:read" {{if .DefaultReadOnly}}checked{{end}}>
        Read-Only (<code>ackbar:read</code>)
        <small>Inspect hosts, workspaces, sessions, tasks, deliverables, and standups.</small>
      </label>
      <label class="radio-opt">
        <input type="radio" name="scope" value="ackbar:read ackbar:control" {{if not .DefaultReadOnly}}checked{{end}}>
        Full Control (<code>ackbar:read ackbar:control</code>)
        <small>Includes spawning/controlling sessions, sending input, and updating tasks.</small>
      </label>
    </div>
    {{if .Workspaces}}
    <div class="field">
      <label class="section">Workspaces</label>
      <label class="radio-opt">
        <input type="radio" name="workspace_mode" value="all" {{if .AllWorkspaces}}checked{{end}}>
        All Workspaces
        <small>Access all current and future workspaces (narrowed if using a scoped MCP token).</small>
      </label>
      <label class="radio-opt">
        <input type="radio" name="workspace_mode" value="selected" {{if not .AllWorkspaces}}checked{{end}}>
        Selected Workspaces Only
        <small>Restrict this grant to the checked workspaces below.</small>
        <div class="ws-list">
          {{range .Workspaces}}
          <label class="ws-opt">
            <input type="checkbox" name="workspace_id" value="{{.ID}}" {{if .Checked}}checked{{end}}>
            <span>{{.Name}}</span>
          </label>
          {{end}}
        </div>
      </label>
    </div>
    {{end}}
    <div class="field">
      <label class="section" for="token">ACKBAR_TOKEN or MCP Token</label>
      <input id="token" name="token" type="password" autocomplete="current-password" placeholder="Enter ACKBAR_TOKEN or ackbar_mcp_... token">
    </div>
    <div class="actions">
      <button type="submit" name="action" value="approve" class="approve">Approve</button>
      <button type="submit" name="action" value="deny" class="deny">Deny</button>
    </div>
  </form>
</div>
</body>
</html>`))

func (s *Server) renderOAuthConsent(w http.ResponseWriter, r *http.Request, status int, view oauthConsentView) {
	binding := oauthCSRFBinding(view.ClientID, view.RedirectURI, view.CodeChallenge)
	csrfTok, err := s.oauthCSRF.issue(binding)
	if err != nil {
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}
	view.CSRFToken = csrfTok

	isHTTPS := strings.HasPrefix(s.publicOrigin(r), "https://")
	http.SetCookie(w, &http.Cookie{
		Name:     oauthCSRFCookieName,
		Value:    csrfTok,
		Path:     "/oauth/authorize",
		MaxAge:   int(oauthCSRFTTL.Seconds()),
		HttpOnly: true,
		Secure:   isHTTPS,
		SameSite: http.SameSiteLaxMode,
	})
	// Omit form-action: Chromium enforces form-action across every downstream OAuth
	// redirect hop (e.g. oauth-redirect.googleusercontent.com -> gemini.google.com).
	const csp = "default-src 'none'; style-src 'unsafe-inline'; base-uri 'none'; frame-ancestors 'none'"
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Content-Security-Policy", csp)
	w.WriteHeader(status)
	_ = oauthConsentTemplate.Execute(w, view)
}

func (s *Server) handleOAuthAuthorize(w http.ResponseWriter, r *http.Request) {
	if !s.requireOAuthEnabled(w) {
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		w.Header().Set("Allow", "GET, POST, OPTIONS")
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var getParam func(string) string
	if r.Method == http.MethodGet {
		if !s.oauthLimiter.allow("authorize_get", requestClientIP(r), 30, time.Minute) {
			http.Error(w, "Too many authorization requests", http.StatusTooManyRequests)
			return
		}
		q := r.URL.Query()
		getParam = q.Get
	} else {
		if !s.oauthLimiter.allow("authorize", requestClientIP(r), 10, time.Minute) {
			http.Error(w, "Too many authorization attempts", http.StatusTooManyRequests)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, oauthMaxBodyBytes)
		if err := r.ParseForm(); err != nil {
			http.Error(w, "Invalid form payload", http.StatusBadRequest)
			return
		}
		getParam = r.PostFormValue
	}

	clientID := strings.TrimSpace(getParam("client_id"))
	redirectURI := strings.TrimSpace(getParam("redirect_uri"))
	responseType := strings.TrimSpace(getParam("response_type"))
	state := getParam("state")
	codeChallenge := strings.TrimSpace(getParam("code_challenge"))
	codeChallengeMethod := strings.TrimSpace(getParam("code_challenge_method"))
	requestedScope := normalizeOAuthScopes(getParam("scope"))
	resource := strings.TrimSpace(getParam("resource"))

	// Validate client_id and redirect_uri before any redirect to prevent open redirects.
	client, err := s.db.GetOAuthClient(clientID)
	if err != nil {
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}
	if client == nil {
		http.Error(w, "Unknown client_id", http.StatusBadRequest)
		return
	}
	redirectMatched := false
	for _, allowed := range client.RedirectURIs {
		if allowed == redirectURI {
			redirectMatched = true
			break
		}
	}
	if !redirectMatched {
		http.Error(w, "Invalid redirect_uri", http.StatusBadRequest)
		return
	}
	if responseType != "code" {
		http.Error(w, "Unsupported response_type; only 'code' is supported", http.StatusBadRequest)
		return
	}
	if codeChallenge == "" || codeChallengeMethod != "S256" {
		http.Error(w, "PKCE S256 (code_challenge and code_challenge_method=S256) is required", http.StatusBadRequest)
		return
	}
	if !isValidMCPResource(s.publicOrigin(r), resource) {
		http.Error(w, "invalid_target: resource does not match this MCP server", http.StatusBadRequest)
		return
	}

	redirectHost := redirectURI
	if parsed, err := url.Parse(redirectURI); err == nil && parsed.Host != "" {
		redirectHost = parsed.Host
	}
	displayName := client.ClientName
	if displayName == "" {
		displayName = client.ClientID
	}

	workspaces, _ := s.db.ListWorkspaces(false)
	wsByID := make(map[string]Workspace, len(workspaces))
	wsOptions := make([]oauthWorkspaceOption, 0, len(workspaces))
	for _, ws := range workspaces {
		wsByID[ws.ID] = ws
		wsOptions = append(wsOptions, oauthWorkspaceOption{
			ID:   ws.ID,
			Name: ws.Name,
		})
	}

	view := oauthConsentView{
		ClientName:          displayName,
		ClientID:            client.ClientID,
		RedirectHost:        redirectHost,
		RedirectURI:         redirectURI,
		ResponseType:        responseType,
		State:               state,
		CodeChallenge:       codeChallenge,
		CodeChallengeMethod: codeChallengeMethod,
		Resource:            resource,
		DefaultReadOnly:     requestedScope == OAuthScopeRead,
		Workspaces:          wsOptions,
		AllWorkspaces:       true,
	}

	if r.Method == http.MethodGet {
		s.renderOAuthConsent(w, r, http.StatusOK, view)
		return
	}

	// Verify same-origin headers (when sent by browsers) and single-use bound CSRF token.
	// Avoid requiring the double-submit cookie because speculative GET prefetches and ephemeral
	// mobile OAuth WebViews frequently overwrite or omit Set-Cookie across the consent POST.
	if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" {
		if !strings.EqualFold(origin, s.publicOrigin(r)) {
			http.Error(w, "Cross-origin authorization request rejected", http.StatusForbidden)
			return
		}
	}
	if sfs := strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site"))); sfs != "" && sfs != "same-origin" && sfs != "none" {
		http.Error(w, "Cross-site authorization request rejected", http.StatusForbidden)
		return
	}
	formCSRF := r.PostFormValue("csrf_token")
	binding := oauthCSRFBinding(client.ClientID, redirectURI, codeChallenge)
	if !s.oauthCSRF.consume(formCSRF, binding) {
		http.Error(w, "Invalid or expired CSRF token", http.StatusForbidden)
		return
	}

	if strings.EqualFold(r.PostFormValue("action"), "deny") {
		redirectOAuthCallback(w, r, redirectURI, url.Values{
			"error":             {"access_denied"},
			"error_description": {"User denied authorization"},
		}, state)
		return
	}

	label := truncateRunes(strings.TrimSpace(r.PostFormValue("label")), 100)
	view.Label = label

	workspaceMode := strings.ToLower(strings.TrimSpace(r.PostFormValue("workspace_mode")))
	var selectedWS []string
	selectedSet := make(map[string]bool)
	unknownWS := false
	if workspaceMode == "selected" {
		rawSelectedWS := r.PostForm["workspace_id"]
		selectedWS = make([]string, 0, len(rawSelectedWS))
		for _, rawID := range rawSelectedWS {
			id := strings.TrimSpace(rawID)
			if id == "" {
				continue
			}
			if _, ok := wsByID[id]; !ok {
				unknownWS = true
				continue
			}
			if !selectedSet[id] {
				selectedSet[id] = true
				selectedWS = append(selectedWS, id)
			}
		}
	}
	for i := range view.Workspaces {
		view.Workspaces[i].Checked = selectedSet[view.Workspaces[i].ID]
	}
	view.AllWorkspaces = workspaceMode != "selected"

	if unknownWS {
		view.ErrorMessage = "One or more selected workspaces do not exist."
		s.renderOAuthConsent(w, r, http.StatusBadRequest, view)
		return
	}
	if workspaceMode == "selected" && len(selectedWS) == 0 {
		view.ErrorMessage = "Select at least one workspace or choose All Workspaces."
		s.renderOAuthConsent(w, r, http.StatusBadRequest, view)
		return
	}

	now := time.Now().Unix()
	effectiveScope := requestedScope
	effectiveWorkspaces := selectedWS
	credentialID := ""

	submittedToken := r.PostFormValue("token")
	if constantTimeEqual(submittedToken, s.activeToken()) {
		// Master ACKBAR_TOKEN grants selected scope and selected workspaces directly.
	} else if strings.HasPrefix(submittedToken, "ackbar_mcp_") {
		cred, credErr := s.db.ValidateMCPCredential(submittedToken, now)
		if credErr != nil || cred == nil {
			view.ErrorMessage = "Invalid token. Try again."
			s.renderOAuthConsent(w, r, http.StatusUnauthorized, view)
			return
		}
		effectiveScope = intersectOAuthScopes(requestedScope, cred.Scope)
		if len(cred.AllowedWorkspaces) > 0 {
			if len(selectedWS) == 0 {
				effectiveWorkspaces = cred.AllowedWorkspaces
			} else {
				effectiveWorkspaces = intersectStringSlices(selectedWS, cred.AllowedWorkspaces)
				if len(effectiveWorkspaces) == 0 {
					view.ErrorMessage = "Selected workspaces are outside this MCP token's allowed workspaces."
					s.renderOAuthConsent(w, r, http.StatusForbidden, view)
					return
				}
			}
		}
		credentialID = cred.ID
		if label == "" {
			label = cred.Label
		}
	} else {
		view.ErrorMessage = "Invalid token. Try again."
		s.renderOAuthConsent(w, r, http.StatusUnauthorized, view)
		return
	}

	rawCode, err := randomOAuthHex(32)
	if err != nil {
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}
	if err := s.db.SaveOAuthAuthCode(rawCode, &OAuthAuthCode{
		ClientID:          client.ClientID,
		RedirectURI:       redirectURI,
		Scope:             effectiveScope,
		CodeChallenge:     codeChallenge,
		Resource:          resource,
		AllowedWorkspaces: effectiveWorkspaces,
		Label:             label,
		CredentialID:      credentialID,
		ExpiresAt:         now + int64(oauthAuthCodeTTL.Seconds()),
	}, now); err != nil {
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}

	redirectOAuthCallback(w, r, redirectURI, url.Values{"code": {rawCode}}, state)
}

func redirectOAuthCallback(w http.ResponseWriter, r *http.Request, redirectURI string, params url.Values, state string) {
	u, err := url.Parse(redirectURI)
	if err != nil {
		http.Error(w, "Invalid redirect_uri", http.StatusBadRequest)
		return
	}
	q := u.Query()
	for k, vals := range params {
		for _, v := range vals {
			q.Set(k, v)
		}
	}
	if state != "" {
		q.Set("state", state)
	}
	u.RawQuery = q.Encode()
	http.Redirect(w, r, u.String(), http.StatusFound)
}

func parseOAuthParams(w http.ResponseWriter, r *http.Request) (map[string]string, error) {
	r.Body = http.MaxBytesReader(w, r.Body, oauthMaxBodyBytes)
	ct := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
	out := make(map[string]string)

	if strings.HasPrefix(ct, "application/json") {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		if len(strings.TrimSpace(string(raw))) == 0 {
			return out, nil
		}
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			return nil, err
		}
		for k, v := range m {
			if s, ok := v.(string); ok {
				out[k] = s
			}
		}
		return out, nil
	}

	if err := r.ParseForm(); err != nil {
		return nil, err
	}
	for k, vals := range r.PostForm {
		if len(vals) > 0 {
			out[k] = vals[0]
		}
	}
	return out, nil
}

func (s *Server) handleOAuthToken(w http.ResponseWriter, r *http.Request) {
	if !s.requireOAuthEnabled(w) {
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST, OPTIONS")
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.oauthLimiter.allow("token", requestClientIP(r), 30, time.Minute) {
		writeOAuthError(w, http.StatusTooManyRequests, "rate_limit_exceeded", "Too many token requests")
		return
	}

	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")

	params, err := parseOAuthParams(w, r)
	if err != nil {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "Failed to parse request body")
		return
	}

	grantType := strings.TrimSpace(params["grant_type"])
	now := time.Now().Unix()

	switch grantType {
	case "authorization_code":
		code := strings.TrimSpace(params["code"])
		clientID := strings.TrimSpace(params["client_id"])
		redirectURI := strings.TrimSpace(params["redirect_uri"])
		codeVerifier := strings.TrimSpace(params["code_verifier"])
		if code == "" || clientID == "" || redirectURI == "" || codeVerifier == "" {
			writeOAuthError(w, http.StatusBadRequest, "invalid_request", "Missing required parameters")
			return
		}

		rec, err := s.db.ConsumeOAuthAuthCode(code, now)
		if err != nil {
			writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "Authorization code is invalid, expired, or already used")
			return
		}
		if rec.CredentialID != "" {
			active, credErr := s.db.IsMCPCredentialActive(rec.CredentialID)
			if credErr != nil || !active {
				writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "Issuing credential has been revoked")
				return
			}
		}
		if rec.ClientID != clientID || rec.RedirectURI != redirectURI {
			writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "Client or redirect_uri mismatch")
			return
		}
		if !verifyPKCES256(codeVerifier, rec.CodeChallenge) {
			writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "PKCE verification failed")
			return
		}
		reqResource := strings.TrimRight(strings.TrimSpace(params["resource"]), "/")
		recResource := strings.TrimRight(strings.TrimSpace(rec.Resource), "/")
		if reqResource != "" {
			if !isValidMCPResource(s.publicOrigin(r), reqResource) || (recResource != "" && reqResource != recResource) {
				writeOAuthError(w, http.StatusBadRequest, "invalid_target", "Resource mismatch")
				return
			}
		}

		familyID, err := randomOAuthHex(16)
		if err != nil {
			writeOAuthError(w, http.StatusInternalServerError, "server_error", "Failed to issue token")
			return
		}
		accessRaw, err := randomOAuthHex(32)
		if err != nil {
			writeOAuthError(w, http.StatusInternalServerError, "server_error", "Failed to issue token")
			return
		}
		refreshRaw, err := randomOAuthHex(32)
		if err != nil {
			writeOAuthError(w, http.StatusInternalServerError, "server_error", "Failed to issue token")
			return
		}
		accessToken := "ackbar_at_" + accessRaw
		refreshToken := "ackbar_rt_" + refreshRaw

		if err := s.db.SaveOAuthTokenPairScoped(
			accessToken, refreshToken, familyID, rec.ClientID, rec.Scope, rec.Resource,
			rec.AllowedWorkspaces, rec.Label, rec.CredentialID,
			now+int64(oauthAccessTokenTTL.Seconds()),
			now+int64(oauthRefreshTokenTTL.Seconds()),
			now,
		); err != nil {
			writeOAuthError(w, http.StatusInternalServerError, "server_error", "Failed to store token")
			return
		}

		writeOAuthTokenResponse(w, accessToken, refreshToken, rec.Scope)

	case "refresh_token":
		rawRefresh := strings.TrimSpace(params["refresh_token"])
		clientID := strings.TrimSpace(params["client_id"])
		if rawRefresh == "" {
			writeOAuthError(w, http.StatusBadRequest, "invalid_request", "Missing refresh_token")
			return
		}

		newAccessRaw, err := randomOAuthHex(32)
		if err != nil {
			writeOAuthError(w, http.StatusInternalServerError, "server_error", "Failed to issue token")
			return
		}
		newRefreshRaw, err := randomOAuthHex(32)
		if err != nil {
			writeOAuthError(w, http.StatusInternalServerError, "server_error", "Failed to issue token")
			return
		}
		newAccess := "ackbar_at_" + newAccessRaw
		newRefresh := "ackbar_rt_" + newRefreshRaw

		tok, err := s.db.RotateOAuthRefreshToken(
			rawRefresh, newAccess, newRefresh,
			now+int64(oauthAccessTokenTTL.Seconds()),
			now+int64(oauthRefreshTokenTTL.Seconds()),
			now,
		)
		if err != nil {
			if errors.Is(err, ErrOAuthTokenInvalid) || errors.Is(err, ErrOAuthTokenExpired) || errors.Is(err, ErrOAuthTokenReused) {
				writeOAuthError(w, http.StatusBadRequest, "invalid_grant", err.Error())
				return
			}
			writeOAuthError(w, http.StatusInternalServerError, "server_error", "Failed to rotate refresh token")
			return
		}
		if clientID != "" && tok.ClientID != clientID {
			_ = s.db.RevokeOAuthToken(newRefresh)
			writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "Client mismatch")
			return
		}
		if reqResource := strings.TrimRight(strings.TrimSpace(params["resource"]), "/"); reqResource != "" {
			tokResource := strings.TrimRight(strings.TrimSpace(tok.Resource), "/")
			if !isValidMCPResource(s.publicOrigin(r), reqResource) || (tokResource != "" && reqResource != tokResource) {
				_ = s.db.RevokeOAuthToken(newRefresh)
				writeOAuthError(w, http.StatusBadRequest, "invalid_target", "Resource mismatch")
				return
			}
		}

		writeOAuthTokenResponse(w, newAccess, newRefresh, tok.Scope)

	default:
		writeOAuthError(w, http.StatusBadRequest, "unsupported_grant_type", fmt.Sprintf("Unsupported grant_type: %s", grantType))
	}
}

func writeOAuthTokenResponse(w http.ResponseWriter, accessToken, refreshToken, scope string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"access_token":  accessToken,
		"token_type":    "Bearer",
		"expires_in":    int(oauthAccessTokenTTL.Seconds()),
		"refresh_token": refreshToken,
		"scope":         scope,
	})
}

func (s *Server) handleOAuthRevoke(w http.ResponseWriter, r *http.Request) {
	if !s.requireOAuthEnabled(w) {
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST, OPTIONS")
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	params, err := parseOAuthParams(w, r)
	if err == nil {
		if tok := strings.TrimSpace(params["token"]); tok != "" {
			_ = s.db.RevokeOAuthToken(tok)
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(`{}`))
}

func isValidOAuthPathID(id string) bool {
	return id != "" && !strings.ContainsAny(id, "/?#\\") && !strings.Contains(id, "..")
}

func (s *Server) proxyOAuthAdminIfRemote(w http.ResponseWriter, r *http.Request, upstreamPath string) bool {
	targetHost := strings.TrimSpace(r.URL.Query().Get("host"))
	if targetHost == "" || s.isLocalHost(targetHost) {
		return false
	}
	if r.Header.Get("X-Ackbar-Proxied") != "" {
		writeOAuthError(w, http.StatusBadGateway, "proxy_loop", "Refusing to proxy an already-proxied request")
		return true
	}

	var target *HostRecord
	if s.db != nil {
		hosts, err := s.db.ListHosts()
		if err != nil {
			writeOAuthError(w, http.StatusInternalServerError, "server_error", "Failed to list hosts")
			return true
		}
		for _, h := range hosts {
			if h != nil && strings.EqualFold(h.Name, targetHost) {
				target = h
				break
			}
		}
		if target == nil {
			for _, h := range hosts {
				if h == nil {
					continue
				}
				if short := ShortRemoteHostIdentifier(h.Name); short != "" && strings.EqualFold(short, targetHost) {
					target = h
					break
				}
			}
		}
	}
	if target == nil || strings.TrimSpace(target.URL) == "" {
		writeOAuthError(w, http.StatusNotFound, "host_not_found", fmt.Sprintf("Host %q not found", targetHost))
		return true
	}

	parsedBase, err := url.Parse(strings.TrimSpace(target.URL))
	if err != nil || (parsedBase.Scheme != "http" && parsedBase.Scheme != "https") || parsedBase.Host == "" {
		writeOAuthError(w, http.StatusBadGateway, "invalid_host_url", fmt.Sprintf("Host %q has an invalid URL", targetHost))
		return true
	}
	parsedBase.RawQuery = ""
	parsedBase.Fragment = ""

	var bodyReader io.Reader
	if r.Body != nil {
		bodyBytes, err := io.ReadAll(io.LimitReader(r.Body, oauthMaxBodyBytes+1))
		if err != nil {
			writeOAuthError(w, http.StatusBadRequest, "invalid_request", "Failed to read request body")
			return true
		}
		if len(bodyBytes) > oauthMaxBodyBytes {
			writeOAuthError(w, http.StatusRequestEntityTooLarge, "request_too_large", "Request body exceeds maximum allowed size")
			return true
		}
		if len(bodyBytes) > 0 {
			bodyReader = bytes.NewReader(bodyBytes)
		}
	}

	q := r.URL.Query()
	q.Del("host")
	targetURL := strings.TrimRight(parsedBase.String(), "/") + upstreamPath
	if encoded := q.Encode(); encoded != "" {
		targetURL += "?" + encoded
	}

	outReq, err := http.NewRequestWithContext(r.Context(), r.Method, targetURL, bodyReader)
	if err != nil {
		writeOAuthError(w, http.StatusInternalServerError, "server_error", "Failed to construct proxy request")
		return true
	}
	outReq.Header.Set("X-Ackbar-Proxied", "1")
	if ct := strings.TrimSpace(r.Header.Get("Content-Type")); ct != "" {
		outReq.Header.Set("Content-Type", ct)
	}
	if tok := s.activeToken(); tok != "" {
		outReq.Header.Set("Authorization", "Bearer "+tok)
	}

	client := &http.Client{
		Timeout: 10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Do(outReq)
	if err != nil {
		writeOAuthError(w, http.StatusBadGateway, "upstream_unreachable", fmt.Sprintf("Failed to reach host %q: %v", targetHost, err))
		return true
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized {
		writeOAuthError(w, http.StatusBadGateway, "upstream_auth_failed", "Remote host rejected authentication; verify both hosts share the same ACKBAR_TOKEN")
		return true
	}

	ct := strings.TrimSpace(resp.Header.Get("Content-Type"))
	lowerCT := strings.ToLower(ct)
	if strings.HasPrefix(lowerCT, "application/json") || strings.HasPrefix(lowerCT, "text/plain") {
		w.Header().Set("Content-Type", ct)
	} else {
		w.Header().Set("Content-Type", "application/json")
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, io.LimitReader(resp.Body, oauthProxyMaxResponseBytes))
	return true
}

func (s *Server) handleOAuthRevokeAllTokens(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		w.Header().Set("Allow", "DELETE, OPTIONS")
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.proxyOAuthAdminIfRemote(w, r, "/v1/oauth/tokens") {
		return
	}
	if !s.requireOAuthEnabled(w) {
		return
	}
	clientID := strings.TrimSpace(r.URL.Query().Get("client_id"))
	revoked, err := s.db.RevokeAllOAuthTokens(clientID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"revoked": revoked,
	})
}

func parseMCPCredentialScopes(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return OAuthDefaultScopes, nil
	}
	hasRead := false
	hasControl := false
	for _, tok := range strings.Fields(trimmed) {
		switch tok {
		case OAuthScopeRead:
			hasRead = true
		case OAuthScopeControl:
			hasControl = true
			hasRead = true
		default:
			return "", fmt.Errorf("unsupported scope %q (supported: %s, %s)", tok, OAuthScopeRead, OAuthScopeControl)
		}
	}
	if !hasRead && !hasControl {
		return "", fmt.Errorf("scope cannot be empty")
	}
	if hasControl {
		return OAuthScopeRead + " " + OAuthScopeControl, nil
	}
	return OAuthScopeRead, nil
}

func (s *Server) resolveWorkspaceIDs(rawRefs []string) ([]string, error) {
	if len(rawRefs) == 0 {
		return []string{}, nil
	}
	workspaces, err := s.db.ListWorkspaces(false)
	if err != nil {
		return nil, fmt.Errorf("failed to list workspaces: %w", err)
	}
	byID := make(map[string]Workspace, len(workspaces))
	byLowerName := make(map[string][]Workspace, len(workspaces))
	for _, ws := range workspaces {
		byID[ws.ID] = ws
		key := strings.ToLower(strings.TrimSpace(ws.Name))
		byLowerName[key] = append(byLowerName[key], ws)
	}

	seen := make(map[string]bool, len(rawRefs))
	resolved := make([]string, 0, len(rawRefs))
	for _, raw := range rawRefs {
		ref := strings.TrimSpace(raw)
		if ref == "" {
			return nil, fmt.Errorf("allowed_workspaces entries cannot be empty")
		}
		var canonicalID string
		if ws, ok := byID[ref]; ok {
			canonicalID = ws.ID
		} else {
			matches := byLowerName[strings.ToLower(ref)]
			if len(matches) == 1 {
				canonicalID = matches[0].ID
			} else if len(matches) > 1 {
				return nil, fmt.Errorf("workspace name %q is ambiguous; pass workspace ID", ref)
			} else {
				return nil, fmt.Errorf("workspace %q not found", ref)
			}
		}
		if !seen[canonicalID] {
			seen[canonicalID] = true
			resolved = append(resolved, canonicalID)
		}
	}
	return resolved, nil
}

func (s *Server) handleMCPTokens(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		w.Header().Set("Allow", "GET, POST, OPTIONS")
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.proxyOAuthAdminIfRemote(w, r, "/v1/mcp/tokens") {
		return
	}
	if !s.requireOAuthEnabled(w) {
		return
	}
	switch r.Method {
	case http.MethodGet:
		creds, err := s.db.ListMCPCredentials()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(creds)

	case http.MethodPost:
		r.Body = http.MaxBytesReader(w, r.Body, oauthMaxBodyBytes)
		var req struct {
			Label             string   `json:"label"`
			Scope             string   `json:"scope"`
			AllowedWorkspaces []string `json:"allowed_workspaces"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "Invalid JSON payload", http.StatusBadRequest)
			return
		}
		label := strings.TrimSpace(req.Label)
		if label == "" || len([]rune(label)) > 100 {
			http.Error(w, "label is required and must be 1 to 100 characters", http.StatusBadRequest)
			return
		}
		scope, err := parseMCPCredentialScopes(req.Scope)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		allowedWS, err := s.resolveWorkspaceIDs(req.AllowedWorkspaces)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}

		tokenHex, err := randomOAuthHex(32)
		if err != nil {
			http.Error(w, "Failed to generate token", http.StatusInternalServerError)
			return
		}
		idHex, err := randomOAuthHex(16)
		if err != nil {
			http.Error(w, "Failed to generate credential ID", http.StatusInternalServerError)
			return
		}
		rawToken := "ackbar_mcp_" + tokenHex
		cred := &MCPCredential{
			ID:                "cred_" + idHex,
			TokenPrefix:       rawToken[:16],
			Label:             label,
			Scope:             scope,
			AllowedWorkspaces: allowedWS,
			Revoked:           false,
			CreatedAt:         time.Now().Unix(),
			LastUsedAt:        0,
		}
		if err := s.db.CreateMCPCredential(rawToken, cred); err != nil {
			http.Error(w, "Failed to persist credential", http.StatusInternalServerError)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"token":      rawToken,
			"credential": cred,
		})

	default:
		w.Header().Set("Allow", "GET, POST, OPTIONS")
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleMCPTokenByID(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		w.Header().Set("Allow", "DELETE, OPTIONS")
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	id := strings.TrimSpace(strings.TrimPrefix(r.URL.Path, "/v1/mcp/tokens/"))
	if !isValidOAuthPathID(id) {
		http.Error(w, "Invalid credential ID", http.StatusBadRequest)
		return
	}
	if s.proxyOAuthAdminIfRemote(w, r, "/v1/mcp/tokens/"+url.PathEscape(id)) {
		return
	}
	if !s.requireOAuthEnabled(w) {
		return
	}
	found, revokedOAuth, err := s.db.RevokeMCPCredential(id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if !found {
		http.Error(w, "Credential not found", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"revoked":              true,
		"id":                   id,
		"revoked_oauth_tokens": revokedOAuth,
	})
}

func (s *Server) handleOAuthGrants(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET, OPTIONS")
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.proxyOAuthAdminIfRemote(w, r, "/v1/oauth/grants") {
		return
	}
	if !s.requireOAuthEnabled(w) {
		return
	}
	grants, err := s.db.ListActiveOAuthGrants(time.Now().Unix())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(grants)
}

func (s *Server) handleOAuthGrantByID(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		w.Header().Set("Allow", "DELETE, OPTIONS")
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	familyID := strings.TrimSpace(strings.TrimPrefix(r.URL.Path, "/v1/oauth/grants/"))
	if !isValidOAuthPathID(familyID) {
		http.Error(w, "Invalid grant family ID", http.StatusBadRequest)
		return
	}
	if s.proxyOAuthAdminIfRemote(w, r, "/v1/oauth/grants/"+url.PathEscape(familyID)) {
		return
	}
	if !s.requireOAuthEnabled(w) {
		return
	}
	revoked, err := s.db.RevokeOAuthGrantFamily(familyID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if revoked == 0 {
		http.Error(w, "Grant not found", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"revoked":   revoked,
		"family_id": familyID,
	})
}
