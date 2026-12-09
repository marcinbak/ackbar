package daemon

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"
)

const (
	defaultWorkspacesRoot = "~/Ackbar/workspaces"
	managedCloneTimeout   = 120 * time.Second
)

var (
	ErrInvalidGitURL          = errors.New("invalid git URL")
	managedDirLocks           sync.Map
	allowLocalGitCloneForTest bool
	scpGitURLRe               = regexp.MustCompile(`^[a-zA-Z0-9._-]+@[a-zA-Z0-9.-]+:.+$`)
	gitCredsInOutputRe        = regexp.MustCompile(`(?i)(https?|ssh)://[^\s@]+@`)
	sensitiveHomeDotDirs      = []string{".ssh", ".claude", ".gemini", ".gnupg", ".aws"}
)

func lockManagedDir(dir string) func() {
	v, _ := managedDirLocks.LoadOrStore(filepath.Clean(dir), &sync.Mutex{})
	mu := v.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

func resolveWorkspacesRoot(raw string) (string, error) {
	home, _ := os.UserHomeDir()
	return resolveWorkspacesRootWithHome(raw, home)
}

func isSameOrChildPath(candidate, dir string) bool {
	if candidate == "" || dir == "" {
		return false
	}
	return candidate == dir || strings.HasPrefix(candidate, dir+string(filepath.Separator))
}

func resolveWorkspacesRootWithHome(raw, home string) (string, error) {
	for _, r := range raw {
		if unicode.IsControl(r) {
			return "", fmt.Errorf("%w: workspaces_root cannot contain control characters", ErrHierarchyInvalid)
		}
	}
	cleanHome := strings.TrimSpace(home)
	if cleanHome == "" {
		return "", fmt.Errorf("%w: cannot determine home directory for workspaces_root", ErrHierarchyInvalid)
	}
	cleanHome = filepath.Clean(cleanHome)

	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		trimmed = defaultWorkspacesRoot
	}
	if trimmed == "~" {
		trimmed = cleanHome
	} else if strings.HasPrefix(trimmed, "~/") {
		trimmed = filepath.Join(cleanHome, trimmed[2:])
	}
	if !filepath.IsAbs(trimmed) {
		return "", fmt.Errorf("%w: workspaces_root must be an absolute path or start with ~/", ErrHierarchyInvalid)
	}
	cleaned := filepath.Clean(trimmed)
	if err := validateWorkspacesRootPath(cleaned, cleanHome); err != nil {
		return "", err
	}
	return cleaned, nil
}

func validateWorkspacesRootPath(cleaned, cleanHome string) error {
	resolvedTarget, err := resolvePathWithExistingSymlinks(cleaned)
	if err != nil {
		return fmt.Errorf("%w: invalid workspaces_root path: %v", ErrHierarchyInvalid, err)
	}
	resolvedHome, err := resolvePathWithExistingSymlinks(cleanHome)
	if err != nil {
		resolvedHome = cleanHome
	}

	for _, candidate := range []string{cleaned, resolvedTarget} {
		if candidate == "/" || candidate == cleanHome || candidate == resolvedHome {
			return fmt.Errorf("%w: workspaces_root cannot be '/', '$HOME', or system temp directory", ErrHierarchyInvalid)
		}
		switch candidate {
		case "/tmp", "/private/tmp", "/var/tmp", "/private/var/tmp":
			return fmt.Errorf("%w: workspaces_root cannot be a shared system temp directory", ErrHierarchyInvalid)
		}
		for _, dot := range sensitiveHomeDotDirs {
			if isSameOrChildPath(candidate, filepath.Join(cleanHome, dot)) || isSameOrChildPath(candidate, filepath.Join(resolvedHome, dot)) {
				return fmt.Errorf("%w: workspaces_root cannot target %s", ErrHierarchyInvalid, dot)
			}
		}
	}
	return nil
}

