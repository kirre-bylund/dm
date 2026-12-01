package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"dm/internal/layout"
	"dm/internal/session"
	"dm/internal/wire"
)

// The record relay: a client asks for records on the session socket and the
// server carries them from the pane. These tests drive the real serve loop and a
// fake pane daemon behind the pane socket, so the path under test is the one a
// client meets.

// relayPane is a pane daemon for the relay tests. It answers a request on any
// conn, counts the conns that asked for records, and streams a record to them on
// demand. It counts every conn it accepted and every one still open, so a test
// proves the server holds one record conn per pane and none at all when nobody
// watches.
type relayPane struct {
	id string

	mu     sync.Mutex
	conns  int
	subs   int
	open   map[net.Conn]bool
	stream map[net.Conn]bool
	refuse bool
	// wmu serialises every write to every conn, the way a pane's own single
	// writer does: two goroutines writing one conn would interleave frames.
	wmu sync.Mutex
}

// write sends one frame on a conn under the daemon's write lock.
func (p *relayPane) write(c net.Conn, m wire.Msg) {
	p.wmu.Lock()
	defer p.wmu.Unlock()
	_ = wire.WriteMsg(c, m)
}

// openingSeq numbers the content the fake pane sends on each subscription, so a
// test can tell the first opening from the one a joining client asked for.
func (p *relayPane) openingSeq() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.subs
}

// newRelayPane listens on the pane's socket and serves it.
func newRelayPane(t *testing.T, st *session.State, id string) *relayPane {
	t.Helper()
	p := &relayPane{id: id, open: map[net.Conn]bool{}, stream: map[net.Conn]bool{}}
	sock := st.PaneSock(id)
	if err := os.MkdirAll(filepath.Dir(sock), 0o700); err != nil {
		t.Fatalf("pane dir: %v", err)
	}
	_ = os.Remove(sock)
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatalf("listen %s: %v", sock, err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go p.serve(c)
		}
	}()
	return p
}

// serve answers one conn until it ends.
func (p *relayPane) serve(c net.Conn) {
	p.mu.Lock()
	p.conns++
	p.open[c] = true
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		delete(p.open, c)
		delete(p.stream, c)
		p.mu.Unlock()
		_ = c.Close()
	}()
	for {
		m, err := wire.ReadMsg(c)
		if err != nil {
			return
		}
		switch m.Action {
		case "record-sub":
			p.mu.Lock()
			refuse := p.refuse
			n := 0
			if !refuse {
				p.subs++
				n = p.subs
				p.stream[c] = true
			}
			p.mu.Unlock()
			if refuse {
				// A pane that predates the lane answers a refusal, which the
				// relay turns into a drop for every client.
				p.write(c, wire.Msg{Type: "resp", ID: m.ID, OK: false, Error: "no records here"})
				continue
			}
			// The pane sends its content before it answers, so a client that
			// joins has the screen and the table before the reply.
			p.write(c, wire.Msg{Type: "record", Rec: []byte(fmt.Sprintf(
				`{"v":1,"t":"lines","seq":%d,"start":0,"l":[]}`, n))})
			p.write(c, wire.Msg{Type: "resp", ID: m.ID, OK: true})
		case "screen":
			p.write(c, wire.Msg{Type: "screen", ID: m.ID, Target: p.id, VTSnap: newScreenSnapshot(p.id)})
		default:
			// Only a request with an id wants an answer: the server's own
			// pushes carry none.
			if m.ID != 0 {
				p.write(c, wire.Msg{Type: "resp", ID: m.ID, OK: true})
			}
		}
	}
}

// push streams one record to every conn that subscribed.
func (p *relayPane) push(t *testing.T, rec string) {
	t.Helper()
	p.mu.Lock()
	var subs []net.Conn
	for c := range p.stream {
		subs = append(subs, c)
	}
	p.mu.Unlock()
	for _, c := range subs {
		p.write(c, wire.Msg{Type: "record", Rec: []byte(rec)})
	}
}

// dropStreams closes every record conn the pane holds, the way a daemon that
// loses a conn does. The server's reader sees the end and must subscribe again.
func (p *relayPane) dropStreams(t *testing.T) {
	t.Helper()
	p.mu.Lock()
	drop := make([]net.Conn, 0, len(p.stream))
	for c := range p.stream {
		drop = append(drop, c)
	}
	p.mu.Unlock()
	for _, c := range drop {
		_ = c.Close()
	}
}

