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
	"strings"
	"time"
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
