package server

// The viewer allowlist: ask-answer and form-answer are inputs, so a viewer runs
// them only with input rights, and msg-sub is a read, so a viewer runs it
// without them. Every frame here rides a real serve loop, so the gate under
// test is the one a client meets. The fixture is local to this file: one pane
// in the tree, a temp state dir and a unix conn per client.

import (
	"encoding/json"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"dm/internal/ask"
	"dm/internal/box"
	"dm/internal/form"
	"dm/internal/session"
	"dm/internal/testutil"
	"dm/internal/wire"
)

// allowAskAnswer answers the one question openAsk stores: option 1.
const allowAskAnswer = `{"items":[{"questionIndex":0,"optionIndexes":[1]}],"globalNote":"ship it"}`

// allowFormAnswer answers the one field openForm stores.
const allowFormAnswer = `{"values":{"project":"next"}}`

// allowClient is one connection on the fixture's serve loop.
type allowClient struct {
	conn   net.Conn
	frames chan wire.Msg
	served chan struct{}
}

// allowFixture is one server over a temp state dir with one pane in its tree,
// and the real serve loop for every client a test attaches.
type allowFixture struct {
	s       *server
	pane    string
	clients []*allowClient
}

func newAllowFixture(t *testing.T, name string) *allowFixture {
	t.Helper()
	st := session.NewStateAt(t.TempDir(), name)
	f := &allowFixture{s: railServer(st), pane: testutil.RootPane(st)}
	// The watch registry is built with the server, never loaded from state.
	f.s.watches = map[boxWatchKey]box.Watch{}
	t.Cleanup(func() {
		for _, c := range f.clients {
			select {
			case <-c.served:
			case <-time.After(3 * time.Second):
				t.Errorf("a client serve loop never finished its detach")
			}
		}
	})
	return f
}

// unixPair returns both ends of a unix socket connection. A stream that runs
// inside the read loop is released by a hangup its own conn sees, and connGone
// reads only a unix conn, so a plain pipe would park that loop for good.
func unixPair(t *testing.T) (net.Conn, net.Conn) {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "client.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	type accepted struct {
		c   net.Conn
		err error
	}
	got := make(chan accepted, 1)
	go func() {
		c, err := ln.Accept()
		got <- accepted{c, err}
	}()
	peer, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	a := <-got
	if a.err != nil {
		t.Fatalf("accept: %v", a.err)
	}
	return a.c, peer
}

// attach runs the real serve loop for one conn and sends it the attach frame.
// The empty role is the sizing client, which always has input.
func (f *allowFixture) attach(t *testing.T, role string, input bool) *allowClient {
	t.Helper()
	return f.attachRights(t, role, input, false)
}

// attachRights attaches a client with the viewer role and its two independent
// rights. The empty role is the sizing client, which always has input.
func (f *allowFixture) attachRights(t *testing.T, role string, input, control bool) *allowClient {
	t.Helper()
	srv, cli := unixPair(t)
	// The server side stays a bare unix conn and the caller waits for serve to
	// return: connGone reads only a bare unix conn, so a wrapper would park any
	// stream that runs inside the read loop. The wait covers the detach
	// bookkeeping and the state save that goes with it.
	served := make(chan struct{})
	go func() {
		f.s.serve(srv)
		close(served)
	}()
	t.Cleanup(func() {
		_ = cli.Close()
		_ = srv.Close()
	})
	c := &allowClient{conn: cli, frames: make(chan wire.Msg, 256), served: served}
	f.clients = append(f.clients, c)
	go func() {
		for {
			m, err := wire.ReadMsg(cli)
			if err != nil {
				close(c.frames)
				return
			}
			c.frames <- m
		}
	}()
	c.send(t, wire.Msg{Type: "attach", Cols: 100, Rows: 30, Role: role, Input: input, Control: control})
	return c
}

func (c *allowClient) send(t *testing.T, m wire.Msg) {
	t.Helper()
	if err := wire.WriteMsg(c.conn, m); err != nil {
		t.Fatalf("send %+v: %v", m, err)
	}
}

// waitSnapshot reads frames until the attach picture arrives, so the role the
// attach frame set is in place before the test sends its own frame.
func (c *allowClient) waitSnapshot(t *testing.T) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case m, ok := <-c.frames:
			if !ok {
				t.Fatal("the client conn closed before the attach snapshot")
			}
			if m.Type == "snapshot" && m.Snap != nil {
				return
			}
		case <-deadline:
			t.Fatal("no attach snapshot arrived")
		}
	}
}

// waitResp reads frames until the reply to action arrives and returns it.
func (c *allowClient) waitResp(t *testing.T, action string) wire.Msg {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case m, ok := <-c.frames:
			if !ok {
				t.Fatalf("the client conn closed before the %s reply", action)
			}
			if m.Type == "resp" && m.Action == action {
				return m
			}
		case <-deadline:
			t.Fatalf("no %s reply arrived", action)
		}
	}
}

