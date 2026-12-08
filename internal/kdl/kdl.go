// Package kdl is the minimal KDL tokenizer shared by the keymap and theme
// loaders.
package kdl

import (
	"fmt"
	"strings"
)

// Kind is the kind of a KDL token.
type Kind int

const (
	Ident Kind = iota
	String
	LBrace
	RBrace
	EOF
)

// blockText is the delimiter of a multi-line string. Three quotes open it and
// the next three close it, and the text between them is raw.
const blockText = `"""`

// Token is one KDL token with the line it started on and its bytes in the
// source. Offset is the first byte and End is one past the last byte, so a
// reader can slice a node's own text out of src. Bol reports whether the token
// is the first one on its line, so a reader can tell a node name from a bare
// value on the line above it.
type Token struct {
	Kind   Kind
	Value  string
	Line   int
	Bol    bool
	Offset int
	End    int
}

// Scan splits src into tokens. It accepts comments and blank lines. It is
// the minimal scanner for the frozen keymap shape.
func Scan(src string) ([]Token, error) {
	s := scanner{src: src, line: 1, atBOL: true}
	if err := s.run(); err != nil {
		return nil, err
	}
	s.toks = append(s.toks, Token{Kind: EOF, Line: s.line, Offset: len(s.src), End: len(s.src)})
	return s.toks, nil
}

// scanner is Scan's place in src: the offset, the line it sits on, whether the
// next token starts its line, and the tokens emitted so far.
type scanner struct {
	src   string
	i     int
	line  int
	atBOL bool
	toks  []Token
}

// run skips or scans one run at a time until src ends.
func (s *scanner) run() error {
	for s.i < len(s.src) {
		c := s.src[s.i]
		switch {
		case c == '\n':
			s.line++
			s.atBOL = true
			s.i++
		case c == ' ' || c == '\t' || c == '\r':
			s.i++
		case c == '/' && s.at(1) == '/':
			s.skipLineComment()
		case c == '/' && s.at(1) == '*':
			if err := s.skipBlockComment(); err != nil {
				return err
			}
		case c == '{':
			s.emit(Token{Kind: LBrace, Value: "{", Line: s.line, Offset: s.i, End: s.i + 1})
			s.i++
		case c == '}':
			s.emit(Token{Kind: RBrace, Value: "}", Line: s.line, Offset: s.i, End: s.i + 1})
			s.i++
		case c == '"' && s.at(1) == '"' && s.at(2) == '"':
			if err := s.scanMultiline(); err != nil {
				return err
			}
		case c == '"':
			if err := s.scanString(); err != nil {
				return err
			}
		default:
			if err := s.scanIdent(); err != nil {
				return err
			}
		}
	}
	return nil
}

// at is the byte n past the offset, and zero past the end of src.
func (s *scanner) at(n int) byte {
	if s.i+n >= len(s.src) {
		return 0
	}
	return s.src[s.i+n]
}

// emit appends one token and records whether it starts its line.
func (s *scanner) emit(t Token) {
	t.Bol = s.atBOL
	s.atBOL = false
	s.toks = append(s.toks, t)
}

// skipLineComment moves past a // comment to the end of its line.
func (s *scanner) skipLineComment() {
	for s.i < len(s.src) && s.src[s.i] != '\n' {
		s.i++
	}
}

// skipBlockComment moves past a /* */ comment and counts the lines it spans.
func (s *scanner) skipBlockComment() error {
	start := s.line
	s.i += 2
	for s.i < len(s.src) {
		if s.src[s.i] == '*' && s.at(1) == '/' {
			s.i += 2
			return nil
		}
		if s.src[s.i] == '\n' {
			s.line++
		}
		s.i++
	}
	return fmt.Errorf("line %d: unterminated block comment", start)
}

// scanString reads one quoted string, honouring its escapes, and emits it.
func (s *scanner) scanString() error {
	start := s.line
	offset := s.i
	s.i++
	var b strings.Builder
	for s.i < len(s.src) {
		ch := s.src[s.i]
		if ch == '\\' && s.i+1 < len(s.src) {
			s.i++
			s.writeEscape(&b)
			s.i++
			continue
		}
		if ch == '"' {
			s.i++
			s.emit(Token{Kind: String, Value: b.String(), Line: start, Offset: offset, End: s.i})
			return nil
		}
		if ch == '\n' {
			s.line++
		}
		b.WriteByte(ch)
		s.i++
	}
	return fmt.Errorf("line %d: unterminated string", start)
}

