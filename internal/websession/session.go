// Package websession is the pretend session the browser tour talks to.
//
// It answers the real dm wire messages over a connection, with no pty, no pane
// daemon and no server behind it: each pane is a vt.Term and an
// internal/webshell.Shell, and the model of workspaces, windows and panes is
// the session's. The package has no build tags, so a native test drives it with
// wire.Msg values and reads the frames back through wire.ReadMsg.
package websession

import (
	"net"
	"sync"

	"dm/internal/layout"
	"dm/internal/vt"
	"dm/internal/webshell"
	"dm/internal/wire"
)

// SizeFunc returns the renderer's size in cells.
type SizeFunc func() (int, int)

// window is one tiling of panes. Its flag and its preset belong to it, as on a
// machine, so a window switch carries both.
type window struct {
	ID   string
	Name string
	// Named records a user-set name. The fake names nothing, so the rail draws
	// the default label.
	Named bool
	Root  *layout.Node
	Focus string
	// NextPane is the highest pane number handed out in this window. Pane ids
	// only move forward, so a closed pane's number is never reused.
	NextPane int
	// Unfolded is the rail's fold state. A window starts unfolded.
	Unfolded bool
	// Sync is the window's synchronize-panes flag: keys reach every pane of
	// this window.
	Sync bool
	// Layout is the preset select-layout last applied, empty for a hand-made
	// tree. "next" walks the order from it.
	Layout string
}

// workspace is a group of windows with one active. A workspace starts
// unfolded, as the real state does.
type workspace struct {
	ID       string
	Name     string
	Windows  []*window
	Active   int
	Unfolded bool
}

// pane is one pretend pane: the terminal it drew, the shell behind it and the
// raw bytes it printed.
type pane struct {
	term *vt.Term
	sh   *webshell.Shell
	ring *ring
}

// write puts bytes on the pane's screen, into its scrollback ring, and returns
// them, so a read travels to the client in one frame. A resize repaint goes
// through here too: those bytes really printed.
func (p *pane) write(b []byte) []byte {
	p.term.Write(b)
	p.ring.Write(b)
	return b
}

// resize fits the pane's screen to a new rect. The client does the same to its
// copy, so both sides stay on the same grid. A narrower terminal cannot rewrap
// what it already printed, so the shell draws its screen again at the new
// width: without this a split clips the right half of every line.
func (p *pane) resize(cols, rows int) {
	g := p.term.Grid()
	oc, or := g.Size()
	if oc == cols && or == rows {
		return
	}
	r := g.ScrollRegion()
	g.Resize(cols, rows)
	if r.Top == 0 && r.Bottom == or-1 && r.Left == 0 && r.Right == oc-1 {
		g.SetScrollRegion(vt.ScrollRegion{Top: 0, Bottom: rows - 1, Left: 0, Right: cols - 1})
	}
	p.write(p.sh.Repaint(rows))
}

// Session is one pretend session: workspaces of windows of panes, the
// connection it answers on, and the renderer's size.
type Session struct {
	conn    net.Conn
	forward func(map[string]any)

	cols, rows int
	// rail is the width the page asked for: 0 hidden, CollapsedRail thin,
	// DefaultRail full. EffectiveRail clamps it to what the screen can spare.
	rail int
	// zoom is the pane drawn over the whole area, empty for none. It is one
	// view of one focus, so a window, workspace, layout or focus change ends
	// it, as the server ends a zoom.
	zoom string

	workspaces    []*workspace
	active        int
	nextWorkspace int
	nextWindow    int

	panes map[string]*pane
	// sent is the rect each pane's screen was last sent at. The client drops
	// every terminal that leaves the snapshot's Panes, so an entry is dropped
	// with it and the next visit sends the screen again.
	sent map[string]layout.Rect

	// lastSnap is the snapshot push sent last. The panel shows the frame it
	// was drawn from, which is not a file a real session writes.
	lastSnap *wire.Snapshot

	// reqMu guards last, which the page reads from its own callback.
	reqMu sync.Mutex
	last  string
}

