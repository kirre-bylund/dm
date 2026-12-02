package switcher

import (
	"strconv"
	"time"

	"dm/internal/rail"
	"dm/internal/wire"
)

// askPanes is the set of panes the snapshot lists a question on. A nil snapshot
// and a snapshot with no asks both give no set, so the mark clears with them.
func askPanes(snap *wire.Snapshot) map[string]bool {
	if snap == nil || len(snap.Ask) == 0 {
		return nil
	}
	out := make(map[string]bool, len(snap.Ask))
	for _, a := range snap.Ask {
		out[a.Pane] = true
	}
	return out
}

// paneItem is the rail item a selected pane hands back. The client reads Kind
// and Pane from it, and the label, state and folder are there for a caller that
// wants to describe the pane.
func paneItem(p wire.AllPane) rail.RailItem {
	label := paneLabel(p)
	it := rail.RailItem{
		Kind: rail.Pane, Pane: p.ID, Text: label, PaneName: label,
		Status: p.Status, Message: p.Message, Agent: p.Agent,
		Project: p.Project,
		Folder:  rail.RailFolder(p.Cwd, p.Root), Cwd: p.Cwd,
		Branch: p.Branch, Worktree: p.Worktree,
		Added: p.Added, Deleted: p.Deleted, Dirty: p.Dirty, InRepo: p.InRepo,
		Workspace: p.Workspace, Window: p.Window, WindowName: p.WindowName,
		Focus: p.Focus, Active: p.WorkspaceActive,
	}
	if p.Project != "" {
		// The server pins the accent slot the rail paints. A snapshot that
		// predates the field carries none, so the hash is the fallback.
		if p.ProjectAccentSet {
			it.ProjectAccent = p.ProjectAccent
		} else {
			it.ProjectAccent = rail.RailAccentSlot(p.Project)
		}
	}
	return it
}

// paneLabel is the agent label: the recorded name, else the reporting app, else
// the pane id.
func paneLabel(p wire.AllPane) string {
	if p.Name != "" {
		return p.Name
	}
	if p.App != "" {
		return p.App
	}
	return p.ID
}

// paneState is the status cell's word and its theme style: a pane that never
// reported a state and is not an agent is a shell, and a pane that reports
// nothing at all is unknown.
func paneState(p wire.AllPane) string {
	if p.Status != "" {
		return p.Status
	}
	if p.Agent {
		return "unknown"
	}
	return "shell"
}

// switcherClock is how long ago a status change was: seconds under a minute,
// then minutes, hours and days. A pane the server has no stamp for reads "-".
func switcherClock(at, now int64) string {
	if at <= 0 {
		return "-"
	}
	d := now - at
	if d < 0 {
		d = 0
	}
	switch {
	case d < 60:
		return strconv.FormatInt(d, 10) + "s"
	case d < 3600:
		return strconv.FormatInt(d/60, 10) + "m"
	case d < 86400:
		return strconv.FormatInt(d/3600, 10) + "h"
	}
	return strconv.FormatInt(d/86400, 10) + "d"
}

// switcherNow is the clock the table reads. It is a var so a test can stop the
// clock instead of racing it.
var switcherNow = time.Now
