package dungeon

import (
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"dm/internal/fleet"
	"dm/internal/paths"
	"dm/internal/testutil"
	"dm/internal/wire"
)

// peer is a dm session on a socket. It answers the actions the backend sends
// over the wire envelope, records every request, and keeps the fleet the
// dispatch tests need, so the whole suite runs without a dm binary and without a
// live session.
//
// It is the seam the old fake was: where a shell script parsed `dm exec <json>`
// and printed JSON, this reads a wire.Msg and writes a wire.Msg. Requests are
// logged as the JSON of the message, so an assertion still reads the action and
// its fields.
type peer struct {
	log string

	mu     sync.Mutex
	agents []peerAgent         // the fleet, in the order the panes were named
	names  map[string]string   // pane id -> the name recorded on it
	hits   map[string]int      // pane id -> ctrl+c writes that landed
	next   int                 // pane and window id counter
	canned map[string]canned   // per-action fixed answers, when a test wants one
	queue  map[string][]canned // per-action answers, used in order first
	ws     string              // the workspace marker file
}

// peerAgent is one entry of the fake fleet.
type peerAgent struct {
	name   string
	pane   string
	status string
}

// canned is one fixed answer a test plants for an action. It replaces the fleet
// the peer keeps for everything else, and err makes the action fail.
type canned struct {
	res any
	err string
}

// fakeDM starts a peer, points the backend at it, and returns the call log. The
// started argument seeds the live fleet, one "name:status" or "name:pane:status"
// per line; a short line takes the default pane.
func fakeDM(t *testing.T, started string) string {
	t.Helper()
	return newPeer(t, started).log
}

// newPeer starts the socket peer and pins the environment the backend resolves
// its session from.
func newPeer(t *testing.T, started string) *peer {
	t.Helper()
	// A unix socket path is capped at about a hundred bytes, and a subtest's
	// temp directory already spends most of it, so the state root is short and
	// lives in its own directory.
	root, err := os.MkdirTemp("", "dmpeer")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	session := "fake"
	sock := paths.ServerSockAt(root, session)
	if err := os.MkdirAll(filepath.Dir(sock), 0o700); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	dir := t.TempDir()
	p := &peer{
		log:    filepath.Join(dir, "calls.log"),
		names:  map[string]string{},
		hits:   map[string]int{},
		canned: map[string]canned{},
		queue:  map[string][]canned{},
		ws:     filepath.Join(dir, "workspace"),
	}
	for _, line := range strings.Split(started, "\n") {
		if line == "" {
			continue
		}
		a := peerAgent{status: "idle"}
		name, rest, _ := strings.Cut(line, ":")
		a.name = name
		if pane, status, ok := strings.Cut(rest, ":"); ok {
			a.pane, a.status = pane, status
		} else {
			a.pane, a.status = "w9:p2", rest
		}
		if a.status == "" {
			a.status = "idle"
		}
		p.agents = append(p.agents, a)
	}

	t.Setenv("DM_STATE", root)
	t.Setenv("DM_SESSION", session)
	t.Setenv("FAKE_LOG", p.log)
	t.Setenv("FAKE_WS", p.ws)

	go p.serve(ln)
	return p
}

// on plants a fixed answer for one action, replacing the fleet's own for it.
func (p *peer) on(action string, res any, err string) *peer {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.canned[action] = canned{res: res, err: err}
	return p
}

// then plants a run of answers for one action, used in order before the action
// falls back to the fleet or to a fixed answer.
func (p *peer) then(action string, answers ...canned) *peer {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.queue[action] = append(p.queue[action], answers...)
	return p
}

// serve accepts one connection per call and answers until the client hangs up.
func (p *peer) serve(ln net.Listener) {
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		go p.handle(c)
	}
}

func (p *peer) handle(c net.Conn) {
	defer func() { _ = c.Close() }()
	for {
		got, err := wire.ReadMsg(c)
		if err != nil {
			return
		}
		if got.Type != "req" {
			continue
		}
		p.record(got)
		// A live session pushes status and snapshot frames at its clients. One
		// here keeps the client's frame filter on the path every call takes.
		if err := wire.WriteMsg(c, wire.Msg{Type: "status"}); err != nil {
			return
		}
		if err := wire.WriteMsg(c, p.answer(got)); err != nil {
			return
		}
	}
}

// record appends the request to the call log as the message's own JSON.
func (p *peer) record(m wire.Msg) {
	// Errors stay silent: this runs on the peer's own goroutine, and a line
	// logged after its test finished panics the binary. A log line that cannot
	// be written is a broken test fixture, and the assertion that reads the log
	// fails on its own.
	line, err := json.Marshal(m)
	if err != nil {
		return
	}
	f, err := os.OpenFile(p.log, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	_, _ = f.Write(append(line, '\n'))
}

// requests returns every request the peer has answered so far.
func (p *peer) requests() []wire.Msg {
	raw, err := os.ReadFile(p.log)
	if err != nil {
		return nil
	}
	var out []wire.Msg
	for _, line := range strings.Split(strings.TrimRight(string(raw), "\n"), "\n") {
		if line == "" {
			continue
		}
		var m wire.Msg
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			continue
		}
		out = append(out, m)
	}
	return out
}

