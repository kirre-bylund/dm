package server

import (
	"errors"

	"dm/internal/layout"
	"dm/internal/wire"
)

// The viewer role is a subscription, not an attachment. This file holds what
// the role forbids: a viewer reads the session and never sizes it, never moves
// its layout and, without input rights, never changes what a program sees. Each
// refusal is one reply line naming the role and the way out, so a renderer's
// operator reads an answer rather than a silence.

// The one line a viewer reads when its role refuses what it asked for.
const (
	refuseViewerSize = "viewer refused the pane size claim: a viewer does not size the session, " +
		"attach as the sizing client"
	// refuseViewerScreen is the bare resize: the client's own screen, which
	// sizes the session for every other role.
	refuseViewerScreen = "viewer refused the resize: a viewer does not size the session, " +
		"attach as the sizing client"
	refuseViewerKeys = "viewer refused the keys: a read-only viewer may not type, " +
		"attach with input rights"
	refuseViewerInput = "viewer refused the request: a read-only viewer may not send input, " +
		"attach with input rights"
	refuseViewerLayout = "viewer refused the request: a viewer does not change the layout, " +
		"it stays with the sizing client and the CLI"
	// refuseRoleUnknown keeps a mistyped role from becoming a sizing client:
	// an unknown role would otherwise size the session as the empty one does.
	refuseRoleUnknown = "role refused: empty is the sizing client, " + wire.RoleViewer + " is a subscription"
	// refuseRoleChange keeps a conn's role fixed, so a sizing client cannot
	// re-attach as a viewer and hold a claim the role no longer allows.
	refuseRoleChange = "role refused: the role is fixed for the connection, reconnect to change it"
)

// viewerReads are the request actions a viewer may run: the reads, the pictures
// and the subscriptions. Reading a session is the whole role, so a viewer keeps
// the operator's read surface.
var viewerReads = map[string]bool{
	"ping": true, "list": true, "ls": true, "layout": true, "web-info": true,
	"read": true, "screen": true, "history": true, "yank": true,
	"replay": true, "status": true, "plugin-list": true,
	"list-workspaces": true, "list-panes": true, "pane": true,
	"msg-list": true, "msg-wait": true, "msg-sub": true,
	"msg-watchers": true, "msg-schema": true,
	"secret-list": true, "ask-list": true, "ask-await": true,
	"form-list": true, "form-await": true,
}

// viewerInputs are the request actions that change what a program sees: the
// keys, the typed text, the secret typed into a pane, the focus, and the answer
// to a question. A viewer runs them only when its attach frame gave it input
// rights.
var viewerInputs = map[string]bool{
	"keys": true, "write-to": true, "exec": true, "secret-type": true,
	"focus": true, "focus-dir": true, "next-pane": true, "prev-pane": true,
	"ask-answer": true, "form-answer": true,
}

// refuseViewer answers a frame the viewer role does not allow: one reply line
// naming the role, and nothing else changes. The caller holds no lock.
func (s *server) refuseViewer(cl *client, m wire.Msg, line string) {
	s.reply(cl, m, nil, errors.New(line))
}

// viewerReqRefused answers a request action the viewer role does not allow and
// reports whether it was refused. The default is refusal: an action no list
// names is not run by a viewer, so a new request action cannot quietly hand one
// the layout or the session's size.
func (s *server) viewerReqRefused(cl *client, m wire.Msg) bool {
	if viewerReads[m.Action] {
		return false
	}
	if viewerInputs[m.Action] {
		if cl.input {
			return false
		}
		s.refuseViewer(cl, m, refuseViewerInput)
		return true
	}
	s.refuseViewer(cl, m, refuseViewerLayout)
	return true
}

// viewerAttachRefused answers an attach frame whose role the server cannot take
// and reports whether it was refused. Only two roles exist, the empty one and
// RoleViewer, and a conn keeps the role its first attach frame gave it.
func (s *server) viewerAttachRefused(cl *client, m wire.Msg) bool {
	if m.Role != "" && m.Role != wire.RoleViewer {
		s.refuseViewer(cl, m, refuseRoleUnknown)
		return true
	}
	if cl.attached && m.Role != cl.role {
		s.refuseViewer(cl, m, refuseRoleChange)
		return true
	}
	return false
}

// Pane coverage

// A viewer's pane lane is per pane and in order: the screen first, then the
// bytes. This section keeps that promise for every pane the session holds, not
// only the active window's, and for a pane created after the subscription
// started. A picture fetch dials the pane, so it never runs under s.mu: a
// wedged pane stalls neither the session nor a broadcast, and a failed fetch
// costs nothing but the next byte's retry.

// screenFetch is one picture fetch in flight for a viewer and a pane. done
// closes once the fetch has queued the screen and the bytes that waited on it.
type screenFetch struct {
	done chan struct{}
	// changed reports that the picture moved a pane's alt, mouse or paste
	// mode, so the attach sends a fresh snapshot. It is written under s.mu
	// before done closes.
	changed bool
}

