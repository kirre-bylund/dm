package plan

import (
	"sort"
	"strings"
)

// forestBuild is one BuildForest's working set: the rows by id, the node each
// id maps to, which ids are placed, the deps that place them and the urgency
// order every tie breaks on.
type forestBuild struct {
	byID     map[string]UnitRow
	nodes    map[string]*forestNode
	placed   map[string]bool
	depsOf   map[string][]string
	urgency  map[string]int
	loopOf   map[string]string
	loopKids map[string][]string
	depth    map[string]int
}

// BuildForest returns the roots. Every unit and loop in the snapshot appears
// exactly once, depth first, ordered by urgency.
func BuildForest(s Snapshot) []*forestNode {
	b := &forestBuild{
		byID:    make(map[string]UnitRow, len(s.Units)),
		nodes:   map[string]*forestNode{},
		placed:  map[string]bool{},
		depsOf:  map[string][]string{},
		urgency: make(map[string]int, len(s.Units)+len(s.Loops)),
		depth:   map[string]int{},
	}
	for i, u := range s.Units {
		b.byID[u.ID] = u
		b.urgency[u.ID] = i // the snapshot is already in urgency order
	}
	b.loopOf, b.loopKids = loopUnits(s)
	b.addLoopNodes(s)
	b.addUnitNodes(s)
	children, roots := b.tree(b.parents())
	b.loopTree(s, children)
	b.order(roots, children)
	return b.assemble(roots, children)
}

// addLoopNodes places one node per loop, at the entry its first review names,
// and one node per generated unit under it.
func (b *forestBuild) addLoopNodes(s Snapshot) {
	// A loop node sits where its entry deps put it: the first review's deps.
	entry := func(l LoopRow) []string {
		kids := b.loopKids[l.ID]
		if len(kids) == 0 {
			return nil
		}
		return b.byID[kids[0]].Inputs
	}
	for i, l := range s.Loops {
		b.nodes[l.ID] = &forestNode{
			ID:     l.ID,
			Loop:   true,
			Inputs: len(entry(l)),
		}
		b.placed[l.ID] = true
		b.depsOf[l.ID] = entry(l)
		b.urgency[l.ID] = len(s.Units) + i
		if kids := b.loopKids[l.ID]; len(kids) > 0 {
			b.urgency[l.ID] = b.urgency[kids[0]] // the position of its first unit
		}
		for _, id := range b.loopKids[l.ID] {
			b.nodes[id] = &forestNode{
				ID:     id,
				Label:  strings.TrimPrefix(id, l.ID+"-"),
				Inputs: len(b.byID[id].Inputs),
			}
		}
	}
}

// addUnitNodes places every unit no loop generated.
func (b *forestBuild) addUnitNodes(s Snapshot) {
	for _, u := range s.Units {
		if b.loopOf[u.ID] != "" {
			continue
		}
		b.nodes[u.ID] = &forestNode{ID: u.ID, Inputs: len(u.Inputs)}
		b.placed[u.ID] = true
		b.depsOf[u.ID] = u.Inputs
	}
}

// nodeFor is the node a dep names: a generated unit answers through its loop.
func (b *forestBuild) nodeFor(dep string) string {
	if loop := b.loopOf[dep]; loop != "" {
		return loop
	}
	return dep
}

// depthOf is the longest path from a root, memoised per id.
func (b *forestBuild) depthOf(id string) int {
	if d, ok := b.depth[id]; ok {
		return d
	}
	d := 0
	for _, dep := range b.depsOf[id] {
		target := b.nodeFor(dep)
		if _, ok := b.nodes[target]; !ok || target == id {
			continue
		}
		d = max(d, b.depthOf(target)+1)
	}
	b.depth[id] = d
	return d
}

// parents is the deepest dep of every placed id, ties going to the later one in
// urgency order. An unresolved or self dep names no parent.
func (b *forestBuild) parents() map[string]string {
	parent := map[string]string{}
	for id := range b.placed {
		best := ""
		for _, dep := range b.depsOf[id] {
			target := b.nodeFor(dep)
			if _, ok := b.nodes[target]; !ok || target == id {
				continue
			}
			if best == "" ||
				b.depthOf(target) > b.depthOf(best) ||
				(b.depthOf(target) == b.depthOf(best) && b.urgency[target] > b.urgency[best]) {
				best = target
			}
		}
		parent[id] = best
	}
	return parent
}

// tree turns the parent map into children and roots.
func (b *forestBuild) tree(parent map[string]string) (children map[string][]string, roots []string) {
	children = map[string][]string{}
	for id := range b.placed {
		if parent[id] == "" {
			roots = append(roots, id)
			continue
		}
		children[parent[id]] = append(children[parent[id]], id)
	}
	return children, roots
}

// loopTree rewrites the children of every loop: its reviews in round order,
// each fix hanging under the review that produced it, so a round reads as one
// pair and the review can fold its own fix.
func (b *forestBuild) loopTree(s Snapshot, children map[string][]string) {
	for _, l := range s.Loops {
		if _, ok := b.nodes[l.ID]; !ok {
			continue
		}
		var reviews []string
		fixes := map[int]string{}
		for _, id := range b.loopKids[l.ID] {
			kind, round, ok := LoopChildKind(l.ID, id)
			if !ok {
				reviews = append(reviews, id)
				continue
			}
			switch kind {
			case "review":
				reviews = append(reviews, id)
			case "fix":
				fixes[round] = id
			}
		}
		children[l.ID] = reviews
		for _, id := range reviews {
			_, round, ok := LoopChildKind(l.ID, id)
			if !ok {
				continue
			}
			if fix, ok := fixes[round]; ok {
				children[id] = append(children[id], fix)
			}
		}
	}
}

// order sorts the roots and the children of every node but a loop by urgency.
func (b *forestBuild) order(roots []string, children map[string][]string) {
	byUrgency := func(ids []string) {
		sort.SliceStable(ids, func(i, j int) bool { return b.urgency[ids[i]] < b.urgency[ids[j]] })
	}
	byUrgency(roots)
	for id := range children {
		if b.nodes[id].Loop {
			continue
		}
		byUrgency(children[id])
	}
}

// assemble hangs every child under its parent and returns the roots.
func (b *forestBuild) assemble(roots []string, children map[string][]string) []*forestNode {
	var build func(id string) *forestNode
	build = func(id string) *forestNode {
		n := b.nodes[id]
		for _, c := range children[id] {
			n.Children = append(n.Children, build(c))
		}
		return n
	}
	out := make([]*forestNode, 0, len(roots))
	for _, id := range roots {
		out = append(out, build(id))
	}
	return out
}
