package server

// The agent scope has to hold on paths that are not a request target: state a
// connection installed before its role, subsystems that take their pane
// identity from a request body, and the identity itself. These tests hold the
// paths the second review found still open, and each one fails on the commit
// before the fix.

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"dm/internal/box"
	"dm/internal/layout"
	"dm/internal/session"
	"dm/internal/wire"
)

// addWindowPane puts one more pane in a new window of the active workspace,
// behind its own fake daemon, and returns the window id and the pane id.
func (f *sizerFixture) addWindowPane(t *testing.T, name string) (win, pane string) {
	t.Helper()
	f.s.mu.Lock()
	ws := f.s.st.ActiveWorkspace()
	win = f.s.st.NewWindowID()
	w := &session.Window{ID: win, Name: name}
	pane = w.NewPaneID()
	w.Root = &layout.Node{Pane: pane}
	w.Focus = pane
	ws.Windows = append(ws.Windows, w)
	f.s.st.Panes[pane] = &session.PaneState{}
	f.s.mu.Unlock()
	f.newDaemon(t, pane)
	if err := f.s.ensurePane(pane); err != nil {
		t.Fatalf("ensurePane %s: %v", pane, err)
	}
	return win, pane
}

// waitQuietRecord fails if a record frame for a pane reaches the client within
// wait, so a leak that is one goroutine late still fails the test.
func (c *sizerClient) waitQuietRecord(t *testing.T, id string, wait time.Duration) {
	t.Helper()
	deadline := time.After(wait)
	for {
		select {
		case m, ok := <-c.frames:
			if !ok {
				return
			}
			if m.Type == "record" && m.Target == id {
				t.Fatalf("a record for the sibling pane %s reached the agent", id)
			}
		case <-deadline:
			return
		}
	}
}

// TestAgentPreAttachRecordSubRevoked: a conn can ask for the record lane before
// its first attach. Attaching as an agent afterwards must revoke the
// subscriptions the role cannot reach, and the fan-out must never hand a
// sibling's record to a client whose role does not cover it.
func TestAgentPreAttachRecordSubRevoked(t *testing.T) {
	t.Parallel()
	f := newSizerFixture(t, "agentpresub")
	tui := f.client(t, 100, 30)
	if !tui.waitSizer(t, true) {
		t.Fatal("the first client to attach was not made the sizing client")
	}
	f.waitClients(t, 1)

	// Before any attach frame, the conn subscribes to the sibling's records.
	c := f.dial(t)
	c.send(t, wire.Msg{Type: "req", Action: "record-sub", Target: f.b})
	if rep := c.waitResp(t, "record-sub"); !rep.OK {
		t.Fatalf("the pre-attach record-sub: %s", rep.Error)
	}

	// Attaching as an agent for pane a installs a role that cannot reach b.
	c.send(t, wire.Msg{Type: "attach", Cols: 100, Rows: 30, Role: wire.RoleAgent, Pane: f.a})
	c.waitSnapshot(t)
	f.waitClients(t, 2)

	f.s.mu.Lock()
	var held []string
	for cl := range f.s.recClients {
		if cl.role == wire.RoleAgent {
			for id := range cl.recPanes {
				held = append(held, id)
			}
		}
	}
	_, relayOnSibling := f.s.recPanes[f.b]
	f.s.mu.Unlock()
	for _, id := range held {
		if id != f.a {
			t.Fatalf("the agent still holds a record subscription to %q; it reaches %q only", id, f.a)
		}
	}
	if relayOnSibling {
		t.Fatal("the server still relays the sibling pane's records for a client that cannot reach it")
	}

	// The fan-out itself refuses the sibling, so a subscription the role was
	// never asked about cannot leak either.
	f.s.fanOutRecord(f.b, wire.Msg{Rec: json.RawMessage(`{"v":1,"t":"text","text":"sibling"}`)})
	c.waitQuietRecord(t, f.b, 200*time.Millisecond)

	// The agent's own pane still reaches it: the scope is a boundary, not a
	// silence. A role that installed after the subscription bound the client to
	// its own pane, which the role's own record-sub establishes.
	c.send(t, wire.Msg{Type: "req", Action: "record-sub", Target: f.a})
	if rep := c.waitResp(t, "record-sub"); !rep.OK {
		t.Fatalf("the agent's record-sub on its own pane: %s", rep.Error)
	}
	f.s.fanOutRecord(f.a, wire.Msg{Rec: json.RawMessage(`{"v":1,"t":"text","text":"own"}`)})
	deadline := time.After(3 * time.Second)
	for {
		select {
		case m, ok := <-c.frames:
			if !ok {
				t.Fatal("the agent's conn closed before its own record")
			}
			if m.Type == "record" && m.Target == f.a {
				return
			}
		case <-deadline:
			t.Fatal("the agent never received its own pane's record")
		}
	}
}

