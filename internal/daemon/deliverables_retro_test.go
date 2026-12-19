package daemon

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestDeliverables_DBMigrationAndUpdateTaskPreservation(t *testing.T) {
	dbFile := filepath.Join(t.TempDir(), "migration_preservation.db")
	db, err := InitDB(dbFile)
	if err != nil {
		t.Fatalf("InitDB failed: %v", err)
	}
	defer db.Close()

	task := &Task{
		ID:          "task_mig_1",
		Title:       "Test Migration Task",
		GroupName:   "Eng",
		ProjectName: "Ackbar",
		Status:      "IN_PROGRESS",
		Deliverables: []TaskDeliverable{
			{
				ID:        "del_plan_1",
				TaskID:    "task_mig_1",
				Kind:      "plan",
				Title:     "Architecture Plan",
				Host:      "macbook",
				ContentMD: "# Full Architecture Markdown Content",
			},
			{
				ID:           "del_retro_1",
				TaskID:       "task_mig_1",
				Kind:         "retro",
				Title:        "Retrospective",
				Host:         "macbook",
				ContentMD:    "# Full Retro Content",
				MetadataJSON: `{"tier":"T0","raw_tokens":12345}`,
			},
		},
	}
	if err := db.CreateTask(task); err != nil {
		t.Fatalf("CreateTask failed: %v", err)
	}

	taskUpdate := &Task{
		ID:          task.ID,
		Title:       "Updated Title",
		GroupName:   task.GroupName,
		ProjectName: task.ProjectName,
		Status:      "REVIEW",
		Substatus:   "in_review",
		Deliverables: []TaskDeliverable{
			{
				ID:           "del_retro_1",
				TaskID:       task.ID,
				Kind:         "retro",
				Title:        "Retrospective",
				Host:         "macbook",
				ContentMD:    "",
				MetadataJSON: "",
			},
		},
	}
	if err := db.UpdateTask(taskUpdate); err != nil {
		t.Fatalf("UpdateTask failed: %v", err)
	}

	delsMap, err := db.getDeliverablesForTasks([]string{task.ID})
	if err != nil {
		t.Fatalf("getDeliverablesForTasks failed: %v", err)
	}
	dels := delsMap[task.ID]
	if len(dels) != 2 {
		t.Fatalf("Expected both deliverables preserved, got %d", len(dels))
	}

	var planDel, retroDel *TaskDeliverable
	for i := range dels {
		if dels[i].ID == "del_plan_1" {
			planDel = &dels[i]
		}
		if dels[i].ID == "del_retro_1" {
			retroDel = &dels[i]
		}
	}
	if planDel == nil || planDel.ContentMD != "# Full Architecture Markdown Content" {
		t.Errorf("Plan deliverable omitted from update was corrupted: %+v", planDel)
	}
	if retroDel == nil || retroDel.ContentMD != "# Full Retro Content" {
		t.Errorf("Retro deliverable content_md wiped: %+v", retroDel)
	}
	if retroDel == nil || !strings.Contains(retroDel.MetadataJSON, "12345") {
		t.Errorf("Retro deliverable metadata_json wiped: %+v", retroDel)
	}

	if err := db.DeleteTask(task.ID); err != nil {
		t.Fatalf("DeleteTask failed: %v", err)
	}

	afterDeleteMap, err := db.getDeliverablesForTasks([]string{task.ID})
	if err != nil {
		t.Fatalf("getDeliverablesForTasks after delete failed: %v", err)
	}
	if len(afterDeleteMap[task.ID]) != 0 {
		t.Errorf("Expected 0 active deliverables after task deletion, got %d", len(afterDeleteMap[task.ID]))
	}

	var delAt sql.NullTime
	var cMD string
	err = db.db.QueryRow("SELECT deleted_at, content_md FROM task_deliverables WHERE id = 'del_retro_1'").Scan(&delAt, &cMD)
	if err != nil || !delAt.Valid || cMD != "" {
		t.Errorf("Expected soft-deleted tombstone with empty content_md, got delAt=%v, content=%q, err=%v", delAt, cMD, err)
	}
}

func TestDeliverables_AutoIngestAndMetricsExtraction(t *testing.T) {
	tempHome := t.TempDir()
	dbFile := filepath.Join(tempHome, "autoingest.db")
	db, err := InitDB(dbFile)
	if err != nil {
		t.Fatalf("InitDB failed: %v", err)
	}
	defer db.Close()

	srv := &Server{db: db, homeDir: tempHome}

	task := &Task{
		ID:          "task_auto_1",
		Title:       "Auto Ingest Task",
		GroupName:   "Eng",
		ProjectName: "Ackbar",
		Status:      "IN_PROGRESS",
	}
	if err := db.CreateTask(task); err != nil {
		t.Fatalf("CreateTask failed: %v", err)
	}

	runsDir := filepath.Join(tempHome, ".claude", "dev-workflow-runs")
	if err := os.MkdirAll(runsDir, 0755); err != nil {
		t.Fatalf("MkdirAll failed: %v", err)
	}

	jsonContent := `{
		"ticket": "task_auto_1",
		"repo": "ackbar",
		"branch": "feat/auto-test",
		"worktree": "/path/to/worktree",
		"node": "done",
		"started": "2026-11-14T00:00:00Z",
		"updated": "2026-11-14T01:30:00Z",
		"lite": false,
		"impl_attempts": 2,
		"plan_revisions": 1,
		"review_budget_left": 2,
		"review_rounds": 1,
		"tier": "T0",
		"notes": ["Note step 1", "Note step 2"],
		"interventions": [{"rule_could_decide": true, "reason": "auth decision"}],
		"human_interventions": [{"rule_could_decide": false, "reason": "creative review"}],
		"implementer_agent": "claude-subagent-1"
	}`
	jsonPath := filepath.Join(runsDir, "test-slug-1.json")
	if err := os.WriteFile(jsonPath, []byte(jsonContent), 0644); err != nil {
		t.Fatalf("WriteFile json failed: %v", err)
	}

	retroContent := `# Retro — task_auto_1 (ackbar, feat/auto-test) — 2026-11-14

1. **Gate 1** — clean verification pass without manual diff edits.
2. **Budgets spent** — impl_attempts 2, plan_revisions 1, re-reviews 1, review_rounds 1.
3. **Review noise** — 0 findings dropped at triage across 3 reviewers.
4. **Verification** — tier T0 verified cleanly on local harness.
5. **Manifest improvements** — none.
6. **Token usage** — cache hit rate: 98.2%.
- **Peak context: 145k tokens.** Cache writes are 25% of weighted cost.
- **weighted total 2.4M (14.2M tokens)**
- Subagents at 45.0%
`
	retroPath := filepath.Join(runsDir, "test-slug-1.retro.md")
	if err := os.WriteFile(retroPath, []byte(retroContent), 0644); err != nil {
		t.Fatalf("WriteFile retro failed: %v", err)
	}

	reqPayload := TaskDeliverablePayload{
		TaskID:   task.ID,
		Type:     "retro",
		FilePath: retroPath,
	}
	b, _ := json.Marshal(reqPayload)
	req := httptest.NewRequest(http.MethodPost, "/v1/tasks/deliverable", bytes.NewReader(b))
	rec := httptest.NewRecorder()
	srv.handleTaskDeliverable(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("handleTaskDeliverable returned %d: %s", rec.Code, rec.Body.String())
	}

	var createdDel TaskDeliverable
	if err := json.Unmarshal(rec.Body.Bytes(), &createdDel); err != nil {
		t.Fatalf("Unmarshal response failed: %v", err)
	}
	if createdDel.ContentMD != retroContent {
		t.Errorf("Expected content_md auto-read, got %q", createdDel.ContentMD)
	}
	if createdDel.Metrics == nil {
		t.Fatalf("Expected metrics extracted, got nil")
	}
	m := createdDel.Metrics
	if m.RunSlug != "test-slug-1" {
		t.Errorf("Expected RunSlug test-slug-1, got %q", m.RunSlug)
	}
	if m.ImplAttempts != 2 || m.PlanRevisions != 1 {
		t.Errorf("Budget metrics mismatch: %+v", m)
	}
	if m.InterventionsCount != 2 || m.PreventableInterventionsCount != 1 {
		t.Errorf("Interventions mismatch: count=%d, preventable=%d", m.InterventionsCount, m.PreventableInterventionsCount)
	}
	if m.CacheHitPct != 98.2 {
		t.Errorf("Expected cache hit 98.2, got %f", m.CacheHitPct)
	}
	if len(m.Headlines) < 5 {
		t.Errorf("Expected at least 5 headlines, got %d", len(m.Headlines))
	}

	reReq := httptest.NewRequest(http.MethodPost, "/v1/tasks/deliverable", bytes.NewReader(b))
	reRec := httptest.NewRecorder()
	srv.handleTaskDeliverable(reRec, reReq)
	if reRec.Code != http.StatusCreated {
		t.Fatalf("Re-attach returned %d: %s", reRec.Code, reRec.Body.String())
	}
	var reDel TaskDeliverable
	_ = json.Unmarshal(reRec.Body.Bytes(), &reDel)
	if reDel.ID != createdDel.ID {
		t.Errorf("Expected idempotent deliverable ID %s, got %s", createdDel.ID, reDel.ID)
	}
	if !reDel.UpdatedAt.Equal(createdDel.UpdatedAt) {
		t.Errorf("Expected unchanged UpdatedAt on idempotent re-attach, was %v now %v", createdDel.UpdatedAt, reDel.UpdatedAt)
	}
}

