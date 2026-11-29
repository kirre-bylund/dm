package client

// The form float: a listed form drawn as one stacked screen over the desk. The
// store is the daemon's (internal/form) and the list rides every snapshot, so
// the client paints what session state already carries and writes nothing back
// but the reader's answer.
//
// This is a sibling of the ask float and not a fork of it. A form is one screen:
// one box, a title naming the form and what asked, one block per field in
// declaration order and the keys as rows at the bottom. One key table serves
// every form. Up and down, and j and k outside a text row, move the rows of the
// active section. Tab and shift-tab move the sections, or the rows when the form
// has none. Left and right, and h and l outside a text row, move the row's
// value. Space picks, ctrl+s saves from any row, ctrl+f opens search from any
// row and slash opens it where the focused row does not type, and esc cancels.
// The ask renderer keeps its tabs, previews and per-question answers because a
// form has none of those things.
//
// The float opens by itself on the focused pane's open form and closes when the
// form is answered or gone. A pane that is not focused gets nothing: the rail
// names the forms the session lists, and the desk never paints a form over a
// window the reader is not in.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"dm/internal/boxview"
	"dm/internal/cells"
	"dm/internal/form"
	"dm/internal/hintbar"
	"dm/internal/layout"
	"dm/internal/panel"
	"dm/internal/segment"
	"dm/internal/theme"
	"dm/internal/ui"
	"dm/internal/wire"
)

// formFloatID is the float's id in the client's float stack. One form is up at
// a time, the way one ask is.
const formFloatID = "form"

const (
	// formCols is the widest the box stands. A form is prose, a list of labels
	// and one row of text, so it needs less room than the ask's detail column
	// and no split.
	formCols = 76
	// formMinRows is the shortest interior: at least one field row, the rule
	// and the keys.
	formMinRows = 3
)

// formEscapeSeqs are the escape sequences the float reads. A read that prefixes
// one of them waits for the rest instead of being taken for a key.
var formEscapeSeqs = []string{
	"\x1b[A", "\x1b[B", "\x1b[C", "\x1b[D", "\x1b[Z",
	"\x1b[3~", "\x1b[H", "\x1b[F", "\x1b[1~", "\x1b[4~",
}

// formView is the open form float: the listed form it shows, the draft for each
// field and the float that draws them.
type formView struct {
	id   string
	pane string
	form wire.Form

	// focus is the focused field's index in form.Fields, -1 when the form has
	// no focusable field. texts carries the draft of a text field, on the toggle
	// state, pick the chosen option of a choice (-1 while none is picked), multi
	// the picks of a multi, sel the option cursor of a choice or multi, nums the
	// value of a number or range and colours the value of a colour. colourNote
	// carries the row a colour field wears when its declared default was refused.
	focus      int
	texts      []ui.Input
	on         []bool
	pick       []int
	multi      [][]bool
	sel        []int
	nums       []int
	colours    []ui.Colour
	colourNote []string

	// secNames is one name per section in declaration order, one empty name
	// when the form draws no strip. fieldSec is the section of every field and
	// sec the one on screen. secFocus and secTop carry the focus and the scroll
	// top each section had, so leaving one and coming back keeps its place.
	secNames []string
	fieldSec []int
	sec      int
	secFocus []int
	secTop   []int

	// top is the first content row on screen, note the status row: an answer in
	// flight or a refusal's message. pending is true once an answer is on the
	// wire and no snapshot has settled the form yet.
	top     int
	note    string
	pending bool
	// readOnly marks a client that may read the session and not answer the
	// forms in it: the float offers no submit and no cancel.
	readOnly bool
	// local marks a form the client built for itself, such as the settings
	// surface. A snapshot never closes it and its submit never leaves the
	// client: onSubmit answers it in place.
	local bool
	// noSubmit marks a local form that has nothing to save, so it offers the
	// keys that move it and no submit.
	noSubmit bool
	// opened is the answer a local form started with. A submit writes only the
	// fields the reader moved, so a value another client saved behind the form
	// is never reverted by a keypress that changed nothing. It is nil for a
	// daemon form.
	opened form.Values
	// onSubmit answers a local form. The daemon never sees the draft.
	onSubmit func()
	// search is the open search row, nil when the reader is not searching. It
	// remembers the focus it started from, so esc puts it back.
	search *formSearch
	// float draws the view.
	float *panel.FloatingPane
}

// formSearch is one search row: the query, the focusable fields it matches in
// declaration order, the match on screen and the focus the search started from.
// A match carries a field index; at is its place in matches, -1 when the query
// matches nothing.
type formSearch struct {
	input       ui.Input
	matches     []int
	at          int
	originFocus int
	originSec   int
	originTop   int
}

// formOnPane returns the form the snapshot lists on pane, nil when the pane has
// none. The list is oldest first, so a pane with two forms shows the first.
func formOnPane(snap *wire.Snapshot, pane string) *wire.Form {
	if snap == nil || pane == "" {
		return nil
	}
	for i := range snap.Form {
		if snap.Form[i].Pane == pane {
			return &snap.Form[i]
		}
	}
	return nil
}

// syncForm opens the float on the focused pane's form, refreshes the one it
// shows, and closes it when the form is answered, gone or no longer focused. It
// defers while another overlay owns the keyboard, so a form never yanks the desk
// out from under the reader.
func (t *tui) syncForm() {
	if t.snap == nil {
		return
	}
	if t.form != nil && t.form.local {
		// A form the client built itself answers to the reader alone, so a
		// snapshot never closes it. A daemon form that lands on the focused
		// pane waits until the float closes. The snapshot does resize it: a
		// terminal that shrank would otherwise leave the box painting past the
		// screen until the next keypress. The draft is untouched, so the
		// reader's picks survive.
		if f := formOnPane(t.snap, t.snap.Focus); f != nil && onScreen(t.snap, f.Pane) {
			t.formDeferred = true
		}
		t.form.fit(t.snap, t.theme())
		t.dirty = true
		return
	}
	f := formOnPane(t.snap, t.snap.Focus)
	if f != nil && !onScreen(t.snap, f.Pane) {
		f = nil
	}
	if t.form == nil {
		if f == nil || f.ID == t.formClosed {
			t.formDeferred = false
			return
		}
		if t.overlayBusy() {
			t.formDeferred = true
			return
		}
		t.formDeferred = false
		t.openFormFloat(f)
		return
	}
	if f == nil || f.ID != t.form.id || f.Answer != nil {
		// Gone, replaced, or answered behind the float's back. An answered form
		// stays listed until its owner closes it, so its id is remembered and
		// the float cannot reopen on the next snapshot.
		if f != nil && f.ID == t.form.id && f.Answer != nil {
			t.formClosed = f.ID
		}
		t.closeFormFloat()
		return
	}
	if t.form.pending {
		// The answer is on the wire and the form is still listed: the daemon has
		// not settled it yet. Leave the float, the status row and the draft as
		// they are until the snapshot says otherwise.
		return
	}
	t.form.form = *f
	t.form.fit(t.snap, t.theme())
	t.dirty = true
}

// openFormFloat puts the float on the desk and gives it the keyboard.
func (t *tui) openFormFloat(f *wire.Form) {
	v := &formView{id: f.ID, pane: f.Pane, form: *f, readOnly: t.readOnly}
	v.reset(t.theme())
	v.float = &panel.FloatingPane{ID: formFloatID, Active: true}
	v.float.Paint = func(b *bytes.Buffer, r layout.Rect) { v.paint(b, r, t.theme()) }
	t.form = v
	t.AddFloatingPane(v.float)
	t.mode = "form"
	t.armed = false
	t.inbuf = nil
	t.pending = false
	v.fit(t.snap, t.theme())
	t.dirty = true
}

