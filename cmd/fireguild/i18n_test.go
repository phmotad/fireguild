package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/phmotad/fireguild/internal/i18n"
)

// cliTexts lists the texts the CLI translates: the literals given to
// tr, sayln, sayf and errorf.
func cliTexts(t *testing.T) []string {
	t.Helper()
	files, _ := filepath.Glob("*.go")
	fset := token.NewFileSet()
	var out []string
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			id, ok := call.Fun.(*ast.Ident)
			if !ok {
				return true
			}
			i := map[string]int{"tr": 0, "errorf": 0, "sayln": 1, "sayf": 1}
			at, ok := i[id.Name]
			if !ok || len(call.Args) <= at {
				return true
			}
			if lit, ok := call.Args[at].(*ast.BasicLit); ok && lit.Kind == token.STRING {
				if s, err := strconv.Unquote(lit.Value); err == nil {
					out = append(out, s)
				}
			}
			return true
		})
	}
	return out
}

func TestPortugueseCLI(t *testing.T) {
	seen := map[string]bool{}
	var missing []string
	for _, s := range cliTexts(t) {
		if seen[s] || i18n.Has(i18n.Portuguese, s) {
			continue
		}
		seen[s] = true
		missing = append(missing, s)
	}
	sort.Strings(missing)
	if path := os.Getenv("FIREGUILD_I18N_DUMP"); path != "" {
		os.WriteFile(path, []byte(strings.Join(missing, "\n")+"\n"), 0o644)
	}
	if len(missing) > 0 {
		t.Errorf("%d CLI texts have no pt-BR translation in internal/i18n, for example %q", len(missing), missing[:min(5, len(missing))])
	}
	if usagePT == usage {
		t.Error("the pt-BR help is the English one")
	}
}

// The help in Portuguese lists the same commands and flags as in English.
func TestPortugueseHelp(t *testing.T) {
	words := func(s string) []string {
		var out []string
		for _, line := range strings.Split(s, "\n") {
			if f := strings.Fields(line); len(f) >= 2 && f[0] == "fireguild" {
				out = append(out, strings.Join(f[:2], " "))
			}
		}
		return out
	}
	en, pt := words(usage), words(usagePT)
	if strings.Join(en, "|") != strings.Join(pt, "|") {
		t.Errorf("commands differ:\n en %v\n pt %v", en, pt)
	}
}
