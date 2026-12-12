package main

import (
	"bytes"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"strings"
	"testing"

	"ackbar/internal/schema"
)

func isOSArgsIndexOne(expr ast.Expr) bool {
	idx, ok := expr.(*ast.IndexExpr)
	if !ok {
		return false
	}
	sel, ok := idx.X.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	pkgIdent, ok := sel.X.(*ast.Ident)
	if !ok || pkgIdent.Name != "os" || sel.Sel.Name != "Args" {
		return false
	}
	lit, ok := idx.Index.(*ast.BasicLit)
	return ok && lit.Kind == token.INT && lit.Value == "1"
}

func extractStringLiteral(expr ast.Expr) (string, bool) {
	lit, ok := expr.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", false
	}
	val, err := strconv.Unquote(lit.Value)
	if err != nil {
		return "", false
	}
	return val, true
}

func TestSchemaCLIDriftPrevention(t *testing.T) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "main.go", nil, 0)
	if err != nil {
		t.Fatalf("failed to parse main.go: %v", err)
	}

	var mainDecl *ast.FuncDecl
	for _, decl := range file.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Name.Name == "main" && fn.Recv == nil {
			mainDecl = fn
			break
		}
	}
	if mainDecl == nil {
		t.Fatal("failed to locate func main() in main.go")
	}

	dispatched := make(map[string]bool)
	ast.Inspect(mainDecl.Body, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.BinaryExpr:
			if node.Op != token.EQL {
				return true
			}
			if isOSArgsIndexOne(node.X) {
				if val, ok := extractStringLiteral(node.Y); ok {
					dispatched[val] = true
				}
			} else if isOSArgsIndexOne(node.Y) {
				if val, ok := extractStringLiteral(node.X); ok {
					dispatched[val] = true
				}
			}
		case *ast.SwitchStmt:
			for _, stmt := range node.Body.List {
				cc, ok := stmt.(*ast.CaseClause)
				if !ok {
					continue
				}
				for _, expr := range cc.List {
					if val, ok := extractStringLiteral(expr); ok && !strings.HasPrefix(val, "-") {
						dispatched[val] = true
					}
				}
			}
		}
		return true
	})

	if len(dispatched) == 0 {
		t.Fatal("parsed zero CLI commands from main.go")
	}

	schemaNames := make(map[string]bool)
	for _, cmd := range schema.CLICommands() {
		if schemaNames[cmd.Name] {
			t.Errorf("duplicate CLI command name %q in schema", cmd.Name)
		}
		schemaNames[cmd.Name] = true
		for _, alias := range cmd.Aliases {
			if schemaNames[alias] {
				t.Errorf("duplicate CLI alias %q in schema", alias)
			}
			schemaNames[alias] = true
		}
	}

	for name := range dispatched {
		if !schemaNames[name] {
			t.Errorf("CLI subcommand %q dispatched in main.go is missing from schema.CLICommands()", name)
		}
	}
	for name := range schemaNames {
		if !dispatched[name] {
			t.Errorf("CLI subcommand/alias %q in schema.CLICommands() is not dispatched in main.go", name)
		}
	}
}

func TestExecuteAPICmd(t *testing.T) {
	var out, errBuf bytes.Buffer

	// 1. Default schema output (compact single-line JSON)
	if code := executeAPICmd([]string{"schema"}, &out, &errBuf); code != 0 {
		t.Fatalf("ackbar api schema: expected exit 0, got %d (stderr=%s)", code, errBuf.String())
	}
	trimmed := strings.TrimSuffix(out.String(), "\n")
	if strings.Contains(trimmed, "\n") {
		t.Fatalf("expected compact single-line JSON without --pretty")
	}
	var doc schema.Document
	if err := json.Unmarshal([]byte(trimmed), &doc); err != nil {
		t.Fatalf("unmarshal schema output: %v", err)
	}
	if doc.SchemaVersion != schema.SchemaVersion || doc.Scope != "all" || len(doc.CLI) == 0 || len(doc.HTTP) == 0 || len(doc.MCP) == 0 {
		t.Fatalf("unexpected schema doc: %+v", doc)
	}

	// 2. --scope mcp --pretty
	out.Reset()
	errBuf.Reset()
	if code := executeAPICmd([]string{"schema", "--scope", "mcp", "--pretty"}, &out, &errBuf); code != 0 {
		t.Fatalf("ackbar api schema --scope mcp --pretty: expected exit 0, got %d (stderr=%s)", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "\n  ") {
		t.Fatalf("expected 2-space indented JSON with --pretty")
	}
	var docMCP schema.Document
	if err := json.Unmarshal(out.Bytes(), &docMCP); err != nil {
		t.Fatalf("unmarshal pretty mcp schema: %v", err)
	}
	if docMCP.Scope != "mcp" || len(docMCP.CLI) != 0 || len(docMCP.HTTP) != 0 || len(docMCP.MCP) == 0 {
		t.Fatalf("unexpected mcp schema doc: %+v", docMCP)
	}

	// 3. Help exits 0
	for _, args := range [][]string{{"help"}, {"--help"}, {"schema", "help"}, {"schema", "--help"}} {
		out.Reset()
		errBuf.Reset()
		if code := executeAPICmd(args, &out, &errBuf); code != 0 {
			t.Errorf("args %v: expected exit 0, got %d", args, code)
		}
	}

	// 4. Error cases exit 1
	for _, args := range [][]string{
		{},
		{"unknown"},
		{"schema", "--scope", "invalid"},
		{"schema", "--scope", "help"},
		{"schema", "--unknown-flag"},
		{"schema", "extra-arg"},
	} {
		out.Reset()
		errBuf.Reset()
		if code := executeAPICmd(args, &out, &errBuf); code != 1 {
			t.Errorf("args %v: expected exit 1, got %d (out=%q err=%q)", args, code, out.String(), errBuf.String())
		}
	}
}
