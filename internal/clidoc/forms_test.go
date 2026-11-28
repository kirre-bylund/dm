package clidoc

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strings"
	"testing"

	"dm/internal/form"
)

// TestFormPageNamesEveryKind: the vocabulary is closed, so a kind internal/form
// gains without a row here would ship a page that cannot describe it.
func TestFormPageNamesEveryKind(t *testing.T) {
	t.Parallel()
	kinds := []string{
		form.KindText, form.KindNumber, form.KindToggle, form.KindChoice,
		form.KindMulti, form.KindRange, form.KindColour, form.KindNote,
	}
	documented := map[string]bool{}
	for _, k := range formKinds {
		documented[k.kind] = true
	}
	for _, k := range kinds {
		if !documented[k] {
			t.Errorf("kind %q has no row on the forms page", k)
		}
	}
	if len(formKinds) != len(kinds) {
		t.Errorf("the forms page carries %d kinds, internal/form defines %d", len(formKinds), len(kinds))
	}
}

// TestFormPageNamesEveryCode reads the code constants out of internal/form, so
// the refusal table cannot rot behind the package.
func TestFormPageNamesEveryCode(t *testing.T) {
	t.Parallel()
	codes := codeConstants(t, "../form/form.go")
	documented := map[string]bool{}
	for _, c := range formCodes {
		documented[c.code] = true
	}
	for _, c := range codes {
		if !documented[c] {
			t.Errorf("form code %q has no row on the forms page", c)
		}
	}
	if len(formCodes) != len(codes) {
		t.Errorf("the forms page carries %d codes, internal/form defines %d", len(formCodes), len(codes))
	}
}

// codeConstants is every `Code*` string constant declared in one Go file.
func codeConstants(t *testing.T, path string) []string {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
	if err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	var out []string
	ast.Inspect(file, func(n ast.Node) bool {
		decl, ok := n.(*ast.GenDecl)
		if !ok || decl.Tok != token.CONST {
			return true
		}
		for _, spec := range decl.Specs {
			vs, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			for _, name := range vs.Names {
				if !strings.HasPrefix(name.Name, "Code") {
					continue
				}
				lit, ok := name.Obj.Decl.(*ast.ValueSpec)
				if !ok || len(lit.Values) == 0 {
					continue
				}
				bl, ok := lit.Values[0].(*ast.BasicLit)
				if !ok || bl.Kind != token.STRING {
					continue
				}
				out = append(out, strings.Trim(bl.Value, `"`))
			}
		}
		return true
	})
	if len(out) == 0 {
		t.Fatalf("no code constants found in %s", path)
	}
	return out
}

// TestFormPageRenders: the three renderers each carry the vocabulary, the JSON
// shapes and the codes, so one section lands everywhere a reader looks.
func TestFormPageRenders(t *testing.T) {
	t.Parallel()
	pages := map[string]string{
		"the man page":  ManPage(),
		"llms.txt":      LLMsText(),
		"the HTML page": HTMLPage(),
	}
	for name, page := range pages {
		for _, k := range formKinds {
			if !strings.Contains(page, k.kind) {
				t.Errorf("%s does not name kind %q", name, k.kind)
			}
		}
		for _, c := range formCodes {
			// llms.txt carries the codes as one line, the others as rows.
			if !strings.Contains(page, c.code) {
				t.Errorf("%s does not name form code %q", name, c.code)
			}
		}
		for _, j := range formJSONs {
			if !strings.Contains(page, j.verb) {
				t.Errorf("%s does not name %q", name, j.verb)
			}
		}
	}
}

// TestFormsPageNamesEveryKindAndCode: docs/guide/forms.md is the page a caller reads
// before writing a document, so it cannot rot behind the package either. The
// page is prose, not a table, but the same rule holds: a kind or a code that
// lands undocumented is a finding.
func TestFormsPageNamesEveryKindAndCode(t *testing.T) {
	t.Parallel()
	page, err := os.ReadFile("../../docs/guide/forms.md")
	if err != nil {
		t.Fatalf("read docs/guide/forms.md: %v", err)
	}
	text := string(page)
	for _, k := range formKinds {
		if !strings.Contains(text, "`"+k.kind+"`") {
			t.Errorf("docs/guide/forms.md does not name kind %q", k.kind)
		}
	}
	for _, c := range formCodes {
		if !strings.Contains(text, "`"+c.code+"`") {
			t.Errorf("docs/guide/forms.md does not name form code %q", c.code)
		}
	}
	for _, j := range formJSONs {
		if !strings.Contains(text, j.verb) {
			t.Errorf("docs/guide/forms.md does not name %q", j.verb)
		}
	}
}
