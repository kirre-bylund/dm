package configwrite

import "testing"

// TestPatchReplacesOneLine proves a change rewrites the node's own line and
// leaves every other byte alone, the blank lines, the comments and the block
// bodies included.
func TestPatchReplacesOneLine(t *testing.T) {
	src := `// dm config.
prefix "ctrl+b"

// padding keeps the pane content off the border.
padding 0

keymap "main" {
    "reload" "ctrl+r"
}
`
	want := `// dm config.
prefix "ctrl+b"

// padding keeps the pane content off the border.
padding 2

keymap "main" {
    "reload" "ctrl+r"
}
`
	got, err := Patch(src, []Change{{Node: "padding", Value: "2"}})
	if err != nil {
		t.Fatalf("Patch: %v", err)
	}
	if got != want {
		t.Fatalf("Patch =\n%s\nwant\n%s", got, want)
	}
}

// TestPatchKeepsATrailingComment proves the comment on the changed line itself
// survives the rewrite.
func TestPatchKeepsATrailingComment(t *testing.T) {
	src := "glyphs \"auto\"  // the chrome vocabulary\npadding 0\n"
	want := "glyphs \"nerd\"  // the chrome vocabulary\npadding 0\n"
	got, err := Patch(src, []Change{{Node: "glyphs", Value: `"nerd"`}})
	if err != nil {
		t.Fatalf("Patch: %v", err)
	}
	if got != want {
		t.Fatalf("Patch = %q, want %q", got, want)
	}
}

// TestPatchInsertsAMissingNode proves a node the text does not carry lands at
// the end, after every line the file already holds.
func TestPatchInsertsAMissingNode(t *testing.T) {
	cases := []struct{ name, src, want string }{
		{"with-newline", "prefix \"ctrl+b\"\n", "prefix \"ctrl+b\"\ntheme \"hex\"\n"},
		{"without-newline", "prefix \"ctrl+b\"", "prefix \"ctrl+b\"\ntheme \"hex\"\n"},
		{"empty", "", "theme \"hex\"\n"},
		{"blank-tail", "prefix \"ctrl+b\"\n\n", "prefix \"ctrl+b\"\n\ntheme \"hex\"\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := Patch(c.src, []Change{{Node: "theme", Value: `"hex"`}})
			if err != nil {
				t.Fatalf("Patch: %v", err)
			}
			if got != c.want {
				t.Fatalf("Patch = %q, want %q", got, c.want)
			}
		})
	}
}

// TestPatchDeletesANode proves an empty value removes the node's line and only
// that line.
func TestPatchDeletesANode(t *testing.T) {
	src := "prefix \"ctrl+b\"\ntheme \"hex\"\npadding 0\n"
	want := "prefix \"ctrl+b\"\npadding 0\n"
	got, err := Patch(src, []Change{{Node: "theme", Value: ""}})
	if err != nil {
		t.Fatalf("Patch: %v", err)
	}
	if got != want {
		t.Fatalf("Patch = %q, want %q", got, want)
	}
}

// TestPatchLeavesANestedLineAlone proves a keymap row that names the node is
// not the node: only the column 0 line is patched.
func TestPatchLeavesANestedLineAlone(t *testing.T) {
	src := "keymap \"main\" {\n    \"settings\" \",\"\n}\n"
	got, err := Patch(src, []Change{{Node: "settings", Value: `"x"`}})
	if err != nil {
		t.Fatalf("Patch: %v", err)
	}
	if want := src + "settings \"x\"\n"; got != want {
		t.Fatalf("Patch = %q, want %q", got, want)
	}
}

// TestPatchRefusesABlockNode proves a node whose line opens a brace block is
// refused, and the text comes back unchanged, because replacing the line would
// drop the body.
func TestPatchRefusesABlockNode(t *testing.T) {
	for _, src := range []string{
		"keymap \"main\" {\n    \"reload\" \"ctrl+r\"\n}\n",
		"command \"tests\" {\n    run \"go test ./...\"\n}\n",
		"plugin \"side\" {\n    where \"split\"\n}\n",
	} {
		if _, err := Patch(src, []Change{{Node: nodeName(src), Value: `"x"`}}); err == nil {
			t.Fatalf("Patch accepted a patch of the block line %q", src)
		}
	}
}

// TestPatchRefusesADuplicateNode proves a node that appears twice at top level
// is refused: the patch cannot know which scalar the reader meant.
func TestPatchRefusesADuplicateNode(t *testing.T) {
	src := "padding 0\nprefix \"ctrl+b\"\npadding 2\n"
	_, err := Patch(src, []Change{{Node: "padding", Value: "1"}})
	if err == nil {
		t.Fatal("Patch accepted a duplicate node")
	}
}

// TestPatchRefusesAnEmptyNodeAndALineBreak proves the two malformed changes are
// refused rather than written into the file.
func TestPatchRefusesAnEmptyNodeAndALineBreak(t *testing.T) {
	if _, err := Patch("padding 0\n", []Change{{Value: "1"}}); err == nil {
		t.Fatal("Patch accepted a change that names no node")
	}
	if _, err := Patch("padding 0\n", []Change{{Node: "padding", Value: "1\nkeymap \"main\" {\n}"}}); err == nil {
		t.Fatal("Patch accepted a value carrying a line break")
	}
}

