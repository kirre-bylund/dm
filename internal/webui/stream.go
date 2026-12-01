package webui

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sync"
	"time"

	"dm/internal/paths"
	"dm/internal/viewer"
	"dm/internal/wire"
)

// streamQueueLimit bounds the events waiting for one client. A phone behind a
// slow link must not stall the session, and the specification says the viewer is
// dropped rather than blocking: the queue is the measure of "too far behind".
const streamQueueLimit = 64

// streamDialTimeout bounds one dial of the session socket, the same bound
// dm watch uses. A session that is not there answers the client with an end
// event instead of holding its request open.
const streamDialTimeout = 2 * time.Second

// errStreamFull ends a subscription whose client fell behind. It is an error,
// not a queue flag, because a viewer that cannot hand over one frame cannot take
// the next: returning it stops the subscription at once.
var errStreamFull = errors.New("slow reader: the client fell behind the stream")

// streamFrame is one event's payload. It is the shape dm watch prints, so one
// decoder serves the CLI and a browser.
type streamFrame struct {
	// Type is the wire frame's own name: snapshot, screen, bytes, record or
	// exit. It repeats as the event: line's name, so a client may read either.
	Type string `json:"type"`
	// Version is the stream version this route speaks. Every frame carries it,
	// the end frame included, so a client refuses a version it does not know
	// from a field and never from a sentence.
	Version int `json:"version"`
	// SessionVersion is the version the session answered, once it has answered
	// one: the snapshot's own version. It rides the snapshot event and the end
	// frame, and it is absent while the session has said nothing.
	SessionVersion int `json:"sessionVersion,omitempty"`
	// Snapshot is the state lane, and the first frame of a subscription the
	// session answered. A stream that ends before one sends only the end frame.
	Snapshot *wire.Snapshot `json:"snapshot,omitempty"`
	// Pane is the pane a screen, bytes or exit frame belongs to.
	Pane string `json:"pane,omitempty"`
	// Data is base64: the pane's visible terminal state as its vt snapshot JSON
	// for a screen frame, the live bytes for a bytes frame.
	Data string `json:"data,omitempty"`
	// Record is one pane record, carried as the pane wrote it: v, t and the
	// record's own fields, with the pane id on the frame beside it. It is the
	// record lane's payload, and Data is empty on a record event.
	Record json.RawMessage `json:"record,omitempty"`
	// Reason names why a stream ended. Only the end event carries it.
	Reason string `json:"reason,omitempty"`
}

// stream serves the session stream as server-sent events, so a renderer in a
// browser reads the same lanes dm watch prints.
//
// The handler subscribes through internal/viewer, on this session's own socket,
// with the viewer role and no input rights. It is read only by construction:
// the subscription sends one attach frame and never a key, a claim or a resize,
// so --read-only changes nothing here and no client of this route can move the
// session.
//
// With records the stream carries the record lane instead of the cell lanes:
// each pane's content as the records the session publishes, so a renderer wraps
// a line at its own width and needs no terminal parser. A pane query narrows
// that to the one pane a page is drawing, and the panes it does not name arm no
// emitter.
//
// A client that stops reading is closed, not waited for. When the queue fills,
// the subscription ends and the stream sends one final end event naming why; the
// client reconnects and takes a fresh snapshot and screens, which is what the
// specification says a dropped viewer gets.
//
// Every frame carries the version this route speaks, and the session's own
// version once the session answered one. A stream that ends before any snapshot,
// because the socket is absent or because the session speaks a version this
// build does not, still ends with an end frame carrying both, so a client reads
// a field to refuse a version instead of parsing the text of reason.
func (h *Handler) stream(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "dm web: response is not streamable", http.StatusInternalServerError)
		return
	}
	// records asks for the record lane instead of the cell lanes, and pane names
	// the one pane a page is drawing.
	records := r.URL.Query().Get("records") != ""
	pane := r.URL.Query().Get("pane")
	if pane != "" && !paneIDPattern.MatchString(pane) {
		http.Error(w, "dm web: bad pane id", http.StatusBadRequest)
		return
	}
	sock := paths.ServerSockAt(h.cfg.Root, h.cfg.Session)
	q := newStreamQueue(streamQueueLimit)
	v, err := viewer.New(viewer.Config{
		// A plain dial, never transport.Dial: watching a session that is not
		// there must not start one.
		Dial: func() (net.Conn, error) {
			return net.DialTimeout("unix", sock, streamDialTimeout)
		},
		OnEvent:    q.push,
		Records:    records,
		RecordPane: pane,
	})
	if err != nil {
		http.Error(w, "dm web: "+err.Error(), http.StatusInternalServerError)
		return
	}

	// The subscription owns a cancel of its own: the handler waits for it to end
	// before it returns, so the read of the socket cannot outlive the request.
	// A cancelled request closes the socket, and the subscription ends there.
	subCtx, stop := context.WithCancel(r.Context())
	subbed := make(chan struct{})
	go func() {
		defer close(subbed)
		q.end(v.Run(subCtx))
	}()
	defer func() {
		stop()
		<-subbed
	}()

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	fl.Flush()

	// answered is the version the session last said it speaks. Every event
	// repeats it while the session has one, so a client that missed the
	// snapshot still reads a field rather than the prose of reason.
	answered := 0
	for {
		frames, done, reason, err := q.take(subCtx)
		if err != nil {
			return
		}
		for _, f := range frames {
			if f.SessionVersion != 0 {
				answered = f.SessionVersion
			}
			// Once the session answered, every frame repeats the version, so a
			// client reads it from whichever event it handles first.
			f.SessionVersion = answered
			if err := sendStream(w, fl, f); err != nil {
				return
			}
		}
		if done {
			end := streamFrame{Type: "end", Version: wire.StreamVersion, Reason: reason}
			if answered == 0 {
				// The subscription stopped before any snapshot, so the viewer
				// refused the session's answer and kept its number to itself.
				// Ask the same socket once more, read only, so the end frame
				// still names the version the session gave.
				answered, _ = sessionVersion(sock)
			}
			end.SessionVersion = answered
			_ = sendStream(w, fl, end)
			return
		}
	}
}

