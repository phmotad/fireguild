package panel

import (
	"bytes"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/phmotad/fireguild/internal/cards"
	"github.com/phmotad/fireguild/internal/i18n"
)

var funcs = template.FuncMap{
	"date": func(t time.Time) string {
		if t.IsZero() {
			return "—"
		}
		return t.Local().Format("2006-01-02 15:04")
	},
	"join":    strings.Join,
	"day":     func(t time.Time) string { return t.Format("Mon 2 Jan 2006") },
	"pathesc": url.PathEscape,
	"dur": func(d time.Duration) string {
		if d < time.Minute {
			return d.Round(time.Second).String()
		}
		return strings.TrimSuffix(d.Round(time.Minute).String(), "0s")
	},
	"list": func(xs ...string) []string { return xs },
	"dict": func(kv ...any) map[string]any {
		m := map[string]any{}
		for i := 0; i+1 < len(kv); i += 2 {
			m[fmt.Sprint(kv[i])] = kv[i+1]
		}
		return m
	},
	"hasPrefix":  strings.HasPrefix,
	"ago":        func(t time.Time) string { return clock{lang: i18n.English, loc: time.Local, now: time.Now}.ago(t) },
	"label":      labelText,
	"cardDetail": func(action, detail string) string { return cardDetail(i18n.English, action, detail) },
	"navGroup":   navGroup,
	"icon":       icon,
	"brand":      func() template.HTML { return brandMark },
	"initials":   initials,
	"scriptTag": func() template.HTML {
		return template.HTML(`<script src="/panel/static/panel.js?v=` + panelJSVersion + `" defer></script>`)
	},
	"markdown": markdown,
	"who": func(id, name string) map[string]string {
		if name == "" {
			name = id
		}
		return map[string]string{"ID": id, "Label": name}
	},
	"list5":        list5,
	"pct":          func(f float64) string { return fmt.Sprintf("%.0f%%", f*100) },
	"num":          func(f float64) string { return fmt.Sprintf("%.2f", f) },
	"words":        func(s string) string { return strings.ReplaceAll(s, "_", " ") },
	"delta":        func(a, b float64) string { return fmt.Sprintf("%+.2f", a-b) },
	"money":        func(f float64) string { return fmt.Sprintf("%.2f", f) },
	"inc":          func(i int) int { return i + 1 },
	"plain":        func(s string) string { return strings.ReplaceAll(s, "**", "") },
	"ranks":        func(m map[string]int) string { return ranks(i18n.English, m) },
	"msg":          func(text string) string { return text },
	"count":        plural,
	"workSummary":  func(w cards.Work) string { return workSummary(i18n.English, w) },
	"sessionTitle": func(title string) string { return title },
	"statusClass": func(s string) string {
		switch s {
		case "needs_review":
			return "medium"
		case "active":
			return "ok"
		}
		return ""
	},
	"keys": func(m map[string]string) []string {
		out := make([]string, 0, len(m))
		for k := range m {
			out = append(out, k)
		}
		sort.Strings(out)
		return out
	},
	"detail": func(m map[string]any) string {
		keys := make([]string, 0, len(m))
		for k := range m {
			if k != "via" && toString(m[k]) != "" && toString(m[k]) != "[]" {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		var b strings.Builder
		for i, k := range keys {
			if i > 0 {
				b.WriteString(" · ")
			}
			b.WriteString(k + ": ")
			switch v := m[k].(type) {
			case []any:
				parts := make([]string, len(v))
				for j, x := range v {
					parts[j] = toString(x)
				}
				b.WriteString(strings.Join(parts, ", "))
			default:
				b.WriteString(toString(v))
			}
		}
		return b.String()
	},
}

func toString(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case nil:
		return ""
	case bool:
		if x {
			return "yes"
		}
		return "no"
	default:
		return fmt.Sprint(x)
	}
}

// pageSource is every panel template; pages holds it parsed once per
// language, with the visible text already translated (internal/i18n).
var pageSource = layout + profileTemplates + pageTemplates + memoryTemplates + curationTemplates + llmTemplates + gitTemplates + connectTemplates + cardsTemplates + sessionsTemplates + peopleTemplates

var pages = func() map[string]*template.Template {
	m := map[string]*template.Template{}
	for _, lang := range i18n.Langs {
		m[lang] = template.Must(i18n.Localize("panel", pageSource, lang, funcs))
	}
	return m
}()

// writePage renders a page in lang with headers that keep it out of
// frames and caches.
func writePage(w http.ResponseWriter, lang string, status int, name string, data map[string]any) error {
	if pages[lang] == nil {
		lang = i18n.English
	}
	zone, _ := data["Zone"].(string)
	t := pagesFor(lang, zone)
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, name, data); err != nil {
		return err
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Language", lang)
	h.Add("Vary", "Accept-Language, Cookie")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; script-src 'self'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
	h.Set("Referrer-Policy", "no-referrer")
	w.WriteHeader(status)
	_, err := buf.WriteTo(w)
	return err
}

// navGroup is the menu entry a page belongs to: pages reached from
// another one keep their entry lit.
func navGroup(nav string) string {
	switch nav {
	case "proposals", "review":
		return "review"
	case "memory-review", "curation", "memory-eval":
		return "memory"
	case "teams":
		return "members"
	}
	return nav
}
