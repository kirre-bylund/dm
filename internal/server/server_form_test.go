package server

// The form store's daemon actions: the five that open, await, answer and close
// one form, and the snapshot that carries the list.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"dm/internal/form"
	"dm/internal/session"
	"dm/internal/testutil"
	"dm/internal/wire"
)

// formServer is an in-process server over a temp state dir with one pane in its
// tree, so an open can name a pane that exists.
func formServer(t *testing.T) (*server, string) {
	t.Helper()
	st := session.NewStateAt(t.TempDir(), "formserver")
	pane := testutil.RootPane(st)
	return railServer(st), pane
}

// formOpenBody is a three-field open: a required text, a choice with two
// labels and a note.
const formOpenBody = `{"title":"Project colour","askedBy":"pi","fields":[
	{"name":"project","kind":"text","label":"Project","value":"dm","required":true,"maxLength":32},
	{"name":"mode","kind":"choice","label":"Mode","options":["solo","team"],"value":"solo"},
	{"name":"notes","kind":"note","text":"Applies to every workspace."}
]}`

// formGoodAnswer answers formOpenBody: the required text and the choice. The
// note carries no value.
const formGoodAnswer = `{"values":{"project":"next","mode":"team"}}`

// formCall sends one form action and returns its reply.
func formCall(t *testing.T, s *server, cl *client, conn net.Conn, action, target, res string) wire.Msg {
	t.Helper()
	if cl == nil {
		cl, conn = boxConn(t)
	}
	s.handleReq(cl, wire.Msg{Type: "req", Action: action, Target: target, Res: json.RawMessage(res)})
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	m, err := wire.ReadMsg(conn)
	if err != nil {
		t.Fatalf("%s reply: %v", action, err)
	}
	return m
}

// formOpen opens one form and returns its id, failing the test on any refusal.
func formOpen(t *testing.T, s *server, pane string) string {
	t.Helper()
	m := formCall(t, s, nil, nil, "form-open", pane, formOpenBody)
	if !m.OK {
		t.Fatalf("form-open: %s", m.Error)
	}
	var rep form.OpenReply
	if err := json.Unmarshal(m.Res, &rep); err != nil {
		t.Fatalf("form-open reply: %v", err)
	}
	return rep.ID
}

// formCode reads the code out of a reply's error text, the way a bridge does:
// the code is the first field after the form prefix.
func formCode(text string) string {
	rest, ok := strings.CutPrefix(text, "form: ")
	if !ok {
		return ""
	}
	code, _, ok := strings.Cut(rest, ":")
	if !ok {
		return ""
	}
	return code
}

// TestFormOpenListsAndSnapshots proves an open form lands in the state file and
// in the snapshot, with the pane, who asked, the title, the fields and no
// answer: a client that attaches mid-form paints it from the snapshot alone.
func TestFormOpenListsAndSnapshots(t *testing.T) {
	t.Parallel()
	s, pane := formServer(t)
	id := formOpen(t, s, pane)
	if id != "f1" {
		t.Errorf("first form id = %q, want f1", id)
	}
	snap := snapshot(s)
	if len(snap.Form) != 1 {
		t.Fatalf("snapshot carries %d forms, want 1", len(snap.Form))
	}
	got := snap.Form[0]
	if got.ID != id || got.Pane != pane || got.AskedBy != "pi" || got.Title != "Project colour" {
		t.Errorf("snapshot form = %+v", got)
	}
	if got.Answer != nil {
		t.Errorf("an open form carries an answer: %+v", got.Answer)
	}
	if len(got.Fields) != 3 {
		t.Fatalf("snapshot fields = %+v, want three", got.Fields)
	}
	text := got.Fields[0]
	if text.Name != "project" || text.Kind != form.KindText || text.Label != "Project" ||
		text.Value != "dm" || !text.Required || text.MaxLength == nil || *text.MaxLength != 32 {
		t.Errorf("text field = %+v", text)
	}
	choice := got.Fields[1]
	if choice.Kind != form.KindChoice || len(choice.Options) != 2 || choice.Options[1] != "team" {
		t.Errorf("choice field = %+v", choice)
	}
	note := got.Fields[2]
	if note.Kind != form.KindNote || note.Text != "Applies to every workspace." {
		t.Errorf("note field = %+v", note)
	}
	st, err := session.LoadStateAt(s.st.Dir(), s.st.Name)
	if err != nil {
		t.Fatalf("reload state: %v", err)
	}
	if len(st.Form) != 1 || st.Form[0].ID != id || st.Form[0].Title != "Project colour" {
		t.Fatalf("state file carries %+v", st.Form)
	}
	if st.FormSeq != 1 {
		t.Errorf("formSeq = %d, want 1", st.FormSeq)
	}
}

