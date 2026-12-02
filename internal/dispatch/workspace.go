package dispatch

import (
	"context"
	"dm/internal/fleet"
	"dm/internal/plan"
	"path/filepath"
)

// One encounter, one workspace. Inside it, one tab per role, and one pane per
// minion of that role. A workspace is the unit of cleanup and of attention: the
// operator closes one thing, not sixteen. dm is the backend, so the dm methods
// in dm.go are the only implementation; this file holds the layout rules above
// it.

// ProjectName is the rail group the encounter workspace joins: the plan's
// project, or the repo folder name when the plan names none.
func ProjectName(p plan.Plan) string {
	if p.Project != "" {
		return p.Project
	}
	name := filepath.Base(filepath.Clean(p.Repo))
	if name == "." || name == string(filepath.Separator) {
		return ""
	}
	return name
}

// TagProject puts a freshly created encounter workspace in its project group.
// A plan that names no project leaves the workspace untagged.
func TagProject(ctx context.Context, h fleet.Client, ws string, p plan.Plan) error {
	name := ProjectName(p)
	if name == "" {
		return nil
	}
	return h.SetProject(ctx, ws, name)
}

// FindWorkspace is the encounter's workspace, if it is still open.
func FindWorkspace(ctx context.Context, h fleet.Client, label string) string {
	for _, ws := range h.Workspaces(ctx) {
		if ws.Label == label {
			return ws.ID
		}
	}
	return ""
}

// CloseEncounter closes the workspace up created, unless a pane the operator
// pinned lives inside it. A pinned pane belongs to the operator, so the
// workspace stays and they close it when they are done.
func CloseEncounter(ctx context.Context, h fleet.Client, p plan.Plan) error {
	ws := FindWorkspace(ctx, h, p.Encounter)
	if ws == "" {
		return nil
	}
	for _, m := range p.Minions {
		if m.Pane == "" {
			continue
		}
		if info, err := h.Pane(ctx, m.Pane); err == nil && info.Workspace == ws {
			return nil
		}
	}
	return h.CloseWorkspace(ctx, ws)
}

// TabFor is one role's tab: its root pane, and how many of its minions are
// already placed. Splits always come off the root, so the panes stay equal.
type TabFor struct {
	tab   string
	root  string
	total int
	used  int
}

func (t *TabFor) Next(ctx context.Context, h fleet.Client, cwd, direction string) (string, error) {
	if t.used == 0 {
		t.used++
		return t.root, nil
	}
	// The multiplexer's ratio is the share the pane being split keeps, so the
	// new pane gets 1/(remaining+1) of the tab. Passing the new pane's share
	// gave a 2 lane tab a 256/28 split, not two halves.
	remaining := t.total - t.used
	ratio := float64(remaining) / float64(remaining+1)
	pane, err := h.SplitPane(ctx, t.root, direction, cwd, ratio)
	if err != nil {
		return "", err
	}
	t.used++
	return pane, nil
}

// RoleLabel is the tab name for a role: singular for one minion, plural for
// more, so a glance at the tabs says how many lanes are in each.
func RoleLabel(role string, n int) string {
	if n <= 1 {
		return role
	}
	return role + "s"
}

// CountRoles returns the number of minions per role, in first appearance order.
func CountRoles(minions []plan.Minion) (order []string, counts map[string]int) {
	counts = map[string]int{}
	for _, m := range minions {
		if counts[m.Role] == 0 {
			order = append(order, m.Role)
		}
		counts[m.Role]++
	}
	return order, counts
}
