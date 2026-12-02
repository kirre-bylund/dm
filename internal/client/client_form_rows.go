package client

// The form's content rows: one block per field in the vocabulary the ask float
// paints with, so a form row reads like an ask option.

import (
	"fmt"
	"strconv"
	"strings"

	"dm/internal/cells"
	"dm/internal/form"
	"dm/internal/segment"
	"dm/internal/theme"
	"dm/internal/ui"
	"dm/internal/wire"
)

// formLine is one painted row: the field it belongs to (-1 for the rule and the
// keys), the option row inside a choice or multi (-1 for the field's own row)
// and the runs. input, when set, means the row is a ui.Input and the painter
// draws it with DrawInput instead of the runs. colour, when set, means the row
// belongs to a colour block: colourRow is its row in the block and sqW and sqH
// are the square it paints, so the painter and the hit test read one geometry.
type formLine struct {
	segs   []segment.Seg
	field  int
	option int
	input  *ui.Input
	// inputActive marks an input row that paints its caret whatever the form
	// focus holds. The search row sets it, because no field owns it.
	inputActive bool
	prompt      string
	trailing    string
	colour      *ui.Colour
	colourRow   int
	sqW, sqH    int
	bg          theme.RGB
}

// formRow paints one row in the float's row vocabulary: the cursor bar and the
// band on the focused field, so a field row reads like an ask option. A form
// row never belongs to one option, so the row's choice is left blank.
func (v *formView) formRow(th theme.Theme, field int, segs []segment.Seg) formLine {
	ln := rowLine(th, rowOpts{focus: field >= 0 && field == v.focus}, segs)
	return formLine{segs: ln.segs, field: field, option: -1, bg: ln.bg}
}

// formLabel is a field's label, or its name when the caller declared none, so no
// row goes unlabelled.
func formLabel(f wire.FormField) string {
	if strings.TrimSpace(f.Label) != "" {
		return f.Label
	}
	return f.Name
}

// sectionLines is every field row of the section on screen, in declaration
// order, one block per field. The strip is tabs and not a focus jump, so a
// section paints its own rows and never a neighbour's.
func (v *formView) sectionLines(th theme.Theme, width int) []formLine {
	start, end := v.sectionBounds(v.sec)
	var out []formLine
	for i := start; i < end; i++ {
		out = append(out, v.fieldLines(th, width, i)...)
	}
	return out
}

// fieldLines is one field's block. A text field is one ui.Input row, a number
// and a range one row of label and value, a toggle one row, a choice and a multi
// a label row and one row per option, a note its prose, and a colour a label
// row, the square and the saturation bar under it.
func (v *formView) fieldLines(th theme.Theme, width, i int) []formLine {
	f := v.form.Fields[i]
	switch f.Kind {
	case form.KindText:
		return v.fieldTextLines(th, i)
	case form.KindNumber, form.KindRange:
		return v.fieldNumberLines(th, i, width)
	case form.KindToggle:
		return v.fieldToggleLines(th, i)
	case form.KindChoice, form.KindMulti:
		return v.fieldOptionLines(th, i)
	case form.KindNote:
		return v.fieldNoteLines(th, i, width)
	case form.KindColour:
		return v.fieldColourLines(th, i, width)
	}
	return []formLine{v.formRow(th, i, []segment.Seg{
		{Text: " " + formLabel(f) + ": unsupported field kind " + f.Kind, FG: th.Palette.RailDiffDel, BG: th.Palette.RailBG},
	})}
}

// fieldTextLines is a text field: one row the shared input painter draws, with
// the label as its prompt.
func (v *formView) fieldTextLines(th theme.Theme, i int) []formLine {
	ln := v.formRow(th, i, nil)
	ln.input = &v.texts[i]
	ln.prompt = " " + formLabel(v.form.Fields[i]) + "  "
	return []formLine{ln}
}

// fieldNumberLines is a number or a range: the label, then the bar between its
// brackets on a range, then the value.
func (v *formView) fieldNumberLines(th theme.Theme, i, width int) []formLine {
	p := th.Palette
	f := v.form.Fields[i]
	label := formLabel(f)
	segs := []segment.Seg{
		{Text: " " + label + "  ", FG: p.RailDim, BG: p.RailBG},
	}
	if f.Kind == form.KindRange {
		segs = append(segs, segment.Seg{Text: "[", FG: p.RailDim, BG: p.RailBG})
		segs = append(segs, formBar(th, f, v.nums[i], formBarCells(width, label))...)
		segs = append(segs, segment.Seg{Text: "]", FG: p.RailDim, BG: p.RailBG})
	}
	segs = append(segs, segment.Seg{
		Text: " " + strconv.Itoa(v.nums[i]), FG: p.RailText, BG: p.RailBG,
	})
	return []formLine{v.formRow(th, i, segs)}
}

// fieldToggleLines is a toggle: one row whose box is the state, green when on and
// dim when off, with no word after the label to say it twice.
func (v *formView) fieldToggleLines(th theme.Theme, i int) []formLine {
	p := th.Palette
	box, fg := "[ ]", p.RailDim
	if v.on[i] {
		box, fg = "[x]", p.RailDiffAdd
	}
	return []formLine{v.formRow(th, i, []segment.Seg{
		{Text: " " + box + " " + formLabel(v.form.Fields[i]), FG: fg, BG: p.RailBG},
	})}
}

