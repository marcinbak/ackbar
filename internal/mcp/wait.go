package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	defaultWaitTimeout      = 300 * time.Second
	maxWaitTimeoutSeconds   = 600.0
	maxConcurrentMCPWaits   = 16
	maxMissingRemotePolls   = 3
	defaultRemotePollDelay  = 1 * time.Second
	snapshotRequestTimeout  = 15 * time.Second
	snapshotMaxBytes        = 32 << 20
	hostLookupMaxBytes      = 1 << 20
	sseScannerInitBytes     = 64 * 1024
	sseScannerMaxBytes      = 1024 * 1024
	reconnectInitialBackoff = 250 * time.Millisecond
	reconnectMaxBackoff     = 2 * time.Second
)

var (
	defaultWaitStates     = []string{"blocked", "idle", "done", "error"}
	mcpWaitSem            = make(chan struct{}, maxConcurrentMCPWaits)
	errSSEPayloadTooLarge = errors.New("SSE event payload exceeded 1 MiB limit")
)

type WaitOptions struct {
	SessionID    string
	Until        []string
	Timeout      time.Duration
	NoTimeout    bool
	PollInterval time.Duration
}

type WaitResult struct {
	Matched      bool           `json:"matched"`
	Reason       string         `json:"reason"`
	MatchedState string         `json:"matched_state,omitempty"`
	SessionID    string         `json:"session_id"`
	State        string         `json:"state,omitempty"`
	Host         string         `json:"host,omitempty"`
	Agent        string         `json:"agent,omitempty"`
	Title        string         `json:"title,omitempty"`
	IsDone       bool           `json:"is_done,omitempty"`
	Deleted      bool           `json:"deleted,omitempty"`
	Activity     string         `json:"activity,omitempty"`
	Blocked      map[string]any `json:"blocked,omitempty"`
	ElapsedMs    int64          `json:"elapsed_ms"`
}

type waitHTTPError struct {
	StatusCode int
	Message    string
}

func (e *waitHTTPError) Error() string {
	return fmt.Sprintf("daemon error (%d): %s", e.StatusCode, e.Message)
}

func isValidWaitState(state string) bool {
	switch state {
	case "working", "blocked", "idle", "done", "ended", "failed", "error", "deleted":
		return true
	default:
		return false
	}
}

// ParseWaitStates normalizes and validates target wait states, falling back to defaults when raw is empty.
func ParseWaitStates(raw []string) ([]string, error) {
	if len(raw) == 0 {
		out := make([]string, len(defaultWaitStates))
		copy(out, defaultWaitStates)
		return out, nil
	}

	var parsed []string
	seen := make(map[string]bool)
	for _, item := range raw {
		for _, part := range strings.Split(item, ",") {
			st := strings.ToLower(strings.TrimSpace(part))
			if st == "" {
				continue
			}
			if !isValidWaitState(st) {
				return nil, fmt.Errorf("invalid wait state %q (valid: working, blocked, idle, done, ended, failed, error, deleted)", st)
			}
			if !seen[st] {
				seen[st] = true
				parsed = append(parsed, st)
			}
		}
	}
	if len(parsed) == 0 {
		return nil, fmt.Errorf("at least one valid wait state is required (working, blocked, idle, done, ended, failed, error, deleted)")
	}
	return parsed, nil
}

func buildTargetStateSet(states []string) map[string]bool {
	set := make(map[string]bool, len(states))
	for _, st := range states {
		if st == "error" {
			set["failed"] = true
			continue
		}
		set[st] = true
	}
	return set
}

func normalizeSessionState(raw any) string {
	if raw == nil {
		return ""
	}
	switch v := raw.(type) {
	case float64:
		return numericStateName(int(v))
	case int:
		return numericStateName(v)
	case int64:
		return numericStateName(int(v))
	case int32:
		return numericStateName(int(v))
	case json.Number:
		if n, err := v.Int64(); err == nil {
			return numericStateName(int(n))
		}
	case string:
		s := strings.ToLower(strings.TrimSpace(v))
		switch s {
		case "0", "unknown":
			return "unknown"
		case "1", "working":
			return "working"
		case "2", "blocked":
			return "blocked"
		case "3", "idle":
			return "idle"
		case "4", "ended":
			return "ended"
		case "5", "failed", "error":
			return "failed"
		default:
			return s
		}
	}
	return strings.ToLower(strings.TrimSpace(fmt.Sprint(raw)))
}