func TestDeliverables_PathConfinementSecurity(t *testing.T) {
	tempHome := t.TempDir()
	tempWorktree := filepath.Join(tempHome, "worktree")
	_ = os.MkdirAll(tempWorktree, 0755)

	dbFile := filepath.Join(tempHome, "security.db")
	db, err := InitDB(dbFile)
	if err != nil {
		t.Fatalf("InitDB failed: %v", err)
	}
	defer db.Close()

	srv := &Server{db: db, homeDir: tempHome}

	task := &Task{
		ID:           "task_sec_1",
		Title:        "Security Task",
		GroupName:    "Eng",
		ProjectName:  "Ackbar",
		Status:       "IN_PROGRESS",
		WorktreePath: tempWorktree,
	}
	if err := db.CreateTask(task); err != nil {
		t.Fatalf("CreateTask failed: %v", err)
	}

	testCases := []struct {
		name       string
		setupPath  func() string
		targetPath string
		expectCode int
	}{
		{
			name:       "Rejects /etc/passwd",
			targetPath: "/etc/passwd",
			expectCode: http.StatusForbidden,
		},
		{
			name:       "Rejects /etc/hosts",
			targetPath: "/etc/hosts",
			expectCode: http.StatusForbidden,
		},
		{
			name:       "Rejects /etc/nonexistent",
			targetPath: "/etc/nonexistent",
			expectCode: http.StatusForbidden,
		},
		{
			name: "Rejects ~/.ssh/id_rsa",
			setupPath: func() string {
				sshDir := filepath.Join(tempHome, ".ssh")
				_ = os.MkdirAll(sshDir, 0700)
				f := filepath.Join(sshDir, "id_rsa")
				_ = os.WriteFile(f, []byte("fake-key"), 0600)
				return f
			},
			expectCode: http.StatusForbidden,
		},
		{
			name: "Rejects worktree .env",
			setupPath: func() string {
				f := filepath.Join(tempWorktree, ".env")
				_ = os.WriteFile(f, []byte("SECRET=1"), 0644)
				return f
			},
			expectCode: http.StatusForbidden,
		},
		{
			name: "Rejects symlink escape to /etc/hosts",
			setupPath: func() string {
				link := filepath.Join(tempWorktree, "escape.retro.md")
				_ = os.Symlink("/etc/hosts", link)
				return link
			},
			expectCode: http.StatusForbidden,
		},
		{
			name: "Rejects oversized file > 2MB",
			setupPath: func() string {
				f := filepath.Join(tempWorktree, "large.retro.md")
				largeData := make([]byte, 2*1024*1024+10)
				_ = os.WriteFile(f, largeData, 0644)
				return f
			},
			expectCode: http.StatusRequestEntityTooLarge,
		},
		{
			name: "Allows ~/.claude/dev-workflow-runs file",
			setupPath: func() string {
				dir := filepath.Join(tempHome, ".claude", "dev-workflow-runs")
				_ = os.MkdirAll(dir, 0755)
				f := filepath.Join(dir, "allowed.retro.md")
				_ = os.WriteFile(f, []byte("# Valid retro markdown"), 0644)
				return f
			},
			expectCode: http.StatusCreated,
		},
		{
			name: "Allows worktree file",
			setupPath: func() string {
				f := filepath.Join(tempWorktree, "allowed_in_worktree.retro.md")
				_ = os.WriteFile(f, []byte("# Valid worktree retro"), 0644)
				return f
			},
			expectCode: http.StatusCreated,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			path := tc.targetPath
			if tc.setupPath != nil {
				path = tc.setupPath()
			}
			p := TaskDeliverablePayload{
				TaskID:   task.ID,
				Type:     "retro",
				FilePath: path,
			}
			body, _ := json.Marshal(p)
			req := httptest.NewRequest(http.MethodPost, "/v1/tasks/deliverable", bytes.NewReader(body))
			rec := httptest.NewRecorder()
			srv.handleTaskDeliverable(rec, req)

			if rec.Code != tc.expectCode {
				t.Errorf("Path %s: expected status %d, got %d: %s", path, tc.expectCode, rec.Code, rec.Body.String())
			}
		})
	}
}

func TestDeliverables_TaskDoneAndWorkflowWatcherBackfill(t *testing.T) {
	tempHome := t.TempDir()
	dbFile := filepath.Join(tempHome, "watcher.db")
	db, err := InitDB(dbFile)
	if err != nil {
		t.Fatalf("InitDB failed: %v", err)
	}
	defer db.Close()

	srv := &Server{db: db, homeDir: tempHome}

	runsDir := filepath.Join(tempHome, ".claude", "dev-workflow-runs")
	_ = os.MkdirAll(runsDir, 0755)

	jsonPath := filepath.Join(runsDir, "done-task-run.json")
	jsonContent := `{
		"ticket": "task_done_test_1",
		"repo": "ackbar",
		"branch": "feat/done-test",
		"node": "done",
		"started": "2026-11-14T00:00:00Z",
		"impl_attempts": 1,
		"tier": "T0"
	}`
	_ = os.WriteFile(jsonPath, []byte(jsonContent), 0644)

	retroPath := filepath.Join(runsDir, "done-task-run.retro.md")
	retroContent := `# Retro — task_done_test_1 (ackbar, feat/done-test) — 2026-11-14

1. **Human touchpoints** — none.
2. **Budgets spent** — impl_attempts 1, plan_revisions 0, re-reviews 0.
3. **Token usage** — unavailable on this runtime.
`
	_ = os.WriteFile(retroPath, []byte(retroContent), 0644)

	task := &Task{
		ID:          "task_done_test_1",
		Title:       "Task Ready For Done",
		GroupName:   "Eng",
		ProjectName: "Ackbar",
		Status:      "DONE",
		Branch:      "feat/done-test",
	}
	if err := db.CreateTask(task); err != nil {
		t.Fatalf("CreateTask failed: %v", err)
	}

	if err := srv.IngestDevWorkflowRuns(); err != nil {
		t.Fatalf("IngestDevWorkflowRuns failed: %v", err)
	}

	fetchedTask, err := db.GetTaskByID(task.ID)
	if err != nil || fetchedTask == nil {
		t.Fatalf("GetTaskByID failed: %v", err)
	}
	if fetchedTask.Status != "DONE" {
		t.Errorf("Expected status to remain DONE, got %s", fetchedTask.Status)
	}
	if len(fetchedTask.Deliverables) != 1 {
		t.Fatalf("Expected 1 retro deliverable backfilled onto DONE task, got %d", len(fetchedTask.Deliverables))
	}
	del := fetchedTask.Deliverables[0]
	if del.ContentMD != retroContent {
		t.Errorf("Expected exact retro content, got %q", del.ContentMD)
	}
	if del.Metrics == nil || del.Metrics.RunSlug != "done-task-run" {
		t.Errorf("Expected Metrics with RunSlug done-task-run, got %+v", del.Metrics)
	}

	for _, ref := range fetchedTask.ExternalRefs {
		if strings.EqualFold(ref.Tracker, "jira") && strings.HasPrefix(ref.RefKey, "TASK_") {
			t.Errorf("Found forbidden bogus Jira external ref for internal task: %+v", ref)
		}
	}

	updTimeBefore := del.UpdatedAt
	if err := srv.IngestDevWorkflowRuns(); err != nil {
		t.Fatalf("Second IngestDevWorkflowRuns failed: %v", err)
	}
	fetchedAgain, _ := db.GetTaskByID(task.ID)
	if len(fetchedAgain.Deliverables) != 1 {
		t.Errorf("Expected exactly 1 deliverable after second run, got %d", len(fetchedAgain.Deliverables))
	}
	if !fetchedAgain.Deliverables[0].UpdatedAt.Equal(updTimeBefore) {
		t.Errorf("Expected zero churn on repeated watcher run: before %v, after %v", updTimeBefore, fetchedAgain.Deliverables[0].UpdatedAt)
	}
}

func TestDeliverables_ThreeWayLWWMeshSync(t *testing.T) {
	token := "test-token-mesh-retro"
	macbook := setupPeer(t, "macbook", "MacBook Pro", token)
	defer macbook.ts.Close()
	defer macbook.db.Close()

	macmini := setupPeer(t, "macmini", "Mac Mini", token)
	defer macmini.ts.Close()
	defer macmini.db.Close()

	legion := setupPeer(t, "legion", "Lenovo Legion", token)
	defer legion.ts.Close()
	defer legion.db.Close()

	connectPeers(t, macbook, macmini, legion)
	ctx := context.Background()

	taskPayload := []byte(`{"title":"Retro Mesh Feature","project_name":"Ackbar","status":"in_progress"}`)
	resp := makeRequest(t, http.MethodPost, macbook.ts.URL+"/v1/tasks", token, taskPayload)
	var createdTask Task
	_ = json.NewDecoder(resp.Body).Decode(&createdTask)
	_ = resp.Body.Close()

	waitForCondition(t, 5*time.Second, func() bool {
		syncAllPeers(ctx, macbook, macmini, legion)
		tMini, _ := macmini.db.GetTaskByID(createdTask.ID)
		tLegion, _ := legion.db.GetTaskByID(createdTask.ID)
		return tMini != nil && tLegion != nil
	})

	retroContent := `# Retro — ` + createdTask.ID + ` (ackbar, feat/mesh) — 2026-11-14

1. **Headlines** — Mesh sync verified across 3 nodes.
`
	delPayload := []byte(fmt.Sprintf(`{
		"task_id": "%s",
		"type": "retro",
		"file_path": "/home/dev4u/.claude/dev-workflow-runs/mesh-run.retro.md",
		"content_md": %q
	}`, createdTask.ID, retroContent))

	respDel := makeRequest(t, http.MethodPost, legion.ts.URL+"/v1/tasks/deliverable", token, delPayload)
	var legionDel TaskDeliverable
	_ = json.NewDecoder(respDel.Body).Decode(&legionDel)
	_ = respDel.Body.Close()

	waitForCondition(t, 5*time.Second, func() bool {
		syncAllPeers(ctx, macbook, macmini, legion)
		tMini, _ := macmini.db.GetTaskByID(createdTask.ID)
		tMac, _ := macbook.db.GetTaskByID(createdTask.ID)
		return tMini != nil && len(tMini.Deliverables) == 1 &&
			tMac != nil && len(tMac.Deliverables) == 1 &&
			tMini.Deliverables[0].ID == legionDel.ID &&
			tMac.Deliverables[0].ID == legionDel.ID &&
			tMini.Deliverables[0].ContentMD == retroContent
	})

	metaTouch := []byte(fmt.Sprintf(`{
		"task_id": "%s",
		"type": "retro",
		"file_path": "/Users/dev4u/.claude/dev-workflow-runs/mesh-run.retro.md",
		"content_md": ""
	}`, createdTask.ID))
	respTouch := makeRequest(t, http.MethodPost, macbook.ts.URL+"/v1/tasks/deliverable", token, metaTouch)
	_ = respTouch.Body.Close()

	waitForCondition(t, 5*time.Second, func() bool {
		syncAllPeers(ctx, macbook, macmini, legion)
		tMac, _ := macbook.db.GetTaskByID(createdTask.ID)
		return tMac != nil && len(tMac.Deliverables) == 1 && tMac.Deliverables[0].ContentMD == retroContent
	})

	delTombstone := TaskDeliverable{
		ID:        legionDel.ID,
		TaskID:    createdTask.ID,
		UpdatedAt: time.Now().UTC().Add(1 * time.Second),
	}
	nowDel := delTombstone.UpdatedAt
	delTombstone.DeletedAt = &nowDel
	legion.srv.pushSyncPayload(&SyncStatePayload{Deliverables: []TaskDeliverable{delTombstone}})

	waitForCondition(t, 5*time.Second, func() bool {
		syncAllPeers(ctx, macbook, macmini, legion)
		tMini, _ := macmini.db.GetTaskByID(createdTask.ID)
		tMac, _ := macbook.db.GetTaskByID(createdTask.ID)
		tLegion, _ := legion.db.GetTaskByID(createdTask.ID)
		return len(tMini.Deliverables) == 0 && len(tMac.Deliverables) == 0 && len(tLegion.Deliverables) == 0
	})
}

