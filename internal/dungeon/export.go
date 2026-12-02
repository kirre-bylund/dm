package dungeon

// export writes the record of an encounter as one page. It reads no session: a
// finished encounter has no live agent, and the state's own pane hint is what a
// reader wants to see anyway.

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"dm/internal/browser"
	"dm/internal/plan"
	"dm/internal/planview"
)

// exportDefaultName is the page written when -o names nothing. It sits beside
// the state, so it lives as long as the record it renders and `dm plan clear`
// keeps it.
const exportDefaultName = "export.html"

func exportCmd(args []string, stdout, stderr io.Writer) int {
	fs := newFlagSet("export", stderr)
	planPath, statePath := planFlags(fs)
	out := fs.String("o", "", "write the page here; - for stdout (default: "+exportDefaultName+" beside the state)")
	open := fs.Bool("open", false, "open the written page in the browser")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintln(stderr, "dungeon: export reads one encounter; it takes no argument")
		return 2
	}
	if *open && *out == "-" {
		fmt.Fprintln(stderr, "dungeon: --open needs a file; -o - writes to stdout")
		return 2
	}
	p, code := loadPlanFor(fs, planPath, stderr)
	if code != 0 {
		return code
	}
	if *statePath == "" {
		*statePath = plan.StatePath(*planPath)
	}
	st, err := plan.LoadState(*statePath)
	if err != nil {
		fmt.Fprintf(stderr, "dungeon: %v\n", err)
		return 2
	}
	// A state from another run would render one encounter's units over another
	// plan. The export refuses rather than guessing.
	if st.Encounter != "" && st.Encounter != p.Encounter {
		fmt.Fprintf(stderr, "dungeon: %s holds encounter %q, the plan is %q\n",
			*statePath, st.Encounter, p.Encounter)
		return 2
	}

	var page bytes.Buffer
	err = planview.Export(planview.ExportOptions{
		PlanPath:  *planPath,
		StatePath: *statePath,
		Out:       &page,
	})
	if err != nil {
		fmt.Fprintf(stderr, "dungeon: %v\n", err)
		return 2
	}

	if *out == "-" {
		if _, err := stdout.Write(page.Bytes()); err != nil {
			fmt.Fprintf(stderr, "dungeon: %v\n", err)
			return 1
		}
		return 0
	}
	path := *out
	if path == "" {
		path = filepath.Join(plan.EncounterDir(*planPath), exportDefaultName)
	}
	if err := os.WriteFile(path, page.Bytes(), 0o644); err != nil {
		fmt.Fprintf(stderr, "dungeon: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "wrote %s\n", path)
	if *open {
		if err := browser.Open(path); err != nil {
			fmt.Fprintf(stderr, "dungeon: cannot open %s: %v\n", path, err)
		}
	}
	return 0
}
