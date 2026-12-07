package planview

import (
	"bytes"
	"fmt"
	"strings"

	"dm/internal/cells"
	"dm/internal/plan"
	"dm/internal/segment"
	"dm/internal/tui"
)

type fleetMetrics struct {
	status  int
	repo    int
	id      int
	lane    int
	pane    int
	branch  int
	changed int
	age     int
}

// metrics measures the columns for the rows about to be drawn. Each column is
// as wide as its widest cell, with the cap the operator's eye needs and the
// floor that keeps a column from vanishing when no row fills it.
func (m fleetViewModel) metrics(items []fleetItem) fleetMetrics {
	mt := fleetMetrics{status: 6, id: 4, lane: 4, pane: 4, branch: 4, changed: 6, age: 4}
	multi := m.multiRepo()
	if multi {
		mt.repo = 4
	}
	for _, it := range items {
		mt.status = max(mt.status, cells.Cells(it.status))
		if multi {
			mt.repo = max(mt.repo, cells.Cells(fleetItemRepo(m.model, it)))
		}
		mt.id = max(mt.id, cells.Cells(it.label))
		mt.lane = max(mt.lane, cells.Cells(fleetItemLane(it)))
		mt.pane = max(mt.pane, cells.Cells(fleetItemPane(it)))
		mt.branch = max(mt.branch, cells.Cells(fleetItemBranch(it)))
		mt.changed = max(mt.changed, cells.Cells(fleetItemChanged(it)))
		mt.age = max(mt.age, cells.Cells(fleetAge(it.lastTouch)))
	}
	mt.repo = min(mt.repo, 16)
	mt.id = min(mt.id, 28)
	mt.lane = min(mt.lane, 20)
	mt.pane = min(mt.pane, 8)
	mt.branch = min(mt.branch, 26)
	return mt
}

// rowLine draws one row: seven fixed cells and the did column. A cell longer
// than its column is elided with the theme's mark. The assembled row can still
// outrun a narrow terminal, so the last rule is the frame's: the cursor row is
// elided with a mark and padded to the edge, and every other row is clipped
// where the old frame clamp cut it, without one.
func (m fleetViewModel) rowLine(it fleetItem, mt fleetMetrics, width int, selected bool) []segment.Seg {
	status := cells.Pad(cells.Elide(it.status, mt.status), mt.status)
	repo := cells.Pad(cells.Elide(fleetItemRepo(m.model, it), mt.repo), mt.repo)
	id := cells.Pad(cells.Elide(it.label, mt.id), mt.id)
	lane := cells.Pad(cells.Elide(fleetItemLane(it), mt.lane), mt.lane)
	pane := cells.Pad(cells.Elide(fleetItemPane(it), mt.pane), mt.pane)
	branch := cells.Pad(cells.Elide(fleetItemBranch(it), mt.branch), mt.branch)
	changed := cells.Pad(cells.Elide(fleetItemChanged(it), mt.changed), mt.changed)
	when := cells.Pad(cells.Elide(fleetAge(it.lastTouch), mt.age), mt.age)
	did := fleetItemDid(it)
	cellsIn := []string{status}
	// The repo column sits where an encounter column would, ahead of the unit:
	// the encounter is already the section's own grouping.
	if mt.repo > 0 {
		cellsIn = append(cellsIn, repo)
	}
	cellsIn = append(cellsIn, id, lane, pane, branch, changed, when, did)
	plain := strings.Join(cellsIn, "  ")
	plain = cells.Elide(plain, max(1, width))
	if selected {
		// The cursor covers the whole row, so the ground reaches the frame edge.
		return []segment.Seg{fleetSelected(cells.Pad(plain, width))}
	}
	state := it.status
	if it.broken {
		state = "blocked"
	}
	runs := []segment.Seg{fleetStatus(state, status), fleetPlain("  ")}
	if mt.repo > 0 {
		runs = append(runs, fleetDim(repo), fleetPlain("  "))
	}
	runs = append(runs,
		fleetBold(id), fleetPlain("  "),
		fleetDim(lane+"  "+pane+"  "+branch+"  "+changed+"  "+when+"  "+did),
	)
	return segment.ClipSegs(runs, max(1, width))
}

