package dev

import (
	"os"
	"path/filepath"

	"dm/internal/plan"
)

// Identity is where a directory sits: the checkout, the worktree, the branch,
// and the dm session and pane that hold it. An empty field means the question
// does not apply, not that the answer is unknown: a directory outside git has
// no repo, a main checkout has no worktree, and a detached HEAD has no branch.
type Identity struct {
	// Repo is the main checkout's toplevel, worktrees included.
	Repo string
	// Worktree is the linked worktree's toplevel; empty in the main checkout.
	Worktree string
	// Branch is the checked out branch; empty when HEAD is detached.
	Branch string
	// Cwd is the absolute directory the question was asked about.
	Cwd string
	// Session is DM_SESSION; empty outside dm.
	Session string
	// Pane is DM_PANE; empty outside a pane.
	Pane string
}

// Identify answers where dir sits. It runs git through plan.GitRun, so the
// registry reads a worktree with the same git the rest of dm uses and needs no
// second runner.
//
// The main checkout is the directory that holds the common git dir: in a
// checkout, --git-common-dir is <toplevel>/.git; in a linked worktree it is
// <main>/.git. The parent of that dir is the repo in both cases, and the
// toplevel names a worktree only when the two differ.
func Identify(dir string) Identity {
	cwd, err := filepath.Abs(dir)
	if err != nil {
		cwd = dir
	}
	id := Identity{Cwd: cwd, Session: os.Getenv("DM_SESSION"), Pane: os.Getenv("DM_PANE")}
	top, err := plan.GitRun(cwd, "rev-parse", "--show-toplevel")
	if err != nil || top == "" {
		return id
	}
	common, err := plan.GitRun(cwd, "rev-parse", "--git-common-dir")
	if err != nil || common == "" {
		id.Repo = top
	} else {
		if !filepath.IsAbs(common) {
			common = filepath.Join(cwd, common)
		}
		id.Repo = filepath.Dir(filepath.Clean(common))
	}
	if top != id.Repo {
		id.Worktree = top
	}
	branch, err := plan.GitRun(cwd, "rev-parse", "--abbrev-ref", "HEAD")
	if err == nil && branch != "HEAD" {
		id.Branch = branch
	}
	return id
}
