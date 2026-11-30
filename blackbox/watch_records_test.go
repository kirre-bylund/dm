package blackbox

// The record lane through the binary, which is the default dm watch prints. The
// frame lane is in watch_test.go; this file is the shape an operator gets with no
// flag: one flat record per line, every one naming its pane.

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// watchRecord is one record line dm watch prints by default.
type watchRecord struct {
	V    int             `json:"v"`
	T    string          `json:"t"`
	Pane string          `json:"pane"`
	Seq  uint64          `json:"seq"`
	ID   uint64          `json:"id"`
	Of   uint64          `json:"of"`
	W    string          `json:"w"`
	S    json.RawMessage `json:"s"`
	Snap json.RawMessage `json:"snap"`
	raw  string
}

// text is the record's span text joined. A marker can straddle two spans, because
// a style change splits a row, so a test reads the text and never the JSON.
func (rec watchRecord) text() string {
	var spans [][2]json.RawMessage
	if err := json.Unmarshal(rec.S, &spans); err != nil {
		return ""
	}
	var b strings.Builder
	for _, span := range spans {
		var text string
		if err := json.Unmarshal(span[1], &text); err == nil {
			b.WriteString(text)
		}
	}
	return b.String()
}

// parseWatchRecord decodes one record line. The contract is one flat object per
// line: a version, a type, and for a pane's record the pane. A line with a frame's
// `type` key, or with a type the record vocabulary does not name, is a breach, and
// so is a pane record with no pane: seq and the style table are per pane.
func parseWatchRecord(raw []byte) (watchRecord, error) {
	var rec watchRecord
	if err := json.Unmarshal(raw, &rec); err != nil {
		return rec, fmt.Errorf("dm watch wrote a record line that is not JSON %q: %w", raw, err)
	}
	rec.raw = string(raw)
	if rec.V != 1 {
		return rec, fmt.Errorf("dm watch wrote a record line of version %d, want 1: %q", rec.V, raw)
	}
	var probe map[string]json.RawMessage
	if err := json.Unmarshal(raw, &probe); err != nil {
		return rec, fmt.Errorf("dm watch wrote a record line that is not JSON %q: %w", raw, err)
	}
	if _, isFrame := probe["type"]; isFrame {
		return rec, fmt.Errorf("dm watch wrote a frame line by default, want records: %q", raw)
	}
	switch rec.T {
	case "snapshot", "styles", "lines", "line", "update", "cursor", "mode", "screen", "drop", "exit":
	default:
		return rec, fmt.Errorf("dm watch wrote a record line of type %q, want a record: %q", rec.T, raw)
	}
	switch rec.T {
	case "snapshot", "drop":
	default:
		if rec.Pane == "" {
			return rec, fmt.Errorf("dm watch wrote a %q record with no pane: %q", rec.T, raw)
		}
	}
	return rec, nil
}

// recordStream is one dm watch process on the default lane and the lines it
// prints.
type recordStream struct {
	t      *testing.T
	cmd    *exec.Cmd
	stderr *bytes.Buffer
	lines  chan watchRecord
	bad    chan error
}

// startWatchRecords runs dm watch with no flag, so the default lane is under test.
func startWatchRecords(t *testing.T, h *harness, session string) *recordStream {
	t.Helper()
	r := &recordStream{
		t:      t,
		cmd:    exec.Command(h.bin, "watch", "-s", session),
		stderr: &bytes.Buffer{},
		lines:  make(chan watchRecord, 256),
		bad:    make(chan error, 1),
	}
	r.cmd.Env = h.env
	stdout, err := r.cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("watch stdout: %v", err)
	}
	r.cmd.Stderr = r.stderr
	if err := r.cmd.Start(); err != nil {
		t.Fatalf("start dm watch: %v", err)
	}
	go func() {
		defer close(r.lines)
		sc := bufio.NewScanner(stdout)
		sc.Buffer(make([]byte, 0, 64<<10), 4<<20)
		for sc.Scan() {
			rec, err := parseWatchRecord(sc.Bytes())
			if err != nil {
				r.bad <- err
				return
			}
			r.lines <- rec
		}
	}()
	return r
}

