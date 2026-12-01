package planview

// The plan fixture the view tests draw. It is a copy: a fixture may not cross a
// package line.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"dm/internal/plan"
)

const statusPlan = `encounter: st
minions:
  - {id: w1, role: worker, worktree: wt1}
  - {id: r1, role: reviewer, of: w1}
units:
  - id: A
    minion: w1
    paths: [a/**]
    goal: first
  - id: B
    minion: w1
    paths: [b/**]
    deps: [A]
    goal: second
  - id: C
    minion: r1
    deps: [A, B]
    goal: third
`

func writePlan(t *testing.T, src string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "plan.yaml")
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// loopForestPlan is a loop shape the view tests draw.
const loopForestPlan = `encounter: lf
minions:
  - {id: w1, role: worker, worktree: wt1}
  - {id: r1, role: reviewer, of: w1}
units:
  - {id: A, minion: w1, paths: [a/**], goal: root}
loops:
  - {id: polish, reviewer: r1, fixer: w1, rounds: 2, focus: correctness,
     pass: "Merge verdict: PASS", paths: [a/**], deps: [A]}
`

func decodeOK(t *testing.T, src string) plan.Plan {
	t.Helper()
	p, f := plan.Decode([]byte(src))
	if len(f) > 0 {
		t.Fatalf("decode failed: %v", f)
	}
	return p
}

// writeEncounter writes a plan under a named encounter, the shape the picker
// test needs.
func writeEncounter(t *testing.T, path, name string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	src := strings.Replace(statusPlan, "encounter: st", "encounter: "+name, 1)
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
}
