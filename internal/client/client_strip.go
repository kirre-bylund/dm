package client

// The tab strip both floats draw: one tab per section of a form or per question
// of an ask, the active one pointed at, an answered one filled, and an optional
// count at the right edge. The painter owns the geometry, so the two floats draw
// one strip and never two that drift apart.
//
// Every cell the strip paints is measured with segment.SegCells, marks included,
// because a theme sets the active mark and the answered mark to any string. A
// span the painter returns is the cells that tab really owns, so a click lands
// on the tab under the pointer whatever the theme says.

import (
	"fmt"
	"strings"

	"dm/internal/cells"
	"dm/internal/segment"
	"dm/internal/theme"
)

const (
	// stripLead is the one clear cell the band keeps before the first tab.
	stripLead = 1
	// stripGap is the two clear cells that close a tab's label.
	stripGap = 2
	// stripMinLabel is the fewest cells a label keeps when the strip shrinks: a
	// letter, a letter and the elision mark. A shorter label names nothing.
	stripMinLabel = 3
)

// stripTab is one tab: the label it paints, whether it is the active one and
// whether it already carries an answer.
type stripTab struct {
	label    string
	active   bool
	answered bool
}

// stripOpts says what the strip draws beside the labels: the answered mark and
// the count at the right edge. An empty count draws none.
type stripOpts struct {
	answered bool
	count    string
}

// stripSpan is the cells one tab owns, counted from the strip's first cell, so
// a click on a tab lands on that tab. tab is the index that tab has in the list
// the caller passed, which is not its position when the strip paints a window.
type stripSpan struct {
	start int
	cells int
	tab   int
}

// stripPlan is what one strip paints: the tabs on screen in order, the label
// each one wears, and whether an edge mark hides the tabs on either side.
type stripPlan struct {
	tabs   []int
	labels []string
	left   bool
	right  bool
	edge   string
}

// stripRow paints the tabs on their filled band and returns the runs and the
// span of every painted tab. The band starts one cell in, the way every
// interior row keeps a cell clear of the border.
//
// The strip rule: the count goes first when the row is short, then the labels
// shrink with the elision mark, and when even the shortest label does not fit,
// the row paints a window of tabs around the active one with an edge mark on
// each side that has a hidden tab. A hidden tab is never silently unpainted, and
// a click maps to the tab actually painted.
func stripRow(th theme.Theme, width int, tabs []stripTab, opts stripOpts) ([]segment.Seg, []stripSpan) {
	p := th.Palette
	band := func(s string, fg theme.RGB, bold bool) segment.Seg {
		return segment.Seg{Text: s, FG: fg, BG: p.RailFocusBG, Bold: bold}
	}
	plan := planStrip(th, width, tabs, opts)
	segs := []segment.Seg{band(" ", p.RailBG, false)}
	spans := make([]stripSpan, 0, len(plan.tabs))
	at := stripLead
	if plan.left {
		segs = append(segs, band(plan.edge, p.RailDim, false))
		at += cells.Cells(plan.edge)
	}
	for j, i := range plan.tabs {
		t := tabs[i]
		fg := p.RailDim
		point, fill := " ", " "
		if t.active {
			fg, point = p.BarAccent, th.Glyphs.ActiveMark
		}
		if opts.answered && t.answered {
			fill = th.Glyphs.Dirty
		}
		run := []segment.Seg{
			band(point, fg, t.active),
			band(fill, p.RailText, false),
			band(plan.labels[j]+strings.Repeat(" ", stripGap), fg, t.active),
		}
		segs = append(segs, run...)
		n := segment.SegCells(run)
		spans = append(spans, stripSpan{start: at, cells: n, tab: i})
		at += n
	}
	if plan.right {
		segs = append(segs, band(plan.edge, p.RailDim, false))
	}
	if opts.count != "" {
		// The count keeps the right edge, so the pad is the room the measured
		// tabs left, never a guessed tab width.
		if pad := width - segment.SegCells(segs) - stripCountCells(opts); pad > 0 {
			segs = append(segs, band(strings.Repeat(" ", pad), p.RailBG, false))
		}
		segs = append(segs, band(opts.count+" ", p.RailDim, false))
	}
	return segment.ClipSegs(segs, width), spans
}

