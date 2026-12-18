package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"ackbar/internal/mcp"
)

type mcpWorkspaceEnforcer struct {
	db                   *DB
	isRestricted         bool
	allowedIDs           map[string]bool
	allowedNames         map[string]string
	allowedNamesList     []string
	allowedProjectIDs    map[string]bool
	allowedProjectNames  map[string]bool
	allowedSubprojectIDs map[string]bool
	allowedDirs          []string
}

func newMCPWorkspaceEnforcer(db *DB, allowedWorkspaceIDs []string) *mcpWorkspaceEnforcer {
	e := &mcpWorkspaceEnforcer{
		db:                   db,
		isRestricted:         len(allowedWorkspaceIDs) > 0,
		allowedIDs:           make(map[string]bool),
		allowedNames:         make(map[string]string),
		allowedProjectIDs:    make(map[string]bool),
		allowedProjectNames:  make(map[string]bool),
		allowedSubprojectIDs: make(map[string]bool),
	}
	if !e.isRestricted {
		return e
	}
	for _, raw := range allowedWorkspaceIDs {
		if id := strings.TrimSpace(raw); id != "" {
			e.allowedIDs[id] = true
		}
	}
	if db == nil {
		return e
	}

	dirSet := make(map[string]bool)
	addDir := func(raw string) {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return
		}
		clean := filepath.Clean(trimmed)
		if clean == "." || clean == "/" {
			return
		}
		if !dirSet[clean] {
			dirSet[clean] = true
			e.allowedDirs = append(e.allowedDirs, clean)
		}
	}

	if workspaces, err := db.ListWorkspaces(true); err == nil {
		for _, ws := range workspaces {
			if !e.allowedIDs[ws.ID] {
				continue
			}
			wsName := strings.TrimSpace(ws.Name)
			if wsName != "" {
				lower := strings.ToLower(wsName)
				if _, exists := e.allowedNames[lower]; !exists {
					e.allowedNames[lower] = wsName
					e.allowedNamesList = append(e.allowedNamesList, wsName)
				}
			}
			for _, p := range ws.Projects {
				e.allowedProjectIDs[p.ID] = true
				if pn := strings.ToLower(strings.TrimSpace(p.Name)); pn != "" {
					e.allowedProjectNames[pn] = true
				}
				addDir(p.ProjectDir)
				for _, sp := range p.Subprojects {
					e.allowedSubprojectIDs[sp.ID] = true
					addDir(sp.ProjectDir)
				}
			}
		}
	}
	sort.Strings(e.allowedNamesList)

	if nhps, err := db.ListNodeHostPaths(""); err == nil {
		for _, nhp := range nhps {
			if e.matchesNodePath(nhp.NodePath) {
				addDir(nhp.ProjectDir)
			}
		}
	}
	return e
}

func (e *mcpWorkspaceEnforcer) restricted() bool {
	return e != nil && e.isRestricted
}

func (e *mcpWorkspaceEnforcer) matchesWorkspaceID(id string) bool {
	if !e.restricted() {
		return true
	}
	return e.allowedIDs[strings.TrimSpace(id)]
}

func (e *mcpWorkspaceEnforcer) matchesNodePath(nodePath string) bool {
	if !e.restricted() {
		return true
	}
	cleaned := strings.Trim(strings.TrimSpace(nodePath), "/")
	if cleaned == "" {
		return false
	}
	firstSeg := strings.ToLower(strings.TrimSpace(strings.SplitN(cleaned, "/", 2)[0]))
	if firstSeg == "" {
		return false
	}
	_, ok := e.allowedNames[firstSeg]
	return ok
}

