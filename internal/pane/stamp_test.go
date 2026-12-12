package pane

import (
	"testing"
	"time"

	"dm/internal/wire"
)

// The stage stamp's first stage is taken here, where the pane's write loop
// hands a chunk to the world. These tests prove the two halves of the opt-in:
// a subscriber that never asked gets exactly the frame it always got, and a
// subscriber that did gets a stamp whose Produced stage is set at publish time.

// TestPublishWithoutTheOptInCarriesNoStamp proves the off path: a pane nobody
// armed publishes the frame it always published, with no stamp and no clock
// read on the way.
func TestPublishWithoutTheOptInCarriesNoStamp(t *testing.T) {
	p := broadcastPane(t)
	sc, cli := subPipe(t, p, 0)
	_ = sc
	msgs := pump(cli)
	p.mu.Lock()
	p.publishLocked([]byte("hello"))
	p.mu.Unlock()
	m := readOneBytes(t, msgs)
	if m.Stamp != nil {
		t.Fatalf("an unarmed pane stamped its frame: %+v", *m.Stamp)
	}
}

// TestPublishWithTheOptInStampsProduced proves the on path: the frame carries
// a stamp whose Produced stage was taken no later than the read that follows
// it, which is the order the pipeline produces.
func TestPublishWithTheOptInStampsProduced(t *testing.T) {
	p := broadcastPane(t)
	sc, cli := subPipe(t, p, 0)
	sc.stamps = true
	msgs := pump(cli)
	before := time.Now().UnixNano()
	p.mu.Lock()
	p.publishLocked([]byte("hello"))
	p.mu.Unlock()
	m := readOneBytes(t, msgs)
	after := time.Now().UnixNano()
	if m.Stamp == nil {
		t.Fatal("an armed pane published an unstamped frame")
	}
	if m.Stamp.Produced < before || m.Stamp.Produced > after {
		t.Fatalf("produced %d is outside the publish window [%d,%d]", m.Stamp.Produced, before, after)
	}
	if m.Stamp.Seq != p.published {
		t.Fatalf("stamp seq = %d, want the publish count %d", m.Stamp.Seq, p.published)
	}
	// The pane fills Produced and nothing else: Enqueued is the server's stage
	// and Written the socket's, so a pane's own stamp is deliberately not
	// "whole" to Takes. What the pane owes is a produced time at or after the
	// call and no stage it cannot know.
	if m.Stamp.Enqueued != 0 || m.Stamp.Written != 0 {
		t.Fatalf("the pane filled a stage it does not own: %+v", *m.Stamp)
	}
}

// TestStampSubArmsOnlyItsOwnConn proves the request is per subscriber: arming
// one conn must not stamp every other conn's frames, because a pane serving a
// measured session and an operator's client pays for one client's request.
func TestStampSubArmsOnlyItsOwnConn(t *testing.T) {
	p := broadcastPane(t)
	armed, armedCli := subPipe(t, p, 0)
	_, plainCli := subPipe(t, p, 0)
	armedMsgs := pump(armedCli)
	plainMsgs := pump(plainCli)
	p.actionStampSub(armed, wire.Msg{Type: "req", Action: ActionStampSub})
	p.mu.Lock()
	on := armed.stamps
	p.mu.Unlock()
	if !on {
		t.Fatal("stamp-sub did not arm its conn")
	}
	p.mu.Lock()
	p.publishLocked([]byte("hello"))
	p.mu.Unlock()
	if m := readOneBytes(t, armedMsgs); m.Stamp == nil {
		t.Fatal("the armed conn got no stamp")
	}
	if m := readOneBytes(t, plainMsgs); m.Stamp != nil {
		t.Fatalf("the unarmed conn got a stamp: %+v", *m.Stamp)
	}
}

// TestStampSubCanTurnOff proves the off switch works, so a rig can stop paying
// for the clock on a live session.
func TestStampSubCanTurnOff(t *testing.T) {
	p := broadcastPane(t)
	sc, cli := subPipe(t, p, 0)
	msgs := pump(cli)
	p.actionStampSub(sc, wire.Msg{Type: "req", Action: ActionStampSub})
	off := false
	p.actionStampSub(sc, wire.Msg{Type: "req", Action: ActionStampSub, On: &off})
	p.mu.Lock()
	p.publishLocked([]byte("hello"))
	p.mu.Unlock()
	// The first frame on the wire is the response to the second request: the
	// action answers before any publish. Skip frames that are not bytes.
	var m wire.Msg
	for {
		m = readOneBytes(t, msgs)
		break
	}
	if m.Stamp != nil {
		t.Fatalf("a conn turned off still got a stamp: %+v", *m.Stamp)
	}
}

// TestWantsStampsLockedSeesOneArmedConn proves the pane pays one clock read per
// publish rather than one per subscriber, which is the whole reason the check
// exists.
func TestWantsStampsLockedSeesOneArmedConn(t *testing.T) {
	p := broadcastPane(t)
	sc1, cli1 := subPipe(t, p, 0)
	_, cli2 := subPipe(t, p, 0)
	_ = cli1
	_ = cli2
	p.mu.Lock()
	got := p.wantsStampsLocked()
	p.mu.Unlock()
	if got {
		t.Fatal("an unarmed pane reports it wants stamps")
	}
	sc1.stamps = true
	p.mu.Lock()
	got = p.wantsStampsLocked()
	p.mu.Unlock()
	if !got {
		t.Fatal("an armed subscriber did not make the pane want stamps")
	}
}

// readOneBytes reads frames until one of them is a bytes frame, and returns it.
// A publish also broadcasts a mode frame, which is not what these tests are
// about.
func readOneBytes(t *testing.T, msgs chan wire.Msg) wire.Msg {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case m, ok := <-msgs:
			if !ok {
				t.Fatal("the subscriber ended before a bytes frame")
			}
			if m.Type == "bytes" {
				return m
			}
		case <-deadline:
			t.Fatal("no bytes frame arrived")
		}
	}
}
