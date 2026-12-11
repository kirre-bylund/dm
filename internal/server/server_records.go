package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"slices"
	"sync"
	"time"

	"dm/internal/wire"
)

// The record lane, relayed.
//
// A client asks for records on the socket it already holds, and the server
// carries them. Dialling a pane socket is a daemon detail, not the public
// contract: the SSH recipe forwards one session socket and runs dm watch over
// it, so a lane that made every client dial panes would break that recipe. The
// server therefore holds at most one record subscription per pane and fans every
// record out to every client that asked:
//
// - the first client opens the pane's record conn, the last one to leave closes
//   it, so a pane with no record client has no conn and runs no emitter;
// - each client keeps its own queue under the existing bound, so a slow one is
//   evicted by it and can re-subscribe;
// - nothing here waits on a pane or on a client: the pane conn is read by its
//   own goroutine, and a client's frame goes into its queue.
//
// The pane's own record-sub is unchanged: the server is its only client here.

// recordSubID is the request id the server uses on a pane's record conn. The
// conn is the server's, so one id is enough to match its reply.
const recordSubID = 1

// recordSubTimeout bounds the wait for a pane's answer to the subscription. The
// pane sends its whole content before it answers, so the bound covers a full
// screen on a slow pane, and a timeout is retried, not a verdict: a pane that
// keeps silent answers nothing and earns a refusal path only when it says so.
const recordSubTimeout = 5 * time.Second

// recordRelayBackoff is the pause before one re-dial. It doubles after a conn
// that opened and then died under a daemon that is still there, up to
// recordRelayMaxBackoff, so a pane that drops every conn earns a slower dial
// rather than a busy loop. The retries do not stop while a client is on the
// lane: a client that believes it is subscribed must not be left with silence.
const (
	recordRelayBackoff    = 100 * time.Millisecond
	recordRelayMaxBackoff = 5 * time.Second
)

// errRecordUnwanted ends a relay whose subscription nobody wants any more: the
// last client left, the pane went, or a newer relay took the pane over.
var errRecordUnwanted = errors.New("record subscription not wanted")

// errRecordRefused says the pane answered the subscription with a refusal: it
// cannot give records at all, so re-dialling would ask the same question. The
// clients are told once.
var errRecordRefused = errors.New("the pane refused the record subscription")

// recConn is the server's record subscription to one pane. c is the pane conn,
// nil between dials, guarded by s.mu. wmu serialises the writes on that conn:
// the subscription and every later re-subscription go out one at a time.
type recConn struct {
	id  string
	c   net.Conn
	wmu sync.Mutex
}

// recordSubLocked puts one client on the record lane and arms the panes it
// asked for: the pane the request names, or every pane in the session when it
// names none. It reports whether the client was already on the lane, and it
// refuses a pane the session does not have, so a bad id costs a reply rather
// than a relay dialling a socket that will never appear. The caller holds s.mu.
func (s *server) recordSubLocked(cl *client, target string) (already bool, err error) {
	if s.recClients == nil {
		s.recClients = map[*client]bool{}
	}
	if cl.role == wire.RoleAgent {
		// An agent subscribes to its own pane. A targetless subscription means
		// every pane in the session, which is the scope the role exists to
		// close, so it binds to the agent's pane instead of the session.
		if target != "" && target != cl.pane {
			return false, fmt.Errorf("%s", refuseAgentScope)
		}
		target = cl.pane
	}
	ids := s.sessionPaneIDsLocked()
	if target != "" {
		if !slices.Contains(ids, target) {
			return false, fmt.Errorf("no pane %q", target)
		}
		ids = []string{target}
	}
	already = s.recClients[cl]
	s.recClients[cl] = true
	cl.recs = true
	// A record client draws from records, not from cells: the picture lane is
	// the same content in the pane's own width, and sending both would spend
	// the queue twice for one screen.
	cl.forgetScreensLocked()
	if cl.recPanes == nil {
		cl.recPanes = map[string]bool{}
	}
	for _, id := range ids {
		// A client that is new to this pane joins a stream that began before it
		// arrived, so the pane is asked for its content again. A pane the client
		// already holds is not: it needs no second screen.
		fresh := !cl.recPanes[id]
		cl.recPanes[id] = true
		rc := s.ensureRecordLocked(id)
		if fresh && rc.c != nil {
			// The pane answers with a whole style table and the screen as it
			// is, so every client on the conn restarts from the same screen
			// instead of one of them drawing a screen from before it joined.
			s.resubscribe(rc)
		}
	}
	return already, nil
}

