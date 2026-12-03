package planweb

import (
	"html/template"
	"strings"
	"testing"

	"dm/internal/plan"
)

// graphFixture is one plan's shape: a chain, a fan-in, and a dep that lives in
// another plan and has no node here.
func graphFixture() plan.Snapshot {
	return plan.Snapshot{Units: []plan.UnitRow{
		{ID: "first", Status: "done", Minion: "w1", Pane: "w4p1", Goal: "Draw the fleet."},
		{ID: "second", Status: "working", Minion: "w1", Inputs: []string{"first"}, Goal: "Draw the unit."},
		{ID: "review", Status: "planned", Minion: "r1", Inputs: []string{"first", "second"}, Goal: "Read it."},
		{ID: "outside", Status: "blocked", Minion: "w1", Inputs: []string{"kit#dep"}, Goal: "Wait on kit."},
	}}
}

func nodeAt(t *testing.T, g graphLayout, id string) graphNode {
	t.Helper()
	for _, n := range g.Nodes {
		if n.ID == id {
			return n
		}
	}
	t.Fatalf("no node %q", id)
	return graphNode{}
}

// TestGraphColumnsFollowDeps proves the layout is the dependency order: a unit
// sits one column right of the last unit it waits on, so the shape reads left to
// right and a reader can see how deep the work goes.
func TestGraphColumnsFollowDeps(t *testing.T) {
	t.Parallel()
	g := graphOf(graphFixture(), routeKey{Project: "dm", Encounter: "demo"})

	if got, want := nodeAt(t, g, "first").X, graphPad; got != want {
		t.Fatalf("first sits at x %d, want the first column %d", got, want)
	}
	second := nodeAt(t, g, "second").X
	review := nodeAt(t, g, "review").X
	if second != graphPad+nodeW+colGap {
		t.Fatalf("second sits at x %d, want the second column", second)
	}
	if review != graphPad+2*(nodeW+colGap) {
		t.Fatalf("review sits at x %d, want the third column: it waits on two units", review)
	}
	if g.Width <= review+nodeW {
		t.Fatalf("the canvas is %d wide and cuts the last column at %d", g.Width, review+nodeW)
	}
}

// TestGraphDrawsOneEdgePerDep proves every local dep is an edge, and a dep in
// another plan is named instead of drawn: the canvas has no node to point at.
func TestGraphDrawsOneEdgePerDep(t *testing.T) {
	t.Parallel()
	g := graphOf(graphFixture(), routeKey{Project: "dm", Encounter: "demo"})

	var drawn, foreign int
	for _, e := range g.Edges {
		if e.Foreign {
			foreign++
			continue
		}
		drawn++
	}
	if drawn != 3 {
		t.Fatalf("%d edges drawn, want 3", drawn)
	}
	if foreign != 1 {
		t.Fatalf("%d foreign edges, want 1", foreign)
	}
	if len(g.Foreign) != 1 || g.Foreign[0] != "kit#dep" {
		t.Fatalf("the foreign dep is %v, want [kit#dep]", g.Foreign)
	}
}

// TestGraphSVGIsSafeToServeUnescaped proves the one place the page trusts markup
// escapes what it draws, so a goal or an id cannot carry script into the SVG.
func TestGraphSVGIsSafeToServeUnescaped(t *testing.T) {
	t.Parallel()
	snap := plan.Snapshot{Units: []plan.UnitRow{
		{ID: "a", Status: "done", Minion: "w1", Goal: `do <script>alert(1)</script> now`},
	}}
	svg := string(graphOf(snap, routeKey{Project: "dm", Encounter: "demo"}).SVG())
	if strings.Contains(svg, "<script") {
		t.Fatalf("a goal reached the SVG as markup:\n%s", svg)
	}
	if !strings.Contains(svg, "&lt;script&gt;") {
		t.Fatalf("the goal lost its escaping:\n%s", svg)
	}
	if !strings.Contains(svg, `href="/plan/dm/demo/a/"`) {
		t.Fatalf("the node does not link its unit page:\n%s", svg)
	}
}

// TestGraphSVGIsOneDocument proves the drawing is a single SVG the page inserts,
// not a fragment the template has to finish.
func TestGraphSVGIsOneDocument(t *testing.T) {
	t.Parallel()
	svg := graphOf(graphFixture(), routeKey{Project: "dm", Encounter: "demo"}).SVG()
	if svg == template.HTML("") {
		t.Fatal("an empty drawing")
	}
	if !strings.HasPrefix(string(svg), `<svg viewBox="0 0 `) || !strings.HasSuffix(string(svg), `</svg>`) {
		t.Fatalf("the drawing is not one svg:\n%.120s", svg)
	}
}

// TestEncounterPageDrawsTheGraph proves the view is a link, not a separate
// route: the same page answers the graph, and the table answers the list.
func TestEncounterPageDrawsTheGraph(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	h := f.server(t)

	_, list := get(t, h, "/plan/alpha/alpha-run/")
	if strings.Contains(list, "<svg") {
		t.Fatal("the list view drew the graph")
	}
	if !strings.Contains(list, `?view=graph`) {
		t.Fatal("the list view offers no way to see the graph")
	}

	_, graph := get(t, h, "/plan/alpha/alpha-run/?view=graph")
	if !strings.Contains(graph, "<svg") {
		t.Fatal("the graph view drew no graph")
	}
	if !strings.Contains(graph, `href="/plan/alpha/alpha-run/first/"`) {
		t.Fatal("a node does not link its unit page")
	}
	if !strings.Contains(graph, "first") || !strings.Contains(graph, "second") {
		t.Fatal("the graph misses a unit")
	}
}
