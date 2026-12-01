package webui

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"dm/internal/layout"
	"dm/internal/paths"
	"dm/internal/vt"
	"dm/internal/wire"
)

// streamSession answers one attach with frames, the way a session server does,
// and holds the connection until the client ends it. closed says the connection
// went away, which is how a test proves a viewer stopped.
func streamSession(t *testing.T, sock string, frames ...wire.Msg) (closed <-chan struct{}) {
	t.Helper()
	gone := make(chan struct{})
	var once sync.Once
	closeGone := func() { once.Do(func() { close(gone) }) }
	listenUnix(t, sock, func(c net.Conn) {
		defer closeGone()
		m, err := wire.ReadMsg(c)
		if err != nil || m.Type != "attach" || m.Role != wire.RoleViewer || m.Input {
			return
		}
		for _, f := range frames {
			if err := wire.WriteMsg(c, f); err != nil {
				return
			}
		}
		// Hold the subscription open: the client is the one that ends it.
		_, _ = wire.ReadMsg(c)
	})
	return gone
}

// streamRecordsSession answers one attach and the record subscription that
// follows it, reports the subscription on asked, then sends frames and holds the
// connection until the client ends it.
func streamRecordsSession(t *testing.T, sock string, asked chan<- wire.Msg, frames ...wire.Msg) {
	t.Helper()
	listenUnix(t, sock, func(c net.Conn) {
		m, err := wire.ReadMsg(c)
		if err != nil || m.Type != "attach" || m.Role != wire.RoleViewer || m.Input {
			return
		}
		req, err := wire.ReadMsg(c)
		if err != nil {
			return
		}
		asked <- req
		for _, f := range frames {
			if err := wire.WriteMsg(c, f); err != nil {
				return
			}
		}
		_, _ = wire.ReadMsg(c)
	})
}

// streamSnapshot is a session state lane naming one pane, stamped with the
// version this build speaks.
func streamSnapshot(id string) *wire.Snapshot { return snapshotAt(wire.StreamVersion, id) }

// snapshotAt is a session state lane stamped with version, so a test can play a
// session of a version this build does not know.
func snapshotAt(version int, id string) *wire.Snapshot {
	return &wire.Snapshot{
		Version: version,
		Session: "main",
		Panes:   []wire.PaneInfo{{ID: id, Rect: layout.Rect{W: 20, H: 3}}},
	}
}

// streamScreen is a pane's visible state after its program printed text.
func streamScreen(text string) *vt.Snapshot {
	term := vt.NewTerm(20, 3)
	term.Write([]byte(text))
	term.Flush()
	return term.Snapshot()
}

// sse is one server-sent event as the browser sees it.
type sse struct {
	name string
	data string
}

// readSSE reads n complete events from the stream.
func readSSE(t *testing.T, r io.Reader, n int) []sse {
	t.Helper()
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 4096), 4<<20)
	var out []sse
	var cur sse
	for sc.Scan() {
		line := sc.Text()
		if line == "" {
			if cur.name == "" {
				continue
			}
			out = append(out, cur)
			cur = sse{}
			if len(out) == n {
				return out
			}
			continue
		}
		if name, ok := strings.CutPrefix(line, "event: "); ok {
			cur.name = name
		}
		if d, ok := strings.CutPrefix(line, "data: "); ok {
			cur.data = d
		}
	}
	t.Fatalf("the stream ended after %d events, want %d", len(out), n)
	return nil
}

// decodeFrame unmarshals one event's payload.
func decodeFrame(t *testing.T, ev sse) streamFrame {
	t.Helper()
	var f streamFrame
	if err := json.Unmarshal([]byte(ev.data), &f); err != nil {
		t.Fatalf("event %s: %v", ev.name, err)
	}
	if f.Type != ev.name {
		t.Fatalf("event name %q, payload type %q: one decoder reads both", ev.name, f.Type)
	}
	return f
}

