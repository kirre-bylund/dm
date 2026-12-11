package server

// The agent role is a viewer with input rights and one pane. It reads and types
// into the pane its attach frame named, and reaches no other: a request that
// names a different pane is refused in one line naming the role, and the role
// never carries the control right. The pane is fixed for the connection the way
// the role is, so a re-attach cannot widen it.

import (
	"strings"
	"testing"
	"time"

	"dm/internal/wire"
)

// agent attaches a client with the agent role and the pane its frame names.
func (f *sizerFixture) agent(t *testing.T, pane string) *sizerClient {
	t.Helper()
	return f.attach(t, wire.Msg{Type: "attach", Cols: 100, Rows: 30, Role: wire.RoleAgent, Pane: pane})
}

// waitResp reads frames until the reply to action arrives and returns it.
func (c *sizerClient) waitResp(t *testing.T, action string) wire.Msg {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		select {
		case m, ok := <-c.frames:
			if !ok {
				t.Fatalf("the client conn closed before the %s reply", action)
			}
			if m.Type == "resp" && m.Action == action {
				return m
			}
		case <-deadline:
			t.Fatalf("no %s reply arrived", action)
		}
	}
}

// waitWrites blocks until the pane's daemon has recorded n writes and returns
// them. A write-to carries its text in Msg, which the fake daemon does not
// record, so a test that only needs the count reads it here.
func (f *sizerFixture) waitWrites(t *testing.T, id string, n int) []string {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if got := f.demons[id].written(); len(got) >= n {
			return got
		}
		time.Sleep(time.Millisecond)
	}
	got := f.demons[id].written()
	t.Fatalf("pane %s took %q, want %d writes", id, got, n)
	return nil
}

// TestAgentWritesItsOwnPane: an agent-role connection types into the pane its
// attach frame named, through the request path and through the keys frame.
func TestAgentWritesItsOwnPane(t *testing.T) {
	t.Parallel()
	f := newSizerFixture(t, "agentownpane")
	tui := f.client(t, 100, 30)
	if !tui.waitSizer(t, true) {
		t.Fatal("the first client to attach was not made the sizing client")
	}
	f.waitClients(t, 1)

	agent := f.agent(t, f.a)
	agent.waitSnapshot(t)
	f.waitClients(t, 2)

	agent.send(t, wire.Msg{Type: "req", Action: "write-to", Target: f.a, Msg: "hi"})
	if rep := agent.waitResp(t, "write-to"); !rep.OK {
		t.Fatalf("write-to on the agent's own pane: %s", rep.Error)
	}
	if got := f.waitWrites(t, f.a, 1); len(got) != 1 {
		t.Fatalf("the agent's own pane took %q, want the one request write", got)
	}

	agent.send(t, wire.Msg{Type: "keys", Target: f.a, Keys: []byte("k")})
	if got := f.waitWrite(t, f.a, "k"); len(got) != 2 {
		t.Fatalf("the agent's own pane took %q, want the keys frame too", got)
	}
	if got := f.demons[f.b].written(); len(got) != 0 {
		t.Fatalf("the agent typed into the other pane: %q", got)
	}
}

// TestAgentRefusedAnotherPane: a request that names a pane other than the
// agent's own is refused in one line naming the role, and the other pane takes
// nothing.
func TestAgentRefusedAnotherPane(t *testing.T) {
	t.Parallel()
	f := newSizerFixture(t, "agentotherpane")
	tui := f.client(t, 100, 30)
	if !tui.waitSizer(t, true) {
		t.Fatal("the first client to attach was not made the sizing client")
	}
	f.waitClients(t, 1)

	agent := f.agent(t, f.a)
	agent.waitSnapshot(t)
	f.waitClients(t, 2)
	agent.drainFrames(t, 150*time.Millisecond)

	agent.send(t, wire.Msg{Type: "req", Action: "write-to", Target: f.b, Msg: "hi"})
	line := agent.waitError(t)
	if !strings.Contains(line, wire.RoleAgent) {
		t.Fatalf("the scope refusal %q does not name the role", line)
	}
	if !strings.Contains(line, "own pane") {
		t.Fatalf("the scope refusal %q names no scope", line)
	}
	if got := f.demons[f.b].written(); len(got) != 0 {
		t.Fatalf("the agent typed into another pane: %q", got)
	}

	// The keys frame is the same scope: a named target that is not the
	// agent's pane is refused there too.
	agent.send(t, wire.Msg{Type: "keys", Target: f.b, Keys: []byte("x")})
	if got := agent.waitError(t); !strings.Contains(got, wire.RoleAgent) {
		t.Fatalf("the keys scope refusal %q does not name the role", got)
	}
	if got := f.demons[f.b].written(); len(got) != 0 {
		t.Fatalf("the agent typed into another pane through keys: %q", got)
	}
	t.Logf("scope refusal: %s", line)
}