// counts reports the conns accepted and the conns that asked for records.
func (p *relayPane) counts() (conns, subs int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.conns, p.subs
}

// streamConns reports the record conns the pane holds. It is the count a test
// asserts on: a screen fetch comes and goes on its own, so the whole conn count
// is not the lane's.
func (p *relayPane) streamConns() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.stream)
}

// relayFixture is a server with one pane in the tree, a registered pane conn and
// a fake daemon behind the pane's socket, plus the real serve loop for every
// client a test attaches.
type relayFixture struct {
	allow *allowFixture
	s     *server
	pane  string
	d     *relayPane
}

func newRelayFixture(t *testing.T, name string) *relayFixture {
	t.Helper()
	a := newAllowFixture(t, name)
	// A registered pane conn is what the relay checks before it dials: the
	// daemon's control conn exists, and the record conn is the server's own.
	adoptPanes(t, a.s, []string{a.pane})
	return &relayFixture{allow: a, s: a.s, pane: a.pane, d: newRelayPane(t, a.s.st, a.pane)}
}

// client attaches one conn with the viewer role, no input rights, and waits for
// its attach picture.
func (f *relayFixture) client(t *testing.T) *allowClient {
	t.Helper()
	c := f.allow.attach(t, wire.RoleViewer, false)
	c.waitSnapshot(t)
	return c
}

// recordSub asks for the record lane and returns the reply.
func (f *relayFixture) recordSub(t *testing.T, c *allowClient) wire.Msg {
	t.Helper()
	c.send(t, wire.Msg{Type: "req", Action: "record-sub", ID: 41})
	return c.waitResp(t, "record-sub")
}

// recordSubPane asks for one pane's records and returns the reply.
func (f *relayFixture) recordSubPane(t *testing.T, c *allowClient, id string) wire.Msg {
	t.Helper()
	c.send(t, wire.Msg{Type: "req", Action: "record-sub", ID: 42, Target: id})
	return c.waitResp(t, "record-sub")
}

// secondPane adds a pane beside the fixture's own and a fake daemon behind its
// socket, so a test proves one client's subscription arms one pane and no other.
func (f *relayFixture) secondPane(t *testing.T) (string, *relayPane) {
	t.Helper()
	f.s.mu.Lock()
	w := f.s.st.ActiveWindow()
	id := w.NewPaneID()
	first := f.pane
	w.Root = &layout.Node{
		Dir:   "right",
		Kids:  []*layout.Node{{Pane: first}, {Pane: id}},
		Sizes: []float64{0.5, 0.5},
	}
	f.s.st.Panes[id] = &session.PaneState{}
	f.s.mu.Unlock()
	adoptPanes(t, f.s, []string{id})
	return id, newRelayPane(t, f.s.st, id)
}

// subscribed waits until the server has subscribed the pane's records. A join
// asks for the content again on the same conn, so the count only grows.
func (f *relayFixture) subscribed(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, subs := f.d.counts(); subs >= 1 {
			return
		}
		if time.Since(deadline) > 0 {
			t.Fatal("the server never subscribed the pane's records")
		}
		time.Sleep(time.Millisecond)
	}
}

// live waits until the pane's record conn is open and owned by the relay, so a
// test that joins afterwards is joining a stream that is already running.
func (f *relayFixture) live(t *testing.T) {
	t.Helper()
	waitFor(t, func() bool {
		f.s.mu.Lock()
		defer f.s.mu.Unlock()
		rc := f.s.recPanes[f.pane]
		return rc != nil && rc.c != nil
	})
}

// drain reads and discards frames until the client's conn has been quiet for
// wait, so a test's next read is the frame its own step costs.
func drain(t *testing.T, c *allowClient, quiet time.Duration) {
	t.Helper()
	for {
		select {
		case _, ok := <-c.frames:
			if !ok {
				return
			}
		case <-time.After(quiet):
			return
		}
	}
}

// waitRecord reads frames until a record frame arrives and returns it.
func waitRecord(t *testing.T, c *allowClient) wire.Msg {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case m, ok := <-c.frames:
			if !ok {
				t.Fatal("the client conn closed before a record frame")
			}
			if m.Type == "record" {
				return m
			}
		case <-deadline:
			t.Fatal("no record frame arrived")
		}
	}
}

