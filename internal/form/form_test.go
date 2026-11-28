package form

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// specOpen is the open body the spec document shows, unchanged: it is the shape
// a caller codes against, so it has to decode and validate as written.
const specOpen = `{
  "title": "Project colour",
  "askedBy": "pi",
  "fields": [
    {"name": "project", "kind": "text", "label": "Project", "value": "dm",
     "required": true, "maxLength": 32},
    {"name": "colour", "kind": "colour", "label": "Colour", "value": "#bb9af7"},
    {"name": "mode", "kind": "choice", "label": "Mode",
     "options": ["solo", "team"], "value": "solo"},
    {"name": "notes", "kind": "note", "text": "Applies to every workspace of the project."}
  ]
}`

func intPtr(n int) *int { return &n }

// allFields is one field of every kind, so a test can walk the vocabulary
// without rebuilding it.
func allFields() []Field {
	return []Field{
		{Name: "project", Kind: KindText, Label: "Project", Value: "dm", Required: true, MaxLength: intPtr(32)},
		{Name: "count", Kind: KindNumber, Label: "Count", Value: 3, Min: intPtr(1), Max: intPtr(10), Step: intPtr(1)},
		{Name: "live", Kind: KindToggle, Label: "Live", Value: true},
		{Name: "mode", Kind: KindChoice, Label: "Mode", Value: "solo", Options: []Option{"solo", "team"}},
		{Name: "tests", Kind: KindMulti, Label: "Tests", Value: []string{"go"}, Options: []Option{"go", "ui"}},
		{Name: "size", Kind: KindRange, Label: "Size", Value: 50, Min: intPtr(0), Max: intPtr(100)},
		{Name: "colour", Kind: KindColour, Label: "Colour", Value: "#bb9af7"},
		{Name: "help", Kind: KindNote, Text: "Nothing to answer here."},
	}
}

// TestRefusalCarriesTheCode proves the code is machine-readable: it sits first
// after the package prefix and CodeOf reads it back.
func TestRefusalCarriesTheCode(t *testing.T) {
	err := Refuse(CodeBadValue, "field %q is blank", "project")
	if got := err.Error(); got != `form: bad_value: field "project" is blank` {
		t.Errorf("Error() = %q", got)
	}
	if !CodeIs(err, CodeBadValue) {
		t.Error("CodeIs does not read the code")
	}
	if !strings.HasPrefix(err.Error(), "form: "+CodeBadValue+": ") {
		t.Error("the code does not follow the form prefix")
	}
}

// TestStoreCodesAreSpelledForABridge proves the two codes the store's actions
// answer with are lowercase like the rest of the set and read back through
// CodeOf, so a bridge splits them off with no table of its own.
func TestStoreCodesAreSpelledForABridge(t *testing.T) {
	cases := []struct{ code, want string }{
		{CodeExists, "exists"},
		{CodeNotFound, "not_found"},
	}
	for _, c := range cases {
		if c.code != c.want {
			t.Errorf("code = %q, want %q", c.code, c.want)
		}
		err := Refuse(c.code, "nothing here")
		if got := CodeOf(err); got != c.code {
			t.Errorf("CodeOf(Refuse(%q)) = %q, want %q", c.code, got, c.code)
		}
		if !strings.HasPrefix(err.Error(), "form: "+c.code+": ") {
			t.Errorf("Error() = %q, want the code after the prefix", err.Error())
		}
	}
}

// TestCodeOfIsEmptyForAPlainError proves a non-refusal carries no code, so a
// caller can tell a refusal from an I/O failure.
func TestCodeOfIsEmptyForAPlainError(t *testing.T) {
	if got := CodeOf(&json.SyntaxError{Offset: 1}); got != "" {
		t.Errorf("CodeOf(plain) = %q, want empty", got)
	}
	if CodeOf(nil) != "" {
		t.Error("CodeOf(nil) is not empty")
	}
}

// TestKindsAreTheClosedSet proves every kind has a constant and nothing else is
// a kind.
func TestKindsAreTheClosedSet(t *testing.T) {
	for _, kind := range []string{
		KindText, KindNumber, KindToggle, KindChoice, KindMulti, KindRange, KindColour, KindNote,
	} {
		if !knownKind(kind) {
			t.Errorf("%q is not a known kind", kind)
		}
	}
	for _, kind := range []string{"", "Text", "colourpicker", "textarea"} {
		if knownKind(kind) {
			t.Errorf("%q is a known kind", kind)
		}
	}
}

