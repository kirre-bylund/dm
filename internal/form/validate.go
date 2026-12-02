package form

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Validate checks a stored request: its id, its pane, who asked, its fields and,
// when it carries one, its answer. A loader drops a request that fails this
// instead of failing the whole session, the way the box drops a bad entry.
func (r *Request) Validate() error {
	if err := CheckID(r.ID); err != nil {
		return err
	}
	if r.Pane == "" {
		return Refuse(CodeInvalidPayload, "pane is empty")
	}
	open := &OpenReq{Title: r.Title, AskedBy: r.AskedBy, Fields: r.Fields}
	if err := ValidateOpen(open); err != nil {
		return err
	}
	if r.Answer == nil {
		return nil
	}
	return ValidateAnswer(r.Fields, &AnswerReq{Cancel: r.Answer.Cancel, Values: r.Answer.Values})
}

// ValidateOpen applies the open rules: who asked, at least one field, and a
// field set a renderer can paint. A declared default is checked against its own
// kind, so a caller cannot open a form that already breaks its own rules.
// Required is not graded here: the reader is the one who fills it.
func ValidateOpen(req *OpenReq) error {
	if req == nil {
		return Refuse(CodeInvalidPayload, "the form is missing")
	}
	if strings.TrimSpace(req.AskedBy) == "" {
		return Refuse(CodeNoAskedBy, "askedBy is empty, the border names what asked")
	}
	if err := checkLine("askedBy", req.AskedBy, MaxLine); err != nil {
		return err
	}
	if err := checkLine("title", req.Title, MaxLine); err != nil {
		return err
	}
	if len(req.Fields) == 0 {
		return Refuse(CodeInvalidPayload, "the form carries no fields")
	}
	if len(req.Fields) > MaxFields {
		return Refuse(CodeFormFull, "the form carries %d fields, cap is %d", len(req.Fields), MaxFields)
	}
	return validateFields(req.Fields)
}

// validateFields applies the rules one field set must meet: a unique drawable
// name, a known kind, the bounds and options that kind takes, and a default that
// fits them.
func validateFields(fields []Field) error {
	seen := make(map[string]bool, len(fields))
	for i := range fields {
		f := &fields[i]
		if err := checkName(f.Name); err != nil {
			return err
		}
		if seen[f.Name] {
			return Refuse(CodeDuplicateField, "field %q is declared twice, a name is the answer key", f.Name)
		}
		seen[f.Name] = true
		if !knownKind(f.Kind) {
			return Refuse(CodeUnknownKind, "field %q has kind %q, want one of %s", f.Name, f.Kind, kindList)
		}
		if err := checkFieldBounds(f); err != nil {
			return err
		}
		if err := checkFieldOptions(f); err != nil {
			return err
		}
		if err := checkLine(fmt.Sprintf("field %q label", f.Name), f.Label, MaxLine); err != nil {
			return err
		}
		if err := checkLong(fmt.Sprintf("field %q text", f.Name), f.Text, MaxText); err != nil {
			return err
		}
		if f.Kind == KindNote && strings.TrimSpace(f.Text) == "" {
			return Refuse(CodeInvalidPayload, "note field %q is blank, a note is its text", f.Name)
		}
		if f.Value != nil {
			if err := checkValue(*f, f.Value); err != nil {
				return err
			}
		}
	}
	return validateSections(fields)
}

// validateSections applies the section rules: every field names one or none
// does, every name is a trimmed tab label, one section's fields sit together in
// declaration order, and one form draws at most MaxSections tabs.
func validateSections(fields []Field) error {
	named := 0
	for i := range fields {
		if fields[i].Section != "" {
			named++
		}
	}
	if named == 0 {
		return nil
	}
	if named != len(fields) {
		return Refuse(CodeMissingSection, "%d of %d fields name a section, every field must", named, len(fields))
	}
	seen := make(map[string]bool, MaxSections)
	prev := ""
	got := 0
	for i := range fields {
		name := strings.TrimSpace(fields[i].Section)
		if err := checkSectionName(name); err != nil {
			return err
		}
		if name == prev {
			continue
		}
		if seen[name] {
			return Refuse(CodeBadSection, "section %q comes back after another section, its fields must sit together", name)
		}
		got++
		if got > MaxSections {
			return Refuse(CodeFormFull, "the form carries %d sections, cap is %d", got, MaxSections)
		}
		seen[name] = true
		prev = name
	}
	return nil
}

// checkSectionName applies the tab label shape: trimmed, 1 to MaxSection bytes
// and no control character, because a tab is one row of text.
func checkSectionName(name string) error {
	if name == "" {
		return Refuse(CodeBadSection, "a section name is blank")
	}
	if len(name) > MaxSection {
		return Refuse(CodeBadSection, "section %q is %d bytes, cap is %d", name, len(name), MaxSection)
	}
	if !utf8.ValidString(name) {
		return Refuse(CodeBadSection, "section %q is not valid UTF-8", name)
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return Refuse(CodeBadSection, "section %q has a control character %q", name, r)
		}
	}
	return nil
}

