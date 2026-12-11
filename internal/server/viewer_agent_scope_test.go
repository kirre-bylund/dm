package server

// The agent role's scope is a predicate, not a list of actions: it has to hold
// on every path a target travels. These tests hold the paths the first cut
// missed: a synced write, a snapshot broadcast, an aggregate read, the record
// lane, the web credential, a replay, and the selection actions that ignore
// their target. Each one proves the bypass is closed by reading what the agent
// actually received, because a refusal that still shipped the frame is not a
// refusal.

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"dm/internal/ask"
	"dm/internal/form"
	"dm/internal/layout"
	"dm/internal/session"
	"dm/internal/wire"
)

// agentFixture is the sizer fixture with an agent attached to pane a, and the
// sizing client attached first so the layout is settled before either acts.
type agentFixture struct {
	*sizerFixture
	tui   *sizerClient
	agent *sizerClient
}

// newAgentFixture builds the fixture, attaches the sizing client, then the
// agent on pane a, and waits for both to be registered.
func newAgentFixture(t *testing.T, name string) *agentFixture {
	t.Helper()
	f := newSizerFixture(t, name)
	tui := f.client(t, 100, 30)
	if !tui.waitSizer(t, true) {
		t.Fatal("the first client to attach was not made the sizing client")
	}
	f.waitClients(t, 1)
	agent := f.agent(t, f.a)
	agent.waitSnapshot(t)
	f.waitClients(t, 2)
	return &agentFixture{sizerFixture: f, tui: tui, agent: agent}
}

// setSync turns the active window's synchronize-panes flag on or off, so a
// write through it fans out to every live pane of the window.
func (f *agentFixture) setSync(t *testing.T, on bool) {
	t.Helper()
	f.s.mu.Lock()
	f.s.st.ActiveWindow().Sync = on
	f.s.mu.Unlock()
}

// TestAgentSyncedWriteStaysInItsPane: a synced window fans a write out to every
// live pane for the sizing client, and an agent's write of the same shape
// reaches its own pane and no sibling. It holds for the keys frame and for the
// keys, write-to and exec request actions.
func TestAgentSyncedWriteStaysInItsPane(t *testing.T) {
	t.Parallel()
	f := newAgentFixture(t, "agentsync")
	f.setSync(t, true)

	// The sizing client keeps the synchronization it has always had.
	f.tui.send(t, wire.Msg{Type: "req", Action: "write-to", Target: f.a, Msg: "tui"})
	if rep := f.tui.waitResp(t, "write-to"); !rep.OK {
		t.Fatalf("the sizing client's write-to: %s", rep.Error)
	}
	if got := f.waitWrites(t, f.b, 1); len(got) != 1 {
		t.Fatalf("the synced write reached %d panes of the sibling, want 1: %q", len(got), got)
	}

	before := len(f.demons[f.b].written())

	// The agent's own write must not fan out. Each action gets its own text so
	// a leaked frame is named by the pane it landed in.
	f.agent.send(t, wire.Msg{Type: "req", Action: "write-to", Target: f.a, Msg: "agent-write"})
	if rep := f.agent.waitResp(t, "write-to"); !rep.OK {
		t.Fatalf("the agent's write-to on its own pane: %s", rep.Error)
	}
	f.agent.send(t, wire.Msg{Type: "req", Action: "exec", Target: f.a, Msg: "agent-exec"})
	if rep := f.agent.waitResp(t, "exec"); !rep.OK {
		t.Fatalf("the agent's exec on its own pane: %s", rep.Error)
	}
	f.agent.send(t, wire.Msg{Type: "req", Action: "keys", Target: f.a, Keys: []byte("agent-keys")})
	if rep := f.agent.waitResp(t, "keys"); !rep.OK {
		t.Fatalf("the agent's keys action on its own pane: %s", rep.Error)
	}
	f.agent.send(t, wire.Msg{Type: "keys", Target: f.a, Keys: []byte("agent-frame")})

	// The agent's own pane takes all four.
	if got := f.waitWrites(t, f.a, 4); len(got) < 4 {
		t.Fatalf("the agent's own pane took %q, want its four writes", got)
	}
	// The sibling takes none of them: give the server time to leak before the
	// count is read, because a fan-out that is one goroutine late would pass a
	// test that looked at once.
	time.Sleep(150 * time.Millisecond)
	if got := f.demons[f.b].written(); len(got) != before {
		t.Fatalf("the agent's synced write leaked to the sibling: %q", got[before:])
	}
}

