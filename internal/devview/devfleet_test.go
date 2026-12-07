package devview

// The dev fleet view's tests: the registry order, the row fields, the preview
// and its error beside the list, the detail card, and the promise that no key
// writes the registry or the process's stdout.

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"dm/internal/dev"
	"dm/internal/testutil"
	"dm/internal/tui"
)

// devTestSession is the DevSession a test hands the view: one fixed screen, an
// error it can be told to answer with, and the panes the view asked to focus.
type devTestSession struct {
	text     string
	err      error
	focusErr error
	read     []string
	focused  []string
}

func (s *devTestSession) Read(pane string) (string, error) {
	s.read = append(s.read, pane)
	if s.err != nil {
		return "", s.err
	}
	return s.text, nil
}

func (s *devTestSession) Focus(pane string) error {
	if s.focusErr != nil {
		return s.focusErr
	}
	s.focused = append(s.focused, pane)
	return nil
}

// devTestRow builds one row without touching the disk: the entry, the lock
// verdict, and the port evidence the load would have read.
func devTestRow(name string, rec dev.Record, live bool, ports []int, known bool, err error) devFleetRow {
	return devFleetRow{
		entry: dev.Entry{Name: name, Record: rec, Live: live, Err: err},
		ports: ports, known: known,
	}
}

// devTestTime is a fixed clock, so a row's start order never depends on the
// machine the test runs on.
func devTestTime(minute int) time.Time {
	return time.Date(2026, 12, 7, 19, minute, 0, 0, time.UTC)
}

// TestDevFleetLiveBeforeStale proves the screen's order: the runs that hold
// their lock first, and inside one band by repo then start, the order
// `dm dev ls` prints.
func TestDevFleetLiveBeforeStale(t *testing.T) {
	rows := []devFleetRow{
		devTestRow("b.json", dev.Record{PID: 2, Repo: "/b", Started: devTestTime(1)}, false, nil, true, nil),
		devTestRow("c.json", dev.Record{PID: 3, Repo: "/a", Started: devTestTime(3)}, true, nil, true, nil),
		devTestRow("a.json", dev.Record{PID: 1, Repo: "/a", Started: devTestTime(1)}, true, nil, true, nil),
		devTestRow("d.json", dev.Record{Repo: "/a"}, false, nil, true, errors.New("d.json: bad record")),
	}
	sortDevFleetRows(rows)

	var got []string
	for _, row := range rows {
		got = append(got, row.entry.Name)
	}
	want := []string{"a.json", "c.json", "b.json", "d.json"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("order = %v, want %v", got, want)
	}

	m := newDevFleetModel("/state", nil)
	m.rows = rows
	m.width, m.height = 120, 30
	text := tui.StripStyles(m.View())
	live := strings.Index(text, "LIVE 2")
	stale := strings.Index(text, "STALE 2")
	if live < 0 || stale < 0 || live > stale {
		t.Fatalf("sections are not LIVE then STALE:\n%s", text)
	}
	// A file the registry could not use prints on its own row, and its error is
	// the row's command column: nothing is hidden behind a count.
	if !strings.Contains(text, "broken") || !strings.Contains(text, "bad record") {
		t.Fatalf("the broken record's row does not carry its error:\n%s", text)
	}
}

// TestDevFleetRowFields proves one row carries the facts an operator reads: the
// state, the pid, the ports, the repo, the worktree, the branch and the
// command.
func TestDevFleetRowFields(t *testing.T) {
	m := newDevFleetModel("/state", nil)
	m.rows = []devFleetRow{devTestRow("4242.json", dev.Record{
		PID: 4242, Repo: "/home/b/go-backend",
		Worktree: "/home/b/go-backend.wt/api",
		Branch:   "api-timeout/w1", Command: "go run .",
	}, true, []int{8080}, true, nil)}
	// A wide frame, so every column fits and the test reads the fields, not
	// the elision a narrow terminal would make.
	m.width, m.height = 240, 30

	text := tui.StripStyles(m.View())
	for _, want := range []string{
		"live", "4242", "8080", "go-backend", "go-backend.wt/api",
		"api-timeout/w1", "go run .", "LIVE 1", "0 stale",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the frame does not carry %q:\n%s", want, text)
		}
	}
}

