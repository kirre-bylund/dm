package switcher

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"

	"dm/internal/cells"
	"dm/internal/hintbar"
	"dm/internal/keymap"
	"dm/internal/layout"
	"dm/internal/panel"
	"dm/internal/segment"
	"dm/internal/theme"
	"dm/internal/vt"
	"dm/internal/wire"
)

// PanePainter paints rows [row0, row0+r.H) of a pane's terminal into r. The
// switcher owns the float, not the pane painter, so the client supplies it.
type PanePainter func(buf *bytes.Buffer, term *vt.Term, r layout.Rect, row0 int)

// DrawInput is everything one draw of the dashboard needs: the buffer it writes
// to, the theme it paints in, the model, the snapshot, the terminals a preview
// can read and the pane painter the client supplies. The glyph set and the
// keymap choose what the draw prints. Every paint helper takes it first, so a
// new input does not reach through every signature.
type DrawInput struct {
	Buf    *bytes.Buffer
	Theme  theme.Theme
	Sw     *Switcher
	Snap   *wire.Snapshot
	Terms  map[string]*vt.Term
	Paint  PanePainter
	Glyphs theme.GlyphSet
	Keys   *keymap.Config
}

// DrawSwitcher writes the whole float into the input's buffer and returns the
// cell the query cursor belongs on. The cell is zero based and always inside the
// model's rect. Every row the float owns is painted, blanks included, and every
// row starts with an absolute cursor move so bandRows can address it. Nothing is
// written outside the rect and the screen is never cleared.
func DrawSwitcher(in DrawInput) (cx, cy int) {
	if in.Buf == nil || in.Sw == nil || in.Snap == nil || in.Snap.Cols < 1 || in.Snap.Rows < 1 {
		return 0, 0
	}
	in.Theme = in.Theme.For(in.Glyphs)
	l := switcherLayoutOf(in.Sw, in.Snap)
	if l.r.W < 3 || l.r.H < 3 {
		return l.r.X, l.r.Y
	}
	cols := switcherColumns(l.listW)
	panel.PaintPanel(in.Buf, panel.Box{Theme: in.Theme, Rect: l.inner, Active: true}, func(b *bytes.Buffer, _ layout.Rect) {
		// The panel paints into a buffer of its own before it clips, so the
		// interior pass writes there and the border pass writes the outer one.
		inner := in
		inner.Buf = b
		cx, cy = paintSwitcherQuery(inner, l)
		paintSwitcherHead(inner, l, cols)
		paintSwitcherBody(inner, l, cols)
		paintSwitcherFoot(inner, l)
	})
	paintSwitcherTitle(in, l)
	return cx, cy
}

// paintSwitcherTitle names the float on its top border row, on the rail ground
// and in the rail text colour.
func paintSwitcherTitle(in DrawInput, l switcherLayout) {
	title := " switch "
	if l.r.W-3 < len(title) {
		return
	}
	fmt.Fprintf(in.Buf, "\x1b[%d;%dH", l.r.Y+1, l.r.X+3)
	in.Buf.WriteString("\x1b[0m")
	in.Buf.WriteString(in.Theme.Palette.RailBG.BG())
	in.Buf.WriteString(in.Theme.Palette.RailText.FG())
	in.Buf.WriteString("\x1b[1m")
	in.Buf.WriteString(title)
	in.Buf.WriteString("\x1b[0m")
}

// switcherIdleHint is the query row's text outside filter mode. The row keeps
// its place so the table never moves, and the hint says how to start typing.
// The key is the one the switcher keymap binds to filter, so a rebind moves it.
// An unbound filter leaves the row blank rather than naming a dead key.
func switcherIdleHint(km *keymap.Config) string {
	key := ""
	if km != nil {
		key = km.Key("switcher", "filter")
	}
	if key == "" {
		return ""
	}
	return "press " + key + " to filter"
}