func (e *mcpWorkspaceEnforcer) matchesDirectory(dir string) bool {
	if !e.restricted() {
		return true
	}
	trimmed := strings.TrimSpace(dir)
	if trimmed == "" {
		return false
	}
	clean := filepath.Clean(trimmed)
	if clean == "." || clean == "/" {
		return false
	}
	for _, allowed := range e.allowedDirs {
		if clean == allowed || strings.HasPrefix(clean, allowed+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

func (e *mcpWorkspaceEnforcer) matchesEntity(workspaceID, projectID, subprojectID, nodePath string) bool {
	if !e.restricted() {
		return true
	}
	if wsID := strings.TrimSpace(workspaceID); wsID != "" && e.allowedIDs[wsID] {
		return true
	}
	if pID := strings.TrimSpace(projectID); pID != "" && e.allowedProjectIDs[pID] {
		return true
	}
	if spID := strings.TrimSpace(subprojectID); spID != "" && e.allowedSubprojectIDs[spID] {
		return true
	}
	return e.matchesNodePath(nodePath)
}

func (e *mcpWorkspaceEnforcer) matchesSession(sess *Session) bool {
	if !e.restricted() {
		return true
	}
	if sess == nil {
		return false
	}
	if e.matchesEntity(sess.WorkspaceID, sess.ProjectID, sess.SubprojectID, sess.NodePath) {
		return true
	}
	return e.matchesDirectory(sess.Cwd)
}

func (e *mcpWorkspaceEnforcer) matchesSessionMap(m map[string]any) bool {
	if !e.restricted() {
		return true
	}
	if m == nil {
		return false
	}
	if e.matchesEntity(
		mcpArgString(m, "workspace_id"),
		mcpArgString(m, "project_id"),
		mcpArgString(m, "subproject_id"),
		mcpArgString(m, "node_path"),
	) {
		return true
	}
	return e.matchesDirectory(mcpArgString(m, "cwd"))
}

func (e *mcpWorkspaceEnforcer) matchesTask(t *Task) bool {
	if !e.restricted() {
		return true
	}
	if t == nil {
		return false
	}
	if e.matchesNodePath(TaskNodePath(t)) || e.matchesNodePath(t.GroupName) {
		return true
	}
	for _, ws := range t.Workstreams {
		if e.matchesNodePath(ws.RepoNodePath) {
			return true
		}
	}
	return false
}

func (e *mcpWorkspaceEnforcer) matchesTaskMap(m map[string]any) bool {
	if !e.restricted() {
		return true
	}
	if m == nil {
		return false
	}
	if e.matchesWorkspaceID(mcpArgString(m, "workspace_id")) {
		return true
	}
	if e.matchesNodePath(mcpArgString(m, "group_name")) ||
		e.matchesNodePath(mcpArgString(m, "node_path")) ||
		e.matchesNodePath(mcpArgString(m, "project_node_path")) {
		return true
	}
	if workstreams, ok := m["workstreams"].([]any); ok {
		for _, wsItem := range workstreams {
			if wsMap, ok := wsItem.(map[string]any); ok {
				if e.matchesNodePath(mcpArgString(wsMap, "repo_node_path")) {
					return true
				}
			}
		}
	}
	return false
}

func (e *mcpWorkspaceEnforcer) matchesRetroMap(m map[string]any) bool {
	if !e.restricted() {
		return true
	}
	if m == nil {
		return false
	}
	if np := mcpArgString(m, "node_path"); np != "" {
		return e.matchesNodePath(np)
	}
	if metrics, ok := m["metrics"].(map[string]any); ok && metrics != nil {
		if np := mcpArgString(metrics, "node_path"); np != "" {
			return e.matchesNodePath(np)
		}
		if repo := mcpArgString(metrics, "repo"); strings.Contains(repo, "/") {
			return e.matchesNodePath(repo)
		}
	}
	if taskID := mcpArgString(m, "task_id"); taskID != "" && e.db != nil {
		if task, err := e.db.GetTaskByID(taskID); err == nil && task != nil {
			return e.matchesTask(task)
		}
	}
	return false
}

func mcpArgString(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	v, ok := m[key]
	if !ok || v == nil {
		return ""
	}
	switch val := v.(type) {
	case string:
		return strings.TrimSpace(val)
	case float64:
		return fmt.Sprintf("%.0f", val)
	case int:
		return strconv.Itoa(val)
	case int64:
		return strconv.FormatInt(val, 10)
	default:
		return strings.TrimSpace(fmt.Sprint(val))
	}
}

func forbiddenWorkspaceResult(msg string) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		IsError: true,
		Content: []mcp.ToolContent{{
			Type: "text",
			Text: "forbidden_workspace: " + msg,
		}},
	}
}

func (e *mcpWorkspaceEnforcer) resolveSessionAllowed(ctx context.Context, s *Server, localBaseURL, sessionID string) bool {
	if sessionID == "" {
		return false
	}
	if e.db != nil {
		if sess, err := e.db.GetSession(sessionID); err == nil && sess != nil {
			return e.matchesSession(sess)
		}
		if sess, err := e.db.GetSessionByAlias(sessionID); err == nil && sess != nil {
			return e.matchesSession(sess)
		}
	}
	if s == nil || localBaseURL == "" {
		return false
	}
	// Check federated remote sessions when not present locally.
	if hosts, err := e.db.ListHosts(); err != nil || len(hosts) == 0 {
		return false
	}
	reqCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, strings.TrimRight(localBaseURL, "/")+"/v1/sessions?federated=true", nil)
	if err != nil {
		return false
	}
	if tok := s.activeToken(); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false
	}
	var sessions []map[string]any
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&sessions); err != nil {
		return false
	}
	for _, sess := range sessions {
		if mcpArgString(sess, "id") == sessionID ||
			mcpArgString(sess, "old_id") == sessionID ||
			mcpArgString(sess, "native_id") == sessionID {
			return e.matchesSessionMap(sess)
		}
	}
	return false
}

