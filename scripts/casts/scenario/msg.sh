# msg: the message log, one entry posted, then read.
#
# Sourced by scripts/casts/record.sh. cols, rows and seconds are required and
# feed() writes the keystrokes to stdout, through key, say and run.
#
# Two panes of one worker agent, so the log carries entries from more than one
# pane and the `notify/` branch has a row of its own. The older entries land off
# camera in prepare; the feed types the post the reader would type, then opens
# the log, moves the selection, opens one entry's body and filters to notify/.

cols=132
rows=34
seconds=24

prepare() {
	# A body long enough to scroll in the reader the enter key opens.
	cat >"$cwd/notes.md" <<'NOTES'
The handler reads the request body twice, so a client that streams it
loses the second read. Wrap the body in a buffer before the decode.
The fix lands on the auth branch.
NOTES

	demo dm exec '{"action":"split","target":"w1p1","dir":"right"}' -s "$session" >/dev/null
	sleep 0.6

	# w1p1 reports blocked, so the pane posts its own notify/ entry and the
	# newest-first log has a branch for the filter key to land on.
	demo dm write-to w1p1 --msg "printf '\033]7501;state=blocked:app=pi\007'; clear" --enter -s "$session" >/dev/null
	sleep 0.7
	demo dm write-to w1p1 --msg "dm msg post --key lane/go-backend/api --state working --msg 'wiring the handler'" --enter -s "$session" >/dev/null
	sleep 0.7
	# The done entry carries the body the reader opens in the feed.
	demo dm write-to w1p2 --msg "dm msg post --key lane/go-backend/api --state done --msg 'accept command green' --body-file '$cwd/notes.md'" --enter -s "$session" >/dev/null
	sleep 0.7
	demo dm exec '{"action":"focus","target":"w1p1"}' -s "$session" >/dev/null
}

feed() {
	sleep 1.8
	# The post the reader types: a state, a topic and one line of text.
	run "dm msg post --key lane/go-backend/api --state blocked --msg 'ready for review'" 2.0
	sleep 0.5
	key '\x02' 0.7  # the prefix box
	key 'm' 2.2     # the message log, newest entry first
	key 'j' 0.7     # one row down
	key 'j' 0.6     # and one more, on the note
	key 'k' 0.7     # back up to the done entry, which carries a body
	key '\r' 2.4    # the body reader for that entry
	key '\x1b' 1.0  # back to the log
	key 'm' 2.6     # filter to notify/, one row per pane that reported
}
