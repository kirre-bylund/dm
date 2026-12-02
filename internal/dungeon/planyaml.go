package dungeon

import (
	"bytes"
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

// The yaml side of an edit: find the node, then replace the lines it occupies.

// fieldNode is a key and its value in a yaml mapping.
type fieldNode struct {
	key   *yaml.Node
	value *yaml.Node
}

// locate finds one unit or minion mapping and the plan's lines.
func locate(src []byte, t target) (*yaml.Node, []string, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(src, &doc); err != nil {
		return nil, nil, fmt.Errorf("the plan does not parse: %v", err)
	}
	root := &doc
	if doc.Kind == yaml.DocumentNode && len(doc.Content) == 1 {
		root = doc.Content[0]
	}
	if root.Kind != yaml.MappingNode {
		return nil, nil, fmt.Errorf("the plan is not a mapping")
	}
	seq, ok := mapField(root, t.section)
	if !ok || seq.value.Kind != yaml.SequenceNode {
		return nil, nil, fmt.Errorf("the plan has no %s list", t.section)
	}
	for _, item := range seq.value.Content {
		if item.Kind != yaml.MappingNode {
			continue
		}
		if f, ok := mapField(item, "id"); ok && f.value.Value == t.id {
			return item, planLines(src), nil
		}
	}
	return nil, nil, fmt.Errorf("%s is not in the plan", t)
}

func mapField(m *yaml.Node, key string) (fieldNode, bool) {
	if m.Kind != yaml.MappingNode {
		return fieldNode{}, false
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return fieldNode{key: m.Content[i], value: m.Content[i+1]}, true
		}
	}
	return fieldNode{}, false
}

func isFlow(n *yaml.Node) bool { return n.Style&yaml.FlowStyle != 0 }

func isNull(n *yaml.Node) bool {
	return n.Kind == yaml.ScalarNode && n.Tag == "!!null"
}

// planLines splits the plan into lines without a trailing empty element, so a
// line number is the number the operator sees.
func planLines(src []byte) []string {
	lines := strings.Split(string(src), "\n")
	if n := len(lines); n > 0 && lines[n-1] == "" {
		lines = lines[:n-1]
	}
	return lines
}

func joinLines(lines []string) []byte {
	return []byte(strings.Join(lines, "\n") + "\n")
}

func indentAt(lines []string, line int) int {
	l := lines[line-1]
	return len(l) - len(strings.TrimLeft(l, " "))
}

// objectIndent is the column of an object's keys.
func objectIndent(obj *yaml.Node) int {
	if len(obj.Content) > 0 {
		return obj.Content[0].Column - 1
	}
	return obj.Column - 1
}

// fieldSpan is the 1-based inclusive line range a key's field occupies: its own
// line plus every following line indented deeper than it. Blank lines inside it
// belong to the field; blank lines after the last content do not.
func fieldSpan(lines []string, key *yaml.Node) (start, end int) {
	start, end = key.Line, key.Line
	indent := indentAt(lines, start)
	for i := start + 1; i <= len(lines); i++ {
		if strings.TrimSpace(lines[i-1]) == "" {
			continue
		}
		if indentAt(lines, i) <= indent {
			break
		}
		end = i
	}
	return start, end
}

// objectEnd is the last line of the object's last field.
func objectEnd(lines []string, obj *yaml.Node) int {
	end := obj.Line
	for i := 0; i+1 < len(obj.Content); i += 2 {
		if _, e := fieldSpan(lines, obj.Content[i]); e > end {
			end = e
		}
	}
	return end
}

// splice replaces lines[start..end] with repl. start = end+1 inserts.
func splice(lines []string, start, end int, repl []string) []string {
	out := make([]string, 0, len(lines)-(end-start+1)+len(repl))
	out = append(out, lines[:start-1]...)
	out = append(out, repl...)
	out = append(out, lines[end:]...)
	return out
}

// applyBlock replaces or deletes one field in a block mapping. An empty repl
// deletes; a missing field with a repl appends after the last field.
func applyBlock(lines []string, obj *yaml.Node, key string, repl []string) ([]string, error) {
	field, found := mapField(obj, key)
	if found {
		start, end := fieldSpan(lines, field.key)
		return splice(lines, start, end, repl), nil
	}
	if len(repl) == 0 {
		return lines, nil
	}
	at := objectEnd(lines, obj)
	return splice(lines, at+1, at, repl), nil
}

