package viewer

import (
	"fmt"
	"testing"

	"dm/internal/vt"
	"dm/internal/wire"
)

// gridSnap is a state lane snapshot of n panes at one grid size, the shape a
// steady session pushes several times a second.
func gridSnap(n, cols, rows int) *wire.Snapshot {
	snap := &wire.Snapshot{Version: wire.StreamVersion, Session: "alloc"}
	for i := 1; i <= n; i++ {
		snap.Panes = append(snap.Panes, wire.PaneInfo{
			ID:   fmt.Sprintf("w1p%d", i),
			Cols: cols,
			Rows: rows,
		})
	}
	return snap
}

// allocViewer builds a viewer whose terminals already match snap's grid, the
// state it holds after the first snapshot of a steady session.
func allocViewer(snap *wire.Snapshot) *Viewer {
	v := &Viewer{terms: map[string]*vt.Term{}}
	for _, p := range snap.Panes {
		term := vt.NewTerm(p.Cols, p.Rows)
		term.Write([]byte("AB"))
		term.Flush()
		v.terms[p.ID] = term
	}
	return v
}

// BenchmarkSnapshotSteadyGrid reports what one state lane snapshot costs for a
// thirty pane session whose grids do not move. A same-size grid resize
// reallocates every line, so the snapshot must not call it: before the guard
// this was one grid resize per pane, per snapshot.
func BenchmarkSnapshotSteadyGrid(b *testing.B) {
	const panes = 30
	snap := gridSnap(panes, 80, 24)
	v := allocViewer(snap)
	_ = v.snapshot(snap)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = v.snapshot(snap)
	}
}

// TestSnapshotResizesOnlyOnAChange proves the guard and its cost: a steady
// snapshot allocates far less than one that moves the grid, a moved grid still
// lands, and the grid content survives both.
func TestSnapshotResizesOnlyOnAChange(t *testing.T) {
	// AllocsPerRun cannot run beside a parallel test.
	const panes = 30
	steady := gridSnap(panes, 80, 24)
	grown := gridSnap(panes, 90, 30)
	v := allocViewer(steady)
	_ = v.snapshot(steady)

	steadyAllocs := testing.AllocsPerRun(20, func() { _ = v.snapshot(steady) })
	// Each measured run moves the grid both ways, so every pane grid is
	// reallocated twice per run. A steady run must not touch one.
	resizeAllocs := testing.AllocsPerRun(20, func() {
		_ = v.snapshot(grown)
		_ = v.snapshot(steady)
	})
	if resizeAllocs == 0 {
		t.Fatal("a resizing snapshot allocated nothing: the grids are not resized")
	}
	if steadyAllocs*4 > resizeAllocs {
		t.Fatalf("a steady snapshot allocates %.0f against %.0f for two resizes: the grids are reallocated anyway",
			steadyAllocs, resizeAllocs)
	}

	// The change lands, and the content the grid held survives it.
	_ = v.snapshot(grown)
	for _, p := range grown.Panes {
		term := v.terms[p.ID]
		if cols, rows := term.Grid().Size(); cols != 90 || rows != 30 {
			t.Fatalf("%s is %dx%d after the move, want 90x30", p.ID, cols, rows)
		}
		if got := term.Grid().Text(0); got != "AB" {
			t.Fatalf("%s row 0 = %q after the move, want the content kept", p.ID, got)
		}
	}

	// A steady snapshot leaves the grid where it was.
	_ = v.snapshot(grown)
	if cols, rows := v.terms[grown.Panes[0].ID].Grid().Size(); cols != 90 || rows != 30 {
		t.Fatalf("a steady snapshot left the first grid at %dx%d, want 90x30", cols, rows)
	}
	t.Logf("steady snapshot %.0f allocs, two resizes %.0f allocs", steadyAllocs, resizeAllocs)
}

// pictureAt is a pane picture of one grid, with text so a restore and a resize
// both have content to keep.
func pictureAt(cols, rows int) *vt.Snapshot {
	term := vt.NewTerm(cols, rows)
	term.Write([]byte("AB"))
	term.Flush()
	return term.Snapshot()
}

// TestScreenResizeIsGuarded proves the screen path does not resize a grid the
// state lane already set: a same-size grid resize clears the cursor's pending
// wrap, so the flag is the witness that the guard skipped the call. A picture
// at another grid still resizes to the state lane's, and the content survives.
func TestScreenResizeIsGuarded(t *testing.T) {
	// AllocsPerRun cannot run beside a parallel test.
	state := gridSnap(1, 80, 24)
	v := allocViewer(state)
	_ = v.snapshot(state)

	// A picture at the state grid, with a pending wrap: a resize at the same
	// size would clear it, and the guard must leave the picture's state whole.
	pic := vt.NewTerm(80, 24)
	pic.Write([]byte("AB"))
	pic.Flush()
	pic.Grid().SetWrapNext(true)
	_ = v.screen(wire.Msg{Type: "screen", Target: "w1p1", VTSnap: pic.Snapshot()})
	screen := v.PaneScreen("w1p1")
	if !screen.Cursor.WrapNext {
		t.Fatal("the matching picture was resized: the pending wrap is gone")
	}
	if got := v.PaneText("w1p1"); len(got) == 0 || got[0] != "AB" {
		t.Fatalf("the pane text = %v, want the picture's AB", got)
	}

	// A picture at another grid still resizes to the state lane's grid.
	moved := vt.NewTerm(90, 30)
	moved.Write([]byte("AB"))
	moved.Flush()
	_ = v.screen(wire.Msg{Type: "screen", Target: "w1p1", VTSnap: moved.Snapshot()})
	screen = v.PaneScreen("w1p1")
	if screen.Cols != 80 || screen.Rows != 24 {
		t.Fatalf("the pane is %dx%d after a 90x30 picture, want the state lane's 80x24",
			screen.Cols, screen.Rows)
	}
	if got := v.PaneText("w1p1"); len(got) == 0 || got[0] != "AB" {
		t.Fatalf("the pane text = %v, want the picture's AB kept", got)
	}
}
