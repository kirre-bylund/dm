package client

// The form float's one key table: rows on j, k and the arrows, sections on tab,
// value on h, l and the horizontal arrows, save on ctrl+s, search on slash, and
// cancel on esc.

import (
	"strings"
	"testing"

	"dm/internal/form"
	"dm/internal/keymap"
	"dm/internal/testutil"
	"dm/internal/wire"
)

// TestFormTextRowKeepsLettersAndSlash: a row that takes typing keeps j, k, the
// space and the slash, the horizontal arrows move its caret, and the vertical
// arrows leave the row.
func TestFormTextRowKeepsLettersAndSlash(t *testing.T) {
	t.Parallel()
	tu, _ := formTUI(t, formFields())
	v := tu.form
	v.texts[0].SetValue("")
	feed(tu, "jk /x")
	if got := v.texts[0].String(); got != "jk /x" {
		t.Fatalf("the text row holds %q, want the typed jk /x", got)
	}
	feed(tu, "\x1b[D")
	feed(tu, "\x1b[D")
	feed(tu, "Z")
	if got := v.texts[0].String(); got != "jk Z/x" {
		t.Fatalf("the caret did not stay in the text row: %q", got)
	}
	feed(tu, "\x1b[B")
	if v.focus != 2 {
		t.Fatalf("down arrow left the text row for focus %d, want the choice at 2", v.focus)
	}
	feed(tu, "\x1b[A")
	if v.focus != 0 {
		t.Fatalf("up arrow left the choice for focus %d, want the text row at 0", v.focus)
	}
}

// TestFormJKMoveRowsAndHLAdjustTheValue: j and k move the rows and wrap inside
// the section, while h and l, and the horizontal arrows, move the row's value.
func TestFormJKMoveRowsAndHLAdjustTheValue(t *testing.T) {
	t.Parallel()
	tu, _ := formTUI(t, formFields())
	v := tu.form
	v.focusAt(2) // the choice starts on solo
	feed(tu, "l")
	if v.sel[2] != 1 {
		t.Fatalf("l left the option cursor at %d, want team at 1", v.sel[2])
	}
	feed(tu, "h")
	if v.sel[2] != 0 {
		t.Fatalf("h left the option cursor at %d, want solo at 0", v.sel[2])
	}
	feed(tu, "\x1b[C")
	if v.sel[2] != 1 {
		t.Fatalf("right arrow left the option cursor at %d, want team at 1", v.sel[2])
	}
	feed(tu, "\x1b[D")
	if v.sel[2] != 0 {
		t.Fatalf("left arrow left the option cursor at %d, want solo at 0", v.sel[2])
	}
	// j and k walk the rows and wrap at either end.
	for _, want := range []int{3, 4, 5} {
		feed(tu, "j")
		if v.focus != want {
			t.Fatalf("j focused %d, want %d", v.focus, want)
		}
	}
	feed(tu, "k")
	if v.focus != 4 {
		t.Fatalf("k focused %d, want the toggle at 4", v.focus)
	}
	// A number takes h, l and the horizontal arrows a step at a time.
	v.focusAt(5)
	if got := v.nums[5]; got != 4 {
		t.Fatalf("workers opens on %d, want 4", got)
	}
	feed(tu, "l")
	feed(tu, "\x1b[C")
	if got := v.nums[5]; got != 6 {
		t.Fatalf("two steps right left workers on %d, want 6", got)
	}
	feed(tu, "h")
	feed(tu, "\x1b[D")
	if got := v.nums[5]; got != 4 {
		t.Fatalf("two steps left left workers on %d, want 4", got)
	}
}

