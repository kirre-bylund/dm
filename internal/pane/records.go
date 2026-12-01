package pane

import (
	"bytes"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"dm/internal/vt"
)

// The record stream is a pane's content as ordered, self-describing records, so
// a client renders it at any width with the same records. The spec is
// changes/dm/pane-records in the plan store; this file is the emitter, which
// stands beside the VT the pane already runs and writes what leaves the grid.
//
// Nothing here knows about the socket. A record is one JSON object, queued for
// whoever sends it: the lane unit puts them on the wire, and the tests read them
// off a real terminal with no conn in sight.

// RecordVersion is the wire version of every record. A client refuses another
// version, so a daemon and a renderer of different builds never misread each
// other.
const RecordVersion = 1

// Record type names, the value of every record's t field.
const (
	// RecStyles is the style table, appended to the client's table in order:
	// entry n of the table is span index n.
	RecStyles = "styles"
	// RecLines is the visible screen at subscribe time, many rows in one
	// record.
	RecLines = "lines"
	// RecLine is one line committed to the log.
	RecLine = "line"
	// RecUpdate replaces a line already in the log that was rewritten in
	// place.
	RecUpdate = "update"
	// RecCursor is the cursor, coalesced so a burst of moves costs one.
	RecCursor = "cursor"
	// RecMode is the modes a client draws by and encodes input from.
	RecMode = "mode"
	// RecScreen is the visible grid, cells only, while the alternate screen is
	// on.
	RecScreen = "screen"
	// RecDrop says content was not sent.
	RecDrop = "drop"
)

// The bounds. A record is bounded so a pathological program cannot wedge a
// subscriber, and a cut is always named by a record.
const (
	// maxRecordText bounds the text one line record carries, in bytes. A row
	// longer than this is split into continuation records with w "soft".
	maxRecordText = 4096
	// maxBurstText bounds the text a lines or screen record carries: one
	// screen of rows, its tail trimmed when it does not fit.
	maxBurstText = 32 << 10
	// maxStyleRun bounds the entries one styles record adds, so the table's
	// record is bounded like every other.
	maxStyleRun = 128
	// maxPendingRecords bounds what a caller may leave untaken. It is a stop on
	// a bug, not a working limit: a publish hands the emitter at most one read
	// chunk, the pane reads 32 KiB at a time, and a line costs at least a
	// newline, so one pass cannot build more than 16 KiB records. The bound
	// that shapes the stream is the subscriber's own queue, which evicts the
	// subscriber that cannot take it.
	maxPendingRecords = 1 << 15
)

// Wrap marks. A row the pty's width cut is soft: it continues the row above it
// and a renderer joins the two. Every other row is hard: it ends its line.
const (
	wrapSoft = "soft"
	wrapHard = "hard"
)

// RecordHead is what every record carries: the stream version, the record type
// and the pane's sequence number, which counts records.
type RecordHead struct {
	V   int    `json:"v"`
	T   string `json:"t"`
	Seq uint64 `json:"seq,omitempty"`
}

// StylesRecord is the pane's style table. The table spans the stream: a client
// accumulates the entries of every styles record it receives, so a busy pane
// does not repeat a hex colour per record.
type StylesRecord struct {
	RecordHead
	S []StyleEntry `json:"s"`
	// Reset is true on the first chunk of a table a subscriber is given in
	// full: a client that was already on the stream must forget the table it
	// accumulated, because the entries that follow start again at index 0.
	Reset bool `json:"reset,omitempty"`
}

// StyleEntry is one table entry. Fg and Bg are "#rrggbb" for a 24-bit colour,
// "pN" for palette colour N, and empty for the terminal default. A is the short
// attribute string the spec names: b bold, d dim, i italic, u underline, r
// reverse, s strike.
type StyleEntry struct {
	Fg string `json:"fg,omitempty"`
	Bg string `json:"bg,omitempty"`
	A  string `json:"a,omitempty"`
}

// Span is one run of a row: an index into the style table and its text. It
// encodes as [index, text], and as [index, text, {"l":link}] when the cells
// carry a hyperlink.
type Span struct {
	Index int
	Text  string
	Link  string
}

