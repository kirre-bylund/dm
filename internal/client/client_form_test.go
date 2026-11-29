package client

// The form float driven through a tui: the float opens on the focused pane's
// form, takes its keys, and sends the answer the reader gives it.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"dm/internal/form"
	"dm/internal/layout"
	"dm/internal/theme"
	"dm/internal/ui"
	"dm/internal/vt"
	"dm/internal/wire"
)

// formIntPtr is a declared bound on a hand-built field.
func formIntPtr(n int) *int { return &n }

// formFields is one field of every kind this chunk paints, in declaration
// order, with the note between two focusable fields so the focus has to step
// over it.
func formFields() []wire.FormField {
	return []wire.FormField{
		{Name: "project", Kind: form.KindText, Label: "Project", Value: "dm",
			Required: true, MaxLength: formIntPtr(32)},
		{Name: "hint", Kind: form.KindNote, Text: "Applies to every workspace."},
		{Name: "mode", Kind: form.KindChoice, Label: "Mode", Value: "solo",
			Options: []wire.FormOption{"solo", "team"}},
		{Name: "tags", Kind: form.KindMulti, Label: "Tags",
			Options: []wire.FormOption{"fast", "safe"}},
		{Name: "cache", Kind: form.KindToggle, Label: "Cache", Value: true},
		{Name: "workers", Kind: form.KindNumber, Label: "Workers", Value: float64(4),
			Min: formIntPtr(1), Max: formIntPtr(16)},
		{Name: "size", Kind: form.KindRange, Label: "Size", Value: float64(3),
			Min: formIntPtr(1), Max: formIntPtr(10)},
		{Name: "accent", Kind: form.KindColour, Label: "Accent", Value: "#d94f6a"},
	}
}

// formTUI is a client with one form listed on the focused pane, its float open.
func formTUI(t *testing.T, fields []wire.FormField) (*tui, chan wire.Msg) {
	t.Helper()
	tu, got := switcherTUI(t)
	tu.snap.Form = []wire.Form{{
		ID: "f1", Pane: "w1p1", Title: "Project settings", AskedBy: "pi", Fields: fields,
	}}
	tu.syncForm()
	return tu, got
}

// formScreenText is every row of the float's interior, trimmed, one string.
func formScreenText(t *testing.T, tu *tui) string {
	t.Helper()
	v := tu.form
	if v == nil {
		t.Fatal("no form float")
	}
	var buf bytes.Buffer
	v.float.Draw(&buf, theme.DefaultTheme())
	screen := vt.NewTerm(tu.snap.Cols, tu.snap.Rows)
	screen.Write(buf.Bytes())
	screen.Flush()
	r := v.float.Rect
	var rows []string
	for y := r.Y; y < r.Y+r.H; y++ {
		rows = append(rows, boxScreenRow(screen, y, r.X, r.W))
	}
	return strings.Join(rows, "\n")
}

// formDrawnAt draws the float through its real Draw path on a cols x rows
// screen and returns the screen and the float's interior rect. The draw goes
// through the panel, so a test sees the border the reader sees, clamped right
// border included.
func formDrawnAt(t *testing.T, tu *tui, cols, rows int) (*vt.Term, layout.Rect) {
	t.Helper()
	v := tu.form
	if v == nil {
		t.Fatal("no form float")
	}
	tu.snap.Cols, tu.snap.Rows = cols, rows
	v.fit(tu.snap, theme.DefaultTheme())
	var buf bytes.Buffer
	v.float.Draw(&buf, theme.DefaultTheme())
	screen := vt.NewTerm(cols, rows)
	screen.Write(buf.Bytes())
	screen.Flush()
	return screen, v.float.Rect
}

// formPaintedRowAt is the first drawn row that carries want, with its row index
// and its text, trailing blanks trimmed.
func formPaintedRowAt(t *testing.T, screen *vt.Term, rows, cols int, want string) (int, string) {
	t.Helper()
	for y := 0; y < rows; y++ {
		var b strings.Builder
		for x := 0; x < cols; x++ {
			c := screen.Grid().Cell(x, y).Content
			if c == "" {
				c = " "
			}
			b.WriteString(c)
		}
		row := strings.TrimRight(b.String(), " ")
		if strings.Contains(row, want) {
			return y, row
		}
	}
	t.Fatalf("no painted row carries %q", want)
	return 0, ""
}

// formAnswerReq reads the body of a form-answer request.
func formAnswerReq(t *testing.T, m wire.Msg) form.AnswerReq {
	t.Helper()
	if m.Type != "req" || m.Action != "form-answer" {
		t.Fatalf("request = %+v, want form-answer", m)
	}
	var req form.AnswerReq
	if err := json.Unmarshal(m.Res, &req); err != nil {
		t.Fatalf("answer body: %v", err)
	}
	return req
}

// formRowOf is the interior row a field's first line sits on, the way the mouse
// hit test reads it.
func formRowOf(t *testing.T, tu *tui, field int) int {
	t.Helper()
	v := tu.form
	for i, ln := range v.sectionLines(theme.DefaultTheme(), v.float.Rect.W) {
		if ln.field == field {
			return i
		}
	}
	t.Fatalf("no row for field %d", field)
	return -1
}