// TestFormColourArrowsLeaveTheRow: a colour row keeps j and k for lightness and
// h and l for hue, and the vertical arrows leave it.
func TestFormColourArrowsLeaveTheRow(t *testing.T) {
	t.Parallel()
	tu, _ := formTUI(t, []wire.FormField{
		{Name: "colour", Kind: form.KindColour, Label: "Colour", Value: "#bb9af7"},
		{Name: "cache", Kind: form.KindToggle, Label: "Cache"},
	})
	v := tu.form
	if v.focus != 0 {
		t.Fatalf("focus = %d, want the colour at 0", v.focus)
	}
	// Land on a cell first, so the value is the cell's colour and a move in one
	// direction is exactly undone by the other.
	sq, c := formColourRect(t, tu)
	tu.formMouse(mouseEvent{btn: 0, x: sq.X + 4 + 1, y: sq.Y + 3 + 1})
	start := c.Hex()
	feed(tu, "\x1b[B")
	if v.focus != 1 {
		t.Fatalf("down arrow kept the colour row, focus %d", v.focus)
	}
	if got := v.colours[0].Hex(); got != start {
		t.Fatalf("down arrow changed the colour to %s", got)
	}
	feed(tu, "\x1b[A")
	if v.focus != 0 {
		t.Fatalf("up arrow left the toggle for focus %d, want the colour", v.focus)
	}
	feed(tu, "j")
	if got := v.colours[0].Hex(); got == start {
		t.Fatal("j did not move the lightness")
	}
	feed(tu, "k")
	if got := v.colours[0].Hex(); got != start {
		t.Fatalf("k did not return to %s, got %s", start, got)
	}
	feed(tu, "l")
	if got := v.colours[0].Hex(); got == start {
		t.Fatal("l did not move the hue")
	}
	feed(tu, "h")
	if got := v.colours[0].Hex(); got != start {
		t.Fatalf("h did not return to %s, got %s", start, got)
	}
}

// TestFormTabSwitchesSectionsAndRows: tab is the section key on a form with a
// strip, and keeps the row meaning on a form with none.
func TestFormTabSwitchesSectionsAndRows(t *testing.T) {
	t.Parallel()
	sectioned, _ := formTUI(t, formSectionFields())
	feed(sectioned, "\t")
	if sectioned.form.sec != 1 || sectioned.form.focus != 3 {
		t.Fatalf("tab on the sectioned form landed on section %d focus %d",
			sectioned.form.sec, sectioned.form.focus)
	}
	plain, _ := formTUI(t, formFields())
	feed(plain, "\t")
	if plain.form.sec != 0 || plain.form.focus != 2 {
		t.Fatalf("tab on the plain form landed on section %d focus %d, want the choice at 2",
			plain.form.sec, plain.form.focus)
	}
	feed(plain, "\x1b[Z")
	if plain.form.focus != 0 {
		t.Fatalf("shift-tab on the plain form focused %d, want the text row at 0", plain.form.focus)
	}
}

// TestFormCtrlSSavesFromAMiddleSection: ctrl+s submits from a row of the middle
// section, and a second press while the answer is in flight sends nothing.
func TestFormCtrlSSavesFromAMiddleSection(t *testing.T) {
	t.Parallel()
	tu, got := formTUI(t, []wire.FormField{
		{Name: "first", Kind: form.KindText, Label: "First", Value: "one", Section: "A"},
		{Name: "second", Kind: form.KindText, Label: "Second", Value: "two", Section: "B"},
		{Name: "third", Kind: form.KindText, Label: "Third", Value: "three", Section: "C"},
	})
	v := tu.form
	feed(tu, "\t")
	if v.sec != 1 || v.focus != 1 {
		t.Fatalf("tab landed on section %d focus %d, want the middle section", v.sec, v.focus)
	}
	feed(tu, "\x13")
	req := formAnswerReq(t, nextBoxMsg(t, got))
	for name, want := range map[string]string{"first": "one", "second": "two", "third": "three"} {
		if got := req.Values[name]; got != want {
			t.Fatalf("%s = %#v, want the whole form's %q", name, got, want)
		}
	}
	if !v.pending {
		t.Fatal("ctrl+s left the form not waiting")
	}
	feed(tu, "\x13")
	testutil.NoMsg(t, got)
}

