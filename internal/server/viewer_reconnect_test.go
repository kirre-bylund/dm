package server

import (
	"bytes"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"dm/internal/wire"
)

// A viewer is a subscription, so a dropped connection costs it a picture, not
// its place in the session: it dials again and reads a fresh snapshot, a fresh
// screen per pane and then the pane's live bytes, whole. Nothing else moves.
// The same conn cannot take another role, and a reconnect that tries is
// refused.

// paneOutput fans out the frames a pane's watcher sends for its output. The
// fixture's fake daemon answers every request the attach and the picture
// handshake make and never writes on its own, so the test runs the one call
// watchConn makes for a byte frame: s.broadcastLocked under s.mu. The frames
// then take the live path a reconnected client reads: the queue and the
// writer.
func paneOutput(t *testing.T, s *server, id string, frames [][]byte) {
	t.Helper()
	for _, data := range frames {
		s.mu.Lock()
		s.broadcastLocked(wire.Msg{Type: "bytes", Target: id, Data: data})
		s.mu.Unlock()
	}
}

// liveBatch is one burst of pane output: n frames, each tagged, so a missing or
// reordered frame shows in the bytes the client took. It reports the frames to
// send and the concatenation they owe the client.
func liveBatch(tag byte, n int) ([][]byte, []byte) {
	frames := make([][]byte, n)
	var all []byte
	for i := range frames {
		frames[i] = []byte(fmt.Sprintf("%c%02d-%s\r\n", tag, i, strings.Repeat(string(tag), 500)))
		all = append(all, frames[i]...)
	}
	return frames, all
}

// waitAttachPicture reads the picture an attach owes: one snapshot, then one
// screen per pane at the size its pty holds. A screen at another size is a
// stale picture. The frames it read ride in the failure line, so a red run says
// where the sequence stopped.
func waitAttachPicture(t *testing.T, c *sizerClient, sizes map[string][2]int) *wire.Snapshot {
	t.Helper()
	var snap *wire.Snapshot
	seen := map[string]int{}
	var read []string
	deadline := time.After(3 * time.Second)
	for snap == nil || len(seen) != len(sizes) {
		select {
		case m, ok := <-c.frames:
			if !ok {
				t.Fatalf("the conn closed mid-picture after %v", read)
			}
			read = append(read, describeFrame(m))
			switch m.Type {
			case "snapshot":
				if m.Snap != nil && snap == nil {
					snap = m.Snap
				}
			case "screen":
				size, owed := sizes[m.Target]
				if !owed {
					t.Fatalf("a screen for a pane the attach owed nothing: %s, frames read %v", describeFrame(m), read)
				}
				if m.VTSnap == nil {
					t.Fatalf("the %s screen carried no picture, frames read %v", m.Target, read)
				}
				if m.VTSnap.Cols != size[0] || m.VTSnap.Rows != size[1] {
					t.Fatalf("the %s screen is %dx%d, want %dx%d: a stale picture, frames read %v",
						m.Target, m.VTSnap.Cols, m.VTSnap.Rows, size[0], size[1], read)
				}
				if seen[m.Target] > 0 {
					t.Fatalf("a second %s screen for one attach, frames read %v", m.Target, read)
				}
				seen[m.Target]++
			}
		case <-deadline:
			t.Fatalf("the attach picture never finished: snapshot %v, screens %v, frames read %v",
				snap != nil, seen, read)
		}
	}
	return snap
}

// roleOf names a client's role, so a failure line reads for a nil client.
func roleOf(c *client) string {
	switch {
	case c == nil:
		return "none"
	case c.role == "":
		return "sizing"
	}
	return c.role
}

// describeFrame names one frame for a failure line.
func describeFrame(m wire.Msg) string {
	switch {
	case m.Type == "screen" && m.VTSnap != nil:
		return fmt.Sprintf("screen %s %dx%d", m.Target, m.VTSnap.Cols, m.VTSnap.Rows)
	case m.Type == "bytes":
		return fmt.Sprintf("bytes %s %d", m.Target, len(m.Data))
	}
	return m.Type
}

// waitPaneStream reads the pane's output off a reconnected client: every frame,
// whole and in order. A snapshot or a screen in between fails the read. A
// repair at that point means the client lost output it was owed, so the bytes
// it ends with are not its stream.
func waitPaneStream(t *testing.T, c *sizerClient, id string, want []byte) {
	t.Helper()
	waitByteStream(t, c, id, want, true)
}

