package main

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"ackbar/internal/agents"
	"ackbar/internal/testutil"
)

func TestMain(m *testing.M) {
	testutil.RunIsolatedTestMain(m)
}

func writeTokenFile(t *testing.T, homeDir, content string) {
	t.Helper()
	dir := filepath.Join(homeDir, ".config", "ackbar")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("mkdir token dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "token"), []byte(content), 0o600); err != nil {
		t.Fatalf("write token file: %v", err)
	}
}

func TestResolveDaemonToken(t *testing.T) {
	t.Run("env var takes precedence over token file", func(t *testing.T) {
		home := t.TempDir()
		writeTokenFile(t, home, "file-token\n")
		t.Setenv("ACKBAR_TOKEN", "  env-token  ")

		if got := resolveDaemonTokenFromHome(home); got != "env-token" {
			t.Fatalf("got %q, want %q", got, "env-token")
		}
	})

	t.Run("falls back to token file when env unset", func(t *testing.T) {
		home := t.TempDir()
		writeTokenFile(t, home, "  file-token \r\n")
		t.Setenv("ACKBAR_TOKEN", "")

		if got := resolveDaemonTokenFromHome(home); got != "file-token" {
			t.Fatalf("got %q, want %q", got, "file-token")
		}
	})

	t.Run("falls back to token file when env is whitespace", func(t *testing.T) {
		home := t.TempDir()
		writeTokenFile(t, home, "file-token\n")
		t.Setenv("ACKBAR_TOKEN", " \t\n ")

		if got := resolveDaemonTokenFromHome(home); got != "file-token" {
			t.Fatalf("got %q, want %q", got, "file-token")
		}
	})

	t.Run("returns empty when env and file are absent", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("ACKBAR_TOKEN", "")

		if got := resolveDaemonTokenFromHome(home); got != "" {
			t.Fatalf("got %q, want empty string", got)
		}
	})

	t.Run("resolveDaemonToken reads HOME token file", func(t *testing.T) {
		home := t.TempDir()
		writeTokenFile(t, home, "home-token\n")
		t.Setenv("HOME", home)
		t.Setenv("ACKBAR_TOKEN", "")

		if got := resolveDaemonToken(); got != "home-token" {
			t.Fatalf("got %q, want %q", got, "home-token")
		}
	})
}

func TestSendHookAuthAndRequest(t *testing.T) {
	t.Run("sets bearer token from env var", func(t *testing.T) {
		var gotAuth, gotContentType, gotMethod, gotBody string
		var hasAuth bool
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotMethod = r.Method
			gotContentType = r.Header.Get("Content-Type")
			_, hasAuth = r.Header["Authorization"]
			gotAuth = r.Header.Get("Authorization")
			data, _ := io.ReadAll(r.Body)
			gotBody = string(data)
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()

		t.Setenv("ACKBAR_TOKEN", "secret-env-token")
		home := t.TempDir()
		token := resolveDaemonTokenFromHome(home)

		status, err := sendHook(srv.Client(), srv.URL, "antigravity", "PreToolUse", token, []byte(`{"ok":true}`))
		if err != nil {
			t.Fatalf("sendHook error: %v", err)
		}
		if status != http.StatusOK {
			t.Fatalf("status = %d, want %d", status, http.StatusOK)
		}
		if gotMethod != http.MethodPost {
			t.Fatalf("method = %q, want POST", gotMethod)
		}
		if gotContentType != "application/json" {
			t.Fatalf("Content-Type = %q, want application/json", gotContentType)
		}
		if !hasAuth || gotAuth != "Bearer secret-env-token" {
			t.Fatalf("Authorization = (%v, %q), want (true, %q)", hasAuth, gotAuth, "Bearer secret-env-token")
		}
		if gotBody != `{"ok":true}` {
			t.Fatalf("body = %q, want %q", gotBody, `{"ok":true}`)
		}
	})

	t.Run("sets bearer token from token file fallback", func(t *testing.T) {
		var gotAuth string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotAuth = r.Header.Get("Authorization")
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()

		t.Setenv("ACKBAR_TOKEN", "")
		home := t.TempDir()
		writeTokenFile(t, home, "secret-file-token\n")
		token := resolveDaemonTokenFromHome(home)

		status, err := sendHook(srv.Client(), srv.URL, "codex", "Stop", token, []byte(`{}`))
		if err != nil {
			t.Fatalf("sendHook error: %v", err)
		}
		if status != http.StatusOK {
			t.Fatalf("status = %d, want %d", status, http.StatusOK)
		}
		if gotAuth != "Bearer secret-file-token" {
			t.Fatalf("Authorization = %q, want %q", gotAuth, "Bearer secret-file-token")
		}
	})

	t.Run("omits Authorization header in tokenless mode", func(t *testing.T) {
		var hasAuth bool
		var gotQuery string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, hasAuth = r.Header["Authorization"]
			gotQuery = r.URL.RawQuery
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()

		t.Setenv("ACKBAR_TOKEN", "")
		token := resolveDaemonTokenFromHome(t.TempDir())

		status, err := sendHook(srv.Client(), srv.URL, "codex", "", token, []byte(`{}`))
		if err != nil {
			t.Fatalf("sendHook error: %v", err)
		}
		if status != http.StatusOK {
			t.Fatalf("status = %d, want %d", status, http.StatusOK)
		}
		if hasAuth {
			t.Fatalf("expected Authorization header to be omitted")
		}
		if gotQuery != "" {
			t.Fatalf("query = %q, want empty", gotQuery)
		}
	})

	t.Run("url-escapes agent name and event query parameter", func(t *testing.T) {
		var gotEscapedPath, gotRawQuery string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotEscapedPath = r.URL.EscapedPath()
			gotRawQuery = r.URL.RawQuery
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()

		status, err := sendHook(srv.Client(), srv.URL, "my/agent name", "Pre Tool&Use=1", "", []byte(`{}`))
		if err != nil {
			t.Fatalf("sendHook error: %v", err)
		}
		if status != http.StatusOK {
			t.Fatalf("status = %d, want %d", status, http.StatusOK)
		}
		wantPath := "/v1/hooks/my%2Fagent%20name"
		if gotEscapedPath != wantPath {
			t.Fatalf("escaped path = %q, want %q", gotEscapedPath, wantPath)
		}
		wantQuery := "event=Pre+Tool%26Use%3D1"
		if gotRawQuery != wantQuery {
			t.Fatalf("raw query = %q, want %q", gotRawQuery, wantQuery)
		}
	})
}

