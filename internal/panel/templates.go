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
	"hasPrefix": strings.HasPrefix,
	"icon":      icon,
	"brand":     func() template.HTML { return brandMark },
	"initials":  initials,
	"list5":     list5,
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

// pageSource is every panel template; pages holds it parsed once per
// language, with the visible text already translated (internal/i18n).
var pageSource = layout + pageTemplates + memoryTemplates + curationTemplates + llmTemplates + gitTemplates + connectTemplates + cardsTemplates + sessionsTemplates + peopleTemplates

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
	t := pages[lang]
	if t == nil {
		lang, t = i18n.English, pages[i18n.English]
	}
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

const layout = `{{define "css"}}<style>
:root{color-scheme:light dark;--sans:Inter,"Segoe UI Variable Text","Segoe UI",system-ui,-apple-system,sans-serif;--display:"Space Grotesk","Segoe UI Variable Display","Segoe UI",system-ui,-apple-system,sans-serif;--mono:"JetBrains Mono",ui-monospace,"Cascadia Code",Consolas,monospace;
--bg:#F4F5F7;--card:#fff;--text:#15171A;--muted:#5B616B;--line:#E3E6EA;--field:#D5D9DF;--soft:#F1F2F4;--well:#ECEEF1;--hover:#F8F9FA;
--accent:#C2410C;--accent-hover:#A5370A;--accent-text:#fff;--accent-soft:#FFF1EB;--accent-ink:#B13A0B;--link:#1F4FD8;--link-soft:#EAF0FF;
--warn:#B42318;--warn-soft:#FDECEA;--ok:#0F7B4A;--ok-soft:#E7F6EE;--amber:#8A5300;--amber-soft:#FDF3E1;--badge:#F1F2F4;
--side:#121418;--side-text:#C9CED6;--side-muted:#8A919C;--side-hover:#1B1E24;--side-on:#262A31;--side-line:#23272E;--flame:#E4572E;--shadow:0 1px 2px rgba(16,24,40,.06)}
@media (prefers-color-scheme:dark){:root{--bg:#0E1013;--card:#16191E;--text:#E8EBEF;--muted:#9AA1AC;--line:#272B32;--field:#353A42;--soft:#1E2228;--well:#1A1D22;--hover:#1B1F24;
--accent:#E4572E;--accent-hover:#F06A42;--accent-text:#1A0A03;--accent-soft:#2A1810;--accent-ink:#FF8A5C;--link:#86A8FF;--link-soft:#152040;
--warn:#F97066;--warn-soft:#2C1513;--ok:#47CD89;--ok-soft:#0F2419;--amber:#F5B544;--amber-soft:#2A2010;--badge:#23272E;--side:#0A0C0F;--side-hover:#14171B;--side-on:#1E2228;--side-line:#1C1F25;--shadow:none}}
*{box-sizing:border-box}html,body{margin:0}body{background:var(--bg);color:var(--text);font:14px/1.5 var(--sans);-webkit-font-smoothing:antialiased}
a{color:var(--link);text-decoration:none}a:hover{text-decoration:underline}
.i{width:18px;height:18px;flex:none}.mark{width:30px;height:30px;flex:none}.spacer{flex:1}.muted{color:var(--muted)}
.app{display:flex;min-height:100vh}
.side{flex:0 0 248px;width:248px;background:var(--side);color:var(--side-text);display:flex;flex-direction:column;padding:18px 12px;position:sticky;top:0;height:100vh;overflow-y:auto}
.logo{display:flex;align-items:center;gap:10px;padding:4px 8px 16px;color:#fff;font:600 19px/1 var(--display);letter-spacing:-.01em}.logo:hover{text-decoration:none}
.orgsw{position:relative;margin-bottom:6px}.orgsw summary{list-style:none;display:flex;align-items:center;gap:10px;height:48px;padding:0 10px;border:1px solid var(--side-line);border-radius:10px;background:#1A1D22;color:#E6E9EE;cursor:pointer}
.orgsw summary::-webkit-details-marker{display:none}.orgsw summary .i{color:var(--side-muted)}.orgsw summary:hover{border-color:#353A42}
.who{flex:1;min-width:0;display:flex;flex-direction:column;line-height:1.25}.who strong{font-size:14px;color:#E6E9EE;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}.who small{font-size:12px;color:var(--side-muted)}
.menu{position:absolute;left:0;right:0;top:52px;z-index:20;background:#1A1D22;border:1px solid #353A42;border-radius:10px;padding:6px;box-shadow:0 12px 32px rgba(0,0,0,.35)}
.menu a{display:block;padding:8px 10px;border-radius:7px;color:var(--side-text)}.menu a:hover,.menu a[aria-current]{background:var(--side-on);color:#fff;text-decoration:none}
.avatar{width:32px;height:32px;flex:none;border-radius:50%;background:var(--accent);color:#fff;font-size:12px;font-weight:700;display:grid;place-items:center;letter-spacing:.02em}.avatar.sq{width:26px;height:26px;border-radius:7px;background:#2F5BEA;font-size:12px}
.side nav{display:flex;flex-direction:column;gap:2px}
.side nav a{display:flex;align-items:center;gap:11px;min-height:36px;padding:0 10px;border-radius:8px;color:var(--side-text);font-weight:500}.side nav a .i{color:var(--side-muted)}
.side nav a:hover{background:var(--side-hover);color:#fff;text-decoration:none}.side nav a.on{background:var(--side-on);color:#fff;font-weight:600}.side nav a.on .i{color:#FF7A45}
.side .group{font-size:11px;font-weight:600;letter-spacing:.08em;text-transform:uppercase;color:var(--side-muted);padding:16px 10px 6px}
.count{margin-left:auto;min-width:20px;height:20px;padding:0 6px;border-radius:99px;background:var(--flame);color:#1A0A03;font-size:11px;font-weight:700;display:grid;place-items:center}
.me{display:flex;align-items:center;gap:10px;margin-top:auto;padding:14px 6px 0;border-top:1px solid var(--side-line)}.side nav+.me{margin-top:auto}.me form{margin:0}.langsw{padding:8px 6px 0;font-size:12px}.langsw a{color:var(--side-muted,inherit);opacity:.8}.langsw a:hover{opacity:1}
.iconbtn{width:34px;height:34px;padding:0;display:grid;place-items:center;border:0;border-radius:8px;background:transparent;color:var(--side-muted)}.iconbtn:hover{background:var(--side-hover);color:#fff}
.content{flex:1;min-width:0;display:flex;flex-direction:column}
.top{display:flex;align-items:center;gap:12px;padding:12px 32px;min-height:65px;background:var(--card);border-bottom:1px solid var(--line);position:sticky;top:0;z-index:10}
.search{flex:1 1 280px;max-width:520px;display:flex;align-items:center;gap:10px;height:40px;padding:0 12px;border:1px solid var(--field);border-radius:10px;background:var(--hover);color:var(--muted)}
.search:focus-within{border-color:var(--accent);box-shadow:0 0 0 3px var(--accent-soft)}.search input[type=search]{flex:1;min-width:0;height:auto;padding:0;border:0;background:transparent;box-shadow:none;outline:none}
.crumb{font-weight:600;color:var(--muted)}.toplink{display:inline-flex;align-items:center;gap:8px;height:38px;padding:0 12px;border:1px solid var(--line);border-radius:10px;color:var(--text);font-weight:500}.toplink:hover{background:var(--soft);text-decoration:none}
main{padding:28px 32px 56px;max-width:1240px;width:100%}
h1{font:600 28px/1.2 var(--display);letter-spacing:-.02em;margin:0 0 6px}h2{font:600 17px/1.3 var(--display);letter-spacing:-.01em;margin:32px 0 12px}h3{font-size:14px;margin:18px 0 8px}p{margin:0 0 12px}
.lead{color:var(--muted);font-size:15px;max-width:760px;margin-bottom:24px}
.card{background:var(--card);border:1px solid var(--line);border-radius:14px;padding:18px 20px;margin-bottom:16px;box-shadow:var(--shadow)}
.grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(220px,1fr));gap:16px}
.stat{font:600 30px/1 var(--display);letter-spacing:-.02em;margin:12px 0 6px;font-variant-numeric:tabular-nums}
.tile{display:flex;flex-direction:column;color:var(--text)}.tile:hover{text-decoration:none;border-color:var(--field)}.tile .ico{width:38px;height:38px;border-radius:10px;display:grid;place-items:center;background:var(--accent-soft);color:var(--accent-ink)}.tile .ico.blue{background:var(--link-soft);color:var(--link)}.tile .ico.green{background:var(--ok-soft);color:var(--ok)}.tile .ico .i{width:20px;height:20px}.tile .label{font-weight:500;color:var(--muted)}
table{width:100%;border-collapse:separate;border-spacing:0;background:var(--card);border:1px solid var(--line);border-radius:14px;overflow:hidden;box-shadow:var(--shadow)}
th,td{text-align:left;padding:11px 16px;border-bottom:1px solid var(--line);vertical-align:top}th{font-size:12px;color:var(--muted);font-weight:600;background:var(--hover);letter-spacing:.02em}
tr:last-child td{border-bottom:0}tr:hover td{background:var(--hover)}
.badge{display:inline-flex;align-items:center;gap:4px;padding:2px 8px;border-radius:6px;background:var(--badge);color:var(--text);font-size:12px;font-weight:600;white-space:nowrap}
.badge.high{background:var(--warn-soft);color:var(--warn)}.badge.medium{background:var(--amber-soft);color:var(--amber)}.badge.ok{background:var(--ok-soft);color:var(--ok)}.badge.low{background:var(--link-soft);color:var(--link)}
.badge.k-decision{background:var(--accent-soft);color:var(--accent-ink)}.badge.k-gotcha{background:var(--amber-soft);color:var(--amber)}.badge.k-rule{background:var(--link-soft);color:var(--link)}.badge.k-fact{background:var(--ok-soft);color:var(--ok)}
label{display:block;font-size:13px;font-weight:600;margin:12px 0 6px;color:var(--text)}
input[type=text],input[type=email],input[type=password],input[type=search],input[type=number],input[type=url],select,textarea{width:100%;height:40px;padding:0 12px;border:1px solid var(--field);border-radius:10px;background:var(--card);color:var(--text);font:inherit}
textarea{height:auto;min-height:84px;padding:10px 12px;line-height:1.5}
input:focus,select:focus,textarea:focus{outline:none;border-color:var(--accent);box-shadow:0 0 0 3px var(--accent-soft)}
.inline{display:flex;gap:10px;align-items:end;flex-wrap:wrap}.inline>div{flex:1;min-width:140px}.inline form{display:contents}
button{display:inline-flex;align-items:center;justify-content:center;gap:8px;height:38px;padding:0 16px;border-radius:10px;border:1px solid var(--field);background:var(--card);color:var(--text);font:inherit;font-weight:600;cursor:pointer;white-space:nowrap}
button:hover{background:var(--soft)}button.primary{background:var(--accent);border-color:var(--accent);color:var(--accent-text)}button.primary:hover{background:var(--accent-hover);border-color:var(--accent-hover)}
button.danger{color:var(--warn)}button.danger:hover{background:var(--warn-soft)}button.small{height:30px;padding:0 10px;font-size:12.5px;font-weight:500;border-radius:8px}
td form{display:inline}td select{width:auto;height:32px;padding:0 8px}
:focus-visible{outline:2px solid var(--accent);outline-offset:2px}
.flash{padding:12px 16px;border-radius:10px;margin-bottom:18px;font-weight:600;border:1px solid transparent}.flash.ok{background:var(--ok-soft);color:var(--ok);border-color:color-mix(in srgb,var(--ok) 25%,transparent)}.flash.err{background:var(--warn-soft);color:var(--warn);border-color:color-mix(in srgb,var(--warn) 25%,transparent)}
pre{background:var(--hover);border:1px solid var(--line);border-radius:10px;padding:14px 16px;overflow:auto;white-space:pre-wrap;word-break:break-word;font:13px/1.6 var(--mono);margin:0}
code{font:12.5px var(--mono);background:var(--soft);padding:1px 6px;border-radius:5px}
.secret{font-size:15px;padding:16px;user-select:all}
.filters{display:flex;flex-wrap:wrap;gap:10px;align-items:center;margin-bottom:16px}.filters input{max-width:320px}.filters select{max-width:200px;width:auto}
details summary{cursor:pointer}
.diff{background:var(--card);border:1px solid var(--line);border-radius:12px;padding:8px 0;font:13px/1.7 var(--mono);overflow:auto;margin:10px 0}.diff div{padding:0 16px;white-space:pre-wrap;word-break:break-word}.diff .add{background:var(--ok-soft)}.diff .del{background:var(--warn-soft)}
tr.late td{background:var(--warn-soft)}
.board{display:flex;gap:14px;overflow-x:auto;padding-bottom:8px;align-items:flex-start}.column{flex:0 0 280px;background:var(--well);border-radius:14px;padding:12px}.column h2{font:600 13px/1.3 var(--sans);margin:2px 4px 10px;letter-spacing:0}
.timeline td{vertical-align:top}.timeline .prompt{white-space:pre-wrap}.timeline code{word-break:break-word}
.kcard[draggable=true]{cursor:grab}.kcard.dragging{opacity:.45}.column.over{outline:2px dashed var(--accent);outline-offset:2px}.kcard code{font-size:12px;background:none;padding:0;color:var(--muted)}
.kcard{display:block;background:var(--card);border:1px solid var(--line);border-radius:10px;padding:12px;margin-bottom:10px;color:var(--text);text-decoration:none;box-shadow:var(--shadow)}.kcard:hover{border-color:var(--field);box-shadow:0 2px 8px rgba(16,24,40,.08);text-decoration:none}.kmeta{display:block;margin-top:6px;font-size:12px;color:var(--muted)}
.kref{display:block;font:12px var(--mono);color:var(--muted);margin-bottom:4px}.ktitle{display:block;font-weight:500;line-height:1.4}.kmeta{display:flex;flex-wrap:wrap;gap:6px;align-items:center}
.column h2{display:flex;align-items:center;gap:8px}.dot{width:8px;height:8px;border-radius:3px;background:var(--flame)}.dot.done{background:var(--ok)}.live{width:6px;height:6px;border-radius:50%;background:currentColor}
.tabs{display:inline-flex;flex-wrap:wrap;gap:4px;padding:4px;margin-bottom:16px;background:var(--well);border-radius:10px}.tabs a{display:inline-flex;align-items:center;height:32px;padding:0 12px;border-radius:7px;color:var(--muted);font-weight:500}.tabs a:hover{color:var(--text);text-decoration:none}.tabs a.on{background:var(--card);color:var(--text);font-weight:600;box-shadow:0 1px 2px rgba(16,24,40,.1)}
@media (max-width:860px){.app{flex-direction:column}.side{position:static;width:auto;height:auto;flex:none;padding:12px}.side nav{flex-direction:row;flex-wrap:wrap}.side .group{display:none}.me{margin-top:12px}.top{padding:10px 16px;position:static}main{padding:20px 16px 40px}}
</style>{{end}}

{{define "navlink"}}{{$h := index . 0}}<a href="/panel/o/{{$h.Org}}/{{index . 1}}" {{if eq $h.Nav (index . 2)}}class="on" aria-current="page"{{end}}>{{icon (index . 3)}}<span>{{T (index . 4)}}</span>{{with index . 5}}<span class="count">{{.}}</span>{{end}}</a>{{end}}

{{define "head"}}<!DOCTYPE html>
<html lang="{{lang}}"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{T .Title}} · FireGuild</title>{{template "css"}}</head><body><div class="app">
<aside class="side">
<a class="logo" href="/panel/">{{brand}}<span>FireGuild</span></a>
{{if .Org}}<details class="orgsw"><summary><span class="avatar sq">{{initials .Org}}</span><span class="who"><strong>{{.Org}}</strong><small>{{.Role}}</small></span>{{icon "switch"}}</summary>
<div class="menu">{{range .Orgs}}<a href="/panel/o/{{.Org}}/"{{if eq .Org $.Org}} aria-current="true"{{end}}>{{.Org}}</a>{{end}}<a href="/panel/">All organizations</a></div></details>
<nav aria-label="Organization">
{{template "navlink" (list5 . "" "overview" "overview" "Overview" 0)}}
{{if or .CardsOn .SessionsOn}}<div class="group">Team</div>{{end}}
{{if .CardsOn}}{{template "navlink" (list5 . "cards" "cards" "cards" "Cards" 0)}}{{end}}
{{if .SessionsOn}}{{template "navlink" (list5 . "sessions" "sessions" "sessions" "Sessions" 0)}}{{end}}
{{if or .CardsOn .SessionsOn}}{{template "navlink" (list5 . "people" "people" "people" "People" 0)}}{{end}}
<div class="group">Skills</div>
{{template "navlink" (list5 . "skills" "skills" "catalog" "Catalog" 0)}}
{{template "navlink" (list5 . "proposals" "proposals" "proposal" "Proposals" .Pending)}}
{{if .MemoryOn}}<div class="group">Memory</div>
{{template "navlink" (list5 . "memory" "memory" "memory" "Browse" 0)}}
{{template "navlink" (list5 . "memory-review" "memory-review" "review" "Review" .MemoryPending)}}
{{if .CurationOn}}{{template "navlink" (list5 . "curation" "curation" "curation" "Curation" .CurationPending)}}{{end}}
{{if .Admin}}{{template "navlink" (list5 . "memory-eval" "memory-eval" "evaluation" "Evaluation" 0)}}{{end}}{{end}}
<div class="group">Organization</div>
{{template "navlink" (list5 . "projects" "projects" "projects" "Projects" 0)}}
{{template "navlink" (list5 . "teams" "teams" "teams" "Teams" 0)}}
{{template "navlink" (list5 . "members" "members" "members" "Members" 0)}}
{{template "navlink" (list5 . "tokens" "tokens" "tokens" "Tokens" 0)}}
{{if .ConnectOn}}{{template "navlink" (list5 . "connectors" "connectors" "connectors" "Connectors" 0)}}{{end}}
{{if and .Admin .LLMOn}}{{template "navlink" (list5 . "llm" "llm" "models" "Models" 0)}}{{end}}
{{if and .Admin .GitOn}}{{template "navlink" (list5 . "git" "git" "webhook" "Git webhooks" 0)}}{{end}}
{{if .Admin}}{{template "navlink" (list5 . "audit" "audit" "audit" "Audit" 0)}}{{end}}
</nav>{{else}}<nav aria-label="Panel"><a href="/panel/" {{if eq .Nav "home"}}class="on" aria-current="page"{{end}}>{{icon "org"}}<span>Organizations</span></a>{{if .User.Superadmin}}<a href="/panel/instance" {{if eq .Nav "instance"}}class="on" aria-current="page"{{end}}>{{icon "server"}}<span>Instance</span></a><a href="/panel/instance/audit">{{icon "audit"}}<span>Instance audit</span></a>{{end}}</nav>{{end}}
<div class="me">{{$name := .User.ID}}{{if .User.Name}}{{$name = .User.Name}}{{end}}<span class="avatar">{{initials $name}}</span><span class="who"><strong>{{$name}}</strong><small>{{if .User.Superadmin}}superadmin{{else if .Role}}{{.Role}}{{else}}{{.User.ID}}{{end}}</small></span>
<form method="post" action="/oauth/logout"><input type="hidden" name="csrf" value="{{.CSRF}}"><input type="hidden" name="continue" value="/panel/"><button class="iconbtn" type="submit" aria-label="Sign out" title="Sign out">{{icon "signout"}}</button></form></div>
<div class="langsw">{{if eq lang "pt-BR"}}<a href="/panel/lang?l=en&amp;next={{.Path}}" lang="en">English</a>{{else}}<a href="/panel/lang?l=pt-BR&amp;next={{.Path}}" lang="pt-BR">Português</a>{{end}}</div>
</aside>
<div class="content"><header class="top">
{{if and .Org .MemoryOn}}<form class="search" method="get" action="/panel/o/{{.Org}}/memory" role="search">{{icon "search"}}<input type="search" name="q" placeholder="Search team memory" aria-label="Search team memory"></form>{{else}}<span class="crumb">{{T .Title}}</span>{{end}}
<span class="spacer"></span>
{{if .User.Superadmin}}<a class="toplink" href="/panel/instance">{{icon "server"}}Instance</a>{{end}}
</header>
<main>
{{if .OK}}<div class="flash ok" role="status">{{T .OK}}</div>{{end}}{{if .Err}}<div class="flash err" role="alert">{{T .Err}}</div>{{end}}
{{end}}

{{define "foot"}}</main></div></div></body></html>{{end}}

{{define "csrf"}}<input type="hidden" name="csrf" value="{{.}}">{{end}}

{{define "message"}}<!DOCTYPE html><html lang="{{lang}}"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{T .Title}} · FireGuild</title>{{template "css"}}</head><body><main style="margin:12vh auto;max-width:480px">
<div class="card" style="padding:28px"><a class="logo" href="/panel/" style="color:var(--text);padding:0 0 18px">{{brand}}<span>FireGuild</span></a><h1>{{T .Title}}</h1><p class="muted">{{T .Message}}</p><p><a href="/panel/">Back to the panel</a></p></div></main></body></html>{{end}}
`
