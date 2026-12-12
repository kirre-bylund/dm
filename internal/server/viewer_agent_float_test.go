package server

import (
	"testing"

	"dm/internal/keymap"
	"dm/internal/wire"
)

// TestAgentRevokesFloatOnASiblingPane is the acceptance test for the float
// lane. `float-open` lets the caller choose the float's id, and a float
// delivers its bytes and its exit frame straight to its owner rather than
// through the broadcast fan-out. So a connection can open a float whose id is a
// sibling pane, then attach as a pane-scoped agent, and keep receiving that
// sibling's output unless the role change revokes the float.
//
// Installing the agent role must stop a float whose id the role cannot reach,
// and must leave the float on its own pane alone.
func TestAgentRevokesFloatOnASiblingPane(t *testing.T) {
	t.Parallel()
	f, outside := newScopeFixture(t, "agentfloat")
	if len(outside) == 0 {
		t.Fatal("the fixture made no sibling panes")
	}
	sibling := outside[0]
	own := "w1p1" // a fixture pane with a live cwd
	// The fixture's extra panes carry no cwd; a float needs one to start in.
	f.s.mu.Lock()
	f.s.st.Panes[sibling].Cwd = t.TempDir()
	f.s.mu.Unlock()

	cfg, err := keymap.ParseConfig(`diff-command "sleep 30"`)
	if err != nil {
		t.Fatalf("ParseConfig: %v", err)
	}
	f.s.mu.Lock()
	f.s.cfg = cfg
	f.s.mu.Unlock()

	cl, cli := floatClient(t, f.s)

	// A float whose id is the sibling pane, opened against the own pane so it
	// has a working directory to start in.
	if reply := openFloatAt(t, f.s, cl, cli, own, sibling); !reply.OK {
		t.Fatalf("float-open on the sibling = %+v, want OK", reply)
	}
	if f.s.floatFor(sibling) == nil {
		t.Fatal("the sibling float did not open")
	}
	// And one on the agent's own pane, which must survive.
	if reply := openFloatAt(t, f.s, cl, cli, own, own); !reply.OK {
		t.Fatalf("float-open on the own pane = %+v, want OK", reply)
	}

	f.s.mu.Lock()
	closing := f.s.installRoleLocked(cl, wire.Msg{
		Type: "attach", Role: wire.RoleAgent, Pane: own, Input: true,
	})
	f.s.mu.Unlock()
	for _, c := range closing {
		_ = c.Close()
	}

	waitFloatGone(t, f.s, sibling)
	if f.s.floatFor(own) == nil {
		t.Fatal("the float on the agent's own pane was revoked")
	}

	f.s.mu.Lock()
	sees := cl.seesPane(sibling)
	f.s.mu.Unlock()
	if sees {
		t.Fatal("the agent still sees the sibling its revoked float was pinned to")
	}
}