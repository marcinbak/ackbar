package claude

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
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
	probeTTL             = 5 * time.Minute
	probeFailureBackoff  = 30 * time.Second
	probeTimeout         = 4 * time.Second
	probeMaxScanBytes    = 4 * 1024 * 1024
	maxProbeCacheEntries = 64
	probeControlInput    = "{\"type\":\"control_request\",\"request_id\":\"r1\",\"request\":{\"subtype\":\"initialize\"}}\n{\"type\":\"control_request\",\"request_id\":\"r2\",\"request\":{\"subtype\":\"get_settings\"}}\n"
)

var (
	errEmptyProbeResult = errors.New("claude probe returned empty result")

	allowedProbeClaudeCodeEnv = map[string]bool{
		"CLAUDE_CODE_EFFORT_LEVEL":                 true,
		"CLAUDE_CODE_USE_BEDROCK":                  true,
		"CLAUDE_CODE_USE_VERTEX":                   true,
		"CLAUDE_CODE_USE_FOUNDRY":                  true,
		"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC": true,
	}

	allowedProbeAcctEnv = map[string]bool{
		"CLAUDE_CONFIG_DIR":                        true,
		"ANTHROPIC_MODEL":                          true,
		"ANTHROPIC_DEFAULT_OPUS_MODEL":             true,
		"ANTHROPIC_DEFAULT_SONNET_MODEL":           true,
		"ANTHROPIC_DEFAULT_HAIKU_MODEL":            true,
		"ANTHROPIC_SMALL_FAST_MODEL":               true,
		"CLAUDE_CODE_EFFORT_LEVEL":                 true,
		"CLAUDE_CODE_USE_BEDROCK":                  true,
		"CLAUDE_CODE_USE_VERTEX":                   true,
		"CLAUDE_CODE_USE_FOUNDRY":                  true,
		"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC": true,
	}
)

type probeRequest struct {
	bin                  string
	homeDir              string
	configDir            string
	hasConfigDirOverride bool
	acctEnv              map[string]string
	modelOverride        string
}

type probeResult struct {
	Aliases       map[string]string
	Models        []agent.ModelSuggestion
	AppliedModel  string
	AppliedEffort string
}

type probeCacheKey struct {
	bin           string
	home          string
	configDir     string
	envModel      string
	envEffort     string
	acctEnvDigest string
	modelOverride string
}

type probeCacheEntry struct {
	result              probeResult
	settingsFingerprint string
	expiresAt           time.Time
}

type probeInFlight struct {
	done   chan struct{}
	result probeResult
}

var (
	runClaudeProbe = execClaudeCLIProbe
	probeSem       = make(chan struct{}, 2)

	probeMu       sync.Mutex
	probeCache    = make(map[probeCacheKey]probeCacheEntry)
	probeInflight = make(map[probeCacheKey]*probeInFlight)
)

func (p *Plugin) WarmProbe(homeDir string, acct *agent.AgentAccount) {
	p.probe(homeDir, acct, "")
}

