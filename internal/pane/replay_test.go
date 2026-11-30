package pane

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"dm/internal/vt"
	"dm/internal/wire"
)

// replayPane is a pane daemon with a pipe for its PTY, its ring primed with the
// stream it was handed and produced set to match. Absolute offsets and the
// ring's range then agree, the way they do after the pty has published the
// stream.
func replayPane(t *testing.T, stream []byte) (*paneProc, net.Conn, chan wire.Msg) {
	t.Helper()
	p, cli, msgs := yankPane(t, 80, 24)
	p.mu.Lock()
	p.ring.Write(stream)
	p.produced = int64(len(stream))
	p.mu.Unlock()
	return p, cli, msgs
}

// replayRequest sends one replay with an offset and returns its answer: the
// replay frame or the pane's refusal. The two are told apart by type.
func replayRequest(t *testing.T, cli net.Conn, msgs chan wire.Msg, offset *int) wire.Msg {
	t.Helper()
	const id = 42
	paneSend(t, cli, wire.Msg{Type: "req", Action: "replay", ID: id, Offset: offset})
	deadline := time.After(5 * time.Second)
	for {
		select {
		case m, ok := <-msgs:
			if !ok {
				t.Fatal("the socket closed before the replay answer")
			}
			if m.Type == "replay" || (m.Type == "resp" && m.ID == id) {
				return m
			}
		case <-deadline:
			t.Fatal("no replay answer")
		}
	}
}

// TestReplayWholeRingIsUnchanged pins the reply a nil offset gets: the whole
// ring, byte for byte, and no range at all, so the TUI and `dm history` read
// the frame they always read.
func TestReplayWholeRingIsUnchanged(t *testing.T) {
	t.Parallel()
	stream := ringStream(t, ringDefault+1234)
	p, cli, msgs := replayPane(t, stream)

	reply := replayRequest(t, cli, msgs, nil)
	if reply.Type != "replay" {
		t.Fatalf("whole-ring reply type = %q, want replay", reply.Type)
	}
	if reply.Range != nil {
		t.Fatalf("whole-ring reply carried range %+v, want none", reply.Range)
	}
	p.mu.Lock()
	want := p.ring.Bytes()
	p.mu.Unlock()
	if !bytes.Equal(reply.Data, want) {
		t.Fatalf("whole-ring reply differs from the ring: %d bytes, first difference at %d",
			len(reply.Data), firstDiff(reply.Data, want))
	}
	// The frame itself grew no field: nil omits the range key.
	raw, err := json.Marshal(reply)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte(`"range"`)) || bytes.Contains(raw, []byte(`"offset"`)) {
		t.Fatalf("to the whole-ring frame gained an offset field: %s", raw)
	}
}

// TestReplayZeroOffsetIsNotNil proves the pointer carries the distinction: an
// explicit 0 is a real offset and gets a range, while nil does not.
func TestReplayZeroOffsetIsNotNil(t *testing.T) {
	t.Parallel()
	stream := bytes.Repeat([]byte("ab"), (ringMin-1)/2)
	p, cli, msgs := replayPane(t, stream)

	zero := 0
	reply := replayRequest(t, cli, msgs, &zero)
	if reply.Range == nil {
		t.Fatal("an explicit 0 answered without a range")
	}
	if reply.Range.Offset != 0 || reply.Range.Bytes != len(stream) || reply.Range.Clamped {
		t.Fatalf("offset 0 range = %+v, want [0, %d) unclamped", reply.Range, len(stream))
	}
	p.mu.Lock()
	want := p.ring.Bytes()
	p.mu.Unlock()
	if !bytes.Equal(reply.Data, want) {
		t.Fatalf("offset 0 data differs from the whole ring: first difference at %d",
			firstDiff(reply.Data, want))
	}
}

// TestReplayMiddleOffsetReturnsTheTail proves a middle offset selects the tail
// and the range says where it landed, on a ring that has wrapped and on one
// that has not.
func TestReplayMiddleOffsetReturnsTheTail(t *testing.T) {
	t.Parallel()
	stream := ringStream(t, 3*ringDefault)
	_, cli, msgs := replayPane(t, stream)

	// The ring holds the newest ringDefault bytes, so the oldest retained byte
	// sits at 2*ringDefault in the stream.
	offset := 2*ringDefault + 5000
	reply := replayRequest(t, cli, msgs, &offset)
	if reply.Type != "replay" {
		t.Fatalf("middle offset was refused: %q", reply.Error)
	}
	if reply.Range == nil || reply.Range.Offset != offset || reply.Range.Clamped {
		t.Fatalf("middle offset range = %+v, want %d unclamped", reply.Range, offset)
	}
	want := stream[offset:]
	if reply.Range.Bytes != len(want) || !bytes.Equal(reply.Data, want) {
		t.Fatalf("middle offset carried %d bytes (range says %d), want the %d byte tail; first difference at %d",
			len(reply.Data), reply.Range.Bytes, len(want), firstDiff(reply.Data, want))
	}
}

