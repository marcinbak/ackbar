package daemon

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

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
	if len(listResp.Result.Tools) != 9 {
		t.Fatalf("expected 9 read-only tools, got %d", len(listResp.Result.Tools))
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

	// 4. Control token: tools/list returns all 21 tools
	resp, body = callMCP(controlToken, map[string]any{"jsonrpc": "2.0", "id": 4, "method": "tools/list"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("tools/list with control token: expected 200, got %d", resp.StatusCode)
	}
	var fullList struct {
		Result mcp.ListToolsResult `json:"result"`
	}
	_ = json.Unmarshal(body, &fullList)
	if len(fullList.Result.Tools) != 21 {
		t.Fatalf("expected 21 tools for control token, got %d", len(fullList.Result.Tools))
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
