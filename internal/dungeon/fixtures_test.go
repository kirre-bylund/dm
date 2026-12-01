package dungeon

// The plan fixtures the command tests share. They are the same shapes the plan
// package tests use, built through the plan package's own decoder: a fixture
// may not cross the package line, so this is a copy, not an import.

import (
	"os"
	"os/exec"
	"testing"

	"dm/internal/plan"
)

const goodPlan = `encounter: fix-auth-timeouts
repo: ~/src/api
base: main
concurrency: 3
minions:
  - {id: scout, role: scout}
  - {id: w1, role: worker, worktree: fix-auth-w1}
  - {id: w2, role: worker, worktree: fix-auth-w2}
  - {id: r1, role: reviewer, of: w1}
  - {id: r2, role: reviewer, of: w2}
units:
  - id: recon
    minion: scout
    goal: Where is the read timeout set? Cite file:line.
  - id: api-timeout
    minion: w1
    paths: [apps/api/**]
    deps: [recon]
    goal: Read timeout comes from config.Default. Make it injectable.
    accept: go test ./apps/api/...
  - id: web-timeout
    minion: w2
    paths: [apps/web/**]
    deps: [recon]
    goal: Send the injected timeout on every request.
    accept: bun test
  - {id: review-api, minion: r1, deps: [api-timeout]}
  - {id: review-web, minion: r2, deps: [web-timeout]}
`

func decodeOK(t *testing.T, src string) plan.Plan {
	t.Helper()
	p, f := plan.Decode([]byte(src))
	if len(f) > 0 {
		t.Fatalf("decode failed: %v", f)
	}
	return p
}

func wantCodes(t *testing.T, got []plan.Finding, want ...plan.Code) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", codes(got), want)
	}
	for i := range want {
		if got[i].Code != want[i] {
			t.Fatalf("got %v, want %v", codes(got), want)
		}
	}
}

func codes(fs []plan.Finding) []plan.Code {
	out := make([]plan.Code, 0, len(fs))
	for _, f := range fs {
		out = append(out, f.Code)
	}
	return out
}

// commitAll stages and commits everything in repo, with the test identity.
func commitAll(t *testing.T, repo, message string) {
	t.Helper()
	for _, args := range [][]string{{"add", "-A"}, {"commit", "-q", "-m", message}} {
		cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.com",
			"GIT_AUTHOR_DATE=2000-01-01T00:00:00 +0000",
			"GIT_COMMITTER_DATE=2000-01-01T00:00:00 +0000")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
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
