package dungeon

import (
	"dm/internal/plan"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// link and attach keep something outside the plan with a unit: a url the view
// opens, and a file the detail pane shows.

func linkCmd(args []string, stdout, stderr io.Writer) int {
	fs := newFlagSet("link", stderr)
	planPath, statePath := planFlags(fs)
	clear := fs.Bool("clear", false, "forget the link")
	rest, err := parseMixed(fs, args)
	if err != nil {
		return 2
	}
	if len(rest) < 1 || (len(rest) < 2 && !*clear) {
		fmt.Fprintln(stderr, "usage: dm plan link <unit> <url> | --clear")
		return 2
	}
	unit := rest[0]
	raw := ""
	if len(rest) > 1 {
		raw = rest[1]
	}
	if *clear {
		raw = ""
	}

	p, code := loadPlanFor(fs, planPath, stderr)
	if code != 0 {
		return code
	}
	if _, ok := plan.FindUnit(p, unit); !ok {
		fmt.Fprintf(stderr, "dungeon: unit %q is not in %s\n", unit, *planPath)
		return 2
	}
	if *statePath == "" {
		*statePath = plan.StatePath(*planPath)
	}
	lock, code := lockState(*statePath, "link", stderr)
	if code != 0 {
		return code
	}
	defer func() { _ = lock.Release() }()
	st, err := plan.LoadState(*statePath)
	if err != nil {
		fmt.Fprintf(stderr, "dungeon: %v\n", err)
		return 2
	}
	if st.Encounter == "" {
		st.Encounter = p.Encounter
	}
	if st.Encounter != p.Encounter {
		fmt.Fprintf(stderr, "dungeon: %s holds encounter %q, the plan is %q\n", *statePath, st.Encounter, p.Encounter)
		return 2
	}
	if err := st.SetLink(unit, raw); err != nil {
		fmt.Fprintf(stderr, "dungeon: %v\n", err)
		return 2
	}
	if err := plan.SaveState(*statePath, st); err != nil {
		fmt.Fprintf(stderr, "dungeon: %v\n", err)
		return 2
	}
	if raw == "" {
		fmt.Fprintf(stdout, "%s link cleared\n", unit)
		return 0
	}
	fmt.Fprintf(stdout, "%s %s\n", unit, st.Units[unit].Link)
	return 0
}

func attachCmd(args []string, stdout, stderr io.Writer) int {
	fs := newFlagSet("attach", stderr)
	planPath, statePath := planFlags(fs)
	rest, err := parseMixed(fs, args)
	if err != nil {
		return 2
	}
	if len(rest) != 2 {
		fmt.Fprintln(stderr, "usage: dm plan attach <unit> <path>")
		return 2
	}
	unit, path := rest[0], rest[1]

	p, code := loadPlanFor(fs, planPath, stderr)
	if code != 0 {
		return code
	}
	if _, ok := plan.FindUnit(p, unit); !ok {
		fmt.Fprintf(stderr, "dungeon: unit %q is not in %s\n", unit, *planPath)
		return 2
	}
	if *statePath == "" {
		*statePath = plan.StatePath(*planPath)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		fmt.Fprintf(stderr, "dungeon: %v\n", err)
		return 2
	}
	if info, err := os.Stat(abs); err != nil || info.IsDir() {
		fmt.Fprintf(stderr, "dungeon: %s is not a readable file\n", path)
		return 2
	}
	lock, code := lockState(*statePath, "attach", stderr)
	if code != 0 {
		return code
	}
	defer func() { _ = lock.Release() }()
	st, err := plan.LoadState(*statePath)
	if err != nil {
		fmt.Fprintf(stderr, "dungeon: %v\n", err)
		return 2
	}
	if st.Encounter == "" {
		st.Encounter = p.Encounter
	}
	if st.Encounter != p.Encounter {
		fmt.Fprintf(stderr, "dungeon: %s holds encounter %q, the plan is %q\n",
			*statePath, st.Encounter, p.Encounter)
		return 2
	}
	if err := st.Attach(unit, abs); err != nil {
		fmt.Fprintf(stderr, "dungeon: %v\n", err)
		return 2
	}
	if err := plan.SaveState(*statePath, st); err != nil {
		fmt.Fprintf(stderr, "dungeon: %v\n", err)
		return 2
	}
	fmt.Fprintf(stdout, "%s attached %s\n", unit, abs)
	return 0
}
