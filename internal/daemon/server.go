package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"ackbar/internal/agent"
	"ackbar/internal/relay"
	"ackbar/internal/tmux"
	"ackbar/internal/version"
)

type Event = agent.Event

type HostHealth struct {
	Online               bool
	Version              string
	DisplayName          string
	LatencyMs            int64
	LastCheck            time.Time
	DetectedCapabilities []string
	PolicyTags           []string
	RoutingWeight        int
	Load                 *HostLoadSnapshot
}

type Server struct {
	db                        *DB
	providers                 map[string]Provider
	registryMu                sync.RWMutex
	registry                  *agent.Registry
	subscribers               map[chan *Session]bool
	subMutex                  sync.Mutex
	webFS                     fs.FS
	noteSubscribers           map[chan string]bool
	workspaceSubscribers      map[chan string]bool
	configuredToken           string
	publicURL                 string
	mcpSessions               *mcpSessionStore
	oauthLimiter              *oauthRateLimiter
	oauthCSRF                 *oauthCSRFStore
	relayClient               *relay.Client
	headless                  *HeadlessRunner
	hostName                  string
	displayName               string
	hostHealthMap             map[string]*HostHealth
	hostHealthMu              sync.RWMutex
	cachedCapabilities        []string
	capabilitiesCachedAt      time.Time
	activeSubagents           map[string][]*SubagentInfo
	subagentsMu               sync.RWMutex
	sessionHookLocks          sync.Map
	blockedBySubagent         sync.Map
	recentTmuxRestarts        sync.Map
	completingTasks           sync.Map
	completingSessions        sync.Map
	homeDir                   string
	livenessRunning           atomic.Bool
	lastLivenessAt            atomic.Int64
	speechCacheMu             sync.RWMutex
	speechCache               map[string]*SpeechSummary
	speechLLMRunner           func(ctx context.Context, content string) (string, []string, error)
	ntfyServer                string
	ntfyTopic                 string
	ntfyClient                *http.Client
	ntfyHook                  func(payload NtfyPayload)
	voiceBridgeMu             sync.Mutex
	voiceBridge               *MicServeBridge
	authBroker                *AuthBroker
	promptDedup               *PromptDedup
	eventsKeepaliveNs         atomic.Int64
	shutdownExitFn            func(int)
	restartDaemonFn           func()
	checkLatestReleaseFn      func(ctx context.Context, force bool) (*version.ReleaseInfo, error)
	updateLocalFn             func(ctx context.Context) (*version.UpdateResult, error)
	detectRemotePlatformFn    func(host *HostRecord) (goos, goarch string, err error)
	preparePlatformBinariesFn func(ctx context.Context, targetVer, srcDir, goos, goarch, destDir string, onDetail func(string)) (prepared bool, method string)
	deployRemoteHostFn        func(host *HostRecord, targetVer, goos, goarch, preparedDir string, binariesPrepared bool, onDetail func(string)) (map[string]interface{}, int, error)
	transcriptCacheMu         sync.RWMutex
	transcriptCache           map[string]*transcriptCacheEntry
	subagentDiskMu            sync.RWMutex
	subagentDiskCache         map[string]*subagentDiskCacheEntry
}

const defaultEventsKeepaliveInterval = 20 * time.Second

func (s *Server) SetEventsKeepaliveInterval(d time.Duration) {
	s.eventsKeepaliveNs.Store(int64(d))
}

func (s *Server) eventsKeepaliveInterval() time.Duration {
	ns := s.eventsKeepaliveNs.Load()
	if ns <= 0 {
		return defaultEventsKeepaliveInterval
	}
	return time.Duration(ns)
}

func NewServer(db *DB) *Server {
	s, _ := NewServerWithPlugins(db)
	return s
}

// NewServerWithPlugins initializes Server and registers plugins before ReattachLiveWorkers
// so startup worker adoption and spool recovery resolve plugin facets immediately.
func NewServerWithPlugins(db *DB, plugins ...agent.Plugin) (*Server, error) {
	s := &Server{
		db:                   db,
		providers:            make(map[string]Provider),
		registry:             agent.NewRegistry(),
		subscribers:          make(map[chan *Session]bool),
		noteSubscribers:      make(map[chan string]bool),
		workspaceSubscribers: make(map[chan string]bool),
		hostHealthMap:        make(map[string]*HostHealth),
		activeSubagents:      make(map[string][]*SubagentInfo),
		speechCache:          make(map[string]*SpeechSummary),
		promptDedup:          newPromptDedup(),
		ntfyClient:           &http.Client{Timeout: 5 * time.Second},
		restartDaemonFn:      restartLocalDaemonAsync,
		transcriptCache:      make(map[string]*transcriptCacheEntry),
		subagentDiskCache:    make(map[string]*subagentDiskCacheEntry),
		mcpSessions:          newMCPSessionStore(),
		oauthLimiter:         newOAuthRateLimiter(),
		oauthCSRF:            newOAuthCSRFStore(),
	}
	s.headless = NewHeadlessRunner(db, s.broadcast)
	s.headless.SetPluginRegistry(s.registry)
	s.headless.SetChecklistSeeder(s.seedChecklistFromCache)
	s.headless.SetOnTurnComplete(s.onHeadlessTurnComplete)
	s.headless.SetOnBgTaskCountChange(s.onBgTaskCountChanged)
	s.headless.SetOnWorkerExit(s.onHeadlessWorkerExited)
	s.headless.LoadScheduledPrompts()
	s.authBroker = newAuthBroker(s)
	for _, p := range plugins {
		if p == nil {
			continue
		}
		if err := s.RegisterPlugin(p); err != nil {
			return nil, err
		}
	}
	StartUploadCleaner(defaultUploadDir, 6*time.Hour)
	if host := s.HostName(); host != "local" && db != nil {
		_ = db.MigrateLocalSessions(host)
		s.pruneForeignSessions()
	}
	if db != nil {
		if count, err := db.BackfillHierarchyGitURLs(s.HostName()); err != nil {
			log.Printf("[Daemon] Warning: git_url backfill failed: %v", err)
		} else if count > 0 {
			log.Printf("[Daemon] Backfilled git_url on %d hierarchy entries", count)
		}
	}
	s.headless.ReattachLiveWorkers()
	return s, nil
}

func (s *Server) isForeignSession(host string) bool {
	if s.isLocalHost(host) {
		return false
	}
	if s.HostName() != "local" {
		return true
	}
	return s.resolveHost(host) != nil
}

