package dispatch

import (
	"context"
	"dm/internal/fleet"
	"dm/internal/plan"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// A dispatch is five steps: write the brief, submit it to the lane, wait for
// the lane to settle, read the report, run the acceptance command. Only the
// last step can make a unit done.

type DispatchOpts struct {
	PlanPath      string
	StatePath     string
	Timeout       time.Duration
	AcceptTimeout time.Duration
	Poll          time.Duration
	DryRun        bool
	SkipGate      bool
	Force         bool
	Out           io.Writer
	ParentPane    string
	Backend       string
	// deadline bounds a whole fleet sweep. An accept command takes what is left
	// of it rather than its own --accept-timeout, so one slow gate cannot run
	// the sweep past the timeout it was given.
	Deadline time.Time
}

// GuardPlan refuses a plan edited after dispatch. The hash records what the
// lanes were told; --force accepts the edit and records the new hash.
func (o DispatchOpts) GuardPlan(st *plan.State, stderr io.Writer) int {
	if st.PlanHash == "" {
		return 0
	}
	h, err := plan.PlanHash(o.PlanPath)
	if err != nil {
		fmt.Fprintf(stderr, "dungeon: %v\n", err)
		return 2
	}
	if h == st.PlanHash {
		return 0
	}
	if !o.Force {
		fmt.Fprintf(stderr, "dungeon: plan changed since dispatch (%s, dispatched %s)\n",
			plan.ShortHash(h), plan.ShortHash(st.PlanHash))
		fmt.Fprintln(stderr, "dungeon: re-run dm plan up, or pass --force to accept the edit")
		return 1
	}
	st.PlanHash = h
	if err := plan.SaveState(o.StatePath, *st); err != nil {
		fmt.Fprintf(stderr, "dungeon: %v\n", err)
		return 2
	}
	return 0
}

type Digest struct {
	Dispatched  []string
	Would       []string // a dry run: what a real pass would have dispatched
	WouldSettle []string // a dry run: what a real pass would have settled
	WouldBlock  []string // a dry run: what a real pass would have blocked
	Done        []string
	Failed      []string
	Rejected    []string
	Unproven    []string
	Blocked     []string
	NoLane      []string
	PlanFix     []string
}

// PlanFixes names the plan edit a blocked or unproven unit is waiting on, so
// the parent asks for a plan change instead of narrating a stalled watch. A
// loop fix settles unproven on purpose: the review after it is the judge, so it
// never gets a hint.
func PlanFixes(p plan.Plan, st *plan.State, d Digest) []string {
	var out []string
	for _, id := range d.Unproven {
		u, ok := plan.FindUnit(p, id)
		if !ok || u.Provisional || u.Loop != "" {
			continue
		}
		if strings.Contains(st.Units[id].Note, "no accept command") {
			out = append(out, id+": add an accept command to the plan, or accept that this unit stays unproven")
		}
	}
	for _, id := range d.Blocked {
		if strings.Contains(st.Units[id].Note, "changed files outside your paths") {
			out = append(out, id+": widen the unit's paths in the plan to cover the files it touched")
		}
	}
	return out
}

// reportStateWrite names a state write the store refused. The state is the
// record the fleet is judged by, so the failure is printed rather than dropped:
// a lane reported as settled while its state still says working is a fleet that
// disagrees with itself. A nil out writes to stderr, for a caller with no
// writer of its own.
func reportStateWrite(out io.Writer, id, status string, err error) {
	if out == nil {
		out = os.Stderr
	}
	fmt.Fprintf(out, "could not record %s as %s: %v\n", id, status, err)
}

// setUnit writes one unit status and reports whether the state took it. A
// caller that gets false must not report the status it asked for.
func setUnit(out io.Writer, st *plan.State, id, status, note string) bool {
	if err := st.SetUnit(id, status, note); err != nil {
		reportStateWrite(out, id, status, err)
		return false
	}
	return true
}

// setMinion writes one minion status and reports whether the state took it.
func setMinion(out io.Writer, st *plan.State, id, status, note string) bool {
	if err := st.SetMinion(id, status, note); err != nil {
		reportStateWrite(out, id, status, err)
		return false
	}
	return true
}

func (d Digest) String() string {
	var b strings.Builder
	line := func(label string, ids []string) {
		if len(ids) > 0 {
			fmt.Fprintf(&b, "%s: %s\n", label, strings.Join(ids, " "))
		}
	}
	line("dispatched", d.Dispatched)
	line("would dispatch", d.Would)
	line("would settle", d.WouldSettle)
	line("would block", d.WouldBlock)
	line("done", d.Done)
	line("failed", d.Failed)
	line("rejected", d.Rejected)
	line("unproven", d.Unproven)
	line("blocked", d.Blocked)
	line("no lane", d.NoLane)
	line("plan fix", d.PlanFix)
	if b.Len() == 0 {
		return "nothing to do\n"
	}
	return b.String()
}

func BriefPath(planPath, unit string) string {
	return filepath.Join(plan.EncounterDir(planPath), "briefs", unit+".md")
}

func ReportPath(planPath, unit string) string {
	return filepath.Join(plan.EncounterDir(planPath), "reports", unit+".md")
}

// LaneBoxKey is the session box key for one lane. It carries the encounter, so
// two encounters that both declare w1 post to two places and one parent
// watching the lane/ prefix sees both.
func LaneBoxKey(encounter, minion string) string {
	return "lane/" + encounter + "/" + minion
}

// BriefData is everything a brief says. It is grouped so the callers pass one
// value instead of a row of positions.
type BriefData struct {
	Minion     plan.Minion
	Unit       plan.Unit
	Dir        string
	Report     string
	DepReports []plan.DepReport
	Ping       string
	PingNote   string
	Base       string
	Lane       plan.MinionState
}

// BriefText is the whole contract the lane gets. It names what to do, what it
// owns, what it may not touch, where to leave the report, where the deps left
// theirs, and how to ping the parent.
func BriefText(d BriefData) string {
	m, u := d.Minion, d.Unit
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n", u.ID)
	if d.Lane.Resumed {
		b.WriteString("## Lane branch reused\n\n")
		fmt.Fprintf(&b, "branch: %s\nhead: %s %s\nahead of %s: %d\n",
			d.Lane.Branch, d.Lane.Head, d.Lane.Subject, d.Base, d.Lane.Ahead)
		if d.Lane.Dirty > 0 {
			fmt.Fprintf(&b, "uncommitted files: %d\n", d.Lane.Dirty)
		} else {
			b.WriteString("uncommitted: none\n")
		}
		b.WriteString("\nRead the existing commits before writing. Do not reset or delete them.\n\n")
	}
	if d.Lane.Recreated {
		b.WriteString("## Lane branch recreated\n\n")
		fmt.Fprintf(&b, "branch: %s\ncreated from: %s\n", d.Lane.Branch, d.Base)
		b.WriteString("The old branch had no unique commits, so dungeon replaced it.\n\n")
	}
	fmt.Fprintf(&b, "%s\n\n", u.Goal)
	fmt.Fprintf(&b, "minion: %s (%s)\nworktree: %s\n", m.ID, m.Role, d.Dir)
	if len(u.Paths) > 0 {
		b.WriteString("paths you own:\n")
		for _, path := range u.Paths {
			fmt.Fprintf(&b, "  - %s\n", path)
		}
	}
	if len(u.Deps) > 0 {
		fmt.Fprintf(&b, "deps that landed: %s\n", strings.Join(plan.DepLabels(u.Deps), " "))
	}
	if len(d.DepReports) > 0 {
		b.WriteString("\n## reports from deps\n\n")
		for _, r := range d.DepReports {
			fmt.Fprintf(&b, "- %s: %s", r.ID, r.Path)
			if r.Note != "" {
				fmt.Fprintf(&b, " (%s)", r.Note)
			}
			b.WriteString("\n")
		}
	}
	b.WriteString("\n## If this dispatch arrives again\n\n")
	b.WriteString("It is the same unit and the same worktree: continue from what is already there, do not restart, and write the report once.\n")
	switch {
	case u.Verdict != "":
		fmt.Fprintf(&b, "verdict: %s\n", u.Verdict)
		b.WriteString("Write that line in your report, exactly, when the unit passes.\n")
	case u.Accept != "":
		fmt.Fprintf(&b, "accept: %s\n", u.Accept)
	default:
		b.WriteString("accept: none. This unit cannot be marked done, so say plainly what you did.\n")
	}
	fmt.Fprintf(&b, "\nreport: %s\n", d.Report)
	if d.Ping != "" {
		fmt.Fprintf(&b, "\n## Notify the parent when you finish\n\n")
		b.WriteString("Write the report first, then notify the parent:\n\n")
		fmt.Fprintf(&b, "    %s\n\n", d.Ping)
		b.WriteString(d.PingNote + "\n")
	}
	b.WriteString(`
## What you may not do

- Touch a file outside the paths above.
- Edit the plan or the state file. They are not yours.
- Claim work you did not do.
- Commit. Leave the work in the worktree. Dungeon commits it on the lane
  branch when the lane stops.
- Start another plan. A lane that is asked to plan reports blocked and stops:
  dm plan init, up, next and land refuse inside a lane.

Write the report to the path above. Keep it short: what changed, what you ran,
what you did not do.

## Before you settle

Verify the work before you Settle. Run the accept command when the brief gives
one. Otherwise run the narrowest command that shows the change does what it
claims. If you cannot verify it, write "unverified" in the report and name
what is missing. A command you ran is evidence; a summary is not.
`)
	return b.String()
}

// BriefInput is one brief to write: which encounter, which lane, which run.
type BriefInput struct {
	Opts   DispatchOpts
	Plan   plan.Plan
	Minion plan.Minion
	Unit   plan.Unit
	State  *plan.State
}

func WriteBrief(h fleet.Client, in BriefInput) (string, error) {
	o, p, m, u, st := in.Opts, in.Plan, in.Minion, in.Unit, in.State
	path := BriefPath(o.PlanPath, u.ID)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	// Every path in the brief is absolute: the lane runs in a worktree, where a
	// relative .dungeon/ does not exist.
	absReport, err := filepath.Abs(ReportPath(o.PlanPath, u.ID))
	if err != nil {
		return "", err
	}
	depReports := make([]plan.DepReport, 0, len(u.Deps))
	for _, dep := range u.Deps {
		planPath, note := o.PlanPath, ""
		if !dep.Local() {
			planPath = plan.ResolveDepPlan(o.PlanPath, dep)
			note = LandedNote(planPath, dep.Unit)
		}
		abs, err := filepath.Abs(ReportPath(planPath, dep.Unit))
		if err != nil {
			return "", err
		}
		depReports = append(depReports, plan.DepReport{ID: dep.String(), Path: abs, Note: note})
	}
	lane := plan.MinionState{}
	if st != nil {
		switch {
		case plan.Writes(m.Role):
			lane = st.Minions[m.ID]
		case m.Of != "":
			lane = st.Minions[m.Of]
		}
	}
	ping := ""
	pingNote := ""
	if o.ParentPane != "" {
		msg := fmt.Sprintf("%s: %s finished. Report: %s", u.ID, m.ID, absReport)
		ping = h.BoxPing(LaneBoxKey(p.Encounter, m.ID), msg)
		pingNote = "The parent reads the session box. Do not wait for a reply."
	}
	text := BriefText(BriefData{
		Minion:     m,
		Unit:       u,
		Dir:        plan.MinionDir(p, m),
		Report:     absReport,
		DepReports: depReports,
		Ping:       ping,
		PingNote:   pingNote,
		Base:       p.Base,
		Lane:       lane,
	})
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		return "", err
	}
	return path, nil
}

