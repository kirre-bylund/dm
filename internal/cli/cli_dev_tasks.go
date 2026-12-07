package cli

// The declared tasks: `dm dev tasks` reads the repo's declaration, `dm dev up`
// starts one on the shelf and waits for its readiness, and `dm dev down` ends
// the run this worktree registered. The schema is internal/devenv's: this file
// chooses a task and talks to the session and the registry around it.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"dm/internal/dev"
	"dm/internal/devenv"
	"dm/internal/transport"
	"dm/internal/wire"
)

const (
	// devPoll is how often `dm dev up` checks readiness and the record.
	devPoll = 250 * time.Millisecond
	// devProbeTimeout bounds one readiness request. A server that answers
	// slower than this reads not ready on that poll and again on the next.
	devProbeTimeout = 2 * time.Second
	// devWaitSlack is the time `dm dev down` gives a stopped run's supervisor
	// to release its record after the grace itself has passed.
	devWaitSlack = 5 * time.Second
)

// devTasks prints the declared tasks: what each one runs, how it reports ready,
// and the live run this worktree holds for it.
func devTasks(c *cmdFlags) error {
	if err := c.extraArg(1); err != nil {
		return err
	}
	f, dir, err := devenv.Load(".")
	if err != nil {
		return fmt.Errorf("dev tasks: %w", err)
	}
	rows, err := devTaskRows(c.root, f, dev.Identify(dir))
	if err != nil {
		return err
	}
	if c.jsonOut {
		return printDevTaskRowsJSON(rows)
	}
	printDevTaskTable(rows)
	return nil
}

// devTaskRow is one declared task as the table and the JSON read it: the
// declaration, the live run this worktree holds for it, and what that run
// answers now.
type devTaskRow struct {
	task  devenv.Task
	run   dev.Entry
	live  bool
	ready bool
	ports []int
	known bool
}

// devTaskRows joins the declaration with this worktree's live runs.
func devTaskRows(root string, f devenv.File, id dev.Identity) ([]devTaskRow, error) {
	entries, err := devLiveEntries(root)
	if err != nil {
		return nil, err
	}
	rows := make([]devTaskRow, 0, len(f.Tasks))
	for _, task := range f.Tasks {
		row := devTaskRow{task: task}
		if e, ok := devRunEntry(entries, id, task.Name); ok {
			row.run, row.live = e, true
			row.ports, row.known = dev.Ports(e.PID)
			if row.known && row.ports == nil {
				row.ports = []int{}
			}
			row.ready, _ = devProbe(task, time.Since(e.Started))
		}
		rows = append(rows, row)
	}
	return rows, nil
}

// devTaskState is the task's state cell: no run, starting, or running. A run
// that answers its readiness is running; one that does not is starting, because
// the registry cannot tell a long start from a slow one.
func (r devTaskRow) state() string {
	switch {
	case !r.live:
		return "-"
	case r.ready:
		return "running"
	}
	return "starting"
}

// devTaskReady renders the declared readiness: what dm waits for before it
// calls the task up.
func devTaskReady(task devenv.Task) string {
	switch task.Ready.Kind {
	case devenv.ReadyPort:
		return "port " + devReadyAddr(task.Ready)
	case devenv.ReadyHTTP:
		return "http " + task.Ready.URL
	case devenv.ReadyDelay:
		return "delay " + task.Ready.Delay.String()
	}
	return "pane"
}

// devReadyAddr is the address a port probe dials: the declared host, or
// loopback when the declaration names none.
func devReadyAddr(r devenv.Ready) string {
	host := r.Host
	if host == "" {
		host = "127.0.0.1"
	}
	return net.JoinHostPort(host, strconv.Itoa(r.Port))
}