// closeFormFloat takes the float down and gives the keyboard back to the panes.
func (t *tui) closeFormFloat() {
	t.RemoveFloatingPane(formFloatID)
	t.form = nil
	t.formDeferred = false
	t.mode = ""
	// The close key stays in the buffer while the pending timer waits. Drop the
	// whole buffer, so a later keypress cannot forward a stray escape to a pane.
	t.inbuf = nil
	t.pending = false
	t.dirty = true
}

// reset sizes the per-field draft to the form's fields and fills each one from
// the declared value, so a form opened with defaults shows them and a fresh form
// never inherits another form's draft. A colour default that is not #rrggbb is
// refused here, as a note on the field, and the field starts from the first
// theme accent: one bad default never fails the whole form.
func (v *formView) reset(th theme.Theme) {
	v.buildSections()
	n := len(v.form.Fields)
	v.texts = make([]ui.Input, n)
	v.on = make([]bool, n)
	v.pick = make([]int, n)
	v.multi = make([][]bool, n)
	v.sel = make([]int, n)
	v.nums = make([]int, n)
	v.colours = make([]ui.Colour, n)
	v.colourNote = make([]string, n)
	for i := range v.form.Fields {
		v.pick[i] = -1
		f := v.form.Fields[i]
		switch f.Kind {
		case form.KindText:
			if s, ok := f.Value.(string); ok {
				v.texts[i].SetValue(s)
			}
		case form.KindToggle:
			if b, ok := f.Value.(bool); ok {
				v.on[i] = b
			}
		case form.KindChoice:
			if s, ok := f.Value.(string); ok {
				for j, o := range f.Options {
					if string(o) == s {
						v.pick[i] = j
						v.sel[i] = j
					}
				}
			}
		case form.KindMulti:
			v.multi[i] = make([]bool, len(f.Options))
			for _, s := range formStrings(f.Value) {
				for j, o := range f.Options {
					if string(o) == s {
						v.multi[i][j] = true
						v.sel[i] = j
					}
				}
			}
		case form.KindNumber, form.KindRange:
			v.nums[i] = formClampInt(formFieldInt(f), f)
		case form.KindColour:
			v.colours[i], v.colourNote[i] = formColour(f, th)
		}
	}
	v.sec = 0
	v.secFocus = make([]int, len(v.secNames))
	for i := range v.secFocus {
		v.secFocus[i] = -1
	}
	v.secTop = make([]int, len(v.secNames))
	// The opening focus belongs to the section on screen. A section that
	// holds only prose carries none, and its keys are the strip's.
	v.focus = v.firstFocusableIn(v.sec)
	v.top = 0
	v.note = ""
	v.pending = false
	v.secFocus[v.sec] = v.focus
}

// formColour is one colour field's starting value: the declared #rrggbb, or the
// first theme accent when the field declares none. A declared value that is not
// #rrggbb is refused as the note the field wears, and the accent stands in for
// it, so a caller's typo costs one row and not the whole form.
func formColour(f wire.FormField, th theme.Theme) (ui.Colour, string) {
	accent, _ := ui.NewColour(th.Accents[0].Hex())
	s, ok := f.Value.(string)
	if !ok || strings.TrimSpace(s) == "" {
		return accent, ""
	}
	c, err := ui.NewColour(s)
	if err != nil {
		return accent, fmt.Sprintf("%s is not #rrggbb, starting from the theme accent", s)
	}
	return c, ""
}

