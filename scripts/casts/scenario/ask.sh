# ask: a question set an agent puts to the reader, answered, and sent.
#
# Sourced by scripts/casts/record.sh. cols, rows and seconds are required and
# feed() writes the keystrokes to stdout, through key, say and run.
#
# One ask on w1p1 with two questions: a single select with three options, and a
# freeform question answered with typed text. The body goes in on stdin from a
# file written off camera, because the JSON is several lines and the cast is
# about the panel. After the send the shell reads the answer back, so the last
# frame names what the reader chose.

cols=132
rows=34
seconds=30

prepare() {
	cat >"$cwd/ask.json" <<'ASK'
{"questions":[
  {"header":"base","question":"Which base do we branch from?",
   "options":[
     {"label":"main","description":"the green trunk",
      "preview":"main 0.6.0, tests green, no open lanes"},
     {"label":"release/0.5","description":"the shipped branch",
      "preview":"release/0.5 tagged v0.5.0, one hotfix on top"},
     {"label":"feat/vite","description":"the unfinished rewrite"}]},
  {"header":"note","question":"Anything I should know before I start?"}]}
ASK
}

feed() {
	sleep 1.8
	# One shell line: the pane the ask belongs to, its tool call, and the body
	# on stdin.
	run 'dm ask open --pane w1p1 --tool-call toolu_1 < ask.json' 2.2
	# The panel paints one question at a time, with the options on the left and
	# the hovered option's detail on the right.
	key 'j' 0.7      # hover release/0.5
	key 'j' 0.7      # hover feat/vite
	key '2' 1.0      # pick by digit
	key '\t' 1.0     # tab to the second question
	key 't' 1.0      # type an answer for the freeform question
	say 'rebase onto main first' 0.6
	key '\r' 1.4     # the draft lands on the question
	key '\r' 2.2     # enter sends, and the panel closes
	# The shell has the keys back, so the answer reads in the pane.
	run 'dm ask await a1' 2.2
}
