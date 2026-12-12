# Ackbar Architecture & Technical Design

## 1. System Overview

Ackbar is a cross-machine control plane and session manager designed to monitor, supervise, and organize agentic programming sessions (`Claude Code`, `OpenAI Codex`, `Google Antigravity`, `xAI Grok`, `OpenCode`).

```
+-------------------------------------------------------------------------+
|                  CLIENTS (Web Dashboard, Mobile App, CLI)               |
|      (xterm.js multiplexer, Flutter Companion, and ackbar CLI tool)    |
+--------------------+--------------------------------+-------------------+
                     |                                | (SSH / Relay / VPN)
                     v                                v
+------------------------------------+   +------------------------------------+
|        LOCAL ACKBAR DAEMON         |   |        REMOTE ACKBAR DAEMON        |
|       (ackbard @ 0.0.0.0:7777)     |   |     (ackbard @ remote :7777)       |
+-----------------+------------------+   +-----------------+------------------+
                  |                                        |
  +---------------+---------------+        +---------------+---------------+
  |               |               |        |               |               |
  v               v               v        v               v               v
SQLite DB     SSE Events      Hook API  SQLite DB     SSE Events      Hook API
(~/.config/   (/v1/events)  (/v1/hooks) (~/.config/   (/v1/events)  (/v1/hooks)
ackbar/ackbard.db)                      ackbar/ackbard.db)
```

---

## 2. Core Components

1. **`ackbard` (Daemon Server):**
   * Binds to `0.0.0.0:7777` by default (pass `-host 127.0.0.1` for loopback-only binding).
   * Pure Go embedded SQLite engine (`modernc.org/sqlite`) at `~/.config/ackbar/ackbard.db`.
   * High-throughput JSON hook ingestion endpoint (`/v1/hooks/<agent>`).
   * Real-time Server-Sent Events (SSE) broadcast stream (`/v1/events`).
   * Background process scanner combining `tmux list-panes` and OS process table (`ps`).
2. **`ackbar` (CLI & Setup Utility):**
   * Launches the browser-based Web GUI (`http://127.0.0.1:7777`).
   * Configures lifecycle hooks for supported agent platforms (Claude Code, Antigravity, Grok via `setup-hooks`; Codex and OpenCode do not use automated hook installation).
   * Runs the Ackbar MCP stdio server and manages agent authentication accounts (`account`) and provisioning (`agent`).
   * Manages persistent macOS code signing (`setup-codesign`) and self-updates (`update`, `check-update`).
   * Supervised and monitored via Web Dashboard and Flutter Mobile clients.
3. **`ackbar-hook` (Hook Shim CLI):**
   * Universal stdin-to-HTTP hook adapter for CLI agents lacking native HTTP hooks.
4. **`ackbar-relay` (Outbound Reverse Tunnel Relay):**
   * Standalone reverse WebSocket relay server connecting remote `ackbard` instances without inbound open ports.

---

## 3. Cross-Machine Networking & Security Model

* **Configurable Host Binding & Token Auth:** `ackbard` binds to `0.0.0.0:7777` by default; pass `-host 127.0.0.1` for loopback-only binding or set `ACKBAR_TOKEN` for bearer/header authentication.
* **Encrypted Tunnels & Outbound Relay:** Clients connect via SSH tunnels (`ssh -L <port>:127.0.0.1:7777 <target>`), Tailscale, Cloudflare Tunnels, or `ackbar-relay` (see [networking-and-remote-access.md](networking-and-remote-access.md)).
* **Passwordless SSH Requirement:** Remote host registration and background updates leverage standard OpenSSH keys.
