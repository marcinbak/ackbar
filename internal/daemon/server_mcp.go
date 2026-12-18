package daemon

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"ackbar/internal/mcp"
	"ackbar/internal/version"
)

const (
	mcpDefaultProtocolVersion = "2025-06-18"
	mcpSessionTTL             = 24 * time.Hour
	mcpMaxSessions            = 512
)

func isSupportedMCPProtocolVersion(v string) bool {
	switch v {
	case "2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05":
		return true
	default:
		return false
	}
}

type mcpSessionStore struct {
	mu       sync.Mutex
	sessions map[string]time.Time
}

func newMCPSessionStore() *mcpSessionStore {
	return &mcpSessionStore{sessions: make(map[string]time.Time)}
}

func (st *mcpSessionStore) create() (string, error) {
	id, err := randomOAuthHex(32)
	if err != nil {
		return "", err
	}
	now := time.Now()
	cutoff := now.Add(-mcpSessionTTL)

	st.mu.Lock()
	defer st.mu.Unlock()

	for k, lastSeen := range st.sessions {
		if lastSeen.Before(cutoff) {
			delete(st.sessions, k)
		}
	}
	if len(st.sessions) >= mcpMaxSessions {
		var oldestKey string
		var oldestTime time.Time
		for k, lastSeen := range st.sessions {
			if oldestKey == "" || lastSeen.Before(oldestTime) {
				oldestKey = k
				oldestTime = lastSeen
			}
		}
		if oldestKey != "" {
			delete(st.sessions, oldestKey)
		}
	}
	st.sessions[id] = now
	return id, nil
}

func (st *mcpSessionStore) touch(id string) bool {
	if st == nil || id == "" {
		return false
	}
	now := time.Now()
	cutoff := now.Add(-mcpSessionTTL)

	st.mu.Lock()
	defer st.mu.Unlock()

	lastSeen, ok := st.sessions[id]
	if !ok {
		return false
	}
	if lastSeen.Before(cutoff) {
		delete(st.sessions, id)
		return false
	}
	st.sessions[id] = now
	return true
}

func (st *mcpSessionStore) delete(id string) {
	if st == nil || id == "" {
		return
	}
	st.mu.Lock()
	delete(st.sessions, id)
	st.mu.Unlock()
}

