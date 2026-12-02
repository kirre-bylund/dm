package server

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"dm/internal/layout"
	"dm/internal/session"
	"dm/internal/viewer"
	"dm/internal/vt"
	"dm/internal/wire"
)

// A viewer subscribes to the whole session, not to the window the TUI draws.
// Its picture at attach covers every pane in every workspace and every window;
// a pane that appears later gets a picture before it gets a byte. The sizing
// client keeps the burst it has always had: the active window's panes.
//
// The lane's boundary is the pane's publish count. A pane writes a frame to its
// VT, then forwards it with the count after its own forward; a picture carries
// the count it was taken at, read under the same lock. So a frame at or before
// the picture's count is in the picture and is spent, and a frame after it is
// live and must follow the picture. A frame with no count is unprovable and is
// kept. These tests hold the text a viewer would show, because the duplicate or
// the hole is the symptom and the frame order alone cannot see it.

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
		f.newDaemon(t, id)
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
	return f.addPaneWith(t, nil)
}

// addPaneWith appends one pane like addPane and runs configure on its daemon
// before the server adopts it, so a test can start the pane muted or with a
// picture held.
func (f *sizerFixture) addPaneWith(t *testing.T, configure func(*sizerDaemon)) string {
	t.Helper()
	f.s.mu.Lock()
	win := f.s.st.ActiveWindow()
	id := win.NewPaneID()
	f.s.st.Panes[id] = &session.PaneState{}
	layout.SplitLeaf(win.Root, f.b, "right", id, 0)
	f.s.mu.Unlock()
	d := f.newDaemon(t, id)
	if configure != nil {
		configure(d)
	}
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
			if m.Type == "screen" || m.Type == "scrub" {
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
	// seq is the count of the last picture applied.
	seq uint64
}

func newPaneView() *paneView {
	return &paneView{term: vt.NewTerm(80, 24)}
}

func (v *paneView) apply(t *testing.T, id string, m wire.Msg) {
	t.Helper()
	switch m.Type {
	case "screen", "scrub":
		if err := v.term.Restore(m.VTSnap); err != nil {
			t.Fatalf("the %s picture does not restore: %v", id, err)
		}
		v.pictured = true
		v.seq = m.Seq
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
			if m.Target != id || (m.Type != "screen" && m.Type != "bytes" && m.Type != "scrub") {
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
// It is how a test proves no byte followed a picture it did not belong behind.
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
			if m.Target != id || (m.Type != "screen" && m.Type != "bytes" && m.Type != "scrub") {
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

// waitTaken blocks until a held picture has been taken, or fails.
func waitTaken(t *testing.T, taken <-chan struct{}) {
	t.Helper()
	select {
	case <-taken:
	case <-time.After(5 * time.Second):
		t.Fatal("the picture fetch never took its snapshot")
	}
}

// waitSubscribed blocks until the real viewer has taken the session snapshot
// and a picture of the pane, so a test starts from a known state.
func waitSubscribed(t *testing.T, v *viewer.Viewer, id string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if v.Snapshot() != nil && v.PaneScreen(id) != nil {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("the viewer never took a picture of %s", id)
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

// TestViewerNewPaneAdoptPicturesIt: a pane created after the viewer attaches
// is pictured at once, while it is still quiet, and its first output is live on
// that picture's far side. The viewer draws each line once.
func TestViewerNewPaneAdoptPicturesIt(t *testing.T) {
	t.Parallel()
	f := newSizerFixture(t, "viewernewpane")
	f.settleFixtureClient(t)
	viewer := f.viewer(t, 200, 60, false)
	viewer.waitSnapshot(t)
	f.waitClients(t, 2)
	if got := collectScreens(t, viewer, 200*time.Millisecond); !got[f.a] || !got[f.b] {
		t.Fatalf("the viewer's attach screens = %v, want both panes", got)
	}

	// The session grows a pane after the subscription. The adopt fetches its
	// picture at once, even though the new pane has nothing to say yet.
	id := f.addPane(t)
	view := newPaneView()
	lane := readLane(t, viewer, id, view, func(lane []string) bool { return len(lane) == 1 })
	if len(lane) != 1 || lane[0] != "screen" {
		t.Fatalf("the new pane's lane = %v, want its quiet picture", lane)
	}
	if got := view.row(0); got != "" {
		t.Fatalf("the quiet pane's row 0 = %q, want empty", got)
	}

	// Its first output is live on the picture's far side.
	f.output(t, id, [][]byte{[]byte("hello\r\n")})
	lane = readLane(t, viewer, id, view, func(lane []string) bool { return len(lane) == 1 })
	if len(lane) != 1 || lane[0] != "bytes" {
		t.Fatalf("the first output's lane = %v, want one byte frame", lane)
	}
	if got := view.row(0); got != "hello" {
		t.Fatalf("the viewer's first row = %q, want the line once", got)
	}
	if got := view.row(1); got != "" {
		t.Fatalf("the viewer's second row = %q: the line was drawn twice", got)
	}

	// The lane continues whole and in order.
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
	t.Logf("new pane %s: quiet picture, then %v", id, lane)
}

// TestViewerAttachKeepsGapOutput is the attach-path window: the pane takes its
// picture, and then publishes a line before the reply is written. The picture
// cannot carry that line, so the viewer must take it after the picture. This is
// the order internal/pane leaves open between its snapshot and its write.
func TestViewerAttachKeepsGapOutput(t *testing.T) {
	t.Parallel()
	f := newSizerFixture(t, "viewerattachgap")
	f.settleFixtureClient(t)
	// The pane already shows one line before the viewer arrives.
	f.output(t, f.a, [][]byte{[]byte("before\r\n")})

	taken, release := f.demons[f.a].holdNextScreen()
	viewer := f.viewer(t, 200, 60, false)
	waitTaken(t, taken)
	// The picture is taken and held. The pane publishes in the window before
	// the reply, so the picture does not carry this line.
	f.output(t, f.a, [][]byte{[]byte("gap\r\n")})
	release()

	view := newPaneView()
	lane := readLane(t, viewer, f.a, view, func(lane []string) bool {
		return len(lane) >= 2 && lane[len(lane)-1] == "bytes"
	})
	if lane[len(lane)-2] != "screen" {
		t.Fatalf("the gap lane = %v, want a picture before the published line", lane)
	}
	for i, want := range []string{"before", "gap"} {
		if got := view.row(i); got != want {
			t.Fatalf("the viewer's row %d = %q, want %q", i, got, want)
		}
	}
	if got := view.row(2); got != "" {
		t.Fatalf("the viewer's row 2 = %q: the gap line was drawn twice", got)
	}
	t.Logf("attach gap: %v, rows before/gap", lane)
}

// TestViewerBroadcastScreenKeepsGapOutput is the broadcast-path window: a
// layout picture is taken, a line is published, and the reply lands with a
// count older than the line the viewer already took. The older picture is
// refused, so the line is neither lost nor drawn twice.
func TestViewerBroadcastScreenKeepsGapOutput(t *testing.T) {
	t.Parallel()
	f := newSizerFixture(t, "viewerbcastgap")
	f.settleFixtureClient(t)
	f.output(t, f.a, [][]byte{[]byte("before\r\n")})
	viewer := f.viewer(t, 200, 60, false)
	viewer.waitSnapshot(t)
	f.waitClients(t, 2)
	view := newPaneView()
	readLane(t, viewer, f.a, view, func(lane []string) bool { return len(lane) == 1 })
	// Consume any settle picture the attach left behind, so the held picture
	// is the only screen this step can take.
	drainLane(t, viewer, f.a, view, 150*time.Millisecond)

	taken, release := f.demons[f.a].holdNextScreen()
	done := make(chan struct{})
	go func() {
		defer close(done)
		f.s.broadcastScreens([]string{f.a})
	}()
	waitTaken(t, taken)
	// The picture is taken and held. This line is published after it, and the
	// viewer already holds a picture, so it is live at once.
	f.output(t, f.a, [][]byte{[]byte("gap\r\n")})
	release()
	<-done

	// The viewer's own picture already carries "before", and the held picture
	// is older than the "gap" frame, so it is refused and nothing refetches
	// it: the grid is the state lane's business, so a refused repaint costs
	// nothing and the live line stands.
	lane := drainLane(t, viewer, f.a, view, 300*time.Millisecond)
	if len(lane) != 1 || lane[0] != "bytes" {
		t.Fatalf("the broadcast gap lane = %v, want the live line only", lane)
	}
	for i, want := range []string{"before", "gap"} {
		if got := view.row(i); got != want {
			t.Fatalf("the viewer's row %d = %q, want %q", i, got, want)
		}
	}
	if got := view.row(2); got != "" {
		t.Fatalf("the viewer's row 2 = %q: the stale picture repainted over the line", got)
	}
	t.Logf("broadcast gap: %v, rows before/gap", lane)
}

// TestViewerBroadcastScreenSpendsWaitingByte: a failed fetch leaves a frame
// waiting, and the layout picture taken after it carries that frame. The
// picture spends it, and the live output after the picture follows.
func TestViewerBroadcastScreenSpendsWaitingByte(t *testing.T) {
	t.Parallel()
	f := newSizerFixture(t, "viewerbroadcast")
	f.settleFixtureClient(t)
	viewer := f.viewer(t, 200, 60, false)
	viewer.waitSnapshot(t)
	f.waitClients(t, 2)
	collectScreens(t, viewer, 200*time.Millisecond)

	id := f.addPaneWith(t, func(d *sizerDaemon) { d.setNoPicture(true) })
	d := f.demons[id]
	// The pane writes the line and forwards it. The viewer has no picture, so
	// the frame waits, and the fetch it triggers fails.
	f.output(t, id, [][]byte{[]byte("old\r\n")})
	f.waitFetchSettled(t, id)

	// A layout broadcast hands the viewer the picture taken after the frame,
	// so the frame is spent and nothing may follow the picture to draw it.
	d.setNoPicture(false)
	f.s.broadcastScreens([]string{id})

	view := newPaneView()
	lane := drainLane(t, viewer, id, view, 300*time.Millisecond)
	if len(lane) == 0 {
		t.Fatal("the broadcast picture never reached the viewer")
	}
	for _, kind := range lane {
		if kind != "screen" && kind != "scrub" {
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
// The next byte retries it; the retry's picture carries both lines, so nothing
// is lost and nothing is drawn twice.
func TestViewerFailedFetchRetriedByNextByte(t *testing.T) {
	t.Parallel()
	f := newSizerFixture(t, "viewerretry")
	f.settleFixtureClient(t)
	viewer := f.viewer(t, 200, 60, false)
	viewer.waitSnapshot(t)
	f.waitClients(t, 2)
	collectScreens(t, viewer, 200*time.Millisecond)

	id := f.addPaneWith(t, func(d *sizerDaemon) { d.setNoPicture(true) })
	d := f.demons[id]
	f.output(t, id, [][]byte{[]byte("first\r\n")})
	f.waitFetchSettled(t, id)

	// The daemon answers again. The next byte retries the fetch; the picture
	// drawn after both writes carries both lines.
	d.setNoPicture(false)
	f.output(t, id, [][]byte{[]byte("second\r\n")})

	view := newPaneView()
	lane := readLane(t, viewer, id, view, func(lane []string) bool { return len(lane) == 1 })
	if len(lane) != 1 || lane[0] != "screen" {
		t.Fatalf("the retried lane = %v, want one picture", lane)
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

// TestViewerKeepsByteWithoutSeq: a pane that predates the publish count carries
// none, so the server cannot prove any byte spent and must keep it.
func TestViewerKeepsByteWithoutSeq(t *testing.T) {
	t.Parallel()
	f := newSizerFixture(t, "viewerlegacy")
	f.settleFixtureClient(t)
	f.demons[f.a].setLegacy(true)
	viewer := f.viewer(t, 200, 60, false)
	viewer.waitSnapshot(t)
	f.waitClients(t, 2)
	view := newPaneView()
	readLane(t, viewer, f.a, view, func(lane []string) bool { return len(lane) == 1 })
	drainLane(t, viewer, f.a, view, 150*time.Millisecond)

	// The picture carries no count, so this frame is unprovable: it lands.
	f.output(t, f.a, [][]byte{[]byte("legacy\r\n")})
	lane := readLane(t, viewer, f.a, view, func(lane []string) bool {
		return len(lane) > 0 && lane[len(lane)-1] == "bytes"
	})
	if lane[len(lane)-1] != "bytes" {
		t.Fatalf("the uncounted lane = %v, want the byte kept", lane)
	}
	if got := view.row(0); got != "legacy" {
		t.Fatalf("the viewer's first row = %q, want the uncounted line", got)
	}
	t.Logf("no count: %v, the byte kept", lane)
}

// TestViewerPaneRestartRedrawsFromZero: a pane's process is replaced, so its
// forward count starts over. The counts a viewer holds from the old process
// must not mark the new pane's first frames spent: the viewer re-takes the
// picture and the new output lands on it.
func TestViewerPaneRestartRedrawsFromZero(t *testing.T) {
	t.Parallel()
	f := newSizerFixture(t, "viewerrestart")
	f.settleFixtureClient(t)
	viewer := f.viewer(t, 200, 60, false)
	viewer.waitSnapshot(t)
	f.waitClients(t, 2)
	view := newPaneView()
	readLane(t, viewer, f.a, view, func(lane []string) bool { return len(lane) == 1 })
	drainLane(t, viewer, f.a, view, 150*time.Millisecond)
	f.output(t, f.a, [][]byte{[]byte("old\r\n")})
	readLane(t, viewer, f.a, view, func(lane []string) bool { return len(lane) == 1 })
	if got := view.row(0); got != "old" {
		t.Fatalf("the viewer's first row = %q before the restart, want old", got)
	}

	// The pane's process is replaced. Its count starts from zero, so the
	// counts the viewer holds no longer order its frames.
	f.s.mu.Lock()
	_ = f.s.panes[f.a].c.Close()
	delete(f.s.panes, f.a)
	f.s.mu.Unlock()
	f.demons[f.a].stop()
	f.newDaemon(t, f.a)
	if err := f.s.ensurePane(f.a); err != nil {
		t.Fatalf("ensurePane %s: %v", f.a, err)
	}

	// The adopt clears the counts the old process left and fetches the new
	// pane's picture at once, so a quiet restart is drawn with no byte.
	lane := readLane(t, viewer, f.a, view, func(lane []string) bool { return len(lane) == 1 })
	if len(lane) != 1 || lane[0] != "screen" {
		t.Fatalf("the restart lane = %v, want the fresh picture", lane)
	}
	if got := view.row(0); got != "" {
		t.Fatalf("the new pane's row 0 = %q, want the old line gone", got)
	}

	// The new process writes its first line and forwards it as count 1. The
	// viewer's pictures were dropped with the old process, so the line is live
	// on the new count rather than spent on the old one.
	f.output(t, f.a, [][]byte{[]byte("new\r\n")})
	lane = readLane(t, viewer, f.a, view, func(lane []string) bool { return len(lane) == 1 })
	if len(lane) != 1 || lane[0] != "bytes" {
		t.Fatalf("the restart lane = %v, want the line live", lane)
	}
	if got := view.row(0); got != "new" {
		t.Fatalf("the viewer's first row = %q after the restart, want new", got)
	}

	// The lane continues on the new process's counts.
	f.output(t, f.a, [][]byte{[]byte("later\r\n")})
	lane = readLane(t, viewer, f.a, view, func(lane []string) bool { return len(lane) == 1 })
	if len(lane) != 1 || lane[0] != "bytes" {
		t.Fatalf("the lane after the restart = %v, want one byte frame", lane)
	}
	if got := view.row(1); got != "later" {
		t.Fatalf("the viewer's row 1 = %q, want the live line", got)
	}
	t.Logf("pane restart: fresh picture, then %v", lane)
}

// TestViewerGridComesFromStateLane proves E1 with the reviewer's shape: a pane
// publishes a line in every picture reply window, the sizing client claims a
// new size, and the viewer must end at the pane's grid with the server's pane
// dials bounded. The viewer is the real internal/viewer, not a mirror of it, so
// the terminal and the text are the consumer's own.
func TestViewerGridComesFromStateLane(t *testing.T) {
	t.Parallel()
	f := newSizerFixture(t, "viewergrid")
	tui := f.settleFixtureClient(t)
	id := f.addPane(t)

	// A real viewer subscribes through the server's own serve loop.
	srv, cli := net.Pipe()
	go f.s.serve(srv)
	ctx, cancel := context.WithCancel(context.Background())
	v, err := viewer.New(viewer.Config{Dial: func() (net.Conn, error) { return cli, nil }})
	if err != nil {
		t.Fatalf("viewer.New: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- v.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		_ = cli.Close()
		select {
		case err := <-done:
			if err != nil && !errors.Is(err, context.Canceled) {
				t.Errorf("the viewer stopped with: %v", err)
			}
		case <-time.After(3 * time.Second):
			t.Error("the viewer did not stop")
		}
	})
	waitSubscribed(t, v, id)
	f.waitClients(t, 2)

	d := f.demons[id]
	if screen := v.PaneScreen(id); screen == nil || screen.Cols < 1 || screen.Rows < 1 {
		t.Fatalf("the viewer has no picture of %s to start from", id)
	}

	// The pane publishes a line in every picture reply window, and the sizing
	// client claims a new size. The claim moves the pane's grid; the state lane
	// is what must carry it to the viewer.
	d.setAlways(true)
	before := d.dials()
	tui.send(t, wire.Msg{Type: "resize", Target: id, Cols: 94, Rows: 24})
	time.Sleep(400 * time.Millisecond)
	d.setAlways(false)
	dials := d.dials() - before

	pcols, prows := d.size()
	screen := v.PaneScreen(id)
	vcols, vrows := screen.Cols, screen.Rows
	t.Logf("400ms under sustained output: %d pane dials, viewer %dx%d, pane %dx%d",
		dials, vcols, vrows, pcols, prows)

	if dials > 20 {
		t.Fatalf("%d pane dials in 400ms: a refused picture dialled the pane without bound", dials)
	}
	if vcols != pcols || vrows != prows {
		t.Fatalf("the viewer ends at %dx%d, the pane at %dx%d: the state lane did not size it",
			vcols, vrows, pcols, prows)
	}
	// Each line the reply windows published is drawn once: the viewer's text
	// is the pane's text, line for line.
	got, want := v.PaneText(id), d.lines()
	if len(got) != len(want) {
		t.Fatalf("the viewer has %d lines, the pane %d", len(got), len(want))
	}
	for y := range want {
		if got[y] != want[y] {
			t.Fatalf("line %d reads %q to the viewer and %q to the pane", y, got[y], want[y])
		}
	}
}

// TestViewerSpendsLiveFrameThePictureCovers is D2: a frame the viewer's picture
// already carries, delivered live, is spent. The viewer draws its line once.
func TestViewerSpendsLiveFrameThePictureCovers(t *testing.T) {
	t.Parallel()
	f := newSizerFixture(t, "viewerspent")
	f.settleFixtureClient(t)
	// The pane writes the line before the viewer arrives, so the attach
	// picture is taken after it and carries it.
	f.output(t, f.a, [][]byte{[]byte("once\r\n")})
	viewer := f.viewer(t, 200, 60, false)
	viewer.waitSnapshot(t)
	f.waitClients(t, 2)
	view := newPaneView()
	readLane(t, viewer, f.a, view, func(lane []string) bool { return len(lane) == 1 })
	drainLane(t, viewer, f.a, view, 150*time.Millisecond)
	if got := view.row(0); got != "once" {
		t.Fatalf("the viewer's first row = %q, want the picture's line", got)
	}

	// The same frame arrives live, with the count the picture was taken at. It
	// is spent: the picture carries it, and delivering it would draw it again.
	f.s.broadcastBytes(wire.Msg{Type: "bytes", Target: f.a, Seq: view.seq, Data: []byte("once\r\n")})
	if lane := drainLane(t, viewer, f.a, view, 200*time.Millisecond); len(lane) != 0 {
		t.Fatalf("frames after the picture = %v, want none: the spent frame came back", lane)
	}
	if got := view.row(0); got != "once" {
		t.Fatalf("the viewer's first row = %q, want the line once", got)
	}
	if got := view.row(1); got != "" {
		t.Fatalf("the viewer's second row = %q: the spent frame was drawn", got)
	}
	t.Logf("spent frame at count %d dropped: rows once/empty", view.seq)
}

// TestViewerRedialKeepsHeldPicture is H1's repro. A viewer attaches while the
// picture fetch for a pane in a non-active window is held. The pane's conn is
// redialled: a new conn to the same daemon, whose publish count continues. The
// held picture must survive, and the redial's resync must picture the pane
// again, so the viewer ends pictured with the pane's text.
func TestViewerRedialKeepsHeldPicture(t *testing.T) {
	t.Parallel()
	f, outside := newScopeFixture(t, "viewerredial")
	f.settleFixtureClient(t)
	near := outside[0]
	f.output(t, near, [][]byte{[]byte("old\r\n")})

	taken, release := f.demons[near].holdNextScreen()
	viewer := f.viewer(t, 200, 60, false)
	waitTaken(t, taken)

	// The attach's fetch for the non-active pane is in flight. Redial the conn
	// while it is, the way the watcher does after a lost connection.
	f.s.mu.Lock()
	old := f.s.panes[near]
	f.s.mu.Unlock()
	if _, err := f.s.redialPane(near, old); err != nil {
		t.Fatalf("redialPane %s: %v", near, err)
	}
	release()

	viewer.waitSnapshot(t)
	f.waitClients(t, 2)
	view := newPaneView()
	lane := readLane(t, viewer, near, view, func(lane []string) bool { return len(lane) >= 1 })
	if !view.pictured {
		t.Fatalf("the viewer took frames for %s but no picture: lane %v", near, lane)
	}
	if got := view.row(0); got != "old" {
		t.Fatalf("the viewer's first row = %q after the redial, want the pane's line", got)
	}
	if got := view.row(1); got != "" {
		t.Fatalf("the viewer's second row = %q: the line was drawn twice", got)
	}
	t.Logf("redial kept %s pictured: lane %v, rows old/", near, lane)
}

// TestViewerInFlightPictureSurvivesAConnReplacement proves the generation is
// what tells a redial from an adopt: a new conn to the same daemon keeps the
// generation, so the picture a fetch already read is delivered even though the
// conn pointer moved. No resync helps here on purpose.
func TestViewerInFlightPictureSurvivesAConnReplacement(t *testing.T) {
	t.Parallel()
	f, outside := newScopeFixture(t, "viewergen")
	f.settleFixtureClient(t)
	near := outside[0]
	f.output(t, near, [][]byte{[]byte("old\r\n")})

	taken, release := f.demons[near].holdNextScreen()
	viewer := f.viewer(t, 200, 60, false)
	waitTaken(t, taken)

	// Replace the conn with a fresh dial to the same daemon, the install half
	// of a redial, without the resync that a redial runs.
	c, err := net.DialTimeout("unix", f.s.st.PaneSock(near), time.Second)
	if err != nil {
		t.Fatalf("dial %s: %v", near, err)
	}
	f.s.mu.Lock()
	old := f.s.panes[near]
	f.s.panes[near] = &paneConn{id: near, c: c, st: old.status(),
		sendTimeout: paneSendTimeout, installedAt: time.Now()}
	f.s.mu.Unlock()
	_ = old.c.Close()
	release()

	viewer.waitSnapshot(t)
	f.waitClients(t, 2)
	view := newPaneView()
	lane := readLane(t, viewer, near, view, func(lane []string) bool { return len(lane) >= 1 })
	if got := view.row(0); got != "old" {
		t.Fatalf("the viewer's first row = %q after the conn replacement, want the pane's line", got)
	}
	t.Logf("conn replacement kept the in-flight picture: lane %v", lane)
}

// TestViewerResyncCoversTheSession proves a viewer's resync pictures every pane
// of the session, not only the active window's. A quiet pane in another window
// has no byte to trigger a fetch, so the resync is its only picture.
func TestViewerResyncCoversTheSession(t *testing.T) {
	t.Parallel()
	f, outside := newScopeFixture(t, "viewerresync")
	tui := f.settleFixtureClient(t)
	viewer := f.viewer(t, 200, 60, false)
	viewer.waitSnapshot(t)
	f.waitClients(t, 2)
	view := newPaneView()
	readLane(t, viewer, f.a, view, func(lane []string) bool { return len(lane) == 1 })
	drainLane(t, viewer, outside[0], newPaneView(), 200*time.Millisecond)

	// The TUI keeps the active window's burst.
	collectScreens(t, tui, 200*time.Millisecond)
	f.s.resync()

	near := outside[0]
	view = newPaneView()
	lane := readLane(t, viewer, near, view, func(lane []string) bool { return len(lane) == 1 })
	if len(lane) != 1 || lane[0] != "screen" {
		t.Fatalf("the resync lane for %s = %v, want its picture", near, lane)
	}
	// The sizing client's burst is still the active window's.
	extra := collectScreens(t, tui, 200*time.Millisecond)
	for _, id := range outside {
		if extra[id] {
			t.Fatalf("the resync sent the sizing client a picture for %s", id)
		}
	}
	t.Logf("resync pictured the non-active pane %s; sizing client screens %v", near, extra)
}

// manyOutsideFixture is the sizer fixture with a second, non-active window of n
// panes, each behind a fake daemon, so a test can count what a mutation dials
// outside the active window.
func manyOutsideFixture(t *testing.T, n int) (*sizerFixture, []string) {
	t.Helper()
	f := newSizerFixture(t, "vieweroutside")
	f.s.mu.Lock()
	st := f.s.st
	w := &session.Window{ID: st.NewWindowID(), Name: "two"}
	ids := make([]string, 0, n)
	kids := make([]*layout.Node, 0, n)
	for i := 0; i < n; i++ {
		id := w.NewPaneID()
		ids = append(ids, id)
		kids = append(kids, &layout.Node{Pane: id})
		st.Panes[id] = &session.PaneState{}
	}
	w.Root = &layout.Node{Dir: "row", Kids: kids}
	w.Focus = ids[0]
	st.ActiveWorkspace().Windows = append(st.ActiveWorkspace().Windows, w)
	f.s.mu.Unlock()
	for _, id := range ids {
		f.newDaemon(t, id)
		if err := f.s.ensurePane(id); err != nil {
			t.Fatalf("ensurePane %s: %v", id, err)
		}
	}
	return f, ids
}

// TestResyncWithNoViewerDialsNothing is I1: a resync runs on every focus, split,
// close, window switch and zoom, and a TUI-only session must not dial the panes
// outside the active window for a viewer that is not there. The time is logged
// so the cost of the dials shows when the guard is removed.
func TestResyncWithNoViewerDialsNothing(t *testing.T) {
	t.Parallel()
	const outsidePanes = 12
	f, outside := manyOutsideFixture(t, outsidePanes)
	f.settleFixtureClient(t)
	before := make(map[string]int, len(outside))
	for _, id := range outside {
		before[id] = f.demons[id].dials()
	}

	start := time.Now()
	f.s.resync()
	elapsed := time.Since(start)

	extra := 0
	for _, id := range outside {
		extra += f.demons[id].dials() - before[id]
	}
	t.Logf("resync with no viewer: %d non-active panes dialled, %v", extra, elapsed)
	if extra != 0 {
		t.Fatalf("a resync with no viewer dialled %d non-active panes, want 0", extra)
	}
}
