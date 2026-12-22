package panel

const pageTemplates = `
{{define "home"}}{{template "head" .}}
<h1>Organizations</h1><p class="lead">Where you are a member.</p>
{{if .Orgs}}<div class="scroll"><table><tr><th>Organization</th><th>Your role</th></tr>
{{range .Orgs}}<tr><td><a href="/panel/o/{{.Org}}/">{{.Org}}</a></td><td><span class="badge">{{label "role" .Role}}</span></td></tr>{{end}}</table></div>
{{else}}<div class="card"><p>You are not in any organization yet.</p>{{if .User.Superadmin}}<p>As superadmin you can create one on the <a href="/panel/instance">instance page</a>. Being superadmin does not open an organization's content: make yourself its owner to work in it.</p>{{else}}<p class="muted">Ask an admin to add you.</p>{{end}}</div>{{end}}
{{template "foot"}}{{end}}

{{define "overview"}}{{template "head" .}}{{$d := .D}}{{$name := .User.ID}}{{if .User.Name}}{{$name = .User.Name}}{{end}}
<div class="pagehead"><div><h1>Hello, {{$name}}</h1><p class="lead">{{if $d.OrgInfo.Name}}{{$d.OrgInfo.Name}}{{else}}{{.Org}}{{end}} · {{label "role" .Role}}{{if $d.Teams}} · {{range $i, $t := keys $d.Teams}}{{if $i}}, {{end}}{{$t}}{{end}}{{end}}</p></div>
{{if .ReviewCount}}<a class="button primary" href="/panel/o/{{.Org}}/review">{{icon "inbox"}}Open the review inbox</a>{{end}}</div>
<div class="grid">
<a class="card tile" href="/panel/o/{{.Org}}/review"><span class="ico">{{icon "inbox"}}</span><span class="stat">{{.ReviewCount}}</span><span class="label">Waiting for your review</span></a>
<a class="card tile" href="/panel/o/{{.Org}}/skills"><span class="ico blue">{{icon "catalog"}}</span><span class="stat">{{$d.Skills}}</span><span class="label">Skills you can see</span></a>
<a class="card tile" href="/panel/o/{{.Org}}/projects"><span class="ico green">{{icon "projects"}}</span><span class="stat">{{len $d.Projects}}</span><span class="label">Your projects</span></a>
</div>
<div class="twocol"><div class="main">
<h2>Waiting for you</h2>
{{if $d.Review}}<div class="card" style="padding:4px 20px"><div class="list">{{range $d.Review}}<a href="/panel/o/{{$.Org}}/proposals/{{.ID}}"><span class="ico">{{icon "catalog"}}</span><span class="txt"><strong>{{.Skill}}</strong><span>{{label "layer" .Layer}} · {{.Author}} · {{ago .CreatedAt}}</span></span><span class="badge {{.Risk}}">{{label "risk" .Risk}}</span>{{icon "chevron"}}</a>{{end}}</div></div>
{{if gt .ReviewCount (len $d.Review)}}<p><a href="/panel/o/{{.Org}}/review">See everything in the review inbox</a></p>{{end}}
{{else if .ReviewCount}}<div class="card"><p style="margin:0"><a href="/panel/o/{{.Org}}/review">{{.ReviewCount}} items in the review inbox</a></p></div>
{{else}}<div class="card empty">{{icon "check"}}<strong>Nothing waits for you</strong><p>Skill proposals and memory that need a decision show up here.</p></div>{{end}}
{{if and .Admin $d.Problems}}<h2>Skills that did not load</h2><div class="card">{{range $d.Problems}}<p class="muted">{{.}}</p>{{end}}</div>{{end}}
</div><div class="aside">
<h2>Connect your agent</h2>
<div class="card"><ol class="steps"><li><span class="n">1</span><div>Open a terminal in the folder of a project<small>Any repository your team works on.</small></div></li>
<li><span class="n">2</span><div>Run the setup<small>It configures Claude Code and Cursor.</small></div></li>
<li><span class="n">3</span><div>Sign in when the browser opens<small>The agent asks on first use.</small></div></li></ol>
<pre>{{"fireguild setup -server "}}{{$d.Server}}</pre>
<p class="hint">MCP endpoint: <code>{{$d.Endpoint}}</code></p></div>
{{if .Owner}}<h2>Policy</h2><form class="card" method="post" action="/panel/o/{{.Org}}/settings">{{template "csrf" .CSRF}}
<label style="display:flex;gap:10px;align-items:flex-start;font-weight:600;margin:0"><input type="checkbox" name="auto_publish_low"{{if $d.OrgInfo.AutoPublishLow}} checked{{end}} style="margin-top:2px"> Publish low-risk personal skills without review</label>
<p class="hint" style="margin:6px 0 12px 26px">Personal skills only affect their author. Turn this off to review every proposal.</p><button type="submit">Save policy</button></form>{{end}}
</div></div>
{{template "foot"}}{{end}}

{{define "skills"}}{{template "head" .}}{{$d := .D}}
<h1>Skills</h1><p class="lead">Every skill in layers you can see. Agents receive them resolved: personal beats project beats team beats org, except required org skills.</p>
<form class="filters" method="get"><input type="text" name="q" value="{{$d.Q}}" placeholder="Filter by name, description or tag" aria-label="Filter">
<select name="layer" aria-label="Layer"><option value="">All layers</option>{{range $d.Layers}}<option value="{{.}}"{{if eq . $d.Layer}} selected{{end}}>{{label "layer" .}}</option>{{end}}</select><button type="submit">Filter</button></form>
{{if $d.Rows}}<div class="scroll"><table><tr><th>Skill</th><th>Layer</th><th>Declared risk</th><th>Description</th></tr>
{{range $d.Rows}}<tr><td><a href="/panel/o/{{$.Org}}/skill?layer={{.Layer}}&name={{.Name}}">{{.Name}}</a>{{if .Front.Required}} <span class="badge">required</span>{{end}}</td><td>{{label "layer" .Layer}}</td><td>{{if .Risk}}<span class="badge {{.Risk}}">{{label "risk" .Risk}}</span>{{else}}<span class="muted">—</span>{{end}}</td><td class="muted">{{.Front.Description}}</td></tr>{{end}}</table></div>
{{else}}<div class="card"><p>No skills here yet.</p><p class="muted">Agents propose skills with the <code>skills_propose</code> tool; approved ones show up here.</p></div>{{end}}
{{template "foot"}}{{end}}

{{define "skill"}}{{template "head" .}}{{$d := .D}}{{$s := $d.S}}
<p><a href="/panel/o/{{.Org}}/skills">← Skills</a></p>
<h1>{{$s.Name}}</h1><p class="lead">{{$s.Front.Description}}</p>
<div class="card"><p>Layer <strong>{{label "layer" $d.Layer}}</strong>{{if $s.Front.Owner}} · owner {{$s.Front.Owner}}{{end}}{{if $s.Front.Risk}} · risk <span class="badge {{$s.Front.Risk}}">{{label "risk" $s.Front.Risk}}</span>{{end}}{{if $s.Front.Required}} · <span class="badge">required</span>{{end}}{{if $s.Front.Tags}} · tags {{join $s.Front.Tags ", "}}{{end}}</p>
<p class="muted" style="margin:0">URI <code>{{$d.URI}}</code></p></div>
<div class="tabs">{{range $s.Files}}<a href="/panel/o/{{$.Org}}/skill?layer={{$d.Layer}}&name={{$s.Name}}{{if ne .Path "SKILL.md"}}&file={{.Path}}{{end}}" {{if or (eq .Path $d.File) (and (eq .Path "SKILL.md") (eq $d.File ""))}}class="on"{{end}}>{{.Path}}</a>{{end}}</div>
{{if or (eq $d.File "") (eq $d.File "SKILL.md")}}<div class="card">{{markdown $s.Body}}</div>{{else if $d.Binary}}<div class="card muted">Binary file, not shown.</div>{{else}}<pre>{{$d.Content}}</pre>{{end}}
{{if $d.CanRemove}}<h2>Remove</h2><form class="card inline" method="post" action="/panel/o/{{.Org}}/skill/remove">{{template "csrf" .CSRF}}<input type="hidden" name="layer" value="{{$d.Layer}}"><input type="hidden" name="name" value="{{$s.Name}}">
<div style="flex:3"><label for="rr">Why it is no longer needed</label><input id="rr" name="reason" type="text"><p class="hint" style="margin:6px 0 0">The removal is a proposal: whoever maintains the layer reviews it, and the skills history keeps the files.</p></div>
<button class="danger" type="submit">Propose removal</button></form>{{end}}
{{template "foot"}}{{end}}

{{define "proposals"}}{{template "head" .}}{{$d := .D}}
<h1>Proposals</h1><p class="lead">Skill changes proposed by people and agents, decided by whoever maintains the layer.</p>
<div class="tabs">{{range $s := (list "pending" "published" "rejected")}}<a href="?status={{$s}}" {{if eq $s $d.Status}}class="on"{{end}}>{{label "status" $s}}</a>{{end}}</div>
{{if $d.Rows}}<div class="scroll"><table><tr><th>Skill</th><th>Layer</th><th>Risk</th><th>Author</th><th>Proposed</th><th></th></tr>
{{range $d.Rows}}{{$p := .P}}<tr><td><a href="/panel/o/{{$.Org}}/proposals/{{$p.ID}}">{{$p.Skill}}</a>{{if $p.Remove}} <span class="badge high">removal</span>{{end}}</td><td>{{label "layer" $p.Layer}}</td><td><span class="badge {{$p.Risk}}">{{label "risk" $p.Risk}}</span></td><td>{{$p.Author}}{{if .Mine}} (you){{end}}{{if $p.PRURL}} · <a href="{{$p.PRURL}}" rel="noreferrer">#{{$p.PR}}</a>{{end}}</td><td>{{date $p.CreatedAt}}</td><td>{{if .CanDecide}}<span class="badge ok">you can review</span>{{else if $p.DecidedBy}}<span class="muted">by {{$p.DecidedBy}}</span>{{end}}</td></tr>{{end}}</table></div>
{{else}}<div class="card muted">Nothing {{label "status" $d.Status}}.</div>{{end}}
{{template "foot"}}{{end}}

{{define "proposal"}}{{template "head" .}}{{$d := .D}}{{$p := $d.P}}
<p><a href="/panel/o/{{.Org}}/proposals">← Proposals</a></p>
<h1>{{$p.Skill}} <span class="badge">{{if and $p.Remove (eq $p.Status "published")}}Removed{{else}}{{label "status" $p.Status}}{{end}}</span></h1>
<p class="lead">{{if $p.Remove}}Removal{{else if eq $p.Status "published"}}Skill proposed{{else if $d.Exists}}New version{{else}}New skill{{end}} in <strong>{{label "layer" $p.Layer}}</strong> by {{$p.Author}}, {{date $p.CreatedAt}} · risk <span class="badge {{$p.Risk}}">{{label "risk" $p.Risk}}</span>{{if $p.PRURL}} · <a href="{{$p.PRURL}}" rel="noreferrer">pull request #{{$p.PR}}</a>{{end}}</p>
{{if $p.MergeRequestedBy}}<div class="card">{{$p.MergeRequestedBy}} approved it; the forge is still merging the pull request. It is published as soon as the merge lands.</div>{{end}}
{{if $p.Reason}}<div class="card"><div class="muted">Why</div><p style="margin:0">{{$p.Reason}}</p></div>{{end}}
{{if $p.DecidedBy}}<div class="card"><p style="margin:0">{{if and $p.Remove (eq $p.Status "published")}}Removed{{else}}{{label "status" $p.Status}}{{end}} by <strong>{{$p.DecidedBy}}</strong>, {{date $p.DecidedAt}}{{if $p.Note}}: {{$p.Note}}{{end}}</p></div>{{end}}
{{if not $p.Remove}}<h2>Files</h2>{{end}}
{{range $d.Files}}<h3 style="font-size:14px;margin:18px 0 6px"><code>{{.Path}}</code>{{if .State}} <span class="badge">{{label "state" .State}}</span>{{end}}</h3>
{{if .Binary}}<div class="card muted">Binary file, not shown.</div>{{else if eq .State "unavailable"}}<div class="card muted">Could not read this file from the proposal branch.</div>{{else}}<pre>{{.Content}}</pre>{{end}}{{end}}
{{if $d.Removed}}<h2>{{if $p.Remove}}Files removed{{else}}Removed by this version{{end}}</h2><div class="card">{{range $d.Removed}}<p style="margin:0"><code>{{.}}</code></p>{{end}}</div>{{end}}
{{if $d.CanDecide}}<h2>Decision</h2><form class="card" method="post">{{template "csrf" .CSRF}}
<label for="note">Note (optional; the author sees it)</label><textarea id="note" name="note"></textarea>
<div class="inline" style="margin-top:10px"><button type="submit" name="decision" value="reject" class="danger">Reject</button><button type="submit" name="decision" value="approve" class="primary">{{if $p.Remove}}Approve and remove{{else}}Approve and publish{{end}}</button></div></form>
{{else if $d.Why}}<div class="card muted">{{$d.Why}}</div>{{end}}
{{template "foot"}}{{end}}

{{define "orgtabs"}}<nav class="tabs" aria-label="Members and teams"><a href="/panel/o/{{.Org}}/members"{{if eq .Nav "members"}} class="on"{{end}}>People</a><a href="/panel/o/{{.Org}}/teams"{{if eq .Nav "teams"}} class="on"{{end}}>Teams</a></nav>{{end}}

{{define "members"}}{{template "head" .}}{{$d := .D}}
{{template "orgtabs" .}}
<h1>Members</h1><p class="lead">People and service accounts of the organization.</p>
<div class="scroll"><table><tr><th>Account</th><th>Kind</th><th>Role</th><th>Teams</th><th></th></tr>
{{range $d.Rows}}{{$m := .M}}<tr><td>{{template "who" (who $m.UserID $m.Name)}}{{if .Me}} <span class="muted">(you)</span>{{end}}</td><td>{{label "kind" $m.Kind}}</td>
<td>{{if and .CanEdit (not .Me)}}<form method="post">{{template "csrf" $.CSRF}}<input type="hidden" name="action" value="role"><input type="hidden" name="user" value="{{$m.UserID}}">
<select name="role" aria-label="{{T "Role of %s" $m.UserID}}">{{range $d.Roles}}<option value="{{.}}"{{if eq . $m.Role}} selected{{end}}>{{label "role" .}}</option>{{end}}</select> <button class="small" type="submit">Save</button></form>{{else}}<span class="badge">{{label "role" $m.Role}}</span>{{end}}</td>
<td class="muted">{{range $i, $t := keys $m.Teams}}{{if $i}}, {{end}}{{$t}}{{end}}</td>
<td>{{if and .CanEdit (not .Me)}}<form method="post">{{template "csrf" $.CSRF}}<input type="hidden" name="action" value="remove"><input type="hidden" name="user" value="{{$m.UserID}}"><button class="small danger" type="submit">Remove</button></form>{{end}}</td></tr>{{end}}</table></div>
{{if .Admin}}
<h2>Invite a person</h2>
<form class="card" method="post" action="/panel/o/{{.Org}}/invite">{{template "csrf" .CSRF}}
<div class="inline"><div><label for="iu">User id</label><input id="iu" name="user" type="text" required pattern="[a-z0-9][a-z0-9\-]*" placeholder="ana"></div>
<div><label for="in">Name</label><input id="in" name="name" type="text"></div>
<div><label for="ie">E-mail</label><input id="ie" name="email" type="email"></div>
<div><label for="ir">Role</label><select id="ir" name="role">{{range $d.Roles}}<option value="{{.}}"{{if eq . "member"}} selected{{end}}>{{label "role" .}}</option>{{end}}</select></div>
<button class="primary" type="submit">Invite</button></div>
<p class="muted" style="margin:10px 0 0">A new account gets a link to set its password. An existing account is just added.</p></form>
<h2>Add a service account</h2>
<form class="card" method="post">{{template "csrf" .CSRF}}<input type="hidden" name="action" value="service">
<div class="inline"><div><label for="su">Id</label><input id="su" name="user" type="text" required pattern="[a-z0-9][a-z0-9\-]*" placeholder="pr-reviewer"></div>
<div><label for="sn">Name</label><input id="sn" name="name" type="text"></div>
<div><label for="sr">Role</label><select id="sr" name="role"><option value="guest">Guest</option><option value="member" selected>Member</option><option value="admin">Admin</option></select></div>
<button type="submit">Add</button></div>
<p class="muted" style="margin:10px 0 0">For agents that run on their own (review, curation, CI). They never use a person's token.</p></form>
{{end}}
{{template "foot"}}{{end}}

{{define "invited"}}{{template "head" .}}{{$d := .D}}
<h1>Invite link for {{$d.User}}</h1>
<div class="card"><p>Send this link through a private channel. It sets the password, works once and expires in {{$d.Days}} days. It is not shown again.</p>
<pre class="secret">{{$d.Link}}</pre></div><p><a href="{{$d.Back}}">Done</a></p>
{{template "foot"}}{{end}}

{{define "teams"}}{{template "head" .}}{{$d := .D}}
{{template "orgtabs" .}}
<h1>Teams</h1><p class="lead">Teams have their own skill layer; maintainers manage members and approve the team's skills.</p>
{{range $d.Rows}}<div class="card"><h2 style="margin:0 0 8px">{{.T.Slug}}{{if .T.Name}} <span class="muted" style="font-weight:400">{{.T.Name}}</span>{{end}}</h2>
{{if .Members}}<div class="scroll"><table><tr><th>Member</th><th>Team role</th><th></th></tr>{{$team := .T}}{{$edit := .CanEdit}}
{{range .Members}}<tr><td>{{.}}</td><td><span class="badge">{{label "role" (index $team.Members .)}}</span></td><td>{{if $edit}}<form method="post">{{template "csrf" $.CSRF}}<input type="hidden" name="action" value="unmember"><input type="hidden" name="team" value="{{$team.Slug}}"><input type="hidden" name="user" value="{{.}}"><button class="small danger" type="submit">Remove</button></form>{{end}}</td></tr>{{end}}</table></div>{{else}}<p class="muted">No members yet.</p>{{end}}
{{if .CanEdit}}<form method="post" class="inline" style="margin-top:10px">{{template "csrf" $.CSRF}}<input type="hidden" name="action" value="member"><input type="hidden" name="team" value="{{.T.Slug}}">
<div><label>Add or change</label><select name="user" aria-label="Member">{{range $d.People}}<option value="{{.UserID}}">{{.UserID}}</option>{{end}}</select></div>
<div><label>Team role</label><select name="role" aria-label="Team role"><option value="member">Member</option><option value="maintainer">Maintainer</option></select></div><button type="submit">Save</button></form>{{end}}
</div>{{else}}<div class="card muted">No teams yet.</div>{{end}}
{{if .Admin}}<h2>New team</h2><form class="card inline" method="post">{{template "csrf" .CSRF}}<input type="hidden" name="action" value="create">
<div><label for="ts">Slug</label><input id="ts" name="team" type="text" required pattern="[a-z0-9][a-z0-9\-]*" placeholder="backend"></div>
<div><label for="tn">Name</label><input id="tn" name="name" type="text"></div><button class="primary" type="submit">Create team</button></form>{{end}}
{{template "foot"}}{{end}}

{{define "projects"}}{{template "head" .}}{{$d := .D}}
<h1>Projects</h1><p class="lead">The projects you can work in. Agents find the project from the folder's git remote.</p>
{{if $d.Rows}}<div class="scroll"><table><tr><th>Project</th><th>Visibility</th><th>Repositories</th><th>Your role</th></tr>
{{range $d.Rows}}<tr><td><a class="named" href="/panel/o/{{$.Org}}/projects/{{.P.Slug}}"><strong>{{if .P.Name}}{{.P.Name}}{{else}}{{.P.Slug}}{{end}}</strong>{{if and .P.Name (ne .P.Name .P.Slug)}}<small>{{.P.Slug}}</small>{{end}}</a></td><td>{{label "visibility" .P.Visibility}}</td><td class="muted">{{range $i, $r := .P.Repos}}{{if $i}}<br>{{end}}{{$r}}{{end}}</td><td><span class="badge">{{label "role" .MyRole}}</span></td></tr>{{end}}</table></div>
{{else}}<div class="card muted">No projects you can see.</div>{{end}}
{{if .Admin}}<h2>New project</h2><form class="card" method="post">{{template "csrf" .CSRF}}
<div class="inline"><div><label for="ps">Slug</label><input id="ps" name="project" type="text" required pattern="[a-z0-9][a-z0-9\-]*" placeholder="site"></div>
<div><label for="pn">Name</label><input id="pn" name="name" type="text"></div>
<div><label for="pv">Visibility</label><select id="pv" name="visibility"><option value="internal">internal: every member</option><option value="private">private: only grants</option></select></div>
<div><label for="pd">Default role</label><select id="pd" name="default_role"><option value="reader">Reader</option><option value="contributor" selected>Contributor</option><option value="maintainer">Maintainer</option></select></div></div>
<label for="pr">Repository (git remote)</label><input id="pr" name="repo" type="text" placeholder="git@github.com:acme/site.git">
<label for="pde">Description</label><input id="pde" name="description" type="text">
<p style="margin-top:12px"><button class="primary" type="submit">Create project</button></p></form>{{end}}
{{template "foot"}}{{end}}

{{define "project"}}{{template "head" .}}{{$d := .D}}{{$p := $d.P}}
<p><a href="/panel/o/{{.Org}}/projects">← Projects</a></p>
<h1>{{$p.Slug}}{{if $p.Name}} <span class="muted" style="font-weight:400">{{$p.Name}}</span>{{end}}</h1>
<p class="lead">{{if $p.Description}}{{$p.Description}} · {{end}}You are <strong>{{label "role" $d.MyRole}}</strong></p>
<div class="grid">
<div class="card"><h2 style="margin-top:0">Access</h2>{{if $d.CanEdit}}<form method="post">{{template "csrf" .CSRF}}<input type="hidden" name="action" value="settings">
<label for="v">Visibility</label><select id="v" name="visibility"><option value="internal"{{if eq $p.Visibility "internal"}} selected{{end}}>internal: every member</option><option value="private"{{if eq $p.Visibility "private"}} selected{{end}}>private: only grants</option></select>
<label for="dr">Default role of members</label><select id="dr" name="default_role">{{range (list "reader" "contributor" "maintainer")}}<option value="{{.}}"{{if eq . $p.DefaultRole}} selected{{end}}>{{label "role" .}}</option>{{end}}</select>
<p style="margin-top:10px"><button type="submit">Save</button></p></form>{{else}}<p>{{label "visibility" $p.Visibility}}, default role {{label "role" $p.DefaultRole}}</p>{{end}}</div>
<div class="card"><h2 style="margin-top:0">Connect</h2><p class="muted">In a clone of one of the repositories:</p><pre>{{$d.Setup}}</pre></div>
</div>
<h2>Repositories</h2>
<div class="scroll"><table><tr><th>Git remote</th><th></th></tr>{{range $p.Repos}}<tr><td><code>{{.}}</code></td><td>{{if $d.CanEdit}}<form method="post">{{template "csrf" $.CSRF}}<input type="hidden" name="action" value="repo-remove"><input type="hidden" name="repo" value="{{.}}"><button class="small danger" type="submit">Remove</button></form>{{end}}</td></tr>{{else}}<tr><td class="muted" colspan="2">No repositories: agents must name the project themselves.</td></tr>{{end}}</table></div>
{{if $d.CanEdit}}<form class="inline" method="post" style="margin-top:10px">{{template "csrf" .CSRF}}<input type="hidden" name="action" value="repo-add"><div><input type="text" name="repo" required placeholder="git@github.com:acme/site.git" aria-label="Repository"></div><button type="submit">Add repository</button></form>{{end}}
<h2>Grants</h2>
<div class="scroll"><table><tr><th>Who</th><th>Role</th><th></th></tr>{{range $p.Grants}}<tr><td>{{.Subject}}</td><td><span class="badge">{{label "role" .Role}}</span></td><td>{{if $d.CanEdit}}<form method="post">{{template "csrf" $.CSRF}}<input type="hidden" name="action" value="revoke"><input type="hidden" name="subject" value="{{.Subject}}"><button class="small danger" type="submit">Remove</button></form>{{end}}</td></tr>{{else}}<tr><td class="muted" colspan="3">No direct grants.{{if eq $p.Visibility "internal"}} Members get {{label "role" $p.DefaultRole}}.{{end}}</td></tr>{{end}}</table></div>
{{if $d.CanEdit}}<form class="inline" method="post" style="margin-top:10px">{{template "csrf" .CSRF}}<input type="hidden" name="action" value="grant">
<div><label for="gs">Who</label><select id="gs" name="subject">{{range $d.Teams}}<option value="team:{{.Slug}}">team {{.Slug}}</option>{{end}}{{range $d.People}}<option value="user:{{.UserID}}">{{.UserID}}</option>{{end}}</select></div>
<div><label for="gr">Role</label><select id="gr" name="role"><option value="reader">Reader</option><option value="contributor" selected>Contributor</option><option value="maintainer">Maintainer</option></select></div><button type="submit">Grant</button></form>{{end}}
<p class="muted" style="margin-top:12px">Owners and admins of the organization are maintainers of every project.</p>
{{template "foot"}}{{end}}

{{define "tokens"}}{{template "head" .}}{{$d := .D}}
<div class="pagehead"><h1>Tokens</h1><a class="button primary" href="#new">{{icon "plus"}}New token</a></div><p class="lead">Agents normally sign in through the browser. Tokens are for hooks, CI and clients without sign-in.</p>
<div class="scroll"><table><tr><th>Name</th><th>Owner</th><th>Permissions</th><th>Project</th><th>Expires</th><th>Last used</th><th></th></tr>
{{range $d.Rows}}<tr><td>{{.Label}}</td><td>{{.UserID}}</td><td class="muted">{{join .Scopes ", "}}</td><td>{{if .Project}}{{.Project}}{{else}}<span class="muted">any</span>{{end}}</td><td>{{date .ExpiresAt}}</td><td>{{date .LastUsedAt}}</td>
<td><form method="post">{{template "csrf" $.CSRF}}<input type="hidden" name="action" value="revoke"><input type="hidden" name="id" value="{{.ID}}"><input type="hidden" name="owner" value="{{.UserID}}"><button class="small danger" type="submit">Revoke</button></form></td></tr>
{{else}}<tr><td colspan="7" class="muted">No active tokens or sign-ins.</td></tr>{{end}}</table></div>
<h2 id="new">New token</h2><form class="card" method="post">{{template "csrf" .CSRF}}<input type="hidden" name="action" value="create">
<div class="inline"><div><label for="tn">Name</label><input id="tn" name="name" type="text" required placeholder="laptop, ci, pre-commit hook"></div>
{{if $d.Services}}<div><label for="to">For</label><select id="to" name="owner"><option value="">me ({{.User.ID}})</option>{{range $d.Services}}<option value="{{.UserID}}">{{.UserID}} (service)</option>{{end}}</select></div>{{end}}
<div><label for="tp">Project</label><select id="tp" name="project"><option value="">any (per folder)</option>{{range $d.Projects}}<option>{{.}}</option>{{end}}</select></div>
<div><label for="tt">Expires in</label><select id="tt" name="ttl"><option value="30d">30d</option><option value="90d" selected>90d</option><option value="365d">365d</option>{{if $d.Services}}<option value="never">never (service accounts only)</option>{{end}}</select></div></div>
<label>Permissions</label><div class="inline">{{range $d.Scopes}}<label style="display:flex;gap:6px;align-items:center;font-weight:400;color:var(--text);margin:0"><input type="checkbox" name="scope" value="{{.}}"{{if or (eq . "skills:read") (eq . "skills:propose")}} checked{{end}}> {{.}}</label>{{end}}</div>
<p class="muted" style="margin:8px 0 12px"><code>skills:review</code> lets the agent publish skills; <code>admin</code> lets it change permissions. Grant them on purpose.</p>
<button class="primary" type="submit">Create token</button></form>
{{template "foot"}}{{end}}

{{define "token-created"}}{{template "head" .}}{{$d := .D}}
<h1>Token {{$d.T.Name}}</h1>
<div class="card"><p>Copy it now: it is not shown again. Keep it in an environment variable or a secret store, never in a file you commit.</p>
<pre class="secret">{{$d.Secret}}</pre>
<p class="muted" style="margin-top:10px">Use it as <code>Authorization: Bearer …</code> at the address <code>{{$d.Endpoint}}</code>, or with <code>fireguild setup -token-env FIREGUILD_TOKEN</code>.</p></div>
<p><a href="{{$d.Back}}">Done</a></p>
{{template "foot"}}{{end}}

{{define "audit"}}{{template "head" .}}{{$d := .D}}
<h1>{{T .Title}}</h1><p class="lead">The latest administrative events in {{$d.Scope}}, newest first.</p>
{{if $d.Areas}}<nav class="chips" aria-label="Filter by area"><a href="?"{{if not $d.Area}} class="on" aria-current="true"{{end}}>All <b>{{$d.All}}</b></a>{{range $d.Areas}}<a href="?area={{.}}"{{if eq . $d.Area}} class="on" aria-current="true"{{end}}>{{.}} <b>{{index $d.Counts .}}</b></a>{{end}}</nav>{{end}}
<div class="scroll"><table><tr><th>When</th><th>Who</th><th>Action</th><th>Target</th><th>Detail</th></tr>
{{range $d.Events}}<tr><td style="white-space:nowrap">{{date .Time}}</td><td>{{.Actor}}</td><td><code>{{.Action}}</code></td><td>{{if .Org}}{{if ne .Org $.Org}}{{.Org}}/{{end}}{{end}}{{.Target}}</td><td class="muted">{{detail .Detail}}</td></tr>
{{else}}<tr><td colspan="5" class="muted">No events yet.</td></tr>{{end}}</table></div>
{{template "foot"}}{{end}}

{{define "instance"}}{{template "head" .}}{{$d := .D}}
<h1>Instance</h1><p class="lead">Organizations and accounts of this server. This page does not open an organization's skills or projects: to work in one, be its member.</p>
<h2>Organizations</h2>
<div class="scroll"><table><tr><th>Slug</th><th>Name</th><th>Created</th></tr>{{range $d.Orgs}}<tr><td>{{.Slug}}</td><td>{{.Name}}</td><td>{{date .CreatedAt}}</td></tr>{{else}}<tr><td colspan="3" class="muted">None yet.</td></tr>{{end}}</table></div>
<form class="card inline" method="post" action="/panel/instance/orgs" style="margin-top:10px">{{template "csrf" .CSRF}}
<div><label for="os">Slug</label><input id="os" name="org" type="text" required pattern="[a-z0-9][a-z0-9\-]*" placeholder="acme"></div>
<div><label for="on">Name</label><input id="on" name="name" type="text"></div>
<div><label for="oo">Owner</label><select id="oo" name="owner">{{range $d.Users}}{{if and (eq .Kind "person") (not .Disabled)}}<option{{if eq .ID $.User.ID}} selected{{end}}>{{.ID}}</option>{{end}}{{end}}</select></div>
<button class="primary" type="submit">Create organization</button></form>
<h2>Accounts</h2>
<div class="scroll"><table><tr><th>Account</th><th>Kind</th><th>E-mail</th><th>State</th><th></th></tr>
{{range $d.Users}}<tr><td>{{template "who" (who .ID .Name)}}{{if .Superadmin}} <span class="badge">Superadmin</span>{{end}}</td><td>{{label "kind" .Kind}}</td><td class="muted">{{.Email}}</td><td>{{if .Disabled}}<span class="badge high">disabled</span>{{else}}active{{end}}</td>
<td>{{if ne .ID $.User.ID}}<form method="post" action="/panel/instance/users/{{.ID}}">{{template "csrf" $.CSRF}}{{if .Disabled}}<button class="small" name="action" value="enable">Enable</button>{{else}}<button class="small danger" name="action" value="disable">Disable</button>{{end}}</form>{{end}}
{{if eq .Kind "person"}}<form method="post" action="/panel/instance/users/{{.ID}}">{{template "csrf" $.CSRF}}<button class="small" name="action" value="invite">New password link</button></form>{{end}}</td></tr>{{end}}</table></div>
<form class="card inline" method="post" action="/panel/instance/users" style="margin-top:10px">{{template "csrf" .CSRF}}
<div><label for="uu">User id</label><input id="uu" name="user" type="text" required pattern="[a-z0-9][a-z0-9\-]*"></div>
<div><label for="un">Name</label><input id="un" name="name" type="text"></div>
<div><label for="ue">E-mail</label><input id="ue" name="email" type="email"></div>
<button type="submit">Create and invite</button></form>
{{template "foot"}}{{end}}
`
