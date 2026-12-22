package claude

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"ackbar/internal/agent"
	"ackbar/internal/agentutil"
)

const (
	modelCatalogTTL            = 24 * time.Hour
	modelCatalogFailureBackoff = 30 * time.Second
	modelCatalogTimeout        = 2500 * time.Millisecond
	modelCatalogMaxOutputBytes = 2 * 1024 * 1024
	modelCatalogMaxEntries     = 128
	modelCatalogMaxLabelBytes  = 128
	initializeRequestPayload   = "{\"type\":\"control_request\",\"request_id\":\"ackbar_models\",\"request\":{\"subtype\":\"initialize\"}}\n"
)

type cachedModelEntry struct {
	size        int64
	modTimeNano int64
	modTime     time.Time
	model       string
}

type cachedModelCatalog struct {
	bin         string
	size        int64
	modTimeNano int64
	models      []agent.ModelSuggestion
	expiresAt   time.Time
	retryAfter  time.Time
}

type limitedBuffer struct {
	buf   bytes.Buffer
	limit int
}

func (w *limitedBuffer) Write(p []byte) (int, error) {
	rem := w.limit - w.buf.Len()
	if rem > 0 {
		if len(p) > rem {
			w.buf.Write(p[:rem])
		} else {
			w.buf.Write(p)
		}
	}
	return len(p), nil
}

var (
	claudeModelIDRegex = regexp.MustCompile(`(?i)^claude-(fable|opus|sonnet|haiku)-(\d{1,2})(?:-(\d{1,2}))?(?:-(high|medium|low|xhigh|max))?$`)

	modelCacheMu          sync.RWMutex
	modelCache            = make(map[string]cachedModelEntry)
	modelCatalogCacheMu   sync.Mutex
	modelCatalogRefreshMu sync.Mutex
	modelCatalogCache     cachedModelCatalog
)

func (*Plugin) DefaultModels() []agent.ModelSuggestion {
	return []agent.ModelSuggestion{
		{ID: "claude-fable-5-2", Label: "Claude Fable 5.2"},
		{ID: "claude-fable-5-1", Label: "Claude Fable 5.1"},
		{ID: "claude-opus-5-5", Label: "Claude Opus 5.5"},
		{ID: "claude-sonnet-5-5", Label: "Claude Sonnet 5.5"},
		{ID: "claude-haiku-5-5", Label: "Claude Haiku 5.5"},
		{ID: "claude-opus-4-6", Label: "Claude Opus 4.6"},
		{ID: "claude-sonnet-4-6", Label: "Claude Sonnet 4.6"},
		{ID: "claude-haiku-4-5", Label: "Claude Haiku 4.5"},
		{ID: "claude-3-7-sonnet-20250219", Label: "Claude 3.7 Sonnet"},
		{ID: "claude-3-5-sonnet-20241022", Label: "Claude 3.5 Sonnet"},
	}
}

func ParseInitializeModels(raw []byte) []agent.ModelSuggestion {
	var p Plugin
	// Split on newline rather than bufio.Scanner so large initialize payloads do not hit the 64 KiB token limit.
	for _, rawLine := range bytes.Split(raw, []byte("\n")) {
		line := bytes.TrimSpace(rawLine)
		if len(line) == 0 {
			continue
		}
		var env struct {
			Type     string `json:"type"`
			Response struct {
				Subtype  string `json:"subtype"`
				Response struct {
					Models []struct {
						Value         string `json:"value"`
						ResolvedModel string `json:"resolvedModel"`
						DisplayName   string `json:"displayName"`
						Description   string `json:"description"`
					} `json:"models"`
				} `json:"response"`
			} `json:"response"`
		}
		if json.Unmarshal(line, &env) != nil {
			continue
		}
		if env.Type != "control_response" || env.Response.Subtype != "success" || len(env.Response.Response.Models) == 0 {
			continue
		}
		var models []agent.ModelSuggestion
		seen := make(map[string]bool, len(env.Response.Response.Models))
		for _, entry := range env.Response.Response.Models {
			if strings.EqualFold(strings.TrimSpace(entry.Value), "default") {
				continue
			}
			id := p.NormalizeModelID(entry.ResolvedModel)
			if id == "" {
				id = p.NormalizeModelID(entry.Value)
			}
			if id == "" || !p.ValidateModelID(id) || seen[id] {
				continue
			}
			seen[id] = true
			models = append(models, agent.ModelSuggestion{
				ID:    id,
				Label: formatInitializeModelLabel(entry.Description, entry.DisplayName, id),
			})
			if len(models) >= modelCatalogMaxEntries {
				break
			}
		}
		if len(models) > 0 {
			return models
		}
	}
	return nil
}

