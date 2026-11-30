package server

import (
	"fmt"

	"dm/internal/wire"
)

// The size action gives the operator the session's size. It is state, not a
// negotiation: with no sizing client attached, dm size sets it, saves it and
// resizes the panes. A sizing client's cols and rows are the size while it
// draws, so the action refuses then and moves nothing.

// sizeReply is the size action's answer: the session's cols and rows.
type sizeReply struct {
	Cols int `json:"cols"`
	Rows int `json:"rows"`
}

// minSizeCols and minSizeRows are the smallest size the session lays out at.
// They are the bound the attach and resize paths already apply to a client's
// own size: cols above 20 and rows above 5.
const (
	minSizeCols = 21
	minSizeRows = 6
)

// handleSize prints or sets the session's size. A request without cols and
// rows reads the size. A request that carries both sets it, unless a sizing
// client is attached: that client's size is the session's size, and resizing
// the ptys under a client that is drawing would break its picture.
func (s *server) handleSize(cl *client, m wire.Msg) {
	if m.Cols == 0 && m.Rows == 0 {
		s.mu.Lock()
		out := sizeReply{Cols: s.cols, Rows: s.rows}
		s.mu.Unlock()
		s.reply(cl, m, out, nil)
		return
	}
	if m.Cols < minSizeCols || m.Rows < minSizeRows {
		s.reply(cl, m, nil, fmt.Errorf(
			"size %dx%d is too small: the session lays out at %dx%d or larger",
			m.Cols, m.Rows, minSizeCols, minSizeRows))
		return
	}
	s.mu.Lock()
	owner := s.sizer
	cols, rows := m.Cols, m.Rows
	if owner != nil {
		// Name the size the client is using, not the request's: it is what
		// the panes and the session hold right now.
		cols, rows = s.cols, s.rows
		if owner.cols > 0 && owner.rows > 0 {
			cols, rows = owner.cols, owner.rows
		}
		s.mu.Unlock()
		s.reply(cl, m, nil, fmt.Errorf(
			"size: a sizing client owns the size at %dx%d; detach it to set the size",
			cols, rows))
		return
	}
	// The pty's winsize fields are uint16, so a request past the cap would
	// wrap through zero in the cast. Clamp it the way a claim does: the reply
	// then names the size the session holds, so an operator who asked for
	// 66000 is told 65535 instead of left to guess.
	setCols, setRows := m.Cols, m.Rows
	if setCols > maxWinCols {
		setCols = maxWinCols
	}
	if setRows > maxWinRows {
		setRows = maxWinRows
	}
	s.cols, s.rows = setCols, setRows
	s.mu.Unlock()
	// The client resize path's own helpers: syncSizes records the size in the
	// state and saves it, resizes every pane's pty and VT, and pushSnapshot
	// repaints every client.
	s.syncSizes()
	s.pushSnapshot()
	s.mu.Lock()
	out := sizeReply{Cols: s.cols, Rows: s.rows}
	s.mu.Unlock()
	s.reply(cl, m, out, nil)
}