// TestFormOpenRefusals proves a bad open is refused with its code and touches
// nothing: the store is the same length and the state file is the same bytes.
func TestFormOpenRefusals(t *testing.T) {
	t.Parallel()
	s, pane := formServer(t)
	kept := formOpen(t, s, pane)
	before, err := os.ReadFile(s.st.StatePath())
	if err != nil {
		t.Fatalf("read state: %v", err)
	}

	cases := []struct {
		name string
		body string
		code string
	}{
		{"no askedBy", `{"fields":[{"name":"a","kind":"text"}]}`, form.CodeNoAskedBy},
		{"blank askedBy", `{"askedBy":" ","fields":[{"name":"a","kind":"text"}]}`, form.CodeNoAskedBy},
		{"no fields", `{"askedBy":"pi","fields":[]}`, form.CodeInvalidPayload},
		{"duplicate field", `{"askedBy":"pi","fields":[{"name":"a","kind":"text"},{"name":"a","kind":"toggle"}]}`, form.CodeDuplicateField},
		{"unknown kind", `{"askedBy":"pi","fields":[{"name":"a","kind":"warp"}]}`, form.CodeUnknownKind},
		{"options on text", `{"askedBy":"pi","fields":[{"name":"a","kind":"text","options":["x","y"]}]}`, form.CodeUnexpectedOptions},
		{"choice without options", `{"askedBy":"pi","fields":[{"name":"a","kind":"choice"}]}`, form.CodeMissingOption},
		{"choice with one option", `{"askedBy":"pi","fields":[{"name":"a","kind":"choice","options":["x"]}]}`, form.CodeSingleOption},
		{"wrong value type", `{"askedBy":"pi","fields":[{"name":"a","kind":"number","value":"one"}]}`, form.CodeBadType},
		{"not an object", `[]`, form.CodeInvalidPayload},
		{"unknown field", `{"askedBy":"pi","fields":[{"name":"a","kind":"text"}],"colour":"red"}`, form.CodeInvalidPayload},
	}
	for _, c := range cases {
		m := formCall(t, s, nil, nil, "form-open", pane, c.body)
		if m.OK {
			t.Errorf("%s: accepted", c.name)
			continue
		}
		if got := formCode(m.Error); got != c.code {
			t.Errorf("%s: code = %q, want %q (%s)", c.name, got, c.code, m.Error)
		}
	}
	if list := s.formList(); len(list) != 1 || list[0].ID != kept {
		t.Fatalf("a refused open moved the store: %+v", list)
	}
	after, err := os.ReadFile(s.st.StatePath())
	if err != nil {
		t.Fatalf("read state: %v", err)
	}
	if !bytes.Equal(before, after) {
		t.Error("a refused open rewrote the state file")
	}
}

// TestFormOpenRefusesUnknownPane proves the pane is checked against the session
// tree, so a form cannot name a pane that is gone.
func TestFormOpenRefusesUnknownPane(t *testing.T) {
	t.Parallel()
	s, _ := formServer(t)
	m := formCall(t, s, nil, nil, "form-open", "w9p9", formOpenBody)
	if m.OK || formCode(m.Error) != form.CodeInvalidPayload {
		t.Fatalf("unknown pane: ok=%v err=%q, want %s", m.OK, m.Error, form.CodeInvalidPayload)
	}
	if list := s.formList(); len(list) != 0 {
		t.Fatalf("store = %+v, want empty", list)
	}
}