// TestValidateOpenAcceptsTheSpecBody proves the document in the spec decodes
// into the payload types and passes the open rules: a text field with a
// maxLength, a colour, a choice and a note.
func TestValidateOpenAcceptsTheSpecBody(t *testing.T) {
	req := &OpenReq{}
	if err := json.Unmarshal([]byte(specOpen), req); err != nil {
		t.Fatalf("decode the spec body: %v", err)
	}
	if err := ValidateOpen(req); err != nil {
		t.Fatalf("ValidateOpen: %v", err)
	}
	if req.AskedBy != "pi" || req.Title != "Project colour" || len(req.Fields) != 4 {
		t.Fatalf("decoded %+v", req)
	}
	if got := req.Fields[0].Value; got != "dm" {
		t.Errorf("text value = %v", got)
	}
	if opts := req.Fields[2].Options; len(opts) != 2 || opts[1] != "team" {
		t.Errorf("choice options = %v", opts)
	}
	if req.Fields[3].Text == "" {
		t.Error("the note lost its text")
	}
}

// TestValidateOpenAcceptsEveryKind proves one field of each kind, with every
// bound that kind takes, is a legal form.
func TestValidateOpenAcceptsEveryKind(t *testing.T) {
	if err := ValidateOpen(&OpenReq{AskedBy: "pi", Fields: allFields()}); err != nil {
		t.Fatalf("ValidateOpen: %v", err)
	}
}

// TestValidateOpenRefusesBadForms walks the open rules, one refusal per case,
// and names the code each returns.
func TestValidateOpenRefusesBadForms(t *testing.T) {
	cases := map[string]struct {
		req  *OpenReq
		want string
	}{
		"no askedBy":    {&OpenReq{Fields: allFields()}, CodeNoAskedBy},
		"blank askedBy": {&OpenReq{AskedBy: "   ", Fields: allFields()}, CodeNoAskedBy},
		"no fields":     {&OpenReq{AskedBy: "pi"}, CodeInvalidPayload},
		"duplicate name": {&OpenReq{AskedBy: "pi", Fields: []Field{
			{Name: "mode", Kind: KindToggle},
			{Name: "mode", Kind: KindToggle},
		}}, CodeDuplicateField},
		"unknown kind": {&OpenReq{AskedBy: "pi", Fields: []Field{
			{Name: "mode", Kind: "textarea"},
		}}, CodeUnknownKind},
		"options on a text": {&OpenReq{AskedBy: "pi", Fields: []Field{
			{Name: "project", Kind: KindText, Options: []Option{"a", "b"}},
		}}, CodeUnexpectedOptions},
		"options on a toggle": {&OpenReq{AskedBy: "pi", Fields: []Field{
			{Name: "live", Kind: KindToggle, Options: []Option{"a", "b"}},
		}}, CodeUnexpectedOptions},
		"options on a colour": {&OpenReq{AskedBy: "pi", Fields: []Field{
			{Name: "colour", Kind: KindColour, Options: []Option{"a", "b"}},
		}}, CodeUnexpectedOptions},
		"options on a note": {&OpenReq{AskedBy: "pi", Fields: []Field{
			{Name: "help", Kind: KindNote, Text: "x", Options: []Option{"a", "b"}},
		}}, CodeUnexpectedOptions},
		"choice without options": {&OpenReq{AskedBy: "pi", Fields: []Field{
			{Name: "mode", Kind: KindChoice},
		}}, CodeMissingOption},
		"choice with one option": {&OpenReq{AskedBy: "pi", Fields: []Field{
			{Name: "mode", Kind: KindChoice, Options: []Option{"solo"}},
		}}, CodeSingleOption},
		"multi without options": {&OpenReq{AskedBy: "pi", Fields: []Field{
			{Name: "tests", Kind: KindMulti},
		}}, CodeMissingOption},
		"blank option": {&OpenReq{AskedBy: "pi", Fields: []Field{
			{Name: "mode", Kind: KindChoice, Options: []Option{"solo", "  "}},
		}}, CodeInvalidPayload},
		"blank note": {&OpenReq{AskedBy: "pi", Fields: []Field{
			{Name: "help", Kind: KindNote, Text: "  "},
		}}, CodeInvalidPayload},
		"name with a space": {&OpenReq{AskedBy: "pi", Fields: []Field{
			{Name: "the mode", Kind: KindToggle},
		}}, CodeInvalidPayload},
		"blank name": {&OpenReq{AskedBy: "pi", Fields: []Field{
			{Name: "", Kind: KindToggle},
		}}, CodeInvalidPayload},
		"range without bounds": {&OpenReq{AskedBy: "pi", Fields: []Field{
			{Name: "size", Kind: KindRange, Max: intPtr(10)},
		}}, CodeInvalidPayload},
		"range with one bound": {&OpenReq{AskedBy: "pi", Fields: []Field{
			{Name: "size", Kind: KindRange, Min: intPtr(0)},
		}}, CodeInvalidPayload},
		"range with an empty span": {&OpenReq{AskedBy: "pi", Fields: []Field{
			{Name: "size", Kind: KindRange, Min: intPtr(5), Max: intPtr(5)},
		}}, CodeInvalidPayload},
		"min above max": {&OpenReq{AskedBy: "pi", Fields: []Field{
			{Name: "count", Kind: KindNumber, Min: intPtr(9), Max: intPtr(1)},
		}}, CodeInvalidPayload},
		"step of zero": {&OpenReq{AskedBy: "pi", Fields: []Field{
			{Name: "count", Kind: KindNumber, Step: intPtr(0)},
		}}, CodeInvalidPayload},
		"negative maxLength": {&OpenReq{AskedBy: "pi", Fields: []Field{
			{Name: "project", Kind: KindText, MaxLength: intPtr(-1)},
		}}, CodeInvalidPayload},
		"missing form": {nil, CodeInvalidPayload},
	}
	for name, c := range cases {
		err := ValidateOpen(c.req)
		if !CodeIs(err, c.want) {
			t.Errorf("%s: err = %v, want code %s", name, err, c.want)
		}
	}
}

