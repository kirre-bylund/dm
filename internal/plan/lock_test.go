//go:build unix

package plan

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func lockFixture(t *testing.T) string {
	t.Helper()
	statePath := filepath.Join(t.TempDir(), ".dungeon", "state.json")
	if err := os.MkdirAll(filepath.Dir(statePath), 0o755); err != nil {
		t.Fatal(err)
	}
	return statePath
}

// TestAcquireRefusesASecondWriter proves the encounter has one writer: a second
// claim is refused at once and names the run that holds it.
func TestAcquireRefusesASecondWriter(t *testing.T) {
	statePath := lockFixture(t)
	first, err := Acquire(statePath, "next")
	if err != nil {
		t.Fatalf("first acquire: %v", err)
	}
	defer func() { _ = first.Release() }()

	_, err = Acquire(statePath, "set")
	if err == nil {
		t.Fatal("a second writer took the lock")
	}
	var held *HeldError
	if !errors.As(err, &held) {
		t.Fatalf("refusal is %T, want *HeldError", err)
	}
	for _, want := range []string{"another run holds", "next"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("refusal %q does not carry %q", err, want)
		}
	}
}

// TestReleaseFreesTheEncounter proves a run that stops leaves the encounter
// writable, and that the file stays where the next run expects it.
func TestReleaseFreesTheEncounter(t *testing.T) {
	statePath := lockFixture(t)
	first, err := Acquire(statePath, "next")
	if err != nil {
		t.Fatal(err)
	}
	if err := first.Release(); err != nil {
		t.Fatal(err)
	}
	second, err := Acquire(statePath, "land")
	if err != nil {
		t.Fatalf("a released lock is still held: %v", err)
	}
	if err := second.Release(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(LockPath(statePath)); err != nil {
		t.Fatalf("the lock file went with the release: %v", err)
	}
}

// TestLockBodyEmptiesOnRelease proves a refusal after a clean stop names no
// holder: the line is the holder's, and a released lock has none.
func TestLockBodyEmptiesOnRelease(t *testing.T) {
	statePath := lockFixture(t)
	held, err := Acquire(statePath, "next")
	if err != nil {
		t.Fatal(err)
	}
	if err := held.Release(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(LockPath(statePath))
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(data)) != "" {
		t.Fatalf("a released lock still carries %q", data)
	}
}