// New returns a session with one workspace, one window and one pane. size seeds
// the first layout; a resize frame then carries the renderer's live size.
func New(size SizeFunc, forward func(map[string]any), conn net.Conn) *Session {
	s := &Session{
		conn: conn, forward: forward,
		rail:          layout.DefaultRail,
		nextWorkspace: 2,
		nextWindow:    2,
		panes:         map[string]*pane{},
		sent:          map[string]layout.Rect{},
	}
	s.cols, s.rows = 100, 30
	if size != nil {
		if cols, rows := size(); SizeOK(cols, rows) {
			s.cols, s.rows = cols, rows
		}
	}
	w := &window{
		ID: "w1", Name: "one",
		Root: &layout.Node{Pane: "w1p1"}, Focus: "w1p1",
		NextPane: 1, Unfolded: true,
	}
	s.workspaces = []*workspace{{
		ID: "s1", Name: "main",
		Windows: []*window{w}, Active: 0, Unfolded: true,
	}}
	s.fit()
	return s
}

// LastRequest is the request the session handled last, as the page's debug
// hook prints it.
func (s *Session) LastRequest() string {
	s.reqMu.Lock()
	defer s.reqMu.Unlock()
	return s.last
}

// note records one request for LastRequest.
func (s *Session) note(m wire.Msg) {
	s.reqMu.Lock()
	s.last = m.Action + " " + m.Target + " " + m.Layout
	s.reqMu.Unlock()
}

// Serve answers frames from the connection until it closes.
func (s *Session) Serve() {
	for {
		m, err := wire.ReadMsg(s.conn)
		if err != nil {
			return
		}
		s.serve(m)
	}
}

// serve runs one frame. A request always gets a reply; a change also pushes the
// snapshot and the screens that changed with it.
func (s *Session) serve(m wire.Msg) {
	switch m.Type {
	case "attach":
		// A new client holds no terminal yet, so every screen is sent again.
		s.sent = map[string]layout.Rect{}
		if s.applySize(m.Cols, m.Rows) {
			s.fit()
		}
		s.push()
	case "resize":
		if s.applySize(m.Cols, m.Rows) {
			s.fit()
			s.push()
		}
	case "keys":
		s.keys(m)
	case "req":
		s.note(m)
		a := s.request(m)
		if a.changed {
			s.fit()
			s.push()
		}
		s.reply(m, a)
	}
}

// minCols and minRows are the smallest size a session lays out.
const (
	minCols = 20
	minRows = 6
)

// SizeOK reports whether a renderer size is large enough to lay out. The
// session and the page both call it, so the two gates hold one comparison and
// cannot drift apart.
func SizeOK(cols, rows int) bool {
	return cols >= minCols && rows >= minRows
}

// applySize records a renderer size too small to lay out as a no-op.
func (s *Session) applySize(cols, rows int) bool {
	if !SizeOK(cols, rows) {
		return false
	}
	if cols == s.cols && rows == s.rows {
		return false
	}
	s.cols, s.rows = cols, rows
	return true
}

// keys runs one read of keys. A synced window takes them in every pane of the
// window, as on a machine; nothing else does.
func (s *Session) keys(m wire.Msg) {
	id := m.Target
	if id == "" {
		if w := s.activeWindow(); w != nil {
			id = w.Focus
		}
	}
	for _, pid := range s.targets(id) {
		pn := s.panes[pid]
		if pn == nil {
			continue
		}
		_ = wire.WriteMsg(s.conn, wire.Msg{Type: "bytes", Target: pid, Data: pn.write(pn.sh.Feed(m.Keys))})
	}
}

// targets is the panes one read of keys reaches.
func (s *Session) targets(id string) []string {
	_, w, ok := s.locatePane(id)
	if !ok || !w.Sync {
		return []string{id}
	}
	out := []string{}
	for _, p := range layout.AllPanes(w.Root) {
		if p != id {
			out = append(out, p)
		}
	}
	return append([]string{id}, out...)
}