// TestFormCloseIsIdempotent proves a close removes the form once and that a
// second close of the same id is a success that changed nothing.
func TestFormCloseIsIdempotent(t *testing.T) {
	t.Parallel()
	s, pane := formServer(t)
	id := formOpen(t, s, pane)

	m := formCall(t, s, nil, nil, "form-close", id, `{}`)
	if !m.OK {
		t.Fatalf("form-close: %s", m.Error)
	}
	var closed form.ClosedReply
	if err := json.Unmarshal(m.Res, &closed); err != nil {
		t.Fatalf("form-close reply: %v", err)
	}
	if !closed.Closed {
		t.Error("form-close did not report the removal")
	}
	if snap := snapshot(s); len(snap.Form) != 0 {
		t.Fatalf("snapshot carries %d forms, want none", len(snap.Form))
	}
	st, err := session.LoadStateAt(s.st.Dir(), s.st.Name)
	if err != nil {
		t.Fatalf("reload state: %v", err)
	}
	if len(st.Form) != 0 {
		t.Fatalf("state file carries %+v, want none", st.Form)
	}

	m = formCall(t, s, nil, nil, "form-close", id, `{}`)
	if !m.OK {
		t.Fatalf("second form-close: %s", m.Error)
	}
	closed = form.ClosedReply{}
	if err := json.Unmarshal(m.Res, &closed); err != nil {
		t.Fatalf("second form-close reply: %v", err)
	}
	if closed.Closed {
		t.Error("a second close removed something")
	}
	// A close of an id that never existed is the same success.
	if m := formCall(t, s, nil, nil, "form-close", "f99", `{}`); !m.OK {
		t.Fatalf("form-close of an unknown id: %s", m.Error)
	}
}

// TestFormListIsEmptyForAFreshSession proves no forms reads as an empty array,
// not a null that a client must special-case.
func TestFormListIsEmptyForAFreshSession(t *testing.T) {
	t.Parallel()
	s, _ := formServer(t)
	m := formCall(t, s, nil, nil, "form-list", "", `{}`)
	if !m.OK {
		t.Fatalf("form-list: %s", m.Error)
	}
	if string(m.Res) != `{"forms":[]}` {
		t.Fatalf("form-list reply = %s, want an empty array", m.Res)
	}
}

// TestFormListCarriesTheOpenForm proves the list reply is the stored request,
// oldest first, so a bridge reads the fields and the missing answer itself.
func TestFormListCarriesTheOpenForm(t *testing.T) {
	t.Parallel()
	s, pane := formServer(t)
	id := formOpen(t, s, pane)
	m := formCall(t, s, nil, nil, "form-list", "", `{}`)
	if !m.OK {
		t.Fatalf("form-list: %s", m.Error)
	}
	var rep form.ListReply
	if err := json.Unmarshal(m.Res, &rep); err != nil {
		t.Fatalf("form-list reply: %v", err)
	}
	if len(rep.Forms) != 1 || rep.Forms[0].ID != id || len(rep.Forms[0].Fields) != 3 {
		t.Fatalf("form-list = %+v", rep.Forms)
	}
	if rep.Forms[0].Answer != nil {
		t.Errorf("an open form is listed as answered: %+v", rep.Forms[0].Answer)
	}
}

// formReq is the smallest valid open request for the store cap tests.
func formReq(title string) *form.OpenReq {
	return &form.OpenReq{Title: title, AskedBy: "pi", Fields: []form.Field{{
		Name: "project", Kind: form.KindText, Label: "Project", Value: "dm",
	}}}
}

