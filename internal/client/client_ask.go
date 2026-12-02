package client

// The ask float: the questions an agent put to the reader on a pane, drawn as a
// floating pane over the desk. The store is the daemon's (internal/ask) and the
// list rides every snapshot, so the client paints what session state already
// carries and writes nothing back but the reader's answer.
//
// The float opens by itself on the focused pane's open ask and closes when the
// ask is answered or gone. A pane that is not focused gets a rail badge:
// the daemon moves the focus when an ask opens, and this client still refuses
// to paint a question over a window the reader is not in.

import (
	"bytes"

	"dm/internal/layout"
	"dm/internal/panel"
	"dm/internal/wire"
)

// askFloatID is the float's id in the client's float stack.
const askFloatID = "ask"

// The answer prompt's kind: the client's input prompt, opened by "t" or by the
// "Type something." row, carries this kind so its draft lands on the open
// question instead of a workspace.
const askPromptKind = "ask"

// askNoteKind is the same prompt carrying a note for the option under the
// cursor. Its draft lands on the question's answer item, so the daemon stores
// the note with the answer.
const askNoteKind = "ask-note"

const (
	// askWideMin is the narrowest float that carries the context column.
	// Below it the preview sits under its option, one column.
	askWideMin = 90
	// askContextMin is the narrowest context column, and askQuestionMin the
	// narrowest option column. The context column is about 40% of the box
	// and never squeezes the options below askQuestionMin.
	askContextMin  = 30
	askQuestionMin = 24
	// askPreviewMax is the narrow layout's preview block at its smallest. The
	// float's floor can give it more rows; a longer preview ends on a count of
	// the rows it hid.
	askPreviewMax = 5
)

// askView is the open ask float: the listed ask it shows, the cursor and the
// answers so far, and the float that draws them.
type askView struct {
	id   string
	pane string
	ask  wire.Ask

	// q is the question on screen. sel is that question's cursor over its
	// choices: an option index, or the trailing typed row on a single-select
	// question.
	q   int
	sel []int
	// pick is a single-select question's chosen option, -1 while it has none.
	// multi is a multi-select question's picks, one flag per option. texts is
	// the custom answer typed for a question, space or option alike.
	pick  []int
	multi [][]bool
	texts []string
	// notes is the note carried on each question's answer item, and noteRow
	// the option it is drawn under, -1 while the question has none.
	notes   []string
	noteRow []int

	// top is the first content row on screen, helpTop the first row of a
	// detail the pane scrolls to with J/K, and note the status row: an
	// answer in flight or a refusal's code.
	top     int
	helpTop int
	note    string
	// minRows is the fewest interior rows the float reserves, cols the widest
	// it may stand and split the share of that width the detail column takes,
	// from the config's ask-rows, ask-cols and ask-split. The detail fills
	// whatever the floor leaves.
	minRows int
	cols    int
	split   int
	// pending is true once an answer is on the wire and no snapshot has
	// closed the ask yet, so a listed ask means the daemon took it.
	pending bool
	// readOnly hides notes, send and decline: a read-only session never
	// answers.
	readOnly bool
	// float draws the view.
	float *panel.FloatingPane
}

// onScreen reports whether a pane is drawn in the active window. A pane of
// another window still lists its ask in the snapshot, and the rail carries the
// badge, but the desk should not paint a question over work the reader is in
// the middle of.
func onScreen(snap *wire.Snapshot, pane string) bool {
	if snap == nil || pane == "" {
		return false
	}
	for i := range snap.Panes {
		if snap.Panes[i].ID == pane {
			return true
		}
	}
	return false
}

// askOnPane returns the ask the snapshot lists on pane, nil when the pane has
// none. The list is oldest first, so a pane with two questions shows the first.
func askOnPane(snap *wire.Snapshot, pane string) *wire.Ask {
	if snap == nil || pane == "" {
		return nil
	}
	for i := range snap.Ask {
		if snap.Ask[i].Pane == pane {
			return &snap.Ask[i]
		}
	}
	return nil
}