// MarshalJSON writes a span as the spec's array.
func (s Span) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('[')
	b.WriteString(strconv.Itoa(s.Index))
	b.WriteByte(',')
	text, err := json.Marshal(s.Text)
	if err != nil {
		return nil, err
	}
	b.Write(text)
	if s.Link != "" {
		link, err := json.Marshal(map[string]string{"l": s.Link})
		if err != nil {
			return nil, err
		}
		b.WriteByte(',')
		b.Write(link)
	}
	b.WriteByte(']')
	return b.Bytes(), nil
}

// UnmarshalJSON reads either span form.
func (s *Span) UnmarshalJSON(b []byte) error {
	var parts []json.RawMessage
	if err := json.Unmarshal(b, &parts); err != nil {
		return err
	}
	if len(parts) < 2 || len(parts) > 3 {
		return errors.New("pane: a span is [styleIndex, text] and an optional link")
	}
	var index int
	if err := json.Unmarshal(parts[0], &index); err != nil {
		return err
	}
	var text string
	if err := json.Unmarshal(parts[1], &text); err != nil {
		return err
	}
	*s = Span{Index: index, Text: text}
	if len(parts) == 3 {
		var link struct {
			L string `json:"l"`
		}
		if err := json.Unmarshal(parts[2], &link); err != nil {
			return err
		}
		s.Link = link.L
	}
	return nil
}

// LineBody is one row: its wrap mark and its spans.
type LineBody struct {
	// ID is the row's own identity in the stream, from the same counter as a
	// record's seq. Every row of a lines record carries one, because the record
	// holds many rows: an update names the row it replaces by this id, never by
	// the record's seq. A line record carries no id, because its own seq is the
	// identity of the one row it holds.
	ID uint64 `json:"id,omitempty"`
	W  string `json:"w"`
	S  []Span `json:"s"`
	// Cont marks a continuation: the record bound split the row, not the pty's
	// width. Such a record always carries w "soft", because a client must join
	// it to the record before it.
	Cont bool `json:"cont,omitempty"`
}

// LinesRecord is the visible screen at subscribe time. Start is the first row it
// covers, so row n of the record is row start+n of the pane. Each row carries its
// own id, and an update names the row it replaces by a line record's seq or by the
// id this record gave that row. Truncated is true when the bound cut the tail, and
// a drop record beside it names how many rows went.
type LinesRecord struct {
	RecordHead
	Start     int        `json:"start"`
	L         []LineBody `json:"l"`
	Truncated bool       `json:"truncated,omitempty"`
}

// LineRecord is one line committed to the log.
type LineRecord struct {
	RecordHead
	LineBody
}

// UpdateRecord replaces a line already in the log: the cursor returned to the
// column it started in and the same row was rewritten, as a spinner or a
// progress bar does. Of is the identity of the row it replaces: a line record's
// seq, or the id a lines record gave that row. The update has its own seq.
type UpdateRecord struct {
	RecordHead
	Of uint64 `json:"of"`
	S  []Span `json:"s"`
}

// CursorRecord is the cursor.
type CursorRecord struct {
	RecordHead
	Row   int    `json:"row"`
	Col   int    `json:"col"`
	Shape string `json:"shape"`
	On    bool   `json:"on"`
}

// ModeRecord is the modes a client needs: alternate screen entry and exit, the
// mouse and bracketed paste.
type ModeRecord struct {
	RecordHead
	Alt   bool `json:"alt"`
	Mouse bool `json:"mouse"`
	Paste bool `json:"paste"`
}

// ScreenRecord is the visible grid while a program holds the alternate screen.
// A program that rewrites cells in place has no line structure to give, so it
// gets cells: Cells is the positional picture, one row per line, each row
// trimmed of its trailing default blanks and blank rows kept so a row of the
// record is the row of the screen.
type ScreenRecord struct {
	RecordHead
	Cols int `json:"cols"`
	Rows int `json:"rows"`
	// Cells is the grid as text, a newline between rows, for a reader that
	// draws text. L is the same grid as spans, so a reader can paint the
	// colours a full-screen program chose: a pane on the alternate screen has
	// no line structure to give, and this is the only record that carries it.
	Cells     string   `json:"cells"`
	L         [][]Span `json:"l,omitempty"`
	Truncated bool     `json:"truncated,omitempty"`
}