func formatInitializeModelLabel(description, displayName, id string) string {
	desc := sanitizeModelLabel(description)
	if idx := strings.Index(desc, "·"); idx != -1 {
		if prefix := strings.TrimSpace(desc[:idx]); prefix != "" {
			return clampLabelBytes(ensureClaudePrefix(prefix), modelCatalogMaxLabelBytes)
		}
	}
	if disp := sanitizeModelLabel(displayName); disp != "" {
		return clampLabelBytes(ensureClaudePrefix(disp), modelCatalogMaxLabelBytes)
	}
	if formatted := formatClaudeModelID(id); formatted != "" {
		return clampLabelBytes(formatted, modelCatalogMaxLabelBytes)
	}
	return clampLabelBytes(sanitizeModelLabel(id), modelCatalogMaxLabelBytes)
}

func formatClaudeModelID(id string) string {
	m := claudeModelIDRegex.FindStringSubmatch(strings.TrimSpace(id))
	if m == nil {
		return ""
	}
	fam := strings.ToLower(m[1])
	family := strings.ToUpper(fam[:1]) + fam[1:]
	version := m[2]
	if m[3] != "" {
		version += "." + m[3]
	}
	effort := ""
	if m[4] != "" {
		e := strings.ToLower(m[4])
		if e == "xhigh" {
			effort = " (XHigh)"
		} else {
			effort = " (" + strings.ToUpper(e[:1]) + e[1:] + ")"
		}
	}
	return "Claude " + family + " " + version + effort
}

func sanitizeModelLabel(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if unicode.IsControl(r) {
			continue
		}
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}

func clampLabelBytes(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	end := maxBytes
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return strings.TrimSpace(s[:end])
}

func ensureClaudePrefix(label string) string {
	const prefix = "claude "
	if len(label) >= len(prefix) && strings.EqualFold(label[:len(prefix)], prefix) {
		return label
	}
	return "Claude " + label
}

func cloneModelSuggestions(models []agent.ModelSuggestion) []agent.ModelSuggestion {
	return append([]agent.ModelSuggestion(nil), models...)
}

func statBinary(bin string) (int64, int64, bool) {
	info, err := os.Stat(bin)
	if err != nil || info.IsDir() {
		return 0, 0, false
	}
	return info.Size(), info.ModTime().UnixNano(), true
}

func lookupModelCatalogCache(bin string, size, modTimeNano int64, now time.Time) ([]agent.ModelSuggestion, bool) {
	modelCatalogCacheMu.Lock()
	defer modelCatalogCacheMu.Unlock()
	if modelCatalogCache.bin != bin || modelCatalogCache.size != size || modelCatalogCache.modTimeNano != modTimeNano {
		return nil, false
	}
	if len(modelCatalogCache.models) > 0 && now.Before(modelCatalogCache.expiresAt) {
		return cloneModelSuggestions(modelCatalogCache.models), true
	}
	if len(modelCatalogCache.models) == 0 && now.Before(modelCatalogCache.retryAfter) {
		return nil, true
	}
	return nil, false
}

func filteredProbeEnv(environ []string) []string {
	filtered := make([]string, 0, len(environ))
	for _, kv := range environ {
		key, _, _ := strings.Cut(kv, "=")
		switch key {
		case "CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY":
			filtered = append(filtered, kv)
			continue
		}
		if strings.HasPrefix(key, "ACKBAR_") ||
			key == "TYPESAFE_API_KEY" ||
			key == "CLAUDECODE" ||
			strings.HasPrefix(key, "CLAUDE_CODE_") {
			continue
		}
		filtered = append(filtered, kv)
	}
	return filtered
}

