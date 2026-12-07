package dev

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"dm/internal/paths"
)

// Run runs argv as a child of the calling process and keeps its record for
// exactly the child's life. The child inherits stdin, stdout, stderr and the
// environment. stderr is the child's stderr; os.Stderr stands in when it is nil.
//
// Run is a wrapper, never an exec: it stays the parent so it can hold the
// record's lock, remove the record when the command ends, and return the
// command's exit code. A signalled child yields 128+signal, like a shell. A
// non-zero exit is an answer, not an error: an error means the run never
// started, or the record could not be kept.
//
// Run refuses before it writes: an empty argv or a command exec.LookPath cannot
// find leaves the registry untouched, so a typo leaves nothing behind.
func Run(argv []string, stderr io.Writer) (int, error) {
	if len(argv) == 0 || argv[0] == "" {
		return 1, errors.New("dev: no command to run")
	}
	if _, err := exec.LookPath(argv[0]); err != nil {
		return 1, fmt.Errorf("dev: %w", err)
	}
	cwd, err := os.Getwd()
	if err != nil {
		return 1, fmt.Errorf("dev: cwd: %w", err)
	}
	id := Identify(cwd)
	rec := Record{
		Repo:     id.Repo,
		Worktree: id.Worktree,
		Branch:   id.Branch,
		Cwd:      id.Cwd,
		Command:  strings.Join(argv, " "),
		Argv:     append([]string(nil), argv...),
		Started:  time.Now().UTC(),
		Session:  id.Session,
		Pane:     id.Pane,
	}
	root := paths.StateDir()
	name := RecordName(os.Getpid())
	// The record is locked before the command starts, so the run is listed from
	// its first moment. The command's pid is unknown until Start, and Update
	// fills it: a reader in that window sees pid 0 on a record that is live.
	lk, err := Create(root, name, rec)
	if err != nil {
		return 1, err
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Stdin, cmd.Stdout = os.Stdin, os.Stdout
	cmd.Stderr = stderr
	if cmd.Stderr == nil {
		cmd.Stderr = os.Stderr
	}
	cmd.Env = os.Environ()
	if err := cmd.Start(); err != nil {
		// Create wrote a record, and Start failed. Leave the file for Prune and
		// write nothing more: a record with pid 0 and no lock reads stale.
		_ = lk.Release()
		return 1, fmt.Errorf("dev: start %s: %w", argv[0], err)
	}
	rec.PID = cmd.Process.Pid
	if err := lk.Update(rec); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		_ = lk.Release()
		return 1, err
	}
	stop := watchSignals(cmd)
	waitErr := cmd.Wait()
	stop()
	code := exitCode(waitErr)
	// Remove needs the lock free, so release first. Between the two a Prune may
	// drop the record, and Remove reports that as already gone.
	_ = lk.Release()
	removeErr := Remove(root, name)
	if code < 0 {
		return 1, fmt.Errorf("dev: wait: %w", waitErr)
	}
	if removeErr != nil {
		return code, fmt.Errorf("dev: remove record: %w", removeErr)
	}
	return code, nil
}

// exitCode reads the command's outcome the way a shell reports it: its exit
// status, or 128 plus the signal that ended it. It returns -1 when Wait failed
// for a reason that is not an exit status.
func exitCode(waitErr error) int {
	if waitErr == nil {
		return 0
	}
	var exitErr *exec.ExitError
	if !errors.As(waitErr, &exitErr) {
		return -1
	}
	if code := exitErr.ExitCode(); code >= 0 {
		return code
	}
	return signalledCode(exitErr)
}
