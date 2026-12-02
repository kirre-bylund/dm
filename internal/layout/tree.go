package layout

// Walk calls f for every pane id in the tree.
func Walk(n *Node, f func(string)) {
	if n == nil {
		return
	}
	if n.Pane != "" {
		f(n.Pane)
		return
	}
	for _, k := range n.Kids {
		Walk(k, f)
	}
}

// AllPanes returns every pane id in the tree, in tree order.
func AllPanes(n *Node) []string {
	var out []string
	Walk(n, func(id string) { out = append(out, id) })
	return out
}

// AncestorPath returns the nodes from root to id, inclusive.
func AncestorPath(n *Node, id string, path []*Node) []*Node {
	if n == nil {
		return nil
	}
	path = append(path, n)
	if n.Pane == id {
		return path
	}
	for _, k := range n.Kids {
		if p := AncestorPath(k, id, path); p != nil {
			return p
		}
	}
	return nil
}

// LowestCommonAncestor returns the deepest node on both paths.
func LowestCommonAncestor(a, b []*Node) *Node {
	var lca *Node
	for i := 0; i < len(a) && i < len(b); i++ {
		if a[i] != b[i] {
			break
		}
		lca = a[i]
	}
	return lca
}

// FindLeaf reports whether the tree holds the pane id.
func FindLeaf(n *Node, id string) bool {
	if n == nil {
		return false
	}
	if n.Pane == id {
		return true
	}
	for _, k := range n.Kids {
		if FindLeaf(k, id) {
			return true
		}
	}
	return false
}
