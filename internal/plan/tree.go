package plan

import (
	"dm/internal/cells"
	"strconv"
	"strings"
)

// A DAG is not a tree, so nesting needs a rule that loses nothing.
//
// Every unit is placed under its deepest dependency, ties going to the later
// one in urgency order. That gives a forest where each unit appears exactly
// once, and a connector under a unit means "this one unblocks that one". A unit
// with more than one input carries a join marker naming how many it waits on,
// so a fan-in is visible without drawing four edges.
//
// Depth is the longest path from a root, so a chain reads top to bottom.
//
// A loop is one synthetic node. Its entry deps place it in the same forest,
// and its generated units hang under it in round order instead of floating as
// free nodes. A loop is not a chain: its rounds read as a list, not as depth.

type forestNode struct {
	ID       string
	Label    string // display id override, empty means ID
	Inputs   int
	Loop     bool
	Children []*forestNode
}

// loopUnits maps a generated unit id to the loop that generated it.
func loopUnits(s Snapshot) (map[string]string, map[string][]string) {
	of := map[string]string{}
	units := map[string][]string{}
	for _, l := range s.Loops {
		units[l.ID] = l.Units
		for _, id := range l.Units {
			of[id] = l.ID
		}
	}
	return of, units
}

// TreeLine is one rendered row: the unit, and the connectors to its left.
type TreeLine struct {
	ID     string
	Prefix string
	Loop   bool   // a synthetic loop summary row
	Label  string // display id override, empty means ID
}

// maxIndent is the deepest the connectors go before they stop growing. A long
// chain must not eat the goal text: past this depth the connector repeats in
// place, which still reads as "under the same chain".
const maxIndent = 30

// PruneForest removes the units a caller hides and splices their children into
// the parent, so hiding settled work does not leave orphaned connectors or
// indent a chain by levels that are no longer on screen.
func PruneForest(roots []*forestNode, hide func(string) bool) []*forestNode {
	var out []*forestNode
	var prune func(n *forestNode) []*forestNode
	prune = func(n *forestNode) []*forestNode {
		var kids []*forestNode
		for _, c := range n.Children {
			kids = append(kids, prune(c)...)
		}
		if hide(n.ID) {
			return kids
		}
		n.Children = kids
		return []*forestNode{n}
	}
	for _, r := range roots {
		out = append(out, prune(r)...)
	}
	return out
}

// ApplyFolds removes the children of every folded node and reports how many
// descendants each fold hides, so a folded branch still says how much is under
// it. A fold on a leaf does nothing.
func ApplyFolds(roots []*forestNode, folded map[string]bool) ([]*forestNode, map[string]int) {
	counts := map[string]int{}
	var descendants func(n *forestNode) int
	descendants = func(n *forestNode) int {
		total := 0
		for _, c := range n.Children {
			total += 1 + descendants(c)
		}
		return total
	}
	var walk func(n *forestNode)
	walk = func(n *forestNode) {
		if folded[n.ID] && len(n.Children) > 0 {
			counts[n.ID] = descendants(n)
			n.Children = nil
			return
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	for _, r := range roots {
		walk(r)
	}
	return roots, counts
}

// Foldable returns the ids that have children after hidden work is pruned.
func Foldable(roots []*forestNode) []string {
	var out []string
	var walk func(n *forestNode)
	walk = func(n *forestNode) {
		if len(n.Children) > 0 {
			out = append(out, n.ID)
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	for _, r := range roots {
		walk(r)
	}
	return out
}

// FlattenForest walks the forest depth first and returns every unit with its
// connector prefix.
func FlattenForest(roots []*forestNode) []TreeLine {
	var out []TreeLine
	var walk func(n *forestNode, prefix string, depth int, last, isRoot bool)
	walk = func(n *forestNode, prefix string, depth int, last, isRoot bool) {
		branch, childPrefix := "", prefix
		switch {
		case isRoot:
		case cells.RuneLen(prefix) >= maxIndent:
			branch, childPrefix = "› ", prefix
		case last:
			branch, childPrefix = "└─", prefix+"  "
		default:
			branch, childPrefix = "├─", prefix+"│ "
		}
		out = append(out, TreeLine{ID: n.ID, Prefix: prefix + branch, Loop: n.Loop, Label: n.Label})
		for i, c := range n.Children {
			walk(c, childPrefix, depth+1, i == len(n.Children)-1, false)
		}
	}
	for _, r := range roots {
		walk(r, "", 0, true, true)
	}
	return out
}

// LoopChildKind reads the kind and round back out of a generated unit id. The
// loop row names the loop, so the suffix carries the rest.
func LoopChildKind(loopID, unitID string) (string, int, bool) {
	rest := strings.TrimPrefix(unitID, loopID+"-")
	if rest == unitID {
		return "", 0, false
	}
	i := strings.LastIndex(rest, "-")
	if i < 0 {
		return "", 0, false
	}
	kind := rest[:i]
	if kind != "review" && kind != "fix" {
		return "", 0, false
	}
	round, err := strconv.Atoi(rest[i+1:])
	if err != nil {
		return "", 0, false
	}
	return kind, round, true
}

// TreeUnit is one row of the plan's tree for a caller outside this package: the
// unit or loop, and the units that wait on it. A DAG is not a tree, so this is
// BuildForest's projection of it: a unit hangs under its deepest dependency and
// Inputs says how many it truly waits on.
type TreeUnit struct {
	ID       string
	Label    string // display id, empty means ID
	Loop     bool
	Inputs   int
	Children []*TreeUnit
}

// Tree is the forest as a caller outside this package can read it. The caller
// that draws rows wants the nesting, not the connector strings: rules belong to
// the renderer, and a character is only one way to draw a branch.
func Tree(s Snapshot) []*TreeUnit {
	var convert func(n *forestNode) *TreeUnit
	convert = func(n *forestNode) *TreeUnit {
		out := &TreeUnit{ID: n.ID, Label: n.Label, Loop: n.Loop, Inputs: n.Inputs}
		for _, c := range n.Children {
			out.Children = append(out.Children, convert(c))
		}
		return out
	}
	roots := BuildForest(s)
	out := make([]*TreeUnit, 0, len(roots))
	for _, r := range roots {
		out = append(out, convert(r))
	}
	return out
}
