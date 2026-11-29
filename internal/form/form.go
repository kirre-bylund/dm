// Package form holds the forms a caller puts to the reader: the payload shapes
// it declares, the rules a form and its answer must meet, and the error codes a
// bridge passes through. The vocabulary of field kinds is closed and checked
// here, because the renderer is the trust boundary and never accepts pixels a
// caller drew.
//
// Nothing here paints or stores. The store rides in the session state, the
// renderer in the client, and neither is this package's business.
package form

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// The field kinds. A caller names one of these and dm paints it with its own
// components, so a form can ask for the wrong thing but cannot draw a fake
// prompt, an escape sequence or a glyph run.
const (
	// KindText is one row of text.
	KindText = "text"
	// KindNumber is an integer with an optional min, max and step.
	KindNumber = "number"
	// KindToggle is one boolean.
	KindToggle = "toggle"
	// KindChoice is one of the labels the field offers.
	KindChoice = "choice"
	// KindMulti is any number of the labels the field offers.
	KindMulti = "multi"
	// KindRange is an integer drawn as a bar between min and max.
	KindRange = "range"
	// KindColour is a colour, written #rrggbb. The format is the renderer's to
	// check: a store and a validation pass here must round-trip what a picker
	// produced.
	KindColour = "colour"
	// KindNote is static prose. It carries no value, answers nothing and is
	// never focusable.
	KindNote = "note"
)

// kindList names the closed set in the order it was added, for the refusal that
// reports an unknown kind.
var kindList = strings.Join([]string{
	KindText, KindNumber, KindToggle, KindChoice, KindMulti, KindRange, KindColour, KindNote,
}, ", ")

// Request is one form: what asked, the fields it declared on a pane, and the
// answer once the reader gives one. Answer is nil while the form is open.
//
// Title and AskedBy are here as well as on OpenReq because the stored request is
// what a client paints: one that attaches mid-form reads the border from the
// state file and never from the open body.
//
// The request lives in the session state, so a client that attaches mid-form
// still paints it; the half-typed draft does not persist, so a detach loses the
// typing and never the request.
type Request struct {
	ID      string    `json:"id"`
	Pane    string    `json:"pane"`
	Title   string    `json:"title,omitempty"`
	AskedBy string    `json:"askedBy"`
	At      time.Time `json:"at"`
	Fields  []Field   `json:"fields"`
	Answer  *Answer   `json:"answer,omitempty"`
}

// Field is one field of a form: the name its value is keyed by, the kind the
// renderer paints, and whatever that kind needs.
//
// Value is an any because the type follows the kind: a string for text, choice
// and colour, an integer for number and range, a boolean for toggle, a list of
// labels for multi and nothing at all for note. A value that does not fit its
// kind is refused rather than coerced.
type Field struct {
	Name      string   `json:"name"`
	Kind      string   `json:"kind"`
	Label     string   `json:"label,omitempty"`
	Value     any      `json:"value,omitempty"`
	Required  bool     `json:"required,omitempty"`
	MaxLength *int     `json:"maxLength,omitempty"`
	Min       *int     `json:"min,omitempty"`
	Max       *int     `json:"max,omitempty"`
	Step      *int     `json:"step,omitempty"`
	Options   []Option `json:"options,omitempty"`
	Text      string   `json:"text,omitempty"`
	// Section is the tab the field sits under. A form names it on every field
	// or on none: the renderer groups the fields in declaration order and
	// paints one tab per section. It never reaches the answer, which stays one
	// flat object keyed by field name.
	Section string `json:"section,omitempty"`
}

// Option is one label a choice or multi field offers. It is a bare string in the
// document because the label is all a caller declares: the renderer draws the
// row and the answer carries the label back, so an index never crosses the wire
// and cannot drift from the list it indexed.
type Option string

// Answer is the reader's reply to a whole form. Cancel means the reader
// declined and Values is empty; otherwise Values carries one entry per answered
// field. A note is never answered.
type Answer struct {
	At     time.Time `json:"at"`
	Cancel bool      `json:"cancel,omitempty"`
	Values Values    `json:"values,omitempty"`
}

// Values is a form's answer values, keyed by field name. The type of a value
// follows its field's kind, the way Field.Value does.
type Values map[string]any

// OpenReq is the form-open request body, the part the caller supplies: what
// asked, the title the border shows, and the fields. The server owns the id, the
// pane and the time.
type OpenReq struct {
	Title   string  `json:"title,omitempty"`
	AskedBy string  `json:"askedBy"`
	Fields  []Field `json:"fields"`
}

