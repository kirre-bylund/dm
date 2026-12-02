package planview

import (
	"strings"
	"testing"

	"dm/internal/theme"
)

// A real report is about 400 lines. The sparse style must stay near notty's
// cost: colour on structure, not on every prose run. The dark style emitted
// 64,143 escapes and 521KB here; the glamour sparse style before this port
// emitted 680 escapes and 45KB.
func TestSparseMarkdownBudget(t *testing.T) {
	src := bigReport(40)
	if got := strings.Count(src, "\n"); got < 400 {
		t.Fatalf("report has %d lines, want at least 400", got)
	}

	lines := renderMarkdown(src, 100)
	if len(lines) < 40 {
		t.Fatalf("rendered %d lines, want at least 40", len(lines))
	}
	out := strings.Join(lines, "\n")
	escapes := strings.Count(out, "\x1b[")
	head := len(strings.Join(lines[:40], "\n"))
	t.Logf("lines=%d escapes=%d bytes=%d first40=%d", len(lines), escapes, len(out), head)

	if escapes >= 5000 {
		t.Errorf("escape sequences = %d, want below 5000", escapes)
	}
	if len(out) >= 70000 {
		t.Errorf("bytes = %d, want below 70000", len(out))
	}
	if head >= 8000 {
		t.Errorf("first 40 lines = %d bytes, want below 8000", head)
	}
}

// Colour belongs on structure. Prose stays plain, which is what keeps the
// escape count down.
func TestSparseMarkdownColoursStructure(t *testing.T) {
	out := strings.Join(renderMarkdown("# Heading\n\n[link](https://example.com)\n\n`code`\n", 100), "\n")
	if !strings.Contains(out, "\x1b[") {
		t.Fatal("rendered markdown has no colour at all")
	}
	for _, prose := range []string{"Heading", "example.com", "code"} {
		if !strings.Contains(out, prose) {
			t.Errorf("rendered markdown lost %q: %q", prose, out)
		}
	}
}

// TestMarkdownGoldens is the render's contract at width 40: the same input the
// glamour style was given, and the bytes the reader paints for it. The pale
// text is the layout the old style produced; the escapes are this renderer's.
func TestMarkdownGoldens(t *testing.T) {
	// The goldens carry truecolor escapes, so the depth is pinned: another test
	// in the package may have stepped it down.
	old := theme.CurrentDepth()
	theme.SetDepth(theme.TrueColor)
	defer theme.SetDepth(old)

	cases := []struct {
		name string
		src  string
		want []string
	}{
		{
			name: "h1 bar",
			src:  "# Title\n",
			want: []string{"", "  \x1b[0;1;38;2;255;255;135;48;2;95;95;255m Title\x1b[0m"},
		},
		{
			name: "h2",
			src:  "## Step 1\n",
			want: []string{"", "  \x1b[0;1;38;2;0;175;255;49m## Step 1\x1b[0m"},
		},
		{
			name: "h3",
			src:  "### Note\n",
			want: []string{"", "  \x1b[0;1;38;2;0;175;255;49m### Note\x1b[0m"},
		},
		{
			name: "wrapped prose stays plain",
			src:  "Some prose about the build, long enough to wrap at a narrow width.\n",
			want: []string{"", "  Some prose about the build, long", "  enough to wrap at a narrow width."},
		},
		{
			name: "bold",
			src:  "the **bold** word\n",
			want: []string{"", "  the \x1b[0;1;39;49mbold\x1b[0m word"},
		},
		{
			name: "italic",
			src:  "the *slow* word\n",
			want: []string{"", "  the \x1b[0;3;39;49mslow\x1b[0m word"},
		},
		{
			name: "inline code",
			src:  "ran `go build ./...` here\n",
			want: []string{"", "  ran \x1b[0;38;2;255;95;95;48;2;48;48;48m go build ./... \x1b[0m here"},
		},
		{
			name: "bullets",
			src:  "- first\n- second with `code`\n",
			want: []string{"", "  • first", "  • second with \x1b[0;38;2;255;95;95;48;2;48;48;48m code\x1b[0m"},
		},
		{
			name: "numbered",
			src:  "1. first\n2. second\n",
			want: []string{"", "  1. first", "  2. second"},
		},
		{
			name: "nested",
			src:  "- outer\n  - inner\n",
			want: []string{"", "  • outer", "    • inner"},
		},
		{
			name: "fenced code",
			src:  "```sh\ngo test ./...\n```\n",
			want: []string{"", "    \x1b[0;38;2;128;128;128;49mgo test ./...\x1b[0m"},
		},
		{
			name: "link",
			src:  "see [the note](https://example.com/x) now\n",
			want: []string{
				"",
				"  see \x1b[0;1;38;2;0;175;95;49mthe note\x1b[0m \x1b[0;4;38;2;0;135;135;49mhttps://example.com/x\x1b[0m",
				"  now",
			},
		},
		{
			name: "rule",
			src:  "a\n\n---\n\nb\n",
			want: []string{
				"",
				"  a",
				"",
				"  \x1b[0;38;2;88;88;88;49m────────────────────────────────────\x1b[0m",
				"",
				"  b",
			},
		},
		{
			name: "a report step",
			src: "## Step 1\n\n- changed `file1.go` and ran the build\n- left the rest alone\n\n" +
				"Some prose about step 1.\n\n```sh\ngo test ./...\n```\n",
			want: []string{
				"",
				"  \x1b[0;1;38;2;0;175;255;49m## Step 1\x1b[0m",
				"",
				"  • changed \x1b[0;38;2;255;95;95;48;2;48;48;48m file1.go \x1b[0m and ran the",
				"  build",
				"  • left the rest alone",
				"",
				"  Some prose about step 1.",
				"",
				"    \x1b[0;38;2;128;128;128;49mgo test ./...\x1b[0m",
			},
		},
	}
	for _, c := range cases {
		got := renderMarkdown(c.src, 40)
		if len(got) != len(c.want) {
			t.Errorf("%s: %d lines, want %d:\n got %q\nwant %q", c.name, len(got), len(c.want), got, c.want)
			continue
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Errorf("%s line %d:\n got %q\nwant %q", c.name, i, got[i], c.want[i])
			}
		}
	}
}

// A bullet that wraps returns to the item's own indent, which is where the old
// style put it. The text is identical; only the width it breaks at moved.
func TestMarkdownWrapsALongBullet(t *testing.T) {
	src := "- a bullet item long enough that it has to wrap somewhere past the edge of this narrow panel\n"
	want := []string{
		"",
		"  • a bullet item long enough that it",
		"  has to wrap somewhere past the edge",
		"  of this narrow panel",
	}
	got := renderMarkdown(src, 40)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got %q\nwant %q", got, want)
	}
}

// The runs keep italic and underline, which the string path paints. Segs drops
// them because segment.Seg has no field for either: a renderer that writes the
// runs through Segs loses italics, and this test names the gap.
func TestMarkdownKeepsEmphasisOnRuns(t *testing.T) {
	lines := markdownLines("the *slow* word and a [link](https://example.com)\n", 60)
	var italic, underline bool
	for _, line := range lines {
		for _, run := range line {
			italic = italic || run.Italic
			underline = underline || run.Underline
		}
	}
	if !italic {
		t.Error("italic run was lost")
	}
	if !underline {
		t.Error("underlined link run was lost")
	}
}

// A render that produced nothing must not read as a styled empty line: the
// reader falls back to the source lines when the render is empty.
func TestMarkdownEmptySource(t *testing.T) {
	if got := renderMarkdown("", 40); len(got) != 0 {
		t.Fatalf("empty source rendered %q", got)
	}
}
