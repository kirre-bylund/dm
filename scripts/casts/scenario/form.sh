# form: a JSON form, filled in, answered with JSON.
#
# Sourced by scripts/casts/record.sh. cols, rows and seconds are required and
# feed() writes the keystrokes to stdout, through key, say and run.
#
# The form is the kitchen-sink example in examples/form, copied into the demo's
# working directory off camera. A float belongs to the client, so the cast shows
# the client: the form paints over the pane a shell is running in, and the shell
# prints the answer once the float closes.

cols=132
rows=34
seconds=26

prepare() {
	cp "$root/examples/form/kitchen-sink.json" "$cwd/form.json"
}

feed() {
	sleep 1.6
	# Opening it is one shell line: the spec on stdin, the pane to ask on.
	run 'dm form open --pane w1p1 --spec - < form.json' 2.2
	# Tab walks the blocks; a tall form scrolls to keep the focused one whole.
	key '\t' 0.7    # channel
	key '\t' 0.7    # platforms
	key '\t' 0.7    # dry run
	key ' ' 0.7     # flip it
	key '\t' 0.6    # jobs
	key '\t' 0.6    # timeout
	key '\t' 0.7    # accent: the colour square
	key 'l' 0.4     # hue, one cell
	key 'l' 0.4
	key 'j' 0.5     # lightness, one row
	key '\t' 0.7    # notes
	key '\r' 2.4    # submit: the answer lands in the store, the float closes
	# The shell has the keys back, so the answer reads as JSON.
	run 'dm form await f1' 3.0
	key '\r' 1.4    # a prompt row under the values, so the cast ends on it
}
