package daemon

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	apischema "ackbar/internal/schema"
)

func TestSchemaHTTPDriftPrevention(t *testing.T) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "server.go", nil, 0)
	if err != nil {
		t.Fatalf("failed to parse server.go: %v", err)
	}

	var muxDecl *ast.FuncDecl
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "Mux" || fn.Recv == nil || len(fn.Recv.List) == 0 {
			continue
		}
		if star, ok := fn.Recv.List[0].Type.(*ast.StarExpr); ok {
			if ident, ok := star.X.(*ast.Ident); ok && ident.Name == "Server" {
				muxDecl = fn
				break
			}
		}
	}
	if muxDecl == nil {
		t.Fatal("failed to locate (*Server).Mux() in server.go")
	}

	muxPatterns := make(map[string]bool)
	ast.Inspect(muxDecl.Body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) < 1 {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "HandleFunc" {
			return true
		}
		recv, ok := sel.X.(*ast.Ident)
		if !ok || recv.Name != "mux" {
			return true
		}
		lit, ok := call.Args[0].(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			t.Errorf("non-literal pattern passed to mux.HandleFunc at line %d", fset.Position(call.Pos()).Line)
			return true
		}
		pat, err := strconv.Unquote(lit.Value)
		if err != nil {
			t.Errorf("unquote pattern %s: %v", lit.Value, err)
			return true
		}
		if muxPatterns[pat] {
			t.Errorf("duplicate mux.HandleFunc pattern in server.go: %q", pat)
		}
		muxPatterns[pat] = true
		return true
	})

	if len(muxPatterns) == 0 {
		t.Fatal("parsed zero mux.HandleFunc routes from (*Server).Mux()")
	}

	schemaEndpoints := apischema.HTTPEndpoints()
	schemaPatterns := make(map[string]bool, len(schemaEndpoints))
	for _, ep := range schemaEndpoints {
		if schemaPatterns[ep.Pattern] {
			t.Errorf("duplicate pattern in schema.HTTPEndpoints(): %q", ep.Pattern)
		}
		schemaPatterns[ep.Pattern] = true
	}

	for pat := range muxPatterns {
		if !schemaPatterns[pat] {
			t.Errorf("route %q registered in (*Server).Mux() is missing from schema.HTTPEndpoints()", pat)
		}
	}
	for pat := range schemaPatterns {
		if !muxPatterns[pat] {
			t.Errorf("route %q in schema.HTTPEndpoints() is not registered in (*Server).Mux()", pat)
		}
	}
}

func TestHandleSchema_EndpointsAndAuth(t *testing.T) {
	t.Setenv("ACKBAR_TOKEN", "")
	db, err := InitDB(filepath.Join(t.TempDir(), "schema-test.db"))
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	defer db.Close()

	srv := NewServer(db)
	srv.SetToken("")
	handler := srv.Mux()

	// 1. Default 200 OK (scope=all)
	req := httptest.NewRequest(http.MethodGet, "/v1/schema", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /v1/schema: expected 200, got %d (%s)", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "application/json") {
		t.Errorf("expected application/json Content-Type, got %q", ct)
	}
	var docAll apischema.Document
	if err := json.Unmarshal(rec.Body.Bytes(), &docAll); err != nil {
		t.Fatalf("unmarshal /v1/schema: %v", err)
	}
	if docAll.SchemaVersion != apischema.SchemaVersion || docAll.Scope != "all" {
		t.Fatalf("unexpected metadata: %+v", docAll)
	}
	if len(docAll.CLI) == 0 || len(docAll.HTTP) == 0 || len(docAll.MCP) == 0 {
		t.Fatalf("expected non-empty cli/http/mcp sections")
	}

	// 2. Scope filtering (mcp) and pretty=true
	reqPretty := httptest.NewRequest(http.MethodGet, "/v1/schema?scope=mcp&pretty=true", nil)
	recPretty := httptest.NewRecorder()
	handler.ServeHTTP(recPretty, reqPretty)
	if recPretty.Code != http.StatusOK {
		t.Fatalf("GET /v1/schema?scope=mcp&pretty=true: expected 200, got %d", recPretty.Code)
	}
	if !strings.Contains(recPretty.Body.String(), "\n  ") {
		t.Errorf("expected pretty-printed JSON with 2-space indent, got %q", recPretty.Body.String())
	}
	var docMCP apischema.Document
	if err := json.Unmarshal(recPretty.Body.Bytes(), &docMCP); err != nil {
		t.Fatalf("unmarshal mcp schema: %v", err)
	}
	if docMCP.Scope != "mcp" || len(docMCP.CLI) != 0 || len(docMCP.HTTP) != 0 || len(docMCP.MCP) == 0 {
		t.Fatalf("unexpected mcp scope document: %+v", docMCP)
	}

	// 3. Invalid scope -> 400
	reqBadScope := httptest.NewRequest(http.MethodGet, "/v1/schema?scope=nope", nil)
	recBadScope := httptest.NewRecorder()
	handler.ServeHTTP(recBadScope, reqBadScope)
	if recBadScope.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid scope, got %d", recBadScope.Code)
	}

	// 4. Non-GET -> 405
	reqPost := httptest.NewRequest(http.MethodPost, "/v1/schema", nil)
	recPost := httptest.NewRecorder()
	handler.ServeHTTP(recPost, reqPost)
	if recPost.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 for POST /v1/schema, got %d", recPost.Code)
	}

	// 5. Auth middleware enforcement
	srv.SetToken("secret-schema-tok")
	handlerAuth := srv.Mux()

	recNoAuth := httptest.NewRecorder()
	handlerAuth.ServeHTTP(recNoAuth, httptest.NewRequest(http.MethodGet, "/v1/schema", nil))
	if recNoAuth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", recNoAuth.Code)
	}

	reqWithAuth := httptest.NewRequest(http.MethodGet, "/v1/schema?scope=cli", nil)
	reqWithAuth.Header.Set("Authorization", "Bearer secret-schema-tok")
	recWithAuth := httptest.NewRecorder()
	handlerAuth.ServeHTTP(recWithAuth, reqWithAuth)
	if recWithAuth.Code != http.StatusOK {
		t.Fatalf("expected 200 with bearer token, got %d (%s)", recWithAuth.Code, recWithAuth.Body.String())
	}
}
