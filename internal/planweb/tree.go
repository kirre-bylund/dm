package planweb

// The tree is the plan as the terminal draws it: one row per unit, indented
// under the unit it unblocks, with the connectors as characters. A DAG is not a
// tree, so the rule that makes it one is plan.BuildForest's: a unit sits under
// its deepest dependency, and a unit with several inputs carries a join marker
// naming how many it waits on.
//
// Rows rather than a canvas, because that is what reads: 60 units are 60 rows,
// tall and narrow, on any width and at any font size. A rectangle per unit needs
// a layout, a scale and a scrollbar to say less.

import (
	"fmt"
	"strings"

	"dm/internal/plan"
	"dm/internal/planview"
)

// treeRow is one line of the tree: the unit, the connectors to its left, and the
// facts a reader needs to choose it.
type treeRow struct {
	Unit   plan.UnitRow
	Prefix string
	Loop   bool
	Label  string
	Href   string
	Colour string
	Join   int    // how many units this one waits on, drawn only above one
	Goal   string // one line, already flattened
	State  string // the status word as the row shows it
}

// treeOf flattens a snapshot into rows, the way the terminal does.
func treeOf(snap plan.Snapshot, key routeKey) (rows []treeRow, note string) {
	byID := map[string]plan.UnitRow{}
	for _, u := range snap.Units {
		byID[u.ID] = u
	}
	deps := 0
	for _, u := range snap.Units {
		deps += len(u.Inputs)
	}
	for _, line := range plan.FlattenForest(plan.BuildForest(snap)) {
		row := treeRow{
			Prefix: nbsp(line.Prefix),
			Loop:   line.Loop,
			Label:  line.Label,
			State:  "",
		}
		if u, ok := byID[line.ID]; ok {
			row.Unit = u
			row.Href = key.String() + "/" + u.ID + "/"
			row.Colour = planview.StatusColour(u.Status)
			row.Join = len(u.Inputs)
			row.Goal = strings.Join(strings.Fields(u.Goal), " ")
			row.State = u.Status
		}
		if !row.Loop && row.Label == "" {
			row.Label = line.ID
		}
		rows = append(rows, row)
	}
	note = fmt.Sprintf("%s · %s",
		plural(len(snap.Units), "1 unit", fmt.Sprintf("%d units", len(snap.Units))),
		plural(deps, "1 dep", fmt.Sprintf("%d deps", deps)))
	return rows, note
}

// nbsp keeps the connectors' spacing in HTML, which would otherwise collapse a
// run of spaces and break the indentation the tree is made of.
func nbsp(s string) string {
	return strings.ReplaceAll(s, " ", "\u00a0")
}
