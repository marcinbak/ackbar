package daemon

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

var (
	hashLineRegex  = regexp.MustCompile(`(?i)#L(\d+)(?:-L?(\d+))?$`)
	colonLineRegex = regexp.MustCompile(`:(\d+)(?:[-:](\d+))?$`)

	sensitiveSubstrings = []string{
		"/.ssh/", "/.ssh", "/.gnupg/", "/.gnupg", "/.aws/", "/.aws",
		"/etc/shadow", "/etc/sudoers", "/etc/master.passwd", "/.config/gcloud/", "/.config/gcloud",
	}
)

func isDriveLetter(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func stripFileScheme(raw string) string {
	s := strings.TrimSpace(raw)
	if strings.HasPrefix(s, "file://localhost/") {
		s = "/" + strings.TrimPrefix(s, "file://localhost/")
	} else if strings.HasPrefix(s, "file://") {
		s = strings.TrimPrefix(s, "file://")
	}
	if len(s) >= 3 && s[0] == '/' && isDriveLetter(s[1]) && s[2] == ':' {
		s = s[1:]
	}
	return s
}

func splitFilePathAndLine(rawPath string) (cleanPath string, line int, col int) {
	rawPath = strings.TrimSpace(rawPath)
	if rawPath == "" {
		return "", 0, 0
	}
	if loc := hashLineRegex.FindStringSubmatchIndex(rawPath); loc != nil {
		startL, _ := strconv.Atoi(rawPath[loc[2]:loc[3]])
		return rawPath[:loc[0]], startL, 0
	}
	if loc := colonLineRegex.FindStringSubmatchIndex(rawPath); loc != nil {
		startL, _ := strconv.Atoi(rawPath[loc[2]:loc[3]])
		colNum := 0
		if loc[4] >= 0 && loc[5] >= 0 && loc[4]-1 >= 0 && rawPath[loc[4]-1] == ':' {
			colNum, _ = strconv.Atoi(rawPath[loc[4]:loc[5]])
		}
		return rawPath[:loc[0]], startL, colNum
	}
	return rawPath, 0, 0
}

func isPathWithinOrEqual(target, parent string) bool {
	if parent == "" || target == "" {
		return false
	}
	cleanTarget := filepath.Clean(target)
	cleanParent := filepath.Clean(parent)
	if cleanTarget == cleanParent {
		return true
	}
	prefix := cleanParent
	if !strings.HasSuffix(prefix, string(filepath.Separator)) {
		prefix += string(filepath.Separator)
	}
	return strings.HasPrefix(cleanTarget, prefix)
}

func checkSensitivePath(p string) error {
	clean := filepath.Clean(p)
	lower := strings.ToLower(filepath.ToSlash(clean))
	for _, sub := range sensitiveSubstrings {
		if strings.Contains(lower, sub) || strings.HasSuffix(lower, strings.TrimSuffix(sub, "/")) {
			return fmt.Errorf("access denied: forbidden sensitive file path")
		}
	}
	return nil
}

func checkPermittedRoots(p string, sess *Session, extraAllowedRoot, homeDir string) bool {
	if (sess != nil && sess.Cwd != "" && isPathWithinOrEqual(p, sess.Cwd)) ||
		(extraAllowedRoot != "" && isPathWithinOrEqual(p, extraAllowedRoot)) ||
		(homeDir != "" && isPathWithinOrEqual(p, homeDir)) {
		return true
	}
	tmpRoots := []string{filepath.Clean(os.TempDir()), "/tmp", "/private/tmp", "/var/tmp"}
	if evalTmp, err := filepath.EvalSymlinks(os.TempDir()); err == nil && evalTmp != "" {
		tmpRoots = append(tmpRoots, filepath.Clean(evalTmp))
	}
	for _, tmp := range tmpRoots {
		if isPathWithinOrEqual(p, tmp) {
			return true
		}
	}
	return false
}

func validateResolvedPathTarget(target string, sess *Session, extraAllowedRoot, homeDir, errPrefix string) error {
	cleanTarget := filepath.Clean(target)
	if err := checkSensitivePath(cleanTarget); err != nil {
		return err
	}
	if !checkPermittedRoots(cleanTarget, sess, extraAllowedRoot, homeDir) {
		return fmt.Errorf("access denied: %s outside permitted directories", errPrefix)
	}
	return nil
}

const maxSymlinkHops = 16

func validateDanglingSymlinkWithDepth(path string, sess *Session, extraAllowedRoot, homeDir, errPrefix string, depth int) (bool, error) {
	cur := filepath.Clean(path)
	seen := make(map[string]struct{})
	first := true
	for hop := depth; hop < maxSymlinkHops; hop++ {
		fi, lerr := os.Lstat(cur)
		if lerr != nil || fi.Mode()&os.ModeSymlink == 0 {
			if first {
				return false, nil
			}
			if target, err := filepath.EvalSymlinks(cur); err == nil {
				return true, validateResolvedPathTarget(target, sess, extraAllowedRoot, homeDir, errPrefix)
			}
			return true, validateAncestorSymlinks(cur, sess, extraAllowedRoot, homeDir, errPrefix, hop)
		}
		first = false
		if _, dup := seen[cur]; dup {
			return true, fmt.Errorf("access denied: %s symlink loop", errPrefix)
		}
		seen[cur] = struct{}{}

		rawTarget, rerr := os.Readlink(cur)
		if rerr != nil {
			return true, fmt.Errorf("access denied: %s outside permitted directories", errPrefix)
		}
		target := rawTarget
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(cur), target)
		}
		cleanTarget := filepath.Clean(target)
		if err := validateResolvedPathTarget(cleanTarget, sess, extraAllowedRoot, homeDir, errPrefix); err != nil {
			return true, err
		}
		cur = cleanTarget
	}
	return true, fmt.Errorf("access denied: %s exceeded max symlink depth", errPrefix)
}

