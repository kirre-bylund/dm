package plan

import (
	"dm/internal/cells"
	"errors"
	"fmt"
	"os/exec"
	"sort"
	"strings"
)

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
		return "git is blind to part of this worktree: " + cells.Truncate(strings.Join(marks, ", "), 200) +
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
			cells.Truncate(strings.Join(strings.Fields(refs), ", "), 100) + " (clear it: git replace -d <ref>)", nil
	}
	applied, err := appliedFilters(dir)
	if err != nil {
		return "", err
	}
	if len(applied) > 0 {
		return "a git filter rewrites this tree: " + cells.Truncate(strings.Join(applied, ", "), 150) +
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
