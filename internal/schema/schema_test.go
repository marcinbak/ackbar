package schema

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"ackbar/internal/mcp"
	"ackbar/internal/testutil"
	"ackbar/internal/version"
)

func TestMain(m *testing.M) {
	testutil.RunIsolatedTestMain(m)
}

func TestBuildScopesAndErrors(t *testing.T) {
	docAll, err := Build("")
	if err != nil {
		t.Fatalf("Build(\"\") error: %v", err)
	}
	if docAll.SchemaVersion != SchemaVersion {
		t.Errorf("expected SchemaVersion %q, got %q", SchemaVersion, docAll.SchemaVersion)
	}
	if docAll.AppVersion != version.Version {
		t.Errorf("expected AppVersion %q, got %q", version.Version, docAll.AppVersion)
	}
	if docAll.Scope != "all" {
		t.Errorf("expected normalized scope 'all', got %q", docAll.Scope)
	}
	if len(docAll.CLI) == 0 || len(docAll.HTTP) == 0 || len(docAll.MCP) == 0 {
		t.Fatalf("expected non-empty cli, http, mcp in 'all' scope: cli=%d http=%d mcp=%d", len(docAll.CLI), len(docAll.HTTP), len(docAll.MCP))
	}

	docCLI, err := Build("cli")
	if err != nil || docCLI.Scope != "cli" || len(docCLI.CLI) == 0 || len(docCLI.HTTP) != 0 || len(docCLI.MCP) != 0 {
		t.Fatalf("unexpected cli scope result: err=%v doc=%+v", err, docCLI)
	}

	docHTTP, err := Build("HTTP")
	if err != nil || docHTTP.Scope != "http" || len(docHTTP.HTTP) == 0 || len(docHTTP.CLI) != 0 || len(docHTTP.MCP) != 0 {
		t.Fatalf("unexpected http scope result: err=%v doc=%+v", err, docHTTP)
	}

	docMCP, err := Build("mcp")
	if err != nil || docMCP.Scope != "mcp" || len(docMCP.MCP) == 0 || len(docMCP.CLI) != 0 || len(docMCP.HTTP) != 0 {
		t.Fatalf("unexpected mcp scope result: err=%v doc=%+v", err, docMCP)
	}

	if _, err := Build("bogus"); err == nil {
		t.Fatal("expected error for invalid scope")
	}
}

func TestBuildJSONDeterminismAndMCPParity(t *testing.T) {
	d1, err := Build("all")
	if err != nil {
		t.Fatalf("Build 1: %v", err)
	}
	d2, err := Build("all")
	if err != nil {
		t.Fatalf("Build 2: %v", err)
	}

	b1, err := json.Marshal(d1)
	if err != nil {
		t.Fatalf("marshal 1: %v", err)
	}
	b2, err := json.Marshal(d2)
	if err != nil {
		t.Fatalf("marshal 2: %v", err)
	}
	if !bytes.Equal(b1, b2) {
		t.Fatal("expected deterministic JSON output across Build calls")
	}

	regTools := mcp.GetRegisteredTools()
	if len(d1.MCP) != len(regTools) {
		t.Fatalf("expected MCP tool count %d, got %d", len(regTools), len(d1.MCP))
	}
	foundWait := false
	for i := range regTools {
		if d1.MCP[i].Name != regTools[i].Name {
			t.Errorf("MCP tool mismatch at index %d: %q != %q", i, d1.MCP[i].Name, regTools[i].Name)
		}
		if regTools[i].Name == "wait_for_session" {
			foundWait = true
		}
	}
	if !foundWait {
		t.Fatal("expected wait_for_session in schema MCP tools")
	}
}

func TestSchemaHasNoDuplicates(t *testing.T) {
	seenCLI := make(map[string]bool)
	for _, cmd := range CLICommands() {
		if cmd.Name == "" || cmd.Description == "" {
			t.Errorf("CLI command missing name or description: %+v", cmd)
		}
		if seenCLI[cmd.Name] {
			t.Errorf("duplicate CLI command name %q", cmd.Name)
		}
		seenCLI[cmd.Name] = true
		for _, alias := range cmd.Aliases {
			if seenCLI[alias] {
				t.Errorf("duplicate CLI command alias %q", alias)
			}
			seenCLI[alias] = true
		}
	}

	seenHTTP := make(map[string]bool)
	for _, ep := range HTTPEndpoints() {
		if ep.Pattern == "" || len(ep.Methods) == 0 || ep.Description == "" {
			t.Errorf("HTTP endpoint missing required metadata: %+v", ep)
		}
		if seenHTTP[ep.Pattern] {
			t.Errorf("duplicate HTTP endpoint pattern %q", ep.Pattern)
		}
		seenHTTP[ep.Pattern] = true
		if ep.Pattern == "/v1/sessions/" && strings.Join(ep.Methods, ",") != "GET,POST,PATCH" {
			t.Errorf("expected /v1/sessions/ methods [GET POST PATCH], got %v", ep.Methods)
		}
		if ep.Pattern == "/v1/sessions/control" && strings.Contains(strings.ToLower(ep.Description), "pin") {
			t.Errorf("unexpected unsupported 'pin' action in /v1/sessions/control description: %q", ep.Description)
		}
	}
}
