package sinview

// A window the operator scrolled up is held on the row they were reading while
// the conversation grows under it. These tests pin both halves: the page does
// not move, and the row that says rows arrived appears over the body's foot.

import (
	"fmt"
	"strings"
	"testing"

	"dm/internal/segment"
	"dm/internal/sin"
	"dm/internal/tui"
)

// streamModel is a model reading a long conversation with a turn in flight, so
// a tick can grow the tail the way the real stream does.
func streamModel(t *testing.T) (*model, *streamBuffer) {
	t.Helper()
	var recs []sin.Record
	for i := 0; i < 60; i++ {
		recs = append(recs, userRecord(fmt.Sprintf("turn %d", i)))
	}
	m := modelFor(t, fakeLog(t, "main", recs...), 40, 12)
	m.busy = true
	buf := &streamBuffer{}
	buf.start()
	m.stream = buf
	return m, buf
}

// paneBody is the conversation's painted rows read from the frame, trimmed, as
// one string. It reads the frame and not m.body, because the bar is an overlay
// painted over the body's last row, and a test that read m.body would miss it.
func paneBody(m *model) string {
	return strings.Join(paneLines(m), "\n")
}

// paneConversation is paneBody without the bar's row, for a comparison that is
// about the page and not about the notice on top of it.
func paneConversation(m *model) string {
	l := m.layoutOf()
	lines := paneLines(m)
	if y := m.newerTop(l); y >= 0 {
		lines[y-l.bodyTop] = strings.TrimRight(segText(m.body(l)[y-l.bodyTop]), " ")
	}
	return strings.Join(lines, "\n")
}

// paneLines is the body's painted rows, trimmed.
func paneLines(m *model) []string {
	l := m.layoutOf()
	frame := m.frame()
	lines := make([]string, 0, l.bodyRows)
	for y := l.bodyTop; y < l.bodyTop+l.bodyRows; y++ {
		lines = append(lines, strings.TrimRight(segText(frame[y].segs), " "))
	}
	return lines
}

// TestHeldWindowKeepsItsRowWhileTheTailGrows pins the whole point: a tick that
// adds rows below a window the operator scrolled up leaves the window's rows
// where they were, and the offset grows by exactly the rows that arrived.
func TestHeldWindowKeepsItsRowWhileTheTailGrows(t *testing.T) {
	m, buf := streamModel(t)
	for i := 0; i < 4; i++ {
		m.mouse(tui.Mouse{Wheel: 1})
	}
	if !m.held || m.offset == 0 {
		t.Fatalf("the wheel did not hold the window: held %v offset %d", m.held, m.offset)
	}
	before := paneConversation(m)
	offset := m.offset

	buf.pushText("an answer that arrives while the operator reads above it")
	m.tick()

	if got := paneConversation(m); got != before {
		t.Fatalf("the page moved under the operator:\nbefore:\n%s\nafter:\n%s", before, got)
	}
	if m.offset <= offset {
		t.Fatalf("the offset did not grow by the rows that arrived: %d, was %d", m.offset, offset)
	}
}

// TestTheTailStillFollows pins the other half: a window with the tail in view
// keeps following it, so a reply still lands where the operator is looking.
func TestTheTailStillFollows(t *testing.T) {
	m, buf := streamModel(t)
	if m.held || m.offset != 0 {
		t.Fatalf("a fresh model holds the window: held %v offset %d", m.held, m.offset)
	}
	buf.pushText("the first rows of the answer")
	m.tick()
	if !strings.Contains(paneBody(m), "the first rows of the answer") {
		t.Fatalf("the tail did not follow the stream:\n%s", paneBody(m))
	}
}

// TestTheBarSpeaksOnlyAboveTheTail pins the bar's rule: it names rows that
// arrived below the window, so it says nothing at the tail, where the rows it
// names are in view, and nothing above the tail with no arrival behind it.
func TestTheBarSpeaksOnlyAboveTheTail(t *testing.T) {
	m, buf := streamModel(t)
	if got := paneBody(m); strings.Contains(got, "New messages") {
		t.Fatalf("the tail wears the bar:\n%s", got)
	}
	// Above the tail with nothing new behind it: the bar has no news.
	m.mouse(tui.Mouse{Wheel: 1})
	if got := paneBody(m); strings.Contains(got, "New messages") {
		t.Fatalf("a window with no arrival behind it wears the bar:\n%s", got)
	}
	// A row arrives below the window, and now the bar has something to name.
	buf.pushText("a new row below the window")
	m.tick()
	got := paneBody(m)
	if !strings.Contains(got, "New messages") {
		t.Fatalf("a window above the tail says nothing about it:\n%s", got)
	}
	if !strings.Contains(got, "Ctrl+End") {
		t.Fatalf("the bar names no key:\n%s", got)
	}
	// The bar sits on the body's foot, so the last body row is the one that
	// carries it.
	lines := strings.Split(got, "\n")
	if !strings.Contains(lines[len(lines)-1], "New messages") {
		t.Fatalf("the bar is not on the body's last row:\n%s", got)
	}
	// Ctrl+End is the binding the footer names, so the bar and the keys cannot
	// drift apart: the key the bar prints is the key that ends it.
	m.key(tui.Key{Name: "ctrl+end"})
	if strings.Contains(paneBody(m), "New messages") {
		t.Fatal("ctrl+end did not return the window to the tail")
	}
	if m.held || m.offset != 0 {
		t.Fatalf("ctrl+end left the window held at %d: held %v offset %d", m.anchor, m.held, m.offset)
	}
}

