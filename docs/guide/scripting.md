# Scripting

Every dm surface sends the same JSON actions, so a script drives the session
your keys drive. Read this page to send one action, read a pane, and install
dm's tools into an agent harness.

## One action a request

Every client speaks newline-free, length-prefixed JSON over the session socket
at `sessions/<name>/server.sock`, under the state root. `dm exec` sends one
object and prints the reply.

```sh
dm exec '{"action":"split","target":"w1p1","dir":"left"}'
dm exec '{"action":"focus-dir","dir":"right"}'
dm exec '{"action":"new-window","name":"tests"}'
```

`dm exec` prints the response as JSON, indented, so a `split` answers with the
new pane id. An action with no reply body prints `null`. A failed action prints
the daemon's message on stderr as `dm: <message>` and exits 1. One example is
`dm: dir must be left, right, up or down`.

`dm exec` takes `-s` and `--action-json`. `dm man` names 71 of the 76 actions
with an example each, and `dm llms` lists the fields. This page names common
ones.

## The actions

| action | example | reply |
| --- | --- | --- |
| `split` | `{"action":"split","target":"w1p1","dir":"right"}` | `{"pane":"w1p2"}` |
| `focus-dir` | `{"action":"focus-dir","dir":"right"}` | none |
| `new-window` | `{"action":"new-window","name":"tests"}` | `{"window":"w2","pane":"w2p1"}` |
| `swap-panes` | `{"action":"swap-panes","target":"w1p1","other":"w1p2"}` | none |
| `move-pane` | `{"action":"move-pane","target":"w1p1","other":"w1p2","dir":"right"}` | `{"pane":"w1p1"}` |
| `select-layout` | `{"action":"select-layout","layout":"tiled"}` | `{"layout":"tiled"}` |
| `synchronize-panes` | `{"action":"synchronize-panes","on":true}` | `{"sync":true}` |
| `write-to` | `{"action":"write-to","target":"w1p1","msg":"go test ./...","enter":true}` | `{"pane":"w1p1"}` |
| `exec` | `{"action":"exec","target":"w1p1","msg":"go test ./..."}` | `{"pane":"w1p1"}` |
| `keys` | `{"action":"keys","target":"w1p1","keys":"Aw=="}` | none |
| `read` | `{"action":"read","target":"w1p1"}` | `{"lines":[...],"status":{...}}` |
| `history` | `{"action":"history","target":"w1p1","count":200}` | `{"lines":[...]}` |
| `yank` | `{"action":"yank","target":"w1p1"}` | `{"lines":[...],...}` |
| `status` | `{"action":"status","target":"w1p1"}` | `{"state":"working","message":"..."}` |

`swap-panes` takes `dir` or `other`, never both. A `split` with no target splits
the focused pane, in that pane's folder unless the request names a `cwd`. `exec`
is `write-to` with Enter pressed, and `keys` carries raw bytes as base64.
`toggle-secrets` refuses a `dm exec` request.

## The verbs

| verb | example | what it prints |
| --- | --- | --- |
| `dm new` | `dm new -s work` | the session name |
| `dm list` | `dm list` | panes as a table; `--json` prints the snapshot and the layout tree |
| `dm split` | `dm split w1p1 --dir right` | the new pane id |
| `dm focus` | `dm focus w1p2` | `null` |
| `dm write-to` | `dm write-to w1p1 --msg 'go test ./...' --enter` | the pane it wrote to |
| `dm read` | `dm read w1p1 --lines 20` | the screen; `--scrollback 200` the rows above it |
| `dm yank` | `dm yank w1p1` | the output since the last Enter |
| `dm wait` | `dm wait w1p1 --timeout 10m` | the output on stdout, then the ending on stderr |
| `dm status` | `dm status w1p1` | one pane's state; no pane prints every pane |
| `dm new-window` | `dm new-window` | `{"window":"w2","pane":"w2p1"}` |
| `dm msg list` | `dm msg list --key build --limit 20` | one row per entry |
| `dm ask open` | `dm ask open --pane w1p1 --tool-call toolu_1 < ask.json` | the ask id |
| `dm ask answer` | `dm ask answer a1 < answer.json` | one line per item, or `cancelled` |
| `dm form open` | `dm form open --pane w1p1 --spec - < form.json` | the form id |
| `dm form answer` | `dm form answer f1 < answer.json` | one line per field, or `cancelled` |
| `dm rename-workspace` | `dm rename-workspace s1 api-work` | the workspace's new name |
| `dm set-project` | `dm set-project s1 go-backend` | the workspace's new project |

`dm man` lists every verb with an example. A verb built on one action prints
its reply. `dm restart`, `dm kill` and `dm purge` manage the session process
instead, and [Durability](durability.md) covers them.

`dm wait` prints `* done, exit N`, `* done, exit unknown (<reason>)`,
`* timeout` or `* dead` on stderr. A timeout exits 124, a dead pane exits 1, and
a command's own code passes through.

`dm ask await` and `dm form await` print `pending` rather than blocking past
their bound.

```sh
dm msg post --key build --state done --msg 'all green'
dm msg wait --key build --state done --timeout 10m
dm ask await a1 --timeout 25s --json
dm form await f1 --timeout 25s --json
```

