package client

import (
	"dm/internal/layout"
	"dm/internal/wire"
)

// focusForClick is the pane a left press must focus, or "" when focus is
// already there or the event is not a plain left press.
func focusForClick(p *wire.PaneInfo, cur string, ev mouseEvent) string {
	if ev.btn&3 != 0 || ev.btn&32 != 0 || ev.btn&64 != 0 || ev.release {
		return ""
	}
	if cur == p.ID {
		return ""
	}
	return p.ID
}

// zoomedPane returns the pane the snapshot marks as zoomed, or nil.
func zoomedPane(s *wire.Snapshot) *wire.PaneInfo {
	if s == nil || s.Zoom == "" {
		return nil
	}
	for i := range s.Panes {
		if s.Panes[i].ID == s.Zoom {
			return &s.Panes[i]
		}
	}
	return nil
}

// zoomedHit returns the zoomed pane when the point lies in the pane area, the
// box that pane fills while zoomed. Every hit test while zoomed goes through
// it, so a click on a hidden sibling's old rectangle lands on the zoomed pane.
func zoomedHit(s *wire.Snapshot, x, y int) *wire.PaneInfo {
	p := zoomedPane(s)
	if p == nil {
		return nil
	}
	a := layout.PaneAreaForWithTabBar(s.Cols, s.Rows, s.Rail)
	if x < a.X || y < a.Y || x >= a.X+a.W || y >= a.Y+a.H {
		return nil
	}
	return p
}

// visiblePanes is the panes a frame draws: all of them, or only the zoomed one
// while a zoom is set. The snapshot keeps every rect, so the rail, the switcher
// and the pane list keep their geometry.
func visiblePanes(win *wire.Snapshot) []wire.PaneInfo {
	if win == nil {
		return nil
	}
	if z := zoomedPane(win); z != nil {
		return []wire.PaneInfo{*z}
	}
	// A shelved pane is listed in the snapshot with no rect: it is drawn by
	// the shelf float, not by the pane painter, so the drawn set skips it.
	out := make([]wire.PaneInfo, 0, len(win.Panes))
	for _, p := range win.Panes {
		if p.Shelf {
			continue
		}
		out = append(out, p)
	}
	return out
}

// paneAtBox returns the pane whose whole box contains the point, border
// included. A click on a pane's frame belongs to that pane.
func (t *tui) paneAtBox(x, y int) *wire.PaneInfo {
	if t.snap == nil {
		return nil
	}
	if p := zoomedHit(t.snap, x, y); p != nil {
		return p
	}
	for i := range t.snap.Panes {
		if t.snap.Panes[i].Shelf {
			// A shelved pane has no rect: its zero rect would put its box at
			// the origin, where a click belongs to nobody.
			continue
		}
		r := t.snap.Panes[i].Rect
		// The hit area is the box including its border, so a click on the
		// frame focuses the pane.
		b := layout.BoxRect(r, t.pad()+1)
		if x >= b.X && x < b.X+b.W && y >= b.Y && y < b.Y+b.H {
			return &t.snap.Panes[i]
		}
	}
	return nil
}
func (t *tui) paneAt(x, y int) *wire.PaneInfo {
	if t.snap == nil {
		return nil
	}
	if p := zoomedHit(t.snap, x, y); p != nil {
		return p
	}
	for i := range t.snap.Panes {
		if t.snap.Panes[i].Shelf {
			continue
		}
		r := t.snap.Panes[i].Rect
		if x >= r.X && x < r.X+r.W && y >= r.Y && y < r.Y+r.H {
			return &t.snap.Panes[i]
		}
	}
	return nil
}

// cell is a pane content coordinate: column and row counted from the pane's
// rect top-left.
type cell struct{ x, y int }

// selSource names the terminal a selection's coordinates are counted in: the
// pane's live screen or the tall terminal its scrollback is drawn from.
type selSource int

const (
	selLive selSource = iota
	selScroll
)

// selection is the text dm selected with the mouse. anchor and focus are
// row-major cell offsets in the terminal src names, so a wheel turn moves the
// text under the selection and not the selection off the text.
type selection struct {
	pane   string
	src    selSource
	anchor int
	focus  int
	// w and h are the pane's content size when the press landed. A snapshot
	// that changes the geometry drops the selection.
	w, h int
	// moved is set once the pointer passed the drag threshold, so a jitter on
	// a click stays a click.
	moved bool
	// pending is the wheel delta that arrived before the scrollback ring did.
	// histArrived applies it once the tall terminal exists.
	pending int
}

// heldPress is a left press on a pane that has not been forwarded yet. A drag
// turns it into a selection, a release in the same cell forwards a click.
type heldPress struct {
	pane  string
	mouse bool
	evs   []mouseEvent
}

// cellAt maps a screen point to a cell inside p's content rect.
func cellAt(p *wire.PaneInfo, x, y int) (cell, bool) {
	r := p.Rect
	if x < r.X || y < r.Y || x >= r.X+r.W || y >= r.Y+r.H {
		return cell{}, false
	}
	return cell{x: x - r.X, y: y - r.Y}, true
}

// selRow0 is the first row of the terminal the selection is drawn from that
// the pane's window shows. A live selection starts at row 0; a scrollback one
// starts at the scroll offset.
func (t *tui) selRow0(s *selection, p *wire.PaneInfo) int {
	if s.src != selScroll || t.scroll != p.ID || t.scrollVT == nil {
		return 0
	}
	row0, _ := scrollStart(t.scrollVT, p.Rect.H, t.offset)
	return row0
}
