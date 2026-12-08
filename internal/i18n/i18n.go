// Package i18n translates FireGuild's web pages and messages. English is
// the source language: each catalog maps an English text to its
// translation, and a text missing from a catalog stays in English.
//
// Pages are translated once, when their templates are parsed: Localize
// rewrites the visible text of a template set (text between tags and the
// placeholder, title, aria-label and alt attributes), so rendering costs
// nothing extra. Texts that come from Go code go through T.
package i18n

import (
	"fmt"
	"html/template"
	"net/http"
	"strings"
	"text/template/parse"
)

// The languages FireGuild speaks. English is the default.
const (
	English    = "en"
	Portuguese = "pt-BR"
)

// Langs lists the languages in the order the panel offers them.
var Langs = []string{English, Portuguese}

// Names are each language's name in itself.
var Names = map[string]string{English: "English", Portuguese: "Português"}

// Cookie is where a person's choice of language is kept.
const Cookie = "fireguild_lang"

var catalogs = map[string]map[string]string{Portuguese: portuguese}

// Supported says whether lang is one of Langs.
func Supported(lang string) bool { return lang == English || catalogs[lang] != nil }

// T translates an English text, formatting it with args when there are
// any. A text the catalog does not have stays in English.
func T(lang, text string, args ...any) string {
	if tr, ok := catalogs[lang][text]; ok && tr != "" {
		text = tr
	}
	if len(args) > 0 {
		return fmt.Sprintf(text, args...)
	}
	return text
}

// Has says whether the catalog of lang translates text.
func Has(lang, text string) bool {
	_, ok := catalogs[lang][text]
	return ok
}

// Pick chooses the language for a request: the person's choice in the
// cookie, then the browser's Accept-Language, then English.
func Pick(r *http.Request) string {
	if c, err := r.Cookie(Cookie); err == nil && Supported(c.Value) {
		return c.Value
	}
	return FromAcceptLanguage(r.Header.Get("Accept-Language"))
}

// FromAcceptLanguage picks the supported language the header prefers.
// Any Portuguese (pt, pt-PT) gets pt-BR, the only Portuguese there is.
func FromAcceptLanguage(header string) string {
	best, bestQ := English, -1.0
	for _, part := range strings.Split(header, ",") {
		tag, params, _ := strings.Cut(strings.TrimSpace(part), ";")
		q := 1.0
		if v, ok := strings.CutPrefix(strings.TrimSpace(params), "q="); ok {
			if _, err := fmt.Sscanf(v, "%g", &q); err != nil {
				continue
			}
		}
		var lang string
		switch base, _, _ := strings.Cut(strings.ToLower(tag), "-"); base {
		case "pt":
			lang = Portuguese
		case "en":
			lang = English
		default:
			continue
		}
		if q > bestQ {
			best, bestQ = lang, q
		}
	}
	return best
}

// FromEnv picks the language of a command line: FIREGUILD_LANG, then the
// usual locale variables (LC_ALL, LC_MESSAGES, LANG, as in pt_BR.UTF-8),
// then English. getenv is os.Getenv.
func FromEnv(getenv func(string) string) string {
	for _, k := range []string{"FIREGUILD_LANG", "LC_ALL", "LC_MESSAGES", "LANG"} {
		v := getenv(k)
		if v == "" {
			continue
		}
		v, _, _ = strings.Cut(v, ".")
		return FromAcceptLanguage(strings.ReplaceAll(v, "_", "-"))
	}
	return English
}

// Localize parses src into a template set for lang: funcs gets a "T"
// that translates into lang, and the visible text of every template is
// translated. For English it is a plain parse.
func Localize(name, src, lang string, funcs template.FuncMap) (*template.Template, error) {
	fm := template.FuncMap{}
	for k, v := range funcs {
		fm[k] = v
	}
	fm["T"] = func(text string, args ...any) string { return T(lang, text, args...) }
	fm["lang"] = func() string { return lang }
	t, err := template.New(name).Funcs(fm).Parse(src)
	if err != nil {
		return nil, err
	}
	if lang == English {
		return t, nil
	}
	for _, x := range t.Templates() {
		if x.Tree != nil && x.Tree.Root != nil {
			w := walker{tr: func(s string) string { return T(lang, s) }}
			w.list(x.Tree.Root)
		}
	}
	return t, nil
}

// Texts lists the visible texts of a template source, as Localize sees
// them, for tests that check a catalog is complete.
func Texts(name, src string, funcs template.FuncMap) ([]string, error) {
	fm := template.FuncMap{"T": func(string, ...any) string { return "" }, "lang": func() string { return "" }}
	for k, v := range funcs {
		fm[k] = v
	}
	t, err := template.New(name).Funcs(fm).Parse(src)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var out []string
	for _, x := range t.Templates() {
		if x.Tree == nil || x.Tree.Root == nil {
			continue
		}
		w := walker{tr: func(s string) string {
			if !seen[s] {
				seen[s] = true
				out = append(out, s)
			}
			return s
		}}
		w.list(x.Tree.Root)
	}
	return out, nil
}

