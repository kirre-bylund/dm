# Asks

An agent puts a question set to you, and you answer it without leaving the
terminal. Read this page to answer a question in the pane, on the phone, and
from an agent that has no screen of its own.

One question set belongs to one tool call of one agent, and carries one to many
questions. A question has a short header, the question text, a multi-select
flag, and options with a label, a description and an optional preview. A question
set with no options is freeform, and you answer it with text alone.

The store is session state, not pane state. A client that attaches mid-question
sees the open ones, and the ids it hands out run `a1`, `a2` and so on.

A question set takes the focus of the pane it belongs to, across windows and
workspaces. The question then stands in front of you instead of waiting on
another pane.

## The pane

<div data-cast="docs/casts/ask.cast" data-poster="npt:0:06"></div>

The client paints the focused pane's question set in a floating pane, one
question at a time. It shows the header, the question and the options. On a
single select the last row reads `Type something.` A wide panel puts the options
on the left and the hovered option's description and preview on the right.

The keys take rows of their own above the closing rule, so every binding is on
screen at any width.

| key | what it does |
| --- | --- |
| `j`, `k`, arrows | move over the options |
| `J`, `K` | scroll the description and preview |
| digit | pick the option the digit names |
| `space` | pick on a single select, and toggle on a multi-select |
| `t` | type a custom answer |
| `n` | attach a note to the option under the cursor |
| `tab`, shift-tab | move between questions |
| `A` | put the question panel away, and bring it back |
| `enter` | send, once every question is answered |
| `esc` | decline |

Answering a question leaves the screen where the answer was sent. The next
question waits on the status strip, and `A` reaches it.

The panel takes its width and its floor from `ask-cols` and `ask-rows` in
`config.kdl`, and its split from `ask-split`.

## The phone

`dm web` paints the question set as a form above the pane's views. It puts one
block on each question, the options as tappable rows and the description inline.
The preview sits behind its own toggle, and every question takes a text field for
something else.

| control | what it does |
| --- | --- |
| an option row | picks it, or toggles it on a multi-select |
| the preview toggle | shows that option's preview |
| the text field | types an answer for that question |
| send | sends, and stays disabled until every question is answered |
| stop, in the pane header | sends `esc`, which declines |

A refusal keeps its code in the banner and keeps every answer you gave, so a
retry sends the whole set again. `dm web --read-only` shows the questions with no
controls, and you answer them in the pane on the host.

## The pi agent

The `dm-agent` extension registers `dm_turn`, so a pi agent asks through dm's
own store. Nothing renders in pi: the answer comes back as the store's JSON.

| action | what it does |
| --- | --- |
| `ask` | opens the question set on a pane and returns its id |
| `await` | waits for the answer, up to 25 seconds a call, and returns `pending` or the answer |
| `answer` | answers a question set another agent opened |

`await` returns `pending` at its own bound, and the tool calls it again until
the caller's timeout runs out. A pi that runs outside a dm session cannot reach
the store, and asks in prose instead.

## Waiting questions

One question panel is on screen at a time. The next one waits in the store.

| surface | what it says |
| --- | --- |
| sidebar | a `?` badge on the pane that carries a waiting question |
| status bar | `ask <pane>`, its place in a multi-question set, and the key that reaches it |
| the pane's own question set | nothing: the strip stays quiet while a panel is up |

The strip stays quiet because the key it would name hides the panel instead of
reaching the other question. Press `A` on a pane with no question of its own to
reach the oldest question waiting elsewhere.

## Declining

`esc` declines on every surface. The floating pane and the phone send
`cancel:true`, and a question set that pi cancels, or whose tool call is aborted,
is declined too.

A decline is an answer. The agent reads it and stops waiting, so a question you
will not answer costs one key and no further interruption.

## Bounds

| bound | value |
| --- | --- |
| questions in one question set | 64 |
| options on one question | 64 |
| question sets listed in one session | 64 |
| listed text in one session | 256 KiB |
| a settled question set stays listed | 10 minutes |

An open past the listed count or the byte cap is refused with `E_FULL`. An
answered question set stays listed until its agent closes it, and the store drops
it on its own after ten minutes. A question set nobody has answered is never
dropped.

## The CLI

The CLI is the store's door. A question set is too big for argv, so the bodies
come on stdin.

| verb | what it does |
| --- | --- |
| `dm ask list` | prints the listed question sets, oldest first, as `ID PANE STATE TOOLCALL QUESTION` |
| `dm ask open` | opens a question set on a pane and prints its id |
| `dm ask await` | blocks for the answer, and prints `pending` at its bound |
| `dm ask answer` | answers a question set from a body on stdin |
| `dm ask close` | drops a question set, idempotently |

A round trip, with the body on stdin:

```sh
id=$(dm ask open --pane w1p1 --tool-call toolu_1 <<'JSON'
{"questions":[{"header":"base","question":"Which base do we branch from?",
               "options":[{"label":"main"},{"label":"release/0.5"}]}]}
JSON
)

dm ask await "$id" --json
dm ask close "$id"
```

`open` gives the pane the focus, so a script that opens a question set moves your
screen. Answer it in the pane, or answer it from the same script:

```sh
dm ask answer a1 <<'JSON'
{"items":[{"questionIndex":0,"optionIndexes":[1]}],"globalNote":"ship it"}
JSON
```

`dm ask list` prints the state as `open`, `answered` or `cancelled`. The snapshot
carries no answer, so a client that attaches between the answer and the close
draws the question set as open. `dm ask list` carries the answers themselves.

## A missing question

A question that never arrives is an agent that never posted it, or a store that
refused it. Work in this order.

| check | what it tells you |
| --- | --- |
| `dm ask list` | whether the store holds the question set, which pane it names, and whether it is still open |
| the sidebar | which pane carries the `?` badge |
| the status bar | which pane the strip names, and the key that reaches it |
| `A` on the pane | the oldest question waiting on another pane |

If the question set is listed and the pane is in this session, the panel waits on
a pane you are not looking at. Press `A`. If the question set is listed as
`answered` or `cancelled`, the agent already has the outcome and has not closed
the question set yet.

If nothing is listed, the agent never reached the store. A pi outside a dm pane
asks in prose, so the question went to the agent's own terminal.

A refusal names its code. `E_FULL` means the store is full: 64 listed question
sets, or 256 KiB of listed text. Close an old one with `dm ask close <id>` and ask
the agent to open it again. `E_EXISTS` means a question set already covers that
tool call, or that question set is already answered.

## Where the rest is

- [Web](web.md) explains the page the phone reads.
- [Forms](forms.md) explains the other way a program asks for a value.
- [Status](status.md) explains the pane state that shows while a question waits.
- PLUGINS.md carries the wire contract for a program that asks.
- `dm man` prints every verb with its flags.
