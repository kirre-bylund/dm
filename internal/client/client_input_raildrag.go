package client

import (
	"dm/internal/layout"
	"dm/internal/rail"
	"dm/internal/wire"
	"time"
)

// toggleRail cycles the rail: expanded, thin, hidden. A hidden rail comes back
// at the last expanded width, or the default when none was seen.
func (t *tui) toggleRail() {
	want := t.railToggleWidth(true)
	t.action("set-rail", func(m *wire.Msg) { m.Index = want })
}

// toggleRailControl is a click on the rail's bottom row: full <-> thin. Hiding
// stays on `prefix b`, so a thin rail expands here instead of going hidden.
func (t *tui) toggleRailControl() {
	want := t.railToggleWidth(false)
	t.action("set-rail", func(m *wire.Msg) { m.Index = want })
}

// railToggleWidth is the width a rail toggle asks for. The key and the bottom
// control both take their width from here, so the two routes cannot drift. A
// hidden or thin rail comes back at the last expanded width, or the default
// when none was seen. hide lets `prefix b` reach the hidden state; the control
// passes false and expands instead.
func (t *tui) railToggleWidth(hide bool) int {
	rail := 0
	if t.snap != nil {
		rail = t.snap.Rail
	}
	switch {
	case rail <= layout.CollapsedRail:
		if hide && rail > 0 {
			return 0
		}
		if t.railWant > 0 {
			return t.railWant
		}
		return layout.DefaultRail
	default:
		return layout.CollapsedRail
	}
}

// railDoubleClick is how soon a second left press on the same rail row counts
// as a double click.
const railDoubleClick = 400 * time.Millisecond

// isRailDoubleClick records a left press on rail row y and reports whether it
// lands within the double click window of the previous press on the same row.
func (t *tui) isRailDoubleClick(y int) bool {
	now := time.Now()
	double := !t.railPressAt.IsZero() && t.railPressRow == y &&
		now.Sub(t.railPressAt) <= railDoubleClick
	if double {
		t.railPressAt = time.Time{}
	} else {
		t.railPressAt, t.railPressRow = now, y
	}
	return double
}

// winDragState tracks one window drag in the rail: the window under the
// press, its workspace, the row the press landed on, and where the drop
// boundary rests once the drag has armed.
type winDragState struct {
	window    string
	workspace string
	project   string
	accent    int // the project's accent slot, for the drop line
	startY    int
	armed     bool
	dropRow   int // the items row the drop boundary rests above
}

// winDragStart records a left press on a window row as a possible drag. The
// press still focuses the window; the drag arms only when the pointer moves
// to another row, so an ordinary click never reorders anything.
func (t *tui) winDragStart(item rail.RailItem, y int) {
	t.wsDrag = nil
	t.winDrag = &winDragState{
		window: item.Window, workspace: item.Workspace, accent: item.ProjectAccent,
		project: item.Project, startY: y, dropRow: -1,
	}
}

// winDragMove follows a held press inside the rail. Motion off the press row
// arms the drag, and the drop boundary snaps to where a window may land: a
// window row of the home workspace, or the first row past the home block. The
// pointer never parks the marker on a pane or note row; whichever half of a
// window's rows it crosses decides a landing before or after that window. A
// boundary that would change nothing pins to the dragged block's top row.
func (t *tui) winDragMove(y int) {
	d := t.winDrag
	if d == nil || t.snap == nil {
		return
	}
	if y < 0 || y >= t.snap.Rows-2 {
		return
	}
	if !d.armed && y == d.startY {
		return
	}
	d.armed = true
	// The pointer reports a screen row: the list it lands in is scrolled.
	y += t.railOff
	items := rail.RailItems(t.snap)
	// One span per window of the home workspace: its window row and one past
	// its note and pane rows. Windows keep slice order, so a span's index is
	// the rank a drop lands against.
	type span struct {
		lo, hi int
	}
	spans := []span{}
	for i, it := range items {
		if it.Workspace != d.workspace {
			continue
		}
		switch it.Kind {
		case rail.Window:
			spans = append(spans, span{i, i + 1})
		case rail.WindowNote, rail.Pane:
			if n := len(spans); n > 0 {
				spans[n-1].hi = i + 1
			}
		}
	}
	src := -1
	for i, sp := range spans {
		if items[sp.lo].Window == d.window {
			src = i
			break
		}
	}
	if src < 0 {
		return
	}
	// The rank the pointer asks for: before the first window, after the last,
	// or around whichever window's rows the pointer crosses.
	k := len(spans)
	if y < spans[0].lo {
		k = 0
	} else if y < spans[len(spans)-1].hi {
		for i, sp := range spans {
			if y < sp.lo || y >= sp.hi {
				continue
			}
			if y <= (sp.lo+sp.hi)/2 {
				k = i
			} else {
				k = i + 1
			}
			break
		}
	}
	// The marker always sits where the dragged block's top would rest.
	marker := spans[src].lo
	switch {
	case k < src:
		marker = spans[k].lo
	case k > src+1 && k < len(spans):
		marker = spans[k].lo
	case k > src+1:
		marker = spans[len(spans)-1].hi
	}
	if marker != d.dropRow {
		d.dropRow = marker
		t.dirty = true
	}
}

