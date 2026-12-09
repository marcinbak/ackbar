package daemon

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

type DocumentItem struct {
	Title         string `json:"title"`
	Path          string `json:"path"`
	RelPath       string `json:"rel_path"`
	Category      string `json:"category"`
	CategoryLabel string `json:"category_label"`
	Priority      int    `json:"priority"`
	Size          int64  `json:"size"`
	ModTime       string `json:"mod_time,omitempty"`
}

func classifyDoc(name string) (category, label string, priority int) {
	nl := strings.ToLower(name)
	switch {
	case nl == "task.md" || nl == "implementation_plan.md" || nl == "walkthrough.md":
		return "plan", "Active Plan", 10
	case strings.Contains(nl, "plan") || strings.Contains(nl, "todo") || strings.Contains(nl, "backlog"):
		return "plan", "Plan / Task", 8
	case nl == "agents.md" || nl == "claude.md" || nl == "architecture.md":
		return "guidelines", "Guidelines", 7
	case nl == "readme.md" || strings.HasPrefix(nl, "readme"):
		return "project", "Readme", 5
	case strings.Contains(nl, "prd") || strings.Contains(nl, "rfc") || strings.Contains(nl, "spec"):
		return "project", "Specification", 6
	case strings.Contains(nl, "guide") || strings.Contains(nl, "handover"):
		return "guidelines", "Guide", 6
	default:
		return "other", "Document", 2
	}
}

func getDocPriority(name string) int {
	_, _, prio := classifyDoc(name)
	return prio
}

func (s *Server) handleDocuments(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	cwd := r.URL.Query().Get("cwd")
	agent := r.URL.Query().Get("agent")
	nativeID := r.URL.Query().Get("native_id")
	sessionID := r.URL.Query().Get("session_id")

	// If sessionID is provided, attempt to resolve session metadata
	if sessionID != "" {
		if sess, err := s.db.GetSession(sessionID); err == nil && sess != nil {
			if cwd == "" {
				cwd = sess.Cwd
			}
			if agent == "" {
				agent = sess.Agent
			}
			if nativeID == "" {
				nativeID = sess.NativeID
			}
		}
	}

	home := s.effectiveHomeDir()
	if cwd == "" {
		cwd = home
	}

	var docs []DocumentItem
	seen := make(map[string]bool)

	addDoc := func(fullPath, title, relPath, category, categoryLabel string, priority int) {
		if seen[fullPath] {
			return
		}
		fi, err := os.Stat(fullPath)
		if err != nil || fi.IsDir() {
			return
		}
		seen[fullPath] = true
		docs = append(docs, DocumentItem{
			Title:         title,
			Path:          fullPath,
			RelPath:       relPath,
			Category:      category,
			CategoryLabel: categoryLabel,
			Priority:      priority,
			Size:          fi.Size(),
			ModTime:       fi.ModTime().Format(time.RFC3339),
		})
	}

	// 1. Scan root project directory for markdown files
	if entries, err := os.ReadDir(cwd); err == nil {
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			name := e.Name()
			nameLower := strings.ToLower(name)
			if strings.HasSuffix(nameLower, ".md") || strings.HasSuffix(nameLower, ".markdown") {
				full := filepath.Join(cwd, name)
				cat, label, prio := classifyDoc(name)
				addDoc(full, name, name, cat, label, prio)
			}
		}
	}

	// 2. Scan docs/ and doc/ subdirectories (up to 3 levels deep)
	for _, docDirName := range []string{"docs", "doc", "documentation"} {
		docDir := filepath.Join(cwd, docDirName)
		if dirExists(docDir) {
			_ = filepath.WalkDir(docDir, func(p string, d fs.DirEntry, err error) error {
				if err != nil || d == nil {
					return nil
				}
				if d.IsDir() {
					if IsProtectedHomeWalkDir(p, home, d.Name()) {
						return filepath.SkipDir
					}
					rel, _ := filepath.Rel(docDir, p)
					if strings.Count(rel, string(filepath.Separator)) > 3 {
						return filepath.SkipDir
					}
					return nil
				}
				nameLower := strings.ToLower(d.Name())
				if strings.HasSuffix(nameLower, ".md") || strings.HasSuffix(nameLower, ".markdown") {
					rel, _ := filepath.Rel(cwd, p)
					addDoc(p, d.Name(), rel, "docs", "Project Docs", 4)
				}
				return nil
			})
		}
	}

	// 3. Scan .claude/ directory if present
	s.agentAdapter("claude-code").ListWorkspaceDocuments(home, cwd, nativeID, addDoc)

	// 4. Scan agent-specific conversation/brain documents
	if agent != "" && agent != "claude-code" {
		s.agentAdapter(agent).ListWorkspaceDocuments(home, cwd, nativeID, addDoc)
	}

	// Sort by Priority descending, then ModTime descending, then Title
	sort.Slice(docs, func(i, j int) bool {
		if docs[i].Priority != docs[j].Priority {
			return docs[i].Priority > docs[j].Priority
		}
		if docs[i].ModTime != docs[j].ModTime {
			return docs[i].ModTime > docs[j].ModTime
		}
		return docs[i].Title < docs[j].Title
	})

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(docs)
}