// TestFormEnterThreeCases: enter takes a pick on a pickable row, moves to the
// next section from the last row of a section and submits from the last row of
// the last section. A middle text row does nothing.
func TestFormEnterThreeCases(t *testing.T) {
	t.Parallel()
	tu, got := formTUI(t, []wire.FormField{
		{Name: "mode", Kind: form.KindChoice, Label: "Mode",
			Options: []wire.FormOption{"solo", "team"}, Section: "First"},
		{Name: "host", Kind: form.KindText, Label: "Host", Value: "dm", Section: "First"},
		{Name: "name", Kind: form.KindText, Label: "Name", Value: "job", Section: "Second"},
		{Name: "flag", Kind: form.KindToggle, Label: "Flag", Section: "Second"},
		{Name: "extra", Kind: form.KindText, Label: "Extra", Value: "x", Section: "Second"},
	})
	v := tu.form
	if v.focus != 0 {
		t.Fatalf("focus = %d, want the choice at 0", v.focus)
	}
	feed(tu, "\r")
	if v.pick[0] != 0 {
		t.Fatalf("enter on the choice left pick %d, want solo at 0", v.pick[0])
	}
	testutil.NoMsg(t, got)
	feed(tu, "\x1b[B")
	if v.focus != 1 {
		t.Fatalf("focus = %d, want the last First row at 1", v.focus)
	}
	feed(tu, "\r")
	if v.sec != 1 || v.focus != 2 {
		t.Fatalf("enter on the last First row landed on section %d focus %d", v.sec, v.focus)
	}
	testutil.NoMsg(t, got)
	// A text row in the middle of a section neither picks nor submits.
	feed(tu, "\r")
	if v.sec != 1 || v.focus != 2 {
		t.Fatalf("enter on a middle text row moved to section %d focus %d", v.sec, v.focus)
	}
	testutil.NoMsg(t, got)
	feed(tu, "\x1b[B")
	if v.focus != 3 {
		t.Fatalf("focus = %d, want the toggle at 3", v.focus)
	}
	// Enter on a pickable row picks it, even at the last row of the last
	// section, and never submits or moves the section.
	feed(tu, "\r")
	if !v.on[3] || v.sec != 1 || v.focus != 3 {
		t.Fatalf("enter on the toggle left on %v section %d focus %d", v.on[3], v.sec, v.focus)
	}
	testutil.NoMsg(t, got)
	feed(tu, "\x1b[B")
	if v.focus != 4 {
		t.Fatalf("focus = %d, want the last Second row at 4", v.focus)
	}
	feed(tu, "\r")
	req := formAnswerReq(t, nextBoxMsg(t, got))
	if req.Values["host"] != "dm" || req.Values["name"] != "job" {
		t.Fatalf("the answer lost a section's value: %+v", req.Values)
	}
}

// TestFormSearchNarrowsAndMovesAcrossSections: slash opens the search row on a
// row that does not type, the query narrows by label, j and k move among the
// matches across sections, and enter keeps the jump.
func TestFormSearchNarrowsAndMovesAcrossSections(t *testing.T) {
	t.Parallel()
	tu, _ := formTUI(t, formSectionFields())
	v := tu.form
	feed(tu, "\x1b[B") // host is text, so the arrows leave it.
	feed(tu, "/")
	if v.search == nil {
		t.Fatal("slash did not open the search row")
	}
	if got := len(v.search.matches); got != 0 {
		t.Fatalf("the empty query matches %d rows, want none before the first rune", got)
	}
	if v.focus != 1 {
		t.Fatalf("an empty query left the focus at %d, want Port at 1", v.focus)
	}
	feed(tu, "c")
	if got := len(v.search.matches); got != 1 || v.focus != 2 {
		t.Fatalf("the query c matches %d rows and focuses %d, want Cache alone", got, v.focus)
	}
	if screen := formScreenText(t, tu); !strings.Contains(screen, "1 of 1") {
		t.Fatalf("the search row does not show the match count:\n%s", screen)
	}
	feed(tu, "\x7f")
	if got := len(v.search.matches); got != 0 {
		t.Fatalf("backspace left %d matches, want the empty query's none", got)
	}
	feed(tu, "e")
	if got := len(v.search.matches); got != 3 || v.sec != 0 || v.focus != 2 {
		t.Fatalf("the query e matches %d rows, section %d focus %d, want Cache first", got, v.sec, v.focus)
	}
	// Up and down move among the matches, never j and k: those narrow.
	feed(tu, "\x1b[B")
	if v.sec != 1 || v.focus != 3 {
		t.Fatalf("down moved to section %d focus %d, want Name on the Job tab", v.sec, v.focus)
	}
	if screen := formScreenText(t, tu); !strings.Contains(screen, "2 of 3") {
		t.Fatalf("the search row does not follow the match:\n%s", screen)
	}
	feed(tu, "\x1b[B")
	if v.sec != 1 || v.focus != 4 {
		t.Fatalf("down moved to section %d focus %d, want Mode", v.sec, v.focus)
	}
	feed(tu, "\x1b[B")
	if v.sec != 0 || v.focus != 2 {
		t.Fatalf("down did not wrap to section %d focus %d, want Cache", v.sec, v.focus)
	}
	feed(tu, "\x1b[A")
	if v.sec != 1 || v.focus != 4 {
		t.Fatalf("up moved to section %d focus %d, want Mode", v.sec, v.focus)
	}
	feed(tu, "\r")
	if v.search != nil {
		t.Fatal("enter did not close the search row")
	}
	if v.sec != 1 || v.focus != 4 {
		t.Fatalf("enter moved to section %d focus %d, want the match kept", v.sec, v.focus)
	}
}

