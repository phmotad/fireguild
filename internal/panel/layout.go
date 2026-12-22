package panel

// The panel's look: design tokens and components in plain CSS, no
// libraries and no web fonts. Components read only the semantic tokens,
// so a theme is one block of them: light by default, dark when the person
// chose it, and the system's choice for "system". Density changes the
// rows and padding. The prototype and the token reference live in the
// design canvas; docs/panel-design.md describes them.

// lightTokens are the default theme's semantic tokens.
const lightTokens = `--bg:#F5F6F8;--surface:#FFFFFF;--surface-2:#F0F1F4;--line:#E2E4E9;--line-2:#CDD1D8;--text:#15171C;--text-2:#4A4F5A;--text-3:#6B7280;` +
	`--accent:#C2410C;--accent-hover:#A8360A;--on-accent:#FFFFFF;--accent-soft:#FDEEE6;--accent-ink:#9A3412;` +
	`--ok:#15803D;--ok-soft:#E5F5EA;--warn:#A16207;--warn-soft:#FDF4DC;--danger:#B91C1C;--danger-soft:#FCE9E9;--info:#1D4ED8;--info-soft:#E7EEFD;` +
	`--focus:#2563EB;--sh-1:0 1px 2px rgba(16,18,24,.06),0 1px 1px rgba(16,18,24,.04);--sh-2:0 12px 32px rgba(16,18,24,.16),0 2px 6px rgba(16,18,24,.08);color-scheme:light`

// darkTokens replace them in the dark theme.
const darkTokens = `--bg:#0E1014;--surface:#161920;--surface-2:#1C2028;--line:#272C36;--line-2:#363C48;--text:#ECEEF2;--text-2:#B4BAC5;--text-3:#8E95A2;` +
	`--accent:#FF7A45;--accent-hover:#FF9466;--on-accent:#1A0D06;--accent-soft:#3A2217;--accent-ink:#FFB08C;` +
	`--ok:#4ADE80;--ok-soft:#173222;--warn:#FACC15;--warn-soft:#352C0E;--danger:#F87171;--danger-soft:#3A1A1A;--info:#7AA2FF;--info-soft:#18233D;` +
	`--focus:#7AA2FF;--sh-1:0 1px 2px rgba(0,0,0,.4);--sh-2:0 16px 40px rgba(0,0,0,.55);color-scheme:dark`

