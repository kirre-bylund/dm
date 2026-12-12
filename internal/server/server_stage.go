package server

import (
	"sync"
	"time"

	"dm/internal/pane"
	"dm/internal/wire"
)

// The stage stamp is the per-stage half of the stats seam. A bytes frame carries
// where the pane took it and when the server queued it and wrote it, so a
// measurement names the stage that lost the time instead of reading one
// end-to-end figure and guessing.
//
// It is opt-in twice over, and both opt-ins are per client. The client asks for
// the stamps in its attach frame, which makes the server arm the pane for it,
// and the pane then reads one clock per publish rather than one per consumer.
// A client that never asked gets exactly the frame it always got: no stamp key,
// no clock read on the publish path, and nothing added to the stage counters.
// That is the whole of the off path's cost, and a benchmark asserts it allocates
// nothing.

// stageSummary is the running summary of the stamped chunks one server finished
// forwarding. It keeps a count and the sum for each stage and the largest value
// seen, which is enough for a mean and a max without keeping every sample: an
// hour at 200 KB/s is millions of frames, and a slice of them would be the
// measurement's own memory leak.
type stageSummary struct {
	mu sync.Mutex
	// Chunks counts the stamped frames whose three server-side stages are
	// whole. A frame the server dropped before the socket never lands here:
	// its Written stage never happened, and counting it as instantaneous would
	// be the exact lie this seam exists to prevent.
	Chunks int64
	// QueueNanos is enqueued minus produced, summed over Chunks. WriteNanos is
	// written minus enqueued. Both are microseconds when divided by Chunks.
	QueueNanos int64
	WriteNanos int64
	// QueueMax and WriteMax are the largest single sample of each stage, in
	// nanoseconds, so a mean that looks fine cannot hide one stalled frame.
	QueueMax int64
	WriteMax int64
	// Dropped counts the stamped frames a client's queue threw away. A dropped
	// frame is not a sample: its Written stage never ran.
	Dropped int64
}

// noteStage folds one finished frame's stamp into the summary. It is called
// once per stamped frame the writer put on the socket, never for a frame nobody
// asked to have stamped.
func (ss *stageSummary) note(produced, enqueued, written int64) {
	// TakesThrough is the wire's own rule for a stamp that crossed it, plus
	// this server's own write leg, and it is asked here rather than restated: a
	// server and a client that each carry their own copy of "produced before
	// enqueued" is how the two drift.
	st := wire.ChunkStamp{Produced: produced, Enqueued: enqueued, Written: written}
	if !st.TakesThrough(written) {
		// A stamp the pipeline did not produce in order is a clock step or a
		// bug. It is counted as dropped rather than folded in as a negative,
		// which one bad sample would otherwise use to pull a mean down.
		ss.mu.Lock()
		ss.Dropped++
		ss.mu.Unlock()
		return
	}
	q, w := enqueued-produced, written-enqueued
	ss.mu.Lock()
	ss.Chunks++
	ss.QueueNanos += q
	ss.WriteNanos += w
	if q > ss.QueueMax {
		ss.QueueMax = q
	}
	if w > ss.WriteMax {
		ss.WriteMax = w
	}
	ss.mu.Unlock()
}

// stageStats is the summary as one stats reply carries it.
type stageStats struct {
	Chunks int64 `json:"chunks"`
	// QueueMeanUS, WriteMeanUS are the mean of each stage over Chunks, in
	// microseconds. Zero on a server nobody armed, which is why Chunks is
	// beside them: a zero mean with zero chunks is unmeasured, not fast.
	QueueMeanUS float64 `json:"queueMeanUs"`
	WriteMeanUS float64 `json:"writeMeanUs"`
	QueueMaxUS  float64 `json:"queueMaxUs"`
	WriteMaxUS  float64 `json:"writeMaxUs"`
	Dropped     int64   `json:"dropped"`
}

// snapshot copies the summary for one stats answer.
func (ss *stageSummary) snapshot() stageStats {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	out := stageStats{Chunks: ss.Chunks, Dropped: ss.Dropped}
	if ss.Chunks > 0 {
		out.QueueMeanUS = float64(ss.QueueNanos) / float64(ss.Chunks) / 1000
		out.WriteMeanUS = float64(ss.WriteNanos) / float64(ss.Chunks) / 1000
	}
	out.QueueMaxUS = float64(ss.QueueMax) / 1000
	out.WriteMaxUS = float64(ss.WriteMax) / 1000
	return out
}

// stamped reports whether this client asked for the stage stamp, under the
// mutex that guards the field. It is the same opt-in the stats counters use,
// read through the same lock, so one attach frame arms both.
func (c *client) stamped() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.stampOn
}

// stampEnqueued records the server's own queue time on a frame it is about to
// hand one client. It copies the stamp rather than writing through the shared
// pointer: the same wire.Msg goes to every client, so one client's enqueue time
// must not overwrite another's. The caller holds c.mu.
func (c *client) stampEnqueued(m wire.Msg) wire.Msg {
	if m.Stamp == nil {
		return m
	}
	st := *m.Stamp
	st.Enqueued = time.Now().UnixNano()
	m.Stamp = &st
	return m
}

// armStampSub asks a pane to stamp its bytes for this server, or to stop. It is
// sent on the pane's control conn, so the pane's reply is a resp this server
// reads on the watcher loop and drops. A pane too old to know the action answers
// with an error, which leaves the frames unstamped: an unmeasured stage, not a
// wrong one.
func (s *server) armStampSub(id string) {
	s.mu.Lock()
	pc := s.panes[id]
	s.mu.Unlock()
	if pc == nil {
		return
	}
	on := true
	if err := pc.send(wire.Msg{Type: "req", Action: pane.ActionStampSub, On: &on}); err != nil {
		// A degraded conn refuses at once and its watcher re-dials; the next
		// adopt arms the fresh one.
		return
	}
}

// armStampPanes asks every pane this session holds to stamp its bytes. It runs
// off s.mu: a pane that has wedged must not hold the attach that asked, and a
// failed arm costs an unmeasured stage rather than a failed attach. A pane
// adopted after this call is armed on its own, in adoptPane, so the set follows
// the session rather than the attach.
func (s *server) armStampPanes() {
	s.mu.Lock()
	ids := make([]string, 0, len(s.panes))
	for id := range s.panes {
		ids = append(ids, id)
	}
	s.mu.Unlock()
	for _, id := range ids {
		s.armStampSub(id)
	}
}
