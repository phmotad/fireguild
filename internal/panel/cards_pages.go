package panel

const cardsTemplates = `
{{define "cards"}}{{template "head" .}}{{$d := .D}}
<div class="pagehead"><h1>Board</h1>{{if $d.CanWrite}}<a class="button primary" href="#new">{{icon "plus"}}New card</a>{{end}}</div><p class="lead">Each project keeps its own cards. Agents read and move them with <code>cards_list</code>, <code>card_create</code> and <code>card_update</code>; name branches after them (<code>feat/{{if $d.Key}}{{$d.Key}}{{else}}APP{{end}}-12-short-name</code>).</p>
{{if not $d.Projects}}<div class="card muted">You are in no project yet.</div>{{else}}
<form class="filters" method="get"><select name="project" aria-label="Project" data-autosubmit>{{range $d.Projects}}<option value="{{.}}"{{if eq . $d.Project}} selected{{end}}>{{.}}</option>{{end}}</select>
<select name="assignee" aria-label="Assignee"><option value="">Anyone</option><option value="me"{{if eq $d.Filter.Assignee "me"}} selected{{end}}>Me</option><option value="none"{{if eq $d.Filter.Assignee "none"}} selected{{end}}>Nobody</option>
{{range $d.Members}}<option value="{{.UserID}}"{{if eq $d.Filter.Assignee .UserID}} selected{{end}}>{{.UserID}}</option>{{end}}</select>
<input name="label" type="text" placeholder="label" value="{{$d.Filter.Label}}" aria-label="Label"><input name="q" type="search" placeholder="Search titles and text" value="{{$d.Filter.Text}}" aria-label="Search">
<label class="muted" style="align-self:center"><input type="checkbox" name="archived" value="1"{{if $d.Filter.Archived}} checked{{end}}> archived</label><button type="submit">Filter</button></form>

<div class="board" role="list" data-board data-org="{{.Org}}" data-project="{{$d.Project}}" data-csrf="{{.CSRF}}" data-write="{{if $d.CanWrite}}1{{end}}">{{template "board" .}}</div>
{{if $d.CanWrite}}<p class="muted" style="font-size:13px">Drag a card to move it; the board updates by itself when anyone (or an agent) changes it. Without a mouse, open the card and use its move buttons.</p>{{end}}
<script src="/panel/static/board.js" defer></script>

{{if $d.CanWrite}}<form class="card" id="new" method="post" style="margin-top:16px">{{template "csrf" .CSRF}}<input type="hidden" name="action" value="create"><input type="hidden" name="project" value="{{$d.Project}}">
<h3 style="margin:0 0 8px;font-size:15px">New card in {{$d.Project}}</h3>
<div class="inline"><div style="flex:3"><label for="nt">Title</label><input id="nt" name="title" type="text" required maxlength="200" placeholder="Retry failed payments once"></div>
<div><label for="nc">Column</label><select id="nc" name="column">{{range $d.Columns}}<option value="{{.ID}}">{{T .Name}}</option>{{end}}</select></div>
<div><label for="na">Assignee</label><select id="na" name="assignee"><option value="">Nobody</option>{{range $d.Members}}<option value="{{.UserID}}"{{if eq .UserID $.User.ID}} selected{{end}}>{{.UserID}}</option>{{end}}</select></div>
<div><label for="nl">Labels</label><input id="nl" name="labels" type="text" placeholder="bug, checkout"></div></div>
<label for="nb">Details and acceptance criteria (markdown)</label><textarea id="nb" name="body" rows="3"></textarea>
<button class="primary" type="submit">Create card</button></form>{{end}}

{{if $d.CanManage}}<details class="card"><summary><strong>Board settings</strong> <span class="muted">key {{$d.Key}} · {{len $d.Columns}} columns</span></summary>
<form method="post" style="margin-top:10px">{{template "csrf" .CSRF}}<input type="hidden" name="action" value="columns"><input type="hidden" name="project" value="{{$d.Project}}">
<label for="cl">Columns, one per line, in order. End a line with <code>*</code> for a column where work is done. A column keeps its cards while its name stays; one that goes away must be empty.</label>
<textarea id="cl" name="columns" rows="6" spellcheck="false">{{$d.ColumnLines}}</textarea><button type="submit">Save columns</button></form>
<form method="post" class="inline" style="margin-top:12px">{{template "csrf" .CSRF}}<input type="hidden" name="action" value="key"><input type="hidden" name="project" value="{{$d.Project}}">
<div><label for="ck">Card key (only while the project has no cards)</label><input id="ck" name="key" type="text" value="{{$d.Key}}" pattern="[A-Za-z][A-Za-z0-9]{1,9}"></div><button type="submit">Change key</button></form>
<form method="post" class="inline" style="margin-top:12px">{{template "csrf" .CSRF}}<input type="hidden" name="action" value="merge"><input type="hidden" name="project" value="{{$d.Project}}">
<div><label for="cm">When a pull request that names a card merges, move the card to</label><select id="cm" name="column"><option value="*"{{if eq $d.MergeColumn "*"}} selected{{end}}>the first done column</option>
{{range $d.Columns}}<option value="{{.ID}}"{{if eq .ID $d.MergeColumn}} selected{{end}}>{{T .Name}}</option>{{end}}<option value=""{{if eq $d.MergeColumn ""}} selected{{end}}>nowhere: leave it</option></select></div><button type="submit">Save</button></form></details>{{end}}
{{end}}
{{template "foot"}}{{end}}

{{define "board"}}{{$d := .D}}{{range $d.Columns}}<section class="column" role="listitem" aria-label="{{T .Name}}" data-column="{{.ID}}">
<h2><span class="dot{{if .Done}} done{{end}}"></span>{{T .Name}} <span class="muted">{{len (index $d.ByColumn .ID)}}</span>{{if .Done}} <span class="badge ok">done</span>{{end}}</h2>
<div class="cards">{{range index $d.ByColumn .ID}}{{$b := index $d.Board .Number}}<a class="kcard" href="/panel/o/{{$.Org}}/cards/{{.Ref}}" data-ref="{{.Ref}}"><span class="kref">{{.Ref}}</span><span class="ktitle">{{.Title}}</span>
<span class="kmeta">{{if .Assignee}}<span class="badge">@{{.Assignee}}</span>{{end}}{{range .Labels}} <span class="badge">{{.}}</span>{{end}}</span>
{{if $b}}<span class="kmeta">{{if $b.Working}}<span class="badge ok" title="agent sessions working on it now"><span class="live"></span>{{join $b.Working ", "}}</span> {{end}}{{if $b.PR}}<span class="badge{{if eq $b.PR.State "merged"}} ok{{end}}" title="{{$b.PR.Title}}">PR · {{label "state" $b.PR.State}}</span> {{end}}{{if $b.Branch}}<code>{{$b.Branch}}</code>{{end}}</span>{{end}}</a>
{{end}}</div>{{if not (index $d.ByColumn .ID)}}<p class="muted empty" style="margin:4px 0">No cards.</p>{{end}}</section>{{end}}{{end}}

{{define "card"}}{{template "head" .}}{{$d := .D}}{{$c := $d.C}}
<p class="muted"><a href="/panel/o/{{.Org}}/cards?project={{$c.Project}}">Board</a> / {{$c.Project}}</p>
<h1><span class="muted">{{$c.Ref}}</span> {{$c.Title}} {{if $c.Archived}}<span class="badge">archived</span>{{end}}</h1>
<p class="lead">{{T $c.Column}}{{if $c.Done}} <span class="badge ok">done</span>{{end}} · {{if $c.Assignee}}assigned to {{$c.Assignee}}{{else}}nobody assigned{{end}}{{range $c.Labels}} <span class="badge">{{.}}</span>{{end}} · created by {{$c.CreatedBy}} {{date $c.CreatedAt}}{{if $c.ExternalID}} · {{$c.ExternalID}}{{end}}</p>
{{if $c.Body}}<div class="card">{{markdown $c.Body}}</div>{{end}}
{{if $c.Links}}<h2>Linked</h2>
<div class="scroll"><table><tr><th>What</th><th></th><th>Who</th><th>Last</th></tr>{{range $c.Links}}<tr><td>{{if eq .Kind "pr"}}pull request{{else}}{{label "kind" .Kind}}{{end}}{{if .State}} <span class="badge{{if eq .State "merged"}} ok{{end}}">{{label "state" .State}}</span>{{end}}</td>
<td>{{if eq .Kind "pr"}}{{if .URL}}<a href="{{.URL}}" rel="noopener noreferrer">{{.Title}}</a>{{else}}{{.Title}}{{end}}{{else if eq .Kind "session"}}<a href="/panel/o/{{$.Org}}/sessions/{{pathesc .Actor}}/{{pathesc .Key}}">{{sessionTitle .Title}}</a>{{else}}<code>{{.Key}}</code>{{end}}{{if .Repo}} <span class="muted">{{.Repo}}</span>{{end}}</td>
<td>{{.Actor}}</td><td class="muted">{{date .UpdatedAt}}</td></tr>{{end}}</table></div>{{else}}<p class="muted">Nothing linked yet: a branch, pull request or agent session that names {{$c.Ref}} links here.</p>{{end}}
{{if $d.CanWrite}}<form method="post" class="inline" style="margin-bottom:16px">{{template "csrf" .CSRF}}<input type="hidden" name="action" value="move">
{{range $d.Columns}}{{if ne .ID $c.ColumnID}}<button class="small" type="submit" name="column" value="{{.ID}}">→ {{T .Name}}</button> {{end}}{{end}}</form>
<details class="card"><summary><strong>Edit</strong></summary><form method="post" style="margin-top:10px">{{template "csrf" .CSRF}}<input type="hidden" name="action" value="save">
<label for="et">Title</label><input id="et" name="title" type="text" required maxlength="200" value="{{$c.Title}}">
<div class="inline"><div><label for="ec">Column</label><select id="ec" name="column">{{range $d.Columns}}<option value="{{.ID}}"{{if eq .ID $c.ColumnID}} selected{{end}}>{{T .Name}}</option>{{end}}</select></div>
<div><label for="ea">Assignee</label><select id="ea" name="assignee"><option value="">Nobody</option>{{range $d.Members}}<option value="{{.UserID}}"{{if eq .UserID $c.Assignee}} selected{{end}}>{{.UserID}}</option>{{end}}</select></div>
<div><label for="el">Labels</label><input id="el" name="labels" type="text" value="{{join $c.Labels ", "}}"></div></div>
<label for="eb">Details</label><textarea id="eb" name="body" rows="8">{{$c.Body}}</textarea><button class="primary" type="submit">Save</button></form></details>
<form method="post">{{template "csrf" .CSRF}}{{if $c.Archived}}<button class="small" type="submit" name="action" value="restore">Restore</button>{{else}}<button class="small danger" type="submit" name="action" value="archive">Archive</button>{{end}}</form>{{end}}
<h2>Activity</h2>
<div class="scroll"><table><tr><th>When</th><th>Who</th><th>What</th></tr>{{range $c.Activity}}<tr><td class="muted">{{date .At}}</td><td>{{.Actor}}{{if and .Client (ne .Client "panel")}} <span class="muted">via {{.Client}}</span>{{end}}</td><td>{{label "activity" .Action}}{{if .Detail}} <span class="muted">{{cardDetail .Action .Detail}}</span>{{end}}</td></tr>{{end}}</table></div>
{{template "foot"}}{{end}}
`
