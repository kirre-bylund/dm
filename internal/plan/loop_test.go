package plan

import "testing"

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
