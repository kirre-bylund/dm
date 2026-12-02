package provision

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"dm/internal/provision/kit"
	"dm/internal/version"
)

// stampName is the file a copy install leaves in a harness directory. It sits
// beside the artefacts rather than inside them, so one record names the binary
// and every file it wrote.
const stampName = ".dm-provision.json"

// errNoStamp reports a harness directory with no record of a copy install.
var errNoStamp = errors.New("provision: harness carries no stamp")

// stamp is what dm provision records in a harness: the binary that wrote the
// files and the digest of each. A harness with a stamp can be told current
// from stale without a checkout to compare against.
type stamp struct {
	Harness string `json:"harness"`
	Version string `json:"version"`
	Commit  string `json:"commit"`
	Files   []File `json:"files"`
}

// written is what an earlier dm installed in a harness, as Check reads it. A
// stamp that is absent or unreadable reads as no record: it never blocks an
// install, and the files themselves then decide current from foreign.
type written struct {
	stamp stamp
	ok    bool
}

// sum returns the digest a stamp recorded for path.
func (w written) sum(path string) (string, bool) {
	if !w.ok {
		return "", false
	}
	for _, f := range w.stamp.Files {
		if f.Path == path {
			return f.Sum, true
		}
	}
	return "", false
}

// usableStamp reads the record a copy install left in dir.
func usableStamp(dir string) written {
	s, err := readStamp(dir)
	if err != nil {
		return written{}
	}
	return written{stamp: s, ok: true}
}

func readStamp(dir string) (stamp, error) {
	b, err := os.ReadFile(filepath.Join(dir, stampName))
	if errors.Is(err, fs.ErrNotExist) {
		return stamp{}, errNoStamp
	}
	if err != nil {
		return stamp{}, err
	}
	var s stamp
	if err := json.Unmarshal(b, &s); err != nil {
		return stamp{}, fmt.Errorf("provision: %s: %w", filepath.Join(dir, stampName), err)
	}
	return s, nil
}

// writeStamp records the install after the files are in place. The rename
// makes it all or nothing: a reader never sees half a stamp.
func writeStamp(h Harness, targets []Target) error {
	s := stamp{Harness: h.Name, Version: version.Version, Commit: version.Commit}
	for _, t := range targets {
		s.Files = append(s.Files, t.Files...)
	}
	sort.Slice(s.Files, func(i, j int) bool { return s.Files[i].Path < s.Files[j].Path })
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return fmt.Errorf("provision: stamp %s: %w", h.Name, err)
	}
	b = append(b, '\n')
	path := filepath.Join(h.Dir, stampName)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return fmt.Errorf("provision: stamp %s: %w", h.Name, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("provision: stamp %s: %w", h.Name, err)
	}
	return nil
}

// HarnessState is what a harness directory holds, as dm doctor reports it.
type HarnessState string

const (
	// HarnessAbsent means dm never installed into the harness.
	HarnessAbsent HarnessState = "absent"
	// HarnessCurrent means every file dm wrote is still what this binary
	// carries.
	HarnessCurrent HarnessState = "current"
	// HarnessStale means an older dm wrote the files, or an install is
	// incomplete.
	HarnessStale HarnessState = "stale"
	// HarnessForeign means the files or the stamp say something other than
	// dm wrote them: a hand copy, or an edit since.
	HarnessForeign HarnessState = "foreign"
)

// Installed reports what a harness holds without writing anything. It is the
// question dm doctor asks once per harness; the per-target Check is what the
// provision verb prints.
func Installed(h Harness) (HarnessState, error) {
	fi, err := os.Stat(h.Dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return HarnessAbsent, nil
	case err != nil:
		return "", fmt.Errorf("provision: %s: %w", h.Dir, err)
	case !fi.IsDir():
		return "", fmt.Errorf("provision: %s is not a directory (%s)", h.Dir, h.Name)
	}
	p, err := New("", h, ModeCopy)
	if err != nil {
		return "", err
	}
	statuses, err := checkCopies(p)
	if err != nil {
		return "", err
	}
	current, foreign, missing := true, false, true
	for _, s := range statuses {
		switch s.State {
		case StateOK:
			missing = false
		case StateMissing:
			current = false
		default:
			current, missing = false, false
			if s.State == StateForeign {
				foreign = true
			}
		}
	}
	switch {
	case foreign:
		return HarnessForeign, nil
	case current:
		return HarnessCurrent, nil
	case missing && !usableStamp(h.Dir).ok:
		return HarnessAbsent, nil
	}
	return HarnessStale, nil
}