// paintSwitcherQuery paints the query row: "> " then the query while filter mode
// is on, a prompt otherwise, both clipped to the table. It returns one past the
// query's last cell.
func paintSwitcherQuery(in DrawInput, l switcherLayout) (cx, cy int) {
	if !l.hasRow(l.queryY) {
		return l.inner.X, l.inner.Y
	}
	pal := in.Theme.Palette
	ground, dim, text := pal.RailBG, pal.RailDim, pal.RailText
	x, y, w := l.inner.X, l.queryY, l.listW
	cy = y
	cx = x
	if w <= 0 {
		fmt.Fprintf(in.Buf, "\x1b[%d;%dH", y+1, x+1)
		in.Buf.WriteString("\x1b[0m")
		in.Buf.WriteString(ground.BG())
	} else {
		prompt := "> "
		if !in.Sw.Filtering() {
			hint := cells.Clip(switcherIdleHint(in.Keys), w)
			fmt.Fprintf(in.Buf, "\x1b[%d;%dH", y+1, x+1)
			in.Buf.WriteString("\x1b[0m")
			in.Buf.WriteString(ground.BG())
			in.Buf.WriteString(dim.FG())
			in.Buf.WriteString(hint)
			if n := w - cells.Cells(hint); n > 0 {
				in.Buf.WriteString(strings.Repeat(" ", n))
			}
			in.Buf.WriteString("\x1b[0m")
			if l.preview && !l.down {
				paintRuleCell(in, l.ruleX, y)
				paintSwitcherBlankRow(in, y, l.prevX, l.prevW)
			}
			return x, cy
		}
		q := cells.Clip(in.Sw.Search.Input.String(), w-len(prompt))
		fmt.Fprintf(in.Buf, "\x1b[%d;%dH", y+1, x+1)
		in.Buf.WriteString("\x1b[0m")
		in.Buf.WriteString(ground.BG())
		in.Buf.WriteString(dim.FG())
		in.Buf.WriteString(prompt)
		if q != "" {
			in.Buf.WriteString("\x1b[0m")
			in.Buf.WriteString(ground.BG())
			in.Buf.WriteString(text.FG())
			in.Buf.WriteString(q)
		}
		used := len(prompt) + cells.Cells(q)
		if n := w - used; n > 0 {
			in.Buf.WriteString(strings.Repeat(" ", n))
		}
		in.Buf.WriteString("\x1b[0m")
		cx = x + used
	}
	// The cell is one past the query's last cell, clamped inside the row.
	maxX := x + l.listW - 1
	if cx > maxX {
		cx = maxX
	}
	if cx < x {
		cx = x
	}
	// The columns right of the table still belong to this row, so paint them:
	// the rule keeps the split visible and the preview stays blank. A band
	// under the table owns no columns here, so the row is already whole.
	if l.preview && !l.down {
		paintRuleCell(in, l.ruleX, y)
		fmt.Fprintf(in.Buf, "\x1b[%d;%dH", y+1, l.prevX+1)
		in.Buf.WriteString("\x1b[0m")
		in.Buf.WriteString(ground.BG())
		in.Buf.WriteString(strings.Repeat(" ", l.prevW))
		in.Buf.WriteString("\x1b[0m")
	}
	return cx, cy
}

// switcherHints is the footer's key hints in the order they are worth cells,
// each naming the key the switcher keymap binds to its action. A hint whose
// action the config leaves unbound carries no key and drops out whole. The bar
// fits the list and drops whole hints from the tail, so a narrow float loses
// the scroll reminder before it loses the jump keys.
func switcherHints(km *keymap.Config) []hintbar.Hint {
	key := func(action string) string {
		if km == nil {
			return ""
		}
		return km.Key("switcher", action)
	}
	return []hintbar.Hint{
		{Keys: []string{key("pick")}, Label: "pick"},
		{Keys: []string{key("close-esc")}, Label: "close"},
		{Keys: []string{jumpSpan(km)}, Label: "jump"},
		{Keys: []string{key("copy-pane-id")}, Label: "copy id"},
		{Keys: []string{key("diff")}, Label: "diff"},
		{Keys: []string{key("filter")}, Label: "filter"},
		{Keys: []string{key("sort")}, Label: "sort"},
		{Keys: []string{key("peek")}, Label: "peek"},
		{Keys: []string{key("preview-bigger"), key("preview-smaller")}, Label: "size"},
		{Keys: []string{key("preview-up"), key("preview-down")}, Label: "scroll"},
		{Keys: []string{key("diff-split")}, Label: "diff split"},
	}
}

// jumpSpan names the digit range the jump keys occupy: the mode binds one key
// per digit, so the hint names the span from the first pick key to the last.
// Either key unbound leaves no span to name.
func jumpSpan(km *keymap.Config) string {
	if km == nil {
		return ""
	}
	first, last := km.Key("switcher", "pick-1"), km.Key("switcher", "pick-9")
	if first == "" || last == "" {
		return ""
	}
	return first + "-" + last
}

