package dispatch

import (
	"context"
	"dm/internal/plan"
	"fmt"
	"strings"
)

// land merges what is done, in declaration order, into one integration branch,
// then runs every merged unit's acceptance command against the result. It never
// touches the base branch: landing produces a branch and a verdict, and the
// operator decides what to do with them.

type LandResult struct {
	Branch   string
	Worktree string
	Merged   []string
	Gate     []GateResult
	Conflict string
	Reason   string
	// Held is set when a gate was cut short by an interrupt rather than failing
	// on its own. Nothing is claimed about that unit, so no gate is recorded.
	Held bool
}

type GateResult struct {
	Unit    string
	Command string
	OK      bool
	Receipt string
	// TimedOut is set when the gate ran into its own --accept-timeout. The
	// unit was not disproved, so the line reads BLOCKED, not FAIL.
	TimedOut bool
}

func (r LandResult) String() string {
	var b strings.Builder
	if r.Conflict != "" {
		fmt.Fprintf(&b, "conflict landing %s: %s\n", r.Conflict, r.Reason)
		fmt.Fprintf(&b, "merged before the conflict: %s\n", orNone(r.Merged))
		return b.String()
	}
	if len(r.Merged) == 0 {
		b.WriteString("nothing to land\n")
		return b.String()
	}
	fmt.Fprintf(&b, "merged %d units on %s in %s\n", len(r.Merged), r.Branch, r.Worktree)
	fmt.Fprintf(&b, "  %s\n", strings.Join(r.Merged, " "))
	for _, g := range r.Gate {
		mark := "ok  "
		switch {
		case g.TimedOut:
			mark = "BLOCKED"
		case !g.OK:
			mark = "FAIL"
		}
		fmt.Fprintf(&b, "  %s %s: %s (%s)\n", mark, g.Unit, g.Command, g.Receipt)
	}
	return b.String()
}

func orNone(list []string) string {
	if len(list) == 0 {
		return "none"
	}
	return strings.Join(list, " ")
}

// Landable returns the done units that produced code: a staff unit has a
// verdict, not a branch, so there is nothing to merge for it.
func Landable(p plan.Plan, st *plan.State) []plan.Unit {
	var out []plan.Unit
	for _, u := range p.Units {
		if st.UnitStatus(u.ID) != "done" {
			continue
		}
		m, ok := plan.FindMinion(p, u.Minion)
		if !ok || !plan.Writes(m.Role) {
			continue
		}
		out = append(out, u)
	}
	return out
}

// landGroup is every done unit a minion produced. One minion is one branch, so
// it merges once however many units it finished.
type landGroup struct {
	Minion string
	Units  []plan.Unit
}

// groupByMinion keeps the declaration order of each minion's first done unit,
// so the merge order matches the plan rather than the map.
func groupByMinion(units []plan.Unit) []landGroup {
	var groups []landGroup
	at := map[string]int{}
	for _, u := range units {
		i, ok := at[u.Minion]
		if !ok {
			i = len(groups)
			at[u.Minion] = i
			groups = append(groups, landGroup{Minion: u.Minion})
		}
		groups[i].Units = append(groups[i].Units, u)
	}
	return groups
}

func Land(ctx context.Context, o DispatchOpts, p plan.Plan, st *plan.State) (LandResult, error) {
	var res LandResult
	units := Landable(p, st)
	if len(units) == 0 {
		return res, nil
	}
	res.Branch = p.Encounter + "/integration"
	res.Worktree = plan.LanePath(p, "integration")
	if err := plan.EnsureIntegrationWorktree(p.Repo, p.Base, res.Worktree, res.Branch); err != nil {
		return res, err
	}

	commit := map[string]string{} // the merge each unit landed at
	for _, g := range groupByMinion(units) {
		branch := p.Encounter + "/" + g.Minion
		ids := make([]string, 0, len(g.Units))
		for _, u := range g.Units {
			ids = append(ids, u.ID)
		}
		if _, err := plan.GitRun(res.Worktree, "merge", "--no-ff", branch, "-m",
			fmt.Sprintf("land %s: %s", strings.Join(ids, " "), FirstLine(g.Units[0].Goal))); err != nil {
			res.Conflict, res.Reason = g.Units[0].ID, LastLine(err.Error())
			if _, abortErr := plan.GitRun(res.Worktree, "merge", "--abort"); abortErr != nil {
				fmt.Fprintf(o.Out, "could not abort the merge in %s: %v\n", res.Worktree, abortErr)
			}
			return res, nil
		}
		head, _ := plan.GitRun(res.Worktree, "rev-parse", "--short", "HEAD")
		for _, u := range g.Units {
			res.Merged = append(res.Merged, u.ID)
			commit[u.ID] = head
		}
	}

	// The gate is each unit's own acceptance command, run against the merged
	// result. A unit that passed alone can still fail here, which is the point.
	for _, u := range units {
		if o.SkipGate || u.Accept == "" {
			continue
		}
		cmdCtx, cancel := AcceptContext(ctx, o)
		out, err := AcceptCommand(cmdCtx, res.Worktree, u.Accept)
		// The cause must be read before cancel, or every failed gate would look
		// like an interrupted one.
		held := err != nil && AcceptCutShort(cmdCtx, o)
		timedOut := err != nil && AcceptTimedOut(cmdCtx, o)
		cancel()
		if held {
			// The operator interrupted the sweep and the gate was killed with
			// it. That is not a failed gate: nothing is judged and the sweep
			// stops where it is.
			res.Held = true
			break
		}
		receipt := LastLine(string(out))
		if timedOut {
			receipt = fmt.Sprintf("timed out after %s", o.AcceptTimeout)
		}
		res.Gate = append(res.Gate, GateResult{
			Unit: u.ID, Command: u.Accept, OK: err == nil, Receipt: receipt, TimedOut: timedOut,
		})
		if err != nil {
			break
		}
	}

	// A unit is landed when its gate passed, it has no gate, or the gate was
	// skipped. A failed gate leaves that unit and every unit after it unlanded,
	// so land exits 1 and claims nothing about them.
	passed := map[string]bool{}
	for _, g := range res.Gate {
		passed[g.Unit] = g.OK
	}
	for _, u := range units {
		switch {
		case o.SkipGate || u.Accept == "":
		case passed[u.ID]:
		default:
			return res, nil
		}
		st.SetLanded(u.ID, res.Branch, commit[u.ID])
	}
	return res, nil
}

func FirstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return plan.Truncate(strings.TrimSpace(s), 80)
}
