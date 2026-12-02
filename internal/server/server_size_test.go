package server

import (
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"dm/internal/layout"
	"dm/internal/pane"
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

// TestSizePaneDaemonHelper is the child of startSizePane: it runs one pane
// daemon's process loop for the flags it was handed. It skips with no work, so
// the suite never runs it twice.
func TestSizePaneDaemonHelper(t *testing.T) {
	if os.Getenv("DM_SIZE_PANE_ARGS") == "" {
		t.Skip("helper: only the daemon's child process runs it")
	}
	var args []string
	if err := json.Unmarshal([]byte(os.Getenv("DM_SIZE_PANE_ARGS")), &args); err != nil {
		t.Fatalf("DM_SIZE_PANE_ARGS: %v", err)
	}
	if err := pane.Run(args); err != nil {
		t.Fatalf("run: %v", err)
	}
}

// startSizePane starts one real pane daemon in a child process on the pane's
// own socket and waits for it to listen, so ensurePane adopts this daemon
// instead of spawning one. A test cannot call pane.Run in its own process: the
// daemon exits its process when its shell ends.
func startSizePane(t *testing.T, st *session.State, id string) {
	t.Helper()
	raw, err := json.Marshal([]string{
		"--id", id, "--session", st.Name,
		"--cwd", st.SessionDir(), "--shell", "/bin/sh",
		"--cols", "80", "--rows", "24",
	})
	if err != nil {
		t.Fatal(err)
	}
	// The daemon reads its socket path from the environment, so it gets the
	// fixture's state root and no other DM_STATE.
	env := make([]string, 0, len(os.Environ())+1)
	for _, e := range os.Environ() {
		if strings.HasPrefix(e, "DM_STATE=") || strings.HasPrefix(e, "DM_SIZE_PANE_ARGS=") {
			continue
		}
		env = append(env, e)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestSizePaneDaemonHelper$")
	cmd.Env = append(env, "DM_STATE="+st.Dir(), "DM_SIZE_PANE_ARGS="+string(raw))
	var out strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		t.Fatalf("start the pane daemon: %v", err)
	}
	done := make(chan struct{}, 1)
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	t.Cleanup(func() {
		// The daemon's own handler closes the pty, which hangs the shell up.
		_ = cmd.Process.Signal(syscall.SIGTERM)
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			_ = cmd.Process.Kill()
			<-done
		}
		if t.Failed() {
			t.Logf("pane daemon output:\n%s", out.String())
		}
	})
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		c, err := net.DialTimeout("unix", st.PaneSock(id), 100*time.Millisecond)
		if err == nil {
			_ = c.Close()
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("the pane daemon never listened on %s:\n%s", st.PaneSock(id), out.String())
}

// newSizePaneFixture is one server with a single pane behind a real pane daemon
// and a real pty, so a size the verb sets reaches a pty the way it does live.
func newSizePaneFixture(t *testing.T, name string) *sizerFixture {
	t.Helper()
	st := session.NewStateAt(t.TempDir(), name)
	w := st.ActiveWindow()
	a := w.NewPaneID()
	w.Root = &layout.Node{Pane: a}
	w.Focus = a
	st.Panes[a] = &session.PaneState{Shell: "/bin/sh"}
	paneDefaults(st.Panes[a])
	if err := os.MkdirAll(st.SessionDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	f := &sizerFixture{s: railServer(st), a: a, demons: map[string]*sizerDaemon{}}
	f.s.reflowSettle = 10 * time.Millisecond
	startSizePane(t, st, a)
	if err := f.s.ensurePane(a); err != nil {
		t.Fatalf("ensurePane %s: %v", a, err)
	}
	t.Cleanup(func() {
		f.s.mu.Lock()
		for _, pc := range f.s.panes {
			_ = pc.c.Close()
		}
		f.s.mu.Unlock()
	})
	return f
}

// sizePaneRequest sends one request straight to the pane's daemon and returns
// the reply, or the screen frame when the request asked for one. A fresh dial
// keeps every read off the server's own pane connection.
func sizePaneRequest(t *testing.T, st *session.State, id string, m wire.Msg) wire.Msg {
	t.Helper()
	c, err := net.DialTimeout("unix", st.PaneSock(id), time.Second)
	if err != nil {
		t.Fatalf("dial pane %s: %v", id, err)
	}
	defer func() { _ = c.Close() }()
	m.Type = "req"
	if err := wire.WriteMsg(c, m); err != nil {
		t.Fatalf("send %+v to pane %s: %v", m, id, err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		got, err := wire.ReadMsg(c)
		if err != nil {
			t.Fatalf("read pane %s: %v", id, err)
		}
		if got.Type == "resp" || (m.Action == "screen" && got.Type == "screen") {
			return got
		}
	}
	t.Fatalf("pane %s never answered %+v", id, m)
	return wire.Msg{}
}

// paneGrid is the size of the grid the pane daemon actually holds, the copy a
// client paints.
func paneGrid(t *testing.T, st *session.State, id string) (int, int) {
	t.Helper()
	got := sizePaneRequest(t, st, id, wire.Msg{Action: "screen"})
	if got.VTSnap == nil {
		t.Fatalf("pane %s sent no screen", id)
	}
	return got.VTSnap.Cols, got.VTSnap.Rows
}

// waitPaneGrid waits until the pane daemon's grid is cols x rows and returns
// it. A screen read is a snapshot of the daemon's own state, not proof that it
// has taken the resize the server sent: the server writes the resize on the
// pane's conn and the daemon reads it on its own loop, so under load one read
// catches the grid the resize is about to leave. It polls the way waitSize
// does, and reports every grid it saw when the bound runs out.
func waitPaneGrid(t *testing.T, st *session.State, id string, cols, rows int) (int, int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	var seen []string
	last := ""
	for time.Now().Before(deadline) {
		c, r := paneGrid(t, st, id)
		got := strconv.Itoa(c) + "x" + strconv.Itoa(r)
		if got != last {
			seen = append(seen, got)
			last = got
		}
		if c == cols && r == rows {
			return c, r
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("pane %s is %s, want %dx%d; it held %s", id, last, cols, rows, strings.Join(seen, ", "))
	return 0, 0
}

// TestSizeClampsAtThePTYCap proves 66000x6 ends at maxWinCols rather than
// wrapping through the pty's uint16 winsize: the reply, the state, the pane's
// grid and a stty size read through the pty all carry a value the pty can hold.
// The pane takes the layout rectangle inside the clamped session, which is what
// the 133x43 case already asserts.
func TestSizeClampsAtThePTYCap(t *testing.T) {
	f := newSizePaneFixture(t, "sizeclamp")
	if maxWinCols != 65535 {
		t.Fatalf("maxWinCols is %d; the pty winsize caps at 65535", maxWinCols)
	}

	got := sizeOf(t, sizeRequest(t, f, wire.Msg{Action: "size", Cols: 66000, Rows: 6}))
	if got.Cols != maxWinCols || got.Rows != 6 {
		t.Fatalf("dm size 66000x6 answered %dx%d, want %dx6", got.Cols, got.Rows, maxWinCols)
	}
	st2, err := session.LoadStateAt(f.s.st.Dir(), f.s.st.Name)
	if err != nil {
		t.Fatalf("reload state: %v", err)
	}
	if st2.Cols != maxWinCols || st2.Rows != 6 {
		t.Fatalf("state.json carries %dx%d, want %dx6", st2.Cols, st2.Rows, maxWinCols)
	}

	// The pane's grid is the layout rectangle inside the session, so it sits at
	// or below the cap: the pty's winsize can hold it whole.
	rect := rectOf(t, f.s, f.a)
	cols, rows := waitPaneGrid(t, f.s.st, f.a, rect.W, rect.H)
	if cols > maxWinCols || rows > maxWinRows {
		t.Fatalf("the pane grid is %dx%d, past the %dx%d cap", cols, rows, maxWinCols, maxWinRows)
	}

	// The pty's own answer: a stty size read in the pane names the grid the
	// daemon holds, not a value wrapped through zero.
	c, err := net.DialTimeout("unix", f.s.st.PaneSock(f.a), time.Second)
	if err != nil {
		t.Fatalf("dial pane %s: %v", f.a, err)
	}
	defer func() { _ = c.Close() }()
	if err := wire.WriteMsg(c, wire.Msg{Action: "write", Msg: "stty size", Enter: true}); err != nil {
		t.Fatalf("write stty size: %v", err)
	}
	deadline := time.Now().Add(15 * time.Second)
	var lines []string
	for time.Now().Before(deadline) {
		lines = sizePaneRequest(t, f.s.st, f.a, wire.Msg{Action: "read"}).Lines
		for _, line := range lines {
			if pty := ptySizeLine(line); pty != nil {
				if pty[0] != rows || pty[1] != cols {
					t.Fatalf("stty size answered %dx%d, want the grid's %dx%d", pty[0], pty[1], rows, cols)
				}
				return
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("no stty size answer reached the pane's screen; last read: %q", lines)
}

// ptySizeLine reads the rows and cols out of the "ROWS COLS" pair stty size
// prints, or nil for any other line. In a pane a few rows tall the prompt can
// stand on either side of the answer and share its row, so the pair is found
// anywhere in the line and each token only has to start with its number.
func ptySizeLine(line string) []int {
	fields := strings.Fields(line)
	for i := 0; i+1 < len(fields); i++ {
		rows, ok := ptySizeCount(fields[i])
		if !ok {
			continue
		}
		cols, ok := ptySizeCount(fields[i+1])
		if !ok {
			continue
		}
		return []int{rows, cols}
	}
	return nil
}

// ptySizeCount reads the leading digits of one token, or reports false when the
// token starts with anything else. A prompt the shell redrew before the answer
// is what that false is for, in a line like "$ 2 65499".
func ptySizeCount(field string) (int, bool) {
	digits := 0
	for digits < len(field) && field[digits] >= '0' && field[digits] <= '9' {
		digits++
	}
	if digits == 0 {
		return 0, false
	}
	n, err := strconv.Atoi(field[:digits])
	if err != nil {
		return 0, false
	}
	return n, true
}

// TestSizeLineReadsTheAnswerBehindThePrompt pins the CI shape that timed out:
// a pane two rows tall redraws the prompt before stty's answer, so the pair
// arrives as "$ 2 65499" rather than at the start of the row.
func TestSizeLineReadsTheAnswerBehindThePrompt(t *testing.T) {
	cases := []struct {
		line string
		want []int
	}{
		{"2 65499", []int{2, 65499}},
		{"$ 2 65499", []int{2, 65499}},
		{"2 65499$ ", []int{2, 65499}},
		{"$ 2 65499 $", []int{2, 65499}},
		{"$ stty size", nil},
		{"$", nil},
		{"2", nil},
		{"2 four", nil},
		{"", nil},
	}
	for _, c := range cases {
		got := ptySizeLine(c.line)
		if len(got) != len(c.want) || (len(got) == 2 && (got[0] != c.want[0] || got[1] != c.want[1])) {
			t.Errorf("ptySizeLine(%q) = %v, want %v", c.line, got, c.want)
		}
	}
}