func dispatchUnit(ctx context.Context, h fleet.Client, o DispatchOpts, p plan.Plan, st *plan.State, u plan.Unit, m plan.Minion) error {
	brief, err := WriteBrief(h, BriefInput{Opts: o, Plan: p, Minion: m, Unit: u, State: st})
	if err != nil {
		return err
	}
	absBrief, _ := filepath.Abs(brief)
	absReport, _ := filepath.Abs(ReportPath(o.PlanPath, u.ID))
	if err := os.MkdirAll(filepath.Dir(absReport), 0o755); err != nil {
		return err
	}
	text := fmt.Sprintf("Read %s and do it. Write your report to %s.", absBrief, absReport)
	if o.DryRun {
		// The caller records it in the digest: a line printed here would sit
		// outside the plan's block, naming no encounter.
		return nil
	}
	// The unit is marked working with its prompt unconfirmed before the prompt
	// is sent. A killed process or a crash between the paste and the confirm
	// then leaves the evidence reconcile needs to deliver the brief again,
	// instead of a lane that looks busy and never was. A retry keeps the
	// existing status and its history: only the first dispatch changes it.
	if st.UnitStatus(u.ID) != "working" {
		// Record where the lane stood before the brief goes out. The worktree
		// guard counts this unit's changes from there, so a lane that commits
		// its own work is still checked. The first head is kept: work a lane did
		// between two dispatches is still the unit's work.
		st.RecordLaneHead(u.ID, plan.LaneHead(p, m))
		if err := st.SetUnit(u.ID, "working", "brief "+brief); err != nil {
			return err
		}
	}
	st.SetPromptPending(u.ID, true)
	if err := plan.SaveState(o.StatePath, *st); err != nil {
		return err
	}
	if err := h.Prompt(ctx, st.AgentName(m.ID), text); err != nil {
		return err
	}
	st.SetPromptPending(u.ID, false)
	return plan.SaveState(o.StatePath, *st)
}

