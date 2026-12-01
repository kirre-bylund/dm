package dungeon

import (
	"context"
	"fmt"
	"io"
)

// The boundary is dm: workspaces, panes, the agents living in them, and
// nothing else. dm is the multiplexer dungeon talks to, so the boundary has one
// implementation and no interface above it.
//
// The contracts below are what that boundary honours:
//
//   - Identifiers are opaque. Never parse a pane, tab or workspace id, and never
//     derive one from a name. Hold what a call returned and pass it back.
//   - Identifiers are stable while the object lives. They may be reused after a
//     close.
//   - Close only what dungeon created. The operator's panes, tabs and
//     workspaces are theirs; a pinned pane is theirs even after dungeon put an
//     agent in it.
//   - Do not move the operator's focus unless the call says focus. Creation and
//     splitting must not steal focus.
//   - Listing calls report what exists now; dungeon caches nothing.
//
// Calls take a context. A backend must stop and return promptly when it is
// cancelled.

// openMux builds the backend the operator asked for, or the one the environment
// speaks. dm is the only backend, so an empty name and "dm" are the same thing.
func openMux(ctx context.Context, forced string) (dm, error) {
	return backendByName(forced)
}

// backendByName is the backend table. A name that quit dungeon, tmux or herdr,
// is refused here, in one line.
func backendByName(name string) (dm, error) {
	switch name {
	case "", "dm":
		return newDM(), nil
	case "tmux", "herdr":
		return dm{}, retiredMuxError(name)
	}
	return dm{}, fmt.Errorf("unknown mux %q, want dm", name)
}

// retiredMux reports whether name belongs to a backend that quit dungeon.
func retiredMux(name string) bool { return name == "tmux" || name == "herdr" }

func retiredMuxError(name string) error {
	return fmt.Errorf("mux %q is retired; dm owns the multiplexer", name)
}

// muxGuard refuses a retired --mux name in one line, before any work runs.
// Any other name is carried through: a command that never reads the fleet still
// runs, and one that does says what it wanted when openMux refuses it.
func muxGuard(name string, stderr io.Writer) int {
	if !retiredMux(name) {
		return 0
	}
	fmt.Fprintf(stderr, "dungeon: %v\n", retiredMuxError(name))
	return 2
}

// probeFleet is the fleet read with the reason it failed, so a command that acts
// on the answer can say why it judged on something else. A nil map with no
// reason is an empty fleet; a non-empty reason is an unreadable one.
func probeFleet(ctx context.Context, forced string) (map[string]Agent, string) {
	h, err := openMux(ctx, forced)
	if err != nil {
		return nil, err.Error()
	}
	agents, err := h.Agents(ctx)
	if err != nil {
		return nil, err.Error()
	}
	return agents, ""
}

// probeAgents reads the fleet for a command that only displays it. No
// multiplexer is not an error there: the pane column reads "-".
func probeAgents(ctx context.Context, forced string) map[string]Agent {
	agents, _ := probeFleet(ctx, forced)
	return agents
}

// Agent is one live agent: the name its lane was given, the pane hosting it,
// and what the backend can say about it.
type Agent struct {
	Name   string
	Pane   string
	Status AgentState
}

// AgentState is what a backend knows about an agent. A backend with no agent
// protocol cannot know more than that a pane is alive, so it reports
// AgentUnknown rather than guessing a state it does not have.
//
// Unknown still runs the encounter. A protocol-less backend drives up, and
// then settles each unit by its accept command instead of the lane state; a
// lane it cannot classify is stopped only with down --force, and the operator
// can always record a status by hand with set.
type AgentState string

const (
	AgentUnknown AgentState = "unknown" // the backend cannot tell
	AgentWorking AgentState = "working"
	AgentIdle    AgentState = "idle"
	AgentBlocked AgentState = "blocked"
	AgentDone    AgentState = "done"
)

// workspace is one workspace: an opaque id and the label dungeon gave it.
type workspace struct {
	ID    string
	Label string
}

// pane is where a pane lives: its opaque id, its tab and its workspace. It is
// the answer to both "does this pane still exist" and "whose pane is it".
type pane struct {
	ID        string
	Tab       string
	Workspace string
}
