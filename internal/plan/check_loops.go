package plan

import (
	"fmt"
	"strings"
)

// checkLoops validates each loop without expanding it: another unit owns the
// expansion, so this only proves the loop could be expanded.
func checkLoops(loops []Loop, mi minionIndex, unitIDs map[string]bool) []Finding {
	var f []Finding
	roleOf := mi.roleOf
	loopIDs := map[string]bool{}
	for i, l := range loops {
		at := fmt.Sprintf("loops[%d]", i)
		switch {
		case l.ID == "":
			f = append(f, Finding{ENoID, at + ".id", "loop needs an id"})
		case unitIDs[l.ID]:
			f = append(f, Finding{
				EDuplicateID, at + ".id",
				fmt.Sprintf("loop id %q is already used by a unit", l.ID),
			})
		case loopIDs[l.ID]:
			f = append(f, Finding{
				EDuplicateID, at + ".id",
				fmt.Sprintf("loop id %q is already used by another loop", l.ID),
			})
		}
		loopIDs[l.ID] = true

		role, ok := roleOf[l.Reviewer]
		switch {
		case l.Reviewer == "":
			f = append(f, Finding{ENoMinion, at + ".reviewer", "loop names no reviewer"})
		case !ok:
			f = append(f, Finding{
				EUnknownMinion, at + ".reviewer",
				fmt.Sprintf("minion %q is not declared", l.Reviewer),
			})
		case role != RoleReviewer:
			f = append(f, Finding{
				ELoopRole, at + ".reviewer",
				fmt.Sprintf("loop reviewer %q has role %q, so it cannot review", l.Reviewer, role),
			})
		}

		fixRole, ok := roleOf[l.Fixer]
		switch {
		case l.Fixer == "":
			f = append(f, Finding{ENoMinion, at + ".fixer", "loop names no fixer"})
		case !ok:
			f = append(f, Finding{
				EUnknownMinion, at + ".fixer",
				fmt.Sprintf("minion %q is not declared", l.Fixer),
			})
		case !Writes(fixRole):
			f = append(f, Finding{
				ELoopRole, at + ".fixer",
				fmt.Sprintf("loop fixer %q has role %q, so it cannot write a fix", l.Fixer, fixRole),
			})
		}

		if l.Rounds < 1 || l.Rounds > 9 {
			f = append(f, Finding{
				ELoopRounds, at + ".rounds",
				fmt.Sprintf("loop rounds is %d: give 1 to 9", l.Rounds),
			})
		}
		// A loop proves each review with one thing: the pass line its reviewer
		// writes, or the accept command the sweep runs. It cannot set both, for
		// the reason a unit cannot: two proofs let one of them lie.
		hasAccept, hasPass := strings.TrimSpace(l.Accept) != "", strings.TrimSpace(l.Pass) != ""
		switch {
		case hasAccept && hasPass:
			f = append(f, Finding{
				ELoopPassAccept, at + ".pass",
				fmt.Sprintf("loop %q sets both pass and accept: its reviews settle on the accept command, so drop the pass line", l.ID),
			})
		case !hasAccept && !hasPass:
			f = append(f, Finding{ELoopPass, at + ".pass", "loop needs a pass condition or an accept command"})
		}
		// An accept runs in the tree its reviewer reads, which is the minion it
		// is paired with. A reviewer paired with another writer would gate a
		// tree this loop never fixes, and the gate would prove nothing.
		if hasAccept {
			if of, known := pairOf(mi, l.Reviewer); known && of != l.Fixer {
				f = append(f, Finding{
					ELoopAcceptTree, at + ".accept",
					fmt.Sprintf("loop %q proves its reviews by command, so its reviewer must read the fixer's worktree: give %q of: %s", l.ID, l.Reviewer, l.Fixer),
				})
			}
		}
		if strings.TrimSpace(l.Focus) == "" {
			f = append(f, Finding{ELoopFocus, at + ".focus", "loop needs a focus"})
		}
		if len(l.Paths) == 0 {
			f = append(f, Finding{ENoPaths, at + ".paths", "loop must declare the paths the fixer owns"})
		}
		for j, d := range l.Deps {
			if !unitIDs[d] {
				f = append(f, Finding{
					EMissingDep, fmt.Sprintf("%s.deps[%d]", at, j),
					fmt.Sprintf("dep %q is not a declared unit", d),
				})
			}
		}
	}
	return f
}