// AnswerReq is the form-answer request body. The server owns the time.
type AnswerReq struct {
	Cancel bool   `json:"cancel,omitempty"`
	Values Values `json:"values,omitempty"`
}

// AwaitReq is the form-await request body. A zero TimeoutMs waits the server's
// default; the server clamps the rest, so a caller can shorten the wait but
// never park past the form's own bound.
type AwaitReq struct {
	TimeoutMs int `json:"timeoutMs,omitempty"`
}

// Wait is how long a form-await parks: the request's timeout when it names one,
// clamped to DefaultAwait, so a caller can shorten the wait but never park past
// the form's own bound.
func (r *AwaitReq) Wait() time.Duration {
	if r == nil || r.TimeoutMs <= 0 {
		return DefaultAwait
	}
	d := time.Duration(r.TimeoutMs) * time.Millisecond
	if d > DefaultAwait {
		return DefaultAwait
	}
	return d
}

// OpenReply carries the id the server gave the form.
type OpenReply struct {
	ID string `json:"id"`
}

// AwaitReply is the form-await reply: pending when the wait passed and nobody
// answered, else the answer.
type AwaitReply struct {
	Pending bool    `json:"pending,omitempty"`
	Answer  *Answer `json:"answer,omitempty"`
}

// ListReply carries every listed form, oldest first. An answered form stays
// listed until it is closed, so Answer is how a reader tells the two apart.
type ListReply struct {
	Forms []Request `json:"forms"`
}

// ClosedReply carries whether this close removed a form. A close that removed
// nothing is still a success: the verb is idempotent.
type ClosedReply struct {
	Closed bool `json:"closed"`
}

// The error codes. A bridge passes them through, so they are the contract and
// never change. Each names one thing a caller can fix, so a caller reads the
// code and not the sentence. The text of an Error puts the code first after the
// form prefix.
const (
	// CodeInvalidPayload is a body that does not parse or that breaks a rule
	// with no code of its own: an empty field list, a control character, a
	// blank option, a range without bounds.
	CodeInvalidPayload = "invalid_payload"
	// CodeNoAskedBy is an open without askedBy. The border always names what
	// asked, so a form that cannot name it is refused.
	CodeNoAskedBy = "no_asked_by"
	// CodeDuplicateField is two fields with one name. A name is the key the
	// answer is written under, so it must be unique.
	CodeDuplicateField = "duplicate_field"
	// CodeUnknownKind is a kind outside the closed vocabulary.
	CodeUnknownKind = "unknown_kind"
	// CodeMissingSection is a form that names a section on some fields and
	// leaves others without one. A tab strip with a nameless tab reads as a
	// mistake, so the form is refused until every field names its section.
	CodeMissingSection = "missing_section"
	// CodeBadSection is a section name that breaks its shape, or one whose
	// fields do not sit together in declaration order. A tab names one run of
	// fields, so a name that comes back after another section is refused.
	CodeBadSection = "bad_section"
	// CodeUnexpectedOptions is an option list on a kind that takes none.
	CodeUnexpectedOptions = "unexpected_options"
	// CodeMissingOption is a choice or a multi with no option to pick.
	CodeMissingOption = "missing_option"
	// CodeSingleOption is a choice with one option: one label is a toggle, and a
	// choice of one reads as a question that cannot be got wrong.
	CodeSingleOption = "single_option"
	// CodeBadType is a value that is not the type its kind takes, a note that
	// carries a value at all included.
	CodeBadType = "bad_type"
	// CodeBadValue is a value of the right type that the field refuses: a
	// required field left empty, past maxLength, past min or max, or a label the
	// field does not offer.
	CodeBadValue = "bad_value"
	// CodeUnknownField is an answer naming a field the form does not carry.
	CodeUnknownField = "unknown_field"
	// CodeFormFull is an open the store has no room for: too many fields, too
	// many options, or a listed store past its count or byte cap.
	CodeFormFull = "form_full"
	// CodeExists is a form that is already settled or already listed: a second
	// answer would overwrite the outcome a late client still reads, and an open
	// that duplicates one the store holds replaces nothing.
	CodeExists = "exists"
	// CodeNotFound is an id that names no listed form. The store owns the ids,
	// so a caller that sends one it was never given is answered, not ignored.
	CodeNotFound = "not_found"
)