func validateAncestorSymlinks(clean string, sess *Session, extraAllowedRoot, homeDir, errPrefix string, depth int) error {
	anc := filepath.Dir(clean)
	for anc != "" && checkPermittedRoots(anc, sess, extraAllowedRoot, homeDir) {
		if ancTarget, aerr := filepath.EvalSymlinks(anc); aerr == nil {
			return validateResolvedPathTarget(ancTarget, sess, extraAllowedRoot, homeDir, errPrefix)
		} else if isAncSym, ancSymErr := validateDanglingSymlinkWithDepth(anc, sess, extraAllowedRoot, homeDir, errPrefix, depth+1); isAncSym {
			return ancSymErr
		}
		parent := filepath.Dir(anc)
		if parent == anc {
			break
		}
		anc = parent
	}
	return nil
}

func validatePermittedFilePath(cleanPath string, sess *Session, extraAllowedRoot, homeDir string) error {
	clean := filepath.Clean(cleanPath)
	if err := checkSensitivePath(clean); err != nil {
		return err
	}
	if !checkPermittedRoots(clean, sess, extraAllowedRoot, homeDir) {
		return fmt.Errorf("access denied: path outside permitted directories")
	}

	if target, err := filepath.EvalSymlinks(clean); err == nil {
		return validateResolvedPathTarget(target, sess, extraAllowedRoot, homeDir, "symlink target")
	} else if isSym, symErr := validateDanglingSymlinkWithDepth(clean, sess, extraAllowedRoot, homeDir, "symlink target", 0); isSym {
		return symErr
	} else {
		// Check nearest existing ancestor inside permitted roots on any EvalSymlinks error (ENOENT, ENOTDIR, EACCES).
		return validateAncestorSymlinks(clean, sess, extraAllowedRoot, homeDir, "symlink ancestor", 0)
	}
}

func extractUUIDCandidate(sessionID string) string {
	s := strings.TrimSpace(sessionID)
	if IsUUID(s) {
		return s
	}
	parts := strings.Split(s, ":")
	if len(parts) > 1 && IsUUID(parts[len(parts)-1]) {
		return parts[len(parts)-1]
	}
	if len(s) >= 36 && IsUUID(s[len(s)-36:]) {
		return s[len(s)-36:]
	}
	return ""
}

func antigravityBrainDirs(home string) []string {
	return antigravityBrainDirsWithConfig(home, "")
}

