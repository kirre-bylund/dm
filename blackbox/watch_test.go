package blackbox

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"testing"
	"time"

	"dm/internal/vt"
)

// watchLine is one NDJSON line dm watch prints, as a consumer reads it.
type watchLine struct {
	Type     string         `json:"type"`
	Snapshot map[string]any `json:"snapshot"`
	Pane     string         `json:"pane"`
	Data     string         `json:"data"`
}

// watchFrame is one line off stdout, or why the line is not one of the stream.
// The reader goroutine cannot fail a test, so it hands the reason to the test
// goroutine, which can.
type watchFrame struct {
	line watchLine
	err  error
}

// parseWatchLine decodes one line dm watch printed. Stdout carries the stream
// and nothing else, so a line that is not JSON, or whose type is not one of the
// four the contract names, is an error. A reader in any language, jq included,
// rejects such a stream, and so does this test.
func parseWatchLine(raw []byte) (watchLine, error) {
	var line watchLine
	if err := json.Unmarshal(raw, &line); err != nil {
		return line, fmt.Errorf("dm watch wrote a line to stdout that is not JSON %q: %w", raw, err)
	}
	switch line.Type {
	case "snapshot", "screen", "bytes", "exit":
		return line, nil
	}
	return line, fmt.Errorf("dm watch wrote a line to stdout of type %q, want snapshot, screen, bytes or exit: %q", line.Type, raw)
}

// watchStream is one dm watch process and the lines it prints. The caller ends
// the watch the way a consumer does, by killing the session.
type watchStream struct {
	t      *testing.T
	cmd    *exec.Cmd
	stderr *bytes.Buffer
	lines  chan watchFrame
}

// startWatch runs dm watch --raw on a session and reads its stdout in one
// goroutine. The frame lane is what these tests assert; the record lane, which is
// the default, has its own file.
func startWatch(t *testing.T, h *harness, session string) *watchStream {
	t.Helper()
	w := &watchStream{
		t:      t,
		cmd:    exec.Command(h.bin, "watch", "--raw", "-s", session),
		stderr: &bytes.Buffer{},
		lines:  make(chan watchFrame, 64),
	}
	w.cmd.Env = h.env
	stdout, err := w.cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("watch stdout: %v", err)
	}
	w.cmd.Stderr = w.stderr
	if err := w.cmd.Start(); err != nil {
		t.Fatalf("start dm watch: %v", err)
	}
	go func() {
		defer close(w.lines)
		sc := bufio.NewScanner(stdout)
		// A screen line carries a whole vt snapshot, so one line can be wide.
		sc.Buffer(make([]byte, 0, 64<<10), 4<<20)
		for sc.Scan() {
			// The scanner's buffer is only valid until the next Scan, so the
			// line is decoded and its bytes copied into the error before the
			// loop moves on.
			line, err := parseWatchLine(sc.Bytes())
			if err != nil {
				w.lines <- watchFrame{err: err}
				return
			}
			w.lines <- watchFrame{line: line}
		}
	}()
	return w
}

// next is the one way a test reads the stream. It fails the test on a line that
// is not a frame, so no read site can swallow a stray diagnostic the way a skip
// would.
func (w *watchStream) next(ended, missing string, deadline <-chan time.Time) watchLine {
	w.t.Helper()
	for {
		select {
		case frame, ok := <-w.lines:
			if !ok {
				w.t.Fatalf("%s, stderr:\n%s", ended, w.stderr.String())
			}
			if frame.err != nil {
				w.t.Fatalf("dm watch stream: %v", frame.err)
			}
			return frame.line
		case <-deadline:
			w.t.Fatalf("dm watch printed no %s within %s, stderr:\n%s", missing, waitBudget, w.stderr.String())
		}
	}
}

// drain judges the rest of the stream, not only the lines an assertion needed:
// a stray diagnostic after the last assertion is the same breach as one before
// it. The stream must be over first.
func (w *watchStream) drain() {
	w.t.Helper()
	for frame := range w.lines {
		if frame.err != nil {
			w.t.Fatalf("dm watch stream: %v", frame.err)
		}
	}
}

