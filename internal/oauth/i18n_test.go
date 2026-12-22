package oauth

import (
	"go/ast"
	"go/parser"
	"go/token"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/phmotad/fireguild/internal/i18n"
	"github.com/phmotad/fireguild/internal/identity"
	"github.com/phmotad/fireguild/internal/store"
)

// oauthTexts lists the English texts of the sign-in pages: their
// templates, the literals the Go code shows on them, and the store errors
// that reach a person.
func oauthTexts(t *testing.T) []string {
	t.Helper()
	texts, err := i18n.Texts("layout", pageSource, funcs)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range scopeHelp {
		texts = append(texts, v)
	}
	texts = append(texts, store.ErrBadLogin.Error(), "this link is invalid, used or expired; ask an admin for a new one",
		"the password needs at least "+strconv.Itoa(store.MinPasswordLength)+" characters")
	files, _ := filepath.Glob("*.go")
	fset := token.NewFileSet()
	add := func(e ast.Expr) {
		if lit, ok := e.(*ast.BasicLit); ok && lit.Kind == token.STRING {
			if s, err := strconv.Unquote(lit.Value); err == nil && strings.TrimSpace(s) != "" {
				texts = append(texts, s)
			}
		}
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.FuncDecl:
				if n.Name.Name == "checkRequest" {
					ast.Inspect(n.Body, func(m ast.Node) bool {
						if ret, ok := m.(*ast.ReturnStmt); ok && len(ret.Results) == 4 {
							add(ret.Results[1])
							add(ret.Results[2])
						}
						return true
					})
				}
			case *ast.KeyValueExpr:
				if k, ok := n.Key.(*ast.BasicLit); ok && (k.Value == `"Title"` || k.Value == `"LinkText"`) {
					add(n.Value)
				}
			case *ast.CallExpr:
				name := ""
				switch fn := n.Fun.(type) {
				case *ast.SelectorExpr:
					name = fn.Sel.Name
				case *ast.Ident:
					name = fn.Name
				}
				switch a := n.Args; {
				case name == "message" && len(a) == 5:
					add(a[3])
					add(a[4])
				case (name == "showLogin" || name == "showConsent") && len(a) >= 5:
					add(a[len(a)-2])
					add(a[len(a)-1])
				case name == "again" && len(a) == 1:
					add(a[0])
				case name == "T" && len(a) >= 2:
					add(a[1])
				}
			}
			return true
		})
	}
	return texts
}

func TestPortugueseSignIn(t *testing.T) {
	keep := map[string]bool{"FireGuild": true}
	seen := map[string]bool{}
	var missing []string
	for _, s := range oauthTexts(t) {
		if seen[s] || keep[s] || i18n.Has(i18n.Portuguese, s) {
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
		t.Errorf("%d sign-in texts have no pt-BR translation in internal/i18n, for example %q", len(missing), missing[:min(5, len(missing))])
	}
}

func TestSignInLanguage(t *testing.T) {
	for _, c := range []struct{ accept, want, text string }{
		{"pt-BR,pt;q=0.9,en;q=0.8", "pt-BR", "Entrar"},
		{"en-US,en;q=0.9", "en", "Sign in"},
		{"", "en", "Sign in"},
	} {
		r := httptest.NewRequest("GET", "/oauth/login", nil)
		if c.accept != "" {
			r.Header.Set("Accept-Language", c.accept)
		}
		w := httptest.NewRecorder()
		render(w, r, 200, "login", map[string]any{"Title": "Sign in"})
		body := w.Body.String()
		if got := w.Header().Get("Content-Language"); got != c.want {
			t.Errorf("%q: Content-Language %q, want %q", c.accept, got, c.want)
		}
		if !strings.Contains(body, `<html lang="`+c.want+`">`) || !strings.Contains(body, "<h1>"+c.text+"</h1>") {
			t.Errorf("%q: page not in %s:\n%s", c.accept, c.want, body[:min(400, len(body))])
		}
	}
}

// Every scope a person can grant has a line on the consent page that says
// what it allows.
func TestEveryScopeHasHelp(t *testing.T) {
	for _, sc := range identity.AllScopes {
		if strings.TrimSpace(scopeHelp[sc]) == "" {
			t.Errorf("scope %s has no help text on the consent page", sc)
		}
	}
}
