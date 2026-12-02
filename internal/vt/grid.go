package vt

// This file owns the grid's shape: the terminal state types, construction, and
// the cell accessors that read and write one row.

const defaultTabWidth = 8

// ScrollRegion holds the grid's margins, all inclusive and in grid coordinates.
// Top and Bottom bound vertical scrolling; Left and Right bound DECSLRM.
type ScrollRegion struct {
	Top, Bottom int
	Left, Right int
}

// MouseMode is which mouse events the application asked for.
type MouseMode uint8

const (
	MouseOff MouseMode = iota
	MouseX10
	MouseButton
	MouseMotion
	MouseMany
)

// MouseEncoding is how mouse events are encoded for the application.
type MouseEncoding uint8

const (
	MouseEncodingDefault MouseEncoding = iota
	MouseEncodingSGR
)

// Modes is the terminal state that is not a cell: the modes a snapshot must
// carry and the dispatch table sets.
type Modes struct {
	Wrap           bool // DECAWM
	Origin         bool // DECOM
	Insert         bool // IRM
	AltScreen      bool
	ReverseVideo   bool // DECSCNM
	BracketedPaste bool
	FocusReporting bool
	Mouse          MouseMode
	MouseEncoding  MouseEncoding

	CursorKeysApplication bool // DECCKM
	ApplicationKeypad     bool // DECNKM
	ColumnMode            bool // DECCOLM: 132 columns when set
	Allow80To132          bool // DECSET 40: DECCOLM may resize
	NoClearOnColumnMode   bool // DECNCSM: DECCOLM does not erase
	MoreFix               bool // DECSET 41
	ReverseWrap           bool // DECSET 45: wrap only a wrapped line
	ReverseWrapExtended   bool // DECSET 1045: wrap any line
	LeftRightMargin       bool // DECLRMM
	LineFeedNewLine       bool // LNM
}

// defaultModes returns a fresh primary screen. Autowrap and the permission for
// DECCOLM are on by default, as they are in xterm: DECCOLM resizes without an
// application enabling it first. Everything else is off.
func defaultModes() Modes {
	return Modes{Wrap: true, Allow80To132: true}
}

// CharsetSet is one designated character set.
type CharsetSet uint8

const (
	CharsetASCII CharsetSet = iota
	CharsetDECSpecial
	CharsetUK
)

// Charset is the G0/G1 designation and which one is currently GL.
type Charset struct {
	G0, G1 CharsetSet
	GL     int // 0 or 1
}

// Cursor is the cursor position and its visible state. WrapNext is the pending
// wrap: the last cell of a row was written and the next printable rune starts a
// new row. It is state no cell shows, so it lives here and in the snapshot.
type Cursor struct {
	X, Y     int
	Visible  bool
	WrapNext bool
}

// Protection is the character protection a terminal applies to the cells it
// writes. DECSCA and SPA/EPA are separate: a selective erase leaves both, while
// ED, EL and ECH leave only the ISO one.
type Protection struct {
	DECSCA bool
	ISO    bool
}

// SavedCursor is what DECSC stores and DECRC restores.
type SavedCursor struct {
	Cursor     Cursor
	Style      Style
	Charset    Charset
	Origin     bool
	Protection Protection
}

// Grid is the visible screen: rows of cells, a cursor, a scroll region, tab
// stops, the saved cursor, the modes and the charset state.
//
// A wide cell occupies two slots. The first carries Content and Width 2; the
// second is a continuation with Width 0 and empty content. Accessors skip a
// continuation: Cell resolves it to the wide cell it belongs to, and Next
// returns the column after the whole cluster.
type Grid struct {
	cols, rows int
	lines      [][]Cell
	// wrapped marks a row that a printable rune reached by autowrap. Mode 45
	// reverse wrap is limited to those rows; mode 1045 ignores the mark.
	wrapped []bool

	cursor Cursor
	// saved holds the DECSC state once per screen: index 0 is the primary
	// screen and index 1 the alternate, because xterm keeps them apart.
	saved   [2]SavedCursor
	scroll  ScrollRegion
	tabs    []bool
	modes   Modes
	charset Charset
	// scrolls counts the rows the grid has scrolled up, less the rows it has
	// scrolled down. Added to the cursor row it names the cursor's absolute
	// output row.
	scrolls int
	// altTransitions counts the successful switches between the primary and
	// alternate screens. A caller that reads output in chunks uses it to notice
	// an excursion that entered and left inside one chunk.
	altTransitions int

	// altLines is the alternate screen. It is nil until the application first
	// enters it, so a terminal that never uses the alternate screen does not
	// pay for a second grid.
	altLines   [][]Cell
	altWrapped []bool
	// savedModes is the XTSAVE store, keyed by DEC private mode number.
	savedModes map[int]bool

	// tap receives the rows the grid no longer shows, when a caller keeps a log
	// beside it. Nil, the default, is no watcher at all.
	tap Tap
}

// NewGrid returns a blank primary screen of cols by rows. Both are clamped to
// at least one.
func NewGrid(cols, rows int) *Grid {
	if cols < 1 {
		cols = 1
	}
	if rows < 1 {
		rows = 1
	}
	g := &Grid{
		cols:    cols,
		rows:    rows,
		lines:   make([][]Cell, rows),
		wrapped: make([]bool, rows),
		cursor:  Cursor{Visible: true},
		scroll:  ScrollRegion{Top: 0, Bottom: rows - 1, Left: 0, Right: cols - 1},
		tabs:    defaultTabs(cols),
		modes:   defaultModes(),
		charset: Charset{},
	}
	for y := range g.lines {
		g.lines[y] = newLine(cols, DefaultStyle())
	}
	g.saved[0] = homeSavedCursor()
	g.saved[1] = homeSavedCursor()
	return g
}

