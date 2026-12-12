package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"dm/internal/wire"
)

// reqRead answers the read action.
func (s *server) reqRead(cl *client, m wire.Msg) {
	got, err := s.paneLines(m.Target)
	if err != nil {
		s.reply(cl, m, nil, err)
		return
	}
	s.reply(cl, m, map[string]any{"lines": got.Lines, "status": got.Status, "alt": got.Alt}, nil)
}

// reqScreen answers the screen action.
func (s *server) reqScreen(cl *client, m wire.Msg) {
	// One pane's visible screen, on request. A client that previews a pane
	// outside the active window has no bytes stream for it, so the screen
	// is the only way to paint the pane live. The reply is the pane's own
	// frame, forwarded as the replay case forwards its ring.
	s.mu.Lock()
	pc := s.panes[m.Target]
	recs := cl.recs
	s.mu.Unlock()
	if recs {
		// A client on the record lane draws from records: a picture is the
		// same content in the pane's own width, and it is not sent to one.
		// The request is refused rather than answered OK over a frame that
		// never ships.
		s.reply(cl, m, nil, errRecordLaneScreen)
		return
	}
	if pc == nil {
		s.reply(cl, m, nil, fmt.Errorf("no pane %q", m.Target))
		return
	}
	got, err := paneRequest(s.st, m.Target, wire.Msg{Type: "req", Action: "screen"})
	if err != nil {
		s.reply(cl, m, nil, err)
		return
	}
	if got.VTSnap == nil {
		s.reply(cl, m, nil, fmt.Errorf("pane %q sent no screen", m.Target))
		return
	}
	s.sendPicture(cl, wire.Msg{Type: "screen", Target: m.Target, VTSnap: got.VTSnap, Res: got.Res},
		m, map[string]any{"pane": m.Target})
}

// reqRecordSub answers the record-sub action.
func (s *server) reqRecordSub(cl *client, m wire.Msg) {
	// The pane's content as records, relayed on the socket the client
	// already holds. The server keeps one record subscription per pane for
	// every client that asked, so a viewer reads records without ever
	// dialling a pane socket. It reads content and changes nothing. A
	// request that names a pane arms that pane alone: a renderer that draws
	// one pane costs the others no emitter.
	s.mu.Lock()
	already, err := s.recordSubLocked(cl, m.Target)
	panes := len(cl.recPanes)
	s.mu.Unlock()
	if err != nil {
		s.reply(cl, m, nil, err)
		return
	}
	s.reply(cl, m, map[string]any{"panes": panes, "subscribed": !already}, nil)
}

// reqHistory answers the history action.
func (s *server) reqHistory(cl *client, m wire.Msg) {
	lines, err := s.paneHistory(m.Target, m.Count)
	if err != nil {
		s.reply(cl, m, nil, err)
		return
	}
	s.reply(cl, m, map[string]any{"lines": lines}, nil)
}

// reqFloatOpen answers the float-open action.
func (s *server) reqFloatOpen(cl *client, m wire.Msg) {
	// The request opens a floating command on a pane's folder. The client
	// picks the id and the size; the server supplies the folder. A request
	// may carry its own command and label, and those run instead of the
	// config's diff-command. The dashboard diff key sends neither and gets
	// the diff command as always.
	if m.Float == "" {
		s.reply(cl, m, nil, fmt.Errorf("float-open needs a float id"))
		return
	}
	var req struct {
		Command *string `json:"command"`
		Label   *string `json:"label"`
	}
	if len(m.Res) > 0 {
		if err := json.Unmarshal(m.Res, &req); err != nil {
			s.reply(cl, m, nil, fmt.Errorf("float-open: %w", err))
			return
		}
	}
	cwd := s.liveCwd(m.Target)
	if cwd == "" {
		s.reply(cl, m, nil, fmt.Errorf("pane %s has no working directory", m.Target))
		return
	}
	command := ""
	if req.Command != nil {
		command = *req.Command
		if command == "" {
			s.reply(cl, m, nil, fmt.Errorf("float command must not be empty"))
			return
		}
		if strings.ContainsRune(command, '\x00') {
			s.reply(cl, m, nil, fmt.Errorf("float command contains a NUL byte"))
			return
		}
	} else {
		if req.Label != nil {
			s.reply(cl, m, nil, fmt.Errorf("float label needs a command"))
			return
		}
		s.mu.Lock()
		command = s.cfg.DiffCommand()
		s.mu.Unlock()
		if command == "" {
			s.reply(cl, m, nil, fmt.Errorf("diff-command is empty"))
			return
		}
	}
	label := ""
	if req.Label != nil {
		label = *req.Label
	}
	label = floatLabel(command, label)
	err := s.openFloat(cl, floatSpec{
		id: m.Float, target: m.Target, cwd: cwd, command: command, label: label,
		cols: m.Cols, rows: m.Rows,
	})
	if err != nil {
		s.reply(cl, m, nil, err)
		return
	}
	cl.deliver(wire.Msg{
		Type: "resp", Action: m.Action, ID: m.ID, Float: m.Float, OK: true,
		Res: jsonRaw(map[string]any{"command": command, "label": label}),
	})
}

// reqFloatClose answers the float-close action.
func (s *server) reqFloatClose(cl *client, m wire.Msg) {
	// Closing a float the server does not know, or one another client
	// owns, answers OK: neither is this client's to open or close.
	s.closeFloatFor(cl, m.Float)
	cl.deliver(wire.Msg{Type: "resp", Action: m.Action, ID: m.ID, Float: m.Float, OK: true})
}

