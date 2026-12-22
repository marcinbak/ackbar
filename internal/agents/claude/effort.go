package claude

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"ackbar/internal/agent"
	"ackbar/internal/agentutil"
)

type cachedEffortEntry struct {
	size        int64
	modTimeNano int64
	modTime     time.Time
	effort      string
}

type parsedEffortSettings struct {
	effortLevel  string
	envEffort    string
	modelEfforts map[string]string
}

type cachedEffortSettingsEntry struct {
	size        int64
	modTimeNano int64
	settings    parsedEffortSettings
}

var (
	effortCacheMu         sync.RWMutex
	effortArtifactCache   = make(map[string]cachedEffortEntry)
	effortSettingsCacheMu sync.RWMutex
	effortSettingsCache   = make(map[string]cachedEffortSettingsEntry)
)

func (p *Plugin) ResolveArtifactEffort(homeDir, accConfigDir, cwd, nativeID string) (string, time.Time) {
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
		effort, modTime, err := readCachedEffort(cand, p.parseTranscriptTailEffort)
		if err == nil && effort != "" {
			return effort, modTime
		}
	}
	return "", time.Time{}
}

func (p *Plugin) ResolveWorkspaceEffort(homeDir, cwd string, acct *agent.AgentAccount, resolvedModel string) string {
	if e := readRawSettingsEffort(homeDir, cwd, acct, resolvedModel); e != "" {
		return e
	}
	res := p.probe(homeDir, acct, "")
	if resolvedModel == "" || res.AppliedModel == "" || strings.EqualFold(res.AppliedModel, resolvedModel) {
		return res.AppliedEffort
	}
	return p.probe(homeDir, acct, resolvedModel).AppliedEffort
}

func readRawSettingsEffort(homeDir, cwd string, acct *agent.AgentAccount, resolvedModel string) string {
	home := effectiveHome(homeDir)
	if cwd != "" {
		if e := readSettingsEffort(filepath.Join(cwd, ".claude", "settings.local.json"), resolvedModel); e != "" {
			return e
		}
		if e := readSettingsEffort(filepath.Join(cwd, ".claude", "settings.json"), resolvedModel); e != "" {
			return e
		}
	}
	if acct != nil && acct.Env != nil && acct.Env["CLAUDE_CODE_EFFORT_LEVEL"] != "" {
		if norm := agent.NormalizeEffort(acct.Env["CLAUDE_CODE_EFFORT_LEVEL"]); norm != "" {
			return norm
		}
	}
	if acct != nil && acct.ConfigDir != "" {
		accDir := agentutil.ExpandTildeWithHome(acct.ConfigDir, home)
		if e := readSettingsEffort(filepath.Join(accDir, "settings.json"), resolvedModel); e != "" {
			return e
		}
	}
	if cfgEnv := os.Getenv("CLAUDE_CONFIG_DIR"); cfgEnv != "" {
		if e := readSettingsEffort(filepath.Join(cfgEnv, "settings.json"), resolvedModel); e != "" {
			return e
		}
	}
	if home != "" {
		if e := readSettingsEffort(filepath.Join(home, ".claude", "settings.json"), resolvedModel); e != "" {
			return e
		}
	}
	if envEffort := os.Getenv("CLAUDE_CODE_EFFORT_LEVEL"); envEffort != "" {
		if norm := agent.NormalizeEffort(envEffort); norm != "" {
			return norm
		}
	}
	return ""
}

func (p *Plugin) parseTranscriptTailEffort(f *os.File) (string, error) {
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
		switch raw["type"] {
		case "assistant":
			if e, ok := raw["effort"].(string); ok {
				if norm := agent.NormalizeEffort(e); norm != "" {
					return norm, nil
				}
			}
			if e, ok := raw["perTurnEffort"].(string); ok {
				if norm := agent.NormalizeEffort(e); norm != "" {
					return norm, nil
				}
			}
		case "api-request":
			if params, ok := raw["params"].(map[string]interface{}); ok {
				if outCfg, ok := params["output_config"].(map[string]interface{}); ok {
					if e, ok := outCfg["effort"].(string); ok {
						if norm := agent.NormalizeEffort(e); norm != "" {
							return norm, nil
						}
					}
				}
			}
		}
	}
	return "", nil
}