// TestAgentSnapshotIsProjectedToItsPane: the attach snapshot, a snapshot
// broadcast and a resync all reach the agent cut to its pane. The agent sees
// its own pane's metadata, its own pane's ask and its own pane's form, and no
// sibling's id, ask, form or submitted answer.
func TestAgentSnapshotIsProjectedToItsPane(t *testing.T) {
	t.Parallel()
	f := newAgentFixture(t, "agentsnap")

	// One ask and one form on each pane, so the store holds sibling data the
	// agent must not see. The sibling's form is answered, because a submitted
	// answer is the payload the review named.
	f.s.mu.Lock()
	f.s.st.Ask = append(f.s.st.Ask,
		ask.Request{ID: f.s.st.NewAskID(), Pane: f.a, ToolCallID: "own", Questions: []ask.Question{{Question: "own?"}}},
		ask.Request{ID: f.s.st.NewAskID(), Pane: f.b, ToolCallID: "sibling", Questions: []ask.Question{{Question: "sibling?"}}},
	)
	f.s.st.Form = append(f.s.st.Form,
		form.Request{ID: f.s.st.NewFormID(), Pane: f.a, Title: "own form", AskedBy: "pi"},
		form.Request{ID: f.s.st.NewFormID(), Pane: f.b, Title: "sibling form", AskedBy: "pi",
			Answer: &form.Answer{Values: form.Values{"secret": "sibling-answer"}}},
	)
	f.s.mu.Unlock()

	// A broadcast snapshot: the path ask-open, form-open, a focus and a status
	// change all take. It must be projected for the agent, not only at attach.
	f.s.pushSnapshot()

	deadline := time.After(3 * time.Second)
	sawBroadcast := false
	for !sawBroadcast {
		select {
		case m, ok := <-f.agent.frames:
			if !ok {
				t.Fatal("the agent's conn closed before its broadcast snapshot")
			}
			if m.Type != "snapshot" || m.Snap == nil {
				continue
			}
			sawBroadcast = true
			assertAgentSnapshot(t, m.Snap, f.a, f.b)
		case <-deadline:
			t.Fatal("no broadcast snapshot reached the agent")
		}
	}
}

// assertAgentSnapshot proves one snapshot carries the agent's pane and nothing
// of the sibling's: no sibling id anywhere in the tree, the pane list, the
// fleet list, the asks or the forms, and no submitted answer.
func assertAgentSnapshot(t *testing.T, snap *wire.Snapshot, own, sibling string) {
	t.Helper()
	if snap.Focus != own {
		t.Fatalf("snapshot focus = %q, want the agent's pane %q", snap.Focus, own)
	}
	if snap.Root == nil || snap.Root.Pane != own || len(snap.Root.Kids) != 0 {
		t.Fatalf("snapshot tree = %+v, want the one leaf %q", snap.Root, own)
	}
	for _, p := range snap.Panes {
		if p.ID != own {
			t.Fatalf("the snapshot carries sibling pane info %+v", p)
		}
	}
	for _, p := range snap.All {
		if p.ID != own {
			t.Fatalf("the snapshot carries sibling fleet row %+v", p)
		}
	}
	for _, a := range snap.Ask {
		if a.Pane != own {
			t.Fatalf("the snapshot carries sibling ask %+v", a)
		}
	}
	for _, fm := range snap.Form {
		if fm.Pane != own {
			t.Fatalf("the snapshot carries sibling form %+v", fm)
		}
		if fm.Answer != nil {
			t.Fatalf("the snapshot carries a submitted answer %+v", fm.Answer)
		}
	}
	// The ids themselves must not appear anywhere in the encoded snapshot: a
	// projection that kept a sibling's id in a name or a title would still
	// hand the agent a handle on another pane.
	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatalf("marshal snapshot: %v", err)
	}
	if strings.Contains(string(raw), sibling) {
		t.Fatalf("the agent's snapshot names the sibling pane %q: %s", sibling, raw)
	}
}

