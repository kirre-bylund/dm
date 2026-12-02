package client

// The form's paint: the field rows from the top and the tail pinned to the
// bottom, so the keys and the refusal stay on screen while the fields scroll
// under them.

import (
	"bytes"
	"fmt"
	"strings"

	"dm/internal/boxview"
	"dm/internal/cells"
	"dm/internal/hintbar"
	"dm/internal/layout"
	"dm/internal/segment"
	"dm/internal/theme"
	"dm/internal/ui"
	"dm/internal/wire"
)

// fit sizes the float to the drawn rows, capped by the screen. The content
// decides the height, so a short form reads in a short box and a tall one is
// clamped by the layout that draws it.
func (v *formView) fit(snap *wire.Snapshot, th theme.Theme) {
	cap := boxview.BoxSize{Cols: formCols}
	roomy := boxview.BoxViewRectWith(snap, 1<<8, cap)
	r := boxview.BoxViewRectWith(snap, v.needHeight(th, roomy.W), cap)
	if r.W != roomy.W {
		// A narrower box wraps more, so the height is recounted at the width the
		// placement actually gives.
		r = boxview.BoxViewRectWith(snap, v.needHeight(th, r.W), cap)
	}
	v.float.Rect = r
	v.float.Title = v.title()
}

// needHeight is the interior the float asks for: the field rows and the tail,
// never below the floor.
func (v *formView) needHeight(th theme.Theme, width int) int {
	n := len(v.sectionLines(th, width)) + len(v.tailLines(th, width)) + v.stripRows()
	if n < formMinRows {
		n = formMinRows
	}
	return n
}

// title is the top border: the form's title and what asked.
func (v *formView) title() string {
	title := strings.TrimSpace(v.form.Title)
	if title == "" {
		title = "form"
	}
	return fmt.Sprintf(" %s · %s ", title, v.form.AskedBy)
}

// hint is the keys the float takes. The rows are whole interior rows, so every
// binding stays on screen at any width; save and cancel carry Keep, so the two
// keys that end the form survive a narrow box.
func (v *formView) hint() *hintbar.Bar {
	tab := "field"
	if v.hasStrip() {
		tab = "section"
	}
	hints := []hintbar.Hint{
		{Keys: []string{"tab"}, Label: tab},
		{Keys: []string{"shift-tab"}, Label: "back"},
		{Keys: []string{"j/k"}, Label: "row"},
		{Keys: []string{"h/l"}, Label: "edit"},
		{Keys: []string{"space"}, Label: "pick"},
		{Keys: []string{"ctrl+f"}, Label: "search"},
	}
	if v.readOnly || v.noSubmit {
		// A local form always closes on esc, so the only exit stays on the bar.
		// A daemon form that may not answer has no exit here.
		if v.local {
			return &hintbar.Bar{Hints: append(hints,
				hintbar.Hint{Keys: []string{"esc"}, Label: "cancel", Keep: true},
			)}
		}
		return &hintbar.Bar{Hints: hints}
	}
	return &hintbar.Bar{Hints: append(hints,
		hintbar.Hint{Keys: []string{"ctrl+s"}, Label: "save", Keep: true},
		hintbar.Hint{Keys: []string{"esc"}, Label: "cancel", Keep: true},
	)}
}

// ruleLine is one hairline across the interior, above the keys.
func (v *formView) ruleLine(th theme.Theme, width int) formLine {
	p := th.Palette
	n := width - 2
	if n < 0 {
		n = 0
	}
	return formLine{
		segs: []segment.Seg{
			{Text: " ", FG: p.RailBG, BG: p.RailBG},
			{Text: strings.Repeat(th.Glyphs.BorderHorizontal, n), FG: p.RailDim, BG: p.RailBG},
		},
		field: -1, option: -1, bg: p.RailBG,
	}
}

// statusText cuts one status row to width cells. A row that has to cut keeps
// its head and ends with the theme's elision mark, so the reader sees the start
// of the message and knows it is cut, and no cell paints past the box edge.
func statusText(th theme.Theme, text string, width int) string {
	if width <= 0 {
		return ""
	}
	if cells.Cells(text) <= width {
		return text
	}
	mark := th.Glyphs.ElideMark()
	room := width - cells.Cells(mark)
	if room <= 0 {
		return cells.Clip(mark, width)
	}
	return cells.Clip(text, room) + mark
}

// tailLines is every row below the fields: the status row when a send is in
// flight or a refusal landed, the rule and the keys as whole rows.
func (v *formView) tailLines(th theme.Theme, width int) []formLine {
	p := th.Palette
	var out []formLine
	if v.search != nil {
		// The search row carries the query, its caret and the match count, so
		// the reader sees what is narrowed and where the jump stands.
		s := v.search
		// An empty query counts nothing: the reader has not asked a question
		// yet, so the row carries the caret alone.
		trailing := ""
		if s.input.String() != "" {
			count := "no match"
			if len(s.matches) > 0 {
				count = fmt.Sprintf("%d of %d", s.at+1, len(s.matches))
			}
			trailing = "  " + count + " "
		}
		out = append(out, formLine{
			field: -1, option: -1, inputActive: true,
			input: &s.input, prompt: " /  ", trailing: trailing,
			bg: p.RailBG,
		})
	}
	if v.note != "" {
		// The daemon's message and the send state own one row, so the field rows
		// keep their height whatever it says. The row stops one cell short like
		// the rule and the keys, so a float clamped to the right edge keeps its
		// last cell for the border and never eats the elision mark. A row too
		// narrow for the text ends with that mark: a clipped refusal or save
		// reason says it is cut instead of stopping mid-word.
		out = append(out, formLine{
			segs:   []segment.Seg{{Text: statusText(th, " "+v.note, width-1), FG: p.RailDiffDel, BG: p.RailBG}},
			field:  -1,
			option: -1,
			bg:     p.RailBG,
		})
	}
	out = append(out, v.ruleLine(th, width))
	for _, row := range v.hint().Rows(width-2, th) {
		segs := append([]segment.Seg{{Text: " ", FG: p.RailBG, BG: p.RailBG}}, row...)
		out = append(out, formLine{segs: segs, field: -1, option: -1, bg: p.RailBG})
	}
	return out
}

