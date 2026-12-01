// Package viewer dials a dm session and subscribes to it as a viewer.
//
// A viewer is a subscription, not an attachment: it reads the session and never
// sizes it. The client sends the attach frame with wire.RoleViewer and no input
// rights, and then one request, record-sub, when its Config asked for records.
// It sends no keys, no pane size claim and no resize, so a session's size,
// layout and programs never move because a viewer is watching. New refuses to
// build anything else.
//
// The viewer holds the state lane (the snapshot, replaced by every snapshot
// frame). By default it also holds one internal/vt terminal per pane, fed by the
// pane lane: the screen frame that starts a pane, then its live bytes in order.
// In record mode the pane lane is the record stream instead, and the viewer keeps
// no terminal: a record names its own styling and needs no grid. The state lane owns a
// pane's grid size; the pane lane never resizes a terminal, so a screen the
// server refuses as stale cannot leave a pane at the old width. A caller reads
// a pane's screen through the viewer and owns no terminal.
//
// A close frame or a dropped socket is a reconnect, not an exit. The viewer
// dials again, attaches again and takes the fresh snapshot and screens the
// server sends. It backs off between attempts, caps them, and reports the
// reason it gave up.
package viewer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"

	"dm/internal/vt"
	"dm/internal/wire"
)

// Event types, as the viewer reports a session frame.
const (
	// EventSnapshot is the state lane: the whole session.
	EventSnapshot = "snapshot"
	// EventScreen is a pane's starting state, as its screen frame carried it.
	EventScreen = "screen"
	// EventBytes is live pane output after that screen, in order.
	EventBytes = "bytes"
	// EventExit is a pane that died.
	EventExit = "exit"
	// EventRecord is one record of a pane's record stream, carried verbatim as
	// the session sent it. It is the only pane lane a viewer that asked for
	// records receives.
	EventRecord = "record"
)

// recordSubID is the request id a viewer puts on its record subscription. The
// reply is checked by its action, so the number only has to be its own.
const recordSubID = 1

// ErrGaveUp reports a viewer that spent its attempts without a subscription.
var ErrGaveUp = errors.New("viewer gave up")

// Defaults for a Config that leaves them zero.
const (
	// DefaultMaxAttempts is the dial budget of a viewer.
	DefaultMaxAttempts = 5
	// DefaultBackoff is the wait before the first reconnect.
	DefaultBackoff = 200 * time.Millisecond
	// maxBackoff caps the doubling of Backoff, so a session that stays down is
	// reported in seconds, not minutes.
	maxBackoff = 2 * time.Second
)

// Event is one frame of the session stream, in the order the session sent it.
// Only the fields its Type names are set.
type Event struct {
	// Type is EventSnapshot, EventScreen, EventBytes or EventExit.
	Type string
	// Snap is the state lane a snapshot frame carried.
	Snap *wire.Snapshot
	// Pane is the pane a screen, bytes or exit frame belongs to.
	Pane string
	// Screen is the visible terminal state a screen frame carried.
	Screen *vt.Snapshot
	// Data is the live output a bytes frame carried.
	Data []byte
	// Rec is one record of a pane's record stream, as the session sent it. It
	// is the pane's own JSON object, so a consumer prints or decodes it whole.
	Rec json.RawMessage
}

// Config configures a Viewer.
type Config struct {
	// Dial opens one connection to the session server. Run calls it once per
	// attempt, so a reconnect dials again. It is required, and it must not
	// start a session: a viewer watches one that is already there.
	Dial func() (net.Conn, error)
	// OnEvent receives every frame in order, after the viewer's own state has
	// taken it. An error ends Run: a consumer that cannot take one frame
	// cannot take the next.
	OnEvent func(Event) error
	// MaxAttempts caps consecutive dials that do not land a subscription. Zero
	// is DefaultMaxAttempts.
	MaxAttempts int
	// Backoff is the wait before a reconnect. It doubles per failed attempt up
	// to a two second cap and resets when a subscription lands. Zero is
	// DefaultBackoff.
	Backoff time.Duration
	// Records asks the session for the record stream instead of the pane lane.
	// The viewer sends record-sub after its attach frame, and the session then
	// sends records alone: no screen and no bytes. A viewer in this mode keeps
	// no pane terminal, because the session sends it no cells.
	Records bool
	// RecordPane narrows a records subscription to one pane. Empty asks for the
	// whole session, which is what a reader that draws every pane wants. A
	// renderer that draws one pane names it, so the others arm no emitter.
	RecordPane string
}

