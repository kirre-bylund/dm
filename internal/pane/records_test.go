package pane

import (
	"encoding/json"
	"strings"
	"testing"

	"dm/internal/vt"
)

// These tests drive the emitter on a real terminal parser and no socket: the
// pane's recorder is the only subject, so what a test proves about it is what
// the pane will publish.

// recWrite feeds bytes to the terminal and settles the emitter the way the pane
// does, one publish at a time.
func recWrite(t *testing.T, term *vt.Term, rec *Recorder, s string) {
	t.Helper()
	term.Write([]byte(s))
	// The pane flushes the parser's pending cluster on its quiet timer; a test
	// flushes it now, so no test depends on a timer.
	term.Flush()
	rec.Sync()
}

// recTake drains the emitter and decodes each record as one JSON object.
func recTake(t *testing.T, rec *Recorder) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, b := range rec.Take() {
		var m map[string]any
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatalf("decode %s: %v", b, err)
		}
		if v, _ := m["v"].(float64); int(v) != RecordVersion {
			t.Fatalf("record %s carries version %v, want %d", b, m["v"], RecordVersion)
		}
		out = append(out, m)
	}
	return out
}

// recWhere keeps the records of one type and drops the rest.
func recWhere(recs []map[string]any, typ string) []map[string]any {
	var out []map[string]any
	for _, r := range recs {
		if r["t"] == typ {
			out = append(out, r)
		}
	}
	return out
}

// recSeq reads a record's sequence number.
func recSeq(t *testing.T, r map[string]any) uint64 {
	t.Helper()
	v, ok := r["seq"].(float64)
	if !ok {
		t.Fatalf("record %v carries no seq", r)
	}
	return uint64(v)
}

// recSpans reads the spans of a line, update or lines body.
func recSpans(t *testing.T, r map[string]any) []any {
	t.Helper()
	raw, ok := r["s"].([]any)
	if !ok {
		t.Fatalf("record %v carries no spans", r)
	}
	return raw
}

// recText is the text a line, update or lines body carries.
func recText(t *testing.T, r map[string]any) string {
	t.Helper()
	var b strings.Builder
	for _, span := range recSpans(t, r) {
		parts, ok := span.([]any)
		if !ok || len(parts) < 2 {
			t.Fatalf("span %v is not [styleIndex, text]", span)
		}
		text, ok := parts[1].(string)
		if !ok {
			t.Fatalf("span %v carries no text", span)
		}
		b.WriteString(text)
	}
	return b.String()
}

// recLog folds the stream into the lines a client would show: a line record
// appends, the rows of a lines record append in order under their own ids, and an
// update replaces the row its of names.
func recLog(t *testing.T, recs []map[string]any) []string {
	t.Helper()
	var lines []string
	at := map[uint64]int{}
	for _, r := range recs {
		switch r["t"] {
		case RecLines:
			bodies, _ := r["l"].([]any)
			for _, raw := range bodies {
				body, _ := raw.(map[string]any)
				id, ok := body["id"].(float64)
				if !ok {
					t.Fatalf("a lines row carries no id: %v", body)
				}
				at[uint64(id)] = len(lines)
				lines = append(lines, recText(t, body))
			}
		case RecLine:
			at[recSeq(t, r)] = len(lines)
			lines = append(lines, recText(t, r))
		case RecUpdate:
			of, ok := r["of"].(float64)
			if !ok {
				t.Fatalf("update %v names no line", r)
			}
			i, ok := at[uint64(of)]
			if !ok {
				t.Fatalf("update names %v, which the log never carried", r["of"])
			}
			lines[i] = recText(t, r)
		}
	}
	return lines
}

