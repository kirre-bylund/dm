package planview

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"dm/internal/cells"
	"dm/internal/plan"
	"dm/internal/theme"
)

// The overlay is the per-unit detail pane: what the unit is, what it waits for,
// and the files kept with it. The list can only show a row; a brief or a report
// needs somewhere to be read.
//
// The pane paints theme styles into strings, the way the other renderers touch
// the frame. Nothing here talks to a terminal.

var (
	// ovBoldStyle is a name: the unit id, a reader's file, a section heading.
	ovBoldStyle = theme.Style{Attrs: theme.AttrBold}
	// ovDimStyle is the second voice: the lane, the counts, the hint, and the
	// metadata beside a file.
	ovDimStyle = theme.Style{Attrs: theme.AttrFaint}
	// ovSectionStyle names a block without competing with the rows under it.
	ovSectionStyle = theme.Style{Attrs: theme.AttrBold | theme.AttrFaint}
	// ovSelectedStyle is the row the cursor is on: inverse, so it reads as one
	// bar whatever its text.
	ovSelectedStyle = theme.Style{Attrs: theme.AttrBold | theme.AttrReverse}

	// ovMatchStyle is every other hit on screen: the reader must show why a line
	// matched without hiding the current one. Yellow on black, from the theme's
	// palette.
	ovMatchStyle = theme.Style{Fg: ovBlack, Bg: ovColour(theme.PaletteRGB(220))}
	// ovCurrentMatchStyle is the hit n and N sit on, so a cycle lands somewhere
	// the eye can find.
	ovCurrentMatchStyle = theme.Style{Fg: ovBlack, Bg: ovColour(theme.PaletteRGB(39)), Attrs: theme.AttrBold}

	// ovBlack is the text colour on a match: the highlight is the ground, and
	// black keeps the ratio on the light palette entries.
	ovBlack = theme.RGBColor(0, 0, 0)

	// ovStatusStyles is the unit's state in colour. The entries are the xterm
	// palette numbers the old table named, so the pane reads the same on a 256
	// colour terminal.
	ovStatusStyles = map[string]theme.Style{
		"blocked":  {Fg: ovColour(theme.PaletteRGB(203)), Attrs: theme.AttrBold},
		"failed":   {Fg: ovColour(theme.PaletteRGB(214)), Attrs: theme.AttrBold},
		"working":  {Fg: ovColour(theme.PaletteRGB(42)), Attrs: theme.AttrBold},
		"ready":    {Fg: ovColour(theme.PaletteRGB(220))},
		"waiting":  ovDimStyle,
		"unproven": {Fg: ovColour(theme.PaletteRGB(213))},
		"rejected": {Fg: ovColour(theme.PaletteRGB(203))},
		"done":     {Fg: ovColour(theme.PaletteRGB(71))},
		"canceled": ovDimStyle,
	}

	// ovGlyphs is the box the cards sit in. The theme's rounded border is the
	// shape the cards had, so a border has a single source.
	ovGlyphs = theme.DefaultTheme().Glyphs
)

// ovPaint writes text with one style. An empty style writes the text alone: a
// pane of plain prose must not carry an escape per run, and a line that has
// nothing to say keeps its cells.
func ovPaint(st theme.Style, text string) string {
	if text == "" {
		return ""
	}
	if st == (theme.Style{}) {
		return text
	}
	return st.SGR() + text + "\x1b[0m"
}

// ovColour is a theme colour as a style colour.
func ovColour(c theme.RGB) theme.Color {
	return theme.RGBColor(uint8(c.R), uint8(c.G), uint8(c.B))
}

// ovStatusOf is a unit's state in colour. A state the table does not name is
// plain: the pane shows the word either way.
func ovStatusOf(status string) theme.Style {
	return ovStatusStyles[status]
}

// ovWrapLines wraps s to width and splits it into lines. An empty string is one
// empty line, so a block with nothing to say still keeps its place.
func ovWrapLines(s string, width int) []string {
	return strings.Split(wrap(s, width), "\n")
}

