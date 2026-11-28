# Layouts

A layout is a saved session shape. This page is how you capture one, read the
files back and start a session from one.

## The layout file

A layout file lives at `$XDG_CONFIG_HOME/dm/layouts/<name>.json`, or at
`$HOME/.config/dm/layouts/<name>.json` when `XDG_CONFIG_HOME` is unset. The name
takes letters, digits, `_` and `-`, the same rule as a session name.

| key | what it holds |
| --- | --- |
| `version` | the document version, always `1`. dm refuses any other value |
| `name` | the layout's name |
| `workspaces` | each workspace's name, project, the active window index and its windows |
| `windows` | each window's label, its focused pane and its split tree |
| `root` | a split with `dir`, `sizes` and `kids`, or a pane leaf |
| `panes` | one entry per pane id, with its launch `cwd` and `argv` |

Pane ids inside a file are local to it, so the same file can seed any session.

The file carries a shape and nothing else. The message log, the secrets, the
agent state and the sidebar width never travel. Only the launch argv is durable,
so a pane that began as a shell and now runs pi reopens as a shell.

## The verbs

| verb | what it does |
| --- | --- |
| `dm layout save <name> [-s name] [--force]` | capture a session's shape under `name`, and print the path |
| `dm layout ls` | one row per file, with its workspace, window and pane counts and its modified time |
| `dm layout show <name>` | print the file unchanged |
| `dm layout rm <name>` | delete the file |

`save` reads the session's live server when one answers, and its state file when
one does not, so a stopped session saves without starting. `save` refuses an
existing file unless you pass `--force`. It also refuses a shape that a later
`-L` would refuse.

`ls` prints `no layouts` when the directory is empty. A file dm cannot parse
keeps its row and prints the error where the counts would be, so one hand edit
does not hide the others.

## Start from a layout

`dm -L work` loads the file, seeds an empty session and attaches. The session
name defaults to the layout name, so the same command twice reattaches instead
of stacking sessions. `dm new -L work` seeds the session without attaching.

An existing session wins. A layout never rearranges a live session, and `-L`
adds nothing to one that has state.

`--force` resets the session first and then replays the file over it:

```sh
dm -L work -s other --force
```

`--force` without `-L` is refused. `dm reset --force` owns that job.

A malformed file fails at the CLI, naming the file and the field. dm reads and
validates the file before any server starts.

## The presets

| preset | the shape it makes |
| --- | --- |
| `even-horizontal` | every pane side by side, equal widths |
| `even-vertical` | every pane stacked, equal heights |
| `main-horizontal` | the first pane takes the top half, the rest stack below |
| `main-vertical` | the first pane takes the left half, the rest stack on the right |
| `tiled` | a balanced grid, as close to square as the area allows |

`ctrl+b u` runs `next-layout`, which applies the next preset in that table's
order. Behind the key, `next-layout` sends `select-layout` with `next`.

`select-layout` takes a preset name or `next`. The server stores the name on the
window, so the next `next` walks on from it.

A split, a close, a swap, a move or a shelf action clears the stored name. `next`
then starts over from `even-horizontal`.

`select-layout` refuses a window with fewer than two panes. There is nothing to
arrange.

## The layout palette

`ctrl+b L` opens the layout palette, a panel centred over the live panes. The
panes stay live under it.

The panel lists six rows. The five presets come in the cycle order above, and
the last row is the window's own tree, named `(custom)`.

| key | what it does |
| --- | --- |
| `j`, `down` | move the selection down, and wrap |
| `k`, `up` | move the selection up, and wrap |
| `enter` | pick the selected row |
| `q`, `esc` | close the palette and pick nothing |
| the prefix key | close the palette and pick nothing |

The row matching the window's stored layout name carries a `now` mark. A window
with no stored name marks the custom row. The panel previews the row the
selection sits on. The focused pane's border in the preview carries the group
colour.

A click picks the row under the pointer. A press outside the panel closes it. An
unbound key closes the palette too, and runs nothing.

Picking a preset sends `select-layout` with its name, and the window reflows.
The custom row closes with nothing sent.

On a window with one pane, every preset row dims and the title reads
`layout · one pane: every layout is this`. Every preset is that one pane, so
picking one does nothing.

On a screen too small for the preview area the panel drops it. The
title then reads `layout · no room for the preview`, and the six rows stay.

The keys live in the `layout` keymap mode, so `config.kdl` patches them.

## A recorded palette

<div data-cast="docs/casts/layout.cast"></div>

`ctrl+b L` opens the palette over three panes, and `k` walks up the preset rows
while the panel previews each one. `enter` picks `even-horizontal`, and
`ctrl+b u` then cycles the presets forward twice.

## Where the rest is

- [Windows](windows.md) holds the windows and workspace a layout records.
- [Panes](panes.md) covers the splits and moves that clear a stored preset.
- [Keybindings](keybindings.md) remaps the `layout` mode and the main keys.
- `dm exec '{"action":"select-layout","layout":"tiled"}'` sets a preset from a
  script.
- `dm man` prints the layout verbs, the preset names and the palette keys.