// TestRecordsReproduceTheVisibleRows proves the log's tail is the screen, row
// for row, for an ordinary shell transcript: the lines a client builds from the
// stream are the rows the pty's grid holds.
func TestRecordsReproduceTheVisibleRows(t *testing.T) {
	term := vt.NewTerm(20, 6)
	rec := NewRecorder(term)

	recWrite(t, term, rec, "$ echo one\r\n")
	recWrite(t, term, rec, "one\r\n")
	recWrite(t, term, rec, "$ echo two\r\n")
	recWrite(t, term, rec, "two\r\n")
	recWrite(t, term, rec, "$ echo three\r\n")
	recWrite(t, term, rec, "three\r\n")
	recWrite(t, term, rec, "$ ")

	lines := recLog(t, recTake(t, rec))
	g := term.Grid()
	_, rows := g.Size()
	last := -1
	for y := 0; y < rows; y++ {
		if g.Text(y) != "" {
			last = y
		}
	}
	if last < 0 {
		t.Fatal("the transcript left no visible row")
	}
	want := last + 1
	if len(lines) < want {
		t.Fatalf("the log carries %d lines %q, the screen shows %d rows", len(lines), lines, want)
	}
	tail := lines[len(lines)-want:]
	for y := 0; y < want; y++ {
		if tail[y] != g.Text(y) {
			t.Errorf("row %d is %q on the screen and %q in the log", y, g.Text(y), tail[y])
		}
	}

	// The visible screen at subscribe time is one record, and it carries the
	// same rows.
	rec.Subscribe()
	recs := recTake(t, rec)
	if n := len(recWhere(recs, RecLine)); n != 0 {
		t.Errorf("a subscribe emitted %d line records, want none", n)
	}
	linesRecs := recWhere(recs, RecLines)
	if len(linesRecs) != 1 {
		t.Fatalf("a subscribe emitted %d lines records, want one", len(linesRecs))
	}
	body, ok := linesRecs[0]["l"].([]any)
	if !ok {
		t.Fatalf("the lines record carries no rows: %v", linesRecs[0])
	}
	if len(body) != want {
		t.Fatalf("the lines record carries %d rows, the screen shows %d", len(body), want)
	}
	for y, raw := range body {
		row, ok := raw.(map[string]any)
		if !ok {
			t.Fatalf("row %d is %v, not a line body", y, raw)
		}
		if got := recText(t, row); got != g.Text(y) {
			t.Errorf("row %d is %q on the screen and %q in the lines record", y, g.Text(y), got)
		}
	}
}

// TestRecordsWrapMarks proves the wrap mark is the grid's: a row the pty's width
// cut is soft, and a row a newline ended is hard. The marks are what lets a
// renderer join a soft row to the one above it, so a client at another width
// re-renders the line whole.
func TestRecordsWrapMarks(t *testing.T) {
	term := vt.NewTerm(10, 4)
	rec := NewRecorder(term)

	recWrite(t, term, rec, "abcdefghijklmnop")
	recWrite(t, term, rec, "\r\nhi\r\n")

	var soft, hard []string
	for _, r := range recWhere(recTake(t, rec), RecLine) {
		switch r["w"] {
		case wrapSoft:
			soft = append(soft, recText(t, r))
		case wrapHard:
			hard = append(hard, recText(t, r))
		default:
			t.Fatalf("line %v carries no wrap mark", r)
		}
	}
	if got := strings.Join(hard, ""); got != "abcdefghij"+"hi" {
		t.Errorf("the hard rows carry %q, want %q", got, "abcdefghij"+"hi")
	}
	if got := strings.Join(soft, ""); got != "klmnop" {
		t.Errorf("the soft rows carry %q, want %q", got, "klmnop")
	}
	// The row that begins a wrapped line is hard: the mark rides the row the
	// width cut, which is the continuation a renderer joins upward.
	if hard[0] != "abcdefghij" {
		t.Errorf("the first row is %q, want the head of the wrapped line", hard[0])
	}
}

