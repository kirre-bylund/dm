package planview

// The frames a command runs, with the flags already parsed by the router. The
// flags, the usage text and the encounter refusal stay in internal/dungeon;
// this is the model and the loop.
//
// The loop is the runtime's: stdin in raw mode, a decoded key stream, a full
// frame per change, the refresh ticker and SIGWINCH. A model never touches the
// terminal; it takes keys and answers and paints rows.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"time"

	"dm/internal/plan"
)

// ViewOptions is one `dungeon view`: what the operator asked for, already
// parsed.
type ViewOptions struct {
	PlanPath    string
	StatePath   string
	Interval    time.Duration
	Backend     string
	Mode        string
	Detail      string
	Once        bool
	HideSettled bool
	Width       int
	Height      int
	// Choosing is every encounter under .dungeon when the operator named none:
	// the view opens a picker instead of guessing.
	Choosing []plan.Encounter
	// Session is the fleet and the focus, handed in by the router.
	Session Session
	Out     io.Writer
	ErrOut  io.Writer
}

// Run draws the plan view, once or live.
func Run(ctx context.Context, o ViewOptions) int {
	if len(o.Choosing) > 1 {
		pick := newViewModel(o.PlanPath, o.StatePath, o.Interval)
		pick.session = o.Session
		pick.backend = o.Backend
		pick.mode, pick.hideSettled = o.Mode, o.HideSettled
		pick.width, pick.height = o.Width, o.Height
		pick.choosing = o.Choosing
		if o.Once || !IsTerminal(o.Out) {
			fmt.Fprint(o.Out, pick.View())
			return 0
		}
		return runLive(ctx, os.Stdin, o.Out, o.ErrOut, o.Interval, &planLive{m: pick})
	}

	m := newViewModel(o.PlanPath, o.StatePath, o.Interval)
	m.backend = o.Backend
	m.session = o.Session
	m.mode, m.hideSettled = o.Mode, o.HideSettled
	m.width, m.height = o.Width, o.Height
	m = m.applyRefresh(loadSnapshotFor(o.Session, o.PlanPath, o.StatePath, o.Backend))
	if o.Detail != "" {
		for i, id := range m.order {
			if id != o.Detail {
				continue
			}
			m.cursor, m.artIdx, m.cardID = i, 0, ""
			if l := m.snapLoop(id); l != nil {
				m.overlay, m.roundIdx = "loop", m.currentRoundIndex(*l)
			} else {
				m.overlay = "detail"
			}
		}
		if m.overlay == "" {
			fmt.Fprintf(o.ErrOut, "dungeon: unit %q is not visible\n", o.Detail)
			return 2
		}
	}
	if m.err != nil {
		fmt.Fprintf(o.ErrOut, "dungeon: %v\n", m.err)
		return 1
	}

	if o.Once || !IsTerminal(o.Out) {
		fmt.Fprint(o.Out, m.View())
		return 0
	}
	return runLive(ctx, os.Stdin, o.Out, o.ErrOut, o.Interval, &planLive{m: m})
}

// FleetOptionsVM is one `dungeon fleet`, with the flags already parsed.
type FleetOptionsVM struct {
	Interval time.Duration
	Backend  string
	Once     bool
	AsJSON   bool
	Width    int
	Height   int
	// Roots is every repo the aggregate spans, read once per refresh so a repo
	// that starts a plan after the view opens appears without a restart. Nil is
	// the model's default: the working directory's nearest .dungeon.
	Roots func() []string
	// RunningOnly drops every encounter with no unit in play.
	RunningOnly bool
	// Session is the fleet and the focus, handed in by the router.
	Session Session
	Out     io.Writer
	ErrOut  io.Writer
}

// RunFleet draws every encounter in one pane.
func RunFleet(ctx context.Context, o FleetOptionsVM) int {
	m := newFleetViewModel(fleetViewSpec{
		Interval: o.Interval,
		Backend:  o.Backend,
		Roots:    o.Roots,
		Running:  o.RunningOnly,
	})
	m.session = o.Session
	m.width, m.height = o.Width, o.Height
	if !o.Once && !o.AsJSON && IsTerminal(o.Out) {
		// A live view paints the frame it can build with no I/O and asks the
		// loop for the scan: the worktree list costs the second frame, not the
		// first. A pipe, --json and --once want the finished answer, so they
		// take the synchronous path below.
		return runLive(ctx, os.Stdin, o.Out, o.ErrOut, o.Interval, &fleetLive{m: m})
	}
	model := plan.BuildFleetModel(ctx, plan.FleetOptions{
		Roots:       callRoots(m.roots),
		RunningOnly: m.running,
		Cache:       m.cache,
	})
	if o.AsJSON {
		enc := json.NewEncoder(o.Out)
		enc.SetIndent("", "  ")
		if err := enc.Encode(model); err != nil {
			fmt.Fprintf(o.ErrOut, "dungeon: %v\n", err)
			return 2
		}
		return 0
	}
	m.model = model
	m.modelAt = time.Now()
	keep := fleetFirstKey(model, m.expanded)
	m.rebuildOrder(keep)
	m.preview, m.previewFor, m.previewHeader, m.previewErr = fleetPreview(ctx, o.Session, o.Backend, model, keep)
	// A frame with no terminal is text: the one-shot frame has always been
	// plain, so the painted runs are read back as text.
	fmt.Fprint(o.Out, stripStyles(m.View()))
	return 0
}

