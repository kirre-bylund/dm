package devview

// The dev fleet's front door: one frame, or the loop. A run of `dm dev fleet`
// on a terminal opens the runtime's loop, and the model above it implements the
// runtime's Live interface.

import (
	"context"
	"fmt"
	"io"
	"os"

	"dm/internal/tui"
)

// RunDevFleet draws the dev registry, once or live. A pipe and --once want the
// finished frame, so they take the synchronous path: the rows, the preview and
// one plain-text frame, the way `dm plan fleet --once` prints one.
func RunDevFleet(ctx context.Context, o DevFleetOptions) int {
	m := newDevFleetModel(o.Root, o.Session)
	m.out = o.Out
	if o.Width > 0 {
		m.width = o.Width
	}
	if o.Height > 0 {
		m.height = o.Height
	}
	if !o.Once && tui.IsTerminal(o.Out) {
		return tui.Run(ctx, os.Stdin, o.Out, o.ErrOut, o.Interval, &devFleetLive{m: m})
	}
	m.load()
	if m.loadErr != "" {
		// A registry the platform cannot read is not a frame: the rows would be
		// an empty table claiming no run is registered.
		fmt.Fprintf(o.ErrOut, "dev fleet: %s\n", m.loadErr)
		return 1
	}
	// The one-shot frame is plain text: it has no terminal to paint, and the
	// escapes would land in a pipe.
	fmt.Fprint(o.Out, tui.StripStyles(m.View()))
	return 0
}

// devFleetLive is the dev fleet as the loop sees it.
type devFleetLive struct{ m devFleetModel }

func (d *devFleetLive) Resize(cols, rows int) { d.m.width, d.m.height = cols, rows }

func (d *devFleetLive) Key(k tui.Key) []tui.Cmd { return d.m.key(k) }

func (d *devFleetLive) Start() []tui.Cmd { return d.m.start() }

func (d *devFleetLive) Tick() []tui.Cmd { return d.m.tick() }

// Apply takes one answer the loop feeds back. The loop's answer to a program is
// a tui.Notice; the dev fleet has its own notice, so the model keeps one
// vocabulary of messages.
func (d *devFleetLive) Apply(msg any) {
	if n, ok := msg.(tui.Notice); ok {
		msg = devFleetNotice{text: n.Text, err: n.Err}
	}
	d.m.apply(msg)
}

func (d *devFleetLive) Paint(w io.Writer) error {
	s := tui.NewScreen(max(1, d.m.width), max(1, d.m.height))
	d.m.fill(s)
	return s.Paint(w)
}