func (s *Server) pruneForeignSessions() {
	if s.db == nil {
		return
	}
	sessions, err := s.db.ListSessions()
	if err != nil {
		return
	}
	localHost := s.HostName()
	for _, sess := range sessions {
		if sess == nil || !s.isForeignSession(sess.Host) {
			continue
		}
		// If the host is not a configured remote host and the headless session's
		// working directory exists locally, migrate its host (handles mDNS/DHCP
		// hostname drift) instead of deleting the local session.
		if s.resolveHost(sess.Host) == nil && sess.EngineType == EngineHeadless && sess.Cwd != "" {
			if info, statErr := os.Stat(sess.Cwd); statErr == nil && info.IsDir() {
				sess.Host = localHost
				_ = s.db.SaveSession(sess)
				continue
			}
		}
		_ = s.db.DeleteSession(sess.ID)
	}
}

func (s *Server) SetToken(token string) {
	s.configuredToken = token
}

func (s *Server) SetSpeechLLMRunner(runner func(ctx context.Context, content string) (string, []string, error)) {
	s.speechLLMRunner = runner
}

func (s *Server) SetWebFS(webFS fs.FS) {
	s.webFS = webFS
}

// DefaultSystemHostName returns the normalized short OS hostname (lowercased,
// with .local/.lan/.home suffix stripped), or "" if unavailable.
func DefaultSystemHostName() string {
	h, err := os.Hostname()
	if err != nil {
		return ""
	}
	return normalizeSystemHostName(h)
}

func normalizeSystemHostName(h string) string {
	h = strings.TrimSpace(strings.ToLower(h))
	for _, suffix := range []string{".localdomain", ".local", ".lan", ".home"} {
		if strings.HasSuffix(h, suffix) {
			h = strings.TrimSuffix(h, suffix)
			break
		}
	}
	if idx := strings.IndexByte(h, '.'); idx > 0 {
		h = h[:idx]
	}
	if h == "" || h == "localhost" || h == "local" {
		return ""
	}
	return h
}

func (s *Server) SetHostIdentity(hostName, displayName string) {
	if hostName != "" && !strings.EqualFold(hostName, "local") {
		s.hostName = hostName
	}
	if displayName != "" && !strings.EqualFold(displayName, "local") {
		s.displayName = displayName
	}
	if s.db != nil {
		if hostName != "" && !strings.EqualFold(hostName, "local") {
			if current, _ := s.db.GetSetting("host_name"); current != hostName {
				_ = s.db.SetSetting("host_name", hostName)
			}
		}
		if displayName != "" && !strings.EqualFold(displayName, "local") {
			if current, _ := s.db.GetSetting("display_name"); current != displayName {
				_ = s.db.SetSetting("display_name", displayName)
			}
		}
		if s.HostName() != "local" {
			_ = s.db.MigrateLocalSessions(s.HostName())
			s.pruneForeignSessions()
			if count, err := s.db.BackfillHierarchyGitURLs(s.HostName()); err == nil && count > 0 {
				log.Printf("[Daemon] Backfilled git_url on %d hierarchy entries", count)
			}
		}
	}
}

// InferExistingLocalHostName resolves the host identifier from local sessions
// when settings.host_name is unconfigured, preventing misclassification as foreign.
func InferExistingLocalHostName(db *DB) string {
	if db == nil {
		return ""
	}
	remotePeers := make(map[string]bool)
	if hosts, err := db.ListHosts(); err == nil {
		for _, h := range hosts {
			if h == nil {
				continue
			}
			u := strings.TrimSpace(strings.ToLower(h.URL))
			if u != "" && u != "http://127.0.0.1:7777" && u != "http://localhost:7777" {
				remotePeers[strings.ToLower(strings.TrimSpace(h.Name))] = true
			}
		}
	}

	sessions, err := db.ListSessions()
	if err != nil || len(sessions) == 0 {
		return ""
	}

	var managedHosts []string
	var nonForeignHosts []string
	for _, sess := range sessions {
		if sess == nil {
			continue
		}
		host := strings.TrimSpace(sess.Host)
		if host == "" || strings.EqualFold(host, "local") || strings.EqualFold(host, "localhost") {
			continue
		}
		if remotePeers[strings.ToLower(host)] {
			continue
		}
		if sess.Managed {
			managedHosts = append(managedHosts, host)
		} else {
			nonForeignHosts = append(nonForeignHosts, host)
		}
	}

	candidates := managedHosts
	if len(candidates) == 0 {
		candidates = nonForeignHosts
	}
	if len(candidates) == 0 {
		return ""
	}

	canonical := candidates[0]
	for _, h := range candidates[1:] {
		if !strings.EqualFold(h, canonical) {
			return ""
		}
	}
	return canonical
}

func (s *Server) HostName() string {
	if s.hostName != "" && !strings.EqualFold(s.hostName, "local") {
		return s.hostName
	}
	if h := os.Getenv("ACKBAR_HOST"); h != "" && !strings.EqualFold(h, "local") {
		return h
	}
	if s.db != nil {
		if val, err := s.db.GetSetting("host_name"); err == nil && val != "" && !strings.EqualFold(val, "local") {
			return val
		}
	}
	return "local"
}

func (s *Server) DisplayName() string {
	if s.displayName != "" && !strings.EqualFold(s.displayName, "local") {
		return s.displayName
	}
	if d := os.Getenv("ACKBAR_DISPLAY_NAME"); d != "" && !strings.EqualFold(d, "local") {
		return d
	}
	if s.db != nil {
		if val, err := s.db.GetSetting("display_name"); err == nil && val != "" && !strings.EqualFold(val, "local") {
			return val
		}
	}
	return s.HostName()
}

func (s *Server) SetNtfyConfig(server, topic string) {
	if server != "" {
		s.ntfyServer = server
	}
	if topic != "" {
		s.ntfyTopic = topic
	}
}

func (s *Server) SetNtfyHook(hook func(payload NtfyPayload)) {
	s.ntfyHook = hook
}

func (s *Server) NtfyServer() string {
	if s.ntfyServer != "" {
		return s.ntfyServer
	}
	if env := os.Getenv("ACKBAR_NTFY_SERVER"); env != "" {
		return env
	}
	if s.db != nil {
		if val, err := s.db.GetSetting("ntfy_server"); err == nil && val != "" {
			return val
		}
	}
	return "https://ntfy.sh"
}

func (s *Server) NtfyTopic() string {
	if s.ntfyTopic != "" {
		return s.ntfyTopic
	}
	if env := os.Getenv("ACKBAR_NTFY_TOPIC"); env != "" {
		return env
	}
	if s.db != nil {
		if val, err := s.db.GetSetting("ntfy_topic"); err == nil && val != "" {
			return val
		}
	}
	return ""
}

func extractHostname(val string) string {
	h := strings.TrimSpace(val)
	if h == "" {
		return ""
	}
	if strings.Contains(h, "://") {
		if u, err := url.Parse(h); err == nil && u.Host != "" {
			h = u.Host
		}
	}
	if idx := strings.LastIndex(h, "@"); idx != -1 {
		h = h[idx+1:]
	}
	if hostOnly, _, err := net.SplitHostPort(h); err == nil && hostOnly != "" {
		return hostOnly
	}
	return h
}

