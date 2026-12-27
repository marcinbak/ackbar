# Ackbar Mobile Client (`mobile/`)

> **Cross-machine agentic companion app for iOS and Android built with Flutter & Riverpod.**

---

## 1. Overview & Architecture

The **Ackbar Mobile App** is a native cross-platform companion client designed to monitor, supervise, and unblock autonomous AI coding sessions (Claude Code, Antigravity, Codex, Grok) on the go.

It communicates with local and remote `ackbard` daemons over standard HTTP/REST, Server-Sent Events (`SSE`), and WebSockets (`ws://`), with native support for **Tailscale** mesh networking.

```
┌─────────────────────────────────────────────────────────────────────────────┐
│                           ACKBAR MOBILE (Flutter)                           │
│                                                                             │
│  ┌──────────────┐  ┌──────────────────┐  ┌──────────────┐  ┌─────────────┐  │
│  │  Fleet View  │  │ Attention Queue  │  │  Plans View  │  │  Hosts View │  │
│  └──────┬───────┘  └────────┬─────────┘  └──────┬───────┘  └──────┬──────┘  │
│         │                   │                   │                 │         │
│  ┌──────▼───────────────────▼───────────────────▼─────────────────▼──────┐  │
│  │                    Riverpod State Management Layer                    │  │
│  │      (fleetSessionsProvider, attentionQueueProvider, hostsProvider)   │  │
│  └──────────────────────────────────┬────────────────────────────────────┘  │
│                                     │                                       │
│                         ┌───────────▼───────────┐                           │
│                         │   SessionNavigator    │                           │
│                         └───┬───────┬───────┬───┘                           │
│         ┌───────────────────┘       │       └───────────────────┐           │
│         ▼                           ▼                           ▼           │
│    ChatScreen                 TerminalScreen            TranscriptScreen    │
│  (headless chat)               (live tmux PTY)        (read-only search/TTS)│
│         │                           │                           │           │
│         │ HTTP REST & SSE           │ WebSocket (PTY)           │ HTTP REST │
│         ▼                           ▼                           ▼           │
└─────────┼───────────────────────────┼───────────────────────────┼───────────┘
          │                           │                           │            
          ▼                           ▼                           ▼            
┌─────────────────────────────────────────────────────────────────────────────┐
│                        ACKBARD DAEMON CONTROL PLANE                         │
│                    (Local Workstation / Remote Devbox)                      │
└─────────────────────────────────────────────────────────────────────────────┘
```

### Key Technical Characteristics
* **UI Framework:** Flutter 3.x with Riverpod 2.5 state management.
* **Decoupled Theme System:** Based on Google Stitch design tokens (*Terminal Velocity* dark theme: `#0E1015` background, `#161922` surface, `#10B981` emerald, `#06B6D4` cyan, `#EF4444` coral, `#F59E0B` amber).
* **Zero Cloud Dependencies:** Communicates directly with your self-hosted `ackbard` daemons over LAN or private Tailscale VPN.
* **Adaptive Tablet Layout:** Switches between phone bottom navigation and multi-pane tablet workspaces via [`responsive_breakpoints.dart`](../mobile/lib/core/layout/responsive_breakpoints.dart), including the 5th **`Notes`** tab ([`notes_screen.dart`](../mobile/lib/features/notes/presentation/notes_screen.dart), [`note_card.dart`](../mobile/lib/features/notes/presentation/note_card.dart), [`note_editor_screen.dart`](../mobile/lib/features/notes/presentation/note_editor_screen.dart)) for workspace- and optional project-scoped notes synced via `/v1/notes`.

---

## 2. Core Tabs & Capabilities