// TestFormSnapshotOpensAndClosesOneFloat: a snapshot that lists the focused
// pane's form opens one float and gives it the keyboard, and the snapshot that
// drops the form takes it down.
func TestFormSnapshotOpensAndClosesOneFloat(t *testing.T) {
	t.Parallel()
	tu, _ := switcherTUI(t)
	tu.snap.Form = []wire.Form{{
		ID: "f1", Pane: "w1p1", Title: "Project settings", AskedBy: "pi", Fields: formFields(),
	}}
	tu.apply(wire.Msg{Type: "snapshot", Snap: tu.snap})
	if tu.form == nil || tu.mode != "form" {
		t.Fatalf("the snapshot did not open the float: %v mode %q", tu.form, tu.mode)
	}
	if len(tu.floats) != 1 || tu.floats[0].ID != formFloatID {
		t.Fatalf("floats = %d, want one form float", len(tu.floats))
	}
	for _, want := range []string{"Project settings", "pi"} {
		if !strings.Contains(tu.form.float.Title, want) {
			t.Fatalf("title = %q, want %q in the border", tu.form.float.Title, want)
		}
	}
	tu.snap.Form = nil
	tu.apply(wire.Msg{Type: "snapshot", Snap: tu.snap})
	if tu.form != nil || tu.mode != "" || len(tu.floats) != 0 {
		t.Fatalf("the snapshot without the form kept the float: %v mode %q", tu.form, tu.mode)
	}
}

// TestFormOnAnotherPaneOpensNothing: a form on a pane the active window does not
// carry never paints over the window the reader is in.
func TestFormOnAnotherPaneOpensNothing(t *testing.T) {
	t.Parallel()
	tu, _ := switcherTUI(t)
	tu.snap.Form = []wire.Form{{
		ID: "f9", Pane: "w9p1", AskedBy: "pi", Fields: formFields(),
	}}
	tu.syncForm()
	if tu.form != nil || tu.mode != "" {
		t.Fatalf("an off-screen form opened the float: %v mode %q", tu.form, tu.mode)
	}
}

// TestFormWaitsForAnOverlay: a form that arrives while another overlay owns the
// desk waits, and opens when the desk is free again.
func TestFormWaitsForAnOverlay(t *testing.T) {
	t.Parallel()
	tu, _ := switcherTUI(t)
	tu.mode = "rename"
	tu.snap.Form = []wire.Form{{
		ID: "f1", Pane: "w1p1", AskedBy: "pi", Fields: formFields(),
	}}
	tu.syncForm()
	if tu.form != nil || !tu.formDeferred {
		t.Fatalf("the form opened over an overlay: %v deferred %v", tu.form, tu.formDeferred)
	}
	tu.mode = ""
	tu.openDeferredFloats()
	if tu.form == nil || tu.mode != "form" {
		t.Fatalf("the deferred form did not open: %v mode %q", tu.form, tu.mode)
	}
}

// TestFormFocusStepsOverNotes: tab and shift-tab move the focus field by field,
// skipping the notes, and wrap at either end.
func TestFormFocusStepsOverNotes(t *testing.T) {
	t.Parallel()
	tu, _ := formTUI(t, formFields())
	if tu.form.focus != 0 {
		t.Fatalf("focus = %d, want the first text field", tu.form.focus)
	}
	feed(tu, "\t")
	if tu.form.focus != 2 {
		t.Fatalf("tab focused %d, want the choice at 2, the note skipped", tu.form.focus)
	}
	feed(tu, "\t")
	if tu.form.focus != 3 {
		t.Fatalf("tab focused %d, want the multi at 3", tu.form.focus)
	}
	feed(tu, "\x1b[Z")
	if tu.form.focus != 2 {
		t.Fatalf("shift-tab focused %d, want the choice at 2", tu.form.focus)
	}
	for i := 0; i < 7; i++ {
		feed(tu, "\t")
	}
	if tu.form.focus != 2 {
		t.Fatalf("tab wrapped to %d, want 2 after a full turn", tu.form.focus)
	}
}

// TestFormWithNoFocusableField: a note takes no focus, and a form with nothing
// else still opens and paints.
func TestFormWithNoFocusableField(t *testing.T) {
	t.Parallel()
	tu, _ := formTUI(t, []wire.FormField{
		{Name: "hint", Kind: form.KindNote, Text: "Nothing to fill in."},
	})
	if tu.form == nil || tu.form.focus != -1 {
		t.Fatalf("form = %v focus = %d, want an open form with no focus", tu.form != nil, tu.form.focus)
	}
	text := formScreenText(t, tu)
	if !strings.Contains(text, "Nothing to fill in.") {
		t.Fatalf("the note did not paint:\n%s", text)
	}
}

// TestFormDrawsEachKind: every field this chunk paints carries its label, its
// state and its value on a row of its own.
func TestFormDrawsEachKind(t *testing.T) {
	t.Parallel()
	tu, _ := formTUI(t, formFields())
	text := formScreenText(t, tu)
	for _, want := range []string{
		"Project", "dm",
		"Applies to every workspace.",
		"Mode", "solo", "team",
		"Tags", "fast", "safe",
		"[x] Cache",
		"Workers", "4",
		"Size", "[", "3",
		"Accent", "#d94f6a",
		"tab", "shift-tab", "space", "ctrl+s", "esc",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("the float does not draw %q:\n%s", want, text)
		}
	}
	// A multi is unpicked, so its boxes are empty and no other option is green.
	if !strings.Contains(text, "[ ] 1  fast") {
		t.Fatalf("the multi row lost its empty box:\n%s", text)
	}
	// The range's bar is between its ends: at least one filled cell and one
	// empty cell, so the value reads as a share of the run.
	for _, want := range []string{"█", "░"} {
		if !strings.Contains(text, want) {
			t.Fatalf("the range bar does not draw %q:\n%s", want, text)
		}
	}
}

