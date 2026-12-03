package planweb

// The graph is the plan as arrows, laid out the way it is read: a wave of work
// per row, top to bottom, because a plan moves forward in steps and a page
// scrolls down. A wave holds every unit whose deps are behind it, and an edge
// runs from the unit that must finish down to the one that waits.
//
// That makes the drawing taller than it is wide, which is what a phone wants and
// what the terminal's indented rows already say. Width is the busiest wave, not
// the depth: a sixty unit plan across twelve waves is twelve rows deep and five
// units wide.
//
// Two sizes, because one size does not fit. A small plan is drawn roomy and
// scaled up to the page. A large one is drawn dense, and a drawing wider than a
// page keeps its own size and scrolls rather than shrinking its text away.

import (
	"fmt"
	"html"
	"html/template"
	"sort"
	"strings"

	"dm/internal/plan"
	"dm/internal/planview"
)

const (
	// roomy is a plan with few enough units that every id and lane is worth its
	// space.
	roomyNodeW = 176
	roomyNodeH = 62
	roomyGapX  = 24
	roomyGapY  = 48
	roomyPad   = 18

	// dense is the same drawing with the detail a large plan can afford: an id,
	// a status bar and a border, and no lane.
	denseNodeW = 132
	denseNodeH = 40
	denseGapX  = 16
	denseGapY  = 30
	densePad   = 14

	// denseAbove is how many units make a plan dense. Below it the ids and lanes
	// are worth the space; above it the shape is what a reader sees first.
	denseAbove = 30

	// scaleBelow is how wide a drawing may be before it stops being scaled to
	// the page. Past it the page scrolls, because a 2000 unit wide graph fitted
	// to a window is text nobody can read.
	scaleBelow = 1100
)

// graphNode is one unit's box, placed.
type graphNode struct {
	ID     string
	Label  string
	Status string
	Colour string
	Lane   string
	Goal   string
	X, Y   int
	Href   string
	Dim    bool
}

// graphEdge is one dependency, from the unit that must finish down to the one
// that waits. A cross-plan dep has no node in this graph and no edge.
type graphEdge struct {
	From, To graphNode
	Foreign  bool
}

// graphLayout is the drawn plan: the nodes, the edges, the canvas they need, and
// the measures the drawing was made with.
type graphLayout struct {
	Nodes  []graphNode
	Edges  []graphEdge
	Width  int
	Height int
	// Dense is true for a plan drawn without the lane, at the size a large plan
	// can afford.
	Dense bool
	// Scroll is true when the drawing is wider than a page's worth, so the page
	// keeps its size and scrolls instead of scaling it down.
	Scroll bool
	// Note is the shape in words: units, deps and waves.
	Note string
	// Waves is one row per step, in order: the y of its top edge.
	Waves []int
	// Foreign names the deps that point into another plan, which this graph
	// cannot draw: the top of the canvas is not where they are.
	Foreign []string

	nw, nh int
}

