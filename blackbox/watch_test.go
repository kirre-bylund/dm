package blackbox

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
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

	lines := make(chan watchLine, 64)
	go func() {
		sc := bufio.NewScanner(stdout)
		// A screen line carries a whole vt snapshot, so one line can be wide.
		sc.Buffer(make([]byte, 0, 64<<10), 4<<20)
		for sc.Scan() {
			var line watchLine
			if err := json.Unmarshal(sc.Bytes(), &line); err != nil {
				continue
			}
			lines <- line
		}
		close(lines)
	}()

	// The attach burst is the snapshot, then one screen per pane. Every pane
	// the session lists must be named, in whatever order the server sends them.
	deadline := time.After(waitBudget)
	want := map[string]bool{}
	for _, id := range panes {
		want[id] = true
	}
	for len(want) > 0 {
		select {
		case line, ok := <-lines:
			if !ok {
				t.Fatalf("dm watch exited before its snapshot named every pane, stderr:\n%s", stderr.String())
			}
			if line.Type != "snapshot" || line.Snapshot == nil {
				continue
			}
			raw, _ := line.Snapshot["panes"].([]any)
			for _, p := range raw {
				m, _ := p.(map[string]any)
				id, _ := m["id"].(string)
				delete(want, id)
			}
		case <-deadline:
			t.Fatalf("dm watch printed no snapshot naming every pane within %s, stderr:\n%s", waitBudget, stderr.String())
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
		select {
		case line, ok := <-lines:
			if !ok {
				t.Fatalf("dm watch exited before the pane's output, got %q, stderr:\n%s", out.String(), stderr.String())
			}
			if line.Type != "bytes" {
				continue
			}
			b, err := base64.StdEncoding.DecodeString(line.Data)
			if err != nil {
				t.Fatalf("bytes line carries bad base64 %q: %v", line.Data, err)
			}
			out.Write(b)
		case <-deadline:
			t.Fatalf("dm watch printed no bytes frame with %q within %s, got %q, stderr:\n%s",
				marker, waitBudget, out.String(), stderr.String())
		}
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
}