// TestFormToggleAndChoiceTakeAKey: space flips a toggle and picks the option
// under a choice's cursor, and the picked option is what the answer carries.
func TestFormToggleAndChoiceTakeAKey(t *testing.T) {
	t.Parallel()
	tu, got := formTUI(t, formFields())
	// Tab to the toggle at 4 and flip it off.
	for i := 0; i < 3; i++ {
		feed(tu, "\t")
	}
	if tu.form.focus != 4 {
		t.Fatalf("focus = %d, want the toggle at 4", tu.form.focus)
	}
	feed(tu, " ")
	if tu.form.on[4] {
		t.Fatal("space did not flip the toggle off")
	}
	// Shift-tab back to the choice at 2, move to team and pick it.
	feed(tu, "\x1b[Z")
	feed(tu, "\x1b[Z")
	if tu.form.focus != 2 {
		t.Fatalf("focus = %d, want the choice at 2", tu.form.focus)
	}
	feed(tu, "l")
	if tu.form.sel[2] != 1 {
		t.Fatalf("option cursor = %d, want team at 1", tu.form.sel[2])
	}
	feed(tu, " ")
	if tu.form.pick[2] != 1 {
		t.Fatalf("choice pick = %d, want team at 1", tu.form.pick[2])
	}
	_ = got
}

// TestFormMousePressPicks: a press on the toggle flips it, and a press on a
// choice's option row focuses the field and picks that option.
func TestFormMousePressPicks(t *testing.T) {
	t.Parallel()
	tu, _ := formTUI(t, formFields())
	press := func(field, option int) {
		t.Helper()
		v := tu.form
		row := -1
		for i, ln := range v.sectionLines(theme.DefaultTheme(), v.float.Rect.W) {
			if ln.field == field && ln.option == option {
				row = i
				break
			}
		}
		if row < 0 {
			t.Fatalf("no row for field %d option %d", field, option)
		}
		x := v.float.Rect.X + 3
		y := v.float.Rect.Y + row - v.top
		feed(tu, fmt.Sprintf("\x1b[<0;%d;%dM", x, y+1))
	}
	// The toggle at 4 starts on, so the press flips it off.
	press(4, -1)
	if tu.form.focus != 4 || tu.form.on[4] {
		t.Fatalf("the press left focus %d and the toggle %v", tu.form.focus, tu.form.on[4])
	}
	// The choice at 2 starts on solo; a press on the team row picks it.
	press(2, 1)
	if tu.form.focus != 2 || tu.form.pick[2] != 1 {
		t.Fatalf("the press left focus %d and the choice %d", tu.form.focus, tu.form.pick[2])
	}
}

// TestFormSubmitSendsTypedValues: the answer carries the text the reader typed,
// the toggle they flipped and the labelled choice they picked, and the float
// waits for the daemon instead of closing on hope.
func TestFormSubmitSendsTypedValues(t *testing.T) {
	t.Parallel()
	tu, got := formTUI(t, formFields())
	feed(tu, "x")
	// Walk the form: the choice, the multi, the toggle the reader flips off, and
	// the range last, where enter submits.
	feed(tu, "\t")
	if tu.form.focus != 2 {
		t.Fatalf("focus = %d, want the choice at 2", tu.form.focus)
	}
	feed(tu, "l")
	feed(tu, " ")
	feed(tu, "\t")
	if tu.form.focus != 3 {
		t.Fatalf("focus = %d, want the multi at 3", tu.form.focus)
	}
	feed(tu, "\t")
	if tu.form.focus != 4 {
		t.Fatalf("focus = %d, want the toggle at 4", tu.form.focus)
	}
	feed(tu, " ")
	for i := 0; i < 3; i++ {
		feed(tu, "\t")
	}
	if tu.form.focus != 7 {
		t.Fatalf("focus = %d, want the last field at 7", tu.form.focus)
	}
	feed(tu, "\r")
	m := nextBoxMsg(t, got)
	if m.Target != "f1" {
		t.Fatalf("answer target = %q, want f1", m.Target)
	}
	req := formAnswerReq(t, m)
	if req.Cancel {
		t.Fatalf("submit sent a cancel: %+v", req)
	}
	if req.Values["project"] != "dmx" {
		t.Fatalf("project = %#v, want the typed dmx", req.Values["project"])
	}
	if req.Values["mode"] != "team" {
		t.Fatalf("mode = %#v, want the picked label team", req.Values["mode"])
	}
	if got, ok := req.Values["cache"].(bool); !ok || got {
		t.Fatalf("cache = %#v, want true, the toggle was not flipped", req.Values["cache"])
	}
	if req.Values["workers"] != float64(4) {
		t.Fatalf("workers = %#v, want 4", req.Values["workers"])
	}
	if req.Values["size"] != float64(3) {
		t.Fatalf("size = %#v, want 3", req.Values["size"])
	}
	if req.Values["accent"] != "#d94f6a" {
		t.Fatalf("accent = %#v, want the declared colour", req.Values["accent"])
	}
	if _, ok := req.Values["hint"]; ok {
		t.Fatal("the answer carried the note")
	}
	if tu.form == nil || !tu.form.pending {
		t.Fatal("the float closed before the daemon answered")
	}
	// The daemon pushes the snapshot the answer earned: the form it lists is
	// answered, so the float closes and never reopens.
	tu.snap.Form[0].Answer = &wire.FormAnswer{}
	tu.syncForm()
	if tu.form != nil || tu.mode != "" || len(tu.floats) != 0 {
		t.Fatalf("the answered form kept the float: %v mode %q", tu.form, tu.mode)
	}
	tu.syncForm()
	if tu.form != nil {
		t.Fatal("the answered form reopened on the next snapshot")
	}
}

// TestFormEscCancels: esc sends a cancel with no values.
func TestFormEscCancels(t *testing.T) {
	t.Parallel()
	tu, got := formTUI(t, formFields())
	feed(tu, "\x1b")
	m := nextBoxMsg(t, got)
	req := formAnswerReq(t, m)
	if !req.Cancel || len(req.Values) != 0 {
		t.Fatalf("esc sent %+v, want a bare cancel", req)
	}
	if tu.form == nil || !tu.form.pending {
		t.Fatal("esc closed the float before the daemon answered")
	}
}

