# Forms

`dm form` asks the reader for input and gives the answer back as JSON. You send a
document, dm paints it in a floating pane with its own components, and you read
the answer. You never draw anything.

That last part is the point. A form can only name fields from a closed
vocabulary, so it cannot forge a prompt, an escape sequence or a glyph run. A
script can ask the reader a question without borrowing dm's authority for
whatever it likes.

`askedBy` is required and painted in the border, so the reader always knows what
is asking.

The settings surface the prefix then `,` opens is the client's own form: it paints one and answers it itself, so it never enters the store a `dm form` uses.

<div data-cast="docs/casts/form.cast" data-poster="npt:0:08"></div>

The recording opens `examples/form/kitchen-sink.json` on a pane. `tab` walks the
fields, `space` flips the toggle, and `l` and `j` move the colour. `enter`
submits from the last field and the floating pane closes. `dm form await` prints
the answer's values.

## Ask for one

The session needs a pane to hang the floating pane on. `dm list` prints them.

```sh
id=$(dm form open --pane w1p1 --spec - < form.json)
dm form await "$id" --json
dm form close "$id"
```

`open` reads the document on stdin and prints the bare id. `close` drops the form
from the store and is idempotent. `form list` shows what the session holds,
answered forms included.

The request lives in the session state, so a client that attaches mid-form paints
it. The half-typed draft does not: a detach loses the typing, never the request.

## The open body

| key | type | required | what it is |
| --- | --- | --- | --- |
| `title` | string | no | the box title |
| `askedBy` | string | yes | who asked; refused when blank |
| `fields` | array | yes | at least one, at most 64 |

A worked document of every kind is `examples/form/kitchen-sink.json`. Copy it.

## Fields

Every field takes these, whatever its kind.

| key | type | what it is |
| --- | --- | --- |
| `name` | string | the answer's key, unique in the form |
| `kind` | string | one of the eight below |
| `label` | string | what the reader sees; the name is never painted |
| `value` | varies | the declared default, checked against its own kind |
| `required` | boolean | graded on the answer, not on the open |
| `section` | string | the tab the field sits under; every field names one or none does |

### `text`

One row of editable text.

```json
{"name": "version", "kind": "text", "label": "Version",
 "value": "0.6.0", "required": true, "maxLength": 32}
```

Answers with a string. `maxLength` is in bytes.

### `number`

An integer, clamped by the arrows and refused past its bounds.

```json
{"name": "jobs", "kind": "number", "label": "Jobs", "value": 4, "min": 1, "max": 16}
```

Answers with an integer.

### `range`

An integer drawn as a bar. Both bounds are required, and `step` is how far the
arrows move it.

```json
{"name": "timeout", "kind": "range", "label": "Timeout (s)",
 "value": 120, "min": 30, "max": 900, "step": 30}
```

Answers with an integer. The answer is not snapped to `step`: the reader may
land anywhere inside the bounds.

### `toggle`

One boolean.

```json
{"name": "dryRun", "kind": "toggle", "label": "Dry run", "value": true}
```

Answers with a boolean.

### `choice`

One of the labels on offer. Two or more options: a single option is a toggle.

```json
{"name": "channel", "kind": "choice", "label": "Channel",
 "options": ["stable", "beta", "nightly"], "value": "stable"}
```

Answers with the label, not an index, so you never learn about a list you cannot
see.

### `multi`

Any number of the labels on offer.

```json
{"name": "platforms", "kind": "multi", "label": "Platforms",
 "options": ["linux", "darwin", "windows"], "value": ["linux"]}
```

Answers with the labels the reader picked, as an array of strings. A `multi` the
reader leaves empty is left out of the answer.

### `colour`

The square: hue across, lightness down, saturation on the bar under it.

```json
{"name": "accent", "kind": "colour", "label": "Accent", "value": "#7aa2f7"}
```

Answers with `#rrggbb`, always. The field has no empty state. A declared default
that is not a valid colour is refused when the form opens into the client, and
the field starts from the first theme accent instead of failing the whole form.

Keys: `h`/`l` move the hue a cell, `j`/`k` the lightness, and a click lands on the
cell under the pointer.

### `note`

Static prose. It carries no value, answers nothing and is never focusable.

```json
{"name": "hint", "kind": "note",
 "text": "Locked and beta builds still ask for a version."}
```

## Sections

A `section` groups fields under a tab. The float paints one tab per section in
declaration order and shows one section's fields at a time: the active section
paints its own rows, its own height and its own scroll window, and never a
neighbour's.

- Name a section on every field or on none. A form that names some and not
  others is refused as `missing_section`.
- Keep one section's fields together in declaration order. A name that comes
  back after another section is refused as `bad_section`.
- A section name is trimmed, 1 to 32 bytes and free of control characters.
- One form draws at most eight sections. A ninth is refused as `form_full`.

