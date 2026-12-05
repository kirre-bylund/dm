package dispatch

import (
	"dm/internal/plan"
	"strings"
	"testing"
)

// verdictLoopPlan is a loop proved by its pass line: every review carries a
// verdict and no accept, so no review of it can promote a fix.
const verdictLoopPlan = `encounter: lp
repo: /repo
minions:
  - {id: w1, role: worker, worktree: w1}
  - {id: r1, role: reviewer, of: w1}
units:
  - id: A
    minion: w1
    paths: [a/**]
    goal: Do A.
    accept: "true"
loops:
  - {id: polish, reviewer: r1, fixer: w1, rounds: 2, focus: error handling,
     pass: "Merge verdict: PASS", paths: [a/**]}
`

func verdictLoop(t *testing.T) plan.Plan {
	t.Helper()
	p, f := plan.Decode([]byte(verdictLoopPlan))
	if len(f) > 0 {
		t.Fatalf("decode: %v", f)
	}
	if f := plan.Validate(p); len(f) > 0 {
		t.Fatalf("plan is not valid: %v", f)
	}
	p, f = plan.ExpandLoops(p)
	if len(f) > 0 {
		t.Fatalf("expand: %v", f)
	}
	return p
}

// acceptLoopPlan is the same loop proved by a command: every review carries the
// accept and no verdict, so the sweep runs it and the loop can land a fix.
const acceptLoopPlan = `encounter: lp
repo: /repo
minions:
  - {id: w1, role: worker, worktree: w1}
  - {id: r1, role: reviewer, of: w1}
units:
  - id: A
    minion: w1
    paths: [a/**]
    goal: Do A.
    accept: "true"
loops:
  - {id: polish, reviewer: r1, fixer: w1, rounds: 2, focus: error handling,
     accept: go test ./a/..., paths: [a/**]}
`

func acceptLoop(t *testing.T) plan.Plan {
	t.Helper()
	p, f := plan.Decode([]byte(acceptLoopPlan))
	if len(f) > 0 {
		t.Fatalf("decode: %v", f)
	}
	if f := plan.Validate(p); len(f) > 0 {
		t.Fatalf("plan is not valid: %v", f)
	}
	p, f = plan.ExpandLoops(p)
	if len(f) > 0 {
		t.Fatalf("expand: %v", f)
	}
	return p
}

// A review whose command failed releases the next fix the way a FAIL verdict
// does. The fixer reads what the review found, so a rejected round advances the
// loop instead of stalling it.
func TestARejectedReviewReleasesTheNextFix(t *testing.T) {
	p := acceptLoop(t)
	st := &plan.State{Units: map[string]plan.UnitState{}}
	for _, u := range p.Units {
		st.Units[u.ID] = plan.UnitState{Status: "planned"}
	}
	st.Units["polish-review-1"] = plan.UnitState{Status: "done", Note: "accept: go test ./a/... ok"}
	st.Units["polish-fix-1"] = plan.UnitState{Status: "unproven", Note: "provisional"}
	st.Units["polish-review-2"] = plan.UnitState{Status: "rejected", Note: "accept failed: go test ./a/..."}

	ready := map[string]bool{}
	for _, u := range ReadyUnits("", p, st) {
		ready[u.ID] = true
	}
	if !ready["polish-fix-2"] {
		t.Fatalf("a rejected review must release the next fix, ready: %v", ready)
	}
	if ready["polish-review-3"] {
		t.Fatalf("the review after the fix must wait for it, ready: %v", ready)
	}
}

// A loop proved by its pass line still runs, but the fix its review judged can
// never land, because no command proved the review. Once that has happened the
// round names the plan edit, so the operator adds an accept instead of waiting
// for a merge that cannot come.
func TestPlanFixesNameTheLoopWhoseFixCannotLand(t *testing.T) {
	p := verdictLoop(t)
	st := &plan.State{Units: map[string]plan.UnitState{}}

	if fixes := PlanFixes(p, st, Digest{}); len(fixes) != 0 {
		t.Fatalf("a round that has not settled is not news: %v", fixes)
	}

	st.Units["polish-review-2"] = plan.UnitState{Status: "done", Note: "verdict: Merge verdict: PASS"}
	st.Units["polish-fix-1"] = plan.UnitState{Status: "unproven", Note: "provisional"}

	fixes := PlanFixes(p, st, Digest{})
	if len(fixes) != 1 {
		t.Fatalf("want one fix naming the loop, got %v", fixes)
	}
	if !strings.Contains(fixes[0], "loops[0].accept") || !strings.Contains(fixes[0], `"polish"`) {
		t.Fatalf("the fix should name the loop's accept field: %q", fixes[0])
	}
}
