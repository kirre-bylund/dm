package dev

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// sampleRecord is a full record: every field set, so a missing field in the
// JSON stands out.
func sampleRecord() Record {
	return Record{
		PID:      4123,
		Repo:     "/repo",
		Worktree: "/repo.worktrees/api",
		Branch:   "api/w1",
		Cwd:      "/repo.worktrees/api",
		Command:  "go run .",
		Argv:     []string{"go", "run", "."},
		Started:  time.Date(2026, 12, 7, 19, 40, 0, 0, time.UTC),
		Session:  "main",
		Pane:     "w9p2",
	}
}

func TestCreateListAndRemove(t *testing.T) {
	root := t.TempDir()
	lk, err := Create(root, "100.json", sampleRecord())
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	entries, err := List(root)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("list returned %d entries, want 1", len(entries))
	}
	if !entries[0].Live {
		t.Fatal("the record reads stale while its holder is alive")
	}
	if entries[0].PID != 4123 {
		t.Fatalf("pid = %d, want 4123", entries[0].PID)
	}
	if err := Remove(root, "100.json"); !errors.Is(err, ErrLive) {
		t.Fatalf("remove of a live record: %v, want ErrLive", err)
	}
	if err := lk.Release(); err != nil {
		t.Fatalf("release: %v", err)
	}
	entries, err = List(root)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(entries) != 1 || entries[0].Live {
		t.Fatalf("after release: %+v, want one stale entry", entries)
	}
	if err := Remove(root, "100.json"); err != nil {
		t.Fatalf("remove of a stale record: %v", err)
	}
	if entries, err = List(root); err != nil || len(entries) != 0 {
		t.Fatalf("after remove: %v, %+v", err, entries)
	}
	if err := Remove(root, "100.json"); err != nil {
		t.Fatalf("remove of a missing record: %v, want nil", err)
	}
}

func TestCreateWritesEveryFieldAt0600(t *testing.T) {
	root := t.TempDir()
	// A record with every string empty still writes every key: no field is
	// skipped, so a reader never guesses.
	lk, err := Create(root, "7.json", Record{PID: 0})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	defer func() { _ = lk.Release() }()
	path := filepath.Join(DirAt(root), "7.json")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Fatalf("mode = %o, want 600", mode)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(data, &keys); err != nil {
		t.Fatal(err)
	}
	want := []string{"pid", "repo", "worktree", "branch", "cwd", "command", "argv", "started", "session", "pane", "task"}
	if len(keys) != len(want) {
		t.Fatalf("record has %d keys (%v), want %d", len(keys), keys, len(want))
	}
	for _, key := range want {
		if _, ok := keys[key]; !ok {
			t.Errorf("record has no %q key", key)
		}
	}
	for _, key := range []string{"live", "ports"} {
		if _, ok := keys[key]; ok {
			t.Errorf("record stores %q: evidence belongs to the reader", key)
		}
	}
}

func TestCreateRefusesAHeldName(t *testing.T) {
	root := t.TempDir()
	lk, err := Create(root, "100.json", sampleRecord())
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	defer func() { _ = lk.Release() }()
	if _, err := Create(root, "100.json", sampleRecord()); !errors.Is(err, ErrLive) {
		t.Fatalf("second create: %v, want ErrLive", err)
	}
}

