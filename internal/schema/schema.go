package schema

import (
	"fmt"
	"strings"

	"ackbar/internal/mcp"
	"ackbar/internal/version"
)

const SchemaVersion = "1"

type Document struct {
	SchemaVersion string         `json:"schema_version"`
	AppVersion    string         `json:"app_version"`
	Scope         string         `json:"scope"`
	CLI           []CLICommand   `json:"cli,omitempty"`
	HTTP          []HTTPEndpoint `json:"http,omitempty"`
	MCP           []mcp.Tool     `json:"mcp,omitempty"`
}

type CLIOption struct {
	Name        string   `json:"name"`
	Type        string   `json:"type"`
	Default     string   `json:"default,omitempty"`
	Enum        []string `json:"enum,omitempty"`
	Description string   `json:"description"`
	Required    bool     `json:"required,omitempty"`
}

type CLIExitCode struct {
	Code        int    `json:"code"`
	Description string `json:"description"`
}

type CLICommand struct {
	Name        string        `json:"name"`
	Aliases     []string      `json:"aliases,omitempty"`
	Usage       string        `json:"usage"`
	Description string        `json:"description"`
	Subcommands []CLICommand  `json:"subcommands,omitempty"`
	Options     []CLIOption   `json:"options,omitempty"`
	ExitCodes   []CLIExitCode `json:"exit_codes,omitempty"`
}

type HTTPParam struct {
	Name        string   `json:"name"`
	In          string   `json:"in"`
	Type        string   `json:"type"`
	Required    bool     `json:"required,omitempty"`
	Enum        []string `json:"enum,omitempty"`
	Description string   `json:"description"`
}

type HTTPEndpoint struct {
	Pattern     string      `json:"pattern"`
	Methods     []string    `json:"methods"`
	Auth        string      `json:"auth"`
	Transport   string      `json:"transport,omitempty"`
	Description string      `json:"description"`
	Params      []HTTPParam `json:"params,omitempty"`
}

// Build constructs the machine-readable Ackbar schema document for the requested scope.
func Build(scope string) (Document, error) {
	norm := strings.ToLower(strings.TrimSpace(scope))
	if norm == "" {
		norm = "all"
	}

	doc := Document{
		SchemaVersion: SchemaVersion,
		AppVersion:    version.Version,
		Scope:         norm,
	}

	switch norm {
	case "all":
		doc.CLI = CLICommands()
		doc.HTTP = HTTPEndpoints()
		doc.MCP = mcp.GetRegisteredTools()
	case "cli":
		doc.CLI = CLICommands()
	case "http":
		doc.HTTP = HTTPEndpoints()
	case "mcp":
		doc.MCP = mcp.GetRegisteredTools()
	default:
		return Document{}, fmt.Errorf("invalid schema scope %q (valid: all, cli, http, mcp)", scope)
	}

	return doc, nil
}

// CLICommands returns the canonical specification of top-level `ackbar` CLI commands.
func CLICommands() []CLICommand {
	out := make([]CLICommand, len(cliCommands))
	copy(out, cliCommands)
	return out
}

// HTTPEndpoints returns the canonical specification of `ackbard` HTTP endpoints.
func HTTPEndpoints() []HTTPEndpoint {
	out := make([]HTTPEndpoint, len(httpEndpoints))
	copy(out, httpEndpoints)
	return out
}

