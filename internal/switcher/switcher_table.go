package switcher

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"

	"dm/internal/cells"
	"dm/internal/layout"
	"dm/internal/rail"
	"dm/internal/segment"
	"dm/internal/theme"
	"dm/internal/wire"
)

// paintSwitcherHead paints the column names under the query row.
func paintSwitcherHead(in DrawInput, l switcherLayout, cols [7]int) {
	if !l.hasRow(l.headY) {
		return
	}
	ground := in.Theme.Palette.RailBG
	fmt.Fprintf(in.Buf, "\x1b[%d;%dH", l.headY+1, l.inner.X+1)
	in.Buf.WriteString("\x1b[0m")
	in.Buf.WriteString(ground.BG())
	used := 0
	for i, name := range switcherHead {
		if i > 0 {
			in.Buf.WriteString(" ")
			used++
		}
		runs := switcherFit(in.Theme, []segment.Seg{{Text: name, FG: in.Theme.Palette.RailDim}}, cols[i])
		writeSwitcherRuns(in.Buf, runs, ground, true)
		used += segment.SegCells(runs)
		if n := cols[i] - segment.SegCells(runs); n > 0 {
			in.Buf.WriteString(strings.Repeat(" ", n))
			used += n
		}
	}
	if n := l.listW - used; n > 0 {
		in.Buf.WriteString(strings.Repeat(" ", n))
	}
	in.Buf.WriteString("\x1b[0m")
	if l.preview && !l.down {
		paintRuleCell(in, l.ruleX, l.headY)
		paintSwitcherBlankRow(in, l.headY, l.prevX, l.prevW)
	}
}

// paintSwitcherBody paints the table rows, the shelf section header when a
// shelved row is in the list, and the selected pane's screen in its band.
func paintSwitcherBody(in DrawInput, l switcherLayout, cols [7]int) {
	// The shelf header is one visual row that is not a pane row: it moves the
	// selection past itself and adds one to the list, so the window keeps the
	// selected pane on screen across the boundary.
	shelf := in.Sw.ShelfStart()
	header := shelf >= 0 && shelf < len(in.Sw.rows)
	sel := in.Sw.Search.Cursor
	n := len(in.Sw.rows)
	if header {
		n++
		if sel >= shelf {
			sel++
		}
	}
	// The body height is the window's height: sizing it here keeps a resize
	// and the selection in one place. The selection is the Search's cursor,
	// so a redraw never scrolls on its own.
	in.Sw.vp.Sel = sel
	in.Sw.vp.N, in.Sw.vp.H = n, l.bodyH
	in.Sw.vp.Ensure()
	now := switcherNow().Unix()
	for i := 0; i < l.bodyH; i++ {
		y := l.bodyY + i
		vis := in.Sw.vp.Off + i
		switch {
		case header && vis == shelf:
			paintSwitcherShelf(in, l, y)
		default:
			idx := vis
			if header && vis > shelf {
				idx--
			}
			if idx >= 0 && idx < len(in.Sw.rows) {
				p := in.Sw.rows[idx]
				paintSwitcherRow(in, l, cols, switcherRow{
					p: p, jump: idx + 1, selected: vis == in.Sw.vp.Sel,
					ask: in.Sw.asks[p.ID], now: now, y: y,
				})
			} else {
				paintSwitcherBlankRow(in, y, l.inner.X, l.listW)
			}
		}
		if l.preview && !l.down {
			paintRuleCell(in, l.ruleX, y)
		}
	}
	if l.preview && l.down {
		paintSwitcherRule(in, l)
	}
	if l.preview {
		paintSwitcherPreview(in, layout.Rect{X: l.prevX, Y: l.prevY, W: l.prevW, H: l.prevH})
	}
}

