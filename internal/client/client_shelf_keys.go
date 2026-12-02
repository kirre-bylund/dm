package client

// The shelf's keys: the prefix the client keeps for itself and the actions it
// names, and the paste that goes to the active member whole.

import (
	"bytes"
	"fmt"
	"time"

	"dm/internal/keymap"
	"dm/internal/rail"
	"dm/internal/wire"
)

// shelfKey consumes one read in shelf mode. The prefix is the only byte the
// client keeps for itself: with it, F closes the shelf, n and p move the active
// member and G pops it. Every other byte is the active member's own input and
// goes to it whole.
func (t *tui) shelfKey() bool {
	sv := t.shelf
	if sv == nil {
		return true
	}
	prefix := t.km().PrefixBytes()
	if len(prefix) == 0 || !bytes.HasPrefix(t.inbuf, prefix) {
		keys := append([]byte(nil), t.inbuf...)
		t.inbuf = t.inbuf[:0]
		t.pending = false
		if t.conn != nil && sv.active != "" {
			_ = t.conn.Send(wire.Msg{Type: "keys", Target: sv.active, Keys: keys})
		}
		return true
	}
	rest := t.inbuf[len(prefix):]
	if len(rest) == 0 {
		// The chord key is still arriving. The prefix stays in the buffer so
		// the next read still reads as a chord; a prefix that never finishes
		// expires and is dropped, leaving the shelf up.
		if !t.pending {
			t.pending = true
			t.escAt = time.Now()
		}
		return false
	}
	action, n, state := t.km().Match("main", rest)
	if state == keymap.Match && escapeRun(rest) > n {
		// The match covered only the head of one escape sequence, so the key as
		// a whole has no binding: alt+x must not run the esc action and leave
		// its tail for the member. armedKey treats it the same way.
		state = keymap.NoMatch
	}
	switch state {
	case keymap.Partial:
		// The chord key is still arriving; the buffer keeps the prefix so the
		// rest of the sequence still matches against it.
		if !t.pending {
			t.pending = true
			t.escAt = time.Now()
		}
		return false
	case keymap.Match:
		t.inbuf = append([]byte(nil), rest[n:]...)
		t.pending = false
		t.shelfAction(action)
		return true
	}
	// The prefix is the chrome's byte, so an unbound chord is spent here and
	// nothing reaches the member. The whole key goes, not one byte: the tail of
	// an escape sequence such as alt+x would otherwise arrive as typed input.
	cut := escapeRun(rest)
	if cut < 1 {
		cut = 1
	}
	chord := string(rest[:cut])
	t.inbuf = append([]byte(nil), rest[cut:]...)
	t.pending = false
	t.notify(fmt.Sprintf("no shelf binding for %q", chord))
	return true
}

// shelfAction runs the one action a shelf chord named. Anything else withdraws
// the chord without touching the member's screen.
func (t *tui) shelfAction(action string) {
	switch action {
	case "toggle-shelf":
		t.closeShelfFloat()
	case "pop-pane":
		t.popShelf()
	case "next-pane":
		t.moveShelf(1)
	case "prev-pane":
		t.moveShelf(-1)
	case "reload":
		// A size or placement change is what the operator wants to see now,
		// so the config key works with the box up. reload refits the shelf.
		if err := t.reload(); err != nil {
			t.configFailed()
		}
	default:
		t.notify(action + " is not a shelf key")
	}
}

// moveShelf moves the shelf's active member by step and summons it. The server
// owns the index: the client asks it to focus the member it wants, and the
// snapshot that comes back names it.
func (t *tui) moveShelf(step int) {
	if t.conn == nil || t.snap == nil {
		return
	}
	members := rail.ShelfPanes(t.snap)
	if len(members) < 2 {
		return
	}
	at := shelfActiveIndex(t.snap, members)
	next := members[(at+step+len(members))%len(members)]
	t.focusShelfMember(next.ID)
}

// popShelf puts the active member back in the layout and closes the float. The
// server splits the focused pane to the right with it and focuses it.
func (t *tui) popShelf() {
	sv := t.shelf
	if sv == nil || t.conn == nil || sv.active == "" {
		return
	}
	id := sv.active
	t.closeShelfFloat()
	_ = t.conn.Send(wire.Msg{Type: "req", Action: "pop-pane", Target: id})
	t.disarm()
}

// shelfPaste sends a pasted block to the active member, framed only when that
// pane asked for bracketed paste.
func (t *tui) shelfPaste(seq []byte) {
	sv := t.shelf
	if sv == nil || t.conn == nil || sv.active == "" {
		return
	}
	keys := t.pasteKeys(seq, sv.active)
	if len(keys) == 0 {
		return
	}
	_ = t.conn.Send(wire.Msg{Type: "keys", Target: sv.active, Keys: keys})
}

// focusShelfMember asks the server to make id the shelf's active member. The
// server owns the index, so the snapshot that comes back names it. The ask goes
// out even for the member the client already shows: the client's copy lags the
// server, and the server is the one that decides.
func (t *tui) focusShelfMember(id string) {
	if t.conn == nil || id == "" {
		return
	}
	_ = t.conn.Send(wire.Msg{Type: "req", Action: "focus", Target: id})
}

// renameShelfMember opens the pane rename prompt for a shelf member. A
// shelved pane is in no tree, so the prompt is the only way to label what it
// holds from the shelf's own surfaces.
func (t *tui) renameShelfMember(id string) {
	if id == "" {
		return
	}
	name := ""
	if p := t.paneByID(id); p != nil {
		name = p.Name
	}
	t.openRenamePromptFor("pane", id, name)
}