// nextRecord reads records until keep holds, and fails on a stream that ended or
// went quiet first.
func (r *recordStream) nextRecord(what string, keep func(watchRecord) bool) watchRecord {
	r.t.Helper()
	deadline := time.After(waitBudget)
	for {
		select {
		case rec, ok := <-r.lines:
			if !ok {
				r.t.Fatalf("dm watch ended before %s, stderr:\n%s", what, r.stderr.String())
			}
			if keep(rec) {
				return rec
			}
		case err := <-r.bad:
			r.t.Fatalf("dm watch stream: %v", err)
		case <-deadline:
			r.t.Fatalf("dm watch printed no %s within %s, stderr:\n%s", what, waitBudget, r.stderr.String())
		}
	}
}

// stop ends the watch process.
func (r *recordStream) stop() {
	r.t.Helper()
	_ = r.cmd.Process.Kill()
	_ = r.cmd.Wait()
}

// plainShell puts the harness on /bin/sh, so the pane behaves the same on every
// host. A prompt that repaints its rows with cursor moves is a poor witness for a
// line record: the row the command printed can be overwritten inside one read
// chunk, before any record could name it.
func plainShell(h *harness) {
	h.env = append(h.env, "SHELL=/bin/sh")
}

// TestWatchPrintsRecords proves the default output is the record lane through the
// binary: every line is one flat record with a version and a type, no line is a
// frame, and a pane's line names its pane.
func TestWatchPrintsRecords(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	plainShell(h)
	const s = "watchrec"
	h.run("new", "-s", s)
	panes := h.panes(s)
	if len(panes) != 1 {
		t.Fatalf("a new session has %d panes, want 1", len(panes))
	}

	w := startWatchRecords(t, h, s)
	t.Cleanup(w.stop)

	// The subscription burst, then a typed line.
	w.nextRecord("the subscription's lines record", func(rec watchRecord) bool {
		return rec.T == "lines"
	})
	h.run("write-to", panes[0], "-s", s, "--msg", `echo REC""MARK`, "--enter")
	const marker = "RECMARK"
	line := w.nextRecord("a line record carrying the typed text", func(rec watchRecord) bool {
		return rec.T == "line" && strings.Contains(rec.text(), marker)
	})
	if line.Pane != panes[0] {
		t.Fatalf("the line names pane %q, want %q", line.Pane, panes[0])
	}
}

// TestWatchKeepsTwoPanesApart proves one printed stream can be split by pane: two
// panes write two markers, and each record names the pane it came from. The seq
// counter and the style table are per pane, so a consumer has nothing else to go
// on.
func TestWatchKeepsTwoPanesApart(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	plainShell(h)
	const s = "watchtwo"
	h.run("new", "-s", s)
	panes := h.panes(s)
	if len(panes) != 1 {
		t.Fatalf("a new session has %d panes, want 1", len(panes))
	}
	second := h.split(s, panes[0], "right")
	first := panes[0]

	w := startWatchRecords(t, h, s)
	t.Cleanup(w.stop)
	w.nextRecord("a record from each pane", func(rec watchRecord) bool {
		return rec.T == "lines"
	})

	const one, two = "MARKER-PANE-ONE", "MARKER-PANE-TWO"
	h.run("write-to", first, "-s", s, "--msg", `echo MARKER-PANE-""ONE`, "--enter")
	h.run("write-to", second, "-s", s, "--msg", `echo MARKER-PANE-""TWO`, "--enter")

	seenOne := w.nextRecord("the first pane's marker", func(rec watchRecord) bool {
		return rec.T == "line" && strings.Contains(rec.text(), one)
	})
	seenTwo := w.nextRecord("the second pane's marker", func(rec watchRecord) bool {
		return rec.T == "line" && strings.Contains(rec.text(), two)
	})
	if seenOne.Pane != first {
		t.Errorf("the first marker names pane %q, want %q", seenOne.Pane, first)
	}
	if seenTwo.Pane != second {
		t.Errorf("the second marker names pane %q, want %q", seenTwo.Pane, second)
	}
	if seenOne.Pane == seenTwo.Pane {
		t.Errorf("both markers name pane %q: the stream cannot be split by pane", seenOne.Pane)
	}
}
