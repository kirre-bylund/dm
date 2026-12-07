package client

import (
	"fmt"
	"strconv"
	"strings"

	"dm/internal/layout"
	"dm/internal/vt"
	"dm/internal/wire"
)

type mouseEvent struct {
	btn     int
	x, y    int
	release bool
	raw     []byte
}

// paneMouseIn rewrites an SGR mouse event for the program in the rect: the
// program sees its own screen, so the point must be relative to the rect the
// pane or float is drawn in. An absolute point names a cell the program does
// not have, and it drops the wheel and the click. A point outside the rect
// clamps to its nearest edge, so a press on the border still lands on the app.
// A rect with no area cannot map a point, and the bytes go through unchanged.
func paneMouseIn(r layout.Rect, ev mouseEvent) []byte {
	if r.W < 1 || r.H < 1 {
		return ev.raw
	}
	x := clampCell(ev.x-1-r.X, r.W)
	y := clampCell(ev.y-1-r.Y, r.H)
	return sgrMouse(ev.btn, x+1, y+1, ev.release)
}

// clampCell folds a content-relative cell into 0..size-1.
func clampCell(v, size int) int {
	if v < 0 {
		return 0
	}
	if v >= size {
		return size - 1
	}
	return v
}

// sgrMouse encodes one SGR mouse event. It is the encoding dm asks the
// terminal for, and the one a pane program gets: a pane's VT keeps no other.
func sgrMouse(btn, x, y int, release bool) []byte {
	end := byte('M')
	if release {
		end = 'm'
	}
	return fmt.Appendf(nil, "\x1b[<%d;%d;%d%c", btn, x, y, end)
}

// parseMouse reads an SGR mouse sequence: ESC [ < b ; x ; y M|m. n is the bytes
// consumed; n == 0 means the sequence is still incomplete.
func parseMouse(b []byte) (ev mouseEvent, n int, ok bool) {
	if len(b) < 3 || b[0] != 0x1b || b[1] != '[' || b[2] != '<' {
		return ev, -1, false
	}
	end := -1
	for i := 3; i < len(b) && i < 48; i++ {
		if b[i] == 'M' || b[i] == 'm' {
			end = i
			break
		}
		if (b[i] < '0' || b[i] > '9') && b[i] != ';' {
			return ev, -1, false
		}
	}
	if end < 0 {
		return ev, 0, false
	}
	parts := strings.Split(string(b[3:end]), ";")
	if len(parts) != 3 {
		return ev, end + 1, false
	}
	btn, err1 := strconv.Atoi(parts[0])
	x, err2 := strconv.Atoi(parts[1])
	y, err3 := strconv.Atoi(parts[2])
	if err1 != nil || err2 != nil || err3 != nil {
		return ev, end + 1, false
	}
	ev = mouseEvent{btn: btn, x: x, y: y, release: b[end] == 'm', raw: append([]byte(nil), b[:end+1]...)}
	return ev, end + 1, true
}

// floatMouse forwards a mouse event to the float's command when the command
// asked for the mouse. The float's own terminal is the live answer: the client
// tracks the mode in the command's byte stream, the way a pane daemon answers
// for a pane. A command that never asked gets nothing, and the pointer stays
// the client's. Motion with no button is hover, and dm keeps it from apps that
// asked only for button tracking, so the float sees none either.
//
// The mux keeps the link gesture for itself first, the way it does over a pane
// that claimed the mouse: a ctrl+click on a URL opens it, and the release is
// swallowed so the command never sees a press without its release. A press that
// takes no link drops a swallow left armed, so one lost release cannot eat the
// release of the click after it.
func (t *tui) floatMouse(ev mouseEvent) {
	f := t.float
	if f == nil || t.conn == nil || !f.opened || f.exited {
		return
	}
	if !ev.release && ev.btn&32 == 0 {
		t.swallowRelease = false
	}
	if ev.release && ev.btn&3 == 0 && t.swallowRelease {
		t.swallowRelease = false
		return
	}
	// A ctrl+click on a URL is the mux's, taken before the command is offered
	// the press. A ctrl+click elsewhere falls through to the usual press.
	t.updateLinkHover(ev.x-1, ev.y-1, ev.btn&16 != 0)
	if u := t.linkURL(ev, ev.x-1, ev.y-1); u != "" {
		t.openURL(u)
		t.swallowRelease = true
		return
	}
	if f.vt.Grid().Modes().Mouse == vt.MouseOff {
		return
	}
	if ev.btn&32 != 0 && ev.btn&3 == 0 {
		return
	}
	// The command sees its own screen, so the point maps into the float's
	// rect, the way paneMouseIn maps a point into a pane's.
	_ = t.conn.Send(wire.Msg{
		Type: "keys", Target: f.id,
		Keys: paneMouseIn(f.float.Rect, ev),
	})
}

// floatPaste sends a bracketed paste to the float's command. The float's own
// terminal answers whether the command asked for bracketed paste: a command
// that did gets the markers, one that did not gets the text alone, the way
// pasteKeys frames a paste for a pane.
func (t *tui) floatPaste(seq []byte) {
	f := t.float
	if f == nil || t.conn == nil || !f.opened || f.exited {
		return
	}
	keys := seq
	if !f.vt.Grid().Modes().BracketedPaste {
		if len(seq) < len(pasteStart)+len(pasteEnd) {
			return
		}
		keys = seq[len(pasteStart) : len(seq)-len(pasteEnd)]
	}
	_ = t.conn.Send(wire.Msg{Type: "keys", Target: f.id, Keys: keys})
}