// ovFrame draws the card's box: the theme's rounded border, one cell of padding
// each side, and content exactly width-2 cells wide. width counts the padding
// inside it, which is how the old style sized a card: the box is width+2 cells
// wide and the text column is width-2, so a card keeps the columns it had.
//
// The frame wraps each line to the column too. The pane wraps its text to the
// card's width, and the old style wrapped that result again to its text column;
// a line two cells too wide therefore left its last word on the next row. That
// is the card's reading geometry, quirk included, so it is written here rather
// than at every call site. The rows the pane builds are strings already, so the
// frame pads and wraps by visible cells, never by escapes.
func ovFrame(width int, lines []string) []string {
	column := max(1, width-2)
	bar := strings.Repeat(ovGlyphs.BorderHorizontal, width)
	out := make([]string, 0, len(lines)+2)
	out = append(out, ovGlyphs.BorderTopLeft+bar+ovGlyphs.BorderTopRight)
	for _, line := range lines {
		for _, part := range ovWrapLine(line, column) {
			out = append(out, ovGlyphs.BorderVertical+" "+ovPad(part, column)+" "+ovGlyphs.BorderVertical)
		}
	}
	return append(out, ovGlyphs.BorderBottomLeft+bar+ovGlyphs.BorderBottomRight)
}

// ovWrapLine re-wraps one painted line to column visible cells, breaking at a
// space and keeping every escape with the text it paints. A line that already
// fits is returned as it is, and a line with no space to break at is clipped to
// the column.
func ovWrapLine(line string, column int) []string {
	var out []string
	for {
		if ovCells(line) <= column {
			return append(out, line)
		}
		at, ok := ovBreakAt(line, column)
		if !ok {
			return append(out, clipVisible(line, column))
		}
		out = append(out, line[:at])
		line = strings.TrimLeft(line[at:], " ")
	}
}

// ovBreakAt is the byte offset of the last space in line whose visible prefix
// fits column, and false when there is no such space.
func ovBreakAt(line string, column int) (int, bool) {
	at, width := -1, 0
	for i := 0; i < len(line); {
		if n := escapeLen(line[i:]); n > 0 {
			i += n
			continue
		}
		r, size := utf8.DecodeRuneInString(line[i:])
		if r == ' ' && width <= column {
			at = i
		}
		width += cells.Cells(string(r))
		if width > column && at < 0 {
			return -1, false
		}
		i += size
	}
	return at, at >= 0
}

// ovPad fills a painted line on the right to width visible cells. A line that
// already fills the box is left alone: the frame clips none of it.
func ovPad(line string, width int) string {
	if n := width - ovCells(line); n > 0 {
		return line + strings.Repeat(" ", n)
	}
	return line
}

// ovPlace centres a card in a width by height region and returns the lines as
// one string, the blank rows included. The frame clamp trims whatever the
// region cannot hold; a short card sits in the middle of what is left.
func ovPlace(lines []string, width, height int) string {
	if len(lines) == 0 {
		return ""
	}
	left := max(0, (width-ovCells(lines[0]))/2)
	top := max(0, (height-len(lines))/2)
	out := make([]string, 0, max(height, len(lines)))
	pad := strings.Repeat(" ", left)
	for i := 0; i < top; i++ {
		out = append(out, "")
	}
	for _, line := range lines {
		out = append(out, pad+line)
	}
	for len(out) < height {
		out = append(out, "")
	}
	return strings.Join(out, "\n")
}

// ovCells is a painted line's visible width. The pane measures its own lines
// to pad them, so it must count what the terminal shows, not the escapes.
func ovCells(line string) int {
	return cells.Cells(ovPlain(line))
}

// ovPlain is a painted line without its escapes. It walks the same sequences
// escapeLen finds, so the reader's search and the frame's padding both read the
// text and never a colour parameter.
func ovPlain(line string) string {
	if !strings.ContainsRune(line, 0x1b) {
		return line
	}
	var b strings.Builder
	for i := 0; i < len(line); {
		if n := escapeLen(line[i:]); n > 0 {
			i += n
			continue
		}
		b.WriteByte(line[i])
		i++
	}
	return b.String()
}

