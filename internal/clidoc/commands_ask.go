package clidoc

var askCommands = []cliCommand{
	// The ask store, under dm ask: the questions an agent puts to the reader.
	// A pi extension in a pane drives these verbs, because it has no other way
	// in. The bodies come from stdin: a question set is too big for argv.
	{
		name:    "ask list",
		args:    "[--json]",
		summary: "print the questions the session lists, oldest first",
		flags: []cliFlag{
			{"s", "name", "session name"},
			{"json", "", "print JSON"},
		},
		group: groupAsk,
	},
	{
		name:    "ask open",
		args:    "--pane P --tool-call ID [--json]",
		summary: "open an ask on a pane and give it the focus, reading {questions} on stdin",
		flags: []cliFlag{
			{"s", "name", "session name"},
			{"pane", "P", "pane the ask belongs to"},
			{"tool-call", "ID", "the agent's tool call the questions belong to"},
			{"json", "", "print JSON"},
		},
		example: `echo '{"questions":[{"question":"Which base?","header":"base","options":[{"label":"main"}]}]}' | dm ask open --pane w1p1 --tool-call toolu_1`,
		group:   groupAsk,
	},
	{
		name:    "ask await",
		args:    "<id> [--timeout 25s] [--json]",
		summary: "block until the ask is answered, or print pending",
		flags: []cliFlag{
			{"s", "name", "session name"},
			{"timeout", "D", "wait timeout, capped at 25s"},
			{"json", "", "print JSON"},
		},
		example: `dm ask await a1 --json`,
		group:   groupAsk,
	},
	{
		name:    "ask answer",
		args:    "<id> [--json]",
		summary: "answer an ask, reading {items,globalNote,cancel} on stdin",
		flags: []cliFlag{
			{"s", "name", "session name"},
			{"json", "", "print JSON"},
		},
		example: `echo '{"items":[{"questionIndex":0,"optionIndexes":[0]}]}' | dm ask answer a1`,
		group:   groupAsk,
	},
	{
		name:    "ask close",
		args:    "<id> [--json]",
		summary: "drop an ask from the store, idempotently",
		flags: []cliFlag{
			{"s", "name", "session name"},
			{"json", "", "print JSON"},
		},
		group: groupAsk,
	},

	// The form store, under dm form: a float the client paints from a JSON
	// document, the ask store's sibling. The payload comes from stdin: a field
	// set is too big for argv.
	{
		name:    "form list",
		args:    "[--json]",
		summary: "print the forms the session lists, oldest first",
		flags: []cliFlag{
			{"s", "name", "session name"},
			{"json", "", "print JSON"},
		},
		group: groupForm,
	},
	{
		name:    "form open",
		args:    "--pane P --spec - [--json]",
		summary: "open a form on a pane and give it the focus, reading {askedBy,fields} on stdin",
		flags: []cliFlag{
			{"s", "name", "session name"},
			{"pane", "P", "pane the form belongs to"},
			{"spec", "-", "where the payload comes from; - is stdin"},
			{"json", "", "print JSON"},
		},
		example: `echo '{"askedBy":"pi","fields":[{"name":"project","kind":"text","label":"Project"}]}' | dm form open --pane w1p1 --spec -`,
		group:   groupForm,
	},
	{
		name:    "form await",
		args:    "<id> [--timeout 25s] [--json]",
		summary: "block until the form is answered, or print pending",
		flags: []cliFlag{
			{"s", "name", "session name"},
			{"timeout", "D", "wait timeout, capped at 25s"},
			{"json", "", "print JSON"},
		},
		example: `dm form await f1 --json`,
		group:   groupForm,
	},
	{
		name:    "form answer",
		args:    "<id> [--json]",
		summary: "answer a form, reading {values,cancel} on stdin",
		flags: []cliFlag{
			{"s", "name", "session name"},
			{"json", "", "print JSON"},
		},
		example: `echo '{"values":{"project":"dm"}}' | dm form answer f1`,
		group:   groupForm,
	},
	{
		name:    "form close",
		args:    "<id> [--json]",
		summary: "drop a form from the store, idempotently",
		flags: []cliFlag{
			{"s", "name", "session name"},
			{"json", "", "print JSON"},
		},
		group: groupForm,
	},
}
