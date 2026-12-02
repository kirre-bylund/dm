package planview

// The loop's tests. They run on a real pty, because raw mode, the size ioctl
// and the leave sequence are the terminal's, not a buffer's.

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"
)

// sink is a frame writer a test may read while the loop writes it.
type sink struct {
	mu sync.Mutex
	b  strings.Builder
}

func (s *sink) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *sink) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// waitFor blocks until the sink holds want, which is a frame the loop painted.
func (s *sink) waitFor(t *testing.T, want string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(s.String(), want) {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("%q never reached the terminal:\n%q", want, s.String())
}

// openPTY is a terminal at 80x24 for one test.
func openPTY(t *testing.T) (*os.File, *os.File) {
	t.Helper()
	ptmx, tty, err := pty.Open()
	if err != nil {
		t.Skipf("no pty: %v", err)
	}
	t.Cleanup(func() {
		_ = ptmx.Close()
		_ = tty.Close()
	})
	if err := pty.Setsize(ptmx, &pty.Winsize{Cols: 80, Rows: 24}); err != nil {
		t.Fatal(err)
	}
	return ptmx, tty
}

// planFixture is the plan view the loop draws: one plan file, no state.
func planFixture(t *testing.T) viewModel {
	t.Helper()
	p := writePlan(t, statusPlan)
	state := filepath.Join(t.TempDir(), "state.json")
	m := newViewModel(p, state, time.Hour)
	m = m.applyRefresh(loadSnapshot(p, state))
	return m
}

// TestLoopPaintsQuitsAndRestores drives the loop through a pty: it enters the
// alternate screen, paints a frame, repaints when the window changes, and
// restores the terminal when ctrl+c quits.
func TestLoopPaintsQuitsAndRestores(t *testing.T) {
	ptmx, tty := openPTY(t)
	m := planFixture(t)

	out := &sink{}
	done := make(chan int, 1)
	go func() { done <- runLive(context.Background(), tty, out, io.Discard, time.Hour, &planLive{m: m}) }()

	// The first frame: the alternate screen, the hidden cursor, the frame.
	out.waitFor(t, "space actions")
	first := out.String()
	for _, want := range []string{"\x1b[?1049h", "\x1b[?25l", "dungeon", "tree ·"} {
		if !strings.Contains(first, want) {
			t.Fatalf("the first frame is missing %q:\n%q", want, first)
		}
	}
	// The rule is the frame's width: 80 cells.
	if !strings.Contains(first, strings.Repeat("─", 80)) {
		t.Fatalf("the first frame is not 80 cells wide:\n%q", first)
	}

	// A resize is a SIGWINCH: the loop re-reads the size and repaints.
	if err := pty.Setsize(ptmx, &pty.Winsize{Cols: 100, Rows: 30}); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Kill(os.Getpid(), syscall.SIGWINCH); err != nil {
		t.Fatal(err)
	}
	out.waitFor(t, strings.Repeat("─", 100))

	// j moves the cursor, so the next frame paints different rows.
	before := out.String()
	if _, err := ptmx.Write([]byte("j")); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for out.String() == before && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if out.String() == before {
		t.Fatal("j painted nothing")
	}

	// ctrl+c quits, and the terminal is given back before the loop returns.
	if _, err := ptmx.Write([]byte{0x03}); err != nil {
		t.Fatal(err)
	}
	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("ctrl+c left %d, want 0", code)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("ctrl+c did not quit the loop")
	}
	if !strings.Contains(out.String(), "\x1b[?25h\x1b[?1049l\x1b[0m") {
		t.Fatalf("the loop left the terminal on the alternate screen:\n%q", out.String())
	}
}

// TestLoopStopsWhenTheContextIsCancelled: a cancelled context ends the loop and
// leaves the screen the same way a quit does.
func TestLoopStopsWhenTheContextIsCancelled(t *testing.T) {
	_, tty := openPTY(t)
	m := planFixture(t)

	out := &sink{}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan int, 1)
	go func() { done <- runLive(ctx, tty, out, io.Discard, time.Hour, &planLive{m: m}) }()

	out.waitFor(t, "space actions")
	cancel()
	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("cancel left %d, want 0", code)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("a cancelled context did not end the loop")
	}
	if !strings.Contains(out.String(), "\x1b[?1049l") {
		t.Fatal("the loop did not leave the alternate screen")
	}
}

