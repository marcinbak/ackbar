package daemon

import (
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"ackbar/internal/agent"
)

const (
	BgAutoPokePrompt         = "Background task notification received. Review the completed background task output and continue if action is needed."
	defaultBgPokeQuietWindow = 600 * time.Millisecond
	defaultBgPokeMaxCoalesce = 3 * time.Second
	maxBgTaskIdleHold        = 6 * time.Hour
)

type bgNotificationMeta struct {
	TaskID  string
	Status  string
	Summary string
}

type workerBgController struct {
	rt             *workerRuntime
	tasks          map[string]SubagentInfo
	idleSince      time.Time
	pokeTimer      *time.Timer
	pokeGen        uint64
	pendingNotifs  []bgNotificationMeta
	firstPendingAt time.Time
	baseQuiet      time.Duration
	maxCoalesce    time.Duration
}

func newWorkerBgController(rt *workerRuntime) *workerBgController {
	quiet := defaultBgPokeQuietWindow
	if raw := os.Getenv("ACKBAR_BG_POKE_DEBOUNCE"); raw != "" {
		if d, err := time.ParseDuration(raw); err == nil && d > 0 {
			quiet = d
		}
	}
	maxCoalesce := defaultBgPokeMaxCoalesce
	if raw := os.Getenv("ACKBAR_BG_POKE_MAX_COALESCE"); raw != "" {
		if d, err := time.ParseDuration(raw); err == nil && d > 0 {
			maxCoalesce = d
		}
	}
	return &workerBgController{
		rt:          rt,
		tasks:       make(map[string]SubagentInfo),
		baseQuiet:   quiet,
		maxCoalesce: maxCoalesce,
	}
}

func computeBgTaskIdleHold(bgCount int, idleTTL time.Duration, idleSince, now time.Time) (time.Duration, bool) {
	if bgCount <= 0 {
		return 0, false
	}
	if idleSince.IsZero() {
		idleSince = now
	}
	maxDeadline := idleSince.Add(maxBgTaskIdleHold)
	if !now.Before(maxDeadline) {
		return 0, false
	}
	wait := idleTTL
	if wait <= 0 {
		wait = DefaultHeadlessIdleTTL
	}
	if rem := maxDeadline.Sub(now); wait > rem {
		wait = rem
	}
	if wait < time.Millisecond {
		wait = time.Millisecond
	}
	return wait, true
}

func (c *workerBgController) markIdleLocked(now time.Time) {
	if c != nil {
		c.idleSince = now
	}
}

func (c *workerBgController) cancelAutoPokeLocked() {
	if c == nil {
		return
	}
	c.pokeGen++
	if c.pokeTimer != nil {
		c.pokeTimer.Stop()
	}
	c.pendingNotifs = nil
	c.firstPendingAt = time.Time{}
}

func (c *workerBgController) resetOnChildChangeLocked() {
	if c == nil {
		return
	}
	c.cancelAutoPokeLocked()
	clear(c.tasks)
	if c.rt != nil && c.rt.workerMeta != nil {
		c.rt.workerMeta.BgTaskCount = 0
		c.rt.workerMeta.BgTasks = nil
	}
}

func truncateBgField(s string, maxLen int) string {
	s = strings.TrimSpace(s)
	runes := []rune(s)
	if len(runes) <= maxLen {
		return s
	}
	return string(runes[:maxLen]) + "..."
}

func buildBgTaskSubagentInfo(tid string, m map[string]interface{}, existing *SubagentInfo) SubagentInfo {
	startedAt := time.Now().UTC()
	if existing != nil && !existing.StartedAt.IsZero() {
		startedAt = existing.StartedAt
	}
	if tsStr := stringField(m, "started_at", "created_at", "timestamp"); tsStr != "" {
		if parsed, err := time.Parse(time.RFC3339, tsStr); err == nil {
			startedAt = parsed
		}
	}
	role := stringField(m, "task_type", "type", "kind")
	if role == "" && existing != nil {
		role = existing.Role
	}
	if role == "" {
		role = "background"
	}
	name := truncateBgField(stringField(m, "description", "name", "title", "summary", "command"), 200)
	if name == "" && existing != nil {
		name = existing.Name
	}
	if name == "" {
		name = "Background task"
	}
	prompt := truncateBgField(stringField(m, "command", "prompt", "description", "summary"), 200)
	if prompt == "" && existing != nil {
		prompt = existing.Prompt
	}
	return SubagentInfo{
		ID:        tid,
		Name:      name,
		Role:      role,
		Prompt:    prompt,
		State:     "running",
		StartedAt: startedAt,
	}
}

