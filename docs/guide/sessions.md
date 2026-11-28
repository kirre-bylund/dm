# Sessions

A session is the durable home for your panes. Read this page to start one,
leave it, and come back to the screen you left.

## The four nouns

dm nests four things inside one name.

| noun | id | what it is |
| --- | --- | --- |
| session | `work` | one state directory, and the server that owns its panes |
| workspace | `s1` | one screen of windows |
| window | `w1` | one split tree of panes |
| pane | `w2p3` | one program in its own terminal |

A workspace holds windows, a window holds panes in a split tree, and a pane runs
one program. Pane `w2p3` is the third pane opened in window 2.

## Ids you can read

A workspace id is `s` and a number. A window id is `w` and a number. A pane id
is its window id plus `p` and a number. The id tells you where the pane lives,
so you can type `dm read w2p3` without a lookup.

The numbers only move forward. dm never reuses a closed id, and a split gives
its new pane the next number in that window. The existing pane keeps its id.

A workspace name, a window name and a pane name are labels. You rename them at
will; the id never changes. A session name is the session's directory name, and
dm has no verb to rename one. Workspace and window counters are per session, and
a pane counter is per window.

## Start a session

| command | what it does |
| --- | --- |
| `dm` | attach `main`, creating it if missing |
| `dm attach -s work` | attach `work`, creating it if missing |
| `dm new -s work` | start `work` without attaching |
| `dm ls` | list sessions |
| `dm list` | list panes |

A bare word is a session name, so `dm work` attaches `work`. It does not run a
command called `work`.

A session name uses letters, digits, `-` and `_`. dm refuses any other name with
`invalid session name`.

`dm ls` prints one row per session with its state, its counts and its project.
A dead session is read from its state file, so the verb never starts a server.

`dm list` prints one row per pane with its id, workspace, window, app, status,
folder and branch. A star marks the focused pane, and a shelved pane prints
`WS shelf`.

## Detach and return

| key | action | what it does |
| --- | --- | --- |
| `d` | `detach` | leave the session |
| `q` | `detach-alt` | the same |

Press the prefix first: `ctrl+b`, then `d`.

A detach loses nothing. The session, its panes, their processes and their
scrollback stay. A reattach draws the screen as you left it.

dm turns terminal mouse reporting on at attach, and off again at detach. Your
shell keeps its own wheel afterwards.

## More than one client

Two terminals may attach to one session. They share one layout and one set of
panes, so a keystroke in one changes what both draw.

The largest attached terminal sets the session size. Every client draws the same
layout at that size, so a small client cannot shrink the others. When the
largest client detaches, the next largest takes over. A client smaller than 20
columns by 5 rows does not size the session.

## Inside a pane

Every pane exports `DM_SESSION` to its shell. A verb run there targets that
session without `-s`.

dm refuses to attach the session it is already inside. From a pane of `main`,
run `dm` and it answers:

```
already inside session "main"; attach to another session with -s
```

| what you type inside a pane | what happens |
| --- | --- |
| `dm`, in a pane of `main` | refused, because `main` is the current session |
| `dm -s api`, a live session | attaches `api` |
| `dm -s gone`, no live session | refused, because it would nest a session in the pane |

The last refusal names both sessions:

```
session "gone" is not live; attaching it from inside "work" would nest it; create it outside dm
```

`-s` decides the target. Without it, a named verb uses `DM_SESSION`. A named verb
inside a dead pane falls back to `main` with one line on stderr. Bare `dm`
always attaches `main`.

## Where the rest is

- [Panes](panes.md) splits, moves, zooms and closes one pane.
- [Windows](windows.md) adds a window and names it.
- [Sidebar](sidebar.md) reads the tree and shows a question.
- [Durability](durability.md) lists what dm keeps, and where it lives.
- `dm man` prints every verb and its flags. `dm llms` teaches the same surface in
  one pass, and `dm html` renders it as a page.
