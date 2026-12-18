package daemon

import (
	"bufio"
	"context"
	"errors"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var onTranscriptFileScan func(string)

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

type boundedDirMatch struct {
	path    string
	modTime time.Time
}

func findFilesInDirBoundedBatch(ctx context.Context, rootDir string, rels []string, maxDepth int, sess *Session, origCwd, homeDir string) map[string]boundedDirMatch {
	results := make(map[string]boundedDirMatch)
	if len(rels) == 0 || (ctx != nil && ctx.Err() != nil) {
		return results
	}
	if fi, err := os.Stat(rootDir); err != nil || !fi.IsDir() {
		return results
	}

	type walkTarget struct {
		rel           string
		relSlash      string
		matchBaseOnly bool
	}
	var walkTargets []walkTarget

	for _, rel := range rels {
		if ctx != nil && ctx.Err() != nil {
			return results
		}
		matchedDirect := false
		for _, direct := range []string{
			filepath.Join(rootDir, rel),
			filepath.Join(rootDir, "scratch", rel),
		} {
			if fi, err := os.Stat(direct); err == nil && !fi.IsDir() {
				if validatePermittedFilePath(direct, sess, origCwd, homeDir) == nil {
					results[rel] = boundedDirMatch{path: direct, modTime: fi.ModTime()}
					matchedDirect = true
					break
				}
			}
		}
		if !matchedDirect {
			relSlash := filepath.ToSlash(rel)
			walkTargets = append(walkTargets, walkTarget{
				rel:           rel,
				relSlash:      relSlash,
				matchBaseOnly: !strings.Contains(relSlash, "/"),
			})
		}
	}

	if len(walkTargets) == 0 || (ctx != nil && ctx.Err() != nil) {
		return results
	}

	_ = filepath.WalkDir(rootDir, func(p string, d fs.DirEntry, err error) error {
		if ctx != nil && ctx.Err() != nil {
			return filepath.SkipAll
		}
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

		var matched []string
		name := d.Name()
		for _, t := range walkTargets {
			if subSlash == t.relSlash || (t.matchBaseOnly && name == t.relSlash) || strings.HasSuffix(subSlash, "/"+t.relSlash) {
				matched = append(matched, t.rel)
			}
		}
		if len(matched) == 0 {
			return nil
		}

		fi, serr := os.Stat(p)
		if serr != nil || fi.IsDir() {
			return nil
		}
		if validatePermittedFilePath(p, sess, origCwd, homeDir) != nil {
			return nil
		}
		mt := fi.ModTime()
		for _, rel := range matched {
			prev, ok := results[rel]
			if !ok || mt.After(prev.modTime) {
				results[rel] = boundedDirMatch{path: p, modTime: mt}
			}
		}
		return nil
	})
	return results
}

func findAntigravityArtifactPath(rel, homeDir, accCfgDir string, sess *Session, origCwd string) string {
	found := findAntigravityArtifactPathsBatch(context.Background(), []string{rel}, homeDir, accCfgDir, sess, origCwd)
	return found[rel]
}

func findAntigravityArtifactPathsBatch(ctx context.Context, rels []string, homeDir, accCfgDir string, sess *Session, origCwd string) map[string]string {
	out := make(map[string]string)
	if len(rels) == 0 || (homeDir == "" && accCfgDir == "") || (ctx != nil && ctx.Err() != nil) {
		return out
	}
	var nativeID string
	if sess != nil {
		nativeID = sess.NativeID
		if nativeID == "" {
			nativeID = extractUUIDCandidate(sess.ID)
		}
	}
	if nativeID == "" {
		return out
	}

	var safeRels []string
	seen := make(map[string]struct{}, len(rels))
	for _, rel := range rels {
		if !isSafeRelPath(rel) {
			continue
		}
		if _, dup := seen[rel]; dup {
			continue
		}
		seen[rel] = struct{}{}
		safeRels = append(safeRels, rel)
	}
	if len(safeRels) == 0 {
		return out
	}

	best := make(map[string]boundedDirMatch)
	mergeMatches := func(m map[string]boundedDirMatch) {
		for rel, cand := range m {
			if cand.path == "" {
				continue
			}
			if prev, ok := best[rel]; !ok || cand.modTime.After(prev.modTime) {
				best[rel] = cand
			}
		}
	}

	brainDirs := antigravityBrainDirsWithConfig(homeDir, accCfgDir)
	for _, bDir := range brainDirs {
		if ctx != nil && ctx.Err() != nil {
			break
		}
		mergeMatches(findFilesInDirBoundedBatch(ctx, filepath.Join(bDir, nativeID), safeRels, 3, sess, origCwd, homeDir))

		subagentsDir := filepath.Join(bDir, nativeID, ".system_generated", "subagents")
		if entries, err := os.ReadDir(subagentsDir); err == nil {
			for _, entry := range entries {
				if ctx != nil && ctx.Err() != nil {
					break
				}
				if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
					continue
				}
				subUUID := strings.TrimSuffix(entry.Name(), ".json")
				if subUUID == "" || strings.ContainsAny(subUUID, "/\\") {
					continue
				}
				mergeMatches(findFilesInDirBoundedBatch(ctx, filepath.Join(bDir, subUUID), safeRels, 3, sess, origCwd, homeDir))
			}
		}
	}

	for rel, m := range best {
		out[rel] = m.path
	}
	return out
}

