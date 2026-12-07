package planview

import (
	"fmt"
	"path/filepath"
	"strings"

	"dm/internal/plan"
	"dm/internal/segment"
	"dm/internal/theme"
)

// The fleet row vocabulary: segment runs, boxes and status colours. The plan
// fleet paints with it here and the dev fleet in internal/devview, so one rule
// of runs, clipping and padding serves both tables.

// FleetTheme is the palette every run carries: the theme's, so a theme file
// restyles the table with the rail and the client.
var FleetTheme = theme.DefaultTheme()

// Every run carries a foreground and a ground: segment.Write paints both, so a
// run that named neither would inherit whatever the last one left.

// FleetPlain is a run of ordinary table text on the rail ground.
func FleetPlain(text string) segment.Seg {
	return segment.Seg{Text: text, FG: FleetTheme.Palette.RailText, BG: FleetTheme.Palette.RailBG}
}

// FleetDim is a quiet run: a second line, a footer, and the columns a row is not
// pointing at.
func FleetDim(text string) segment.Seg {
	return segment.Seg{Text: text, FG: FleetTheme.Palette.RailDim, BG: FleetTheme.Palette.RailBG}
}

// FleetBold is a heading run.
func FleetBold(text string) segment.Seg {
	return segment.Seg{Text: text, FG: FleetTheme.Palette.RailText, BG: FleetTheme.Palette.RailBG, Bold: true}
}

// FleetSection is the section chip and the PREVIEW head: bold and quiet, so it
// names a group without competing with the rows under it.
func FleetSection(text string) segment.Seg {
	return segment.Seg{Text: text, FG: FleetTheme.Palette.RailHeader, BG: FleetTheme.Palette.RailBG, Bold: true}
}

// FleetSelected is the row under the cursor: the theme's focus ground, which is
// the rail's own selected-row idiom. segment has no reverse attribute.
func FleetSelected(text string) segment.Seg {
	return segment.Seg{Text: text, FG: FleetTheme.Palette.RailText, BG: FleetTheme.Palette.RailFocusBG, Bold: true}
}

// fleetStatusRGB maps a unit status to the colour its cell paints, from the
// theme's own state colours and accents. The families stay the ones the old
// 256-colour styles used: live amber, ready cyan, blocked red, failed orange,
// done green, unproven violet, and quiet dim for a unit with nothing to say.
func fleetStatusRGB(status string) theme.RGB {
	states := FleetTheme.States
	switch status {
	case "working":
		return states["working"].Colour
	case "ready":
		return states["idle"].Colour
	case "blocked", "unreadable", "rejected":
		return states["blocked"].Colour
	case "failed":
		return FleetTheme.Accents[4]
	case "done":
		return states["done"].Colour
	case "unproven":
		return FleetTheme.Accents[2]
	case "waiting", "canceled":
		return FleetTheme.Palette.RailDim
	}
	// planned, and any status the view does not know, read as ordinary text:
	// the old table had no style for them either.
	return FleetTheme.Palette.RailText
}

// fleetStatusBold is the weight the old styles gave a live or failed status.
func fleetStatusBold(status string) bool {
	switch status {
	case "working", "blocked", "failed", "unreadable", "rejected":
		return true
	}
	return false
}

// FleetStatus paints a status cell: its colour and weight name the band, on the
// rail ground the table uses.
func FleetStatus(status, text string) segment.Seg {
	return segment.Seg{
		Text: text,
		FG:   fleetStatusRGB(status),
		BG:   FleetTheme.Palette.RailBG,
		Bold: fleetStatusBold(status),
	}
}

// fleetRule is the full-width rule under the header and above the footer.
func (m fleetViewModel) fleetRule() []segment.Seg {
	return []segment.Seg{FleetDim(strings.Repeat("─", max(0, m.width)))}
}

// FleetSpread puts left and right on one row, right flush against the width,
// with one cell between them when they would otherwise touch.
func FleetSpread(left, right []segment.Seg, width int) []segment.Seg {
	gap := width - segment.SegCells(left) - segment.SegCells(right)
	gap = max(gap, 1)
	out := append(append([]segment.Seg{}, left...), FleetPlain(strings.Repeat(" ", gap)))
	return append(out, right...)
}

// FleetWindow keeps the cursor visible in a fixed number of rows.
func FleetWindow(rows [][]segment.Seg, cursor, n int) [][]segment.Seg {
	if len(rows) <= n {
		return rows
	}
	start := cursor - n/2
	if start < 0 {
		start = 0
	}
	if start+n > len(rows) {
		start = len(rows) - n
	}
	return rows[start : start+n]
}