// TestRecordsSpinnerUpdates proves an in-place rewrite becomes an update of the
// line it replaces and not a record per frame: a busy pane cannot grow the log.
func TestRecordsSpinnerUpdates(t *testing.T) {
	term := vt.NewTerm(24, 5)
	rec := NewRecorder(term)

	recWrite(t, term, rec, "$ make")
	recs := recTake(t, rec)
	committed := recWhere(recs, RecLine)
	if len(committed) != 1 {
		t.Fatalf("the prompt produced %d line records, want one", len(committed))
	}
	line := recSeq(t, committed[0])

	frames := []string{"make 0%", "make 10%", "make 55%", "make 99%", "make 100%"}
	var updates []map[string]any
	for _, frame := range frames {
		recWrite(t, term, rec, "\r"+frame)
		updates = append(updates, recTake(t, rec)...)
	}
	if n := len(recWhere(updates, RecLine)); n != 0 {
		t.Errorf("the spinner emitted %d line records, want none: the row was rewritten in place", n)
	}
	got := recWhere(updates, RecUpdate)
	if len(got) != len(frames) {
		t.Fatalf("the spinner emitted %d updates, want %d", len(got), len(frames))
	}
	for _, u := range got {
		if of, _ := u["of"].(float64); uint64(of) != line {
			t.Errorf("update names %v, want the line it replaces (%d)", u["of"], line)
		}
	}
	if last := recText(t, got[len(got)-1]); last != "make 100%" {
		t.Errorf("the last update carries %q, want the final frame", last)
	}
	if text := recText(t, committed[0]); text != "$ make" {
		t.Errorf("the line carries %q before its rewrites", text)
	}
}

// TestRecordsMarkARestatedTable proves a table given in full says so. A client
// already on the stream accumulated entries, and a table that starts again at
// index 0 has to be taken from zero or every colour lands on the wrong index.
func TestRecordsMarkARestatedTable(t *testing.T) {
	term := vt.NewTerm(40, 3)
	rec := NewRecorder(term)

	recWrite(t, term, rec, "\x1b[31mred\x1b[0m\r\n")
	first := recWhere(recTake(t, rec), RecStyles)
	if len(first) == 0 || first[0]["reset"] != true {
		t.Fatalf("the opening table %v does not say it is a restatement", first)
	}

	recWrite(t, term, rec, "\x1b[32mgreen\x1b[0m\r\n")
	for _, r := range recWhere(recTake(t, rec), RecStyles) {
		if r["reset"] == true {
			t.Fatalf("a gain of %v entries claims to be a restatement", r["s"])
		}
	}

	// A second subscriber is handed the table again, from the first entry.
	rec.emitTable()
	again := recWhere(recTake(t, rec), RecStyles)
	if len(again) == 0 || again[0]["reset"] != true {
		t.Fatalf("the restated table %v does not say so", again)
	}
}

