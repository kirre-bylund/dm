package plan

import (
	"strings"
	"testing"
)

// gatePlan is a two round loop. The generated reviews carry the pass line as
// their verdict and no accept command, so a test that wants a proven review
// must give it one.
const gatePlan = `encounter: gate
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

// gateExpanded loads gatePlan and expands its loop.
func gateExpanded(t *testing.T) Plan {
	t.Helper()
	p := decodeOK(t, gatePlan)
	if f := Validate(p); len(f) > 0 {
		t.Fatalf("plan is not valid: %v", f)
	}
	p, f := ExpandLoops(p)
	if len(f) > 0 {
		t.Fatalf("expand: %v", f)
	}
	return p
}

// giveAccept turns one generated review into a review proven by a command: it
// carries the accept and drops the verdict, which a unit cannot set beside it.
func giveAccept(p Plan, id string) {
	for i, u := range p.Units {
		if u.ID != id {
			continue
		}
		p.Units[i].Verdict = ""
		p.Units[i].Accept = "go test ./a/..."
	}
}

// A fix lands only on a command. A review promotes the fix it judged only when
// that review settled by running its own accept: a verdict line is a sentence,
// a FAIL proves nothing, and a fix that is already done is left alone.
func TestPromoteLoopFixNeedsAnAccept(t *testing.T) {
	for _, tc := range []struct {
		name     string
		review   string
		accept   bool   // the review carries an accept command
		settled  string // the review's status in the state
		fix      string // polish-fix-1 before the call
		fixNote  string
		want     string // polish-fix-1 after the call
		wantNote string
	}{
		{
			name:     "a verdict-only review promotes nothing",
			review:   "polish-review-2",
			settled:  "done",
			fix:      "unproven",
			fixNote:  "provisional",
			want:     "unproven",
			wantNote: "provisional",
		},
		{
			name:     "an accept review promotes its fix",
			review:   "polish-review-2",
			accept:   true,
			settled:  "done",
			fix:      "unproven",
			fixNote:  "provisional",
			want:     "done",
			wantNote: "proved by polish-review-2",
		},
		{
			name:     "a FAIL promotes nothing",
			review:   "polish-review-2",
			accept:   true,
			settled:  "failed",
			fix:      "unproven",
			fixNote:  "provisional",
			want:     "unproven",
			wantNote: "provisional",
		},
		{
			name:     "a fix that is already done is left alone",
			review:   "polish-review-2",
			accept:   true,
			settled:  "done",
			fix:      "done",
			fixNote:  "proved by polish-review-1",
			want:     "done",
			wantNote: "proved by polish-review-1",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := gateExpanded(t)
			if tc.accept {
				giveAccept(p, tc.review)
			}
			st := &State{Units: map[string]UnitState{}, Minions: map[string]MinionState{}}
			for _, u := range p.Units {
				if err := st.SetUnit(u.ID, "planned", ""); err != nil {
					t.Fatal(err)
				}
			}
			if err := st.SetUnit(tc.review, tc.settled, ""); err != nil {
				t.Fatal(err)
			}
			if err := st.SetUnit("polish-fix-1", tc.fix, tc.fixNote); err != nil {
				t.Fatal(err)
			}

			PromoteLoopFix(p, st, tc.review)

			if got := st.UnitStatus("polish-fix-1"); got != tc.want {
				t.Fatalf("polish-fix-1 is %q, want %q", got, tc.want)
			}
			if got := st.Units["polish-fix-1"].Note; got != tc.wantNote {
				t.Fatalf("polish-fix-1 note %q, want %q", got, tc.wantNote)
			}
		})
	}
}

// acceptPlan is gatePlan with the loop proved by a command instead of its pass
// line: each review carries the accept and no verdict, so the sweep runs it.
const acceptPlan = `encounter: gate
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
     accept: "go test ./a/...", paths: [a/**]}
`

// acceptExpanded loads acceptPlan and expands its loop.
func acceptExpanded(t *testing.T) Plan {
	t.Helper()
	p := decodeOK(t, acceptPlan)
	if f := Validate(p); len(f) > 0 {
		t.Fatalf("plan is not valid: %v", f)
	}
	p, f := ExpandLoops(p)
	if len(f) > 0 {
		t.Fatalf("expand: %v", f)
	}
	return p
}

// plannedState is a state where every unit of p is still planned.
func plannedState(t *testing.T, p Plan) *State {
	t.Helper()
	st := &State{Units: map[string]UnitState{}, Minions: map[string]MinionState{}}
	for _, u := range p.Units {
		if err := st.SetUnit(u.ID, "planned", ""); err != nil {
			t.Fatal(err)
		}
	}
	return st
}

// A loop declares its own accept, so its review settles by a command the sweep
// ran and the fix it judged can still land. A loop with no accept keeps the
// verdict line, and its fixes cannot land: the advice names it.
func TestLoopAcceptPromotesItsFix(t *testing.T) {
	t.Run("a loop with an accept proves its reviews by command", func(t *testing.T) {
		p := acceptExpanded(t)
		for _, u := range p.Units {
			if u.Kind != "review" {
				continue
			}
			if u.Accept != "go test ./a/..." || u.Verdict != "" {
				t.Fatalf("%s carries accept %q and verdict %q, want the accept alone", u.ID, u.Accept, u.Verdict)
			}
			if strings.Contains(u.Goal, "pass line") {
				t.Fatalf("%s still tells the reviewer to write a pass line: %q", u.ID, u.Goal)
			}
		}
	})

	t.Run("a passing accept promotes the fix it judged", func(t *testing.T) {
		p := acceptExpanded(t)
		st := plannedState(t, p)
		if err := st.SetUnit("polish-review-2", "done", "accept: go test ./a/... ok"); err != nil {
			t.Fatal(err)
		}
		if err := st.SetUnit("polish-fix-1", "unproven", "provisional"); err != nil {
			t.Fatal(err)
		}

		PromoteLoopFix(p, st, "polish-review-2")

		if got := st.UnitStatus("polish-fix-1"); got != "done" {
			t.Fatalf("polish-fix-1 is %q, want done: a passing accept proves the fix it judged", got)
		}
		if got := st.Units["polish-fix-1"].Note; got != "proved by polish-review-2" {
			t.Fatalf("polish-fix-1 note %q", got)
		}
	})

	t.Run("a failing accept releases the next fix", func(t *testing.T) {
		p := acceptExpanded(t)
		st := plannedState(t, p)
		if err := st.SetUnit("polish-review-2", "rejected", "accept failed: go test ./a/..."); err != nil {
			t.Fatal(err)
		}
		if err := st.SetUnit("polish-fix-1", "unproven", "provisional"); err != nil {
			t.Fatal(err)
		}

		PromoteLoopFix(p, st, "polish-review-2")

		if got := st.UnitStatus("polish-fix-1"); got != "unproven" {
			t.Fatalf("polish-fix-1 is %q, want unproven: a command that failed proved nothing", got)
		}
		fix, ok := FindUnit(p, "polish-fix-2")
		if !ok || len(fix.Deps) != 1 || fix.Deps[0].Unit != "polish-review-2" {
			t.Fatalf("fix-2 should follow review-2: %+v", fix)
		}
		if !DepSatisfied("", p, st, fix.Deps[0]) {
			t.Fatalf("a rejected review must release the next fix, the way a FAIL verdict does")
		}
	})

	t.Run("a loop with no accept keeps its verdict reviews and is named", func(t *testing.T) {
		p := gateExpanded(t)
		for _, u := range p.Units {
			if u.Kind != "review" {
				continue
			}
			if u.Verdict != "Merge verdict: PASS" || u.Accept != "" {
				t.Fatalf("%s carries verdict %q and accept %q, want the verdict alone", u.ID, u.Verdict, u.Accept)
			}
		}

		st := plannedState(t, p)
		if adv := LoopAdvisories(p, st); len(adv) > 0 {
			t.Fatalf("a loop that has not lost a fix yet is not news: %v", adv)
		}
		if err := st.SetUnit("polish-review-2", "done", "verdict: Merge verdict: PASS"); err != nil {
			t.Fatal(err)
		}
		if err := st.SetUnit("polish-fix-1", "unproven", "provisional"); err != nil {
			t.Fatal(err)
		}

		adv := LoopAdvisories(p, st)
		if len(adv) != 1 {
			t.Fatalf("want one advisory naming the loop, got %v", adv)
		}
		if adv[0].Code != ALoopNoAccept {
			t.Fatalf("advisory code %q, want %q", adv[0].Code, ALoopNoAccept)
		}
		if adv[0].Path != "loops[0].accept" || !strings.Contains(adv[0].Message, `"polish"`) {
			t.Fatalf("the advisory should point at the loop's accept: %v", adv[0])
		}
	})
}
