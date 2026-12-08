package kdl

import (
	"fmt"
	"strings"
)

// Node is one KDL node: the name it starts with, the values on its line, the
// children its block holds, and the line its name sits on.
//
// Start and End are the node's bytes in the source: Start is the first byte of
// the name, End is one past the last byte of the node's own code, after the
// closing brace or the last value. A trailing comment is outside the span, so
// an edit that replaces the span keeps it.
type Node struct {
	Name     string
	Values   []string
	Children []Node
	Line     int
	Start    int
	End      int
}

// Parse reads src into the nodes of one document. It is the reader above Scan:
// a node starts at an ident at the beginning of its line, the idents and
// strings up to the next beginning of a line are its values, and a brace opens
// and closes its children.
//
// An ident that carries '=' or ';' is an error. This KDL carries no attributes
// and no separators, so a stray one is a mistake and must not read as a value.
func Parse(src string) ([]Node, error) {
	toks, err := Scan(src)
	if err != nil {
		return nil, err
	}
	p := parser{toks: toks}
	return p.block(0)
}

// parser is Parse's place in the token list: the offset of the token it reads
// next.
type parser struct {
	toks []Token
	i    int
}

// block reads the sibling nodes up to EOF, or up to the brace that closes the
// block opened on line open. open is zero at the top level.
func (p *parser) block(open int) ([]Node, error) {
	var out []Node
	for {
		t := p.toks[p.i]
		switch {
		case t.Kind == EOF:
			if open > 0 {
				return nil, fmt.Errorf("line %d: unclosed block", open)
			}
			return out, nil
		case t.Kind == RBrace:
			if open == 0 {
				return nil, fmt.Errorf("line %d: unexpected %q", t.Line, t.Value)
			}
			p.i++
			return out, nil
		case t.Kind != Ident:
			return nil, fmt.Errorf("line %d: expected a node name, got %q", t.Line, t.Value)
		}
		n, err := p.node()
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
}

// node reads the node whose name sits at p.i and returns it.
func (p *parser) node() (Node, error) {
	name := p.toks[p.i]
	if err := checkIdent(name); err != nil {
		return Node{}, err
	}
	p.i++
	n := Node{Name: name.Value, Line: name.Line, Start: name.Offset, End: name.End}
	for {
		t := p.toks[p.i]
		if t.Bol || t.Kind == LBrace || t.Kind == RBrace || t.Kind == EOF {
			break
		}
		if err := checkIdent(t); err != nil {
			return Node{}, err
		}
		n.Values = append(n.Values, t.Value)
		n.End = t.End
		p.i++
	}
	open := p.toks[p.i]
	if open.Kind != LBrace {
		return n, nil
	}
	p.i++
	children, err := p.block(open.Line)
	if err != nil {
		return Node{}, err
	}
	n.Children = children
	n.End = p.toks[p.i-1].End
	return n, nil
}

// checkIdent rejects an ident that carries an attribute or a separator. This
// KDL has neither, so '=' and ';' are always a mistake.
func checkIdent(t Token) error {
	if t.Kind != Ident {
		return nil
	}
	if i := strings.IndexAny(t.Value, "=;"); i >= 0 {
		return fmt.Errorf("line %d: %q carries %q: this KDL has no attributes and no separators",
			t.Line, t.Value, string(t.Value[i]))
	}
	return nil
}
