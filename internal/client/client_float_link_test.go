package client

import (
	"strings"
	"testing"
	"time"

	"dm/internal/layout"
	"dm/internal/testutil"
	"dm/internal/wire"
)

// floatLink is one row of a report that prints an OSC 8 hyperlink over a
// label, so the URL lives in the cell and never in the row text.
const floatLink = "see \x1b]8;;https://x.y/a\x1b\\label\x1b]8;;\x1b\\"

// floatLinkURL is the target floatLink carries.
const floatLinkURL = "https://x.y/a"

// linkCell is where the label of floatLink lands: cells 4 through 8 of row 0,
// so a point on cell 6 is on the label.
const linkCell = 6

// floatLinkTUI opens a command float and paints floatLink in its own terminal.
// The float claims the mouse, so every event below would otherwise reach the
// command.
func floatLinkTUI(t *testing.T) (*tui, chan wire.Msg, wire.Msg, layout.Rect) {
	t.Helper()
	tui, got := switcherTUI(t)
	req := openFloat(t, tui, got, "cat")
	tui.apply(wire.Msg{Type: "bytes", Target: req.Float, Data: []byte(floatLink)})
	tui.apply(wire.Msg{Type: "bytes", Target: req.Float, Data: []byte("\x1b[?1002h")})
	tui.flushIdle(time.Now().Add(idleFlush))
	r := tui.float.float.Rect
	if row := tui.float.vt.Grid().Text(0); !strings.Contains(row, "label") {
		t.Fatalf("float row 0 = %q, want the labelled link painted", row)
	}
	if tui.float.vt.Grid().Modes().Mouse == 0 {
		t.Fatal("the float's terminal did not record the command's mouse claim")
	}
	testutil.NoMsg(t, got)
	return tui, got, req, r
}

// TestFloatURLAt: the URL under the point is read from the float's own
// hyperlink, and a point off the label or outside the rect reads empty.
func TestFloatURLAt(t *testing.T) {
	t.Parallel()
	tui, _, _, r := floatLinkTUI(t)

	if got := tui.floatURLAt(r.X+linkCell, r.Y); got != floatLinkURL {
		t.Fatalf("floatURLAt on the label = %q, want the hyperlink", got)
	}
	if got := tui.floatURLAt(r.X+1, r.Y); got != "" {
		t.Fatalf("floatURLAt off the label = %q, want empty", got)
	}
	if got := tui.floatURLAt(r.X+r.W, r.Y); got != "" {
		t.Fatalf("floatURLAt past the right edge = %q, want empty", got)
	}
	if got := tui.floatURLAt(r.X+linkCell, r.Y+r.H); got != "" {
		t.Fatalf("floatURLAt below the rect = %q, want empty", got)
	}
}

// TestFloatHoverResolvesLink: a ctrl motion over the label sets the hover the
// float's paint underlines, measured against the float's own id and width. The
// motion reaches no command, because motion never does.
func TestFloatHoverResolvesLink(t *testing.T) {
	t.Parallel()
	tui, got, req, r := floatLinkTUI(t)

	feed(tui, string(sgrMouse(16|32, r.X+linkCell+1, r.Y+1, false)))
	if tui.hover == nil {
		t.Fatal("a ctrl motion over the label set no hover")
	}
	if tui.hover.pane != req.Float || tui.hover.w != r.W {
		t.Fatalf("hover = %+v, want the float %s at width %d", tui.hover, req.Float, r.W)
	}
	if want := (selRange{lo: 4, hi: 8}); tui.hover.region != want {
		t.Fatalf("hover region = %+v, want %+v", tui.hover.region, want)
	}
	testutil.NoMsg(t, got)

	// A motion with no ctrl clears it: the underline belongs to the gesture.
	feed(tui, string(sgrMouse(32, r.X+linkCell+1, r.Y+1, false)))
	if tui.hover != nil {
		t.Fatalf("a plain motion kept hover %+v", tui.hover)
	}
	testutil.NoMsg(t, got)
}

// TestFloatLinkPressOpens: a ctrl+click on the label reaches the opener once,
// claims the release so the command never sees a press without one, and
// forwards nothing to the command.
func TestFloatLinkPressOpens(t *testing.T) {
	t.Parallel()
	tui, got, _, r := floatLinkTUI(t)
	var opened []string
	tui.openLink = func(u string) error {
		opened = append(opened, u)
		return nil
	}

	feed(tui, string(sgrMouse(16, r.X+linkCell+1, r.Y+1, false)))
	if len(opened) != 1 || opened[0] != floatLinkURL {
		t.Fatalf("opened %q, want one %s", opened, floatLinkURL)
	}
	if !tui.swallowRelease {
		t.Fatal("the press took no release to swallow")
	}
	testutil.NoMsg(t, got)

	feed(tui, string(sgrMouse(16, r.X+linkCell+1, r.Y+1, true)))
	if tui.swallowRelease {
		t.Fatal("the release did not spend the swallow")
	}
	testutil.NoMsg(t, got)
}

