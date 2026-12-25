package daemon

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"
)

const maxHierarchyBodyBytes = 64 << 10

func (s *Server) broadcastWorkspacesUpdated(workspaceID, action string) {
	payload, err := json.Marshal(map[string]string{
		"workspace_id": workspaceID,
		"action":       action,
	})
	if err != nil {
		return
	}
	msg := string(payload)

	s.subMutex.Lock()
	defer s.subMutex.Unlock()

	for ch := range s.workspaceSubscribers {
		select {
		case ch <- msg:
		default:
		}
	}
}

func (s *Server) broadcastHierarchySessions(workspaceID, projectID, subprojectID string) {
	if s == nil || s.db == nil {
		return
	}
	sessions, err := s.db.ListSessionsFiltered(true, true)
	if err != nil {
		return
	}
	for _, sess := range sessions {
		if sess == nil {
			continue
		}
		if (subprojectID != "" && sess.SubprojectID == subprojectID) ||
			(subprojectID == "" && projectID != "" && sess.ProjectID == projectID) ||
			(subprojectID == "" && projectID == "" && workspaceID != "" && sess.WorkspaceID == workspaceID) {
			s.broadcastProjected(sess)
		}
	}
}

func writeHierarchyError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrHierarchyInvalid), errors.Is(err, ErrInvalidGitURL):
		http.Error(w, err.Error(), http.StatusBadRequest)
	case errors.Is(err, ErrHierarchyConflict):
		http.Error(w, err.Error(), http.StatusConflict)
	case errors.Is(err, ErrHierarchyNotFound):
		http.Error(w, err.Error(), http.StatusNotFound)
	default:
		log.Printf("[Workspaces] internal error: %v", err)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
	}
}

func writeInternalError(w http.ResponseWriter, ctx string, err error) {
	log.Printf("[Workspaces] %s: %v", ctx, err)
	http.Error(w, "Internal server error", http.StatusInternalServerError)
}

func (s *Server) validateWorkspaceDefaults(defaultAgent string, agentAccounts map[string]string) (string, map[string]string, string) {
	reg := s.PluginRegistry()
	hasPlugins := reg != nil && len(reg.Keys()) > 0
	canonDefault := strings.TrimSpace(defaultAgent)
	if canonDefault != "" {
		canonDefault = s.canonicalAgentName(canonDefault)
		if hasPlugins {
			if _, ok := reg.Get(canonDefault); !ok {
				return "", nil, "Unknown default_agent: " + defaultAgent
			}
		}
	}

	var cleanAccounts map[string]string
	if len(agentAccounts) > 0 {
		cleanAccounts = make(map[string]string, len(agentAccounts))
		for rawAgent, accID := range agentAccounts {
			accID = strings.TrimSpace(accID)
			if accID == "" {
				continue
			}
			canon := s.canonicalAgentName(rawAgent)
			if hasPlugins {
				if _, ok := reg.Get(canon); !ok {
					return "", nil, "Unknown agent key in agent_accounts: " + rawAgent
				}
			}
			cleanAccounts[canon] = accID
		}
	}
	return canonDefault, cleanAccounts, ""
}

