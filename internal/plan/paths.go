package plan

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// DefaultPlanPath is where an encounter keeps its plan when no path is named.
const DefaultPlanPath = ".dungeon/plan.yaml"

// EncounterDir is absolute, always. A lane runs in a worktree where a relative
// .dungeon/ would be created inside the checkout, so nothing handed to a lane
// may be relative.
func EncounterDir(planPath string) string {
	if abs, err := filepath.Abs(filepath.Dir(planPath)); err == nil {
		return abs
	}
	return filepath.Dir(planPath)
}

// DefaultPlan finds the encounter from wherever the command runs: the plan is
// .dungeon/plan.yaml, searched up from the working directory the way git finds
// its root. A multiplexer pane or a subdirectory of the repo then needs no flag.
func DefaultPlan() string {
	dir, err := os.Getwd()
	if err != nil {
		return DefaultPlanPath
	}
	for {
		candidate := filepath.Join(dir, ".dungeon", "plan.yaml")
		if _, err := os.Stat(candidate); err == nil {
			return candidate
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return DefaultPlanPath
		}
		dir = parent
	}
}

// Encounter is one discoverable plan under a .dungeon directory. A plan that
// does not parse is still listed, with Err, so the operator can see it.
type Encounter struct {
	Path string
	Name string
	Err  error
}

// EncounterRoot finds the nearest .dungeon directory, the way defaultPlan finds
// the nearest plan.
func EncounterRoot() (string, bool) {
	dir, err := os.Getwd()
	if err != nil {
		return "", false
	}
	for {
		candidate := filepath.Join(dir, ".dungeon")
		if info, err := os.Stat(candidate); err == nil && info.IsDir() {
			return candidate, true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", false
		}
		dir = parent
	}
}

// DiscoverPlans lists every encounter under the nearest .dungeon directory: the
// default plan.yaml and one plan.yaml per subdirectory, newest touch first so the
// picker opens on the plan the operator last worked. Extra encounters live in
// their own fold, so each keeps its own state, briefs and reports.
func DiscoverPlans() []Encounter {
	root, ok := EncounterRoot()
	if !ok {
		return nil
	}
	return discoverPlansFrom(root)
}

// discoverPlansFrom is discoverPlans rooted at one .dungeon directory. The
// rail uses it for a pane whose cwd is not the rail's cwd.
func discoverPlansFrom(root string) []Encounter {
	var out []Encounter
	add := func(path string) {
		if _, err := os.Stat(path); err != nil {
			return
		}
		e := Encounter{Path: path}
		p, findings, err := DecodeFile(path)
		switch {
		case err != nil:
			e.Err = err
		case len(findings) > 0:
			e.Err = fmt.Errorf("%s", findings[0])
		}
		e.Name = p.Encounter
		if e.Name == "" {
			e.Name = filepath.Base(filepath.Dir(path))
		}
		out = append(out, e)
	}
	add(filepath.Join(root, "plan.yaml"))
	plans, _ := filepath.Glob(filepath.Join(root, "*", "plan.yaml"))
	sort.Strings(plans)
	for _, path := range plans {
		add(path)
	}
	sort.SliceStable(out, func(i, j int) bool {
		ti, tj := lastTouched(out[i].Path), lastTouched(out[j].Path)
		if !ti.Equal(tj) {
			return ti.After(tj)
		}
		return out[i].Path < out[j].Path
	})
	return out
}

// lastTouched is when the encounter last moved: the newest of its plan and its
// state, so a running encounter outranks one that was only edited once.
func lastTouched(planPath string) time.Time {
	var newest time.Time
	for _, path := range []string{planPath, StatePath(planPath)} {
		info, err := os.Stat(path)
		if err != nil {
			continue
		}
		if info.ModTime().After(newest) {
			newest = info.ModTime()
		}
	}
	return newest
}

// ShortPath names a plan relative to the working directory when it can, so a
// refusal and the picker read like the operator's shell.
func ShortPath(path string) string {
	wd, err := os.Getwd()
	if err != nil {
		return path
	}
	rel, err := filepath.Rel(wd, path)
	if err != nil {
		return path
	}
	return rel
}

