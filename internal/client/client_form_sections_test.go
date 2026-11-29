package client

// The form float with sections: one tab per section, the strip's keys, focus and
// the scroll top per section, and an answer that stays one flat object.

import (
	"fmt"
	"strconv"
	"strings"
	"testing"

	"dm/internal/form"
	"dm/internal/testutil"
	"dm/internal/theme"
	"dm/internal/wire"
)

// formSectionFields is two sections of fields, the second one behind the first,
// so the strip has a tab to move to.
func formSectionFields() []wire.FormField {
	return []wire.FormField{
		{Name: "host", Kind: form.KindText, Label: "Host", Value: "dm", Section: "Server"},
		{Name: "port", Kind: form.KindNumber, Label: "Port", Value: float64(42),
			Min: formIntPtr(1), Max: formIntPtr(99), Section: "Server"},
		{Name: "cache", Kind: form.KindToggle, Label: "Cache", Section: "Server"},
		{Name: "name", Kind: form.KindText, Label: "Name", Value: "job", Section: "Job"},
		{Name: "mode", Kind: form.KindChoice, Label: "Mode",
			Options: []wire.FormOption{"solo", "team"}, Section: "Job"},
	}
}

// TestFormDrawsTheStripOnlyForTwoSections: two sections paint one strip row in
// declaration order with the active one marked; one section or none paints the
// screen it painted before and takes no row.
func TestFormDrawsTheStripOnlyForTwoSections(t *testing.T) {
	t.Parallel()
	tu, _ := formTUI(t, formSectionFields())
	v := tu.form
	if !v.hasStrip() || v.stripRows() != 1 {
		t.Fatalf("strip = %v rows %d, want one row", v.hasStrip(), v.stripRows())
	}
	text := formScreenText(t, tu)
	for _, want := range []string{"Server", "Job", "1 of 2"} {
		if !strings.Contains(text, want) {
			t.Fatalf("the strip does not draw %q:\n%s", want, text)
		}
	}

	// One section is no strip, and the height matches the same fields with no
	// section at all.
	one := formSectionFields()
	for i := range one {
		one[i].Section = "Main"
	}
	plain := formSectionFields()
	for i := range plain {
		plain[i].Section = ""
	}
	oneTU, _ := formTUI(t, one)
	plainTU, _ := formTUI(t, plain)
	if oneTU.form.hasStrip() {
		t.Fatal("a one-section form drew a strip")
	}
	if got, want := oneTU.form.float.Rect.H, plainTU.form.float.Rect.H; got != want {
		t.Fatalf("a one-section form is %d rows, want the sectionless %d", got, want)
	}
	if got, want := formScreenText(t, oneTU), formScreenText(t, plainTU); got != want {
		t.Fatalf("a one-section form paints a different screen:\n%s\nwant\n%s", got, want)
	}
}

// TestFormTabWalksTheStripAndWraps: tab moves forward, shift-tab back, and
// either one wraps at its end. The brackets stay text, so a text answer holds
// them.
func TestFormTabWalksTheStripAndWraps(t *testing.T) {
	t.Parallel()
	tu, _ := formTUI(t, formSectionFields())
	v := tu.form
	if v.sec != 0 || v.focus != 0 {
		t.Fatalf("form opens on section %d focus %d, want the first Server field", v.sec, v.focus)
	}
	feed(tu, "\t")
	if v.sec != 1 || v.focus != 3 {
		t.Fatalf("tab landed on section %d focus %d, want the first Job field", v.sec, v.focus)
	}
	feed(tu, "\t")
	if v.sec != 0 || v.focus != 0 {
		t.Fatalf("tab did not wrap: section %d focus %d", v.sec, v.focus)
	}
	feed(tu, "\x1b[Z")
	if v.sec != 1 || v.focus != 3 {
		t.Fatalf("shift-tab did not wrap back: section %d focus %d", v.sec, v.focus)
	}
}

// TestFormTabSwitchesSectionsAndJKWrapsRows: tab and shift-tab walk the strip,
// while j and k move the rows of the section on screen and wrap inside it.
func TestFormTabSwitchesSectionsAndJKWrapsRows(t *testing.T) {
	t.Parallel()
	// Every row is non-text, so j and k move them rather than type into them.
	tu, _ := formTUI(t, []wire.FormField{
		{Name: "one", Kind: form.KindNumber, Label: "One", Section: "First"},
		{Name: "two", Kind: form.KindNumber, Label: "Two", Section: "First"},
		{Name: "three", Kind: form.KindChoice, Label: "Three",
			Options: []wire.FormOption{"a", "b"}, Section: "Second"},
		{Name: "four", Kind: form.KindToggle, Label: "Four", Section: "Second"},
	})
	v := tu.form
	feed(tu, "\t")
	if v.sec != 1 || v.focus != 2 {
		t.Fatalf("tab landed on section %d focus %d, want the first Second field", v.sec, v.focus)
	}
	feed(tu, "\t")
	if v.sec != 0 || v.focus != 0 {
		t.Fatalf("tab landed on section %d focus %d, want the first First field", v.sec, v.focus)
	}
	feed(tu, "\x1b[Z")
	if v.sec != 1 || v.focus != 2 {
		t.Fatalf("shift-tab landed on section %d focus %d, want the first Second field", v.sec, v.focus)
	}
	// j and k wrap inside the Second section and never leave it.
	feed(tu, "j")
	if v.sec != 1 || v.focus != 3 {
		t.Fatalf("j landed on section %d focus %d, want the last Second field", v.sec, v.focus)
	}
	feed(tu, "j")
	if v.sec != 1 || v.focus != 2 {
		t.Fatalf("j wrapped to section %d focus %d, want the first Second field", v.sec, v.focus)
	}
	feed(tu, "k")
	if v.sec != 1 || v.focus != 3 {
		t.Fatalf("k wrapped to section %d focus %d, want the last Second field", v.sec, v.focus)
	}
}