// graphOf lays one snapshot out. Deps decide the rows, the busiest wave decides
// the width, and one barycentre pass moves a unit towards the units above it so
// the edges stay short.
func graphOf(snap plan.Snapshot, key routeKey) graphLayout {
	layout := graphLayout{nw: roomyNodeW, nh: roomyNodeH, Foreign: nil}
	gapX, gapY, pad := roomyGapX, roomyGapY, roomyPad
	if len(snap.Units) > denseAbove {
		layout.Dense = true
		layout.nw, layout.nh = denseNodeW, denseNodeH
		gapX, gapY, pad = denseGapX, denseGapY, densePad
	}

	byID := map[string]plan.UnitRow{}
	for _, u := range snap.Units {
		byID[u.ID] = u
	}

	// Depth is the longest chain of local deps behind a unit. A plan refuses a
	// cycle, so a depth that never settles means a snapshot built by hand: the
	// unit then sits in the first row rather than hanging the page.
	depth := map[string]int{}
	visiting := map[string]bool{}
	var depthOf func(id string) int
	depthOf = func(id string) int {
		if d, ok := depth[id]; ok {
			return d
		}
		if visiting[id] {
			return 0
		}
		u, ok := byID[id]
		if !ok {
			return 0
		}
		visiting[id] = true
		d := 0
		for _, dep := range u.Inputs {
			if _, ok := byID[dep]; !ok {
				continue
			}
			if next := depthOf(dep) + 1; next > d {
				d = next
			}
		}
		delete(visiting, id)
		depth[id] = d
		return d
	}

	waves := map[int][]string{}
	maxDepth := 0
	for _, u := range snap.Units {
		d := depthOf(u.ID)
		waves[d] = append(waves[d], u.ID)
		if d > maxDepth {
			maxDepth = d
		}
	}

	// Inside a wave: the work that wants a person first, then the order the units
	// wait on each other, read as the average place of the units above them.
	rank := map[string]int{}
	for _, u := range snap.Units {
		rank[u.ID] = rankOf(u.Status)
	}
	place := map[string]float64{}
	for d := 0; d <= maxDepth; d++ {
		ids := waves[d]
		places := make([]float64, len(ids))
		for i := range ids {
			places[i] = float64(i)
		}
		if d > 0 {
			for i, id := range ids {
				var sum float64
				var n int
				for _, dep := range byID[id].Inputs {
					if x, ok := place[dep]; ok {
						sum += x
						n++
					}
				}
				if n > 0 {
					places[i] = sum / float64(n)
				}
			}
		}
		// Stable, so two units on one key keep the order the plan declares.
		sort.SliceStable(ids, func(a, b int) bool {
			if rank[ids[a]] != rank[ids[b]] {
				return rank[ids[a]] < rank[ids[b]]
			}
			return places[a] < places[b]
		})
		// Even in a sparse wave, two units never overlap: the barycentre decides
		// the order and the index decides the place.
		for i, id := range ids {
			place[id] = float64(i)
		}
	}

	busiest := 0
	for d := 0; d <= maxDepth; d++ {
		if len(waves[d]) > busiest {
			busiest = len(waves[d])
		}
	}
	layout.Width = pad*2 + busiest*layout.nw
	if busiest > 1 {
		layout.Width += (busiest - 1) * gapX
	}
	layout.Height = pad*2 + (maxDepth+1)*layout.nh + maxDepth*gapY

	for d := 0; d <= maxDepth; d++ {
		ids := waves[d]
		y := pad + d*(layout.nh+gapY)
		layout.Waves = append(layout.Waves, y)
		rowWidth := len(ids)*layout.nw + max(0, len(ids)-1)*gapX
		x := pad + (layout.Width-2*pad-rowWidth)/2
		for _, id := range ids {
			u := byID[id]
			label := plan.Truncate(u.ID, (layout.nw-16)/7)
			node := graphNode{
				ID:     u.ID,
				Label:  label,
				Status: u.Status,
				Colour: planview.StatusColour(u.Status),
				Goal:   strings.Join(strings.Fields(u.Goal), " "),
				X:      x,
				Y:      y,
				Href:   key.String() + "/" + u.ID + "/",
				Dim:    u.Status == "done" || u.Status == "canceled",
			}
			if !layout.Dense {
				node.Lane = laneOf(u)
			}
			layout.Nodes = append(layout.Nodes, node)
			x += layout.nw + gapX
		}
	}

	placed := map[string]graphNode{}
	for _, n := range layout.Nodes {
		placed[n.ID] = n
	}
	seen := map[string]bool{}
	local := 0
	for _, u := range snap.Units {
		for _, dep := range u.Inputs {
			to, ok := placed[u.ID]
			if !ok {
				continue
			}
			from, ok := placed[dep]
			if !ok {
				if !seen[dep] {
					seen[dep] = true
					layout.Foreign = append(layout.Foreign, dep)
				}
				layout.Edges = append(layout.Edges, graphEdge{To: to, Foreign: true})
				continue
			}
			local++
			layout.Edges = append(layout.Edges, graphEdge{From: from, To: to})
		}
	}
	sort.Strings(layout.Foreign)

	layout.Scroll = layout.Width > scaleBelow
	layout.Note = fmt.Sprintf("%s · %s · %s",
		plural(len(snap.Units), "1 unit", fmt.Sprintf("%d units", len(snap.Units))),
		plural(local, "1 dep", fmt.Sprintf("%d deps", local)),
		plural(maxDepth+1, "1 wave", fmt.Sprintf("%d waves", maxDepth+1)))
	return layout
}