// TestAgentAggregateReadsAreProjected: the aggregate reads the review named —
// list, ask-list, form-list, list-panes and layout — answer with the agent's
// pane and no sibling. The agent's own ask and form stay readable.
func TestAgentAggregateReadsAreProjected(t *testing.T) {
	t.Parallel()
	f := newAgentFixture(t, "agentaggregate")

	var ownAsk, sibAsk, ownForm, sibForm string
	f.s.mu.Lock()
	ownAsk = f.s.st.NewAskID()
	sibAsk = f.s.st.NewAskID()
	ownForm = f.s.st.NewFormID()
	sibForm = f.s.st.NewFormID()
	f.s.st.Ask = append(f.s.st.Ask,
		ask.Request{ID: ownAsk, Pane: f.a, ToolCallID: "own", Questions: []ask.Question{{Question: "own?"}}},
		ask.Request{ID: sibAsk, Pane: f.b, ToolCallID: "sibling", Questions: []ask.Question{{Question: "sibling?"}}},
	)
	f.s.st.Form = append(f.s.st.Form,
		form.Request{ID: ownForm, Pane: f.a, Title: "own form", AskedBy: "pi"},
		form.Request{ID: sibForm, Pane: f.b, Title: "sibling form", AskedBy: "pi",
			Answer: &form.Answer{Values: form.Values{"secret": "sibling-answer"}}},
	)
	f.s.mu.Unlock()
	f.agent.drainFrames(t, 150*time.Millisecond)

	// list: the snapshot and the tree are the agent's pane.
	f.agent.send(t, wire.Msg{Type: "req", Action: "list"})
	rep := f.agent.waitResp(t, "list")
	if !rep.OK {
		t.Fatalf("list: %s", rep.Error)
	}
	var list struct {
		Snapshot *wire.Snapshot `json:"snapshot"`
		Tree     *layout.Node   `json:"tree"`
	}
	if err := json.Unmarshal(rep.Res, &list); err != nil {
		t.Fatalf("list reply %s: %v", rep.Res, err)
	}
	if list.Snapshot == nil {
		t.Fatal("list carried no snapshot")
	}
	assertAgentSnapshot(t, list.Snapshot, f.a, f.b)
	if list.Tree == nil || list.Tree.Pane != f.a || len(list.Tree.Kids) != 0 {
		t.Fatalf("list tree = %+v, want the one leaf %q", list.Tree, f.a)
	}

	// ask-list: the agent's ask only.
	f.agent.send(t, wire.Msg{Type: "req", Action: "ask-list"})
	rep = f.agent.waitResp(t, "ask-list")
	if !rep.OK {
		t.Fatalf("ask-list: %s", rep.Error)
	}
	var asks ask.ListReply
	if err := json.Unmarshal(rep.Res, &asks); err != nil {
		t.Fatalf("ask-list reply %s: %v", rep.Res, err)
	}
	if len(asks.Asks) != 1 || asks.Asks[0].ID != ownAsk {
		t.Fatalf("ask-list = %+v, want only the agent's ask %q", asks.Asks, ownAsk)
	}

	// form-list: the agent's form only, and no sibling answer.
	f.agent.send(t, wire.Msg{Type: "req", Action: "form-list"})
	rep = f.agent.waitResp(t, "form-list")
	if !rep.OK {
		t.Fatalf("form-list: %s", rep.Error)
	}
	var forms form.ListReply
	if err := json.Unmarshal(rep.Res, &forms); err != nil {
		t.Fatalf("form-list reply %s: %v", rep.Res, err)
	}
	if len(forms.Forms) != 1 || forms.Forms[0].ID != ownForm {
		t.Fatalf("form-list = %+v, want only the agent's form %q", forms.Forms, ownForm)
	}
	if strings.Contains(string(rep.Res), "sibling-answer") {
		t.Fatalf("form-list carried the sibling's answer: %s", rep.Res)
	}

	// list-panes: the agent's pane only.
	f.agent.send(t, wire.Msg{Type: "req", Action: "list-panes"})
	rep = f.agent.waitResp(t, "list-panes")
	if !rep.OK {
		t.Fatalf("list-panes: %s", rep.Error)
	}
	if strings.Contains(string(rep.Res), f.b) {
		t.Fatalf("list-panes named the sibling pane: %s", rep.Res)
	}

	// status without a target: the fleet status map is keyed by pane id, so
	// the agent's copy carries its own pane and no sibling.
	f.agent.send(t, wire.Msg{Type: "req", Action: "status"})
	rep = f.agent.waitResp(t, "status")
	if !rep.OK {
		t.Fatalf("status: %s", rep.Error)
	}
	if strings.Contains(string(rep.Res), f.b) {
		t.Fatalf("status named the sibling pane: %s", rep.Res)
	}

	// layout: the document is the agent's pane, and no sibling's folder.
	f.agent.send(t, wire.Msg{Type: "req", Action: "layout"})
	rep = f.agent.waitResp(t, "layout")
	if !rep.OK {
		t.Fatalf("layout: %s", rep.Error)
	}
	if strings.Contains(string(rep.Res), f.b) {
		t.Fatalf("layout named the sibling pane: %s", rep.Res)
	}
}