// TestFormRefusalKeepsTheFormAndMovesFocus: a server refusal paints its message
// on one row, moves the focus to the field it names and leaves the form open.
func TestFormRefusalKeepsTheFormAndMovesFocus(t *testing.T) {
	t.Parallel()
	tu, got := formTUI(t, []wire.FormField{
		{Name: "project", Kind: form.KindText, Label: "Project", Required: true},
		{Name: "cache", Kind: form.KindToggle, Label: "Cache"},
	})
	// The text is empty, so the submit carries neither required value and the
	// daemon refuses it.
	feed(tu, "\t")
	if tu.form.focus != 1 {
		t.Fatalf("focus = %d, want the toggle at 1", tu.form.focus)
	}
	// A toggle takes the pick, so ctrl+s is the submit key here.
	feed(tu, "\x13")
	m := nextBoxMsg(t, got)
	tu.apply(wire.Msg{
		Type: "resp", Action: "form-answer", ID: m.ID, OK: false,
		Error: `form: bad_value: required field "project" is left out of the answer`,
	})
	if tu.form == nil || tu.mode != "form" {
		t.Fatalf("a refusal closed the form: %v mode %q", tu.form, tu.mode)
	}
	if !strings.Contains(tu.form.note, "bad_value") {
		t.Fatalf("status = %q, want the daemon's message", tu.form.note)
	}
	if tu.form.focus != 0 {
		t.Fatalf("focus = %d, want the named field at 0", tu.form.focus)
	}
	if tu.form.pending {
		t.Fatal("a refusal left the form waiting")
	}
	text := formScreenText(t, tu)
	if !strings.Contains(text, "bad_value") {
		t.Fatalf("the refusal is not on the screen:\n%s", text)
	}
}

// formScreen draws the float and returns the terminal it painted, so a test can
// read the colour of a cell the reader would see.
func formScreen(t *testing.T, tu *tui) *vt.Term {
	t.Helper()
	v := tu.form
	if v == nil {
		t.Fatal("no form float")
	}
	var buf bytes.Buffer
	v.float.Draw(&buf, theme.DefaultTheme())
	screen := vt.NewTerm(tu.snap.Cols, tu.snap.Rows)
	screen.Write(buf.Bytes())
	screen.Flush()
	return screen
}

// formColourRect is a colour block's square on the screen: the rect the painter
// hands the component, and the value behind it.
func formColourRect(t *testing.T, tu *tui) (layout.Rect, *ui.Colour) {
	t.Helper()
	v := tu.form
	lines := v.sectionLines(theme.DefaultTheme(), v.float.Rect.W)
	for i, ln := range lines {
		if ln.colour == nil || ln.colourRow != 1 {
			continue
		}
		top := i - 1 - v.top
		return layout.Rect{
			X: v.float.Rect.X + 2,
			Y: v.float.Rect.Y + top + 1,
			W: ln.sqW,
			H: ln.sqH,
		}, ln.colour
	}
	t.Fatalf("no colour square in the form")
	return layout.Rect{}, nil
}

// formCursor is the square's cursor cell, relative to the square: the one cell
// painted solid in the handle colour.
func formCursor(t *testing.T, tu *tui, sq layout.Rect) (int, int) {
	t.Helper()
	handle := theme.DefaultTheme().Palette.BarAccent
	want := vt.RGBColor(uint8(handle.R), uint8(handle.G), uint8(handle.B))
	screen := formScreen(t, tu)
	for y := sq.Y; y < sq.Y+sq.H; y++ {
		for x := sq.X; x < sq.X+sq.W; x++ {
			cell := screen.Grid().Cell(x, y)
			if cell.Style.Fg == want && cell.Style.Bg == want {
				return x - sq.X, y - sq.Y
			}
		}
	}
	t.Fatalf("no cursor cell in the square")
	return -1, -1
}

// TestFormColourPaintsItsBlock: a colour field is its label and hex, the square
// of half blocks and the saturation bar under it, and the answer carries the
// hex string.
func TestFormColourPaintsItsBlock(t *testing.T) {
	t.Parallel()
	tu, got := formTUI(t, []wire.FormField{
		{Name: "project", Kind: form.KindText, Label: "Project", Value: "dm"},
		{Name: "colour", Kind: form.KindColour, Label: "Colour", Value: "#bb9af7"},
	})
	if tu.form == nil || tu.mode != "form" {
		t.Fatalf("the colour field closed the form: %v mode %q", tu.form, tu.mode)
	}
	text := formScreenText(t, tu)
	for _, want := range []string{"Colour", "#bb9af7", "▀"} {
		if !strings.Contains(text, want) {
			t.Fatalf("the colour block does not paint %q:\n%s", want, text)
		}
	}
	sq, c := formColourRect(t, tu)
	if sq.W < 8 || sq.H < 4 {
		t.Fatalf("the square is %dx%d cells", sq.W, sq.H)
	}
	// Each cell carries two square pixels, so the field is twice as wide as it
	// is tall.
	if sq.W < 2*sq.H-1 || sq.W > 2*sq.H+1 {
		t.Fatalf("the square is %dx%d cells, want twice as wide as tall", sq.W, sq.H)
	}
	screen := formScreen(t, tu)
	// Every cell of the square is a half block: the field paints w by 2h pixels.
	for y := sq.Y; y < sq.Y+sq.H; y++ {
		for x := sq.X; x < sq.X+sq.W; x++ {
			if cell := screen.Grid().Cell(x, y); cell.Content != "▀" {
				t.Fatalf("cell %d,%d = %q, want a half block", x, y, cell.Content)
			}
		}
	}
	if c.Hex() != "#bb9af7" {
		t.Fatalf("the declared colour opened as %s", c.Hex())
	}
	// The colour field is focusable, so tab reaches it and enter submits its
	// value as the #rrggbb string.
	feed(tu, "\t")
	if tu.form.focus != 1 {
		t.Fatalf("tab focused %d, want the colour at 1", tu.form.focus)
	}
	// The focused field's saturation bar sits under the square and wears the
	// bright handle colour at the pinned saturation.
	handle := theme.DefaultTheme().Palette.BarAccent
	wantHandle := vt.RGBColor(uint8(handle.R), uint8(handle.G), uint8(handle.B))
	screen = formScreen(t, tu)
	found := false
	for x := sq.X; x < sq.X+sq.W; x++ {
		if screen.Grid().Cell(x, sq.Y+sq.H).Style.Fg == wantHandle {
			found = true
		}
	}
	if !found {
		t.Fatalf("the saturation bar has no handle under the square")
	}
	feed(tu, "\r")
	req := formAnswerReq(t, nextBoxMsg(t, got))
	if req.Values["colour"] != "#bb9af7" {
		t.Fatalf("colour = %#v, want the hex string", req.Values["colour"])
	}
}

