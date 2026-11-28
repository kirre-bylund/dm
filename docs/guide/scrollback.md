# Scrollback

Every pane keeps the rows above its screen, and scrollback is how you read them
back without leaving the session.

## Open the buffer

Press `ctrl+b`, then `[`, to open the focused pane's scrollback. A wheel turn
over a pane opens the same view, and every turn scrolls three rows. A program
that claims the mouse keeps the wheel, and it scrolls that program's own
screen.

The status bar names the view. `SCROLL w1p1 +12/300` reads the pane, the rows
you have gone back, and the oldest row the buffer holds. An accepted query adds
`SEARCH line 03 1/1` beside it.

## Scroll keys

| key | what it does |
| --- | --- |
| `k`, `up` | move one row older |
| `j`, `down` | move one row newer |
| `pgup` | move one screen older |
| `pgdn` | move one screen newer |
| `g` | put the oldest row at the top |
| `/` | open the query row |
| `n` | move to the next older match |
| `N` | move to the next newer match |
| `esc` | clear the search, then leave |
| `q`, `G`, `[` | leave |

A key outside the table leaves scrollback too, and returns the pane to its live
screen. Climbing past the newest row leaves for the same reason: the live screen
is the newest row.

## The frozen view

dm keeps no history for a pane until you ask. The first ask sends one replay of
that pane's output to the client. The client builds a tall terminal from the
replay, and draws a window of it at your offset.

The tall terminal holds `history-lines` rows plus the pane's own height. The
window is a row count and the buffer is a byte budget, so a wide pane holds
fewer rows than `history-lines` and a narrow one holds more.

The view is a snapshot. New output keeps landing on the live screen behind it,
and the rows you are reading never move. A selection in the snapshot holds until
the pane leaves scrollback.

The replay is exact for streamed output. It is approximate for a full-screen
program that redraws in place.

## No history to show

A program on the alternate screen owns its own screen, and dm keeps no copy of
it. Press `[` or turn the wheel over such a pane, and dm raises
`program owns the screen: scroll in it`. Use the program's own scrolling keys.

A pane with nothing above its live screen raises `no scrollback yet` and returns
to the live screen.

## Search the buffer

`/` opens the query row above the status bar. The row takes every key, so no
byte reaches the pane while it is open.

| key | what it does |
| --- | --- |
| a printable byte | appends the character |
| `backspace` | deletes one character |
| `ctrl+u` | clears the line |
| `ctrl+w` | deletes the word before the cursor |
| `enter` | accepts the query |
| `esc` | cancels the row and keeps scrollback open |

A match is a literal substring and ignores case. There is no regex. The search
reads the tall terminal, so the live screen is part of it.

On `enter` the view jumps to the nearest match at or above the top of the screen,
and that row lands at the top. `n` walks to the next older match and `N` to the
next newer one, and both wrap.

A query with no match raises `no match: <query>` and leaves the offset alone.
It drops the accepted query too, so `n` and `N` do nothing until you search
again.

With an accepted query the first `esc` clears the search and keeps scrollback
open. The next `esc` leaves.

## The scrollback window

`history-lines` sets how many rows above the screen a pane keeps and searches.
The node takes an integer from 100 to 32768, and its default is 10000.

```kdl
history-lines 20000
```

The row count is a window on a byte budget. A line is budgeted about 256 bytes,
and the buffer caps at 8 MiB.

Press `ctrl+b`, then `ctrl+r`, to reload. A reload with a new value hands every
pane the new budget and drops the cached replay, so the next `[` reads the new
window.

## A recorded scroll

<div data-cast="docs/casts/scroll.cast" data-poster="npt:0:09"></div>

`ctrl+b [` opens scrollback and the bar names the offset. `k` walks up a row,
`/` opens the query row, and `enter` lands the match at the top of the screen.
`n` returns to it, `g` jumps to the oldest row, and two `esc` presses clear the
search and then leave.

## Where the rest is

- [Copy](copy.md) takes the rows out to your terminal's clipboard.
- [Config](config.md) holds every config node, `history-lines` included.
- `dm read w1p1 --scrollback 200` prints the same rows for a script.
- `dm man` prints the scroll keymap and the history action.
