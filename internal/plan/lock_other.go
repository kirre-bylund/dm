//go:build !unix

package plan

import (
	"errors"
	"path/filepath"
)

// A wasm build has no second process to lock against, so the lock type exists
// only to keep the shared callers compiling. Taking one is an explicit refusal
// rather than a silent no-op: a run that cannot be protected must not write.

// LockPath is the lock that protects one state file.
func LockPath(statePath string) string {
	return filepath.Join(filepath.Dir(statePath), "state.lock")
}

// HeldError is a refusal: another run owns this encounter.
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
type Lock struct{}

// Acquire refuses on this platform: there is no flock, so there is no way to
// prove this run is the only writer.
func Acquire(statePath, verb string) (*Lock, error) {
	return nil, errors.New("encounter locks are not supported on this platform")
}

// Release drops a lock this platform never takes.
func (l *Lock) Release() error { return nil }