func (e *mcpWorkspaceEnforcer) checkToolCall(ctx context.Context, s *Server, localBaseURL, toolName string, args map[string]any, headerSessionID string) *mcp.CallToolResult {
	if !e.restricted() {
		return nil
	}

	switch toolName {
	case "list_hosts", "list_workspaces", "list_sessions", "list_tasks":
		return nil

	case "get_current_task":
		if wt := mcpArgString(args, "worktree_path"); wt != "" && e.db != nil {
			if task, err := e.db.GetTaskByWorktree(wt); err == nil && task != nil && !e.matchesTask(task) {
				return forbiddenWorkspaceResult("task for worktree_path is outside allowed workspaces")
			}
		}
		return nil

	case "list_retros":
		if np := mcpArgString(args, "node_path"); np != "" && !e.matchesNodePath(np) {
			return forbiddenWorkspaceResult(fmt.Sprintf("node_path %q is outside allowed workspaces", np))
		}
		if repo := mcpArgString(args, "repo"); strings.Contains(repo, "/") && !e.matchesNodePath(repo) {
			return forbiddenWorkspaceResult(fmt.Sprintf("repo %q is outside allowed workspaces", repo))
		}
		if taskID := mcpArgString(args, "task_id"); taskID != "" {
			if e.db == nil {
				return forbiddenWorkspaceResult("cannot verify task workspace")
			}
			task, err := e.db.GetTaskByID(taskID)
			if err != nil || task == nil || !e.matchesTask(task) {
				return forbiddenWorkspaceResult(fmt.Sprintf("task %q is outside allowed workspaces", taskID))
			}
		}
		return nil

	case "get_standup_report":
		if group := mcpArgString(args, "group"); group != "" && !e.matchesNodePath(group) {
			return forbiddenWorkspaceResult(fmt.Sprintf("group %q is outside allowed workspaces", group))
		}
		return nil

	case "get_session_output", "send_session_input", "control_session", "wait_for_session":
		sessionID := mcpArgString(args, "session_id")
		if !e.resolveSessionAllowed(ctx, s, localBaseURL, sessionID) {
			return forbiddenWorkspaceResult(fmt.Sprintf("session %q is outside allowed workspaces or not found", sessionID))
		}
		return nil

	case "bind_supervisor_session":
		nodePath := mcpArgString(args, "node_path")
		if nodePath == "" {
			nodePath = mcpArgString(args, "project_node_path")
		}
		if !e.matchesNodePath(nodePath) {
			return forbiddenWorkspaceResult(fmt.Sprintf("node_path %q is outside allowed workspaces", nodePath))
		}
		sessionID := mcpArgString(args, "session_id")
		if sessionID == "" {
			sessionID = headerSessionID
		}
		if sessionID == "" || e.db == nil {
			return forbiddenWorkspaceResult("session_id cannot be verified against allowed workspaces")
		}
		sess, err := e.db.GetSession(sessionID)
		if err != nil || sess == nil {
			sess, _ = e.db.GetSessionByAlias(sessionID)
		}
		if sess == nil {
			return forbiddenWorkspaceResult(fmt.Sprintf("session %q not found", sessionID))
		}
		hasExistingBinding := strings.TrimSpace(sess.WorkspaceID) != "" ||
			strings.TrimSpace(sess.ProjectID) != "" ||
			strings.TrimSpace(sess.SubprojectID) != "" ||
			strings.TrimSpace(sess.NodePath) != ""
		if hasExistingBinding && !e.matchesSession(sess) {
			return forbiddenWorkspaceResult(fmt.Sprintf("session %q is bound to a disallowed workspace", sessionID))
		}
		return nil

	case "update_task", "report_blocker", "clear_blocker", "attach_deliverable", "merge_pull_request":
		taskID := mcpArgString(args, "task_id")
		if taskID == "" || e.db == nil {
			return forbiddenWorkspaceResult("task_id is required for workspace-scoped tokens")
		}
		task, err := e.db.GetTaskByID(taskID)
		if err != nil || task == nil || !e.matchesTask(task) {
			return forbiddenWorkspaceResult(fmt.Sprintf("task %q is outside allowed workspaces or not found", taskID))
		}
		if toolName == "update_task" {
			for _, key := range []string{"group_name", "group", "project_node_path", "node_path", "repo_node_path"} {
				if val := mcpArgString(args, key); val != "" && !e.matchesNodePath(val) {
					return forbiddenWorkspaceResult(fmt.Sprintf("%s %q is outside allowed workspaces", key, val))
				}
			}
		}
		return nil

	case "get_deliverable":
		delID := mcpArgString(args, "deliverable_id")
		if delID == "" {
			delID = mcpArgString(args, "id")
		}
		taskID := mcpArgString(args, "task_id")
		if e.db == nil || (delID == "" && taskID == "") {
			return forbiddenWorkspaceResult("deliverable_id or task_id is required for workspace-scoped tokens")
		}
		if taskID != "" {
			task, err := e.db.GetTaskByID(taskID)
			if err != nil || task == nil || !e.matchesTask(task) {
				return forbiddenWorkspaceResult(fmt.Sprintf("task %q is outside allowed workspaces or not found", taskID))
			}
		}
		if delID != "" {
			del, err := e.db.GetTaskDeliverableByID(delID)
			if err != nil || del == nil {
				return forbiddenWorkspaceResult(fmt.Sprintf("deliverable %q not found", delID))
			}
			task, err := e.db.GetTaskByID(del.TaskID)
			if err != nil || task == nil || !e.matchesTask(task) {
				return forbiddenWorkspaceResult(fmt.Sprintf("deliverable %q belongs to a disallowed workspace", delID))
			}
		}
		return nil

	case "spawn_session":
		return e.checkSpawnSession(args)

	case "create_task":
		return e.checkCreateTask(args)

	case "propose_task":
		return e.checkProposeTask(args)

	case "create_note":
		return e.checkCreateNote(args)

	default:
		return forbiddenWorkspaceResult(fmt.Sprintf("tool %q is not permitted for workspace-scoped tokens", toolName))
	}
}

