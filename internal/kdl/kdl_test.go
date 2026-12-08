package kdl

import (
	"reflect"
	"strings"
	"testing"
)

func scanTokens(t *testing.T, src string) []Token {
	t.Helper()
	toks, err := Scan(src)
	if err != nil {
		t.Fatalf("Scan(%q) unexpected error: %v", src, err)
	}
	// A table of tokens states the scan's shape. The byte offsets have their
	// own test, so they are cleared here.
	for i := range toks {
		toks[i].Offset, toks[i].End = 0, 0
	}
	return toks
}

func TestScanEmptyAndBlank(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want []Token
	}{
		{"empty", "", []Token{{Kind: EOF, Line: 1}}},
		{"blank lines", "\n\n\n", []Token{{Kind: EOF, Line: 4}}},
		{"whitespace only", " \t \r\n  \t", []Token{{Kind: EOF, Line: 2}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := scanTokens(t, tt.src)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Scan(%q) = %v, want %v", tt.src, got, tt.want)
			}
		})
	}
}

func TestScanIdents(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want []Token
	}{
		{"single ident", "palette", []Token{
			{Kind: Ident, Value: "palette", Line: 1, Bol: true},
			{Kind: EOF, Line: 1},
		}},
		{"idents on one line", "accents  {\n}", []Token{
			{Kind: Ident, Value: "accents", Line: 1, Bol: true},
			{Kind: LBrace, Value: "{", Line: 1},
			{Kind: RBrace, Value: "}", Line: 2, Bol: true},
			{Kind: EOF, Line: 2},
		}},
		{"ident stops at brace", "glyphs{", []Token{
			{Kind: Ident, Value: "glyphs", Line: 1, Bol: true},
			{Kind: LBrace, Value: "{", Line: 1},
			{Kind: EOF, Line: 1},
		}},
		{"ident stops at quote", "states\"x\"", []Token{
			{Kind: Ident, Value: "states", Line: 1, Bol: true},
			{Kind: String, Value: "x", Line: 1},
			{Kind: EOF, Line: 1},
		}},
		{"ident keeps punctuation", "#101014,-", []Token{
			{Kind: Ident, Value: "#101014,-", Line: 1, Bol: true},
			{Kind: EOF, Line: 1},
		}},
		{"line numbers across lines", "a\nbb {\nccc\n}", []Token{
			{Kind: Ident, Value: "a", Line: 1, Bol: true},
			{Kind: Ident, Value: "bb", Line: 2, Bol: true},
			{Kind: LBrace, Value: "{", Line: 2},
			{Kind: Ident, Value: "ccc", Line: 3, Bol: true},
			{Kind: RBrace, Value: "}", Line: 4, Bol: true},
			{Kind: EOF, Line: 4},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := scanTokens(t, tt.src)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Scan(%q) = %v, want %v", tt.src, got, tt.want)
			}
		})
	}
}

func TestScanStrings(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want string
	}{
		{"plain", `"rail-bg"`, "rail-bg"},
		{"empty", `""`, ""},
		{"escape n t r", `"a\nb\tc\rd"`, "a\nb\tc\rd"},
		{"escaped quote and backslash", `"e\"f\\g"`, `e"f\g`},
		{"unknown escape keeps char", `"a\qb"`, "aqb"},
		{"inner braces are literal", `"{}"`, "{}"},
		{"theme colour value", `"#f0b84a"`, "#f0b84a"},
		{"glyph unicode", `"●"`, "●"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := scanTokens(t, tt.src)
			want := []Token{{Kind: String, Value: tt.want, Line: 1, Bol: true}, {Kind: EOF, Line: 1}}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("Scan(%q) = %v, want %v", tt.src, got, want)
			}
		})
	}
}

func TestScanStringLines(t *testing.T) {
	// A literal newline inside a string is kept in the value and counted.
	src := "states {\n\"a\nb\" x\n}"
	got := scanTokens(t, src)
	want := []Token{
		{Kind: Ident, Value: "states", Line: 1, Bol: true},
		{Kind: LBrace, Value: "{", Line: 1},
		{Kind: String, Value: "a\nb", Line: 2, Bol: true},
		{Kind: Ident, Value: "x", Line: 3},
		{Kind: RBrace, Value: "}", Line: 4, Bol: true},
		{Kind: EOF, Line: 4},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Scan multiline string = %v, want %v", got, want)
	}
}

func TestScanLineComments(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want []Token
	}{
		{"comment line then code", "// dark theme\npalette", []Token{
			{Kind: Ident, Value: "palette", Line: 2, Bol: true},
			{Kind: EOF, Line: 2},
		}},
		{"comment swallows rest of line", "a// c { \"x\"\nb", []Token{
			{Kind: Ident, Value: "a", Line: 1, Bol: true},
			{Kind: Ident, Value: "b", Line: 2, Bol: true},
			{Kind: EOF, Line: 2},
		}},
		{"comment at end without newline", "a// tail", []Token{
			{Kind: Ident, Value: "a", Line: 1, Bol: true},
			{Kind: EOF, Line: 1},
		}},
		{"comment only file", "// nothing here", []Token{
			{Kind: EOF, Line: 1},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := scanTokens(t, tt.src)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Scan(%q) = %v, want %v", tt.src, got, tt.want)
			}
		})
	}
}

