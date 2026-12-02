package client

import (
	"bytes"
	"dm/internal/cells"
	"dm/internal/hintbar"
	"dm/internal/layout"
	"dm/internal/rail"
	"dm/internal/segment"
	"dm/internal/theme"
	"fmt"
	"strconv"
	"strings"
)

// paintGitGrip paints the grip over the box's bottom-right corner: the theme's
// grip glyph in the rail's dim, and in the rail accent while the pointer rests
// on it or drags it. The panel's box pass owns that corner, so the box paints
// the grip itself, after the panel, and the corner rule steps aside for it.
func (t *tui) paintGitGrip(buf *bytes.Buffer, th theme.Theme, r layout.Rect) {
	fg := th.Palette.RailDim
	if t.gitGripHot(r) {
		fg = th.Palette.BarAccent
	}
	fmt.Fprintf(buf, "\x1b[%d;%dH", r.Y+r.H+1, r.X+r.W+1)
	segment.Write(buf, segment.Seg{Text: th.Glyphs.Grip, FG: fg, BG: th.Palette.RailBG})
}

// gitGripHot reports whether the grip answers: the pointer rests on it, or a
// drag the grip started is in flight.
func (t *tui) gitGripHot(r layout.Rect) bool {
	if t.git == nil {
		return false
	}
	if t.git.resizing {
		return true
	}
	return t.mouseSeen && gitGripAt(r, t.mouseX, t.mouseY)
}

// gitHint is the box's bottom border: how the box leaves and how it grows, in
// the voice the ask float's hint bar uses. It names the corner rather than the
// mark, because the grip is the one affordance on the box itself; clicking the
// rail's mark again still closes it, it is just not advertised. The two hints
// fit a normal border; at the box's width floor the bar drops the corner and
// keeps esc, and the grip still answers the pointer there.
func gitHint() *hintbar.Bar {
	return &hintbar.Bar{Hints: []hintbar.Hint{
		{Keys: []string{"esc"}, Label: "close", Keep: true},
		{Keys: []string{"drag"}, Label: "corner"},
	}}
}

// gitFact is one row of the box: a key and its value.
type gitFact struct {
	key   string
	value []segment.Seg
}

// groundGitSegs puts every run of the box on the box's ground. PaintPanel fills
// the interior with the rail ground before the content paints, and segment.Write
// always writes a background, so a run left on the zero RGB punches a black hole
// through the fill. One call per painted run keeps the box one colour.
func groundGitSegs(th theme.Theme, segs []segment.Seg) []segment.Seg {
	for i := range segs {
		segs[i].BG = th.Palette.RailBG
	}
	return segs
}

// gitFacts is the box's content, read from the rail row that opened it. A fact
// the probe did not answer says (none) in dim: never a zero, and never a clean
// tree it did not see.
func gitFacts(th theme.Theme, it rail.RailItem) []gitFact {
	p := th.Palette
	text := func(s string) []segment.Seg {
		return []segment.Seg{{Text: s, FG: p.RailText}}
	}
	dim := func(s string) []segment.Seg {
		return []segment.Seg{{Text: s, FG: p.RailDim}}
	}
	none := dim("(none)")

	worktree := text(it.Worktree)
	if it.Worktree == "" {
		worktree = dim("(main checkout)")
	}
	branch := text(it.Branch)
	if it.Branch == "" {
		branch = dim("(detached)")
	}
	// The sha recedes so the subject leads, and a missing subject leaves the
	// sha alone rather than trailing two spaces.
	head := none
	if it.Head != "" {
		head = []segment.Seg{
			{Text: it.Head, FG: p.RailDim},
			{Text: "  ", FG: p.RailDim},
			{Text: it.HeadSubject, FG: p.RailText},
		}
	}
	// A change is a line count and a file count. A row with neither says none,
	// so a zero never reads as work.
	var changes []segment.Seg
	if it.Added > 0 {
		changes = append(changes, segment.Seg{Text: "+" + strconv.Itoa(it.Added), FG: p.RailDiffAdd})
	}
	if it.Deleted > 0 {
		if len(changes) > 0 {
			changes = append(changes, segment.Seg{Text: " ", FG: p.RailDim})
		}
		changes = append(changes, segment.Seg{Text: "-" + strconv.Itoa(it.Deleted), FG: p.RailDiffDel})
	}
	if it.Files > 0 {
		if len(changes) > 0 {
			changes = append(changes, segment.Seg{Text: "  ", FG: p.RailDim})
		}
		changes = append(changes, segment.Seg{Text: gitFileCount(it.Files), FG: p.RailDim})
	}
	if len(changes) == 0 {
		changes = dim("none")
	}
	// The state reads the way the rail's own dot reads: amber for a dirty tree,
	// quiet for a clean one, so the box and the row agree at a glance.
	state := dim("clean")
	if it.Dirty {
		state = []segment.Seg{{Text: "dirty", FG: p.RailWorking}}
	}
	upstream := none
	if it.Upstream != "" {
		// The tracking ref, then the commits HEAD has that the upstream does
		// not and the reverse. Both counts are real answers, so a zero reads as
		// one, but a zero standing on its own is noise: an arrow takes a colour
		// only when it carries commits.
		ahead, behind := p.RailDim, p.RailDim
		if it.Ahead > 0 {
			ahead = p.RailDiffAdd
		}
		if it.Behind > 0 {
			behind = p.RailText
		}
		upstream = []segment.Seg{
			{Text: it.Upstream, FG: p.RailText},
			{Text: "  ", FG: p.RailDim},
			{Text: "\u2191" + strconv.Itoa(it.Ahead), FG: ahead},
			{Text: " ", FG: p.RailDim},
			{Text: "\u2193" + strconv.Itoa(it.Behind), FG: behind},
		}
	}
	return []gitFact{
		{key: "worktree", value: worktree},
		{key: "branch", value: branch},
		{key: "head", value: head},
		{key: "changes", value: changes},
		{key: "state", value: state},
		{key: "upstream", value: upstream},
	}
}