func numericStateName(n int) string {
	switch n {
	case 0:
		return "unknown"
	case 1:
		return "working"
	case 2:
		return "blocked"
	case 3:
		return "idle"
	case 4:
		return "ended"
	case 5:
		return "failed"
	default:
		return fmt.Sprintf("%d", n)
	}
}

func streamingHTTPClient(base *http.Client) *http.Client {
	var cloned http.Client
	if base != nil {
		cloned = *base
	}
	// SSE streams outlive standard unary timeouts; deadline enforcement lives on waitCtx.
	cloned.Timeout = 0
	cloned.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return &cloned
}

func sanitizeWaitError(err error, token string) error {
	if err == nil {
		return nil
	}
	if token == "" {
		return err
	}
	msg := err.Error()
	if !strings.Contains(msg, token) {
		return err
	}
	return errors.New(strings.ReplaceAll(msg, token, "[REDACTED]"))
}

func isWaitAuthError(err error) bool {
	var httpErr *waitHTTPError
	if errors.As(err, &httpErr) {
		return httpErr.StatusCode == http.StatusUnauthorized || httpErr.StatusCode == http.StatusForbidden
	}
	return false
}

func newWaitRequest(ctx context.Context, client *DaemonClient, method, endpoint string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, client.BaseURL+endpoint, nil)
	if err != nil {
		return nil, err
	}
	if client.Token != "" {
		req.Header.Set("Authorization", "Bearer "+client.Token)
	}
	if client.SessionID != "" {
		req.Header.Set("X-Ackbar-Session-ID", client.SessionID)
	}
	return req, nil
}

func openWaitEventStream(ctx context.Context, client *DaemonClient, httpClient *http.Client) (*http.Response, error) {
	req, err := newWaitRequest(ctx, client, http.MethodGet, "/v1/events?include_archived=true&include_done=true&initial=false")
	if err != nil {
		return nil, fmt.Errorf("failed to create SSE request: %w", err)
	}
	req.Header.Set("Accept", "text/event-stream")

	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("SSE connection failed: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		return nil, &waitHTTPError{
			StatusCode: resp.StatusCode,
			Message:    strings.TrimSpace(string(bodyBytes)),
		}
	}
	return resp, nil
}

func fetchWaitSnapshot(ctx context.Context, client *DaemonClient, httpClient *http.Client) ([]map[string]any, error) {
	reqCtx, cancel := context.WithTimeout(ctx, snapshotRequestTimeout)
	defer cancel()

	req, err := newWaitRequest(reqCtx, client, http.MethodGet, "/v1/sessions?federated=true&include_archived=true&include_done=true")
	if err != nil {
		return nil, fmt.Errorf("failed to create snapshot request: %w", err)
	}
	req.Header.Set("Accept", "application/json")

	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("snapshot request failed: %w", err)
	}
	defer resp.Body.Close()

	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, snapshotMaxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("failed to read snapshot body: %w", err)
	}
	if len(bodyBytes) > snapshotMaxBytes {
		return nil, fmt.Errorf("snapshot response exceeded %d bytes", snapshotMaxBytes)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &waitHTTPError{
			StatusCode: resp.StatusCode,
			Message:    strings.TrimSpace(string(bodyBytes)),
		}
	}

	var sessions []map[string]any
	if err := json.Unmarshal(bodyBytes, &sessions); err != nil {
		return nil, fmt.Errorf("failed to decode snapshot: %w", err)
	}
	return sessions, nil
}

func isLoopbackHostAlias(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	return h == "" || h == "local" || h == "localhost" || h == "127.0.0.1" || h == "::1"
}

