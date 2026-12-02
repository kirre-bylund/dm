package client

// The ask's paint: the box from its bands down to its key rows, split into one
// column below askWideMin and two above it.

import (
	"bytes"
	"fmt"
	"strings"

	"dm/internal/boxview"
	"dm/internal/hintbar"
	"dm/internal/keymap"
	"dm/internal/layout"
	"dm/internal/segment"
	"dm/internal/theme"
	"dm/internal/wire"
)

// fit sizes the float to the current question, capped by the screen. The
// content decides the height, so a short question reads in a short box and a
// tall one is clamped by the layout that draws it.
func (v *askView) fit(snap *wire.Snapshot, th theme.Theme) {
	// The box reserves its own floor and takes its own width, so it may stand
	// taller and wider than the message box. The screen keeps its six cells and
	// is the only limit on the rows.
	cap := boxview.BoxSize{Cols: v.maxCols()}
	roomy := boxview.BoxViewRectWith(snap, 1<<8, cap)
	r := boxview.BoxViewRectWith(snap, v.needHeight(th, roomy.W), cap)
	if r.W != roomy.W {
		// A narrower box wraps more, so the height is recounted at the width
		// the placement actually gives.
		r = boxview.BoxViewRectWith(snap, v.needHeight(th, r.W), cap)
	}
	v.float.Rect = r
	v.float.Title = v.title()
	// The keys are interior rows now, so the border is a plain rule.
	v.float.Hint = nil
}

// title is the top border: the pane the ask came from and how far through the
// questions the reader is.
func (v *askView) title() string {
	return fmt.Sprintf(" ask %s  %d/%d ", v.pane, v.q+1, len(v.ask.Questions))
}

// hint is the bottom border: every key the float takes, in the order they are
// worth cells. Send and decline carry Keep, so the two keys that end the form
// survive a narrow border; the rest drop from the tail.
func (v *askView) hint() *hintbar.Bar {
	q := v.question()
	space := "pick"
	if q.MultiSelect {
		space = "toggle"
	}
	hints := []hintbar.Hint{
		{Keys: []string{"j/k"}, Label: "move"},
		{Keys: []string{"J/K"}, Label: "detail"},
		{Keys: []string{"1-9"}, Label: "pick"},
		{Keys: []string{"space"}, Label: space},
		{Keys: []string{"t"}, Label: "type"},
	}
	if len(v.ask.Questions) > 1 {
		hints = append(hints, hintbar.Hint{Keys: []string{"tab"}, Label: "question"})
	}
	hints = append(hints, hintbar.Hint{Keys: []string{"A"}, Label: "hide"})
	if v.readOnly {
		return &hintbar.Bar{Hints: hints}
	}
	return &hintbar.Bar{Hints: append(hints,
		hintbar.Hint{Keys: []string{"n"}, Label: "note"},
		hintbar.Hint{Keys: []string{"enter"}, Label: "send", Keep: true},
		hintbar.Hint{Keys: []string{"esc"}, Label: "decline", Keep: true},
	)}
}

// askShape is the float's interior split: the option list's width and the help
// pane's. A zero rightW is one column, the narrow layout.
type askShape struct {
	leftW  int
	rightW int
}

// shape splits a width-cell interior. The help pane takes the config's share of
// the box, 60% by default, and never fewer than askContextMin cells, while the
// options keep at least askQuestionMin beside it: the detail carries the prose
// and the previews, so it takes the larger half. Below askWideMin the float
// keeps one column, so the help content folds under its option.
func (v *askView) shape(width int) askShape {
	if width < askWideMin {
		return askShape{leftW: width}
	}
	right := width * v.detailShare() / 100
	if right < askContextMin {
		right = askContextMin
	}
	if max := width - askQuestionMin - 1; right > max {
		right = max
	}
	if right < 1 {
		return askShape{leftW: width}
	}
	return askShape{leftW: width - right - 1, rightW: right}
}

