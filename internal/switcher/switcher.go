package switcher

import (
	"strings"

	"dm/internal/layout"
	"dm/internal/rail"
	"dm/internal/ui"
	"dm/internal/wire"
)

// The preview band's share of the body, in percent, and the bounds
// ResizePreview keeps it in.
const (
	previewRatioDefault = 60
	previewRatioMin     = 20
	previewRatioMax     = 85
)

// A float smaller than this hides the preview band, so the table still works
// when the dashboard is drawn on a small screen.
const (
	previewMinRows = 10
	previewMinCols = 60
)

// Switcher is the dashboard's model: one row per pane in the snapshot, the rows
// the query keeps, the selection, the ordering, the preview band's size and
// scroll, and the preview request with the lines it got back. Drawing and key
// handling live elsewhere; this file is the model that answers them.
type Switcher struct {
	Rect layout.Rect

	// scrCols and scrRows are the screen the dashboard is drawn on, and full is
	// its shape: the whole screen, or the palette rect centred over the panes.
	// The rect is derived from all three, so a resize and a shape change land
	// in one place.
	scrCols int
	scrRows int
	full    bool

	// all is the snapshot's pane list, and rows are the panes the query keeps
	// in the sort mode's order. vp is the window over rows, so a redraw does
	// not jump; its selection is the Search's cursor.
	all  []wire.AllPane
	rows []wire.AllPane
	vp   ui.Viewport

	// Search is the filter's query: the draft, the rows of the snapshot it
	// keeps and the selected row among them. The filter flag says whether the
	// query is live. A query only filters while the dashboard is in filter
	// mode, because outside it every letter is a key. Leaving the mode drops
	// the query with it, so the table shows every pane again the moment the
	// letters are keys again.
	Search ui.Search
	filter bool

	mode      SortMode
	ratio     int
	offset    int
	previewOn bool
	// peekDown is the preview band's orientation: under the table (the
	// default) or beside it on the right.
	peekDown bool

	// shelf is the index in rows of the first shelved row, -1 when no row is
	// shelved. rebuild keeps it, so the painter never scans the list.
	shelf int

	// asks is the set of panes the snapshot lists a question on, so a row can
	// lead its agent cell with the ask mark.
	asks map[string]bool

	// The preview request: whether one is outstanding, the newest request id,
	// the pane it asked for, and the lines the server sent for it.
	asked bool
	req   int
	pane  string
	lines []string
}

// NewSwitcher opens the dashboard over a snapshot. It takes the whole screen
// by default; SetFullScreen makes it a palette. rect seeds the geometry for a
// caller that has no snapshot yet, and the snapshot's size wins once there is
// one.
func NewSwitcher(rect layout.Rect, snap *wire.Snapshot) *Switcher {
	s := &Switcher{
		Rect: rect, vp: ui.Viewport{Sel: -1}, ratio: previewRatioDefault,
		previewOn: true, peekDown: true, shelf: -1, full: true,
	}
	s.Sync(snap)
	return s
}

// SetFullScreen chooses the dashboard's shape: the whole screen, or the palette
// rect centred over the panes. It re-derives the rect from the screen the
// dashboard was last synced with.
func (s *Switcher) SetFullScreen(on bool) {
	s.full = on
	s.place()
}

// place derives the rect from the screen and the shape. A screen of no size
// leaves the rect as the caller seeded it.
func (s *Switcher) place() {
	if s.scrCols < 1 || s.scrRows < 1 {
		return
	}
	if s.full {
		s.Rect = layout.Rect{W: s.scrCols, H: s.scrRows}
		return
	}
	s.Rect = PaletteRect(s.scrCols, s.scrRows)
}

// Sync rebuilds the rows after a snapshot. The selection stays on its own pane
// when that pane survives, and falls back to the nearest row when it is gone. A
// preview of a pane that is gone is stale, so its request and lines go with it.
//
// A snapshot whose size differs moves the rect with it, in whichever shape the
// dashboard has: a grow and a shrink both land here, and the painter keeps its
// clamp only as a guard.
func (s *Switcher) Sync(snap *wire.Snapshot) {
	s.all = s.all[:0]
	if snap != nil {
		if snap.Cols != s.scrCols || snap.Rows != s.scrRows {
			s.scrCols, s.scrRows = snap.Cols, snap.Rows
			s.place()
		}
		s.all = append(s.all, snap.All...)
	}
	s.asks = askPanes(snap)
	if s.asked && !s.hasPane(s.pane) {
		s.asked, s.pane, s.lines, s.offset = false, "", nil, 0
	}
	prev := s.Target()
	s.rebuild(s.Search.Cursor, prev)
}

// Filtering reports whether the dashboard is in filter mode, where every
// printable key edits the query instead of acting on the table.
func (s *Switcher) Filtering() bool {
	return s.filter
}

// StartFilter enters filter mode and keeps the table as it is. The query starts
// empty, so the first keystroke in the mode narrows a full table.
func (s *Switcher) StartFilter() {
	if s.filter {
		return
	}
	s.filter = true
	if !s.Search.Input.Empty() {
		s.Search.Input.SetValue("")
		s.refilter()
	}
}

