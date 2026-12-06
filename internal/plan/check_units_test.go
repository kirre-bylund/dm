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

	adv := Advisories(p)
	if len(adv) != 1 {
		t.Fatalf("want one advisory, for recon alone, got %v", adv)
	}
	if adv[0].Code != ANeverSettles {
		t.Fatalf("advisory code %q, want %q", adv[0].Code, ANeverSettles)
	}
	if !strings.Contains(adv[0].Message, `"recon"`) {
		t.Fatalf("advisory should name the unit that can never settle: %v", adv[0])
	}
	if !strings.Contains(adv[0].Message, "no accept command and no verdict") {
		t.Fatalf("advisory should give the reason: %v", adv[0])
	}
	if !strings.Contains(adv[0].Message, "dm plan set unit recon canceled") {
		t.Fatalf("advisory should name the exit that closes the unit: %v", adv[0])
	}
	// Advice: check prints it and does not refuse, so the exit code stays 0.
	if !adv[0].Advice() || Refuses(adv) {
		t.Fatalf("the finding must be advice, not a refusal: %v", adv[0])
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
