package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"time"

	"dm/internal/notify"
	"dm/internal/wire"
)

func (s *server) watchPane(id string) {
	s.mu.Lock()
	pc := s.panes[id]
	if pc == nil {
		s.mu.Unlock()
		return
	}
	// One loop per pane: a second caller dedupes on the watching flag, so
	// two racing ensures cannot stack two watchers on one conn, double-
	// count toward the wedge cap or fire the wedge signal twice.
	ws := s.paneWatchEntryLocked(id)
	if ws.watching {
		s.mu.Unlock()
		return
	}
	ws.watching = true
	s.mu.Unlock()
	go s.watcherLoop(id, pc)
}

// watcherLoop is one pane's watcher: it reads the conn, and on a lost conn it
// re-dials the same daemon. A prune or an exit frame ends the pane; a wedge
// or a stand-down ends the loop and leaves the pane registered, so an
// explicit later action can re-arm it.
func (s *server) watcherLoop(id string, pc *paneConn) {
	for {
		exit := s.watchConn(id, pc)
		if exit {
			s.paneExited(id)
			s.watchStopped(id)
			return
		}
		// The conn died without an exit frame. The daemon survives the
		// loss of one conn: its serve loop is per conn, so a torn
		// stream or a dropped socket is a lost connection, not a pane
		// exit. While the daemon's socket file still exists, replace
		// the conn and keep watching; only a gone socket or a failed
		// replacement prunes the pane.
		next, err := s.redialPane(id, pc)
		if err != nil {
			if errors.Is(err, errPaneGone) {
				s.paneExited(id)
			}
			// A wedge stands the watcher down: the pane stays registered,
			// the signal went out, and an explicit later action re-arms.
			s.watchStopped(id)
			return
		}
		if next == nil {
			// Another conn owns the pane now; its watcher watches.
			s.watchStopped(id)
			return
		}
		pc = next
	}
}

// paneWatchEntryLocked returns one pane's watcher bookkeeping, building it on
// first use. The caller holds s.mu.
func (s *server) paneWatchEntryLocked(id string) *paneWatch {
	if s.paneWatch == nil {
		s.paneWatch = map[string]*paneWatch{}
	}
	ws := s.paneWatch[id]
	if ws == nil {
		ws = &paneWatch{}
		s.paneWatch[id] = ws
	}
	return ws
}

// watchStopped marks a pane's watcher loop as ended. The wedge mark, if any,
// stays until an explicit action re-arms.
func (s *server) watchStopped(id string) {
	s.mu.Lock()
	if ws := s.paneWatch[id]; ws != nil {
		ws.watching = false
	}
	s.mu.Unlock()
}

// rearmPaneWatcher restarts a wedged pane's capped watcher when an explicit
// action talks to the pane again: a secret action that reported the pane, a
// write, a resize. The loop is capped again, so a still-wedged daemon earns
// one more signal and stops; the pane's process is never touched either way.
func (s *server) rearmPaneWatcher(id string) {
	s.mu.Lock()
	pc := s.panes[id]
	ws := s.paneWatchEntryLocked(id)
	if !ws.wedged || ws.watching || pc == nil {
		s.mu.Unlock()
		return
	}
	ws.wedged = false
	ws.failed = 0
	ws.watching = true
	s.mu.Unlock()
	go s.watcherLoop(id, pc)
}

// watchConn reads one conn's frames until the peer goes away or the pane
// reports its own exit. It reports whether the pane exited.
func (s *server) watchConn(id string, pc *paneConn) (exit bool) {
	for {
		m, err := wire.ReadMsg(pc.c)
		if err != nil {
			return false
		}
		switch m.Type {
		case "bytes":
			// A viewer takes the output only once it holds a picture that
			// provably covers it, so the broadcast gates the stream per
			// viewer on the pane's publish count.
			m.Target = id
			s.broadcastBytes(m)
		case "scrub":
			// The pane rewrote its ring and its picture after a redaction
			// toggle came back on. The snapshot is the repaired screen, so
			// every client repaints from it, and the frame is also the cue
			// to drop a cached scrollback ring: the pane's copy is the only
			// one that was scrubbed.
			s.mu.Lock()
			// A scrub is a picture of the pane's whole screen, so it sets the
			// same boundary as a screen frame for every viewer.
			s.broadcastPictureLocked(wire.Msg{Type: "scrub", Target: id, Seq: m.Seq, VTSnap: m.VTSnap})
			s.mu.Unlock()
		case "status":
			if m.St != nil {
				from := pc.status().State
				pc.setStatus(*m.St)
				to, message := m.St.State, m.St.Message
				s.noteStatus(id, *m.St)
				s.noteStatusChange(id, from, to)
				s.pushSnapshot()
				if notify.StateChange(from, to, message) {
					s.notifyPaneState(id, to, message)
				}
			}
		case "session":
			// An empty pair is a clear: the agent that reported the session
			// is gone, so the pane keeps none and the next snapshot says so.
			var si struct {
				SessionFile string `json:"sessionFile"`
				SessionID   string `json:"sessionID"`
			}
			_ = json.Unmarshal(m.Res, &si)
			pc.setSession(si.SessionFile, si.SessionID)
			s.pushSnapshot()
		case "cwd":
			s.setPaneCwd(id, m.Cwd)
		case "title":
			var ti struct {
				Title string `json:"title"`
			}
			_ = json.Unmarshal(m.Res, &ti)
			s.setPaneTitle(id, ti.Title)
		case "mode":
			var mi struct {
				Alt   bool `json:"alt"`
				Mouse bool `json:"mouse"`
				Paste bool `json:"paste"`
			}
			_ = json.Unmarshal(m.Res, &mi)
			s.mu.Lock()
			pc.alt, pc.mouse, pc.paste = mi.Alt, mi.Mouse, mi.Paste
			snap := s.snapshotLocked()
			s.broadcastLocked(wire.Msg{Type: "snapshot", Snap: snap})
			s.mu.Unlock()
		case "exit":
			return true
		}
	}
}

