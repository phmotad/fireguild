package panel

const gitTemplates = `
{{define "git"}}{{template "head" .}}{{$d := .D}}
<h1>Git webhooks</h1><p class="lead">When a pull request is merged, the provider tells FireGuild, which writes a summary of it in the memory of the repository's project, linked to the files, the merge commit and the card the branch names. With a model for <em>summarize</em> (Models), the summary reads the diff.</p>
{{if not $d.Secrets}}<div class="flash err" role="status">The server has no master key (<code>FIREGUILD_SECRET_KEY</code>), so it cannot keep webhook secrets.</div>{{end}}
{{if $d.NewSecret}}<div class="card" role="status" style="border-color:var(--ok)"><p style="margin:0 0 6px"><strong>Secret of the {{label "provider" $d.NewSecretFor}} webhook.</strong> Copy it now: it is not shown again.</p><p style="margin:0"><code style="user-select:all">{{$d.NewSecret}}</code></p></div>{{end}}
{{range $d.Hooks}}<div class="card"><h3 style="margin:0 0 4px;font-size:15px">{{label "provider" .Provider}} {{if .Hook}}<span class="badge ok">turned on</span>{{else}}<span class="badge">turned off</span>{{end}}</h3>
{{if .Hook}}<p style="margin:0 0 6px">Address: <code style="user-select:all">{{.URL}}</code></p><p class="muted" style="margin:0 0 8px">{{T .Setup}} Secret <code>{{.Hook.SecretHint}}</code>, set by {{.Hook.UpdatedBy}}. API token: {{if .Hook.HasToken}}<code>{{.Hook.TokenHint}}</code>{{else}}none{{if ne .Provider "github"}} (changed files are not listed){{else}} (public repositories only){{end}}{{end}}.</p>
<div class="inline"><form method="post" style="flex:2">{{template "csrf" $.CSRF}}<input type="hidden" name="action" value="token"><input type="hidden" name="provider" value="{{.Provider}}">
<div class="inline"><div><label for="t-{{.Provider}}">API token to read the changed files (read-only is enough; empty removes it)</label><input id="t-{{.Provider}}" name="token" type="password" autocomplete="off"></div><button type="submit">Save token</button></div></form></div>
<div class="inline" style="margin-top:8px"><form method="post">{{template "csrf" $.CSRF}}<input type="hidden" name="action" value="enable"><input type="hidden" name="provider" value="{{.Provider}}"><button class="small" type="submit">New secret</button></form>
<form method="post">{{template "csrf" $.CSRF}}<input type="hidden" name="action" value="disable"><input type="hidden" name="provider" value="{{.Provider}}"><button class="small danger" type="submit">Remove</button></form></div>
{{else}}<form method="post">{{template "csrf" $.CSRF}}<input type="hidden" name="action" value="enable"><input type="hidden" name="provider" value="{{.Provider}}"><p class="muted" style="margin:0 0 8px">{{T .Setup}}</p><button class="primary" type="submit"{{if not $d.Secrets}} disabled{{end}}>Turn on</button></form>{{end}}</div>{{end}}
<p class="muted">Only repositories linked to a project (Projects) are summarized; merges from others wait as <em>ignored</em> until you link the repository and retry.</p>

<h2>Merges received</h2>
{{if $d.Deliveries}}<div class="scroll"><table><tr><th>Received</th><th>Pull request</th><th>Project</th><th>Status</th><th></th></tr>
{{range $d.Deliveries}}<tr><td class="muted">{{date .ReceivedAt}}</td><td>{{label "provider" .Provider}} · {{if .URL}}<a href="{{.URL}}" rel="noopener noreferrer">{{.Repo}}#{{.Number}}</a>{{else}}{{.Repo}}#{{.Number}}{{end}}<br><span class="muted">{{.Title}}</span></td>
<td>{{.Project}}</td><td>{{if eq .Status "done"}}<span class="badge ok">done</span>{{else if eq .Status "failed"}}<span class="badge high">failed</span>{{else}}<span class="badge">{{label "status" .Status}}</span>{{end}}
{{if .ItemID}}<br><a href="/panel/o/{{$.Org}}/memory/{{.ItemID}}">summary</a>{{end}}{{if .Error}}<br><span class="muted">{{.Error}}</span>{{end}}{{if .Note}}<br><span class="muted">{{.Note}}</span>{{end}}</td>
<td>{{if or (eq .Status "failed") (eq .Status "ignored")}}<form method="post">{{template "csrf" $.CSRF}}<input type="hidden" name="action" value="retry"><input type="hidden" name="id" value="{{.ID}}"><button class="small" type="submit">Retry</button></form>{{end}}</td></tr>{{end}}</table></div>
{{else}}<div class="card muted">Nothing yet. After you turn a webhook on, merged pull requests show up here.</div>{{end}}
{{template "foot"}}{{end}}
`
