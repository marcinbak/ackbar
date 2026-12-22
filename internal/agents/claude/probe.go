package claude

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"ackbar/internal/agent"
	"ackbar/internal/agentutil"
)

const (
	probeTTL            = 5 * time.Minute
	probeFailureBackoff = 30 * time.Second
	probeTimeout        = 4 * time.Second
	probeMaxScanBytes   = 4 * 1024 * 1024
	probeControlInput   = "{\"type\":\"control_request\",\"request_id\":\"r1\",\"request\":{\"subtype\":\"initialize\"}}\n{\"type\":\"control_request\",\"request_id\":\"r2\",\"request\":{\"subtype\":\"get_settings\"}}\n"
)

type probeRequest struct {
	bin           string
	homeDir       string
	cwd           string
	effectiveCwd  string
	configDir     string
	acctEnv       map[string]string
	modelOverride string
}

type probeResult struct {
	Aliases       map[string]string
	Models        []agent.ModelSuggestion
	AppliedModel  string
	AppliedEffort string
}

type probeCacheKey struct {
	bin                 string
	configDir           string
	envModel            string
	envEffort           string
	effectiveCwd        string
	modelOverride       string
	settingsFingerprint string
}

type probeCacheEntry struct {
	result    probeResult
	expiresAt time.Time
}

type probeInFlight struct {
	done   chan struct{}
	result probeResult
}

var (
	runClaudeProbe = execClaudeCLIProbe

	probeMu       sync.Mutex
	probeCache    = make(map[probeCacheKey]probeCacheEntry)
	probeInflight = make(map[probeCacheKey]*probeInFlight)
)

func (p *Plugin) WarmProbe(homeDir string, acct *agent.AgentAccount) {
	p.probe(homeDir, "", acct, "")
}

func (p *Plugin) probe(homeDir, cwd string, acct *agent.AgentAccount, modelOverride string) probeResult {
	if modelOverride != "" && !p.ValidateModelID(modelOverride) {
		return probeResult{}
	}
	bin, err := p.ResolveBinary()
	if err != nil || bin == "" {
		return probeResult{}
	}
	home := effectiveHome(homeDir)
	var configDir string
	var acctEnv map[string]string
	if acct != nil {
		if acct.ConfigDir != "" {
			configDir = agentutil.ExpandTildeWithHome(acct.ConfigDir, home)
		}
		acctEnv = acct.Env
	}
	effectiveCwd := resolveEffectiveProbeCwd(cwd)
	keyConfigDir := configDir
	if keyConfigDir == "" {
		keyConfigDir = os.Getenv("CLAUDE_CONFIG_DIR")
	}
	envModel := acctEnv["ANTHROPIC_MODEL"]
	if envModel == "" {
		envModel = os.Getenv("ANTHROPIC_MODEL")
	}
	envEffort := acctEnv["CLAUDE_CODE_EFFORT_LEVEL"]
	if envEffort == "" {
		envEffort = os.Getenv("CLAUDE_CODE_EFFORT_LEVEL")
	}
	key := probeCacheKey{
		bin:                 bin,
		configDir:           keyConfigDir,
		envModel:            envModel,
		envEffort:           envEffort,
		effectiveCwd:        effectiveCwd,
		modelOverride:       modelOverride,
		settingsFingerprint: computeProbeSettingsFingerprint(effectiveCwd, configDir, home),
	}

	now := time.Now()
	probeMu.Lock()
	if entry, ok := probeCache[key]; ok && now.Before(entry.expiresAt) {
		res := cloneProbeResult(entry.result)
		probeMu.Unlock()
		return res
	}
	if flight, ok := probeInflight[key]; ok {
		probeMu.Unlock()
		<-flight.done
		return cloneProbeResult(flight.result)
	}
	flight := &probeInFlight{done: make(chan struct{})}
	probeInflight[key] = flight
	probeMu.Unlock()

	var (
		res    probeResult
		runErr error
	)
	defer func() {
		probeMu.Lock()
		if hasProbeResult(res) {
			probeCache[key] = probeCacheEntry{
				result:    cloneProbeResult(res),
				expiresAt: time.Now().Add(probeTTL),
			}
		} else if runErr != nil {
			probeCache[key] = probeCacheEntry{
				result:    probeResult{},
				expiresAt: time.Now().Add(probeFailureBackoff),
			}
		}
		flight.result = cloneProbeResult(res)
		delete(probeInflight, key)
		close(flight.done)
		probeMu.Unlock()
	}()

	req := probeRequest{
		bin:           bin,
		homeDir:       homeDir,
		cwd:           cwd,
		effectiveCwd:  effectiveCwd,
		configDir:     configDir,
		acctEnv:       cloneEnvMap(acctEnv),
		modelOverride: modelOverride,
	}
	ctx, cancel := context.WithTimeout(context.Background(), probeTimeout)
	defer cancel()
	res, runErr = runClaudeProbe(ctx, req)
	return cloneProbeResult(res)
}