func (s *Server) isLocalHost(host string) bool {
	h := strings.TrimSpace(host)
	if h == "" || strings.EqualFold(h, "local") || strings.EqualFold(h, "localhost") || h == "127.0.0.1" || h == "::1" {
		return true
	}
	hostName := s.HostName()
	displayName := s.DisplayName()
	if strings.EqualFold(h, hostName) || (displayName != "" && strings.EqualFold(h, displayName)) {
		return true
	}
	extracted := extractHostname(h)
	if extracted != "" {
		if strings.EqualFold(extracted, "local") || strings.EqualFold(extracted, "localhost") || extracted == "127.0.0.1" || extracted == "::1" {
			return true
		}
		if strings.EqualFold(extracted, hostName) || (displayName != "" && strings.EqualFold(extracted, displayName)) {
			return true
		}
	}
	return false
}

func (s *Server) isRequestForLocalDaemon(r *http.Request, host string) bool {
	if s.isLocalHost(host) {
		return true
	}
	if r != nil && r.Host != "" {
		reqHostName := extractHostname(r.Host)
		targetHostName := extractHostname(host)
		if reqHostName != "" && targetHostName != "" && strings.EqualFold(reqHostName, targetHostName) {
			return true
		}
	}
	return false
}

func (s *Server) ensureRegistry() *agent.Registry {
	s.registryMu.RLock()
	reg := s.registry
	provsReady := s.providers != nil
	s.registryMu.RUnlock()
	if reg != nil && provsReady {
		return reg
	}
	s.registryMu.Lock()
	defer s.registryMu.Unlock()
	if s.registry == nil {
		s.registry = agent.NewRegistry()
	}
	if s.providers == nil {
		s.providers = make(map[string]Provider)
	}
	return s.registry
}

func (s *Server) PluginRegistry() *agent.Registry {
	if s == nil {
		return nil
	}
	return s.ensureRegistry()
}

func (s *Server) snapshotProviders() []Provider {
	if s == nil {
		return nil
	}
	s.registryMu.RLock()
	out := make([]Provider, 0, len(s.providers))
	for _, p := range s.providers {
		out = append(out, p)
	}
	s.registryMu.RUnlock()
	return out
}

func (s *Server) RegisterProvider(p Provider) {
	if s == nil || p == nil {
		return
	}
	s.registryMu.Lock()
	defer s.registryMu.Unlock()
	if s.providers == nil {
		s.providers = make(map[string]Provider)
	}
	if s.registry != nil {
		if _, exists := s.registry.Get(p.Agent()); exists {
			return
		}
	}
	s.providers[p.Agent()] = p
}

func (s *Server) RegisterPlugin(p agent.Plugin) error {
	if s == nil {
		return fmt.Errorf("server is nil")
	}
	if p == nil {
		return fmt.Errorf("plugin is nil")
	}
	keyNorm := strings.ToLower(strings.TrimSpace(p.Key()))
	if keyNorm == "" {
		return fmt.Errorf("plugin key is empty")
	}
	candidates := []string{keyNorm}
	for _, a := range p.Aliases() {
		if na := strings.ToLower(strings.TrimSpace(a)); na != "" {
			candidates = append(candidates, na)
		}
	}

	s.registryMu.Lock()
	defer s.registryMu.Unlock()
	if s.registry == nil {
		s.registry = agent.NewRegistry()
	}
	if s.providers == nil {
		s.providers = make(map[string]Provider)
	}
	for existingKey := range s.providers {
		ekNorm := strings.ToLower(strings.TrimSpace(existingKey))
		for _, cand := range candidates {
			if ekNorm == cand {
				return fmt.Errorf("plugin key or alias %q collides with existing provider %q", cand, existingKey)
			}
		}
	}
	if err := s.registry.Register(p); err != nil {
		return err
	}
	s.providers[p.Key()] = NewPluginBridge(p, s.registry, s)
	return nil
}

func (s *Server) StartRelayClient(ctx context.Context, relayURL, relaySecret string) {
	if relayURL == "" {
		return
	}
	hostName := s.HostName()
	log.Printf("[Daemon] Initializing outbound Ackbar Relay client to %s as host %q...", relayURL, hostName)
	s.relayClient = relay.NewClient(relayURL, hostName, relaySecret, s.Mux())
	s.relayClient.Start(ctx)
}

