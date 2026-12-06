package dungeon

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"dm/internal/dispatch"
	"dm/internal/fleet"
	"dm/internal/plan"
	"dm/internal/planview"
)

// Run is the binary's entry point: it runs the verb in args and returns the
// code the process exits with.
func Run(args []string) int {
	return run(args, os.Stdout, os.Stderr)
}

// Exit codes are part of the contract: 0 clean, 1 findings, 2 could not run.
func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		usage(stderr)
		return 2
	}
	ctx, stopCtx := sweepContext(args[0])
	defer stopCtx()

	if code := nestedGuard(args[0], stderr); code != 0 {
		return code
	}

	switch args[0] {
	case "check":
		return check(args[1:], stdout, stderr)
	case "status":
		return statusCmd(ctx, args[1:], stdout, stderr)
	case "set":
		return setCmd(ctx, args[1:], stdout, stderr)
	case "edit":
		return editCmd(args[1:], stdout, stderr)
	case "view":
		return viewCmd(ctx, args[1:], stdout, stderr)
	case "fleet":
		return fleetCmd(ctx, args[1:], stdout, stderr)
	case "rail":
		fmt.Fprintln(stderr, "rail is retired; dm owns the agent rail.")
		return 2
	case "osc-sink":
		return planview.OSCSinkCmd(args[1:], stderr)
	case "link":
		return linkCmd(args[1:], stdout, stderr)
	case "attach":
		return attachCmd(args[1:], stdout, stderr)
	case "init":
		return initCmd(args[1:], stdout, stderr)
	case "up":
		return upCmd(ctx, args[1:], stdout, stderr)
	case "next":
		return nextCmd(ctx, args[1:], stdout, stderr)
	case "land":
		return landOrFleet(ctx, args[1:], stdout, stderr)
	case "down":
		return downCmd(ctx, args[1:], stdout, stderr)
	case "clear":
		return clearCmd(ctx, args[1:], stdout, stderr)
	case "export":
		return exportCmd(args[1:], stdout, stderr)
	case "help", "-h", "--help":
		usage(stdout)
		return 0
	default:
		fmt.Fprintf(stderr, "dungeon: unknown command %q\n", args[0])
		usage(stderr)
		return 2
	}
}

// nestedVerbs are the commands that would start a plan. They refuse in a lane:
// a lane is a unit's worktree, and a plan opened there dispatches a second
// fleet inside the first one's tree.
var nestedVerbs = map[string]bool{"init": true, "up": true, "next": true, "land": true}

// nestedGuard refuses a nested plan. The reason comes from dispatch, which
// reads the lane environment a spawned pane carries and, when there is none,
// the worktree and the state that records it.
func nestedGuard(verb string, stderr io.Writer) int {
	if !nestedVerbs[verb] {
		return 0
	}
	dir, err := os.Getwd()
	if err != nil {
		return 0
	}
	reason := dispatch.NestedLane(dir)
	if reason == "" {
		return 0
	}
	fmt.Fprintf(stderr, "dungeon: %s\n", reason)
	fmt.Fprintln(stderr, "dungeon: a lane does not start a plan; report blocked to the parent and stop")
	return 2
}

