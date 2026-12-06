package daemon

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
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
	ErrInvalidGitURL = errors.New("invalid git URL")
	managedDirLocks  sync.Map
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

func resolveWorkspacesRootWithHome(raw, home string) (string, error) {
	for _, r := range raw {
		if unicode.IsControl(r) {
			return "", fmt.Errorf("%w: workspaces_root cannot contain control characters", ErrHierarchyInvalid)
		}
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		trimmed = defaultWorkspacesRoot
	}
	if trimmed == "~" {
		if home == "" {
			return "", fmt.Errorf("%w: cannot resolve home directory for workspaces_root", ErrHierarchyInvalid)
		}
		trimmed = home
	} else if strings.HasPrefix(trimmed, "~/") {
		if home == "" {
			return "", fmt.Errorf("%w: cannot resolve home directory for workspaces_root", ErrHierarchyInvalid)
		}
		trimmed = filepath.Join(home, trimmed[2:])
	}
	if !filepath.IsAbs(trimmed) {
		return "", fmt.Errorf("%w: workspaces_root must be an absolute path or start with ~/", ErrHierarchyInvalid)
	}
	cleaned := filepath.Clean(trimmed)
	if cleaned == "/" {
		return "", fmt.Errorf("%w: workspaces_root cannot be '/'", ErrHierarchyInvalid)
	}
	return cleaned, nil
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
	if home == "" {
		home = "/tmp"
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
	if strings.HasPrefix(strings.ToLower(raw), "ext::") {
		return fmt.Errorf("%w: unsupported git transport protocol", ErrInvalidGitURL)
	}
	return nil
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

	if info, err := os.Stat(cleanTarget); err == nil {
		if info.IsDir() {
			return nil
		}
		return fmt.Errorf("managed path %q exists and is not a directory", cleanTarget)
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("stat managed path %q: %w", cleanTarget, err)
	}

	if gitURL != "" {
		if err := validateGitCloneURL(gitURL); err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(cleanTarget), 0755); err != nil {
			return fmt.Errorf("create managed workspace parent directory: %w", err)
		}
		cloneCtx, cancel := context.WithTimeout(ctx, managedCloneTimeout)
		defer cancel()

		cmd := exec.CommandContext(cloneCtx, "git", "clone", "--", gitURL, cleanTarget)
		cmd.Env = nonInteractiveGitEnv()
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			// Safe to remove because Stat confirmed cleanTarget did not exist before clone started.
			_ = os.RemoveAll(cleanTarget)
			errMsg := strings.TrimSpace(stderr.String())
			if errMsg == "" {
				errMsg = strings.TrimSpace(stdout.String())
			}
			if errMsg != "" {
				return fmt.Errorf("git clone %s failed: %w: %s", redactGitURL(gitURL), err, errMsg)
			}
			return fmt.Errorf("git clone %s failed: %w", redactGitURL(gitURL), err)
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

func ensureContainedDir(baseDir, targetDir string) error {
	if err := ensureWithinBase(baseDir, targetDir); err != nil {
		return err
	}
	cleanBase := filepath.Clean(baseDir)
	cleanTarget := filepath.Clean(targetDir)
	realBase, err := filepath.EvalSymlinks(cleanBase)
	if err != nil {
		return fmt.Errorf("resolve repository directory: %w", err)
	}
	probe := cleanTarget
	for {
		if _, statErr := os.Lstat(probe); statErr == nil {
			realProbe, evalErr := filepath.EvalSymlinks(probe)
			if evalErr != nil {
				return fmt.Errorf("resolve subpath: %w", evalErr)
			}
			realRel, relErr := filepath.Rel(realBase, realProbe)
			if relErr != nil || realRel == ".." || strings.HasPrefix(realRel, ".."+string(filepath.Separator)) || filepath.IsAbs(realRel) {
				return fmt.Errorf("%w: subpath resolves outside repository directory", ErrHierarchyInvalid)
			}
			break
		}
		parent := filepath.Dir(probe)
		if parent == probe || parent == cleanBase {
			break
		}
		probe = parent
	}
	return nil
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

func (s *Server) resolveManagedSpawnCwd(ctx context.Context, req *spawnRequest) (bool, error) {
	if s == nil || s.db == nil || req == nil {
		return false, nil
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
			return false, err
		}
		if sub == nil {
			return false, fmt.Errorf("%w: subproject %q not found", ErrHierarchyNotFound, req.SubprojectID)
		}
		if req.ProjectID != "" && sub.ProjectID != req.ProjectID {
			return false, fmt.Errorf("%w: subproject %q does not belong to project %q", ErrHierarchyInvalid, req.SubprojectID, req.ProjectID)
		}
		req.ProjectID = sub.ProjectID
	}

	if req.ProjectID != "" {
		proj, err = s.db.GetProject(req.ProjectID)
		if err != nil {
			return false, err
		}
		if proj == nil {
			return false, fmt.Errorf("%w: project %q not found", ErrHierarchyNotFound, req.ProjectID)
		}
		if req.WorkspaceID != "" && proj.WorkspaceID != req.WorkspaceID {
			return false, fmt.Errorf("%w: project %q does not belong to workspace %q", ErrHierarchyInvalid, req.ProjectID, req.WorkspaceID)
		}
		req.WorkspaceID = proj.WorkspaceID
	}

	if req.WorkspaceID != "" {
		ws, err = s.db.GetWorkspace(req.WorkspaceID)
		if err != nil {
			return false, err
		}
		if ws == nil {
			return false, fmt.Errorf("%w: workspace %q not found", ErrHierarchyNotFound, req.WorkspaceID)
		}
	}

	wsName, projName, subName := splitLegacyPath(req.NodePath)
	if ws == nil && wsName != "" {
		ws, err = s.db.GetWorkspaceByName(wsName)
		if err != nil {
			return false, err
		}
	}
	if ws == nil {
		return false, nil
	}
	if proj == nil && projName != "" {
		if wsName == "" || strings.EqualFold(ws.Name, wsName) {
			proj, err = s.db.getProjectByName(ws.ID, projName)
			if err != nil {
				return false, err
			}
		}
		if proj == nil {
			return false, nil
		}
	}
	if sub == nil && subName != "" && proj != nil {
		if projName == "" || strings.EqualFold(proj.Name, projName) {
			sub, err = s.db.getSubprojectByName(proj.ID, subName)
			if err != nil {
				return false, err
			}
		}
		if sub == nil {
			return false, nil
		}
	}

	req.WorkspaceID = ws.ID
	if proj != nil {
		req.ProjectID = proj.ID
	}
	if sub != nil {
		req.SubprojectID = sub.ID
	}
	if resolvedPath := formatHierarchyNodePath(ws, proj, sub); resolvedPath != "" {
		req.NodePath = resolvedPath
		if req.RepoNodePath == "" && !req.IsSupervisor {
			req.RepoNodePath = resolvedPath
		}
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
	case sub != nil && proj != nil && sub.Subpath != "" && sub.GitURL == "":
		repoDir := filepath.Join(root, ws.Name, proj.Name)
		if err := ensureWithinBase(root, repoDir); err != nil {
			return false, err
		}
		if err := ensureManagedDir(ctx, repoDir, proj.GitURL); err != nil {
			return false, err
		}
		cleanSub, err := validateSubpath(sub.Subpath)
		if err != nil {
			return false, err
		}
		targetDir := filepath.Clean(filepath.Join(repoDir, filepath.FromSlash(cleanSub)))
		if err := ensureContainedDir(repoDir, targetDir); err != nil {
			return false, err
		}
		if info, err := os.Stat(targetDir); err == nil {
			if !info.IsDir() {
				return false, fmt.Errorf("managed subpath %q exists and is not a directory", targetDir)
			}
		} else if os.IsNotExist(err) {
			if err := os.MkdirAll(targetDir, 0755); err != nil {
				return false, fmt.Errorf("create managed subpath directory %q: %w", targetDir, err)
			}
		} else {
			return false, fmt.Errorf("stat managed subpath %q: %w", targetDir, err)
		}
		req.Cwd = targetDir

	case sub != nil && proj != nil:
		targetDir := filepath.Join(root, ws.Name, proj.Name, sub.Name)
		if err := ensureWithinBase(root, targetDir); err != nil {
			return false, err
		}
		if err := ensureManagedDir(ctx, targetDir, sub.GitURL); err != nil {
			return false, err
		}
		req.Cwd = targetDir

	case proj != nil:
		targetDir := filepath.Join(root, ws.Name, proj.Name)
		if err := ensureWithinBase(root, targetDir); err != nil {
			return false, err
		}
		if err := ensureManagedDir(ctx, targetDir, proj.GitURL); err != nil {
			return false, err
		}
		req.Cwd = targetDir

	default:
		targetDir := filepath.Join(root, ws.Name)
		if err := ensureWithinBase(root, targetDir); err != nil {
			return false, err
		}
		if err := ensureManagedDir(ctx, targetDir, ""); err != nil {
			return false, err
		}
		req.Cwd = targetDir
	}

	return true, nil
}