// TestReplayOffsetPastTheNewestIsRefused proves an offset past the newest byte
// answers one line naming the range the ring holds, not an empty ring and not
// a truncated one.
func TestReplayOffsetPastTheNewestIsRefused(t *testing.T) {
	t.Parallel()
	stream := ringStream(t, 3*ringDefault)
	_, cli, msgs := replayPane(t, stream)

	offset := len(stream) + 1
	reply := replayRequest(t, cli, msgs, &offset)
	if reply.Type != "resp" || reply.OK {
		t.Fatalf("offset past the newest byte answered %q ok=%v, want a refusal",
			reply.Type, reply.OK)
	}
	oldest := int64(len(stream)) - ringDefault
	wantRange := fmt.Sprintf("[%d, %d)", oldest, len(stream))
	if !strings.Contains(reply.Error, wantRange) {
		t.Fatalf("refusal %q does not name the range %s", reply.Error, wantRange)
	}
	if strings.Contains(reply.Error, "\n") {
		t.Fatalf("refusal is more than one line: %q", reply.Error)
	}
}

// TestReplayOffsetOlderThanTheRingClamps proves an offset the ring has dropped
// starts at the oldest retained byte and says it clamped, so the viewer knows
// it missed the stream before it.
func TestReplayOffsetOlderThanTheRingClamps(t *testing.T) {
	t.Parallel()
	stream := ringStream(t, 3*ringDefault)
	_, cli, msgs := replayPane(t, stream)

	oldest := len(stream) - ringDefault
	offset := 7
	reply := replayRequest(t, cli, msgs, &offset)
	if reply.Type != "replay" {
		t.Fatalf("an old offset was refused: %q", reply.Error)
	}
	if reply.Range == nil || reply.Range.Offset != oldest || !reply.Range.Clamped {
		t.Fatalf("clamped range = %+v, want offset %d clamped", reply.Range, oldest)
	}
	want := stream[oldest:]
	if !bytes.Equal(reply.Data, want) || reply.Range.Bytes != len(want) {
		t.Fatalf("clamp carried %d bytes (range says %d), want the %d retained bytes; first difference at %d",
			len(reply.Data), reply.Range.Bytes, len(want), firstDiff(reply.Data, want))
	}
}

// TestReplayEmptyRingAnswersEmpty proves a pane with no history answers empty,
// not an error, for any offset it is asked for.
func TestReplayEmptyRingAnswersEmpty(t *testing.T) {
	t.Parallel()
	for _, offset := range []int{0, 5} {
		offset := offset
		t.Run(fmt.Sprint(offset), func(t *testing.T) {
			t.Parallel()
			_, cli, msgs := yankPane(t, 80, 24)
			reply := replayRequest(t, cli, msgs, &offset)
			if reply.Type != "replay" {
				t.Fatalf("empty ring answered %q error %q, want an empty replay",
					reply.Type, reply.Error)
			}
			if len(reply.Data) != 0 {
				t.Fatalf("empty ring carried %d bytes", len(reply.Data))
			}
			if reply.Range == nil || reply.Range.Bytes != 0 || reply.Range.Clamped {
				t.Fatalf("empty ring range = %+v, want an empty unclamped range", reply.Range)
			}
		})
	}
}

// TestReplayCopyOutlivesTheRing proves the reply owns its bytes: more output
// that wraps the ring does not rewrite a reply already handed back.
func TestReplayCopyOutlivesTheRing(t *testing.T) {
	t.Parallel()
	stream := bytes.Repeat([]byte("ab"), (ringMin-1)/2)
	p, cli, msgs := replayPane(t, stream)

	zero := 0
	reply := replayRequest(t, cli, msgs, &zero)
	got := append([]byte{}, reply.Data...)

	p.mu.Lock()
	p.ring.Write(bytes.Repeat([]byte("X"), ringMin+3))
	p.produced += int64(ringMin + 3)
	p.mu.Unlock()
	if !bytes.Equal(reply.Data, got) {
		t.Fatalf("a later write rewrote bytes already returned: first difference at %d",
			firstDiff(reply.Data, got))
	}
}