func (m fleetViewModel) listLines(width int) ([][]segment.Seg, int) {
	if m.loading {
		// One line, the way the plan pane names its own load: an empty table
		// must not read as an empty fleet.
		return [][]segment.Seg{{fleetDim(plan.Truncate("loading the fleet …", max(1, width)))}}, 0
	}
	items := m.items()
	if len(items) == 0 {
		return [][]segment.Seg{{fleetDim("no encounters under .dungeon")}}, 0
	}
	mt := m.metrics(items)
	var lines [][]segment.Seg
	cursorLine := 0
	selected := m.selectedKey()
	section := -1
	sectionCount := fleetSectionCounts(items)
	for _, it := range items {
		sec := fleetSectionOf(it.status)
		if sec != section {
			if section != -1 {
				lines = append(lines, nil)
			}
			lines = append(lines, []segment.Seg{
				fleetSection(fmt.Sprintf("%s %d", fleetSectionDefs[sec].label, sectionCount[sec])),
			})
			section = sec
		}
		if fleetItemKey(it) == selected {
			cursorLine = len(lines)
		}
		lines = append(lines, m.rowLine(it, mt, width, fleetItemKey(it) == selected))
	}
	return lines, cursorLine
}

// fleetRow is one row of the frame. runs are what the fleet paints, on the rail
// ground the table uses; painted says text is a row another renderer already
// painted, escapes and all, and the frame must not repaint it. The two never
// mix on a row: the plan pane is a block of its own rows.
type fleetRow struct {
	runs    []segment.Seg
	text    string
	painted bool
}

// fleetRuns wraps rows the table painted, so a block of them can stand in a
// frame that also carries rows handed in already painted.
func fleetRuns(rows [][]segment.Seg) []fleetRow {
	out := make([]fleetRow, len(rows))
	for i, row := range rows {
		out[i] = fleetRow{runs: row}
	}
	return out
}

// fit clips the row to width and pads it to it. A row the fleet paints reaches
// the frame edge on the rail ground; a row another renderer painted keeps its
// own SGR and takes plain spaces after it, so no ground is forced on it.
func (r fleetRow) fit(width int) fleetRow {
	if r.painted {
		r.text = padVisible(clipVisible(r.text, width), width)
		return r
	}
	r.runs = segment.ClipSegs(r.runs, width)
	if pad := width - segment.SegCells(r.runs); pad > 0 {
		r.runs = append(r.runs, fleetPlain(strings.Repeat(" ", pad)))
	}
	return r
}

// write hands the row to the screen: a painted row goes in as it was painted, a
// table row as runs the screen paints.
func (r fleetRow) write(s *tui.Screen, y int) {
	if r.painted {
		s.Raw(0, y, r.text)
		return
	}
	s.Row(0, y, r.runs)
}

// render is the whole frame, top down, before the frame is clipped to the
// window. View paints it as text; fill writes it into the runtime's Screen.
func (m fleetViewModel) render() []fleetRow {
	if m.err != nil {
		return fleetRuns([][]segment.Seg{
			{fleetBold("dungeon fleet")},
			nil,
			{fleetPlain(m.err.Error())},
			nil,
			{fleetDim("r retry · q quit")},
			nil,
		})
	}
	if m.overlay == "detail" {
		// The card is a full frame: a card squeezed into the top third is
		// unreadable, and esc brings the split back.
		out := m.header()
		out = append(out, m.detailOverlay()...)
		return fleetRuns(append(out, m.footer()...))
	}
	if m.plan != nil {
		return m.splitView()
	}
	out := m.header()
	if m.overlay == "actions" {
		return fleetRuns(append(out, append(fleetOverlay(m.listBody(), m.actionBox(), m.width), m.footer()...)...))
	}
	return fleetRuns(append(out, append(m.listBody(), m.footer()...)...))
}

// rows is the frame clipped to the window: a frame one line taller than the
// screen scrolls the alt screen and pushes the header off the top, and the
// operator then loses the counts they were reading. The clamp is the guarantee:
// the renderer may be wrong about its budget, the frame still fits.
func (m fleetViewModel) rows() []fleetRow {
	out := m.render()
	if m.height > 0 && len(out) > m.height {
		out = out[:m.height]
	}
	if m.width > 0 {
		for i := range out {
			// Every row reaches the frame edge: the block's rule is the full
			// width, and a row that stopped short would leave the ground behind
			// it to the terminal.
			out[i] = out[i].fit(m.width)
		}
	}
	return out
}

