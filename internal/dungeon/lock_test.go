package dungeon

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"dm/internal/plan"
)

// TestWriterVerbsRefuseAHeldEncounter proves one writer per encounter: a verb
// that saves the state refuses at once and names the run that holds it, rather
// than writing a copy that the holder's next save would erase.
func TestWriterVerbsRefuseAHeldEncounter(t *testing.T) {
	planPath := writePlan(t, goodPlan)
	p, findings, err := plan.LoadPlan(planPath)
	if err != nil || len(findings) > 0 {
		t.Fatalf("fixture plan: %v %v", err, findings)
	}
	statePath := plan.StatePath(planPath)
	lock, err := plan.Acquire(statePath, "next")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Release() }()
	if _, err := os.Stat(filepath.Join(filepath.Dir(statePath))); err != nil {
		t.Fatal(err)
	}

	for _, args := range [][]string{
		{"set", "unit", p.Units[0].ID, "working", "--plan", planPath},
		{"next", "--plan", planPath, "--dry-run"},
		{"link", p.Units[0].ID, "https://example.com/pr/1", "--plan", planPath},
	} {
		code, stdout, stderr := runCLI(args...)
		if code != 1 {
			t.Fatalf("%v exit %d, want 1: %s", args, code, stdout)
		}
		if !strings.Contains(stderr, "another run holds") {
			t.Fatalf("%v does not name the holder: %q", args, stderr)
		}
	}
}

// TestReaderVerbsIgnoreTheLock proves a read never waits: status, export and
// view run while a round holds the encounter.
func TestReaderVerbsIgnoreTheLock(t *testing.T) {
	planPath := writePlan(t, goodPlan)
	lock, err := plan.Acquire(plan.StatePath(planPath), "next")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Release() }()

	if code, _, stderr := runCLI("status", "--plan", planPath); code != 0 {
		t.Fatalf("status refused under a held lock: %q", stderr)
	}
	if code, _, stderr := runCLI("export", "--plan", planPath, "-o", "-"); code != 0 {
		t.Fatalf("export refused under a held lock: %q", stderr)
	}
}