// waitBystanderStream reads the same output off the sizing client. It is owed
// pictures for a pane that moved, so it reads past them: what it must show is
// the pane's bytes, untouched by the reconnect.
func waitBystanderStream(t *testing.T, c *sizerClient, id string, want []byte) {
	t.Helper()
	waitByteStream(t, c, id, want, false)
}

// waitByteStream reads the pane's output back until every byte arrived. strict
// fails on a picture in between, and the bytes must match frame for frame.
func waitByteStream(t *testing.T, c *sizerClient, id string, want []byte, strict bool) {
	t.Helper()
	var got []byte
	deadline := time.After(3 * time.Second)
	for len(got) < len(want) {
		select {
		case m, ok := <-c.frames:
			if !ok {
				t.Fatalf("the conn closed after %d of %d bytes from %s", len(got), len(want), id)
			}
			switch m.Type {
			case "bytes":
				if m.Target != id {
					t.Fatalf("bytes for %q, want the stream of %q", m.Target, id)
				}
				got = append(got, m.Data...)
			case "snapshot", "screen":
				if strict {
					t.Fatalf("a %q frame for %q arrived after %d of the pane's %d bytes: the reconnect lost the stream it owed",
						m.Type, m.Target, len(got), len(want))
				}
			}
		case <-deadline:
			t.Fatalf("%d of the pane's %d bytes arrived", len(got), len(want))
		}
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("the pane's output came back as\n%q\nwant\n%q", got, want)
	}
}