// sweepContext carries the signals an operator sends to stop a sweep, for the
// commands that run gates. A gate runs in its own process group, so a signal
// that killed dungeon outright would leave that group alive, writing into the
// worktree after the sweep is gone. Cancelling the context sends the stop on to
// the group. Every other command keeps the plain context it always had.
func sweepContext(name string) (context.Context, context.CancelFunc) {
	switch name {
	case "up", "next", "land":
	default:
		return context.Background(), func() {}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	go func() {
		<-ctx.Done()
		// Hand a second signal back to the default handler, so a command that
		// will not stop can still be killed.
		stop()
	}()
	return ctx, stop
}

func check(args []string, stdout, stderr io.Writer) int {
	fs := newFlagSet("check", stderr)
	asJSON := fs.Bool("json", false, "print findings as a JSON array")
	planPath := planFlag(fs)
	stateFlag(fs)
	pos, err := parseMixed(fs, args)
	if err != nil {
		return 2
	}
	if len(pos) > 0 {
		*planPath = pos[0]
	}

	if code := resolvePlan(fs, planPath, stderr); code != 0 {
		return code
	}
	p, findings, err := plan.LoadPlan(*planPath)
	if err != nil {
		fmt.Fprintf(stderr, "dungeon: %v\n", err)
		return 2
	}
	if findings == nil {
		findings = []plan.Finding{}
	}
	// Advice is not a refusal: check prints it and the plan still runs. A plan
	// that does not validate gets no advice, because it has a problem to read
	// first.
	refuses := plan.Refuses(findings)
	if !refuses {
		findings = append(findings, plan.Advisories(p)...)
	}

	if *asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(findings); err != nil {
			fmt.Fprintf(stderr, "dungeon: %v\n", err)
			return 2
		}
	} else {
		for _, f := range findings {
			if f.Advice() {
				fmt.Fprintf(stdout, "note: %s\n", f)
				continue
			}
			fmt.Fprintln(stdout, f)
		}
		if !refuses {
			fmt.Fprintf(stdout, "ok: %s, %d minions, %d units\n",
				p.Encounter, len(p.Minions), len(p.Units))
		}
	}

	if refuses {
		return 1
	}
	return 0
}

func statusCmd(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := newFlagSet("status", stderr)
	asJSON := fs.Bool("json", false, "print the snapshot as JSON")
	planPath, statePath := planFlags(fs)
	backend := muxFlag(fs)
	pos, err := parseMixed(fs, args)
	if err != nil {
		return 2
	}
	if code := muxGuard(*backend, stderr); code != 0 {
		return code
	}
	if len(pos) > 0 {
		*planPath = pos[0]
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

	snap := plan.BuildSnapshot(p, *planPath, st, fleet.Agents(ctx, *backend))
	plan.MarkPlanDrift(&snap, *planPath, st)
	if *asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(snap); err != nil {
			fmt.Fprintf(stderr, "dungeon: %v\n", err)
			return 2
		}
		return 0
	}
	plan.RenderText(stdout, snap)
	return 0
}

func setCmd(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := newFlagSet("set", stderr)
	note := fs.String("note", "", "why the status changed")
	planPath, statePath := planFlags(fs)
	backend := muxFlag(fs)
	rest, err := parseMixed(fs, args)
	if err != nil {
		return 2
	}
	if code := muxGuard(*backend, stderr); code != 0 {
		return code
	}
	if len(rest) != 3 {
		fmt.Fprintln(stderr, "usage: dm plan set unit|minion <id> <status> [--note text]")
		return 2
	}
	kind, id, status := rest[0], rest[1], rest[2]

	p, code := loadPlanFor(fs, planPath, stderr)
	if code != 0 {
		return code
	}
	if *statePath == "" {
		*statePath = plan.StatePath(*planPath)
	}
	lock, code := lockState(*statePath, "set", stderr)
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

	switch kind {
	case "unit":
		u, ok := plan.FindUnit(p, id)
		if !ok {
			fmt.Fprintf(stderr, "dungeon: unit %q is not in %s\n", id, *planPath)
			return 2
		}
		before := st.UnitStatus(id)
		if err := st.SetUnit(id, status, *note); err != nil {
			fmt.Fprintf(stderr, "dungeon: %v\n", err)
			return 2
		}
		if err := plan.SaveState(*statePath, st); err != nil {
			fmt.Fprintf(stderr, "dungeon: %v\n", err)
			return 2
		}
		fmt.Fprintf(stdout, "%s %s (was %s)\n", id, status, before)
		if status == "working" && u.Minion != "" {
			if _, live := fleet.Agents(ctx, *backend)[u.Minion]; !live {
				fmt.Fprintf(stderr, "warning: minion %q has no live agent, so nothing is in that pane\n", u.Minion)
			}
		}
	case "minion":
		if _, ok := plan.FindMinion(p, id); !ok {
			fmt.Fprintf(stderr, "dungeon: minion %q is not in %s\n", id, *planPath)
			return 2
		}
		before := st.MinionStatus(id)
		if err := st.SetMinion(id, status, *note); err != nil {
			fmt.Fprintf(stderr, "dungeon: %v\n", err)
			return 2
		}
		if err := plan.SaveState(*statePath, st); err != nil {
			fmt.Fprintf(stderr, "dungeon: %v\n", err)
			return 2
		}
		fmt.Fprintf(stdout, "%s %s (was %s)\n", id, status, before)
	default:
		fmt.Fprintf(stderr, "dungeon: set takes unit or minion, not %q\n", kind)
		return 2
	}
	return 0
}