type artifact struct {
	Path  string
	Label string
	Size  int64
	Mod   time.Time
	Err   string
}

// artifacts is the detail overlay's view of one unit's files.
func (m viewModel) artifacts(u plan.UnitRow) []artifact {
	return unitArtifacts(m.state, m.statePath, u.ID)
}

// unitArtifacts resolves the files a unit keeps: the ones attached by hand,
// then the brief and report a dispatch writes under the encounter directory,
// which is the plan's own .dungeon/ so they live as long as the plan does.
func unitArtifacts(st plan.State, statePath, unit string) []artifact {
	var out []artifact
	seen := map[string]bool{}

	dir := filepath.Dir(statePath)
	// A label is the shortest name that is unambiguous on screen: relative to
	// the state directory when the file lives there, else to home.
	label := func(path string) string {
		if rel, err := filepath.Rel(dir, path); err == nil && !strings.HasPrefix(rel, "..") {
			return rel
		}
		if home, err := os.UserHomeDir(); err == nil {
			if rel, err := filepath.Rel(home, path); err == nil && !strings.HasPrefix(rel, "..") {
				return "~/" + rel
			}
		}
		return path
	}

	add := func(path string) {
		if path == "" || seen[path] {
			return
		}
		seen[path] = true
		a := artifact{Path: path, Label: label(path)}
		if info, err := os.Stat(path); err != nil {
			a.Err = "missing"
		} else if info.IsDir() {
			a.Err = "directory"
		} else {
			a.Size, a.Mod = info.Size(), info.ModTime()
		}
		out = append(out, a)
	}

	if us, ok := st.Units[unit]; ok {
		for _, f := range us.Files {
			add(f)
		}
	}
	add(filepath.Join(dir, "briefs", unit+".md"))
	add(filepath.Join(dir, "reports", unit+".md"))
	return out
}

func (m viewModel) detailOverlay() string {
	u, ok := m.cardRow()
	if !ok {
		return ovPaint(ovDimStyle, "no units")
	}
	inner := max(20, min(m.width-6, 110))
	var lines []string

	lines = append(lines,
		ovPaint(ovBoldStyle, u.ID)+"  "+ovPaint(ovStatusOf(u.Status), u.Status)+
			ovPaint(ovDimStyle, fmt.Sprintf("  %s %s", u.Role, u.Minion)),
		"")
	lines = append(lines, ovWrapLines(u.Goal, inner)...)
	lines = append(lines, "")

	deps := fmt.Sprintf("deps %d/%d", u.DepsDone, u.DepsTotal)
	if len(u.WaitsOn) > 0 {
		deps += " · waits " + strings.Join(u.WaitsOn, " ")
	}
	if u.Pane != "" {
		deps += " · pane " + u.Pane
		if u.Agent != "" {
			deps += " (" + u.Agent + ")"
		}
	}
	lines = append(lines, ovPaint(ovDimStyle, plan.Truncate(deps, inner)))
	if u.Note != "" {
		lines = append(lines, ovWrapLines("note: "+u.Note, inner)...)
	}

	files := m.artifacts(u)
	if u.Link != "" {
		lines = append(lines, "", ovPaint(ovSectionStyle, "LINK"), plan.Truncate(u.Link, inner))
	}
	lines = append(lines, "", ovPaint(ovSectionStyle, fmt.Sprintf("FILES %d", len(files))))
	for i, a := range files {
		mark := " "
		if i == m.artIdx {
			mark = "▸"
		}
		meta := a.Err
		if meta == "" {
			meta = fmt.Sprintf("%s  %s", humanSize(a.Size), plan.Age(a.Mod.UTC().Format(time.RFC3339)))
		}
		label := fmt.Sprintf("%s %s", mark, a.Label)
		line := label + "  " + meta
		switch {
		case i == m.artIdx:
			// The cursor's row is one inverse bar: the metadata loses its own
			// weight so the ground holds the whole line.
			line = ovPaint(ovSelectedStyle, plan.Truncate(line, inner))
		case ovCells(line) <= inner:
			line = label + "  " + ovPaint(ovDimStyle, meta)
		default:
			line = plan.Truncate(line, inner)
		}
		lines = append(lines, line)
	}
	if len(files) == 0 {
		lines = append(lines, ovPaint(ovDimStyle, "none. attach one with: dm plan attach "+u.ID+" <path>"))
	}

	if us, ok := m.state.Units[u.ID]; ok && len(us.History) > 0 {
		lines = append(lines, "", ovPaint(ovSectionStyle, "HISTORY"))
		start := max(0, len(us.History)-5)
		for _, c := range us.History[start:] {
			when := c.At
			if t, err := time.Parse(time.RFC3339, c.At); err == nil {
				when = t.Local().Format("15:04")
			}
			line := fmt.Sprintf("%s %s → %s", when, orDash(c.From), c.To)
			if c.Note != "" {
				line += "  " + c.Note
			}
			for _, wrapped := range ovWrapLines(line, inner) {
				lines = append(lines, ovPaint(ovDimStyle, wrapped))
			}
		}
	}

	// The card closes on one empty row: the pane built its body as text ending
	// in a newline, so the box has always held that last row.
	lines = append(lines, "")

	back := "d close"
	if m.cardID != "" {
		back = "esc back"
	}
	box := ovFrame(inner, lines)
	hint := ovPaint(ovDimStyle, "j/k file · enter read · "+back)
	return ovPlace(box, m.width, max(4, m.height-5)) + "\n" + hint
}

