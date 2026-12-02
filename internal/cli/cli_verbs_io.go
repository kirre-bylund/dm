package cli

import (
	"dm/internal/clidoc"
	"dm/internal/client"
	"dm/internal/dungeon"
	"dm/internal/transport"
	"dm/internal/wire"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
)

// runWriteToVerb runs the write-to verb.
func runWriteToVerb(root, verb string, args []string) error {
	c := newFlagsAt(root, "write-to")
	if err := c.parse(args); err != nil {
		return err
	}
	if err := c.extraArg(1); err != nil {
		return err
	}
	if len(c.args) < 1 {
		return fmt.Errorf("write-to needs a pane id")
	}
	if c.msg == "" && !c.enter {
		return fmt.Errorf("write-to needs --msg or --enter")
	}
	return printRPC(c.session, wire.Msg{Action: "write-to", Target: c.args[0], Msg: c.msg, Enter: c.enter})
}

// runReadVerb runs the read verb.
func runReadVerb(root, verb string, args []string) error {
	c := newFlagsAt(root, "read")
	if err := c.parse(args); err != nil {
		return err
	}
	if err := c.extraArg(1); err != nil {
		return err
	}
	if len(c.args) < 1 {
		return fmt.Errorf("read needs a pane id")
	}
	action := "read"
	if c.scrollback >= 0 {
		action = "history"
	}
	m, err := transport.RPC(c.session, wire.Msg{Action: action, Target: c.args[0], Count: c.scrollback})
	if err != nil {
		return err
	}
	if !m.OK {
		return fmt.Errorf("%s", m.Error)
	}
	var res struct {
		Lines  []string    `json:"lines"`
		Status wire.Status `json:"status"`
	}
	_ = json.Unmarshal(m.Res, &res)
	lines := res.Lines
	if c.lines > 0 && len(lines) > c.lines {
		lines = lines[len(lines)-c.lines:]
	}
	fmt.Println(strings.Join(lines, "\n"))
	return nil
}

// runYankVerb runs the yank verb.
func runYankVerb(root, verb string, args []string) error {
	c := newFlagsAt(root, "yank")
	if err := c.parse(args); err != nil {
		return err
	}
	if err := c.extraArg(1); err != nil {
		return err
	}
	if len(c.args) < 1 {
		return fmt.Errorf("yank needs a pane id")
	}
	lines, err := yankLines(c.session, c.args[0])
	if err != nil {
		return err
	}
	if c.lines > 0 && len(lines) > c.lines {
		lines = lines[len(lines)-c.lines:]
	}
	fmt.Println(strings.Join(lines, "\n"))
	return nil
}

// runWaitVerb runs the wait verb.
func runWaitVerb(root, verb string, args []string) error {
	c := newFlagsAt(root, "wait")
	if err := c.parse(args); err != nil {
		return err
	}
	if err := c.extraArg(1); err != nil {
		return err
	}
	code, err := runWait(c)
	if err != nil {
		return err
	}
	// The CLI's own exit code mirrors the command's. The nonzero code
	// leaves through os.Exit, so main keeps its one error exit for a
	// failed wait, not a command that reported a code.
	if code != 0 {
		os.Exit(code)
	}
	return nil
}

// runSplitVerb runs the split verb.
func runSplitVerb(root, verb string, args []string) error {
	c := newFlagsAt(root, "split")
	if err := c.parse(args); err != nil {
		return err
	}
	if err := c.extraArg(1); err != nil {
		return err
	}
	if len(c.args) < 1 {
		return fmt.Errorf("split needs a pane id")
	}
	if c.jsonOut {
		return printRPC(c.session, wire.Msg{Action: "split", Target: c.args[0], Dir: c.dir, Argv: c.argv})
	}
	m, err := transport.RPC(c.session, wire.Msg{Action: "split", Target: c.args[0], Dir: c.dir, Argv: c.argv})
	if err != nil {
		return err
	}
	if !m.OK {
		return fmt.Errorf("%s", m.Error)
	}
	var res struct {
		Pane string `json:"pane"`
	}
	_ = json.Unmarshal(m.Res, &res)
	fmt.Println(res.Pane)
	return nil
}

// runFocusVerb runs the focus verb.
func runFocusVerb(root, verb string, args []string) error {
	c := newFlagsAt(root, "focus")
	if err := c.parse(args); err != nil {
		return err
	}
	if err := c.extraArg(1); err != nil {
		return err
	}
	if len(c.args) < 1 {
		return fmt.Errorf("focus needs a pane id")
	}
	return printRPC(c.session, wire.Msg{Action: "focus", Target: c.args[0]})
}

// runRenameWorkspaceVerb runs the rename-workspace verb.
func runRenameWorkspaceVerb(root, verb string, args []string) error {
	c := newFlagsAt(root, "rename-workspace")
	if err := c.parse(args); err != nil {
		return err
	}
	if err := c.extraArg(2); err != nil {
		return err
	}
	if len(c.args) < 2 {
		return fmt.Errorf("rename-workspace needs a workspace id and a name")
	}
	return printRPC(c.session, wire.Msg{Action: "rename-workspace", Target: c.args[0], Name: c.args[1]})
}

// runSetProjectVerb runs the set-project verb.
func runSetProjectVerb(root, verb string, args []string) error {
	c := newFlagsAt(root, "set-project")
	if err := c.parse(args); err != nil {
		return err
	}
	if err := c.extraArg(2); err != nil {
		return err
	}
	if len(c.args) < 1 {
		return fmt.Errorf("set-project needs a workspace id and a project name")
	}
	name := ""
	if len(c.args) > 1 {
		name = c.args[1]
	}
	return printRPC(c.session, wire.Msg{Action: "set-project", Target: c.args[0], Name: name})
}

