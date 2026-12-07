package dev

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestIdentifyOutsideGit(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("DM_SESSION", "main")
	t.Setenv("DM_PANE", "w9p2")
	id := Identify(dir)
	// A temp directory inside a checkout would answer these, and the test
	// could not prove the outside-git case.
	if id.Repo != "" {
		t.Skipf("the temp directory sits inside the git checkout %s", id.Repo)
	}
	if id.Worktree != "" || id.Branch != "" {
		t.Fatalf("outside git: worktree=%q branch=%q, want both empty", id.Worktree, id.Branch)
	}
	if id.Cwd != dir {
		t.Fatalf("cwd = %q, want %q", id.Cwd, dir)
	}
	if id.Session != "main" || id.Pane != "w9p2" {
		t.Fatalf("session/pane = %q/%q, want main/w9p2", id.Session, id.Pane)
	}
}

func TestIdentifyMainCheckout(t *testing.T) {
	repo := newRepo(t)
	id := Identify(repo)
	if id.Repo != repo {
		t.Fatalf("repo = %q, want %q", id.Repo, repo)
	}
	if id.Worktree != "" {
		t.Fatalf("worktree = %q, want empty in the main checkout", id.Worktree)
	}
	if id.Branch != "main" {
		t.Fatalf("branch = %q, want main", id.Branch)
	}
}

func TestIdentifyFromASubdirectory(t *testing.T) {
	repo := newRepo(t)
	sub := filepath.Join(repo, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	id := Identify(sub)
	if id.Repo != repo {
		t.Fatalf("repo = %q, want %q", id.Repo, repo)
	}
	if id.Worktree != "" {
		t.Fatalf("worktree = %q, want empty in the main checkout", id.Worktree)
	}
	if id.Cwd != sub {
		t.Fatalf("cwd = %q, want %q", id.Cwd, sub)
	}
}

func TestIdentifyLinkedWorktree(t *testing.T) {
	repo := newRepo(t)
	wt := filepath.Join(t.TempDir(), "api")
	runGit(t, repo, "worktree", "add", "-q", wt, "-b", "api-timeout")
	wt, err := filepath.EvalSymlinks(wt)
	if err != nil {
		t.Fatal(err)
	}
	id := Identify(wt)
	if id.Repo != repo {
		t.Fatalf("repo = %q, want the main checkout %q", id.Repo, repo)
	}
	if id.Worktree != wt {
		t.Fatalf("worktree = %q, want %q", id.Worktree, wt)
	}
	if id.Branch != "api-timeout" {
		t.Fatalf("branch = %q, want api-timeout", id.Branch)
	}
}

func TestIdentifyDetachedHEAD(t *testing.T) {
	repo := newRepo(t)
	runGit(t, repo, "checkout", "-q", "--detach")
	id := Identify(repo)
	if id.Repo != repo {
		t.Fatalf("repo = %q, want %q", id.Repo, repo)
	}
	if id.Branch != "" {
		t.Fatalf("branch = %q, want empty on a detached HEAD", id.Branch)
	}
}

// newRepo makes a checkout with one commit and returns its physical path, the
// path git reports and Identify compares against.
func newRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	dir := t.TempDir()
	runGit(t, dir, "init", "-q", ".")
	runGit(t, dir, "commit", "-q", "--allow-empty", "-m", "initial")
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	return real
}

// runGit runs one git command and stops the test on its failure.
func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	full := append([]string{
		"-c", "user.email=dev@example.test",
		"-c", "user.name=dev test",
		"-c", "init.defaultBranch=main",
		"-C", dir,
	}, args...)
	if out, err := exec.Command("git", full...).CombinedOutput(); err != nil {
		t.Fatalf("git %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
}