// TestStreamRefusesEveryBadToken proves the stream sits behind the same token
// check as every other /api route: no token and a wrong token are refused the
// same way, before any session is dialed.
func TestStreamRefusesEveryBadToken(t *testing.T) {
	cfg := Config{Session: "main", Root: root(t, "main"), Token: "s3cret"}
	srv := httptest.NewServer(handler(cfg))
	defer srv.Close()

	for _, q := range []string{"", "?t=nope", "?t="} {
		res := get(t, srv.URL, "/api/stream"+q)
		got := body(t, res)
		if res.StatusCode != http.StatusUnauthorized {
			t.Errorf("%q: status %d, want 401", q, res.StatusCode)
		}
		if got != "dm web: bad or missing token\n" {
			t.Errorf("%q: body %q, want the refusal every /api route gives", q, got)
		}
	}
}

// TestStreamStartsWithTheSnapshot proves the first event is the state lane, with
// the stream version in it, so a browser can refuse a version it does not know
// and name the one it saw.
func TestStreamStartsWithTheSnapshot(t *testing.T) {
	session := "main"
	dir := root(t, session)
	streamSession(t, paths.ServerSockAt(dir, session),
		wire.Msg{Type: "snapshot", Snap: streamSnapshot("w1p1")},
	)

	srv := httptest.NewServer(handler(Config{Session: session, Root: dir, Token: "t"}))
	defer srv.Close()

	res := get(t, srv.URL, "/api/stream?t=t")
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status %d", res.StatusCode)
	}
	if ct := res.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("Content-Type %q, want an event stream", ct)
	}
	ev := readSSE(t, res.Body, 1)[0]
	if ev.name != "snapshot" {
		t.Fatalf("first event is %q, want the state lane", ev.name)
	}
	f := decodeFrame(t, ev)
	if f.Snapshot == nil {
		t.Fatal("the first event carries no snapshot")
	}
	if f.Snapshot.Version != wire.StreamVersion {
		t.Fatalf("snapshot version %d, want %d", f.Snapshot.Version, wire.StreamVersion)
	}
	if f.Version != wire.StreamVersion {
		t.Fatalf("event version %d, want the version this route speaks %d", f.Version, wire.StreamVersion)
	}
	if f.SessionVersion != wire.StreamVersion {
		t.Fatalf("sessionVersion %d, want the version the session answered %d", f.SessionVersion, wire.StreamVersion)
	}
	if !wire.StreamVersionOK(f.SessionVersion) {
		t.Fatalf("a browser would refuse version %d", f.SessionVersion)
	}
}

// TestStreamNoSessionEndsWithTheVersion proves a session that is not there still
// names both versions in fields: the one this route speaks, and no session
// version at all, because the session answered nothing. No client parses reason.
func TestStreamNoSessionEndsWithTheVersion(t *testing.T) {
	cfg := Config{Session: "main", Root: root(t, "main"), Token: "t"}
	srv := httptest.NewServer(handler(cfg))
	defer srv.Close()

	res := get(t, srv.URL, "/api/stream?t=t")
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status %d", res.StatusCode)
	}
	ev := readSSE(t, res.Body, 1)[0]
	if ev.name != "end" {
		t.Fatalf("first event is %q, want the stream to end: no session answers", ev.name)
	}
	f := decodeFrame(t, ev)
	if f.Version != wire.StreamVersion {
		t.Fatalf("version %d, want %d: the end frame carries the version this route speaks", f.Version, wire.StreamVersion)
	}
	if f.SessionVersion != 0 {
		t.Fatalf("sessionVersion %d, want none: no session answered", f.SessionVersion)
	}
	if strings.Contains(ev.data, "sessionVersion") {
		t.Fatalf("a version field was sent for a session that answered nothing: %s", ev.data)
	}
	if !strings.Contains(f.Reason, "no such file") && !strings.Contains(f.Reason, "connection refused") {
		t.Fatalf("reason %q does not name the missing socket", f.Reason)
	}
}

