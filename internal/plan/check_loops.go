package plan

import (
	"fmt"
	"strings"
)

// checkLoops validates each loop without expanding it: another unit owns the
// expansion, so this only proves the loop could be expanded.
func checkLoops(loops []Loop, roleOf map[string]string, unitIDs map[string]bool) []Finding {
	var f []Finding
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
		if strings.TrimSpace(l.Pass) == "" {
			f = append(f, Finding{ELoopPass, at + ".pass", "loop needs a pass condition"})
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