func (s *Server) validateWorkspacesRootSetting(raw string) (string, error) {
	for _, r := range raw {
		if unicode.IsControl(r) {
			return "", fmt.Errorf("%w: workspaces_root cannot contain control characters", ErrHierarchyInvalid)
		}
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", fmt.Errorf("%w: workspaces_root cannot be empty", ErrHierarchyInvalid)
	}
	home := s.effectiveHomeDir()
	if strings.TrimSpace(home) == "" {
		return "", fmt.Errorf("%w: cannot determine home directory for workspaces_root", ErrHierarchyInvalid)
	}
	if _, err := resolveWorkspacesRootWithHome(trimmed, home); err != nil {
		return "", err
	}
	return trimmed, nil
}

func (s *Server) workspacesRoot() (string, error) {
	raw := ""
	if s != nil && s.db != nil {
		if val, err := s.db.GetSetting("workspaces_root"); err == nil {
			raw = val
		}
	}
	return resolveWorkspacesRootWithHome(raw, s.effectiveHomeDir())
}

func validateGitCloneURL(raw string) error {
	if strings.TrimSpace(raw) == "" {
		return fmt.Errorf("%w: git URL cannot be empty", ErrInvalidGitURL)
	}
	if len([]rune(raw)) > 2048 {
		return fmt.Errorf("%w: git URL exceeds 2048 characters", ErrInvalidGitURL)
	}
	for _, r := range raw {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			return fmt.Errorf("%w: git URL cannot contain whitespace or control characters", ErrInvalidGitURL)
		}
	}
	if strings.HasPrefix(raw, "-") {
		return fmt.Errorf("%w: git URL cannot start with '-'", ErrInvalidGitURL)
	}
	if allowLocalGitCloneForTest && filepath.IsAbs(raw) && !strings.Contains(raw, "::") {
		return nil
	}
	lower := strings.ToLower(raw)
	if strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "ssh://") {
		u, err := url.Parse(raw)
		if err != nil || u.Hostname() == "" || strings.HasPrefix(u.Hostname(), "-") || strings.HasPrefix(u.Host, "-") {
			return fmt.Errorf("%w: invalid remote git URL", ErrInvalidGitURL)
		}
		return nil
	}
	if scpGitURLRe.MatchString(raw) && !strings.Contains(raw, "::") {
		at := strings.IndexByte(raw, '@')
		colon := strings.IndexByte(raw[at+1:], ':')
		if colon > 0 {
			host := raw[at+1 : at+1+colon]
			if !strings.HasPrefix(host, "-") {
				return nil
			}
		}
	}
	return fmt.Errorf("%w: git URL must use https://, ssh://, or SCP-style git@host:path", ErrInvalidGitURL)
}

func sanitizeGitErrorOutput(raw, gitURL string) string {
	safeURL := gitCredsInOutputRe.ReplaceAllString(redactGitURL(gitURL), "${1}://***@")
	out := raw
	if gitURL != "" {
		out = strings.ReplaceAll(out, gitURL, safeURL)
	}
	return gitCredsInOutputRe.ReplaceAllString(out, "${1}://***@")
}

func nonInteractiveGitEnv() []string {
	base := os.Environ()
	env := make([]string, 0, len(base)+1)
	for _, entry := range base {
		if strings.HasPrefix(entry, "GIT_TERMINAL_PROMPT=") {
			continue
		}
		env = append(env, entry)
	}
	return append(env, "GIT_TERMINAL_PROMPT=0")
}

func ensureManagedDir(ctx context.Context, targetDir, gitURL string) error {
	cleanTarget := filepath.Clean(targetDir)
	if cleanTarget == "" || cleanTarget == "/" || cleanTarget == "." {
		return fmt.Errorf("%w: invalid managed target directory %q", ErrHierarchyInvalid, targetDir)
	}

	unlock := lockManagedDir(cleanTarget)
	defer unlock()

	return ensureManagedDirLocked(ctx, cleanTarget, gitURL)
}

