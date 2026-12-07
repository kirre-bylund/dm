package server

// A split that carries the shelf flag: the new pane is born on the shelf, so
// the window keeps the shape it had and no client ever sees the pane in the
// grid.

import (
	"testing"

	"dm/internal/layout"
	"dm/internal/wire"
)

// TestSplitShelfAction pins the contract: the split answers with the new pane
// id, the window tree is the one it was, the shelf holds the pane, the focus is
// the pane that split, and the snapshot marks the pane as shelved with no rect.
func TestSplitShelfAction(t *testing.T) {
	t.Parallel()
	s, cl, conn, a, b := rpcServer(t, "rpcsplitshelf")
	// The split mints the window's next pane id, and the fixture's panes are
	// w1p1 and w1p2: screen w1p3 so the join finds a socket instead of
	// spawning a process.
	screenPane(t, s.st, "w1p3")

	m := rpcCall(t, s, cl, conn, wire.Msg{
		Type: "req", Action: "split", Target: a, Dir: "right",
		Shelf: true, NoFocus: true, ID: 1,
	})
	if got := replyPane(t, "split", m); got != "w1p3" {
		t.Fatalf("shelved split reply = %q, want w1p3", got)
	}

	s.mu.Lock()
	win := s.st.ActiveWindow()
	ids := layout.AllPanes(win.Root)
	focus := win.Focus
	shelf := append([]string(nil), s.st.Shelf...)
	ps := s.st.Panes["w1p3"]
	snap := s.snapshotLocked()
	s.mu.Unlock()

	want := []string{a, b}
	if len(ids) != len(want) || ids[0] != want[0] || ids[1] != want[1] {
		t.Fatalf("tree = %v after a shelved split, want %v", ids, want)
	}
	if focus != a {
		t.Fatalf("focus = %q, want the pane that split %q", focus, a)
	}
	if len(shelf) != 1 || shelf[0] != "w1p3" {
		t.Fatalf("shelf = %v, want [w1p3]", shelf)
	}
	if ps == nil {
		t.Fatal("the shelved pane has no state: its PTY would have nothing to run")
	}

	var got *wire.PaneInfo
	for i := range snap.Panes {
		if snap.Panes[i].ID == "w1p3" {
			got = &snap.Panes[i]
		}
	}
	if got == nil {
		t.Fatalf("the snapshot lost the shelved pane: %+v", snap.Panes)
	}
	if !got.Shelf {
		t.Fatal("the snapshot does not mark the new pane as shelved")
	}
	if got.Rect != (layout.Rect{}) {
		t.Fatalf("shelved pane rect = %+v, want the zero rect", got.Rect)
	}
	// The pane is no window's focus: the snapshot's focus is still the pane
	// that split, and the fleet row for the shelved pane carries the flag.
	focused := false
	for _, p := range snap.All {
		if p.ID == "w1p3" && p.Focus {
			focused = true
		}
	}
	if focused {
		t.Fatal("the shelved pane carries the window focus")
	}
	if snap.Focus != a {
		t.Fatalf("snapshot focus = %q, want %q", snap.Focus, a)
	}
}
