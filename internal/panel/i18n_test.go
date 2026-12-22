package panel

import (
	"go/ast"
	"go/parser"
	"go/token"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/phmotad/fireguild/internal/cards"
	"github.com/phmotad/fireguild/internal/gitevents"
	"github.com/phmotad/fireguild/internal/i18n"
	"github.com/phmotad/fireguild/internal/llm"
)

// panelTexts lists every English text the panel shows: the visible text
// of its templates and the literals its Go code passes as titles and
// messages.
func panelTexts(t *testing.T) []string {
	t.Helper()
	texts, err := i18n.Texts("panel", pageSource, funcs)
	if err != nil {
		t.Fatal(err)
	}
	texts = append(texts, goTexts(t, ".")...)
	// Texts picked from a map before they reach t.
	texts = append(texts, "Approved", "Dismissed", "Approved.", "Dismissed.", "Restored.")
	// The menu's labels, given to list5 in the templates.
	for _, m := range regexp.MustCompile(`list5 \. "[^"]*" "[^"]*" "[^"]*" "([^"]+)"`).FindAllStringSubmatch(pageSource, -1) {
		texts = append(texts, m[1])
	}
	// Literal texts given to T in the templates: {{T "Role of %s" .ID}}.
	for _, m := range regexp.MustCompile(`\{\{T "([^"]+)"`).FindAllStringSubmatch(pageSource, -1) {
		texts = append(texts, m[1])
	}
	// Nouns given to count in the templates: {{count .N "prompt" "prompts"}}.
	for _, m := range regexp.MustCompile(`\{\{count [^ ]+ "([^"]+)" "([^"]+)"`).FindAllStringSubmatch(pageSource, -1) {
		texts = append(texts, m[1], m[2])
	}
	texts = append(texts, rankLists...)
	texts = append(texts, i18n.Formats...)
	texts = append(texts, i18n.Messages...)
	// Texts other packages give the panel to show.
	for _, p := range llm.Presets {
		texts = append(texts, p.Label)
	}
	for _, t := range llm.Tasks {
		texts = append(texts, t.Label)
	}
	for _, s := range gitevents.Setup {
		texts = append(texts, s)
	}
	texts = append(texts, weekdays[:]...)
	for _, w := range editedParts {
		texts = append(texts, w)
	}
	// The labels of database values (format.go).
	for _, group := range labels {
		for _, l := range group {
			texts = append(texts, l)
		}
	}
	return texts
}

// goTexts reads the package's Go files for string literals in the
// arguments that become page text: render's title, done's message,
// fail's title and message, flash's message, list5's label and the
// texts given to t and i18n.T. A fmt.Sprintf there contributes its
// format.
func goTexts(t *testing.T, dir string) []string {
	t.Helper()
	files, _ := filepath.Glob(filepath.Join(dir, "*.go"))
	fset := token.NewFileSet()
	var out []string
	add := func(e ast.Expr) {
		switch e := e.(type) {
		case *ast.BasicLit:
			if e.Kind == token.STRING {
				if s, err := strconv.Unquote(e.Value); err == nil {
					s = strings.TrimPrefix(strings.TrimPrefix(s, "ok:"), "err:")
					if strings.TrimSpace(s) != "" {
						out = append(out, s)
					}
				}
			}
		case *ast.CallExpr:
			if sel, ok := e.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Sprintf" && len(e.Args) > 0 {
				if lit, ok := e.Args[0].(*ast.BasicLit); ok && lit.Kind == token.STRING {
					if s, err := strconv.Unquote(lit.Value); err == nil {
						out = append(out, s)
					}
				}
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
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			name := ""
			switch fn := call.Fun.(type) {
			case *ast.SelectorExpr:
				name = fn.Sel.Name
			case *ast.Ident:
				name = fn.Name
			}
			args := call.Args
			switch {
			case name == "render" && len(args) >= 2:
				add(args[1])
			case name == "done" && len(args) >= 2:
				add(args[1])
			case name == "fail" && len(args) == 5:
				add(args[3])
				add(args[4])
			case name == "flash" && len(args) == 1:
				add(args[0])
			case name == "list5" && len(args) >= 5:
				add(args[4])
			case name == "t" && len(args) >= 1:
				add(args[0])
			case name == "T" && len(args) >= 2:
				add(args[1])
			case name == "New" && len(args) == 1:
				if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
					if id, ok := sel.X.(*ast.Ident); ok && id.Name == "errors" {
						add(args[0])
					}
				}
			}
			return true
		})
	}
	return out
}

// untranslated are texts that read the same in every language.
var untranslated = map[string]bool{
	"FireGuild": true, "superadmin": true, "SKILL.md": true, "OK": true,
}

