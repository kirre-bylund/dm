package server

import (
	"sync"
	"time"

	"dm/internal/wire"
)

func (s *server) pushSnapshot() {
	s.mu.Lock()
	snap := s.snapshotLocked()
	s.broadcastLocked(wire.Msg{Type: "snapshot", Snap: snap})
	s.mu.Unlock()
}

// titlePushEvery bounds how often a title change alone repaints every client.
// The pane samples its title twice as often, so without this cap a spinner in
// a title would repaint the fleet twice a poll.
const titlePushEvery = time.Second

// pushTitleLocked pushes the snapshot a title change asks for, at most once
// per titlePushEvery. A change inside the window arms one trailing push, so
// the last title always lands. The caller holds s.mu.
func (s *server) pushTitleLocked() {
	s.titleDirty = true
	wait := titlePushEvery - time.Since(s.titlePushed)
	if wait > 0 {
		if s.titleTimer == nil {
			s.titleTimer = time.AfterFunc(wait, s.flushTitle)
		}
		return
	}
	if s.titleTimer != nil {
		s.titleTimer.Stop()
		s.titleTimer = nil
	}
	s.flushTitleLocked()
}

// flushTitle is the trailing push: it takes s.mu and pushes only what is still
// pending, so a title that has since been reported costs nothing.
func (s *server) flushTitle() {
	s.mu.Lock()
	s.titleTimer = nil
	s.flushTitleLocked()
	s.mu.Unlock()
}

// flushTitleLocked takes the pending title push. The caller holds s.mu.
func (s *server) flushTitleLocked() {
	if !s.titleDirty {
		return
	}
	s.titleDirty = false
	s.titlePushed = time.Now()
	snap := s.snapshotLocked()
	s.broadcastLocked(wire.Msg{Type: "snapshot", Snap: snap})
}

// armReflowLocked records panes whose size changed and (re)starts the settle
// timer. Merging the ids and resetting the timer make one drag produce one
// settle at its final size. The caller holds s.mu.
func (s *server) armReflowLocked(ids []string) {
	if len(ids) == 0 {
		return
	}
	if s.reflowWait == nil {
		s.reflowWait = make(map[string]bool, len(ids))
	}
	for _, id := range ids {
		s.reflowWait[id] = true
	}
	if s.reflowTimer == nil {
		s.reflowTimer = time.AfterFunc(s.settleWait(), s.settleReflow)
		return
	}
	s.reflowTimer.Reset(s.settleWait())
}

// stopReflowLocked cancels a pending settle and forgets the panes waiting on
// it. The caller holds s.mu.
func (s *server) stopReflowLocked() {
	if s.reflowTimer != nil {
		s.reflowTimer.Stop()
		s.reflowTimer = nil
	}
	s.reflowWait = nil
}

func (s *server) stopReflow() {
	s.mu.Lock()
	s.stopReflowLocked()
	s.mu.Unlock()
}

// settleReflow runs reflowSettle after the last size change. It asks every
// affected pane for its screen at the recorded size and broadcasts each
// answer, the same screen frame sendScreens sends. The requests run
// concurrently, so one pane that does not answer cannot hold the rest; a pane
// that fails is skipped.
func (s *server) settleReflow() {
	s.mu.Lock()
	wait := s.reflowWait
	s.stopReflowLocked()
	sizes := make(map[string][2]int, len(wait))
	for id := range wait {
		if ps := s.st.Panes[id]; ps != nil {
			sizes[id] = [2]int{ps.Cols, ps.Rows}
		}
	}
	st := s.st
	s.mu.Unlock()

	type answer struct {
		id string
		ps paneScreen
	}
	answers := make(chan answer, len(sizes))
	var wg sync.WaitGroup
	for id, sz := range sizes {
		wg.Add(1)
		go func(id string, cols, rows int) {
			defer wg.Done()
			m := wire.Msg{Type: "req", Action: "reflow", Cols: cols, Rows: rows}
			answers <- answer{id: id, ps: paneScreenRequest(st, id, m)}
		}(id, sz[0], sz[1])
	}
	go func() {
		wg.Wait()
		close(answers)
	}()
	for a := range answers {
		if !a.ps.ok {
			continue
		}
		s.mu.Lock()
		if pc := s.panes[a.id]; pc != nil {
			pc.alt, pc.mouse = a.ps.alt, a.ps.mouse
		}
		s.broadcastPictureLocked(wire.Msg{Type: "screen", Target: a.id, Seq: a.ps.seq, VTSnap: a.ps.snap})
		s.mu.Unlock()
	}
}

// syncSizes pushes each active-window pane's rectangle into its PTY and VT.
func (s *server) syncSizes() {
	s.mu.Lock()
	rects := s.paneRectsLocked()
	s.st.Cols, s.st.Rows = s.cols, s.rows
	var calls []func()
	var resized []string
	for id, r := range rects {
		pc := s.panes[id]
		ps := s.st.Panes[id]
		if ps == nil {
			continue
		}
		// A pane the sizing client claimed takes that size; every other pane
		// takes its layout rectangle, which is the cell grid the TUI draws.
		w, h := r.W, r.H
		if claim, ok := s.claims[id]; ok {
			w, h = claim.cols, claim.rows
		}
		if ps.Cols == w && ps.Rows == h {
			continue
		}
		// Every size change arms the settle, a height-only one included.
		// The resize frame alone takes the pane's grid to the new size, but
		// a client that is not the sizing client never resizes a terminal:
		// it learns a pane's size from a screen frame alone. A claim that
		// moves rows alone owes the other clients that picture, or their
		// per-pane VT keeps the old row count and a full-screen program
		// scrolls rows out of a grid that is too short. The settle is a
		// picture handshake, not a re-wrap: the resize re-wrapped.
		resized = append(resized, id)
		ps.Cols, ps.Rows = w, h
		calls = append(calls, func() {
			if pc != nil {
				if err := pc.send(wire.Msg{Action: "resize", Cols: w, Rows: h}); err != nil {
					// A resize is a pane event: it re-arms a wedged
					// pane's capped watcher.
					s.rearmPaneWatcher(id)
				}
			}
		})
	}
	s.armReflowLocked(resized)
	// The save holds the lock: st is mutated under it, so a marshal outside
	// it races a pane exit that deletes its state.
	_ = s.st.Save()
	s.mu.Unlock()
	for _, f := range calls {
		f()
	}
}
