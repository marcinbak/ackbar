package daemon

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"ackbar/internal/mcp"
	"ackbar/internal/version"
)

func TestServerMCP_Endpoint(t *testing.T) {
	tempDir := t.TempDir()
	db, err := InitDB(filepath.Join(tempDir, "test.db"))
	if err != nil {
		t.Fatalf("InitDB failed: %v", err)
	}
	defer db.Close()

	srv := NewServer(db)
	ts := httptest.NewServer(srv.Mux())
	defer ts.Close()

	// 1. Test GET /v1/mcp
	t.Run("GET /v1/mcp returns capabilities", func(t *testing.T) {
		resp, err := http.Get(ts.URL + "/v1/mcp")
		if err != nil {
			t.Fatalf("GET /v1/mcp failed: %v", err)
		}
		defer resp.Body.Close()

		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected status 200, got %d", resp.StatusCode)
		}
		var body map[string]any
		if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
			t.Fatalf("failed to decode response: %v", err)
		}
		if body["name"] != "ackbar-mcp" || body["version"] != version.Version {
			t.Errorf("unexpected body: %+v", body)
		}
	})

	// 2. Test OPTIONS /v1/mcp (CORS preflight)
	t.Run("OPTIONS /v1/mcp CORS", func(t *testing.T) {
		req, _ := http.NewRequest(http.MethodOptions, ts.URL+"/v1/mcp", nil)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("OPTIONS /v1/mcp failed: %v", err)
		}
		defer resp.Body.Close()

		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected status 200, got %d", resp.StatusCode)
		}
		if resp.Header.Get("Access-Control-Allow-Origin") != "*" {
			t.Errorf("expected Access-Control-Allow-Origin: *")
		}
	})

	// 3. Test POST /v1/mcp initialize
	t.Run("POST /v1/mcp initialize", func(t *testing.T) {
		initReq := mcp.JSONRPCRequest{
			JSONRPC: "2.0",
			ID:      1,
			Method:  "initialize",
		}
		data, _ := json.Marshal(initReq)
		resp, err := http.Post(ts.URL+"/v1/mcp", "application/json", bytes.NewReader(data))
		if err != nil {
			t.Fatalf("initialize failed: %v", err)
		}
		defer resp.Body.Close()

		var rpcResp mcp.JSONRPCResponse
		if err := json.NewDecoder(resp.Body).Decode(&rpcResp); err != nil {
			t.Fatalf("failed to decode json-rpc: %v", err)
		}
		if rpcResp.Error != nil {
			t.Fatalf("unexpected RPC error: %+v", rpcResp.Error)
		}

		resBytes, _ := json.Marshal(rpcResp.Result)
		var initRes mcp.InitializeResult
		_ = json.Unmarshal(resBytes, &initRes)
		if initRes.ProtocolVersion != "2025-06-18" || initRes.ServerInfo.Name != "ackbar-mcp" {
			t.Errorf("unexpected initialize result: %+v", initRes)
		}
	})

	// 4. Test POST /v1/mcp tools/list
	t.Run("POST /v1/mcp tools/list", func(t *testing.T) {
		listReq := mcp.JSONRPCRequest{
			JSONRPC: "2.0",
			ID:      2,
			Method:  "tools/list",
		}
		data, _ := json.Marshal(listReq)
		resp, err := http.Post(ts.URL+"/v1/mcp", "application/json", bytes.NewReader(data))
		if err != nil {
			t.Fatalf("tools/list failed: %v", err)
		}
		defer resp.Body.Close()

		var rpcResp mcp.JSONRPCResponse
		_ = json.NewDecoder(resp.Body).Decode(&rpcResp)
		if rpcResp.Error != nil {
			t.Fatalf("unexpected RPC error: %+v", rpcResp.Error)
		}

		resBytes, _ := json.Marshal(rpcResp.Result)
		var listRes mcp.ListToolsResult
		_ = json.Unmarshal(resBytes, &listRes)
		if len(listRes.Tools) == 0 {
			t.Fatalf("expected registered tools, got 0")
		}

		hasListSessions := false
		for _, tool := range listRes.Tools {
			if tool.Name == "list_sessions" {
				hasListSessions = true
				break
			}
		}
		if !hasListSessions {
			t.Errorf("expected list_sessions tool to be listed")
		}
	})

	// 5. Test POST /v1/mcp tools/call (calling list_sessions)
	t.Run("POST /v1/mcp tools/call list_sessions", func(t *testing.T) {
		params := mcp.CallToolParams{
			Name: "list_sessions",
			Arguments: map[string]any{
				"federated": false,
			},
		}
		paramBytes, _ := json.Marshal(params)
		callReq := mcp.JSONRPCRequest{
			JSONRPC: "2.0",
			ID:      3,
			Method:  "tools/call",
			Params:  paramBytes,
		}
		data, _ := json.Marshal(callReq)
		resp, err := http.Post(ts.URL+"/v1/mcp", "application/json", bytes.NewReader(data))
		if err != nil {
			t.Fatalf("tools/call failed: %v", err)
		}
		defer resp.Body.Close()

		var rpcResp mcp.JSONRPCResponse
		_ = json.NewDecoder(resp.Body).Decode(&rpcResp)
		if rpcResp.Error != nil {
			t.Fatalf("unexpected RPC error: %+v", rpcResp.Error)
		}

		resBytes, _ := json.Marshal(rpcResp.Result)
		var callRes mcp.CallToolResult
		_ = json.Unmarshal(resBytes, &callRes)
		if callRes.IsError {
			t.Fatalf("unexpected call tool error: %+v", callRes)
		}
		if len(callRes.Content) == 0 {
			t.Errorf("expected text content in tool result")
		}
	})

	// 6. Test POST /v1/mcp tools/call with spoofed Host header (no SSRF / token leak)
	t.Run("POST /v1/mcp tools/call with spoofed Host header does not SSRF", func(t *testing.T) {
		params := mcp.CallToolParams{
			Name: "list_sessions",
			Arguments: map[string]any{
				"federated": false,
			},
		}
		paramBytes, _ := json.Marshal(params)
		callReq := mcp.JSONRPCRequest{
			JSONRPC: "2.0",
			ID:      4,
			Method:  "tools/call",
			Params:  paramBytes,
		}
		data, _ := json.Marshal(callReq)
		req, err := http.NewRequest("POST", ts.URL+"/v1/mcp", bytes.NewReader(data))
		if err != nil {
			t.Fatalf("failed to create request: %v", err)
		}
		req.Header.Set("Content-Type", "application/json")
		// Malicious attacker attempts to spoof Host header to trigger loopback SSRF or leak token
		req.Host = "evil.example.com"

		resp, err := ts.Client().Do(req)
		if err != nil {
			t.Fatalf("tools/call with evil host failed: %v", err)
		}
		defer resp.Body.Close()

		var rpcResp mcp.JSONRPCResponse
		_ = json.NewDecoder(resp.Body).Decode(&rpcResp)
		if rpcResp.Error != nil {
			t.Fatalf("unexpected RPC error: %+v", rpcResp.Error)
		}

		resBytes, _ := json.Marshal(rpcResp.Result)
		var callRes mcp.CallToolResult
		_ = json.Unmarshal(resBytes, &callRes)
		if callRes.IsError {
			t.Fatalf("unexpected call tool error with spoofed Host: %+v", callRes)
		}
		if len(callRes.Content) == 0 {
			t.Errorf("expected text content in tool result")
		}
	})
}

