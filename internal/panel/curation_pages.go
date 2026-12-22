package panel

const curationTemplates = `
{{define "evidence"}}{{with .Provenance}}{{if .Evidence}}<div class="muted">{{.Evidence}}</div>{{end}}{{if .PRURL}}<div class="muted">PR: <a href="{{.PRURL}}" rel="noopener noreferrer">{{.PRURL}}</a></div>{{end}}{{if .Files}}<div class="muted">Files: {{range $i, $f := .Files}}{{if $i}}, {{end}}<code>{{$f}}</code>{{end}}</div>{{end}}{{end}}{{end}}

{{define "curation"}}{{template "head" .}}{{$d := .D}}
{{template "memsection" .}}
<h1>Curation</h1><p class="lead">What the weekly curation found in the knowledge you curate. Merges, rules and archiving decisions wait for you; flags and the archive of unused facts were applied already and are listed for the record. Low and medium risk proposals can be approved in a batch; high risk ones (rules, archiving a decision) one at a time.</p>
{{if .Admin}}{{with $d.M}}<div class="grid">
<div class="card"><div class="muted">Duplicates stopped at the write gate</div><div class="stat">{{pct .DuplicateRate}}</div><div class="muted">{{T "%d of %d writes" .Stopped .Writes}}: {{.Folded}} folded into an existing item, {{.Near}} held as near duplicates</div></div>
<div class="card"><div class="muted">Knowledge with evidence</div><div class="stat">{{pct .BackedRate}}</div><div class="muted">{{.Backed}} of {{.Active}} active items</div></div>
<div class="card"><div class="muted">Needs review</div><div class="stat">{{.Review}}</div><div class="muted">{{if .Review}}waiting {{$d.ReviewWait}} on average{{else}}nothing waits{{end}}</div></div>
<div class="card"><div class="muted">Open proposals</div><div class="stat">{{$d.Open}}</div><div class="muted">{{if $d.LateAll}}<strong>{{$d.LateAll}} older than {{$d.StaleDays}} days</strong>{{else}}none older than {{$d.StaleDays}} days{{end}}</div></div>
</div>
{{if .ByKind}}<details class="card"><summary>Use by kind</summary><table style="margin-top:10px"><tr><th>Kind</th><th>Active items</th><th>Marked useful</th></tr>{{range .ByKind}}<tr><td>{{label "kind" .Kind}}</td><td>{{.Items}}</td><td>{{.Useful}}</td></tr>{{end}}</table></details>{{end}}{{end}}
{{if $d.Costs}}<details class="card"><summary>Model cost by week</summary><table style="margin-top:10px"><tr><th>Week</th><th>Consolidation</th><th>Curation</th><th>PR and session summaries</th><th>Other</th><th>Total</th></tr>
{{range $d.Costs}}<tr><td>{{.Week}}</td><td>US$ {{money .Consolidation}}</td><td>US$ {{money .Curation}}</td><td>US$ {{money .Summaries}}</td><td>US$ {{money .Other}}</td><td><strong>US$ {{money .Total}}</strong></td></tr>{{end}}</table></details>{{end}}{{end}}

<div class="tabs">
<a href="?kind={{$d.Kind}}&risk={{$d.Risk}}&project={{$d.Project}}" {{if eq $d.Status ""}}class="on"{{end}}>Open</a>
<a href="?status=applied&kind={{$d.Kind}}&risk={{$d.Risk}}&project={{$d.Project}}" {{if eq $d.Status "applied"}}class="on"{{end}}>Applied</a>
<a href="?status=dismissed&kind={{$d.Kind}}&risk={{$d.Risk}}&project={{$d.Project}}" {{if eq $d.Status "dismissed"}}class="on"{{end}}>Dismissed</a>
<a href="?status=undone&kind={{$d.Kind}}&risk={{$d.Risk}}&project={{$d.Project}}" {{if eq $d.Status "undone"}}class="on"{{end}}>Undone</a>
<a href="?status=all&kind={{$d.Kind}}&risk={{$d.Risk}}&project={{$d.Project}}" {{if eq $d.Status "all"}}class="on"{{end}}>All</a></div>
<form method="get" class="filters"><input type="hidden" name="status" value="{{$d.Status}}">
<select name="kind" aria-label="Kind"><option value="">Any kind</option>{{range $d.Kinds}}<option value="{{.}}" {{if eq . $d.Kind}}selected{{end}}>{{label "kind" .}}</option>{{end}}</select>
<select name="risk" aria-label="Risk"><option value="">Any risk</option>{{range list "low" "medium" "high"}}<option value="{{.}}" {{if eq . $d.Risk}}selected{{end}}>{{label "risk" .}}</option>{{end}}</select>
<select name="project" aria-label="Project"><option value="">Any project</option>{{range $d.Projects}}<option {{if eq . $d.Project}}selected{{end}}>{{.}}</option>{{end}}</select>
<button type="submit">Filter</button></form>

{{if $d.Views}}<form method="post">{{template "csrf" .CSRF}}
{{if $d.Batch}}<div class="inline" style="margin-bottom:10px"><button class="primary" type="submit" name="act" value="approve-selected">Approve selected</button><button type="submit" name="act" value="dismiss-selected">Dismiss selected</button>{{if $d.Late}}<span class="muted">{{$d.Late}} waiting more than {{$d.StaleDays}} days</span>{{end}}</div>{{end}}
<div class="scroll"><table><tr><th></th><th>Proposal</th><th>Items</th><th>When</th><th></th></tr>
{{range $d.Views}}<tr id="p{{.ID}}"{{if .Late}} class="late"{{end}}>
<td>{{if .Batch}}<input type="checkbox" name="id" value="{{.ID}}" aria-label="{{T "Select proposal %d" .ID}}">{{end}}</td>
<td><strong>{{label "kind" .Kind}}</strong> <span class="badge {{.Risk}}">{{label "risk" .Risk}}</span>{{if .Late}} <span class="badge high">late</span>{{end}}{{if ne .Status "open"}} <span class="badge">{{label "status" .Status}}</span>{{end}}
<div class="muted">{{msg .Reason}}</div><div>{{msg .Effect}}</div>
<details><summary>{{if .Diff}}Change and evidence{{else}}Evidence{{end}}</summary>
{{if .Diff}}<div class="diff" role="group" aria-label="Before and after">{{range .Diff}}<div class="{{.Class}}">{{printf "%c" .Op}} {{.Text}}</div>{{end}}</div>{{end}}
{{with .Draft}}<p style="margin:8px 0 2px"><strong>Proposed:</strong> <a href="/panel/o/{{$.Org}}/memory/{{.ID}}">{{label "kind" .Kind}}: {{.Title}}</a></p>{{template "evidence" .}}{{end}}
{{range .Items}}<p style="margin:8px 0 2px"><a href="/panel/o/{{$.Org}}/memory/{{.ID}}">{{.Title}}</a> <span class="muted">({{label "kind" .Kind}}, confidence {{num .Confidence}}, retrieved {{.RetrievedCount}}×, useful {{.UsefulCount}}×)</span></p>{{template "evidence" .}}{{end}}
</details></td>
<td>{{range .Items}}<a href="/panel/o/{{$.Org}}/memory/{{.ID}}">{{.Title}}</a> <span class="badge {{statusClass .Status}}">{{label "status" .Status}}</span><br>{{end}}{{if .Project}}<span class="muted">{{.Project}}</span>{{end}}</td>
<td style="white-space:nowrap">{{date .CreatedAt}}{{if and .DecidedBy (ne .DecidedBy "curation")}}<br><span class="muted">{{label "status" .Status}} by {{.DecidedBy}}</span>{{end}}</td>
<td style="white-space:nowrap">{{if eq .Status "open"}}<button class="small primary" type="submit" name="act" value="approve:{{.ID}}">Approve</button> <button class="small" type="submit" name="act" value="dismiss:{{.ID}}">Dismiss</button>{{end}}{{if .Undo}}<button class="small" type="submit" name="act" value="undo:{{.ID}}">Undo</button>{{end}}</td></tr>{{end}}</table></div></form>
{{else}}<div class="card muted">{{if eq $d.Status ""}}No proposal waits for you.{{else}}Nothing here.{{end}}</div>{{end}}

{{if .Admin}}<h2>Weekly runs</h2>
<p class="muted">{{if $d.Schedule}}{{$d.Schedule}} (memory time zone){{else}}The weekly run is off on this server (memory.curation_weekday: off){{end}}. Merges and contradictions need a model in the <em>contradictions</em> task (Models); the other checks run without one.</p>
{{if $d.Runs}}<div class="scroll"><table><tr><th>Week</th><th>Status</th><th>Checked</th><th>Proposed</th><th>Applied</th><th>Cost</th><th>Note</th></tr>
{{range $d.Runs}}<tr><td>{{.Week}}</td><td><span class="badge{{if eq .Status "done"}} ok{{else if eq .Status "failed"}} high{{end}}">{{label "status" .Status}}</span></td><td>{{.Checked}}</td><td>{{.Proposals}}</td><td>{{.Applied}}</td><td>US$ {{money .Cost}}</td>
<td class="muted">{{msg .Note}}{{if .Error}} {{msg .Error}}{{end}}{{if .StartedBy}} (asked by {{.StartedBy}}){{end}}</td></tr>{{end}}</table></div>{{end}}
<form method="post" class="card inline" style="margin-top:12px">{{template "csrf" .CSRF}}
<div style="flex:2"><label style="display:flex;gap:6px;align-items:center;font-weight:400;color:var(--text);margin:28px 0 0"><input type="checkbox" name="force"> Run {{$d.Week}} again if it already ran</label></div>
<button class="primary" type="submit" name="act" value="curate">Curate now</button></form>{{end}}
{{template "foot"}}{{end}}
`
