package cli

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"dm/internal/dev"
	"dm/internal/testutil"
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