// checkFieldBounds applies the bounds a field declares: a maxLength that one row
// can hold, a step a bar can move by, and for a range the min and max it has to
// have before there is a bar to draw.
func checkFieldBounds(f *Field) error {
	if f.MaxLength != nil {
		if *f.MaxLength < 0 {
			return Refuse(CodeInvalidPayload, "field %q has maxLength %d, want 0 or more", f.Name, *f.MaxLength)
		}
		if *f.MaxLength > MaxLine {
			return Refuse(CodeInvalidPayload, "field %q has maxLength %d, cap is %d", f.Name, *f.MaxLength, MaxLine)
		}
	}
	if f.Step != nil && *f.Step < 1 {
		return Refuse(CodeInvalidPayload, "field %q has step %d, want 1 or more", f.Name, *f.Step)
	}
	if f.Min != nil && f.Max != nil && *f.Min > *f.Max {
		return Refuse(CodeInvalidPayload, "field %q has min %d above max %d", f.Name, *f.Min, *f.Max)
	}
	if f.Kind == KindRange {
		if f.Min == nil || f.Max == nil {
			return Refuse(CodeInvalidPayload, "range field %q needs a min and a max to draw a bar", f.Name)
		}
		if *f.Min == *f.Max {
			return Refuse(CodeInvalidPayload, "range field %q has min and max both %d", f.Name, *f.Min)
		}
	}
	return nil
}

// checkFieldOptions applies the option rules: only choice and multi carry
// options, a choice offers two or more because one label is a toggle, a multi
// offers at least one, and every label is one row of text.
func checkFieldOptions(f *Field) error {
	if f.Kind != KindChoice && f.Kind != KindMulti {
		if len(f.Options) > 0 {
			return Refuse(CodeUnexpectedOptions, "field %q is a %s and takes no options", f.Name, f.Kind)
		}
		return nil
	}
	if len(f.Options) == 0 {
		return Refuse(CodeMissingOption, "%s field %q offers no options", f.Kind, f.Name)
	}
	if len(f.Options) == 1 && f.Kind == KindChoice {
		return Refuse(CodeSingleOption, "choice field %q offers one option, use a toggle", f.Name)
	}
	if len(f.Options) > MaxOptions {
		return Refuse(CodeFormFull, "field %q offers %d options, cap is %d", f.Name, len(f.Options), MaxOptions)
	}
	seen := make(map[string]bool, len(f.Options))
	for _, o := range f.Options {
		label := string(o)
		if strings.TrimSpace(label) == "" {
			return Refuse(CodeInvalidPayload, "field %q has a blank option", f.Name)
		}
		if seen[label] {
			return Refuse(CodeInvalidPayload, "field %q offers %q twice, the answer carries the label", f.Name, label)
		}
		seen[label] = true
		if err := checkLine(fmt.Sprintf("field %q option", f.Name), label, MaxLine); err != nil {
			return err
		}
	}
	return nil
}

// ValidateAnswer applies the answer rules: a cancel carries nothing, every key
// names a field the form has, a note is never answered, every required field is
// filled, and every value passes its own kind.
//
// The fields are trusted. They passed ValidateOpen when the form opened, and a
// stored form is validated when it loads, so this never re-reads a declaration.
func ValidateAnswer(fields []Field, req *AnswerReq) error {
	if req == nil {
		return Refuse(CodeInvalidPayload, "the answer is missing")
	}
	if req.Cancel {
		if len(req.Values) > 0 {
			return Refuse(CodeBadValue, "a cancelled answer carries no values, it carries %d", len(req.Values))
		}
		return nil
	}
	for _, name := range slices.Sorted(maps.Keys(req.Values)) {
		if !hasField(fields, name) {
			return Refuse(CodeUnknownField, "the answer names field %q, the form has no such field", name)
		}
	}
	for i := range fields {
		f := fields[i]
		v, ok := req.Values[f.Name]
		if f.Kind == KindNote {
			if ok && v != nil {
				return Refuse(CodeBadType, "note field %q carries no value", f.Name)
			}
			continue
		}
		if !ok || v == nil {
			if f.Required {
				return Refuse(CodeBadValue, "required field %q is left out of the answer", f.Name)
			}
			continue
		}
		if err := checkValue(f, v); err != nil {
			return err
		}
		if f.Required {
			if err := checkFilled(f, v); err != nil {
				return err
			}
		}
	}
	return nil
}

// hasField reports whether the form declares a field with this name.
func hasField(fields []Field, name string) bool {
	for _, f := range fields {
		if f.Name == name {
			return true
		}
	}
	return false
}