// TestFormSearchEscRestoresTheFocus: esc closes the search row and puts the
// focus and the section back where the search started.
func TestFormSearchEscRestores(t *testing.T) {
	t.Parallel()
	tu, _ := formTUI(t, formSectionFields())
	v := tu.form
	feed(tu, "\x1b[B")
	feed(tu, "j") // port to cache, a row that does not type
	if v.sec != 0 || v.focus != 2 {
		t.Fatalf("focus = section %d row %d, want Cache", v.sec, v.focus)
	}
	feed(tu, "/")
	feed(tu, "name")
	if v.sec != 1 || v.focus != 3 {
		t.Fatalf("the query name left section %d focus %d, want Name", v.sec, v.focus)
	}
	feed(tu, "\x1b")
	if v.search != nil {
		t.Fatal("esc did not close the search row")
	}
	if v.sec != 0 || v.focus != 2 {
		t.Fatalf("esc restored section %d focus %d, want Cache", v.sec, v.focus)
	}
	// The scroll top is not asserted: reveal recomputes it from the focus on
	// the next paint, so a restored top and a recomputed one paint the same
	// screen at these heights.
}

// TestFormSearchEmptyResult: a query that matches nothing keeps the focus where
// it was, says so, and enter closes the row without a jump.
func TestFormSearchEmptyResult(t *testing.T) {
	t.Parallel()
	tu, _ := formTUI(t, formSectionFields())
	v := tu.form
	feed(tu, "\x1b[B")
	feed(tu, "j")
	feed(tu, "/")
	before := v.focus
	feed(tu, "zzz")
	if v.search == nil || len(v.search.matches) != 0 || v.search.at != -1 {
		t.Fatalf("the query zzz matched %v", v.search.matches)
	}
	if v.focus != before {
		t.Fatalf("the empty result moved the focus to %d, want %d", v.focus, before)
	}
	if screen := formScreenText(t, tu); !strings.Contains(screen, "no match") {
		t.Fatalf("the search row does not say the query matched nothing:\n%s", screen)
	}
	feed(tu, "\r")
	if v.search != nil {
		t.Fatal("enter did not close the empty search row")
	}
	if v.focus != before {
		t.Fatalf("enter moved the focus to %d, want %d", v.focus, before)
	}
}