// sessionPaneIDsLocked lists every pane in the session, every workspace and
// every window, in layout order. The shelf is not here: a shelved pane has no
// rect and no window to draw it in. The caller holds s.mu.
func (s *server) sessionPaneIDsLocked() []string {
	var ids []string
	for _, ws := range s.st.Workspaces {
		for _, w := range ws.Windows {
			ids = append(ids, layout.AllPanes(w.Root)...)
		}
	}
	return ids
}

// subscribeScreens gives a viewer its picture for every id it does not hold
// one for, and waits for the fetches it started, so the burst ends with the
// whole session drawn. The fetches run concurrently and off s.mu. It reports
// whether a picture moved a pane's modes.
func (s *server) subscribeScreens(cl *client, ids []string) (changed bool) {
	s.mu.Lock()
	fetches := make([]*screenFetch, 0, len(ids))
	for _, id := range ids {
		if cl.screens[id] {
			continue
		}
		fetches = append(fetches, s.ensureScreenLocked(cl, id))
	}
	s.mu.Unlock()
	for _, f := range fetches {
		<-f.done
		s.mu.Lock()
		if f.changed {
			changed = true
		}
		s.mu.Unlock()
	}
	return changed
}

// ensureScreenLocked starts one picture fetch for a viewer and a pane, or
// returns the one already in flight, so every byte that arrives during the
// dial waits on the same picture. The caller holds s.mu.
func (s *server) ensureScreenLocked(cl *client, id string) *screenFetch {
	if cl.screens == nil {
		cl.screens = map[string]bool{}
	}
	if cl.fetching == nil {
		cl.fetching = map[string]*screenFetch{}
	}
	if f := cl.fetching[id]; f != nil {
		return f
	}
	f := &screenFetch{done: make(chan struct{})}
	cl.fetching[id] = f
	go s.fetchScreen(cl, id, f)
	return f
}

// fetchScreen asks the pane for its screen without holding s.mu, then queues
// the screen and, in one locked step, every byte that waited on it: the VT
// takes the picture before any output and no byte jumps the queue. A fetch
// that fails leaves the pane unserved and its bytes waiting, so the next byte
// for that pane retries it. The caller's frames for a closed viewer go
// nowhere; its writer has already stopped.
func (s *server) fetchScreen(cl *client, id string, f *screenFetch) {
	ps := readPaneScreen(s.st, id)
	s.mu.Lock()
	delete(cl.fetching, id)
	f.changed = s.notePaneModesLocked(id, ps)
	if ps.ok && cl.deliver(wire.Msg{Type: "screen", Target: id, VTSnap: ps.snap}) {
		cl.screens[id] = true
		for _, data := range cl.pending[id] {
			cl.pendingBytes -= len(data)
			cl.deliver(wire.Msg{Type: "bytes", Target: id, Data: data})
		}
		delete(cl.pending, id)
	}
	close(f.done)
	s.mu.Unlock()
}

// broadcastBytes hands one pane's output to every client. A sizing client
// takes it as it always has. A viewer takes it only once it holds the pane's
// screen: the bytes wait on the picture, whole and in order, and one fetch
// queues the screen in front of them. The fetch dials off s.mu.
func (s *server) broadcastBytes(id string, data []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for cl := range s.clients {
		if cl.role != wire.RoleViewer || cl.screens[id] {
			cl.deliver(wire.Msg{Type: "bytes", Target: id, Data: data})
			continue
		}
		s.waitByteLocked(cl, id, data)
		s.ensureScreenLocked(cl, id)
	}
}

// waitByteLocked queues a frame that arrived before its pane's screen, within
// the stream's bound. Past that bound the waited bytes go and the client owes
// itself a repair: a viewer is dropped or resynced, never waited for, and none
// of this queues without bound. The caller holds s.mu.
func (s *server) waitByteLocked(cl *client, id string, data []byte) {
	if cl.pending == nil {
		cl.pending = map[string][][]byte{}
	}
	cl.pending[id] = append(cl.pending[id], data)
	cl.pendingBytes += len(data)
	if cl.pendingBytes <= outboundBytes {
		return
	}
	for pid, frames := range cl.pending {
		for _, f := range frames {
			cl.pendingBytes -= len(f)
		}
		delete(cl.pending, pid)
	}
	// The repair flag lives under the client's own lock, as every writer
	// read of it does.
	cl.mu.Lock()
	cl.armResyncLocked()
	cl.mu.Unlock()
}

// markScreensLocked records that every viewer holds a screen for the pane the
// frame was for, unless output for that pane is still waiting for a picture:
// those bytes must not be jumped by a later frame, so the fetch that flushes
// them is what marks the pane served. The caller holds s.mu.
func (s *server) markScreensLocked(id string) {
	for cl := range s.clients {
		if cl.role != wire.RoleViewer || len(cl.pending[id]) > 0 {
			continue
		}
		if cl.screens == nil {
			cl.screens = map[string]bool{}
		}
		cl.screens[id] = true
	}
}

// resetScreensLocked drops a viewer's picture set, so a repair re-fetches
// every pane and the output the overflow took does not resurface. A fetch
// already in flight still lands: its picture is newer than the reset. The
// caller holds s.mu.
func (cl *client) resetScreensLocked() {
	cl.screens = nil
	cl.pending = nil
	cl.pendingBytes = 0
}