// reqYank answers the yank action.
func (s *server) reqYank(cl *client, m wire.Msg) {
	lines, start, rows, anchor, err := s.paneYank(m.Target)
	if err != nil {
		s.reply(cl, m, nil, err)
		return
	}
	s.reply(cl, m, map[string]any{
		"lines": lines, "start": start, "rows": rows, "anchor": anchor,
	}, nil)
}

// reqReplay answers the replay action.
func (s *server) reqReplay(cl *client, m wire.Msg) {
	// The pane's history ring, on demand. Attach no longer pushes it. An
	// offset in the request asks for the ring from that byte, so the pane
	// answers with the tail and names the range it returned. A nil offset
	// asks for the whole ring, unchanged.
	rp := readPaneReplayAt(s.st, m.Target, m.Offset)
	if !rp.ok {
		if rp.err != "" {
			// The pane refused the offset: one line naming the range its
			// ring holds, forwarded as the action's failure.
			s.reply(cl, m, nil, errors.New(rp.err))
			return
		}
		s.reply(cl, m, nil, fmt.Errorf("no pane %q", m.Target))
		return
	}
	s.mu.Lock()
	if pc := s.panes[m.Target]; pc != nil {
		pc.alt, pc.mouse = rp.alt, rp.mouse
	}
	s.mu.Unlock()
	// The ring is one picture: it may exceed the output bound, and a ring
	// the wire cannot carry answers an error. A dropped ring with an OK
	// reply is what left `dm history` silent.
	s.sendPicture(cl, wire.Msg{Type: "replay", Target: m.Target, Data: rp.data,
		St: &rp.st, Range: rp.rng}, m, map[string]any{"pane": m.Target})
}

// reqStatus answers the status action.
func (s *server) reqStatus(cl *client, m wire.Msg) {
	s.mu.Lock()
	pc := s.panes[m.Target]
	s.mu.Unlock()
	if m.Target == "" {
		// The untargeted read is the whole fleet's status, keyed by pane id:
		// an agent's fleet is its own pane.
		s.reply(cl, m, statusesFor(cl, s.statuses()), nil)
		return
	}
	if pc == nil {
		s.reply(cl, m, nil, fmt.Errorf("no pane %q", m.Target))
		return
	}
	s.reply(cl, m, pc.status(), nil)
}

// statusesFor is the fleet status a client may read: the session's own for
// every role but an agent, and the agent's pane for an agent.
func statusesFor(cl *client, all map[string]wire.Status) map[string]wire.Status {
	if cl.role != wire.RoleAgent {
		return all
	}
	out := make(map[string]wire.Status, 1)
	if st, ok := all[cl.pane]; ok {
		out[cl.pane] = st
	}
	return out
}

// reqWriteTo answers the write-to / exec action.
func (s *server) reqWriteTo(cl *client, m wire.Msg) {
	if m.Action == "exec" {
		m.Enter = true
	}
	if err := s.writeToFor(cl, m.Target, m.Msg, writeOpts{enter: m.Enter, paste: m.Paste}); err != nil {
		s.reply(cl, m, nil, err)
		return
	}
	s.reply(cl, m, map[string]any{"pane": m.Target}, nil)
}

// reqKeys answers the keys action.
func (s *server) reqKeys(cl *client, m wire.Msg) {
	if err := s.sendKeysFor(cl, m.Target, m.Keys); err != nil {
		s.reply(cl, m, nil, err)
		return
	}
	s.reply(cl, m, nil, nil)
}

// reqSynchronizePanes answers the synchronize-panes action.
func (s *server) reqSynchronizePanes(cl *client, m wire.Msg) {
	// The active window's sync flag toggles away, or sets true or false
	// when the request names on. The snapshot that follows carries it, so
	// clients can paint the mark.
	var sync bool
	err := s.mutation(func() error {
		var e error
		sync, e = s.synchronizePanes(m.On)
		return e
	})
	if err == nil {
		s.pushSnapshot()
	}
	s.reply(cl, m, map[string]any{"sync": sync}, err)
}

// reqToggleSecrets answers the toggle-secrets action.
func (s *server) reqToggleSecrets(cl *client, m wire.Msg) {
	// The operator's redaction switch. The attached gate keeps it off
	// the dm exec surface, so no script flips it by accident; it is a
	// convenience gate, not a boundary. The toggle is for human editing:
	// an agent attacking the dm socket can send the same attach frame
	// and flip it, as it can already type keys and read panes, and the
	// real boundary is the sandboxing work. The switch rides the same
	// pane-daemon request path the screen and replay actions use, and
	// the reply carries the state the pane landed on, so the client can
	// show an unprotected pane as unprotected.
	if !cl.attached {
		s.reply(cl, m, nil, fmt.Errorf("toggle-secrets runs from the interactive client only"))
		return
	}
	// The default target and its liveness are one read of the state:
	// ActiveWindow and the pane map are both written under s.mu.
	s.mu.Lock()
	id := m.Target
	if id == "" {
		id = s.st.ActiveWindow().Focus
	}
	_, live := s.panes[id]
	s.mu.Unlock()
	if !live {
		s.reply(cl, m, nil, fmt.Errorf("no pane %q", id))
		return
	}
	got, err := paneRequest(s.st, id, wire.Msg{Type: "req", Action: "toggle-secrets"})
	if err != nil {
		s.reply(cl, m, nil, err)
		return
	}
	var res struct {
		Enabled bool `json:"enabled"`
	}
	if err := json.Unmarshal(got.Res, &res); err != nil {
		s.reply(cl, m, nil, fmt.Errorf("pane %s toggle reply: %w", id, err))
		return
	}
	s.reply(cl, m, map[string]any{"pane": id, "enabled": res.Enabled}, nil)
}
