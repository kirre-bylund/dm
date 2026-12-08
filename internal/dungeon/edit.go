package dungeon

import (
	"dm/internal/kdl"
	"dm/internal/plan"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// `dungeon edit` changes one field of one unit, or of one minion, in place.
//
// The plan is edited as text. A YAML plan is converted first, so the editor
// only ever sees KDL. Each node carries its byte span, so a field edit replaces
// exactly that field's bytes and every comment outside the span survives. A
// list is one block, so a list edit replaces the block and any comment inside
// it. Nothing is written unless the edited plan still parses and adds no
// finding: an edit that breaks the plan is a half-edit the next command would
// have to finish.

// target names one object in a plan: one unit or one minion.
type target struct {
	section string // units or minions
	id      string
}

func (t target) String() string {
	return strings.TrimSuffix(t.section, "s") + " " + t.id
}

// repeatable is a flag that may be given more than once.
type repeatable []string

func (r *repeatable) String() string { return strings.Join(*r, " ") }

func (r *repeatable) Set(v string) error {
	if strings.TrimSpace(v) == "" {
		return fmt.Errorf("an empty value names nothing")
	}
	*r = append(*r, v)
	return nil
}

// scalarEdit sets one field. An empty value deletes the field.
type scalarEdit struct {
	key   string
	value string
}

// listEdit applies to one list field in three stages: set replaces the list,
// add appends what is missing, rm removes what must be there. An add that
// changes nothing is not a change; an rm of an absent entry is an error, because
// it is a typo in the command.
type listEdit struct {
	key string
	set repeatable
	add repeatable
	rm  repeatable
}

func (e listEdit) any() bool {
	return e.set != nil || e.add != nil || e.rm != nil
}

// kindFlags names the flags each object takes, in the order a refusal reads
// them. A flag from the other list is a typo, so it is refused rather than
// ignored.
var kindFlags = map[string][]string{
	"unit":   {"minion", "goal", "accept", "verdict", "paths-add", "paths-set", "paths-rm", "deps-add", "deps-set", "deps-rm"},
	"minion": {"role", "tools", "of", "worktree"},
}

// editFields registers every field flag once, so a unit and a minion share the
// command and differ only in the flags each accepts.
type editFields struct {
	minion, goal, accept, verdict *string
	role, tools, of, worktree     *string
	pathsAdd, pathsSet, pathsRm   repeatable
	depsAdd, depsSet, depsRm      repeatable
}

func newEditFields(fs *flag.FlagSet) *editFields {
	f := &editFields{
		minion:   fs.String("minion", "", "the minion that owns the unit"),
		goal:     fs.String("goal", "", "what the unit changes"),
		accept:   fs.String("accept", "", "the command that proves the unit"),
		verdict:  fs.String("verdict", "", "the report line that proves the unit"),
		role:     fs.String("role", "", "scout, worker, reviewer or integrator"),
		tools:    fs.String("tools", "", "the minion's tool allowlist"),
		of:       fs.String("of", "", "the writer this minion reads"),
		worktree: fs.String("worktree", "", "the minion's worktree name"),
	}
	fs.Var(&f.pathsAdd, "paths-add", "append a path the unit owns (repeatable)")
	fs.Var(&f.pathsSet, "paths-set", "replace the unit's paths (repeatable)")
	fs.Var(&f.pathsRm, "paths-rm", "remove a path the unit owns (repeatable)")
	fs.Var(&f.depsAdd, "deps-add", "append a dep this unit waits on: <unit> or <plan>#<unit> (repeatable)")
	fs.Var(&f.depsSet, "deps-set", "replace the unit's deps: <unit> or <plan>#<unit> (repeatable)")
	fs.Var(&f.depsRm, "deps-rm", "remove a dep this unit lists: <unit> or <plan>#<unit> (repeatable)")
	return f
}

// edits is the field changes the flags asked for, in the order a plan writes
// them.
func (f *editFields) edits(section string, given map[string]bool) ([]scalarEdit, []listEdit) {
	var scalars []scalarEdit
	if section == "unit" {
		for _, s := range []scalarEdit{
			{"minion", *f.minion}, {"goal", *f.goal}, {"accept", *f.accept}, {"verdict", *f.verdict},
		} {
			if given[s.key] {
				scalars = append(scalars, s)
			}
		}
		return scalars, []listEdit{
			{key: "paths", set: f.pathsSet, add: f.pathsAdd, rm: f.pathsRm},
			{key: "deps", set: f.depsSet, add: f.depsAdd, rm: f.depsRm},
		}
	}
	for _, s := range []scalarEdit{
		{"role", *f.role}, {"tools", *f.tools}, {"of", *f.of}, {"worktree", *f.worktree},
	} {
		if given[s.key] {
			scalars = append(scalars, s)
		}
	}
	return scalars, []listEdit{{key: "paths"}, {key: "deps"}}
}

// refused reports the first flag that belongs to the other kind of object, and
// says so.
func refused(section string, given map[string]bool, stderr io.Writer) bool {
	other := "minion"
	if section == "minion" {
		other = "unit"
	}
	for _, name := range kindFlags[other] {
		if given[name] {
			fmt.Fprintf(stderr, "dungeon: --%s changes a %s, not a %s\n", name, other, section)
			return true
		}
	}
	return false
}

func editCmd(args []string, stdout, stderr io.Writer) int {
	fs := newFlagSet("edit", stderr)
	planPath := planFlag(fs)
	stateFlag(fs)
	dryRun := fs.Bool("dry-run", false, "print the change and write nothing")
	fields := newEditFields(fs)

	rest, err := parseMixed(fs, args)
	if err != nil {
		return 2
	}
	if len(rest) != 2 || (rest[0] != "unit" && rest[0] != "minion") {
		fmt.Fprintln(stderr, "usage: dm plan edit unit|minion <id> [flags]")
		return 2
	}
	t := target{section: rest[0] + "s", id: rest[1]}

	given := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { given[f.Name] = true })
	if refused(rest[0], given, stderr) {
		return 2
	}
	scalars, lists := fields.edits(rest[0], given)
	if len(scalars) == 0 && !anyList(lists) {
		fmt.Fprintf(stderr, "dungeon: edit %s names no field to change\n", t)
		fmt.Fprintln(stderr, "dungeon: pass at least one flag, for example --paths-add 'api/**'")
		return 2
	}

	if code := resolvePlan(fs, planPath, stderr); code != 0 {
		return code
	}
	// The editor only sees KDL. Resolve converts a YAML plan it can read; one
	// that does not convert is named with the reason, because its findings are
	// in the way of the first edit that would fix them.
	resolved, _, err := plan.Resolve(*planPath)
	if err != nil {
		fmt.Fprintf(stderr, "dungeon: %v\n", err)
		return 2
	}
	if ext := strings.ToLower(filepath.Ext(resolved)); ext == ".yaml" || ext == ".yml" {
		converted, cerr := plan.Convert(resolved)
		if cerr != nil {
			fmt.Fprintf(stderr, "dungeon: the plan must convert to KDL before it can be edited: %v\n", cerr)
			return 2
		}
		resolved = converted
	}
	*planPath = resolved
	src, err := os.ReadFile(resolved)
	if err != nil {
		fmt.Fprintf(stderr, "dungeon: %v\n", err)
		return 2
	}
	text, changed, err := applyEdits(src, t, scalars, lists)
	if err != nil {
		fmt.Fprintf(stderr, "dungeon: %v\n", err)
		return 2
	}
	if !changed {
		fmt.Fprintf(stdout, "%s: nothing to change\n", t)
		return 0
	}
	return writeEdit(editResult{path: *planPath, src: src, text: text}, *dryRun, stdout, stderr)
}

