package provision

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// State is what Check found at one target.
type State string

const (
	// StateOK is a target holding exactly what this binary installs: a link
	// into the checkout in link mode, a match byte for byte in copy mode.
	StateOK State = "ok"
	// StateMissing is nothing at the target.
	StateMissing State = "missing"
	// StateDangling is a link whose target does not exist.
	StateDangling State = "dangling"
	// StateStale is an install this binary would change: a copy an older dm
	// wrote, a partly removed copy, or a checkout link where a copy belongs.
	StateStale State = "stale"
	// StateForeign is an entry provision did not write, or one the operator
	// has edited since.
	StateForeign State = "foreign"
)

// Status is the state of one target.
type Status struct {
	Target Target
	State  State
	// Points is the path a link names, resolved against the link's own
	// directory. It is empty when nothing sits at the link path, and for a
	// copy install, which has no link.
	Points string
}

// Action is what Apply or Remove did to one target.
type Action string

const (
	ActionCreated   Action = "created"
	ActionReplaced  Action = "replaced"
	ActionUnchanged Action = "unchanged"
	ActionRemoved   Action = "removed"
	ActionKept      Action = "kept"
)

// Change is one target and what happened to it.
type Change struct {
	Target Target
	Action Action
}

// Check reports the state of every target and writes nothing.
func Check(p Plan) ([]Status, error) {
	switch p.Mode {
	case ModeLink:
		return checkLinks(p)
	case ModeCopy:
		return checkCopies(p)
	}
	return nil, fmt.Errorf("provision: unknown mode %q", p.Mode)
}

// OK reports whether every target is ok. It is the condition the verb exits
// non-zero on.
func OK(statuses []Status) bool {
	for _, s := range statuses {
		if s.State != StateOK {
			return false
		}
	}
	return true
}

// Apply writes the plan: it creates a missing target, replaces one an older dm
// wrote, and leaves a current target alone. It refuses before it touches
// anything when a target holds something dm did not write, because half an
// install is worse than none.
func Apply(p Plan) ([]Change, error) {
	switch p.Mode {
	case ModeLink:
		return applyLinks(p)
	case ModeCopy:
		return applyCopies(p)
	}
	return nil, fmt.Errorf("provision: unknown mode %q", p.Mode)
}

// Remove takes an install away. It deletes only what dm wrote: a link into the
// checkout, or a file whose bytes it installed. Anything else, including a
// file the operator edited, stays and is reported as kept.
func Remove(p Plan) ([]Change, error) {
	switch p.Mode {
	case ModeLink:
		return removeLinks(p)
	case ModeCopy:
		return removeCopies(p)
	}
	return nil, fmt.Errorf("provision: unknown mode %q", p.Mode)
}

// checkLinks reports each target's link state. A link is ok only when it
// resolves inside the repo root and exists, so a checkout that lost an
// artefact shows as dangling rather than live.
func checkLinks(p Plan) ([]Status, error) {
	statuses := make([]Status, 0, len(p.Targets))
	for _, t := range p.Targets {
		fi, err := os.Lstat(t.Link)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			statuses = append(statuses, Status{Target: t, State: StateMissing})
			continue
		case err != nil:
			return nil, fmt.Errorf("provision: check %s: %w", t.Link, err)
		}
		if fi.Mode()&fs.ModeSymlink == 0 {
			statuses = append(statuses, Status{Target: t, State: StateForeign})
			continue
		}
		points, err := linkTarget(t.Link)
		if err != nil {
			return nil, fmt.Errorf("provision: check %s: %w", t.Link, err)
		}
		status := Status{Target: t, Points: points}
		switch _, err := os.Stat(t.Link); {
		case errors.Is(err, fs.ErrNotExist):
			status.State = StateDangling
		case err != nil:
			return nil, fmt.Errorf("provision: check %s: %w", t.Link, err)
		case !insideRoot(p.RepoRoot, points):
			status.State = StateForeign
		default:
			status.State = StateOK
		}
		statuses = append(statuses, status)
	}
	return statuses, nil
}

// applyLinks rewrites the links the plan names. A checkout link is the only
// thing it makes, so a regular file or a directory at a target is refused.
func applyLinks(p Plan) ([]Change, error) {
	if err := guardLinks(p); err != nil {
		return nil, err
	}
	changes := make([]Change, 0, len(p.Targets))
	for _, t := range p.Targets {
		change, err := applyLink(t)
		if err != nil {
			return changes, err
		}
		changes = append(changes, change)
	}
	return changes, nil
}

