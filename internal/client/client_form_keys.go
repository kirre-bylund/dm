package client

// The form's keys and pointer: every byte belongs to the float, and a click
// lands on the field it hits.

import (
	"bytes"
	"time"

	"dm/internal/form"
)

// formKey consumes one read while the form float is up. Every key belongs to the
// float: nothing reaches a pane. It returns false when it needs more bytes for
// an escape sequence.
func (t *tui) formKey() bool {
	v := t.form
	if v == nil || len(t.inbuf) == 0 {
		return true
	}
	if t.inbuf[0] == 0x1b {
		return t.formEscapeKey(v)
	}
	if t.formControlKey(v) {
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
	t.formRuneKey(v, r)
	t.formFit()
	return true
}

// formEscapeKey consumes one escape sequence: the arrows move the row or the
// search match, shift-tab steps the strip and the edit keys act on the row. A
// lone esc closes the search row, or cancels the form when the reader is not
// searching.
func (t *tui) formEscapeKey(v *formView) bool {
	if len(t.inbuf) == 1 {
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
	v.escapeKey(head)
	t.formFit()
	return true
}

// formControlKey consumes one control byte and reports whether the read held
// one. Enter takes the pick or submits, tab moves a section, ctrl-s saves from
// any row, ctrl-f opens the search row, and backspace edits the row or the query.
func (t *tui) formControlKey(v *formView) bool {
	switch t.inbuf[0] {
	case '\r', '\n':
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
	case '\t':
		// Tab is a control byte: it moves a section, or a row on a form with
		// none. The search row keeps its own keys, so tab changes nothing there.
		t.inbuf = t.inbuf[1:]
		t.pending = false
		if v.search == nil {
			v.stepSection(1)
		}
		t.formFit()
		return true
	case 0x13:
		// Ctrl-s saves from any row of any section.
		t.inbuf = t.inbuf[1:]
		t.pending = false
		v.search = nil
		t.formSubmit()
		t.formFit()
		return true
	case 0x06:
		// Ctrl-f opens the search row from any row, so a form whose rows all
		// take typing still has a search.
		t.inbuf = t.inbuf[1:]
		t.pending = false
		if v.search == nil {
			v.openSearch()
		}
		t.formFit()
		return true
	case 0x7f, 0x08:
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
	return false
}

// formRuneKey applies one printable key to the row the focus holds. A text row
// takes every rune it is given; every other row reads the key as a move, a pick
// or the way into the search row.
func (t *tui) formRuneKey(v *formView, r rune) {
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
}

// escapeKey applies one escape sequence to the form. The search row owns the
// arrows, delete, home and end while it is up, so the row the query found never
// moves under the reader's hands.
func (v *formView) escapeKey(head string) {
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