// Caps. They bound one form and the state file it lands in, so a runaway caller
// cannot grow the session without limit.
const (
	// MaxID is the cap on an id the store gave; a request that names one is
	// held to it.
	MaxID = 128
	// MaxFields is how many fields one form carries.
	MaxFields = 64
	// MaxOptions is how many labels one choice or multi field offers.
	MaxOptions = 64
	// MaxName is the cap on a field name, which is a key and never a sentence.
	MaxName = 64
	// MaxSection is the cap on a section name, which is a tab and never a
	// sentence.
	MaxSection = 32
	// MaxSections is how many tabs one form draws.
	MaxSections = 8
	// MaxLine is the cap on one drawn row: an askedBy, a title, a label, an
	// option, a text or colour value, and the ceiling for a declared maxLength.
	MaxLine = 1000
	// MaxText is the cap on a note's prose, which is a block of rows.
	MaxText = 16000
)

// DefaultAwait is how long form-await parks before it answers pending. It is
// short enough that a bridge can loop on it without holding a tool call open for
// minutes.
const DefaultAwait = 25 * time.Second

// The store caps. Every listed form rides in each snapshot and each save, so the
// store as a whole needs a bound and not only one form. The byte cap is the same
// quarter of the 1 MiB outbound frame that ask's store keeps, so a listing can
// never blank a client.
const (
	// MaxListed is how many forms one session lists, answered ones still
	// waiting for their close included.
	MaxListed = 64
	// MaxListedBytes is the snapshot cost every listed form may add up to.
	MaxListedBytes = 256 << 10
)

// knownKind reports whether kind is in the vocabulary.
func knownKind(kind string) bool {
	switch kind {
	case KindText, KindNumber, KindToggle, KindChoice, KindMulti, KindRange, KindColour, KindNote:
		return true
	}
	return false
}

// FieldCost is the snapshot cost of a field set: every byte a listed form
// carries, which is the name, label, note text, option labels and the string
// content of the declared value. Ids are fixed overhead, and an answer is not
// part of a snapshot, so neither counts.
func FieldCost(fields []Field) int {
	n := 0
	for _, f := range fields {
		n += len(f.Name) + len(f.Label) + len(f.Text) + len(f.Section)
		for _, o := range f.Options {
			n += len(o)
		}
		n += valueCost(f.Value)
	}
	return n
}

// valueCost is the string content of a declared value: a string, or the labels
// of a multi. A number or a toggle adds a handful of bytes and is not worth a
// table.
func valueCost(v any) int {
	n := 0
	switch s := v.(type) {
	case string:
		n += len(s)
	case []string:
		for _, e := range s {
			n += len(e)
		}
	case []any:
		for _, e := range s {
			if str, ok := e.(string); ok {
				n += len(str)
			}
		}
	}
	return n
}

// StoreCost is the snapshot cost of every listed form.
func StoreCost(listed []Request) int {
	n := 0
	for _, r := range listed {
		n += FieldCost(r.Fields)
	}
	return n
}

// CheckRoom refuses an open that would put the listed store past either cap.
// listed is the store as it stands, answered forms included. A refusal is the
// caller's to return before it gives the form an id or touches the file, so a
// refused open leaves the store exactly as it was.
func CheckRoom(listed []Request, req *OpenReq) error {
	if len(listed) >= MaxListed {
		return Refuse(CodeFormFull, "the store lists %d forms, cap is %d", len(listed), MaxListed)
	}
	if cost := StoreCost(listed) + FieldCost(req.Fields); cost > MaxListedBytes {
		return Refuse(CodeFormFull, "the form would make the store %d bytes, cap is %d", cost, MaxListedBytes)
	}
	return nil
}

// Error is a refusal with a machine-readable code.
type Error struct {
	Code string
	Msg  string
}

// Error renders the refusal as "form: <code>: <msg>". The code sits first after
// the package prefix, so a caller can split it off without a table.
func (e *Error) Error() string { return "form: " + e.Code + ": " + e.Msg }

// Refuse builds a refusal with one code.
func Refuse(code, format string, args ...any) *Error {
	return &Error{Code: code, Msg: fmt.Sprintf(format, args...)}
}

