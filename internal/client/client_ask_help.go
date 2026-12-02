package client

// The ask's detail pane: the hovered option's name, description and preview, the
// window it scrolls under, and the key rows under the list.

import (
	"fmt"
	"strings"

	"dm/internal/segment"
	"dm/internal/theme"
)

// helpLines is the help pane: the hovered option's name on its band, its
// description, and its preview. The pane is clamped to height rows, and the
// body windows under the reader's scroll: a preview longer than the room left
// ends on a count of the rows it hides, above and below the window. The key
// hint sits on the pane's last row when the room is there.
func (v *askView) helpLines(th theme.Theme, width, height int) []askLine {
	head, hintLine := v.helpHead(th)
	body := v.helpBody(th, width)
	if height <= 0 {
		return append(append(head, body...), hintLine)
	}
	if len(head)+len(body) < height {
		// The hint pins to the pane's bottom row, and the rows between it and
		// the body stay blank.
		v.helpTop = 0
		out := append(head, body...)
		for len(out) < height-1 {
			out = append(out, askLine{bg: th.Palette.RailBG, choice: -1})
		}
		return append(out, hintLine)
	}
	room := height - len(head)
	if room <= 0 {
		return head[:height]
	}
	if room == len(body) {
		v.helpTop = 0
		return append(head, body...)
	}
	// The body outruns the room. The window starts where the reader scrolled
	// it, and its last row counts the rows it hides on either side.
	keep := room - 1
	top := v.clampHelpTop(len(body) - keep)
	return append(append(head, body[top:top+keep]...), askLine{
		segs:   []segment.Seg{{Text: helpMore(th, len(body)-top-keep, top), FG: th.Palette.RailDim, BG: th.Palette.RailBG}},
		choice: -1,
		bg:     th.Palette.RailBG,
	})
}

// helpHead is the detail's fixed rows above the body: the hovered option's name
// on its band, and the key hint that pins to the pane's last row.
func (v *askView) helpHead(th theme.Theme) ([]askLine, askLine) {
	p := th.Palette
	o, ok := v.hovered()
	label := "Type something."
	if ok {
		label = o.Label
	}
	head := []askLine{
		{
			segs: []segment.Seg{
				{Text: " ", FG: p.BarAccent, BG: p.RailHoverBG},
				{Text: label, FG: p.BarAccent, BG: p.RailHoverBG, Bold: true},
			},
			choice: -1,
			bg:     p.RailHoverBG,
		},
	}
	hint := ""
	if q := v.question(); q.MultiSelect {
		hint = "space toggles the pick"
	} else {
		hint = "enter to pick and send"
	}
	return head, askLine{
		segs:   []segment.Seg{{Text: " " + hint, FG: p.RailWindow, BG: p.RailBG}},
		choice: -1,
		bg:     p.RailBG,
	}
}

// helpBody is the detail's scrollable rows: the description, a blank row and the
// preview, or the row that says there is none.
func (v *askView) helpBody(th theme.Theme, width int) []askLine {
	p := th.Palette
	o, ok := v.hovered()
	var body []askLine
	if ok && o.Description != "" {
		for _, row := range askWrap(o.Description, width-2) {
			body = append(body, askLine{
				segs:   []segment.Seg{{Text: " " + row, FG: p.RailDim, BG: p.RailBG}},
				choice: -1,
				bg:     p.RailBG,
			})
		}
	}
	body = append(body, askLine{
		segs:   []segment.Seg{{Text: " ", FG: p.RailBG, BG: p.RailBG}},
		choice: -1,
		bg:     p.RailBG,
	})
	if !ok || o.Preview == "" {
		return append(body, askLine{
			segs:   []segment.Seg{{Text: " no preview", FG: p.RailDim, BG: p.RailBG}},
			choice: -1,
			bg:     p.RailBG,
		})
	}
	for _, row := range strings.Split(o.Preview, "\n") {
		body = append(body, askLine{
			segs:   []segment.Seg{{Text: " " + row, FG: p.RailDim, BG: p.RailBG}},
			choice: -1,
			bg:     p.RailBG,
		})
	}
	return body
}