func TestDeliverables_ListRetrosFiltering(t *testing.T) {
	tempHome := t.TempDir()
	dbFile := filepath.Join(tempHome, "filter_retros.db")
	db, err := InitDB(dbFile)
	if err != nil {
		t.Fatalf("InitDB failed: %v", err)
	}
	defer db.Close()

	srv := &Server{db: db, homeDir: tempHome}

	task1 := &Task{ID: "t_flt_1", Title: "Task 1", GroupName: "Eng", ProjectName: "RepoAlpha", Status: "DONE"}
	task2 := &Task{ID: "t_flt_2", Title: "Task 2", GroupName: "Design", ProjectName: "RepoBeta", Status: "DONE"}
	_ = db.CreateTask(task1)
	_ = db.CreateTask(task2)

	d1Time := time.Date(2026, 11, 10, 10, 0, 0, 0, time.UTC)
	d2Time := time.Date(2026, 11, 12, 10, 0, 0, 0, time.UTC)

	del1 := TaskDeliverable{
		ID:           "del_flt_1",
		TaskID:       task1.ID,
		Kind:         "retro",
		Title:        "Alpha Retro",
		Host:         "legion",
		ContentMD:    "# Secret markdown 1",
		MetadataJSON: `{"repo":"RepoAlpha","agent":"claude-3","tier":"T0","completed_at":"2026-11-10T10:00:00Z"}`,
		CreatedAt:    d1Time,
		UpdatedAt:    d1Time,
	}
	del2 := TaskDeliverable{
		ID:           "del_flt_2",
		TaskID:       task2.ID,
		Kind:         "retro",
		Title:        "Beta Retro",
		Host:         "macbook",
		ContentMD:    "# Secret markdown 2",
		MetadataJSON: `{"repo":"RepoBeta","agent":"codex-1","tier":"T1","completed_at":"2026-11-12T10:00:00Z"}`,
		CreatedAt:    d2Time,
		UpdatedAt:    d2Time,
	}
	_, _ = db.UpsertTaskDeliverableLWW(&del1, false)
	_, _ = db.UpsertTaskDeliverableLWW(&del2, false)

	reqBad := httptest.NewRequest(http.MethodGet, "/v1/retros?since=not-a-date", nil)
	recBad := httptest.NewRecorder()
	srv.handleListRetros(recBad, reqBad)
	if recBad.Code != http.StatusBadRequest {
		t.Errorf("Expected 400 for bad date, got %d", recBad.Code)
	}

	reqAll := httptest.NewRequest(http.MethodGet, "/v1/retros", nil)
	recAll := httptest.NewRecorder()
	srv.handleListRetros(recAll, reqAll)
	if recAll.Code != http.StatusOK {
		t.Fatalf("GET /v1/retros failed: %d", recAll.Code)
	}
	var resAll struct {
		Retros []RetroSummary `json:"retros"`
		Count  int            `json:"count"`
	}
	_ = json.Unmarshal(recAll.Body.Bytes(), &resAll)
	if resAll.Count != 2 {
		t.Fatalf("Expected 2 retros, got %d", resAll.Count)
	}
	if strings.Contains(recAll.Body.String(), "Secret markdown") {
		t.Errorf("GET /v1/retros response leaked content_md!")
	}

	reqSince := httptest.NewRequest(http.MethodGet, "/v1/retros?since=2026-11-11", nil)
	recSince := httptest.NewRecorder()
	srv.handleListRetros(recSince, reqSince)
	var resSince struct {
		Retros []RetroSummary `json:"retros"`
		Count  int            `json:"count"`
	}
	_ = json.Unmarshal(recSince.Body.Bytes(), &resSince)
	if resSince.Count != 1 || resSince.Retros[0].ID != "del_flt_2" {
		t.Errorf("Expected only del_flt_2 after 2026-11-11, got %+v", resSince)
	}

	reqRepo := httptest.NewRequest(http.MethodGet, "/v1/retros?repo=repoalpha", nil)
	recRepo := httptest.NewRecorder()
	srv.handleListRetros(recRepo, reqRepo)
	var resRepo struct {
		Retros []RetroSummary `json:"retros"`
		Count  int            `json:"count"`
	}
	_ = json.Unmarshal(recRepo.Body.Bytes(), &resRepo)
	if resRepo.Count != 1 || resRepo.Retros[0].ID != "del_flt_1" {
		t.Errorf("Expected only del_flt_1 for repo RepoAlpha, got %+v", resRepo)
	}
}

func TestDeliverables_GetDeliverableAndPagination(t *testing.T) {
	tempHome := t.TempDir()
	dbFile := filepath.Join(tempHome, "page_del.db")
	db, err := InitDB(dbFile)
	if err != nil {
		t.Fatalf("InitDB failed: %v", err)
	}
	defer db.Close()

	srv := &Server{db: db, homeDir: tempHome}

	task := &Task{ID: "t_page_1", Title: "Pagination Task", GroupName: "Eng", ProjectName: "Ackbar", Status: "DONE"}
	_ = db.CreateTask(task)

	fullContent := "🚀 UTF-8 Test: café, naïve, ñ, 日本語! " + strings.Repeat("Lorem ipsum dolor sit amet. ", 50)
	del := TaskDeliverable{
		ID:        "del_page_utf8",
		TaskID:    task.ID,
		Kind:      "retro",
		Title:     "UTF-8 Retro",
		Host:      "legion",
		ContentMD: fullContent,
	}
	_, _ = db.UpsertTaskDeliverableLWW(&del, false)

	reqLegacy := httptest.NewRequest(http.MethodGet, "/v1/tasks/deliverable?id="+del.ID, nil)
	recLegacy := httptest.NewRecorder()
	srv.handleTaskDeliverable(recLegacy, reqLegacy)
	if recLegacy.Code != http.StatusOK {
		t.Fatalf("Legacy deliverable lookup failed: %d", recLegacy.Code)
	}
	var legacyDel TaskDeliverable
	_ = json.Unmarshal(recLegacy.Body.Bytes(), &legacyDel)
	if legacyDel.ContentMD != fullContent {
		t.Errorf("Legacy lookup failed to return full content_md")
	}

	pageSize := 30
	offset := 0
	var reconstructed strings.Builder

	for {
		url := fmt.Sprintf("/v1/deliverables/%s?max_chars=%d&char_offset=%d", del.ID, pageSize, offset)
		reqPage := httptest.NewRequest(http.MethodGet, url, nil)
		recPage := httptest.NewRecorder()
		srv.handleDeliverables(recPage, reqPage)
		if recPage.Code != http.StatusOK {
			t.Fatalf("handleDeliverables returned %d: %s", recPage.Code, recPage.Body.String())
		}
		var pageResp DeliverablePageResponse
		if err := json.Unmarshal(recPage.Body.Bytes(), &pageResp); err != nil {
			t.Fatalf("Unmarshal page response failed: %v", err)
		}
		reconstructed.WriteString(pageResp.ContentMD)
		if !pageResp.Truncated {
			break
		}
		offset = pageResp.NextCharOffset
	}

	if reconstructed.String() != fullContent {
		t.Errorf("Reconstructed UTF-8 string did not match original! Length orig=%d, recon=%d", len(fullContent), len(reconstructed.String()))
	}

	reqByTask := httptest.NewRequest(http.MethodGet, "/v1/deliverables?task_id="+task.ID+"&type=retro", nil)
	recByTask := httptest.NewRecorder()
	srv.handleDeliverables(recByTask, reqByTask)
	if recByTask.Code != http.StatusOK {
		t.Fatalf("Lookup by task_id and type failed: %d: %s", recByTask.Code, recByTask.Body.String())
	}
	var byTaskResp DeliverablePageResponse
	_ = json.Unmarshal(recByTask.Body.Bytes(), &byTaskResp)
	if byTaskResp.ID != del.ID {
		t.Errorf("Expected ID %s from task_id lookup, got %s", del.ID, byTaskResp.ID)
	}
}

func TestDeliverables_SecurityConfinementHardening(t *testing.T) {
	tempHome := t.TempDir()
	dbFile := filepath.Join(tempHome, "sec_hard.db")
	db, err := InitDB(dbFile)
	if err != nil {
		t.Fatalf("InitDB failed: %v", err)
	}
	defer db.Close()

	srv := &Server{db: db, homeDir: tempHome}

	taskRoot := &Task{ID: "task_root", WorktreePath: "/"}
	rootsRoot := srv.getAllowedDeliverableRoots(taskRoot)
	for _, r := range rootsRoot {
		if r == "/" || r == "/Users" || r == "/home" {
			t.Errorf("getAllowedDeliverableRoots leaked root system dir: %s", r)
		}
	}

	taskHome := &Task{ID: "task_home", WorktreePath: tempHome}
	rootsHome := srv.getAllowedDeliverableRoots(taskHome)
	for _, r := range rootsHome {
		if r == filepath.Clean(tempHome) {
			t.Errorf("getAllowedDeliverableRoots allowed naked HOME directory: %s", r)
		}
	}

	claudeCreds := filepath.Join(tempHome, ".claude", ".credentials.json")
	_ = os.MkdirAll(filepath.Dir(claudeCreds), 0755)
	_ = os.WriteFile(claudeCreds, []byte(`{"token":"secret"}`), 0600)
	if !isSensitivePath(claudeCreds, tempHome) {
		t.Errorf("Expected isSensitivePath true for ~/.claude/.credentials.json")
	}
	if _, err := srv.confineAndReadDeliverableFile(taskHome, claudeCreds); !errors.Is(err, ErrPathNotConfined) {
		t.Errorf("Expected ErrPathNotConfined for claude credentials, got %v", err)
	}

	ghHosts := filepath.Join(tempHome, ".config", "gh", "hosts.yml")
	_ = os.MkdirAll(filepath.Dir(ghHosts), 0755)
	_ = os.WriteFile(ghHosts, []byte(`github.com: oauth_token: sec`), 0600)
	if !isSensitivePath(ghHosts, tempHome) {
		t.Errorf("Expected isSensitivePath true for ~/.config/gh/hosts.yml")
	}
	if _, err := srv.confineAndReadDeliverableFile(taskHome, ghHosts); !errors.Is(err, ErrPathNotConfined) {
		t.Errorf("Expected ErrPathNotConfined for gh config hosts.yml, got %v", err)
	}
}