// waitSubFrame reads frames until the stream delivers an entry. A refusal
// fails the test with the line the server sent.
func (c *allowClient) waitSubFrame(t *testing.T) box.SubFrame {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case m, ok := <-c.frames:
			if !ok {
				t.Fatal("the client conn closed before the stream delivered an entry")
			}
			if m.Type == "resp" && !m.OK {
				t.Fatalf("the subscriber was refused: %s", m.Error)
			}
			if m.Type != "msg" {
				continue
			}
			var f box.SubFrame
			if err := json.Unmarshal(m.Res, &f); err != nil {
				t.Fatalf("sub frame %s: %v", m.Res, err)
			}
			return f
		case <-deadline:
			t.Fatal("no stream entry arrived")
		}
	}
}

// openAsk stores one two-option ask on the pane and returns its id. The open is
// setup, not the gate under test: no viewer sends it here.
func (f *allowFixture) openAsk(t *testing.T, toolCall string) string {
	t.Helper()
	id, err := f.s.askOpen(f.pane, &ask.OpenReq{
		ToolCallID: toolCall,
		Questions: []ask.Question{{
			Question: "Ship it?", Header: "ship",
			Options: []ask.Option{{Label: "yes"}, {Label: "no"}},
		}},
	})
	if err != nil {
		t.Fatalf("ask-open: %v", err)
	}
	return id
}

// openForm stores one required-text form on the pane and returns its id.
func (f *allowFixture) openForm(t *testing.T) string {
	t.Helper()
	id, err := f.s.formStore(f.pane, &form.OpenReq{
		Title: "Project", AskedBy: "pi",
		Fields: []form.Field{{Name: "project", Kind: form.KindText, Label: "Project", Required: true}},
	})
	if err != nil {
		t.Fatalf("form-open: %v", err)
	}
	return id
}

// askAnswered is the stored answer of an ask, or nil while it is open.
func (f *allowFixture) askAnswered(t *testing.T, id string) *ask.Answer {
	t.Helper()
	f.s.mu.Lock()
	defer f.s.mu.Unlock()
	i := f.s.st.AskIndex(id)
	if i < 0 {
		t.Fatalf("no ask %q in the store", id)
	}
	return f.s.st.Ask[i].Answer
}

// formAnswered is the stored answer of a form, or nil while it is open.
func (f *allowFixture) formAnswered(t *testing.T, id string) *form.Answer {
	t.Helper()
	f.s.mu.Lock()
	defer f.s.mu.Unlock()
	i := f.s.st.FormIndex(id)
	if i < 0 {
		t.Fatalf("no form %q in the store", id)
	}
	return f.s.st.Form[i].Answer
}