// PrintEncounters lists plans one per line: path first, encounter name second.
// Both the refusal and the picker read the same list.
func PrintEncounters(w io.Writer, found []Encounter) {
	width := 0
	for _, e := range found {
		width = max(width, RuneLen(ShortPath(e.Path)))
	}
	for _, e := range found {
		name := e.Name
		if e.Err != nil {
			name = "unreadable"
		}
		fmt.Fprintf(w, "  %s  %s\n", Pad(ShortPath(e.Path), width), name)
	}
}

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

// blindState names why git cannot be trusted to see this worktree: a path the
// index has been told not to look at, a repo told to ignore the executable bit,
// a ref that swaps the tree git reports for another one, or a clean or smudge
// filter that rewrites a file on its way into git. A lane has bash, so it can
// set any of them on a tracked file outside its paths, modify the file, and
// settle on a tree that differs from the one land would keep. Nothing here
// fails open: a tree that cannot be read honestly is blocked, and the note
// names the file, the flag, the ref or the filter.
//
// The list is the shapes a review found, not every way git can be told to lie.
// A longer list would still miss the next one. The guard catches drift, not a
// hostile lane: a lane with the same shell in the same repository can forge
// git evidence, rewrite the plan or edit the state. What holds the boundary is
// the parent reading the diff and the gate, not this check.
//
// The marks are read before the refresh, because a refresh clears the
// assume-unchanged bit it finds and reports the file as the change it is. That
// read is honest, but the lane set the flag to hide a file, and the operator
// should see the flag named rather than a change that looks ordinary.
//
// The refresh then runs before the caller reads the tree, so a stat cache that
// says nothing changed does not decide the read. A non-zero exit from it is not
// a failure: it reports the index it just refreshed, including unmerged
// entries, and the read that follows is what the guard judges.
func blindState(dir string) (string, error) {
	entries, err := gitNul(dir, "ls-files", "-v", "-z")
	if err != nil {
		return "", err
	}
	var marks []string
	for _, entry := range entries {
		if len(entry) < 3 || entry[1] != ' ' {
			continue
		}
		tag, path := entry[0], entry[2:]
		switch {
		case tag == 'S':
			marks = append(marks, path+" is skip-worktree")
		case tag >= 'a' && tag <= 'z':
			marks = append(marks, path+" is assume-unchanged")
		}
	}
	if len(marks) > 0 {
		return "git is blind to part of this worktree: " + Truncate(strings.Join(marks, ", "), 200) +
			" (clear it: git update-index --no-assume-unchanged <file>, --no-skip-worktree <file>)", nil
	}
	if mode, err := GitRun(dir, "config", "--bool", "core.fileMode"); err == nil && mode == "false" {
		return "git core.fileMode is false, so a mode change is invisible (git config core.fileMode true)", nil
	}
	if note, err := forgedState(dir); err != nil {
		return "", err
	} else if note != "" {
		return note, nil
	}
	refreshIndex(dir)
	return "", nil
}

// forgedState names why this repository is set up to report a tree it does not
// hold: a replace ref swaps the object git reports for a commit of the lane's
// choosing, and a clean or smudge filter rewrites a file as it enters or leaves
// the object store. Both are the lie assume-unchanged tells the index, kept in
// refs and config instead.
//
// A filter that is configured but drives no attribute is inert: no file in this
// tree goes through it, so it says nothing false and is not named.
func forgedState(dir string) (string, error) {
	refs, err := GitRun(dir, "for-each-ref", "--format=%(refname)", "refs/replace")
	if err != nil {
		return "", err
	}
	if refs != "" {
		return "this repo has a replace ref, so git reports a tree it does not hold: " +
			Truncate(strings.Join(strings.Fields(refs), ", "), 100) + " (clear it: git replace -d <ref>)", nil
	}
	applied, err := appliedFilters(dir)
	if err != nil {
		return "", err
	}
	if len(applied) > 0 {
		return "a git filter rewrites this tree: " + Truncate(strings.Join(applied, ", "), 150) +
			" (remove the attribute or the filter's clean and smudge commands)", nil
	}
	return "", nil
}

