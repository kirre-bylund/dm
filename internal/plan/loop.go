package plan

import (
	"fmt"
	"reflect"
	"strconv"
	"strings"
)

// A loop is a review and fix cycle. The plan declares it once; ExpandLoops
// turns it into ordinary units, so every command sees the same unit list and
// the scheduler needs no special case for rounds.
//
// The shape: rounds N produce N fixes and N+1 reviews. Review 1 triages, then
// each fix is judged by the review after it, so the last fix is judged too.
//
// A review unit is proved by one of two things, as the loop declares it. With
// `pass` it is proved by its verdict line: the pass line is done, anything else
// is failed. With `accept` it carries that command and no verdict, so the sweep
// runs it and the unit settles done or rejected exactly like any other gated
// unit. Either way a review that did not pass advances the loop, because a
// failed dep satisfies the next unit, and so does a rejected review. A done
// review stops the loop: StopLoopAfter cancels that round's fix and every later
// round.
//
// A fix unit is provisional and carries no accept command. It settles unproven,
// which proves only that the fixer stopped, and a provisional unproven dep
// releases the next review. The review is the judge, not a shell command.
func ExpandLoops(p Plan) (Plan, []Finding) {
	var f []Finding
	byID := map[string]Unit{}
	for _, u := range p.Units {
		byID[u.ID] = u
	}
	units := append([]Unit(nil), p.Units...)

	add := func(li int, want Unit) {
		if have, ok := byID[want.ID]; ok {
			// Idempotent: the same loop expanded twice must not double a unit.
			if !reflect.DeepEqual(have, want) {
				f = append(f, Finding{
					EDuplicateID, fmt.Sprintf("loops[%d].id", li),
					fmt.Sprintf("unit %q already exists and is not this loop's unit", want.ID),
				})
			}
			return
		}
		units = append(units, want)
		byID[want.ID] = want
	}

	for li, l := range p.Loops {
		for round := 1; round <= l.Rounds; round++ {
			add(li, loopReview(l, round))
			add(li, loopFix(l, round))
		}
		// No writer's output goes unjudged: the last fix gets a review too.
		add(li, loopReview(l, l.Rounds+1))
	}
	p.Units = units
	return p, f
}

// localDeps makes a loop's deps local: a loop is one plan, so it cannot reach
// another plan's unit.
func localDeps(ids []string) []Dep {
	out := make([]Dep, len(ids))
	for i, id := range ids {
		out[i] = Dep{Unit: id}
	}
	return out
}

// loopReview is the unit where the reviewer judges one round. The loop proves
// it by its accept command when it declares one, and by its pass line
// otherwise: a unit carries one proof, never both.
func loopReview(l Loop, round int) Unit {
	goal := strings.TrimSpace(l.ReviewGoal)
	if goal == "" {
		goal = fmt.Sprintf("Adversarial review of round %d of loop %s. Focus: %s. You are a hostile senior reviewer whose goal is to break the change. Assume the happy path works. Hunt edge cases, race conditions, malicious inputs, leaks and silent failures. Ignore style unless it breaks correctness or security. Give every finding a concrete counter-example or a minimal repro the fixer can run. %s", round, l.ID, strings.TrimSpace(l.Focus), loopProof(l))
	}
	u := Unit{
		ID:     fmt.Sprintf("%s-review-%d", l.ID, round),
		Minion: l.Reviewer,
		Goal:   goal,
		Loop:   l.ID,
		Round:  round,
		Kind:   "review",
	}
	if accept := strings.TrimSpace(l.Accept); accept != "" {
		u.Accept = accept
	} else {
		u.Verdict = l.Pass
	}
	if round == 1 {
		// The first review may wait on declared work, so the loop does not
		// review a unit that has not landed yet.
		u.Deps = localDeps(l.Deps)
	} else {
		u.Deps = localDeps([]string{fmt.Sprintf("%s-fix-%d", l.ID, round-1)})
	}
	return u
}

// loopProof is the sentence that tells the reviewer what proves its round.
func loopProof(l Loop) string {
	if strings.TrimSpace(l.Accept) != "" {
		return "This review is proved by its accept command, which the sweep runs in this worktree, so a line in the report proves nothing. Write the findings and stop."
	}
	return "Write the pass line only when the findings list is empty: a pass with findings is a bug."
}