// waitParked blocks until the pane holds a parked subscription on key, so the
// post that follows reaches a stream that is already running.
func (f *allowFixture) waitParked(t *testing.T, pane, key string) {
	t.Helper()
	k := boxWatchKeyOf(pane, key, "")
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		f.s.mu.Lock()
		w, ok := f.s.watches[k]
		f.s.mu.Unlock()
		if ok && w.Parked {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("no parked subscription on %q from pane %s", key, pane)
}

// TestViewerAskAnswer: a viewer with input rights answers an open ask and the
// store records it. A read-only viewer is refused in one line naming the role,
// and the ask it named stays open.
func TestViewerAskAnswer(t *testing.T) {
	f := newAllowFixture(t, "viewerask")
	refused := f.openAsk(t, "toolu_1")
	accepted := f.openAsk(t, "toolu_2")

	ro := f.attach(t, wire.RoleViewer, false)
	ro.waitSnapshot(t)
	ro.send(t, wire.Msg{Type: "req", Action: "ask-answer", Target: refused, Res: json.RawMessage(allowAskAnswer)})
	rep := ro.waitResp(t, "ask-answer")
	if rep.Error != refuseViewerInput {
		t.Fatalf("read-only refusal = %q, want %q", rep.Error, refuseViewerInput)
	}
	if !strings.Contains(rep.Error, wire.RoleViewer) {
		t.Fatalf("the refusal %q does not name the role", rep.Error)
	}
	if a := f.askAnswered(t, refused); a != nil {
		t.Fatalf("a read-only viewer's answer landed: %+v", a)
	}
	refusalLine := rep.Error

	rw := f.attach(t, wire.RoleViewer, true)
	rw.waitSnapshot(t)
	rw.send(t, wire.Msg{Type: "req", Action: "ask-answer", Target: accepted, Res: json.RawMessage(allowAskAnswer)})
	rep = rw.waitResp(t, "ask-answer")
	if !rep.OK {
		t.Fatalf("ask-answer with input rights: %s", rep.Error)
	}
	var ans ask.Answer
	if err := json.Unmarshal(rep.Res, &ans); err != nil {
		t.Fatalf("ask-answer reply %s: %v", rep.Res, err)
	}
	stored := f.askAnswered(t, accepted)
	if stored == nil {
		t.Fatal("the input viewer's answer did not land in the store")
	}
	if len(stored.Items) != 1 || len(stored.Items[0].OptionIndexes) != 1 || stored.Items[0].OptionIndexes[0] != 1 {
		t.Fatalf("stored answer items = %+v, want option 1 of question 0", stored.Items)
	}
	if a := f.askAnswered(t, refused); a != nil {
		t.Fatalf("the refused ask changed: %+v", a)
	}
	t.Logf("read-only refusal: %s", refusalLine)
	t.Logf("input viewer answered %s with option %v", accepted, stored.Items[0].OptionIndexes)
}

// TestViewerFormAnswer: the same pair for a form. A viewer with input rights
// answers the form and the store records the values. A read-only viewer is
// refused in one line naming the role, and the form stays open.
func TestViewerFormAnswer(t *testing.T) {
	f := newAllowFixture(t, "viewerform")
	refused := f.openForm(t)
	accepted := f.openForm(t)

	ro := f.attach(t, wire.RoleViewer, false)
	ro.waitSnapshot(t)
	ro.send(t, wire.Msg{Type: "req", Action: "form-answer", Target: refused, Res: json.RawMessage(allowFormAnswer)})
	rep := ro.waitResp(t, "form-answer")
	if rep.Error != refuseViewerInput {
		t.Fatalf("read-only refusal = %q, want %q", rep.Error, refuseViewerInput)
	}
	if !strings.Contains(rep.Error, wire.RoleViewer) {
		t.Fatalf("the refusal %q does not name the role", rep.Error)
	}
	if a := f.formAnswered(t, refused); a != nil {
		t.Fatalf("a read-only viewer's answer landed: %+v", a)
	}
	refusalLine := rep.Error

	rw := f.attach(t, wire.RoleViewer, true)
	rw.waitSnapshot(t)
	rw.send(t, wire.Msg{Type: "req", Action: "form-answer", Target: accepted, Res: json.RawMessage(allowFormAnswer)})
	rep = rw.waitResp(t, "form-answer")
	if !rep.OK {
		t.Fatalf("form-answer with input rights: %s", rep.Error)
	}
	var ans form.Answer
	if err := json.Unmarshal(rep.Res, &ans); err != nil {
		t.Fatalf("form-answer reply %s: %v", rep.Res, err)
	}
	stored := f.formAnswered(t, accepted)
	if stored == nil {
		t.Fatal("the input viewer's answer did not land in the store")
	}
	if got, _ := stored.Values["project"].(string); got != "next" {
		t.Fatalf("stored project = %v, want next", stored.Values["project"])
	}
	if a := f.formAnswered(t, refused); a != nil {
		t.Fatalf("the refused form changed: %+v", a)
	}
	t.Logf("read-only refusal: %s", refusalLine)
	t.Logf("input viewer answered %s with project %v", accepted, stored.Values["project"])
}

// TestViewerSubscribesToBox: a viewer subscribes to the box and receives an
// entry posted after it subscribed. A read-only viewer may subscribe too,
// because the subscription is a read: that is the case that fails if msg-sub
// ever leaves the read list.
func TestViewerSubscribesToBox(t *testing.T) {
	const key = "lane/w2"
	for _, c := range []struct {
		name  string
		input bool
	}{
		{"read only", false},
		{"input rights", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newAllowFixture(t, "viewersub")
			viewer := f.attach(t, wire.RoleViewer, c.input)
			viewer.waitSnapshot(t)

			res := `{"from":"` + f.pane + `","key":"` + key + `"}`
			viewer.send(t, wire.Msg{Type: "req", Action: "msg-sub", Res: json.RawMessage(res)})
			f.waitParked(t, f.pane, key)

			posted, err := f.s.boxPost(&box.PostReq{Key: key, State: box.StateDone, Msg: "posted after"})
			if err != nil {
				t.Fatalf("msg-post: %v", err)
			}
			frame := viewer.waitSubFrame(t)
			if frame.Entry.Seq != posted.Seq || frame.Entry.Key != key || frame.Entry.Msg != "posted after" {
				t.Fatalf("stream entry = %+v, want seq %d on %q with %q",
					frame.Entry, posted.Seq, key, "posted after")
			}
			t.Logf("subscriber with input=%v received seq %d on %q", c.input, frame.Entry.Seq, frame.Entry.Key)
		})
	}
}