func ensureManagedDirLocked(ctx context.Context, cleanTarget, gitURL string) error {
	preExisted := false
	if info, err := os.Lstat(cleanTarget); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("managed path %q cannot be a symlink", cleanTarget)
		}
		if !info.IsDir() {
			return fmt.Errorf("managed path %q exists and is not a directory", cleanTarget)
		}
		if gitURL == "" {
			return nil
		}
		entries, err := os.ReadDir(cleanTarget)
		if err != nil {
			return fmt.Errorf("read managed path %q: %w", cleanTarget, err)
		}
		if len(entries) > 0 {
			return nil
		}
		preExisted = true
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("stat managed path %q: %w", cleanTarget, err)
	}

	if gitURL != "" {
		if err := validateGitCloneURL(gitURL); err != nil {
			return err
		}
		parentDir := filepath.Dir(cleanTarget)
		if err := os.MkdirAll(parentDir, 0755); err != nil {
			return fmt.Errorf("create managed workspace parent directory: %w", err)
		}
		tmpParent, err := os.MkdirTemp(parentDir, ".ackbar-clone-*")
		if err != nil {
			return fmt.Errorf("create temp clone directory: %w", err)
		}
		defer func() { _ = os.RemoveAll(tmpParent) }()

		clonedDir := filepath.Join(tmpParent, "repo")
		cloneCtx, cancel := context.WithTimeout(ctx, managedCloneTimeout)
		defer cancel()

		cmd := exec.CommandContext(cloneCtx, "git", "clone", "--", gitURL, clonedDir)
		cmd.Env = nonInteractiveGitEnv()
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			errMsg := strings.TrimSpace(stderr.String())
			if errMsg == "" {
				errMsg = strings.TrimSpace(stdout.String())
			}
			safeURL := sanitizeGitErrorOutput(gitURL, gitURL)
			if errMsg != "" {
				return fmt.Errorf("git clone %s failed: %w: %s", safeURL, err, sanitizeGitErrorOutput(errMsg, gitURL))
			}
			return fmt.Errorf("git clone %s failed: %w", safeURL, err)
		}

		if preExisted {
			// os.Remove fails atomically if concurrent writes populated cleanTarget after ReadDir.
			if err := os.Remove(cleanTarget); err != nil {
				return fmt.Errorf("replace empty managed directory %q: %w", cleanTarget, err)
			}
		}
		if err := os.Rename(clonedDir, cleanTarget); err != nil {
			if preExisted {
				_ = os.MkdirAll(cleanTarget, 0755)
			}
			return fmt.Errorf("move cloned repository to %q: %w", cleanTarget, err)
		}
		return nil
	}

	if err := os.MkdirAll(cleanTarget, 0755); err != nil {
		return fmt.Errorf("create managed directory %q: %w", cleanTarget, err)
	}
	return nil
}

func ensureWithinBase(baseDir, targetDir string) error {
	rel, err := filepath.Rel(filepath.Clean(baseDir), filepath.Clean(targetDir))
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return fmt.Errorf("%w: target path escapes base directory", ErrHierarchyInvalid)
	}
	return nil
}

// resolvePathWithExistingSymlinks resolves symlinks up to the deepest existing ancestor so containment checks
// detect symlink escapes even before nested target directories are created.
func resolvePathWithExistingSymlinks(p string) (string, error) {
	clean := filepath.Clean(p)
	var tail []string
	cur := clean
	for {
		_, err := os.Lstat(cur)
		if err == nil {
			resolved, evalErr := filepath.EvalSymlinks(cur)
			if evalErr != nil {
				return "", evalErr
			}
			for i := len(tail) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, tail[i])
			}
			return resolved, nil
		}
		if !os.IsNotExist(err) {
			return "", err
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return clean, nil
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
	}
}

func ensureContainedDir(baseDir, targetDir string) error {
	if err := ensureWithinBase(baseDir, targetDir); err != nil {
		return err
	}
	realBase, err := resolvePathWithExistingSymlinks(baseDir)
	if err != nil {
		return fmt.Errorf("%w: resolve base directory: %v", ErrHierarchyInvalid, err)
	}
	realTarget, err := resolvePathWithExistingSymlinks(targetDir)
	if err != nil {
		return fmt.Errorf("%w: resolve target directory: %v", ErrHierarchyInvalid, err)
	}
	rel, relErr := filepath.Rel(realBase, realTarget)
	if relErr != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return fmt.Errorf("%w: target resolves outside base directory", ErrHierarchyInvalid)
	}
	return nil
}

