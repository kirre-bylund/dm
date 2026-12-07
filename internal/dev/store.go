package dev

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ErrLive reports a record whose lock another process holds. The run is alive,
// so the file is not stale and must not be deleted.
var ErrLive = errors.New("dev: record is held by a live run")

// ErrUnsupported reports that this platform cannot lock a record file. Without
// the lock there is no liveness signal, and the registry refuses to guess.
var ErrUnsupported = errors.New("dev: record locks are not supported on this platform")

// Entry is one record file as List found it.
type Entry struct {
	// Name is the record's file name in the registry directory.
	Name string
	// Record is the decoded file. It is the zero Record when Err is set.
	Record
	// Live reports that some process holds the file's lock: the run is alive.
	Live bool
	// Err names a file the registry could not use. One broken file must not
	// hide the others, so List reports it and carries on.
	Err error
}

// claimBackoff and claimRetries bound Create's wait on a probe. A probe holds the
// record file's shared lock for microseconds and drops it, so a transient
// ErrLive is a reader's, not a live run's: the record name is the caller's own
// pid, and one pid cannot be live twice. 100 tries of a millisecond outlast any
// probe and still end ErrLive for the caller that really lost the name.
const (
	claimRetries = 100
	claimBackoff = time.Millisecond
)

// claimRecord takes path's exclusive lock, retrying while a probe holds the file
// shared. It reports ErrLive only after the retries run out, so Create can tell
// a probe's microseconds from a live run's lock.
func claimRecord(path string) (*Lock, error) {
	for try := 1; ; try++ {
		lk, err := claim(path)
		if err == nil {
			return lk, nil
		}
		if !errors.Is(err, ErrLive) || try == claimRetries {
			return nil, err
		}
		time.Sleep(claimBackoff)
	}
}

// Create opens the record file called name, takes its lock, writes rec and syncs
// it. The caller holds the lock until it releases it, so the record reads live
// for exactly the run's life.
//
// A stale file at the same path is reused: its dead holder left no lock, and
// overwriting it is the point. A held file is a caller bug, because one pid
// cannot be live twice, so Create waits out a probe's microseconds and then
// reports ErrLive instead of waiting on a live run.
func Create(root, name string, rec Record) (*Lock, error) {
	if !plainName(name) {
		return nil, fmt.Errorf("dev: %q is not a record name", name)
	}
	dir := DirAt(root)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("dev: create %s: %w", dir, err)
	}
	path := filepath.Join(dir, name)
	// Remove unlinks a free record between our open and our lock, so the lock
	// we just took may sit on an inode the directory no longer names: a live
	// record invisible to List. Take the lock again on the file the path names
	// now. A handful of tries is plenty; a path that keeps moving is a bug.
	for attempt := 0; attempt < 4; attempt++ {
		lk, err := claimRecord(path)
		if err != nil {
			return nil, err
		}
		if !lk.ours() {
			_ = lk.Release()
			continue
		}
		if err := lk.write(rec); err != nil {
			_ = lk.Release()
			return nil, fmt.Errorf("dev: write %s: %w", path, err)
		}
		return lk, nil
	}
	return nil, fmt.Errorf("dev: %s moved under the lock four times", path)
}

// List reads every record file in the registry, in file name order. A missing
// registry directory is an empty registry. A file that cannot be read or
// decoded is reported as an Entry with Err set and is otherwise not fatal.
//
// List never writes: it does not create the directory and it takes no lock it
// keeps.
func List(root string) ([]Entry, error) {
	dir := DirAt(root)
	files, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("dev: list %s: %w", dir, err)
	}
	var out []Entry
	for _, f := range files {
		if f.IsDir() || !strings.HasSuffix(f.Name(), ".json") {
			continue
		}
		entry, err := readEntry(dir, f.Name())
		if errors.Is(err, ErrUnsupported) {
			return nil, err
		}
		if errors.Is(err, os.ErrNotExist) {
			// A run removed its record between ReadDir and the read. It is
			// gone, not broken.
			continue
		}
		if err != nil {
			entry.Err = err
		}
		out = append(out, entry)
	}
	return out, nil
}

// readEntry reads one record file and asks whether its lock is held. It returns
// ErrUnsupported alone when the platform cannot answer, so List can refuse the
// whole registry; every other failure belongs to the one file.
func readEntry(dir, name string) (Entry, error) {
	path := filepath.Join(dir, name)
	entry := Entry{Name: name}
	data, err := os.ReadFile(path)
	if err != nil {
		return entry, fmt.Errorf("%s: %w", name, err)
	}
	var rec Record
	if err := json.Unmarshal(data, &rec); err != nil {
		return entry, fmt.Errorf("%s: %w", name, err)
	}
	entry.Record = rec
	live, err := held(path)
	if errors.Is(err, ErrUnsupported) {
		return entry, err
	}
	if err != nil {
		return entry, fmt.Errorf("%s: %w", name, err)
	}
	entry.Live = live
	return entry, nil
}

// Remove deletes the record file called name, but only when no process holds
// its lock. A live record is refused with ErrLive: unlinking a held file leaves
// the holder's lock on an inode no name reaches, and a second run would then
// take the name while the first still runs. A missing file is already gone.
func Remove(root, name string) error {
	if !plainName(name) {
		return fmt.Errorf("dev: %q is not a record name", name)
	}
	path := filepath.Join(DirAt(root), name)
	live, err := held(path)
	if err != nil {
		return fmt.Errorf("dev: remove %s: %w", path, err)
	}
	if live {
		return fmt.Errorf("%w: %s", ErrLive, name)
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("dev: remove %s: %w", path, err)
	}
	return nil
}

// Prune removes every record whose lock is free and returns the entries it
// dropped. A record that goes live between the listing and the removal is kept:
// ErrLive means the run is alive, not that pruning failed.
func Prune(root string) ([]Entry, error) {
	entries, err := List(root)
	if err != nil {
		return nil, err
	}
	var dropped []Entry
	for _, entry := range entries {
		if entry.Live {
			continue
		}
		if err := Remove(root, entry.Name); err != nil {
			if errors.Is(err, ErrLive) {
				continue
			}
			return dropped, err
		}
		dropped = append(dropped, entry)
	}
	return dropped, nil
}

// waitPoll is how often WaitFree looks for a released lock.
const waitPoll = 25 * time.Millisecond

// WaitFree waits until the record called name has no holder, or until timeout.
// A record that is already gone is free: the supervisor removes the file and
// drops the lock in the same breath.
//
// A caller that ended a run uses it to tell a stopped run from a stopped
// process: the lock is the registry's own answer, and the file may outlive the
// process by a moment.
func WaitFree(root, name string, timeout time.Duration) error {
	path := filepath.Join(DirAt(root), name)
	deadline := time.Now().Add(timeout)
	for {
		live, err := held(path)
		if err != nil {
			return fmt.Errorf("dev: wait for %s: %w", path, err)
		}
		if !live {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("dev: %s is still held after %s", name, timeout)
		}
		time.Sleep(waitPoll)
	}
}

// plainName reports whether name is one path component ending in .json, so a
// record cannot be written outside the registry directory.
func plainName(name string) bool {
	return name != "" && filepath.Base(name) == name && strings.HasSuffix(name, ".json")
}