// printDevTaskTable prints TASK STATE READY PANE PORTS CMD: the declaration a
// reader scans for "what starts what".
func printDevTaskTable(rows []devTaskRow) {
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "TASK\tSTATE\tREADY\tPANE\tPORTS\tCMD")
	for _, r := range rows {
		pane, ports := "-", "-"
		if r.live {
			pane = orDash(r.run.Pane)
			ports = devPortsCell(devListing{ports: r.ports, known: r.known})
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n",
			r.task.Name, r.state(), devCell(devTaskReady(r.task)), devCell(pane), ports, devCell(r.task.Cmd))
	}
	_ = w.Flush()
}

// devTaskJSON is one declared task as `dm dev tasks --json` prints it.
type devTaskJSON struct {
	Task  string           `json:"task"`
	Cmd   string           `json:"cmd"`
	Cwd   string           `json:"cwd"`
	Ready devTaskReadyJSON `json:"ready"`
	Live  bool             `json:"live"`
	State string           `json:"state"`
	Pane  string           `json:"pane"`
	Ports []int            `json:"ports"`
}

// devTaskReadyJSON is the declared readiness as data, so a script reads the
// kind instead of parsing the table's cell.
type devTaskReadyJSON struct {
	Kind  string `json:"kind"`
	Port  int    `json:"port"`
	Host  string `json:"host"`
	URL   string `json:"url"`
	Delay string `json:"delay"`
}

func printDevTaskRowsJSON(rows []devTaskRow) error {
	out := make([]devTaskJSON, 0, len(rows))
	for _, r := range rows {
		ports := r.ports
		if ports == nil && r.known {
			ports = []int{}
		}
		out = append(out, devTaskJSON{
			Task:  r.task.Name,
			Cmd:   r.task.Cmd,
			Cwd:   r.task.Cwd,
			Ready: devTaskReadyData(r.task.Ready),
			Live:  r.live,
			State: r.state(),
			Pane:  r.run.Pane,
			Ports: ports,
		})
	}
	b, err := json.Marshal(out)
	if err != nil {
		return err
	}
	fmt.Println(string(b))
	return nil
}

// devTaskReadyData is one readiness as the JSON carries it.
func devTaskReadyData(r devenv.Ready) devTaskReadyJSON {
	out := devTaskReadyJSON{Kind: r.Kind, Port: r.Port, Host: r.Host, URL: r.URL}
	if r.Kind == devenv.ReadyDelay {
		out.Delay = r.Delay.String()
	}
	return out
}

// devTaskChoice names the task a verb acts on: the argument, else default-task,
// else the one task called dev, else a refusal that lists the file's tasks.
func devTaskChoice(f devenv.File, arg string) (devenv.Task, error) {
	if arg != "" {
		for _, t := range f.Tasks {
			if t.Name == arg {
				return t, nil
			}
		}
		return devenv.Task{}, fmt.Errorf("no task %q: the file declares %s", arg, devTaskNames(f))
	}
	for _, name := range []string{f.Default, "dev"} {
		if name == "" {
			continue
		}
		for _, t := range f.Tasks {
			if t.Name == name {
				return t, nil
			}
		}
	}
	return devenv.Task{}, fmt.Errorf("no task named: pass one, declare default-task, or declare a task called \"dev\": the file declares %s", devTaskNames(f))
}

// devTaskNames lists the declared task names for a refusal or a message.
func devTaskNames(f devenv.File) string {
	if len(f.Tasks) == 0 {
		return "none"
	}
	names := make([]string, len(f.Tasks))
	for i, t := range f.Tasks {
		names[i] = strconv.Quote(t.Name)
	}
	return strings.Join(names, ", ")
}

