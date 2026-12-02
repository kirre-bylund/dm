package pane

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"dm/internal/osc"
)

// paneOpts is the parsed command line of a pane daemon.
type paneOpts struct {
	id, session, cwd, shell, fg, bg string
	cols, rows, history             int
	// argv is the parsed --argv program and arguments, nil when the pane runs
	// a shell. argvRaw is the comma separated flag it came from.
	argvRaw string
	argv    []string
	// pluginEnvRaw is the --plugin-env JSON array, and pluginEnv is the
	// parsed list of KEY=VALUE pairs appended after the allowlist.
	pluginEnvRaw string
	pluginEnv    []string
}

// historyBudget is the one rule the pane flag and the set-history action share:
// the config may ask for a ring between ringMin and ringMax, and nothing else.
func historyBudget(budget int) error {
	if budget < ringMin || budget > ringMax {
		return fmt.Errorf("history budget %d bytes is outside %d..%d", budget, ringMin, ringMax)
	}
	return nil
}

// splitArgv parses a pane's --argv value: a comma separated program and
// arguments. Every element must be non-empty and free of NUL bytes, the two
// values exec and the state round trip cannot carry. An empty value means no
// program: the pane runs its shell.
func splitArgv(s string) ([]string, error) {
	if s == "" {
		return nil, nil
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for i, p := range parts {
		if p == "" {
			return nil, fmt.Errorf("--argv element %d is empty", i+1)
		}
		if strings.ContainsRune(p, '\x00') {
			return nil, fmt.Errorf("--argv element %d contains a NUL byte", i+1)
		}
		out = append(out, p)
	}
	return out, nil
}

// splitPluginEnv parses a pane's --plugin-env value: a JSON array of
// KEY=VALUE pairs the pane appends after the allowlist. Every entry must
// name a variable and carry no NUL, the two things exec cannot.
func splitPluginEnv(s string) ([]string, error) {
	if s == "" {
		return nil, nil
	}
	var out []string
	if err := json.Unmarshal([]byte(s), &out); err != nil {
		return nil, fmt.Errorf("--plugin-env is not a JSON array: %w", err)
	}
	for i, kv := range out {
		name, _, ok := strings.Cut(kv, "=")
		if !ok || name == "" {
			return nil, fmt.Errorf("--plugin-env element %d is not KEY=VALUE", i+1)
		}
		if strings.ContainsRune(kv, '\x00') {
			return nil, fmt.Errorf("--plugin-env element %d contains a NUL byte", i+1)
		}
	}
	return out, nil
}

// paneCmd builds the command a pane runs: the --argv program when one was
// given, else the shell. Either way the pane is told its own session through
// DM_PANE and DM_SESSION, so a program started direct still posts to the pane
// and the session it belongs to.
func paneCmd(o *paneOpts) *exec.Cmd {
	cmd := exec.Command(o.shell, "-l")
	if len(o.argv) > 0 {
		cmd = exec.Command(o.argv[0], o.argv[1:]...)
	}
	cmd.Dir = o.cwd
	// The env is built by rule, not inherited whole: the daemon holds the
	// server's environment and only the names a shell and a terminal need
	// may reach the pane. Env documents the allowlist rule.
	cmd.Env = append(Env(os.Environ(), o.id, o.session), o.pluginEnv...)
	return cmd
}

// parsePaneArgs parses and validates the pane's command line before Run touches
// a pty or a socket.
func parsePaneArgs(args []string) (*paneOpts, error) {
	fs := flag.NewFlagSet("__pane", flag.ContinueOnError)
	o := &paneOpts{}
	fs.StringVar(&o.id, "id", "", "pane id")
	fs.StringVar(&o.session, "session", "", "session name")
	fs.StringVar(&o.cwd, "cwd", "", "working directory")
	fs.StringVar(&o.shell, "shell", "", "shell")
	fs.StringVar(&o.argvRaw, "argv", "", "program and arguments, comma separated")
	fs.StringVar(&o.pluginEnvRaw, "plugin-env", "", "plugin KEY=VALUE pairs, a JSON array")
	fs.IntVar(&o.cols, "cols", 80, "columns")
	fs.IntVar(&o.rows, "rows", 24, "rows")
	fs.StringVar(&o.fg, "fg", osc.TermFG, "terminal foreground colour")
	fs.StringVar(&o.bg, "bg", osc.TermBG, "terminal background colour")
	fs.IntVar(&o.history, "history", ringDefault, "scrollback ring budget in bytes")
	if err := fs.Parse(args); err != nil {
		return nil, err
	}
	if o.id == "" || o.session == "" {
		return nil, fmt.Errorf("pane needs --id and --session")
	}
	if o.fg == "" || o.bg == "" {
		return nil, fmt.Errorf("pane needs a non-empty --fg and --bg")
	}
	if err := historyBudget(o.history); err != nil {
		return nil, err
	}
	argv, err := splitArgv(o.argvRaw)
	if err != nil {
		return nil, err
	}
	o.argv = argv
	pluginEnv, err := splitPluginEnv(o.pluginEnvRaw)
	if err != nil {
		return nil, err
	}
	o.pluginEnv = pluginEnv
	return o, nil
}
