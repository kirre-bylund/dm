# Windows

A window is one split tree inside a workspace. Read this page to add one, name
it, and move between them.

## A new window

`c` runs `new-window` and adds a window to the active workspace. The new window
takes the focus, and its pane opens in the folder the focused pane stands in
now. A `cd` in a pane moves that folder, so the next window opens where you are.

A new window stores its starting folder as its name. `dm new-window` sends the
same action, `--argv` runs a program in its pane, and `dm exec` names it:

```sh
dm new-window
dm exec '{"action":"new-window","name":"tests"}'
```

## The tab bar

One row sits above the pane area, to the right of the sidebar, and it is always
visible. The row holds one tab per window in the active workspace, in window
order, with the active tab highlighted.

A click on a tab selects that window. A double-click opens the window's rename
prompt. The server reserves the tab bar row when it computes pane rectangles,
so pane frames start below it.

Tabs run left to right and stop at the bar's right edge. A tab that does not fit
is dropped.

<div data-cast="docs/casts/windows.cast"></div>

`ctrl+b c` opens a second window, and the tab bar gains it. `1` and `2` select
a window, and `|` and `-` split the active one. `u` reflows its panes through
the preset layouts.

## The label

The tab, the sidebar window row and the status bar window chip read one
template, `window-label` in `config.kdl`. The data is a struct with five fields.

| field | what it holds |
| --- | --- |
| `.ID` | the window id, `w1` |
| `.Name` | the name `rename-window` edits |
| `.Named` | true when you set that name yourself |
| `.Cwd` | the source pane's working directory |
| `.Root` | the source pane's repository root, empty outside git |

The `base` function prints the last path element, so `{{base .Root}}` is the
repository folder. The built-in template shows the name of a named window. An
unnamed window shows its id plus the repository folder:

```kdl
window-label "{{if .Named}}{{.Name}}{{else}}{{.ID}}{{with base .Root}} {{.}}{{end}}{{end}}"
```

An unnamed window in `.../dm` reads `w1 dm`. A window you renamed to `api` reads
`api`. The source pane is the focused pane when it carries a branch. Otherwise it is
the first pane that carries one.

A template that does not parse, or names an unknown field, is an error, and
`dm config` reports it.

## Tab widths

`tab-min-width` and `tab-max-width` hold the bounds in cells. A tab is its label
plus one padding cell on each side.

| node | default | what it does |
| --- | --- | --- |
| `tab-min-width` | `8` | set the smallest tab; below 3 is an error |
| `tab-max-width` | `20` | set the widest tab; below the minimum is an error |

A label wider than the maximum is cut with `…`.

## Rename prompt

`r` runs `rename-workspace` and opens the prompt on the active workspace. A
double-click on a tab, or on a window row in the sidebar, opens the same prompt
for that window.

The prompt is a floating pane over the pane area. It carries one input row, and
its title names the kind and the id. The titles read `rename workspace s1` and
`rename window w2`. The draft starts as the current name, so typing appends to
it.

| key | what it does |
| --- | --- |
| `enter` | commit the name |
| `esc`, or an arrow key | cancel, and keep the old name |
| `backspace` | delete one character |
| `ctrl+w` | delete the word before the cursor |
| `ctrl+u` | clear the line |
| `paste` | insert the block at the cursor, on one line |

A pasted block joins the draft at the cursor. Its line breaks and tabs become
single spaces and any other control character goes, because a label is one
line of text. The prompt stays open.

An empty answer cancels the prompt, because a workspace label is never blank.
`dm rename-workspace s1 build` renames from a script, and `dm exec` sends
`rename-window` with a target and a name.

## The project prompt

`P` runs `set-project` and opens the prompt on the active workspace. The draft
starts as the current project, and `enter` commits it.

<div data-cast="docs/casts/project.cast" data-poster="npt:0:09"></div>

`ctrl+b P` opens the project prompt on the active workspace. Type the name, press
enter, and the sidebar regroups that workspace under a project block. `dm ls`
then prints the same project, so the name lives in the session and not on the
screen.

An empty answer clears the tag. `dm set-project s1 go-backend` sets one from a
script, and `dm set-project s1` clears it.

Every workspace with the same project name sits in one block. The project name
takes one of six group colours. A new workspace joins the active workspace's
project.

## Switching windows

| key | action | what it does |
| --- | --- | --- |
| `w` / `W` | `next-window` / `prev-window` | next or previous window, wrapping |
| `0`-`9` | `window-1` to `window-10` | select a window; `0` is window 10 |
| `)` | `next-workspace` | next workspace, wrapping |
| `t` | `new-workspace` | add a workspace with one window |

`dm exec` selects a window by index, and the index counts from zero:

```sh
dm exec '{"action":"select-window","index":2}'
```

An index past the last window reports the index it was given, as in `window 9
does not exist`. `prev-workspace` exists as an action and has no key bound by
default.

## What ends a session

`X` runs `close-window`. A workspace whose last window goes leaves with it.

dm refuses to close the last window of the last workspace. It answers `cannot
close the last window`, so `X` never ends a session.

A session ends when its last pane goes. The last pane of a window closes the
window, and with no window left the session ends. The server removes the
session's state directory, and every attached client returns to its shell.

`dm kill` stops the server, and the panes keep running. `dm reset -s work
--force` discards the session and its panes for a full restart.

## Where the rest is

- [Sessions](sessions.md) starts a session and explains what a detach keeps.
- [Panes](panes.md) splits, focuses and zooms the panes in a window.
- [Sidebar](sidebar.md) reads the tree and the project groups.
- [Layouts](layouts.md) cycles a window through the preset layouts.
- [Durability](durability.md) lists what survives a restart.
- `dm man` prints the window, workspace and project verbs with their flags.