// TestStreamUnknownVersionEndsWithTheVersion proves a session this build cannot
// read ends the stream with an end frame naming both versions in fields, so a
// client refuses the one it saw without parsing reason.
func TestStreamUnknownVersionEndsWithTheVersion(t *testing.T) {
	session := "main"
	dir := root(t, session)
	const theySpeak = wire.StreamVersion + 98
	streamSession(t, paths.ServerSockAt(dir, session),
		wire.Msg{Type: "snapshot", Snap: snapshotAt(theySpeak, "w1p1")},
	)

	srv := httptest.NewServer(handler(Config{Session: session, Root: dir, Token: "t"}))
	defer srv.Close()

	res := get(t, srv.URL, "/api/stream?t=t")
	defer func() { _ = res.Body.Close() }()
	ev := readSSE(t, res.Body, 1)[0]
	if ev.name != "end" {
		t.Fatalf("first event is %q, want the stream to end on an unknown version", ev.name)
	}
	f := decodeFrame(t, ev)
	if f.Version != wire.StreamVersion {
		t.Fatalf("version %d, want %d: the end frame names the version this route speaks", f.Version, wire.StreamVersion)
	}
	if f.SessionVersion != theySpeak {
		t.Fatalf("sessionVersion %d, want %d: the end frame names the version the session answered", f.SessionVersion, theySpeak)
	}
	if wire.StreamVersionOK(f.SessionVersion) {
		t.Fatalf("a browser would accept version %d", f.SessionVersion)
	}
	if !strings.Contains(f.Reason, "99") {
		t.Fatalf("reason %q does not name the refused version", f.Reason)
	}
}

// TestStreamCarriesRecordsForOnePane proves the record mode: the stream asks
// the session for one pane's records, and a record event arrives as the pane
// wrote it, with no base64 and no cell frame beside it.
func TestStreamCarriesRecordsForOnePane(t *testing.T) {
	session := "main"
	dir := root(t, session)
	asked := make(chan wire.Msg, 1)
	rec := []byte(`{"v":1,"t":"line","seq":2,"w":"hard","s":[[0,"recorded"]]}`)
	streamRecordsSession(t, paths.ServerSockAt(dir, session), asked,
		wire.Msg{Type: "snapshot", Snap: streamSnapshot("w1p1")},
		wire.Msg{Type: "resp", Action: "record-sub", ID: 1, OK: true},
		wire.Msg{Type: "record", Target: "w1p1", Rec: rec},
	)

	srv := httptest.NewServer(handler(Config{Session: session, Root: dir, Token: "t"}))
	defer srv.Close()

	res := get(t, srv.URL, "/api/stream?t=t&records=1&pane=w1p1")
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status %d", res.StatusCode)
	}

	select {
	case req := <-asked:
		if req.Action != "record-sub" {
			t.Fatalf("the stream sent %q, want the record subscription", req.Action)
		}
		if req.Target != "w1p1" {
			t.Fatalf("the subscription names %q, want the pane the page is drawing", req.Target)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the stream never asked for records")
	}

	evs := readSSE(t, res.Body, 2)
	if got := []string{evs[0].name, evs[1].name}; strings.Join(got, ",") != "snapshot,record" {
		t.Fatalf("events %v, want snapshot,record", got)
	}
	f := decodeFrame(t, evs[1])
	if f.Pane != "w1p1" {
		t.Fatalf("record pane %q", f.Pane)
	}
	if string(f.Record) != string(rec) {
		t.Fatalf("the record event carries %s, want the pane's own record %s", f.Record, rec)
	}
	if f.Data != "" {
		t.Fatalf("the record event carries base64 data %q", f.Data)
	}

	// The record is one object a browser reads without a copy of its shape.
	var obj struct {
		V int    `json:"v"`
		T string `json:"t"`
	}
	if err := json.Unmarshal(f.Record, &obj); err != nil {
		t.Fatalf("the record is not JSON: %v", err)
	}
	if obj.V != wire.RecordVersion || obj.T != "line" {
		t.Fatalf("the record says v=%d t=%q, want the pane's own v and t", obj.V, obj.T)
	}
}