// StopFilter leaves filter mode and drops the query with it, so the table shows
// every pane again. A query outliving the mode would hide rows while the
// letters stopped being text.
func (s *Switcher) StopFilter() {
	if !s.filter {
		return
	}
	s.filter = false
	if s.Search.Input.Empty() {
		return
	}
	s.Search.Input.SetValue("")
	s.refilter()
}

// AppendText adds a rune to the query and reselects the best match. Text
// outside filter mode is ignored: there the letters are keys.
func (s *Switcher) AppendText(r rune) {
	if !s.filter {
		return
	}
	s.Search.Input.InsertRune(r)
	s.refilter()
}

// Backspace removes the query's last rune and reselects.
func (s *Switcher) Backspace() {
	if !s.filter || s.Search.Input.Empty() {
		return
	}
	s.Search.Input.Backspace()
	s.refilter()
}

// DeleteWord removes the query's word before the caret and reselects.
func (s *Switcher) DeleteWord() {
	if !s.filter || s.Search.Input.Empty() {
		return
	}
	s.Search.Input.DeleteWord()
	s.refilter()
}

// ClearQuery empties the query and reselects. The table stays in the mode it is
// in, so the next keystroke is still a letter of the query.
func (s *Switcher) ClearQuery() {
	if !s.filter || s.Search.Input.Empty() {
		return
	}
	s.Search.Input.SetValue("")
	s.refilter()
}

// Query is the query as a lower-case string to match against.
func (s *Switcher) Query() string {
	return strings.ToLower(s.Search.Input.String())
}

// RowCount is how many panes the query keeps.
func (s *Switcher) RowCount() int {
	return len(s.rows)
}

// ShelfStart is the index in the pane rows of the first shelved row, -1 when no
// shelved row is in the list. Shelved rows sort after every live pane, so it is
// also where the drawer inserts the shelf section header. The header is not a
// pane row, which is why the index counts panes only.
func (s *Switcher) ShelfStart() int {
	return s.shelf
}

// Move steps the selection d rows and stops at either end of the table. The
// painter keeps the window on the cursor at the next draw, so the ends hold
// without a wrap.
func (s *Switcher) Move(d int) {
	s.Search.SetCursor(s.Search.Cursor + d)
}

// Jump selects the n'th row, numbered from one the way the 1-9 keys are, and
// reports whether that row exists.
func (s *Switcher) Jump(n int) bool {
	if n < 1 || n > len(s.rows) {
		return false
	}
	s.Search.SetCursor(n - 1)
	return true
}

// Selected is the highlighted pane row. It is always a rail.Pane item built
// from the AllPane, so a caller that reads Kind and Pane keeps working.
func (s *Switcher) Selected() (rail.RailItem, bool) {
	cur := s.Search.Cursor
	if cur < 0 || cur >= len(s.rows) {
		return rail.RailItem{}, false
	}
	return paneItem(s.rows[cur]), true
}

// Target is the pane id of the selected row, or empty when nothing is selected.
func (s *Switcher) Target() string {
	cur := s.Search.Cursor
	if cur < 0 || cur >= len(s.rows) {
		return ""
	}
	return s.rows[cur].ID
}

// SortMode is the table's current ordering.
func (s *Switcher) SortMode() SortMode {
	return s.mode
}

// CycleSort moves to the next ordering, keeps the selected pane selected, and
// returns the mode it landed on.
func (s *Switcher) CycleSort() SortMode {
	s.SetSort(s.mode.nextSort())
	return s.mode
}

// SetSort switches the ordering, rebuilds the rows in it and keeps the selected
// pane selected. The client calls it with the mode the config saved.
func (s *Switcher) SetSort(mode SortMode) {
	s.mode = mode
	prev := s.Target()
	s.rebuild(s.Search.Cursor, prev)
}

// PreviewRatio is the preview band's share of the body, in percent.
func (s *Switcher) PreviewRatio() int {
	return s.ratio
}

// ResizePreview widens or narrows the preview band by d percent, clamps it to
// its bounds, and returns the ratio it kept.
func (s *Switcher) ResizePreview(d int) int {
	s.ratio = clampPreviewRatio(s.ratio + d)
	return s.ratio
}

// SetPreviewShare applies the configured starting share of the body, in
// percent. Zero opens the dashboard on the table alone and leaves the peek key
// to show the band at its default share. A share inside the bounds is kept; one
// outside them is clamped into them.
func (s *Switcher) SetPreviewShare(pct int) {
	if pct <= 0 {
		s.previewOn = false
		return
	}
	s.previewOn = true
	s.ratio = clampPreviewRatio(pct)
}

// clampPreviewRatio holds the band's share between its bounds.
func clampPreviewRatio(pct int) int {
	if pct < previewRatioMin {
		return previewRatioMin
	}
	if pct > previewRatioMax {
		return previewRatioMax
	}
	return pct
}