// TestFormOpenRefusesPastListedCap proves the store takes MaxListed forms and
// refuses the next one with form_full without touching the file, and that a
// close frees the room again.
func TestFormOpenRefusesPastListedCap(t *testing.T) {
	t.Parallel()
	s, pane := formServer(t)
	first := ""
	for i := 0; i < form.MaxListed; i++ {
		id, err := s.formStore(pane, formReq(fmt.Sprintf("form %d", i)))
		if err != nil {
			t.Fatalf("open %d: %v", i+1, err)
		}
		if i == 0 {
			first = id
		}
	}
	before, err := os.ReadFile(s.st.StatePath())
	if err != nil {
		t.Fatalf("read state: %v", err)
	}
	if _, err := s.formStore(pane, formReq("over the cap")); !form.CodeIs(err, form.CodeFormFull) {
		t.Fatalf("open past the cap: err = %v, want %s", err, form.CodeFormFull)
	}
	after, err := os.ReadFile(s.st.StatePath())
	if err != nil {
		t.Fatalf("read state: %v", err)
	}
	if !bytes.Equal(before, after) {
		t.Error("a refused open rewrote the state file")
	}
	if list := s.formList(); len(list) != form.MaxListed {
		t.Errorf("the store lists %d forms, want %d", len(list), form.MaxListed)
	}
	if closed, err := s.formClose(first); err != nil || !closed {
		t.Fatalf("close a form listed before the cap: closed=%v err=%v", closed, err)
	}
	if _, err := s.formStore(pane, formReq("after a close")); err != nil {
		t.Fatalf("open after a close freed room: %v", err)
	}
}

// TestFormOpenRefusesOverBudgetForm proves the store's byte budget refuses a
// form whose field text would push the listing past it, and leaves the store as
// it stood.
func TestFormOpenRefusesOverBudgetForm(t *testing.T) {
	t.Parallel()
	s, pane := formServer(t)
	kept, err := s.formStore(pane, formReq("small"))
	if err != nil {
		t.Fatalf("open a small form: %v", err)
	}
	// Eight fields of MaxOptions full-width labels: about twice the store's
	// byte budget, and every field inside its own caps.
	opts := func(prefix string) []form.Option {
		out := make([]form.Option, form.MaxOptions)
		for i := range out {
			out[i] = form.Option(fmt.Sprintf("%s-%d-%s", prefix, i, strings.Repeat("o", 900)))
		}
		return out
	}
	fields := make([]form.Field, 8)
	for i := range fields {
		name := fmt.Sprintf("field%d", i)
		fields[i] = form.Field{Name: name, Kind: form.KindMulti, Options: opts(name)}
	}
	big := &form.OpenReq{AskedBy: "pi", Fields: fields}
	if _, err := s.formStore(pane, big); !form.CodeIs(err, form.CodeFormFull) {
		t.Fatalf("over-budget open: err = %v, want %s", err, form.CodeFormFull)
	}
	if list := s.formList(); len(list) != 1 || list[0].ID != kept {
		t.Fatalf("store after the refusal = %+v", list)
	}
	st, err := session.LoadStateAt(s.st.Dir(), s.st.Name)
	if err != nil {
		t.Fatalf("reload state: %v", err)
	}
	if len(st.Form) != 1 || st.Form[0].ID != kept {
		t.Fatalf("state file after the refusal = %+v", st.Form)
	}
}

// TestFormAwaitReturnsPendingOnAnOpenForm proves a wait nobody answers answers
// pending, not an error, so a bridge can loop on it.
func TestFormAwaitReturnsPendingOnAnOpenForm(t *testing.T) {
	t.Parallel()
	s, pane := formServer(t)
	id := formOpen(t, s, pane)
	m := formCall(t, s, nil, nil, "form-await", id, `{"timeoutMs":20}`)
	if !m.OK {
		t.Fatalf("form-await: %s", m.Error)
	}
	var rep form.AwaitReply
	if err := json.Unmarshal(m.Res, &rep); err != nil {
		t.Fatalf("form-await reply: %v", err)
	}
	if !rep.Pending || rep.Answer != nil {
		t.Fatalf("form-await reply = %+v, want pending", rep)
	}
}