// sessionVersion reads the version a session stamps on its first snapshot. It
// attaches as a read only viewer and closes at once: it is used only after a
// subscription ended with no snapshot, so a stream the session answered never
// pays for it. A session that does not answer reports ok false.
func sessionVersion(sock string) (int, bool) {
	c, err := net.DialTimeout("unix", sock, streamDialTimeout)
	if err != nil {
		return 0, false
	}
	defer func() { _ = c.Close() }()
	_ = c.SetDeadline(time.Now().Add(streamDialTimeout))
	if err := wire.WriteMsg(c, wire.Msg{Type: "attach", Role: wire.RoleViewer}); err != nil {
		return 0, false
	}
	for {
		m, err := wire.ReadMsg(c)
		if err != nil {
			return 0, false
		}
		if m.Type == "snapshot" && m.Snap != nil {
			return m.Snap.Version, true
		}
	}
}

// sendStream writes one event and flushes it, so a phone paints a frame as it
// lands rather than at the end of a buffer. An error means the client is gone.
func sendStream(w http.ResponseWriter, fl http.Flusher, f streamFrame) error {
	b, err := json.Marshal(f)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", f.Type, b); err != nil {
		return err
	}
	fl.Flush()
	return nil
}

// streamQueue is the bounded hand-off between the subscription and the client.
// The subscription pushes and never waits; the handler takes and writes.
type streamQueue struct {
	mu     sync.Mutex
	buf    []streamFrame
	limit  int
	done   bool
	reason string
	wake   chan struct{}
}

// newStreamQueue returns a queue that holds limit frames.
func newStreamQueue(limit int) *streamQueue {
	return &streamQueue{limit: limit, wake: make(chan struct{}, 1)}
}

// push queues one frame for the client. It never blocks, because the caller is
// the goroutine that reads the session socket: a stalled Write to a phone must
// not stall the viewer or the pane behind it. A full queue closes the stream
// instead of dropping frames, and the reason says so, so the client reconnects
// and re-snapshots rather than painting bytes with no picture.
func (q *streamQueue) push(ev viewer.Event) error {
	f, err := frameOf(ev)
	if err != nil {
		return err
	}
	q.mu.Lock()
	if q.done {
		q.mu.Unlock()
		return errStreamFull
	}
	if len(q.buf) >= q.limit {
		q.done = true
		q.reason = fmt.Sprintf("slow reader: more than %d events were waiting", q.limit)
		q.mu.Unlock()
		q.signal()
		return errStreamFull
	}
	q.buf = append(q.buf, f)
	q.mu.Unlock()
	q.signal()
	return nil
}

// end records that the subscription stopped and why. The first reason wins, so
// the slow reader policy keeps the message it sent the client.
func (q *streamQueue) end(err error) {
	q.mu.Lock()
	if !q.done {
		q.done = true
		if err != nil {
			q.reason = "session: " + err.Error()
		}
	}
	q.mu.Unlock()
	q.signal()
}

// take returns the frames waiting for the client, in order, and reports whether
// the stream is over. A cancelled request returns its error and no frames.
func (q *streamQueue) take(ctx context.Context) (frames []streamFrame, done bool, reason string, err error) {
	for {
		q.mu.Lock()
		frames, q.buf = q.buf, nil
		done, reason = q.done, q.reason
		q.mu.Unlock()
		if len(frames) > 0 || done {
			return frames, done, reason, nil
		}
		select {
		case <-q.wake:
		case <-ctx.Done():
			return nil, false, "", ctx.Err()
		}
	}
}

// signal wakes the handler without ever waiting for it. A token already waiting
// is enough: take drains the queue, not the channel.
func (q *streamQueue) signal() {
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

// frameOf renders one lane event as the frame the client decodes.
func frameOf(ev viewer.Event) (streamFrame, error) {
	f := streamFrame{Type: ev.Type, Pane: ev.Pane, Version: wire.StreamVersion}
	switch ev.Type {
	case viewer.EventSnapshot:
		f.Snapshot = ev.Snap
		if ev.Snap != nil {
			f.SessionVersion = ev.Snap.Version
		}
	case viewer.EventScreen:
		b, err := json.Marshal(ev.Screen)
		if err != nil {
			return streamFrame{}, err
		}
		f.Data = base64.StdEncoding.EncodeToString(b)
	case viewer.EventBytes:
		f.Data = base64.StdEncoding.EncodeToString(ev.Data)
	case viewer.EventRecord:
		// The record is the pane's own object, so it travels as it is: a
		// browser reads v, t and the record's fields without a copy of the
		// shape, and the pane id rides the frame beside it.
		f.Record = json.RawMessage(ev.Rec)
	}
	return f, nil
}
