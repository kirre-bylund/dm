// Package configwrite patches the top-level scalar nodes of a config.kdl text.
// It keeps every other line and every comment verbatim, so a change from the
// settings surface never rewrites the operator's file.
//
// A top-level node line starts at column 0 at brace depth 0, outside a block
// comment. A line inside a keymap, command or plugin block is left alone: the
// blocks are the operator's, and a scalar patch never reaches inside one.
package configwrite

import (
	"fmt"
	"strings"
)

// Change names one top-level scalar node and the value text to write after it.
// Value is written verbatim, so a quoted value carries its quotes. An empty
// Value deletes the node.
type Change struct {
	Node  string
	Value string
}

// Patch applies changes to src and returns the new text. A change replaces the
// top-level line that holds its node, inserts a node the text does not carry, or
// deletes a node whose Value is empty. Every other line keeps its bytes.
//
// Patch refuses a node whose line opens a block and a node that appears twice
// at top level: replacing either would drop a block body or a scalar the
// operator still reads.
func Patch(src string, changes []Change) (string, error) {
	lines := splitLines(src)
	for _, ch := range changes {
		if ch.Node == "" {
			return "", fmt.Errorf("configwrite: a change names no node")
		}
		if strings.ContainsAny(ch.Value, "\r\n") {
			return "", fmt.Errorf("configwrite: the value for %q holds a line break", ch.Node)
		}
		top := topLevel(lines)
		var found []int
		for i := range lines {
			if top[i] && nodeName(lines[i].text) == ch.Node {
				found = append(found, i)
			}
		}
		switch {
		case len(found) > 1:
			return "", fmt.Errorf("configwrite: node %q appears %d times at top level, lines %d and %d",
				ch.Node, len(found), found[0]+1, found[1]+1)
		case len(found) == 0:
			if ch.Value == "" {
				continue
			}
			lines = appendNode(lines, ch.Node, ch.Value)
		default:
			i := found[0]
			if opensBlock(lines[i].text) {
				return "", fmt.Errorf("configwrite: node %q on line %d opens a block", ch.Node, i+1)
			}
			if ch.Value == "" {
				lines = append(lines[:i], lines[i+1:]...)
				continue
			}
			lines[i].text = replaceNode(lines[i].text, ch.Node, ch.Value)
		}
	}
	return joinLines(lines), nil
}

// line is one row of the text: its content and the line ending that follows it.
// A last row with no line ending carries an empty eol.
type line struct {
	text string
	eol  string
}

// splitLines reads src into rows, keeping each row's own line ending. A file
// with CRLF endings keeps them.
func splitLines(src string) []line {
	var out []line
	for len(src) > 0 {
		i := strings.IndexByte(src, '\n')
		if i < 0 {
			if strings.HasSuffix(src, "\r") {
				out = append(out, line{text: src[:len(src)-1], eol: "\r"})
			} else {
				out = append(out, line{text: src})
			}
			return out
		}
		text, eol := src[:i], "\n"
		if strings.HasSuffix(text, "\r") {
			text, eol = text[:len(text)-1], "\r\n"
		}
		out = append(out, line{text: text, eol: eol})
		src = src[i+1:]
	}
	return out
}

// joinLines writes the rows back with their line endings.
func joinLines(lines []line) string {
	var b strings.Builder
	for _, l := range lines {
		b.WriteString(l.text)
		b.WriteString(l.eol)
	}
	return b.String()
}

// topLevel reports, for every line, whether it starts at brace depth 0 outside
// a block comment. KDL nests by brace, not by indent, so a line inside a block
// is not a node line even when it starts at column 0.
func topLevel(lines []line) []bool {
	out := make([]bool, len(lines))
	depth := 0
	inBlock := false
	for i, ln := range lines {
		out[i] = depth == 0 && !inBlock
		depth, inBlock, _ = scanLine(ln.text, depth, inBlock)
	}
	return out
}