// TestStreamRefusesABadPane proves a malformed pane id is refused before any
// session is dialled, the way every other pane route refuses one.
func TestStreamRefusesABadPane(t *testing.T) {
	cfg := Config{Session: "main", Root: root(t, "main"), Token: "t"}
	srv := httptest.NewServer(handler(cfg))
	defer srv.Close()

	res := get(t, srv.URL, "/api/stream?t=t&records=1&pane=bogus")
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("status %d, want 400", res.StatusCode)
	}
}

// TestStreamCarriesScreenAndBytes proves a pane's screen event and its bytes
// event arrive in the lane's order, with base64 that decodes: a screen into a vt
// snapshot, bytes into the bytes the pane printed.
func TestStreamCarriesScreenAndBytes(t *testing.T) {
	session := "main"
	dir := root(t, session)
	streamSession(t, paths.ServerSockAt(dir, session),
		wire.Msg{Type: "snapshot", Snap: streamSnapshot("w1p1")},
		wire.Msg{Type: "screen", Target: "w1p1", VTSnap: streamScreen("AB")},
		wire.Msg{Type: "bytes", Target: "w1p1", Data: []byte("CD")},
	)

	srv := httptest.NewServer(handler(Config{Session: session, Root: dir, Token: "t", ReadOnly: true}))
	defer srv.Close()

	// A read only listener serves the same stream: the route sends no key, no
	// claim and no resize, so the flag changes nothing about it.
	res := get(t, srv.URL, "/api/stream?t=t")
	defer func() { _ = res.Body.Close() }()
	evs := readSSE(t, res.Body, 3)

	got := []string{evs[0].name, evs[1].name, evs[2].name}
	if want := []string{"snapshot", "screen", "bytes"}; strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("events %v, want %v", got, want)
	}

	screen := decodeFrame(t, evs[1])
	if screen.Pane != "w1p1" {
		t.Fatalf("screen pane %q", screen.Pane)
	}
	raw, err := base64.StdEncoding.DecodeString(screen.Data)
	if err != nil {
		t.Fatalf("screen data is not base64: %v", err)
	}
	var snap vt.Snapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		t.Fatalf("screen data is not a vt snapshot: %v", err)
	}
	if text := snapText(&snap); !strings.Contains(text, "AB") {
		t.Fatalf("screen decodes to %q, want the pane's picture", text)
	}

	live := decodeFrame(t, evs[2])
	if live.Pane != "w1p1" {
		t.Fatalf("bytes pane %q", live.Pane)
	}
	if live.SessionVersion != wire.StreamVersion {
		t.Fatalf("bytes sessionVersion %d, want %d: every frame after the snapshot repeats it", live.SessionVersion, wire.StreamVersion)
	}
	b, err := base64.StdEncoding.DecodeString(live.Data)
	if err != nil {
		t.Fatalf("bytes data is not base64: %v", err)
	}
	if string(b) != "CD" {
		t.Fatalf("bytes decode to %q, want the live output", b)
	}
}

// TestStreamCancelClosesTheViewer proves a client that walks away stops the
// subscription: the session sees the socket close, and the request leaves no
// goroutine behind.
func TestStreamCancelClosesTheViewer(t *testing.T) {
	session := "main"
	dir := root(t, session)
	gone := streamSession(t, paths.ServerSockAt(dir, session),
		wire.Msg{Type: "snapshot", Snap: streamSnapshot("w1p1")},
	)

	srv := httptest.NewServer(handler(Config{Session: session, Root: dir, Token: "t"}))
	t.Cleanup(srv.Close)
	// The baseline holds the listener and the server, so the only goroutines
	// the wait can see are the ones the stream opened.
	base := runtime.NumGoroutine()

	res := get(t, srv.URL, "/api/stream?t=t")
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status %d", res.StatusCode)
	}
	readSSE(t, res.Body, 1)
	_ = res.Body.Close()

	select {
	case <-gone:
	case <-time.After(5 * time.Second):
		t.Fatal("the session socket stayed open after the client left")
	}
	waitGoroutines(t, base)
}