func (s *Server) resolveSessionForFile(sessionID string) *Session {
	if sessionID == "" {
		return nil
	}
	if sess := s.resolveSession(sessionID); sess != nil {
		return sess
	}
	uuidCandidate := extractUUIDCandidate(sessionID)
	if uuidCandidate == "" {
		return nil
	}
	homeDir, _ := os.UserHomeDir()
	if homeDir == "" {
		return nil
	}
	parentID := ""
	if s != nil {
		if h, ok := s.PluginRegistry().AsHooks("antigravity"); ok {
			parentID, _, _ = h.ResolveSubagentParent(homeDir, uuidCandidate)
		}
	}
	if parentID != "" {
		if parentSess := s.resolveSession(parentID); parentSess != nil {
			sessCopy := *parentSess
			sessCopy.NativeID = uuidCandidate
			return &sessCopy
		}
	}
	for _, bDir := range antigravityBrainDirs(homeDir) {
		if fi, err := os.Stat(filepath.Join(bDir, uuidCandidate)); err == nil && fi.IsDir() {
			return &Session{ID: sessionID, Agent: "antigravity", NativeID: uuidCandidate}
		}
	}
	return nil
}

func (s *Server) applyEffectiveCwd(sess *Session, cwdParam, targetHost string) (*Session, string, error) {
	origCwd := ""
	if sess != nil {
		origCwd = sess.Cwd
	}
	cwdParam = strings.TrimSpace(cwdParam)
	if cwdParam == "" {
		return sess, origCwd, nil
	}
	resolvedCwd, err := s.resolveCwdPath(sess, cwdParam)
	if err != nil {
		return nil, "", err
	}
	var effective *Session
	if sess != nil {
		cp := *sess
		cp.Cwd = resolvedCwd
		effective = &cp
	} else {
		effective = &Session{
			Host: targetHost,
			Cwd:  resolvedCwd,
		}
	}
	return effective, origCwd, nil
}

// resolveCwdPath validates a directory override without running file-only artifact/transcript fallbacks.
func (s *Server) resolveCwdPath(sess *Session, cwdParam string) (string, error) {
	reqPath := stripFileScheme(strings.TrimSpace(cwdParam))
	if reqPath == "" {
		return "", fmt.Errorf("empty file path")
	}
	homeDir, _ := os.UserHomeDir()
	if reqPath == "~" || strings.HasPrefix(reqPath, "~/") {
		if homeDir == "" {
			return "", fmt.Errorf("user home directory not found")
		}
		reqPath = filepath.Join(homeDir, strings.TrimPrefix(reqPath, "~"))
	}
	var targetPath string
	if filepath.IsAbs(reqPath) {
		targetPath = filepath.Clean(reqPath)
	} else if sess != nil && sess.Cwd != "" {
		targetPath = filepath.Clean(filepath.Join(sess.Cwd, reqPath))
	} else {
		wd, err := os.Getwd()
		if err != nil {
			return "", fmt.Errorf("cannot resolve relative path without session working directory")
		}
		targetPath = filepath.Clean(filepath.Join(wd, reqPath))
	}
	targetPath = rewriteCrossOSSameUserHome(targetPath, homeDir)
	if err := validatePermittedFilePath(targetPath, sess, "", homeDir); err != nil {
		return "", err
	}
	return targetPath, nil
}

func rewriteCrossOSSameUserHome(cleanPath, homeDir string) string {
	if homeDir == "" || !filepath.IsAbs(cleanPath) {
		return cleanPath
	}
	cleanHome := filepath.Clean(homeDir)
	currentUser := filepath.Base(cleanHome)
	if currentUser == "" || currentUser == "/" || currentUser == "." {
		return cleanPath
	}
	hasHomePrefix := cleanPath == cleanHome || strings.HasPrefix(cleanPath, cleanHome+string(filepath.Separator))
	if hasHomePrefix {
		return cleanPath
	}
	var rewritten string
	macPrefix := "/Users/" + currentUser
	linuxPrefix := "/home/" + currentUser
	if cleanPath == macPrefix || strings.HasPrefix(cleanPath, macPrefix+"/") {
		rewritten = filepath.Join(cleanHome, strings.TrimPrefix(strings.TrimPrefix(cleanPath, macPrefix), "/"))
	} else if cleanPath == linuxPrefix || strings.HasPrefix(cleanPath, linuxPrefix+"/") {
		rewritten = filepath.Join(cleanHome, strings.TrimPrefix(strings.TrimPrefix(cleanPath, linuxPrefix), "/"))
	}
	if rewritten != "" {
		if _, statErr := os.Stat(cleanPath); statErr != nil {
			return filepath.Clean(rewritten)
		}
	}
	return cleanPath
}