func (s *Server) handleDocumentContent(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	docPath := r.URL.Query().Get("path")
	if docPath == "" {
		http.Error(w, "Missing path parameter", http.StatusBadRequest)
		return
	}

	sessionID := r.URL.Query().Get("session_id")
	if sessionID == "" {
		sessionID = r.URL.Query().Get("id")
	}
	cwdParam := r.URL.Query().Get("cwd")
	hostParam := r.URL.Query().Get("host")

	// Resolve session if ID provided
	var sess *Session
	if sessionID != "" {
		sess = s.resolveSessionForFile(sessionID)
	}

	targetHost := hostParam
	if targetHost == "" && sess != nil {
		targetHost = sess.Host
	}
	if targetHost == "" && sessionID != "" {
		parts := strings.Split(sessionID, ":")
		if len(parts) >= 2 && !strings.Contains(parts[1], "/") {
			targetHost = parts[1]
		}
	}

	// If remote host, proxy request
	if targetHost != "" && !s.isLocalHost(targetHost) {
		hostRec := s.resolveHost(targetHost)
		if hostRec != nil && hostRec.URL != "" {
			q := r.URL.Query()
			q.Del("host")
			targetURL := fmt.Sprintf("%s/v1/documents/content?%s", strings.TrimSuffix(hostRec.URL, "/"), q.Encode())
			fwdReq, err := http.NewRequestWithContext(r.Context(), r.Method, targetURL, nil)
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			if auth := r.Header.Get("Authorization"); auth != "" {
				fwdReq.Header.Set("Authorization", auth)
			} else if s.configuredToken != "" {
				fwdReq.Header.Set("Authorization", "Bearer "+s.configuredToken)
			}
			resp, err := http.DefaultClient.Do(fwdReq)
			if err != nil {
				http.Error(w, fmt.Sprintf("Failed to fetch document from remote host: %v", err), http.StatusBadGateway)
				return
			}
			defer resp.Body.Close()

			for k, vv := range resp.Header {
				if strings.HasPrefix(strings.ToLower(k), "access-control-allow-") {
					continue
				}
				for _, v := range vv {
					w.Header().Add(k, v)
				}
			}
			w.WriteHeader(resp.StatusCode)
			_, _ = io.Copy(w, resp.Body)
			return
		}
		http.Error(w, fmt.Sprintf("Remote host %q not found or unreachable", targetHost), http.StatusNotFound)
		return
	}

	effectiveSess, origCwd, err := s.applyEffectiveCwd(sess, cwdParam, targetHost)
	if err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}

	resolvedPath, err := s.resolveFilePathWithOrigCwd(effectiveSess, docPath, origCwd)
	if err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}

	fi, err := os.Stat(resolvedPath)
	if err != nil {
		http.Error(w, fmt.Sprintf("Failed to stat file: %v", err), http.StatusNotFound)
		return
	}
	if fi.IsDir() {
		http.Error(w, "Path is a directory", http.StatusBadRequest)
		return
	}
	if fi.Size() > 10*1024*1024 {
		http.Error(w, "Document exceeds maximum allowed size (10MB)", http.StatusBadRequest)
		return
	}

	content, err := os.ReadFile(resolvedPath)
	if err != nil {
		http.Error(w, fmt.Sprintf("Failed to read file: %v", err), http.StatusNotFound)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{
		"path":    resolvedPath,
		"content": string(content),
	})
}