// TestValidateOpenRefusesADefaultThatBreaksItsKind proves a declared value is
// checked against its own kind on open, so a form never opens already invalid.
func TestValidateOpenRefusesADefaultThatBreaksItsKind(t *testing.T) {
	cases := map[string]struct {
		field Field
		want  string
	}{
		"text gets a number":   {Field{Name: "project", Kind: KindText, Value: 3}, CodeBadType},
		"number gets a string": {Field{Name: "count", Kind: KindNumber, Value: "3"}, CodeBadType},
		"number gets a float":  {Field{Name: "count", Kind: KindNumber, Value: 1.5}, CodeBadType},
		"toggle gets a string": {Field{Name: "live", Kind: KindToggle, Value: "true"}, CodeBadType},
		"choice gets a number": {Field{Name: "mode", Kind: KindChoice, Value: 1, Options: []Option{"solo", "team"}}, CodeBadType},
		"multi gets a string":  {Field{Name: "tests", Kind: KindMulti, Value: "go", Options: []Option{"go", "ui"}}, CodeBadType},
		"multi gets a number": {Field{Name: "tests", Kind: KindMulti, Value: []any{"go", 1},
			Options: []Option{"go", "ui"}}, CodeBadType},
		"note gets a value": {Field{Name: "help", Kind: KindNote, Text: "x", Value: "y"}, CodeBadType},
		"choice is not offered": {Field{Name: "mode", Kind: KindChoice, Value: "duo",
			Options: []Option{"solo", "team"}}, CodeBadValue},
		"multi is not offered": {Field{Name: "tests", Kind: KindMulti, Value: []string{"docs"},
			Options: []Option{"go", "ui"}}, CodeBadValue},
		"text past maxLength": {Field{Name: "project", Kind: KindText, Value: "abcdef", MaxLength: intPtr(3)}, CodeBadValue},
		"text with a newline": {Field{Name: "project", Kind: KindText, Value: "a\nb"}, CodeBadValue},
		"number under min":    {Field{Name: "count", Kind: KindNumber, Value: 0, Min: intPtr(1)}, CodeBadValue},
		"number over max":     {Field{Name: "count", Kind: KindNumber, Value: 11, Max: intPtr(10)}, CodeBadValue},
		"range over max": {Field{Name: "size", Kind: KindRange, Value: 101,
			Min: intPtr(0), Max: intPtr(100)}, CodeBadValue},
	}
	for name, c := range cases {
		err := ValidateOpen(&OpenReq{AskedBy: "pi", Fields: []Field{c.field}})
		if !CodeIs(err, c.want) {
			t.Errorf("%s: err = %v, want code %s", name, err, c.want)
		}
	}
}

// TestDeclaredValuesFromTheWire proves a default that arrived through
// encoding/json still fits its kind: a number lands as float64, a multi lands as
// []any, and both are read back as the kind's value.
func TestDeclaredValuesFromTheWire(t *testing.T) {
	const body = `{"askedBy":"pi","fields":[
		{"name":"count","kind":"number","value":3,"min":1,"max":10},
		{"name":"tests","kind":"multi","value":["go","ui"],"options":["go","ui"]},
		{"name":"live","kind":"toggle","value":false}
	]}`
	req := &OpenReq{}
	if err := json.Unmarshal([]byte(body), req); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if err := ValidateOpen(req); err != nil {
		t.Fatalf("ValidateOpen: %v", err)
	}
	cost := 5 + 5 + 4 + 4 + 4 // count, tests, its option labels, its two values, live
	if got := FieldCost(req.Fields); got != cost {
		t.Errorf("FieldCost = %d, want %d", got, cost)
	}
}

// TestDeclaredIntegersAreNotTruncated proves int64 and a float too large for an
// int are handled: the int64 fits, the oversized float is refused rather than
// wrapped.
func TestDeclaredIntegersAreNotTruncated(t *testing.T) {
	ok := &OpenReq{AskedBy: "pi", Fields: []Field{{Name: "count", Kind: KindNumber, Value: int64(7)}}}
	if err := ValidateOpen(ok); err != nil {
		t.Fatalf("ValidateOpen(int64): %v", err)
	}
	huge := &OpenReq{AskedBy: "pi", Fields: []Field{{Name: "count", Kind: KindNumber, Value: 1e30}}}
	if err := ValidateOpen(huge); !CodeIs(err, CodeBadType) {
		t.Errorf("an integer past int range: err = %v, want code %s", err, CodeBadType)
	}
}

