package plan

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// One unit of each proof: a recon with neither an accept nor a verdict, a
// worker proved by its accept, a reviewer proved by its verdict line.
const neverSettlesPlan = `encounter: plan-gate-advisory
repo: ~/src/api
minions:
  - {id: scout, role: scout}
  - {id: w1, role: worker, worktree: gate-w1}
  - {id: r1, role: reviewer, of: w1}
units:
  - id: recon
    minion: scout
    goal: Where is the read timeout set? Cite file:line.
  - id: api-timeout
    minion: w1
    paths: [apps/api/**]
    goal: Make the read timeout injectable.
    accept: go test ./apps/api/...
  - id: review-api
    minion: r1
    deps: [api-timeout]
    verdict: "Verdict: PASS"
`

// A unit with no accept and no verdict settles unproven whatever its lane said,
// and the state never changes after that, so check names it and names the exit.
// The advice must not refuse the plan: the encounter still runs, and the parent
// closes the unit by hand once it has read the report.
func TestCheckUnitWarnsAUnitThatCanNeverSettle(t *testing.T) {
	p := decodeOK(t, neverSettlesPlan)

	// The reviewer's verdict arms A_VERDICT_NO_ACCEPT too, and that is the
	// other test's subject: this one reads its own advice out of the list.
	adv := Advisories(p)
	var never []Finding
	for _, f := range adv {
		if f.Code == ANeverSettles {
			never = append(never, f)
		}
	}
	if len(never) != 1 {
		t.Fatalf("want one A_NEVER_SETTLES, for recon alone, got %v", adv)
	}
	f := never[0]
	if !strings.Contains(f.Message, `"recon"`) {
		t.Fatalf("advisory should name the unit that can never settle: %v", f)
	}
	if !strings.Contains(f.Message, "no accept command and no verdict") {
		t.Fatalf("advisory should give the reason: %v", f)
	}
	if !strings.Contains(f.Message, "dm plan set unit recon canceled") {
		t.Fatalf("advisory should name the exit that closes the unit: %v", f)
	}
	// Advice: check prints it and does not refuse, so the exit code stays 0.
	if !f.Advice() || Refuses(adv) {
		t.Fatalf("the finding must be advice, not a refusal: %v", f)
	}

	// Advice, not a violation: no E_ code, and the plan still loads and runs.
	for _, f := range Validate(p) {
		if !f.Advice() {
			t.Fatalf("the plan must validate, got %v", f)
		}
	}
	path := filepath.Join(t.TempDir(), "plan.yaml")
	if err := os.WriteFile(path, []byte(neverSettlesPlan), 0o644); err != nil {
		t.Fatal(err)
	}
	loaded, findings, err := LoadPlan(path)
	if err != nil {
		t.Fatalf("LoadPlan: %v", err)
	}
	if len(findings) > 0 {
		t.Fatalf("advice must not refuse the plan: %v", findings)
	}
	if _, ok := FindUnit(loaded, "recon"); !ok {
		t.Fatalf("the plan should load its units, got %d", len(loaded.Units))
	}
}

// A reviewer proved by a written line, and a worker proved by its accept. The
// verdict is legal, so this plan validates; the advice is what check adds.
const verdictNoCommandPlan = `encounter: plan-gate-advisory
repo: ~/src/api
minions:
  - {id: w1, role: worker, worktree: gate-w1}
  - {id: r1, role: reviewer, of: w1}
units:
  - id: api-timeout
    minion: w1
    paths: [apps/api/**]
    goal: Make the read timeout injectable.
    accept: go test ./apps/api/...
  - id: review-api
    minion: r1
    deps: [api-timeout]
    verdict: "Verdict: PASS"
`

// A verdict settles a unit on a line the reviewer writes, so no command proves
// it. Where the review has something to run, the schema's legal proof is an
// accept: a reviewer with an accept and no verdict validates today and the
// sweep runs the command in the fixer's worktree. check names the trade on the
// unit that settles on a line, and refuses nothing.
func TestAdvisoriesWarnAVerdictWithNoCommand(t *testing.T) {
	t.Run("a verdict and no accept is advised", func(t *testing.T) {
		p := decodeOK(t, verdictNoCommandPlan)

		adv := Advisories(p)
		if len(adv) != 1 {
			t.Fatalf("want one advisory, for review-api alone, got %v", adv)
		}
		if adv[0].Code != AVerdictNoAccept {
			t.Fatalf("advisory code %q, want %q", adv[0].Code, AVerdictNoAccept)
		}
		if !strings.Contains(adv[0].Message, `"review-api"`) {
			t.Fatalf("advisory should name the unit that settles on a line: %v", adv[0])
		}
		if !strings.Contains(adv[0].Message, "accept: <cmd>") {
			t.Fatalf("advisory should name the legal proof: %v", adv[0])
		}
		// Advice: check prints it and does not refuse, so the exit code stays 0.
		if !adv[0].Advice() || Refuses(adv) {
			t.Fatalf("the finding must be advice, not a refusal: %v", adv[0])
		}

		// The verdict itself is legal: nothing refuses the plan the advice is about.
		if f := Validate(p); len(f) != 0 {
			t.Fatalf("the plan must validate, got %v", f)
		}
	})

	t.Run("an accept and no verdict is silent", func(t *testing.T) {
		p := decodeOK(t, strings.Replace(verdictNoCommandPlan,
			`    verdict: "Verdict: PASS"`, "    accept: go test ./apps/api/...", 1))
		if adv := Advisories(p); len(adv) != 0 {
			t.Fatalf("a reviewer proved by a command needs no advice, got %v", adv)
		}
		if f := Validate(p); len(f) != 0 {
			t.Fatalf("a reviewer with an accept must validate, got %v", f)
		}
	})

	t.Run("a worker with an accept is silent", func(t *testing.T) {
		p := decodeOK(t, `encounter: plan-gate-advisory
repo: ~/src/api
minions:
  - {id: w1, role: worker, worktree: gate-w1}
units:
  - id: api-timeout
    minion: w1
    paths: [apps/api/**]
    goal: Make the read timeout injectable.
    accept: go test ./apps/api/...
`)
		if adv := Advisories(p); len(adv) != 0 {
			t.Fatalf("a worker proved by its accept needs no advice, got %v", adv)
		}
	})
}
