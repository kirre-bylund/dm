package client

// The defects the section review found, one test each: a section paints its own
// fields, a prose-only section keeps its own keys, every printable rune reaches
// the field, and a click lands on a tab that is painted.

import (
	"fmt"
	"strings"
	"testing"

	"dm/internal/form"
	"dm/internal/segment"
	"dm/internal/testutil"
	"dm/internal/wire"
)

// TestFormPaintsOnlyTheSectionOnScreen: the strip is tabs, so the active
// section's rows alone paint, and the float is only as tall as those rows.
func TestFormPaintsOnlyTheSectionOnScreen(t *testing.T) {
	t.Parallel()
	tu, _ := formTUI(t, formSectionFields())
	v := tu.form
	th := tu.theme()
	width := v.float.Rect.W

	screen := formScreenText(t, tu)
	if !strings.Contains(screen, "Host") {
		t.Fatalf("the Server tab does not paint its Host field:\n%s", screen)
	}
	for _, hidden := range []string{"Name", "Mode"} {
		if strings.Contains(screen, hidden) {
			t.Fatalf("the Server tab paints the Job row %q:\n%s", hidden, screen)
		}
	}
	// The height counts the section on screen, not every field in the form.
	want := len(v.fieldLines(th, width, 0)) + len(v.fieldLines(th, width, 1)) +
		len(v.fieldLines(th, width, 2)) + len(v.tailLines(th, width)) + v.stripRows()
	if got := v.needHeight(th, width); got != want {
		t.Fatalf("the float asks for %d rows, want the section's %d", got, want)
	}

	v.goSection(1)
	screen = formScreenText(t, tu)
	if !strings.Contains(screen, "Name") {
		t.Fatalf("the Job tab does not paint its Name field:\n%s", screen)
	}
	for _, hidden := range []string{"Host", "Cache"} {
		if strings.Contains(screen, hidden) {
			t.Fatalf("the Job tab paints the Server row %q:\n%s", hidden, screen)
		}
	}
}

// TestFormProseOnlySectionPaintsItsNoteAlone: a section that carries only a note
// paints the note and nothing else, and it holds no focus.
func TestFormProseOnlySectionPaintsItsNoteAlone(t *testing.T) {
	t.Parallel()
	tu, _ := formTUI(t, []wire.FormField{
		{Name: "intro", Kind: form.KindNote, Text: "Read this first.", Section: "Intro"},
		{Name: "host", Kind: form.KindText, Label: "Host", Value: "dm", Section: "Server"},
	})
	v := tu.form
	if v.sec != 0 || v.focus != -1 {
		t.Fatalf("the form opened on section %d focus %d, want the prose-only Intro", v.sec, v.focus)
	}
	screen := formScreenText(t, tu)
	if !strings.Contains(screen, "Read this first") {
		t.Fatalf("the Intro tab does not paint its note:\n%s", screen)
	}
	if strings.Contains(screen, "Host") {
		t.Fatalf("the Intro tab paints the Server field:\n%s", screen)
	}
}

// TestFormFocusStaysInTheSectionOnScreen: the opening focus belongs to the
// section on screen, tab leaves a prose-only section for one that has a field,
// and enter on a prose-only last section submits instead of moving nowhere.
func TestFormFocusStaysInTheSectionOnScreen(t *testing.T) {
	t.Parallel()
	fields := []wire.FormField{
		{Name: "intro", Kind: form.KindNote, Text: "Read me.", Section: "Intro"},
		{Name: "host", Kind: form.KindText, Label: "Host", Value: "dm", Section: "Server"},
		{Name: "outro", Kind: form.KindNote, Text: "Thanks.", Section: "Outro"},
	}
	tu, got := formTUI(t, fields)
	v := tu.form
	if v.sec != 0 || v.focus != -1 {
		t.Fatalf("the form opened on section %d focus %d, want the prose-only Intro", v.sec, v.focus)
	}
	// Tab is not dead on a section with nothing to fill.
	feed(tu, "\t")
	if v.sec != 1 || v.focus != 1 {
		t.Fatalf("tab landed on section %d focus %d, want the Server field", v.sec, v.focus)
	}
	// Enter on a prose-only section that is not the last moves on, and it
	// never submits from there.
	feed(tu, "\x1b[5~")
	if v.sec != 0 {
		t.Fatalf("pgup landed on section %d, want the Intro tab", v.sec)
	}
	feed(tu, "\r")
	if v.sec != 1 {
		t.Fatalf("enter on a prose section left section %d, want the next one", v.sec)
	}
	testutil.NoMsg(t, got)
	// The reader reaches the note-only last section with pgdn, and enter there
	// submits rather than moving nowhere.
	feed(tu, "\x1b[6~")
	if v.sec != 2 || v.focus != -1 {
		t.Fatalf("pgdn landed on section %d focus %d, want the prose-only Outro", v.sec, v.focus)
	}
	feed(tu, "\r")
	req := formAnswerReq(t, nextBoxMsg(t, got))
	if req.Values["host"] != "dm" {
		t.Fatalf("the answer = %+v, want the draft of every section", req.Values)
	}
}