// paintSwitcherFoot paints the hint row at the bottom of the box: one hintbar
// row on the rail background, the hints on the left and the ordering with the
// preview's share pinned at the right edge. The row carries no band; the caps
// are the only filled cells.
func paintSwitcherFoot(in DrawInput, l switcherLayout) {
	if l.footY <= l.queryY || !l.hasRow(l.footY) || l.inner.W <= 0 {
		return
	}
	pal := in.Theme.Palette
	bar := hintbar.Bar{Hints: switcherHints(in.Keys)}
	if right := in.Sw.mode.String(); right != "" || in.Sw.PreviewOn() {
		if in.Sw.PreviewOn() {
			right += " " + strconv.Itoa(in.Sw.ratio) + "%"
		}
		bar.Right = []segment.Seg{{Text: right, FG: pal.RailDim, BG: pal.RailBG}}
	}
	fmt.Fprintf(in.Buf, "\x1b[%d;%dH", l.footY+1, l.inner.X+1)
	in.Buf.WriteString("\x1b[0m")
	in.Buf.WriteString(pal.RailBG.BG())
	for _, seg := range bar.Segments(l.inner.W, in.Theme) {
		segment.Write(in.Buf, seg)
	}
	in.Buf.WriteString("\x1b[0m")
}

// previewRow0 is the first content row to paint for a band of h rows over n rows
// of content, scrolled up by the model's offset and clamped to the content.
func (s *Switcher) previewRow0(n, h int) int {
	if n <= 0 || h <= 0 {
		return 0
	}
	max := n - h
	if max < 0 {
		max = 0
	}
	row0 := n - h - s.offset
	if row0 > max {
		row0 = max
	}
	if row0 < 0 {
		row0 = 0
	}
	return row0
}

// paintSwitcherPreview paints the selected pane's screen into the band, bottom
// aligned and scrolled by the model's offset. A pane with a live terminal paints
// from it; otherwise the lines of the model's read reply are used. No data at
// all leaves the band blank.
func paintSwitcherPreview(in DrawInput, band layout.Rect) {
	if band.W <= 0 || band.H <= 0 {
		return
	}
	var term *vt.Term
	if id := in.Sw.Target(); id != "" {
		term = in.Terms[id]
	}
	if term != nil {
		_, n := term.Grid().Size()
		h := band.H
		if n < h {
			h = n
		}
		row0 := in.Sw.previewRow0(n, h)
		start := band.Y + band.H - h
		paintBlankRows(in, band, band.Y, start)
		if h > 0 && in.Paint != nil {
			in.Paint(in.Buf, term, layout.Rect{X: band.X, Y: start, W: band.W, H: h}, row0)
		}
		return
	}
	n := len(in.Sw.lines)
	h := band.H
	if n < h {
		h = n
	}
	row0 := in.Sw.previewRow0(n, h)
	start := band.Y + band.H - h
	paintBlankRows(in, band, band.Y, start)
	for i := 0; i < h; i++ {
		fmt.Fprintf(in.Buf, "\x1b[%d;%dH", start+i+1, band.X+1)
		in.Buf.WriteString("\x1b[0m")
		in.Buf.WriteString(in.Theme.Palette.RailBG.BG())
		in.Buf.WriteString(in.Theme.Palette.RailText.FG())
		text := cells.Clip(in.Sw.lines[row0+i], band.W)
		in.Buf.WriteString(text)
		if n := band.W - cells.Cells(text); n > 0 {
			in.Buf.WriteString(strings.Repeat(" ", n))
		}
		in.Buf.WriteString("\x1b[0m")
	}
}

// paintBlankRows paints the rows [from, to) of a band on the rail ground.
func paintBlankRows(in DrawInput, band layout.Rect, from, to int) {

	for y := from; y < to; y++ {
		if y < band.Y {
			continue
		}
		fmt.Fprintf(in.Buf, "\x1b[%d;%dH", y+1, band.X+1)
		in.Buf.WriteString("\x1b[0m")
		in.Buf.WriteString(in.Theme.Palette.RailBG.BG())
		in.Buf.WriteString(strings.Repeat(" ", band.W))
		in.Buf.WriteString("\x1b[0m")
	}
}