// errPaneGone says the daemon's socket is gone or refuses connections, so
// the pane behind it is dead and the caller prunes.
var errPaneGone = errors.New("pane socket is gone")

// redialPane replaces a failed conn with a fresh dial to the same daemon,
// carrying the old conn's view state across. It returns the new conn, or
// errPaneGone when the socket is gone or refuses connections, or a nil conn
// with no error when another conn already owns the pane and this watcher
// stands down.
func (s *server) redialPane(id string, old *paneConn) (*paneConn, error) {
	sock := s.st.PaneSock(id)
	if _, err := os.Stat(sock); err != nil {
		return nil, errPaneGone
	}
	// The ownership check wins first, under the lock, so two watchers on
	// one conn cannot both count the same redial toward the cap.
	s.mu.Lock()
	cur := s.panes[id]
	if cur != old {
		// The pane already left the map, or another conn owns it: its
		// handler ran or runs elsewhere, and this watcher stands down
		// without a second prune.
		s.mu.Unlock()
		_ = old.c.Close()
		return nil, nil
	}
	// A replaced conn that was poisoned or died younger than the stable
	// window failed to stabilise, and three in a row mean the daemon is
	// wedged. A conn that lived resets the count. The count is tentative
	// until the dial wins ownership; the winner commits it after the dial.
	failed, wedged, already := s.redialCountLocked(id, old)
	s.mu.Unlock()
	if wedged {
		// The watcher stands down: the pane keeps running and stays
		// registered with its poisoned conn, so every push reports it, and
		// the operator learns it once. No push timeout ever reaches
		// reaping, and the daemon's process is never touched.
		_ = old.c.Close()
		if !already {
			s.notifyPaneWedge(id)
		}
		return nil, errPaneWedged
	}
	_ = old.c.Close()
	c, err := dialPane(sock)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	cur = s.panes[id]
	if cur != old {
		// The dial lost the race for ownership: the winner counts its own
		// redial, and this watcher stands down without a second prune.
		s.mu.Unlock()
		_ = c.Close()
		return nil, nil
	}
	// The count commits here, for the owner alone.
	s.paneWatchEntryLocked(id).failed = failed
	sessionFile, sessionID := old.session()
	nc := &paneConn{
		id: id, c: c, st: old.status(), title: old.title,
		sessionFile: sessionFile, sessionID: sessionID,
		sendTimeout: paneSendTimeout, installedAt: time.Now(),
		alt: old.alt, mouse: old.mouse, paste: old.paste,
	}
	s.panes[id] = nc
	tc := s.termColours
	s.mu.Unlock()
	if s.redialHandshake(nc, id, tc) {
		// The fresh conn starts with an empty redaction list, like any
		// adopt.
		s.adoptSecretScrub(id)
		// A daemon that outlived a conn has gone wherever its shell went.
		s.setPaneCwd(id, s.liveCwd(id))
		// The conn gap may have dropped bytes: give every client the
		// pane's screen and ring again, so what they draw matches the
		// daemon.
		s.resync()
	}
	return nc, nil
}

// redialCountLocked advances the failed-redial count for this pane and marks
// the watcher wedged once the cap is reached. It reports the count to commit
// and whether an earlier redial already wedged the pane.
func (s *server) redialCountLocked(id string, old *paneConn) (failed int, wedged, already bool) {
	oldFailed := old.isDegraded() || time.Since(old.installedAt) < paneStableWindow
	ws := s.paneWatchEntryLocked(id)
	if oldFailed {
		failed = ws.failed + 1
	} else {
		failed = 0
	}
	if failed >= paneWedgeLimit {
		already = ws.wedged
		ws.wedged = true
		return failed, true, already
	}
	return failed, false, false
}

// dialPane redials the pane's socket, retrying while the daemon comes back.
func dialPane(sock string) (net.Conn, error) {
	var c net.Conn
	var err error
	for i := 0; i < 20; i++ {
		if i > 0 {
			time.Sleep(100 * time.Millisecond)
			if _, serr := os.Stat(sock); serr != nil {
				return nil, errPaneGone
			}
		}
		c, err = net.DialTimeout("unix", sock, time.Second)
		if err == nil {
			break
		}
	}
	if err != nil {
		return nil, errPaneGone
	}
	return c, nil
}

// redialHandshake sends the term colours to the fresh conn and reports whether
// it is healthy enough to finish adoption.
func (s *server) redialHandshake(nc *paneConn, id string, tc *termColours) bool {
	if tc == nil {
		return true
	}
	if err := nc.send(wire.Msg{Action: "term-colours", FG: tc.fg, BG: tc.bg}); err != nil {
		log.Printf("pane %s: term-colours: %v", id, err)
		// A conn poisoned during adoption is dead: skip the rest of
		// the hand-shake and let the loop re-dial, one count at a
		// time, until the cap.
		return !errors.Is(err, errPaneDegraded)
	}
	return true
}

// notifyPaneWedge emits the one operator-visible signal a wedge earns: the
// pane's notify box entry, the same path a pane's state change takes, which
// also drives the desktop notification. The message names the pane and the
// remedy, never a value.
func (s *server) notifyPaneWedge(id string) {
	s.notifyPaneState(id, "error", fmt.Sprintf(
		"pane %s stopped taking server pushes; the shell was running when the watcher stood down, and writing to the pane or using a secret again re-arms the watcher", id))
}
