package cli

import (
	"encoding/json"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"dm/internal/dev"
	"dm/internal/paths"
	"dm/internal/testutil"
	"dm/internal/wire"
)

// TestDevWithNoSubcommandPrintsTheList proves dm dev prints the group's
// subcommands instead of starting a command or dumping flags.
func TestDevWithNoSubcommandPrintsTheList(t *testing.T) {
	out := testutil.CaptureStdout(t, func() {
		if err := Run([]string{"dev"}); err != nil {
			t.Fatalf("dm dev: %v", err)
		}
	})
	for _, want := range []string{"dm dev ls", "dm dev port", "dm dev rm"} {
		if !strings.Contains(out, want) {
			t.Errorf("dm dev does not name %q", want)
		}
	}
}

// TestDevHelpPrintsTheList proves every help spelling of the group prints the
// same list the bare verb does.
func TestDevHelpPrintsTheList(t *testing.T) {
	for _, arg := range []string{"-h", "--help", "help"} {
		out := testutil.CaptureStdout(t, func() {
			if err := Run([]string{"dev", arg}); err != nil {
				t.Fatalf("dm dev %s: %v", arg, err)
			}
		})
		if !strings.Contains(out, "dm dev ls") {
			t.Errorf("dm dev %s does not name the subverbs", arg)
		}
	}
}

// TestDevRunsTheCommandVerbatim proves a command's own flags never reach dm's
// flag parser: the words after the command arrive unchanged.
func TestDevRunsTheCommandVerbatim(t *testing.T) {
	t.Setenv("DM_STATE", t.TempDir())
	out := testutil.CaptureStdout(t, func() {
		if err := Run([]string{"dev", "sh", "-c", `printf '%s\n' "$@"`, "sh", "-a", "-v"}); err != nil {
			t.Fatalf("dm dev sh: %v", err)
		}
	})
	if got := strings.TrimSpace(out); got != "-a\n-v" {
		t.Fatalf("dm dev sh printed %q, want the command's own flags intact", got)
	}
}

// TestDevEscapeRunsASubverbWordAsCommand proves -- strips the escape, so a
// command whose first word is a subverb still runs as the command.
func TestDevEscapeRunsASubverbWordAsCommand(t *testing.T) {
	t.Setenv("DM_STATE", t.TempDir())
	out := testutil.CaptureStdout(t, func() {
		if err := Run([]string{"dev", "--", "sh", "-c", "echo escaped"}); err != nil {
			t.Fatalf("dm dev -- sh: %v", err)
		}
	})
	if strings.TrimSpace(out) != "escaped" {
		t.Fatalf("dm dev -- sh printed %q, want the command's output", out)
	}
}

// TestDevFailedStartIsAnError proves a command that cannot be found fails
// before a record is written, so a typo leaves nothing in the registry.
func TestDevFailedStartIsAnError(t *testing.T) {
	root := t.TempDir()
	t.Setenv("DM_STATE", root)
	err := Run([]string{"dev", "no-such-command-anywhere"})
	if err == nil {
		t.Fatal("dm dev with a missing command was accepted")
	}
	if _, statErr := os.Stat(dev.DirAt(root)); statErr == nil {
		entries, _ := os.ReadDir(dev.DirAt(root))
		if len(entries) != 0 {
			t.Fatalf("a failed start left %d record(s)", len(entries))
		}
	}
}

// TestDevCommandExitCode proves the command's exit code leaves through
// os.Exit: a helper child runs the group, so the code reaches the parent
// process instead of ending the test.
func TestDevCommandExitCode(t *testing.T) {
	if os.Getenv("DM_TEST_DEV_EXIT") != "" {
		_ = Run([]string{"dev", "sh", "-c", "exit 7"})
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=TestDevCommandExitCode")
	cmd.Env = append(os.Environ(), "DM_TEST_DEV_EXIT=1", "DM_STATE="+t.TempDir())
	err := cmd.Run()
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		t.Fatalf("dm dev sh -c 'exit 7' = %v, want an exit code", err)
	}
	if got := exitErr.ExitCode(); got != 7 {
		t.Fatalf("dm dev exited %d, want the command's 7", got)
	}
}

// TestDevPortValidatesTheNumber proves the port is checked before any socket
// evidence is read.
func TestDevPortValidatesTheNumber(t *testing.T) {
	for _, arg := range []string{"0", "65536", "nope"} {
		err := Run([]string{"dev", "port", arg})
		if err == nil || !strings.Contains(err.Error(), "1..65535") {
			t.Errorf("dm dev port %s = %v, want a range refusal", arg, err)
		}
	}
	if err := Run([]string{"dev", "port"}); err == nil || !strings.Contains(err.Error(), "needs a port") {
		t.Errorf("dm dev port without a number = %v, want a refusal", err)
	}
}

