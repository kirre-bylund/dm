package plan

import (
	"os"
	"path/filepath"
	"sort"
)

// fleetCandidates discovers every encounter, loads each plan and its state, and
// keeps one copy of each, newest touch first so the picker opens on the
// encounter last worked, whichever root it came from.
func fleetCandidates(roots []string) []fleetCandidate {
	var candidates []fleetCandidate
	seen := map[string]int{}
	for _, e := range fleetDiscover(roots) {
		c := fleetLoadEncounter(e)
		if c.load == nil {
			candidates = append(candidates, c)
			continue
		}
		key := fleetDedupeKey(c.load.plan.Repo, c.load.name, c.row.Path)
		if i, ok := seen[key]; ok {
			if c.outranks(candidates[i]) {
				candidates[i] = c
			}
			continue
		}
		seen[key] = len(candidates)
		candidates = append(candidates, c)
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		if !candidates[i].row.LastTouch.Equal(candidates[j].row.LastTouch) {
			return candidates[i].row.LastTouch.After(candidates[j].row.LastTouch)
		}
		return candidates[i].row.Path < candidates[j].row.Path
	})
	return candidates
}

// fleetLoadEncounter reads one discovered encounter's plan and state. load stays
// nil when either cannot be read, and row then carries the error instead.
func fleetLoadEncounter(e Encounter) fleetCandidate {
	c := fleetCandidate{row: FleetEncounter{
		Name:      e.Name,
		Path:      e.Path,
		LastTouch: lastTouched(e.Path),
	}}
	if e.Err != nil {
		c.row.Err = e.Err.Error()
		return c
	}
	plan, findings, err := LoadPlan(e.Path)
	switch {
	case err != nil:
		c.row.Err = err.Error()
		return c
	case len(findings) > 0:
		c.row.Err = findings[0].String()
		return c
	}
	statePath := StatePath(e.Path)
	state, err := LoadState(statePath)
	if err != nil {
		c.row.Err = err.Error()
		return c
	}
	c.row.Repo, c.row.Project = plan.Repo, plan.Project
	name := plan.Encounter
	if name == "" {
		name = e.Name
	}
	_, statErr := os.Stat(statePath)
	c.load = &fleetLoad{name: name, plan: plan, state: state, hasState: statErr == nil}
	return c
}

// fleetKeep names every kept encounter in the model and returns the ones that
// loaded. A running-only scan drops the encounters with no unit in play.
func fleetKeep(model *FleetModel, candidates []fleetCandidate, runningOnly bool) []fleetCandidate {
	var encounters []fleetCandidate
	for _, c := range candidates {
		if c.load != nil && runningOnly && !fleetInPlay(c.load.plan, c.load.state) {
			continue
		}
		model.Encounters = append(model.Encounters, c.row)
		if c.load == nil {
			continue
		}
		encounters = append(encounters, c)
	}
	return encounters
}

// fleetRepos is the sorted set of repos the loaded encounters name.
func fleetRepos(encounters []fleetCandidate) []string {
	repos := map[string]bool{}
	for _, c := range encounters {
		if c.load.plan.Repo != "" {
			repos[c.load.plan.Repo] = true
		}
	}
	list := make([]string, 0, len(repos))
	for repo := range repos {
		list = append(list, repo)
	}
	sort.Strings(list)
	return list
}

// fleetRows builds one row per unit of every loaded encounter, and folds each
// row's status into the summary.
func fleetRows(encounters []fleetCandidate, facts map[string]FleetWT, reviews map[string]string, sum *FleetSummary) []FleetRow {
	rows := []FleetRow{}
	for _, enc := range encounters {
		roleOf := map[string]string{}
		for _, m := range enc.load.plan.Minions {
			roleOf[m.ID] = m.Role
		}
		for _, u := range enc.load.plan.Units {
			row := fleetRowOf(enc, u, roleOf[u.Minion], facts, reviews)
			rows = append(rows, row)
			sum.count(row.Status)
		}
	}
	return rows
}

// fleetRowOf is one unit's row: the state first, then what worktrunk and hunk
// say about its worktree, then the report's touch.
func fleetRowOf(enc fleetCandidate, u Unit, role string, facts map[string]FleetWT, reviews map[string]string) FleetRow {
	ms := enc.load.state.Minions[u.Minion]
	row := FleetRow{
		Encounter: enc.load.name,
		Repo:      enc.load.plan.Repo,
		ID:        u.ID,
		Minion:    u.Minion,
		Role:      role,
		Status:    enc.load.state.UnitStatus(u.ID),
		Pane:      ms.Pane,
		Worktree:  ms.Worktree,
		Branch:    ms.Branch,
		Ahead:     ms.Ahead,
		Dirty:     ms.Dirty,
		Accept:    u.Accept,
		LastTouch: enc.row.LastTouch,
	}
	if row.Worktree != "" {
		if fact, ok := facts[fleetPath(row.Worktree)]; ok {
			row.WT = copyFleetWT(fact)
		}
		if session, ok := reviews[fleetPath(row.Worktree)]; ok {
			row.Review = &FleetReview{Session: session}
		}
	}
	report := filepath.Join(filepath.Dir(enc.row.Path), "reports", u.ID+".md")
	if info, err := os.Stat(report); err == nil {
		at := info.ModTime()
		row.LastReport = &at
	}
	row.UnitTouch = fleetUnitTouch(enc.load.state, u.ID, row.LastReport)
	return row
}