// TestFormColourPressPicksTheCell: a press on the square lands on the cell under
// the pointer, and the answer carries exactly that cell's colour.
func TestFormColourPressPicksTheCell(t *testing.T) {
	t.Parallel()
	tu, got := formTUI(t, []wire.FormField{
		{Name: "colour", Kind: form.KindColour, Label: "Colour", Value: "#bb9af7"},
	})
	sq, c := formColourRect(t, tu)
	screen := formScreen(t, tu)
	// A cell away from the cursor, so the painted cell is the gradient's.
	at := struct{ x, y int }{sq.X + 3, sq.Y + 2}
	before := screen.Grid().Cell(at.x, at.y)
	tu.formMouse(mouseEvent{btn: 0, x: at.x + 1, y: at.y + 1})
	if cx, cy := formCursor(t, tu, sq); cx != 3 || cy != 2 {
		t.Fatalf("the press landed on %d,%d, want 3,2", cx, cy)
	}
	// The gradient cell that was under the pointer is the colour the answer
	// claims, so the hit test and the paint agree.
	want := fmt.Sprintf("#%02x%02x%02x", before.Style.Fg.R, before.Style.Fg.G, before.Style.Fg.B)
	if c.Hex() != want {
		t.Fatalf("the press took %s, want the painted cell %s", c.Hex(), want)
	}
	// A press on the saturation bar's end pins the square to that cell: the
	// bar's handle lands on its last cell.
	barY := sq.Y + sq.H
	tu.formMouse(mouseEvent{btn: 0, x: sq.X + sq.W, y: barY + 1})
	handle := formScreen(t, tu).Grid().Cell(sq.X+sq.W-1, barY)
	if want := vt.RGBColor(uint8(theme.DefaultTheme().Palette.BarAccent.R),
		uint8(theme.DefaultTheme().Palette.BarAccent.G),
		uint8(theme.DefaultTheme().Palette.BarAccent.B)); handle.Style.Fg != want {
		t.Fatalf("the bar's handle is not on its last cell: %+v", handle.Style.Fg)
	}
	feed(tu, "\r")
	req := formAnswerReq(t, nextBoxMsg(t, got))
	hex, _ := req.Values["colour"].(string)
	if hex != c.Hex() {
		t.Fatalf("colour = %#v, want %s", req.Values["colour"], c.Hex())
	}
	if !strings.HasPrefix(hex, "#") || len(hex) != 7 {
		t.Fatalf("the answer is not #rrggbb: %#v", req.Values["colour"])
	}
}

// formBarColour is the colour the saturation bar's filled share paints: the
// value's own colour, read back from the screen.
func formBarColour(t *testing.T, tu *tui, sq layout.Rect) string {
	t.Helper()
	handle := theme.DefaultTheme().Palette.BarAccent
	dim := theme.DefaultTheme().Palette.RailDim
	skip := map[vt.Color]bool{
		vt.RGBColor(uint8(handle.R), uint8(handle.G), uint8(handle.B)): true,
		vt.RGBColor(uint8(dim.R), uint8(dim.G), uint8(dim.B)):          true,
	}
	screen := formScreen(t, tu)
	for x := sq.X; x < sq.X+sq.W; x++ {
		cell := screen.Grid().Cell(x, sq.Y+sq.H)
		if !skip[cell.Style.Fg] {
			return fmt.Sprintf("#%02x%02x%02x", cell.Style.Fg.R, cell.Style.Fg.G, cell.Style.Fg.B)
		}
	}
	t.Fatalf("the bar painted no filled share")
	return ""
}

// TestFormColourKeysMoveTheCell: left and right move the hue and j and k the
// lightness, the cursor stops at the edge, and the submitted value follows the
// cell it lands on.
func TestFormColourKeysMoveTheCell(t *testing.T) {
	t.Parallel()
	tu, got := formTUI(t, []wire.FormField{
		{Name: "colour", Kind: form.KindColour, Label: "Colour", Value: "#bb9af7"},
	})
	sq, c := formColourRect(t, tu)
	tu.formMouse(mouseEvent{btn: 0, x: sq.X + 6 + 1, y: sq.Y + 4 + 1})
	if cx, cy := formCursor(t, tu, sq); cx != 6 || cy != 4 {
		t.Fatalf("the press landed on %d,%d, want 6,4", cx, cy)
	}
	start := c.Hex()
	feed(tu, "\x1b[C")
	if cx, _ := formCursor(t, tu, sq); cx != 7 {
		t.Fatalf("right arrow left the cursor at %d", cx)
	}
	if c.Hex() == start {
		t.Fatal("a hue step did not move the colour")
	}
	feed(tu, "\x1b[D")
	if c.Hex() != start {
		t.Fatalf("left arrow did not return to %s", start)
	}
	feed(tu, "j")
	if _, cy := formCursor(t, tu, sq); cy != 5 {
		t.Fatalf("j left the cursor at row %d", cy)
	}
	// The edge holds, and the value is the edge cell's colour.
	for i := 0; i < 30; i++ {
		feed(tu, "\x1b[D")
		feed(tu, "k")
	}
	if cx, cy := formCursor(t, tu, sq); cx != 0 || cy != 0 {
		t.Fatalf("the cursor ran past the origin: %d,%d", cx, cy)
	}
	// The bar's filled share is painted in the value's own colour, so the bar
	// and the answer agree on the colour the corner stands for.
	want := formBarColour(t, tu, sq)
	if c.Hex() != want {
		t.Fatalf("the corner took %s, want the colour the bar paints %s", c.Hex(), want)
	}
	feed(tu, "\r")
	req := formAnswerReq(t, nextBoxMsg(t, got))
	if req.Values["colour"] != c.Hex() {
		t.Fatalf("colour = %#v, want %s", req.Values["colour"], c.Hex())
	}
}

