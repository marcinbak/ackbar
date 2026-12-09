package daemon

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func enableLocalGitCloneForTest(t *testing.T) {
	t.Helper()
	prev := allowLocalGitCloneForTest
	allowLocalGitCloneForTest = true
	t.Cleanup(func() {
		allowLocalGitCloneForTest = prev
	})
}

func createBareGitRepoFixture(t *testing.T, files map[string]string) string {
	t.Helper()
	tmp := t.TempDir()
	bareDir := filepath.Join(tmp, "origin.git")
	workDir := filepath.Join(tmp, "seed")

	runGit := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v in %s failed: %v\n%s", args, dir, err, string(out))
		}
	}

	if err := os.MkdirAll(bareDir, 0755); err != nil {
		t.Fatalf("mkdir bare: %v", err)
	}
	runGit(bareDir, "init", "--bare", "-b", "main")

	if err := os.MkdirAll(workDir, 0755); err != nil {
		t.Fatalf("mkdir seed: %v", err)
	}
	runGit(workDir, "init", "-b", "main")
	runGit(workDir, "config", "user.name", "Test User")
	runGit(workDir, "config", "user.email", "test@example.com")

	for rel, content := range files {
		full := filepath.Join(workDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
			t.Fatalf("mkdir file parent: %v", err)
		}
		if err := os.WriteFile(full, []byte(content), 0644); err != nil {
			t.Fatalf("write fixture file: %v", err)
		}
	}
	runGit(workDir, "add", ".")
	runGit(workDir, "commit", "-m", "initial fixture commit")
	runGit(workDir, "remote", "add", "origin", bareDir)
	runGit(workDir, "push", "origin", "main")
	return bareDir
}

func TestSubpath_Migration_CRUD_Validation_And_LWWSync(t *testing.T) {
	// 1. Idempotent migration on pre-subpath DB
	dbPath := filepath.Join(t.TempDir(), "legacy_subprojects.db")
	rawDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open legacy sqlite: %v", err)
	}
	legacyDDL := `
		CREATE TABLE workspaces (id TEXT PRIMARY KEY, name TEXT NOT NULL, default_agent TEXT NOT NULL DEFAULT '', agent_accounts TEXT NOT NULL DEFAULT '{}', created_at TIMESTAMP NOT NULL, updated_at TIMESTAMP NOT NULL, deleted_at TIMESTAMP);
		CREATE TABLE projects (id TEXT PRIMARY KEY, workspace_id TEXT NOT NULL, name TEXT NOT NULL, project_dir TEXT DEFAULT '', git_url TEXT DEFAULT '', created_at TIMESTAMP NOT NULL, updated_at TIMESTAMP NOT NULL, deleted_at TIMESTAMP);
		CREATE TABLE subprojects (id TEXT PRIMARY KEY, project_id TEXT NOT NULL, name TEXT NOT NULL, project_dir TEXT DEFAULT '', git_url TEXT DEFAULT '', created_at TIMESTAMP NOT NULL, updated_at TIMESTAMP NOT NULL, deleted_at TIMESTAMP);
	`
	if _, err := rawDB.Exec(legacyDDL); err != nil {
		t.Fatalf("seed legacy schema: %v", err)
	}
	_ = rawDB.Close()

	dbA, err := InitDB(dbPath)
	if err != nil {
		t.Fatalf("InitDB migration failed: %v", err)
	}
	_ = dbA.Close()
	dbA, err = InitDB(dbPath)
	if err != nil {
		t.Fatalf("second InitDB (idempotency) failed: %v", err)
	}
	defer dbA.Close()

	srv := NewServer(dbA)
	mux := srv.Mux()
	doJSON := func(method, path string, body any) *httptest.ResponseRecorder {
		t.Helper()
		var buf bytes.Buffer
		if body != nil {
			_ = json.NewEncoder(&buf).Encode(body)
		}
		req := httptest.NewRequest(method, path, &buf)
		req.Header.Set("Content-Type", "application/json")
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, req)
		return rr
	}

	// Reject "." name
	if err := ValidateHierarchyName("."); !errors.Is(err, ErrHierarchyInvalid) {
		t.Fatalf("expected ErrHierarchyInvalid for name '.', got %v", err)
	}
	if resp := doJSON(http.MethodPost, "/v1/workspaces", map[string]any{"name": "."}); resp.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for workspace name '.', got %d", resp.Code)
	}

	ws := &Workspace{Name: "Modemobile"}
	if err := dbA.CreateWorkspace(ws); err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}
	proj := &Project{WorkspaceID: ws.ID, Name: "monorepo", GitURL: "https://github.com/org/monorepo.git"}
	if err := dbA.CreateProject(proj); err != nil {
		t.Fatalf("CreateProject: %v", err)
	}

	// 2. Traversal / invalid subpath rejection
	badSubpaths := []string{
		"/etc/passwd",
		"../escape",
		"apps/../secret",
		"apps/../../etc",
		`apps\ios`,
		"apps\x00ios",
		"apps\nios",
		".",
	}
	for _, bad := range badSubpaths {
		resp := doJSON(http.MethodPost, "/v1/projects/"+proj.ID+"/subprojects", map[string]any{
			"name":    "bad-sub",
			"subpath": bad,
		})
		if resp.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for bad subpath %q, got %d (%s)", bad, resp.Code, resp.Body.String())
		}
	}

	// 3. Create + Get + Put valid subpath
	resp := doJSON(http.MethodPost, "/v1/projects/"+proj.ID+"/subprojects", map[string]any{
		"name":    "ios",
		"subpath": "apps/ios/",
	})
	if resp.Code != http.StatusCreated {
		t.Fatalf("create subproject failed: %d %s", resp.Code, resp.Body.String())
	}
	var created Subproject
	_ = json.NewDecoder(resp.Body).Decode(&created)
	if created.Subpath != "apps/ios" {
		t.Fatalf("expected normalized subpath 'apps/ios', got %q", created.Subpath)
	}

	resp = doJSON(http.MethodPut, "/v1/subprojects/"+created.ID, map[string]any{
		"subpath": "packages/ios-app",
	})
	if resp.Code != http.StatusOK {
		t.Fatalf("update subproject subpath failed: %d %s", resp.Code, resp.Body.String())
	}
	loaded, err := dbA.GetSubproject(created.ID)
	if err != nil || loaded == nil || loaded.Subpath != "packages/ios-app" {
		t.Fatalf("expected updated subpath 'packages/ios-app', got %+v err=%v", loaded, err)
	}

	// Reject bad subpath on PUT
	resp = doJSON(http.MethodPut, "/v1/subprojects/"+created.ID, map[string]any{
		"subpath": "../outside",
	})
	if resp.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for traversal subpath on PUT, got %d", resp.Code)
	}

	// 4. LWW sync replicates subpath and ignores malformed incoming subpath
	dbB, err := InitDB(filepath.Join(t.TempDir(), "sync_peer.db"))
	if err != nil {
		t.Fatalf("InitDB peer: %v", err)
	}
	defer dbB.Close()

	state, err := dbA.GetSyncStateSince(time.Time{}, "host-a")
	if err != nil {
		t.Fatalf("GetSyncStateSince: %v", err)
	}
	if _, err := dbB.ApplySyncState(state); err != nil {
		t.Fatalf("ApplySyncState: %v", err)
	}
	syncedSub, err := dbB.GetSubproject(created.ID)
	if err != nil || syncedSub == nil || syncedSub.Subpath != "packages/ios-app" {
		t.Fatalf("expected synced subpath 'packages/ios-app', got %+v err=%v", syncedSub, err)
	}

	dbB.applyHierarchySync(nil, nil, []Subproject{{
		ID:        created.ID,
		ProjectID: proj.ID,
		Name:      created.Name,
		Subpath:   "../../etc",
		UpdatedAt: time.Now().UTC().Add(time.Minute),
	}})
	afterBadSync, _ := dbB.GetSubproject(created.ID)
	if afterBadSync == nil || afterBadSync.Subpath != "packages/ios-app" {
		t.Fatalf("malformed subpath in sync payload should be rejected, got %+v", afterBadSync)
	}
}

