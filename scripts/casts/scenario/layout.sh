# layout: the layout palette, its preview and the preset cycle.
#
# Sourced by scripts/casts/record.sh. cols, rows and seconds are required and
# feed() writes the keystrokes to stdout, through key, say and run.
#
# prepare lays three panes out off camera, so the palette opens over a real
# split tree. `prefix L` opens the palette on the custom row, because the
# window carries no preset name yet, and `k` walks up the presets while the
# panel previews each one. `enter` picks even-horizontal, and `prefix u`
# cycles the presets forward from there.

cols=132
rows=34
seconds=20

prepare() {
	demo dm exec '{"action":"split","target":"w1p1","dir":"right"}' -s "$session" >/dev/null
	demo dm exec '{"action":"split","target":"w1p1","dir":"down"}' -s "$session" >/dev/null
	sleep 0.8
}

feed() {
	sleep 1.4
	key '\x02' 1.2  # the prefix box names L
	key 'L' 1.8     # the layout palette over the panes
	key 'k' 1.3     # tiled
	key 'k' 1.3     # main-vertical
	key 'k' 1.3     # main-horizontal
	key 'k' 1.3     # even-vertical
	key 'k' 1.3     # even-horizontal
	key '\r' 1.8    # pick it: the window reflows
	key '\x02' 0.5
	key 'u' 1.6     # next preset: even-vertical
	key '\x02' 0.5
	key 'u' 1.6     # next preset: main-horizontal
	sleep 1.2
}