// TestFormColourRefusesABadDefault: a declared default that is not #rrggbb is
// refused on one row and the field starts from the first theme accent, so one
// typo never fails the whole form.
func TestFormColourRefusesABadDefault(t *testing.T) {
	t.Parallel()
	tu, got := formTUI(t, []wire.FormField{
		{Name: "project", Kind: form.KindText, Label: "Project", Value: "dm"},
		{Name: "colour", Kind: form.KindColour, Label: "Colour", Value: "#zz9af7"},
	})
	if tu.form == nil || tu.mode != "form" {
		t.Fatalf("a bad colour default closed the form: %v mode %q", tu.form, tu.mode)
	}
	text := formScreenText(t, tu)
	if !strings.Contains(text, "#zz9af7 is not #rrggbb") {
		t.Fatalf("the field does not say the default was refused:\n%s", text)
	}
	accent := theme.DefaultTheme().Accents[0].Hex()
	if got := tu.form.colours[1].Hex(); got != accent {
		t.Fatalf("the refused field started at %s, want the theme accent %s", got, accent)
	}
	// The rest of the form still paints and still submits.
	if !strings.Contains(text, "Project") || !strings.Contains(text, "dm") {
		t.Fatalf("the refusal cost the other fields their rows:\n%s", text)
	}
	feed(tu, "\t")
	feed(tu, "\r")
	req := formAnswerReq(t, nextBoxMsg(t, got))
	if req.Values["colour"] != accent {
		t.Fatalf("colour = %#v, want %s", req.Values["colour"], accent)
	}
	if req.Values["project"] != "dm" {
		t.Fatalf("project = %#v, want dm", req.Values["project"])
	}
}

// The rest of dm binds h, j, k and l for movement, so a field with nothing to
// type moves on them too. A text field keeps every letter.
func TestFormVimKeysMoveANonTextField(t *testing.T) {
	t.Parallel()
	tu, got := formTUI(t, []wire.FormField{
		{Name: "name", Kind: form.KindText, Label: "Name", Value: "dm"},
		{Name: "colour", Kind: form.KindColour, Label: "Colour", Value: "#bb9af7"},
	})
	_ = got
	// Typing still reaches the text field the float opens on.
	feed(tu, "l")
	if s := tu.form.texts[0].String(); s != "dml" {
		t.Fatalf("text field = %q, want dml", s)
	}
	feed(tu, "\t")
	if tu.form.focus != 1 {
		t.Fatalf("focus = %d, want the colour at 1", tu.form.focus)
	}
	sq, c := formColourRect(t, tu)
	tu.formMouse(mouseEvent{btn: 0, x: sq.X + 6 + 1, y: sq.Y + 4 + 1})
	start := c.Hex()
	feed(tu, "l")
	if cx, _ := formCursor(t, tu, sq); cx != 7 {
		t.Fatalf("l left the cursor at %d, want 7", cx)
	}
	if c.Hex() == start {
		t.Fatal("l did not move the colour")
	}
	feed(tu, "h")
	if c.Hex() != start {
		t.Fatalf("h did not return to %s", start)
	}
	feed(tu, "j")
	if _, cy := formCursor(t, tu, sq); cy != 5 {
		t.Fatalf("j left the cursor on row %d, want 5", cy)
	}
	feed(tu, "k")
	if _, cy := formCursor(t, tu, sq); cy != 4 {
		t.Fatalf("k left the cursor on row %d, want 4", cy)
	}
}

