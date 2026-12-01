package planview

// The link's view half: the row mark, the card row and the detail pane.

import (
	"path/filepath"
	"strings"
	"testing"

	"dm/internal/plan"
)

func TestViewMarksAndShowsALink(t *testing.T) {
	planPath := writePlan(t, statusPlan)
	state := filepath.Join(t.TempDir(), "state.json")
	st := plan.State{Encounter: "st", Units: map[string]plan.UnitState{}, Minions: map[string]plan.MinionState{}}
	if err := st.SetLink("A", "https://github.com/o/r/pull/42"); err != nil {
		t.Fatal(err)
	}
	if err := plan.SaveState(state, st); err != nil {
		t.Fatal(err)
	}

	m := newTestView(t, planPath, state)
	out := m.View()
	if !strings.Contains(out, "github.com/o/r/pull/42") {
		t.Fatalf("the card should show the link:\n%s", out)
	}
	if !strings.Contains(out, "↗") {
		t.Fatalf("the row should be marked:\n%s", out)
	}

	// The detail pane shows it under LINK as well.
	m = press(t, m, "d")
	if detail := m.View(); !strings.Contains(detail, "LINK") {
		t.Fatalf("the detail pane should name the link:\n%s", detail)
	}
}

func TestOpenRefusesANonHttpLink(t *testing.T) {
	if err := OpenURL("file:///etc/passwd"); err == nil {
		t.Fatal("openURL must refuse a file url")
	}
}