// Settle runs the acceptance command. It is the only path to done.
func Settle(ctx context.Context, o DispatchOpts, p plan.Plan, st *plan.State, u plan.Unit, m plan.Minion) string {
	report := ReportPath(o.PlanPath, u.ID)
	// judge records the outcome it was asked for. A write the state refused
	// leaves the unit where it was, so nothing is claimed and the next sweep
	// judges it again.
	judge := func(status, note string) string {
		if !setUnit(o.Out, st, u.ID, status, note) {
			return "held"
		}
		return status
	}
	if _, err := os.Stat(report); err != nil {
		return judge("blocked", "settled with no report at "+report)
	}
	// Dungeon commits the lane's work on the lane branch before the accept runs.
	// A change outside the unit's paths still blocks the unit and names the files.
	blocked, laneNote := plan.BlockedByWorktree(o.PlanPath, p, st, u, m)
	if blocked {
		return "blocked"
	}
	if u.Verdict != "" {
		return SettleVerdict(st, u, report)
	}
	if u.Accept == "" {
		return judge("unproven", "no accept command, so nothing can prove it")
	}
	cmdCtx, cancel := AcceptContext(ctx, o)
	defer cancel()
	out, err := AcceptCommand(cmdCtx, plan.MinionDir(p, m), u.Accept)
	receipt := LastLine(string(out))
	if err != nil {
		if AcceptCutShort(cmdCtx, o) {
			// The sweep was interrupted or ran out of time, not the gate. The
			// unit was not judged, so it stays working and the next sweep
			// settles it.
			return "held"
		}
		return judge("rejected", fmt.Sprintf("accept failed: %s (%s)", u.Accept, receipt))
	}
	note := fmt.Sprintf("accept: %s ok (%s)", u.Accept, receipt)
	if laneNote != "" {
		// Work inside the unit's paths is already committed in the tree, so
		// there was nothing for dungeon to commit. Nothing blocks: the work is
		// there and this gate proved it. The note names the files, so the
		// parent can see what carried them.
		note += "; " + laneNote
	}
	return judge("done", note)
}

