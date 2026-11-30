package server

import (
	"bytes"
	"encoding/json"
	"net"
	"strings"
	"testing"
	"time"

	"dm/internal/session"
	"dm/internal/wire"
)

// The viewer role is a subscription, not a smaller client: these tests prove it
// never sizes the session, that it shares the attach, screen and byte paths,
// and that a refusal says which role refused what.

// waitSnapshot reads frames until the next snapshot and returns it.
func (c *sizerClient) waitSnapshot(t *testing.T) *wire.Snapshot {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		select {
		case m, ok := <-c.frames:
			if !ok {
				t.Fatal("the client conn closed before a snapshot")
			}
			if m.Type == "snapshot" && m.Snap != nil {
				return m.Snap
			}
		case <-deadline:
			t.Fatal("no snapshot arrived")
		}
	}
}

// waitError reads frames until a reply carrying an error and returns that line.
func (c *sizerClient) waitError(t *testing.T) string {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		select {
		case m, ok := <-c.frames:
			if !ok {
				t.Fatal("the client conn closed before a refusal")
			}
			if m.Type == "resp" && m.Error != "" {
				return m.Error
			}
		case <-deadline:
			t.Fatal("no refusal reply arrived")
		}
	}
}

// drainFrames reads and discards frames until the conn has been quiet for
// wait, so the next frame a test reads is the one its own step costs and not an
// attach picture still in flight.
func (c *sizerClient) drainFrames(t *testing.T, quiet time.Duration) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case _, ok := <-c.frames:
			if !ok {
				return
			}
		case <-time.After(quiet):
			return
		}
	}
	t.Fatal("the client's frames never went quiet")
}

// expectNoFrame fails if any frame arrives within wait: a refusal is one line,
// not a burst.
func (c *sizerClient) expectNoFrame(t *testing.T, wait time.Duration) {
	t.Helper()
	deadline := time.After(wait)
	for {
		select {
		case m, ok := <-c.frames:
			if !ok {
				return
			}
			t.Fatalf("a %q frame followed the refusal", m.Type)
		case <-deadline:
			return
		}
	}
}

// waitWrite waits until the pane daemon received the given keys and reports
// all the keys it took.
func (f *sizerFixture) waitWrite(t *testing.T, id, want string) []string {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		got := f.demons[id].written()
		if len(got) > 0 && got[len(got)-1] == want {
			return got
		}
		time.Sleep(time.Millisecond)
	}
	got := f.demons[id].written()
	t.Fatalf("pane %s took %q, want %q", id, got, want)
	return nil
}

// sessionSize is the size the session holds: the server's screen, the state it
// saves and the size on disk.
func sessionSize(t *testing.T, s *server) (int, int) {
	t.Helper()
	s.mu.Lock()
	cols, rows := s.cols, s.rows
	stCols, stRows := s.st.Cols, s.st.Rows
	root, name := s.st.Dir(), s.st.Name
	s.mu.Unlock()
	if cols != stCols || rows != stRows {
		t.Fatalf("the screen is %dx%d and the state %dx%d, want one size", cols, rows, stCols, stRows)
	}
	loaded, err := session.LoadStateAt(root, name)
	if err != nil {
		t.Fatalf("load state: %v", err)
	}
	if loaded.Cols != cols || loaded.Rows != rows {
		t.Fatalf("state.json holds %dx%d, the session is %dx%d", loaded.Cols, loaded.Rows, cols, rows)
	}
	return cols, rows
}