// applyEdits runs the scalar changes, then the list changes. It stops at the
// first field it cannot write. The verdict is the last scalar's own, as it
// always was, so an edit that names several scalars reports the last one.
func applyEdits(src []byte, t target, scalars []scalarEdit, lists []listEdit) ([]byte, bool, error) {
	text, changed := src, false
	for _, s := range scalars {
		out, did, err := editScalar(text, t, s)
		if err != nil {
			return nil, false, err
		}
		text, changed = out, did
	}
	for _, l := range lists {
		if !l.any() {
			continue
		}
		out, did, err := editList(text, t, l)
		if err != nil {
			return nil, false, err
		}
		text, changed = out, changed || did
	}
	return text, changed, nil
}

// editResult is one plan edit that changed something: the bytes read, the
// bytes to write, and where they go.
type editResult struct {
	path string
	src  []byte
	text []byte
}

// writeEdit validates, shows and writes a changed plan. A plan that gains a
// finding is refused, so a failed edit never leaves a half-written file behind.
func writeEdit(r editResult, dryRun bool, stdout, stderr io.Writer) int {
	_, beforeFindings := validPlanBytes(r.path, r.src)
	after, afterFindings := validPlanBytes(r.path, r.text)
	if added := newFindings(beforeFindings, afterFindings); len(added) > 0 {
		for _, f := range added {
			fmt.Fprintf(stderr, "dungeon: edit refused, it adds %s\n", f)
		}
		fmt.Fprintf(stderr, "dungeon: %s is unchanged\n", r.path)
		return 1
	}

	fmt.Fprint(stdout, unifiedDiff(r.path, planLines(r.src), planLines(r.text), 3))
	if dryRun {
		fmt.Fprintln(stdout, "dry run: nothing written")
		return 0
	}
	if err := writeFileAtomic(r.path, r.text); err != nil {
		fmt.Fprintf(stderr, "dungeon: %v\n", err)
		return 2
	}
	reportEdit(stdout, r, after, afterFindings)
	return 0
}