func (s *Server) authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := s.activeToken()

		// If no token is configured, open access (local loopback / Tailscale mesh mode)
		if token == "" {
			next.ServeHTTP(w, r.WithContext(withAuthScopes(r.Context(), OAuthDefaultScopes, false)))
			return
		}

		// Allow healthz, version, OAuth discovery/flow routes, static assets, and CORS preflight OPTIONS without token
		reqPath := r.URL.Path
		if r.Method == http.MethodOptions || reqPath == "/healthz" || reqPath == "/v1/version" ||
			reqPath == "/.well-known/oauth-protected-resource" ||
			reqPath == "/.well-known/oauth-protected-resource/v1/mcp" ||
			reqPath == "/.well-known/oauth-authorization-server" ||
			reqPath == "/oauth/register" ||
			reqPath == "/oauth/authorize" ||
			reqPath == "/oauth/token" ||
			reqPath == "/oauth/revoke" {
			next.ServeHTTP(w, r)
			return
		}
		// Allow read-only static web assets (including ES modules under /js/) so the UI and auth prompt load before entering token
		if (r.Method == http.MethodGet || r.Method == http.MethodHead) && isPublicStaticWebPath(reqPath) {
			next.ServeHTTP(w, r)
			return
		}

		// 1. Check Authorization header: Bearer <token>
		authHeader := r.Header.Get("Authorization")
		if strings.HasPrefix(authHeader, "Bearer ") {
			bearerTok := strings.TrimPrefix(authHeader, "Bearer ")
			if constantTimeEqual(bearerTok, token) {
				next.ServeHTTP(w, r.WithContext(withAuthScopes(r.Context(), OAuthDefaultScopes, false)))
				return
			}
			// MCP credentials and OAuth access tokens are confined strictly to /v1/mcp.
			if reqPath == "/v1/mcp" && s.db != nil {
				now := time.Now().Unix()
				if strings.HasPrefix(bearerTok, "ackbar_mcp_") {
					if cred, err := s.db.ValidateMCPCredential(bearerTok, now); err == nil && cred != nil {
						next.ServeHTTP(w, r.WithContext(withAuthPrincipal(r.Context(), authPrincipal{
							scopes:            cred.Scope,
							allowedWorkspaces: cred.AllowedWorkspaces,
							isOAuth:           false,
							credentialID:      cred.ID,
						})))
						return
					}
				} else if oauthTok, err := s.db.ValidateOAuthAccessToken(bearerTok, now); err == nil && oauthTok != nil && isValidMCPResource(s.publicOrigin(r), oauthTok.Resource) {
					s.db.TouchOAuthTokenLastUsed(oauthTok.TokenHash, now)
					next.ServeHTTP(w, r.WithContext(withAuthPrincipal(r.Context(), authPrincipal{
						scopes:            oauthTok.Scope,
						allowedWorkspaces: oauthTok.AllowedWorkspaces,
						isOAuth:           true,
						credentialID:      oauthTok.CredentialID,
					})))
					return
				}
			}
		}

		// 2. Check X-Ackbar-Token header
		if constantTimeEqual(r.Header.Get("X-Ackbar-Token"), token) {
			next.ServeHTTP(w, r.WithContext(withAuthScopes(r.Context(), OAuthDefaultScopes, false)))
			return
		}

		// 3. Check query parameter ?token=<token> (for SSE and WebSockets)
		if constantTimeEqual(r.URL.Query().Get("token"), token) {
			next.ServeHTTP(w, r.WithContext(withAuthScopes(r.Context(), OAuthDefaultScopes, false)))
			return
		}

		w.Header().Set("Content-Type", "application/json")
		if reqPath == "/v1/mcp" {
			w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer realm="ackbar", resource_metadata="%s/.well-known/oauth-protected-resource/v1/mcp"`, s.publicOrigin(r)))
		} else {
			w.Header().Set("WWW-Authenticate", `Bearer realm="ackbar"`)
		}
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]string{
			"error": "Unauthorized: missing or invalid authentication token",
		})
	})
}

func isPublicStaticWebPath(rawPath string) bool {
	if strings.Contains(rawPath, "\\") {
		return false
	}
	// Clean before prefix checks so traversal paths like /js/../v1/sessions never bypass auth.
	cleanPath := path.Clean("/" + rawPath)
	return cleanPath == "/" ||
		cleanPath == "/index.html" ||
		cleanPath == "/style.css" ||
		cleanPath == "/app.js" ||
		cleanPath == "/manifest.json" ||
		cleanPath == "/favicon.ico" ||
		cleanPath == "/apple-touch-icon.png" ||
		strings.HasPrefix(cleanPath, "/js/") ||
		strings.HasPrefix(cleanPath, "/static/") ||
		strings.HasPrefix(cleanPath, "/icons/")
}

func (s *Server) Mux() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok","service":"ackbard"}`))
	})
	mux.HandleFunc("/v1/hooks/", s.handleHook)
	mux.HandleFunc("/v1/mcp", s.handleMCP)
	mux.HandleFunc("/.well-known/oauth-protected-resource", s.handleOAuthProtectedResource)
	mux.HandleFunc("/.well-known/oauth-protected-resource/v1/mcp", s.handleOAuthProtectedResource)
	mux.HandleFunc("/.well-known/oauth-authorization-server", s.handleOAuthAuthorizationServer)
	mux.HandleFunc("/oauth/register", s.handleOAuthRegister)
	mux.HandleFunc("/oauth/authorize", s.handleOAuthAuthorize)
	mux.HandleFunc("/oauth/token", s.handleOAuthToken)
	mux.HandleFunc("/oauth/revoke", s.handleOAuthRevoke)
	mux.HandleFunc("/v1/oauth/tokens", s.handleOAuthRevokeAllTokens)
	mux.HandleFunc("/v1/oauth/grants", s.handleOAuthGrants)
	mux.HandleFunc("/v1/oauth/grants/", s.handleOAuthGrantByID)
	mux.HandleFunc("/v1/mcp/tokens", s.handleMCPTokens)
	mux.HandleFunc("/v1/mcp/tokens/", s.handleMCPTokenByID)
	mux.HandleFunc("/v1/sessions", s.handleSessions)
	mux.HandleFunc("/v1/sessions/respond", s.handleRespond)
	mux.HandleFunc("/v1/sessions/subagents", s.handleSessionSubagents)
	mux.HandleFunc("/v1/sessions/transcript", s.handleSessionTranscript)
	mux.HandleFunc("/v1/sessions/", s.handleSessionDispatcher)
	mux.HandleFunc("/v1/sessions/control", s.handleSessionControl)
	mux.HandleFunc("/v1/sessions/handover", s.handleSessionHandover)
	mux.HandleFunc("/v1/sessions/pty", s.handlePTY)
	mux.HandleFunc("/v1/sessions/spawn", s.handleSpawn)
	mux.HandleFunc("/v1/sessions/bind-supervisor", s.handleBindSupervisor)
	mux.HandleFunc("/v1/meta/resolve", s.handleMetaResolve)
	mux.HandleFunc("/v1/sessions/prompt", s.handlePrompt)
	mux.HandleFunc("/v1/sessions/prompt/queue", s.handlePromptQueue)
	mux.HandleFunc("/v1/sessions/prompt/queue/resume", s.handlePromptQueueResume)
	mux.HandleFunc("/v1/sessions/summarize-speech", s.handleSummarizeSpeech)
	mux.HandleFunc("/v1/sessions/voice-bridge", s.handleVoiceBridge)
	mux.HandleFunc("/v1/sessions/voice-bridge/status", s.handleVoiceBridgeStatus)
	mux.HandleFunc("/v1/sessions/chat/stream", s.handleChatStream)
	mux.HandleFunc("/v1/sessions/cancel", s.handleCancelTurn)
	mux.HandleFunc("/v1/sessions/take-wheel", s.handleTakeWheel)
	mux.HandleFunc("/v1/sessions/switch-headless", s.handleSwitchHeadless)
	mux.HandleFunc("/v1/sessions/auth-tool", s.handleSessionAuthTool)
	mux.HandleFunc("/v1/sessions/auth-callback", s.handleSessionAuthCallback)
	mux.HandleFunc("/v1/accounts", s.handleAccounts)
	mux.HandleFunc("/v1/accounts/", s.handleAccountOps)
	mux.HandleFunc("/v1/agents/discovery", s.handleAgentDiscovery)
	mux.HandleFunc("/v1/providers", s.handleProviders)
	mux.HandleFunc("/v1/documents", s.handleDocuments)
	mux.HandleFunc("/v1/documents/content", s.handleDocumentContent)
	mux.HandleFunc("/v1/nodes", s.handleNodes)
	mux.HandleFunc("/v1/nodes/move", s.handleNodeMove)
	mux.HandleFunc("/v1/nodes/paths", s.handleNodeHostPaths)
	mux.HandleFunc("/v1/workspaces", s.handleWorkspaces)
	mux.HandleFunc("/v1/workspaces/", s.handleWorkspaceByID)
	mux.HandleFunc("/v1/projects/", s.handleProjectByID)
	mux.HandleFunc("/v1/subprojects/", s.handleSubprojectByID)
	mux.HandleFunc("/v1/sync/state", s.handleSyncState)
	mux.HandleFunc("/v1/sync/push", s.handleSyncPush)
	mux.HandleFunc("/v1/hosts", s.handleHosts)
	mux.HandleFunc("/v1/hosts/utilization", s.handleHostUtilization)
	mux.HandleFunc("/v1/hosts/update", s.handleHostUpdate)
	mux.HandleFunc("/v1/hosts/reconnect", s.handleHostReconnect)
	mux.HandleFunc("/v1/projects/create", s.handleCreateProject)
	mux.HandleFunc("/v1/maintenance/purge", s.handlePurge)
	mux.HandleFunc("/v1/editor/open", s.handleEditorOpen)
	mux.HandleFunc("/v1/files/content", s.handleFileContent)
	mux.HandleFunc("/v1/files/open", s.handleFileOpen)
	mux.HandleFunc("/v1/files/exists", s.handleFileExists)
	mux.HandleFunc("/v1/version", s.handleVersion)
	mux.HandleFunc("/v1/update", s.handleUpdate)
	mux.HandleFunc("/v1/settings", s.handleSettings)
	mux.HandleFunc("/v1/notifications/test", s.handleTestNotification)
	mux.HandleFunc("/v1/uploads", s.handleUpload)
	mux.HandleFunc("/v1/shutdown", s.handleShutdown)
	mux.HandleFunc("/v1/tasks", s.handleTasks)
	mux.HandleFunc("/v1/tasks/event", s.handleTaskEvent)
	mux.HandleFunc("/v1/tasks/propose", s.handleTaskPropose)
	mux.HandleFunc("/v1/tasks/deliverable", s.handleTaskDeliverable)
	mux.HandleFunc("/v1/tasks/sync-workflow", s.handleTaskSyncWorkflow)
	mux.HandleFunc("/v1/tasks/merge-pr", s.handleTaskMergePR)
	mux.HandleFunc("/v1/tasks/deduplicate", s.handleTaskDeduplicate)
	mux.HandleFunc("/v1/notes", s.handleNotes)
	mux.HandleFunc("/v1/retros", s.handleListRetros)
	mux.HandleFunc("/v1/retros/analyzed", s.handleMarkRetrosAnalyzed)
	mux.HandleFunc("/v1/deliverables", s.handleDeliverables)
	mux.HandleFunc("/v1/deliverables/", s.handleDeliverables)
	mux.HandleFunc("/v1/standup", s.handleStandup)
	mux.HandleFunc("/v1/briefings/synthesize", s.handleBriefingSynthesize)
	mux.HandleFunc("/v1/agents/status", s.handleAgentsStatus)
	mux.HandleFunc("/v1/agents/provision", s.handleAgentsProvision)
	mux.HandleFunc("/v1/agents/skills-repo/sync", s.handleSkillsRepoSync)
	mux.HandleFunc("/v1/events", s.handleEvents)
	mux.HandleFunc("/v1/schema", s.handleSchema)

	// Serve embedded Web GUI
	if s.webFS != nil {
		fileServer := http.FileServer(http.FS(s.webFS))
		mux.Handle("/", fileServer)
	}

	return s.withCORS(s.authMiddleware(mux))
}

