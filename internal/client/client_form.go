package client

// The form float: a listed form drawn as one stacked screen over the desk. The
// store is the daemon's (internal/form) and the list rides every snapshot, so
// the client paints what session state already carries and writes nothing back
// but the reader's answer.
//
// This is a sibling of the ask float and not a fork of it. A form is one screen:
// one box, a title naming the form and what asked, one block per field in
// declaration order and the keys as rows at the bottom. One key table serves
// every form. The ask renderer keeps its tabs, previews and per-question answers
// because a form has none of those things.
//
// The float opens by itself on the focused pane's open form and closes when the
// form is answered or gone. A pane that is not focused gets nothing: the rail
// names the forms the session lists, and the desk never paints a form over a
// window the reader is not in.

import (
	"bytes"
	"encoding/json"
	"strings"

	"dm/internal/form"
	"dm/internal/layout"
	"dm/internal/panel"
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
