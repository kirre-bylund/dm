package dungeon

// The view and fleet CLI cases. They drive the router (`view --once`, `fleet
// --json`) and the fake session, so they stay with the router; the model tests
// moved with the model.

import (
	"dm/internal/dispatch"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"dm/internal/fleet"
	"dm/internal/plan"
)

func TestViewPrintsOneFrameWhenPiped(t *testing.T) {
	plan := writePlan(t, statusPlan)
	state := filepath.Join(t.TempDir(), "state.json")
	code, stdout, stderr := runCLI("view", "--plan", plan, "--state", state)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	if !strings.Contains(stdout, "dungeon") || !strings.Contains(stdout, "space actions") {
		t.Fatalf("output:\n%s", stdout)
	}
}

func TestViewRefusesABrokenPlan(t *testing.T) {
	broken := strings.Replace(statusPlan, "    paths: [a/**]\n", "", 1)
	plan := writePlan(t, broken)
	code, _, stderr := runCLI("view", "--once", "--plan", plan)
	if code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	if !strings.Contains(stderr, "no usable plan") {
		t.Fatalf("stderr %q", stderr)
	}
}

func TestAttachRefusesAFileThatIsNotThere(t *testing.T) {
	plan := writePlan(t, statusPlan)
	state := filepath.Join(t.TempDir(), "state.json")
	code, _, _ := runCLI("attach", "A", "/nope/nothing.md", "--plan", plan, "--state", state)
	if code != 2 {
		t.Fatalf("exit %d, want 2", code)
	}
	if code, _, _ := runCLI("attach", "nope", plan, "--plan", plan, "--state", state); code != 2 {
		t.Fatalf("unknown unit: exit %d, want 2", code)
	}
}

func TestViewDetailFlagOpensTheLoopTimeline(t *testing.T) {
	plan := writePlan(t, loopForestPlan)
	state := filepath.Join(t.TempDir(), "state.json")
	code, stdout, stderr := runCLI("view", "--once", "--plan", plan, "--state", state, "--detail", "polish")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	for _, want := range []string{"polish  ", "current round:", "ROUNDS", "round 1"} {
		if !strings.Contains(stdout, want) {
			t.Fatalf("missing %q in:\n%s", want, stdout)
		}
	}
}

func TestFleetJSONIsStable(t *testing.T) {
	t.Chdir(t.TempDir())
	code, first, stderr := runCLI("fleet", "--json")
	if code != 0 {
		t.Fatalf("fleet --json exit %d, stderr %q", code, stderr)
	}
	code, second, _ := runCLI("fleet", "--json")
	if code != 0 {
		t.Fatalf("fleet --json second exit %d", code)
	}
	if first != second {
		t.Fatalf("fleet JSON changed between runs:\n%s\n---\n%s", first, second)
	}
	for _, want := range []string{`"encounters": []`, `"rows": []`, `"worktrunk"`, `"hunk"`} {
		if !strings.Contains(first, want) {
			t.Fatalf("missing %q in JSON:\n%s", want, first)
		}
	}
}

// Focus jumps to the lane under the run's derived name, not the plan's id.
func TestFocusUsesTheDerivedAgentName(t *testing.T) {
	writePlan(t, statusPlan)
	state := filepath.Join(t.TempDir(), "state.json")
	st := plan.State{
		Encounter: "st",
		Token:     "7f",
		Units:     map[string]plan.UnitState{},
		Minions:   map[string]plan.MinionState{},
	}
	if err := st.SetUnit("A", "working", ""); err != nil {
		t.Fatal(err)
	}
	if err := plan.SaveState(state, st); err != nil {
		t.Fatal(err)
	}
	log := fakeDM(t, "w1-7f:working\n")

	// The focus action resolves the derived name through the fleet; the same
	// call the view makes is made here, so the guarantee stays pinned.
	if err := dispatch.FocusLane(t.Context(), fleet.New(), st.AgentName("w1"), ""); err != nil {
		t.Fatalf("focus: %v", err)
	}
	calls, _ := os.ReadFile(log)
	if !strings.Contains(string(calls), `"action":"focus","target":"w9:p2"`) {
		t.Fatalf("focus must use the derived name:\n%s", calls)
	}
}

func TestFleetViewWithoutEncountersOrBackend(t *testing.T) {
	// The frame with no encounters is a model case: the planview fleet view
	// test covers it. This half pins the verb, which is the router.
	t.Chdir(t.TempDir())
	code, stdout, stderr := runCLI("fleet", "--once", "--mux", "no-such-mux", "--width", "100", "--height", "24")
	if code != 0 {
		t.Fatalf("fleet --once exit %d, stderr %q", code, stderr)
	}
	if !strings.Contains(stdout, "no encounters under .dungeon") {
		t.Fatalf("fleet --once should render a clear empty line, got:\n%s", stdout)
	}
}