func upCmd(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := newFlagSet("up", stderr)
	var statePath string
	o, planPath := dispatchFlags(fs, &statePath)
	noDispatch := fs.Bool("no-dispatch", false, "spawn the minions and stop")
	split := fs.String("split", "", "override the plan's split direction: right, down, left, up")
	all := fs.Bool("all", false, "spawn every encounter")
	only := onlyFlag(fs)
	rest, err := parseMixed(fs, args)
	if err != nil {
		return 2
	}
	if code := muxGuard(o.Backend, stderr); code != 0 {
		return code
	}
	if code := onlyGuard(only, *all, stderr); code != 0 {
		return code
	}
	if len(rest) > 0 {
		*planPath = rest[0]
	}
	o.Out = stdout
	if *all {
		return upAllCmd(ctx, upAllInput{
			opts:       *o,
			flags:      fleetOpts{planPath: *planPath, statePath: statePath, only: only.names, stderr: stderr},
			split:      *split,
			noDispatch: *noDispatch,
		})
	}
	if code := resolvePlanIn(fs, planPath, stderr, true); code != 0 {
		return code
	}
	p, code := loadValidPlan(*planPath, stderr)
	if code != 0 {
		return code
	}
	if statePath == "" {
		statePath = plan.StatePath(*planPath)
	}
	lock, code := lockState(statePath, "up", stderr)
	if code != 0 {
		return code
	}
	defer func() { _ = lock.Release() }()
	st, resolved, code := upState(p, *planPath, statePath, stderr)
	if code != 0 {
		return code
	}
	return spawnUp(ctx, upInput{
		opts:     *o,
		plan:     p,
		state:    st,
		planPath: *planPath, statePath: resolved, split: *split,
		noDispatch: *noDispatch, out: stdout, errOut: stderr,
	})
}

// upInput is what an up hands to dispatch once its flags and its state are
// read.
type upInput struct {
	opts       dispatch.DispatchOpts
	plan       plan.Plan
	state      plan.State
	planPath   string
	statePath  string
	split      string
	noDispatch bool
	out        io.Writer
	errOut     io.Writer
}

// upState loads the state an up writes: defaulted beside the plan, judged
// against the plan's encounter, and carrying the hash it was dispatched from.
// The path it settled on comes back, because that is where it is saved.
func upState(p plan.Plan, planPath, statePath string, stderr io.Writer) (plan.State, string, int) {
	if statePath == "" {
		statePath = plan.StatePath(planPath)
	}
	st, err := plan.LoadState(statePath)
	if err != nil {
		fmt.Fprintf(stderr, "dungeon: %v\n", err)
		return plan.State{}, statePath, 2
	}
	if st.Encounter == "" {
		st.Encounter = p.Encounter
	}
	if st.Encounter != p.Encounter {
		fmt.Fprintf(stderr, "dungeon: %s holds encounter %q, the plan is %q\n",
			statePath, st.Encounter, p.Encounter)
		return plan.State{}, statePath, 2
	}
	h, err := plan.PlanHash(planPath)
	if err != nil {
		fmt.Fprintf(stderr, "dungeon: %v\n", err)
		return plan.State{}, statePath, 2
	}
	st.PlanHash = h
	return st, statePath, 0
}

// spawnUp opens the fleet, spawns the minions and, unless the operator asked to
// stop there, runs the first next round.
func spawnUp(ctx context.Context, in upInput) int {
	mx, err := fleet.Open(in.opts.Backend)
	if err != nil {
		fmt.Fprintf(in.errOut, "dungeon: %v\n", err)
		return 2
	}
	res, err := dispatch.SpawnMinions(ctx, mx, dispatch.SpawnInput{
		PlanPath: in.planPath, Plan: in.plan, State: &in.state, Split: in.split, Out: in.out,
	})
	if err != nil {
		fmt.Fprintf(in.errOut, "dungeon: %v\n", err)
		return 2
	}
	if err := plan.SaveState(in.statePath, in.state); err != nil {
		fmt.Fprintf(in.errOut, "dungeon: %v\n", err)
		return 2
	}
	fmt.Fprintln(in.out, res)
	if in.noDispatch || len(res.Failed) > 0 {
		return 0
	}

	in.opts.PlanPath, in.opts.StatePath, in.opts.Out = in.planPath, in.statePath, in.out
	d, err := dispatch.Next(ctx, mx, in.opts, in.plan, &in.state)
	if err != nil {
		fmt.Fprintf(in.errOut, "dungeon: %v\n", err)
		return 2
	}
	fmt.Fprint(in.out, d)
	return 0
}