// TestFormAwaitReturnsTheAnswerOnceSettled proves an await parks until the
// answer lands, then returns the values the reader gave.
func TestFormAwaitReturnsTheAnswerOnceSettled(t *testing.T) {
	t.Parallel()
	s, pane := formServer(t)
	id := formOpen(t, s, pane)

	got := make(chan wire.Msg, 1)
	cl, conn := boxConn(t)
	go func() { got <- formCall(t, s, cl, conn, "form-await", id, `{"timeoutMs":5000}`) }()
	// Give the await a moment to park before the answer lands.
	waitFor(t, func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return len(s.formWaiters) == 1
	})

	if m := formCall(t, s, nil, nil, "form-answer", id, formGoodAnswer); !m.OK {
		t.Fatalf("form-answer: %s", m.Error)
	}
	m := <-got
	if !m.OK {
		t.Fatalf("form-await: %s", m.Error)
	}
	var rep form.AwaitReply
	if err := json.Unmarshal(m.Res, &rep); err != nil {
		t.Fatalf("form-await reply: %v", err)
	}
	if rep.Pending || rep.Answer == nil {
		t.Fatalf("form-await reply = %+v", rep)
	}
	if rep.Answer.Cancel || rep.Answer.Values["project"] != "next" || rep.Answer.Values["mode"] != "team" {
		t.Errorf("answer = %+v", rep.Answer)
	}
	if rep.Answer.At.IsZero() {
		t.Error("the answer carries no time")
	}
}

// TestFormAwaitAnswersASettledFormAtOnce proves a settled form needs no park.
func TestFormAwaitAnswersASettledFormAtOnce(t *testing.T) {
	t.Parallel()
	s, pane := formServer(t)
	id := formOpen(t, s, pane)
	if m := formCall(t, s, nil, nil, "form-answer", id, `{"cancel":true}`); !m.OK {
		t.Fatalf("form-answer: %s", m.Error)
	}
	m := formCall(t, s, nil, nil, "form-await", id, `{"timeoutMs":5000}`)
	if !m.OK {
		t.Fatalf("form-await: %s", m.Error)
	}
	var rep form.AwaitReply
	if err := json.Unmarshal(m.Res, &rep); err != nil {
		t.Fatalf("form-await reply: %v", err)
	}
	if rep.Answer == nil || rep.Pending {
		t.Fatalf("form-await reply = %+v", rep)
	}
	if !rep.Answer.Cancel || len(rep.Answer.Values) != 0 {
		t.Errorf("a cancelled answer = %+v, want cancel and no values", rep.Answer)
	}
}

// TestFormAwaitRefusesAnUnknownID proves a missing form is not_found.
func TestFormAwaitRefusesAnUnknownID(t *testing.T) {
	t.Parallel()
	s, _ := formServer(t)
	m := formCall(t, s, nil, nil, "form-await", "f9", `{}`)
	if m.OK || formCode(m.Error) != form.CodeNotFound {
		t.Fatalf("unknown id: ok=%v err=%q, want %s", m.OK, m.Error, form.CodeNotFound)
	}
}

// TestFormAwaitStopsWhenTheFormCloses proves a close releases the waiter with
// not_found, so nothing parks on a form the caller dropped.
func TestFormAwaitStopsWhenTheFormCloses(t *testing.T) {
	t.Parallel()
	s, pane := formServer(t)
	id := formOpen(t, s, pane)
	got := make(chan wire.Msg, 1)
	cl, conn := boxConn(t)
	go func() { got <- formCall(t, s, cl, conn, "form-await", id, `{"timeoutMs":5000}`) }()
	waitFor(t, func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return len(s.formWaiters) == 1
	})
	formCall(t, s, nil, nil, "form-close", id, `{}`)
	m := <-got
	if m.OK || formCode(m.Error) != form.CodeNotFound {
		t.Fatalf("await after close: ok=%v err=%q, want %s", m.OK, m.Error, form.CodeNotFound)
	}
}

// TestFormAnswerRefusesAnUnknownID proves an answer to an id the store never
// gave is not_found.
func TestFormAnswerRefusesAnUnknownID(t *testing.T) {
	t.Parallel()
	s, _ := formServer(t)
	m := formCall(t, s, nil, nil, "form-answer", "f9", formGoodAnswer)
	if m.OK || formCode(m.Error) != form.CodeNotFound {
		t.Fatalf("unknown id: ok=%v err=%q, want %s", m.OK, m.Error, form.CodeNotFound)
	}
}

