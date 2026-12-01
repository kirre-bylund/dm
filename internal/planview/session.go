package planview

// The view drives the plan tool's session with two function values, handed in by
// the router. They are declared here so this package names neither the fleet
// client nor the engine: the view asks for a fleet and for a focus, and the
// router decides what those mean.
//
// Nothing else crosses the line. The agent types the view reads are
// plan.Agent and plan.AgentState, which are domain types.

import (
	"context"

	"dm/internal/plan"
)

// Fleet is the multiplexer as the view sees it: the live agents and one pane's
// text. A value the router returns from Open satisfies it.
type Fleet interface {
	// Agents reports every live agent, keyed by the name its lane was given.
	Agents(ctx context.Context) (map[string]plan.Agent, error)
	// Read returns one pane's rendered text.
	Read(ctx context.Context, pane string) (string, error)
}

// Session is what the view asks of the plan tool's session.
type Session struct {
	// Open returns the live multiplexer for a backend name: the --mux value, or
	// "" for the one the environment names.
	Open func(backend string) (Fleet, error)
	// FocusLane moves the operator to a unit's lane by its derived agent name,
	// falling back to the pane hint the plan recorded when it spawned it.
	FocusLane func(ctx context.Context, f Fleet, agent, hint string) error
}

// open is Open, with the error a call gets when the router handed no session.
func (s Session) open(backend string) (Fleet, error) {
	if s.Open == nil {
		return nil, ErrNoSession
	}
	return s.Open(backend)
}

// focus is FocusLane, with the error a call gets when the router handed no
// session.
func (s Session) focus(ctx context.Context, f Fleet, agent, hint string) error {
	if s.FocusLane == nil {
		return ErrNoSession
	}
	return s.FocusLane(ctx, f, agent, hint)
}

// agents reads the fleet for the snapshot. An open or a read that fails is an
// empty fleet: the view draws the pane column as "-" and says nothing.
func (s Session) agents(ctx context.Context, backend string) map[string]plan.Agent {
	f, err := s.open(backend)
	if err != nil {
		return nil
	}
	agents, err := f.Agents(ctx)
	if err != nil {
		return nil
	}
	return agents
}

// ErrNoSession is what the view returns when it was built without a session.
// The router always hands one; a test that only draws a frame does not need it.
var ErrNoSession = errNoSession{}

type errNoSession struct{}

func (errNoSession) Error() string { return "planview: no session was handed to the view" }