// reportEdit says what the edit wrote, then anything the operator should know:
// a finding that was already there, and a run dispatched from other bytes.
func reportEdit(stdout io.Writer, r editResult, p plan.Plan, findings []plan.Finding) {
	if len(findings) == 0 {
		fmt.Fprintf(stdout, "ok: %s, %d minions, %d units\n", p.Encounter, len(p.Minions), len(p.Units))
	}
	for _, f := range findings {
		fmt.Fprintf(stdout, "note: %s\n", f)
	}
	if st, err := plan.LoadState(plan.StatePath(r.path)); err == nil && st.PlanHash != "" && st.PlanHash != plan.HashPlan(r.src) {
		fmt.Fprintf(stdout, "note: the run was dispatched from %s, so next and land need --force\n",
			plan.ShortHash(st.PlanHash))
	}
}

func anyList(lists []listEdit) bool {
	for _, l := range lists {
		if l.any() {
			return true
		}
	}
	return false
}

// validPlanBytes decodes and validates a plan the way every command does, from
// bytes, so an edit is checked before it reaches the disk. The plan path is
// what a cross-plan dep resolves against, so a dep on a missing plan or a
// missing unit is refused the way check refuses it. A parse error is a finding
// here, because before and after are compared, not reported.
func validPlanBytes(planPath string, text []byte) (plan.Plan, []plan.Finding) {
	p, findings, err := plan.DecodeKDL(text)
	if err != nil {
		return p, []plan.Finding{{Code: plan.EParse, Message: err.Error()}}
	}
	if len(findings) > 0 {
		return p, findings
	}
	if findings = plan.ValidateDeps(planPath, p); len(findings) > 0 {
		return p, findings
	}
	_, findings = plan.ExpandLoops(p)
	return p, findings
}