// TestFormHintCarriesSaveAndEsc: the hint row names ctrl+f search, ctrl+s save
// and esc cancel, gives none of them up to the drop order, and no longer names
// the section keys.
func TestFormHintCarriesSaveAndEsc(t *testing.T) {
	t.Parallel()
	tu, _ := formTUI(t, formFields())
	v := tu.form
	h := v.hint()
	save, cancel, search := false, false, false
	for _, hint := range h.Hints {
		if len(hint.Keys) == 1 && hint.Keys[0] == "ctrl+s" {
			save = hint.Label == "save" && hint.Keep
		}
		if len(hint.Keys) == 1 && hint.Keys[0] == "esc" {
			cancel = hint.Label == "cancel" && hint.Keep
		}
		if len(hint.Keys) == 1 && hint.Keys[0] == "ctrl+f" {
			search = hint.Label == "search"
		}
		if len(hint.Keys) == 1 && (hint.Keys[0] == "pgup" || hint.Keys[0] == "pgdn") {
			t.Fatalf("the hint row still names %q", hint.Keys[0])
		}
	}
	if !save || !cancel || !search {
		t.Fatalf("hint = %+v, want ctrl+f search, ctrl+s save and esc cancel, both ends kept", h.Hints)
	}
	// The widths the forms tests draw at: the drop order never takes the two
	// keys that end the form.
	r := tu.form.float.Rect
	for _, width := range []int{r.W - 2, 40} {
		text := h.Text(width, tu.theme())
		for _, want := range []string{"ctrl+s", "esc"} {
			if !strings.Contains(text, want) {
				t.Fatalf("a %d cell bar dropped %q: %q", width, want, text)
			}
		}
	}
	screen := formScreenText(t, tu)
	if !strings.Contains(screen, "ctrl+f") || !strings.Contains(screen, "ctrl+s") || !strings.Contains(screen, "esc") {
		t.Fatalf("the float does not show ctrl+f search, ctrl+s save and esc cancel:\n%s", screen)
	}
	if strings.Contains(screen, "pgup") || strings.Contains(screen, "pgdn") {
		t.Fatalf("the float still shows the section keys:\n%s", screen)
	}
}

// TestFormThatCannotSaveShowsEscOnly: a local form with no file to write shows
// esc and offers no save key.
func TestFormThatCannotSaveShowsEscOnly(t *testing.T) {
	cfg, _ := keymap.LoadPath(settingsConfigPath(t, "prefix \"ctrl+b\"\n"))
	tu, _ := switcherTUI(t)
	tu.keymap = cfg
	tu.readOnly = true
	tu.openSettings()
	v := tu.form
	if v == nil || !v.noSubmit {
		t.Fatalf("the read-only settings form = %v noSubmit %v", v, v != nil)
	}
	h := v.hint()
	for _, hint := range h.Hints {
		if len(hint.Keys) == 1 && hint.Keys[0] == "ctrl+s" {
			t.Fatal("a form that cannot save offers ctrl+s")
		}
	}
	text := h.Text(80, tu.theme())
	if !strings.Contains(text, "esc") {
		t.Fatalf("a form that cannot save lost its cancel key: %q", text)
	}
	screen := formScreenText(t, tu)
	if !strings.Contains(screen, "esc") {
		t.Fatalf("the float does not show esc:\n%s", screen)
	}
	if strings.Contains(screen, "ctrl+s") {
		t.Fatalf("the float offers a save key it cannot honour:\n%s", screen)
	}
}

// formScreenRow is the one screen row that carries want, for a test that reads
// a single row of the float.
func formScreenRow(t *testing.T, screen, want string) string {
	t.Helper()
	for _, row := range strings.Split(screen, "\n") {
		if strings.Contains(row, want) {
			return row
		}
	}
	t.Fatalf("no screen row carries %q:\n%s", want, screen)
	return ""
}

// TestFormSearchRowPaintsItsOwnCaret: the query row paints the caret whenever
// the search is open, whatever the form focus holds. A toggle-only form paints
// no other caret, and a text row under the match paints its own beside the
// query's.
func TestFormSearchRowPaintsItsOwnCaret(t *testing.T) {
	t.Parallel()
	tu, _ := formTUI(t, []wire.FormField{
		{Name: "alpha", Kind: form.KindToggle, Label: "Alpha"},
		{Name: "beta", Kind: form.KindToggle, Label: "Beta"},
	})
	feed(tu, "/")
	feed(tu, "al")
	screen := formScreenText(t, tu)
	if got := strings.Count(screen, "▏"); got != 1 {
		t.Fatalf("the screen carries %d carets, want the search row's one:\n%s", got, screen)
	}
	if row := formScreenRow(t, screen, "1 of 1"); !strings.Contains(row, "▏") {
		t.Fatalf("the search row paints no caret: %q", row)
	}
	// The focus landing on a text row paints that row's caret too. The query
	// row keeps one of its own, so the caret never leaves the keys.
	tu, _ = formTUI(t, []wire.FormField{
		{Name: "host", Kind: form.KindText, Label: "Host", Value: "dm"},
		{Name: "cache", Kind: form.KindToggle, Label: "Cache"},
	})
	feed(tu, "\x06")
	feed(tu, "ho")
	screen = formScreenText(t, tu)
	if row := formScreenRow(t, screen, "1 of 1"); !strings.Contains(row, "▏") {
		t.Fatalf("the search row paints no caret over a text match: %q", row)
	}
	if row := formScreenRow(t, screen, "Host"); !strings.Contains(row, "▏") {
		t.Fatalf("the matched text row lost its caret: %q", row)
	}
}

