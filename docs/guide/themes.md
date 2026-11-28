# Themes

A theme sets the colours dm paints and the glyphs it draws. Read this page to
pick a theme, to write one, and to find what fails a load.

## Select a theme

A top-level node in `config.kdl` names the file:

```kdl
theme "night"
```

| what | where |
| --- | --- |
| the node | `theme`, at most one, and its name matches `[A-Za-z0-9_-]+` |
| the file | `themes/<name>.kdl` beside `config.kdl` |
| the built-in theme | what dm paints when no node names a file |

dm reads the file from `$XDG_CONFIG_HOME/dm/themes/night.kdl`, or from
`$HOME/.config/dm/themes/night.kdl` when `XDG_CONFIG_HOME` is unset. dm never
writes a theme file, and it never creates the `themes/` folder.

`ctrl+r` re-reads the theme beside the config, so an edit lands without a detach.

## The four blocks

Every block and every key is optional. The file reads over the built-in theme, so
it carries only what it changes.

| block | what it sets |
| --- | --- |
| `palette` | the sidebar and status bar colours |
| `accents` | the six group colours |
| `glyphs` | the marks the chrome draws |
| `states` | a glyph and a colour for each pane state |

A minimal theme that reads on its own:

```kdl
palette {
    "rail-bg" "#101014"
}

glyphs {
    "grip" "+"
}

states {
    "working" {
        "glyph"  "◐"
        "colour" "#ffcc66"
    }
}
```

## The palette block

| key | what it colours |
| --- | --- |
| `rail-bg` | the sidebar ground |
| `rail-focus-bg`, `rail-hover-bg` | the focused sidebar row, and the row under the pointer |
| `rail-text` | the sidebar's primary text |
| `rail-dim` | dim text and secondary rows |
| `rail-header` | a workspace header |
| `rail-window` | a window row |
| `rail-diff-add` | an added-line count |
| `rail-diff-del` | a deleted-line count |
| `rail-working` | working state text |
| `bar-accent` | the status bar highlight |

A colour is `#rrggbb`, and nothing else parses.

## The accents block

| key | what it colours |
| --- | --- |
| `accent-1` to `accent-6` | the six group colours, in the order dm assigns them |

A key outside the six, `accent-7` included, is an unknown key.

## The glyphs block

| key | what it draws |
| --- | --- |
| `grip` | the drag handle on a pane divider |
| `divider-row` | the line a top and bottom split draws |
| `divider-col` | the line a side by side split draws |
| `border-top-left`, `border-top-right` | the top corners of a pane border |
| `border-bottom-left`, `border-bottom-right` | the bottom corners |
| `border-horizontal`, `border-vertical` | the border runs |
| `border-tee-left`, `border-tee-right` | the tees where a border meets a divider |
| `fold-open`, `fold-closed` | the open and closed marks for a sidebar group |
| `active-mark`, `workspace-bar` | the mark beside the active window, and the bar beside the active workspace |
| `dirty` | the dot on a worktree with uncommitted changes |
| `git-mark` | the mark that closes a window row inside a repository |
| `shadow` | the drop shadow beside and under a floating pane |

## The states block

| state | what it marks |
| --- | --- |
| `working` | a pane that is working |
| `idle` | an agent with nothing running |
| `blocked` | a pane that waits on someone else |
| `done` | a pane whose work finished well |
| `error` | a pane whose work finished badly |
| `unknown` | a pane whose state has not arrived |
| `shell` | a pane that reports no state, in the focus chip |

Each state takes two optional keys: `glyph`, the one cell it draws, and
`colour`, the colour of that glyph and its text.

## Glyph rules

A glyph is exactly one rune, and exactly one cell wide. dm refuses a wider one
because it would shift the row it lands on.

An explicit glyph beats the Nerd Font form. A theme's `grip` paints even with
Nerd Fonts on, and a state glyph replaces both the Unicode and the Nerd form.
`fold-open`, `fold-closed` and `git-mark` do the same.

The `glyphs` node picks the vocabulary: `"auto"` detects a Nerd Font, `"ascii"`
substitutes a plain form for each shipped glyph, and `"unicode"` and `"nerd"`
keep what the theme names. dm substitutes only the glyphs it ships, so an ASCII
run draws your own glyph as you wrote it.

Role icons, the agent bar, and the robot and terminal marks stay compiled in. A
theme cannot reach them.

## What fails a load

| refusal | the error names |
| --- | --- |
| a block outside the four | the block |
| a block given twice | the block |
| a key outside the block's table | the key |
| a key given twice in one block | the key |
| a state outside the seven | the state |
| a colour that is not `#rrggbb` | the colour |
| a glyph that is not one rune of one cell | the glyph |

Every refusal names its line. dm raises the toast `config error, see: dm config`,
and `dm config` prints the whole line. A failure on a first attach leaves the
built-in theme on screen, and the keymap loads. A failure on `ctrl+r` leaves the
running theme in place.

## The contrast rule

The built-in theme reaches WCAG AA on every ground it paints, and a test guards
it. dm checks nothing in your theme. Its contrast is yours to keep.

## Where the rest is

- [Config](config.md) holds the `theme` node and the reload key.
- [Sidebar](sidebar.md) covers the surface most of the palette colours paint.
- [Status](status.md) covers the states behind the seven marks.
- [Keybindings](keybindings.md) covers the keys that move between the panes.
- `dm man` prints every theme key with its built-in value, under THEME, and
  `dm html` renders the same list as a page.