// TestFormAnswerRefusesABreakingAnswer proves the field rules refuse an answer
// with their own code and store nothing: the form stays open and unanswered.
func TestFormAnswerRefusesABreakingAnswer(t *testing.T) {
	t.Parallel()
	s, pane := formServer(t)
	id := formOpen(t, s, pane)
	before, err := os.ReadFile(s.st.StatePath())
	if err != nil {
		t.Fatalf("read state: %v", err)
	}
	cases := []struct {
		name string
		body string
		code string
	}{
		{"unknown field", `{"values":{"colour":"#fff"}}`, form.CodeUnknownField},
		{"label the field does not offer", `{"values":{"project":"next","mode":"pair"}}`, form.CodeBadValue},
		{"wrong type", `{"values":{"project":7,"mode":"team"}}`, form.CodeBadType},
		{"missing required", `{"values":{"mode":"team"}}`, form.CodeBadValue},
		{"blank required", `{"values":{"project":" ","mode":"team"}}`, form.CodeBadValue},
		{"note answered", `{"values":{"project":"next","mode":"team","notes":"a note"}}`, form.CodeBadType},
		{"cancel with values", `{"cancel":true,"values":{"project":"next"}}`, form.CodeBadValue},
		{"not an object", `[]`, form.CodeInvalidPayload},
		{"unknown field of the body", `{"values":{},"colour":"red"}`, form.CodeInvalidPayload},
	}
	for _, c := range cases {
		m := formCall(t, s, nil, nil, "form-answer", id, c.body)
		if m.OK {
			t.Errorf("%s: accepted", c.name)
			continue
		}
		if got := formCode(m.Error); got != c.code {
			t.Errorf("%s: code = %q, want %q (%s)", c.name, got, c.code, m.Error)
		}
	}
	s.mu.Lock()
	open := s.st.Form[0].Answer == nil
	s.mu.Unlock()
	if !open {
		t.Fatal("a refused answer settled the form")
	}
	after, err := os.ReadFile(s.st.StatePath())
	if err != nil {
		t.Fatalf("read state: %v", err)
	}
	if !bytes.Equal(before, after) {
		t.Error("a refused answer rewrote the state file")
	}
}

// TestFormAnswerRefusesASecondAnswer proves a settled form keeps the outcome it
// has: a second answer is refused as exists and the first one stands.
func TestFormAnswerRefusesASecondAnswer(t *testing.T) {
	t.Parallel()
	s, pane := formServer(t)
	id := formOpen(t, s, pane)
	if m := formCall(t, s, nil, nil, "form-answer", id, formGoodAnswer); !m.OK {
		t.Fatalf("form-answer: %s", m.Error)
	}
	m := formCall(t, s, nil, nil, "form-answer", id, `{"values":{"project":"other","mode":"solo"}}`)
	if m.OK || formCode(m.Error) != form.CodeExists {
		t.Fatalf("second answer: ok=%v err=%q, want %s", m.OK, m.Error, form.CodeExists)
	}
	list := s.formList()
	if len(list) != 1 || list[0].Answer == nil || list[0].Answer.Values["project"] != "next" {
		t.Fatalf("store after the refusal = %+v", list)
	}
}

// TestFormAnAnsweredFormStaysListedWithItsAnswer proves the outcome reaches
// every client's snapshot at once, and that a client that attaches after the
// submit paints it instead of asking again. The close then removes it.
func TestFormAnAnsweredFormStaysListedWithItsAnswer(t *testing.T) {
	t.Parallel()
	s, pane := formServer(t)
	id := formOpen(t, s, pane)
	if m := formCall(t, s, nil, nil, "form-answer", id, formGoodAnswer); !m.OK {
		t.Fatalf("form-answer: %s", m.Error)
	}
	snap := snapshot(s)
	if len(snap.Form) != 1 || snap.Form[0].Answer == nil {
		t.Fatalf("snapshot = %+v, want the settled form with its answer", snap.Form)
	}
	if got := snap.Form[0].Answer.Values["mode"]; got != "team" {
		t.Errorf("snapshot answer mode = %v, want team", got)
	}
	if len(snap.Form[0].Fields) != 3 {
		t.Errorf("a settled form lost its fields: %+v", snap.Form[0].Fields)
	}
	if m := formCall(t, s, nil, nil, "form-close", id, `{}`); !m.OK {
		t.Fatalf("form-close: %s", m.Error)
	}
	if snap := snapshot(s); len(snap.Form) != 0 {
		t.Fatalf("snapshot carries %d forms, want none", len(snap.Form))
	}
}