// DropRecord says content was not sent, so a view can say so instead of showing
// a gap. Records is how many records the loss covers. The reasons are clear,
// reset, fill, reflow, resize, scrub and region for a change that threw rows
// away; scroll for rows a scroll down pushed off the bottom; history for a
// rewrite of a line the log already committed; bound for an in-place rewrite
// over the record bound; budget for a record or a queue cut to fit; and encode
// for a record that could not be written.
type DropRecord struct {
	RecordHead
	Reason  string `json:"reason"`
	Records int    `json:"records"`
}

// entry is the record that currently stands for one visible row of the primary
// screen, so a rewrite of the row knows which record it replaces.
type entry struct {
	of    uint64 // the seq of the record a rewrite replaces
	spans []Span // the text that record carries
	done  bool   // the line is committed: the log will not change it again
}

// cursorState is the cursor without its record envelope, so a move can be
// compared with the last one.
type cursorState struct {
	row, col int
	shape    string
	on       bool
}

// Recorder builds a pane's record stream from the VT the pane already runs. It
// taps the grid for the rows that leave and, after each publish, settles what
// the write did to the rest: the modes, the rows rewritten in place and the
// cursor.
//
// Records queue as encoded JSON until the caller takes them. The zero value is
// not usable; NewRecorder is.
type Recorder struct {
	term *vt.Term

	seq uint64
	// styles is every entry the table has ever held, so a span index means the
	// same thing for the life of the stream. added holds the entries no styles
	// record has carried yet.
	styles []StyleEntry
	index  map[StyleEntry]int
	added  []StyleEntry
	// announced is true once a styles record has carried the table. The first
	// one carries it whole, index 0 included, so a client that joins the stream
	// at its start knows every entry it will be told to draw.
	announced bool

	out [][]byte

	// entries mirrors the visible rows: the log's current record for each row,
	// nil for a row the log does not hold. It shifts with the grid.
	entries []*entry
	// attached says the grid's tap is this recorder. A second subscriber must
	// not clear the mirror a live stream is keeping.
	attached bool

	// The modes as the client last heard them.
	alt, mouse, paste bool

	// The coalesced heartbeat: the last cursor a record carried, whether a
	// newer one waits, and the last picture sent while the alternate screen was
	// on.
	cur        cursorState
	curSet     bool
	curPending bool
	frame      string
	frameCut   bool
	frameSet   bool
}

// NewRecorder returns a recorder for term, attached to its grid. A caller that
// hands a recorder to a pane still calls Attach when the first subscriber
// arrives: the pane, not this constructor, is where "a record subscriber exists"
// turns into a tap on the grid.
func NewRecorder(term *vt.Term) *Recorder {
	r := &Recorder{term: term, index: map[StyleEntry]int{}}
	// Index 0 is the default style: a span that names it asks for the client's
	// own colours.
	def := styleEntry(vt.DefaultStyle())
	r.styles = []StyleEntry{def}
	r.index[def] = 0
	term.Grid().SetTap(r)
	r.attached = true
	return r
}

// Attach puts the recorder on the grid. A recorder that is already attached is
// left alone, mirror included: a second subscriber joins the stream a live
// recorder is keeping, and clearing the mirror would repeat every visible row in
// the log. One that was detached has a stale mirror, so the next Sync reads the
// screen fresh.
func (r *Recorder) Attach() {
	if r == nil || r.attached {
		return
	}
	r.term.Grid().SetTap(r)
	r.attached = true
	r.entries = nil
}

// Detach takes the recorder off the grid: no tap runs, so a pane nobody watches
// for records does no record work. A recorder that is already off is unchanged.
// What the stream held is dropped, because a subscriber that arrives later
// starts from the visible screen and is told so by its first lines record.
func (r *Recorder) Detach() {
	if r == nil || !r.attached {
		return
	}
	r.term.Grid().SetTap(nil)
	r.attached = false
	r.entries = nil
	r.out = nil
}

// Take returns the records built since the last call, in order, and empties the
// queue. A caller that never takes leaves the queue to its bound, which then
// says so with a drop.
func (r *Recorder) Take() [][]byte {
	if r == nil {
		return nil
	}
	out := r.out
	r.out = nil
	return out
}