// TestAgentRefusedBoxReads: the box reads take their reader pane from the
// request body, not from the target, so the scope check cannot see it and each
// leaves a watch under it. An agent is refused them, and no watch is created for
// the sibling it named.
func TestAgentRefusedBoxReads(t *testing.T) {
	t.Parallel()
	f := newAgentFixture(t, "agentboxreads")
	if _, err := f.s.boxPost(&box.PostReq{Key: "build", State: box.StateNote, Msg: "one"}); err != nil {
		t.Fatalf("seed the box: %v", err)
	}
	// The rail fixture builds a server with no presence registry; a watch write
	// needs one, and this test is about the refusal, not the map's birth.
	f.s.mu.Lock()
	if f.s.watches == nil {
		f.s.watches = map[boxWatchKey]box.Watch{}
	}
	f.s.mu.Unlock()
	f.agent.drainFrames(t, 150*time.Millisecond)

	body := json.RawMessage(`{"from":"` + f.b + `","limit":10}`)
	f.agent.send(t, wire.Msg{Type: "req", Action: "msg-list", Res: body})
	if rep := f.agent.waitResp(t, "msg-list"); rep.OK {
		t.Fatalf("the agent listed the session's box: %s", rep.Res)
	} else if !strings.Contains(rep.Error, wire.RoleAgent) {
		t.Fatalf("the msg-list refusal %q does not name the role", rep.Error)
	}

	waitBody := json.RawMessage(`{"from":"` + f.b + `","timeoutMs":50}`)
	f.agent.send(t, wire.Msg{Type: "req", Action: "msg-wait", Res: waitBody})
	if rep := f.agent.waitResp(t, "msg-wait"); rep.OK {
		t.Fatalf("the agent parked a sibling's watch: %s", rep.Res)
	} else if !strings.Contains(rep.Error, wire.RoleAgent) {
		t.Fatalf("the msg-wait refusal %q does not name the role", rep.Error)
	}

	subBody := json.RawMessage(`{"from":"` + f.b + `"}`)
	f.agent.send(t, wire.Msg{Type: "req", Action: "msg-sub", Res: subBody})
	if rep := f.agent.waitResp(t, "msg-sub"); rep.OK {
		t.Fatalf("the agent streamed the session's box: %s", rep.Res)
	} else if !strings.Contains(rep.Error, wire.RoleAgent) {
		t.Fatalf("the msg-sub refusal %q does not name the role", rep.Error)
	}

	// The readers the agent named none of: the sibling's watch registry is
	// untouched, because the refusal lands before the handler.
	f.s.mu.Lock()
	watches := len(f.s.watches)
	var parked []string
	for k := range f.s.watches {
		parked = append(parked, k.pane)
	}
	f.s.mu.Unlock()
	if watches != 0 {
		t.Fatalf("the agent left watches %v behind, want none", parked)
	}

	// A viewer keeps the read: the refusal is the role's, not the action's.
	viewer := f.viewer(t, 100, 30, true)
	viewer.waitSnapshot(t)
	viewer.send(t, wire.Msg{Type: "req", Action: "msg-list", Res: body})
	if rep := viewer.waitResp(t, "msg-list"); !rep.OK {
		t.Fatalf("a viewer's msg-list: %s", rep.Error)
	}
}

