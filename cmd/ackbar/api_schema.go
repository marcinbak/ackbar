package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"ackbar/internal/schema"
)

func runAPICmd(args []string) {
	os.Exit(executeAPICmd(args, os.Stdout, os.Stderr))
}

func printAPIUsage(w io.Writer) {
	fmt.Fprintln(w, `Usage: ackbar api <subcommand> [flags]

Subcommands:
  schema    Print machine-readable Ackbar CLI, HTTP, and MCP schemas

Flags (ackbar api schema):
  --scope <scope>   Schema scope to emit: all, cli, http, mcp (default "all")
  --pretty          Format JSON output with indentation
  -h, --help        Show this help message`)
}

func executeAPICmd(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printAPIUsage(stderr)
		return 1
	}

	switch args[0] {
	case "help", "-h", "--help":
		printAPIUsage(stdout)
		return 0
	case "schema":
		return executeAPISchemaCmd(args[1:], stdout, stderr)
	default:
		fmt.Fprintf(stderr, "Error: unknown api subcommand %q\n", args[0])
		printAPIUsage(stderr)
		return 1
	}
}

func executeAPISchemaCmd(args []string, stdout, stderr io.Writer) int {
	for _, a := range args {
		if a == "--" {
			break
		}
		if a == "help" || a == "-h" || a == "--help" {
			printAPIUsage(stdout)
			return 0
		}
	}

	fs := flag.NewFlagSet("api schema", flag.ContinueOnError)
	fs.SetOutput(stderr)
	scopeFlag := fs.String("scope", "all", "Schema scope (all, cli, http, mcp)")
	prettyFlag := fs.Bool("pretty", false, "Pretty-print JSON output")

	reordered := reorderFlagsBeforePositional(args, map[string]bool{
		"-scope":  true,
		"--scope": true,
	})
	if err := fs.Parse(reordered); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			printAPIUsage(stdout)
			return 0
		}
		return 1
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "Error: unexpected argument %q\n", fs.Arg(0))
		return 1
	}

	doc, err := schema.Build(*scopeFlag)
	if err != nil {
		fmt.Fprintf(stderr, "Error: %v\n", err)
		return 1
	}

	var payload []byte
	if *prettyFlag {
		payload, err = json.MarshalIndent(doc, "", "  ")
	} else {
		payload, err = json.Marshal(doc)
	}
	if err != nil {
		fmt.Fprintf(stderr, "Error encoding schema: %v\n", err)
		return 1
	}

	_, _ = fmt.Fprintf(stdout, "%s\n", payload)
	return 0
}
