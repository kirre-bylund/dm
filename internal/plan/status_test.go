package plan

import "testing"

// setStatus is one unit's status in a test state, with no note.
func setStatus(t *testing.T, st *State, id, status string) {
	t.Helper()
	if err := st.SetUnit(id, status, ""); err != nil {
		t.Fatalf("%s: %v", id, err)
	}
}

// polishLoop is the loop's row in the snapshot the status command builds.
func polishLoop(t *testing.T, p Plan, st *State) LoopRow {
	t.Helper()
	for _, l := range buildLoopRows("", p, st) {
		if l.ID == "polish" {
			return l
		}
	}
	t.Fatal("no polish loop row")
	return LoopRow{}
}

// allRejected settles every round of the loop with one status, so the final
// review carries it too: review N-1 is rejected, fix N-1 is provisional, and
// the loop has nowhere left to go.
func allRejected(t *testing.T, p Plan, status string) *State {
	t.Helper()
	st := plannedState(t, p)
	for _, u := range p.Units {
		if u.Loop != "polish" {
			continue
		}
		if u.Kind == "fix" {
			if err := st.SetUnit(u.ID, "unproven", "provisional"); err != nil {
				t.Fatal(err)
			}
			continue
		}
		setStatus(t, st, u.ID, status)
	}
	return st
}

// A rejected review advances the loop exactly as a failed one does. The review
// ran its gate and the gate said no, so the round has had its say: the loop is
// on the next round, and a rejected final review reads "failed", not a
// "waiting" that nothing will ever release.
func TestLoopRejectedRoundAdvances(t *testing.T) {
	t.Run("a rejected review advances the round", func(t *testing.T) {
		round := func(status string) int {
			p := acceptExpanded(t)
			st := plannedState(t, p)
			setStatus(t, st, "polish-review-1", status)
			if err := st.SetUnit("polish-fix-1", "unproven", "provisional"); err != nil {
				t.Fatal(err)
			}
			setStatus(t, st, "polish-review-2", "working")
			return polishLoop(t, p, st).Round
		}

		rejected, failed := round("rejected"), round("failed")
		if rejected != failed {
			t.Fatalf("a rejected round is round %d, a failed round is round %d: the loop must move on either way", rejected, failed)
		}
		if rejected != 2 {
			t.Fatalf("rejected round is round %d, want 2: the rejected round has had its say", rejected)
		}
	})

	t.Run("a rejected final review reads failed", func(t *testing.T) {
		p := acceptExpanded(t)

		rejected := polishLoop(t, p, allRejected(t, p, "rejected")).State
		failed := polishLoop(t, p, allRejected(t, p, "failed")).State
		if rejected != failed {
			t.Fatalf("rejected final review reads %q, failed reads %q: both refuse the loop", rejected, failed)
		}
		if rejected != "failed" {
			t.Fatalf("rejected final review reads %q, want failed: waiting would say something is coming", rejected)
		}

		// The case proves the final review, so name it: the last unit of the
		// loop is the review that judges the last fix.
		units := polishLoop(t, p, allRejected(t, p, "rejected")).Units
		last := units[len(units)-1]
		if u, ok := FindUnit(p, last); !ok || u.Kind != "review" {
			t.Fatalf("last loop unit %s is not the final review", last)
		}
	})
}