// TestRecordsStylesAndLinks proves a style and a hyperlink survive the table and
// the span form, and that a record decodes back into the value it was built
// from.
func TestRecordsStylesAndLinks(t *testing.T) {
	term := vt.NewTerm(40, 3)
	rec := NewRecorder(term)

	recWrite(t, term, rec, "\x1b[1;31mred\x1b[0m plain \x1b]8;;https://example.com\x1b\\link\x1b]8;;\x1b\\\r\n")

	raw := rec.Take()
	if len(raw) == 0 {
		t.Fatal("the write built no records")
	}
	recs := make([]map[string]any, 0, len(raw))
	for _, b := range raw {
		var m map[string]any
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatalf("decode %s: %v", b, err)
		}
		recs = append(recs, m)
	}

	// The table went out before the record that indexes it.
	styles := recWhere(recs, RecStyles)
	if len(styles) == 0 {
		t.Fatal("no styles record")
	}
	table := styles[0]["s"].([]any)
	if len(table) < 2 {
		t.Fatalf("the table carries %d entries, want the default and the bold red", len(table))
	}
	if first := table[0].(map[string]any); first["fg"] != nil {
		t.Errorf("table entry 0 is %v, want the default style", first)
	}
	red := table[1].(map[string]any)
	if red["fg"] != "p1" {
		t.Errorf("table entry 1 carries fg %v, want the palette index SGR 31 sets", red["fg"])
	}
	if red["a"] != "b" {
		t.Errorf("table entry 1 carries attributes %v, want bold", red["a"])
	}

	lines := recWhere(recs, RecLine)
	if len(lines) != 1 {
		t.Fatalf("the write built %d line records, want one", len(lines))
	}
	spans := recSpans(t, lines[0])
	if len(spans) != 3 {
		t.Fatalf("the line carries %d spans, want three: %v", len(spans), spans)
	}
	redSpan := spans[0].([]any)
	if redSpan[1] != "red" {
		t.Errorf("the first span is %v, want the red text", redSpan)
	}
	if redSpan[0].(float64) != 1 {
		t.Errorf("the red span indexes %v, want the table entry it added", redSpan[0])
	}
	linkSpan := spans[2].([]any)
	if len(linkSpan) != 3 {
		t.Fatalf("the link span is %v, want a third element carrying the link", linkSpan)
	}
	if link := linkSpan[2].(map[string]any)["l"]; link != "https://example.com" {
		t.Errorf("the link span carries %v, want the hyperlink", link)
	}

	// Round trip: the record decodes into the struct it was built from and
	// encodes to the same bytes.
	var line LineRecord
	if err := json.Unmarshal(raw[len(raw)-1], &line); err != nil {
		t.Fatalf("decode the line record: %v", err)
	}
	if line.T != RecLine || line.W != wrapHard || len(line.S) != 3 {
		t.Fatalf("the decoded line is %+v", line)
	}
	if line.S[2].Link != "https://example.com" || line.S[2].Text != "link" {
		t.Fatalf("the decoded link span is %+v", line.S[2])
	}
	again, err := json.Marshal(&line)
	if err != nil {
		t.Fatalf("re-encode the line record: %v", err)
	}
	if string(again) != string(raw[len(raw)-1]) {
		t.Errorf("the record round trip changed it:\n got %s\nwant %s", again, raw[len(raw)-1])
	}
}

// TestRecordsAltScreenCarriesRuns proves a full-screen program's colours reach
// the reader. A pane on the alternate screen has no line structure to give, so
// the screen record is the only place its colours can ride, and it carries the
// same span form a line does. The text stays for a reader that draws text.
func TestRecordsAltScreenCarriesRuns(t *testing.T) {
	term := vt.NewTerm(20, 3)
	rec := NewRecorder(term)

	recWrite(t, term, rec, "\x1b[?1049h\x1b[H\x1b[2J\x1b[31mred\x1b[0m plain")
	recs := recTake(t, rec)
	screen := recWhere(recs, RecScreen)
	if len(screen) != 1 {
		t.Fatalf("the alternate screen emitted %d screen records, want one", len(screen))
	}
	if cells, _ := screen[0]["cells"].(string); !strings.Contains(cells, "red plain") {
		t.Errorf("the picture's text is %q, want the program's text", cells)
	}
	rows, ok := screen[0]["l"].([]any)
	if !ok || len(rows) == 0 {
		t.Fatalf("the screen record carries no runs: %v", screen[0]["l"])
	}
	row, ok := rows[0].([]any)
	if !ok || len(row) == 0 {
		t.Fatalf("row 0 is %v, want spans", rows[0])
	}
	span := row[0].([]any)
	if span[1] != "red" {
		t.Errorf("the first span is %v, want the red run", span)
	}
	var entries []any
	for _, s := range recWhere(recs, RecStyles) {
		entries = append(entries, s["s"].([]any)...)
	}
	idx := int(span[0].(float64))
	if idx >= len(entries) {
		t.Fatalf("span index %d is past the table's %d entries", idx, len(entries))
	}
	if fg := entries[idx].(map[string]any)["fg"]; fg != "p1" {
		t.Errorf("the red run's table entry carries fg %v, want the palette index SGR 31 sets", fg)
	}
}