func tryWorktreeRootFallbacks(p string) []string {
	var out []string
	for _, marker := range []string{"/.worktrees/", "/.claude/worktrees/"} {
		if idx := strings.Index(p, marker); idx != -1 {
			repoRoot := p[:idx]
			rest := p[idx+len(marker):]
			for depth := 0; depth < 3; depth++ {
				slashIdx := strings.Index(rest, "/")
				if slashIdx == -1 || slashIdx == len(rest)-1 {
					break
				}
				rest = rest[slashIdx+1:]
				out = append(out, filepath.Join(repoRoot, rest))
			}
		}
	}
	return out
}

func tryWorktreeRootFallback(p string) string {
	if cands := tryWorktreeRootFallbacks(p); len(cands) > 0 {
		return cands[0]
	}
	return ""
}

func tryCrossOSOtherUserFallback(p, homeDir string) string {
	if homeDir == "" {
		return ""
	}
	cleanHome := filepath.Clean(homeDir)
	currentUser := filepath.Base(cleanHome)
	if runtime.GOOS != "darwin" && strings.HasPrefix(p, "/Users/") {
		rest := strings.TrimPrefix(p, "/Users/")
		if slashIdx := strings.Index(rest, "/"); slashIdx != -1 {
			otherUser := rest[:slashIdx]
			if otherUser != currentUser {
				return filepath.Join(cleanHome, rest[slashIdx+1:])
			}
		}
	} else if runtime.GOOS == "darwin" && strings.HasPrefix(p, "/home/") {
		rest := strings.TrimPrefix(p, "/home/")
		if slashIdx := strings.Index(rest, "/"); slashIdx != -1 {
			otherUser := rest[:slashIdx]
			if otherUser != currentUser {
				return filepath.Join(cleanHome, rest[slashIdx+1:])
			}
		}
	}
	return ""
}

func normalizeRequestedFilePath(sess *Session, rawPath, origCwd, homeDir string) (rawReq, normReq, cleanPath string, err error) {
	rawReq = strings.TrimSpace(rawPath)
	if rawReq == "" {
		return "", "", "", fmt.Errorf("empty file path")
	}

	normReq = stripFileScheme(rawReq)
	cleanReqPath, _, _ := splitFilePathAndLine(normReq)
	if cleanReqPath != "" {
		normReq = cleanReqPath
	}

	if normReq == "~" || strings.HasPrefix(normReq, "~/") {
		if homeDir == "" {
			return "", "", "", fmt.Errorf("user home directory not found")
		}
		normReq = filepath.Join(homeDir, strings.TrimPrefix(normReq, "~"))
	}

	var targetPath string
	if filepath.IsAbs(normReq) {
		targetPath = filepath.Clean(normReq)
	} else {
		cwd := ""
		if sess != nil && sess.Cwd != "" {
			cwd = sess.Cwd
		}
		if cwd == "" && origCwd != "" {
			cwd = origCwd
		}
		if cwd == "" {
			var wdErr error
			cwd, wdErr = os.Getwd()
			if wdErr != nil {
				return "", "", "", fmt.Errorf("cannot resolve relative path without session working directory")
			}
		}
		targetPath = filepath.Clean(filepath.Join(cwd, normReq))
	}

	cleanPath = rewriteCrossOSSameUserHome(filepath.Clean(targetPath), homeDir)
	return rawReq, normReq, cleanPath, nil
}

