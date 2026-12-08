package dungeon

import (
	"fmt"
	"strings"

	"dm/internal/kdl"
	"dm/internal/plan"
)

// A list field is one place a plan writes many values: paths holds strings;
// deps holds a unit id locally and {plan; unit} across plans. The editor reads
// and writes them through one seam, so set/add/rm is written once for every
// list, and a second plan format would only add an implementation.

// listEditor reads one list field's current values in canonical form and writes
// canonical values back as the nodes the plan format takes.
type listEditor interface {
	parse(value string) (string, error)
	read(nodes []kdl.Node) ([]string, error)
	write(values []string) ([]kdl.Node, error)
}

// listEditorFor is the editor one list field uses.
func listEditorFor(key string) (listEditor, error) {
	switch key {
	case "paths":
		return pathsEditor{}, nil
	case "deps":
		return depsEditor{}, nil
	}
	return nil, fmt.Errorf("no list field %q", key)
}

// pathsEditor reads and writes a paths list: one node, many values.
type pathsEditor struct{}

func (pathsEditor) parse(v string) (string, error) { return v, nil }

func (pathsEditor) read(nodes []kdl.Node) ([]string, error) {
	var out []string
	for _, n := range nodes {
		if len(n.Children) > 0 {
			return nil, fmt.Errorf("paths is a list of values, not a block")
		}
		out = append(out, n.Values...)
	}
	return out, nil
}

func (pathsEditor) write(values []string) ([]kdl.Node, error) {
	if len(values) == 0 {
		return nil, nil
	}
	return []kdl.Node{{Name: "paths", Values: values}}, nil
}

// depsEditor reads and writes a deps list. A bare node's values are local deps;
// a block is one cross-plan dep.
type depsEditor struct{}

func (depsEditor) parse(v string) (string, error) { return canonicalDep(v) }

func (depsEditor) read(nodes []kdl.Node) ([]string, error) {
	var out []string
	for i := range nodes {
		n := &nodes[i]
		if len(n.Children) == 0 {
			for _, v := range n.Values {
				if strings.TrimSpace(v) == "" {
					return nil, fmt.Errorf("a dep names no unit")
				}
				out = append(out, plan.Dep{Unit: v}.String())
			}
			continue
		}
		if len(n.Values) > 0 {
			return nil, fmt.Errorf("a dep is a unit id or a {plan; unit} block, not both")
		}
		d, err := depFromNode(n)
		if err != nil {
			return nil, err
		}
		out = append(out, d.String())
	}
	return out, nil
}

// depFromNode reads one cross-plan dep block.
func depFromNode(n *kdl.Node) (plan.Dep, error) {
	var d plan.Dep
	seen := map[string]bool{}
	for i := range n.Children {
		c := &n.Children[i]
		if seen[c.Name] {
			return plan.Dep{}, fmt.Errorf("a dep declares %q twice", c.Name)
		}
		seen[c.Name] = true
		if len(c.Children) > 0 || len(c.Values) > 1 {
			return plan.Dep{}, fmt.Errorf("dep %q takes one value", c.Name)
		}
		v := ""
		if len(c.Values) == 1 {
			v = c.Values[0]
		}
		switch c.Name {
		case "plan":
			d.Plan = v
		case "unit":
			d.Unit = v
		default:
			return plan.Dep{}, fmt.Errorf("a dep has no key %q: it is {plan; unit}", c.Name)
		}
	}
	if strings.TrimSpace(d.Unit) == "" {
		return plan.Dep{}, fmt.Errorf("a dep names no unit")
	}
	if strings.TrimSpace(d.Plan) == "" {
		return plan.Dep{}, fmt.Errorf("a dep names no plan: write %q as a value for a local dep", d.Unit)
	}
	return d, nil
}

// write regroups the canonical values the way the plan reads them: consecutive
// local deps share one line, and each cross-plan dep is its own block.
func (depsEditor) write(values []string) ([]kdl.Node, error) {
	var out []kdl.Node
	var local []string
	flush := func() {
		if len(local) == 0 {
			return
		}
		out = append(out, kdl.Node{Name: "deps", Values: append([]string(nil), local...)})
		local = nil
	}
	for _, v := range values {
		d, err := parseDep(v)
		if err != nil {
			return nil, err
		}
		if d.Local() {
			local = append(local, d.Unit)
			continue
		}
		flush()
		out = append(out, kdl.Node{Name: "deps", Children: []kdl.Node{
			{Name: "plan", Values: []string{d.Plan}},
			{Name: "unit", Values: []string{d.Unit}},
		}})
	}
	flush()
	return out, nil
}

// parseDep reads one dep value: <unit> is local, <plan>#<unit> crosses plans.
// The split is on the first '#', because a path may hold one.
func parseDep(v string) (plan.Dep, error) {
	planName, unit, ok := strings.Cut(v, "#")
	if !ok {
		return plan.Dep{Unit: v}, nil
	}
	if strings.TrimSpace(planName) == "" || strings.TrimSpace(unit) == "" {
		return plan.Dep{}, fmt.Errorf("dep %q: a cross-plan dep is <plan>#<unit>, with both sides", v)
	}
	return plan.Dep{Plan: planName, Unit: unit}, nil
}

func canonicalDep(v string) (string, error) {
	d, err := parseDep(v)
	if err != nil {
		return "", err
	}
	return d.String(), nil
}
