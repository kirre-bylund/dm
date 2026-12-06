package testutil

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestGitEnvPinsTheGlobalConfig proves the pin: a hostile global config signs
// every commit through a program that fails, and only an environment without
// that setting, the one GitEnv builds, can commit through it.
func TestGitEnvPinsTheGlobalConfig(t *testing.T) {
	repo := t.TempDir()
	git := func(env []string, args ...string) (string, error) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	if out, err := git(GitEnv(), "init", "-q", "-b", "main"); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	if err := os.WriteFile(filepath.Join(repo, "file.txt"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := git(GitEnv(), "add", "file.txt"); err != nil {
		t.Fatalf("git add: %v\n%s", err, out)
	}

	// The hostile config names a signer that exits 1, so a signed commit fails.
	dir := t.TempDir()
	signer := filepath.Join(dir, "signer")
	if err := os.WriteFile(signer, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	hostile := filepath.Join(dir, "gitconfig")
	cfg := "[commit]\n\tgpgsign = true\n[gpg]\n\tprogram = " + signer + "\n"
	if err := os.WriteFile(hostile, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}

	// git keeps the last value of a repeated variable, so the hostile file
	// replaces GitEnv's pin and the commit signs.
	env := append(GitEnv(), "GIT_CONFIG_GLOBAL="+hostile)
	out, err := git(env, "commit", "-q", "-m", "signed")
	if err == nil {
		t.Fatalf("a commit under the hostile global config succeeded, git never read %s:\n%s", hostile, out)
	}
	if !strings.Contains(out, "failed to write commit object") {
		t.Fatalf("the commit failed before git tried to sign: %v\n%s", err, out)
	}

	// Drop the hostile setting. GitEnv's pin stays, so the commit does not sign
	// and succeeds.
	env = slices.DeleteFunc(env, func(kv string) bool { return kv == "GIT_CONFIG_GLOBAL="+hostile })
	if out, err := git(env, "commit", "-q", "-m", "pinned"); err != nil {
		t.Fatalf("a commit with GitEnv failed: %v\n%s", err, out)
	}
}
