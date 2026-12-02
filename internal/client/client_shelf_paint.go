package client

// The shelf's paint: the chip strip and the member's screen under it, and the
// hit tests that read the same strip layout.

import (
	"bytes"
	"fmt"
	"strings"
	"time"

	"dm/internal/layout"
	"dm/internal/rail"
	"dm/internal/segment"
)

// shelfPaint is the shelf float's content painter: the chip strip on its first
// row and the active member's screen under it. The strip is composed from the
// same helpers the dashboard paints with: segment runs over cells, one chip per
// member.
func (t *tui) shelfPaint() func(*bytes.Buffer, layout.Rect) {
	return func(buf *bytes.Buffer, inner layout.Rect) {
		sv := t.shelf
		if sv == nil || t.snap == nil || inner.H < 1 {
			return
		}
		t.paintShelfStrip(buf, inner)
		body := layout.Rect{X: inner.X, Y: inner.Y + 1, W: inner.W, H: inner.H - 1}
		if body.H > 0 {
			var sel *selRange
			if t.selText != nil && t.selText.pane == sv.active && t.selText.src == selLive {
				sel = t.selText.rangeIn()
			}
			drawPaneFrom(buf, t.vts[sv.active], body, 0, sel, nil)
		}
	}
}

// paintShelfStrip paints the chip row: the shelf mark, then one chip per member
// with its state glyph and name. The active chip carries the focus ground and
// the bold weight, so the member whose screen fills the box below is the one
// that reads as selected. The row is elided to the box's width as one run set.
func (t *tui) paintShelfStrip(buf *bytes.Buffer, inner layout.Rect) {
	th := t.theme()
	p := th.Palette
	segs, _ := t.shelfStrip()
	if segment.SegCells(segs) > inner.W {
		segs = segment.ElideSegs(th, segs, inner.W)
	}
	fmt.Fprintf(buf, "\x1b[%d;%dH", inner.Y+1, inner.X+1)
	buf.WriteString("\x1b[0m")
	buf.WriteString(groundSGR(p.RailBG))
	for _, s := range segs {
		segment.Write(buf, s)
	}
	if n := inner.W - segment.SegCells(segs); n > 0 {
		buf.WriteString(strings.Repeat(" ", n))
	}
	buf.WriteString("\x1b[0m")
}

// shelfStrip builds the strip row's runs and the cell span of each member's
// chip. The paint and the hit test read this one layout, so a click on a chip
// selects the member the operator sees under the pointer.
func (t *tui) shelfStrip() ([]segment.Seg, []shelfChip) {
	if t.snap == nil {
		return nil, nil
	}
	th, set := t.theme(), t.glyphSet()
	p := th.Palette
	members := rail.ShelfPanes(t.snap)
	sv := t.shelf
	groups := make([][]segment.Seg, 0, len(members)+1)
	groups = append(groups, []segment.Seg{{Text: rail.ShelfMark(set), FG: p.BarAccent, BG: p.RailBG}})
	for _, m := range members {
		status := m.Status
		if status == "" {
			status = "unknown"
		}
		glyph, colour := rail.RailGlyph(th, status, set)
		name := m.Name
		if name == "" {
			name = m.ID
		}
		chip := []segment.Seg{
			{Text: glyph, FG: colour, BG: p.RailBG},
			{Text: " " + name, FG: p.RailDim, BG: p.RailBG},
		}
		if sv != nil && m.ID == sv.active {
			chip = []segment.Seg{
				{Text: glyph, FG: colour, BG: p.RailFocusBG},
				{Text: " " + name, FG: p.RailText, BG: p.RailFocusBG, Bold: true},
			}
		}
		groups = append(groups, chip)
	}
	gap := segment.Seg{Text: " ", FG: p.RailDim, BG: p.RailBG}
	chips := make([]shelfChip, 0, len(members))
	col := 0
	for i, g := range groups {
		if i > 0 {
			col++ // the gap the join paints before this group
		}
		w := segment.SegCells(g)
		if i > 0 {
			chips = append(chips, shelfChip{id: members[i-1].ID, lo: col, hi: col + w})
		}
		col += w
	}
	return segment.Join(groups, gap), chips
}

// shelfChipHit is the member whose chip holds the zero-based point, "" when the
// point rests on the strip's own ground, on an elided chip or on another row.
func (t *tui) shelfChipHit(x, y int) string {
	sv := t.shelf
	if sv == nil || y != sv.float.Rect.Y {
		return ""
	}
	segs, chips := t.shelfStrip()
	col := x - sv.float.Rect.X
	if col < 0 || col >= sv.float.Rect.W || col >= segment.SegCells(segs) {
		return ""
	}
	for _, c := range chips {
		if col >= c.lo && col < c.hi {
			return c.id
		}
	}
	return ""
}

// shelfChipDoubleClick reports whether a left press on chip id is the second
// one inside the double-click window. The strip is the shelf's tab bar, so a
// chip answers a double click the way a tab bar tab does: the first press
// selects the member and the second opens its rename prompt.
func (t *tui) shelfChipDoubleClick(id string) bool {
	now := time.Now()
	double := id != "" && t.lastChipID == id && now.Sub(t.lastChipClick) <= railDoubleClick
	if double {
		t.lastChipClick = time.Time{}
		t.lastChipID = ""
	} else {
		t.lastChipClick, t.lastChipID = now, id
	}
	return double
}

// shelfChipSpan is the cell span of the status bar's shelf chip, counted from
// the bar's left block. A bar too narrow to paint the chip answers an empty
// span, so a click never runs a chip the operator cannot see.
func (t *tui) shelfChipSpan() (int, int) {
	if t.snap == nil || t.snap.Cols < 1 || t.snap.Rows < 1 {
		return 0, 0
	}
	th, set := t.theme(), t.glyphSet()
	budget := barLeftBudget(th, t.snap, set, t.armed, t.barInfo(), t.barBadgeOf(th, set))
	l := barLeftFor(th, t.snap, set)
	segs := l.fit(th, budget)
	return l.shelfSpan(segment.SegCells(segs))
}

// shelfChipAt reports whether x is inside the status bar's shelf chip.
func (t *tui) shelfChipAt(x int) bool {
	lo, hi := t.shelfChipSpan()
	return hi > lo && x >= lo && x < hi
}
