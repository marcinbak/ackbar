# Feature Spec: Fixed 3-Level Workspace Hierarchy & Context Switcher

- **Status:** `APPROVED`
- **UI Surface:** `yes`
- **Design Reference:** `existing layout preserved — dropdown placed between #appVersion and #appModeSwitcher in web/index.html (and AppBar in mobile); workspace defaults edited in existing Settings modal`
- **Product Alignment:** Aligns with `AGENTS.md` §1 — organizes multi-machine agent sessions into isolated work contexts (`Personal`, `Modemobile`, `Enuialabs`) with zero cross-context noise.

## Problem & Outcome

- **User problem:** `tree_nodes` allows arbitrary slash-delimited nesting while `tasks` expects 3 fixed levels (`group_name`, `project_name`, `subproject_name`). Top-level contexts crowd the session tree, filters do not carry across Workboard/Views, renames require cascading path rewrites, and `resolveAccountEnv` only supports one global default account per agent.
- **Observable outcome:** `tree_nodes` is replaced by 3 relational tables (`workspaces` → `projects` → optional `subprojects`) with stable IDs. Top-level `Workspace` moves to a header dropdown in Web and Mobile that strictly filters Sessions, Attention, Workboard, and Standup/Retros, remembers the last selected workspace, and supplies default `agent` + per-agent `account_id` profiles on session spawn.

## Decisions Adopted

- **Schema:** Replace `tree_nodes` with `workspaces`, `projects`, and optional `subprojects` tables using stable IDs and SQL foreign keys.
- **Terminology:** `Workspace` → `Project` → optional `Subproject`.
- **Workspace Defaults (v1):** `default_agent` and `agent_accounts` (JSON map `agent -> account_id`) stored directly on `workspaces`.
- **Strict Isolation:** Single active workspace at a time. No `"All Workspaces"` mode and no cross-workspace blocked badges.
- **Persistence:** Remember the previously selected `workspace_id` per client (`localStorage` on Web, `SharedPreferences` on Mobile).
- **UI Placement (Zero Layout Change):**
  - **Web:** Insert workspace `<select>` dropdown in `.header-left` between `.brand` (`#appVersion`) and `#appModeSwitcher` (`💻 Workspace` / `📋 Work Board`) in `web/index.html`. Keep sidebar, tabs, and Work Board layout unchanged; manage workspace defaults (`default_agent`, `agent_accounts`) inside the existing `⚙️ Settings` modal.
  - **Mobile:** Insert compact workspace dropdown in the existing `AppBar` of Fleet, Attention, and Work Board screens; keep bottom nav and screen layouts unchanged.

## User Journeys

1. **`J1` — Switch & Remember Active Workspace:** Open Web or Mobile → client restores previously selected `workspace_id` → select `Modemobile` in header dropdown → Sessions tree shows only `Project` → optional `Subproject` under `Modemobile`; Attention, Workboard, and Standup filter to `Modemobile` → reload/restart restores `Modemobile`.
2. **`J2` — Spawn Session with Workspace Defaults:** With `Modemobile` active, open New Session modal on a `Project` or `Subproject` → `agent` pre-selects `claude-code` and `account_id` pre-selects `claude-work` from `workspaces` → user optionally overrides for this spawn → session starts with resolved profile env vars and stores `(workspace_id, project_id, subproject_id)`.
3. **`J3` — Configure Workspace Defaults:** Open Workspace Settings inside Settings modal → set `default_agent` and per-agent `account_id` → save `PUT /v1/workspaces/{id}` → persists locally, broadcasts SSE `workspaces_updated`, and syncs to fleet peers.
4. **`J4` — Rename Workspace / Project / Subproject:** Rename `Modemobile` or a child `Project` → `PUT` updates `name` in O(1) without rewriting IDs on `sessions`, `tasks`, or `node_host_paths` → UI updates in place.

## 6-State Matrix

| State | Trigger / Condition | System & UI Behavior | User Recovery / Next Action |
|---|---|---|---|
| `default` | Valid persisted `workspace_id` (or first workspace on fresh client) with >=1 project | Dropdown shows active workspace only; tree renders `Project` and optional `Subproject` rows; Attention, Workboard, and Standup filter to `workspace_id` | Select session, open Workboard, or spawn session with workspace defaults |
| `empty` | Active workspace has 0 projects, or fresh install has 0 workspaces | Tree shows `"No projects in <Workspace>"` (no placeholder rows); 0-workspace install prompts `"Create Workspace"` | Click `"New Project"` or `"New Workspace"` primary action |
| `loading` | Initial `/v1/workspaces` fetch or settings save >150ms | Switcher renders fixed-width skeleton pill; Save button disables with spinner; duplicate clicks ignored | Wait for completion without re-submitting |
| `error` | Duplicate name within parent, missing parent ID, deleted account profile, or 4xx/5xx | API returns `400`/`404`/`409` with structured error; UI shows inline error preserving form input; missing account profile falls back to agent default with warning | Fix input, re-select valid account profile, or retry |
| `offline` | Daemon unreachable or SSE disconnected | Switcher stays readable from cached workspace list with offline banner; create/rename/settings mutations disabled | Reconnect daemon or tap Refresh; no silent queued writes |
| `edge` | Legacy depth >=4 `tree_nodes` on upgrade; persisted `workspace_id` deleted on peer host during sync; rapid workspace switching | Startup migration flattens depth 4+ into `subprojects` (`c/d` → `c-d` with collision suffix); deleted active workspace auto-selects first remaining workspace (or empty state if 0 left) with toast; rapid switch cancels stale fetches | Continue in auto-selected workspace or create a new workspace; no data loss |

## Data, Permissions & Architecture Boundaries

