package cmd

import (
	"bytes"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
	"testing"
)

// Chrome is driven one call at a time, and calls sent side by side must wait
// rather than be refused: mcptool's defaults (one worker, a queue of 256;
// pinned in mcptool's own tests), the values this server always ran with
// (ADR-0009). This holds root.go to them — it may set no Workers or
// QueueDepth of its own, in the literal or by a later assignment.
func TestNewServerKeepsTheOneCallAtATimeDefaults(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "root.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	ast.Inspect(file, func(n ast.Node) bool {
		if as, ok := n.(*ast.AssignStmt); ok {
			for _, l := range as.Lhs {
				if sel, ok := l.(*ast.SelectorExpr); ok && (sel.Sel.Name == "Workers" || sel.Sel.Name == "QueueDepth") {
					t.Errorf("root.go assigns .%s; the server assumes mcptool's defaults", sel.Sel.Name)
				}
			}
		}
		lit, ok := n.(*ast.CompositeLit)
		if !ok {
			return true
		}
		sel, ok := lit.Type.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Options" {
			return true
		}
		if x, ok := sel.X.(*ast.Ident); !ok || x.Name != "mcptool" {
			return true
		}
		found = true
		for _, e := range lit.Elts {
			if kv, ok := e.(*ast.KeyValueExpr); ok {
				if k, ok := kv.Key.(*ast.Ident); ok && (k.Name == "Workers" || k.Name == "QueueDepth") {
					t.Errorf("newServer sets mcptool.Options.%s; the server assumes mcptool's defaults", k.Name)
				}
			}
		}
		return true
	})
	if !found {
		t.Fatal("no mcptool.Options literal in root.go; the test is watching nothing")
	}
}

type brokenStdin struct{}

func (brokenStdin) Read([]byte) (int, error) { return 0, errors.New("broken stdin") }

// The server's stderr logger is the one mcptool writes to: a protocol
// warning lands there, not on stdout.
func TestTheServerLogsToStderr(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	var stdout, stderr bytes.Buffer
	_ = Run(nil, brokenStdin{}, &stdout, &stderr)
	if !strings.Contains(stderr.String(), "reading stdin failed") {
		t.Errorf("stderr = %q, want the protocol layer's warning", stderr.String())
	}
	if stdout.Len() != 0 {
		t.Errorf("stdout carries %q; MCP owns stdout", stdout.String())
	}
}
