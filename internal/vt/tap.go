package vt

// OffRow is one row as it left the grid: its cells and the wrap mark it
// carried. The cells are a copy, because the grid reuses a row's slots, so a
// caller may keep them after the call.
type OffRow struct {
	Cells   []Cell
	Wrapped bool
}

// Tap receives the rows a terminal no longer shows, so a caller can keep a log
// beside the grid. A tap must not write to the terminal: the grid calls it in
// the middle of an update, with its rows intact.
//
// The default tap is nil, and every hook is one nil check away from nothing, so
// a terminal nobody watches pays nothing for the hooks.
type Tap interface {
	// RowsOff receives the rows a scroll moved off the top of the screen, top
	// first. A scroll inside a scroll region or between left and right margins
	// moves part of a row, not a row, and reports through ContentLost with the
	// reason "region" instead.
	RowsOff(rows []OffRow)
	// RowsDown receives the number of whole rows a scroll down pushed off the
	// bottom, which enter blank at the top.
	RowsDown(n int)
	// RowCommit receives row y when a line feed left it behind: the line is
	// complete and the terminal will not write it again. The row is the one the
	// cursor was on, still as it was, before the feed moved or scrolled.
	RowCommit(y int, row OffRow)
	// ContentLost receives the number of visible rows a change threw away or
	// rewrote, and why: clear, reset, fill, reflow, resize, scrub or region. It
	// runs before the change where the rows are still readable, and after a
	// scrub, where the redacted rows are the ones a log must now hold.
	ContentLost(reason string, rows int)
}

// SetTap installs the tap that receives the rows this grid no longer shows. A
// nil tap, the default, unhooks it.
func (g *Grid) SetTap(t Tap) {
	g.tap = t
}

// Row returns a copy of row y as it is stored: one slot per column, with the
// continuation slot of a wide cell included. A caller that wants clusters
// skips a slot whose width is WidthContinuation. Out of range coordinates
// return nil.
func (g *Grid) Row(y int) []Cell {
	if y < 0 || y >= g.rows {
		return nil
	}
	return append([]Cell(nil), g.lines[y]...)
}

// rowOff copies row y into the shape a tap takes.
func (g *Grid) rowOff(y int) OffRow {
	return OffRow{Cells: append([]Cell(nil), g.lines[y]...), Wrapped: g.wrapped[y]}
}

// commitRow tells the tap that row y is final, as a line feed leaves it.
func (g *Grid) commitRow(y int) {
	if g.tap == nil || y < 0 || y >= g.rows {
		return
	}
	g.tap.RowCommit(y, g.rowOff(y))
}

// lost tells the tap that a change threw away what the screen showed. It runs
// before the change, so a tap can still read the rows it is told about.
func (g *Grid) lost(reason string) {
	if g.tap == nil {
		return
	}
	g.tap.ContentLost(reason, g.rows)
}