// TestViewerReconnectResnapshots: a viewer drops its conn and dials again. The
// new conn reads a fresh snapshot and a fresh screen for every pane, then every
// byte the pane sends after that picture. The reconnect moves no size, saves no
// state, leaves the sizing client's stream alone, and the conn keeps the viewer
// role it attached with.
func TestViewerReconnectResnapshots(t *testing.T) {
	t.Parallel()
	f := newSizerFixture(t, "viewerreconnect")
	tui := f.client(t, 100, 30)
	if !tui.waitSizer(t, true) {
		t.Fatal("the first client to attach was not made the sizing client")
	}
	f.waitClients(t, 1)
	ra := rectOf(t, f.s, f.a)
	rb := rectOf(t, f.s, f.b)
	f.waitSize(t, f.a, ra.W, ra.H)
	f.waitSize(t, f.b, rb.W, rb.H)
	// The attach pushed each pane's rectangle into its pty and armed a picture
	// handshake per pane. Run them here, so no timer broadcasts a screen into
	// the picture or the stream this test reads.
	for _, id := range []string{f.a, f.b} {
		f.settlePicture(t, id)
	}
	// The sizing client's claim gives pane a a size of its own, so every
	// screen frame below proves the grid it was asked at.
	tui.send(t, wire.Msg{Type: "resize", Target: f.a, Cols: 94, Rows: 24})
	f.waitSize(t, f.a, 94, 24)
	f.settlePicture(t, f.a)

	first := f.viewer(t, 200, 60, false)
	if first.waitSizer(t, false) {
		t.Fatal("the viewer was told it sizes the panes")
	}
	snap := waitAttachPicture(t, first, map[string][2]int{f.a: {94, 24}, f.b: {rb.W, rb.H}})
	f.waitClients(t, 2)
	if snap.Version != wire.StreamVersion {
		t.Fatalf("the viewer's attach snapshot carries version %d, want %d", snap.Version, wire.StreamVersion)
	}
	if len(snap.Panes) != 2 {
		t.Fatalf("the viewer's attach snapshot carries %d panes, want 2", len(snap.Panes))
	}

	// The pane moves after the first picture. A cached one would come back at
	// the old 94x24 grid; only a fresh screen carries 70x18.
	tui.send(t, wire.Msg{Type: "resize", Target: f.a, Cols: 70, Rows: 18})
	f.waitSize(t, f.a, 70, 18)
	f.settlePicture(t, f.a)

	// The conn drops. Nothing in the detach may move a size or save state.
	_ = first.conn.Close()
	f.waitClients(t, 1)

	cols, rows := sessionSize(t, f.s)
	ac, ar := f.demons[f.a].size()
	bc, br := f.demons[f.b].size()
	if ac != 70 || ar != 18 {
		t.Fatalf("pane %s is %dx%d before the reconnect, want 70x18", f.a, ac, ar)
	}
	statePath := f.s.st.StatePath()
	beforeState, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatalf("read the state before the reconnect: %v", err)
	}

	// The reconnect: same role, a bigger screen that must change nothing.
	second := f.viewer(t, 200, 60, false)
	if second.waitSizer(t, false) {
		t.Fatal("the reconnected viewer was told it sizes the panes")
	}
	fresh := waitAttachPicture(t, second, map[string][2]int{f.a: {70, 18}, f.b: {rb.W, rb.H}})
	f.waitClients(t, 2)
	if fresh.Version != wire.StreamVersion {
		t.Fatalf("the reconnect snapshot carries version %d, want %d", fresh.Version, wire.StreamVersion)
	}
	if fresh.Cols != cols || fresh.Rows != rows {
		t.Fatalf("the reconnect snapshot is %dx%d, the session is %dx%d", fresh.Cols, fresh.Rows, cols, rows)
	}
	if len(fresh.Panes) != 2 {
		t.Fatalf("the reconnect snapshot carries %d panes, want 2", len(fresh.Panes))
	}

	// Live bytes after the picture: the pane's output reaches the reconnected
	// viewer whole and in order, with no repair in between.
	frames, want := liveBatch('a', 6)
	paneOutput(t, f.s, f.a, frames)
	waitPaneStream(t, second, f.a, want)
	waitBystanderStream(t, tui, f.a, want)

	// The same conn cannot take another role: role changes need a new conn.
	second.send(t, wire.Msg{Type: "attach", Cols: 200, Rows: 60})
	line := second.waitError(t)
	if !strings.Contains(line, "role") || !strings.Contains(line, "fixed") {
		t.Fatalf("the role change after the reconnect was answered %q, want a refusal naming the fixed role", line)
	}
	// The refused attach left the conn a viewer: a bare resize still fails.
	second.send(t, wire.Msg{Type: "resize", Cols: 200, Rows: 60})
	if got := second.waitError(t); !strings.Contains(got, "sizing client") {
		t.Fatalf("the reconnected viewer's resize was answered %q, want the sizing client named", got)
	}

	// The refusal changed nothing, and the stream continues where it stopped.
	frames, want = liveBatch('b', 6)
	paneOutput(t, f.s, f.b, frames)
	waitPaneStream(t, second, f.b, want)
	waitBystanderStream(t, tui, f.b, want)

	// The sizing client's stream is undisturbed and it still owns the claims.
	f.expectNoResize(t, f.a, 70, 18)
	f.expectNoResize(t, f.b, rb.W, rb.H)
	f.s.mu.Lock()
	sizer := f.s.sizer
	claims := len(f.s.claims)
	f.s.mu.Unlock()
	if sizer == nil || sizer.role == wire.RoleViewer || claims != 1 {
		t.Fatalf("after the reconnect the sizing client is %v in role %q with %d claims, want the sizer with 1",
			sizer != nil, roleOf(sizer), claims)
	}
	if gotCols, gotRows := sessionSize(t, f.s); gotCols != cols || gotRows != rows {
		t.Fatalf("the reconnect moved the session to %dx%d, want %dx%d", gotCols, gotRows, cols, rows)
	}
	if c, r := f.demons[f.a].size(); c != ac || r != ar {
		t.Fatalf("the reconnect moved pane %s to %dx%d, want %dx%d", f.a, c, r, ac, ar)
	}
	if c, r := f.demons[f.b].size(); c != bc || r != br {
		t.Fatalf("the reconnect moved pane %s to %dx%d, want %dx%d", f.b, c, r, bc, br)
	}
	afterState, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatalf("read the state after the reconnect: %v", err)
	}
	if !bytes.Equal(beforeState, afterState) {
		t.Fatalf("the reconnect rewrote state.json:\nbefore %s\nafter %s", beforeState, afterState)
	}
	t.Logf("reconnect: fresh %dx%d snapshot, %s at 70x18 and %s at %dx%d, %d bytes per pane kept whole",
		fresh.Cols, fresh.Rows, f.a, f.b, rb.W, rb.H, len(want))
}