// TestPatchKeepsCRLF proves a file with Windows line endings keeps them.
func TestPatchKeepsCRLF(t *testing.T) {
	got, err := Patch("padding 0\r\nprefix \"ctrl+b\"\r\n", []Change{{Node: "padding", Value: "3"}})
	if err != nil {
		t.Fatalf("Patch: %v", err)
	}
	if want := "padding 3\r\nprefix \"ctrl+b\"\r\n"; got != want {
		t.Fatalf("Patch = %q, want %q", got, want)
	}
}

// TestPatchKeepsABlockComment proves a /* */ comment on the changed line
// survives the rewrite, the way a line comment does.
func TestPatchKeepsABlockComment(t *testing.T) {
	src := "padding 0 /* keeps content off the border */\nprefix \"ctrl+b\"\n"
	want := "padding 2 /* keeps content off the border */\nprefix \"ctrl+b\"\n"
	got, err := Patch(src, []Change{{Node: "padding", Value: "2"}})
	if err != nil {
		t.Fatalf("Patch: %v", err)
	}
	if got != want {
		t.Fatalf("Patch = %q, want %q", got, want)
	}
}

// TestPatchLeavesABlockBodyAlone proves KDL nests by brace, not by indent: a
// column 0 line inside a command block is not a top-level node, so the patch
// neither rewrites it nor counts it as a duplicate.
func TestPatchLeavesABlockBodyAlone(t *testing.T) {
	src := "command \"p\" {\nrun \"go test\"\npadding 0\n}\npadding 1\n"
	got, err := Patch(src, []Change{{Node: "padding", Value: "2"}})
	if err != nil {
		t.Fatalf("Patch: %v", err)
	}
	if want := "command \"p\" {\nrun \"go test\"\npadding 0\n}\npadding 2\n"; got != want {
		t.Fatalf("Patch = %q, want %q", got, want)
	}
}

// TestPatchInsertsWithTheFileLineEnding proves an inserted node takes the
// ending the file already uses.
func TestPatchInsertsWithTheFileLineEnding(t *testing.T) {
	got, err := Patch("padding 0\r\n", []Change{{Node: "theme", Value: `"hex"`}})
	if err != nil {
		t.Fatalf("Patch: %v", err)
	}
	if want := "padding 0\r\ntheme \"hex\"\r\n"; got != want {
		t.Fatalf("Patch = %q, want %q", got, want)
	}
}

// TestPatchKeepsABraceInAComment proves a brace inside a comment is not a
// block opener: the line stays a scalar and the comment survives.
func TestPatchKeepsABraceInAComment(t *testing.T) {
	cases := []struct{ name, src, want string }{
		{
			"line-comment",
			"padding 0 // keep {border} room\n",
			"padding 2 // keep {border} room\n",
		},
		{
			"block-comment",
			"padding 0 /* keep {border} room */\n",
			"padding 2 /* keep {border} room */\n",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := Patch(c.src, []Change{{Node: "padding", Value: "2"}})
			if err != nil {
				t.Fatalf("Patch: %v", err)
			}
			if got != c.want {
				t.Fatalf("Patch = %q, want %q", got, c.want)
			}
		})
	}
}

// TestPatchReplacesAnIndentedTopLevelNode proves a top-level node indented with
// spaces or tabs is the same node: the patch replaces its line and keeps the
// indentation instead of appending a duplicate.
func TestPatchReplacesAnIndentedTopLevelNode(t *testing.T) {
	cases := []struct{ name, src, want string }{
		{"spaces", "  padding 0\n", "  padding 2\n"},
		{"tab", "\tpadding 0\n", "\tpadding 2\n"},
		{"mixed", " \t padding 0 // note\n", " \t padding 2 // note\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := Patch(c.src, []Change{{Node: "padding", Value: "2"}})
			if err != nil {
				t.Fatalf("Patch: %v", err)
			}
			if got != c.want {
				t.Fatalf("Patch = %q, want %q", got, c.want)
			}
		})
	}
}

// TestPatchRefusesAOneLineBlock proves a block that opens and closes on one
// line is refused: rewriting that line would drop the body it carries.
func TestPatchRefusesAOneLineBlock(t *testing.T) {
	for _, src := range []string{
		"command \"tests\" { run \"go test ./...\" }\n",
		"keymap \"main\" { \"reload\" \"ctrl+r\" }\n",
	} {
		if _, err := Patch(src, []Change{{Node: nodeName(src), Value: `"x"`}}); err == nil {
			t.Fatalf("Patch accepted a patch of the one-line block %q", src)
		}
	}
}

// TestPatchPatchesAQuotedBrace proves a brace inside a quoted value is not a
// block opener: the line stays a scalar.
func TestPatchPatchesAQuotedBrace(t *testing.T) {
	got, err := Patch("diff-command \"jq '{a}'\"\n", []Change{{Node: "diff-command", Value: `"jq '{b}'"`}})
	if err != nil {
		t.Fatalf("Patch: %v", err)
	}
	if want := "diff-command \"jq '{b}'\"\n"; got != want {
		t.Fatalf("Patch = %q, want %q", got, want)
	}
}