// runNewWindowVerb runs the new-window verb.
func runNewWindowVerb(root, verb string, args []string) error {
	c := newFlagsAt(root, "new-window")
	if err := c.parse(args); err != nil {
		return err
	}
	if err := c.extraArg(0); err != nil {
		return err
	}
	return printRPC(c.session, wire.Msg{Action: "new-window", Argv: c.argv})
}

// runNextPaneVerb runs the next-pane verb.
func runNextPaneVerb(root, verb string, args []string) error {
	c := newFlagsAt(root, verb)
	if err := c.parse(args); err != nil {
		return err
	}
	if err := c.extraArg(0); err != nil {
		return err
	}
	return printRPC(c.session, wire.Msg{Action: verb})
}

// runStatusVerb runs the status verb.
func runStatusVerb(root, verb string, args []string) error {
	c := newFlagsAt(root, "status")
	if err := c.parse(args); err != nil {
		return err
	}
	if err := c.extraArg(1); err != nil {
		return err
	}
	target := ""
	if len(c.args) > 0 {
		target = c.args[0]
	}
	if target == "" {
		m, err := transport.RPC(c.session, wire.Msg{Action: "status"})
		if err != nil {
			return err
		}
		if !m.OK {
			return fmt.Errorf("%s", m.Error)
		}
		var st map[string]wire.Status
		_ = json.Unmarshal(m.Res, &st)
		ids := make([]string, 0, len(st))
		for id := range st {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, id := range ids {
			s := st[id]
			fmt.Printf("%s\t%s\t%s\n", id, s.State, s.Message)
		}
		return nil
	}
	m, err := transport.RPC(c.session, wire.Msg{Action: "status", Target: target})
	if err != nil {
		return err
	}
	if !m.OK {
		return fmt.Errorf("%s", m.Error)
	}
	var st wire.Status
	_ = json.Unmarshal(m.Res, &st)
	fmt.Printf("%s\t%s\t%s\n", target, st.State, st.Message)
	return nil
}

// runDashVerb runs the dash verb.
func runDashVerb(root, verb string, args []string) error {
	c := newFlagsAt(root, "dash")
	if err := c.parse(args); err != nil {
		return err
	}
	if err := c.extraArg(0); err != nil {
		return err
	}
	return dash(c.session)
}

// runPeekVerb runs the peek verb.
func runPeekVerb(root, verb string, args []string) error {
	c := newFlagsAt(root, "peek")
	if err := c.parse(args); err != nil {
		return err
	}
	if err := c.extraArg(1); err != nil {
		return err
	}
	if len(c.args) < 1 {
		return fmt.Errorf("peek needs a target")
	}
	return peek(c.session, c.args[0], c.lines)
}

// runPluginVerb runs the plugin verb.
func runPluginVerb(root, verb string, args []string) error {
	c := newFlagsAt(root, "plugin")
	if err := c.parse(args); err != nil {
		return err
	}
	return runPlugin(c)
}

// runMsgVerb runs the msg verb.
func runMsgVerb(root, verb string, args []string) error {
	c := newFlagsAt(root, "msg")
	if err := c.parse(args); err != nil {
		return err
	}
	return runBox(c)
}

// runAskVerb runs the ask verb.
func runAskVerb(root, verb string, args []string) error {
	c := newFlagsAt(root, "ask")
	if err := c.parse(args); err != nil {
		return err
	}
	return runAsk(c)
}

// runFormVerb runs the form verb.
func runFormVerb(root, verb string, args []string) error {
	c := newFlagsAt(root, "form")
	if err := c.parse(args); err != nil {
		return err
	}
	return runForm(c)
}

// runListVerb runs the list verb.
func runListVerb(root, verb string, args []string) error {
	c := newFlagsAt(root, "list")
	if err := c.parse(args); err != nil {
		return err
	}
	if err := c.extraArg(0); err != nil {
		return err
	}
	return runList(c)
}

// runSecretVerb runs the secret verb.
func runSecretVerb(root, verb string, args []string) error {
	c := newFlagsAt(root, "secret")
	if err := c.parse(args); err != nil {
		return err
	}
	return runSecret(c)
}

// runPlanVerb runs the plan verb.
func runPlanVerb(root, verb string, args []string) error {
	// The plan group: dungeon's verbs under dm's front door. The package
	// routes every verb itself, so this case forwards and reimplements
	// nothing. Its exit codes are part of its contract, so a nonzero one
	// leaves through os.Exit the way wait mirrors the command it ran, and
	// a bare `dm plan` prints the group's usage and exits 2.
	if code := dungeon.Run(args); code != 0 {
		os.Exit(code)
	}
	return nil
}

// runLayoutVerb runs the layout verb.
func runLayoutVerb(root, verb string, args []string) error {
	return runLayout(args)
}

// runDefaultVerb treats a bare word as a session name and leading flags as
// attach flags.
func runDefaultVerb(root string, argv []string) error {
	// A bare word is a session name; leading flags are attach flags.
	// A bad flag there is a top-level mistake, so the usage it
	// raises carries the whole grouped surface.
	c := newFlagsAt(root, "attach")
	c.usage = clidoc.UsageText
	if err := c.parse(argv); err != nil {
		return err
	}
	if err := c.extraArg(1); err != nil {
		return err
	}
	name := c.session
	if len(c.args) > 0 {
		name = c.args[0]
	}
	layoutPath, target, err := startLayout(c, name)
	if err != nil {
		return err
	}
	return client.RunWithLayout(target, layoutPath)
}