func ensureManagedSubpathDir(ctx context.Context, repoDir, gitURL, rawSubpath string) (string, error) {
	cleanRepo := filepath.Clean(repoDir)
	unlock := lockManagedDir(cleanRepo)
	defer unlock()

	if err := ensureManagedDirLocked(ctx, cleanRepo, gitURL); err != nil {
		return "", err
	}
	cleanSub, err := validateSubpath(rawSubpath)
	if err != nil {
		return "", err
	}
	targetDir := filepath.Clean(filepath.Join(cleanRepo, filepath.FromSlash(cleanSub)))
	if err := ensureContainedDir(cleanRepo, targetDir); err != nil {
		return "", err
	}
	if info, err := os.Stat(targetDir); err == nil {
		if !info.IsDir() {
			return "", fmt.Errorf("managed subpath %q exists and is not a directory", targetDir)
		}
	} else if os.IsNotExist(err) {
		if err := os.MkdirAll(targetDir, 0755); err != nil {
			return "", fmt.Errorf("create managed subpath directory %q: %w", targetDir, err)
		}
	} else {
		return "", fmt.Errorf("stat managed subpath %q: %w", targetDir, err)
	}
	return targetDir, nil
}

func formatHierarchyNodePath(ws *Workspace, proj *Project, sub *Subproject) string {
	if ws == nil {
		return ""
	}
	if proj == nil {
		return ws.Name
	}
	if sub == nil {
		return ws.Name + "/" + proj.Name
	}
	return ws.Name + "/" + proj.Name + "/" + sub.Name
}

func (s *Server) resolveSpawnHierarchy(req *spawnRequest) (*Workspace, *Project, *Subproject, error) {
	if s == nil || s.db == nil || req == nil {
		return nil, nil, nil, nil
	}

	var (
		ws   *Workspace
		proj *Project
		sub  *Subproject
		err  error
	)

	if req.SubprojectID != "" {
		sub, err = s.db.GetSubproject(req.SubprojectID)
		if err != nil {
			return nil, nil, nil, err
		}
		if sub == nil {
			return nil, nil, nil, fmt.Errorf("%w: subproject %q not found", ErrHierarchyNotFound, req.SubprojectID)
		}
		if req.ProjectID != "" && sub.ProjectID != req.ProjectID {
			return nil, nil, nil, fmt.Errorf("%w: subproject %q does not belong to project %q", ErrHierarchyInvalid, req.SubprojectID, req.ProjectID)
		}
		req.ProjectID = sub.ProjectID
	}

	if req.ProjectID != "" {
		proj, err = s.db.GetProject(req.ProjectID)
		if err != nil {
			return nil, nil, nil, err
		}
		if proj == nil {
			return nil, nil, nil, fmt.Errorf("%w: project %q not found", ErrHierarchyNotFound, req.ProjectID)
		}
		if req.WorkspaceID != "" && proj.WorkspaceID != req.WorkspaceID {
			return nil, nil, nil, fmt.Errorf("%w: project %q does not belong to workspace %q", ErrHierarchyInvalid, req.ProjectID, req.WorkspaceID)
		}
		req.WorkspaceID = proj.WorkspaceID
	}

	if req.WorkspaceID != "" {
		ws, err = s.db.GetWorkspace(req.WorkspaceID)
		if err != nil {
			return nil, nil, nil, err
		}
		if ws == nil {
			return nil, nil, nil, fmt.Errorf("%w: workspace %q not found", ErrHierarchyNotFound, req.WorkspaceID)
		}
	}

	wsName, projName, subName := splitLegacyPath(req.NodePath)
	if ws == nil && wsName != "" {
		ws, err = s.db.GetWorkspaceByName(wsName)
		if err != nil {
			return nil, nil, nil, err
		}
	}
	if ws == nil {
		return nil, nil, nil, nil
	}
	if proj == nil && projName != "" {
		if wsName == "" || strings.EqualFold(ws.Name, wsName) {
			proj, err = s.db.getProjectByName(ws.ID, projName)
			if err != nil {
				return nil, nil, nil, err
			}
		}
	}
	if sub == nil && subName != "" && proj != nil {
		if projName == "" || strings.EqualFold(proj.Name, projName) {
			sub, err = s.db.getSubprojectByName(proj.ID, subName)
			if err != nil {
				return nil, nil, nil, err
			}
		}
	}

	req.WorkspaceID = ws.ID
	if proj != nil {
		req.ProjectID = proj.ID
	}
	if sub != nil {
		req.SubprojectID = sub.ID
	}
	// Only overwrite NodePath when every requested segment matched; otherwise preserve deeper legacy tree_nodes segments.
	if (projName == "" || proj != nil) && (subName == "" || sub != nil) {
		if resolvedPath := formatHierarchyNodePath(ws, proj, sub); resolvedPath != "" {
			req.NodePath = resolvedPath
			if !req.IsSupervisor && (req.RepoNodePath == "" || strings.EqualFold(req.RepoNodePath, resolvedPath)) {
				req.RepoNodePath = resolvedPath
			}
		}
	}

	return ws, proj, sub, nil
}