// Viewer is one subscription to a session. Its state is replaced by the lanes
// as they arrive and is safe to read while Run is going.
type Viewer struct {
	dial        func() (net.Conn, error)
	onEvent     func(Event) error
	maxAttempts int
	backoff     time.Duration

	mu    sync.Mutex
	snap  *wire.Snapshot
	terms map[string]*vt.Term
	// records is the content mode the attach frame was paired with: the record
	// stream, or the pane lane. recordPane narrows that stream to one pane, and
	// is empty when the viewer takes the whole session.
	records    bool
	recordPane string
}

// New builds a viewer. It refuses a Config without a dialer, because a viewer
// without a connection has nothing to watch.
func New(cfg Config) (*Viewer, error) {
	if cfg.Dial == nil {
		return nil, errors.New("viewer: Config.Dial is required")
	}
	v := &Viewer{
		dial:        cfg.Dial,
		onEvent:     cfg.OnEvent,
		records:     cfg.Records,
		recordPane:  cfg.RecordPane,
		maxAttempts: cfg.MaxAttempts,
		backoff:     cfg.Backoff,
		terms:       map[string]*vt.Term{},
	}
	if v.maxAttempts <= 0 {
		v.maxAttempts = DefaultMaxAttempts
	}
	if v.backoff <= 0 {
		v.backoff = DefaultBackoff
	}
	return v, nil
}

// Run subscribes until ctx ends or the attempts run out. A connection that ends
// is a reconnect, so Run dials again and takes the fresh snapshot and screens.
// A refusal or an unknown stream version ends it at once, because the next
// attempt would meet the same answer.
func (v *Viewer) Run(ctx context.Context) error {
	var last error
	tries := 0
	delay := v.backoff
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		attached, err := v.subscribe(ctx)
		if cerr := ctx.Err(); cerr != nil {
			return cerr
		}
		var fatal *fatalError
		if errors.As(err, &fatal) {
			return fatal.err
		}
		if attached {
			// A live subscription landed: the next failure is a fresh streak.
			tries = 0
			delay = v.backoff
		} else {
			tries++
		}
		if err == nil {
			err = errors.New("the session closed the connection")
		}
		last = err
		if tries >= v.maxAttempts {
			return fmt.Errorf("%w after %d attempts: %w", ErrGaveUp, tries, last)
		}
		if !sleep(ctx, delay) {
			return ctx.Err()
		}
		delay = min(2*delay, maxBackoff)
	}
}

// subscribe holds one connection: it dials, sends the attach frame and reads
// the lanes until the connection ends. It reports whether a snapshot landed, so
// a dial that never attached counts as a failed attempt.
func (v *Viewer) subscribe(ctx context.Context) (bool, error) {
	conn, err := v.dial()
	if err != nil {
		return false, err
	}
	defer func() { _ = conn.Close() }()

	done := make(chan struct{})
	defer close(done)
	// A cancel closes the socket, so a read blocked on a quiet session returns
	// and Run can end.
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.Close()
		case <-done:
		}
	}()

	// The attach frame. No input rights: the role is read only.
	if err := wire.WriteMsg(conn, wire.Msg{Type: "attach", Role: wire.RoleViewer}); err != nil {
		return false, err
	}
	if v.records {
		// The lanes are one content mode: asking for records is what stops the
		// session sending this conn screens and bytes. A named pane asks for
		// that pane alone, so a renderer that draws one pane costs the other
		// panes no emitter.
		req := wire.Msg{Type: "req", Action: "record-sub", ID: recordSubID}
		if v.recordPane != "" {
			req.Target = v.recordPane
		}
		if err := wire.WriteMsg(conn, req); err != nil {
			return false, err
		}
	}
	attached := false
	for {
		m, err := wire.ReadMsg(conn)
		if err != nil {
			return attached, err
		}
		if err := v.frame(m); err != nil {
			return attached, err
		}
		if m.Type == "snapshot" {
			attached = true
		}
	}
}