// formStrings reads a multi field's declared value, which arrives as []string
// from a hand-built snapshot and as []any from the wire.
func formStrings(v any) []string {
	switch ss := v.(type) {
	case []string:
		return ss
	case []any:
		out := make([]string, 0, len(ss))
		for _, e := range ss {
			if s, ok := e.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

// formFieldInt is a number or range field's declared value. encoding/json
// decodes every number into float64, so the two shapes are both read.
func formFieldInt(f wire.FormField) int {
	switch n := f.Value.(type) {
	case int:
		return n
	case int64:
		return int(n)
	case float64:
		return int(n)
	}
	if f.Kind == form.KindRange && f.Min != nil {
		return *f.Min
	}
	if f.Min != nil && *f.Min > 0 {
		return *f.Min
	}
	return 0
}

// formClampInt holds a value inside the field's declared bounds.
func formClampInt(n int, f wire.FormField) int {
	if f.Min != nil && n < *f.Min {
		n = *f.Min
	}
	if f.Max != nil && n > *f.Max {
		n = *f.Max
	}
	return n
}

// buildSections names the tabs in declaration order and maps every field to its
// section. A form that names no section gets one empty name, so the rest of the
// float walks and submits the way it always did and the painter draws no strip.
// A hand-built snapshot that breaks the contiguity rule groups a repeated name
// under its first tab; the store refuses such a form before it is listed.
func (v *formView) buildSections() {
	v.secNames = nil
	v.fieldSec = make([]int, len(v.form.Fields))
	for i, f := range v.form.Fields {
		name := strings.TrimSpace(f.Section)
		if name == "" {
			if len(v.secNames) == 0 {
				v.secNames = []string{""}
			}
			v.fieldSec[i] = 0
			continue
		}
		at := -1
		for j, n := range v.secNames {
			if n == name {
				at = j
				break
			}
		}
		if at < 0 {
			v.secNames = append(v.secNames, name)
			at = len(v.secNames) - 1
		}
		v.fieldSec[i] = at
	}
	if len(v.secNames) == 0 {
		v.secNames = []string{""}
	}
}

// hasStrip reports whether the form draws a tab strip. One section or none
// paints no strip and takes no row.
func (v *formView) hasStrip() bool { return len(v.secNames) > 1 }

// stripRows is how many interior rows the strip takes above the fields.
func (v *formView) stripRows() int {
	if v.hasStrip() {
		return 1
	}
	return 0
}

// strip is the painted tab strip and the cell span of every tab.
func (v *formView) strip(th theme.Theme, width int) ([]segment.Seg, []stripSpan) {
	tabs := make([]stripTab, len(v.secNames))
	for i, name := range v.secNames {
		tabs[i] = stripTab{label: name, active: i == v.sec}
	}
	return stripRow(th, width, tabs, stripOpts{count: stripCount(v.sec, len(tabs))})
}

// sectionBounds is the half-open field range of one section.
func (v *formView) sectionBounds(s int) (int, int) {
	start := -1
	for i := range v.form.Fields {
		if v.fieldSec[i] == s {
			if start < 0 {
				start = i
			}
			continue
		}
		if start >= 0 {
			return start, i
		}
	}
	if start < 0 {
		return 0, 0
	}
	return start, len(v.form.Fields)
}

// firstFocusableIn is the first field tab lands on inside one section, -1 when
// the section has none.
func (v *formView) firstFocusableIn(s int) int {
	start, end := v.sectionBounds(s)
	for i := start; i < end; i++ {
		if v.focusable(i) {
			return i
		}
	}
	return -1
}

// lastFocusableIn is the field enter moves on from inside one section, -1 when
// the section has none.
func (v *formView) lastFocusableIn(s int) int {
	start, end := v.sectionBounds(s)
	for i := end - 1; i >= start; i-- {
		if v.focusable(i) {
			return i
		}
	}
	return -1
}

// goSection puts one section on screen and restores its focus and scroll top.
// A section with no focusable field carries no focus, so the reader sees its
// prose and moves on with the strip.
func (v *formView) goSection(s int) {
	if s < 0 || s >= len(v.secNames) || s == v.sec {
		return
	}
	v.secFocus[v.sec] = v.focus
	v.secTop[v.sec] = v.top
	v.sec = s
	v.focus = v.secFocus[s]
	if v.focus < 0 {
		v.focus = v.firstFocusableIn(s)
	}
	v.top = v.secTop[s]
	v.secFocus[s] = v.focus
}

// switchSection moves d sections and wraps, so tab and shift-tab walk the strip.
func (v *formView) switchSection(d int) {
	n := len(v.secNames)
	if n < 2 {
		return
	}
	v.goSection(((v.sec+d)%n + n) % n)
}

// stepSection moves to the next or previous section on a form that draws a
// strip, and to the next or previous row on a form that does not. One key, one
// meaning: tab is the section key, and a form with no section keeps the row
// meaning it always had.
func (v *formView) stepSection(d int) {
	if v.hasStrip() {
		v.switchSection(d)
		return
	}
	v.stepFocus(d)
}

// nextSectionWithFocus is the next section enter may land on: the next one that
// has a field to fill, -1 when none is left.
func (v *formView) nextSectionWithFocus(s int) int {
	for i := s + 1; i < len(v.secNames); i++ {
		if v.firstFocusableIn(i) >= 0 {
			return i
		}
	}
	return -1
}

// sectionWithFocus is the section tab lands on from s: the next one in the
// direction d that has a field, wrapping the strip, -1 when the form holds no
// field at all. It is how tab leaves a section that carries only prose.
func (v *formView) sectionWithFocus(s, d int) int {
	n := len(v.secNames)
	if n < 2 || d == 0 {
		return -1
	}
	for i := 1; i < n; i++ {
		j := ((s+d*i)%n + n) % n
		if v.firstFocusableIn(j) >= 0 {
			return j
		}
	}
	return -1
}

// focusAt puts the focus on one field and takes its section on screen, so a
// refusal lands on the tab that carries the field.
func (v *formView) focusAt(i int) {
	if i < 0 || i >= len(v.form.Fields) {
		return
	}
	v.goSection(v.fieldSec[i])
	v.focus = i
	v.secFocus[v.sec] = i
}

// focusable reports whether a field takes the focus. A note is prose, so it does
// not.
func (v *formView) focusable(i int) bool {
	if i < 0 || i >= len(v.form.Fields) {
		return false
	}
	switch v.form.Fields[i].Kind {
	case form.KindText, form.KindNumber, form.KindRange,
		form.KindToggle, form.KindChoice, form.KindMulti, form.KindColour:
		return true
	}
	return false
}

// lastFocusable is the field enter submits from, -1 when the form has none.
func (v *formView) lastFocusable() int {
	for i := len(v.form.Fields) - 1; i >= 0; i-- {
		if v.focusable(i) {
			return i
		}
	}
	return -1
}

// stepFocus moves the focus d focusable rows inside the section on screen,
// wrapping the way the section does. The notes between two rows are stepped
// over, because they take no focus. A section with no row to fill takes no
// keystroke of its own, so the move carries the reader to the next section that
// has one, wrapping the strip.
func (v *formView) stepFocus(d int) {
	if len(v.form.Fields) == 0 {
		return
	}
	start, end := v.sectionBounds(v.sec)
	if v.focus < 0 || v.focus < start || v.focus >= end {
		if s := v.sectionWithFocus(v.sec, d); s >= 0 {
			v.goSection(s)
		}
		return
	}
	n := end - start
	if n <= 0 {
		return
	}
	for i := 1; i < n; i++ {
		j := start + (((v.focus-start)+d*i)%n+n)%n
		if v.focusable(j) {
			v.focus = j
			v.secFocus[v.sec] = j
			v.note = ""
			return
		}
	}
}

// adjust moves the focused row's value one step: the caret of a text row, the
// step of a number or a range, the option cursor of a choice or a multi, and the
// hue of a colour. A toggle takes no adjust: space or enter turns it.
func (v *formView) adjust(d int) {
	if !v.focusable(v.focus) {
		return
	}
	f := v.form.Fields[v.focus]
	switch f.Kind {
	case form.KindText:
		switch {
		case d < 0:
			v.texts[v.focus].Left()
		case d > 0:
			v.texts[v.focus].Right()
		}
	case form.KindNumber, form.KindRange:
		switch {
		case d < 0:
			v.stepNumber(f, v.focus, -1)
		case d > 0:
			v.stepNumber(f, v.focus, 1)
		}
	case form.KindChoice, form.KindMulti:
		n := len(f.Options)
		if n == 0 {
			return
		}
		j := v.sel[v.focus] + d
		if j < 0 {
			j = 0
		}
		if j >= n {
			j = n - 1
		}
		v.sel[v.focus] = j
	case form.KindColour:
		switch {
		case d < 0:
			v.colours[v.focus].Left()
		case d > 0:
			v.colours[v.focus].Right()
		}
	}
}

// colourLight moves a colour row's lightness, the second axis of a two-axis
// picker. j and k take it, because the arrows leave the row.
func (v *formView) colourLight(d int) {
	if !v.focusable(v.focus) || v.form.Fields[v.focus].Kind != form.KindColour {
		return
	}
	switch {
	case d < 0:
		v.colours[v.focus].Up()
	case d > 0:
		v.colours[v.focus].Down()
	}
}

// stepNumber moves a number or range value by the field's step, one step at a
// time, and stops on its bounds.
func (v *formView) stepNumber(f wire.FormField, i, dir int) {
	step := 1
	if f.Step != nil && *f.Step > 0 {
		step = *f.Step
	}
	v.nums[i] = formClampInt(v.nums[i]+dir*step, f)
}

// pickRow takes the pick inside the focused field: it flips a toggle, sets the
// choice to the option under the cursor, or flips that option of a multi.
func (v *formView) pickRow() {
	if !v.focusable(v.focus) {
		return
	}
	i := v.focus
	f := v.form.Fields[i]
	switch f.Kind {
	case form.KindToggle:
		v.on[i] = !v.on[i]
		return
	case form.KindChoice, form.KindMulti:
		if len(f.Options) == 0 {
			return
		}
		j := v.sel[i]
		if j < 0 || j >= len(f.Options) {
			j = 0
			v.sel[i] = 0
		}
		if f.Kind == form.KindChoice {
			v.pick[i] = j
			return
		}
		v.multi[i][j] = !v.multi[i][j]
	}
}

// pickDigit takes the option the digit names on the focused choice or multi.
// The choice sets its one pick; the multi flips that option alone, so a second
// digit adds a pick instead of replacing the first.
func (v *formView) pickDigit(n int) {
	if !v.focusable(v.focus) {
		return
	}
	i := v.focus
	f := v.form.Fields[i]
	if n < 0 || n >= len(f.Options) {
		return
	}
	v.sel[i] = n
	if f.Kind == form.KindChoice {
		v.pick[i] = n
		return
	}
	v.multi[i][n] = !v.multi[i][n]
}

// typeRune appends a printable key to a text field. Only text takes typing: a
// number and a range are moved with the arrows, so no draft can fail to parse
// under the reader.
func (v *formView) typeRune(r rune) {
	if !v.focusable(v.focus) {
		return
	}
	if v.form.Fields[v.focus].Kind != form.KindText {
		return
	}
	v.texts[v.focus].InsertRune(r)
}

// deleteRune removes the rune at the caret of a text field.
func (v *formView) deleteRune() {
	if v.focusable(v.focus) && v.form.Fields[v.focus].Kind == form.KindText {
		v.texts[v.focus].Delete()
	}
}

// backspaceRune removes the rune before the caret of a text field.
func (v *formView) backspaceRune() {
	if v.focusable(v.focus) && v.form.Fields[v.focus].Kind == form.KindText {
		v.texts[v.focus].Backspace()
	}
}

// openSearch puts the search row up and remembers the focus it started from, so
// esc can put it back. The row opens on an empty query and the focus stays where
// it was, because a search the reader has not narrowed yet has not moved them.
func (v *formView) openSearch() {
	if v.search != nil {
		return
	}
	v.search = &formSearch{
		originFocus: v.focus, originSec: v.sec, originTop: v.top, at: -1,
	}
	v.refreshSearch()
}

// refreshSearch narrows the focusable rows by label, case insensitive, and jumps
// to the first match. An empty query has no match to jump to, so the focus stays
// put until the first rune; a query that matches nothing leaves it there too,
// and the row says so.
func (v *formView) refreshSearch() {
	s := v.search
	if s == nil {
		return
	}
	q := strings.ToLower(s.input.String())
	s.matches = s.matches[:0]
	if q == "" {
		s.at = -1
		return
	}
	for i, f := range v.form.Fields {
		if !v.focusable(i) {
			continue
		}
		if !strings.Contains(strings.ToLower(formLabel(f)), q) {
			continue
		}
		s.matches = append(s.matches, i)
	}
	if len(s.matches) == 0 {
		s.at = -1
		return
	}
	s.at = 0
	v.jumpSearch()
}

// jumpSearch puts the focus on the match on screen and takes its section with
// it, so the view follows the match across sections.
func (v *formView) jumpSearch() {
	s := v.search
	if s == nil || s.at < 0 || s.at >= len(s.matches) {
		return
	}
	v.focusAt(s.matches[s.at])
}

// stepSearch moves among the matches and wraps.
func (v *formView) stepSearch(d int) {
	s := v.search
	if s == nil || len(s.matches) == 0 {
		return
	}
	n := len(s.matches)
	s.at = ((s.at+d)%n + n) % n
	v.jumpSearch()
}

// acceptSearch keeps the jump and closes the row. An empty result keeps the
// focus where it was, because the search never moved it.
func (v *formView) acceptSearch() {
	if v.search == nil {
		return
	}
	v.search = nil
}

// cancelSearch closes the row and restores the focus, the section and the scroll
// top the search started from.
func (v *formView) cancelSearch() {
	s := v.search
	if s == nil {
		return
	}
	v.search = nil
	v.goSection(s.originSec)
	v.focus = s.originFocus
	if v.focus >= 0 && v.focus < len(v.form.Fields) {
		v.secFocus[v.sec] = v.focus
	}
	v.top = s.originTop
}

// values is the answer the reader has given: one entry per field that carries
// one. A note carries none, so it is never sent; a blank optional text and an
// empty optional multi are left out, and a required one the reader left blank is
// left out too so the daemon names it in its refusal. A colour always carries
// #rrggbb, because the field has no empty state.
func (v *formView) values() form.Values {
	vals := form.Values{}
	for i, f := range v.form.Fields {
		switch f.Kind {
		case form.KindText:
			if s := v.texts[i].String(); strings.TrimSpace(s) != "" {
				vals[f.Name] = s
			}
		case form.KindNumber, form.KindRange:
			vals[f.Name] = v.nums[i]
		case form.KindToggle:
			vals[f.Name] = v.on[i]
		case form.KindChoice:
			if j := v.pick[i]; j >= 0 && j < len(f.Options) {
				vals[f.Name] = string(f.Options[j])
			}
		case form.KindMulti:
			picks := make([]string, 0, len(f.Options))
			for j, on := range v.multi[i] {
				if on && j < len(f.Options) {
					picks = append(picks, string(f.Options[j]))
				}
			}
			if len(picks) > 0 {
				vals[f.Name] = picks
			}
		case form.KindColour:
			vals[f.Name] = v.colours[i].Hex()
		}
	}
	return vals
}

// focusFieldNamed moves the focus to the first focusable field the daemon's
// message names between quotes. A refusal that names no field leaves the focus
// where the reader left it.
func (v *formView) focusFieldNamed(msg string) {
	for i, f := range v.form.Fields {
		if v.focusable(i) && strings.Contains(msg, `"`+f.Name+`"`) {
			v.focusAt(i)
			return
		}
	}
}

// formSubmit sends the values and waits for the daemon's verdict. A refused
// answer keeps the float open with the daemon's message on it; the daemon pushes
// a snapshot on success and the next sync closes the float.
func (t *tui) formSubmit() {
	v := t.form
	if v == nil || v.pending {
		return
	}
	if v.local {
		if v.noSubmit || v.onSubmit == nil {
			return
		}
		// A local submit answers in place, but it still marks itself in flight:
		// a second save key never runs it twice. A refusal clears the mark.
		v.pending = true
		v.onSubmit()
		return
	}
	if v.readOnly {
		return
	}
	t.sendFormAnswer(form.AnswerReq{Values: v.values()})
}

// formCancel answers the form with cancel.
func (t *tui) formCancel() {
	if t.form == nil || t.form.pending {
		return
	}
	if t.form.local {
		// A local form writes nothing on cancel: esc just takes it down.
		t.closeSettings()
		return
	}
	if t.form.readOnly {
		return
	}
	t.sendFormAnswer(form.AnswerReq{Cancel: true})
}

// sendFormAnswer puts one answer on the wire and marks the float as waiting. A
// session with no connection keeps the float and says so.
func (t *tui) sendFormAnswer(req form.AnswerReq) {
	v := t.form
	if v == nil {
		return
	}
	body, err := json.Marshal(req)
	if err != nil {
		v.note = err.Error()
		t.dirty = true
		return
	}
	v.pending = true
	v.note = "sending"
	t.dirty = true
	if t.conn == nil {
		v.pending = false
		v.note = "not connected"
		return
	}
	t.formAnswerID++
	_ = t.conn.Send(wire.Msg{
		Type: "req", Action: "form-answer", Target: v.id,
		ID: t.formAnswerID, Res: body,
	})
}

// takeFormAnswer reads the answer's reply. A refusal keeps the float open, shows
// the daemon's message and moves the focus to the field the message names; a
// success leaves the closing to the snapshot the daemon pushes.
func (t *tui) takeFormAnswer(m wire.Msg) {
	v := t.form
	if v == nil || m.ID != t.formAnswerID {
		return
	}
	if m.OK {
		return
	}
	// The form is settled or gone: there is nothing left to answer, so the float
	// leaves instead of showing a message the reader cannot clear.
	if strings.Contains(m.Error, form.CodeExists) || strings.Contains(m.Error, form.CodeNotFound) {
		t.formClosed = v.id
		t.closeFormFloat()
		return
	}
	v.pending = false
	v.note = m.Error
	v.focusFieldNamed(m.Error)
	if t.snap != nil {
		v.fit(t.snap, t.theme())
	}
	t.dirty = true
}

// formKey consumes one read while the form float is up. Every key belongs to the
// float: nothing reaches a pane. It returns false when it needs more bytes for
// an escape sequence.
func (t *tui) formKey() bool {
	v := t.form
	if v == nil || len(t.inbuf) == 0 {
		return true
	}
	if t.inbuf[0] == 0x1b {
		if len(t.inbuf) == 1 {
			// A lone esc closes the search row, or cancels the form when the
			// reader is not searching.
			t.inbuf = nil
			t.pending = false
			if v.search != nil {
				v.cancelSearch()
				t.formFit()
				return true
			}
			t.formCancel()
			return true
		}
		if formEscapePending(t.inbuf) {
			// An arrow, shift-tab or edit key is still arriving.
			if !t.pending {
				t.pending = true
				t.escAt = time.Now()
			}
			return false
		}
		n := escapeRun(t.inbuf)
		if n == 0 {
			n = len(t.inbuf)
		}
		head := string(t.inbuf[:n])
		t.inbuf = append([]byte(nil), t.inbuf[n:]...)
		t.pending = false
		searching := v.search != nil
		switch head {
		case "\x1b[A":
			if searching {
				v.stepSearch(-1)
			} else {
				v.stepFocus(-1)
			}
		case "\x1b[B":
			if searching {
				v.stepSearch(1)
			} else {
				v.stepFocus(1)
			}
		case "\x1b[C":
			if searching {
				v.search.input.Right()
			} else {
				v.adjust(1)
			}
		case "\x1b[D":
			if searching {
				v.search.input.Left()
			} else {
				v.adjust(-1)
			}
		case "\x1b[Z":
			if !searching {
				v.stepSection(-1)
			}
		case "\x1b[3~":
			if searching {
				v.search.input.Delete()
				v.refreshSearch()
			} else {
				v.deleteRune()
			}
		case "\x1b[H", "\x1b[1~":
			if searching {
				v.search.input.Home()
			} else if v.focusText() {
				v.texts[v.focus].Home()
			}
		case "\x1b[F", "\x1b[4~":
			if searching {
				v.search.input.End()
			} else if v.focusText() {
				v.texts[v.focus].End()
			}
		}
		t.formFit()
		return true
	}
	if t.inbuf[0] == '\r' || t.inbuf[0] == '\n' {
		// Enter takes the pick on a pickable row, moves from the last row of a
		// section and submits from the last row of the last section. In the
		// search row it keeps the jump and closes the row.
		t.inbuf = t.inbuf[1:]
		t.pending = false
		if v.search != nil {
			v.acceptSearch()
		} else {
			t.formEnter()
		}
		t.formFit()
		return true
	}
	if t.inbuf[0] == '\t' {
		// Tab is a control byte: it moves a section, or a row on a form with
		// none. The search row keeps its own keys, so tab changes nothing there.
		t.inbuf = t.inbuf[1:]
		t.pending = false
		if v.search == nil {
			v.stepSection(1)
		}
		t.formFit()
		return true
	}
	if t.inbuf[0] == 0x13 {
		// Ctrl-s saves from any row of any section.
		t.inbuf = t.inbuf[1:]
		t.pending = false
		v.search = nil
		t.formSubmit()
		t.formFit()
		return true
	}
	if t.inbuf[0] == 0x06 {
		// Ctrl-f opens the search row from any row, so a form whose rows all
		// take typing still has a search.
		t.inbuf = t.inbuf[1:]
		t.pending = false
		if v.search == nil {
			v.openSearch()
		}
		t.formFit()
		return true
	}
	if t.inbuf[0] == 0x7f || t.inbuf[0] == 0x08 {
		t.inbuf = t.inbuf[1:]
		t.pending = false
		if v.search != nil {
			v.search.input.Backspace()
			v.refreshSearch()
		} else {
			v.backspaceRune()
		}
		t.formFit()
		return true
	}
	r, size, ok, wait := textRune(t.inbuf)
	if wait {
		if !t.pending {
			t.pending = true
			t.escAt = time.Now()
		}
		return false
	}
	t.inbuf = t.inbuf[size:]
	t.pending = false
	if !ok {
		return true
	}
	if v.search != nil {
		v.searchKey(r)
		t.formFit()
		return true
	}
	switch {
	case r == '/':
		// A row that takes typing keeps its slash, so ctrl+f is the search key
		// there; every other row opens the search row.
		if v.focusText() {
			v.typeRune(r)
		} else {
			v.openSearch()
		}
	case r == ' ':
		// Space is a pick on a row that takes one and text in a text row.
		if v.focusText() || !v.focusable(v.focus) {
			v.typeRune(r)
		} else {
			v.pickRow()
		}
	case r >= '1' && r <= '9':
		// A digit takes the option it names on a choice or a multi, the way
		// the ask box does. A multi flips only that option, so a number
		// pressed twice leaves the pick it carried.
		if v.focusKind(form.KindChoice) || v.focusKind(form.KindMulti) {
			v.pickDigit(int(r - '1'))
		} else {
			v.typeRune(r)
		}
	case r == 'j' || r == 'k':
		// A text row keeps its letters. A colour row needs j and k for its
		// lightness, so the arrows are the way out. Every other row moves.
		switch {
		case v.focusText():
			v.typeRune(r)
		case v.focusKind(form.KindColour):
			if r == 'j' {
				v.colourLight(1)
			} else {
				v.colourLight(-1)
			}
		case r == 'j':
			v.stepFocus(1)
		default:
			v.stepFocus(-1)
		}
	case r == 'h' || r == 'l':
		// A text row keeps its letters; every other row moves its value.
		if v.focusText() {
			v.typeRune(r)
		} else if r == 'l' {
			v.adjust(1)
		} else {
			v.adjust(-1)
		}
	default:
		v.typeRune(r)
	}
	t.formFit()
	return true
}

// focusText reports whether the focused row takes typing.
func (v *formView) focusText() bool {
	return v.focusKind(form.KindText)
}

// focusKind reports whether the focused row is a field of one kind.
func (v *formView) focusKind(kind string) bool {
	return v.focusable(v.focus) && v.form.Fields[v.focus].Kind == kind
}

// searchKey applies one printable key to the open search row. Every printable
// rune belongs to the query, j and k included, so a label they spell is found by
// name. Up and down are the only keys that move among the matches.
func (v *formView) searchKey(r rune) {
	s := v.search
	if s == nil {
		return
	}
	s.input.InsertRune(r)
	v.refreshSearch()
}

// formEscapePending reports whether buf is the head of an escape sequence the
// float reads, so a split read waits for the tail instead of dropping the head.
func formEscapePending(buf []byte) bool {
	for _, seq := range formEscapeSeqs {
		if len(buf) < len(seq) && bytes.HasPrefix([]byte(seq), buf) {
			return true
		}
	}
	return false
}

// formEnter is the enter key: it takes the pick on any pickable row, whatever
// its place in the section. A row that takes no pick moves to the next section
// from the last row of a section, and submits from the last row of the last
// section. A section that carries only prose moves on with enter instead of
// submitting, unless it is the last one, so the reader always reaches submit. A
// form with no focusable field submits, so a note-only form still closes.
func (t *tui) formEnter() {
	v := t.form
	if v == nil {
		return
	}
	if !v.focusable(v.focus) {
		// The section on screen carries no row to fill, so enter moves to the
		// next section rather than submitting. On the last section, and only
		// there, it submits.
		if v.sec+1 < len(v.secNames) {
			v.goSection(v.sec + 1)
			return
		}
		t.formSubmit()
		return
	}
	switch v.form.Fields[v.focus].Kind {
	case form.KindToggle, form.KindChoice, form.KindMulti:
		v.pickRow()
		return
	}
	if v.focus != v.lastFocusableIn(v.sec) {
		return
	}
	if s := v.nextSectionWithFocus(v.sec); s >= 0 {
		v.goSection(s)
		return
	}
	t.formSubmit()
}

// formFit refits the float to the drawn rows and repaints.
func (t *tui) formFit() {
	v := t.form
	if v == nil {
		return
	}
	if t.snap != nil {
		v.fit(t.snap, t.theme())
	}
	t.dirty = true
}

// formMouse is the pointer while the form is up: a press focuses the field under
// it and picks what it landed on. A release, a drag and the wheel belong to
// nobody: a pane forwards a click and never a drag, so the float builds no drag
// gesture.
func (t *tui) formMouse(ev mouseEvent) {
	v := t.form
	if v == nil || ev.release || ev.btn&3 != 0 || ev.btn&32 != 0 || ev.btn&64 != 0 {
		return
	}
	x, y := ev.x-1, ev.y-1
	r := v.float.Rect
	if x < r.X || x >= r.X+r.W || y < r.Y || y >= r.Y+r.H {
		return
	}
	// A click that lands on a row closes an open search row: the pointer puts
	// the keyboard on the row it landed on and never leaves the search holding
	// it.
	searching := v.search != nil
	row := y - r.Y
	if v.hasStrip() && row == 0 {
		// A click on the strip lands on that section.
		_, spans := v.strip(t.theme(), r.W)
		if s := stripHit(spans, x-r.X); s >= 0 {
			// The section on screen decides the height, so the click refits the
			// box the way tab and enter do.
			v.search = nil
			v.goSection(s)
			t.formFit()
		}
		return
	}
	row -= v.stripRows()
	window := r.H - len(v.tailLines(t.theme(), r.W)) - v.stripRows()
	if window < 0 || row < 0 || row >= window {
		return
	}
	lines := v.sectionLines(t.theme(), r.W)
	at := v.top + row
	if at < 0 || at >= len(lines) {
		return
	}
	ln := lines[at]
	if !v.focusable(ln.field) {
		return
	}
	v.search = nil
	v.focusAt(ln.field)
	v.note = ""
	switch {
	case ln.option >= 0 && v.form.Fields[ln.field].Kind == form.KindChoice:
		v.sel[ln.field] = ln.option
		v.pick[ln.field] = ln.option
	case ln.option >= 0 && v.form.Fields[ln.field].Kind == form.KindMulti:
		v.sel[ln.field] = ln.option
		if ln.option < len(v.multi[ln.field]) {
			v.multi[ln.field][ln.option] = !v.multi[ln.field][ln.option]
		}
	case v.form.Fields[ln.field].Kind == form.KindToggle:
		v.on[ln.field] = !v.on[ln.field]
	case v.form.Fields[ln.field].Kind == form.KindColour:
		// The block's square starts two cells in, past the mark and its space.
		cell := x - (r.X + 2)
		switch {
		case ln.colourRow >= 1 && ln.colourRow <= ln.sqH:
			v.colours[ln.field].SetAt(cell, ln.colourRow-1)
		case ln.colourRow == ln.sqH+1:
			span := ln.sqW - 1
			if span < 1 {
				span = 1
			}
			v.colours[ln.field].SetSaturation(float64(cell) / float64(span))
		}
	}
	if searching {
		// The search row owned a tail row, so the box shrinks with it.
		t.formFit()
	}
	t.dirty = true
}

// fit sizes the float to the drawn rows, capped by the screen. The content
// decides the height, so a short form reads in a short box and a tall one is
// clamped by the layout that draws it.
func (v *formView) fit(snap *wire.Snapshot, th theme.Theme) {
	cap := boxview.BoxSize{Cols: formCols}
	roomy := boxview.BoxViewRectWith(snap, 1<<8, cap)
	r := boxview.BoxViewRectWith(snap, v.needHeight(th, roomy.W), cap)
	if r.W != roomy.W {
		// A narrower box wraps more, so the height is recounted at the width the
		// placement actually gives.
		r = boxview.BoxViewRectWith(snap, v.needHeight(th, r.W), cap)
	}
	v.float.Rect = r
	v.float.Title = v.title()
}

// needHeight is the interior the float asks for: the field rows and the tail,
// never below the floor.
func (v *formView) needHeight(th theme.Theme, width int) int {
	n := len(v.sectionLines(th, width)) + len(v.tailLines(th, width)) + v.stripRows()
	if n < formMinRows {
		n = formMinRows
	}
	return n
}

// title is the top border: the form's title and what asked.
func (v *formView) title() string {
	title := strings.TrimSpace(v.form.Title)
	if title == "" {
		title = "form"
	}
	return fmt.Sprintf(" %s · %s ", title, v.form.AskedBy)
}

// hint is the keys the float takes. The rows are whole interior rows, so every
// binding stays on screen at any width; save and cancel carry Keep, so the two
// keys that end the form survive a narrow box.
func (v *formView) hint() *hintbar.Bar {
	tab := "field"
	if v.hasStrip() {
		tab = "section"
	}
	hints := []hintbar.Hint{
		{Keys: []string{"tab"}, Label: tab},
		{Keys: []string{"shift-tab"}, Label: "back"},
		{Keys: []string{"j/k"}, Label: "row"},
		{Keys: []string{"h/l"}, Label: "edit"},
		{Keys: []string{"space"}, Label: "pick"},
		{Keys: []string{"ctrl+f"}, Label: "search"},
	}
	if v.readOnly || v.noSubmit {
		// A local form always closes on esc, so the only exit stays on the bar.
		// A daemon form that may not answer has no exit here.
		if v.local {
			return &hintbar.Bar{Hints: append(hints,
				hintbar.Hint{Keys: []string{"esc"}, Label: "cancel", Keep: true},
			)}
		}
		return &hintbar.Bar{Hints: hints}
	}
	return &hintbar.Bar{Hints: append(hints,
		hintbar.Hint{Keys: []string{"ctrl+s"}, Label: "save", Keep: true},
		hintbar.Hint{Keys: []string{"esc"}, Label: "cancel", Keep: true},
	)}
}

// formLine is one painted row: the field it belongs to (-1 for the rule and the
// keys), the option row inside a choice or multi (-1 for the field's own row)
// and the runs. input, when set, means the row is a ui.Input and the painter
// draws it with DrawInput instead of the runs. colour, when set, means the row
// belongs to a colour block: colourRow is its row in the block and sqW and sqH
// are the square it paints, so the painter and the hit test read one geometry.
type formLine struct {
	segs   []segment.Seg
	field  int
	option int
	input  *ui.Input
	// inputActive marks an input row that paints its caret whatever the form
	// focus holds. The search row sets it, because no field owns it.
	inputActive bool
	prompt      string
	trailing    string
	colour      *ui.Colour
	colourRow   int
	sqW, sqH    int
	bg          theme.RGB
}

// formRow paints one row in the float's row vocabulary: the cursor bar and the
// band on the focused field, so a field row reads like an ask option. A form
// row never belongs to one option, so the row's choice is left blank.
func (v *formView) formRow(th theme.Theme, field int, segs []segment.Seg) formLine {
	ln := rowLine(th, rowOpts{focus: field >= 0 && field == v.focus}, segs)
	return formLine{segs: ln.segs, field: field, option: -1, bg: ln.bg}
}

// formLabel is a field's label, or its name when the caller declared none, so no
// row goes unlabelled.
func formLabel(f wire.FormField) string {
	if strings.TrimSpace(f.Label) != "" {
		return f.Label
	}
	return f.Name
}

// sectionLines is every field row of the section on screen, in declaration
// order, one block per field. The strip is tabs and not a focus jump, so a
// section paints its own rows and never a neighbour's.
func (v *formView) sectionLines(th theme.Theme, width int) []formLine {
	start, end := v.sectionBounds(v.sec)
	var out []formLine
	for i := start; i < end; i++ {
		out = append(out, v.fieldLines(th, width, i)...)
	}
	return out
}

// fieldLines is one field's block. A text field is one ui.Input row, a number
// and a range one row of label and value, a toggle one row, a choice and a multi
// a label row and one row per option, a note its prose, and a colour a label
// row, the square and the saturation bar under it.
func (v *formView) fieldLines(th theme.Theme, width, i int) []formLine {
	p := th.Palette
	f := v.form.Fields[i]
	label := formLabel(f)
	switch f.Kind {
	case form.KindText:
		ln := v.formRow(th, i, nil)
		ln.input = &v.texts[i]
		ln.prompt = " " + label + "  "
		return []formLine{ln}
	case form.KindNumber, form.KindRange:
		segs := []segment.Seg{
			{Text: " " + label + "  ", FG: p.RailDim, BG: p.RailBG},
		}
		if f.Kind == form.KindRange {
			segs = append(segs, segment.Seg{Text: "[", FG: p.RailDim, BG: p.RailBG})
			segs = append(segs, formBar(th, f, v.nums[i], formBarCells(width, label))...)
			segs = append(segs, segment.Seg{Text: "]", FG: p.RailDim, BG: p.RailBG})
		}
		segs = append(segs, segment.Seg{
			Text: " " + strconv.Itoa(v.nums[i]), FG: p.RailText, BG: p.RailBG,
		})
		return []formLine{v.formRow(th, i, segs)}
	case form.KindToggle:
		// The box is the state: the ask's mark, green when on and dim when
		// off, with no word after the label to say it twice.
		box, fg := "[ ]", p.RailDim
		if v.on[i] {
			box, fg = "[x]", p.RailDiffAdd
		}
		return []formLine{v.formRow(th, i, []segment.Seg{
			{Text: " " + box + " " + label, FG: fg, BG: p.RailBG},
		})}
	case form.KindChoice, form.KindMulti:
		// The label row is a header, not a cursor row: it keeps the head run
		// and the plain ground, and the bar and the band belong to the option
		// the cursor stands on.
		head := rowLine(th, rowOpts{}, []segment.Seg{
			{Text: " " + label, FG: p.RailHeader, BG: p.RailBG, Bold: true},
		})
		out := []formLine{{segs: head.segs, field: i, option: -1, bg: head.bg}}
		for j, o := range f.Options {
			cur := v.focus == i && v.sel[i] == j
			// The option rows carry the ask's mark: the box, the number, then
			// the label. The pick stays green behind the cursor, so a choice
			// left behind the reader still reads as one.
			box, picked := "[ ] ", false
			switch {
			case f.Kind == form.KindMulti && v.multi[i][j]:
				box, picked = "[x] ", true
			case f.Kind == form.KindChoice && v.pick[i] == j:
				box, picked = "[●] ", true
			}
			boxFG := p.RailDim
			if picked {
				boxFG = p.RailDiffAdd
			}
			lab := segment.Seg{Text: fmt.Sprintf("%d  %s", j+1, o), FG: p.RailDim, BG: p.RailBG}
			switch {
			case picked:
				lab.FG, lab.Bold = p.RailDiffAdd, cur
			case cur:
				lab.FG, lab.Bold = p.RailText, true
			}
			ln := rowLine(th, rowOpts{focus: cur}, []segment.Seg{
				{Text: box, FG: boxFG, BG: p.RailBG}, lab,
			})
			out = append(out, formLine{
				segs: ln.segs, field: i, option: j, bg: ln.bg,
			})
		}
		return out
	case form.KindNote:
		// A note is prose under the field it explains, so it keeps its indent
		// and its dim run and never carries the bar or the band.
		var out []formLine
		for _, row := range askWrap(f.Text, width-3) {
			out = append(out, formLine{
				segs: []segment.Seg{
					{Text: "   " + row, FG: p.RailDim, BG: p.RailBG},
				},
				field: i, option: -1, bg: p.RailBG,
			})
		}
		return out
	case form.KindColour:
		sqW, sqH := formColourSquare(width)
		v.colours[i].Fit(sqW, sqH)
		rows := 1 + sqH + 1
		if v.colourNote[i] != "" {
			rows++
		}
		out := make([]formLine, 0, rows)
		for k := 0; k < rows; k++ {
			out = append(out, formLine{
				field: i, option: -1,
				colour: &v.colours[i], colourRow: k, sqW: sqW, sqH: sqH,
				bg: p.RailBG,
			})
		}
		return out
	}
	return []formLine{v.formRow(th, i, []segment.Seg{
		{Text: " " + label + ": unsupported field kind " + f.Kind, FG: p.RailDiffDel, BG: p.RailBG},
	})}
}

// formColourMaxW is the widest square a form asks for. The square is twice as
// wide as it is tall, so a wider field costs two rows a cell.
const formColourMaxW = 24

// formColourSquare is the square a colour field draws at width: as many cells as
// the interior holds up to formColourMaxW, and half as many rows, so the field is
// a square of pixels. The caller sizes it and the component clamps to it.
func formColourSquare(width int) (w, h int) {
	w = width - 4
	if w > formColourMaxW {
		w = formColourMaxW
	}
	if w < 2 {
		w = 2
	}
	return w, (w + 1) / 2
}

// formBarCells is the room a range's bar has between its label and its value,
// at most 24 cells and never fewer than four, so a bar is a bar and not a
// paragraph.
func formBarCells(width int, label string) int {
	room := width - cells.Cells(label) - 10
	if room > 24 {
		room = 24
	}
	if room < 4 {
		room = 4
	}
	return room
}

// formBar is a range's bar: the filled share of the run between min and max,
// then the empty rest. The value is clamped to the bounds, so a bar is never
// filled past its ends.
func formBar(th theme.Theme, f wire.FormField, value, width int) []segment.Seg {
	lo, hi := 0, 0
	if f.Min != nil {
		lo = *f.Min
	}
	if f.Max != nil {
		hi = *f.Max
	}
	if hi <= lo || width < 1 {
		return []segment.Seg{{Text: strings.Repeat("░", width), FG: th.Palette.RailDim, BG: th.Palette.RailBG}}
	}
	v := formClampInt(value, f)
	filled := (v - lo) * width / (hi - lo)
	if filled > width {
		filled = width
	}
	if filled < 0 {
		filled = 0
	}
	segs := make([]segment.Seg, 0, 2)
	if filled > 0 {
		segs = append(segs, segment.Seg{
			Text: strings.Repeat("█", filled), FG: th.Palette.BarAccent, BG: th.Palette.RailBG,
		})
	}
	if rest := width - filled; rest > 0 {
		segs = append(segs, segment.Seg{
			Text: strings.Repeat("░", rest), FG: th.Palette.RailDim, BG: th.Palette.RailBG,
		})
	}
	return segs
}

// ruleLine is one hairline across the interior, above the keys.
func (v *formView) ruleLine(th theme.Theme, width int) formLine {
	p := th.Palette
	n := width - 2
	if n < 0 {
		n = 0
	}
	return formLine{
		segs: []segment.Seg{
			{Text: " ", FG: p.RailBG, BG: p.RailBG},
			{Text: strings.Repeat(th.Glyphs.BorderHorizontal, n), FG: p.RailDim, BG: p.RailBG},
		},
		field: -1, option: -1, bg: p.RailBG,
	}
}

// statusText cuts one status row to width cells. A row that has to cut keeps
// its head and ends with the theme's elision mark, so the reader sees the start
// of the message and knows it is cut, and no cell paints past the box edge.
func statusText(th theme.Theme, text string, width int) string {
	if width <= 0 {
		return ""
	}
	if cells.Cells(text) <= width {
		return text
	}
	mark := th.Glyphs.ElideMark()
	room := width - cells.Cells(mark)
	if room <= 0 {
		return cells.Clip(mark, width)
	}
	return cells.Clip(text, room) + mark
}

// tailLines is every row below the fields: the status row when a send is in
// flight or a refusal landed, the rule and the keys as whole rows.
func (v *formView) tailLines(th theme.Theme, width int) []formLine {
	p := th.Palette
	var out []formLine
	if v.search != nil {
		// The search row carries the query, its caret and the match count, so
		// the reader sees what is narrowed and where the jump stands.
		s := v.search
		// An empty query counts nothing: the reader has not asked a question
		// yet, so the row carries the caret alone.
		trailing := ""
		if s.input.String() != "" {
			count := "no match"
			if len(s.matches) > 0 {
				count = fmt.Sprintf("%d of %d", s.at+1, len(s.matches))
			}
			trailing = "  " + count + " "
		}
		out = append(out, formLine{
			field: -1, option: -1, inputActive: true,
			input: &s.input, prompt: " /  ", trailing: trailing,
			bg: p.RailBG,
		})
	}
	if v.note != "" {
		// The daemon's message and the send state own one row, so the field rows
		// keep their height whatever it says. The row stops one cell short like
		// the rule and the keys, so a float clamped to the right edge keeps its
		// last cell for the border and never eats the elision mark. A row too
		// narrow for the text ends with that mark: a clipped refusal or save
		// reason says it is cut instead of stopping mid-word.
		out = append(out, formLine{
			segs:   []segment.Seg{{Text: statusText(th, " "+v.note, width-1), FG: p.RailDiffDel, BG: p.RailBG}},
			field:  -1,
			option: -1,
			bg:     p.RailBG,
		})
	}
	out = append(out, v.ruleLine(th, width))
	for _, row := range v.hint().Rows(width-2, th) {
		segs := append([]segment.Seg{{Text: " ", FG: p.RailBG, BG: p.RailBG}}, row...)
		out = append(out, formLine{segs: segs, field: -1, option: -1, bg: p.RailBG})
	}
	return out
}

// reveal keeps the focused field inside a window of h rows. A block that fits
// the window is shown whole, because a colour field cut in half is a field the
// reader cannot read; a block taller than the window shows its head.
func (v *formView) reveal(lines []formLine, h int) {
	if h <= 0 {
		v.top = 0
		return
	}
	for i, ln := range lines {
		if ln.field != v.focus {
			continue
		}
		end := i
		for end+1 < len(lines) && lines[end+1].field == v.focus {
			end++
		}
		if i < v.top {
			v.top = i
		}
		if end >= v.top+h {
			v.top = end - h + 1
		}
		break
	}
	maxTop := len(lines) - h
	if maxTop < 0 {
		maxTop = 0
	}
	if v.top > maxTop {
		v.top = maxTop
	}
	if v.top < 0 {
		v.top = 0
	}
}

// paint draws the field rows from the top and pins the tail to the bottom, so
// the keys and the refusal stay on screen while the fields scroll under them.
func (v *formView) paint(b *bytes.Buffer, r layout.Rect, th theme.Theme) {
	if r.W < 1 || r.H < 1 {
		return
	}
	top := r.Y
	if v.hasStrip() {
		segs, _ := v.strip(th, r.W)
		paintLine(b, askLine{segs: segs, choice: -1, bg: th.Palette.RailFocusBG}, r.X, r.Y, r.W)
		top++
	}
	lines := v.sectionLines(th, r.W)
	tail := v.tailLines(th, r.W)
	window := r.H - len(tail) - v.stripRows()
	if window < 0 {
		window = 0
	}
	v.reveal(lines, window)
	painted := map[int]bool{}
	for i := 0; i < window && v.top+i < len(lines); i++ {
		ln := lines[v.top+i]
		if ln.colour == nil {
			v.paintRow(b, ln, r.X, top+i, r.W, th)
			continue
		}
		// The block writes its own rows, so it is painted once, from its first
		// row: a partially scrolled block still lands on the rows it owns.
		if painted[ln.field] {
			continue
		}
		painted[ln.field] = true
		v.paintColour(b, ln, r.X, top+i-ln.colourRow, r.W, th)
	}
	for i, ln := range tail {
		if at := top + window + i; at < r.Y+r.H {
			if ln.input != nil {
				v.paintRow(b, ln, r.X, at, r.W, th)
				continue
			}
			paintLine(b, askLine{segs: ln.segs, choice: -1, bg: ln.bg}, r.X, at, r.W)
		}
	}
}

// paintColour writes one colour block: the label and the colour's hex, the
// square and the saturation bar under it, and, when the declared default was
// refused, one row saying so. Every row of the block carries the bar, and a
// focused block carries the band, so the square sits inside the decorated row.
func (v *formView) paintColour(b *bytes.Buffer, ln formLine, x, y, width int, th theme.Theme) {
	p := th.Palette
	label := formLabel(v.form.Fields[ln.field])
	focus := ln.field == v.focus
	rows := 1 + ln.sqH + 1
	if v.colourNote[ln.field] != "" {
		rows++
	}
	for k := 0; k < rows; k++ {
		paintLine(b, rowLine(th, rowOpts{focus: focus}, nil), x, y+k, width)
	}
	paintLine(b, rowLine(th, rowOpts{focus: focus}, []segment.Seg{
		{Text: " " + label + "  ", FG: p.RailHeader, BG: p.RailBG},
		{Text: ln.colour.Hex(), FG: p.RailText, BG: p.RailBG},
	}), x, y, width)
	sq := layout.Rect{X: x + 2, Y: y + 1, W: ln.sqW, H: ln.sqH}
	bar := layout.Rect{X: x + 2, Y: y + 1 + ln.sqH, W: ln.sqW, H: 1}
	ln.colour.Draw(b, th, ui.ColourProps{
		Rect:   sq,
		Bar:    bar,
		Ground: p.RailBG,
		Dim:    p.RailDim,
		Text:   p.RailText,
		Handle: p.BarAccent,
		Active: ln.field == v.focus,
	})
	if note := v.colourNote[ln.field]; note != "" {
		paintLine(b, rowLine(th, rowOpts{focus: focus}, []segment.Seg{
			{Text: " " + note, FG: p.RailWorking, BG: p.RailBG},
		}), x, y+2+ln.sqH, width)
	}
}

// paintRow writes one field row. A text field is a ui.Input, so its label, value
// and caret come from the shared input painter; the bar and the band are
// painted under it first, so a focused text row carries them too.
func (v *formView) paintRow(b *bytes.Buffer, ln formLine, x, y, width int, th theme.Theme) {
	p := th.Palette
	if ln.input == nil {
		paintLine(b, askLine{segs: ln.segs, choice: -1, bg: ln.bg}, x, y, width)
		return
	}
	paintLine(b, askLine{segs: ln.segs, choice: -1, bg: ln.bg}, x, y, width)
	if width < 3 {
		return
	}
	ui.DrawInput(b, th, ui.InputProps{
		Rect:     layout.Rect{X: x + 2, Y: y, W: width - 2, H: 1},
		Prompt:   ln.prompt,
		Trailing: ln.trailing,
		Ground:   ln.bg,
		Dim:      p.RailDim,
		Text:     p.RailText,
		Caret:    p.BarAccent,
		Active:   ln.inputActive || ln.field == v.focus,
	}, *ln.input)
}
