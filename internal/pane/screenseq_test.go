package pane

import (
	"net"
	"sync"
	"testing"
	"time"

	"dm/internal/vt"
	"dm/internal/wire"
)

// The pane lane's boundary is the publish count. A frame is forwarded with the
// count after its own forward; a picture carries the count it was taken at,
// read under the same lock as the snapshot. A receiver can then drop exactly
// the frames the picture covers and keep the rest, even when a frame is
// published after the snapshot and before the reply is written: that window is
// the one the marshal leaves open, and it is the window a sleep-before-the-
// snapshot test never sees.

// seqPaneConn dials a pane, serves the conn and returns the client end after a
// round trip, so the serve loop has registered the subscriber before a publish.
func seqPaneConn(t *testing.T, p *paneProc) net.Conn {
	t.Helper()
	serve, cli := net.Pipe()
	t.Cleanup(func() { _ = cli.Close() })
	go p.serve(serve)
	_ = cli.SetDeadline(time.Now().Add(5 * time.Second))
	if err := wire.WriteMsg(cli, wire.Msg{Type: "req", Action: "read", ID: 99}); err != nil {
		t.Fatalf("sync the conn: %v", err)
	}
	for {
		m, err := wire.ReadMsg(cli)
		if err != nil {
			t.Fatalf("sync read: %v", err)
		}
		if m.Type == "resp" {
			break
		}
	}
	_ = cli.SetDeadline(time.Time{})
	return cli
}

// seqScreen sends one screen request and returns the picture, skipping any
// broadcast that reached the same conn first.
func seqScreen(t *testing.T, conn net.Conn, id int) wire.Msg {
	t.Helper()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	if err := wire.WriteMsg(conn, wire.Msg{Type: "req", Action: "screen", ID: id}); err != nil {
		t.Fatalf("send screen %d: %v", id, err)
	}
	for {
		m, err := wire.ReadMsg(conn)
		if err != nil {
			t.Fatalf("read screen %d: %v", id, err)
		}
		if m.Type == "screen" {
			_ = conn.SetDeadline(time.Time{})
			return m
		}
	}
}

// seqNext reads the next bytes frame and proves its payload.
func seqNext(t *testing.T, msgs chan wire.Msg, want string) wire.Msg {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case m, ok := <-msgs:
			if !ok {
				t.Fatalf("the subscriber ended before the %q frame", want)
			}
			if m.Type != "bytes" {
				continue
			}
			if got := string(m.Data); got != want {
				t.Fatalf("the frame carries %q, want %q", got, want)
			}
			return m
		case <-deadline:
			t.Fatalf("the %q frame never arrived", want)
		}
	}
}

// seqRow restores a picture and returns one row of its text.
func seqRow(t *testing.T, snap *vt.Snapshot, y int) string {
	t.Helper()
	term := vt.NewTerm(1, 1)
	if err := term.Restore(snap); err != nil {
		t.Fatalf("restore the picture: %v", err)
	}
	return term.Grid().Text(y)
}

// TestScreenReplyCarriesPublishSeq proves a picture carries the count it was
// taken at, a frame carries the count after its own forward, and a cluster the
// parser still holds is flushed onto the picture so the count stays true.
func TestScreenReplyCarriesPublishSeq(t *testing.T) {
	t.Parallel()
	p := broadcastPane(t)
	sub := seqPaneConn(t, p)
	msgs := pump(sub)
	req := seqPaneConn(t, p)

	p.mu.Lock()
	p.publishLocked([]byte("one\r\n"))
	p.mu.Unlock()
	if frame := seqNext(t, msgs, "one\r\n"); frame.Seq != 1 {
		t.Fatalf("the first frame carries count %d, want 1", frame.Seq)
	}
	reply := seqScreen(t, req, 1)
	if reply.Seq != 1 {
		t.Fatalf("the picture carries count %d, want 1", reply.Seq)
	}
	if got := seqRow(t, reply.VTSnap, 0); got != "one" {
		t.Fatalf("the picture's row 0 = %q, want one", got)
	}

	// A trailing cluster is forwarded but not on the grid until the flush. The
	// picture flushes first, so its count covers the frame and the glyph.
	p.mu.Lock()
	p.publishLocked([]byte("tail"))
	p.mu.Unlock()
	if frame := seqNext(t, msgs, "tail"); frame.Seq != 2 {
		t.Fatalf("the tail frame carries count %d, want 2", frame.Seq)
	}
	reply = seqScreen(t, req, 2)
	if reply.Seq != 2 {
		t.Fatalf("the tail picture carries count %d, want 2", reply.Seq)
	}
	if got := seqRow(t, reply.VTSnap, 1); got != "tail" {
		t.Fatalf("the picture's row 1 = %q, want the pending cluster", got)
	}
}

// TestScreenSeqBoundarySurvivesTheReplyGap runs the pane's real order: the
// picture and its count are taken, the lock is released, a frame is published
// in the window before the reply is written, and only then is the reply sent.
// The picture must not carry the gap frame, and its count must be lower.
func TestScreenSeqBoundarySurvivesTheReplyGap(t *testing.T) {
	t.Parallel()
	p := broadcastPane(t)
	sub := seqPaneConn(t, p)
	msgs := pump(sub)
	p.mu.Lock()
	p.publishLocked([]byte("one\r\n"))
	p.mu.Unlock()
	seqNext(t, msgs, "one\r\n")

	var once sync.Once
	p.beforeScreenReply = func() {
		once.Do(func() {
			p.mu.Lock()
			p.publishLocked([]byte("two\r\n"))
			p.mu.Unlock()
		})
	}
	req := seqPaneConn(t, p)

	reply := seqScreen(t, req, 1)
	if reply.Seq != 1 {
		t.Fatalf("the picture carries count %d, want 1: the snapshot and its count are not one read", reply.Seq)
	}
	if got := seqRow(t, reply.VTSnap, 1); got != "" {
		t.Fatalf("the picture's row 1 = %q: it was taken before the gap publish", got)
	}
	// The gap frame left the pane before the reply was written, and its count
	// says it is after the picture.
	frame := seqNext(t, msgs, "two\r\n")
	if frame.Seq != 2 || frame.Seq <= reply.Seq {
		t.Fatalf("the gap frame carries count %d, the picture %d", frame.Seq, reply.Seq)
	}

	next := seqScreen(t, req, 2)
	if next.Seq != 2 {
		t.Fatalf("the second picture carries count %d, want 2", next.Seq)
	}
	if got := seqRow(t, next.VTSnap, 1); got != "two" {
		t.Fatalf("the second picture's row 1 = %q, want the gap line", got)
	}
}

// TestPublishCountsWithoutWaiting proves the publish path never waits on a
// viewer: a stalled subscriber takes the frames into its queue while the pane
// keeps publishing and counting.
func TestPublishCountsWithoutWaiting(t *testing.T) {
	t.Parallel()
	p := broadcastPane(t)
	_, cli := subPipe(t, p, time.Second)
	_ = cli // never read: the subscriber is stalled

	for i := 1; i <= 3; i++ {
		done := make(chan struct{})
		go func() {
			defer close(done)
			p.mu.Lock()
			p.publishLocked([]byte("x"))
			p.mu.Unlock()
		}()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatalf("publish %d waited on a stalled subscriber", i)
		}
	}
	p.mu.Lock()
	got := p.published
	p.mu.Unlock()
	if got != 3 {
		t.Fatalf("published = %d after three publishes, want 3", got)
	}
}
