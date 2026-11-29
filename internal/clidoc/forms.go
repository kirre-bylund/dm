package clidoc

import "dm/internal/form"

// The form surface, documented once for the man page, the HTML page and
// llms.txt. A form is JSON in and JSON out: the caller names fields and dm
// paints them with its own components, so a caller never draws and cannot forge
// a screen.

// FormsIntro says what a form is and who answers it.
const FormsIntro = "A form asks the reader for input and gives the answer back as JSON. " +
	"The caller sends a document and never draws: dm paints it with its own components, " +
	"so a form can ask for the wrong thing but cannot forge a prompt, an escape sequence " +
	"or a glyph run. askedBy is required and painted in the border, so the reader " +
	"always knows what asked."

// FormsFlow is the verbs and the lifecycle.
const FormsFlow = "dm form open --pane P --spec - reads the document on stdin and prints the id. " +
	"dm form await <id> blocks to its bound and prints pending rather than blocking past it, " +
	"so a caller loops on it. dm form answer <id> settles one without a hand. " +
	"dm form close <id> drops it, idempotently. dm form list shows what the session holds, " +
	"answered forms included."

// FormsPayload is the shape of the two documents.
const FormsPayload = "The open body carries title, askedBy and fields. " +
	"A field carries name, which is the answer's key and must be unique, kind, label, " +
	"an optional value, an optional section and whatever its kind takes. " +
	"A section groups fields under a tab: name it on every field or on none, keep one " +
	"section's fields together and draw eight sections at most. The answer stays one " +
	"flat object keyed by field name, so a section never changes it. " +
	"The answer carries values, one entry per field that carries one, and cancel when the " +
	"reader declined. A note is never answered, an optional text or multi left blank is left " +
	"out, and a colour always comes back."

// FormsCodes is the refusal line and the sentence that explains it.
const FormsCodes = "A refusal is one line on stderr and exit 1, as dm: form: <code>: <message>. " +
	"The codes are listed below, and the message names the field when it can."

// formKind is one row of the vocabulary: the kind, the value it holds, the keys
// it takes on the field beyond the shared ones, and what the answer gives back.
type formKind struct {
	kind, value, keys, answer string
}

// formKinds is the closed vocabulary, in the order it was added. The renderers
// read it, and TestFormPageNamesEveryKind reads internal/form so a kind added
// there without a row here fails the build.
var formKinds = []formKind{
	{form.KindText, "string", "maxLength", "string"},
	{form.KindNumber, "integer", "min, max", "integer"},
	{form.KindRange, "integer", "min, max, step", "integer"},
	{form.KindToggle, "boolean", "none", "boolean"},
	{form.KindChoice, "string", "options, two or more", "the label"},
	{form.KindMulti, "array of strings", "options, one or more", "the labels"},
	{form.KindColour, "#rrggbb", "none", "#rrggbb"},
	{form.KindNote, "none", "text", "nothing, never focusable"},
}

// formField is one row of a field's shared keys.
type formField struct {
	name, typ, desc string
}

// formFieldKeys is what every kind takes, whatever it is.
var formFieldKeys = []formField{
	{"name", "string", "the answer's key, unique in the form"},
	{"kind", "string", "one of the eight"},
	{"label", "string", "what the reader sees; the name is never painted"},
	{"value", "varies", "the declared default, checked against its own kind"},
	{"required", "boolean", "graded on the answer, not on the open"},
	{"section", "string", "the tab the field sits under; every field names one or none does"},
}

// formJSON is one row of the shapes a verb prints under --json.
type formJSON struct {
	verb, shape string
}

// formJSONs is the machine-readable half of every verb.
var formJSONs = []formJSON{
	{"dm form open", `{"id":"f1"}`},
	{"dm form list", `{"forms":[{...}]}`},
	{"dm form await", `{"pending":true}` + " or " + `{"answer":{"at":"...","values":{...}}}`},
	{"dm form answer", `{"at":"...","values":{...}}`},
	{"dm form close", `{"closed":true}`},
}

// formCode is one refusal: the code and when the server returns it.
type formCode struct {
	code, when string
}

// formCodes is every refusal the store can return. TestFormPageNamesEveryCode
// parses internal/form so a code added there without a row here fails.
var formCodes = []formCode{
	{form.CodeNoAskedBy, "askedBy is blank"},
	{form.CodeInvalidPayload, "the body does not parse, or a field shape is wrong"},
	{form.CodeDuplicateField, "two fields share a name"},
	{form.CodeUnknownKind, "a kind outside the eight"},
	{form.CodeMissingSection, "some fields name a section and others do not"},
	{form.CodeBadSection, "a section name that breaks its shape, or one whose fields do not sit together"},
	{form.CodeUnexpectedOptions, "options on a kind that takes none"},
	{form.CodeMissingOption, "a choice or a multi with no options"},
	{form.CodeSingleOption, "a choice with one label, which is a toggle"},
	{form.CodeBadType, "a value of the wrong type for its kind"},
	{form.CodeBadValue, "required left empty, past a bound, or a label the field never offered"},
	{form.CodeUnknownField, "an answer naming a field the form does not carry"},
	{form.CodeFormFull, "past the field, listed form or byte cap"},
	{form.CodeExists, "a second answer to one form"},
	{form.CodeNotFound, "an id the store does not hold"},
}

// formCodesLine is the one-line code list llms.txt carries, because the one-pass
// page has no room for the table.
func formCodesLine() string {
	line := "Refusal codes: "
	for i, c := range formCodes {
		if i > 0 {
			line += ", "
		}
		line += "`" + c.code + "`"
	}
	return line + "."
}
