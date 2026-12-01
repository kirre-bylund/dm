// Package fleet is the multiplexer dungeon talks to: dm's socket client, the
// workspaces, panes and agents it reports, and nothing else.
//
// The contracts the client honours:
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
// Calls take a context. The client stops and returns promptly when it is
// cancelled.
package fleet

import (
	"context"
	"fmt"

	"dm/internal/plan"
)

// Open builds the client the operator asked for, or the one the environment
// speaks. dm is the only backend, so an empty name and "dm" are the same thing.
func Open(forced string) (Client, error) {
	return ByName(forced)
}

// ByName is the backend table. A name that quit dungeon, tmux or herdr, is
// refused here, in one line.
func ByName(name string) (Client, error) {
	switch name {
	case "", "dm":
		return New(), nil
	case "tmux", "herdr":
		return Client{}, RetiredError(name)
	}
	return Client{}, fmt.Errorf("unknown mux %q, want dm", name)
}

// Retired reports whether name belongs to a backend that quit dungeon.
func Retired(name string) bool { return name == "tmux" || name == "herdr" }

// RetiredError is the one line a retired backend is refused with.
func RetiredError(name string) error {
	return fmt.Errorf("mux %q is retired; dm owns the multiplexer", name)
}

// Probe is the fleet read with the reason it failed, so a command that acts on
// the answer can say why it judged on something else. A nil map with no reason
// is an empty fleet; a non-empty reason is an unreadable one.
func Probe(ctx context.Context, forced string) (map[string]plan.Agent, string) {
	h, err := Open(forced)
	if err != nil {
		return nil, err.Error()
	}
	agents, err := h.Agents(ctx)
	if err != nil {
		return nil, err.Error()
	}
	return agents, ""
}

// Agents reads the fleet for a command that only displays it. No multiplexer is
// not an error there: the pane column reads "-".
func Agents(ctx context.Context, forced string) map[string]plan.Agent {
	agents, _ := Probe(ctx, forced)
	return agents
}

// Workspace is one workspace: an opaque id and the label dungeon gave it.
type Workspace struct {
	ID    string
	Label string
}

// Pane is where a pane lives: its opaque id, its tab and its workspace. It is
// the answer to both "does this pane still exist" and "whose pane is it".
type Pane struct {
	ID        string
	Tab       string
	Workspace string
}