// TestValidateOpenAcceptsARequiredFieldWithNoDefault proves required is graded
// on the answer: a form opens with the field the reader must fill.
func TestValidateOpenAcceptsARequiredFieldWithNoDefault(t *testing.T) {
	req := &OpenReq{AskedBy: "pi", Fields: []Field{{Name: "project", Kind: KindText, Required: true}}}
	if err := ValidateOpen(req); err != nil {
		t.Fatalf("ValidateOpen: %v", err)
	}
}

// TestValidateAnswerAcceptsAFullAnswer proves every kind answers with the type
// its kind takes, and a note answers nothing.
func TestValidateAnswerAcceptsAFullAnswer(t *testing.T) {
	req := &AnswerReq{Values: Values{
		"project": "dm",
		"count":   3,
		"live":    false,
		"mode":    "team",
		"tests":   []string{"go", "ui"},
		"size":    20,
		"colour":  "#ff0000",
	}}
	if err := ValidateAnswer(allFields(), req); err != nil {
		t.Fatalf("ValidateAnswer: %v", err)
	}
}

// TestValidateAnswerAcceptsOnlyTheRequiredField proves the optional fields may
// be left out, and the note is never carried.
func TestValidateAnswerAcceptsOnlyTheRequiredField(t *testing.T) {
	req := &AnswerReq{Values: Values{"project": "dm"}}
	if err := ValidateAnswer(allFields(), req); err != nil {
		t.Fatalf("ValidateAnswer: %v", err)
	}
}

// TestValidateAnswerAcceptsAnAnswerFromTheWire proves an answer decoded through
// encoding/json validates: numbers arrive as float64 and a multi arrives as
// []any, and both still fit their kinds.
func TestValidateAnswerAcceptsAnAnswerFromTheWire(t *testing.T) {
	const body = `{"cancel":false,"values":{"project":"dm","count":4,"live":true,
		"mode":"solo","tests":["go"],"size":75,"colour":"#bb9af7"}}`
	req := &AnswerReq{}
	if err := json.Unmarshal([]byte(body), req); err != nil {
		t.Fatalf("decode the answer: %v", err)
	}
	if err := ValidateAnswer(allFields(), req); err != nil {
		t.Fatalf("ValidateAnswer: %v", err)
	}
}

// TestValidateAnswerAcceptsCancel proves a cancel carries nothing: no values
// key at all, and an empty values map.
func TestValidateAnswerAcceptsCancel(t *testing.T) {
	if err := ValidateAnswer(allFields(), &AnswerReq{Cancel: true}); err != nil {
		t.Fatalf("ValidateAnswer(cancel): %v", err)
	}
	if err := ValidateAnswer(allFields(), &AnswerReq{Cancel: true, Values: Values{}}); err != nil {
		t.Fatalf("ValidateAnswer(cancel with an empty map): %v", err)
	}
	if err := ValidateAnswer(allFields(), &AnswerReq{Cancel: true, Values: Values{"project": "dm"}}); !CodeIs(err, CodeBadValue) {
		t.Errorf("cancel with values: err = %v, want code %s", err, CodeBadValue)
	}
}

// TestValidateAnswerRefusesBadAnswers walks the answer rules: an unknown field
// name, a missing required field, and every value that does not fit its kind.
func TestValidateAnswerRefusesBadAnswers(t *testing.T) {
	full := Values{
		"project": "dm",
		"count":   3,
		"live":    false,
		"mode":    "team",
		"tests":   []string{"go"},
		"size":    20,
		"colour":  "#ff0000",
	}
	with := func(name string, v any) Values {
		out := make(Values, len(full))
		for k, val := range full {
			out[k] = val
		}
		if v == nil {
			delete(out, name)
		} else {
			out[name] = v
		}
		return out
	}
	cases := map[string]struct {
		values Values
		want   string
	}{
		"unknown field":        {with("shade", "#fff"), CodeUnknownField},
		"a note answered":      {with("help", "text"), CodeBadType},
		"required left out":    {with("project", nil), CodeBadValue},
		"required blank":       {with("project", "   "), CodeBadValue},
		"text gets a number":   {with("project", 3), CodeBadType},
		"colour gets a bool":   {with("colour", true), CodeBadType},
		"number gets a string": {with("count", "3"), CodeBadType},
		"number gets a float":  {with("count", 1.5), CodeBadType},
		"toggle gets a number": {with("live", 1), CodeBadType},
		"choice gets a list":   {with("mode", []string{"solo"}), CodeBadType},
		"multi gets a string":  {with("tests", "go"), CodeBadType},
		"range gets a bool":    {with("size", true), CodeBadType},
		"choice not offered":   {with("mode", "duo"), CodeBadValue},
		"multi not offered":    {with("tests", []string{"docs"}), CodeBadValue},
		"multi picks twice":    {with("tests", []string{"go", "go"}), CodeBadValue},
		"number under min":     {with("count", 0), CodeBadValue},
		"number over max":      {with("count", 11), CodeBadValue},
		"range over max":       {with("size", 101), CodeBadValue},
		"text past maxLength":  {with("project", strings.Repeat("d", 33)), CodeBadValue},
		"text with a newline":  {with("project", "d\nm"), CodeBadValue},
	}
	for name, c := range cases {
		err := ValidateAnswer(allFields(), &AnswerReq{Values: c.values})
		if !CodeIs(err, c.want) {
			t.Errorf("%s: err = %v, want code %s", name, err, c.want)
		}
	}
}