// loopFix is the unit where the fixer applies one review's findings. Its goal
// names the review report, which the brief also lists by absolute path.
func loopFix(l Loop, round int) Unit {
	reviewID := fmt.Sprintf("%s-review-%d", l.ID, round)
	goal := strings.TrimSpace(l.FixGoal)
	if goal == "" {
		goal = fmt.Sprintf("Fix what review %s found. Read its report: it is listed under \"reports from deps\".", reviewID)
	}
	return Unit{
		ID:          fmt.Sprintf("%s-fix-%d", l.ID, round),
		Minion:      l.Fixer,
		Paths:       append([]string(nil), l.Paths...),
		Deps:        localDeps([]string{reviewID}),
		Goal:        goal,
		Provisional: true,
		Loop:        l.ID,
		Round:       round,
		Kind:        "fix",
	}
}

// PromoteLoopFix marks the fix a passing review just judged as done. A
// provisional fix settles unproven, and land merges only done units, so without
// this promotion the fixer's branch would never land. Review N judges fix N-1,
// so that is the fix it promotes, and only while that fix is unproven. A FAIL
// promotes nothing.
//
// A review promotes only when it settled by running its own accept command: a
// verdict line is a sentence a lane writes, not proof that anything ran. So the
// review must be done in the state and carry an accept. A verdict-only review
// promotes nothing, which is why a loop that declares no accept hands out
// reviews whose fixes never land. LoopAdvisories names such a loop.
func PromoteLoopFix(p Plan, st *State, unitID string) {
	loopID, round, kind, ok := parseLoopUnit(p, unitID)
	if !ok || kind != "review" || round < 2 {
		return
	}
	review, ok := FindUnit(p, unitID)
	if !ok || review.Accept == "" || st.UnitStatus(unitID) != "done" {
		return
	}
	fixID := fmt.Sprintf("%s-fix-%d", loopID, round-1)
	u, ok := FindUnit(p, fixID)
	if !ok || !u.Provisional {
		return
	}
	if st.UnitStatus(fixID) != "unproven" {
		return
	}
	st.recordStatus(fixID, "done", "proved by "+unitID)
}

// StopLoopAfter cancels the planned units of the same loop that a passing
// review made pointless: its own round's fix, and every later round. It acts
// only on a review unit: a fixer finishing proves nothing about satisfaction.
func StopLoopAfter(p Plan, st *State, unitID string) {
	loopID, reviewRound, kind, ok := parseLoopUnit(p, unitID)
	if !ok || kind != "review" {
		return
	}
	note := fmt.Sprintf("loop %s satisfied at round %d", loopID, reviewRound)
	for _, u := range p.Units {
		loop, round, kind, ok := parseLoopUnit(p, u.ID)
		if !ok || loop != loopID {
			continue
		}
		if round < reviewRound || (round == reviewRound && kind != "fix") {
			continue
		}
		if st.UnitStatus(u.ID) == "planned" {
			st.recordStatus(u.ID, "canceled", note)
		}
	}
}

// parseLoopUnit splits a generated unit id back into its loop and round. The
// declared units and the loop list are the authority, so a unit named like a
// loop but not expanded from one never matches.
func parseLoopUnit(p Plan, unitID string) (string, int, string, bool) {
	for _, l := range p.Loops {
		for _, kind := range []string{"review", "fix"} {
			prefix := l.ID + "-" + kind + "-"
			if !strings.HasPrefix(unitID, prefix) {
				continue
			}
			round, err := strconv.Atoi(strings.TrimPrefix(unitID, prefix))
			limit := l.Rounds
			if kind == "review" {
				limit++ // the review that judges the last fix
			}
			if err == nil && round >= 1 && round <= limit {
				return l.ID, round, kind, true
			}
		}
	}
	return "", 0, "", false
}

// LoadPlan decodes, validates and expands a plan. Every command goes through it
// so a loop is one unit list everywhere: check, status, view, up, next, land.
func LoadPlan(path string) (Plan, []Finding, error) {
	resolved, _, err := Resolve(path)
	if err != nil {
		return Plan{}, nil, err
	}
	p, findings, err := DecodeFile(resolved)
	if err != nil || len(findings) > 0 {
		return p, findings, err
	}
	if findings = Validate(p); len(findings) > 0 {
		return p, findings, nil
	}
	if findings = ValidateDeps(resolved, p); len(findings) > 0 {
		return p, findings, nil
	}
	p, findings = ExpandLoops(p)
	return p, findings, nil
}
