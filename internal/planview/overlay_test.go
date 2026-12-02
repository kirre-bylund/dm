package planview

import (
	"dm/internal/plan"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReaderRendersMarkdown(t *testing.T) {
	p := writePlan(t, statusPlan)
	dir := t.TempDir()
	state := filepath.Join(dir, "state.json")
	report := filepath.Join(dir, "reports", "A.md")
	if err := os.MkdirAll(filepath.Dir(report), 0o755); err != nil {
		t.Fatal(err)
	}
	body := "# Report\n\nWhat changed:\n\n- created NOTES.md\n- ran the build\n\n```sh\nmake test\n```\n"
	if err := os.WriteFile(report, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	st := plan.State{Encounter: "st", Units: map[string]plan.UnitState{}, Minions: map[string]plan.MinionState{}}
	if err := st.Attach("A", report); err != nil {
		t.Fatal(err)
	}
	if err := plan.SaveState(state, st); err != nil {
		t.Fatal(err)
	}

	m := newTestView(t, p, state)
	m = press(t, m, "d")
	m = press(t, m, "enter")

	read := m.View()
	for _, want := range []string{"Report", "What changed", "created NOTES.md", "make test"} {
		if !strings.Contains(read, want) {
			t.Fatalf("reader should show %q:\n%s", want, read)
		}
	}
	// A bullet proves the markdown path ran: the source has "- created", the
	// render has a bullet glyph. A heading is painted, so only its text is
	// asserted, not its marker.
	if !strings.Contains(read, "• created NOTES.md") {
		t.Fatalf("the list should be rendered, not shown raw:\n%s", read)
	}
	if !strings.Contains(read, "A.md") {
		t.Fatalf("the title should name the file:\n%s", read)
	}
}

func TestReaderLeavesPlainTextAlone(t *testing.T) {
	p := writePlan(t, statusPlan)
	dir := t.TempDir()
	state := filepath.Join(dir, "state.json")
	log := filepath.Join(dir, "build.log")
	if err := os.WriteFile(log, []byte("# not a heading\nplain line\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	st := plan.State{Encounter: "st", Units: map[string]plan.UnitState{}, Minions: map[string]plan.MinionState{}}
	if err := st.Attach("A", log); err != nil {
		t.Fatal(err)
	}
	if err := plan.SaveState(state, st); err != nil {
		t.Fatal(err)
	}

	m := newTestView(t, p, state)
	m = press(t, m, "d")
	m = press(t, m, "enter")
	if out := m.View(); !strings.Contains(out, "# not a heading") {
		t.Fatalf("a .log must not be rendered as markdown:\n%s", out)
	}
}

func writeReport(t *testing.T, body string) (p, state string) {
	t.Helper()
	p = writePlan(t, statusPlan)
	dir := t.TempDir()
	state = filepath.Join(dir, "state.json")
	report := filepath.Join(dir, "reports", "A.md")
	if err := os.MkdirAll(filepath.Dir(report), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(report, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	st := plan.State{Encounter: "st", Units: map[string]plan.UnitState{}, Minions: map[string]plan.MinionState{}}
	if err := st.Attach("A", report); err != nil {
		t.Fatal(err)
	}
	if err := plan.SaveState(state, st); err != nil {
		t.Fatal(err)
	}
	return p, state
}

func TestReaderSearchJumpsAndCycles(t *testing.T) {
	plan, state := writeReport(t, "# Report\n\nalpha one\n\nbeta\n\nalpha two\n")
	m := newTestView(t, plan, state)
	m = press(t, m, "d", "enter")
	m.height = 10 // a short viewport, so a jump has to move the top

	m = press(t, m, "/", "A", "L", "P", "H", "A")
	if len(m.matches) != 2 {
		t.Fatalf("want 2 matches, got %v in %q", m.matches, m.readerDisplay())
	}
	if m.matchIdx != 0 || m.readerTop != m.matches[0] {
		t.Fatalf("the search should sit on the first match, idx %d top %d matches %v", m.matchIdx, m.readerTop, m.matches)
	}
	if out := m.View(); !strings.Contains(out, "/ALPHA▏  1/2") {
		t.Fatalf("the footer should count the matches:\n%s", out)
	}

	m = press(t, m, "enter")
	if m.searching {
		t.Fatal("enter should keep the search and close the prompt")
	}
	m = press(t, m, "n")
	if m.matchIdx != 1 || m.readerTop != m.matches[1] {
		t.Fatalf("n should move to the second match, idx %d top %d", m.matchIdx, m.readerTop)
	}
	m = press(t, m, "n")
	if m.matchIdx != 0 {
		t.Fatalf("n should wrap, idx %d", m.matchIdx)
	}
	m = press(t, m, "N")
	if m.matchIdx != 1 {
		t.Fatalf("N should wrap backwards, idx %d", m.matchIdx)
	}
}

func TestReaderSearchEscRestoresTheTop(t *testing.T) {
	plan, state := writeReport(t, "# Report\n\none\n\ntwo\n\nthree\n")
	m := newTestView(t, plan, state)
	m = press(t, m, "d", "enter")
	m.height = 10

	m = press(t, m, "/", "t", "h", "r")
	top := m.readerTop
	m = press(t, m, "esc")
	if m.searching || m.query != "" || len(m.matches) != 0 {
		t.Fatalf("esc should drop the search: %+v", m)
	}
	if m.readerTop != 0 {
		t.Fatalf("esc should restore the top, want 0 got %d (search had moved to %d)", m.readerTop, top)
	}
	if out := m.View(); !strings.Contains(out, "j/k scroll") {
		t.Fatalf("the footer should return to the plain hint:\n%s", out)
	}
}

func TestMatchHighlightIgnoresEscapeSequences(t *testing.T) {
	line := "\x1b[31mred\x1b[0m"
	if got := highlightANSI(line, "31", ovMatchStyle); got != line {
		t.Fatalf("an escape parameter must not be a hit: %q", got)
	}
	got := highlightANSI(line, "RED", ovMatchStyle)
	if !strings.Contains(got, ovPaint(ovMatchStyle, "red")) {
		t.Fatalf("the visible text should be painted case-insensitively: %q", got)
	}
}

func TestReaderSearchPaintsTheMatches(t *testing.T) {
	plan, state := writeReport(t, "# Report\n\nalpha one\n\nbeta\n\nalpha two\n")
	m := newTestView(t, plan, state)
	m = press(t, m, "d", "enter")
	m.height = 20

	m = press(t, m, "/", "a", "l", "p", "h", "a")
	out := m.View()
	want := ovPaint(ovCurrentMatchStyle, "alpha")
	other := ovPaint(ovMatchStyle, "alpha")
	if strings.Index(out, want) > strings.Index(out, other) {
		t.Fatalf("the first hit should be the current one:\n%s", out)
	}

	m = press(t, m, "enter", "n")
	out = m.View()
	if strings.Index(out, other) > strings.Index(out, want) {
		t.Fatalf("n should make the second hit current:\n%s", out)
	}
}

func TestReaderSearchEscUnpaints(t *testing.T) {
	plan, state := writeReport(t, "# Report\n\nalpha one\n")
	m := newTestView(t, plan, state)
	m = press(t, m, "d", "enter")
	m.height = 20

	m = press(t, m, "/", "a", "l", "p", "h", "a", "esc")
	if out := m.View(); strings.Contains(out, ovPaint(ovMatchStyle, "alpha")) || strings.Contains(out, ovPaint(ovCurrentMatchStyle, "alpha")) {
		t.Fatalf("esc should drop the paint:\n%s", out)
	}
}

// paneRow is the one row of a painted pane that holds want, so a test can name
// the style of the row and not of the whole frame.
func paneRow(t *testing.T, pane, want string) string {
	t.Helper()
	for _, line := range strings.Split(pane, "\n") {
		if strings.Contains(line, want) {
			return line
		}
	}
	t.Fatalf("no row holds %q in:\n%s", want, pane)
	return ""
}

// The pane draws the theme's box, and every run it paints comes from a theme
// style. The escapes are asserted, not the prose: a pane that painted its own
// colours would fail the bold and the dim row here.
func TestDetailOverlayFramesFromTheTheme(t *testing.T) {
	p, state := writeReport(t, "# Report\n\nbody\n")
	m := newTestView(t, p, state)
	m = press(t, m, "d")
	u, ok := m.cardRow()
	if !ok {
		t.Fatal("the card should have a row")
	}

	pane := m.detailOverlay()
	for _, want := range []string{
		ovGlyphs.BorderTopLeft,
		ovGlyphs.BorderTopRight,
		ovGlyphs.BorderBottomLeft,
		ovGlyphs.BorderBottomRight,
		ovGlyphs.BorderVertical,
		ovPaint(ovBoldStyle, u.ID),
		ovPaint(ovStatusOf(u.Status), u.Status),
		ovPaint(ovSectionStyle, fmt.Sprintf("FILES %d", len(m.artifacts(u)))),
		ovPaint(ovDimStyle, "j/k file · enter read · d close"),
	} {
		if !strings.Contains(pane, want) {
			t.Fatalf("the pane should carry %q:\n%s", want, pane)
		}
	}
	if strings.Contains(pane, ovSelectedStyle.SGR()+"j/k file") {
		t.Fatalf("the hint must not be selected:\n%s", pane)
	}
}

// The pane is a card inside the frame: no row may paint past the terminal, at a
// narrow width or a wide one.
func TestDetailOverlayFitsItsWidth(t *testing.T) {
	p, state := writeReport(t, "# Report\n\n"+strings.Repeat("word ", 80)+"\n")
	for _, width := range []int{40, 60, 120} {
		m := newTestView(t, p, state)
		m.width = width
		m = press(t, m, "d")
		for _, line := range strings.Split(m.detailOverlay(), "\n") {
			if got := ovCells(line); got > width {
				t.Fatalf("width %d: a row is %d cells:\n%s", width, got, line)
			}
		}
	}
}

// j and k move the file list, and the row they land on is one inverse bar: the
// theme's selected style, painted as one escape.
func TestDetailOverlayMarksTheSelectedFile(t *testing.T) {
	p := writePlan(t, statusPlan)
	dir := t.TempDir()
	state := filepath.Join(dir, "state.json")
	notes := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(notes, []byte("scratch\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	report := filepath.Join(dir, "reports", "A.md")
	if err := os.MkdirAll(filepath.Dir(report), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(report, []byte("# Report\n\nbody\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	st := plan.State{Encounter: "st", Units: map[string]plan.UnitState{}, Minions: map[string]plan.MinionState{}}
	if err := st.Attach("A", notes); err != nil {
		t.Fatal(err)
	}
	if err := plan.SaveState(state, st); err != nil {
		t.Fatal(err)
	}

	m := newTestView(t, p, state)
	m = press(t, m, "d")
	if row := paneRow(t, m.detailOverlay(), "notes.txt"); !strings.Contains(row, ovSelectedStyle.SGR()) {
		t.Fatalf("the first file should be selected:\n%s", row)
	}

	// The attached file comes first, then the brief and the report a dispatch
	// writes, so j walks notes, brief, report.
	for _, want := range []string{"briefs/A.md", "reports/A.md"} {
		m = press(t, m, "j")
		if row := paneRow(t, m.detailOverlay(), want); !strings.Contains(row, ovSelectedStyle.SGR()) {
			t.Fatalf("j should select %q:\n%s", want, row)
		}
		if old := paneRow(t, m.detailOverlay(), "notes.txt"); strings.Contains(old, ovSelectedStyle.SGR()) {
			t.Fatalf("j should leave the notes row unselected:\n%s", old)
		}
	}
}

// The reader pages by the visible rows. j walks one line, G jumps to the end,
// g comes back, and the body never paints a line the top has left behind.
func TestReaderPagesByTheVisibleRows(t *testing.T) {
	p, state := writeReport(t, "# Report\n\nalpha\n\nbeta\n\ngamma\n\ndelta\n")
	m := newTestView(t, p, state)
	m.height = 12 // rows = height-8 = 4 visible lines
	m = press(t, m, "d", "enter")

	display := m.readerDisplay()
	if len(display) < 5 {
		t.Fatalf("the report should render more than a screen: %v", display)
	}

	m = press(t, m, "j")
	if m.readerTop != 1 {
		t.Fatalf("j should scroll one line, top %d", m.readerTop)
	}
	m = press(t, m, "G")
	if m.readerTop != len(display)-1 {
		t.Fatalf("G should land on the last line, top %d of %d", m.readerTop, len(display))
	}
	if out := m.View(); !strings.Contains(out, "delta") {
		t.Fatalf("the last line should be on screen:\n%s", out)
	}
	m = press(t, m, "g")
	if m.readerTop != 0 {
		t.Fatalf("g should return to the top, top %d", m.readerTop)
	}
}
