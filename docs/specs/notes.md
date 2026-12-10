# Feature Spec: Notes (Keep-Style Scratchpad)

- **Status:** `APPROVED`
- **UI Surface:** `yes`
- **Design Reference:** `docs/specs/notes-ui/`
- **Product Alignment:** Extends Ackbar's unified cross-machine control plane (`AGENTS.md`, `docs/architecture.md`) so developers capture rough thoughts and checklists without switching to external note apps. *(Note: `docs/PRODUCT.md` is not present in this repo.)*

## Problem & Outcome

- **User problem:** Developers supervising AI coding sessions in Ackbar jump to external apps (e.g., Google Keep) to jot scratchpad thoughts and checklists, breaking focus and losing cross-machine sync.
- **Observable outcome:** Developers create, edit, check off, reorder, pin, color-tint, search, archive, and delete plain-text and checklist notes from a top-level **Notes** tab in Ackbar Web and Flutter Mobile, backed by `ackbard.db` with live SSE updates and cross-host LWW peer sync.

## User Journeys

1. **`J1` — Quick-capture a text note:** Open `[📝 Notes]` tab → click `"Take a note..."` bar → type optional title and plain-text body (optionally set color/pin) → click `Save` or click outside → card appears at top of Pinned/Others grid, persists in SQLite, broadcasts via SSE, and syncs to peers.
2. **`J2` — Create and use a structured checklist:** Click `[☑ New list]` in capture bar (or toggle `Show checkboxes` inside a note) → add checklist items → check/uncheck items directly on the card or in the edit modal → checked items move into a collapsible `Completed (N)` section → drag-reorder active items → changes persist atomically.
3. **`J3` — Edit, organize, archive, or delete a note:** Click/tap a note card → open edit modal (Web) or full-screen editor (Mobile) → modify title, body/items, color accent, pin state, or trigger Archive / Delete → close modal → grid updates immediately and syncs across connected clients.
4. **`J4` — Search and browse archived notes:** Type query in the Notes search input → grid filters instantly across title, body, and checklist item text → toggle `Active` / `Archived` view → unarchive or permanently soft-delete archived notes.
5. **`J5` — Cross-host & cross-client live sync:** Mutate a note on Host A (Web or Mobile) → `ackbard` writes to `~/.config/ackbar/ackbard.db`, broadcasts a `notes_changed` SSE event, and pushes LWW delta to peers → open Web/Mobile clients and remote hosts converge without manual refresh.

## 6-State Matrix

| State | Trigger / Condition | System & UI Behavior | User Recovery / Next Action |
|---|---|---|---|
| `default` | `>= 1` active notes returned by `GET /v1/notes` | Masonry grid (Web) / 2-column staggered or list view (Mobile) split into **Pinned** (when `>= 1` pinned) and **Others**, ordered by `updated_at DESC`. Capture bar, search input, and `Active`/`Archived` toggle visible. | Click capture bar to add a note, tap any card to edit, or toggle checklist items inline. |
| `empty` | `0` active notes, `0` archived notes, or `0` search matches | Render concise contextual empty state (`"No notes yet"`, `"No archived notes"`, or `"No notes match '<query>'"`) with zero placeholder/fake cards. | Click `"Take a note..."` (active), switch back to `Active` (archive), or click `Clear search` (search). |
| `loading` | Initial `GET /v1/notes` or mutation exceeds `150ms` | Initial load renders 4 reserved-dimension skeleton cards; submit disables Save button and shows subtle saving state while retaining input focus/content. | Wait for completion without triggering duplicate creates; press `Esc` to close editor once saved. |
| `error` | Validation failure (`400`), server error (`5xx`), or request timeout | Show inline dismissible error banner/toast with HTTP/network reason; preserve unsaved draft in the capture bar or modal without clearing user text. | Fix invalid input or click `Retry` to re-submit the preserved draft. |
| `offline` | Daemon unreachable or `/v1/events` SSE disconnected | Display non-blocking top banner (`"Daemon offline — showing cached notes; edits unavailable"`); disable mutating controls while keeping cached notes readable. *(Local single-host daemon still writes locally when peers are offline; peer LWW sync catches up on reconnect.)* | Click `Retry connection` or wait for automatic SSE reconnect, which triggers a fresh `GET /v1/notes`. |
| `edge` | Oversized payload, empty submit, rapid double-submit, auth revocation (`401`/`403`), or concurrent cross-host edit | Enforce bounds (`title <= 200`, `body <= 20,000`, `items <= 200`, item `text <= 500`, allowlisted `color`, valid `kind`) with `400`. Whitespace-only capture closes cleanly as a no-op. Client-generated UUIDv4 `id` makes `POST /v1/notes` idempotent against double-clicks; rapid checkbox toggles coalesce per note. `401`/`403` displays auth notice while keeping draft in memory. Concurrent peer edits resolve deterministically via LWW `updated_at` (RFC3339Nano). | Edit within bounds, re-authenticate on `401`/`403`, or continue editing latest synced note state without data corruption. |

