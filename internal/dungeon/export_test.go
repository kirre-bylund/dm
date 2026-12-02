package dungeon

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"dm/internal/plan"
)

// TestExportWritesThePage proves the verb lands a self contained page beside
// the state, named in the output, and that the page reads the run.
func TestExportWritesThePage(t *testing.T) {
	dir := t.TempDir()
	planPath := filepath.Join(dir, ".dungeon", "plan.yaml")
	if err := os.MkdirAll(filepath.Dir(planPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(planPath, []byte(goodPlan), 0o644); err != nil {
		t.Fatal(err)
	}
	p, findings, err := plan.LoadPlan(planPath)
	if err != nil || len(findings) > 0 {
		t.Fatalf("fixture plan: %v %v", err, findings)
	}
	st := plan.State{Units: map[string]plan.UnitState{}, Minions: map[string]plan.MinionState{}}
	if err := st.SetUnit(p.Units[0].ID, "blocked", "needs a decision"); err != nil {
		t.Fatal(err)
	}
	if err := plan.SaveState(plan.StatePath(planPath), st); err != nil {
		t.Fatal(err)
	}

	code, stdout, stderr := runCLI("export", "--plan", planPath)
	if code != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	want := filepath.Join(filepath.Dir(planPath), "export.html")
	if !strings.Contains(stdout, want) {
		t.Fatalf("export did not name %s: %q", want, stdout)
	}
	page, err := os.ReadFile(want)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{p.Encounter, p.Units[0].ID, "needs a decision"} {
		if !strings.Contains(string(page), s) {
			t.Fatalf("the page does not carry %q", s)
		}
	}
}

// TestExportWritesStdout proves -o - is the page and nothing else, so a caller
// can pipe it.
func TestExportWritesStdout(t *testing.T) {
	planPath := writePlan(t, goodPlan)
	code, stdout, stderr := runCLI("export", "--plan", planPath, "-o", "-")
	if code != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	if !strings.HasPrefix(stdout, "<!doctype html>") {
		t.Fatalf("stdout is not the page: %q", stdout[:40])
	}
	if stderr != "" {
		t.Fatalf("a clean export wrote to stderr: %q", stderr)
	}
}

// TestExportRefusesABrokenPlan proves the verb reports the finding rather than
// writing half a record.
func TestExportRefusesABrokenPlan(t *testing.T) {
	planPath := writePlan(t, "encounter: broken\nunits:\n  - id: a\n    minion: nope\n")
	code, stdout, stderr := runCLI("export", "--plan", planPath, "-o", "-")
	if code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	if stdout != "" {
		t.Fatalf("a refused export wrote the page: %q", stdout)
	}
	if !strings.Contains(stderr, "findings") {
		t.Fatalf("stderr does not name the findings: %q", stderr)
	}
}

// TestExportRefusesOpenWithStdout proves one flag cannot silently do nothing.
func TestExportRefusesOpenWithStdout(t *testing.T) {
	planPath := writePlan(t, goodPlan)
	code, _, stderr := runCLI("export", "--plan", planPath, "-o", "-", "--open")
	if code != 2 {
		t.Fatalf("exit %d, want 2", code)
	}
	if !strings.Contains(stderr, "--open needs a file") {
		t.Fatalf("stderr does not explain the refusal: %q", stderr)
	}
}