// TestAgentRecordSubBindsToItsPane: a target that names a sibling is refused,
// and a targetless record subscription is bound to the agent's pane instead of
// the whole session. The agent's own pane is the one subscription it may make.
func TestAgentRecordSubBindsToItsPane(t *testing.T) {
	t.Parallel()
	f := newAgentFixture(t, "agentrecord")
	f.agent.drainFrames(t, 150*time.Millisecond)

	// A target that names a sibling is the scope refusal, not a relay dial.
	f.agent.send(t, wire.Msg{Type: "req", Action: "record-sub", Target: f.b})
	rep := f.agent.waitResp(t, "record-sub")
	if rep.OK || !strings.Contains(rep.Error, wire.RoleAgent) {
		t.Fatalf("a sibling record-sub = %+v, want the scope refusal", rep)
	}

	// A targetless subscription binds to the agent's pane instead of every
	// pane in the session.
	f.agent.send(t, wire.Msg{Type: "req", Action: "record-sub"})
	rep = f.agent.waitResp(t, "record-sub")
	if !rep.OK {
		t.Fatalf("the agent's targetless record-sub: %s", rep.Error)
	}
	f.s.mu.Lock()
	panes := make([]string, 0, len(f.agentRecPanes(t)))
	for id := range f.agentRecPanes(t) {
		panes = append(panes, id)
	}
	f.s.mu.Unlock()
	if len(panes) != 1 || panes[0] != f.a {
		t.Fatalf("the agent subscribed to %v, want its own pane %q only", panes, f.a)
	}
}

// agentRecPanes is the record panes the agent's client holds. The caller holds
// s.mu.
func (f *agentFixture) agentRecPanes(t *testing.T) map[string]bool {
	t.Helper()
	for cl := range f.s.recClients {
		if cl.role == wire.RoleAgent {
			return cl.recPanes
		}
	}
	t.Fatal("the agent is not on the record lane")
	return nil
}

// TestAgentRefusedWebInfo: web-info carries the session's web token, so an
// agent is refused it and the reply carries no URL.
func TestAgentRefusedWebInfo(t *testing.T) {
	t.Parallel()
	f := newAgentFixture(t, "agentweb")
	f.agent.drainFrames(t, 150*time.Millisecond)

	f.agent.send(t, wire.Msg{Type: "req", Action: "web-info"})
	rep := f.agent.waitResp(t, "web-info")
	if rep.OK {
		t.Fatalf("the agent read web-info: %s", rep.Res)
	}
	if !strings.Contains(rep.Error, wire.RoleAgent) {
		t.Fatalf("the web-info refusal %q does not name the role", rep.Error)
	}
	if strings.Contains(string(rep.Res), "http") || strings.Contains(rep.Error, "token=") {
		t.Fatalf("the refusal carries a URL: %s", rep.Error)
	}

	// A viewer keeps the read: the refusal is the agent's scope, not the
	// action's.
	viewer := f.viewer(t, 100, 30, true)
	viewer.waitSnapshot(t)
	viewer.send(t, wire.Msg{Type: "req", Action: "web-info"})
	if rep := viewer.waitResp(t, "web-info"); !rep.OK {
		t.Fatalf("a viewer's web-info: %s", rep.Error)
	}
}

// TestAgentRefusedNavigation: the selection actions ignore their target, so an
// agent is refused them even when the target names its own pane, and the
// session's focus does not move.
func TestAgentRefusedNavigation(t *testing.T) {
	t.Parallel()
	f := newAgentFixture(t, "agentnav")
	f.agent.drainFrames(t, 150*time.Millisecond)
	before := snapshot(f.s)

	for _, action := range []string{"focus", "focus-dir", "next-pane", "prev-pane"} {
		f.agent.send(t, wire.Msg{Type: "req", Action: action, Target: f.a, Dir: "right"})
		rep := f.agent.waitResp(t, action)
		if rep.OK {
			t.Fatalf("%s was run for an agent", action)
		}
		if !strings.Contains(rep.Error, wire.RoleAgent) {
			t.Fatalf("the %s refusal %q does not name the role", action, rep.Error)
		}
	}
	after := snapshot(f.s)
	if after.Focus != before.Focus {
		t.Fatalf("the agent moved the focus %q->%q", before.Focus, after.Focus)
	}
}