// resubscribe asks one pane to send its content again on the live record conn.
// It runs off the caller's lock: a pane that stops reading must not hold the
// request that asked to watch it.
func (s *server) resubscribe(rc *recConn) {
	go func() {
		rc.wmu.Lock()
		defer rc.wmu.Unlock()
		s.mu.Lock()
		c := rc.c
		s.mu.Unlock()
		if c == nil {
			return
		}
		_ = c.SetWriteDeadline(time.Now().Add(recordSubTimeout))
		if err := wire.WriteMsg(c, wire.Msg{Type: "req", Action: "record-sub", ID: recordSubID}); err != nil {
			// The relay's own read fails next, and its dial path takes over.
			_ = c.Close()
		}
		_ = c.SetWriteDeadline(time.Time{})
	}()
}

// forgetScreensLocked drops the picture bookkeeping of a client that stopped
// wanting pictures. The caller holds s.mu.
func (c *client) forgetScreensLocked() {
	c.covered = nil
	c.buffered = nil
	c.delivered = nil
	c.bufferedBytes = 0
}

// releaseRecordClient takes one client off the record lane. A pane whose last
// client left closes its conn, so no pane keeps an emitter running for a client
// that is not there, and a pane another client still draws keeps streaming.
func (s *server) releaseRecordClient(cl *client) {
	s.mu.Lock()
	if s.recClients == nil {
		s.mu.Unlock()
		return
	}
	delete(s.recClients, cl)
	var closing []net.Conn
	for id := range cl.recPanes {
		if s.paneWantedLocked(id) {
			continue
		}
		if rc := s.recPanes[id]; rc != nil {
			if rc.c != nil {
				closing = append(closing, rc.c)
			}
			delete(s.recPanes, id)
		}
	}
	cl.recPanes = nil
	s.mu.Unlock()
	for _, c := range closing {
		_ = c.Close()
	}
}

// paneWantedLocked reports whether any client on the lane asked for this pane.
// The caller holds s.mu.
func (s *server) paneWantedLocked(id string) bool {
	for cl := range s.recClients {
		if cl.recPanes[id] {
			return true
		}
	}
	return false
}

// ensureRecordLocked starts the server's record subscription for one pane, or
// returns the one already open: one pane, one conn, however many clients asked.
// The caller holds s.mu.
func (s *server) ensureRecordLocked(id string) *recConn {
	if s.recPanes == nil {
		s.recPanes = map[string]*recConn{}
	}
	if rc := s.recPanes[id]; rc != nil {
		return rc
	}
	rc := &recConn{id: id}
	s.recPanes[id] = rc
	go s.recordRelay(id, rc)
	return rc
}

// forgetRecordLocked drops one pane's record conn from the server's books,
// because a new daemon took the pane over or the pane is gone. The caller holds
// s.mu and closes the returned conn.
func (s *server) forgetRecordLocked(id string) net.Conn {
	rc := s.recPanes[id]
	if rc == nil {
		return nil
	}
	delete(s.recPanes, id)
	return rc.c
}

// recordRelay holds one pane's record conn for as long as a client wants it: it
// dials, subscribes, forwards every record, and re-dials a conn that died under
// a daemon that is still there.
func (s *server) recordRelay(id string, rc *recConn) {
	wait := recordRelayBackoff
	for {
		if !s.recordWanted(id, rc) {
			s.dropRecordConn(id, rc)
			return
		}
		c, err := s.dialRecord(id, rc)
		switch {
		case errors.Is(err, errRecordUnwanted):
			s.dropRecordConn(id, rc)
			return
		case errors.Is(err, errRecordRefused):
			// The pane cannot give records at all. Say so once and stand down
			// for this generation: the next record-sub or a new daemon re-arms
			// the lane.
			s.fanOutRecordDrop(id)
			s.dropRecordConn(id, rc)
			return
		case err == nil:
			live := false
			for {
				m, err := wire.ReadMsg(c)
				if err != nil {
					break
				}
				if m.Type == "record" {
					live = true
					s.fanOutRecord(id, m)
				}
			}
			_ = c.Close()
			s.clearRecordConn(id, rc)
			if live {
				// A conn that delivered records was healthy: the next attempt
				// may go at once.
				wait = recordRelayBackoff
			}
		}
		// The conn died, or the dial or the handshake failed. A client still on
		// the lane keeps the subscription, so dial again; a daemon that drops
		// every conn earns a slower dial, never a silent lane.
		if !s.recordWanted(id, rc) {
			s.dropRecordConn(id, rc)
			return
		}
		time.Sleep(wait)
		if wait < recordRelayMaxBackoff {
			wait *= 2
			if wait > recordRelayMaxBackoff {
				wait = recordRelayMaxBackoff
			}
		}
	}
}