// waitExit waits for dm watch to leave after its session died and returns its
// error. A watch that hangs on a socket nobody answers fails here.
func (w *watchStream) waitExit() error {
	w.t.Helper()
	done := make(chan error, 1)
	go func() { done <- w.cmd.Wait() }()
	select {
	case err := <-done:
		return err
	case <-time.After(waitBudget):
		_ = w.cmd.Process.Kill()
		w.t.Fatalf("dm watch did not exit after the session died, stderr:\n%s", w.stderr.String())
		return nil
	}
}

// TestWatchStreamsASession proves dm watch through the binary: it prints a
// snapshot naming every pane and the bytes a pane produces, and it ends when
// the session dies instead of hanging on a socket that is gone. The output is
// one JSON object per line on stdout, so a reader in any language can take it.
func TestWatchStreamsASession(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	s := "watche2e"
	h.run("new", "-s", s)
	panes := h.panes(s)
	if len(panes) != 1 {
		t.Fatalf("a new session has %d panes, want 1", len(panes))
	}

	w := startWatch(t, h, s)

	// The attach burst is the snapshot, then one screen per pane. Every pane
	// the session lists must be named, in whatever order the server sends them.
	deadline := time.After(waitBudget)
	want := map[string]bool{}
	for _, id := range panes {
		want[id] = true
	}
	for len(want) > 0 {
		line := w.next(
			"dm watch exited before its snapshot named every pane",
			"snapshot naming every pane",
			deadline,
		)
		if line.Type != "snapshot" || line.Snapshot == nil {
			continue
		}
		raw, _ := line.Snapshot["panes"].([]any)
		for _, p := range raw {
			m, _ := p.(map[string]any)
			id, _ := m["id"].(string)
			delete(want, id)
		}
	}

	// A pane writes a marker. The typed command is split, so only the
	// program's own output carries the joined needle: an echo of the command
	// line cannot satisfy the assertion.
	const marker = "WATCHMARK-E2E"
	h.run("write-to", panes[0], "-s", s, "--msg", `echo WATCH""MARK-E2E`, "--enter")

	// A pane's output can arrive in more than one bytes frame, so the bytes of
	// every frame join before the search. The frames stay in order, which is
	// the lane's contract.
	var out strings.Builder
	deadline = time.After(waitBudget)
	for !strings.Contains(out.String(), marker) {
		line := w.next(
			"dm watch exited before the pane's output",
			"bytes frame carrying the pane's output",
			deadline,
		)
		if line.Type != "bytes" {
			continue
		}
		b, err := base64.StdEncoding.DecodeString(line.Data)
		if err != nil {
			t.Fatalf("bytes line carries bad base64 %q: %v", line.Data, err)
		}
		out.Write(b)
	}

	// The session dies. A watch is a subscription, so it reports the reason it
	// gave up and exits; it must not hang on a socket nobody answers.
	h.run("kill", "-s", s)
	if err := w.waitExit(); err == nil {
		t.Fatalf("dm watch exited clean, want a failure reporting the dead session, stderr:\n%s", w.stderr.String())
	}
	if !strings.Contains(w.stderr.String(), "gave up") {
		t.Fatalf("dm watch stderr = %q, want the reason it gave up", w.stderr.String())
	}

	// The stream is over, so the whole of it can be judged: a stray diagnostic
	// after the pane's output is the same breach as one before it.
	w.drain()
}