// TestAgentAnswersItsOwnAsk: an ask-answer and a form-answer name the ask and
// the form, not a pane. The scope resolves the object's owning pane, so the
// agent answers its own and is refused a sibling's.
func TestAgentAnswersItsOwnAsk(t *testing.T) {
	t.Parallel()
	f := newAgentFixture(t, "agentask")

	var ownAsk, sibAsk, ownForm, sibForm string
	f.s.mu.Lock()
	ownAsk = f.s.st.NewAskID()
	sibAsk = f.s.st.NewAskID()
	ownForm = f.s.st.NewFormID()
	sibForm = f.s.st.NewFormID()
	f.s.st.Ask = append(f.s.st.Ask,
		ask.Request{ID: ownAsk, Pane: f.a, ToolCallID: "own", Questions: []ask.Question{{
			Question: "own?", Options: []ask.Option{{Label: "yes"}, {Label: "no"}},
		}}},
		ask.Request{ID: sibAsk, Pane: f.b, ToolCallID: "sibling", Questions: []ask.Question{{
			Question: "sibling?", Options: []ask.Option{{Label: "yes"}, {Label: "no"}},
		}}},
	)
	f.s.st.Form = append(f.s.st.Form,
		form.Request{ID: ownForm, Pane: f.a, Title: "own", AskedBy: "pi",
			Fields: []form.Field{{Name: "project", Kind: form.KindText, Label: "Project"}}},
		form.Request{ID: sibForm, Pane: f.b, Title: "sibling", AskedBy: "pi",
			Fields: []form.Field{{Name: "project", Kind: form.KindText, Label: "Project"}}},
	)
	f.s.mu.Unlock()
	f.agent.drainFrames(t, 150*time.Millisecond)

	answer := `{"items":[{"questionIndex":0,"optionIndexes":[1]}]}`
	f.agent.send(t, wire.Msg{Type: "req", Action: "ask-answer", Target: ownAsk, Res: json.RawMessage(answer)})
	if rep := f.agent.waitResp(t, "ask-answer"); !rep.OK {
		t.Fatalf("the agent's own ask-answer: %s", rep.Error)
	}
	f.agent.send(t, wire.Msg{Type: "req", Action: "ask-answer", Target: sibAsk, Res: json.RawMessage(answer)})
	if rep := f.agent.waitResp(t, "ask-answer"); rep.OK || !strings.Contains(rep.Error, wire.RoleAgent) {
		t.Fatalf("the agent's sibling ask-answer = %+v, want the scope refusal", rep)
	}

	values := `{"values":{"project":"next"}}`
	f.agent.send(t, wire.Msg{Type: "req", Action: "form-answer", Target: ownForm, Res: json.RawMessage(values)})
	if rep := f.agent.waitResp(t, "form-answer"); !rep.OK {
		t.Fatalf("the agent's own form-answer: %s", rep.Error)
	}
	f.agent.send(t, wire.Msg{Type: "req", Action: "form-answer", Target: sibForm, Res: json.RawMessage(values)})
	if rep := f.agent.waitResp(t, "form-answer"); rep.OK || !strings.Contains(rep.Error, wire.RoleAgent) {
		t.Fatalf("the agent's sibling form-answer = %+v, want the scope refusal", rep)
	}

	// The sibling's objects are untouched: the scope refused before the
	// handler ran.
	f.s.mu.Lock()
	sibAskState := f.s.st.Ask[f.s.st.AskIndex(sibAsk)]
	sibFormState := f.s.st.Form[f.s.st.FormIndex(sibForm)]
	ownAskState := f.s.st.Ask[f.s.st.AskIndex(ownAsk)]
	ownFormState := f.s.st.Form[f.s.st.FormIndex(ownForm)]
	f.s.mu.Unlock()
	if sibAskState.Answer != nil {
		t.Fatalf("the sibling's ask was answered: %+v", sibAskState.Answer)
	}
	if sibFormState.Answer != nil {
		t.Fatalf("the sibling's form was answered: %+v", sibFormState.Answer)
	}
	if ownAskState.Answer == nil || ownFormState.Answer == nil {
		t.Fatalf("the agent's own objects were not answered: ask=%+v form=%+v",
			ownAskState.Answer, ownFormState.Answer)
	}
}