// newFindings is the multiset difference: what the edit introduced.
func newFindings(before, after []plan.Finding) []plan.Finding {
	seen := map[string]int{}
	for _, f := range before {
		seen[f.String()]++
	}
	var out []plan.Finding
	for _, f := range after {
		key := f.String()
		if seen[key] > 0 {
			seen[key]--
			continue
		}
		out = append(out, f)
	}
	return out
}

func writeFileAtomic(path string, data []byte) error {
	mode := os.FileMode(0o644)
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".plan-*.yaml")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Chmod(tmp, mode); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// kdlText is one KDL plan and its bytes: a span is only useful beside the text
// it came from.
type kdlText struct {
	src   string
	nodes []kdl.Node
}

func parseEditPlan(src []byte) (*kdlText, error) {
	nodes, err := kdl.Parse(string(src))
	if err != nil {
		return nil, err
	}
	return &kdlText{src: string(src), nodes: nodes}, nil
}

// object is the one node a target names. A node found twice is refused: an edit
// must know which one it changes.
func (p *kdlText) object(t target) (*kdl.Node, error) {
	name := strings.TrimSuffix(t.section, "s")
	var found *kdl.Node
	for i := range p.nodes {
		n := &p.nodes[i]
		if n.Name != name || len(n.Values) != 1 || n.Values[0] != t.id {
			continue
		}
		if found != nil {
			return nil, fmt.Errorf("%s is in the plan twice: delete one, then edit", t)
		}
		found = n
	}
	if found == nil {
		return nil, fmt.Errorf("%s is not in the plan", t)
	}
	return found, nil
}

// fields are one object's children named key, in the order they appear.
func fieldsOf(obj *kdl.Node, key string) []*kdl.Node {
	var out []*kdl.Node
	for i := range obj.Children {
		if obj.Children[i].Name == key {
			out = append(out, &obj.Children[i])
		}
	}
	return out
}

// editScalar sets or, with an empty value, deletes one scalar field.
func editScalar(src []byte, t target, e scalarEdit) ([]byte, bool, error) {
	p, err := parseEditPlan(src)
	if err != nil {
		return nil, false, err
	}
	obj, err := p.object(t)
	if err != nil {
		return nil, false, err
	}
	fields := fieldsOf(obj, e.key)
	switch len(fields) {
	case 0:
		if e.value == "" {
			return src, false, nil
		}
		offset, indent, err := p.insertPoint(obj)
		if err != nil {
			return nil, false, err
		}
		text := strings.Repeat(" ", indent) + p.render([]kdl.Node{{Name: e.key, Values: []string{e.value}}}, indent) + "\n"
		return p.insert(offset, text), true, nil
	case 1:
		f := fields[0]
		if len(f.Children) > 0 {
			return nil, false, fmt.Errorf("%s: %q is a block, not a value", t, e.key)
		}
		if len(f.Values) == 1 && f.Values[0] == e.value {
			return src, false, nil
		}
		if e.value == "" {
			out, err := p.removeLine(f.Start, f.End)
			return out, err == nil, err
		}
		text := p.render([]kdl.Node{{Name: e.key, Values: []string{e.value}}}, p.indentAt(f.Start))
		return p.replace(f.Start, f.End, text), true, nil
	}
	return nil, false, fmt.Errorf("%s declares %q twice: delete one, then edit", t, e.key)
}