// syncAsk opens the float on the focused pane's ask, refreshes the one it
// shows, and closes it when the ask is answered, gone or no longer focused. It
// defers while another overlay owns the keyboard: the float opens when that
// overlay closes, so a question never yanks the desk out from under the reader.
func (t *tui) syncAsk() {
	if t.snap == nil {
		return
	}
	a := askOnPane(t.snap, t.snap.Focus)
	if a != nil && !onScreen(t.snap, a.Pane) {
		// The question belongs to a pane of another window. The rail badge
		// names it and a jump from the rail focuses it; a float over a window
		// the reader is not looking at is a surprise, not a prompt.
		a = nil
	}
	if t.ask == nil {
		if a == nil || a.ID == t.askClosed || a.ID == t.askHidden {
			t.askDeferred = false
			return
		}
		if t.overlayBusy() {
			// Another overlay owns the keys. The tick opens the float once it
			// is gone.
			t.askDeferred = true
			return
		}
		t.askDeferred = false
		t.openAskFloat(a)
		return
	}
	if a == nil || a.ID != t.ask.id || t.ask.pending {
		// Gone, closed, or answered behind the float's back: a listed ask the
		// client already answered still carries no answer in the snapshot, so
		// its presence after a send is the daemon's verdict.
		t.closeAskFloat()
		return
	}
	if a.ID == t.askHidden {
		// The reader put the question out of the way. The view keeps its
		// picks and its cursor, so the toggle brings the same form back.
		t.ask.ask = *a
		return
	}
	t.ask.ask = *a
	t.ask.minRows = t.km().AskRows()
	t.ask.cols = t.km().AskCols()
	t.ask.split = t.km().AskSplit()
	t.ask.fit(t.snap, t.theme())
	t.dirty = true
}

// openDeferredFloats opens the ask and the form an overlay held back, once no
// overlay is up. Both wait on the same tick: the ask first, because it is the
// older surface and a form that arrived behind it waits one more moment.
func (t *tui) openDeferredFloats() {
	if t.overlayBusy() {
		return
	}
	if t.askDeferred {
		t.syncAsk()
	}
	t.openDeferredForm()
}

// openDeferredForm opens a form an overlay held back, once no overlay is up. It
// is called wherever the desk gets its keys back, so a form that arrived behind
// the ask float opens when that float leaves.
func (t *tui) openDeferredForm() {
	if t.formDeferred && !t.overlayBusy() {
		t.syncForm()
	}
}

// overlayBusy reports whether an overlay other than the ask float owns the
// keyboard: a mode, the switcher in either shape, or the command palette. The
// ask float waits for it instead of painting over a desk the reader is using.
func (t *tui) overlayBusy() bool {
	return t.mode != "" || t.sw != nil || t.cp != nil
}

// openAskFloat puts the float on the desk and gives it the keyboard.
func (t *tui) openAskFloat(a *wire.Ask) {
	v := &askView{
		id: a.ID, pane: a.Pane, ask: *a, readOnly: t.readOnly,
		minRows: t.km().AskRows(), cols: t.km().AskCols(), split: t.km().AskSplit(),
	}
	v.reset()
	v.float = &panel.FloatingPane{ID: askFloatID, Active: true}
	v.float.Paint = func(b *bytes.Buffer, r layout.Rect) { v.paint(b, r, t.theme()) }
	t.ask = v
	t.AddFloatingPane(v.float)
	t.mode = "ask"
	t.armed = false
	t.inbuf = nil
	t.pending = false
	v.fit(t.snap, t.theme())
	t.dirty = true
}

// closeAskFloat takes the float down and gives the keyboard back to the panes.
// A prompt opened from the float closes with it.
func (t *tui) closeAskFloat() {
	// The answer and note prompts close with the float. They run first and
	// find no view, so they leave mode empty instead of handing the keys back
	// to an ask that is gone.
	if t.mode == "rename" && (t.renameKind == askPromptKind || t.renameKind == askNoteKind) {
		t.ask = nil
		t.closeRename()
	}
	t.RemoveFloatingPane(askFloatID)
	if t.ask != nil && t.askHidden == t.ask.id {
		t.askHidden = ""
	}
	t.ask = nil
	t.askDeferred = false
	t.mode = ""
	// The close key stays in the buffer while the pending timer waits. Drop
	// the whole buffer, so a later keypress cannot forward a stray escape to
	// a pane.
	t.inbuf = nil
	t.pending = false
	t.dirty = true
	t.openDeferredForm()
}

