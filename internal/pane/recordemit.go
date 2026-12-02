package pane

import "encoding/json"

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