// Subscribe queues what a subscriber needs before the stream continues: the
// whole style table, the modes, the visible screen and the cursor.
func (r *Recorder) Subscribe() {
	if r == nil {
		return
	}
	r.emitTable()
	alt, mouse, paste := modeInfo(r.term.Grid().Modes())
	r.alt, r.mouse, r.paste = alt, mouse, paste
	r.emitMode(alt, mouse, paste)
	if alt {
		r.emitScreen(true)
	} else {
		r.emitLines()
	}
	// A subscriber that arrives draws the cursor now, not on the next
	// heartbeat, even when it sits where the last subscriber left it.
	r.curSet, r.curPending = false, false
	r.noteCursor()
	r.emitCursor()
}

// Sync settles what the write since the last call did: the tap has already
// queued the rows that left and the lines a feed committed, so this covers the
// modes, the rows rewritten in place and the cursor. The pane calls it after
// every publish, with the pane lock held.
func (r *Recorder) Sync() {
	if r == nil {
		return
	}
	r.syncMode()
	if !r.alt {
		r.syncRows()
	}
	r.noteCursor()
}

// Tick is the coalescing heartbeat: it queues the pending cursor and, while the
// alternate screen is on, the picture if it changed. The pane arms it on the
// same window it uses for pictures, so a burst costs one record of each.
func (r *Recorder) Tick() {
	if r == nil {
		return
	}
	r.emitCursor()
	if r.alt {
		r.emitScreen(false)
	}
}

// RowsOff implements vt.Tap: the rows a scroll moved off the top of the screen.
func (r *Recorder) RowsOff(rows []vt.OffRow) {
	if r == nil || r.onAlt() {
		return
	}
	r.fit()
	for i := range rows {
		if i >= len(r.entries) {
			break
		}
		r.settle(i, rows[i])
	}
	if len(rows) >= len(r.entries) {
		for i := range r.entries {
			r.entries[i] = nil
		}
		return
	}
	copy(r.entries, r.entries[len(rows):])
	for i := len(r.entries) - len(rows); i < len(r.entries); i++ {
		r.entries[i] = nil
	}
}

// RowsDown implements vt.Tap: a scroll down pushed rows off the bottom.
func (r *Recorder) RowsDown(n int) {
	if r == nil || r.onAlt() || n <= 0 {
		return
	}
	r.fit()
	if n > len(r.entries) {
		n = len(r.entries)
	}
	if n == 0 {
		return
	}
	// The rows that left at the bottom are gone from the screen and the log
	// cannot place the ones that entered above it; the drop says how many.
	r.emitDrop("scroll", n)
	copy(r.entries[n:], r.entries[:len(r.entries)-n])
	for i := 0; i < n; i++ {
		r.entries[i] = nil
	}
}

// RowCommit implements vt.Tap: a line feed left row y behind.
func (r *Recorder) RowCommit(y int, row vt.OffRow) {
	if r == nil || r.onAlt() {
		return
	}
	r.fit()
	if y < 0 || y >= len(r.entries) {
		return
	}
	spans := r.rowSpans(row.Cells)
	e := r.entries[y]
	switch {
	case len(spans) == 0:
		// A blank row commits nothing: there is no line to log.
		r.entries[y] = nil
	case e == nil:
		seq := r.emitLine(wrapWord(row.Wrapped), spans)
		r.entries[y] = &entry{of: seq, spans: spans, done: true}
	case e.done:
		// The log carries this line already, and a rewrite of a committed line
		// cannot be expressed in an append-only log.
		if !sameSpans(e.spans, spans) {
			r.emitDrop("history", 1)
			e.spans = spans
		}
	case !sameSpans(e.spans, spans):
		r.emitUpdate(e.of, spans)
		e.spans, e.done = spans, true
	default:
		e.done = true
	}
}

// ContentLost implements vt.Tap: a change threw rows away or rewrote them.
func (r *Recorder) ContentLost(reason string, rows int) {
	if r == nil || r.onAlt() {
		return
	}
	// Every row has to be read again: what the log holds no longer names what
	// the screen shows.
	r.entries = nil
	r.emitDrop(reason, rows)
}

