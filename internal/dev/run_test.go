package dev

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestRunHelper is the supervisor's own process for startSupervisor: it runs
// Run for the argv the environment names and exits with the command's code. It
// skips when there is no work, so the suite never runs it twice.
func TestRunHelper(t *testing.T) {
	raw := os.Getenv("DM_DEV_RUN_ARGS")
	if raw == "" {
		t.Skip("helper: only the supervisor's child process runs it")
	}
	var argv []string
	if err := json.Unmarshal([]byte(raw), &argv); err != nil {
		t.Fatalf("DM_DEV_RUN_ARGS: %v", err)
	}
	code, err := Run(argv, nil)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	os.Exit(code)
}

// supervisor is one dm dev process a test started. Wait belongs to the watcher
// goroutine, so a test reads ProcessState only after done closes.
type supervisor struct {
	cmd  *exec.Cmd
	done chan struct{}
	log  *os.File
}

// startSupervisor starts a supervisor process over argv with its own registry
// under root.
func startSupervisor(t *testing.T, root string, argv ...string) *supervisor {
	t.Helper()
	raw, err := json.Marshal(argv)
	if err != nil {
		t.Fatal(err)
	}
	// The supervisor's output goes to a file, never a pipe: its command
	// inherits the descriptor, and Wait on a pipe waits for the command too.
	log, err := os.CreateTemp(t.TempDir(), "supervisor-*.log")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestRunHelper$")
	cmd.Env = append(withoutEnv(os.Environ(), "DM_STATE", "DM_DEV_RUN_ARGS"),
		"DM_STATE="+root, "DM_DEV_RUN_ARGS="+string(raw))
	cmd.Stdout, cmd.Stderr = log, log
	if err := cmd.Start(); err != nil {
		t.Fatalf("start the supervisor: %v", err)
	}
	s := &supervisor{cmd: cmd, done: make(chan struct{}), log: log}
	go func() {
		_ = cmd.Wait()
		close(s.done)
	}()
	t.Cleanup(func() {
		select {
		case <-s.done:
		case <-time.After(200 * time.Millisecond):
			_ = cmd.Process.Kill()
			<-s.done
		}
		if t.Failed() {
			if output, err := os.ReadFile(log.Name()); err == nil && len(output) > 0 {
				t.Logf("supervisor output:\n%s", output)
			}
		}
		_ = log.Close()
	})
	return s
}

// wait blocks until the supervisor has exited and returns its exit code.
func (s *supervisor) wait(t *testing.T) int {
	t.Helper()
	select {
	case <-s.done:
	case <-time.After(10 * time.Second):
		_ = s.cmd.Process.Kill()
		t.Fatalf("the supervisor did not exit")
	}
	return s.cmd.ProcessState.ExitCode()
}

func TestRunListsALiveRecordWhileTheChildRuns(t *testing.T) {
	root := t.TempDir()
	s := startSupervisor(t, root, "sh", "-c", "sleep 60")
	entries := waitForEntries(t, root, func(es []Entry) bool {
		return len(es) == 1 && es[0].Live && es[0].PID > 0
	})
	rec := entries[0].Record
	if rec.Command != "sh -c sleep 60" {
		t.Fatalf("command = %q, want %q", rec.Command, "sh -c sleep 60")
	}
	if len(rec.Argv) != 3 || rec.Argv[0] != "sh" {
		t.Fatalf("argv = %q, want the command as received", rec.Argv)
	}
	if err := syscall.Kill(rec.PID, 0); err != nil {
		t.Fatalf("the recorded pid %d is not running: %v", rec.PID, err)
	}
	t.Cleanup(func() { _ = syscall.Kill(rec.PID, syscall.SIGKILL) })
	// Kill the supervisor outright: it cannot remove its record, so the file
	// stays and the lock dies with the only process that held it. The command
	// outlives it, which is the stale record this test is about.
	if err := s.cmd.Process.Kill(); err != nil {
		t.Fatalf("kill the supervisor: %v", err)
	}
	if code := s.wait(t); code >= 0 {
		t.Fatalf("exit code of a killed supervisor = %d, want a signal death", code)
	}
	entries = waitForEntries(t, root, func(es []Entry) bool {
		return len(es) == 1 && !es[0].Live
	})
	dropped, err := Prune(root)
	if err != nil {
		t.Fatalf("prune: %v", err)
	}
	if len(dropped) != 1 || dropped[0].Name != entries[0].Name {
		t.Fatalf("prune dropped %+v, want the stale record", dropped)
	}
}

func TestRunRemovesTheRecordAndReturnsTheChildsExitCode(t *testing.T) {
	root := t.TempDir()
	s := startSupervisor(t, root, "sh", "-c", "exit 7")
	if code := s.wait(t); code != 7 {
		t.Fatalf("exit code = %d, want 7", code)
	}
	entries, err := List(root)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("a finished run left %+v, want no record", entries)
	}
}

func TestRunRefusesAnUnknownCommand(t *testing.T) {
	root := t.TempDir()
	t.Setenv("DM_STATE", root)
	code, err := Run([]string{"/nonexistent-dm-dev-command"}, nil)
	if err == nil {
		t.Fatal("Run started a command that does not exist")
	}
	if code != 1 {
		t.Fatalf("code = %d, want 1", code)
	}
	if _, err := os.Stat(DirAt(root)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the refusal wrote the registry: %v", err)
	}
}

func TestRunRefusesAnEmptyArgv(t *testing.T) {
	root := t.TempDir()
	t.Setenv("DM_STATE", root)
	for _, argv := range [][]string{nil, {""}} {
		if code, err := Run(argv, nil); err == nil || code != 1 {
			t.Fatalf("Run(%q) = %d, %v; want 1 and an error", argv, code, err)
		}
	}
}

// waitForEntries polls the registry until cond holds, then returns that
// listing.
func waitForEntries(t *testing.T, root string, cond func([]Entry) bool) []Entry {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		entries, err := List(root)
		if err != nil {
			t.Fatalf("list: %v", err)
		}
		if cond(entries) {
			return entries
		}
		if time.Now().After(deadline) {
			t.Fatalf("the registry never reached the wanted state: %+v", entries)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// withoutEnv drops keys from an environment, so a child sees only the values
// the test gives it.
func withoutEnv(env []string, keys ...string) []string {
	out := make([]string, 0, len(env))
	for _, e := range env {
		drop := false
		for _, key := range keys {
			if strings.HasPrefix(e, key+"=") {
				drop = true
				break
			}
		}
		if !drop {
			out = append(out, e)
		}
	}
	return out
}