// resolveWorkspaceSpawnDefaults resolves workspace-level default_agent and per-agent account_id.
// Explicit request values always win; missing workspace account profiles fall back gracefully.
func (s *Server) resolveWorkspaceSpawnDefaults(workspaceID, projectID, subprojectID, nodePath, agent, accountID string) (resolvedAgent, resolvedAccountID string, ws *Workspace) {
	resolvedAgent = strings.TrimSpace(agent)
	resolvedAccountID = strings.TrimSpace(accountID)
	if s == nil || s.db == nil {
		return resolvedAgent, resolvedAccountID, nil
	}

	if workspaceID != "" {
		ws, _ = s.db.GetWorkspace(workspaceID)
		if ws == nil {
			return resolvedAgent, resolvedAccountID, nil
		}
	} else {
		if projectID != "" {
			if proj, _ := s.db.GetProject(projectID); proj != nil {
				ws, _ = s.db.GetWorkspace(proj.WorkspaceID)
			}
		}
		if ws == nil && subprojectID != "" {
			if sp, _ := s.db.GetSubproject(subprojectID); sp != nil {
				if proj, _ := s.db.GetProject(sp.ProjectID); proj != nil {
					ws, _ = s.db.GetWorkspace(proj.WorkspaceID)
				}
			}
		}
		if ws == nil && nodePath != "" {
			wsName, _, _ := splitLegacyPath(nodePath)
			if wsName != "" {
				ws, _ = s.db.GetWorkspaceByName(wsName)
			}
		}
	}
	if ws == nil {
		return resolvedAgent, resolvedAccountID, nil
	}

	if resolvedAgent == "" && ws.DefaultAgent != "" {
		resolvedAgent = s.canonicalAgentName(ws.DefaultAgent)
	}
	if resolvedAccountID == "" && resolvedAgent != "" && len(ws.AgentAccounts) > 0 {
		canon := s.canonicalAgentName(resolvedAgent)
		if candidate := strings.TrimSpace(ws.AgentAccounts[canon]); candidate != "" && candidate != "default" {
			if acc, err := s.db.GetAccount(candidate); err == nil && acc != nil {
				resolvedAccountID = acc.ID
			} else if !strings.Contains(candidate, ":") {
				if acc, err := s.db.GetAccount(canon + ":" + candidate); err == nil && acc != nil {
					resolvedAccountID = acc.ID
				}
			}
		}
	}
	return resolvedAgent, resolvedAccountID, ws
}