// answer builds the reply to one request: the planted one when the test planted
// it, the fleet's own otherwise.
func (p *peer) answer(m wire.Msg) wire.Msg {
	out := wire.Msg{Type: "resp", Action: m.Action, ID: m.ID}
	p.mu.Lock()
	planted, ok := canned{}, false
	if queued := p.queue[m.Action]; len(queued) > 0 {
		planted, ok = queued[0], true
		p.queue[m.Action] = queued[1:]
	} else {
		planted, ok = p.canned[m.Action]
	}
	p.mu.Unlock()
	if ok {
		return finish(out, planted.res, planted.err)
	}
	res, err := p.dispatch(m)
	if err != "" {
		return finish(out, nil, err)
	}
	return finish(out, res, "")
}

func finish(out wire.Msg, res any, errText string) wire.Msg {
	if errText != "" {
		out.Error = errText
		return out
	}
	out.OK = true
	if res != nil {
		raw, err := json.Marshal(res)
		if err != nil {
			out.OK, out.Error = false, err.Error()
			return out
		}
		out.Res = raw
	}
	return out
}

// dispatch is the fleet's own answer to one action: the same state machine the
// shell fake kept in files, held in memory.
func (p *peer) dispatch(m wire.Msg) (any, string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	switch m.Action {
	case "list-panes":
		panes := make([]struct {
			ID     string `json:"id"`
			Name   string `json:"name"`
			Status string `json:"status"`
		}, 0, len(p.agents))
		for _, a := range p.agents {
			panes = append(panes, struct {
				ID     string `json:"id"`
				Name   string `json:"name"`
				Status string `json:"status"`
			}{ID: a.pane, Name: a.name, Status: a.status})
		}
		return map[string]any{"panes": panes}, ""

	case "list-workspaces":
		if os.Getenv("FAKE_NO_WS") != "" {
			return []any{}, ""
		}
		if !p.workspace() {
			return []any{}, ""
		}
		return []map[string]any{{"id": "s1", "name": "enc"}}, ""

	case "new-workspace":
		if errText := cwdMissing(m.Cwd); errText != "" {
			return nil, errText
		}
		p.touchWorkspace()
		return map[string]any{"workspace": "s1", "window": "t1", "pane": p.paneID()}, ""

	case "new-window":
		if errText := cwdMissing(m.Cwd); errText != "" {
			return nil, errText
		}
		id := p.paneID()
		return map[string]any{"window": "t" + id[1:], "pane": id}, ""

	case "split":
		if errText := cwdMissing(m.Cwd); errText != "" {
			return nil, errText
		}
		return map[string]any{"pane": p.paneID()}, ""

	case "pane":
		if strings.HasPrefix(m.Target, "gone") {
			return nil, `no pane "` + m.Target + `"`
		}
		return map[string]any{"id": m.Target, "workspace": "s1", "window": "t1"}, ""

	case "read":
		return map[string]any{"lines": []string{"one", "two"}}, ""

	case "status":
		for _, a := range p.agents {
			if a.pane == m.Target {
				return map[string]any{"state": a.status}, ""
			}
		}
		return map[string]any{"state": "unknown"}, ""

	case "set-pane-name":
		p.dropAgent(m.Target)
		delete(p.names, m.Target)
		if m.Name == "" {
			return map[string]any{"pane": m.Target, "name": ""}, ""
		}
		p.names[m.Target] = m.Name
		// dm answers OSC 7501 from the moment a name is recorded, so the pane
		// is idle at once and StartAgent's ready poll returns instead of
		// waiting out its deadline. A real dm is what makes the poll worth
		// having.
		p.agents = append(p.agents, peerAgent{name: m.Name, pane: m.Target, status: laneStatus()})
		return map[string]any{"pane": m.Target, "name": m.Name}, ""

	case "write-to":
		if strings.HasPrefix(m.Msg, "exec ") {
			// The name was recorded before the line was written; the program is
			// now up, which is what the ready poll waits for.
			if name, ok := p.names[m.Target]; ok {
				p.dropAgent(m.Target)
				p.agents = append(p.agents, peerAgent{name: name, pane: m.Target, status: laneStatus()})
			}
			return map[string]any{"pane": m.Target}, ""
		}
		p.prompt(m.Msg)
		return map[string]any{"pane": m.Target}, ""

	case "keys":
		// One ctrl+c interrupts a turn and a second exits the agent. Both write
		// to the pane by the name dm still holds, so the name survives the
		// first one.
		p.hits[m.Target]++
		if p.hits[m.Target] >= 2 {
			p.dropAgent(m.Target)
		}
		return nil, ""

	case "focus", "focus-window", "set-project", "msg-post":
		return nil, ""

	case "close-pane":
		if strings.HasPrefix(m.Target, "gone") {
			return nil, `no pane "` + m.Target + `"`
		}
		p.dropAgent(m.Target)
		return nil, ""

	case "close-workspace":
		if strings.HasPrefix(m.Target, "gone") {
			return nil, `no workspace "` + m.Target + `"`
		}
		_ = os.Remove(p.ws)
		return nil, ""
	}
	return nil, `unknown action "` + m.Action + `"`
}

