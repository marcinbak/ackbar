# ⚓ Ackbar

> **Lightweight, cross-machine control plane and session manager for autonomous AI coding agents.**

[![Version](https://img.shields.io/github/v/tag/marcinbak/ackbar?color=6366f1&label=version)](https://github.com/marcinbak/ackbar/tags)
[![Go Version](https://img.shields.io/badge/go-1.25+-00ADD8.svg)](https://golang.org)
[![Pure Go SQLite](https://img.shields.io/badge/sqlite-CGO--free-blue.svg)](https://modernc.org/sqlite)
[![Flutter](https://img.shields.io/badge/flutter-3.19+-02569B.svg)](https://flutter.dev)
[![License: Apache 2.0](https://img.shields.io/badge/License-Apache_2.0-blue.svg)](LICENSE)
[![Platform](https://img.shields.io/badge/platform-macOS%20%7C%20Linux%20%7C%20iOS%20%7C%20Android-lightgrey.svg)]()

---

![Ackbar Web Dashboard Preview](docs/images/dashboard_preview.png)

---

## 🧭 What is Ackbar?

**Ackbar** is a unified developer control plane designed to monitor, organize, and interact with autonomous AI coding agents (**Claude Code**, **Google Antigravity**, **OpenAI Codex**, **xAI Grok**, and **OpenCode**) running across all your local workstations, remote GPU compute boxes, and cloud virtual machines.

Ackbar brings your entire multi-agent fleet into a single pane of glass with real-time process supervision, headless execution, Work Board orchestration, context window token meters, conversational chat transcripts, in-place tmux terminal attachment, and single-tap unblocking.

---

## 🎯 What Problem Does Ackbar Solve?

As AI software engineering scales from single-prompt experiments to multiple parallel agent sessions across multiple machines, developers face critical coordination hurdles:

* 🧩 **Context Fragmentation:** Keeping track of 5 agents across 3 machines and repositories without losing context.
* ⏳ **Invisible Blockers:** Agents idling unnoticed for hours waiting on permissions or questions.
* 🔌 **Detached Terminal Nightmare:** Juggling SSH connections and manual `tmux` window splits.
* 📊 **Token & Context Blindness:** Running into sudden model context degradation without visibility into 200k vs 1M token limits.
* 🔀 **Editor Disconnection:** Tedious manual navigation between terminal sessions and editor workspaces.

---

## 🖥️ Supported User Interfaces

Ackbar provides two purpose-built client interfaces alongside the `ackbar` CLI:

```
┌─────────────────────────────────────────────────────────────────────────────┐
│                           ACKBAR CLIENT INTERFACES                          │
│                                                                             │
│         ┌─────────────────────┐             ┌─────────────────────┐         │
│         │   📱 Mobile App     │             │   🌐 Web Dashboard  │         │
│         │   (iOS & Android)   │             │   & Desktop PWA     │         │
│         │   docs/mobile.md    │             │   docs/web.md       │         │
│         └──────────┬──────────┘             └──────────┬──────────┘         │
└────────────────────┼───────────────────────────────────┼────────────────────┘
                     │                                   │
                     └─────────────────┬─────────────────┘
                                       ▼
┌─────────────────────────────────────────────────────────────────────────────┐
│                        LOCAL DAEMON ENGINE (ackbard)                        │
│                 (HTTP Server, SQLite DB, Tmux Supervisor)                   │
└─────────────────────────────────────────────────────────────────────────────┘
```

### 📱 1. Mobile Companion App (iOS & Android)
A native cross-platform companion built with Flutter and Riverpod:
* **Attention Queue & Fullscreen Mode:** Swipe through blocked sessions, select choices or dictate answers, and tap **Submit Choice** to unblock sessions from anywhere.
* **Chat-Style Conversation Transcripts:** Right-aligned user bubbles, left-aligned agent responses, collapsible tool pills (`🛠️ Bash`, `🛠️ Read`), and thought process accordions.
* **Live Interactive Terminal:** WebSocket-powered PTY terminal with auto-fit resizing, horizontal scrollbar, and touch accessory keyboard keys (`[Esc]`, `[Tab]`, `[Ctrl+C]`, `[Enter]`).
* **Tailscale Mesh Integration:** Native multi-host remote monitoring over private Tailscale VPNs.
* 📖 **[Read the Mobile App Documentation](docs/mobile.md)**

---

### 🌐 2. Web Dashboard & Desktop PWA
A zero-dependency browser control plane served directly by `ackbard` (`http://127.0.0.1:7777`):
* **Multi-Tab Terminal Multiplexer:** High-speed `xterm.js` multiplexing across local and remote sessions.
* **Command Palette (`Cmd+K`):** Instant fuzzy navigation and session hopping.
* **One-Click VS Code Integration:** Launch local and remote SSH workspaces directly into VS Code.
* **Drag-and-Drop Organization:** Customizable project and category folder trees.
* 📖 **[Read the Web Dashboard Documentation](docs/web.md)**

---

## ✨ Key Capabilities

| Capability | Summary | Reference |
| :--- | :--- | :--- |
| **Headless Execution Mode** | Turn-by-turn detached streaming workers (default for MCP spawns) with live mode switching to `tmux`. | [Daemon Engine](docs/daemon.md#headless-execution-engine-internaldaemonheadlessgo) |
| **Work & Fleet Kanban Board** | 4-pillar task board (`NEW`, `IN_PROGRESS`, `REVIEW`, `DONE`) with capability-aware host routing and PR merge. | [Work Overview](docs/work-overview/README.md) |
| **Workspace Notes** | Keep-style scratchpads and checklists scoped by workspace or project with peer sync. | [Web Dashboard](docs/web.md) |
| **Supervisor MCP Server** | Pure Go `ackbar mcp` server exposing task, session, host, workspace, and note tools. | [Voice & Supervisor](docs/voice-companion.md) |
| **Multi-Account Profiles** | Isolate agent auth profiles (`ackbar account`) and assign per-workspace account defaults. | [Daemon Engine](docs/daemon.md) |
| **Skills Sync** | Provision `ackbar-tasks` skills and sync shared skill repositories across agents (`ackbar agent setup`). | [Providers](docs/providers.md) |
| **Push Notifications** | `ntfy.sh` alerts with `ackbar://` mobile deep-links when sessions block or enter review. | [Daemon Engine](docs/daemon.md) |
| **Voice Companion** | Lazy 2-tier speech summaries, auto-read toggle, mic dictation, and commuter quick-reply chips. | [Voice Companion](docs/voice-companion.md) |

---



## 🚦 Live Status Indicators

| Indicator | Status | Meaning |
| :--- | :--- | :--- |
| `⚙️` *(animated)* | **Working** | Agent is actively generating responses or executing tools. |
| `❓` | **Blocked** | Agent is paused awaiting developer permission, choice, or confirmation. |
| `✅` | **Idle** | Agent completed its turn and is waiting for the next user prompt. |
| `⏹️` | **Ended** | Session was terminated, exited, or cleared into a new turn. |
| `🛑` | **Failed** | Agent process crashed or exited with an error. |
| `◌` | **Standby** | Unmanaged process or host daemon is disconnected. |

> 💡 **Unread State Dimension:** When a session shifts to **Blocked** (`❓`) or **Idle** (`✅`), an unread glowing indicator appears. Viewing the session from the Web Dashboard or Mobile Companion automatically marks it as read.

---

## 🚀 Quickstart Guide

### 1. Installation

#### Option A: Homebrew (macOS & Linux — Recommended)
```bash
# Add official Homebrew tap and install binaries
brew tap marcinbak/ackbar https://github.com/marcinbak/ackbar
brew install ackbar

# Start background daemon service
brew services start ackbar
```

#### Option B: Build from Source (Go 1.25+)
```bash
# Clone repository
git clone https://github.com/marcinbak/ackbar.git
cd ackbar

# Build binaries into ~/.local/bin
go build -o ~/.local/bin/ackbard ./cmd/ackbard
go build -o ~/.local/bin/ackbar ./cmd/ackbar
go build -o ~/.local/bin/ackbar-hook ./cmd/ackbar-hook
go build -o ~/.local/bin/ackbar-relay ./cmd/ackbar-relay

# Start daemon (loopback-only; binds 0.0.0.0:7777 if -host is omitted)
ackbard -host 127.0.0.1
```

> 📖 **Full Distribution & Service Management Guide:** See [docs/distribution.md](docs/distribution.md).

### 2. Setup Hooks & Agents
Configure agent lifecycle hooks, MCP servers, and shared skills:
```bash
# Install binaries to ~/.local/bin, configure hooks, and provision MCP + skills
ackbar setup-hooks

# Check or sync agent MCP and skills status anytime
ackbar agent status
ackbar agent setup
```

### 3. Start Daemon
* **Homebrew:** `brew services start ackbar`
* **Standalone:** Run `ackbard -host 127.0.0.1` (or `ackbar --no-tui`).

*`ackbard` binds to `0.0.0.0:7777` by default with SQLite state in `~/.config/ackbar/ackbard.db`. Pass `-host 127.0.0.1` for localhost-only binding or set `ACKBAR_TOKEN` for authenticated access.*

### 4. Launch Your Interface of Choice
* **Web GUI / CLI:** Run `ackbar` or open [http://127.0.0.1:7777](http://127.0.0.1:7777) in your browser.
* **Mobile App:** Run `cd mobile && flutter run` (or install via TestFlight / APK).

### CLI Subcommands (`ackbar`)

| Command / Flag | Description |
| :--- | :--- |
| `web`, `gui` | Launch the Web GUI in your browser (default). |
| `setup-hooks` | Install binaries and configure agent hooks, MCP, and skills. |
| `setup-codesign` | Configure persistent macOS code signing for TCC permissions. |
| `agent`, `agents` | Inspect status or provision agent MCP servers and skills. |
| `account`, `accounts` | Manage multi-account agent profiles and authentication. |
| `mcp` | Run the Ackbar Supervisor MCP server over stdio. |
| `update`, `upgrade` | Update Ackbar binaries to the latest GitHub release. |
| `check-update` | Check GitHub for newer Ackbar releases. |
| `version` | Print version information and exit. |
| `--no-tui` | Ensure `ackbard` is running without opening a browser tab. |

---

## 🔗 Adding Remote Hosts

Ackbar aggregates multiple compute nodes over **SSH tunnels**, **Tailscale**, **Cloudflare Tunnels**, or **`ackbar-relay`** outbound WebSocket tunnels with **`ACKBAR_TOKEN`** authentication:

1. Start `ackbard` on the remote machine bound to loopback with `ACKBAR_TOKEN` (`ackbar-relay` only authenticates daemon registration, so `ACKBAR_TOKEN` is still required alongside `-relay`):
   ```bash
   ACKBAR_TOKEN="<secret>" ackbard -host 127.0.0.1 -port 7777
   ```
2. Connect using one of:
   * **SSH Tunnel:** `ssh -N -L 7778:127.0.0.1:7777 user@gpu-box`
   * **Tailscale / Cloudflare Tunnel / `ackbar-relay`:** Proxy via `tailscale serve` (or bind `-host <tailscale-ip>`), Cloudflare Tunnel, or outbound reverse relay (`ACKBAR_TOKEN="<secret>" ackbard -host 127.0.0.1 -relay wss://...`).
3. Register the host in Ackbar:
   * **Web:** Click **`+ Host`** in the navbar and enter the endpoint (e.g. `http://127.0.0.1:7778`).
   * **Mobile:** Add host endpoint and token in the **Hosts** tab.

> 📖 **Networking & Security Details:** See [docs/networking-and-remote-access.md](docs/networking-and-remote-access.md) and [docs/architecture.md](docs/architecture.md).

---

## 📚 Documentation Index

Comprehensive guides for every component and subsystem are available in the `docs/` directory:

### 🖥️ User Interfaces
* 📱 **[Mobile App (iOS & Android)](docs/mobile.md):** Attention queue, chat transcripts, mobile terminal, and Tailscale setup.
* 🌐 **[Web Dashboard & PWA](docs/web.md):** Browser control plane, xterm.js multiplexing, and command palette.

### ⚙️ Architecture & Infrastructure
* 🌍 **[Networking & Remote Access Guide](docs/networking-and-remote-access.md):** Connect across the internet via Cloudflare Tunnels, Ackbar Outbound Relay (`ackbar-relay`), Dynamic DNS/Caddy reverse proxies, or Tailscale mesh VPNs.
* 🌐 **[Architecture & Networking Topology](docs/architecture.md):** Multi-host topology, SSH tunneling, and security model.
* ⚙️ **[Daemon Engine & API Reference](docs/daemon.md):** REST endpoints, SQLite persistence, SSE streaming, and PTY multiplexer.
* 🤖 **[Agent Providers & Token Limits](docs/providers.md):** Claude Code, Antigravity, Codex, Grok, and OpenCode integrations and token window calculation.
* 🏷️ **[Session Naming & Caching](docs/session-naming.md):** Title resolution hierarchy and tiered metadata caching rules.
* 📋 **[Work & Fleet Overview Dashboard](docs/work-overview/README.md):** 4-pillar Kanban lifecycle, capability routing, and `ackbar mcp` tools.
* 🎙️ **[Voice Companion & Audio Briefings](docs/voice-companion.md):** Conversational speech architecture and audio briefing pipeline.
* 🔨 **[Building & Testing](docs/building.md):** Prerequisites, build commands, and test suites.
* 🛠️ **[Development Workflow Manifest](docs/dev-workflow.md):** Verification tiers (`T0`–`T3`), worktree rules, and CI gates.
* 📦 **[Distribution & Upgrades](docs/distribution.md):** Packaging, Homebrew formulas, and GoReleaser automation.
* 🗺️ **[Backlog & Roadmap](docs/backlog.md):** Master feature roadmap and active milestones.

---

## 🤝 Contributing

Contributions are welcome! Whether you are reporting a bug, proposing an improvement, or writing code, please review our **[Contributing Guidelines](CONTRIBUTING.md)** and **[Architecture & Design Rules (AGENTS.md)](AGENTS.md)** before submitting a Pull Request.

All contributions must follow our PR-based Git Worktree workflow and pass the test suite.

---

## ⚖️ Trademarks

All product and company names (Claude, OpenAI, Google, xAI, OpenCode) are trademarks™ or registered® trademarks of their respective holders. Use of them in Ackbar does not imply any affiliation with or endorsement by them.

---

## 📄 License

Ackbar is open-source software licensed under the **[Apache License 2.0](LICENSE)**.
