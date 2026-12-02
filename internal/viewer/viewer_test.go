package viewer

import (
	"context"
	"errors"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"dm/internal/layout"
	"dm/internal/vt"
	"dm/internal/wire"
)

// fakeSession scripts one server side per connection the viewer dials, in the
// order it dials them. Every script reads the attach frame first: the pipe is
// unbuffered, so a script that writes before it reads deadlocks the viewer.
type fakeSession struct {
	t       *testing.T
	mu      sync.Mutex
	scripts []func(net.Conn)
	dials   int
}

func (f *fakeSession) dial() (net.Conn, error) {
	f.mu.Lock()
	f.dials++
	if len(f.scripts) == 0 {
		f.mu.Unlock()
		return nil, errors.New("no such session")
	}
	script := f.scripts[0]
	f.scripts = f.scripts[1:]
	f.mu.Unlock()
	client, server := net.Pipe()
	go func() {
		defer func() { _ = server.Close() }()
		script(server)
	}()
	return client, nil
}

// dialsSeen is how many connections the viewer asked for.
func (f *fakeSession) dialsSeen() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.dials
}

// readAttach reads the one frame a viewer sends and checks its role. It returns
// the frame and reports whether it arrived.
func readAttach(t *testing.T, c net.Conn) (wire.Msg, bool) {
	t.Helper()
	m, err := wire.ReadMsg(c)
	if err != nil {
		t.Errorf("read attach: %v", err)
		return m, false
	}
	if m.Type != "attach" {
		t.Errorf("first frame is %q, want attach", m.Type)
	}
	if m.Role != wire.RoleViewer {
		t.Errorf("attach role is %q, want %q", m.Role, wire.RoleViewer)
	}
	if m.Input {
		t.Error("attach carries input rights, want a read only viewer")
	}
	return m, true
}

// writeFrames writes frames and ignores a broken pipe: the viewer may have
// cancelled and closed its end.
func writeFrames(c net.Conn, frames ...wire.Msg) {
	for _, m := range frames {
		if err := wire.WriteMsg(c, m); err != nil {
			return
		}
	}
}

// testSnapshot builds a snapshot that names each id as a pane of the active
// window. The version is the one the caller wants the viewer to check.
func testSnapshot(version int, ids ...string) *wire.Snapshot {
	snap := &wire.Snapshot{Version: version, Session: "test", Panes: []wire.PaneInfo{}}
	for _, id := range ids {
		snap.Panes = append(snap.Panes, wire.PaneInfo{ID: id, Rect: layout.Rect{W: 20, H: 3}})
	}
	return snap
}

// testScreen is a pane's screen after its program wrote text.
func testScreen(text string) *vt.Snapshot {
	term := vt.NewTerm(20, 3)
	term.Write([]byte(text))
	term.Flush()
	return term.Snapshot()
}

// waitPaneText polls until the pane's first line is want, so a test asserts the
// viewer's state and not its timing.
func waitPaneText(t *testing.T, v *Viewer, id, want string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	var last []string
	for time.Now().Before(deadline) {
		last = v.PaneText(id)
		if len(last) > 0 && last[0] == want {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("pane %s shows %q, want %q", id, last, want)
}

// runIn starts Run and returns a function that cancels it and waits for it to
// end.
func runIn(t *testing.T, v *Viewer) func() {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{}, 1)
	go func() { _ = v.Run(ctx); done <- struct{}{} }()
	return func() {
		cancel()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("Run did not end after cancel")
		}
	}
}

