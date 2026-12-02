package dispatch

import (
	"context"
	"dm/internal/fleet"
	"dm/internal/plan"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// up spawns the encounter's minions. It is idempotent: a minion whose agent is
// already live is left alone, so a second up resumes rather than doubling the
// fleet.
//
// The layout follows the plan's shape: one workspace per encounter, one tab per
// role, one pane per minion. A pinned minion keeps its own pane and is not moved
// into the workspace.

type SpawnResult struct {
	Spawned []string
	Already []string
	Failed  []string
}

func (r SpawnResult) String() string {
	return fmt.Sprintf("%d spawned, %d already live, %d failed",
		len(r.Spawned), len(r.Already), len(r.Failed))
}

// EnsureToken gives the run its own agent names on the first up. The state is
// saved by the caller, so the token survives the spawn and every later command
// reuses it.
func EnsureToken(ctx context.Context, h fleet.Client, st *plan.State, minions []plan.Minion, gen func() string) error {
	if st.Token != "" {
		return nil
	}
	agents, err := h.Agents(ctx)
	if err != nil {
		// Without the live fleet a token could collide with a running
		// encounter, so the run waits for a readable backend.
		return err
	}
	// A tokenless state is an in-flight legacy run only when this state records
	// the pane its bare agent is in. A bare name live anywhere else belongs to
	// another run, so adopting it would put two encounters on one agent.
	if LegacyRunLive(st, agents, minions) {
		return nil
	}
	token, err := plan.PickToken(agents, minions, gen)
	if err != nil {
		return err
	}
	st.Token = token
	return nil
}

// LegacyRunLive reports whether a state with no token still owns the bare
// agents it sees. The pane record is the proof: a live bare agent at the pane
// this state recorded is this run's lane. Any other live bare agent is another
// run's.
func LegacyRunLive(st *plan.State, agents map[string]plan.Agent, minions []plan.Minion) bool {
	for _, m := range minions {
		pane := st.Minions[m.ID].Pane
		if pane == "" {
			continue
		}
		if a, live := agents[m.ID]; live && a.Pane == pane {
			return true
		}
	}
	return false
}

// SpawnInput is one up: which encounter, what it looks like and where to say
// what happened.
type SpawnInput struct {
	PlanPath string
	Plan     plan.Plan
	State    *plan.State
	Split    string
	Out      io.Writer
}

func SpawnMinions(ctx context.Context, h fleet.Client, in SpawnInput) (SpawnResult, error) {
	var res SpawnResult
	planPath, p, st := in.PlanPath, in.Plan, in.State
	if err := EnsureToken(ctx, h, st, p.Minions, plan.NewToken); err != nil {
		return res, err
	}
	agents, err := h.Agents(ctx)
	if err != nil {
		return res, err
	}

	if _, err := os.Stat(p.Repo); err != nil {
		return res, fmt.Errorf("repo %s is not readable", p.Repo)
	}
	dir := plan.EncounterDir(planPath)
	_, counts := CountRoles(p.Minions)
	// Tall and narrow beats short and wide, so panes grow sideways unless the
	// plan says otherwise.
	direction := p.Split
	if direction == "" {
		direction = "right"
	}
	if in.Split != "" {
		direction = in.Split
	}

	ws := FindWorkspace(ctx, h, p.Encounter)
	tabs := map[string]*TabFor{}

	// tab returns the tab a role runs in, creating the workspace and the tab on
	// first use. The root pane takes the first minion's cwd, so a reviewer's tab
	// opens where the reviewer must read. A resumed encounter reuses the
	// workspace it finds.
	tab := func(m plan.Minion, cwd string) (*TabFor, error) {
		if t, ok := tabs[m.Role]; ok {
			return t, nil
		}
		label := RoleLabel(m.Role, counts[m.Role])
		t := &TabFor{total: counts[m.Role]}
		if ws == "" {
			id, tabID, root, err := h.CreateWorkspace(ctx, p.Encounter, label, cwd)
			if err != nil {
				return nil, err
			}
			if err := TagProject(ctx, h, id, p); err != nil {
				return nil, err
			}
			ws, t.tab, t.root = id, tabID, root
		} else {
			tabID, root, err := h.CreateTab(ctx, ws, label, cwd)
			if err != nil {
				return nil, err
			}
			t.tab, t.root = tabID, root
		}
		tabs[m.Role] = t
		return t, nil
	}

	for _, m := range p.Minions {
		name := st.AgentName(m.ID)
		if a, live := agents[name]; live {
			setMinion(in.Out, st, m.ID, "spawned", "already live")
			st.PinPane(m.ID, a.Pane)
			res.Already = append(res.Already, m.ID)
			continue
		}

		// A reviewer reads its writer's worktree, so it starts there, not in
		// the base checkout. The accept command already runs in the same place.
		// The worktree must exist before the pane opens, so a reviewer declared
		// before its writer still gets a real cwd.
		cwd := plan.MinionDir(p, m)
		owner := ""
		switch {
		case plan.Writes(m.Role):
			owner = m.ID
		case m.Of != "":
			owner = m.Of
		}

		if owner != "" {
			lane, err := plan.EnsureWorktree(p.Repo, p.Base, p.Encounter, owner, cwd)
			if err != nil {
				res.Failed = append(res.Failed, m.ID)
				fmt.Fprintf(in.Out, "%s: %v\n", m.ID, err)
				continue
			}
			st.SetLane(owner, lane)
			if lane.Resumed {
				fmt.Fprintf(in.Out, "%s: resumed %s at %s, ahead of %s: %d, uncommitted files: %d, %s\n",
					owner, lane.Branch, lane.Head, p.Base, lane.Ahead, lane.Dirty, lane.Path)
			}
			if lane.Recreated {
				fmt.Fprintf(in.Out, "%s: recreated %s from %s, old branch had no unique commits, %s\n",
					owner, lane.Branch, p.Base, lane.Path)
			}
		}

		var pane string
		if m.Pane != "" && PaneExists(ctx, h, m.Pane) {
			pane = m.Pane // the operator's pane wins over the layout
		} else {
			t, err := tab(m, cwd)
			if err != nil {
				return res, err
			}
			pane, err = t.Next(ctx, h, cwd, direction)
			if err != nil {
				return res, err
			}
		}
		if m.Pane != "" && pane != m.Pane {
			fmt.Fprintf(in.Out, "%s: pane %s is gone, using %s\n", m.ID, m.Pane, pane)
		}

		sessionDir := filepath.Join(dir, "sessions", m.ID)
		if err := os.MkdirAll(sessionDir, 0o755); err != nil {
			return res, err
		}
		launch := fleet.Launch{
			Name: name,
			Pane: pane,
			Env:  LaneEnv(p, m),
			Args: LaneArgs(m.Role, m.Tools, sessionDir),
		}
		if err := h.StartAgent(ctx, launch); err != nil {
			res.Failed = append(res.Failed, m.ID)
			fmt.Fprintf(in.Out, "%s: %v\n", m.ID, err)
			continue
		}
		setMinion(in.Out, st, m.ID, "spawned", "")
		st.PinPane(m.ID, pane)
		res.Spawned = append(res.Spawned, m.ID)
	}
	return res, nil
}

// LaneVars are the variables a spawned lane carries in its pane environment.
// Their presence is the proof that a command runs inside a lane, not in the
// checkout that owns the plan.
var LaneVars = []string{"DM_ENCOUNTER", "DM_MINION", "DM_UNIT"}

// LaneEnv is what a lane's pane needs in its environment: which encounter,
// which minion, and which unit the plan gave that minion. A minion that works
// several units keeps the first: the marker is read for presence, and the
// refusal names the lane, not the unit.
func LaneEnv(p plan.Plan, m plan.Minion) []string {
	unit := ""
	for _, u := range p.Units {
		if u.Minion == m.ID {
			unit = u.ID
			break
		}
	}
	return []string{
		"DM_ENCOUNTER=" + p.Encounter,
		"DM_MINION=" + m.ID,
		"DM_UNIT=" + unit,
	}
}

// NestedLane reports why dir must not start a plan, or "" when it may. It has
// two proofs: the environment a spawned pane carries, and a working directory
// that is a lane worktree the main checkout's state records.
func NestedLane(dir string) string {
	return nestedLane(dir, os.Getenv)
}

// nestedLane takes the environment lookup, so the refusal is decided from
// values a test can hand it instead of the process it runs in.
func nestedLane(dir string, getenv func(string) string) string {
	if reason := laneEnvReason(getenv); reason != "" {
		return reason
	}
	return laneWorktreeReason(dir)
}

// laneEnvReason names the lane a pane environment belongs to. A pane that
// carries only part of the marker still carries it: a half-written lane is a
// lane.
func laneEnvReason(getenv func(string) string) string {
	var set []string
	for _, name := range LaneVars {
		if v := getenv(name); v != "" {
			set = append(set, name+"="+v)
		}
	}
	if len(set) == 0 {
		return ""
	}
	return "this pane carries " + strings.Join(set, " ") + ", so it is a lane"
}

// laneWorktreeReason names the lane a working directory belongs to. Only the
// worktree root counts: a subdirectory is a lane's own source tree, and a lane
// that runs from one is caught by its environment. The branch names the lane,
// and the main checkout's state proves it: a branch that merely looks like a
// lane branch is somebody else's.
func laneWorktreeReason(dir string) string {
	top, err := plan.GitRun(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return ""
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return ""
	}
	if filepath.Clean(abs) != filepath.Clean(top) {
		return ""
	}
	branch, err := plan.GitRun(dir, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return ""
	}
	encounter, minion, ok := strings.Cut(branch, "/")
	if !ok || encounter == "" || minion == "" {
		return ""
	}
	common, err := plan.GitRun(dir, "rev-parse", "--git-common-dir")
	if err != nil {
		return ""
	}
	if !filepath.IsAbs(common) {
		common = filepath.Join(dir, common)
	}
	main := filepath.Dir(filepath.Clean(common))
	if filepath.Clean(main) == filepath.Clean(top) {
		return "" // the main checkout is never a lane
	}
	state := recordedLane(main, branch)
	if state == "" {
		return ""
	}
	return "this working directory is lane " + encounter + "/" + minion + ", recorded in " + state
}

// recordedLane finds the state file under main that records branch as a lane,
// or "". The plan path is only how the state beside it is found: the state is
// the proof that the lane is this checkout's.
func recordedLane(main, branch string) string {
	plans := []string{filepath.Join(main, ".dungeon", "plan.yaml")}
	if extra, err := filepath.Glob(filepath.Join(main, ".dungeon", "*", "plan.yaml")); err == nil {
		plans = append(plans, extra...)
	}
	for _, planPath := range plans {
		st, err := plan.LoadState(plan.StatePath(planPath))
		if err != nil {
			continue
		}
		for _, lane := range st.Minions {
			if lane.Branch == branch {
				return plan.StatePath(planPath)
			}
		}
	}
	return ""
}

// LaneArgs is the pi command line for a role: no skills, no MCP, a session
// directory inside the encounter, and a tool allowlist. A minion's own tools
// list replaces the role default; an empty one keeps the default.
func LaneArgs(role, tools, sessionDir string) []string {
	if tools == "" {
		tools = "read,bash,edit,write"
		if !plan.Writes(role) {
			tools = "read,bash"
		}
	}
	return []string{
		"--no-skills", "--no-mcp",
		"--tools", tools,
		"--session-dir", sessionDir,
	}
}