// TestDevFleetPortsUnknownAndNone proves the one distinction the ports column
// makes: ? when the platform cannot answer, - when the run holds nothing.
func TestDevFleetPortsUnknownAndNone(t *testing.T) {
	unknown := devTestRow("1.json", dev.Record{PID: 1}, true, nil, false, nil)
	none := devTestRow("2.json", dev.Record{PID: 2}, true, []int{}, true, nil)
	if got := unknown.portsCell(); got != "?" {
		t.Errorf("unknown ports = %q, want ?", got)
	}
	if got := none.portsCell(); got != "-" {
		t.Errorf("no ports = %q, want -", got)
	}
}

// TestDevFleetPreviewNamesThePane proves the preview is the selected run's
// screen under a header naming the pane and its lock verdict.
func TestDevFleetPreviewNamesThePane(t *testing.T) {
	s := &devTestSession{text: "listening on :8080\nready"}
	m := newDevFleetModel("/state", s)
	m.rows = []devFleetRow{devTestRow("7.json", dev.Record{
		PID: 7, Repo: "/r", Command: "go run .", Pane: "w1p9",
	}, true, nil, true, nil)}
	m.setPreview(devFleetRead(s, m.rows, "7.json"))
	m.width, m.height = 120, 30

	text := tui.StripStyles(m.View())
	for _, want := range []string{"pane w1p9 · live", "listening on :8080", "ready", "go run ."} {
		if !strings.Contains(text, want) {
			t.Errorf("the frame does not carry %q:\n%s", want, text)
		}
	}
	if len(s.read) != 1 || s.read[0] != "w1p9" {
		t.Fatalf("the preview read %v, want one read of w1p9", s.read)
	}
}

// TestDevFleetPreviewErrorBesideTheList proves a read that fails prints under
// the header and never hides the rows: a dead run must not read as no run.
func TestDevFleetPreviewErrorBesideTheList(t *testing.T) {
	s := &devTestSession{err: errors.New("pane w1p9 is gone")}
	m := newDevFleetModel("/state", s)
	m.rows = []devFleetRow{devTestRow("7.json", dev.Record{
		PID: 7, Repo: "/r", Command: "go run .", Pane: "w1p9",
	}, true, nil, true, nil)}
	m.setPreview(devFleetRead(s, m.rows, "7.json"))
	m.width, m.height = 120, 30

	text := tui.StripStyles(m.View())
	for _, want := range []string{"! pane w1p9 is gone", "go run .", "LIVE 1"} {
		if !strings.Contains(text, want) {
			t.Errorf("the frame does not carry %q:\n%s", want, text)
		}
	}
}

// TestDevFleetWithoutASessionStillPaintsRows proves the rows are the view's
// answer: with no session the preview says so and every record still prints.
func TestDevFleetWithoutASessionStillPaintsRows(t *testing.T) {
	m := newDevFleetModel("/state", nil)
	m.rows = []devFleetRow{devTestRow("7.json", dev.Record{
		PID: 7, Repo: "/r", Command: "go run .", Pane: "w1p9",
	}, true, nil, true, nil)}
	m.setPreview(devFleetRead(nil, m.rows, "7.json"))
	m.width, m.height = 120, 30

	text := tui.StripStyles(m.View())
	for _, want := range []string{"go run .", "no session: the pane cannot be read", "LIVE 1"} {
		if !strings.Contains(text, want) {
			t.Errorf("the frame does not carry %q:\n%s", want, text)
		}
	}
}

