package planview

// The dev fleet's front door: one frame, or the loop. A run of `dm dev fleet`
// on a terminal opens the runtime's loop, and the model above it is the one
// live interface every view implements.

import (
	"context"
	"fmt"
	"io"
	"os"
)

// RunDevFleet draws the dev registry, once or live. A pipe and --once want the
// finished frame, so they take the synchronous path: the rows, the preview and
// one plain-text frame, the way `dm plan fleet --once` prints one.
func RunDevFleet(ctx context.Context, o DevFleetOptions) int {
	m := newDevFleetModel(o.Root, o.Session)
	if o.Width > 0 {
		m.width = o.Width
	}
	if o.Height > 0 {
		m.height = o.Height
	}
	if !o.Once && IsTerminal(o.Out) {
		return runLive(ctx, os.Stdin, o.Out, o.ErrOut, o.Interval, &devFleetLive{m: m})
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
	fmt.Fprint(o.Out, stripStyles(m.View()))
	return 0
}

// devFleetLive is the dev fleet as the loop sees it.
type devFleetLive struct{ m devFleetModel }

func (d *devFleetLive) resize(cols, rows int) { d.m.width, d.m.height = cols, rows }

func (d *devFleetLive) key(k Key) []loopCmd { return d.m.key(k) }

func (d *devFleetLive) start() []loopCmd { return d.m.start() }

func (d *devFleetLive) tick() []loopCmd { return d.m.tick() }

func (d *devFleetLive) apply(msg any) { d.m.apply(msg) }

func (d *devFleetLive) paint(w io.Writer) error {
	s := NewScreen(max(1, d.m.width), max(1, d.m.height))
	d.m.fill(s)
	return s.Paint(w)
}