func (e *mcpWorkspaceEnforcer) checkSpawnSession(args map[string]any) *mcp.CallToolResult {
	hasTarget := false

	if wsID := mcpArgString(args, "workspace_id"); wsID != "" {
		hasTarget = true
		if !e.matchesWorkspaceID(wsID) {
			return forbiddenWorkspaceResult(fmt.Sprintf("workspace_id %q is outside allowed workspaces", wsID))
		}
	}
	if pID := mcpArgString(args, "project_id"); pID != "" {
		hasTarget = true
		if !e.allowedProjectIDs[pID] {
			return forbiddenWorkspaceResult(fmt.Sprintf("project_id %q is outside allowed workspaces", pID))
		}
	}
	if spID := mcpArgString(args, "subproject_id"); spID != "" {
		hasTarget = true
		if !e.allowedSubprojectIDs[spID] {
			return forbiddenWorkspaceResult(fmt.Sprintf("subproject_id %q is outside allowed workspaces", spID))
		}
	}
	if np := mcpArgString(args, "node_path"); np != "" {
		hasTarget = true
		if !e.matchesNodePath(np) {
			return forbiddenWorkspaceResult(fmt.Sprintf("node_path %q is outside allowed workspaces", np))
		}
	}
	if dir := mcpArgString(args, "directory"); dir != "" {
		hasTarget = true
		if !e.matchesDirectory(dir) {
			return forbiddenWorkspaceResult(fmt.Sprintf("directory %q does not belong to an allowed workspace", dir))
		}
	}
	if taskID := mcpArgString(args, "task_id"); taskID != "" {
		hasTarget = true
		if e.db == nil {
			return forbiddenWorkspaceResult("cannot verify task_id workspace")
		}
		task, err := e.db.GetTaskByID(taskID)
		if err != nil || task == nil || !e.matchesTask(task) {
			return forbiddenWorkspaceResult(fmt.Sprintf("task_id %q is outside allowed workspaces", taskID))
		}
	}

	if !hasTarget {
		return forbiddenWorkspaceResult("workspace-scoped token requires an explicit allowed workspace_id, project_id, subproject_id, node_path, or directory")
	}
	return nil
}