// fill paints the frame into s, one row per screen row. The loop owns the screen
// transitions and the write; this only fills the rows.
func (m fleetViewModel) fill(s *tui.Screen) {
	if s == nil {
		return
	}
	m.width, m.height = s.Cols, s.Rows
	for y, row := range m.rows() {
		if y >= s.Rows {
			break
		}
		row.write(s, y)
	}
}

// View is the frame as text with the runs' escapes: what --once prints and what
// the program in frame.go draws.
func (m fleetViewModel) View() string {
	rows := m.rows()
	var buf bytes.Buffer
	for i, row := range rows {
		if i > 0 {
			buf.WriteByte('\n')
		}
		if row.painted {
			buf.WriteString(row.text)
			continue
		}
		for _, s := range row.runs {
			segment.Write(&buf, s)
		}
	}
	return buf.String()
}

// splitView puts the fleet on top and the open plan underneath. The plan keeps
// its own header, its own footer and its own keys: the split is a geometry,
// not a second renderer.
func (m fleetViewModel) splitView() []fleetRow {
	if m.height < 16 {
		// Too short for two panes: the plan takes the frame, and the fleet keeps
		// only the footer hint that names it.
		out := m.planPane(max(4, m.height-2))
		return append(out, fleetRuns(m.footer())...)
	}
	fleetH, planH := m.splitHeights()
	if m.overlay == "actions" {
		// The box needs its rows, and the plan lends them while it is open.
		fleetH = min(max(fleetH, 10), max(3, m.height-9))
		planH = max(4, m.height-fleetH-2)
	}
	top := m.fleetPane(fleetH)
	if m.overlay == "actions" {
		top = fleetOverlay(top, m.actionBox(), m.width)
	}
	out := append(fleetRuns(top), m.planPane(planH)...)
	return append(out, fleetRuns(m.footer())...)
}

// fleetPane draws the list without the preview, sized to the split.
func (m fleetViewModel) fleetPane(height int) [][]segment.Seg {
	rows := max(1, height-m.headerHeight())
	lines, cursorLine := m.listLines(m.width)
	lines = fleetWindow(lines, cursorLine, rows)
	out := append(m.header(), lines...)
	for len(out) < m.headerHeight()+rows {
		out = append(out, nil)
	}
	return out
}

// planPane draws the open plan at the height the split gives it. The plan
// renders to its own size, so the split hands it one before every frame. Its
// rows come from the same frameLines the standalone loop paints, not from
// View(): the plan's spans keep their own SGR and reach the screen verbatim, so
// the embed cannot drift from the view it embeds.
func (m fleetViewModel) planPane(height int) []fleetRow {
	if m.plan == nil {
		return nil
	}
	if m.planLoading {
		return fleetRuns([][]segment.Seg{{fleetDim(plan.Truncate("loading "+m.planName+" …", max(1, m.width)))}})
	}
	m.plan.width, m.plan.height = m.width, height
	lines := frameLines(*m.plan)
	if len(lines) > height {
		lines = lines[:height]
	}
	out := make([]fleetRow, 0, height)
	for _, line := range lines {
		out = append(out, fleetRow{text: line, painted: true})
	}
	for len(out) < height {
		out = append(out, fleetRow{painted: true})
	}
	return out
}

func (m fleetViewModel) header() [][]segment.Seg {
	counts := fleetSectionCounts(m.items())
	right := fleetDim(fleetCountsLine(m.model))
	var chips []segment.Seg
	for i, sec := range fleetSectionDefs {
		if n := counts[i]; n > 0 {
			chips = append(chips, fleetPlain("  "), fleetStatus(sec.status, fmt.Sprintf("%d %s", n, strings.ToLower(sec.label))))
		}
	}
	out := [][]segment.Seg{
		fleetSpread([]segment.Seg{fleetBold("dungeon fleet")}, []segment.Seg{right}, m.width),
		chips,
		{fleetDim(plan.Truncate(fleetSourceLine(m.model, m.modelAt), max(1, m.width)))},
	}
	if missing := fleetMissingState(m.model); len(missing) > 0 {
		note := "state  no state.json for " + strings.Join(missing, ", ") + ": those units read as planned"
		out = append(out, []segment.Seg{fleetStatus("blocked", plan.Truncate(note, max(1, m.width)))})
	}
	return append(out, m.fleetRule())
}