// dialRecord dials one pane and subscribes its record lane, forwarding the
// content the pane sends before it answers. It returns the live conn.
func (s *server) dialRecord(id string, rc *recConn) (net.Conn, error) {
	if !s.recordWanted(id, rc) {
		return nil, errRecordUnwanted
	}
	c, err := net.DialTimeout("unix", s.st.PaneSock(id), time.Second)
	if err != nil {
		return nil, err
	}
	rc.wmu.Lock()
	err = wire.WriteMsg(c, wire.Msg{Type: "req", Action: "record-sub", ID: recordSubID})
	rc.wmu.Unlock()
	if err != nil {
		_ = c.Close()
		return nil, err
	}
	// The handshake is the only bounded read on this conn. Every path below
	// clears both deadlines before the conn becomes the stream conn: a deadline
	// left behind kills a quiet lane with no error a client can see.
	_ = c.SetReadDeadline(time.Now().Add(recordSubTimeout))
	_ = c.SetWriteDeadline(time.Now().Add(recordSubTimeout))
	for {
		m, err := wire.ReadMsg(c)
		if err != nil {
			_ = c.Close()
			return nil, err
		}
		if m.Type == "record" {
			// The pane sends the style table, the modes and the screen before
			// it answers, so a client that joins now has them in order.
			s.fanOutRecord(id, m)
			continue
		}
		if m.Type != "resp" || m.ID != recordSubID {
			continue
		}
		if !m.OK {
			_ = c.Close()
			return nil, errRecordRefused
		}
		break
	}
	_ = c.SetReadDeadline(time.Time{})
	_ = c.SetWriteDeadline(time.Time{})
	// Take ownership only now that the subscription is live, so a client that
	// left while this dial ran closes the conn instead of leaking it.
	s.mu.Lock()
	if s.recPanes[id] != rc || !s.paneWantedLocked(id) {
		s.mu.Unlock()
		_ = c.Close()
		return nil, errRecordUnwanted
	}
	rc.c = c
	s.mu.Unlock()
	return c, nil
}

// recordWanted reports whether the pane's relay should keep its conn: a client
// still wants this pane's records and this relay still owns its entry.
//
// The pane's control conn is deliberately not a condition. The record conn is the
// server's own subscription to the daemon's socket, and a control conn that is
// missing, redialling or declared exited says nothing about whether the daemon
// can give records: dm's server can lose a control conn and take it back while
// the pane keeps running. Waiting on that conn is how a lane went quiet for ever
// with a client still subscribed, and how a spurious pane exit could drop the
// stream while the daemon was alive. A pane whose daemon is really gone closes
// the conn, which ends the relay through its entry instead.
func (s *server) recordWanted(id string, rc *recConn) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.recPanes[id] == rc && s.paneWantedLocked(id)
}

// clearRecordConn forgets a conn that ended, so a closer does not close it
// twice and the relay's next dial owns the field alone.
func (s *server) clearRecordConn(id string, rc *recConn) {
	s.mu.Lock()
	if s.recPanes[id] == rc {
		rc.c = nil
	}
	s.mu.Unlock()
}

// dropRecordConn ends one relay: it leaves the server's books when it still owns
// the pane. A relay that was already displaced changes nothing.
func (s *server) dropRecordConn(id string, rc *recConn) {
	s.mu.Lock()
	owned := s.recPanes[id] == rc
	if owned {
		delete(s.recPanes, id)
	}
	s.mu.Unlock()
	if owned && rc.c != nil {
		_ = rc.c.Close()
	}
}

// fanOutRecord hands one pane's record to every client that asked for that
// pane and whose role still reaches it. The role check is not redundant with
// the subscription map: a subscription can predate the role, so a client may
// hold a pane its attach frame narrowed away from, and only seesPane proves the
// lane the record travels is the client's own. A client's own queue bounds it: a
// slow one is evicted by that bound and never holds this goroutine, the pane
// conn or another client.
func (s *server) fanOutRecord(id string, m wire.Msg) {
	if len(m.Rec) == 0 {
		return
	}
	s.mu.Lock()
	out := wire.Msg{Type: "record", Target: id, Rec: m.Rec}
	for cl := range s.recClients {
		if cl.recPanes[id] && cl.seesPane(id) {
			_ = cl.deliver(out)
		}
	}
	s.mu.Unlock()
}

// fanOutRecordDrop tells every client on the lane that one pane will send no
// records, so a renderer says so instead of showing nothing. Like fanOutRecord,
// it tells only the clients whose role reaches the pane.
func (s *server) fanOutRecordDrop(id string) {
	rec, err := json.Marshal(map[string]any{
		"v": wire.RecordVersion, "t": "drop", "reason": "pane", "records": 1,
	})
	if err != nil {
		return
	}
	s.mu.Lock()
	out := wire.Msg{Type: "record", Target: id, Rec: rec}
	for cl := range s.recClients {
		if cl.recPanes[id] && cl.seesPane(id) {
			_ = cl.deliver(out)
		}
	}
	s.mu.Unlock()
}
