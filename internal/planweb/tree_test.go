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
		{ID: "join", Status: "waiting", Minion: "w2", Inputs: []string{"dig", "build"}, WaitsOn: []string{"fill"}, Goal: "Join both."},
	}}
}

// TestTreeNestsUnderTheWorkItUnblocks proves the shape the terminal draws: a
// unit hangs under its deepest dependency, so a chain is a nest of one child per
// level and a second root starts a second branch.
func TestTreeNestsUnderTheWorkItUnblocks(t *testing.T) {
	t.Parallel()
	roots, note := treeOf(treeFixture(), routeKey{Project: "dm", Encounter: "demo"})
	if note != "5 units · 4 deps" {
		t.Fatalf("note is %q", note)
	}
	if len(roots) != 2 {
		t.Fatalf("%d roots, want 2", len(roots))
	}

	// dig is a root; fill hangs under it, and build under fill.
	dig := roots[0]
	if dig.Label != "dig" {
		t.Fatalf("first root is %q", dig.Label)
	}
	if len(dig.Children) == 0 || dig.Children[0].Label != "fill" {
		t.Fatalf("dig's children are %v, want fill first", labels(dig.Children))
	}
	fill := dig.Children[0]
	if len(fill.Children) != 1 || fill.Children[0].Label != "build" {
		t.Fatalf("fill's children are %v, want build", labels(fill.Children))
	}
	// join waits on dig and build: it hangs under the deeper one and carries the
	// marker, because the nesting alone cannot say it waits on two.
	build := fill.Children[0]
	if len(build.Children) != 1 || build.Children[0].Label != "join" {
		t.Fatalf("build's children are %v, want join", labels(build.Children))
	}
	if got := build.Children[0].Join; got != 2 {
		t.Fatalf("join carries %d inputs, want 2", got)
	}
	if fill.Join != 1 || build.Join != 1 {
		t.Fatalf("a single dep got a join marker: fill %d, build %d", fill.Join, build.Join)
	}
	// Every unit row keeps its colour and its link to the unit page.
	if fill.Href != "/plan/dm/demo/fill/" || fill.Colour == "" || fill.Hint != "needs you" {
		t.Fatalf("fill row is %+v", fill)
	}
	// The other root is untouched by the chain.
	if roots[1].Label != "side" {
		t.Fatalf("second root is %q", roots[1].Label)
	}
	// The right column says what the status word hides: a unit that only waits
	// names the unit, a unit that wants a person says so.
	join := build.Children[0]
	if join.Hint != "waits fill" {
		t.Fatalf("a waiting unit's hint is %q, want %q", join.Hint, "waits fill")
	}
	if dig.Hint != "done" || fill.Hint != "needs you" {
		t.Fatalf("hints are %q and %q", dig.Hint, fill.Hint)
	}
}

// labels is a row list's ids, for a failure message.
func labels(rows []treeNode) []string {
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.Label)
	}
	return out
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
	if !strings.Contains(page, `<ul class="tree">`) || !strings.Contains(page, `<li id="u-first">`) {
		t.Fatal("the tree drew no nested rows")
	}

	_, sections := get(t, h, "/plan/alpha/alpha-run/?view=sections")
	if strings.Contains(sections, `class="tree"`) {
		t.Fatal("the sections view drew the tree")
	}
	if !strings.Contains(sections, "<table") {
		t.Fatal("the sections view drew no table")
	}
}

// TestARowIsAPlace proves a row has an address and the unit page hands it back:
// opening the encounter at #u-<id> lands on that line, and coming back from the
// unit returns there instead of to the top of a sixty row plan.
func TestARowIsAPlace(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	h := f.server(t)

	// A fragment never reaches a server, so the tree is asked for its path and
	// the page is asked whether it points at the row: #u-first is the browser's
	// business, and the anchor is what makes it work.
	_, tree := get(t, h, "/plan/alpha/alpha-run/")
	if !strings.Contains(tree, `<li id="u-first">`) {
		t.Fatal("the tree row has no anchor")
	}
	_, unit := get(t, h, "/plan/alpha/alpha-run/first/")
	if !strings.Contains(unit, `href="/plan/alpha/alpha-run/#u-first"`) {
		t.Fatal("the unit page does not hand the row back")
	}
	_, sections := get(t, h, "/plan/alpha/alpha-run/?view=sections")
	if !strings.Contains(sections, `<tr id="u-first">`) {
		t.Fatal("the same row has a different address in the sections view")
	}
}