// TestFormSearchQueryCarriesJAndK: every printable rune narrows the query, so a
// label spelled with j or k is found by name. Up and down are the only keys
// that move among matches, and left and right edit the query in place.
func TestFormSearchQueryCarriesJAndK(t *testing.T) {
	t.Parallel()
	tu, _ := formTUI(t, []wire.FormField{
		{Name: "skip", Kind: form.KindToggle, Label: "Skip"},
		{Name: "jobs", Kind: form.KindToggle, Label: "Jobs"},
		{Name: "cache", Kind: form.KindToggle, Label: "Cache"},
	})
	v := tu.form
	feed(tu, "/")
	feed(tu, "skip")
	if got := v.search.input.String(); got != "skip" {
		t.Fatalf("the query holds %q, want skip", got)
	}
	if got := len(v.search.matches); got != 1 || v.focus != 0 {
		t.Fatalf("the query skip matches %d rows and focuses %d, want Skip alone", got, v.focus)
	}
	feed(tu, "\x7f\x7f\x7f\x7f")
	feed(tu, "jobs")
	if got := v.search.input.String(); got != "jobs" {
		t.Fatalf("the query holds %q, want jobs", got)
	}
	if got := len(v.search.matches); got != 1 || v.focus != 1 {
		t.Fatalf("the query jobs matches %d rows and focuses %d, want Jobs alone", got, v.focus)
	}
	// A left arrow moves the query caret, so a rune lands mid-word.
	feed(tu, "\x7f\x7f\x7f\x7f")
	feed(tu, "skp")
	feed(tu, "\x1b[D")
	feed(tu, "i")
	if got := v.search.input.String(); got != "skip" {
		t.Fatalf("the edited query holds %q, want skip", got)
	}
	if got := len(v.search.matches); got != 1 || v.focus != 0 {
		t.Fatalf("the edited query matches %d rows and focuses %d, want Skip", got, v.focus)
	}
	// One letter matches two rows, and the vertical arrows move and wrap.
	feed(tu, "\x1b[F")
	feed(tu, "\x7f\x7f\x7f\x7f")
	feed(tu, "s")
	if got := len(v.search.matches); got != 2 {
		t.Fatalf("the query s matches %d rows, want Skip and Jobs", got)
	}
	feed(tu, "\x1b[B")
	if v.focus != v.search.matches[1] {
		t.Fatalf("down focused %d, want the second match %d", v.focus, v.search.matches[1])
	}
	feed(tu, "\x1b[B")
	if v.focus != v.search.matches[0] {
		t.Fatalf("down did not wrap to %d", v.search.matches[0])
	}
	feed(tu, "\x1b[A")
	if v.focus != v.search.matches[1] {
		t.Fatalf("up focused %d, want the last match %d", v.focus, v.search.matches[1])
	}
}

// TestFormSearchOpensFromATextRowWithCtrlF: a form whose rows all take typing
// still has a search. The slash stays the slash inside a text row, and ctrl+f
// opens the search from any row.
func TestFormSearchOpensFromATextRowWithCtrlF(t *testing.T) {
	t.Parallel()
	fields := make([]wire.FormField, 0, 3)
	for _, name := range []string{"one", "two", "three"} {
		fields = append(fields, wire.FormField{
			Name: name, Kind: form.KindText, Label: name,
		})
	}
	tu, _ := formTUI(t, fields)
	v := tu.form
	feed(tu, "/")
	if v.search != nil {
		t.Fatal("slash opened the search row on a text row")
	}
	if got := v.texts[0].String(); got != "/" {
		t.Fatalf("the text row holds %q, want the typed slash", got)
	}
	feed(tu, "\x7f")
	feed(tu, "\x06")
	if v.search == nil {
		t.Fatal("ctrl+f did not open the search row from a text row")
	}
	feed(tu, "\x1b")
	feed(tu, "\x1b[B")
	feed(tu, "\x06")
	if v.search == nil || v.focus != 1 {
		t.Fatalf("ctrl+f on the second text row left search %v focus %d", v.search != nil, v.focus)
	}
}