```json
{"name": "host", "kind": "text", "label": "Host",
 "value": "staging.example.com", "section": "Server"}
```

The strip is up only when the form has two or more sections. One section or none
paints the form with no strip and no extra row.

The count keeps the right edge of the strip first. When the row is too short for
every tab, the labels shrink with an ellipsis, and when even the shortest label
does not fit, the strip paints a window of tabs around the active one with an
edge mark on each side that has a hidden tab. A hidden tab is never silently
unpainted, and a click lands on the tab it is painted over.

Keys on a form with a strip:

| key | what it does |
| --- | --- |
| `pgup` `pgdn` | the previous and next section, wrapping at either end |
| `tab` `shift-tab` | the next and previous field inside the current section, wrapping inside it; from a section with no field, on to the next section that has one |
| `enter` | on the last field of a section that is not the last, the next section; on a section with no field that is not the last, the next section; on the last section, submit |

Every printable key belongs to the focused field, so a text answer may hold a
bracket like any other character.

A section that carries only a note is legal. It takes no focus, and it opens on
its prose. A click on a tab lands on that section. A refusal that names a field
switches to that field's section as well as focusing the field.

A section never reaches the answer. `values` is still one flat object keyed by
field name, so a form that gains tabs answers the way it did before.

`examples/form/sections.json` carries two sections.

## The answer

| key | type | what it is |
| --- | --- | --- |
| `cancel` | boolean | the reader declined |
| `values` | object | field name to value |

`values` carries one entry per field that carries one. A note is never sent, an
optional text or multi the reader left blank is left out, and a colour always
comes back. Cancel carries no values at all.

Typed and settled by a script, for a fixture or a test:

```sh
dm form answer f1 <<'JSON'
{"values":{"version":"0.6.0","channel":"beta","platforms":["linux"],"dryRun":false}}
JSON
```

## Reading it back

`await` blocks to its bound and then prints `pending` rather than blocking past
it, so a caller loops.

```sh
while :; do
  reply=$(dm form await "$id" --timeout 25s --json)
  [ "$(echo "$reply" | jq -r '.pending // false')" = true ] || break
done
echo "$reply" | jq -r '.answer.values // {}'
dm form close "$id"
```

Under `--json`, each verb prints one object.

| verb | shape |
| --- | --- |
| `dm form open` | `{"id":"f1"}` |
| `dm form list` | `{"forms":[{...}]}` |
| `dm form await` | `{"pending":true}` or `{"answer":{"at":"...","values":{...}}}` |
| `dm form answer` | `{"at":"...","values":{...}}` |
| `dm form close` | `{"closed":true}` |

Without `--json` the verbs print for a hand: the bare id, the values as
`name value` lines, or `pending`.

## Refusals

A refusal is one line on stderr and exit 1, as `dm: form: <code>: <message>`. The
message names the field when it can.

| code | when |
| --- | --- |
| `no_asked_by` | `askedBy` is blank |
| `invalid_payload` | the body does not parse, or a field shape is wrong |
| `duplicate_field` | two fields share a name |
| `unknown_kind` | a kind outside the eight |
| `missing_section` | some fields name a section and others do not |
| `bad_section` | a section name that breaks its shape, or one whose fields do not sit together |
| `unexpected_options` | options on a kind that takes none |
| `missing_option` | a choice or a multi with no options |
| `single_option` | a choice with one label, which is a toggle |
| `bad_type` | a value of the wrong type for its kind |
| `bad_value` | required left empty, past a bound, or a label the field never offered |
| `unknown_field` | an answer naming a field the form does not carry |
| `form_full` | past the field, listed form or byte cap |
| `exists` | a second answer to one form |
| `not_found` | an id the store does not hold |

## What it cannot do

The vocabulary is flat. One block per field, sixty-four fields at most, eight
sections, no nested groups, no repeating rows and no cross-field rules. A form
that needs "a list of the runs, each with a name and a flag" is not this shape
yet.

The draft does not survive a detach, and the store is bounded: sixty-four listed
forms, one hundred kilobytes of field text.

A form is a floating pane, not a pane program. That matters for the pointer: dm
forwards a click to a pane app and never a drag, so a picker in a pane can only
be clicked. The floating pane gets every event.

## Where the rest is

- [Asks](asks.md) explains the other way a program asks, for a choice rather
  than a value.
- PLUGINS.md carries the contract a program that asks follows, and the session
  it runs in.
- `examples/form/kitchen-sink.json` carries a field of every kind, and
  `examples/form/sections.json` carries two sections.
- The [demos page](../demos.md) plays a recorded session of the whole flow.
- `dm man` and `dm llms` carry the same contract beside the verbs, and `dm html`
  renders it as a page.
