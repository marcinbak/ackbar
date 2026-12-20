package daemon

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"ackbar/internal/mcp"
)

func pkceS256(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func extractCSRFToken(t *testing.T, htmlBody string) string {
	t.Helper()
	re := regexp.MustCompile(`name="csrf_token"\s+value="([0-9a-f]+)"`)
	m := re.FindStringSubmatch(htmlBody)
	if len(m) != 2 {
		t.Fatalf("failed to extract csrf_token from consent HTML")
	}
	return m[1]
}

func TestOAuthFailClosedWhenTokenUnset(t *testing.T) {
	t.Setenv("ACKBAR_TOKEN", "")
	db, err := InitDB(":memory:")
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	defer db.Close()

	srv := NewServer(db)
	srv.SetToken("")
	mux := srv.Mux()

	endpoints := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/.well-known/oauth-protected-resource"},
		{http.MethodGet, "/.well-known/oauth-protected-resource/v1/mcp"},
		{http.MethodGet, "/.well-known/oauth-authorization-server"},
		{http.MethodPost, "/oauth/register"},
		{http.MethodGet, "/oauth/authorize"},
		{http.MethodPost, "/oauth/token"},
		{http.MethodPost, "/oauth/revoke"},
	}

	for _, ep := range endpoints {
		req := httptest.NewRequest(ep.method, ep.path, nil)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s %s: expected 403 when ACKBAR_TOKEN unset, got %d", ep.method, ep.path, rec.Code)
		}
	}
}

func TestOAuthEndToEndFlowAndRevocation(t *testing.T) {
	t.Setenv("ACKBAR_TOKEN", "")
	db, err := InitDB(":memory:")
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	defer db.Close()

	const daemonToken = "super-secret-ackbar-token-42"
	srv := NewServer(db)
	srv.SetToken(daemonToken)
	srv.SetPublicURL("https://ackbar.example.com")
	mux := srv.Mux()

	// 1. Discovery endpoints
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/.well-known/oauth-protected-resource/v1/mcp", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("protected-resource: expected 200, got %d", rec.Code)
	}
	var prMeta map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &prMeta); err != nil {
		t.Fatalf("decode protected-resource: %v", err)
	}
	if prMeta["resource"] != "https://ackbar.example.com/v1/mcp" {
		t.Fatalf("unexpected resource: %v", prMeta["resource"])
	}

	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/.well-known/oauth-authorization-server", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("authorization-server: expected 200, got %d", rec.Code)
	}
	var asMeta map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &asMeta); err != nil {
		t.Fatalf("decode authorization-server: %v", err)
	}
	if asMeta["issuer"] != "https://ackbar.example.com" || asMeta["token_endpoint"] != "https://ackbar.example.com/oauth/token" {
		t.Fatalf("unexpected AS metadata: %v", asMeta)
	}

	// 2. Unauthenticated /v1/mcp returns 401 with WWW-Authenticate resource_metadata
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`)))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on /v1/mcp, got %d", rec.Code)
	}
	wwwAuth := rec.Header().Get("WWW-Authenticate")
	expectedMeta := `resource_metadata="https://ackbar.example.com/.well-known/oauth-protected-resource/v1/mcp"`
	if !strings.Contains(wwwAuth, expectedMeta) {
		t.Fatalf("WWW-Authenticate missing resource_metadata: %q", wwwAuth)
	}

	// 3. Dynamic Client Registration: reject invalid redirect URI, accept valid HTTPS URI
	badDCR := httptest.NewRequest(http.MethodPost, "/oauth/register", strings.NewReader(`{"client_name":"Bad","redirect_uris":["http://evil.example.com/cb"]}`))
	badDCR.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, badDCR)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for non-localhost http redirect URI, got %d", rec.Code)
	}

	redirectURI := "https://claude.ai/api/mcp/auth_callback"
	dcrBody := `{"client_name":"Claude Web","redirect_uris":["` + redirectURI + `"],"token_endpoint_auth_method":"none"}`
	dcrReq := httptest.NewRequest(http.MethodPost, "/oauth/register", strings.NewReader(dcrBody))
	dcrReq.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, dcrReq)
	if rec.Code != http.StatusCreated {
		t.Fatalf("DCR: expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	var dcrResp struct {
		ClientID string `json:"client_id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &dcrResp); err != nil || !strings.HasPrefix(dcrResp.ClientID, "ackbar_cli_") {
		t.Fatalf("unexpected DCR response: %s", rec.Body.String())
	}

	verifier := "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-._~"
	challenge := pkceS256(verifier)

	// 4. Authorize GET: invalid redirect_uri returns 400 without redirecting
	badAuthURL := "/oauth/authorize?response_type=code&client_id=" + url.QueryEscape(dcrResp.ClientID) +
		"&redirect_uri=" + url.QueryEscape("https://evil.example.com/cb") +
		"&code_challenge=" + url.QueryEscape(challenge) + "&code_challenge_method=S256"
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, badAuthURL, nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on unregistered redirect_uri, got %d", rec.Code)
	}

	// Valid Authorize GET renders consent HTML with CSRF cookie & CSP
	authQuery := url.Values{
		"response_type":         {"code"},
		"client_id":             {dcrResp.ClientID},
		"redirect_uri":          {redirectURI},
		"scope":                 {"ackbar:read ackbar:control"},
		"state":                 {"xyz-state"},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/oauth/authorize?"+authQuery.Encode(), nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /oauth/authorize: expected 200, got %d", rec.Code)
	}
	if !strings.Contains(rec.Header().Get("Content-Security-Policy"), "default-src 'none'") {
		t.Fatalf("missing CSP header on consent page: %q", rec.Header().Get("Content-Security-Policy"))
	}
	csrfCookies := rec.Result().Cookies()
	if len(csrfCookies) == 0 {
		t.Fatalf("expected CSRF cookie on GET /oauth/authorize")
	}
	csrfCookie := csrfCookies[0]
	csrfToken := extractCSRFToken(t, rec.Body.String())

	// 5. Authorize POST: CSRF mismatch rejected with 403
	postForm := func(vals url.Values, cookie *http.Cookie) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/oauth/authorize", strings.NewReader(vals.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if cookie != nil {
			req.AddCookie(cookie)
		}
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, req)
		return rr
	}

	formVals := url.Values{
		"client_id":             {dcrResp.ClientID},
		"redirect_uri":          {redirectURI},
		"response_type":         {"code"},
		"state":                 {"xyz-state"},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
		"scope":                 {"ackbar:read ackbar:control"},
		"csrf_token":            {"wrong-csrf"},
		"token":                 {daemonToken},
		"action":                {"approve"},
	}
	rec = postForm(formVals, csrfCookie)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on CSRF mismatch, got %d", rec.Code)
	}

	// Wrong ACKBAR_TOKEN rejected with 401 and fresh CSRF issued
	formVals.Set("csrf_token", csrfToken)
	formVals.Set("token", "wrong-token")
	rec = postForm(formVals, csrfCookie)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on wrong token, got %d", rec.Code)
	}
	csrfCookie = rec.Result().Cookies()[0]
	csrfToken = extractCSRFToken(t, rec.Body.String())

	// Deny action redirects with error=access_denied
	formVals.Set("csrf_token", csrfToken)
	formVals.Set("action", "deny")
	rec = postForm(formVals, csrfCookie)
	if rec.Code != http.StatusFound {
		t.Fatalf("expected 302 on deny, got %d", rec.Code)
	}
	loc, _ := url.Parse(rec.Header().Get("Location"))
	if loc.Query().Get("error") != "access_denied" || loc.Query().Get("state") != "xyz-state" {
		t.Fatalf("unexpected deny redirect: %s", loc.String())
	}

	// Helper to run fresh GET + valid POST authorize and return auth code
	issueAuthCode := func(scope string) string {
		q := url.Values{
			"response_type":         {"code"},
			"client_id":             {dcrResp.ClientID},
			"redirect_uri":          {redirectURI},
			"scope":                 {scope},
			"state":                 {"st1"},
			"code_challenge":        {challenge},
			"code_challenge_method": {"S256"},
		}
		gr := httptest.NewRecorder()
		mux.ServeHTTP(gr, httptest.NewRequest(http.MethodGet, "/oauth/authorize?"+q.Encode(), nil))
		ck := gr.Result().Cookies()[0]
		tok := extractCSRFToken(t, gr.Body.String())

		pv := url.Values{
			"client_id":             {dcrResp.ClientID},
			"redirect_uri":          {redirectURI},
			"response_type":         {"code"},
			"state":                 {"st1"},
			"code_challenge":        {challenge},
			"code_challenge_method": {"S256"},
			"scope":                 {scope},
			"csrf_token":            {tok},
			"token":                 {daemonToken},
			"action":                {"approve"},
		}
		pr := postForm(pv, ck)
		if pr.Code != http.StatusFound {
			t.Fatalf("expected 302 on approve, got %d: %s", pr.Code, pr.Body.String())
		}
		u, _ := url.Parse(pr.Header().Get("Location"))
		code := u.Query().Get("code")
		if code == "" {
			t.Fatalf("missing code in redirect: %s", u.String())
		}
		return code
	}

	// 6. PKCE failure rejected (and consumes code)
	code1 := issueAuthCode("ackbar:read ackbar:control")
	tokVals := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code1},
		"client_id":     {dcrResp.ClientID},
		"redirect_uri":  {redirectURI},
		"code_verifier": {"wrong-verifier-that-is-at-least-43-characters-long-12345"},
	}
	req := httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(tokVals.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on PKCE mismatch, got %d", rec.Code)
	}

	// 7. Valid token exchange
	code2 := issueAuthCode("ackbar:read ackbar:control")
	tokVals.Set("code", code2)
	tokVals.Set("code_verifier", verifier)
	req = httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(tokVals.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("token exchange: expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("expected Cache-Control: no-store on token response")
	}
	var tokResp struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		TokenType    string `json:"token_type"`
		ExpiresIn    int    `json:"expires_in"`
		Scope        string `json:"scope"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &tokResp); err != nil {
		t.Fatalf("decode token response: %v", err)
	}
	if tokResp.AccessToken == "" || tokResp.RefreshToken == "" || tokResp.TokenType != "Bearer" || tokResp.ExpiresIn != 3600 {
		t.Fatalf("unexpected token response: %+v", tokResp)
	}

	// Verify plaintext secrets are never stored in SQLite
	var rawMatch int
	_ = db.db.QueryRow(`SELECT COUNT(*) FROM oauth_tokens WHERE token_hash = ? OR token_hash = ?`, tokResp.AccessToken, tokResp.RefreshToken).Scan(&rawMatch)
	if rawMatch != 0 {
		t.Fatalf("plaintext token found in oauth_tokens table")
	}

	// 8. Refresh token rotation
	refVals := url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {tokResp.RefreshToken},
		"client_id":     {dcrResp.ClientID},
	}
	req = httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(refVals.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("refresh rotation: expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var rotated struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &rotated)
	if rotated.AccessToken == tokResp.AccessToken || rotated.RefreshToken == tokResp.RefreshToken {
		t.Fatalf("expected rotated tokens to differ from originals")
	}

	// Replay old refresh token -> triggers family revocation!
	req = httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(refVals.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on refresh token reuse, got %d", rec.Code)
	}

	// Newly rotated access token must now be revoked too!
	mcpPing := httptest.NewRequest(http.MethodPost, "/v1/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	mcpPing.Header.Set("Authorization", "Bearer "+rotated.AccessToken)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, mcpPing)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 after refresh family revocation, got %d", rec.Code)
	}

	// 9. POST /oauth/revoke and DELETE /v1/oauth/tokens
	code3 := issueAuthCode("ackbar:read")
	tokVals.Set("code", code3)
	req = httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(tokVals.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	var tok3 struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &tok3)

	// Revoke access token via /oauth/revoke
	revReq := httptest.NewRequest(http.MethodPost, "/oauth/revoke", strings.NewReader(url.Values{"token": {tok3.AccessToken}}.Encode()))
	revReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, revReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /oauth/revoke: expected 200, got %d", rec.Code)
	}

	// OAuth token cannot call DELETE /v1/oauth/tokens
	delWithOAuth := httptest.NewRequest(http.MethodDelete, "/v1/oauth/tokens", nil)
	delWithOAuth.Header.Set("Authorization", "Bearer "+tok3.AccessToken)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, delWithOAuth)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for OAuth token on DELETE /v1/oauth/tokens, got %d", rec.Code)
	}

	// Static ACKBAR_TOKEN can revoke all remaining tokens via DELETE /v1/oauth/tokens
	delReq := httptest.NewRequest(http.MethodDelete, "/v1/oauth/tokens", nil)
	delReq.Header.Set("Authorization", "Bearer "+daemonToken)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, delReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE /v1/oauth/tokens: expected 200, got %d", rec.Code)
	}
	var delResp struct {
		Revoked int64 `json:"revoked"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &delResp)
	if delResp.Revoked < 1 {
		t.Fatalf("expected at least 1 revoked token, got %d", delResp.Revoked)
	}
}

