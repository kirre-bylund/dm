package cli

// The form verbs: the wire each one sends, the rows it prints, the JSON switch
// and the refusals that never reach the server. The shapes are dm ask's, so a
// script that learned one verb set can guess the other.

import (
	"encoding/json"
	"net"
	"reflect"
	"strings"
	"testing"
	"time"

	"dm/internal/form"
	"dm/internal/testutil"
	"dm/internal/wire"
)

// formOpenInput is the body a bridge pipes into dm form open.
const formOpenInput = `{"askedBy":"pi","fields":[{"name":"project","kind":"text","label":"Project"},{"name":"mode","kind":"choice","label":"Mode","options":["solo","team"]}]}`

// formGoodInput is the body a bridge pipes into dm form answer.
const formGoodInput = `{"values":{"project":"dm"}}`

// formReply answers one form action with body, after recording the request.
func formReply(rec *recorder, body string) fakeHandler {
	return func(_ net.Conn, req wire.Msg) (wire.Msg, bool) {
		rec.mu.Lock()
		rec.got = append(rec.got, req)
		rec.mu.Unlock()
		return wire.Msg{OK: true, Res: json.RawMessage(body)}, true
	}
}

// decodeJSON reads a body into a generic value, so a table can compare the wire
// body without depending on key order.
func decodeJSON(t *testing.T, body string) any {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(body), &v); err != nil {
		t.Fatalf("decode %q: %v", body, err)
	}
	return v
}

// TestFormVerbsDispatch is the dispatch table: every verb reaches its own
// action, names the id or the pane in target, and carries the body the form
// package defines.
func TestFormVerbsDispatch(t *testing.T) {
	cases := []struct {
		name   string
		args   []string
		stdin  string
		action string
		target string
		res    string
		reply  string
	}{
		{
			name:   "list",
			args:   []string{"form", "list"},
			action: "form-list",
			reply:  `{"forms":[]}`,
		},
		{
			name:   "open",
			args:   []string{"form", "open", "--pane", "w1p1", "--spec", "-"},
			stdin:  formOpenInput,
			action: "form-open",
			target: "w1p1",
			res:    `{"askedBy":"pi","fields":[{"name":"project","kind":"text","label":"Project"},{"name":"mode","kind":"choice","label":"Mode","options":["solo","team"]}]}`,
			reply:  `{"id":"f1"}`,
		},
		{
			name:   "await",
			args:   []string{"form", "await", "f1", "--timeout", "25s"},
			action: "form-await",
			target: "f1",
			res:    `{"timeoutMs":25000}`,
			reply:  `{"pending":true}`,
		},
		{
			name:   "answer",
			args:   []string{"form", "answer", "f1"},
			stdin:  formGoodInput,
			action: "form-answer",
			target: "f1",
			res:    `{"values":{"project":"dm"}}`,
			reply:  `{"values":{"project":"dm"}}`,
		},
		{
			name:   "close",
			args:   []string{"form", "close", "f1"},
			action: "form-close",
			target: "f1",
			reply:  `{"closed":true}`,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := &recorder{}
			startFakeServer(t, "main", formReply(rec, c.reply))
			testutil.CaptureStdout(t, func() {
				withStdin(t, c.stdin, func() {
					if err := Run(c.args); err != nil {
						t.Fatalf("dm %s: %v", strings.Join(c.args, " "), err)
					}
				})
			})
			sent := rec.last()
			if sent.Action != c.action {
				t.Errorf("action = %q, want %q", sent.Action, c.action)
			}
			if sent.Target != c.target {
				t.Errorf("target = %q, want %q", sent.Target, c.target)
			}
			got := "null"
			if len(sent.Res) > 0 {
				got = string(sent.Res)
			}
			want := "null"
			if c.res != "" {
				want = c.res
			}
			if a, b := decodeJSON(t, got), decodeJSON(t, want); !reflect.DeepEqual(a, b) {
				t.Errorf("res = %s, want %s", got, want)
			}
		})
	}
}

