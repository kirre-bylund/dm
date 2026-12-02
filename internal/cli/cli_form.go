package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"dm/internal/cells"
	"dm/internal/clidoc"
	"dm/internal/form"
	"dm/internal/transport"
	"dm/internal/wire"
)

// runForm dispatches the form verbs. Each one is a thin wrapper on one form
// action, the way its ask sibling is: the shapes come from form.go, so the CLI
// carries no wire of its own.
func runForm(c *cmdFlags) error {
	if len(c.args) == 0 {
		fmt.Print(clidoc.FormSubcommands())
		return nil
	}
	switch c.args[0] {
	case "list":
		return formListVerb(c)
	case "open":
		return formOpenVerb(c)
	case "await":
		return formAwaitVerb(c)
	case "answer":
		return formAnswerVerb(c)
	case "close":
		return formCloseVerb(c)
	}
	return fmt.Errorf("form: unknown verb %q: want list, open, await, answer or close", c.args[0])
}

// formID reads the id a verb takes as its one positional and checks its shape,
// so a bad id fails here with a non-zero exit before the request goes out.
func formID(c *cmdFlags, verb string) (string, error) {
	if len(c.args) < 2 {
		return "", fmt.Errorf("form %s needs an id", verb)
	}
	if len(c.args) > 2 {
		return "", fmt.Errorf("form %s: unexpected argument %q", verb, c.args[2])
	}
	id := c.args[1]
	if err := form.CheckID(id); err != nil {
		return "", err
	}
	return id, nil
}

// formBody reads the body a verb decodes from stdin. A body that is missing or
// blank is refused here, so a verb never sends an empty request by accident.
func formBody(verb string) ([]byte, error) {
	b, err := io.ReadAll(os.Stdin)
	if err != nil {
		return nil, fmt.Errorf("form %s: read body: %w", verb, err)
	}
	if strings.TrimSpace(string(b)) == "" {
		return nil, fmt.Errorf("form %s: no body on stdin", verb)
	}
	return b, nil
}

// formListVerb prints every listed form, oldest first, or the reply unchanged
// on --json. One row is ID PANE STATE ASKEDBY TITLE.
func formListVerb(c *cmdFlags) error {
	if len(c.args) > 1 {
		return fmt.Errorf("form list: unexpected argument %q", c.args[1])
	}
	m, err := transport.RPC(c.session, wire.Msg{Action: "form-list"})
	if err != nil {
		return err
	}
	if !m.OK {
		return fmt.Errorf("%s", m.Error)
	}
	if c.jsonOut {
		fmt.Println(string(m.Res))
		return nil
	}
	var rep form.ListReply
	if err := json.Unmarshal(m.Res, &rep); err != nil {
		return err
	}
	formPrint(rep.Forms)
	return nil
}

// formOpenVerb opens a form on a pane. The pane is a flag and the spec comes
// from stdin, because a field set is too big for argv. --spec names the source
// and takes one value, "-", which is stdin.
func formOpenVerb(c *cmdFlags) error {
	if len(c.args) > 1 {
		return fmt.Errorf("form open: unexpected argument %q", c.args[1])
	}
	if c.pane == "" {
		return fmt.Errorf("form open needs --pane")
	}
	if c.spec != "-" {
		return fmt.Errorf("form open: --spec takes - for stdin, not %q", c.spec)
	}
	body, err := formBody("open")
	if err != nil {
		return err
	}
	req, err := form.ParseOpen(body)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(req)
	if err != nil {
		return err
	}
	m, err := transport.RPC(c.session, wire.Msg{Action: "form-open", Target: c.pane, Res: raw})
	if err != nil {
		return err
	}
	if !m.OK {
		return fmt.Errorf("%s", m.Error)
	}
	if c.jsonOut {
		fmt.Println(string(m.Res))
		return nil
	}
	var rep form.OpenReply
	if err := json.Unmarshal(m.Res, &rep); err != nil {
		return err
	}
	fmt.Println(rep.ID)
	return nil
}

// formAwaitVerb parks until the form is answered or the wait passes, then
// prints the answer, or pending when nobody answered. The daemon bounds the
// wait, so the client deadline is the bound plus a minute.
func formAwaitVerb(c *cmdFlags) error {
	id, err := formID(c, "await")
	if err != nil {
		return err
	}
	req := &form.AwaitReq{TimeoutMs: int(c.timeout / time.Millisecond)}
	raw, err := json.Marshal(req)
	if err != nil {
		return err
	}
	m, err := rpcWithin(c.session, wire.Msg{Action: "form-await", Target: id, Res: raw}, req.Wait()+time.Minute)
	if err != nil {
		return err
	}
	if !m.OK {
		return fmt.Errorf("%s", m.Error)
	}
	if c.jsonOut {
		fmt.Println(string(m.Res))
		return nil
	}
	var rep form.AwaitReply
	if err := json.Unmarshal(m.Res, &rep); err != nil {
		return err
	}
	if rep.Pending {
		fmt.Println("pending")
		return nil
	}
	if rep.Answer == nil {
		return fmt.Errorf("form await: reply carried neither pending nor an answer")
	}
	formPrintAnswer(rep.Answer)
	return nil
}

