package plan

import (
	"dm/internal/cells"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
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

// DiscoverPlansIn lists every encounter under root's .dungeon directory. The
// rail uses it for a pane whose cwd is not the rail's cwd; a viewer that serves
// several checkouts reads each root with it.
func DiscoverPlansIn(root string) []Encounter {
	return discoverPlansFrom(filepath.Join(root, ".dungeon"))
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
		width = max(width, cells.RuneLen(ShortPath(e.Path)))
	}
	for _, e := range found {
		name := e.Name
		if e.Err != nil {
			name = "unreadable"
		}
		fmt.Fprintf(w, "  %s  %s\n", Pad(ShortPath(e.Path), width), name)
	}
}

func ShortHash(h string) string {
	if len(h) > 12 {
		return h[:12]
	}
	return h
}
