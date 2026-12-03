package planweb

// The tree is the plan as the terminal draws it: one row per unit, nested under
// the unit it unblocks. A DAG is not a tree, so the rule that makes it one is
// plan.Tree's: a unit hangs under its deepest dependency, and a unit with
// several inputs carries a join marker naming how many it waits on.
//
// Nested rows, rules drawn by the stylesheet. The first cut drew the connectors
// as characters, which only works in a face whose box glyphs join up: in the
// system mono the vertical bars broke at every row and the elbows sat beside
// them. A border is a border at any font, any zoom, and it cannot drift.

import (
	"fmt"
	"strings"

	"dm/internal/plan"
	"dm/internal/planview"
)

// treeNode is one row and its subtree.
type treeNode struct {
	// ID is the unit id, which is also the row's anchor: the encounter page can
	// be opened at the line a reader came from.
	ID     string
	Unit   plan.UnitRow
	Label  string
	Loop   bool
	Href   string
	Colour string
	Join   int    // how many units this one waits on, drawn only above one
	Goal   string // one line, already flattened
	// Hint is the right hand column, planview.StatusText's: "needs you" for a
	// blocked unit, "waits c09-r2-store" for one that only waits, the status
	// word otherwise.
	Hint     string
	Children []treeNode
}

// hint is the row's right hand column. planview.StatusText is the terminal's
// sentence, and the pane it appends to "working" is already named by the lane
// column, so the page drops that one word rather than say it twice.
func hint(snap plan.Snapshot, u plan.UnitRow) string {
	if u.Status == "working" {
		return "working"
	}
	return planview.StatusText(snap, u)
}

// treeOf builds the nested rows, and the note that says how big the plan is.
func treeOf(snap plan.Snapshot, key routeKey) (roots []treeNode, note string) {
	byID := map[string]plan.UnitRow{}
	for _, u := range snap.Units {
		byID[u.ID] = u
	}
	deps := 0
	for _, u := range snap.Units {
		deps += len(u.Inputs)
	}
	var convert func(u *plan.TreeUnit) treeNode
	convert = func(u *plan.TreeUnit) treeNode {
		node := treeNode{
			ID:    u.ID,
			Label: u.Label,
			Loop:  u.Loop,
			Join:  u.Inputs,
		}
		if row, ok := byID[u.ID]; ok {
			node.Unit = row
			node.Href = key.String() + "/" + row.ID + "/"
			node.Colour = planview.StatusColour(row.Status)
			node.Goal = strings.Join(strings.Fields(row.Goal), " ")
			node.Hint = hint(snap, row)
		}
		if node.Label == "" {
			node.Label = u.ID
		}
		for _, c := range u.Children {
			node.Children = append(node.Children, convert(c))
		}
		return node
	}
	for _, u := range plan.Tree(snap) {
		roots = append(roots, convert(u))
	}
	note = fmt.Sprintf("%s · %s",
		plural(len(snap.Units), "1 unit", fmt.Sprintf("%d units", len(snap.Units))),
		plural(deps, "1 dep", fmt.Sprintf("%d deps", deps)))
	return roots, note
}