// formAnswerVerb answers one form. The field rules are the daemon's, so a bad
// answer comes back with its code and a non-zero exit.
func formAnswerVerb(c *cmdFlags) error {
	id, err := formID(c, "answer")
	if err != nil {
		return err
	}
	body, err := formBody("answer")
	if err != nil {
		return err
	}
	req, err := form.ParseAnswer(body)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(req)
	if err != nil {
		return err
	}
	m, err := transport.RPC(c.session, wire.Msg{Action: "form-answer", Target: id, Res: raw})
	if err != nil {
		return err
	}
	if !m.OK {
		return fmt.Errorf("%s", m.Error)
	}
	if c.jsonOut {
		fmt.Println(string(m.Res))
		return nil
	}
	var answer form.Answer
	if err := json.Unmarshal(m.Res, &answer); err != nil {
		return err
	}
	formPrintAnswer(&answer)
	return nil
}

// formCloseVerb drops one form. It is idempotent, so closing an id that names
// nothing still exits zero.
func formCloseVerb(c *cmdFlags) error {
	id, err := formID(c, "close")
	if err != nil {
		return err
	}
	m, err := transport.RPC(c.session, wire.Msg{Action: "form-close", Target: id})
	if err != nil {
		return err
	}
	if !m.OK {
		return fmt.Errorf("%s", m.Error)
	}
	if c.jsonOut {
		fmt.Println(string(m.Res))
	}
	return nil
}

// formPrint writes one row per listed form as ID PANE STATE ASKEDBY TITLE.
// STATE is open, cancelled or answered; an answered form stays listed until it
// is closed, so a reader can see the outcome. A form with no title shows its
// first field instead, the way an ask row shows its first question.
func formPrint(forms []form.Request) {
	if len(forms) == 0 {
		return
	}
	states := make([]string, len(forms))
	titles := make([]string, len(forms))
	idW, paneW, stateW, askedW := 0, 0, 0, 0
	for i, f := range forms {
		states[i] = formState(f)
		titles[i] = formTitle(f)
		idW = max(idW, cells.Cells(f.ID))
		paneW = max(paneW, cells.Cells(f.Pane))
		stateW = max(stateW, cells.Cells(states[i]))
		askedW = max(askedW, cells.Cells(f.AskedBy))
	}
	for i, f := range forms {
		line := fmt.Sprintf("%s %s %s %s", cells.Pad(f.ID, idW),
			cells.Pad(f.Pane, paneW), cells.Pad(states[i], stateW), cells.Pad(f.AskedBy, askedW))
		if titles[i] != "" {
			line += " " + titles[i]
		}
		fmt.Println(strings.TrimRight(line, " "))
	}
}

// formState is one form's outcome as a reader names it.
func formState(f form.Request) string {
	if f.Answer == nil {
		return "open"
	}
	if f.Answer.Cancel {
		return "cancelled"
	}
	return "answered"
}

// formTitle is the word a list row carries after the asker: the title the
// border shows, else the first field's label, else its name.
func formTitle(f form.Request) string {
	if f.Title != "" {
		return f.Title
	}
	if len(f.Fields) == 0 {
		return ""
	}
	if f.Fields[0].Label != "" {
		return f.Fields[0].Label
	}
	return f.Fields[0].Name
}

// formPrintAnswer writes one answer as a row per value, keyed by field name and
// sorted by it, because the reply carries no field order to follow. A cancelled
// answer prints one word, the way an ask's does.
func formPrintAnswer(a *form.Answer) {
	if a.Cancel {
		fmt.Println("cancelled")
		return
	}
	names := make([]string, 0, len(a.Values))
	for name := range a.Values {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		fmt.Printf("%s %s\n", name, formValue(a.Values[name]))
	}
}

// formValue is one answer value as a row prints it: a list of labels with a
// comma between them, and everything else as its own word.
func formValue(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case bool:
		return strconv.FormatBool(t)
	case []string:
		return strings.Join(t, ",")
	case []any:
		parts := make([]string, len(t))
		for i, e := range t {
			parts[i] = formValue(e)
		}
		return strings.Join(parts, ",")
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	}
	return fmt.Sprint(v)
}