// FleetBox draws a border round content that is inner cells wide, one cell of
// padding each side. A content row longer than inner is clipped and a shorter
// one is padded, so every row of the box is the same width.
func FleetBox(rows [][]segment.Seg, inner int, border theme.RGB) [][]segment.Seg {
	edge := func(text string) segment.Seg {
		return segment.Seg{Text: text, FG: border, BG: FleetTheme.Palette.RailBG}
	}
	run := func(n int) segment.Seg {
		return segment.Seg{Text: strings.Repeat(FleetTheme.Glyphs.BorderHorizontal, max(0, n)), FG: border, BG: FleetTheme.Palette.RailBG}
	}
	out := make([][]segment.Seg, 0, len(rows)+2)
	out = append(out, []segment.Seg{
		edge(FleetTheme.Glyphs.BorderTopLeft),
		run(inner + 2),
		edge(FleetTheme.Glyphs.BorderTopRight),
	})
	for _, row := range rows {
		row = segment.ClipSegs(row, inner)
		if pad := inner - segment.SegCells(row); pad > 0 {
			row = append(row, FleetPlain(strings.Repeat(" ", pad)))
		}
		line := []segment.Seg{edge(FleetTheme.Glyphs.BorderVertical), FleetPlain(" ")}
		line = append(append(line, row...), FleetPlain(" "), edge(FleetTheme.Glyphs.BorderVertical))
		out = append(out, line)
	}
	out = append(out, []segment.Seg{
		edge(FleetTheme.Glyphs.BorderBottomLeft),
		run(inner + 2),
		edge(FleetTheme.Glyphs.BorderBottomRight),
	})
	return out
}

// FleetOverlay lays box over the last rows of body, flush right. It replaces the
// covered row whole, as the old overlay did: the box needs its air, and a
// half covered row reads as neither.
func FleetOverlay(body, box [][]segment.Seg, width int) [][]segment.Seg {
	out := append([][]segment.Seg{}, body...)
	pad := max(0, width-FleetMaxCells(box))
	offset := len(out) - len(box)
	for i, line := range box {
		y := offset + i
		if y < 0 || y >= len(out) {
			continue
		}
		row := []segment.Seg{FleetPlain(strings.Repeat(" ", pad))}
		out[y] = append(row, line...)
	}
	return out
}

// FleetMaxCells is the widest row of a block, in cells.
func FleetMaxCells(rows [][]segment.Seg) int {
	w := 0
	for _, row := range rows {
		w = max(w, segment.SegCells(row))
	}
	return w
}

// fleetRepoOf labels one repo: the plan's project when it set one, else the
// repo directory's name. A plan that names no repo has no label.
func fleetRepoOf(project, repo string) string {
	if project != "" {
		return project
	}
	if repo == "" {
		return ""
	}
	return filepath.Base(repo)
}

// fleetRepoLabel labels the repo one row belongs to. The project lives on the
// encounter, so the row's own repo picks the encounter: two roots can hold an
// encounter of the same name in different repos. A row whose encounter is not in
// the model falls back to its repo alone.
func fleetRepoLabel(model plan.FleetModel, row plan.FleetRow) string {
	for _, enc := range model.Encounters {
		if enc.Name == row.Encounter && enc.Repo == row.Repo {
			return fleetRepoOf(enc.Project, enc.Repo)
		}
	}
	return fleetRepoOf("", row.Repo)
}

// fleetRepoLabels is every repo the model spans. It is derived from the
// encounters, so the header count and the column agree, and a broken encounter,
// which names no repo, adds nothing.
func fleetRepoLabels(model plan.FleetModel) map[string]bool {
	labels := map[string]bool{}
	for _, enc := range model.Encounters {
		if label := fleetRepoOf(enc.Project, enc.Repo); label != "" {
			labels[label] = true
		}
	}
	return labels
}

// multiRepo reports whether the model spans more than one repo. Only then does
// the frame paint the repo column and the repo count: a single repo, which is
// every fleet before --all, draws the frame it always did.
func (m fleetViewModel) multiRepo() bool {
	return len(fleetRepoLabels(m.model)) > 1
}

// fleetCountsLine is the header's right side: how much the view holds, and the
// repo count once the aggregate spans more than one.
func fleetCountsLine(model plan.FleetModel) string {
	line := fmt.Sprintf("%d encounters · %d units", len(model.Encounters), len(model.Rows))
	if n := len(fleetRepoLabels(model)); n > 1 {
		line += fmt.Sprintf(" · %d repos", n)
	}
	return line
}