func TestDeliverables_ExistenceOracleAndHostIsolation(t *testing.T) {
	tempHome := t.TempDir()
	tempWorktree := filepath.Join(tempHome, "worktree")
	_ = os.MkdirAll(tempWorktree, 0755)

	dbFile := filepath.Join(tempHome, "oracle.db")
	db, err := InitDB(dbFile)
	if err != nil {
		t.Fatalf("InitDB failed: %v", err)
	}
	defer db.Close()

	srv := &Server{db: db, homeDir: tempHome}

	task := &Task{ID: "task_oracle", WorktreePath: tempWorktree, Title: "Oracle Test"}
	if err := db.CreateTask(task); err != nil {
		t.Fatalf("CreateTask failed: %v", err)
	}

	// 1. Non-existent path outside allowed roots must return 403 Forbidden, not 201 or 400
	payloadBad := map[string]any{
		"task_id":   task.ID,
		"kind":      "retro",
		"file_path": "/etc/nonexistent_sensitive_probe",
	}
	bBad, _ := json.Marshal(payloadBad)
	reqBad := httptest.NewRequest(http.MethodPost, "/v1/tasks/deliverable", bytes.NewReader(bBad))
	recBad := httptest.NewRecorder()
	srv.handleTaskDeliverable(recBad, reqBad)
	if recBad.Code != http.StatusForbidden {
		t.Errorf("Expected 403 Forbidden for non-existent path outside allowed roots, got %d: %s", recBad.Code, recBad.Body.String())
	}

	// 2. Foreign host deliverable must skip local disk read on GET
	localSecret := filepath.Join(tempWorktree, "secret.txt")
	_ = os.WriteFile(localSecret, []byte("local secret text"), 0644)

	delForeign := &TaskDeliverable{
		TaskID:    task.ID,
		Kind:      "plan",
		Title:     "Remote Plan",
		Host:      "other-host-remote",
		FilePath:  localSecret,
		ContentMD: "",
	}
	if _, err := db.UpsertTaskDeliverableLWW(delForeign, false); err != nil {
		t.Fatalf("UpsertTaskDeliverableLWW failed: %v", err)
	}

	reqGet := httptest.NewRequest(http.MethodGet, "/v1/deliverables?id="+delForeign.ID, nil)
	recGet := httptest.NewRecorder()
	srv.handleDeliverables(recGet, reqGet)
	if recGet.Code != http.StatusOK {
		t.Fatalf("handleDeliverables failed: %d", recGet.Code)
	}
	var respForeign DeliverablePageResponse
	_ = json.Unmarshal(recGet.Body.Bytes(), &respForeign)
	if respForeign.ContentMD != "" {
		t.Errorf("Expected ContentMD to remain empty for foreign host deliverable, got %q", respForeign.ContentMD)
	}

	// 3. Same-OS foreign user path is rejected unconditionally (403 Forbidden, no existence oracle)
	var sameOSPaths []string
	if runtime.GOOS == "darwin" {
		sameOSPaths = []string{
			"/Users/otheruser/.worktrees/secret.md",
			"/Users/otheruser/some/path/does_not_exist.retro.md",
		}
	} else {
		sameOSPaths = []string{
			"/home/otheruser/.worktrees/secret.md",
			"/home/otheruser/some/path/does_not_exist.retro.md",
		}
	}
	for _, p := range sameOSPaths {
		pBad := map[string]any{
			"task_id":   task.ID,
			"kind":      "plan",
			"file_path": p,
		}
		b, _ := json.Marshal(pBad)
		req := httptest.NewRequest(http.MethodPost, "/v1/tasks/deliverable", bytes.NewReader(b))
		rec := httptest.NewRecorder()
		srv.handleTaskDeliverable(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Errorf("Expected 403 Forbidden for same-OS foreign user path %s, got %d: %s", p, rec.Code, rec.Body.String())
		}
	}

	// 4. Cross-OS rewrite test: e.g. /home/<user>/... path against a Darwin server,
	// or /Users/<user>/... path against a Linux server. Uses t.TempDir() hermetically.
	crossServerHome := t.TempDir()
	var foreignInputPath string
	if runtime.GOOS == "darwin" {
		foreignInputPath = "/home/otheruser/.claude/dev-workflow-runs/cross.retro.md"
	} else {
		foreignInputPath = "/Users/otheruser/.claude/dev-workflow-runs/cross.retro.md"
	}

	crossRunsDir := filepath.Join(crossServerHome, ".claude", "dev-workflow-runs")
	_ = os.MkdirAll(crossRunsDir, 0755)
	crossTargetFile := filepath.Join(crossRunsDir, "cross.retro.md")
	crossExpectedMD := "# Cross OS Ingested Retro"
	_ = os.WriteFile(crossTargetFile, []byte(crossExpectedMD), 0644)

	crossSrv := &Server{db: db, homeDir: crossServerHome}
	crossTask := &Task{ID: "task_cross", Title: "Cross OS Task", WorktreePath: filepath.Join(crossServerHome, "wt")}
	_ = db.CreateTask(crossTask)

	pCross := map[string]any{
		"task_id":   crossTask.ID,
		"kind":      "retro",
		"file_path": foreignInputPath,
	}
	bCross, _ := json.Marshal(pCross)
	reqCross := httptest.NewRequest(http.MethodPost, "/v1/tasks/deliverable", bytes.NewReader(bCross))
	recCross := httptest.NewRecorder()
	crossSrv.handleTaskDeliverable(recCross, reqCross)
	if recCross.Code != http.StatusCreated {
		t.Errorf("Expected 201 Created for cross-OS rewritten path, got %d: %s", recCross.Code, recCross.Body.String())
	} else {
		var d TaskDeliverable
		_ = json.Unmarshal(recCross.Body.Bytes(), &d)
		if d.ContentMD != crossExpectedMD {
			t.Errorf("Expected rewritten deliverable content %q, got %q", crossExpectedMD, d.ContentMD)
		}
	}

	// 5. Node host paths test (n1): local host ProjectDir allows read, foreign host ProjectDir rejected
	localProjectDir := filepath.Join(tempHome, "local_node_project")
	_ = os.MkdirAll(localProjectDir, 0755)
	localPlanFile := filepath.Join(localProjectDir, "node_plan.md")
	localContent := "# Local Node Plan"
	_ = os.WriteFile(localPlanFile, []byte(localContent), 0644)
	if err := db.SaveNodeHostPath(&NodeHostPath{
		NodePath:   "org/repo-local",
		Host:       srv.HostName(),
		ProjectDir: localProjectDir,
	}); err != nil {
		t.Fatalf("SaveNodeHostPath local failed: %v", err)
	}

	foreignProjectDir := filepath.Join(tempHome, "foreign_node_project")
	_ = os.MkdirAll(foreignProjectDir, 0755)
	foreignPlanFile := filepath.Join(foreignProjectDir, "foreign_plan.md")
	_ = os.WriteFile(foreignPlanFile, []byte("# Foreign Node Plan"), 0644)
	if err := db.SaveNodeHostPath(&NodeHostPath{
		NodePath:   "org/repo-foreign",
		Host:       "foreign-worker-box",
		ProjectDir: foreignProjectDir,
	}); err != nil {
		t.Fatalf("SaveNodeHostPath foreign failed: %v", err)
	}

	pLocal := map[string]any{
		"task_id":   task.ID,
		"kind":      "plan",
		"file_path": localPlanFile,
	}
	bLoc, _ := json.Marshal(pLocal)
	reqLoc := httptest.NewRequest(http.MethodPost, "/v1/tasks/deliverable", bytes.NewReader(bLoc))
	recLoc := httptest.NewRecorder()
	srv.handleTaskDeliverable(recLoc, reqLoc)
	if recLoc.Code != http.StatusCreated {
		t.Errorf("Expected 201 Created for local node_host_path, got %d: %s", recLoc.Code, recLoc.Body.String())
	} else {
		var d TaskDeliverable
		_ = json.Unmarshal(recLoc.Body.Bytes(), &d)
		if d.ContentMD != localContent {
			t.Errorf("Expected local node deliverable content %q, got %q", localContent, d.ContentMD)
		}
	}

	pFor := map[string]any{
		"task_id":   task.ID,
		"kind":      "plan",
		"file_path": foreignPlanFile,
	}
	bFor, _ := json.Marshal(pFor)
	reqFor := httptest.NewRequest(http.MethodPost, "/v1/tasks/deliverable", bytes.NewReader(bFor))
	recFor := httptest.NewRecorder()
	srv.handleTaskDeliverable(recFor, reqFor)
	if recFor.Code != http.StatusForbidden {
		t.Errorf("Expected 403 Forbidden for foreign node_host_path, got %d: %s", recFor.Code, recFor.Body.String())
	}

	// 6. Binary deliverable test (n2): attaching binary file (.png or NUL bytes) under kind: "plan" succeeds with 201 Created and empty ContentMD
	pngFile := filepath.Join(tempWorktree, "mockup.png")
	pngBytes := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15c4")
	_ = os.WriteFile(pngFile, pngBytes, 0644)

	pPng := map[string]any{
		"task_id":   task.ID,
		"kind":      "plan",
		"title":     "UI Mockup",
		"file_path": pngFile,
	}
	bPng, _ := json.Marshal(pPng)
	reqPng := httptest.NewRequest(http.MethodPost, "/v1/tasks/deliverable", bytes.NewReader(bPng))
	recPng := httptest.NewRecorder()
	srv.handleTaskDeliverable(recPng, reqPng)
	if recPng.Code != http.StatusCreated {
		t.Errorf("Expected 201 Created for binary PNG deliverable under kind 'plan', got %d: %s", recPng.Code, recPng.Body.String())
	} else {
		var d TaskDeliverable
		_ = json.Unmarshal(recPng.Body.Bytes(), &d)
		if d.ContentMD != "" {
			t.Errorf("Expected empty ContentMD for binary PNG deliverable, got %q", d.ContentMD)
		}
		if d.HasContentMD {
			t.Errorf("Expected HasContentMD false for binary PNG deliverable, got true")
		}
	}

	nulFile := filepath.Join(tempWorktree, "binary.data")
	_ = os.WriteFile(nulFile, []byte("plain text\x00with null bytes"), 0644)
	pNul := map[string]any{
		"task_id":   task.ID,
		"kind":      "plan",
		"title":     "Binary Data",
		"file_path": nulFile,
	}
	bNul, _ := json.Marshal(pNul)
	reqNul := httptest.NewRequest(http.MethodPost, "/v1/tasks/deliverable", bytes.NewReader(bNul))
	recNul := httptest.NewRecorder()
	srv.handleTaskDeliverable(recNul, reqNul)
	if recNul.Code != http.StatusCreated {
		t.Errorf("Expected 201 Created for file with NUL byte under kind 'plan', got %d: %s", recNul.Code, recNul.Body.String())
	} else {
		var d TaskDeliverable
		_ = json.Unmarshal(recNul.Body.Bytes(), &d)
		if d.ContentMD != "" {
			t.Errorf("Expected empty ContentMD for NUL-byte deliverable, got %q", d.ContentMD)
		}
	}
}