func resolveEffectiveProbeCwd(cwd string) string {
	if cwd == "" {
		return ""
	}
	if hasRegularFile(filepath.Join(cwd, ".claude", "settings.json")) ||
		hasRegularFile(filepath.Join(cwd, ".claude", "settings.local.json")) {
		return cwd
	}
	return ""
}

func hasRegularFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

func computeProbeSettingsFingerprint(effectiveCwd, configDir, home string) string {
	type slot struct {
		name string
		path string
	}
	var slots []slot
	if effectiveCwd != "" {
		slots = append(slots,
			slot{name: "cwd-local", path: filepath.Join(effectiveCwd, ".claude", "settings.local.json")},
			slot{name: "cwd", path: filepath.Join(effectiveCwd, ".claude", "settings.json")},
		)
	}
	if configDir != "" {
		slots = append(slots, slot{name: "acct", path: filepath.Join(configDir, "settings.json")})
	}
	if envCfg := os.Getenv("CLAUDE_CONFIG_DIR"); envCfg != "" {
		slots = append(slots, slot{name: "env-cfg", path: filepath.Join(envCfg, "settings.json")})
	}
	if home != "" {
		slots = append(slots, slot{name: "home", path: filepath.Join(home, ".claude", "settings.json")})
	}
	parts := make([]string, len(slots))
	for i, s := range slots {
		info, err := os.Stat(s.path)
		if err != nil || !info.Mode().IsRegular() {
			parts[i] = s.name + ":missing"
			continue
		}
		parts[i] = fmt.Sprintf("%s:%d:%d", s.name, info.Size(), info.ModTime().UnixNano())
	}
	return strings.Join(parts, "|")
}

func execClaudeCLIProbe(ctx context.Context, req probeRequest) (probeResult, error) {
	if testing.Testing() {
		return probeResult{}, nil
	}
	args := []string{
		"-p",
		"--input-format", "stream-json",
		"--output-format", "stream-json",
		"--verbose",
		"--no-session-persistence",
		"--strict-mcp-config",
		"--mcp-config", `{"mcpServers":{}}`,
		"--settings", `{"disableAllHooks":true}`,
	}
	if req.modelOverride != "" {
		args = append(args, "--model", req.modelOverride)
	}

	probeCtx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()

	cmd := exec.CommandContext(probeCtx, req.bin, args...)
	if req.effectiveCwd != "" && agentutil.DirExists(req.effectiveCwd) {
		cmd.Dir = req.effectiveCwd
	}
	cmd.Env = buildProbeEnv(req)
	cmd.Stdin = strings.NewReader(probeControlInput)
	cmd.WaitDelay = 250 * time.Millisecond
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process != nil && cmd.Process.Pid > 0 {
			return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
		return nil
	}

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return probeResult{}, err
	}
	if err := cmd.Start(); err != nil {
		return probeResult{}, err
	}

	res := parseProbeOutput(stdout, cancel)
	waitErr := cmd.Wait()
	if hasProbeResult(res) {
		return res, nil
	}
	return probeResult{}, waitErr
}

