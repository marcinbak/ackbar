package main

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"ackbar/internal/agent"
	"ackbar/internal/agents"
	"ackbar/internal/version"
)

const hookTimeout = 5 * time.Second

func main() {
	if len(os.Args) > 1 && (os.Args[1] == "version" || os.Args[1] == "--version" || os.Args[1] == "-v") {
		fmt.Printf("ackbar-hook version %s\n", version.Version)
		os.Exit(0)
	}

	agentFlag := flag.String("agent", "", "Name of the agent (e.g. codex, antigravity)")
	portFlag := flag.Int("port", 7777, "Port of the local ackbard daemon")
	eventFlag := flag.String("event", "", "Optional event name parameter")
	versionFlag := flag.Bool("version", false, "Print version and exit")
	flag.Parse()

	if *versionFlag {
		fmt.Printf("ackbar-hook version %s\n", version.Version)
		os.Exit(0)
	}

	agentName := *agentFlag
	event := *eventFlag

	if agentName == "" && len(flag.Args()) > 0 {
		agentName = flag.Arg(0)
	}
	if event == "" && len(flag.Args()) > 1 {
		event = flag.Arg(1)
	}

	if agentName == "" {
		fmt.Fprintln(os.Stderr, "Error: --agent flag is required")
		os.Exit(1)
	}

	reg, _ := agents.NewDefaultRegistry()
	if reg != nil {
		if p, ok := reg.Get(agentName); ok {
			agentName = p.Key()
		}
	}

	body, err := io.ReadAll(os.Stdin)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error reading stdin: %v\n", err)
		os.Exit(1)
	}

	baseURL := fmt.Sprintf("http://127.0.0.1:%d", *portFlag)
	token := resolveDaemonToken()
	os.Exit(runHook(newHookHTTPClient(), reg, baseURL, agentName, event, token, body, os.Stdout, os.Stderr))
}

func resolveDaemonToken() string {
	home, _ := os.UserHomeDir()
	return resolveDaemonTokenFromHome(home)
}

func resolveDaemonTokenFromHome(homeDir string) string {
	if token := strings.TrimSpace(os.Getenv("ACKBAR_TOKEN")); token != "" {
		return token
	}
	if homeDir == "" {
		return ""
	}
	data, err := os.ReadFile(filepath.Join(homeDir, ".config", "ackbar", "token"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

func newHookHTTPClient() *http.Client {
	return &http.Client{
		Timeout: hookTimeout,
		// Do not follow redirects so Authorization headers and POST bodies cannot be forwarded to another path or port.
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func sendHook(client *http.Client, baseURL, agentName, event, token string, body []byte) (int, error) {
	if client == nil {
		client = newHookHTTPClient()
	}
	endpoint := strings.TrimRight(baseURL, "/") + "/v1/hooks/" + url.PathEscape(agentName)
	if event != "" {
		endpoint += "?event=" + url.QueryEscape(event)
	}

	req, err := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode, nil
}

func runHook(client *http.Client, reg *agent.Registry, baseURL, agentName, event, token string, body []byte, stdout, stderr io.Writer) int {
	// Always ack and exit 0 so agent tool loops do not hang when ackbard is unreachable or rejects auth.
	status, err := sendHook(client, baseURL, agentName, event, token, body)
	if err != nil {
		fmt.Fprintf(stderr, "Error sending hook payload: %v\n", err)
		writeHookSuccess(stdout, reg, agentName, event)
		return 0
	}
	if status != http.StatusOK {
		fmt.Fprintf(stderr, "Error: daemon returned status %d\n", status)
		writeHookSuccess(stdout, reg, agentName, event)
		return 0
	}
	writeHookSuccess(stdout, reg, agentName, event)
	return 0
}

func writeHookSuccess(w io.Writer, reg *agent.Registry, agentName, event string) {
	if h, ok := reg.AsHooks(agentName); ok {
		fmt.Fprintln(w, string(h.HookAckPayload(event)))
		return
	}
	fmt.Fprintln(w, "{}")
}