func TestDeliverables_LazyGETReadLocalAndPushSync(t *testing.T) {
	tempHome := t.TempDir()
	tempWorktree := filepath.Join(tempHome, "worktree")
	_ = os.MkdirAll(tempWorktree, 0755)

	dbFile := filepath.Join(tempHome, "lazy_get.db")
	db, err := InitDB(dbFile)
	if err != nil {
		t.Fatalf("InitDB failed: %v", err)
	}
	defer db.Close()

	srv := &Server{db: db, homeDir: tempHome}

	task := &Task{ID: "task_lazy", WorktreePath: tempWorktree, Title: "Lazy GET"}
	if err := db.CreateTask(task); err != nil {
		t.Fatalf("CreateTask failed: %v", err)
	}

	localFile := filepath.Join(tempWorktree, "plan.md")
	localContent := "# Architectural Design Plan"
	_ = os.WriteFile(localFile, []byte(localContent), 0644)

	delLocal := &TaskDeliverable{
		TaskID:    task.ID,
		Kind:      "plan",
		Title:     "Design Plan",
		Host:      srv.HostName(),
		FilePath:  localFile,
		ContentMD: "",
	}
	if _, err := db.UpsertTaskDeliverableLWW(delLocal, false); err != nil {
		t.Fatalf("UpsertTaskDeliverableLWW failed: %v", err)
	}

	reqGet := httptest.NewRequest(http.MethodGet, "/v1/deliverables?id="+delLocal.ID, nil)
	recGet := httptest.NewRecorder()
	srv.handleDeliverables(recGet, reqGet)
	if recGet.Code != http.StatusOK {
		t.Fatalf("handleDeliverables failed: %d", recGet.Code)
	}
	var respLocal DeliverablePageResponse
	_ = json.Unmarshal(recGet.Body.Bytes(), &respLocal)
	if respLocal.ContentMD != localContent {
		t.Errorf("Expected lazy GET to read local file content, got %q", respLocal.ContentMD)
	}

	fetched, _ := db.GetTaskDeliverableLookup(delLocal.ID, "", "")
	if fetched == nil || fetched.ContentMD != localContent {
		t.Errorf("Expected DB to be updated with read content, got %+v", fetched)
	}
}

func TestDeliverables_FileURLAndTrailingSlash(t *testing.T) {
	tempHome := t.TempDir()
	tempWorktree := filepath.Join(tempHome, "worktree")
	_ = os.MkdirAll(tempWorktree, 0755)

	dbFile := filepath.Join(tempHome, "file_url.db")
	db, err := InitDB(dbFile)
	if err != nil {
		t.Fatalf("InitDB failed: %v", err)
	}
	defer db.Close()

	srv := &Server{db: db, homeDir: tempHome}

	task := &Task{ID: "task_file_url", WorktreePath: tempWorktree, Title: "File URL Test"}
	if err := db.CreateTask(task); err != nil {
		t.Fatalf("CreateTask failed: %v", err)
	}

	filePath := filepath.Join(tempWorktree, "notes.md")
	fileContent := "# Notes Content"
	_ = os.WriteFile(filePath, []byte(fileContent), 0644)

	// 1. POST with file:// prefix
	payload := map[string]any{
		"task_id":   task.ID,
		"kind":      "learnings",
		"file_path": "file://" + filePath,
	}
	b, _ := json.Marshal(payload)
	reqPost := httptest.NewRequest(http.MethodPost, "/v1/tasks/deliverable", bytes.NewReader(b))
	recPost := httptest.NewRecorder()
	srv.handleTaskDeliverable(recPost, reqPost)
	if recPost.Code != http.StatusCreated {
		t.Fatalf("POST with file:// prefix returned %d: %s", recPost.Code, recPost.Body.String())
	}
	var createdDel TaskDeliverable
	_ = json.Unmarshal(recPost.Body.Bytes(), &createdDel)
	if createdDel.ContentMD != fileContent {
		t.Errorf("Expected content read from file:// URI, got %q", createdDel.ContentMD)
	}

	// 2. GET /v1/deliverables/<id>/ with trailing slash
	reqSlash := httptest.NewRequest(http.MethodGet, "/v1/deliverables/"+createdDel.ID+"/", nil)
	recSlash := httptest.NewRecorder()
	srv.handleDeliverables(recSlash, reqSlash)
	if recSlash.Code != http.StatusOK {
		t.Fatalf("GET with trailing slash failed %d: %s", recSlash.Code, recSlash.Body.String())
	}
	var slashResp DeliverablePageResponse
	_ = json.Unmarshal(recSlash.Body.Bytes(), &slashResp)
	if slashResp.ID != createdDel.ID {
		t.Errorf("Expected deliverable ID %s with trailing slash, got %s", createdDel.ID, slashResp.ID)
	}
}

func TestDeliverables_DoneTaskMultipleRunsNewestWins(t *testing.T) {
	tempHome := t.TempDir()
	runsDir := filepath.Join(tempHome, ".claude", "dev-workflow-runs")
	_ = os.MkdirAll(runsDir, 0755)

	dbFile := filepath.Join(tempHome, "multi_run.db")
	db, err := InitDB(dbFile)
	if err != nil {
		t.Fatalf("InitDB failed: %v", err)
	}
	defer db.Close()

	srv := &Server{db: db, homeDir: tempHome}

	task := &Task{
		ID:          "task_multi_run_1",
		Title:       "Task With Multiple Historical Runs",
		GroupName:   "Core",
		ProjectName: "Ackbar",
		Status:      "DONE",
		Branch:      "feat/multi-run",
	}
	if err := db.CreateTask(task); err != nil {
		t.Fatalf("CreateTask failed: %v", err)
	}

	// Old run (2 hours ago)
	jsonOld := filepath.Join(runsDir, "multi-run-old.json")
	_ = os.WriteFile(jsonOld, []byte(`{"repo":"ackbar","branch":"feat/multi-run","node":"done","started":"2026-11-14T00:00:00Z"}`), 0644)
	retroOld := filepath.Join(runsDir, "multi-run-old.retro.md")
	_ = os.WriteFile(retroOld, []byte(`# Retro — task_multi_run_1 (ackbar, feat/multi-run) — 2026-11-14\n\nOld content`), 0644)
	oldTime := time.Now().Add(-2 * time.Hour)
	_ = os.Chtimes(jsonOld, oldTime, oldTime)
	_ = os.Chtimes(retroOld, oldTime, oldTime)

	// New run (1 hour ago)
	jsonNew := filepath.Join(runsDir, "multi-run-new.json")
	_ = os.WriteFile(jsonNew, []byte(`{"repo":"ackbar","branch":"feat/multi-run","node":"done","started":"2026-11-14T01:00:00Z"}`), 0644)
	retroNew := filepath.Join(runsDir, "multi-run-new.retro.md")
	retroNewContent := `# Retro — task_multi_run_1 (ackbar, feat/multi-run) — 2026-11-14

Newer content headlines.`
	_ = os.WriteFile(retroNew, []byte(retroNewContent), 0644)
	newTime := time.Now().Add(-1 * time.Hour)
	_ = os.Chtimes(jsonNew, newTime, newTime)
	_ = os.Chtimes(retroNew, newTime, newTime)

	if err := srv.IngestDevWorkflowRuns(); err != nil {
		t.Fatalf("IngestDevWorkflowRuns failed: %v", err)
	}

	fetchedTask, err := db.GetTaskByID(task.ID)
	if err != nil || fetchedTask == nil {
		t.Fatalf("GetTaskByID failed: %v", err)
	}
	if len(fetchedTask.Deliverables) != 1 {
		t.Fatalf("Expected exactly 1 deliverable on DONE task (no duplicates!), got %d", len(fetchedTask.Deliverables))
	}
	del := fetchedTask.Deliverables[0]
	if del.ContentMD != retroNewContent {
		t.Errorf("Expected newest run content, got %q", del.ContentMD)
	}
	if del.Metrics == nil || del.Metrics.RunSlug != "multi-run-new" {
		t.Errorf("Expected RunSlug multi-run-new, got %+v", del.Metrics)
	}
}

func TestDeliverables_IsSystemDirectory(t *testing.T) {
	cases := []struct {
		path     string
		isSystem bool
	}{
		{"/etc", true},
		{"/etc/passwd", true},
		{"/private/etc", true},
		{"/private/etc/hosts", true},
		{"/proc", true},
		{"/proc/cpuinfo", true},
		{"/sys", true},
		{"/dev", true},
		{"/dev/null", true},
		{"/root", true},
		{"/var", true},
		{"/private/var", true},
		{"/var/log", true},
		{"/var/log/system.log", true},
		{"/var/db", true},
		{"/var/run", true},
		{"/var/root", true},
		{"/private/var/root", true},
		{"/var/folders/xx/yy/T/123/file.md", false},
		{"/private/var/folders/xx/yy/T/123/file.md", false},
		{"/home/user/project/file.md", false},
		{"/Users/user/project/file.md", false},
		{"/tmp/test/file.md", false},
	}
	for _, tc := range cases {
		got := isSystemDirectory(tc.path)
		if got != tc.isSystem {
			t.Errorf("isSystemDirectory(%q) = %v; want %v", tc.path, got, tc.isSystem)
		}
	}
}