func resolveDirectFileAndRel(sess *Session, rawReq, normReq, cleanPath, origCwd, homeDir string) (resolved string, primaryErr error, rel string, isSafeRel bool) {
	primaryErr = validatePermittedFilePath(cleanPath, sess, origCwd, homeDir)
	if primaryErr == nil {
		if fi, err := os.Stat(cleanPath); err == nil && !fi.IsDir() {
			return cleanPath, nil, "", false
		}
	}

	var candidatePaths []string

	if strings.Contains(rawReq, "%") {
		if unescaped, err := url.PathUnescape(rawReq); err == nil && unescaped != rawReq {
			cleanUnescaped := stripFileScheme(unescaped)
			cleanUnescaped, _, _ = splitFilePathAndLine(cleanUnescaped)
			if cleanUnescaped == "~" || strings.HasPrefix(cleanUnescaped, "~/") {
				if homeDir != "" {
					cleanUnescaped = filepath.Join(homeDir, strings.TrimPrefix(cleanUnescaped, "~"))
				}
			}
			if !filepath.IsAbs(cleanUnescaped) {
				cwd := ""
				if sess != nil && sess.Cwd != "" {
					cwd = sess.Cwd
				}
				if cwd == "" && origCwd != "" {
					cwd = origCwd
				}
				if cwd != "" {
					cleanUnescaped = filepath.Join(cwd, cleanUnescaped)
				}
			}
			candidatePaths = append(candidatePaths, filepath.Clean(cleanUnescaped))
		}
	}

	if alt := tryCrossOSOtherUserFallback(cleanPath, homeDir); alt != "" {
		candidatePaths = append(candidatePaths, alt)
	}

	candidatePaths = append(candidatePaths, tryWorktreeRootFallbacks(cleanPath)...)
	for _, cand := range append([]string(nil), candidatePaths...) {
		candidatePaths = append(candidatePaths, tryWorktreeRootFallbacks(cand)...)
	}

	if !filepath.IsAbs(normReq) {
		rel = normReq
	} else if sess != nil && sess.Cwd != "" && isPathWithinOrEqual(cleanPath, sess.Cwd) {
		rel = strings.TrimPrefix(cleanPath, filepath.Clean(sess.Cwd))
		rel = strings.TrimPrefix(rel, string(filepath.Separator))
	} else if origCwd != "" && isPathWithinOrEqual(cleanPath, origCwd) {
		rel = strings.TrimPrefix(cleanPath, filepath.Clean(origCwd))
		rel = strings.TrimPrefix(rel, string(filepath.Separator))
	}

	if rel != "" {
		if unescapedRel, err := url.PathUnescape(rel); err == nil && unescapedRel != rel {
			rel = unescapedRel
		}
		rel = filepath.Clean(rel)
	}

	isSafeRel = isSafeRelPath(rel)
	if isSafeRel && origCwd != "" && (sess == nil || origCwd != sess.Cwd) {
		candidatePaths = append(candidatePaths, filepath.Join(origCwd, rel))
	}

	for _, cand := range candidatePaths {
		cand = filepath.Clean(cand)
		if fi, err := os.Stat(cand); err == nil && !fi.IsDir() {
			if validatePermittedFilePath(cand, sess, origCwd, homeDir) == nil {
				return cand, nil, "", false
			}
		}
	}
	return "", primaryErr, rel, isSafeRel
}

func collectWorktreeDirs(sess *Session, origCwd string) []string {
	var roots []string
	if sess != nil && sess.Cwd != "" {
		roots = append(roots, sess.Cwd)
	}
	if origCwd != "" && (sess == nil || origCwd != sess.Cwd) {
		roots = append(roots, origCwd)
	}
	var wtDirs []string
	for _, root := range roots {
		for _, wtBase := range []string{
			filepath.Join(root, ".worktrees"),
			filepath.Join(root, ".claude", "worktrees"),
		} {
			entries, err := os.ReadDir(wtBase)
			if err != nil {
				continue
			}
			for _, entry := range entries {
				if !entry.IsDir() {
					continue
				}
				lvl1 := filepath.Join(wtBase, entry.Name())
				wtDirs = append(wtDirs, lvl1)
				// Skip descending into an existing git worktree root so repo subdirs cannot shadow worktree files.
				if _, gitErr := os.Stat(filepath.Join(lvl1, ".git")); gitErr == nil {
					continue
				}
				if subEntries, serr := os.ReadDir(lvl1); serr == nil {
					for _, sub := range subEntries {
						if !sub.IsDir() || strings.HasPrefix(sub.Name(), ".") {
							continue
						}
						wtDirs = append(wtDirs, filepath.Join(lvl1, sub.Name()))
					}
				}
			}
		}
	}
	return wtDirs
}

