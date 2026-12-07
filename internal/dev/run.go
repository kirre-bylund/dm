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
// task is the declared dev task the run belongs to, and reaches the record so
// `dm dev down` can match this run by name. It is empty for an ad hoc run.
//
// Run is a wrapper, never an exec: it stays the parent so it can hold the
// record's lock, remove the record when the command ends, and return the
// command's exit code. A signalled child yields 128+signal, like a shell. A
// non-zero exit is an answer, not an error: an error means the run never
// started, or the record could not be kept.
//
// Run refuses before it writes: an empty argv or a command exec.LookPath cannot
// find leaves the registry untouched, so a typo leaves nothing behind.
func Run(argv []string, task string, stderr io.Writer) (int, error) {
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
		Task:     task,
	}
	root := paths.StateDir()
	// The prune lines go to the caller's stderr, the stream the command would
	// write them to. os.Stderr stands in when the caller passed nil.
	errOut := stderr
	if errOut == nil {
		errOut = os.Stderr
	}
	// Stale records go before this run's own does: a supervisor that died left
	// a file no lock guards, and the registry must not pile them up. A prune
	// that fails names the failure and the run goes on: the record below
	// belongs to this run, and a stale neighbour is no reason to refuse it.
	dropped, pruneErr := Prune(root)
	for _, e := range dropped {
		fmt.Fprintf(errOut, "dm: dropped stale record %s\n", e.Name)
	}
	if pruneErr != nil {
		fmt.Fprintf(errOut, "dm: prune stale records: %v\n", pruneErr)
	}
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
		// Create wrote a record and Start failed, so the run never began and
		// the record must not outlive the attempt: a pid 0 file with no lock
		// reads stale. Remove needs the lock free, so release first.
		_ = lk.Release()
		startErr := fmt.Errorf("dev: start %s: %w", argv[0], err)
		if rmErr := Remove(root, name); rmErr != nil {
			return 1, fmt.Errorf("%w (the record stays: %v)", startErr, rmErr)
		}
		return 1, startErr
	}
	rec.PID = cmd.Process.Pid
	if err := lk.Update(rec); err != nil {
		// The record cannot name the child, so the run is not kept: kill it,
		// wait for it, then drop the record. Release before Remove, because a
		// held file is never unlinked.
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		_ = lk.Release()
		if rmErr := Remove(root, name); rmErr != nil {
			return 1, fmt.Errorf("%w (the record stays: %v)", err, rmErr)
		}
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
