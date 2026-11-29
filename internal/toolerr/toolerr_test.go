package toolerr_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"testing"

	"github.com/nlink-jp/mcptool"
)

// fromMCPTool are the codes this package takes from mcptool by name.
var fromMCPTool = map[string]string{
	"CodeInvalidArguments": mcptool.CodeInvalidArguments,
	"CodeMissingArgument":  mcptool.CodeMissingArgument,
}

// Every Code* constant has a value of its own and no two share one: a client
// branches on these strings. The values are read from the source, so a code
// added later is held to it too.
func TestEveryCodeIsDistinct(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "toolerr.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]string{}
	for _, d := range file.Decls {
		g, ok := d.(*ast.GenDecl)
		if !ok || g.Tok != token.CONST {
			continue
		}
		for _, spec := range g.Specs {
			vs := spec.(*ast.ValueSpec)
			for i, n := range vs.Names {
				if len(n.Name) <= 4 || n.Name[:4] != "Code" {
					continue
				}
				if i >= len(vs.Values) {
					t.Fatalf("%s has no value of its own", n.Name)
				}
				var value string
				switch v := vs.Values[i].(type) {
				case *ast.BasicLit:
					if value, err = strconv.Unquote(v.Value); err != nil {
						t.Fatalf("%s: %v", n.Name, err)
					}
				case *ast.SelectorExpr:
					s, ok := fromMCPTool[v.Sel.Name]
					if x, isIdent := v.X.(*ast.Ident); !ok || !isIdent || x.Name != "mcptool" {
						t.Fatalf("%s takes its value from %v, which this test cannot read", n.Name, v)
					}
					value = s
				default:
					t.Fatalf("%s: a value this test cannot read", n.Name)
				}
				if value == "" {
					t.Errorf("%s is empty", n.Name)
				}
				if prev, dup := seen[value]; dup {
					t.Errorf("%s and %s are both %q", prev, n.Name, value)
				}
				seen[value] = n.Name
			}
		}
	}
	if len(seen) < 20 {
		t.Fatalf("read %d codes; the test is watching too little", len(seen))
	}
}
