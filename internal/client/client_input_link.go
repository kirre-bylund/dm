package client

import (
	"dm/internal/vt"
	"dm/internal/wire"
	"regexp"
	"strings"
)

// liveToTall is the row offset from the live screen to the tall terminal the
// scrollback is drawn from. The tall terminal ends with the live screen's
// rows, so live row r is tall row r+liveToTall.
func (t *tui) liveToTall(p *wire.PaneInfo) int {
	if t.scrollVT == nil {
		return 0
	}
	_, rows := t.scrollVT.Grid().Size()
	return rows - p.Rect.H
}

// selToScroll moves a live selection onto the tall terminal the scrollback is
// drawn from. It does nothing once the selection is already there.
func (t *tui) selToScroll(p *wire.PaneInfo) {
	s := t.selText
	if s == nil || s.pane != p.ID || s.src != selLive || t.scrollVT == nil {
		return
	}
	off := t.liveToTall(p) * p.Rect.W
	s.anchor += off
	s.focus += off
	s.src = selScroll
}

// selScrollBy scrolls the pane's scrollback while a selection drag is held and
// moves the focus with the rows under the pointer. It reports false when the
// ring has not landed yet.
func (t *tui) selScrollBy(p *wire.PaneInfo, n int) bool {
	s := t.selText
	if s == nil || s.pane != p.ID || t.scroll != p.ID || t.scrollVT == nil {
		return false
	}
	t.selToScroll(p)
	moved := t.scrollDrag(n)
	s.focus -= moved * p.Rect.W
	if moved != 0 {
		s.moved = true
	}
	t.dirty = true
	return true
}

// scrollDrag scrolls the scrollback by n rows and keeps it open at offset 0,
// so a selection stays anchored to the tall terminal until the button comes
// up. It returns the rows the view actually moved.
func (t *tui) scrollDrag(n int) int {
	if t.scrollVT == nil {
		return 0
	}
	before := t.offset
	t.offset += n
	if t.offset < 0 {
		t.offset = 0
	}
	if t.offset > t.maxOff {
		t.offset = t.maxOff
	}
	t.dirty = true
	return t.offset - before
}

// wheelSelect scrolls the pane's scrollback while a selection drag is held.
// The focus moves with the rows under the pointer, so a wheel turn past the
// pane's edge keeps selecting older rows. An alternate-screen pane has no
// scrollback: the focus stays clamped and the toast says why.
func (t *tui) wheelSelect(p *wire.PaneInfo, n int) {
	s := t.selText
	if s == nil {
		return
	}
	if p.Alt {
		t.notify(altScrollRefusal)
		return
	}
	if t.scroll != p.ID {
		t.startScroll(p)
	}
	if !t.selScrollBy(p, n) {
		s.pending += n
	}
}

// urlPattern matches an http or https URL on one row. It stops at whitespace
// or a character that commonly delimits a URL in prose.
var urlPattern = regexp.MustCompile(`https?://[^\s"'<>()\[\]{}]+`)

// rowText reads one row of term as text. Trailing blanks go.
func rowText(term *vt.Term, w, row int) string {
	if term == nil || w < 1 {
		return ""
	}
	g := term.Grid()
	cols, rows := g.Size()
	if row < 0 || row >= rows {
		return ""
	}
	var b strings.Builder
	for x := 0; x < w && x < cols; {
		c := g.Cell(x, row)
		content := c.Content
		if content == "" {
			content = " "
		}
		b.WriteString(content)
		next := g.Next(x, row)
		if next <= x {
			next = x + 1
		}
		x = next
	}
	return strings.TrimRight(b.String(), " ")
}

// openableLink reports whether dm opens link. Only http and https, the schemes
// urlPattern accepts: an app names an OSC 8 target, so a file or a handler
// scheme would hand the opener something dm never shows.
func openableLink(link string) bool {
	l := strings.ToLower(link)
	return strings.HasPrefix(l, "http://") || strings.HasPrefix(l, "https://")
}

// linkAtRow returns the OSC 8 hyperlink the cell at x carries, and the cell
// range of the run that shares it. An app that prints a link as a label, a
// markdown link for one, leaves the URL only in the hyperlink, so the row text
// never holds it.
func linkAtRow(term *vt.Term, w, row, x int) (string, *selRange) {
	if term == nil || w < 1 || x < 0 || x >= w {
		return "", nil
	}
	g := term.Grid()
	cols, rows := g.Size()
	if row < 0 || row >= rows || x >= cols {
		return "", nil
	}
	link := g.Cell(x, row).Link
	if !openableLink(link) {
		return "", nil
	}
	lo, hi := x, x
	for lo > 0 && g.Cell(lo-1, row).Link == link {
		lo--
	}
	for hi+1 < w && hi+1 < cols && g.Cell(hi+1, row).Link == link {
		hi++
	}
	return link, &selRange{lo: lo, hi: hi}
}