// stalledWriter is a phone that stopped reading: every Write waits for release.
type stalledWriter struct {
	header  http.Header
	release chan struct{}
	started chan struct{}
	once    sync.Once
	mu      sync.Mutex
	buf     bytes.Buffer
}

func newStalledWriter() *stalledWriter {
	return &stalledWriter{header: http.Header{}, release: make(chan struct{}), started: make(chan struct{})}
}

func (s *stalledWriter) Header() http.Header { return s.header }

func (s *stalledWriter) WriteHeader(int) {}

func (s *stalledWriter) Flush() {}

func (s *stalledWriter) Write(b []byte) (int, error) {
	s.once.Do(func() { close(s.started) })
	<-s.release
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.Write(b)
}

// body returns what the writer took after it was released.
func (s *stalledWriter) body() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.String()
}

// streamFlood answers one attach with bytes frames until the socket refuses
// them, and reports how many it wrote. A session that keeps writing proves the
// lane was never blocked behind a client that reads nothing.
func streamFlood(t *testing.T, sock string) <-chan int {
	t.Helper()
	wrote := make(chan int, 1)
	payload := bytes.Repeat([]byte("x"), 2048)
	listenUnix(t, sock, func(c net.Conn) {
		m, err := wire.ReadMsg(c)
		if err != nil || m.Type != "attach" {
			wrote <- 0
			return
		}
		n := 0
		for range 4096 {
			if err := wire.WriteMsg(c, wire.Msg{Type: "bytes", Target: "w1p1", Data: payload}); err != nil {
				break
			}
			n++
		}
		wrote <- n
	})
	return wrote
}

// TestStreamSlowReaderClosesTheStream proves the policy this route picked: a
// client that falls more than streamQueueLimit events behind is dropped, not
// waited for. The session keeps delivering while the phone reads nothing, and
// the stream ends with one event naming why, so the reconnect re-snapshots.
func TestStreamSlowReaderClosesTheStream(t *testing.T) {
	session := "main"
	dir := root(t, session)
	wrote := streamFlood(t, paths.ServerSockAt(dir, session))

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	req := httptest.NewRequest(http.MethodGet, "/api/stream?t=t", nil).WithContext(ctx)
	w := newStalledWriter()
	t.Cleanup(func() {
		select {
		case <-w.release:
		default:
			close(w.release)
		}
	})
	served := make(chan struct{})
	go func() {
		defer close(served)
		handler(Config{Session: session, Root: dir, Token: "t"}).ServeHTTP(w, req)
	}()

	// The lane must keep delivering while the client reads nothing.
	select {
	case n := <-wrote:
		if n <= streamQueueLimit {
			t.Fatalf("the session wrote %d frames, want more than the queue holds: the lane stalled", n)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the session stalled behind a slow reader")
	}

	close(w.release)
	select {
	case <-served:
	case <-time.After(5 * time.Second):
		t.Fatal("the stream did not end after the client fell behind")
	}

	got := w.body()
	i := strings.LastIndex(got, "event: end\n")
	if i < 0 {
		t.Fatalf("the stream ended with no end event:\n%s", tail(got, 200))
	}
	if !strings.Contains(got[i:], "slow reader") {
		t.Fatalf("the end event names no reason:\n%s", tail(got, 200))
	}
}

// tail returns the last n bytes of s, so a failure prints the end of a stream
// instead of all of it.
func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return "..." + s[len(s)-n:]
}