// TestFormTypingKeepsEveryPrintableRune: a bracket is text, so a text field
// holds it and every later keystroke still lands in the same field.
func TestFormTypingKeepsEveryPrintableRune(t *testing.T) {
	t.Parallel()
	tu, _ := formTUI(t, formSectionFields())
	v := tu.form
	v.texts[0].SetValue("")
	feed(tu, "a[b]")
	if got := v.texts[0].String(); got != "a[b]" {
		t.Fatalf("the Host field holds %q, want the typed brackets", got)
	}
	if v.sec != 0 {
		t.Fatalf("typing a bracket moved to section %d", v.sec)
	}
	feed(tu, "c")
	if got := v.texts[0].String(); got != "a[b]c" {
		t.Fatalf("the keystroke after the bracket landed on %q", got)
	}
	if got := v.texts[3].String(); got != "job" {
		t.Fatalf("the Job draft moved to %q", got)
	}
}

// TestFormClickLandsOnAPaintedTab: eight long names shrink to fit, so every tab
// is painted and a click on one lands on that tab.
func TestFormClickLandsOnAPaintedTab(t *testing.T) {
	t.Parallel()
	var fields []wire.FormField
	for i := range 8 {
		fields = append(fields, wire.FormField{
			Name: fmt.Sprintf("f%d", i), Kind: form.KindText, Label: "F",
			Section: strings.Repeat(string(rune('A'+i)), 32),
		})
	}
	tu, _ := formTUI(t, fields)
	// A screen wide enough for the form box, so the strip shrinks all eight
	// labels rather than windowing them.
	tu.snap.Cols, tu.snap.Rows = 120, 40
	v := tu.form
	th := tu.theme()
	v.fit(tu.snap, th)
	segs, spans := v.strip(th, v.float.Rect.W)
	if len(spans) != len(fields) {
		t.Fatalf("the strip painted %d of %d tabs", len(spans), len(fields))
	}
	if n := segment.SegCells(segs); n > v.float.Rect.W {
		t.Fatalf("the strip paints %d cells into %d", n, v.float.Rect.W)
	}
	x := v.float.Rect.X + spans[2].start
	y := v.float.Rect.Y
	feed(tu, fmt.Sprintf("\x1b[<0;%d;%dM", x+1, y+1))
	if v.sec != spans[2].tab {
		t.Fatalf("the click landed on section %d, want the painted tab %d", v.sec, spans[2].tab)
	}
}

// TestFormScrollWindowHoldsOnlyItsSection: a section's block scrolls inside its
// own rows. A neighbour's rows are never counted into the window, so the last
// field of the second tab is reachable without scrolling past the first.
func TestFormScrollWindowHoldsOnlyItsSection(t *testing.T) {
	t.Parallel()
	var first, second []wire.FormField
	opts := make([]wire.FormOption, 15)
	for i := range opts {
		opts[i] = wire.FormOption(fmt.Sprintf("o%d", i))
	}
	first = append(first, wire.FormField{
		Name: "one", Kind: form.KindMulti, Label: "One", Options: opts, Section: "First",
	})
	for i := range 3 {
		first = append(first, wire.FormField{
			Name: fmt.Sprintf("n%d", i), Kind: form.KindNote, Text: "prose", Section: "First",
		})
	}
	second = append(second, wire.FormField{
		Name: "two", Kind: form.KindMulti, Label: "Two", Options: opts, Section: "Second",
	})
	tu, _ := formTUI(t, append(first, second...))
	tu.snap.Rows = 24
	tu.form.fit(tu.snap, tu.theme())
	v := tu.form
	th := tu.theme()
	width := v.float.Rect.W
	v.goSection(1)
	v.focus = v.firstFocusableIn(1)
	formScreenText(t, tu)
	rows := len(v.fieldLines(th, width, len(first)))
	window := v.float.Rect.H - len(v.tailLines(th, width)) - v.stripRows()
	if window <= 0 || rows <= window {
		t.Fatalf("the test needs a section taller than the window: %d rows in %d", rows, window)
	}
	if v.top+window > rows {
		t.Fatalf("the window [%d,%d) runs past the section's %d rows", v.top, v.top+window, rows)
	}
}