func (s *Server) handleNodes(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		if r.URL.Query().Get("federated") == "true" {
			s.PullFromPeersWithTimeout(r.Context(), 1500*time.Millisecond)
		}
		nodes, err := s.db.ListNodes()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(nodes)

	case http.MethodPost:
		var node TreeNode
		if err := json.NewDecoder(r.Body).Decode(&node); err != nil {
			http.Error(w, "Invalid payload", http.StatusBadRequest)
			return
		}
		if node.Path == "" {
			http.Error(w, "Missing node path", http.StatusBadRequest)
			return
		}
		now := time.Now().UTC()
		if node.CreatedAt.IsZero() {
			node.CreatedAt = now
		}
		node.UpdatedAt = now
		if err := s.db.SaveNode(&node); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		if node.ProjectDir != "" {
			nhp := NodeHostPath{
				NodePath:   node.Path,
				Host:       s.HostName(),
				ProjectDir: node.ProjectDir,
				GitRemote:  node.GitURL,
				UpdatedAt:  now,
			}
			_ = s.db.SaveNodeHostPath(&nhp)
			s.pushSyncPayload(&SyncStatePayload{
				Nodes:         []TreeNode{node},
				NodeHostPaths: []NodeHostPath{nhp},
			})
		} else {
			s.pushSyncPayload(&SyncStatePayload{
				Nodes: []TreeNode{node},
			})
		}

		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"saved"}`))

	case http.MethodDelete:
		path := r.URL.Query().Get("path")
		if path == "" {
			http.Error(w, "Missing path parameter", http.StatusBadRequest)
			return
		}
		before := time.Now().UTC().Add(-time.Millisecond)
		if err := s.db.DeleteNode(path); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		if state, err := s.db.GetSyncStateSince(before, s.HostName()); err == nil && state != nil {
			s.pushSyncPayload(state)
		}
		s.broadcastWorkspacesUpdated("", "delete")

		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"deleted"}`))

	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleNodeMove(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		OldPath string `json:"old_path"`
		NewPath string `json:"new_path"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Invalid payload", http.StatusBadRequest)
		return
	}
	if req.OldPath == "" || req.NewPath == "" {
		http.Error(w, "Missing old_path or new_path", http.StatusBadRequest)
		return
	}

	before := time.Now().UTC().Add(-time.Millisecond)
	if err := s.db.MoveNode(req.OldPath, req.NewPath); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	if state, err := s.db.GetSyncStateSince(before, s.HostName()); err == nil && state != nil {
		s.pushSyncPayload(state)
	}

	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(`{"status":"moved"}`))
}

func (s *Server) handleCreateProject(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		Path       string `json:"path"`        // Tree path, e.g. "Work/ProjectY/ProjectY-web"
		Name       string `json:"name"`        // Folder name or absolute/relative directory path
		ProjectDir string `json:"project_dir"` // Alternative directory field sent by Web GUI
		GitURL     string `json:"git_url"`     // Optional git origin
		BaseDir    string `json:"base_dir"`    // Optional base directory, defaults to ~/Projects
		CloneRepo  bool   `json:"clone_repo"`  // If true, clone repository into workspace directory
		Host       string `json:"host"`        // Optional target host ("local" or remote host alias)
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Invalid payload", http.StatusBadRequest)
		return
	}

	if req.Path == "" {
		http.Error(w, "Missing path", http.StatusBadRequest)
		return
	}

	// 1. Forward to remote host if specified
	if req.Host != "" && req.Host != "local" {
		hostRec, err := s.db.GetHost(req.Host)
		if err == nil && hostRec != nil && hostRec.URL != "" {
			targetURL := strings.TrimSuffix(hostRec.URL, "/") + "/v1/projects/create"
			remotePayload, _ := json.Marshal(map[string]interface{}{
				"path":        req.Path,
				"project_dir": req.ProjectDir,
				"name":        req.Name,
				"git_url":     req.GitURL,
				"base_dir":    req.BaseDir,
				"clone_repo":  req.CloneRepo,
			})
			fwdReq, err := http.NewRequestWithContext(r.Context(), http.MethodPost, targetURL, bytes.NewBuffer(remotePayload))
			if err == nil {
				fwdReq.Header.Set("Content-Type", "application/json")
				token := s.configuredToken
				if token == "" {
					token = os.Getenv("ACKBAR_TOKEN")
				}
				if token != "" {
					fwdReq.Header.Set("Authorization", "Bearer "+token)
					fwdReq.Header.Set("X-Ackbar-Token", token)
				}
				client := &http.Client{Timeout: 5 * time.Second}
				resp, rErr := client.Do(fwdReq)
				if rErr != nil {
					log.Printf("[Daemon] Warning: failed to forward project create to remote host %s: %v", req.Host, rErr)
				} else {
					_ = resp.Body.Close()
				}
			}
		}
	}

	home, _ := os.UserHomeDir()

	var targetDir string
	var gitURL string
	alreadyExisted := false
	cloned := false

	folderInput := req.Name
	if folderInput == "" && req.ProjectDir != "" {
		folderInput = req.ProjectDir
	}

	if folderInput != "" {
		if strings.HasPrefix(folderInput, "~/") && home != "" {
			folderInput = filepath.Join(home, folderInput[2:])
		}

		if filepath.IsAbs(folderInput) || dirExists(folderInput) {
			targetDir = filepath.Clean(folderInput)
		} else {
			baseDir := req.BaseDir
			if baseDir == "" {
				if home != "" {
					baseDir = filepath.Join(home, "Projects")
				} else {
					baseDir = "."
				}
			}
			targetDir = filepath.Join(baseDir, folderInput)
		}

		alreadyExisted = dirExists(targetDir)
		hasGit := dirExists(filepath.Join(targetDir, ".git"))

		// If clone requested and directory is not yet a git repository
		if req.GitURL != "" && req.CloneRepo && !hasGit {
			log.Printf("[Daemon] Cloning repo %s into %s...", req.GitURL, targetDir)
			_ = os.MkdirAll(filepath.Dir(targetDir), 0755)
			out, cloneErr := exec.Command("git", "clone", req.GitURL, targetDir).CombinedOutput()
			if cloneErr != nil {
				log.Printf("[Daemon] Warning: git clone failed: %s (%v)", strings.TrimSpace(string(out)), cloneErr)
			} else {
				cloned = true
				alreadyExisted = true
			}
		}

		if !alreadyExisted {
			if err := os.MkdirAll(targetDir, 0755); err != nil {
				log.Printf("[Daemon] Notice: could not create local directory %q: %v", targetDir, err)
			} else {
				alreadyExisted = true
			}
		}

		gitURL = req.GitURL
		if gitURL == "" && dirExists(filepath.Join(targetDir, ".git")) {
			out, err := exec.Command("git", "-C", targetDir, "remote", "get-url", "origin").Output()
			if err == nil {
				gitURL = strings.TrimSpace(string(out))
			}
		}

		targetDir = expandPath(targetDir)
	} else {
		gitURL = req.GitURL
	}

	node := &TreeNode{
		Path:       req.Path,
		ProjectDir: targetDir,
		GitURL:     gitURL,
		CreatedAt:  time.Now().UTC(),
		UpdatedAt:  time.Now().UTC(),
	}

	if err := s.db.SaveNode(node); err != nil {
		http.Error(w, fmt.Sprintf("Failed to save tree node: %v", err), http.StatusInternalServerError)
		return
	}

	if targetDir != "" {
		nhp := NodeHostPath{
			NodePath:   node.Path,
			Host:       s.HostName(),
			ProjectDir: targetDir,
			GitRemote:  gitURL,
			UpdatedAt:  time.Now().UTC(),
		}
		_ = s.db.SaveNodeHostPath(&nhp)
		s.pushSyncPayload(&SyncStatePayload{
			Nodes:         []TreeNode{*node},
			NodeHostPaths: []NodeHostPath{nhp},
		})
	} else {
		s.pushSyncPayload(&SyncStatePayload{
			Nodes: []TreeNode{*node},
		})
	}

	// Auto-bind any existing sessions whose Cwd matches targetDir
	sessions, err := s.db.ListSessions()
	if err == nil {
		for _, sess := range sessions {
			if sess.Cwd != "" && sameOrSubDir(sess.Cwd, targetDir) {
				if sess.NodePath == "" || len(req.Path) >= len(sess.NodePath) {
					sess.NodePath = req.Path
					sess.MetadataUpdatedAt = time.Now().UTC()
					_ = s.db.SaveSession(sess)
					s.broadcast(sess)
				}
			}
		}
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"status":          "created",
		"path":            req.Path,
		"project_dir":     targetDir,
		"already_existed": alreadyExisted,
		"cloned":          cloned,
	})
}

func canonicalProjectRoot(dir, cleanHome string) (string, bool) {
	curr := filepath.Clean(dir)
	for curr != "" && curr != "/" && curr != "." && curr != cleanHome {
		if filepath.Base(filepath.Dir(curr)) == ".worktrees" {
			return curr, true
		}
		if _, err := os.Stat(filepath.Join(curr, ".git")); err == nil {
			return curr, true
		}
		parent := filepath.Dir(curr)
		if parent == curr {
			break
		}
		curr = parent
	}
	return dir, false
}

func isBroadHomeContainer(dir, cleanHome string) bool {
	if cleanHome == "" || filepath.Dir(dir) != cleanHome {
		return false
	}
	switch strings.ToLower(filepath.Base(dir)) {
	case "work", "projects", "code", "repos", "desktop", "documents", "downloads", "src", "dev", "workspace", "workspaces":
		return true
	}
	return false
}

func sameOrRelatedDir(dirA, dirB string) bool {
	if dirA == "" || dirB == "" {
		return false
	}
	a := expandPath(dirA)
	b := expandPath(dirB)
	if a == "" || b == "" || a == "/" || b == "/" || a == "." || b == "." {
		return false
	}
	home, _ := os.UserHomeDir()
	cleanHome := ""
	if home != "" {
		cleanHome = filepath.Clean(home)
		if a == cleanHome || b == cleanHome {
			return false
		}
	}
	if a == b {
		return true
	}
	rootA, markedA := canonicalProjectRoot(a, cleanHome)
	rootB, markedB := canonicalProjectRoot(b, cleanHome)
	if markedA || markedB {
		return markedA && markedB && rootA == rootB
	}
	if isBroadHomeContainer(a, cleanHome) || isBroadHomeContainer(b, cleanHome) {
		return false
	}
	return sameOrSubDir(a, b) || sameOrSubDir(b, a)
}

func dirExists(path string) bool {
	info, err := os.Stat(path)
	if err != nil {
		return false
	}
	return info.IsDir()
}

func expandPathWithHome(path, home string) string {
	if path == "" {
		return ""
	}
	if strings.HasPrefix(path, "~/") {
		if home == "" {
			home, _ = os.UserHomeDir()
		}
		if home != "" {
			path = filepath.Join(home, path[2:])
		}
	} else if path == "~" {
		if home == "" {
			home, _ = os.UserHomeDir()
		}
		if home != "" {
			path = home
		}
	}
	cleaned := filepath.Clean(path)
	if eval, err := filepath.EvalSymlinks(cleaned); err == nil {
		return eval
	}
	// Resolve existing ancestor symlinks (e.g. /var -> /private/var on macOS) when target dir does not exist yet.
	if resolved, err := resolvePathWithExistingSymlinks(cleaned); err == nil {
		return resolved
	}
	return cleaned
}

func expandPath(path string) string {
	return expandPathWithHome(path, "")
}

func sameOrSubDirWithHome(cwd, projDir, home string) (string, bool) {
	if cwd == "" || projDir == "" {
		return "", false
	}
	c := expandPathWithHome(cwd, home)
	p := expandPathWithHome(projDir, home)
	if c == "" || p == "" {
		return "", false
	}
	if c == p || strings.HasPrefix(c, p+"/") {
		return p, true
	}
	return "", false
}

func sameOrSubDir(cwd, projDir string) bool {
	_, ok := sameOrSubDirWithHome(cwd, projDir, "")
	return ok
}

func (s *Server) resolveSessionNodePath(cwd string) string {
	if s == nil || s.db == nil || cwd == "" {
		return ""
	}

	home := s.effectiveHomeDir()
	var bestMatch string
	var bestLen int
	var bestDepth int

	// 1. Longest/deepest match against managed workspace hierarchy directories and ProjectDir overrides.
	if workspaces, err := s.db.ListWorkspaces(true); err == nil && len(workspaces) > 0 {
		wsRoot, rootErr := s.workspacesRoot()
		checkCandidate := func(nodePath, dir string, depth int) {
			if nodePath == "" || dir == "" {
				return
			}
			if normDir, ok := sameOrSubDirWithHome(cwd, dir, home); ok {
				if len(normDir) > bestLen || (len(normDir) == bestLen && depth > bestDepth) {
					bestMatch = nodePath
					bestLen = len(normDir)
					bestDepth = depth
				}
			}
		}

		for _, ws := range workspaces {
			wsValid := ValidateHierarchyName(ws.Name) == nil
			if rootErr == nil && wsValid {
				checkCandidate(ws.Name, filepath.Join(wsRoot, ws.Name), 1)
			}
			for _, proj := range ws.Projects {
				projNodePath := formatHierarchyNodePath(&ws, &proj, nil)
				projValid := wsValid && ValidateHierarchyName(proj.Name) == nil
				if rootErr == nil && projValid {
					checkCandidate(projNodePath, filepath.Join(wsRoot, ws.Name, proj.Name), 2)
				}
				if proj.ProjectDir != "" {
					checkCandidate(projNodePath, proj.ProjectDir, 2)
				}
				for _, sub := range proj.Subprojects {
					subNodePath := formatHierarchyNodePath(&ws, &proj, &sub)
					subValid := projValid && ValidateHierarchyName(sub.Name) == nil
					if rootErr == nil && subValid && (sub.Subpath == "" || sub.GitURL != "") {
						checkCandidate(subNodePath, filepath.Join(wsRoot, ws.Name, proj.Name, sub.Name), 3)
					}
					if sub.Subpath != "" {
						if cleanSub, sErr := validateSubpath(sub.Subpath); sErr == nil && cleanSub != "" {
							subRel := filepath.FromSlash(cleanSub)
							if rootErr == nil && projValid {
								if sub.GitURL == "" {
									checkCandidate(subNodePath, filepath.Join(wsRoot, ws.Name, proj.Name, subRel), 3)
								} else if subValid {
									checkCandidate(subNodePath, filepath.Join(wsRoot, ws.Name, proj.Name, sub.Name, subRel), 3)
								}
							}
							if proj.ProjectDir != "" && sub.GitURL == "" {
								checkCandidate(subNodePath, filepath.Join(expandPathWithHome(proj.ProjectDir, home), subRel), 3)
							}
						}
					}
					if sub.ProjectDir != "" {
						checkCandidate(subNodePath, sub.ProjectDir, 3)
					}
				}
			}
		}
	}

	// 2. Longest exact or sub-directory match against registered node.ProjectDir or matching NodeHostPath for current host.
	nodes, err := s.db.ListNodes()
	if err == nil {
		for _, n := range nodes {
			if n.ProjectDir != "" {
				if normDir, ok := sameOrSubDirWithHome(cwd, n.ProjectDir, home); ok && len(normDir) > bestLen {
					bestMatch = n.Path
					bestLen = len(normDir)
				}
			}
		}
	}

	if hostPaths, hpErr := s.db.ListNodeHostPaths(""); hpErr == nil {
		for _, nhp := range hostPaths {
			if s.isLocalHost(nhp.Host) || nhp.Host == s.HostName() || nhp.Host == "local" || nhp.Host == "" {
				if nhp.ProjectDir != "" {
					if normDir, ok := sameOrSubDirWithHome(cwd, nhp.ProjectDir, home); ok && len(normDir) > bestLen {
						bestMatch = nhp.NodePath
						bestLen = len(normDir)
					}
				}
			}
		}
	}
	if bestMatch != "" {
		return bestMatch
	}

	if err != nil || len(nodes) == 0 {
		return ""
	}

	// 3. Segment match: pick the rightmost cwd segment match, breaking ties by deeper node path.
	cleanCwd := strings.ToLower(filepath.Clean(cwd))
	cwdParts := strings.Split(cleanCwd, string(filepath.Separator))

	bestIdx := -1
	bestSegs := 0
	bestPathLen := 0
	for _, n := range nodes {
		leaf := strings.ToLower(filepath.Base(n.Path))
		if len(leaf) <= 3 {
			continue
		}
		for i := len(cwdParts) - 1; i >= 0; i-- {
			if cwdParts[i] == leaf {
				segs := strings.Count(n.Path, "/") + 1
				if i > bestIdx || (i == bestIdx && (segs > bestSegs || (segs == bestSegs && len(n.Path) > bestPathLen))) {
					bestMatch = n.Path
					bestIdx = i
					bestSegs = segs
					bestPathLen = len(n.Path)
				}
				break
			}
		}
	}
	if bestMatch != "" {
		return bestMatch
	}

	bestPrefixIdx := -1
	bestPrefixSegs := 0
	bestPrefixLen := 0
	bestNodeSegs := 0
	bestNodeLen := 0
	for _, n := range nodes {
		parts := strings.Split(n.Path, "/")
		nodeSegs := len(parts)
		for j, seg := range parts {
			segLower := strings.ToLower(seg)
			if len(segLower) <= 3 {
				continue
			}
			for i := len(cwdParts) - 1; i >= 0; i-- {
				if cwdParts[i] == segLower {
					prefix := strings.Join(parts[:j+1], "/")
					prefixSegs := j + 1
					better := i > bestPrefixIdx
					if i == bestPrefixIdx {
						if prefixSegs != bestPrefixSegs {
							better = prefixSegs > bestPrefixSegs
						} else if len(prefix) != bestPrefixLen {
							better = len(prefix) > bestPrefixLen
						} else if nodeSegs != bestNodeSegs {
							better = nodeSegs > bestNodeSegs
						} else {
							better = len(n.Path) > bestNodeLen
						}
					}
					if better {
						bestMatch = prefix
						bestPrefixIdx = i
						bestPrefixSegs = prefixSegs
						bestPrefixLen = len(prefix)
						bestNodeSegs = nodeSegs
						bestNodeLen = len(n.Path)
					}
					break
				}
			}
		}
	}

	return bestMatch
}

func (s *Server) handleEditorOpen(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	path := r.URL.Query().Get("path")
	host := r.URL.Query().Get("host")
	if path == "" {
		var bodyData struct {
			Path string `json:"path"`
			Host string `json:"host"`
		}
		_ = json.NewDecoder(r.Body).Decode(&bodyData)
		path = bodyData.Path
		if host == "" {
			host = bodyData.Host
		}
	}
	if path == "" {
		http.Error(w, "Missing path parameter", http.StatusBadRequest)
		return
	}

	cleanPath, _, _ := splitFilePathAndLine(path)
	isLocal := host == "" || host == "local" || host == "localhost" || host == "127.0.0.1" || (os.Getenv("ACKBAR_HOST") != "" && host == os.Getenv("ACKBAR_HOST"))
	if isLocal && filepath.IsAbs(cleanPath) {
		if _, err := os.Stat(cleanPath); err != nil && os.IsNotExist(err) {
			http.Error(w, fmt.Sprintf("File not found: %s", path), http.StatusNotFound)
			return
		}
	}

	uri, err := LaunchVSCode(path, host)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"status": "opened", "path": path, "host": host, "uri": uri})
}

func cleanEnvForVSCode(env []string) []string {
	var cleaned []string
	for _, e := range env {
		if strings.HasPrefix(e, "VSCODE_IPC_HOOK_CLI=") ||
			strings.HasPrefix(e, "ELECTRON_RUN_AS_NODE=") ||
			strings.HasPrefix(e, "NODE_OPTIONS=") {
			continue
		}
		cleaned = append(cleaned, e)
	}
	return cleaned
}

func isTestEnv() bool {
	return flag.Lookup("test.v") != nil || os.Getenv("ACKBAR_TEST_MODE") == "1"
}

// LaunchVSCodeFunc allows mocking or overriding VS Code launching in tests.
var LaunchVSCodeFunc = defaultLaunchVSCode

func LaunchVSCode(path, host string) (string, error) {
	return LaunchVSCodeFunc(path, host)
}

func defaultLaunchVSCode(path, host string) (string, error) {
	if path == "" {
		return "", fmt.Errorf("path is empty")
	}

	cleanPath, line, col := splitFilePathAndLine(path)
	if strings.HasPrefix(filepath.Clean(cleanPath), "-") || strings.HasPrefix(filepath.Base(cleanPath), "-") {
		return "", fmt.Errorf("invalid path: leading dash rejected")
	}
	formattedPath := cleanPath
	if !strings.HasPrefix(formattedPath, "/") {
		formattedPath = "/" + formattedPath
	}
	lineSuffix := ""
	if line > 0 {
		if col > 0 {
			lineSuffix = fmt.Sprintf(":%d:%d", line, col)
		} else {
			lineSuffix = fmt.Sprintf(":%d", line)
		}
	}

	var vscodeURI string
	isRemote := host != "" && host != "local" && host != "localhost" && host != "127.0.0.1" && (os.Getenv("ACKBAR_HOST") == "" || host != os.Getenv("ACKBAR_HOST"))

	if isRemote {
		hostLabel := host
		vscodeURI = fmt.Sprintf("vscode://vscode-remote/ssh-remote+%s%s%s", hostLabel, formattedPath, lineSuffix)
	} else {
		vscodeURI = fmt.Sprintf("vscode://file%s%s", formattedPath, lineSuffix)
	}

	// Under automated tests (e.g. go test), do not launch real external GUI processes
	if isTestEnv() {
		return vscodeURI, nil
	}

	var launchErr error
	if runtime.GOOS == "darwin" {
		cmd := exec.Command("open", vscodeURI)
		if err := cmd.Start(); err == nil {
			return vscodeURI, nil
		} else {
			launchErr = err
		}
	} else if runtime.GOOS == "linux" {
		cmd := exec.Command("xdg-open", vscodeURI)
		if err := cmd.Start(); err == nil {
			return vscodeURI, nil
		} else {
			launchErr = err
		}
	}

	codeBin := findCodeBinary()
	var cliCmd *exec.Cmd
	targetArg := cleanPath + lineSuffix
	if isRemote {
		if line > 0 {
			cliCmd = exec.Command(codeBin, "--remote", fmt.Sprintf("ssh-remote+%s", host), "-g", targetArg)
		} else {
			cliCmd = exec.Command(codeBin, "--remote", fmt.Sprintf("ssh-remote+%s", host), path)
		}
	} else {
		if line > 0 {
			cliCmd = exec.Command(codeBin, "-g", targetArg)
		} else {
			cliCmd = exec.Command(codeBin, path)
		}
	}
	cliCmd.Env = cleanEnvForVSCode(os.Environ())

	if err := cliCmd.Start(); err == nil {
		return vscodeURI, nil
	} else {
		if launchErr != nil {
			return vscodeURI, fmt.Errorf("failed to open via URL (%v) and CLI (%s: %v)", launchErr, codeBin, err)
		}
		return vscodeURI, fmt.Errorf("failed to launch VS Code (%s): %v", codeBin, err)
	}
}

func findCodeBinary() string {
	if p, err := exec.LookPath("code"); err == nil {
		return p
	}
	candidates := []string{
		"/usr/local/bin/code",
		"/opt/homebrew/bin/code",
		"/Applications/Visual Studio Code.app/Contents/Resources/app/bin/code",
		"/Applications/Visual Studio Code - Insiders.app/Contents/Resources/app/bin/code",
		"/Applications/Cursor.app/Contents/Resources/app/bin/cursor",
		"/Applications/Windsurf.app/Contents/Resources/app/bin/windsurf",
	}
	for _, c := range candidates {
		if _, err := os.Stat(c); err == nil {
			return c
		}
	}
	return "code"
}