func findFileInWorktreeDirs(wtDirs []string, rel string, sess *Session, origCwd, homeDir string) string {
	var bestMatch string
	var bestModTime time.Time
	for _, wtDir := range wtDirs {
		cand := filepath.Join(wtDir, rel)
		if fi, err := os.Stat(cand); err == nil && !fi.IsDir() {
			if validatePermittedFilePath(cand, sess, origCwd, homeDir) == nil {
				if bestMatch == "" || fi.ModTime().After(bestModTime) {
					bestMatch = cand
					bestModTime = fi.ModTime()
				}
			}
		}
	}
	return bestMatch
}

func (s *Server) resolveFilePath(sess *Session, reqPath string) (string, error) {
	return s.resolveFilePathWithOrigCwd(sess, reqPath, "")
}

func (s *Server) resolveFilePathWithOrigCwd(sess *Session, reqPath, origCwd string) (string, error) {
	homeDir, _ := os.UserHomeDir()
	rawReq, normReq, cleanPath, err := normalizeRequestedFilePath(sess, reqPath, origCwd, homeDir)
	if err != nil {
		return "", err
	}

	resolved, primaryErr, rel, isSafeRel := resolveDirectFileAndRel(sess, rawReq, normReq, cleanPath, origCwd, homeDir)
	if resolved != "" {
		return resolved, nil
	}

	var accCfgDir string
	if s != nil && s.db != nil && sess != nil {
		accCfgDir = resolveSessionAccountConfigDir(sess, homeDir, s.db)
	}

	if isSafeRel {
		if wtMatch := findFileInWorktreeDirs(collectWorktreeDirs(sess, origCwd), rel, sess, origCwd, homeDir); wtMatch != "" {
			return wtMatch, nil
		}

		if sess != nil && sess.Agent == "antigravity" {
			if agyCand := findAntigravityArtifactPath(rel, homeDir, accCfgDir, sess, origCwd); agyCand != "" {
				return agyCand, nil
			}
		}
		if txCand := findPathInSessionTranscript(rel, homeDir, accCfgDir, sess, origCwd); txCand != "" {
			return txCand, nil
		}
		if claudeCand := findClaudeArtifactPath(rel, homeDir, accCfgDir, sess, origCwd); claudeCand != "" {
			return claudeCand, nil
		}
		if sess == nil || sess.Agent != "antigravity" {
			if agyCand := findAntigravityArtifactPath(rel, homeDir, accCfgDir, sess, origCwd); agyCand != "" {
				return agyCand, nil
			}
		}
	}

	if brainRel := extractBrainRelPath(cleanPath); brainRel != "" {
		if agyCand := findAntigravityArtifactPath(brainRel, homeDir, accCfgDir, sess, origCwd); agyCand != "" {
			return agyCand, nil
		}
	}

	if primaryErr == nil {
		return cleanPath, nil
	}
	return "", primaryErr
}

func (s *Server) resolveExistingFilesBatch(ctx context.Context, sess *Session, origCwd string, rawPaths []string) map[string]bool {
	existing, _ := s.resolveExistingFilesWithVersionsBatch(ctx, sess, origCwd, rawPaths)
	return existing
}

