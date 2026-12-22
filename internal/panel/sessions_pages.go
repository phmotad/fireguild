package panel

const sessionsTemplates = `
{{define "sessions"}}{{template "head" .}}{{$d := .D}}
<h1>Sessions</h1><p class="lead">What the agents did, from their hooks: prompts, tool calls and files touched, with secrets already masked. Each project chooses how much its members see. Model reasoning is shown only when a client sends it, and none does yet.</p>
<p class="tabs"><a href="/panel/o/{{.Org}}/sessions"{{if not $d.Team}} class="on" aria-current="page"{{end}}>Sessions I can see</a>
<a href="/panel/o/{{.Org}}/sessions?view=team"{{if $d.Team}} class="on" aria-current="page"{{end}}>Mine, as others see them</a></p>
{{if $d.Team}}<div class="card muted">This is what a member of each project sees of your sessions. Sessions in a private project, or with no project, are hidden from them. The organization's admins see every session, for audit.</div>
{{else}}<form class="filters" method="get"><select name="project" aria-label="Project"><option value="">All projects</option>{{range $d.Projects}}<option value="{{.}}"{{if eq . $d.Filter.Project}} selected{{end}}>{{.}}</option>{{end}}</select>
<select name="user" aria-label="Person"><option value="">Everyone</option>{{range $d.Members}}<option value="{{.UserID}}"{{if eq $d.Filter.User .UserID}} selected{{end}}>{{.UserID}}</option>{{end}}</select><button type="submit">Filter</button></form>{{end}}

{{if $d.Sessions}}<div class="scroll"><table><tr><th>Started</th><th>Who</th><th>Project</th><th>Length</th><th>Prompts</th><th>Tools</th><th>Cards</th><th>What</th></tr>
{{range $d.Sessions}}<tr><td><a href="/panel/o/{{$.Org}}/sessions/{{pathesc .User}}/{{pathesc .ID}}{{if $d.Team}}?view=team{{end}}">{{date .Start}}</a></td>
<td>{{.User}} <span class="muted">{{.Client}}</span></td><td>{{if .Project}}{{.Project}}{{else}}<span class="muted">none</span>{{end}}</td>
<td>{{dur .Duration}}{{if not .Ended}} <span class="muted">open</span>{{end}}</td><td>{{.Prompts}}</td><td>{{.ToolCalls}}</td>
<td>{{range .Cards}}<a href="/panel/o/{{$.Org}}/cards/{{.}}">{{.}}</a> {{end}}</td>
<td>{{if eq .View "full"}}{{.Title}}{{else}}<span class="badge">summary</span>{{end}}</td></tr>{{end}}</table></div>
{{else}}<div class="card muted">{{if $d.Team}}Others see none of your sessions.{{else}}No sessions yet. They come from the hooks: <code>fireguild setup -hooks</code>.{{end}}</div>{{end}}

{{if not $d.Team}}<h2>Who sees sessions</h2>
<p class="muted"><strong>{{label "mode" "full"}}</strong>: the project's members see the timeline, prompts included. <strong>{{label "mode" "summary"}}</strong>: card, pull requests, files touched, length and counts, without prompts or commands. <strong>{{label "mode" "private"}}</strong>: only the person and the organization's admins.</p>
<div class="scroll"><table><tr><th>Where</th><th>Visibility</th><th></th></tr>
<tr><td>The organization <span class="muted">(projects that did not choose)</span></td><td><span class="badge">{{label "mode" $d.OrgMode}}</span></td>
<td>{{if .Admin}}<form method="post" class="inline">{{template "csrf" .CSRF}}<input type="hidden" name="action" value="visibility"><input type="hidden" name="project" value="">
<select name="mode" aria-label="Organization visibility">{{range $d.Modes}}<option value="{{.}}"{{if eq . $d.OrgMode}} selected{{end}}>{{label "mode" .}}</option>{{end}}</select><button class="small" type="submit">Save</button></form>{{end}}</td></tr>
{{range $d.Visibility}}<tr><td>{{.Project}}</td><td><span class="badge">{{label "mode" .Mode}}</span>{{if not .Own}} <span class="muted">from the organization</span>{{end}}</td>
<td>{{if .CanChange}}<form method="post" class="inline">{{template "csrf" $.CSRF}}<input type="hidden" name="action" value="visibility"><input type="hidden" name="project" value="{{.Project}}">
<select name="mode" aria-label="{{T "Visibility of %s" .Project}}"><option value=""{{if not .Own}} selected{{end}}>as the organization</option>{{$m := .Mode}}{{$own := .Own}}{{range $d.Modes}}<option value="{{.}}"{{if and $own (eq . $m)}} selected{{end}}>{{label "mode" .}}</option>{{end}}</select><button class="small" type="submit">Save</button></form>{{end}}</td></tr>{{end}}</table></div>{{end}}
{{template "foot"}}{{end}}

{{define "session"}}{{template "head" .}}{{$d := .D}}{{$s := $d.S}}
<p class="muted"><a href="/panel/o/{{.Org}}/sessions{{if $d.Team}}?view=team{{end}}">Sessions</a> / {{$s.User}}</p>
<h1>{{if $s.Title}}{{$s.Title}}{{else}}Session of {{$s.User}}{{end}}</h1>
<p class="lead">{{$s.User}} with {{$s.Client}}{{if $s.Project}} in {{$s.Project}}{{end}} · {{date $s.Start}} · {{dur $s.Duration}}{{if not $s.Ended}} <span class="muted">(no end received)</span>{{end}} · {{count $s.Prompts "prompt" "prompts"}}, {{count $s.ToolCalls "tool call" "tool calls"}}{{if $s.Project}} · project visibility <span class="badge">{{label "mode" $s.Mode}}</span>{{end}}</p>
{{if $d.Team}}<div class="card">You are seeing this session as a member of {{$s.Project}} does: <strong>{{label "mode" $s.View}}</strong>. <a href="{{$d.Self}}">See all of it</a></div>
{{else if $d.Mine}}<p><a href="{{$d.Self}}?view=team">See it as others do</a></p>
{{else if eq $s.View "summary"}}<div class="card muted">Project {{$s.Project}} shows a summary of sessions: no prompts or commands.</div>{{end}}
{{if or $s.Cards $d.S.Branch}}<p>{{if $s.Branch}}Branch <code>{{$s.Branch}}</code>{{end}}{{if $s.Cards}} · cards {{range $s.Cards}}<a href="/panel/o/{{$.Org}}/cards/{{.}}">{{.}}</a> {{end}}{{end}}</p>{{end}}
{{if $s.PRs}}<h2>Pull requests</h2><div class="card rows"><div class="list">{{range $s.PRs}}<div><span class="ico">{{icon "git"}}</span><span class="txt"><strong>{{if .URL}}<a href="{{.URL}}" rel="noopener noreferrer">{{.Title}}</a>{{else}}{{.Title}}{{end}}</strong><span>{{.Card}}</span></span><span class="badge{{if eq .State "merged"}} ok{{end}}">{{label "state" .State}}</span></div>{{end}}</div></div>{{end}}
<h2>Files changed</h2>{{if $s.Files}}<div class="card rows"><div class="list">{{range $s.Files}}<div><code>{{.}}</code></div>{{end}}</div></div>{{else}}<p class="muted">None.</p>{{end}}
{{if $s.Tools}}<p class="muted">Tools: {{join $s.Tools ", "}}{{if $s.Failures}} · {{$s.Failures}} failed calls{{end}}</p>{{end}}
{{if $s.Timeline}}<h2>Timeline</h2>
<table class="timeline"><tr><th>When</th><th>What</th><th></th></tr>{{range $s.Timeline}}<tr><td class="muted">{{date .At}}</td>
<td>{{if eq .Kind "tool"}}{{.Tool}}{{else}}{{label "kind" .Kind}}{{end}}</td>
<td>{{if eq .Kind "prompt"}}<div class="prompt">{{.Text}}</div>{{else if .Text}}<code>{{.Text}}</code>{{end}}{{if .Error}} <span class="badge high">failed</span> <span class="muted">{{.Error}}</span>{{end}}</td></tr>{{end}}</table>{{end}}
{{template "foot"}}{{end}}
`
