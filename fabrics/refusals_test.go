// SPDX-License-Identifier: BSD-3-Clause

package fabrics

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// A refusal without a word would be told as no answer, by which the fault may be there.
func TestEachRefusalHasAWord(t *testing.T) {
	out, err := exec.CommandContext(t.Context(), "go", "list", "-m", "-f", "{{.Dir}}", "github.com/sineferro/flightpath").Output()
	if err != nil {
		t.Fatal(err)
	}
	module := strings.TrimSpace(string(out))
	have := selected(t, "fabrics.go")
	for pkg, others := range map[string][]string{ // the errors that no fault is refused with
		"fabric":  {"ErrNoCable", "ErrNoEnclosure", "ErrTaken", "ErrQuality", "ErrOther", "ErrNoLimit"},
		"network": {"ErrFailed", "ErrKept", "ErrPanic", "ErrEnded", "ErrExposed"},
	} {
		files, err := filepath.Glob(filepath.Join(module, pkg, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		var all []string
		for _, file := range files {
			if !strings.HasSuffix(file, "_test.go") {
				all = append(all, declared(t, file)...)
			}
		}
		for _, name := range all {
			if has := slices.Contains(have, pkg+"."+name); has == slices.Contains(others, name) {
				t.Errorf("%s.%s has a word: %v", pkg, name, has)
			}
		}
		for _, name := range others {
			if !slices.Contains(all, name) {
				t.Errorf("there is no %s.%s", pkg, name)
			}
		}
	}
}

func syntaxOf(t *testing.T, file string) *ast.File {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// declared is the exported errors of a file.
func declared(t *testing.T, file string) (names []string) {
	t.Helper()
	for _, d := range syntaxOf(t, file).Decls {
		if vars, is := d.(*ast.GenDecl); is && vars.Tok == token.VAR {
			for _, spec := range vars.Specs {
				for _, name := range spec.(*ast.ValueSpec).Names {
					if strings.HasPrefix(name.Name, "Err") {
						names = append(names, name.Name)
					}
				}
			}
		}
	}
	return names
}

// selected is the keys of refusals, as fabric.ErrKind.
func selected(t *testing.T, file string) (names []string) {
	t.Helper()
	ast.Inspect(syntaxOf(t, file), func(n ast.Node) bool {
		if v, is := n.(*ast.ValueSpec); !is || v.Names[0].Name != "refusals" {
			return true
		}
		for _, e := range n.(*ast.ValueSpec).Values[0].(*ast.CompositeLit).Elts {
			key := e.(*ast.KeyValueExpr).Key.(*ast.SelectorExpr)
			names = append(names, key.X.(*ast.Ident).Name+"."+key.Sel.Name)
		}
		return false
	})
	return names
}
