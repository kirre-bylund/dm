package dungeon

// The view and fleet verbs live with the router: they parse flags, resolve the
// encounter, and hand the frame to internal/planview.

import (
	"context"
	"fmt"
	"io"
	"time"

	"dm/internal/plan"
	"dm/internal/planview"
)

func viewCmd(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := newFlagSet("view", stderr)
	planPath, statePath := planFlags(fs)
	interval := fs.Duration("interval", 2*time.Second, "how often to re-read the plan, the state and the multiplexer")
	backend := muxFlag(fs)
	once := fs.Bool("once", false, "print one frame and exit")
	width := fs.Int("width", 100, "frame width for --once")
	height := fs.Int("height", 30, "frame height for --once")
	mode := fs.String("mode", "tree", "tree or sections")
	detail := fs.String("detail", "", "open the detail pane for this unit (with --once)")
	hide := fs.Bool("hide-settled", false, "hide done and canceled units")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if code := muxGuard(*backend, stderr); code != 0 {
		return code
	}
	if fs.NArg() > 0 {
		*planPath = fs.Arg(0)
	}
	explicit := fs.NArg() > 0 || *planPath != ""
	var found []plan.Encounter
	if !explicit {
		found = plan.DiscoverPlans()
		switch len(found) {
		case 0:
			*planPath = plan.DefaultPlan()
		case 1:
			*planPath = found[0].Path
			found = nil
		}
	}
	if *statePath == "" {
		*statePath = plan.StatePath(*planPath)
	}
	if *mode != "tree" && *mode != "sections" {
		fmt.Fprintf(stderr, "dungeon: mode must be tree or sections, not %q\n", *mode)
		return 2
	}
	if len(found) > 1 && (*once || *detail != "" || !planview.IsTerminal(stdout)) {
		fmt.Fprintf(stderr, "dungeon: %d encounters under %s\n", len(found), plan.ShortPath(plan.EncounterDir(found[0].Path)))
		plan.PrintEncounters(stderr, found)
		fmt.Fprintln(stderr, "pass --plan to choose one")
		return 2
	}
	return planview.Run(ctx, planview.ViewOptions{
		PlanPath: *planPath, StatePath: *statePath, Interval: *interval, Backend: *backend,
		Once: *once, Width: *width, Height: *height, Mode: *mode, Detail: *detail,
		HideSettled: *hide, Choosing: found, Out: stdout, ErrOut: stderr,
	})
}

func fleetCmd(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := newFlagSet("fleet", stderr)
	interval := fs.Duration("interval", 2*time.Second, "how often to re-read the fleet")
	backend := muxFlag(fs)
	once := fs.Bool("once", false, "print one frame and exit")
	asJSON := fs.Bool("json", false, "print the fleet model as JSON")
	width := fs.Int("width", 120, "frame width for --once")
	height := fs.Int("height", 30, "frame height for --once")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if code := muxGuard(*backend, stderr); code != 0 {
		return code
	}
	if fs.NArg() > 0 {
		fmt.Fprintln(stderr, "dungeon: fleet reads every encounter; it takes no plan")
		return 2
	}
	return planview.RunFleet(ctx, planview.FleetOptionsVM{
		Interval: *interval, Backend: *backend, Once: *once, AsJSON: *asJSON,
		Width: *width, Height: *height, Out: stdout, ErrOut: stderr,
	})
}
