package dev

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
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
	want := []string{"pid", "repo", "worktree", "branch", "cwd", "command", "argv", "started", "session", "pane"}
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

func mustJSON(t *testing.T, rec Record) []byte {
	t.Helper()
	data, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
