package planview

// The terminal bring-up the plan view's loop runs on: stdin in raw mode, the
// window size, and a channel that ticks when the window changes. It follows
// dm's client, which makes stdin raw once before the first frame and restores
// it on every path out (internal/client/client_model.go), because a process
// that leaves a tty raw leaves the operator with a shell that echoes nothing.
//
// The four calls are seams. A test replaces them to prove that a failed
// bring-up still restores the terminal, which no test can prove on a real tty.

import (
	"os"
	"os/signal"
	"syscall"

	"golang.org/x/term"
)

var (
	ttyMakeRaw = term.MakeRaw
	ttyRestore = term.Restore
	ttySize    = term.GetSize
	ttyNotify  = signal.Notify
	ttyStop    = signal.Stop
)

// Terminal is stdin in raw mode, its size, and the window channel.
type Terminal struct {
	fd    int
	state *term.State
	cols  int
	rows  int
	winch chan os.Signal
	// closed makes Close idempotent: the loop defers it and a signal path may
	// call it first, and restoring a restored state is not harmless.
	closed bool
}

// OpenTerminal puts in into raw mode and takes its size. On any error the
// terminal is restored before the error returns, so a caller that gives up
// leaves a usable shell behind; a caller that gets a Terminal must Close it.
func OpenTerminal(in *os.File) (*Terminal, error) {
	fd := int(in.Fd())
	state, err := ttyMakeRaw(fd)
	if err != nil {
		return nil, err
	}
	cols, rows, err := ttySize(fd)
	if err != nil {
		// The terminal is already raw: a size probe that fails must not be the
		// reason the operator's shell stays broken.
		_ = ttyRestore(fd, state)
		return nil, err
	}
	t := &Terminal{
		fd:    fd,
		state: state,
		cols:  cols,
		rows:  rows,
		winch: make(chan os.Signal, 1),
	}
	ttyNotify(t.winch, syscall.SIGWINCH)
	return t, nil
}

// Close restores stdin and stops the window channel. It is safe to call twice,
// and safe on a Terminal that was never opened.
func (t *Terminal) Close() error {
	if t == nil || t.closed {
		return nil
	}
	t.closed = true
	ttyStop(t.winch)
	return ttyRestore(t.fd, t.state)
}

// Size reports the window size, re-reading it from the terminal. A SIGWINCH
// means the window has already changed size, so the loop calls this on the tick
// and not on the signal: a read that fails keeps the last size the terminal
// gave, which is better than drawing a zero-sized frame.
func (t *Terminal) Size() (cols, rows int) {
	if t == nil {
		return 0, 0
	}
	cols, rows, err := ttySize(t.fd)
	if err != nil {
		return t.cols, t.rows
	}
	t.cols, t.rows = cols, rows
	return cols, rows
}

// Resized is the channel that ticks on SIGWINCH. It is buffered by one, so a
// resize storm collapses into the next tick instead of queueing.
func (t *Terminal) Resized() <-chan os.Signal {
	if t == nil {
		return nil
	}
	return t.winch
}