func isRemoteSession(ctx context.Context, client *DaemonClient, httpClient *http.Client, sess map[string]any) bool {
	sessHost := getString(sess, "host")
	if isLoopbackHostAlias(sessHost) {
		return false
	}

	reqCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	req, err := newWaitRequest(reqCtx, client, http.MethodGet, "/v1/hosts?include_local=true")
	if err != nil {
		return true
	}
	req.Header.Set("Accept", "application/json")
	resp, err := httpClient.Do(req)
	if err != nil {
		return true
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return true
	}

	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, hostLookupMaxBytes+1))
	if err != nil || len(bodyBytes) > hostLookupMaxBytes {
		return true
	}

	var hosts []map[string]any
	if err := json.Unmarshal(bodyBytes, &hosts); err != nil {
		return true
	}

	for _, h := range hosts {
		isLocal, _ := getBool(h, "is_local")
		if !isLocal {
			continue
		}
		localName := getString(h, "name")
		displayName := getString(h, "display_name")
		if (localName != "" && strings.EqualFold(sessHost, localName)) ||
			(displayName != "" && strings.EqualFold(sessHost, displayName)) {
			return false
		}
	}
	return true
}

type waitTargetTracker struct {
	candidate string
	resolved  string
	oldID     string
	nativeID  string
	lastSess  map[string]any
}

func newWaitTargetTracker(candidate string, sess map[string]any) *waitTargetTracker {
	t := &waitTargetTracker{
		candidate: candidate,
		resolved:  candidate,
	}
	t.update(sess)
	return t
}

func (t *waitTargetTracker) update(sess map[string]any) {
	if sess == nil {
		return
	}
	t.lastSess = sess
	if id := getString(sess, "id"); id != "" {
		t.resolved = id
	}
	if oldID := getString(sess, "old_id"); oldID != "" {
		t.oldID = oldID
	}
	if nativeID := getString(sess, "native_id"); nativeID != "" {
		t.nativeID = nativeID
	}
}

func (t *waitTargetTracker) matches(sess map[string]any) bool {
	if sess == nil {
		return false
	}
	if t.resolved != "" && matchesSessionAlias(sess, t.resolved) {
		return true
	}
	if t.candidate != "" && matchesSessionAlias(sess, t.candidate) {
		return true
	}
	if t.oldID != "" && matchesSessionAlias(sess, t.oldID) {
		return true
	}
	if t.nativeID != "" && matchesSessionAlias(sess, t.nativeID) {
		return true
	}
	return false
}

func (t *waitTargetTracker) buildResult(reason string, matched bool, start time.Time) *WaitResult {
	res := buildWaitResult(t.lastSess, t.resolved, reason, matched, start)
	if res.SessionID == "" {
		res.SessionID = t.candidate
	}
	return res
}

