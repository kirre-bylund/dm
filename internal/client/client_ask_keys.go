package client

// The ask's keys: every byte belongs to the float, and an escape sequence waits
// for its tail instead of being taken for a key.

import (
	"bytes"
	"time"
)

// askKey consumes one read while the ask float is up. Every key belongs to the
// float: nothing reaches a pane. It returns false when it needs more bytes for
// an escape sequence.
func (t *tui) askKey() bool {
	v := t.ask
	if v == nil || len(t.inbuf) == 0 || len(v.ask.Questions) == 0 {
		return true
	}
	if t.inbuf[0] == 0x1b {
		return t.askEscapeKey(v)
	}
	if t.askControlKey(v) {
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
	if t.askRuneKey(v, r) {
		return true
	}
	t.askFit()
	return true
}

// askEscapeKey consumes one escape sequence: an arrow steps the cursor and
// shift-tab steps back through the questions. A lone esc declines at once, so
// the float refuses to wait on an escape it does not bind.
func (t *tui) askEscapeKey(v *askView) bool {
	if len(t.inbuf) == 1 {
		t.inbuf = nil
		t.pending = false
		t.askDecline()
		return true
	}
	if len(t.inbuf) < 3 && (bytes.HasPrefix([]byte("\x1b[A"), t.inbuf) ||
		bytes.HasPrefix([]byte("\x1b[B"), t.inbuf) ||
		bytes.HasPrefix([]byte("\x1b[Z"), t.inbuf)) {
		// An arrow or shift-tab key is still arriving.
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
	switch head {
	case "\x1b[A":
		v.move(-1)
	case "\x1b[B":
		v.move(1)
	case "\x1b[Z":
		// Shift-tab steps back, wrapping like tab.
		t.askStepQuestion(-1)
	}
	t.askFit()
	return true
}

// askControlKey consumes one control byte. Enter is not text: it submits the
// whole ask once every question carries an answer. Tab is the question key. It
// reports whether the read held one of them.
func (t *tui) askControlKey(v *askView) bool {
	switch t.inbuf[0] {
	case '\r', '\n':
		t.inbuf = t.inbuf[1:]
		t.pending = false
		t.askSubmit()
		return true
	case '\t':
		t.inbuf = t.inbuf[1:]
		t.pending = false
		t.askStepQuestion(1)
		t.askFit()
		return true
	}
	return false
}

// askRuneKey applies one printable key to the float. A digit picks the option it
// names; every other letter the float does not bind is dropped. It reports
// whether the key itself refit the box, so the caller does not refit twice.
func (t *tui) askRuneKey(v *askView, r rune) bool {
	switch r {
	case 'j':
		v.move(1)
	case 'k':
		v.move(-1)
	case ' ':
		t.askChoose(v.sel[v.q])
	case 't':
		t.openAskPrompt()
		return true
	case 'J':
		t.askScrollDetail(1)
		return true
	case 'K':
		t.askScrollDetail(-1)
		return true
	case 'n':
		t.askNote()
		return true
	case 'A':
		t.toggleAsk()
		return true
	default:
		if r >= '1' && r <= '9' {
			t.askPick(int(r - '1'))
		}
	}
	return false
}

// askStepQuestion moves to the next or previous question, wrapping, and keeps
// the cursor of each where the reader left it.
func (t *tui) askStepQuestion(d int) {
	v := t.ask
	if v == nil || len(v.ask.Questions) == 0 {
		return
	}
	n := len(v.ask.Questions)
	v.q = ((v.q+d)%n + n) % n
	v.helpTop = 0
	v.note = ""
}

// askScrollDetail scrolls the detail window by d rows. The top stops here,
// because there is nothing above it; the bottom is clamped by the draw, which is
// the first place that knows how many rows the pane was given.
func (t *tui) askScrollDetail(d int) {
	v := t.ask
	if v == nil {
		return
	}
	v.helpTop += d
	if v.helpTop < 0 {
		v.helpTop = 0
	}
	t.askFit()
}

// askFit refits the float to the current question's rows and repaints.
func (t *tui) askFit() {
	v := t.ask
	if v == nil || t.snap == nil {
		t.dirty = true
		return
	}
	v.fit(t.snap, t.theme())
	t.dirty = true
}