// readerDisplay is what the reader draws: rendered markdown when the file was
// rendered at this width, else the source lines. Nothing here renders.
func (m viewModel) readerDisplay() []string {
	if len(m.readerRendered) > 0 {
		return m.readerRendered
	}
	return m.readerLines
}

// renderReader turns the source into display lines once, when the file is
// opened and again only when the pane's width changes. Rendering in the frame
// path made every keystroke pay for a full markdown parse.
func (m *viewModel) renderReader() {
	m.readerRendered = nil
	if !isMarkdown(m.reader) || len(m.readerLines) == 0 || len(m.readerLines) > 2000 {
		m.readerWidth = 0
		return
	}
	width := max(40, m.width-8)
	if width == m.readerWidth && len(m.readerRendered) > 0 {
		return
	}
	m.readerRendered = renderMarkdown(strings.Join(m.readerLines, "\n"), width)
	m.readerWidth = width
}

func (m viewModel) readerView() string {
	inner := max(20, m.width-6)
	rows := max(3, m.height-8)
	lines := m.readerDisplay()
	body := []string{ovPaint(ovDimStyle, "empty file")}
	if len(lines) > 0 {
		end := min(len(lines), m.readerTop+rows)
		body = m.paintedLines(lines, end)
	}
	title := fmt.Sprintf("%s  %d lines", filepath.Base(m.reader), len(lines))
	box := append([]string{ovPaint(ovBoldStyle, title)}, body...)
	for len(box) < rows {
		box = append(box, "")
	}
	return ovPlace(ovFrame(inner, box), m.width, max(4, m.height-5)) + "\n" +
		ovPaint(ovDimStyle, m.readerHint())
}

// readerHint is the reader footer. The search prompt takes it over while the
// operator types, and the match count stays after enter so n and N make sense.
func (m viewModel) readerHint() string {
	count := "no match"
	if len(m.matches) > 0 {
		count = fmt.Sprintf("%d/%d", m.matchIdx+1, len(m.matches))
	}
	switch {
	case m.searching:
		return "/" + m.query + "▏  " + count + " · enter keep · esc cancel"
	case m.query != "":
		return "/" + m.query + "  " + count + " · n next · N prev · esc back"
	}
	return "j/k scroll · esc back · d close"
}

