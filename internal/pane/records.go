package pane

import (
	"bytes"
	"encoding/json"
	"errors"
	"strconv"
)

// The record stream is a pane's content as ordered, self-describing records, so
// a client renders it at any width with the same records. The spec is
// changes/dm/pane-records in the plan store; these types are the wire form, and
// the recorder beside them stands on the VT the pane already runs and writes
// what leaves the grid.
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