// TestLoopTickRepaints: the ticker re-reads and paints on its own, with no key.
func TestLoopTickRepaints(t *testing.T) {
	_, tty := openPTY(t)
	m := planFixture(t)

	out := &sink{}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan int, 1)
	go func() {
		done <- runLive(ctx, tty, out, io.Discard, 20*time.Millisecond, &planLive{m: m})
	}()

	out.waitFor(t, "space actions")
	first := strings.Count(out.String(), "dungeon")
	time.Sleep(80 * time.Millisecond)
	cancel()
	<-done
	if got := strings.Count(out.String(), "dungeon"); got <= first {
		t.Fatalf("the tick painted no frame: %d frames, want more than %d", got, first)
	}
}

// TestLiveCommands: the two models' commands reach the loop in one vocabulary.
func TestLiveCommands(t *testing.T) {
	m := planFixture(t)

	cmds := (&planLive{m: m}).key(Key{Name: "ctrl+c"})
	if len(cmds) != 1 || !cmds[0].quit {
		t.Fatalf("ctrl+c asked for %+v, want one quit", cmds)
	}
	if cmds := (&planLive{m: m}).key(Key{Name: " "}); len(cmds) != 0 {
		t.Fatalf("the prefix key asked the loop for %+v, want nothing", cmds)
	}
	if cmds := (&planLive{m: m}).tick(); len(cmds) != 1 || cmds[0].read == nil {
		t.Fatalf("the plan's tick asked for %+v, want one read", cmds)
	}

	f := &fleetLive{m: newFleetViewModel(time.Second, "")}
	cmds = f.key(Key{Name: "ctrl+c"})
	if len(cmds) != 1 || !cmds[0].quit {
		t.Fatalf("the fleet's ctrl+c asked for %+v, want one quit", cmds)
	}
	if got := fleetCmds([]fleetCmd{{read: func() fleetEvent { return fleetEvent{} }}}); len(got) != 1 || got[0].read == nil {
		t.Fatalf("a fleet read became %+v", got)
	}
	if got := fleetCmds([]fleetCmd{{exec: &fleetProcess{args: []string{"true"}}}}); len(got) != 1 || got[0].exec == nil {
		t.Fatalf("a fleet process became %+v", got)
	}
}

// The loop's frame is the view's frame: what --once prints, painted.
func TestLoopFrameIsTheViewFrame(t *testing.T) {
	m := planFixture(t)
	m.width, m.height = 90, 20

	var out strings.Builder
	if err := WriteFrame(m, &out); err != nil {
		t.Fatal(err)
	}
	first, _, _ := strings.Cut(m.View(), "\n")
	if got := stripStyles(out.String()); !strings.Contains(got, strings.TrimRight(first, " ")) {
		t.Fatalf("the frame does not carry the view's first line:\n got %q", got)
	}
	if n := strings.Count(out.String(), "\x1b[1;1H"); n != 1 {
		t.Fatalf("the frame addresses its first row %d times, want 1", n)
	}
}

// A pty that reports no size is not a terminal size: the loop keeps the model's
// own geometry instead of drawing a frame one cell wide.
func TestLoopKeepsItsGeometryOnAZeroSizeTerminal(t *testing.T) {
	ptmx, tty, err := pty.Open()
	if err != nil {
		t.Skipf("no pty: %v", err)
	}
	defer ptmx.Close()
	defer tty.Close()
	if err := pty.Setsize(ptmx, &pty.Winsize{Cols: 0, Rows: 0}); err != nil {
		t.Fatal(err)
	}
	m := planFixture(t)

	out := &sink{}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan int, 1)
	go func() { done <- runLive(ctx, tty, out, io.Discard, time.Hour, &planLive{m: m}) }()

	out.waitFor(t, "space actions")
	if !strings.Contains(out.String(), strings.Repeat("─", 100)) {
		t.Fatalf("the frame did not keep the model's width:\n%q", out.String())
	}
	cancel()
	<-done
}