// paintedLines is the visible slice of the reader, with the search painted in.
// A hit is painted on the display line the matches point at, so what the
// operator scrolls to and what lights up are the same line.
func (m viewModel) paintedLines(lines []string, end int) []string {
	out := append([]string(nil), lines[m.readerTop:end]...)
	if m.query == "" || len(m.matches) == 0 {
		return out
	}
	current := -1
	if m.matchIdx >= 0 && m.matchIdx < len(m.matches) {
		current = m.matches[m.matchIdx]
	}
	for i := range out {
		line := m.readerTop + i
		if !holdsLine(m.matches, line) {
			continue
		}
		style := ovMatchStyle
		if line == current {
			style = ovCurrentMatchStyle
		}
		out[i] = highlightANSI(out[i], m.query, style)
	}
	return out
}

// holdsLine reports whether line is one of the sorted match lines.
func holdsLine(matches []int, line int) bool {
	i := sort.SearchInts(matches, line)
	return i < len(matches) && matches[i] == line
}

// highlightANSI paints every case-insensitive occurrence of query in style. It
// matches the visible text only: an escape sequence is never a hit, so a query
// such as "m" cannot land inside a colour code.
func highlightANSI(line, query string, style theme.Style) string {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return line
	}
	// plain is the visible text and at maps each of its bytes to the byte it
	// starts at in line, escapes included.
	var plain strings.Builder
	var at []int
	for i := 0; i < len(line); {
		if n := escapeLen(line[i:]); n > 0 {
			i += n
			continue
		}
		at = append(at, i)
		plain.WriteByte(line[i])
		i++
	}
	vis := plain.String()
	lower := strings.ToLower(vis)
	if len(lower) != len(vis) {
		// Case folding changed the byte count, so offsets no longer map. Leave
		// the line alone rather than paint the wrong span.
		return line
	}
	var b strings.Builder
	from, prev := 0, 0
	for {
		j := strings.Index(lower[from:], q)
		if j < 0 {
			break
		}
		start, finish := from+j, from+j+len(q)
		rawStart := at[start]
		rawEnd := len(line)
		if finish < len(at) {
			rawEnd = at[finish]
		}
		b.WriteString(line[prev:rawStart])
		b.WriteString(ovPaint(style, vis[start:finish]))
		prev = rawEnd
		from = finish
	}
	if prev == 0 {
		return line
	}
	b.WriteString(line[prev:])
	return b.String()
}

// escapeLen is the byte length of the escape sequence line starts with, or 0
// when it starts with none. The markdown renderer emits SGR, and the reader
// must not read a parameter as text.
func escapeLen(line string) int {
	if len(line) == 0 || line[0] != 0x1b {
		return 0
	}
	if len(line) == 1 {
		return 1
	}
	switch line[1] {
	case '[': // CSI: parameters, then one final byte in @ to ~
		for i := 2; i < len(line); i++ {
			if line[i] >= 0x40 && line[i] <= 0x7e {
				return i + 1
			}
		}
		return len(line)
	case ']': // OSC ends at BEL or ST
		for i := 2; i < len(line); i++ {
			if line[i] == 0x07 {
				return i + 1
			}
			if line[i] == 0x1b && i+1 < len(line) && line[i+1] == '\\' {
				return i + 2
			}
		}
		return len(line)
	}
	return 2
}

// readerMatches lists the display lines holding the query, case folded. The
// display is what the operator sees, so a hit is a line on screen, not a source
// line: the rendered line numbers are the ones the reader scrolls by.
func readerMatches(lines []string, query string) []int {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return nil
	}
	var out []int
	for i, line := range lines {
		if strings.Contains(strings.ToLower(ovPlain(line)), q) {
			out = append(out, i)
		}
	}
	return out
}

// searchReader recomputes the matches and jumps to the first one at or after
// the line the search started on, so refining a query keeps its place in the
// file instead of snapping back to the top.
func (m *viewModel) searchReader() {
	m.matches = readerMatches(m.readerDisplay(), m.query)
	if len(m.matches) == 0 {
		m.matchIdx = 0
		return
	}
	m.matchIdx = 0
	for i, line := range m.matches {
		if line >= m.searchTop {
			m.matchIdx = i
			break
		}
	}
	m.readerTop = m.matches[m.matchIdx]
}

