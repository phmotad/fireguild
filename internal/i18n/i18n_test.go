package i18n

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFromAcceptLanguage(t *testing.T) {
	for header, want := range map[string]string{
		"":                        English,
		"pt-BR,pt;q=0.9,en;q=0.8": Portuguese,
		"pt-PT":                   Portuguese,
		"en-US,en;q=0.9,pt;q=0.8": English,
		"de-DE,de;q=0.9":          English,
		"de,pt;q=0.5":             Portuguese,
		"en;q=0.3, pt-br;q=0.7":   Portuguese,
		"pt;q=bogus,en":           English,
	} {
		if got := FromAcceptLanguage(header); got != want {
			t.Errorf("FromAcceptLanguage(%q) = %q, want %q", header, got, want)
		}
	}
}

func TestPick(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set("Accept-Language", "pt-BR")
	if got := Pick(r); got != Portuguese {
		t.Errorf("header: %q", got)
	}
	r.Header.Set("Cookie", Cookie+"=en")
	if got := Pick(r); got != English {
		t.Errorf("the cookie beats the header: %q", got)
	}
	r.Header.Set("Cookie", Cookie+"=xx")
	if got := Pick(r); got != Portuguese {
		t.Errorf("an unknown cookie is ignored: %q", got)
	}
}

func TestT(t *testing.T) {
	if got := T(Portuguese, "Sign in"); got != "Entrar" {
		t.Errorf("T = %q", got)
	}
	if got := T(Portuguese, "Project %s created.", "site"); got != "Projeto site criado." {
		t.Errorf("T with args = %q", got)
	}
	if got := T(Portuguese, "no such text"); got != "no such text" {
		t.Errorf("a missing text stays in English: %q", got)
	}
	if got := T(Portuguese, "acme"); got != "acme" {
		t.Errorf("a kept text stays as it is: %q", got)
	}
}

func TestParseCatalog(t *testing.T) {
	m := parseCatalog("# comment\r\nHello ⇒ Olá\r\nacme ⇒ =\nno arrow here\n\n")
	if len(m) != 2 || m["Hello"] != "Olá" || m["acme"] != "acme" {
		t.Errorf("parseCatalog = %v", m)
	}
}

func TestCatalogFormats(t *testing.T) {
	// A translation must keep the verbs of its format, in order.
	verbs := func(s string) string {
		var out []string
		for i := 0; i < len(s)-1; i++ {
			if s[i] == '%' {
				j := i + 1
				for j < len(s) && strings.IndexByte(".0123456789+-", s[j]) >= 0 {
					j++
				}
				if j < len(s) {
					out = append(out, s[i:j+1])
				}
				i = j
			}
		}
		return strings.Join(out, " ")
	}
	for en, pt := range portuguese {
		if verbs(en) != verbs(pt) {
			t.Errorf("%q ⇒ %q: verbs %q, want %q", en, pt, verbs(pt), verbs(en))
		}
	}
}

func TestLocalize(t *testing.T) {
	saved := catalogs[Portuguese]
	defer func() { catalogs[Portuguese] = saved }()
	catalogs[Portuguese] = map[string]string{
		"Search": "Buscar", "Find it": "Ache", "Hello": "Olá", "color": "cor", "Left": "Esquerda", "Right": "Direita",
	}
	src := `<style>.Search{color:red}</style><script>var Search = 1</script>` +
		`<p title="Find it" class="Search">Hello</p><input placeholder="Search" value="Search">` +
		`<a title="x {{.X}} Search">Search</a>{{if .X}}Left{{else}}Right{{end}}`
	tpl, err := Localize("t", src, Portuguese, nil)
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	if err := tpl.Execute(&b, map[string]any{"X": true}); err != nil {
		t.Fatal(err)
	}
	got := b.String()
	for _, want := range []string{
		`<style>.Search{color:red}</style>`, `var Search = 1`,
		`<p title="Ache" class="Search">Olá</p>`, `placeholder="Buscar" value="Search"`,
		`title="x true Search">Buscar</a>`, `Esquerda`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	en, err := Localize("t", src, English, nil)
	if err != nil {
		t.Fatal(err)
	}
	b.Reset()
	_ = en.Execute(&b, map[string]any{"X": false})
	if !strings.Contains(b.String(), "<p title=\"Find it\" class=\"Search\">Hello</p>") || !strings.Contains(b.String(), "Right") {
		t.Errorf("English changed:\n%s", b.String())
	}
}

func TestFromEnv(t *testing.T) {
	for _, c := range []struct {
		env  map[string]string
		want string
	}{
		{map[string]string{}, English},
		{map[string]string{"LANG": "pt_BR.UTF-8"}, Portuguese},
		{map[string]string{"LANG": "C.UTF-8"}, English},
		{map[string]string{"LC_ALL": "en_US.UTF-8", "LANG": "pt_BR.UTF-8"}, English},
		{map[string]string{"FIREGUILD_LANG": "pt-BR", "LC_ALL": "en_US.UTF-8"}, Portuguese},
		{map[string]string{"FIREGUILD_LANG": "en", "LANG": "pt_BR"}, English},
	} {
		if got := FromEnv(func(k string) string { return c.env[k] }); got != c.want {
			t.Errorf("FromEnv(%v) = %q, want %q", c.env, got, c.want)
		}
	}
}
