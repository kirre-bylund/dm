package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"time"

	"dm/internal/paths"
	"dm/internal/transport"
	"dm/internal/wire"
)

// dash prints the rows a palette jump uses, one per line.
func dash(session string) error {
	rows, err := dashRows(session)
	if err != nil {
		return err
	}
	for _, r := range rows {
		fmt.Println(r)
	}
	return nil
}

// yankLines returns the output a pane produced since the last Enter, the same
// rows prefix y copies. A pane that has never been sent an Enter has nothing
// to cut at, so it has no output to print.
func yankLines(session, target string) ([]string, error) {
	m, err := transport.RPC(session, wire.Msg{Action: "yank", Target: target})
	if err != nil {
		return nil, err
	}
	if !m.OK {
		return nil, fmt.Errorf("%s", m.Error)
	}
	var res struct {
		Lines  []string `json:"lines"`
		Start  int      `json:"start"`
		Rows   int      `json:"rows"`
		Anchor bool     `json:"anchor"`
	}
	if len(m.Res) > 0 {
		if err := json.Unmarshal(m.Res, &res); err != nil {
			return nil, err
		}
	}
	if !res.Anchor {
		return nil, fmt.Errorf("pane %s has no Enter yet", target)
	}
	if res.Start < 0 || res.Start > res.Rows || res.Rows > len(res.Lines) {
		return nil, fmt.Errorf("yank reply out of range")
	}
	lines := res.Lines[res.Start:res.Rows]
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines, nil
}

// waitResult is a wait's ending: the command's exit code when the pane could
// observe one, the reason the wait ended, and whether the quiet-idle timeout
// fired first.
type waitResult struct {
	Exit     *int   `json:"exit"`
	Reason   string `json:"reason"`
	TimedOut bool   `json:"timed_out"`
}

// runWait dials the pane socket directly, sends one wait request, writes the
// bytes frames to stdout as they arrive and returns the CLI exit code for the
// ending. The timeout is a quiet-idle deadline: every frame that arrives
// extends it, so a streaming command is not cut off mid-stream for exceeding
// the total, and only real silence ends it with 124.
func runWait(c *cmdFlags) (int, error) { return runWaitAt(nil, nil, c) }

// runWaitAt is runWait with explicit streams, so a test captures the stream
// without touching the process ones. A nil stream falls back to the process
// one at the first write, so a test that passes buffers never reads the
// globals and cannot race the tests that swap them.
func runWaitAt(out, errOut io.Writer, c *cmdFlags) (int, error) {
	stdout := func() io.Writer {
		if out == nil {
			return os.Stdout
		}
		return out
	}
	stderr := func() io.Writer {
		if errOut == nil {
			return os.Stderr
		}
		return errOut
	}
	if len(c.args) < 1 {
		return 0, fmt.Errorf("wait needs a pane id")
	}
	conn, err := net.DialTimeout("unix", paths.PaneSockAt(c.root, c.session, c.args[0]), time.Second)
	if err != nil {
		return 0, fmt.Errorf("pane %s: %v", c.args[0], err)
	}
	defer func() { _ = conn.Close() }()
	req := wire.Msg{Type: "req", Action: "wait", ID: 1}
	if err := wire.WriteMsg(conn, req); err != nil {
		return 0, fmt.Errorf("pane %s: %v", c.args[0], err)
	}
	// --json promises one JSON object on stdout, so the stream's own output
	// moves to stderr: the tail window and every bytes frame after it.
	frames := stdout()
	if c.jsonOut {
		frames = stderr()
	}
	extend := func() { _ = conn.SetReadDeadline(time.Now().Add(c.timeout)) }
	extend()
	tailed := false
	for {
		m, err := wire.ReadMsg(conn)
		if err != nil {
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				return waitExit(nil, true, ""), waitReport(stdout(), stderr(), c, waitResult{Reason: "timeout", TimedOut: true})
			}
			return 0, fmt.Errorf("pane %s: %v", c.args[0], err)
		}
		if m.Type == "resp" {
			if !m.OK {
				return 0, fmt.Errorf("%s", m.Error)
			}
			if m.WaitReason != "" {
				// The final reply names how the wait ended.
				res := waitResult{Exit: m.Exit, Reason: m.WaitReason}
				return waitExit(m.Exit, false, res.Reason), waitReport(stdout(), stderr(), c, res)
			}
			// Every other resp is the yank-shaped tail the wait opens with:
			// the output between the Enter anchor and the wait's connect.
			// The pane also broadcasts that window as bytes frames, so
			// nothing prints from the stream until the tail lands; after it
			// the guarantee is strict ordering.
			var tail struct {
				Lines []string `json:"lines"`
				Start int      `json:"start"`
				Rows  int      `json:"rows"`
			}
			if err := json.Unmarshal(m.Res, &tail); err != nil {
				return 0, fmt.Errorf("pane %s: %v", c.args[0], err)
			}
			if err := printTail(frames, tail.Lines, tail.Start, tail.Rows); err != nil {
				return 0, err
			}
			tailed = true
			extend()
			continue
		}
		extend()
		if tailed && m.Type == "bytes" {
			if _, err := frames.Write(m.Data); err != nil {
				return 0, err
			}
		}
	}
}