// walker translates text nodes in document order. It keeps track of
// whether it is inside a tag or a style or script element across nodes,
// since an action can sit in the middle of a tag.
type walker struct {
	tr    func(string) string
	inTag bool // between < and >
	quote byte // inside an attribute value quoted with this
	attr  string
	// attrWhole: the attribute value started in this text node, so it
	// can be translated if it also ends here (no action inside it).
	attrWhole bool
	skip      string // "style" or "script": raw text not to touch
	// pendingSkip: a style or script tag whose > is still to come.
	pendingSkip string
}

func (w *walker) list(l *parse.ListNode) {
	if l == nil {
		return
	}
	for _, n := range l.Nodes {
		w.node(n)
	}
}

func (w *walker) node(n parse.Node) {
	switch n := n.(type) {
	case *parse.TextNode:
		n.Text = w.text(n.Text)
	case *parse.IfNode:
		w.branch(&n.BranchNode)
	case *parse.RangeNode:
		w.branch(&n.BranchNode)
	case *parse.WithNode:
		w.branch(&n.BranchNode)
	}
}

func (w *walker) branch(b *parse.BranchNode) {
	start := *w
	w.list(b.List)
	after := *w
	if b.ElseList != nil {
		*w = start
		w.list(b.ElseList)
	}
	*w = after
}

// translatable attributes: their values are text people read.
var textAttrs = map[string]bool{"placeholder": true, "title": true, "aria-label": true, "alt": true}

func (w *walker) text(b []byte) []byte {
	s := string(b)
	var out strings.Builder
	i := 0
	for i < len(s) {
		switch {
		case w.skip != "":
			end := strings.Index(strings.ToLower(s[i:]), "</"+w.skip)
			if end < 0 {
				out.WriteString(s[i:])
				return []byte(out.String())
			}
			out.WriteString(s[i : i+end])
			i += end
			w.skip = ""
		case w.quote != 0:
			end := strings.IndexByte(s[i:], w.quote)
			val := s[i:]
			if end >= 0 {
				val = s[i : i+end]
			}
			if textAttrs[w.attr] && end >= 0 && w.attrWhole {
				out.WriteString(w.translate(val))
			} else {
				out.WriteString(val)
			}
			if end < 0 {
				w.attrWhole = false
				return []byte(out.String())
			}
			out.WriteByte(w.quote)
			i += end + 1
			w.quote, w.attr = 0, ""
		case w.inTag:
			c := s[i]
			switch {
			case c == '>':
				w.inTag = false
				w.skip, w.pendingSkip = w.pendingSkip, ""
				out.WriteByte(c)
				i++
			case c == '"' || c == '\'':
				w.quote = c
				w.attr = lastAttr(out.String())
				w.attrWhole = true
				out.WriteByte(c)
				i++
			default:
				out.WriteByte(c)
				i++
			}
		default:
			end := strings.IndexByte(s[i:], '<')
			chunk := s[i:]
			if end >= 0 {
				chunk = s[i : i+end]
			}
			out.WriteString(w.translate(chunk))
			if end < 0 {
				return []byte(out.String())
			}
			i += end
			tag := strings.ToLower(tagName(s[i+1:]))
			if tag == "style" || tag == "script" {
				close := strings.IndexByte(s[i:], '>')
				if close < 0 {
					out.WriteString(s[i:])
					w.inTag = true
					w.pendingSkip = tag
					return []byte(out.String())
				}
				out.WriteString(s[i : i+close+1])
				i += close + 1
				w.skip = tag
				continue
			}
			w.inTag = true
			out.WriteByte('<')
			i++
		}
	}
	return []byte(out.String())
}

// translate swaps the trimmed text for its translation, keeping the
// whitespace around it.
func (w *walker) translate(chunk string) string {
	t := strings.TrimSpace(chunk)
	if t == "" || !hasLetter(t) || strings.HasPrefix(t, "<!") {
		return chunk
	}
	lead := chunk[:strings.Index(chunk, t)]
	trail := chunk[len(lead)+len(t):]
	return lead + w.tr(t) + trail
}

func hasLetter(s string) bool {
	for _, r := range s {
		if r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' {
			return true
		}
	}
	return false
}

// lastAttr names the attribute whose value starts at the end of s
// (`... placeholder=`).
func lastAttr(s string) string {
	s = strings.TrimRight(s, " ")
	if !strings.HasSuffix(s, "=") {
		return ""
	}
	s = strings.TrimRight(s[:len(s)-1], " ")
	i := strings.LastIndexAny(s, " \t\n<")
	return strings.ToLower(s[i+1:])
}

func tagName(s string) string {
	end := strings.IndexAny(s, " \t\n>/")
	if end < 0 {
		return s
	}
	return s[:end]
}
