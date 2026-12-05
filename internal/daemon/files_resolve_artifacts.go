package daemon

import (
	"bufio"
	"errors"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	maxTranscriptScanBytes  = 16 * 1024 * 1024
	maxTranscriptLineBytes  = 512 * 1024
	maxTranscriptStatChecks = 256
)

func dedupePaths(paths []string) []string {
	seen := make(map[string]struct{}, len(paths))
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		if p == "" {
			continue
		}
		clean := filepath.Clean(p)
		if _, ok := seen[clean]; ok {
			continue
		}
		seen[clean] = struct{}{}
		out = append(out, clean)
	}
	return out
}

func isSafeRelPath(rel string) bool {
	return rel != "" && rel != "." && rel != ".." && !filepath.IsAbs(rel) &&
		!strings.HasPrefix(rel, ".."+string(filepath.Separator)) &&
		!strings.ContainsAny(rel, "*?[")
}

func antigravityBrainDirsWithConfig(home, accCfgDir string) []string {
	var dirs []string
	if accCfgDir != "" {
		dirs = append(dirs,
			filepath.Join(accCfgDir, "brain"),
			filepath.Join(accCfgDir, "antigravity", "brain"),
			filepath.Join(accCfgDir, "antigravity-cli", "brain"),
			filepath.Join(accCfgDir, ".gemini", "antigravity-cli", "brain"),
		)
	}
	if home != "" {
		dirs = append(dirs,
			filepath.Join(home, ".gemini", "antigravity", "brain"),
			filepath.Join(home, ".gemini", "antigravity-cli", "brain"),
			filepath.Join(home, ".antigravity", "brain"),
		)
		for _, pat := range []string{
			filepath.Join(home, ".gemini-profiles", "*", "brain"),
			filepath.Join(home, ".gemini-profiles", "*", "antigravity", "brain"),
			filepath.Join(home, ".gemini-profiles", "*", "antigravity-cli", "brain"),
			filepath.Join(home, ".gemini-profiles", "*", ".gemini", "antigravity-cli", "brain"),
		} {
			if m, err := filepath.Glob(pat); err == nil {
				dirs = append(dirs, m...)
			}
		}
	}
	return dedupePaths(dirs)
}

func claudeConfigDirs(home, accCfgDir string) []string {
	var dirs []string
	if accCfgDir != "" {
		dirs = append(dirs, accCfgDir)
	}
	if home != "" {
		dirs = append(dirs, filepath.Join(home, ".claude"))
		if m, err := filepath.Glob(filepath.Join(home, ".claude-profiles", "*")); err == nil {
			dirs = append(dirs, m...)
		}
	}
	return dedupePaths(dirs)
}

func extractBrainRelPath(p string) string {
	slash := filepath.ToSlash(filepath.Clean(p))
	idx := strings.Index(slash, "/brain/")
	if idx == -1 {
		return ""
	}
	rest := slash[idx+len("/brain/"):]
	sepIdx := strings.Index(rest, "/")
	if sepIdx == -1 {
		return ""
	}
	idSeg := rest[:sepIdx]
	if !IsUUID(idSeg) {
		return ""
	}
	relRaw := rest[sepIdx+1:]
	if strings.Contains(relRaw, "%") {
		if unescaped, err := url.PathUnescape(relRaw); err == nil {
			relRaw = unescaped
		}
	}
	rel := filepath.Clean(filepath.FromSlash(relRaw))
	if !isSafeRelPath(rel) {
		return ""
	}
	return rel
}

func findFileInDirBounded(rootDir, rel string, maxDepth int, sess *Session, origCwd, homeDir string) (string, time.Time) {
	if fi, err := os.Stat(rootDir); err != nil || !fi.IsDir() {
		return "", time.Time{}
	}
	for _, direct := range []string{
		filepath.Join(rootDir, rel),
		filepath.Join(rootDir, "scratch", rel),
	} {
		if fi, err := os.Stat(direct); err == nil && !fi.IsDir() {
			if validatePermittedFilePath(direct, sess, origCwd, homeDir) == nil {
				return direct, fi.ModTime()
			}
		}
	}

	relSlash := filepath.ToSlash(rel)
	matchBaseOnly := !strings.Contains(relSlash, "/")
	var bestPath string
	var bestMod time.Time

	_ = filepath.WalkDir(rootDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if p == rootDir {
			return nil
		}
		subRel, rerr := filepath.Rel(rootDir, p)
		if rerr != nil {
			return nil
		}
		subSlash := filepath.ToSlash(subRel)
		depth := strings.Count(subSlash, "/")
		if d.IsDir() {
			name := d.Name()
			if name == ".system_generated" || name == ".git" || name == "node_modules" || depth >= maxDepth {
				return filepath.SkipDir
			}
			return nil
		}
		if depth > maxDepth {
			return nil
		}
		matched := subSlash == relSlash || (matchBaseOnly && d.Name() == relSlash) || strings.HasSuffix(subSlash, "/"+relSlash)
		if !matched {
			return nil
		}
		fi, serr := os.Stat(p)
		if serr != nil || fi.IsDir() {
			return nil
		}
		if validatePermittedFilePath(p, sess, origCwd, homeDir) != nil {
			return nil
		}
		if bestPath == "" || fi.ModTime().After(bestMod) {
			bestPath = p
			bestMod = fi.ModTime()
		}
		return nil
	})
	return bestPath, bestMod
}