func TestOAuthScopeEnforcementAndRouteConfinement(t *testing.T) {
	t.Setenv("ACKBAR_TOKEN", "")
	db, err := InitDB(":memory:")
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	defer db.Close()

	const daemonToken = "static-daemon-secret-99"
	srv := NewServer(db)
	srv.SetToken(daemonToken)

	// Use a real httptest.Server so internal loopback calls inside handleMCP hit this daemon.
	ts := httptest.NewServer(srv.Mux())
	defer ts.Close()

	// Seed a read-only OAuth access token directly in DB for scope testing
	readToken := "ackbar_at_readonly_test_token"
	controlToken := "ackbar_at_control_test_token"
	now := int64(4102444800) // far future year 2100
	if err := db.SaveOAuthTokenPair(readToken, "ackbar_rt_ro", "fam1", "cli1", OAuthScopeRead, "", now, now, 1); err != nil {
		t.Fatalf("SaveOAuthTokenPair read: %v", err)
	}
	if err := db.SaveOAuthTokenPair(controlToken, "ackbar_rt_ctrl", "fam2", "cli1", OAuthDefaultScopes, "", now, now, 1); err != nil {
		t.Fatalf("SaveOAuthTokenPair control: %v", err)
	}

	callMCP := func(bearer string, payload any) (*http.Response, []byte) {
		raw, _ := json.Marshal(payload)
		req, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/mcp", bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+bearer)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("HTTP call failed: %v", err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return resp, body
	}

	// 1. Read-only token: tools/list returns ONLY read-only tools
	resp, body := callMCP(readToken, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("tools/list with read token: expected 200, got %d: %s", resp.StatusCode, string(body))
	}
	var listResp struct {
		Result mcp.ListToolsResult `json:"result"`
	}
	if err := json.Unmarshal(body, &listResp); err != nil {
		t.Fatalf("unmarshal tools/list: %v", err)
	}
	if len(listResp.Result.Tools) != 10 {
		t.Fatalf("expected 10 read-only tools, got %d", len(listResp.Result.Tools))
	}
	for _, tool := range listResp.Result.Tools {
		if !mcp.IsReadOnlyTool(tool.Name) {
			t.Errorf("non-read-only tool %q leaked to read-only token", tool.Name)
		}
	}

	// 2. Read-only token: read-only tools/call (list_sessions, list_hosts) succeeds via internal loopback
	for _, toolName := range []string{"list_sessions", "list_hosts"} {
		resp, body = callMCP(readToken, map[string]any{
			"jsonrpc": "2.0",
			"id":      2,
			"method":  "tools/call",
			"params":  map[string]any{"name": toolName, "arguments": map[string]any{}},
		})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("tools/call %s: expected 200, got %d", toolName, resp.StatusCode)
		}
		var callResp struct {
			Result mcp.CallToolResult `json:"result"`
		}
		if err := json.Unmarshal(body, &callResp); err != nil {
			t.Fatalf("unmarshal %s: %v", toolName, err)
		}
		if callResp.Result.IsError {
			t.Fatalf("expected %s to succeed with read-only token, got error: %+v", toolName, callResp.Result.Content)
		}
	}

	// 3. Read-only token: mutating tools/call (spawn_session, control_session) rejected
	for _, toolName := range []string{"spawn_session", "control_session"} {
		resp, body = callMCP(readToken, map[string]any{
			"jsonrpc": "2.0",
			"id":      3,
			"method":  "tools/call",
			"params":  map[string]any{"name": toolName, "arguments": map[string]any{}},
		})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("tools/call %s: expected 200 JSON-RPC envelope, got %d", toolName, resp.StatusCode)
		}
		var callResp struct {
			Result mcp.CallToolResult `json:"result"`
		}
		_ = json.Unmarshal(body, &callResp)
		if !callResp.Result.IsError || len(callResp.Result.Content) == 0 || !strings.Contains(callResp.Result.Content[0].Text, "insufficient_scope") {
			t.Fatalf("expected insufficient_scope error for %s, got: %s", toolName, string(body))
		}
	}

	// 4. Control token: tools/list returns all 23 tools
	resp, body = callMCP(controlToken, map[string]any{"jsonrpc": "2.0", "id": 4, "method": "tools/list"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("tools/list with control token: expected 200, got %d", resp.StatusCode)
	}
	var fullList struct {
		Result mcp.ListToolsResult `json:"result"`
	}
	_ = json.Unmarshal(body, &fullList)
	if len(fullList.Result.Tools) != 23 {
		t.Fatalf("expected 23 tools for control token, got %d", len(fullList.Result.Tools))
	}

	// 5. Route confinement: OAuth tokens (both read and control) rejected with 401 on non-MCP routes
	for _, tok := range []string{readToken, controlToken} {
		for _, ep := range []struct{ method, path string }{
			{http.MethodPost, "/v1/shutdown"},
			{http.MethodPost, "/v1/sessions/spawn"},
			{http.MethodGet, "/v1/sessions"},
		} {
			req, _ := http.NewRequest(ep.method, ts.URL+ep.path, nil)
			req.Header.Set("Authorization", "Bearer "+tok)
			r, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatalf("request %s %s: %v", ep.method, ep.path, err)
			}
			_ = r.Body.Close()
			if r.StatusCode != http.StatusUnauthorized {
				t.Errorf("expected 401 for OAuth token on %s %s, got %d", ep.method, ep.path, r.StatusCode)
			}
		}
	}
}