// appliedFilters lists the filters that drive an attribute on a tracked file
// and carry a clean or smudge command. The attribute read is what makes a
// configured filter matter: git-lfs installs filter commands in every global
// config, and only a repository whose attributes name that filter rewrites a
// file. The read covers every attribute source, including the common git dir's
// info/attributes, which is where a lane hides one: the worktree git dir is not
// read for attributes.
func appliedFilters(dir string) ([]string, error) {
	files, err := gitNul(dir, "ls-files", "-z")
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, nil
	}
	out, err := gitStdin(dir, strings.Join(files, "\x00")+"\x00", "check-attr", "-z", "--stdin", "filter")
	if err != nil {
		return nil, err
	}
	// check-attr -z emits three NUL-terminated fields per file: path, attribute,
	// value.
	fields := strings.Split(string(out), "\x00")
	seen := map[string]bool{}
	var applied []string
	for i := 0; i+2 < len(fields); i += 3 {
		path, value := fields[i], fields[i+2]
		if value == "" || value == "unspecified" || value == "unset" || seen[value] {
			continue
		}
		seen[value] = true
		for _, hook := range []string{"clean", "smudge"} {
			set, err := configSet(dir, "filter."+value+"."+hook)
			if err != nil {
				return nil, err
			}
			if set {
				applied = append(applied, path+" uses filter "+value+" ("+hook+")")
				break
			}
		}
	}
	return applied, nil
}

// configSet reports whether a config key holds a value. git exits 1 when the
// key is missing, which is a no rather than a failure.
func configSet(dir, key string) (bool, error) {
	out, err := exec.Command("git", "-C", dir, "config", "--get", key).Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 1 {
			return false, nil
		}
		return false, fmt.Errorf("git config --get %s in %s: %w", key, dir, err)
	}
	return strings.TrimSpace(string(out)) != "", nil
}

// gitStdin runs git in dir with input on stdin and returns its stdout. One
// attribute read covers the whole tree rather than one process per file.
func gitStdin(dir, input string, args ...string) ([]byte, error) {
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Stdin = strings.NewReader(input)
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git %s in %s: %w", strings.Join(args, " "), dir, err)
	}
	return out, nil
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

// ChangedFiles lists what git sees as changed in dir. It reads porcelain with
// -z and parses the NUL entries itself: a leading space is the index status of
// a modified file, so trimming the output loses a byte and corrupts the path.
// -uall lists an untracked tree file by file. Without it git reports one
// "dir/" entry, which no per-file path pattern can match, so a lane that
// created a directory was blocked for writing inside its own paths.
func ChangedFiles(dir string) ([]string, error) {
	cmd := exec.Command("git", "-C", dir, "status", "--porcelain", "-z", "-uall")
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git status --porcelain -z in %s: %w", dir, err)
	}
	return parsePorcelainZ(out), nil
}

// parsePorcelainZ reads the NUL-separated entries of git status --porcelain -z.
// Each entry is "XY path"; a rename or copy carries its source as the next
// entry, so the destination is kept and the source skipped.
func parsePorcelainZ(out []byte) []string {
	entries := strings.Split(string(out), "\x00")
	var files []string
	for i := 0; i < len(entries); i++ {
		entry := entries[i]
		if len(entry) < 4 {
			continue // end of output, or not a status entry
		}
		status, path := entry[:2], entry[3:]
		if strings.ContainsAny(status, "RC") {
			i++ // the source of a rename or copy follows as its own entry
		}
		files = append(files, path)
	}
	return files
}

// LaneHead is the lane branch's commit when the unit is dispatched: the base
// the worktree guard counts the unit's changes from. A minion with no lane of
// its own has no head, and neither does a worktree that is not a git checkout,
// so nothing is recorded and the guard stays off for that unit.
func LaneHead(p Plan, m Minion) string {
	if !Writes(m.Role) {
		return ""
	}
	head, err := GitRun(MinionDir(p, m), "rev-parse", "HEAD")
	if err != nil {
		return ""
	}
	return head
}

