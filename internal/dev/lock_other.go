//go:build !unix

package dev

// Lock is the exclusive claim on one record file. This platform has no file
// locks, so the type exists only to keep the callers compiling.
type Lock struct{}

// claim refuses: without a lock the registry has no liveness signal, and a
// record whose owner cannot be told from a dead process is a lie.
func claim(path string) (*Lock, error) { return nil, ErrUnsupported }

// held refuses for the same reason.
func held(path string) (bool, error) { return false, ErrUnsupported }

// ours reports false: no lock was taken to still own.
func (l *Lock) ours() bool { return false }

// write refuses: no lock, no record.
func (l *Lock) write(rec Record) error { return ErrUnsupported }

// Update refuses: no lock, no record.
func (l *Lock) Update(rec Record) error { return ErrUnsupported }

// Release drops a lock this platform never takes.
func (l *Lock) Release() error { return nil }