var cliCommands = []CLICommand{
	{
		Name:        "web",
		Aliases:     []string{"gui"},
		Usage:       "ackbar [web|gui] [--no-tui]",
		Description: "Ensure the local ackbard daemon is running and open the Web GUI in the browser.",
		Options: []CLIOption{
			{Name: "--no-tui", Type: "boolean", Default: "false", Description: "Ensure daemon is running without opening a browser tab."},
		},
	},
	{
		Name:        "setup-hooks",
		Usage:       "ackbar setup-hooks",
		Description: "Build/install ackbar-hook and ackbard binaries and configure hooks, MCP servers, and skills.",
	},
	{
		Name:        "setup-codesign",
		Aliases:     []string{"codesign"},
		Usage:       "ackbar setup-codesign",
		Description: "Configure persistent macOS code signing for TCC permissions.",
	},
	{
		Name:        "agent",
		Aliases:     []string{"agents"},
		Usage:       "ackbar agent <status|setup|sync> [flags]",
		Description: "Inspect and provision agent providers, MCP servers, and shared skills repositories.",
		Subcommands: []CLICommand{
			{Name: "status", Aliases: []string{"list", "ls"}, Usage: "ackbar agent status", Description: "Show detected agents, MCP registration status, and skills repo state."},
			{Name: "setup", Aliases: []string{"configure", "install"}, Usage: "ackbar agent setup [--agent all|<name>] [--skills-repo-url <url>] [--skills-repo-path <dir>] [--clone]", Description: "Register Ackbar MCP server, install skills, and sync skills repo."},
			{Name: "sync", Usage: "ackbar agent sync [--skills-repo-url <url>] [--skills-repo-path <dir>] [--clone]", Description: "Sync configured external skills repository."},
		},
	},
	{
		Name:        "account",
		Aliases:     []string{"accounts"},
		Usage:       "ackbar account <list|add|remove|default|login|help> [flags]",
		Description: "Manage agent profiles and authentication accounts.",
		Subcommands: []CLICommand{
			{Name: "list", Aliases: []string{"ls"}, Usage: "ackbar account list", Description: "List all configured accounts."},
			{Name: "add", Usage: "ackbar account add <agent> <name> [--display-name <name>] [--api-key <key>] [--config-dir <path>] [--default] [--all-hosts] [--login]", Description: "Add a new agent account profile."},
			{Name: "remove", Aliases: []string{"rm", "del", "delete"}, Usage: "ackbar account remove <id>", Description: "Remove a non-default account profile."},
			{Name: "default", Usage: "ackbar account default <id>", Description: "Set an account profile as default for its agent."},
			{Name: "login", Usage: "ackbar account login <id>", Description: "Spawn and attach to an interactive tmux login session."},
			{Name: "help", Usage: "ackbar account help", Description: "Show account subcommand help."},
		},
	},
	{
		Name:        "mcp",
		Usage:       "ackbar mcp",
		Description: "Run the Ackbar MCP server over stdio.",
	},
	{
		Name:        "wait",
		Usage:       "ackbar wait <session-id> [--until blocked,idle,done,error] [--timeout 5m] [--json] [--daemon <url>] [--token <tok>]",
		Description: "Block until a session transitions to one of the target states, is deleted, is missing, or times out.",
		Options: []CLIOption{
			{Name: "--until", Type: "string", Default: "blocked,idle,done,error", Enum: []string{"working", "blocked", "idle", "done", "ended", "failed", "error", "deleted"}, Description: "Comma-separated target states to wait for."},
			{Name: "--timeout", Type: "duration", Default: "5m", Description: "Maximum wait duration before returning timeout (0 disables timeout)."},
			{Name: "--json", Type: "boolean", Default: "false", Description: "Output single-line JSON WaitResult to stdout."},
			{Name: "--daemon", Type: "string", Description: "Daemon base URL (defaults to ACKBAR_DAEMON_URL or http://127.0.0.1:7777)."},
			{Name: "--token", Type: "string", Description: "Bearer auth token (defaults to ACKBAR_TOKEN or ~/.config/ackbar/token)."},
		},
		ExitCodes: []CLIExitCode{
			{Code: 0, Description: "Matched target state"},
			{Code: 1, Description: "Usage, auth, or transport error"},
			{Code: 2, Description: "Timed out before reaching target state"},
			{Code: 3, Description: "Session not found"},
			{Code: 4, Description: "Session deleted while deleted was not targeted"},
			{Code: 130, Description: "Canceled by SIGINT or SIGTERM"},
		},
	},
	{
		Name:        "api",
		Usage:       "ackbar api schema [--scope all|cli|http|mcp] [--pretty]",
		Description: "Inspect self-describing Ackbar CLI, HTTP, and MCP schemas.",
		Subcommands: []CLICommand{
			{
				Name:        "schema",
				Usage:       "ackbar api schema [--scope all|cli|http|mcp] [--pretty]",
				Description: "Print the machine-readable Ackbar schema JSON to stdout.",
				Options: []CLIOption{
					{Name: "--scope", Type: "string", Default: "all", Enum: []string{"all", "cli", "http", "mcp"}, Description: "Schema section to emit."},
					{Name: "--pretty", Type: "boolean", Default: "false", Description: "Format JSON with 2-space indentation."},
				},
			},
		},
	},
	{
		Name:        "update",
		Aliases:     []string{"upgrade"},
		Usage:       "ackbar update [--force]",
		Description: "Update Ackbar to the latest release.",
		Options: []CLIOption{
			{Name: "--force", Type: "boolean", Default: "false", Description: "Re-install even when already on the latest version."},
		},
	},
	{
		Name:        "check-update",
		Usage:       "ackbar check-update",
		Description: "Check GitHub for newer Ackbar releases.",
	},
	{
		Name:        "version",
		Usage:       "ackbar version",
		Description: "Print version information and exit.",
	},
	{
		Name:        "help",
		Usage:       "ackbar help",
		Description: "Show CLI usage information.",
	},
}