// TestReplayLockedIsStableUnderTrim calls replayLocked while another goroutine
// publishes under the pane's lock. It pins the arithmetic of a replay taken
// against a ring that keeps trimming; the lock itself is the caller's, so the
// socket test below is what guards it.
func TestReplayLockedIsStableUnderTrim(t *testing.T) {
	t.Parallel()
	p := &paneProc{
		id: "w1p1", vt: vt.NewTerm(80, 24), ring: NewRing(ringMin),
		subs: map[*subConn]bool{}, st: wire.Status{State: "idle"},
	}
	stream := ringStream(t, 2*ringMin)
	p.ring.Write(stream)
	p.produced = int64(len(stream))

	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		chunk := bytes.Repeat([]byte("t"), 4093)
		for {
			select {
			case <-stop:
				return
			default:
			}
			p.mu.Lock()
			p.publishLocked(chunk)
			p.mu.Unlock()
		}
	}()

	for i := 0; i < 200; i++ {
		p.mu.Lock()
		oldest := int(p.produced) - p.ring.Len()
		data, rng, refuse := p.replayLocked(&oldest)
		p.mu.Unlock()
		if refuse != "" {
			t.Fatalf("replay %d against the oldest byte was refused: %q", i, refuse)
		}
		if rng == nil || rng.Offset != oldest || rng.Bytes != len(data) || rng.Clamped {
			t.Fatalf("replay %d range = %+v with %d bytes, want offset %d unclamped",
				i, rng, len(data), oldest)
		}
	}

	close(stop)
	wg.Wait()
}

// TestReplayOffsetAtTheNewestByteIsAnEmptyTail pins the documented boundary:
// the offset equal to produced is the end of the stream, so the reply is an
// empty tail naming that offset, not a refusal.
func TestReplayOffsetAtTheNewestByteIsAnEmptyTail(t *testing.T) {
	t.Parallel()
	stream := ringStream(t, 3*ringDefault)
	_, cli, msgs := replayPane(t, stream)

	offset := len(stream)
	reply := replayRequest(t, cli, msgs, &offset)
	if reply.Type != "replay" {
		t.Fatalf("offset at the newest byte was refused: %q", reply.Error)
	}
	if len(reply.Data) != 0 {
		t.Fatalf("offset at the newest byte carried %d bytes, want none", len(reply.Data))
	}
	if reply.Range == nil || reply.Range.Offset != offset || reply.Range.Bytes != 0 || reply.Range.Clamped {
		t.Fatalf("offset at the newest byte range = %+v, want {offset %d, 0, unclamped}",
			reply.Range, offset)
	}
}

// TestReplayOverTheSocketWhileTheRingTrims drives the replay through serve, so
// the lock in the replay case is what guards the copy. A ring that keeps
// trimming under the socket reports a data race without it.
func TestReplayOverTheSocketWhileTheRingTrims(t *testing.T) {
	t.Parallel()
	stream := ringStream(t, 2*ringDefault)
	p, cli, msgs := replayPane(t, stream)

	// A picture subscriber is skipped by the bytes broadcast, so a tight
	// publisher cannot fill this test's queue and evict its connection.
	paneRequest(t, cli, msgs, wire.Msg{Type: "req", Action: "screen-sub", ID: 1})

	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		chunk := bytes.Repeat([]byte("t"), 4093)
		for {
			select {
			case <-stop:
				return
			default:
			}
			p.mu.Lock()
			p.publishLocked(chunk)
			p.mu.Unlock()
		}
	}()

	// Offset 0 is older than the oldest retained byte after every publish, so
	// each answer is the full ring, clamped, read off the socket while the
	// publisher writes.
	zero := 0
	for i := 0; i < 50; i++ {
		reply := replayRequest(t, cli, msgs, &zero)
		if reply.Type != "replay" {
			t.Fatalf("replay %d was refused: %q", i, reply.Error)
		}
		if reply.Range == nil || !reply.Range.Clamped || reply.Range.Bytes != ringDefault {
			t.Fatalf("replay %d range = %+v, want the clamped %d byte ring",
				i, reply.Range, ringDefault)
		}
		if len(reply.Data) != reply.Range.Bytes {
			t.Fatalf("replay %d carried %d bytes, range says %d",
				i, len(reply.Data), reply.Range.Bytes)
		}
	}

	close(stop)
	wg.Wait()
}