// TestFormOpenSendsTheFlagsAndTheBody proves open puts the pane in target, the
// piped spec in res and prints the id.
func TestFormOpenSendsTheFlagsAndTheBody(t *testing.T) {
	rec := &recorder{}
	startFakeServer(t, "main", formReply(rec, `{"id":"f1"}`))
	out := testutil.CaptureStdout(t, func() {
		withStdin(t, formOpenInput, func() {
			if err := Run([]string{"form", "open", "--pane", "w1p1", "--spec", "-"}); err != nil {
				t.Fatalf("dm form open: %v", err)
			}
		})
	})
	if out != "f1\n" {
		t.Fatalf("dm form open printed %q, want the id", out)
	}
	sent := rec.last()
	if sent.Action != "form-open" || sent.Target != "w1p1" {
		t.Fatalf("sent %+v", sent)
	}
	var req form.OpenReq
	if err := json.Unmarshal(sent.Res, &req); err != nil {
		t.Fatalf("res: %v", err)
	}
	if req.AskedBy != "pi" {
		t.Errorf("askedBy = %q", req.AskedBy)
	}
	if len(req.Fields) != 2 || req.Fields[1].Options[0] != "solo" {
		t.Errorf("fields = %+v", req.Fields)
	}
}

// TestFormOpenPrintsTheReplyOnJSON proves --json passes the open reply through
// untouched, so a script reads the id from the document.
func TestFormOpenPrintsTheReplyOnJSON(t *testing.T) {
	startFakeServer(t, "main", okHandler(`{"id":"f2"}`))
	out := testutil.CaptureStdout(t, func() {
		withStdin(t, formOpenInput, func() {
			if err := Run([]string{"form", "open", "--pane", "w1p1", "--json"}); err != nil {
				t.Fatalf("dm form open --json: %v", err)
			}
		})
	})
	if out != "{\"id\":\"f2\"}\n" {
		t.Fatalf("dm form open --json printed %q", out)
	}
}

// TestFormOpenRefusesBadInput proves the verb refuses a missing pane, a spec
// source it does not read and a body that breaks the form's own rules, with a
// non-zero exit and never a dial.
func TestFormOpenRefusesBadInput(t *testing.T) {
	cases := []struct {
		name string
		args []string
		body string
		want string
	}{
		{"no pane", []string{"form", "open"}, formOpenInput, "--pane"},
		{"bad spec", []string{"form", "open", "--pane", "w1p1", "--spec", "spec.json"}, formOpenInput, "--spec"},
		{"no asked by", []string{"form", "open", "--pane", "w1p1"}, `{"fields":[{"name":"project","kind":"text"}]}`, "no_asked_by"},
		{"no fields", []string{"form", "open", "--pane", "w1p1"}, `{"askedBy":"pi","fields":[]}`, "no fields"},
		{"not json", []string{"form", "open", "--pane", "w1p1"}, `fields`, "not an object"},
		{"empty", []string{"form", "open", "--pane", "w1p1"}, "  \n", "no body on stdin"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			withStdin(t, c.body, func() {
				err := Run(c.args)
				if err == nil || !strings.Contains(err.Error(), c.want) {
					t.Fatalf("err = %v, want %q", err, c.want)
				}
			})
		})
	}
}

// TestFormListPrintsRows proves one row per form, with the outcome as a word,
// the asker and the title, and that --json passes the reply through untouched.
func TestFormListPrintsRows(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	rep := form.ListReply{Forms: []form.Request{
		{ID: "f1", Pane: "w1p1", Title: "Project colour", AskedBy: "pi", At: at,
			Fields: []form.Field{{Name: "project", Kind: form.KindText, Label: "Project"}}},
		{ID: "f2", Pane: "w1p2", AskedBy: "pi", At: at,
			Fields: []form.Field{{Name: "mode", Kind: form.KindChoice, Label: "Mode", Options: []form.Option{"solo", "team"}}}},
		{ID: "f3", Pane: "w1p2", Title: "Ship it", AskedBy: "lane", At: at,
			Fields: []form.Field{{Name: "ok", Kind: form.KindToggle}},
			Answer: &form.Answer{At: at, Cancel: true}},
	}}
	raw, _ := json.Marshal(rep)
	startFakeServer(t, "main", okHandler(string(raw)))
	out := testutil.CaptureStdout(t, func() {
		if err := Run([]string{"form", "list"}); err != nil {
			t.Fatalf("dm form list: %v", err)
		}
	})
	for _, want := range []string{"f1", "w1p1", "open", "pi", "Project colour",
		"f2", "Mode", "f3", "cancelled", "lane", "Ship it"} {
		if !strings.Contains(out, want) {
			t.Errorf("dm form list printed %q, want %q", out, want)
		}
	}
	if strings.Contains(out, "{") {
		t.Errorf("dm form list printed JSON without --json: %q", out)
	}

	out = testutil.CaptureStdout(t, func() {
		if err := Run([]string{"form", "list", "--json"}); err != nil {
			t.Fatalf("dm form list --json: %v", err)
		}
	})
	if !strings.Contains(out, `"askedBy":"pi"`) {
		t.Fatalf("dm form list --json printed %q", out)
	}
}