// checkCopies reports each target against the bytes this binary carries. A
// target an older dm wrote is stale, one the operator edited is foreign, and
// one that is short a file is stale, because Apply restores it.
func checkCopies(p Plan) ([]Status, error) {
	w := usableStamp(p.Harness.Dir)
	statuses := make([]Status, 0, len(p.Targets))
	for _, t := range p.Targets {
		state, err := copyState(p.Harness.Dir, t, w)
		if err != nil {
			return nil, err
		}
		statuses = append(statuses, Status{Target: t, State: state})
	}
	return statuses, nil
}

// copyState is the state of one copied target. An older link install reads as
// stale: a copy belongs there now, and Apply takes the link away rather than
// write through it into the checkout.
func copyState(dir string, t Target, w written) (State, error) {
	info, err := os.Lstat(t.Link)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return StateMissing, nil
	case err != nil:
		return "", fmt.Errorf("provision: check %s: %w", t.Link, err)
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		return StateStale, nil
	}
	if t.Kind == KindSkill && !info.IsDir() {
		return StateForeign, nil
	}
	if t.Kind == KindExtension && !info.Mode().IsRegular() {
		return StateForeign, nil
	}
	current := true
	present := make(map[string]string, len(t.Files))
	for _, f := range t.Files {
		b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(f.Path)))
		switch {
		case errors.Is(err, fs.ErrNotExist):
			current = false
			continue
		case err != nil:
			return "", fmt.Errorf("provision: check %s: %w", t.Link, err)
		}
		sum := digest(b)
		present[f.Path] = sum
		if sum != f.Sum {
			current = false
		}
	}
	if current {
		return StateOK, nil
	}
	stale := true
	for path, sum := range present {
		if want, ok := w.sum(path); !ok || want != sum {
			stale = false
			break
		}
	}
	if stale {
		return StateStale, nil
	}
	return StateForeign, nil
}

// applyCopies writes the bytes this binary carries, then stamps the harness.
// It refuses the whole plan before writing when a target holds something dm
// did not write.
func applyCopies(p Plan) ([]Change, error) {
	statuses, err := checkCopies(p)
	if err != nil {
		return nil, err
	}
	for _, s := range statuses {
		if s.State == StateForeign {
			return nil, fmt.Errorf("%w: %s", ErrForeignTarget, s.Target.Link)
		}
	}
	changes := make([]Change, 0, len(p.Targets))
	for i, t := range p.Targets {
		before := statuses[i].State
		if before == StateStale {
			fi, err := os.Lstat(t.Link)
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return changes, fmt.Errorf("provision: apply %s: %w", t.Link, err)
			}
			if fi != nil && fi.Mode()&fs.ModeSymlink != 0 {
				// Writing through an older link would edit the checkout.
				if err := os.Remove(t.Link); err != nil {
					return changes, fmt.Errorf("provision: apply %s: %w", t.Link, err)
				}
			}
		}
		wrote := false
		for _, f := range t.Files {
			dest := filepath.Join(p.Harness.Dir, filepath.FromSlash(f.Path))
			b, err := fs.ReadFile(kit.FS, f.from)
			if err != nil {
				return changes, fmt.Errorf("provision: embedded kit: %w", err)
			}
			if cur, err := os.ReadFile(dest); err == nil && digest(cur) == f.Sum {
				continue
			}
			if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
				return changes, fmt.Errorf("provision: apply %s: %w", dest, err)
			}
			if err := os.WriteFile(dest, b, 0o644); err != nil {
				return changes, fmt.Errorf("provision: apply %s: %w", dest, err)
			}
			wrote = true
		}
		action := ActionUnchanged
		switch {
		case before == StateMissing:
			action = ActionCreated
		case wrote || before == StateStale:
			action = ActionReplaced
		}
		changes = append(changes, Change{Target: t, Action: action})
	}
	if err := pruneCopies(p); err != nil {
		return changes, err
	}
	if err := writeStamp(p.Harness, p.Targets); err != nil {
		return changes, err
	}
	return changes, nil
}