// winDragRelease ends the drag: the drop boundary maps to a rank inside the
// window's workspace and the client sends that many move-window steps. A
// boundary past the home block clamps to its last window, so a drag can
// never reparent a window.
func (t *tui) winDragRelease() {
	d := t.winDrag
	t.winDrag = nil
	t.dirty = true
	if d == nil || !d.armed || t.conn == nil || t.snap == nil || d.dropRow < 0 {
		return
	}
	items := rail.RailItems(t.snap)
	// The drop lands before the first window row the boundary reaches inside
	// the home workspace; a boundary at or past the list's end lands after
	// the last one, where the marker parks on the first empty row.
	src, count := windowRank(t.snap, d.workspace, d.window)
	dst := count
	if d.dropRow < len(items) {
		for i := d.dropRow; i < len(items); i++ {
			it := items[i]
			if it.Kind == rail.Project && d.project != "" && it.Project == d.project {
				// Above the home block but under the home project's header is
				// still the block's top, when the next row re-enters it.
				if i+1 < len(items) && items[i+1].Workspace == d.workspace {
					dst = 0
				}
				break
			}
			if it.Workspace != d.workspace {
				break // the boundary crossed out of the home block
			}
			if it.Kind == rail.Workspace {
				dst = 0
				break
			}
			if it.Kind == rail.Window {
				dst, _ = windowRank(t.snap, d.workspace, it.Window)
				break
			}
		}
	}
	final := dst - 1
	if dst <= src {
		final = dst
	}
	if final == src {
		return
	}
	dir, steps := "down", final-src
	if steps < 0 {
		dir, steps = "up", -steps
	}
	for i := 0; i < steps; i++ {
		t.actionOn(d.window, "move-window", func(m *wire.Msg) { m.Dir = dir })
	}
}

// cancelWinDrag drops an armed drag without moving anything. A release
// outside the rail cancels, so a stray pointer never reorders a window.
func (t *tui) cancelWinDrag() {
	if t.winDrag != nil {
		t.winDrag = nil
		t.dirty = true
	}
}

// wsDragState tracks one workspace drag in the rail: the workspace under the
// press, its project, the row the press landed on, and where the drop
// boundary rests once the drag has armed.
type wsDragState struct {
	workspace string
	project   string
	accent    int // the project's accent slot, for the drop line
	startY    int
	armed     bool
	dropRow   int // the items row the drop boundary rests above
}

// wsDragStart records a left press on a workspace row as a possible drag.
// The press still focuses the workspace; the drag arms only when the pointer
// moves to another row. A start forgets any window drag in flight, and the
// reverse, so one pointer carries one gesture.
func (t *tui) wsDragStart(item rail.RailItem, y int) {
	t.winDrag = nil
	t.wsDrag = &wsDragState{
		workspace: item.Workspace, project: item.Project, accent: item.ProjectAccent,
		startY: y, dropRow: -1,
	}
}