// TestViewerAttachMovesNoSize: a viewer attaching at twice the session's size
// changes no pty, no fit entry and no saved size.
func TestViewerAttachMovesNoSize(t *testing.T) {
	t.Parallel()
	f := newSizerFixture(t, "viewersize")
	tui := f.client(t, 100, 30)
	if !tui.waitSizer(t, true) {
		t.Fatal("the first client to attach was not made the sizing client")
	}
	f.waitClients(t, 1)
	ra := rectOf(t, f.s, f.a)
	rb := rectOf(t, f.s, f.b)
	f.waitSize(t, f.a, ra.W, ra.H)
	f.waitSize(t, f.b, rb.W, rb.H)
	// A claim to protect: a viewer must not clear or move the sizer's picture.
	tui.send(t, wire.Msg{Type: "resize", Target: f.a, Cols: 94, Rows: 24})
	f.waitSize(t, f.a, 94, 24)
	cols, rows := sessionSize(t, f.s)

	viewer := f.viewer(t, 200, 60, false)
	snap := viewer.waitSnapshot(t)
	f.waitClients(t, 2)
	if snap.Version != wire.StreamVersion {
		t.Fatalf("the attach snapshot carries version %d, want %d", snap.Version, wire.StreamVersion)
	}
	if snap.Cols != cols || snap.Rows != rows {
		t.Fatalf("the viewer's snapshot is %dx%d, the session is %dx%d", snap.Cols, snap.Rows, cols, rows)
	}

	gotCols, gotRows := sessionSize(t, f.s)
	if gotCols != cols || gotRows != rows {
		t.Fatalf("the viewer attach moved the session to %dx%d, want %dx%d", gotCols, gotRows, cols, rows)
	}
	// The claim the sizing client made is still the picture, and no pty moved.
	f.expectNoResize(t, f.a, 94, 24)
	f.expectNoResize(t, f.b, rb.W, rb.H)
	f.s.mu.Lock()
	claims := len(f.s.claims)
	f.s.mu.Unlock()
	if claims != 1 {
		t.Fatalf("%d claims after the viewer attach, want the sizer's 1", claims)
	}
	t.Logf("viewer at 200x60: session stayed %dx%d, panes %s 94x24 and %s %dx%d",
		cols, rows, f.a, f.b, rb.W, rb.H)
}

// TestViewerClaimRefused: a viewer's pane size claim is refused with one line
// naming the role, and no pty moves.
func TestViewerClaimRefused(t *testing.T) {
	t.Parallel()
	f := newSizerFixture(t, "viewerclaim")
	tui := f.client(t, 100, 30)
	if !tui.waitSizer(t, true) {
		t.Fatal("the first client to attach was not made the sizing client")
	}
	f.waitClients(t, 1)
	ra := rectOf(t, f.s, f.a)
	f.waitSize(t, f.a, ra.W, ra.H)

	viewer := f.viewer(t, 200, 60, true)
	viewer.waitSnapshot(t)
	f.waitClients(t, 2)
	// The attach burst is its own picture: read it before the claim, so the
	// one frame after the refusal is the refusal.
	viewer.drainFrames(t, 150*time.Millisecond)

	viewer.send(t, wire.Msg{Type: "resize", Target: f.a, Cols: 150, Rows: 50})
	line := viewer.waitError(t)
	if !strings.Contains(line, wire.RoleViewer) || !strings.Contains(line, "sizing client") {
		t.Fatalf("the refusal %q names neither the role nor the way out", line)
	}
	viewer.expectNoFrame(t, 100*time.Millisecond)

	f.expectNoResize(t, f.a, ra.W, ra.H)
	f.s.mu.Lock()
	claims := len(f.s.claims)
	f.s.mu.Unlock()
	if claims != 0 {
		t.Fatalf("%d claims were recorded from a viewer", claims)
	}
	if cols, rows := sessionSize(t, f.s); cols != 100 || rows != 30 {
		t.Fatalf("the refused claim moved the screen to %dx%d", cols, rows)
	}
	t.Logf("refused claim line: %s", line)
}

