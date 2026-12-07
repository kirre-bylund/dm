package devenv

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"dm/internal/kdl"
)

// FilePath is the declaration, relative to the repo directory that holds it.
const FilePath = ".dm/dev.kdl"

// signals maps a declared signal to the one name dm signals with. A stop node
// may name TERM, INT, HUP, QUIT or KILL, with the SIG prefix or without it.
var signals = map[string]string{
	"TERM":    "SIGTERM",
	"SIGTERM": "SIGTERM",
	"INT":     "SIGINT",
	"SIGINT":  "SIGINT",
	"HUP":     "SIGHUP",
	"SIGHUP":  "SIGHUP",
	"QUIT":    "SIGQUIT",
	"SIGQUIT": "SIGQUIT",
	"KILL":    "SIGKILL",
	"SIGKILL": "SIGKILL",
}

// parse reads one declaration text.
func parse(src string) (File, error) {
	nodes, err := kdl.Parse(src)
	if err != nil {
		return File{}, err
	}
	var f File
	namedAt := 0
	byName := make(map[string]bool, len(nodes))
	for _, n := range nodes {
		switch n.Name {
		case "default-task":
			if namedAt > 0 {
				return File{}, lineError(n.Line, "default-task is declared twice, the first is on line %d", namedAt)
			}
			if f.Default, err = one(n); err != nil {
				return File{}, err
			}
			namedAt = n.Line
		case "task":
			t, err := parseTask(n)
			if err != nil {
				return File{}, err
			}
			if byName[t.Name] {
				return File{}, lineError(n.Line, "task %q is declared twice", t.Name)
			}
			byName[t.Name] = true
			f.Tasks = append(f.Tasks, t)
		default:
			return File{}, lineError(n.Line, "unknown node %q: a file declares default-task and task", n.Name)
		}
	}
	if namedAt > 0 && !byName[f.Default] {
		return File{}, lineError(namedAt, "default-task %q names no task: the file declares %d task(s)", f.Default, len(f.Tasks))
	}
	return f, nil
}

// parseTask reads one task node: its name, the settings it declares, and the
// defaults for the ones it leaves out.
func parseTask(n kdl.Node) (Task, error) {
	t := Task{
		Cwd:     defaultCwd,
		Timeout: defaultTimeout,
		Stop:    Stop{Signal: defaultSignal, Grace: defaultGrace},
	}
	if len(n.Values) != 1 {
		return Task{}, lineError(n.Line, "task needs one name, got %d values", len(n.Values))
	}
	t.Name = n.Values[0]
	seen := make(map[string]bool, len(n.Children))
	for _, c := range n.Children {
		if seen[c.Name] {
			return Task{}, lineError(c.Line, "task %q declares %q twice", t.Name, c.Name)
		}
		seen[c.Name] = true
		var err error
		switch c.Name {
		case "cmd":
			err = setString(c, &t.Cmd)
		case "cwd":
			err = setString(c, &t.Cwd)
		case "timeout":
			t.Timeout, err = duration(c)
		case "ready":
			t.Ready, err = parseReady(c)
		case "stop":
			t.Stop, err = parseStop(c)
		default:
			return Task{}, lineError(c.Line, "task %q has no node %q: a task declares cmd, cwd, timeout, ready and stop", t.Name, c.Name)
		}
		if err != nil {
			return Task{}, err
		}
	}
	if t.Cmd == "" {
		return Task{}, lineError(n.Line, "task %q declares no cmd", t.Name)
	}
	return t, nil
}

// parseReady reads a ready block: exactly one of port, http or delay. An empty
// ready block is an error, because it declares a readiness nobody can check.
func parseReady(n kdl.Node) (Ready, error) {
	if len(n.Values) > 0 {
		return Ready{}, lineError(n.Line, "ready takes a block, not a value")
	}
	var r Ready
	for _, c := range n.Children {
		if r.Kind != "" {
			return Ready{}, lineError(c.Line, "ready declares %q as well as %q: it takes one of port, http or delay", r.Kind, c.Name)
		}
		var err error
		switch c.Name {
		case "port":
			r, err = parsePort(c)
		case "http":
			r.Kind = ReadyHTTP
			err = setString(c, &r.URL)
		case "delay":
			r.Kind = ReadyDelay
			r.Delay, err = duration(c)
		default:
			return Ready{}, lineError(c.Line, "ready has no node %q: it takes port, http or delay", c.Name)
		}
		if err != nil {
			return Ready{}, err
		}
	}
	if r.Kind == "" {
		return Ready{}, lineError(n.Line, "ready is empty: it takes port, http or delay")
	}
	if r.Kind == ReadyHTTP && r.URL == "" {
		return Ready{}, lineError(n.Children[0].Line, "http needs a URL")
	}
	return r, nil
}

