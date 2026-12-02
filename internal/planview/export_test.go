package planview

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"dm/internal/plan"
)

const exportPlan = `encounter: demo
repo: /tmp/demo
base: main
minions:
  - {id: w1, role: worker, worktree: w1}
units:
  - id: alpha
    minion: w1
    paths: [a/**]
    goal: Do the first thing.
    accept: go test ./a
  - id: beta
    minion: w1
    deps: [alpha]
    paths: [b/**]
    goal: Do the second thing, which is <b>longer</b>.
    accept: go test ./b
`

// exportFixture writes one finished encounter: a plan, a run with a done unit
// and a blocked one, a brief, a report, and an attached note.
func exportFixture(t *testing.T) (planPath, statePath string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), ".dungeon")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	planPath = filepath.Join(dir, "plan.yaml")
	if err := os.WriteFile(planPath, []byte(exportPlan), 0o644); err != nil {
		t.Fatal(err)
	}
	p, findings, err := plan.LoadPlan(planPath)
	if err != nil || len(findings) > 0 {
		t.Fatalf("fixture plan: %v %v", err, findings)
	}

	statePath = plan.StatePath(planPath)
	st := plan.State{Units: map[string]plan.UnitState{}, Minions: map[string]plan.MinionState{}}
	if err := st.SetUnit("alpha", "done", "landed as one commit"); err != nil {
		t.Fatal(err)
	}
	if err := st.SetLink("alpha", "https://example.com/pr/7"); err != nil {
		t.Fatal(err)
	}
	st.SetLanded("alpha", "demo/integration", "0f1e2d3")
	if err := st.SetUnit("beta", "blocked", "waiting on a decision about the base branch"); err != nil {
		t.Fatal(err)
	}
	if err := st.SetMinion("w1", "busy", ""); err != nil {
		t.Fatal(err)
	}
	st.SetLane("w1", plan.LaneCut{Path: dir, Branch: "demo/w1", Head: "abc1234", Subject: "one commit", Ahead: 1, Dirty: 2})
	if err := plan.SaveState(statePath, st); err != nil {
		t.Fatal(err)
	}
	if len(p.Units) != 2 {
		t.Fatalf("fixture has %d units, want 2", len(p.Units))
	}

	write := func(name, body string) {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("briefs/alpha.md", "## The unit\n\nChange the **first** thing.\n")
	write("reports/alpha.md", "## What changed\n\n| file | note |\n|---|---|\n| a.go | edited |\n\nbefore <script>alert(1)</script> after\n")
	write("notes/alpha-handoff.md", "- read the report\n- then decide\n")
	write("reports/beta.md", "# Blocked\n\nWaiting on [the base](javascript:alert(1)).\n")

	// An attached file is part of the record, and the export must read the same
	// list the detail overlay does.
	st2, err := plan.LoadState(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := st2.Attach("alpha", filepath.Join(dir, "notes/alpha-handoff.md")); err != nil {
		t.Fatal(err)
	}
	if err := plan.SaveState(statePath, st2); err != nil {
		t.Fatal(err)
	}
	return planPath, statePath
}

func renderExport(t *testing.T, opts ExportOptions) string {
	t.Helper()
	var buf bytes.Buffer
	opts.Out = &buf
	if err := Export(opts); err != nil {
		t.Fatalf("export: %v", err)
	}
	return buf.String()
}

// TestExportHoldsTheRecord proves the page carries what the table cannot: the
// goal, the note, the landed ref, the link, the history and the files a unit
// keeps, rendered as prose.
func TestExportHoldsTheRecord(t *testing.T) {
	t.Parallel()
	planPath, statePath := exportFixture(t)
	page := renderExport(t, ExportOptions{PlanPath: planPath, StatePath: statePath})

	for _, want := range []string{
		"demo",
		`<title>demo - dm plan export</title>`,
		"hash ",
		"Do the first thing.",
		"go test ./a",
		"landed as one commit",
		"https://example.com/pr/7",
		"demo/integration@0f1e2d3",
		"waiting on a decision about the base branch",
		// The report's markdown is rendered, not printed as punctuation.
		"<h2>What changed</h2>",
		"<td>edited</td>",
		"<h2>The unit</h2>",
		"<li>read the report</li>",
		// One band per status, blocked above done.
		"BLOCKED (1)",
		"DONE (1)",
		// The minion table reads its lane facts.
		"demo/w1",
		"one commit",
	} {
		if !strings.Contains(page, want) {
			t.Fatalf("%q missing from the page", want)
		}
	}
	if strings.Index(page, "BLOCKED (1)") > strings.Index(page, "DONE (1)") {
		t.Fatal("blocked must lead done, the way plan.Sections does")
	}
}

// TestExportRefusesCode proves neither an agent's report nor a plan field can
// reach the page as something a browser runs.
func TestExportRefusesCode(t *testing.T) {
	t.Parallel()
	planPath, statePath := exportFixture(t)
	page := renderExport(t, ExportOptions{PlanPath: planPath, StatePath: statePath})

	if strings.Contains(page, "<script") {
		t.Fatal("a report carried a script into the page")
	}
	if strings.Contains(page, "javascript:") {
		t.Fatal("a link carried a scripting target into the page")
	}
	if !strings.Contains(page, "&lt;b&gt;longer&lt;/b&gt;") {
		t.Fatal("a goal with markup was not escaped")
	}
}

// TestExportFoldsOnlyAnEmptySettledUnit proves the page shows the work by
// default: a unit with a brief or a report opens, and only a settled unit with
// nothing to read is folded.
func TestExportFoldsOnlyAnEmptySettledUnit(t *testing.T) {
	t.Parallel()
	planPath, statePath := exportFixture(t)
	page := renderExport(t, ExportOptions{PlanPath: planPath, StatePath: statePath})

	if !strings.Contains(page, `<details open id="unit-beta">`) {
		t.Fatal("a blocked unit must open")
	}
	if !strings.Contains(page, `<details open id="unit-alpha">`) {
		t.Fatal("a done unit with a brief and a report must open: the page is a record")
	}

	// A settled unit whose files are gone has nothing to read, so it folds.
	for _, name := range []string{"briefs/alpha.md", "reports/alpha.md", "notes/alpha-handoff.md"} {
		if err := os.Remove(filepath.Join(filepath.Dir(planPath), name)); err != nil {
			t.Fatal(err)
		}
	}
	page = renderExport(t, ExportOptions{PlanPath: planPath, StatePath: statePath})
	if !strings.Contains(page, `<details id="unit-alpha">`) {
		t.Fatal("a settled unit with nothing to read must fold")
	}
}

// TestExportNamesMissingFiles proves a record that lost a file still lists it,
// so a reader sees the gap instead of a unit with no brief.
func TestExportNamesMissingFiles(t *testing.T) {
	t.Parallel()
	planPath, statePath := exportFixture(t)
	if err := os.Remove(filepath.Join(filepath.Dir(planPath), "reports/beta.md")); err != nil {
		t.Fatal(err)
	}
	page := renderExport(t, ExportOptions{PlanPath: planPath, StatePath: statePath})
	if !strings.Contains(page, `reports/beta.md`) || !strings.Contains(page, "missing") {
		t.Fatal("the missing report is not named on the page")
	}
}

// TestExportRefusesABrokenPlan proves a plan that cannot dispatch has no page:
// half a record is worse than a refusal that names the finding.
func TestExportRefusesABrokenPlan(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	planPath := filepath.Join(dir, "plan.yaml")
	if err := os.WriteFile(planPath, []byte("encounter: demo\nunits:\n  - id: a\n    minion: nope\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	err := Export(ExportOptions{PlanPath: planPath, Out: &buf})
	if err == nil {
		t.Fatal("a plan with findings exported a page")
	}
	if buf.Len() > 0 {
		t.Fatal("a refused export wrote bytes")
	}
}

// TestExportWithoutState proves a plan that never ran still exports: every unit
// is ready or waiting, and the page says so.
func TestExportWithoutState(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	planPath := filepath.Join(dir, "plan.yaml")
	if err := os.WriteFile(planPath, []byte(exportPlan), 0o644); err != nil {
		t.Fatal(err)
	}
	page := renderExport(t, ExportOptions{PlanPath: planPath})
	if !strings.Contains(page, "READY (1)") || !strings.Contains(page, "WAITING (1)") {
		t.Fatal("a plan with no run must still show what is ready and waiting")
	}
}
