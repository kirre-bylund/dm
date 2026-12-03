package client

import (
	"dm/internal/keymap"
	"dm/internal/transport"
	"dm/internal/wire"
	"strings"
	"time"
	"unicode"
)

func (t *tui) moveSel(step int) {
	if len(t.sessions) == 0 {
		return
	}
	t.sel = (t.sel + step + len(t.sessions)) % len(t.sessions)
	t.dirty = true
}
func (t *tui) pickSession() {
	if len(t.sessions) == 0 {
		t.closePicker()
		return
	}
	name := t.sessions[t.sel].Name
	t.closePicker()
	if name == t.session {
		return
	}
	t.switchTo = name
}
func (t *tui) openPicker() {
	sessions, err := transport.ListSessions()
	if err != nil {
		t.notify(err.Error())
		t.disarm()
		return
	}
	if len(sessions) == 0 {
		t.notify("no sessions")
		t.disarm()
		return
	}
	// The session list takes the desk, so the facts box stands down under it.
	t.takeDesk()
	t.sessions = sessions
	t.sel = 0
	for i, s := range sessions {
		if s.Name == t.session {
			t.sel = i
		}
	}
	t.mode = "sessions"
	t.armed = false
	t.dirty = true
}
func (t *tui) closePicker() {
	t.mode = ""
	t.inbuf = nil
	t.dirty = true
	t.openDeferredFloats()
}

// openRenamePrompt takes over input for the active workspace's label. The
// draft starts as the current name from the snapshot, and the prompt resolves
// the active workspace's id from the rail entries so the request targets the
// id. A workspace the snapshot does not list opens an empty draft; the prompt
// still opens.
func (t *tui) openRenamePrompt() {
	if t.snap == nil {
		t.disarm()
		return
	}
	id, current := "", ""
	for _, p := range t.snap.All {
		if p.WorkspaceName == t.snap.Workspace {
			id, current = p.Workspace, p.WorkspaceName
			break
		}
	}
	if id == "" {
		// A snapshot whose Workspace field carries the id still resolves it.
		for _, p := range t.snap.All {
			if p.Workspace == t.snap.Workspace {
				id, current = p.Workspace, p.WorkspaceName
				break
			}
		}
	}
	t.openRenamePromptFor("workspace", id, current)
}

// openProjectPrompt opens the project prompt for the active workspace.
func (t *tui) openProjectPrompt() {
	if t.snap == nil {
		t.disarm()
		return
	}
	id, project := "", ""
	for _, p := range t.snap.All {
		if p.WorkspaceName == t.snap.Workspace || p.Workspace == t.snap.Workspace {
			id, project = p.Workspace, p.Project
			break
		}
	}
	t.openRenamePromptFor("project", id, project)
}

// openRenamePromptFor takes over input for the named workspace, window or
// pane. The kind picks the action the prompt sends and the label it paints;
// the draft starts as the current name.
func (t *tui) openRenamePromptFor(kind, id, current string) {
	t.renameKind = kind
	t.renameID = id
	t.renameDraft.SetValue(current)
	t.mode = "rename"
	t.armed = false
	t.pending = false
	t.dirty = true
}

// closeRename drops the prompt and its draft, whatever it held. The answer and
// note prompts close back onto the ask float they were opened from, which is
// still up.
func (t *tui) closeRename() {
	kind := t.renameKind
	t.mode = ""
	t.renameDraft.SetValue("")
	t.renameID = ""
	t.renameKind = ""
	t.inbuf = nil
	t.pending = false
	t.dirty = true
	// A prompt opened from the shelf closes back onto it: the float still owns
	// the desk, and the keyboard must land on its member, not a tree pane. The
	// deferred ask keeps waiting either way, because a mode is what holds it
	// back.
	if t.shelf != nil && kind != askPromptKind && kind != askNoteKind {
		t.mode = "shelf"
	}
	if (kind == askPromptKind || kind == askNoteKind) && t.ask != nil {
		t.mode = "ask"
		t.askFit()
	}
	t.openDeferredFloats()
}

