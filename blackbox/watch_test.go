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

	watch := exec.Command(h.bin, "watch", "-s", s)
	watch.Env = h.env
	stdout, err := watch.StdoutPipe()
	if err != nil {
		t.Fatalf("watch stdout: %v", err)
	}
	var stderr bytes.Buffer
	watch.Stderr = &stderr
	if err := watch.Start(); err != nil {
		t.Fatalf("start dm watch: %v", err)
	}

	lines := make(chan watchFrame, 64)
	go func() {
		defer close(lines)
		sc := bufio.NewScanner(stdout)
		// A screen line carries a whole vt snapshot, so one line can be wide.
		sc.Buffer(make([]byte, 0, 64<<10), 4<<20)
		for sc.Scan() {
			// The scanner's buffer is only valid until the next Scan, so the
			// line is decoded and its bytes copied into the error before the
			// loop moves on.
			line, err := parseWatchLine(sc.Bytes())
			if err != nil {
				lines <- watchFrame{err: err}
				return
			}
			lines <- watchFrame{line: line}
		}
	}()

	// next is the one way the test reads the stream. It fails the test on a
	// line that is not a frame, so no read site can swallow a stray diagnostic
	// the way a skip would.
	next := func(ended, missing string, deadline <-chan time.Time) watchLine {
		t.Helper()
		for {
			select {
			case frame, ok := <-lines:
				if !ok {
					t.Fatalf("%s, stderr:\n%s", ended, stderr.String())
				}
				if frame.err != nil {
					t.Fatalf("dm watch stream: %v", frame.err)
				}
				return frame.line
			case <-deadline:
				t.Fatalf("dm watch printed no %s within %s, stderr:\n%s", missing, waitBudget, stderr.String())
			}
		}
	}

	// The attach burst is the snapshot, then one screen per pane. Every pane
	// the session lists must be named, in whatever order the server sends them.
	deadline := time.After(waitBudget)
	want := map[string]bool{}
	for _, id := range panes {
		want[id] = true
	}
	for len(want) > 0 {
		line := next(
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
		line := next(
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
	done := make(chan error, 1)
	go func() { done <- watch.Wait() }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatalf("dm watch exited clean, want a failure reporting the dead session, stderr:\n%s", stderr.String())
		}
	case <-time.After(waitBudget):
		_ = watch.Process.Kill()
		t.Fatalf("dm watch did not exit after the session died, stderr:\n%s", stderr.String())
	}
	if !strings.Contains(stderr.String(), "gave up") {
		t.Fatalf("dm watch stderr = %q, want the reason it gave up", stderr.String())
	}

	// The stream is over, so the whole of it can be judged, not only the lines
	// the assertions needed: a stray diagnostic after the pane's output is the
	// same breach as one before it.
	for frame := range lines {
		if frame.err != nil {
			t.Fatalf("dm watch stream: %v", frame.err)
		}
	}
}