func isTrustedLocalOrigin(rawOrigin string) bool {
	if rawOrigin == "" {
		return false
	}
	u, err := url.Parse(rawOrigin)
	if err != nil {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	hostname := strings.ToLower(u.Hostname())
	if scheme == "http" || scheme == "https" {
		return hostname == "localhost" || hostname == "127.0.0.1" || hostname == "::1" || hostname == "[::1]"
	}
	if scheme == "capacitor" || scheme == "ionic" {
		return hostname == "localhost" || hostname == ""
	}
	return false
}

func (s *Server) withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := os.Getenv("ACKBAR_TOKEN")
		if token == "" {
			token = s.configuredToken
		}
		origin := r.Header.Get("Origin")
		secFetchSite := r.Header.Get("Sec-Fetch-Site")

		if origin != "" {
			if token != "" {
				w.Header().Set("Access-Control-Allow-Origin", origin)
			} else if isTrustedLocalOrigin(origin) {
				w.Header().Set("Access-Control-Allow-Origin", origin)
			}
		} else {
			w.Header().Set("Access-Control-Allow-Origin", "*")
		}

		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-Ackbar-Host, X-Ackbar-Token, X-Ackbar-Session-ID, Mcp-Session-Id, MCP-Protocol-Version")
		w.Header().Set("Access-Control-Expose-Headers", "Mcp-Session-Id, MCP-Protocol-Version")
		if strings.HasSuffix(r.URL.Path, ".js") || strings.HasSuffix(r.URL.Path, ".css") || r.URL.Path == "/" || r.URL.Path == "/index.html" {
			w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
			w.Header().Set("Pragma", "no-cache")
			w.Header().Set("Expires", "0")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusOK)
			return
		}

		if token == "" && (r.Method == http.MethodPost || r.Method == http.MethodPut || r.Method == http.MethodPatch || r.Method == http.MethodDelete) {
			if !strings.HasPrefix(r.URL.Path, "/v1/hooks/") {
				if (origin != "" && !isTrustedLocalOrigin(origin)) || (secFetchSite == "cross-site" && !isTrustedLocalOrigin(origin)) {
					http.Error(w, "Cross-origin request rejected in tokenless mode", http.StatusForbidden)
					return
				}
			}
		}

		next.ServeHTTP(w, r)
	})
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "Streaming unsupported", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	ch := make(chan *Session, 64)
	noteCh := make(chan string, 10)
	wsCh := make(chan string, 10)
	s.subMutex.Lock()
	s.subscribers[ch] = true
	s.noteSubscribers[noteCh] = true
	s.workspaceSubscribers[wsCh] = true
	s.subMutex.Unlock()

	defer func() {
		s.subMutex.Lock()
		delete(s.subscribers, ch)
		delete(s.noteSubscribers, noteCh)
		delete(s.workspaceSubscribers, wsCh)
		s.subMutex.Unlock()
		close(ch)
		close(noteCh)
		close(wsCh)
	}()

	includeArchived, includeDone := parseSessionFilterParams(r)
	if !parseFilterBoolDefaultTrue(r.URL.Query().Get("initial")) {
		_, _ = fmt.Fprintf(w, ": ready\n\n")
		flusher.Flush()
	} else {
		// Send initial list of sessions on connect
		sessions, err := s.db.ListSessionsFiltered(includeArchived, includeDone)
		if err == nil {
			localSessions := make([]*Session, 0, len(sessions))
			var active []*Session
			for _, sess := range sessions {
				if sess == nil {
					continue
				}
				if s.isForeignSession(sess.Host) {
					_ = s.db.DeleteSession(sess.ID)
					continue
				}
				localSessions = append(localSessions, sess)
				if sess.State != StateEnded && s.isLocalHost(sess.Host) {
					active = append(active, sess)
				}
			}
			if len(active) > 0 {
				s.verifyHeadlessLiveness(active)
				s.triggerAsyncLiveness()
			}
			for _, sess := range localSessions {
				if (!includeArchived && sess.Archived) || (!includeDone && sess.IsDone) {
					continue
				}
				sessCopy := *sess
				s.populateResolvedModel(&sessCopy)
				if s.isLocalHost(sessCopy.Host) {
					sessCopy.RunningSubagents = s.effectiveRunningSubagents(&sessCopy)
				}
				data, err := json.Marshal(&sessCopy)
				if err == nil {
					_, _ = fmt.Fprintf(w, "data: %s\n\n", data)
				}
			}
		}
		flusher.Flush()
	}

	heartbeat := time.NewTicker(s.eventsKeepaliveInterval())
	defer heartbeat.Stop()

	ctx := r.Context()
	for {
		select {
		case <-ctx.Done():
			return
		case <-heartbeat.C:
			_, _ = fmt.Fprintf(w, ": keepalive\n\n")
			flusher.Flush()
		case sess := <-ch:
			data, err := json.Marshal(sess)
			if err != nil {
				continue
			}
			_, _ = fmt.Fprintf(w, "data: %s\n\n", data)
			flusher.Flush()
		case noteEvt := <-noteCh:
			_, _ = fmt.Fprintf(w, "event: notes_changed\ndata: %s\n\n", noteEvt)
			flusher.Flush()
		case wsEvt := <-wsCh:
			_, _ = fmt.Fprintf(w, "event: workspaces_updated\ndata: %s\n\n", wsEvt)
			flusher.Flush()
		}
	}
}