func TestRetro_StandaloneIngestionAndHostPopulation(t *testing.T) {
	tempHome := t.TempDir()
	runsDir := filepath.Join(tempHome, ".claude", "dev-workflow-runs")
	if err := os.MkdirAll(runsDir, 0755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}

	// 1. Standalone complete retro (no matching task)
	standaloneMD := "# Retro — Standalone Fix (Ackbar, feat/standalone) — 2026-12-18\n\n- Tier T0, impl_attempts 1, review_rounds 1\n- Cache hit rate: 91.5%\n\n## Headlines\n1. Shipped cleanly\n"
	standalonePath := filepath.Join(runsDir, "ackbar-feat-standalone.retro.md")
	if err := os.WriteFile(standalonePath, []byte(standaloneMD), 0644); err != nil {
		t.Fatalf("WriteFile standalone: %v", err)
	}

	// 2. Standalone stub retro with <fill: placeholder (must be skipped)
	stubPath := filepath.Join(runsDir, "ackbar-feat-stub.retro.md")
	if err := os.WriteFile(stubPath, []byte("# Retro — Stub\n\nSummary: <fill: what happened>\n"), 0644); err != nil {
		t.Fatalf("WriteFile stub: %v", err)
	}

	// 3. Task-bound retro (must attach to task with Host populated and NOT create a standalone duplicate)
	boundRunJSON := `{"repo":"Ackbar","branch":"feat/bound-run","node":"N15"}`
	boundRetroMD := "# Retro — Bound Run (Ackbar, feat/bound-run) — 2026-12-18\n\n- Tier T0, impl_attempts 1\n"
	if err := os.WriteFile(filepath.Join(runsDir, "ackbar-feat-bound.json"), []byte(boundRunJSON), 0644); err != nil {
		t.Fatalf("WriteFile bound json: %v", err)
	}
	if err := os.WriteFile(filepath.Join(runsDir, "ackbar-feat-bound.retro.md"), []byte(boundRetroMD), 0644); err != nil {
		t.Fatalf("WriteFile bound retro: %v", err)
	}

	dbA, err := InitDB(filepath.Join(t.TempDir(), "a.db"))
	if err != nil {
		t.Fatalf("InitDB A: %v", err)
	}
	defer dbA.Close()

	boundTask := &Task{
		ID:          "task_bound_1",
		Title:       "Bound Task",
		GroupName:   "Personal",
		ProjectName: "Ackbar",
		Status:      "IN_PROGRESS",
		Branch:      "feat/bound-run",
	}
	if err := dbA.CreateTask(boundTask); err != nil {
		t.Fatalf("CreateTask: %v", err)
	}

	srv := &Server{db: dbA, homeDir: tempHome, hostName: "macmini-test"}
	if err := srv.IngestDevWorkflowRuns(); err != nil {
		t.Fatalf("IngestDevWorkflowRuns: %v", err)
	}

	retros, err := dbA.ListRetros(RetroFilter{})
	if err != nil {
		t.Fatalf("ListRetros: %v", err)
	}
	if len(retros) != 2 {
		t.Fatalf("expected 2 retros (1 task-bound + 1 standalone, skipping stub), got %d: %+v", len(retros), retros)
	}

	var foundStandalone, foundBound bool
	for _, r := range retros {
		if r.Host != "macmini-test" {
			t.Errorf("expected Host=macmini-test on retro %s, got %q", r.ID, r.Host)
		}
		if r.Kind != "retro" {
			t.Errorf("expected canonical Kind='retro' on retro %s, got %q", r.ID, r.Kind)
		}
		if r.TaskID == "" && strings.Contains(r.FilePath, "ackbar-feat-standalone.retro.md") {
			foundStandalone = true
		}
		if r.TaskID == boundTask.ID {
			foundBound = true
		}
	}
	if !foundStandalone || !foundBound {
		t.Fatalf("expected both standalone (%v) and bound (%v) retros", foundStandalone, foundBound)
	}

	// Verify standalone retro syncs to a peer DB without requiring a tasks row.
	syncState, err := dbA.GetSyncStateSince(time.Time{}, "macmini-test")
	if err != nil {
		t.Fatalf("GetSyncStateSince: %v", err)
	}
	dbB, err := InitDB(filepath.Join(t.TempDir(), "b.db"))
	if err != nil {
		t.Fatalf("InitDB B: %v", err)
	}
	defer dbB.Close()

	if _, err := dbB.ApplySyncState(syncState); err != nil {
		t.Fatalf("ApplySyncState: %v", err)
	}
	peerRetros, err := dbB.ListRetros(RetroFilter{})
	if err != nil {
		t.Fatalf("peer ListRetros: %v", err)
	}
	if len(peerRetros) != 2 {
		t.Fatalf("expected 2 synced retros on peer DB, got %d", len(peerRetros))
	}
}

func TestRetro_KindCanonicalizationDedupAndAbsorption(t *testing.T) {
	db, err := InitDB(filepath.Join(t.TempDir(), "dedup.db"))
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	defer db.Close()

	if got := normalizeDeliverableKind("retrospective", "", ""); got != "retro" {
		t.Fatalf("normalizeDeliverableKind('retrospective') = %q, want 'retro'", got)
	}

	task := &Task{ID: "task_conv_1", Title: "Converge Task", GroupName: "Personal", ProjectName: "Ackbar", Status: "DONE"}
	if err := db.CreateTask(task); err != nil {
		t.Fatalf("CreateTask: %v", err)
	}

	// 1. Standalone retro ingested first and marked analyzed
	analyzedTime := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	standalone := &TaskDeliverable{
		TaskID:     "",
		Kind:       "retrospective",
		Title:      "Standalone Retro",
		Host:       "host-a",
		FilePath:   "/tmp/.claude/dev-workflow-runs/ackbar-absorb.retro.md",
		ContentMD:  "# Standalone content",
		AnalyzedAt: &analyzedTime,
	}
	if _, err := db.UpsertTaskDeliverableLWW(standalone, false); err != nil {
		t.Fatalf("upsert standalone: %v", err)
	}
	if standalone.Kind != "retro" {
		t.Fatalf("expected canonical kind 'retro', got %q", standalone.Kind)
	}

	// 2. Inline attach_deliverable on task (no file_path)
	inlineDel := &TaskDeliverable{
		TaskID:    task.ID,
		Kind:      "retrospective",
		Title:     "Inline Retro",
		Host:      "host-a",
		ContentMD: "# Inline retro summary",
	}
	if _, err := db.UpsertTaskDeliverableLWW(inlineDel, false); err != nil {
		t.Fatalf("upsert inline: %v", err)
	}

	// 3. Watcher upserts task-bound retro with matching .retro.md basename
	watcherDel := &TaskDeliverable{
		TaskID:    task.ID,
		Kind:      "retro",
		Title:     "Retrospective",
		Host:      "host-a",
		FilePath:  "/Users/dev/.claude/dev-workflow-runs/ackbar-absorb.retro.md",
		ContentMD: "# Full watcher retro content",
	}
	if _, err := db.UpsertTaskDeliverableLWW(watcherDel, false); err != nil {
		t.Fatalf("upsert watcher: %v", err)
	}

	// Expect exactly 1 active retro total: converged onto task_conv_1, with absorbed analyzed_at,
	// and standalone row soft-deleted.
	retros, err := db.ListRetros(RetroFilter{})
	if err != nil {
		t.Fatalf("ListRetros: %v", err)
	}
	if len(retros) != 1 {
		t.Fatalf("expected 1 active retro after convergence & absorption, got %d: %+v", len(retros), retros)
	}
	if retros[0].TaskID != task.ID {
		t.Errorf("expected TaskID=%s, got %q", task.ID, retros[0].TaskID)
	}
	if retros[0].AnalyzedAt == nil || !retros[0].AnalyzedAt.Equal(analyzedTime) {
		t.Errorf("expected absorbed AnalyzedAt=%v, got %v", analyzedTime, retros[0].AnalyzedAt)
	}
}