// Frame renders one frame of the plan view at the given size: the table the
// `view --once` verb prints, for a caller that wants the rows without running a
// loop.
func Frame(planPath, statePath string, width, height int) string {
	m := newViewModel(planPath, statePath, time.Second)
	m.width, m.height = width, height
	m = m.applyRefresh(loadSnapshot(planPath, statePath))
	return m.View()
}

// live is the model the loop drives: it takes a size, a key and an answer,
// asks for work on a tick, and paints one frame. Every view in this package is
// one of these, so the loop knows neither of them by name.
type live interface {
	resize(cols, rows int)
	key(k Key) []loopCmd
	// start is the work the view wants before its first frame. A view that can
	// draw without I/O asks for its load here, so the scan costs a later frame
	// and never the first. A view opened with its answer already read asks for
	// nothing.
	start() []loopCmd
	tick() []loopCmd
	apply(msg any)
	paint(w io.Writer) error
}

// loopCmd is one thing a key or a tick asks the loop for, besides the repaint.
// Exactly one field is set; the zero value is nothing to do. A read runs off
// the key path and its answer comes back through apply; a process runs with
// the terminal in its hands; quit ends the loop.
type loopCmd struct {
	read func() any
	exec *fleetProcess
	quit bool
}

// planLive is the plan view as the loop sees it.
type planLive struct{ m viewModel }

func (p *planLive) resize(cols, rows int) { p.m = p.m.resize(cols, rows) }

func (p *planLive) key(k Key) []loopCmd {
	next, action := p.m.key(k)
	p.m = next
	switch action {
	case keyQuit:
		return []loopCmd{{quit: true}}
	case keyReload:
		return []loopCmd{{read: func() any { return next.reload() }}}
	case keyFocus:
		return []loopCmd{{read: func() any { return next.focus() }}}
	}
	return nil
}

// start asks for nothing: the plan view is opened with its snapshot already
// read, so its first frame is already the answer.
func (p *planLive) start() []loopCmd { return nil }

func (p *planLive) tick() []loopCmd {
	run := p.m
	return []loopCmd{{read: func() any { return run.reload() }}}
}

func (p *planLive) apply(msg any) {
	switch msg := msg.(type) {
	case refreshedMsg:
		p.m = p.m.applyRefresh(msg)
	case focusMsg:
		p.m = p.m.applyFocus(msg)
	}
}

func (p *planLive) paint(w io.Writer) error { return WriteFrame(p.m, w) }

// fleetLive is the fleet view as the loop sees it.
type fleetLive struct{ m fleetViewModel }

func (f *fleetLive) resize(cols, rows int) {
	f.m.width, f.m.height = cols, rows
	f.m.sizePlan()
}

func (f *fleetLive) key(k Key) []loopCmd { return fleetCmds(f.m.key(k)) }

// start asks for the scan and marks the view loading, so the loop paints the
// empty fleet at once and the answer lands as the next frame.
func (f *fleetLive) start() []loopCmd {
	f.m.loading = true
	return fleetCmds([]fleetCmd{f.m.refresh()})
}

func (f *fleetLive) tick() []loopCmd {
	next, cmds := f.m.onTick()
	f.m = next
	return fleetCmds(cmds)
}

func (f *fleetLive) apply(msg any) {
	next, _ := f.m.update(msg)
	f.m = next
}

func (f *fleetLive) paint(w io.Writer) error {
	s := NewScreen(max(1, f.m.width), max(1, f.m.height))
	f.m.fill(s)
	return s.Paint(w)
}

// fleetCmds turns the fleet's commands into the loop's.
func fleetCmds(cmds []fleetCmd) []loopCmd {
	out := make([]loopCmd, 0, len(cmds))
	for _, c := range cmds {
		switch {
		case c.quit:
			out = append(out, loopCmd{quit: true})
		case c.exec != nil:
			out = append(out, loopCmd{exec: c.exec})
		case c.read != nil:
			read := c.read
			out = append(out, loopCmd{read: func() any { return read() }})
		}
	}
	return out
}

// liveRun is the state one live loop carries between frames: the terminal it
// holds, the view it drives, and the first key or tick that asked to quit.
type liveRun struct {
	ctx     context.Context
	in      *os.File
	out     io.Writer
	errOut  io.Writer
	view    live
	answers chan any
	term    *Terminal
	quit    bool
	failed  error
}