// jumpMatch moves to a match and wraps at either end.
func (m *viewModel) jumpMatch(i int) {
	if len(m.matches) == 0 {
		return
	}
	n := len(m.matches)
	m.matchIdx = ((i % n) + n) % n
	m.readerTop = m.matches[m.matchIdx]
}

// reflowSearch re-finds the query after a re-render, which changes the display
// lines the matches point into. The match index survives.
func (m *viewModel) reflowSearch() {
	if m.query == "" {
		return
	}
	m.matches = readerMatches(m.readerDisplay(), m.query)
	m.jumpMatch(m.matchIdx)
}

// searchKey drives the reader's search prompt. Typing refines the query and
// previews the first hit; enter keeps it, esc puts the reader back where the
// search started.
func (m *viewModel) searchKey(key string) {
	switch key {
	case "esc":
		m.searching = false
		m.query, m.matches, m.matchIdx = "", nil, 0
		m.readerTop = m.searchTop
	case "enter":
		m.searching = false
		if len(m.matches) == 0 && m.query != "" {
			m.notice = "no match for " + m.query
		}
	case "ctrl+u":
		m.query, m.matches, m.matchIdx = "", nil, 0
		m.readerTop = m.searchTop
	case "backspace":
		if r := []rune(m.query); len(r) > 0 {
			m.query = string(r[:len(r)-1])
			m.searchReader()
		}
	default:
		if len([]rune(key)) == 1 {
			m.query += key
			m.searchReader()
		}
	}
}

func (m *viewModel) openArtifact() {
	u, ok := m.cardRow()
	if !ok {
		return
	}
	files := m.artifacts(u)
	if len(files) == 0 || m.artIdx >= len(files) {
		return
	}
	a := files[m.artIdx]
	if a.Err != "" {
		return
	}
	data, err := os.ReadFile(a.Path)
	if err != nil {
		m.reader, m.readerLines = a.Path, []string{"error: " + err.Error()}
	} else {
		m.reader = a.Path
		m.readerLines = strings.Split(strings.ReplaceAll(string(data), "\t", "    "), "\n")
		if len(m.readerLines) > 5000 {
			m.readerLines = m.readerLines[:5000]
		}
	}
	m.readerTop = 0
	m.searching, m.query, m.matches, m.matchIdx = false, "", nil, 0
	m.overlay = "reader"
	m.renderReader()
}

func (m *viewModel) handleOverlayKey(key string) bool {
	switch m.overlay {
	case "detail":
		switch key {
		case "d":
			m.closeCard()
		case "esc":
			m.closeCard()
		case "j", "down", "tab", "l", "right":
			if n := len(m.artifacts(m.mustSelected())); n > 0 {
				m.artIdx = (m.artIdx + 1) % n
			}
		case "k", "up", "shift+tab", "h", "left":
			if n := len(m.artifacts(m.mustSelected())); n > 0 {
				m.artIdx = (m.artIdx + n - 1) % n
			}
		case "enter":
			m.openArtifact()
		default:
			return false
		}
		return true
	case "loop":
		rows := m.selectedLoopRounds()
		switch key {
		case "esc", "d":
			m.overlay, m.cardID = "", ""
		case "j", "down":
			if len(rows) > 0 {
				m.roundIdx = (m.roundIdx + 1) % len(rows)
			}
		case "k", "up":
			if len(rows) > 0 {
				m.roundIdx = (m.roundIdx + len(rows) - 1) % len(rows)
			}
		case "g", "home":
			m.roundIdx = 0
		case "G", "end":
			if len(rows) > 0 {
				m.roundIdx = len(rows) - 1
			}
		case "enter":
			m.openRoundCard()
		default:
			return false
		}
		return true
	case "reader":
		if m.searching {
			m.searchKey(key)
			return true
		}
		switch key {
		case "/":
			m.searching = true
			m.searchTop = m.readerTop
		case "n":
			m.jumpMatch(m.matchIdx + 1)
		case "N":
			m.jumpMatch(m.matchIdx - 1)
		case "j", "down":
			if m.readerTop+1 < len(m.readerDisplay()) {
				m.readerTop++
			}
		case "k", "up":
			if m.readerTop > 0 {
				m.readerTop--
			}
		case "g", "home":
			m.readerTop = 0
		case "G", "end":
			m.readerTop = max(0, len(m.readerDisplay())-1)
		case "esc", "d", "enter":
			m.query, m.matches, m.matchIdx = "", nil, 0
			m.overlay = "detail"
		default:
			return false
		}
		return true
	}
	return false
}

