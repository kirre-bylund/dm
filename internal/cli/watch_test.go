package cli

// dm watch's two shapes: the record stream by default, and the frames it printed
// before the record stream existed under --raw. Both run against a fake session
// on the session's socket, so the test drives the real viewer and the real
// printer with no daemon.

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"dm/internal/paths"
	"dm/internal/viewer"
	"dm/internal/vt"
	"dm/internal/wire"
)

// watchFixtureRecords are the records the fake session streams, as it would send them.
var watchFixtureRecords = []string{
	`{"v":1,"t":"styles","seq":1,"s":[{"fg":"p1","a":"b"}]}`,
	`{"v":1,"t":"line","seq":2,"w":"hard","s":[[0,"hello from the pane"]]}`,
}

// watchFake is a fake session on the session socket. It takes the attach frame,
// answers it with a snapshot, then plays one content lane: the record stream, or
// the frames --raw prints. It keeps the frames the verb sent, so a test proves
// which lane it asked for.
type watchFake struct {
	mu   sync.Mutex
	sent []wire.Msg
}

// startWatchSession listens on one session's socket and serves the first
// connection it takes, so runWatch dials the test.
func startWatchSession(t *testing.T, root, name string, records bool) *watchFake {
	t.Helper()
	f := &watchFake{}
	sock := paths.ServerSockAt(root, name)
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
		c, err := ln.Accept()
		if err != nil {
			return
		}
		f.serve(c, name, records)
	}()
	return f
}

// serve plays one watch connection.
func (f *watchFake) serve(c net.Conn, name string, records bool) {
	defer func() { _ = c.Close() }()
	// The attach frame, then the state lane every stream starts with.
	m, err := wire.ReadMsg(c)
	if err != nil {
		return
	}
	f.keep(m)
	snap := &wire.Snapshot{Version: wire.StreamVersion, Session: name, Cols: 100, Rows: 30}
	if err := wire.WriteMsg(c, wire.Msg{Type: "snapshot", Snap: snap}); err != nil {
		return
	}
	if records {
		// The subscription, then its content, then a frame that ends the run:
		// a session refusing a request is fatal to a viewer.
		m, err := wire.ReadMsg(c)
		if err != nil {
			return
		}
		f.keep(m)
		_ = wire.WriteMsg(c, wire.Msg{Type: "resp", Action: "record-sub", ID: m.ID, OK: true})
		for _, rec := range watchFixtureRecords {
			if err := wire.WriteMsg(c, wire.Msg{Type: "record", Target: "w1p1", Rec: []byte(rec)}); err != nil {
				return
			}
		}
	} else {
		// The frame lane a viewer of the cells got before the record stream.
		term := vt.NewTerm(20, 2)
		term.Write([]byte("hi"))
		_ = wire.WriteMsg(c, wire.Msg{Type: "screen", Target: "w1p1", VTSnap: term.Snapshot()})
		_ = wire.WriteMsg(c, wire.Msg{Type: "bytes", Target: "w1p1", Data: []byte("hi")})
	}
	_ = wire.WriteMsg(c, wire.Msg{Type: "resp", OK: false, Error: "watch fake: stream over"})
}

// keep records one frame the verb sent.
func (f *watchFake) keep(m wire.Msg) {
	f.mu.Lock()
	f.sent = append(f.sent, m)
	f.mu.Unlock()
}

// asked reports whether the verb sent a request for the given action.
func (f *watchFake) asked(action string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, m := range f.sent {
		if m.Type == "req" && m.Action == action {
			return true
		}
	}
	return false
}

// startWatchExitSession serves one watch whose pane dies twice over: the pane's own
// exit record, then the session's exit frame for the same death. That is the
// graceful path a pane takes when it reaches its own end.
func startWatchExitSession(t *testing.T, root, name string) {
	t.Helper()
	sock := paths.ServerSockAt(root, name)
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
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer func() { _ = c.Close() }()
		// The attach frame, then the state lane.
		if _, err := wire.ReadMsg(c); err != nil {
			return
		}
		snap := &wire.Snapshot{Version: wire.StreamVersion, Session: name, Cols: 100, Rows: 30}
		if err := wire.WriteMsg(c, wire.Msg{Type: "snapshot", Snap: snap}); err != nil {
			return
		}
		// The record subscription, its content, then the death: a record from the
		// pane, then the session's frame for it.
		m, err := wire.ReadMsg(c)
		if err != nil {
			return
		}
		_ = wire.WriteMsg(c, wire.Msg{Type: "resp", Action: "record-sub", ID: m.ID, OK: true})
		_ = wire.WriteMsg(c, wire.Msg{Type: "record", Target: "w1p1",
			Rec: []byte(`{"v":1,"t":"exit","pane":"w1p1"}`)})
		_ = wire.WriteMsg(c, wire.Msg{Type: "exit", Target: "w1p1"})
		_ = wire.WriteMsg(c, wire.Msg{Type: "resp", OK: false, Error: "watch fake: stream over"})
	}()
}

