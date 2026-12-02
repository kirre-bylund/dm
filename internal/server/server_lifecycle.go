package server

import (
	"os"
	"path/filepath"
	"time"

	"dm/internal/wire"
)

// settleWait is the quiet period before a reflow settles: the server's own
// override, or the default.
func (s *server) settleWait() time.Duration {
	if s.reflowSettle > 0 {
		return s.reflowSettle
	}
	return reflowSettle
}

// exitFunc is the process exit the server uses: the field a test stubs, or
// os.Exit. A field keeps a stub from touching the package global while tests
// run in parallel.
func (s *server) exitFunc() func(int) {
	if s.exit != nil {
		return s.exit
	}
	return os.Exit
}

// endSession closes every client, removes the session directory and exits. A
// session with no panes is gone, the same way tmux ends one. Removing the
// directory is legal here because this server holds the session lock, and it is
// the only legal case: nothing else can be inside the directory to race.
func (s *server) endSession() {
	s.mu.Lock()
	s.ending = true
	s.stopReflowLocked()
	clients := make([]*client, 0, len(s.clients))
	for c := range s.clients {
		clients = append(clients, c)
	}
	s.broadcastLocked(wire.Msg{Type: "close"})
	floats := make([]*floatProc, 0, len(s.floats))
	for _, f := range s.floats {
		floats = append(floats, f)
	}
	s.floats = map[string]*floatProc{}
	s.mu.Unlock()

	// Every float dies with the session. Each one leads its own process
	// group, so one SIGKILL per float takes the child and anything it
	// started; without this a float outlives the server under init with no
	// owner and no kill path.
	for _, f := range floats {
		s.stopFloat(f)
	}

	// Remove the session before closing the listener: accepting goroutine wakes
	// on the closed listener and may exit the process immediately. The lock is
	// held across the removal; the check guards the one case the lock cannot: a
	// successor that took the path while this server was on its way out.
	st := s.st
	if s.ownsDirectory() {
		_ = os.Remove(st.ServerSock())
		_ = os.Remove(filepath.Join(st.SessionDir(), "server.pid"))
		_ = os.RemoveAll(st.SessionDir())
	}
	for _, c := range clients {
		_ = c.c.Close()
	}
	if s.ln != nil {
		_ = s.ln.Close()
	}
	s.exitFunc()(0)
}

// ownsDirectory reports whether the session directory is still the one this
// server locked. A successor can only own the path if the lock file's inode
// changed under us, and removing that directory would delete a session this
// process never owned. A server built without Run holds no lock: nothing else
// can be at the path, which is the test seam.
func (s *server) ownsDirectory() bool {
	return s.lock == nil || s.lock.StillOurs()
}

// restartDrain bounds the whole drain of an orderly restart, however many
// clients it owes a close frame. A client that stopped reading costs the
// restart this moment, never the session.
const restartDrain = 2 * time.Second

// dropSock removes the socket and the pid file: nothing can dial a server that
// is leaving, and nothing can signal it by the pid it left behind. A second
// call finds neither and is quiet.
func (s *server) dropSock() {
	st := s.st
	_ = os.Remove(st.ServerSock())
	_ = os.Remove(filepath.Join(st.SessionDir(), "server.pid"))
}

// leave drops the listener and the web page, then exits. The session directory
// and the panes stay: the server that follows adopts every pane with its screen
// and its scrollback.
func (s *server) leave() {
	s.dropSock()
	if s.ln != nil {
		_ = s.ln.Close()
	}
	s.closeWeb()
	s.exitFunc()(0)
}

// restartServer is the orderly restart: the socket and the pid file go first,
// so no client can dial the server that is leaving, then every client is told
// to reconnect rather than quit and given a moment to flush that frame. The
// panes are untouched, so the server that follows adopts them.
func (s *server) restartServer() {
	s.dropSock()

	s.mu.Lock()
	s.ending = true
	s.stopReflowLocked()
	clients := make([]*client, 0, len(s.conns))
	for c := range s.conns {
		clients = append(clients, c)
	}
	s.broadcastLocked(wire.Msg{Type: "close", Msg: wire.CloseRestart})
	s.mu.Unlock()

	for _, c := range clients {
		c.finish()
	}
	// One deadline for the whole drain, not one per client: a stalled reader
	// costs the restart its window and never a multiple of it.
	deadline := time.Now().Add(restartDrain)
	for _, c := range clients {
		c.waitDrained(time.Until(deadline))
	}
	s.leave()
}

// terminate is the SIGTERM handler: it closes the clients, removes the
// socket and the pid file, and exits. It keeps the session directory, so the
// panes keep their sockets and stay adoptable, the same panes a crash leaves
// behind. Unlike restartServer it asks no client to come back.
func (s *server) terminate() {
	s.mu.Lock()
	s.ending = true
	s.stopReflowLocked()
	clients := make([]*client, 0, len(s.clients))
	for c := range s.clients {
		clients = append(clients, c)
	}
	s.broadcastLocked(wire.Msg{Type: "close"})
	s.mu.Unlock()

	for _, c := range clients {
		_ = c.c.Close()
	}
	s.leave()
}
