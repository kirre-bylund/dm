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