// scanLine advances the brace depth and the block-comment state over one line.
// A brace or a comment mark inside a quoted value does not count. It also
// reports whether the line held an unquoted, uncommented '{': a block that opens
// and closes on one line ends at depth 0, and the caller that refuses a block
// line still has to see it.
func scanLine(text string, depth int, inBlock bool) (int, bool, bool) {
	quoted := false
	opened := false
	for i := 0; i < len(text); i++ {
		c := text[i]
		switch {
		case inBlock:
			if c == '*' && i+1 < len(text) && text[i+1] == '/' {
				inBlock = false
				i++
			}
		case quoted:
			if c == '\\' {
				i++
			} else if c == '"' {
				quoted = false
			}
		case c == '"':
			quoted = true
		case c == '/' && i+1 < len(text) && text[i+1] == '/':
			return depth, inBlock, opened
		case c == '/' && i+1 < len(text) && text[i+1] == '*':
			inBlock = true
			i++
		case c == '{':
			depth++
			opened = true
		case c == '}':
			if depth > 0 {
				depth--
			}
		}
	}
	return depth, inBlock, opened
}

// nodeName returns the identifier that opens a node line. It returns empty for
// a blank line, a comment and a line that starts with no identifier, because
// none of those is a node the patch may touch. Leading whitespace is allowed:
// KDL nests by brace, so an indented line at depth 0 is still top level, and
// topLevel is what keeps a line inside a block out.
func nodeName(text string) string {
	start := nodeStart(text)
	if start == len(text) || strings.HasPrefix(text[start:], "//") || strings.HasPrefix(text[start:], "/*") {
		return ""
	}
	i := start
	for i < len(text) && isNameByte(text[i]) {
		i++
	}
	return text[start:i]
}

// nodeStart is the index of the line's first byte past its indentation.
func nodeStart(text string) int {
	i := 0
	for i < len(text) && (text[i] == ' ' || text[i] == '\t') {
		i++
	}
	return i
}

// isNameByte reports whether c can stand in a config node name.
func isNameByte(c byte) bool {
	switch {
	case c >= 'a' && c <= 'z':
		return true
	case c >= 'A' && c <= 'Z':
		return true
	case c >= '0' && c <= '9':
		return true
	case c == '_' || c == '-':
		return true
	}
	return false
}

// opensBlock reports whether the line opens a brace block, so a scalar patch on
// it would drop the body the brace carries. A brace inside a quoted value or a
// comment is not a block, so a diff-command that prints one and a scalar whose
// comment mentions one both stay patchable. A block that opens and closes on the
// same line counts: rewriting that line would drop its body. scanLine already
// knows all three shapes, so the block test is its verdict on the line.
func opensBlock(text string) bool {
	_, _, opened := scanLine(text, 0, false)
	return opened
}

// replaceNode writes one node line: the line's indentation, the node, one
// space, the value and the line's trailing comment when it carries one, byte
// for byte.
func replaceNode(text, node, value string) string {
	start := nodeStart(text)
	return text[:start] + node + " " + value + trailingComment(text[start+len(node):])
}

// trailingComment returns the comment part of a line's remainder, with the
// whitespace that separates it from the value. It reads both comment shapes,
// the line comment and the block comment. It returns empty when the remainder
// carries no comment.
func trailingComment(rest string) string {
	quoted := false
	for i := 0; i < len(rest); i++ {
		c := rest[i]
		switch {
		case quoted && c == '\\':
			i++
		case c == '"':
			quoted = !quoted
		case !quoted && c == '/' && i+1 < len(rest) && (rest[i+1] == '/' || rest[i+1] == '*'):
			j := i
			for j > 0 && (rest[j-1] == ' ' || rest[j-1] == '\t') {
				j--
			}
			return rest[j:]
		}
	}
	return ""
}

// appendNode writes a missing node at the end of the text, so every line the
// file already holds keeps its place. The new line takes the file's own line
// ending, so a CRLF file stays CRLF throughout.
func appendNode(lines []line, node, value string) []line {
	added := line{text: node + " " + value, eol: lineEnding(lines)}
	if len(lines) == 0 {
		return []line{added}
	}
	last := &lines[len(lines)-1]
	if last.text == "" && last.eol == "" {
		// The text ends with a newline, so its trailing empty row is the place
		// the new node lands: no blank line opens above it.
		lines[len(lines)-1] = added
		return lines
	}
	if last.eol == "" {
		last.eol = added.eol
	}
	return append(lines, added)
}

// lineEnding is the ending the text uses: the last one it carries, and a plain
// newline for a text with none.
func lineEnding(lines []line) string {
	for i := len(lines) - 1; i >= 0; i-- {
		if lines[i].eol != "" {
			return lines[i].eol
		}
	}
	return "\n"
}