## Data, Permissions & Architecture Boundaries

- **Modules affected:**
  - Daemon (`internal/daemon/`): `db.go` (schema migration), `db_notes.go` (CRUD + LWW upsert), `server.go` (route registration + SSE broadcast), `server_notes.go` (`GET/POST/DELETE /v1/notes`), `server_sync.go` (include `notes` in `SyncStatePayload` and `ApplySyncState`).
  - Web (`web/`): `index.html` (`[📝 Notes]` header tab + `#notesView`), `style.css` (theme-token-driven grid, cards, note color tints, modal), `js/notes.js`, `js/app.js`, `js/api.js`, `js/sse.js`.
  - Mobile (`mobile/lib/`): `features/notes/` (screen, card, editor sheet/screen, checklist widget using app theme tokens), `features/main_navigation_shell.dart` (top-level `Notes` destination), `core/providers/notes_provider.dart`, `core/api/` (notes endpoints + SSE listener).
- **Authorization & trust boundaries:** Inherits `ackbard` `127.0.0.1` binding, bearer-token `authMiddleware`, and `isTrustedLocalOrigin` CSRF check on mutating requests. All note text is plain text only; Web UI must escape via `textContent` (zero raw HTML interpolation).
- **Data invariants:**
  - Stored in existing `~/.config/ackbar/ackbard.db` (CGO-free `modernc.org/sqlite`) in table `notes(id TEXT PRIMARY KEY, title TEXT, kind TEXT, body TEXT, items_json TEXT, color TEXT, pinned INTEGER, archived INTEGER, workspace_id TEXT NOT NULL DEFAULT '', project_id TEXT NOT NULL DEFAULT '', created_at TIMESTAMP, updated_at TIMESTAMP, deleted_at TIMESTAMP)`.
  - `id` is RFC 4122 UUIDv4; `kind` is `'text'` or `'checklist'`; `items_json` is a JSON array of `{id, text, checked, order}`.
  - Deletes set `deleted_at` (soft-delete tombstone) so LWW peer sync propagates deletions across hosts.
  - Peer merge rule: incoming note overwrites local row when `incoming.updated_at > local.updated_at` (clearing deleted/mismatched `project_id`, preserving non-deleted local `workspace_id`, and adopting equal-timestamp `workspace_id`/`project_id` when local is empty).

## Explicit Feature Cuts (Out of Scope)

1. **Labels / Tags** — omitted in v1 to keep capture and navigation minimal.
2. **Subproject, Task, or Session Scoping** — notes support `workspace_id` and optional `project_id` scoping; `subproject_id`, `task_id`, and session links remain deferred.
3. **Promote to Task & Send to Session** — Work Board and terminal injection workflows are deferred to v1.5.
4. **Markdown Formatting & Media Attachments** — plain text and structured checklists only; no Markdown renderer or image uploads.
5. **Workspace Slide-Over Drawer** — v1 provides the top-level `[📝 Notes]` tab only.
6. **Read/Update MCP Agent Tools (`ackbar mcp`)** — `create_note` is exposed for explicit user requests; `list_notes` and `update_note` remain deferred to prevent agent note churn.

## Acceptance Criteria

1. `[AC-1]` (`J1`, `default`) — Creating a text note in Web or Mobile persists it to `ackbard.db`, renders it in the Notes grid immediately, and survives page/app reload.
2. `[AC-2]` (`J2`, `default`) — Checklist notes support adding items, toggling checkboxes inline, folding checked items into a collapsible footer, drag-reordering active items, and converting between `text` and `checklist`.
3. `[AC-3]` (`J3`, `default`) — Pinning moves a note into the **Pinned** section; setting a color applies the dark-theme tint; archiving moves it out of `Active` into `Archived`; deleting soft-deletes (`deleted_at` set) and hides it from both views.
4. `[AC-4]` (`J4`, `empty`) — Search filters notes by title, body, and checklist item text; empty active, empty archive, and zero-match search states each render their distinct empty message and recovery control.
5. `[AC-5]` (`J5`, `default`) — A note created, edited, or deleted on one client appears live on other connected Web/Mobile clients via SSE and converges on peer daemons via `/v1/sync/state` and `/v1/sync/push` LWW sync.
6. `[AC-6]` (`J1`–`J3`, `loading`/`error`/`offline`/`edge`) — Oversized or invalid payloads return `400` without losing client draft; duplicate `POST /v1/notes` with the same UUIDv4 `id` is idempotent; offline state displays a clear banner and recovers on reconnect.
