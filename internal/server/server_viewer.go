package server

import (
	"errors"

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
