package client

// The ask's content rows: the tab band, the question, the option column with its
// marks and notes.

import (
	"fmt"
	"strings"

	"dm/internal/cells"
	"dm/internal/segment"
	"dm/internal/theme"
	"dm/internal/wire"
)

// askLine is one painted row: a styled run set, the choice row it belongs to
// (-1 for prose) and the ground the row pads with. The ground rides on the row
// so a band and a plain row can share one painter.
type askLine struct {
	segs   []segment.Seg
	choice int
	bg     theme.RGB
}

// headLines is every row above the question: the tab band on a form, the header
// band, and the rule under them. One band is always drawn, so the count has a
// home even on a question with no header.
func (v *askView) headLines(th theme.Theme, width int) []askLine {
	p := th.Palette
	var out []askLine
	if len(v.ask.Questions) > 1 {
		// The strip names every question, so the header band would only
		// repeat the active one.
		out = append(out, askLine{segs: v.tabRow(th, width), choice: -1, bg: p.RailFocusBG})
	} else {
		out = append(out, askLine{segs: v.headBand(v.question().Header, width, th), choice: -1, bg: p.RailFocusBG})
	}
	return append(out, v.ruleRow(th, width))
}

// headBand is the question's header on its filled band, with the count at the
// right edge. The band fills to the width, so a short header still reads as a
// band and not as a stray word.
func (v *askView) headBand(header string, width int, th theme.Theme) []segment.Seg {
	p := th.Palette
	band := func(s string, fg theme.RGB, bold bool) segment.Seg {
		return segment.Seg{Text: s, FG: fg, BG: p.RailFocusBG, Bold: bold}
	}
	segs := []segment.Seg{band(" ", p.RailBG, false), band(header, p.RailHeader, true)}
	count := fmt.Sprintf("%d of %d", v.q+1, len(v.ask.Questions))
	if pad := width - 1 - cells.Cells(header) - cells.Cells(count) - 1; pad > 0 {
		segs = append(segs, band(strings.Repeat(" ", pad), p.RailBG, false))
	}
	return append(segs, band(count+" ", p.RailDim, false))
}

// tabRow is the tab strip: one tab per question, the active one pointed at and
// an answered one filled, with the count at the right edge, so a form's
// progress reads at a glance. The strip painter is shared with the form float.
func (v *askView) tabRow(th theme.Theme, width int) []segment.Seg {
	tabs := make([]stripTab, len(v.ask.Questions))
	for i, q := range v.ask.Questions {
		name := q.Header
		if name == "" {
			name = fmt.Sprintf("Q%d", i+1)
		}
		tabs[i] = stripTab{
			label:    fmt.Sprintf("%d %s", i+1, name),
			active:   i == v.q,
			answered: v.answered(i),
		}
	}
	segs, _ := stripRow(th, width, tabs, stripOpts{
		answered: true,
		count:    stripCount(v.q, len(tabs)),
	})
	return segs
}

// ruleRow is one hairline across the interior, one cell clear of each border.
func (v *askView) ruleRow(th theme.Theme, width int) askLine {
	p := th.Palette
	n := width - 2
	if n < 0 {
		n = 0
	}
	return askLine{
		segs: []segment.Seg{
			{Text: " ", FG: p.RailBG, BG: p.RailBG},
			{Text: strings.Repeat(th.Glyphs.BorderHorizontal, n), FG: p.RailDim, BG: p.RailBG},
		},
		choice: -1,
		bg:     p.RailBG,
	}
}

// questionLines is the question block: its text wrapped to the width, then the
// rule that opens the list.
func (v *askView) questionLines(th theme.Theme, width int) []askLine {
	p := th.Palette
	var out []askLine
	for _, row := range askWrap(v.question().Question, width-1) {
		out = append(out, askLine{
			segs: []segment.Seg{
				{Text: " ", FG: p.RailBG, BG: p.RailBG},
				{Text: row, FG: p.RailText, BG: p.RailBG},
			},
			choice: -1,
			bg:     p.RailBG,
		})
	}
	return append(out, v.ruleRow(th, width))
}

// optionIndent is the column an option's label starts in: the cursor bar, the
// mark's four cells and the number's three.
const optionIndent = 7