// TestDevRmRequiresStale proves rm never runs without --stale: a live record
// must not be dropped by a bare rm.
func TestDevRmRequiresStale(t *testing.T) {
	t.Setenv("DM_STATE", t.TempDir())
	err := Run([]string{"dev", "rm"})
	if err == nil || !strings.Contains(err.Error(), "--stale") {
		t.Fatalf("dm dev rm = %v, want a --stale refusal", err)
	}
}

// TestDevLsEmptyPrintsAHeader proves ls with no records prints the table
// header and exits 0.
func TestDevLsEmptyPrintsAHeader(t *testing.T) {
	t.Setenv("DM_STATE", t.TempDir())
	out := testutil.CaptureStdout(t, func() {
		if err := Run([]string{"dev", "ls"}); err != nil {
			t.Fatalf("dm dev ls: %v", err)
		}
	})
	for _, want := range []string{"PID", "LIVE", "PORTS", "REPO", "WORKTREE", "BRANCH", "COMMAND"} {
		if !strings.Contains(out, want) {
			t.Errorf("dm dev ls does not carry the %q column", want)
		}
	}
}

// TestDevListingJSONDistinguishesUnknownFromNone proves the one distinction the
// JSON makes: a platform that cannot answer prints null, a run that holds no
// listening socket prints [].
func TestDevListingJSONDistinguishesUnknownFromNone(t *testing.T) {
	for _, tc := range []struct {
		name  string
		known bool
		ports []int
		want  string
	}{
		{"unknown", false, nil, `"ports":null`},
		{"none", true, []int{}, `"ports":[]`},
		{"held", true, []int{8080}, `"ports":[8080]`},
	} {
		out := testutil.CaptureStdout(t, func() {
			if err := printDevListingsJSON([]devListing{{entry: dev.Entry{Record: dev.Record{PID: 1}}, known: tc.known, ports: tc.ports}}); err != nil {
				t.Fatalf("print JSON: %v", err)
			}
		})
		if !strings.Contains(out, tc.want) {
			t.Errorf("%s ports printed %q, want %q", tc.name, out, tc.want)
		}
	}
}

// TestDevLsSortsByRepoThenStart proves the table order: repo first, start time
// within one repo.
func TestDevLsSortsByRepoThenStart(t *testing.T) {
	root := t.TempDir()
	t.Setenv("DM_STATE", root)
	dir := dev.DirAt(root)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 12, 7, 19, 40, 0, 0, time.UTC)
	for name, rec := range map[string]dev.Record{
		"1001.json": {PID: 1001, Repo: "/b", Command: "second", Started: start},
		"1002.json": {PID: 1002, Repo: "/a", Command: "first", Started: start.Add(time.Minute)},
		"1003.json": {PID: 1003, Repo: "/a", Command: "early", Started: start},
	} {
		b, err := json.Marshal(rec)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	out := testutil.CaptureStdout(t, func() {
		if err := Run([]string{"dev", "ls"}); err != nil {
			t.Fatalf("dm dev ls: %v", err)
		}
	})
	early := strings.Index(out, "early")
	middle := strings.Index(out, "first")
	last := strings.Index(out, "second")
	if early < 0 || middle < 0 || last < 0 || early >= middle || middle >= last {
		t.Fatalf("dm dev ls order is not repo then start:\n%s", out)
	}
}