// submitRename sends the trimmed draft to the server and closes the prompt. An
// empty result cancels every kind but project: a workspace label is never
// blank, while an empty project clears the tag. The prompt closes first, so a
// refusal toast lands on the live picture.
func (t *tui) submitRename() {
	if t.snap == nil {
		t.closeRename()
		return
	}
	name := strings.TrimSpace(t.renameDraft.String())
	target := t.renameID
	kind := t.renameKind
	if kind == askPromptKind || kind == askNoteKind {
		// The draft is the question's custom answer or its note, not a name:
		// nothing goes on the wire here, the float's send does that.
		q := 0
		if t.ask != nil {
			q = t.ask.q
		}
		t.closeRename()
		if kind == askNoteKind {
			t.setAskNote(q, name)
			return
		}
		t.setAskText(q, name)
		return
	}
	action := "rename-workspace"
	switch kind {
	case "window":
		action = "rename-window"
	case "pane":
		action = "set-pane-name"
	case "project":
		action = "set-project"
	}
	t.closeRename()
	if name == "" && kind != "project" {
		return
	}
	if t.conn != nil {
		_ = t.conn.Send(wire.Msg{Type: "req", Action: action, Target: target, Name: name})
	}
}

// renamePaste puts a pasted block into the draft at the caret and leaves the
// prompt open. The markers are framing, and a name is one line: a line break or
// a tab in the block becomes one space, and every other control rune goes,
// because the server refuses a name that carries one.
func (t *tui) renamePaste(seq []byte) {
	out := make([]rune, 0, len(seq))
	gap := false
	for _, r := range string(pasteBody(seq)) {
		switch {
		case r == '\r' || r == '\n' || r == '\t':
			gap = true
		case unicode.IsControl(r):
			// A control rune is not name text.
		default:
			if gap && len(out) > 0 {
				out = append(out, ' ')
			}
			gap = false
			out = append(out, r)
		}
	}
	if len(out) == 0 {
		return
	}
	t.renameDraft.InsertString(string(out))
	t.dirty = true
}

// renameKey consumes one key while the rename prompt is open. No byte leaves
// the client: every key edits or ends the draft. A lone esc cancels at once; a
// longer escape sequence waits for the rest, and an unbound one is dropped
// without cancelling, so Delete keeps a half-typed name. It returns false when
// it needs more bytes for an escape sequence or a multi-byte rune.
func (t *tui) renameKey() bool {
	if len(t.inbuf) == 0 {
		return true
	}
	action, n, state := t.km().Match("rename", t.inbuf)
	if state == keymap.Match && escapeRun(t.inbuf) > n {
		// The match covered only the head of an escape sequence. The
		// sequence as a whole is unbound, and an unbound escape is not text:
		// Delete, Home and ctrl+left must not cancel the prompt the way the
		// one-byte esc binding would and discard a half-typed name.
		state = keymap.NoMatch
	}
	switch state {
	case keymap.Partial:
		if len(t.inbuf) == 1 {
			// A lone esc cancels at once: the prompt never waits for the
			// rest of an escape sequence. An arrow key fed byte by byte
			// cancels on its first byte too, as it always has.
			t.inbuf = t.inbuf[1:]
			t.pending = false
			t.closeRename()
			return true
		}
		// A longer partial is the head of a sequence such as Delete, and it
		// waits for the rest instead of cancelling on its first bytes. A
		// stall expires to close, the way a pending escape resolves in
		// every overlay.
		if !t.pending {
			t.pending = true
			t.escAt = time.Now()
		}
		return false
	case keymap.Match:
		t.inbuf = append([]byte(nil), t.inbuf[n:]...)
		t.pending = false
		switch action {
		case "cancel":
			t.closeRename()
		case "submit":
			t.submitRename()
		case "backspace":
			t.renameDraft.Backspace()
			t.dirty = true
		case "delete-word":
			t.renameDraft.DeleteWord()
			t.dirty = true
		case "clear":
			// The key clears the whole name, not the tail the caret sits
			// before.
			t.renameDraft.SetValue("")
			t.dirty = true
		default:
			// The arrows cancel as they always have.
			t.closeRename()
		}
		return true
	}
	// No match. An escape sequence is not text: drop it whole.
	if n := escapeRun(t.inbuf); n > 1 {
		t.inbuf = append([]byte(nil), t.inbuf[n:]...)
		t.pending = false
		return true
	}
	r, size, ok, wait := textRune(t.inbuf)
	if wait {
		// A multi-byte rune is still arriving. The expiry closes on a
		// stall, as it does for a pending escape.
		if !t.pending {
			t.pending = true
			t.escAt = time.Now()
		}
		return false
	}
	t.inbuf = append([]byte(nil), t.inbuf[size:]...)
	t.pending = false
	if ok {
		t.renameDraft.InsertRune(r)
		t.dirty = true
	}
	return true
}
