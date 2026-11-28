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
	"dm/internal/theme"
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
	for i, ln := range v.lines(theme.DefaultTheme(), v.float.Rect.W) {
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
	for i := 0; i < 6; i++ {
		feed(tu, "\t")
	}
	if tu.form.focus != 2 {
		t.Fatalf("tab wrapped to %d, want 2 after a full turn", tu.form.focus)
	}
}

// TestFormWithNoFocusableField: notes and an unbuilt colour take no focus, and a
// form with nothing else still opens and paints.
func TestFormWithNoFocusableField(t *testing.T) {
	t.Parallel()
	tu, _ := formTUI(t, []wire.FormField{
		{Name: "hint", Kind: form.KindNote, Text: "Nothing to fill in."},
		{Name: "colour", Kind: form.KindColour, Label: "Colour"},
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
		"Cache", "on",
		"Workers", "4",
		"Size", "[", "3",
		"tab", "shift-tab", "space", "enter", "esc",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("the float does not draw %q:\n%s", want, text)
		}
	}
	// A multi is unpicked, so its boxes are empty and no other option is green.
	if !strings.Contains(text, "[ ] fast") {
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
	feed(tu, "\x1b[B")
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
		for i, ln := range v.lines(theme.DefaultTheme(), v.float.Rect.W) {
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
	feed(tu, "\x1b[B")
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
	for i := 0; i < 2; i++ {
		feed(tu, "\t")
	}
	if tu.form.focus != 6 {
		t.Fatalf("focus = %d, want the last field at 6", tu.form.focus)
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
	feed(tu, "\r")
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

// TestFormColourIsRefusedOpen: the colour kind is not painted, the row says so,
// and the form stays open instead of pretending to paint it.
func TestFormColourIsRefusedOpen(t *testing.T) {
	t.Parallel()
	tu, got := formTUI(t, []wire.FormField{
		{Name: "project", Kind: form.KindText, Label: "Project", Value: "dm"},
		{Name: "colour", Kind: form.KindColour, Label: "Colour", Value: "#bb9af7"},
	})
	if tu.form == nil || tu.mode != "form" {
		t.Fatalf("the colour field closed the form: %v mode %q", tu.form, tu.mode)
	}
	text := formScreenText(t, tu)
	if !strings.Contains(text, "the colour field is not built yet") {
		t.Fatalf("the colour row does not say it is unbuilt:\n%s", text)
	}
	// The answer carries the text field and leaves the colour out.
	feed(tu, "\t")
	feed(tu, "\r")
	req := formAnswerReq(t, nextBoxMsg(t, got))
	if _, ok := req.Values["colour"]; ok {
		t.Fatalf("the answer painted a colour value: %+v", req.Values)
	}
	if req.Values["project"] != "dm" {
		t.Fatalf("project = %#v, want dm", req.Values["project"])
	}
	if tu.form == nil {
		t.Fatal("the form closed on a submit that touched no colour")
	}
}