func (s *Server) handleWorkspaces(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		if r.URL.Query().Get("federated") == "true" {
			s.PullFromPeersWithTimeout(r.Context(), 1500*time.Millisecond)
		}
		includeTree := r.URL.Query().Get("include_tree") != "false"
		list, err := s.db.ListWorkspaces(includeTree)
		if err != nil {
			writeInternalError(w, "list workspaces", err)
			return
		}
		if list == nil {
			list = []Workspace{}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(list)

	case http.MethodPost:
		r.Body = http.MaxBytesReader(w, r.Body, maxHierarchyBodyBytes)
		var dto struct {
			Name          string            `json:"name"`
			DefaultAgent  string            `json:"default_agent"`
			AgentAccounts map[string]string `json:"agent_accounts"`
		}
		if err := json.NewDecoder(r.Body).Decode(&dto); err != nil {
			http.Error(w, "Invalid payload", http.StatusBadRequest)
			return
		}
		canonAgent, cleanAccounts, errMsg := s.validateWorkspaceDefaults(dto.DefaultAgent, dto.AgentAccounts)
		if errMsg != "" {
			http.Error(w, errMsg, http.StatusBadRequest)
			return
		}
		now := time.Now().UTC()
		ws := Workspace{
			Name:          dto.Name,
			DefaultAgent:  canonAgent,
			AgentAccounts: cleanAccounts,
			CreatedAt:     now,
			UpdatedAt:     now,
		}
		if err := s.db.CreateWorkspace(&ws); err != nil {
			writeHierarchyError(w, err)
			return
		}
		s.pushSyncPayload(&SyncStatePayload{Workspaces: []Workspace{ws}})
		s.broadcastWorkspacesUpdated(ws.ID, "create")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(ws)

	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleWorkspaceByID(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/v1/workspaces/")
	rest = strings.Trim(rest, "/")
	if rest == "" {
		http.Error(w, "Missing workspace id", http.StatusBadRequest)
		return
	}
	parts := strings.Split(rest, "/")
	wsID := parts[0]

	if len(parts) == 2 && parts[1] == "projects" {
		s.handleWorkspaceProjects(w, r, wsID)
		return
	}
	if len(parts) != 1 {
		http.Error(w, "Not found", http.StatusNotFound)
		return
	}

	switch r.Method {
	case http.MethodGet:
		ws, err := s.db.GetWorkspace(wsID)
		if err != nil {
			writeInternalError(w, "get workspace", err)
			return
		}
		if ws == nil {
			http.Error(w, "Workspace not found", http.StatusNotFound)
			return
		}
		if r.URL.Query().Get("include_tree") != "false" {
			ws.Projects, _ = s.db.ListProjects(ws.ID, true)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(ws)

	case http.MethodPut:
		existing, err := s.db.GetWorkspace(wsID)
		if err != nil {
			writeInternalError(w, "get workspace for update", err)
			return
		}
		if existing == nil {
			http.Error(w, "Workspace not found", http.StatusNotFound)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxHierarchyBodyBytes)
		var req struct {
			Name          *string           `json:"name"`
			DefaultAgent  *string           `json:"default_agent"`
			AgentAccounts map[string]string `json:"agent_accounts"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "Invalid payload", http.StatusBadRequest)
			return
		}
		oldName := existing.Name
		if req.Name != nil {
			existing.Name = *req.Name
		}
		if req.DefaultAgent != nil {
			existing.DefaultAgent = *req.DefaultAgent
		}
		if req.AgentAccounts != nil {
			existing.AgentAccounts = req.AgentAccounts
		}
		canonAgent, cleanAccounts, errMsg := s.validateWorkspaceDefaults(existing.DefaultAgent, existing.AgentAccounts)
		if errMsg != "" {
			http.Error(w, errMsg, http.StatusBadRequest)
			return
		}
		existing.DefaultAgent = canonAgent
		existing.AgentAccounts = cleanAccounts
		existing.UpdatedAt = time.Now().UTC()
		if err := s.db.UpdateWorkspace(existing); err != nil {
			writeHierarchyError(w, err)
			return
		}
		s.pushSyncPayload(&SyncStatePayload{Workspaces: []Workspace{*existing}})
		s.broadcastWorkspacesUpdated(existing.ID, "update")
		if oldName != existing.Name {
			s.broadcastHierarchySessions(existing.ID, "", "")
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(existing)

	case http.MethodDelete:
		before := time.Now().UTC().Add(-time.Millisecond)
		if err := s.db.DeleteWorkspace(wsID); err != nil {
			writeHierarchyError(w, err)
			return
		}
		if state, err := s.db.GetSyncStateSince(before, s.HostName()); err == nil && state != nil {
			s.pushSyncPayload(state)
		}
		s.broadcastWorkspacesUpdated(wsID, "delete")
		s.broadcastNotesChanged("", "workspace_delete")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"deleted"}`))

	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleWorkspaceProjects(w http.ResponseWriter, r *http.Request, wsID string) {
	switch r.Method {
	case http.MethodGet:
		ws, err := s.db.GetWorkspace(wsID)
		if err != nil {
			writeInternalError(w, "get workspace for projects", err)
			return
		}
		if ws == nil {
			http.Error(w, "Workspace not found", http.StatusNotFound)
			return
		}
		list, err := s.db.ListProjects(wsID, true)
		if err != nil {
			writeInternalError(w, "list projects", err)
			return
		}
		if list == nil {
			list = []Project{}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(list)

	case http.MethodPost:
		r.Body = http.MaxBytesReader(w, r.Body, maxHierarchyBodyBytes)
		var dto struct {
			Name       string `json:"name"`
			ProjectDir string `json:"project_dir"`
			GitURL     string `json:"git_url"`
		}
		if err := json.NewDecoder(r.Body).Decode(&dto); err != nil {
			http.Error(w, "Invalid payload", http.StatusBadRequest)
			return
		}
		now := time.Now().UTC()
		proj := Project{
			WorkspaceID: wsID,
			Name:        dto.Name,
			ProjectDir:  dto.ProjectDir,
			GitURL:      dto.GitURL,
			CreatedAt:   now,
			UpdatedAt:   now,
		}
		if err := s.db.CreateProject(&proj); err != nil {
			writeHierarchyError(w, err)
			return
		}
		s.pushSyncPayload(&SyncStatePayload{Projects: []Project{proj}})
		s.broadcastWorkspacesUpdated(wsID, "project_create")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(proj)

	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleProjectByID(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/v1/projects/")
	rest = strings.Trim(rest, "/")
	if rest == "" {
		http.Error(w, "Missing project id", http.StatusBadRequest)
		return
	}
	parts := strings.Split(rest, "/")
	projID := parts[0]

	if len(parts) == 2 && parts[1] == "subprojects" {
		s.handleProjectSubprojects(w, r, projID)
		return
	}
	if len(parts) != 1 {
		http.Error(w, "Not found", http.StatusNotFound)
		return
	}

	switch r.Method {
	case http.MethodGet:
		proj, err := s.db.GetProject(projID)
		if err != nil {
			writeInternalError(w, "get project", err)
			return
		}
		if proj == nil {
			http.Error(w, "Project not found", http.StatusNotFound)
			return
		}
		proj.Subprojects, _ = s.db.ListSubprojects(proj.ID)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(proj)

	case http.MethodPut:
		existing, err := s.db.GetProject(projID)
		if err != nil {
			writeInternalError(w, "get project for update", err)
			return
		}
		if existing == nil {
			http.Error(w, "Project not found", http.StatusNotFound)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxHierarchyBodyBytes)
		var req struct {
			Name       *string `json:"name"`
			ProjectDir *string `json:"project_dir"`
			GitURL     *string `json:"git_url"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "Invalid payload", http.StatusBadRequest)
			return
		}
		oldName := existing.Name
		if req.Name != nil {
			existing.Name = *req.Name
		}
		if req.ProjectDir != nil {
			existing.ProjectDir = *req.ProjectDir
		}
		if req.GitURL != nil {
			existing.GitURL = *req.GitURL
		}
		existing.UpdatedAt = time.Now().UTC()
		if err := s.db.UpdateProject(existing); err != nil {
			writeHierarchyError(w, err)
			return
		}
		s.pushSyncPayload(&SyncStatePayload{Projects: []Project{*existing}})
		s.broadcastWorkspacesUpdated(existing.WorkspaceID, "project_update")
		if oldName != existing.Name {
			s.broadcastHierarchySessions("", existing.ID, "")
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(existing)

	case http.MethodDelete:
		existing, _ := s.db.GetProject(projID)
		before := time.Now().UTC().Add(-time.Millisecond)
		if err := s.db.DeleteProject(projID); err != nil {
			writeHierarchyError(w, err)
			return
		}
		if state, err := s.db.GetSyncStateSince(before, s.HostName()); err == nil && state != nil {
			s.pushSyncPayload(state)
		}
		wsID := ""
		if existing != nil {
			wsID = existing.WorkspaceID
		}
		s.broadcastWorkspacesUpdated(wsID, "project_delete")
		s.broadcastNotesChanged("", "project_delete")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"deleted"}`))

	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleProjectSubprojects(w http.ResponseWriter, r *http.Request, projID string) {
	switch r.Method {
	case http.MethodGet:
		proj, err := s.db.GetProject(projID)
		if err != nil {
			writeInternalError(w, "get project for subprojects", err)
			return
		}
		if proj == nil {
			http.Error(w, "Project not found", http.StatusNotFound)
			return
		}
		list, err := s.db.ListSubprojects(projID)
		if err != nil {
			writeInternalError(w, "list subprojects", err)
			return
		}
		if list == nil {
			list = []Subproject{}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(list)

	case http.MethodPost:
		r.Body = http.MaxBytesReader(w, r.Body, maxHierarchyBodyBytes)
		var dto struct {
			Name       string `json:"name"`
			ProjectDir string `json:"project_dir"`
			GitURL     string `json:"git_url"`
			Subpath    string `json:"subpath"`
		}
		if err := json.NewDecoder(r.Body).Decode(&dto); err != nil {
			http.Error(w, "Invalid payload", http.StatusBadRequest)
			return
		}
		now := time.Now().UTC()
		sp := Subproject{
			ProjectID:  projID,
			Name:       dto.Name,
			ProjectDir: dto.ProjectDir,
			GitURL:     dto.GitURL,
			Subpath:    dto.Subpath,
			CreatedAt:  now,
			UpdatedAt:  now,
		}
		if err := s.db.CreateSubproject(&sp); err != nil {
			writeHierarchyError(w, err)
			return
		}
		s.pushSyncPayload(&SyncStatePayload{Subprojects: []Subproject{sp}})
		wsID := ""
		if proj, _ := s.db.GetProject(projID); proj != nil {
			wsID = proj.WorkspaceID
		}
		s.broadcastWorkspacesUpdated(wsID, "subproject_create")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(sp)

	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleSubprojectByID(w http.ResponseWriter, r *http.Request) {
	subID := strings.Trim(strings.TrimPrefix(r.URL.Path, "/v1/subprojects/"), "/")
	if subID == "" || strings.Contains(subID, "/") {
		http.Error(w, "Invalid subproject id", http.StatusBadRequest)
		return
	}

	switch r.Method {
	case http.MethodGet:
		sp, err := s.db.GetSubproject(subID)
		if err != nil {
			writeInternalError(w, "get subproject", err)
			return
		}
		if sp == nil {
			http.Error(w, "Subproject not found", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(sp)

	case http.MethodPut:
		existing, err := s.db.GetSubproject(subID)
		if err != nil {
			writeInternalError(w, "get subproject for update", err)
			return
		}
		if existing == nil {
			http.Error(w, "Subproject not found", http.StatusNotFound)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxHierarchyBodyBytes)
		var req struct {
			Name       *string `json:"name"`
			ProjectDir *string `json:"project_dir"`
			GitURL     *string `json:"git_url"`
			Subpath    *string `json:"subpath"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "Invalid payload", http.StatusBadRequest)
			return
		}
		oldName := existing.Name
		if req.Name != nil {
			existing.Name = *req.Name
		}
		if req.ProjectDir != nil {
			existing.ProjectDir = *req.ProjectDir
		}
		if req.GitURL != nil {
			existing.GitURL = *req.GitURL
		}
		if req.Subpath != nil {
			existing.Subpath = *req.Subpath
		}
		existing.UpdatedAt = time.Now().UTC()
		if err := s.db.UpdateSubproject(existing); err != nil {
			writeHierarchyError(w, err)
			return
		}
		s.pushSyncPayload(&SyncStatePayload{Subprojects: []Subproject{*existing}})
		wsID := ""
		if proj, _ := s.db.GetProject(existing.ProjectID); proj != nil {
			wsID = proj.WorkspaceID
		}
		s.broadcastWorkspacesUpdated(wsID, "subproject_update")
		if oldName != existing.Name {
			s.broadcastHierarchySessions("", "", existing.ID)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(existing)

	case http.MethodDelete:
		existing, _ := s.db.GetSubproject(subID)
		before := time.Now().UTC().Add(-time.Millisecond)
		if err := s.db.DeleteSubproject(subID); err != nil {
			writeHierarchyError(w, err)
			return
		}
		if state, err := s.db.GetSyncStateSince(before, s.HostName()); err == nil && state != nil {
			s.pushSyncPayload(state)
		}
		wsID := ""
		if existing != nil {
			if proj, _ := s.db.GetProject(existing.ProjectID); proj != nil {
				wsID = proj.WorkspaceID
			}
		}
		s.broadcastWorkspacesUpdated(wsID, "subproject_delete")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"deleted"}`))

	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}
