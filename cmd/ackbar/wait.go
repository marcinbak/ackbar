package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"ackbar/internal/mcp"
)

func runWaitCmd(args []string) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	os.Exit(executeWaitCmd(ctx, args, os.Stdout, os.Stderr))
}

func printWaitUsage(w io.Writer) {
	fmt.Fprintln(w, `Usage: ackbar wait <session-id> [flags]

Wait until a session transitions to one of the target states.

Flags:
  --until <states>    Comma-separated target states (default "blocked,idle,done,error")
                      Valid: working, blocked, idle, done, ended, failed, error, deleted
  --timeout <dur>     Maximum wait duration (default 5m; 0 disables timeout)
  --json              Print single-line JSON WaitResult to stdout
  --daemon <url>      Ackbar daemon base URL (defaults to ACKBAR_DAEMON_URL or http://127.0.0.1:7777)
  --token <tok>       Bearer token (defaults to ACKBAR_TOKEN or ~/.config/ackbar/token)
  -h, --help          Show this help message

Exit Codes:
  0    Matched target state
  1    Usage, auth, or transport error
  2    Timed out
  3    Session not found
  4    Session deleted (when deleted is not in --until)
  130  Canceled (SIGINT/SIGTERM)`)
}

func executeWaitCmd(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 && args[0] == "help" {
		printWaitUsage(stdout)
		return 0
	}

	fs := flag.NewFlagSet("wait", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {}
	untilFlag := fs.String("until", "blocked,idle,done,error", "Comma-separated target states")
	timeoutFlag := fs.Duration("timeout", 5*time.Minute, "Maximum wait duration")
	jsonFlag := fs.Bool("json", false, "Output single-line JSON WaitResult")
	daemonFlag := fs.String("daemon", "", "Daemon base URL")
	tokenFlag := fs.String("token", "", "Daemon auth token")

	reordered := reorderFlagsBeforePositional(args, map[string]bool{
		"-until":    true,
		"--until":   true,
		"-timeout":  true,
		"--timeout": true,
		"-daemon":   true,
		"--daemon":  true,
		"-token":    true,
		"--token":   true,
	})
	if err := fs.Parse(reordered); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			printWaitUsage(stdout)
			return 0
		}
		return 1
	}

	pos := fs.Args()
	if len(pos) == 0 {
		fmt.Fprintln(stderr, "Error: <session-id> is required")
		printWaitUsage(stderr)
		return 1
	}
	if len(pos) > 1 {
		fmt.Fprintf(stderr, "Error: unexpected argument %q\n", pos[1])
		return 1
	}

	sessionID := strings.TrimSpace(pos[0])
	if sessionID == "" {
		fmt.Fprintln(stderr, "Error: <session-id> must not be empty")
		return 1
	}
	if *timeoutFlag < 0 {
		fmt.Fprintln(stderr, "Error: --timeout must be >= 0 (0 disables timeout)")
		return 1
	}

	states, err := mcp.ParseWaitStates([]string{*untilFlag})
	if err != nil {
		fmt.Fprintf(stderr, "Error: %v\n", err)
		return 1
	}

	client := mcp.NewDaemonClient(strings.TrimSpace(*daemonFlag))
	if *tokenFlag != "" {
		client.Token = *tokenFlag
	}

	res, err := mcp.WaitForSession(ctx, client, mcp.WaitOptions{
		SessionID: sessionID,
		Until:     states,
		Timeout:   *timeoutFlag,
		NoTimeout: *timeoutFlag == 0,
	})
	if errors.Is(err, context.Canceled) {
		if *jsonFlag && res != nil {
			writeWaitResultJSON(stdout, res)
		} else {
			fmt.Fprintf(stderr, "Canceled waiting for session %s\n", sessionID)
		}
		return 130
	}
	if err != nil {
		fmt.Fprintf(stderr, "Error: %v\n", err)
		return 1
	}

	if *jsonFlag {
		writeWaitResultJSON(stdout, res)
	} else {
		writeWaitResultHuman(stdout, res, *timeoutFlag)
	}

	switch res.Reason {
	case "matched":
		return 0
	case "timeout":
		return 2
	case "not_found":
		return 3
	case "deleted":
		return 4
	default:
		return 1
	}
}

func reorderFlagsBeforePositional(args []string, valueFlags map[string]bool) []string {
	var flags []string
	var positional []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			positional = append(positional, args[i:]...)
			break
		}
		if strings.HasPrefix(arg, "-") {
			flags = append(flags, arg)
			if !strings.Contains(arg, "=") && valueFlags[arg] && i+1 < len(args) {
				i++
				flags = append(flags, args[i])
			}
			continue
		}
		positional = append(positional, arg)
	}
	return append(flags, positional...)
}

func writeWaitResultJSON(w io.Writer, res *mcp.WaitResult) {
	b, _ := json.Marshal(res)
	_, _ = fmt.Fprintf(w, "%s\n", b)
}

func writeWaitResultHuman(w io.Writer, res *mcp.WaitResult, timeout time.Duration) {
	switch res.Reason {
	case "matched":
		state := res.State
		if res.Deleted {
			state = "deleted"
		} else if res.IsDone && state != "ended" {
			state = "done"
		}
		fmt.Fprintf(w, "Matched: session %s is %s (elapsed=%dms)\n", res.SessionID, state, res.ElapsedMs)
		if res.Blocked != nil {
			if q, ok := res.Blocked["question"].(string); ok && strings.TrimSpace(q) != "" {
				fmt.Fprintf(w, "Question: %s\n", strings.TrimSpace(q))
			}
		}
	case "timeout":
		fmt.Fprintf(w, "Timeout: session %s did not reach target state within %s (last_state=%s, elapsed=%dms)\n", res.SessionID, timeout, res.State, res.ElapsedMs)
	case "not_found":
		fmt.Fprintf(w, "Not found: session %s\n", res.SessionID)
	case "deleted":
		fmt.Fprintf(w, "Deleted: session %s was deleted (elapsed=%dms)\n", res.SessionID, res.ElapsedMs)
	default:
		fmt.Fprintf(w, "Wait ended: session %s (reason=%s, elapsed=%dms)\n", res.SessionID, res.Reason, res.ElapsedMs)
	}
}