// watchRun is one watch test's flags, dialling the fake session at root.
func watchRun(t *testing.T, root, name string, argv ...string) *cmdFlags {
	t.Helper()
	c := newFlagsAt(root, "watch")
	if err := c.parse(argv); err != nil {
		t.Fatalf("parse watch flags: %v", err)
	}
	c.session = name
	return c
}

// watchLines splits the verb's output into its NDJSON lines.
func watchLines(t *testing.T, out string) []map[string]any {
	t.Helper()
	var lines []map[string]any
	for _, line := range strings.Split(strings.TrimSuffix(out, "\n"), "\n") {
		if line == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("line %q is not one JSON object: %v", line, err)
		}
		lines = append(lines, m)
	}
	return lines
}

// TestWatchPrintsRecordsByDefault proves the default output is the record
// stream: the verb subscribes with record-sub, every line is one record, the
// pane's records arrive whole, and the state lane is a record of the same shape.
func TestWatchPrintsRecordsByDefault(t *testing.T) {
	t.Parallel()
	root, name := t.TempDir(), "watchrecords"
	fake := startWatchSession(t, root, name, true)

	var out bytes.Buffer
	err := runWatchAt(&out, watchRun(t, root, name))
	if err == nil {
		// The fake ends the stream with a refusal, which is how a session says
		// it will do no more. Anything else is a real failure.
		t.Fatal("the watch outlived the fake session")
	}
	if !strings.Contains(err.Error(), "watch fake: stream over") {
		t.Fatalf("the watch ended with %v, want the session's refusal", err)
	}
	if !fake.asked("record-sub") {
		t.Fatal("the default watch never asked for the record stream")
	}

	lines := watchLines(t, out.String())
	if len(lines) != 3 {
		t.Fatalf("the watch printed %d lines, want the snapshot and two records: %q", len(lines), out.String())
	}
	if lines[0]["t"] != "snapshot" {
		t.Errorf("the first line is %v, want the state lane as a record", lines[0])
	}
	if lines[0]["snap"] == nil {
		t.Errorf("the snapshot record carries no session: %v", lines[0])
	}
	for i, want := range watchFixtureRecords {
		got := lines[i+1]
		if got["t"] != "line" && got["t"] != "styles" {
			t.Errorf("line %d is %v, want the pane's record", i+2, got)
		}
		var rec map[string]any
		if err := json.Unmarshal([]byte(want), &rec); err != nil {
			t.Fatalf("decode the fixture: %v", err)
		}
		if got["t"] != rec["t"] || got["seq"] != rec["seq"] {
			t.Errorf("line %d is %v, want %s verbatim", i+2, got, want)
		}
	}
	for _, line := range lines {
		if _, isFrame := line["type"]; isFrame {
			t.Errorf("a record line carries a frame's type: %v", line)
		}
	}
	// A pane's record names its pane, flat beside its version and type: the seq
	// counter and the style table are per pane.
	for _, line := range lines[1:] {
		if got, _ := line["pane"].(string); got != "w1p1" {
			t.Errorf("a record line names pane %v, want the pane it came from", line["pane"])
		}
		if _, ok := line["v"]; !ok {
			t.Errorf("a record line lost its version: %v", line)
		}
	}
}

