package planview

import (
	"errors"
	"fmt"
	"html/template"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"dm/internal/plan"
	"dm/internal/prose"
	"dm/internal/theme"
)

// ExportOptions is one encounter as a page: the plan, the run, and the files the
// run left behind. A finished encounter has no live agent, so Agents is
// optional, and a unit's pane is then read from the state's own hint.
type ExportOptions struct {
	PlanPath  string
	StatePath string
	Agents    map[string]plan.Agent
	Out       io.Writer
}

// exportFileLimit is how much of one attached file the page carries. A report is
// prose; a log can be anything, and a page that embeds a gigabyte is a page
// nobody opens.
const exportFileLimit = 256 << 10

// Export writes one self contained page for the encounter the options name.
//
// The page asks for nothing: no stylesheet, no font, no script. A reader opens
// it from a laptop on a plane, and a report an agent wrote reaches the page as
// prose, never as code.
func Export(o ExportOptions) error {
	if o.Out == nil {
		return errors.New("export: nothing to write to")
	}
	planPath := o.PlanPath
	if planPath == "" {
		planPath = plan.DefaultPlan()
	}
	p, findings, err := plan.LoadPlan(planPath)
	if err != nil {
		return err
	}
	if len(findings) > 0 {
		return fmt.Errorf("%s: %s", planPath, findings[0].String())
	}
	statePath := o.StatePath
	if statePath == "" {
		statePath = plan.StatePath(planPath)
	}
	st, err := plan.LoadState(statePath)
	if err != nil {
		return err
	}
	return exportTemplate.Execute(o.Out, newExportPage(p, st, planPath, statePath, o.Agents))
}

// exportPage is the whole page as plain data. It is assembled from the same
// Snapshot the terminal draws, so the two readers cannot disagree about a unit.
type exportPage struct {
	Encounter string
	Repo      string
	Project   string
	Base      string
	PlanPath  string
	PlanHash  string
	StateAge  string
	Written   string
	Drift     bool
	Counts    []exportChip
	Sections  []exportSection
	Minions   []plan.MinionRow
	Loops     []plan.LoopRow
}

// exportChip is one status and how many units carry it.
type exportChip struct {
	Label  string
	Status string
	Count  int
	Colour string
}

// exportSection is one status band, in the order plan.Sections keeps.
type exportSection struct {
	Label  string
	Status string
	Colour string
	Units  []exportUnit
	Count  int
}

// exportUnit is one unit with everything the record holds about it.
type exportUnit struct {
	Row     plan.UnitRow
	Accept  string
	Paths   []string
	Colour  string
	Open    bool
	History []plan.Change
	Files   []exportFile
}

// exportFile is one file a unit keeps. Content is set only for a file the page
// renders; a missing file or a binary one still lists.
type exportFile struct {
	Label   string
	Path    string
	Size    string
	Err     string
	Content template.HTML
}

func newExportPage(p plan.Plan, st plan.State, planPath, statePath string, agents map[string]plan.Agent) exportPage {
	snap := plan.BuildSnapshot(p, planPath, st, agents)
	hash, _ := plan.PlanHash(planPath)
	page := exportPage{
		Encounter: snap.Encounter,
		Repo:      p.Repo,
		Project:   p.Project,
		Base:      p.Base,
		PlanPath:  planPath,
		PlanHash:  shortHash(hash),
		StateAge:  snap.StateAge,
		Written:   plan.Now(),
		Drift:     snap.PlanDrift,
		Minions:   snap.Minions,
		Loops:     snap.Loops,
	}
	if page.Encounter == "" {
		page.Encounter = filepath.Base(planPath)
	}

	for _, s := range plan.Sections {
		if n := snap.Counts[s.Status]; n > 0 {
			page.Counts = append(page.Counts, exportChip{
				Label: s.Label, Status: s.Status, Count: n, Colour: statusColour(s.Status),
			})
		}
	}

	declared := map[string]plan.Unit{}
	for _, u := range p.Units {
		declared[u.ID] = u
	}
	byStatus := map[string][]plan.UnitRow{}
	for _, r := range snap.Units {
		byStatus[r.Status] = append(byStatus[r.Status], r)
	}
	for _, s := range plan.Sections {
		rows := byStatus[s.Status]
		if len(rows) == 0 {
			continue
		}
		section := exportSection{Label: s.Label, Status: s.Status, Colour: statusColour(s.Status), Count: len(rows)}
		for _, r := range rows {
			section.Units = append(section.Units, newExportUnit(st, statePath, declared[r.ID], r))
		}
		page.Sections = append(page.Sections, section)
	}
	return page
}

