package clidoc

var opsCommands = []cliCommand{
	// Secrets: the registry, the proxy endpoint and the value's routes. A
	// fetched value never reaches stdout, argv, a log or the state file.
	{
		name:    "secret register",
		args:    "<name> --tool op --ref R [--upstream URL --header T] [--env K=V]...",
		summary: "register a secret: how to fetch it and where it rides",
		flags: []cliFlag{
			{"s", "name", "session name"},
			{"tool", "op", "tool that prints the value: op or pass"},
			{"ref", "R", "reference the tool resolves: an op:// URI or a store path"},
			{"upstream", "URL", "pin the proxy upstream the secret rides to"},
			{"header", "T", "proxy header template, {} marks the value slot"},
			{"env", "K=V", "extra environment entry for the tool; repeatable, credential names refused"},
		},
		example: `dm secret register gh-cli --tool op --ref 'op://Personal/github/token' --upstream https://api.github.com --header 'Authorization: Bearer {}'`,
		group:   groupSecrets,
	},
	{
		name:    "secret list",
		summary: "print registered secret names and references only",
		flags:   []cliFlag{{"s", "name", "session name"}},
		group:   groupSecrets,
	},
	{
		name:    "secret revoke",
		args:    "<name>",
		summary: "remove a secret and drop its value everywhere",
		flags:   []cliFlag{{"s", "name", "session name"}},
		group:   groupSecrets,
	},
	{
		name:    "secret use",
		args:    "<name>",
		summary: "fetch a secret, redact it in every pane, and print the proxy endpoint URL when the secret rides one",
		flags:   []cliFlag{{"s", "name", "session name"}},
		example: `dm secret use gh-cli`,
		group:   groupSecrets,
	},
	{
		name:    "secret hydrate",
		args:    "<name> --to P",
		summary: "fetch a secret and write it to a file at 0600",
		flags: []cliFlag{
			{"s", "name", "session name"},
			{"to", "P", "file path to write"},
		},
		group: groupSecrets,
	},
	{
		name:    "secret type",
		args:    "<name> --to PANE",
		summary: "fetch a secret and type it into a pane",
		flags: []cliFlag{
			{"s", "name", "session name"},
			{"to", "PANE", "target pane id"},
		},
		example: `dm secret type gh-cli --to w1p1`,
		group:   groupSecrets,
	},
	{
		name:    "secret sync",
		args:    "[--from M] [--trust]",
		summary: "apply a .dm-secrets.kdl mapping: register its secrets, ingest its files, redact everywhere",
		flags: []cliFlag{
			{"s", "name", "session name"},
			{"from", "M", "mapping path, default .dm-secrets.kdl in the working directory"},
			{"trust", "", "trust a mapping outside the config directory: allow secret blocks and file paths anywhere"},
		},
		example: `dm secret sync`,
		group:   groupSecrets,
	},

	// The plan group, under dm plan: the plan file's verbs, run by the same
	// package that always ran them. The rows carry no flag list on purpose:
	// internal/dungeon parses its own flags and prints its own help, and a
	// second copy here would drift. The args column is that usage text's
	// shape, and dm plan <verb> --help is the flag reference.
	{
		name:    "plan init",
		args:    "[--dir path] [--encounter name] [--base branch] [--force]",
		summary: "write a starter .dungeon/plan.kdl and a .dungeon/.gitignore that keeps the run out of git",
		group:   groupPlan,
	},
	{
		name:    "plan check",
		args:    "[--json] [--plan path] [path]",
		summary: "validate a plan: exit 0 clean, 1 findings, 2 unreadable",
		group:   groupPlan,
	},
	{
		name:    "plan status",
		args:    "[--json] [--plan path] [--state path]",
		summary: "who is working, who is not, and which pane they are in",
		group:   groupPlan,
	},
	{
		name:    "plan set",
		args:    "unit|minion <id> <status> [--note text]",
		summary: "record a change to a unit or a minion",
		group:   groupPlan,
	},
	{
		name:    "plan edit",
		args:    "unit|minion <id> [--goal text] [--accept cmd] [--paths-add glob]...",
		summary: "change the plan without hand-editing the file, printing the diff",
		group:   groupPlan,
	},
	{
		name:    "plan view",
		args:    "[--once] [--interval 2s] [--plan path] [--state path]",
		summary: "the live table: j/k move, g/G ends, d detail, space actions",
		group:   groupPlan,
	},
	{
		name:    "plan export",
		args:    "[-o path] [--plan path] [--state path] [--open]",
		summary: "write one self contained HTML page for a finished encounter",
		group:   groupPlan,
	},
	{
		name:    "plan fleet",
		args:    "[--once] [--json] [--interval 2s] [--all]",
		summary: "every encounter in one pane; --all gathers every plan in the session",
		group:   groupPlan,
	},
	{
		name:    "plan attach",
		args:    "<unit> <path>",
		summary: "keep a file with a unit: a brief, a report, a handoff note",
		group:   groupPlan,
	},
	{
		name:    "plan link",
		args:    "<unit> <url> | --clear",
		summary: "pin a pull request, a review or any link to a unit",
		group:   groupPlan,
	},
	{
		name:    "plan up",
		args:    "[--all [--only name]] [--no-dispatch] [--split right|down|left|up]",
		summary: "spawn a workspace, a tab per role and a pane per minion",
		group:   groupPlan,
	},
	{
		name:    "plan next",
		args:    "[--all [--only name]] [--timeout 30m] [--dry-run] [--force]",
		summary: "settle the lanes that stopped and dispatch the units whose deps landed",
		group:   groupPlan,
	},
	{
		name:    "plan land",
		args:    "[--all [--only name] [--branch name]] [--no-gate] [--force]",
		summary: "merge the done units into the encounter's integration branch and run their accept",
		group:   groupPlan,
	},
	{
		name:    "plan down",
		args:    "[--force] [--plan path] [--state path]",
		summary: "close the lanes and the encounter tab",
		group:   groupPlan,
	},
	{
		name:    "plan clear",
		args:    "[--plan path] [--remove] [--remove-worktrees] [--dry-run]",
		summary: "delete the plan of every encounter whose units are all done or canceled",
		group:   groupPlan,
	},

	// Documentation.
	{
		name:    "config",
		args:    "[--json]",
		summary: "report whether the config file parses, or print the whole error",
		flags:   []cliFlag{{"json", "", "print JSON"}},
		example: "dm config",
		group:   groupDocs,
	},
	{
		name:    "version",
		args:    "[--json]",
		summary: "print the version, commit and platform",
		flags:   []cliFlag{{"json", "", "print JSON"}},
		group:   groupDocs,
	},
	{
		name:    "doctor",
		args:    "[--json]",
		summary: "report whether this machine can run dm: platform, backend, git, harnesses and helpers",
		flags: []cliFlag{
			{"s", "name", "session name"},
			{"json", "", "print JSON"},
		},
		example: "dm doctor --json",
		group:   groupDocs,
	},
	{
		name:    "man",
		args:    "[-o path]",
		summary: "print the man page, or write it to a file",
		flags:   []cliFlag{{"o", "path", "write the page to this path, or - for stdout"}},
		group:   groupDocs,
	},
	{
		name:    "llms",
		args:    "[-o path]",
		summary: "print llms.txt, or write it to a file",
		flags:   []cliFlag{{"o", "path", "write the document to this path, or - for stdout"}},
		group:   groupDocs,
	},
	{
		name:    "html",
		args:    "[-o path]",
		summary: "open this page as HTML in a browser, or write it to a file",
		flags:   []cliFlag{{"o", "path", "write the page to this path, or - for stdout"}},
		example: "dm html -o dm.html",
		group:   groupDocs,
	},
	{
		name:    "provision",
		args:    "[--check | --print | --uninstall]",
		summary: "link this checkout's extension and skill into the pi harness",
		flags: []cliFlag{
			{"check", "", "report each target and exit non-zero when one is not ok"},
			{"print", "", "print the plan and write nothing"},
			{"uninstall", "", "remove the links this checkout owns"},
		},
		example: "dm provision --check",
		group:   groupDocs,
	},
}