// frame applies one frame and reports it. It returns a fatal error for a
// session this build cannot read.
func (v *Viewer) frame(m wire.Msg) error {
	switch m.Type {
	case "snapshot":
		if m.Snap == nil {
			return nil
		}
		if !wire.StreamVersionOK(m.Snap.Version) {
			return &fatalError{fmt.Errorf("stream version %d: this viewer speaks %d", m.Snap.Version, wire.StreamVersion)}
		}
		return v.snapshot(m.Snap)
	case "screen", "scrub":
		// A scrub is the repaired picture after a redaction toggle came back
		// on. It replaces the pane's screen the way a screen frame does.
		return v.screen(m)
	case "bytes":
		return v.bytes(m)
	case "record":
		// A record is the pane's own JSON object, so it travels untouched: a
		// consumer prints or decodes it without a copy of its shape.
		if len(m.Rec) == 0 {
			return nil
		}
		return v.emit(Event{Type: EventRecord, Pane: m.Target, Rec: m.Rec})
	case "exit":
		return v.emit(Event{Type: EventExit, Pane: m.Target})
	case "resp":
		// A viewer sends no request, so a reply is the session refusing the
		// attach. That refusal is not a connection that went away.
		if !m.OK && m.Error != "" {
			return &fatalError{errors.New(m.Error)}
		}
	}
	return nil
}

// snapshot replaces the state lane, sizes a pane's terminal only when the grid
// it reports moved, and drops the terminals of panes the session no longer
// lists. The size lives here, not in the picture: a picture the server refuses
// as stale would otherwise leave the pane drawing at the old width for good.
//
// The guard is not an optimisation of the grid call alone. A same-size grid
// resize reallocates every line, and a session snapshot arrives on every state
// change, so an unchanged grid is never touched: thirty panes would otherwise
// cost thirty reallocations per snapshot.
func (v *Viewer) snapshot(snap *wire.Snapshot) error {
	live := livePanes(snap)
	v.mu.Lock()
	v.snap = snap
	for _, p := range snap.Panes {
		if p.Shelf || p.Cols < 1 || p.Rows < 1 {
			continue
		}
		term := v.terms[p.ID]
		if term == nil {
			continue
		}
		if cols, rows := term.Grid().Size(); cols != p.Cols || rows != p.Rows {
			term.Grid().Resize(p.Cols, p.Rows)
		}
	}
	for id := range v.terms {
		if !live[id] {
			delete(v.terms, id)
		}
	}
	v.mu.Unlock()
	return v.emit(Event{Type: EventSnapshot, Snap: snap})
}

// screen restores a pane's starting state into its terminal. Bytes that arrived
// before the first screen started the terminal at the pane's grid from the
// state lane, and the screen replaces the contents whole. The grid size stays
// the state lane's: a picture taken before a claim is stale state, not a size
// the viewer should take.
func (v *Viewer) screen(m wire.Msg) error {
	if m.Target == "" || m.VTSnap == nil {
		return nil
	}
	v.mu.Lock()
	term := v.termLocked(m.Target)
	err := term.Restore(m.VTSnap)
	if cols, rows, ok := v.paneGridLocked(m.Target); ok {
		if c, r := term.Grid().Size(); c != cols || r != rows {
			term.Grid().Resize(cols, rows)
		}
	}
	v.mu.Unlock()
	if err != nil {
		// A snapshot this build cannot read leaves the pane's picture at the
		// last one it could. Another attempt reads the same bytes.
		return &fatalError{fmt.Errorf("pane %s screen: %w", m.Target, err)}
	}
	return v.emit(Event{Type: EventScreen, Pane: m.Target, Screen: m.VTSnap})
}

