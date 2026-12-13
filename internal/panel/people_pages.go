package panel

const peopleTemplates = `
{{define "people"}}{{template "head" .}}{{$d := .D}}
<h1>People</h1><p class="lead">What each person and their agents did in a week: sessions, cards and pull requests. There is no ranking here, on purpose: this is to follow each other's work, not to compare it.</p>
{{if $d.People}}<ul class="people">{{range $d.People}}<li><a href="/panel/o/{{$.Org}}/people/{{pathesc .UserID}}">{{if .Name}}{{.Name}}{{else}}{{.UserID}}{{end}}</a>{{if .Name}} <span class="muted">{{.UserID}}</span>{{end}}</li>{{end}}</ul>{{else}}<div class="card muted">Nobody yet.</div>{{end}}
{{template "foot"}}{{end}}

{{define "person"}}{{template "head" .}}{{$d := .D}}{{$w := $d.Who}}
<p class="muted"><a href="/panel/o/{{.Org}}/people">People</a> / {{$w.UserID}}</p>
<h1>{{if $w.Name}}{{$w.Name}}{{else}}{{$w.UserID}}{{end}}</h1>
<p class="lead">Week of {{day $d.Start}} to {{day $d.End}} · <a href="?week={{$d.Prev}}">← previous week</a>{{if not $d.IsThisWeek}} · <a href="?week={{$d.Next}}">next week →</a> · <a href="?">this week</a>{{end}}</p>
{{if not $d.Mine}}<p class="muted">Only what you can see: sessions under each project's visibility, cards of projects you are in, memory shared with you.</p>
{{else}}<p class="muted">Others see less of this page: <a href="/panel/o/{{.Org}}/sessions?view=team">how others see your sessions</a>.</p>{{end}}

{{if $d.Assigned}}<h2>Open cards assigned</h2><ul>{{range $d.Assigned}}<li><a href="/panel/o/{{$.Org}}/cards/{{.Ref}}">{{.Ref}}</a> {{.Title}} <span class="badge">{{.Column}}</span></li>{{end}}</ul>{{end}}

<h2>Cards worked on</h2>
{{if $d.Worked}}<div class="scroll"><table><tr><th>Card</th><th>Now</th><th>What happened</th></tr>{{range $d.Worked}}<tr><td><a href="/panel/o/{{$.Org}}/cards/{{.Ref}}">{{.Ref}}</a> {{.Title}}</td><td><span class="badge{{if .Done}} ok{{end}}">{{.Column}}</span></td><td class="muted">{{.Summary}}</td></tr>{{end}}</table></div>
{{else}}<p class="muted">No card this week.</p>{{end}}

<h2>Pull requests</h2>
{{if $d.PRs}}<ul>{{range $d.PRs}}<li>{{if .URL}}<a href="{{.URL}}" rel="noopener noreferrer">{{.Title}}</a>{{else}}{{.Title}}{{end}} <span class="badge{{if eq .State "merged"}} ok{{end}}">{{label "state" .State}}</span> <span class="muted">{{.Repo}}</span></li>{{end}}</ul>
{{else}}<p class="muted">None linked to these cards this week.</p>{{end}}

<h2>Agent sessions</h2>
{{if $d.Sessions}}<div class="scroll"><table><tr><th>Started</th><th>Project</th><th>Length</th><th>Cards</th><th>What</th></tr>{{range $d.Sessions}}<tr><td><a href="/panel/o/{{$.Org}}/sessions/{{pathesc .User}}/{{pathesc .ID}}">{{date .Start}}</a> <span class="muted">{{.Client}}</span></td>
<td>{{if .Project}}{{.Project}}{{else}}<span class="muted">none</span>{{end}}</td><td>{{dur .Duration}}</td><td>{{range .Cards}}<a href="/panel/o/{{$.Org}}/cards/{{.}}">{{.}}</a> {{end}}</td>
<td>{{if eq .View "full"}}{{.Title}}{{else}}<span class="badge">summary</span>{{end}}</td></tr>{{end}}</table></div>
{{else}}<p class="muted">None you can see this week.</p>{{end}}

<h2>Memory written</h2>
{{if $d.Memory}}<ul>{{range $d.Memory}}<li><a href="/panel/o/{{$.Org}}/memory/{{.ID}}">{{.Title}}</a> <span class="badge">{{label "kind" .Kind}}</span>{{if .Project}} <span class="muted">{{.Project}}</span>{{end}}{{if eq .Visibility "private"}} <span class="muted">private</span>{{end}}</li>{{end}}</ul>
{{else}}<p class="muted">Nothing you can see this week.</p>{{end}}
{{template "foot"}}{{end}}
`