// TestValidateAnswerRefusesAnEmptyRequiredMulti proves required grades the
// shape of the value and not only its presence.
func TestValidateAnswerRefusesAnEmptyRequiredMulti(t *testing.T) {
	fields := []Field{{Name: "tests", Kind: KindMulti, Required: true, Options: []Option{"go", "ui"}}}
	if err := ValidateAnswer(fields, &AnswerReq{Values: Values{"tests": []string{}}}); !CodeIs(err, CodeBadValue) {
		t.Errorf("empty required multi: err = %v, want code %s", err, CodeBadValue)
	}
	if err := ValidateAnswer(fields, &AnswerReq{Values: Values{"tests": []string{"go"}}}); err != nil {
		t.Fatalf("ValidateAnswer: %v", err)
	}
}

// TestCapsRefuse proves one form cannot grow without limit: too many fields and
// too many options refuse with form_full.
func TestCapsRefuse(t *testing.T) {
	many := make([]Field, MaxFields+1)
	for i := range many {
		many[i] = Field{Name: "f" + strings.Repeat("x", i), Kind: KindToggle}
	}
	if err := ValidateOpen(&OpenReq{AskedBy: "pi", Fields: many}); !CodeIs(err, CodeFormFull) {
		t.Errorf("too many fields: err = %v, want code %s", err, CodeFormFull)
	}
	opts := make([]Option, MaxOptions+1)
	for i := range opts {
		opts[i] = Option("o" + strings.Repeat("x", i))
	}
	err := ValidateOpen(&OpenReq{AskedBy: "pi", Fields: []Field{{Name: "tests", Kind: KindMulti, Options: opts}}})
	if !CodeIs(err, CodeFormFull) {
		t.Errorf("too many options: err = %v, want code %s", err, CodeFormFull)
	}
}

// TestFieldCost proves the cost counts the bytes a listing carries: the name,
// label, note text, option labels and the string content of a declared value,
// and nothing for a number.
func TestFieldCost(t *testing.T) {
	fields := []Field{
		{Name: "nn", Kind: KindText, Label: "ll", Value: "vv"},
		{Name: "c", Kind: KindChoice, Options: []Option{"op", "xyz"}},
		{Name: "note", Kind: KindNote, Text: "ttt"},
		{Name: "multi", Kind: KindMulti, Options: []Option{"go"}, Value: []string{"go", "ui"}},
		{Name: "n", Kind: KindNumber, Value: 12345},
	}
	want := 2 + 2 + 2 + // name, label, value
		1 + 2 + 3 + // name, two option labels
		4 + 3 + // name, text
		5 + 2 + 2 + 2 + // name, option label, two multi values
		1 // name of a number, which has no string content
	if got := FieldCost(fields); got != want {
		t.Errorf("FieldCost = %d, want %d", got, want)
	}
	listed := []Request{{Fields: fields[:1]}, {Fields: fields[:2]}}
	if got := StoreCost(listed); got != 6+12 {
		t.Errorf("StoreCost = %d, want 18", got)
	}
}

// TestCheckRoom proves the store caps refuse an open past either bound with
// form_full, and that a form inside both bounds is accepted.
func TestCheckRoom(t *testing.T) {
	one := &OpenReq{AskedBy: "pi", Fields: []Field{{Name: "project", Kind: KindText}}}
	if err := CheckRoom(nil, one); err != nil {
		t.Fatalf("CheckRoom of an empty store: %v", err)
	}
	listed := make([]Request, MaxListed)
	for i := range listed {
		listed[i] = Request{ID: "f1", Fields: one.Fields}
	}
	if err := CheckRoom(listed[:MaxListed-1], one); err != nil {
		t.Errorf("the form before the count cap: %v", err)
	}
	if err := CheckRoom(listed, one); !CodeIs(err, CodeFormFull) {
		t.Errorf("the form past the count cap: err = %v, want code %s", err, CodeFormFull)
	}
	big := make([]Field, MaxFields)
	for i := range big {
		big[i] = Field{
			Name:    "f" + strings.Repeat("x", i),
			Kind:    KindNote,
			Text:    strings.Repeat("t", MaxText-1),
			Label:   strings.Repeat("l", MaxLine),
			Options: []Option{Option(strings.Repeat("o", MaxLine)), Option(strings.Repeat("p", MaxLine))},
		}
		big[i].Kind = KindMulti
	}
	if err := CheckRoom(nil, &OpenReq{AskedBy: "pi", Fields: big}); !CodeIs(err, CodeFormFull) {
		t.Errorf("the form past the byte cap: err = %v, want code %s", err, CodeFormFull)
	}
}

