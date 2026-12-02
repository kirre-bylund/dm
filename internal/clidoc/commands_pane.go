package clidoc

var paneCommands = []cliCommand{
	// Panes.
	{
		name:    "write-to",
		aliases: []string{"write"},
		args:    "<pane> --msg T",
		summary: "type text into a pane (--enter to accept)",
		flags: []cliFlag{
			{"s", "name", "session name"},
			{"msg", "", "message text"},
			{"enter", "", "press enter after the message"},
		},
		example: `dm write-to w1p1 --msg 'ls -la' --enter`,
		group:   groupPanes,
	},
	{
		name:    "split",
		args:    "<pane> --dir D",
		summary: "split a pane: left right up down",
		flags: []cliFlag{
			{"s", "name", "session name"},
			{"dir", "D", "split direction: left right up down"},
			{"argv", "CMD", "run CMD as the new pane's program; repeat once per word"},
			{"json", "", "print JSON"},
		},
		group: groupPanes,
	},
	{
		name:    "focus",
		args:    "<pane>",
		summary: "focus a pane",
		flags:   []cliFlag{{"s", "name", "session name"}},
		group:   groupPanes,
	},
	{
		name:    "next-pane",
		summary: "focus the next pane",
		flags:   []cliFlag{{"s", "name", "session name"}},
		group:   groupPanes,
	},
	{
		name:    "prev-pane",
		summary: "focus the previous pane",
		flags:   []cliFlag{{"s", "name", "session name"}},
		group:   groupPanes,
	},

	// Plugins.
	{
		name:    "plugin list",
		summary: "list the plugins the config declares",
		flags: []cliFlag{
			{"s", "name", "session name"},
			{"json", "", "print the server's JSON"},
		},
		group: groupPanes,
	},
	{
		name:    "plugin start",
		args:    "<name> [--split | --window] [--target <pane>]",
		summary: "open a plugin pane",
		flags: []cliFlag{
			{"s", "name", "session name"},
			{"split", "", "open beside the focused pane (the default)"},
			{"window", "", "open in a new window"},
			{"target", "PANE", "the pane to open beside, or the source window"},
		},
		group: groupPanes,
	},

	// Windows and workspaces.
	{
		name:    "rename-workspace",
		args:    "<ws> <name>",
		summary: "rename a workspace",
		flags:   []cliFlag{{"s", "name", "session name"}},
		group:   groupWindows,
	},
	{
		name:    "set-project",
		args:    "<ws> [name]",
		summary: "set a workspace's project, or clear it with no name",
		flags:   []cliFlag{{"s", "name", "session name"}},
		example: "dm set-project s1 dm",
		group:   groupWindows,
	},
	{
		name:    "new-window",
		args:    "[--argv CMD]...",
		summary: "open a new window",
		flags: []cliFlag{
			{"s", "name", "session name"},
			{"argv", "CMD", "run CMD as the new pane's program; repeat once per word"},
		},
		group: groupWindows,
	},
	{
		name:    "next-window",
		summary: "focus the next window",
		flags:   []cliFlag{{"s", "name", "session name"}},
		group:   groupWindows,
	},
	{
		name:    "prev-window",
		summary: "focus the previous window",
		flags:   []cliFlag{{"s", "name", "session name"}},
		group:   groupWindows,
	},
}
