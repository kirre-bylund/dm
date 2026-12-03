package client

import (
	"bytes"
	"dm/internal/wire"
	"time"
)

// takePaste reports whether the buffer starts with a bracketed paste. When the
// whole sequence is present it returns it and its length. When the start marker
// has only partly arrived it returns n == 0 so the caller keeps buffering. A
// lone escape counts as a partial marker: a read can split before the paste
// arrives, and the deadline decides whether it was a real escape.
func takePaste(buf []byte) (seq []byte, n int, started bool) {
	if len(buf) < len(pasteStart) {
		return nil, 0, bytes.HasPrefix(pasteStart, buf)
	}
	if !bytes.HasPrefix(buf, pasteStart) {
		return nil, 0, false
	}
	i := bytes.Index(buf[len(pasteStart):], pasteEnd)
	if i < 0 {
		return nil, 0, true
	}
	n = len(pasteStart) + i + len(pasteEnd)
	return buf[:n], n, true
}
func (t *tui) takePaste() (seq []byte, n int, started bool) {
	if t.pasteOff {
		return nil, 0, false
	}
	return takePaste(t.inbuf)
}

// holdPaste arms the paste deadline for a start marker that is still arriving,
// and slides it forward on every read that grows the held prefix.
// pasteDeadline is the expiry instant, not the arming instant. A lone escape
// waits escTimeout, because that is the dismiss key. A longer prefix already
// proves a marker is being assembled, so it waits pasteTimeout: a paste arrives
// in pieces on a slow link, and flushing between two pieces tore the block
// apart and lost the bracketed-paste framing. A buffer that stops growing still
// expires, which is how a real lone escape reaches the pane.
func (t *tui) holdPaste(now time.Time) {
	if len(t.inbuf) == t.pasteHeld && !t.pasteDeadline.IsZero() {
		return
	}
	t.pasteHeld = len(t.inbuf)
	wait := pasteTimeout
	if len(t.inbuf) <= 1 {
		wait = escTimeout
	}
	t.pasteDeadline = now.Add(wait)
}

// expirePaste flushes a start marker that never completed once its deadline
// passes. A real lone escape reaches the pane this way.
func (t *tui) expirePaste(now time.Time) bool {
	if t.pasteDeadline.IsZero() || now.Before(t.pasteDeadline) {
		return false
	}
	t.staleInput()
	return true
}

// staleInput handles bytes that looked like the start of a paste and then
// stalled. They take the normal input path once.
func (t *tui) staleInput() {
	t.pasteDeadline = time.Time{}
	t.pasteHeld = 0
	t.pasteOff = true
	t.processInput()
	t.pasteOff = false
}

// takeOSCReply reports whether buf starts with a known OSC reply.
// A complete reply returns its kind (10, 11 or 52), its value and its length. A
// partial prefix returns started true and n 0, so the caller keeps buffering.
// A lone escape is left to the paste and prefix logic: it is not yet a reply.
func takeOSCReply(buf []byte) (kind int, value string, n int, started bool) {
	if len(buf) < 2 || buf[0] != 0x1b || buf[1] != ']' {
		return 0, "", 0, false
	}
	var prefix []byte
	for i, p := range oscReplies {
		switch {
		case bytes.HasPrefix(buf, p):
			prefix, kind = p, osKinds[i]
		case bytes.HasPrefix(p, buf):
			return 0, "", 0, true
		}
	}
	if prefix == nil {
		return 0, "", 0, false
	}
	rest := buf[len(prefix):]
	st := bytes.Index(rest, []byte("\x1b\\"))
	bel := bytes.IndexByte(rest, 0x07)
	if bel >= 0 && (st < 0 || bel < st) {
		return kind, string(rest[:bel]), len(prefix) + bel + 1, true
	}
	if st < 0 {
		return 0, "", 0, true
	}
	return kind, string(rest[:st]), len(prefix) + st + 2, true
}

// oscReplyAt is where the first complete OSC reply prefix starts, or
// -1. It lets the bulk input path stop before a reply that shares a read with
// a keystroke, so the reply is handled at the head on the next pass.
func oscReplyAt(buf []byte) int {
	at := -1
	for _, p := range oscReplies {
		if i := bytes.Index(buf, p); i >= 0 && (at < 0 || i < at) {
			at = i
		}
	}
	return at
}

// oscReplyTail is where a proper, non-empty prefix of a known OSC reply starts
// and runs to the end of buf, or -1. It lets the bulk path keep a reply that
// is still arriving after a keystroke instead of forwarding it to a pane.
func oscReplyTail(buf []byte) int {
	for i := 0; i < len(buf); i++ {
		if buf[i] != 0x1b {
			continue
		}
		tail := buf[i:]
		for _, p := range oscReplies {
			if len(tail) < len(p) && bytes.HasPrefix(p, tail) {
				return i
			}
		}
	}
	return -1
}