// TestRecordsAltScreenModeThenScreen proves a program that takes the alternate
// screen is announced with a mode record and then painted with cells, and that
// the log resumes on exit.
func TestRecordsAltScreenModeThenScreen(t *testing.T) {
	term := vt.NewTerm(20, 5)
	rec := NewRecorder(term)

	recWrite(t, term, rec, "$ top\r\n")
	rec.Take()

	recWrite(t, term, rec, "\x1b[?1049h\x1b[H\x1b[2Jtop  up 14:03")
	recs := recTake(t, rec)
	mode := recWhere(recs, RecMode)
	screen := recWhere(recs, RecScreen)
	if len(mode) != 1 {
		t.Fatalf("entering the alternate screen emitted %d mode records, want one", len(mode))
	}
	if mode[0]["alt"] != true {
		t.Errorf("the mode record says alt=%v, want true", mode[0]["alt"])
	}
	if len(screen) != 1 {
		t.Fatalf("entering the alternate screen emitted %d screen records, want one", len(screen))
	}
	if recSeq(t, mode[0]) > recSeq(t, screen[0]) {
		t.Errorf("the screen record (%d) came before the mode record (%d)", recSeq(t, screen[0]), recSeq(t, mode[0]))
	}
	if cells, _ := screen[0]["cells"].(string); !strings.Contains(cells, "top  up 14:03") {
		t.Errorf("the picture carries %q, want the program's text", cells)
	}
	if n := len(recWhere(recs, RecLine)); n != 0 {
		t.Errorf("the alternate screen emitted %d line records, want none: it has cells, not lines", n)
	}

	// A heartbeat sends the picture only when it changed.
	rec.Tick()
	if n := len(recWhere(recTake(t, rec), RecScreen)); n != 0 {
		t.Errorf("an unchanged picture was sent %d more times, want none", n)
	}
	recWrite(t, term, rec, "\x1b[Htop  up 14:04")
	rec.Tick()
	if n := len(recWhere(recTake(t, rec), RecScreen)); n != 1 {
		t.Errorf("a changed picture sent %d frames, want one", n)
	}

	// Leaving the alternate screen says so, and the primary screen's lines
	// resume.
	recWrite(t, term, rec, "\x1b[?1049l")
	recs = recTake(t, rec)
	mode = recWhere(recs, RecMode)
	if len(mode) != 1 || mode[0]["alt"] != false {
		t.Fatalf("leaving the alternate screen emitted %v, want one mode record with alt=false", mode)
	}
	recWrite(t, term, rec, "$ \r\n")
	recs = recTake(t, rec)
	lines := recWhere(recs, RecLine)
	if len(lines) == 0 {
		t.Fatal("the log did not resume on the primary screen")
	}
	if got := recText(t, lines[len(lines)-1]); got != "$" {
		t.Errorf("the resumed log carries %q, want the prompt", got)
	}
}

