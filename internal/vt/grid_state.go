package vt

// This file owns the grid's state: the cursor, the modes, the margins, the tab
// stops, the saved cursors, resizing and the resets.

// Cursor returns the cursor state.
func (g *Grid) Cursor() Cursor {
	return g.cursor
}

// SetCursor moves the cursor, clamped to the grid.
func (g *Grid) SetCursor(x, y int) {
	g.cursor.X = clamp(x, 0, g.cols-1)
	g.cursor.Y = clamp(y, 0, g.rows-1)
	g.cursor.WrapNext = false
}

// SetCursorVisible shows or hides the cursor.
func (g *Grid) SetCursorVisible(v bool) {
	g.cursor.Visible = v
}

// SetWrapNext sets or clears the pending wrap on the cursor.
func (g *Grid) SetWrapNext(v bool) {
	g.cursor.WrapNext = v
}

// Modes returns the terminal modes.
func (g *Grid) Modes() Modes {
	return g.modes
}

// SetModes replaces the terminal modes.
func (g *Grid) SetModes(m Modes) {
	g.modes = m
}

// ScrollRegion returns the margins.
func (g *Grid) ScrollRegion() ScrollRegion {
	return g.scroll
}

// SetScrollRegion sets the margins, clamped to the grid. A top that is not
// above the bottom is ignored.
func (g *Grid) SetScrollRegion(r ScrollRegion) {
	r.Top = clamp(r.Top, 0, g.rows-1)
	r.Bottom = clamp(r.Bottom, 0, g.rows-1)
	r.Left = clamp(r.Left, 0, g.cols-1)
	r.Right = clamp(r.Right, 0, g.cols-1)
	if r.Top > r.Bottom || r.Left > r.Right {
		return
	}
	g.scroll = r
}

// TabStops returns a copy of the tab stop map, one entry per column.
func (g *Grid) TabStops() []bool {
	return append([]bool(nil), g.tabs...)
}

// SetTabStop makes column x a tab stop.
func (g *Grid) SetTabStop(x int) {
	if x >= 0 && x < len(g.tabs) {
		g.tabs[x] = true
	}
}

// ClearTabStop removes the tab stop at column x.
func (g *Grid) ClearTabStop(x int) {
	if x >= 0 && x < len(g.tabs) {
		g.tabs[x] = false
	}
}

// ClearTabStops removes every tab stop.
func (g *Grid) ClearTabStops() {
	for x := range g.tabs {
		g.tabs[x] = false
	}
}

// NextTabStop returns the first tab stop right of x, or the last column when
// there is none.
func (g *Grid) NextTabStop(x int) int {
	for n := x + 1; n < len(g.tabs); n++ {
		if g.tabs[n] {
			return n
		}
	}
	return g.cols - 1
}

// PrevTabStop returns the first tab stop left of x, or column 0 when there is
// none.
func (g *Grid) PrevTabStop(x int) int {
	for n := x - 1; n >= 0; n-- {
		if g.tabs[n] {
			return n
		}
	}
	return 0
}

// SaveCursor stores the cursor, its style, the charset, origin mode and
// character protection, as DECSC does. Each screen has its own slot, so a save
// on the alternate screen is not what a restore on the primary screen finds.
func (g *Grid) SaveCursor(style Style, prot Protection) {
	g.saved[g.screen()] = SavedCursor{
		Cursor:     g.cursor,
		Style:      style,
		Charset:    g.charset,
		Origin:     g.modes.Origin,
		Protection: prot,
	}
}

// SavedCursor returns what the last DECSC on the visible screen stored.
func (g *Grid) SavedCursor() SavedCursor {
	return g.saved[g.screen()]
}

// RestoreCursor restores the saved cursor, charset, origin mode and character
// protection, and returns the saved style for the caller to make current.
func (g *Grid) RestoreCursor() (Style, Protection) {
	sc := g.saved[g.screen()]
	c := sc.Cursor
	g.cursor = Cursor{X: clamp(c.X, 0, g.cols-1), Y: clamp(c.Y, 0, g.rows-1), Visible: c.Visible, WrapNext: c.WrapNext}
	g.charset = sc.Charset
	g.modes.Origin = sc.Origin
	return sc.Style, sc.Protection
}

// Charset returns the G0/G1 designation and the active GL.
func (g *Grid) Charset() Charset {
	return g.charset
}

// SetCharset replaces the charset state.
func (g *Grid) SetCharset(c Charset) {
	g.charset = c
}

