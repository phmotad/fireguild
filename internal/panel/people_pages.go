package panel

const peopleTemplates = `
{{define "people"}}{{template "head" .}}{{$d := .D}}
<h1>People</h1><p class="lead">What each person and their agents did in a week: sessions, cards and pull requests. There is no ranking here, on purpose: this is to follow each other's work, not to compare it.</p>
{{if $d.People}}<div class="card rows"><div class="list">{{range $d.People}}{{$n := .UserID}}{{if .Name}}{{$n = .Name}}{{end}}<a href="/panel/o/{{$.Org}}/people/{{pathesc .UserID}}"><span class="avatar">{{initials $n}}</span><span class="txt"><strong>{{$n}}</strong><span>{{if ne $n .UserID}}{{.UserID}} · {{end}}{{label "role" .Role}}{{range $t, $r := .Teams}} · {{$t}}{{end}}</span></span>{{icon "chevron"}}</a>{{end}}</div></div>{{else}}<div class="empty">Nobody yet.</div>{{end}}
{{template "foot"}}{{end}}

{{define "person"}}{{template "head" .}}{{$d := .D}}{{$w := $d.Who}}
<p class="muted"><a href="/panel/o/{{.Org}}/people">People</a> / {{$w.UserID}}</p>
<h1>{{if $w.Name}}{{$w.Name}}{{else}}{{$w.UserID}}{{end}}</h1>
<p class="lead">{{T "Week of %s to %s" (day $d.Start) (day $d.End)}} · <a href="?week={{$d.Prev}}">← previous week</a>{{if not $d.IsThisWeek}} · <a href="?week={{$d.Next}}">next week →</a> · <a href="?">this week</a>{{end}}</p>
{{if not $d.Mine}}<p class="muted">Only what you can see: sessions under each project's visibility, cards of projects you are in, memory shared with you.</p>
{{else}}<p class="muted">Others see less of this page: <a href="/panel/o/{{.Org}}/sessions?view=team">how others see your sessions</a>.</p>{{end}}

{{if $d.Assigned}}<h2>Open cards assigned</h2><div class="card rows"><div class="list">{{range $d.Assigned}}<a href="/panel/o/{{$.Org}}/cards/{{.Ref}}"><span class="ico">{{icon "cards"}}</span><span class="txt"><strong>{{.Title}}</strong><span>{{.Ref}}</span></span><span class="badge">{{T .Column}}</span>{{icon "chevron"}}</a>{{end}}</div></div>{{end}}

<h2>Cards worked on</h2>
{{if $d.Worked}}<div class="scroll"><table><tr><th>Card</th><th>Now</th><th>What happened</th></tr>{{range $d.Worked}}<tr><td><a href="/panel/o/{{$.Org}}/cards/{{.Ref}}">{{.Ref}}</a> {{.Title}}</td><td><span class="badge{{if .Done}} ok{{end}}">{{T .Column}}</span></td><td class="muted">{{workSummary .}}</td></tr>{{end}}</table></div>
{{else}}<p class="muted">No card this week.</p>{{end}}

<h2>Pull requests</h2>
{{if $d.PRs}}<div class="card rows"><div class="list">{{range $d.PRs}}<div><span class="ico">{{icon "git"}}</span><span class="txt"><strong>{{if .URL}}<a href="{{.URL}}" rel="noopener noreferrer">{{.Title}}</a>{{else}}{{.Title}}{{end}}</strong><span>{{.Repo}}</span></span><span class="badge{{if eq .State "merged"}} ok{{end}}">{{label "state" .State}}</span></div>{{end}}</div></div>
{{else}}<p class="muted">None linked to these cards this week.</p>{{end}}

<h2>Agent sessions</h2>
{{if $d.Sessions}}<div class="scroll"><table><tr><th>Started</th><th>Project</th><th>Length</th><th>Cards</th><th>What</th></tr>{{range $d.Sessions}}<tr><td><a href="/panel/o/{{$.Org}}/sessions/{{pathesc .User}}/{{pathesc .ID}}">{{date .Start}}</a> <span class="muted">{{.Client}}</span></td>
<td>{{if .Project}}{{.Project}}{{else}}<span class="muted">none</span>{{end}}</td><td>{{dur .Duration}}</td><td>{{range .Cards}}<a href="/panel/o/{{$.Org}}/cards/{{.}}">{{.}}</a> {{end}}</td>
<td>{{if eq .View "full"}}{{.Title}}{{else}}<span class="badge">summary</span>{{end}}</td></tr>{{end}}</table></div>
{{else}}<p class="muted">None you can see this week.</p>{{end}}

<h2>Memory written</h2>
{{if $d.Memory}}<div class="card rows"><div class="list">{{range $d.Memory}}<a href="/panel/o/{{$.Org}}/memory/{{.ID}}"><span class="ico">{{icon "memory"}}</span><span class="txt"><strong>{{.Title}}</strong><span>{{if .Project}}{{.Project}}{{else}}organization{{end}}{{if eq .Visibility "private"}} · {{T "private"}}{{end}}</span></span><span class="badge">{{label "kind" .Kind}}</span>{{icon "chevron"}}</a>{{end}}</div></div>
{{else}}<p class="muted">Nothing you can see this week.</p>{{end}}
{{template "foot"}}{{end}}
`