func (m viewModel) mustSelected() plan.UnitRow {
	u, _ := m.cardRow()
	return u
}

// closeCard closes a card. A card opened from the loop timeline goes back to
// the timeline; every other card returns to the list.
func (m *viewModel) closeCard() {
	if m.cardID != "" {
		m.cardID = ""
		m.overlay = "loop"
		return
	}
	m.overlay = ""
}

// A loop round pairs a review with the fix it judges. The final review has no
// fix of its own: it judges the last round's fix.
type loopRoundRow struct {
	Round     int
	Final     bool
	Review    plan.UnitRow
	Fix       plan.UnitRow
	hasReview bool
	hasFix    bool
}

// loopRounds is one row per round, plus the final review when the loop has
// generated units. A loop with no generated units has no timeline rows.
func (m viewModel) loopRounds(l plan.LoopRow) []loopRoundRow {
	if len(l.Units) == 0 || l.Rounds < 1 {
		return nil
	}
	rows := make([]loopRoundRow, l.Rounds)
	for i := range rows {
		rows[i].Round = i + 1
	}
	var final *loopRoundRow
	for _, id := range l.Units {
		kind, round, ok := plan.LoopChildKind(l.ID, id)
		if !ok {
			continue
		}
		u := m.unitByID(id)
		if u.ID == "" {
			continue
		}
		if kind == "review" && round == l.Rounds+1 {
			final = &loopRoundRow{Round: round, Final: true, Review: u, hasReview: true}
			continue
		}
		if round < 1 || round > l.Rounds {
			continue
		}
		switch kind {
		case "review":
			rows[round-1].Review, rows[round-1].hasReview = u, true
		case "fix":
			rows[round-1].Fix, rows[round-1].hasFix = u, true
		}
	}
	if final != nil {
		rows = append(rows, *final)
	}
	return rows
}

func (m viewModel) selectedLoop() *plan.LoopRow {
	return m.snapLoop(m.selectedID())
}

func (m viewModel) selectedLoopRounds() []loopRoundRow {
	l := m.selectedLoop()
	if l == nil {
		return nil
	}
	return m.loopRounds(*l)
}

// currentRoundIndex opens the timeline on the loop's current round.
func (m viewModel) currentRoundIndex(l plan.LoopRow) int {
	rows := m.loopRounds(l)
	if len(rows) == 0 {
		return 0
	}
	for i, r := range rows {
		if !r.Final && r.Round == l.Round {
			return i
		}
	}
	return min(max(l.Round-1, 0), len(rows)-1)
}

// roundPick is the unit a round's card and lane mean: the live one when there
// is one, else the review that judges the round.
func (m viewModel) roundPick(r loopRoundRow) (plan.UnitRow, bool) {
	candidates := make([]plan.UnitRow, 0, 2)
	if r.hasReview {
		candidates = append(candidates, r.Review)
	}
	if r.hasFix {
		candidates = append(candidates, r.Fix)
	}
	if len(candidates) == 0 {
		return plan.UnitRow{}, false
	}
	for _, working := range []bool{true, false} {
		for _, u := range candidates {
			if u.Status == "working" && (!working || u.Pane != "") {
				return u, true
			}
		}
	}
	for _, u := range candidates {
		if u.Pane != "" {
			return u, true
		}
	}
	return candidates[0], true
}

func (m viewModel) roundUnit() (plan.UnitRow, bool) {
	rows := m.selectedLoopRounds()
	if m.roundIdx < 0 || m.roundIdx >= len(rows) {
		return plan.UnitRow{}, false
	}
	return m.roundPick(rows[m.roundIdx])
}

