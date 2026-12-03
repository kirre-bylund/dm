# Copy

A copy takes a pane's text out of dm and into your clipboard. This page is how
you make one land.

## When a copy fails

dm turns mouse reporting on at attach, so every drag on a pane reaches dm and
never the terminal. That one fact explains most failed copies.

| what you see | what to do |
| --- | --- |
| a drag selects nothing in dm | hold Shift, or Option on iTerm2, to use the terminal's own selection |
| dm copies and the paste is empty, in iTerm2 | turn on Preferences → General → Selection → Applications in terminal may access clipboard |
| the toast reads `no clipboard carrier; install pbcopy, wl-copy or xclip` | install one of those three on the host |
| a wheel during a drag raises `program owns the screen: scroll in it` | the pane sits on the alternate screen, which keeps no history |

dm raises the toast only when the text landed. When the terminal does not
answer dm's OSC 52 read probe, dm pipes the copy to `pbcopy`, `wl-copy` or
`xclip` instead.

## Drag to copy

A left press on pane content starts a selection. The drag highlights the
row-major range, and the release copies it and raises `copied N chars`.

The range stops at the pane the drag started in. A press and release in the same
cell stays a click, and an app that claims the mouse gets that click.

A wheel turn during the drag scrolls that pane's scrollback three rows a notch,
so one drag reaches history. A pane on the alternate screen keeps no history,
and dm says so.

The copy is the rows the pane drew, not a logical line. A wrapped line arrives
in pieces, one per row. A two-column cell arrives once. Trailing spaces are
dropped.

A geometry change drops the selection. So does output that scrolls the live
screen. A selection in frozen scrollback holds until the pane leaves scrollback.

## The prefix keys

| key | what it copies |
| --- | --- |
| `ctrl+b i` | the focused pane's id, with the toast `copied w1p1` |
| `ctrl+b y` | what the focused pane produced since the last Enter you sent it |
| `ctrl+b Y` | the visible screen of the focused pane |

`dm yank <pane>` prints the same rows as `ctrl+b y`, for a script.

dm records the output position when it forwards an Enter, so a remote shell
needs no setup. A pane that has never been sent an Enter has no anchor, so `y`
falls back to the visible screen and the toast reads
`no Enter yet; copied N chars from screen`.

## The shell marks

A shell that emits OSC 133 prompt marks gives `y` both edges exactly. The edges
are the command start mark and the command end mark.

Without them the copy starts after the echoed command line. It ends at the last
row with content, so the trailing prompt comes along.

For zsh, add this line to `~/.zshrc`, above the line that loads your prompt
theme. The theme registers its own `precmd` hook, and the last one wins.

```sh
precmd() { print -Pn '\e]133;D\e\\\e]133;A\e\\' }; preexec() { print -Pn '\e]133;C\e\\' }
```

The marks are ordinary output, so they travel over ssh and a nested multiplexer
like any other byte. A shell on a remote host needs the same line in its own
start file. A pane that runs a program instead of a shell has no prompt and no
marks.

## The clipboard

A copy writes OSC 52. dm probes the terminal once per attach with an OSC 52
read. A terminal silent for 300 ms gets the copy piped to `pbcopy`, `wl-copy` or
`xclip` instead, the first one the host has.

dm enables bracketed paste at attach. A paste into a pane inserts newlines
literally, and no byte inside it is read as a dm key.

A one-line prompt folds the block onto its own line instead. The rename prompt
and the scrollback query row take the paste as text at the cursor, and the
prompt stays up.

A copy raises a toast, and so does a failed request, an unknown key, an empty
scrollback and a pane exit. The client keeps up to three toasts above the bar,
and each expires after three seconds.

## Terminal settings

| terminal | what to set |
| --- | --- |
| most terminals | hold Shift for the terminal's own mouse selection |
| iTerm2 | hold Option for the terminal's own selection |
| iTerm2 | Preferences → General → Selection → Applications in terminal may access clipboard |
| iTerm2 | Command+V pastes, and dm reads it as one bracketed paste |
| iTerm2 shell integration | writes the OSC 133 marks, so `y` needs no line in `~/.zshrc` |

## Where the rest is

- [Scrollback](scrollback.md) opens the rows a copy reaches.
- [Keybindings](keybindings.md) remaps the three copy keys.
- [Panes](panes.md) names the pane id that `i` copies.
- `dm man` prints the copy actions beside their default keys.
