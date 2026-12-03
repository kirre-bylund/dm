package dungeon

// The commands live with the router: they parse flags and print, and they hand
// the work to internal/dispatch.

import (
	"context"
	"dm/internal/fleet"
	"fmt"
	"io"

	"dm/internal/dispatch"
	"dm/internal/plan"
)

func downCmd(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := newFlagSet("down", stderr)
	planPath, statePath := planFlags(fs)
	backend := muxFlag(fs)
	force := fs.Bool("force", false, "stop lanes that are still working")
	rest, err := parseMixed(fs, args)
	if err != nil {
		return 2
	}
	if code := muxGuard(*backend, stderr); code != 0 {
		return code
	}
	if len(rest) > 0 {
		*planPath = rest[0]
	}
	p, code := loadPlanFor(fs, planPath, stderr)
	if code != 0 {
		return code
	}
	if *statePath == "" {
		*statePath = plan.StatePath(*planPath)
	}
	lock, code := lockState(*statePath, "down", stderr)
	if code != 0 {
		return code
	}
	defer func() { _ = lock.Release() }()
	st, err := plan.LoadState(*statePath)
	if err != nil {
		fmt.Fprintf(stderr, "dungeon: %v\n", err)
		return 2
	}
	if st.Encounter != "" && st.Encounter != p.Encounter {
		fmt.Fprintf(stderr, "dungeon: %s holds encounter %q, the plan is %q\n",
			*statePath, st.Encounter, p.Encounter)
		return 2
	}
	h, err := fleet.Open(*backend)
	if err != nil {
		fmt.Fprintf(stderr, "dungeon: %v\n", err)
		return 2
	}

	opts := dispatch.DownOpts{Plan: p, State: &st, Force: *force, Out: stdout}
	stopped, refused, err := dispatch.Down(ctx, h, opts)
	if err != nil {
		fmt.Fprintf(stderr, "dungeon: %v\n", err)
		return 2
	}
	if err := plan.SaveState(*statePath, st); err != nil {
		fmt.Fprintf(stderr, "dungeon: %v\n", err)
		return 2
	}
	fmt.Fprintf(stdout, "stopped %d minions, %d still running\n", len(stopped), len(refused))
	if len(refused) > 0 {
		return 1
	}
	fmt.Fprintf(stdout, "the plan, the state, the briefs and the reports are still in %s\n",
		dispatch.StatePathDir(*statePath))
	return 0
}