func (s *Server) broadcast(sess *Session) {
	s.broadcastInternal(sess, true)
}

func (s *Server) broadcastProjected(sess *Session) {
	s.broadcastInternal(sess, false)
}

func (s *Server) broadcastInternal(sess *Session, projectPath bool) {
	if sess == nil {
		return
	}
	// Invariant: broadcast clones sess to populate resolved_model without racing concurrent callers or DB saves
	sessCopy := *sess
	if projectPath && !sessCopy.Deleted && s.db != nil && (sessCopy.WorkspaceID != "" || sessCopy.ProjectID != "" || sessCopy.SubprojectID != "") {
		if canonical := s.db.ResolveHierarchyNodePath(sessCopy.WorkspaceID, sessCopy.ProjectID, sessCopy.SubprojectID); canonical != "" {
			sessCopy.NodePath = mergeProjectedNodePath(sessCopy.NodePath, canonical)
		}
	}
	s.populateResolvedModel(&sessCopy)
	sessCopy.RunningSubagents = s.effectiveRunningSubagents(&sessCopy)

	s.subMutex.Lock()
	defer s.subMutex.Unlock()

	for ch := range s.subscribers {
		select {
		case ch <- &sessCopy:
		default:
			// slow consumer, drop event
		}
	}
}

func (s *Server) BroadcastSession(sess *Session) {
	s.broadcast(sess)
}

// Simple helper to split strings without importing strings package everywhere
func stringsSplit(s, sep string) []string {
	if s == "" {
		return nil
	}
	var res []string
	start := 0
	for i := 0; i+len(sep) <= len(s); {
		if s[i:i+len(sep)] == sep {
			res = append(res, s[start:i])
			start = i + len(sep)
			i = start
		} else {
			i++
		}
	}
	res = append(res, s[start:])
	return res
}

func (s *Server) handleVersion(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	tags, weight := s.LocalPolicyAndWeight()
	load := s.CollectLocalHostLoad()
	resp := map[string]interface{}{
		"version":               version.Version,
		"host":                  s.HostName(),
		"display_name":          s.DisplayName(),
		"detected_capabilities": s.GetDetectedCapabilities(),
		"policy_tags":           tags,
		"routing_weight":        weight,
		"load":                  load,
	}

	info, err := version.CheckLatestRelease(r.Context(), false)
	if err == nil && info != nil {
		resp["latest_version"] = info.Version
		resp["update_available"] = info.IsNewer
		resp["release_url"] = info.ReleaseURL
		resp["install_type"] = info.InstallType
		resp["is_homebrew"] = info.IsHomebrew
	}

	_ = json.NewEncoder(w).Encode(resp)
}

func normalizeWebTheme(theme string) string {
	switch strings.TrimSpace(theme) {
	case "warm-dark", "paper-light", "high-contrast-dark":
		return strings.TrimSpace(theme)
	default:
		return "warm-dark"
	}
}

func normalizeWebChatWidth(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "narrow", "medium", "wide", "fill":
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return "narrow"
	}
}

func (s *Server) populateDefaultSettings(settings map[string]string) map[string]string {
	if settings == nil {
		settings = make(map[string]string)
	}
	defaults := map[string]string{
		"auto_done_enabled":           "true",
		"auto_done_hours":             "24",
		"auto_archive_enabled":        "true",
		"auto_archive_days":           "7",
		"done_collapsed_by_default":   "true",
		"later_collapsed_by_default":  "false",
		"handover_suggestion_enabled": "true",
		"handover_threshold_pct":      "60",
		"hide_session_tabs":           "false",
		"ntfy_server":                 "https://ntfy.sh",
		"ntfy_topic":                  "",
		"web_chat_width":              "narrow",
		"web_theme":                   "warm-dark",
		"workspaces_root":             defaultWorkspacesRoot,
	}
	for k, v := range defaults {
		if _, exists := settings[k]; !exists {
			settings[k] = v
		}
	}
	if strings.TrimSpace(settings["workspaces_root"]) == "" {
		settings["workspaces_root"] = defaultWorkspacesRoot
	}
	settings["web_theme"] = normalizeWebTheme(settings["web_theme"])
	settings["web_chat_width"] = normalizeWebChatWidth(settings["web_chat_width"])
	settings["host_name"] = s.HostName()
	if disp := s.DisplayName(); !strings.EqualFold(disp, "local") {
		settings["display_name"] = disp
	} else {
		settings["display_name"] = ""
	}
	return settings
}