// runLive draws one view on the terminal until it quits. The terminal is
// restored on every path out, including the ones the operator did not choose.
func runLive(ctx context.Context, in *os.File, out, errOut io.Writer, interval time.Duration, view live) int {
	if interval <= 0 {
		interval = time.Second
	}
	term, err := OpenTerminal(in)
	if err != nil {
		fmt.Fprintf(errOut, "dungeon: %v\n", err)
		return 2
	}
	r := &liveRun{
		ctx: ctx, in: in, out: out, errOut: errOut,
		view: view, answers: make(chan any, 16), term: term,
	}
	// Close the terminal the loop is holding when it leaves, which is not always
	// the one it opened: a program that took the terminal gives it back.
	defer func() { _ = r.term.Close() }()

	if cols, rows := r.term.Size(); cols > 0 && rows > 0 {
		view.resize(cols, rows)
	}
	if err := Enter(out); err != nil {
		fmt.Fprintf(errOut, "dungeon: %v\n", err)
		return 2
	}
	defer func() { _ = Leave(out) }()

	keys := make(chan []byte, 64)
	go readKeys(in, keys)
	// SIGWINCH re-reads the size; a stop signal ends the loop with the terminal
	// restored, which an unhandled signal would not.
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM, syscall.SIGINT)
	defer signal.Stop(stop)

	// The view's own start work, then the first frame: a slow read is one frame
	// behind the operator instead of one frame in front of them.
	r.exec(view.start())
	if r.quit {
		return liveExit(r.failed, errOut)
	}
	if !r.paint() {
		return 0
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	return r.loop(keys, stop, ticker)
}

// paint draws one frame. A frame that cannot be written means the terminal is
// gone: there is nothing left to draw on, so the loop ends.
func (r *liveRun) paint() bool { return r.view.paint(r.out) == nil }

// loop reads keys, answers and ticks until the view quits or the terminal goes.
func (r *liveRun) loop(keys <-chan []byte, stop <-chan os.Signal, ticker *time.Ticker) int {
	var pending []byte
	for {
		select {
		case <-r.ctx.Done():
			return 0

		case <-stop:
			return 0

		case chunk, ok := <-keys:
			if !ok {
				return 0
			}
			pending = append(pending, chunk...)
			var decoded []Key
			decoded, pending = DecodeAll(pending)
			for _, k := range decoded {
				r.exec(r.view.key(k))
				if r.quit {
					return liveExit(r.failed, r.errOut)
				}
			}
			if !r.paint() {
				return 0
			}

		case msg := <-r.answers:
			r.view.apply(msg)
			if !r.paint() {
				return 0
			}

		case <-ticker.C:
			r.exec(r.view.tick())
			if r.quit {
				return liveExit(r.failed, r.errOut)
			}
			if !r.paint() {
				return 0
			}

		case <-r.term.Resized():
			r.resize()
			if !r.paint() {
				return 0
			}
		}
	}
}

// resize fits the view to the terminal. A pty that reports no size is not a
// terminal size: the model keeps the geometry it was built with rather than
// drawing a frame one cell wide.
func (r *liveRun) resize() {
	if cols, rows := r.term.Size(); cols > 0 && rows > 0 {
		r.view.resize(cols, rows)
	}
}

// exec does the work one key or tick asked for. quit ends the loop; a failure
// to take the terminal back after a program is fatal to it.
func (r *liveRun) exec(cmds []loopCmd) {
	for _, cmd := range cmds {
		switch {
		case cmd.quit:
			r.quit = true
		case cmd.read != nil:
			read := cmd.read
			go func() { r.answers <- read() }()
		case cmd.exec != nil:
			// The program needs the terminal: give it back, run it, and take
			// the screen again. Its notice is the next thing the model sees, so
			// a failure is reported where the keys are.
			_ = Leave(r.out)
			_ = r.term.Close()
			msg := runProcess(cmd.exec, r.in, r.out, r.errOut)
			term, err := OpenTerminal(r.in)
			if err == nil {
				// The loop holds the terminal the program just gave back, so
				// the close on the way out restores that one.
				r.term = term
				err = Enter(r.out)
			}
			if err != nil {
				r.failed = err
				r.quit = true
				return
			}
			r.resize()
			r.view.apply(msg)
		}
		if r.quit {
			return
		}
	}
}

// liveExit is the loop's answer once it stopped for a reason it did not choose.
func liveExit(failed error, errOut io.Writer) int {
	if failed == nil {
		return 0
	}
	fmt.Fprintf(errOut, "dungeon: %v\n", failed)
	return 2
}

// readKeys pumps stdin into keys. A read that fails closes the channel: a
// closed stdin ends the view, as it ended the program this loop replaced.
func readKeys(in *os.File, keys chan<- []byte) {
	buf := make([]byte, 4096)
	for {
		n, err := in.Read(buf)
		if n > 0 {
			keys <- append([]byte(nil), buf[:n]...)
		}
		if err != nil {
			close(keys)
			return
		}
	}
}

// runProcess runs one program with the terminal in its hands: cooked, on the
// main screen, drawing whatever it likes. The answer is the notice the view
// shows when it comes back.
func runProcess(p *fleetProcess, in *os.File, out, errOut io.Writer) any {
	cmd := exec.Command(p.args[0], p.args[1:]...)
	cmd.Dir = p.dir
	cmd.Stdin, cmd.Stdout, cmd.Stderr = in, out, errOut
	if err := cmd.Run(); err != nil {
		return fleetNoticeMsg{text: p.errorLabel, err: err}
	}
	return fleetNoticeMsg{text: p.doneText}
}