func (p *Plugin) probe(homeDir string, acct *agent.AgentAccount, modelOverride string) probeResult {
	if modelOverride != "" && !p.ValidateModelID(modelOverride) {
		return probeResult{}
	}
	bin, err := p.ResolveBinary()
	if err != nil || bin == "" {
		return probeResult{}
	}
	home := effectiveHome(homeDir)
	filteredAcctEnv := filterProbeAcctEnv(acct)
	configDir, hasConfigDirOverride := resolveProbeConfigDir(acct, filteredAcctEnv, home)
	envModel := os.Getenv("ANTHROPIC_MODEL")
	if v, ok := filteredAcctEnv["ANTHROPIC_MODEL"]; ok {
		envModel = v
	}
	envEffort := os.Getenv("CLAUDE_CODE_EFFORT_LEVEL")
	if v, ok := filteredAcctEnv["CLAUDE_CODE_EFFORT_LEVEL"]; ok {
		envEffort = v
	}
	fingerprint := computeProbeSettingsFingerprint(configDir, home)
	key := probeCacheKey{
		bin:           bin,
		home:          home,
		configDir:     configDir,
		envModel:      envModel,
		envEffort:     envEffort,
		acctEnvDigest: computeAcctEnvDigest(filteredAcctEnv),
		modelOverride: modelOverride,
	}

	now := time.Now()
	probeMu.Lock()
	if entry, ok := probeCache[key]; ok && now.Before(entry.expiresAt) && entry.settingsFingerprint == fingerprint {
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
			storeProbeCacheEntry(key, probeCacheEntry{
				result:              cloneProbeResult(res),
				settingsFingerprint: fingerprint,
				expiresAt:           time.Now().Add(probeTTL),
			})
		} else if runErr != nil || !testing.Testing() {
			storeProbeCacheEntry(key, probeCacheEntry{
				result:              probeResult{},
				settingsFingerprint: fingerprint,
				expiresAt:           time.Now().Add(probeFailureBackoff),
			})
		}
		flight.result = cloneProbeResult(res)
		delete(probeInflight, key)
		close(flight.done)
		probeMu.Unlock()
	}()

	req := probeRequest{
		bin:                  bin,
		homeDir:              homeDir,
		configDir:            configDir,
		hasConfigDirOverride: hasConfigDirOverride,
		acctEnv:              filteredAcctEnv,
		modelOverride:        modelOverride,
	}
	ctx, cancel := context.WithTimeout(context.Background(), probeTimeout)
	defer cancel()
	select {
	case probeSem <- struct{}{}:
		defer func() { <-probeSem }()
	case <-ctx.Done():
		runErr = ctx.Err()
		return probeResult{}
	}
	res, runErr = runClaudeProbe(ctx, req)
	return cloneProbeResult(res)
}

func storeProbeCacheEntry(key probeCacheKey, entry probeCacheEntry) {
	now := time.Now()
	for k, e := range probeCache {
		if !now.Before(e.expiresAt) {
			delete(probeCache, k)
		}
	}
	if _, exists := probeCache[key]; !exists && len(probeCache) >= maxProbeCacheEntries {
		var (
			evictKey probeCacheKey
			earliest time.Time
			hasEvict bool
		)
		for k, e := range probeCache {
			if !hasEvict || e.expiresAt.Before(earliest) {
				evictKey = k
				earliest = e.expiresAt
				hasEvict = true
			}
		}
		if hasEvict {
			delete(probeCache, evictKey)
		}
	}
	probeCache[key] = entry
}

func filterProbeAcctEnv(acct *agent.AgentAccount) map[string]string {
	if acct == nil || len(acct.Env) == 0 {
		return nil
	}
	var out map[string]string
	for k, v := range acct.Env {
		if !allowedProbeAcctEnv[k] {
			continue
		}
		if out == nil {
			out = make(map[string]string)
		}
		out[k] = v
	}
	return out
}

func resolveProbeConfigDir(acct *agent.AgentAccount, filteredAcctEnv map[string]string, home string) (string, bool) {
	if v, ok := filteredAcctEnv["CLAUDE_CONFIG_DIR"]; ok {
		if strings.TrimSpace(v) != "" {
			return agentutil.ExpandTildeWithHome(v, home), true
		}
		return "", true
	}
	if acct != nil && acct.ConfigDir != "" {
		return agentutil.ExpandTildeWithHome(acct.ConfigDir, home), true
	}
	return os.Getenv("CLAUDE_CONFIG_DIR"), false
}