// TestRequestCarriesWhoAsked proves the stored request paints the border: title
// and askedBy round-trip through the state file under the open body's names, so
// a client that attaches mid-form knows what asked.
func TestRequestCarriesWhoAsked(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	req := Request{
		ID: "f1", Pane: "w1p1", Title: "Project colour", AskedBy: "pi", At: at,
		Fields: []Field{{Name: "project", Kind: KindText}},
	}
	b, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if got["title"] != "Project colour" {
		t.Errorf("title = %v", got["title"])
	}
	if got["askedBy"] != "pi" {
		t.Errorf("askedBy = %v", got["askedBy"])
	}
	back := Request{}
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	if back.Title != req.Title || back.AskedBy != req.AskedBy || back.Pane != req.Pane || !back.At.Equal(at) {
		t.Fatalf("round trip = %+v", back)
	}
	if len(back.Fields) != 1 || back.Fields[0].Name != "project" {
		t.Fatalf("round trip lost the fields: %+v", back)
	}
	if err := back.Validate(); err != nil {
		t.Fatalf("Validate of the round-tripped request: %v", err)
	}
}

// TestRequestValidate proves a stored request is checked the way a loader needs:
// the id, the pane, who asked, the fields and a stored answer all pass their
// rules, and a request that breaks one is dropped rather than trusted.
func TestRequestValidate(t *testing.T) {
	good := func() *Request {
		return &Request{
			ID: "f1", Pane: "w1p1", Title: "t", AskedBy: "pi",
			Fields: []Field{{Name: "project", Kind: KindText, Required: true}},
		}
	}
	if err := good().Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	answered := good()
	answered.Answer = &Answer{Values: Values{"project": "dm"}}
	if err := answered.Validate(); err != nil {
		t.Fatalf("Validate of an answered request: %v", err)
	}
	cases := map[string]struct {
		req  func() *Request
		want string
	}{
		"empty id":                    {func() *Request { r := good(); r.ID = ""; return r }, CodeInvalidPayload},
		"id with a space":             {func() *Request { r := good(); r.ID = "f 1"; return r }, CodeInvalidPayload},
		"id with a control character": {func() *Request { r := good(); r.ID = "f\n1"; return r }, CodeInvalidPayload},
		"id past the cap": {func() *Request {
			r := good()
			r.ID = strings.Repeat("f", MaxID+1)
			return r
		}, CodeInvalidPayload},
		"no pane":         {func() *Request { r := good(); r.Pane = ""; return r }, CodeInvalidPayload},
		"no askedBy":      {func() *Request { r := good(); r.AskedBy = ""; return r }, CodeNoAskedBy},
		"no fields":       {func() *Request { r := good(); r.Fields = nil; return r }, CodeInvalidPayload},
		"unknown kind":    {func() *Request { r := good(); r.Fields[0].Kind = "textarea"; return r }, CodeUnknownKind},
		"duplicate field": {func() *Request { r := good(); r.Fields = append(r.Fields, r.Fields[0]); return r }, CodeDuplicateField},
		"answer names an unknown field": {func() *Request {
			r := good()
			r.Answer = &Answer{Values: Values{"shade": "#fff"}}
			return r
		}, CodeUnknownField},
		"answer leaves required out": {func() *Request {
			r := good()
			r.Answer = &Answer{Values: Values{}}
			return r
		}, CodeBadValue},
		"cancel carries values": {func() *Request {
			r := good()
			r.Answer = &Answer{Cancel: true, Values: Values{"project": "dm"}}
			return r
		}, CodeBadValue},
	}
	for name, c := range cases {
		if err := c.req().Validate(); !CodeIs(err, c.want) {
			t.Errorf("%s: err = %v, want code %s", name, err, c.want)
		}
	}
}