// onAlt reports whether the alternate screen is visible. The tap reads the grid
// rather than the last mode record, because a program can enter and paint inside
// one chunk, before any record is built.
func (r *Recorder) onAlt() bool { return r.term.Grid().Modes().AltScreen }

// settle turns one row that left the grid into the record it needs: nothing
// when the log already carries it unchanged, an update when it changed while it
// was live, and a line when the log never saw it.
func (r *Recorder) settle(i int, row vt.OffRow) {
	spans := r.rowSpans(row.Cells)
	e := r.entries[i]
	switch {
	case e != nil && e.done:
		if !sameSpans(e.spans, spans) {
			r.emitDrop("history", 1)
		}
	case e == nil:
		if len(spans) == 0 {
			return
		}
		r.emitLine(wrapWord(row.Wrapped), spans)
	case !sameSpans(e.spans, spans):
		// The row changed while it was live, so the log's version of it is the
		// one an update replaces.
		r.emitUpdate(e.of, spans)
	}
	r.entries[i] = nil
}

// syncMode queues a mode record when the modes a client lives by changed, and
// the picture when the alternate screen took over.
func (r *Recorder) syncMode() {
	alt, mouse, paste := modeInfo(r.term.Grid().Modes())
	if alt == r.alt && mouse == r.mouse && paste == r.paste {
		return
	}
	entered := alt && !r.alt
	r.alt, r.mouse, r.paste = alt, mouse, paste
	r.emitMode(alt, mouse, paste)
	if entered {
		// A program on the alternate screen has cells, not lines: the mode
		// record says why the frames change shape, and the picture follows it.
		r.emitScreen(true)
	}
}

// syncRows queues the records for the rows the log's mirror disagrees with.
func (r *Recorder) syncRows() {
	r.fit()
	g := r.term.Grid()
	_, rows := g.Size()
	history := 0
	for y := 0; y < rows; y++ {
		spans := r.spansOf(y)
		e := r.entries[y]
		switch {
		case e != nil && e.done:
			// The line is committed. A rewrite of one cannot be expressed in an
			// append-only log, so the log keeps what the line was; the drop says
			// that content the screen shows is not in it.
			if !sameSpans(e.spans, spans) {
				history++
				e.spans = spans
			}
		case e == nil:
			if len(spans) == 0 {
				continue
			}
			seq := r.emitLine(wrapWord(g.LineWrapped(y)), spans)
			r.entries[y] = &entry{of: seq, spans: spans}
		case !sameSpans(e.spans, spans):
			r.emitUpdate(e.of, spans)
			e.spans = spans
		}
	}
	if history > 0 {
		r.emitDrop("history", history)
	}
}

// noteCursor records the cursor for the next heartbeat, so a burst of moves
// inside one window costs one record.
func (r *Recorder) noteCursor() {
	c := r.term.Grid().Cursor()
	want := cursorState{row: c.Y, col: c.X, shape: cursorShape(r.term.CursorStyle()), on: c.Visible}
	if r.curSet && want == r.cur {
		return
	}
	r.cur, r.curSet, r.curPending = want, true, true
}

// emitCursor queues the pending cursor, if one waits.
func (r *Recorder) emitCursor() {
	if !r.curPending {
		return
	}
	r.curPending = false
	r.flushStyles()
	r.push(&CursorRecord{
		RecordHead: r.head(RecCursor),
		Row:        r.cur.row, Col: r.cur.col, Shape: r.cur.shape, On: r.cur.on,
	})
}

// emitMode queues one mode record.
func (r *Recorder) emitMode(alt, mouse, paste bool) {
	r.flushStyles()
	r.push(&ModeRecord{RecordHead: r.head(RecMode), Alt: alt, Mouse: mouse, Paste: paste})
}