func TestScanBlockComments(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want []Token
	}{
		{"single line", "a/* c */b", []Token{
			{Kind: Ident, Value: "a", Line: 1, Bol: true},
			{Kind: Ident, Value: "b", Line: 1},
			{Kind: EOF, Line: 1},
		}},
		{"multiline counts lines", "a\n/* x\ny\nz */\nb", []Token{
			{Kind: Ident, Value: "a", Line: 1, Bol: true},
			{Kind: Ident, Value: "b", Line: 5, Bol: true},
			{Kind: EOF, Line: 5},
		}},
		{"star slash inside needs no space", "/*x*/a", []Token{
			{Kind: Ident, Value: "a", Line: 1, Bol: true},
			{Kind: EOF, Line: 1},
		}},
		{"block comment at end without newline", "a/* tail */", []Token{
			{Kind: Ident, Value: "a", Line: 1, Bol: true},
			{Kind: EOF, Line: 1},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := scanTokens(t, tt.src)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Scan(%q) = %v, want %v", tt.src, got, tt.want)
			}
		})
	}
}

func TestScanBlockCommentUnterminated(t *testing.T) {
	tests := []struct {
		name    string
		src     string
		wantErr string
	}{
		{"single line", "a /* oops", "line 1: unterminated block comment"},
		{"start line reported", "\n\n/* x\ny", "line 3: unterminated block comment"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			toks, err := Scan(tt.src)
			if err == nil || err.Error() != tt.wantErr {
				t.Errorf("Scan(%q) error = %v, want %q", tt.src, err, tt.wantErr)
			}
			if toks != nil {
				t.Errorf("Scan(%q) on error should return nil tokens, got %v", tt.src, toks)
			}
		})
	}
}