// CodeOf returns the code an error carries, or empty for an error that is not a
// refusal.
func CodeOf(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

// CodeIs reports whether err is a refusal carrying code.
func CodeIs(err error, code string) bool { return CodeOf(err) == code }

// ParseOpen decodes a form-open body strictly: an object, no unknown field, no
// trailing data, and a payload that passes ValidateOpen.
func ParseOpen(raw json.RawMessage) (*OpenReq, error) {
	req := &OpenReq{}
	if err := decode("form-open", raw, req); err != nil {
		return nil, err
	}
	if err := ValidateOpen(req); err != nil {
		return nil, err
	}
	return req, nil
}

// ParseAnswer decodes a form-answer body strictly. It checks the body alone,
// because the rules that read the fields are ValidateAnswer's and the action
// holds the form those rules are read against.
func ParseAnswer(raw json.RawMessage) (*AnswerReq, error) {
	req := &AnswerReq{}
	if err := decode("form-answer", raw, req); err != nil {
		return nil, err
	}
	return req, nil
}

// ParseAwait decodes a form-await body strictly. An empty body waits
// DefaultAwait.
func ParseAwait(raw json.RawMessage) (*AwaitReq, error) {
	req := &AwaitReq{}
	if err := decode("form-await", raw, req); err != nil {
		return nil, err
	}
	if req.TimeoutMs < 0 {
		return nil, Refuse(CodeInvalidPayload, "timeoutMs %d, want 0 or more", req.TimeoutMs)
	}
	return req, nil
}

// decode is the strict decoder every form request body goes through: an object,
// no unknown field, no trailing data.
func decode(action string, raw json.RawMessage, v any) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		trimmed = []byte("{}")
	}
	if trimmed[0] != '{' {
		return Refuse(CodeInvalidPayload, "%s: request is not an object", action)
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return Refuse(CodeInvalidPayload, "%s: %v", action, err)
	}
	var extra json.RawMessage
	if err := dec.Decode(&extra); err != io.EOF {
		return Refuse(CodeInvalidPayload, "%s: trailing data after the request", action)
	}
	return nil
}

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

// checkValue applies the type and the bounds of one field to one non-nil value.
// It does not grade required: a blank value is still a value, and required is
// graded by checkFilled on an answer alone.
//
// A declared step is a hint for the widget that draws the field, not a rule the
// answer is snapped to. A caller that rounds differently from us is not refused.
func checkValue(f Field, v any) error {
	if f.Kind == KindNote {
		return Refuse(CodeBadType, "note field %q carries no value", f.Name)
	}
	switch f.Kind {
	case KindText:
		s, ok := asString(v)
		if !ok {
			return badType(f, v, "a string")
		}
		if err := checkLine(fmt.Sprintf("field %q value", f.Name), s, MaxLine); err != nil {
			return Refuse(CodeBadValue, "%s", message(err))
		}
		if f.MaxLength != nil && len(s) > *f.MaxLength {
			return Refuse(CodeBadValue, "field %q takes %d bytes at most, the value is %d", f.Name, *f.MaxLength, len(s))
		}
	case KindColour:
		s, ok := asString(v)
		if !ok {
			return badType(f, v, "a string")
		}
		if err := checkLine(fmt.Sprintf("field %q value", f.Name), s, MaxLine); err != nil {
			return Refuse(CodeBadValue, "%s", message(err))
		}
	case KindToggle:
		if _, ok := v.(bool); !ok {
			return badType(f, v, "a boolean")
		}
	case KindNumber, KindRange:
		n, ok := asInt(v)
		if !ok {
			return badType(f, v, "an integer")
		}
		if f.Min != nil && n < *f.Min {
			return Refuse(CodeBadValue, "field %q has min %d, the value is %d", f.Name, *f.Min, n)
		}
		if f.Max != nil && n > *f.Max {
			return Refuse(CodeBadValue, "field %q has max %d, the value is %d", f.Name, *f.Max, n)
		}
	case KindChoice:
		s, ok := asString(v)
		if !ok {
			return badType(f, v, "a string")
		}
		if !offers(f, s) {
			return Refuse(CodeBadValue, "field %q offers no option %q", f.Name, s)
		}
	case KindMulti:
		ss, ok := asStrings(v)
		if !ok {
			return badType(f, v, "a list of strings")
		}
		picked := make(map[string]bool, len(ss))
		for _, s := range ss {
			if !offers(f, s) {
				return Refuse(CodeBadValue, "field %q offers no option %q", f.Name, s)
			}
			if picked[s] {
				return Refuse(CodeBadValue, "field %q picks %q twice", f.Name, s)
			}
			picked[s] = true
		}
	}
	return nil
}

