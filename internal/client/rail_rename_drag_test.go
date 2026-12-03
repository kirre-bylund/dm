package client

import (
	"testing"

	"dm/internal/testutil"
)

// A double click on a workspace row opens the rename prompt and arms no drag.
// The pointer that wanders while the reader types must not reorder the
// workspace the prompt is naming.
func TestWsDoubleClickRenamesWithoutDrag(t *testing.T) {
	t.Parallel()
	tr, got := wsDragTUI(t)

	wsDragFeed(tr, 10, 7, 0, false) // first press on ws s3
	if msg := testutil.NextMsg(t, got); msg.Action != "focus" {
		t.Fatalf("first press = %+v, want focus", msg)
	}
	wsDragFeed(tr, 10, 7, 0, true)  // release
	wsDragFeed(tr, 10, 7, 0, false) // second press: a double click
	if tr.mode != "rename" || tr.renameKind != "workspace" || tr.renameID != "s3" {
		t.Fatalf("double click mode %q kind %q id %q, want rename workspace s3",
			tr.mode, tr.renameKind, tr.renameID)
	}
	if tr.wsDrag != nil {
		t.Fatal("the second press of a double click armed a drag")
	}
	wsDragFeed(tr, 10, 1, 32, false) // the pointer wanders over ws s1
	wsDragFeed(tr, 10, 1, 0, true)   // and is released there
	testutil.NoMsg(t, got)
}

// A double click on a window row opens the rename prompt and arms no drag, so
// a wandering pointer cannot reorder the window under the prompt.
func TestWinDoubleClickRenamesWithoutDrag(t *testing.T) {
	t.Parallel()
	tr, got := winDragTUI(t)

	winDragFeed(tr, 10, 2, 0, false) // first press on w2
	if msg := testutil.NextMsg(t, got); msg.Action != "focus" {
		t.Fatalf("first press = %+v, want focus", msg)
	}
	winDragFeed(tr, 10, 2, 0, true)  // release
	winDragFeed(tr, 10, 2, 0, false) // second press: a double click
	if tr.mode != "rename" || tr.renameKind != "window" || tr.renameID != "w2" {
		t.Fatalf("double click mode %q kind %q id %q, want rename window w2",
			tr.mode, tr.renameKind, tr.renameID)
	}
	if tr.winDrag != nil {
		t.Fatal("the second press of a double click armed a drag")
	}
	winDragFeed(tr, 10, 1, 32, false) // the pointer wanders over w1
	winDragFeed(tr, 10, 1, 0, true)   // and is released there
	testutil.NoMsg(t, got)
}