func (s *Server) resolveManagedSpawnCwd(ctx context.Context, req *spawnRequest) (bool, error) {
	if s == nil || s.db == nil || req == nil {
		return false, nil
	}

	ws, proj, sub, err := s.resolveSpawnHierarchy(req)
	if err != nil {
		return false, err
	}
	if ws == nil {
		return false, nil
	}
	_, projName, subName := splitLegacyPath(req.NodePath)
	if (projName != "" && proj == nil) || (subName != "" && sub == nil) {
		return false, nil
	}

	if err := ValidateHierarchyName(ws.Name); err != nil {
		return false, err
	}
	if proj != nil {
		if err := ValidateHierarchyName(proj.Name); err != nil {
			return false, err
		}
	}
	if sub != nil {
		if err := ValidateHierarchyName(sub.Name); err != nil {
			return false, err
		}
	}

	root, err := s.workspacesRoot()
	if err != nil {
		return false, err
	}

	switch {
	case sub != nil && proj != nil && sub.GitURL != "" && sub.Subpath != "":
		subDir := filepath.Join(root, ws.Name, proj.Name, sub.Name)
		if err := ensureContainedDir(root, subDir); err != nil {
			return false, err
		}
		targetDir, err := ensureManagedSubpathDir(ctx, subDir, sub.GitURL, sub.Subpath)
		if err != nil {
			return false, err
		}
		req.Cwd = targetDir

	case sub != nil && proj != nil && sub.Subpath != "" && sub.GitURL == "":
		repoDir := filepath.Join(root, ws.Name, proj.Name)
		if err := ensureContainedDir(root, repoDir); err != nil {
			return false, err
		}
		targetDir, err := ensureManagedSubpathDir(ctx, repoDir, proj.GitURL, sub.Subpath)
		if err != nil {
			return false, err
		}
		req.Cwd = targetDir

	case sub != nil && proj != nil:
		targetDir := filepath.Join(root, ws.Name, proj.Name, sub.Name)
		if err := ensureContainedDir(root, targetDir); err != nil {
			return false, err
		}
		if err := ensureManagedDir(ctx, targetDir, sub.GitURL); err != nil {
			return false, err
		}
		req.Cwd = targetDir

	case proj != nil:
		targetDir := filepath.Join(root, ws.Name, proj.Name)
		if err := ensureContainedDir(root, targetDir); err != nil {
			return false, err
		}
		if err := ensureManagedDir(ctx, targetDir, proj.GitURL); err != nil {
			return false, err
		}
		req.Cwd = targetDir

	default:
		targetDir := filepath.Join(root, ws.Name)
		if err := ensureContainedDir(root, targetDir); err != nil {
			return false, err
		}
		if err := ensureManagedDir(ctx, targetDir, ""); err != nil {
			return false, err
		}
		req.Cwd = targetDir
	}

	return true, nil
}