func (c *workerBgController) snapshotTasksLocked() []SubagentInfo {
	if c == nil || len(c.tasks) == 0 {
		return nil
	}
	out := make([]SubagentInfo, 0, len(c.tasks))
	for _, info := range c.tasks {
		out = append(out, info)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].StartedAt.Equal(out[j].StartedAt) {
			return out[i].StartedAt.Before(out[j].StartedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func (c *workerBgController) schedulePokeLocked(delay time.Duration) {
	c.pokeGen++
	gen := c.pokeGen
	if c.pokeTimer != nil {
		c.pokeTimer.Stop()
	}
	c.pokeTimer = time.AfterFunc(delay, func() { c.onPokeTimerFired(gen) })
}

func (c *workerBgController) armAutoPokeLocked(notif bgNotificationMeta) {
	now := time.Now()
	c.pendingNotifs = append(c.pendingNotifs, notif)
	if c.firstPendingAt.IsZero() {
		c.firstPendingAt = now
	}
	delay := c.baseQuiet
	if len(c.tasks) > 0 {
		if rem := c.firstPendingAt.Add(c.maxCoalesce).Sub(now); rem < time.Millisecond {
			delay = time.Millisecond
		} else if delay > rem {
			delay = rem
		}
	}
	c.schedulePokeLocked(delay)
}

func (c *workerBgController) handleSystemEvent(gen *workerChildGen, raw map[string]interface{}) {
	if c == nil || c.rt == nil || raw == nil {
		return
	}
	c.rt.mu.Lock()
	defer c.rt.mu.Unlock()
	if *c.rt.curChild != gen || gen.replaced || *c.rt.state == "shutting_down" || *c.rt.state == "exited" {
		return
	}
	subtype, _ := raw["subtype"].(string)
	prevCount := len(c.tasks)

	switch subtype {
	case "background_tasks_changed":
		next := make(map[string]SubagentInfo)
		for idx, item := range parseInterfaceSlice(raw["tasks"]) {
			m, ok := item.(map[string]interface{})
			if !ok {
				continue
			}
			if boolField(m, "ambient") || boolField(m, "off_host") || isTerminalBgTaskStatus(stringField(m, "status")) {
				continue
			}
			tid := stringField(m, "task_id", "id")
			if tid == "" {
				tid = "anon_" + strconv.Itoa(idx)
			}
			var prev *SubagentInfo
			if existing, ok := c.tasks[tid]; ok {
				cp := existing
				prev = &cp
			}
			next[tid] = buildBgTaskSubagentInfo(tid, m, prev)
		}
		c.tasks = next
		if prevCount > 0 && len(c.tasks) == 0 && *c.rt.state == "idle_warm" {
			if *c.rt.idleTimer != nil && c.rt.idleTTL > 0 {
				(*c.rt.idleTimer).Reset(c.rt.idleTTL)
			}
			if len(c.pendingNotifs) > 0 {
				c.schedulePokeLocked(c.baseQuiet)
			}
		}

	case "task_started":
		if boolField(raw, "is_backgrounded") && !boolField(raw, "ambient") && !boolField(raw, "off_host") {
			if tid := stringField(raw, "task_id"); tid != "" {
				var prev *SubagentInfo
				if existing, ok := c.tasks[tid]; ok {
					cp := existing
					prev = &cp
				}
				c.tasks[tid] = buildBgTaskSubagentInfo(tid, raw, prev)
			}
		}

	case "task_notification":
		tid := stringField(raw, "task_id", "id")
		if tid != "" {
			delete(c.tasks, tid)
		}
		if prevCount > 0 && len(c.tasks) == 0 && *c.rt.state == "idle_warm" && *c.rt.idleTimer != nil && c.rt.idleTTL > 0 {
			(*c.rt.idleTimer).Reset(c.rt.idleTTL)
		}
		if *c.rt.state == "idle_warm" && *c.rt.activeTurn == nil && !boolField(raw, "ambient") && stringField(raw, "reason") != "worker_restart" {
			c.armAutoPokeLocked(bgNotificationMeta{
				TaskID:  tid,
				Status:  stringField(raw, "status"),
				Summary: stringField(raw, "summary"),
			})
		}
	}

	if len(c.tasks) != prevCount || subtype == "background_tasks_changed" || subtype == "task_started" {
		c.rt.workerMeta.BgTaskCount = len(c.tasks)
		c.rt.workerMeta.BgTasks = c.snapshotTasksLocked()
		c.rt.workerMeta.UpdatedAt = time.Now().UTC()
		c.rt.saveMeta()
		c.rt.notifyWatchersLocked()
	}
}

func (c *workerBgController) handleTurnContent(gen *workerChildGen) {
	if c == nil || c.rt == nil {
		return
	}
	c.rt.mu.Lock()
	defer c.rt.mu.Unlock()
	if *c.rt.curChild != gen || gen.replaced || *c.rt.state != "idle_warm" || *c.rt.activeTurn != nil {
		return
	}
	c.cancelAutoPokeLocked()
	_ = c.openSyntheticBgTurnLocked("")
}

func (c *workerBgController) onPokeTimerFired(myGen uint64) {
	if c == nil || c.rt == nil {
		return
	}
	c.rt.mu.Lock()
	if myGen != c.pokeGen || len(c.pendingNotifs) == 0 || *c.rt.state != "idle_warm" || *c.rt.activeTurn != nil {
		c.rt.mu.Unlock()
		return
	}
	g := *c.rt.curChild
	if g == nil || g.stdinPipe == nil {
		c.cancelAutoPokeLocked()
		c.rt.mu.Unlock()
		return
	}
	now := time.Now()
	if len(c.tasks) > 0 && !c.firstPendingAt.IsZero() && now.Sub(c.firstPendingAt) < c.maxCoalesce {
		delay := c.baseQuiet
		if rem := c.firstPendingAt.Add(c.maxCoalesce).Sub(now); delay > rem {
			delay = rem
		}
		if delay < time.Millisecond {
			delay = time.Millisecond
		}
		c.schedulePokeLocked(delay)
		c.rt.mu.Unlock()
		return
	}
	c.cancelAutoPokeLocked()
	if g.acp != nil {
		if err := c.openSyntheticBgTurnLocked(BgAutoPokePrompt); err != nil {
			c.rt.mu.Unlock()
			return
		}
		turn := *c.rt.activeTurn
		c.rt.mu.Unlock()
		go g.acp.runPromptTurn(turn, BgAutoPokePrompt)
		return
	}
	sysPrompt := c.rt.workerMeta.SystemPrompt
	if c.rt.workerMeta.IsSupervisor && sysPrompt == "" && c.rt.workerMeta.SessionID != "" {
		sysPrompt = BuildSupervisorSystemPrompt(c.rt.workerMeta.SessionID)
	}
	stdinLine, fErr := formatPersistentStdinTurnWithRegistry(c.rt.reg, agent.PersistentTurnInput{
		Agent:        c.rt.workerMeta.Agent,
		SessionID:    c.rt.workerMeta.SessionID,
		NativeID:     c.rt.workerMeta.NativeID,
		Prompt:       BgAutoPokePrompt,
		SystemPrompt: sysPrompt,
		IsSupervisor: c.rt.workerMeta.IsSupervisor,
		IsFirstTurn:  false,
	})
	if fErr != nil {
		c.rt.mu.Unlock()
		return
	}
	if err := c.openSyntheticBgTurnLocked(BgAutoPokePrompt); err != nil {
		c.rt.mu.Unlock()
		return
	}
	c.rt.mu.Unlock()
	g.writeLine(stdinLine)
}