func TestWorkspacesRoot_Default_Override_And_Validation(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	gotDefault, err := resolveWorkspacesRoot("")
	if err != nil {
		t.Fatalf("resolveWorkspacesRoot default failed: %v", err)
	}
	wantDefault := filepath.Join(home, "Ackbar", "workspaces")
	if gotDefault != wantDefault {
		t.Fatalf("default workspaces_root = %q, want %q", gotDefault, wantDefault)
	}

	gotTilde, err := resolveWorkspacesRoot("~/custom/repos/")
	if err != nil {
		t.Fatalf("resolveWorkspacesRoot ~/ failed: %v", err)
	}
	if gotTilde != filepath.Join(home, "custom", "repos") {
		t.Fatalf("tilde workspaces_root = %q", gotTilde)
	}

	for _, bad := range []string{
		"/",
		"///",
		home,
		"~",
		"/tmp",
		"/private/tmp",
		"/var/tmp",
		"/private/var/tmp",
		"~/.ssh",
		"~/.ssh/keys",
		"~/.claude",
		"~/.gemini",
		"~/.gnupg",
		"~/.aws",
		"relative/dir",
		"/tmp/bad\x00path",
		"/tmp/bad\npath",
	} {
		if _, err := resolveWorkspacesRoot(bad); err == nil {
			t.Errorf("expected resolveWorkspacesRoot(%q) to fail", bad)
		}
	}

	// Symlink to ~/.ssh must also be rejected
	sshDir := filepath.Join(home, ".ssh")
	_ = os.MkdirAll(sshDir, 0700)
	sshLink := filepath.Join(home, "ws-link")
	if err := os.Symlink(sshDir, sshLink); err == nil {
		if _, err := resolveWorkspacesRoot(sshLink); err == nil {
			t.Errorf("expected resolveWorkspacesRoot to reject symlink targeting ~/.ssh")
		}
	}

	// Empty home directory must fail closed (no /tmp fallback)
	if _, err := resolveWorkspacesRootWithHome("~/Ackbar/workspaces", ""); err == nil {
		t.Errorf("expected resolveWorkspacesRootWithHome with empty home to fail closed")
	}

	db, err := InitDB(filepath.Join(t.TempDir(), "settings.db"))
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	defer db.Close()
	srv := NewServer(db)
	srv.homeDir = home

	// Fail closed in validateWorkspacesRootSetting when HOME is unset and srv.homeDir is empty
	t.Run("empty_home_fails_closed", func(t *testing.T) {
		t.Setenv("HOME", "")
		noHomeSrv := &Server{db: db}
		if _, err := noHomeSrv.validateWorkspacesRootSetting(filepath.Join(home, "safe-dir")); err == nil {
			t.Fatalf("expected validateWorkspacesRootSetting to fail closed when effectiveHomeDir is empty")
		}
	})

	// GET settings includes default workspaces_root
	recGet := httptest.NewRecorder()
	srv.handleSettings(recGet, httptest.NewRequest(http.MethodGet, "/v1/settings", nil))
	if recGet.Code != http.StatusOK {
		t.Fatalf("GET /v1/settings failed: %d", recGet.Code)
	}
	var gotSettings map[string]string
	_ = json.Unmarshal(recGet.Body.Bytes(), &gotSettings)
	if gotSettings["workspaces_root"] != "~/Ackbar/workspaces" {
		t.Fatalf("expected default workspaces_root '~/Ackbar/workspaces', got %q", gotSettings["workspaces_root"])
	}

	// Reject invalid workspaces_root updates
	for _, bad := range []string{"", "   ", "/", "///", home, "~", "/tmp", "/private/tmp", "/var/tmp", "~/.ssh", "~/.claude", "/bad\x00dir", "bad\ndir", "relative/ws"} {
		body, _ := json.Marshal(map[string]string{"workspaces_root": bad})
		rec := httptest.NewRecorder()
		srv.handleSettings(rec, httptest.NewRequest(http.MethodPost, "/v1/settings", bytes.NewReader(body)))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("expected 400 for workspaces_root=%q, got %d (%s)", bad, rec.Code, rec.Body.String())
		}
	}

	// Accept valid override
	customRoot := filepath.Join(t.TempDir(), "my-workspaces")
	body, _ := json.Marshal(map[string]string{"workspaces_root": customRoot})
	recPost := httptest.NewRecorder()
	srv.handleSettings(recPost, httptest.NewRequest(http.MethodPost, "/v1/settings", bytes.NewReader(body)))
	if recPost.Code != http.StatusOK {
		t.Fatalf("POST /v1/settings valid workspaces_root failed: %d %s", recPost.Code, recPost.Body.String())
	}
	var updated map[string]string
	_ = json.Unmarshal(recPost.Body.Bytes(), &updated)
	if updated["workspaces_root"] != customRoot {
		t.Fatalf("expected workspaces_root %q, got %q", customRoot, updated["workspaces_root"])
	}
}

