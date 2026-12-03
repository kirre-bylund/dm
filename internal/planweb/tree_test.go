package planweb

import (
	"strings"
	"testing"

	"dm/internal/plan"
)

// treeFixture is one plan whose deps make a small forest: two roots, a chain
// under one of them, and a unit that waits on two.
func treeFixture() plan.Snapshot {
	return plan.Snapshot{Units: []plan.UnitRow{
		{ID: "dig", Status: "done", Minion: "w1", Goal: "Dig."},
		{ID: "fill", Status: "blocked", Minion: "w1", Inputs: []string{"dig"}, Goal: "Fill it."},
		{ID: "build", Status: "working", Minion: "w1", Inputs: []string{"fill"}, Goal: "Build."},
		{ID: "side", Status: "planned", Minion: "w2", Goal: "Side work."},
		{ID: "join", Status: "planned", Minion: "w2", Inputs: []string{"dig", "build"}, Goal: "Join both."},
	}}
}

// TestTreeIndentsUnderTheWorkItUnblocks proves the shape the terminal draws: a
// unit sits under its deepest dependency with connectors to its parent, so a
// chain reads as a staggered column and a second root starts a new column.
func TestTreeIndentsUnderTheWorkItUnblocks(t *testing.T) {
	t.Parallel()
	rows, note := treeOf(treeFixture(), routeKey{Project: "dm", Encounter: "demo"})
	if len(rows) != 5 {
		t.Fatalf("%d rows, want 5", len(rows))
	}
	if note != "5 units · 4 deps" {
		t.Fatalf("note is %q", note)
	}

	byID := map[string]treeRow{}
	for _, r := range rows {
		byID[r.Label] = r
	}
	if got := byID["dig"].Prefix; got != "" {
		t.Fatalf("a root is indented by %q", got)
	}
	// fill waits on dig, build waits on fill: each is one connector deeper.
	if !strings.Contains(byID["fill"].Prefix, "└─") && !strings.Contains(byID["fill"].Prefix, "├─") {
		t.Fatalf("fill's prefix %q has no branch", byID["fill"].Prefix)
	}
	if len(strings.ReplaceAll(byID["build"].Prefix, "\u00a0", " ")) <= len(strings.ReplaceAll(byID["fill"].Prefix, "\u00a0", " ")) {
		t.Fatalf("build %q is not deeper than fill %q", byID["build"].Prefix, byID["fill"].Prefix)
	}
	// A unit that waits on two carries the join marker; a unit that waits on one
	// does not, because the connector already says so.
	if byID["join"].Join != 2 {
		t.Fatalf("join carries %d inputs, want 2", byID["join"].Join)
	}
	if byID["build"].Join != 1 {
		t.Fatalf("build carries %d inputs, want 1", byID["build"].Join)
	}
	// Every row keeps its own colour and its link to the unit page.
	if byID["fill"].Href != "/plan/dm/demo/fill/" || byID["fill"].Colour == "" {
		t.Fatalf("fill row is %+v", byID["fill"])
	}
}

// TestTreeDefaultViewOnThePage proves the encounter page opens on the tree, the
// terminal's default mode, and that sections is a link away.
func TestTreeDefaultViewOnThePage(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	h := f.server(t)

	_, page := get(t, h, "/plan/alpha/alpha-run/")
	if !strings.Contains(page, `class="tree"`) {
		t.Fatal("the default view is not the tree")
	}
	if !strings.Contains(page, "?view=sections") {
		t.Fatal("the tree offers no way to the sections")
	}
	if !strings.Contains(page, `class="prefix"`) {
		t.Fatal("the tree drew no connectors")
	}

	_, sections := get(t, h, "/plan/alpha/alpha-run/?view=sections")
	if strings.Contains(sections, `class="tree"`) {
		t.Fatal("the sections view drew the tree")
	}
	if !strings.Contains(sections, "<table") {
		t.Fatal("the sections view drew no table")
	}
}