func (s *Server) handleMCP(w http.ResponseWriter, r *http.Request) {
	if protoHeader := strings.TrimSpace(r.Header.Get("MCP-Protocol-Version")); protoHeader != "" {
		if !isSupportedMCPProtocolVersion(protoHeader) {
			log.Printf("[MCP] Rejecting unsupported MCP-Protocol-Version=%q method=%s", protoHeader, r.Method)
			http.Error(w, fmt.Sprintf("Unsupported MCP-Protocol-Version: %s", protoHeader), http.StatusBadRequest)
			return
		}
	}

	switch r.Method {
	case http.MethodGet:
		if strings.Contains(strings.ToLower(r.Header.Get("Accept")), "text/event-stream") {
			w.Header().Set("Allow", "POST, DELETE, OPTIONS")
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status":          "ok",
			"name":            "ackbar-mcp",
			"version":         version.Version,
			"protocolVersion": mcpDefaultProtocolVersion,
			"capabilities": map[string]any{
				"tools": map[string]any{},
			},
		})
		return

	case http.MethodDelete:
		sessID := strings.TrimSpace(r.Header.Get("Mcp-Session-Id"))
		if sessID == "" {
			http.Error(w, "Missing Mcp-Session-Id header", http.StatusBadRequest)
			return
		}
		s.mcpSessions.delete(sessID)
		w.WriteHeader(http.StatusNoContent)
		return

	case http.MethodPost:
		// Handled below.

	default:
		w.Header().Set("Allow", "GET, POST, DELETE, OPTIONS")
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 2<<20)
	bodyBytes, err := io.ReadAll(r.Body)
	if err != nil {
		sendMCPError(w, nil, mcp.CodeParseError, "Failed to read request body")
		return
	}

	var req mcp.JSONRPCRequest
	if err := json.Unmarshal(bodyBytes, &req); err != nil {
		sendMCPError(w, nil, mcp.CodeParseError, fmt.Sprintf("Parse error: %v", err))
		return
	}

	if req.Method != "initialize" {
		if sessID := strings.TrimSpace(r.Header.Get("Mcp-Session-Id")); sessID != "" {
			if !s.mcpSessions.touch(sessID) {
				http.Error(w, "MCP session not found", http.StatusNotFound)
				return
			}
		}
	}

	isNotification := req.ID == nil

	switch req.Method {
	case "initialize":
		var params mcp.InitializeParams
		if len(req.Params) > 0 {
			_ = json.Unmarshal(req.Params, &params)
		}
		negotiated := mcpDefaultProtocolVersion
		if isSupportedMCPProtocolVersion(params.ProtocolVersion) {
			negotiated = params.ProtocolVersion
		}
		if s.mcpSessions != nil {
			if sessID, err := s.mcpSessions.create(); err == nil {
				w.Header().Set("Mcp-Session-Id", sessID)
			}
		}
		res := mcp.InitializeResult{
			ProtocolVersion: negotiated,
			Capabilities: mcp.ServerCapabilities{
				Tools: &mcp.ToolsCapability{ListChanged: false},
			},
			ServerInfo: mcp.Implementation{
				Name:    "ackbar-mcp",
				Version: version.Version,
			},
			Instructions: "Ackbar Supervisor and Task Management MCP endpoint.",
		}
		sendMCPResult(w, req.ID, res)

	case "notifications/initialized", "initialized":
		if isNotification {
			w.WriteHeader(http.StatusAccepted)
		} else {
			sendMCPResult(w, req.ID, map[string]any{})
		}

	case "ping":
		if isNotification {
			w.WriteHeader(http.StatusAccepted)
		} else {
			sendMCPResult(w, req.ID, map[string]any{})
		}

	case "tools/list":
		tools := mcp.GetRegisteredTools()
		if !authHasScope(r.Context(), OAuthScopeControl) {
			filtered := make([]mcp.Tool, 0, len(tools))
			for _, t := range tools {
				if mcp.IsReadOnlyTool(t.Name) {
					filtered = append(filtered, t)
				}
			}
			tools = filtered
		}
		sendMCPResult(w, req.ID, mcp.ListToolsResult{Tools: tools})

	case "tools/call":
		var params mcp.CallToolParams
		if len(req.Params) > 0 {
			if err := json.Unmarshal(req.Params, &params); err != nil {
				sendMCPError(w, req.ID, mcp.CodeInvalidParams, fmt.Sprintf("Invalid params: %v", err))
				return
			}
		}

		if !authHasScope(r.Context(), OAuthScopeControl) && !mcp.IsReadOnlyTool(params.Name) {
			sendMCPResult(w, req.ID, &mcp.CallToolResult{
				IsError: true,
				Content: []mcp.ToolContent{{
					Type: "text",
					Text: fmt.Sprintf("insufficient_scope: tool %q requires %s scope", params.Name, OAuthScopeControl),
				}},
			})
			return
		}

		sessionID := r.Header.Get("X-Ackbar-Session-ID")
		if sessionID == "" {
			sessionID = r.URL.Query().Get("session_id")
		}
		if sessionID == "" {
			sessionID = r.URL.Query().Get("id")
		}

		localBaseURL := "http://127.0.0.1:7777"
		if addr, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr); ok && addr != nil {
			localBaseURL = "http://" + addr.String()
		}

		wsRoot, _ := s.workspacesRoot()
		enforcer := newMCPWorkspaceEnforcer(s.db, authAllowedWorkspaces(r.Context()), wsRoot)
		if enforcer.restricted() && sessionID != "" {
			if !enforcer.resolveSessionAllowed(r.Context(), s, localBaseURL, sessionID) {
				sendMCPResult(w, req.ID, forbiddenWorkspaceResult(fmt.Sprintf("caller session %q is outside allowed workspaces or not found", sessionID)))
				return
			}
		}
		if denied := enforcer.checkToolCall(r.Context(), s, localBaseURL, params.Name, params.Arguments, sessionID); denied != nil {
			sendMCPResult(w, req.ID, denied)
			return
		}
		if params.Name == "get_standup_report" {
			if scopedRes, handled := enforcer.executeScopedStandup(s, params.Arguments); handled {
				sendMCPResult(w, req.ID, scopedRes)
				return
			}
		}

		client := mcp.NewDaemonClient(localBaseURL, sessionID)
		if enforcer.restricted() {
			client.HTTPClient = &http.Client{
				Timeout:   20 * time.Second,
				Transport: enforcer.wrapTransport(http.DefaultTransport),
			}
		}
		// Use the daemon's configured static token for internal loopback calls so OAuth
		// and MCP tokens stay confined to /v1/mcp while scope and workspace enforcement happen above.
		if tok := s.activeToken(); tok != "" {
			client.Token = tok
		} else if auth := r.Header.Get("Authorization"); auth != "" {
			client.Token = strings.TrimPrefix(auth, "Bearer ")
		} else if tok := r.Header.Get("X-Ackbar-Token"); tok != "" {
			client.Token = tok
		}

		callRes, err := mcp.ExecuteTool(r.Context(), client, params.Name, params.Arguments)
		if err != nil {
			callRes = &mcp.CallToolResult{
				IsError: true,
				Content: []mcp.ToolContent{{Type: "text", Text: err.Error()}},
			}
		}
		sendMCPResult(w, req.ID, callRes)

	default:
		if isNotification {
			w.WriteHeader(http.StatusAccepted)
		} else {
			sendMCPError(w, req.ID, mcp.CodeMethodNotFound, fmt.Sprintf("Method not found: %s", req.Method))
		}
	}
}

func sendMCPResult(w http.ResponseWriter, id any, result any) {
	resp := mcp.JSONRPCResponse{
		JSONRPC: "2.0",
		ID:      id,
		Result:  result,
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

func sendMCPError(w http.ResponseWriter, id any, code int, message string) {
	resp := mcp.JSONRPCResponse{
		JSONRPC: "2.0",
		ID:      id,
		Error: &mcp.JSONRPCError{
			Code:    code,
			Message: message,
		},
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}
