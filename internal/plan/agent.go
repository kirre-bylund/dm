package plan

// Agent is one live agent: the name its lane was given, the pane hosting it,
// and what the backend can say about it.
//
// It lives here because both sides of the boundary need it: the multiplexer
// reports it, and the plan's own view model reads it to put a pane and a status
// beside a unit. A name, a pane and a status are the plan's vocabulary; the
// multiplexer's own workspace and pane types stay with the multiplexer.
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