// emitLines queues the visible screen as one record, so a fresh client has the
// screen without waiting for the next scroll. Trailing blank rows are trimmed,
// and a record over the burst bound drops its tail and says so.
func (r *Recorder) emitLines() {
	r.fit()
	g := r.term.Grid()
	_, rows := g.Size()
	// The spans are built first, so the styles record that a span needs goes out
	// before the record that names it.
	spans := make([][]Span, rows)
	last := -1
	for y := 0; y < rows; y++ {
		spans[y] = r.spansOf(y)
		if len(spans[y]) > 0 {
			last = y
		}
	}
	bodies := make([]LineBody, 0, last+1)
	room := maxBurstText
	cut := 0
	for y := 0; y <= last; y++ {
		cost := spanText(spans[y])
		if cost > room {
			cut = last - y + 1
			break
		}
		room -= cost
		bodies = append(bodies, LineBody{W: wrapWord(g.LineWrapped(y)), S: nonNil(spans[y])})
	}
	r.flushStyles()
	// Every row takes its own id from the stream's counter, so an update names
	// one row and never a record that holds many.
	for i := range bodies {
		bodies[i].ID = r.next()
	}
	r.push(&LinesRecord{RecordHead: r.head(RecLines), Start: 0, L: bodies, Truncated: cut > 0})
	for y := range bodies {
		r.entries[y] = &entry{of: bodies[y].ID, spans: bodies[y].S}
	}
	if cut > 0 {
		r.emitDrop("budget", cut)
	}
}

// emitScreen queues the visible grid as cells, while the alternate screen is on.
// A picture that did not change is not sent again unless force says so.
func (r *Recorder) emitScreen(force bool) {
	g := r.term.Grid()
	cols, rows := g.Size()
	lines := make([]string, rows)
	runs := make([][]Span, rows)
	last := -1
	for y := 0; y < rows; y++ {
		if t := g.Text(y); t != "" {
			lines[y] = t
			last = y
		}
	}
	for y := 0; y <= last; y++ {
		runs[y] = r.rowSpans(g.Row(y))
	}
	cells, cut := joinRows(lines[:last+1])
	// Two frames can share their text and differ in colour, so the runs are
	// part of what decides a repaint.
	runs = runs[:last+1]
	key := cells
	if len(runs) > 0 {
		if b, err := json.Marshal(runs); err == nil {
			key += string(b)
		}
	}
	if !force && r.frameSet && key == r.frame && cut == r.frameCut {
		return
	}
	r.frame, r.frameCut, r.frameSet = key, cut, true
	r.flushStyles()
	r.push(&ScreenRecord{RecordHead: r.head(RecScreen), Cols: cols, Rows: rows, Cells: cells, L: runs, Truncated: cut})
	if cut {
		r.emitDrop("budget", 1)
	}
}

// emitLine queues one line of the log and returns the seq of its first record.
// A row longer than the record bound is split into continuation records with w
// "soft", so a pathological program cannot wedge a subscriber: every record
// stays under the bound and every continuation is marked. A split row's identity
// is its first record, which is the record an update replaces.
func (r *Recorder) emitLine(w string, spans []Span) uint64 {
	r.flushStyles()
	first := uint64(0)
	for len(spans) > 0 {
		chunk, rest := cutSpans(spans, maxRecordText)
		head := r.head(RecLine)
		if first == 0 {
			first = head.Seq
		}
		r.push(&LineRecord{
			RecordHead: head,
			LineBody:   LineBody{W: w, S: nonNil(chunk), Cont: head.Seq != first},
		})
		if len(rest) > 0 {
			w = wrapSoft
		}
		spans = rest
	}
	return first
}

// emitUpdate queues a row rewritten in place, replacing the record of names.
func (r *Recorder) emitUpdate(of uint64, spans []Span) {
	r.flushStyles()
	kept, rest := cutSpans(spans, maxRecordText)
	r.push(&UpdateRecord{RecordHead: r.head(RecUpdate), Of: of, S: nonNil(kept)})
	if len(rest) > 0 {
		// An in-place rewrite has no continuation form, so the tail of a row
		// over the bound is dropped, and said so.
		r.emitDrop("bound", len(rest))
	}
}

// emitDrop queues one drop record.
func (r *Recorder) emitDrop(reason string, records int) {
	if records < 1 {
		records = 1
	}
	r.push(&DropRecord{RecordHead: r.head(RecDrop), Reason: reason, Records: records})
}

// next takes one number from the stream's counter.
func (r *Recorder) next() uint64 {
	r.seq++
	return r.seq
}

// head numbers one record.
func (r *Recorder) head(t string) RecordHead {
	return RecordHead{V: RecordVersion, T: t, Seq: r.next()}
}