func findAntigravityArtifactPath(rel, homeDir, accCfgDir string, sess *Session, origCwd string) string {
	if !isSafeRelPath(rel) || (homeDir == "" && accCfgDir == "") {
		return ""
	}
	var nativeID string
	if sess != nil {
		nativeID = sess.NativeID
		if nativeID == "" {
			nativeID = extractUUIDCandidate(sess.ID)
		}
	}
	if nativeID == "" {
		return ""
	}

	var bestPath string
	var bestMod time.Time
	updateBest := func(p string, mt time.Time) {
		if p != "" && (bestPath == "" || mt.After(bestMod)) {
			bestPath = p
			bestMod = mt
		}
	}

	brainDirs := antigravityBrainDirsWithConfig(homeDir, accCfgDir)
	for _, bDir := range brainDirs {
		p, mt := findFileInDirBounded(filepath.Join(bDir, nativeID), rel, 3, sess, origCwd, homeDir)
		updateBest(p, mt)

		subagentsDir := filepath.Join(bDir, nativeID, ".system_generated", "subagents")
		if entries, err := os.ReadDir(subagentsDir); err == nil {
			for _, entry := range entries {
				if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
					continue
				}
				subUUID := strings.TrimSuffix(entry.Name(), ".json")
				if subUUID == "" || strings.ContainsAny(subUUID, "/\\") {
					continue
				}
				sp, smt := findFileInDirBounded(filepath.Join(bDir, subUUID), rel, 3, sess, origCwd, homeDir)
				updateBest(sp, smt)
			}
		}
	}
	return bestPath
}

func findClaudeArtifactPath(rel, homeDir, accCfgDir string, sess *Session, origCwd string) string {
	if !isSafeRelPath(rel) || (homeDir == "" && accCfgDir == "") {
		return ""
	}
	cfgDirs := claudeConfigDirs(homeDir, accCfgDir)
	ext := strings.ToLower(filepath.Ext(rel))

	for _, cDir := range cfgDirs {
		if ext == ".md" || ext == ".markdown" || strings.HasPrefix(filepath.ToSlash(rel), "plans/") {
			planCand := filepath.Join(cDir, "plans", strings.TrimPrefix(filepath.ToSlash(rel), "plans/"))
			if fi, err := os.Stat(planCand); err == nil && !fi.IsDir() {
				if validatePermittedFilePath(planCand, sess, origCwd, homeDir) == nil {
					return planCand
				}
			}
		}
	}

	var repoPrefix string
	if sess != nil && sess.Cwd != "" {
		base := strings.ToLower(filepath.Base(filepath.Clean(sess.Cwd)))
		if base != "" && base != "." && base != "/" {
			repoPrefix = base + "-"
		}
	}

	var bestScoped, bestAny string
	var bestScopedMod, bestAnyMod time.Time

	for _, cDir := range cfgDirs {
		runsDir := filepath.Join(cDir, "dev-workflow-runs")
		entries, err := os.ReadDir(runsDir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			cand := filepath.Join(runsDir, entry.Name(), rel)
			fi, serr := os.Stat(cand)
			if serr != nil || fi.IsDir() {
				continue
			}
			if validatePermittedFilePath(cand, sess, origCwd, homeDir) != nil {
				continue
			}
			if repoPrefix != "" && strings.HasPrefix(strings.ToLower(entry.Name()), repoPrefix) {
				if bestScoped == "" || fi.ModTime().After(bestScopedMod) {
					bestScoped = cand
					bestScopedMod = fi.ModTime()
				}
			} else {
				if bestAny == "" || fi.ModTime().After(bestAnyMod) {
					bestAny = cand
					bestAnyMod = fi.ModTime()
				}
			}
		}
	}
	if bestScoped != "" {
		return bestScoped
	}
	return bestAny
}

func isTranscriptPathDelim(b byte) bool {
	switch b {
	case '"', '\'', '`', '(', ')', '<', '>', '\n', '\r', '\t', ' ', ',', ';', '|', '[', ']', '{', '}':
		return true
	default:
		return false
	}
}