// listLines is the option column: one row per choice, the note under the option
// it belongs to, and, in the narrow layout, the description of each option
// under it. The preview is the help pane's business in the wide layout.
func (v *askView) listLines(th theme.Theme, width int, withDescription bool) []askLine {
	if len(v.ask.Questions) == 0 {
		return nil
	}
	p := th.Palette
	q := v.question()
	var out []askLine
	// row builds one option row: the accent bar's cell, then the runs, then the
	// ground filled to the column width.
	row := func(i int, segs []segment.Seg) askLine {
		ln := rowLine(th, rowOpts{focus: i == v.sel[v.q]}, segs)
		ln.choice = i
		return ln
	}
	// kid builds a row under the option at i: the bar's cell, the text at the
	// given indent, dim.
	kid := func(i, indent int, segs []segment.Seg) askLine {
		return rowLine(th, rowOpts{focus: i == v.sel[v.q], indent: indent}, segs)
	}
	for i, o := range q.Options {
		cur := v.sel[v.q] == i
		// Every option carries its mark, single select included: the band and
		// the pointer say where the cursor is, and the box says what is
		// chosen, so a pick left behind the cursor still reads as one.
		box, on := "[ ] ", false
		switch {
		case q.MultiSelect && v.multi[v.q][i]:
			box, on = "[x] ", true
		case !q.MultiSelect && v.pick[v.q] == i:
			box, on = "[●] ", true
		}
		// A pick wears the theme's settled green, so it reads as an answer and
		// not as a cursor: the band and the pointer are where the reader is,
		// the mark and its colour are what they said.
		boxFG := p.RailDim
		if on {
			boxFG = p.RailDiffAdd
		}
		label := segment.Seg{Text: fmt.Sprintf("%d  %s", i+1, o.Label), FG: p.RailDim, BG: p.RailBG}
		switch {
		case on:
			// The colour survives the cursor: what is picked stays green
			// whether the reader is standing on it or has moved on.
			label.FG, label.Bold = p.RailDiffAdd, cur
		case cur:
			label.FG, label.Bold = p.RailText, true
		}
		segs := []segment.Seg{{Text: box, FG: boxFG, BG: p.RailBG}, label}
		out = append(out, row(i, segs))
		if withDescription && o.Description != "" {
			for _, text := range askWrap(o.Description, width-8) {
				out = append(out, kid(i, optionIndent, []segment.Seg{{Text: text, FG: p.RailDim, BG: p.RailBG}}))
			}
		}
		if v.noteRow[v.q] == i && v.notes[v.q] != "" {
			for n, text := range askWrap(v.notes[v.q], width-13) {
				segs := []segment.Seg{{Text: text, FG: p.RailDim, BG: p.RailBG}}
				if n == 0 {
					segs = append([]segment.Seg{{Text: "note: ", FG: p.RailHeader, BG: p.RailBG}}, segs...)
				}
				out = append(out, kid(i, optionIndent, segs))
			}
		}
	}
	if !q.MultiSelect {
		// The last row opens the input prompt, and shows the text once typed.
		i := len(q.Options)
		label := segment.Seg{Text: "+  Type something.", FG: p.RailDim, BG: p.RailBG}
		if v.texts[v.q] != "" {
			label.Text = "+  " + v.texts[v.q]
		}
		if v.sel[v.q] == i {
			label.FG = p.RailText
			label.Bold = true
		}
		out = append(out, row(i, []segment.Seg{
			{Text: strings.Repeat(" ", len("[ ] ")), FG: p.RailBG, BG: p.RailBG},
			label,
		}))
	} else if len(q.Options) == 0 {
		out = append(out, kid(0, 1, []segment.Seg{{Text: "no options: t types the answer", FG: p.RailDim, BG: p.RailBG}}))
	}
	return out
}

// hovered is the option under the cursor, false while the cursor sits on the
// typed row.
func (v *askView) hovered() (wire.AskOption, bool) {
	q := v.question()
	if i := v.sel[v.q]; i >= 0 && i < len(q.Options) {
		return q.Options[i], true
	}
	return wire.AskOption{}, false
}