// guardLinks refuses the whole plan when one target holds something provision
// did not make.
func guardLinks(p Plan) error {
	for _, t := range p.Targets {
		fi, err := os.Lstat(t.Link)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("provision: apply %s: %w", t.Link, err)
		}
		if fi.Mode()&fs.ModeSymlink == 0 {
			return fmt.Errorf("%w: %s", ErrForeignTarget, t.Link)
		}
	}
	return nil
}

func applyLink(t Target) (Change, error) {
	fi, err := os.Lstat(t.Link)
	if errors.Is(err, fs.ErrNotExist) {
		if err := os.MkdirAll(filepath.Dir(t.Link), 0o755); err != nil {
			return Change{}, fmt.Errorf("provision: apply %s: %w", t.Link, err)
		}
		if err := os.Symlink(t.Source, t.Link); err != nil {
			return Change{}, fmt.Errorf("provision: apply %s: %w", t.Link, err)
		}
		return Change{Target: t, Action: ActionCreated}, nil
	}
	if err != nil {
		return Change{}, fmt.Errorf("provision: apply %s: %w", t.Link, err)
	}
	if fi.Mode()&fs.ModeSymlink == 0 {
		return Change{}, fmt.Errorf("%w: %s", ErrForeignTarget, t.Link)
	}
	points, err := linkTarget(t.Link)
	if err != nil {
		return Change{}, fmt.Errorf("provision: apply %s: %w", t.Link, err)
	}
	if canonical(points) == canonical(t.Source) {
		return Change{Target: t, Action: ActionUnchanged}, nil
	}
	if err := os.Remove(t.Link); err != nil {
		return Change{}, fmt.Errorf("provision: apply %s: %w", t.Link, err)
	}
	if err := os.Symlink(t.Source, t.Link); err != nil {
		return Change{}, fmt.Errorf("provision: apply %s: %w", t.Link, err)
	}
	return Change{Target: t, Action: ActionReplaced}, nil
}

// removeLinks deletes a link only when the path it names sits inside the repo
// root. A regular file, a directory, or a link that points elsewhere is left
// in place and reported as kept.
func removeLinks(p Plan) ([]Change, error) {
	changes := make([]Change, 0, len(p.Targets))
	for _, t := range p.Targets {
		fi, err := os.Lstat(t.Link)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			changes = append(changes, Change{Target: t, Action: ActionUnchanged})
			continue
		case err != nil:
			return changes, fmt.Errorf("provision: remove %s: %w", t.Link, err)
		}
		if fi.Mode()&fs.ModeSymlink == 0 {
			changes = append(changes, Change{Target: t, Action: ActionKept})
			continue
		}
		points, err := linkTarget(t.Link)
		if err != nil {
			return changes, fmt.Errorf("provision: remove %s: %w", t.Link, err)
		}
		if !insideRoot(p.RepoRoot, points) {
			changes = append(changes, Change{Target: t, Action: ActionKept})
			continue
		}
		if err := os.Remove(t.Link); err != nil {
			return changes, fmt.Errorf("provision: remove %s: %w", t.Link, err)
		}
		changes = append(changes, Change{Target: t, Action: ActionRemoved})
	}
	return changes, nil
}

// linkTarget reads a symlink and returns the absolute path it names, whether
// or not that path exists.
func linkTarget(link string) (string, error) {
	name, err := os.Readlink(link)
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(name) {
		name = filepath.Join(filepath.Dir(link), name)
	}
	return filepath.Clean(name), nil
}

// insideRoot reports whether path sits at or under root, resolving symlinks on
// both sides. A dangling link still counts as inside when the path it names is
// inside, so Remove can clear a link the repo has outlived.
func insideRoot(root, path string) bool {
	root, path = canonical(root), canonical(path)
	if root == path {
		return true
	}
	return strings.HasPrefix(path, root+string(filepath.Separator))
}

// canonical returns the absolute path with every existing symlink resolved.
// For a path that does not exist it resolves the longest existing prefix and
// rejoins the rest, so a dangling link still compares against a real root.
func canonical(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return filepath.Clean(path)
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		return resolved
	}
	var rest []string
	for dir := abs; ; dir = filepath.Dir(dir) {
		rest = append([]string{filepath.Base(dir)}, rest...)
		parent := filepath.Dir(dir)
		if resolved, err := filepath.EvalSymlinks(parent); err == nil {
			return filepath.Join(append([]string{resolved}, rest...)...)
		}
		if parent == dir {
			return abs
		}
	}
}