// writeEscape writes the byte an escape stands for, and counts the line a
// backslash-newline spans.
func (s *scanner) writeEscape(b *strings.Builder) {
	switch s.src[s.i] {
	case 'n':
		b.WriteByte('\n')
	case 't':
		b.WriteByte('\t')
	case 'r':
		b.WriteByte('\r')
	case '"':
		b.WriteByte('"')
	case '\\':
		b.WriteByte('\\')
	case '\n':
		s.line++
		b.WriteByte('\n')
	default:
		b.WriteByte(s.src[s.i])
	}
}

// scanMultiline reads one `"""` string and emits it. The text between the
// delimiters is raw: no escape stands for anything, so a backslash and a quote
// inside it are the bytes written. It counts every line it spans, so the rest
// of the file keeps its own line numbers.
func (s *scanner) scanMultiline() error {
	start := s.line
	offset := s.i
	s.i += len(blockText)
	begin := s.i
	for s.i < len(s.src) {
		if s.src[s.i] == '"' && s.at(1) == '"' && s.at(2) == '"' {
			raw := s.src[begin:s.i]
			s.i += len(blockText)
			s.emit(Token{Kind: String, Value: dedent(raw), Line: start, Offset: offset, End: s.i})
			return nil
		}
		if s.src[s.i] == '\n' {
			s.line++
		}
		s.i++
	}
	return fmt.Errorf("line %d: unterminated multi-line string", start)
}

// dedent reads the text between two `"""` delimiters as the value it means. It
// drops the newline the opening delimiter ends, strips the longest leading
// whitespace the lines with content share, and drops the blank last line the
// closing delimiter sits under. A first line that began on the delimiter's own
// line is left as it is, and a last line with content stays: a block written on
// one line has neither a dedent nor a dropped line.
func dedent(raw string) string {
	lines := strings.Split(raw, "\n")
	// The opening delimiter ends its line; the value starts on the next one.
	// A value that starts on the delimiter's line keeps that line unindented.
	keepFirst := lines[0] != ""
	if !keepFirst {
		lines = lines[1:]
	}
	pad := commonIndent(lines, keepFirst)
	for i := range lines {
		if keepFirst && i == 0 {
			continue
		}
		lines[i] = stripIndent(lines[i], pad)
	}
	if n := len(lines); n > 0 && strings.TrimSpace(lines[n-1]) == "" {
		lines = lines[:n-1]
	}
	return strings.Join(lines, "\n")
}

// commonIndent is the longest leading whitespace every line with content
// shares. A blank line does not narrow it, because a blank line carries no
// content to dedent.
func commonIndent(lines []string, keepFirst bool) string {
	pad, found := "", false
	for i, line := range lines {
		if keepFirst && i == 0 {
			continue
		}
		if strings.TrimSpace(line) == "" {
			continue
		}
		lead := line[:len(line)-len(strings.TrimLeft(line, " \t"))]
		if !found {
			pad, found = lead, true
			continue
		}
		pad = sharedPrefix(pad, lead)
	}
	return pad
}

// sharedPrefix is the bytes two strings start with.
func sharedPrefix(a, b string) string {
	n := 0
	for n < len(a) && n < len(b) && a[n] == b[n] {
		n++
	}
	return a[:n]
}

// stripIndent drops the common indent from one line. A line too shallow to
// carry it is blank, so it keeps only the whitespace the common indent did not
// claim.
func stripIndent(line, pad string) string {
	if strings.HasPrefix(line, pad) {
		return line[len(pad):]
	}
	return strings.TrimLeft(line, " \t")
}

// scanIdent reads one bare word up to a delimiter and emits it.
func (s *scanner) scanIdent() error {
	start := s.i
	line := s.line
	for s.i < len(s.src) {
		ch := s.src[s.i]
		if ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r' || ch == '{' || ch == '}' || ch == '"' {
			break
		}
		if ch == '/' && (s.at(1) == '/' || s.at(1) == '*') {
			break
		}
		s.i++
	}
	if s.i == start {
		return fmt.Errorf("line %d: unexpected character %q", s.line, s.src[s.i])
	}
	s.emit(Token{Kind: Ident, Value: s.src[start:s.i], Line: line, Offset: start, End: s.i})
	return nil
}
