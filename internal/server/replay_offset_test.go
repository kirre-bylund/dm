package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"dm/internal/session"
	"dm/internal/wire"
)

// offsetRing is the fake pane's history: 60 bytes, numbered in groups of ten.
func offsetRing() []byte {
	return bytes.Repeat([]byte("0123456789"), 6)
}

// refusalLine is the one line a pane answers when the offset is past its ring.
func refusalLine(offset, size int) string {
	return fmt.Sprintf("offset %d is past the ring, which holds bytes [%d, %d)", offset, 0, size)
}

// offsetPane answers a pane socket the way a real pane does: the whole ring and
// no range for a nil offset, and the tail with a range for an offset; past the
// ring it refuses with one line. Every request's offset lands on seen, so the
// test reads what the server forwarded.
func offsetPane(t *testing.T, st *session.State, id string, ring []byte, seen chan<- *int) {
	t.Helper()
	sock := st.PaneSock(id)
	if err := os.MkdirAll(filepath.Dir(sock), 0o700); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(sock)
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer func() { _ = c.Close() }()
				status := wire.Status{State: "idle"}
				for {
					m, err := wire.ReadMsg(c)
					if err != nil {
						return
					}
					if m.Action != "replay" {
						_ = wire.WriteMsg(c, wire.Msg{Type: "resp", ID: m.ID, OK: true})
						continue
					}
					var offset *int
					if m.Offset != nil {
						v := *m.Offset
						offset = &v
					}
					select {
					case seen <- offset:
					default:
					}
					if offset == nil {
						_ = wire.WriteMsg(c, wire.Msg{Type: "replay", ID: m.ID,
							Target: id, Data: ring, St: &status})
						continue
					}
					if *offset > len(ring) {
						_ = wire.WriteMsg(c, wire.Msg{Type: "resp", ID: m.ID,
							Error: refusalLine(*offset, len(ring))})
						continue
					}
					data := append([]byte{}, ring[*offset:]...)
					_ = wire.WriteMsg(c, wire.Msg{Type: "replay", ID: m.ID,
						Target: id, Data: data, St: &status,
						Range: &wire.ReplayRange{Offset: *offset, Bytes: len(data)}})
				}
			}(c)
		}
	}()
}

// offsetServer builds a server with one pane whose socket answers replay
// offsets, so the server's forwarding can be read off the wire.
func offsetServer(t *testing.T) (*server, string, chan *int) {
	t.Helper()
	st := session.NewStateAt(t.TempDir(), "offset")
	w := st.ActiveWindow()
	id := w.NewPaneID()
	st.Panes[id] = &session.PaneState{}
	if err := os.MkdirAll(st.SessionDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	seen := make(chan *int, 16)
	offsetPane(t, st, id, offsetRing(), seen)
	return railServer(st), id, seen
}

// askReplay sends one replay and reads its answer: the replay frame or the
// action's reply.
func askReplay(t *testing.T, cl net.Conn, id string, n int, offset *int) wire.Msg {
	t.Helper()
	req := wire.Msg{Type: "req", Action: "replay", Target: id, ID: n, Offset: offset}
	if err := wire.WriteMsg(cl, req); err != nil {
		t.Fatalf("send replay: %v", err)
	}
	m, _ := readUntil(t, cl, 5*time.Second, func(m wire.Msg) bool {
		return m.Type == "replay" || (m.Type == "resp" && m.ID == n)
	})
	return m
}

// seenOffset reads the offset the fake pane received for one request.
func seenOffset(t *testing.T, seen chan *int) *int {
	t.Helper()
	select {
	case off := <-seen:
		return off
	case <-time.After(5 * time.Second):
		t.Fatal("the pane socket received no replay request")
		return nil
	}
}

// TestReplayWithoutOffsetStaysWhole proves the server forwards no offset for a
// request that carried none, and hands back the whole-ring reply untouched.
func TestReplayWithoutOffsetStaysWhole(t *testing.T) {
	t.Parallel()
	s, id, seen := offsetServer(t)
	cl := dialTestServer(t, s)

	reply := askReplay(t, cl, id, 1, nil)
	if off := seenOffset(t, seen); off != nil {
		t.Fatalf("the server forwarded offset %d for a whole-ring request", *off)
	}
	if reply.Type != "replay" {
		t.Fatalf("whole-ring request answered %q error %q", reply.Type, reply.Error)
	}
	if reply.Range != nil {
		t.Fatalf("whole-ring reply carried range %+v, want none", reply.Range)
	}
	if !bytes.Equal(reply.Data, offsetRing()) {
		t.Fatalf("whole-ring reply carried %d bytes, want the %d byte ring",
			len(reply.Data), len(offsetRing()))
	}
	raw, err := json.Marshal(reply)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte(`"range"`)) {
		t.Fatalf("the whole-ring frame gained a range: %s", raw)
	}
}