// newExportUnit folds one snapshot row and the files its record keeps into one
// page block. A unit that needs a person opens; the settled ones stay folded.
func newExportUnit(st plan.State, statePath string, decl plan.Unit, r plan.UnitRow) exportUnit {
	u := exportUnit{
		Row:    r,
		Accept: decl.Accept,
		Paths:  decl.Paths,
		Colour: statusColour(r.Status),
	}
	// A settled unit with nothing to read stays folded; everything else opens.
	// The page is a record, so its default is to show the work.
	settled := r.Status == "done" || r.Status == "canceled"

	if us, ok := st.Units[r.ID]; ok {
		u.History = us.History
	}
	for _, a := range unitArtifacts(st, statePath, r.ID) {
		f := exportFile{Label: a.Label, Path: a.Path, Err: a.Err}
		if a.Err == "" {
			f.Size = exportSize(a.Size)
			if isMarkdown(a.Path) {
				f.Content = template.HTML(exportProse(a.Path, a.Size))
			}
		}
		u.Files = append(u.Files, f)
	}
	// A missing file is listed but is not something to read, so it does not
	// open a settled unit on its own.
	readable := false
	for _, f := range u.Files {
		if f.Err == "" {
			readable = true
			break
		}
	}
	u.Open = !settled || readable
	return u
}

