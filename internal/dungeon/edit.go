package dungeon

import (
	"dm/internal/plan"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// `dungeon edit` changes one field of one unit, or of one minion, in place.
//
// The plan is edited as text. A plan.yaml round trip drops the blank lines and
// rewraps every folded goal, so the diff would be the whole file; the plan.yaml tree
// is used only to find the lines a field occupies. Nothing is written unless the
// edited plan still parses and adds no finding: an edit that breaks the plan is
// a half-edit the next command would have to finish.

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
	src, err := os.ReadFile(*planPath)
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
// missing unit is refused the way check refuses it.
func validPlanBytes(planPath string, text []byte) (plan.Plan, []plan.Finding) {
	p, findings := plan.Decode(text)
	if len(findings) > 0 {
		return p, findings
	}
	if findings = plan.Validate(p); len(findings) > 0 {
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

// editScalar sets or, with an empty value, deletes one scalar field.
func editScalar(src []byte, t target, e scalarEdit) ([]byte, bool, error) {
	obj, lines, err := locate(src, t)
	if err != nil {
		return nil, false, err
	}
	field, found := mapField(obj, e.key)
	if found && field.value.Kind == yaml.ScalarNode && field.value.Value == e.value {
		return src, false, nil
	}
	if !found && e.value == "" {
		return src, false, nil
	}

	if isFlow(obj) {
		var value *yaml.Node
		if e.value != "" {
			value = scalarNode(e.value)
		}
		out, err := applyFlow(obj, lines, e.key, value)
		if err != nil {
			return nil, false, err
		}
		return joinLines(out), true, nil
	}

	indent := objectIndent(obj)
	if found {
		indent = field.key.Column - 1
	}
	var repl []string
	if e.value != "" {
		repl, err = scalarLines(e.key, e.value, indent)
		if err != nil {
			return nil, false, err
		}
	}
	out, err := applyBlock(lines, obj, e.key, repl)
	if err != nil {
		return nil, false, err
	}
	return joinLines(out), true, nil
}

// editList applies a list change: set, then add, then rm.
func editList(src []byte, t target, e listEdit) ([]byte, bool, error) {
	obj, lines, err := locate(src, t)
	if err != nil {
		return nil, false, err
	}
	spec := stringListSpec
	if e.key == "deps" {
		spec = depListSpec
	}
	field, found := mapField(obj, e.key)
	var current []string
	flow := false
	if found {
		if field.value.Kind != yaml.SequenceNode && !isNull(field.value) {
			return nil, false, fmt.Errorf("%s: %s is not a list", t, e.key)
		}
		current, err = spec.read(field.value)
		if err != nil {
			return nil, false, fmt.Errorf("%s: %v", t, err)
		}
		flow = field.value.Style&yaml.FlowStyle != 0
	}

	next, missing, err := buildList(current, e, spec.parse)
	if err != nil {
		return nil, false, err
	}
	if len(missing) > 0 {
		return nil, false, fmt.Errorf("%s: %s does not list %q", t, e.key, missing[0])
	}
	if slices.Equal(current, next) && (found || len(next) == 0) {
		return src, false, nil
	}

	if isFlow(obj) {
		var value *yaml.Node
		if len(next) > 0 {
			value, err = spec.node(next)
			if err != nil {
				return nil, false, err
			}
		}
		out, err := applyFlow(obj, lines, e.key, value)
		if err != nil {
			return nil, false, err
		}
		return joinLines(out), true, nil
	}

	indent := objectIndent(obj)
	if found {
		indent = field.key.Column - 1
	}
	var repl []string
	if len(next) > 0 {
		repl, err = spec.lines(e.key, next, indent, flow)
		if err != nil {
			return nil, false, err
		}
	}
	out, err := applyBlock(lines, obj, e.key, repl)
	if err != nil {
		return nil, false, err
	}
	return joinLines(out), true, nil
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