// TestAgentRefusedPaneOutsideSession: the attach frame's pane is validated
// against this session's own layout and shelf before it is stored. A
// path-shaped id that resolves to another session's pane socket is refused
// rather than subscribed, and no client is registered behind it.
func TestAgentRefusedPaneOutsideSession(t *testing.T) {
	t.Parallel()
	f := newSizerFixture(t, "agenttraversal")
	tui := f.client(t, 100, 30)
	if !tui.waitSizer(t, true) {
		t.Fatal("the first client to attach was not made the sizing client")
	}
	f.waitClients(t, 1)

	// The exact path from the review, and a pane this session does not hold.
	const traversal = "../../other/panes/w1p1"
	for _, pane := range []string{traversal, "nosuchpane"} {
		c := f.attach(t, wire.Msg{Type: "attach", Cols: 100, Rows: 30, Role: wire.RoleAgent, Pane: pane})
		line := c.waitError(t)
		if !strings.Contains(line, wire.RoleAgent) {
			t.Fatalf("the pane %q refusal %q does not name the role", pane, line)
		}
		f.s.mu.Lock()
		registered := len(f.s.clients)
		f.s.mu.Unlock()
		if registered != 1 {
			t.Fatalf("the agent attach with pane %q registered a client: %d clients", pane, registered)
		}
	}

	// The refusal is structural, not a string check in one handler: no
	// unvalidated id ever reaches the pane socket path.
	sock := f.s.st.PaneSock(traversal)
	if !strings.Contains(sock, "other") || strings.Contains(sock, "agenttraversal") {
		t.Fatalf("the traversal id resolves inside the session: %q", sock)
	}

	// A shelved pane is a pane of this session too, so the membership test is
	// this session's layout or shelf, never the layout alone.
	f.s.mu.Lock()
	ws := f.s.st.ActiveWorkspace()
	if r, ok := layout.PruneLeaf(ws.Windows[ws.Active].Root, f.b); ok {
		ws.Windows[ws.Active].Root = r
	}
	ws.Windows[ws.Active].Focus = f.a
	f.s.st.Shelf = append(f.s.st.Shelf, f.b)
	f.s.mu.Unlock()

	ok := f.attach(t, wire.Msg{Type: "attach", Cols: 100, Rows: 30, Role: wire.RoleAgent, Pane: f.b})
	ok.waitSnapshot(t)
}

// TestAgentSnapshotLivesInItsOwningWindow: an agent bound to a pane in a
// background window still gets that pane's own metadata — its grid, its alt,
// mouse and paste flags — because the projection reads the pane's owning window
// and the live state rather than the active window's snapshot.
func TestAgentSnapshotLivesInItsOwningWindow(t *testing.T) {
	t.Parallel()
	f := newSizerFixture(t, "agentbgwindow")
	tui := f.client(t, 100, 30)
	if !tui.waitSizer(t, true) {
		t.Fatal("the first client to attach was not made the sizing client")
	}
	f.waitClients(t, 1)
	_, bg := f.addWindowPane(t, "background")

	agent := f.agent(t, bg)
	agent.waitSnapshot(t)
	f.waitClients(t, 2)
	agent.drainFrames(t, 200*time.Millisecond)

	// The background pane's live modes and grid. They are the facts the
	// active-window snapshot never carries for a pane outside it.
	f.s.mu.Lock()
	if pc := f.s.panes[bg]; pc != nil {
		pc.alt, pc.mouse, pc.paste = true, true, true
	}
	f.s.st.Panes[bg].Cols, f.s.st.Panes[bg].Rows = 81, 22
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
			snap := m.Snap
			if snap.Root == nil || snap.Root.Pane != bg || snap.Focus != bg {
				t.Fatalf("snapshot names %+v focus %q, want the agent's pane %q", snap.Root, snap.Focus, bg)
			}
			var info *wire.PaneInfo
			for i := range snap.Panes {
				if snap.Panes[i].ID == bg {
					info = &snap.Panes[i]
				}
			}
			if info == nil {
				t.Fatalf("the snapshot carries no pane info for the agent's own pane %q: %+v", bg, snap.Panes)
			}
			if info.Cols != 81 || info.Rows != 22 {
				t.Fatalf("the agent's pane info is %dx%d, want the live 81x22", info.Cols, info.Rows)
			}
			if !info.Alt || !info.Mouse || !info.Paste {
				t.Fatalf("the agent's pane info lost its modes: alt=%v mouse=%v paste=%v",
					info.Alt, info.Mouse, info.Paste)
			}
			return
		case <-deadline:
			t.Fatal("no broadcast snapshot reached the agent")
		}
	}
}