// exportProse renders one markdown file for the page. A file past the limit is
// named and not carried, because the page has no way to stream it.
func exportProse(path string, size int64) string {
	if size > exportFileLimit {
		return ""
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return prose.HTML(string(data))
}

// statusColour is the colour the terminal gives this status, as a stylesheet
// hex. The page and the frame therefore read the same palette entry.
func statusColour(status string) string {
	if s, ok := statusStyles[status]; ok && (s.fg != (theme.RGB{})) {
		return s.fg.Hex()
	}
	return "#8a8a8a"
}

// shortHash keeps the plan hash comparable at a glance: two pages from the same
// run carry the same eight characters.
func shortHash(hash string) string {
	if len(hash) > 12 {
		return hash[:12]
	}
	return hash
}

// exportSize is a file's size as a reader reads it.
func exportSize(n int64) string {
	switch {
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 1024*1024:
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	default:
		return fmt.Sprintf("%.1f MB", float64(n)/(1024*1024))
	}
}

// exportTime shortens an RFC3339 stamp to the minute, so a history row stays one
// line. An unreadable stamp is printed as it came.
func exportTime(stamp string) string {
	t, err := time.Parse(time.RFC3339, stamp)
	if err != nil {
		return stamp
	}
	return t.Local().Format("2006-01-02 15:04")
}

var exportTemplate = template.Must(template.New("export").Funcs(template.FuncMap{
	"at":   exportTime,
	"join": strings.Join,
}).Parse(exportHTML))

// exportHTML is the page. Every value goes through the template, so a unit id, a
// goal or a report cannot carry markup into the document; only the rendered
// prose is trusted, and prose.HTML is what makes it safe.
const exportHTML = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.Encounter}} - dm plan export</title>
<style>
:root { --ink: #d6d6d6; --dim: #8a8a8a; --rule: #333; --ground: #131313; --panel: #1b1b1b; }
* { box-sizing: border-box; }
html { background: var(--ground); }
body {
  margin: 0 auto; padding: 24px 20px 64px; max-width: 76rem;
  color: var(--ink); background: var(--ground);
  font: 400 14px/1.55 ui-monospace, "Fira Mono", "SFMono-Regular", Menlo, Consolas, monospace;
}
a { color: #7aa2f7; }
code { font: inherit; }
h1 { margin: 0 0 6px; font-size: 20px; letter-spacing: 0.02em; }
h2 { margin: 32px 0 8px; font-size: 13px; text-transform: uppercase; letter-spacing: 0.12em; color: var(--dim); font-weight: 700; }
h2::before { content: "[ "; } h2::after { content: " ]"; }
p { margin: 6px 0; }
.meta { color: var(--dim); }
.drift { color: #f0c674; }
.counts { display: flex; flex-wrap: wrap; gap: 6px 14px; margin: 12px 0 0; }
.chip { border: 1px solid var(--rule); padding: 1px 7px; font-weight: 700; }
.chip span.n { color: var(--dim); font-weight: 400; }
nav.contents ol { margin: 4px 0; padding-left: 1.6em; columns: 2; column-gap: 32px; }
nav.contents li { break-inside: avoid; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
details { border: 1px solid var(--rule); background: var(--panel); margin: 0 0 8px; }
details[open] { border-color: #3d3d3d; }
summary { cursor: pointer; padding: 7px 10px; list-style: none; display: flex; gap: 10px; align-items: baseline; }
summary::-webkit-details-marker { display: none; }
summary .id { font-weight: 700; }
summary .who { color: var(--dim); margin-left: auto; }
.status { text-transform: uppercase; font-weight: 700; font-size: 12px; letter-spacing: 0.06em; }
.body { padding: 4px 12px 14px; border-top: 1px solid var(--rule); }
dl.facts { display: grid; grid-template-columns: max-content 1fr; gap: 2px 14px; margin: 10px 0; }
dl.facts dt { color: var(--dim); }
dl.facts dd { margin: 0; overflow-wrap: anywhere; }
.goal { white-space: pre-wrap; margin: 8px 0; }
.accept { color: var(--dim); }
.accept code { color: var(--ink); }
table { border-collapse: collapse; width: 100%; margin: 10px 0; }
th, td { text-align: left; padding: 3px 8px; border-bottom: 1px solid var(--rule); vertical-align: top; }
th { color: var(--dim); font-weight: 400; text-transform: uppercase; font-size: 11px; letter-spacing: 0.08em; }
.file { border-top: 1px solid var(--rule); margin-top: 12px; padding-top: 8px; }
.file h3 { margin: 0 0 6px; font-size: 12px; color: var(--dim); font-weight: 400; }
.file h3 .path { color: #5f5f5f; margin-left: 8px; }
.missing { color: #e06c75; }
.md h1, .md h2, .md h3, .md h4 { margin: 14px 0 6px; text-transform: none; letter-spacing: 0; color: var(--ink); font-size: 15px; }
.md h2::before, .md h2::after { content: ""; }
.md pre { background: #0d0d0d; border: 1px solid var(--rule); padding: 8px 10px; overflow-x: auto; }
.md code { background: #0d0d0d; padding: 1px 4px; }
.md pre code { background: none; padding: 0; }
.md blockquote { margin: 8px 0; padding-left: 10px; border-left: 2px solid var(--rule); color: var(--dim); }
.md table { width: auto; }
.md td, .md th { border: 1px solid var(--rule); }
footer { margin-top: 48px; color: var(--dim); border-top: 1px solid var(--rule); padding-top: 10px; }
@media (max-width: 640px) { nav.contents ol { columns: 1; } dl.facts { grid-template-columns: 1fr; } }
</style>
</head>
<body>
<header>
<h1>{{.Encounter}}</h1>
<p class="meta">{{if .Repo}}{{.Repo}}{{else}}no repo named{{end}}{{if .Project}} &middot; project {{.Project}}{{end}}{{if .Base}} &middot; base {{.Base}}{{end}}</p>
<p class="meta">plan <code>{{.PlanPath}}</code>{{if .PlanHash}} &middot; hash {{.PlanHash}}{{end}} &middot; state {{.StateAge}}{{if .Drift}} <span class="drift">&middot; the plan was edited after dispatch</span>{{end}}</p>
<nav class="counts">
{{- range .Counts}}
<span class="chip" style="color:{{.Colour}}">{{.Label}} <span class="n">{{.Count}}</span></span>
{{- end}}
</nav>
</header>

{{if .Sections}}
<nav class="contents">
<h2>Contents</h2>
<ol>
{{- range .Sections}}{{range .Units}}
<li><a href="#unit-{{.Row.ID}}">{{.Row.ID}}</a></li>
{{- end}}{{end}}
</ol>
</nav>
{{end}}

<main>
{{- range .Sections}}
<section>
<h2>{{.Label}} ({{.Count}})</h2>
{{- range .Units}}
<details{{if .Open}} open{{end}} id="unit-{{.Row.ID}}">
<summary>
<span class="status" style="color:{{.Colour}}">{{.Row.Status}}</span>
<span class="id">{{.Row.ID}}</span>
<span class="who">{{.Row.Minion}}{{if .Row.Role}} &middot; {{.Row.Role}}{{end}}</span>
</summary>
<div class="body">
<dl class="facts">
<dt>deps</dt><dd>{{.Row.DepsDone}}/{{.Row.DepsTotal}}{{if .Row.WaitsOn}} &middot; waits on {{join .Row.WaitsOn " "}}{{end}}</dd>
{{- if .Row.Pane}}
<dt>pane</dt><dd>{{.Row.Pane}}{{if .Row.Agent}} ({{.Row.Agent}}){{end}}</dd>
{{- end}}
{{- if .Row.Landed}}
<dt>landed</dt><dd>{{.Row.Landed}}</dd>
{{- end}}
{{- if .Row.Link}}
<dt>link</dt><dd><a href="{{.Row.Link}}">{{.Row.Link}}</a></dd>
{{- end}}
{{- if .Row.Note}}
<dt>note</dt><dd>{{.Row.Note}}</dd>
{{- end}}
</dl>
{{- if .Row.Goal}}
<p class="goal">{{.Row.Goal}}</p>
{{- end}}
{{- if .Paths}}
<p class="accept">paths <code>{{join .Paths " "}}</code></p>
{{- end}}
{{- if .Accept}}
<p class="accept">accept <code>{{.Accept}}</code></p>
{{- end}}

{{- if .History}}
<table>
<thead><tr><th>when</th><th>from</th><th>to</th><th>note</th></tr></thead>
<tbody>
{{- range .History}}
<tr><td>{{at .At}}</td><td>{{.From}}</td><td>{{.To}}</td><td>{{.Note}}</td></tr>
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
</div>
</details>
{{- end}}
</section>
{{- end}}

{{- if .Loops}}
<section>
<h2>Loops</h2>
<table>
<thead><tr><th>loop</th><th>round</th><th>state</th><th>reviewer</th><th>fixer</th><th>units</th></tr></thead>
<tbody>
{{- range .Loops}}
<tr>
<td>{{.ID}}</td>
<td>{{.Round}}/{{.Rounds}}</td>
<td>{{.State}}</td>
<td>{{.Reviewer}}</td>
<td>{{.Fixer}}</td>
<td>{{join .Units " "}}</td>
</tr>
{{- end}}
</tbody>
</table>
</section>
{{- end}}

{{- if .Minions}}
<section>
<h2>Minions</h2>
<table>
<thead><tr><th>id</th><th>role</th><th>status</th><th>worktree</th><th>branch</th><th>head</th><th>ahead</th><th>dirty</th></tr></thead>
<tbody>
{{- range .Minions}}
<tr>
<td>{{.ID}}</td>
<td>{{.Role}}</td>
<td>{{.Status}}</td>
<td>{{.Worktree}}</td>
<td>{{.Branch}}</td>
<td>{{.Subject}}</td>
<td>{{if .Ahead}}+{{.Ahead}}{{end}}</td>
<td>{{if .Dirty}}{{.Dirty}}{{end}}</td>
</tr>
{{- end}}
</tbody>
</table>
</section>
{{- end}}
</main>

<footer>
Written {{at .Written}} by <code>dm plan export</code>. The record it renders is
the plan, the state, the briefs and the reports.
</footer>
</body>
</html>
`