// TestWatchScreenLinesCarryThePanePicture proves a screen line is a picture a
// consumer can build, not a shape. Its data must be base64 of the pane's vt
// snapshot, at the pane's size and with the pane's text on it. A screen line
// that carries nothing, or a picture of another pane or another size, passes
// every other assertion the stream makes.
func TestWatchScreenLinesCarryThePanePicture(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	s := "watchscreen"
	h.run("new", "-s", s)
	pane := h.focus(s)

	// The pane prints a marker before the watch attaches, so the attach burst's
	// screen is the picture of a pane that already says something. The typed
	// command is split, so only the program's output carries the joined needle.
	const marker = "WATCHSCR-PIC"
	h.run("write-to", pane, "-s", s, "--msg", `echo WATCH""SCR-PIC`, "--enter")
	h.waitFor(s, pane, marker)

	rect := h.rects(s)[pane]

	w := startWatch(t, h, s)

	deadline := time.After(waitBudget)
	var screen watchLine
	for screen.Type != "screen" || screen.Pane != pane {
		line := w.next(
			"dm watch exited before the pane's screen",
			"screen line for the pane",
			deadline,
		)
		if line.Type == "screen" && line.Pane == pane {
			screen = line
		}
	}
	if screen.Data == "" {
		t.Fatalf("screen line for pane %s carries no data, want base64 of its vt snapshot: %+v", pane, screen)
	}
	b, err := base64.StdEncoding.DecodeString(screen.Data)
	if err != nil {
		t.Fatalf("screen line for pane %s carries bad base64 %q: %v", pane, screen.Data, err)
	}
	snap, err := vt.DecodeSnapshot(b)
	if err != nil {
		t.Fatalf("screen line for pane %s does not decode to a vt snapshot: %v", pane, err)
	}
	if snap.Cols != rect.W || snap.Rows != rect.H {
		t.Fatalf("screen picture for pane %s is %dx%d, want the pane's %dx%d",
			pane, snap.Cols, snap.Rows, rect.W, rect.H)
	}
	term := vt.NewTerm(rect.W, rect.H)
	if err := term.Restore(snap); err != nil {
		t.Fatalf("restore the picture of pane %s: %v", pane, err)
	}
	found := false
	for y := 0; y < rect.H; y++ {
		if strings.Contains(term.Grid().Text(y), marker) {
			found = true
		}
	}
	if !found {
		t.Fatalf("screen picture of pane %s lost its text %q, row 0: %s", pane, marker, term.Grid().Text(0))
	}

	h.run("kill", "-s", s)
	if err := w.waitExit(); err == nil {
		t.Fatalf("dm watch exited clean after the session died, want a failure, stderr:\n%s", w.stderr.String())
	}
	w.drain()
}

// TestWatchReportsAPaneExit proves a pane's death is a line of its own naming
// the pane, and that it does not end the watch: the rest of the session keeps
// streaming after it.
func TestWatchReportsAPaneExit(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	s := "watchexit"
	h.run("new", "-s", s)
	doomed := h.focus(s)
	survivor := h.split(s, doomed, "right")
	if survivor == doomed {
		t.Fatalf("a split returned the pane it split, %q", survivor)
	}

	w := startWatch(t, h, s)

	// The watch is attached once the attach burst is through: a screen per
	// pane. Only then can a death be a frame of this stream rather than one the
	// subscription missed.
	deadline := time.After(waitBudget)
	seen := map[string]bool{}
	for len(seen) < 2 {
		line := w.next(
			"dm watch exited before its attach burst named every pane",
			"screen line per pane",
			deadline,
		)
		if line.Type == "screen" {
			seen[line.Pane] = true
		}
	}

	// The pane's shell leaves, so the pane dies the way an operator's does.
	h.run("write-to", doomed, "-s", s, "--msg", "exit", "--enter")

	deadline = time.After(waitBudget)
	var exit watchLine
	for exit.Type != "exit" {
		line := w.next(
			"dm watch exited with the session still up",
			"exit line naming the dead pane",
			deadline,
		)
		if line.Type == "exit" {
			exit = line
		}
	}
	if exit.Pane != doomed {
		t.Fatalf("exit line names pane %q, want the dead %q", exit.Pane, doomed)
	}

	// The stream carries on for the rest of the session: the surviving pane
	// still prints, and its bytes still arrive.
	const marker = "WATCHEXIT-ALIVE"
	h.run("write-to", survivor, "-s", s, "--msg", `echo WATCH""EXIT-ALIVE`, "--enter")
	var out strings.Builder
	deadline = time.After(waitBudget)
	for !strings.Contains(out.String(), marker) {
		line := w.next(
			"dm watch stopped after a pane died",
			"bytes frame from the surviving pane",
			deadline,
		)
		if line.Type != "bytes" || line.Pane != survivor {
			continue
		}
		b, err := base64.StdEncoding.DecodeString(line.Data)
		if err != nil {
			t.Fatalf("bytes line carries bad base64 %q: %v", line.Data, err)
		}
		out.Write(b)
	}

	h.run("kill", "-s", s)
	if err := w.waitExit(); err == nil {
		t.Fatalf("dm watch exited clean after the session died, want a failure, stderr:\n%s", w.stderr.String())
	}
	w.drain()
}
