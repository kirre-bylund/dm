# A form in JSON

`kitchen-sink.json` carries one field of every kind and every constraint, so it is
the file to copy. It is a release form: a version, a channel, platforms, a dry run
flag, a job count, a timeout, an accent colour and a note.

`sections.json` carries two sections, Server and Job, so the float draws a tab
strip, shows one section's fields at a time, and `tab` and `shift-tab` move
between the tabs.

The contract is [docs/guide/forms.md](../../docs/guide/forms.md): the open body, what each of
the eight kinds answers with, the JSON every verb prints and the fifteen refusal
codes.

## Run it

The session needs a pane to hang the float on. `dm list` prints them.

```sh
id=$(dm form open --pane w1p1 --spec - < examples/form/kitchen-sink.json)
dm form await "$id" --json
dm form close "$id"
```

`open` prints the bare id, or `{"id":"f1"}` with `--json`. `esc` cancels and the
answer comes back as `{"cancel":true}` with no values.

Settle one without a hand, for a fixture or a test:

```sh
dm form answer f1 <<'JSON'
{"values":{"version":"0.6.0","channel":"beta","platforms":["linux"],"dryRun":false}}
JSON
```

## From a plugin or a script

`await` prints `pending` rather than blocking past its bound, so the loop is
mandatory and not a convenience.

```sh
id=$(dm form open --pane "$DM_PANE" --spec - < form.json) || exit 1
while :; do
  reply=$(dm form await "$id" --timeout 25s --json)
  [ "$(echo "$reply" | jq -r '.pending // false')" = true ] || break
done
echo "$reply" | jq -r '.answer.values // {}'
dm form close "$id"
```

A plugin running in a pane already has `DM_SESSION` and `DM_PANE`, and every verb
takes `-s` like the rest of dm. The agent-side tool that opens a form and returns
its JSON in-process is not written yet; the CLI is the contract both will share.