// applyFlow rebuilds a one-line flow mapping with one field replaced. A nil
// value deletes the field.
func applyFlow(obj *yaml.Node, lines []string, key string, value *yaml.Node) ([]string, error) {
	if obj.Line < 1 || obj.Line > len(lines) || obj.Column < 2 {
		return nil, fmt.Errorf("cannot place %s in a flow mapping", key)
	}
	for i := 0; i+1 < len(obj.Content); i += 2 {
		if k, v := obj.Content[i], obj.Content[i+1]; k.Line != obj.Line || v.Line != obj.Line {
			return nil, fmt.Errorf("the mapping spans more than one line: add %s by hand", key)
		}
	}
	next := make([]*yaml.Node, 0, len(obj.Content)+2)
	replaced := false
	for i := 0; i+1 < len(obj.Content); i += 2 {
		k, v := obj.Content[i], obj.Content[i+1]
		if k.Value == key {
			replaced = true
			if value != nil {
				next = append(next, k, value)
			}
			continue
		}
		next = append(next, k, v)
	}
	if !replaced && value != nil {
		next = append(next, scalarNode(key), value)
	}
	out, err := marshalNode(&yaml.Node{Kind: yaml.MappingNode, Style: yaml.FlowStyle, Content: next})
	if err != nil {
		return nil, err
	}
	if strings.Contains(out, "\n") {
		return nil, fmt.Errorf("the mapping no longer fits on one line: add %s by hand", key)
	}
	line := lines[obj.Line-1]
	prefix := line[:obj.Column-1]
	suffix := ""
	if i := strings.Index(line[obj.Column-1:], " #"); i >= 0 {
		suffix = line[obj.Column-1+i:]
	}
	lines[obj.Line-1] = prefix + out + suffix
	return lines, nil
}

func scalarNode(v string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: v}
}

func seqNode(values []string) *yaml.Node {
	n := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Style: yaml.FlowStyle}
	for _, v := range values {
		n.Content = append(n.Content, scalarNode(v))
	}
	return n
}

func marshalNode(n *yaml.Node) (string, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(n); err != nil {
		return "", err
	}
	if err := enc.Close(); err != nil {
		return "", err
	}
	return strings.TrimSuffix(buf.String(), "\n"), nil
}

// scalarText returns the plan.yaml rendering of a value: the text after the colon,
// and the continuation lines of a block scalar, already indented by 2.
func scalarText(v string) (string, []string, error) {
	out, err := marshalNode(&yaml.Node{Kind: yaml.MappingNode, Content: []*yaml.Node{
		scalarNode("v"), scalarNode(v),
	}})
	if err != nil {
		return "", nil, err
	}
	head, rest, _ := strings.Cut(out, "\n")
	if !strings.HasPrefix(head, "v: ") {
		return "", nil, fmt.Errorf("cannot write %q as a value", v)
	}
	var extra []string
	if rest != "" {
		extra = strings.Split(rest, "\n")
	}
	return strings.TrimPrefix(head, "v: "), extra, nil
}

func spaces(n int) string { return strings.Repeat(" ", n) }

// scalarLines renders one scalar field. A long single-line value is written as a
// folded block, so a goal stays readable in the file and in a review.
func scalarLines(key, value string, indent int) ([]string, error) {
	if folded, ok := foldedLines(key, value, indent); ok {
		return folded, nil
	}
	head, rest, err := scalarText(value)
	if err != nil {
		return nil, err
	}
	out := []string{spaces(indent) + key + ": " + head}
	for _, l := range rest {
		out = append(out, spaces(indent)+l)
	}
	return out, nil
}

// foldedLines wraps a long one-line value into a folded block. It gives up on
// anything a fold would change: a newline, a repeated space, a leading or
// trailing space.
func foldedLines(key, value string, indent int) ([]string, bool) {
	if len(value) <= 78 || strings.Contains(value, "\n") {
		return nil, false
	}
	if strings.TrimSpace(value) != value || strings.Contains(value, "  ") {
		return nil, false
	}
	words := strings.Split(value, " ")
	if len(words) < 2 {
		return nil, false
	}
	out := []string{spaces(indent) + key + ": >-"}
	line := ""
	for _, w := range words {
		switch {
		case line == "":
			line = w
		case len(line)+1+len(w) <= 78:
			line += " " + w
		default:
			out = append(out, spaces(indent+2)+line)
			line = w
		}
	}
	if line != "" {
		out = append(out, spaces(indent+2)+line)
	}
	return out, true
}

func listLines(key string, values []string, indent int, flow bool) ([]string, error) {
	quoted := make([]string, 0, len(values))
	for _, v := range values {
		head, rest, err := scalarText(v)
		if err != nil {
			return nil, err
		}
		if len(rest) > 0 {
			return nil, fmt.Errorf("cannot write %q as a list entry", v)
		}
		quoted = append(quoted, head)
	}
	if flow {
		return []string{spaces(indent) + key + ": [" + strings.Join(quoted, ", ") + "]"}, nil
	}
	out := []string{spaces(indent) + key + ":"}
	for _, q := range quoted {
		out = append(out, spaces(indent+2)+"- "+q)
	}
	return out, nil
}

func stringSeq(n *yaml.Node) ([]string, error) {
	if n == nil || isNull(n) {
		return nil, nil
	}
	var out []string
	for _, item := range n.Content {
		if item.Kind != yaml.ScalarNode {
			return nil, fmt.Errorf("a list entry is not a value")
		}
		out = append(out, item.Value)
	}
	return out, nil
}