func findClaudeArtifactPath(rel, homeDir, accCfgDir string, sess *Session, origCwd string) string {
	found := findClaudeArtifactPathsBatch(context.Background(), []string{rel}, homeDir, accCfgDir, sess, origCwd)
	return found[rel]
}

func findClaudeArtifactPathsBatch(ctx context.Context, rels []string, homeDir, accCfgDir string, sess *Session, origCwd string) map[string]string {
	out := make(map[string]string)
	if len(rels) == 0 || (homeDir == "" && accCfgDir == "") || (ctx != nil && ctx.Err() != nil) {
		return out
	}

	cfgDirs := claudeConfigDirs(homeDir, accCfgDir)
	var repoPrefix string
	if sess != nil && sess.Cwd != "" {
		base := strings.ToLower(filepath.Base(filepath.Clean(sess.Cwd)))
		if base != "" && base != "." && base != "/" {
			repoPrefix = base + "-"
		}
	}

	type runDirEntry struct {
		path      string
		repoMatch bool
	}
	var runDirs []runDirEntry
	var runDirsLoaded bool
	loadRunDirs := func() {
		if runDirsLoaded {
			return
		}
		runDirsLoaded = true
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
				runDirs = append(runDirs, runDirEntry{
					path:      filepath.Join(runsDir, entry.Name()),
					repoMatch: repoPrefix != "" && strings.HasPrefix(strings.ToLower(entry.Name()), repoPrefix),
				})
			}
		}
	}

	for _, rel := range rels {
		if ctx != nil && ctx.Err() != nil {
			return out
		}
		if !isSafeRelPath(rel) {
			continue
		}
		relSlash := filepath.ToSlash(rel)
		ext := strings.ToLower(filepath.Ext(rel))

		matchedPlan := false
		if ext == ".md" || ext == ".markdown" || strings.HasPrefix(relSlash, "plans/") {
			for _, cDir := range cfgDirs {
				planCand := filepath.Join(cDir, "plans", strings.TrimPrefix(relSlash, "plans/"))
				if fi, err := os.Stat(planCand); err == nil && !fi.IsDir() {
					if validatePermittedFilePath(planCand, sess, origCwd, homeDir) == nil {
						out[rel] = planCand
						matchedPlan = true
						break
					}
				}
			}
		}
		if matchedPlan {
			continue
		}

		loadRunDirs()
		var bestScoped, bestAny string
		var bestScopedMod, bestAnyMod time.Time
		for _, rd := range runDirs {
			cand := filepath.Join(rd.path, rel)
			fi, serr := os.Stat(cand)
			if serr != nil || fi.IsDir() {
				continue
			}
			if validatePermittedFilePath(cand, sess, origCwd, homeDir) != nil {
				continue
			}
			if rd.repoMatch {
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
		if bestScoped != "" {
			out[rel] = bestScoped
		} else if bestAny != "" {
			out[rel] = bestAny
		}
	}
	return out
}

func isTranscriptPathDelim(b byte) bool {
	switch b {
	case '"', '\'', '`', '(', ')', '<', '>', '\n', '\r', '\t', ' ', ',', ';', '|', '[', ']', '{', '}':
		return true
	default:
		return false
	}
}

func scanTranscriptLineForSuffix(line, suffix, homeDir string, sess *Session, origCwd string, checked map[string]bool, maxChecks int) string {
	var lastValid string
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
		if len(checked) >= maxChecks {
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
	return lastValid
}

type transcriptRelTarget struct {
	rel    string
	suffix string
}

func scanTranscriptForRelPaths(ctx context.Context, transcriptPath string, rels []string, stopOnFirst bool, homeDir string, sess *Session, origCwd string) map[string]string {
	results := make(map[string]string)
	if len(rels) == 0 || (ctx != nil && ctx.Err() != nil) {
		return results
	}
	if onTranscriptFileScan != nil {
		onTranscriptFileScan(transcriptPath)
	}
	f, err := os.Open(transcriptPath)
	if err != nil {
		return results
	}
	defer f.Close()

	seeked := false
	if fi, serr := f.Stat(); serr == nil && fi.Size() > maxTranscriptScanBytes {
		if _, seekErr := f.Seek(fi.Size()-maxTranscriptScanBytes, io.SeekStart); seekErr == nil {
			seeked = true
		}
	}

	targets := make([]transcriptRelTarget, 0, len(rels))
	for _, rel := range rels {
		targets = append(targets, transcriptRelTarget{
			rel:    rel,
			suffix: "/" + filepath.ToSlash(rel),
		})
	}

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

	checked := make(map[string]bool)
	maxChecks := maxTranscriptStatChecks
	if len(targets) > 1 {
		maxChecks = maxTranscriptStatChecks * 4
	}
	lineNum := 0

	for {
		if lineNum&0xff == 0 && ctx != nil && ctx.Err() != nil {
			break
		}
		lineNum++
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
			if strings.IndexByte(line, '/') != -1 {
				for ti := 0; ti < len(targets); {
					t := targets[ti]
					if !strings.Contains(line, t.suffix) {
						ti++
						continue
					}
					foundValid := scanTranscriptLineForSuffix(line, t.suffix, homeDir, sess, origCwd, checked, maxChecks)
					if foundValid != "" {
						results[t.rel] = foundValid
						if stopOnFirst {
							targets[ti] = targets[len(targets)-1]
							targets = targets[:len(targets)-1]
							continue
						}
					}
					ti++
				}
				if stopOnFirst && len(targets) == 0 {
					break
				}
			}
		}
		if rerr != nil {
			break
		}
	}
	return results
}

func scanTranscriptForRelPath(transcriptPath, rel, homeDir string, sess *Session, origCwd string) string {
	return scanTranscriptForRelPaths(context.Background(), transcriptPath, []string{rel}, false, homeDir, sess, origCwd)[rel]
}

func sessionTranscriptCandidates(homeDir, accCfgDir string, sess *Session) []string {
	if sess == nil || (homeDir == "" && accCfgDir == "") {
		return nil
	}
	nativeID := sess.NativeID
	if nativeID == "" {
		nativeID = extractUUIDCandidate(sess.ID)
	}
	if nativeID == "" {
		return nil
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
	return dedupePaths(candidates)
}

func findPathInSessionTranscript(rel, homeDir, accCfgDir string, sess *Session, origCwd string) string {
	if !isSafeRelPath(rel) {
		return ""
	}
	for _, tp := range sessionTranscriptCandidates(homeDir, accCfgDir, sess) {
		if found := scanTranscriptForRelPath(tp, rel, homeDir, sess, origCwd); found != "" {
			return found
		}
	}
	return ""
}

func findPathsInSessionTranscriptBatch(ctx context.Context, rels []string, homeDir, accCfgDir string, sess *Session, origCwd string) map[string]string {
	out := make(map[string]string)
	if len(rels) == 0 || (ctx != nil && ctx.Err() != nil) {
		return out
	}

	var remaining []string
	seen := make(map[string]struct{}, len(rels))
	for _, rel := range rels {
		if !isSafeRelPath(rel) {
			continue
		}
		if _, dup := seen[rel]; dup {
			continue
		}
		seen[rel] = struct{}{}
		remaining = append(remaining, rel)
	}
	if len(remaining) == 0 {
		return out
	}

	for _, tp := range sessionTranscriptCandidates(homeDir, accCfgDir, sess) {
		if ctx != nil && ctx.Err() != nil || len(remaining) == 0 {
			break
		}
		found := scanTranscriptForRelPaths(ctx, tp, remaining, true, homeDir, sess, origCwd)
		if len(found) == 0 {
			continue
		}
		var nextRemaining []string
		for _, rel := range remaining {
			if p, ok := found[rel]; ok && p != "" {
				out[rel] = p
			} else {
				nextRemaining = append(nextRemaining, rel)
			}
		}
		remaining = nextRemaining
	}
	return out
}