// TestFormStatusRowElides: the status row stops one cell short like the rule and
// the keys, so a float clamped to the right edge keeps the mark inside the box
// at exactly the narrow widths the row has to cut. The read-only reason still
// fits whole at 40 columns, and a long daemon refusal takes the same treatment.
func TestFormStatusRowElides(t *testing.T) {
	settingsConfigPath(t, "prefix \"ctrl+b\"\n")
	tu, _ := switcherTUI(t)
	tu.readOnly = true
	tu.snap.Cols, tu.snap.Rows = 40, 30
	tu.openSettings()
	v := tu.form
	reason := v.note
	if !strings.Contains(reason, "read-only") {
		t.Fatalf("status = %q, want the read-only reason", reason)
	}
	th := theme.DefaultTheme()
	mark := th.Glyphs.ElideMark()
	border := th.Glyphs.BorderVertical

	// 40 columns clamps the float to the right edge: X+W == cols, so the right
	// border lands on the last screen column. The reason still paints whole.
	screen, r := formDrawnAt(t, tu, 40, 30)
	if r.X+r.W != 40 {
		t.Fatalf("the float %+v is not pinned to 40 columns", r)
	}
	y, row := formPaintedRowAt(t, screen, 30, 40, "read-only")
	if !strings.Contains(row, reason) {
		t.Fatalf("the 40 column status row cuts the reason: %q", row)
	}
	if got := screen.Grid().Cell(r.X+r.W-1, y).Content; got != border {
		t.Fatalf("the right border is not the last cell: %q in %q", got, row)
	}

	// 24 columns cuts it. The mark is the last cell before the border, and the
	// border never eats it.
	screen, r = formDrawnAt(t, tu, 24, 30)
	if r.X+r.W != 24 {
		t.Fatalf("the float %+v is not pinned to 24 columns", r)
	}
	y, row = formPaintedRowAt(t, screen, 30, 24, "read-only")
	if got := screen.Grid().Cell(r.X+r.W-2, y).Content; got != mark {
		t.Fatalf("the last cell before the border = %q, want the mark %q; row %q", got, mark, row)
	}
	if got := screen.Grid().Cell(r.X+r.W-1, y).Content; got != border {
		t.Fatalf("the right border is not the last cell: %q in %q", got, row)
	}
	if !strings.Contains(row, " read-only") {
		t.Fatalf("the cut status row dropped its head: %q", row)
	}

	// A long daemon refusal on the same row keeps the mark inside the border.
	tu2, _ := formTUI(t, formFields())
	tu2.form.note = strings.Repeat("bad_value: that field is refused ", 4)
	screen, r = formDrawnAt(t, tu2, 40, 30)
	y, row = formPaintedRowAt(t, screen, 30, 40, "bad_value")
	if got := screen.Grid().Cell(r.X+r.W-2, y).Content; got != mark {
		t.Fatalf("a long refusal's last cell before the border = %q, want the mark %q; row %q", got, mark, row)
	}
	if got := screen.Grid().Cell(r.X+r.W-1, y).Content; got != border {
		t.Fatalf("the right border is not the last cell: %q in %q", got, row)
	}
}

// formOptionRowOf is the interior row one option of a choice or a multi sits
// on, -1 when the option has no row on screen.
func formOptionRowOf(t *testing.T, tu *tui, field, option int) int {
	t.Helper()
	v := tu.form
	for i, ln := range v.sectionLines(theme.DefaultTheme(), v.float.Rect.W) {
		if ln.field == field && ln.option == option {
			return i
		}
	}
	t.Fatalf("no row for field %d option %d", field, option)
	return -1
}

// vtGround is a theme colour as the cell ground a replayed screen reports.
func vtGround(c theme.RGB) vt.Color {
	return vt.RGBColor(uint8(c.R), uint8(c.G), uint8(c.B))
}

// TestFormFocusRowCarriesTheBarAndBand: every focusable kind paints the ask's
// bar in the first cell and the band across the row the cursor stands on, and
// a row the cursor is not on keeps the plain ground and no bar.
func TestFormFocusRowCarriesTheBarAndBand(t *testing.T) {
	t.Parallel()
	th := theme.DefaultTheme()
	band := vtGround(th.Palette.RailFocusBG)
	plain := vtGround(th.Palette.RailBG)
	fields := formFields()
	for i, f := range fields {
		if f.Kind == form.KindNote {
			continue
		}
		t.Run(f.Name, func(t *testing.T) {
			tu, _ := formTUI(t, fields)
			tu.form.focus = i
			screen, r := formDrawnAt(t, tu, 120, 40)
			row := formRowOf(t, tu, i)
			if f.Kind == form.KindChoice || f.Kind == form.KindMulti {
				// The cursor stands on an option, not on the label header.
				row = formOptionRowOf(t, tu, i, tu.form.sel[i])
				hy := r.Y + formRowOf(t, tu, i) - tu.form.top
				head := termCell(screen, r.X, hy)
				if head.Content == th.Glyphs.WorkspaceBar || head.BG != plain {
					t.Fatalf("the %s label row took the cursor's bar and band: %q on %v", f.Kind, head.Content, head.BG)
				}
				if head := termCell(screen, r.X+1, hy); head.FG != vtGround(th.Palette.RailHeader) || head.Style.Attrs&vt.Bold == 0 {
					t.Fatalf("the %s label row lost its header run: %v bold=%v", f.Kind, head.FG, head.Style.Attrs&vt.Bold != 0)
				}
			}
			y := r.Y + row - tu.form.top
			got := termCell(screen, r.X, y)
			if got.Content != th.Glyphs.WorkspaceBar || got.BG != band {
				t.Fatalf("the focused %s row = %q on %v, want the bar on the band", f.Kind, got.Content, got.BG)
			}
			if got := termCell(screen, r.X+r.W-1, y); got.BG != band {
				t.Fatalf("the focused %s row's band stops at %v, want it across the row", f.Kind, got.BG)
			}
			for j, other := range fields {
				if j == i || other.Kind == form.KindNote {
					continue
				}
				jy := r.Y + formRowOf(t, tu, j) - tu.form.top
				if jy < r.Y || jy >= r.Y+r.H {
					continue
				}
				if got := termCell(screen, r.X, jy); got.Content == th.Glyphs.WorkspaceBar || got.BG != plain {
					t.Fatalf("the %s row carries the focus mark while %s holds it: %q on %v", other.Kind, f.Kind, got.Content, got.BG)
				}
				break
			}
		})
	}
}

