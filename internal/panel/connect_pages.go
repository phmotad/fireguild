package panel

const connectTemplates = `
{{define "connectors"}}{{template "head" .}}{{$d := .D}}
<h1>Connectors</h1><p class="lead">Other systems your agents reach through FireGuild: trackers, monitoring, docs. The hub calls them with the credential the organization set up, never your agent's token, offers only the tools an admin enabled, to the projects, teams and people granted, and records every call.</p>

{{if $d.Approvals}}<h2 id="approvals">Waiting for your approval</h2>
<p class="muted">Your agent called tools that ask first. Read the arguments: approve to let that exact call run once (ask the agent to call again within 30 minutes), or deny it.</p>
<div class="scroll"><table><tr><th>When</th><th>Tool</th><th>Arguments</th><th></th></tr>
{{range $d.Approvals}}<tr><td class="muted">{{date .CreatedAt}}</td><td><code>{{.FullName}}</code></td><td><pre style="margin:0;white-space:pre-wrap;max-width:520px;max-height:220px;overflow:auto">{{.Args}}</pre></td>
<td><form method="post">{{template "csrf" $.CSRF}}<input type="hidden" name="id" value="{{.ID}}"><button class="small primary" type="submit" name="action" value="approve">Approve once</button> <button class="small danger" type="submit" name="action" value="deny">Deny</button></form></td></tr>{{end}}</table></div>{{end}}

<h2>Yours</h2>
{{if $d.Offers}}<div class="scroll"><table><tr><th>Connector</th><th>Granted through</th><th>Tools your agents see</th><th>Your account</th></tr>
{{range $d.Offers}}<tr><td><strong>{{.Connector.Name}}</strong></td><td>{{join .Via ", "}}</td><td>{{if .Tools}}{{range $i, $t := .Tools}}{{if $i}}, {{end}}<code>{{$t}}</code>{{end}}{{else}}<span class="muted">none enabled yet</span>{{end}}</td>
<td>{{template "account" (dict "CSRF" $.CSRF "Org" $.Org "C" .Connector "A" .Account "Back" "")}}</td></tr>{{end}}</table></div>
<p class="muted">A project grant counts in sessions of that project (the header <code>Fireguild-Project</code>, written by <code>fireguild setup</code>). Tokens need the <code>connectors:use</code> scope; new tools show up in the agent's next session.</p>
{{else}}<div class="card muted">No connector is granted to you{{if .Admin}} yet{{end}}.</div>{{end}}

{{if .Admin}}<h2>All connectors</h2>
{{if not $d.Secrets}}<div class="flash err" role="status">The server has no master key (<code>FIREGUILD_SECRET_KEY</code>), so it cannot store credentials. Connectors without one still work.</div>{{end}}
<div class="scroll"><table><tr><th>Name</th><th>Address</th><th>Credential</th><th>Tools</th><th>Granted to</th><th>Last read</th></tr>
{{range $d.Connectors}}<tr><td><a href="/panel/o/{{$.Org}}/connectors/{{.Slug}}"><strong>{{.Name}}</strong></a>{{if .Title}} <span class="muted">{{.Slug}}</span>{{end}}{{if .Disabled}} <span class="badge">turned off</span>{{end}}</td>
<td class="muted">{{if eq .Kind "openapi"}}<span class="badge">OpenAPI</span> {{end}}<code>{{.Destination}}</code></td><td>{{if eq .Auth "org"}}<span class="badge medium">organization</span>{{else if eq .Auth "user"}}each person (OAuth){{else if eq .Auth "user_key"}}each person (key){{else}}<span class="muted">none</span>{{end}}</td>
<td>{{T "%d of %d on" .Live .Tools}}{{if .Held}} <span class="badge high">{{.Held}} changed</span>{{end}}</td>
<td>{{range $i, $g := .Grants}}{{if $i}}, {{end}}{{label "kind" $g.Kind}} {{$g.Subject}}{{else}}<span class="muted">nobody</span>{{end}}</td>
<td>{{if .SyncError}}<span class="badge high" title="{{.SyncError}}">failed</span>{{else}}{{date .SyncedAt}}{{end}}</td></tr>
{{else}}<tr><td colspan="6" class="muted">No connectors yet. Add one below.</td></tr>{{end}}</table></div>

<form class="card" method="post" style="margin-top:10px">{{template "csrf" .CSRF}}<input type="hidden" name="action" value="add">
<h3 style="margin:0 0 8px;font-size:15px">Add a connector</h3>
<div class="inline"><div><label for="cs">Name</label><input id="cs" name="slug" type="text" required pattern="[a-z0-9][a-z0-9\-]*[a-z0-9]" placeholder="linear"></div>
<div><label for="ct">Title (optional)</label><input id="ct" name="title" type="text" placeholder="Linear"></div>
<div><label for="ck2">Kind</label><select id="ck2" name="kind"><option value="mcp">MCP server</option><option value="openapi">HTTP API (OpenAPI)</option></select></div>
<div style="flex:2"><label for="cu">Address of the MCP server or the OpenAPI document</label><input id="cu" name="url" type="text" inputmode="url" placeholder="https://mcp.example.com/mcp"></div></div>
{{template "openapi" (list "" "")}}
{{template "credential" (list "none" "Authorization" (printf "%t" .Owner) (printf "%t" $d.Secrets) "")}}
<div class="inline"><p class="muted" style="margin:0;flex:3">The name prefixes the tools agents see (<code>linear__create_issue</code>). Adding reads the server's tools; they come disabled until you enable them on the connector's page.</p><button class="primary" type="submit">Add connector</button></div></form>

<h2 id="profiles">Profiles</h2>
<p class="muted">A profile is the set of tools a session lists up front (the header <code>Fireguild-Profile: dev</code>, or <code>fireguild setup -profile dev</code>); the rest stay reachable through <code>tools_search</code>. Without a profile a session lists every granted tool, up to 40. A profile never grants anything: grants still decide.</p>
<div class="scroll"><table><tr><th>Name</th><th>Tools</th><th>Changed</th><th></th></tr>
{{range $d.Profiles}}<tr><td><strong>{{.Name}}</strong></td><td>{{range $i, $t := .Tools}}{{if $i}}, {{end}}<code>{{$t}}</code>{{else}}<span class="muted">none</span>{{end}}</td><td class="muted">{{date .UpdatedAt}} by {{.UpdatedBy}}</td>
<td><form method="post">{{template "csrf" $.CSRF}}<input type="hidden" name="action" value="profile-remove"><input type="hidden" name="name" value="{{.Name}}"><button class="small danger" type="submit">Remove</button></form></td></tr>
{{else}}<tr><td colspan="4" class="muted">No profiles yet.</td></tr>{{end}}</table></div>
<form class="card" method="post" style="margin-top:10px">{{template "csrf" .CSRF}}<input type="hidden" name="action" value="profile">
<div class="inline"><div><label for="pn">Profile</label><input id="pn" name="name" type="text" required pattern="[a-z0-9][a-z0-9\-]*[a-z0-9]" placeholder="dev"></div>
<div style="flex:3"><label for="pt">Tools (connector__tool or connector__* for all of a connector; commas or lines). Saving a name that exists replaces it.</label><textarea id="pt" name="tools" rows="2" spellcheck="false" placeholder="tracker__*, monitoring__search_logs"></textarea></div></div>
<button class="primary" type="submit">Save profile</button></form>

<h2>Recent calls</h2>{{template "calls" $d.Calls}}
{{if $d.CodeMode}}<h2 id="code-runs">Code runs</h2>
<p class="muted">Code agents ran with <code>code_run</code>, in the sandbox. Each tool call it made is also in the calls above, marked <em>from code</em>. Tools that ask first never run from code.</p>
{{if $d.Runs}}<div class="scroll"><table><tr><th>When</th><th>Who</th><th>Result</th><th>Tool calls</th><th>Time</th><th>Client · project</th></tr>
{{range $d.Runs}}<tr><td>{{date .At}}</td><td>{{.User}}</td><td>{{if eq .Status "ok"}}<span class="badge ok">ok</span>{{else if eq .Status "running"}}<span class="badge">running</span>{{else}}<span class="badge high" title="{{.Error}}">error</span>{{end}}</td>
<td>{{.Calls}}</td><td>{{.DurationMS}} ms</td><td class="muted">{{.Client}}{{if .Project}} · {{.Project}}{{end}}</td></tr>
<tr><td></td><td colspan="5"><details><summary class="muted">code{{if .Error}} · {{.Error}}{{end}}</summary><pre style="margin:4px 0;white-space:pre-wrap;max-height:300px;overflow:auto">{{.Code}}</pre></details></td></tr>{{end}}</table></div>
{{else}}<div class="card muted">No code runs yet.</div>{{end}}{{end}}{{end}}
{{template "foot"}}{{end}}

{{define "credential"}}{{$auth := index . 0}}{{$owner := eq (index . 2) "true"}}{{$secrets := eq (index . 3) "true"}}
<div class="inline"><div><label for="ca">Credential</label><select id="ca" name="auth">
<option value="none"{{if eq $auth "none"}} selected{{end}}>None</option>
<option value="user"{{if eq $auth "user"}} selected{{end}}>Each person signs in (OAuth)</option>
<option value="user_key"{{if eq $auth "user_key"}} selected{{end}}>Each person gives a key</option>
{{if $owner}}<option value="org"{{if eq $auth "org"}} selected{{end}}>Organization account</option>{{end}}</select></div>
<div><label for="ch">Header (keys)</label><input id="ch" name="header" type="text" value="{{index . 1}}"></div>
{{if $owner}}<div style="flex:2"><label for="ck">Organization token or key (sealed; empty keeps it)</label><input id="ck" name="secret" type="password" autocomplete="off"{{if not $secrets}} disabled placeholder="needs FIREGUILD_SECRET_KEY on the server"{{end}}></div>{{end}}</div>
<details style="margin:6px 0"><summary class="muted">OAuth app registered by hand (only if the server registers no clients on its own)</summary>
<div class="inline" style="margin-top:6px"><div><label for="ci">Client ID</label><input id="ci" name="client_id" type="text" value="{{index . 4}}" autocomplete="off"></div>
<div><label for="cx">Client secret (sealed; empty keeps it)</label><input id="cx" name="client_secret" type="password" autocomplete="off"></div></div></details>
<p class="muted" style="margin:4px 0 10px"><strong>Each person</strong>: everyone granted connects their own account on this page, and the other system sees who did what; the hub keeps the tokens sealed and renews them. {{if $owner}}<strong>Organization account</strong>: every call of everyone granted acts as one account, and the record says so.{{else}}Only an owner sets an organization account.{{end}} A bare token in Authorization is sent as <code>Bearer</code>.</p>{{end}}

{{define "openapi"}}<details style="margin:6px 0"><summary class="muted">HTTP API (OpenAPI): base address, or paste the document</summary>
<div class="inline" style="margin-top:6px"><div style="flex:2"><label for="cb">API base address (empty takes the document's first server{{if index . 1}}, or keeps <code>{{index . 1}}</code>{{end}})</label><input id="cb" name="base_url" type="text" inputmode="url" placeholder="https://api.example.com/v1"></div></div>
<label for="cd">OpenAPI 3 document, JSON or YAML (instead of its address{{if eq (index . 0) "true"}}; empty keeps the one uploaded{{end}})</label><textarea id="cd" name="spec" rows="5" spellcheck="false" placeholder="openapi: 3.0.0"></textarea>
<p class="muted" style="margin:4px 0 0">Each operation becomes a tool (<code>tracker__getIssue</code>). Calls go only to the base address, never to one the document names later. Credentials: none, the organization's, or each person's key.</p></details>{{end}}

{{define "account"}}{{$c := .C}}{{$to := printf "/panel/o/%s/connectors/%s/account" .Org $c.Slug}}
{{if eq $c.Auth "user"}}{{if .A}}{{template "accountState" .A}}
<form method="post" action="{{$to}}" style="display:inline">{{template "csrf" .CSRF}}<input type="hidden" name="back" value="{{.Back}}"><button class="small" type="submit" name="action" value="connect">Reconnect</button> <button class="small danger" type="submit" name="action" value="disconnect">Disconnect</button></form>
{{else}}<form method="post" action="{{$to}}">{{template "csrf" .CSRF}}<input type="hidden" name="back" value="{{.Back}}"><button class="small primary" type="submit" name="action" value="connect">Connect my account</button></form>{{end}}
{{else if eq $c.Auth "user_key"}}{{if .A}}{{template "accountState" .A}}{{end}}
<form method="post" action="{{$to}}" class="inline" style="gap:6px">{{template "csrf" .CSRF}}<input type="hidden" name="back" value="{{.Back}}">
<div><input name="key" type="password" autocomplete="off" placeholder="{{if .A}}{{T "a new key"}}{{else}}{{T "your key or token"}}{{end}}" aria-label="{{T "Your key for %s" $c.Name}}"></div><button class="small" type="submit" name="action" value="key">Save</button>
{{if .A}}<button class="small danger" type="submit" name="action" value="disconnect">Remove</button>{{end}}</form>
{{else if eq $c.Auth "org"}}<span class="muted">the organization's</span>{{else}}<span class="muted">none needed</span>{{end}}{{end}}

{{define "accountState"}}{{if .Error}}<span class="badge high" title="{{.Error}}">connect again</span>{{else}}<span class="badge ok">connected</span>{{end}}{{if .Hint}} <code>{{.Hint}}</code>{{end}} <span class="muted">{{date .UpdatedAt}}</span>{{end}}

{{define "calls"}}{{if .}}<div class="scroll"><table><tr><th>When</th><th>Who</th><th>Tool</th><th>Result</th><th>Time</th><th>Client · project</th></tr>
{{range .}}<tr><td>{{date .At}}</td><td>{{.User}}</td><td><code>{{.Connector}}__{{.Tool}}</code>{{if eq .Credential "org"}} <span class="muted">as the organization</span>{{else if or (eq .Credential "user") (eq .Credential "user_key")}} <span class="muted">as {{.User}}</span>{{end}}</td>
<td>{{if eq .Status "ok"}}<span class="badge ok">ok</span>{{else if eq .Status "tool_error"}}<span class="badge medium">tool error</span>{{else if eq .Status "denied"}}<span class="badge">denied</span>{{else if eq .Status "no_account"}}<span class="badge">no account</span>{{else if eq .Status "needs_approval"}}<span class="badge">waiting for approval</span>{{else if eq .Status "declined"}}<span class="badge">declined</span>{{else}}<span class="badge high" title="{{.Error}}">failed</span>{{end}}
{{if .Approval}} <span class="muted">approved in {{if eq .Approval "client"}}the client{{else}}the panel{{end}}</span>{{end}}{{if .RunID}} <span class="muted" title="{{T "run %s" .RunID}}">from code</span>{{end}}</td><td>{{.Duration}} ms</td><td class="muted">{{.Client}}{{if .Project}} · {{.Project}}{{end}}</td></tr>
{{if .Error}}<tr><td></td><td colspan="5" class="muted">{{.Error}}</td></tr>{{end}}{{end}}</table></div>
<p class="muted">The arguments are not kept, only their fingerprint (SHA-256), to tell repeated calls apart.</p>
{{else}}<div class="card muted">No calls yet.</div>{{end}}{{end}}

{{define "connector"}}{{template "head" .}}{{$d := .D}}{{$c := $d.C}}
<p class="muted"><a href="/panel/o/{{.Org}}/connectors">Connectors</a> /</p>
<h1>{{$c.Name}} {{if $c.Disabled}}<span class="badge">turned off</span>{{end}}</h1>
<p class="lead">{{if eq $c.Kind "openapi"}}HTTP API calls to <code>{{$c.BaseURL}}</code>, operations from {{if $c.HasSpec}}an uploaded OpenAPI document{{else}}<code>{{$c.URL}}</code>{{end}}{{else}}<code>{{$c.URL}}</code>{{end}} · {{if eq $c.Auth "org"}}organization credential in <code>{{$c.Header}}</code> (<code>{{$c.SecretHint}}</code>){{else if eq $c.Auth "user"}}each person signs in (OAuth){{if $c.ClientID}}, client <code>{{$c.ClientID}}</code> ({{$c.ClientSource}}){{end}}{{else if eq $c.Auth "user_key"}}each person's key in <code>{{$c.Header}}</code>{{else}}no credential{{end}} · tools read {{date $c.SyncedAt}}</p>
{{if $c.SyncError}}<div class="flash err" role="status">The last read failed: {{$c.SyncError}}</div>{{end}}

{{if $d.PerPerson}}<h2>Your account</h2>
<div class="card">{{template "account" (dict "CSRF" .CSRF "Org" .Org "C" $c "A" $d.Mine "Back" "connector")}}
<p class="muted" style="margin:8px 0 0">Reading the tools uses your account.{{if eq $c.Auth "user"}} Redirect URL for an OAuth app registered by hand: <code>{{$d.Redirect}}</code>.{{end}}</p></div>
<h2>Connected accounts</h2>
{{if $d.Accounts}}<div class="scroll"><table><tr><th>Person</th><th>State</th><th>Since</th></tr>{{range $d.Accounts}}<tr><td>{{.User}}</td><td>{{if .Error}}<span class="badge high">connect again</span> <span class="muted">{{.Error}}</span>{{else}}<span class="badge ok">connected</span>{{end}}</td><td class="muted">{{date .UpdatedAt}}</td></tr>{{end}}</table></div>
<p class="muted">The tokens and keys are sealed; nobody, admins included, sees them.</p>{{else}}<div class="card muted">Nobody connected yet.</div>{{end}}{{end}}

<h2>Tools</h2>
<form method="post">{{template "csrf" .CSRF}}<input type="hidden" name="action" value="tools">
<div class="scroll"><table><tr><th style="width:150px">Policy</th><th>Tool agents see</th><th>What it does</th></tr>
{{range $d.Tools}}{{$on := and .Enabled (not .Changed)}}<tr{{if .Changed}} class="late"{{end}}><td>{{if .Gone}}<span class="muted">gone</span>{{else}}<select name="policy:{{.Name}}" aria-label="{{T "Policy of %s" .Name}}">
<option value="off"{{if not $on}} selected{{end}}>Off</option><option value="allow"{{if and $on (eq .Policy "allow")}} selected{{end}}>On</option><option value="approve"{{if and $on (eq .Policy "approve")}} selected{{end}}>On, asks first</option></select>{{end}}</td>
<td><code>{{.FullName}}</code>{{if .ReadOnly}} <span class="badge ok">read-only</span>{{end}}{{if .Changed}} <span class="badge high">changed</span>{{end}}{{if .Gone}} <span class="badge">gone</span>{{end}}</td>
<td class="muted">{{if .Changed}}<strong>The server changed this tool since it was approved; it is held until you enable it again. Read its description first.</strong><br>{{end}}{{.Description}}</td></tr>
{{else}}<tr><td colspan="3" class="muted">No tools read yet. Read them below.</td></tr>{{end}}</table></div>
<div class="inline" style="margin-top:10px"><p class="muted" style="margin:0;flex:3">Only tools that are on are offered. <strong>Asks first</strong>: each call waits for the person's OK, in their client when it can ask, otherwise on this panel; tools that may write start that way. Tools that write to the other system act as {{if eq $c.Auth "org"}}the organization's account{{else}}the hub{{end}}: enable what agents need, nothing more.</p><button class="primary" type="submit">Save tools</button></div></form>
<form method="post" style="margin-top:8px">{{template "csrf" .CSRF}}<input type="hidden" name="action" value="sync"><button type="submit">Read the tools again</button></form>

<h2>Granted to</h2>
<div class="scroll"><table><tr><th>Who</th><th>Since</th><th></th></tr>
{{range $d.Grants}}<tr><td>{{label "kind" .Kind}} <strong>{{.Subject}}</strong></td><td class="muted">{{date .CreatedAt}} by {{.CreatedBy}}</td>
<td><form method="post">{{template "csrf" $.CSRF}}<input type="hidden" name="action" value="revoke"><input type="hidden" name="grant" value="{{.Kind}}:{{.Subject}}"><button class="small danger" type="submit">Remove</button></form></td></tr>
{{else}}<tr><td colspan="3" class="muted">Nobody yet: no agent sees these tools.</td></tr>{{end}}</table></div>
<form class="card inline" method="post" style="margin-top:10px">{{template "csrf" .CSRF}}<input type="hidden" name="action" value="grant">
<div style="flex:3"><label for="cg">Grant to</label><select id="cg" name="grant">
<optgroup label="Projects (in their sessions)">{{range $d.Projects}}<option value="project:{{.Slug}}">project {{.Slug}}</option>{{end}}</optgroup>
<optgroup label="Teams">{{range $d.Teams}}<option value="team:{{.Slug}}">team {{.Slug}}</option>{{end}}</optgroup>
<optgroup label="People and service accounts">{{range $d.Members}}<option value="user:{{.UserID}}">{{.UserID}}{{if .Name}} ({{.Name}}){{end}}</option>{{end}}</optgroup></select></div>
<button class="primary" type="submit">Grant</button></form>

<h2>Settings</h2>
{{if $d.Editable}}<form class="card" method="post">{{template "csrf" .CSRF}}<input type="hidden" name="action" value="save">
<div class="inline"><div><label for="et">Title</label><input id="et" name="title" type="text" value="{{$c.Title}}"></div>
<div style="flex:2"><label for="eu">{{if eq $c.Kind "openapi"}}Address of the OpenAPI document{{else}}Address{{end}}</label><input id="eu" name="url" type="text" inputmode="url"{{if ne $c.Kind "openapi"}} required{{end}} value="{{$c.URL}}"></div></div>
{{if eq $c.Kind "openapi"}}{{template "openapi" (list (printf "%t" $c.HasSpec) $c.BaseURL)}}{{end}}
{{template "credential" (list $c.Auth (or $c.Header "Authorization") (printf "%t" .Owner) (printf "%t" $d.Secrets) (or (and (eq $c.ClientSource "manual") $c.ClientID) ""))}}
<button class="primary" type="submit">Save</button></form>
{{else}}<div class="card muted">This connector holds the organization's credential: only an owner changes its address or credential, or removes it.</div>{{end}}
<div class="inline" style="margin-top:10px">
<form method="post">{{template "csrf" .CSRF}}<input type="hidden" name="action" value="{{if $c.Disabled}}on{{else}}off{{end}}"><button type="submit">{{if $c.Disabled}}Turn on{{else}}Turn off{{end}}</button></form>
{{if $d.Editable}}<form method="post" class="inline" style="flex:2">{{template "csrf" .CSRF}}<input type="hidden" name="action" value="remove">
<div><input name="confirm" type="text" placeholder="{{T "type %s to remove" $c.Slug}}" aria-label="Type the connector's name to remove it"></div><button class="danger" type="submit">Remove</button></form>{{end}}</div>

<h2>Calls</h2>{{template "calls" $d.Calls}}
{{template "foot"}}{{end}}
`