// paintSwitcherShelf paints the shelf section header: the word in the rail's
// header colour on the left and the rest of the table row a rail-dim rule, all
// on the rail ground. It wears no jump digit, so the pane after it keeps the
// number its index gives it.
func paintSwitcherShelf(in DrawInput, l switcherLayout, y int) {
	w := l.listW
	if w <= 0 {
		return
	}
	pal := in.Theme.Palette
	name := cells.Clip("shelf", w)
	fmt.Fprintf(in.Buf, "\x1b[%d;%dH", y+1, l.inner.X+1)
	in.Buf.WriteString("\x1b[0m")
	in.Buf.WriteString(pal.RailBG.BG())
	in.Buf.WriteString(pal.RailHeader.FG())
	in.Buf.WriteString(name)
	in.Buf.WriteString("\x1b[0m")
	in.Buf.WriteString(pal.RailBG.BG())
	in.Buf.WriteString(pal.RailDim.FG())
	if n := w - cells.Cells(name); n > 0 {
		in.Buf.WriteString(strings.Repeat(in.Theme.Glyphs.BorderHorizontal, n))
	}
	in.Buf.WriteString("\x1b[0m")
}

// paintSwitcherRule paints the horizontal rule between the table and the band
// under it.
func paintSwitcherRule(in DrawInput, l switcherLayout) {
	if l.inner.W <= 0 {
		return
	}
	fmt.Fprintf(in.Buf, "\x1b[%d;%dH", l.ruleY+1, l.inner.X+1)
	in.Buf.WriteString("\x1b[0m")
	in.Buf.WriteString(in.Theme.Palette.RailBG.BG())
	in.Buf.WriteString(in.Theme.Palette.RailDim.FG())
	in.Buf.WriteString(strings.Repeat(in.Theme.Glyphs.BorderHorizontal, l.inner.W))
	in.Buf.WriteString("\x1b[0m")
}

// switcherRow is one table row to paint: the pane it shows, its jump digit, its
// selection and ask marks, the clock it reads and the row it lands on.
type switcherRow struct {
	p        wire.AllPane
	jump     int
	selected bool
	ask      bool
	now      int64
	y        int
}

// paintSwitcherRow paints one pane row: the jump key, project, agent label, git
// state, status, age and title, each elided to its column. The selected row
// wears the focus ground across the whole table.
func paintSwitcherRow(in DrawInput, l switcherLayout, cols [7]int, row switcherRow) {
	ground := in.Theme.Palette.RailBG
	if row.selected {
		ground = in.Theme.Palette.RailFocusBG
	}
	cellsOf := switcherRowCells(in.Theme, in.Glyphs, row.p, row.ask, row.jump, row.now)
	fmt.Fprintf(in.Buf, "\x1b[%d;%dH", row.y+1, l.inner.X+1)
	in.Buf.WriteString("\x1b[0m")
	in.Buf.WriteString(ground.BG())
	used := 0
	for i := 0; i < len(cols); i++ {
		if i > 0 {
			in.Buf.WriteString(" ")
			used++
		}
		runs := switcherFit(in.Theme, cellsOf[i], cols[i])
		writeSwitcherRuns(in.Buf, runs, ground, row.selected)
		used += segment.SegCells(runs)
		if n := cols[i] - segment.SegCells(runs); n > 0 {
			in.Buf.WriteString(strings.Repeat(" ", n))
			used += n
		}
	}
	if n := l.listW - used; n > 0 {
		in.Buf.WriteString(strings.Repeat(" ", n))
	}
	in.Buf.WriteString("\x1b[0m")
}