func TestBackfillHierarchyGitURLs_NodeHostPathsAndLocalGitRepo(t *testing.T) {
	db, err := InitDB(filepath.Join(t.TempDir(), "backfill.db"))
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	defer db.Close()

	ws := &Workspace{Name: "Personal"}
	if err := db.CreateWorkspace(ws); err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}

	// 1. Project backfilled from node_host_paths.git_remote
	pNHP := &Project{WorkspaceID: ws.ID, Name: "from-nhp"}
	if err := db.CreateProject(pNHP); err != nil {
		t.Fatalf("CreateProject pNHP: %v", err)
	}
	if err := db.SaveNodeHostPath(&NodeHostPath{
		NodePath:   "Personal/from-nhp",
		Host:       "macbook",
		ProjectDir: "/nonexistent/from-nhp",
		GitRemote:  "https://github.com/org/from-nhp.git",
	}); err != nil {
		t.Fatalf("SaveNodeHostPath: %v", err)
	}

	// 2. Project backfilled from real local git repo on disk
	localRepo := filepath.Join(t.TempDir(), "local-repo")
	if err := os.MkdirAll(localRepo, 0755); err != nil {
		t.Fatalf("mkdir localRepo: %v", err)
	}
	initCmd := exec.Command("git", "-C", localRepo, "init", "-b", "main")
	if out, err := initCmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, string(out))
	}
	remoteCmd := exec.Command("git", "-C", localRepo, "remote", "add", "origin", "git@github.com:org/local-proj.git")
	if out, err := remoteCmd.CombinedOutput(); err != nil {
		t.Fatalf("git remote add: %v %s", err, string(out))
	}
	pLocal := &Project{WorkspaceID: ws.ID, Name: "from-local", ProjectDir: localRepo}
	if err := db.CreateProject(pLocal); err != nil {
		t.Fatalf("CreateProject pLocal: %v", err)
	}

	// 3. Project with existing git_url must NOT be overwritten
	pExisting := &Project{WorkspaceID: ws.ID, Name: "already-set", ProjectDir: localRepo, GitURL: "https://github.com/org/keep-existing.git"}
	if err := db.CreateProject(pExisting); err != nil {
		t.Fatalf("CreateProject pExisting: %v", err)
	}

	// 4. Project whose subproject has node_host_paths.git_remote: parent must NOT inherit subproject remote
	pParent := &Project{WorkspaceID: ws.ID, Name: "parent-clean"}
	if err := db.CreateProject(pParent); err != nil {
		t.Fatalf("CreateProject pParent: %v", err)
	}
	subNHP := &Subproject{ProjectID: pParent.ID, Name: "sub-nhp"}
	if err := db.CreateSubproject(subNHP); err != nil {
		t.Fatalf("CreateSubproject subNHP: %v", err)
	}
	if _, err := db.db.Exec(`
		INSERT INTO node_host_paths (node_path, host, project_dir, git_remote, workspace_id, project_id, subproject_id, updated_at)
		VALUES ('Personal/parent-clean/sub-nhp', 'macbook', '/tmp/sub', 'https://github.com/org/sub-nhp.git', ?, ?, ?, ?);
	`, ws.ID, pParent.ID, subNHP.ID, time.Now().UTC()); err != nil {
		t.Fatalf("insert sub node_host_paths: %v", err)
	}

	// 5. Independent subproject backfilled from local git repo; monorepo subproject skipped
	subLocalRepo := filepath.Join(t.TempDir(), "sub-local-repo")
	_ = os.MkdirAll(subLocalRepo, 0755)
	_ = exec.Command("git", "-C", subLocalRepo, "init", "-b", "main").Run()
	_ = exec.Command("git", "-C", subLocalRepo, "remote", "add", "origin", "https://github.com/org/sub-local.git").Run()
	subLocal := &Subproject{ProjectID: pParent.ID, Name: "sub-local", ProjectDir: subLocalRepo}
	if err := db.CreateSubproject(subLocal); err != nil {
		t.Fatalf("CreateSubproject subLocal: %v", err)
	}
	subMono := &Subproject{ProjectID: pParent.ID, Name: "sub-mono", ProjectDir: subLocalRepo, Subpath: "apps/api"}
	if err := db.CreateSubproject(subMono); err != nil {
		t.Fatalf("CreateSubproject subMono: %v", err)
	}

	// 6. Monorepo subdirectory subproject without subpath must NOT promote parent remote into git_url,
	// and must compute relative subpath when parent shares the git top-level; embedded HTTP credentials must be stripped.
	monoLocalRepo := filepath.Join(t.TempDir(), "mono-repo")
	monoBillingDir := filepath.Join(monoLocalRepo, "services", "billing")
	monoWorkerDir := filepath.Join(monoLocalRepo, "services", "worker")
	_ = os.MkdirAll(monoBillingDir, 0755)
	_ = os.MkdirAll(monoWorkerDir, 0755)
	_ = exec.Command("git", "-C", monoLocalRepo, "init", "-b", "main").Run()
	_ = exec.Command("git", "-C", monoLocalRepo, "remote", "add", "origin", "https://x-access-token:ghs_secret_token@github.com/org/monorepo.git").Run()

	pMono := &Project{WorkspaceID: ws.ID, Name: "mono-project", ProjectDir: monoLocalRepo}
	if err := db.CreateProject(pMono); err != nil {
		t.Fatalf("CreateProject pMono: %v", err)
	}
	subMonoBilling := &Subproject{ProjectID: pMono.ID, Name: "billing", ProjectDir: monoBillingDir}
	if err := db.CreateSubproject(subMonoBilling); err != nil {
		t.Fatalf("CreateSubproject subMonoBilling: %v", err)
	}
	subOrphanDir := &Subproject{ProjectID: pParent.ID, Name: "orphan-subdir", ProjectDir: monoWorkerDir}
	if err := db.CreateSubproject(subOrphanDir); err != nil {
		t.Fatalf("CreateSubproject subOrphanDir: %v", err)
	}

	// 7. Embedded HTTP credentials in node_host_paths.git_remote must be stripped on backfill
	pCredNHP := &Project{WorkspaceID: ws.ID, Name: "cred-nhp"}
	if err := db.CreateProject(pCredNHP); err != nil {
		t.Fatalf("CreateProject pCredNHP: %v", err)
	}
	if err := db.SaveNodeHostPath(&NodeHostPath{
		NodePath:  "Personal/cred-nhp",
		Host:      "macbook",
		GitRemote: "https://alice:topsecret@github.com/org/cred-nhp.git",
	}); err != nil {
		t.Fatalf("SaveNodeHostPath pCredNHP: %v", err)
	}

	_ = db.SetSetting("host_name", "macbook")

	// Startup via NewServerWithPlugins invokes BackfillHierarchyGitURLs automatically
	_, err = NewServerWithPlugins(db)
	if err != nil {
		t.Fatalf("NewServerWithPlugins: %v", err)
	}

	gotNHP, _ := db.GetProject(pNHP.ID)
	if gotNHP.GitURL != "https://github.com/org/from-nhp.git" {
		t.Errorf("pNHP.GitURL = %q, want https://github.com/org/from-nhp.git", gotNHP.GitURL)
	}
	gotLocal, _ := db.GetProject(pLocal.ID)
	if gotLocal.GitURL != "git@github.com:org/local-proj.git" {
		t.Errorf("pLocal.GitURL = %q, want git@github.com:org/local-proj.git", gotLocal.GitURL)
	}
	gotExisting, _ := db.GetProject(pExisting.ID)
	if gotExisting.GitURL != "https://github.com/org/keep-existing.git" {
		t.Errorf("pExisting.GitURL overwritten: %q", gotExisting.GitURL)
	}
	gotParent, _ := db.GetProject(pParent.ID)
	if gotParent.GitURL != "" {
		t.Errorf("pParent.GitURL should remain empty, got %q", gotParent.GitURL)
	}
	gotSubNHP, _ := db.GetSubproject(subNHP.ID)
	if gotSubNHP.GitURL != "https://github.com/org/sub-nhp.git" {
		t.Errorf("subNHP.GitURL = %q, want https://github.com/org/sub-nhp.git", gotSubNHP.GitURL)
	}
	gotSubLocal, _ := db.GetSubproject(subLocal.ID)
	if gotSubLocal.GitURL != "https://github.com/org/sub-local.git" {
		t.Errorf("subLocal.GitURL = %q, want https://github.com/org/sub-local.git", gotSubLocal.GitURL)
	}
	gotSubMono, _ := db.GetSubproject(subMono.ID)
	if gotSubMono.GitURL != "" {
		t.Errorf("monorepo subproject should not backfill git_url, got %q", gotSubMono.GitURL)
	}
	gotMonoProj, _ := db.GetProject(pMono.ID)
	if gotMonoProj.GitURL != "https://github.com/org/monorepo.git" {
		t.Errorf("pMono.GitURL = %q, want credential-stripped https://github.com/org/monorepo.git", gotMonoProj.GitURL)
	}
	gotBilling, _ := db.GetSubproject(subMonoBilling.ID)
	if gotBilling.GitURL != "" || gotBilling.Subpath != "services/billing" {
		t.Errorf("subMonoBilling got git_url=%q subpath=%q, want '' and 'services/billing'", gotBilling.GitURL, gotBilling.Subpath)
	}
	gotOrphanSub, _ := db.GetSubproject(subOrphanDir.ID)
	if gotOrphanSub.GitURL != "" {
		t.Errorf("subOrphanDir should not inherit repo remote into git_url, got %q", gotOrphanSub.GitURL)
	}
	gotCredNHP, _ := db.GetProject(pCredNHP.ID)
	if gotCredNHP.GitURL != "https://github.com/org/cred-nhp.git" {
		t.Errorf("pCredNHP.GitURL = %q, want credential-stripped https://github.com/org/cred-nhp.git", gotCredNHP.GitURL)
	}

	// Second backfill call must be idempotent (0 updates)
	secondCount, err := db.BackfillHierarchyGitURLs("macbook")
	if err != nil || secondCount != 0 {
		t.Fatalf("expected 0 updates on second backfill, got %d err=%v", secondCount, err)
	}
}