// TestFormEnterMovesSectionThenSubmits: enter on the last field of a section
// moves to the next section, and enter on the last field of the last section
// submits. Both last rows take no pick, because a pickable row is picked instead.
func TestFormEnterMovesSectionThenSubmits(t *testing.T) {
	t.Parallel()
	tu, got := formTUI(t, []wire.FormField{
		{Name: "host", Kind: form.KindText, Label: "Host", Value: "dm", Section: "Server"},
		{Name: "port", Kind: form.KindNumber, Label: "Port", Value: float64(42),
			Min: formIntPtr(1), Max: formIntPtr(99), Section: "Server"},
		{Name: "name", Kind: form.KindText, Label: "Name", Value: "job", Section: "Job"},
		{Name: "workers", Kind: form.KindNumber, Label: "Workers", Value: float64(4),
			Section: "Job"},
	})
	v := tu.form
	feed(tu, "\x1b[B")
	if v.focus != 1 {
		t.Fatalf("focus = %d, want the last Server field 1", v.focus)
	}
	feed(tu, "\r")
	if v.sec != 1 || v.focus != 2 {
		t.Fatalf("enter landed on section %d focus %d, want the first Job field", v.sec, v.focus)
	}
	testutil.NoMsg(t, got)
	feed(tu, "\x1b[B")
	if v.focus != 3 {
		t.Fatalf("focus = %d, want the last Job field 3", v.focus)
	}
	feed(tu, "\r")
	m := nextBoxMsg(t, got)
	req := formAnswerReq(t, m)
	if req.Values["host"] != "dm" || req.Values["name"] != "job" {
		t.Fatalf("the answer lost a section's value: %+v", req.Values)
	}
}

// TestFormStripClickRefitsTheFloat: a click on a tab lands with the height of
// the section it opens, the way tab and shift-tab do, so no field row is cut and no
// blank row is left under a short one.
func TestFormStripClickRefitsTheFloat(t *testing.T) {
	t.Parallel()
	fields := []wire.FormField{
		{Name: "a", Kind: form.KindText, Label: "A", Section: "One"},
	}
	for i := range 6 {
		fields = append(fields, wire.FormField{
			Name: fmt.Sprintf("b%d", i), Kind: form.KindText, Label: "B", Section: "Two",
		})
	}
	tu, _ := formTUI(t, fields)
	tu.snap.Cols, tu.snap.Rows = 120, 40
	v := tu.form
	th := tu.theme()
	v.fit(tu.snap, th)
	short := v.float.Rect.H
	click := func(tab int) {
		t.Helper()
		_, spans := v.strip(th, v.float.Rect.W)
		at := -1
		for _, sp := range spans {
			if sp.tab == tab {
				at = sp.start
			}
		}
		if at < 0 {
			t.Fatalf("the strip does not paint tab %d", tab)
		}
		x := v.float.Rect.X + at
		y := v.float.Rect.Y
		feed(tu, fmt.Sprintf("\x1b[<0;%d;%dM", x+1, y+1))
	}
	click(1)
	if v.sec != 1 {
		t.Fatalf("the click landed on section %d, want the tall tab", v.sec)
	}
	if got := v.float.Rect.H; got <= short {
		t.Fatalf("the click left the box %d rows, want the tall section's more than %d", got, short)
	}
	if got, want := v.float.Rect.H, v.needHeight(th, v.float.Rect.W); got != want {
		t.Fatalf("the box is %d rows, want the drawn %d", got, want)
	}
	tall := v.float.Rect.H
	click(0)
	if v.sec != 0 {
		t.Fatalf("the click landed on section %d, want the short tab", v.sec)
	}
	if got := v.float.Rect.H; got >= tall || got != short {
		t.Fatalf("the click left the box %d rows, want the short section's %d (tall was %d)", got, short, tall)
	}
}