// headerHeight counts the rows header draws, so the list keeps the frame
// inside the terminal.
func (m fleetViewModel) headerHeight() int {
	h := 4 // title, chips, sources, rule
	if len(fleetMissingState(m.model)) > 0 {
		h++
	}
	return h
}

func (m fleetViewModel) listBody() [][]segment.Seg {
	room := max(6, m.height-m.headerHeight()-2) // 2 is the footer rule and its key line
	previewH := min(10, max(3, room/3))
	rows := max(3, room-previewH)
	lines, cursorLine := m.listLines(m.width)
	out := fleetWindow(lines, cursorLine, rows)
	for len(out) < rows {
		out = append(out, nil)
	}
	return append(out, m.previewRows(previewH)...)
}

func (m fleetViewModel) previewRows(height int) [][]segment.Seg {
	head := []segment.Seg{fleetSection("PREVIEW")}
	if m.previewFor != "" {
		head = append(head, fleetPlain(" "), fleetDim(m.previewHeader))
	}
	rows := [][]segment.Seg{m.fleetRule(), head}
	if m.previewErr != "" {
		// The error stands even when a report fills the pane: a dead lane
		// reading as a live one is the failure this view must not make.
		rows = append(rows, []segment.Seg{fleetStatus("blocked", plan.Truncate("! "+m.previewErr, max(1, m.width)))})
	}
	room := max(1, height-len(rows))
	var text []string
	if m.preview != "" {
		text = strings.Split(strings.ReplaceAll(m.preview, "\t", "    "), "\n")
		for i := range text {
			text[i] = plan.Truncate(text[i], max(1, m.width))
		}
		if len(text) > room {
			text = text[len(text)-room:]
		}
	} else if m.previewErr == "" {
		rows = append(rows, []segment.Seg{fleetDim("no lane selected")})
	}
	for _, line := range text {
		rows = append(rows, []segment.Seg{fleetPlain(line)})
	}
	return rows
}

func (m fleetViewModel) detailOverlay() [][]segment.Seg {
	it, ok := m.selectedItem()
	if !ok {
		return [][]segment.Seg{{fleetDim("no row selected")}}
	}
	inner := max(30, min(m.width-6, 110))
	var rows [][]segment.Seg
	switch {
	case it.broken:
		rows = detailBrokenRows(it, inner)
	case it.summary:
		rows = detailSummaryRows(it, inner)
	default:
		rows = m.detailUnitRows(it, inner)
	}
	rows = append(rows, m.detailPreviewRows(inner)...)
	// The text the card is built from ends on a newline, and the box it was
	// drawn in kept that last empty line.
	rows = append(rows, nil)
	return fleetBox(rows, inner, fleetTheme.Palette.RailDim)
}

// detailBrokenRows is the card for a unit whose plan could not be read: the
// reason is the whole card.
func detailBrokenRows(it fleetItem, inner int) [][]segment.Seg {
	rows := [][]segment.Seg{
		{fleetBold(it.label), fleetPlain("  "), fleetStatus("blocked", "unreadable")},
		nil,
	}
	for _, line := range strings.Split(wrap(it.err, inner), "\n") {
		rows = append(rows, []segment.Seg{fleetPlain(plan.Truncate(line, inner))})
	}
	return rows
}

// detailSummaryRows is the card for a folded encounter: what the fold holds,
// how much of it, and whether anything in it is still live.
func detailSummaryRows(it fleetItem, inner int) [][]segment.Seg {
	noun := fleetFoldedNoun(it)
	rows := [][]segment.Seg{
		{fleetBold(it.label), fleetPlain("  "), fleetStatus(it.status, noun)},
		nil,
		{fleetPlain(plan.Truncate(fmt.Sprintf("%d %s units · newest %s", it.count, noun, fleetAge(it.lastTouch)), inner))},
	}
	if it.live {
		rows = append(rows, []segment.Seg{fleetDim("the encounter still has units outside this fold")})
	} else {
		rows = append(rows, []segment.Seg{fleetDim("nothing live in this encounter")})
	}
	return rows
}

// detailUnitRows is the card for one unit: its id and state, then the fields a
// reader needs, then the source the numbers came from.
func (m fleetViewModel) detailUnitRows(it fleetItem, inner int) [][]segment.Seg {
	row := it.row
	rows := [][]segment.Seg{
		{
			fleetBold(row.ID), fleetPlain("  "), fleetStatus(row.Status, row.Status),
			fleetDim(fmt.Sprintf("  %s %s", row.Role, row.Minion)),
		},
		nil,
	}
	for _, field := range m.detailFields(row) {
		rows = append(rows, []segment.Seg{
			fleetDim(fmt.Sprintf("%-14s", field[0])),
			fleetPlain(plan.Truncate(field[1], max(1, inner-14))),
		})
	}
	return append(rows, []segment.Seg{fleetDim(plan.Truncate(fleetSourceLine(m.model, m.modelAt), max(1, inner)))})
}