`dm msg wait` fails with `box: wait timed out` when its deadline passes.
`dm msg sub` streams until you interrupt it. [Message log](message-log.md),
[Asks](asks.md) and [Forms](forms.md) explain what each store holds.

## The session stream

`dm watch` prints one session as NDJSON, one JSON object per line. Pipe it into
`jq` to follow a session from a script.

By default every line is one record: a pane's content as ordered lines, not
cells at the pane's width. A reader draws a record at its own width, with no
terminal parser. Every record carries `v`, the stream version, and `t`, its type.
A pane's record also names its pane, beside `v` and `t`:

```json
{"v":1,"t":"line","pane":"w1p1","seq":9,"w":"hard","s":[[0,"done"]]}
```

`seq` counts records within one pane, not across the session, and the style table
is per pane too. Group the lines by `pane` before you read `seq` or a span index.

An `update` replaces one row, and its `of` names that row: a `line` record's `seq`
when the row arrived as a line, or the `id` a `lines` record gave it when the row
was already on the screen. Only the rows of a `lines` record carry an `id`.

| record | what it carries |
| --- | --- |
| `snapshot` | the session's topology |
| `styles` | the style table the other records index |
| `lines` | the screen when you subscribed, one entry per row, each with its own id |
| `line` | one line the pane finished |
| `update` | a row rewritten in place, such as a progress bar; `of` names the row |
| `cursor` | where the pane's cursor sits |
| `mode` | the alternate screen, the mouse and bracketed paste |
| `screen` | the cell grid while a program holds the alternate screen |
| `drop` | content the session could not send, with a reason |
| `exit` | a pane that died |

`dm watch --raw` prints the frames the verb printed before records: `snapshot`,
`screen`, `bytes` and `exit`. Each carries a `type` key, and a screen or its
output arrives as base64. A script that parses today's output takes `--raw`.

```sh
dm watch -s main | jq -c 'select(.t == "line")'
dm watch -s main --raw | jq .type
```

A record line is not a frame line: it carries `t`, never `type`. A record of
`t: "drop"` means content is missing. Print it rather than drawing a gap.

## The argv field

A `split`, `new-window` or `new-workspace` request may carry `argv`. The array
names the program and arguments the new pane runs instead of a shell.

```sh
dm exec '{"action":"split","target":"w1p1","dir":"right","argv":["htop"]}'
```

An empty element, a comma or a NUL byte is an error. The pane records its argv
in the state file. A restart that spawns panes fresh respawns the same program.
A pane with no argv runs `$SHELL` with `-l`. Only the launch argv is durable.
A pane that began as a shell and runs `pi` reopens as a shell.

## Provision a harness

`dm provision` installs the reading and the tools into pi, the harness dm ships
an adapter for.

```sh
dm provision              # link the extensions and the skills into ~/.pi/agent
dm provision --check      # exit 1 unless every link is in place, in this repo
dm provision --print      # say what a run would do, write nothing
dm provision --uninstall  # remove a link it made, never a file you put there
```

The verb walks up to the nearest `skills/dm-agent/dm-agent.ts`, and refuses
outside a checkout. Every link points into the checkout, so an edit is live:

| link | target |
| --- | --- |
| `~/.pi/agent/extensions/dm-agent.ts` | `skills/dm-agent/dm-agent.ts` |
| `~/.pi/agent/extensions/dungeon-watch.ts` | `skills/dungeon/dungeon-watch.ts` |
| `~/.pi/agent/skills/dm-fleet` | `skills/dm-fleet` |
| `~/.pi/agent/skills/dungeon` | `skills/dungeon` |

A second run replaces a wrong link and leaves a correct one alone. A file or a
directory at one of those paths stops the run before it writes. `--check`
prints one line per target and exits 1 unless every one is `ok`.

| state | what it means |
| --- | --- |
| `ok` | a symlink whose target exists inside this repo |
| `missing` | nothing at the link path |
| `dangling` | a symlink whose target does not exist |
| `foreign` | a file, a directory, or a symlink that resolves outside the repo |

## The four tools

`skills/dm-agent/dm-agent.ts` registers four tools, each an action enum over
`dm ... --json`.

| tool | actions | reach |
| --- | --- | --- |
| `dm_layout` | `list`, `split`, `window`, `focus`, `kill` | direct |
| `dm_pane` | `write`, `read`, `wait`, `status` | direct |
| `dm_box` | `post`, `list`, `wait`, `sub` | direct |
| `dm_turn` | `ask`, `await`, `answer` | model only |

`dm_turn` asks the operator, so the model calls it and a codemode script cannot.
The other three are direct, so a codemode script calls them too.
`skills/dm-fleet/SKILL.md` carries what a schema cannot. It says when to split,
when a worker helps, and how a `lane/<plan>/<worker>` key names a worker.

## Where the rest is

- [Panes](panes.md) explains what a split, focus, swap and move do by hand.
- [Message log](message-log.md) explains the topics behind `dm msg`.
- [Asks](asks.md) and [Forms](forms.md) explain the two stores an agent waits on.
- [Web](web.md) serves the same actions to a browser.
- [Durability](durability.md) explains what a restart keeps.
