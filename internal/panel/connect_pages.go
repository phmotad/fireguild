package panel

const connectTemplates = `
{{define "connectors"}}{{template "head" .}}{{$d := .D}}
<h1>Connectors</h1><p class="lead">Other systems your agents reach through FireGuild: trackers, monitoring, docs. The hub calls them with the credential the organization set up, never your agent's token, offers only the tools an admin enabled, to the projects, teams and people granted, and records every call.</p>

<h2>Yours</h2>
{{if $d.Offers}}<table><tr><th>Connector</th><th>Granted through</th><th>Tools your agents see</th></tr>
{{range $d.Offers}}<tr><td><strong>{{.Connector.Name}}</strong></td><td>{{join .Via ", "}}</td><td>{{if .Tools}}{{range $i, $t := .Tools}}{{if $i}}, {{end}}<code>{{$t}}</code>{{end}}{{else}}<span class="muted">none enabled yet</span>{{end}}</td></tr>{{end}}</table>
<p class="muted">A project grant counts in sessions of that project (the <code>Fireguild-Project</code> header that <code>fireguild setup</code> writes). Tokens need the <code>connectors:use</code> scope; new tools show up in the agent's next session.</p>
{{else}}<div class="card muted">No connector is granted to you{{if .Admin}} yet{{end}}.</div>{{end}}

{{if .Admin}}<h2>All connectors</h2>
{{if not $d.Secrets}}<div class="flash err" role="status">The server has no master key (<code>FIREGUILD_SECRET_KEY</code>), so it cannot store credentials. Connectors without one still work.</div>{{end}}
<table><tr><th>Name</th><th>Address</th><th>Credential</th><th>Tools</th><th>Granted to</th><th>Last read</th></tr>
{{range $d.Connectors}}<tr><td><a href="/panel/o/{{$.Org}}/connectors/{{.Slug}}"><strong>{{.Name}}</strong></a>{{if .Title}} <span class="muted">{{.Slug}}</span>{{end}}{{if .Disabled}} <span class="badge">off</span>{{end}}</td>
<td class="muted"><code>{{.URL}}</code></td><td>{{if eq .Auth "org"}}<span class="badge medium">organization</span>{{else}}<span class="muted">none</span>{{end}}</td>
<td>{{.Live}} of {{.Tools}} on{{if .Held}} <span class="badge high">{{.Held}} changed</span>{{end}}</td>
<td>{{range $i, $g := .Grants}}{{if $i}}, {{end}}{{$g.Kind}} {{$g.Subject}}{{else}}<span class="muted">nobody</span>{{end}}</td>
<td>{{if .SyncError}}<span class="badge high" title="{{.SyncError}}">failed</span>{{else}}{{date .SyncedAt}}{{end}}</td></tr>
{{else}}<tr><td colspan="6" class="muted">No connectors yet. Add one below.</td></tr>{{end}}</table>

<form class="card" method="post" style="margin-top:10px">{{template "csrf" .CSRF}}<input type="hidden" name="action" value="add">
<h3 style="margin:0 0 8px;font-size:15px">Add a remote MCP server</h3>
<div class="inline"><div><label for="cs">Name</label><input id="cs" name="slug" type="text" required pattern="[a-z0-9][a-z0-9-]*[a-z0-9]" placeholder="linear"></div>
<div><label for="ct">Title (optional)</label><input id="ct" name="title" type="text" placeholder="Linear"></div>
<div style="flex:2"><label for="cu">Address</label><input id="cu" name="url" type="text" inputmode="url" required placeholder="https://mcp.example.com/mcp"></div></div>
{{template "credential" (list "none" "Authorization" (printf "%t" .Owner) (printf "%t" $d.Secrets))}}
<div class="inline"><p class="muted" style="margin:0;flex:3">The name prefixes the tools agents see (<code>linear__create_issue</code>). Adding reads the server's tools; they come disabled until you enable them on the connector's page.</p><button class="primary" type="submit">Add connector</button></div></form>

<h2>Recent calls</h2>{{template "calls" $d.Calls}}{{end}}
{{template "foot"}}{{end}}

{{define "credential"}}{{$auth := index . 0}}{{$owner := eq (index . 2) "true"}}{{$secrets := eq (index . 3) "true"}}
<div class="inline"><div><label for="ca">Credential</label><select id="ca" name="auth"><option value="none"{{if eq $auth "none"}} selected{{end}}>None</option>{{if $owner}}<option value="org"{{if eq $auth "org"}} selected{{end}}>Organization account</option>{{end}}</select></div>
{{if $owner}}<div><label for="ch">Header</label><input id="ch" name="header" type="text" value="{{index . 1}}"></div>
<div style="flex:2"><label for="ck">Token or key (stored sealed; empty keeps the current one)</label><input id="ck" name="secret" type="password" autocomplete="off"{{if not $secrets}} disabled placeholder="needs FIREGUILD_SECRET_KEY on the server"{{end}}></div>{{end}}</div>
<p class="muted" style="margin:4px 0 10px">{{if $owner}}With an organization credential, every call of everyone granted acts as that one account, and the record says so. A bare token in Authorization is sent as <code>Bearer</code>.{{else}}Only an owner sets an organization credential: everyone granted would act through it.{{end}}</p>{{end}}

{{define "calls"}}{{if .}}<table><tr><th>When</th><th>Who</th><th>Tool</th><th>Result</th><th>Time</th><th>Client · project</th></tr>
{{range .}}<tr><td>{{date .At}}</td><td>{{.User}}</td><td><code>{{.Connector}}__{{.Tool}}</code>{{if eq .Credential "org"}} <span class="muted">as the organization</span>{{end}}</td>
<td>{{if eq .Status "ok"}}<span class="badge ok">ok</span>{{else if eq .Status "tool_error"}}<span class="badge medium">tool error</span>{{else if eq .Status "denied"}}<span class="badge">denied</span>{{else}}<span class="badge high" title="{{.Error}}">failed</span>{{end}}</td>
<td>{{.Duration}} ms</td><td class="muted">{{.Client}}{{if .Project}} · {{.Project}}{{end}}</td></tr>
{{if .Error}}<tr><td></td><td colspan="5" class="muted">{{.Error}}</td></tr>{{end}}{{end}}</table>
<p class="muted">The arguments are not kept, only their fingerprint (SHA-256), to tell repeated calls apart.</p>
{{else}}<div class="card muted">No calls yet.</div>{{end}}{{end}}

{{define "connector"}}{{template "head" .}}{{$d := .D}}{{$c := $d.C}}
<p class="muted"><a href="/panel/o/{{.Org}}/connectors">Connectors</a> /</p>
<h1>{{$c.Name}} {{if $c.Disabled}}<span class="badge">off</span>{{end}}</h1>
<p class="lead"><code>{{$c.URL}}</code> · {{if eq $c.Auth "org"}}organization credential in <code>{{$c.Header}}</code> (<code>{{$c.SecretHint}}</code>){{else}}no credential{{end}} · tools read {{date $c.SyncedAt}}</p>
{{if $c.SyncError}}<div class="flash err" role="status">The last read failed: {{$c.SyncError}}</div>{{end}}

<h2>Tools</h2>
<form method="post">{{template "csrf" .CSRF}}<input type="hidden" name="action" value="tools">
<table><tr><th style="width:28px"></th><th>Tool agents see</th><th>What it does</th></tr>
{{range $d.Tools}}<tr{{if .Changed}} class="late"{{end}}><td><input type="checkbox" name="tool" value="{{.Name}}" aria-label="Enable {{.Name}}"{{if and .Enabled (not .Changed)}} checked{{end}}{{if .Gone}} disabled{{end}}></td>
<td><code>{{.FullName}}</code>{{if .ReadOnly}} <span class="badge ok">read-only</span>{{end}}{{if .Changed}} <span class="badge high">changed</span>{{end}}{{if .Gone}} <span class="badge">gone</span>{{end}}</td>
<td class="muted">{{if .Changed}}<strong>The server changed this tool since it was approved; it is held until you enable it again. Read its description first.</strong><br>{{end}}{{.Description}}</td></tr>
{{else}}<tr><td colspan="3" class="muted">No tools read yet. Read them below.</td></tr>{{end}}</table>
<div class="inline" style="margin-top:10px"><p class="muted" style="margin:0;flex:3">Only checked tools are offered. Tools that write to the other system act as {{if eq $c.Auth "org"}}the organization's account{{else}}the hub{{end}}: enable what agents need, nothing more.</p><button class="primary" type="submit">Save tools</button></div></form>
<form method="post" style="margin-top:8px">{{template "csrf" .CSRF}}<input type="hidden" name="action" value="sync"><button type="submit">Read the tools again</button></form>

<h2>Granted to</h2>
<table><tr><th>Who</th><th>Since</th><th></th></tr>
{{range $d.Grants}}<tr><td>{{.Kind}} <strong>{{.Subject}}</strong></td><td class="muted">{{date .CreatedAt}} by {{.CreatedBy}}</td>
<td><form method="post">{{template "csrf" $.CSRF}}<input type="hidden" name="action" value="revoke"><input type="hidden" name="grant" value="{{.Kind}}:{{.Subject}}"><button class="small danger" type="submit">Remove</button></form></td></tr>
{{else}}<tr><td colspan="3" class="muted">Nobody yet: no agent sees these tools.</td></tr>{{end}}</table>
<form class="card inline" method="post" style="margin-top:10px">{{template "csrf" .CSRF}}<input type="hidden" name="action" value="grant">
<div style="flex:3"><label for="cg">Grant to</label><select id="cg" name="grant">
<optgroup label="Projects (in their sessions)">{{range $d.Projects}}<option value="project:{{.Slug}}">project {{.Slug}}</option>{{end}}</optgroup>
<optgroup label="Teams">{{range $d.Teams}}<option value="team:{{.Slug}}">team {{.Slug}}</option>{{end}}</optgroup>
<optgroup label="People and service accounts">{{range $d.Members}}<option value="user:{{.UserID}}">{{.UserID}}{{if .Name}} ({{.Name}}){{end}}</option>{{end}}</optgroup></select></div>
<button class="primary" type="submit">Grant</button></form>

<h2>Settings</h2>
{{if $d.Editable}}<form class="card" method="post">{{template "csrf" .CSRF}}<input type="hidden" name="action" value="save">
<div class="inline"><div><label for="et">Title</label><input id="et" name="title" type="text" value="{{$c.Title}}"></div>
<div style="flex:2"><label for="eu">Address</label><input id="eu" name="url" type="text" inputmode="url" required value="{{$c.URL}}"></div></div>
{{template "credential" (list $c.Auth (or $c.Header "Authorization") (printf "%t" .Owner) (printf "%t" $d.Secrets))}}
<button class="primary" type="submit">Save</button></form>
{{else}}<div class="card muted">This connector holds the organization's credential: only an owner changes its address or credential, or removes it.</div>{{end}}
<div class="inline" style="margin-top:10px">
<form method="post">{{template "csrf" .CSRF}}<input type="hidden" name="action" value="{{if $c.Disabled}}on{{else}}off{{end}}"><button type="submit">{{if $c.Disabled}}Turn on{{else}}Turn off{{end}}</button></form>
{{if $d.Editable}}<form method="post" class="inline" style="flex:2">{{template "csrf" .CSRF}}<input type="hidden" name="action" value="remove">
<div><input name="confirm" type="text" placeholder="type {{$c.Slug}} to remove" aria-label="Type the connector's name to remove it"></div><button class="danger" type="submit">Remove</button></form>{{end}}</div>

<h2>Calls</h2>{{template "calls" $d.Calls}}
{{template "foot"}}{{end}}
`
