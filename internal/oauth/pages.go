package oauth

import (
	"html/template"
	"net/http"
	"strings"

	"github.com/phmotad/fireguild/internal/i18n"
)

// funcs: capital writes a role ("owner") as the catalog has it ("Owner").
var funcs = template.FuncMap{
	"capital": func(s string) string {
		if s == "" {
			return s
		}
		return strings.ToUpper(s[:1]) + s[1:]
	},
}

// pages holds the sign-in pages once per language.
var pages = func() map[string]*template.Template {
	m := map[string]*template.Template{}
	for _, lang := range i18n.Langs {
		m[lang] = template.Must(i18n.Localize("layout", pageSource, lang, funcs))
	}
	return m
}()

const pageSource = `{{define "top"}}<!DOCTYPE html>
<html lang="{{lang}}"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{T .Title}} · FireGuild</title>
<style>
:root{color-scheme:light dark;--sans:Inter,"Segoe UI Variable Text","Segoe UI",system-ui,-apple-system,sans-serif;--display:"Space Grotesk","Segoe UI Variable Display","Segoe UI",system-ui,sans-serif;--bg:#F4F5F7;--card:#fff;--text:#15171A;--muted:#5B616B;--line:#E3E6EA;--field:#D5D9DF;--accent:#C2410C;--accent-hover:#A5370A;--accent-text:#fff;--accent-soft:#FFF1EB;--link:#1F4FD8;--warn:#B42318}
@media (prefers-color-scheme:dark){:root{--bg:#0E1013;--card:#16191E;--text:#E8EBEF;--muted:#9AA1AC;--line:#272B32;--field:#353A42;--accent:#E4572E;--accent-hover:#F06A42;--accent-text:#1A0A03;--accent-soft:#2A1810;--link:#86A8FF;--warn:#F97066}}
*{box-sizing:border-box}body{margin:0;min-height:100vh;display:grid;place-items:center;background:var(--bg);color:var(--text);font:15px/1.5 var(--sans);padding:24px;-webkit-font-smoothing:antialiased}
main{width:100%;max-width:440px;background:var(--card);border:1px solid var(--line);border-radius:16px;padding:32px;box-shadow:0 1px 2px rgba(16,24,40,.06),0 12px 32px rgba(16,24,40,.06)}
.brand{display:flex;align-items:center;gap:10px;margin-bottom:24px;font:600 19px/1 var(--display);letter-spacing:-.01em}.brand svg{width:30px;height:30px}
h1{font:600 24px/1.2 var(--display);letter-spacing:-.02em;margin:0 0 6px}p{margin:0 0 14px;color:var(--muted)}
a{color:var(--link)}
label{display:block;font-size:13px;font-weight:600;margin:16px 0 6px}
input[type=text],input[type=password],select{width:100%;height:44px;padding:0 12px;border:1px solid var(--field);border-radius:10px;background:var(--card);color:var(--text);font:inherit}
input:focus,select:focus{outline:none;border-color:var(--accent);box-shadow:0 0 0 3px var(--accent-soft)}button:focus-visible,a:focus-visible{outline:2px solid var(--accent);outline-offset:2px}
.scope{display:flex;gap:10px;align-items:flex-start;padding:12px 0;border-top:1px solid var(--line)}.scope:first-of-type{border-top:0}
.scope input{margin-top:4px;accent-color:var(--accent)}.scope span{display:block;font-size:13px;color:var(--muted)}
.row{display:flex;gap:10px;margin-top:24px}button{flex:1;height:44px;padding:0 16px;border-radius:10px;border:1px solid var(--field);background:var(--card);color:var(--text);font:inherit;font-weight:600;cursor:pointer}
a.button{flex:1;display:flex;align-items:center;justify-content:center;height:44px;padding:0 16px;border-radius:10px;font-weight:600;text-decoration:none}
button.primary,a.button.primary{background:var(--accent);border-color:var(--accent);color:var(--accent-text)}button.primary:hover,a.button.primary:hover{background:var(--accent-hover)}
.error{color:var(--warn);font-weight:600}.who{font-size:13px;color:var(--muted);margin-top:20px}.who form{display:inline}.link{border:0;padding:0;height:auto;background:none;color:var(--link);font-weight:400;cursor:pointer}
code{font-size:13px}
</style></head><body><main><div class="brand"><svg viewBox="0 0 24 24" aria-hidden="true"><path d="M12 2.5l8 3v6.5c0 5-3.4 8.6-8 10-4.6-1.4-8-5-8-10V5.5z" fill="#E4572E"/><path d="M12 7c.5 2 2.8 3 2.8 5.8A2.8 2.8 0 0 1 12 15.6a2.8 2.8 0 0 1-2.8-2.8c0-1.4.8-2.2 1.4-2.8.2 1 .7 1.5 1.2 1.6C11.4 10 11.2 8.5 12 7z" fill="#FFF4EC"/></svg>FireGuild</div>{{end}}
{{define "bottom"}}</main></body></html>{{end}}

{{define "message"}}{{template "top" .}}<h1>{{T .Title}}</h1><p>{{T .Message}}</p>{{if .Link}}<div class="row"><a class="button primary" href="{{.Link}}">{{T .LinkText}}</a></div>{{end}}{{template "bottom"}}{{end}}

{{define "login"}}{{template "top" .}}
<h1>Sign in</h1><p>{{if .ClientName}}<strong>{{.ClientName}}</strong> wants to connect to FireGuild.{{else}}Sign in to FireGuild.{{end}}</p>
{{if .Error}}<p class="error" role="alert">{{T .Error}}</p>{{end}}
<form method="post" action="/oauth/login">
<input type="hidden" name="csrf" value="{{.CSRF}}"><input type="hidden" name="continue" value="{{.Continue}}">
<label for="login">User or e-mail</label><input id="login" name="login" type="text" autocomplete="username" required autofocus value="{{.Login}}">
<label for="password">Password</label><input id="password" name="password" type="password" autocomplete="current-password" required>
<div class="row"><button class="primary" type="submit">Sign in</button></div>
</form>{{template "bottom"}}{{end}}

{{define "consent"}}{{template "top" .}}
<h1>Allow {{.ClientName}}?</h1>
<p>It will act as <strong>{{.User}}</strong> and return to <code>{{.RedirectHost}}</code></p>
{{if .Error}}<p class="error" role="alert">{{T .Error}}</p>{{end}}
<form method="post" action="/oauth/authorize">
<input type="hidden" name="csrf" value="{{.CSRF}}">
{{range $k, $v := .Params}}<input type="hidden" name="{{$k}}" value="{{$v}}">{{end}}
<label for="org">Organization</label>
<select id="org" name="org">{{range .Orgs}}<option value="{{.Org}}">{{.Org}} ({{T (capital .Role)}})</option>{{end}}</select>
<label for="project">Project</label>
<select id="project" name="project"><option value="">Any project (chosen per folder)</option>{{range .Projects}}<option value="{{.}}">{{.}}</option>{{end}}</select>
<label>Permissions</label>
{{range .Scopes}}<div class="scope"><input type="checkbox" id="s-{{.Name}}" name="scope_grant" value="{{.Name}}"{{if .Checked}} checked{{end}}>
<label for="s-{{.Name}}" style="margin:0;font-weight:400"><strong>{{.Name}}</strong><span>{{T .Help}}</span></label></div>{{end}}
<div class="row"><button type="submit" name="decision" value="deny">Deny</button><button class="primary" type="submit" name="decision" value="allow">Allow</button></div>
</form>
<div class="who">Signed in as {{.User}} · <form method="post" action="/oauth/logout"><input type="hidden" name="csrf" value="{{.CSRF}}"><input type="hidden" name="continue" value="{{.Continue}}"><button class="link" type="submit">use another account</button></form></div>
{{template "bottom"}}{{end}}

{{define "invite"}}{{template "top" .}}
<h1>Set your password</h1><p>Account <strong>{{.User}}</strong>. Use at least {{.Min}} characters.</p>
{{if .Error}}<p class="error" role="alert">{{T .Error}}</p>{{end}}
<form method="post">
<input type="hidden" name="csrf" value="{{.CSRF}}">
<label for="password">New password</label><input id="password" name="password" type="password" autocomplete="new-password" minlength="{{.Min}}" required autofocus>
<label for="confirm">Repeat it</label><input id="confirm" name="confirm" type="password" autocomplete="new-password" minlength="{{.Min}}" required>
<div class="row"><button class="primary" type="submit">Save password</button></div>
</form>{{template "bottom"}}{{end}}
`

// render writes an HTML page with headers that keep it out of frames and caches.
// The page is in the language the request asks for.
func render(w http.ResponseWriter, r *http.Request, status int, name string, data map[string]any) {
	lang := i18n.Pick(r)
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Content-Language", lang)
	h.Set("Vary", "Accept-Language, Cookie")
	w.WriteHeader(status)
	_ = pages[lang].ExecuteTemplate(w, name, data)
}

func message(w http.ResponseWriter, r *http.Request, status int, title, msg string) {
	render(w, r, status, "message", map[string]any{"Title": title, "Message": msg})
}
