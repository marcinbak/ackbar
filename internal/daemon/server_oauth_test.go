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

	// 4. Control token: tools/list returns all 22 tools
	resp, body = callMCP(controlToken, map[string]any{"jsonrpc": "2.0", "id": 4, "method": "tools/list"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("tools/list with control token: expected 200, got %d", resp.StatusCode)
	}
	var fullList struct {
		Result mcp.ListToolsResult `json:"result"`
	}
	_ = json.Unmarshal(body, &fullList)
	if len(fullList.Result.Tools) != 22 {
		t.Fatalf("expected 22 tools for control token, got %d", len(fullList.Result.Tools))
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