// TestReplayWithZeroOffsetForwardsZero proves an explicit 0 survives the frame:
// nil asks for the whole ring, 0 is the pane's first byte and carries a range.
func TestReplayWithZeroOffsetForwardsZero(t *testing.T) {
	t.Parallel()
	s, id, seen := offsetServer(t)
	cl := dialTestServer(t, s)

	zero := 0
	reply := askReplay(t, cl, id, 2, &zero)
	if off := seenOffset(t, seen); off == nil || *off != 0 {
		t.Fatalf("the server forwarded offset %v, want an explicit 0", off)
	}
	if reply.Type != "replay" {
		t.Fatalf("offset 0 answered %q error %q", reply.Type, reply.Error)
	}
	if reply.Range == nil || reply.Range.Offset != 0 || reply.Range.Bytes != len(offsetRing()) {
		t.Fatalf("offset 0 range = %+v, want [0, %d)", reply.Range, len(offsetRing()))
	}
	if !bytes.Equal(reply.Data, offsetRing()) {
		t.Fatal("offset 0 did not carry the whole ring")
	}
}

// TestReplayOffsetReturnsTheTailAndRange proves the server forwards the offset
// and hands back both the tail and the range the pane named for it.
func TestReplayOffsetReturnsTheTailAndRange(t *testing.T) {
	t.Parallel()
	s, id, seen := offsetServer(t)
	cl := dialTestServer(t, s)

	offset := 25
	reply := askReplay(t, cl, id, 3, &offset)
	if off := seenOffset(t, seen); off == nil || *off != offset {
		t.Fatalf("the server forwarded offset %v, want %d", off, offset)
	}
	if reply.Type != "replay" {
		t.Fatalf("middle offset answered %q error %q", reply.Type, reply.Error)
	}
	want := offsetRing()[offset:]
	if reply.Range == nil || reply.Range.Offset != offset || reply.Range.Bytes != len(want) {
		t.Fatalf("range = %+v, want offset %d over %d bytes", reply.Range, offset, len(want))
	}
	if !bytes.Equal(reply.Data, want) {
		t.Fatalf("middle offset carried %d bytes, want the %d byte tail",
			len(reply.Data), len(want))
	}
}

// TestReplayOffsetPastTheEndIsRefused proves a refusal reaches the client as
// one line naming the ring's range, and that the connection keeps serving.
func TestReplayOffsetPastTheEndIsRefused(t *testing.T) {
	t.Parallel()
	s, id, seen := offsetServer(t)
	cl := dialTestServer(t, s)

	offset := len(offsetRing()) + 1
	reply := askReplay(t, cl, id, 4, &offset)
	if off := seenOffset(t, seen); off == nil || *off != offset {
		t.Fatalf("the server forwarded offset %v, want %d", off, offset)
	}
	if reply.Type != "resp" || reply.OK {
		t.Fatalf("past-the-end offset answered %q ok=%v, want a refusal", reply.Type, reply.OK)
	}
	if want := refusalLine(offset, len(offsetRing())); reply.Error != want {
		t.Fatalf("refusal = %q, want the pane's line %q", reply.Error, want)
	}

	// The server survived the refusal: a ping still answers.
	if err := wire.WriteMsg(cl, wire.Msg{Type: "req", Action: "ping", ID: 5}); err != nil {
		t.Fatal(err)
	}
	pong, _ := readUntil(t, cl, 5*time.Second, func(m wire.Msg) bool {
		return m.Type == "resp" && m.ID == 5
	})
	if !pong.OK {
		t.Fatalf("ping after a refused offset = %+v, want ok", pong)
	}
}
