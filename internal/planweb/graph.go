package planweb

// The graph is the plan as arrows: one node per unit, placed by how many deps
// stand between it and the start, with an edge per dependency. It says what the
// table cannot, which is the shape of the work, and it stays inside the server:
// the layout is arithmetic here and the page draws the SVG it is given.
//
// Two sizes, because one size does not fit. A small plan is drawn roomy and
// scaled up to the page. A large one is drawn dense and kept at its own size, so
// a reader scrolls a readable wall rather than squinting at a stamp: a 60 unit,
// 12 wave plan is 3390 units wide, and fitting that to a window turns 13px text
// into 5px.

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
	roomyNodeW = 208
	roomyNodeH = 62
	roomyCol   = 78
	roomyRow   = 16
	roomyPad   = 18

	// dense is the same drawing with the detail a large plan can afford: an id,
	// a status bar and a border, and no lane.
	denseNodeW = 158
	denseNodeH = 40
	denseCol   = 46
	denseRow   = 12
	densePad   = 14

	// denseAbove is how many units make a plan dense. Below it the ids and lanes
	// are worth the space; above it the shape is what a reader sees first.
	denseAbove = 30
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

// graphLayout is the drawn plan: the nodes, the edges, the canvas they need, and
// the measures the drawing was made with.
type graphLayout struct {
	Nodes  []graphNode
	Edges  []graphEdge
	Width  int
	Height int
	// Dense is true for a plan drawn at its own size. The page then scrolls it
	// rather than scaling it down to the window.
	Dense bool
	// Note is the shape in words: units, deps and waves.
	Note string
	// Foreign names the deps that point into another plan, which this graph
	// cannot draw: the left edge of the canvas is not where they are.
	Foreign []string

	nw, nh, cg int
}

// graphOf lays one snapshot out. Deps decide the columns, declaration order
// decides the rows inside a column, and one barycentre pass moves a row towards
// the units it waits on so the edges stay short.
func graphOf(snap plan.Snapshot, key routeKey) graphLayout {
	layout := graphLayout{nw: roomyNodeW, nh: roomyNodeH, cg: roomyCol, Foreign: nil}
	rowGap, pad := roomyRow, roomyPad
	if len(snap.Units) > denseAbove {
		layout.Dense = true
		layout.nw, layout.nh, layout.cg = denseNodeW, denseNodeH, denseCol
		rowGap, pad = denseRow, densePad
	}

	byID := map[string]plan.UnitRow{}
	for _, u := range snap.Units {
		byID[u.ID] = u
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

	// Rows inside a column: the work that wants a person first, then the order
	// the units wait on each other, so a blocked unit sits at the top of its
	// column without breaking the columns the deps decide.
	band := map[string]int{}
	for _, u := range snap.Units {
		band[u.ID] = rankOf(u.Status)
	}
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
		}
		// Stable, so two units on one key keep the order the plan declares.
		sort.SliceStable(ids, func(a, b int) bool {
			if band[ids[a]] != band[ids[b]] {
				return band[ids[a]] < band[ids[b]]
			}
			return rows[a] < rows[b]
		})
		for i, id := range ids {
			row[id] = float64(i)
		}
	}

	x := pad
	height := 0
	for d := 0; d <= maxDepth; d++ {
		for i, id := range columns[d] {
			u := byID[id]
			y := pad + i*(layout.nh+rowGap)
			if y+layout.nh+pad > height {
				height = y + layout.nh + pad
			}
			label := u.ID
			if layout.Dense {
				label = plan.Truncate(u.ID, (layout.nw-16)/7)
			}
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
		}
		x += layout.nw + layout.cg
	}
	layout.Width = x - layout.cg + pad
	layout.Height = height
	if layout.Height < pad*2+layout.nh {
		layout.Height = pad*2 + layout.nh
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

	layout.Note = fmt.Sprintf("%s · %s · %s",
		plural(len(snap.Units), "1 unit", fmt.Sprintf("%d units", len(snap.Units))),
		plural(local, "1 dep", fmt.Sprintf("%d deps", local)),
		plural(maxDepth+1, "1 wave", fmt.Sprintf("%d waves", maxDepth+1)))
	return layout
}

// rankOf is the order a column stacks in: the work that wants a person first.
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
	// A dense drawing keeps its own width and scrolls, so the text stays the
	// size it was drawn; a roomy one fills the page.
	style := ""
	if g.Dense {
		style = fmt.Sprintf(` style="width:%dpx;max-width:none"`, g.Width)
	}
	fmt.Fprintf(&b, `<svg viewBox="0 0 %d %d" preserveAspectRatio="xMinYMin meet" role="img" aria-label="plan graph"%s>`,
		g.Width, g.Height, style)
	fmt.Fprintf(&b, `<g font-family="ui-monospace, monospace">`)
	statusSize, idSize, idY, statusY := 10, 13, 37, 17
	if g.Dense {
		statusSize, idSize, idY, statusY = 9, 11, 28, 14
	}
	for _, e := range g.Edges {
		if e.Foreign {
			continue
		}
		x1, y1 := e.From.X+g.nw, e.From.Y+g.nh/2
		x2, y2 := e.To.X, e.To.Y+g.nh/2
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
