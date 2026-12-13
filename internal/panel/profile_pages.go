package panel

const profileTemplates = `
{{define "profile"}}{{template "head" .}}{{$d := .D}}{{$p := $d.Prefs}}
<div class="pagehead"><div><h1>Profile and preferences</h1><p class="lead">How the panel looks and speaks for you. Each person has their own; nobody else sees them.</p></div></div>
<div class="twocol"><div class="main">
<form class="card" method="post" action="/panel/me">{{template "csrf" .CSRF}}
<h2 style="margin-top:0">Appearance</h2>
<div class="field"><span class="label">Theme</span><div class="seg" role="radiogroup" aria-label="Theme">
<label><input type="radio" name="theme" value="light"{{if eq $p.Theme "light"}} checked{{end}}>{{icon "sun"}}Light</label>
<label><input type="radio" name="theme" value="dark"{{if eq $p.Theme "dark"}} checked{{end}}>{{icon "moon"}}Dark</label>
<label><input type="radio" name="theme" value="system"{{if not $p.Theme}} checked{{end}}>{{icon "monitor"}}Same as the system</label></div></div>
<div class="field"><span class="label">Density</span><div class="seg" role="radiogroup" aria-label="Density">
<label><input type="radio" name="density" value="comfortable"{{if ne $p.Density "compact"}} checked{{end}}>Comfortable</label>
<label><input type="radio" name="density" value="compact"{{if eq $p.Density "compact"}} checked{{end}}>Compact</label></div>
<p class="hint">Compact fits more rows in tables and on the board.</p></div>
<h2>Language and region</h2>
<div class="field"><label for="lang">Language</label><select id="lang" name="lang" style="max-width:320px"><option value=""{{if not $p.Lang}} selected{{end}}>Same as the browser ({{index $d.LangNames $d.Browser}})</option>{{range $d.Langs}}<option value="{{.}}"{{if eq . $p.Lang}} selected{{end}}>{{index $d.LangNames .}}</option>{{end}}</select>
<p class="hint">Every page, date and message follows it.</p></div>
<div class="field"><label for="tz">Time zone</label><select id="tz" name="tz" style="max-width:320px"><option value=""{{if not $p.TimeZone}} selected{{end}}>Same as the server ({{$d.ServerZone}})</option>{{range $d.Zones}}<option value="{{.}}"{{if eq . $p.TimeZone}} selected{{end}}>{{words .}}</option>{{end}}</select>
<p class="hint">Dates and times are shown in it.</p></div>
<button class="primary" type="submit">{{icon "check"}}Save preferences</button>
</form></div>
<div class="aside"><div class="card"><h2 style="margin-top:0">Account</h2>
<div style="display:flex;gap:12px;align-items:center;margin-bottom:14px">{{$name := .User.ID}}{{if .User.Name}}{{$name = .User.Name}}{{end}}<span class="avatar" style="width:44px;height:44px;font-size:14px">{{initials $name}}</span><div><strong>{{$name}}</strong><div class="muted">{{.User.Email}}</div></div></div>
<p class="muted" style="margin:0 0 4px">User ID</p><p><code>{{.User.ID}}</code></p>
<p class="muted" style="margin:0 0 4px">Member since</p><p>{{day .User.CreatedAt}}</p>
{{if .User.Superadmin}}<p><span class="badge acc">Superadmin</span></p>{{end}}
<form method="post" action="/oauth/logout">{{template "csrf" .CSRF}}<input type="hidden" name="continue" value="/panel/"><button class="danger" type="submit">{{icon "signout"}}Sign out</button></form></div>
{{if .Orgs}}<div class="card"><h2 style="margin-top:0">Your organizations</h2><div class="list">{{range .Orgs}}<a href="/panel/o/{{.Org}}/"><span class="avatar sq">{{initials .Org}}</span><span class="txt"><strong>{{.Org}}</strong><span>{{label "role" .Role}}</span></span>{{icon "chevron"}}</a>{{end}}</div></div>{{end}}
</div></div>
{{template "foot"}}{{end}}

{{define "review"}}{{template "head" .}}{{$d := .D}}
<div class="pagehead"><div><h1>Review inbox</h1><p class="lead">Everything that waits for your decision, in one place: skill proposals, memory to review, your suggestions and curation.</p></div></div>
<nav class="tabs" aria-label="Filter by type">
<a href="?"{{if not $d.Tab}} class="on"{{end}}>All <span class="badge">{{$d.All}}</span></a>
<a href="?type=skill"{{if eq $d.Tab "skill"}} class="on"{{end}}>Skills <span class="badge">{{index $d.Counts "skill"}}</span></a>
{{if $d.MemoryOn}}<a href="?type=memory"{{if eq $d.Tab "memory"}} class="on"{{end}}>Memory <span class="badge">{{index $d.Counts "memory"}}</span></a>
<a href="?type=suggestion"{{if eq $d.Tab "suggestion"}} class="on"{{end}}>Your suggestions <span class="badge">{{index $d.Counts "suggestion"}}</span></a>{{end}}
{{if $d.CurationOn}}<a href="?type=curation"{{if eq $d.Tab "curation"}} class="on"{{end}}>Curation <span class="badge">{{index $d.Counts "curation"}}</span></a>{{end}}
</nav>
{{if $d.Rows}}<div class="card" style="padding:4px 20px"><div class="list">{{range $d.Rows}}
<a href="{{.Link}}"><span class="ico">{{if eq .Type "skill"}}{{icon "catalog"}}{{else if eq .Type "curation"}}{{icon "audit"}}{{else}}{{icon "memory"}}{{end}}</span>
<span class="txt"><strong>{{.Title}}</strong><span>{{if eq .Type "skill"}}Skill proposal{{else if eq .Type "memory"}}Memory to review{{else if eq .Type "suggestion"}}Your suggestion{{else}}Curation{{end}}{{if .Sub}} · {{if eq .Type "skill"}}{{label "layer" .Sub}}{{else if eq .Type "curation"}}{{.Sub}}{{else}}{{label "kind" .Sub}}{{end}}{{end}}{{if .Who}} · {{.Who}}{{end}} · {{ago .When}}</span></span>
{{if .Late}}<span class="badge high">Late</span>{{end}}{{if .Risk}}<span class="badge {{.Risk}}">{{label "risk" .Risk}}</span>{{end}}{{icon "chevron"}}</a>{{end}}</div></div>
{{else}}<div class="card empty">{{icon "check"}}<strong>Nothing waits for you</strong><p>When agents propose skills or memory needs a decision, it shows up here.</p></div>{{end}}
<p class="muted" style="margin-top:16px">Full queues: <a href="/panel/o/{{.Org}}/proposals">skill proposals</a>{{if $d.MemoryOn}} · <a href="/panel/o/{{.Org}}/memory-review">memory review</a>{{end}}{{if $d.CurationOn}} · <a href="/panel/o/{{.Org}}/curation">curation</a>{{end}}</p>
{{template "foot"}}{{end}}
`
