package dungeon

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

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

func usage(w io.Writer) {
	fmt.Fprint(w, `dm plan — a plan that dispatches

  dungeon <verb> is still the same command: it is an alias for dm plan <verb>.

  dm plan init   [--dir path] [--encounter name] [--base branch] [--force]
      Write a starter .dungeon/plan.yaml, and a .dungeon/.gitignore that keeps
      the run out of git while the plan stays in it.

  dm plan check  [--json] [--plan path] [path]
      Validate a plan. Exit 0 clean, 1 findings, 2 unreadable.

  dm plan status [--json] [--plan path] [--state path]
      Who is working, who is not, and which pane they are in.

  dm plan set unit   <id> <status> [--note text]
  dm plan set minion <id> <status> [--note text]
      Record a change. Unit statuses: blocked, failed, working, planned,
      unproven, rejected, done, canceled.
      Minion statuses: spawned, busy, waiting, lost, absent.

  dm plan edit unit <id>   [--minion m] [--goal text] [--accept cmd]
                           [--verdict line] [--paths-add glob]...
                           [--deps-add id|plan#unit]...
  dm plan edit minion <id> [--role r] [--tools list] [--of id] [--worktree name]
      Change the plan without hand-editing yaml. An empty value deletes the
      field. --paths-set and --deps-set replace a list; --paths-rm and
      --deps-rm remove an entry, and refuse one the unit never had. A dep is
      a bare id in this plan, or plan#unit for a unit in another plan, and
      --deps-add, --deps-set and --deps-rm all take either form. An add that
      changes nothing writes nothing. The edit is surgical: comments, blank
      lines and the rest of the file are untouched, and the diff is printed.
      Nothing is written unless the plan still parses and adds no finding.
      --dry-run shows the diff and writes nothing.

  dm plan link <unit> <url> | --clear
      Pin a pull request, review or any http(s) url to a unit. The view shows
      it and opens it with o, whatever the forge.

  dm plan attach <unit> <path>
      Keep a file with a unit: a brief, a report, a handoff note. It shows up
      in the detail pane of dm plan view.

  dm plan up     [--all [--only name]] [--no-dispatch] [--split right|down|left|up]
      Spawn a workspace, a tab per role and a pane per minion. Panes grow to the
      right by default, because tall and narrow beats short and wide; the plan's
      split: field or --split changes it. A writer gets its own worktree on
      <encounter>/<minion>. Worktrunk cuts it when wt is installed, plain git
      otherwise. Idempotent: a live minion is left alone.
      --all spawns every encounter under .dungeon, one workspace each, then runs
      one next --all round. --only names the encounters it means.
      The brief tells each lane to ping the dispatching pane when it stops.

  dm plan next   [--all [--only name]] [--timeout 30m] [--accept-timeout 10m] [--poll 2s]
                 [--dry-run] [--force]
      Settle the lanes that stopped, dispatch the units whose deps landed, and
      wait. The only path to done is the unit's accept command exiting 0.
      --all sweeps every encounter with one mux, one deadline and one poll, and
      prints one block per plan. A plan that does not validate is named and
      skipped, and the rest of the sweep still runs. --only names the
      encounters it means.
      A plan edited after dispatch is refused unless --force.

  dm plan land   [--all [--only name] [--branch name]] [--no-gate] [--plan path]
                 [--state path] [--force] [--accept-timeout 10m]
      Merge the done units into <encounter>/integration in declaration order,
      then run each unit's accept command against the merged result. It never
      touches the base branch and never pushes.
      --all lands every encounter. When two or more plans merged something it
      cuts --branch (default fleet/integration) from the base, merges each
      plan's integration branch in plan-path order, and runs every merged unit's
      accept against the combined tree. Every plan must share one repo root and
      one base. --only names the encounters it means.
      A plan edited after dispatch is refused unless --force.

  dm plan down   [--force] [--plan path] [--state path]
      Close the lanes and the encounter tab. A working lane is refused unless
      --force. The plan, the state, the briefs and the reports stay.

  dm plan clear  [--plan path] [--remove] [--remove-worktrees] [--dry-run]
      Delete the plan of every encounter whose units are all done or
      canceled and whose lanes are gone. The state, the briefs, the reports
      and the sessions stay, because they are the record of what was done;
      --remove deletes those too, including the run of a plan cleared
      earlier. --remove-worktrees deletes the lane worktrees and the
      <encounter>/<minion> branches, which can hold work that never landed,
      so it is never implied. A directory goes only when it is empty, so a
      named encounter leaves nothing behind and the default one leaves
      .dungeon itself alone.

  dm plan view   [--once] [--interval 2s] [--plan path] [--state path]
      The live table. j/k move, g/G ends, d detail, space actions.
      Piped output and --once print one frame instead. With more than one
      encounter under .dungeon and no --plan, view opens a picker.

  dm plan fleet  [--once] [--json] [--interval 2s] [--all]
      Every encounter in one pane, with the selected lane's live output. Work
      in progress leads, then BLOCKED, READY, and the folded FAILED and
      SETTLED runs. Inside a section the unit that moved last leads. j/k move,
      enter detail, space actions, q quits, esc backs out. Piped output and
      --once print one frame instead.
      --all gathers every plan in the session, across repos. It reads the
      repository of every pane, folds a lane worktree into the plan it copies,
      and hides a plan with no unit working, blocked, ready or failed. A read
      that fails shows no plans, never the cwd's.

  dm plan export [-o path] [--plan path] [--state path] [--open]
      Write one self contained HTML page for an encounter: the plan, the run,
      the history, the briefs, the reports and the files attached to a unit.
      -o - writes it to stdout. The default is export.html beside the state,
      which survives the clear that deletes the plan. The page asks for
      nothing: no stylesheet, no font, no script, so it opens offline and
      from a folder nobody serves.

  dm plan rail
      rail is retired; dm owns the agent rail.

A lane refuses init, up, next and land. A spawned lane carries DM_ENCOUNTER,
DM_MINION and DM_UNIT, and a lane worktree is recognised from its branch and
the state that records it. A lane reports blocked, not a second plan.

The plan defaults to `+plan.DefaultPlanPath+`. Extra encounters live at
.dungeon/<name>/plan.yaml, each with its own state. With more than one,
view opens a picker and the other commands require --plan, or --all on up, next
and land to sweep every encounter. --only takes a name once or comma separated
to sweep only the encounters named: the plan's encounter: field, else the
directory holding plan.yaml. It needs --all.

`)
}

