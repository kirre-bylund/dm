package planweb

// The graph is the plan as arrows: one node per unit, placed by how many deps
// stand between it and the start, with an edge per dependency. It says what the
// table cannot, which is the shape of the work, and it stays inside the server:
// the layout is arithmetic here and the page draws the SVG it is given.

import (
	"fmt"
	"html"
	"html/template"
	"sort"
	"strings"

	"dm/internal/plan"
	"dm/internal/planview"
)

// The box the graph is drawn in, in SVG units. The page scales it, so these are
// proportions rather than pixels.
const (
	nodeW    = 208
	nodeH    = 62
	colGap   = 78
	rowGap   = 16
	graphPad = 18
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

// graphEdge is one dependency, from the unit that must finish to the one that
// waits. A cross-plan dep has no node in this graph and no edge.
type graphEdge struct {
	From, To graphNode
	Foreign  bool
}

// graphLayout is the drawn plan: the nodes, the edges, and the canvas they need.
type graphLayout struct {
	Nodes  []graphNode
	Edges  []graphEdge
	Width  int
	Height int
	// Foreign names the deps that point into another plan, which this graph
	// cannot draw: the left edge of the canvas is not where they are.
	Foreign []string
}

// graphOf lays one snapshot out. Deps decide the columns, declaration order
// decides the rows inside a column, and one barycentre pass moves a row towards
// the units it waits on so the edges stay short.
func graphOf(snap plan.Snapshot, key routeKey) graphLayout {
	byID := map[string]plan.UnitRow{}
	order := map[string]int{}
	for i, u := range snap.Units {
		byID[u.ID] = u
		order[u.ID] = i
	}

	// Depth is the longest chain of local deps behind a unit. A plan refuses a
	// cycle, so a depth that never settles means a snapshot built by hand: the
	// unit then sits in the first column rather than hanging the page.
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

	columns := map[int][]string{}
	maxDepth := 0
	for _, u := range snap.Units {
		d := depthOf(u.ID)
		columns[d] = append(columns[d], u.ID)
		if d > maxDepth {
			maxDepth = d
		}
	}

	// One barycentre pass: a unit in a column sits near the average row of the
	// units it waits on, and a unit with no local dep keeps its declaration order.
	row := map[string]float64{}
	for d := 0; d <= maxDepth; d++ {
		ids := columns[d]
		rows := make([]float64, len(ids))
		for i := range ids {
			rows[i] = float64(i)
		}
		if d > 0 {
			for i, id := range ids {
				var sum float64
				var n int
				for _, dep := range byID[id].Inputs {
					if y, ok := row[dep]; ok {
						sum += y
						n++
					}
				}
				if n > 0 {
					rows[i] = sum / float64(n)
				}
			}
			// Stable, so two units on one barycentre keep the order the plan
			// declares them in.
			sort.SliceStable(ids, func(a, b int) bool { return rows[a] < rows[b] })
		}
		for i, id := range ids {
			row[id] = float64(i)
		}
	}

	layout := graphLayout{}
	x := graphPad
	height := 0
	for d := 0; d <= maxDepth; d++ {
		for i, id := range columns[d] {
			u := byID[id]
			y := graphPad + i*(nodeH+rowGap)
			if y+nodeH+graphPad > height {
				height = y + nodeH + graphPad
			}
			layout.Nodes = append(layout.Nodes, graphNode{
				ID:     u.ID,
				Label:  plan.Truncate(u.ID, (nodeW-20)/7),
				Status: u.Status,
				Colour: planview.StatusColour(u.Status),
				Lane:   laneOf(u),
				Goal:   strings.Join(strings.Fields(u.Goal), " "),
				X:      x,
				Y:      y,
				Href:   key.String() + "/" + u.ID + "/",
				Dim:    u.Status == "done" || u.Status == "canceled",
			})
		}
		x += nodeW + colGap
	}
	layout.Width = x - colGap + graphPad
	layout.Height = height
	if layout.Height < graphPad*2+nodeH {
		layout.Height = graphPad*2 + nodeH
	}

	placed := map[string]graphNode{}
	for _, n := range layout.Nodes {
		placed[n.ID] = n
	}
	seen := map[string]bool{}
	for _, u := range snap.Units {
		for _, dep := range u.Inputs {
			to, ok := placed[u.ID]
			if !ok {
				continue
			}
			from, ok := placed[dep]
			if !ok {
				key := dep
				if !seen[key] {
					seen[key] = true
					layout.Foreign = append(layout.Foreign, dep)
				}
				layout.Edges = append(layout.Edges, graphEdge{To: to, Foreign: true})
				continue
			}
			layout.Edges = append(layout.Edges, graphEdge{From: from, To: to})
		}
	}
	sort.Strings(layout.Foreign)
	return layout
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
	// No width or height attribute: the stylesheet gives the drawing the page's
	// width and lets the viewBox keep the aspect, so a wide window draws a bigger
	// graph rather than a small one in a wide margin.
	fmt.Fprintf(&b, `<svg viewBox="0 0 %d %d" preserveAspectRatio="xMinYMin meet" role="img" aria-label="plan graph">`,
		g.Width, g.Height)
	fmt.Fprintf(&b, `<g font-family="ui-monospace, monospace">`)
	for _, e := range g.Edges {
		if e.Foreign {
			continue
		}
		x1, y1 := e.From.X+nodeW, e.From.Y+nodeH/2
		x2, y2 := e.To.X, e.To.Y+nodeH/2
		dx := (x2 - x1) / 2
		class := "edge"
		if e.From.Dim || e.To.Dim {
			class = "edge dim"
		}
		fmt.Fprintf(&b, `<path class="%s" d="M %d %d C %d %d, %d %d, %d %d"/>`,
			class, x1, y1, x1+dx, y1, x2-dx, y2, x2, y2)
	}
	for _, n := range g.Nodes {
		class := "node"
		if n.Dim {
			class = "node dim"
		}
		fmt.Fprintf(&b, `<a href="%s" class="%s">`, html.EscapeString(n.Href), class)
		fmt.Fprintf(&b, `<title>%s: %s</title>`, html.EscapeString(n.ID), html.EscapeString(n.Goal))
		fmt.Fprintf(&b, `<rect x="%d" y="%d" width="%d" height="%d" rx="2" stroke="%s"/>`,
			n.X, n.Y, nodeW, nodeH, n.Colour)
		// Every run carries its own fill and size, so the drawing is readable
		// even where the stylesheet has not loaded, and the stylesheet only dims.
		fmt.Fprintf(&b, `<text x="%d" y="%d" fill="%s" font-size="10" letter-spacing="1">%s</text>`,
			n.X+11, n.Y+17, n.Colour, html.EscapeString(strings.ToUpper(n.Status)))
		fmt.Fprintf(&b, `<text x="%d" y="%d" fill="#e6e6e6" font-size="13" font-weight="700">%s</text>`,
			n.X+11, n.Y+37, html.EscapeString(n.Label))
		if n.Lane != "" {
			// The lane gets its own line: an id and a lane on one line collide at
			// exactly the length where both matter.
			fmt.Fprintf(&b, `<text x="%d" y="%d" fill="#9a9a9a" font-size="11">%s</text>`,
				n.X+11, n.Y+52, html.EscapeString(n.Lane))
		}
		fmt.Fprintf(&b, `</a>`)
	}
	b.WriteString(`</g></svg>`)
	return template.HTML(b.String())
}