// TestAgentNeverControls: the agent role carries no control right, so a
// topology or selection action is refused in one line naming the role and the
// tree does not move.
func TestAgentNeverControls(t *testing.T) {
	t.Parallel()
	f := newSizerFixture(t, "agentnocontrol")
	tui := f.client(t, 100, 30)
	if !tui.waitSizer(t, true) {
		t.Fatal("the first client to attach was not made the sizing client")
	}
	f.waitClients(t, 1)
	before := snapshot(f.s)

	agent := f.agent(t, f.a)
	agent.waitSnapshot(t)
	f.waitClients(t, 2)
	agent.drainFrames(t, 150*time.Millisecond)

	agent.send(t, wire.Msg{Type: "req", Action: "split", Target: f.a, Dir: "right"})
	line := agent.waitError(t)
	if !strings.Contains(line, wire.RoleAgent) {
		t.Fatalf("the control refusal %q does not name the role", line)
	}
	agent.send(t, wire.Msg{Type: "req", Action: "select-window", Index: 0})
	if got := agent.waitError(t); !strings.Contains(got, wire.RoleAgent) {
		t.Fatalf("the select-window refusal %q does not name the role", got)
	}

	after := snapshot(f.s)
	if len(after.Panes) != len(before.Panes) {
		t.Fatalf("the agent split the window: %d panes, want %d", len(after.Panes), len(before.Panes))
	}
	if after.Focus != before.Focus {
		t.Fatalf("the agent moved the focus %q->%q", before.Focus, after.Focus)
	}
	t.Logf("control refusal: %s", line)
}

// TestAgentPaneFixed: the pane is fixed at the first attach frame, so an agent
// that re-attaches naming another pane is refused and keeps the one it had.
func TestAgentPaneFixed(t *testing.T) {
	t.Parallel()
	f := newSizerFixture(t, "agentpanefix")
	tui := f.client(t, 100, 30)
	if !tui.waitSizer(t, true) {
		t.Fatal("the first client to attach was not made the sizing client")
	}
	f.waitClients(t, 1)

	agent := f.agent(t, f.a)
	agent.waitSnapshot(t)
	f.waitClients(t, 2)
	agent.drainFrames(t, 150*time.Millisecond)

	agent.send(t, wire.Msg{Type: "attach", Cols: 100, Rows: 30, Role: wire.RoleAgent, Pane: f.b})
	if got := agent.waitError(t); !strings.Contains(got, "pane") {
		t.Fatalf("the pane change refusal %q names no pane", got)
	}

	// The connection still reaches the pane it was minted for, and no other.
	agent.send(t, wire.Msg{Type: "req", Action: "write-to", Target: f.a, Msg: "still"})
	if rep := agent.waitResp(t, "write-to"); !rep.OK {
		t.Fatalf("write-to on the agent's own pane after the refused re-attach: %s", rep.Error)
	}
	if got := f.waitWrites(t, f.a, 1); len(got) != 1 {
		t.Fatalf("the agent's own pane took %q after the refused re-attach", got)
	}
	agent.send(t, wire.Msg{Type: "req", Action: "write-to", Target: f.b, Msg: "no"})
	if got := agent.waitError(t); !strings.Contains(got, wire.RoleAgent) {
		t.Fatalf("the scope refusal after the re-attach %q does not name the role", got)
	}
	if got := f.demons[f.b].written(); len(got) != 0 {
		t.Fatalf("the refused re-attach widened the agent's scope: %q", got)
	}
}

// TestAgentAttachNeedsPane: an agent attach that names no pane is refused,
// because the role is a scope and a scope with no pane is the whole session.
func TestAgentAttachNeedsPane(t *testing.T) {
	t.Parallel()
	f := newSizerFixture(t, "agentnopane")
	c := f.attach(t, wire.Msg{Type: "attach", Cols: 100, Rows: 30, Role: wire.RoleAgent})
	if got := c.waitError(t); !strings.Contains(got, wire.RoleAgent) {
		t.Fatalf("the pane-less attach refusal %q does not name the role", got)
	}
	f.s.mu.Lock()
	clients := len(f.s.clients)
	f.s.mu.Unlock()
	if clients != 0 {
		t.Fatalf("a pane-less agent attached: %d clients", clients)
	}
}