func TestRunHookAntigravityPreToolUseAck(t *testing.T) {
	reg, err := agents.NewDefaultRegistry()
	if err != nil {
		t.Fatalf("NewDefaultRegistry: %v", err)
	}
	const wantAck = `{"decision":"allow"}` + "\n"
	const secretToken = "super-secret-token-value"

	t.Run("http 200 emits allow decision", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()

		var stdout, stderr bytes.Buffer
		code := runHook(srv.Client(), reg, srv.URL, "antigravity", "PreToolUse", secretToken, []byte(`{}`), &stdout, &stderr)
		if code != 0 {
			t.Fatalf("exit code = %d, want 0", code)
		}
		if stdout.String() != wantAck {
			t.Fatalf("stdout = %q, want %q", stdout.String(), wantAck)
		}
		if stderr.Len() != 0 {
			t.Fatalf("stderr = %q, want empty", stderr.String())
		}
	})

	t.Run("http 401 logs status without token and emits allow decision", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
		}))
		defer srv.Close()

		var stdout, stderr bytes.Buffer
		code := runHook(srv.Client(), reg, srv.URL, "antigravity", "PreToolUse", secretToken, []byte(`{}`), &stdout, &stderr)
		if code != 0 {
			t.Fatalf("exit code = %d, want 0", code)
		}
		if stdout.String() != wantAck {
			t.Fatalf("stdout = %q, want %q", stdout.String(), wantAck)
		}
		if !strings.Contains(stderr.String(), "401") {
			t.Fatalf("stderr = %q, want status 401", stderr.String())
		}
		if strings.Contains(stderr.String(), secretToken) || strings.Contains(stdout.String(), secretToken) {
			t.Fatalf("token leaked in output")
		}
	})

	t.Run("transport failure logs error without token and emits allow decision", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		closedURL := srv.URL
		srv.Close()

		var stdout, stderr bytes.Buffer
		code := runHook(newHookHTTPClient(), reg, closedURL, "antigravity", "PreToolUse", secretToken, []byte(`{}`), &stdout, &stderr)
		if code != 0 {
			t.Fatalf("exit code = %d, want 0", code)
		}
		if stdout.String() != wantAck {
			t.Fatalf("stdout = %q, want %q", stdout.String(), wantAck)
		}
		if !strings.Contains(stderr.String(), "Error sending hook payload:") {
			t.Fatalf("stderr = %q, want transport error message", stderr.String())
		}
		if strings.Contains(stderr.String(), secretToken) || strings.Contains(stdout.String(), secretToken) {
			t.Fatalf("token leaked in output")
		}
	})
}

func TestHookHTTPClientTimeout(t *testing.T) {
	client := newHookHTTPClient()
	if client.Timeout != 5*time.Second {
		t.Fatalf("Timeout = %v, want 5s", client.Timeout)
	}

	reg, err := agents.NewDefaultRegistry()
	if err != nil {
		t.Fatalf("NewDefaultRegistry: %v", err)
	}

	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release
		w.WriteHeader(http.StatusOK)
	}))
	defer func() {
		close(release)
		srv.Close()
	}()

	var stdout, stderr bytes.Buffer
	code := runHook(&http.Client{Timeout: 50 * time.Millisecond}, reg, srv.URL, "antigravity", "PreToolUse", "", []byte(`{}`), &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	if stdout.String() != `{"decision":"allow"}`+"\n" {
		t.Fatalf("stdout = %q, want allow decision", stdout.String())
	}
	if !strings.Contains(stderr.String(), "Error sending hook payload:") {
		t.Fatalf("stderr = %q, want timeout error", stderr.String())
	}
}

func TestSendHookDoesNotFollowRedirects(t *testing.T) {
	var targetHits atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()

	for _, statusCode := range []int{http.StatusMovedPermanently, http.StatusTemporaryRedirect} {
		t.Run(http.StatusText(statusCode), func(t *testing.T) {
			targetHits.Store(0)
			redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, target.URL+"/v1/shutdown", statusCode)
			}))
			defer redirector.Close()

			status, err := sendHook(newHookHTTPClient(), redirector.URL, "antigravity", "PreToolUse", "secret-token", []byte(`{"tool":"x"}`))
			if err != nil {
				t.Fatalf("sendHook error: %v", err)
			}
			if status != statusCode {
				t.Fatalf("status = %d, want %d", status, statusCode)
			}
			if got := targetHits.Load(); got != 0 {
				t.Fatalf("redirect target received %d requests on HTTP %d, want 0", got, statusCode)
			}
		})
	}
}
