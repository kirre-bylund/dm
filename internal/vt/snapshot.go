package vt

// This file owns the snapshot's wire shape: the versioned structs a client and
// a daemon exchange, and the checks a restore makes before it trusts one.

import (
	"encoding/json"
	"errors"
	"fmt"
)

// SnapshotVersion is the wire version of Snapshot. A snapshot of another
// version is refused, so a client and a daemon of different builds never
// misread each other's state.
const SnapshotVersion = 1

var (
	// ErrSnapshotVersion reports a snapshot the receiver cannot decode.
	ErrSnapshotVersion = errors.New("vt: unsupported snapshot version")
	// ErrSnapshotShape reports a snapshot whose grid does not match its size.
	ErrSnapshotShape = errors.New("vt: malformed snapshot")
)

// Snapshot is the visible state of a terminal: the grid, the cursor, the
// modes, the scroll region, the tab stops, the saved cursors, the charset, and
// the parser's pending state. It is the state an ANSI replay cannot express.
//
// The hidden alternate screen is not carried. A snapshot of a terminal on the
// alternate screen restores a blank primary screen, which is what the spec's
// visible-screen-only rule settles.
type Snapshot struct {
	Version    int              `json:"v"`
	Cols       int              `json:"cw"`
	Rows       int              `json:"ch"`
	Lines      []SnapshotRow    `json:"l"`
	Cursor     SnapshotCursor   `json:"c"`
	Modes      Modes            `json:"m"`
	Scroll     SnapshotScroll   `json:"r"`
	Tabs       []int            `json:"t,omitempty"`
	Saved      [2]SnapshotSaved `json:"s"`
	Charset    SnapshotCharset  `json:"h,omitzero"`
	Parser     SnapshotParser   `json:"p,omitzero"`
	State      SnapshotState    `json:"x"`
	Styles     []SnapshotStyle  `json:"y,omitempty"`
	SavedModes map[int]bool     `json:"sm,omitempty"`
}

// SnapshotRow is one row of the visible grid. A row with no cells and no wrap
// mark encodes as JSON null, because most rows are blank.
type SnapshotRow struct {
	Cells   []SnapshotCell `json:"c,omitempty"`
	Wrapped bool           `json:"w,omitempty"`
}

// MarshalJSON writes an empty row as null.
func (r SnapshotRow) MarshalJSON() ([]byte, error) {
	if len(r.Cells) == 0 && !r.Wrapped {
		return []byte("null"), nil
	}
	type row SnapshotRow
	return json.Marshal(row(r))
}

// SnapshotCursor is the cursor and its pending wrap.
type SnapshotCursor struct {
	X        int  `json:"x"`
	Y        int  `json:"y"`
	Visible  bool `json:"v,omitempty"`
	WrapNext bool `json:"w,omitempty"`
}

// SnapshotScroll is the scroll region.
type SnapshotScroll struct {
	Top    int `json:"t"`
	Bottom int `json:"b"`
	Left   int `json:"l"`
	Right  int `json:"r"`
}

// SnapshotCharset is the G0/G1 designation and the active GL. The zero value
// is ASCII in G0 and G1 with G0 active, so a default charset encodes as {}.
type SnapshotCharset struct {
	G0 CharsetSet `json:"0,omitempty"`
	G1 CharsetSet `json:"1,omitempty"`
	GL int        `json:"l,omitempty"`
}

// SnapshotSaved is one DECSC slot. The cursor, style, charset, origin mode and
// protection survive, because DECRC restores all of them.
type SnapshotSaved struct {
	Cursor     SnapshotCursor  `json:"c"`
	Style      SnapshotStyle   `json:"s,omitzero"`
	Charset    SnapshotCharset `json:"h,omitzero"`
	Origin     bool            `json:"o,omitempty"`
	Protection uint8           `json:"p,omitempty"`
}

// SnapshotParser is the byte state machine's pending state. A sequence, a
// cluster or a rune split across a chunk boundary resumes exactly where it
// stopped.
type SnapshotParser struct {
	State       parserState `json:"s,omitempty"`
	Cluster     []byte      `json:"c,omitempty"`
	Pending     []byte      `json:"p,omitempty"`
	Esc         []byte      `json:"e,omitempty"`
	Seq         []byte      `json:"q,omitempty"`
	Str         []byte      `json:"t,omitempty"`
	CharsetSlot byte        `json:"d,omitempty"`
	// StrStart is the stream offset where the OSC or DCS in flight began, so
	// a mark that lands after a restore names its introducer.
	StrStart int64 `json:"ss,omitempty"`
}

