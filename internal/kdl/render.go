package kdl

import "strings"

// maxQuoted is the longest value that stays on one line. A longer one is a
// block: a thousand-byte line of escapes does not review.
const maxQuoted = 100

// Render writes nodes as KDL: four spaces per level, and every value through
// RenderValue, so a rendered node reads back to what it came from and matches
// the plans the converter writes. A multi-line value loses one trailing
// newline, which the block form cannot write. It is the writer an editor pairs
// with Parse: the node it renders replaces the span that node came from.
//
// Render carries no comments. A node's comments sit outside its span, so a
// caller that replaces a span keeps the comments around it.
func Render(nodes []Node) string {
	var b strings.Builder
	for _, n := range nodes {
		writeNode(&b, n, 0)
	}
	return b.String()
}

// writeNode writes one node and its children at indent levels of four spaces.
func writeNode(b *strings.Builder, n Node, indent int) {
	pad := strings.Repeat("    ", indent)
	b.WriteString(pad)
	b.WriteString(n.Name)
	for _, v := range n.Values {
		b.WriteByte(' ')
		b.WriteString(RenderValue(v, pad))
	}
	if len(n.Children) == 0 {
		b.WriteByte('\n')
		return
	}
	b.WriteString(" {\n")
	for _, c := range n.Children {
		writeNode(b, c, indent+1)
	}
	b.WriteString(pad)
	b.WriteString("}\n")
}

// RenderValue writes one value as KDL at pad, the indentation of the node that
// carries it. A value with a newline, or longer than maxQuoted bytes, is a
// multi-line string: its lines sit four spaces deeper than pad, and the closing
// delimiter sits on a line of its own at pad. Any other value is quoted with
// the reader's escapes.
//
// One trailing newline is dropped before the block is written. The block has no
// blank line before its closer, and the reader drops the last blank line, so
// that newline could only be written as an empty line under the text.
//
// The block form cannot hold every value, and the quoted form holds all of
// them. A value that itself holds `"""` is quoted. So is a value whose lines
// share leading whitespace: the reader strips that indent, so the block would
// read back shorter than what was written.
func RenderValue(value, pad string) string {
	value = strings.TrimSuffix(value, "\n")
	if !blockValue(value) {
		return quoteValue(value)
	}
	body := pad + "    "
	var b strings.Builder
	b.WriteString(blockText)
	b.WriteByte('\n')
	for _, line := range strings.Split(value, "\n") {
		if line != "" {
			b.WriteString(body)
			b.WriteString(line)
		}
		b.WriteByte('\n')
	}
	b.WriteString(pad)
	b.WriteString(blockText)
	return b.String()
}

// blockValue reports whether value can be written as a multi-line string.
func blockValue(value string) bool {
	if !strings.Contains(value, "\n") && len(value) <= maxQuoted {
		return false
	}
	if strings.Contains(value, blockText) {
		return false
	}
	return commonIndent(strings.Split(value, "\n"), false) == ""
}

// quoteValue writes a value as a KDL string, with the reader's escapes.
func quoteValue(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\t':
			b.WriteString(`\t`)
		case '\r':
			b.WriteString(`\r`)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}
