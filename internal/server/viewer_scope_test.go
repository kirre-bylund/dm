package server

import (
	"testing"
	"time"

	"dm/internal/layout"
	"dm/internal/session"
	"dm/internal/vt"
	"dm/internal/wire"
)

// A viewer subscribes to the whole session, not to the window the TUI draws.
// Its picture at attach covers every pane in every workspace and every window;
// a pane that appears later gets a picture before it gets a byte. The sizing
// client keeps the burst it has always had: the active window's panes.
//
// The lane is "a screen snapshot when the subscription starts; the live bytes
// from that point". A pane writes a byte to its own VT before it forwards it,
// so a picture taken after the byte carries its effect. Every byte a viewer
// received before its pane's picture landed is therefore spent: it is dropped,
// never replayed on top of the picture, or the viewer draws its effect twice.
// These tests hold the text a viewer would show, because the duplicate is the
// symptom and the frame order alone cannot see it.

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

// waitFetching blocks until a viewer has a picture fetch in flight for the
// pane, so a test can put output on a pane during its attach.
func (f *sizerFixture) waitFetching(t *testing.T, id string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		f.s.mu.Lock()
		busy := false
		for c := range f.s.clients {
			if c.role == wire.RoleViewer && c.fetching[id] != nil {
				busy = true
			}
		}
		f.s.mu.Unlock()
		if busy {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("no picture fetch for %s ever started", id)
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

// paneView is the terminal a test viewer draws from one pane's lane. It takes
// the frames internal/viewer takes, in the same order, so a test reads the
// text the operator would see.
type paneView struct {
	term *vt.Term
	// pictured records that the pane's picture has been applied, so a byte
	// after it is live output and not a byte before the picture.
	pictured bool
}

func newPaneView() *paneView {
	return &paneView{term: vt.NewTerm(80, 24)}
}

func (v *paneView) apply(t *testing.T, id string, m wire.Msg) {
	t.Helper()
	switch m.Type {
	case "screen":
		if err := v.term.Restore(m.VTSnap); err != nil {
			t.Fatalf("the %s picture does not restore: %v", id, err)
		}
		v.pictured = true
	case "bytes":
		v.term.Write(m.Data)
		v.term.Flush()
	}
}

func (v *paneView) row(y int) string {
	return v.term.Grid().Text(y)
}

// readLane reads the viewer's frames for one pane, applies each to view and
// reports the frame kinds in order. It stops once stop reports true, and it
// fails on a byte before the pane's picture: that is the lane's first rule.
func readLane(t *testing.T, c *sizerClient, id string, view *paneView, stop func(lane []string) bool) []string {
	t.Helper()
	var lane []string
	deadline := time.After(5 * time.Second)
	for !stop(lane) {
		select {
		case m, ok := <-c.frames:
			if !ok {
				t.Fatalf("the conn closed with the lane for %s at %v", id, lane)
			}
			if m.Target != id || (m.Type != "screen" && m.Type != "bytes") {
				continue
			}
			if m.Type == "bytes" && !view.pictured {
				t.Fatalf("bytes for %s arrived before its picture: lane %v", id, lane)
			}
			view.apply(t, id, m)
			lane = append(lane, m.Type)
		case <-deadline:
			t.Fatalf("the lane for %s never reached its mark: %v", id, lane)
		}
	}
	return lane
}

// drainLane reads the viewer's lane for one pane for d and reports the kinds.
// It is how a test proves no byte followed a picture.
func drainLane(t *testing.T, c *sizerClient, id string, view *paneView, d time.Duration) []string {
	t.Helper()
	var lane []string
	deadline := time.After(d)
	for {
		select {
		case m, ok := <-c.frames:
			if !ok {
				return lane
			}
			if m.Target != id || (m.Type != "screen" && m.Type != "bytes") {
				continue
			}
			if m.Type == "bytes" && !view.pictured {
				t.Fatalf("bytes for %s arrived before its picture: lane %v", id, lane)
			}
			view.apply(t, id, m)
			lane = append(lane, m.Type)
		case <-deadline:
			return lane
		}
	}
}

// settleFixtureClient attaches the sizing client and runs the pictures its
// attach arms, so no settle timer broadcasts into a lane the test reads.
func (f *sizerFixture) settleFixtureClient(t *testing.T) *sizerClient {
	t.Helper()
	tui := f.client(t, 100, 30)
	if !tui.waitSizer(t, true) {
		t.Fatal("the first client to attach was not made the sizing client")
	}
	f.waitClients(t, 1)
	for _, id := range []string{f.a, f.b} {
		f.waitSize(t, id, rectOf(t, f.s, id).W, rectOf(t, f.s, id).H)
		f.settlePicture(t, id)
	}
	return tui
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

// TestViewerNewPaneScreenBeforeBytes is repro A: a pane created after the
// viewer attaches gets its picture first, and the bytes the picture carries
// are spent, not replayed on top of it. The viewer's text draws the line once.
func TestViewerNewPaneScreenBeforeBytes(t *testing.T) {
	t.Parallel()
	f := newSizerFixture(t, "viewernewpane")
	f.settleFixtureClient(t)
	viewer := f.viewer(t, 200, 60, false)
	viewer.waitSnapshot(t)
	f.waitClients(t, 2)
	if got := collectScreens(t, viewer, 200*time.Millisecond); !got[f.a] || !got[f.b] {
		t.Fatalf("the viewer's attach screens = %v, want both panes", got)
	}

	// The session grows a pane after the subscription. The pane writes its
	// first line to its terminal, then forwards it. The viewer has no picture
	// for it, so the byte is spent: the fetch it triggers draws the line once.
	id := f.addPane(t)
	f.output(t, id, [][]byte{[]byte("hello\r\n")})

	view := newPaneView()
	lane := readLane(t, viewer, id, view, func(lane []string) bool { return len(lane) == 1 })
	if len(lane) != 1 || lane[0] != "screen" {
		t.Fatalf("the new pane's lane = %v, want one screen and no byte", lane)
	}
	if got := view.row(0); got != "hello" {
		t.Fatalf("the viewer's first row = %q, want the line once", got)
	}
	if got := view.row(1); got != "" {
		t.Fatalf("the viewer's second row = %q: the picture's line was drawn twice", got)
	}
	if extra := drainLane(t, viewer, id, view, 200*time.Millisecond); len(extra) != 0 {
		t.Fatalf("frames after the picture = %v, want none: the spent byte came back", extra)
	}

	// The live lane resumes on the picture's far side, whole and in order.
	f.output(t, id, [][]byte{[]byte("world\r\n"), []byte("again\r\n")})
	lane = readLane(t, viewer, id, view, func(lane []string) bool { return len(lane) == 2 })
	if len(lane) != 2 || lane[0] != "bytes" || lane[1] != "bytes" {
		t.Fatalf("the live lane = %v, want two byte frames", lane)
	}
	for i, want := range []string{"hello", "world", "again"} {
		if got := view.row(i); got != want {
			t.Fatalf("the viewer's row %d = %q, want %q", i, got, want)
		}
	}
	t.Logf("new pane %s: %v, rows hello/world/again", id, lane)
}

// TestViewerBusyPaneAttachDrawsLineOnce is repro B: a viewer attaches to a pane
// whose picture is slow, and output produced during the fetch is in that
// picture. The attach draws the line once.
func TestViewerBusyPaneAttachDrawsLineOnce(t *testing.T) {
	t.Parallel()
	f := newSizerFixture(t, "viewerbusy")
	f.settleFixtureClient(t)
	f.demons[f.a].setScreenDelay(300 * time.Millisecond)

	viewer := f.viewer(t, 200, 60, false)
	f.waitFetching(t, f.a)
	// The pane writes the line, then forwards it, while the viewer's attach
	// fetch is in flight. The picture taken after the write carries the line.
	f.output(t, f.a, [][]byte{[]byte("hello\r\n")})

	view := newPaneView()
	lane := drainLane(t, viewer, f.a, view, 700*time.Millisecond)
	if len(lane) == 0 {
		t.Fatal("the busy pane's picture never reached the viewer")
	}
	for _, kind := range lane {
		if kind != "screen" {
			t.Fatalf("the busy pane's lane = %v, want pictures only", lane)
		}
	}
	if got := view.row(0); got != "hello" {
		t.Fatalf("the viewer's first row = %q, want the line once", got)
	}
	if got := view.row(1); got != "" {
		t.Fatalf("the viewer's second row = %q: the attach drew the live line twice", got)
	}
	t.Logf("busy pane attach: %v, the line drawn once", lane)
}

// TestViewerBroadcastScreenSpendsWaitingByte is repro F2: a layout broadcast
// hands the viewer a picture while a byte is still unserved. The picture
// carries the byte, so the byte is spent and never follows the picture.
func TestViewerBroadcastScreenSpendsWaitingByte(t *testing.T) {
	t.Parallel()
	f := newSizerFixture(t, "viewerbroadcast")
	f.settleFixtureClient(t)
	viewer := f.viewer(t, 200, 60, false)
	viewer.waitSnapshot(t)
	f.waitClients(t, 2)
	collectScreens(t, viewer, 200*time.Millisecond)

	id := f.addPane(t)
	d := f.demons[id]
	d.setNoPicture(true)
	// The pane writes the line and forwards it. The viewer has no picture, so
	// the byte is spent, and the fetch it triggers fails.
	f.output(t, id, [][]byte{[]byte("old\r\n")})
	f.waitFetchSettled(t, id)

	// A layout broadcast hands the viewer a picture. It carries the line the
	// spent byte wrote, so nothing may follow the picture to draw it again.
	d.setNoPicture(false)
	f.s.broadcastScreens([]string{id})

	view := newPaneView()
	lane := drainLane(t, viewer, id, view, 300*time.Millisecond)
	if len(lane) == 0 {
		t.Fatal("the broadcast picture never reached the viewer")
	}
	for _, kind := range lane {
		if kind != "screen" {
			t.Fatalf("the broadcast lane = %v, want pictures only", lane)
		}
	}
	if got := view.row(0); got != "old" {
		t.Fatalf("the viewer's first row = %q, want the line once", got)
	}
	if got := view.row(1); got != "" {
		t.Fatalf("the viewer's second row = %q: the waiting byte followed the picture", got)
	}

	// Live output resumes on the picture's far side.
	f.output(t, id, [][]byte{[]byte("new\r\n")})
	lane = readLane(t, viewer, id, view, func(lane []string) bool { return len(lane) == 1 })
	if len(lane) != 1 || lane[0] != "bytes" {
		t.Fatalf("the lane after the broadcast picture = %v, want one byte frame", lane)
	}
	if got := view.row(1); got != "new" {
		t.Fatalf("the viewer's second row = %q, want the live line", got)
	}
	t.Logf("broadcast picture: %v, rows old/new", lane)
}

// TestViewerFailedFetchRetriedByNextByte: a picture that fails is not fatal.
// The next byte retries it and is spent as well; the retry's picture carries
// both lines, so nothing is lost and nothing is drawn twice.
func TestViewerFailedFetchRetriedByNextByte(t *testing.T) {
	t.Parallel()
	f := newSizerFixture(t, "viewerretry")
	f.settleFixtureClient(t)
	viewer := f.viewer(t, 200, 60, false)
	viewer.waitSnapshot(t)
	f.waitClients(t, 2)
	collectScreens(t, viewer, 200*time.Millisecond)

	id := f.addPane(t)
	d := f.demons[id]
	d.setNoPicture(true)
	f.output(t, id, [][]byte{[]byte("first\r\n")})
	f.waitFetchSettled(t, id)

	// The daemon answers again. The next byte retries the fetch; the picture
	// drawn after both writes carries both lines.
	d.setNoPicture(false)
	f.output(t, id, [][]byte{[]byte("second\r\n")})

	view := newPaneView()
	lane := readLane(t, viewer, id, view, func(lane []string) bool { return len(lane) == 1 })
	if len(lane) != 1 || lane[0] != "screen" {
		t.Fatalf("the retried lane = %v, want one screen", lane)
	}
	for i, want := range []string{"first", "second"} {
		if got := view.row(i); got != want {
			t.Fatalf("the viewer's row %d = %q after the retry, want %q", i, got, want)
		}
	}

	// The lane continues whole after the picture.
	f.output(t, id, [][]byte{[]byte("third\r\n")})
	lane = readLane(t, viewer, id, view, func(lane []string) bool { return len(lane) == 1 })
	if len(lane) != 1 || lane[0] != "bytes" {
		t.Fatalf("the lane after the retry = %v, want one byte frame", lane)
	}
	if got := view.row(2); got != "third" {
		t.Fatalf("the viewer's row 2 = %q, want the live line", got)
	}
	t.Logf("retried fetch: %v, rows first/second/third", lane)
}
