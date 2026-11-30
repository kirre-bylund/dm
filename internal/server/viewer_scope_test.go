package server

import (
	"bytes"
	"testing"
	"time"

	"dm/internal/layout"
	"dm/internal/session"
)

// A viewer subscribes to the whole session, not to the window the TUI draws.
// Its picture at attach covers every pane in every workspace and every window;
// a pane that appears later gets its screen before its first byte. The sizing
// client keeps the burst it has always had: the active window's panes.

// newScopeFixture is the sizer fixture with a second, non-active window and a
// second workspace holding one pane each. Both panes sit behind a fake daemon,
// so a viewer has a picture to fetch for a pane the active window does not
// draw and for a pane in a workspace nobody has open.
func newScopeFixture(t *testing.T, name string) (*sizerFixture, []string) {
	t.Helper()
	f := newSizerFixture(t, name)
	f.s.mu.Lock()
	st := f.s.st
	w := &session.Window{ID: st.NewWindowID(), Name: "two"}
	near := w.NewPaneID()
	w.Root = &layout.Node{Pane: near}
	w.Focus = near
	st.Panes[near] = &session.PaneState{}
	st.ActiveWorkspace().Windows = append(st.ActiveWorkspace().Windows, w)

	ws := &session.Workspace{ID: st.NewWorkspaceID(), Name: "three"}
	farWin := &session.Window{ID: st.NewWindowID(), Name: "three"}
	far := farWin.NewPaneID()
	farWin.Root = &layout.Node{Pane: far}
	farWin.Focus = far
	ws.Windows = []*session.Window{farWin}
	st.Panes[far] = &session.PaneState{}
	st.Workspaces = append(st.Workspaces, ws)
	f.s.mu.Unlock()

	for _, id := range []string{near, far} {
		f.demons[id] = newSizerDaemon(t, st, id)
		if err := f.s.ensurePane(id); err != nil {
			t.Fatalf("ensurePane %s: %v", id, err)
		}
	}
	return f, []string{near, far}
}

// addPane appends one pane to the active window of a built fixture, with a
// fake daemon behind it, so a byte for it has a picture to fetch.
func (f *sizerFixture) addPane(t *testing.T) string {
	t.Helper()
	f.s.mu.Lock()
	win := f.s.st.ActiveWindow()
	id := win.NewPaneID()
	f.s.st.Panes[id] = &session.PaneState{}
	layout.SplitLeaf(win.Root, f.b, "right", id, 0)
	f.s.mu.Unlock()
	f.demons[id] = newSizerDaemon(t, f.s.st, id)
	if err := f.s.ensurePane(id); err != nil {
		t.Fatalf("ensurePane %s: %v", id, err)
	}
	return id
}

// waitFetchSettled blocks until no viewer has a picture fetch in flight for
// the pane, so a test can act on the fetch that ran and not on one still in
// flight.
func (f *sizerFixture) waitFetchSettled(t *testing.T, id string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		f.s.mu.Lock()
		busy := false
		for c := range f.s.clients {
			if c.fetching[id] != nil {
				busy = true
			}
		}
		f.s.mu.Unlock()
		if !busy {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("the picture fetch for %s never settled", id)
}

// collectScreens reads frames until the conn has been quiet for quiet and
// reports every pane a screen frame named. A repeated screen is tolerated: a
// settle and a claim both legitimately send one.
func collectScreens(t *testing.T, c *sizerClient, quiet time.Duration) map[string]bool {
	t.Helper()
	seen := map[string]bool{}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case m, ok := <-c.frames:
			if !ok {
				return seen
			}
			if m.Type == "screen" {
				seen[m.Target] = true
			}
		case <-time.After(quiet):
			return seen
		}
	}
	t.Fatalf("the client's frames never went quiet: %v", seen)
	return seen
}

// waitPaneLane reads the frames a viewer took for one pane, in order, and
// proves the lane: the screen first, then every byte frame, whole. It reports
// the frame kinds it filtered to, so a test can assert the exact order.
func waitPaneLane(t *testing.T, c *sizerClient, id string, want []byte) []string {
	t.Helper()
	var lane []string
	var got []byte
	deadline := time.After(3 * time.Second)
	for len(got) < len(want) || len(lane) == 0 {
		select {
		case m, ok := <-c.frames:
			if !ok {
				t.Fatalf("the conn closed after %d of %d bytes and lane %v", len(got), len(want), lane)
			}
			if m.Target != id {
				continue
			}
			switch m.Type {
			case "screen":
				lane = append(lane, "screen")
			case "bytes":
				if len(lane) == 0 || lane[0] != "screen" {
					t.Fatalf("bytes for %s arrived before its screen: lane %v", id, lane)
				}
				lane = append(lane, "bytes")
				got = append(got, m.Data...)
			}
		case <-deadline:
			t.Fatalf("%d of %d bytes arrived for %s, lane %v", len(got), len(want), id, lane)
		}
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("the lane carried\n%q\nwant\n%q", got, want)
	}
	return lane
}