// gitFileCount is the files part of the changes row: one file, or many.
func gitFileCount(n int) string {
	if n == 1 {
		return "1 file"
	}
	return strconv.Itoa(n) + " files"
}

// gitMoreFiles is the last row of a file list the box cannot show whole.
func gitMoreFiles(n int) string {
	if n == 1 {
		return "1 more file"
	}
	return strconv.Itoa(n) + " more files"
}

// paintGitFloat paints the facts inside the box: one fact a row, the key in the
// rail's dim and the value in its text. A value longer than the box elides with
// the set's mark and never wraps, so the box keeps one row a fact however narrow
// it stands. A box with rows to spare lists the changed names under the facts.
func (t *tui) paintGitFloat(b *bytes.Buffer, r layout.Rect) {
	if t.git == nil || t.snap == nil {
		return
	}
	it, ok := rail.RailPaneItem(t.snap, t.git.pane)
	if !ok {
		return
	}
	th := t.theme()
	budget := r.W - gitKeyCol
	if budget < 1 {
		return
	}
	facts := gitFacts(th, it)
	for i, fact := range facts {
		if i >= r.H {
			return
		}
		fmt.Fprintf(b, "\x1b[%d;%dH", r.Y+i+1, r.X+1)
		key := " " + fact.key + strings.Repeat(" ", gitKeyCol-2-cells.Cells(fact.key)) + " "
		for _, s := range groundGitSegs(th, []segment.Seg{{Text: key, FG: th.Palette.RailDim}}) {
			segment.Write(b, s)
		}
		value := fact.value
		if segment.SegCells(value) > budget {
			// A value that does not fit ends in the set's mark: it never
			// wraps, so the box keeps one row a fact.
			value = segment.ElideSegs(th, value, budget)
		}
		for _, s := range groundGitSegs(th, value) {
			segment.Write(b, s)
		}
	}
	t.paintGitFiles(b, r, th, it, len(facts))
}

// paintGitFiles paints the changed names the box has rows for: a rule row under
// the facts, then one row a name, then a last row counting the names the box
// could not show. The names come from the rail row the facts come from, so the
// box can never list a file the row did not carry. A row with no names, and a
// box with no spare rows, paints none of this: the facts alone are the box.
func (t *tui) paintGitFiles(b *bytes.Buffer, r layout.Rect, th theme.Theme, it rail.RailItem, used int) {
	rows := r.H - used - 1
	if rows < 1 || len(it.FileNames) == 0 {
		return
	}
	y := r.Y + used
	// The rule separates the list from the facts, so the box reads as two parts
	// rather than one loose column.
	fmt.Fprintf(b, "\x1b[%d;%dH", y+1, r.X+1)
	for _, s := range groundGitSegs(th, []segment.Seg{{Text: strings.Repeat(th.Glyphs.DividerRow, r.W), FG: th.Palette.RailDim}}) {
		segment.Write(b, s)
	}
	// The probe counts every changed file, not only the names it lists, so a
	// list the box cuts short still ends by saying how many are out of sight.
	total := it.Files
	if total < len(it.FileNames) {
		total = len(it.FileNames)
	}
	shown := len(it.FileNames)
	moreRow := 0
	if total > rows {
		moreRow = 1
		if shown > rows-1 {
			shown = rows - 1
		}
	}
	for i := 0; i < shown; i++ {
		t.gitFileLine(b, th, r, y+1+i, it.FileNames[i])
	}
	if moreRow == 1 {
		t.gitFileLine(b, th, r, y+1+shown, gitMoreFiles(total-shown))
	}
}

// gitFileLine paints one name on row row of the box: one cell in from the
// border, in the rail's dim, elided with the set's mark so a long path never
// wraps or pushes the box past the width the drag left it.
func (t *tui) gitFileLine(b *bytes.Buffer, th theme.Theme, r layout.Rect, row int, name string) {
	fmt.Fprintf(b, "\x1b[%d;%dH", row+1, r.X+1)
	segs := []segment.Seg{{Text: " " + name, FG: th.Palette.RailDim}}
	if segment.SegCells(segs) > r.W {
		segs = segment.ElideSegs(th, segs, r.W)
	}
	for _, s := range groundGitSegs(th, segs) {
		segment.Write(b, s)
	}
}