// waitBytes reads frames until a bytes frame arrives and returns its payload.
func waitBytes(t *testing.T, c *allowClient) []byte {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case m, ok := <-c.frames:
			if !ok {
				t.Fatal("the client conn closed before a bytes frame")
			}
			if m.Type == "bytes" {
				return m.Data
			}
		case <-deadline:
			t.Fatal("no bytes frame arrived")
		}
	}
}

// TestRecordSubRelaysOverTheSessionSocket proves the lane a client gets is the
// session socket's: it asks, the server dials the pane once on its own, and the
// record arrives on the conn the client already held.
func TestRecordSubRelaysOverTheSessionSocket(t *testing.T) {
	t.Parallel()
	f := newRelayFixture(t, "relayone")
	c := f.client(t)

	if _, subs := f.d.counts(); subs != 0 {
		t.Fatalf("the pane was subscribed %d times before any client asked", subs)
	}
	if reply := f.recordSub(t, c); !reply.OK {
		t.Fatalf("record-sub was refused: %s", reply.Error)
	}
	f.subscribed(t)

	rec := `{"v":1,"t":"line","seq":1,"w":"hard","s":[[0,"relayed"]]}`
	f.d.push(t, rec)
	var m wire.Msg
	for {
		m = waitRecord(t, c)
		if strings.Contains(string(m.Rec), `"relayed"`) {
			break
		}
	}
	if m.Target != f.pane {
		t.Errorf("the record frame names %q, want the pane id", m.Target)
	}
	if string(m.Rec) != rec {
		t.Errorf("the record frame carries %s, want the pane's own record %s", m.Rec, rec)
	}
}

// TestRecordSubNamesOnePane proves a targeted subscription arms the pane it
// names and no other: a phone drawing one pane does not put the whole session
// on the record lane.
func TestRecordSubNamesOnePane(t *testing.T) {
	t.Parallel()
	f := newRelayFixture(t, "relaytarget")
	_, od := f.secondPane(t)
	c := f.client(t)

	reply := f.recordSubPane(t, c, f.pane)
	if !reply.OK {
		t.Fatalf("record-sub was refused: %s", reply.Error)
	}
	var res struct {
		Panes int `json:"panes"`
	}
	if err := json.Unmarshal(reply.Res, &res); err != nil {
		t.Fatalf("the reply is not JSON: %v", err)
	}
	if res.Panes != 1 {
		t.Errorf("the reply names %d panes, want the one pane the client asked for", res.Panes)
	}
	f.subscribed(t)
	// The pane nobody named gets no conn at all, not a late one.
	time.Sleep(100 * time.Millisecond)
	if _, subs := od.counts(); subs != 0 {
		t.Errorf("the pane nobody named was subscribed %d times", subs)
	}

	// And its records never reach the client.
	od.push(t, `{"v":1,"t":"line","seq":1,"w":"hard","s":[[0,"other"]]}`)
	f.d.push(t, `{"v":1,"t":"line","seq":1,"w":"hard","s":[[0,"named"]]}`)
	var m wire.Msg
	for {
		m = waitRecord(t, c)
		if strings.Contains(string(m.Rec), `"named"`) {
			break
		}
	}
	if m.Target != f.pane {
		t.Errorf("the record names %q, want the pane the client asked for", m.Target)
	}
}

// TestRecordSubRefusesAPaneTheSessionDoesNotHave proves a bad target costs a
// reply: a relay is never dialled for a pane that is not in the tree.
func TestRecordSubRefusesAPaneTheSessionDoesNotHave(t *testing.T) {
	t.Parallel()
	f := newRelayFixture(t, "relaybadtarget")
	c := f.client(t)

	reply := f.recordSubPane(t, c, "w9p9")
	if reply.OK {
		t.Fatal("record-sub accepted a pane the session does not have")
	}
	if !strings.Contains(reply.Error, "w9p9") {
		t.Errorf("the refusal %q does not name the pane", reply.Error)
	}
	f.s.mu.Lock()
	armed := len(f.s.recPanes)
	f.s.mu.Unlock()
	if armed != 0 {
		t.Errorf("%d panes were armed by a refused subscription", armed)
	}
}

