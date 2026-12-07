package dungeon

// The view and fleet verbs live with the router: they parse flags, resolve the
// encounter, and hand the frame to internal/planview.

import (
	"context"
	"fmt"
	"io"
	"sync"
	"time"

	"dm/internal/dispatch"
	"dm/internal/fleet"
	"dm/internal/plan"
	"dm/internal/planview"
	"dm/internal/tui"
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
	if len(found) > 1 && (*once || *detail != "" || !tui.IsTerminal(stdout)) {
		fmt.Fprintf(stderr, "dungeon: %d encounters under %s\n", len(found), plan.ShortPath(plan.EncounterDir(found[0].Path)))
		plan.PrintEncounters(stderr, found)
		fmt.Fprintln(stderr, "pass --plan to choose one")
		return 2
	}
	return planview.Run(ctx, planview.ViewOptions{
		Session:  session(),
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
	all := fs.Bool("all", false, "gather every plan in the session, across repos")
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
	opts := planview.FleetOptionsVM{
		Session:  session(),
		Interval: *interval, Backend: *backend, Once: *once, AsJSON: *asJSON,
		Width: *width, Height: *height, Out: stdout, ErrOut: stderr,
	}
	if *all {
		// The roots are read per refresh, so a repo that starts a plan while the
		// view is open appears without a restart. A settled plan has nothing to
		// show in an aggregate, so --all hides it.
		opts.Roots = fleetRoots(ctx, *backend, stderr)
		opts.RunningOnly = true
	}
	return planview.RunFleet(ctx, opts)
}

// fleetRootsTimeout bounds one roots read. The read runs on every refresh, so a
// session that answers nothing must not hold a frame.
const fleetRootsTimeout = 5 * time.Second

// fleetRoots is the --all roots read. It opens the backend and asks for every
// repo the session's panes work in, with a short timeout.
//
// A read that fails is a notice and an empty, non-nil list: the view then shows
// no plans instead of falling back to the cwd's, which is the one thing --all
// must not do. The notice is printed once per distinct failure, because a tick
// repeats it and a line per tick would wreck the frame it is drawn under.
//
// The closure is called from a goroutine per refresh and the loop keeps no
// pending guard, so a scan that outlives the interval overlaps the next one. The
// last notice is the only state here, and the lock is what makes it one: a tick
// that repeats a failure must not print it again, and two ticks must not race on
// the memory that decides.
func fleetRoots(ctx context.Context, backend string, errOut io.Writer) func() []string {
	var mu sync.Mutex
	var last string
	return func() []string {
		roots, err := readRoots(ctx, backend)
		if err == nil {
			mu.Lock()
			last = ""
			mu.Unlock()
			return roots
		}
		text := "dungeon: cannot read the session's repos: " + err.Error()
		mu.Lock()
		fresh := text != last
		last = text
		mu.Unlock()
		if fresh {
			fmt.Fprintln(errOut, text)
		}
		return []string{}
	}
}

// readRoots is one bounded read of the session's repos.
func readRoots(ctx context.Context, backend string) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, fleetRootsTimeout)
	defer cancel()
	h, err := fleet.Open(backend)
	if err != nil {
		return nil, err
	}
	return h.Roots(ctx)
}

// session hands the view the two things it may not reach for itself: the fleet
// client and the engine's focus. The view names neither package, so a
// presentation package still imports no service.
func session() planview.Session {
	return planview.Session{
		Open: func(backend string) (planview.Fleet, error) {
			return fleet.Open(backend)
		},
		FocusLane: func(ctx context.Context, f planview.Fleet, agent, hint string) error {
			// The view was handed a fleet.Client; the engine takes that type, so
			// the router is the one place that puts it back.
			h, ok := f.(fleet.Client)
			if !ok {
				return fmt.Errorf("dungeon: the view holds a %T, not a fleet client", f)
			}
			return dispatch.FocusLane(ctx, h, agent, hint)
		},
	}
}
