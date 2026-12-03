package planweb

import (
	"html/template"
	"strings"
	"time"
)

// plural picks the word that agrees with n, so a fleet of one reads as one.
func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// at is a history timestamp as a reader reads it. An unreadable stamp is
// printed as it came, because a page is a record and not a validator.
func at(stamp string) string {
	t, err := time.Parse(time.RFC3339, stamp)
	if err != nil {
		return stamp
	}
	return t.Local().Format("2006-01-02 15:04")
}

// tmpl is the viewer's only renderer. Every value a page shows goes through it,
// so a unit id, a goal or a report cannot carry markup into the document; only
// the rendered prose is trusted, and prose.HTML is what makes it safe.
var tmpl = template.Must(template.New("plan").Funcs(template.FuncMap{
	"join": strings.Join,
	"at":   at,
	"pl":   plural,
}).Parse(planTemplates))

const planTemplates = `{{define "head"}}<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.Title}} - dm plan</title>
<style>
:root { --ink: #d6d6d6; --dim: #8a8a8a; --rule: #333; --ground: #131313; --panel: #1b1b1b; }
* { box-sizing: border-box; }
html { background: var(--ground); }
body {
  margin: 0 auto; padding: 20px 20px 56px; max-width: 82rem;
  color: var(--ink); background: var(--ground);
  font: 400 14px/1.55 ui-monospace, "Fira Mono", "SFMono-Regular", Menlo, Consolas, monospace;
}
a { color: #7aa2f7; text-decoration: none; }
a:hover { text-decoration: underline; }
code { font: inherit; }
h1 { margin: 0 0 4px; font-size: 19px; letter-spacing: 0.02em; }
h2 { margin: 26px 0 6px; font-size: 12px; text-transform: uppercase; letter-spacing: 0.12em; color: var(--dim); font-weight: 700; }
h2::before { content: "[ "; } h2::after { content: " ]"; }
p { margin: 4px 0; }
.meta { color: var(--dim); }
.dim { color: var(--dim); }
.crumbs { color: var(--dim); margin-bottom: 10px; font-size: 13px; }
.status { text-transform: uppercase; font-weight: 700; font-size: 11px; letter-spacing: 0.06em; white-space: nowrap; }
table { border-collapse: collapse; width: 100%; }
th, td { text-align: left; padding: 4px 10px 4px 0; border-bottom: 1px solid var(--rule); vertical-align: baseline; }
th { color: var(--dim); font-weight: 400; text-transform: uppercase; font-size: 11px; letter-spacing: 0.08em; }
tbody tr:hover { background: var(--panel); }
td.num { text-align: right; color: var(--dim); }
dl.facts { display: grid; grid-template-columns: max-content 1fr; gap: 2px 16px; margin: 10px 0; }
dl.facts dt { color: var(--dim); }
dl.facts dd { margin: 0; overflow-wrap: anywhere; }
.goal { white-space: pre-wrap; margin: 8px 0; }
.rule { color: var(--dim); }
.goal { white-space: pre-wrap; margin: 8px 0; }
.chip { display: inline-block; border: 1px solid var(--rule); padding: 0 6px; margin-right: 8px; font-size: 12px; }
.file { border-top: 1px solid var(--rule); margin-top: 14px; padding-top: 8px; }
.file > h3 { margin: 0 0 6px; font-size: 12px; color: var(--dim); font-weight: 400; }
.file > h3 .path { color: #5f5f5f; margin-left: 8px; }
.missing { color: #e06c75; }
.md { max-width: 78ch; }
.md h1, .md h2, .md h3, .md h4 { margin: 14px 0 6px; text-transform: none; letter-spacing: 0; color: var(--ink); font-size: 15px; font-weight: 700; }
.md h2::before, .md h2::after { content: ""; }
.md pre { background: #0d0d0d; border: 1px solid var(--rule); padding: 8px 10px; overflow-x: auto; }
.md code { background: #0d0d0d; padding: 1px 4px; }
.md pre code { background: none; padding: 0; }
.md blockquote { margin: 8px 0; padding-left: 10px; border-left: 2px solid var(--rule); color: var(--dim); }
.md table { width: auto; }
.md td, .md th { border: 1px solid var(--rule); }
.empty { margin-top: 20px; color: var(--dim); }
.views { color: var(--dim); font-size: 13px; margin-top: 10px; }
.views a { color: #7aa2f7; }
.note { color: var(--dim); font-size: 12px; margin: 18px 0 2px; }
/* The tree is rows, not a canvas: connectors are characters, so the indentation
   is exact at any font size and needs no scale, no scroll and no image. */
/* The tree is nested lists and rules, not a canvas and not glyphs: the rail is a
   border on the child list, the stub is a hairline on the child, and the last
   child masks the rail below it so a branch ends where it ends. */
.tree, .tree ul { list-style: none; margin: 0; padding: 0; }
.tree { margin-top: 6px; }
.tree ul { margin-left: 13px; padding-left: 17px; border-left: 1px solid #333; }
.tree li { position: relative; }
.tree li::before {
  content: ""; position: absolute; left: -17px; top: 13px; width: 17px; height: 1px; background: #333;
}
.tree li:last-child::after {
  content: ""; position: absolute; left: -18px; top: 13px; bottom: 0; width: 1px;
  background: var(--ground);
}
.tree > li::before, .tree > li::after { display: none; }
.trow {
  display: flex; gap: 9px; align-items: baseline; padding: 3px 2px; min-height: 26px;
  color: var(--ink); text-decoration: none; border-bottom: 1px solid #1a1a1a;
}
a.trow:hover { background: var(--panel); }
.trow .ident { flex: 0 0 auto; font-weight: 700; white-space: nowrap; }
.trow .join { flex: 0 0 2.2em; color: var(--dim); font-size: 11px; }
.trow .lane { flex: 0 0 auto; min-width: 3.5em; color: var(--dim); white-space: nowrap; }
.trow .goal { flex: 1 1 auto; color: var(--dim); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.trow .state { flex: 0 0 auto; font-size: 12px; }
/* The row the address names: the page opened at a line, or a reader came back
   to the tree from the unit they were reading. */
.tree li:target > .trow, .tree li:target > .trow:hover { background: #232323; box-shadow: inset 2px 0 0 #7aa2f7; }
tr:target { background: #232323; }
.trow.loop { color: var(--dim); }
.trow.loop .ident { font-weight: 400; color: var(--dim); }
@media (max-width: 720px) {
  .trow { gap: 6px; }
  .trow .join, .trow .lane { display: none; }
  .tree ul { padding-left: 13px; margin-left: 9px; }
  .tree li::before { left: -13px; width: 13px; }
  .tree li:last-child::after { left: -14px; }
}
.views { color: var(--dim); font-size: 13px; margin-top: 10px; }
.views a { color: #7aa2f7; }
/* The drawing scales with the page: viewBox and a width, no fixed height, so a
   wide window draws a bigger graph instead of a small one in a wide margin. */
.graph { overflow-x: auto; margin-top: 18px; }
.graph svg { display: block; width: 100%; height: auto; min-width: 480px; margin-inline: auto; }
.graph .node rect.box { fill: var(--panel); stroke-width: 1.5; }
.graph .node.dim rect { opacity: .45; }
.graph .node.dim text { opacity: .6; }
.graph .wave { stroke: #2a2a2a; stroke-width: 1; stroke-dasharray: 2 6; }
.graph .edge { fill: none; stroke: #4c4c4c; stroke-width: 1.5; }
.graph .edge.dim { stroke: #333; }
.graph a:hover rect.box { stroke-width: 2.5; }
.graph-note { color: var(--dim); font-size: 12px; margin-top: 6px; }
#stale-note { display: none; margin: 0 0 12px; color: #f0c674; }
body.stale #stale-note { display: block; }
body.stale #live { opacity: .7; }
footer { margin-top: 44px; color: var(--dim); border-top: 1px solid var(--rule); padding-top: 10px; font-size: 12px; }
@media (max-width: 720px) { dl.facts { grid-template-columns: 1fr; } table.wide { display: block; overflow-x: auto; } }
</style>
</head>
<body class="{{.Body}}"{{if .Live}} data-live="1"{{end}}>
<p id="stale-note">the session stopped answering: this page is the last good read</p>{{end}}

{{define "foot"}}
<footer>dm plan, read only.{{if .Session}} <a href="{{.Session}}">the session</a>.{{end}}</footer>
{{if .Live}}<script>
(() => {
  // A live plan page swaps its own body from the server's fragment. The server
  // keeps the only renderer, so the page holds no formatting code, and a poll
  // that fails keeps the last good read rather than blanking the screen.
  if (!document.body.dataset.live) return;
  const live = document.getElementById("live");
  if (!live) return;
  let busy = false;
  async function poll() {
    if (document.hidden || busy) return;
    busy = true;
    try {
      const res = await fetch(location.pathname + (location.search ? location.search + "&" : "?") + "frag=1", { cache: "no-store" });
      if (!res.ok) throw new Error(res.status);
      const doc = new DOMParser().parseFromString(await res.text(), "text/html");
      const next = doc.getElementById("live");
      if (next) live.replaceWith(next);
      document.body.classList.remove("stale");
    } catch {
      document.body.classList.add("stale");
    } finally {
      busy = false;
    }
  }
  setInterval(poll, 2000);
})();
</script>{{end}}
</body>
</html>{{end}}

{{define "fleet"}}
<div id="live">
<header>
<h1>plan</h1>
<p class="meta">{{.Model.Summary.Plans}} {{pl .Model.Summary.Plans "plan" "plans"}} &middot; {{.Model.Summary.Repos}} {{pl .Model.Summary.Repos "repo" "repos"}} &middot; {{.Model.Summary.Units}} {{pl .Model.Summary.Units "unit" "units"}} &middot; {{.Model.Summary.Working}} working &middot; {{.Model.Summary.Blocked}} blocked &middot; {{.Model.Summary.Ready}} ready &middot; {{.Model.Summary.Settled}} settled</p>
</header>
<main>
{{- range .Bands}}
<section>
<h2>{{.Label}} ({{len .Rows}})</h2>
<table class="wide">
<thead><tr><th>status</th><th>unit</th><th>encounter</th><th>minion</th><th>branch</th><th>moved</th></tr></thead>
<tbody>
{{- range .Rows}}
<tr>
<td><span class="status" style="color:{{.Colour}}">{{.Band}}</span></td>
<td>{{if .Href}}<a href="{{.Href}}">{{.Row.ID}}</a>{{else}}{{.Row.ID}}{{end}}</td>
<td class="dim">{{if .Href}}<a class="dim" href="{{.Href}}">{{.Row.Encounter}}</a>{{else}}{{.Row.Encounter}}{{end}}</td>
<td class="dim">{{.Row.Minion}}{{if .Row.Role}} &middot; {{.Row.Role}}{{end}}</td>
<td class="dim">{{.Row.Branch}}{{if .Row.Ahead}} <span class="rule">+{{.Row.Ahead}}</span>{{end}}{{if .Row.Dirty}} <span class="rule">{{.Row.Dirty}} dirty</span>{{end}}</td>
<td class="dim">{{.Touch}}</td>
</tr>
{{- end}}
</tbody>
</table>
</section>
{{- end}}
{{- if not .Bands}}
<p class="empty">No plan under any root. Start one with <code>dm plan init</code>.</p>
{{- end}}
</main>
</div>
{{end}}

{{define "encounter"}}
<div id="live">
<header>
<nav class="crumbs">{{if .Session}}<a href="{{.Session}}">session</a> / {{end}}<a href="/plan/">plan</a> / {{.Key.Project}}</nav>
<h1>{{.Key.Encounter}}</h1>
<p class="meta">{{with .Plan.Repo}}{{.}}{{else}}no repo named{{end}}{{with .Plan.Base}} &middot; base {{.}}{{end}} &middot; concurrency {{.Plan.Concurrency}}</p>
<p class="meta">{{.Enc.Path}}</p>
<p class="views">{{if eq .View "tree"}}tree &middot; <a href="{{.Key.String}}/?view=sections">sections</a>{{else}}<a href="{{.Key.String}}/">tree</a> &middot; sections{{end}}</p>
</header>
<main>
{{- if eq .View "tree"}}
{{- if .Tree}}
<p class="note">{{.Note}}</p>
<ul class="tree">
{{- range .Tree}}{{template "tree-node" .}}{{end}}
</ul>
{{- else}}
<p class="empty">This plan lists no unit.</p>
{{- end}}
{{- else}}
{{- range .Sections}}
<section>
<h2>{{.Label}} ({{len .Rows}})</h2>
<table class="wide">
<thead><tr><th>status</th><th>unit</th><th>minion</th><th>deps</th><th>landed</th><th>note</th><th>report</th><th>pane</th></tr></thead>
<tbody>
{{- $colour := .Colour}}
{{- range .Rows}}
<tr id="u-{{.Row.ID}}">
<td><span class="status" style="color:{{$colour}}">{{.Row.Status}}</span></td>
<td><a href="{{.Href}}">{{.Row.ID}}</a></td>
<td class="dim">{{.Row.Minion}}{{if .Row.Role}} &middot; {{.Row.Role}}{{end}}</td>
<td class="dim">{{.Row.DepsDone}}/{{.Row.DepsTotal}}{{if .Row.WaitsOn}} &middot; waits {{join .Row.WaitsOn " "}}{{end}}</td>
<td class="dim">{{if .Row.Landed}}{{.Row.Landed}}{{end}}</td>
<td class="dim">{{.Row.Note}}</td>
<td class="dim">{{if .Report}}yes{{else}}no{{end}}</td>
<td class="dim">{{if .Row.Pane}}{{.Row.Pane}}{{end}}</td>
</tr>
{{- end}}
</tbody>
</table>
</section>
{{- end}}
{{- if not .Sections}}
<p class="empty">This plan lists no unit.</p>
{{- end}}

{{- if .Snapshot.Loops}}
<section>
<h2>Loops</h2>
<table class="wide">
<thead><tr><th>loop</th><th>round</th><th>state</th><th>reviewer</th><th>fixer</th><th>units</th></tr></thead>
<tbody>
{{- range .Snapshot.Loops}}
<tr>
<td>{{.ID}}</td>
<td>{{.Round}}/{{.Rounds}}</td>
<td>{{.State}}</td>
<td class="dim">{{.Reviewer}}</td>
<td class="dim">{{.Fixer}}</td>
<td class="dim">{{join .Units " "}}</td>
</tr>
{{- end}}
</tbody>
</table>
</section>
{{- end}}

{{- if .Snapshot.Minions}}
<section>
<h2>Lanes</h2>
<table class="wide">
<thead><tr><th>id</th><th>role</th><th>status</th><th>branch</th><th>ahead</th><th>dirty</th></tr></thead>
<tbody>
{{- range .Snapshot.Minions}}
<tr>
<td>{{.ID}}</td>
<td class="dim">{{.Role}}</td>
<td class="dim">{{.Status}}</td>
<td class="dim">{{.Branch}}</td>
<td class="dim">{{if .Ahead}}+{{.Ahead}}{{end}}</td>
<td class="dim">{{if .Dirty}}{{.Dirty}}{{end}}</td>
</tr>
{{- end}}
</tbody>
</table>
</section>
{{- end}}
{{- end}}
</main>
</div>
{{end}}

{{define "unit"}}
<header>
<nav class="crumbs">{{if .Session}}<a href="{{.Session}}">session</a> / {{end}}<a href="/plan/">plan</a> / <a href="/plan/{{.Key.Project}}/">{{.Key.Project}}</a> / <a href="{{.Key.String}}/#u-{{.Row.ID}}">{{.Key.Encounter}}</a></nav>
<h1>{{.Row.ID}}</h1>
<p class="meta"><span class="status" style="color:{{.Colour}}">{{.Row.Status}}</span> &middot; {{.Row.Minion}}{{if .Row.Role}} &middot; {{.Row.Role}}{{end}}{{- if .Row.Pane}} &middot; {{if .PaneLink}}<a href="{{.PaneLink}}" class="dim">lane {{.Row.Pane}}</a>{{else}}<span class="dim">lane {{.Row.Pane}}</span>{{end}}{{if .Row.Agent}} <span class="dim">({{.Row.Agent}})</span>{{end}}{{end}}</p>
</header>
<main>
<dl class="facts">
<dt>deps</dt><dd>{{.Row.DepsDone}}/{{.Row.DepsTotal}}{{if .Row.WaitsOn}} &middot; waits on {{join .Row.WaitsOn " "}}{{end}}</dd>
{{- if .Row.Landed}}
<dt>landed</dt><dd>{{.Row.Landed}}</dd>
{{- end}}
{{- if .Row.Link}}
<dt>link</dt><dd><a href="{{.Row.Link}}">{{.Row.Link}}</a></dd>
{{- end}}
{{- if .Row.Note}}
<dt>note</dt><dd>{{.Row.Note}}</dd>
{{- end}}
{{- if .Lane}}
<dt>lane</dt><dd>{{.Lane.Status}}{{if .Lane.Branch}} &middot; {{.Lane.Branch}}{{end}}{{if .Lane.Ahead}} &middot; ahead {{.Lane.Ahead}}{{end}}{{if .Lane.Dirty}} &middot; {{.Lane.Dirty}} dirty{{end}}</dd>
{{- end}}
{{- if .Paths}}
<dt>paths</dt><dd>{{join .Paths " "}}</dd>
{{- end}}
{{- if .Accept}}
<dt>accept</dt><dd><code>{{.Accept}}</code></dd>
{{- end}}
</dl>
{{- if .Row.Goal}}
<p class="goal">{{.Row.Goal}}</p>
{{- end}}

{{- if .History}}
<h2>History</h2>
<table class="wide">
<thead><tr><th>when</th><th>from</th><th>to</th><th>note</th></tr></thead>
<tbody>
{{- range .History}}
<tr><td class="dim">{{at .At}}</td><td class="dim">{{.From}}</td><td>{{.To}}</td><td class="dim">{{.Note}}</td></tr>
{{- end}}
</tbody>
</table>
{{- end}}

{{- range .Files}}
<div class="file">
<h3>{{.Label}}{{if .Size}} <span class="path">{{.Size}}</span>{{end}}{{if .Err}} <span class="missing">{{.Err}}</span>{{end}}</h3>
{{- if .Content}}
<div class="md">{{.Content}}</div>
{{- end}}
</div>
{{- end}}
{{- if not .Files}}
<p class="empty">This unit kept no file: no brief, no report, none attached.</p>
{{- end}}
</main>
{{end}}

{{define "tree-node"}}
<li id="u-{{.ID}}">
{{- if .Loop}}{{template "tree-loop" .}}{{else}}{{template "tree-unit" .}}{{end}}
{{- if .Children}}
<ul>
{{- range .Children}}{{template "tree-node" .}}{{end}}
</ul>
{{- end}}
</li>
{{end}}

{{define "tree-unit"}}
<a class="trow" href="{{.Href}}">
<span class="ident">{{.Label}}</span>
<span class="join">{{if gt .Join 1}}&and;{{.Join}}{{end}}</span>
<span class="lane">{{.Unit.Minion}}{{if .Unit.Pane}} {{.Unit.Pane}}{{end}}</span>
<span class="goal">{{.Goal}}</span>
<span class="state" style="color:{{.Colour}}">{{.Hint}}</span>
</a>
{{end}}

{{define "tree-loop"}}
<div class="trow loop">
<span class="ident">{{.Label}}</span>
<span class="join"></span>
<span class="lane"></span>
<span class="goal">loop</span>
<span class="state"></span>
</div>
{{end}}

{{define "missing"}}
<header><h1>not found</h1></header>
<main><p class="meta">No plan answers <code>{{.Path}}</code>.</p><p><a href="/plan/">The fleet</a></p></main>
{{end}}
`
