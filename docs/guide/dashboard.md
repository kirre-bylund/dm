# Dashboard

`prefix a` opens a table of every pane in the session. Read this page to pick a
pane by what the table says, instead of by where it sits.

<div data-cast="docs/casts/dash.cast" data-poster="npt:0:05"></div>

`ctrl+b a` opens the table over the panes. `p` puts the preview strip away, `/`
takes the query `lint`, and two presses of `esc` clear that query and leave the
filter. `s` reorders the table and `2` jumps to the second row.

## Opening and closing

The table opens as a palette centred over the live panes, so the session stays
visible under it. `dashboard-layout "full"` draws it over the whole screen
instead, and the pointer does nothing while the table is up.

| key | what it does |
| --- | --- |
| `prefix a` | open the table |
| `prefix` | close it without picking a pane |
| `esc` / `ctrl+c` | the same close |

## The columns

One row per pane, and the header names the columns in this order.

| column | what it shows |
| --- | --- |
| `#` | the jump digit, `1` to `9`; a row past the ninth carries none |
| `proj` | the workspace project, and `-` when the workspace has none |
| `agent` | the pane's name, else the app, else the pane id |
| `git` | the lines the tree gains and loses, `clean` with none, `-` outside a repository |
| `status` | the state glyph and its word |
| `time` | how long ago the state changed: seconds under a minute, then minutes, hours and days |
| `title` | the title the program set, as an OSC window title |

A pane that never reported a state reads as a shell. A pane the snapshot marks
as an agent reads as `unknown` until it reports a state. A pane with an open
question leads its `agent` column with `?`, so the question never hides the
name.

Shelved panes sit after every live pane, under a `shelf` row that spans the
table. That row carries no digit, so the next pane keeps its own number.

## Three orderings

`s` cycles the ordering, and the footer names the one on screen beside the strip
share.

| ordering | what comes first |
| --- | --- |
| `recent` | the newest agent status change |
| `project` | the project name, alphabetically, with panes outside a project last |
| `status` | `blocked`, `error`, `working`, `done`, `idle`, `unknown`, then a shell |

The client saves the mode under `dashboardSort` in `prefs.json`, so the next
run opens in the one you left. A session with no saved mode opens in `recent`.

Shelved panes stay after the live ones in every ordering, and a project group
runs in pane id order.

## The filter row

`/` starts a query. The query row takes every printable key while it is live. A
query holds `d`, `s`, `i` and the digits without an action firing mid word.

The query matches a pane name, app, title, branch, worktree, folder, project and
id. Rows narrow as you type, and the selection lands on the best match.

| key | what it does in the query |
| --- | --- |
| `backspace` | delete the last character |
| `ctrl+w` | delete the last word |
| `ctrl+l` | clear the query and stay in the filter |

In the filter, `esc` unwinds in three steps.

| press | what `esc` does |
| --- | --- |
| the first | clear the query |
| the next | leave the filter, so the letters are keys again |
| the next | close the table |

A query that keeps no row leaves the body blank. Leaving the filter drops the
query with it, so the table shows every pane again.

## Moving the selection

| key | what it does |
| --- | --- |
| `j` / `k` | move the selection down / up |
| `down` / `up`, `ctrl+n` / `ctrl+p` | the same move |
| `1` to `9` | select that row and go to its pane |
| `enter` | go to the selected pane |
| `i` | copy the selected pane's id and leave the table up |

A digit picks and goes in one press. `i` copies the id and stays, so you can
paste it elsewhere.

The selection stops at either end, and a query edit reselects the best match.

## The preview strip

The strip shows the selected pane's live screen.

| key | what it does |
| --- | --- |
| `ctrl+u` | scroll the strip toward older rows |
| `ctrl+d` | scroll it back toward the newest row |
| `+` / `-` | widen or narrow the strip |
| `p` | put the strip away, and bring it back |

Three nodes place the strip and set how big it opens.

| node | value | default | what it does |
| --- | --- | --- | --- |
| `dashboard-peek` | `"right"` or `"down"` | `"down"` | put the strip beside the table, or under it |
| `dashboard-preview` | an integer from 0 to 100 | `40` | the share of the body the strip opens at, in percent |
| `dashboard-layout` | `"full"` or `"float"` | `"float"` | draw the table over the whole screen, or as a palette |

Zero opens on the table alone, and `p` brings the strip back. The strip holds
between 20 and 85 percent of the body. A floating pane under 10 rows or 60
columns drops the strip whatever the toggle says, so the rows fit.

## The diff command

`d` runs the diff command, `hunk diff` by default, in a floating pane in the
selected pane's folder. The command goes through `sh -c`, so `diff-command` may
hold a pipe.

The floating pane takes every key while the command runs. One press of the prefix
kills the pane and the command under it, so the program never sees that byte.

When the command exits, the last screen stays and the next key closes the pane.

`D` runs the same command in a split off the selected pane instead. The new pane
lands on the right and takes the focus. While a diff pane is up, `D` is its split
chord.

## Outside the table

`dm dash` prints one line per pane without the TUI: the id, a `>` on the focused
pane, then the pane's label. `dm peek <id>` prints one pane's screen, and
`--lines N` keeps the last N lines.

## After a detach

The table belongs to the client, so a detach closes it without picking a pane.
The next attach paints the panes, with no table over them.

## Where the rest is

- [Panes](panes.md) covers splitting, focus and zoom.
- [Shelf](shelf.md) covers the panes at the end of the table.
- [Windows](windows.md) covers the windows the rows live in.
- [Palette](palette.md) filters actions instead of panes.
- [Config](config.md) takes the three nodes above.
- [Keybindings](keybindings.md) carries the `switcher` mode.
- `dm man` prints `dm dash` and `dm peek` beside their flags.