var httpEndpoints = []HTTPEndpoint{
	{
		Pattern:     "/healthz",
		Methods:     []string{"GET"},
		Auth:        "public",
		Transport:   "json",
		Description: "Liveness health check for ackbard.",
	},
	{
		Pattern:     "/v1/hooks/",
		Methods:     []string{"POST"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "Ingest agent lifecycle hook events under /v1/hooks/<agent>.",
	},
	{
		Pattern:     "/v1/mcp",
		Methods:     []string{"GET", "POST", "DELETE"},
		Auth:        "bearer_or_oauth",
		Transport:   "mcp",
		Description: "Streamable HTTP MCP JSON-RPC endpoint.",
	},
	{
		Pattern:     "/.well-known/oauth-protected-resource",
		Methods:     []string{"GET"},
		Auth:        "public",
		Transport:   "json",
		Description: "OAuth 2.0 protected resource metadata (RFC 9728).",
	},
	{
		Pattern:     "/.well-known/oauth-protected-resource/v1/mcp",
		Methods:     []string{"GET"},
		Auth:        "public",
		Transport:   "json",
		Description: "OAuth 2.0 protected resource metadata scoped to /v1/mcp.",
	},
	{
		Pattern:     "/.well-known/oauth-authorization-server",
		Methods:     []string{"GET"},
		Auth:        "public",
		Transport:   "json",
		Description: "OAuth 2.0 authorization server discovery metadata (RFC 8414).",
	},
	{
		Pattern:     "/oauth/register",
		Methods:     []string{"POST"},
		Auth:        "public",
		Transport:   "json",
		Description: "OAuth 2.0 dynamic client registration endpoint (RFC 7591).",
	},
	{
		Pattern:     "/oauth/authorize",
		Methods:     []string{"GET", "POST"},
		Auth:        "public",
		Transport:   "html",
		Description: "OAuth 2.1 PKCE authorization consent endpoint.",
	},
	{
		Pattern:     "/oauth/token",
		Methods:     []string{"POST"},
		Auth:        "public",
		Transport:   "json",
		Description: "OAuth 2.1 token exchange and refresh endpoint.",
	},
	{
		Pattern:     "/oauth/revoke",
		Methods:     []string{"POST"},
		Auth:        "public",
		Transport:   "json",
		Description: "OAuth 2.0 token revocation endpoint (RFC 7009).",
	},
	{
		Pattern:     "/v1/oauth/tokens",
		Methods:     []string{"DELETE"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "Revoke all issued OAuth access and refresh tokens.",
	},
	{
		Pattern:     "/v1/oauth/grants",
		Methods:     []string{"GET"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "List active OAuth 2.1 grant families with scopes and allowed workspaces.",
	},
	{
		Pattern:     "/v1/oauth/grants/",
		Methods:     []string{"DELETE"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "Revoke a single OAuth 2.1 grant family by family_id.",
	},
	{
		Pattern:     "/v1/mcp/tokens",
		Methods:     []string{"GET", "POST"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "List or create named, workspace-scoped MCP credentials (ackbar_mcp_...).",
	},
	{
		Pattern:     "/v1/mcp/tokens/",
		Methods:     []string{"DELETE"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "Revoke a named MCP credential by id and cascade to linked OAuth grants.",
	},
	{
		Pattern:     "/v1/sessions",
		Methods:     []string{"GET"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "List tracked local and optionally federated sessions.",
		Params: []HTTPParam{
			{Name: "federated", In: "query", Type: "boolean", Description: "Include sessions from peer fleet hosts."},
			{Name: "include_archived", In: "query", Type: "boolean", Description: "Include archived sessions."},
			{Name: "include_done", In: "query", Type: "boolean", Description: "Include done sessions."},
		},
	},
	{
		Pattern:     "/v1/sessions/respond",
		Methods:     []string{"POST"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "Respond to a blocked session permission, approval, or question prompt.",
	},
	{
		Pattern:     "/v1/sessions/subagents",
		Methods:     []string{"GET"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "List active subagents for a session.",
	},
	{
		Pattern:     "/v1/sessions/transcript",
		Methods:     []string{"GET"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "Fetch paginated session chat transcript messages.",
	},
	{
		Pattern:     "/v1/sessions/",
		Methods:     []string{"GET", "POST", "PATCH"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "Session subpath dispatcher for suggestions, config, mcp-status, shell, clear, compact, inspect, diff, rewind, respond, handover, and control.",
	},
	{
		Pattern:     "/v1/sessions/control",
		Methods:     []string{"POST"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "Execute lifecycle actions (resume, restart, kill, archive, done, later, delete) on a session.",
	},
	{
		Pattern:     "/v1/sessions/handover",
		Methods:     []string{"POST"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "Hand over a session context to another agent runtime.",
	},
	{
		Pattern:     "/v1/sessions/pty",
		Methods:     []string{"GET"},
		Auth:        "bearer",
		Transport:   "websocket",
		Description: "Attach to a tmux session PTY over WebSocket.",
	},
	{
		Pattern:     "/v1/sessions/spawn",
		Methods:     []string{"POST"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "Spawn a new headless or tmux agent session on a local or remote host.",
	},
	{
		Pattern:     "/v1/sessions/bind-supervisor",
		Methods:     []string{"POST"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "Promote a running session to an Ackbar Supervisor session.",
	},
	{
		Pattern:     "/v1/meta/resolve",
		Methods:     []string{"POST"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "Resolve natural-language target host, workspace node, or active session.",
	},
	{
		Pattern:     "/v1/sessions/prompt",
		Methods:     []string{"POST"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "Send a prompt turn to a headless or tmux session.",
	},
	{
		Pattern:     "/v1/sessions/prompt/queue",
		Methods:     []string{"GET", "POST", "DELETE"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "Inspect, enqueue, or remove queued/scheduled prompts for a session.",
	},
	{
		Pattern:     "/v1/sessions/prompt/queue/resume",
		Methods:     []string{"POST"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "Resume dispatching paused queued prompts for a session.",
	},
	{
		Pattern:     "/v1/sessions/summarize-speech",
		Methods:     []string{"POST"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "Generate concise voice-companion speech summary for a session.",
	},
	{
		Pattern:     "/v1/sessions/voice-bridge",
		Methods:     []string{"GET"},
		Auth:        "bearer",
		Transport:   "websocket",
		Description: "Bidirectional PCM/JSON WebSocket bridge for live voice sessions.",
	},
	{
		Pattern:     "/v1/sessions/voice-bridge/status",
		Methods:     []string{"GET"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "Inspect active voice bridge status.",
	},
	{
		Pattern:     "/v1/sessions/chat/stream",
		Methods:     []string{"GET"},
		Auth:        "bearer",
		Transport:   "sse",
		Description: "Stream live headless chat events for a session via SSE.",
	},
	{
		Pattern:     "/v1/sessions/cancel",
		Methods:     []string{"POST"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "Cancel the currently executing turn of a headless session.",
	},
	{
		Pattern:     "/v1/sessions/take-wheel",
		Methods:     []string{"POST"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "Hand off a headless session into interactive tmux control.",
	},
	{
		Pattern:     "/v1/sessions/switch-headless",
		Methods:     []string{"POST"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "Migrate a tmux session back into headless streaming execution.",
	},
	{
		Pattern:     "/v1/sessions/auth-tool",
		Methods:     []string{"POST"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "Initiate interactive OAuth/tool authentication broker flow for a session.",
	},
	{
		Pattern:     "/v1/sessions/auth-callback",
		Methods:     []string{"POST"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "Complete pending interactive authentication broker flow for a session.",
	},
	{
		Pattern:     "/v1/accounts",
		Methods:     []string{"GET", "POST"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "List or save agent authentication account profiles.",
	},
	{
		Pattern:     "/v1/accounts/",
		Methods:     []string{"GET", "POST", "DELETE"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "Operate on a specific account profile (delete, set default, trigger tmux login).",
	},
	{
		Pattern:     "/v1/agents/discovery",
		Methods:     []string{"GET"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "Discover installed agent runtimes and binary availability on this host.",
	},
	{
		Pattern:     "/v1/providers",
		Methods:     []string{"GET"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "List registered agent provider plugins, capabilities, and available models.",
	},
	{
		Pattern:     "/v1/documents",
		Methods:     []string{"GET"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "List project documents and spec/plan artifacts for a directory or session.",
	},
	{
		Pattern:     "/v1/documents/content",
		Methods:     []string{"GET"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "Read markdown or text document content.",
	},
	{
		Pattern:     "/v1/nodes",
		Methods:     []string{"GET", "POST", "DELETE"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "Manage workspace tree nodes.",
	},
	{
		Pattern:     "/v1/nodes/move",
		Methods:     []string{"POST"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "Move or rename a workspace tree node.",
	},
	{
		Pattern:     "/v1/nodes/paths",
		Methods:     []string{"GET", "POST"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "List or associate host filesystem paths with workspace tree nodes.",
	},
	{
		Pattern:     "/v1/workspaces",
		Methods:     []string{"GET", "POST"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "List or create workspaces and optionally sync federated hierarchy.",
	},
	{
		Pattern:     "/v1/workspaces/",
		Methods:     []string{"GET", "POST", "PUT", "DELETE"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "Manage a workspace by ID and its nested projects.",
	},
	{
		Pattern:     "/v1/projects/",
		Methods:     []string{"GET", "POST", "PUT", "DELETE"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "Manage a project by ID and its nested subprojects.",
	},
	{
		Pattern:     "/v1/subprojects/",
		Methods:     []string{"GET", "PUT", "DELETE"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "Manage a subproject by ID.",
	},
	{
		Pattern:     "/v1/sync/state",
		Methods:     []string{"GET"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "Export synchronization state snapshot for fleet peers.",
	},
	{
		Pattern:     "/v1/sync/push",
		Methods:     []string{"POST"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "Apply incoming workspace and metadata sync state from a peer host.",
	},
	{
		Pattern:     "/v1/hosts",
		Methods:     []string{"GET", "POST", "DELETE"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "List, register, update, or remove registered fleet hosts.",
	},
	{
		Pattern:     "/v1/hosts/utilization",
		Methods:     []string{"GET"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "Retrieve historical host CPU, RAM, and session utilization metrics.",
	},
	{
		Pattern:     "/v1/hosts/update",
		Methods:     []string{"POST"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "Trigger self-update on a target remote host.",
	},
	{
		Pattern:     "/v1/hosts/reconnect",
		Methods:     []string{"POST"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "Force reconnection of SSH tunnel and health probe for a peer host.",
	},
	{
		Pattern:     "/v1/projects/create",
		Methods:     []string{"POST"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "Create a managed project directory and register it in the workspace hierarchy.",
	},
	{
		Pattern:     "/v1/maintenance/purge",
		Methods:     []string{"POST"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "Purge old ended/archived sessions or orphaned state.",
	},
	{
		Pattern:     "/v1/editor/open",
		Methods:     []string{"POST"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "Open a project directory in a configured local editor.",
	},
	{
		Pattern:     "/v1/files/content",
		Methods:     []string{"GET", "HEAD"},
		Auth:        "bearer",
		Transport:   "binary",
		Description: "Stream file contents from local or proxied remote session working directories.",
	},
	{
		Pattern:     "/v1/files/open",
		Methods:     []string{"GET", "POST"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "Stage or open a session file natively.",
	},
	{
		Pattern:     "/v1/files/exists",
		Methods:     []string{"POST"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "Batch-check existence of candidate file paths in local or proxied remote session working directories.",
	},
	{
		Pattern:     "/v1/version",
		Methods:     []string{"GET"},
		Auth:        "public",
		Transport:   "json",
		Description: "Return daemon version, host identity, capabilities, routing weight, and load telemetry.",
	},
	{
		Pattern:     "/v1/update",
		Methods:     []string{"GET", "POST"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "Check for or apply an Ackbar release update on this host.",
	},
	{
		Pattern:     "/v1/settings",
		Methods:     []string{"GET", "POST"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "Read or update daemon configuration settings.",
	},
	{
		Pattern:     "/v1/notifications/test",
		Methods:     []string{"POST"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "Send a test push notification via configured ntfy settings.",
	},
	{
		Pattern:     "/v1/uploads",
		Methods:     []string{"POST"},
		Auth:        "bearer",
		Transport:   "multipart",
		Description: "Upload image or file attachments for session prompts.",
	},
	{
		Pattern:     "/v1/shutdown",
		Methods:     []string{"POST"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "Stop or drain-and-restart the ackbard daemon.",
	},
	{
		Pattern:     "/v1/tasks",
		Methods:     []string{"GET", "POST", "DELETE"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "List, create, update, or delete Ackbar Work Board tasks.",
	},
	{
		Pattern:     "/v1/tasks/event",
		Methods:     []string{"POST"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "Append a task progress event or blocker lifecycle update.",
	},
	{
		Pattern:     "/v1/tasks/propose",
		Methods:     []string{"POST"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "Submit a proposed task to the Work Board inbox.",
	},
	{
		Pattern:     "/v1/tasks/deliverable",
		Methods:     []string{"GET", "POST"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "Retrieve or attach task deliverables (plans, UI mockups, specs, retros).",
	},
	{
		Pattern:     "/v1/tasks/sync-workflow",
		Methods:     []string{"GET", "POST"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "Trigger synchronization of dev-workflow state into Work Board tasks.",
	},
	{
		Pattern:     "/v1/tasks/merge-pr",
		Methods:     []string{"POST"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "Merge an approved pull request associated with a Work Board task.",
	},
	{
		Pattern:     "/v1/tasks/deduplicate",
		Methods:     []string{"POST"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "Merge duplicate Work Board tasks.",
	},
	{
		Pattern:     "/v1/notes",
		Methods:     []string{"GET", "POST", "DELETE"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "List, create, update, or delete Ackbar Notes.",
	},
	{
		Pattern:     "/v1/retros",
		Methods:     []string{"GET"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "List stored retrospective deliverables.",
	},
	{
		Pattern:     "/v1/retros/analyzed",
		Methods:     []string{"POST"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "Mark retrospective deliverables as analyzed with an analyzed_at timestamp.",
	},
	{
		Pattern:     "/v1/deliverables",
		Methods:     []string{"GET"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "List task deliverables.",
	},
	{
		Pattern:     "/v1/deliverables/",
		Methods:     []string{"GET"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "Fetch a specific deliverable by ID.",
	},
	{
		Pattern:     "/v1/standup",
		Methods:     []string{"GET"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "Generate daily/periodic standup report data.",
	},
	{
		Pattern:     "/v1/briefings/synthesize",
		Methods:     []string{"POST"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "Synthesize a voice/text fleet briefing across active sessions and tasks.",
	},
	{
		Pattern:     "/v1/agents/status",
		Methods:     []string{"GET"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "Report installed agent MCP, skill, and drift statuses.",
	},
	{
		Pattern:     "/v1/agents/provision",
		Methods:     []string{"POST"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "Provision MCP server configuration and ackbar-tasks skills for installed agents.",
	},
	{
		Pattern:     "/v1/agents/skills-repo/sync",
		Methods:     []string{"POST"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "Clone or pull the shared skills repository.",
	},
	{
		Pattern:     "/v1/events",
		Methods:     []string{"GET"},
		Auth:        "bearer",
		Transport:   "sse",
		Description: "Server-Sent Events stream for live session, note, and workspace updates.",
		Params: []HTTPParam{
			{Name: "include_archived", In: "query", Type: "boolean", Description: "Include archived sessions on initial stream snapshot."},
			{Name: "include_done", In: "query", Type: "boolean", Description: "Include done sessions on initial stream snapshot."},
			{Name: "initial", In: "query", Type: "boolean", Description: "Emit initial session snapshot frames on connect (default true)."},
		},
	},
	{
		Pattern:     "/v1/schema",
		Methods:     []string{"GET"},
		Auth:        "bearer",
		Transport:   "json",
		Description: "Return machine-readable Ackbar CLI, HTTP, and MCP schemas.",
		Params: []HTTPParam{
			{Name: "scope", In: "query", Type: "string", Enum: []string{"all", "cli", "http", "mcp"}, Description: "Schema scope to return (default all)."},
			{Name: "pretty", In: "query", Type: "boolean", Description: "Pretty-print JSON output when true."},
		},
	},
}
