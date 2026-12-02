package planview

// Briefs and reports are markdown. Rendering them as plain lines throws away the
// structure the lane wrote: headings, lists, code, emphasis. The reader renders
// them instead, and falls back to the raw lines when the render says nothing.
//
// The renderer is goldmark, which internal/webui already uses. It used to be
// glamour, which brought a terminal prober with it: the style picked a colour
// depth by asking the tty, which fights the TUI for the same terminal. The
// colours and the layout below are the values of the old sparse glamour style,
// so a report reads the same; the report for this unit lists where the two
// renders differ.

import (
	"path/filepath"
	"strconv"
	"strings"

	"dm/internal/cells"
	"dm/internal/segment"
	"dm/internal/theme"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
)

func isMarkdown(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".md", ".markdown", ".mdown", ".mkd":
		return true
	}
	return false
}

// The sparse style's colours, as the xterm palette entries glamour emitted.
// theme.PaletteRGB steps them down to 256 or 16 colours at the depth the
// terminal reported, which is the same answer the old style got.
var (
	mdHeadingFG = theme.PaletteRGB(39)  // h2 to h5
	mdH1FG      = theme.PaletteRGB(228) // the h1 bar's text
	mdH1BG      = theme.PaletteRGB(63)  // the h1 bar's ground
	mdH6FG      = theme.PaletteRGB(35)
	mdCodeFG    = theme.PaletteRGB(203) // inline code
	mdCodeBG    = theme.PaletteRGB(236)
	mdBlockFG   = theme.PaletteRGB(244) // a fenced block
	mdRuleFG    = theme.PaletteRGB(240)
	mdLinkFG    = theme.PaletteRGB(30) // the URL after the link text
	mdLinkText  = theme.PaletteRGB(35)
)

// The sparse style's layout: a two cell margin left of every line, two more per
// list level, and two more inside a fenced block.
const (
	mdMargin = 2
	mdIndent = 2
	mdCodeIn = 2
)

// Span is one styled run of a markdown line: the segment vocabulary plus the
// two emphases segment.Seg has no field for, italic and underline.
type Span struct {
	Text   string
	FG, BG theme.RGB
	Bold   bool
	Italic bool
	// Underline marks a link's URL, which the old style drew underlined.
	Underline bool
}

// Segs turns a rendered line into the runs a Frame writes. Italic and underline
// are the two properties segment.Seg cannot carry, so a renderer that takes
// this path loses them; a renderer that paints the Runs keeps them.
func Segs(line []Span) []segment.Seg {
	out := make([]segment.Seg, 0, len(line))
	for _, r := range line {
		out = append(out, segment.Seg{Text: r.Text, FG: r.FG, BG: r.BG, Bold: r.Bold})
	}
	return out
}

// PaintLine paints one rendered line as an ANSI string. A plain run carries no
// escape at all, which is what keeps a long report cheap: colour belongs on
// structure, not on every word of prose.
func PaintLine(line []Span) string {
	var b strings.Builder
	live := false
	for _, r := range line {
		if r.Text == "" {
			continue
		}
		st := r.style()
		if st == (theme.Style{}) {
			if live {
				b.WriteString("\x1b[0m")
				live = false
			}
			b.WriteString(r.Text)
			continue
		}
		b.WriteString(st.SGR())
		b.WriteString(r.Text)
		live = true
	}
	if live {
		b.WriteString("\x1b[0m")
	}
	return b.String()
}

// style is the terminal style a run paints with.
func (r Span) style() theme.Style {
	var st theme.Style
	if r.FG != (theme.RGB{}) {
		st.Fg = toColor(r.FG)
	}
	if r.BG != (theme.RGB{}) {
		st.Bg = toColor(r.BG)
	}
	if r.Bold {
		st.Attrs |= theme.AttrBold
	}
	if r.Italic {
		st.Attrs |= theme.AttrItalic
	}
	if r.Underline {
		st.Underline = theme.UnderlineSingle
	}
	return st
}

func toColor(c theme.RGB) theme.Color {
	return theme.RGBColor(uint8(c.R), uint8(c.G), uint8(c.B))
}

// renderMarkdown returns styled lines at the given width, for the overlay's
// string reader. A segment renderer takes markdownLines and writes the runs
// itself, which keeps italic and underline.
func renderMarkdown(src string, width int) []string {
	lines := markdownLines(src, width)
	out := make([]string, len(lines))
	for i, line := range lines {
		out[i] = PaintLine(line)
	}
	return out
}