// TestViewerReadOnlyRefusedKeys: a viewer without input rights is refused keys
// and focus; a viewer with them reaches the pane.
func TestViewerReadOnlyRefusedKeys(t *testing.T) {
	t.Parallel()
	f := newSizerFixture(t, "viewerkeys")
	tui := f.client(t, 100, 30)
	if !tui.waitSizer(t, true) {
		t.Fatal("the first client to attach was not made the sizing client")
	}
	f.waitClients(t, 1)
	ra := rectOf(t, f.s, f.a)
	f.waitSize(t, f.a, ra.W, ra.H)

	ro := f.viewer(t, 100, 30, false)
	ro.waitSnapshot(t)
	f.waitClients(t, 2)

	ro.send(t, wire.Msg{Type: "keys", Target: f.a, Keys: []byte("x")})
	line := ro.waitError(t)
	if !strings.Contains(line, wire.RoleViewer) || !strings.Contains(line, "input rights") {
		t.Fatalf("the keys refusal %q names neither the role nor the way out", line)
	}
	ro.send(t, wire.Msg{Type: "req", Action: "focus", Target: f.b})
	focusLine := ro.waitError(t)
	if !strings.Contains(focusLine, wire.RoleViewer) {
		t.Fatalf("the focus refusal %q does not name the role", focusLine)
	}
	if n := len(f.demons[f.a].written()); n != 0 {
		t.Fatalf("a read-only viewer's keys reached the pane: %d writes", n)
	}
	if got := snapshot(f.s).Focus; got != f.a {
		t.Fatalf("a read-only viewer's focus moved the session to %q", got)
	}

	// The same role with input rights reaches the pane.
	rw := f.viewer(t, 100, 30, true)
	rw.waitSnapshot(t)
	f.waitClients(t, 3)
	rw.send(t, wire.Msg{Type: "keys", Target: f.a, Keys: []byte("hi")})
	if got := f.waitWrite(t, f.a, "hi"); len(got) != 1 {
		t.Fatalf("the pane took %q, want the one write", got)
	}
	f.expectNoResize(t, f.a, ra.W, ra.H)
	t.Logf("read-only refusal: %s", line)
	t.Logf("input viewer wrote: hi")
}

// TestViewerNeverWinsSizer: when the sizing client goes, a remaining viewer
// does not take the role and does not move the session's size.
func TestViewerNeverWinsSizer(t *testing.T) {
	t.Parallel()
	f := newSizerFixture(t, "viewerelect")
	tui := f.client(t, 100, 30)
	if !tui.waitSizer(t, true) {
		t.Fatal("the first client to attach was not made the sizing client")
	}
	f.waitClients(t, 1)
	viewer := f.viewer(t, 200, 60, false)
	if viewer.waitSizer(t, false) {
		t.Fatal("the viewer was told it sizes the panes")
	}
	f.waitClients(t, 2)

	_ = tui.conn.Close()
	f.waitClients(t, 1)
	// No client sizes now, so every pane falls back to its layout rectangle
	// and the session keeps the size the sizing client left it.
	if cols, rows := sessionSize(t, f.s); cols != 100 || rows != 30 {
		t.Fatalf("the session is %dx%d after the sizer left, want 100x30", cols, rows)
	}
	f.s.mu.Lock()
	sizer := f.s.sizer
	f.s.mu.Unlock()
	if sizer != nil {
		t.Fatal("a viewer won the sizing role")
	}
	// The viewer is still subscribed: its own size never reached the fit.
	viewer.waitSnapshot(t)
	t.Logf("after the sizer left: session 100x30, no sizing client")
}

