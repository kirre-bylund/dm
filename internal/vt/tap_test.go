package vt

import (
	"strings"
	"testing"
)

// tapEvent is one thing the grid told a tap.
type tapEvent struct {
	kind    string // off, down, commit, lost
	row     int    // commit: the row
	reason  string // lost: why
	n       int    // off: rows; down and lost: rows
	text    []string
	wrapped []bool
}

// tapRecorder is a Tap that keeps every event, so a test reads the hook the way
// a pane's log does.
type tapRecorder struct {
	events []tapEvent
}

func (r *tapRecorder) RowsOff(rows []OffRow) {
	e := tapEvent{kind: "off", n: len(rows)}
	for _, row := range rows {
		e.text = append(e.text, rowText(row.Cells))
		e.wrapped = append(e.wrapped, row.Wrapped)
	}
	r.events = append(r.events, e)
}

func (r *tapRecorder) RowsDown(n int) {
	r.events = append(r.events, tapEvent{kind: "down", n: n})
}

func (r *tapRecorder) RowCommit(y int, row OffRow) {
	r.events = append(r.events, tapEvent{kind: "commit", row: y, n: 1, text: []string{rowText(row.Cells)}, wrapped: []bool{row.Wrapped}})
}

func (r *tapRecorder) ContentLost(reason string, rows int) {
	r.events = append(r.events, tapEvent{kind: "lost", reason: reason, n: rows})
}

// rowText is the text a row of cells carries, wide clusters once.
func rowText(cells []Cell) string {
	var b strings.Builder
	for _, c := range cells {
		if c.IsContinuation() {
			continue
		}
		b.WriteString(c.Content)
	}
	return strings.TrimRight(b.String(), " ")
}

// write feeds bytes to a terminal and places the last cluster, the way a pane's
// quiet flush does.
func write(term *Term, s string) {
	term.Write([]byte(s))
	term.Flush()
}

// TestTapNewlineCommitsTheRow proves a line feed hands the row it leaves to the
// tap, complete, while the row the feed scrolls off arrives as a row off.
func TestTapNewlineCommitsTheRow(t *testing.T) {
	term := NewTerm(5, 3)
	tap := &tapRecorder{}
	term.Grid().SetTap(tap)

	write(term, "a\r\nb\r\nc\r\n")

	var commits []tapEvent
	var offs []tapEvent
	for _, e := range tap.events {
		switch e.kind {
		case "commit":
			commits = append(commits, e)
		case "off":
			offs = append(offs, e)
		}
	}
	if len(commits) != 2 {
		t.Fatalf("the feeds committed %d rows, want two: %v", len(commits), tap.events)
	}
	if commits[0].text[0] != "a" || commits[0].row != 0 {
		t.Errorf("the first commit is row %d %q, want row 0 holding a", commits[0].row, commits[0].text)
	}
	if commits[1].text[0] != "b" || commits[1].row != 1 {
		t.Errorf("the second commit is row %d %q, want row 1 holding b", commits[1].row, commits[1].text)
	}
	if len(offs) != 1 {
		t.Fatalf("the scroll reported %d rows off, want one: %v", len(offs), tap.events)
	}
	if offs[0].n != 1 || offs[0].text[0] != "a" {
		t.Errorf("the row off is %v, want row 0 holding a", offs[0])
	}
}

// TestTapWrapMarkRidesTheRowOff proves the mark a soft-wrapped row carries
// travels with it, which is what a log's w field is.
func TestTapWrapMarkRidesTheRowOff(t *testing.T) {
	term := NewTerm(4, 2)
	tap := &tapRecorder{}
	term.Grid().SetTap(tap)

	// Seven clusters on four columns: row 0 fills, the wrap starts row 1 with
	// its mark, and two more feeds push both rows off the top.
	write(term, "abcdefg\r\nhi\r\nj\r\n")

	marks := map[string]bool{}
	for _, e := range tap.events {
		if e.kind != "off" {
			continue
		}
		for i, text := range e.text {
			marks[text] = e.wrapped[i]
		}
	}
	if mark, ok := marks["efg"]; !ok || !mark {
		t.Fatalf("the row the width cut is %v, want it off and marked soft: %v", marks, tap.events)
	}
	if mark, ok := marks["abcd"]; !ok || mark {
		t.Fatalf("the row that starts the wrapped line is %v, want it off and hard: %v", marks, tap.events)
	}
}

// TestTapClearSaysContentIsLost proves a wipe and a resize reach the tap with a
// reason, which is how the log says content went instead of going silent.
func TestTapClearSaysContentIsLost(t *testing.T) {
	term := NewTerm(6, 3)
	tap := &tapRecorder{}
	term.Grid().SetTap(tap)

	write(term, "\x1b[2J")
	term.Grid().Resize(8, 4)

	var reasons []string
	for _, e := range tap.events {
		if e.kind == "lost" {
			reasons = append(reasons, e.reason)
		}
	}
	if len(reasons) != 2 || reasons[0] != "clear" || reasons[1] != "resize" {
		t.Fatalf("the losses are %v, want clear then resize", reasons)
	}
	for _, e := range tap.events {
		if e.kind == "lost" && e.n < 1 {
			t.Errorf("the %s loss names %d rows, want the screen's rows", e.reason, e.n)
		}
	}
}

// TestTapRegionScrollIsNotARow proves a scroll inside a region moves cells and not
// a row: the tap is told the content cannot be placed, and no whole row is
// reported off the screen.
func TestTapRegionScrollIsNotARow(t *testing.T) {
	term := NewTerm(6, 4)
	tap := &tapRecorder{}
	term.Grid().SetTap(tap)

	// A scroll region from row 1 to row 3, with the cursor on its bottom row.
	write(term, "\x1b[2;4r\x1b[4;1Hx\n")

	for _, e := range tap.events {
		if e.kind == "off" {
			t.Fatalf("a scroll inside a region reported a whole row off: %v", e)
		}
	}
	if len(tap.events) == 0 || tap.events[len(tap.events)-1].reason != "region" {
		t.Fatalf("the region scroll reported %v, want content lost with reason region", tap.events)
	}
}

// TestTapScrollDownReportsTheBottomRows proves a scroll down hands the tap the
// rows that leave at the bottom, so a log can say how many it cannot place.
func TestTapScrollDownReportsTheBottomRows(t *testing.T) {
	term := NewTerm(5, 3)
	tap := &tapRecorder{}
	term.Grid().SetTap(tap)

	// Reverse index at the top margin scrolls the screen down.
	write(term, "\x1bM")

	found := false
	for _, e := range tap.events {
		if e.kind == "down" && e.n == 1 {
			found = true
		}
	}
	if !found {
		t.Fatalf("the scroll down reported %v, want one row", tap.events)
	}
}