const css = `{{define "css"}}<style>
:root{` + lightTokens + `;--side:#14161B;--side-2:#1D2027;--side-line:#262A32;--side-text:#C9CDD5;--side-muted:#8A909C;--flame:#FF7A45;
--row:44px;--pad:16px;--r-1:6px;--r-2:8px;--r-3:12px;--font:system-ui,-apple-system,"Segoe UI",Roboto,"Helvetica Neue",Arial,sans-serif;--mono:ui-monospace,"Cascadia Code","SFMono-Regular",Consolas,monospace}
html[data-theme=dark]{` + darkTokens + `;--side:#0A0C0F;--side-2:#161920;--side-line:#1C2028}
@media (prefers-color-scheme:dark){html[data-theme=system]{` + darkTokens + `;--side:#0A0C0F;--side-2:#161920;--side-line:#1C2028}}
html[data-theme=light] .to-light,html[data-theme=dark] .to-dark{display:none!important}@media (prefers-color-scheme:dark){html[data-theme=system] .to-dark{display:none!important}}@media not all and (prefers-color-scheme:dark){html[data-theme=system] .to-light{display:none!important}}
html[data-density=compact]{--row:36px;--pad:12px;font-size:13px}
*{box-sizing:border-box}html,body{margin:0}body{background:var(--bg);color:var(--text);font:14px/1.5 var(--font);-webkit-font-smoothing:antialiased}
html[data-density=compact] body{font-size:13px}
a{color:var(--accent-ink);text-decoration:none}a:hover{text-decoration:underline}
.i{width:18px;height:18px;flex:none;fill:none;stroke:currentColor;stroke-width:1.7;stroke-linecap:round;stroke-linejoin:round}.mark{width:28px;height:28px;flex:none}.spacer{flex:1}.muted{color:var(--text-3)}
:focus-visible{outline:2px solid var(--focus);outline-offset:2px}
.app{display:flex;min-height:100vh}
.side{flex:0 0 252px;width:252px;background:var(--side);color:var(--side-text);display:flex;flex-direction:column;gap:12px;padding:16px 12px;position:sticky;top:0;height:100vh;overflow-y:auto}
.logo{display:flex;align-items:center;gap:9px;padding:4px 8px;color:#fff;font-weight:800;font-size:16px;letter-spacing:-.01em}.logo:hover{text-decoration:none}
.side details{position:relative}.side summary{list-style:none;cursor:pointer}.side summary::-webkit-details-marker{display:none}
.orgsw summary,.goto summary,.me summary{display:flex;align-items:center;gap:10px;min-height:44px;padding:0 10px;border-radius:10px;color:var(--side-text)}
.orgsw summary{background:var(--side-2);min-height:50px}.orgsw summary:hover,.goto summary:hover,.me summary:hover{background:var(--side-2);color:#fff}
.goto summary{border:1px solid var(--side-line);min-height:38px}.goto summary .i,.orgsw summary .i,.me summary .i{color:var(--side-muted)}
kbd{font:11px var(--mono);padding:1px 6px;border:1px solid var(--side-line);border-bottom-width:2px;border-radius:5px;color:var(--side-muted)}
.who{flex:1;min-width:0;display:flex;flex-direction:column;line-height:1.25}.who strong{color:#fff;font-size:14px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}.who small{font-size:12px;color:var(--side-muted)}
.avatar{display:inline-grid;place-items:center;width:30px;height:30px;border-radius:999px;background:var(--accent-soft);color:var(--accent-ink);font-size:11px;font-weight:700;flex:none}.avatar.sq{border-radius:8px;background:var(--flame);color:#1A0D06}
.menu{position:absolute;left:0;right:0;top:calc(100% + 6px);z-index:40;display:flex;flex-direction:column;padding:6px;background:var(--surface);color:var(--text);border:1px solid var(--line);border-radius:var(--r-3);box-shadow:var(--sh-2)}
.menu.up{top:auto;bottom:calc(100% + 6px)}.menu a,.menu button.item{display:flex;align-items:center;gap:10px;width:100%;min-height:36px;padding:0 10px;border:0;border-radius:var(--r-2);background:transparent;color:var(--text);font:inherit;font-weight:500;justify-content:flex-start;text-align:left;cursor:pointer}
.menu a:hover,.menu button.item:hover{background:var(--surface-2);text-decoration:none}.menu a[aria-current]{font-weight:700}.menu .i{color:var(--text-3)}.menu hr{border:0;border-top:1px solid var(--line);margin:6px 0;width:100%}.menu form{margin:0}.menu button.item.danger{color:var(--danger)}
.palette{width:min(440px,80vw);max-height:70vh;overflow:auto}.palette input{margin-bottom:6px}.palette .gl{font-size:11px;font-weight:700;letter-spacing:.06em;text-transform:uppercase;color:var(--text-3);padding:8px 10px 2px}
.side nav{display:flex;flex-direction:column;gap:2px}
[hidden]{display:none!important}.side .palette{position:fixed;left:50%;right:auto;top:12vh;transform:translateX(-50%);z-index:60}.side .palette nav a{color:var(--text)}.side .palette nav a:hover,.side .palette nav a.on{background:var(--surface-2);color:var(--text);box-shadow:none}.side .palette nav a .i,.side .palette nav a.on .i{color:var(--text-3)}.side .palette .group{color:var(--text-3);padding:10px 10px 4px}.side .palette .count{background:var(--accent-soft);color:var(--accent-ink)}
.side nav a{display:flex;align-items:center;gap:11px;min-height:36px;padding:0 10px;border-radius:var(--r-2);color:var(--side-text);font-weight:500}.side nav a .i{color:var(--side-muted)}
.side nav a:hover{background:var(--side-2);color:#fff;text-decoration:none}.side nav a.on{background:var(--side-2);color:#fff;font-weight:600;box-shadow:inset 3px 0 0 var(--flame)}.side nav a.on .i{color:var(--flame)}
.side nav a span{flex:1}.count{min-width:20px;height:20px;padding:0 6px;border-radius:999px;background:var(--flame);color:#1A0D06;font-size:11.5px;font-weight:700;display:inline-grid;place-items:center;flex:none}
.group{font-size:11px;font-weight:700;letter-spacing:.06em;text-transform:uppercase;color:var(--side-muted);padding:14px 10px 6px}
.me{margin-top:auto;border-top:1px solid var(--side-line);padding-top:10px}
.content{flex:1;min-width:0;display:flex;flex-direction:column}
.top{display:flex;align-items:center;gap:12px;flex-wrap:wrap;padding:12px 32px;min-height:62px;background:var(--surface);border-bottom:1px solid var(--line);position:sticky;top:0;z-index:10}
.crumb{display:flex;align-items:center;gap:8px;color:var(--text-3);font-size:13px;min-width:0}.crumb strong{color:var(--text)}.crumb .i{width:14px;height:14px}
.search{flex:1 1 260px;max-width:460px;display:flex;align-items:center;gap:10px;height:38px;padding:0 12px;border:1px solid var(--line-2);border-radius:var(--r-2);background:var(--surface-2);color:var(--text-3);margin-left:auto}
.search:focus-within{border-color:var(--focus)}.search input[type=search]{flex:1;min-width:0;height:auto;padding:0;border:0;background:transparent;box-shadow:none;outline:none;color:var(--text)}
.iconbtn{width:38px;height:38px;padding:0;display:inline-grid;place-items:center;border:0;border-radius:var(--r-2);background:transparent;color:var(--text-2)}.iconbtn:hover{background:var(--surface-2)}
.top form{margin:0}
main{padding:28px 32px 64px;max-width:1240px;width:100%}
h1{font-size:26px;font-weight:750;line-height:1.2;letter-spacing:-.02em;margin:0 0 6px}h2{font-size:17px;font-weight:700;line-height:1.3;letter-spacing:-.01em;margin:32px 0 12px}h3{font-size:14px;margin:18px 0 8px}p{margin:0 0 12px}
.lead{color:var(--text-3);font-size:15px;max-width:760px;margin-bottom:24px}
.pagehead{display:flex;align-items:flex-end;justify-content:space-between;gap:16px;flex-wrap:wrap;margin-bottom:20px}.pagehead h1{margin:0}.pagehead .lead{margin:4px 0 0}
.card{background:var(--surface);border:1px solid var(--line);border-radius:var(--r-3);padding:18px 20px;margin-bottom:16px;box-shadow:var(--sh-1)}
.grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(220px,1fr));gap:16px}
.stat{font-size:28px;font-weight:750;line-height:1;letter-spacing:-.02em;margin:10px 0 6px;font-variant-numeric:tabular-nums}
.tile{display:flex;flex-direction:column;color:var(--text)}.tile:hover{text-decoration:none;border-color:var(--line-2)}.tile .ico{width:36px;height:36px;border-radius:10px;display:grid;place-items:center;background:var(--accent-soft);color:var(--accent-ink)}
.tile .ico.blue{background:var(--info-soft);color:var(--info)}.tile .ico.green{background:var(--ok-soft);color:var(--ok)}.tile .label{font-weight:600;color:var(--text-2);font-size:13px}.tile small{color:var(--text-3);font-size:12.5px}
.md{line-height:1.6;overflow-wrap:anywhere}.md>:first-child{margin-top:0}.md>:last-child{margin-bottom:0}.md h1,.md h2,.md h3,.md h4{margin:1.2em 0 .5em;line-height:1.3}.md h1{font-size:20px}.md h2{font-size:17px}.md h3,.md h4{font-size:15px}.md p,.md ul,.md ol,.md pre,.md blockquote,.md table{margin:0 0 .8em}.md ul,.md ol{padding-left:1.4em}.md li{margin:.2em 0}.md li:has(>input[type=checkbox]){list-style:none;margin-left:-1.3em}.md input[type=checkbox]{margin:0 .45em 0 0;vertical-align:-1px}.md code{font-size:.9em;background:var(--surface-2);padding:.1em .35em;border-radius:5px}.md pre code{background:none;padding:0}.md blockquote{border-left:3px solid var(--line);padding:.1em 0 .1em 1em;color:var(--text-2)}.md table{border-collapse:collapse;display:block;overflow-x:auto}.md th,.md td{border:1px solid var(--line);padding:6px 10px}.md hr{border:0;border-top:1px solid var(--line);margin:1.2em 0}.md img{max-width:100%}
.card.rows{padding:4px 20px}.ident{display:inline-flex;align-items:center;gap:10px;vertical-align:middle}.ident .avatar{width:28px;height:28px}.ident strong,.named strong{display:block;font-weight:600;color:var(--text)}.ident small,.named small{display:block;color:var(--text-3);font-size:12px}.named{display:inline-block}a.named:hover{text-decoration:none}a.named:hover strong{color:var(--accent)}.list{display:flex;flex-direction:column}.list>a,.list>div{display:flex;align-items:center;gap:14px;padding:14px 4px;border-bottom:1px solid var(--line);color:var(--text)}.list>a:hover{background:var(--surface-2);text-decoration:none}.list>:last-child{border-bottom:0}
.list .ico{width:36px;height:36px;border-radius:10px;display:grid;place-items:center;background:var(--surface-2);color:var(--text-2);flex:none}.list .txt{flex:1;min-width:0}.list .txt strong{display:block}.list .txt span{color:var(--text-3);font-size:13px}
.steps{list-style:none;margin:0 0 14px;padding:0;display:flex;flex-direction:column;gap:12px}.steps li{display:flex;gap:12px}.steps .n{width:24px;height:24px;border-radius:999px;display:inline-grid;place-items:center;background:var(--surface-2);font-size:12px;font-weight:700;flex:none}.steps small{display:block;color:var(--text-3)}
.copy{display:flex;gap:8px;align-items:center;padding:6px 6px 6px 12px;border:1px solid var(--line);border-radius:var(--r-2);background:var(--surface-2)}.copy code{flex:1;background:none;padding:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
table{width:100%;border-collapse:separate;border-spacing:0;background:var(--surface);border:1px solid var(--line);border-radius:var(--r-3);overflow:hidden;box-shadow:var(--sh-1)}
th,td{text-align:left;padding:0 var(--pad);height:var(--row);border-bottom:1px solid var(--line);vertical-align:middle}td{padding-top:8px;padding-bottom:8px}th{font-size:12px;color:var(--text-3);font-weight:600;background:var(--surface);white-space:nowrap}
tr:last-child td{border-bottom:0}tr:hover td{background:var(--surface-2)}
.scroll{overflow-x:auto;margin-bottom:16px}.scroll table{margin:0}
.badge{display:inline-flex;align-items:center;gap:5px;height:22px;padding:0 9px;border-radius:999px;background:var(--surface-2);color:var(--text-2);font-size:12px;font-weight:600;white-space:nowrap;vertical-align:middle}
.badge.ok,.badge.k-fact{background:var(--ok-soft);color:var(--ok)}.badge.medium,.badge.k-gotcha,.badge.warn{background:var(--warn-soft);color:var(--warn)}.badge.high,.badge.danger{background:var(--danger-soft);color:var(--danger)}
.badge.low,.badge.k-rule,.badge.info{background:var(--info-soft);color:var(--info)}.badge.k-decision,.badge.acc{background:var(--accent-soft);color:var(--accent-ink)}
label{display:block;font-size:13px;font-weight:600;margin:12px 0 6px;color:var(--text)}.hint{color:var(--text-3);font-size:12.5px;margin:6px 0 0;font-weight:400}
input[type=text],input[type=email],input[type=password],input[type=search],input[type=number],input[type=url],select,textarea{width:100%;height:38px;padding:0 12px;border:1px solid var(--line-2);border-radius:var(--r-2);background:var(--surface);color:var(--text);font:inherit}
textarea{height:auto;min-height:84px;padding:10px 12px;line-height:1.5}::placeholder{color:var(--text-3)}
input:focus,select:focus,textarea:focus{outline:none;border-color:var(--focus);box-shadow:0 0 0 3px color-mix(in srgb,var(--focus) 22%,transparent)}
input[type=checkbox],input[type=radio]{accent-color:var(--accent);width:16px;height:16px}
.inline{display:flex;gap:10px;align-items:end;flex-wrap:wrap}.inline>div{flex:1;min-width:140px}.inline form{display:contents}
button,.button{display:inline-flex;align-items:center;justify-content:center;gap:8px;height:36px;padding:0 14px;border-radius:var(--r-2);border:1px solid var(--line-2);background:var(--surface);color:var(--text);font:inherit;font-weight:600;cursor:pointer;white-space:nowrap;text-decoration:none}
button:hover,.button:hover{background:var(--surface-2);text-decoration:none}button.primary,.button.primary{background:var(--accent);border-color:var(--accent);color:var(--on-accent)}button.primary:hover,.button.primary:hover{background:var(--accent-hover);border-color:var(--accent-hover)}
button.danger{color:var(--danger)}button.danger:hover{background:var(--danger-soft)}button.small,.button.small{height:30px;padding:0 10px;font-size:12.5px;border-radius:7px}
td form{display:inline}td select{width:auto;height:32px;padding:0 8px}
.flash{display:flex;align-items:center;gap:10px;padding:12px 16px;border-radius:var(--r-3);margin-bottom:18px;font-weight:600;border:1px solid var(--line)}.flash.ok{background:var(--ok-soft);color:var(--ok)}.flash.err{background:var(--danger-soft);color:var(--danger)}
pre{background:var(--surface-2);border:1px solid var(--line);border-radius:var(--r-2);padding:14px 16px;overflow:auto;white-space:pre-wrap;word-break:break-word;font:13px/1.6 var(--mono);margin:0}
code{font:12.5px var(--mono);background:var(--surface-2);padding:1px 6px;border-radius:5px}
.secret{font-size:15px;padding:16px;user-select:all}.notice{display:flex;gap:12px;padding:12px 14px;border-radius:var(--r-3);background:var(--warn-soft);color:var(--text);margin-bottom:16px}.notice .i{color:var(--warn)}
.filters{display:flex;flex-wrap:wrap;gap:10px;align-items:center;margin-bottom:16px}.filters input{max-width:320px}.filters select{max-width:200px;width:auto}
details summary{cursor:pointer}
.diff{background:var(--surface);border:1px solid var(--line);border-radius:var(--r-3);padding:8px 0;font:13px/1.7 var(--mono);overflow:auto;margin:10px 0}.diff div{padding:0 16px;white-space:pre-wrap;word-break:break-word}.diff .add{background:var(--ok-soft)}.diff .del{background:var(--danger-soft)}
tr.late td{background:var(--danger-soft)}
.board{display:flex;gap:14px;overflow-x:auto;padding-bottom:8px;align-items:flex-start}.column{flex:0 0 280px;background:var(--surface-2);border:1px solid var(--line);border-radius:var(--r-3);padding:12px}.column h2{font-size:13px;margin:2px 4px 10px;letter-spacing:0;display:flex;align-items:center;gap:8px}
.timeline td{vertical-align:top}.timeline .prompt{white-space:pre-wrap}.timeline code{word-break:break-word}
.kcard[draggable=true]{cursor:grab}.kcard.dragging{opacity:.45}.column.over{outline:2px dashed var(--accent);outline-offset:2px}.kcard code{font-size:12px;background:none;padding:0;color:var(--text-3)}
.kcard{display:block;background:var(--surface);border:1px solid var(--line);border-radius:10px;padding:12px;margin-bottom:10px;color:var(--text);text-decoration:none;box-shadow:var(--sh-1)}.kcard:hover{border-color:var(--line-2);text-decoration:none}
.kref{display:block;font:12px var(--mono);color:var(--text-3);margin-bottom:4px}.ktitle{display:block;font-weight:600;line-height:1.4}.kmeta{margin-top:8px;font-size:12px;color:var(--text-3);display:flex;flex-wrap:wrap;gap:6px;align-items:center}
.dot{width:8px;height:8px;border-radius:999px;background:var(--accent)}.dot.done{background:var(--ok)}.live{width:6px;height:6px;border-radius:50%;background:currentColor}
.tabs{display:flex;flex-wrap:wrap;gap:22px;margin-bottom:20px;border-bottom:1px solid var(--line)}.tabs a{display:inline-flex;align-items:center;gap:8px;padding:10px 2px;margin-bottom:-1px;border-bottom:2px solid transparent;color:var(--text-3);font-weight:600}
.tabs .count{background:var(--accent-soft);color:var(--accent-ink)}.tabs a:hover{color:var(--text);text-decoration:none}.tabs a.on{color:var(--text);border-color:var(--accent)}
.seg{display:inline-flex;flex-wrap:wrap;gap:2px;padding:3px;border-radius:10px;background:var(--surface-2);border:1px solid var(--line)}.seg label{margin:0;display:inline-flex;align-items:center;gap:7px;min-height:34px;padding:0 14px;border-radius:7px;color:var(--text-2);font-weight:600;cursor:pointer}
.seg input{position:absolute;opacity:0;width:1px;height:1px}.seg label:has(input:checked){background:var(--surface);color:var(--text);box-shadow:var(--sh-1)}.seg label:has(input:focus-visible){outline:2px solid var(--focus)}
.chips{display:flex;flex-wrap:wrap;gap:8px;margin-bottom:16px}.chips a{display:inline-flex;align-items:center;gap:6px;height:30px;padding:0 12px;border:1px solid var(--line-2);border-radius:999px;background:var(--surface);color:var(--text-2);font-weight:600;font-size:13px}.chips a:hover{background:var(--surface-2);text-decoration:none}.chips a.on{background:var(--accent-soft);border-color:transparent;color:var(--accent-ink)}.chips b{font-weight:600;color:var(--text-3)}.chips a.on b{color:inherit}
.field{margin-bottom:22px}.field>label:first-child,.field>.label{display:block;font-size:13px;font-weight:600;margin:0 0 8px}
.empty{text-align:center;padding:40px 20px;display:flex;flex-direction:column;align-items:center;gap:8px}.empty .i{width:30px;height:30px;color:var(--text-3)}.empty p{color:var(--text-3);max-width:460px;margin:0}
.twocol{display:flex;flex-wrap:wrap;gap:24px;align-items:flex-start}.twocol>.main{flex:3 1 480px;min-width:0}.twocol>.aside{flex:2 1 300px;min-width:0}
.subnav{flex:0 1 220px;display:flex;flex-direction:column;gap:2px}.subnav a{display:flex;align-items:center;gap:10px;min-height:38px;padding:0 12px;border-radius:var(--r-2);color:var(--text-2);font-weight:600}.subnav a:hover{background:var(--surface-2);text-decoration:none}.subnav a.on{background:var(--surface);color:var(--text);box-shadow:var(--sh-1);border:1px solid var(--line)}
@media (max-width:860px){.app{flex-direction:column}.side{position:static;width:auto;height:auto;flex:none;flex-direction:row;align-items:center;gap:8px;padding:8px 12px;overflow:visible}.side>nav,.logo>span,.goto kbd,.me .who,.me summary>.i{display:none}.side .logo{padding:0}.orgsw{flex:1;min-width:0}.orgsw summary{min-height:44px}.goto{margin-left:auto}.goto summary{min-height:44px}.me{margin:0;border:0;padding:0}.me summary{padding:0 4px}.menu.up{top:calc(100% + 6px);bottom:auto;left:auto;width:min(280px,80vw)}.side .palette{top:64px;width:calc(100vw - 24px);max-height:calc(100vh - 80px)}.side .palette nav a{min-height:44px}.top{padding:10px 16px;position:static}main{padding:20px 16px 40px}}
</style>{{end}}`