func parseProbeOutput(r io.Reader, onComplete context.CancelFunc) probeResult {
	var (
		p      Plugin
		res    probeResult
		gotR1  bool
		gotR2  bool
		seenID = make(map[string]bool)
	)
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64*1024), probeMaxScanBytes)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var env struct {
			Type      string `json:"type"`
			RequestID string `json:"request_id"`
			Response  struct {
				Subtype   string `json:"subtype"`
				RequestID string `json:"request_id"`
				Response  struct {
					Models []struct {
						Value         string `json:"value"`
						ResolvedModel string `json:"resolvedModel"`
						DisplayName   string `json:"displayName"`
					} `json:"models"`
					Applied struct {
						Model  string `json:"model"`
						Effort string `json:"effort"`
					} `json:"applied"`
				} `json:"response"`
			} `json:"response"`
		}
		if json.Unmarshal([]byte(line), &env) != nil {
			continue
		}
		if env.Type != "control_response" || env.Response.Subtype != "success" {
			continue
		}
		reqID := env.RequestID
		if reqID == "" {
			reqID = env.Response.RequestID
		}
		switch reqID {
		case "r1":
			gotR1 = true
			for _, entry := range env.Response.Response.Models {
				val := strings.TrimSpace(entry.Value)
				normID := p.NormalizeModelID(entry.ResolvedModel)
				if val != "" && normID != "" {
					if res.Aliases == nil {
						res.Aliases = make(map[string]string)
					}
					res.Aliases[strings.ToLower(val)] = normID
				}
				if strings.EqualFold(val, "default") || normID == "" || !p.ValidateModelID(normID) || seenID[normID] {
					continue
				}
				if len(res.Models) >= modelCatalogMaxEntries {
					continue
				}
				seenID[normID] = true
				label := normID
				if disp := sanitizeModelLabel(entry.DisplayName); disp != "" {
					label = clampLabelBytes(ensureClaudePrefix(disp), modelCatalogMaxLabelBytes)
				}
				res.Models = append(res.Models, agent.ModelSuggestion{
					ID:    normID,
					Label: label,
				})
			}
		case "r2":
			gotR2 = true
			res.AppliedModel = p.NormalizeModelID(env.Response.Response.Applied.Model)
			res.AppliedEffort = agent.NormalizeEffort(env.Response.Response.Applied.Effort)
		}
		if gotR1 && gotR2 && onComplete != nil {
			onComplete()
			break
		}
	}
	return res
}

func buildProbeEnv(req probeRequest) []string {
	environ := os.Environ()
	out := make([]string, 0, len(environ)+len(req.acctEnv)+2)
	for _, kv := range environ {
		key, _, _ := strings.Cut(kv, "=")
		// Strip Ackbar secrets and parent-session markers while preserving CLAUDE_CODE_EFFORT_LEVEL and cloud flags.
		if strings.HasPrefix(key, "ACKBAR_") ||
			key == "TYPESAFE_API_KEY" ||
			key == "CLAUDECODE" ||
			key == "CLAUDE_CODE_ENTRYPOINT" ||
			key == "CLAUDE_CODE_CHILD_SESSION" ||
			key == "CLAUDE_CODE_SESSION_ATTENDED" ||
			key == "CLAUDE_CODE_SESSION_ID" ||
			key == "CLAUDE_CODE_LAUNCHED_BY_SESSION_IDS" {
			continue
		}
		out = append(out, kv)
	}
	if req.homeDir != "" {
		out = upsertEnvVar(out, "HOME", req.homeDir)
	}
	if req.configDir != "" {
		out = upsertEnvVar(out, "CLAUDE_CONFIG_DIR", req.configDir)
	}
	if len(req.acctEnv) > 0 {
		keys := make([]string, 0, len(req.acctEnv))
		for k := range req.acctEnv {
			if k == "" || strings.ContainsAny(k, "=\x00") {
				continue
			}
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			out = upsertEnvVar(out, k, req.acctEnv[k])
		}
	}
	return out
}

func upsertEnvVar(env []string, key, val string) []string {
	prefix := key + "="
	entry := prefix + val
	for i, kv := range env {
		if strings.HasPrefix(kv, prefix) {
			env[i] = entry
			return env
		}
	}
	return append(env, entry)
}

func hasProbeResult(res probeResult) bool {
	return len(res.Aliases) > 0 || len(res.Models) > 0 || res.AppliedModel != "" || res.AppliedEffort != ""
}

func cloneProbeResult(res probeResult) probeResult {
	out := probeResult{
		AppliedModel:  res.AppliedModel,
		AppliedEffort: res.AppliedEffort,
	}
	if len(res.Aliases) > 0 {
		out.Aliases = make(map[string]string, len(res.Aliases))
		for k, v := range res.Aliases {
			out.Aliases[k] = v
		}
	}
	if len(res.Models) > 0 {
		out.Models = cloneModelSuggestions(res.Models)
	}
	return out
}

func cloneEnvMap(src map[string]string) map[string]string {
	if len(src) == 0 {
		return nil
	}
	dst := make(map[string]string, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}