### 🚀 1. Fleet Dashboard
* **Workspace Switcher ([`workspace_dropdown.dart`](../mobile/lib/core/widgets/workspace_dropdown.dart), [`workspace_providers.dart`](../mobile/lib/core/providers/workspace_providers.dart)):** Width-clamped dropdown in `AckbarAppBar` and `TabletFleetWorkspace` persists `ackbar.active_workspace_id` and scopes Fleet, Attention, Work Board, and Notes.
* **Collapsible Project Folders ([`fleet_tree_view.dart`](../mobile/lib/features/fleet/presentation/fleet_tree_view.dart)):** Persists folder and subsection collapse in `SharedPreferences` ([`fleet_tree_collapse_provider.dart`](../mobile/lib/core/providers/fleet_tree_collapse_provider.dart)); `:done` defaults collapsed, search temporarily expands all.
* **Show/Hide Done Filter ([`fleet_screen.dart`](../mobile/lib/features/fleet/presentation/fleet_screen.dart), [`fleet_providers.dart`](../mobile/lib/core/providers/fleet_providers.dart)):** Toggle (`fleet_toggle_show_done`, default `false`) queries `include_archived=false&include_done=<showDone>` and evicts `deleted`/`archived`/`is_done` SSE updates.
* **Rich Session Cards ([`fleet_session_card.dart`](../mobile/lib/features/fleet/presentation/fleet_session_card.dart)):** Displays wrapped metadata pills, agent badges, git branches, host tags, context gauges, and status pills:
  * `⚙️` *(animated spinner)* **WORKING:** Active command execution or code generation.
  * `⏳` **WAITING:** Turn idle while background tasks or subagents run (`running_subagents > 0`), grouped under Working.
  * `❓` **BLOCKED:** Waiting for developer response or permission.
  * `✅` **IDLE:** Turn completed, awaiting next prompt.
  * `⏹️` **ENDED:** Process completed or cleared into a new turn.
  * `🛑` **FAILED:** Process crashed or error.
  * `◌` **STANDBY:** Unmanaged or disconnected.
* **Native Mode Badges & Direct Launch:** Displays `CHAT` or `PTY` badge. Card tap opens native mode, clearing unread state.
* **Session Controls Sheet (`SessionDetailSheet`):** Compact `⋯` or long-press opens mode-matched launch (**`Open Chat`** / **`Open Terminal`**), **`Transcript`**, **`Restart`**, and **`Terminate`**.
* **Unread State Indicator:** A glowing pulse indicator highlights `BLOCKED` or `IDLE` sessions. Card tap clears unread state via `POST /v1/sessions/mark-read`.
* **Live Search & Filter:** Real-time fuzzy filtering by session title, agent, or group.
* **New Agent Session Creation ([`new_session_sheet.dart`](../mobile/lib/features/fleet/presentation/new_session_sheet.dart)):** Resolves workspace, learned (`ackbar_spawn_preferences_v1`), and `headless` defaults via [`spawn_preferences_provider.dart`](../mobile/lib/core/providers/spawn_preferences_provider.dart).
* **Managed Spawn Transport (`ApiClient.spawnSession`, `WorkspaceSubproject`):** Parses `subpath`, forwards hierarchy IDs and `accountId`, omits empty `cwd`, sets 135s clone timeout.

---

### 🔴 2. Attention Control Queue
The **Attention** tab provides a zero-latency inbox for agent sessions waiting on developer input or permissions:

* **Interactive Blocked ViewPager:** Swipe horizontally through all pending questions and permission prompts.
* **Mode-Aware Pending Actions:** Pending cards provide mode-matched actions (**`Open Chat`** or **`Live Terminal`**) plus secondary **`Transcript`**.
* **One-Tap Unblock:** Select suggested choices or speak/type a custom answer, then tap **`[⚡ Submit Choice]`** to immediately resume the session in real-time.
* **🔍 Fullscreen Mode (`⤢`):** Tap expand icon to enter edge-to-edge card view hiding top and bottom navigation bars.
* **In-Progress Stream:** Live monitoring cards for running agents. Tapping card routes directly via `SessionNavigator.openSession`.
* **Decision Audit Log:** Timestamped history of all approvals, answers, and decisions made on mobile.
* **OAuth Sign-In Cards (`HeadlessAuthCard`):** Renders for `BlockKind.auth` sessions with native HTTPS browser launcher, clipboard fallback, remote `callback_url` paste, retry, and dismiss.

---

### 💬 3. Native Chat Mode (ChatScreen)
Tap any headless session card or **Open Chat** to enter the dedicated interactive chat view ([`chat_screen.dart`](../mobile/lib/features/chat/presentation/chat_screen.dart)), providing full headless chat engine parity across `claude-code`, `antigravity`, and `grok`:

* **Interactive Chat Composer ([`chat_composer_bar.dart`](../mobile/lib/features/chat/presentation/chat_composer_bar.dart)):** Supports multiline prompts, skills passthrough, and headless photo/file uploads (`POST /v1/uploads`).
* **Header Actions:** Controls Antigravity Live Voice, Auto-Read TTS, Mic STT, Take-the-Wheel PTY promotion, and View Transcript.
* **Live SSE Streaming:** `HeadlessChatStreamController` streams deltas from `/v1/sessions/chat/stream`. Resumes turns via monotonic spool cursors with idempotent prompt retries.
* **Shared Message Bubbles (`TranscriptTurnBubble`):** Render Markdown bubbles, styled tables, selectable text, copy actions, and safe link taps ([`transcript_turn_bubble.dart`](../mobile/lib/features/transcript/presentation/transcript_turn_bubble.dart)).
* **Tool & Chain-of-Thought Badges (`TranscriptToolWidgets`):** Collapsible tool invocation cards and reasoning accordions ([`transcript_tool_widgets.dart`](../mobile/lib/features/transcript/presentation/transcript_tool_widgets.dart)).
* **Inline Turn Checklists (`TranscriptChecklistCard`):** Renders canonical `checklist` progress inside turns during live streaming and reloads ([`transcript_checklist_card.dart`](../mobile/lib/features/transcript/presentation/transcript_checklist_card.dart)).
* **Subagents Dock (`SubagentsDock`):** Collapsible child agent dock tracking delegated subagent status, progress, and turn counts ([`subagents_dock.dart`](../mobile/lib/features/transcript/presentation/subagents_dock.dart)).
* **Runtime Configuration:** Pill bar displays resolved default model or override, effort, mode, directories, context, and configuration sheet.
* **Composer Autocomplete (`HeadlessAutocompleteStrip`):** Detects `/` for commands, `/model <query>` for models, `@` for files, and `!` for shell.
* **Command Dispatcher (`HeadlessCommandDispatcher`):** Runs `! <cmd>` and 21 standalone commands mid-turn (even while streaming) with inline cards.
* **In-Place Turn Rotation (`Conv N+1`):** `/clear`, `/reset`, `/rewind`, and `/handover` rotate sessions in-place using epoch guards while clearing ephemeral cards.
* **Inline OAuth Sign-In (`HeadlessAuthCard`):** Renders interactive cards for `BlockKind.auth` with native browser launcher, remote redirect paste, retry, and dismiss.
* **Inline Question & Approval Cards (`HeadlessQuestionCard`):** Renders interactive questions, permissions, plan approvals, and rate-limit cards in `ChatScreen` with `request_id` forwarding.

---

### 🖥️ 4. Live Interactive Terminal (TerminalScreen)
Tap any tmux session card or **Open Terminal** to attach to the live `tmux` terminal ([`terminal_screen.dart`](../mobile/lib/features/terminal/presentation/terminal_screen.dart)):

* **WebSocket PTY Stream:** Full-duplex interactive terminal powered by `flutter_pty` / xterm over `ws://<host>:7777/v1/sessions/pty`.
* **1-Tap Transcript & CLI Restart:** AppBar buttons open read-only `TranscriptScreen` (`showOpenSessionAction: false`) or restart the CLI pane in-place (`Restart CLI Session`).
* **Dynamic Auto-Fit & Horizontal Scroll:** Automatically calculates terminal columns and rows on viewport resize, with horizontal scrolling and zoom controls (`-` / `+`).
* **Display Modes:** Toggle between responsive auto-fit mode and standard `80 COL` fixed layout.
* **Tmux Touch Scrollback & Floating Bottom Pill:** Vertical touch dragging dispatches structured scroll commands (`up`, `down`, `page_up`, `page_down`, `bottom`) over WebSocket with floating bottom pill.
* **Touch Accessory Bar:** Dedicated on-screen touch keys for `[Esc]`, `[Tab]`, `[Shift+Tab]`, `[Ctrl+C]`, `[↑]`, `[↓]`, `[PgUp]`, `[PgDn]`, and `[Enter]`.
* **PTY WebSocket Auto-Reconnect:** Executes 5 automatic reconnect attempts (`1s -> 2s -> 5s`) with forced resize synchronization and resume reconnection.

