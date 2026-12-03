//go:build unix

package plan

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// An encounter's state has one writer at a time. A round holds the state in
// memory and saves it after every step, so two writers do not merge: the second
// save silently overwrites the first. flock is the kernel's own answer, and it
// is released when the process dies, so a stale lock cannot outlive the run that
// took it.
//
// Reading takes no lock. dm plan status, view, fleet and export all read while a
// run is writing, and none of them waits.

// LockPath is the lock that protects one state file. It sits beside the state it
// guards, so a clearance that removes the run removes it too.
func LockPath(statePath string) string {
	return filepath.Join(filepath.Dir(statePath), "state.lock")
}

// HeldError is a refusal: another run owns this encounter. Holder is the line
// that run wrote in the lock file, empty when the file could not be read.
type HeldError struct {
	Path   string
	Holder string
}

func (e *HeldError) Error() string {
	if e.Holder == "" {
		return "another run holds " + e.Path
	}
	return "another run holds " + e.Path + ": " + e.Holder
}

// Lock is the exclusive claim on one encounter's state.
type Lock struct {
	f    *os.File
	path string
}

// Acquire takes the encounter's lock without waiting. verb names the command
// that took it, and it is what a refused caller is told.
func Acquire(statePath, verb string) (*Lock, error) {
	path := LockPath(statePath)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, &HeldError{Path: path, Holder: readHolder(path)}
		}
		return nil, fmt.Errorf("lock %s: %w", path, err)
	}
	// The body is for the reader of a refusal, not for the kernel: the lock is
	// the flock, and a body left by a dead run is replaced by this one.
	if err := f.Truncate(0); err == nil {
		if _, err := f.Seek(0, 0); err == nil {
			fmt.Fprintf(f, "%d %s %s\n", os.Getpid(), verb, Now())
		}
	}
	return &Lock{f: f, path: path}, nil
}

// readHolder is the line the holding run wrote, or empty.
func readHolder(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

// Release drops the lock and empties its body. It never unlinks the lock file:
// the file goes with the encounter, and a release that removed it would leave
// another holder's flock on a deleted inode.
func (l *Lock) Release() error {
	if l == nil {
		return nil
	}
	_ = l.f.Truncate(0)
	return l.f.Close()
}