// Resize changes the grid to cols by rows and keeps every cell that still fits
// in the top-left corner. A wide cell cut by the new right edge is blanked,
// because it cannot keep its continuation. The cursor, the scroll region and
// the tab stops are clamped to the new size.
func (g *Grid) Resize(cols, rows int) {
	if cols < 1 {
		cols = 1
	}
	if rows < 1 {
		rows = 1
	}
	if (cols != g.cols || rows != g.rows) && g.tap != nil {
		g.lost("resize")
	}
	// A full-screen scroll region is the default rather than a margin the
	// application set, so it follows the grid. The clamp below would otherwise
	// leave a resized terminal wrapping at its old width and scrolling inside
	// its old height.
	full := g.scroll.Top == 0 && g.scroll.Bottom == g.rows-1 &&
		g.scroll.Left == 0 && g.scroll.Right == g.cols-1
	lines := resizeLines(g.lines, cols, rows)
	altLines := g.altLines
	if altLines != nil {
		altLines = resizeLines(altLines, cols, rows)
	}
	wrapped := resizeBools(g.wrapped, rows)
	altWrapped := g.altWrapped
	if altWrapped != nil {
		altWrapped = resizeBools(altWrapped, rows)
	}
	tabs := make([]bool, cols)
	copy(tabs, g.tabs)
	for x := len(g.tabs); x < cols; x++ {
		if x > 0 && x%defaultTabWidth == 0 {
			tabs[x] = true
		}
	}

	g.cols, g.rows = cols, rows
	g.lines, g.altLines, g.tabs = lines, altLines, tabs
	g.wrapped, g.altWrapped = wrapped, altWrapped
	g.scroll.Top = clamp(g.scroll.Top, 0, rows-1)
	g.scroll.Bottom = clamp(g.scroll.Bottom, 0, rows-1)
	g.scroll.Left = clamp(g.scroll.Left, 0, cols-1)
	g.scroll.Right = clamp(g.scroll.Right, 0, cols-1)
	if full {
		g.resetScrollRegion()
	}
	g.cursor.X = clamp(g.cursor.X, 0, cols-1)
	g.cursor.Y = clamp(g.cursor.Y, 0, rows-1)
	g.cursor.WrapNext = false
	// A window resize decides the column mode the way DECCOLM does: the mode
	// is the wide screen. This keeps the mode and the width in step when a
	// window operation resizes the terminal instead of DECCOLM.
	g.modes.ColumnMode = cols > 80
}

// resizeLines copies old into a cols by rows grid, blanking what does not fit.
// A wide cell cut by the new right edge is blanked.
func resizeLines(old [][]Cell, cols, rows int) [][]Cell {
	lines := make([][]Cell, rows)
	for y := range lines {
		line := newLine(cols, DefaultStyle())
		if y < len(old) {
			copy(line, old[y])
		}
		if line[cols-1].Width == WidthWide {
			line[cols-1] = blankCell(DefaultStyle())
		}
		lines[y] = line
	}
	return lines
}

// resizeBools copies flags into rows entries, false where there is no old one.
func resizeBools(old []bool, rows int) []bool {
	out := make([]bool, rows)
	copy(out, old)
	return out
}

// LineWrapped reports whether row y was reached by autowrap.
func (g *Grid) LineWrapped(y int) bool {
	if y < 0 || y >= len(g.wrapped) {
		return false
	}
	return g.wrapped[y]
}

// SetLineWrapped records that row y was or was not reached by autowrap.
func (g *Grid) SetLineWrapped(y int, v bool) {
	if y >= 0 && y < len(g.wrapped) {
		g.wrapped[y] = v
	}
}

// EnterAltScreen switches to the alternate screen. clear wipes it first, which
// is what DECSET 1049 and 47 do; the cursor stays where it was.
func (g *Grid) EnterAltScreen(clear bool) {
	if g.modes.AltScreen {
		return
	}
	if g.altLines == nil {
		g.altLines = g.blankLines()
		g.altWrapped = make([]bool, g.rows)
	}
	g.lines, g.altLines = g.altLines, g.lines
	g.wrapped, g.altWrapped = g.altWrapped, g.wrapped
	if clear {
		g.lines = g.blankLines()
		g.wrapped = make([]bool, g.rows)
	}
	g.modes.AltScreen = true
	g.altTransitions++
}

// ExitAltScreen switches back to the primary screen. clear wipes the alternate
// screen, which is what DECRESET 1047 and 1049 do.
func (g *Grid) ExitAltScreen(clear bool) {
	if !g.modes.AltScreen {
		return
	}
	g.lines, g.altLines = g.altLines, g.lines
	g.wrapped, g.altWrapped = g.altWrapped, g.wrapped
	if clear {
		g.altLines = g.blankLines()
		g.altWrapped = make([]bool, g.rows)
	}
	g.modes.AltScreen = false
	g.altTransitions++
}

// Reset returns the grid to its power-on state, as RIS does. The screen is
// blank, the modes are default, the margins are full, the tab stops are the
// default every eight columns, the charset is ASCII and both screens start
// blank with the cursor home.
func (g *Grid) Reset() {
	g.lost("reset")
	if g.modes.ColumnMode && g.cols != 80 {
		g.Resize(80, g.rows)
	}
	g.modes = defaultModes()
	g.charset = Charset{}
	g.cursor = Cursor{Visible: true}
	g.resetScrollRegion()
	g.tabs = defaultTabs(g.cols)
	g.lines = g.blankLines()
	g.wrapped = make([]bool, g.rows)
	g.altLines = nil
	g.altWrapped = nil
	g.altTransitions = 0
	g.saved[0] = homeSavedCursor()
	g.saved[1] = homeSavedCursor()
	g.savedModes = nil
}

// SoftReset resets what DECSTR resets and leaves the screen contents, the
// cursor position, the alt screen and the tab stops alone. It is the path that
// stops one test's margins leaking into the next.
func (g *Grid) SoftReset() {
	m := g.modes
	m.Wrap = true
	m.Origin = false
	m.Insert = false
	m.ReverseVideo = false
	m.ReverseWrap = false
	m.ReverseWrapExtended = false
	m.LeftRightMargin = false
	m.CursorKeysApplication = false
	g.modes = m
	g.charset = Charset{}
	g.cursor.Visible = true
	g.cursor.WrapNext = false
	g.resetScrollRegion()
	g.tabs = defaultTabs(g.cols)
	g.saved[0] = homeSavedCursor()
	g.saved[1] = homeSavedCursor()
}