// TestFormToggleWearsTheAskBox: a toggle paints the ask's box, green when on
// and dim when off, and never the word after the label.
func TestFormToggleWearsTheAskBox(t *testing.T) {
	t.Parallel()
	th := theme.DefaultTheme()
	const toggle = 4
	tu, _ := formTUI(t, formFields())
	tu.form.focus = toggle
	screen, r := formDrawnAt(t, tu, 120, 40)
	row := formRowOf(t, tu, toggle)
	y := r.Y + row - tu.form.top
	text := boxScreenRow(screen, y, r.X, r.W)
	if !strings.Contains(text, "[x] Cache") {
		t.Fatalf("the on toggle does not paint the ask's box:\n%s", text)
	}
	if strings.Contains(text, " on") {
		t.Fatalf("the on toggle keeps a state word after the label:\n%s", text)
	}
	if got := termCell(screen, r.X+strings.Index(text, "Cache"), y); got.FG != vtGround(th.Palette.RailDiffAdd) {
		t.Fatalf("the on toggle label is %v, want the settled green", got.FG)
	}
	feed(tu, " ")
	screen, r = formDrawnAt(t, tu, 120, 40)
	row = formRowOf(t, tu, toggle)
	y = r.Y + row - tu.form.top
	text = boxScreenRow(screen, y, r.X, r.W)
	if !strings.Contains(text, "[ ] Cache") {
		t.Fatalf("the off toggle does not paint an empty box:\n%s", text)
	}
	if strings.Contains(text, " off") {
		t.Fatalf("the off toggle keeps a state word after the label:\n%s", text)
	}
	if got := termCell(screen, r.X+strings.Index(text, "Cache"), y); got.FG != vtGround(th.Palette.RailDim) {
		t.Fatalf("the off toggle label is %v, want the dim ground", got.FG)
	}
}

// TestFormPickGreenAndCursorBold: an option row paints the ask's number and
// box, the pick wears the settled green, and the cursor is bold in the text
// colour even when it has left the pick.
func TestFormPickGreenAndCursorBold(t *testing.T) {
	t.Parallel()
	th := theme.DefaultTheme()
	const choice = 2
	tu, _ := formTUI(t, formFields())
	tu.form.focus = choice
	tu.form.pick[choice] = 0
	tu.form.sel[choice] = 1
	screen, r := formDrawnAt(t, tu, 120, 40)
	check := func(option int) (text string, y int) {
		t.Helper()
		y = r.Y + formOptionRowOf(t, tu, choice, option) - tu.form.top
		return boxScreenRow(screen, y, r.X, r.W), y
	}
	text, y := check(0)
	if !strings.Contains(text, "[●] 1  solo") {
		t.Fatalf("the pick row lost the ask's mark and number:\n%s", text)
	}
	if got := termCell(screen, r.X+strings.Index(text, "solo"), y); got.FG != vtGround(th.Palette.RailDiffAdd) || got.Style.Attrs&vt.Bold != 0 {
		t.Fatalf("the pick is %v bold=%v, want the settled green without the cursor's weight", got.FG, got.Style.Attrs&vt.Bold != 0)
	}
	text, y = check(1)
	if !strings.Contains(text, "[ ] 2  team") {
		t.Fatalf("the cursor row lost the ask's empty box and number:\n%s", text)
	}
	got := termCell(screen, r.X+strings.Index(text, "team"), y)
	if got.FG != vtGround(th.Palette.RailText) || got.Style.Attrs&vt.Bold == 0 {
		t.Fatalf("the cursor row is %v bold=%v, want bold on the text colour", got.FG, got.Style.Attrs&vt.Bold != 0)
	}
	if got := termCell(screen, r.X, y); got.Content != th.Glyphs.WorkspaceBar || got.BG != vtGround(th.Palette.RailFocusBG) {
		t.Fatalf("the cursor option row is %q on %v, want the bar on the band", got.Content, got.BG)
	}
}

// TestFormDigitsPickAnOption: one to nine takes the option it names on a
// focused choice or multi, and a multi keeps the first number as a second pick.
func TestFormDigitsPickAnOption(t *testing.T) {
	t.Parallel()
	tu, _ := formTUI(t, formFields())
	const choice, multi, text = 2, 3, 0
	tu.form.focus = choice
	feed(tu, "2")
	if tu.form.sel[choice] != 1 || tu.form.pick[choice] != 1 {
		t.Fatalf("digit 2 left the choice on cursor %d pick %d, want the second option", tu.form.sel[choice], tu.form.pick[choice])
	}
	tu.form.focus = multi
	feed(tu, "1")
	feed(tu, "2")
	if !tu.form.multi[multi][0] || !tu.form.multi[multi][1] {
		t.Fatalf("the digits left the multi %v, want both options picked", tu.form.multi[multi])
	}
	// A digit flips its option, so the same digit again takes that pick away
	// and leaves the other pick standing. A set would keep both.
	feed(tu, "1")
	if tu.form.multi[multi][0] || !tu.form.multi[multi][1] {
		t.Fatalf("the second press of 1 left the multi %v, want the first pick gone and the second kept", tu.form.multi[multi])
	}
	// A text row keeps its digits: they are text there, not a pick.
	tu.form.focus = text
	feed(tu, "5")
	if got := tu.form.texts[text].String(); !strings.HasSuffix(got, "5") {
		t.Fatalf("the text row holds %q, want the typed digit", got)
	}
}

// TestFormNoteStaysPlain: a note row keeps its indent and its dim run and never
// carries the bar or the band, whichever field holds the focus.
func TestFormNoteStaysPlain(t *testing.T) {
	t.Parallel()
	th := theme.DefaultTheme()
	const note, toggle = 1, 4
	tu, _ := formTUI(t, formFields())
	tu.form.focus = toggle
	screen, r := formDrawnAt(t, tu, 120, 40)
	y := r.Y + formRowOf(t, tu, note) - tu.form.top
	if y < r.Y || y >= r.Y+r.H {
		t.Fatalf("the note row is off screen at %d", y)
	}
	text := boxScreenRow(screen, y, r.X, r.W)
	if !strings.HasPrefix(text, "   Applies to every workspace.") {
		t.Fatalf("the note row lost its indent:\n%s", text)
	}
	for x := r.X; x < r.X+r.W; x++ {
		if got := termCell(screen, x, y); got.BG != vtGround(th.Palette.RailBG) {
			t.Fatalf("the note row carries a band at column %d: %v", x-r.X, got.BG)
		}
	}
}
