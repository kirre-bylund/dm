package plan

import "fmt"

// unitIndex is what the later passes read from the unit list: the first
// declaration of each id, for the dep checks, and the set of declared ids.
type unitIndex struct {
	first map[string]Unit
	ids   map[string]bool
}

// indexUnits validates the unit ids and returns what the unit and loop passes
// need from them.
func indexUnits(units []Unit) (unitIndex, []Finding) {
	var f []Finding
	idx := unitIndex{first: map[string]Unit{}, ids: map[string]bool{}}
	for i, u := range units {
		at := fmt.Sprintf("units[%d]", i)
		switch {
		case u.ID == "":
			f = append(f, Finding{ENoID, at + ".id", "unit needs an id"})
		case idx.ids[u.ID]:
			f = append(f, Finding{EDuplicateID, at + ".id", fmt.Sprintf("unit id %q is already used", u.ID)})
		}
		idx.ids[u.ID] = true
		if _, dup := idx.first[u.ID]; !dup {
			idx.first[u.ID] = u
		}
	}
	return idx, f
}

// checkUnit is every violation of one unit: its assignment, its paths, its
// verdict, its accept and its local deps.
func checkUnit(u Unit, at string, mi minionIndex, ui unitIndex) []Finding {
	var f []Finding
	role := ""
	if u.Split != nil {
		f = append(f, checkSplit(u, at, mi)...)
	} else {
		var af []Finding
		role, af = assignMinion(u, at, mi)
		f = append(f, af...)
	}
	f = append(f, checkUnitPaths(u, at, role)...)
	f = append(f, checkVerdict(u, at, role)...)
	f = append(f, checkIntegratorAccept(u, at, role)...)
	return append(f, checkLocalDeps(u, at, ui)...)
}

// checkSplit validates a split unit: it binds no minion, its role is worker, its
// count is positive and the plan declares enough workers for it.
func checkSplit(u Unit, at string, mi minionIndex) []Finding {
	var f []Finding
	if u.Minion != "" {
		f = append(f, Finding{
			ESplitInvalid, at + ".minion",
			"a split unit binds its children at dispatch time, so it names no minion",
		})
	}
	if u.Split.Role != RoleWorker {
		f = append(f, Finding{
			ESplitInvalid, at + ".split.role",
			fmt.Sprintf("split role %q must be worker: a split creates worker units", u.Split.Role),
		})
	}
	if u.Split.Count < 1 {
		f = append(f, Finding{ESplitInvalid, at + ".split.count", "split needs a count of at least 1"})
	}
	if u.Split.Role == RoleWorker {
		if n := countRole(mi.minions, u.Split.Role); n < u.Split.Count {
			f = append(f, Finding{
				ESplitNoMinion, at + ".split.count",
				fmt.Sprintf("split needs %d %s minions, the plan declares %d",
					u.Split.Count, u.Split.Role, n),
			})
		}
	}
	return f
}

// assignMinion resolves the minion a unit names and returns the role the later
// checks read, with the findings for a missing or unknown one.
func assignMinion(u Unit, at string, mi minionIndex) (string, []Finding) {
	var f []Finding
	switch u.Minion {
	case "":
		f = append(f, Finding{ENoMinion, at + ".minion", "unit names no minion"})
	default:
		role, ok := mi.roleOf[u.Minion]
		if !ok {
			f = append(f, Finding{
				EUnknownMinion, at + ".minion",
				fmt.Sprintf("minion %q is not declared", u.Minion),
			})
		}
		return role, f
	}
	return "", f
}

// checkUnitPaths validates the paths a unit declares: only a writer owns paths,
// and a worker must declare them.
func checkUnitPaths(u Unit, at, role string) []Finding {
	var f []Finding
	if len(u.Paths) > 0 && role != "" && !Writes(role) {
		f = append(f, Finding{
			EDMPlaysMinion, at + ".paths",
			fmt.Sprintf("the DM does not play a minion: role %q may not declare paths", role),
		})
	}
	if needsPaths(role) && len(u.Paths) == 0 {
		f = append(f, Finding{
			ENoPaths, at + ".paths",
			fmt.Sprintf("worker unit %q must declare the paths it owns", u.ID),
		})
	}
	return f
}

// checkVerdict validates a verdict unit: only a reviewer proves a unit, and a
// proven unit cannot also set an accept command.
func checkVerdict(u Unit, at, role string) []Finding {
	if u.Verdict == "" {
		return nil
	}
	var f []Finding
	if role != RoleReviewer {
		f = append(f, Finding{
			EVerdictRole, at + ".verdict",
			fmt.Sprintf("unit %q sets a verdict but its role is %q: only a reviewer proves a unit", u.ID, role),
		})
	}
	if u.Accept != "" {
		f = append(f, Finding{
			EVerdictAccept, at + ".accept",
			"a verdict unit is proven by the reviewer's report line, so it cannot also set accept",
		})
	}
	return f
}

// checkIntegratorAccept refuses an accept on an integrator: its worktree is cut
// from base and does not contain the other writers' work.
func checkIntegratorAccept(u Unit, at, role string) []Finding {
	if role != RoleIntegrator || u.Accept == "" {
		return nil
	}
	return []Finding{{
		EIntegratorAccept, at + ".accept",
		fmt.Sprintf("integrator unit %q cannot set accept: its worktree is cut from base and does not contain the other writers' work. Drop the accept; dm plan land merges and re-gates", u.ID),
	}}
}

// checkLocalDeps validates the local deps of one unit: not itself, and declared.
// A cross-plan dep is ValidateDeps's job: this pass sees one plan.
func checkLocalDeps(u Unit, at string, ui unitIndex) []Finding {
	var f []Finding
	for j, d := range u.Deps {
		if !d.Local() {
			continue
		}
		where := fmt.Sprintf("%s.deps[%d]", at, j)
		if d.Unit == u.ID {
			f = append(f, Finding{ECycle, where, "unit depends on itself"})
			continue
		}
		if !ui.ids[d.Unit] {
			f = append(f, Finding{
				EMissingDep, where,
				fmt.Sprintf("dep %q is not a declared unit", d.Unit),
			})
		}
	}
	return f
}
