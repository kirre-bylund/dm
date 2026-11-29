package client

// The shared tab strip: the cells it paints, the spans a click maps to, and the
// rule that keeps a short row honest.

import (
	"fmt"
	"strings"
	"testing"

	"dm/internal/cells"
	"dm/internal/segment"
	"dm/internal/theme"
	"dm/internal/wire"
)

// The strip's geometry as a test reads it, written out here so the measurement
// under test is never confirmed by the code that implements it.
const (
	testStripLead = 1
	testStripGap  = 2
)

// testTabCells is the cells one tab should own: its marks, its label and the
// two cells that close it.
func testTabCells(th theme.Theme, t stripTab, opts stripOpts, label string) int {
	point, fill := " ", " "
	if t.active {
		point = th.Glyphs.ActiveMark
	}
	if opts.answered && t.answered {
		fill = th.Glyphs.Dirty
	}
	return cells.Cells(point) + cells.Cells(fill) + cells.Cells(label) + testStripGap
}

// testCountCells is the room the count takes at the right edge.
func testCountCells(opts stripOpts) int {
	if opts.count == "" {
		return 0
	}
	return cells.Cells(opts.count) + 1
}

// stripTabs is n tabs of one repeated letter, the active one named by at.
func stripTabs(n, labelLen, at int) []stripTab {
	tabs := make([]stripTab, n)
	for i := range tabs {
		tabs[i] = stripTab{
			label:  strings.Repeat(string(rune('A'+i)), labelLen),
			active: i == at,
		}
	}
	return tabs
}

// TestStripShrinksLabelsBeforeItHidesATab: eight long names do not fit a form
// box, so every label is cut with the elision mark, every tab keeps a span and
// the count still reads at the right edge.
func TestStripShrinksLabelsBeforeItHidesATab(t *testing.T) {
	t.Parallel()
	th := theme.DefaultTheme()
	tabs := stripTabs(8, 32, 0)
	segs, spans := stripRow(th, 76, tabs, stripOpts{count: stripCount(0, len(tabs))})
	if n := segment.SegCells(segs); n > 76 {
		t.Fatalf("the strip paints %d cells into 76", n)
	}
	if len(spans) != len(tabs) {
		t.Fatalf("the strip painted %d of %d tabs, want every one shrunk", len(spans), len(tabs))
	}
	text := segText(segs)
	if !strings.Contains(text, th.Glyphs.ElideMark()) {
		t.Fatalf("no label was cut with the elision mark: %q", text)
	}
	if !strings.Contains(text, "1 of 8") {
		t.Fatalf("the count is not painted: %q", text)
	}
	for i, s := range spans {
		if s.tab != i || s.cells <= 0 {
			t.Fatalf("span %d = %+v, want tab %d with cells", i, s, i)
		}
		if got := stripHit(spans, s.start); got != i {
			t.Fatalf("a click on the first cell of span %d landed on tab %d", i, got)
		}
	}
}

// TestStripWindowsAndMarksTheHiddenSide: a row too short for even the shortest
// labels paints a window around the active tab and an edge mark on each side
// that hides a tab. A click on the edge lands on nothing.
func TestStripWindowsAndMarksTheHiddenSide(t *testing.T) {
	t.Parallel()
	th := theme.DefaultTheme()
	tabs := stripTabs(8, 32, 4)
	segs, spans := stripRow(th, 40, tabs, stripOpts{count: stripCount(4, len(tabs))})
	if n := segment.SegCells(segs); n > 40 {
		t.Fatalf("the strip paints %d cells into 40", n)
	}
	if len(spans) == 0 || len(spans) >= len(tabs) {
		t.Fatalf("the strip painted %d tabs, want a window of some and not all", len(spans))
	}
	edge := th.Glyphs.ElideMark()
	// The first painted tab sits behind a left edge mark, because tabs before it
	// are hidden.
	if want := testStripLead + cells.Cells(edge); spans[0].start != want {
		t.Fatalf("the first span starts at %d, want %d past the left edge mark", spans[0].start, want)
	}
	// The active tab is inside the window.
	found := false
	for _, s := range spans {
		if s.tab == 4 {
			found = true
		}
	}
	if !found {
		t.Fatalf("the window %+v hides the active tab", spans)
	}
	// The cell after the last painted tab is the right edge mark, not a tab.
	last := spans[len(spans)-1]
	if got := stripHit(spans, last.start+last.cells); got >= 0 {
		t.Fatalf("a click on the right edge landed on tab %d, want none", got)
	}
}

