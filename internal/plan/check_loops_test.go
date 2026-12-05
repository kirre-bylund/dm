package plan

import (
	"strings"
	"testing"
)

// The advice outlives the edit. A review that already settled never promotes
// again, so a fix it stranded stays unproven whatever the loop's accept says
// now: the advisory reports the lost fix, and names it.
func TestLostFixAdvisoryPersists(t *testing.T) {
	t.Run("no accept and a lost fix reports", func(t *testing.T) {
		p := gateExpanded(t)
		st := plannedState(t, p)
		if err := st.SetUnit("polish-review-2", "done", "verdict: Merge verdict: PASS"); err != nil {
			t.Fatal(err)
		}
		if err := st.SetUnit("polish-fix-1", "unproven", "provisional"); err != nil {
			t.Fatal(err)
		}

		adv := LoopAdvisories(p, st)
		if len(adv) != 1 {
			t.Fatalf("want one advisory for the lost fix, got %v", adv)
		}
		if adv[0].Code != ALoopNoAccept || adv[0].Path != "loops[0].accept" {
			t.Fatalf("advisory should keep its code and anchor: %v", adv[0])
		}
		if !strings.Contains(adv[0].Message, `"polish"`) || !strings.Contains(adv[0].Message, "accept: <command>") {
			t.Fatalf("advisory should keep the advice to add accept: %v", adv[0])
		}
		if !strings.Contains(adv[0].Message, "polish-fix-1") || !strings.Contains(adv[0].Message, "by hand") {
			t.Fatalf("advisory should name the stranded fix and the hand recovery: %v", adv[0])
		}
	})

	t.Run("an accept and a lost fix still reports and names the fix", func(t *testing.T) {
		p := acceptExpanded(t)
		st := plannedState(t, p)
		if err := st.SetUnit("polish-review-2", "done", "accept: go test ./a/... ok"); err != nil {
			t.Fatal(err)
		}
		if err := st.SetUnit("polish-fix-1", "unproven", "provisional"); err != nil {
			t.Fatal(err)
		}

		adv := LoopAdvisories(p, st)
		if len(adv) != 1 {
			t.Fatalf("an accept does not recover the stranded fix, so it still reports: %v", adv)
		}
		if adv[0].Code != ALoopNoAccept || adv[0].Path != "loops[0].accept" {
			t.Fatalf("advisory should keep its code and anchor: %v", adv[0])
		}
		if !strings.Contains(adv[0].Message, "polish-fix-1") {
			t.Fatalf("advisory should name the stranded fix by id: %v", adv[0])
		}
		if !strings.Contains(adv[0].Message, "unproven") || !strings.Contains(adv[0].Message, "later rounds") {
			t.Fatalf("advisory should say the fix is unproven and the accept covers later rounds: %v", adv[0])
		}
	})

	t.Run("an accept with no lost fix reports nothing", func(t *testing.T) {
		p := acceptExpanded(t)
		st := plannedState(t, p)

		if adv := LoopAdvisories(p, st); len(adv) > 0 {
			t.Fatalf("nothing is stranded yet, so there is no news: %v", adv)
		}
	})
}