// noteOSCReply records a reply and sends the pair once both are known, or
// the one that arrived after a short grace so the two coalesce.
func (t *tui) noteOSCReply(kind int, value string) {
	if kind == 52 {
		// The clipboard reply carries no tui state: it settles the
		// package-level clipboard mode.
		noteClipReply()
		return
	}
	switch kind {
	case 10:
		t.termFG = value
	case 11:
		t.termBG = value
	}
	if t.termFG != "" && t.termBG != "" {
		t.sendTermColours()
		return
	}
	if t.termGrace.IsZero() {
		t.termGrace = time.Now()
	}
}

// sendTermColours sends the pair the client has, once per change. The server
// normalises the raw reply payloads.
func (t *tui) sendTermColours() {
	t.termGrace = time.Time{}
	if t.termFG == t.termSentFG && t.termBG == t.termSentBG {
		return
	}
	t.termSentFG, t.termSentBG = t.termFG, t.termBG
	if t.conn != nil {
		_ = t.conn.Send(wire.Msg{Type: "req", Action: "term-colours", FG: t.termFG, BG: t.termBG})
	}
}

// expireOSCReply sends the one reply that arrived once the grace for the
// second passes, and flushes a partial reply that stalled as ordinary input,
// exactly as expirePaste does. The deadline is the expiry instant, and it
// re-arms on every sighting of the partial, so a reply that trickles in piece
// by piece never flushes mid-flight; only one that goes quiet for a whole
// paste window does.
func (t *tui) expireOSCReply(now time.Time) bool {
	changed := false
	if !t.termGrace.IsZero() && now.Sub(t.termGrace) > termGrace {
		t.sendTermColours()
		changed = true
	}
	if t.termDeadline.IsZero() || !now.After(t.termDeadline) {
		return changed
	}
	t.termDeadline = time.Time{}
	t.termOff = true
	t.processInput()
	t.termOff = false
	return true
}

// forwardPaste sends a bracketed paste to the focused pane as one keys message.
// A paste closes any open menu, picker or scrollback first and disarms the
// prefix: its bytes are text for the pane, never dm commands. A paste into a
// one-line prompt is text for its draft: the prompt keeps the keyboard, the
// block edits the line, and no byte reaches a pane.
func (t *tui) forwardPaste(seq []byte) {
	t.pasteDeadline = time.Time{}
	t.pasteHeld = 0
	t.pending = false
	t.disarm()
	switch t.mode {
	case "rename":
		t.renamePaste(seq)
		return
	case "menu":
		t.closeMenu()
	case "layout":
		closeLayoutSwitcher(t)
	case "sessions":
		t.closePicker()
	case "scroll":
		t.exitScroll()
	case "search":
		t.searchPaste(seq)
		return
	default:
		t.mode = ""
	}
	focus := ""
	if t.snap != nil {
		focus = t.snap.Focus
	}
	_ = t.conn.Send(wire.Msg{Type: "keys", Keys: t.pasteKeys(seq, focus)})
}

// pasteKeys frames the paste only for the pane it is aimed at, and only when
// that pane asked for bracketed paste. A program that never asked, such as a
// line editor without 2004, reads the markers as keys and leaves their tail on
// the line: it gets the text alone.
func (t *tui) pasteKeys(seq []byte, pane string) []byte {
	if t.paneWantsPaste(pane) {
		return seq
	}
	if len(seq) < len(pasteStart)+len(pasteEnd) {
		return nil
	}
	return seq[len(pasteStart) : len(seq)-len(pasteEnd)]
}

// pasteBody strips the bracketed-paste framing from a block, so a prompt that
// takes the text never sees the markers. A block without the framing comes back
// whole.
func pasteBody(seq []byte) []byte {
	if len(seq) < len(pasteStart)+len(pasteEnd) {
		return seq
	}
	if !bytes.HasPrefix(seq, pasteStart) || !bytes.HasSuffix(seq, pasteEnd) {
		return seq
	}
	return seq[len(pasteStart) : len(seq)-len(pasteEnd)]
}

// paneWantsPaste reports whether a pane asked for bracketed paste. The pane's
// own terminal is the live answer: the client tracks the mode in every byte
// stream, and a restored screen carries it, so the dashboard's preview
// terminal answers for a pane outside the active window too. The snapshot's
// pane info covers a pane the client has no terminal for yet.
func (t *tui) paneWantsPaste(pane string) bool {
	if pane == "" {
		return false
	}
	if term := t.vts[pane]; term != nil {
		return term.Grid().Modes().BracketedPaste
	}
	if term := t.swVT[pane]; term != nil {
		return term.Grid().Modes().BracketedPaste
	}
	if p := t.paneByID(pane); p != nil {
		return p.Paste
	}
	return false
}
