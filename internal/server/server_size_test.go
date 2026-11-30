package server

import (
	"encoding/json"
	"net"
	"strings"
	"testing"
	"time"

	"dm/internal/session"
	"dm/internal/wire"
)

// unsizedClient joins the fixture's serve loop without an attach frame, so it
// takes no part in sizing and owns no pty.
func unsizedClient(t *testing.T, f *sizerFixture) *sizerClient {
	t.Helper()
	srv, cli := net.Pipe()
	served := &servedConn{Conn: srv, served: make(chan struct{})}
	go f.s.serve(served)
	t.Cleanup(func() { _ = cli.Close() })
	c := &sizerClient{conn: cli, frames: make(chan wire.Msg, 256), served: served.served}
	f.clients = append(f.clients, c)
	go func() {
		for {
			m, err := wire.ReadMsg(cli)
			if err != nil {
				close(c.frames)
				return
			}
			c.frames <- m
		}
	}()
	return c
}

// sizeRequest sends one size request through the serve loop and returns its
// reply. The client never attaches, so it sizes nothing.
func sizeRequest(t *testing.T, f *sizerFixture, m wire.Msg) wire.Msg {
	t.Helper()
	c := unsizedClient(t, f)
	m.Type = "req"
	c.send(t, m)
	deadline := time.After(3 * time.Second)
	for {
		select {
		case got, ok := <-c.frames:
			if !ok {
				t.Fatal("the conn closed before the size reply")
			}
			if got.Type == "resp" && got.Action == "size" {
				return got
			}
		case <-deadline:
			t.Fatal("no size reply arrived")
		}
	}
}

// sizeOf decodes a size reply body.
func sizeOf(t *testing.T, m wire.Msg) sizeReply {
	t.Helper()
	if !m.OK {
		t.Fatalf("size request was refused: %s", m.Error)
	}
	var res sizeReply
	if err := json.Unmarshal(m.Res, &res); err != nil {
		t.Fatalf("size reply %s: %v", m.Res, err)
	}
	return res
}

// TestSizePrintsAndSets proves the action reads the size, sets a new one, and
// that the new size is the state a later session loads.
func TestSizePrintsAndSets(t *testing.T) {
	t.Parallel()
	f := newSizerFixture(t, "sizeverb")
	if f.s.sizer != nil {
		t.Fatal("the fixture started with a sizing client")
	}
	got := sizeOf(t, sizeRequest(t, f, wire.Msg{Action: "size"}))
	if got.Cols != 80 || got.Rows != 24 {
		t.Fatalf("dm size printed %dx%d, want the state's 80x24", got.Cols, got.Rows)
	}

	before := f.demons[f.a].resizes()
	set := sizeOf(t, sizeRequest(t, f, wire.Msg{Action: "size", Cols: 133, Rows: 43}))
	if set.Cols != 133 || set.Rows != 43 {
		t.Fatalf("dm size 133x43 answered %dx%d", set.Cols, set.Rows)
	}
	// The panes took the new size, the way a client resize moves them.
	deadline := time.Now().Add(3 * time.Second)
	for f.demons[f.a].resizes() == before && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if f.demons[f.a].resizes() == before {
		t.Fatal("the size change moved no pane pty")
	}
	// A later session starts at the size the operator chose.
	st2, err := session.LoadStateAt(f.s.st.Dir(), f.s.st.Name)
	if err != nil {
		t.Fatalf("reload state: %v", err)
	}
	if st2.Cols != 133 || st2.Rows != 43 {
		t.Fatalf("state.json carries %dx%d, want 133x43", st2.Cols, st2.Rows)
	}
}

// TestSizeRefusedWhileASizingClientDraws proves the command is refused with one
// line naming the client and its size, and that no pty moves.
func TestSizeRefusedWhileASizingClientDraws(t *testing.T) {
	t.Parallel()
	f := newSizerFixture(t, "sizeowned")
	c := f.client(t, 110, 30)
	if !c.waitSizer(t, true) {
		t.Fatal("the attached client is not the sizing client")
	}
	// Let the attach's own resize land before the command is sent.
	deadline := time.Now().Add(3 * time.Second)
	for (f.demons[f.a].resizes() == 0 || f.demons[f.b].resizes() == 0) && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	time.Sleep(30 * time.Millisecond)

	refused := sizeRequest(t, f, wire.Msg{Action: "size", Cols: 133, Rows: 43})
	if refused.OK {
		t.Fatalf("dm size changed the size under a sizing client: %+v", refused)
	}
	if !strings.Contains(refused.Error, "sizing client") || !strings.Contains(refused.Error, "110x30") {
		t.Fatalf("refusal = %q, want one line naming the client and 110x30", refused.Error)
	}
	if strings.Contains(refused.Error, "\n") {
		t.Fatalf("refusal is not one line: %q", refused.Error)
	}
	for _, id := range []string{f.a, f.b} {
		cols, rows := f.demons[id].size()
		f.expectNoResize(t, id, cols, rows)
	}
	f.s.mu.Lock()
	cols, rows := f.s.cols, f.s.rows
	f.s.mu.Unlock()
	if cols != 110 || rows != 30 {
		t.Fatalf("the refused set moved the session to %dx%d", cols, rows)
	}
}

// TestSizeMinimum proves the bound is the server's own: a size a client's
// resize could not take is refused, and the refusal names the minimum.
func TestSizeMinimum(t *testing.T) {
	t.Parallel()
	f := newSizerFixture(t, "sizemin")
	for _, in := range [][2]int{{20, 43}, {133, 5}, {20, 5}} {
		refused := sizeRequest(t, f, wire.Msg{Action: "size", Cols: in[0], Rows: in[1]})
		if refused.OK {
			t.Fatalf("dm size %dx%d was accepted", in[0], in[1])
		}
		if !strings.Contains(refused.Error, "21x6") {
			t.Fatalf("refusal %q does not name the 21x6 minimum", refused.Error)
		}
	}
	f.s.mu.Lock()
	cols, rows := f.s.cols, f.s.rows
	f.s.mu.Unlock()
	if cols != 80 || rows != 24 {
		t.Fatalf("a refused size moved the session to %dx%d", cols, rows)
	}
}