// PreviewOn reports whether the preview band is visible: toggled on and with a
// float big enough to hold a table beside it.
func (s *Switcher) PreviewOn() bool {
	return s.previewOn && s.previewFits()
}

// TogglePreview turns the band on or off for the peek key and reports the new
// state.
func (s *Switcher) TogglePreview() bool {
	s.previewOn = !s.previewOn
	return s.previewOn
}

// SetPeekDown chooses the preview band's orientation: under the table when on,
// beside it on the right when off. A body too short for both drops the band
// either way.
func (s *Switcher) SetPeekDown(on bool) {
	s.peekDown = on
}

// PeekDown reports whether the band sits under the table rather than beside it.
func (s *Switcher) PeekDown() bool {
	return s.peekDown
}

// PreviewOffset is how many rows the preview is scrolled up from the bottom of
// its content. It is zero at the newest row.
func (s *Switcher) PreviewOffset() int {
	return s.offset
}

// ScrollPreview moves the preview d rows, positive toward older rows, and
// clamps it between the newest row and the oldest one the read lines hold.
func (s *Switcher) ScrollPreview(d int) int {
	max := len(s.lines) - s.previewRows()
	if max < 0 {
		max = 0
	}
	s.offset += d
	if s.offset < 0 {
		s.offset = 0
	}
	if s.offset > max {
		s.offset = max
	}
	return s.offset
}

// PreviewLines are the lines the server sent for the selected pane.
func (s *Switcher) PreviewLines() []string {
	return s.lines
}

// SetPreview records a preview request for a pane and drops the lines of the
// request before it, so a stale screen is never drawn. A new pane starts at the
// newest row of its screen.
func (s *Switcher) SetPreview(id int, pane string) {
	if pane != s.pane {
		s.offset = 0
	}
	s.asked, s.req, s.pane, s.lines = true, id, pane, nil
}

// PreviewDue reports whether the selected pane is not the one asked for, so the
// caller should ask again.
func (s *Switcher) PreviewDue() bool {
	id := s.Target()
	if id == "" {
		return false
	}
	return !s.asked || id != s.pane
}

// AcceptPreview takes the lines for the newest request and reports whether it
// did. A reply to an older request is refused.
func (s *Switcher) AcceptPreview(id int, lines []string) bool {
	if !s.asked || id != s.req {
		return false
	}
	s.lines = lines
	return true
}

// refilter rebuilds the rows after a query edit and lands the selection on the
// best match, so a typed query shows the nearest of its hits.
func (s *Switcher) refilter() {
	s.vp.Off = 0
	s.rebuild(s.Search.Cursor, "")
}

// rebuild filters and sorts the rows, then takes a selection: keep is the pane
// id to hold when it survives, and old is the row index the reselect measured
// from when it does not.
func (s *Switcher) rebuild(old int, keep string) {
	q := s.Query()
	s.Search.Refilter(len(s.all), func(i int) bool {
		_, ok := matchPane(s.all[i], q)
		return ok
	})
	s.sortRows()
	s.rows = s.rows[:0]
	for _, i := range s.Search.Matches {
		s.rows = append(s.rows, s.all[i])
	}
	s.shelf = shelfRow(s.rows)
	if keep != "" {
		for i, p := range s.rows {
			if p.ID == keep {
				s.Search.SetCursor(i)
				return
			}
		}
	}
	s.Search.SetCursor(s.pick(old))
}

// hasPane reports whether a pane is still in the snapshot.
func (s *Switcher) hasPane(id string) bool {
	if id == "" {
		return false
	}
	for _, p := range s.all {
		if p.ID == id {
			return true
		}
	}
	return false
}

// previewFits reports whether the float has room for a table and a preview
// band side by side.
func (s *Switcher) previewFits() bool {
	return s.Rect.W >= previewMinCols && s.Rect.H >= previewMinRows
}

// bodyRows is how many rows the float's body holds: the box, the query row, the
// header and the footer taken out. A float that has not been measured has none.
func (s *Switcher) bodyRows() int {
	if s.Rect.H < 6 {
		return 0
	}
	return s.Rect.H - 5
}

// previewRows is how many rows the preview band holds in either orientation:
// the whole body beside the table, its share of the body under it. A scroll
// clamps to it, so the model never agrees with a band the painter did not draw.
func (s *Switcher) previewRows() int {
	body := s.bodyRows()
	if body <= 0 {
		return 0
	}
	if s.peekDown {
		return downBandRows(body, s.ratio)
	}
	return body
}

// downBandRows is the height of the band under the table in a body of h rows:
// the ratio's share, clamped so the table keeps three rows above the rule and
// the band keeps three below it. A body too short for both holds no band.
func downBandRows(h, ratio int) int {
	const tableFloor, bandFloor = 3, 3
	if h < tableFloor+bandFloor+1 {
		return 0
	}
	band := h * ratio / 100
	if band < bandFloor {
		band = bandFloor
	}
	if max := h - tableFloor - 1; band > max {
		band = max
	}
	return band
}