func buildWaitResult(sess map[string]any, fallbackID, reason string, matched bool, start time.Time) *WaitResult {
	res := &WaitResult{
		Matched:   matched,
		Reason:    reason,
		SessionID: fallbackID,
		ElapsedMs: time.Since(start).Milliseconds(),
	}
	if sess == nil {
		return res
	}
	if id := getString(sess, "id"); id != "" {
		res.SessionID = id
	}
	res.State = normalizeSessionState(sess["state"])
	res.Host = getString(sess, "host")
	res.Agent = getString(sess, "agent")
	res.Title = firstNonEmpty(getString(sess, "custom_title"), getString(sess, "name"), getString(sess, "ai_title"))
	res.IsDone, _ = getBool(sess, "is_done")
	res.Deleted, _ = getBool(sess, "deleted")
	res.Activity = getString(sess, "activity")
	if blocked, ok := sess["blocked"].(map[string]any); ok && len(blocked) > 0 {
		res.Blocked = blocked
	}
	return res
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func evaluateWaitSession(sess map[string]any, targetSet map[string]bool, fallbackID string, start time.Time) (*WaitResult, bool) {
	if sess == nil {
		return nil, false
	}
	deleted, _ := getBool(sess, "deleted")
	if deleted {
		if targetSet["deleted"] {
			res := buildWaitResult(sess, fallbackID, "matched", true, start)
			res.MatchedState = "deleted"
			return res, true
		}
		return buildWaitResult(sess, fallbackID, "deleted", false, start), true
	}

	state := normalizeSessionState(sess["state"])
	isDone, _ := getBool(sess, "is_done")

	matchedState := ""
	if state != "" && targetSet[state] {
		matchedState = state
	} else if targetSet["done"] && (isDone || state == "ended") {
		matchedState = "done"
	}
	if matchedState != "" {
		res := buildWaitResult(sess, fallbackID, "matched", true, start)
		res.MatchedState = matchedState
		return res, true
	}
	return nil, false
}

// WaitForSession blocks until the target session reaches one of opts.Until, is deleted, is missing, or times out.
func WaitForSession(ctx context.Context, client *DaemonClient, opts WaitOptions) (*WaitResult, error) {
	sessionID := strings.TrimSpace(opts.SessionID)
	if sessionID == "" {
		return nil, fmt.Errorf("session_id is required")
	}
	if opts.Timeout < 0 {
		return nil, fmt.Errorf("timeout must be greater than 0")
	}
	states, err := ParseWaitStates(opts.Until)
	if err != nil {
		return nil, err
	}
	targetSet := buildTargetStateSet(states)

	if client == nil {
		client = NewDaemonClient()
	}

	waitCtx := ctx
	var cancel context.CancelFunc
	if opts.Timeout > 0 {
		waitCtx, cancel = context.WithTimeout(ctx, opts.Timeout)
	} else if !opts.NoTimeout {
		if _, hasDeadline := ctx.Deadline(); !hasDeadline {
			waitCtx, cancel = context.WithTimeout(ctx, defaultWaitTimeout)
		}
	}
	if cancel != nil {
		defer cancel()
	}

	start := time.Now()
	streamClient := streamingHTTPClient(client.HTTPClient)

	// Open SSE before taking snapshot so transitions during snapshot round-trip stay buffered in-stream.
	sseResp, err := openWaitEventStream(waitCtx, client, streamClient)
	if err != nil {
		return resolveWaitExitError(ctx, waitCtx, sessionID, nil, err, client.Token, start)
	}

	sessions, err := fetchWaitSnapshot(waitCtx, client, streamClient)
	if err != nil {
		_ = sseResp.Body.Close()
		return resolveWaitExitError(ctx, waitCtx, sessionID, nil, err, client.Token, start)
	}

	snapSess := resolveSessionFromList(sessions, sessionID)
	if snapSess == nil {
		_ = sseResp.Body.Close()
		return &WaitResult{
			Matched:   false,
			Reason:    "not_found",
			SessionID: sessionID,
			ElapsedMs: time.Since(start).Milliseconds(),
		}, nil
	}

	tracker := newWaitTargetTracker(sessionID, snapSess)
	if res, done := evaluateWaitSession(snapSess, targetSet, tracker.resolved, start); done {
		_ = sseResp.Body.Close()
		return res, nil
	}

	if isRemoteSession(waitCtx, client, streamClient, snapSess) {
		_ = sseResp.Body.Close()
		return pollRemoteWaitSession(waitCtx, ctx, client, streamClient, tracker, targetSet, opts.PollInterval, start)
	}

	backoff := reconnectInitialBackoff
	for {
		res, scanErr := consumeWaitSSE(waitCtx, sseResp.Body, tracker, targetSet, start)
		_ = sseResp.Body.Close()
		if res != nil {
			return res, nil
		}
		if errors.Is(scanErr, errSSEPayloadTooLarge) || errors.Is(scanErr, bufio.ErrTooLong) {
			return nil, scanErr
		}

		if exitRes, exitErr, handled := checkWaitContextDone(ctx, waitCtx, tracker, start); handled {
			return exitRes, exitErr
		}

		sseResp, res, err = reconnectWaitStream(waitCtx, ctx, client, streamClient, tracker, targetSet, &backoff, start)
		if err != nil {
			return res, sanitizeWaitError(err, client.Token)
		}
		if res != nil {
			if sseResp != nil {
				_ = sseResp.Body.Close()
			}
			return res, nil
		}
		backoff = reconnectInitialBackoff
	}
}

func resolveWaitExitError(parentCtx, waitCtx context.Context, fallbackID string, tracker *waitTargetTracker, err error, token string, start time.Time) (*WaitResult, error) {
	if errors.Is(parentCtx.Err(), context.Canceled) {
		if tracker != nil {
			return tracker.buildResult("canceled", false, start), parentCtx.Err()
		}
		return &WaitResult{
			Matched:   false,
			Reason:    "canceled",
			SessionID: fallbackID,
			ElapsedMs: time.Since(start).Milliseconds(),
		}, parentCtx.Err()
	}
	if waitCtx.Err() != nil {
		if tracker != nil {
			return tracker.buildResult("timeout", false, start), nil
		}
		return &WaitResult{
			Matched:   false,
			Reason:    "timeout",
			SessionID: fallbackID,
			ElapsedMs: time.Since(start).Milliseconds(),
		}, nil
	}
	return nil, sanitizeWaitError(err, token)
}

func checkWaitContextDone(parentCtx, waitCtx context.Context, tracker *waitTargetTracker, start time.Time) (*WaitResult, error, bool) {
	if errors.Is(parentCtx.Err(), context.Canceled) {
		return tracker.buildResult("canceled", false, start), parentCtx.Err(), true
	}
	if waitCtx.Err() != nil {
		return tracker.buildResult("timeout", false, start), nil, true
	}
	return nil, nil, false
}

func consumeWaitSSE(ctx context.Context, body io.Reader, tracker *waitTargetTracker, targetSet map[string]bool, start time.Time) (*WaitResult, error) {
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 0, sseScannerInitBytes), sseScannerMaxBytes)

	var eventName string
	var dataLines []string
	var bufferedBytes int

	for scanner.Scan() {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		line := strings.TrimSuffix(scanner.Text(), "\r")
		if line == "" {
			if len(dataLines) > 0 {
				if eventName == "" || eventName == "message" {
					payload := strings.Join(dataLines, "\n")
					var evtSess map[string]any
					if json.Unmarshal([]byte(payload), &evtSess) == nil && tracker.matches(evtSess) {
						tracker.update(evtSess)
						if res, done := evaluateWaitSession(evtSess, targetSet, tracker.resolved, start); done {
							return res, nil
						}
					}
				}
				dataLines = dataLines[:0]
			}
			bufferedBytes = 0
			eventName = ""
			continue
		}
		if strings.HasPrefix(line, ":") {
			continue
		}
		if strings.HasPrefix(line, "event:") {
			eventName = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
			continue
		}
		if strings.HasPrefix(line, "data:") {
			if eventName != "" && eventName != "message" {
				continue
			}
			val := strings.TrimPrefix(line, "data:")
			val = strings.TrimPrefix(val, " ")
			bufferedBytes += len(val)
			if bufferedBytes > sseScannerMaxBytes {
				return nil, errSSEPayloadTooLarge
			}
			dataLines = append(dataLines, val)
		}
	}

	return nil, scanner.Err()
}

