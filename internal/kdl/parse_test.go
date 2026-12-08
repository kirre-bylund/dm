package kdl

import (
	"reflect"
	"strings"
	"testing"
)

func parseNodes(t *testing.T, src string) []Node {
	t.Helper()
	nodes, err := Parse(src)
	if err != nil {
		t.Fatalf("Parse(%q) unexpected error: %v", src, err)
	}
	// A table of nodes states the tree's shape. The byte spans have their own
	// test, so they are cleared here.
	clearSpans(nodes)
	return nodes
}

func clearSpans(nodes []Node) {
	for i := range nodes {
		nodes[i].Start, nodes[i].End = 0, 0
		clearSpans(nodes[i].Children)
	}
}

func TestParseSiblings(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want []Node
	}{
		{"empty", "", nil},
		{"one node", "default-task \"dev\"", []Node{
			{Name: "default-task", Values: []string{"dev"}, Line: 1},
		}},
		{"two nodes on their own lines", "a b\nc d", []Node{
			{Name: "a", Values: []string{"b"}, Line: 1},
			{Name: "c", Values: []string{"d"}, Line: 2},
		}},
		{"a node with no value", "ready\nready", []Node{
			{Name: "ready", Line: 1},
			{Name: "ready", Line: 2},
		}},
		{"values of idents and strings", `cmd "npm run dev" --port 3000`, []Node{
			{Name: "cmd", Values: []string{"npm run dev", "--port", "3000"}, Line: 1},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := parseNodes(t, tt.src); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Parse(%q) = %#v, want %#v", tt.src, got, tt.want)
			}
		})
	}
}

func TestParseNested(t *testing.T) {
	src := `task "dev" {
    cmd "npm run dev"
    ready { port 3000 }
    stop {
        signal "SIGTERM"
    }
}`
	want := []Node{{
		Name:   "task",
		Values: []string{"dev"},
		Line:   1,
		Children: []Node{
			{Name: "cmd", Values: []string{"npm run dev"}, Line: 2},
			{Name: "ready", Line: 3, Children: []Node{
				{Name: "port", Values: []string{"3000"}, Line: 3},
			}},
			{Name: "stop", Line: 4, Children: []Node{
				{Name: "signal", Values: []string{"SIGTERM"}, Line: 5},
			}},
		},
	}}
	if got := parseNodes(t, src); !reflect.DeepEqual(got, want) {
		t.Errorf("Parse(nested) = %#v, want %#v", got, want)
	}
}

func TestParseValueBraceOnItsOwnLine(t *testing.T) {
	// A brace on the line below its node still opens that node's children.
	src := "task \"dev\"\n{\n    cmd \"x\"\n}\n"
	want := []Node{{Name: "task", Values: []string{"dev"}, Line: 1, Children: []Node{
		{Name: "cmd", Values: []string{"x"}, Line: 3},
	}}}
	if got := parseNodes(t, src); !reflect.DeepEqual(got, want) {
		t.Errorf("Parse(%q) = %#v, want %#v", src, got, want)
	}
}

func TestParseStringsAndSpaces(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want []string
	}{
		{"spaces stay in the string", `cmd "npm run dev -- --port 3000"`, []string{"npm run dev -- --port 3000"}},
		{"an escape reads as its byte", `cmd "a\tb"`, []string{"a\tb"}},
		{"an empty string is a value", `cmd ""`, []string{""}},
		{"a string stops the ident", `cmd"x"`, []string{"x"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			nodes := parseNodes(t, tt.src)
			if len(nodes) != 1 {
				t.Fatalf("Parse(%q) read %d nodes, want 1", tt.src, len(nodes))
			}
			if !reflect.DeepEqual(nodes[0].Values, tt.want) {
				t.Errorf("Parse(%q) values = %q, want %q", tt.src, nodes[0].Values, tt.want)
			}
		})
	}
}

func TestParseComments(t *testing.T) {
	src := `// a line comment
task "dev" { // after the value
    /* a block
       comment */
    cmd "x"
}
`
	want := []Node{{Name: "task", Values: []string{"dev"}, Line: 2, Children: []Node{
		{Name: "cmd", Values: []string{"x"}, Line: 5},
	}}}
	if got := parseNodes(t, src); !reflect.DeepEqual(got, want) {
		t.Errorf("Parse(comment) = %#v, want %#v", got, want)
	}
}

func TestParseErrors(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want string
	}{
		{
			name: "an unclosed brace names the line that opened it",
			src:  "task \"dev\" {\n    cmd \"x\"\n",
			want: "line 1: unclosed block",
		},
		{
			name: "an extra brace is an error",
			src:  "task \"dev\" {\n}\n}\n",
			want: "line 3: unexpected \"}\"",
		},
		{
			name: "a value on the next line is not a value",
			src:  "task \"dev\" {\n    cmd\n    \"npm run dev\"\n}\n",
			want: "line 3: expected a node name",
		},
		{
			name: "an ident with '=' is an error",
			src:  "task \"dev\" {\n    cmd \"x\" timeout=\"5s\"\n}\n",
			want: "line 2: \"timeout=\" carries \"=\"",
		},
		{
			name: "an ident with ';' is an error",
			src:  "cmd \"x\";\n",
			want: "line 1: \";\" carries \";\"",
		},
		{
			name: "a brace with no node is an error",
			src:  "{ cmd \"x\" }\n",
			want: "line 1: expected a node name",
		},
		{
			name: "a string with no node is an error",
			src:  "cmd \"x\"\n\"y\"\n",
			want: "line 2: expected a node name",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse(tt.src)
			if err == nil {
				t.Fatalf("Parse(%q) returned no error", tt.src)
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("Parse(%q) error = %q, want it to contain %q", tt.src, err, tt.want)
			}
		})
	}
}

// TestParseSpans proves a node's span is its own code: the name through the
// last value, or through the closing brace of its block, and never the comment
// that follows it.
func TestParseSpans(t *testing.T) {
	src := `minion "w1" { // the writer
    role "worker"
    split {
        count 2
    }
}
top value // beside
`
	nodes, err := Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := src[nodes[0].Start:nodes[0].End], `minion "w1" { // the writer
    role "worker"
    split {
        count 2
    }
}`; got != want {
		t.Fatalf("minion span = %q, want %q", got, want)
	}
	children := nodes[0].Children
	if got, want := src[children[0].Start:children[0].End], `role "worker"`; got != want {
		t.Fatalf("role span = %q, want %q", got, want)
	}
	if got, want := src[children[1].Start:children[1].End], `split {
        count 2
    }`; got != want {
		t.Fatalf("split span = %q, want %q", got, want)
	}
	if got, want := src[children[1].Children[0].Start:children[1].Children[0].End], "count 2"; got != want {
		t.Fatalf("count span = %q, want %q", got, want)
	}
	if got, want := src[nodes[1].Start:nodes[1].End], "top value"; got != want {
		t.Fatalf("top span = %q, want it to stop before the comment", got)
	}
}