---

### 📜 5. Read-Only Structured Transcript (TranscriptScreen)
Tap **View Transcript** from Chat or Terminal, or tap **Transcript** in `SessionDetailSheet` to open the pure read-only viewer ([`transcript_screen.dart`](../mobile/lib/features/transcript/presentation/transcript_screen.dart)):

* **Pure Read-Only Layout:** Displays turn history without composer input bars, prompt pills, or mutable execution widgets.
* **Inline Search Filter & Counter:** Toggleable search bar (`transcript_search_toggle`) with real-time text query filtering (`transcript_search_input`) and dynamic match counter pill.
* **One-Tap Actions:** Copy full transcript Markdown to clipboard (`transcript_copy_button`) and trigger Auto-Read speech playback.
* **Loop-Safe Navigation:** Displays **Open Chat** / **Open Terminal** only when opened from list views; hidden from live session views.
* **Audio & Speech Playback:** Header Auto-Read toggle and per-turn speech bubble controls ([`AudioCompanionService`](../mobile/lib/core/services/audio_companion_service.dart)) with sanitized speech text.
* **Subagent Progress Inspection:** Embeds collapsible `SubagentsDock` to inspect parallel agent turns and states.

---

### 📝 6. Plans & Proposal Review
* **Diff Viewer:** Syntax-highlighted git diffs with additions in emerald and deletions in coral.
* **Verification Checklists:** Automated test summaries and step progress gauges.
* **Quick Approval:** Review changes and approve plans directly from your phone.

---

### 🌐 7. Multi-Host Mesh & Tailscale
* **Navigation Fleet Health Badge:** `AckbarBottomNav` and `AckbarNavRail` show host count colored green (all online), amber (partial), or coral (offline).
* **App Version Header:** The top `DAEMON HOSTS` toolbar on the `Hosts` tab displays the mobile app version pill (`AppVersion.displayVersion`, synced with `VERSION`) alongside per-node daemon versions, keeping the `Fleet`, `Attention`, and `Plans` toolbars uncluttered.
* **Tailnet Status Banner:** Live connection indicator for your Tailscale network.
* **Host Management:** Register multiple Mac, Linux, and cloud servers.
* **Telemetry & Health ([`hosts_screen.dart`](../mobile/lib/features/hosts/presentation/hosts_screen.dart)):** Real-time latency (ms), uptime, active non-archived/non-done session counts, and daemon version checks.

---

## 3. Building & Deployment

### Prerequisites
* **Flutter SDK:** 3.19 or newer (`flutter doctor`).
* **Xcode:** (for iOS deployment) with an active Development Team selected in `ios/Runner.xcodeproj`.
* **Android Studio / SDK:** Android SDK (`compileSdk >= 36`; [`build.gradle.kts`](../mobile/android/build.gradle.kts) aligns plugin subprojects).
* **Permissions:** iOS [`Info.plist`](../mobile/ios/Runner/Info.plist) declares `NSPhotoLibraryUsageDescription` and `NSCameraUsageDescription`; Android [`AndroidManifest.xml`](../mobile/android/app/src/main/AndroidManifest.xml) declares `CAMERA`.

### Running in Local Dev Mode
```bash
cd mobile
flutter pub get
flutter run
```

### Running Automated Test Suite
```bash
cd mobile
flutter test
```
*Executes unit and widget tests covering models, providers, `SessionNavigator`, `ChatScreen`, `TranscriptScreen`, streaming, fleet cards, and tablet layouts.*

### Installing to iOS Device
```bash
cd mobile
flutter run --release -d <device-id>
```
*Or build and deploy via Xcode / `devicectl`:*
```bash
flutter build ipa --release
xcrun devicectl device install app --device <device-uuid> build/ios/archive/Runner.xcarchive/Products/Applications/Runner.app
```

### Installing to Android Device
```bash
cd mobile
flutter run --release -d <android-device-id>
```

