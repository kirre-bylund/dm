package dev

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"dm/internal/paths"
)

// Record is one running dev command, as the registry file holds it.
//
// Every field is written. A reader never has to tell an absent field from a
// skipped one, and the JSON keys stay stable for a script that reads them.
// The record carries no liveness and no ports: the lock says live and the
// process tree says which sockets the run holds, both read at list time. A
// stored answer would go stale while the command runs.
type Record struct {
	// PID is the command's pid, the process a human kills. It is zero until
	// the supervisor has started the command.
	PID int `json:"pid"`
	// Repo is the main checkout's toplevel; empty outside git.
	Repo string `json:"repo"`
	// Worktree is the linked worktree's toplevel; empty in the main checkout.
	Worktree string `json:"worktree"`
	// Branch is the checked out branch; empty when HEAD is detached.
	Branch string `json:"branch"`
	// Cwd is the directory the command runs in.
	Cwd string `json:"cwd"`
	// Command is the command line a human reads: argv joined by spaces.
	Command string `json:"command"`
	// Argv is the command as the supervisor received it.
	Argv []string `json:"argv"`
	// Started is when the supervisor took the record, in UTC.
	Started time.Time `json:"started"`
	// Session is the DM_SESSION the command was started under; empty outside dm.
	Session string `json:"session"`
	// Pane is the DM_PANE the command was started in; empty outside a pane.
	Pane string `json:"pane"`
	// Task is the declared dev task this run started, `.dm/dev.kdl`'s name
	// for it. Empty means an ad hoc run: `dm dev <command>`.
	Task string `json:"task"`
}

// DirAt is the registry directory under a state root.
func DirAt(root string) string { return filepath.Join(root, "dev") }

// Dir is the registry directory under the live state root.
func Dir() string { return DirAt(paths.StateDir()) }

// RecordName is the file name a supervisor's record uses: its own pid. The
// command's pid names nothing, because the supervisor writes the record before
// it starts the command.
func RecordName(pid int) string { return strconv.Itoa(pid) + ".json" }

// writeRecord replaces the file's content with rec and syncs it, so a reader
// after a crash sees a whole record or none.
func writeRecord(f *os.File, rec Record) error {
	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if err := f.Truncate(0); err != nil {
		return err
	}
	if _, err := f.Write(append(data, '\n')); err != nil {
		return err
	}
	return f.Sync()
}
