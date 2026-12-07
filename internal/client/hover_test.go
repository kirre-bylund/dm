package client

import (
	"bytes"
	"strings"
	"testing"

	"dm/internal/layout"

	"dm/internal/vt"
)

// TestURLMatchAtRow checks the cell range the hover underline uses: the range
// covers the URL and leaves its trailing punctuation outside.
func TestURLMatchAtRow(t *testing.T) {
	t.Parallel()
	vt := vt.NewTerm(20, 2)
	vt.Write([]byte("see https://x.y/a."))
	vt.Flush()
	url, rng := urlMatchAtRow(vt, 20, 0, 5)
	if url != "https://x.y/a" {
		t.Fatalf("url = %q, want https://x.y/a", url)
	}
	if rng == nil || rng.lo != 4 || rng.hi != 16 {
		t.Fatalf("range = %+v, want lo 4 hi 16", rng)
	}
	if u, r := urlMatchAtRow(vt, 20, 0, 17); u != "" || r != nil {
		t.Fatalf("trailing punctuation matched %q %+v", u, r)
	}
}

// TestURLAtRowTrimsPunctuation: the click and the underline cover the same
// cells, so the trailing dot the pattern allows into the match is not
// clickable even though the URL it trails is.
func TestURLAtRowTrimsPunctuation(t *testing.T) {
	t.Parallel()
	vt := vt.NewTerm(20, 2)
	vt.Write([]byte("see https://x.y/a."))
	vt.Flush()
	if got := urlAtRow(vt, 20, 0, 4); got != "https://x.y/a" {
		t.Fatalf("urlAtRow = %q, want the URL under the first cell", got)
	}
	if got := urlAtRow(vt, 20, 0, 17); got != "" {
		t.Fatalf("urlAtRow on the trailing dot = %q, want empty", got)
	}
}

// TestURLMatchAtRowWideCells: the row is mapped back to the cells it was
// written in, so a wide cluster before a URL does not move the run.
func TestURLMatchAtRowWideCells(t *testing.T) {
	t.Parallel()
	term := vt.NewTerm(24, 2)
	term.Write([]byte("日本 https://x.y/a"))
	term.Flush()
	// 日本 take cells 0 through 3 and the space is cell 4, so the URL
	// starts at cell 5 and never at the rune offset.
	url, rng := urlMatchAtRow(term, 24, 0, 6)
	if url != "https://x.y/a" {
		t.Fatalf("url = %q, want the URL after the wide cluster", url)
	}
	if rng == nil || rng.lo != 5 || rng.hi != 17 {
		t.Fatalf("range = %+v, want lo 5 hi 17", rng)
	}
	if u, _ := urlMatchAtRow(term, 24, 0, 3); u != "" {
		t.Fatalf("the wide cluster resolved %q", u)
	}
}

// TestURLAtRowHyperlink checks a link whose label hides the URL. An app that
// prints a markdown link leaves the URL only in the OSC 8 hyperlink, so the
// row text never carries it and the click must read the hyperlink instead.
func TestURLAtRowHyperlink(t *testing.T) {
	t.Parallel()
	term := vt.NewTerm(24, 2)
	term.Write([]byte("see \x1b]8;;https://x.y/a\x1b\\label\x1b]8;;\x1b\\."))
	term.Flush()
	if got := urlAtRow(term, 24, 0, 6); got != "https://x.y/a" {
		t.Fatalf("urlAtRow = %q, want https://x.y/a", got)
	}
	if got := urlAtRow(term, 24, 0, 3); got != "" {
		t.Fatalf("urlAtRow off the label = %q, want empty", got)
	}
	url, rng := urlMatchAtRow(term, 24, 0, 6)
	if url != "https://x.y/a" {
		t.Fatalf("urlMatchAtRow = %q, want https://x.y/a", url)
	}
	if rng == nil || rng.lo != 4 || rng.hi != 8 {
		t.Fatalf("range = %+v, want lo 4 hi 8", rng)
	}
}

// TestURLAtRowHyperlinkScheme checks that a hyperlink dm does not open stays
// closed: a file target or a handler scheme never reaches the opener.
func TestURLAtRowHyperlinkScheme(t *testing.T) {
	t.Parallel()
	for _, link := range []string{"file:///etc/passwd", "mailto:a@b.c", "javascript:x"} {
		term := vt.NewTerm(24, 2)
		term.Write([]byte("\x1b]8;;" + link + "\x1b\\label\x1b]8;;\x1b\\."))
		term.Flush()
		if got := urlAtRow(term, 24, 0, 2); got != "" {
			t.Fatalf("%s opened as %q", link, got)
		}
	}
}

// TestHoverUnderline checks that a hover range underlines exactly the cells it
// covers. The hover paint carries SGR 4 on the URL run; the plain paint does
// not, and a nil hover paints like the plain one.
func TestHoverUnderline(t *testing.T) {
	t.Parallel()
	vt := vt.NewTerm(20, 2)
	vt.Write([]byte("see https://x.y/a."))
	vt.Flush()
	r := layout.Rect{X: 0, Y: 0, W: 20, H: 2}
	var plain, hovered bytes.Buffer
	drawPaneFrom(&plain, vt, r, 0, nil, nil)
	drawPaneFrom(&hovered, vt, r, 0, nil, &selRange{lo: 4, hi: 16})
	if strings.Contains(plain.String(), ";4;") {
		t.Fatalf("plain paint underlines a cell: %q", plain.String())
	}
	if !strings.Contains(hovered.String(), ";4;") {
		t.Fatalf("hover paint has no underline: %q", hovered.String())
	}
	if hovered.String() == plain.String() {
		t.Fatalf("hover paint matches plain paint")
	}
}