// gitNul runs git and splits the NUL-terminated names it printed. It reads the
// bytes itself, so a name that begins or ends with a space survives: gitRun
// trims, and the first byte of the first name is then lost.
func gitNul(dir string, args ...string) ([]string, error) {
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git %s in %s: %w", strings.Join(args, " "), dir, err)
	}
	var names []string
	for _, name := range strings.Split(string(out), "\x00") {
		if name != "" {
			names = append(names, name)
		}
	}
	return names, nil
}

// changedSince lists the unit's changes: every file whose content differs
// between the recorded head and the tree now, plus every uncommitted file.
// Git compares trees, so the list is the same whether the lane committed the
// file, merged it, fast-forwarded to it, rebased onto it, cherry-picked it or
// left it in the worktree. --no-renames reports a rename as the deletion it is
// plus the addition it makes, so a deletion outside the paths cannot hide
// behind a destination inside them.
//
// It also returns the uncommitted subset: the files dungeon has left to commit.
func changedSince(dir, head string) (changed, uncommitted []string, err error) {
	if head != "" {
		if changed, err = gitNul(dir, "diff", "--name-only", "-z", "--no-renames", head); err != nil {
			return nil, nil, err
		}
	}
	if uncommitted, err = ChangedFiles(dir); err != nil {
		return nil, nil, err
	}
	all := map[string]bool{}
	for _, f := range changed {
		all[f] = true
	}
	for _, f := range uncommitted {
		all[f] = true
	}
	out := make([]string, 0, len(all))
	for f := range all {
		out = append(out, f)
	}
	sort.Strings(out)
	sort.Strings(uncommitted)
	return out, uncommitted, nil
}

// gitCheckout reports whether dir sits inside a git worktree. A pane with no
// checkout has no tree to contain, so containment cannot apply to it.
func gitCheckout(dir string) bool {
	out, err := GitRun(dir, "rev-parse", "--is-inside-work-tree")
	return err == nil && out == "true"
}

