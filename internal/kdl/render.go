package kdl

import "strings"

// Render writes nodes as KDL: four spaces per level, and every value quoted, so
// a rendered node reads back to the bytes it came from and matches the plans
// the converter writes. It is the writer an editor pairs with Parse: the node it
// renders replaces the span that node came from.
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
		b.WriteString(quoteValue(v))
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