// wsDragMove follows a held press inside the rail. A workspace block is its
// header row plus the rows under it; the project run is the stretch of
// neighbouring blocks that share the dragged workspace's project, which is
// exactly what a move may not leave. The pointer's half of a block asks for
// a landing before or after that workspace, a gap between two run blocks
// asks for the landing between them, and anything past the run asks for the
// run's end. The marker paints where the dragged block's header would rest.
func (t *tui) wsDragMove(y int) {
	d := t.wsDrag
	if d == nil || t.snap == nil {
		return
	}
	if y < 0 || y >= t.snap.Rows-2 {
		return
	}
	if !d.armed && y == d.startY {
		return
	}
	d.armed = true
	// The pointer reports a screen row: the list it lands in is scrolled.
	y += t.railOff
	items := rail.RailItems(t.snap)
	type block struct {
		ws, project string
		lo, hi      int
	}
	var blocks []block
	for i, it := range items {
		switch it.Kind {
		case rail.Workspace:
			blocks = append(blocks, block{it.Workspace, it.Project, i, i + 1})
		case rail.Window, rail.WindowNote, rail.Pane:
			if n := len(blocks); n > 0 {
				blocks[n-1].hi = i + 1
			}
		}
	}
	at := -1
	for i, b := range blocks {
		if b.ws == d.workspace {
			at = i
			break
		}
	}
	if at < 0 {
		return
	}
	runLo, runHi := at, at+1
	for runLo > 0 && blocks[runLo-1].project == d.project {
		runLo--
	}
	for runHi < len(blocks) && blocks[runHi].project == d.project {
		runHi++
	}
	src := at - runLo
	runLen := runHi - runLo
	// The rank the pointer asks for inside the run.
	k := runLen
	if y < blocks[runLo].lo {
		k = 0
	} else if y < blocks[runHi-1].hi {
		for j := 0; j < runLen; j++ {
			b := blocks[runLo+j]
			if y >= b.hi {
				continue
			}
			if y < b.lo {
				k = j // a gap between two run blocks splits their landing
			} else if y <= (b.lo+b.hi)/2 {
				k = j
			} else {
				k = j + 1
			}
			break
		}
	}
	// The marker always sits where the dragged block's header would rest.
	marker := blocks[at].lo
	switch {
	case k < src:
		marker = blocks[runLo+k].lo
	case k > src+1 && k < runLen:
		marker = blocks[runLo+k].lo
	case k > src+1:
		marker = blocks[runHi-1].hi
	}
	if marker != d.dropRow {
		d.dropRow = marker
		t.dirty = true
	}
}

// wsDragRelease ends the drag: the drop boundary maps to a rank inside the
// workspace's project run and the client sends that many move-workspace
// steps. A boundary at or past the run's end lands after the last block, so
// a drag can never leave the run.
func (t *tui) wsDragRelease() {
	d := t.wsDrag
	t.wsDrag = nil
	t.dirty = true
	if d == nil || !d.armed || t.conn == nil || t.snap == nil || d.dropRow < 0 {
		return
	}
	items := rail.RailItems(t.snap)
	src, count := workspaceRank(t.snap, d.workspace)
	dst := count
	if d.dropRow < len(items) {
		for i := d.dropRow; i < len(items); i++ {
			if it := items[i]; it.Kind == rail.Workspace {
				if it.Project == d.project {
					dst, _ = workspaceRank(t.snap, it.Workspace)
				}
				break
			}
		}
	}
	final := dst - 1
	if dst <= src {
		final = dst
	}
	if final == src {
		return
	}
	dir, steps := "down", final-src
	if steps < 0 {
		dir, steps = "up", -steps
	}
	for i := 0; i < steps; i++ {
		t.actionOn(d.workspace, "move-workspace", func(m *wire.Msg) { m.Dir = dir })
	}
}

// cancelWsDrag drops an armed workspace drag without moving anything.
func (t *tui) cancelWsDrag() {
	if t.wsDrag != nil {
		t.wsDrag = nil
		t.dirty = true
	}
}

// wsDrop is the workspace drag's paint hint for the rail, nil when none.
func (t *tui) wsDrop() *rail.Drop {
	d := t.wsDrag
	if d == nil || !d.armed || d.dropRow < 0 {
		return nil
	}
	return &rail.Drop{Row: d.dropRow, LiftWs: d.workspace, Accent: d.accent}
}

// railDrop is the live drag's paint hint for the rail, nil when none: the
// boundary row, what the pointer lifted out of place and its project's
// accent. A window drag answers first; a workspace drag holds the pointer
// alone while it runs.
func (t *tui) railDrop() *rail.Drop {
	if d := t.winDrop(); d != nil {
		return d
	}
	return t.wsDrop()
}

// winDrop is the window drag's paint hint: the boundary row, the window
// lifted out of place and its project's accent.
func (t *tui) winDrop() *rail.Drop {
	if t.winDrag == nil || !t.winDrag.armed || t.winDrag.dropRow < 0 {
		return nil
	}
	return &rail.Drop{
		Row: t.winDrag.dropRow, Lift: t.winDrag.window, Accent: t.winDrag.accent,
	}
}

// clearRailPress forgets the tracked rail press for t, so a later press does
// not count as a double click.
func (t *tui) clearRailPress() {
	t.railPressAt = time.Time{}
}