func TestCreateReusesAStaleFile(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(DirAt(root), 0o700); err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(DirAt(root), "100.json")
	if err := os.WriteFile(stale, []byte(`{"pid":1,"repo":"/old"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	lk, err := Create(root, "100.json", sampleRecord())
	if err != nil {
		t.Fatalf("create over a stale file: %v", err)
	}
	defer func() { _ = lk.Release() }()
	entries, err := List(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Repo != "/repo" || !entries[0].Live {
		t.Fatalf("entries = %+v, want the new live record", entries)
	}
}

func TestCreateRejectsANameOutsideTheRegistry(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"", "100", "../100.json", "sub/100.json"} {
		if _, err := Create(root, name, sampleRecord()); err == nil {
			t.Errorf("create accepted the name %q", name)
		}
	}
}

func TestListWritesNothing(t *testing.T) {
	root := t.TempDir()
	entries, err := List(root)
	if err != nil {
		t.Fatalf("list of a missing registry: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("list returned %d entries", len(entries))
	}
	if _, err := os.Stat(DirAt(root)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("list created %s: %v", DirAt(root), err)
	}
}

func TestListNamesAMalformedFile(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(DirAt(root), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(DirAt(root), "5.json"), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	entries, err := List(root)
	if err != nil {
		t.Fatalf("a malformed file must not fail the listing: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("list returned %d entries, want 1", len(entries))
	}
	if entries[0].Err == nil {
		t.Fatal("the malformed file was not named")
	}
	if entries[0].Name != "5.json" {
		t.Fatalf("name = %q, want 5.json", entries[0].Name)
	}
	dropped, err := Prune(root)
	if err != nil {
		t.Fatalf("prune: %v", err)
	}
	if len(dropped) != 1 || dropped[0].Name != "5.json" {
		t.Fatalf("prune dropped %+v, want the malformed file", dropped)
	}
}

func TestPruneKeepsTheLiveRecord(t *testing.T) {
	root := t.TempDir()
	lk, err := Create(root, "100.json", sampleRecord())
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	defer func() { _ = lk.Release() }()
	stale := sampleRecord()
	stale.PID = 999
	if err := os.WriteFile(filepath.Join(DirAt(root), "200.json"), mustJSON(t, stale), 0o600); err != nil {
		t.Fatal(err)
	}
	dropped, err := Prune(root)
	if err != nil {
		t.Fatalf("prune: %v", err)
	}
	if len(dropped) != 1 || dropped[0].Name != "200.json" || dropped[0].PID != 999 {
		t.Fatalf("prune dropped %+v, want only 200.json", dropped)
	}
	entries, err := List(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name != "100.json" || !entries[0].Live {
		t.Fatalf("after prune: %+v, want the live record only", entries)
	}
}

// staleRecord writes a record file with no lock on it and returns its path. It
// is the file a probe and Create contend for.
func staleRecord(t *testing.T, root, name string) string {
	t.Helper()
	if err := os.MkdirAll(DirAt(root), 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(DirAt(root), name)
	if err := os.WriteFile(path, mustJSON(t, sampleRecord()), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// holdShared takes path's shared lock on its own descriptor, which is what a
// reader's probe holds, and returns the release. The descriptor is the test's,
// not the package's, so held answers about a holder it never opened.
func holdShared(t *testing.T, path string) func() {
	t.Helper()
	f, err := os.OpenFile(path, os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		t.Fatalf("flock LOCK_SH: %v", err)
	}
	open := true
	release := func() {
		if !open {
			return
		}
		open = false
		if err := f.Close(); err != nil {
			t.Errorf("release shared lock: %v", err)
		}
	}
	t.Cleanup(release)
	return release
}

// Two readers must coexist: a shared holder is another probe, not a live run.
func TestHeldTreatsASharedHolderAsFree(t *testing.T) {
	root := t.TempDir()
	path := staleRecord(t, root, "100.json")
	holdShared(t, path)
	// A second shared holder proves the two probes never conflict.
	holdShared(t, path)
	live, err := held(path)
	if err != nil {
		t.Fatalf("held: %v", err)
	}
	if live {
		t.Fatal("a shared holder reads as a live run")
	}
	entries, err := List(root)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(entries) != 1 || entries[0].Live {
		t.Fatalf("entries = %+v, want one free record", entries)
	}
}

// The exclusive lock is Create's, and it is the liveness signal.
func TestHeldSeesTheExclusiveHolder(t *testing.T) {
	root := t.TempDir()
	lk, err := Create(root, "100.json", sampleRecord())
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	path := filepath.Join(DirAt(root), "100.json")
	live, err := held(path)
	if err != nil {
		t.Fatalf("held: %v", err)
	}
	if !live {
		t.Fatal("Create's own lock does not read as live")
	}
	if err := lk.Release(); err != nil {
		t.Fatalf("release: %v", err)
	}
	if live, err = held(path); err != nil || live {
		t.Fatalf("after release: %v, %v, want free", live, err)
	}
}

// Create must outlast a probe instead of reporting the probe as a live run.
func TestCreateOutlastsAProbe(t *testing.T) {
	root := t.TempDir()
	path := staleRecord(t, root, "100.json")
	release := holdShared(t, path)
	type result struct {
		lk  *Lock
		err error
	}
	done := make(chan result, 1)
	go func() {
		lk, err := Create(root, "100.json", sampleRecord())
		done <- result{lk, err}
	}()
	// The probe holds the file here, so Create has to be waiting.
	select {
	case res := <-done:
		if res.lk != nil {
			_ = res.lk.Release()
		}
		t.Fatalf("create returned while the probe held the file: %v", res.err)
	case <-time.After(5 * time.Millisecond):
	}
	release()
	select {
	case res := <-done:
		if res.err != nil {
			t.Fatalf("create after the probe released: %v, want success", res.err)
		}
		if err := res.lk.Release(); err != nil {
			t.Fatalf("release: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("create never returned")
	}
	entries, err := List(root)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(entries) != 1 || entries[0].Live || entries[0].Repo != "/repo" {
		t.Fatalf("entries = %+v, want the new free record", entries)
	}
}

func mustJSON(t *testing.T, rec Record) []byte {
	t.Helper()
	data, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