// AcceptContext bounds one accept command by its own limit and by the sweep's
// deadline, whichever comes first, so --timeout covers an accept and not just
// the sleep between passes.
func AcceptContext(ctx context.Context, o DispatchOpts) (context.Context, context.CancelFunc) {
	limit := time.Now().Add(o.AcceptTimeout)
	if !o.Deadline.IsZero() && o.Deadline.Before(limit) {
		limit = o.Deadline
	}
	return context.WithDeadline(ctx, limit)
}

// AcceptCommand runs one accept command, bounded by cmdCtx. The command gets its
// own process group, so a gate that forks (go test, make, npm test) is killed
// with everything it started. Killing only sh leaves a grandchild holding the
// output pipe, and the caller then waits for that grandchild instead of for the
// deadline.
func AcceptCommand(cmdCtx context.Context, dir, command string) ([]byte, error) {
	cmd := exec.CommandContext(cmdCtx, "sh", "-c", command)
	cmd.Dir = dir
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
			return err
		}
		return nil
	}
	// A backstop for anything that left the group: waiting on its pipes must not
	// outlive the deadline by more than this.
	cmd.WaitDelay = 2 * time.Second
	out, err := cmd.CombinedOutput()
	if errors.Is(err, exec.ErrWaitDelay) && cmd.ProcessState != nil && cmd.ProcessState.ExitCode() == 0 {
		// The gate passed and left a child holding its output. The exit status
		// is the proof; a process it started is not the gate's verdict.
		err = nil
	}
	return out, err
}