// bytes writes live pane output into the pane's terminal, in the order the
// session sent it. The terminal is made on first use, because bytes can reach a
// pane before its screen and no byte may be dropped waiting for one.
func (v *Viewer) bytes(m wire.Msg) error {
	if m.Target == "" || len(m.Data) == 0 {
		return nil
	}
	v.mu.Lock()
	term := v.termLocked(m.Target)
	term.Write(m.Data)
	// Place the last cluster now: a caller reading the pane cannot know when
	// the next byte arrives, and a screen one glyph behind is wrong. A
	// grapheme cluster split across two bytes frames then lands in two cells,
	// the ambiguity any flush at a chunk boundary has.
	term.Flush()
	v.mu.Unlock()
	return v.emit(Event{Type: EventBytes, Pane: m.Target, Data: m.Data})
}

// emit hands one frame to the consumer. It runs outside the state lock, so a
// consumer may read the viewer from its own callback.
func (v *Viewer) emit(ev Event) error {
	if v.onEvent == nil {
		return nil
	}
	if err := v.onEvent(ev); err != nil {
		return &fatalError{err}
	}
	return nil
}

// termLocked returns a pane's terminal, made on first use at the grid the state
// lane reports. A pane with no reported grid falls back to its rectangle, and
// an unknown pane to the conventional 80 by 24. The caller holds v.mu.
func (v *Viewer) termLocked(id string) *vt.Term {
	if term := v.terms[id]; term != nil {
		return term
	}
	cols, rows := 80, 24
	if c, r, ok := v.paneGridLocked(id); ok {
		cols, rows = c, r
	} else {
		for _, p := range v.panesLocked() {
			if p.ID == id && p.Rect.W > 0 && p.Rect.H > 0 {
				cols, rows = p.Rect.W, p.Rect.H
				break
			}
		}
	}
	term := vt.NewTerm(cols, rows)
	v.terms[id] = term
	return term
}

// paneGridLocked returns the grid the state lane reports for a pane. A shelved
// pane reports none: it has no window to draw it in. The caller holds v.mu.
func (v *Viewer) paneGridLocked(id string) (cols, rows int, ok bool) {
	for _, p := range v.panesLocked() {
		if p.ID != id || p.Shelf || p.Cols <= 0 || p.Rows <= 0 {
			continue
		}
		return p.Cols, p.Rows, true
	}
	return 0, 0, false
}

// panesLocked returns the panes the last snapshot lists. The caller holds v.mu.
func (v *Viewer) panesLocked() []wire.PaneInfo {
	if v.snap == nil {
		return nil
	}
	return v.snap.Panes
}

// livePanes is every pane id a snapshot lists: the active window's panes and
// the fleet behind it.
func livePanes(snap *wire.Snapshot) map[string]bool {
	ids := make(map[string]bool, len(snap.Panes)+len(snap.All))
	for _, p := range snap.Panes {
		ids[p.ID] = true
	}
	for _, p := range snap.All {
		ids[p.ID] = true
	}
	return ids
}

// Snapshot returns the last state snapshot, nil before the first one. The
// pointer is replaced by every snapshot frame and never written after, so a
// caller may keep it.
func (v *Viewer) Snapshot() *wire.Snapshot {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.snap
}

// PaneText returns a pane's visible screen as lines, top to bottom, with
// trailing blanks trimmed. It returns nil when no frame has reached the pane.
func (v *Viewer) PaneText(id string) []string {
	v.mu.Lock()
	defer v.mu.Unlock()
	term := v.terms[id]
	if term == nil {
		return nil
	}
	_, rows := term.Grid().Size()
	lines := make([]string, rows)
	for y := range lines {
		lines[y] = term.Grid().Text(y)
	}
	return lines
}

// PaneScreen returns a copy of a pane's visible terminal state, nil before the
// first frame for it. The copy is the caller's: reading it cannot move the
// viewer's terminal.
func (v *Viewer) PaneScreen(id string) *vt.Snapshot {
	v.mu.Lock()
	defer v.mu.Unlock()
	term := v.terms[id]
	if term == nil {
		return nil
	}
	return term.Snapshot()
}

// sleep waits out the delay and reports whether it slept the whole of it. A
// cancelled context cuts the wait.
func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// fatalError marks an error no retry can fix: a stream version this build does
// not speak, a refused attach, or a consumer that cannot take a frame.
type fatalError struct{ err error }

func (f *fatalError) Error() string { return f.err.Error() }

func (f *fatalError) Unwrap() error { return f.err }