// devUp starts a declared task in a shelf pane and waits for its readiness.
func devUp(c *cmdFlags) error {
	if err := c.extraArg(2); err != nil {
		return err
	}
	arg := ""
	if len(c.args) > 1 {
		arg = c.args[1]
	}
	f, _, err := devenv.Load(".")
	if err != nil {
		return fmt.Errorf("dev up: %w", err)
	}
	task, err := devTaskChoice(f, arg)
	if err != nil {
		return fmt.Errorf("dev up: %w", err)
	}
	// The run's identity is the pane's directory, because that is where the
	// supervisor writes its record.
	id := dev.Identify(task.Cwd)
	if err := devRefuseUp(c.root, id, task); err != nil {
		return err
	}
	pane, err := devStartRun(c.root, task)
	if err != nil {
		return err
	}
	res := devUpJSON{Task: task.Name, Cmd: task.Cmd, Cwd: task.Cwd, Pane: pane}
	if !c.jsonOut {
		fmt.Println(pane)
	}
	if c.noWait {
		if c.jsonOut {
			return printDevUpJSON(res)
		}
		return nil
	}
	answer, err := devAwaitReady(c.root, id, task, pane)
	if err != nil {
		return err
	}
	res.Answer = answer
	if c.jsonOut {
		return printDevUpJSON(res)
	}
	fmt.Printf("ready: %s\n", answer)
	return nil
}

// devUpJSON is one `dm dev up` answer.
type devUpJSON struct {
	Task   string `json:"task"`
	Cmd    string `json:"cmd"`
	Cwd    string `json:"cwd"`
	Pane   string `json:"pane"`
	Answer string `json:"answer"`
}

func printDevUpJSON(res devUpJSON) error {
	b, err := json.Marshal(res)
	if err != nil {
		return err
	}
	fmt.Println(string(b))
	return nil
}

// devRefuseUp holds the two refusals that run before a pane exists: this
// worktree already runs the task, or the port it declares is held.
func devRefuseUp(root string, id dev.Identity, task devenv.Task) error {
	entries, err := devLiveEntries(root)
	if err != nil {
		return err
	}
	if e, ok := devRunEntry(entries, id, task.Name); ok {
		return fmt.Errorf("dev up: task %q is already running in this worktree (%s)", task.Name, devRunWhere(e))
	}
	if task.Ready.Kind != devenv.ReadyPort {
		return nil
	}
	return devRefusePort(entries, id, task)
}

// devRefusePort refuses a port another live run or a raw process holds. It
// names the holder and never ends it: the operator decides.
func devRefusePort(entries []dev.Entry, id dev.Identity, task devenv.Task) error {
	port := task.Ready.Port
	for _, e := range entries {
		ports, known := dev.Ports(e.PID)
		if !known || !hasPort(ports, port) {
			continue
		}
		if e.Repo == id.Repo && e.Worktree == id.Worktree && e.Task == task.Name {
			continue
		}
		return fmt.Errorf("dev up: port %d is held by %s in %s; stop it before starting %q",
			port, devRunWhere(e), devRunHome(e), task.Name)
	}
	for _, h := range dev.Holders(port) {
		return fmt.Errorf("dev up: port %d is held by pid %d (%s); stop it before starting %q",
			port, h.PID, devHolderName(h), task.Name)
	}
	return nil
}

// devRunWhere names where a live run sits: its pane when it has one, else the
// pid a human can find.
func devRunWhere(e dev.Entry) string {
	if e.Pane != "" {
		return "pane " + e.Pane
	}
	return "pid " + strconv.Itoa(e.PID)
}

// devRunHome names the checkout a live run belongs to.
func devRunHome(e dev.Entry) string {
	if e.Worktree != "" {
		return "worktree " + e.Worktree
	}
	if e.Repo != "" {
		return "repo " + e.Repo
	}
	return "an unknown checkout"
}

// devHolderName names a raw process holding a port, from its command line and
// else from the directory it runs in.
func devHolderName(h dev.Holder) string {
	if h.Cmdline != "" {
		return h.Cmdline
	}
	return orDash(h.Cwd)
}