// editList applies a list change: set, then add, then rm. The field is one
// block of nodes, so the whole block is rewritten and a comment inside it goes
// with it.
func editList(src []byte, t target, e listEdit) ([]byte, bool, error) {
	p, err := parseEditPlan(src)
	if err != nil {
		return nil, false, err
	}
	obj, err := p.object(t)
	if err != nil {
		return nil, false, err
	}
	editor, err := listEditorFor(e.key)
	if err != nil {
		return nil, false, err
	}
	fields := fieldsOf(obj, e.key)
	if len(fields) > 1 && !contiguous(obj, fields) {
		return nil, false, fmt.Errorf("%s: %s is split across the block: join the %s lines, then edit", t, e.key, e.key)
	}
	current, err := editor.read(nodesOf(fields))
	if err != nil {
		return nil, false, fmt.Errorf("%s: %v", t, err)
	}
	next, missing, err := buildList(current, e, editor.parse)
	if err != nil {
		return nil, false, err
	}
	if len(missing) > 0 {
		return nil, false, fmt.Errorf("%s: %s does not list %q", t, e.key, missing[0])
	}
	if slices.Equal(current, next) && (len(fields) > 0 || len(next) == 0) {
		return src, false, nil
	}

	rendered, err := editor.write(next)
	if err != nil {
		return nil, false, err
	}
	if len(fields) == 0 {
		offset, indent, err := p.insertPoint(obj)
		if err != nil {
			return nil, false, err
		}
		return p.insert(offset, strings.Repeat(" ", indent)+p.render(rendered, indent)+"\n"), true, nil
	}
	first, last := fields[0], fields[len(fields)-1]
	if len(rendered) == 0 {
		out, err := p.removeBlock(first, last)
		return out, err == nil, err
	}
	text := p.render(rendered, p.indentAt(first.Start))
	return p.replace(first.Start, last.End, text), true, nil
}

func nodesOf(fields []*kdl.Node) []kdl.Node {
	out := make([]kdl.Node, 0, len(fields))
	for _, f := range fields {
		out = append(out, *f)
	}
	return out
}

// contiguous reports whether the fields are neighbouring children, so one span
// covers them and nothing else.
func contiguous(obj *kdl.Node, fields []*kdl.Node) bool {
	first := -1
	for i := range obj.Children {
		if &obj.Children[i] == fields[0] {
			first = i
			break
		}
	}
	if first < 0 || first+len(fields) > len(obj.Children) {
		return false
	}
	for j, f := range fields {
		if &obj.Children[first+j] != f {
			return false
		}
	}
	return true
}

// replace swaps the bytes of one span, keeping everything around it.
func (p *kdlText) replace(start, end int, text string) []byte {
	return []byte(p.src[:start] + text + p.src[end:])
}

// insert writes text at offset. text ends with its own newline.
func (p *kdlText) insert(offset int, text string) []byte {
	return []byte(p.src[:offset] + text + p.src[offset:])
}

// render is a subtree as lines at one indent: Render gives the levels, and the
// caller sets where the first line starts.
func (p *kdlText) render(nodes []kdl.Node, indent int) string {
	text := strings.TrimSuffix(kdl.Render(nodes), "\n")
	if indent == 0 {
		return text
	}
	lines := strings.Split(text, "\n")
	for i := 1; i < len(lines); i++ {
		lines[i] = strings.Repeat(" ", indent) + lines[i]
	}
	return strings.Join(lines, "\n")
}

// insertPoint is where a new child goes: after the last sibling's line, or
// before the closing brace of an empty block.
func (p *kdlText) insertPoint(obj *kdl.Node) (int, int, error) {
	indent := p.childIndent(obj)
	if len(obj.Children) > 0 {
		last := obj.Children[len(obj.Children)-1]
		return p.lineEnd(last.End), indent, nil
	}
	closeAt := obj.End - 1
	if closeAt < 0 || closeAt >= len(p.src) || p.src[closeAt] != '}' {
		return 0, 0, fmt.Errorf("cannot place a new field: the block's end is not a closing brace")
	}
	if !strings.HasPrefix(strings.TrimSpace(p.line(closeAt)), "}") {
		return 0, 0, fmt.Errorf("the block is written on one line: add the field by hand")
	}
	return p.lineStart(closeAt), indent, nil
}