// detailFields is the labelled facts one unit contributes to its card.
func (m fleetViewModel) detailFields(row plan.FleetRow) [][2]string {
	fields := [][2]string{
		{"encounter", row.Encounter},
		{"pane", fleetPane(row)},
		{"branch", fleetBranch(row)},
		{"worktree", orUnknown(row.Worktree)},
		{"changed", fleetChanged(row)},
		{"ahead / dirty", fleetAheadDirty(row)},
		{"accept", orDash(row.Accept)},
		{"last report", "-"},
		{"last touch", fleetAge(fleetRowTouch(row))},
	}
	if row.LastReport != nil {
		fields[7][1] = fleetAge(*row.LastReport)
	}
	if row.Worktree != "" {
		switch {
		case row.Review != nil && row.Review.Session != "":
			fields = append(fields, [2]string{"hunk session", row.Review.Session})
		case !m.model.Sources.Hunk.Available:
			fields = append(fields, [2]string{"hunk session", "unknown, hunk could not be asked"})
		default:
			fields = append(fields, [2]string{"hunk session", "none open"})
		}
	}
	if row.WT != nil {
		fields = append(fields, [2]string{"checks", fleetChecks(row.WT.Checks)})
		if row.WT.PR != nil {
			fields = append(fields, [2]string{"pull request", fleetPR(row.WT.PR)})
		}
	} else if row.Worktree != "" {
		fields = append(fields, [2]string{"wt", "no fact for this worktree, changed and checks unknown"})
	}
	if fleetStateMissing(m.model, row.Encounter) {
		fields = append(fields, [2]string{"state", "no state.json, this unit reads as planned"})
	}
	return fields
}

// detailPreviewRows is the report preview under the card: the lane's own text,
// or the reason there is none.
func (m fleetViewModel) detailPreviewRows(inner int) [][]segment.Seg {
	if m.preview != "" {
		rows := [][]segment.Seg{nil, {fleetSection("PREVIEW")}}
		if m.previewErr != "" {
			rows = append(rows, []segment.Seg{fleetStatus("blocked", plan.Truncate("! "+m.previewErr, inner))})
		}
		preview := strings.Split(strings.ReplaceAll(m.preview, "\t", "    "), "\n")
		if len(preview) > 12 {
			preview = preview[len(preview)-12:]
		}
		for _, line := range preview {
			rows = append(rows, []segment.Seg{fleetPlain(plan.Truncate(line, inner))})
		}
		return rows
	}
	if m.previewErr != "" {
		return [][]segment.Seg{nil, {fleetDim(plan.Truncate(m.previewErr, inner))}}
	}
	return nil
}

func (m fleetViewModel) actionBox() [][]segment.Seg {
	rows := [][]segment.Seg{{fleetDim("space"), fleetPlain("   "), fleetDim("esc closes")}}
	for i, action := range fleetActions {
		line := fmt.Sprintf("%s  %s", action.key, action.label)
		if i == m.action {
			rows = append(rows, []segment.Seg{fleetSelected(line)})
			continue
		}
		rows = append(rows, []segment.Seg{fleetPlain(line)})
	}
	return fleetBox(rows, fleetMaxCells(rows), fleetTheme.Accents[0])
}

func (m fleetViewModel) footer() [][]segment.Seg {
	keys := "j/k move · enter plan · d detail · space actions · q quit"
	if m.plan != nil {
		keys = "FLEET · tab plan · j/k move · enter plan · d detail · space actions · q quit"
		if m.focus == "plan" {
			keys = "PLAN · tab fleet · esc back · ctrl+c quit"
		}
	}
	if m.overlay == "detail" {
		keys = "esc close · q quit"
	}
	if m.overlay == "actions" {
		keys = "f/h/c/e run · j/k choose · enter run · esc close · q quit"
	}
	if m.notice != "" {
		keys = m.notice
	}
	return [][]segment.Seg{m.fleetRule(), {fleetDim(keys)}}
}