// devStartRun asks the session for one shelf pane that runs the task under the
// registry. The request is the one `dm dev --shelf` sends, with the task's
// directory as the pane's folder and the task in the pane's argv, so the record
// the pane writes names the task.
func devStartRun(root string, task devenv.Task) (string, error) {
	session, pane := os.Getenv("DM_SESSION"), os.Getenv("DM_PANE")
	if session == "" || pane == "" {
		return "", fmt.Errorf("dev up: DM_SESSION and DM_PANE must be set: a task starts in a shelf pane")
	}
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	argv := append([]string{exe, "dev", devTaskFlag, task.Name}, task.Command()...)
	m, err := transport.RPCAt(root, session, wire.Msg{
		Action: "split", Target: pane, Dir: "right",
		Name: devTaskPaneName(task), Shelf: true, NoFocus: true,
		Cwd: task.Cwd, Argv: argv,
	})
	if err != nil {
		return "", err
	}
	if !m.OK {
		return "", errors.New(m.Error)
	}
	var res struct {
		Pane string `json:"pane"`
	}
	if err := json.Unmarshal(m.Res, &res); err != nil {
		return "", err
	}
	if res.Pane == "" {
		return "", errors.New("dev up: the session answered no pane id")
	}
	return res.Pane, nil
}

// devTaskPaneName is the name the task's pane carries: the task, then the
// command line, cut inside the server's name cap.
func devTaskPaneName(task devenv.Task) string {
	return capDevPaneName(task.Name + ": " + task.Cmd)
}

// devAwaitReady polls the task's readiness and the record's life, and returns
// what answered. A record that vanishes after it was seen means the run exited;
// the wait then ends rather than burning the budget on a run that is gone.
func devAwaitReady(root string, id dev.Identity, task devenv.Task, pane string) (string, error) {
	start := time.Now()
	deadline := start.Add(task.Timeout)
	seen := false
	for {
		if ok, answer := devProbe(task, time.Since(start)); ok {
			return answer, nil
		}
		if _, ok := devRunEntry(devLiveMust(root), id, task.Name); ok {
			seen = true
		} else if seen {
			return "", fmt.Errorf("dev up: the run in %s exited before it was ready", pane)
		}
		if !time.Now().Before(deadline) {
			return "", fmt.Errorf("dev up: %s was not ready after %s; the run is still up", pane, task.Timeout)
		}
		time.Sleep(devPoll)
	}
}

// devProbe answers one readiness check: whether the task is up now, and what
// answered. An absent ready block is up as soon as its pane exists.
func devProbe(task devenv.Task, elapsed time.Duration) (bool, string) {
	switch task.Ready.Kind {
	case devenv.ReadyPort:
		addr := devReadyAddr(task.Ready)
		conn, err := net.DialTimeout("tcp", addr, devProbeTimeout)
		if err != nil {
			return false, ""
		}
		_ = conn.Close()
		return true, "tcp " + addr
	case devenv.ReadyHTTP:
		client := &http.Client{Timeout: devProbeTimeout}
		resp, err := client.Get(task.Ready.URL)
		if err != nil {
			return false, ""
		}
		defer func() { _ = resp.Body.Close() }()
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
		if resp.StatusCode >= 500 {
			return false, ""
		}
		return true, fmt.Sprintf("http %s %d", task.Ready.URL, resp.StatusCode)
	case devenv.ReadyDelay:
		if elapsed >= task.Ready.Delay {
			return true, "delay " + task.Ready.Delay.String()
		}
		return false, ""
	}
	return true, "pane started"
}

