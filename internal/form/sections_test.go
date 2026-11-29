package form

// The section rules: every field names a tab or none does, one section's fields
// sit together, each name is a short label and one form draws a bounded number
// of tabs. The answer shape is the same flattened object whatever the tabs say.

import (
	"encoding/json"
	"strings"
	"testing"
)

// sectionField is one text field under a named section.
func sectionField(name, section string) Field {
	return Field{Name: name, Kind: KindText, Label: name, Section: section}
}

// TestValidateOpenRefusesAMixedSectionForm: one field naming a tab and another
// naming none is a mistake the caller fixes, not a tab with a blank label.
func TestValidateOpenRefusesAMixedSectionForm(t *testing.T) {
	t.Parallel()
	req := &OpenReq{AskedBy: "pi", Fields: []Field{
		sectionField("one", "A"),
		sectionField("two", ""),
	}}
	err := ValidateOpen(req)
	if !CodeIs(err, CodeMissingSection) {
		t.Fatalf("ValidateOpen = %v, want %s", err, CodeMissingSection)
	}
}

// TestValidateOpenRefusesASectionThatComesBack: a tab owns one run of fields in
// declaration order, so a name after another section is refused.
func TestValidateOpenRefusesASectionThatComesBack(t *testing.T) {
	t.Parallel()
	req := &OpenReq{AskedBy: "pi", Fields: []Field{
		sectionField("one", "A"),
		sectionField("two", "B"),
		sectionField("three", "A"),
	}}
	err := ValidateOpen(req)
	if !CodeIs(err, CodeBadSection) {
		t.Fatalf("ValidateOpen = %v, want %s", err, CodeBadSection)
	}
}

// TestValidateOpenRefusesTooManySections: the strip has a row, so the tabs are
// capped and the refusal is the form_full one the other caps use.
func TestValidateOpenRefusesTooManySections(t *testing.T) {
	t.Parallel()
	fields := make([]Field, 0, MaxSections+1)
	for i := 0; i <= MaxSections; i++ {
		fields = append(fields, sectionField("f"+string(rune('a'+i)), "S"+string(rune('a'+i))))
	}
	err := ValidateOpen(&OpenReq{AskedBy: "pi", Fields: fields})
	if !CodeIs(err, CodeFormFull) {
		t.Fatalf("ValidateOpen = %v, want %s", err, CodeFormFull)
	}
}

// TestSectionNameShape: a tab label is trimmed, 1 to MaxSection bytes and free
// of control characters.
func TestSectionNameShape(t *testing.T) {
	t.Parallel()
	good := strings.Repeat("a", MaxSection)
	if err := ValidateOpen(&OpenReq{AskedBy: "pi", Fields: []Field{
		sectionField("one", "  "+good+"  "),
		sectionField("two", good),
	}}); err != nil {
		t.Fatalf("a trimmed 32-byte section name was refused: %v", err)
	}
	cases := []struct {
		name    string
		section string
	}{
		{"blank", "   "},
		{"long", strings.Repeat("a", MaxSection+1)},
		{"control", "A\tB"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := ValidateOpen(&OpenReq{AskedBy: "pi", Fields: []Field{
				sectionField("one", c.section),
			}})
			if !CodeIs(err, CodeBadSection) {
				t.Fatalf("ValidateOpen = %v, want %s", err, CodeBadSection)
			}
		})
	}
}

// TestSectionsDoNotChangeTheAnswer: a section is a tab, not a key. The answer is
// the same flat object, keyed by field name, whether the fields name a section
// or not.
func TestSectionsDoNotChangeTheAnswer(t *testing.T) {
	t.Parallel()
	fields := []Field{
		sectionField("host", "Server"),
		{Name: "cache", Kind: KindToggle, Label: "Cache", Section: "Server"},
		{Name: "mode", Kind: KindChoice, Label: "Mode", Options: []Option{"solo", "team"}, Section: "Job"},
	}
	if err := ValidateOpen(&OpenReq{AskedBy: "pi", Fields: fields}); err != nil {
		t.Fatalf("ValidateOpen: %v", err)
	}
	raw := `{"values":{"host":"dm","cache":true,"mode":"team"}}`
	var req AnswerReq
	if err := json.Unmarshal([]byte(raw), &req); err != nil {
		t.Fatalf("decode the answer: %v", err)
	}
	if err := ValidateAnswer(fields, &req); err != nil {
		t.Fatalf("ValidateAnswer: %v", err)
	}
	if len(req.Values) != 3 {
		t.Fatalf("the answer carries %d values, want the three field keys", len(req.Values))
	}
	for _, key := range []string{"host", "cache", "mode"} {
		if _, ok := req.Values[key]; !ok {
			t.Errorf("the answer lost key %q", key)
		}
	}
}