// prompt is the lane the fake session starts: it writes the report a lane would
// write, runs the lane's own script and makes the commits a lane would make.
func (p *peer) prompt(text string) {
	msg := text
	brief := ""
	if rest, ok := strings.CutPrefix(msg, "Read "); ok {
		if i := strings.Index(rest, " and do it."); i >= 0 {
			brief = rest[:i]
		}
	}
	unit := strings.TrimSuffix(filepath.Base(brief), ".md")
	enc := filepath.Dir(filepath.Dir(brief))
	if brief != "" && os.Getenv("FAKE_REPORT") == "1" {
		_ = os.MkdirAll(filepath.Join(enc, "reports"), 0o755)
		_ = os.WriteFile(filepath.Join(enc, "reports", unit+".md"), []byte("did the thing\n"), 0o644)
	}
	if script := os.Getenv("FAKE_LANE_SH"); script != "" {
		// A lane that does git work of its own: merge a landed branch,
		// fast-forward, cherry-pick. The script runs where the lane is.
		cmd := exec.Command("sh", script)
		cmd.Dir = os.Getenv("FAKE_WT")
		cmd.Env = testutil.GitEnv()
		_ = cmd.Run()
	}
	if commits := os.Getenv("FAKE_COMMITS"); commits != "" {
		p.laneCommit(commits, unit)
	}
}

// laneCommit is the lane that commits one file without being asked, the way a
// lane that ignores the rule would. The file names one line per unit:
// unit:path:message.
func (p *peer) laneCommit(plan, unit string) {
	raw, err := os.ReadFile(plan)
	if err != nil {
		return
	}
	var file, message string
	for _, line := range strings.Split(string(raw), "\n") {
		rest, ok := strings.CutPrefix(line, unit+":")
		if !ok {
			continue
		}
		file, message, _ = strings.Cut(rest, ":")
		break
	}
	if file == "" {
		return
	}
	wt := os.Getenv("FAKE_WT")
	if err := os.MkdirAll(filepath.Dir(filepath.Join(wt, file)), 0o755); err != nil {
		return
	}
	if err := os.WriteFile(filepath.Join(wt, file), []byte("lane work\n"), 0o644); err != nil {
		return
	}
	add := exec.Command("git", "-C", wt, "add", "-A")
	add.Env = testutil.GitEnv()
	_ = add.Run()
	commit := exec.Command("git", "-C", wt, "commit", "-q", "-m", message)
	commit.Env = testutil.GitEnv()
	_ = commit.Run()
}

// laneStatus is the status a pane reports once its lane is up.
func laneStatus() string {
	if s := os.Getenv("FAKE_STATUS"); s != "" {
		return s
	}
	return "idle"
}

// paneID hands out the next pane or window id, the way the shell fake's counter
// did: p1, p2, and so on.
func (p *peer) paneID() string {
	p.next++
	return "p" + strconv.Itoa(p.next)
}

// dropAgent removes the fleet entry on one pane.
func (p *peer) dropAgent(pane string) {
	kept := p.agents[:0]
	for _, a := range p.agents {
		if a.pane != pane {
			kept = append(kept, a)
		}
	}
	p.agents = kept
}

// workspace reports whether the encounter workspace exists.
func (p *peer) workspace() bool {
	_, err := os.Stat(p.ws)
	return err == nil
}

func (p *peer) touchWorkspace() {
	_ = os.WriteFile(p.ws, nil, 0o644)
}

// cwdMissing is what a real dm refuses: a pane rooted at a directory that is
// not there.
func cwdMissing(cwd string) string {
	if cwd == "" {
		return ""
	}
	if info, err := os.Stat(cwd); err != nil || !info.IsDir() {
		return "missing cwd: " + cwd
	}
	return ""
}

// Roots reads the whole session, not only the named panes: two panes in one
// checkout and a third in another are two repos, in path order, and a pane
// outside git contributes nothing.
func TestRootsDedupesAndSortsTheSessionsRepos(t *testing.T) {
	p := newPeer(t, "")
	p.on("list", map[string]any{"snapshot": map[string]any{
		"all": []map[string]any{
			{"id": "p1", "root": "/work/beta"},
			{"id": "p2", "root": "/work/alpha"},
			{"id": "p3", "root": "/work/beta"},
			{"id": "p4"},
		},
	}}, "")

	roots, err := fleet.New().Roots(t.Context())
	if err != nil {
		t.Fatalf("roots: %v", err)
	}
	want := []string{"/work/alpha", "/work/beta"}
	if !slices.Equal(roots, want) {
		t.Fatalf("roots %v, want %v", roots, want)
	}
}