// TestFormSearchClickClosesItAndKeepsTheClickedFocus: a click during a search
// lands on the row under the pointer, closes the search and keeps that focus,
// so the next rune goes into the field the reader clicked.
func TestFormSearchClickClosesItAndKeepsTheClickedFocus(t *testing.T) {
	t.Parallel()
	tu, _ := formTUI(t, []wire.FormField{
		{Name: "cache", Kind: form.KindToggle, Label: "Cache"},
		{Name: "host", Kind: form.KindText, Label: "Host"},
	})
	v := tu.form
	feed(tu, "/")
	if v.search == nil {
		t.Fatal("the search row did not open")
	}
	r := v.float.Rect
	row := formRowOf(t, tu, 1) - v.top
	tu.formMouse(mouseEvent{btn: 0, x: r.X + 4, y: r.Y + v.stripRows() + row + 1})
	if v.search != nil {
		t.Fatal("the click left the search row owning the keyboard")
	}
	if v.focus != 1 {
		t.Fatalf("the click focused %d, want the text row at 1", v.focus)
	}
	feed(tu, "x")
	if got := v.texts[1].String(); got != "x" {
		t.Fatalf("the clicked row holds %q, want the typed x", got)
	}
}

// TestFormEnterPicksOnTheLastRowOfASection: a pickable row takes the pick
// wherever it sits, even as the last row of a section. Only a row that takes no
// pick moves the section.
func TestFormEnterPicksOnTheLastRowOfASection(t *testing.T) {
	t.Parallel()
	tu, got := formTUI(t, []wire.FormField{
		{Name: "flag", Kind: form.KindToggle, Label: "Flag", Section: "First"},
		{Name: "name", Kind: form.KindText, Label: "Name", Value: "job", Section: "Second"},
	})
	v := tu.form
	feed(tu, "\r")
	if !v.on[0] {
		t.Fatal("enter on the section's only row did not pick the toggle")
	}
	if v.sec != 0 || v.focus != 0 {
		t.Fatalf("the pick moved to section %d focus %d", v.sec, v.focus)
	}
	testutil.NoMsg(t, got)
	feed(tu, "\t")
	if v.sec != 1 || v.focus != 1 {
		t.Fatalf("tab landed on section %d focus %d", v.sec, v.focus)
	}
	feed(tu, "\r")
	req := formAnswerReq(t, nextBoxMsg(t, got))
	if req.Values["name"] != "job" {
		t.Fatalf("the answer lost the name: %+v", req.Values)
	}
}

// TestFormSearchEmptyQueryKeepsTheFocus: the search row opens on an empty query
// without jumping, so a search the reader never narrowed loses no place. The
// first rune starts the jump.
func TestFormSearchEmptyQueryKeepsTheFocus(t *testing.T) {
	t.Parallel()
	tu, _ := formTUI(t, []wire.FormField{
		{Name: "one", Kind: form.KindText, Label: "One", Value: "x", Section: "First"},
		{Name: "two", Kind: form.KindToggle, Label: "Two", Section: "Second"},
	})
	v := tu.form
	feed(tu, "\t")
	if v.sec != 1 || v.focus != 1 {
		t.Fatalf("tab landed on section %d focus %d", v.sec, v.focus)
	}
	feed(tu, "/")
	if v.focus != 1 {
		t.Fatalf("the empty query jumped to focus %d, want 1", v.focus)
	}
	if screen := formScreenText(t, tu); strings.Contains(screen, "no match") {
		t.Fatalf("the empty query says it matched nothing:\n%s", screen)
	}
	feed(tu, "\r")
	if v.search != nil || v.focus != 1 {
		t.Fatalf("enter on the empty query left search %v focus %d", v.search != nil, v.focus)
	}
	feed(tu, "/")
	feed(tu, "one")
	if v.sec != 0 || v.focus != 0 {
		t.Fatalf("the first rune left section %d focus %d, want One", v.sec, v.focus)
	}
}