// TestDevLsSortsLiveBeforeStale proves the table's two bands: a live row leads
// even when its repo sorts last, and the stale rows keep repo then start.
func TestDevLsSortsLiveBeforeStale(t *testing.T) {
	root := t.TempDir()
	t.Setenv("DM_STATE", root)
	start := time.Date(2026, 12, 7, 19, 40, 0, 0, time.UTC)
	lk, err := dev.Create(root, "2001.json", dev.Record{PID: 2001, Repo: "/z", Command: "live-run", Started: start})
	if err != nil {
		t.Fatalf("create the live record: %v", err)
	}
	defer func() { _ = lk.Release() }()
	defer func() { _ = dev.Remove(root, "2001.json") }()
	dir := dev.DirAt(root)
	for name, rec := range map[string]dev.Record{
		"3001.json": {PID: 3001, Repo: "/a", Command: "alpha-run", Started: start.Add(time.Minute)},
		"3002.json": {PID: 3002, Repo: "/a", Command: "beta-run", Started: start},
	} {
		b, err := json.Marshal(rec)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	out := testutil.CaptureStdout(t, func() {
		if err := Run([]string{"dev", "ls"}); err != nil {
			t.Fatalf("dm dev ls: %v", err)
		}
	})
	live := strings.Index(out, "live-run")
	early := strings.Index(out, "beta-run")
	late := strings.Index(out, "alpha-run")
	if live < 0 || early < 0 || late < 0 || live >= early || early >= late {
		t.Fatalf("dm dev ls order is not live then stale, repo then start:\n%s", out)
	}
}

// TestDevShelfRefusesOutsideAPane proves the shelf is a session surface: with
// no session or no pane there is nowhere to put the pane, and the refusal says
// which two names it needs.
func TestDevShelfRefusesOutsideAPane(t *testing.T) {
	for _, tc := range []struct{ session, pane string }{
		{"", "w1p1"},
		{"main", ""},
		{"", ""},
	} {
		t.Setenv("DM_SESSION", tc.session)
		t.Setenv("DM_PANE", tc.pane)
		err := Run([]string{"dev", "--shelf", "sleep", "1"})
		if err == nil || !strings.Contains(err.Error(), "DM_SESSION and DM_PANE") {
			t.Fatalf("dm dev --shelf with session %q and pane %q = %v, want the surface refusal", tc.session, tc.pane, err)
		}
	}
}

// TestDevShelfNeedsACommand proves the flag alone is an error: an empty pane
// would run nothing.
func TestDevShelfNeedsACommand(t *testing.T) {
	t.Setenv("DM_SESSION", "main")
	t.Setenv("DM_PANE", "w1p1")
	err := Run([]string{"dev", "--shelf"})
	if err == nil || !strings.Contains(err.Error(), "needs a command") {
		t.Fatalf("dm dev --shelf with no command = %v, want the refusal", err)
	}
}

// TestDevShelfSendsOneSplitRequest proves the verb is one split request: the
// caller's pane, the shelf and no-focus marks, no cwd, and an argv that runs
// this same binary under dm dev. The pane id answer prints bare, the way dm
// split prints it. An explicit -- lets a command word be --shelf itself.
func TestDevShelfSendsOneSplitRequest(t *testing.T) {
	t.Setenv("DM_SESSION", "main")
	t.Setenv("DM_PANE", "w1p2")
	var got wire.Msg
	startFakeServer(t, "main", func(_ net.Conn, req wire.Msg) (wire.Msg, bool) {
		got = req
		return wire.Msg{OK: true, Res: json.RawMessage(`{"pane":"w1p9"}`)}, true
	})
	out := captureStdout(t, func() {
		if err := Run([]string{"dev", "--shelf", "--", "--shelf"}); err != nil {
			t.Fatalf("dm dev --shelf -- --shelf: %v", err)
		}
	})
	if strings.TrimSpace(out) != "w1p9" {
		t.Fatalf("dm dev --shelf printed %q, want the pane id bare", out)
	}
	if got.Action != "split" || got.Target != "w1p2" || !got.Shelf || !got.NoFocus {
		t.Fatalf("dm dev --shelf sent %+v, want a shelf split of the caller's pane", got)
	}
	if got.Cwd != "" {
		t.Fatalf("dm dev --shelf sent cwd %q, want the pane's own folder", got.Cwd)
	}
	// The pane carries the folder and the command, so the shelf chip and the
	// rail row say which run it is instead of the pane id.
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if want := paths.FolderName(cwd) + ": --shelf"; got.Name != want {
		t.Fatalf("dm dev --shelf sent name %q, want %q", got.Name, want)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	want := []string{exe, "dev", "--shelf"}
	if len(got.Argv) != len(want) {
		t.Fatalf("argv = %v, want %v", got.Argv, want)
	}
	for i := range want {
		if got.Argv[i] != want[i] {
			t.Fatalf("argv = %v, want %v", got.Argv, want)
		}
	}
}

// TestDevPaneNameTruncatesOnARuneBoundary proves a long command reaches the
// server inside the name cap: the cut lands between runes, so the name stays
// valid UTF-8 and the split is never refused for a command that runs.
func TestDevPaneNameTruncatesOnARuneBoundary(t *testing.T) {
	args := make([]string, 50)
	for i := range args {
		args[i] = "\u20ac"
	}
	got := devPaneName("/b/dm.worktrees/dev-view-w1", args)
	if len(got) > maxDevPaneName {
		t.Fatalf("name is %d bytes, cap is %d", len(got), maxDevPaneName)
	}
	if !utf8.ValidString(got) {
		t.Fatalf("name %q is not valid UTF-8: the cut split a rune", got)
	}
	if !strings.HasPrefix(got, "dev-view-w1: ") {
		t.Fatalf("name %q does not lead with the folder", got)
	}
}

// TestDevPaneNameLeavesNoTrailingColon proves a name cut just after the folder's
// colon drops it, so the label reads as a folder, not as a command that lost its
// text.
func TestDevPaneNameLeavesNoTrailingColon(t *testing.T) {
	got := devPaneName("/"+strings.Repeat("a", maxDevPaneName-1), nil)
	if len(got) > maxDevPaneName {
		t.Fatalf("name is %d bytes, cap is %d", len(got), maxDevPaneName)
	}
	if strings.HasSuffix(got, ":") {
		t.Fatalf("name %q ends with the folder's colon", got)
	}
	if got != strings.Repeat("a", maxDevPaneName-1) {
		t.Fatalf("name = %q, want the folder alone", got)
	}
}

// TestDevFleetOncePrintsTheRegistry proves the dispatch reaches the view with
// --once and that it prints one plain frame: the run's command and repo, and
// the preview line the missing session leaves beside the rows.
func TestDevFleetOncePrintsTheRegistry(t *testing.T) {
	root := t.TempDir()
	t.Setenv("DM_STATE", root)
	t.Setenv("DM_SESSION", "main")
	dir := dev.DirAt(root)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	rec, err := json.Marshal(dev.Record{PID: 4242, Repo: "/r/proj", Command: "go run .", Pane: "w1p9"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "4242.json"), rec, 0o600); err != nil {
		t.Fatal(err)
	}
	// No server answers, so the preview read fails. The rows are the view's
	// answer and they still print; the error stands beside them.
	out := testutil.CaptureStdout(t, func() {
		if err := Run([]string{"dev", "fleet", "--once"}); err != nil {
			t.Fatalf("dm dev fleet --once: %v", err)
		}
	})
	for _, want := range []string{"dm dev fleet", "go run .", "proj", "4242", "pane w1p9"} {
		if !strings.Contains(out, want) {
			t.Errorf("dm dev fleet --once does not carry %q:\n%s", want, out)
		}
	}
	if !strings.Contains(out, "PREVIEW pane w1p9") {
		t.Errorf("dm dev fleet --once does not head the preview with the pane:\n%s", out)
	}
	if !strings.Contains(out, "! ") {
		t.Errorf("dm dev fleet --once does not print the preview's error beside the rows:\n%s", out)
	}
	if strings.Contains(out, "\x1b[") {
		t.Errorf("the one-shot frame carries escapes:\n%q", out)
	}
}

// TestDevFleetHelpCarriesItsRowFlags proves the fleet row is its help: -h lists
// the flags the view reads, with the row's summaries.
func TestDevFleetHelpCarriesItsRowFlags(t *testing.T) {
	text := usageOf(t, parseVerb(t, "dev fleet"))
	for _, want := range []string{"--interval D", "how often to re-read the registry", "--once", "print one frame and exit"} {
		if !strings.Contains(text, want) {
			t.Errorf("dm dev fleet -h does not carry %q:\n%s", want, text)
		}
	}
}

// TestDevFleetRefusesASurplusArgument proves an argument its row does not take
// is refused, the way every other verb refuses one.
func TestDevFleetRefusesASurplusArgument(t *testing.T) {
	t.Setenv("DM_STATE", t.TempDir())
	t.Setenv("DM_SESSION", "main")
	err := Run([]string{"dev", "fleet", "--once", "extra"})
	if err == nil || !strings.Contains(err.Error(), `unexpected argument "extra"`) {
		t.Fatalf("dm dev fleet --once extra = %v, want the surplus refusal", err)
	}
}

// TestDevFleetWithNoTerminalPrintsOneFrame proves a pipe gets one frame and the
// verb exits, the way dm plan fleet does: the loop needs a terminal.
func TestDevFleetWithNoTerminalPrintsOneFrame(t *testing.T) {
	root := t.TempDir()
	t.Setenv("DM_STATE", root)
	t.Setenv("DM_SESSION", "main")
	out := testutil.CaptureStdout(t, func() {
		if err := Run([]string{"dev", "fleet", "--interval", "5s"}); err != nil {
			t.Fatalf("dm dev fleet --interval: %v", err)
		}
	})
	if !strings.Contains(out, "dm dev fleet") {
		t.Fatalf("dm dev fleet --interval printed no frame:\n%s", out)
	}
}
