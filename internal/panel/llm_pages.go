package panel

const llmTemplates = `
{{define "llm"}}{{template "head" .}}{{$d := .D}}{{$st := $d.Settings}}
<h1>Models</h1><p class="lead">The language models FireGuild uses for this organization: summaries, knowledge extraction and contradiction checks. Text is masked for secrets before it leaves the server, and every call is counted.</p>
{{if not $d.Secrets}}<div class="flash err" role="status">The server has no master key (<code>FIREGUILD_SECRET_KEY</code>), so it cannot store API keys. Providers without a key, like Ollama, still work.</div>{{end}}

<h2>Providers</h2>
{{if $d.Tested}}<div class="card"><p style="margin:0 0 6px"><strong>{{$d.Tested}}</strong>: {{if $d.TestError}}<span style="color:var(--warn)">{{$d.TestError}}</span>{{else}}answers with {{len $d.TestModels}} models.{{end}}</p>
{{if $d.TestModels}}<p class="muted" style="margin:0">{{range $i, $m := $d.TestModels}}{{if lt $i 60}}{{if $i}}, {{end}}<code>{{$m}}</code>{{end}}{{end}}{{if gt (len $d.TestModels) 60}} …{{end}}</p>{{end}}</div>{{end}}
<div class="scroll"><table><tr><th>Name</th><th>Kind</th><th>Address</th><th>Key</th><th>Where</th><th></th></tr>
{{range $d.Providers}}<tr><td><strong>{{.Name}}</strong>{{if .Shared}} <span class="badge">server</span>{{end}}</td><td>{{.Preset}}</td><td class="muted"><code>{{.BaseURL}}</code></td>
<td>{{if .HasKey}}<code>{{.KeyHint}}</code>{{else}}<span class="muted">none</span>{{end}}</td><td>{{if .Local}}<span class="badge ok">local</span>{{else}}<span class="badge">cloud</span>{{end}}</td>
<td style="white-space:nowrap"><form method="post">{{template "csrf" $.CSRF}}<input type="hidden" name="action" value="test"><input type="hidden" name="name" value="{{.Name}}"><button class="small" type="submit">Test</button></form>
{{if not .Shared}}<form method="post">{{template "csrf" $.CSRF}}<input type="hidden" name="action" value="remove"><input type="hidden" name="name" value="{{.Name}}"><button class="small danger" type="submit">Remove</button></form>{{end}}</td></tr>
{{else}}<tr><td colspan="6" class="muted">No providers yet. Add one below.</td></tr>{{end}}</table></div>
<form class="card" method="post" style="margin-top:10px">{{template "csrf" .CSRF}}<input type="hidden" name="action" value="provider">
<div class="inline"><div><label for="pp">Provider</label><select id="pp" name="preset">{{range $d.Presets}}<option value="{{.Name}}">{{T .Label}}</option>{{end}}</select></div>
<div><label for="pn">Name</label><input id="pn" name="name" type="text" required pattern="[a-z0-9][a-z0-9\-]*" placeholder="openrouter"></div>
<div><label for="pu">Address (optional for the known ones)</label><input id="pu" name="base_url" type="text" placeholder="http://ollama:11434/v1"></div></div>
<div class="inline"><div><label for="pk">API key (stored sealed; leave empty to keep the current one)</label><input id="pk" name="key" type="password" autocomplete="off"{{if not $d.Secrets}} disabled placeholder="needs FIREGUILD_SECRET_KEY on the server"{{end}}></div>
<div style="flex:0 0 auto"><label style="display:flex;gap:6px;align-items:center;font-weight:400;color:var(--text);margin:28px 0 0"><input type="checkbox" name="local"> Runs on our machines</label></div>
<button class="primary" type="submit">Save provider</button></div>
<p class="muted" style="margin:10px 0 0">Ollama runs open models (Llama, Qwen, Mistral) on your server: the text never leaves it. OpenRouter gives many models with one key. Gemini and OpenAI-compatible servers use the same protocol; Claude uses Anthropic's own. Saving a name again changes it.</p></form>

<h2>Models of each task</h2><p class="muted">First choice first: when a call fails, the next model answers. Prices (US$ per million tokens) count the cost of providers that do not report it; OpenRouter reports its own.</p>
{{range $d.Tasks}}{{$task := .}}<form class="card" method="post">{{template "csrf" $.CSRF}}<input type="hidden" name="action" value="route"><input type="hidden" name="task" value="{{.Name}}">
<h3 style="margin:0 0 4px;font-size:15px">{{T .Label}} <code>{{.Name}}</code></h3>
{{if .Inherited}}<p class="muted" style="margin:0 0 8px">Using the server's default: {{range $i, $t := .Targets}}{{if $i}}, then {{end}}{{$t.Provider}} · {{$t.Model}}{{end}}.</p>{{else if not .Targets}}<p class="muted" style="margin:0 0 8px">No model: this task is off.</p>{{end}}
{{range $i, $t := .Rows}}<div class="inline" style="margin-bottom:6px"><div style="flex:0 0 24px;min-width:0" class="muted">{{inc $i}}.</div>
<div><select name="provider_{{$i}}" aria-label="{{T "Provider %d" (inc $i)}}"><option value="">—</option>{{range $d.Providers}}<option{{if eq .Name $t.Provider}} selected{{end}}>{{.Name}}</option>{{end}}</select></div>
<div style="flex:2"><input type="text" name="model_{{$i}}" value="{{$t.Model}}" placeholder="model, like llama3.1:8b" aria-label="{{T "Model %d" (inc $i)}}"></div>
<div><input type="text" name="in_{{$i}}" value="{{if $t.PriceIn}}{{$t.PriceIn}}{{end}}" placeholder="in US$/M" aria-label="{{T "Input price %d" (inc $i)}}"></div>
<div><input type="text" name="out_{{$i}}" value="{{if $t.PriceOut}}{{$t.PriceOut}}{{end}}" placeholder="out US$/M" aria-label="{{T "Output price %d" (inc $i)}}"></div></div>{{end}}
<div class="inline" style="margin-top:8px"><label style="display:flex;gap:6px;align-items:center;font-weight:400;color:var(--text);margin:0;flex:1"><input type="checkbox" name="default"> Clear and use the server's default</label><button type="submit">Save</button></div></form>{{end}}

<h2>Policy</h2>
<form class="card" method="post">{{template "csrf" .CSRF}}<input type="hidden" name="action" value="settings">
<div class="inline"><div><label for="sb">Monthly budget (US$, empty for no limit)</label><input id="sb" name="budget" type="text" value="{{if $st.MonthlyBudget}}{{$st.MonthlyBudget}}{{end}}" placeholder="50"></div>
<div style="flex:2"><label style="display:flex;gap:6px;align-items:center;font-weight:400;color:var(--text);margin:28px 0 0"><input type="checkbox" name="local_only"{{if $st.LocalOnly}} checked{{end}}> Send text only to providers that run on our machines</label></div></div>
<div class="inline"><div><label for="se">Embeddings provider</label><select id="se" name="embed"><option value="">server default{{if not $d.DefaultEmbeddings}} (none: text search only){{end}}</option>{{range $d.Embedders}}<option{{if eq .Name $st.EmbedProvider}} selected{{end}}>{{.Name}}</option>{{end}}</select></div>
<div style="flex:2"><label for="sm">Embedding model</label><input id="sm" name="embed_model" type="text" value="{{$st.EmbedModel}}" placeholder="text-embedding-3-small, nomic-embed-text"></div>
<div><label for="sd">Dimensions (optional)</label><input id="sd" name="dimensions" type="text" value="{{if $st.EmbedDimensions}}{{$st.EmbedDimensions}}{{end}}"></div></div>
<p class="muted" style="margin:10px 0">When the budget is used up, the model tasks stop until next month; search and the rest go on. A new embedding model re-embeds the organization's memory in the background.</p>
<button class="primary" type="submit">Save policy</button></form>

<h2>This month</h2>
<div class="grid"><div class="card"><div class="muted">Spent</div><div class="stat">US$ {{money $d.Spent}}</div>{{if $st.MonthlyBudget}}<div class="muted">of {{money $st.MonthlyBudget}}</div>{{end}}</div></div>
{{if $d.Usage}}<div class="scroll"><table><tr><th>Task</th><th>Model</th><th>Calls</th><th>Failed</th><th>Tokens in / out</th><th>Cost</th></tr>
{{range $d.Usage}}<tr><td>{{.Task}}</td><td>{{.Provider}} · {{.Model}}</td><td>{{.Calls}}</td><td>{{if .Failures}}<span title="{{.LastError}}">{{.Failures}}</span>{{else}}0{{end}}</td><td>{{.InputTokens}} / {{.OutputTokens}}</td><td>US$ {{money .Cost}}</td></tr>
{{if .LastError}}<tr><td></td><td colspan="5" class="muted">Last error: {{.LastError}}</td></tr>{{end}}{{end}}</table></div>
{{else}}<div class="card muted">No calls yet this month.</div>{{end}}
{{template "foot"}}{{end}}
`