func TestEnsureManagedDir_Validation_Clone_Reuse_And_FailureCleanup(t *testing.T) {
	for _, good := range []string{
		"https://github.com/org/repo.git",
		"ssh://git@github.com/org/repo.git",
		"git@github.com:org/repo.git",
		"deploy_user@git.internal-host.io:team/app.git",
	} {
		if err := validateGitCloneURL(good); err != nil {
			t.Errorf("expected valid git URL %q, got %v", good, err)
		}
	}

	for _, bad := range []string{
		"",
		"   ",
		"--upload-pack=touch /tmp/pwned",
		"-c",
		"https://example.com/repo.git --bad",
		"https://example.com/repo\n",
		"https://example.com/\x00repo",
		"ext::sh -c id",
		"fd::17/foo",
		"file:///etc/passwd",
		"http://github.com/org/repo.git",
		"git://github.com/org/repo.git",
		"/tmp/local/repo.git",
		"git@-oProxyCommand=evil:repo",
	} {
		if err := validateGitCloneURL(bad); !errors.Is(err, ErrInvalidGitURL) {
			t.Errorf("expected ErrInvalidGitURL for %q, got %v", bad, err)
		}
	}

	// Sanitize credentials in git clone stderr/stdout
	sanitized := sanitizeGitErrorOutput(
		"fatal: repository 'https://ghp_tok123@github.com/org/r.git' and ssh://user:pw123@git.example.com/r.git failed",
		"https://ghp_tok123@github.com/org/r.git",
	)
	if strings.Contains(sanitized, "ghp_tok123") || strings.Contains(sanitized, "pw123") {
		t.Fatalf("credentials leaked in sanitized git error: %q", sanitized)
	}
	if !strings.Contains(sanitized, "https://***@github.com") || !strings.Contains(sanitized, "ssh://***@git.example.com") {
		t.Fatalf("expected redacted credentials in output, got: %q", sanitized)
	}

	base := t.TempDir()
	ctx := context.Background()

	// Real git clone failure must redact embedded credentials in returned error
	credFailTarget := filepath.Join(base, "cred-fail")
	credErr := ensureManagedDir(ctx, credFailTarget, "https://user:supersecretpass@127.0.0.1:1/org/repo.git")
	if credErr == nil {
		t.Fatalf("expected error cloning unreachable loopback URL")
	}
	if strings.Contains(credErr.Error(), "supersecretpass") {
		t.Fatalf("clone error leaked credentials: %v", credErr)
	}

	enableLocalGitCloneForTest(t)
	bareRepo := createBareGitRepoFixture(t, map[string]string{"README.md": "hello\n"})

	// 1. Fresh clone succeeds
	clonedDir := filepath.Join(base, "cloned")
	if err := ensureManagedDir(ctx, clonedDir, bareRepo); err != nil {
		t.Fatalf("ensureManagedDir clone failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(clonedDir, "README.md")); err != nil {
		t.Fatalf("expected cloned README.md: %v", err)
	}

	// 2. Existing directory is reused without overwrite
	marker := filepath.Join(clonedDir, "local-marker.txt")
	_ = os.WriteFile(marker, []byte("keep"), 0644)
	if err := ensureManagedDir(ctx, clonedDir, filepath.Join(base, "nonexistent-remote.git")); err != nil {
		t.Fatalf("expected existing directory reuse without touching remote: %v", err)
	}
	if data, err := os.ReadFile(marker); err != nil || string(data) != "keep" {
		t.Fatalf("existing dir marker was disturbed: err=%v data=%q", err, string(data))
	}

	// 3. Failed clone cleans up partial directory
	badTarget := filepath.Join(base, "failed-clone")
	err := ensureManagedDir(ctx, badTarget, filepath.Join(base, "missing-bare.git"))
	if err == nil {
		t.Fatalf("expected error cloning missing repo")
	}
	if !strings.Contains(err.Error(), "git clone") {
		t.Errorf("expected clear git clone error, got: %v", err)
	}
	if _, statErr := os.Stat(badTarget); !os.IsNotExist(statErr) {
		t.Fatalf("expected partial directory %q cleaned up, stat err=%v", badTarget, statErr)
	}
}

func TestHandleSpawn_ManagedWorkspaces(t *testing.T) {
	db, err := InitDB(filepath.Join(t.TempDir(), "managed_spawn.db"))
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	defer db.Close()

	srv := NewServer(db)
	wsRoot := filepath.Join(t.TempDir(), "workspaces-root")
	if err := db.SetSetting("workspaces_root", wsRoot); err != nil {
		t.Fatalf("SetSetting workspaces_root: %v", err)
	}

	ws := &Workspace{Name: "Modemobile"}
	if err := db.CreateWorkspace(ws); err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}

	// Verify API rejects unsafe git_url schemes at project creation time (allowLocalGitCloneForTest == false)
	mux := srv.Mux()
	for _, unsafeURL := range []string{"file:///tmp/repo.git", "http://github.com/org/repo.git", "ext::sh -c id", "--upload-pack=evil"} {
		body, _ := json.Marshal(map[string]any{"name": "unsafe", "git_url": unsafeURL})
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/v1/workspaces/"+ws.ID+"/projects", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 rejecting unsafe git_url %q at project creation, got %d (%s)", unsafeURL, rec.Code, rec.Body.String())
		}
	}

	enableLocalGitCloneForTest(t)

	projRepo := createBareGitRepoFixture(t, map[string]string{
		"README.md": "project root\n",
	})
	subRepo := createBareGitRepoFixture(t, map[string]string{
		"go.mod":               "module sub\n",
		"services/api/main.go": "package main\n",
	})
	monoRepo := createBareGitRepoFixture(t, map[string]string{
		"apps/ios/Podfile": "platform :ios\n",
		"apps/web/pkg.txt": "web\n",
	})

	projGit := &Project{WorkspaceID: ws.ID, Name: "ackbar", GitURL: projRepo}
	if err := db.CreateProject(projGit); err != nil {
		t.Fatalf("CreateProject projGit: %v", err)
	}
	projMono := &Project{WorkspaceID: ws.ID, Name: "ngl-mono", GitURL: monoRepo}
	if err := db.CreateProject(projMono); err != nil {
		t.Fatalf("CreateProject projMono: %v", err)
	}
	projNonGit := &Project{WorkspaceID: ws.ID, Name: "scratch"}
	if err := db.CreateProject(projNonGit); err != nil {
		t.Fatalf("CreateProject projNonGit: %v", err)
	}
	subIndep := &Subproject{ProjectID: projGit.ID, Name: "worker", GitURL: subRepo}
	if err := db.CreateSubproject(subIndep); err != nil {
		t.Fatalf("CreateSubproject subIndep: %v", err)
	}
	subIndepSubpath := &Subproject{ProjectID: projGit.ID, Name: "worker-api", GitURL: subRepo, Subpath: "services/api"}
	if err := db.CreateSubproject(subIndepSubpath); err != nil {
		t.Fatalf("CreateSubproject subIndepSubpath: %v", err)
	}
	subMono := &Subproject{ProjectID: projMono.ID, Name: "ios", Subpath: "apps/ios"}
	if err := db.CreateSubproject(subMono); err != nil {
		t.Fatalf("CreateSubproject subMono: %v", err)
	}
	// Seed a dirty/malicious git_url directly in SQLite to verify spawn-time defense in depth
	badProjID := "prj_bad_giturl"
	now := time.Now().UTC()
	if _, err := db.db.Exec(`
		INSERT INTO projects (id, workspace_id, name, project_dir, git_url, created_at, updated_at, deleted_at)
		VALUES (?, ?, 'malicious', '', '--upload-pack=touch /tmp/bad', ?, ?, NULL);
	`, badProjID, ws.ID, now, now); err != nil {
		t.Fatalf("seed malicious project row: %v", err)
	}

	spawn := func(payload map[string]any) (*httptest.ResponseRecorder, *Session) {
		t.Helper()
		payload["agent"] = "claude-code"
		payload["engine_type"] = EngineHeadless
		body, _ := json.Marshal(payload)
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/v1/sessions/spawn", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		srv.handleSpawn(rec, req)
		if rec.Code != http.StatusOK {
			return rec, nil
		}
		var out struct {
			Session *Session `json:"session"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode spawn response: %v", err)
		}
		return rec, out.Session
	}

	// 1. Project git clone via project_id (empty cwd and node_path)
	rec, sess := spawn(map[string]any{"project_id": projGit.ID})
	if rec.Code != http.StatusOK || sess == nil {
		t.Fatalf("project clone spawn failed: %d %s", rec.Code, rec.Body.String())
	}
	wantProjDir := filepath.Join(wsRoot, "Modemobile", "ackbar")
	if sess.Cwd != wantProjDir {
		t.Fatalf("sess.Cwd = %q, want %q", sess.Cwd, wantProjDir)
	}
	if sess.WorkspaceID != ws.ID || sess.ProjectID != projGit.ID || sess.NodePath != "Modemobile/ackbar" {
		t.Fatalf("unexpected hierarchy metadata on session: %+v", sess)
	}
	if _, err := os.Stat(filepath.Join(wantProjDir, "README.md")); err != nil {
		t.Fatalf("expected cloned README.md in %s: %v", wantProjDir, err)
	}
	// Verify tree_nodes and node_host_paths were NOT written
	if n, _ := db.GetNode("Modemobile/ackbar"); n != nil {
		t.Fatalf("managed spawn must not write tree_nodes, got: %+v", n)
	}
	if nhps, _ := db.ListNodeHostPaths("Modemobile/ackbar"); len(nhps) != 0 {
		t.Fatalf("managed spawn must not write node_host_paths, got: %+v", nhps)
	}

	// 2. Existing directory reuse when cwd == node_path
	marker := filepath.Join(wantProjDir, "dirty-work.txt")
	_ = os.WriteFile(marker, []byte("unsaved"), 0644)
	rec, sess = spawn(map[string]any{"node_path": "Modemobile/ackbar", "cwd": "Modemobile/ackbar"})
	if rec.Code != http.StatusOK || sess == nil || sess.Cwd != wantProjDir {
		t.Fatalf("existing dir reuse failed: code=%d body=%s sess=%+v", rec.Code, rec.Body.String(), sess)
	}
	if data, err := os.ReadFile(marker); err != nil || string(data) != "unsaved" {
		t.Fatalf("existing directory content modified: err=%v data=%q", err, string(data))
	}

	// 3. Independent subproject clone via subproject_id only
	rec, sess = spawn(map[string]any{"subproject_id": subIndep.ID})
	if rec.Code != http.StatusOK || sess == nil {
		t.Fatalf("independent subproject spawn failed: %d %s", rec.Code, rec.Body.String())
	}
	wantSubDir := filepath.Join(wsRoot, "Modemobile", "ackbar", "worker")
	if sess.Cwd != wantSubDir {
		t.Fatalf("independent subproject Cwd = %q, want %q", sess.Cwd, wantSubDir)
	}
	if sess.WorkspaceID != ws.ID || sess.ProjectID != projGit.ID || sess.SubprojectID != subIndep.ID {
		t.Fatalf("expected all 3 hierarchy IDs populated, got ws=%q prj=%q sub=%q", sess.WorkspaceID, sess.ProjectID, sess.SubprojectID)
	}
	if _, err := os.Stat(filepath.Join(wantSubDir, "go.mod")); err != nil {
		t.Fatalf("expected cloned go.mod in %s: %v", wantSubDir, err)
	}

	// 4. Monorepo subpath clones parent repo and resolves subpath inside it
	rec, sess = spawn(map[string]any{"subproject_id": subMono.ID})
	if rec.Code != http.StatusOK || sess == nil {
		t.Fatalf("monorepo subproject spawn failed: %d %s", rec.Code, rec.Body.String())
	}
	wantMonoRoot := filepath.Join(wsRoot, "Modemobile", "ngl-mono")
	wantMonoSub := filepath.Join(wantMonoRoot, "apps", "ios")
	if sess.Cwd != wantMonoSub {
		t.Fatalf("monorepo Cwd = %q, want %q", sess.Cwd, wantMonoSub)
	}
	if _, err := os.Stat(filepath.Join(wantMonoSub, "Podfile")); err != nil {
		t.Fatalf("expected Podfile in monorepo subpath %s: %v", wantMonoSub, err)
	}
	if _, err := os.Stat(filepath.Join(wantMonoRoot, "ios")); !os.IsNotExist(err) {
		t.Fatalf("monorepo subproject should not create duplicate dir at %s", filepath.Join(wantMonoRoot, "ios"))
	}

	// Symlink escape inside monorepo subpath must be rejected
	outsideDir := t.TempDir()
	escapeLink := filepath.Join(wantMonoRoot, "apps", "escape-link")
	if err := os.Symlink(outsideDir, escapeLink); err != nil {
		t.Fatalf("create test symlink: %v", err)
	}
	subEscape := &Subproject{ProjectID: projMono.ID, Name: "escape", Subpath: "apps/escape-link"}
	if err := db.CreateSubproject(subEscape); err != nil {
		t.Fatalf("CreateSubproject subEscape: %v", err)
	}
	rec, _ = spawn(map[string]any{"subproject_id": subEscape.ID})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for symlink escape subpath, got %d (%s)", rec.Code, rec.Body.String())
	}

	// 5. Non-git project & workspace-only mkdir
	rec, sess = spawn(map[string]any{"project_id": projNonGit.ID})
	if rec.Code != http.StatusOK || sess == nil || sess.Cwd != filepath.Join(wsRoot, "Modemobile", "scratch") {
		t.Fatalf("non-git project spawn failed: code=%d sess=%+v body=%s", rec.Code, sess, rec.Body.String())
	}
	if info, err := os.Stat(sess.Cwd); err != nil || !info.IsDir() {
		t.Fatalf("expected non-git project dir created: %v", err)
	}

	rec, sess = spawn(map[string]any{"workspace_id": ws.ID})
	if rec.Code != http.StatusOK || sess == nil || sess.Cwd != filepath.Join(wsRoot, "Modemobile") {
		t.Fatalf("workspace-only spawn failed: code=%d sess=%+v body=%s", rec.Code, sess, rec.Body.String())
	}

	// 6. Malicious git_url rejected with 400 and no directory created
	rec, _ = spawn(map[string]any{"project_id": badProjID})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for malicious git_url, got %d (%s)", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(filepath.Join(wsRoot, "Modemobile", "malicious")); !os.IsNotExist(err) {
		t.Fatalf("malicious git_url should not create directory")
	}

	// 6b. Independent subproject with both git_url and subpath clones into <sub> and resolves subpath inside it
	rec, sess = spawn(map[string]any{"subproject_id": subIndepSubpath.ID})
	if rec.Code != http.StatusOK || sess == nil {
		t.Fatalf("independent subproject+subpath spawn failed: %d %s", rec.Code, rec.Body.String())
	}
	wantIndepSubpathDir := filepath.Join(wsRoot, "Modemobile", "ackbar", "worker-api", "services", "api")
	if sess.Cwd != wantIndepSubpathDir {
		t.Fatalf("independent subproject+subpath Cwd = %q, want %q", sess.Cwd, wantIndepSubpathDir)
	}
	if _, err := os.Stat(filepath.Join(wantIndepSubpathDir, "main.go")); err != nil {
		t.Fatalf("expected main.go inside %s: %v", wantIndepSubpathDir, err)
	}

	// 6c. Symlink escape on project directory under workspaces_root must be rejected
	projSymlink := &Project{WorkspaceID: ws.ID, Name: "symlink-proj"}
	if err := db.CreateProject(projSymlink); err != nil {
		t.Fatalf("CreateProject projSymlink: %v", err)
	}
	if err := os.Symlink(outsideDir, filepath.Join(wsRoot, "Modemobile", "symlink-proj")); err != nil {
		t.Fatalf("create project symlink: %v", err)
	}
	rec, _ = spawn(map[string]any{"project_id": projSymlink.ID})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for symlink escape on project dir, got %d (%s)", rec.Code, rec.Body.String())
	}

	// 6d. Concurrent monorepo subpath spawns serialize cleanly under repoDir lock
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, s := spawn(map[string]any{"subproject_id": subMono.ID})
			if r.Code != http.StatusOK || s == nil || s.Cwd != wantMonoSub {
				t.Errorf("concurrent monorepo spawn failed: code=%d sess=%+v", r.Code, s)
			}
		}()
	}
	wg.Wait()

	// 7. Missing hierarchy ID rejected with 404
	rec, _ = spawn(map[string]any{"project_id": "prj_missing123"})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown project_id, got %d (%s)", rec.Code, rec.Body.String())
	}

	// 8. Explicit absolute cwd override bypasses managed root
	explicitDir := filepath.Join(t.TempDir(), "custom-override")
	rec, sess = spawn(map[string]any{"project_id": projGit.ID, "cwd": explicitDir})
	if rec.Code != http.StatusOK || sess == nil || sess.Cwd != explicitDir {
		t.Fatalf("explicit cwd override failed: code=%d sess=%+v body=%s", rec.Code, sess, rec.Body.String())
	}
}

func TestHierarchyIDs_PreservedAcrossAdoptionRotationAndReconciliation(t *testing.T) {
	db, err := InitDB(filepath.Join(t.TempDir(), "hierarchy_preserve.db"))
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	defer db.Close()

	srv := NewServer(db)
	srv.SetHostIdentity("local", "Local")
	cwd := t.TempDir()
	t0 := time.Now().UTC().Add(-time.Minute)

	// 1. EngineTmux spawning session adoption via resolveOrAdoptHookSession
	spawning := &Session{
		ID:           "claude-code:local:temp-uuid-1",
		Agent:        "claude-code",
		Host:         "local",
		NativeID:     "temp-uuid-1",
		Managed:      true,
		EngineType:   EngineTmux,
		State:        StateUnknown,
		TmuxName:     "ackbar-claude-code-temp-uuid-1",
		Cwd:          cwd,
		NodePath:     "Modemobile/ackbar/ios",
		WorkspaceID:  "ws_adopt",
		ProjectID:    "prj_adopt",
		SubprojectID: "sub_adopt",
		StartedAt:    t0,
		LastEventAt:  t0,
	}
	if err := db.SaveSession(spawning); err != nil {
		t.Fatalf("SaveSession spawning: %v", err)
	}

	adopted, ok := srv.resolveOrAdoptHookSession(&Event{
		Agent:    "claude-code",
		NativeID: "real-native-1",
		Cwd:      cwd,
	}, "local", "claude-code:local:real-native-1", "")
	if !ok || adopted == nil {
		t.Fatalf("expected spawning tmux session adoption to succeed")
	}
	if adopted.WorkspaceID != "ws_adopt" || adopted.ProjectID != "prj_adopt" || adopted.SubprojectID != "sub_adopt" {
		t.Fatalf("adopted tmux session dropped hierarchy IDs: ws=%q prj=%q sub=%q", adopted.WorkspaceID, adopted.ProjectID, adopted.SubprojectID)
	}

	// 2. EngineTmux /clear rotation via resolveOrAdoptHookSession
	adopted.State = StateWorking
	if err := db.SaveSession(adopted); err != nil {
		t.Fatalf("SaveSession adopted: %v", err)
	}
	rotated, ok := srv.resolveOrAdoptHookSession(&Event{
		Agent:    "claude-code",
		NativeID: "real-native-2",
		Cwd:      cwd,
	}, "local", "claude-code:local:real-native-2", "")
	if !ok || rotated == nil {
		t.Fatalf("expected tmux /clear rotation to succeed")
	}
	if rotated.WorkspaceID != "ws_adopt" || rotated.ProjectID != "prj_adopt" || rotated.SubprojectID != "sub_adopt" {
		t.Fatalf("tmux /clear rotation dropped hierarchy IDs: ws=%q prj=%q sub=%q", rotated.WorkspaceID, rotated.ProjectID, rotated.SubprojectID)
	}

	// 3. Headless conversation rotation preserves hierarchy IDs
	headlessSess := &Session{
		ID:           "claude-code:local:headless-1",
		Agent:        "claude-code",
		Host:         "local",
		NativeID:     "headless-1",
		Managed:      true,
		EngineType:   EngineHeadless,
		State:        StateIdle,
		Cwd:          cwd,
		NodePath:     "Modemobile/ackbar/ios",
		WorkspaceID:  "ws_hl",
		ProjectID:    "prj_hl",
		SubprojectID: "sub_hl",
		StartedAt:    t0,
		LastEventAt:  t0,
	}
	if err := db.SaveSession(headlessSess); err != nil {
		t.Fatalf("SaveSession headless: %v", err)
	}
	newHeadless, err := srv.rotateHeadlessConversation(context.Background(), headlessSess, "Cleared (context reset)", "", true)
	if err != nil || newHeadless == nil {
		t.Fatalf("rotateHeadlessConversation failed: %v", err)
	}
	if newHeadless.WorkspaceID != "ws_hl" || newHeadless.ProjectID != "prj_hl" || newHeadless.SubprojectID != "sub_hl" {
		t.Fatalf("rotateHeadlessConversation dropped hierarchy IDs: ws=%q prj=%q sub=%q", newHeadless.WorkspaceID, newHeadless.ProjectID, newHeadless.SubprojectID)
	}

	// 4. reconcileAntigravityTmuxSession merges hierarchy IDs onto existingReal
	oldID := "antigravity:local:temp-agy-1"
	realID := "antigravity:local:real-agy-1"
	oldAgy := &Session{
		ID:           oldID,
		Agent:        "antigravity",
		Host:         "local",
		NativeID:     "temp-agy-1",
		Cwd:          cwd,
		NodePath:     "Modemobile/ackbar/ios",
		WorkspaceID:  "ws_agy",
		ProjectID:    "prj_agy",
		SubprojectID: "sub_agy",
		Managed:      true,
		TmuxName:     "ackbar-antigravity-temp-agy-1",
		StartedAt:    t0,
		LastEventAt:  t0,
	}
	realAgy := &Session{
		ID:          realID,
		Agent:       "antigravity",
		Host:        "local",
		NativeID:    "real-agy-1",
		Cwd:         cwd,
		Managed:     false,
		StartedAt:   t0,
		LastEventAt: t0,
	}
	_ = db.SaveSession(oldAgy)
	_ = db.SaveSession(realAgy)

	state := &ScanState{
		hostName:        "local",
		knownIDs:        map[string]*Session{oldID: oldAgy, realID: realAgy},
		knownByNativeID: map[string]*Session{"temp-agy-1": oldAgy, "real-agy-1": realAgy},
		knownByTmux:     map[string]*Session{},
	}
	srv.reconcileAntigravityTmuxSession(context.Background(), state, "antigravity", oldAgy.TmuxName, "temp-agy-1", "real-agy-1", 12345)
	persistedReal, _ := db.GetSession(realID)
	if persistedReal == nil || persistedReal.WorkspaceID != "ws_agy" || persistedReal.ProjectID != "prj_agy" || persistedReal.SubprojectID != "sub_agy" {
		t.Fatalf("reconcileAntigravityTmuxSession dropped hierarchy IDs: %+v", persistedReal)
	}
}

func TestEnsureManagedDir_ExistingEmptyClones_NonEmptySkips(t *testing.T) {
	enableLocalGitCloneForTest(t)
	bareRepo := createBareGitRepoFixture(t, map[string]string{"README.md": "empty-dir-clone\n"})
	base := t.TempDir()
	ctx := context.Background()

	// 1. Existing empty directory is cloned into when git_url is set
	emptyTarget := filepath.Join(base, "existing-empty")
	if err := os.MkdirAll(emptyTarget, 0755); err != nil {
		t.Fatalf("mkdir emptyTarget: %v", err)
	}
	if err := ensureManagedDir(ctx, emptyTarget, bareRepo); err != nil {
		t.Fatalf("ensureManagedDir into existing empty dir failed: %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(emptyTarget, "README.md")); err != nil || string(data) != "empty-dir-clone\n" {
		t.Fatalf("expected cloned README.md in emptyTarget, err=%v data=%q", err, string(data))
	}

	// 2. Existing non-empty directory skips cloning and preserves contents
	nonEmptyTarget := filepath.Join(base, "existing-nonempty")
	if err := os.MkdirAll(nonEmptyTarget, 0755); err != nil {
		t.Fatalf("mkdir nonEmptyTarget: %v", err)
	}
	keepFile := filepath.Join(nonEmptyTarget, "keep.txt")
	if err := os.WriteFile(keepFile, []byte("keep-me"), 0644); err != nil {
		t.Fatalf("write keep.txt: %v", err)
	}
	if err := ensureManagedDir(ctx, nonEmptyTarget, filepath.Join(base, "nonexistent-remote.git")); err != nil {
		t.Fatalf("expected non-empty dir to skip clone without error, got: %v", err)
	}
	if data, err := os.ReadFile(keepFile); err != nil || string(data) != "keep-me" {
		t.Fatalf("non-empty dir content disturbed: err=%v data=%q", err, string(data))
	}
	if _, err := os.Stat(filepath.Join(nonEmptyTarget, ".git")); !os.IsNotExist(err) {
		t.Fatalf("expected no .git created in skipped non-empty dir, stat err=%v", err)
	}

	// 3. Clone failure into an existing empty directory preserves cleanTarget and leaves no temp dirs
	failEmptyTarget := filepath.Join(base, "existing-empty-fail")
	if err := os.MkdirAll(failEmptyTarget, 0755); err != nil {
		t.Fatalf("mkdir failEmptyTarget: %v", err)
	}
	if err := ensureManagedDir(ctx, failEmptyTarget, filepath.Join(base, "missing-bare.git")); err == nil {
		t.Fatalf("expected clone failure for missing repo")
	}
	if info, err := os.Lstat(failEmptyTarget); err != nil || !info.IsDir() {
		t.Fatalf("expected existing empty target %q preserved on clone failure, info=%v err=%v", failEmptyTarget, info, err)
	}
	leftovers, err := filepath.Glob(filepath.Join(base, ".ackbar-clone-*"))
	if err != nil {
		t.Fatalf("glob temp dirs: %v", err)
	}
	if len(leftovers) > 0 {
		t.Fatalf("expected no leftover .ackbar-clone-* temp dirs, found %v", leftovers)
	}

	// 4. Symlink at target path is rejected
	symlinkReal := filepath.Join(base, "symlink-real")
	if err := os.MkdirAll(symlinkReal, 0755); err != nil {
		t.Fatalf("mkdir symlinkReal: %v", err)
	}
	symlinkTarget := filepath.Join(base, "symlink-target")
	if err := os.Symlink(symlinkReal, symlinkTarget); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	if err := ensureManagedDir(ctx, symlinkTarget, bareRepo); err == nil {
		t.Fatalf("expected symlink target to be rejected")
	}
}

func TestBackfillHierarchyGitURLs_SessionCwdFallbackSkipsEmptyManagedDir(t *testing.T) {
	db, err := InitDB(filepath.Join(t.TempDir(), "backfill_sessions.db"))
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	defer db.Close()

	ws := &Workspace{Name: "Personal"}
	if err := db.CreateWorkspace(ws); err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}

	// Project has a foreign Linux project_dir that does not exist on this host.
	proj := &Project{
		WorkspaceID: ws.ID,
		Name:        "Ackbar",
		ProjectDir:  "/home/dev4u/Personal/ackbar",
	}
	if err := db.CreateProject(proj); err != nil {
		t.Fatalf("CreateProject: %v", err)
	}

	base := t.TempDir()
	emptyManagedDir := filepath.Join(base, "Ackbar", "workspaces", "Personal", "Ackbar")
	if err := os.MkdirAll(emptyManagedDir, 0755); err != nil {
		t.Fatalf("mkdir emptyManagedDir: %v", err)
	}

	realRepo := filepath.Join(base, "Work", "Personal", "ackbar")
	if err := os.MkdirAll(realRepo, 0755); err != nil {
		t.Fatalf("mkdir realRepo: %v", err)
	}
	if out, err := exec.Command("git", "-C", realRepo, "init", "-b", "main").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, string(out))
	}
	if out, err := exec.Command("git", "-C", realRepo, "remote", "add", "origin", "https://github.com/dev4u/ackbar.git").CombinedOutput(); err != nil {
		t.Fatalf("git remote add: %v %s", err, string(out))
	}

	tOld := time.Now().UTC().Add(-2 * time.Hour)
	tNew := time.Now().UTC().Add(-1 * time.Minute)

	// Older local session points to the real git repository.
	if err := db.SaveSession(&Session{
		ID:          "claude-code:macbook:older-real",
		Agent:       "claude-code",
		Host:        "macbook",
		NativeID:    "older-real",
		Cwd:         realRepo,
		NodePath:    "Personal/Ackbar",
		WorkspaceID: ws.ID,
		ProjectID:   proj.ID,
		StartedAt:   tOld,
		LastEventAt: tOld,
	}); err != nil {
		t.Fatalf("SaveSession older: %v", err)
	}

	// Newer failed session points to the empty non-git managed workspace directory.
	if err := db.SaveSession(&Session{
		ID:          "claude-code:macbook:newer-empty",
		Agent:       "claude-code",
		Host:        "macbook",
		NativeID:    "newer-empty",
		Cwd:         emptyManagedDir,
		NodePath:    "Personal/Ackbar",
		WorkspaceID: ws.ID,
		ProjectID:   proj.ID,
		StartedAt:   tNew,
		LastEventAt: tNew,
	}); err != nil {
		t.Fatalf("SaveSession newer: %v", err)
	}

	updated, err := db.BackfillHierarchyGitURLs("macbook")
	if err != nil {
		t.Fatalf("BackfillHierarchyGitURLs: %v", err)
	}
	if updated != 1 {
		t.Fatalf("updated = %d, want 1", updated)
	}

	got, err := db.GetProject(proj.ID)
	if err != nil || got == nil {
		t.Fatalf("GetProject: %v", err)
	}
	if got.GitURL != "https://github.com/dev4u/ackbar.git" {
		t.Fatalf("proj.GitURL = %q, want https://github.com/dev4u/ackbar.git", got.GitURL)
	}
}

func TestHandleSpawn_ExplicitCwdHierarchyResolution(t *testing.T) {
	db, err := InitDB(filepath.Join(t.TempDir(), "explicit_cwd_hierarchy.db"))
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	defer db.Close()

	srv := NewServer(db)
	srv.homeDir = t.TempDir()
	wsRoot := filepath.Join(t.TempDir(), "workspaces-root")
	if err := db.SetSetting("workspaces_root", wsRoot); err != nil {
		t.Fatalf("SetSetting workspaces_root: %v", err)
	}

	if err := db.SaveAccount(&AgentAccount{
		ID:    "claude-code:work",
		Agent: "claude-code",
		Name:  "work",
	}); err != nil {
		t.Fatalf("SaveAccount: %v", err)
	}

	ws := &Workspace{
		Name:          "Modemobile",
		AgentAccounts: map[string]string{"claude-code": "claude-code:work"},
	}
	if err := db.CreateWorkspace(ws); err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}
	wsOther := &Workspace{Name: "Personal"}
	if err := db.CreateWorkspace(wsOther); err != nil {
		t.Fatalf("CreateWorkspace wsOther: %v", err)
	}

	// Stale Linux project_dir values verify managed workspacesRoot matching takes over cleanly on macOS/other hosts.
	proj := &Project{
		WorkspaceID: ws.ID,
		Name:        "NGL",
		ProjectDir:  "/home/dev4u/Work/Modemobile/NGL",
	}
	if err := db.CreateProject(proj); err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	sub := &Subproject{
		ProjectID:  proj.ID,
		Name:       "ngl-android",
		ProjectDir: "/home/dev4u/Work/Modemobile/NGL/ngl-android",
	}
	if err := db.CreateSubproject(sub); err != nil {
		t.Fatalf("CreateSubproject: %v", err)
	}

	// Root tree_nodes row must not shadow deeper managed subproject directory.
	if err := db.SaveNode(&TreeNode{Path: "Modemobile", ProjectDir: ""}); err != nil {
		t.Fatalf("SaveNode root: %v", err)
	}

	spawn := func(payload map[string]any) (*httptest.ResponseRecorder, *Session) {
		t.Helper()
		payload["agent"] = "claude-code"
		payload["engine_type"] = EngineHeadless
		body, _ := json.Marshal(payload)
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/v1/sessions/spawn", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		srv.handleSpawn(rec, req)
		if rec.Code != http.StatusOK {
			return rec, nil
		}
		var out struct {
			Session *Session `json:"session"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode spawn response: %v", err)
		}
		return rec, out.Session
	}

	// 1. Explicit cwd + node_path populates all 3 IDs, canonicalizes node_path, applies workspace account, and preserves cwd.
	customWorktree := filepath.Join(t.TempDir(), "ngl-android-worktree")
	if err := os.MkdirAll(customWorktree, 0755); err != nil {
		t.Fatalf("mkdir customWorktree: %v", err)
	}
	rec, sess := spawn(map[string]any{
		"cwd":       customWorktree,
		"node_path": "modemobile/ngl/ngl-android",
	})
	if rec.Code != http.StatusOK || sess == nil {
		t.Fatalf("spawn with cwd + node_path failed: code=%d body=%s", rec.Code, rec.Body.String())
	}
	if sess.Cwd != customWorktree {
		t.Fatalf("sess.Cwd = %q, want preserved %q", sess.Cwd, customWorktree)
	}
	if sess.WorkspaceID != ws.ID || sess.ProjectID != proj.ID || sess.SubprojectID != sub.ID {
		t.Fatalf("expected ws=%q prj=%q sub=%q, got ws=%q prj=%q sub=%q", ws.ID, proj.ID, sub.ID, sess.WorkspaceID, sess.ProjectID, sess.SubprojectID)
	}
	if sess.NodePath != "Modemobile/NGL/ngl-android" {
		t.Fatalf("sess.NodePath = %q, want Modemobile/NGL/ngl-android", sess.NodePath)
	}
	if sess.AccountID != "claude-code:work" {
		t.Fatalf("sess.AccountID = %q, want claude-code:work", sess.AccountID)
	}

	// 2. Explicit cwd only under <workspacesRoot>/Modemobile/NGL/ngl-android resolves node_path, all 3 IDs, and workspace account.
	managedAndroidDir := filepath.Join(wsRoot, "Modemobile", "NGL", "ngl-android")
	if err := os.MkdirAll(managedAndroidDir, 0755); err != nil {
		t.Fatalf("mkdir managedAndroidDir: %v", err)
	}
	rec, sess = spawn(map[string]any{"cwd": managedAndroidDir})
	if rec.Code != http.StatusOK || sess == nil {
		t.Fatalf("spawn with cwd only failed: code=%d body=%s", rec.Code, rec.Body.String())
	}
	if sess.Cwd != managedAndroidDir {
		t.Fatalf("sess.Cwd = %q, want %q", sess.Cwd, managedAndroidDir)
	}
	if sess.NodePath != "Modemobile/NGL/ngl-android" {
		t.Fatalf("sess.NodePath = %q, want Modemobile/NGL/ngl-android", sess.NodePath)
	}
	if sess.WorkspaceID != ws.ID || sess.ProjectID != proj.ID || sess.SubprojectID != sub.ID {
		t.Fatalf("expected all 3 IDs populated, got ws=%q prj=%q sub=%q", sess.WorkspaceID, sess.ProjectID, sess.SubprojectID)
	}
	if sess.AccountID != "claude-code:work" {
		t.Fatalf("sess.AccountID = %q, want claude-code:work", sess.AccountID)
	}

	// 3. Explicit cwd + non-existent project_id returns 404.
	rec, _ = spawn(map[string]any{
		"cwd":        customWorktree,
		"project_id": "prj_nonexistent",
	})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for missing project_id with explicit cwd, got %d (%s)", rec.Code, rec.Body.String())
	}

	// 4. Explicit cwd + mismatched workspace_id/project_id returns 400.
	rec, _ = spawn(map[string]any{
		"cwd":          customWorktree,
		"workspace_id": wsOther.ID,
		"project_id":   proj.ID,
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for mismatched workspace_id/project_id with explicit cwd, got %d (%s)", rec.Code, rec.Body.String())
	}

	// 5. Explicit cwd + legacy partial node_path under existing workspace preserves deeper legacy segments.
	legacyDir := filepath.Join(t.TempDir(), "legacy-tree-proj")
	if err := os.MkdirAll(legacyDir, 0755); err != nil {
		t.Fatalf("mkdir legacyDir: %v", err)
	}
	rec, sess = spawn(map[string]any{
		"cwd":       legacyDir,
		"node_path": "Modemobile/legacy-tree-proj",
	})
	if rec.Code != http.StatusOK || sess == nil {
		t.Fatalf("spawn with legacy node_path failed: code=%d body=%s", rec.Code, rec.Body.String())
	}
	if sess.WorkspaceID != ws.ID || sess.ProjectID != "" || sess.SubprojectID != "" {
		t.Fatalf("unexpected IDs for legacy partial node_path: ws=%q prj=%q sub=%q", sess.WorkspaceID, sess.ProjectID, sess.SubprojectID)
	}
	if sess.NodePath != "Modemobile/legacy-tree-proj" {
		t.Fatalf("legacy node_path was clobbered: got %q, want Modemobile/legacy-tree-proj", sess.NodePath)
	}

	// 6. Managed spawn with project_id + non-matching node_path + empty cwd/account_id resolves workspace default account.
	rec, sess = spawn(map[string]any{
		"project_id": proj.ID,
		"node_path":  "UnmatchedWorkspace/legacy-proj",
	})
	if rec.Code != http.StatusOK || sess == nil {
		t.Fatalf("managed spawn with project_id + non-matching node_path failed: code=%d body=%s", rec.Code, rec.Body.String())
	}
	if sess.Cwd != filepath.Join(wsRoot, "Modemobile", "NGL") {
		t.Fatalf("sess.Cwd = %q, want %q", sess.Cwd, filepath.Join(wsRoot, "Modemobile", "NGL"))
	}
	if sess.WorkspaceID != ws.ID || sess.ProjectID != proj.ID || sess.NodePath != "Modemobile/NGL" {
		t.Fatalf("unexpected hierarchy metadata: %+v", sess)
	}
	if sess.AccountID != "claude-code:work" {
		t.Fatalf("sess.AccountID = %q, want claude-code:work", sess.AccountID)
	}
}