// TestFormAwaitPrintsPending proves a pending reply prints one word and exits
// zero, and that the request carries the id and the timeout.
func TestFormAwaitPrintsPending(t *testing.T) {
	rec := &recorder{}
	startFakeServer(t, "main", formReply(rec, `{"pending":true}`))
	out := testutil.CaptureStdout(t, func() {
		if err := Run([]string{"form", "await", "f1", "--timeout", "2s"}); err != nil {
			t.Fatalf("dm form await: %v", err)
		}
	})
	if out != "pending\n" {
		t.Fatalf("dm form await printed %q", out)
	}
	sent := rec.last()
	if sent.Action != "form-await" || sent.Target != "f1" {
		t.Fatalf("sent %+v", sent)
	}
	var req form.AwaitReq
	if err := json.Unmarshal(sent.Res, &req); err != nil {
		t.Fatalf("res: %v", err)
	}
	if req.TimeoutMs != 2000 {
		t.Errorf("timeoutMs = %d, want 2000", req.TimeoutMs)
	}
}

// TestFormAwaitPrintsTheValues proves a settled await prints one row per value,
// in field-name order, with a picked list comma-separated and a toggle as a
// word.
func TestFormAwaitPrintsTheValues(t *testing.T) {
	answer := form.Answer{
		At: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
		Values: form.Values{
			"project": "dm",
			"mode":    []string{"solo", "team"},
			"visible": true,
		},
	}
	raw, _ := json.Marshal(form.AwaitReply{Answer: &answer})
	startFakeServer(t, "main", okHandler(string(raw)))
	out := testutil.CaptureStdout(t, func() {
		if err := Run([]string{"form", "await", "f1"}); err != nil {
			t.Fatalf("dm form await: %v", err)
		}
	})
	if out != "mode solo,team\nproject dm\nvisible true\n" {
		t.Fatalf("dm form await printed %q", out)
	}
}

// TestFormAwaitPrintsTheReplyOnJSON proves --json passes the await reply
// through unchanged, so a script reads pending and the values from one body.
func TestFormAwaitPrintsTheReplyOnJSON(t *testing.T) {
	startFakeServer(t, "main", okHandler(`{"answer":{"cancel":false,"values":{"project":"dm"}}}`))
	out := testutil.CaptureStdout(t, func() {
		if err := Run([]string{"form", "await", "f1", "--json"}); err != nil {
			t.Fatalf("dm form await --json: %v", err)
		}
	})
	if out != "{\"answer\":{\"cancel\":false,\"values\":{\"project\":\"dm\"}}}\n" {
		t.Fatalf("dm form await --json printed %q", out)
	}
}

// TestFormAwaitPrintsCancelled proves a cancelled answer prints one word.
func TestFormAwaitPrintsCancelled(t *testing.T) {
	raw, _ := json.Marshal(form.AwaitReply{Answer: &form.Answer{Cancel: true}})
	startFakeServer(t, "main", okHandler(string(raw)))
	out := testutil.CaptureStdout(t, func() {
		if err := Run([]string{"form", "await", "f1"}); err != nil {
			t.Fatalf("dm form await: %v", err)
		}
	})
	if out != "cancelled\n" {
		t.Fatalf("dm form await printed %q", out)
	}
}

// TestFormAwaitRefusalAndBadID proves a server refusal surfaces with its code,
// a bad id is refused before the dial, and a missing id is named.
func TestFormAwaitRefusalAndBadID(t *testing.T) {
	if err := Run([]string{"form", "await", "f 1"}); err == nil || !strings.Contains(err.Error(), "id") {
		t.Fatalf("bad id = %v", err)
	}
	if err := Run([]string{"form", "await"}); err == nil || !strings.Contains(err.Error(), "needs an id") {
		t.Fatalf("missing id = %v", err)
	}
	if err := Run([]string{"form", "await", "f1", "extra"}); err == nil || !strings.Contains(err.Error(), "unexpected argument") {
		t.Fatalf("extra argument = %v", err)
	}
	startFakeServer(t, "main", refuseHandler("form: not_found: no form \"f9\""))
	if err := Run([]string{"form", "await", "f9"}); err == nil || !strings.Contains(err.Error(), "not_found") {
		t.Fatalf("refusal = %v", err)
	}
}

