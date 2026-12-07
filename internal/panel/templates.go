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
	"hasPrefix": strings.HasPrefix,
	"pct":       func(f float64) string { return fmt.Sprintf("%.0f%%", f*100) },
	"num":       func(f float64) string { return fmt.Sprintf("%.2f", f) },
	"words":     func(s string) string { return strings.ReplaceAll(s, "_", " ") },
	"delta":     func(a, b float64) string { return fmt.Sprintf("%+.2f", a-b) },
	"money":     func(f float64) string { return fmt.Sprintf("%.2f", f) },
	"inc":       func(i int) int { return i + 1 },
	"plain":     func(s string) string { return strings.ReplaceAll(s, "**", "") },
	"ranks": func(m map[string]int) string {
		var parts []string
		for _, l := range []string{"text", "vector", "graph"} {
			if r, ok := m[l]; ok {
				parts = append(parts, fmt.Sprintf("%s #%d", l, r))
			}
		}
		return strings.Join(parts, " · ")
	},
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

var pages = template.Must(template.New("panel").Funcs(funcs).Parse(layout + pageTemplates + memoryTemplates + curationTemplates + llmTemplates + gitTemplates + connectTemplates + cardsTemplates + sessionsTemplates + peopleTemplates))

// writePage renders a page with headers that keep it out of frames and caches.
func writePage(w http.ResponseWriter, status int, name string, data map[string]any) error {
	var buf bytes.Buffer
	if err := pages.ExecuteTemplate(&buf, name, data); err != nil {
		return err
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; script-src 'self'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
	h.Set("Referrer-Policy", "no-referrer")
	w.WriteHeader(status)
	_, err := buf.WriteTo(w)
	return err
}

const layout = `{{define "css"}}<style>
:root{color-scheme:light dark;--bg:#f6f5f2;--card:#fff;--text:#1c1b19;--muted:#6b6862;--line:#e3e0da;--soft:#f0eee9;--accent:#c2410c;--accent-text:#fff;--warn:#b42318;--ok:#067647;--badge:#efe9e1}
@media (prefers-color-scheme:dark){:root{--bg:#161513;--card:#201f1c;--text:#efece6;--muted:#a19d95;--line:#34322e;--soft:#2a2925;--accent:#f97316;--accent-text:#1c1b19;--warn:#f97066;--ok:#47cd89;--badge:#2f2d29}}
*{box-sizing:border-box}html,body{margin:0}body{background:var(--bg);color:var(--text);font:14px/1.5 system-ui,-apple-system,"Segoe UI",sans-serif}
a{color:var(--accent);text-decoration:none}a:hover{text-decoration:underline}
header{display:flex;align-items:center;gap:16px;padding:12px 24px;border-bottom:1px solid var(--line);background:var(--card)}
.brand{font-weight:700;color:var(--accent);letter-spacing:.02em}.spacer{flex:1}.muted{color:var(--muted)}
header select{width:auto;padding:5px 8px}
.shell{display:grid;grid-template-columns:200px 1fr;min-height:calc(100vh - 53px)}
nav{border-right:1px solid var(--line);padding:16px 10px;background:var(--card)}
nav a{display:flex;justify-content:space-between;padding:7px 12px;border-radius:7px;color:var(--text)}nav a:hover{background:var(--soft);text-decoration:none}
nav a.on{background:var(--soft);font-weight:600}nav .count{background:var(--accent);color:var(--accent-text);border-radius:99px;padding:0 7px;font-size:12px;font-weight:600}
nav .group{font-size:11px;text-transform:uppercase;letter-spacing:.06em;color:var(--muted);padding:14px 12px 4px}
main{padding:24px 32px;max-width:1100px;width:100%}
h1{font-size:22px;margin:0 0 4px}h2{font-size:16px;margin:28px 0 10px}p{margin:0 0 12px}
.lead{color:var(--muted);margin-bottom:20px}
.card{background:var(--card);border:1px solid var(--line);border-radius:10px;padding:16px 18px;margin-bottom:16px}
.grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(220px,1fr));gap:16px}
.stat{font-size:26px;font-weight:700}
table{width:100%;border-collapse:collapse;background:var(--card);border:1px solid var(--line);border-radius:10px;overflow:hidden}
th,td{text-align:left;padding:9px 12px;border-bottom:1px solid var(--line);vertical-align:top}th{font-size:12px;color:var(--muted);font-weight:600;background:var(--soft)}
tr:last-child td{border-bottom:0}
.badge{display:inline-block;padding:1px 8px;border-radius:99px;background:var(--badge);font-size:12px;white-space:nowrap}
.badge.high{background:var(--warn);color:#fff}.badge.medium{background:#b54708;color:#fff}.badge.ok{background:var(--ok);color:#fff}
label{display:block;font-size:12px;font-weight:600;margin:10px 0 4px;color:var(--muted)}
input[type=text],input[type=email],input[type=password],select,textarea{width:100%;padding:8px 10px;border:1px solid var(--line);border-radius:7px;background:var(--card);color:var(--text);font:inherit}
textarea{min-height:70px}
.inline{display:flex;gap:8px;align-items:end;flex-wrap:wrap}.inline>div{flex:1;min-width:140px}.inline form{display:contents}
button{padding:8px 14px;border-radius:7px;border:1px solid var(--line);background:var(--card);color:var(--text);font:inherit;font-weight:600;cursor:pointer}
button.primary{background:var(--accent);border-color:var(--accent);color:var(--accent-text)}button.danger{color:var(--warn)}
button.small{padding:3px 9px;font-size:12px;font-weight:500}
td form{display:inline}td select{width:auto;padding:3px 6px}
:focus-visible{outline:2px solid var(--accent);outline-offset:2px}
.flash{padding:10px 14px;border-radius:8px;margin-bottom:16px;font-weight:600}.flash.ok{background:color-mix(in srgb,var(--ok) 15%,transparent);color:var(--ok)}.flash.err{background:color-mix(in srgb,var(--warn) 15%,transparent);color:var(--warn)}
pre{background:var(--soft);border:1px solid var(--line);border-radius:8px;padding:12px 14px;overflow:auto;white-space:pre-wrap;word-break:break-word;font-size:13px;margin:0}
code{font-size:13px;background:var(--soft);padding:1px 5px;border-radius:4px}
.secret{font-size:15px;padding:14px;user-select:all}
.filters{display:flex;gap:8px;margin-bottom:14px}.filters input{max-width:280px}.filters select{max-width:200px}
details summary{cursor:pointer}
.diff{background:var(--soft);border:1px solid var(--line);border-radius:8px;padding:8px 0;font:13px/1.45 ui-monospace,monospace;overflow:auto;margin:8px 0}.diff div{padding:0 12px;white-space:pre-wrap;word-break:break-word}.diff .add{background:color-mix(in srgb,var(--ok) 16%,transparent)}.diff .del{background:color-mix(in srgb,var(--warn) 14%,transparent)}
tr.late td{background:color-mix(in srgb,var(--warn) 6%,transparent)}
.board{display:flex;gap:12px;overflow-x:auto;padding-bottom:8px;align-items:flex-start}.column{flex:0 0 250px;background:var(--soft);border:1px solid var(--line);border-radius:10px;padding:10px}.column h2{font-size:14px;margin:0 0 8px}
.timeline td{vertical-align:top}.timeline .prompt{white-space:pre-wrap}.timeline code{word-break:break-word}
.kcard[draggable=true]{cursor:grab}.kcard.dragging{opacity:.45}.column.over{outline:2px dashed var(--accent);outline-offset:2px}.kcard code{font-size:12px}
.kcard{display:block;background:var(--card);border:1px solid var(--line);border-radius:8px;padding:8px 10px;margin-bottom:8px;color:var(--text);text-decoration:none}.kcard:hover{border-color:var(--accent)}.kmeta{display:block;margin-top:4px}
.tabs{display:flex;gap:4px;margin-bottom:14px}.tabs a{padding:5px 12px;border-radius:7px;color:var(--text)}.tabs a.on{background:var(--soft);font-weight:600}
@media (max-width:760px){.shell{grid-template-columns:1fr}nav{border-right:0;border-bottom:1px solid var(--line);display:flex;flex-wrap:wrap;gap:2px}nav .group{display:none}main{padding:18px}}
</style>{{end}}

{{define "head"}}<!DOCTYPE html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.Title}} · FireGuild</title>{{template "css"}}</head><body>
<header><a class="brand" href="/panel/">FireGuild</a>
{{if .Org}}<span class="muted">/</span><strong>{{.Org}}</strong><span class="badge">{{.Role}}</span>{{end}}
<span class="spacer"></span>
{{if gt (len .Orgs) 1}}<span class="muted">Switch:</span>{{range .Orgs}}{{if ne .Org $.Org}}<a href="/panel/o/{{.Org}}/">{{.Org}}</a>{{end}}{{end}}{{end}}
{{if .User.Superadmin}}<a href="/panel/instance">Instance</a>{{end}}
<span class="muted">{{if .User.Name}}{{.User.Name}}{{else}}{{.User.ID}}{{end}}</span>
<form method="post" action="/oauth/logout" style="margin:0"><input type="hidden" name="csrf" value="{{.CSRF}}"><input type="hidden" name="continue" value="/panel/"><button class="small" type="submit">Sign out</button></form>
</header>
<div class="shell">{{if .Org}}<nav aria-label="Organization">
<a href="/panel/o/{{.Org}}/" {{if eq .Nav "overview"}}class="on" aria-current="page"{{end}}>Overview</a>
{{if or .CardsOn .SessionsOn}}<div class="group">Work</div>{{end}}
{{if .CardsOn}}<a href="/panel/o/{{.Org}}/cards" {{if eq .Nav "cards"}}class="on" aria-current="page"{{end}}>Cards</a>{{end}}
{{if .SessionsOn}}<a href="/panel/o/{{.Org}}/sessions" {{if eq .Nav "sessions"}}class="on" aria-current="page"{{end}}>Sessions</a>{{end}}
{{if or .CardsOn .SessionsOn}}<a href="/panel/o/{{.Org}}/people" {{if eq .Nav "people"}}class="on" aria-current="page"{{end}}>People</a>{{end}}
<div class="group">Skills</div>
<a href="/panel/o/{{.Org}}/skills" {{if eq .Nav "skills"}}class="on" aria-current="page"{{end}}>Catalog</a>
<a href="/panel/o/{{.Org}}/proposals" {{if eq .Nav "proposals"}}class="on" aria-current="page"{{end}}>Proposals {{if .Pending}}<span class="count">{{.Pending}}</span>{{end}}</a>
{{if .MemoryOn}}<div class="group">Memory</div>
<a href="/panel/o/{{.Org}}/memory" {{if eq .Nav "memory"}}class="on" aria-current="page"{{end}}>Browse</a>
<a href="/panel/o/{{.Org}}/memory-review" {{if eq .Nav "memory-review"}}class="on" aria-current="page"{{end}}>Review {{if .MemoryPending}}<span class="count">{{.MemoryPending}}</span>{{end}}</a>
{{if .CurationOn}}<a href="/panel/o/{{.Org}}/curation" {{if eq .Nav "curation"}}class="on" aria-current="page"{{end}}>Curation {{if .CurationPending}}<span class="count">{{.CurationPending}}</span>{{end}}</a>{{end}}
{{if .Admin}}<a href="/panel/o/{{.Org}}/memory-eval" {{if eq .Nav "memory-eval"}}class="on" aria-current="page"{{end}}>Evaluation</a>{{end}}{{end}}
<div class="group">Organization</div>
<a href="/panel/o/{{.Org}}/projects" {{if eq .Nav "projects"}}class="on" aria-current="page"{{end}}>Projects</a>
<a href="/panel/o/{{.Org}}/teams" {{if eq .Nav "teams"}}class="on" aria-current="page"{{end}}>Teams</a>
<a href="/panel/o/{{.Org}}/members" {{if eq .Nav "members"}}class="on" aria-current="page"{{end}}>Members</a>
<a href="/panel/o/{{.Org}}/tokens" {{if eq .Nav "tokens"}}class="on" aria-current="page"{{end}}>Tokens</a>
{{if .ConnectOn}}<a href="/panel/o/{{.Org}}/connectors" {{if eq .Nav "connectors"}}class="on" aria-current="page"{{end}}>Connectors</a>{{end}}
{{if and .Admin .LLMOn}}<a href="/panel/o/{{.Org}}/llm" {{if eq .Nav "llm"}}class="on" aria-current="page"{{end}}>Models</a>{{end}}
{{if and .Admin .GitOn}}<a href="/panel/o/{{.Org}}/git" {{if eq .Nav "git"}}class="on" aria-current="page"{{end}}>Git webhooks</a>{{end}}
{{if .Admin}}<a href="/panel/o/{{.Org}}/audit" {{if eq .Nav "audit"}}class="on" aria-current="page"{{end}}>Audit</a>{{end}}
</nav>{{else}}<nav aria-label="Panel"><a href="/panel/" {{if eq .Nav "home"}}class="on"{{end}}>Organizations</a>{{if .User.Superadmin}}<a href="/panel/instance" {{if eq .Nav "instance"}}class="on"{{end}}>Instance</a><a href="/panel/instance/audit">Instance audit</a>{{end}}</nav>{{end}}
<main>
{{if .OK}}<div class="flash ok" role="status">{{.OK}}</div>{{end}}{{if .Err}}<div class="flash err" role="alert">{{.Err}}</div>{{end}}
{{end}}

{{define "foot"}}</main></div></body></html>{{end}}

{{define "csrf"}}<input type="hidden" name="csrf" value="{{.}}">{{end}}

{{define "message"}}<!DOCTYPE html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.Title}} · FireGuild</title>{{template "css"}}</head><body><main style="margin:10vh auto;max-width:480px">
<div class="card"><div class="brand" style="margin-bottom:12px">FireGuild</div><h1>{{.Title}}</h1><p class="muted">{{.Message}}</p><p><a href="/panel/">Back to the panel</a></p></div></main></body></html>{{end}}
`
