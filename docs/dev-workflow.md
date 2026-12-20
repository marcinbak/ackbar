# Dev Workflow Manifest

Project facts for the `dev-workflow` skill. The skill owns the process; this
file owns the facts. Architectural conventions and core system constraints live in
[AGENTS.md](../AGENTS.md) and the subsystem guides in [docs/](./) — this file points to them, never copies them.

---

## Tracker

| Key | Value |
|---|---|
| tracker | none — project uses [docs/backlog.md](backlog.md) and branch-keyed runs |
| project_key | none |
| jira_base_url | none |
| ready_statuses | none |
| in_progress_status | none |
| pr_open_status | none |

## Naming

| Key | Pattern |
|---|---|
| branch_pattern | `{type}/{slug}` (e.g. `feat/dispatcher-jev`, `fix/test-headless`, `docs/dev-workflow`) |
| pr_title_pattern | `{type}({subsystem}): {brief description}` |
| commit_pattern | `{type}({subsystem}): {brief description}` |

---

## Commands

`ci` = CI already gates this on every PR.

`ci` values: `✅ <workflow>` (hard gate), `⚠️ warning-only` (runs but cannot
fail the job), `❌ not gated`, or `—` (not run in CI).

| Capability | Command | T0 | CI | Notes |
|---|---|---|---|---|
| install | `go mod tidy && (cd mobile && flutter pub get)` | | ✅ CI | Installs Go module dependencies and Flutter packages. |
| format | `gofmt -w . && (cd mobile && dart format .)` | | — | Formats all Go files and Dart mobile code. |
| verify-t0 | `./scripts/verify-t0.sh` | ✅ | — | Canonical T0 gate: version check (✅ CI), gofmt (✅ CI), go vet (—), AGENTS.md <= 160 (—), TestMain isolation (—), changed `.dart` `dart format` (—), race tests (✅ CI), native build (✅ CI), darwin/arm64 build (—), web JS tests (—), and conditional mobile gates (`flutter pub get --enforce-lockfile`, `flutter analyze --no-pub`, `flutter test --no-pub` when non-`app_version.dart` `mobile/` files change). |
| lint | `if [ -n "$(gofmt -l .)" ]; then echo "Unformatted Go code:"; gofmt -l .; exit 1; fi && [ "$(wc -l < AGENTS.md)" -le 160 ] && (cd mobile && dart format --output=none --set-exit-if-changed . && flutter analyze --no-fatal-infos)` | ✅ | — | Go formatting and mobile checks run in CI (✅ CI); AGENTS.md <= 160 is local-only (—). |
| version check | `./scripts/bump-version.sh --check` | ✅ | ✅ CI | Enforces version bump above `origin/main` and syncs mobile `AppVersion`. |
| typecheck | `go vet ./... && (cd mobile && flutter analyze --no-fatal-infos)` | ✅ | — | Flutter analyzer runs in CI (✅ CI); go vet is local-only (—). |
| unit test | `go test -v ./... && (cd mobile && flutter test)` | ✅ | ✅ CI | Runs complete Go test suite (daemon, provider, relay, router, tmux) and Flutter unit/widget tests. |
| compile/bundle gate | `CGO_ENABLED=0 go build -o /dev/null ./cmd/ackbard ./cmd/ackbar ./cmd/ackbar-hook ./cmd/ackbar-relay` | ✅ | ✅ CI | **Catches broken imports, package syntax errors, and missing symbols across all four binaries.** |
| build artifact | `go build -o bin/ackbard ./cmd/ackbard && go build -o bin/ackbar ./cmd/ackbar && go build -o bin/ackbar-hook ./cmd/ackbar-hook && go build -o bin/ackbar-relay ./cmd/ackbar-relay` | | — | Produces standalone CGO-free executables in `bin/`. For local install, atomically move: `mv -f bin/<name> ~/.local/bin/<name>` (never `rm` or overwrite live binaries directly). |
| install to device | `cd mobile && flutter run` | | — | Installs and runs the Flutter companion app on an attached device or simulator. |
| e2e | `none — integration covered by internal/daemon and internal/relay end-to-end Go test suites and mobile widget tests` | | — | `TestServer_Integration` and `TestRelay_EndToEnd` run full HTTP/WebSocket loops in unit tests. |

**T0 set:** verify-t0 (`./scripts/verify-t0.sh`) — covers version check, lint, typecheck, changed `.dart` formatting, Go/JS unit tests, compile/bundle gates, and conditional `mobile/` `flutter analyze --no-pub` + `flutter test --no-pub` (skipped when only `app_version.dart` changed).

### PR Version Bumping
Every pull request MUST increment `internal/version/VERSION` above `origin/main`. Run `./scripts/bump-version.sh` before committing and creating a PR. The script also syncs mobile `AppVersion` in `mobile/lib/core/constants/app_version.dart`. The version bump and mobile parity are verified via `T0` (`./scripts/bump-version.sh --check`) and in GitHub Actions CI (`Verify Version Bump`).