// switcherRowCells composes the seven column runs of one pane row. A pane with
// an open question leads its agent cell with the ask mark, the same mark the
// rail paints, so the question never hides the pane's name.
func switcherRowCells(th theme.Theme, set theme.GlyphSet, p wire.AllPane, ask bool, jump int, now int64) [7][]segment.Seg {
	pal := th.Palette
	var out [7][]segment.Seg
	jumpText := ""
	if jump >= 1 && jump <= 9 {
		jumpText = strconv.Itoa(jump)
	}
	out[0] = []segment.Seg{{Text: jumpText, FG: pal.RailDim}}
	project, projectFG := "-", pal.RailDim
	if p.Project != "" {
		// The same pinned slot the rail paints, the hash when the snapshot
		// predates the field. RailAccentColour guards a slot outside the
		// theme instead of indexing past the accents.
		slot := rail.RailAccentSlot(p.Project)
		if p.ProjectAccentSet {
			slot = p.ProjectAccent
		}
		project, projectFG = p.Project, rail.RailAccentColour(th, slot)
	}
	out[1] = []segment.Seg{{Text: project, FG: projectFG}}
	out[2] = []segment.Seg{{Text: paneLabel(p), FG: pal.RailText}}
	if ask {
		out[2] = append([]segment.Seg{{Text: "? ", FG: pal.BarAccent, Bold: true}}, out[2]...)
	}
	out[3] = paneGit(th, p)
	state := paneState(p)
	style := rail.StateStyle(th, state).For(set)
	out[4] = []segment.Seg{{Text: style.Glyph + " " + state, FG: style.Colour}}
	out[5] = []segment.Seg{{Text: switcherClock(p.StatusChangedAt, now), FG: pal.RailDim}}
	out[6] = []segment.Seg{{Text: p.Title, FG: pal.RailDim}}
	return out
}

// paneGit is the git cell: the lines the tree gains and loses, "clean" when it
// has none, and a dash outside a repository.
func paneGit(th theme.Theme, p wire.AllPane) []segment.Seg {
	pal := th.Palette
	if !p.InRepo {
		return []segment.Seg{{Text: "-", FG: pal.RailDim}}
	}
	var out []segment.Seg
	if p.Added != 0 {
		out = append(out, segment.Seg{Text: "+" + strconv.Itoa(p.Added), FG: pal.RailDiffAdd})
	}
	if p.Deleted != 0 {
		if len(out) > 0 {
			out = append(out, segment.Seg{Text: " ", FG: pal.RailDim})
		}
		out = append(out, segment.Seg{Text: "-" + strconv.Itoa(p.Deleted), FG: pal.RailDiffDel})
	}
	if len(out) == 0 {
		return []segment.Seg{{Text: "clean", FG: pal.RailDim}}
	}
	return out
}

// switcherFit cuts a column's runs to its width, with the elision mark only
// when they do not fit.
func switcherFit(th theme.Theme, runs []segment.Seg, w int) []segment.Seg {
	if segment.SegCells(runs) <= w {
		return runs
	}
	return segment.ElideSegs(th, runs, w)
}

// writeSwitcherRuns paints a row's runs on its ground, in the row's weight.
func writeSwitcherRuns(buf *bytes.Buffer, runs []segment.Seg, ground theme.RGB, bold bool) {
	for _, seg := range runs {
		seg.BG = ground
		seg.Bold = seg.Bold || bold
		segment.Write(buf, seg)
	}
}

// paintSwitcherBlankRow paints one table row on the rail ground.
func paintSwitcherBlankRow(in DrawInput, y, x, w int) {
	if w <= 0 {
		return
	}
	fmt.Fprintf(in.Buf, "\x1b[%d;%dH", y+1, x+1)
	in.Buf.WriteString("\x1b[0m")
	in.Buf.WriteString(in.Theme.Palette.RailBG.BG())
	in.Buf.WriteString(strings.Repeat(" ", w))
	in.Buf.WriteString("\x1b[0m")
}

// paintRuleCell paints one cell of the vertical rule between the table and the
// preview.
func paintRuleCell(in DrawInput, x, y int) {
	fmt.Fprintf(in.Buf, "\x1b[%d;%dH", y+1, x+1)
	in.Buf.WriteString("\x1b[0m")
	in.Buf.WriteString(in.Theme.Palette.RailBG.BG())
	in.Buf.WriteString(in.Theme.Palette.RailDim.FG())
	in.Buf.WriteString(in.Theme.Glyphs.BorderVertical)
	in.Buf.WriteString("\x1b[0m")
}
