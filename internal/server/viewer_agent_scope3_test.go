package server

// The agent scope has to hold on the paths the third review found: a float id
// that collides with the agent's pane id, a bound pane that leaves the layout
// while a sibling stays, and a pane in a window that is not the first. Each
// test fails on the commit before the fix.

import (
	"encoding/json"
	"testing"
	"time"

	"dm/internal/layout"
	"dm/internal/wire"
)

// TestAgentKeysSkipFloatWithItsPaneID: a float id is the caller's, so another
// client can open one under the agent's pane id. The agent's keys must still
// reach its own pane and never that floating command, whether the frame names
// the pane or leaves the target empty.
func TestAgentKeysSkipFloatWithItsPaneID(t *testing.T) {
	t.Parallel()
	f := newAgentFixture(t, "agentfloatkeys")

	// The sizing client opens a float whose id is the agent's pane id.
	f.tui.send(t, wire.Msg{
		Type: "req", Action: "float-open", ID: 1, Target: f.a, Float: f.a,
		Cols: 80, Rows: 24, Res: json.RawMessage(`{"command":"sleep 5"}`),
	})
	if rep := f.tui.waitResp(t, "float-open"); !rep.OK {
		t.Fatalf("float-open under the agent's pane id: %s", rep.Error)
	}
	f.s.mu.Lock()
	collides := f.s.floats[f.a] != nil
	f.s.mu.Unlock()
	if !collides {
		t.Fatalf("the float %q did not register under the agent's pane id", f.a)
	}

	// An empty target is the agent's own pane, and a named one is the same
	// pane: both must land in the pane, not in the float.
	f.agent.send(t, wire.Msg{Type: "keys", Keys: []byte("agent-empty-target")})
	f.agent.send(t, wire.Msg{Type: "keys", Target: f.a, Keys: []byte("agent-named-target")})

	got := f.waitWrites(t, f.a, 2)
	if len(got) < 2 {
		t.Fatalf("the agent's own pane took %q, want its two writes", got)
	}
}

// TestAgentSnapshotFailsClosedWhenItsPaneLeaves: a bound pane that exits while
// a sibling stays belongs to neither a window nor the shelf. The projection
// must carry no pane at all rather than the shallow copy's sibling metadata.
func TestAgentSnapshotFailsClosedWhenItsPaneLeaves(t *testing.T) {
	t.Parallel()
	f := newSizerFixture(t, "agentgone")
	tui := f.client(t, 100, 30)
	if !tui.waitSizer(t, true) {
		t.Fatal("the first client to attach was not made the sizing client")
	}
	f.waitClients(t, 1)
	agent := f.agent(t, f.b)
	agent.waitSnapshot(t)
	f.waitClients(t, 2)
	agent.drainFrames(t, 200*time.Millisecond)

	// The bound pane leaves the layout while its sibling stays: it is in no
	// window and on no shelf, which is the branch that must fail closed.
	f.s.mu.Lock()
	ws := f.s.st.ActiveWorkspace()
	if r, ok := layout.PruneLeaf(ws.Windows[ws.Active].Root, f.b); ok {
		ws.Windows[ws.Active].Root = r
	}
	ws.Windows[ws.Active].Focus = f.a
	f.s.mu.Unlock()

	f.s.pushSnapshot()
	deadline := time.After(3 * time.Second)
	for {
		select {
		case m, ok := <-agent.frames:
			if !ok {
				t.Fatal("the agent's conn closed before its broadcast snapshot")
			}
			if m.Type != "snapshot" || m.Snap == nil {
				continue
			}
			if len(m.Snap.Panes) != 0 {
				t.Fatalf("the agent's snapshot carries %+v after its pane left, want none", m.Snap.Panes)
			}
			return
		case <-deadline:
			t.Fatal("no broadcast snapshot reached the agent")
		}
	}
}

// TestAgentSnapshotActiveWindowIndexIsZero: the projected window list holds
// exactly one window, so the projected index is zero even when the pane's own
// window is the second or later of the session's.
func TestAgentSnapshotActiveWindowIndexIsZero(t *testing.T) {
	t.Parallel()
	f := newSizerFixture(t, "agentwinidx")
	tui := f.client(t, 100, 30)
	if !tui.waitSizer(t, true) {
		t.Fatal("the first client to attach was not made the sizing client")
	}
	f.waitClients(t, 1)
	win, pane := f.addWindowPane(t, "second-window")
	agent := f.agent(t, pane)
	agent.waitSnapshot(t)
	f.waitClients(t, 2)
	agent.drainFrames(t, 200*time.Millisecond)

	f.s.pushSnapshot()
	deadline := time.After(3 * time.Second)
	for {
		select {
		case m, ok := <-agent.frames:
			if !ok {
				t.Fatal("the agent's conn closed before its broadcast snapshot")
			}
			if m.Type != "snapshot" || m.Snap == nil {
				continue
			}
			snap := m.Snap
			if len(snap.Windows) != 1 || snap.Windows[0].ID != win {
				t.Fatalf("the agent's window list is %+v, want only its own window %q", snap.Windows, win)
			}
			if snap.ActiveWindow != 0 {
				t.Fatalf("the agent's active window index = %d, want 0 for its one projected window",
					snap.ActiveWindow)
			}
			return
		case <-deadline:
			t.Fatal("no broadcast snapshot reached the agent")
		}
	}
}