---

## 4. Design Assets & Iconography

* **App Display Name:** `Ackbar`
* **App Icon:** Master 1024x1024 vector cybernetic command anchor (`⚓`) with glowing electric cyan (`#06B6D4`) and neon emerald (`#10B981`) telemetry radar graphics on an obsidian titanium background (`#0E1015`).
* **Asset Catalog:** Located in `mobile/ios/Runner/Assets.xcassets/AppIcon.appiconset/` and `mobile/android/app/src/main/res/mipmap-*/`.

---

## 5. Implemented Phase 5: Ackbar 2.0 Mobile App Alignment

In **Phase 5**, the Flutter Mobile App (`mobile/lib/`) was upgraded to complete functional parity with the Web GUI Supervisor & Task Control Plane (see [`docs/work-overview/06-ui-and-navigation.md`](work-overview/06-ui-and-navigation.md#4-mobile-app-alignment-mobile--phase-5--implemented)):

1. **Hierarchical Session Tree Parity (`fleet_providers.dart`, `node_path_resolver.dart` & `fleet_tree_view.dart`):**
   * **Node Path Resolution:** Ported `resolveSessionNodePath(session, nodes)` from `web/js/state.js` to Dart (`mobile/lib/core/utils/node_path_resolver.dart`), resolving sessions against federated `TreeNode` trees from `fleetNodesProvider` (`GET /v1/nodes?federated=true`).
   * **Multi-Level Tree View:** Replaced the legacy flat project map with `fleet_tree_view.dart`, rendering recursive collapsible folder trees in `fleet_screen.dart` with standardized project subsections: **`⚓ Supervisors`**, **`📋 Tasks`**, **Manual Sessions**, **`⏳ Later`**, and **`✅ Done`**, complete with `[offline]` badges for sessions on asleep hosts.

2. **Zero-Input `⚓ Supervisors` Filter & 1-Tap Spawning (`fleet_screen.dart`):**
   * **Segmented Filter:** The **`[🌐 All Tree | ⚓ Supervisors]`** toggle in `fleet_screen.dart` switches between the full tree and all active supervisor sessions across hosts.
   * **1-Tap Creation:** The **`⚓+`** floating / header action immediately spawns an unbound supervisor session (`POST /v1/sessions/spawn` with `is_supervisor: true`, zero modal prompts) and routes directly into `ChatScreen` via `SessionNavigator.openSession`.

3. **Mobile Work Board & Hosted Deliverables (`work_board_screen.dart` & `task_card.dart`):**
   * **Work Board Screen:** Added `WorkBoardScreen` backed by `tasksProvider` (`GET /v1/tasks?federated=true`) with 4-pillar tabs (**`NEW`**, **`IN_PROGRESS`**, **`REVIEW`**, **`DONE`**) and group filter chips (`All`, `Modemobile`, `Personal`).
   * **Task Cards & Deliverables:** `TaskCard` renders task metadata, assignee badges, workstream PR links, and the **`[⚡ Squash & Merge PR]`** action (`POST /v1/tasks/merge-pr`). External deliverables (Claude Published Artifacts, Google Docs/Slides/Drive) launch in native viewers; inline Markdown deliverables open in `DeliverableMarkdownModal`.

4. **Two-Tier Voice & Audio Companion (`audio_companion_service.dart`, `chat_screen.dart` & `transcript_screen.dart`):**
   * **Two-Tier Pipeline:** `AudioCompanionService` integrates Tier 1 client-side Markdown speech sanitization (`speech_sanitizer.dart`) and Tier 2 remote Haiku summarization (`POST /v1/sessions/summarize-speech`) with client caching.
   * **UI Controls:** `ChatScreen` and `TranscriptScreen` feature header toggles (**`[🔊 Auto-Read]`**, **`[🎤 Mic]`**), per-message bubble actions (**`[🔊 Read]`**, **`[⏹️ Stop]`**, **`[↺ Read Again]`**), and the persistent **`SpeechCompanionBar`** with commuter quick-reply drill-down chips.

5. **Headless Session & Command Parity (`features/headless/`, `features/chat/` & `features/transcript/`):**
   * **`HeadlessAuthCard`:** Renders on `BlockKind.auth` in `AttentionScreen`, `ChatScreen`, and `TranscriptScreen`. Launches external browser via native `dev.ackbar.app/launcher` channel (HTTPS-only for OAuth; `MainActivity.kt`, `AppDelegate.swift`) with clipboard fallback. Supports collapsible remote `callback_url` paste, retry, terminal attach, and dismiss.
   * **`HeadlessQuestionCard` ([`headless_question_card.dart`](../mobile/lib/features/headless/presentation/headless_question_card.dart)):** Renders non-auth `Blocked` states (`question`, `approval`, `permission`, `rateLimit`) with **`[Dismiss]`** on questions, forwarding `request_id` via `respondToSessionWithResult`.
   * **`HeadlessConfigPillBar` & [`HeadlessConfigSheet`](../mobile/lib/features/headless/presentation/headless_config_sheet.dart):** Displays model (`resolvedModel`), effort, mode, and context with pinned drag-handle header; seeds defaults via [`Session.defaultModelsForAgent`](../mobile/lib/core/models/session.dart) (including `gemini-4-neon-*`) and locks Grok `extra_dirs` post-spawn.
   * **Resolved Effort Display:** `HeadlessConfigPillBar`, `HeadlessConfigSheet` (`default (<resolved>)`), `/effort`, and `/context`/`/cost` cards display `effort` or `resolvedEffort`.
   * **Composer Autocomplete & Command Dispatcher:** `HeadlessAutocompleteStrip` completes `/`, `/model <query>`, and `@`. `HeadlessCommandDispatcher` runs slash/shell commands mid-turn; `/model` and `/context` render `Default (<Model>)`.

---

## 6. Implemented Phase 6: Mobile Stream & Connection Reliability

Phase 6 implements persistent connection reliability, socket lifecycle management, and optimistic mutation rollback:

| Subsystem | File Reference | Architecture & Reliability Behavior |
| :--- | :--- | :--- |
| **Fleet SSE Client** | [`sse_client.dart`](../mobile/lib/core/network/sse_client.dart), [`fleet_providers.dart`](../mobile/lib/core/providers/fleet_providers.dart) & [`workspace_providers.dart`](../mobile/lib/core/providers/workspace_providers.dart) | Explicit per-attempt `http.Client` socket teardown, 45s watchdog, and jittered backoff (`1s -> 2s -> 5s -> 10s`). `onHostReconnected` refreshes sessions, nodes, and `?federated=true` workspaces; `workspacesUpdatedStream` debounces `200ms` (`federated: false`). |
| **Headless Chat Streaming** | [`chat_stream_client.dart`](../mobile/lib/core/network/chat_stream_client.dart) & [`headless_chat_stream_controller.dart`](../mobile/lib/features/transcript/application/headless_chat_stream_controller.dart) | Connects to `/v1/sessions/chat/stream` for live SSE deltas (`text_delta`, `thought_delta`, `tool_start`/`checklist_update` with `checklist`/`checklist_cleared`, `interactive_block`, `control_resolved`). Supports `turn_id` + `after_seq` spool catch-up, 40s read watchdog, `InFlightTurnMeta.blocked` hydration, and idempotent `client_turn_id` prompt retries. |
| **Terminal Reconnect** | [`terminal_reconnect_controller.dart`](../mobile/lib/features/terminal/application/terminal_reconnect_controller.dart) & [`terminal_screen.dart`](../mobile/lib/features/terminal/presentation/terminal_screen.dart) | 5-attempt PTY WebSocket auto-reconnect (`1s -> 2s -> 5s`) with forced resize synchronization, scrollback preservation, `[Tap to Reconnect]` manual banner, and reconnection on `AppLifecycleState.resumed`. |
| **Lifecycle Foreground Sync** | [`app_lifecycle_sync_observer.dart`](../mobile/lib/core/services/app_lifecycle_sync_observer.dart) | Debounced (`>= 2s`) foreground sync (`refreshHosts`, `refreshSessions`, `refreshNodes`, `refreshWorkspaces`) on `AppLifecycleState.resumed`, plus 30s offline-host health probe. |
| **Optimistic Rollback** | [`fleet_providers.dart`](../mobile/lib/core/providers/fleet_providers.dart) | Concurrent-SSE-safe optimistic rollback returning `Future<bool>` across session mutation actions (`respondToSession`, `terminateSession`, `deleteSession`, `archiveSession`, `resumeSession`, `restartSession`, `handoverSession`). Surfaces error feedback on failure without false positive toasts. |

---

## 7. Implemented Phase 7: Mobile Native Session Views & Read-Only Transcript

Phase 7 establishes a 3-surface session model (interactive Chat, live Terminal, read-only Transcript) with central routing and modular presentation components:

| Subsystem | File Reference | Architecture & Native Routing Behavior |
| :--- | :--- | :--- |
| **Session Navigator** | [`session_navigator.dart`](../mobile/lib/core/navigation/session_navigator.dart) | Central router. Routes headless sessions to `ChatScreen` and tmux to `TerminalScreen` (or updates `selectedTabletSessionProvider` on tablet). Clears unread badges. |
| **Interactive Chat Screen** | [`chat_screen.dart`](../mobile/lib/features/chat/presentation/chat_screen.dart), [`chat_session_app_bar.dart`](../mobile/lib/features/chat/presentation/chat_session_app_bar.dart) & [`chat_composer_bar.dart`](../mobile/lib/features/chat/presentation/chat_composer_bar.dart) | Dedicated headless chat view. Houses live SSE stream controller, Take-the-Wheel PTY promotion, 1-tap `View Transcript`, command cards, and embedded tablet support. |
| **Read-Only Transcript Screen** | [`transcript_screen.dart`](../mobile/lib/features/transcript/presentation/transcript_screen.dart) | Pure read-only transcript viewer. Features inline search filter, match counter, Copy Markdown, Auto-Read TTS, and loop-safe session button. |
| **Fleet Session Card & Detail** | [`fleet_session_card.dart`](../mobile/lib/features/fleet/presentation/fleet_session_card.dart) & [`session_detail_sheet.dart`](../mobile/lib/features/fleet/presentation/session_detail_sheet.dart) | `FleetSessionCard` renders `CHAT`/`PTY` badges. `SessionDetailSheet` provides mode-matched actions (**`Open Chat`** / **`Open Terminal`**) and **`Transcript`**. |
| **Attention Queue Routing** | [`attention_screen.dart`](../mobile/lib/features/attention/presentation/attention_screen.dart) | Mode-aware Pending buttons (**`Open Chat`** / **`Live Terminal`** + **`Transcript`**). In-Progress card tap routes directly via `SessionNavigator.openSession`. |
| **Shared Turn & Tool Modules** | [`transcript_turn_bubble.dart`](../mobile/lib/features/transcript/presentation/transcript_turn_bubble.dart), [`transcript_tool_widgets.dart`](../mobile/lib/features/transcript/presentation/transcript_tool_widgets.dart) & [`transcript_checklist_card.dart`](../mobile/lib/features/transcript/presentation/transcript_checklist_card.dart) | Modular presentation components. Render Markdown bubbles, tool invocations, inline turn checklists, and reasoning accordions across Chat and Transcript. |
| **Markdown Link Handler** | [`markdown_link_handler.dart`](../mobile/lib/core/utils/markdown_link_handler.dart) & [`external_url_launcher.dart`](../mobile/lib/core/services/external_url_launcher.dart) | Handles taps in `TranscriptTurnBubble`, `HeadlessQuestionCard`, and `DeliverableMarkdownModal` (`SelectionArea` + `selectable: false` avoids `flutter_markdown 0.6.23` tap/selection crashes); opens `http(s)` via `dev.ackbar.app/launcher` (`allowHttp: true`), copies local paths, blocks unsafe schemes. |
| **Subagents Dock & Host Resolver** | [`subagents_dock.dart`](../mobile/lib/features/transcript/presentation/subagents_dock.dart) & [`session_host_resolver.dart`](../mobile/lib/core/utils/session_host_resolver.dart) | Collapsible subagents dock and live session host resolver. |

---

## 8. Adaptive Tablet Mode (`>= 650 dp`)

Adaptive Tablet Mode optimizes touchscreen Chromebooks and tablets (`effectiveShortestSide >= 650 dp || width >= 1000 dp`) while keeping phone layouts unchanged below `650 dp`:

| Component | File Reference | Breakpoint & Adaptive Behavior |
| :--- | :--- | :--- |
| **Breakpoints** | [`responsive_breakpoints.dart`](../mobile/lib/core/layout/responsive_breakpoints.dart) | Checks `min(width, height + viewInsets.bottom) >= 650 || width >= 1000` so docked keyboards retain tablet mode. |
| **Navigation Rail** | [`ackbar_nav_rail.dart`](../mobile/lib/core/widgets/ackbar_nav_rail.dart) & [`main_navigation_shell.dart`](../mobile/lib/features/main_navigation_shell.dart) | Renders a `72 dp` left rail with semantic badges (`attentionCount`, `plansCount`, `hostsCount`), replacing `AckbarBottomNav`. |
| **Fleet Workspace** | [`tablet_fleet_workspace.dart`](../mobile/lib/features/fleet/presentation/tablet_fleet_workspace.dart), [`fleet_tree_pane.dart`](../mobile/lib/features/fleet/presentation/fleet_tree_pane.dart) & [`fleet_empty_workspace.dart`](../mobile/lib/features/fleet/presentation/fleet_empty_workspace.dart) | Shows `320 dp` `FleetTreePane` with `WorkspaceDropdown` (`maxWidth: 96`, `+` passes `initialNodePath` to `NewSessionSheet`) + `FleetEmptyWorkspace` at `>= 900 dp`, or drawer + `AckbarAppBar` dropdown below `900 dp`. |
| **Rotation & Drafts** | [`tablet_workspace_provider.dart`](../mobile/lib/core/providers/tablet_workspace_provider.dart) & [`session_navigator.dart`](../mobile/lib/core/navigation/session_navigator.dart) | Preserves live `ChatScreen`/`TerminalScreen` state across rotation via `GlobalObjectKey`; stores per-session prompt drafts and jumps cross-tab taps to Fleet. |
| **Work Board Kanban** | [`tablet_work_board_kanban.dart`](../mobile/lib/features/tasks/presentation/tablet_work_board_kanban.dart) | Renders 4-column task pillars at `>= 960 dp` and horizontally scrollable 2-column pillars at `< 960 dp`. |
| **Attention Split View** | [`tablet_attention_view.dart`](../mobile/lib/features/attention/presentation/tablet_attention_view.dart) & [`tablet_attention_detail_pane.dart`](../mobile/lib/features/attention/presentation/tablet_attention_detail_pane.dart) | Splits at `>= 720 dp` into a `320 dp` segmented queue list and centered `640 dp` detail card with `TerminalAccessoryBar`. |
| **Right Side Sheets** | [`adaptive_side_sheet.dart`](../mobile/lib/core/widgets/adaptive_side_sheet.dart) | Opens `TranscriptScreen`, `DeliverableMarkdownModal`, `PlanDiffViewerModal` (`600 dp`), and `HeadlessConfigSheet`, `SessionDetailSheet`, `NewSessionSheet` (`580 dp`) right-anchored on tablet; applies `useSafeArea`, `enableDrag`, and `0.88` max-height on phone. |
| **2-Column Card Grids** | [`adaptive_card_grid.dart`](../mobile/lib/core/widgets/adaptive_card_grid.dart) | Renders [`hosts_screen.dart`](../mobile/lib/features/hosts/presentation/hosts_screen.dart) and [`plans_screen.dart`](../mobile/lib/features/plans/presentation/plans_screen.dart) cards in 2-column grids (`maxWidth: 1120 dp`) at `>= 840 dp`. |
| **Keyboard Compaction** | [`chat_session_app_bar.dart`](../mobile/lib/features/chat/presentation/chat_session_app_bar.dart) & [`chat_composer_bar.dart`](../mobile/lib/features/chat/presentation/chat_composer_bar.dart) | Shrinks AppBar to `40 dp` and hides pill/footer bars when remaining height `< 480 dp`, keeping `320 dp` tree fixed. |