// TestAgentReplayStaysInItsPane: a layout resync and a pane exit replay every
// active-window pane's scrollback to the sizing client, and an agent's lane
// carries only its own pane's replay. The fixture's daemons answer a replay
// with a distinct ring, so a leaked replay is named by its target.
func TestAgentReplayStaysInItsPane(t *testing.T) {
	t.Parallel()
	f := newAgentFixture(t, "agentreplay")
	f.agent.drainFrames(t, 150*time.Millisecond)

	// A layout mutation is the path afterMutation and resync take, and the
	// pane-exit path replays the same way. Move the focus so the tree changes
	// without adding a pane the fixture has no daemon for.
	f.s.mu.Lock()
	f.s.st.ActiveWindow().Focus = f.b
	f.s.mu.Unlock()
	f.s.resync()

	deadline := time.After(3 * time.Second)
	for {
		select {
		case m, ok := <-f.agent.frames:
			if !ok {
				t.Fatal("the agent's conn closed before its replay")
			}
			if m.Type != "replay" {
				continue
			}
			if m.Target != f.a {
				t.Fatalf("the agent's lane carried the sibling pane's replay: %q", m.Target)
			}
			// The agent's own replay arrived. Watch a quiet window for the
			// sibling's, because a leak and the own replay are two frames from
			// the same resync and either order is possible.
			quiet := time.After(200 * time.Millisecond)
			for {
				select {
				case m, ok := <-f.agent.frames:
					if !ok {
						return
					}
					if m.Type == "replay" && m.Target != f.a {
						t.Fatalf("the agent's lane carried the sibling pane's replay: %q", m.Target)
					}
				case <-quiet:
					return
				}
			}
		case <-deadline:
			t.Fatal("the agent never received its own pane's replay")
		}
	}
}

// TestAgentExitFrameStaysInItsPane: a pane exit is a broadcast that names the
// pane, and an agent learns of its own pane's exit and no sibling's.
func TestAgentExitFrameStaysInItsPane(t *testing.T) {
	t.Parallel()
	f := newAgentFixture(t, "agentexit")
	f.agent.drainFrames(t, 150*time.Millisecond)

	// The exit frame for the sibling is the path broadcastPaneExit takes.
	f.s.mu.Lock()
	f.s.broadcastLocked(wire.Msg{Type: "exit", Target: f.b})
	f.s.mu.Unlock()

	deadline := time.After(300 * time.Millisecond)
	for {
		select {
		case m, ok := <-f.agent.frames:
			if !ok {
				return
			}
			if m.Type == "exit" && m.Target == f.b {
				t.Fatalf("the agent's lane carried the sibling pane's exit")
			}
		case <-deadline:
			return
		}
	}
}

// TestAgentSecretTypeStaysInItsPane: secret-type writes a secret's value
// through the write path, so a synced window would carry it to a sibling. An
// agent's type reaches its own pane only, and the redaction check is scoped to
// the same set.
func TestAgentSecretTypeStaysInItsPane(t *testing.T) {
	t.Parallel()
	f := newAgentFixture(t, "agentsecret")
	f.setSync(t, true)

	// The fetch is the fixture's own, so the test needs no op binary.
	f.s.mu.Lock()
	f.s.fetch = func(*session.Secret) (string, error) { return "s3cret-value", nil }
	f.s.st.Secrets = append(f.s.st.Secrets, &session.Secret{Name: "gh", Tool: session.ToolOp, Reference: "op://v/i/f"})
	f.s.mu.Unlock()

	before := len(f.demons[f.b].written())
	f.agent.send(t, wire.Msg{Type: "req", Action: "secret-type", Name: "gh", Target: f.a})
	if rep := f.agent.waitResp(t, "secret-type"); !rep.OK {
		t.Fatalf("the agent's own secret-type: %s", rep.Error)
	}
	if got := f.waitWrites(t, f.a, 1); len(got) < 1 {
		t.Fatalf("the agent's own pane took no secret write: %q", got)
	}
	time.Sleep(150 * time.Millisecond)
	if got := f.demons[f.b].written(); len(got) != before {
		t.Fatalf("the agent's secret-type leaked to the sibling: %q", got[before:])
	}

	// The sizing client keeps the synced type: the scope is the role's, not
	// the action's.
	f.tui.send(t, wire.Msg{Type: "req", Action: "secret-type", Name: "gh", Target: f.a})
	if rep := f.tui.waitResp(t, "secret-type"); !rep.OK {
		t.Fatalf("the sizing client's secret-type: %s", rep.Error)
	}
	if got := f.waitWrites(t, f.b, before+1); len(got) != before+1 {
		t.Fatalf("the sizing client's synced type reached %d sibling writes, want %d: %q",
			len(got), before+1, got)
	}
}