// TestFormAnswerSendsTheBody proves answer sends the piped answer under the id
// in target, and prints the stored answer.
func TestFormAnswerSendsTheBody(t *testing.T) {
	rec := &recorder{}
	stored, _ := json.Marshal(form.Answer{
		At:     time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
		Values: form.Values{"project": "dm"},
	})
	startFakeServer(t, "main", formReply(rec, string(stored)))
	out := testutil.CaptureStdout(t, func() {
		withStdin(t, formGoodInput, func() {
			if err := Run([]string{"form", "answer", "f1"}); err != nil {
				t.Fatalf("dm form answer: %v", err)
			}
		})
	})
	if out != "project dm\n" {
		t.Fatalf("dm form answer printed %q", out)
	}
	sent := rec.last()
	if sent.Action != "form-answer" || sent.Target != "f1" {
		t.Fatalf("sent %+v", sent)
	}
	var req form.AnswerReq
	if err := json.Unmarshal(sent.Res, &req); err != nil {
		t.Fatalf("res: %v", err)
	}
	if req.Values["project"] != "dm" {
		t.Errorf("answer = %+v", req)
	}
}

// TestFormAnswerRefusesBadInput proves an empty body, a malformed body and an
// unknown field all exit non-zero before the request goes out.
func TestFormAnswerRefusesBadInput(t *testing.T) {
	cases := map[string]struct {
		body string
		want string
	}{
		"empty":    {"", "no body on stdin"},
		"array":    {`[]`, "not an object"},
		"unknown":  {`{"values":{},"selection":1}`, "unknown field"},
		"trailing": {`{} {}`, "trailing data"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			withStdin(t, c.body, func() {
				err := Run([]string{"form", "answer", "f1"})
				if err == nil || !strings.Contains(err.Error(), c.want) {
					t.Fatalf("err = %v, want %q", err, c.want)
				}
			})
		})
	}
}

// TestFormAnswerSurfacesTheServerCode proves a refusal from the store reaches
// the reader with its code and a non-zero exit, so a bridge can branch on it.
func TestFormAnswerSurfacesTheServerCode(t *testing.T) {
	startFakeServer(t, "main", refuseHandler("form: exists: form \"f1\" is already answered"))
	withStdin(t, formGoodInput, func() {
		err := Run([]string{"form", "answer", "f1"})
		if err == nil || !strings.Contains(err.Error(), "exists") {
			t.Fatalf("err = %v, want the exists code", err)
		}
	})
}

// TestFormClosePrintsTheReplyOnJSON proves close is idempotent: a reply that
// removed nothing is still a success, and --json prints it.
func TestFormClosePrintsTheReplyOnJSON(t *testing.T) {
	startFakeServer(t, "main", okHandler(`{"closed":false}`))
	out := testutil.CaptureStdout(t, func() {
		if err := Run([]string{"form", "close", "f9", "--json"}); err != nil {
			t.Fatalf("dm form close: %v", err)
		}
	})
	if !strings.Contains(out, `"closed":false`) {
		t.Fatalf("dm form close --json printed %q", out)
	}
	out = testutil.CaptureStdout(t, func() {
		if err := Run([]string{"form", "close", "f9"}); err != nil {
			t.Fatalf("dm form close: %v", err)
		}
	})
	if out != "" {
		t.Fatalf("dm form close printed %q without --json", out)
	}
}

// TestFormUnknownVerbAndBareForm proves the group names every verb and refuses
// one it does not carry.
func TestFormUnknownVerbAndBareForm(t *testing.T) {
	out := testutil.CaptureStdout(t, func() {
		if err := Run([]string{"form"}); err != nil {
			t.Fatalf("dm form: %v", err)
		}
	})
	for _, want := range []string{"dm form list", "dm form open", "dm form await", "dm form answer", "dm form close"} {
		if !strings.Contains(out, want) {
			t.Errorf("dm form does not name %q", want)
		}
	}
	if err := Run([]string{"form", "poll"}); err == nil || !strings.Contains(err.Error(), "unknown verb") {
		t.Fatalf("unknown verb = %v", err)
	}
}