// childIndent is the indent of the block's children: the first child's, so a
// plan written with another indent stays as it is, else four spaces in.
func (p *kdlText) childIndent(obj *kdl.Node) int {
	if len(obj.Children) > 0 {
		return p.indentAt(obj.Children[0].Start)
	}
	return p.indentAt(obj.Start) + 4
}

// indentAt is the whitespace before offset on its own line, and 0 when the node
// does not start its line.
func (p *kdlText) indentAt(offset int) int {
	lead := p.src[p.lineStart(offset):offset]
	if strings.TrimLeft(lead, " \t") != "" {
		return 0
	}
	return len(lead)
}

// lineStart is the offset just past the newline before offset.
func (p *kdlText) lineStart(offset int) int {
	if i := strings.LastIndexByte(p.src[:offset], '\n'); i >= 0 {
		return i + 1
	}
	return 0
}

// lineEnd is the offset just past the newline that ends offset's line.
func (p *kdlText) lineEnd(offset int) int {
	if i := strings.IndexByte(p.src[offset:], '\n'); i >= 0 {
		return offset + i + 1
	}
	return len(p.src)
}

// line is the text of one line without its newline.
func (p *kdlText) line(offset int) string {
	return strings.TrimSuffix(p.src[p.lineStart(offset):p.lineEnd(offset)], "\n")
}

// removeLine deletes the whole line a node occupies. A node that shares its
// line is refused: deleting the line would delete a neighbour.
func (p *kdlText) removeLine(start, end int) ([]byte, error) {
	ls, le := p.lineStart(start), p.lineEnd(end)
	code := strings.TrimSuffix(p.src[ls:le], "\n")
	before, after := code[:start-ls], code[end-ls:]
	if strings.TrimSpace(before) != "" || !trailingComment(after) {
		return nil, fmt.Errorf("the field shares its line: delete it by hand")
	}
	return []byte(p.src[:ls] + p.src[le:]), nil
}

// removeBlock deletes the lines one list block occupies.
func (p *kdlText) removeBlock(first, last *kdl.Node) ([]byte, error) {
	ls, le := p.lineStart(first.Start), p.lineEnd(last.End)
	code := strings.TrimSuffix(p.src[ls:le], "\n")
	before, after := code[:first.Start-ls], code[last.End-ls:]
	if strings.TrimSpace(before) != "" || !trailingComment(after) {
		return nil, fmt.Errorf("the list shares its line: delete it by hand")
	}
	return []byte(p.src[:ls] + p.src[le:]), nil
}

// trailingComment reports whether what follows a node on its line is only a
// comment that ends there.
func trailingComment(s string) bool {
	t := strings.TrimSpace(s)
	if t == "" || strings.HasPrefix(t, "//") {
		return true
	}
	return strings.HasPrefix(t, "/*") && strings.Contains(t, "*/")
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

// buildList returns the list after the edit, and the first rm entry the list
// never had. canon puts a flag value in the list's canonical form, so a dep
// compares by value and an add that changes nothing is not a change.
func buildList(current []string, e listEdit, canon func(string) (string, error)) ([]string, []string, error) {
	out := slices.Clone(current)
	if e.set != nil {
		set, err := canonical(e.set, canon)
		if err != nil {
			return nil, nil, err
		}
		out = set
	}
	add, err := canonical(e.add, canon)
	if err != nil {
		return nil, nil, err
	}
	for _, v := range add {
		if !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	rm, err := canonical(e.rm, canon)
	if err != nil {
		return nil, nil, err
	}
	for _, v := range rm {
		if !slices.Contains(out, v) {
			return nil, []string{v}, nil
		}
		for i := len(out) - 1; i >= 0; i-- {
			if out[i] == v {
				out = slices.Delete(out, i, i+1)
			}
		}
	}
	return out, nil, nil
}

func canonical(values repeatable, canon func(string) (string, error)) ([]string, error) {
	if values == nil {
		return nil, nil
	}
	out := make([]string, 0, len(values))
	for _, v := range values {
		c, err := canon(v)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}