func TestResolveSessionNodePath_DeepestAndRightmostPreference(t *testing.T) {
	t.Run("tree_nodes fallback prefers rightmost deepest leaf over root", func(t *testing.T) {
		db, err := InitDB(filepath.Join(t.TempDir(), "node_path_fallback.db"))
		if err != nil {
			t.Fatalf("InitDB: %v", err)
		}
		defer db.Close()

		srv := NewServer(db)
		// Alphabetically "Modemobile" precedes "Modemobile/NGL/ngl-android".
		_ = db.SaveNode(&TreeNode{Path: "Modemobile", ProjectDir: ""})
		_ = db.SaveNode(&TreeNode{Path: "Modemobile/NGL/ngl-android", ProjectDir: "/stale/linux/Modemobile/NGL/ngl-android"})

		gotLeaf := srv.resolveSessionNodePath("/Users/dev4u/Work/Modemobile/NGL/ngl-android")
		if gotLeaf != "Modemobile/NGL/ngl-android" {
			t.Fatalf("resolveSessionNodePath leaf = %q, want Modemobile/NGL/ngl-android", gotLeaf)
		}

		gotSub := srv.resolveSessionNodePath("/Users/dev4u/Work/Modemobile/NGL/ngl-android/app/src")
		if gotSub != "Modemobile/NGL/ngl-android" {
			t.Fatalf("resolveSessionNodePath subdir = %q, want Modemobile/NGL/ngl-android", gotSub)
		}
	})

	t.Run("group-prefix fallback prefers rightmost deepest prefix", func(t *testing.T) {
		db, err := InitDB(filepath.Join(t.TempDir(), "node_path_prefix.db"))
		if err != nil {
			t.Fatalf("InitDB: %v", err)
		}
		defer db.Close()

		srv := NewServer(db)
		_ = db.SaveNode(&TreeNode{Path: "Modemobile/Due-Dilligence", ProjectDir: ""})
		_ = db.SaveNode(&TreeNode{Path: "Modemobile/Platform/ngl-ios", ProjectDir: ""})

		got := srv.resolveSessionNodePath("/home/dev4u/Work/modemobile/platform/new-service")
		if got != "Modemobile/Platform" {
			t.Fatalf("resolveSessionNodePath prefix = %q, want Modemobile/Platform", got)
		}
	})

	t.Run("managed monorepo subpath resolves deepest subproject under workspacesRoot", func(t *testing.T) {
		db, err := InitDB(filepath.Join(t.TempDir(), "node_path_monorepo.db"))
		if err != nil {
			t.Fatalf("InitDB: %v", err)
		}
		defer db.Close()

		srv := NewServer(db)
		wsRoot := filepath.Join(t.TempDir(), "workspaces-root")
		_ = db.SetSetting("workspaces_root", wsRoot)

		ws := &Workspace{Name: "Modemobile"}
		_ = db.CreateWorkspace(ws)
		proj := &Project{WorkspaceID: ws.ID, Name: "ngl-mono"}
		_ = db.CreateProject(proj)
		sub := &Subproject{ProjectID: proj.ID, Name: "ios", Subpath: "apps/ios"}
		_ = db.CreateSubproject(sub)

		iosSources := filepath.Join(wsRoot, "Modemobile", "ngl-mono", "apps", "ios", "Sources")
		webDir := filepath.Join(wsRoot, "Modemobile", "ngl-mono", "apps", "web")
		_ = os.MkdirAll(iosSources, 0755)
		_ = os.MkdirAll(webDir, 0755)

		if got := srv.resolveSessionNodePath(iosSources); got != "Modemobile/ngl-mono/ios" {
			t.Fatalf("monorepo subpath = %q, want Modemobile/ngl-mono/ios", got)
		}
		if got := srv.resolveSessionNodePath(webDir); got != "Modemobile/ngl-mono" {
			t.Fatalf("monorepo sibling dir = %q, want Modemobile/ngl-mono", got)
		}
	})
}
