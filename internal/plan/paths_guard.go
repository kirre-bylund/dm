package plan

import (
	"dm/internal/cells"
	"path/filepath"
	"strings"
)

// underEncounter reports whether a path belongs to the encounter rather than to
// the code: the state, the briefs, the reports, the lane sessions.
//
// Two prefixes are exempt, and only two: the encounter directory the plan lives
// in, and .dungeon/ at the top of the lane's own worktree, where a lane keeps
// screenshots and notes. A .dungeon directory anywhere deeper in the path is
// code: pkg/.dungeon/inject.go is a change outside the paths like any other, and
// a component found in the middle of a path exempts nothing.
func underEncounter(planPath, file string) bool {
	// git reports changed files relative to the directory it runs in, so the
	// worktree root .dungeon/ arrives as .dungeon/... or, from a subdirectory,
	// behind leading ../ segments. The exemption is that prefix, not any depth.
	parts := strings.Split(filepath.ToSlash(file), "/")
	i := 0
	for ; i < len(parts) && (parts[i] == "." || parts[i] == ".."); i++ {
	}
	if i < len(parts) && parts[i] == ".dungeon" {
		return true
	}
	if !filepath.IsAbs(file) {
		return false
	}
	rel, err := filepath.Rel(EncounterDir(planPath), file)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// ownedBy reports whether a changed file sits inside the paths a unit declared.
// A trailing /** or /* means the subtree.
func ownedBy(patterns []string, file string) bool {
	for _, p := range patterns {
		p = strings.TrimSuffix(strings.TrimSuffix(p, "/**"), "/*")
		if file == p || strings.HasPrefix(file, p+"/") {
			return true
		}
		if ok, _ := filepath.Match(p, file); ok {
			return true
		}
	}
	return false
}

// LaneHead is the lane branch's commit when the unit is dispatched: the base
// dungeon commits lane work against. A minion with no lane of its own has no
// head, and neither does a worktree that is not a git checkout, so nothing is
// recorded and the guard stays off for that unit. A reviewer never looks like a
// writer, so it answers none here; the guard asks GuardHead instead.
func LaneHead(p Plan, m Minion) string {
	if !Writes(m.Role) {
		return ""
	}
	return worktreeHead(MinionDir(p, m))
}

// worktreeHead is the commit a worktree has checked out now, or none when git
// cannot read one: a pane with no checkout, a worktree that has moved away.
func worktreeHead(dir string) string {
	head, err := GitRun(dir, "rev-parse", "HEAD")
	if err != nil {
		return ""
	}
	return head
}

// GuardHead is the commit the paths guard counts a unit's changes from when the
// unit is dispatched. A writer counts from its own lane, which is what LaneHead
// answers. A minion that does not write but reads another minion's worktree, a
// review in an accept loop, counts from the head of that worktree: the reviewer
// proves the fixer's tree and land merges it, so a commit the reviewer makes
// there after the brief went out is the unit's work and must be counted, not
// hidden behind an empty git status.
//
// A staff minion with no pair reads the base checkout, which is nobody's work,
// so it records no head and the guard stays off for it, as it did before.
func GuardHead(p Plan, m Minion) string {
	if !Writes(m.Role) && m.Of == "" {
		return ""
	}
	return worktreeHead(MinionDir(p, m))
}

// outsideNote is the block note for a unit whose tree holds files outside its
// paths. It carries the remedy, because a lane that merges a landed branch now
// hits this the normal way and the fix is a wider path, not a smaller merge.
func outsideNote(id string, outside []string) string {
	return "changed files outside your paths: " + cells.Truncate(strings.Join(outside, ", "), 100) +
		" (if you merged a landed branch, widen this unit's paths to cover it: " +
		"dm plan edit unit " + id + " --paths-add '<glob>')"
}

// commitLaneWork commits the named files on the branch the worktree has
// checked out. The parent does this, not the lane: a lane leaves its work in
// the worktree and never commits.
func commitLaneWork(dir, message string, files []string) error {
	args := append([]string{"add", "-A", "--"}, files...)
	if _, err := GitRun(dir, args...); err != nil {
		return err
	}
	if _, err := GitRun(dir, "commit", "-m", message, "--"); err != nil {
		return err
	}
	return nil
}

// worktreeJudge is one containment check's inputs: the plan the encounter
// belongs to, the worktree the unit runs in, and the unit and minion under
// judgement.
type worktreeJudge struct {
	plan     Plan
	planPath string
	dir      string
	st       *State
	unit     Unit
	minion   Minion
}

// BlockedByWorktree is the containment check on a lane that writes. A unit
// owns its declared paths and nothing else, so every file whose content differs
// from the head recorded at dispatch must sit inside them. A change inside the
// paths is committed on the lane branch by dungeon, so the lane does not have to
// break the rule that lanes never commit. A change outside them means the split
// was not respected: it blocks and names the files and the remedy.
//
// The check asks what the tree holds, never which commit carried a file. A lane
// has bash in a git repo, so it can commit on a side branch and merge it, park a
// commit and fast-forward to it, rebase onto a landed dep, or hide a deletion in
// a rename. Those are the graph shapes an authorship question is answered from,
// and the lane can produce all of them. Containment asks it nothing.
//
// The count starts at the head recorded when the unit was dispatched, so a lane
// that commits its own work cannot hide it: git status goes empty and the unit
// would settle green whatever the lane touched. Diffing the branch against the
// plan's base instead would catch that commit and also every earlier unit on the
// same worktree, so the base is the unit's own dispatch head, not the plan's.
//
// A unit whose state carries no recorded head, which is every unit dispatched
// before this guard landed and every pane with no lane of its own, is judged by
// git status alone, exactly as it was, and only where git can read a checkout.
// The guard is new, not retroactive.
//
// A git failure on a unit with a recorded head blocks. A check that cannot run
// has not shown that the unit contains its work, and failing open is the one
// failure a lane could aim for.
//
// The tree is read only when git can see it honestly. An index that carries an
// assume-unchanged or skip-worktree entry, a repo with core.fileMode off, a
// replace ref, or a clean or smudge filter that applies to the tree hides the
// change from status and from the diff, so the accept gate would run against a
// tree that is not the tree land merges. That blocks too, and the note names
// the file, the flag, the ref or the filter.
//
// These checks refuse the cheap lies. They are not a sandbox: see blindState.
// BlockedByWorktree reports whether the lane's worktree holds work outside the
// unit's declared paths, and the note that says why.
func BlockedByWorktree(planPath string, p Plan, st *State, u Unit, m Minion) (bool, string) {
	w := worktreeJudge{plan: p, planPath: planPath, dir: MinionDir(p, m), st: st, unit: u, minion: m}
	head := w.head()
	if head == "" && !gitCheckout(w.dir) {
		return false, ""
	}
	if note, err := blindState(w.dir); err != nil {
		st.recordStatus(u.ID, "blocked", "could not read the unit's worktree: "+cells.Truncate(err.Error(), 200))
		return true, ""
	} else if note != "" {
		st.recordStatus(u.ID, "blocked", note)
		return true, ""
	}
	changed, uncommitted, err := changedSince(w.dir, head)
	if err != nil {
		st.recordStatus(u.ID, "blocked", "could not check the unit's changes: "+cells.Truncate(err.Error(), 200))
		return true, ""
	}
	return w.judge(changed, uncommitted)
}

// head is the commit the guard counts this unit's changes from. The dispatch
// records the head the unit's worktree stood at when the brief went out, so a
// commit made after it is counted. A unit dispatched before the guard landed
// carries none and falls back to the head its worktree has now, which is the
// git status check it always had.
func (w worktreeJudge) head() string {
	if head := w.st.Units[w.unit.ID].LaneHead; head != "" {
		return head
	}
	return GuardHead(w.plan, w.minion)
}

// judge splits the changed files into those outside the unit's paths, those
// already committed on the branch and those dungeon still has to commit. Work
// outside the paths blocks; work inside them is committed here.
func (w worktreeJudge) judge(changed, uncommitted []string) (bool, string) {
	st, u, m := w.st, w.unit, w.minion
	pending := map[string]bool{}
	for _, f := range uncommitted {
		pending[f] = true
	}
	// Committed work is already on the branch. Uncommitted work is what dungeon
	// still has to commit, and it stays uncommitted when both lists hold it.
	var outside, committed, mine []string
	for _, f := range changed {
		if underEncounter(w.planPath, f) {
			continue
		}
		switch {
		case !ownedBy(u.Paths, f):
			outside = append(outside, f)
		case pending[f]:
			mine = append(mine, f)
		default:
			committed = append(committed, f)
		}
	}
	if len(outside) > 0 {
		st.recordStatus(u.ID, "blocked", outsideNote(u.ID, outside))
		return true, ""
	}
	note := ""
	if len(committed) > 0 && Writes(m.Role) {
		note = "work already committed in your paths: " + cells.Truncate(strings.Join(committed, " "), 100)
	}
	switch {
	case len(mine) == 0:
		return false, note
	case !Writes(m.Role):
		st.recordStatus(u.ID, "blocked", "uncommitted work in "+cells.Truncate(strings.Join(mine, " "), 100))
		return true, ""
	}
	message := "dungeon: commit lane work for unit " + u.ID
	if err := commitLaneWork(w.dir, message, mine); err != nil {
		st.recordStatus(u.ID, "blocked", "could not commit work in "+
			cells.Truncate(strings.Join(mine, " "), 100)+": "+err.Error())
		return true, ""
	}
	return false, note
}
