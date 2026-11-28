# Demos

One recorded session per surface. A player opens on a still frame, so press play
once. Every key the recording sends lands in the bottom right of the terminal as
a chip, so the demo names the key and shows what it does. `k` turns that overlay
off and on.

`scripts/casts/record.sh` records every cast against a scratch state and config.
Each feature page in the guide plays the recording it explains. The table names
every recording, what it shows and the page that plays it.

| cast | what it shows | page |
| --- | --- | --- |
| `docs/casts/split.cast` | the prefix box, a split right, focus left and a split down | [Panes](guide/panes.md) |
| `docs/casts/project.cast` | the project prompt, the sidebar regroup and `dm ls` | [Sidebar](guide/sidebar.md) |
| `docs/casts/windows.cast` | a second window, tab select, a split and the preset layouts | [Windows](guide/windows.md) |
| `docs/casts/panes.cast` | zoom, a shelve, the shelf over the panes and a pop back | [Shelf](guide/shelf.md) |
| `docs/casts/scroll.cast` | scrollback, the offset bar, a search and a yank | [Scrollback](guide/scrollback.md) |
| `docs/casts/dash.cast` | the dashboard, a filter, two sort orders and a jump | [Dashboard](guide/dashboard.md) |
| `docs/casts/palette.cast` | the command palette, its help line and the layout picker | [Palette](guide/palette.md) |
| `docs/casts/form.cast` | a form panel, its fields, the colour square and its answer | [Forms](guide/forms.md) |

## Splitting panes

<div data-cast="docs/casts/split.cast"></div>

`ctrl+b` arms the prefix, and the box lists every key. `|` splits right, `h`
moves focus left, and `-` splits the left pane down. Every pane keeps its own
shell.

## The sidebar

<div data-cast="docs/casts/project.cast" data-poster="npt:0:09"></div>

`ctrl+b P` opens the project prompt on the active workspace, and the sidebar
regroups that workspace under its project. `dm ls` prints the same project, so
the name lives in the session and not on the screen.

## Windows and layouts

<div data-cast="docs/casts/windows.cast" data-poster="npt:0:13"></div>

`ctrl+b c` opens a second window and the tab bar gains it. A digit selects a
window, and `ctrl+b u` reflows that window's three panes through the preset
layouts.

## Moving panes

<div data-cast="docs/casts/panes.cast" data-poster="npt:0:11"></div>

`ctrl+b z` zooms the focused pane, and the same key zooms it back. `ctrl+b f`
shelves it, `ctrl+b F` opens the shelf over the panes, and `ctrl+b G` pops the
pane back into the layout.

## Scrollback and copy

<div data-cast="docs/casts/scroll.cast" data-poster="npt:0:09"></div>

`ctrl+b [` opens the pane's scrollback, and `k`, `g` and `/` move through it
while the bar names the offset. `ctrl+b y` copies the pane's output since the
last enter, and the bar toasts the character count.

## The dashboard

<div data-cast="docs/casts/dash.cast" data-poster="npt:0:05"></div>

`ctrl+b a` opens the dashboard: every pane in the session, one row each, with
the project, the agent, the tree state and how long ago it last moved. `/`
filters, `s` reorders, and a digit jumps to that pane.

## The command palette

<div data-cast="docs/casts/palette.cast" data-poster="npt:0:07"></div>

`ctrl+b K` opens the command palette, and typing narrows every action to the few
that match. `?` explains the selected action, and `enter` runs it: the layout
palette opens over the panes.

## The form panel

<div data-cast="docs/casts/form.cast" data-poster="npt:0:08"></div>

`dm form open --pane w1p1 --spec - < form.json` asks the client for a form, and
the client paints it with its own components: the caller sends JSON and never
draws. `tab` walks the fields, `enter` submits, and `esc` cancels with no values.
The square under **Accent** is a colour field: `h`/`l` move its hue by a cell and
`j`/`k` its lightness, and a click lands on the exact cell under the pointer.

When the floating pane closes the shell has the keys back, and `dm form await`
prints the answer. [Forms](guide/forms.md) is the contract: the open body, what
each of the eight kinds answers with, the JSON every verb prints and the refusal
codes. `examples/form/kitchen-sink.json` carries a field of every kind.
