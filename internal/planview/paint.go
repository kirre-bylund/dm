package planview

// The paint path the plan view will stand on: enter and leave the screen, and
// one frame a renderer fills and the loop writes in a single write. It is the
// shape dm's client uses in internal/client/client_model.go, not its code: that
// client owns a diffing painter over many panes, this one repaints the whole
// frame because the plan view's frame is a hundred rows at most.
//
// Nothing here talks to a terminal: a writer is handed in, so --once and the
// tests draw the same bytes with no tty.

import (
	"bytes"
	"fmt"
	"io"
	"strings"

	"dm/internal/cells"
	"dm/internal/segment"
)

// enterScreen and leaveScreen are the screen transitions dm's client writes
// (internal/client/client_model.go): the alternate screen, a hidden cursor, a
// cleared screen and the cursor home on the way in; the cursor back, the
// alternate screen down and an SGR reset on the way out, so the shell does not
// inherit the frame's last colour. The client also turns on mouse and bracketed
// paste there; the plan view binds neither, so this pair leaves them alone.
const (
	enterScreen = "\x1b[?1049h\x1b[?25l\x1b[2J\x1b[H"
	leaveScreen = "\x1b[?25h\x1b[?1049l\x1b[0m"
)

// Enter puts the terminal on the alternate screen with the cursor hidden.
func Enter(w io.Writer) error {
	_, err := io.WriteString(w, enterScreen)
	return err
}

// Leave gives the terminal back: cursor visible, main screen restored, SGR
// reset.
func Leave(w io.Writer) error {
	_, err := io.WriteString(w, leaveScreen)
	return err
}

// Screen is one screen: cols wide and rows tall, and the runs written to each
// row so far. A renderer fills it and Bytes writes it whole: a full repaint,
// never a diff. A row nothing was written to is erased, so a frame that grew
// shorter leaves no text behind.
type Screen struct {
	Cols int
	Rows int
	rows []screenRow
}

// screenRow is one row's runs and the cells they cover, from column zero.
type screenRow struct {
	segs  []segment.Seg
	width int
}

// NewScreen makes an empty screen of cols by rows. A frame with no rows, or no
// columns, writes only the final reset.
func NewScreen(cols, rows int) *Screen {
	f := &Screen{Cols: max(cols, 0), Rows: max(rows, 0)}
	f.rows = make([]screenRow, f.Rows)
	return f
}

// Row writes segs to row y, starting at column x. A gap between the last run
// written and x is filled with plain spaces, a run that runs past the frame's
// last column is clipped, and a run past the last row is dropped: a renderer
// that is wrong about its geometry cannot write cells outside the frame.
func (f *Screen) Row(x, y int, segs []segment.Seg) {
	if f == nil || x < 0 || y < 0 || y >= f.Rows || x >= f.Cols {
		return
	}
	r := &f.rows[y]
	if x > r.width {
		r.segs = append(r.segs, segment.Seg{Text: strings.Repeat(" ", x-r.width)})
		r.width = x
	}
	for _, s := range segs {
		if r.width >= f.Cols {
			return
		}
		s.Text = cells.Clip(s.Text, f.Cols-r.width)
		if s.Text == "" {
			continue
		}
		r.width += cells.Cells(s.Text)
		r.segs = append(r.segs, s)
	}
}

// Bytes is the frame as the bytes of one write: every row addressed from column
// one, its runs painted, an erased row where nothing was written, and one reset
// at the end. Each run is written by segment.Write, so the frame paints the
// same escapes the client does.
//
// Every painted row is padded to the frame's last column. A full repaint must
// overwrite the whole row: a row that painted only its shorter text would leave
// the tail of the row before it on a real terminal. The pad takes the last run's
// ground, because the cells after the text belong to the row.
func (f *Screen) Bytes() []byte {
	var buf bytes.Buffer
	if f == nil {
		return nil
	}
	for y := 0; y < f.Rows; y++ {
		fmt.Fprintf(&buf, "\x1b[%d;1H", y+1)
		if y >= len(f.rows) || len(f.rows[y].segs) == 0 {
			buf.WriteString("\x1b[2K")
			continue
		}
		for _, s := range f.rows[y].segs {
			segment.Write(&buf, s)
		}
		if pad := f.Cols - f.rows[y].width; pad > 0 {
			buf.WriteString(strings.Repeat(" ", pad))
		}
	}
	buf.WriteString("\x1b[0m")
	return buf.Bytes()
}

// Paint writes the frame to w in one write.
func (f *Screen) Paint(w io.Writer) error {
	_, err := w.Write(f.Bytes())
	return err
}
