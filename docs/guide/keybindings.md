# Keybindings

A keymap turns a key into an action, and a keymap mode decides which table reads
the key. Read this page to change one key, to move a row in the prefix help box,
and to read the keymap view.

## Keymap blocks

`config.kdl` holds your bindings. dm patches the built-in table with it, so the
file carries only what changes.

```kdl
keymap "main" {
    "split-right" "S"
    "detach" "D"
}
```

| in the file | what dm does |
| --- | --- |
| a keymap block | patches that mode; each action it names takes the key after it |
| an action the block leaves out | keeps its built-in key |
| a mode no block names | keeps the built-in mode |
| `"none"` where a key goes | unbinds the action |

A binding line is the action name in quotes, the key in quotes, and then an
optional help tag. The [README](../../README.md) carries the prefix table with
every built-in key, and this page does not repeat it.

## The nine modes

| mode | what it remaps |
| --- | --- |
| `main` | the table the prefix key opens |
| `menu` | the right-click menu |
| `picker` | the session picker |
| `switcher` | the dashboard |
| `layout` | the layout palette |
| `scroll` | the scrollback view |
| `rename` | the rename prompt |
| `box` | the message log |
| `help` | the keymap view |

A block names one of these nine modes, and any other name fails the load with
`unknown keymap mode`. Two blocks for one mode add up.

## Naming a key

| form | reads as |
| --- | --- |
| one printable character | that key; `S` and `s` are two keys |
| `ctrl+` and one letter | the control byte for that letter |
| `prefix` | the prefix key itself, wherever the config put it |
| `esc`, `enter`, `tab`, `shift-tab`, `space`, `backspace` | the named key |
| `up`, `down`, `left`, `right`, `pgup`, `pgdn` | the arrow or page key |
| anything else | refused at load, as an unknown key name |

A bare key name is one key, never a word. `enter` arrives as CR or LF, and
`backspace` as DEL or BS. dm binds both byte forms to the one action, so a remap
catches either encoding.

The prefix key is the `prefix` node. A config that moves it to `ctrl+a` also
moves every `prefix` binding with it.

## Unbind a key

Write `none` where the key goes.

```kdl
keymap "main" {
    "zoom-pane" "none"
}
```

dm unbinds `zoom-pane`, and the prefix help box drops its row. Pressing `z` after
the prefix then raises the toast `no binding for "z"` and dismisses the box. The
key does not reach the pane.

The action keeps its built-in key in every other mode, unless that block names
`none` too. A config cannot bind a real key called `none`, because the parser
reads the word before it reads a key name.

## The help tag

A binding line in `main` may carry a help tag on the same line.

```kdl
keymap "main" {
    "zoom-pane" "z" help "Layout"
}
```

| section | colour the box paints it |
| --- | --- |
| `Layout` | cyan |
| `Pane` | green |
| `Window` | magenta |
| `Session` | yellow |
| `Utility` | blue |
| any other name | the `Utility` colour |

The tag moves a row the prefix help box already lists. It adds no row, so an
action the box never shows stays unseen whatever the tag says. An untagged row
keeps the section the built-in table gives it, and a tag reads on a `main`
binding only.

## What fails a load

A refused line stops the load and names its line. One refusal, `unknown action`,
names the action and the mode instead. dm keeps the keymap that was running and
raises the toast `config error, see: dm config`. `dm config` prints the whole
refusal.

| refusal | the error says |
| --- | --- |
| an action name no built-in action has | `unknown action` |
| the same action twice in one mode | `duplicate action` |
| a key another binding already holds | `is dead: the same bytes already fire action` |
| a `main` binding on the prefix bytes | the binding is dead unarmed; bind it in another mode, or change the prefix |
| a tag the parser does not read as `help` | `expected help` |
| a tag with an empty section | `empty help section` |
| a key outside the vocabulary | `unknown key name` |
| `command:<name>` with no such block | `names no command in this file` |
| `plugin:<name>` with no such block | `names no plugin in this file` |

`send-prefix` is the one action that may hold the prefix bytes in `main`.

## The keymap view

`prefix` then `?` opens the keymap view: every mode the config defines, in the
order above, with each action and the key that runs it. The header carries the
prefix key.

| key | what it does |
| --- | --- |
| `j` / `k` | scroll one row |
| `up` / `down` | scroll one row |
| `pgup` / `pgdn` | scroll one screen |
| `g` / `G` | jump to the first or last row |
| `/` | start a search |
| `n` / `N` | next or previous match |
| `enter` | keep the query and its matches |
| `esc` | close, or clear the query you are typing |
| `q` | close |
| `?` | close |

The scroll, match and close keys are the `help` mode, so a keymap block for
`help` remaps them. The search owns `enter`, and `esc` clears the query while you
type, so those two stay literal there. The search ignores case and marks every
match. The title reads `i/n` for the match you are on.

## Where the rest is

- [Config](config.md) holds the file, the `reload` key and every other node.
- [Themes](themes.md) covers the colours and the glyphs.
- [Palette](palette.md) runs an action by name when you have forgotten its key.
- The [README](../../README.md) carries the prefix table, the one copy on the
  site.
- `dm man` prints the built-in binding of every mode under KEYMAPS, and
  `dm llms` carries the same list in one pass.