// checkFilled refuses the empty shape a required field may not be answered
// with: blank text or colour, and no label picked.
func checkFilled(f Field, v any) error {
	switch f.Kind {
	case KindText, KindColour:
		if s, ok := asString(v); ok && strings.TrimSpace(s) == "" {
			return Refuse(CodeBadValue, "required field %q is blank", f.Name)
		}
	case KindMulti:
		if ss, ok := asStrings(v); ok && len(ss) == 0 {
			return Refuse(CodeBadValue, "required field %q picks nothing", f.Name)
		}
	}
	return nil
}

// offers reports whether the field offers this label.
func offers(f Field, label string) bool {
	for _, o := range f.Options {
		if string(o) == label {
			return true
		}
	}
	return false
}

// badType refuses a value by the type it arrived as, so the message names what
// the caller sent and not only what the field wanted.
func badType(f Field, v any, want string) error {
	return Refuse(CodeBadType, "field %q is a %s and takes %s, the value is %T", f.Name, f.Kind, want, v)
}

// asString reads a string value, and nothing else, for a kind whose value is
// text.
func asString(v any) (string, bool) {
	s, ok := v.(string)
	return s, ok
}

// asInt reads an integer value. encoding/json decodes every number into float64,
// so an integral float is an integer here and a float with a fraction is not.
// The round trip through int is checked, so a value too large for int is refused
// instead of silently truncated.
func asInt(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case int64:
		return int(n), int64(int(n)) == n
	case float64:
		if n != math.Trunc(n) {
			return 0, false
		}
		i := int(n)
		if float64(i) != n {
			return 0, false
		}
		return i, true
	}
	return 0, false
}

// asStrings reads a list of labels. encoding/json decodes a JSON array into
// []any, so a list that arrived over the wire is read entry by entry.
func asStrings(v any) ([]string, bool) {
	switch ss := v.(type) {
	case []string:
		return ss, true
	case []any:
		out := make([]string, 0, len(ss))
		for _, e := range ss {
			s, ok := asString(e)
			if !ok {
				return nil, false
			}
			out = append(out, s)
		}
		return out, true
	}
	return nil, false
}

// CheckID applies the form id shape: a non-empty id with no space or control
// character and under the id cap. The store owns the id, so this only keeps junk
// out of a request that names one, and out of a state file that holds one.
func CheckID(id string) error {
	return checkKey("id", id, MaxID)
}

// checkName applies the field name rule: a name is the key an answer is written
// under, so it is held to the same shape as an id.
func checkName(name string) error {
	return checkKey("field name", name, MaxName)
}

// checkKey is the shape a key meets: non-empty, under the cap and made of
// printable non-space characters, because a key is never a sentence.
func checkKey(field, s string, max int) error {
	if s == "" {
		return Refuse(CodeInvalidPayload, "%s is empty", field)
	}
	if len(s) > max {
		return Refuse(CodeInvalidPayload, "%s %q is %d bytes, cap is %d", field, s, len(s), max)
	}
	if !utf8.ValidString(s) {
		return Refuse(CodeInvalidPayload, "%s %q is not valid UTF-8", field, s)
	}
	for _, r := range s {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return Refuse(CodeInvalidPayload, "%s %q has a space or control character %q", field, s, r)
		}
	}
	return nil
}

// checkLine applies the one-row text rule: a byte cap, valid UTF-8 and no
// control character, because the text is drawn on one line.
func checkLine(field, s string, max int) error {
	return checkText(field, s, max, false)
}

// checkLong applies the block-text rule: the line rule except that a newline and
// a tab are legal, because a note and a title may span rows.
func checkLong(field, s string, max int) error {
	return checkText(field, s, max, true)
}

func checkText(field, s string, max int, long bool) error {
	if len(s) > max {
		return Refuse(CodeInvalidPayload, "%s is %d bytes, cap is %d", field, len(s), max)
	}
	if !utf8.ValidString(s) {
		return Refuse(CodeInvalidPayload, "%s is not valid UTF-8", field)
	}
	for _, r := range s {
		if long && (r == '\n' || r == '\t') {
			continue
		}
		if unicode.IsControl(r) {
			return Refuse(CodeInvalidPayload, "%s has a control character %q", field, r)
		}
	}
	return nil
}

// message returns a refusal's message without its code, so a caller can re-code
// the same text under a rule of its own.
func message(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Msg
	}
	return err.Error()
}
