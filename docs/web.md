# Ackbar Web Dashboard & PWA (`web/`)

> **Real-time browser control plane and terminal multiplexer served directly by `ackbard`.**

---

## 1. Overview & Architecture

The **Ackbar Web Dashboard** is a zero-dependency, high-performance web interface built with vanilla modern JavaScript, CSS custom properties, and `xterm.js`.

It is embedded directly into the `ackbard` Go binary and served on `http://127.0.0.1:7777`.

```
┌─────────────────────────────────────────────────────────────────────────────┐
│                           BROWSER CLIENT / PWA                              │
│                                                                             │
│  ┌───────────────────────┐  ┌────────────────────────────────────────────┐  │
│  │   Sidebar Tree View   │  │       Multi-Tab xterm.js Terminal Tabs     │  │
│  │ (Drag-and-Drop Order) │  │       (Interactive WebSocket Streams)      │  │
│  └───────────┬───────────┘  └─────────────────────┬──────────────────────┘  │
│              │                                    │                         │
│              │ REST API & SSE (/v1/events)        │ WebSocket PTY           │
│              ▼                                    ▼ (/v1/sessions/pty)      │
└──────────────┼────────────────────────────────────┼─────────────────────────┘
               │                                    │
               ▼                                    ▼
┌─────────────────────────────────────────────────────────────────────────────┐
│                        ACKBARD DAEMON ENGINE (Go)                           │
│                 (HTTP Server, SQLite DB, Tmux Supervisor)                   │
└─────────────────────────────────────────────────────────────────────────────┘
```

---

## 2. Key Features