func (e *mcpWorkspaceEnforcer) checkCreateTask(args map[string]any) *mcp.CallToolResult {
	hasTarget := false

	for _, key := range []string{"project_node_path", "node_path", "group_name", "group", "repo_node_path"} {
		if val := mcpArgString(args, key); val != "" {
			hasTarget = true
			if !e.matchesNodePath(val) {
				return forbiddenWorkspaceResult(fmt.Sprintf("%s %q is outside allowed workspaces", key, val))
			}
		}
	}

	if reposRaw, ok := args["repos"].([]any); ok && len(reposRaw) > 0 {
		for _, item := range reposRaw {
			var repoPath string
			switch v := item.(type) {
			case string:
				repoPath = strings.TrimSpace(v)
			case map[string]any:
				repoPath = mcpArgString(v, "repo_node_path")
				if repoPath == "" {
					repoPath = mcpArgString(v, "path")
				}
			}
			if repoPath == "" {
				continue
			}
			hasTarget = true
			if !e.matchesNodePath(repoPath) {
				return forbiddenWorkspaceResult(fmt.Sprintf("repo %q is outside allowed workspaces", repoPath))
			}
		}
	}

	if !hasTarget {
		return forbiddenWorkspaceResult("workspace-scoped token requires an explicit allowed group_name, project_node_path, or repos")
	}
	return nil
}

func (e *mcpWorkspaceEnforcer) checkProposeTask(args map[string]any) *mcp.CallToolResult {
	groupName := mcpArgString(args, "group_name")
	if groupName == "" {
		groupName = mcpArgString(args, "group")
	}
	projectName := mcpArgString(args, "project_name")
	if projectName == "" {
		projectName = mcpArgString(args, "project")
	}
	if groupName == "" && strings.Contains(projectName, "/") {
		groupName = strings.SplitN(strings.Trim(projectName, "/"), "/", 2)[0]
	}
	if groupName == "" {
		return forbiddenWorkspaceResult("workspace-scoped token requires an explicit allowed group_name or Workspace/Project")
	}
	if !e.matchesNodePath(groupName) {
		return forbiddenWorkspaceResult(fmt.Sprintf("group_name %q is outside allowed workspaces", groupName))
	}
	return nil
}

func (e *mcpWorkspaceEnforcer) checkCreateNote(args map[string]any) *mcp.CallToolResult {
	hasTarget := false

	if wsID := mcpArgString(args, "workspace_id"); wsID != "" {
		hasTarget = true
		if !e.matchesWorkspaceID(wsID) {
			return forbiddenWorkspaceResult(fmt.Sprintf("workspace_id %q is outside allowed workspaces", wsID))
		}
	}
	if pID := mcpArgString(args, "project_id"); pID != "" {
		hasTarget = true
		if !e.allowedProjectIDs[pID] {
			return forbiddenWorkspaceResult(fmt.Sprintf("project_id %q is outside allowed workspaces", pID))
		}
	}
	if pnp := mcpArgString(args, "project_node_path"); pnp != "" {
		hasTarget = true
		cleaned := strings.Trim(pnp, "/")
		if strings.Contains(cleaned, "/") {
			if !e.matchesNodePath(cleaned) {
				return forbiddenWorkspaceResult(fmt.Sprintf("project_node_path %q is outside allowed workspaces", pnp))
			}
		} else if !e.allowedProjectNames[strings.ToLower(cleaned)] && !e.matchesNodePath(cleaned) {
			return forbiddenWorkspaceResult(fmt.Sprintf("project_node_path %q does not match an allowed workspace project", pnp))
		}
	}

	if !hasTarget {
		return forbiddenWorkspaceResult("workspace-scoped token requires an explicit allowed workspace_id, project_id, or project_node_path")
	}
	return nil
}

