# Ackbar Daemon Engine (`ackbard`)

## 1. Responsibilities

The `ackbard` daemon is the central backend running on every monitored machine (local workstation and remote compute servers).

### Key Subsystems:
1. **HTTP Control Plane:** Exposes REST endpoints for session listing, lifecycle controls (`kill`, `restart`, `move`, `rename`, `delete`), host management, project node creation, and standalone commands (`shell`, `config`, `clear`, `compact`, `inspect`, `diff`, `rewind`). Hardened with local origin validation (`isTrustedLocalOrigin`) blocking cross-origin mutating requests with `403 Forbidden`.
2. **Web Dashboard & PWA Frontend:** Serves an embedded desktop/mobile Web GUI with tabs, real-time live terminal emulation (`xterm.js`), and collapsible project trees.
3. **PTY WebSocket Multiplexer (`/v1/sessions/pty`):** Attaches in-place to running tmux panes using binary WebSocket frames and bidirectional keepalive heartbeats. Resizing is deduplicated so the agent only gets `SIGWINCH` on real size changes (see [PTY Terminal Sizing](#pty-terminal-sizing-v1sessionspty)).
4. **Hook Ingestion Engine:** Ingests live telemetry hooks from agents (`/v1/hooks/<agent>`). Responses are sent immediately (`200 OK`) after synchronously reserving a slot in a per-session FIFO queue (`reserveSessionHook` keyed by `agent:nativeID`), ensuring asynchronous processing strictly preserves arrival order and prevents out-of-order `PostToolUse` or `PreToolUse` hooks from clobbering `Stop` (`StateIdle`) or `PermissionRequest` (`StateBlocked`) transitions.
5. **SSE Broadcaster (`/v1/events`):** Streams real-time updates to connected Web and Mobile clients over `/v1/events`. Flushes HTTP response headers immediately upon connection and emits periodic `: keepalive\n\n` comments (`20s` default, configurable via `Server.SetEventsKeepaliveInterval` in [`server.go`](../internal/daemon/server.go)) to keep client connections alive.
6. **SQLite Persistence:** Stores session state, activity history, and logical tree hierarchies in `~/.config/ackbar/ackbard.db` (CGO-free pure Go SQLite).
7. **Built-in Self-Rotating Logger:** Automatically writes, caps (10MB), and daily-rotates daemon logs in `~/.config/ackbar/logs/` with 7-day automatic retention pruning.
8. **Background Session Scanner:** Periodically inspects `tmux list-panes` and on-disk conversation directories ([`session_scanner.go`](../internal/daemon/session_scanner.go)) to reconcile sessions, reconstruct orphaned managed tmux sessions, and supervise Ackbar-managed agent sessions.

### Modular Daemon File Layout (`internal/daemon/`)
* **`server.go`:** Core `Server` struct (`NewServerWithPlugins`), HTTP `Mux()` route registration, token `authMiddleware`, CORS wrapper, SSE `/v1/events` broadcaster with immediate header flush and `: keepalive\n\n` heartbeat (20s default), background loop, version/settings/shutdown handlers, and normalized OS hostname fallback (`DefaultSystemHostName`).
* **[`server_schema.go`](../internal/daemon/server_schema.go):** Serves machine-readable CLI, HTTP, and MCP schemas (`GET /v1/schema`) via [`internal/schema`](../internal/schema/schema.go).
* **[`server_update.go`](../internal/daemon/server_update.go):** Fleet (`/v1/update`) and host (`/v1/hosts/update`) SSE progress streams (`UpdateProgressEvent`), preflight step counts, `(goos, goarch)` compile deduplication.
* **`server_hooks.go`:** Hook ingestion (`/v1/hooks/<agent>`), per-session FIFO serialization (`reserveSessionHook`), managed-only resolution, spawning adoption, in-place `/clear` / `/reset` rotation, pure-headless `Cwd` preservation, parent-block preservation across subagent hooks, and subagent tracking.
* **`server_sessions.go`:** Session listing, maintenance purge, remote-host proxy resolution (`resolveSessionOrProxy`), lifecycle control actions (`/v1/sessions/control`), session configuration (`PATCH /v1/sessions/{id}/config` with `normalizeModelInput`), interactive response dispatch (`applyInteractiveResponse`, `/v1/sessions/respond`), mode switching between headless and tmux (`/v1/sessions/take-wheel` and `/v1/sessions/switch-headless`), session spawn (`/v1/sessions/spawn`), and meta-routing (`/v1/meta/resolve`).
* **`server_suggestions.go`:** Slash (`/` via builtins, `agent.CommandCatalog`, workspace/skills), file (`@`, 10s cache, `git ls-files`/`WalkDir` pruned via `IsProtectedHomeWalkDir`), and model suggestions (`GET /v1/sessions/{id}/suggestions`, 5m Antigravity cache).
* **`server_chat.go`:** Headless/tmux prompt submission (`/v1/sessions/prompt` with `delay_seconds`, `deliver_at`, inline `/delay <duration> <prompt>` scheduling, and `client_turn_id` deduplication), prompt queue management (`GET`/`DELETE`/`POST` `/v1/sessions/prompt/queue` with `action: send_now`), `scheduled_prompts` SQLite persistence, SSE chat streaming (`/v1/sessions/chat/stream`), turn cancellation, automated session handover (`/v1/sessions/handover`), and transcript endpoints.
* **`transcript_cache.go`:** Bounded transcript cache (128 entries) with `(size, mtimeNano)` validation, `claude.ParseJSONLWithToolNames` / `AsIncrementalTranscript` delta parsing, and 3s subagent cache.
* **`prompt_dedup.go`:** Bounded in-memory LRU prompt deduplication cache (512 entries, 10m TTL) tracking in-flight reservations and committed status for idempotent `client_turn_id` submissions.
* **`headless.go`, [`headless_env.go`](../internal/daemon/headless_env.go), `headless_persistent.go`, `headless_plugin.go`, `headless_spool.go`, `headless_errors.go`:** Headless coordinator, worker env scrubbing, warm worker and one-shot `agent.HeadlessDriver` turn dispatch, stream error tracking, and monotonic NDJSON turn spooling.
* **`headless_worker.go`, `headless_config.go`, `headless_mcp_fingerprint.go`, `headless_worker_ipc.go`:** Detached `--headless-worker` process, persistent stdio stream loop, configuration and normalized MCP fingerprinting, and Unix socket RPC.
* **`headless_acp_*.go`:** Persistent ACP stdio runtime (`worker`, `turn`, `ipc`, `bridge`, `runner`, `rewind`) for `HeadlessModeACP` plugins.
* **`headless_control.go`, `headless_control_codec.go`, `headless_control_runner.go`:** Stdio control gate parsing, `blocked_control` state tracking, and in-place `control_response` dispatch.
* **`headless_bg_tasks.go`, `headless_bg_turn.go`, `headless_bg_watch.go`:** Warm background task tracking, debounced `turn_bg_*` auto-poke synthesis, and `watch_worker` IPC streaming.
* **`headless_commands.go`:** Inline shell execution (`POST /v1/sessions/{id}/shell`), directory validation (`/add-dir`), in-place conversation rotation, `/clear`, `/reset`, and `/compact`.
* **`headless_commands_inspect.go`, `headless_commands_usage.go`:** Allowlisted CLI inspection (`/v1/sessions/{id}/inspect`), git diff inspection (`/v1/sessions/{id}/diff`), and transcript token/cost metrics (`computeTranscriptContextAndCost`).
* **`headless_model.go`:** Normalizes model IDs via `AsModelCatalog.NormalizeModelID` first, resolves default and workspace models (`AsWorkspaceModelResolver`, `populateResolvedModel`), and caches config file timestamps.
* **[`headless_effort.go`](../internal/daemon/headless_effort.go):** Populates `resolved_effort` (`populateResolvedEffort`) across explicit `effort`, `runtimeEfforts`, transcript tail (post-reset `MetadataUpdatedAt` guard), and `AsEffortResolver` settings.
* **`headless_rewind.go`:** Human turn rewind listing and execution (`/v1/sessions/{id}/rewind`) via `AsSessionRewinder`, transcript cloning, and history seeding.
* **`headless_handover.go`:** Deterministic 4-point handover briefing synthesis and headless context compaction.
* **`headless_auth_detect.go`, `headless_auth_broker.go`, `headless_auth_flow.go`:** Detects `BlockAuth`, resolves allowlisted `CLIInspector` (`auth_login`, `mcp_login`) commands, relays callbacks, and auto-resumes sessions.
* **`server_mcp_status.go`:** Inspects configured MCP servers, probes compiled plugin authentication status, and caches status responses with 10s TTL.
* **`headless_reattach.go`, `headless_recovery.go`, `headless_stream_replay.go`:** Daemon reboot worker adoption, crashed-spool finalization, socket re-attachment, and gapless SSE replay (`?after_seq`, `Last-Event-ID`).
* **[`session_done.go`](../internal/daemon/session_done.go):** Manual `Done` runtime cleanup, process teardown, spool pruning, `auto_done` and `auto_archive` sweeps, and session filter parsing.
* **`sleep_inhibitor.go`:** Cross-OS POSIX idle-sleep inhibitor (`caffeinate` / `systemd-inhibit`) active during running headless turns.
* **`service_isolation.go`:** Sets `KillMode=process` (systemd) and `AbandonProcessGroup` (launchd); provides worker-safe `ackbard` signaling helpers.
* **`rate_limit.go`:** Rate-limit reset timestamp parsers (pipe-delimited epoch, relative durations, 12h/24h/month clock times with past rollover and +1m safety buffer) and `/delay` duration/slash-command parsers.
* **`server_subagents.go`:** Subagent discovery endpoint (`/v1/sessions/subagents`), `effectiveRunningSubagents` live count aggregation, and in-memory/disk subagent lifecycle reconciliation.
* **`server_accounts.go`:** Multi-account profile management (`/v1/accounts`), agent discovery (`/v1/agents/discovery`), provider catalog (`/v1/providers`), and fleet propagation.
* **`server_hosts.go` & `daemon_restart.go`:** Remote host health tracking, SSH target resolution, host CRUD (`/v1/hosts`), remote platform binary prepare/deploy helpers, service-manager-aware restart scripts, and resilient SSH tunnel management (`/v1/hosts/reconnect`, `ensureHostTunnels`).
* **`server_projects.go`:** Workspace document discovery (`/v1/documents`, pruned via `IsProtectedHomeWalkDir`), tree node CRUD and move (`/v1/nodes`), project creation (`/v1/projects/create`), worktree/path normalization, and VS Code URI launching (`/v1/editor/open`).
* **`server_workspaces.go` & `db_workspaces.go`:** 3-level hierarchy (`workspaces` → `projects` → `subprojects` with `subpath`), CRUD endpoints, transactional rename cascades, `BackfillHierarchyGitURLs`, and LWW peer sync.
* **[`managed_workspace.go`](../internal/daemon/managed_workspace.go):** Resolves managed checkouts under `workspaces_root`, runs `git clone --` with credential redaction, and enforces symlink containment.
* **`tcc_guard.go`:** Prunes `$HOME` TCC-protected containers (`Library`, `Pictures`, `Music`, `Movies`, `Desktop`, `Documents`, `Downloads`, `Public`, `.Trash`) and media bundles (`*.photoslibrary`, `*.photolibrary`, `*.aplibrary`, `*.musiclibrary`, `*.tvlibrary`, `*.theater`) during directory walks.
* **[`files.go`](../internal/daemon/files.go), [`files_resolve.go`](../internal/daemon/files_resolve.go), [`files_resolve_artifacts.go`](../internal/daemon/files_resolve_artifacts.go):** File serving (`/v1/files/content`), opening (`/v1/files/open`), batch existence checks (`/v1/files/exists`), `X-Ackbar-Proxied` loop guard, and path resolution.
* **`server_tasks.go` & `task_scope.go`:** Task CRUD (`/v1/tasks`), canonical project node scope resolution (`resolveTaskNodeScope`), task moves, and subproject normalization.
* **`server_notes.go` & `db_notes.go`:** Keep-style scratchpad notes & structured checklists CRUD (`/v1/notes`), server-side input bounds validation, `notes_changed` SSE broadcasts, and LWW peer replication.
* **`server_deliverables.go`, `db_deliverables.go`, `deliverables_retro.go`:** Task deliverable endpoints (`/v1/deliverables`, `/v1/retros`, `/v1/retros/analyzed`, `/v1/tasks/deliverable`), `<fill:` stub validation, rune-safe cursor pagination, auto-ingested `.retro.md` & `run-state.json` parsing, and LWW deliverable replication.
* **`server_sync.go`:** Uniform 3-way Last-Write-Wins (LWW) peer-to-peer sync engine (`/v1/sync/state`, `/v1/sync/push`, `/v1/nodes/paths`) and background delta reconciliation.
* **`session_scanner.go`:** Liveness verification (`verifySessionLiveness`, preserving headless blocks across `IsBlockedControl`, `HasInteractiveBlock`, and a 5s hook-block grace) and background session scanner (`scanObservedSessions` decomposed into `refreshExistingSessions`, `scanTmuxPanes` with orphaned managed session reconstruction, `reconcileAntigravityTmuxSession` preserving hierarchy IDs, and `scanDiskSessions` for managed sessions).
* **`telemetry_tasks.go` & `workflow_watcher.go`:** Monotonic workflow node (`N0`–`N15`) and task/workstream status synchronization (`SyncSessionTaskWorker` keeping idle sessions with `running_subagents > 0` `active`, `IngestBoundTaskTelemetry`), canonical pillar substatus normalization (`normalizeTaskStatusAndSubstatus`), single active worker enforcement per `(task_id, repo_node_path)`, and `dev-workflow` watcher (`IngestDevWorkflowRuns` scanning `~/.claude/dev-workflow-runs/*.json` in update-only mode for non-`DONE` tasks plus standalone `.retro.md` runs with `task_id = ""` and no `<fill:` stubs, without auto-creating tasks).
* **`ntfy.go`:** `ntfy.sh` push notification dispatcher for PR/Plan Review transitions (`REVIEW`) and Task/Session blockers (`StateBlocked` / `substatus == "blocked"`), emitting `ackbar://` mobile deep-links, Ackbar notification icons, session-title + group-path subtitles, test notification dispatch (`POST /v1/notifications/test`), and fleet-wide `ntfy` settings propagation.
* **`provisioner.go`:** Agent configuration provisioner injecting MCP servers, skills, and rules (including macOS home-search safety rule), delegating plugin agents via `agent.Provisioner` and `internal/agentutil`.
* **`agent_claude.go`, `agent_default.go`:** Legacy `AgentAdapter` implementations (`ACKBAR_LEGACY_AGENTS` restores `ClaudeAgentAdapter`); Antigravity, Claude Code, Codex, Grok, and OpenCode run via [`registry.go`](../internal/agents/registry.go) and `provider_bridge.go`.

---

## 2. API Endpoints Reference

| Method | Endpoint | Description |
| :--- | :--- | :--- |
| `GET` | `/healthz` | Unauthenticated health check returning `{"status":"ok","service":"ackbard"}`. |
| `GET` | `/v1/version` | Returns current daemon version, canonical host name, and display name. |
| `GET` | `/v1/schema` | Returns machine-readable JSON schema (`?scope=all|cli|http|mcp`, `?pretty=true`) covering `ackbar` CLI commands, `ackbard` HTTP routes, and MCP tools. |
| `GET` | `/v1/sessions` | Returns sessions with unread state, `resolved_model`, and `resolved_effort` (`?federated=true`, `?include_archived=false`, `?include_done=false`; filters default `true` and forward to peers). |
| `GET` | `/v1/events` | SSE stream sending initial snapshot (`?initial`, `?include_archived`, `?include_done`, default `true`; `?initial=false` emits `: ready\n\n`) and live mutations with `: keepalive\n\n` heartbeats (20s default). |
| `POST` | `/v1/sessions/prompt` | Submits prompt to headless or tmux session (supports `delay_seconds`, `deliver_at`, and idempotent `client_turn_id` deduplication). |
| `POST` | `/v1/sessions/prompt/queue/resume` | Unpauses a session's headless prompt queue and dispatches the next queued prompt if idle. |
| `POST` | `/v1/sessions/cancel` | Cancels an active headless turn (or proxies to remote host) and transitions the session to `StateIdle`. |
| `GET` | `/v1/sessions/chat/stream` | SSE stream for real-time turn text, thoughts, subagents, and keepalive heartbeats (supports `?after_seq=<n>`, `?turn_id=<id>`, and `Last-Event-ID`). |
| `GET` | `/v1/sessions/pty` | WebSocket endpoint streaming interactive PTY data to `xterm.js`. |
| `POST` | `/v1/sessions/spawn` | Spawns an agent (`tmux` or `headless`; coerces non-headless to `tmux`) with RFC 4122 UUIDv4; resolves managed checkouts, hierarchy IDs/`node_path` from `cwd` (deferred under `auto` routing), `agent` (`agent` → workspace `default_agent` → `fallback_agent` → supervisor `claude-code`), and `agent_accounts`. |
| `POST` | `/v1/sessions/bind-supervisor` | Auto-binds a Supervisor session (`is_supervisor = true`) to a logical project `node_path` and `title` on Turn 1, broadcasting SSE and LWW sync. |
| `POST` | `/v1/meta/resolve` | Derives host, agent (preferring workspace `default_agent` over session history), group, and existing session match from prompt via Jev AI / heuristics. |
| `POST` | `/v1/hooks/{agent}` | Ingests agent lifecycle and tool hook events with in-place `/clear` rotation detection. |
| `POST` | `/v1/sessions/control` | Executes control actions: `resume`, `restart`, `kill`, `move`, `rename`, `delete`, `handover`, `later`, `unlater`, `done`, `active`, `update_config`, `respond`. |
| `POST` | `/v1/sessions/respond` | Dispatches interactive answers, permission decisions, or `dismiss` actions (accepts optional `request_id`; returns `409 Conflict` on stale or mismatched blocks). |
| `PATCH` | `/v1/sessions/{id}/config` | Updates `model`, `effort`, `permission_mode`, `yolo_mode`, and `extra_dirs`; normalizes model labels and resets on `""`/`"default"`. |
| `POST` | `/v1/sessions/{id}/shell` | Executes shell command in session CWD via `/bin/sh -c` (30s timeout, 128KB cap, `-pgid` kill). |
| `POST` | `/v1/sessions/{id}/clear` | Rotates conversation context in-place to `Conv N+1` while preserving session configuration. |
| `POST` | `/v1/sessions/{id}/compact` | Triggers context compaction (native stream-json turn for Claude, daemon rotation for Antigravity). |
| `GET` | `/v1/sessions/{id}/inspect` | Runs allowlisted CLI inspection (`kind=plugins|agents|doctor|context|cost`), computes token metrics, and populates `resolved_model` and `resolved_effort`. |
| `GET` | `/v1/sessions/{id}/diff` | Returns working directory Git status, diffstat, and unified diff (`GIT_OPTIONAL_LOCKS=0`). |
| `GET` | `/v1/sessions/{id}/rewind` | Lists human turn checkpoints available for conversation rollback. |
| `POST` | `/v1/sessions/{id}/rewind` | Rolls back session via transcript clone, history seed, or native ACP (`acp_native`; `cancel: true` cancels rewind). |
| `GET` | `/v1/sessions/{id}/suggestions` | Returns `/` command/skill suggestions (`kind=commands`), `@` relative file path suggestions (`kind=files&q=...`), or agent-aware model options (`kind=models&q=...`). |
| `POST` | `/v1/sessions/handover`| Initiates automated session handover, briefing extraction, and context rotation. |
| `POST` | `/v1/sessions/mark-read` | Marks a session as read (`is_unread = false`), clearing visual unread cues. |
| `GET` | `/v1/sessions/transcript`| Retrieves conversation transcript with turn spool synthesis (`format=ndjson` with `tail`/`before`/`limit`, `include_subagents`, `max_chars`, `offset`, `char_offset`, `role`, gzip, tmux fallback). |
| `POST` | `/v1/uploads` | Uploads allowed images (including `HEIC`/`HEIF`), `PDF`, text/HTML, and XML/JSON/YAML/CSV attachments to `/tmp/ackbar-uploads/` ([`upload.go`](../internal/daemon/upload.go)). |
| `GET` | `/v1/settings` | Returns daemon settings (`host_name`, `display_name`, `workspaces_root`, auto-done thresholds, `later_collapsed_by_default`, `hide_session_tabs`, `web_theme`, `web_chat_width`, handover, `ntfy_*`). |
| `POST` | `/v1/settings` | Updates and persists daemon settings in SQLite; propagates changed lifecycle settings (`auto_done_*`, `auto_archive_*`) fleet-wide with LWW catch-up via `/v1/sync/state` (and supports `propagate_ntfy: "true"` for `ntfy_*`). |
| `POST` | `/v1/notifications/test` | Dispatches an immediate test push notification to `ntfy.sh` (or custom server) to verify mobile/desktop configuration. |
| `GET` | `/v1/nodes` | Returns configured logical tree nodes and custom groups with host paths (supports `?federated=true`). |
| `POST` | `/v1/projects/create` | Creates a new logical project node or pure category subgroup. |
| `POST` | `/v1/nodes/move` | Moves a logical group node to a new tree path. |
| `DELETE`| `/v1/nodes` | Deletes a logical group node from the database. |
| `GET` | `/v1/nodes/paths` | Returns registered host execution paths (`node_host_paths`) for tree nodes. |
| `POST` | `/v1/nodes/paths` | Registers or updates a host-specific project execution path (`node_host_paths`) for a node. |
| `GET/POST` | `/v1/workspaces` | Lists workspaces (with nested projects/subprojects by default) or creates a workspace with optional `default_agent` and `agent_accounts`. |
| `GET/PUT/DELETE` | `/v1/workspaces/{id}` | Reads, updates/cascade-renames, or cascade soft-deletes a workspace and syncs to peers. |
| `GET/POST` | `/v1/workspaces/{id}/projects` | Lists or creates projects under a workspace. |
| `GET/PUT/DELETE` | `/v1/projects/{id}` | Reads, updates/cascade-renames, or cascade soft-deletes a project. |
| `GET/POST` | `/v1/projects/{id}/subprojects` | Lists or creates optional subprojects (supporting `git_url` and monorepo `subpath`) under a project. |
| `GET/PUT/DELETE` | `/v1/subprojects/{id}` | Reads, updates/cascade-renames, or soft-deletes a subproject. |
| `GET` | `/v1/hosts` | Returns registered local and remote compute hosts. |
| `GET` | `/v1/hosts/utilization` | Returns multi-day fleet host load summaries and 24h hourly utilization metrics (`?days=`, `?host=`). |
| `POST` | `/v1/hosts/update` | Upgrades and restarts `ackbard` on a target remote host; streams `UpdateProgressEvent` SSE when `?stream=true` or `Accept: text/event-stream` is set. |
| `GET` | `/v1/documents/content` | Returns workspace or session document content as JSON (`{"path", "content"}`; `path`, `session_id`, `cwd`, `host`; proxies remote hosts; 10MB cap). |
| `POST` | `/v1/maintenance/purge` | Purges cached sessions from SQLite and title cache, re-scans live sessions, and preserves `node_path` mappings. |
| `GET` | `/v1/tasks` | Returns tasks across all projects with associated workers, external refs, and deliverable headers (`has_content_md: true`, omitting inline `content_md`). Supports `?federated=true` and `?reconcile_prs=true` (on-demand GitHub PR state check via `gh pr view`). |
| `POST` | `/v1/tasks` | Creates or updates a task; resolves canonical tree scope, clears subprojects on move, and auto-marks bound worker sessions `Done` on `DONE`. |
| `DELETE` | `/v1/tasks` | Soft-deletes a task (`deleted_at = now`) and cascades cleanup across workers, workstreams, external refs, and deliverables for LWW peer sync. |
| `GET` | `/v1/notes` | Returns non-deleted workspace-scoped notes ordered by `pinned DESC, updated_at DESC` (`?include_archived=true`, `?federated=true`, `?workspace_id=<id>`, `?project_id=<id>`). |
| `POST` | `/v1/notes` | Idempotently creates or updates a note (UUIDv4 `id`, `workspace_id` / optional `project_id` validation and auto-derivation), broadcasts `notes_changed`, and syncs LWW delta. |
| `DELETE` | `/v1/notes` | Soft-deletes a note (`?id=<id>`, `deleted_at = now`), broadcasts `notes_changed` SSE, and replicates tombstone to peers. |
| `POST` | `/v1/tasks/event` | Ingests structured lifecycle events (`agent_blocked`, `agent_unblocked`, etc.) for explicitly bound tasks. |
| `POST` | `/v1/tasks/propose` | Records explicit agent-discovered work proposals (`propose_task`) into the `NEW` inbox column with duplicate detection and canonical `tree_nodes` scoping. |
| `GET` | `/v1/tasks/deliverable` | Lazily fetches a single deliverable (`?id=<id>` or `?deliverable_id=<id>`) including its full `content_md` payload on demand. |
| `POST` | `/v1/tasks/deliverable` | Attaches design mockups, change briefs, retrospectives, or cloud artifacts to a task (supports `type` alias, auto-title, confined local file auto-reading, and rejects `<fill:` retro stubs with `400`). |
| `GET` | `/v1/deliverables` | Fetches deliverable metadata and full or rune-safe cursor-paginated `content_md` (`/v1/deliverables/{id}` or `?id=...`, `?task_id=...&kind=...`, `max_chars`, `char_offset`). |
| `GET` | `/v1/retros` | Returns compact retrospective summaries and structured `RetroMetrics` without raw `content_md` (`since`, `until`, `node_path`, `repo`, `host`, `agent`, `task_id`, `unanalyzed_only`, `limit`). |
| `POST` | `/v1/retros/analyzed` | Marks specified retrospective `ids` with `analyzed_at` (optional RFC3339, default UTC now) and pushes LWW sync. |
| `POST` | `/v1/tasks/sync-workflow` | Triggers immediate reconciliation of active worker liveness (`SyncSessionTaskWorker`) for explicitly bound tasks. |
| `POST` | `/v1/tasks/merge-pr` | Executes 1-click `gh pr merge --squash` for a task with an open PR and transitions state to `DONE`. |
| `POST` | `/v1/tasks/deduplicate` | Deduplicates duplicate task records in SQLite and returns the deleted count. |
| `GET` | `/v1/sync/state` | Returns delta sync state payload (nodes, host paths, tasks, workstreams, deliverables) since `?since=<timestamp>`. |
| `POST` | `/v1/sync/push` | Ingests and reconciles peer sync payload via 3-way Last-Write-Wins (LWW). |
| `GET` | `/v1/standup` | Deterministic daily standup and weekly retro report generation (grouped by project in Markdown or JSON). |
| `POST` | `/v1/briefings/synthesize` | Generates speech-optimized conversational text briefing (<45s) for voice synthesis. |
| `GET` | `/v1/agents/status` | Returns detected agent runtimes (Claude, Antigravity, Codex, Grok, Claude Desktop) with MCP, skill, rules (`rules_installed`, `rules_version`), and skills repo status. |
| `POST` | `/v1/agents/provision` | Provisions or upgrades Ackbar Tasks MCP, Skill, and global rules into connected agent configs, and optionally syncs skills repo. |
| `POST` | `/v1/agents/skills-repo/sync` | Clones or fast-forward pulls the shared skills repository and runs `./install.sh` (or fallback copy). |
| `POST` | `/v1/mcp` | Streamable HTTP JSON-RPC 2.0 MCP endpoint (`initialize`, `tools/list`, `tools/call`). Resolves local loopback listener to prevent SSRF and hairpinning. |
| `POST` | `/v1/sessions/take-wheel` | Stops any active headless turn and resumes the session in an interactive `tmux` terminal (`engine_type = "tmux"`). |
| `POST` | `/v1/sessions/switch-headless` | Stops the running `tmux` session and switches the session to turn-by-turn headless mode (`engine_type = "headless"`, `tmux_name = ""`). |
| `POST` | `/v1/sessions/auth-tool` | Spawns allowlisted OAuth login process (`plugin:*`, `agent:agy`, or `mcp:*`) for a session with 5m TTL and extracts browser authorization URL. |
| `POST` | `/v1/sessions/auth-callback` | Completes active OAuth flow by relaying callback URL/code to loopback listener (`127.0.0.1:<port>`) or subprocess stdin. |
| `GET` | `/v1/sessions/{id}/mcp-status` | Returns sanitized configured MCP servers and Google Workspace plugin authentication statuses (`10s` TTL cache, `?refresh=1` bypass). |
| `POST` | `/v1/sessions/summarize-speech` | On-demand speech summarizer with 2-level caching (in-memory + SQLite `speech_summaries`), headless Haiku synthesis ($0 flat OAuth), optional cloud API, and pure-Go structural AST fallback. |
| `GET` | `/v1/sessions/voice-bridge` | WebSocket endpoint streaming 16kHz mic PCM upstream, 24kHz default speaker PCM downstream (per status `sample_rate`), and JSON control frames. |
| `GET` | `/v1/sessions/voice-bridge/status` | Returns current voice bridge connection status and active state. |
| `POST` | `/v1/update` | Upgrades local and remote hosts (deduplicated per `(goos, goarch)`), defers local restart during active turns, and streams SSE (`?stream=true` / `Accept: text/event-stream`). |
| `POST` | `/v1/shutdown` | Gracefully shuts down daemon (supports `?drain=true` to defer restart until active headless turns complete). |
| `GET` | `/v1/files/content` | Streams file content (`path`, `session_id`, `cwd`, `download`, optional `v`) with `Cache-Control: private, no-cache`, strong `ETag`, conditional proxy forwarding (`If-None-Match`, `If-Modified-Since`), sandbox CSP on `SVG`/`HTML`/`HTM`/`XML`, and attachment disposition on uploaded `HTML`/`HTM`/`XML` ([`files.go`](../internal/daemon/files.go)). |
| `POST` | `/v1/files/open` | Launches local or staged remote file in default application or VS Code (supports `path`, `session_id`, `cwd`, `app`). |
| `POST` | `/v1/files/exists` | Batch-checks up to 100 candidate paths (`paths`, `session_id`, `host`, `cwd`), returning `existing` and `versions` (`<mtimeNanoHex>-<sizeHex>`, `omitempty`); proxies remote hosts (`X-Ackbar-Proxied: 1`) and omits missing or sensitive entries ([`files.go`](../internal/daemon/files.go)). |

### PTY Terminal Sizing (`/v1/sessions/pty`)

Each WebSocket gets its own attach PTY running `tmux attach-session` (local) or single-invocation `ssh -t -- <target> <script>` (remote), started at client `cols`/`rows` query parameters.

* **Single-SSH Remote Attach:** Remote PTY attach combines session validation, creation, and `exec tmux attach-session` in one SSH command, eliminating redundant handshake round-trips.
* **Pre-attach:** the daemon sets `mouse on` and `window-size latest` (both the session option and the window option). It never calls `resize-window`: that silently switches the window to `window-size manual` and sizes it to the full client height, hiding the bottom row behind the status line. Re-asserting `latest` on every attach also heals sessions left in `manual` mode by older builds.
* **OSC 8 Hyperlinks:** [`EnsureHyperlinksFeature`](../internal/tmux/tmux.go) and [`buildRemotePTYAttachArgs`](../internal/daemon/pty.go) idempotently append `,xterm-256color:hyperlinks` to `terminal-features` on tmux 3.4+.
* **Resize messages** (`{"type":"resize","cols":C,"rows":R}`) only call `TIOCSWINSZ` on the attach PTY. The tmux client forwards the new size and `window-size latest` makes the window follow it. No `tmux` or `ssh` subprocess runs per resize.
* **Deduplication:** a resize whose size matches the last applied size (seeded with the start size), or that is below 10×4, is dropped (`ptyResizeTracker` in `internal/daemon/pty.go`). Resize messages are always consumed and never written to the terminal.
* **Scroll control messages** (`{"type":"scroll","direction":"up"|"down"|"page_up"|"page_down"|"bottom","lines":N}`) execute `tmux` copy-mode scroll actions (`copy-mode -e` / `copy-mode -eu`, `send-keys -X -N <lines> scroll-up|scroll-down`, `send-keys -X page-down`, and `copy-mode -q` when `scroll_position == 0` or `bottom`) on the target local or remote SSH `tmux` session (`performTmuxScroll` in `internal/daemon/pty.go`), allowing mobile clients to scroll `tmux` history smoothly without fighting the alternate screen buffer.

> **Why this matters:** every window size change delivers `SIGWINCH` to the agent. Antigravity answers each `SIGWINCH` by clearing the screen and scrollback and reprinting its whole conversation. Claude Code only repaints its live region, so redundant resizes are invisible there. Clients must therefore never resize, or send redraw keystrokes such as Ctrl+L, unless the size really changed.

When several clients with different sizes are attached to one session (web, mobile), the window still resizes whenever a different client becomes the latest active one. That is inherent to `window-size latest`. A client becomes "latest" through a keystroke or a real size change. Merely viewing it does not count. So after typing on mobile, switching back to an unchanged web tab keeps the mobile-sized window (cropped or letterboxed) until the first keystroke or browser resize in that tab. This is deliberate: the old behaviour forced `resize-window` on every tab activation, which caused the Antigravity replay described above.

### Headless Execution Engine (`internal/daemon/headless.go`)

Headless sessions (`engine_type = "headless"`, `tmux_name = ""`) execute turns through detached worker processes (`ackbard --headless-worker`) without allocating a `tmux` session:

* **Warm Persistent Worker (`Setsid: true`):** Spawns detached `ackbard --headless-worker --worker-spec <path> --idle-ttl <dur>` keeping child CLI and MCP servers warm.
* **Registry-First Persistent Dispatch ([`headless_persistent.go`](../internal/daemon/headless_persistent.go), [`headless_plugin.go`](../internal/daemon/headless_plugin.go)):** Routes `AsPersistentHeadless` plugins through warm workers (`FormatStdinTurn`, `SupportsStdioControl`, `FormatSetModel`, `ConfigFingerprintWithRegistry`), keeping legacy Claude fallback under `ACKBAR_LEGACY_AGENTS`.
* **Broadcast Pointer & Init Invariants:** [`recordTurnActive`](../internal/daemon/headless_persistent.go) preserves caller `*Session` for in-place `sess.ID` adoption while cloning snapshots for `broadcast`; [`dispatchPluginStreamLine`](../internal/daemon/headless_plugin.go) runs `onAntigravityInit` before `onModelDetected`.
* **Unix Domain Socket RPC ([`headless_worker_ipc.go`](../internal/daemon/headless_worker_ipc.go)):** Communicates over `0600` sockets (`~/.config/ackbar/run`); supports `status`, `send_turn`, `set_model`, `set_config`, `restart_child`, `answer_control`, `acp_rewind_*`, `watch_worker`, `subscribe`, `cancel`, `shutdown`.
* **Worker Sidecar Isolation:** Persists `w_<workerID>.worker.json` (`bg_task_count`, `pending_control`) and `turn_<id>.meta.json` (`Status: "blocked"`, `pending_control`) with `0600` permissions.
* **Monotonic Turn Spool (`turn_<id>.ndjson`):** Sequenced events stream to disk atomically with `0600` permissions. Pre-writes `seq: 1` (`turn_start`) before provider output arrives.
* **Idle-Warm Lifetime & Holds ([`headless_worker.go`](../internal/daemon/headless_worker.go), [`headless_bg_tasks.go`](../internal/daemon/headless_bg_tasks.go)):** `65m` default TTL (`ACKBAR_HEADLESS_IDLE_TTL`); `BgTaskCount > 0` or `BlockRateLimit` extends hold up to `6h`.
* **Warm Background Tracking ([`headless_bg_tasks.go`](../internal/daemon/headless_bg_tasks.go)):** Tracks `background_tasks_changed` (replace semantics, excluding `ambient`/`off_host`/terminal), `task_started`, and `task_notification` (`BgTaskCount`).
* **Synthetic `turn_bg_*` Auto-Poke ([`headless_bg_turn.go`](../internal/daemon/headless_bg_turn.go), [`headless_bg_watch.go`](../internal/daemon/headless_bg_watch.go)):** Opens `turn_bg_*` spools on unsolicited output or debounced `task_notification` (`600ms`/`3s`, `ACKBAR_BG_POKE_*`); streams via `watch_worker`.
* **Idle-TTL Race Recovery:** If `send_turn` races with idle timeout reap, `HeadlessRunner.RunTurn` automatically respawns a warm worker.
* **Configuration & Model Switching (`ConfigFingerprint`, `ConfigFingerprintWithoutModel`, `MCPFingerprint`):** Live `set_model` (Claude) and `set_config` (ACP) update warm workers in-process; non-live changes call `restart_child`.
* **Active Turn Config Safety:** Mid-turn non-live config changes and active-turn `ConfigFingerprint` mismatches on reattach set `rotateAfterTurn`; `preserveLatestSessionConfigFromDB` prevents stale saves.
* **Gapless SSE Replay & Synthesis:** `/v1/sessions/chat/stream` supports `?after_seq`, `?turn_id`, `Last-Event-ID` (filtering internal `model_detected` events); `/v1/sessions/transcript` synthesizes `in_flight_turn` (`turn_id`, `last_seq`, `active: false` when `blocked` is present, `activity_started_at`, `activity_kind`).
* **Canonical Turn Checklists ([`headless.go`](../internal/daemon/headless.go), [`headless_plugin.go`](../internal/daemon/headless_plugin.go), [`headless_spool.go`](../internal/daemon/headless_spool.go)):** Populates `checklist` and `checklist_cleared` via `AsChecklistExtractor` across `tool_start`, `checklist_update`, `in_flight_turn`, and `/v1/sessions/transcript` messages; seeds pre-turn state via `seedChecklistFromCache`.
* **Startup Re-Attachment & Recovery ([`headless_recovery.go`](../internal/daemon/headless_recovery.go)):** Adopts live workers, silently replays active spools from `maxSeq`, and preserves crashed spools with paused queues.
* **State Authority (`s.headless.IsRunning`):** `HeadlessRunner.IsRunning(sess.ID)` provides the source of truth for turn status. Exit hooks do not flip active turns to `StateIdle`.
* **Runtime Cleanup & Server-Side `auto_done`:** Marking `Done` or `auto_done` sweep stops active workers, kills tmux sessions, prunes spools, and resets runtime state.
* **OS Idle-Sleep Protection (`sleep_inhibitor.go`):** Holds sleep lock only while non-blocked turns run; releases immediately on `idle_warm` or `blocked_control`.
* **Process Teardown & Cross-OS Safety:** Verifies socket `TurnID` before signaling PIDs. Child process-group teardown uses `Setpgid: true` and `> 1` PID/PGID guards.
* **In-Place Restart & Worker Teardown:** `restart` swaps the headless CLI child (`RestartSessionChild`) or respawns the tmux pane (`tmux.RespawnWithEnv`); `take-wheel`, `done`, and `kill` reap warm workers.
* **Daemon Restart Resilience (`InitDB` & Drain Mode):** Updates and `drain=true` shutdowns defer restart until active turns finish; crashed spools stay visible past `10s` in transcripts.
* **Per-Turn Invocation & Conversation Continuity:**
  * **Claude Code:** Runs `claude -p --input-format stream-json --output-format stream-json --verbose --include-partial-messages --permission-prompt-tool stdio`; unwraps `stream_event` envelopes and sends stdin NDJSON `{"type":"user"}`.
  * **Google Antigravity:** Runs `agy --input-format stream-json --output-format stream-json` omitting `-p`. Dispatches turns via stdin NDJSON `{"event":"user","message":{"role":"user","content":"<prompt>"}}`.
  * **xAI Grok:** Runs persistent `grok agent stdio --no-auto-update` via JSON-RPC 2.0 ACP (`HeadlessModeACP`), keeping child and MCP servers warm.
  * **Antigravity Boot Init Handling:** Buffers startup `{"event":"init"}` event until Turn 1 attaches. Migrates temporary spawn ID to canonical conversation ID atomically.
  * **Safe First-Turn Recovery:** Persists prompts only after initial event arrives or process succeeds. Prevents broken resume state on early startup failure.
  * **Initial Prompt on Spawn:** Passing non-empty `prompt` to `POST /v1/sessions/spawn` triggers Turn 1 immediately in background.
  * **Session Configuration:** Passes `--model`, `--effort`, `--add-dir` (locked post-spawn on Grok), and permission flags (`--allow-dangerously-skip-permissions` alongside Claude non-bypass modes).
  * **Interactive Tool Interception ([`headless_control.go`](../internal/daemon/headless_control.go)):** Claude `control_request` and ACP server requests pause in `blocked_control` and resume via `answer_control`.
  * **In-Place Control Gates ([`headless_control_codec.go`](../internal/daemon/headless_control_codec.go), [`headless_control_runner.go`](../internal/daemon/headless_control_runner.go)):** Handles `control_cancel_request`, `keep_alive`, and ACP gates; `ExitPlanMode` resets `"plan"` mode in-place, emitting `control_resolved`.
  * **OAuth Authentication Interception (`BlockAuth`):** Pauses queue on OAuth failure, persists `blocked_meta`, emits `interactive_block`, and auto-resumes on successful callback.
  * **Transactional Prompt Queue (`scheduled_prompts`):** Claims ready prompts (`ClaimReadyPrompt`) and deletes from memory and SQLite only after `RunTurn` or `tmux.SendInput` succeeds.

### SSE Event Stream Keepalive & Prompt Idempotency

* **`/v1/events` Keepalive Heartbeats:** The `/v1/events` endpoint in [`server.go`](../internal/daemon/server.go) flushes HTTP headers immediately upon connection, even with an empty session list; `?initial=false` skips the initial snapshot and emits `: ready\n\n`. It emits periodic `: keepalive\n\n` comments on a configurable atomic interval (`20s` default, configured via `Server.SetEventsKeepaliveInterval`).
* **`POST /v1/sessions/prompt` Idempotency:** Accepts an optional `client_turn_id` string (maximum 128 characters; values exceeding 128 return `400 Bad Request`).
  * **Bounded LRU Cache:** Uses [`prompt_dedup.go`](../internal/daemon/prompt_dedup.go) with a 10-minute TTL and 512 entries keyed by `sessionID + "\x00" + clientTurnID`.
  * **Coalescing & Replay:** In-flight duplicate requests await the initial reservation. Committed duplicates return `200 OK` with `{"status": "running", "deduplicated": true}` (and `queue_depth` when queued) without duplicate execution.
  * **Failure Safety:** Non-200 dispatch errors (`400`/`500`) abort the reservation, enabling clients to retry immediately.

### Transcript Caching & Reverse-NDJSON Streaming (`/v1/sessions/transcript`)

* **Progressive Reverse-NDJSON (`format=ndjson`):** Emits `meta` (`total`, `window_start`, `window_end`, `has_more`) then newest-to-oldest `msg` lines via [`CoalesceTranscriptMessagesForWire`](../internal/daemon/server_chat.go).
* **NDJSON Windowing & Subagents:** Supports post-coalesce `tail`, `before`, and `limit` (default `25`) paging; `include_subagents=false` skips synchronous subagent scans.
* **Early Flush Intervals:** HTTP flusher flushes chunk immediately after `meta` and message indices 0, 5, 24, and total-1.
* **Payload Trimming (`include_formats=false`):** Skips generating heavy ANSI and Markdown strings during JSON serialization to reduce payload size and CPU usage.
* **Response Compression:** Automatically compresses JSON responses larger than 2KB with `gzip` when requested via `Accept-Encoding: gzip`.
* **Bounded In-Memory Cache ([`transcript_cache.go`](../internal/daemon/transcript_cache.go)):** Caches up to 128 parsed transcripts and precomputed checklist seeds (`getCachedTranscriptChecklist`) by `(agent, nativeID, cwd)` with size, mtime, and 128-byte header validation.
* **Incremental Seek-Append (`getCachedTranscript`):** Routes Claude to `claude.ParseJSONLWithToolNames` (seeded `toolNames`) and others to `AsIncrementalTranscript` using [`openRegularFile`](../internal/daemon/headless_model.go), header, and `\n` checks.
* **Pre-Filtered JSONL Parsing:** Skips non-message lines (tool progress, file snapshots) before JSON unmarshaling to prevent memory thrash.
* **Subagent Discovery Cache:** Caches disk-discovered subagents for 3 seconds to avoid repetitive directory scans during active polling.
* **Streaming Proxy Timeout Safety:** Proxied remote transcripts use `ResponseHeaderTimeout: 10s` so streaming NDJSON responses do not terminate prematurely.
* **Pagination & Output Controls ([`transcript_pagination.go`](../internal/daemon/transcript_pagination.go)):** Supports `max_chars` (500–50000, default 10000), `offset`, `char_offset`, and `role=assistant|all`; returns `truncated` and `pagination` metadata.
* **Tmux Capture Pane Fallback:** Captures active pane buffer (up to 500 lines) via `tmux.CapturePane` when transcripts are empty or unwritten.

### Pure-Go Git Branch Resolution & Fast Session Queries

* **Zero-Subprocess Branch Resolution ([`git.go`](../internal/daemon/git.go)):** Resolves `.git/HEAD` and `.git` worktree pointer files in pure Go with a 60-second positive and negative cache.
* **Scan Loop Subprocess Elimination:** Database session scan loops (`GetSession`, `ListSessions`) read pre-persisted `git_branch` columns without invoking subprocesses.
* **Fast Alias Lookup:** SQLite indexes on `native_id` and `old_id` resolve headless Antigravity IDs via [`GetSessionByOldID`](../internal/daemon/db.go) and [`GetSessionByAlias`](../internal/daemon/db.go).
* **Title Lock & Sanitization:** Explicit `CustomTitle` values persist across scans; background loops reject raw `<uuid>(` OSC window titles.

---

## 3. In-Place `/clear` Conversation Turn Rotation

When an agent resets its conversation context in-place (e.g. `/clear` in Claude Code, `/reset` in Google Antigravity, or context reset in Codex):

1. **Rotation Detection (`findActiveManagedSessionInCwd`):** When a telemetry hook arrives with a new native UUID from a working directory with an active managed tmux session:
2. **Archiving Previous Turn:** The previous turn is decoupled from tmux supervision (`managed = false`), marked as `⏹️ StateEnded` (`state: 4`) with `activity = "Cleared (context reset)"`, and renamed with the suffix `(Conv 1)` (or prior turn number) with its full token history and transcripts preserved.
3. **Adopting Live Supervisor:** The new session turn inherits the live managed tmux window (`managed = true`), tree group node path, hierarchy IDs (`workspace_id`, `project_id`, `subproject_id`), and project key, and is titled `"<Base Title> (Conv 2)"` (or `Conv 3` on subsequent clears).
4. **Resuming Cleared Sessions:** Any historic turn can be resumed anytime into a dedicated new tmux tab via `POST /v1/sessions/control?action=resume&id=...`.

---

## 4. Automated Session Handover & Context Rotation (`POST /v1/sessions/handover`)

When long-running autonomous sessions consume significant token context (`context_pct >= 60%`), Ackbar provides 1-click Automated Session Handover to eliminate context bloat while maintaining task continuity:

### Request Format:
```json
{
  "id": "claude-code:local:uuid-here",
  "strategy": "in_place", // "in_place" (default) or "new_session"
  "custom_instruction": "Focus next on adding unit tests for server.go",
  "sync": false // default false; returns 202 Accepted and orchestrates asynchronously
}
```

### Execution Flow:
1. **Safety Verification:** Requires sessions to be managed and idle/blocked (`StateIdle` or `StateBlocked`). In-flight active command runs (`StateWorking`) are rejected with `409 Conflict`.
2. **Automated Handover Extraction:** Injects a structured briefing prompt into the agent's PTY. The agent synthesizes a 4-point briefing (Objectives, Milestones, Git State, Next Steps).
3. **Context Rotation:** Once the briefing finishes, sends `/reset` (Antigravity) or `/clear` (Claude Code / Codex) to trigger context rotation.
4. **Reseeding:** Re-injects the generated briefing and custom instructions into the fresh turn, achieving 0% token context with uninterrupted productivity.

### Handover & Workspace Settings (`/v1/settings`):
* `auto_done_enabled`: `"true"` | `"false"` (default: `"true"`) — toggle background sweep marking inactive sessions `Done`.
* `auto_done_hours`: Integer (default: `24`) — inactivity hours before eligible non-working sessions (excluding active background tasks) become `Done`.
* `auto_archive_enabled`: `"true"` | `"false"` (default: `"true"`) — toggle [`sweepAutoArchiveSessions`](../internal/daemon/session_done.go) archiving inactive `is_done` sessions.
* `auto_archive_days`: Number (default: `7`) — inactivity days before local `is_done` sessions (excluding `is_later`) set `archived = true`.
* **Task Completion Auto-Done:** Transitioning a task to `DONE` automatically marks bound non-supervisor worker sessions as `is_done = true` and `StateEnded`.
* `handover_suggestion_enabled`: `"true"` | `"false"` (default: `"true"`) — toggle automated UI suggestions.
* `handover_threshold_pct`: Integer between `10` and `95` (default: `"60"`) — context window threshold for triggering warnings and quick-action chips.
* `later_collapsed_by_default`: `"true"` | `"false"` (default: `"false"`) — whether the ⏳ Later subsections start collapsed by default.
* `hide_session_tabs`: `"true"` | `"false"` (default: `"false"`) — hides the Web UI top session tab bar (`.tab-strip-wrapper`) and enables Single-View Mode where opening a session replaces the previously open view.
* `web_theme`: `"warm-dark"` | `"paper-light"` | `"high-contrast-dark"` (default: `"warm-dark"`) — Web UI preset normalized by [`normalizeWebTheme`](../internal/daemon/server.go#L980-L987).
* `web_chat_width`: `"narrow"` (`1×`) | `"medium"` (`1.5×`) | `"wide"` (`2×`) | `"fill"` (`100%`) (default: `"narrow"`) — conversation width normalized by [`normalizeWebChatWidth`](../internal/daemon/server.go#L989-L996).
* `workspaces_root`: Path (default: `~/Ackbar/workspaces`) — root directory for managed checkouts; rejects `/`, `$HOME`, temp dirs, and sensitive dotfiles.

---

## 5. Database Schema & Auto-Migrations

The SQLite database (`~/.config/ackbar/ackbard.db`) uses CGO-free pure Go SQLite (`modernc.org/sqlite`). On daemon startup, `InitDB()` automatically applies non-destructive schema migrations:

* `last_event_at`: Timestamp of the most recent user interaction (session creation/spawn/resume, `UserPromptSubmit` hook, interactive blocker response, chat/terminal prompt submission, or new user message in on-disk transcripts via `SessionMeta.LastUserMessageAt` / Antigravity `USER_INPUT` steps). Background agent tool calls (`PreToolUse`, `PostToolUse`), subagent lifecycle events, and status inspector polling do not advance `last_event_at`, keeping session tree ordering stable across concurrent working sessions.
* `is_unread`: Tracks whether the session has unviewed state transitions (`1` = unread, `0` = read).
* `is_later`: Tracks whether the session is parked in the Later section (`1` = later, `0` = normal). Sessions marked as later are immune to auto-done and auto-archive timers.
* `last_state_change_at`: Timestamp of the most recent lifecycle state mutation.
* `entrypoint`: Identifies session launch context (`claude-vscode`, `cli`, `antigravity`).
* `kind`: Interactive vs headless mode.
* `version`: Agent software version.
* `context_pct`: Current context window token consumption percentage.
* `git_branch`: Current Git branch associated with the session workspace.
* `worktree_name`: Associated Git worktree directory if applicable.
* `old_id`: Pre-adoption temporary session ID preserved when an Antigravity session adopts its canonical conversation UUID, enabling seamless fallback resolution across `/v1/sessions/*` and `/v1/sessions/pty`.
* `is_supervisor`: Tracks whether the session is a zero-input `⚓ Supervisor` session (`1` = supervisor, `0` = normal).
* `current_task_id`: Tracks the active Ackbar task ID bound to the session (if any), categorizing the session under the `📋 Tasks` subsection. Each host strictly stores only its own local sessions in the `sessions` table (no cross-host session replicas).
* `blocked_meta`: Persists structured JSON metadata (`auth_target`, `auth_kind`, `auth_server`, `auth_url`, `auth_hint`, `flow_id`) for sessions in `BlockAuth` state.
* `extra_dirs`: Persists JSON array of additional allowed directory paths (`--add-dir`) for agent workspace access. On Grok, `extra_dirs` is immutable after creation because `grok -r` rejects `--add-dir`.
* `yolo_mode`: Persists boolean opt-in (`0` default) to pass `--always-approve` on ACP/Grok launches.
* `model`: Stores explicit model override. Empty string tracks agent default; `resolved_model` dynamically exposes active model without database migration.
* `effort`: Stores explicit effort override. Empty string tracks agent default; `resolved_effort` dynamically exposes active effort without migration.
* `task_deliverables` LWW columns: Adds `updated_at`, `provider`, `content_md`, `deleted_at` (tombstone), `analyzed_at`, `metadata_json` (`RetroMetrics`), and `dedup_key` with indexes; drops `FOREIGN KEY (task_id)` via table rebuild so standalone `.retro.md` rows (`task_id = ""`) replicate via LWW.
* `subprojects.subpath`: Relative monorepo directory synced via LWW; [`BackfillHierarchyGitURLs`](../internal/daemon/db_workspaces.go) populates missing `git_url` values from local remotes at startup.
* `notes.project_id` & `idx_notes_project_id`: Optional project association on `notes`, cleared automatically when the parent project or workspace is deleted.

---

## 6. Service Management (launchd & systemd)

### macOS (`launchd`)
* **LaunchAgent (`com.marcinbak.ackbard`):** Restart via `launchctl kickstart -k gui/$(id -u)/com.marcinbak.ackbard` (falls back to `user/$(id -u)` over headless SSH).
* **Homebrew (`homebrew.mxcl.ackbar`):** Restart managed formula service via `brew services restart ackbar`.
* **Process Isolation:** [`EnsureServiceProcessIsolation`](../internal/daemon/service_isolation.go) sets `<key>AbandonProcessGroup</key><true/>` on writable user plists so restarts spare `--headless-worker` sidecars.
* **Port `:7777` Ownership:** [`service_restart.go`](../cmd/ackbar/service_restart.go) and [`daemon_restart.go`](../internal/daemon/daemon_restart.go) omit `nohup` fallbacks when managed; never run `ackbard &` under `launchd`/`systemd`.

### Linux (`systemd`)

On Linux hosts (such as remote GPU compute boxes), `ackbard` can run as a background `systemd` user service:

### Service Unit (`~/.config/systemd/user/ackbard.service`)
```ini
[Unit]
Description=Ackbar Agent Control Plane Daemon
After=network.target

[Service]
Type=simple
ExecStart=%h/.local/bin/ackbard
Restart=always
RestartSec=3s
KillMode=process
Environment=PATH=%h/.local/bin:/usr/local/bin:/usr/bin:/bin
StandardOutput=journal
StandardError=journal

[Install]
WantedBy=default.target
```

> **Process Isolation:** `KillMode=process` ensures `systemctl --user restart ackbard` terminates only the daemon process. Detached headless workers continue running and re-attach upon daemon restart.

* **Unit Detection:** [`service_restart.go`](../cmd/ackbar/service_restart.go) and [`daemon_restart.go`](../internal/daemon/daemon_restart.go) treat `enabled*`, dotfile-`linked*`, `static`, and `active`/`activating`/`reloading` `ackbard.service` units as managed.

### Commands:
```bash
# Enable lingering so service persists across logouts and starts on boot
loginctl enable-linger $USER

# Start and enable user service
systemctl --user daemon-reload
systemctl --user enable --now ackbard

# Instant non-blocking restarts
systemctl --user restart ackbard
```

---

## 7. Host Identity & Display Name Configuration

Each `ackbard` instance identifies itself across the multi-machine fleet using a canonical host name and an optional human-friendly display name:

* **Canonical Host Name (`host_name`):** Alphanumeric machine identifier used in session IDs (`claude-code:<host>:<uuid>`), API routing, and SSH targeting. Persists to SQLite settings; falls back to inferred local host or system hostname.
* **Display Name (`display_name`):** User-facing label displayed in Web UI badges (`@MacBook`), header host status pills, tabs, and inspector modals. Defaults to the canonical host name if unspecified.

### Configuration Hierarchy:
1. **CLI Flags:** `ackbard --host-name macbook --display-name "MacBook Air"`
2. **Environment Variables:** `ACKBAR_HOST=macbook` and `ACKBAR_DISPLAY_NAME="MacBook Air"` (ideal for LaunchAgents and systemd units).
3. **Persistent SQLite Settings:** Stored in `settings` table (`host_name`, `display_name`); explicit startup values persist automatically.
4. **Local Session Inference:** [`InferExistingLocalHostName`](../internal/daemon/server.go) resolves host identity from existing local database sessions when unconfigured.
5. **System Hostname Fallback:** [`DefaultSystemHostName`](../internal/daemon/server.go) derives normalized OS hostname before falling back to `"local"`.

### Non-Destructive Database Migration:
When a daemon's host name changes away from `"local"`, `ackbard` automatically migrates existing database records (`sessions` and `deleted_sessions`) to the new host identifier. Non-`"local"` identities persist to `settings` on startup to prevent foreign session pruning on unconfigured restarts.

---

## 8. Shared Skills Repository Synchronization

Ackbar provides automated synchronization of external git repositories containing skills, tools, and extensions across all agents on local and remote fleet hosts.

### Persistent Settings Keys
Stored in the SQLite `settings` table:
* `skills_repo_path`: Local filesystem path to the cloned repository (must reside under `$HOME`).
* `skills_repo_url`: Git repository URL (e.g. `https://...`, `git@...`, or `ssh://...`).
* `skills_repo_last_sync`: RFC 3339 timestamp of the last successful pull and install run.
* `skills_repo_last_check`: RFC 3339 timestamp of the last upstream remote fetch or sync check.

### Auto-Discovery Contract
If `skills_repo_path` is not set in SQLite, [`collectSkillDirsWithRegistry`](../internal/daemon/skills_repo.go) gathers `Provisioner.SkillDirs`, `Accounts.ProfileSkillDirs`, and legacy agent paths (`cmd/ackbar` passes `cliPluginRegistry()`):
1. **Marker Files:** Looks for `.ackbar-skills-source` or `.personal-config-managed` containing `source_repo=<path>`.
2. **Symlinks:** Inspects symlink targets and walks parent directories to identify the enclosing `.git` repository root.
3. Discovered repositories are validated against security constraints and persisted to database settings.

### Security Boundaries
* **Path Validation (`validateRepoPath`):** Target repository paths must be absolute paths strictly within the invoking user's home directory (`$HOME`). Paths starting with `-`, pointing to the root `$HOME` itself, or located within security-sensitive directories (`~/.ssh`, `~/.gnupg`, etc.) are rejected.
* **URL Validation (`validateGitURL`):** Disallows argument/option injection (rejects leading `-`).
* **Process Ownership:** The `install.sh` script is only executed if its POSIX file ownership (`stat_t.Uid`) strictly matches the running `ackbard` process UID.

### Execution & Fallback Contract
1. **Clean Fast-Forward Pull:** Runs `git fetch origin` followed by `git pull --ff-only` if `git status --porcelain` is clean. If uncommitted local changes exist, the pull is safely skipped to avoid clobbering work.
2. **Installer Execution:** Executes `/bin/bash ./install.sh` with `HOME`, `ACKBAR_CLAUDE_DIRS` (colon-delimited Claude config dirs), and `ACKBAR_SKILL_DIRS` (OS path-list-separated skill dirs).
3. **Fallback Directory Copy:** If `install.sh` is absent, mirrors `skills/*/SKILL.md` and `plugins/*/skills/*/SKILL.md` into all collected skill directories.
4. **Periodic Auto-Sync:** The background loop checks `skills_repo_last_check` on startup and hourly. If more than 24 hours have elapsed since the last check, an automated background sync is triggered.

---

## 9. Supervisor MCP & Voice Companion Engine

### Streamable HTTP MCP & OAuth 2.1 Endpoint (`/v1/mcp`, `/.well-known/oauth-*`, `/oauth/*`)
Exposes JSON-RPC 2.0 MCP over Streamable HTTP ([`server_mcp.go`](../internal/daemon/server_mcp.go)) with a built-in, fail-closed single-user OAuth 2.1 provider ([`server_oauth.go`](../internal/daemon/server_oauth.go), [`db_oauth.go`](../internal/daemon/db_oauth.go)) for remote connectors (Claude Web/Desktop/Mobile, Google Gemini).
* **Protocol & Sessions:** Negotiates `2025-06-18`, `2025-03-26`, and `2024-11-05`; validates `MCP-Protocol-Version`; issues bounded `Mcp-Session-Id` headers with `DELETE /v1/mcp` teardown; returns `202 Accepted` for notifications and `405` on `GET` with `Accept: text/event-stream`. All 23 tools carry MCP `annotations` (`readOnlyHint`, `destructiveHint`, `idempotentHint`).
* **OAuth 2.1, Named MCP Credentials & Workspace Scoping:** Requires `ACKBAR_TOKEN` (returns `403` when unset). Publishes RFC 9728 (`/.well-known/oauth-protected-resource`), RFC 8414 (`/.well-known/oauth-authorization-server`), RFC 7591 (`POST /oauth/register`, PKCE `none` clients), consent login (`GET`/`POST /oauth/authorize` accepting `ACKBAR_TOKEN` or named `ackbar_mcp_...` credentials with grant label and workspace checkboxes), token rotation with reuse detection (`POST /oauth/token`), and revocation (`POST /oauth/revoke`, `DELETE /v1/oauth/tokens`). Admin APIs (static `ACKBAR_TOKEN` only): `GET`/`POST /v1/mcp/tokens`, `DELETE /v1/mcp/tokens/{id}` (cascades to linked OAuth codes/tokens), `GET /v1/oauth/grants`, and `DELETE /v1/oauth/grants/{family_id}`. OAuth and `ackbar_mcp_...` tokens are SHA-256 hashed in SQLite, confined strictly to `/v1/mcp`, enforce `ackbar:read` vs. `ackbar:control`, and enforce workspace allowlists across all 23 MCP tools ([`server_mcp_scope.go`](../internal/daemon/server_mcp_scope.go)). Optional `--public-url` / `ACKBAR_PUBLIC_URL` sets the canonical discovery origin.
* **Security & SSRF Mitigation:** Loopback listener address is extracted directly from the request context (`http.LocalAddrContextKey`) rather than the unvalidated client `Host` header, preventing internal loopback SSRF, reverse-proxy hairpinning, and token leakage. Request bodies are constrained with `http.MaxBytesReader(w, r.Body, 2<<20)`.
* **Exposed Supervisor Tools:** `list_workspaces` (returns `workspace_id`, `project_id`, `subproject_id`, and canonical `node_path`), `list_sessions`, `get_session_output` (paginated via `max_chars`, `offset`, `char_offset`, `include_all_roles`), `send_session_input` (with automatic `select_option -> answer` routing and blocked-state detection), `spawn_session` (accepts optional `workspace_id`, `project_id`, `subproject_id`, or resolves hierarchy IDs/`node_path` and workspace `default_agent`/`agent_accounts` from `cwd`, using `fallback_agent: "claude-code"` when `agent` is omitted; defaults `engine_type` to `headless` unless `headless: false`; 135s HTTP timeout), `control_session`, `bind_supervisor_session` (with `client.SessionID` fallback and automatic fallback binding via `create_task`), and `wait_for_session` ([`wait.go`](../internal/mcp/wait.go); read-only, bounded to 16 concurrent waits, max `600s` timeout, default `300s`).
* **Dedicated Supervisor Dispatcher Workspace (`~/.ackbar/supervisor/`):** Zero-input supervisor sessions default to `~/.ackbar/supervisor/` with generated `CLAUDE.md` and `AGENTS.md` containing dispatcher rules and dynamic project tree nodes catalog. Spawns inject `BuildSupervisorSystemPrompt` and `ACKBAR_IS_SUPERVISOR=1`.
* **Task Worker Auto-Dispatch:** `create_task` supports optional `agent` (`claude-code`, `antigravity`, `codex`), `prompt`, and `headless` (default `true` for `auto_start` spawns) forwarding, auto-binding supervisor sessions to project groups. When `agent` is omitted on `auto_start`, `create_task` sends `fallback_agent` (`antigravity` for `antigravity:*` callers, else `claude-code`) and task hierarchy IDs so workspace `default_agent` applies first. Conversation rotation (`/clear`) strictly preserves `IsSupervisor` and `CurrentTaskID`.

### Wait & Schema CLI (`ackbar wait`, `ackbar api schema`)
* **`ackbar wait <session-id>` ([`wait.go`](../cmd/ackbar/wait.go)):** Blocks via `/v1/events?initial=false` (and federated polling for remote hosts) until `--until` target state (default `blocked,idle,done,error`), supporting `--timeout` (default `5m`, `0` disables), `--json`, `--daemon`, and `--token`. Exit codes: `0` matched, `1` error, `2` timeout, `3` not found, `4` deleted, `130` canceled.
* **`ackbar api schema` ([`api_schema.go`](../cmd/ackbar/api_schema.go)):** Prints the offline [`internal/schema`](../internal/schema/schema.go) JSON document (`--scope all|cli|http|mcp`, `--pretty`) without a running daemon.

### On-Demand Speech Summarizer (`POST /v1/sessions/summarize-speech`)
Generates spoken audio briefing text and interactive suggested chips for assistant turns:
* **2-Tier Synthesis Pipeline:**
  1. **Fast Cache Check:** Checks in-memory sync map and SQLite `speech_summaries` table by `(session_id, message_index)` before transcript lookup.
  2. **Stateless Flat-Rate Haiku ($0):** Invokes headless Claude CLI (`claude -p --model haiku --no-session-persistence`) using stripped billed credentials.
  3. **Cloud API Fallback:** Queries Anthropic Messages API (`claude-3-5-haiku-latest`) if `anthropic_api_key` / `speech_api_key` is configured in DB settings or `ACKBAR_SPEECH_API_KEY` env var.
  4. **Pure-Go Structural AST Fallback (`BuildStructuralSpeechSummary`):** Strips fenced code blocks, box drawing diagrams, and HTML tags; extracts Markdown `##`/`###` section outlines and open questions; generates 2-3 sentence spoken text and clickable reply chips.
* **SQLite Persistence (`speech_summaries`):**
  * `session_id TEXT NOT NULL`
  * `message_index INTEGER NOT NULL`
  * `spoken_text TEXT NOT NULL`
  * `suggested_chips TEXT NOT NULL DEFAULT '[]'`
  * `created_at DATETIME DEFAULT CURRENT_TIMESTAMP`
  * `PRIMARY KEY (session_id, message_index)`