func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		settings, err := s.db.GetAllSettings()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		settings = s.populateDefaultSettings(settings)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(settings)

	case http.MethodPost:
		var req map[string]string
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "Invalid payload", http.StatusBadRequest)
			return
		}
		if req == nil {
			req = make(map[string]string)
		}
		isPropagated := r.Header.Get(settingsPropagatedHeader) == "true"
		propagateNtfy := req["propagate_ntfy"] == "true"
		delete(req, "propagate_ntfy")

		if isPropagated {
			allowed := make(map[string]string)
			for _, k := range fleetLifecycleSettingKeys {
				if v, ok := req[k]; ok {
					allowed[k] = v
				}
			}
			if v, ok := req[fleetLifecycleUpdatedAtKey]; ok {
				allowed[fleetLifecycleUpdatedAtKey] = v
			}
			if topic := strings.TrimSpace(req["ntfy_topic"]); topic != "" {
				allowed["ntfy_topic"] = topic
				if srv, ok := req["ntfy_server"]; ok {
					allowed["ntfy_server"] = strings.TrimSpace(srv)
				}
			}

			lifecycleIncoming := make(map[string]string)
			for _, k := range fleetLifecycleSettingKeys {
				if v, ok := allowed[k]; ok {
					lifecycleIncoming[k] = v
				}
				delete(allowed, k)
			}
			rawTS := allowed[fleetLifecycleUpdatedAtKey]
			delete(allowed, fleetLifecycleUpdatedAtKey)

			if len(lifecycleIncoming) > 0 {
				if incomingTS, ok := parseSettingsTimestamp(rawTS); ok {
					if _, err := s.db.ApplyFleetLifecycleSettingsLWW(lifecycleIncoming, incomingTS); err != nil {
						http.Error(w, err.Error(), http.StatusInternalServerError)
						return
					}
				}
			}
			if len(allowed) > 0 {
				if err := s.db.SetSettings(allowed); err != nil {
					http.Error(w, err.Error(), http.StatusInternalServerError)
					return
				}
			}

			settings, _ := s.db.GetAllSettings()
			settings = s.populateDefaultSettings(settings)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(settings)
			return
		}

		if strings.EqualFold(strings.TrimSpace(req["host_name"]), "local") {
			delete(req, "host_name")
		}
		if strings.EqualFold(strings.TrimSpace(req["display_name"]), "local") {
			req["display_name"] = ""
		}
		if theme, ok := req["web_theme"]; ok {
			req["web_theme"] = normalizeWebTheme(theme)
		}
		if width, ok := req["web_chat_width"]; ok {
			req["web_chat_width"] = normalizeWebChatWidth(width)
		}
		if rawRoot, ok := req["workspaces_root"]; ok {
			cleanedRoot, err := s.validateWorkspacesRootSetting(rawRoot)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			req["workspaces_root"] = cleanedRoot
		}
		delete(req, fleetLifecycleUpdatedAtKey)

		for _, k := range fleetLifecycleSettingKeys {
			if rawVal, ok := req[k]; ok {
				normVal, valid := validateFleetLifecycleSetting(k, rawVal)
				if !valid {
					http.Error(w, fmt.Sprintf("Invalid value for %s", k), http.StatusBadRequest)
					return
				}
				req[k] = normVal
			}
		}

		currentRaw, err := s.db.GetAllSettings()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		currentEffective := s.populateDefaultSettings(currentRaw)

		lifecycleChanged := false
		for _, k := range fleetLifecycleSettingKeys {
			if newVal, ok := req[k]; ok && newVal != currentEffective[k] {
				lifecycleChanged = true
			}
		}
		if lifecycleChanged {
			req[fleetLifecycleUpdatedAtKey] = time.Now().UTC().Format(time.RFC3339Nano)
		}

		if err := s.db.SetSettings(req); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if newHost, ok := req["host_name"]; ok && newHost != "" {
			s.hostName = newHost
			if s.db != nil && newHost != "local" {
				_ = s.db.MigrateLocalSessions(newHost)
				s.pruneForeignSessions()
			}
		}
		if newDisp, ok := req["display_name"]; ok {
			s.displayName = newDisp
		}

		settings, _ := s.db.GetAllSettings()
		settings = s.populateDefaultSettings(settings)

		fleetSubset := make(map[string]string)
		if propagateNtfy && strings.TrimSpace(req["ntfy_topic"]) != "" {
			server := strings.TrimSpace(req["ntfy_server"])
			if server == "" {
				server = s.NtfyServer()
			}
			fleetSubset["ntfy_topic"] = strings.TrimSpace(req["ntfy_topic"])
			fleetSubset["ntfy_server"] = server
		}
		if lifecycleChanged {
			for _, k := range fleetLifecycleSettingKeys {
				fleetSubset[k] = settings[k]
			}
			fleetSubset[fleetLifecycleUpdatedAtKey] = req[fleetLifecycleUpdatedAtKey]
		}
		if len(fleetSubset) > 0 {
			go s.propagateSettingsToFleet(fleetSubset)
		}

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(settings)

	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleShutdown(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.URL.Query().Get("drain") == "true" && s.headless != nil {
		restartFn := s.restartDaemonFn
		if restartFn == nil {
			restartFn = restartLocalDaemonAsync
		}
		if deferred, activeCount := s.headless.DeferRestartIfActive(restartFn); deferred {
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"status":                "draining",
				"restart_deferred":      true,
				"active_headless_turns": activeCount,
			})
			return
		}
	}

	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(`{"status":"shutting_down"}`))
	go func() {
		if s.headless != nil {
			s.headless.ReleaseSleepInhibitor()
		}
		time.Sleep(100 * time.Millisecond)
		if s.shutdownExitFn != nil {
			s.shutdownExitFn(0)
			return
		}
		os.Exit(0)
	}()
}

func (s *Server) warmAgentProbes() {
	if s == nil || testing.Testing() {
		return
	}
	reg := s.PluginRegistry()
	if reg == nil {
		return
	}
	home := s.effectiveHomeDir()
	for _, p := range reg.List() {
		if pw, ok := reg.AsProbeWarmer(p.Key()); ok {
			var acct *agent.AgentAccount
			if s.db != nil {
				acct = s.resolveAccountRecord(p.Key(), "")
			}
			pw.WarmProbe(home, acct)
		}
	}
}

func (s *Server) StartBackgroundLoop(ctx context.Context) {
	go func() {
		// Run initial scan, host tunnel check, dev-workflow run sync, skills repo auto-sync, and peer sync asynchronously on startup
		go s.scanObservedSessions(ctx)
		go s.ensureHostTunnels(ctx)
		go func() { _ = s.IngestDevWorkflowRuns() }()
		go s.maybeAutoSyncSkillsRepo(ctx)
		go s.PullFromPeers(ctx)
		go s.resumeInterruptedHeadlessSessions(ctx)
		go s.warmAgentProbes()

		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		schedTicker := time.NewTicker(5 * time.Second)
		defer schedTicker.Stop()
		hourlyTicker := time.NewTicker(1 * time.Hour)
		defer hourlyTicker.Stop()

		for {
			select {
			case <-ctx.Done():
				if s.headless != nil {
					s.headless.ReleaseSleepInhibitor()
				}
				if s.authBroker != nil {
					s.authBroker.CloseAll()
				}
				return
			case <-schedTicker.C:
				s.processDueScheduledPrompts(ctx)
			case <-hourlyTicker.C:
				go s.maybeAutoSyncSkillsRepo(ctx)
				if s.headless != nil {
					s.headless.PruneStaleSpools(24 * time.Hour)
				}
				if s.db != nil {
					_ = s.db.RollupAndPruneHostLoadMetrics(time.Now().UTC())
				}
			case <-ticker.C:
				s.scanObservedSessions(ctx)
				s.sweepAutoDoneSessions(ctx)
				s.sweepAutoArchiveSessions(ctx)
				go s.ensureHostTunnels(ctx)
				go func() { _ = s.IngestDevWorkflowRuns() }()
				go s.PullFromPeers(ctx)
				go s.recordFleetLoadSamples(time.Now().UTC())
				sessions, err := s.db.ListActiveSessions()
				if err == nil && len(sessions) > 0 {
					s.verifySessionLiveness(ctx, sessions)
				}
			}
		}
	}()
}