// TestFloatCtrlClickOffLinkForwards: the mux takes only the press that lands on
// a URL. A ctrl press anywhere else reaches the command that claimed the mouse,
// mapped into the float's own screen.
func TestFloatCtrlClickOffLinkForwards(t *testing.T) {
	t.Parallel()
	tui, got, req, r := floatLinkTUI(t)

	feed(tui, string(sgrMouse(16, r.X+2, r.Y+1, false)))
	m := <-got
	if m.Type != "keys" || m.Target != req.Float {
		t.Fatalf("the press sent %+v, want keys for the float", m)
	}
	if string(m.Keys) != "\x1b[<16;2;1M" {
		t.Fatalf("the press sent %q, want the point mapped into the float", m.Keys)
	}
	testutil.NoMsg(t, got)
}

// TestFloatSwallowedRelease: the release of a press the mux took belongs to
// nobody, so it never reaches a command that claimed the mouse.
func TestFloatSwallowedRelease(t *testing.T) {
	t.Parallel()
	tui, got, _, r := floatLinkTUI(t)

	tui.swallowRelease = true
	feed(tui, string(sgrMouse(16, r.X+linkCell+1, r.Y+1, true)))
	if tui.swallowRelease {
		t.Fatal("the release did not spend the swallow")
	}
	testutil.NoMsg(t, got)

	// The next release is the command's again, so the swallow is spent once.
	feed(tui, string(sgrMouse(16, r.X+2, r.Y+1, true)))
	m := <-got
	if want := "\x1b[<16;2;1m"; string(m.Keys) != want {
		t.Fatalf("the next release sent %q, want %q", m.Keys, want)
	}
}

// TestFloatPressClearsStaleSwallow: the browser takes focus, so the release of
// a link press often lands outside the terminal. A swallow left armed by that
// lost release must not eat the release of the click that follows, which would
// hand the command a press with no release.
func TestFloatPressClearsStaleSwallow(t *testing.T) {
	t.Parallel()
	tui, got, _, r := floatLinkTUI(t)

	tui.swallowRelease = true
	feed(tui, string(sgrMouse(0, r.X+2, r.Y+1, false)))
	if tui.swallowRelease {
		t.Fatal("a press did not drop the swallow left armed")
	}
	if m := <-got; string(m.Keys) != "\x1b[<0;2;1M" {
		t.Fatalf("the press sent %q, want it forwarded", m.Keys)
	}

	feed(tui, string(sgrMouse(0, r.X+2, r.Y+1, true)))
	if m := <-got; string(m.Keys) != "\x1b[<0;2;1m" {
		t.Fatalf("the release sent %q, want it forwarded after the press", m.Keys)
	}
}

// TestLinkURLPane: the pane branch resolves the URL under a ctrl+click, and a
// plain press takes nothing.
func TestLinkURLPane(t *testing.T) {
	t.Parallel()
	tui, _ := clientTUI(t, map[string]bool{"a": true})
	p := tui.paneByID("a")
	tui.vts["a"] = testutil.TestVT(t, p.Rect.W, p.Rect.H, floatLink)

	ev := mouseEvent{btn: 16, x: p.Rect.X + linkCell + 1, y: p.Rect.Y + 1}
	if got := tui.linkURL(ev, ev.x-1, ev.y-1); got != floatLinkURL {
		t.Fatalf("linkURL = %q, want %s", got, floatLinkURL)
	}
	ev.btn = 0
	if got := tui.linkURL(ev, ev.x-1, ev.y-1); got != "" {
		t.Fatalf("a plain press took %q", got)
	}
}

// TestLinkURLBox: the message box resolves its own screen, so a ctrl+click on
// the label there opens the same hyperlink.
func TestLinkURLBox(t *testing.T) {
	t.Parallel()
	tui, _ := switcherTUI(t)
	feed(tui, "\x02m")
	if tui.box == nil || tui.mode != "box" {
		t.Fatalf("the box did not open: box %v mode %q", tui.box, tui.mode)
	}
	tui.box.Float.VT.Write([]byte("\x1b[2K\x1b[1;1H" + floatLink))
	tui.box.Float.VT.Flush()
	r := tui.box.Float.Rect

	ev := mouseEvent{btn: 16, x: r.X + linkCell + 1, y: r.Y + 1}
	if got := tui.linkURL(ev, ev.x-1, ev.y-1); got != floatLinkURL {
		t.Fatalf("linkURL = %q, want %s", got, floatLinkURL)
	}
}
