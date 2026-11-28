# Palette

`prefix K` opens one filter over every action the prefix key can run. Read this
page to run an action by name instead of by key.

<div data-cast="docs/casts/palette.cast" data-poster="npt:0:07"></div>

`ctrl+b K` opens the palette over the panes. Typing `layout` narrows the list to
the layout actions. `?` explains the selected one, and `enter` runs it: the
layout palette opens over the panes. `j` then moves the selection in that panel.

## What opens it

| key | what it does |
| --- | --- |
| `prefix K` | open the palette |
| `esc` | close the help panel, else the palette, and run nothing |
| `enter` | run the selected action |

`prefix K` runs the `command-palette` action in the `main` keymap, so `config.kdl`
can move the key.

## The rows

The palette lists every action the `main` keymap binds, in that keymap's order.
An action bound to two keys is one row.

A `command:<name>` or a `plugin:<name>` that `config.kdl` binds is an action like
any other. The list carries it and `enter` runs it.

A row carries the action's name alone, such as `zoom-pane` or `shelve-pane`.

## Typing narrows it

The query is a live filter. The list narrows on every key and nothing waits for
`enter`. The query matches the action name and its description, ignores case, and
puts the best match first.

| what you type | what ranks first |
| --- | --- |
| `zoom` | `zoom-pane` |
| `shelve` | `shelve-pane` |
| `layout` | `layout-picker` |

A match on the name beats a match of the same quality on the description. Two
rows that score the same keep the order they opened in.

A query that keeps no action prints `no match`, and `enter` closes the palette
with nothing run. A mouse event and a paste go nowhere while the palette is up.

## The palette keys

| key | what it does |
| --- | --- |
| printable characters | add to the query, `j`, `k` and the digits included |
| `up` / `down` | move the selection, wrapping at the ends |
| `ctrl+p` / `ctrl+n` | the same move |
| `backspace` | delete the last character |
| `ctrl+w` | delete the last word |
| `?` | explain the selected action |
| `enter` | run the selected action |
| `esc` | close the help panel, else the palette, and run nothing |

A bare letter is query text here, so use the arrows or `ctrl+p` and `ctrl+n` to
walk the list. The prefix does nothing either, so a second `prefix K` starts a
query with `K`.

## The help panel

`?` opens a small panel over the palette with the selected action's key, its name
and its description. The palette stays up under it. A configured `command:` or
`plugin:` row carries no description, so its panel carries the key and the name.

The next key closes the panel. A printable key also lands in the query, so a
typed word keeps its work. With no row under the selection, `?` does nothing.

## Running an action

`enter` runs the action under the selection. The palette closes first, so an
action that opens another panel never stacks on top of it.

An action that normally needs the prefix runs with no prefix press.
`layout-picker` opens the layout palette from the palette alone, and
`shelve-pane` shelves the focused pane.

## How many rows fit

`palette-rows` caps the visible rows. The palette keeps its height while the
query narrows, so the list does not jump about under a typed word.

| what sets the count | what it does |
| --- | --- |
| `palette-rows` | the most rows the list shows before it scrolls; ten by default, an integer of at least 1 |
| the screen height | the palette keeps two border rows and a query row, so a short screen holds fewer than the cap |
| the screen width | the palette opens 65 columns wide, or two fewer than the screen |

A screen narrower than 42 columns, or shorter than five rows, opens nothing. The
selection moves the window down the list, and the window holds its place while
the selection stays inside it.

## What you see

| part | what it shows |
| --- | --- |
| the title row | the word `palette` |
| the query row | `>` and your query, with the cursor where the next character lands |
| the right of the query row | `? help` |
| a row | one action's name, with `>` on the selected row |
| `no match` | the query kept no action |

## Where the rest is

- [Layouts](layouts.md) covers the layout palette it can open.
- [Dashboard](dashboard.md) filters panes instead of actions.
- [Keybindings](keybindings.md) covers the `main` keymap and the action names.
- [Config](config.md) takes `palette-rows` and the two `command` and `plugin`
  nodes.
- `prefix ?` opens the keymap view, which lists every action and its key, mode by
  mode.
- `dm man` prints every action beside its key.