// TestViewerAndSizerShareTopology: a TUI and a viewer see one topology, and the
// TUI's layout and sizes do not move.
func TestViewerAndSizerShareTopology(t *testing.T) {
	t.Parallel()
	f := newSizerFixture(t, "viewercoexist")
	tui := f.client(t, 100, 30)
	if !tui.waitSizer(t, true) {
		t.Fatal("the first client to attach was not made the sizing client")
	}
	f.waitClients(t, 1)
	rb := rectOf(t, f.s, f.b)
	f.waitSize(t, f.a, rectOf(t, f.s, f.a).W, rectOf(t, f.s, f.a).H)
	f.waitSize(t, f.b, rb.W, rb.H)
	tui.send(t, wire.Msg{Type: "resize", Target: f.a, Cols: 94, Rows: 24})
	f.waitSize(t, f.a, 94, 24)

	viewer := f.viewer(t, 200, 60, false)
	before := snapshot(f.s)
	snap := viewer.waitSnapshot(t)
	f.waitClients(t, 2)
	after := snapshot(f.s)

	if snap.Focus != before.Focus || snap.ActiveWindow != before.ActiveWindow {
		t.Fatalf("the viewer sees focus %q window %d, the session %q window %d",
			snap.Focus, snap.ActiveWindow, before.Focus, before.ActiveWindow)
	}
	if len(snap.Panes) != len(after.Panes) {
		t.Fatalf("the viewer sees %d panes, the session %d", len(snap.Panes), len(after.Panes))
	}
	for i, p := range snap.Panes {
		if p.ID != after.Panes[i].ID || p.Rect != after.Panes[i].Rect {
			t.Fatalf("pane %d is %q %+v to the viewer, %q %+v to the session",
				i, p.ID, p.Rect, after.Panes[i].ID, after.Panes[i].Rect)
		}
	}
	wantRoot, _ := json.Marshal(after.Root)
	gotRoot, _ := json.Marshal(snap.Root)
	if !bytes.Equal(wantRoot, gotRoot) {
		t.Fatalf("the viewer's split tree %s differs from the session's %s", gotRoot, wantRoot)
	}
	// The TUI's claim still owns the pane and its sibling never moved.
	f.expectNoResize(t, f.a, 94, 24)
	f.expectNoResize(t, f.b, rb.W, rb.H)
	if got := rectOf(t, f.s, f.b); got != rb {
		t.Fatalf("the viewer moved the sibling rect to %+v, want %+v", got, rb)
	}
	t.Logf("coexist: viewer sees %d panes at the session's %dx%d, TUI keeps 94x24",
		len(snap.Panes), snap.Cols, snap.Rows)
}

// roleClient registers a client with a role on s and returns the pipe end the
// test reads. Nobody reads it until the test does, so an unread one is a
// stalled client.
func roleClient(t *testing.T, s *server, role string) (*client, net.Conn) {
	t.Helper()
	srv, cli := net.Pipe()
	t.Cleanup(func() {
		_ = srv.Close()
		_ = cli.Close()
	})
	cl := newClient(srv)
	cl.role = role
	cl.setResync(func() { s.resyncClient(cl) })
	s.mu.Lock()
	s.clients[cl] = true
	s.mu.Unlock()
	t.Cleanup(func() {
		s.mu.Lock()
		delete(s.clients, cl)
		s.mu.Unlock()
		cl.shutdown()
	})
	return cl, cli
}

