package kdl

import (
	"reflect"
	"strings"
	"testing"
)

// sameNodes compares two trees without their spans: Render is not a formatter
// for offsets, so the tree's shape is what must round trip.
func sameNodes(a, b []Node) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		an, bn := a[i], b[i]
		an.Start, an.End, bn.Start, bn.End = 0, 0, 0, 0
		if an.Name != bn.Name || !reflect.DeepEqual(an.Values, bn.Values) || !sameNodes(an.Children, bn.Children) {
			return false
		}
	}
	return true
}

// A commented fixture parses to a tree, Render writes that tree without the
// comments, and the rendered text parses back to the same tree.
func TestRenderRoundTripOnACommentedFixture(t *testing.T) {
	src := `// the plan
version 1

minion "w1" { // the writer
    // what it may do
    role "worker"
    tools "read, bash"
    split {
        /* how many */
        count 2
    }
}

unit "u" {
    paths "a" "b"
    goal "a value with spaces"
}
`
	nodes, err := Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	rendered := Render(nodes)
	if strings.Contains(rendered, "//") || strings.Contains(rendered, "/*") || strings.Contains(rendered, "the writer") {
		t.Fatalf("Render wrote a comment:\n%s", rendered)
	}
	back, err := Parse(rendered)
	if err != nil {
		t.Fatalf("the rendered text does not parse: %v\n%s", err, rendered)
	}
	if !sameNodes(nodes, back) {
		t.Fatalf("the tree changed in the round trip\nbefore: %#v\nafter:  %#v\nrendered:\n%s", nodes, back, rendered)
	}
}

func TestRenderIndentsNestedNodes(t *testing.T) {
	nodes := []Node{
		{Name: "unit", Values: []string{"u"}, Children: []Node{
			{Name: "minion", Values: []string{"w1"}},
			{Name: "split", Children: []Node{
				{Name: "role", Values: []string{"worker"}},
				{Name: "count", Values: []string{"2"}},
			}},
		}},
		{Name: "top", Values: []string{"value"}},
	}
	want := `unit "u" {
    minion "w1"
    split {
        role "worker"
        count "2"
    }
}
top "value"
`
	if got := Render(nodes); got != want {
		t.Fatalf("Render:\n%s\nwant:\n%s", got, want)
	}
}

// A value is quoted when a bare one would not read back as the same string.
func TestRenderQuotesWhatTheReaderNeeds(t *testing.T) {
	values := []string{
		"plain",
		"with spaces",
		`with "quotes"`,
		`back\slash`,
		"line\nbreak",
		"a//marker",
		"a/*marker",
		"a=b",
		"a;b",
		"",
		"{}",
	}
	nodes := []Node{{Name: "value", Values: values}}
	rendered := Render(nodes)
	back, err := Parse(rendered)
	if err != nil {
		t.Fatalf("the rendered text does not parse: %v\n%s", err, rendered)
	}
	if len(back) != 1 || !reflect.DeepEqual(back[0].Values, values) {
		t.Fatalf("values did not round trip: got %q, want %q\nrendered:\n%s", back[0].Values, values, rendered)
	}
	for _, want := range []string{`"plain"`, `"with spaces"`, `"a=b"`, `"a;b"`} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("a rendered value should be quoted: %q missing\n%s", want, rendered)
		}
	}
}