func TestOAuthHardeningFixes(t *testing.T) {
	t.Setenv("ACKBAR_TOKEN", "")
	t.Setenv("ACKBAR_PUBLIC_URL", "")
	db, err := InitDB(":memory:")
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	defer db.Close()

	const daemonToken = "hardening-secret-token"
	srv := NewServer(db)
	srv.SetToken(daemonToken)
	srv.SetPublicURL("https://mcp.example.com")
	mux := srv.Mux()

	// 1 & 2. Discovery Cache-Control: no-store and token_endpoint_auth_methods_supported == ["none"]
	for _, path := range []string{"/.well-known/oauth-protected-resource/v1/mcp", "/.well-known/oauth-authorization-server"} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: expected 200, got %d", path, rec.Code)
		}
		if rec.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s: expected Cache-Control: no-store, got %q", path, rec.Header().Get("Cache-Control"))
		}
		if path == "/.well-known/oauth-authorization-server" {
			var meta struct {
				AuthMethods []string `json:"token_endpoint_auth_methods_supported"`
			}
			_ = json.Unmarshal(rec.Body.Bytes(), &meta)
			if len(meta.AuthMethods) != 1 || meta.AuthMethods[0] != "none" {
				t.Fatalf("expected token_endpoint_auth_methods_supported=[\"none\"], got %v", meta.AuthMethods)
			}
		}
	}

	// 2b. DCR rejects client_secret_post
	badAuthMethod := httptest.NewRequest(http.MethodPost, "/oauth/register", strings.NewReader(`{"client_name":"C","redirect_uris":["https://claude.ai/cb"],"token_endpoint_auth_method":"client_secret_post"}`))
	badAuthMethod.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, badAuthMethod)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for client_secret_post, got %d", rec.Code)
	}

	// Register valid client
	dcrReq := httptest.NewRequest(http.MethodPost, "/oauth/register", strings.NewReader(`{"client_name":"Claude","redirect_uris":["https://claude.ai/api/mcp/auth_callback"]}`))
	dcrReq.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, dcrReq)
	if rec.Code != http.StatusCreated {
		t.Fatalf("DCR failed: %d", rec.Code)
	}
	var dcr struct {
		ClientID string `json:"client_id"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &dcr)

	verifier := "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-._~"
	challenge := pkceS256(verifier)
	redirectURI := "https://claude.ai/api/mcp/auth_callback"

	// 1 & 9. Consent CSP includes redirect_uri origin; Approve appears before Deny in DOM
	authQ := url.Values{
		"response_type":         {"code"},
		"client_id":             {dcr.ClientID},
		"redirect_uri":          {redirectURI},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
		"resource":              {"https://mcp.example.com/v1/mcp"},
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/oauth/authorize?"+authQ.Encode(), nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /oauth/authorize: expected 200, got %d", rec.Code)
	}
	csp := rec.Header().Get("Content-Security-Policy")
	if strings.Contains(csp, "form-action") {
		t.Fatalf("CSP must omit form-action so multi-hop OAuth callback redirects succeed: %q", csp)
	}
	if !strings.Contains(csp, "default-src 'none'") || !strings.Contains(csp, "frame-ancestors 'none'") {
		t.Fatalf("CSP missing baseline directives: %q", csp)
	}
	htmlBody := rec.Body.String()
	approveIdx := strings.Index(htmlBody, `value="approve"`)
	denyIdx := strings.Index(htmlBody, `value="deny"`)
	if approveIdx < 0 || denyIdx < 0 || approveIdx > denyIdx {
		t.Fatalf("expected Approve button before Deny in DOM order (approve=%d deny=%d)", approveIdx, denyIdx)
	}
	csrfCookie := rec.Result().Cookies()[0]
	csrfTok := extractCSRFToken(t, htmlBody)

	// 7. POST /oauth/authorize ignores token in URL query string (PostFormValue only)
	postVals := url.Values{
		"client_id":             {dcr.ClientID},
		"redirect_uri":          {redirectURI},
		"response_type":         {"code"},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
		"scope":                 {"ackbar:read"},
		"resource":              {"https://mcp.example.com/v1/mcp"},
		"csrf_token":            {csrfTok},
		"action":                {"approve"},
	}
	qsTokenReq := httptest.NewRequest(http.MethodPost, "/oauth/authorize?token="+url.QueryEscape(daemonToken), strings.NewReader(postVals.Encode()))
	qsTokenReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	qsTokenReq.AddCookie(csrfCookie)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, qsTokenReq)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 when token supplied only in query string, got %d", rec.Code)
	}

	// 10. RFC 8707 resource validation in authorize, token, and authMiddleware
	badResQ := url.Values{
		"response_type":         {"code"},
		"client_id":             {dcr.ClientID},
		"redirect_uri":          {redirectURI},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
		"resource":              {"https://evil.example.com/v1/mcp"},
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/oauth/authorize?"+badResQ.Encode(), nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for mismatched resource on authorize, got %d", rec.Code)
	}

	// Approve with valid resource, then exchange with mismatched resource -> 400 invalid_target
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/oauth/authorize?"+authQ.Encode(), nil))
	csrfCookie = rec.Result().Cookies()[0]
	csrfTok = extractCSRFToken(t, rec.Body.String())
	postVals.Set("csrf_token", csrfTok)
	postVals.Set("token", daemonToken)
	okPost := httptest.NewRequest(http.MethodPost, "/oauth/authorize", strings.NewReader(postVals.Encode()))
	okPost.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	okPost.AddCookie(csrfCookie)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, okPost)
	if rec.Code != http.StatusFound {
		t.Fatalf("expected 302 on valid approve, got %d", rec.Code)
	}
	loc, _ := url.Parse(rec.Header().Get("Location"))
	code := loc.Query().Get("code")

	badTokVals := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"client_id":     {dcr.ClientID},
		"redirect_uri":  {redirectURI},
		"code_verifier": {verifier},
		"resource":      {"https://evil.example.com/v1/mcp"},
	}
	tokReq := httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(badTokVals.Encode()))
	tokReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, tokReq)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "invalid_target") {
		t.Fatalf("expected 400 invalid_target on mismatched token resource, got %d: %s", rec.Code, rec.Body.String())
	}

	// Token bound to foreign resource in DB is rejected by authMiddleware with 401
	foreignTok := "ackbar_at_foreign_resource_tok"
	now := time.Now().Unix()
	if err := db.SaveOAuthTokenPair(foreignTok, "ackbar_rt_foreign", "fam-foreign", dcr.ClientID, OAuthScopeRead, "https://other.example.com/v1/mcp", now+3600, now+7200, now); err != nil {
		t.Fatalf("SaveOAuthTokenPair: %v", err)
	}
	mcpReq := httptest.NewRequest(http.MethodPost, "/v1/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	mcpReq.Header.Set("Authorization", "Bearer "+foreignTok)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, mcpReq)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for token bound to foreign resource, got %d", rec.Code)
	}

	// 6. Rate-limit GET /oauth/authorize after 30 req/min
	for i := 0; i < 31; i++ {
		r := httptest.NewRequest(http.MethodGet, "/oauth/authorize?"+authQ.Encode(), nil)
		r.RemoteAddr = "198.51.100.10:12345"
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, r)
		if i < 30 && rr.Code != http.StatusOK {
			t.Fatalf("GET authorize attempt %d: expected 200, got %d", i, rr.Code)
		}
		if i == 30 && rr.Code != http.StatusTooManyRequests {
			t.Fatalf("GET authorize attempt 31: expected 429, got %d", rr.Code)
		}
	}
}

func TestOAuthPublicOriginAndProxyClientIP(t *testing.T) {
	t.Setenv("ACKBAR_PUBLIC_URL", "")
	db, err := InitDB(":memory:")
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	defer db.Close()
	srv := NewServer(db)

	// Loopback proxy: trusts rightmost X-Forwarded-Proto
	r1 := httptest.NewRequest(http.MethodGet, "http://ackbar.example.com/v1/mcp", nil)
	r1.RemoteAddr = "127.0.0.1:54321"
	r1.Header.Set("X-Forwarded-Proto", "http, https")
	if got := srv.publicOrigin(r1); got != "https://ackbar.example.com" {
		t.Fatalf("expected https://ackbar.example.com, got %q", got)
	}

	// Non-loopback RemoteAddr: ignores spoofed X-Forwarded-Proto
	r2 := httptest.NewRequest(http.MethodGet, "http://ackbar.example.com/v1/mcp", nil)
	r2.RemoteAddr = "203.0.113.5:54321"
	r2.Header.Set("X-Forwarded-Proto", "https")
	if got := srv.publicOrigin(r2); got != "http://ackbar.example.com" {
		t.Fatalf("expected http://ackbar.example.com for non-loopback, got %q", got)
	}

	// Invalid Host header falls back to 127.0.0.1:7777
	r3 := httptest.NewRequest(http.MethodGet, "/v1/mcp", nil)
	r3.RemoteAddr = "127.0.0.1:54321"
	r3.Host = "evil.com/path"
	if got := srv.publicOrigin(r3); got != "http://127.0.0.1:7777" {
		t.Fatalf("expected fallback origin on invalid Host, got %q", got)
	}

	// Proxy-aware requestClientIP
	p1 := httptest.NewRequest(http.MethodPost, "/oauth/token", nil)
	p1.RemoteAddr = "127.0.0.1:1111"
	p1.Header.Set("CF-Connecting-IP", "198.51.100.77")
	p1.Header.Set("X-Forwarded-For", "198.51.100.1, 198.51.100.2")
	if got := requestClientIP(p1); got != "198.51.100.77" {
		t.Fatalf("expected CF-Connecting-IP 198.51.100.77, got %q", got)
	}

	p2 := httptest.NewRequest(http.MethodPost, "/oauth/token", nil)
	p2.RemoteAddr = "127.0.0.1:1111"
	p2.Header.Set("X-Forwarded-For", "198.51.100.1, 198.51.100.2, 127.0.0.1")
	if got := requestClientIP(p2); got != "198.51.100.2" {
		t.Fatalf("expected rightmost non-loopback XFF 198.51.100.2, got %q", got)
	}

	p3 := httptest.NewRequest(http.MethodPost, "/oauth/token", nil)
	p3.RemoteAddr = "203.0.113.9:4444"
	p3.Header.Set("CF-Connecting-IP", "198.51.100.77")
	if got := requestClientIP(p3); got != "203.0.113.9" {
		t.Fatalf("expected RemoteAddr IP 203.0.113.9 for non-loopback, got %q", got)
	}
}

func TestOAuthClientEvictionProtectsActiveClientsAndRateLimiterCap(t *testing.T) {
	db, err := InitDB(":memory:")
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	defer db.Close()

	now := time.Now().Unix()
	c1 := &OAuthClient{ClientID: "cli_active", ClientName: "Active", RedirectURIs: []string{"https://claude.ai/cb"}, TokenEndpointAuthMethod: "none", CreatedAt: now - 100}
	c2 := &OAuthClient{ClientID: "cli_idle", ClientName: "Idle", RedirectURIs: []string{"https://claude.ai/cb"}, TokenEndpointAuthMethod: "none", CreatedAt: now - 50}
	if err := db.SaveOAuthClient(c1, 2, now); err != nil {
		t.Fatalf("SaveOAuthClient c1: %v", err)
	}
	if err := db.SaveOAuthClient(c2, 2, now); err != nil {
		t.Fatalf("SaveOAuthClient c2: %v", err)
	}
	// Give c1 an active unrevoked unexpired token
	if err := db.SaveOAuthTokenPair("at1", "rt1", "fam1", c1.ClientID, OAuthScopeRead, "", now+3600, now+7200, now); err != nil {
		t.Fatalf("SaveOAuthTokenPair: %v", err)
	}

	// Inserting c3 with maxClients=2 must evict c2 (idle), NOT c1 (active even though older)
	c3 := &OAuthClient{ClientID: "cli_new", ClientName: "New", RedirectURIs: []string{"https://claude.ai/cb"}, TokenEndpointAuthMethod: "none", CreatedAt: now}
	if err := db.SaveOAuthClient(c3, 2, now); err != nil {
		t.Fatalf("SaveOAuthClient c3: %v", err)
	}
	if got, _ := db.GetOAuthClient(c1.ClientID); got == nil {
		t.Fatalf("active client %s was evicted", c1.ClientID)
	}
	if got, _ := db.GetOAuthClient(c2.ClientID); got != nil {
		t.Fatalf("idle client %s should have been evicted", c2.ClientID)
	}

	// Give c3 an active token too; inserting c4 must return ErrOAuthClientCapacity
	if err := db.SaveOAuthTokenPair("at3", "rt3", "fam3", c3.ClientID, OAuthScopeRead, "", now+3600, now+7200, now); err != nil {
		t.Fatalf("SaveOAuthTokenPair c3: %v", err)
	}
	c4 := &OAuthClient{ClientID: "cli_overflow", ClientName: "Overflow", RedirectURIs: []string{"https://claude.ai/cb"}, TokenEndpointAuthMethod: "none", CreatedAt: now + 1}
	if err := db.SaveOAuthClient(c4, 2, now); !errors.Is(err, ErrOAuthClientCapacity) {
		t.Fatalf("expected ErrOAuthClientCapacity, got %v", err)
	}

	// Rate limiter hard cap at 4096 active keys routes unseen IPs to overflow bucket
	lim := newOAuthRateLimiter()
	for i := 0; i < 4096; i++ {
		lim.allow("tok", fmt.Sprintf("10.0.%d.%d", i/256, i%256), 10, time.Minute)
	}
	lim.allow("tok", "198.51.100.200", 1, time.Minute)
	if lim.allow("tok", "198.51.100.201", 1, time.Minute) {
		t.Fatalf("expected overflow bucket to enforce limit across unseen IPs when map at cap")
	}
	if len(lim.entries) > 4097 {
		t.Fatalf("rate limiter map exceeded hard cap: %d", len(lim.entries))
	}
}

func TestOAuthAuthorizeCSRF_CookielessDoubleGetAndOriginChecks(t *testing.T) {
	t.Setenv("ACKBAR_TOKEN", "")
	t.Setenv("ACKBAR_PUBLIC_URL", "")
	const masterToken = "csrf-fix-master-token"

	db, err := InitDB(":memory:")
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	defer db.Close()
	srv := NewServer(db)
	srv.SetToken(masterToken)
	srv.SetPublicURL("https://mcp.example.com")
	handler := srv.Mux()

	regReq := httptest.NewRequest(http.MethodPost, "/oauth/register", strings.NewReader(`{
		"client_name": "Claude Mobile",
		"redirect_uris": ["https://claude.ai/api/mcp/auth_callback"],
		"token_endpoint_auth_method": "none"
	}`))
	regReq.Header.Set("Content-Type", "application/json")
	regRec := httptest.NewRecorder()
	handler.ServeHTTP(regRec, regReq)
	if regRec.Code != http.StatusCreated {
		t.Fatalf("register failed: %d", regRec.Code)
	}
	var regResp map[string]any
	_ = json.Unmarshal(regRec.Body.Bytes(), &regResp)
	clientID := regResp["client_id"].(string)

	challenge := pkceS256("verifier-cookieless-12345678901234567890")
	authQuery := url.Values{
		"response_type":         {"code"},
		"client_id":             {clientID},
		"redirect_uri":          {"https://claude.ai/api/mcp/auth_callback"},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
		"state":                 {"st-1"},
	}.Encode()

	// 1. Two GETs (simulating Safari/iOS prefetch overwriting cookie); submitting first form without any cookie succeeds.
	get1 := httptest.NewRecorder()
	handler.ServeHTTP(get1, httptest.NewRequest(http.MethodGet, "/oauth/authorize?"+authQuery, nil))
	if get1.Code != http.StatusOK {
		t.Fatalf("GET 1 expected 200, got %d", get1.Code)
	}
	csrf1 := extractCSRFToken(t, get1.Body.String())

	get2 := httptest.NewRecorder()
	handler.ServeHTTP(get2, httptest.NewRequest(http.MethodGet, "/oauth/authorize?"+authQuery, nil))
	if get2.Code != http.StatusOK {
		t.Fatalf("GET 2 expected 200, got %d", get2.Code)
	}
	csrf2 := extractCSRFToken(t, get2.Body.String())

	baseForm := func(csrf, chal string) url.Values {
		return url.Values{
			"client_id":             {clientID},
			"redirect_uri":          {"https://claude.ai/api/mcp/auth_callback"},
			"response_type":         {"code"},
			"state":                 {"st-1"},
			"code_challenge":        {chal},
			"code_challenge_method": {"S256"},
			"csrf_token":            {csrf},
			"scope":                 {OAuthScopeRead},
			"token":                 {masterToken},
			"action":                {"approve"},
		}
	}

	// 2. Cross-origin Origin header rejected with 403 without consuming csrf1
	badOrigin := httptest.NewRequest(http.MethodPost, "/oauth/authorize", strings.NewReader(baseForm(csrf1, challenge).Encode()))
	badOrigin.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	badOrigin.Header.Set("Origin", "https://evil.example")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, badOrigin)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-origin POST, got %d", rec.Code)
	}

	// 3. Cross-site Sec-Fetch-Site header rejected with 403
	badSFS := httptest.NewRequest(http.MethodPost, "/oauth/authorize", strings.NewReader(baseForm(csrf1, challenge).Encode()))
	badSFS.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	badSFS.Header.Set("Sec-Fetch-Site", "cross-site")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, badSFS)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-site Sec-Fetch-Site, got %d", rec.Code)
	}

	// 4. Mismatched code_challenge binding rejected with 403
	badBind := httptest.NewRequest(http.MethodPost, "/oauth/authorize", strings.NewReader(baseForm(csrf1, pkceS256("different-verifier")).Encode()))
	badBind.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	badBind.Header.Set("Origin", "https://mcp.example.com")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, badBind)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for CSRF binding mismatch, got %d", rec.Code)
	}

	// 5. Same-origin POST with csrf1 and NO cookie succeeds (fixes mobile WebView + double-GET)
	okReq := httptest.NewRequest(http.MethodPost, "/oauth/authorize", strings.NewReader(baseForm(csrf1, challenge).Encode()))
	okReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	okReq.Header.Set("Origin", "https://mcp.example.com")
	okReq.Header.Set("Sec-Fetch-Site", "same-origin")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, okReq)
	if rec.Code != http.StatusFound {
		t.Fatalf("expected 302 for cookieless same-origin POST with csrf1, got %d (%s)", rec.Code, rec.Body.String())
	}

	// 6. Replaying csrf1 fails (single-use), while csrf2 from second GET still works
	replayReq := httptest.NewRequest(http.MethodPost, "/oauth/authorize", strings.NewReader(baseForm(csrf1, challenge).Encode()))
	replayReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	replayReq.Header.Set("Origin", "https://mcp.example.com")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, replayReq)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on csrf1 replay, got %d", rec.Code)
	}

	okReq2 := httptest.NewRequest(http.MethodPost, "/oauth/authorize", strings.NewReader(baseForm(csrf2, challenge).Encode()))
	okReq2.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	okReq2.Header.Set("Origin", "https://mcp.example.com")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, okReq2)
	if rec.Code != http.StatusFound {
		t.Fatalf("expected 302 for csrf2, got %d", rec.Code)
	}
}

func TestMCPCredentialsCRUDAndGrantManagement(t *testing.T) {
	t.Setenv("ACKBAR_TOKEN", "")
	db, err := InitDB(":memory:")
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	defer db.Close()

	wsPersonal := &Workspace{ID: "ws_personal", Name: "Personal"}
	if err := db.CreateWorkspace(wsPersonal); err != nil {
		t.Fatalf("CreateWorkspace Personal: %v", err)
	}
	wsWork := &Workspace{ID: "ws_work", Name: "Work"}
	if err := db.CreateWorkspace(wsWork); err != nil {
		t.Fatalf("CreateWorkspace Work: %v", err)
	}

	const daemonToken = "master-admin-token-777"
	srv := NewServer(db)
	srv.SetToken(daemonToken)
	srv.SetPublicURL("https://ackbar.example.com")
	mux := srv.Mux()

	// 1. Validation errors on POST /v1/mcp/tokens
	for _, body := range []string{
		`{"label":"","scope":"ackbar:read"}`,
		`{"label":"Bad Scope","scope":"ackbar:admin"}`,
		`{"label":"Unknown WS","scope":"ackbar:read","allowed_workspaces":["ws_nonexistent"]}`,
	} {
		req := httptest.NewRequest(http.MethodPost, "/v1/mcp/tokens", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+daemonToken)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("POST /v1/mcp/tokens %s: expected 400, got %d (%s)", body, rec.Code, rec.Body.String())
		}
	}

	// 2. Create scoped read-only MCP credential matching workspace by name ("Personal" -> wsPersonal.ID)
	createReq := httptest.NewRequest(http.MethodPost, "/v1/mcp/tokens", strings.NewReader(`{
		"label": "Gemini Phone",
		"scope": "ackbar:read",
		"allowed_workspaces": ["Personal"]
	}`))
	createReq.Header.Set("Authorization", "Bearer "+daemonToken)
	createReq.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, createReq)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /v1/mcp/tokens: expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	var created struct {
		Token      string        `json:"token"`
		Credential MCPCredential `json:"credential"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode create response: %v", err)
	}
	if !strings.HasPrefix(created.Token, "ackbar_mcp_") || !strings.HasPrefix(created.Credential.ID, "cred_") {
		t.Fatalf("unexpected token/id format: %+v", created)
	}
	if created.Credential.TokenPrefix != created.Token[:16] {
		t.Fatalf("expected token_prefix=%q, got %q", created.Token[:16], created.Credential.TokenPrefix)
	}
	if len(created.Credential.AllowedWorkspaces) != 1 || created.Credential.AllowedWorkspaces[0] != wsPersonal.ID {
		t.Fatalf("expected normalized workspace ID [%s], got %v", wsPersonal.ID, created.Credential.AllowedWorkspaces)
	}

	// 3. GET /v1/mcp/tokens lists credentials without leaking plaintext token
	listReq := httptest.NewRequest(http.MethodGet, "/v1/mcp/tokens", nil)
	listReq.Header.Set("Authorization", "Bearer "+daemonToken)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, listReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /v1/mcp/tokens: expected 200, got %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), created.Token) {
		t.Fatalf("GET /v1/mcp/tokens leaked plaintext token")
	}

	// 4. Direct ackbar_mcp_ Bearer auth works on /v1/mcp and is confined away from all admin/daemon routes
	mcpPing := httptest.NewRequest(http.MethodPost, "/v1/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	mcpPing.Header.Set("Authorization", "Bearer "+created.Token)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, mcpPing)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /v1/mcp with ackbar_mcp_ token: expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	for _, ep := range []struct{ method, path string }{
		{http.MethodGet, "/v1/mcp/tokens"},
		{http.MethodPost, "/v1/mcp/tokens"},
		{http.MethodDelete, "/v1/mcp/tokens/" + created.Credential.ID},
		{http.MethodGet, "/v1/oauth/grants"},
		{http.MethodGet, "/v1/sessions"},
		{http.MethodPost, "/v1/shutdown"},
	} {
		r := httptest.NewRequest(ep.method, ep.path, nil)
		r.Header.Set("Authorization", "Bearer "+created.Token)
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, r)
		if rr.Code != http.StatusUnauthorized {
			t.Errorf("expected 401 for ackbar_mcp_ token on %s %s, got %d", ep.method, ep.path, rr.Code)
		}
	}

	// 5. Register OAuth client and test consent page with ackbar_mcp_ credential
	redirectURI := "https://gemini.google.com/callback"
	dcrReq := httptest.NewRequest(http.MethodPost, "/oauth/register", strings.NewReader(`{"client_name":"Gemini","redirect_uris":["`+redirectURI+`"]}`))
	dcrReq.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, dcrReq)
	if rec.Code != http.StatusCreated {
		t.Fatalf("DCR failed: %d", rec.Code)
	}
	var dcr struct {
		ClientID string `json:"client_id"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &dcr)

	verifier := "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-._~"
	challenge := pkceS256(verifier)

	getConsentCSRF := func() (string, string) {
		q := url.Values{
			"response_type":         {"code"},
			"client_id":             {dcr.ClientID},
			"redirect_uri":          {redirectURI},
			"scope":                 {"ackbar:read ackbar:control"},
			"state":                 {"st-ws"},
			"code_challenge":        {challenge},
			"code_challenge_method": {"S256"},
		}
		gr := httptest.NewRecorder()
		mux.ServeHTTP(gr, httptest.NewRequest(http.MethodGet, "/oauth/authorize?"+q.Encode(), nil))
		if gr.Code != http.StatusOK {
			t.Fatalf("GET /oauth/authorize: expected 200, got %d", gr.Code)
		}
		body := gr.Body.String()
		if !strings.Contains(body, wsPersonal.Name) || !strings.Contains(body, wsWork.Name) {
			t.Fatalf("consent page missing workspace options")
		}
		return extractCSRFToken(t, body), body
	}

	// 5a. Empty workspace intersection (credential allows Personal, form selects Work) -> 403
	csrf, _ := getConsentCSRF()
	emptyInterVals := url.Values{
		"client_id":             {dcr.ClientID},
		"redirect_uri":          {redirectURI},
		"response_type":         {"code"},
		"state":                 {"st-ws"},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
		"scope":                 {"ackbar:read ackbar:control"},
		"workspace_mode":        {"selected"},
		"workspace_id":          {wsWork.ID},
		"csrf_token":            {csrf},
		"token":                 {created.Token},
		"action":                {"approve"},
	}
	postReq := httptest.NewRequest(http.MethodPost, "/oauth/authorize", strings.NewReader(emptyInterVals.Encode()))
	postReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, postReq)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on empty workspace intersection, got %d: %s", rec.Code, rec.Body.String())
	}

	// 5b. Scope narrowing + workspace intersection narrowing + default label from credential
	csrf, _ = getConsentCSRF()
	narrowVals := url.Values{
		"client_id":             {dcr.ClientID},
		"redirect_uri":          {redirectURI},
		"response_type":         {"code"},
		"state":                 {"st-ws"},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
		"scope":                 {"ackbar:read ackbar:control"},
		"workspace_mode":        {"selected"},
		"workspace_id":          {wsPersonal.ID, wsWork.ID},
		"csrf_token":            {csrf},
		"token":                 {created.Token},
		"action":                {"approve"},
	}
	postReq = httptest.NewRequest(http.MethodPost, "/oauth/authorize", strings.NewReader(narrowVals.Encode()))
	postReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, postReq)
	if rec.Code != http.StatusFound {
		t.Fatalf("expected 302 on narrowed approval, got %d: %s", rec.Code, rec.Body.String())
	}
	loc, _ := url.Parse(rec.Header().Get("Location"))
	authCode := loc.Query().Get("code")

	// Exchange auth code -> verify scope narrowed to ackbar:read
	exchVals := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {authCode},
		"client_id":     {dcr.ClientID},
		"redirect_uri":  {redirectURI},
		"code_verifier": {verifier},
	}
	tokReq := httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(exchVals.Encode()))
	tokReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, tokReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("token exchange failed: %d: %s", rec.Code, rec.Body.String())
	}
	var grant1Tok struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		Scope        string `json:"scope"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &grant1Tok)
	if grant1Tok.Scope != OAuthScopeRead {
		t.Fatalf("expected scope narrowed to %q, got %q", OAuthScopeRead, grant1Tok.Scope)
	}

	// Rotate refresh token and verify allowed_workspaces, label, and credential_id survive rotation
	rotVals := url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {grant1Tok.RefreshToken},
		"client_id":     {dcr.ClientID},
	}
	rotReq := httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(rotVals.Encode()))
	rotReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, rotReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("refresh rotation failed: %d: %s", rec.Code, rec.Body.String())
	}
	var rotated struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &rotated)

	tokRec, err := db.ValidateOAuthAccessToken(rotated.AccessToken, time.Now().Unix())
	if err != nil || tokRec == nil {
		t.Fatalf("ValidateOAuthAccessToken after rotation failed: %v", err)
	}
	if len(tokRec.AllowedWorkspaces) != 1 || tokRec.AllowedWorkspaces[0] != wsPersonal.ID {
		t.Fatalf("expected rotated AllowedWorkspaces=[%s], got %v", wsPersonal.ID, tokRec.AllowedWorkspaces)
	}
	if tokRec.Label != "Gemini Phone" || tokRec.CredentialID != created.Credential.ID {
		t.Fatalf("expected rotated label='Gemini Phone' cred=%s, got label=%q cred=%q", created.Credential.ID, tokRec.Label, tokRec.CredentialID)
	}

	// Use rotated access token on /v1/mcp so last_used_at is recorded
	mcpReq := httptest.NewRequest(http.MethodPost, "/v1/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":2,"method":"ping"}`))
	mcpReq.Header.Set("Authorization", "Bearer "+rotated.AccessToken)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, mcpReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /v1/mcp with rotated OAuth token: expected 200, got %d", rec.Code)
	}

	// Issue a second independent grant using master ACKBAR_TOKEN with custom label
	csrf, _ = getConsentCSRF()
	masterVals := url.Values{
		"client_id":             {dcr.ClientID},
		"redirect_uri":          {redirectURI},
		"response_type":         {"code"},
		"state":                 {"st-master"},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
		"scope":                 {"ackbar:read ackbar:control"},
		"label":                 {"Claude Desktop"},
		"workspace_mode":        {"all"},
		"csrf_token":            {csrf},
		"token":                 {daemonToken},
		"action":                {"approve"},
	}
	postReq = httptest.NewRequest(http.MethodPost, "/oauth/authorize", strings.NewReader(masterVals.Encode()))
	postReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, postReq)
	if rec.Code != http.StatusFound {
		t.Fatalf("master approve failed: %d", rec.Code)
	}
	loc2, _ := url.Parse(rec.Header().Get("Location"))
	exchVals.Set("code", loc2.Query().Get("code"))
	tokReq = httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(exchVals.Encode()))
	tokReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, tokReq)
	var grant2Tok struct {
		AccessToken string `json:"access_token"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &grant2Tok)

	// 6. GET /v1/oauth/grants lists both active grant families
	grantsReq := httptest.NewRequest(http.MethodGet, "/v1/oauth/grants", nil)
	grantsReq.Header.Set("Authorization", "Bearer "+daemonToken)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, grantsReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /v1/oauth/grants: expected 200, got %d", rec.Code)
	}
	var grants []OAuthGrantSummary
	if err := json.Unmarshal(rec.Body.Bytes(), &grants); err != nil {
		t.Fatalf("decode grants: %v", err)
	}
	if len(grants) != 2 {
		t.Fatalf("expected 2 active grants, got %d: %+v", len(grants), grants)
	}
	var masterFamilyID string
	for _, g := range grants {
		if g.Label == "Claude Desktop" {
			masterFamilyID = g.FamilyID
		}
		if g.Label == "Gemini Phone" && g.LastUsedAt == 0 {
			t.Fatalf("expected last_used_at > 0 for Gemini Phone grant")
		}
	}
	if masterFamilyID == "" {
		t.Fatalf("missing Claude Desktop grant in /v1/oauth/grants")
	}

	// 7. DELETE /v1/oauth/grants/{family_id} revokes only the master grant, leaving Gemini grant active
	delGrantReq := httptest.NewRequest(http.MethodDelete, "/v1/oauth/grants/"+masterFamilyID, nil)
	delGrantReq.Header.Set("Authorization", "Bearer "+daemonToken)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, delGrantReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE /v1/oauth/grants/%s: expected 200, got %d", masterFamilyID, rec.Code)
	}
	// Master grant access token now fails, Gemini rotated access token still works
	for _, tc := range []struct {
		name string
		tok  string
		want int
	}{
		{"revoked master grant", grant2Tok.AccessToken, http.StatusUnauthorized},
		{"remaining gemini grant", rotated.AccessToken, http.StatusOK},
	} {
		r := httptest.NewRequest(http.MethodPost, "/v1/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":3,"method":"ping"}`))
		r.Header.Set("Authorization", "Bearer "+tc.tok)
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, r)
		if rr.Code != tc.want {
			t.Fatalf("%s: expected %d, got %d", tc.name, tc.want, rr.Code)
		}
	}

	// 8. DELETE /v1/mcp/tokens/{id} revokes BOTH the MCP credential AND all OAuth tokens minted under it!
	delCredReq := httptest.NewRequest(http.MethodDelete, "/v1/mcp/tokens/"+created.Credential.ID, nil)
	delCredReq.Header.Set("Authorization", "Bearer "+daemonToken)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, delCredReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE /v1/mcp/tokens/%s: expected 200, got %d: %s", created.Credential.ID, rec.Code, rec.Body.String())
	}
	var delCredResp struct {
		Revoked            bool  `json:"revoked"`
		RevokedOAuthTokens int64 `json:"revoked_oauth_tokens"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &delCredResp)
	if !delCredResp.Revoked || delCredResp.RevokedOAuthTokens < 1 {
		t.Fatalf("expected cascading revocation of OAuth tokens, got %+v", delCredResp)
	}

	// Both ackbar_mcp_ token and linked OAuth access token must now return 401
	for _, tok := range []string{created.Token, rotated.AccessToken} {
		r := httptest.NewRequest(http.MethodPost, "/v1/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":4,"method":"ping"}`))
		r.Header.Set("Authorization", "Bearer "+tok)
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, r)
		if rr.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401 after credential revocation, got %d", rr.Code)
		}
	}
}

func TestMCPReviewFixes_OAuthAndCredentials(t *testing.T) {
	t.Setenv("ACKBAR_TOKEN", "")
	db, err := InitDB(":memory:")
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	defer db.Close()

	wsPersonal := &Workspace{ID: "ws_personal", Name: "Personal"}
	if err := db.CreateWorkspace(wsPersonal); err != nil {
		t.Fatalf("CreateWorkspace Personal: %v", err)
	}
	wsWork := &Workspace{ID: "ws_work", Name: "Work"}
	if err := db.CreateWorkspace(wsWork); err != nil {
		t.Fatalf("CreateWorkspace Work: %v", err)
	}

	const daemonToken = "review-fixes-admin-token"
	srv := NewServer(db)
	srv.SetToken(daemonToken)
	srv.SetPublicURL("https://ackbar.example.com")
	mux := srv.Mux()

	// Fix #9: Blank entries in allowed_workspaces must be rejected with 400 (not silently dropped).
	for _, body := range []string{
		`{"label":"Blank WS","scope":"ackbar:read","allowed_workspaces":[""]}`,
		`{"label":"Whitespace WS","scope":"ackbar:read","allowed_workspaces":["   "]}`,
		`{"label":"Mixed Blank WS","scope":"ackbar:read","allowed_workspaces":["Personal",""]}`,
	} {
		req := httptest.NewRequest(http.MethodPost, "/v1/mcp/tokens", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+daemonToken)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("POST /v1/mcp/tokens %s: expected 400, got %d (%s)", body, rec.Code, rec.Body.String())
		}
	}

	// Register OAuth client
	redirectURI := "https://claude.ai/api/mcp/auth_callback"
	dcrReq := httptest.NewRequest(http.MethodPost, "/oauth/register", strings.NewReader(`{"client_name":"Claude","redirect_uris":["`+redirectURI+`"]}`))
	dcrReq.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, dcrReq)
	var dcr struct {
		ClientID string `json:"client_id"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &dcr)

	verifier := "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-._~"
	challenge := pkceS256(verifier)

	getCSRF := func() string {
		q := url.Values{
			"response_type":         {"code"},
			"client_id":             {dcr.ClientID},
			"redirect_uri":          {redirectURI},
			"scope":                 {"ackbar:read"},
			"state":                 {"st-fix"},
			"code_challenge":        {challenge},
			"code_challenge_method": {"S256"},
		}
		gr := httptest.NewRecorder()
		mux.ServeHTTP(gr, httptest.NewRequest(http.MethodGet, "/oauth/authorize?"+q.Encode(), nil))
		return extractCSRFToken(t, gr.Body.String())
	}

	// Fix #12: workspace_mode=all ignores stale workspace_id checkboxes.
	csrf := getCSRF()
	allVals := url.Values{
		"client_id":             {dcr.ClientID},
		"redirect_uri":          {redirectURI},
		"response_type":         {"code"},
		"state":                 {"st-fix"},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
		"scope":                 {"ackbar:read"},
		"workspace_mode":        {"all"},
		"workspace_id":          {wsWork.ID},
		"csrf_token":            {csrf},
		"token":                 {daemonToken},
		"action":                {"approve"},
	}
	postReq := httptest.NewRequest(http.MethodPost, "/oauth/authorize", strings.NewReader(allVals.Encode()))
	postReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, postReq)
	if rec.Code != http.StatusFound {
		t.Fatalf("workspace_mode=all with stale checkbox: expected 302, got %d: %s", rec.Code, rec.Body.String())
	}
	loc, _ := url.Parse(rec.Header().Get("Location"))
	codeAll := loc.Query().Get("code")

	exch := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {codeAll},
		"client_id":     {dcr.ClientID},
		"redirect_uri":  {redirectURI},
		"code_verifier": {verifier},
	}
	tokReq := httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(exch.Encode()))
	tokReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, tokReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("token exchange failed: %d", rec.Code)
	}
	var allTok struct {
		AccessToken string `json:"access_token"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &allTok)
	tokRec, _ := db.ValidateOAuthAccessToken(allTok.AccessToken, time.Now().Unix())
	if tokRec == nil || len(tokRec.AllowedWorkspaces) != 0 {
		t.Fatalf("expected workspace_mode=all to yield empty AllowedWorkspaces, got %+v", tokRec)
	}

	// Fix #6: Revoking an MCP credential invalidates pending oauth_auth_codes before exchange.
	createReq := httptest.NewRequest(http.MethodPost, "/v1/mcp/tokens", strings.NewReader(`{"label":"Pending Code Test","scope":"ackbar:read","allowed_workspaces":["Personal"]}`))
	createReq.Header.Set("Authorization", "Bearer "+daemonToken)
	createReq.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, createReq)
	var created struct {
		Token      string        `json:"token"`
		Credential MCPCredential `json:"credential"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &created)

	csrf = getCSRF()
	credVals := url.Values{
		"client_id":             {dcr.ClientID},
		"redirect_uri":          {redirectURI},
		"response_type":         {"code"},
		"state":                 {"st-fix"},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
		"scope":                 {"ackbar:read"},
		"workspace_mode":        {"all"},
		"csrf_token":            {csrf},
		"token":                 {created.Token},
		"action":                {"approve"},
	}
	postReq = httptest.NewRequest(http.MethodPost, "/oauth/authorize", strings.NewReader(credVals.Encode()))
	postReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, postReq)
	if rec.Code != http.StatusFound {
		t.Fatalf("expected 302, got %d", rec.Code)
	}
	locPending, _ := url.Parse(rec.Header().Get("Location"))
	pendingCode := locPending.Query().Get("code")

	// Revoke credential BEFORE exchanging pendingCode
	delReq := httptest.NewRequest(http.MethodDelete, "/v1/mcp/tokens/"+created.Credential.ID, nil)
	delReq.Header.Set("Authorization", "Bearer "+daemonToken)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, delReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE /v1/mcp/tokens failed: %d", rec.Code)
	}

	// Exchanging pendingCode must fail with 400 invalid_grant
	exch.Set("code", pendingCode)
	tokReq = httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(exch.Encode()))
	tokReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, tokReq)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 invalid_grant when exchanging auth code from revoked credential, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestOAuthAdminHostProxy(t *testing.T) {
	t.Setenv("ACKBAR_TOKEN", "")
	const daemonToken = "proxy-test-static-token"

	peerDB, err := InitDB(":memory:")
	if err != nil {
		t.Fatalf("InitDB peer: %v", err)
	}
	defer peerDB.Close()
	if err := peerDB.CreateWorkspace(&Workspace{ID: "ws_peer_personal", Name: "Personal"}); err != nil {
		t.Fatalf("peer CreateWorkspace: %v", err)
	}

	peerSrv := NewServer(peerDB)
	peerSrv.SetToken(daemonToken)
	peerHTTP := httptest.NewServer(peerSrv.Mux())
	defer peerHTTP.Close()

	localDB, err := InitDB(":memory:")
	if err != nil {
		t.Fatalf("InitDB local: %v", err)
	}
	defer localDB.Close()
	if err := localDB.SaveHost(&HostRecord{
		Name: "dev4u@macmini.local",
		URL:  peerHTTP.URL,
	}); err != nil {
		t.Fatalf("local SaveHost: %v", err)
	}

	localSrv := NewServer(localDB)
	localSrv.SetToken(daemonToken)
	localMux := localSrv.Mux()

	// 1. POST /v1/mcp/tokens?host=macmini proxies to peer via short identifier
	createReq := httptest.NewRequest(
		http.MethodPost,
		"/v1/mcp/tokens?host=macmini",
		strings.NewReader(`{"label":"Gemini Personal","scope":"ackbar:read","allowed_workspaces":["Personal"]}`),
	)
	createReq.Header.Set("Authorization", "Bearer "+daemonToken)
	createReq.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	localMux.ServeHTTP(rec, createReq)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /v1/mcp/tokens?host=macmini: expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	var created struct {
		Token      string        `json:"token"`
		Credential MCPCredential `json:"credential"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode created token: %v", err)
	}
	if !strings.HasPrefix(created.Token, "ackbar_mcp_") || created.Credential.Label != "Gemini Personal" {
		t.Fatalf("unexpected created response: %+v", created)
	}

	// Local DB should have 0 credentials; peer DB should have 1
	localCreds, _ := localDB.ListMCPCredentials()
	if len(localCreds) != 0 {
		t.Fatalf("expected 0 local credentials, got %d", len(localCreds))
	}

	// 2. GET /v1/mcp/tokens?host=dev4u@macmini.local proxies to peer via exact name
	listReq := httptest.NewRequest(http.MethodGet, "/v1/mcp/tokens?host=dev4u@macmini.local", nil)
	listReq.Header.Set("Authorization", "Bearer "+daemonToken)
	rec = httptest.NewRecorder()
	localMux.ServeHTTP(rec, listReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /v1/mcp/tokens?host=...: expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var listed []MCPCredential
	if err := json.Unmarshal(rec.Body.Bytes(), &listed); err != nil {
		t.Fatalf("decode listed tokens: %v", err)
	}
	if len(listed) != 1 || listed[0].ID != created.Credential.ID {
		t.Fatalf("expected 1 proxied credential %q, got %+v", created.Credential.ID, listed)
	}

	// 3. Static-token-only enforcement: MCP token cannot access proxied admin endpoints
	mcpReq := httptest.NewRequest(http.MethodGet, "/v1/mcp/tokens?host=macmini", nil)
	mcpReq.Header.Set("Authorization", "Bearer "+created.Token)
	rec = httptest.NewRecorder()
	localMux.ServeHTTP(rec, mcpReq)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for MCP token on proxied /v1/mcp/tokens, got %d", rec.Code)
	}

	// Seed two OAuth grants on peer
	now := time.Now().Unix()
	_ = peerDB.SaveOAuthClient(&OAuthClient{
		ClientID:                "ackbar_cli_1",
		ClientName:              "Gemini App",
		RedirectURIs:            []string{"https://gemini.google.com/cb"},
		TokenEndpointAuthMethod: "none",
		CreatedAt:               now,
	}, oauthMaxClients, now)
	_ = peerDB.SaveOAuthClient(&OAuthClient{
		ClientID:                "ackbar_cli_2",
		ClientName:              "Claude Desktop",
		RedirectURIs:            []string{"https://claude.ai/cb"},
		TokenEndpointAuthMethod: "none",
		CreatedAt:               now,
	}, oauthMaxClients, now)
	if err := peerDB.SaveOAuthTokenPairScoped(
		"ackbar_at_peer1", "ackbar_rt_peer1", "fam_peer_1", "ackbar_cli_1",
		OAuthScopeRead, "", []string{"ws_peer_personal"}, "Phone", "",
		now+3600, now+86400, now,
	); err != nil {
		t.Fatalf("SaveOAuthTokenPairScoped 1: %v", err)
	}
	if err := peerDB.SaveOAuthTokenPairScoped(
		"ackbar_at_peer2", "ackbar_rt_peer2", "fam_peer_2", "ackbar_cli_2",
		OAuthDefaultScopes, "", nil, "Laptop", "",
		now+3600, now+86400, now,
	); err != nil {
		t.Fatalf("SaveOAuthTokenPairScoped 2: %v", err)
	}

	// 4. GET /v1/oauth/grants?host=macmini returns peer grants
	grantsReq := httptest.NewRequest(http.MethodGet, "/v1/oauth/grants?host=macmini", nil)
	grantsReq.Header.Set("Authorization", "Bearer "+daemonToken)
	rec = httptest.NewRecorder()
	localMux.ServeHTTP(rec, grantsReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /v1/oauth/grants?host=macmini: expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var grants []OAuthGrantSummary
	if err := json.Unmarshal(rec.Body.Bytes(), &grants); err != nil {
		t.Fatalf("decode grants: %v", err)
	}
	if len(grants) != 2 {
		t.Fatalf("expected 2 proxied grants, got %d", len(grants))
	}

	// 5. DELETE /v1/oauth/grants/fam_peer_1?host=macmini revokes fam_peer_1 on peer
	delGrantReq := httptest.NewRequest(http.MethodDelete, "/v1/oauth/grants/fam_peer_1?host=macmini", nil)
	delGrantReq.Header.Set("Authorization", "Bearer "+daemonToken)
	rec = httptest.NewRecorder()
	localMux.ServeHTTP(rec, delGrantReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE /v1/oauth/grants/fam_peer_1?host=macmini: expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	remainingGrants, _ := peerDB.ListActiveOAuthGrants(now)
	if len(remainingGrants) != 1 || remainingGrants[0].FamilyID != "fam_peer_2" {
		t.Fatalf("expected only fam_peer_2 remaining on peer, got %+v", remainingGrants)
	}

	// 6. DELETE /v1/oauth/tokens?host=macmini&client_id=ackbar_cli_2 preserves client_id and revokes on peer
	delAllReq := httptest.NewRequest(http.MethodDelete, "/v1/oauth/tokens?host=macmini&client_id=ackbar_cli_2", nil)
	delAllReq.Header.Set("Authorization", "Bearer "+daemonToken)
	rec = httptest.NewRecorder()
	localMux.ServeHTTP(rec, delAllReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE /v1/oauth/tokens?host=macmini&client_id=ackbar_cli_2: expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	remainingGrants, _ = peerDB.ListActiveOAuthGrants(now)
	if len(remainingGrants) != 0 {
		t.Fatalf("expected 0 remaining grants on peer, got %+v", remainingGrants)
	}

	// 7. DELETE /v1/mcp/tokens/{id}?host=macmini revokes credential on peer
	delCredReq := httptest.NewRequest(http.MethodDelete, "/v1/mcp/tokens/"+created.Credential.ID+"?host=macmini", nil)
	delCredReq.Header.Set("Authorization", "Bearer "+daemonToken)
	rec = httptest.NewRecorder()
	localMux.ServeHTTP(rec, delCredReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE /v1/mcp/tokens/{id}?host=macmini: expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	active, _ := peerDB.IsMCPCredentialActive(created.Credential.ID)
	if active {
		t.Fatalf("expected peer credential %q to be revoked", created.Credential.ID)
	}
	listedAfterRevoke, err := peerDB.ListMCPCredentials()
	if err != nil {
		t.Fatalf("ListMCPCredentials after revoke: %v", err)
	}
	if len(listedAfterRevoke) != 0 {
		t.Fatalf("expected revoked credential to be omitted from ListMCPCredentials, got %+v", listedAfterRevoke)
	}

	// 8. Unknown host returns 404
	unknownReq := httptest.NewRequest(http.MethodGet, "/v1/mcp/tokens?host=nonexistent-peer", nil)
	unknownReq.Header.Set("Authorization", "Bearer "+daemonToken)
	rec = httptest.NewRecorder()
	localMux.ServeHTTP(rec, unknownReq)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown host, got %d: %s", rec.Code, rec.Body.String())
	}

	// 9. Non-looping behavior: already-proxied request targeting remote host is rejected with 502
	loopReq := httptest.NewRequest(http.MethodGet, "/v1/mcp/tokens?host=macmini", nil)
	loopReq.Header.Set("Authorization", "Bearer "+daemonToken)
	loopReq.Header.Set("X-Ackbar-Proxied", "1")
	rec = httptest.NewRecorder()
	localMux.ServeHTTP(rec, loopReq)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 for already-proxied loop request, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestOAuthAdminHostProxyHardening(t *testing.T) {
	t.Setenv("ACKBAR_TOKEN", "")
	const daemonToken = "hardening-static-token"

	// Fix 3: Tokenless local server returns 403 oauth_disabled on all 5 admin endpoints
	tokenlessDB, err := InitDB(":memory:")
	if err != nil {
		t.Fatalf("InitDB tokenless: %v", err)
	}
	defer tokenlessDB.Close()
	tokenlessSrv := NewServer(tokenlessDB)
	tokenlessSrv.SetToken("")
	tokenlessMux := tokenlessSrv.Mux()

	adminEndpoints := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/v1/mcp/tokens"},
		{http.MethodPost, "/v1/mcp/tokens"},
		{http.MethodDelete, "/v1/mcp/tokens/cred_123"},
		{http.MethodGet, "/v1/oauth/grants"},
		{http.MethodDelete, "/v1/oauth/grants/fam_123"},
		{http.MethodDelete, "/v1/oauth/tokens"},
	}
	for _, ep := range adminEndpoints {
		req := httptest.NewRequest(ep.method, ep.path, nil)
		rec := httptest.NewRecorder()
		tokenlessMux.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Errorf("tokenless %s %s: expected 403, got %d (%s)", ep.method, ep.path, rec.Code, rec.Body.String())
		}
	}

	// Peer servers for Fixes 1, 2, 4, 5, 6
	redirectHits := 0
	redirectTarget := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirectHits++
		w.WriteHeader(http.StatusOK)
	}))
	defer redirectTarget.Close()

	redirectPeer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, redirectTarget.URL+"/steal", http.StatusFound)
	}))
	defer redirectPeer.Close()

	authFailPeer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
	}))
	defer authFailPeer.Close()

	htmlPeer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`<html><body>evil</body></html>`))
	}))
	defer htmlPeer.Close()

	shortPeerHits := 0
	shortPeer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		shortPeerHits++
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"label":"short"}]`))
	}))
	defer shortPeer.Close()

	exactPeerHits := 0
	exactPeer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		exactPeerHits++
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"label":"exact"}]`))
	}))
	defer exactPeer.Close()

	localDB, err := InitDB(":memory:")
	if err != nil {
		t.Fatalf("InitDB local: %v", err)
	}
	defer localDB.Close()
	for _, h := range []*HostRecord{
		{Name: "redir-peer", URL: redirectPeer.URL},
		{Name: "authfail-peer", URL: authFailPeer.URL},
		{Name: "html-peer", URL: htmlPeer.URL},
		{Name: "badurl-peer", URL: "file:///etc/passwd"},
		// Register short-id candidate alphabetically before exact name to verify two-pass precedence
		{Name: "aaa@alpha.local", URL: shortPeer.URL},
		{Name: "alpha", URL: exactPeer.URL},
	} {
		if err := localDB.SaveHost(h); err != nil {
			t.Fatalf("SaveHost %s: %v", h.Name, err)
		}
	}

	localSrv := NewServer(localDB)
	localSrv.SetToken(daemonToken)
	localMux := localSrv.Mux()

	// Fix 1: Proxy does NOT follow redirects
	req := httptest.NewRequest(http.MethodGet, "/v1/mcp/tokens?host=redir-peer", nil)
	req.Header.Set("Authorization", "Bearer "+daemonToken)
	rec := httptest.NewRecorder()
	localMux.ServeHTTP(rec, req)
	if rec.Code != http.StatusFound {
		t.Fatalf("redirect peer: expected 302 (not followed), got %d", rec.Code)
	}
	if redirectHits != 0 {
		t.Fatalf("expected 0 hits on redirect target, got %d", redirectHits)
	}

	// Fix 2: Invalid method and path traversal IDs rejected before proxying, invalid host URL returns 502
	req = httptest.NewRequest(http.MethodPut, "/v1/mcp/tokens?host=alpha", nil)
	req.Header.Set("Authorization", "Bearer "+daemonToken)
	rec = httptest.NewRecorder()
	localMux.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("PUT /v1/mcp/tokens?host=alpha: expected 405, got %d", rec.Code)
	}

	for _, badPath := range []string{"/v1/mcp/tokens/bad..id?host=alpha", "/v1/oauth/grants/bad..id?host=alpha"} {
		req = httptest.NewRequest(http.MethodDelete, badPath, nil)
		req.Header.Set("Authorization", "Bearer "+daemonToken)
		rec = httptest.NewRecorder()
		localMux.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("DELETE %s: expected 400, got %d", badPath, rec.Code)
		}
	}
	if exactPeerHits != 0 {
		t.Fatalf("invalid method/ID should not reach upstream peer, got %d hits", exactPeerHits)
	}

	req = httptest.NewRequest(http.MethodGet, "/v1/mcp/tokens?host=badurl-peer", nil)
	req.Header.Set("Authorization", "Bearer "+daemonToken)
	rec = httptest.NewRecorder()
	localMux.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("invalid host URL: expected 502, got %d: %s", rec.Code, rec.Body.String())
	}

	// Fix 4: Upstream 401 mapped to 502 upstream_auth_failed
	req = httptest.NewRequest(http.MethodGet, "/v1/mcp/tokens?host=authfail-peer", nil)
	req.Header.Set("Authorization", "Bearer "+daemonToken)
	rec = httptest.NewRecorder()
	localMux.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("upstream 401: expected 502, got %d: %s", rec.Code, rec.Body.String())
	}
	var errResp map[string]string
	_ = json.Unmarshal(rec.Body.Bytes(), &errResp)
	if errResp["error"] != "upstream_auth_failed" {
		t.Fatalf("expected error=upstream_auth_failed, got %+v", errResp)
	}

	// Fix 5: Non-JSON/plain Content-Type sanitized to application/json + nosniff
	req = httptest.NewRequest(http.MethodGet, "/v1/mcp/tokens?host=html-peer", nil)
	req.Header.Set("Authorization", "Bearer "+daemonToken)
	rec = httptest.NewRecorder()
	localMux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("html peer: expected 200, got %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("expected sanitized Content-Type=application/json, got %q", ct)
	}
	if nosniff := rec.Header().Get("X-Content-Type-Options"); nosniff != "nosniff" {
		t.Fatalf("expected X-Content-Type-Options=nosniff, got %q", nosniff)
	}

	// Fix 6: Two-pass host lookup prefers exact name "alpha" over short-id "aaa@alpha.local"
	req = httptest.NewRequest(http.MethodGet, "/v1/mcp/tokens?host=alpha", nil)
	req.Header.Set("Authorization", "Bearer "+daemonToken)
	rec = httptest.NewRecorder()
	localMux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("two-pass lookup: expected 200, got %d", rec.Code)
	}
	if exactPeerHits != 1 || shortPeerHits != 0 {
		t.Fatalf("expected exactPeerHits=1 shortPeerHits=0, got exact=%d short=%d", exactPeerHits, shortPeerHits)
	}
}