func TestPortugueseCatalog(t *testing.T) {
	seen := map[string]bool{}
	var missing []string
	for _, s := range panelTexts(t) {
		if seen[s] || untranslated[s] || i18n.Has(i18n.Portuguese, s) {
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
		t.Errorf("%d panel texts have no pt-BR translation in internal/i18n, for example %q", len(missing), missing[:min(5, len(missing))])
	}
}

func TestSetLang(t *testing.T) {
	for _, c := range []struct{ query, lang, to string }{
		{"l=pt-BR&next=/panel/o/acme/memory", "pt-BR", "/panel/o/acme/memory"},
		{"l=en&next=/panel/", "en", "/panel/"},
		{"l=xx&next=/panel/", "en", "/panel/"},
		{"l=pt-BR&next=https://evil.example/", "pt-BR", "/panel/"},
		{"l=pt-BR&next=/panel//evil.example", "pt-BR", "/panel/"},
		{"l=pt-BR&next=/panel/%5Cevil", "pt-BR", "/panel/"},
		{"l=pt-BR&next=/oauth/login", "pt-BR", "/panel/"},
	} {
		w := httptest.NewRecorder()
		setLang(w, httptest.NewRequest("GET", "/panel/lang?"+c.query, nil))
		if got := w.Header().Get("Location"); got != c.to {
			t.Errorf("%s: redirect to %q, want %q", c.query, got, c.to)
		}
		if got := w.Header().Get("Set-Cookie"); !strings.HasPrefix(got, i18n.Cookie+"="+c.lang+";") {
			t.Errorf("%s: cookie %q", c.query, got)
		}
	}
}

func TestPagesInPortuguese(t *testing.T) {
	w := httptest.NewRecorder()
	fail(w, i18n.Portuguese, 404, "Not found", "This project does not exist or you cannot see it.")
	body := w.Body.String()
	for _, want := range []string{`<html lang="pt-BR"`, "Não encontrado", "Este projeto não existe ou você não pode vê-lo."} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q", want)
		}
	}
	if got := w.Header().Get("Content-Language"); got != i18n.Portuguese {
		t.Errorf("Content-Language %q", got)
	}
}

// TestOptionsKeepTheirValue: an <option> without a value submits its text,
// and its text is translated, so a form in Portuguese sent "30 dias" where
// the handler wanted "30d". Every option with fixed text needs a value.
func TestOptionsKeepTheirValue(t *testing.T) {
	for _, m := range regexp.MustCompile(`<option([^>]*)>([^<{]*[A-Za-z][^<{]*)</option>`).FindAllStringSubmatch(pageSource, -1) {
		if !strings.Contains(m[1], "value=") {
			t.Errorf("<option>%s</option> has no value: its translated text would be submitted", m[2])
		}
	}
}

// TestTranslatorSeesEveryAttribute: the translator follows the markup to
// find attribute values, and markup it misreads (an attribute that starts as
// text and ends in an action) made it skip the attributes after it, which
// then showed in English. Every literal placeholder, title, aria-label and
// alt must reach it.
func TestTranslatorSeesEveryAttribute(t *testing.T) {
	texts, err := i18n.Texts("panel", pageSource, funcs)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, s := range texts {
		seen[s] = true
	}
	for _, m := range regexp.MustCompile(`\b(?:placeholder|title|aria-label|alt)="([^"{}]*[A-Za-z][^"{}]*)"`).FindAllStringSubmatch(pageSource, -1) {
		if !seen[strings.TrimSpace(m[1])] {
			t.Errorf("the translator does not see %q", m[1])
		}
	}
}

// A status names one item ("Arquivado"), and the memory filter tabs use the
// same words, so the catalog's single translation of each fits both.
func TestStatusLabelsAreSingular(t *testing.T) {
	for value, want := range map[string]string{"active": "Ativo", "draft": "Rascunho", "archived": "Arquivado"} {
		if got := labelIn("pt-BR", "status", value); got != want {
			t.Errorf("status %s in pt-BR: %q, want %q", value, got, want)
		}
	}
}

// Browsers compile a pattern attribute with the v flag, where a "-" inside
// a class must be escaped; one they cannot compile is ignored, and the
// form is sent unchecked.
func TestPatternsCompileInBrowsers(t *testing.T) {
	found := regexp.MustCompile(`pattern="([^"]*)"`).FindAllStringSubmatch(pageSource, -1)
	if len(found) == 0 {
		t.Fatal("no pattern found: the test looks in the wrong place")
	}
	bare := regexp.MustCompile(`[^\\]-\]`)
	for _, m := range found {
		if bare.MatchString(m[1]) {
			t.Errorf("pattern %q: escape the - at the end of the class", m[1])
		}
		if _, err := regexp.Compile("^(?:" + m[1] + ")$"); err != nil {
			t.Errorf("pattern %q: %v", m[1], err)
		}
	}
}

// Times go through date, which knows the person's time zone and language.
func TestNoRawTimesInTemplates(t *testing.T) {
	if m := regexp.MustCompile(`\.Format "[^"]*"`).FindString(pageSource); m != "" {
		t.Errorf("a template formats a time by itself (%s): use date", m)
	}
}

func TestSmallNumbersInPortuguese(t *testing.T) {
	c := clock{lang: i18n.Portuguese}
	for in, want := range map[float64]string{0: "0,00", 0.0004: "0,0004", 0.01: "0,01", 12.5: "12,50"} {
		if got := c.money(in); got != want {
			t.Errorf("money(%v) = %q, want %q", in, got, want)
		}
	}
	w := cards.Work{Did: []cards.Activity{{Action: "created", Detail: "in Backlog"}, {Action: "moved", Detail: "Backlog → Done", Client: "claude-code"}}}
	if got, want := workSummary(i18n.Portuguese, w), "Criado em Backlog; Movido Backlog → Concluído (via claude-code)"; got != want {
		t.Errorf("work summary %q, want %q", got, want)
	}
	if got, want := sessionTitle(i18n.Portuguese, "claude-code on feat/x"), "claude-code em feat/x"; got != want {
		t.Errorf("session title %q, want %q", got, want)
	}
}