// liveLoopUnit is the loop's live lane, used when space f is pressed on the
// summary row itself.
func (m viewModel) liveLoopUnit(l plan.LoopRow) (plan.UnitRow, bool) {
	var any plan.UnitRow
	for _, id := range l.Units {
		u := m.unitByID(id)
		if u.ID == "" {
			continue
		}
		if any.ID == "" {
			any = u
		}
		if u.Status == "working" && u.Pane != "" {
			return u, true
		}
	}
	for _, id := range l.Units {
		u := m.unitByID(id)
		if u.Status == "working" {
			return u, true
		}
	}
	for _, id := range l.Units {
		u := m.unitByID(id)
		if u.Pane != "" {
			return u, true
		}
	}
	return any, any.ID != ""
}

func (m *viewModel) openRoundCard() {
	u, ok := m.roundUnit()
	if !ok {
		return
	}
	m.cardID = u.ID
	m.artIdx = 0
	m.overlay = "detail"
}

// loopOverlay is the round timeline: what the loop is, where it is, and one
// line per round with the review and the fix that round produced.
func (m viewModel) loopOverlay() string {
	l := m.selectedLoop()
	if l == nil {
		return ovPaint(ovDimStyle, "no loop")
	}
	inner := max(20, min(m.width-6, 110))
	var lines []string

	lines = append(lines,
		ovPaint(ovBoldStyle, l.ID)+"  "+ovPaint(ovStatusOf(l.State), l.State)+ovPaint(ovDimStyle, "  loop"),
		"")
	lines = append(lines, ovWrapLines("focus: "+collapseSpace(l.Focus), inner-7)...)
	lines = append(lines, fmt.Sprintf("cap: %d · current round: %d of %d", l.Rounds, l.Round, l.Rounds))
	lines = append(lines, ovWrapLines("pass: "+collapseSpace(l.Pass), inner-6)...)

	rows := m.loopRounds(*l)
	lines = append(lines, "", ovPaint(ovSectionStyle, fmt.Sprintf("ROUNDS %d", len(rows))))
	if len(rows) == 0 {
		lines = append(lines, ovPaint(ovDimStyle, "no rounds yet. the loop expands when it is dispatched."))
	}
	for i, r := range rows {
		mark := "  "
		if i == m.roundIdx {
			mark = "▸ "
		}
		label := fmt.Sprintf("round %d", r.Round)
		if r.Final {
			label = "final"
		}
		review, fix := "-", "-"
		if r.hasReview {
			review = r.Review.Status
		}
		if r.hasFix {
			fix = r.Fix.Status
		}
		line := plan.Truncate(fmt.Sprintf("%s%s  review %-9s  fix %-9s", mark, plan.Pad(label, 7), review, fix), inner)
		if i == m.roundIdx {
			lines = append(lines, ovPaint(ovSelectedStyle, line))
		} else {
			lines = append(lines, line)
		}
		// A failed verdict carries the reason in the unit's note. Name it under
		// the round, so the operator sees what the reviewer actually saw.
		note := ""
		if r.hasReview && r.Review.Status == "failed" {
			note = r.Review.Note
		}
		if note == "" && r.hasFix && r.Fix.Status == "failed" {
			note = r.Fix.Note
		}
		if note != "" {
			for _, noteline := range ovWrapLines("note: "+collapseSpace(note), max(10, inner-4)) {
				lines = append(lines, ovPaint(ovDimStyle, "    "+noteline))
			}
		}
	}

	hint := ovPaint(ovDimStyle, "j/k round · enter card · space f lane · esc close")
	return ovPlace(ovFrame(inner, lines), m.width, max(4, m.height-5)) + "\n" + hint
}

func humanSize(n int64) string {
	switch {
	case n < 1024:
		return fmt.Sprintf("%dB", n)
	case n < 1024*1024:
		return fmt.Sprintf("%.1fk", float64(n)/1024)
	}
	return fmt.Sprintf("%.1fM", float64(n)/(1024*1024))
}