// parseMixed lets flags follow positionals. The stdlib flag package stops at
// the first positional, and `dungeon set unit ATOM1 working --note x` is the
// shape people type.
func parseMixed(fs *flag.FlagSet, args []string) ([]string, error) {
	var flags, pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "-") || a == "-" {
			pos = append(pos, a)
			continue
		}
		flags = append(flags, a)
		name := strings.TrimLeft(a, "-")
		if strings.Contains(name, "=") {
			continue
		}
		f := fs.Lookup(name)
		if f == nil {
			continue // let Parse report the unknown flag
		}
		if b, ok := f.Value.(interface{ IsBoolFlag() bool }); ok && b.IsBoolFlag() {
			continue
		}
		if i+1 < len(args) {
			flags = append(flags, args[i+1])
			i++
		}
	}
	if err := fs.Parse(flags); err != nil {
		return nil, err
	}
	return pos, nil
}

func newFlagSet(name string, stderr io.Writer) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	return fs
}

// muxFlag lets a command name a backend. dm is the only one, and the flag is
// kept so an old brief that passes --mux dm still runs. It is read through
// openMux, never here.
func muxFlag(fs *flag.FlagSet) *string {
	return fs.String("mux", "", "the multiplexer backend; dm is the only one")
}

func planFlags(fs *flag.FlagSet) (*string, *string) {
	return planFlag(fs), stateFlag(fs)
}

// planFlag registers --plan. A command that resolves the plan and never reads
// the state path calls it with stateFlag, so every plan command takes the same
// flags.
func planFlag(fs *flag.FlagSet) *string {
	return fs.String("plan", "", "path to the plan")
}

func stateFlag(fs *flag.FlagSet) *string {
	return fs.String("state", "", "path to state.json (default: beside the plan)")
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

	if *asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(findings); err != nil {
			fmt.Fprintf(stderr, "dungeon: %v\n", err)
			return 2
		}
	} else if len(findings) == 0 {
		fmt.Fprintf(stdout, "ok: %s, %d minions, %d units\n",
			p.Encounter, len(p.Minions), len(p.Units))
	} else {
		for _, f := range findings {
			fmt.Fprintln(stdout, f)
		}
	}

	if len(findings) > 0 {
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

// planFlagSet reports whether --plan was passed. An empty value means the
// command has not chosen an encounter yet.
func planFlagSet(fs *flag.FlagSet) bool {
	set := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "plan" {
			set = true
		}
	})
	return set
}

// resolvePlan refuses to guess between encounters. An explicit flag or
// positional wins. With exactly one encounter under .dungeon it uses that one;
// with none it leaves the default path so the error names it.
func resolvePlan(fs *flag.FlagSet, planPath *string, stderr io.Writer) int {
	return resolvePlanIn(fs, planPath, stderr, false)
}

// resolvePlanIn is resolvePlan for a command that also takes --all: its refusal
// names the sweep, because sweeping is the other way to answer the question.
func resolvePlanIn(fs *flag.FlagSet, planPath *string, stderr io.Writer, fleet bool) int {
	if planFlagSet(fs) || *planPath != "" {
		return 0
	}
	found := plan.DiscoverPlans()
	if len(found) == 0 {
		*planPath = plan.DefaultPlan()
		return 0
	}
	if len(found) == 1 {
		*planPath = found[0].Path
		return 0
	}
	if fleet {
		return refuseAmbiguous(found, stderr)
	}
	fmt.Fprintf(stderr, "dungeon: %d encounters under %s\n", len(found), plan.ShortPath(filepath.Dir(found[0].Path)))
	plan.PrintEncounters(stderr, found)
	fmt.Fprintln(stderr, "pass --plan to choose one")
	return 2
}