// AcceptCutShort reports whether an accept command was stopped by the caller
// rather than by failing on its own. An interrupted sweep cancels the context,
// and a sweep deadline expires it; an accept that runs into its own
// --accept-timeout is a rejection, not an unfinished sweep.
func AcceptCutShort(cmdCtx context.Context, o DispatchOpts) bool {
	switch {
	case errors.Is(cmdCtx.Err(), context.Canceled):
		return true
	case errors.Is(cmdCtx.Err(), context.DeadlineExceeded):
		return !o.Deadline.IsZero() && !time.Now().Before(o.Deadline)
	}
	return false
}

// SettleVerdict proves a reviewer unit by its report, not by a shell command.
// Any report line whose trimmed text equals the wanted verdict proves it. A
// report without that line rejects the unit and names what it saw instead.
func SettleVerdict(st *plan.State, u plan.Unit, report string) string {
	raw, err := os.ReadFile(report)
	if err != nil {
		if !setUnit(nil, st, u.ID, "blocked", "settled with no readable report at "+report) {
			return "held"
		}
		return "blocked"
	}
	seen := "none"
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "Merge verdict:") {
			seen = line
		}
		if line == u.Verdict {
			if !setUnit(nil, st, u.ID, "done", "verdict: "+line) {
				return "held"
			}
			return "done"
		}
	}
	if !setUnit(nil, st, u.ID, "failed",
		fmt.Sprintf("wanted verdict %q, last Merge verdict: %s", u.Verdict, seen)) {
		return "held"
	}
	return "failed"
}

func LastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	line := strings.TrimSpace(lines[len(lines)-1])
	if line == "" {
		line = "no output"
	}
	return plan.Truncate(line, 120)
}