// push encodes one record and queues it. A queue nobody takes is bounded, and
// the bound is said out loud rather than swallowed.
func (r *Recorder) push(rec any) {
	b, err := json.Marshal(rec)
	if err != nil {
		// The record types are plain JSON, so this cannot happen; a record that
		// still fails to encode must not vanish.
		b = []byte(`{"v":1,"t":"drop","reason":"encode","records":1}`)
	}
	if len(r.out) >= maxPendingRecords {
		n := len(r.out)
		r.out = r.out[:0]
		head := r.head(RecDrop)
		d, _ := json.Marshal(&DropRecord{RecordHead: head, Reason: "budget", Records: n})
		r.out = append(r.out, d)
	}
	r.out = append(r.out, b)
}

// emitTable queues the whole table, for a subscriber that arrives after the
// stream began, and clears what was pending because it is now sent.
func (r *Recorder) emitTable() {
	for i := 0; i < len(r.styles); i += maxStyleRun {
		end := min(i+maxStyleRun, len(r.styles))
		reset := i == 0
		r.out = append(r.out, marshalStyles(r.head(RecStyles), r.styles[i:end], reset))
	}
	r.added = nil
	r.announced = true
}

// flushStyles queues the entries new spans added since the last styles record,
// so a client never meets an index it has not been given. The first record
// carries the whole table, so index 0 is declared and not assumed.
func (r *Recorder) flushStyles() {
	if !r.announced {
		r.emitTable()
		return
	}
	for len(r.added) > 0 {
		end := min(maxStyleRun, len(r.added))
		head := r.head(RecStyles)
		r.out = append(r.out, marshalStyles(head, r.added[:end], false))
		r.added = r.added[end:]
	}
}

// marshalStyles encodes one styles record. The table is plain JSON, so the error
// is impossible and only the caller's queue order matters.
func marshalStyles(head RecordHead, entries []StyleEntry, reset bool) []byte {
	b, err := json.Marshal(&StylesRecord{RecordHead: head, S: entries, Reset: reset})
	if err != nil {
		return []byte(`{"v":1,"t":"drop","reason":"encode","records":1}`)
	}
	return b
}

// styleIndex returns the table index of one style, adding it to the table when
// it is new.
func (r *Recorder) styleIndex(st vt.Style) int {
	e := styleEntry(st)
	if i, ok := r.index[e]; ok {
		return i
	}
	i := len(r.styles)
	r.styles = append(r.styles, e)
	r.index[e] = i
	r.added = append(r.added, e)
	return i
}

// spansOf renders row y of the primary screen as spans.
func (r *Recorder) spansOf(y int) []Span {
	return r.rowSpans(r.term.Grid().Row(y))
}

// rowSpans renders one row of slots as spans: runs of one style and one link,
// with the trailing default blanks trimmed, because a row ends where its content
// ends.
func (r *Recorder) rowSpans(row []vt.Cell) []Span {
	end := len(row)
	for end > 0 && plainBlank(row[end-1]) {
		end--
	}
	var spans []Span
	for x := 0; x < end; {
		c := row[x]
		if c.IsContinuation() {
			x++
			continue
		}
		index := r.styleIndex(c.Style)
		if n := len(spans); n > 0 && spans[n-1].Index == index && spans[n-1].Link == c.Link {
			spans[n-1].Text += c.Content
		} else {
			spans = append(spans, Span{Index: index, Text: c.Content, Link: c.Link})
		}
		if w := int(c.Width); w > 0 {
			x += w
		} else {
			x++
		}
	}
	return spans
}

// fit sizes the log's mirror to the grid's rows. Rows the grid gained are rows
// the log does not hold.
func (r *Recorder) fit() {
	_, rows := r.term.Grid().Size()
	if len(r.entries) == rows {
		return
	}
	if len(r.entries) > rows {
		r.entries = r.entries[:rows]
		return
	}
	for len(r.entries) < rows {
		r.entries = append(r.entries, nil)
	}
}

// wrapWord is the record's wrap mark for a row.
func wrapWord(wrapped bool) string {
	if wrapped {
		return wrapSoft
	}
	return wrapHard
}

// plainBlank reports whether c paints nothing, so a row's tail can be trimmed
// there. A blank in a style or with a link paints something and stays.
func plainBlank(c vt.Cell) bool {
	return c.IsBlank() && c.Style == vt.DefaultStyle() && c.Link == ""
}