// TestParseOpen proves the form-open decoder is strict and applies the open
// rules: the spec body parses, an unknown field anywhere, trailing data and a
// non-object body all fail.
func TestParseOpen(t *testing.T) {
	req, err := ParseOpen(json.RawMessage(specOpen))
	if err != nil {
		t.Fatalf("ParseOpen of the spec body: %v", err)
	}
	if req.AskedBy != "pi" || len(req.Fields) != 4 {
		t.Fatalf("parsed %+v", req)
	}
	cases := map[string]struct {
		body string
		want string
	}{
		"array":                         {`[]`, CodeInvalidPayload},
		"unknown field":                 {`{"askedBy":"pi","fields":[{"name":"p","kind":"text"}],"extra":1}`, CodeInvalidPayload},
		"unknown field in a form field": {`{"askedBy":"pi","fields":[{"name":"p","kind":"text","placeholder":"x"}]}`, CodeInvalidPayload},
		"option as an object":           {`{"askedBy":"pi","fields":[{"name":"c","kind":"choice","options":[{"label":"a"}],"text":"x"}]}`, CodeInvalidPayload},
		"trailing data":                 {`{"askedBy":"pi","fields":[{"name":"p","kind":"text"}]} {}`, CodeInvalidPayload},
		"blank body":                    {``, CodeNoAskedBy},
		"no askedBy":                    {`{"fields":[{"name":"p","kind":"text"}]}`, CodeNoAskedBy},
		"no fields":                     {`{"askedBy":"pi","fields":[]}`, CodeInvalidPayload},
		"no fields key":                 {`{"askedBy":"pi"}`, CodeInvalidPayload},
		"unknown kind":                  {`{"askedBy":"pi","fields":[{"name":"p","kind":"textarea"}]}`, CodeUnknownKind},
	}
	for name, c := range cases {
		if _, err := ParseOpen(json.RawMessage(c.body)); !CodeIs(err, c.want) {
			t.Errorf("%s: err = %v, want code %s", name, err, c.want)
		}
	}
}

// TestParseAnswer proves the form-answer decoder is strict: a body with an
// unknown field, a trailing object or a non-object fails, and a well-formed body
// decodes but is not yet graded against fields it has never seen.
func TestParseAnswer(t *testing.T) {
	req, err := ParseAnswer(json.RawMessage(`{"cancel":false,"values":{"project":"dm"}}`))
	if err != nil {
		t.Fatalf("ParseAnswer: %v", err)
	}
	if req.Cancel || req.Values["project"] != "dm" {
		t.Fatalf("parsed %+v", req)
	}
	if req, err := ParseAnswer(json.RawMessage(`{}`)); err != nil || req.Values != nil {
		t.Fatalf("empty body: %+v, %v", req, err)
	}
	cases := map[string]string{
		"array":         `[]`,
		"unknown field": `{"values":{},"extra":true}`,
		"trailing":      `{"cancel":true} {}`,
	}
	for name, body := range cases {
		if _, err := ParseAnswer(json.RawMessage(body)); !CodeIs(err, CodeInvalidPayload) {
			t.Errorf("%s: err = %v, want code %s", name, err, CodeInvalidPayload)
		}
	}
}

// TestParseAwait proves the form-await decoder is strict, that an empty body is
// the default wait, and that a negative timeout is refused.
func TestParseAwait(t *testing.T) {
	for name, body := range map[string]string{
		"empty":        ``,
		"empty object": `{}`,
		"zero":         `{"timeoutMs":0}`,
	} {
		req, err := ParseAwait(json.RawMessage(body))
		if err != nil {
			t.Errorf("%s: ParseAwait: %v", name, err)
			continue
		}
		if req.TimeoutMs != 0 {
			t.Errorf("%s: TimeoutMs = %d", name, req.TimeoutMs)
		}
	}
	req, err := ParseAwait(json.RawMessage(`{"timeoutMs":250}`))
	if err != nil {
		t.Fatalf("ParseAwait: %v", err)
	}
	if got := req.Wait(); got != 250*time.Millisecond {
		t.Errorf("Wait = %v", got)
	}
	for name, body := range map[string]string{
		"negative":      `{"timeoutMs":-1}`,
		"array":         `[]`,
		"unknown field": `{"timeoutMs":10,"extra":1}`,
		"trailing":      `{"timeoutMs":10} {}`,
	} {
		if _, err := ParseAwait(json.RawMessage(body)); !CodeIs(err, CodeInvalidPayload) {
			t.Errorf("%s: err = %v, want code %s", name, err, CodeInvalidPayload)
		}
	}
}

// TestAwaitWaitClampsToDefault proves a request can shorten the wait but never
// park past DefaultAwait, and that no body waits the default.
func TestAwaitWaitClampsToDefault(t *testing.T) {
	cases := []struct {
		ms   int
		want time.Duration
	}{
		{0, DefaultAwait},
		{-1, DefaultAwait},
		{1000, time.Second},
		{int(DefaultAwait/time.Millisecond) - 1, DefaultAwait - time.Millisecond},
		{int(DefaultAwait/time.Millisecond) + 1, DefaultAwait},
		{3600000, DefaultAwait},
	}
	for _, c := range cases {
		req := &AwaitReq{TimeoutMs: c.ms}
		if got := req.Wait(); got != c.want {
			t.Errorf("Wait(%d) = %v, want %v", c.ms, got, c.want)
		}
	}
	var nilReq *AwaitReq
	if got := nilReq.Wait(); got != DefaultAwait {
		t.Errorf("Wait(nil) = %v, want %v", got, DefaultAwait)
	}
}