// TestDevFleetDetailCard proves enter opens a card carrying every field the
// record holds and the preview under them, and esc closes it without quitting.
func TestDevFleetDetailCard(t *testing.T) {
	s := &devTestSession{text: "ready to serve"}
	m := newDevFleetModel("/state", s)
	m.rows = []devFleetRow{devTestRow("42.json", dev.Record{
		PID: 42, Repo: "/home/b/proj", Worktree: "/home/b/proj.wt",
		Branch: "lane/w1", Cwd: "/home/b/proj.wt", Command: "go run .",
		Argv: []string{"go", "run", "."}, Started: devTestTime(5),
		Session: "main", Pane: "w1p9",
	}, true, []int{8080}, true, nil)}
	m.setPreview(devFleetRead(s, m.rows, "42.json"))
	m.width, m.height = 200, 40

	m.key(tui.Key{Name: "enter"})
	if m.overlay != "detail" {
		t.Fatalf("enter left the overlay at %q, want detail", m.overlay)
	}
	text := tui.StripStyles(m.View())
	for _, want := range []string{
		"42.json", "pid", "42", "repo", "proj.wt", "lane/w1",
		"go run .", "w1p9", "8080", "PREVIEW", "ready to serve",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the card does not carry %q:\n%s", want, text)
		}
	}

	m.key(tui.Key{Name: "esc"})
	if m.overlay != "" {
		t.Fatalf("esc left the overlay at %q, want it closed", m.overlay)
	}
	if len(m.key(tui.Key{Name: "q"})) == 0 || !m.key(tui.Key{Name: "q"})[0].Quit {
		t.Fatal("q does not quit the view")
	}
}

// TestDevFleetKeysWriteNothing proves no key touches the registry: every file
// under the state root is the same after the keyboard walked the view, and the
// focus key is the only one that asks the session for anything.
func TestDevFleetKeysWriteNothing(t *testing.T) {
	root := t.TempDir()
	dir := dev.DirAt(root)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	live := filepath.Join(dir, "4242.json")
	rec := `{"pid":4242,"repo":"/r","command":"go run .","pane":"w1p9"}`
	if err := os.WriteFile(live, []byte(rec), 0o600); err != nil {
		t.Fatal(err)
	}
	broken := filepath.Join(dir, "4243.json")
	if err := os.WriteFile(broken, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	before := devTestTree(t, root)

	s := &devTestSession{text: "screen"}
	var out strings.Builder
	m := newDevFleetModel(root, s)
	m.out = &out
	m.width, m.height = 120, 30
	m.load()
	if len(m.rows) != 2 {
		t.Fatalf("the load read %d rows, want the two files", len(m.rows))
	}

	keys := []tui.Key{
		{Name: "j"}, {Name: "k"}, {Name: "g"}, {Name: "G"}, {Name: "home"},
		{Name: "end"}, {Name: "enter"}, {Name: "esc"}, {Name: "d"},
		{Name: "esc"}, {Name: " "}, {Name: "j"}, {Name: " "}, {Name: "c"},
		// The live row is the first one: the cursor has to be on a run with a
		// pane for the focus action to ask for anything. The copy comes last,
		// so its notice is the one the footer still carries.
		{Name: "g"}, {Name: " "}, {Name: "f"}, {Name: "esc"},
		{Name: " "}, {Name: "c"},
	}
	// The copy is the one key that writes: it must reach the writer the view
	// was handed, never the process's stdout a read command does not own.
	written := testutil.CaptureStdout(t, func() {
		for _, k := range keys {
			for _, cmd := range m.key(k) {
				if cmd.Read != nil {
					m.apply(cmd.Read())
				}
			}
		}
	})

	after := devTestTree(t, root)
	if strings.Join(before, "\n") != strings.Join(after, "\n") {
		t.Fatalf("the keys wrote to the registry:\nbefore:\n%s\nafter:\n%s",
			strings.Join(before, "\n"), strings.Join(after, "\n"))
	}
	if len(s.focused) != 1 || s.focused[0] != "w1p9" {
		t.Fatalf("focus asked = %v, want one focus of w1p9", s.focused)
	}
	if !strings.Contains(m.notice, "asked the terminal to copy w1p9") {
		t.Fatalf("copy notice = %q, want the pane id it asked to copy", m.notice)
	}
	// OSC 52, "w1p9" base64: the copy is an ask to the terminal, not a file
	// the view wrote.
	if !strings.Contains(out.String(), "\x1b]52;c;dzFwOQ==") {
		t.Fatalf("the copy wrote %q, want the OSC 52 sequence", out.String())
	}
	if written != "" {
		t.Fatalf("a key wrote the process's stdout: %q", written)
	}
}

// devTestTree lists every file under root with its mode and content, sorted, so
// a write changes the line it produced.
func devTestTree(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		line := p + " " + info.Mode().String()
		if !d.IsDir() {
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			line += " " + string(b)
		}
		out = append(out, line)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(out)
	return out
}