func computeAcctEnvDigest(env map[string]string) string {
	if len(env) == 0 {
		return ""
	}
	keys := make([]string, 0, len(env))
	for k := range env {
		if allowedProbeAcctEnv[k] {
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 {
		return ""
	}
	sort.Strings(keys)
	h := sha256.New()
	for _, k := range keys {
		v := env[k]
		_, _ = fmt.Fprintf(h, "%d:%s=%d:%s;", len(k), k, len(v), v)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func computeProbeSettingsFingerprint(configDir, home string) string {
	type slot struct {
		name string
		path string
	}
	var slots []slot
	if configDir != "" {
		slots = append(slots, slot{name: "cfg", path: filepath.Join(configDir, "settings.json")})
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

func buildProbeArgs(modelOverride string) []string {
	args := []string{
		"-p",
		"--input-format", "stream-json",
		"--output-format", "stream-json",
		"--verbose",
		"--no-session-persistence",
		"--strict-mcp-config",
		"--mcp-config", `{"mcpServers":{}}`,
		"--settings", `{"disableAllHooks":true}`,
		"--setting-sources", "user",
	}
	if modelOverride != "" {
		args = append(args, "--model", modelOverride)
	}
	return args
}

func execClaudeCLIProbe(ctx context.Context, req probeRequest) (probeResult, error) {
	if testing.Testing() {
		return probeResult{}, nil
	}

	probeCtx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()

	cmd := exec.CommandContext(probeCtx, req.bin, buildProbeArgs(req.modelOverride)...)
	// Never execute in an untrusted session cwd or inherit ackbard's working directory.
	cmd.Dir = os.TempDir()
	cmd.Env = buildProbeEnv(req)
	cmd.Stdin = strings.NewReader(probeControlInput)
	cmd.WaitDelay = 250 * time.Millisecond
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	var killOnce sync.Once
	killGroup := func() error {
		var killErr error
		killOnce.Do(func() {
			if cmd.Process != nil && cmd.Process.Pid > 0 {
				killErr = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			}
		})
		return killErr
	}
	cmd.Cancel = killGroup

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return probeResult{}, err
	}
	if err := cmd.Start(); err != nil {
		return probeResult{}, err
	}

	res := parseProbeOutput(stdout, func() {
		// Kill synchronously before cmd.Wait can reap the PID so cmd.Cancel cannot hit a reused PID.
		_ = killGroup()
		cancel()
	})
	waitErr := cmd.Wait()
	if hasProbeResult(res) {
		return res, nil
	}
	if waitErr != nil {
		return probeResult{}, waitErr
	}
	return probeResult{}, errEmptyProbeResult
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
		if json.Unmarshal([]byte(line), &env) != nil || env.Type != "control_response" {
			continue
		}
		reqID := env.RequestID
		if reqID == "" {
			reqID = env.Response.RequestID
		}
		switch reqID {
		case "r1":
			gotR1 = true
			if env.Response.Subtype != "success" {
				break
			}
			for _, entry := range env.Response.Response.Models {
				val := strings.TrimSpace(entry.Value)
				normID := p.NormalizeModelID(entry.ResolvedModel)
				if !p.ValidateModelID(normID) {
					continue
				}
				if val != "" {
					if res.Aliases == nil {
						res.Aliases = make(map[string]string)
					}
					aliasKey := strings.ToLower(val)
					if _, exists := res.Aliases[aliasKey]; exists || len(res.Aliases) < modelCatalogMaxEntries {
						res.Aliases[aliasKey] = normID
					}
				}
				if strings.EqualFold(val, "default") || seenID[normID] || len(res.Models) >= modelCatalogMaxEntries {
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
			if env.Response.Subtype != "success" {
				break
			}
			if normModel := p.NormalizeModelID(env.Response.Response.Applied.Model); p.ValidateModelID(normModel) {
				res.AppliedModel = normModel
			}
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
		// Strip Ackbar secrets, parent-session markers, and non-allowlisted CLAUDE_CODE_* vars.
		if strings.HasPrefix(key, "ACKBAR_") ||
			key == "TYPESAFE_API_KEY" ||
			key == "CLAUDECODE" ||
			(strings.HasPrefix(key, "CLAUDE_CODE_") && !allowedProbeClaudeCodeEnv[key]) {
			continue
		}
		out = append(out, kv)
	}
	if req.homeDir != "" {
		out = upsertEnvVar(out, "HOME", req.homeDir)
	}
	if req.configDir != "" {
		out = upsertEnvVar(out, "CLAUDE_CONFIG_DIR", req.configDir)
	} else if req.hasConfigDirOverride {
		out = removeEnvVar(out, "CLAUDE_CONFIG_DIR")
	} else if v, ok := req.acctEnv["CLAUDE_CONFIG_DIR"]; ok && strings.TrimSpace(v) == "" {
		out = removeEnvVar(out, "CLAUDE_CONFIG_DIR")
	}
	if len(req.acctEnv) > 0 {
		keys := make([]string, 0, len(req.acctEnv))
		for k := range req.acctEnv {
			if !allowedProbeAcctEnv[k] || k == "CLAUDE_CONFIG_DIR" {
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

func removeEnvVar(env []string, key string) []string {
	prefix := key + "="
	dst := env[:0]
	for _, kv := range env {
		if !strings.HasPrefix(kv, prefix) {
			dst = append(dst, kv)
		}
	}
	return dst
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