### 🖥️ 1. Multi-Tab Terminal Multiplexer
* **Header Workspace Switcher & Defaults ([`workspaces.js`](../web/js/workspaces.js), [`index.html`](../web/index.html), [`modals.js`](../web/js/modals.js)):** `#workspaceSelect` sits between `#appVersion` and `#appModeSwitcher`, persists the selected `workspace_id` in `localStorage` (`ackbar.active_workspace_id`), scopes the sidebar tree (`Project` → optional `Subproject`) and Work Board strictly to the active workspace, refreshes on `workspaces_updated` SSE events, and exposes workspace `default_agent` / per-agent `account_id` configuration in **⚙️ Settings**.
* **Managed Workspace Spawn Modal ([`modals.js`](../web/js/modals.js), [`workspaces.js`](../web/js/workspaces.js)):** Uses Workspace/Project/Subproject selectors with an optional collapsed Advanced directory override (`Managed workspace (auto)`), pre-selecting workspace `default_agent` over group history.
* **Project & Subproject Modal ([`modals.js`](../web/js/modals.js), [`api.js`](../web/js/api.js)):** Calls `/v1/workspaces/{id}/projects` and `/v1/projects/{id}/subprojects` with `git_url` and optional monorepo `subpath`.
* **Multi-Tab Terminal Multiplexer:** Powered by `xterm.js` with `FitAddon`, `WebLinksAddon`, and `WebglAddon` (where hardware acceleration is available).
* **OSC 8 Hyperlinks ([`terminal.js`](../web/js/terminal.js), [`tabs.js`](../web/js/tabs.js)):** `createTerminalLinkHandler` opens `http:`/`https:` links with `noopener,noreferrer` and shows hover URL tooltips.
* Attach simultaneously to multiple local and remote agent sessions.
* Full keyboard fidelity, ANSI color rendering, mouse wheel scrolling, and window resize propagation.
* **No redundant redraws:** `sendTerminalResize` only sends a resize when the size differs from the last one sent on that socket. Reconnects always re-send. Switching a tab from chat to terminal view repaints the xterm viewport locally (`terminal.refresh`) and never sends Ctrl+L to the agent. Each extra resize or Ctrl+L made agents such as Antigravity clear and replay their whole transcript. See [daemon PTY sizing](daemon.md#pty-terminal-sizing-v1sessionspty).
* **Mutually Exclusive Execution Modes (`headless` Chat ↔ `tmux` Terminal):** Each session runs in either turn-by-turn **Headless Chat mode** (`engine_type = "headless"`, mounted strictly with `.session-chat-view` and zero `xterm.js` instances; supported across Claude Code, Antigravity, and Grok) or interactive **Tmux Terminal mode** (`engine_type = "tmux"`, mounted strictly with `.session-term-view` and `xterm.js`). Users can switch a session between modes at any time via **`🏎️ Take the Wheel in Terminal`** (`POST /v1/sessions/take-wheel`, which stops any active headless turn and resumes `native_id` in `tmux`), **`💬 Switch to Headless Mode`** (`POST /v1/sessions/switch-headless`, which stops the `tmux` session and transitions the tab to headless chat), the sidebar context menu, or the statusbar engine badge (`#sbModelBadge`).
* **Single-View Mode (`hide_session_tabs` Setting):** Configurable under **⚙️ Settings → Appearance → Workspace Tab Bar (`Hide Session Tabs (Single-View Mode)`)**. When enabled (`hide_session_tabs = "true"`), `.tab-strip-wrapper` is hidden to reclaim vertical space, and selecting a session, details panel, transcript, or document in the sidebar tree opens it in the same single window (closing previously open views and hiding `↗ Open in New Tab` in the context menu).
* **Browser Back/Forward Session History ([`session-history.js`](../web/js/session-history.js)):** Tracks up to 20 visited sessions in memory via `window.history` (`pushState`/`replaceState`/`popstate`) so mouse Back/Forward buttons, `Cmd+[`/`Cmd+]`, and trackpad swipes jump between sessions, automatically switching workspaces, reopening closed tabs, and skipping deleted sessions.
* **Headless Chat Focus, Undo & Dictation ([`chat.js`](../web/js/chat.js)):** Eliminates `.xterm-helper-textarea` focus competition and preserves undo across paste/insertions:
  * [`replacePromptInputRange`](../web/js/chat.js) uses `execCommand('insertText')` with a `Cmd+Z`/`Ctrl+Z` (`Cmd+Shift+Z`/`Ctrl+Y`) fallback undo stack.
  * Handles `text/plain` pastes, `Cmd+V`/`Ctrl+V` dictation fallback, window focus recovery, and SSE attribute guards.
* **⏱️ Delayed & Rate-Limit Auto-Resume Prompts:** The composer includes a `⏱️` Schedule popover (`.btn-composer-schedule`) offering standard delays (+15m, +30m, +1h, +2h), custom delay prompts, and 1-click limit reset resume. Prompts can also be scheduled via `/delay <duration> <prompt>`. Queued delayed items display relative countdown badges (`⏳ Sends at HH:MM (in Xm)`) with a `[▶ Send Now]` trigger, and `card-rate-limit` cards render 1-click `[⏱️ Auto-Resume at HH:MM]` buttons.
* **Auto-Healing Turn Recovery & Stream Reconnection (`chat.js`):** `chat.js` tracks `activeTurnId` and `lastStreamSeq`, hydrates `in_flight_turn.blocked` (`applyInFlightTurnMeta`), handles `interactive_block` and `control_resolved` SSE events, clears sending state on `isSessionBlocked`, and reconnects `/v1/sessions/chat/stream` (`?after_seq`, `?turn_id`) without duplicate prompts or layout flashes.
* **Windowed NDJSON & SWR Cache ([`chat.js`](../web/js/chat.js), [`transcript-cache.js`](../web/js/transcript-cache.js)):** Renders cached tail or spinner, shows a debounced syncing pill (or retry notice on failure) during SWR revalidation, fetches `tail=25&include_subagents=false`, and loads `before` + `limit=25` pages.
* **Chat DOM Preservation Across Tab Switches ([`tabs.js`](../web/js/tabs.js), [`chat.js`](../web/js/chat.js)):** Re-activating an open chat tab preserves existing rendered `.chat-msg` elements and reconciles new turns without DOM teardown.
* **Collision-Safe Tab Identity Migration:** When a spawned session rotates from its temporary placeholder ID to its native agent conversation UUID (`old_id` $\rightarrow$ `id`), `tabs.js` and `chat.js` deduplicate open tabs by `id`, `old_id`, `tmux_name`, and `host + agent + native_id`, migrating the live tab and `chatStreamSessionId` in place without closing active `EventSource` streams or creating orphan DOM tabs.
* **Tab Right-Click Context Menu:** Right-click any tab for quick lifecycle actions:
  * **✕ Close Tab:** Closes the target tab.
  * **🗂️ Close Other Tabs:** Closes all open tabs except the selected one.
  * **➡️ Close Tabs to the Right:** Closes all tabs to the right of the active tab.
  * **🗑️ Close All Tabs:** Closes all open tabs and returns to the dashboard empty state.

### 🌳 2. Hierarchical Sidebar Tree & State Indicators
* Automatic mapping of sessions to Git repositories and custom category folders.
* Drag-and-drop ordering of session nodes and project groups.
* **Animated Status Badges:**
  * `⚙️` *(animated spinner)* **WORKING:** Agent is actively generating or executing tools.
  * `⏳` *(pulsing cyan)* **WAITING:** Turn idle while background tasks or subagents run (`running_subagents > 0`), exempt from `auto_done`.
  * `❓` **BLOCKED:** Agent is waiting for user confirmation or choice.
  * `✅` **IDLE:** Turn completed, awaiting next prompt.
  * `⏹️` **ENDED:** Process finished or cleared into a new turn.
  * `🛑` **FAILED:** Process crashed or error.
  * `◌` **STANDBY:** Unmanaged session or host disconnected.
* **Unread vs. Read State Cue:** A pulsing dot indicates unread transitions to `BLOCKED` or `IDLE`. Focusing or clicking the session automatically marks it as read.
* **O(1) Active Tab & Unread Selection ([`tree.js`](../web/js/tree.js)):** Clicking a session updates `.active-tab` and `.session-unread` through dataset queries instead of wiping sidebar innerHTML.
* **Coalesced Tree Rendering ([`tree.js`](../web/js/tree.js)):** Coalesces SSE/click tree rebuilds via RAF/250ms scheduler, skipping collapsed rows while keeping synchronous search and toggles.
* **Batched Single-View Tab Swapping ([`tabs.js`](../web/js/tabs.js)):** Single-view mode closes previous tabs in a single batch to prevent intermediate tab activations and layout thrash.
* **⏳ Later Section & Collapsible Parking:** Each project group and Unassigned folder contains a collapsible `⏳ Later` section for parked sessions. Sessions in Later are immune to auto-completion (`auto_done`) and auto-archival, and remain in Later during prompt interaction until explicitly moved to Active or Done.
* **1-Click Conversation Resumption:** Ended turns can be resumed directly into a new tmux tab via right-click **`▶ Resume in Tmux`** or the details view button.
* Context token usage meter (adapting dynamically to 200k, 1M, and 128k token limits).
* **Drag-Resizable Width ([`panel-width.js`](../web/js/panel-width.js)):** Resizes `#sidebarPanel` (`220`–`600` px) via `#sidebarResizer` and persists `ackbar_sidebar_width` in `localStorage` without paint flash.

### ⚡ 3. Command Palette (`Cmd+K` / `Ctrl+K`)
* Instant fuzzy search across all sessions, projects, and remote hosts.
* Quick actions: spawn session (forwarding `workspace_id`, `project_id`, `subproject_id`; omitting empty `cwd`), switch tab, open VS Code, filter status.

### 💻 4. One-Click VS Code Bridge
* Right-click any session or click the editor button to open the exact workspace in VS Code.
* Automatically resolves `code --remote ssh-remote+<host> <path>` for remote machines.

### 📖 5. In-App Plan & Markdown Viewer (Right Inspector Pane)
* **Collapsible Right Inspector Pane (`#inspectorPanel`):** **Session Details (`ℹ`)**, **Markdown Plans & Project Docs (`📄`)**, and **Conversation Transcripts (`📜`)** open in a collapsible, drag-resizable Right Inspector Pane with a header and **`✕` Close** button (`#btnCloseInspector`) so they can be viewed side-by-side without replacing the active session's Chat or Terminal view.
* **Native Markdown Renderer & Syntax Highlighting:** Powered by `marked.js` with syntax copy buttons for viewing `implementation_plan.md`, `task.md`, `walkthrough.md`, and project documentation alongside live terminal and chat sessions.
* **1-Click Chat & Transcript File Pill Integration:** Left-clicking any `.md` / `.markdown` file pill in Chat or Transcripts opens it directly in the built-in Right Inspector Pane Markdown Viewer (`openDocViewerTab`), while clicking `▾` or right-clicking opens the file context menu with `View in Markdown Viewer` at the top.
* **Session-Wide Media Lightbox Gallery ([`media-lightbox.js`](../web/js/media-lightbox.js), [`chat.js`](../web/js/chat.js), [`context-menu.js`](../web/js/context-menu.js)):** Clicking an inline image card, a video card's **Lightbox** button, or **View in Lightbox** in the file-pill dropdown opens a single full-viewport gallery modal across all images and videos in the active session (`←`/`→`/`Home`/`End`/`Esc`, thumbnail strip, plus **Open in Browser** and **Open in Preview / App** actions).
* **In-Place Relative Markdown & Asset Navigation:** Relative `.md` links and inline images/media inside a viewed document resolve relative to that document's directory (`resolvedDir`), enabling in-place navigation across linked project docs.
* **Inspector Actions & Secure Remote Document Proxying:** The inspector header includes both **`📂 VS Code`** and **`↗ Open in App`** actions. The `/v1/documents/content` endpoint proxies remote host documents and validates `cwd` / `session_id` boundaries via `resolveFilePath` (with an enforced 10MB document size limit).
* **Drag-Resizable Width:** Drag-resizable via `#inspectorResizer` (`ackbar_inspector_width` in `localStorage`), automatically refitting the active `xterm.js` terminal on open, close, and resize.

### 📎 6. Clipboard Image Paste & File Drag-and-Drop
* **Instant Clipboard Paste:** Paste screenshots (`Cmd+V`) directly into any active terminal tab.
* **Drag-and-Drop Attachments:** Drop images (`PNG`, `JPG`, `JPEG`, `WEBP`, `GIF`, `BMP`, `SVG`), `PDF`, `TXT`/`MD`/`LOG`, `HTML`/`HTM`, `XML`, `JSON`, `YAML`/`YML`, or `CSV` files.
* **Automatic Upload & Path Injection:** Uploads files to `/tmp/ackbar-uploads/` on the local machine or remote compute hosts (e.g. Legion) and injects the quoted file path into the terminal prompt.
* **Automatic Garbage Collection:** Background cleaner prunes temporary uploads older than 7 days.

### 🌐 7. Smart Cross-Host Folder Mapping & Autocomplete
* **Host-Scoped Path Suggestions:** Folder suggestions (`<datalist>`) dynamically filter to show paths previously active on the selected host.
* **Intelligent Cross-Host Translation:** When switching between `local` (macOS) and remote machines (e.g. `legion` on Linux), the folder path automatically translates based on:
  1. *Project Matching:* Existing sessions sharing the same Git project key or directory basename.
  2. *Configured Remote Roots:* Target host configured `remote_cwd` (e.g. `/home/dev4u/Work`).
  3. *Home Prefix Mapping:* Automatic `/Users/<user>/...` $\longleftrightarrow$ `/home/<user>/...` translation.
* **Auto-Discovery of Installed Agents:** Dynamically detects and updates installed agent options (`Claude Code`, `Google Antigravity`, `OpenAI Codex`, `xAI Grok`) whenever the host dropdown changes.

### 📋 8. Work & Fleet Overview Kanban Board
* **Dual View Modes:** Seamlessly switch between **`[💻 Workspace]`** (multi-tab terminals & agent chats), **`[📋 Work Board]`** (cross-host agent Kanban dashboard), and **`[📝 Notes]`** (Keep-style scratchpad & checklists in [`notes.js`](../web/js/notes.js) / [`notes-logic.js`](../web/js/notes-logic.js) with optional `project_id` filter, card badge, and capture/modal selectors using `--note-bg-*` tokens).
* **Strict Explicit Task Creation & Pure MCP Telemetry:** Tasks are created exclusively via `ackbar mcp` (`create_task`, `propose_task`) or the Work Board **`[+ New Task]`** modal (`POST /v1/tasks`), eliminating ambient background scrapers.
* **Canonical `tree_nodes` Scoping & Moves (`web/js/tasks-project.js`):** Tasks bind to canonical `tree_nodes` paths. Project filters match descendants. Clicking `.task-project-tag` opens `showMoveTaskModal` to move tasks.
* **Unified Project Node Selector:** Modal pickers in New Task, Edit Task, and Move Task share canonical `tree_nodes` options (`buildProjectNodeSelectorHtml`).
* **4-Pillar Lifecycle Columns:**
  * `NEW`: Backlog items with **[▶ Start]** modal forwarding `workspace_id`, `project_id`, `subproject_id` (omitting empty `cwd`) to spawn bound `📋 Task` sessions.
  * `IN_PROGRESS`: Active agent execution (`active`, `blocked`, `question`, `stalled`). If all worker sessions for an `IN_PROGRESS` task end without reaching `REVIEW` or `DONE`, the card is marked `stalled` with 1-click **`[▶ Resume]`**, **`[✓ Done]`**, and **`[🗑️ Delete]`** actions.
  * `REVIEW`: Human checkpoint for plans (`plan_review`), designs (`design_review`), and pull requests (`pr_review` / `in_review`).
  * `DONE`: Completed & merged tasks. Capped by default to tasks completed in the last 7 days with a **`[Show older (N)]`** toggle at the bottom of the column.
* **On-Demand PR Reconciliation & Lazy Deliverables:** Opening or refreshing the Work Board checks open PR states (`GET /v1/tasks?federated=true&reconcile_prs=true`) without background polling, and deliverable markdown (`content_md`) is loaded lazily on demand (`GET /v1/tasks/deliverable?id=<id>`) when a deliverable chip is clicked.
* **Zero Context-Switch Navigation:** Clicking any active worker pill on a task card switches straight to Workspace mode and focuses the agent session tab (`openSessionInTab` / `activateTab`).

### 🎙️ 9. Voice Companion & 2-Tier Lazy Speech Pipeline (`chat.js`)
* **Header Controls:**
  * **`[🔊 Auto-Read]` (`.btn-chat-autoread`):** Toggle automated voice playback of incoming assistant messages on turn completion (`turn_complete` SSE event). Preference persists in `localStorage` (`ackbar_chat_autoread`).
  * **`[🎤 Mic]` (`.btn-chat-mic`):** Voice dictation via Web Speech API (`SpeechRecognition` / `webkitSpeechRecognition`) with pulsing red recording animation. Includes punctuation-resilient keyword navigation (`"repeat that"`, `"replay"`, `"read that again"`) and automatic concise prompt instruction appending when Auto-Read is active.
* **Per-Message Spoken Controls:**
  * **`[🔊 Read]` (`.btn-read-chat-msg`):** Speaks the message. Short conversational turns (<120 words, simple prose) synthesize immediately via browser SpeechSynthesis. Complex structural turns lazily query `POST /v1/sessions/summarize-speech` to synthesize an Outline-First spoken briefing with suggested chips.
  * **`[⏹️ Stop]` (`.btn-stop-chat-msg`):** Stops active speech playback immediately. Speech also cancels automatically when user dispatches a new prompt, cancels a turn, or encounters an error.
  * **`[↺ Read Again]` (`.btn-replay-chat-msg`):** Replays the cached spoken briefing without re-querying the backend.
  * **`[📖 Read Full]` (`.btn-full-read-chat-msg`):** Bypasses the outline briefing to read the full sanitized message aloud.
* **Commuter Quick-Reply Chips (`.chat-suggested-chips`):**
  * Displays interactive drill-down buttons (e.g. `[Hear Schema Changes]`, `[Hear Open Question]`, `[Approve Plan]`) below assistant turns for 1-tap/hands-free plan exploration.

### 🎛️ 10. Headless UX Controls, Interactive Tool Cards & Autocomplete (`chat.js`)
* **Reading Column, Flat Responses & Hover Actions ([`chat.js`](../web/js/chat.js), [`style.css`](../web/style.css)):**
  * Centers `.chat-messages-container` and `.chat-composer-container` (`padding-inline: max(20px, calc((100% - var(--chat-max-width)) / 2))`) while keeping full-width scroll targets.
  * Renders `.chat-msg.assistant-msg` flat (`width: 100%`) and `.chat-msg.user-msg` as right-aligned bubbles (`max-width: min(80%, 40rem)`).
  * Omits `.chat-msg-header` / role labels; reveals `.chat-msg-actions` (`.chat-msg-time` tooltip, copy, TTS controls) on hover or focus.
* **Smart Auto-Scroll Lock ([`chat.js`](../web/js/chat.js), [`chat-activity.js`](../web/js/chat-activity.js)):**
  * Pauses streaming auto-scroll when scrolled up (`_chatUserScrolledUp`); guards reloads via `_isRenderingTranscript` and `_programmaticScroll`.
  * Shows floating `.btn-chat-scroll-bottom` (`↓`) above the composer to jump to bottom and resume pinning.
* **Two-Row Composer Card, Pill Bar & `/config` Popover (`.chat-composer-box`, `.chat-composer-toolbar`, `.chat-config-popover`):**
  * Stacks `.chat-composer-textarea` above `.chat-composer-toolbar` (`.btn-composer-attach`, `.chat-composer-bar` pills, `.chat-composer-actions`); excludes `.chat-pill` from click-to-focus.
  * Model pill displays formatted explicit override (`session.model`) or dynamically resolved default model name (`session.resolved_model`).
  * Effort pill, `/config` selector, `/effort`, and `/context`/`/cost` cards display `session.effort || session.resolved_effort` (`Default (<Effort>)` when unset).
  * Displays interactive pills for **Model**, **Reasoning Effort** (`low|medium|high|max`), **Execution Mode** (`Auto` vs `Plan`), and **Context Usage**. Reasoning effort is supported on Claude Code and Grok, but omitted on Antigravity.
  * Opening `⚙️ /config` popover allows editing model, effort, and execution mode via `PATCH /v1/sessions/{id}/config`. Additional directories (`extra_dirs`) are read-only on active Grok sessions because `grok -r` rejects `--add-dir`.
  * Model selector Option 0 shows `Default (<Formatted Model>)`; selecting it resets explicit model override to empty (`""`).
  * Inspection cards (`/model`, `/context`, `/cost`) render `Default (<Formatted Model>)` when running without an override.
  * Displays **MCP & Plugins** health pills in `/config` popover with 1-click sign-in and restart actions.
  * Queries `GET /v1/sessions/{id}/suggestions?kind=models` on headless mount; updates focused `<select>` options in-place without closing open menus.
* **`/` Command, `@` File, and Model Autocomplete (`.chat-autocomplete-menu`):**
  * Typing `/` at the start of input queries `GET /v1/sessions/{id}/suggestions?kind=commands`, surfacing built-in client actions (`/config`, `/plan`, `/clear`, `/restart`, `/compact`, `/handover`, `/terminal`) alongside discovered workspace workflows (`.claude/commands/*.md`, `.agents/workflows/*.md`) and skills (`SKILL.md`).
  * Typing `@<query>` after start-of-input or whitespace queries `GET /v1/sessions/{id}/suggestions?kind=files` to fuzzy-match relative workspace files.
  * Typing `/model <query>` (or selecting `/model`) queries `kind=models`, includes `Default Model`, and applies selected model immediately.
* **Inline Shell Execution (`! <cmd>`, `web/js/chat-commands.js`):**
  * Prefixing prompt input with `!` switches the composer to shell mode with visual `!` indicator.
  * Executes shell commands in session working directory via `POST /v1/sessions/{id}/shell` (0 LLM tokens).
  * Renders collapsible `.chat-bash-card` with exit code, execution duration, stdout/stderr, and `[+ Attach to Prompt]` button.
* **Standalone Slash Commands (`web/js/chat-commands.js`, `web/js/chat-command-cards.js`):**
  * Direct client interception routes built-in commands to daemon REST endpoints without LLM token cost:
    * `/model [name]`, `/effort [tier]`, `/permissions [mode]`, `/auto`: Configure session options in-place; bare `/model` renders an interactive `.chat-inline-model-select` card.
    * `/add-dir [path|--remove <path>|--clear]`: Manages allowed extra directory paths (`extra_dirs`) for agent file access. On Grok, `extra_dirs` is read-only because `grok -r` rejects `--add-dir`.
    * `/clear`, `/reset`: Closes current turn and migrates active tab to fresh `Conv N+1` in-place.
    * `/restart`: Restarts the CLI process in-place (`action=restart`) to reload MCP connectors and configuration.
    * `/compact [instructions]`: Summarizes context via native provider compaction or daemon rotation.
    * `/handover [instructions]`: Extracts 4-point briefing and rotates session into fresh turn.
    * `/mcp`: Displays interactive MCP and plugin status card with 1-click sign-in actions.
    * `/plugins`, `/agents`, `/doctor`: Displays non-interactive agent diagnostics and installed tool status cards.
    * `/context`, `/cost`: Displays token usage breakdown (input, output, cache) and estimated API costs.
    * `/diff`: Displays Git working copy status, diffstat, and unified diff preview card.
    * `/rewind`: Lists prior human turns and rolls back conversation transcript to chosen checkpoint.
* **Interactive Question, Plan Approval & Task Cards:**
  * **`AskUserQuestion` / `ask_question` (`.chat-interactive-card`):** Renders radio, `multi_select`, `"Other"` input, and **`[Dismiss]`** controls, forwarding `request_id` to `POST /v1/sessions/respond`.
  * **`ExitPlanMode` (`.card-approval`):** Renders the markdown plan preview with **`✓ Approve & Execute`** (auto-switching the session from `Plan Mode` to `Auto Mode`) and **`Request Changes`** feedback input.
  * **Inline Turn Checklists ([`chat-checklist.js`](../web/js/chat-checklist.js), `.chat-todo-card`):** Renders canonical `checklist` items (`pending`, `in_progress`, `done`, `skipped`, `failed`) in-place during streaming and reloads.
  * **Pinned Progress Panel ([`chat-checklist.js`](../web/js/chat-checklist.js), `.chat-progress-panel`):** Pins active checklist on `>820px`, toggles via `.btn-chat-progress-toggle` (`ackbar.chat_progress_collapsed`), overlays at `<=820px`.
  * **OAuth Authentication (`.card-auth`, `web/js/chat-auth.js`):** Renders interactive cards with **`[Sign in]`**, remote callback paste, **`[↻ Retry]`**, **`[🏎️ Authenticate in Terminal]`**, and **`[Dismiss]`**.
* **Markdown Image Cards, Captions & Interactive Carousels (`chat.js`, `utils.js`):**
  * **Inline Image Cards & Captions (`.chat-file-preview-card`, `.chat-file-preview-caption`):** Rewrites Markdown images (`![alt](...)`) and file links (`[img.png](file:///...)`) into interactive preview cards supporting PNG, JPEG, GIF, WebP, AVIF, and SVG.
  * **Image Preview Refresh (`refreshChatImagePreviews`):** Updates inline image cards and attachment thumbnails in-place when disk `versions` change on turn end.
  * **Interactive Carousels (`.chat-carousel`):** Preprocesses 3- and 4-backtick ````carousel blocks and unfenced `<!-- slide -->` separators into tabbed / step carousels featuring slide counters (`1 / N`), `‹ Prev` / `Next ›` navigation controls, and a `Grid` / `Slide` view switcher for side-by-side multi-column comparison.
  * **Path Resolution & Fallbacks:** Resolves active, nested, and pruned worktrees, session transcript paths, Claude `dev-workflow-runs`/`plans`, Antigravity brain/scratch/subagent/profile directories, and cross-OS home paths (`/Users/<user>` ↔ `/home/<user>`) across `/v1/files/content`, `/v1/files/open`, and `/v1/documents/content`.
* **LaTeX Math & GitHub-Flavored Markdown Alerts (`utils.js`, `style.css`):**
  * **Single-Pass LaTeX Math Converter (`$...$`, `$$...$$`):** Translates LaTeX macros (arrows, Greek symbols, relations, operators, functions, Big-O notation, subscripts/superscripts, fractions) into clean HTML/Unicode while protecting code blocks and ignoring currency strings.
  * **GitHub Alerts:** Transforms blockquotes starting with `[!NOTE]`, `[!TIP]`, `[!IMPORTANT]`, `[!WARNING]`, and `[!CAUTION]` into colored callout boxes with icons and left accent borders.
* **Code Block Headers & Isolated Table Scroll ([`chat.js`](../web/js/chat.js), [`utils.js`](../web/js/utils.js), [`style.css`](../web/style.css)):**
  * Adds `.chat-code-header` (language label + `.btn-copy-code`) to non-mermaid `<pre><code>` blocks with horizontally scrollable `<code>`.
  * [`wrapMarkdownTables`](../web/js/utils.js) wraps Markdown `<table>` elements in `.markdown-table-wrap` for isolated `overflow-x: auto` scrolling.
* **Line-Range File Pills, `conversation://` Links & Media Cards (`chat.js`, `server_projects.go`, `files.go`, `files_resolve.go`):**
  * **Line-Range File Pills (`#L123`, `:123`):** Resolves file paths with line-range anchors (`#L75-L176`, `:75:10`, `:75`) into interactive badges (`file.go:75-176`), displaying custom symbol labels when available. Left-clicking opens `.md` / `.markdown` files directly in the built-in Right Inspector Pane Markdown Viewer (or code files in VS Code at the exact target line via URL scheme and CLI), with a dropdown menu (`▾`) for alternate actions (`View in Markdown Viewer`, `Open in VS Code`, `Copy Path`).
  * **Subagent Conversation Links (`conversation://<id>`):** Converts subagent conversation URIs into interactive `.chat-subagent-pill` buttons that switch straight to the child worker session tab.
  * **Local Video & Audio Preview Cards:** Detects `.mp4`, `.webm`, `.mp3`, and `.wav` media files in chat and renders playable preview cards.
  * **Inline-Code Existence Check (`linkifyChatFiles`):** Verifies `<code>` paths via `POST /v1/files/exists` (30s session cache, cleared on turn end); bare names stay pill-only.
  * **Media Preview Error Fallback (`handleChatPreviewMediaError`):** Broken `<img>`, `<video>`, `<audio>`, or `<source>` elements remove cards, strip `data-lightbox-media`, and restore `<code>`.

### 📊 11. Mermaid Flowchart & Architecture Diagram Rendering (`mermaid.js`)
* **Automatic Detection:** Automatically identifies Mermaid diagrams in markdown code fences (````mermaid`) as well as unlabelled code blocks whose first non-comment line begins with valid diagram syntax (`flowchart`, `graph`, `sequenceDiagram`, `stateDiagram`, `classDiagram`, `erDiagram`, `gantt`, `pie`, `gitGraph`, `mindmap`, `timeline`, `xychart-beta`, `C4Context`, etc.).
* **Zero-Flicker Streaming Cache:** `mermaidSvgCache` caches rendered SVGs by diagram source text, enabling instant synchronous upgrades during live SSE token streaming (`text_delta`) without layout shift or redraw flicker.
* **Dual View Mode (`[Diagram]` / `[Code]`):** Each diagram block renders an integrated toolbar featuring a view mode toggle (`.btn-mermaid-toggle`) to switch seamlessly between the graphical SVG diagram and the raw flowchart text.
* **1-Click Source Copy:** Includes a dedicated **`[Copy Text]`** button (`.btn-copy-mermaid`) to copy the diagram source directly to the clipboard.
* **Multi-Surface Integration:** Enabled across interactive chat transcripts, `ExitPlanMode` plan approval cards, Right Inspector Pane markdown document/plan viewers, and Kanban task deliverable modals.

### ⚡ 12. Fleet & Single-Host Update Progress ([`fleet-update.js`](../web/js/fleet-update.js))
* **Live Execution Log:** Streams `POST /v1/update?stream=true` and `POST /v1/hosts/update?stream=true` SSE steps (`preflight`, `compiling`, `downloading`, `updating_host`, `complete`) with per-step durations.
* **100ms Elapsed Timer & `1/N` Progress:** Updates modal timer every `100ms` and advances `#btnExecuteUpdate` through `⏳ Updating 1/N...` to `N/N`.
* **Background Execution & Version Pill Sync:** Dismissing the modal keeps updates running while `#appVersion` switches its leading icon (`#appVersionIcon`) to a spinner with live tooltip `Updating k/N · <host> (m:ss)` and re-attaches on click.
* **Deferred UI Reload:** Switches `#appVersion` to green (`is-ready`, `↻` icon) with tooltip `Updated to v<ver> — Click to Reload` after background restarts; open modals reload automatically.

### 🎨 13. Settings Navigation, Reading Themes & Conversation Width ([`theme.js`](../web/js/theme.js), [`modals.js`](../web/js/modals.js), [`style.css`](../web/style.css))
| Preset ID | Label | Reading Width / Prose | Role |
| :--- | :--- | :--- | :--- |
| `warm-dark` | Warm Dark | `46rem` / `15px` | Default charcoal dark palette |
| `paper-light` | Warm Light (Paper) | `46rem` / `15px` | Daylight paper light palette |
| `high-contrast-dark` | High-Contrast Dark | `54rem` / `13.5px` | Compact classic Ackbar palette |

| Width ID | Label | Scale | `--chat-max-width` |
| :--- | :--- | :--- | :--- |
| `narrow` | Narrow | `1×` | `46rem` (`54rem` on `high-contrast-dark`, default) |
| `medium` | Medium | `1.5×` | `69rem` (`81rem` on `high-contrast-dark`) |
| `wide` | Wide | `2×` | `92rem` (`108rem` on `high-contrast-dark`) |
| `fill` | Fill | `100%` | `100%` (keeps `20px` inline gutter) |

* **Categorized Settings Rail:** `.settings-layout` renders 6 keyboard-accessible tabs (`General`, `Appearance`, `Lifecycle`, `Notifications`, `Accounts`, `Integrations`), collapsing horizontally at `<= 680px`.
* **Remote MCP & OAuth Panel ([`mcp-settings.js`](../web/js/mcp-settings.js)):** Mounted under **Integrations**; selects any fleet host via `?host=` proxying, creates/revokes workspace-scoped `ackbar_mcp_...` credentials (one-time copyable banner cleared on modal close), and lists/revokes active OAuth 2.1 grants.
* **No-Flash Boot:** Inline [`index.html`](../web/index.html) script restores `ackbar.web_theme` and `ackbar.web_chat_width` from `localStorage` before paint.
* **Live Preview & Revert:** [`modals.js`](../web/js/modals.js) previews theme and width cards immediately, reverts on cancel/close, and saves via `/v1/settings`.


---

## 3. Keyboard Shortcuts

| Shortcut | Action |
| :--- | :--- |
| `Cmd+K` / `Ctrl+K` | Open Command Palette |
| `Cmd+T` / `Ctrl+T` | Create New Session |
| `Cmd+W` / `Ctrl+W` | Close Active Terminal Tab |
| `Cmd+1` ... `Cmd+9` | Switch to Terminal Tab 1–9 |
| `Escape` | Dismiss Modals & Command Palette |
| `Ctrl+Shift+R` | Force Refresh Daemon State |

---

## 4. Progressive Web App (PWA) Support

The Web Dashboard includes a valid Web App Manifest (`web/manifest.json`) and service worker hooks. You can install it as a standalone desktop app via Google Chrome, Arc, Edge, or Safari (*"Add to Dock / Install Ackbar"*).

---

## 5. Modular Frontend Architecture (`web/js/`)

The web frontend is organized as zero-build native ECMAScript modules (`<script type="module">`) embedded directly into the Go binary via `//go:embed index.html style.css app.js manifest.json js/*.js`:

* **`state.js`**: Central application state (`sessions`, `hosts`, `openTabs`, `treeNodes`), element cache `el`, and localStorage persistence.
* **`auth.js`**: Token management and `window.fetch` interceptor with automatic 401 token authentication prompt.
* **`utils.js`**: Markdown setup and rendering (`marked.js`), Git URL normalization, formatting helpers, host utilities, and path translation.
* **`api.js`**: REST client endpoints (`/v1/sessions`, `/v1/hosts`, `/v1/nodes`, `/v1/settings`, etc.).
* **`sse.js`**: Server-Sent Events multi-host subscriber and real-time state synchronization.
* **`tree.js`**: Sidebar tree hierarchy, drag-and-drop reordering, O(1) tab selection, and coalesced RAF rendering.
* **`tasks.js`**: Work & Fleet Kanban board, 4-pillar lifecycle, workspace filters, and hierarchy-aware `[▶ Start]` launch.
* **[`notes.js`](../web/js/notes.js) & [`notes-logic.js`](../web/js/notes-logic.js)**: Notes tab UI, workspace/project filtering, project badges, checklist interactions, and modal editing.
* **`tabs.js`**: Terminal and chat tab strip lifecycle, batched single-view closing, overflow menu, and persistence.
* **`terminal.js`**: `xterm.js` terminal tabs, WebSocket PTY streams, resizing, attachment uploads, and OSC 8 link handling.
* **`chat.js`**: Interactive chat interface, windowed reverse-NDJSON streaming, tool call formatters, and composer queue.
* **[`transcript-cache.js`](../web/js/transcript-cache.js)**: Bounded memory (20) and `sessionStorage` (12, <=256 KB) LRU cache for last 25 transcript messages.
* **`chat-activity.js`**: Ephemeral in-stream activity indicator lifecycle, tool activity formatting, phase-anchored timers, and DOM deduplication.
* **[`chat-checklist.js`](../web/js/chat-checklist.js):** Normalizes `checklist` payloads and updates `.chat-todo-card` (`upsertTurnChecklistCard`) plus `.chat-progress-panel` (`deriveSessionChecklist`, `syncSessionProgressPanel`, `toggleSessionProgressPanel`).
* **`chat-commands.js`**: Command router for inline shell (`! <cmd>`) and standalone slash commands, composer indicator, and tab migration.
* **`chat-command-cards.js`**: DOM card renderers for `.chat-bash-card` shell output, inspection reports, git diffs, and rewind turn picker.
* **`chat-auth.js`**: Headless OAuth login flows, `.card-auth` cards, callback relay, and `/config` popover MCP and plugin health pills.
* **`mermaid.js`**: Mermaid flowchart and diagram parser, dark-theme renderer, zero-flicker SVG cache, and interactive Diagram/Code view switcher.
* **`details.js`**: Right Inspector Pane (`#inspectorPanel`) controller (`openInspectorPane`, `closeInspectorPane`, `refitActiveTerminal`), session details view (`openSessionDetailsTab`), markdown plan/doc viewer (`openDocViewerTab`), and rich transcript viewer (`openTranscriptViewerTab`).
* **`palette.js`**: Command palette fuzzy search (`Cmd+K` / `Ctrl+K`) and workspace-aware dispatcher launcher.
* **`context-menu.js`**: Context menus for sessions, groups, tabs, notes, and chat files.
* **[`session-rename.js`](../web/js/session-rename.js)**: Sidebar tree session rename modal (`showRenameSessionModal`) and optimistic `action=rename` update (`renameSession`) with rollback.
* **[`theme.js`](../web/js/theme.js):** Theme (`THEMES`, `applyTheme`) and width (`CHAT_WIDTHS`, `applyChatWidth`) registries with `localStorage` and `<meta name="theme-color">` sync.
* **[`modals.js`](../web/js/modals.js):** Modals for sessions, projects, hosts, handover, and 6-tab settings (theme/width live preview, `ntfy.sh`, fleet sync).
* **`workspaces.js`**: Active workspace switcher, hierarchy target resolution, and session spawn payload builder.
* **[`fleet-update.js`](../web/js/fleet-update.js)**: Leaf singleton controller for fleet and single-host update SSE streams, `100ms` timer, `1/N` progress, and `#appVersion` background sync.
* **`statusbar.js`**: Status bar indicators.
* **`app.js`**: Main module entrypoint, event listeners, and lifecycle boot.
* **`web/app.js`**: Backward-compatibility proxy dynamically importing `/js/app.js`.