const layout = css + `

{{define "navlink"}}{{$h := index . 0}}<a href="/panel/o/{{$h.Org}}/{{index . 1}}" {{if eq (navGroup $h.Nav) (index . 2)}}class="on" aria-current="page"{{end}}>{{icon (index . 3)}}<span>{{T (index . 4)}}</span>{{with index . 5}}<b class="count">{{.}}</b>{{end}}</a>{{end}}

{{define "navitems"}}{{if .Org}}
{{template "navlink" (list5 . "" "overview" "home" "Home" 0)}}
{{template "navlink" (list5 . "review" "review" "inbox" "Review inbox" .ReviewCount)}}
{{if or .CardsOn .SessionsOn}}<div class="group">Work</div>{{end}}
{{if .CardsOn}}{{template "navlink" (list5 . "cards" "cards" "cards" "Board" 0)}}{{end}}
{{if .SessionsOn}}{{template "navlink" (list5 . "sessions" "sessions" "sessions" "Sessions" 0)}}{{end}}
{{if or .CardsOn .SessionsOn}}{{template "navlink" (list5 . "people" "people" "people" "People" 0)}}{{end}}
<div class="group">Knowledge</div>
{{if .MemoryOn}}{{template "navlink" (list5 . "memory" "memory" "memory" "Memory" 0)}}{{end}}
{{template "navlink" (list5 . "skills" "skills" "catalog" "Skills" 0)}}
{{if or .ConnectOn (and .Admin (or .LLMOn .GitOn))}}<div class="group">Integrations</div>{{end}}
{{if .ConnectOn}}{{template "navlink" (list5 . "connectors" "connectors" "connectors" "Connectors" 0)}}{{end}}
{{if and .Admin .LLMOn}}{{template "navlink" (list5 . "llm" "llm" "models" "Models" 0)}}{{end}}
{{if and .Admin .GitOn}}{{template "navlink" (list5 . "git" "git" "git" "Git webhooks" 0)}}{{end}}
<div class="group">Organization</div>
{{template "navlink" (list5 . "projects" "projects" "projects" "Projects" 0)}}
{{template "navlink" (list5 . "members" "members" "members" "Members and teams" 0)}}
{{template "navlink" (list5 . "tokens" "tokens" "tokens" "Tokens" 0)}}
{{if .Admin}}{{template "navlink" (list5 . "audit" "audit" "audit" "Audit" 0)}}{{end}}
{{else}}<a href="/panel/" {{if eq .Nav "home"}}class="on" aria-current="page"{{end}}>{{icon "org"}}<span>Organizations</span></a>
{{if .User.Superadmin}}<a href="/panel/instance" {{if eq .Nav "instance"}}class="on" aria-current="page"{{end}}>{{icon "server"}}<span>Instance</span></a><a href="/panel/instance/audit" {{if eq .Nav "instance-audit"}}class="on" aria-current="page"{{end}}>{{icon "audit"}}<span>Instance audit</span></a>{{end}}
<a href="/panel/me" {{if eq .Nav "me"}}class="on" aria-current="page"{{end}}>{{icon "user"}}<span>Profile and preferences</span></a>{{end}}{{end}}

{{define "themeform"}}<form method="post" action="/panel/me/theme">{{template "csrf" .CSRF}}<input type="hidden" name="next" value="{{.Path}}">{{end}}

{{define "head"}}<!DOCTYPE html>
<html lang="{{lang}}" data-theme="{{or .Theme "system"}}" data-density="{{or .Density "comfortable"}}"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{T .Title}} · FireGuild</title>{{template "css"}}{{scriptTag}}</head><body><div class="app">
<aside class="side">
<a class="logo" href="/panel/">{{brand}}<span>FireGuild</span></a>
{{if .Org}}<details class="orgsw" data-menu><summary><span class="avatar sq">{{initials .Org}}</span><span class="who"><strong>{{.Org}}</strong><small>{{label "role" .Role}}</small></span>{{icon "switch"}}</summary>
<div class="menu">{{range .Orgs}}<a href="/panel/o/{{.Org}}/"{{if eq .Org $.Org}} aria-current="true"{{end}}>{{if eq .Org $.Org}}{{icon "check"}}{{else}}{{icon "org"}}{{end}}{{.Org}}</a>{{end}}<hr><a href="/panel/">{{icon "org"}}All organizations</a></div></details>{{end}}
<details class="goto" data-menu data-goto><summary>{{icon "search"}}<span class="spacer">Go to…</span><kbd>Ctrl K</kbd></summary>
<div class="menu palette" role="dialog" aria-label="Go to"><input type="search" placeholder="Search pages" aria-label="Search pages" data-goto-q><nav aria-label="Pages">{{template "navitems" .}}</nav></div></details>
<nav aria-label="Main">{{template "navitems" .}}</nav>
<details class="me" data-menu><summary>{{$name := .User.ID}}{{if .User.Name}}{{$name = .User.Name}}{{end}}<span class="avatar">{{initials $name}}</span><span class="who"><strong>{{$name}}</strong><small>{{if .User.Superadmin}}Superadmin{{else if .Role}}{{label "role" .Role}}{{else}}{{.User.ID}}{{end}}</small></span>{{icon "more"}}</summary>
<div class="menu up"><a href="/panel/me">{{icon "user"}}Profile and preferences</a>{{if .User.Superadmin}}<a href="/panel/instance">{{icon "server"}}Instance</a>{{end}}
{{template "themeform" .}}<button class="item to-light" type="submit" name="theme" value="light">{{icon "sun"}}Use the light theme</button><button class="item to-dark" type="submit" name="theme" value="dark">{{icon "moon"}}Use the dark theme</button></form><hr>
<form method="post" action="/oauth/logout">{{template "csrf" .CSRF}}<input type="hidden" name="continue" value="/panel/"><button class="item danger" type="submit">{{icon "signout"}}Sign out</button></form></div></details>
</aside>
<div class="content"><header class="top">
<nav class="crumb" aria-label="You are here">{{if .Org}}<span>{{.Org}}</span>{{icon "chevron"}}{{end}}<strong>{{T .Title}}</strong></nav>
{{if and .Org .MemoryOn}}<form class="search" method="get" action="/panel/o/{{.Org}}/memory" role="search">{{icon "search"}}<input type="search" name="q" placeholder="Search team memory" aria-label="Search team memory"></form>{{else}}<span class="spacer"></span>{{end}}
{{template "themeform" .}}<button class="iconbtn to-light" type="submit" name="theme" value="light" aria-label="Use the light theme" title="Use the light theme">{{icon "sun"}}</button><button class="iconbtn to-dark" type="submit" name="theme" value="dark" aria-label="Use the dark theme" title="Use the dark theme">{{icon "moon"}}</button></form>
</header>
<main>
{{if .OK}}<div class="flash ok" role="status">{{icon "check"}}{{T .OK}}</div>{{end}}{{if .Err}}<div class="flash err" role="alert">{{icon "alert"}}{{T .Err}}</div>{{end}}
{{end}}

{{define "foot"}}</main></div></div></body></html>{{end}}

{{define "csrf"}}<input type="hidden" name="csrf" value="{{.}}">{{end}}

{{define "who"}}<span class="ident"><span class="avatar">{{initials .Label}}</span><span><strong>{{.Label}}</strong>{{if ne .Label .ID}}<small>{{.ID}}</small>{{end}}</span></span>{{end}}
{{define "message"}}<!DOCTYPE html><html lang="{{lang}}" data-theme="{{or .Theme "system"}}"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{T .Title}} · FireGuild</title>{{template "css"}}</head><body><main style="margin:12vh auto;max-width:480px">
<div class="card" style="padding:28px"><a class="logo" href="/panel/" style="color:var(--text);padding:0 0 18px">{{brand}}<span>FireGuild</span></a><h1>{{T .Title}}</h1><p class="muted">{{T .Message}}</p><p><a href="/panel/">Back to the panel</a></p></div></main></body></html>{{end}}
`