// TestAttachIsAReadOnlyViewer proves the one frame a viewer sends carries the
// viewer role and no input rights. It breaks if the viewer attaches as the
// sizing client, which would size the session, or asks for input.
func TestAttachIsAReadOnlyViewer(t *testing.T) {
	t.Parallel()
	f := &fakeSession{t: t}
	got := make(chan wire.Msg, 1)
	f.scripts = []func(net.Conn){func(c net.Conn) {
		m, ok := readAttach(t, c)
		if !ok {
			return
		}
		got <- m
		writeFrames(c, wire.Msg{Type: "snapshot", Snap: testSnapshot(1, "w1p1")})
		// Hold the connection: the test reads the frame it wanted.
		_, _ = wire.ReadMsg(c)
	}}
	v, err := New(Config{Dial: f.dial})
	if err != nil {
		t.Fatalf("viewer.New: %v", err)
	}
	stop := runIn(t, v)
	defer stop()
	select {
	case m := <-got:
		if m.Role != wire.RoleViewer || m.Input {
			t.Fatalf("attach is %+v, want the read only viewer role", m)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the viewer never attached")
	}
}

// TestUnknownStreamVersionIsRefused proves a version this build does not speak
// ends the run with an error naming it, and that it is not retried: a session
// of another version answers the second attach the same way.
func TestUnknownStreamVersionIsRefused(t *testing.T) {
	t.Parallel()
	f := &fakeSession{t: t}
	f.scripts = []func(net.Conn){func(c net.Conn) {
		if _, ok := readAttach(t, c); !ok {
			return
		}
		writeFrames(c, wire.Msg{Type: "snapshot", Snap: testSnapshot(99, "w1p1")})
		_, _ = wire.ReadMsg(c)
	}}
	v, err := New(Config{Dial: f.dial})
	if err != nil {
		t.Fatalf("viewer.New: %v", err)
	}
	runErr := v.Run(context.Background())
	if runErr == nil || !strings.Contains(runErr.Error(), "99") {
		t.Fatalf("Run = %v, want a refusal naming version 99", runErr)
	}
	if n := f.dialsSeen(); n != 1 {
		t.Fatalf("the viewer dialed %d times, want 1: an unknown version is not retried", n)
	}
}

// TestScreenThenBytesFillThePane proves the pane lane lands in order: the screen
// is the starting state and the bytes after it are applied to it. It breaks if
// bytes are written before the screen restores (the screen would wipe them) or
// into a terminal of another pane.
func TestScreenThenBytesFillThePane(t *testing.T) {
	t.Parallel()
	f := &fakeSession{t: t}
	gate := make(chan struct{})
	f.scripts = []func(net.Conn){func(c net.Conn) {
		if _, ok := readAttach(t, c); !ok {
			return
		}
		writeFrames(c,
			wire.Msg{Type: "snapshot", Snap: testSnapshot(1, "w1p1")},
			wire.Msg{Type: "screen", Target: "w1p1", VTSnap: testScreen("AB")},
		)
		// The bytes go only after the test saw the screen's own text, so a
		// viewer that applied them first cannot pass by a race.
		<-gate
		writeFrames(c, wire.Msg{Type: "bytes", Target: "w1p1", Data: []byte("CD")})
		_, _ = wire.ReadMsg(c)
	}}
	v, err := New(Config{Dial: f.dial})
	if err != nil {
		t.Fatalf("viewer.New: %v", err)
	}
	stop := runIn(t, v)
	defer stop()
	waitPaneText(t, v, "w1p1", "AB")
	if got := v.PaneText("w1p2"); got != nil {
		t.Fatalf("pane w1p2 has text %q, want none", got)
	}
	close(gate)
	waitPaneText(t, v, "w1p1", "ABCD")
}

// TestDroppedConnectionReconnects proves a socket that goes is a reconnect: the
// viewer attaches again, takes the fresh snapshot and the pane's new screen.
// It breaks if the viewer treats the drop as an exit, or if it keeps the old
// terminal instead of the re-sent screen.
func TestDroppedConnectionReconnects(t *testing.T) {
	t.Parallel()
	first, hold := make(chan struct{}), make(chan struct{})
	f := &fakeSession{t: t}
	f.scripts = []func(net.Conn){
		func(c net.Conn) {
			if _, ok := readAttach(t, c); !ok {
				return
			}
			writeFrames(c,
				wire.Msg{Type: "snapshot", Snap: testSnapshot(1, "w1p1")},
				wire.Msg{Type: "screen", Target: "w1p1", VTSnap: testScreen("first")},
			)
			<-first
		},
		func(c net.Conn) {
			if _, ok := readAttach(t, c); !ok {
				return
			}
			writeFrames(c,
				wire.Msg{Type: "snapshot", Snap: testSnapshot(1, "w1p1")},
				wire.Msg{Type: "screen", Target: "w1p1", VTSnap: testScreen("again")},
			)
			_, _ = wire.ReadMsg(c)
			<-hold
		},
	}
	v, err := New(Config{Dial: f.dial, Backoff: time.Millisecond})
	if err != nil {
		t.Fatalf("viewer.New: %v", err)
	}
	stop := runIn(t, v)
	defer func() {
		close(hold)
		stop()
	}()
	waitPaneText(t, v, "w1p1", "first")
	// Let the first connection go, so the viewer must dial again.
	close(first)
	waitPaneText(t, v, "w1p1", "again")
	if n := f.dialsSeen(); n != 2 {
		t.Fatalf("the viewer dialed %d times, want 2", n)
	}
}

// TestGivesUpAfterTheAttempts proves a session that never answers is reported,
// with the reason and the attempt count, instead of retried forever.
func TestGivesUpAfterTheAttempts(t *testing.T) {
	t.Parallel()
	dials := 0
	v, err := New(Config{
		Dial: func() (net.Conn, error) {
			dials++
			return nil, errors.New("no such session")
		},
		MaxAttempts: 3,
		Backoff:     time.Millisecond,
	})
	if err != nil {
		t.Fatalf("viewer.New: %v", err)
	}
	runErr := v.Run(context.Background())
	if !errors.Is(runErr, ErrGaveUp) {
		t.Fatalf("Run = %v, want ErrGaveUp", runErr)
	}
	if !strings.Contains(runErr.Error(), "no such session") || !strings.Contains(runErr.Error(), "3 attempts") {
		t.Fatalf("Run = %v, want the reason and the attempt count", runErr)
	}
	if dials != 3 {
		t.Fatalf("the viewer dialed %d times, want 3", dials)
	}
}

// TestNewNeedsADialer proves a viewer with no way to dial is refused, not run.
func TestNewNeedsADialer(t *testing.T) {
	t.Parallel()
	if _, err := New(Config{}); err == nil {
		t.Fatal("New accepted a Config with no Dial")
	}
}

// TestFreshSnapshotForgetsAnUnlistedPane proves the state lane owns the set of
// terminals: a reconnect's snapshot that no longer lists a pane drops that
// pane's terminal, so a caller cannot read a picture the session has stopped
// sending. It breaks if a stale terminal outlives its pane and a reader keeps
// showing a window that is gone.
func TestFreshSnapshotForgetsAnUnlistedPane(t *testing.T) {
	t.Parallel()
	// Every frame the viewer reports, in order. The test waits on this channel
	// instead of polling, so no assertion depends on how long a step takes.
	events := make(chan Event, 16)
	first, hold := make(chan struct{}), make(chan struct{})
	f := &fakeSession{t: t}
	f.scripts = []func(net.Conn){
		func(c net.Conn) {
			if _, ok := readAttach(t, c); !ok {
				return
			}
			writeFrames(c,
				wire.Msg{Type: "snapshot", Snap: testSnapshot(1, "w1p1", "w1p2")},
				wire.Msg{Type: "screen", Target: "w1p1", VTSnap: testScreen("one")},
				wire.Msg{Type: "screen", Target: "w1p2", VTSnap: testScreen("two")},
			)
			// Hold the connection until the test has read both screens, so the
			// drop it asks for is the one it saw.
			<-first
		},
		func(c net.Conn) {
			if _, ok := readAttach(t, c); !ok {
				return
			}
			writeFrames(c,
				wire.Msg{Type: "snapshot", Snap: testSnapshot(1, "w1p1")},
				wire.Msg{Type: "screen", Target: "w1p1", VTSnap: testScreen("again")},
			)
			_, _ = wire.ReadMsg(c)
			<-hold
		},
	}
	v, err := New(Config{
		Dial:    f.dial,
		Backoff: time.Millisecond,
		OnEvent: func(ev Event) error {
			events <- ev
			return nil
		},
	})
	if err != nil {
		t.Fatalf("viewer.New: %v", err)
	}
	stop := runIn(t, v)
	defer func() {
		close(hold)
		stop()
	}()

	// waitEvent takes frames until one matches, and fails on a budget no
	// correct viewer reaches.
	waitEvent := func(want string, match func(Event) bool) Event {
		t.Helper()
		deadline := time.After(2 * time.Second)
		for {
			select {
			case ev := <-events:
				if match(ev) {
					return ev
				}
			case <-deadline:
				t.Fatalf("the viewer reported no %s within 2s", want)
			}
		}
	}

	// Both panes carry a screen from the first connection, so each has a
	// terminal to lose.
	waitEvent("screen for w1p2", func(ev Event) bool {
		return ev.Type == EventScreen && ev.Pane == "w1p2"
	})
	if got := v.PaneText("w1p2"); len(got) == 0 || got[0] != "two" {
		t.Fatalf("pane w1p2 shows %q, want its first screen %q", got, "two")
	}
	if got := v.PaneText("w1p1"); len(got) == 0 || got[0] != "one" {
		t.Fatalf("pane w1p1 shows %q, want its first screen %q", got, "one")
	}

	// The socket goes. The viewer dials again and the fresh snapshot lists
	// w1p1 alone, so w1p2's terminal has no pane behind it any more.
	close(first)
	waitEvent("snapshot listing w1p1 alone", func(ev Event) bool {
		return ev.Type == EventSnapshot && ev.Snap != nil &&
			len(ev.Snap.Panes) == 1 && ev.Snap.Panes[0].ID == "w1p1"
	})
	if got := v.PaneText("w1p2"); got != nil {
		t.Fatalf("pane w1p2 still shows %q after a snapshot dropped it, want nil", got)
	}

	waitEvent("screen for w1p1", func(ev Event) bool {
		return ev.Type == EventScreen && ev.Pane == "w1p1"
	})
	if got := v.PaneText("w1p1"); len(got) == 0 || got[0] != "again" {
		t.Fatalf("pane w1p1 shows %q, want the re-sent screen %q", got, "again")
	}
	if got := v.PaneText("w1p2"); got != nil {
		t.Fatalf("pane w1p2 shows %q after the reconnect, want nil", got)
	}
	if n := f.dialsSeen(); n != 2 {
		t.Fatalf("the viewer dialed %d times, want 2", n)
	}
}

// waitPaneSize polls until the viewer's terminal for a pane is the given grid.
func waitPaneSize(t *testing.T, v *Viewer, id string, cols, rows int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	var last *vt.Snapshot
	for time.Now().Before(deadline) {
		last = v.PaneScreen(id)
		if last != nil && last.Cols == cols && last.Rows == rows {
			return
		}
		time.Sleep(time.Millisecond)
	}
	if last == nil {
		t.Fatalf("pane %s has no screen, want %dx%d", id, cols, rows)
	}
	t.Fatalf("pane %s is %dx%d, want %dx%d", id, last.Cols, last.Rows, cols, rows)
}

// TestStateLaneSizesTheTerminal proves a pane's grid is the state lane's: a
// picture of an older grid must not shrink a terminal the snapshot already
// sized, and a snapshot that moves the grid must resize it with no picture at
// all. This is what lets the server refuse a stale picture instead of dialling
// the pane again.
func TestStateLaneSizesTheTerminal(t *testing.T) {
	t.Parallel()
	f := &fakeSession{t: t}
	gate := make(chan struct{})
	screenSeen := make(chan struct{}, 1)
	f.scripts = []func(net.Conn){func(c net.Conn) {
		if _, ok := readAttach(t, c); !ok {
			return
		}
		snap := testSnapshot(1, "w1p1")
		snap.Panes[0].Cols, snap.Panes[0].Rows = 30, 5
		writeFrames(c,
			wire.Msg{Type: "snapshot", Snap: snap},
			wire.Msg{Type: "screen", Target: "w1p1", VTSnap: testScreen("AB")},
		)
		<-gate
		grown := testSnapshot(1, "w1p1")
		grown.Panes[0].Cols, grown.Panes[0].Rows = 40, 6
		writeFrames(c, wire.Msg{Type: "snapshot", Snap: grown})
		_, _ = wire.ReadMsg(c)
	}}
	v, err := New(Config{Dial: f.dial, OnEvent: func(ev Event) error {
		if ev.Type == EventScreen {
			select {
			case screenSeen <- struct{}{}:
			default:
			}
		}
		return nil
	}})
	if err != nil {
		t.Fatalf("viewer.New: %v", err)
	}
	stop := runIn(t, v)
	defer stop()
	select {
	case <-screenSeen:
	case <-time.After(2 * time.Second):
		t.Fatal("the pane's screen never reached the viewer")
	}
	// The screen is 20x3 and the state lane says 30x5: the state lane wins.
	waitPaneSize(t, v, "w1p1", 30, 5)
	if got := v.PaneText("w1p1"); len(got) == 0 || got[0] != "AB" {
		t.Fatalf("the pane text = %v, want the picture's AB", got)
	}
	close(gate)
	// A snapshot moves the grid with no picture after it.
	waitPaneSize(t, v, "w1p1", 40, 6)
}

// TestRecordsAsksForTheStreamAndCarriesItWhole proves the record mode: the
// viewer sends record-sub after its attach frame, and every record frame reaches
// the consumer as the session sent it, untouched.
func TestRecordsAsksForTheStreamAndCarriesItWhole(t *testing.T) {
	t.Parallel()
	f := &fakeSession{t: t}
	asked := make(chan wire.Msg, 1)
	f.scripts = []func(net.Conn){func(c net.Conn) {
		if _, ok := readAttach(t, c); !ok {
			return
		}
		// The pipe is unbuffered, so the request is read before the snapshot is
		// written: a real server reads in one goroutine and writes in another.
		m, err := wire.ReadMsg(c)
		if err != nil {
			return
		}
		asked <- m
		writeFrames(c, wire.Msg{Type: "snapshot", Snap: testSnapshot(wire.StreamVersion, "w1p1")})
		writeFrames(c, wire.Msg{Type: "resp", Action: "record-sub", ID: m.ID, OK: true})
		writeFrames(c, wire.Msg{Type: "record", Target: "w1p1",
			Rec: []byte(`{"v":1,"t":"line","seq":2,"w":"hard","s":[[0,"one record"]]}`)})
		// Hold the connection: the test reads the frame it wanted.
		_, _ = wire.ReadMsg(c)
	}}
	var records []Event
	var mu sync.Mutex
	v, err := New(Config{Dial: f.dial, Records: true, OnEvent: func(ev Event) error {
		if ev.Type == EventRecord {
			mu.Lock()
			records = append(records, ev)
			mu.Unlock()
		}
		return nil
	}})
	if err != nil {
		t.Fatalf("viewer.New: %v", err)
	}
	stop := runIn(t, v)
	defer stop()

	select {
	case m := <-asked:
		if m.Type != "req" || m.Action != "record-sub" {
			t.Fatalf("the viewer sent %+v, want the record subscription", m)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the viewer never asked for records")
	}

	deadline := time.Now().Add(2 * time.Second)
	for {
		mu.Lock()
		got := append([]Event(nil), records...)
		mu.Unlock()
		if len(got) > 0 {
			if got[0].Pane != "w1p1" {
				t.Errorf("the record event names %q, want the pane", got[0].Pane)
			}
			if want := `{"v":1,"t":"line","seq":2,"w":"hard","s":[[0,"one record"]]}`; string(got[0].Rec) != want {
				t.Errorf("the record event carries %s, want %s", got[0].Rec, want)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("no record event arrived")
		}
		time.Sleep(time.Millisecond)
	}
}

// TestRecordPaneAsksForThatPane proves a records viewer that names a pane puts
// the id on the subscription, so the session arms that pane alone.
func TestRecordPaneAsksForThatPane(t *testing.T) {
	t.Parallel()
	f := &fakeSession{t: t}
	asked := make(chan wire.Msg, 1)
	f.scripts = []func(net.Conn){func(c net.Conn) {
		if _, ok := readAttach(t, c); !ok {
			return
		}
		m, err := wire.ReadMsg(c)
		if err != nil {
			return
		}
		asked <- m
		writeFrames(c, wire.Msg{Type: "snapshot", Snap: testSnapshot(wire.StreamVersion, "w1p1")})
		writeFrames(c, wire.Msg{Type: "resp", Action: "record-sub", ID: m.ID, OK: true})
		_, _ = wire.ReadMsg(c)
	}}
	v, err := New(Config{Dial: f.dial, Records: true, RecordPane: "w1p1", OnEvent: func(Event) error { return nil }})
	if err != nil {
		t.Fatalf("viewer.New: %v", err)
	}
	stop := runIn(t, v)
	defer stop()

	select {
	case m := <-asked:
		if m.Action != "record-sub" {
			t.Fatalf("the viewer sent %q, want the record subscription", m.Action)
		}
		if m.Target != "w1p1" {
			t.Fatalf("the subscription names %q, want the pane it was told to draw", m.Target)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the viewer never asked for records")
	}
}

// TestCellModeSendsNoRequest proves the default viewer still sends one frame: the
// record subscription belongs to the mode that asked for it.
func TestCellModeSendsNoRequest(t *testing.T) {
	t.Parallel()
	f := &fakeSession{t: t}
	f.scripts = []func(net.Conn){func(c net.Conn) {
		if _, ok := readAttach(t, c); !ok {
			return
		}
		writeFrames(c, wire.Msg{Type: "snapshot", Snap: testSnapshot(wire.StreamVersion, "w1p1")})
		// Whatever arrives next is not the attach: a second frame is the bug.
		_ = c.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
		if m, err := wire.ReadMsg(c); err == nil {
			t.Errorf("the cell viewer sent a second frame: %+v", m)
		}
	}}
	v, err := New(Config{Dial: f.dial})
	if err != nil {
		t.Fatalf("viewer.New: %v", err)
	}
	stop := runIn(t, v)
	defer stop()
	// Let the script's own check run before the cleanup cancels the run.
	time.Sleep(400 * time.Millisecond)
}