// stripCountCells is the room the count takes at the right edge, its trailing
// clear cell included.
func stripCountCells(opts stripOpts) int {
	if opts.count == "" {
		return 0
	}
	return cells.Cells(opts.count) + 1
}

// stripTabCells is the cells one tab paints beside the strip's lead: its marks,
// its label and the gap that closes it. A tab that is neither active nor
// answered paints a clear cell in each mark's place.
func stripTabCells(th theme.Theme, t stripTab, opts stripOpts, label string) int {
	point, fill := " ", " "
	if t.active {
		point = th.Glyphs.ActiveMark
	}
	if opts.answered && t.answered {
		fill = th.Glyphs.Dirty
	}
	return cells.Cells(point) + cells.Cells(fill) + cells.Cells(label) + stripGap
}

// planStrip is the strip rule: every tab whole, else every tab shrunk, else a
// window around the active one with an edge mark per side that hides a tab.
func planStrip(th theme.Theme, width int, tabs []stripTab, opts stripOpts) stripPlan {
	n := len(tabs)
	edge := th.Glyphs.ElideMark()
	if n == 0 {
		return stripPlan{edge: edge}
	}
	budget := width - stripLead - stripCountCells(opts)
	active := 0
	widest := 0
	for i, t := range tabs {
		if t.active {
			active = i
		}
		if c := cells.Cells(t.label); c > widest {
			widest = c
		}
	}
	// Every tab whole.
	labels := make([]string, n)
	total := 0
	for i, t := range tabs {
		labels[i] = t.label
		total += stripTabCells(th, t, opts, t.label)
	}
	if total <= budget {
		return stripPlan{tabs: seqTabs(n), labels: labels, edge: edge}
	}
	// Every tab shrunk to the widest label that still fits.
	for want := widest - 1; want >= stripMinLabel; want-- {
		total := 0
		for i, t := range tabs {
			labels[i] = segment.Elide(t.label, want, edge)
			total += stripTabCells(th, t, opts, labels[i])
		}
		if total <= budget {
			return stripPlan{tabs: seqTabs(n), labels: labels, edge: edge}
		}
	}
	// A window around the active tab, at the shortest label. A window that fits
	// with both edge marks wins; the active tab alone is the last resort.
	labels = make([]string, n)
	for i, t := range tabs {
		labels[i] = segment.Elide(t.label, stripMinLabel, edge)
	}
	for k := n; k >= 1; k-- {
		s := active - k/2
		if s < 0 {
			s = 0
		}
		if s+k > n {
			s = n - k
		}
		total := 0
		for i := s; i < s+k; i++ {
			total += stripTabCells(th, tabs[i], opts, labels[i])
		}
		left, right := s > 0, s+k < n
		if left {
			total += cells.Cells(edge)
		}
		if right {
			total += cells.Cells(edge)
		}
		if total <= budget {
			return stripPlan{
				tabs:   seqTabs(n)[s : s+k],
				labels: labels[s : s+k],
				left:   left,
				right:  right,
				edge:   edge,
			}
		}
	}
	// A box too narrow for even the active tab and its edge marks paints the
	// active tab alone; the clip takes the rest.
	return stripPlan{
		tabs:   []int{active},
		labels: []string{labels[active]},
		edge:   edge,
	}
}

// seqTabs is 0 to n-1, the whole list the way the caller passed it.
func seqTabs(n int) []int {
	out := make([]int, n)
	for i := range out {
		out[i] = i
	}
	return out
}

// stripHit is the tab a strip cell lands on, -1 for none. The edge marks and the
// count own no tab, so a click there lands on nothing.
func stripHit(spans []stripSpan, x int) int {
	for _, s := range spans {
		if x >= s.start && x < s.start+s.cells {
			return s.tab
		}
	}
	return -1
}

// stripCount is the right-edge count of one strip: the active tab and how many
// there are.
func stripCount(active, total int) string {
	return fmt.Sprintf("%d of %d", active+1, total)
}