// helpMore is the row that says a pane hides lines: below counts the rows under
// the window and above the rows it scrolled past. Every wording names the lines,
// so the row reads as a count and not as content.
func helpMore(th theme.Theme, below, above int) string {
	mark := th.Glyphs.ElideMark()
	switch {
	case below <= 0:
		return fmt.Sprintf(" %s %d more lines above", mark, above)
	case above <= 0:
		return fmt.Sprintf(" %s %d more lines", mark, below)
	default:
		return fmt.Sprintf(" %s %d more lines, %d above", mark, below, above)
	}
}

// clampHelpTop holds the detail's scroll offset inside max rows and returns it,
// so a scroll past the end stops on the last window instead of counting into
// nothing.
func (v *askView) clampHelpTop(max int) int {
	if max < 0 {
		max = 0
	}
	if v.helpTop > max {
		v.helpTop = max
	}
	if v.helpTop < 0 {
		v.helpTop = 0
	}
	return v.helpTop
}

// previewRows is how many preview rows the narrow block may show: askPreviewMax,
// or more when the float's floor leaves the room, so a taller box reads more of a
// long preview before it elides.
func (v *askView) previewRows(th theme.Theme, width int) int {
	used := len(v.headLines(th, width)) + len(v.questionLines(th, width)) +
		len(v.listLines(th, width, true)) + len(v.tailLines(th, width))
	// The rule above the block and the count row under it take their own rows.
	room := v.floor() - used - 2
	if room < askPreviewMax {
		return askPreviewMax
	}
	return room
}

// previewLines is the narrow layout's preview block: the rule above it and the
// hovered option's preview under it, at most max rows of preview. An option with
// no preview has no block, so a narrow float does not spend rows saying so. A
// preview past max rows scrolls under the same offset as the wide pane, and its
// last row counts the rows the window hides, so the block keeps one height while
// it scrolls.
func (v *askView) previewLines(th theme.Theme, width, max int) []askLine {
	if max < 1 {
		max = 1
	}
	o, ok := v.hovered()
	if !ok || o.Preview == "" {
		v.helpTop = 0
		return nil
	}
	p := th.Palette
	rows := askWrap(o.Preview, width-1)
	out := []askLine{v.ruleRow(th, width)}
	top := 0
	if len(rows) <= max {
		v.helpTop = 0
	} else {
		top = v.clampHelpTop(len(rows) - max)
	}
	for i := top; i < len(rows) && i < top+max; i++ {
		out = append(out, askLine{
			segs:   []segment.Seg{{Text: " " + rows[i], FG: p.RailDim, BG: p.RailBG}},
			choice: -1,
			bg:     p.RailBG,
		})
	}
	below := len(rows) - top - max
	if below < 0 {
		below = 0
	}
	if len(rows) > max {
		out = append(out, askLine{
			segs:   []segment.Seg{{Text: helpMore(th, below, top), FG: p.RailDim, BG: p.RailBG}},
			choice: -1,
			bg:     p.RailBG,
		})
	}
	return out
}

// tailLines is every row below the list: the rule under it, the keys as whole
// rows, and the status row when the answer is in flight or refused. The key rows
// wrap to the width, so no binding drops off a narrow box.
func (v *askView) tailLines(th theme.Theme, width int) []askLine {
	p := th.Palette
	out := []askLine{v.ruleRow(th, width)}
	for _, row := range v.hint().Rows(width-2, th) {
		segs := append([]segment.Seg{{Text: " ", FG: p.RailBG, BG: p.RailBG}}, row...)
		out = append(out, askLine{segs: segs, choice: -1, bg: p.RailBG})
	}
	if v.note != "" {
		for _, row := range askWrap(v.note, width-1) {
			out = append(out, askLine{
				segs:   []segment.Seg{{Text: " " + row, FG: p.RailDiffDel, BG: p.RailBG}},
				choice: -1,
				bg:     p.RailBG,
			})
		}
	}
	return out
}