// homeSavedCursor is the state a saved cursor has before any DECSC: the home
// position, the default style and the default charset. A DECRC without a DECSC
// must land here, not on a hidden cursor at the origin.
func homeSavedCursor() SavedCursor {
	return SavedCursor{Cursor: Cursor{Visible: true}, Style: DefaultStyle()}
}

// blankLines returns rows of blank cells for the current size.
func (g *Grid) blankLines() [][]Cell {
	lines := make([][]Cell, g.rows)
	for y := range lines {
		lines[y] = newLine(g.cols, DefaultStyle())
	}
	return lines
}

// resetScrollRegion makes the whole grid the scroll region.
func (g *Grid) resetScrollRegion() {
	g.scroll = ScrollRegion{Top: 0, Bottom: g.rows - 1, Left: 0, Right: g.cols - 1}
}

// screen returns the index of the visible screen into saved.
func (g *Grid) screen() int {
	if g.modes.AltScreen {
		return 1
	}
	return 0
}

// newLine returns a row of cols blank cells.
func newLine(cols int, st Style) []Cell {
	line := make([]Cell, cols)
	for x := range line {
		line[x] = blankCell(st)
	}
	return line
}

// defaultTabs places a tab stop every defaultTabWidth columns.
func defaultTabs(cols int) []bool {
	tabs := make([]bool, cols)
	for x := defaultTabWidth; x < cols; x += defaultTabWidth {
		tabs[x] = true
	}
	return tabs
}

// Size returns the grid's width and height in cells.
func (g *Grid) Size() (cols, rows int) {
	return g.cols, g.rows
}

// Cell returns the cell that covers column x of row y. A continuation slot
// resolves to the wide cell it belongs to, so a caller never sees half a
// cluster. Out of range coordinates return a blank cell.
func (g *Grid) Cell(x, y int) Cell {
	if x < 0 || x >= g.cols || y < 0 || y >= g.rows {
		return blankCell(DefaultStyle())
	}
	line := g.lines[y]
	for x > 0 && line[x].Width == WidthContinuation {
		x--
	}
	return line[x]
}

// Next returns the column after the cluster covering x. A caller walking a row
// skips a wide cell's continuation with this.
func (g *Grid) Next(x, y int) int {
	if x < 0 || x >= g.cols || y < 0 || y >= g.rows {
		return x + 1
	}
	// Walk back to the cluster's first slot, so x on a continuation advances
	// past the whole cluster too.
	for x > 0 && g.lines[y][x].Width == WidthContinuation {
		x--
	}
	c := g.lines[y][x]
	if c.Width < WidthNormal {
		return x + 1
	}
	return x + int(c.Width)
}

// Text returns row y as plain text, with each cluster written once and trailing
// blanks trimmed. Continuation slots are not written, so a wide cell appears
// once.
func (g *Grid) Text(y int) string {
	if y < 0 || y >= g.rows {
		return ""
	}
	line := g.lines[y]
	buf := make([]byte, 0, g.cols)
	end := 0
	for x := 0; x < g.cols; x = g.Next(x, y) {
		c := line[x]
		if c.IsContinuation() {
			continue
		}
		if !c.IsBlank() {
			end = len(buf) + len(c.Content)
		}
		buf = append(buf, c.Content...)
	}
	return string(buf[:end])
}

// Write stores c at column x of row y.
//
// A wide cell takes the slot to its right as its continuation. A write that
// lands on a continuation blanks the wide cell that owns it, because half a
// cluster is never valid. A wide cell with no room at the right edge is stored
// as a normal cell, so the cluster is not lost.
func (g *Grid) Write(x, y int, c Cell) {
	if x < 0 || x >= g.cols || y < 0 || y >= g.rows {
		return
	}
	line := g.lines[y]
	blank := blankCell(DefaultStyle())

	// A continuation written directly is not a cluster.
	if c.Width == WidthContinuation {
		c = blank
	}

	// Blank the wide cell x is the continuation of.
	if line[x].Width == WidthContinuation && x > 0 {
		line[x-1] = blank
	}
	// Blank a wide cell to the left that lost its continuation to this write.
	if x > 0 && line[x-1].Width == WidthWide {
		line[x-1] = blank
	}
	// Blank the continuation of the wide cell this write replaces.
	if line[x].Width == WidthWide && x+1 < g.cols && line[x+1].Width == WidthContinuation {
		line[x+1] = blank
	}

	if c.Width == WidthWide && x+1 < g.cols {
		// Blank a wide cell at x+1 and its continuation before taking both
		// slots.
		if line[x+1].Width == WidthWide && x+2 < g.cols && line[x+2].Width == WidthContinuation {
			line[x+2] = blank
		}
		line[x] = c
		line[x+1] = Continuation()
		return
	}

	if c.Width == WidthWide {
		c.Width = WidthNormal
	}
	line[x] = c
}

// Erase blanks column x of row y. A wide cell loses both slots.
func (g *Grid) Erase(x, y int) {
	g.Write(x, y, blankCell(DefaultStyle()))
}

// repairLine blanks every half cluster in row y: a continuation with no wide
// cell to its left and a wide cell with no continuation to its right.
func (g *Grid) repairLine(y int) {
	line := g.lines[y]
	blank := blankCell(DefaultStyle())
	for x := 0; x < g.cols; x++ {
		switch line[x].Width {
		case WidthContinuation:
			if x == 0 || line[x-1].Width != WidthWide {
				line[x] = blank
			}
		case WidthWide:
			if x+1 >= g.cols || line[x+1].Width != WidthContinuation {
				line[x] = blank
			}
		}
	}
}

// clamp folds v into the inclusive range lo to hi.
func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