// Reconcile looks at every working unit and settles the ones whose lane has
// stopped. A lane that is still working is left alone: guessing would settle
// work that is still running. A lane the multiplexer cannot classify is held
// until its report exists, then judged by its accept command, because with no
// status protocol the report is the only finish signal there is.
//
// A working unit whose prompt was never confirmed is delivered again instead of
// being settled or left alone: the paste may never have landed, and a lane that
// was never told to work cannot finish. A lane that already wrote its report
// did get the brief, so the marker is cleared and the unit settles as usual.
func Reconcile(ctx context.Context, h fleet.Client, o DispatchOpts, p plan.Plan, st *plan.State, d *Digest) bool {
	// An unreadable fleet settles nothing: calling a working lane blocked
	// because the backend blinked would be a false claim.
	agents, err := h.Agents(ctx)
	if err != nil {
		return false
	}
	progressed := false
	for _, u := range p.Units {
		if st.UnitStatus(u.ID) != "working" {
			continue
		}
		m, ok := plan.FindMinion(p, u.Minion)
		if !ok {
			continue
		}
		a, live := agents[st.AgentName(m.ID)]
		if !live {
			if o.DryRun {
				d.WouldBlock = append(d.WouldBlock, u.ID)
				continue
			}
			if !setUnit(o.Out, st, u.ID, "blocked", "minion "+m.ID+" has no live agent") {
				continue
			}
			d.Blocked = append(d.Blocked, u.ID)
			progressed = true
			continue
		}
		if st.PromptIsPending(u.ID) {
			if _, err := os.Stat(ReportPath(o.PlanPath, u.ID)); err != nil {
				if err := dispatchUnit(ctx, h, o, p, st, u, m); err != nil {
					// The state still says unconfirmed, so the next pass tries
					// again. Reporting it keeps the failure visible.
					fmt.Fprintf(o.Out, "%s: %v\n", u.ID, err)
				} else if o.DryRun {
					d.Would = append(d.Would, u.ID+" to "+m.ID)
				} else {
					d.Dispatched = append(d.Dispatched, u.ID)
				}
				progressed = !o.DryRun
				continue
			}
			// A report proves the lane was told its brief, whatever the marker
			// says, so the unit settles below rather than prompt a second time.
			if !o.DryRun {
				st.SetPromptPending(u.ID, false)
			}
		}
		switch a.Status {
		case plan.AgentBlocked:
			if o.DryRun {
				d.WouldBlock = append(d.WouldBlock, u.ID)
				continue
			}
			if !setUnit(o.Out, st, u.ID, "blocked", "lane is waiting on you in "+a.Pane) {
				continue
			}
			d.Blocked = append(d.Blocked, u.ID)
			progressed = true
			continue
		case plan.AgentIdle, plan.AgentDone:
		case plan.AgentUnknown:
			// No status protocol: the report is the only finish signal, so the
			// lane is held until it lands. Settling early would call a working
			// unit blocked on the first poll and never look at it again.
			if _, err := os.Stat(ReportPath(o.PlanPath, u.ID)); err != nil {
				continue
			}
		default:
			continue
		}
		if o.DryRun {
			// Settling runs the accept command, commits the lane and writes the
			// unit. A preview says what it would settle and stops there.
			d.WouldSettle = append(d.WouldSettle, u.ID)
			continue
		}
		switch Settle(ctx, o, p, st, u, m) {
		case "done":
			plan.StopLoopAfter(p, st, u.ID)
			plan.PromoteLoopFix(p, st, u.ID)
			d.Done = append(d.Done, u.ID)
			key := LaneBoxKey(p.Encounter, m.ID)
			if err := h.MarkReadyToReap(ctx, key); err != nil {
				fmt.Fprintf(o.Out, "could not mark %s ready to be reaped: %v\n", key, err)
			}
		case "failed":
			d.Failed = append(d.Failed, u.ID)
		case "rejected":
			d.Rejected = append(d.Rejected, u.ID)
		case "unproven":
			d.Unproven = append(d.Unproven, u.ID)
		case "held":
			// The sweep ran out of time inside the accept command, or the state
			// refused the write. Nothing is claimed about the unit: it stays
			// working.
		default:
			d.Blocked = append(d.Blocked, u.ID)
		}
		progressed = true
	}
	if progressed && !o.DryRun {
		if err := plan.SaveState(o.StatePath, *st); err != nil {
			fmt.Fprintf(o.Out, "could not save the state: %v\n", err)
		}
	}
	d.PlanFix = PlanFixes(p, st, *d)
	return progressed && !o.DryRun
}

// ReadyUnits returns the planned units whose deps have all landed. A failed
// dep counts: it may be the review that tells the fixer what to do. So does an
// unproven dep when the dep is provisional, because the next review judges it.
func ReadyUnits(planPath string, p plan.Plan, st *plan.State) []plan.Unit {
	var out []plan.Unit
	for _, u := range p.Units {
		if st.UnitStatus(u.ID) != "planned" {
			continue
		}
		ready := true
		for _, d := range u.Deps {
			if !plan.DepSatisfied(planPath, p, st, d) {
				ready = false
				break
			}
		}
		if ready {
			out = append(out, u)
		}
	}
	return out
}

// LandedNote names the ref and commit a cross-plan dep landed on, so the brief
// points at a report that is really on a branch. A missing state says nothing.
func LandedNote(planPath, unit string) string {
	other, err := plan.LoadState(plan.StatePath(planPath))
	if err != nil {
		return ""
	}
	if l := other.Units[unit].Landed; l != nil {
		return "landed on " + l.String()
	}
	return ""
}

func WorkingCount(p plan.Plan, st *plan.State) int {
	n := 0
	for _, u := range p.Units {
		if st.UnitStatus(u.ID) == "working" {
			n++
		}
	}
	return n
}