func (e *mcpWorkspaceEnforcer) executeScopedStandup(s *Server, args map[string]any) (*mcp.CallToolResult, bool) {
	if !e.restricted() || mcpArgString(args, "group") != "" {
		return nil, false
	}
	days := 1
	if dStr := mcpArgString(args, "days"); dStr != "" {
		if d, err := strconv.Atoi(dStr); err == nil && d > 0 {
			days = d
			if days > 60 {
				days = 60
			}
		}
	}
	if len(e.allowedNamesList) == 0 {
		return &mcp.CallToolResult{
			Content: []mcp.ToolContent{{Type: "text", Text: "No allowed workspaces available for standup report."}},
		}, true
	}

	var mdParts []string
	var spokenParts []string
	for _, wsName := range e.allowedNamesList {
		report, err := s.BuildStandupReport(wsName, days)
		if err != nil {
			return &mcp.CallToolResult{
				IsError: true,
				Content: []mcp.ToolContent{{Type: "text", Text: fmt.Sprintf("Failed to fetch standup: %v", err)}},
			}, true
		}
		if report.Markdown != "" {
			mdParts = append(mdParts, report.Markdown)
		}
		if report.SpokenBriefing != "" {
			spokenParts = append(spokenParts, report.SpokenBriefing)
		}
	}
	output := fmt.Sprintf("%s\n\n---\n🎙️ **Audio Briefing Text:**\n%s",
		strings.Join(mdParts, "\n\n"),
		strings.Join(spokenParts, " "),
	)
	return &mcp.CallToolResult{
		Content: []mcp.ToolContent{{Type: "text", Text: output}},
	}, true
}

// mcpScopeRoundTripper filters internal daemon list responses so workspace-scoped
// MCP tool executions never see entities outside their allowed workspaces.
type mcpScopeRoundTripper struct {
	base     http.RoundTripper
	enforcer *mcpWorkspaceEnforcer
}

func (e *mcpWorkspaceEnforcer) wrapTransport(base http.RoundTripper) http.RoundTripper {
	if !e.restricted() {
		return base
	}
	if base == nil {
		base = http.DefaultTransport
	}
	return &mcpScopeRoundTripper{base: base, enforcer: e}
}

func (rt *mcpScopeRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := rt.base.RoundTrip(req)
	if err != nil || resp == nil || req.Method != http.MethodGet || resp.StatusCode != http.StatusOK {
		return resp, err
	}

	path := req.URL.Path
	if path != "/v1/workspaces" && path != "/v1/sessions" && path != "/v1/tasks" && path != "/v1/retros" {
		return resp, nil
	}

	rawBody, readErr := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if readErr != nil {
		return nil, readErr
	}

	var filteredBody []byte
	switch path {
	case "/v1/workspaces":
		var items []map[string]any
		if json.Unmarshal(rawBody, &items) == nil {
			kept := make([]map[string]any, 0, len(items))
			for _, ws := range items {
				if rt.enforcer.matchesWorkspaceID(mcpArgString(ws, "id")) {
					kept = append(kept, ws)
				}
			}
			filteredBody, _ = json.Marshal(kept)
		}

	case "/v1/sessions":
		var items []map[string]any
		if json.Unmarshal(rawBody, &items) == nil {
			kept := make([]map[string]any, 0, len(items))
			for _, sess := range items {
				if rt.enforcer.matchesSessionMap(sess) {
					kept = append(kept, sess)
				}
			}
			filteredBody, _ = json.Marshal(kept)
		}

	case "/v1/tasks":
		var items []map[string]any
		if json.Unmarshal(rawBody, &items) == nil {
			kept := make([]map[string]any, 0, len(items))
			for _, task := range items {
				if rt.enforcer.matchesTaskMap(task) {
					kept = append(kept, task)
				}
			}
			filteredBody, _ = json.Marshal(kept)
		}

	case "/v1/retros":
		var obj map[string]any
		if json.Unmarshal(rawBody, &obj) == nil {
			if retrosRaw, ok := obj["retros"].([]any); ok {
				kept := make([]any, 0, len(retrosRaw))
				for _, item := range retrosRaw {
					if rMap, ok := item.(map[string]any); ok && rt.enforcer.matchesRetroMap(rMap) {
						kept = append(kept, rMap)
					}
				}
				obj["retros"] = kept
				if _, hasCount := obj["count"]; hasCount {
					obj["count"] = len(kept)
				}
				filteredBody, _ = json.Marshal(obj)
			}
		}
	}

	if filteredBody == nil {
		filteredBody = rawBody
	}
	resp.Body = io.NopCloser(bytes.NewReader(filteredBody))
	resp.ContentLength = int64(len(filteredBody))
	resp.Header.Set("Content-Length", strconv.Itoa(len(filteredBody)))
	return resp, nil
}
