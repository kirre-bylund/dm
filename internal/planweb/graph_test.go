package planweb

import (
	"fmt"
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

// TestGraphRowsFollowDeps proves the layout is the dependency order read
// downwards: a unit sits one wave below the last unit it waits on, so the shape
// is taller than it is wide and the page scrolls the way the work went.
func TestGraphRowsFollowDeps(t *testing.T) {
	t.Parallel()
	g := graphOf(graphFixture(), routeKey{Project: "dm", Encounter: "demo"})

	if got, want := nodeAt(t, g, "first").Y, roomyPad; got != want {
		t.Fatalf("first sits at y %d, want the first wave %d", got, want)
	}
	second := nodeAt(t, g, "second").Y
	review := nodeAt(t, g, "review").Y
	if second != roomyPad+roomyNodeH+roomyGapY {
		t.Fatalf("second sits at y %d, want the second wave", second)
	}
	if review != roomyPad+2*(roomyNodeH+roomyGapY) {
		t.Fatalf("review sits at y %d, want the third wave: it waits on two units", review)
	}
	if g.Height <= review+roomyNodeH {
		t.Fatalf("the canvas is %d tall and cuts the last wave at %d", g.Height, review+roomyNodeH)
	}
	if len(g.Waves) != 3 {
		t.Fatalf("%d waves drawn, want 3", len(g.Waves))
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

// TestDenseAboveTheThreshold proves a large plan is drawn at its own size and the
// page scrolls it: a 60 unit plan across twelve waves is 3390 units wide, and
// fitting that to a window turns 13px text into 5px.
func TestDenseAboveTheThreshold(t *testing.T) {
	t.Parallel()
	small := graphOf(graphFixture(), routeKey{Project: "dm", Encounter: "demo"})
	if small.Dense {
		t.Fatal("a four unit plan was drawn dense")
	}
	if got := string(small.SVG()); strings.Contains(got, `style="width:`) {
		t.Fatalf("a roomy drawing pinned its width:\n%.120s", got)
	}

	// Twelve waves of five, each unit waiting on the one above it: the shape a
	// large plan actually has.
	var units []plan.UnitRow
	for c := 0; c < 12; c++ {
		for r := 0; r < 5; r++ {
			u := plan.UnitRow{ID: fmt.Sprintf("w%02d-r%d", c, r), Status: "done", Minion: "w1"}
			if c > 0 {
				u.Inputs = []string{fmt.Sprintf("w%02d-r%d", c-1, r)}
			}
			units = append(units, u)
		}
	}
	big := graphOf(plan.Snapshot{Units: units}, routeKey{Project: "dm", Encounter: "big"})
	if !big.Dense {
		t.Fatalf("%d units were drawn roomy", len(units))
	}
	if big.nw != denseNodeW {
		t.Fatalf("a dense drawing uses %d wide nodes, want %d", big.nw, denseNodeW)
	}
	// The point of the rotation, at the size where it matters: twelve waves of
	// five is taller than it is wide, so the page scrolls the way the work went.
	// The old sideways drawing of the same plan was 3390 wide and 410 tall.
	if big.Height <= big.Width {
		t.Fatalf("a 12 wave, 5 wide plan drew %dx%d: it must be taller than it is wide", big.Width, big.Height)
	}
	svg := string(big.SVG())
	if strings.Contains(svg, `style="width:`) {
		t.Fatalf("a %d wide drawing was pinned, but it fits a page", big.Width)
	}

	// A wave wider than a page keeps its own size and scrolls: shrinking it would
	// take the text with it.
	var wide []plan.UnitRow
	for i := 0; i < 40; i++ {
		wide = append(wide, plan.UnitRow{ID: fmt.Sprintf("u%02d", i), Status: "done", Minion: "w1"})
	}
	fan := graphOf(plan.Snapshot{Units: wide}, routeKey{Project: "dm", Encounter: "fan"})
	if !fan.Scroll {
		t.Fatalf("a %d wide drawing was not pinned", fan.Width)
	}
	if !strings.Contains(string(fan.SVG()), `style="width:`) {
		t.Fatal("a drawing wider than a page does not pin its width, so the page would scale it down")
	}
	if runs := strings.Count(string(fan.SVG()), "<text "); runs != 2*len(wide) {
		t.Fatalf("%d text runs for %d units: a dense node draws a status and an id, and no lane", runs, len(wide))
	}
}

// TestColumnStacksTheWorkThatWantsAPerson proves the row order inside a column:
// a blocked unit sits above a settled one, so the top of every wave is the work
// that needs a reader.
func TestColumnStacksTheWorkThatWantsAPerson(t *testing.T) {
	t.Parallel()
	snap := plan.Snapshot{Units: []plan.UnitRow{
		{ID: "settled-first", Status: "done", Minion: "w1"},
		{ID: "wants-you", Status: "blocked", Minion: "w1"},
		{ID: "in-flight", Status: "working", Minion: "w1"},
	}}
	g := graphOf(snap, routeKey{Project: "dm", Encounter: "demo"})
	blocked, working, done := nodeAt(t, g, "wants-you"), nodeAt(t, g, "in-flight"), nodeAt(t, g, "settled-first")
	if !(blocked.X < working.X && working.X < done.X) {
		t.Fatalf("places are %d, %d, %d: blocked, working and done must stand in that order",
			blocked.X, working.X, done.X)
	}
}