// pruneCopies removes a file an earlier stamp recorded that this kit no longer
// holds. A file the operator changed after dm wrote it stays.
func pruneCopies(p Plan) error {
	w := usableStamp(p.Harness.Dir)
	if !w.ok {
		return nil
	}
	keep := make(map[string]bool)
	for _, t := range p.Targets {
		for _, f := range t.Files {
			keep[f.Path] = true
		}
	}
	for _, f := range w.stamp.Files {
		if keep[f.Path] {
			continue
		}
		dest := filepath.Join(p.Harness.Dir, filepath.FromSlash(f.Path))
		b, err := os.ReadFile(dest)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			continue
		case err != nil:
			return fmt.Errorf("provision: prune %s: %w", dest, err)
		}
		if digest(b) != f.Sum {
			continue
		}
		if err := os.Remove(dest); err != nil {
			return fmt.Errorf("provision: prune %s: %w", dest, err)
		}
		pruneEmpty(filepath.Dir(dest), p.Harness.Dir)
	}
	return nil
}

// removeCopies takes away every file dm wrote at a target, and an older link
// install too when it points into the checkout. A file the operator changed is
// kept, and so is anything dm did not write.
func removeCopies(p Plan) ([]Change, error) {
	w := usableStamp(p.Harness.Dir)
	changes := make([]Change, 0, len(p.Targets))
	keptAny := false
	for _, t := range p.Targets {
		removed, kept := false, false
		if fi, err := os.Lstat(t.Link); err == nil && fi.Mode()&fs.ModeSymlink != 0 {
			points, err := linkTarget(t.Link)
			if err != nil {
				return changes, fmt.Errorf("provision: remove %s: %w", t.Link, err)
			}
			if p.RepoRoot != "" && insideRoot(p.RepoRoot, points) {
				if err := os.Remove(t.Link); err != nil {
					return changes, fmt.Errorf("provision: remove %s: %w", t.Link, err)
				}
				removed = true
			} else {
				kept = true
			}
		}
		for _, f := range copyRecords(t, p.Harness.Dir, w) {
			dest := filepath.Join(p.Harness.Dir, filepath.FromSlash(f.Path))
			b, err := os.ReadFile(dest)
			switch {
			case errors.Is(err, fs.ErrNotExist):
				continue
			case err != nil:
				return changes, fmt.Errorf("provision: remove %s: %w", dest, err)
			}
			sum := digest(b)
			owned := sum == f.Sum
			if !owned {
				if want, ok := w.sum(f.Path); ok && want == sum {
					owned = true
				}
			}
			if !owned {
				kept = true
				continue
			}
			if err := os.Remove(dest); err != nil {
				return changes, fmt.Errorf("provision: remove %s: %w", dest, err)
			}
			pruneEmpty(filepath.Dir(dest), p.Harness.Dir)
			removed = true
		}
		action := ActionUnchanged
		switch {
		case kept:
			action = ActionKept
			keptAny = true
		case removed:
			action = ActionRemoved
		}
		changes = append(changes, Change{Target: t, Action: action})
	}
	if !keptAny {
		err := os.Remove(filepath.Join(p.Harness.Dir, stampName))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return changes, fmt.Errorf("provision: remove stamp: %w", err)
		}
	}
	return changes, nil
}

// copyRecords is what dm can own at one target: the kit's files, plus a file
// an earlier stamp recorded under the same path that this kit no longer holds.
func copyRecords(t Target, dir string, w written) []File {
	records := append([]File(nil), t.Files...)
	if !w.ok {
		return records
	}
	rel, err := filepath.Rel(dir, t.Link)
	if err != nil {
		return records
	}
	scope := filepath.ToSlash(rel)
	seen := make(map[string]bool, len(t.Files))
	for _, f := range t.Files {
		seen[f.Path] = true
	}
	for _, f := range w.stamp.Files {
		if seen[f.Path] {
			continue
		}
		if f.Path == scope || strings.HasPrefix(f.Path, scope+"/") {
			records = append(records, f)
		}
	}
	return records
}

// pruneEmpty removes dir while it is empty, walking up to stop. It stops at
// stop itself, so the harness directory and its parents survive.
func pruneEmpty(dir, stop string) {
	stop = filepath.Clean(stop)
	for {
		dir = filepath.Clean(dir)
		if dir == stop || !strings.HasPrefix(dir, stop+string(filepath.Separator)) {
			return
		}
		if err := os.Remove(dir); err != nil {
			return
		}
		dir = filepath.Dir(dir)
	}
}

// digest is the hex sha256 of b, the form a plan and a stamp record.
func digest(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