// pairOf is the minion a staff minion reads, so a reviewer's gate can be run in
// the tree the loop actually fixes.
func pairOf(mi minionIndex, id string) (string, bool) {
	for _, m := range mi.minions {
		if m.ID == id {
			return m.Of, true
		}
	}
	return "", false
}

// LoopAdvisories reports the loops whose fixes cannot land. A review promotes
// the fix it judged only when it settled by running its own accept command, so
// a loop proved by its pass line promotes nothing: the review is done, the fix
// before it stays unproven, and land has no branch to merge.
//
// The condition is the lost fix, not the loop's accept. A review that already
// settled never promotes again, so adding accept repairs later rounds only and
// leaves the fix it stranded exactly where it was. The advice outlives the edit
// and names the stranded fix by id.
//
// It is advice, not a finding. The plan runs, and a loop written before accept
// existed still validates. No loader refuses on an A_ code.
func LoopAdvisories(p Plan, st *State) []Finding {
	var f []Finding
	for i, l := range p.Loops {
		fixID, lost := lostFix(p, st, l)
		if !lost {
			continue
		}
		var msg string
		if strings.TrimSpace(l.Accept) == "" {
			msg = fmt.Sprintf("loop %q declares no accept, so the review that judged its fix settled on a report line and the fix cannot land: add accept: <command> to the loop; fix %s is already stranded, so verify it and set it done by hand", l.ID, fixID)
		} else {
			msg = fmt.Sprintf("loop %q still has an unproven fix: %s cannot land, because accept covers later rounds only and a review that already settled never promotes again; verify the fix and set %s done by hand", l.ID, fixID, fixID)
		}
		f = append(f, Finding{
			ALoopNoAccept, fmt.Sprintf("loops[%d].accept", i), msg,
		})
	}
	return f
}

// lostFix returns the fix this loop stranded: a done review whose fix is still
// unproven. That condition does not depend on the loop's accept, because a
// review that already settled never promotes again.
func lostFix(p Plan, st *State, l Loop) (string, bool) {
	if st == nil {
		return "", false
	}
	for _, u := range p.Units {
		if u.Loop != l.ID || u.Kind != "review" || u.Round < 2 {
			continue
		}
		if st.UnitStatus(u.ID) != "done" {
			continue
		}
		fixID := fmt.Sprintf("%s-fix-%d", l.ID, u.Round-1)
		if st.UnitStatus(fixID) == "unproven" {
			return fixID, true
		}
	}
	return "", false
}

// cycles reports one finding per distinct loop, in unit declaration order.
func cycles(units []Unit, byID map[string]Unit) []Finding {
	const (
		white = 0
		grey  = 1
		black = 2
	)
	color := map[string]int{}
	var stack []string
	var out []Finding
	seen := map[string]bool{}

	var visit func(id string)
	visit = func(id string) {
		color[id] = grey
		stack = append(stack, id)
		for _, dep := range byID[id].Deps {
			if !dep.Local() {
				continue // a cycle across plans is ValidateDeps's job
			}
			d := dep.Unit
			if d == id {
				continue // the dep pass already named it
			}
			if _, ok := byID[d]; !ok {
				continue
			}
			switch color[d] {
			case white:
				visit(d)
			case grey:
				loop := loopFrom(stack, d)
				if key := loopKey(loop); !seen[key] {
					seen[key] = true
					out = append(out, Finding{
						ECycle, "units." + id + ".deps",
						"cycle: " + strings.Join(append(loop, d), " -> "),
					})
				}
			}
		}
		stack = stack[:len(stack)-1]
		color[id] = black
	}

	for _, u := range units {
		if color[u.ID] == white {
			visit(u.ID)
		}
	}
	return out
}

// loopFrom returns the nodes on the stack from the back edge's target to the
// node that closed the loop.
func loopFrom(stack []string, target string) []string {
	for i := len(stack) - 1; i >= 0; i-- {
		if stack[i] == target {
			return append([]string(nil), stack[i:]...)
		}
	}
	return nil
}

// loopKey is rotation-invariant, so a->b->a and b->a->b are one loop.
func loopKey(loop []string) string {
	if len(loop) == 0 {
		return ""
	}
	min := 0
	for i := range loop {
		if loop[i] < loop[min] {
			min = i
		}
	}
	rotated := make([]string, 0, len(loop))
	for i := range loop {
		rotated = append(rotated, loop[(min+i)%len(loop)])
	}
	return strings.Join(rotated, ">")
}