// TestRecordsLongLineSplits proves a row over the record bound is split into
// continuation records with w soft, so a pathological program cannot wedge a
// subscriber and the split is never silent.
func TestRecordsLongLineSplits(t *testing.T) {
	const width = 5000
	term := vt.NewTerm(width, 2)
	rec := NewRecorder(term)

	long := strings.Repeat("x", width)
	recWrite(t, term, rec, long+"\r\n")
	recs := recTake(t, rec)

	if n := len(recWhere(recs, RecDrop)); n != 0 {
		t.Errorf("the split emitted %d drop records, want none: a split is not a loss", n)
	}
	lines := recWhere(recs, RecLine)
	if len(lines) != 2 {
		t.Fatalf("the long row produced %d line records, want a head and one continuation", len(lines))
	}
	if got := len(recText(t, lines[0])); got != maxRecordText {
		t.Errorf("the head carries %d bytes, want the bound (%d)", got, maxRecordText)
	}
	if lines[0]["w"] != wrapHard {
		t.Errorf("the head carries w=%v, want hard: the pty did not cut this row", lines[0]["w"])
	}
	if cont, _ := lines[0]["cont"].(bool); cont {
		t.Errorf("the head is marked a continuation")
	}
	if lines[1]["w"] != wrapSoft {
		t.Errorf("the continuation carries w=%v, want soft", lines[1]["w"])
	}
	if cont, _ := lines[1]["cont"].(bool); !cont {
		t.Errorf("the continuation is not marked: %v", lines[1])
	}
	if got := len(recText(t, lines[1])); got != width-maxRecordText {
		t.Errorf("the continuation carries %d bytes, want the rest of the row", got)
	}
	if got := recText(t, lines[0]) + recText(t, lines[1]); got != long {
		t.Errorf("the records carry %d bytes of text, want the row whole", len(got))
	}
}

// TestRecordsCursorCoalesces proves a burst of cursor moves costs one record on
// the heartbeat.
func TestRecordsCursorCoalesces(t *testing.T) {
	term := vt.NewTerm(20, 5)
	rec := NewRecorder(term)

	recWrite(t, term, rec, "abc")
	for _, move := range []string{"\x1b[2;2H", "\x1b[3;4H", "\x1b[4;5H", "\x1b[5;1H"} {
		recWrite(t, term, rec, move)
		if n := len(recWhere(recTake(t, rec), RecCursor)); n != 0 {
			t.Errorf("a cursor move emitted a record before the heartbeat")
		}
	}
	rec.Tick()
	got := recWhere(recTake(t, rec), RecCursor)
	if len(got) != 1 {
		t.Fatalf("a burst of four moves emitted %d cursor records, want one", len(got))
	}
	if row, _ := got[0]["row"].(float64); int(row) != 4 {
		t.Errorf("the cursor record says row %v, want the last row", got[0]["row"])
	}
	if col, _ := got[0]["col"].(float64); int(col) != 0 {
		t.Errorf("the cursor record says col %v, want the last column", got[0]["col"])
	}
	if got[0]["on"] != true {
		t.Errorf("the cursor record says on=%v, want the visible cursor", got[0]["on"])
	}
}

// TestRecordsDropNamesTheLoss proves a wiped screen is said out loud: the log
// cannot take its visible lines back, so the stream carries a drop instead of a
// gap.
func TestRecordsDropNamesTheLoss(t *testing.T) {
	term := vt.NewTerm(20, 4)
	rec := NewRecorder(term)

	recWrite(t, term, rec, "$ ls\r\nREADME.md\r\n")
	rec.Take()

	recWrite(t, term, rec, "\x1b[2J")
	drops := recWhere(recTake(t, rec), RecDrop)
	if len(drops) != 1 {
		t.Fatalf("a clear emitted %d drop records, want one", len(drops))
	}
	if drops[0]["reason"] != "clear" {
		t.Errorf("the drop names %v, want clear", drops[0]["reason"])
	}
	if n, _ := drops[0]["records"].(float64); int(n) != 4 {
		t.Errorf("the drop names %v records, want the screen's rows", drops[0]["records"])
	}
}

