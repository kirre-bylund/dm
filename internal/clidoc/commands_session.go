package clidoc

var sessionCommands = []cliCommand{
	// Sessions.
	// -L and --force ride the args line of the verbs that start a session
	// rather than their flag rows: the layout path registers both itself, so a
	// row that declared them would register each one twice. --force sits inside
	// the -L brackets because it means nothing without a layout: the code
	// refuses it rather than reset a session. The LAYOUTS section says what
	// they do.
	{
		name:    "",
		args:    "[-s name] [-L layout [--force]]",
		summary: "attach to a session, creating it if needed",
		flags:   []cliFlag{{"s", "name", "session name"}},
		group:   groupSessions,
	},
	{
		name:    "attach",
		aliases: []string{"a"},
		args:    "[-s name] [-L layout [--force]]",
		summary: "attach to a session, creating it if needed",
		flags:   []cliFlag{{"s", "name", "session name"}},
		group:   groupSessions,
	},
	{
		name:    "new",
		args:    "[-s name] [-L layout [--force]]",
		summary: "start a session without attaching",
		flags:   []cliFlag{{"s", "name", "session name"}},
		group:   groupSessions,
	},
	{
		name:    "size",
		args:    "[COLSxROWS]",
		summary: "print the session's size, or set it",
		flags:   []cliFlag{{"s", "name", "session name"}},
		example: "dm size 133x43",
		group:   groupSessions,
	},
	{
		name:    "ls",
		aliases: []string{"list-sessions"},
		summary: "list sessions with pane counts and project",
		flags: []cliFlag{
			{"s", "name", "session name"},
			{"json", "", "print JSON"},
		},
		group: groupSessions,
	},
	{
		name:    "web",
		args:    "[-s name] [--addr host:port] [--token t] [--restart] [--read-only]",
		summary: "serve the session to a browser, for a phone on your tailnet",
		flags: []cliFlag{
			{"s", "name", "session name"},
			{"addr", "host:port", "listen address"},
			{"token", "t", "access token; config.kdl web-token pins it, and one is generated when neither is set"},
			{"restart", "", "close the daemon's listener and bind a fresh one"},
			{"read-only", "", "refuse keys, messages and actions"},
		},
		example: "dm web --addr you.ts.net:8099",
		group:   groupSessions,
	},
	{
		name:    "kill",
		args:    "[-s name]",
		summary: "stop a session's server (panes survive)",
		flags:   []cliFlag{{"s", "name", "session name"}},
		group:   groupSessions,
	},
	{
		name:    "restart",
		args:    "[-s name]",
		summary: "restart a session's server and its clients, keeping the panes",
		flags:   []cliFlag{{"s", "name", "session name"}},
		group:   groupSessions,
	},
	{
		name:    "purge",
		args:    "[--dry-run]",
		summary: "remove dead sessions whose panes are gone",
		flags:   []cliFlag{{"dry-run", "", "print what would be removed"}},
		group:   groupSessions,
	},
	{
		name:    "reset",
		args:    "[-s name | --all] --force",
		summary: "discard a session and its panes for a full restart",
		flags: []cliFlag{
			{"s", "name", "session name"},
			{"all", "", "reset every session"},
			{"force", "", "confirm the discard"},
		},
		group: groupSessions,
	},
	{
		name:    "upgrade",
		args:    "[--check] [--force]",
		summary: "move this binary to the latest release",
		flags: []cliFlag{
			{"check", "", "report whether a newer release exists, and write nothing"},
			{"force", "", "reinstall even when already current"},
		},
		example: "dm upgrade --check",
		group:   groupSessions,
	},
	{
		name:    "exec",
		args:    "'<json>' [-s name]",
		summary: "send an action as JSON",
		flags: []cliFlag{
			{"s", "name", "session name"},
			{"action-json", "", "action JSON"},
		},
		example: `dm exec '{"action":"split","target":"w1p1","dir":"right"}'`,
		group:   groupSessions,
	},

	// Layouts: capture a session's shape under a name, then seed a new
	// session from it.
	{
		name:    "layout save",
		args:    "<name> [-s name] [--force]",
		summary: "capture a session's shape as a named layout file",
		flags: []cliFlag{
			{"s", "name", "session the layout is captured from"},
			{"force", "", "overwrite an existing layout file"},
		},
		example: `dm layout save work -s base`,
		group:   groupLayouts,
	},
	{
		name:    "layout ls",
		summary: "list layout files with their workspace, window and pane counts",
		group:   groupLayouts,
	},
	{
		name:    "layout show",
		args:    "<name>",
		summary: "print a layout file unchanged",
		example: `dm layout show work`,
		group:   groupLayouts,
	},
	{
		name:    "layout rm",
		args:    "<name>",
		summary: "delete a layout file",
		group:   groupLayouts,
	},
}