// markdownLines renders src as lines of runs. A line's runs already include the
// two cell margin, so a renderer writes the line from the frame's left column.
// The budget is the width the terminal gave, less the margin; a narrower frame
// wraps sooner and never writes past its last column.
func markdownLines(src string, width int) [][]Span {
	r := &mdRender{
		source: []byte(src),
		// The sparse style reserved two cells on each side of the text, so a
		// line stops two cells short of the frame's last column.
		budget: max(20, width) - mdMargin,
		// glamour opened the document with one blank line; a report that starts
		// on the first row of the reader looked cramped without it.
		lines: [][]Span{nil},
	}
	r.blocks(mdParser.Parse(text.NewReader(r.source)), 0)
	return r.finish()
}

// mdParser is one parser for the process: it holds no render state, and
// building one per frame cost a parse tree's worth of allocation.
var mdParser = goldmark.DefaultParser()

// mdRender is one document's render: the source it reads, the budget it wraps
// to, and the lines it has written.
type mdRender struct {
	source []byte
	budget int
	lines  [][]Span
	// cur is the line being packed and width is the cells in it, the margin
	// included.
	cur   []Span
	width int
}

// mdStyle is the style a run inherits from the nodes above it.
type mdStyle struct {
	fg, bg       theme.RGB
	bold, italic bool
}

// atom is one unbreakable piece of a line: a word, a run of spaces, an inline
// code span, or a hard break.
type atom struct {
	runs  []Span
	space bool
	br    bool
}

// blocks renders n's children in order.
func (r *mdRender) blocks(n ast.Node, level int) {
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		r.block(c, level)
	}
}

// block renders one block node. A block that carries inline content opens with a
// blank line, which is the one blank line glamour put between two blocks.
func (r *mdRender) block(n ast.Node, level int) {
	switch node := n.(type) {
	case *ast.Heading:
		r.blank()
		r.heading(node)
	case *ast.Paragraph:
		r.blank()
		r.write(r.inline(node, mdStyle{}), mdMargin)
	case *ast.TextBlock:
		// A tight list item's content: the item wrote its own separation.
		r.write(r.inline(node, mdStyle{}), mdMargin+mdIndent*level)
	case *ast.List:
		r.list(node, level)
	case *ast.ListItem:
		r.listItem(node, "• ", mdMargin+mdIndent*level, level)
	case *ast.FencedCodeBlock:
		r.blank()
		r.code(node)
	case *ast.CodeBlock:
		r.blank()
		r.code(node)
	case *ast.ThematicBreak:
		r.blank()
		r.rule()
	case *ast.Blockquote:
		// The old style drew a quote at the document margin with no mark.
		r.blank()
		r.blocks(node, level)
	case *ast.HTMLBlock:
		// Raw HTML is a report's own business: it is dropped, as the old style
		// dropped it, rather than shown as tags.
		r.blank()
	default:
		r.blocks(n, level)
	}
}

// heading renders one heading. Levels two to five take the hashes glamour put in
// front of the text; h1 is a bar and h6 is dim and plain.
func (r *mdRender) heading(n *ast.Heading) {
	st := mdStyle{fg: mdHeadingFG, bold: true}
	prefix, suffix := "", ""
	switch n.Level {
	case 1:
		st = mdStyle{fg: mdH1FG, bg: mdH1BG, bold: true}
		prefix, suffix = " ", " "
	case 2:
		prefix = "## "
	case 3:
		prefix = "### "
	case 4:
		prefix = "#### "
	case 5:
		prefix = "##### "
	default:
		st = mdStyle{fg: mdH6FG}
		prefix = "###### "
	}
	atoms := r.inline(n, st)
	// The bar and the hashes are painted, never dropped as whitespace, so they
	// travel as a word atom even when they are spaces.
	if prefix != "" {
		atoms = append([]atom{wordAtom(prefix, st)}, atoms...)
	}
	if suffix != "" {
		atoms = append(atoms, wordAtom(suffix, st))
	}
	r.write(atoms, mdMargin)
}

// list renders a list's items. The first item's number starts where the list
// says it starts, so a plan's step list reads 1, 2, 3 and not 0, 1, 2.
func (r *mdRender) list(n *ast.List, level int) {
	r.blank()
	r.listItems(n, level)
}

// listItems renders a list's items without the blank line list opens: a list
// nested in an item belongs to that item and follows it directly.
func (r *mdRender) listItems(n *ast.List, level int) {
	num := n.Start
	if num < 1 {
		num = 1
	}
	for item := n.FirstChild(); item != nil; item = item.NextSibling() {
		li, ok := item.(*ast.ListItem)
		if !ok {
			r.block(item, level)
			continue
		}
		marker := "• "
		if n.IsOrdered() {
			marker = strconv.Itoa(num) + ". "
			num++
		}
		r.listItem(li, marker, mdMargin+mdIndent*level, level)
	}
}