// rankOf is the order a wave stacks in: the work that wants a person first.
func rankOf(status string) int {
	switch status {
	case "blocked":
		return 0
	case "failed":
		return 1
	case "working":
		return 2
	case "ready", "waiting", "unproven", "rejected", "planned":
		return 3
	case "done":
		return 4
	default:
		return 5
	}
}

// laneOf is the unit's lane as one short string: the minion, and the pane it is
// in when there is one.
func laneOf(u plan.UnitRow) string {
	if u.Pane == "" {
		return u.Minion
	}
	return u.Minion + " " + u.Pane
}

// SVG draws the layout. Every label is escaped here, and the page inserts the
// result as trusted markup: the only thing that reaches it unescaped is this
// function's own output.
func (g graphLayout) SVG() template.HTML {
	var b strings.Builder
	// A drawing wider than a page keeps its own size and scrolls. A smaller one
	// fills the page, but only so far: scaled to a wide window it becomes a wall
	// of 40px text, which reads worse than the plan it draws.
	style := fmt.Sprintf(` style="max-width:%dpx"`, g.Width*8/5)
	if g.Scroll {
		style = fmt.Sprintf(` style="width:%dpx;max-width:none"`, g.Width)
	}
	fmt.Fprintf(&b, `<svg viewBox="0 0 %d %d" preserveAspectRatio="xMinYMin meet" role="img" aria-label="plan graph"%s>`,
		g.Width, g.Height, style)
	fmt.Fprintf(&b, `<g font-family="ui-monospace, monospace">`)

	// One hairline above each wave after the first: the eye reads the steps
	// without a label on every row.
	for _, y := range g.Waves[1:] {
		fmt.Fprintf(&b, `<line class="wave" x1="0" y1="%d" x2="%d" y2="%d"/>`, y-22, g.Width, y-22)
	}

	statusSize, idSize, idY, statusY := 10, 13, 37, 17
	if g.Dense {
		statusSize, idSize, idY, statusY = 9, 11, 28, 14
	}
	for _, e := range g.Edges {
		if e.Foreign {
			continue
		}
		x1, y1 := e.From.X+g.nw/2, e.From.Y+g.nh
		x2, y2 := e.To.X+g.nw/2, e.To.Y
		dy := (y2 - y1) / 2
		class := "edge"
		if e.From.Dim || e.To.Dim {
			class = "edge dim"
		}
		fmt.Fprintf(&b, `<path class="%s" d="M %d %d C %d %d, %d %d, %d %d"/>`,
			class, x1, y1, x1, y1+dy, x2, y2-dy, x2, y2)
	}
	for _, n := range g.Nodes {
		class := "node"
		if n.Dim {
			class = "node dim"
		}
		fmt.Fprintf(&b, `<a href="%s" class="%s">`, html.EscapeString(n.Href), class)
		fmt.Fprintf(&b, `<title>%s: %s</title>`, html.EscapeString(n.ID), html.EscapeString(n.Goal))
		fmt.Fprintf(&b, `<rect class="box" x="%d" y="%d" width="%d" height="%d" rx="2" stroke="%s"/>`,
			n.X, n.Y, g.nw, g.nh, n.Colour)
		// The bar is the status at a glance: it survives the scale where the word
		// does not, and it is the whole colour story in a dense drawing.
		fmt.Fprintf(&b, `<rect x="%d" y="%d" width="3" height="%d" fill="%s" stroke="none"/>`,
			n.X, n.Y, g.nh, n.Colour)
		fmt.Fprintf(&b, `<text x="%d" y="%d" fill="%s" font-size="%d" letter-spacing="1">%s</text>`,
			n.X+9, n.Y+statusY, n.Colour, statusSize, html.EscapeString(strings.ToUpper(n.Status)))
		fmt.Fprintf(&b, `<text x="%d" y="%d" fill="#e6e6e6" font-size="%d" font-weight="700">%s</text>`,
			n.X+9, n.Y+idY, idSize, html.EscapeString(n.Label))
		if n.Lane != "" {
			// The lane gets its own line: an id and a lane on one line collide at
			// exactly the length where both matter.
			fmt.Fprintf(&b, `<text x="%d" y="%d" fill="#9a9a9a" font-size="11">%s</text>`,
				n.X+9, n.Y+52, html.EscapeString(n.Lane))
		}
		fmt.Fprintf(&b, `</a>`)
	}
	b.WriteString(`</g></svg>`)
	return template.HTML(b.String())
}
