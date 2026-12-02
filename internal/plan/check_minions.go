package plan

import (
	"fmt"
	"strings"
)

// minionIndex is what the later passes read from one minion list: every
// declared id's role, the set of ids, and the list itself for the split count.
type minionIndex struct {
	minions []Minion
	roleOf  map[string]string
	ids     map[string]bool
}

// indexMinions validates every minion and returns what the unit and loop passes
// need from them.
func indexMinions(minions []Minion) (minionIndex, []Finding) {
	var f []Finding
	idx := minionIndex{
		minions: minions,
		roleOf:  map[string]string{},
		ids:     map[string]bool{},
	}
	for i, m := range minions {
		at := fmt.Sprintf("minions[%d]", i)
		switch {
		case m.ID == "":
			f = append(f, Finding{ENoID, at + ".id", "minion needs an id"})
		case !minionID.MatchString(m.ID):
			f = append(f, Finding{
				EBadMinionID, at + ".id",
				fmt.Sprintf("minion id %q must match [a-z][a-z0-9_-]{0,31}", m.ID),
			})
		}
		if idx.ids[m.ID] {
			f = append(f, Finding{EDuplicateID, at + ".id", fmt.Sprintf("minion id %q is already used", m.ID)})
		}
		idx.ids[m.ID] = true

		if !roles[m.Role] {
			f = append(f, Finding{
				EUnknownRole, at + ".role",
				fmt.Sprintf("role %q is not one of scout, worker, reviewer, integrator", m.Role),
			})
		}
		if Writes(m.Role) && m.Worktree == "" {
			f = append(f, Finding{
				ENoWorktree, at + ".worktree",
				fmt.Sprintf("role %q writes, so minion %q needs its own worktree", m.Role, m.ID),
			})
		}
		idx.roleOf[m.ID] = m.Role

		if m.Tools != "" {
			f = append(f, checkTools(at, m.Tools)...)
		}
	}
	return idx, f
}

// checkPairs validates each minion's pair: a declared minion, not itself, and a
// pair that writes.
func checkPairs(minions []Minion, idx minionIndex) []Finding {
	var f []Finding
	for i, m := range minions {
		if m.Of == "" {
			continue
		}
		at := fmt.Sprintf("minions[%d].of", i)
		if !idx.ids[m.Of] {
			f = append(f, Finding{EUnknownMinion, at, fmt.Sprintf("minion %q is not declared", m.Of)})
		}
		if m.Of == m.ID {
			f = append(f, Finding{ECycle, at, "a minion cannot be its own pair"})
		} else if role, ok := idx.roleOf[m.Of]; ok && roles[role] && !Writes(role) {
			f = append(f, Finding{
				EOfNotWriter, at,
				fmt.Sprintf("minion %q has role %q, which does not write, so it has no worktree to read", m.Of, role),
			})
		}
	}
	return f
}

// checkTools validates a minion's tool allowlist: names, no empties, no
// duplicates. An empty string means the role default and is not checked here.
func checkTools(at, tools string) []Finding {
	var f []Finding
	seen := map[string]bool{}
	for i, raw := range strings.Split(tools, ",") {
		name := strings.TrimSpace(raw)
		switch {
		case name == "":
			f = append(f, Finding{
				EBadTools, at + ".tools",
				fmt.Sprintf("tool %d is empty: an empty item names no tool", i+1),
			})
			continue
		case !toolName.MatchString(name):
			f = append(f, Finding{
				EBadTools, at + ".tools",
				fmt.Sprintf("tool %q must match [a-z_][a-z0-9_]*", name),
			})
		}
		if seen[name] {
			f = append(f, Finding{
				EBadTools, at + ".tools",
				fmt.Sprintf("tool %q is listed twice", name),
			})
		}
		seen[name] = true
	}
	return f
}

// duplicateAgentNames reports minion ids whose derived agent names collide
// after truncation. The token is the same for every minion in one run, so only
// a truncated id can make two names equal.
func duplicateAgentNames(minions []Minion) []Finding {
	var f []Finding
	first := map[string]string{}
	for i, m := range minions {
		if m.ID == "" {
			continue
		}
		name := agentName("00", m.ID)
		if other, ok := first[name]; ok {
			f = append(f, Finding{
				EDuplicateAgent, fmt.Sprintf("minions[%d].id", i),
				fmt.Sprintf("minions %q and %q both derive the agent name %q: shorten one id",
					other, m.ID, name),
			})
			continue
		}
		first[name] = m.ID
	}
	return f
}

// Worker units own paths. An integrator unit owns the merge, not the files.
func needsPaths(role string) bool { return role == RoleWorker }

func countRole(minions []Minion, role string) int {
	n := 0
	for _, m := range minions {
		if m.Role == role {
			n++
		}
	}
	return n
}