// listItem renders one item: its first block follows the marker, a later block
// and a nested list start a fresh line under the item's indent.
func (r *mdRender) listItem(li *ast.ListItem, marker string, indent, level int) {
	first := true
	for c := li.FirstChild(); c != nil; c = c.NextSibling() {
		switch c.(type) {
		case *ast.TextBlock, *ast.Paragraph:
			atoms := r.inline(c, mdStyle{})
			if first {
				first = false
				atoms = append([]atom{wordAtom(marker, mdStyle{})}, atoms...)
				r.write(atoms, indent)
				continue
			}
			r.write(atoms, indent+mdIndent)
		case *ast.List:
			r.listItems(c.(*ast.List), level+1)
		default:
			r.blank()
			r.block(c, level+1)
		}
	}
}

// code renders a fenced or indented code block: one line per source line, four
// cells in from the frame's left column, never wrapped. A line too wide for the
// pane is clipped, so a long command cannot paint over the frame's edge.
func (r *mdRender) code(n ast.Node) {
	st := mdStyle{fg: mdBlockFG}
	indent := mdMargin + mdCodeIn
	if r.budget-indent < 1 {
		return
	}
	lines := n.Lines()
	for i := 0; i < lines.Len(); i++ {
		seg := lines.At(i)
		line := strings.TrimRight(string(seg.Value(r.source)), "\n")
		line = cells.Clip(line, r.budget-indent)
		r.begin(indent)
		r.push([]Span{{Text: line, FG: st.fg, BG: st.bg}})
		r.flush()
	}
}

// rule renders a thematic break as one dim line across the frame. The old style
// drew two, the first blank: one is the rule the reader wants.
func (r *mdRender) rule() {
	r.begin(mdMargin)
	r.push([]Span{{Text: strings.Repeat("─", max(1, r.budget-mdMargin)), FG: mdRuleFG}})
	r.flush()
}

// inline flattens an inline container into atoms under st.
func (r *mdRender) inline(n ast.Node, st mdStyle) []atom {
	var out []atom
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		switch node := c.(type) {
		case *ast.Text:
			out = append(out, r.textAtoms(node, st)...)
		case *ast.String:
			out = append(out, wordAtom(string(node.Value), st))
		case *ast.Emphasis:
			inner := st
			if node.Level >= 2 {
				inner.bold = true
			} else {
				inner.italic = true
			}
			out = append(out, r.inline(node, inner)...)
		case *ast.CodeSpan:
			// The old style put a space on each side of an inline span, on the
			// span's own ground, so the ground covers the padding too.
			text := " " + plainText(node, r.source) + " "
			out = append(out, atom{runs: []Span{{Text: text, FG: mdCodeFG, BG: mdCodeBG}}})
		case *ast.Link:
			out = append(out, r.inline(node, mdStyle{fg: mdLinkText, bold: true})...)
			url := string(node.Destination)
			out = append(out,
				spaceAtom(1, st),
				atom{runs: []Span{{Text: url, FG: mdLinkFG, Underline: true}}})
		case *ast.AutoLink:
			url := string(node.URL(r.source))
			out = append(out, atom{runs: []Span{{Text: url, FG: mdLinkFG, Underline: true}}})
		default:
			out = append(out, r.inline(node, st)...)
		}
	}
	return out
}

// textAtoms splits one text node into words and the spaces between them, and
// turns the node's line break into a break atom. Splitting here, rather than
// wrapping the finished line, is what lets a wrapped line break at a word and
// keep each word's own weight.
func (r *mdRender) textAtoms(t *ast.Text, st mdStyle) []atom {
	s := string(t.Segment.Value(r.source))
	var out []atom
	for i := 0; i < len(s); {
		j := i
		if s[i] == ' ' {
			for j < len(s) && s[j] == ' ' {
				j++
			}
			out = append(out, spaceAtom(j-i, st))
		} else {
			for j < len(s) && s[j] != ' ' {
				j++
			}
			out = append(out, wordAtom(s[i:j], st))
		}
		i = j
	}
	if t.SoftLineBreak() {
		out = append(out, spaceAtom(1, st))
	}
	if t.HardLineBreak() {
		out = append(out, atom{br: true})
	}
	return out
}

// write packs atoms into lines from indent cells in, one line under the next.
// A space atom at the start of a line or one that would cross the budget is
// dropped, so no line ends or starts with padding the reader can see.
func (r *mdRender) write(atoms []atom, indent int) {
	r.begin(indent)
	for _, a := range atoms {
		if a.br {
			r.flush()
			r.begin(indent)
			continue
		}
		w := atomCells(a)
		if a.space {
			if r.width <= indent {
				continue
			}
			if r.width+w > r.budget {
				r.flush()
				r.begin(indent)
				continue
			}
			r.push(a.runs)
			continue
		}
		if r.width > indent && r.width+w > r.budget {
			r.flush()
			r.begin(indent)
		}
		r.push(a.runs)
	}
	r.flush()
}