// sameSpans reports whether two rendered rows carry the same text.
func sameSpans(a, b []Span) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// nonNil makes an empty span list encode as [] and not null, so a client reads
// one shape for a row with no content.
func nonNil(spans []Span) []Span {
	if spans == nil {
		return []Span{}
	}
	return spans
}

// spanText is the text a row of spans costs a record.
func spanText(spans []Span) int {
	n := 0
	for _, s := range spans {
		n += len(s.Text)
	}
	return n
}

// cutSpans splits spans into the prefix that fits max bytes of text and the
// rest. A single span over the bound is cut at a cluster boundary, so a record
// never splits a cluster.
func cutSpans(spans []Span, max int) ([]Span, []Span) {
	n := 0
	for i, s := range spans {
		if n+len(s.Text) > max {
			if i == 0 {
				head, tail := cutText(s.Text, max)
				first := []Span{{Index: s.Index, Text: head, Link: s.Link}}
				if tail == "" {
					return first, spans[1:]
				}
				rest := append([]Span{{Index: s.Index, Text: tail, Link: s.Link}}, spans[1:]...)
				return first, rest
			}
			return spans[:i], spans[i:]
		}
		n += len(s.Text)
	}
	return spans, nil
}

// cutText splits s at the last cluster boundary at or below max bytes.
func cutText(s string, max int) (string, string) {
	if len(s) <= max {
		return s, ""
	}
	cut := 0
	for cut < len(s) {
		cluster, _ := vt.FirstCluster(s[cut:])
		if len(cluster) == 0 || cut+len(cluster) > max {
			break
		}
		cut += len(cluster)
	}
	return s[:cut], s[cut:]
}

// joinRows joins the picture's rows with newlines, cutting it to the burst bound
// at a row boundary and reporting the cut.
func joinRows(rows []string) (string, bool) {
	if len(rows) == 0 {
		return "", false
	}
	room := maxBurstText
	for i, row := range rows {
		if len(row)+1 > room {
			if i == 0 {
				head, _ := cutText(row, maxBurstText)
				return head, true
			}
			return strings.Join(rows[:i], "\n"), true
		}
		room -= len(row) + 1
	}
	return strings.Join(rows, "\n"), false
}

// styleEntry is the table's form of one style.
func styleEntry(st vt.Style) StyleEntry {
	return StyleEntry{Fg: colourName(st.Fg), Bg: colourName(st.Bg), A: attrLetters(st.Attrs, st.Underline)}
}

// colourName names one colour: "#rrggbb" for a 24-bit colour, "pN" for a palette
// index, and empty for the terminal default. A palette index is not a hex value
// here: the client's palette is the renderer's, and the index is what it needs.
func colourName(c vt.Color) string {
	switch c.Kind {
	case vt.ColorPalette:
		return "p" + strconv.Itoa(int(c.Index))
	case vt.ColorRGB:
		return "#" + hexByte(c.R) + hexByte(c.G) + hexByte(c.B)
	}
	return ""
}

// hexByte writes one byte as two lowercase hex digits.
func hexByte(b uint8) string {
	const digits = "0123456789abcdef"
	return string([]byte{digits[b>>4], digits[b&0x0f]})
}

// attrLetters is the short attribute string the spec names: b bold, d dim, i
// italic, u underline, r reverse, s strike.
func attrLetters(attrs uint8, underline vt.UnderlineStyle) string {
	var b strings.Builder
	if attrs&vt.Bold != 0 {
		b.WriteByte('b')
	}
	if attrs&vt.Faint != 0 {
		b.WriteByte('d')
	}
	if attrs&vt.Italic != 0 {
		b.WriteByte('i')
	}
	if underline != vt.UnderlineNone {
		b.WriteByte('u')
	}
	if attrs&vt.Reverse != 0 {
		b.WriteByte('r')
	}
	if attrs&vt.Strikethrough != 0 {
		b.WriteByte('s')
	}
	return b.String()
}

// cursorShape names the DECSCUSR shape a client draws.
func cursorShape(style int) string {
	switch style {
	case 3, 4:
		return "underline"
	case 5, 6:
		return "bar"
	}
	return "block"
}