// TestTheBarIsAnOverlayNotARow pins the cost: the bar paints over the body's
// last row and the layout is the same with it as without it, so a message the
// operator is reading never shifts to make room for the notice.
func TestTheBarIsAnOverlayNotARow(t *testing.T) {
	m, buf := streamModel(t)
	tail := m.layoutOf()
	m.mouse(tui.Mouse{Wheel: 1})
	buf.pushText("a row below the held window")
	m.tick()
	held := m.layoutOf()
	if tail.bodyRows != held.bodyRows || tail.bodyTop != held.bodyTop {
		t.Fatalf("the bar changed the layout: %+v then %+v", tail, held)
	}
	// The bar is asked after the body is painted, because it reads the row count
	// that paint built. Painting one frame is what a real tick does.
	m.view()
	if y := m.newerTop(held); y != held.bodyTop+held.bodyRows-1 {
		t.Fatalf("the bar sits on row %d, want the body's foot %d", y, held.bodyTop+held.bodyRows-1)
	}
}

// TestTheBarRowIsThePanesWidth pins the frame invariant the overlay can break:
// a row painted after the body is spliced in still measures exactly cols.
func TestTheBarRowIsThePanesWidth(t *testing.T) {
	for _, cols := range []int{20, 33, 40, 80} {
		m, _ := streamModel(t)
		m.cols = cols
		for i := 0; i < 3; i++ {
			m.mouse(tui.Mouse{Wheel: 1})
		}
		for y, row := range m.frame() {
			if got := segment.SegCells(row.segs); got != m.cols {
				t.Fatalf("%d cols: row %d is %d cells, want %d", cols, y, got, m.cols)
			}
		}
	}
}

// TestANarrowRowDropsTheKeyThenTheBar pins what the bar spends as the pane
// narrows: the key goes first, and a row too narrow for the fact paints the
// window without a bar at all.
func TestANarrowRowDropsTheKeyThenTheBar(t *testing.T) {
	m, buf := streamModel(t)
	m.cols = 22
	m.rows = 12
	m.mouse(tui.Mouse{Wheel: 1})
	buf.pushText("a row below the held window")
	m.tick()
	got := paneBody(m)
	if !strings.Contains(got, "New messages") {
		t.Fatalf("a narrow row dropped the whole bar:\n%s", got)
	}
	if strings.Contains(got, "Ctrl+End") {
		t.Fatalf("a narrow row kept the key:\n%s", got)
	}
	m.cols = 10
	buf.pushText("another row below the held window")
	m.tick()
	if got := paneBody(m); strings.Contains(got, "New messages") {
		t.Fatalf("a row too narrow for the fact painted it anyway:\n%s", got)
	}
}

// TestTheTurnEndKeepsTheHeldWindow pins the second jump the operator saw: a
// turn that ends while they read above the tail used to snap the window back to
// the tail, and now the window stays and the bar is what tells them it is over.
func TestTheTurnEndKeepsTheHeldWindow(t *testing.T) {
	m, _ := streamModel(t)
	for i := 0; i < 4; i++ {
		m.mouse(tui.Mouse{Wheel: 1})
	}
	before := paneConversation(m)
	m.applyTurn(turnDone{})
	if got := paneConversation(m); got != before {
		t.Fatalf("the end of the turn moved the page:\nbefore:\n%s\nafter:\n%s", before, got)
	}
	if !m.held {
		t.Fatal("the end of the turn let the held window go")
	}
}

// TestTheHeadStops pins the clamp at the head: once the window holds the
// transcript's first row, rows arriving below it cannot move it, so the offset
// tracks the head and the operator stays on the first line.
func TestTheHeadStops(t *testing.T) {
	m, buf := streamModel(t)
	m.key(tui.Key{Name: "home"})
	if got := paneBody(m); !strings.Contains(got, "turn 0") {
		t.Fatalf("home did not reach the head:\n%s", got)
	}
	buf.pushText("more rows at the tail")
	m.tick()
	if got := paneBody(m); !strings.Contains(got, "turn 0") {
		t.Fatalf("the head moved as the tail grew:\n%s", got)
	}
}