func TestRetro_MigrationDropFKAndDedup(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "legacy.db")

	// Seed a legacy DB with FOREIGN KEY on task_deliverables and duplicate retro/retrospective rows.
	rawDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	legacyDDL := `
	CREATE TABLE settings (
		key TEXT PRIMARY KEY,
		value TEXT NOT NULL
	);
	INSERT INTO settings (key, value) VALUES ('legacy_tasks_pruned_v1', 'true');
	CREATE TABLE tasks (
		id TEXT PRIMARY KEY,
		title TEXT NOT NULL,
		group_name TEXT NOT NULL,
		project_name TEXT NOT NULL,
		subproject_name TEXT,
		status TEXT NOT NULL DEFAULT 'NEW',
		substatus TEXT NOT NULL DEFAULT 'ready',
		notes TEXT,
		blocker_question TEXT,
		branch TEXT,
		worktree_path TEXT,
		pr_url TEXT,
		pr_number INTEGER,
		pr_state TEXT,
		ci_status TEXT,
		created_at TIMESTAMP NOT NULL,
		updated_at TIMESTAMP NOT NULL,
		completed_at TIMESTAMP,
		deleted_at TIMESTAMP,
		task_kind TEXT NOT NULL DEFAULT 'code'
	);
	CREATE TABLE task_deliverables (
		id TEXT PRIMARY KEY,
		task_id TEXT NOT NULL,
		kind TEXT NOT NULL,
		title TEXT NOT NULL,
		host TEXT NOT NULL,
		file_path TEXT,
		url TEXT,
		provider TEXT,
		content_md TEXT,
		created_at TIMESTAMP NOT NULL,
		updated_at TIMESTAMP NOT NULL,
		deleted_at TIMESTAMP,
		metadata_json TEXT DEFAULT '{}',
		dedup_key TEXT DEFAULT '',
		FOREIGN KEY (task_id) REFERENCES tasks(id) ON DELETE CASCADE
	);`
	if _, err := rawDB.Exec(legacyDDL); err != nil {
		t.Fatalf("exec legacy DDL: %v", err)
	}
	oldTime := time.Now().UTC().Add(-2 * time.Hour).Truncate(time.Second)
	_, err = rawDB.Exec(`INSERT INTO tasks (id, title, group_name, project_name, status, substatus, created_at, updated_at) VALUES ('task_leg', 'Legacy', 'Personal', 'Ackbar', 'DONE', 'completed', ?, ?)`, oldTime, oldTime)
	if err != nil {
		t.Fatalf("insert task: %v", err)
	}
	_, err = rawDB.Exec(`INSERT INTO task_deliverables (id, task_id, kind, title, host, content_md, metadata_json, dedup_key, created_at, updated_at) VALUES
		('del_short', 'task_leg', 'retrospective', 'Retro', 'h1', 'short', '{"repo":"Ackbar","tier":"T0"}', 'k1', ?, ?),
		('del_rich', 'task_leg', 'retro', 'Retro', 'h1', '# Much richer retrospective content', '{}', 'k2', ?, ?)`,
		oldTime, oldTime, oldTime, oldTime)
	if err != nil {
		t.Fatalf("insert legacy deliverables: %v", err)
	}
	_ = rawDB.Close()

	db, err := InitDB(dbPath)
	if err != nil {
		t.Fatalf("InitDB on legacy DB: %v", err)
	}
	defer db.Close()

	// Verify FK was dropped from task_deliverables DDL
	var tableSQL string
	if err := db.db.QueryRow(`SELECT sql FROM sqlite_master WHERE type='table' AND name='task_deliverables'`).Scan(&tableSQL); err != nil {
		t.Fatalf("query sqlite_master: %v", err)
	}
	if strings.Contains(strings.ToUpper(tableSQL), "FOREIGN KEY") {
		t.Fatalf("expected FOREIGN KEY to be removed from task_deliverables, got: %s", tableSQL)
	}

	// Verify duplicates were collapsed to the richest row with canonical kind 'retro',
	// preserved loser metadata_json, and bumped winner updated_at for peer sync.
	retros, err := db.ListRetros(RetroFilter{})
	if err != nil {
		t.Fatalf("ListRetros: %v", err)
	}
	if len(retros) != 1 || retros[0].ID != "del_rich" || retros[0].Kind != "retro" {
		t.Fatalf("expected single richest row del_rich with kind 'retro', got %+v", retros)
	}
	winnerRow, err := db.GetTaskDeliverableByID("del_rich")
	if err != nil || winnerRow == nil {
		t.Fatalf("GetTaskDeliverableByID(del_rich) failed: %v", err)
	}
	if !strings.Contains(winnerRow.MetadataJSON, `"repo":"Ackbar"`) {
		t.Errorf("expected winner metadata_json to absorb loser metadata, got %q", winnerRow.MetadataJSON)
	}
	if !winnerRow.UpdatedAt.After(oldTime) {
		t.Errorf("expected winner updated_at (%v) to be bumped after %v", winnerRow.UpdatedAt, oldTime)
	}

	// Verify loser row was soft-deleted (tombstone) rather than hard-deleted.
	var loserDelAt sql.NullTime
	var loserContent string
	if err := db.db.QueryRow(`SELECT deleted_at, content_md FROM task_deliverables WHERE id = 'del_short'`).Scan(&loserDelAt, &loserContent); err != nil {
		t.Fatalf("expected soft-deleted loser row del_short to remain as tombstone, got err=%v", err)
	}
	if !loserDelAt.Valid || loserContent != "" {
		t.Errorf("expected del_short to have deleted_at set and empty content_md, got delAt=%v content=%q", loserDelAt, loserContent)
	}

	// Verify standalone retro (task_id = "") persists with PRAGMA foreign_keys = ON
	standalone := &TaskDeliverable{
		TaskID:    "",
		Kind:      "retro",
		Title:     "Standalone Post-Migration",
		Host:      "h1",
		FilePath:  "/tmp/post-mig.retro.md",
		ContentMD: "# Post migration standalone",
	}
	if _, err := db.UpsertTaskDeliverableLWW(standalone, false); err != nil {
		t.Fatalf("standalone upsert after migration failed: %v", err)
	}
}

func TestRetro_PlaceholderRejectionAndAnalyzedAtEndpoint(t *testing.T) {
	db, err := InitDB(filepath.Join(t.TempDir(), "analyzed.db"))
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	defer db.Close()

	srv := &Server{db: db, hostName: "test-host"}
	task := &Task{ID: "task_an_1", Title: "Analyzed Test", GroupName: "Personal", ProjectName: "Ackbar", Status: "DONE"}
	if err := db.CreateTask(task); err != nil {
		t.Fatalf("CreateTask: %v", err)
	}

	// 1. POST /v1/tasks/deliverable rejects <fill: placeholders for retros
	stubPayload, _ := json.Marshal(map[string]any{
		"task_id":    task.ID,
		"kind":       "retro",
		"content_md": "# Retro\n\nOutcome: <fill: outcome>",
	})
	recStub := httptest.NewRecorder()
	srv.handleTaskDeliverable(recStub, httptest.NewRequest(http.MethodPost, "/v1/tasks/deliverable", bytes.NewReader(stubPayload)))
	if recStub.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 Bad Request for retro with <fill: stub, got %d: %s", recStub.Code, recStub.Body.String())
	}

	// 2. Attach valid retro + standalone retro
	validPayload, _ := json.Marshal(map[string]any{
		"task_id":    task.ID,
		"kind":       "retro",
		"content_md": "# Retro — Valid\n\nAll good.",
	})
	recValid := httptest.NewRecorder()
	srv.handleTaskDeliverable(recValid, httptest.NewRequest(http.MethodPost, "/v1/tasks/deliverable", bytes.NewReader(validPayload)))
	if recValid.Code != http.StatusCreated {
		t.Fatalf("expected 201 Created, got %d: %s", recValid.Code, recValid.Body.String())
	}
	var created TaskDeliverable
	_ = json.Unmarshal(recValid.Body.Bytes(), &created)

	standalone := &TaskDeliverable{
		TaskID:    "",
		Kind:      "retro",
		Title:     "Unanalyzed Standalone",
		Host:      "test-host",
		FilePath:  "/tmp/unanalyzed.retro.md",
		ContentMD: "# Standalone",
	}
	if _, err := db.UpsertTaskDeliverableLWW(standalone, false); err != nil {
		t.Fatalf("upsert standalone: %v", err)
	}

	// 3. Mark first retro analyzed via POST /v1/retros/analyzed
	tsStr := "2026-12-18T20:00:00Z"
	markBody, _ := json.Marshal(map[string]any{
		"ids":         []string{created.ID},
		"analyzed_at": tsStr,
	})
	recMark := httptest.NewRecorder()
	srv.handleMarkRetrosAnalyzed(recMark, httptest.NewRequest(http.MethodPost, "/v1/retros/analyzed", bytes.NewReader(markBody)))
	if recMark.Code != http.StatusOK {
		t.Fatalf("expected 200 OK from handleMarkRetrosAnalyzed, got %d: %s", recMark.Code, recMark.Body.String())
	}
	var markResp struct {
		Updated    int      `json:"updated"`
		IDs        []string `json:"ids"`
		AnalyzedAt string   `json:"analyzed_at"`
	}
	_ = json.Unmarshal(recMark.Body.Bytes(), &markResp)
	if markResp.Updated != 1 || len(markResp.IDs) != 1 || markResp.IDs[0] != created.ID {
		t.Fatalf("unexpected mark response: %+v", markResp)
	}

	// 4. GET /v1/retros?unanalyzed_only=true returns only the standalone unanalyzed retro
	recList := httptest.NewRecorder()
	srv.handleListRetros(recList, httptest.NewRequest(http.MethodGet, "/v1/retros?unanalyzed_only=true", nil))
	if recList.Code != http.StatusOK {
		t.Fatalf("handleListRetros failed: %d", recList.Code)
	}
	var listResp struct {
		Retros []RetroSummary `json:"retros"`
		Count  int            `json:"count"`
	}
	_ = json.Unmarshal(recList.Body.Bytes(), &listResp)
	if listResp.Count != 1 || listResp.Retros[0].ID != standalone.ID {
		t.Fatalf("expected only standalone unanalyzed retro %s, got %+v", standalone.ID, listResp.Retros)
	}

	// 5. Re-upserting without analyzed_at preserves existing analyzed_at
	reingest := &TaskDeliverable{
		TaskID:    task.ID,
		Kind:      "retro",
		Title:     "Retrospective",
		Host:      "test-host",
		ContentMD: "# Retro — Valid\n\nAll good. Updated.",
	}
	if _, err := db.UpsertTaskDeliverableLWW(reingest, false); err != nil {
		t.Fatalf("re-upsert: %v", err)
	}
	fetched, err := db.GetTaskDeliverableByID(created.ID)
	if err != nil || fetched == nil || fetched.AnalyzedAt == nil {
		t.Fatalf("expected AnalyzedAt preserved after re-ingest, got %+v (err=%v)", fetched, err)
	}
	if fetched.AnalyzedAt.UTC().Format(time.RFC3339) != tsStr {
		t.Errorf("expected AnalyzedAt=%s, got %s", tsStr, fetched.AnalyzedAt.UTC().Format(time.RFC3339))
	}
}