// TestWatchRawPrintsTheFrameShape proves --raw keeps the output anything parsing
// watch today reads: the snapshot, screen and bytes frames with their type key
// and base64 payloads, and no record subscription.
func TestWatchRawPrintsTheFrameShape(t *testing.T) {
	t.Parallel()
	root, name := t.TempDir(), "watchraw"
	fake := startWatchSession(t, root, name, false)

	var out bytes.Buffer
	if err := runWatchAt(&out, watchRun(t, root, name, "--raw")); err == nil {
		t.Fatal("the watch outlived the fake session")
	}
	if fake.asked("record-sub") {
		t.Fatal("--raw asked for the record stream")
	}

	lines := watchLines(t, out.String())
	if len(lines) != 3 {
		t.Fatalf("the watch printed %d lines, want the snapshot, screen and bytes frames: %q", len(lines), out.String())
	}
	var types []string
	for _, line := range lines {
		if _, isRecord := line["t"]; isRecord {
			t.Errorf("a frame line carries a record's type: %v", line)
		}
		got, _ := line["type"].(string)
		types = append(types, got)
	}
	if strings.Join(types, ",") != "snapshot,screen,bytes" {
		t.Fatalf("the frames are %v, want the snapshot, screen and bytes", types)
	}
	if lines[1]["pane"] != "w1p1" {
		t.Errorf("the screen frame names %v, want the pane", lines[1]["pane"])
	}
	data, _ := lines[2]["data"].(string)
	raw, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		t.Fatalf("the bytes frame payload is not base64: %v", err)
	}
	if string(raw) != "hi" {
		t.Errorf("the bytes frame carries %q, want the pane's output", raw)
	}
}

// TestWatchUsageNamesTheDefaultAndTheFlag proves the help says which output is
// which, because the default changed and an operator reading it must know.
func TestWatchUsageNamesTheDefaultAndTheFlag(t *testing.T) {
	t.Parallel()
	text := usageOf(t, watchRun(t, t.TempDir(), "watchusage"))
	for _, want := range []string{"--raw", "record", "dm watch [session]"} {
		if !strings.Contains(text, want) {
			t.Errorf("dm watch -h does not name %q: %q", want, text)
		}
	}
}

// TestWatchPrintsOneExitPerPane proves a pane's death is printed once. A pane that
// reaches its own end sends an exit record on the lane, and the session sends an
// exit frame for the same death; the first names the pane, and the second must not
// repeat it. The order is checked both ways: the relay sends the record first, and
// a reconnect can deliver the frame alone.
func TestWatchPrintsOneExitPerPane(t *testing.T) {
	t.Parallel()
	rec := `{"v":1,"t":"exit","pane":"w1p1"}`
	for _, order := range []string{"record first", "frame first"} {
		var out bytes.Buffer
		w := &watchRecords{out: &out, exited: map[string]bool{}}
		events := []viewer.Event{
			{Type: viewer.EventRecord, Pane: "w1p1", Rec: []byte(rec)},
			{Type: viewer.EventExit, Pane: "w1p1"},
		}
		if order == "frame first" {
			events[0], events[1] = events[1], events[0]
		}
		for _, ev := range events {
			if err := w.line(ev); err != nil {
				t.Fatalf("%s: %v", order, err)
			}
		}
		lines := watchLines(t, out.String())
		if len(lines) != 1 {
			t.Fatalf("%s: dm watch printed %d exit records %q, want one", order, len(lines), out.String())
		}
		if got, _ := lines[0]["pane"].(string); got != "w1p1" {
			t.Errorf("%s: the exit record names pane %v", order, lines[0]["pane"])
		}
		if lines[0]["t"] != "exit" {
			t.Errorf("%s: the record is %v, want an exit", order, lines[0])
		}
	}
}

// TestWatchPrintsOneExitPerPaneThroughTheVerb proves the duplicate is gone through
// the verb and a fake session: the pane sends its own exit record and the session
// sends the exit frame for the same death, and dm watch prints one exit record.
func TestWatchPrintsOneExitPerPaneThroughTheVerb(t *testing.T) {
	t.Parallel()
	root, name := t.TempDir(), "watchexitonce"
	startWatchExitSession(t, root, name)

	var out bytes.Buffer
	err := runWatchAt(&out, watchRun(t, root, name))
	if err == nil {
		t.Fatal("the watch outlived the fake session")
	}
	lines := watchLines(t, out.String())
	var exits []map[string]any
	for _, line := range lines {
		if line["t"] == "exit" {
			exits = append(exits, line)
		}
	}
	if len(exits) != 1 {
		t.Fatalf("dm watch printed %d exit records, want one: %q", len(exits), out.String())
	}
	if got, _ := exits[0]["pane"].(string); got != "w1p1" {
		t.Errorf("the exit record names pane %v, want the pane that died", exits[0]["pane"])
	}
}
