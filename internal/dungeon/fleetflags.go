package dungeon

// The flags a sweep carries, and the refusal that says when a flag needs --all.

import (
	"flag"
	"fmt"
	"io"
	"strings"
)

// fleetOpts is what a sweep was told: one plan or none, one state or none, and
// the encounters an operator named.
type fleetOpts struct {
	planPath  string
	statePath string
	only      []string
	stderr    io.Writer
}

// refusal is the --all combination that cannot be honoured, or "".
func (f fleetOpts) refusal() string {
	switch {
	case f.planPath != "":
		return "--all sweeps every encounter, so --plan does not apply"
	case f.statePath != "":
		return "--all keeps one state per encounter, so --state does not apply"
	}
	return ""
}

// nameList is --only: repeatable, and comma separated inside one value, so
// `--only a --only b` and `--only a,b` reach the same targets. set records that
// the flag was typed at all, because an empty --only is a mistake, not a sweep
// of everything.
type nameList struct {
	names []string
	set   bool
}

func onlyFlag(fs *flag.FlagSet) *nameList {
	l := &nameList{}
	fs.Var(l, "only", "name the encounters a sweep means: repeat or comma separate")
	return l
}

// onlyGuard refuses --only where it cannot mean anything. A single plan is
// named with --plan, and a name that is not a name cannot filter.
func onlyGuard(l *nameList, all bool, stderr io.Writer) int {
	if !l.set {
		return 0
	}
	if !all {
		fmt.Fprintln(stderr, "dungeon: --only names the encounters a sweep means, so it needs --all")
		fmt.Fprintln(stderr, "dungeon: name one plan with --plan")
		return 2
	}
	if len(l.names) == 0 {
		fmt.Fprintln(stderr, "dungeon: --only needs an encounter name")
		return 2
	}
	return 0
}

func (l *nameList) String() string { return strings.Join(l.names, ",") }

func (l *nameList) Set(v string) error {
	l.set = true
	for _, name := range strings.Split(v, ",") {
		if name = strings.TrimSpace(name); name != "" {
			l.names = append(l.names, name)
		}
	}
	return nil
}