// paintLine writes one row at x, y, clipped to width cells and filled to the
// width with the row's own ground.
func paintLine(b *bytes.Buffer, ln askLine, x, y, width int) {
	if width <= 0 {
		return
	}
	fmt.Fprintf(b, "\x1b[%d;%dH", y+1, x+1)
	clipped := segment.ClipSegs(ln.segs, width)
	for _, s := range clipped {
		segment.Write(b, s)
	}
	if n := width - segment.SegCells(clipped); n > 0 {
		segment.Write(b, segment.Seg{Text: strings.Repeat(" ", n), FG: ln.bg, BG: ln.bg})
	}
}

// askWrap is wrapLine as a row list: one row for text that fits, and a whole
// row for an empty block, so a blank source line keeps its height.
func askWrap(s string, width int) []string {
	if width < 1 {
		width = 1
	}
	if s == "" {
		return []string{""}
	}
	var out []string
	for _, line := range strings.Split(s, "\n") {
		out = append(out, wrapLine(line, width)...)
	}
	return out
}

// fit sizes the float to the current question, capped by the screen. The
// content decides the height, so a short question reads in a short box and a
// tall one is clamped by the layout that draws it.
func (v *askView) height(th theme.Theme, width int) int {
	if len(v.ask.Questions) == 0 {
		return 1
	}
	sh := v.shape(width)
	n := len(v.headLines(th, width)) + len(v.questionLines(th, width))
	tail := len(v.tailLines(th, width))
	list := len(v.listLines(th, sh.leftW, sh.rightW == 0))
	// room is what the floor leaves the columns once the bands, the question
	// and the closing rule have their rows. The detail may take all of it, so a
	// taller box reads more of a long description or preview before it elides.
	room := v.floor() - n - tail
	if room < list {
		room = list
	}
	if sh.rightW > 0 {
		help := len(v.helpLines(th, sh.rightW, 0))
		if help > room {
			help = room
		}
		if help > list {
			list = help
		}
	} else {
		list += len(v.previewLines(th, width, v.previewRows(th, width)))
	}
	return n + list + tail
}

// needHeight is the interior the float reserves for the whole ask: the tallest
// question, at its tallest hovered option, and never below the configured floor.
// The box is therefore one size from the first question to the last, and a
// cursor move or a tab never resizes it.
func (v *askView) needHeight(th theme.Theme, width int) int {
	if len(v.ask.Questions) == 0 {
		return v.floor()
	}
	savedQ, savedSel := v.q, append([]int(nil), v.sel...)
	savedTop := v.helpTop
	// The detail is measured from its first row, so scrolling inside it never
	// changes the height the box reserves.
	v.helpTop = 0
	defer func() { v.q, v.sel, v.helpTop = savedQ, savedSel, savedTop }()
	n := 0
	for i := range v.ask.Questions {
		v.q = i
		for j := 0; j <= len(v.ask.Questions[i].Options); j++ {
			v.sel[i] = j
			if h := v.height(th, width); h > n {
				n = h
			}
		}
	}
	if n < v.floor() {
		n = v.floor()
	}
	return n
}

// floor is the fewest interior rows the float reserves: the config's ask-rows,
// or the built-in default when the view was made without one.
func (v *askView) floor() int {
	if v.minRows > 0 {
		return v.minRows
	}
	return (*keymap.Config)(nil).AskRows()
}

// maxCols is the widest the float may stand: the config's ask-cols, or the
// built-in default when the view was made without one.
func (v *askView) maxCols() int {
	if v.cols > 0 {
		return v.cols
	}
	return (*keymap.Config)(nil).AskCols()
}

// detailShare is the share of the width the detail column takes, in percent:
// the config's ask-split, or the built-in default when the view was made
// without one.
func (v *askView) detailShare() int {
	if v.split > 0 {
		return v.split
	}
	return (*keymap.Config)(nil).AskSplit()
}