func (p *Plugin) CollectModels(_ string) []agent.ModelSuggestion {
	bin, err := p.ResolveBinary()
	if err != nil || bin == "" {
		return p.DefaultModels()
	}
	size, modTimeNano, ok := statBinary(bin)
	if !ok {
		return p.DefaultModels()
	}

	if cached, hit := lookupModelCatalogCache(bin, size, modTimeNano, time.Now()); hit {
		if len(cached) > 0 {
			return cached
		}
		return p.DefaultModels()
	}

	modelCatalogRefreshMu.Lock()
	defer modelCatalogRefreshMu.Unlock()

	if cached, hit := lookupModelCatalogCache(bin, size, modTimeNano, time.Now()); hit {
		if len(cached) > 0 {
			return cached
		}
		return p.DefaultModels()
	}

	ctx, cancel := context.WithTimeout(context.Background(), modelCatalogTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose", "--no-session-persistence", "--bare")
	cmd.Env = filteredProbeEnv(os.Environ())
	cmd.Stdin = strings.NewReader(initializeRequestPayload)
	out := &limitedBuffer{limit: modelCatalogMaxOutputBytes}
	cmd.Stdout = out
	cmd.WaitDelay = 250 * time.Millisecond
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process != nil && cmd.Process.Pid > 0 {
			return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
		return nil
	}
	if cmdErr := cmd.Run(); cmdErr == nil && out.buf.Len() > 0 {
		if parsed := ParseInitializeModels(out.buf.Bytes()); len(parsed) > 0 {
			modelCatalogCacheMu.Lock()
			modelCatalogCache = cachedModelCatalog{
				bin:         bin,
				size:        size,
				modTimeNano: modTimeNano,
				models:      cloneModelSuggestions(parsed),
				expiresAt:   time.Now().Add(modelCatalogTTL),
			}
			modelCatalogCacheMu.Unlock()
			return parsed
		}
	}

	modelCatalogCacheMu.Lock()
	modelCatalogCache = cachedModelCatalog{
		bin:         bin,
		size:        size,
		modTimeNano: modTimeNano,
		retryAfter:  time.Now().Add(modelCatalogFailureBackoff),
	}
	modelCatalogCacheMu.Unlock()
	return p.DefaultModels()
}

func (*Plugin) ValidateModelID(model string) bool {
	return model != "" && len(model) <= 128 && !strings.HasPrefix(model, "-") && !strings.ContainsAny(model, "\x00\r\n \t")
}

func (*Plugin) NormalizeModelID(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || strings.EqualFold(s, "default") || strings.EqualFold(s, "synthetic") || strings.HasPrefix(s, "<") {
		return ""
	}
	if idx := strings.Index(s, "["); idx != -1 {
		s = strings.TrimSpace(s[:idx])
	}
	return s
}

func (p *Plugin) ResolveArtifactModel(homeDir, accConfigDir, cwd, nativeID string) (string, time.Time) {
	if !agentutil.IsUUID(nativeID) {
		return "", time.Time{}
	}
	home := effectiveHome(homeDir)
	encodedCwd := encodeProjectDir(cwd)
	var candidates []string
	if accConfigDir != "" {
		accDir := agentutil.ExpandTildeWithHome(accConfigDir, home)
		candidates = append(candidates, filepath.Join(accDir, "projects", encodedCwd, nativeID+".jsonl"))
	}
	if home != "" {
		candidates = append(candidates, filepath.Join(home, ".claude", "projects", encodedCwd, nativeID+".jsonl"))
	}
	if matched := FindTranscriptPath(home, cwd, nativeID); matched != "" {
		candidates = append(candidates, matched)
	}
	for _, cand := range candidates {
		if !isRegularFile(cand) {
			continue
		}
		model, modTime, err := readCachedModel(cand, func(f *os.File) (string, error) {
			return p.parseTranscriptTailModel(f)
		})
		if err == nil && model != "" {
			return model, modTime
		}
	}
	return "", time.Time{}
}

func (p *Plugin) ResolveConfiguredModel(homeDir string, acct *agent.AgentAccount) string {
	return p.ResolveWorkspaceModel(homeDir, "", acct)
}

func isClaudeModelAlias(m string) bool {
	switch strings.ToLower(strings.TrimSpace(m)) {
	case "default", "opus", "sonnet", "haiku", "fable":
		return true
	}
	return false
}

func (p *Plugin) ResolveModelAlias(homeDir, cwd string, acct *agent.AgentAccount, model string) string {
	norm := p.NormalizeModelID(model)
	if norm == "" || !isClaudeModelAlias(norm) {
		return norm
	}
	res := p.probe(homeDir, cwd, acct, "")
	if resolved := res.Aliases[strings.ToLower(norm)]; resolved != "" {
		return resolved
	}
	return norm
}

func (p *Plugin) ResolveWorkspaceModel(homeDir, cwd string, acct *agent.AgentAccount) string {
	m := p.readRawSettingsModel(homeDir, cwd, acct)
	if m == "" || isClaudeModelAlias(m) {
		res := p.probe(homeDir, cwd, acct, "")
		if m != "" {
			if resolved := res.Aliases[strings.ToLower(m)]; resolved != "" {
				return resolved
			}
			return m
		}
		if res.AppliedModel != "" {
			return res.AppliedModel
		}
		if def := res.Aliases["default"]; def != "" {
			return def
		}
		return ""
	}
	return m
}

func (p *Plugin) readRawSettingsModel(homeDir, cwd string, acct *agent.AgentAccount) string {
	home := effectiveHome(homeDir)
	if cwd != "" {
		if m := p.readSettingsModel(filepath.Join(cwd, ".claude", "settings.local.json")); m != "" {
			return m
		}
		if m := p.readSettingsModel(filepath.Join(cwd, ".claude", "settings.json")); m != "" {
			return m
		}
	}
	if acct != nil && acct.Env != nil && acct.Env["ANTHROPIC_MODEL"] != "" {
		if norm := p.NormalizeModelID(acct.Env["ANTHROPIC_MODEL"]); norm != "" {
			return norm
		}
	}
	if acct != nil && acct.ConfigDir != "" {
		accDir := agentutil.ExpandTildeWithHome(acct.ConfigDir, home)
		if m := p.readSettingsModel(filepath.Join(accDir, "settings.json")); m != "" {
			return m
		}
	}
	if cfgEnv := os.Getenv("CLAUDE_CONFIG_DIR"); cfgEnv != "" {
		if m := p.readSettingsModel(filepath.Join(cfgEnv, "settings.json")); m != "" {
			return m
		}
	}
	if home != "" {
		if m := p.readSettingsModel(filepath.Join(home, ".claude", "settings.json")); m != "" {
			return m
		}
	}
	return ""
}

func (p *Plugin) readSettingsModel(filePath string) string {
	model, _, err := readCachedModel(filePath, func(f *os.File) (string, error) {
		var raw map[string]interface{}
		if err := json.NewDecoder(io.LimitReader(f, 256*1024)).Decode(&raw); err != nil {
			return "", err
		}
		if m, ok := raw["model"].(string); ok {
			if norm := p.NormalizeModelID(m); norm != "" {
				return norm, nil
			}
		}
		if envMap, ok := raw["env"].(map[string]interface{}); ok {
			if m, ok := envMap["ANTHROPIC_MODEL"].(string); ok {
				if norm := p.NormalizeModelID(m); norm != "" {
					return norm, nil
				}
			}
		}
		return "", nil
	})
	if err == nil {
		return model
	}
	return ""
}

func (p *Plugin) parseTranscriptTailModel(f *os.File) (string, error) {
	st, err := f.Stat()
	if err != nil {
		return "", err
	}
	size := st.Size()
	offset := size - 64*1024
	if offset < 0 {
		offset = 0
	}
	buf := make([]byte, size-offset)
	if _, err := f.ReadAt(buf, offset); err != nil && err != io.EOF {
		return "", err
	}
	lines := bytes.Split(buf, []byte("\n"))
	for i := len(lines) - 1; i >= 0; i-- {
		line := bytes.TrimSpace(lines[i])
		if len(line) == 0 {
			continue
		}
		var raw map[string]interface{}
		if json.Unmarshal(line, &raw) != nil {
			continue
		}
		if raw["type"] == "assistant" {
			if msg, ok := raw["message"].(map[string]interface{}); ok {
				if m, ok := msg["model"].(string); ok {
					if norm := p.NormalizeModelID(m); norm != "" {
						return norm, nil
					}
				}
			}
		}
	}
	return "", nil
}

func readCachedModel(filePath string, parser func(f *os.File) (string, error)) (string, time.Time, error) {
	stat, err := os.Stat(filePath)
	if err != nil {
		return "", time.Time{}, err
	}
	if !stat.Mode().IsRegular() {
		return "", time.Time{}, os.ErrInvalid
	}
	modelCacheMu.RLock()
	entry, exists := modelCache[filePath]
	modelCacheMu.RUnlock()
	if exists && entry.size == stat.Size() && entry.modTimeNano == stat.ModTime().UnixNano() {
		return entry.model, entry.modTime, nil
	}

	f, err := openRegularFileNonBlocking(filePath)
	if err != nil {
		return "", time.Time{}, err
	}
	defer f.Close()

	model, pErr := parser(f)
	if pErr != nil {
		return "", stat.ModTime(), pErr
	}
	modelCacheMu.Lock()
	modelCache[filePath] = cachedModelEntry{
		size: stat.Size(), modTimeNano: stat.ModTime().UnixNano(), modTime: stat.ModTime(), model: model,
	}
	modelCacheMu.Unlock()
	return model, stat.ModTime(), nil
}