func TestMCPToolAnnotations(t *testing.T) {
	tools := mcp.GetRegisteredTools()
	if len(tools) != 23 {
		t.Fatalf("expected 23 registered MCP tools, got %d", len(tools))
	}

	readOnlyCount := 0
	mutatingSafeCount := 0
	destructiveCount := 0

	for _, tool := range tools {
		if tool.Annotations == nil {
			t.Fatalf("tool %q missing Annotations", tool.Name)
		}
		if tool.Annotations.ReadOnlyHint == nil || tool.Annotations.DestructiveHint == nil {
			t.Fatalf("tool %q missing ReadOnlyHint or DestructiveHint", tool.Name)
		}
		if *tool.Annotations.ReadOnlyHint {
			readOnlyCount++
			if *tool.Annotations.DestructiveHint {
				t.Errorf("read-only tool %q should not be destructive", tool.Name)
			}
			if tool.Annotations.IdempotentHint == nil || !*tool.Annotations.IdempotentHint {
				t.Errorf("read-only tool %q should have idempotentHint=true", tool.Name)
			}
			if !mcp.IsReadOnlyTool(tool.Name) {
				t.Errorf("IsReadOnlyTool(%q) returned false", tool.Name)
			}
		} else if *tool.Annotations.DestructiveHint {
			destructiveCount++
			if mcp.IsReadOnlyTool(tool.Name) {
				t.Errorf("IsReadOnlyTool(%q) returned true for destructive tool", tool.Name)
			}
		} else {
			mutatingSafeCount++
			if mcp.IsReadOnlyTool(tool.Name) {
				t.Errorf("IsReadOnlyTool(%q) returned true for mutating tool", tool.Name)
			}
		}
	}

	if readOnlyCount != 10 || mutatingSafeCount != 9 || destructiveCount != 4 {
		t.Fatalf("unexpected annotation counts: readOnly=%d mutatingSafe=%d destructive=%d", readOnlyCount, mutatingSafeCount, destructiveCount)
	}
	if mcp.IsReadOnlyTool("nonexistent_tool") {
		t.Fatalf("IsReadOnlyTool should return false for unknown tool")
	}
}