func readCachedEffort(filePath string, parser func(f *os.File) (string, error)) (string, time.Time, error) {
	stat, err := os.Stat(filePath)
	if err != nil {
		return "", time.Time{}, err
	}
	if !stat.Mode().IsRegular() {
		return "", time.Time{}, os.ErrInvalid
	}
	effortCacheMu.RLock()
	entry, exists := effortArtifactCache[filePath]
	effortCacheMu.RUnlock()
	if exists && entry.size == stat.Size() && entry.modTimeNano == stat.ModTime().UnixNano() {
		return entry.effort, entry.modTime, nil
	}

	f, err := openRegularFileNonBlocking(filePath)
	if err != nil {
		return "", time.Time{}, err
	}
	defer f.Close()

	effort, pErr := parser(f)
	if pErr != nil {
		return "", stat.ModTime(), pErr
	}
	effortCacheMu.Lock()
	effortArtifactCache[filePath] = cachedEffortEntry{
		size:        stat.Size(),
		modTimeNano: stat.ModTime().UnixNano(),
		modTime:     stat.ModTime(),
		effort:      effort,
	}
	effortCacheMu.Unlock()
	return effort, stat.ModTime(), nil
}

func readSettingsEffort(filePath, resolvedModel string) string {
	settings, err := readCachedEffortSettings(filePath)
	if err != nil {
		return ""
	}
	if resolvedModel != "" && len(settings.modelEfforts) > 0 {
		if e := settings.modelEfforts[resolvedModel]; e != "" {
			return e
		}
	}
	if settings.effortLevel != "" {
		return settings.effortLevel
	}
	return settings.envEffort
}

func readCachedEffortSettings(filePath string) (parsedEffortSettings, error) {
	stat, err := os.Stat(filePath)
	if err != nil {
		return parsedEffortSettings{}, err
	}
	if !stat.Mode().IsRegular() {
		return parsedEffortSettings{}, os.ErrInvalid
	}
	effortSettingsCacheMu.RLock()
	entry, exists := effortSettingsCache[filePath]
	effortSettingsCacheMu.RUnlock()
	if exists && entry.size == stat.Size() && entry.modTimeNano == stat.ModTime().UnixNano() {
		return entry.settings, nil
	}

	f, err := openRegularFileNonBlocking(filePath)
	if err != nil {
		return parsedEffortSettings{}, err
	}
	defer f.Close()

	var raw map[string]interface{}
	if err := json.NewDecoder(io.LimitReader(f, 256*1024)).Decode(&raw); err != nil {
		return parsedEffortSettings{}, err
	}

	var parsed parsedEffortSettings
	if ms, ok := raw["modelSettings"].(map[string]interface{}); ok {
		for modelKey, val := range ms {
			if cfg, ok := val.(map[string]interface{}); ok {
				if e, ok := cfg["effortLevel"].(string); ok {
					if norm := agent.NormalizeEffort(e); norm != "" {
						if parsed.modelEfforts == nil {
							parsed.modelEfforts = make(map[string]string)
						}
						parsed.modelEfforts[modelKey] = norm
					}
				}
			}
		}
	}
	if e, ok := raw["effortLevel"].(string); ok {
		parsed.effortLevel = agent.NormalizeEffort(e)
	}
	if envMap, ok := raw["env"].(map[string]interface{}); ok {
		if e, ok := envMap["CLAUDE_CODE_EFFORT_LEVEL"].(string); ok {
			parsed.envEffort = agent.NormalizeEffort(e)
		}
	}

	effortSettingsCacheMu.Lock()
	effortSettingsCache[filePath] = cachedEffortSettingsEntry{
		size:        stat.Size(),
		modTimeNano: stat.ModTime().UnixNano(),
		settings:    parsed,
	}
	effortSettingsCacheMu.Unlock()
	return parsed, nil
}