// fieldOptionLines is a choice or a multi: a header row and one row per option.
// The label row is a header, not a cursor row: it keeps the head run and the
// plain ground, and the bar and the band belong to the option the cursor stands
// on. The option rows carry the ask's mark, the box and the number, and the pick
// stays green behind the cursor, so a choice left behind the reader still reads
// as one.
func (v *formView) fieldOptionLines(th theme.Theme, i int) []formLine {
	p := th.Palette
	f := v.form.Fields[i]
	head := rowLine(th, rowOpts{}, []segment.Seg{
		{Text: " " + formLabel(f), FG: p.RailHeader, BG: p.RailBG, Bold: true},
	})
	out := []formLine{{segs: head.segs, field: i, option: -1, bg: head.bg}}
	for j, o := range f.Options {
		cur := v.focus == i && v.sel[i] == j
		box, picked := "[ ] ", false
		switch {
		case f.Kind == form.KindMulti && v.multi[i][j]:
			box, picked = "[x] ", true
		case f.Kind == form.KindChoice && v.pick[i] == j:
			box, picked = "[●] ", true
		}
		boxFG := p.RailDim
		if picked {
			boxFG = p.RailDiffAdd
		}
		lab := segment.Seg{Text: fmt.Sprintf("%d  %s", j+1, o), FG: p.RailDim, BG: p.RailBG}
		switch {
		case picked:
			lab.FG, lab.Bold = p.RailDiffAdd, cur
		case cur:
			lab.FG, lab.Bold = p.RailText, true
		}
		ln := rowLine(th, rowOpts{focus: cur}, []segment.Seg{
			{Text: box, FG: boxFG, BG: p.RailBG}, lab,
		})
		out = append(out, formLine{
			segs: ln.segs, field: i, option: j, bg: ln.bg,
		})
	}
	return out
}

// fieldNoteLines is a note: prose under the field it explains, with its own
// indent and its dim run, and never the bar or the band.
func (v *formView) fieldNoteLines(th theme.Theme, i, width int) []formLine {
	p := th.Palette
	var out []formLine
	for _, row := range askWrap(v.form.Fields[i].Text, width-3) {
		out = append(out, formLine{
			segs: []segment.Seg{
				{Text: "   " + row, FG: p.RailDim, BG: p.RailBG},
			},
			field: i, option: -1, bg: p.RailBG,
		})
	}
	return out
}

// fieldColourLines is a colour field's block: a label row, the square, the
// saturation bar and, when the declared default was refused, the row that says
// so. The rows carry the block's geometry, so the painter and the hit test read
// one square.
func (v *formView) fieldColourLines(th theme.Theme, i, width int) []formLine {
	sqW, sqH := formColourSquare(width)
	v.colours[i].Fit(sqW, sqH)
	rows := 1 + sqH + 1
	if v.colourNote[i] != "" {
		rows++
	}
	out := make([]formLine, 0, rows)
	for k := 0; k < rows; k++ {
		out = append(out, formLine{
			field: i, option: -1,
			colour: &v.colours[i], colourRow: k, sqW: sqW, sqH: sqH,
			bg: th.Palette.RailBG,
		})
	}
	return out
}

// formColourMaxW is the widest square a form asks for. The square is twice as
// wide as it is tall, so a wider field costs two rows a cell.
const formColourMaxW = 24

// formColourSquare is the square a colour field draws at width: as many cells as
// the interior holds up to formColourMaxW, and half as many rows, so the field is
// a square of pixels. The caller sizes it and the component clamps to it.
func formColourSquare(width int) (w, h int) {
	w = width - 4
	if w > formColourMaxW {
		w = formColourMaxW
	}
	if w < 2 {
		w = 2
	}
	return w, (w + 1) / 2
}

// formBarCells is the room a range's bar has between its label and its value,
// at most 24 cells and never fewer than four, so a bar is a bar and not a
// paragraph.
func formBarCells(width int, label string) int {
	room := width - cells.Cells(label) - 10
	if room > 24 {
		room = 24
	}
	if room < 4 {
		room = 4
	}
	return room
}

// formBar is a range's bar: the filled share of the run between min and max,
// then the empty rest. The value is clamped to the bounds, so a bar is never
// filled past its ends.
func formBar(th theme.Theme, f wire.FormField, value, width int) []segment.Seg {
	lo, hi := 0, 0
	if f.Min != nil {
		lo = *f.Min
	}
	if f.Max != nil {
		hi = *f.Max
	}
	if hi <= lo || width < 1 {
		return []segment.Seg{{Text: strings.Repeat("░", width), FG: th.Palette.RailDim, BG: th.Palette.RailBG}}
	}
	v := formClampInt(value, f)
	filled := (v - lo) * width / (hi - lo)
	if filled > width {
		filled = width
	}
	if filled < 0 {
		filled = 0
	}
	segs := make([]segment.Seg, 0, 2)
	if filled > 0 {
		segs = append(segs, segment.Seg{
			Text: strings.Repeat("█", filled), FG: th.Palette.BarAccent, BG: th.Palette.RailBG,
		})
	}
	if rest := width - filled; rest > 0 {
		segs = append(segs, segment.Seg{
			Text: strings.Repeat("░", rest), FG: th.Palette.RailDim, BG: th.Palette.RailBG,
		})
	}
	return segs
}