// refuseAmbiguous is the refusal a command with --all prints: the encounters,
// then both ways out of the choice.
func refuseAmbiguous(found []plan.Encounter, stderr io.Writer) int {
	fmt.Fprintf(stderr, "dungeon: %d encounters under %s\n", len(found), plan.ShortPath(filepath.Dir(found[0].Path)))
	plan.PrintEncounters(stderr, found)
	fmt.Fprintln(stderr, "pass --plan to choose one, or --all to sweep every encounter")
	return 2
}

// loadPlanFor resolves the encounter first, so a nested plan and a refusal are
// decided before anything reads the wrong file.
func loadPlanFor(fs *flag.FlagSet, planPath *string, stderr io.Writer) (plan.Plan, int) {
	if code := resolvePlan(fs, planPath, stderr); code != 0 {
		return plan.Plan{}, code
	}
	return loadValidPlan(*planPath, stderr)
}

// loadValidPlan refuses to work on a plan that does not validate: a status
// table over a broken plan is a lie with columns.
func loadValidPlan(path string, stderr io.Writer) (plan.Plan, int) {
	p, findings, err := plan.LoadPlan(path)
	if err != nil {
		fmt.Fprintf(stderr, "dungeon: %v\n", err)
		return plan.Plan{}, 2
	}
	if len(findings) > 0 {
		for _, f := range findings {
			fmt.Fprintln(stderr, f)
		}
		fmt.Fprintf(stderr, "dungeon: %d findings in %s\n", len(findings), path)
		return plan.Plan{}, 1
	}
	return p, 0
}

func dispatchFlags(fs *flag.FlagSet, statePath *string) (*dispatch.DispatchOpts, *string) {
	o := &dispatch.DispatchOpts{}
	plan := fs.String("plan", "", "path to the plan")
	fs.StringVar(statePath, "state", "", "path to state.json (default: beside the plan)")
	fs.DurationVar(&o.Timeout, "timeout", 30*time.Minute, "how long next may wait for lanes")
	fs.DurationVar(&o.AcceptTimeout, "accept-timeout", 10*time.Minute, "how long one accept command may run")
	fs.DurationVar(&o.Poll, "poll", 2*time.Second, "how often to look at the lanes")
	fs.StringVar(&o.Backend, "mux", "", "the multiplexer backend; dm is the only one")
	return o, plan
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
	st, err := plan.LoadState(statePath)
	if err != nil {
		fmt.Fprintf(stderr, "dungeon: %v\n", err)
		return 2
	}
	if st.Encounter == "" {
		st.Encounter = p.Encounter
	}
	if st.Encounter != p.Encounter {
		fmt.Fprintf(stderr, "dungeon: %s holds encounter %q, the plan is %q\n",
			statePath, st.Encounter, p.Encounter)
		return 2
	}

	h, err := plan.PlanHash(*planPath)
	if err != nil {
		fmt.Fprintf(stderr, "dungeon: %v\n", err)
		return 2
	}
	st.PlanHash = h

	mx, err := fleet.Open(o.Backend)
	if err != nil {
		fmt.Fprintf(stderr, "dungeon: %v\n", err)
		return 2
	}
	res, err := dispatch.SpawnMinions(ctx, mx, dispatch.SpawnInput{PlanPath: *planPath, Plan: p, State: &st, Split: *split, Out: stdout})
	if err != nil {
		fmt.Fprintf(stderr, "dungeon: %v\n", err)
		return 2
	}
	if err := plan.SaveState(statePath, st); err != nil {
		fmt.Fprintf(stderr, "dungeon: %v\n", err)
		return 2
	}
	fmt.Fprintln(stdout, res)
	if *noDispatch || len(res.Failed) > 0 {
		return 0
	}

	o.PlanPath, o.StatePath, o.Out = *planPath, statePath, stdout
	d, err := dispatch.Next(ctx, mx, *o, p, &st)
	if err != nil {
		fmt.Fprintf(stderr, "dungeon: %v\n", err)
		return 2
	}
	fmt.Fprint(stdout, d)
	return 0
}

func nextCmd(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := newFlagSet("next", stderr)
	var statePath string
	o, planPath := dispatchFlags(fs, &statePath)
	dryRun := fs.Bool("dry-run", false, "say what would be dispatched")
	force := fs.Bool("force", false, "accept a plan edited after dispatch")
	all := fs.Bool("all", false, "sweep every encounter")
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
	d, err := dispatch.Next(ctx, h, *o, p, &st)
	if err != nil {
		fmt.Fprintf(stderr, "dungeon: %v\n", err)
		return 2
	}
	fmt.Fprint(stdout, d)
	return 0
}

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