func TestStreamableHTTPMCP(t *testing.T) {
	t.Setenv("ACKBAR_TOKEN", "")
	db, err := InitDB(":memory:")
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	defer db.Close()

	srv := NewServer(db)
	srv.SetToken("")
	mux := srv.Mux()

	// 1. CORS preflight OPTIONS includes MCP headers and Expose-Headers
	optReq := httptest.NewRequest(http.MethodOptions, "/v1/mcp", nil)
	optReq.Header.Set("Origin", "http://localhost:3000")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, optReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("OPTIONS /v1/mcp: expected 200, got %d", rec.Code)
	}
	allowHeaders := rec.Header().Get("Access-Control-Allow-Headers")
	for _, h := range []string{"Mcp-Session-Id", "MCP-Protocol-Version", "X-Ackbar-Session-ID"} {
		if !strings.Contains(allowHeaders, h) {
			t.Errorf("Access-Control-Allow-Headers missing %q: %q", h, allowHeaders)
		}
	}
	exposeHeaders := rec.Header().Get("Access-Control-Expose-Headers")
	if !strings.Contains(exposeHeaders, "Mcp-Session-Id") {
		t.Errorf("Access-Control-Expose-Headers missing Mcp-Session-Id: %q", exposeHeaders)
	}

	// 2. GET /v1/mcp without SSE returns JSON discovery with 2025-06-18
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/mcp", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /v1/mcp: expected 200, got %d", rec.Code)
	}
	var getMeta map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &getMeta)
	if getMeta["protocolVersion"] != "2025-06-18" {
		t.Fatalf("expected protocolVersion 2025-06-18, got %v", getMeta["protocolVersion"])
	}

	// 3. GET /v1/mcp with Accept: text/event-stream returns 405 with Allow header
	sseReq := httptest.NewRequest(http.MethodGet, "/v1/mcp", nil)
	sseReq.Header.Set("Accept", "text/event-stream")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, sseReq)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET /v1/mcp (SSE): expected 405, got %d", rec.Code)
	}
	if rec.Header().Get("Allow") != "POST, DELETE, OPTIONS" {
		t.Fatalf("expected Allow: POST, DELETE, OPTIONS, got %q", rec.Header().Get("Allow"))
	}

	// 4. Unsupported MCP-Protocol-Version header returns 400
	badProtoReq := httptest.NewRequest(http.MethodPost, "/v1/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	badProtoReq.Header.Set("MCP-Protocol-Version", "1999-01-01")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, badProtoReq)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on unsupported MCP-Protocol-Version, got %d", rec.Code)
	}

	// 5. Protocol version negotiation on initialize + Mcp-Session-Id issuance
	for _, tc := range []struct {
		clientVer string
		wantVer   string
	}{
		{"2025-06-18", "2025-06-18"},
		{"2025-03-26", "2025-03-26"},
		{"2024-11-05", "2024-11-05"},
		{"2023-01-01", "2025-06-18"},
	} {
		initBody := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"` + tc.clientVer + `"}}`
		rec = httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/mcp", strings.NewReader(initBody)))
		if rec.Code != http.StatusOK {
			t.Fatalf("initialize(%s): expected 200, got %d", tc.clientVer, rec.Code)
		}
		var initResp struct {
			Result mcp.InitializeResult `json:"result"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &initResp)
		if initResp.Result.ProtocolVersion != tc.wantVer {
			t.Errorf("initialize(%s): expected %s, got %s", tc.clientVer, tc.wantVer, initResp.Result.ProtocolVersion)
		}
		if rec.Header().Get("Mcp-Session-Id") == "" {
			t.Errorf("initialize(%s): missing Mcp-Session-Id header", tc.clientVer)
		}
	}

	// Capture a valid session ID
	initRec := httptest.NewRecorder()
	mux.ServeHTTP(initRec, httptest.NewRequest(http.MethodPost, "/v1/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`)))
	sessionID := initRec.Header().Get("Mcp-Session-Id")

	// 6. Notifications return 202 Accepted with empty body
	notifReq := httptest.NewRequest(http.MethodPost, "/v1/mcp", strings.NewReader(`{"jsonrpc":"2.0","method":"notifications/initialized"}`))
	notifReq.Header.Set("Mcp-Session-Id", sessionID)
	notifReq.Header.Set("MCP-Protocol-Version", "2025-06-18")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, notifReq)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("notification: expected 202 Accepted, got %d", rec.Code)
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("notification: expected empty body, got %q", rec.Body.String())
	}

	// 7. Stateless fallback (no Mcp-Session-Id) still works
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":2,"method":"ping"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("stateless ping: expected 200, got %d", rec.Code)
	}

	// 8. DELETE /v1/mcp without header returns 400; with header returns 204; subsequent POST returns 404
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/v1/mcp", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("DELETE without Mcp-Session-Id: expected 400, got %d", rec.Code)
	}

	delReq := httptest.NewRequest(http.MethodDelete, "/v1/mcp", nil)
	delReq.Header.Set("Mcp-Session-Id", sessionID)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, delReq)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE with Mcp-Session-Id: expected 204, got %d", rec.Code)
	}

	afterDelReq := httptest.NewRequest(http.MethodPost, "/v1/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":3,"method":"ping"}`))
	afterDelReq.Header.Set("Mcp-Session-Id", sessionID)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, afterDelReq)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("POST with deleted Mcp-Session-Id: expected 404, got %d", rec.Code)
	}
}

func TestMCPToolSchemas_ArraysDefineItems(t *testing.T) {
	for _, tool := range mcp.GetRegisteredTools() {
		for propName, prop := range tool.InputSchema.Properties {
			if prop.Type == "array" {
				if prop.Items == nil || prop.Items.Type == "" {
					t.Errorf("tool %q property %q has type=array without items.type (rejected by strict JSON Schema clients like Gemini)", tool.Name, propName)
				}
			}
		}
	}
	if !isSupportedMCPProtocolVersion("2025-11-25") {
		t.Fatalf("expected 2025-11-25 to be a supported MCP protocol version")
	}
}