func (s *Server) resolveExistingFilesWithVersionsBatch(ctx context.Context, sess *Session, origCwd string, rawPaths []string) (map[string]bool, map[string]string) {
	existing := make(map[string]bool)
	versions := make(map[string]string)
	recordExisting := func(rawPath, resolvedPath string) {
		existing[rawPath] = true
		if resolvedPath == "" {
			return
		}
		if _, ok := versions[rawPath]; ok {
			return
		}
		if fi, err := os.Stat(resolvedPath); err == nil && !fi.IsDir() {
			versions[rawPath] = formatFileVersion(fi)
		}
	}
	homeDir, _ := os.UserHomeDir()

	type pendingRelItem struct {
		rawPath  string
		rel      string
		brainRel string
	}

	seen := make(map[string]struct{}, len(rawPaths))
	var pending []pendingRelItem

	for _, rawPath := range rawPaths {
		if ctx != nil && ctx.Err() != nil {
			return existing, versions
		}
		if strings.TrimSpace(rawPath) == "" {
			continue
		}
		if _, dup := seen[rawPath]; dup {
			continue
		}
		seen[rawPath] = struct{}{}

		rawReq, normReq, cleanPath, err := normalizeRequestedFilePath(sess, rawPath, origCwd, homeDir)
		if err != nil {
			continue
		}
		if checkSensitivePath(cleanPath) != nil {
			continue
		}
		resolved, _, rel, isSafeRel := resolveDirectFileAndRel(sess, rawReq, normReq, cleanPath, origCwd, homeDir)
		if resolved != "" {
			recordExisting(rawPath, resolved)
			continue
		}
		brainRel := extractBrainRelPath(cleanPath)
		if isSafeRel || brainRel != "" {
			item := pendingRelItem{rawPath: rawPath}
			if isSafeRel {
				item.rel = rel
			}
			if brainRel != "" {
				item.brainRel = brainRel
			}
			pending = append(pending, item)
		}
	}

	if len(pending) == 0 || (ctx != nil && ctx.Err() != nil) {
		return existing, versions
	}

	var accCfgDir string
	if s != nil && s.db != nil && sess != nil {
		accCfgDir = resolveSessionAccountConfigDir(sess, homeDir, s.db)
	}

	relRawMap := make(map[string][]string)
	for _, it := range pending {
		if it.rel != "" {
			relRawMap[it.rel] = append(relRawMap[it.rel], it.rawPath)
		}
	}

	// Scan worktrees once across all remaining relative paths.
	if len(relRawMap) > 0 {
		wtDirs := collectWorktreeDirs(sess, origCwd)
		if len(wtDirs) > 0 {
			for rel, rawList := range relRawMap {
				if ctx != nil && ctx.Err() != nil {
					return existing, versions
				}
				if wtMatch := findFileInWorktreeDirs(wtDirs, rel, sess, origCwd, homeDir); wtMatch != "" {
					for _, rawPath := range rawList {
						recordExisting(rawPath, wtMatch)
					}
					delete(relRawMap, rel)
				}
			}
		}
	}

	remainingKeys := func(includeBrain bool) ([]string, map[string][]string) {
		combined := make(map[string][]string)
		for rel, rawList := range relRawMap {
			var unresolved []string
			for _, rawPath := range rawList {
				if !existing[rawPath] {
					unresolved = append(unresolved, rawPath)
				}
			}
			if len(unresolved) == 0 {
				delete(relRawMap, rel)
				continue
			}
			relRawMap[rel] = unresolved
			combined[rel] = append(combined[rel], unresolved...)
		}
		if includeBrain {
			for _, it := range pending {
				if it.brainRel != "" && !existing[it.rawPath] {
					combined[it.brainRel] = append(combined[it.brainRel], it.rawPath)
				}
			}
		}
		keys := make([]string, 0, len(combined))
		for k := range combined {
			keys = append(keys, k)
		}
		return keys, combined
	}

	markResolved := func(found map[string]string, lookup map[string][]string, isBrainPhase bool) {
		for rel, resolvedPath := range found {
			for _, rawPath := range lookup[rel] {
				recordExisting(rawPath, resolvedPath)
			}
			if !isBrainPhase || relRawMap[rel] != nil {
				delete(relRawMap, rel)
			}
		}
	}

	runAntigravity := func() {
		if ctx != nil && ctx.Err() != nil {
			return
		}
		keys, lookup := remainingKeys(true)
		if len(keys) == 0 {
			return
		}
		found := findAntigravityArtifactPathsBatch(ctx, keys, homeDir, accCfgDir, sess, origCwd)
		markResolved(found, lookup, true)
	}

	runTranscript := func() {
		if ctx != nil && ctx.Err() != nil {
			return
		}
		keys, lookup := remainingKeys(false)
		if len(keys) == 0 {
			return
		}
		found := findPathsInSessionTranscriptBatch(ctx, keys, homeDir, accCfgDir, sess, origCwd)
		markResolved(found, lookup, false)
	}

	runClaude := func() {
		if ctx != nil && ctx.Err() != nil {
			return
		}
		keys, lookup := remainingKeys(false)
		if len(keys) == 0 {
			return
		}
		found := findClaudeArtifactPathsBatch(ctx, keys, homeDir, accCfgDir, sess, origCwd)
		markResolved(found, lookup, false)
	}

	if sess != nil && sess.Agent == "antigravity" {
		runAntigravity()
		runTranscript()
		runClaude()
	} else {
		runTranscript()
		runClaude()
		runAntigravity()
	}

	return existing, versions
}
