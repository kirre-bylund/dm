package vt

// This file owns putting a snapshot back into a terminal.

import (
	"fmt"
)

// Restore replaces the terminal's state with s. A snapshot of another version
// or the wrong shape is refused and leaves the terminal unchanged.
func (t *Term) Restore(s *Snapshot) error {
	if s == nil {
		return fmt.Errorf("%w: nil", ErrSnapshotShape)
	}
	if err := s.validate(); err != nil {
		return err
	}
	t.grid = restoreGrid(s)
	t.parser = parser{
		state:       s.Parser.State,
		cluster:     cloneBytes(s.Parser.Cluster),
		pending:     cloneBytes(s.Parser.Pending),
		esc:         cloneBytes(s.Parser.Esc),
		seq:         cloneBytes(s.Parser.Seq),
		str:         cloneBytes(s.Parser.Str),
		charsetSlot: s.Parser.CharsetSlot,
		strStart:    s.Parser.StrStart,
	}
	restoreState(t, s)
	restoreMaps(t, s.State)
	return nil
}

// restoreGrid builds the grid a snapshot describes: the visible cells, the
// cursor, the modes, the margins, the charset, the tab stops and the saved
// cursors.
func restoreGrid(s *Snapshot) *Grid {
	g := NewGrid(s.Cols, s.Rows)
	for y := range g.lines {
		row := s.Lines[y]
		for x := 0; x < s.Cols && x < len(row.Cells); x++ {
			g.lines[y][x] = row.Cells[x].cell(s.Styles)
		}
		g.repairLine(y)
		g.wrapped[y] = row.Wrapped
	}
	g.cursor = Cursor{
		X:        clamp(s.Cursor.X, 0, s.Cols-1),
		Y:        clamp(s.Cursor.Y, 0, s.Rows-1),
		Visible:  s.Cursor.Visible,
		WrapNext: s.Cursor.WrapNext,
	}
	g.modes = s.Modes
	g.SetScrollRegion(ScrollRegion{
		Top: s.Scroll.Top, Bottom: s.Scroll.Bottom,
		Left: s.Scroll.Left, Right: s.Scroll.Right,
	})
	g.charset = Charset{G0: s.Charset.G0, G1: s.Charset.G1, GL: s.Charset.GL}
	g.tabs = make([]bool, s.Cols)
	for _, x := range s.Tabs {
		if x >= 0 && x < s.Cols {
			g.tabs[x] = true
		}
	}
	for i := range g.saved {
		sc := s.Saved[i]
		g.saved[i] = SavedCursor{
			Cursor: Cursor{
				X:        clamp(sc.Cursor.X, 0, s.Cols-1),
				Y:        clamp(sc.Cursor.Y, 0, s.Rows-1),
				Visible:  sc.Cursor.Visible,
				WrapNext: sc.Cursor.WrapNext,
			},
			Style:      sc.Style.style(),
			Charset:    Charset{G0: sc.Charset.G0, G1: sc.Charset.G1, GL: sc.Charset.GL},
			Origin:     sc.Origin,
			Protection: decodeProtection(sc.Protection),
		}
	}
	if len(s.SavedModes) > 0 {
		g.savedModes = make(map[int]bool, len(s.SavedModes))
		for k, v := range s.SavedModes {
			g.savedModes[k] = v
		}
	}
	if s.Modes.AltScreen {
		// The alternate screen is visible, so the hidden primary screen starts
		// blank. ExitAltScreen then has a grid to swap into.
		g.altLines = g.blankLines()
		g.altWrapped = make([]bool, s.Rows)
	}
	return g
}

// restoreState puts back the terminal state outside the grid: the pen,
// protection, the conformance level, the titles and the OSC 133 marks. Level
// and the page length fall back to the defaults a zero snapshot leaves out.
func restoreState(t *Term, s *Snapshot) {
	st := s.State
	t.style = st.Style.style()
	t.protection = decodeProtection(st.Protection)
	t.level = st.Level
	if t.level == 0 {
		t.level = 5
	}
	t.iconTitle = st.IconTitle
	t.windowTitle = st.WindowTitle
	t.link = st.Link
	t.clipboard = st.Clipboard
	t.status = st.Status
	t.cursorStyle = st.CursorStyle
	t.screenLines = st.ScreenLines
	if t.screenLines == 0 {
		t.screenLines = defaultScreenLines
	}
	t.statusType = st.StatusType
	t.activeStatus = st.ActiveStatus
	t.changeExtent = st.ChangeExtent
	t.localFuncs = st.LocalFuncs
	t.localKeys = st.LocalKeys
	t.modifierKeys = st.ModifierKeys
	t.linesPerPage = st.LinesPerPage
	t.sevenBit = st.SevenBit
	t.mark = st.Mark
	t.promptPos, t.promptSet = st.PromptPos, st.PromptSet
	t.startPos, t.startSet = st.StartPos, st.StartSet
	t.endPos, t.endSet = st.EndPos, st.EndSet
	t.endCode, t.endCodeSet = st.EndCode, st.EndCodeSet
	t.codedEndPos, t.codedEndCode, t.codedEndSet = st.CodedEndPos, st.CodedEndCode, st.CodedEndSet
	t.streamPos = st.StreamPos
	// markStart is where the OSC in flight began; the in-flight strStart is
	// the same offset.
	t.markStart = s.Parser.StrStart
}

// restoreMaps puts back the maps a snapshot carries: the palette overrides and
// the two mode-state tables.
func restoreMaps(t *Term, st SnapshotState) {
	t.colors = nil
	if len(st.Colors) > 0 {
		t.colors = make(map[int]Color, len(st.Colors))
		for k, v := range st.Colors {
			t.colors[k] = decodeColor(v)
		}
	}
	t.decModeStates = copyBoolMap(st.DecModeState)
	t.ansiModeStates = copyBoolMap(st.AnsiModeState)
}