// devDown stops the run this worktree registered for a task. It closes the run's
// pane when the session answers, because the pane ends its own process group,
// and signals the recorded tree otherwise. It waits until the record's lock
// frees, so a stopped run reads stopped.
func devDown(c *cmdFlags) error {
	if err := c.extraArg(2); err != nil {
		return err
	}
	arg := ""
	if len(c.args) > 1 {
		arg = c.args[1]
	}
	f, _, err := devenv.Load(".")
	if err != nil {
		return fmt.Errorf("dev down: %w", err)
	}
	task, err := devTaskChoice(f, arg)
	if err != nil {
		return fmt.Errorf("dev down: %w", err)
	}
	id := dev.Identify(task.Cwd)
	entries, err := devLiveEntries(c.root)
	if err != nil {
		return err
	}
	e, ok := devRunEntry(entries, id, task.Name)
	if !ok {
		fmt.Printf("%s is not running in this worktree\n", task.Name)
		return nil
	}
	how, err := devStopRun(c.root, e, task)
	if err != nil {
		return fmt.Errorf("dev down: %w", err)
	}
	if err := dev.WaitFree(c.root, e.Name, task.Stop.Grace+devWaitSlack); err != nil {
		return fmt.Errorf("dev down: %s: %w", task.Name, err)
	}
	fmt.Printf("stopped %s (%s)\n", task.Name, how)
	return nil
}

// devStopRun ends one live run and answers how: the pane it closed, or the pid
// whose tree it signalled. A pane that refuses the close or a session that does
// not answer falls back to the declared signal.
func devStopRun(root string, e dev.Entry, task devenv.Task) (string, error) {
	if e.Pane != "" && devCloseRun(root, e) == nil {
		return "pane " + e.Pane, nil
	}
	if e.PID <= 0 {
		return "", fmt.Errorf("the record %s names no pid to signal", e.Name)
	}
	if err := dev.Stop(e.PID, task.Stop.Signal, task.Stop.Grace); err != nil {
		return "", err
	}
	return "pid " + strconv.Itoa(e.PID), nil
}

// devCloseRun closes the run's pane through its session. A pane on the shelf
// refuses a close, so the second attempt pops it into the window first: popping
// is the only way into a tree, and it moves nothing else.
func devCloseRun(root string, e dev.Entry) error {
	if e.Session == "" || e.Pane == "" {
		return errors.New("no session to close the pane in")
	}
	if err := devSessionRequest(root, e.Session, "close-pane", e.Pane); err == nil {
		return nil
	}
	if err := devSessionRequest(root, e.Session, "pop-pane", e.Pane); err != nil {
		return err
	}
	return devSessionRequest(root, e.Session, "close-pane", e.Pane)
}

// devSessionRequest sends one request to a session and refuses a negative
// answer.
func devSessionRequest(root, session, action, target string) error {
	m, err := transport.RPCAt(root, session, wire.Msg{Action: action, Target: target})
	if err != nil {
		return err
	}
	if !m.OK {
		return errors.New(m.Error)
	}
	return nil
}

// devLiveEntries reads the registry's live records. A broken file is reported
// on stderr and does not hide the others, the way ls reads them.
func devLiveEntries(root string) ([]dev.Entry, error) {
	entries, err := dev.List(root)
	if err != nil {
		return nil, err
	}
	out := make([]dev.Entry, 0, len(entries))
	for _, e := range entries {
		if e.Err != nil {
			fmt.Fprintf(os.Stderr, "dm dev: %v\n", e.Err)
			continue
		}
		if e.Live && e.PID > 0 {
			out = append(out, e)
		}
	}
	return out, nil
}

// devLiveMust reads the live entries for the readiness loop, where a broken
// registry must not stop a run that is starting.
func devLiveMust(root string) []dev.Entry {
	entries, err := devLiveEntries(root)
	if err != nil {
		return nil
	}
	return entries
}

// devRunEntry finds the live run this worktree holds for a task. A run belongs
// to the worktree its directory identifies, so one worktree's down never
// matches another's.
func devRunEntry(entries []dev.Entry, id dev.Identity, task string) (dev.Entry, bool) {
	for _, e := range entries {
		if e.Repo != id.Repo || e.Worktree != id.Worktree || e.Task != task {
			continue
		}
		return e, true
	}
	return dev.Entry{}, false
}