// TestStripMeasuresTheMarksItPaints: a theme may set a two-cell active mark, and
// the span, the count pad and the click map are all measured from the cells
// painted, never from a fixed four.
func TestStripMeasuresTheMarksItPaints(t *testing.T) {
	t.Parallel()
	th := theme.DefaultTheme()
	th.Glyphs.ActiveMark = ">>"
	tabs := []stripTab{{label: "Server", active: true}, {label: "Job"}, {label: "Run"}}
	// The row is exactly the cells it needs, so any assumption overflows it.
	width := testStripLead
	for _, tab := range tabs {
		width += testTabCells(th, tab, stripOpts{}, tab.label)
	}
	width += testCountCells(stripOpts{count: "1 of 3"})
	segs, spans := stripRow(th, width, tabs, stripOpts{count: "1 of 3"})
	if n := segment.SegCells(segs); n > width {
		t.Fatalf("the strip paints %d cells into %d", n, width)
	}
	if !strings.Contains(segText(segs), "1 of 3") {
		t.Fatalf("the count is not painted at the right edge: %q", segText(segs))
	}
	if want := cells.Cells(">>") + 1 + cells.Cells("Server") + testStripGap; spans[0].cells != want {
		t.Fatalf("the active span holds %d cells, want %d for a two-cell mark", spans[0].cells, want)
	}
	if want := spans[0].start + spans[0].cells; spans[1].start != want {
		t.Fatalf("the second span starts at %d, want %d right after the first", spans[1].start, want)
	}
	// The last cell of the active tab belongs to it, not to the next tab.
	if got := stripHit(spans, spans[0].start+spans[0].cells-1); got != 0 {
		t.Fatalf("a click on the active tab's last cell landed on tab %d", got)
	}
}

// TestAskStripFitsTheCellsItPaints: the ask float draws the same strip, so its
// count also keeps the right edge and a two-cell mark also widens its span.
func TestAskStripFitsTheCellsItPaints(t *testing.T) {
	t.Parallel()
	tui, _ := askSizedTUI(t, []wire.AskQuestion{
		{Question: "Short?", Header: "One", Options: []wire.AskOption{{Label: "a"}}},
		{Question: "Long?", Header: "Two", Options: []wire.AskOption{{Label: "b"}}},
	}, 140)
	th := theme.DefaultTheme()
	th.Glyphs.ActiveMark = ">>"
	tabs := make([]stripTab, len(tui.ask.ask.Questions))
	for i, q := range tui.ask.ask.Questions {
		tabs[i] = stripTab{label: fmt.Sprintf("%d %s", i+1, q.Header), active: i == tui.ask.q}
	}
	width := testStripLead + testCountCells(stripOpts{count: stripCount(0, len(tabs))})
	for _, tab := range tabs {
		width += testTabCells(th, tab, stripOpts{answered: true}, tab.label)
	}
	segs := tui.ask.tabRow(th, width)
	if n := segment.SegCells(segs); n > width {
		t.Fatalf("the ask strip paints %d cells into %d", n, width)
	}
	if !strings.Contains(segText(segs), "1 of 2") {
		t.Fatalf("the ask strip lost its count: %q", segText(segs))
	}
}

// segText is every run of a row as one string.
func segText(segs []segment.Seg) string {
	var b strings.Builder
	for _, s := range segs {
		b.WriteString(s.Text)
	}
	return b.String()
}