// Step is one pass over one encounter: settle the lanes that stopped, then
// dispatch every ready unit into the slots the plan has left. It is the whole
// of one next round, and next and next --all both loop over it, so the dispatch
// rules have exactly one home.
//
// It reports whether the pass changed something. An unreadable fleet is an
// error: a caller must not guess which lanes are alive.
func Step(ctx context.Context, h fleet.Client, o DispatchOpts, p plan.Plan, st *plan.State, d *Digest) (bool, error) {
	progressed := Reconcile(ctx, h, o, p, st, d)

	// Every plan keeps its own cap: a fleet has no shared slot pool.
	slots := len(p.Minions)
	if p.Concurrency > 0 {
		slots = p.Concurrency - WorkingCount(p, st)
	}
	agents, err := h.Agents(ctx)
	if err != nil {
		return progressed, fmt.Errorf("could not read the fleet: %w", err)
	}
	busy := map[string]bool{}
	for _, u := range p.Units {
		if st.UnitStatus(u.ID) == "working" {
			busy[u.Minion] = true
		}
	}

	for _, u := range ReadyUnits(o.PlanPath, p, st) {
		if slots <= 0 {
			break
		}
		m, ok := plan.FindMinion(p, u.Minion)
		if !ok || busy[m.ID] {
			continue
		}
		if _, live := agents[st.AgentName(m.ID)]; !live {
			if !Contains(d.NoLane, u.ID) {
				d.NoLane = append(d.NoLane, u.ID)
			}
			continue
		}
		if err := dispatchUnit(ctx, h, o, p, st, u, m); err != nil {
			d.Blocked = append(d.Blocked, u.ID)
			fmt.Fprintf(o.Out, "%s: %v\n", u.ID, err)
			continue
		}
		if o.DryRun {
			// One pass dispatches one unit per minion and stops at the cap, so
			// the preview takes the same slots a real pass would.
			d.Would = append(d.Would, u.ID+" to "+m.ID)
			busy[m.ID] = true
			slots--
			continue
		}
		busy[m.ID] = true
		slots--
		d.Dispatched = append(d.Dispatched, u.ID)
		progressed = true
	}
	d.PlanFix = PlanFixes(p, st, *d)
	return progressed, nil
}

// Next drives the encounter until nothing can move: settle what landed,
// dispatch what is ready, wait, repeat.
func Next(ctx context.Context, h fleet.Client, o DispatchOpts, p plan.Plan, st *plan.State) (Digest, error) {
	var d Digest
	if o.ParentPane == "" {
		o.ParentPane = h.SelfPane(ctx)
	}
	deadline := time.Now().Add(o.Timeout)

	for {
		if _, err := Step(ctx, h, o, p, st, &d); err != nil {
			if ctx.Err() != nil {
				fmt.Fprintln(o.Out, StopLine(ctx, "dm plan next"))
				break
			}
			return d, err
		}
		if o.DryRun {
			return d, nil
		}
		if WorkingCount(p, st) == 0 {
			break
		}
		if ctx.Err() != nil || time.Now().After(deadline) {
			fmt.Fprintln(o.Out, StopLine(ctx, "dm plan next"))
			break
		}
		// The wait watches the context as well as the clock, so an interrupt
		// stops the loop instead of sleeping out the rest of the interval.
		if !WaitPoll(ctx, o.Poll) {
			fmt.Fprintln(o.Out, StopLine(ctx, "dm plan next"))
			break
		}
	}
	return d, nil
}

// WaitPoll waits one poll interval and reports whether it ran out. It returns
// false as soon as the context is done, so an interrupt during a poll sleep
// returns at once instead of waiting the interval out. It starts no goroutine,
// so nothing outlives the call.
func WaitPoll(ctx context.Context, poll time.Duration) bool {
	t := time.NewTimer(poll)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// StopLine says why a loop stopped while lanes are still working: the operator
// interrupted it, or the sweep ran out of time.
func StopLine(ctx context.Context, again string) string {
	if ctx.Err() != nil {
		return "interrupted: lanes still working, run " + again + " again"
	}
	return "timeout: lanes still working, run " + again + " again"
}

func Contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