// TestRecordsSnapshotTruncates proves a lines record over the burst bound cuts
// its tail and says so, rather than sending a record a subscriber cannot take.
func TestRecordsSnapshotTruncates(t *testing.T) {
	// 400 columns of content on 100 rows is past the burst bound and well
	// inside a screen a pane can really have.
	term := vt.NewTerm(400, 100)
	rec := NewRecorder(term)
	for i := 0; i < 100; i++ {
		recWrite(t, term, rec, strings.Repeat("y", 400)+"\r\n")
	}
	rec.Take()

	rec.Subscribe()
	recs := recTake(t, rec)
	lines := recWhere(recs, RecLines)
	if len(lines) != 1 {
		t.Fatalf("a subscribe emitted %d lines records, want one", len(lines))
	}
	if lines[0]["truncated"] != true {
		t.Fatalf("the lines record is not marked truncated: %v", lines[0])
	}
	rows := lines[0]["l"].([]any)
	if len(rows) == 0 || len(rows) >= 100 {
		t.Fatalf("the lines record carries %d rows, want a bounded prefix", len(rows))
	}
	// The screen shows the rows that did not scroll off its top.
	g := term.Grid()
	_, height := g.Size()
	last := -1
	for y := 0; y < height; y++ {
		if g.Text(y) != "" {
			last = y
		}
	}
	drops := recWhere(recs, RecDrop)
	if len(drops) != 1 || drops[0]["reason"] != "budget" {
		t.Fatalf("the truncated record is not named by a drop: %v", drops)
	}
	cut, _ := drops[0]["records"].(float64)
	if want := last + 1 - len(rows); int(cut) != want {
		t.Errorf("the drop names %v rows, want the %d the record cut", drops[0]["records"], want)
	}
}

// TestRecordsScreenRowsKeepTheirOwnIdentity proves a row of a lines record has its
// own identity in the stream. The record holds many rows, so an update that named
// the record could not say which of them it replaced: every row carries an id, and
// two rows rewritten after a subscription name two distinct ids.
func TestRecordsScreenRowsKeepTheirOwnIdentity(t *testing.T) {
	term := vt.NewTerm(24, 6)
	rec := NewRecorder(term)

	recWrite(t, term, rec, "alpha\r\nbravo\r\ncharlie\r\n")
	rec.Take()

	rec.Subscribe()
	sub := recTake(t, rec)
	screens := recWhere(sub, RecLines)
	if len(screens) != 1 {
		t.Fatalf("the subscription sent %d lines records, want one", len(screens))
	}
	bodies, _ := screens[0]["l"].([]any)
	if len(bodies) < 2 {
		t.Fatalf("the lines record carries %d rows, want the screen's rows", len(bodies))
	}
	ids := make([]uint64, len(bodies))
	for i, raw := range bodies {
		body, _ := raw.(map[string]any)
		id, ok := body["id"].(float64)
		if !ok || id == 0 {
			t.Fatalf("row %d carries no id: %v", i, body)
		}
		ids[i] = uint64(id)
	}
	if ids[0] == ids[1] {
		t.Fatalf("two rows share the id %d", ids[0])
	}
	if ids[0] == recSeq(t, screens[0]) {
		t.Errorf("row 0 takes the record's seq as its id, so it cannot be told from the record")
	}

	// Rewrite row 0 and row 1 in place, the way a program repaints a line.
	recWrite(t, term, rec, "\x1b[1;1HALPHA\x1b[2;1HBRAVO")
	ups := recWhere(recTake(t, rec), RecUpdate)
	if len(ups) != 2 {
		t.Fatalf("two rewritten rows produced %d updates, want two", len(ups))
	}
	if recText(t, ups[0]) != "ALPHA" || recText(t, ups[1]) != "BRAVO" {
		t.Fatalf("the updates carry %q and %q", recText(t, ups[0]), recText(t, ups[1]))
	}
	ofs := make([]uint64, 2)
	for i, u := range ups {
		of, ok := u["of"].(float64)
		if !ok {
			t.Fatalf("update %v names no row", u)
		}
		ofs[i] = uint64(of)
	}
	if ofs[0] == ofs[1] {
		t.Fatalf("both updates name %d: a row's identity is not its own", ofs[0])
	}
	if ofs[0] != ids[0] || ofs[1] != ids[1] {
		t.Fatalf("the updates name %v, want the ids of rows 0 and 1 %v", ofs, ids[:2])
	}
}