// printTail prints the tail's window of screen rows, trimming the trailing
// empty rows a prompt leaves behind. It refuses a window that does not fit,
// the way yank refuses one.
func printTail(out io.Writer, lines []string, start, rows int) error {
	if start < 0 || start > rows || rows > len(lines) {
		return fmt.Errorf("tail reply out of range")
	}
	shown := lines[start:rows]
	for len(shown) > 0 && shown[len(shown)-1] == "" {
		shown = shown[:len(shown)-1]
	}
	if len(shown) > 0 {
		fmt.Fprintln(out, strings.Join(shown, "\n"))
	}
	return nil
}

// waitStatus renders the status line a wait ends on. Dead and unknown stand
// apart from done so a caller skimming the line sees the shape at once.
func waitStatus(res waitResult) string {
	switch {
	case res.TimedOut:
		return "* timeout"
	case res.Reason == "dead":
		return "* dead"
	case res.Exit != nil:
		return fmt.Sprintf("* done, exit %d", *res.Exit)
	default:
		return fmt.Sprintf("* done, exit unknown (%s)", res.Reason)
	}
}

// waitExit maps a wait's ending to the CLI's own exit code: the command's
// code, 124 after the quiet-idle timeout, 1 on a dead pane, and 0 when no
// code was observed on a live pane, so a caller distinguishes a command that
// gave no code from a failed wait; the status line carries the reason.
func waitExit(exit *int, timedOut bool, reason string) int {
	switch {
	case timedOut:
		return 124
	case reason == "dead":
		return 1
	case exit != nil:
		return *exit
	}
	return 0
}

// waitReport prints the final answer: one JSON object on stdout with --json,
// one status line on stderr without.
func waitReport(out, errOut io.Writer, c *cmdFlags, res waitResult) error {
	if c.jsonOut {
		b, err := json.Marshal(res)
		if err != nil {
			return err
		}
		fmt.Fprintln(out, string(b))
		return nil
	}
	fmt.Fprintln(errOut, waitStatus(res))
	return nil
}

// peek prints the screen a palette row shows.
func peek(session, target string, lines int) error {
	m, err := transport.RPC(session, wire.Msg{Action: "read", Target: target})
	if err != nil {
		return err
	}
	if !m.OK {
		return fmt.Errorf("%s", m.Error)
	}
	var res struct {
		Lines []string `json:"lines"`
	}
	_ = json.Unmarshal(m.Res, &res)
	out := res.Lines
	if lines > 0 && len(out) > lines {
		out = out[len(out)-lines:]
	}
	fmt.Println(strings.Join(out, "\n"))
	return nil
}
