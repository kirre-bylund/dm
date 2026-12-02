package client

import (
	"time"

	"dm/internal/box"
)

// toast is one short message for the operator. A plain toast carries text
// alone; a notify toast also carries the entry's state and topic, so its box
// can name the state in the border and the topic above the message. Its time
// is when it was raised, so the stack can expire it, and left is the fraction of
// its life still to run, which sets how much of the drain band stays coloured.
// step is the drip the band was last painted at, so a tick inside the same drip
// leaves the frame alone.
type toast struct {
	text  string
	state string
	topic string
	at    time.Time
	left  float64
	step  int
}

// notify raises a plain toast: a client message with no entry behind it. The
// box carries the text alone.
func (t *tui) notify(text string) {
	t.pushToast(toast{text: text})
}

// configFailed announces a config load or reload failure in one row. The toast
// holds forty cells and dies in three seconds, so it names the verb that prints
// the whole line. The loader also keeps the text in <config>.error.
func (t *tui) configFailed() {
	t.notify("config error, see: dm config")
}

// announceUpdate raises the toast for a line the caller decided is worth
// saying, such as a newer release. It is the visible half of the boot notice:
// the stderr line survives in the scrollback, this one is in the operator's
// face for a few seconds. An empty line says nothing.
func (t *tui) announceUpdate(line string) {
	if line == "" {
		return
	}
	t.pushToast(toast{text: line})
}

// notifyEntry raises the toast a notify entry deserves: the state in the title
// bar, the topic above the message, and the message itself when the entry has
// one.
func (t *tui) notifyEntry(e box.Entry) {
	t.pushToast(toast{text: e.Msg, state: string(e.State), topic: e.Key})
}

// pushToast appends a toast to the stack. A repeat of the newest toast inside
// toastDedupe is the same toast, not a second one; an empty one is dropped. The
// stack keeps the last toastMax.
func (t *tui) pushToast(x toast) {
	if x.text == "" && x.topic == "" {
		return
	}
	x.at = time.Now()
	x.left = 1
	if n := len(t.toasts); n > 0 {
		if last := t.toasts[n-1]; last.same(x) && x.at.Sub(last.at) < toastDedupe {
			return
		}
	}
	t.toasts = append(t.toasts, x)
	if len(t.toasts) > toastMax {
		t.toasts = t.toasts[len(t.toasts)-toastMax:]
	}
	t.dirty = true
}

// same reports whether two toasts are the same announcement: the same state,
// topic and message, so a repeat about another pane or another state is a new
// toast.
func (x toast) same(y toast) bool {
	return x.text == y.text && x.state == y.state && x.topic == y.topic
}

// expireToasts drops the toasts past toastLifetime and advances the drain band
// of the ones still up. The band stands still for toastDrip per step, so a tick
// that lands inside the same step marks nothing dirty; the width is painted from
// left, so a ticker the idle decay slowed still lands on the right cell.
func (t *tui) expireToasts(now time.Time) {
	if len(t.toasts) == 0 {
		return
	}
	kept := t.toasts[:0]
	for _, x := range t.toasts {
		age := now.Sub(x.at)
		if age >= toastLifetime {
			t.dirty = true
			continue
		}
		if step := int(age / toastDrip); step != x.step {
			x.step = step
			t.dirty = true
		}
		x.left = 1 - float64(age)/float64(toastLifetime)
		kept = append(kept, x)
	}
	t.toasts = kept
}
