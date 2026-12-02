package vt

// This file owns reading the state out of a terminal into a snapshot.

// Snapshot returns the terminal's visible state.
func (t *Term) Snapshot() *Snapshot {
	g := t.grid
	styles := newSnapshotStyles()
	s := &Snapshot{
		Version: SnapshotVersion,
		Cols:    g.cols,
		Rows:    g.rows,
		Lines:   make([]SnapshotRow, g.rows),
		Cursor:  snapshotCursor(g.cursor),
		Modes:   g.modes,
		Scroll: SnapshotScroll{
			Top: g.scroll.Top, Bottom: g.scroll.Bottom,
			Left: g.scroll.Left, Right: g.scroll.Right,
		},
		Charset: snapshotCharset(g.charset),
		Parser:  snapshotParser(t.parser),
		State:   snapshotState(t),
	}
	for y := range g.lines {
		s.Lines[y] = snapshotRow(g, y, styles)
	}
	if len(styles.list) > 1 {
		s.Styles = styles.list
	}
	s.Tabs = snapshotTabs(g)
	for i := range g.saved {
		s.Saved[i] = snapshotSaved(g.saved[i])
	}
	s.SavedModes = copyBoolMap(g.savedModes)
	s.State.Colors = encodeColors(t.colors)
	s.State.DecModeState = copyBoolMap(t.decModeStates)
	s.State.AnsiModeState = copyBoolMap(t.ansiModeStates)
	return s
}

// snapshotStyles tables the styles a snapshot carries. Index 0 is the default
// style, so a screen that repeats one style carries it once.
type snapshotStyles struct {
	list  []SnapshotStyle
	index map[SnapshotStyle]uint16
}

// newSnapshotStyles returns a table holding the default style at index 0.
func newSnapshotStyles() *snapshotStyles {
	first := encodeStyle(DefaultStyle())
	return &snapshotStyles{
		list:  []SnapshotStyle{first},
		index: map[SnapshotStyle]uint16{first: 0},
	}
}

// of returns the index of st, adding it to the table when it is new.
func (ss *snapshotStyles) of(st Style) uint16 {
	coded := encodeStyle(st)
	if i, ok := ss.index[coded]; ok {
		return i
	}
	i := uint16(len(ss.list))
	ss.list = append(ss.list, coded)
	ss.index[coded] = i
	return i
}

// snapshotRow encodes one row: its wrap mark, and the cells up to the last one
// that paints or carries state.
func snapshotRow(g *Grid, y int, styles *snapshotStyles) SnapshotRow {
	line := g.lines[y]
	n := len(line)
	for n > 0 && isDefaultBlank(line[n-1]) {
		n--
	}
	row := SnapshotRow{Wrapped: g.wrapped[y]}
	if n == 0 {
		return row
	}
	row.Cells = make([]SnapshotCell, n)
	for x := range row.Cells {
		row.Cells[x] = newSnapshotCell(line[x], styles.of(line[x].Style))
	}
	return row
}

// snapshotState encodes the terminal state outside the grid.
func snapshotState(t *Term) SnapshotState {
	return SnapshotState{
		Style:        encodeStyle(t.style),
		Protection:   encodeProtection(t.protection),
		Level:        t.level,
		IconTitle:    t.iconTitle,
		WindowTitle:  t.windowTitle,
		Link:         t.link,
		Clipboard:    t.clipboard,
		Status:       t.status,
		CursorStyle:  t.cursorStyle,
		ScreenLines:  t.screenLines,
		StatusType:   t.statusType,
		ActiveStatus: t.activeStatus,
		ChangeExtent: t.changeExtent,
		LocalFuncs:   t.localFuncs,
		LocalKeys:    t.localKeys,
		ModifierKeys: t.modifierKeys,
		LinesPerPage: t.linesPerPage,
		SevenBit:     t.sevenBit,
		Mark:         t.mark,
		PromptPos:    t.promptPos,
		PromptSet:    t.promptSet,
		StartPos:     t.startPos,
		StartSet:     t.startSet,
		EndPos:       t.endPos,
		EndSet:       t.endSet,
		EndCode:      t.endCode,
		EndCodeSet:   t.endCodeSet,
		CodedEndPos:  t.codedEndPos,
		CodedEndCode: t.codedEndCode,
		CodedEndSet:  t.codedEndSet,
		StreamPos:    t.streamPos,
	}
}

// snapshotParser encodes the byte state machine's pending state, so a sequence
// split across a chunk boundary resumes where it stopped.
func snapshotParser(p parser) SnapshotParser {
	return SnapshotParser{
		State:       p.state,
		Cluster:     cloneBytes(p.cluster),
		Pending:     cloneBytes(p.pending),
		Esc:         cloneBytes(p.esc),
		Seq:         cloneBytes(p.seq),
		Str:         cloneBytes(p.str),
		CharsetSlot: p.charsetSlot,
		StrStart:    p.strStart,
	}
}

// snapshotCursor encodes a cursor and its pending wrap.
func snapshotCursor(c Cursor) SnapshotCursor {
	return SnapshotCursor(c)
}

// snapshotCharset encodes the G0/G1 designation and the active GL.
func snapshotCharset(c Charset) SnapshotCharset {
	return SnapshotCharset(c)
}

// snapshotSaved encodes one DECSC slot.
func snapshotSaved(sc SavedCursor) SnapshotSaved {
	return SnapshotSaved{
		Cursor:     snapshotCursor(sc.Cursor),
		Style:      encodeStyle(sc.Style),
		Charset:    snapshotCharset(sc.Charset),
		Origin:     sc.Origin,
		Protection: encodeProtection(sc.Protection),
	}
}

// snapshotTabs lists the columns that carry a tab stop.
func snapshotTabs(g *Grid) []int {
	var tabs []int
	for x, on := range g.tabs {
		if on {
			tabs = append(tabs, x)
		}
	}
	return tabs
}

// copyBoolMap copies a mode map, nil when it is empty.
func copyBoolMap(m map[int]bool) map[int]bool {
	if len(m) == 0 {
		return nil
	}
	out := make(map[int]bool, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// encodeColors packs a colour map, nil when it is empty.
func encodeColors(m map[int]Color) map[int]uint32 {
	if len(m) == 0 {
		return nil
	}
	out := make(map[int]uint32, len(m))
	for k, v := range m {
		out[k] = encodeColor(v)
	}
	return out
}