// TestDuplicateOptionLabelRefused proves two identical labels are refused on a
// choice and on a multi: the answer carries the label, so a collision leaves it
// ambiguous. The same label on two different fields is legal.
func TestDuplicateOptionLabelRefused(t *testing.T) {
	for name, field := range map[string]Field{
		"choice": {Name: "mode", Kind: KindChoice, Options: []Option{"solo", "solo"}},
		"multi":  {Name: "tests", Kind: KindMulti, Options: []Option{"go", "ui", "go"}},
	} {
		if err := ValidateOpen(&OpenReq{AskedBy: "pi", Fields: []Field{field}}); !CodeIs(err, CodeInvalidPayload) {
			t.Errorf("%s with a duplicate label: err = %v, want code %s", name, err, CodeInvalidPayload)
		}
	}
	two := []Field{
		{Name: "mode", Kind: KindChoice, Options: []Option{"solo", "team"}},
		{Name: "other", Kind: KindChoice, Options: []Option{"solo", "team"}},
	}
	if err := ValidateOpen(&OpenReq{AskedBy: "pi", Fields: two}); err != nil {
		t.Errorf("the same labels on two fields: %v", err)
	}
}

// TestRequestFieldNames proves the published JSON names, because a client and
// the bridge are coded against them.
func TestRequestFieldNames(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	req := Request{
		ID: "f1", Pane: "w1p1", Title: "Project colour", AskedBy: "pi", At: at,
		Fields: []Field{{
			Name: "mode", Kind: KindChoice, Label: "Mode", Value: "solo",
			Required: true, MaxLength: intPtr(4), Min: intPtr(1), Max: intPtr(9), Step: intPtr(1),
			Options: []Option{"solo", "team"}, Text: "pick one",
		}},
		Answer: &Answer{At: at, Values: Values{"mode": "solo"}},
	}
	b, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"id", "pane", "title", "askedBy", "at", "fields", "answer"} {
		if _, ok := got[key]; !ok {
			t.Errorf("Request has no %q", key)
		}
	}
	f := got["fields"].([]any)[0].(map[string]any)
	for _, key := range []string{
		"name", "kind", "label", "value", "required", "maxLength", "min", "max", "step", "options", "text",
	} {
		if _, ok := f[key]; !ok {
			t.Errorf("Field has no %q", key)
		}
	}
	a := got["answer"].(map[string]any)
	for _, key := range []string{"at", "values"} {
		if _, ok := a[key]; !ok {
			t.Errorf("Answer has no %q", key)
		}
	}
	open := mustKeys(t, &OpenReq{AskedBy: "pi", Fields: []Field{{Name: "p", Kind: KindText}}})
	for _, key := range []string{"askedBy", "fields"} {
		if _, ok := open[key]; !ok {
			t.Errorf("OpenReq has no %q", key)
		}
	}
	answer := mustKeys(t, &AnswerReq{Cancel: true})
	if _, ok := answer["cancel"]; !ok {
		t.Error("AnswerReq has no cancel")
	}
	await := mustKeys(t, &AwaitReq{})
	if _, ok := await["timeoutMs"]; ok {
		t.Error("a zero AwaitReq carries timeoutMs")
	}
	if _, ok := mustKeys(t, &AwaitReq{TimeoutMs: 250})["timeoutMs"]; !ok {
		t.Error("AwaitReq has no timeoutMs")
	}
	for name, reply := range map[string]any{
		"OpenReply":   &OpenReply{ID: "f1"},
		"AwaitReply":  &AwaitReply{Pending: true},
		"ListReply":   &ListReply{},
		"ClosedReply": &ClosedReply{},
	} {
		keys := mustKeys(t, reply)
		want := map[string][]string{
			"OpenReply":   {"id"},
			"AwaitReply":  {"pending"},
			"ListReply":   {"forms"},
			"ClosedReply": {"closed"},
		}[name]
		for _, key := range want {
			if _, ok := keys[key]; !ok {
				t.Errorf("%s has no %q", name, key)
			}
		}
	}
}

// mustKeys marshals v and returns its JSON object keys.
func mustKeys(t *testing.T, v any) map[string]any {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]any{}
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// TestOptionalKeysAreAbsent proves an open form carries no answer key, and a
// cancel carries no values key, so a reader can tell absent from empty.
func TestOptionalKeysAreAbsent(t *testing.T) {
	b, err := json.Marshal(Request{ID: "f1", Pane: "w1p1", Fields: []Field{{Name: "p", Kind: KindText}}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), `"answer"`) {
		t.Errorf("an open form carries answer: %s", b)
	}
	if strings.Contains(string(b), `"title"`) {
		t.Errorf("a request with no title carries one: %s", b)
	}
	b, err = json.Marshal(Answer{Cancel: true})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), `"values"`) {
		t.Errorf("a bare cancel carries values: %s", b)
	}
	keys := mustKeys(t, Field{Name: "p", Kind: KindText})
	for _, key := range []string{"value", "required", "maxLength", "min", "max", "step", "options", "text"} {
		if _, ok := keys[key]; ok {
			t.Errorf("a bare text field carries %q: %v", key, keys)
		}
	}
}
