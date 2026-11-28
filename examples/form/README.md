# A form in JSON

`dm form` asks the reader for input and gives the answers back as JSON. The
caller never draws: it names fields from a closed vocabulary and dm paints them
with its own components. That is why a form cannot forge a screen.

`kitchen-sink.json` carries one field of every kind and every constraint, so it
is the file to copy. It is a release form: a version, a channel, platforms, a
dry run flag, a job count, a timeout, an accent colour and a note.

## Run it

The session needs a pane to hang the float on. `dm list` prints them.

```bash
dm form open --pane w1p1 --spec - < examples/form/kitchen-sink.json
# f1

dm form await f1 --timeout 2m --json
# {"answer":{"at":"2026-11-28T18:02:11Z","values":{"channel":"stable","dryRun":true,...}}}
```

`open` prints the bare id, or `{"id":"f1"}` with `--json`. `await` prints
`{"pending":true}` when the wait passes and nobody answered, so a caller can
loop on it. `esc` cancels: the answer comes back as `{"cancel":true}` with no
values.

A script that answers a form itself, for tests or a fixture, writes the answer on
stdin:

```bash
dm form answer f1 <<'JSON'
{"values":{"version":"0.6.0","channel":"beta","platforms":["linux"],"dryRun":false}}
JSON
```

`dm form close f1` drops it from the store. Every verb is idempotent where it can
be. `dm form list` shows what the session holds, answered forms included.

## The open body

| key | type | required | what it is |
| --- | --- | --- | --- |
| `title` | string | no | the box title |
| `askedBy` | string | yes | who asked, painted in the border, refused when blank |
| `fields` | array | yes | at least one field, at most 64 |

## The fields

| kind | `value` | the kind's own keys | carried back as |
| --- | --- | --- | --- |
| `text` | string | `maxLength` | string |
| `number` | integer | `min`, `max` | integer |
| `range` | integer | `min`, `max` (both required), `step` | integer |
| `toggle` | boolean | none | boolean |
| `choice` | string | `options`, two or more | the label, string |
| `multi` | array of strings | `options`, one or more | the labels, array of strings |
| `colour` | `#rrggbb` | none | `#rrggbb` |
| `note` | none | `text` | nothing, never focusable |

Every field also takes `name`, which is the answer's key and must be unique, and
`label`, which is what the reader sees. `required` is graded on the answer, not
on the open.

`options` is a list of bare strings. The answer carries the label, not an index,
so a caller never learns about a list it cannot see.

## The answer body

`values` holds one entry per field that carries one. A note is never sent, an
optional text or multi the reader left blank is left out, and a colour always
comes back. Cancel carries no values at all.

| key | type | what it is |
| --- | --- | --- |
| `cancel` | boolean | the reader declined |
| `values` | object | field name to value |

## When it is refused

A refusal is one line on stderr, `dm: form: <code>: <message>`, and exit 1. The
codes a caller can act on:

| code | when |
| --- | --- |
| `no_asked_by` | `askedBy` is blank |
| `invalid_payload` | the body does not parse, or a field shape is wrong |
| `duplicate_field` | two fields share a name |
| `unknown_kind` | a kind outside the eight |
| `unexpected_options` | options on a kind that takes none |
| `missing_option` | a choice or multi with no options |
| `single_option` | a choice with one label, which is a toggle |
| `bad_type` | a value of the wrong type for its kind |
| `bad_value` | required left empty, past a bound, or a label the field never offered |
| `unknown_field` | an answer naming a field the form does not carry |
| `form_full` | past the field, listed form or byte cap |
| `exists` | a second answer to one form |
| `not_found` | an id the store does not hold |

## From a plugin or a script

The verbs are the whole API, so anything that can run a process can ask:

```sh
id=$(dm form open --pane "$DM_PANE" --spec - < form.json) || exit 1
while :; do
  reply=$(dm form await "$id" --timeout 25s --json)
  [ "$(echo "$reply" | jq -r '.pending // false')" = "true" ] || break
done
echo "$reply" | jq -r '.answer.values // {}'
dm form close "$id"
```

A plugin that runs in a pane has `DM_SESSION` and `DM_PANE` already, and the
verbs take `-s` like every other dm verb. The agent-side tool that opens a form
and returns its JSON in-process is not written yet; the CLI is the contract both
will share.
