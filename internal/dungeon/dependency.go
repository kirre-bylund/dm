package dungeon

import (
	"dm/internal/plan"
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

// Dependencies are a list field like paths, but an entry is a unit id locally
// and {plan, unit} across plans.

// listSpec is how one list field is read, compared and written. A paths list
// holds strings; a deps list holds Dep, so an entry is a unit id locally and
// {plan, unit} across plans. Both work on a canonical string form, so the edit
// machinery compares entries by value.
type listSpec struct {
	parse func(string) (string, error)                        // a flag value, in canonical form
	read  func(*yaml.Node) ([]string, error)                  // the plan.yaml list, in canonical form
	node  func([]string) (*yaml.Node, error)                  // canonical forms as a flow sequence
	lines func(string, []string, int, bool) ([]string, error) // canonical forms as list lines
}

var stringListSpec = listSpec{
	parse: func(v string) (string, error) { return v, nil },
	read:  stringSeq,
	node:  func(vs []string) (*yaml.Node, error) { return seqNode(vs), nil },
	lines: listLines,
}

var depListSpec = listSpec{
	parse: canonicalDep,
	read:  depSeq,
	node:  depSeqNode,
	lines: depLines,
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

// depSeq reads a deps list in canonical form. A scalar entry is a local dep and
// a mapping entry is {plan, unit}; Dep's own unmarshaler refuses anything else.
func depSeq(n *yaml.Node) ([]string, error) {
	if n == nil || isNull(n) {
		return nil, nil
	}
	out := make([]string, 0, len(n.Content))
	for _, item := range n.Content {
		var d plan.Dep
		if err := item.Decode(&d); err != nil {
			return nil, err
		}
		out = append(out, d.String())
	}
	return out, nil
}

func depSeqNode(values []string) (*yaml.Node, error) {
	n := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Style: yaml.FlowStyle}
	for _, v := range values {
		d, err := parseDep(v)
		if err != nil {
			return nil, err
		}
		n.Content = append(n.Content, depEntryNode(d))
	}
	return n, nil
}

// depEntryNode writes a dep the way a plan writes it: a bare scalar locally, a
// flow mapping across plans.
func depEntryNode(d plan.Dep) *yaml.Node {
	if d.Local() {
		return scalarNode(d.Unit)
	}
	return &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Style: yaml.FlowStyle, Content: []*yaml.Node{
		scalarNode("plan"), scalarNode(d.Plan),
		scalarNode("unit"), scalarNode(d.Unit),
	}}
}

// depText is one dep as a single list entry.
func depText(d plan.Dep) (string, error) {
	out, err := marshalNode(&yaml.Node{Kind: yaml.MappingNode, Content: []*yaml.Node{
		scalarNode("v"), depEntryNode(d),
	}})
	if err != nil {
		return "", err
	}
	head, rest, _ := strings.Cut(out, "\n")
	if !strings.HasPrefix(head, "v: ") || rest != "" {
		return "", fmt.Errorf("cannot write %s as a dep", d)
	}
	return strings.TrimPrefix(head, "v: "), nil
}

func depLines(key string, values []string, indent int, flow bool) ([]string, error) {
	entries := make([]string, 0, len(values))
	for _, v := range values {
		d, err := parseDep(v)
		if err != nil {
			return nil, err
		}
		text, err := depText(d)
		if err != nil {
			return nil, err
		}
		entries = append(entries, text)
	}
	if flow {
		return []string{spaces(indent) + key + ": [" + strings.Join(entries, ", ") + "]"}, nil
	}
	out := []string{spaces(indent) + key + ":"}
	for _, e := range entries {
		out = append(out, spaces(indent+2)+"- "+e)
	}
	return out, nil
}