- **Modules affected:**
  - Daemon DB & Sync: `internal/daemon/db.go`, `internal/daemon/db_workspaces.go`, `internal/daemon/server_sync.go`
  - Daemon HTTP & Scope: `internal/daemon/server.go`, `internal/daemon/server_workspaces.go`, `internal/daemon/server_projects.go`, `internal/daemon/server_accounts.go`, `internal/daemon/server_sessions.go`, `internal/daemon/server_tasks.go`
  - Web UI: `web/index.html`, `web/js/state.js`, `web/js/tree.js`, `web/js/tasks.js`, `web/js/modals.js`, `web/js/api.js`
  - Mobile UI: `mobile/lib/features/main_navigation_shell.dart`, `mobile/lib/features/attention/`, `mobile/lib/features/tasks/`, `mobile/lib/core/network/api_client.dart`
- **Schema changes:**
  - `workspaces (id TEXT PRIMARY KEY, name TEXT NOT NULL, default_agent TEXT DEFAULT '', agent_accounts TEXT DEFAULT '{}', created_at TIMESTAMP, updated_at TIMESTAMP NOT NULL, deleted_at TIMESTAMP)`
  - `projects (id TEXT PRIMARY KEY, workspace_id TEXT NOT NULL REFERENCES workspaces(id), name TEXT NOT NULL, project_dir TEXT, git_url TEXT, created_at TIMESTAMP, updated_at TIMESTAMP NOT NULL, deleted_at TIMESTAMP)`
  - `subprojects (id TEXT PRIMARY KEY, project_id TEXT NOT NULL REFERENCES projects(id), name TEXT NOT NULL, project_dir TEXT, git_url TEXT, created_at TIMESTAMP, updated_at TIMESTAMP NOT NULL, deleted_at TIMESTAMP)`
  - Add `workspace_id`, `project_id`, `subproject_id` columns to `sessions`, `tasks`, and `node_host_paths`.
  - Idempotent startup migration runs inside a single SQLite transaction before HTTP startup, converts existing `tree_nodes` (depth 1 → `workspaces`, depth 2 → `projects`, depth 3+ → `subprojects`) using deterministic IDs (`ws_`/`prj_`/`sub_` + `sha256(lowercase_legacy_path)[:12]`) so all fleet hosts converge without duplicates, and backfills foreign keys. Newly created post-migration rows use random UUIDs.
- **API contract:**
  - `GET/POST /v1/workspaces`, `GET/PUT/DELETE /v1/workspaces/{id}`
  - `GET/POST /v1/workspaces/{id}/projects`, `GET/PUT/DELETE /v1/projects/{id}`
  - `GET/POST /v1/projects/{id}/subprojects`, `GET/PUT/DELETE /v1/subprojects/{id}`
  - `/v1/sync` syncs `workspaces`, `projects`, and `subprojects` via LWW `updated_at` + `deleted_at` tombstones.
  - Spawn account resolution order: explicit request `account_id` → `workspaces.agent_accounts[agent]` → global `IsDefault` account.
- **Authorization & trust boundaries:**
  - All endpoints stay behind `127.0.0.1` binding / bearer token auth (`§9`).
  - Names validated: non-empty, `<= 64` chars, no `/`, no `..`, no control chars. Unique active name per parent (`UNIQUE` partial index where `deleted_at IS NULL`).
- **Data invariants:**
  - Every `project` belongs to exactly one `workspace`; every `subproject` belongs to exactly one `project`.
  - A session attaches to `(workspace_id, project_id)` with optional `subproject_id`.
  - Active `workspace_id` is stored client-side per device so desktop and mobile can focus on different workspaces independently.

## Explicit Feature Cuts (Out of Scope)

1. **Cross-workspace visibility (`"All Workspaces"` mode and cross-workspace blocked badges)** — explicitly excluded to enforce strict single-context focus.
2. **Project-level default overrides & host policy tag routing** — v1 stores defaults on `workspaces` only; per-project overrides and host tags follow in a later slice.
3. **Rolling mixed-version fleet sync with legacy `tree_nodes` peers** — all fleet hosts upgrade together via fleet update.
4. **Per-workspace color themes or custom icons** — excluded to keep switcher UX minimal.

## Acceptance Criteria

1. `[AC-1]` (`J1`, `default`) — Selecting a `Workspace` in Web or Mobile renders only its `Project` and optional `Subproject` nodes in the tree and filters Attention, Workboard, and Standup to that `workspace_id`.
2. `[AC-2]` (`J1`, `default`) — Reloading Web or restarting Mobile automatically restores the previously selected `workspace_id`.
3. `[AC-3]` (`J2`, `default`) — Spawning a session in a `Workspace` with `default_agent` and `agent_accounts` pre-fills both in the UI and resolves the workspace account env vars on the daemon when `account_id` is omitted.
4. `[AC-4]` (`J3`, `default`/`offline`) — Saving `PUT /v1/workspaces/{id}` persists locally, syncs to peer hosts via `/v1/sync`, and disables cleanly when offline.
5. `[AC-5]` (`J4`, `default`) — Renaming a `Workspace`, `Project`, or `Subproject` preserves all linked `sessions`, `tasks`, and `node_host_paths` without path rewrites.
6. `[AC-6]` (`edge`) — Startup migration converts legacy `tree_nodes` (including flattening depth >=4) into `workspaces`/`projects`/`subprojects` with deterministic IDs identical across hosts, backfills IDs on existing `sessions`, `tasks`, and `node_host_paths`, and preserves all data.
7. `[AC-7]` (`edge`) — If the previously selected `workspace_id` was deleted (locally or via peer sync), Web and Mobile auto-select the first available workspace (or show the 0-workspace empty state) without crashing.
8. `[AC-8]` (`empty`) — Selecting a `Workspace` with zero projects renders an empty state with a single `"New Project"` action and zero fake rows.