// TestRecordReleaseKeepsAnotherPanesStream proves the release is per pane: a
// client that leaves takes only its own pane's conn with it, and the pane
// another client still draws keeps streaming.
func TestRecordReleaseKeepsAnotherPanesStream(t *testing.T) {
	t.Parallel()
	f := newRelayFixture(t, "relayrelease")
	other, od := f.secondPane(t)
	one, two := f.client(t), f.client(t)

	if reply := f.recordSubPane(t, one, f.pane); !reply.OK {
		t.Fatalf("the first record-sub was refused: %s", reply.Error)
	}
	if reply := f.recordSubPane(t, two, other); !reply.OK {
		t.Fatalf("the second record-sub was refused: %s", reply.Error)
	}
	f.subscribed(t)
	waitFor(t, func() bool { _, subs := od.counts(); return subs >= 1 })

	_ = one.conn.Close()
	waitFor(t, func() bool {
		f.s.mu.Lock()
		defer f.s.mu.Unlock()
		return f.s.recPanes[f.pane] == nil
	})
	f.s.mu.Lock()
	kept := f.s.recPanes[other] != nil
	f.s.mu.Unlock()
	if !kept {
		t.Fatal("the pane another client still draws lost its record conn")
	}

	od.push(t, `{"v":1,"t":"line","seq":3,"w":"hard","s":[[0,"kept"]]}`)
	for {
		m := waitRecord(t, two)
		if strings.Contains(string(m.Rec), `"kept"`) {
			break
		}
	}
}

// TestTwoRecordClientsShareOnePaneConn proves the fan-out: two clients on one
// pane cost the server one record conn, and both read the same records.
func TestTwoRecordClientsShareOnePaneConn(t *testing.T) {
	t.Parallel()
	f := newRelayFixture(t, "relayshare")
	one, two := f.client(t), f.client(t)

	if reply := f.recordSub(t, one); !reply.OK {
		t.Fatalf("the first record-sub was refused: %s", reply.Error)
	}
	f.live(t)
	if reply := f.recordSub(t, two); !reply.OK {
		t.Fatalf("the second record-sub was refused: %s", reply.Error)
	}
	f.subscribed(t)
	// Joining a live stream asks the pane for its content again, on the same
	// conn, so both clients restart from one screen. The pane sees a second
	// subscription on one conn, not a second conn.
	waitFor(t, func() bool { return f.d.openingSeq() == 2 })

	rec := `{"v":1,"t":"line","seq":7,"w":"hard","s":[[0,"shared"]]}`
	f.d.push(t, rec)
	for i, c := range []*allowClient{one, two} {
		var got string
		for {
			m := waitRecord(t, c)
			got = string(m.Rec)
			if strings.Contains(got, `"shared"`) {
				break
			}
		}
		if got != rec {
			t.Errorf("client %d read %s, want %s", i, got, rec)
		}
	}
	// Both clients sit on one record conn: the second subscription arrived on
	// the conn the first one opened.
	if streams := f.d.streamConns(); streams != 1 {
		t.Fatalf("the pane holds %d record conns, want the one both clients share", streams)
	}
	if _, subs := f.d.counts(); subs != 2 {
		t.Fatalf("the pane saw %d subscriptions on one conn, want the join to re-send its content", subs)
	}
}

// silentViewer attaches a viewer and reads only up to its record-sub reply, then
// stops reading: from there its queue is the only thing between it and the
// relay, which is what a slow record client is.
func (f *relayFixture) silentViewer(t *testing.T, id int) net.Conn {
	t.Helper()
	srv, cli := unixPair(t)
	go f.s.serve(srv)
	t.Cleanup(func() { _ = cli.Close() })
	if err := wire.WriteMsg(cli, wire.Msg{Type: "attach", Cols: 100, Rows: 30, Role: wire.RoleViewer}); err != nil {
		t.Fatalf("attach: %v", err)
	}
	_ = cli.SetReadDeadline(time.Now().Add(5 * time.Second))
	for {
		m, err := wire.ReadMsg(cli)
		if err != nil {
			t.Fatalf("attach picture: %v", err)
		}
		if m.Type == "snapshot" {
			break
		}
	}
	if err := wire.WriteMsg(cli, wire.Msg{Type: "req", Action: "record-sub", ID: id}); err != nil {
		t.Fatalf("record-sub: %v", err)
	}
	for {
		m, err := wire.ReadMsg(cli)
		if err != nil {
			t.Fatalf("record-sub reply: %v", err)
		}
		if m.Type == "resp" && m.Action == "record-sub" {
			break
		}
	}
	_ = cli.SetReadDeadline(time.Time{})
	return cli
}