func nextCmd(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := newFlagSet("next", stderr)
	var statePath string
	o, planPath := dispatchFlags(fs, &statePath)
	dryRun := fs.Bool("dry-run", false, "say what would be dispatched")
	force := fs.Bool("force", false, "accept a plan edited after dispatch")
	all := fs.Bool("all", false, "sweep every encounter")
	once := fs.Bool("once", false, "run one round and return: settle, dispatch what is ready, stop")
	asJSON := fs.Bool("json", false, "print the round's digest as JSON, with --once")
	only := onlyFlag(fs)
	rest, err := parseMixed(fs, args)
	if err != nil {
		return 2
	}
	if code := muxGuard(o.Backend, stderr); code != 0 {
		return code
	}
	if code := onlyGuard(only, *all, stderr); code != 0 {
		return code
	}
	if *asJSON && !*once {
		fmt.Fprintln(stderr, "dungeon: --json prints one round, so it needs --once")
		return 2
	}
	if *once && *all {
		fmt.Fprintln(stderr, "dungeon: --once runs one encounter's round; pass --plan, not --all")
		return 2
	}
	if len(rest) > 0 {
		*planPath = rest[0]
	}
	o.Out, o.DryRun, o.Force = stdout, *dryRun, *force
	if *all {
		return nextAllCmd(ctx, *o, fleetOpts{planPath: *planPath, statePath: statePath, only: only.names, stderr: stderr})
	}
	if code := resolvePlanIn(fs, planPath, stderr, true); code != 0 {
		return code
	}
	p, code := loadValidPlan(*planPath, stderr)
	if code != 0 {
		return code
	}
	if statePath == "" {
		statePath = plan.StatePath(*planPath)
	}
	lock, code := lockState(statePath, "next", stderr)
	if code != 0 {
		return code
	}
	defer func() { _ = lock.Release() }()
	st, err := plan.LoadState(statePath)
	if err != nil {
		fmt.Fprintf(stderr, "dungeon: %v\n", err)
		return 2
	}
	if st.Encounter != "" && st.Encounter != p.Encounter {
		fmt.Fprintf(stderr, "dungeon: %s holds encounter %q, the plan is %q\n",
			statePath, st.Encounter, p.Encounter)
		return 2
	}
	o.PlanPath, o.StatePath, o.Out, o.DryRun, o.Force = *planPath, statePath, stdout, *dryRun, *force
	if code := o.GuardPlan(&st, stderr); code != 0 {
		return code
	}

	h, err := fleet.Open(o.Backend)
	if err != nil {
		fmt.Fprintf(stderr, "dungeon: %v\n", err)
		return 2
	}
	if *once {
		// One round: the same step the loop runs, without the wait. A page runs
		// this, and a request cannot hold for the loop's deadline.
		var d dispatch.Digest
		if _, err := dispatch.Step(ctx, h, *o, p, &st, &d); err != nil {
			fmt.Fprintf(stderr, "dungeon: %v\n", err)
			return 2
		}
		if *asJSON {
			enc := json.NewEncoder(stdout)
			enc.SetIndent("", "  ")
			if err := enc.Encode(d); err != nil {
				fmt.Fprintf(stderr, "dungeon: %v\n", err)
				return 2
			}
			return 0
		}
		fmt.Fprint(stdout, d)
		return 0
	}
	d, err := dispatch.Next(ctx, h, *o, p, &st)
	if err != nil {
		fmt.Fprintf(stderr, "dungeon: %v\n", err)
		return 2
	}
	fmt.Fprint(stdout, d)
	return 0
}
