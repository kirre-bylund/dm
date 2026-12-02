package client

import (
	"bytes"
	"dm/internal/keymap"
	"dm/internal/wire"
	"fmt"
	"time"
	"unicode/utf8"
)

// partialPrefix reports whether buf ends with the head of the prefix key, so the
// prefix is still arriving. A one-byte prefix has no head and never waits.
func partialPrefix(buf, prefix []byte) bool {
	for k := 1; k < len(prefix) && k <= len(buf); k++ {
		if bytes.HasSuffix(buf, prefix[:k]) {
			return true
		}
	}
	return false
}

// armedKey consumes the head of the input buffer as one main-mode binding. A
// partial sequence waits for the rest of its bytes. An unbound key notifies and
// disarms. It returns false when it needs more bytes.
func (t *tui) armedKey() bool {
	if len(t.inbuf) == 0 {
		return true
	}
	action, n, state := t.km().Match("main", t.inbuf)
	if state == keymap.Match && escapeRun(t.inbuf) > n {
		// The match covered only the first byte of an escape sequence. The
		// sequence as a whole has no binding, so it is one unknown key: the
		// rest of an F1 or a Home must not reach a pane.
		state = keymap.NoMatch
	}
	switch state {
	case keymap.Partial:
		if !t.pending {
			t.pending = true
			t.escAt = time.Now()
		}
		return false
	case keymap.Match:
		t.inbuf = append([]byte(nil), t.inbuf[n:]...)
		t.pending = false
		t.runAction(action)
		return true
	}
	b := t.inbuf[0]
	// An unbound escape sequence is one key too: its tail is not input.
	t.inbuf = append([]byte(nil), t.inbuf[escapeRun(t.inbuf):]...)
	t.pending = false
	t.notify(fmt.Sprintf("no binding for %q", string(b)))
	t.disarm()
	return true
}

// escapeRun returns how many leading bytes belong to one escape sequence. A
// sequence that has not finished yet runs to the end of the buffer. Esc and any
// byte other than '[', 'O' or esc is an Alt+key, so the pair is one sequence
// and the key is not left behind as ordinary input.
func escapeRun(buf []byte) int {
	if len(buf) == 0 {
		return 0
	}
	if buf[0] != 0x1b {
		return 1
	}
	i := 1
	if i < len(buf) && (buf[i] == '[' || buf[i] == 'O') {
		i++
		for i < len(buf) {
			c := buf[i]
			i++
			if c >= 0x40 && c <= 0x7e {
				break
			}
		}
		return i
	}
	if i < len(buf) && buf[i] != 0x1b {
		// Alt+key: esc and the key are one sequence. The tail of a multi-byte
		// character belongs to the same key, so it is not left in the buffer
		// to reach a pane as a stray byte.
		i++
		for i < len(buf) && buf[i]&0xc0 == 0x80 {
			i++
		}
	}
	return i
}

// textRune reports the printable rune at the head of buf for the typed
// prompts. ok carries a rune the prompt appends and size is how many bytes it
// occupies. wait reports a multi-byte rune still arriving: the caller keeps
// the bytes and asks again after the next read. Every other head is one byte
// of non-text, control or broken, and the caller drops it. The prompts used
// to filter one byte against 0x20..0x7e, so a multi-byte rune was dropped
// byte by byte in silence and a workspace could not be named in the
// operator's language.
func textRune(buf []byte) (r rune, size int, ok, wait bool) {
	b := buf[0]
	if b < 0x80 {
		return rune(b), 1, b >= 0x20 && b != 0x7f, false
	}
	// A multi-byte rune. A lead byte with too few bytes yet is still
	// arriving; any other high byte is broken and dropped one byte wide.
	lead := multibyteLen(b)
	if lead == 0 {
		return 0, 1, false, false
	}
	if len(buf) < lead {
		return 0, 0, false, true
	}
	r, size = utf8.DecodeRune(buf)
	if r == utf8.RuneError || r < 0x20 || r == 0x7f {
		return 0, size, false, false
	}
	return r, size, true, false
}

// multibyteLen is how many bytes the UTF-8 lead byte b promises, or 0 when b
// is a stray continuation byte or a lead the format never defined.
func multibyteLen(b byte) int {
	switch {
	case b >= 0xc2 && b <= 0xdf:
		return 2
	case b >= 0xe0 && b <= 0xef:
		return 3
	case b >= 0xf0 && b <= 0xf4:
		return 4
	}
	return 0
}

// expireArmed resolves an armed sequence that never finished arriving. A lone
// esc is the dismiss key, so a stalled sequence dismisses.
func (t *tui) expireArmed(now time.Time) bool {
	if !t.armed || !t.pending || now.Sub(t.escAt) <= escTimeout {
		return false
	}
	t.pending = false
	t.inbuf = t.inbuf[:0]
	t.disarm()
	return true
}

// expireMode closes an overlay whose lone esc never finished arriving. A bare
// esc is the close key in every overlay, so a stalled one means close.
func (t *tui) expireMode(now time.Time) bool {
	if t.mode == "" || !t.pending || now.Sub(t.escAt) <= escTimeout {
		return false
	}
	t.pending = false
	if t.mode == "shelf" {
		// The shelf's prefix is the head of a chord, not a lone esc. A hand
		// takes longer than escTimeout to press the second key, and that key
		// must still read as a chord. It waits until the chord arrives.
		return false
	}
	// The lone esc was consumed by the mode's key handler but left in the
	// buffer. Drop it with the mode, so the next keypress does not forward a
	// stray escape to a pane. The float never gets here: its lone prefix is
	// the close chord's head, and that wait does not expire, so expireMode
	// never sees a float pending.
	t.inbuf = t.inbuf[:0]
	switch t.mode {
	case "menu":
		t.closeMenu()
	case "layout":
		closeLayoutSwitcher(t)
	case "sessions":
		t.closePicker()
	case "scroll":
		// A lone esc is the close key. With an accepted query it clears the
		// search and keeps scrollback, so the esc order holds however the esc
		// was read; without one it leaves, as it always has.
		if t.search != nil && t.search.model != nil {
			t.clearSearch()
		} else {
			t.exitScroll()
		}
	case "box":
		closeBoxView(t)
	case "help":
		closeKeymapView(t)
	case "ask":
		// A stalled escape was never the decline key: the reader pressed esc
		// and something followed. Drop the bytes and keep the ask open.
	case "form":
		// The same for a form: a stalled escape was never its cancel key, so
		// the bytes go and the form stays open.
	case "rename":
		t.closeRename()
	case "search":
		t.cancelSearch()
	}
	return true
}

// expirePrefix sends a prefix key that never finished arriving to the pane as
// plain input.
func (t *tui) expirePrefix(now time.Time) bool {
	if t.armed || t.mode != "" || t.sw != nil || !t.pending || now.Sub(t.escAt) <= escTimeout {
		return false
	}
	t.pending = false
	if len(t.inbuf) > 0 && t.conn != nil {
		_ = t.conn.Send(wire.Msg{Type: "keys", Keys: append([]byte(nil), t.inbuf...)})
	}
	t.inbuf = t.inbuf[:0]
	return true
}