func reconnectWaitStream(waitCtx, parentCtx context.Context, client *DaemonClient, httpClient *http.Client, tracker *waitTargetTracker, targetSet map[string]bool, backoff *time.Duration, start time.Time) (*http.Response, *WaitResult, error) {
	for {
		timer := time.NewTimer(*backoff)
		select {
		case <-waitCtx.Done():
			timer.Stop()
			if res, err, handled := checkWaitContextDone(parentCtx, waitCtx, tracker, start); handled {
				return nil, res, err
			}
			return nil, tracker.buildResult("timeout", false, start), nil
		case <-timer.C:
		}

		sseResp, err := openWaitEventStream(waitCtx, client, httpClient)
		if err != nil {
			if isWaitAuthError(err) {
				return nil, nil, err
			}
			if res, ctxErr, handled := checkWaitContextDone(parentCtx, waitCtx, tracker, start); handled {
				return nil, res, ctxErr
			}
			*backoff = nextReconnectBackoff(*backoff)
			continue
		}

		sessions, err := fetchWaitSnapshot(waitCtx, client, httpClient)
		if err != nil {
			_ = sseResp.Body.Close()
			if isWaitAuthError(err) {
				return nil, nil, err
			}
			if res, ctxErr, handled := checkWaitContextDone(parentCtx, waitCtx, tracker, start); handled {
				return nil, res, ctxErr
			}
			*backoff = nextReconnectBackoff(*backoff)
			continue
		}

		snapSess := resolveSessionFromTracker(sessions, tracker)
		if snapSess == nil {
			_ = sseResp.Body.Close()
			return nil, &WaitResult{
				Matched:   false,
				Reason:    "not_found",
				SessionID: tracker.resolved,
				ElapsedMs: time.Since(start).Milliseconds(),
			}, nil
		}

		tracker.update(snapSess)
		if res, done := evaluateWaitSession(snapSess, targetSet, tracker.resolved, start); done {
			_ = sseResp.Body.Close()
			return nil, res, nil
		}
		return sseResp, nil, nil
	}
}