func scanTranscriptForRelPath(transcriptPath, rel, homeDir string, sess *Session, origCwd string) string {
	f, err := os.Open(transcriptPath)
	if err != nil {
		return ""
	}
	defer f.Close()

	seeked := false
	if fi, serr := f.Stat(); serr == nil && fi.Size() > maxTranscriptScanBytes {
		if _, seekErr := f.Seek(fi.Size()-maxTranscriptScanBytes, io.SeekStart); seekErr == nil {
			seeked = true
		}
	}

	suffix := "/" + filepath.ToSlash(rel)
	// Bound total bytes read and use ReadSlice so oversized base64 lines never allocate unbounded memory.
	reader := bufio.NewReaderSize(io.LimitReader(f, maxTranscriptScanBytes), maxTranscriptLineBytes)
	if seeked {
		for {
			_, err := reader.ReadSlice('\n')
			if !errors.Is(err, bufio.ErrBufferFull) {
				break
			}
		}
	}
	var lastValid string
	checked := make(map[string]bool)

	for {
		lineBytes, rerr := reader.ReadSlice('\n')
		if errors.Is(rerr, bufio.ErrBufferFull) {
			for errors.Is(rerr, bufio.ErrBufferFull) {
				_, rerr = reader.ReadSlice('\n')
			}
			if rerr != nil {
				break
			}
			continue
		}
		if len(lineBytes) > 0 {
			line := string(lineBytes)
			if strings.Contains(line, suffix) {
				searchFrom := 0
				for {
					idx := strings.Index(line[searchFrom:], suffix)
					if idx == -1 {
						break
					}
					matchStart := searchFrom + idx
					matchEnd := matchStart + len(suffix)
					searchFrom = matchEnd

					if matchEnd < len(line) && !isTranscriptPathDelim(line[matchEnd]) && line[matchEnd] != '\\' {
						continue
					}
					start := matchStart
					for start > 0 && !isTranscriptPathDelim(line[start-1]) {
						if line[start-1] == '\\' && start < len(line) && (line[start] == 'n' || line[start] == 'r' || line[start] == 't' || line[start] == '"') {
							start++
							break
						}
						start--
					}
					cand := strings.TrimSpace(line[start:matchEnd])
					cand = strings.TrimPrefix(cand, "file://localhost")
					cand = strings.TrimPrefix(cand, "file://")
					if cand == "~" || strings.HasPrefix(cand, "~/") {
						if homeDir != "" {
							cand = filepath.Join(homeDir, strings.TrimPrefix(cand, "~"))
						}
					}
					if !filepath.IsAbs(cand) {
						continue
					}
					cand = filepath.Clean(cand)
					if valid, seen := checked[cand]; seen {
						if valid {
							lastValid = cand
						}
						continue
					}
					if len(checked) >= maxTranscriptStatChecks {
						continue
					}
					valid := false
					if fi, serr := os.Stat(cand); serr == nil && !fi.IsDir() {
						if validatePermittedFilePath(cand, sess, origCwd, homeDir) == nil {
							valid = true
							lastValid = cand
						}
					}
					checked[cand] = valid
				}
			}
		}
		if rerr != nil {
			break
		}
	}
	return lastValid
}

func findPathInSessionTranscript(rel, homeDir, accCfgDir string, sess *Session, origCwd string) string {
	if sess == nil || !isSafeRelPath(rel) || (homeDir == "" && accCfgDir == "") {
		return ""
	}
	nativeID := sess.NativeID
	if nativeID == "" {
		nativeID = extractUUIDCandidate(sess.ID)
	}
	if nativeID == "" {
		return ""
	}

	var candidates []string
	if homeDir != "" {
		if tp := findClaudeTranscriptPath(homeDir, nativeID, sess.Cwd); tp != "" {
			candidates = append(candidates, tp)
		}
	}
	if accCfgDir != "" {
		cleanID := filepath.Base(filepath.Clean(nativeID))
		if cleanID != "" && cleanID != "." && cleanID != ".." && !strings.ContainsAny(cleanID, "*?[") {
			if m, err := filepath.Glob(filepath.Join(accCfgDir, "projects", "*", cleanID+".jsonl")); err == nil {
				candidates = append(candidates, m...)
			}
		}
	}
	for _, bDir := range antigravityBrainDirsWithConfig(homeDir, accCfgDir) {
		tp := filepath.Join(bDir, nativeID, ".system_generated", "logs", "transcript.jsonl")
		if fileExists(tp) {
			candidates = append(candidates, tp)
		}
	}

	for _, tp := range dedupePaths(candidates) {
		if found := scanTranscriptForRelPath(tp, rel, homeDir, sess, origCwd); found != "" {
			return found
		}
	}
	return ""
}