---

## Runtime

| Key | Value |
|---|---|
| worktree_location | `.worktrees/<branch-name>` (gitignored), branched from `origin/main` |
| dependency_install_rule | Run `go mod tidy` in the worktree root. Run `flutter pub get` in `mobile/` if mobile files are touched. |
| device_acquisition | Desktop daemon / Web GUI runs locally on macOS/Linux (`127.0.0.1:7777`). Mobile companion app runs on booted iOS Simulator (`xcrun simctl boot <udid>`) or Android Emulator. For isolated mobile N9 verification, use `./scripts/verify-mobile-daemon.sh start|status|stop --device <emulator-udid> [--port <port>] [--foreground] [--mock-agents] [--seed]` (transient daemon on a free ephemeral port != 7777 or explicit `--port`, with isolated temp SQLite DB, isolated `TMUX_TMPDIR`, and `adb reverse`, leaving `:7777` and user DB untouched). |
| build_flags | Always compile pure Go with `CGO_ENABLED=0` to ensure compatibility with pure Go SQLite (`modernc.org/sqlite`). |
| install_caveats | The daemon `ackbard` is managed locally via `launchctl` on macOS (`launchctl kickstart -k gui/$(id -u)/com.marcinbak.ackbard`) or `systemd` on Linux (`systemctl --user restart ackbard`); never run `ackbard &` directly while `launchctl` or `systemd` supervises `:7777`. Always install binaries atomically (`go build -o bin/<name>` then `mv -f bin/<name> ~/.local/bin/<name>`; never `rm ~/.local/bin/ackbar-hook` or `go build` directly onto live binaries). |
| device_automation | Use the `agent-device`, `ios-simulator`, or `android-emulator` skills for companion app automation. Use `./scripts/verify-mobile-daemon.sh start|status|stop --device <emulator-udid> [--port <port>] [--foreground] [--mock-agents] [--seed]` for isolated mobile daemon verification (ephemeral port != 7777 or explicit `--port` + isolated temp SQLite DB + isolated `TMUX_TMPDIR`, keeping `:7777` and user DB untouched). |
| design_tool | none — desktop web UI and mobile companion app follow the cyberpunk/glassmorphic terminal design system documented in `docs/web.md` and `docs/mobile.md`. |
| design_link_location | none |

### E2E flows

Integration flows are built into automated test suites (`internal/daemon/server_test.go`, `internal/relay/relay_test.go`, and `mobile/test/`).

Excluded flows and why:
- **Production tunnel relay connections** — automated tests spin up ephemeral local WebSocket listeners; never connect tests to public relay endpoints.
- **External agent hook execution** — real `claude`, `codex`, or `agy` CLI processes require interactive login; mock hooks and stdin shims are tested instead.

---

## Ship

| Key | Value |
|---|---|
| merge_policy | `auto` — once T0 gates, N6–N8 three-way review, and CI checks pass, agents automatically merge PRs (`gh pr merge --squash --delete-branch`) and clean up the worktree |
| announce_channel | none — personal open-source project |
| cc_resolution | none |
| doc_update_targets | `AGENTS.md` (conventions, package layout), `docs/*.md` (architecture, daemon, providers, web, mobile, backlog) |

---

## Skip rules

N9 (on-device companion verification) is skipped when the change matches:
- Only backend daemon (`internal/daemon/**`, `cmd/ackbard/**`, `internal/relay/**`, `internal/tmux/**`, `internal/router/**`) or CLI / web GUI (`cmd/ackbar/**`, `web/**`) changed (runtime surface is desktop / web browser).
- Only documentation (`docs/**`, `AGENTS.md`, `README.md`) changed.
- Only CI workflows (`.github/**`) or GoReleaser config (`.goreleaser.yaml`) changed.

---

## Security Addendum

Project-specific risks for the N6 security reviewer, beyond generic review:
- **Security Constraint (§9):** `ackbard` binds to `0.0.0.0:7777` if `-host` is omitted; pass `-host 127.0.0.1` for loopback-only binding, and always enforce `ACKBAR_TOKEN` alongside `-host 127.0.0.1` when exposing remotely or via outbound `-relay` (which only authenticates daemon registration).
- **CGO-Free SQLite:** Always maintain pure Go database drivers (`modernc.org/sqlite`). Never introduce CGO.
- **PTY & Command Injection:** Process supervision via tmux must pass commands and prompts through sanitized arguments (`tmux.SendInput` with literal mode `-l`) to prevent shell escape or code injection.
- **No Hardcoded Secrets:** Never hardcode API keys or credentials (e.g. `TYPESAFE_API_KEY`, Cloudflare tokens) into binaries or git commits; persist user settings in SQLite or retrieve from environment variables.

---

## Model Overrides

Optional. Overrides the skill's routing rubric:
- Daemon networking, process supervision (`internal/tmux`, `internal/relay`), SQLite schema migrations, and authentication changes are planned and reviewed on large tier (`opus` / `pro`) regardless of file count.