// outsideNote is the block note for a unit whose tree holds files outside its
// paths. It carries the remedy, because a lane that merges a landed branch now
// hits this the normal way and the fix is a wider path, not a smaller merge.
func outsideNote(id string, outside []string) string {
	return "changed files outside your paths: " + Truncate(strings.Join(outside, ", "), 100) +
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
	dir, head := MinionDir(p, m), st.Units[u.ID].LaneHead
	if head == "" && !gitCheckout(dir) {
		return false, ""
	}
	if note, err := blindState(dir); err != nil {
		st.recordStatus(u.ID, "blocked", "could not read the unit's worktree: "+Truncate(err.Error(), 200))
		return true, ""
	} else if note != "" {
		st.recordStatus(u.ID, "blocked", note)
		return true, ""
	}
	changed, uncommitted, err := changedSince(dir, head)
	if err != nil {
		st.recordStatus(u.ID, "blocked", "could not check the unit's changes: "+Truncate(err.Error(), 200))
		return true, ""
	}
	pending := map[string]bool{}
	for _, f := range uncommitted {
		pending[f] = true
	}
	// Committed work is already on the branch. Uncommitted work is what dungeon
	// still has to commit, and it stays uncommitted when both lists hold it.
	var outside, committed, mine []string
	for _, f := range changed {
		if underEncounter(planPath, f) {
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
		note = "work already committed in your paths: " + Truncate(strings.Join(committed, " "), 100)
	}
	switch {
	case len(mine) == 0:
		return false, note
	case !Writes(m.Role):
		st.recordStatus(u.ID, "blocked", "uncommitted work in "+Truncate(strings.Join(mine, " "), 100))
		return true, ""
	}
	message := "dungeon: commit lane work for unit " + u.ID
	if err := commitLaneWork(dir, message, mine); err != nil {
		st.recordStatus(u.ID, "blocked", "could not commit work in "+
			Truncate(strings.Join(mine, " "), 100)+": "+err.Error())
		return true, ""
	}
	return false, note
}

// refreshIndex clears the index's stat cache, so a cache that says nothing
// changed does not decide the read that follows.
func refreshIndex(dir string) {
	if _, err := GitRun(dir, "update-index", "-q", "--really-refresh"); err != nil {
		return // git reports the index it just refreshed, unmerged entries included
	}
}

// GitRun runs one git command in dir and returns its trimmed stdout. It is the
// one place the plan package shells out to git.
func GitRun(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return strings.TrimSpace(string(out)), fmt.Errorf("git %s: %s", strings.Join(args, " "), strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

func ShortHash(h string) string {
	if len(h) > 12 {
		return h[:12]
	}
	return h
}

// MinionDir is where a minion reads and runs its accept command. A writer
// works in its own worktree. A staff minion paired with a writer reads the
// writer's worktree, so a reviewer sees the branch it reviews. Staff with no
// pair reads the base checkout.
func MinionDir(p Plan, m Minion) string {
	if Writes(m.Role) {
		return LanePath(p, m.ID)
	}
	if m.Of != "" {
		return LanePath(p, m.Of)
	}
	return p.Repo
}

// LanePath is where a lane actually is. The path the encounter would create
// answers when it still holds a worktree. A worktree that moved after it was
// cut is still the lane, so worktrunk or git answers when that path is gone.
// The stat is the common case and costs no subprocess: next asks for this path
// once per unit.
func LanePath(p Plan, minion string) string {
	path := WorktreePath(p.Repo, p.Encounter, minion)
	if info, err := os.Stat(path); err == nil && info.IsDir() {
		if _, err := os.Stat(filepath.Join(path, ".git")); err == nil {
			return path
		}
	}
	branch := p.Encounter + "/" + minion
	if moved, ok := resolveWorktreePath(p.Repo, branch); ok {
		return moved
	}
	return path
}

// DepLabels is every dep as one token, for a brief line or a status row.
func DepLabels(deps []Dep) []string {
	out := make([]string, len(deps))
	for i, d := range deps {
		out[i] = d.String()
	}
	return out
}

// DepSatisfied answers whether a dep releases its dependants. A provisional
// unit is unproven on purpose: the review after it is the judge.
//
// A cross-plan dep needs the other plan to be done with the unit. A unit that
// produced a branch must also be landed: done alone means proven, not merged. A
// staff unit has no branch to merge, so done is the whole proof, which is what
// lets one repo wait on another's review.
func DepSatisfied(planPath string, p Plan, st *State, dep Dep) bool {
	if !dep.Local() {
		otherPath := ResolveDepPlan(planPath, dep)
		other, err := LoadState(StatePath(otherPath))
		if err != nil {
			return false // an unreadable state satisfies nothing and is no error here
		}
		u, ok := other.Units[dep.Unit]
		if !ok || u.Status != "done" {
			return false
		}
		staff, known := depStaff(otherPath, dep.Unit)
		return (known && staff) || u.Landed != nil
	}
	switch st.UnitStatus(dep.Unit) {
	case "done", "failed":
		return true
	case "unproven":
		for _, u := range p.Units {
			if u.ID == dep.Unit {
				return u.Provisional
			}
		}
	}
	return false
}

// depStaff reports whether the named unit of another plan has no branch to
// merge. known is false when the plan or the unit cannot be read, and the dep
// then needs Landed: a claim nothing backs is not a claim.
func depStaff(planPath, unit string) (staff, known bool) {
	p, findings, err := DecodeFile(planPath)
	if err != nil || len(findings) > 0 {
		return false, false
	}
	p, _ = ExpandLoops(p)
	u, ok := FindUnit(p, unit)
	if !ok {
		return false, false
	}
	m, ok := FindMinion(p, u.Minion)
	if !ok {
		return false, false
	}
	return !Writes(m.Role), true
}

// DepReport is one dep's report, named by unit so the lane knows which report
// answers which dependency. A cross-plan dep also says the ref and commit it
// landed on: that report is the contract the lane reads.
type DepReport struct {
	ID   string
	Path string
	Note string
}

func WorktreePath(repo, encounter, minion string) string {
	root := filepath.Base(repo) + ".worktrees"
	return filepath.Join(filepath.Dir(repo), root, encounter+"-"+minion)
}

// EnsureIntegrationWorktree cuts or attaches the integration branch's worktree.
func EnsureIntegrationWorktree(repo, base, path, branch string) error {
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	return cutWorktree(repo, base, branch, path, !BranchExists(repo, branch))
}
