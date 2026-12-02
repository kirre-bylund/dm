package dungeon

// The view and fleet CLI cases. They drive the router (`view --once`, `fleet
// --json`) and the fake session, so they stay with the router; the model tests
// moved with the model.

import (
	"dm/internal/dispatch"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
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

// fleetRepo writes one encounter under root/.dungeon/<name>, with a working unit
// so a running-only aggregate keeps it. The plan names root as its repo, so the
// row carries a repo label a test can look for.
func fleetRepo(t *testing.T, root, name, unit string) string {
	t.Helper()
	dir := filepath.Join(root, ".dungeon", name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	src := fmt.Sprintf("encounter: %s\nrepo: %s\nminions:\n  - {id: w1, role: worker, worktree: wt1}\nunits:\n  - {id: %s, minion: w1, paths: [a/**], goal: do it}\n", name, root, unit)
	if err := os.WriteFile(filepath.Join(dir, "plan.yaml"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	st := plan.State{
		Encounter: name,
		Units:     map[string]plan.UnitState{unit: {Status: "working", At: "2026-01-01T10:00:00Z"}},
		Minions:   map[string]plan.MinionState{"w1": {Status: "spawned", At: "2026-01-01T10:00:00Z"}},
	}
	if err := plan.SaveState(filepath.Join(dir, "state.json"), st); err != nil {
		t.Fatal(err)
	}
	return root
}

// fleetNoTools hides wt and hunk, so the frame is the model's own facts and the
// test never waits on a program this suite does not own.
func fleetNoTools(t *testing.T) {
	t.Helper()
	t.Setenv("PATH", t.TempDir())
}

// --all reads the session's repos, not the cwd: two checkouts in the session
// are two encounters with two repo labels, and the plan in the working directory
// stays out of the frame.
func TestFleetAllReadsTheSessionsRepos(t *testing.T) {
	cwd := t.TempDir()
	t.Chdir(cwd)
	fleetRepo(t, cwd, "cwd-plan", "cwd-unit")
	alpha := filepath.Join(t.TempDir(), "repo-alpha")
	beta := filepath.Join(t.TempDir(), "repo-beta")
	fleetRepo(t, alpha, "alpha-plan", "alpha-unit")
	fleetRepo(t, beta, "beta-plan", "beta-unit")
	fleetNoTools(t)

	p := newPeer(t, "")
	p.on("list", map[string]any{"snapshot": map[string]any{
		"all": []map[string]any{
			{"id": "p1", "root": alpha},
			{"id": "p2", "root": beta},
			{"id": "p3", "root": alpha},
		},
	}}, "")

	code, stdout, stderr := runCLI("fleet", "--all", "--once", "--width", "140", "--height", "40")
	if code != 0 {
		t.Fatalf("fleet --all exit %d, stderr %q", code, stderr)
	}
	for _, want := range []string{"alpha-unit", "beta-unit", "repo-alpha", "repo-beta", "2 repos"} {
		if !strings.Contains(stdout, want) {
			t.Fatalf("missing %q in:\n%s", want, stdout)
		}
	}
	if strings.Contains(stdout, "cwd-unit") {
		t.Fatalf("--all must not fall back to the cwd's plan:\n%s", stdout)
	}
}

// A roots read that fails shows no plans, not the cwd's, and says why once.
func TestFleetAllRootsFailureShowsNoPlans(t *testing.T) {
	cwd := t.TempDir()
	t.Chdir(cwd)
	fleetRepo(t, cwd, "cwd-plan", "cwd-unit")
	fleetNoTools(t)

	p := newPeer(t, "")
	p.on("list", nil, "no session")

	code, stdout, stderr := runCLI("fleet", "--all", "--once", "--width", "120", "--height", "30")
	if code != 0 {
		t.Fatalf("fleet --all exit %d, stderr %q", code, stderr)
	}
	if !strings.Contains(stdout, "no encounters under .dungeon") {
		t.Fatalf("a failed roots read must show no plans:\n%s", stdout)
	}
	if strings.Contains(stdout, "cwd-unit") {
		t.Fatalf("a failed roots read must not fall back to the cwd:\n%s", stdout)
	}
	if !strings.Contains(stderr, "cannot read the session's repos") {
		t.Fatalf("stderr %q must name the failure", stderr)
	}
}

// A failed roots read answers an empty slice, not nil: nil is the model's
// default, which reads the cwd, and that is the fallback --all must not make.
func TestFleetRootsAnswersEmptyNotNilOnFailure(t *testing.T) {
	newPeer(t, "").on("list", nil, "no session")
	roots := fleetRoots(t.Context(), "", io.Discard)()
	if roots == nil {
		t.Fatal("a failed roots read must be an empty slice, not nil")
	}
	if len(roots) != 0 {
		t.Fatalf("roots %v, want none", roots)
	}
}

// The live loop reads the roots from a goroutine per refresh and keeps no
// pending guard, so a scan that outlives the interval overlaps the next one. The
// closure dedupes its notice, and that memory must be guarded: eight overlapping
// failing reads, under -race, is the shape the loop makes.
func TestFleetRootsIsSafeToCallFromEveryRefreshTick(t *testing.T) {
	newPeer(t, "").on("list", nil, "no session")
	roots := fleetRoots(t.Context(), "", io.Discard)

	const ticks = 8
	answers := make([][]string, ticks)
	var wg sync.WaitGroup
	for i := range answers {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			answers[i] = roots()
		}(i)
	}
	wg.Wait()

	for i, got := range answers {
		if got == nil {
			t.Fatalf("tick %d answered nil, want an empty slice", i)
		}
		if len(got) != 0 {
			t.Fatalf("tick %d answered %v, want no roots", i, got)
		}
	}
}