func nextReconnectBackoff(current time.Duration) time.Duration {
	next := current * 2
	if next > reconnectMaxBackoff {
		return reconnectMaxBackoff
	}
	return next
}

func resolveSessionFromTracker(sessions []map[string]any, tracker *waitTargetTracker) map[string]any {
	if s := resolveSessionFromList(sessions, tracker.resolved); s != nil {
		return s
	}
	if tracker.candidate != "" && tracker.candidate != tracker.resolved {
		return resolveSessionFromList(sessions, tracker.candidate)
	}
	return nil
}

func pollRemoteWaitSession(waitCtx, parentCtx context.Context, client *DaemonClient, httpClient *http.Client, tracker *waitTargetTracker, targetSet map[string]bool, interval time.Duration, start time.Time) (*WaitResult, error) {
	if interval <= 0 {
		interval = defaultRemotePollDelay
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	missingPolls := 0
	for {
		select {
		case <-waitCtx.Done():
			res, err, _ := checkWaitContextDone(parentCtx, waitCtx, tracker, start)
			return res, err
		case <-ticker.C:
			sessions, err := fetchWaitSnapshot(waitCtx, client, httpClient)
			if err != nil {
				if isWaitAuthError(err) {
					return nil, sanitizeWaitError(err, client.Token)
				}
				if res, ctxErr, handled := checkWaitContextDone(parentCtx, waitCtx, tracker, start); handled {
					return res, ctxErr
				}
				continue
			}

			snapSess := resolveSessionFromTracker(sessions, tracker)
			if snapSess == nil {
				missingPolls++
				if missingPolls <= maxMissingRemotePolls {
					continue
				}
				deletedSess := make(map[string]any, len(tracker.lastSess)+2)
				for k, v := range tracker.lastSess {
					deletedSess[k] = v
				}
				if getString(deletedSess, "id") == "" {
					deletedSess["id"] = tracker.resolved
				}
				deletedSess["deleted"] = true
				if res, done := evaluateWaitSession(deletedSess, targetSet, tracker.resolved, start); done {
					return res, nil
				}
				return tracker.buildResult("deleted", false, start), nil
			}
			missingPolls = 0
			tracker.update(snapSess)
			if res, done := evaluateWaitSession(snapSess, targetSet, tracker.resolved, start); done {
				return res, nil
			}
		}
	}
}

func waitForSessionToolDef() Tool {
	return Tool{
		Name:        "wait_for_session",
		Description: "Block until a session transitions to one of the target states (working, blocked, idle, done, ended, failed, error, deleted) or reaches timeout/deletion.",
		Annotations: readOnlyToolAnnotations(),
		InputSchema: ToolInputSchema{
			Type: "object",
			Properties: map[string]PropertyDef{
				"session_id": {
					Type:        "string",
					Description: "Target session ID or alias (e.g. 'claude-code:macmini:8492' or native UUID).",
				},
				"until": {
					Type:        "array",
					Description: "Target states to wait for (working, blocked, idle, done, ended, failed, error, deleted). Defaults to ['blocked', 'idle', 'done', 'error']. Accepts an array of strings or comma-separated string.",
					Items: &PropertyDef{
						Type: "string",
						Enum: []string{"working", "blocked", "idle", "done", "ended", "failed", "error", "deleted"},
					},
				},
				"timeout_seconds": {
					Type:        "number",
					Description: "Maximum seconds to wait (default 300, clamped to (0, 600]).",
				},
			},
			Required: []string{"session_id"},
		},
	}
}

func executeWaitForSession(ctx context.Context, client *DaemonClient, args map[string]any) (*CallToolResult, error) {
	sessionID := getString(args, "session_id")
	if sessionID == "" {
		return formatError("session_id is required"), nil
	}

	untilRaw, err := extractWaitUntilArg(args)
	if err != nil {
		return formatError(err.Error()), nil
	}
	var parsedUntil []string
	if len(untilRaw) > 0 {
		parsedUntil, err = ParseWaitStates(untilRaw)
		if err != nil {
			return formatError(err.Error()), nil
		}
	}

	timeoutSecs, err := parseWaitTimeoutSeconds(args)
	if err != nil {
		return formatError(err.Error()), nil
	}

	timeout := time.Duration(timeoutSecs * float64(time.Second))
	if timeout <= 0 {
		timeout = time.Millisecond
	}

	select {
	case mcpWaitSem <- struct{}{}:
		defer func() { <-mcpWaitSem }()
	default:
		return formatError(fmt.Sprintf("too many concurrent wait_for_session calls (limit %d); try again later", maxConcurrentMCPWaits)), nil
	}

	res, err := WaitForSession(ctx, client, WaitOptions{
		SessionID: sessionID,
		Until:     parsedUntil,
		Timeout:   timeout,
	})
	if err != nil {
		return formatError(err.Error()), nil
	}

	data, err := json.MarshalIndent(res, "", "  ")
	if err != nil {
		return formatError(fmt.Sprintf("failed to encode wait result: %v", err)), nil
	}

	return &CallToolResult{
		IsError: res.Reason == "not_found",
		Content: []ToolContent{{Type: "text", Text: string(data)}},
	}, nil
}

func extractWaitUntilArg(args map[string]any) ([]string, error) {
	if args == nil {
		return nil, nil
	}
	raw, exists := args["until"]
	if !exists || raw == nil {
		return nil, nil
	}
	switch v := raw.(type) {
	case []string:
		if len(v) == 0 {
			return nil, nil
		}
		return v, nil
	case []any:
		if len(v) == 0 {
			return nil, nil
		}
		out := make([]string, 0, len(v))
		for _, item := range v {
			s, ok := item.(string)
			if !ok {
				return nil, fmt.Errorf("until elements must be strings")
			}
			out = append(out, s)
		}
		return out, nil
	case string:
		if strings.TrimSpace(v) == "" {
			return nil, nil
		}
		return []string{v}, nil
	default:
		return nil, fmt.Errorf("until must be a string or array of strings")
	}
}

func parseWaitTimeoutSeconds(args map[string]any) (float64, error) {
	if args == nil {
		return 300.0, nil
	}
	raw, exists := args["timeout_seconds"]
	if !exists || raw == nil {
		return 300.0, nil
	}

	var secs float64
	switch v := raw.(type) {
	case float64:
		secs = v
	case int:
		secs = float64(v)
	case int64:
		secs = float64(v)
	case int32:
		secs = float64(v)
	case json.Number:
		f, err := v.Float64()
		if err != nil {
			return 0, fmt.Errorf("timeout_seconds must be a positive number")
		}
		secs = f
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		if err != nil {
			return 0, fmt.Errorf("timeout_seconds must be a positive number")
		}
		secs = f
	default:
		return 0, fmt.Errorf("timeout_seconds must be a positive number")
	}

	if math.IsNaN(secs) || math.IsInf(secs, 0) || secs <= 0 {
		return 0, fmt.Errorf("timeout_seconds must be greater than 0")
	}
	if secs > maxWaitTimeoutSeconds {
		secs = maxWaitTimeoutSeconds
	}
	return secs, nil
}