// reveal keeps the focused field inside a window of h rows. A block that fits
// the window is shown whole, because a colour field cut in half is a field the
// reader cannot read; a block taller than the window shows its head.
func (v *formView) reveal(lines []formLine, h int) {
	if h <= 0 {
		v.top = 0
		return
	}
	for i, ln := range lines {
		if ln.field != v.focus {
			continue
		}
		end := i
		for end+1 < len(lines) && lines[end+1].field == v.focus {
			end++
		}
		if i < v.top {
			v.top = i
		}
		if end >= v.top+h {
			v.top = end - h + 1
		}
		break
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

// paint draws the field rows from the top and pins the tail to the bottom, so
// the keys and the refusal stay on screen while the fields scroll under them.
func (v *formView) paint(b *bytes.Buffer, r layout.Rect, th theme.Theme) {
	if r.W < 1 || r.H < 1 {
		return
	}
	top := r.Y
	if v.hasStrip() {
		segs, _ := v.strip(th, r.W)
		paintLine(b, askLine{segs: segs, choice: -1, bg: th.Palette.RailFocusBG}, r.X, r.Y, r.W)
		top++
	}
	lines := v.sectionLines(th, r.W)
	tail := v.tailLines(th, r.W)
	window := r.H - len(tail) - v.stripRows()
	if window < 0 {
		window = 0
	}
	v.reveal(lines, window)
	painted := map[int]bool{}
	for i := 0; i < window && v.top+i < len(lines); i++ {
		ln := lines[v.top+i]
		if ln.colour == nil {
			v.paintRow(b, ln, r.X, top+i, r.W, th)
			continue
		}
		// The block writes its own rows, so it is painted once, from its first
		// row: a partially scrolled block still lands on the rows it owns.
		if painted[ln.field] {
			continue
		}
		painted[ln.field] = true
		v.paintColour(b, ln, r.X, top+i-ln.colourRow, r.W, th)
	}
	for i, ln := range tail {
		if at := top + window + i; at < r.Y+r.H {
			if ln.input != nil {
				v.paintRow(b, ln, r.X, at, r.W, th)
				continue
			}
			paintLine(b, askLine{segs: ln.segs, choice: -1, bg: ln.bg}, r.X, at, r.W)
		}
	}
}

// paintColour writes one colour block: the label and the colour's hex, the
// square and the saturation bar under it, and, when the declared default was
// refused, one row saying so. Every row of the block carries the bar, and a
// focused block carries the band, so the square sits inside the decorated row.
func (v *formView) paintColour(b *bytes.Buffer, ln formLine, x, y, width int, th theme.Theme) {
	p := th.Palette
	label := formLabel(v.form.Fields[ln.field])
	focus := ln.field == v.focus
	rows := 1 + ln.sqH + 1
	if v.colourNote[ln.field] != "" {
		rows++
	}
	for k := 0; k < rows; k++ {
		paintLine(b, rowLine(th, rowOpts{focus: focus}, nil), x, y+k, width)
	}
	paintLine(b, rowLine(th, rowOpts{focus: focus}, []segment.Seg{
		{Text: " " + label + "  ", FG: p.RailHeader, BG: p.RailBG},
		{Text: ln.colour.Hex(), FG: p.RailText, BG: p.RailBG},
	}), x, y, width)
	sq := layout.Rect{X: x + 2, Y: y + 1, W: ln.sqW, H: ln.sqH}
	bar := layout.Rect{X: x + 2, Y: y + 1 + ln.sqH, W: ln.sqW, H: 1}
	ln.colour.Draw(b, th, ui.ColourProps{
		Rect:   sq,
		Bar:    bar,
		Ground: p.RailBG,
		Dim:    p.RailDim,
		Text:   p.RailText,
		Handle: p.BarAccent,
		Active: ln.field == v.focus,
	})
	if note := v.colourNote[ln.field]; note != "" {
		paintLine(b, rowLine(th, rowOpts{focus: focus}, []segment.Seg{
			{Text: " " + note, FG: p.RailWorking, BG: p.RailBG},
		}), x, y+2+ln.sqH, width)
	}
}

// paintRow writes one field row. A text field is a ui.Input, so its label, value
// and caret come from the shared input painter; the bar and the band are
// painted under it first, so a focused text row carries them too.
func (v *formView) paintRow(b *bytes.Buffer, ln formLine, x, y, width int, th theme.Theme) {
	p := th.Palette
	if ln.input == nil {
		paintLine(b, askLine{segs: ln.segs, choice: -1, bg: ln.bg}, x, y, width)
		return
	}
	paintLine(b, askLine{segs: ln.segs, choice: -1, bg: ln.bg}, x, y, width)
	if width < 3 {
		return
	}
	ui.DrawInput(b, th, ui.InputProps{
		Rect:     layout.Rect{X: x + 2, Y: y, W: width - 2, H: 1},
		Prompt:   ln.prompt,
		Trailing: ln.trailing,
		Ground:   ln.bg,
		Dim:      p.RailDim,
		Text:     p.RailText,
		Caret:    p.BarAccent,
		Active:   ln.inputActive || ln.field == v.focus,
	}, *ln.input)
}
