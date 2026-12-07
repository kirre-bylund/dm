//go:build unix

package dev

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

// Lock is the exclusive claim on one record file. It is the truth about the
// run: a file whose lock is free describes a process that died, whatever the
// file says. The type is deliberately small and separate from the session lock
// in internal/paths, which guards a directory rather than one file's life.
type Lock struct {
	f    *os.File
	path string
	info os.FileInfo
}

// claim opens path, creating it when it is absent, and takes its lock without
// waiting. A held lock is ErrLive: one record name cannot have two live runs.
func claim(path string) (*Lock, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("dev: open %s: %w", path, err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, fmt.Errorf("%w: %s", ErrLive, path)
		}
		return nil, fmt.Errorf("dev: lock %s: %w", path, err)
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("dev: stat %s: %w", path, err)
	}
	return &Lock{f: f, path: path, info: info}, nil
}

// held reports whether a live run holds path's lock. It probes with a shared
// lock: a probe holds the file shared too, and two shared holders coexist, so a
// shared holder means free. The exclusive lock is Create's, so EWOULDBLOCK means
// a live run. A reader therefore never reads another reader as live, and a
// concurrent Create is never blocked by a listing.
//
// It never creates the file, so a listing leaves the registry as it found it. A
// missing file is not held.
func held(path string) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, fmt.Errorf("dev: open %s: %w", path, err)
	}
	defer func() { _ = f.Close() }()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB); err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return true, nil
		}
		return false, fmt.Errorf("dev: probe %s: %w", path, err)
	}
	return false, nil
}

// ours reports whether path still names the file this lock holds. A false
// answer means the record was unlinked or replaced while the caller opened it,
// so the lock guards an inode no name reaches and the caller must retry on the
// file the path names now.
func (l *Lock) ours() bool {
	cur, err := os.Stat(l.path)
	if err != nil {
		return false
	}
	return os.SameFile(l.info, cur)
}

// write replaces the locked file's content with rec and syncs it.
func (l *Lock) write(rec Record) error { return writeRecord(l.f, rec) }

// Update rewrites the locked record in full. The supervisor fills the command's
// pid this way once Start has named it.
func (l *Lock) Update(rec Record) error { return l.write(rec) }

// Release drops the lock without removing the file. The record's removal is
// Remove's job: a release that unlinked would leave a successor's record under
// no lock at all.
func (l *Lock) Release() error {
	if l == nil || l.f == nil {
		return nil
	}
	err := l.f.Close()
	l.f = nil
	return err
}