func TestRetro_StandaloneAbsorptionGuardsAndChangedReturn(t *testing.T) {
	db, err := InitDB(filepath.Join(t.TempDir(), "absorb_guards.db"))
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	defer db.Close()

	task := &Task{ID: "task_guard_1", Title: "Guard Task", GroupName: "Personal", ProjectName: "Ackbar", Status: "DONE"}
	if err := db.CreateTask(task); err != nil {
		t.Fatalf("CreateTask: %v", err)
	}

	now := time.Now().UTC().Truncate(time.Second)
	standalone := &TaskDeliverable{
		TaskID:    "",
		Kind:      "retro",
		Title:     "Standalone Guard Retro",
		Host:      "host-a",
		FilePath:  "/Users/dev/.claude/dev-workflow-runs/target-run.retro.md",
		ContentMD: "# Standalone content",
	}
	if _, err := db.UpsertTaskDeliverableLWW(standalone, false); err != nil {
		t.Fatalf("upsert standalone: %v", err)
	}

	// Existing task-bound retro with newer timestamp
	existingTaskRetro := &TaskDeliverable{
		ID:        "del_task_existing",
		TaskID:    task.ID,
		Kind:      "retro",
		Title:     "Task Retro",
		Host:      "host-a",
		ContentMD: "# Task retro",
		CreatedAt: now,
		UpdatedAt: now,
	}
	if _, err := db.UpsertTaskDeliverableLWW(existingTaskRetro, true); err != nil {
		t.Fatalf("upsert existing task retro: %v", err)
	}

	// (a1) Stale peer sync (!incomingWins) must NOT wipe the active standalone retro
	stalePeer := &TaskDeliverable{
		ID:        existingTaskRetro.ID,
		TaskID:    task.ID,
		Kind:      "retro",
		Title:     "Task Retro",
		Host:      "host-b",
		FilePath:  "/Users/other/.claude/dev-workflow-runs/target-run.retro.md",
		ContentMD: "# Stale content",
		UpdatedAt: now.Add(-10 * time.Minute),
	}
	changed, err := db.UpsertTaskDeliverableLWW(stalePeer, true)
	if err != nil || changed {
		t.Fatalf("expected stale peer sync to be ignored, got changed=%v err=%v", changed, err)
	}
	stillActive, err := db.GetTaskDeliverableByID(standalone.ID)
	if err != nil || stillActive == nil {
		t.Fatalf("stale peer sync wiped standalone retro: got %+v err=%v", stillActive, err)
	}

	// (a2) Tombstoned peer sync (DeletedAt != nil) must NOT wipe the active standalone retro
	delTime := now.Add(5 * time.Minute)
	tombstonePeer := &TaskDeliverable{
		ID:        existingTaskRetro.ID,
		TaskID:    task.ID,
		Kind:      "retro",
		Title:     "Task Retro",
		Host:      "host-b",
		FilePath:  "/Users/other/.claude/dev-workflow-runs/target-run.retro.md",
		UpdatedAt: delTime,
		DeletedAt: &delTime,
	}
	if _, err := db.UpsertTaskDeliverableLWW(tombstonePeer, true); err != nil {
		t.Fatalf("tombstone peer sync failed: %v", err)
	}
	stillActive, err = db.GetTaskDeliverableByID(standalone.ID)
	if err != nil || stillActive == nil {
		t.Fatalf("tombstone peer sync wiped standalone retro: got %+v err=%v", stillActive, err)
	}

	// (a3) Unknown tombstoned peer sync (!rowFound && DeletedAt != nil) must NOT wipe standalone
	unknownTombstone := &TaskDeliverable{
		ID:        "del_unknown_tombstone",
		TaskID:    "task_other_unknown",
		Kind:      "retro",
		Title:     "Unknown Tombstone",
		Host:      "host-b",
		FilePath:  "/Users/other/.claude/dev-workflow-runs/target-run.retro.md",
		UpdatedAt: delTime,
		DeletedAt: &delTime,
	}
	if _, err := db.UpsertTaskDeliverableLWW(unknownTombstone, true); err != nil {
		t.Fatalf("unknown tombstone peer sync failed: %v", err)
	}
	stillActive, err = db.GetTaskDeliverableByID(standalone.ID)
	if err != nil || stillActive == nil {
		t.Fatalf("unknown tombstone peer sync wiped standalone retro: got %+v err=%v", stillActive, err)
	}

	// (b) Attaching a retro with a synthetic non-dev-workflow-runs file_path ending in
	// another workspace's .retro.md basename must NOT wipe the standalone retro.
	task2 := &Task{ID: "task_guard_2", Title: "Synthetic Path Task", GroupName: "Personal", ProjectName: "Other", Status: "IN_PROGRESS"}
	if err := db.CreateTask(task2); err != nil {
		t.Fatalf("CreateTask task2: %v", err)
	}
	synthetic := &TaskDeliverable{
		TaskID:    task2.ID,
		Kind:      "retro",
		Title:     "Synthetic Retro",
		Host:      "host-a",
		FilePath:  "/Users/dev/some-other-workspace/target-run.retro.md",
		ContentMD: "# Synthetic workspace retro",
	}
	if _, err := db.UpsertTaskDeliverableLWW(synthetic, false); err != nil {
		t.Fatalf("upsert synthetic: %v", err)
	}
	stillActive, err = db.GetTaskDeliverableByID(standalone.ID)
	if err != nil || stillActive == nil {
		t.Fatalf("synthetic non-dev-workflow-runs file_path wiped standalone retro: got %+v err=%v", stillActive, err)
	}

	// (c) Local (!isPeerSync) upsert whose task-bound row is unchanged still returns changed=true
	// when a matching standalone duplicate is soft-deleted.
	task3 := &Task{ID: "task_guard_3", Title: "Unchanged Absorb Task", GroupName: "Personal", ProjectName: "Ackbar", Status: "DONE"}
	if err := db.CreateTask(task3); err != nil {
		t.Fatalf("CreateTask task3: %v", err)
	}
	wfPath := "/Users/dev/.claude/dev-workflow-runs/unchanged-absorb.retro.md"
	bound := &TaskDeliverable{
		TaskID:    task3.ID,
		Kind:      "retro",
		Title:     "Retrospective",
		Host:      "host-a",
		FilePath:  wfPath,
		ContentMD: "# Identical content",
	}
	if _, err := db.UpsertTaskDeliverableLWW(bound, false); err != nil {
		t.Fatalf("upsert bound: %v", err)
	}
	// Insert a standalone duplicate with matching dev-workflow-runs path
	dupStandalone := &TaskDeliverable{
		TaskID:    "",
		Kind:      "retro",
		Title:     "Standalone Dup",
		Host:      "host-a",
		FilePath:  wfPath,
		ContentMD: "# Standalone dup",
	}
	if _, err := db.UpsertTaskDeliverableLWW(dupStandalone, false); err != nil {
		t.Fatalf("upsert dupStandalone: %v", err)
	}
	reBound := &TaskDeliverable{
		TaskID:    task3.ID,
		Kind:      "retro",
		Title:     "Retrospective",
		Host:      "host-a",
		FilePath:  wfPath,
		ContentMD: "# Identical content",
	}
	changed, err = db.UpsertTaskDeliverableLWW(reBound, false)
	if err != nil {
		t.Fatalf("re-upsert bound: %v", err)
	}
	if !changed {
		t.Errorf("expected changed=true when matching standalone duplicate was soft-deleted")
	}
	gone, _ := db.GetTaskDeliverableByID(dupStandalone.ID)
	if gone != nil {
		t.Errorf("expected standalone duplicate to be soft-deleted, still got %+v", gone)
	}
}

func TestRetro_DoneTaskWithInlineRetroSkipsStandaloneDuplicate(t *testing.T) {
	tempHome := t.TempDir()
	runsDir := filepath.Join(tempHome, ".claude", "dev-workflow-runs")
	if err := os.MkdirAll(runsDir, 0755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}

	db, err := InitDB(filepath.Join(t.TempDir(), "done_inline.db"))
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	defer db.Close()

	task := &Task{
		ID:          "task_done_inline_1",
		Title:       "Completed Task With Inline Retro",
		GroupName:   "Personal",
		ProjectName: "Ackbar",
		Status:      "DONE",
		Branch:      "feat/done-inline",
	}
	if err := db.CreateTask(task); err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	inlineDel := &TaskDeliverable{
		TaskID:       task.ID,
		Kind:         "retro",
		Title:        "Inline Retro",
		Host:         "host-a",
		ContentMD:    "# Inline Retro\n\nAlready attached inline.",
		MetadataJSON: `{"repo":"Ackbar","tier":"T0"}`,
	}
	if _, err := db.UpsertTaskDeliverableLWW(inlineDel, false); err != nil {
		t.Fatalf("upsert inline retro: %v", err)
	}

	// Write matching sibling .json and .retro.md in dev-workflow-runs
	runJSON := `{"ticket":"task_done_inline_1","repo":"Ackbar","branch":"feat/done-inline","node":"done"}`
	retroMD := "# Retro — Completed Task With Inline Retro (Ackbar, feat/done-inline) — 2026-12-18\n\n- Tier T0, impl_attempts 1\n"
	if err := os.WriteFile(filepath.Join(runsDir, "ackbar-done-inline.json"), []byte(runJSON), 0644); err != nil {
		t.Fatalf("WriteFile json: %v", err)
	}
	if err := os.WriteFile(filepath.Join(runsDir, "ackbar-done-inline.retro.md"), []byte(retroMD), 0644); err != nil {
		t.Fatalf("WriteFile retro: %v", err)
	}

	srv := &Server{db: db, homeDir: tempHome, hostName: "host-a"}
	if err := srv.IngestDevWorkflowRuns(); err != nil {
		t.Fatalf("IngestDevWorkflowRuns: %v", err)
	}

	retros, err := db.ListRetros(RetroFilter{})
	if err != nil {
		t.Fatalf("ListRetros: %v", err)
	}
	if len(retros) != 1 || retros[0].TaskID != task.ID {
		t.Fatalf("expected only the 1 existing task-bound retro (no duplicate standalone row), got %d: %+v", len(retros), retros)
	}
}

func TestRetro_HasUnfilledRetroStubsCodeSpans(t *testing.T) {
	cases := []struct {
		name    string
		content string
		want    bool
	}{
		{
			name:    "unbackticked stub rejected",
			content: "# Retro\n\nSummary: <fill: what happened>\n",
			want:    true,
		},
		{
			name:    "inline backtick stub accepted",
			content: "# Retro\n\nFixed false positive when quoting `<fill:` in markdown.\n",
			want:    false,
		},
		{
			name:    "inline backtick full tag accepted",
			content: "# Retro\n\nTemplate uses `<fill: outcome>` placeholders.\n",
			want:    false,
		},
		{
			name:    "fenced code block stub accepted",
			content: "# Retro\n\nExample template:\n```markdown\nOutcome: <fill: outcome>\n```\nDone.\n",
			want:    false,
		},
		{
			name:    "code span plus unbackticked stub rejected",
			content: "# Retro\n\nQuoted `<fill:` ok, but real <fill: missing> still caught.\n",
			want:    true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := hasUnfilledRetroStubs(tc.content); got != tc.want {
				t.Errorf("hasUnfilledRetroStubs(%q) = %v; want %v", tc.content, got, tc.want)
			}
		})
	}
}