// TestStalledViewerResyncsSizerKeepsBytes: a viewer that stops reading is
// resynced from a picture, and the sizing client's bytes still flow.
func TestStalledViewerResyncsSizerKeepsBytes(t *testing.T) {
	t.Parallel()
	s, a, b := queueServer(t, "viewerslow")
	viewer, viewerConn := roleClient(t, s, wire.RoleViewer)
	sizer, sizerConn := roleClient(t, s, "")
	data := make([]byte, 8<<10)

	// The viewer never reads, so its output queue overflows.
	for i := 0; i < 300; i++ {
		id := a
		if i%2 == 1 {
			id = b
		}
		viewer.deliver(wire.Msg{Type: "bytes", Target: id, Data: data})
	}
	viewer.mu.Lock()
	stale := viewer.stale
	viewer.mu.Unlock()
	if !stale {
		t.Fatal("the stalled viewer was not marked stale")
	}

	// The sizing client's stream is untouched by the viewer's overflow: every
	// frame it is delivered arrives, in order.
	const frames = 10
	for i := 0; i < frames; i++ {
		m := wire.Msg{Type: "bytes", Target: a, Data: data}
		if !sizer.deliver(m) {
			t.Fatalf("the sizing client's byte frame %d was dropped", i)
		}
	}
	for i := 0; i < frames; i++ {
		m, err := readFrame(sizerConn, 5*time.Second)
		if err != nil {
			t.Fatalf("sizing client frame %d: %v", i, err)
		}
		if m.Type != "bytes" || m.Target != a || len(m.Data) != len(data) {
			t.Fatalf("sizing client frame %d is %q %q %d bytes", i, m.Type, m.Target, len(m.Data))
		}
	}

	// The viewer drains into one snapshot, then one screen per pane.
	var snap wire.Msg
	for i := 0; ; i++ {
		m, err := readFrame(viewerConn, 5*time.Second)
		if err != nil {
			t.Fatalf("no resync snapshot after %d frames: %v", i, err)
		}
		if m.Type == "snapshot" {
			snap = m
			break
		}
		if i > 4 {
			t.Fatalf("viewer frame %d is %q, want the resync snapshot", i, m.Type)
		}
	}
	if snap.Snap == nil || snap.Snap.Version != wire.StreamVersion {
		t.Fatalf("resync snapshot version %d, want %d", snap.Snap.Version, wire.StreamVersion)
	}
	screens := map[string]bool{}
	for i := 0; i < 2; i++ {
		m, err := readFrame(viewerConn, 2*time.Second)
		if err != nil {
			t.Fatalf("screen %d after the viewer's snapshot: %v", i, err)
		}
		if m.Type != "screen" || m.VTSnap == nil {
			t.Fatalf("viewer frame %d is %q, want a screen", i, m.Type)
		}
		screens[m.Target] = true
	}
	if !screens[a] || !screens[b] {
		t.Fatalf("the viewer's resync screens = %v, want one per pane", screens)
	}
	t.Logf("stalled viewer resynced: 1 snapshot, %d screens; sizer took %d byte frames", len(screens), frames)
}

