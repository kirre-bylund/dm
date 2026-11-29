package client

// The float row vocabulary: one painter for the ask's option column and the
// form's field rows, so a row reads the same wherever a float paints it.

import (
	"strings"

	"dm/internal/segment"
	"dm/internal/theme"
)

// rowOpts is one row's place in a float. focus draws the cursor bar and the
// band across the row; indent is the blank cells between the bar and the
// content.
type rowOpts struct {
	focus  bool
	indent int
}

// rowLine paints one row in the float's row vocabulary: the theme's bar in the
// first cell, the content after the indent, and, on the focused row, the band
// filled to the last cell. A run drawn on the plain ground takes the row's
// ground, so a band covers the whole row and not only its text.
func rowLine(th theme.Theme, o rowOpts, segs []segment.Seg) askLine {
	p := th.Palette
	bg := p.RailBG
	bar := segment.Seg{Text: " ", FG: p.RailBG, BG: p.RailBG}
	if o.focus {
		bg = p.RailFocusBG
		bar = segment.Seg{Text: th.Glyphs.WorkspaceBar, FG: p.BarAccent, BG: bg}
	}
	body := make([]segment.Seg, 0, len(segs)+2)
	body = append(body, bar)
	if o.indent > 0 {
		body = append(body, segment.Seg{Text: strings.Repeat(" ", o.indent), FG: p.RailBG, BG: bg})
	}
	for _, s := range segs {
		if s.BG == p.RailBG {
			s.BG = bg
		}
		body = append(body, s)
	}
	return askLine{segs: body, choice: -1, bg: bg}
}