// urlAtRow returns the URL in row of vt whose cell range covers x. The row is
// read as text and matched against urlPattern. A cell that carries no URL in
// its text falls back to the OSC 8 hyperlink the cell names. Cells are treated
// one per rune, which holds for the ASCII URLs this matches.
func urlAtRow(term *vt.Term, w, row, x int) string {
	text := rowText(term, w, row)
	for _, loc := range urlPattern.FindAllStringIndex(text, -1) {
		start := len([]rune(text[:loc[0]]))
		end := start + len([]rune(text[loc[0]:loc[1]])) - 1
		if x >= start && x <= end {
			return strings.TrimRight(text[loc[0]:loc[1]], ".,;:!?")
		}
	}
	link, _ := linkAtRow(term, w, row, x)
	return link
}

// urlMatchAtRow returns the URL in row of vt whose cell range covers x and the
// cell range itself. The row is read as text and matched against urlPattern. A
// cell that carries no URL in its text falls back to the OSC 8 hyperlink the
// cell names, with the run of cells that shares it. Cells are treated one per
// rune, which holds for the ASCII URLs this matches.
func urlMatchAtRow(term *vt.Term, w, row, x int) (string, *selRange) {
	text := rowText(term, w, row)
	for _, loc := range urlPattern.FindAllStringIndex(text, -1) {
		start := len([]rune(text[:loc[0]]))
		url := strings.TrimRight(text[loc[0]:loc[1]], ".,;:!?")
		end := start + len([]rune(url)) - 1
		if x >= start && x <= end {
			return url, &selRange{lo: start, hi: end}
		}
	}
	return linkAtRow(term, w, row, x)
}

// paneHoverAt resolves the point in pane p to the URL range under it, or nil.
// The range is row-major in the pane's screen-local cells. The live VT is read,
// or the scrollback view when the pane is scrolled.
func (t *tui) paneHoverAt(p *wire.PaneInfo, x, y int) *linkHover {
	if p == nil {
		return nil
	}
	c, ok := cellAt(p, x, y)
	if !ok {
		return nil
	}
	term := t.vts[p.ID]
	row := c.y
	if t.scroll == p.ID && t.scrollVT != nil {
		term = t.scrollVT
		row0, _ := scrollStart(t.scrollVT, p.Rect.H, t.offset)
		row = row0 + c.y
	}
	if term == nil {
		return nil
	}
	_, rng := urlMatchAtRow(term, p.Rect.W, row, c.x)
	if rng == nil {
		return nil
	}
	return &linkHover{
		pane: p.ID, w: p.Rect.W,
		region: selRange{lo: c.y*p.Rect.W + rng.lo, hi: c.y*p.Rect.W + rng.hi},
	}
}

// boxHoverAt resolves the point to the URL range under it in the message box
// float, or nil. The float's VT is the box's interior, so the row is local.
func (t *tui) boxHoverAt(x, y int) *linkHover {
	b := t.box
	if b == nil || b.Float == nil || b.Float.VT == nil {
		return nil
	}
	r := b.Float.Rect
	if x < r.X || x >= r.X+r.W || y < r.Y || y >= r.Y+r.H {
		return nil
	}
	cx, cy := x-r.X, y-r.Y
	_, rng := urlMatchAtRow(b.Float.VT, r.W, cy, cx)
	if rng == nil {
		return nil
	}
	return &linkHover{
		pane: "box", w: r.W,
		region: selRange{lo: cy*r.W + rng.lo, hi: cy*r.W + rng.hi},
	}
}

// updateLinkHover tracks the URL under the pointer while ctrl is held, so the
// frame can underline it. A pointer off every URL, or a released ctrl, clears
// it. The terminal reports modifiers with mouse events only, so a stationary
// pointer keeps its underline until the next event moves it.
func (t *tui) updateLinkHover(x, y int, ctrl bool) {
	var h *linkHover
	if ctrl {
		switch t.mode {
		case "box":
			h = t.boxHoverAt(x, y)
		case "":
			if p := t.paneAtBox(x, y); p != nil {
				h = t.paneHoverAt(p, x, y)
			}
		}
	}
	if h == nil && t.hover == nil {
		return
	}
	if h != nil && t.hover != nil && *h == *t.hover {
		return
	}
	t.hover = h
	t.dirty = true
}

// hoverFor returns the hover range for the pane or float of id and width w, or
// nil when the hover belongs elsewhere or was measured against another width.
func (t *tui) hoverFor(id string, w int) *selRange {
	h := t.hover
	if h == nil || h.pane != id || h.w != w {
		return nil
	}
	r := h.region
	return &r
}

// urlAt returns the URL under the point in pane p, or "" when none. The live VT
// is read, or the scrollback view when the pane is scrolled. A URL is a run of
// non-space characters starting with http:// or https://; the click must land
// inside that run.
func (t *tui) urlAt(p *wire.PaneInfo, x, y int) string {
	if p == nil {
		return ""
	}
	c, ok := cellAt(p, x, y)
	if !ok {
		return ""
	}
	term := t.vts[p.ID]
	row := c.y
	if t.scroll == p.ID && t.scrollVT != nil {
		term = t.scrollVT
		row0, _ := scrollStart(t.scrollVT, p.Rect.H, t.offset)
		row = row0 + c.y
	}
	if term == nil {
		return ""
	}
	return urlAtRow(term, p.Rect.W, row, c.x)
}