// parsePort reads a port node: the number to dial and the optional host to dial
// it on. The host is what a server bound to another interface needs.
func parsePort(n kdl.Node) (Ready, error) {
	if len(n.Children) > 0 {
		return Ready{}, lineError(n.Line, "port takes no block")
	}
	if len(n.Values) < 1 || len(n.Values) > 2 {
		return Ready{}, lineError(n.Line, "port needs a number and an optional host, got %d values", len(n.Values))
	}
	port, err := strconv.Atoi(n.Values[0])
	if err != nil {
		return Ready{}, lineError(n.Line, "port %q is not a number", n.Values[0])
	}
	if port < 1 || port > 65535 {
		return Ready{}, lineError(n.Line, "port %d sits outside 1-65535", port)
	}
	r := Ready{Kind: ReadyPort, Port: port}
	if len(n.Values) == 2 {
		r.Host = n.Values[1]
	}
	return r, nil
}

// parseStop reads a stop block: the signal that asks the tree to exit, and the
// grace before SIGKILL.
func parseStop(n kdl.Node) (Stop, error) {
	if len(n.Values) > 0 {
		return Stop{}, lineError(n.Line, "stop takes a block, not a value")
	}
	s := Stop{Signal: defaultSignal, Grace: defaultGrace}
	seen := make(map[string]bool, len(n.Children))
	for _, c := range n.Children {
		if seen[c.Name] {
			return Stop{}, lineError(c.Line, "stop declares %q twice", c.Name)
		}
		seen[c.Name] = true
		var err error
		switch c.Name {
		case "signal":
			var v string
			if v, err = one(c); err == nil {
				s.Signal, err = normalizeSignal(v)
				if err != nil {
					err = lineError(c.Line, "%v", err)
				}
			}
		case "timeout":
			s.Grace, err = duration(c)
		default:
			return Stop{}, lineError(c.Line, "stop has no node %q: it takes signal and timeout", c.Name)
		}
		if err != nil {
			return Stop{}, err
		}
	}
	return s, nil
}

// normalizeSignal returns the SIG form of a declared signal. The name is case
// insensitive, so "term" and "SIGTERM" are one signal.
func normalizeSignal(name string) (string, error) {
	if sig, ok := signals[strings.ToUpper(name)]; ok {
		return sig, nil
	}
	return "", fmt.Errorf("signal %q is not one of TERM, INT, HUP, QUIT or KILL, with the SIG prefix or without it", name)
}

// one returns the single value of a node that carries one, and rejects a block
// or any other count.
func one(n kdl.Node) (string, error) {
	if len(n.Children) > 0 {
		return "", lineError(n.Line, "%q takes no block", n.Name)
	}
	if len(n.Values) != 1 {
		return "", lineError(n.Line, "%q needs one value, got %d", n.Name, len(n.Values))
	}
	return n.Values[0], nil
}

// setString copies a node's single value into dst.
func setString(n kdl.Node, dst *string) error {
	v, err := one(n)
	if err != nil {
		return err
	}
	*dst = v
	return nil
}

// duration parses a node's single value with time.ParseDuration.
func duration(n kdl.Node) (time.Duration, error) {
	v, err := one(n)
	if err != nil {
		return 0, err
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return 0, lineError(n.Line, "%q %q: %v", n.Name, v, err)
	}
	if d < 0 {
		return 0, lineError(n.Line, "%q %q is negative", n.Name, v)
	}
	return d, nil
}

// lineError names the line a declaration broke.
func lineError(line int, format string, args ...any) error {
	return fmt.Errorf("line %d: "+format, append([]any{line}, args...)...)
}
