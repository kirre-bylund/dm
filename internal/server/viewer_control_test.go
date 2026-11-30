package server

import (
	"strings"
	"testing"
	"time"

	"dm/internal/wire"
)

// waitRefusal reads frames until a reply carries an error. A refusal after an
// attach frame names no action, so this is the only way to read it.
func (c *allowClient) waitRefusal(t *testing.T) string {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		select {
		case m, ok := <-c.frames:
			if !ok {
				t.Fatal("the client conn closed before a refusal")
			}
			if m.Type == "resp" && m.Error != "" {
				return m.Error
			}
		case <-deadline:
			t.Fatal("no refusal arrived")
		}
	}
}

// TestViewerControlSelectsWindow proves the control right: with it a viewer
// runs a topology or selection action, without it the same action is refused
// with one line. It never covers a size.
func TestViewerControlSelectsWindow(t *testing.T) {
	f := newAllowFixture(t, "viewercontrol")
	ctl := f.attachRights(t, wire.RoleViewer, true, true)
	ctl.send(t, wire.Msg{Type: "req", Action: "select-window", Index: 0})
	if rep := ctl.waitResp(t, "select-window"); !rep.OK {
		t.Fatalf("select-window with control: %s", rep.Error)
	}

	ro := f.attachRights(t, wire.RoleViewer, true, false)
	ro.send(t, wire.Msg{Type: "req", Action: "select-window", Index: 0})
	rep := ro.waitResp(t, "select-window")
	if rep.OK || !strings.Contains(rep.Error, "viewer") {
		t.Fatalf("select-window without control = %+v, want a viewer refusal", rep)
	}
}

// TestViewerControlNeverSizes proves the control right does not leak into a
// size: a control viewer's bare resize, pane claim and resize-split stay
// refused, and the session's size does not move.
func TestViewerControlNeverSizes(t *testing.T) {
	f := newAllowFixture(t, "viewercontrolsize")
	f.s.mu.Lock()
	cols, rows := f.s.cols, f.s.rows
	f.s.mu.Unlock()

	ctl := f.attachRights(t, wire.RoleViewer, true, true)
	ctl.send(t, wire.Msg{Type: "req", Action: "resize", Target: f.pane, Cols: 40, Rows: 10})
	if rep := ctl.waitResp(t, "resize"); rep.OK || !strings.Contains(rep.Error, "viewer") {
		t.Fatalf("a control viewer claimed a pane size: %+v", rep)
	}
	ctl.send(t, wire.Msg{Type: "req", Action: "resize", Cols: 40, Rows: 10})
	if rep := ctl.waitResp(t, "resize"); rep.OK || !strings.Contains(rep.Error, "viewer") {
		t.Fatalf("a control viewer resized the session: %+v", rep)
	}
	ctl.send(t, wire.Msg{Type: "req", Action: "resize-split", Target: f.pane, Other: f.pane, Ratio: 0.5})
	if rep := ctl.waitResp(t, "resize-split"); rep.OK || !strings.Contains(rep.Error, "viewer") {
		t.Fatalf("a control viewer sent resize-split: %+v", rep)
	}

	f.s.mu.Lock()
	gotCols, gotRows := f.s.cols, f.s.rows
	f.s.mu.Unlock()
	if gotCols != cols || gotRows != rows {
		t.Fatalf("the session moved to %dx%d, want %dx%d", gotCols, gotRows, cols, rows)
	}
}

// TestViewerControlRightsFixed proves the rights are fixed at the first attach:
// a viewer that re-attaches with different input or control is refused, so a
// connection cannot gain control or drop it part way through.
func TestViewerControlRightsFixed(t *testing.T) {
	f := newAllowFixture(t, "viewercontrolfixed")
	ctl := f.attachRights(t, wire.RoleViewer, true, true)
	ctl.send(t, wire.Msg{Type: "attach", Cols: 100, Rows: 30, Role: wire.RoleViewer, Input: true, Control: false})
	if got := ctl.waitRefusal(t); !strings.Contains(got, "rights") {
		t.Fatalf("the rights change refusal %q names no rights", got)
	}
}
