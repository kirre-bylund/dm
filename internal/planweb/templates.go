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

const planTemplates = `{{define "fleet"}}
<div id="live"{{if .Live}} data-live="1"{{end}}>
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
<div id="live"{{if .Live}} data-live="1"{{end}}>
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
<div id="live">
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
</div>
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
<div id="live">
<header><h1>not found</h1></header>
<main><p class="meta">No plan answers <code>{{.Path}}</code>.</p><p><a href="/plan/">The fleet</a></p></main>
</div>
{{end}}
`