// paint draws the box: the bands and the question from the top, the closing rule
// pinned to the bottom, and the split taking every row in between. The reserved
// height therefore shows as room in the columns, not as dead rows after the
// tail, and the keys ride the border where no clamp can drop them.
func (v *askView) paint(b *bytes.Buffer, r layout.Rect, th theme.Theme) {
	if r.W < 1 || r.H < 1 || len(v.ask.Questions) == 0 {
		return
	}
	sh := v.shape(r.W)
	bottom := r.Y + r.H
	y := r.Y
	write := func(ln askLine) {
		if y < bottom {
			paintLine(b, ln, r.X, y, r.W)
		}
		y++
	}
	for _, ln := range v.headLines(th, r.W) {
		write(ln)
	}
	for _, ln := range v.questionLines(th, r.W) {
		write(ln)
	}
	tail := v.tailLines(th, r.W)
	tailY := bottom - len(tail)
	split := tailY - y
	if split < 0 {
		split = 0
	}
	if sh.rightW == 0 {
		v.paintColumn(b, r, th, y, split, sh)
	} else {
		v.paintPanes(b, r, th, y, split, sh)
	}
	for i, ln := range tail {
		if at := tailY + i; at >= 0 && at < bottom {
			paintLine(b, ln, r.X, at, r.W)
		}
	}
}

// paintColumn draws the narrow layout: the list, then the hovered option's
// preview under a rule. The list windows under the cursor when it outruns the
// room the split leaves.
func (v *askView) paintColumn(b *bytes.Buffer, r layout.Rect, th theme.Theme, y, split int, sh askShape) {
	list := v.listLines(th, sh.leftW, true)
	// The block takes what the floor leaves and never more than the split has:
	// a screen-clamped box shows fewer rows than the floor asked for.
	max := v.previewRows(th, r.W)
	if spare := split - len(list) - 2; max > spare {
		max = spare
	}
	preview := v.previewLines(th, r.W, max)
	avail := split - len(preview)
	if avail < 0 {
		avail = 0
	}
	v.scrollTo(list, avail)
	for i := 0; i < avail && v.top+i < len(list); i++ {
		paintLine(b, list[v.top+i], r.X, y+i, r.W)
	}
	at := y + avail
	for _, ln := range preview {
		if at >= y+split {
			break
		}
		paintLine(b, ln, r.X, at, r.W)
		at++
	}
}

// paintPanes draws the wide layout: the option column behind a vertical rule
// and the help pane beside it. The list windows under the cursor; the help pane
// stays on the option it reads and elides what it cannot show.
func (v *askView) paintPanes(b *bytes.Buffer, r layout.Rect, th theme.Theme, y, split int, sh askShape) {
	list := v.listLines(th, sh.leftW, false)
	help := v.helpLines(th, sh.rightW, split)
	v.scrollTo(list, split)
	for i := 0; i < split; i++ {
		at := y + i
		if at >= r.Y+r.H {
			break
		}
		if row := v.top + i; row < len(list) {
			paintLine(b, list[row], r.X, at, sh.leftW)
		} else {
			paintLine(b, askLine{bg: th.Palette.RailBG, choice: -1}, r.X, at, sh.leftW)
		}
		fmt.Fprintf(b, "\x1b[%d;%dH", at+1, r.X+sh.leftW+1)
		segment.Write(b, segment.Seg{
			Text: th.Glyphs.BorderVertical, FG: th.Palette.RailDim, BG: th.Palette.RailBG,
		})
		if i < len(help) {
			paintLine(b, help[i], r.X+sh.leftW+1, at, sh.rightW)
		} else {
			paintLine(b, askLine{bg: th.Palette.RailBG, choice: -1}, r.X+sh.leftW+1, at, sh.rightW)
		}
	}
}

// scrollTo keeps the cursor's row inside a window of h rows. The float refits
// on every key, so this only ever moves the window onto a row the content grew
// past.
func (v *askView) scrollTo(lines []askLine, h int) {
	for i, ln := range lines {
		if ln.choice >= 0 && ln.choice == v.sel[v.q] {
			if i < v.top {
				v.top = i
			}
			if i >= v.top+h {
				v.top = i - h + 1
			}
			break
		}
	}
	maxTop := len(lines) - h
	if maxTop < 0 {
		maxTop = 0
	}
	if v.top > maxTop {
		v.top = maxTop
	}
	if v.top < 0 {
		v.top = 0
	}
}