// SnapshotState is the terminal state outside the grid: the pen, protection,
// the conformance level and the OSC state. It carries what a report or a later
// write depends on, so a restore is not a screen copy that answers differently.
type SnapshotState struct {
	Style         SnapshotStyle  `json:"s,omitzero"`
	Protection    uint8          `json:"p,omitempty"`
	Level         int            `json:"l,omitempty"`
	IconTitle     string         `json:"i,omitempty"`
	WindowTitle   string         `json:"w,omitempty"`
	Link          string         `json:"k,omitempty"`
	Clipboard     string         `json:"cb,omitempty"`
	Status        string         `json:"st,omitempty"`
	Colors        map[int]uint32 `json:"col,omitempty"`
	CursorStyle   int            `json:"cs,omitempty"`
	ScreenLines   int            `json:"sl,omitempty"`
	StatusType    int            `json:"stt,omitempty"`
	ActiveStatus  int            `json:"as,omitempty"`
	ChangeExtent  int            `json:"ce,omitempty"`
	LocalFuncs    int            `json:"lf,omitempty"`
	LocalKeys     int            `json:"lk,omitempty"`
	ModifierKeys  int            `json:"mk,omitempty"`
	LinesPerPage  int            `json:"lp,omitempty"`
	SevenBit      int            `json:"sb"`
	DecModeState  map[int]bool   `json:"dm,omitempty"`
	AnsiModeState map[int]bool   `json:"am,omitempty"`
	// The OSC 133 marks, all stream byte offsets, and the stream position
	// they compare against. Without them a restore drops every mark and the
	// yank anchor reads a different coordinate space.
	Mark       string `json:"mrk,omitempty"`
	PromptPos  int64  `json:"pp,omitempty"`
	PromptSet  bool   `json:"ps,omitempty"`
	StartPos   int64  `json:"sp,omitempty"`
	StartSet   bool   `json:"ss,omitempty"`
	EndPos     int64  `json:"ep,omitempty"`
	EndSet     bool   `json:"es,omitempty"`
	EndCode    int    `json:"ec,omitempty"`
	EndCodeSet bool   `json:"ecs,omitempty"`
	// The most recent D mark that carried an exit status. A bare D after it
	// must not cost a wait the code the command reported.
	CodedEndPos  int64 `json:"cep,omitempty"`
	CodedEndCode int   `json:"cec,omitempty"`
	CodedEndSet  bool  `json:"ces,omitempty"`
	StreamPos    int64 `json:"o,omitempty"`
}

// SnapshotStyle is the compact wire form of Style. The zero value is the
// default style, so a default cell carries no style at all.
type SnapshotStyle struct {
	Fg             uint32         `json:"f,omitempty"`
	Bg             uint32         `json:"b,omitempty"`
	UnderlineColor uint32         `json:"u,omitempty"`
	Underline      UnderlineStyle `json:"l,omitempty"`
	Attrs          uint8          `json:"a,omitempty"`
}

// SnapshotCell is one slot of a row. Style indexes Snapshot.Styles, where
// index 0 is the default style, so a screen that repeats one style carries it
// once. A normal-width cell of default style encodes as a JSON string; a blank
// one encodes as "". Anything else encodes as an object. A continuation slot
// of a wide cell encodes as {"k":true}.
type SnapshotCell struct {
	Text         string
	Width        int8
	Style        uint16
	Link         string
	Protected    bool
	ISOProtected bool
}

// snapshotCellJSON is the object form of SnapshotCell.
type snapshotCellJSON struct {
	Text  string `json:"c,omitempty"`
	Wide  bool   `json:"w,omitempty"`
	Cont  bool   `json:"k,omitempty"`
	Style uint16 `json:"s,omitempty"`
	Link  string `json:"l,omitempty"`
	Prot  uint8  `json:"p,omitempty"`
}

// Encode returns the snapshot as JSON.
func (s *Snapshot) Encode() ([]byte, error) {
	return json.Marshal(s)
}

// DecodeSnapshot parses a JSON snapshot and refuses another version.
func DecodeSnapshot(b []byte) (*Snapshot, error) {
	var s Snapshot
	if err := json.Unmarshal(b, &s); err != nil {
		return nil, err
	}
	if s.Version != SnapshotVersion {
		return nil, fmt.Errorf("%w: got %d, want %d", ErrSnapshotVersion, s.Version, SnapshotVersion)
	}
	return &s, nil
}

// validate checks the shape a restore relies on.
func (s *Snapshot) validate() error {
	if s.Version != SnapshotVersion {
		return fmt.Errorf("%w: got %d, want %d", ErrSnapshotVersion, s.Version, SnapshotVersion)
	}
	if s.Cols < 1 || s.Rows < 1 {
		return fmt.Errorf("%w: grid is %dx%d", ErrSnapshotShape, s.Cols, s.Rows)
	}
	if len(s.Lines) != s.Rows {
		return fmt.Errorf("%w: %d rows for height %d", ErrSnapshotShape, len(s.Lines), s.Rows)
	}
	for y, row := range s.Lines {
		if len(row.Cells) > s.Cols {
			return fmt.Errorf("%w: row %d has %d cells for width %d", ErrSnapshotShape, y, len(row.Cells), s.Cols)
		}
		for x, c := range row.Cells {
			if int(c.Style) >= len(s.Styles) && c.Style != 0 {
				return fmt.Errorf("%w: row %d cell %d style %d of %d", ErrSnapshotShape, y, x, c.Style, len(s.Styles))
			}
		}
	}
	if s.Parser.State > stateCharset {
		return fmt.Errorf("%w: parser state %d", ErrSnapshotShape, s.Parser.State)
	}
	return nil
}