// TestAgentSnapshotNamesOnlyItsWindow: the projection rebuilds the window list,
// the workspace name and the active window index from the pane's own window, so
// a sibling window's id and name never ride along.
func TestAgentSnapshotNamesOnlyItsWindow(t *testing.T) {
	t.Parallel()
	f := newAgentFixture(t, "agentwindows")
	win, _ := f.addWindowPane(t, "sibling-window")
	f.agent.drainFrames(t, 200*time.Millisecond)

	f.s.mu.Lock()
	own := f.s.st.ActiveWindow().ID
	ownName := f.s.st.ActiveWorkspace().Name
	activeAt := f.s.st.ActiveWorkspace().Active
	f.s.mu.Unlock()

	f.s.pushSnapshot()
	deadline := time.After(3 * time.Second)
	for {
		select {
		case m, ok := <-f.agent.frames:
			if !ok {
				t.Fatal("the agent's conn closed before its broadcast snapshot")
			}
			if m.Type != "snapshot" || m.Snap == nil {
				continue
			}
			snap := m.Snap
			if len(snap.Windows) != 1 || snap.Windows[0].ID != own {
				t.Fatalf("the agent's window list is %+v, want only its own window %q", snap.Windows, own)
			}
			if snap.Workspace != ownName {
				t.Fatalf("the agent's workspace = %q, want its own %q", snap.Workspace, ownName)
			}
			if snap.ActiveWindow != activeAt {
				t.Fatalf("the agent's active window index = %d, want its own %d", snap.ActiveWindow, activeAt)
			}
			raw, err := json.Marshal(snap)
			if err != nil {
				t.Fatalf("marshal snapshot: %v", err)
			}
			if strings.Contains(string(raw), win) || strings.Contains(string(raw), "sibling-window") {
				t.Fatalf("the agent's snapshot names the sibling window: %s", raw)
			}
			return
		case <-deadline:
			t.Fatal("no broadcast snapshot reached the agent")
		}
	}
}

// TestAgentRefusedListWorkspaces: list-workspaces names every workspace, its
// project and every window, which no single pane's scope covers, so an agent is
// refused it and the reply names no other workspace.
func TestAgentRefusedListWorkspaces(t *testing.T) {
	t.Parallel()
	f := newAgentFixture(t, "agentworkspaces")
	f.s.mu.Lock()
	other := &session.Workspace{ID: f.s.st.NewWorkspaceID(), Name: "other-workspace", Project: "other-project"}
	other.Windows = []*session.Window{{ID: f.s.st.NewWindowID(), Name: "other-window"}}
	f.s.st.Workspaces = append(f.s.st.Workspaces, other)
	f.s.mu.Unlock()
	f.agent.drainFrames(t, 150*time.Millisecond)

	f.agent.send(t, wire.Msg{Type: "req", Action: "list-workspaces"})
	rep := f.agent.waitResp(t, "list-workspaces")
	if rep.OK {
		t.Fatalf("the agent listed every workspace: %s", rep.Res)
	}
	if !strings.Contains(rep.Error, wire.RoleAgent) {
		t.Fatalf("the list-workspaces refusal %q does not name the role", rep.Error)
	}
	if strings.Contains(string(rep.Res), "other-workspace") || strings.Contains(string(rep.Res), "other-project") {
		t.Fatalf("the refusal carried another workspace: %s", rep.Res)
	}

	// A viewer keeps the read.
	viewer := f.viewer(t, 100, 30, true)
	viewer.waitSnapshot(t)
	viewer.send(t, wire.Msg{Type: "req", Action: "list-workspaces"})
	if rep := viewer.waitResp(t, "list-workspaces"); !rep.OK {
		t.Fatalf("a viewer's list-workspaces: %s", rep.Error)
	}
}