// readUntilClosed proves a conn was closed by the other end within the window,
// reading past whatever the socket still buffers.
func readUntilClosed(t *testing.T, c net.Conn, window time.Duration) {
	t.Helper()
	_ = c.SetReadDeadline(time.Now().Add(window))
	buf := make([]byte, 64<<10)
	for {
		if _, err := c.Read(buf); err != nil {
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				t.Fatal("the slow record client's conn was never closed")
			}
			return
		}
	}
}

// TestSlowRecordClientEvictedTheOtherKeepsFlowing proves the eviction path: the
// bound is each client's own queue, so a record client that stops reading is
// closed and dropped from the lane while the client beside it keeps receiving.
func TestSlowRecordClientEvictedTheOtherKeepsFlowing(t *testing.T) {
	t.Parallel()
	f := newRelayFixture(t, "relayslow")
	fast := f.client(t)
	if reply := f.recordSub(t, fast); !reply.OK {
		t.Fatalf("record-sub was refused: %s", reply.Error)
	}
	slow := f.silentViewer(t, 52)
	f.subscribed(t)
	// The opening frames are spent; the burst below is the test's own.
	drain(t, fast, 50*time.Millisecond)

	// Two queue bounds of records: 200 records of 8 KiB is 1.6 MiB against the
	// one MiB a client may have queued.
	big := strings.Repeat("x", 8<<10)
	const burst = 200
	for i := 0; i < burst; i++ {
		f.d.push(t, fmt.Sprintf(`{"v":1,"t":"line","seq":%d,"w":"hard","s":[[0,"%s"]]}`, i+1, big))
		// The fast client reads as it goes, so the relay never waits on it.
		if got := waitRecord(t, fast); len(got.Rec) == 0 {
			t.Fatalf("record %d reached the fast client empty", i)
		}
	}

	// The slow client left the lane, and its conn was closed.
	waitFor(t, func() bool {
		f.s.mu.Lock()
		defer f.s.mu.Unlock()
		return len(f.s.recClients) == 1
	})
	readUntilClosed(t, slow, 5*time.Second)

	// The client that kept reading still gets the stream.
	rec := `{"v":1,"t":"line","seq":9001,"w":"hard","s":[[0,"still here"]]}`
	f.d.push(t, rec)
	for {
		if got := string(waitRecord(t, fast).Rec); strings.Contains(got, "still here") {
			if got != rec {
				t.Fatalf("the fast client read %s, want %s", got, rec)
			}
			break
		}
	}
}

// TestNoRecordClientNoPaneConn proves the gate at the top: no client on the lane
// means no pane conn, and the last client to leave closes it.
func TestNoRecordClientNoPaneConn(t *testing.T) {
	t.Parallel()
	f := newRelayFixture(t, "relaygate")
	c := f.client(t)

	if _, subs := f.d.counts(); subs != 0 {
		t.Fatalf("a viewer that never asked subscribed the pane %d times", subs)
	}
	f.s.mu.Lock()
	held := len(f.s.recPanes)
	f.s.mu.Unlock()
	if held != 0 {
		t.Fatalf("the server holds %d record conns with no record client", held)
	}

	if reply := f.recordSub(t, c); !reply.OK {
		t.Fatalf("record-sub was refused: %s", reply.Error)
	}
	f.subscribed(t)

	// The client leaves: the lane closes the pane conn behind it.
	_ = c.conn.Close()
	waitFor(t, func() bool {
		f.s.mu.Lock()
		defer f.s.mu.Unlock()
		return len(f.s.recPanes) == 0
	})
	waitFor(t, func() bool { return f.d.streamConns() == 0 })
}

// TestRecordSubIsAViewerRead proves the allowlist: record-sub reads content and
// changes nothing, so a viewer runs it without input or control rights.
func TestRecordSubIsAViewerRead(t *testing.T) {
	t.Parallel()
	f := newRelayFixture(t, "relayallow")
	c := f.client(t)
	c.send(t, wire.Msg{Type: "req", Action: "record-sub", ID: 43})
	if reply := c.waitResp(t, "record-sub"); !reply.OK {
		t.Fatalf("a viewer was refused record-sub: %s", reply.Error)
	}
}