// waitShelf waits until the shelf holds n members.
func (f *sizerFixture) waitShelf(t *testing.T, n int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		f.s.mu.Lock()
		got := len(f.s.st.Shelf)
		f.s.mu.Unlock()
		if got == n {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("the shelf never held %d members", n)
}

// TestViewerInputRefusedThroughRequests: the request path reaches the same
// input the keys frame does, so a read-only viewer is refused there too.
func TestViewerInputRefusedThroughRequests(t *testing.T) {
	t.Parallel()
	f := newSizerFixture(t, "viewerreqinput")
	tui := f.client(t, 100, 30)
	if !tui.waitSizer(t, true) {
		t.Fatal("the first client to attach was not made the sizing client")
	}
	f.waitClients(t, 1)
	ra := rectOf(t, f.s, f.a)
	f.waitSize(t, f.a, ra.W, ra.H)

	ro := f.viewer(t, 100, 30, false)
	ro.waitSnapshot(t)
	f.waitClients(t, 2)
	ro.drainFrames(t, 150*time.Millisecond)

	ro.send(t, wire.Msg{Type: "req", Action: "keys", Target: f.a, Keys: []byte("x")})
	line := ro.waitError(t)
	if !strings.Contains(line, wire.RoleViewer) || !strings.Contains(line, "input rights") {
		t.Fatalf("the req keys refusal %q names neither the role nor the way out", line)
	}
	ro.send(t, wire.Msg{Type: "req", Action: "write-to", Target: f.a, Msg: "hi", Paste: true})
	ro.waitError(t)
	ro.send(t, wire.Msg{Type: "req", Action: "exec", Target: f.a, Msg: "id"})
	ro.waitError(t)
	if got := f.demons[f.a].written(); len(got) != 0 {
		t.Fatalf("a read-only viewer typed through a request: %q", got)
	}

	// The same request from a viewer with input rights reaches the pane.
	rw := f.viewer(t, 100, 30, true)
	rw.waitSnapshot(t)
	f.waitClients(t, 3)
	rw.send(t, wire.Msg{Type: "req", Action: "keys", Target: f.a, Keys: []byte("k")})
	if got := f.waitWrite(t, f.a, "k"); len(got) != 1 {
		t.Fatalf("the pane took %q, want the one request write", got)
	}
	t.Logf("req keys refusal: %s", line)
}

// TestViewerLayoutRequestsRefused: a viewer changes neither the layout nor the
// session's size through a request action.
func TestViewerLayoutRequestsRefused(t *testing.T) {
	t.Parallel()
	f := newSizerFixture(t, "viewerreqlayout")
	tui := f.client(t, 100, 30)
	if !tui.waitSizer(t, true) {
		t.Fatal("the first client to attach was not made the sizing client")
	}
	f.waitClients(t, 1)
	ra := rectOf(t, f.s, f.a)
	rb := rectOf(t, f.s, f.b)
	f.waitSize(t, f.a, ra.W, ra.H)
	f.waitSize(t, f.b, rb.W, rb.H)
	before := snapshot(f.s)

	viewer := f.viewer(t, 200, 60, false)
	viewer.waitSnapshot(t)
	f.waitClients(t, 2)
	viewer.drainFrames(t, 150*time.Millisecond)

	// set-rail changes the rail and resizes every pty.
	viewer.send(t, wire.Msg{Type: "req", Action: "set-rail", Index: 0})
	line := viewer.waitError(t)
	if !strings.Contains(line, wire.RoleViewer) {
		t.Fatalf("the set-rail refusal %q does not name the role", line)
	}
	// A split and a layout preset are topology.
	viewer.send(t, wire.Msg{Type: "req", Action: "split", Target: f.a, Dir: "right"})
	viewer.waitError(t)
	viewer.send(t, wire.Msg{Type: "req", Action: "select-layout", Layout: "tiled"})
	viewer.waitError(t)
	// A focus move is input, so a read-only viewer does not move it either.
	viewer.send(t, wire.Msg{Type: "req", Action: "next-pane"})
	viewer.waitError(t)

	f.expectNoResize(t, f.a, ra.W, ra.H)
	f.expectNoResize(t, f.b, rb.W, rb.H)
	after := snapshot(f.s)
	if after.Rail != before.Rail || after.Focus != before.Focus || after.Zoom != before.Zoom {
		t.Fatalf("the viewer moved the rail %d->%d, focus %q->%q, zoom %q->%q",
			before.Rail, after.Rail, before.Focus, after.Focus, before.Zoom, after.Zoom)
	}
	if len(after.Panes) != len(before.Panes) {
		t.Fatalf("the viewer split the window: %d panes, want %d", len(after.Panes), len(before.Panes))
	}
	if cols, rows := sessionSize(t, f.s); cols != 100 || rows != 30 {
		t.Fatalf("the viewer moved the session to %dx%d", cols, rows)
	}
	t.Logf("layout requests refused: rail %d, focus %q, %d panes", after.Rail, after.Focus, len(after.Panes))
}

// TestViewerRoleFixedAtAttach: a second attach frame cannot move the role, so a
// sizing client cannot become a viewer and keep its claim.
func TestViewerRoleFixedAtAttach(t *testing.T) {
	t.Parallel()
	f := newSizerFixture(t, "viewerrolefix")
	tui := f.client(t, 100, 30)
	if !tui.waitSizer(t, true) {
		t.Fatal("the first client to attach was not made the sizing client")
	}
	f.waitClients(t, 1)
	tui.send(t, wire.Msg{Type: "resize", Target: f.a, Cols: 94, Rows: 24})
	f.waitSize(t, f.a, 94, 24)
	tui.drainFrames(t, 150*time.Millisecond)

	tui.send(t, wire.Msg{Type: "attach", Cols: 100, Rows: 30, Role: wire.RoleViewer})
	line := tui.waitError(t)
	if !strings.Contains(line, "role") {
		t.Fatalf("the role change refusal %q names no role", line)
	}
	f.expectNoResize(t, f.a, 94, 24)
	f.s.mu.Lock()
	sizer, claims := f.s.sizer, len(f.s.claims)
	f.s.mu.Unlock()
	if sizer == nil || claims != 1 {
		t.Fatalf("the re-attach dropped the sizer %v or its claims (%d)", sizer != nil, claims)
	}

	// The reverse too: a viewer cannot become the sizing client.
	viewer := f.viewer(t, 200, 60, false)
	viewer.waitSnapshot(t)
	f.waitClients(t, 2)
	viewer.drainFrames(t, 150*time.Millisecond)
	viewer.send(t, wire.Msg{Type: "attach", Cols: 200, Rows: 60})
	if got := viewer.waitError(t); !strings.Contains(got, "role") {
		t.Fatalf("the viewer's role change refusal %q names no role", got)
	}
	if cols, rows := sessionSize(t, f.s); cols != 100 || rows != 30 {
		t.Fatalf("a re-attach moved the session to %dx%d", cols, rows)
	}
	t.Logf("role fixed: sizer kept its claim, session 100x30")
}

// TestUnknownRoleRefused: a mistyped role is not a sizing client.
func TestUnknownRoleRefused(t *testing.T) {
	t.Parallel()
	f := newSizerFixture(t, "viewerbadrole")
	cols, rows := sessionSize(t, f.s)
	c := f.attach(t, wire.Msg{Type: "attach", Cols: 200, Rows: 60, Role: "admin"})
	line := c.waitError(t)
	if !strings.Contains(line, "role") {
		t.Fatalf("the unknown role refusal %q names no role", line)
	}
	f.s.mu.Lock()
	clients := len(f.s.clients)
	f.s.mu.Unlock()
	if clients != 0 {
		t.Fatalf("a conn with an unknown role attached: %d clients", clients)
	}
	if gotCols, gotRows := sessionSize(t, f.s); gotCols != cols || gotRows != rows {
		t.Fatalf("an unknown role sized the session to %dx%d, want %dx%d", gotCols, gotRows, cols, rows)
	}
	t.Logf("unknown role refused: %s", line)
}

// TestViewerShelvedResizeRefused: a viewer sizes no pty, a shelved pane's
// included.
func TestViewerShelvedResizeRefused(t *testing.T) {
	t.Parallel()
	f := newSizerFixture(t, "viewershelf")
	tui := f.client(t, 100, 30)
	if !tui.waitSizer(t, true) {
		t.Fatal("the first client to attach was not made the sizing client")
	}
	f.waitClients(t, 1)
	ra := rectOf(t, f.s, f.a)
	f.waitSize(t, f.a, ra.W, ra.H)

	tui.send(t, wire.Msg{Type: "req", Action: "shelve-pane", Target: f.b})
	f.waitShelf(t, 1)
	// The shelf changes the layout, so a grows into the freed room.
	wide := rectOf(t, f.s, f.a)
	f.waitSize(t, f.a, wide.W, wide.H)
	bc, br := f.demons[f.b].size()

	viewer := f.viewer(t, 200, 60, false)
	viewer.waitSnapshot(t)
	f.waitClients(t, 2)
	viewer.drainFrames(t, 150*time.Millisecond)

	viewer.send(t, wire.Msg{Type: "resize", Target: f.b, Cols: 40, Rows: 10})
	line := viewer.waitError(t)
	if !strings.Contains(line, wire.RoleViewer) {
		t.Fatalf("the shelved pane refusal %q does not name the role", line)
	}
	f.expectNoResize(t, f.b, bc, br)
	t.Logf("shelved pane %s stayed %dx%d; refusal: %s", f.b, bc, br, line)
}