// TestViewerSubscribeCoversEveryWindow: a viewer's attach picture is every pane
// in the session, the non-active window's included; the sizing client keeps
// the active window's panes.
func TestViewerSubscribeCoversEveryWindow(t *testing.T) {
	t.Parallel()
	f, outside := newScopeFixture(t, "viewerscope")
	if n := len(f.s.st.ActiveWorkspace().Windows); n != 2 {
		t.Fatalf("the fixture has %d windows, want 2", n)
	}
	if n := len(f.s.st.Workspaces); n != 2 {
		t.Fatalf("the fixture has %d workspaces, want 2", n)
	}

	tui := f.client(t, 100, 30)
	if !tui.waitSizer(t, true) {
		t.Fatal("the first client to attach was not made the sizing client")
	}
	f.waitClients(t, 1)
	// The sizing client's burst is the active window's panes. It is the TUI,
	// and the spec keeps the TUI as it is.
	tuiScreens := collectScreens(t, tui, 300*time.Millisecond)
	if !tuiScreens[f.a] || !tuiScreens[f.b] {
		t.Fatalf("the sizing client's attach screens = %v, want the active window's panes", tuiScreens)
	}
	for _, id := range outside {
		if tuiScreens[id] {
			t.Fatalf("the sizing client took a screen for %s, a pane outside its window", id)
		}
	}

	viewer := f.viewer(t, 200, 60, false)
	viewer.waitSnapshot(t)
	f.waitClients(t, 2)
	viewerScreens := collectScreens(t, viewer, 300*time.Millisecond)
	for _, id := range append([]string{f.a, f.b}, outside...) {
		if !viewerScreens[id] {
			t.Fatalf("the viewer's attach screens = %v, want every pane of the session", viewerScreens)
		}
	}
	t.Logf("viewer screens %v; sizing client screens %v", viewerScreens, tuiScreens)
}

// TestViewerNewPaneScreenBeforeBytes: a pane created after the viewer attaches
// has its screen queued before its first byte, and the byte frames keep their
// order.
func TestViewerNewPaneScreenBeforeBytes(t *testing.T) {
	t.Parallel()
	f := newSizerFixture(t, "viewernewpane")
	tui := f.client(t, 100, 30)
	if !tui.waitSizer(t, true) {
		t.Fatal("the first client to attach was not made the sizing client")
	}
	f.waitClients(t, 1)
	f.waitSize(t, f.a, rectOf(t, f.s, f.a).W, rectOf(t, f.s, f.a).H)
	f.waitSize(t, f.b, rectOf(t, f.s, f.b).W, rectOf(t, f.s, f.b).H)
	// Run the attach's picture handshakes now, so no timer broadcasts a screen
	// into the lane this test reads.
	for _, id := range []string{f.a, f.b} {
		f.settlePicture(t, id)
	}

	viewer := f.viewer(t, 200, 60, false)
	viewer.waitSnapshot(t)
	f.waitClients(t, 2)
	if got := collectScreens(t, viewer, 200*time.Millisecond); !got[f.a] || !got[f.b] {
		t.Fatalf("the viewer's attach screens = %v, want both panes", got)
	}

	// The session grows a pane after the subscription. No client has been
	// told: the first frame the viewer takes for it is its bytes, and the
	// gate owes it the picture in front of them.
	id := f.addPane(t)
	frames := [][]byte{[]byte("one\r\n"), []byte("two\r\n"), []byte("three\r\n")}
	var want []byte
	for _, data := range frames {
		f.s.broadcastBytes(id, data)
		want = append(want, data...)
	}

	lane := waitPaneLane(t, viewer, id, want)
	wantLane := []string{"screen", "bytes", "bytes", "bytes"}
	if len(lane) != len(wantLane) {
		t.Fatalf("the new pane's lane = %v, want %v", lane, wantLane)
	}
	for i := range wantLane {
		if lane[i] != wantLane[i] {
			t.Fatalf("the new pane's lane = %v, want %v", lane, wantLane)
		}
	}
	t.Logf("new pane %s: lane %v, %d bytes kept whole", id, lane, len(want))
}

// TestViewerNewPaneByteGateIsPerViewer: a size the viewer holds a screen for
// keeps its stream, and a failed fetch is retried by the next byte, not lost.
func TestViewerNewPaneByteGateIsPerViewer(t *testing.T) {
	t.Parallel()
	f := newSizerFixture(t, "viewergateretry")
	tui := f.client(t, 100, 30)
	if !tui.waitSizer(t, true) {
		t.Fatal("the first client to attach was not made the sizing client")
	}
	f.waitClients(t, 1)
	for _, id := range []string{f.a, f.b} {
		f.settlePicture(t, id)
	}
	viewer := f.viewer(t, 200, 60, false)
	viewer.waitSnapshot(t)
	f.waitClients(t, 2)
	collectScreens(t, viewer, 200*time.Millisecond)

	// A pane with no daemon behind it: the screen fetch fails, so the bytes
	// wait and the next byte retries. Nothing is dropped and nothing jumps.
	f.s.mu.Lock()
	win := f.s.st.ActiveWindow()
	id := win.NewPaneID()
	f.s.st.Panes[id] = &session.PaneState{}
	layout.SplitLeaf(win.Root, f.b, "right", id, 0)
	f.s.mu.Unlock()
	f.s.broadcastBytes(id, []byte("first\r\n"))
	f.s.broadcastBytes(id, []byte("second\r\n"))
	f.waitFetchSettled(t, id)

	// The daemon arrives after the failed fetch: the next byte's retry
	// delivers the picture, then every byte that waited, in order.
	f.demons[id] = newSizerDaemon(t, f.s.st, id)
	if err := f.s.ensurePane(id); err != nil {
		t.Fatalf("ensurePane %s: %v", id, err)
	}
	f.s.broadcastBytes(id, []byte("third\r\n"))
	lane := waitPaneLane(t, viewer, id, []byte("first\r\nsecond\r\nthird\r\n"))
	wantLane := []string{"screen", "bytes", "bytes", "bytes"}
	if len(lane) != len(wantLane) {
		t.Fatalf("the retried lane = %v, want %v", lane, wantLane)
	}
	t.Logf("retried fetch: lane %v", lane)
}
