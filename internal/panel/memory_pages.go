package panel

const memoryTemplates = `
{{define "memory-tabs"}}{{$d := .D}}<div class="tabs">
<a href="?q={{$d.Q}}&kind={{$d.Kind}}&project={{$d.Project}}" {{if eq $d.Status ""}}class="on"{{end}}>Current</a>
<a href="?q={{$d.Q}}&kind={{$d.Kind}}&project={{$d.Project}}&status=draft" {{if eq $d.Status "draft"}}class="on"{{end}}>Drafts</a>
<a href="?q={{$d.Q}}&kind={{$d.Kind}}&project={{$d.Project}}&status=needs_review" {{if eq $d.Status "needs_review"}}class="on"{{end}}>Needs review</a>
<a href="?q={{$d.Q}}&kind={{$d.Kind}}&project={{$d.Project}}&status=archived" {{if eq $d.Status "archived"}}class="on"{{end}}>Archived</a></div>{{end}}

{{define "memory"}}{{template "head" .}}{{$d := .D}}
<h1>Memory</h1><p class="lead">What people and agents recorded and you can see: decisions, gotchas, rules, facts and session summaries. Search ranks like an agent's <code>memory_search</code>.</p>
<form class="filters" method="get"><input type="text" name="q" value="{{$d.Q}}" placeholder="Search, as an agent would" aria-label="Search">
<select name="kind" aria-label="Kind"><option value="">All kinds</option>{{range $d.Kinds}}<option{{if eq . $d.Kind}} selected{{end}}>{{.}}</option>{{end}}</select>
<select name="project" aria-label="Project"><option value="">All projects</option>{{range $d.Projects}}<option{{if eq . $d.Project}} selected{{end}}>{{.}}</option>{{end}}</select>
<input type="hidden" name="status" value="{{$d.Status}}"><button type="submit">Search</button></form>
{{template "memory-tabs" .}}
{{if $d.Searched}}{{if $d.Hits}}<table><tr><th>Item</th><th>Kind</th><th>Project</th><th>Status</th><th>Found by</th></tr>
{{range $d.Hits}}<tr><td><a href="/panel/o/{{$.Org}}/memory/{{.ID}}">{{.Title}}</a><div class="muted">{{plain .Snippet}}</div></td><td>{{.Kind}}</td><td>{{if .Project}}{{.Project}}{{else}}<span class="muted">org</span>{{end}}</td>
<td><span class="badge {{statusClass .Status}}">{{.Status}}</span></td><td class="muted" style="white-space:nowrap">{{ranks .Ranks}}</td></tr>{{end}}</table>
{{else}}<div class="card muted">Nothing found for “{{$d.Q}}”.</div>{{end}}
{{else}}{{if $d.Items}}<table><tr><th>Item</th><th>Kind</th><th>Project</th><th>Status</th><th>Useful</th><th>Updated</th></tr>
{{range $d.Items}}<tr><td><a href="/panel/o/{{$.Org}}/memory/{{.ID}}">{{.Title}}</a>{{if eq .Visibility "private"}} <span class="badge">private</span>{{end}}</td><td>{{.Kind}}</td><td>{{if .Project}}{{.Project}}{{else}}<span class="muted">org</span>{{end}}</td>
<td><span class="badge {{statusClass .Status}}">{{.Status}}</span></td><td>{{.UsefulCount}}</td><td style="white-space:nowrap">{{date .UpdatedAt}}</td></tr>{{end}}</table>
{{else}}<div class="card"><p>Nothing here yet.</p><p class="muted">Agents record knowledge with <code>memory_record</code> and notes with <code>working_note_append</code>; with hooks on (<code>fireguild setup -hooks</code>) every Claude Code session leaves a private summary.</p></div>{{end}}{{end}}
{{template "foot"}}{{end}}

{{define "memory-item"}}{{template "head" .}}{{$d := .D}}{{$it := $d.D.Item}}{{$pv := $it.Provenance}}
<p><a href="/panel/o/{{.Org}}/memory">← Memory</a></p>
<h1>{{$it.Title}}</h1>
<p class="lead"><span class="badge {{statusClass $it.Status}}">{{$it.Status}}</span> {{$it.Kind}} · {{$it.Layer}} · {{if $it.Project}}project {{$it.Project}}{{else}}whole organization{{end}} · visible to {{if eq $it.Visibility "private"}}{{$it.Owner}} only{{else if eq $it.Visibility "team"}}team {{$it.Team}}{{else}}everyone who sees the project{{end}}</p>
{{if eq $it.Status "needs_review"}}<div class="flash err" role="status">Someone flagged this item as possibly wrong or outdated. Agents still see it, with a warning.</div>{{end}}
{{if $it.SupersededBy}}<div class="card">Superseded by <a href="/panel/o/{{.Org}}/memory/{{$it.SupersededBy}}">{{$it.SupersededBy}}</a>.</div>{{end}}
<pre>{{$it.Body}}</pre>
<div class="grid" style="margin-top:16px">
<div class="card"><h2 style="margin-top:0">Where it came from</h2>
<p>{{if $pv.Actor}}By <strong>{{$pv.Actor}}</strong>{{end}}{{if $pv.Client}} with {{$pv.Client}}{{end}}, {{date $it.CreatedAt}}</p>
{{if $pv.PRURL}}<p>Pull request <a href="{{$pv.PRURL}}" rel="noreferrer">{{$pv.PRURL}}</a></p>{{end}}
{{if $pv.CommitSHA}}<p>Commit <code>{{$pv.CommitSHA}}</code></p>{{end}}
{{if $pv.CardID}}<p>Card {{$pv.CardID}}</p>{{end}}
{{if $pv.SourceURL}}<p>Source <a href="{{$pv.SourceURL}}" rel="noreferrer">{{$pv.SourceURL}}</a></p>{{end}}
{{if $pv.Files}}<p>Files {{range $i, $f := $pv.Files}}{{if $i}}, {{end}}<code>{{$f}}</code>{{end}}</p>{{end}}
{{if $pv.Evidence}}<p>Evidence: {{$pv.Evidence}}</p>{{end}}
{{if $pv.SessionID}}<p class="muted">Session {{$pv.SessionID}}</p>{{end}}
{{if $pv.Sources}}<p class="muted">Recorded again {{len $pv.Sources}} more time(s) by {{range $i, $s := $pv.Sources}}{{if $i}}, {{end}}{{$s.Actor}}{{end}}.</p>{{end}}</div>
<div class="card"><h2 style="margin-top:0">Use</h2><p>In search results {{$it.RetrievedCount}}× · useful {{$it.UsefulCount}}× · confidence {{num $it.Confidence}} · version {{$it.Version}}</p>
<p class="muted">Updated {{date $it.UpdatedAt}}{{if not $it.LastVerifiedAt.IsZero}} · verified {{date $it.LastVerifiedAt}}{{end}}</p><p class="muted" style="margin:0"><code>{{$it.ID}}</code></p></div>
</div>
{{if ne $it.Layer "working"}}<h2>Feedback</h2>
<div class="grid"><form class="card" method="post">{{template "csrf" .CSRF}}<input type="hidden" name="action" value="feedback"><input type="hidden" name="signal" value="useful">
<p>Did this help you or an agent?</p><button type="submit">Useful</button></form>
<form class="card" method="post">{{template "csrf" .CSRF}}<input type="hidden" name="action" value="feedback">
<label for="fc">What is wrong or outdated? A curator reads this.</label><textarea id="fc" name="comment" required></textarea>
<div class="inline" style="margin-top:10px"><button type="submit" name="signal" value="outdated">Outdated</button><button type="submit" name="signal" value="wrong" class="danger">Wrong</button></div></form></div>{{end}}
{{if $d.CanShare}}<h2>Share</h2><form class="card inline" method="post">{{template "csrf" .CSRF}}<input type="hidden" name="action" value="share">
<div style="flex:3"><p style="margin:0">Only you see this item. Sharing it shows it to {{if $it.Project}}everyone who sees project {{$it.Project}}{{else}}the organization{{end}}{{if $d.Teams}} or to one of your teams{{end}}; as a draft, it waits for a curator's approval.</p></div>
{{if $d.Teams}}<div><label for="st">With</label><select id="st" name="team"><option value="">{{if $it.Project}}the project{{else}}the organization{{end}}</option>{{range $d.Teams}}<option value="{{.}}">team {{.}}</option>{{end}}</select></div>{{end}}
<button class="primary" type="submit">Share</button></form>{{end}}
{{if $d.CanCurate}}<h2>Curate</h2><form class="card inline" method="post">{{template "csrf" .CSRF}}<input type="hidden" name="action" value="status">
<div><label for="cs">Status</label><select id="cs" name="status">{{range $d.Statuses}}<option{{if eq . $it.Status}} selected{{end}}>{{.}}</option>{{end}}</select></div>
<div style="flex:3"><label for="cr">Reason (kept in the history)</label><input id="cr" name="reason" type="text" required></div><button class="primary" type="submit">Save</button></form>
{{else if and $d.Own (ne $it.Status "archived")}}<h2>Your item</h2><form class="card inline" method="post">{{template "csrf" .CSRF}}<input type="hidden" name="action" value="status"><input type="hidden" name="status" value="archived">
<div style="flex:3"><label for="ar">Why archive it?</label><input id="ar" name="reason" type="text" required></div><button class="danger" type="submit">Archive</button></form>{{end}}
{{if $d.D.Edges}}<h2>Links</h2><table><tr><th>From</th><th>Relation</th><th>To</th><th>By</th></tr>
{{range $d.D.Edges}}<tr><td>{{template "node" (list $.Org .SrcType .SrcID $it.ID)}}</td><td><code>{{.Rel}}</code></td><td>{{template "node" (list $.Org .DstType .DstID $it.ID)}}</td><td class="muted">{{.CreatedBy}}</td></tr>{{end}}</table>{{end}}
<h2>History</h2>
{{range $d.D.Versions}}<details class="card"><summary>Version {{.Version}} · <span class="badge {{statusClass .Status}}">{{.Status}}</span> · {{.ChangedBy}}, {{date .ChangedAt}}{{if .Reason}}: {{.Reason}}{{end}}</summary>
<p style="margin-top:10px"><strong>{{.Title}}</strong></p><pre>{{.Body}}</pre></details>{{end}}
{{template "foot"}}{{end}}

{{define "node"}}{{$org := index . 0}}{{$typ := index . 1}}{{$id := index . 2}}{{$self := index . 3}}{{if eq $typ "memory"}}{{if eq $id $self}}this item{{else}}<a href="/panel/o/{{$org}}/memory/{{$id}}">{{$id}}</a>{{end}}{{else}}{{$typ}} <code>{{$id}}</code>{{end}}{{end}}

{{define "memory-review"}}{{template "head" .}}{{$d := .D}}
<h1>Memory review</h1><p class="lead">Items you curate that wait for a decision: drafts the write gate held (no evidence, a near duplicate, a rule from someone who does not maintain the scope) and items someone flagged.</p>
{{if $d.Rows}}<table><tr><th>Item</th><th>Kind</th><th>Project</th><th>Status</th><th>Author</th><th>Updated</th></tr>
{{range $d.Rows}}<tr><td><a href="/panel/o/{{$.Org}}/memory/{{.ID}}">{{.Title}}</a></td><td>{{.Kind}}</td><td>{{if .Project}}{{.Project}}{{else}}<span class="muted">org</span>{{end}}</td><td><span class="badge {{statusClass .Status}}">{{.Status}}</span></td><td>{{.Provenance.Actor}}</td><td style="white-space:nowrap">{{date .UpdatedAt}}</td></tr>{{end}}</table>
{{else}}<div class="card muted">Nothing waits for you.</div>{{end}}
{{if $d.Mine}}<h2>Suggested from your notes</h2><p class="muted">The daily consolidation read your working notes and sessions and found these. Only you see them: share the ones worth keeping, so the curators can approve them, and archive the rest.</p>
<table><tr><th>Item</th><th>Kind</th><th>Project</th><th>Found</th><th></th></tr>
{{range $d.Mine}}<tr><td><a href="/panel/o/{{$.Org}}/memory/{{.ID}}">{{.Title}}</a></td><td>{{.Kind}}</td><td>{{if .Project}}{{.Project}}{{else}}<span class="muted">org</span>{{end}}</td><td style="white-space:nowrap">{{date .CreatedAt}}</td>
<td style="white-space:nowrap"><form method="post" action="/panel/o/{{$.Org}}/memory/{{.ID}}">{{template "csrf" $.CSRF}}<input type="hidden" name="action" value="share"><button class="small" type="submit">Share</button></form>
<form method="post" action="/panel/o/{{$.Org}}/memory/{{.ID}}">{{template "csrf" $.CSRF}}<input type="hidden" name="action" value="status"><input type="hidden" name="status" value="archived"><input type="hidden" name="reason" value="not worth keeping"><button class="small danger" type="submit">Archive</button></form></td></tr>{{end}}</table>{{end}}
{{if $d.ConsolidationOn}}<h2>Daily consolidation</h2>
<p class="muted">{{if lt $d.Hour 0}}The daily run is off on this server (memory.consolidation_hour: -1).{{else}}Every day after {{$d.Hour}}:00 (memory time zone), a model (task <em>extract</em> in Models) reads the previous day's notes, sessions and merged pull requests and proposes decisions, gotchas, rules and facts as drafts. What comes from a person's private notes is shown to that person first.{{end}}</p>
{{if $d.Runs}}<table><tr><th>Day</th><th>Status</th><th>Read</th><th>Proposals</th><th>Cost</th><th>Note</th></tr>
{{range $d.Runs}}<tr><td>{{.Day}}</td><td><span class="badge{{if eq .Status "done"}} ok{{else if eq .Status "failed"}} high{{end}}">{{.Status}}</span></td><td>{{.Sources}} items, {{.Batches}} batches</td><td>{{.Proposals}}</td><td>US$ {{money .Cost}}</td>
<td class="muted">{{.Note}}{{if .Error}} {{.Error}}{{end}}{{if .StartedBy}} (asked by {{.StartedBy}}){{end}}</td></tr>{{end}}</table>{{end}}
<form method="post" class="card inline">{{template "csrf" .CSRF}}<input type="hidden" name="action" value="consolidate">
<div><label for="cd">Day</label><input id="cd" name="day" type="text" value="{{$d.Yesterday}}" pattern="[0-9]{4}-[0-9]{2}-[0-9]{2}"></div>
<div style="flex:2"><label style="display:flex;gap:6px;align-items:center;font-weight:400;color:var(--text);margin:28px 0 0"><input type="checkbox" name="force"> Run again if it already ran</label></div>
<button class="primary" type="submit">Run now</button></form>{{end}}
{{if $d.CurationOn}}<h2>Weekly curation</h2>
<p class="muted">{{if $d.Schedule}}{{$d.Schedule}} (memory time zone){{else}}The weekly run is off on this server (memory.curation_weekday: off){{end}}: the curation flags knowledge about files that merged pull requests removed or changed a lot, archives what nobody used in 90 days with low confidence, proposes rules from knowledge seen in 3 or more sessions or pull requests, and asks a model (task <em>contradictions</em> in Models) to merge items that repeat and flag items that disagree. It only proposes: merges, rules and archiving decisions wait for you.</p>
{{if $d.Curation}}<table><tr><th>Proposal</th><th>Risk</th><th>Items</th><th>Proposed</th><th></th></tr>
{{range $d.Curation}}<tr><td><strong>{{.Kind}}</strong><br><span class="muted">{{.Reason}}</span></td><td><span class="badge{{if eq .Risk "high"}} high{{end}}">{{.Risk}}</span></td>
<td>{{range .Refs}}<a href="/panel/o/{{$.Org}}/memory/{{.ID}}">{{.Title}}</a> <span class="badge {{statusClass .Status}}">{{.Status}}</span><br>{{end}}</td>
<td>{{with .DraftItem}}<a href="/panel/o/{{$.Org}}/memory/{{.ID}}">{{.Kind}}: {{.Title}}</a>{{else}}<span class="muted">—</span>{{end}}</td>
<td style="white-space:nowrap"><form method="post">{{template "csrf" $.CSRF}}<input type="hidden" name="action" value="approve"><input type="hidden" name="id" value="{{.ID}}"><button class="small primary" type="submit">Approve</button></form>
<form method="post">{{template "csrf" $.CSRF}}<input type="hidden" name="action" value="dismiss"><input type="hidden" name="id" value="{{.ID}}"><button class="small" type="submit">Dismiss</button></form></td></tr>{{end}}</table>
{{else}}<div class="card muted">No curation proposal waits for you.</div>{{end}}
{{if $d.Changed}}<h3>Changed by the curation</h3><table><tr><th>Change</th><th>Items</th><th>When</th><th></th></tr>
{{range $d.Changed}}<tr><td><strong>{{.Kind}}</strong><br><span class="muted">{{.Reason}}</span></td>
<td>{{range .Refs}}<a href="/panel/o/{{$.Org}}/memory/{{.ID}}">{{.Title}}</a> <span class="badge {{statusClass .Status}}">{{.Status}}</span><br>{{end}}</td><td style="white-space:nowrap">{{date .CreatedAt}}{{if ne .DecidedBy "curation"}}<br><span class="muted">approved by {{.DecidedBy}}</span>{{end}}</td>
<td>{{if .Undo}}<form method="post">{{template "csrf" $.CSRF}}<input type="hidden" name="action" value="undo"><input type="hidden" name="id" value="{{.ID}}"><button class="small" type="submit">Undo</button></form>{{end}}</td></tr>{{end}}</table>{{end}}
{{if $.Admin}}{{if $d.CurationRuns}}<table><tr><th>Week</th><th>Status</th><th>Checked</th><th>Proposed</th><th>Applied</th><th>Cost</th><th>Note</th></tr>
{{range $d.CurationRuns}}<tr><td>{{.Week}}</td><td><span class="badge{{if eq .Status "done"}} ok{{else if eq .Status "failed"}} high{{end}}">{{.Status}}</span></td><td>{{.Checked}}</td><td>{{.Proposals}}</td><td>{{.Applied}}</td><td>US$ {{money .Cost}}</td>
<td class="muted">{{.Note}}{{if .Error}} {{.Error}}{{end}}{{if .StartedBy}} (asked by {{.StartedBy}}){{end}}</td></tr>{{end}}</table>{{end}}
<form method="post" class="card inline">{{template "csrf" .CSRF}}<input type="hidden" name="action" value="curate">
<div style="flex:2"><label style="display:flex;gap:6px;align-items:center;font-weight:400;color:var(--text);margin:28px 0 0"><input type="checkbox" name="force"> Run again if it already ran this week</label></div>
<button class="primary" type="submit">Curate now</button></form>{{end}}{{end}}
{{template "foot"}}{{end}}

{{define "memory-eval"}}{{template "head" .}}{{$d := .D}}
<h1>Memory evaluation</h1><p class="lead">The reference set: real questions and the items that should answer them. Each run searches as the person who asked and measures whether the right item comes back. Run it after changing weights, the embedding model or curating.</p>
{{with $d.Last}}<div class="grid">
<div class="card"><div class="muted">hit@5</div><div class="stat">{{pct .HitAt5}}</div>{{with $d.Prev}}<div class="muted">{{delta $d.Last.HitAt5 .HitAt5}} since run {{.ID}}</div>{{end}}</div>
<div class="card"><div class="muted">MRR</div><div class="stat">{{num .MRR}}</div>{{with $d.Prev}}<div class="muted">{{delta $d.Last.MRR .MRR}} since run {{.ID}}</div>{{end}}</div>
<div class="card"><div class="muted">Flagged item on top</div><div class="stat">{{pct .FlaggedTop}}</div></div>
<div class="card"><div class="muted">Cases</div><div class="stat">{{.Cases}}</div>{{if .Skipped}}<div class="muted">{{.Skipped}} skipped</div>{{end}}</div>
</div>
{{if $d.Worse}}<div class="flash err" role="alert">The last run is worse than the one before. Keep the change that caused it only on purpose.</div>{{end}}{{end}}
<form method="post" class="card inline">{{template "csrf" .CSRF}}<input type="hidden" name="action" value="run"><div><p style="margin:0">Search runs with the configured weights{{if not $d.Embeddings}}, without embeddings (text and links only){{end}}. To try other weights: <code>fireguild eval run -weights text=1,vector=1,graph=0.5</code>.</p></div><button class="primary" type="submit">Run now</button></form>
{{with $d.Last}}{{if .Misses}}<h2>Misses of the last run</h2><table><tr><th>Question</th><th>Asked by</th><th>Expected</th><th>Came at</th></tr>
{{range .Misses}}<tr><td>{{.Query}}</td><td>{{.User}}</td><td>{{range $i, $e := .Expected}}{{if $i}}, {{end}}<a href="/panel/o/{{$.Org}}/memory/{{$e}}">{{$e}}</a>{{end}}</td><td>{{if .Rank}}rank {{.Rank}}{{else}}<span class="muted">not in the top 10</span>{{end}}</td></tr>{{end}}</table>{{end}}{{end}}
{{if $d.Runs}}<h2>Runs</h2><table><tr><th>Run</th><th>When</th><th>By</th><th>Cases</th><th>hit@5</th><th>MRR</th><th>Flagged top</th><th>Setup</th></tr>
{{range $d.Runs}}<tr><td>{{.ID}}</td><td style="white-space:nowrap">{{date .At}}</td><td>{{.By}}</td><td>{{.Cases}}{{if .Skipped}} <span class="muted">(+{{.Skipped}} skipped)</span>{{end}}</td><td>{{pct .HitAt5}}</td><td>{{num .MRR}}</td><td>{{pct .FlaggedTop}}</td>
<td class="muted">text {{.Setup.Weights.Text}} · vector {{.Setup.Weights.Vector}} · graph {{.Setup.Weights.Graph}} · {{if .Setup.Model}}{{.Setup.Model}}{{else}}no embeddings{{end}}</td></tr>{{end}}</table>{{end}}
<h2>Cases</h2>
{{if $d.Cases}}<table><tr><th>#</th><th>Question</th><th>Asked by</th><th>Expected</th><th>From</th><th></th></tr>
{{range $d.Cases}}<tr><td>{{.ID}}</td><td>{{.Query}}{{if .Project}} <span class="muted">in {{.Project}}</span>{{end}}</td><td>{{.UserID}}</td><td>{{range $i, $e := .Expected}}{{if $i}}, {{end}}<a href="/panel/o/{{$.Org}}/memory/{{$e}}">{{$e}}</a>{{end}}</td><td>{{.Source}}</td>
<td><form method="post">{{template "csrf" $.CSRF}}<input type="hidden" name="action" value="remove"><input type="hidden" name="id" value="{{.ID}}"><button class="small danger" type="submit">Remove</button></form></td></tr>{{end}}</table>
{{else}}<div class="card"><p>No cases yet.</p>{{end}}
<p class="muted" style="margin-top:10px">Cases come in on their own when someone marks an item useful for a query (<code>memory_feedback</code> with <code>query</code>). Add or import more with <code>fireguild eval add</code> and <code>fireguild eval import</code>.</p>{{if not $d.Cases}}</div>{{end}}
{{template "foot"}}{{end}}
`