// TestRecordSubRefusedByAnOldPane proves the lane never goes silent: a pane that
// cannot answer the subscription is named by a drop record, so a renderer says so
// instead of waiting on nothing.
func TestRecordSubRefusedByAnOldPane(t *testing.T) {
	t.Parallel()
	f := newRelayFixture(t, "relayold")
	f.d.mu.Lock()
	f.d.refuse = true
	f.d.mu.Unlock()
	c := f.client(t)
	if reply := f.recordSub(t, c); !reply.OK {
		t.Fatalf("record-sub was refused: %s", reply.Error)
	}
	m := waitRecord(t, c)
	if !bytes.Contains(m.Rec, []byte(`"t":"drop"`)) || !bytes.Contains(m.Rec, []byte(`"reason":"pane"`)) {
		t.Fatalf("the pane that cannot give records sent %s, want a drop naming the pane", m.Rec)
	}
}

// TestTUIBytesByteIdenticalWithARecordClient proves the lane is additive: a
// sizing client's bytes are the same on a session with a record client as on one
// without.
func TestTUIBytesByteIdenticalWithARecordClient(t *testing.T) {
	t.Parallel()
	plain := newRelayFixture(t, "relayplain")
	watched := newRelayFixture(t, "relaywatched")

	tui := plain.allow.attach(t, "", false)
	tuiWatched := watched.allow.attach(t, "", false)
	viewer := watched.client(t)
	if reply := watched.recordSub(t, viewer); !reply.OK {
		t.Fatalf("record-sub was refused: %s", reply.Error)
	}

	payload := []byte("$ ls\r\nREADME.md  go.mod\r\n")
	plain.s.broadcastBytes(wire.Msg{Type: "bytes", Target: plain.pane, Seq: 1, Data: payload})
	watched.s.broadcastBytes(wire.Msg{Type: "bytes", Target: watched.pane, Seq: 1, Data: payload})
	if got := waitBytes(t, tui); !bytes.Equal(got, payload) {
		t.Fatalf("the plain session's TUI bytes are %q, want the pane's output %q", got, payload)
	}
	if got := waitBytes(t, tuiWatched); !bytes.Equal(got, payload) {
		t.Fatalf("the watched session's TUI bytes are %q, want the plain session's %q", got, payload)
	}
}

// TestRecordLaneFollowsANewDaemon proves a pane whose daemon is replaced keeps
// its lane: the conn the server held points at a daemon that is gone, so the
// lane opens one for the new daemon, asks for its content, and the client that
// was already watching keeps receiving records.
func TestRecordLaneFollowsANewDaemon(t *testing.T) {
	t.Parallel()
	f := newRelayFixture(t, "relayadopt")
	c := f.client(t)
	if reply := f.recordSub(t, c); !reply.OK {
		t.Fatalf("record-sub was refused: %s", reply.Error)
	}
	f.subscribed(t)

	// A new daemon for the same pane: the record conn the lane held belongs to
	// the old one.
	f.s.mu.Lock()
	delete(f.s.panes, f.pane)
	f.s.mu.Unlock()
	if err := f.s.ensurePane(f.pane); err != nil {
		t.Fatalf("adopt the new daemon: %v", err)
	}
	waitFor(t, func() bool {
		_, subs := f.d.counts()
		return subs >= 2
	})

	// The client's stream continues on the new subscription.
	rec := `{"v":1,"t":"line","seq":50,"w":"hard","s":[[0,"new daemon"]]}`
	f.d.push(t, rec)
	for {
		if got := string(waitRecord(t, c).Rec); strings.Contains(got, "new daemon") {
			if got != rec {
				t.Fatalf("the client read %s, want %s", got, rec)
			}
			return
		}
	}
}

// TestRecordLaneSurvivesAQuietGap proves a subscription lasts: the pane says
// nothing for longer than the subscription handshake's bound, and the write it
// makes afterwards still reaches the client. A deadline left on the stream conn
// would end the lane in silence, with the client still believing it subscribed.
func TestRecordLaneSurvivesAQuietGap(t *testing.T) {
	t.Parallel()
	f := newRelayFixture(t, "relayquiet")
	c := f.client(t)
	if reply := f.recordSub(t, c); !reply.OK {
		t.Fatalf("record-sub was refused: %s", reply.Error)
	}
	f.subscribed(t)
	drain(t, c, 100*time.Millisecond)

	// Longer than the handshake's bound. A pane writes nothing in this window,
	// which is what every quiet shell does.
	time.Sleep(2500 * time.Millisecond)

	rec := `{"v":1,"t":"line","seq":31,"w":"hard","s":[[0,"after the gap"]]}`
	f.d.push(t, rec)
	for {
		got := string(waitRecord(t, c).Rec)
		if strings.Contains(got, "after the gap") {
			if got != rec {
				t.Fatalf("the client read %s, want %s", got, rec)
			}
			return
		}
	}
}

