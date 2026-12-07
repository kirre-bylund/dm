# Panes

A pane runs one program in one rectangle of the screen. Read this page to
split, focus, move, zoom and close one.

## Splitting panes

| key | action | what it does |
| --- | --- | --- |
| `\|` | `split-right` | split the focused pane to the right |
| `-` / `_` | `split-down` / `split-down-alt` | split it down |
| `<` | `split-left` | split it left |
| `^` | `split-up` | split it up |

The new pane takes the focus and the next id in its window. The source pane
keeps its id and its place. The split opens in the folder the source pane stands
in now.

`dm split w1p1 --dir right` sends the same action with an explicit target. Any
other direction reports `dir must be left, right, up or down`.

A split request takes `nofocus`, so the focus stays where it was:

```sh
dm exec '{"action":"split","target":"w1p1","dir":"right","nofocus":true}'
```

<div data-cast="docs/casts/split.cast"></div>

`ctrl+b` arms the prefix, and the help panel lists every key. `|` splits the
focused pane to the right, and the new pane takes the focus. `h` moves the focus
back left, and `-` splits that pane down. Each pane keeps its own shell.

## What a pane runs

A pane with no program named runs the shell in `SHELL`, as a login shell.

A split, a new window or a new workspace may name an argv instead. The pane runs
that program. It records the argv in the state file, so a server restart
respawns it.

```sh
dm exec '{"action":"split","target":"w1p1","dir":"right","argv":["htop"]}'
dm split w1p1 --dir down --argv htop
```

`--argv` repeats once per word. An empty element or a NUL byte in the array is an
error.

## Focusing a pane

| key | action | what it does |
| --- | --- | --- |
| `h` `j` `k` `l` | `focus-left` `focus-down` `focus-up` `focus-right` | focus the neighbour that way |
| arrows | `focus-left-arrow` `focus-down-arrow` `focus-up-arrow` `focus-right-arrow` | focus the neighbour that way |
| `n` / `p` | `next-pane` / `prev-pane` | next or previous pane, wrapping |

The direction keys pick the pane whose rectangle lies that way. A direction with
no pane reports `no pane left of w1p1` and leaves the focus where it is.

`n` and `p` walk the window's panes in tree order and wrap at the ends.

`dm focus w1p2`, `dm next-pane` and `dm prev-pane` send the same actions.

## Closing a pane

`x` runs `close-pane`. The pane's program ends, the pane leaves the tree and its
split collapses. The last pane of a window closes the window.

A shelved pane refuses a close with `pane "w1p1" is on the shelf: pop it before
closing it`. The last pane in the layout also refuses while a pane is shelved.
A pop back needs a window to land in.

## Swapping and moving

| key | action | what it does |
| --- | --- | --- |
| `o` | `swap-next` | swap the focused pane with its right neighbour |
| `O` | `swap-prev` | swap it with its left neighbour |

A swap keeps both rectangles and both ids, and the focus stays on your pane. A
swap with no neighbour reports the same error a focus move gives.

`swap-panes` takes a second pane id, or a direction instead:

```sh
dm exec '{"action":"swap-panes","target":"w1p1","other":"w1p2"}'
dm exec '{"action":"swap-panes","target":"w1p1","dir":"right"}'
```

`move-pane` moves a pane to the edge of another pane in the named direction. The
moved pane takes the focus. No key binds it.

```sh
dm exec '{"action":"move-pane","target":"w1p1","other":"w1p2","dir":"right"}'
```

## Zooming a pane

`z` runs `zoom-pane`, and the focused pane fills the window's pane area. The
sidebar, the tab bar and the status bar stay in place. The program inside
reflows to the new size. `z` again restores the splits.

| event | effect on the zoom |
| --- | --- |
| `z` on the zoomed pane | restore the splits |
| a focus change | zoom clears |
| a split, a close or a layout change | zoom clears |
| a window or workspace change | zoom clears |
| a divider drag | zoom clears |
| a server restart | zoom clears, because dm keeps it in memory only |

A window with one pane has nothing to zoom, so the action does nothing. A config
that binds `zoom-pane` to `none` makes `prefix z` toast `no binding`.

## Resizing a split

Drag the divider between two panes with the left button. Both sides of the drag
keep at least three content cells, and the server clamps a ratio past that floor.

A hovered divider shows `drag to resize` in the status bar. The divider belongs
to dm even when a program claims the mouse. The drag works over `vim` and
`htop`.

A split too narrow to hold two panes at the floor snaps to an even split.
Nothing drags while a pane is zoomed. `resize-split` sets the same ratio from a script,
where `0.5` is an even split:

```sh
dm exec '{"action":"resize-split","target":"w1p1","other":"w1p2","ratio":0.5}'
```

## Opening a link

Hold `ctrl` and click a URL in a pane, in the command float or in the message
box. dm opens it in the system default browser.

dm reads the address two ways. It matches a URL in the row text, and a cell
whose text holds no URL falls back to the OSC 8 hyperlink the cell carries. An
app that prints a markdown link shows the label and keeps the address in the
hyperlink, so the label opens even though no URL appears on the row.

Only `http` and `https` open. A `file` target or a handler scheme stays
closed.

A `ctrl`-held pointer underlines the URL it would open, so the cell it takes
is visible before the click. A click that opens a link stays in dm: the
program in the pane never sees the press.

## Synchronized input

`S` runs `synchronize-panes` and toggles the flag on the active window. Every key
aimed at a pane of that window reaches every live pane of it. So does every `dm
write-to`, in tree order. Other windows keep their own keys.

`prefix S` toggles the flag. A request may set it outright, and an absent `on`
toggles:

```sh
dm exec '{"action":"synchronize-panes","on":true}'
dm exec '{"action":"synchronize-panes","on":false}'
```

The status bar carries a mark while the window's input is synchronized.

## Where the rest is

- [Sessions](sessions.md) starts a session and explains the ids.
- [Windows](windows.md) splits a second window and moves between them.
- [Shelf](shelf.md) takes a pane off the grid and brings it back.
- [Layouts](layouts.md) reflows a window through the preset layouts.
- [Dashboard](dashboard.md) shows every pane in one table.
- [Keybindings](keybindings.md) moves a split onto another key.
- `dm man` lists the split, focus, swap and resize verbs with their flags.