// barAskOf is the question the status strip pins: the focused pane's open ask
// while its float is out of the way, and the oldest question the store lists on
// another pane when the desk has none. The box is louder than any chip when it
// is up, and the rail badge names an ask on another pane, so the strip carries
// the case neither covers: a question that arrived while the reader stood
// elsewhere, or one they put away.
func (t *tui) barAskOf() barAsk {
	if t.ask != nil && t.askHidden != t.ask.id {
		// The box is up and owns the keys: a chip would name a question the
		// strip's own key cannot reach.
		return barAsk{}
	}
	a := t.waitingAsk()
	if a == nil {
		return barAsk{}
	}
	index := 1
	if t.ask != nil && t.ask.id == a.ID {
		index = t.ask.q + 1
	}
	key := "A"
	if km := t.km(); km != nil {
		if k := km.Key("main", "toggle-ask"); k != "" {
			key = k
		}
	}
	return barAsk{pane: a.Pane, index: index, total: len(a.Questions), key: key}
}

// waitingAsk is the question the desk is not showing, the one the strip names
// and the toggle key reaches: the focused pane's own ask first, then the oldest
// question any other pane holds. A dismissed ask stays dismissed. Both callers
// run with no float on screen, so the ask whose box is up never reaches here.
func (t *tui) waitingAsk() *wire.Ask {
	if t.snap == nil {
		return nil
	}
	if a := askOnPane(t.snap, t.snap.Focus); a != nil && a.ID != t.askClosed {
		return a
	}
	for i := range t.snap.Ask {
		if a := &t.snap.Ask[i]; a.ID != t.askClosed {
			return a
		}
	}
	return nil
}

// jumpToAsk asks the server for the focus of the pane a waiting question sits
// on. One request is the whole jump: the focus arrives in the snapshot that
// follows, and that snapshot opens the float on it.
func (t *tui) jumpToAsk() {
	a := t.waitingAsk()
	if a == nil || t.conn == nil {
		return
	}
	t.askHidden = ""
	_ = t.conn.Send(wire.Msg{Type: "req", Action: "focus", Target: a.Pane})
	t.dirty = true
}

// toggleAsk puts the question float away, or brings it back. Hiding keeps the
// view, so the picks and the cursor survive, and leaves the desk to the reader:
// the pane takes the keys again, so they can scroll back and reread what the
// question is about. The pane keeps its rail badge while the ask is hidden.
func (t *tui) toggleAsk() {
	// A hidden view is still t.ask, so the hidden mark is what tells the two
	// states apart.
	if t.ask != nil && t.askHidden != t.ask.id {
		t.hideAsk()
		return
	}
	t.showAsk()
}

// hideAsk takes the float off the desk without dropping the ask. Nothing
// reached the store when it appeared, so nothing has to be undone here.
func (t *tui) hideAsk() {
	if t.ask == nil {
		return
	}
	t.askHidden = t.ask.id
	t.RemoveFloatingPane(askFloatID)
	t.askDeferred = false
	t.mode = ""
	// The key that hid it may still be arriving as one sequence: drop the
	// buffer so it cannot leak a byte into the pane.
	t.inbuf = nil
	t.pending = false
	t.dirty = true
	t.openDeferredForm()
}

// showAsk puts a hidden ask back, or opens the focused pane's ask when the
// reader reaches for one that is not up. With no question the desk can put up
// where it stands, it reaches the oldest one waiting on another pane, so a
// question the reader was never handed is one keypress away. A settled ask never
// comes back.
func (t *tui) showAsk() {
	if t.snap == nil {
		return
	}
	a := askOnPane(t.snap, t.snap.Focus)
	if a == nil || a.ID == t.askClosed || !onScreen(t.snap, a.Pane) {
		t.jumpToAsk()
		return
	}
	if t.ask != nil && t.ask.id == a.ID {
		// The view survived the hide: put its float back and keep the picks.
		t.askHidden = ""
		t.ask.ask = *a
		t.AddFloatingPane(t.ask.float)
		t.mode = "ask"
		t.armed = false
		t.inbuf = nil
		t.pending = false
		t.ask.fit(t.snap, t.theme())
		t.dirty = true
		return
	}
	t.askHidden = ""
	t.openAskFloat(a)
}
