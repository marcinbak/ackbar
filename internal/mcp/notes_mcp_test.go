package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCreateNoteMCP_RegistrationAndExecution(t *testing.T) {
	var createTool *Tool
	for _, tool := range GetRegisteredTools() {
		if tool.Name == "create_note" {
			tc := tool
			createTool = &tc
			break
		}
	}
	if createTool == nil {
		t.Fatal("expected create_note tool to be registered")
	}
	if !strings.Contains(createTool.Description, "ONLY call this tool when the user explicitly asks to create or save a note.") ||
		!strings.Contains(createTool.Description, "Never create notes proactively, automatically, or as a side effect of other tasks.") {
		t.Fatalf("create_note description missing explicit-only guardrail: %q", createTool.Description)
	}
	for _, prop := range []string{"title", "body", "kind", "items", "color", "pinned", "workspace_id", "project_id", "project_node_path"} {
		if _, ok := createTool.InputSchema.Properties[prop]; !ok {
			t.Errorf("expected property %q in create_note schema", prop)
		}
	}

	var lastNotePayload map[string]any
	workspacesFixture := []map[string]any{
		{
			"id":   "ws_personal",
			"name": "Personal",
			"projects": []any{
				map[string]any{
					"id":           "prj_ackbar",
					"workspace_id": "ws_personal",
					"name":         "Ackbar",
					"subprojects": []any{
						map[string]any{"id": "sub_web", "project_id": "prj_ackbar", "name": "web"},
					},
				},
				map[string]any{
					"id":           "prj_shared_p",
					"workspace_id": "ws_personal",
					"name":         "SharedApp",
				},
			},
		},
		{
			"id":   "ws_work",
			"name": "Work",
			"projects": []any{
				map[string]any{
					"id":           "prj_ngl",
					"workspace_id": "ws_work",
					"name":         "NGL",
					"subprojects": []any{
						map[string]any{"id": "sub_ios", "project_id": "prj_ngl", "name": "ngl-ios"},
					},
				},
				map[string]any{
					"id":           "prj_shared_w",
					"workspace_id": "ws_work",
					"name":         "SharedApp",
				},
			},
		},
	}

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v1/workspaces" && r.Method == http.MethodGet {
			_ = json.NewEncoder(w).Encode(workspacesFixture)
			return
		}
		if r.URL.Path == "/v1/notes" && r.Method == http.MethodPost {
			_ = json.NewDecoder(r.Body).Decode(&lastNotePayload)
			resp := make(map[string]any, len(lastNotePayload)+1)
			for k, v := range lastNotePayload {
				resp[k] = v
			}
			resp["id"] = "note-created-1"
			_ = json.NewEncoder(w).Encode(resp)
			return
		}
		http.Error(w, "unexpected path: "+r.URL.Path, http.StatusNotFound)
	}))
	defer ts.Close()

	client := &DaemonClient{BaseURL: ts.URL, HTTPClient: ts.Client()}
	ctx := context.Background()

	t.Run("empty content validation error", func(t *testing.T) {
		cases := []struct {
			name string
			args map[string]any
		}{
			{
				name: "all empty",
				args: map[string]any{
					"title": "   ",
					"body":  "",
					"items": []any{},
				},
			},
			{
				name: "text kind with items only",
				args: map[string]any{
					"kind":  "text",
					"items": []any{"x"},
				},
			},
			{
				name: "checklist kind with body only",
				args: map[string]any{
					"kind": "checklist",
					"body": "x",
				},
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				res, err := ExecuteTool(ctx, client, "create_note", tc.args)
				if err != nil {
					t.Fatalf("unexpected Go error: %v", err)
				}
				if !res.IsError {
					t.Fatalf("expected error for %s, got %+v", tc.name, res)
				}
			})
		}
	})

	t.Run("text note creation with project_id passthrough", func(t *testing.T) {
		lastNotePayload = nil
		res, err := ExecuteTool(ctx, client, "create_note", map[string]any{
			"title":      "Deploy steps",
			"body":       "Run verify-t0 before PR",
			"color":      "blue",
			"pinned":     true,
			"project_id": "prj_ackbar",
		})
		if err != nil || res.IsError {
			t.Fatalf("create_note text failed: err=%v res=%+v", err, res)
		}
		if lastNotePayload["kind"] != "text" || lastNotePayload["project_id"] != "prj_ackbar" || lastNotePayload["pinned"] != true {
			t.Fatalf("unexpected payload: %+v", lastNotePayload)
		}
		if !strings.Contains(res.Content[0].Text, "note-created-1") {
			t.Fatalf("expected JSON note response, got %s", res.Content[0].Text)
		}
	})

	t.Run("checklist note defaults kind when omitted and parses strings and objects", func(t *testing.T) {
		lastNotePayload = nil
		res, err := ExecuteTool(ctx, client, "create_note", map[string]any{
			"title": "Groceries",
			"items": []any{
				"Milk",
				map[string]any{"text": "Coffee", "checked": true},
			},
		})
		if err != nil || res.IsError {
			t.Fatalf("create_note checklist failed: err=%v res=%+v", err, res)
		}
		if lastNotePayload["kind"] != "checklist" {
			t.Fatalf("expected defaulted kind=checklist, got %v", lastNotePayload["kind"])
		}
		items, ok := lastNotePayload["items"].([]any)
		if !ok || len(items) != 2 {
			t.Fatalf("expected 2 items, got %+v", lastNotePayload["items"])
		}
		first := items[0].(map[string]any)
		second := items[1].(map[string]any)
		if first["text"] != "Milk" || first["checked"] != false || second["text"] != "Coffee" || second["checked"] != true {
			t.Fatalf("unexpected parsed items: %+v", items)
		}
	})

	t.Run("project_node_path resolves Workspace/Project case-insensitively", func(t *testing.T) {
		lastNotePayload = nil
		res, err := ExecuteTool(ctx, client, "create_note", map[string]any{
			"body":              "Remember SSH config",
			"project_node_path": "personal/ackbar",
		})
		if err != nil || res.IsError {
			t.Fatalf("Workspace/Project failed: err=%v res=%+v", err, res)
		}
		if lastNotePayload["workspace_id"] != "ws_personal" || lastNotePayload["project_id"] != "prj_ackbar" {
			t.Fatalf("expected ws_personal/prj_ackbar, got %+v", lastNotePayload)
		}
	})

	t.Run("project_node_path resolves Workspace/Project/Subproject to parent project", func(t *testing.T) {
		lastNotePayload = nil
		res, err := ExecuteTool(ctx, client, "create_note", map[string]any{
			"body":              "iOS build fix",
			"project_node_path": "Work/NGL/ngl-ios",
		})
		if err != nil || res.IsError {
			t.Fatalf("Workspace/Project/Subproject failed: err=%v res=%+v", err, res)
		}
		if lastNotePayload["workspace_id"] != "ws_work" || lastNotePayload["project_id"] != "prj_ngl" {
			t.Fatalf("expected ws_work/prj_ngl, got %+v", lastNotePayload)
		}
	})

	t.Run("project_node_path resolves unique single-segment Project", func(t *testing.T) {
		lastNotePayload = nil
		res, err := ExecuteTool(ctx, client, "create_note", map[string]any{
			"body":              "Release note",
			"project_node_path": "ackbar",
		})
		if err != nil || res.IsError {
			t.Fatalf("unique project failed: err=%v res=%+v", err, res)
		}
		if lastNotePayload["workspace_id"] != "ws_personal" || lastNotePayload["project_id"] != "prj_ackbar" {
			t.Fatalf("expected ws_personal/prj_ackbar, got %+v", lastNotePayload)
		}
	})

	t.Run("project_node_path ambiguous single-segment error lists matches and guidance", func(t *testing.T) {
		res, err := ExecuteTool(ctx, client, "create_note", map[string]any{
			"body":              "Ambiguous note",
			"project_node_path": "SharedApp",
		})
		if err != nil {
			t.Fatalf("unexpected Go error: %v", err)
		}
		if !res.IsError {
			t.Fatalf("expected error for ambiguous project, got %+v", res)
		}
		txt := res.Content[0].Text
		if !strings.Contains(txt, "Personal/SharedApp") || !strings.Contains(txt, "Work/SharedApp") || !strings.Contains(txt, "workspace_id") {
			t.Fatalf("expected matches and guidance in error, got %q", txt)
		}

		// Disambiguating with workspace_id succeeds.
		lastNotePayload = nil
		res2, err := ExecuteTool(ctx, client, "create_note", map[string]any{
			"body":              "Scoped note",
			"workspace_id":      "ws_work",
			"project_node_path": "SharedApp",
		})
		if err != nil || res2.IsError {
			t.Fatalf("expected disambiguated project to succeed, err=%v res=%+v", err, res2)
		}
		if lastNotePayload["workspace_id"] != "ws_work" || lastNotePayload["project_id"] != "prj_shared_w" {
			t.Fatalf("unexpected scoped payload: %+v", lastNotePayload)
		}
	})

	t.Run("project_node_path workspace mismatch and unknown project errors", func(t *testing.T) {
		resMismatch, err := ExecuteTool(ctx, client, "create_note", map[string]any{
			"body":              "Mismatch",
			"workspace_id":      "ws_work",
			"project_node_path": "Personal/Ackbar",
		})
		if err != nil || !resMismatch.IsError {
			t.Fatalf("expected mismatch error, err=%v res=%+v", err, resMismatch)
		}

		resUnknown, err := ExecuteTool(ctx, client, "create_note", map[string]any{
			"body":              "Unknown",
			"project_node_path": "NoSuchProject",
		})
		if err != nil || !resUnknown.IsError || !strings.Contains(resUnknown.Content[0].Text, "list_workspaces") {
			t.Fatalf("expected unknown error mentioning list_workspaces, err=%v res=%+v", err, resUnknown)
		}
	})
}