func (s *Server) resumeInterruptedHeadlessSessions(ctx context.Context) {
	if s.db == nil || s.headless == nil {
		return
	}
	ids := s.db.PopInterruptedHeadlessSessionIDs()

	home, _ := os.UserHomeDir()
	time.Sleep(200 * time.Millisecond)

	for _, id := range ids {
		if ctx.Err() != nil {
			return
		}
		sess, err := s.db.GetSession(id)
		if err != nil || sess == nil || sess.EngineType != EngineHeadless || sess.TmuxName != "" || s.headless.IsRunning(sess.ID) {
			continue
		}
		if s.headless.IsQueuePaused(sess.ID) {
			continue
		}
		if dispatched, dErr := s.headless.DispatchNextQueuedPrompt(ctx, sess); dispatched || dErr != nil {
			continue
		}

		resumePrompt := ""
		if hasConversationOnDiskWithRegistry(s.PluginRegistry(), sess, home, s.db) {
			resumePrompt = "Continue from where you left off."
		} else if sess.LastPrompt != "" {
			resumePrompt = sess.LastPrompt
		} else if sess.FirstPrompt != "" {
			resumePrompt = sess.FirstPrompt
		}

		if resumePrompt == "" {
			continue
		}

		_ = s.headless.RunTurn(ctx, sess, resumePrompt)
	}

	if activeSessions, err := s.db.ListActiveSessions(); err == nil {
		for _, sess := range activeSessions {
			if ctx.Err() != nil {
				return
			}
			if !s.isLocalHost(sess.Host) || sess.EngineType != EngineHeadless || sess.TmuxName != "" {
				continue
			}
			if sess.State == StateIdle && !s.headless.IsRunning(sess.ID) && !s.headless.IsQueuePaused(sess.ID) {
				_, _ = s.headless.DispatchNextQueuedPrompt(ctx, sess)
			}
		}
	}
}

func (s *Server) processDueScheduledPrompts(ctx context.Context) {
	if s.headless == nil || s.db == nil || s.headless.IsRestartPending() {
		return
	}

	sessions, err := s.db.ListActiveSessions()
	if err != nil || len(sessions) == 0 {
		return
	}

	now := time.Now()
	for _, sess := range sessions {
		if !s.isLocalHost(sess.Host) {
			continue
		}

		items, _ := s.headless.GetPromptQueue(sess.ID)
		if len(items) == 0 {
			continue
		}

		hasDueScheduled := false
		hasReadyImmediate := false
		for _, it := range items {
			if it == nil {
				continue
			}
			if it.DeliverAt != nil && !it.DeliverAt.After(now) {
				hasDueScheduled = true
			} else if it.DeliverAt == nil {
				hasReadyImmediate = true
			}
		}

		shouldDispatch := hasDueScheduled || (hasReadyImmediate && sess.State == StateIdle && !s.headless.IsRunning(sess.ID) && !s.headless.IsQueuePaused(sess.ID))
		if !shouldDispatch {
			continue
		}

		if hasDueScheduled && sess.State == StateBlocked && sess.Blocked != nil && sess.Blocked.Kind == BlockRateLimit {
			sess.Blocked = nil
			sess.State = StateIdle
			s.headless.SetQueuePaused(sess.ID, false)
			_ = s.db.SaveSession(sess)
			s.broadcast(sess)
		}

		// Only dispatch when session is in StateIdle (never when blocked on permissions/questions or working)
		if sess.State != StateIdle {
			continue
		}

		if sess.EngineType == EngineHeadless {
			sessID := sess.ID
			if !s.headless.IsRunning(sessID) && !s.headless.IsQueuePaused(sessID) {
				if claimed := s.headless.ClaimReadyPrompt(sessID); claimed != nil {
					go func(targetSess *Session, targetSessID string, qItem *PromptQueueItem) {
						if err := s.headless.RunTurn(context.Background(), targetSess, qItem.Text); err != nil {
							s.headless.AbortPromptDispatch(qItem.ID)
							return
						}
						s.headless.CommitPromptQueueItem(targetSessID, qItem.ID)
					}(sess, sessID, claimed)
				}
			}
		} else if sess.EngineType == EngineTmux || sess.TmuxName != "" {
			if sess.TmuxName != "" {
				if claimed := s.headless.ClaimReadyPrompt(sess.ID); claimed != nil {
					if err := tmux.SendInput(ctx, sess.TmuxName, claimed.Text, true); err != nil {
						s.headless.AbortPromptDispatch(claimed.ID)
						continue
					}
					s.headless.CommitPromptQueueItem(sess.ID, claimed.ID)
					sess.State = StateWorking
					sess.Activity = "Processing scheduled prompt"
					sess.LastEventAt = time.Now()
					_ = s.db.SaveSession(sess)
					s.broadcast(sess)
				}
			}
		}
	}
}

func (s *Server) maybeAutoSyncSkillsRepo(ctx context.Context) {
	home := s.effectiveHomeDir()
	MaybeAutoSyncSkillsRepoWithRegistry(ctx, home, s.db, s.PluginRegistry())
}

func (s *Server) effectiveHomeDir() string {
	if s != nil && s.homeDir != "" {
		return s.homeDir
	}
	h, _ := os.UserHomeDir()
	return h
}

func (s *Server) handleSessionDispatcher(w http.ResponseWriter, r *http.Request) {
	parts := stringsSplit(r.URL.Path, "/")
	if len(parts) >= 5 {
		sessionID := parts[3]
		subAction := strings.ToLower(parts[4])
		switch subAction {
		case "suggestions":
			s.handleSessionSuggestions(w, r, sessionID)
			return
		case "config":
			s.handleSessionConfig(w, r, sessionID)
			return
		case "mcp-status":
			s.handleSessionMCPStatus(w, r, sessionID)
			return
		case "respond":
			s.handleRespond(w, r)
			return
		case "shell":
			s.handleSessionShell(w, r, sessionID)
			return
		case "clear":
			s.handleSessionClear(w, r, sessionID)
			return
		case "compact":
			s.handleSessionCompact(w, r, sessionID)
			return
		case "inspect":
			s.handleSessionInspect(w, r, sessionID)
			return
		case "diff":
			s.handleSessionDiff(w, r, sessionID)
			return
		case "rewind":
			s.handleSessionRewind(w, r, sessionID)
			return
		case "handover":
			s.handleSessionHandover(w, r)
			return
		}
	}
	s.handleSessionControl(w, r)
}
