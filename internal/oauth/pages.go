package oauth

import (
	"html/template"
	"net/http"
)

var pages = template.Must(template.New("layout").Parse(`{{define "top"}}<!DOCTYPE html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.Title}} · FireGuild</title>
<style>
:root{color-scheme:light dark;--bg:#f6f5f2;--card:#fff;--text:#1c1b19;--muted:#6b6862;--line:#e3e0da;--accent:#c2410c;--accent-text:#fff;--warn:#b42318}
@media (prefers-color-scheme:dark){:root{--bg:#161513;--card:#201f1c;--text:#efece6;--muted:#a19d95;--line:#34322e;--accent:#f97316;--accent-text:#1c1b19;--warn:#f97066}}
*{box-sizing:border-box}body{margin:0;min-height:100vh;display:grid;place-items:center;background:var(--bg);color:var(--text);font:15px/1.5 system-ui,-apple-system,"Segoe UI",sans-serif;padding:24px}
main{width:100%;max-width:440px;background:var(--card);border:1px solid var(--line);border-radius:12px;padding:28px}
.brand{font-weight:600;letter-spacing:.02em;color:var(--muted);font-size:13px;margin-bottom:18px}.brand b{color:var(--accent)}
h1{font-size:20px;margin:0 0 6px}p{margin:0 0 14px;color:var(--muted)}
label{display:block;font-size:13px;font-weight:600;margin:14px 0 6px}
input[type=text],input[type=password],select{width:100%;padding:10px 12px;border:1px solid var(--line);border-radius:8px;background:transparent;color:var(--text);font:inherit}
input:focus-visible,select:focus-visible,button:focus-visible{outline:2px solid var(--accent);outline-offset:2px}
.scope{display:flex;gap:10px;align-items:flex-start;padding:10px 0;border-top:1px solid var(--line)}.scope:first-of-type{border-top:0}
.scope input{margin-top:4px}.scope span{display:block;font-size:13px;color:var(--muted)}
.row{display:flex;gap:10px;margin-top:22px}button{flex:1;padding:11px 14px;border-radius:8px;border:1px solid var(--line);background:transparent;color:var(--text);font:inherit;font-weight:600;cursor:pointer}
a.button{flex:1;display:block;text-align:center;padding:11px 14px;border-radius:8px;font-weight:600;text-decoration:none}
button.primary,a.button.primary{background:var(--accent);border-color:var(--accent);color:var(--accent-text)}
.error{color:var(--warn);font-weight:600}.who{font-size:13px;color:var(--muted);margin-top:18px}.who form{display:inline}.link{border:0;padding:0;background:none;color:var(--accent);font-weight:400;cursor:pointer}
code{font-size:13px}
</style></head><body><main><div class="brand"><b>FireGuild</b></div>{{end}}
{{define "bottom"}}</main></body></html>{{end}}

{{define "message"}}{{template "top" .}}<h1>{{.Title}}</h1><p>{{.Message}}</p>{{if .Link}}<div class="row"><a class="button primary" href="{{.Link}}">{{.LinkText}}</a></div>{{end}}{{template "bottom"}}{{end}}

{{define "login"}}{{template "top" .}}
<h1>Sign in</h1><p>{{if .ClientName}}<strong>{{.ClientName}}</strong> wants to connect to FireGuild.{{else}}Sign in to FireGuild.{{end}}</p>
{{if .Error}}<p class="error" role="alert">{{.Error}}</p>{{end}}
<form method="post" action="/oauth/login">
<input type="hidden" name="csrf" value="{{.CSRF}}"><input type="hidden" name="continue" value="{{.Continue}}">
<label for="login">User or e-mail</label><input id="login" name="login" type="text" autocomplete="username" required autofocus value="{{.Login}}">
<label for="password">Password</label><input id="password" name="password" type="password" autocomplete="current-password" required>
<div class="row"><button class="primary" type="submit">Sign in</button></div>
</form>{{template "bottom"}}{{end}}

{{define "consent"}}{{template "top" .}}
<h1>Allow {{.ClientName}}?</h1>
<p>It will act as <strong>{{.User}}</strong> and return to <code>{{.RedirectHost}}</code></p>
{{if .Error}}<p class="error" role="alert">{{.Error}}</p>{{end}}
<form method="post" action="/oauth/authorize">
<input type="hidden" name="csrf" value="{{.CSRF}}">
{{range $k, $v := .Params}}<input type="hidden" name="{{$k}}" value="{{$v}}">{{end}}
<label for="org">Organization</label>
<select id="org" name="org">{{range .Orgs}}<option value="{{.Org}}">{{.Org}} ({{.Role}})</option>{{end}}</select>
<label for="project">Project</label>
<select id="project" name="project"><option value="">Any project (chosen per folder)</option>{{range .Projects}}<option value="{{.}}">{{.}}</option>{{end}}</select>
<label>Permissions</label>
{{range .Scopes}}<div class="scope"><input type="checkbox" id="s-{{.Name}}" name="scope_grant" value="{{.Name}}"{{if .Checked}} checked{{end}}>
<label for="s-{{.Name}}" style="margin:0;font-weight:400"><strong>{{.Name}}</strong><span>{{.Help}}</span></label></div>{{end}}
<div class="row"><button type="submit" name="decision" value="deny">Deny</button><button class="primary" type="submit" name="decision" value="allow">Allow</button></div>
</form>
<div class="who">Signed in as {{.User}} · <form method="post" action="/oauth/logout"><input type="hidden" name="csrf" value="{{.CSRF}}"><input type="hidden" name="continue" value="{{.Continue}}"><button class="link" type="submit">use another account</button></form></div>
{{template "bottom"}}{{end}}

{{define "invite"}}{{template "top" .}}
<h1>Set your password</h1><p>Account <strong>{{.User}}</strong>. Use at least {{.Min}} characters.</p>
{{if .Error}}<p class="error" role="alert">{{.Error}}</p>{{end}}
<form method="post">
<input type="hidden" name="csrf" value="{{.CSRF}}">
<label for="password">New password</label><input id="password" name="password" type="password" autocomplete="new-password" minlength="{{.Min}}" required autofocus>
<label for="confirm">Repeat it</label><input id="confirm" name="confirm" type="password" autocomplete="new-password" minlength="{{.Min}}" required>
<div class="row"><button class="primary" type="submit">Save password</button></div>
</form>{{template "bottom"}}{{end}}
`))

// render writes an HTML page with headers that keep it out of frames and caches.
func render(w http.ResponseWriter, status int, name string, data map[string]any) {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'")
	h.Set("Referrer-Policy", "no-referrer")
	w.WriteHeader(status)
	_ = pages.ExecuteTemplate(w, name, data)
}

func message(w http.ResponseWriter, status int, title, msg string) {
	render(w, status, "message", map[string]any{"Title": title, "Message": msg})
}