func TestScanStringUnterminated(t *testing.T) {
	tests := []struct {
		name    string
		src     string
		wantErr string
	}{
		{"simple", "a \"oops", "line 1: unterminated string"},
		{"start line reported", "\n\"x\ny", "line 2: unterminated string"},
		{"trailing backslash at end of input", `"ab\`, "line 1: unterminated string"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			toks, err := Scan(tt.src)
			if err == nil || err.Error() != tt.wantErr {
				t.Errorf("Scan(%q) error = %v, want %q", tt.src, err, tt.wantErr)
			}
			if toks != nil {
				t.Errorf("Scan(%q) on error should return nil tokens, got %v", tt.src, toks)
			}
		})
	}
}

func TestScanNestedDocument(t *testing.T) {
	// A miniature of the real theme shape: nested blocks, quoted keys and
	// values, comments, blank lines.
	src := `// theme: mini
palette {
  "rail-bg" "#101014"
}

states {
  "working" { "glyph" "●" "colour" "#f0b84a" } // accent
}
`
	got := scanTokens(t, src)
	var kinds []Kind
	var strs []string
	for _, tok := range got {
		kinds = append(kinds, tok.Kind)
		if tok.Kind == String {
			strs = append(strs, tok.Value)
		}
	}
	wantKinds := []Kind{
		Ident, LBrace, String, String, RBrace,
		Ident, LBrace, String, LBrace, String, String, String, String, RBrace, RBrace,
		EOF,
	}
	if !reflect.DeepEqual(kinds, wantKinds) {
		t.Errorf("kind sequence = %v, want %v", kinds, wantKinds)
	}
	wantStrs := []string{"rail-bg", "#101014", "working", "glyph", "●", "colour", "#f0b84a"}
	if !reflect.DeepEqual(strs, wantStrs) {
		t.Errorf("strings = %q, want %q", strs, wantStrs)
	}
	// Every token line: brace structure and comments land where expected.
	last := got[len(got)-1]
	if last.Kind != EOF || last.Line != 9 {
		t.Errorf("EOF token = %+v, want line 9", last)
	}
	if got[14].Line != 8 { // closing brace of states, before the trailing blank line
		t.Errorf("closing brace line = %d, want 8", got[14].Line)
	}
}

func TestScanEscapedNewlineCountsLine(t *testing.T) {
	// A backslash before a newline must still count the line: every later
	// parse error in the file otherwise cites the wrong line.
	src := "prefix \"ctrl+b\"\nhelp \"a\\\nb\"\nbad-token"
	got := scanTokens(t, src)
	eof := got[len(got)-1]
	if eof.Kind != EOF || eof.Line != 4 {
		t.Errorf("EOF token = %+v, want line 4", eof)
	}
	id := got[len(got)-2]
	if id.Kind != Ident || id.Value != "bad-token" || id.Line != 4 {
		t.Errorf("token after escaped newline = %+v, want ident on line 4", id)
	}
}

func TestScanBolMarksLineStarts(t *testing.T) {
	// Bol marks the token each line starts with, so a reader can tell a
	// bare value on a node's own line from the next node on a new one.
	got := scanTokens(t, "a b\n c \"d\"\n\ne")
	want := []Token{
		{Kind: Ident, Value: "a", Line: 1, Bol: true},
		{Kind: Ident, Value: "b", Line: 1},
		{Kind: Ident, Value: "c", Line: 2, Bol: true},
		{Kind: String, Value: "d", Line: 2},
		{Kind: Ident, Value: "e", Line: 4, Bol: true},
		{Kind: EOF, Line: 4},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Scan bol = %v, want %v", got, want)
	}
}

// TestScanCarriesOffsets proves each token knows its own bytes, because a span
// edit slices the source it parsed.
func TestScanCarriesOffsets(t *testing.T) {
	src := "minion \"w1\" {\n    role \"worker\" /* note */\n}\n"
	toks, err := Scan(src)
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		kind        Kind
		offset, end int
	}{
		{Ident, 0, 6},
		{String, 7, 11},
		{LBrace, 12, 13},
		{Ident, 18, 22},
		{String, 23, 31},
		{RBrace, 43, 44},
		{EOF, 45, 45},
	}
	if len(toks) != len(want) {
		t.Fatalf("Scan read %d tokens, want %d: %v", len(toks), len(want), toks)
	}
	for i, w := range want {
		got := toks[i]
		if got.Kind != w.kind || got.Offset != w.offset || got.End != w.end {
			t.Fatalf("token %d = {%v %d..%d}, want {%v %d..%d}", i, got.Kind, got.Offset, got.End, w.kind, w.offset, w.end)
		}
		if src[got.Offset:got.End] == "" && got.Kind != EOF {
			t.Fatalf("token %d has an empty span", i)
		}
	}
	if src[toks[2].Offset:toks[4].End] != "{\n    role \"worker\"" {
		t.Fatalf("offsets do not slice the source: %q", src[toks[2].Offset:toks[4].End])
	}
}

// A `"""` value is read raw and dedented by KDL's rule. The EOF token's line
// proves the block's lines are counted, because every later error cites them.
func TestScanMultilineDedent(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want string
	}{
		{
			"opening newline dropped and the common indent stripped",
			`"""
    one
    two
    """`,
			"one\ntwo",
		},
		{
			"blank lines keep their place and do not narrow the indent",
			`"""
    one

    two
    """`,
			"one\n\ntwo",
		},
		{
			"the common indent is the longest one every line shares",
			`"""
            one
            two
            """`,
			"one\ntwo",
		},
		{
			"a line with no indent sets the common indent to nothing",
			`"""
    one
no indent
    two
    """`,
			"    one\nno indent\n    two",
		},
		{
			"quotes and backslashes are bytes, so they stay raw",
			`"""
    a "quoted" \n and C:\tmp
    """`,
			"a \"quoted\" \\n and C:\\tmp",
		},
		{
			"an extra blank line before the closing delimiter is a trailing newline",
			`"""
    one

    """`,
			"one\n",
		},
		{
			"a value that starts on the opening line keeps that line",
			`"""one
    two"""`,
			"one\ntwo",
		},
		{
			"a block written on one line is the text it holds",
			`"""one line"""`,
			"one line",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := scanTokens(t, tt.src)
			want := []Token{
				{Kind: String, Value: tt.want, Line: 1, Bol: true},
				{Kind: EOF, Line: strings.Count(tt.src, "\n") + 1},
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("Scan(%q) = %v, want %v", tt.src, got, want)
			}
		})
	}
}

// The token carries the whole block's bytes, so an editor can replace them, and
// the node after it keeps its own line number.
func TestScanMultilineCarriesSpanAndLines(t *testing.T) {
	src := "goal \"\"\"\n    one\n    two\n    \"\"\"\n    accept \"x\"\n"
	got := scanTokens(t, src)
	want := []Token{
		{Kind: Ident, Value: "goal", Line: 1, Bol: true},
		{Kind: String, Value: "one\ntwo", Line: 1},
		{Kind: Ident, Value: "accept", Line: 5, Bol: true},
		{Kind: String, Value: "x", Line: 5},
		{Kind: EOF, Line: 6},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Scan = %v, want %v", got, want)
	}
	toks, err := Scan(src)
	if err != nil {
		t.Fatal(err)
	}
	if toks[1].Offset != 5 || src[toks[1].Offset:toks[1].End] != "\"\"\"\n    one\n    two\n    \"\"\"" {
		t.Errorf("the block token does not slice its bytes: %q", src[toks[1].Offset:toks[1].End])
	}
}

func TestScanMultilineUnterminated(t *testing.T) {
	tests := []struct {
		name    string
		src     string
		wantErr string
	}{
		{"no closing delimiter", `"""abc`, "line 1: unterminated multi-line string"},
		{"start line reported", "\n\n\"\"\"\nabc", "line 3: unterminated multi-line string"},
		{"five quotes want a sixth", `"""""`, "line 1: unterminated multi-line string"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			toks, err := Scan(tt.src)
			if err == nil || err.Error() != tt.wantErr {
				t.Errorf("Scan(%q) error = %v, want %q", tt.src, err, tt.wantErr)
			}
			if toks != nil {
				t.Errorf("Scan(%q) on error should return nil tokens, got %v", tt.src, toks)
			}
		})
	}
}