// TestRecordLaneResubscribesAfterADroppedConn proves a conn that truly dies is
// replaced: the server dials the pane again and subscribes again, and the client
// that never moved keeps receiving. A lane that gave up here would leave the
// client subscribed to nothing, which is the silence the spec forbids.
func TestRecordLaneResubscribesAfterADroppedConn(t *testing.T) {
	t.Parallel()
	f := newRelayFixture(t, "relayredial")
	c := f.client(t)
	if reply := f.recordSub(t, c); !reply.OK {
		t.Fatalf("record-sub was refused: %s", reply.Error)
	}
	f.subscribed(t)
	drain(t, c, 100*time.Millisecond)

	// The daemon loses the conn, and keeps serving the socket.
	f.d.dropStreams(t)
	waitFor(t, func() bool {
		_, subs := f.d.counts()
		return subs >= 2
	})

	rec := `{"v":1,"t":"line","seq":32,"w":"hard","s":[[0,"after the redial"]]}`
	f.d.push(t, rec)
	for {
		got := string(waitRecord(t, c).Rec)
		if strings.Contains(got, "after the redial") {
			if got != rec {
				t.Fatalf("the client read %s, want %s", got, rec)
			}
			return
		}
	}
}

// TestRecordLaneOutlivesAMissingPaneConn proves the lane does not depend on the
// pane's control conn. The server can lose that conn, declare the pane gone and
// take it back while the daemon keeps running: the record conn is the server's
// own subscription to the daemon's socket, so it must be re-dialled and must keep
// delivering. Waiting on the control conn is how a lane went silent for ever with
// a client still believing it was subscribed.
func TestRecordLaneOutlivesAMissingPaneConn(t *testing.T) {
	t.Parallel()
	f := newRelayFixture(t, "relaynoctrl")
	c := f.client(t)
	if reply := f.recordSub(t, c); !reply.OK {
		t.Fatalf("record-sub was refused: %s", reply.Error)
	}
	f.subscribed(t)
	drain(t, c, 100*time.Millisecond)

	// The server forgets the pane's control conn, and the record conn dies under
	// it. The daemon is still there and still serving its socket.
	f.s.mu.Lock()
	delete(f.s.panes, f.pane)
	f.s.mu.Unlock()
	f.d.dropStreams(t)

	waitFor(t, func() bool {
		_, subs := f.d.counts()
		return subs >= 2
	})

	rec := `{"v":1,"t":"line","seq":41,"w":"hard","s":[[0,"no control conn"]]}`
	f.d.push(t, rec)
	for {
		got := string(waitRecord(t, c).Rec)
		if strings.Contains(got, "no control conn") {
			if got != rec {
				t.Fatalf("the client read %s, want %s", got, rec)
			}
			return
		}
	}
}

// TestRecordClientScreenIsRefused proves the lane's content mode is answered, not
// overridden: a client that asked for records cannot also be handed a picture, so
// a screen request is refused by name instead of being answered OK over a frame
// that never ships.
func TestRecordClientScreenIsRefused(t *testing.T) {
	t.Parallel()
	f := newRelayFixture(t, "relayrecscreen")
	c := f.client(t)
	if reply := f.recordSub(t, c); !reply.OK {
		t.Fatalf("record-sub was refused: %s", reply.Error)
	}
	c.send(t, wire.Msg{Type: "req", Action: "screen", Target: f.pane, ID: 61})
	deadline := time.After(5 * time.Second)
	for {
		select {
		case m, ok := <-c.frames:
			if !ok {
				t.Fatal("the client conn closed before the reply")
			}
			if m.Type == "screen" {
				t.Fatal("a record client was handed a screen frame")
			}
			if m.Type == "resp" && m.ID == 61 {
				if m.OK {
					t.Fatal("the screen request was answered OK")
				}
				if !strings.Contains(m.Error, "record lane") {
					t.Fatalf("the refusal is %q, want it to name the lane", m.Error)
				}
				return
			}
		case <-deadline:
			t.Fatal("no reply to the screen request")
		}
	}
}