// begin starts a line at indent. The indent is written, not merely counted: the
// margin is cells the reader sees, and a line that skipped it would sit on the
// frame's left edge.
func (r *mdRender) begin(indent int) {
	r.cur = nil
	r.width = indent
	if indent > 0 {
		r.cur = append(r.cur, Span{Text: strings.Repeat(" ", indent)})
	}
}

// push appends runs to the line being packed.
func (r *mdRender) push(runs []Span) {
	for _, run := range runs {
		if run.Text == "" {
			continue
		}
		if n := len(r.cur); n > 0 && sameStyle(r.cur[n-1], run) {
			r.cur[n-1].Text += run.Text
		} else {
			r.cur = append(r.cur, run)
		}
		r.width += cells.Cells(run.Text)
	}
}

// sameStyle reports whether two runs paint alike, so a wrapped line does not
// carry one escape per word.
func sameStyle(a, b Span) bool {
	return a.FG == b.FG && a.BG == b.BG && a.Bold == b.Bold &&
		a.Italic == b.Italic && a.Underline == b.Underline
}

// flush writes the line being packed. An empty line writes nothing: blank lines
// come from blank, never from a packing run.
func (r *mdRender) flush() {
	for len(r.cur) > 0 {
		last := &r.cur[len(r.cur)-1]
		last.Text = strings.TrimRight(last.Text, " ")
		if last.Text != "" {
			break
		}
		r.cur = r.cur[:len(r.cur)-1]
	}
	if len(r.cur) == 0 {
		return
	}
	r.lines = append(r.lines, r.cur)
	r.cur = nil
}

// blank opens one blank line between two blocks, unless one is already there.
func (r *mdRender) blank() {
	if n := len(r.lines); n > 0 && len(r.lines[n-1]) == 0 {
		return
	}
	r.lines = append(r.lines, nil)
}

// finish returns the lines, without the blank lines a trailing block left: the
// reader should end on the last line of the report, not on padding.
func (r *mdRender) finish() [][]Span {
	for len(r.lines) > 0 && len(r.lines[len(r.lines)-1]) == 0 {
		r.lines = r.lines[:len(r.lines)-1]
	}
	return r.lines
}

// wordAtom is one unbreakable run of text.
func wordAtom(text string, st mdStyle) atom {
	return atom{runs: []Span{{
		Text:   text,
		FG:     st.fg,
		BG:     st.bg,
		Bold:   st.bold,
		Italic: st.italic,
	}}}
}

// spaceAtom is a run of spaces, which a wrap may drop.
func spaceAtom(n int, st mdStyle) atom {
	a := wordAtom(strings.Repeat(" ", n), st)
	a.space = true
	return a
}

// atomCells is the painted width of an atom.
func atomCells(a atom) int {
	n := 0
	for _, run := range a.runs {
		n += cells.Cells(run.Text)
	}
	return n
}

// plainText is an inline node's text with no styling, for an inline code span.
func plainText(n ast.Node, source []byte) string {
	var b strings.Builder
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		if t, ok := c.(*ast.Text); ok {
			b.Write(t.Segment.Value(source))
			if t.SoftLineBreak() {
				b.WriteString(" ")
			}
			continue
		}
		b.WriteString(plainText(c, source))
	}
	return b.String()
}

// sparseStyleJSON is the glamour style this renderer copied its colours and
// margins from. glamour is still in the module for one benchmark, which the
// unit that removes the dependency deletes with it.
const sparseStyleJSON = `{
  "document": {"block_prefix": "\n", "block_suffix": "\n", "margin": 2},
  "paragraph": {},
  "list": {"level_indent": 2},
  "heading": {"block_suffix": "\n", "color": "39", "bold": true},
  "h1": {"prefix": " ", "suffix": " ", "color": "228", "background_color": "63", "bold": true},
  "h2": {"prefix": "## "},
  "h3": {"prefix": "### "},
  "h4": {"prefix": "#### "},
  "h5": {"prefix": "##### "},
  "h6": {"prefix": "###### ", "color": "35", "bold": false},
  "text": {},
  "strikethrough": {"crossed_out": true},
  "emph": {"italic": true},
  "strong": {"bold": true},
  "hr": {"color": "240", "format": "\n--------\n"},
  "item": {"block_prefix": "• "},
  "enumeration": {"block_prefix": ". "},
  "task": {"ticked": "[✓] ", "unticked": "[ ] "},
  "link": {"color": "30", "underline": true},
  "link_text": {"color": "35", "bold": true},
  "code": {"prefix": " ", "suffix": " ", "color": "203", "background_color": "236"},
  "code_block": {"color": "244", "margin": 2}
}`

// markdownRenderer and renderMarkdown were the glamour path. The renderer cache
// went with it: goldmark's parser holds no per-width state, so there is nothing
// to cache and no style that probes the terminal.
