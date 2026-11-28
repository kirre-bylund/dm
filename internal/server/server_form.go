package server

import (
	"dm/internal/form"
	"dm/internal/secrets"
	"dm/internal/wire"
)

// The form store: the forms a caller puts to the reader on a pane, the sibling
// of the ask store. The requests live in the session state file the way ask
// requests do, so a client that attaches mid-form sees the open ones. These
// actions are the only door: no keystroke path, no float and no endpoint
// reaches the store.

// formStore lists one form on a pane and returns the id the server gave it. The
// open rules and the store caps are applied before the form gets an id or
// touches the state, so a refused open leaves the store exactly as it stood.
func (s *server) formStore(pane string, req *form.OpenReq) (string, error) {
	if pane == "" {
		return "", form.Refuse(form.CodeInvalidPayload, "form-open needs a pane")
	}
	if err := form.ValidateOpen(req); err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.paneInTreeLocked(pane) {
		return "", form.Refuse(form.CodeInvalidPayload, "no pane %q", pane)
	}
	// The payload is scrubbed before the cost check, so the cap measures what
	// is stored and a value never reaches state.json or a snapshot. The scrub
	// keeps every byte length, so the cost is the same either way.
	needles := s.scrubNeedlesLocked()
	title := secrets.RedactText(req.Title, needles)
	askedBy := secrets.RedactText(req.AskedBy, needles)
	fields := scrubFields(req.Fields, needles)
	room := &form.OpenReq{Title: title, AskedBy: askedBy, Fields: fields}
	if err := form.CheckRoom(s.st.Form, room); err != nil {
		return "", err
	}
	id := s.st.NewFormID()
	s.st.Form = append(s.st.Form, form.Request{
		ID:      id,
		Pane:    pane,
		Title:   title,
		AskedBy: askedBy,
		At:      askTime(),
		Fields:  fields,
	})
	err := s.st.Save()
	s.pushFormLocked()
	return id, err
}

// formClose drops one form from the store and reports whether it removed one.
// It is idempotent: an id that names nothing is a success that changed nothing.
// An answered form stays listed until this runs, so a late client still sees
// the outcome.
func (s *server) formClose(id string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.st.FormIndex(id)
	if i < 0 {
		return false, nil
	}
	s.st.Form = append(s.st.Form[:i], s.st.Form[i+1:]...)
	if len(s.st.Form) == 0 {
		s.st.Form = nil
	}
	err := s.st.Save()
	s.pushFormLocked()
	return true, err
}

// formList returns every listed form, oldest first, as a copy so the reply is
// built outside the lock. An empty store returns an empty slice, so the JSON is
// an empty array and a client never has to special-case null.
func (s *server) formList() []form.Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]form.Request, len(s.st.Form))
	copy(out, s.st.Form)
	return out
}

// pushFormLocked pushes the snapshot the store change asks for, so a live
// client sees the new list. The caller holds s.mu.
func (s *server) pushFormLocked() {
	s.broadcastLocked(wire.Msg{Type: "snapshot", Snap: s.snapshotLocked()})
}

// scrubFields returns a copy of fields with every operator-visible string
// scrubbed: the label, the note text, each option label and the string content
// of a declared default. The copy is what enters the store, so the request's own
// slices are never aliased into state. A nil option list stays nil; an empty
// list stays empty. A field name is a key the answer is written under, the way
// a tool call id is for ask, and is not text.
func scrubFields(fields []form.Field, needles [][]byte) []form.Field {
	if fields == nil {
		return nil
	}
	out := make([]form.Field, len(fields))
	for i, f := range fields {
		out[i] = f
		out[i].Label = secrets.RedactText(f.Label, needles)
		out[i].Text = secrets.RedactText(f.Text, needles)
		out[i].Value = scrubValue(f.Value, needles)
		if f.Options == nil {
			continue
		}
		opts := make([]form.Option, len(f.Options))
		for j, o := range f.Options {
			opts[j] = form.Option(secrets.RedactText(string(o), needles))
		}
		out[i].Options = opts
	}
	return out
}

// scrubValue scrubs the string content of one field value and leaves the rest
// alone: a number and a toggle carry no text. A multi is a list of labels, so
// every entry is scrubbed whether it arrived as []string or as the []any a
// decoded body holds.
func scrubValue(v any, needles [][]byte) any {
	switch val := v.(type) {
	case string:
		return secrets.RedactText(val, needles)
	case []string:
		out := make([]string, len(val))
		for i, e := range val {
			out[i] = secrets.RedactText(e, needles)
		}
		return out
	case []any:
		out := make([]any, len(val))
		for i, e := range val {
			out[i] = scrubValue(e, needles)
		}
		return out
	}
	return v
}

// wireForms flattens the store into the snapshot shape. Unlike the ask store,
// a settled form stays listed: the answer is part of the snapshot, so a client
// that attaches after the submit paints the outcome instead of asking again.
func wireForms(forms []form.Request) []wire.Form {
	if len(forms) == 0 {
		return nil
	}
	out := make([]wire.Form, len(forms))
	for i, f := range forms {
		out[i] = wire.Form{
			ID: f.ID, Pane: f.Pane, Title: f.Title, AskedBy: f.AskedBy, At: f.At,
			Fields: wireFields(f.Fields), Answer: wireAnswer(f.Answer),
		}
	}
	return out
}

// wireFields flattens one form's fields into the wire shape.
func wireFields(fields []form.Field) []wire.FormField {
	if len(fields) == 0 {
		return nil
	}
	out := make([]wire.FormField, len(fields))
	for i, f := range fields {
		out[i] = wire.FormField{
			Name: f.Name, Kind: f.Kind, Label: f.Label, Value: f.Value,
			Required: f.Required, MaxLength: f.MaxLength, Min: f.Min,
			Max: f.Max, Step: f.Step, Options: wireFormOptions(f.Options),
			Text: f.Text,
		}
	}
	return out
}

// wireFormOptions flattens one field's option labels into the wire shape.
func wireFormOptions(opts []form.Option) []wire.FormOption {
	if len(opts) == 0 {
		return nil
	}
	out := make([]wire.FormOption, len(opts))
	for i, o := range opts {
		out[i] = wire.FormOption(o)
	}
	return out
}

// wireAnswer flattens a form's answer into the wire shape, nil while the form
// is open.
func wireAnswer(a *form.Answer) *wire.FormAnswer {
	if a == nil {
		return nil
	}
	return &wire.FormAnswer{At: a.At, Cancel: a.Cancel, Values: a.Values}
}