// TestFormRefusalMovesToTheFieldsSection: a refusal that names a field on
// another tab switches the strip to that tab as well as focusing the field.
func TestFormRefusalMovesToTheFieldsSection(t *testing.T) {
	t.Parallel()
	tu, got := formTUI(t, formSectionFields())
	v := tu.form
	v.texts[0].SetValue("")
	feed(tu, "\t")
	feed(tu, "\x1b[B")
	if v.sec != 1 || v.focus != 4 {
		t.Fatalf("focus = section %d field %d, want the last Job field", v.sec, v.focus)
	}
	// The last row is a choice, so it takes the pick; ctrl+s submits instead.
	feed(tu, "\x13")
	m := nextBoxMsg(t, got)
	tu.apply(wire.Msg{
		Type: "resp", Action: "form-answer", ID: m.ID, OK: false,
		Error: `form: bad_value: required field "host" is left out of the answer`,
	})
	if v.sec != 0 || v.focus != 0 {
		t.Fatalf("the refusal left section %d focus %d, want the Server field", v.sec, v.focus)
	}
	if !strings.Contains(v.note, "bad_value") {
		t.Fatalf("note = %q, want the daemon's message", v.note)
	}
}

// TestFormSectionFloatRefitsOnASnapshot: a resize reaches a daemon form with a
// strip and leaves the draft alone.
func TestFormSectionFloatRefitsOnASnapshot(t *testing.T) {
	t.Parallel()
	tu, _ := formTUI(t, formSectionFields())
	before := tu.form.float.Rect
	tu.form.texts[0].SetValue("moved")
	tu.snap.Cols, tu.snap.Rows = 60, 20
	tu.apply(wire.Msg{Type: "snapshot", Snap: tu.snap})
	after := tu.form.float.Rect
	if after == before {
		t.Fatalf("the form kept its rect %+v on a 60x20 screen", before)
	}
	if after.X+after.W > tu.snap.Cols || after.Y+after.H > tu.snap.Rows {
		t.Fatalf("the float %+v is not inside %dx%d", after, tu.snap.Cols, tu.snap.Rows)
	}
	if got := tu.form.texts[0].String(); got != "moved" {
		t.Fatalf("the draft moved to %q after a snapshot", got)
	}
}

// TestFormStripClickLandsOnTheSection: a click on a tab paints that section.
func TestFormStripClickLandsOnTheSection(t *testing.T) {
	t.Parallel()
	tu, _ := formTUI(t, formSectionFields())
	v := tu.form
	_, spans := v.strip(tu.theme(), v.float.Rect.W)
	if len(spans) != 2 {
		t.Fatalf("the strip spans %d tabs, want two", len(spans))
	}
	x := v.float.Rect.X + spans[1].start
	y := v.float.Rect.Y
	feed(tu, "\x1b[<0;"+strconv.Itoa(x+1)+";"+strconv.Itoa(y+1)+"M")
	if v.sec != 1 {
		t.Fatalf("the strip click landed on section %d, want Job", v.sec)
	}
}

// TestFormSectionRowsCarryTheBarAndBand: a form with a strip paints the bar and
// the band on the focused row under the strip, keeps the other rows of the
// section plain, and does the same after tab moves to the next section.
func TestFormSectionRowsCarryTheBarAndBand(t *testing.T) {
	t.Parallel()
	th := theme.DefaultTheme()
	band := vtGround(th.Palette.RailFocusBG)
	plain := vtGround(th.Palette.RailBG)
	tu, _ := formTUI(t, formSectionFields())
	v := tu.form
	v.focus = 0
	screen, r := formDrawnAt(t, tu, 120, 40)
	if v.stripRows() != 1 {
		t.Fatalf("the sectioned form paints %d strip rows, want one", v.stripRows())
	}
	rowY := func(field int) int {
		return r.Y + v.stripRows() + formRowOf(t, tu, field) - v.top
	}
	y := rowY(0)
	if got := termCell(screen, r.X, y); got.Content != th.Glyphs.WorkspaceBar || got.BG != band {
		t.Fatalf("the focused Server row = %q on %v, want the bar on the band", got.Content, got.BG)
	}
	if got := termCell(screen, r.X+r.W-1, y); got.BG != band {
		t.Fatalf("the sectioned band stops at %v, want it across the row", got.BG)
	}
	if got := termCell(screen, r.X, rowY(1)); got.Content == th.Glyphs.WorkspaceBar || got.BG != plain {
		t.Fatalf("the Server row off the cursor = %q on %v, want a plain row", got.Content, got.BG)
	}
	feed(tu, "\t")
	if v.sec != 1 || v.focus != 3 {
		t.Fatalf("tab landed on section %d focus %d, want the Job text field", v.sec, v.focus)
	}
	screen, r = formDrawnAt(t, tu, 120, 40)
	y = rowY(3)
	if got := termCell(screen, r.X, y); got.Content != th.Glyphs.WorkspaceBar || got.BG != band {
		t.Fatalf("the focused Job row = %q on %v, want the bar on the band", got.Content, got.BG)
	}
}
