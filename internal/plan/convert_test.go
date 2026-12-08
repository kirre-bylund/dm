package plan

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// equalPlans compares two plans with empty lists read as absent, which is what
// a KDL list of nothing means.
func equalPlans(a, b Plan) bool {
	return reflect.DeepEqual(normalizePlan(a), normalizePlan(b))
}

// convertPlanSource is a plan with a head comment above a node, a line comment
// beside one, and a comment after a node. Every one must survive the move.
const convertPlanSource = `# the encounter
encounter: enc # the name
repo: /repo
base: main
# the crew
minions:
  # the only writer
  - {id: w1, role: worker, worktree: w1} # its worktree
units:
  # one reviewable change
  - id: A
    minion: w1
    paths: [src/**]
    goal: Do the thing. # the goal
    accept: true
`

// writeConvertFixture writes a YAML plan under a fresh directory and returns
// the plan path.
func writeConvertFixture(t *testing.T, src string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "plan.yaml")
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestConvertWritesKDLAndRemovesYAML(t *testing.T) {
	yamlPath := writeConvertFixture(t, convertPlanSource)
	kdlPath, err := Convert(yamlPath)
	if err != nil {
		t.Fatalf("convert: %v", err)
	}
	if kdlPath != filepath.Join(filepath.Dir(yamlPath), "plan.kdl") {
		t.Fatalf("kdl path %q", kdlPath)
	}
	if _, err := os.Stat(yamlPath); !os.IsNotExist(err) {
		t.Fatalf("the YAML should be gone: %v", err)
	}
	data, err := os.ReadFile(kdlPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(data), "version 1\n") {
		t.Fatalf("the conversion must write version 1 first:\n%s", data)
	}
	p, findings, err := DecodeFile(kdlPath)
	if err != nil || len(findings) > 0 {
		t.Fatalf("the KDL does not read: %v %v", err, findings)
	}
	if p.Encounter != "enc" || len(p.Minions) != 1 || len(p.Units) != 1 {
		t.Fatalf("decoded model: %+v", p)
	}
	if p.Units[0].Goal != "Do the thing." || p.Units[0].Accept != "true" {
		t.Fatalf("unit: %+v", p.Units[0])
	}
	// The temp file the writer used is gone with the rename.
	left, err := filepath.Glob(filepath.Join(filepath.Dir(yamlPath), ".plan-*"))
	if err != nil || len(left) != 0 {
		t.Fatalf("temporary files left behind: %v %v", left, err)
	}
}

// The same YAML gives byte-identical KDL, so a conversion never surprises a
// review with a reshuffled file.
func TestConvertIsDeterministic(t *testing.T) {
	first := writeConvertFixture(t, convertPlanSource)
	second := writeConvertFixture(t, convertPlanSource)

	one, err := Convert(first)
	if err != nil {
		t.Fatal(err)
	}
	two, err := Convert(second)
	if err != nil {
		t.Fatal(err)
	}
	a, err := os.ReadFile(one)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(two)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a, b) {
		t.Fatalf("two conversions differ\nfirst:\n%s\nsecond:\n%s", a, b)
	}
}

func TestConvertCarriesComments(t *testing.T) {
	yamlPath := writeConvertFixture(t, convertPlanSource)
	kdlPath, err := Convert(yamlPath)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(kdlPath)
	if err != nil {
		t.Fatal(err)
	}
	got := string(data)
	for _, want := range []string{
		"// the encounter\nencounter \"enc\" // the name\n",
		"// the crew\n// the only writer\nminion \"w1\" {",
		"minion \"w1\" { // its worktree",
		"// one reviewable change\nunit \"A\" {",
		"goal \"Do the thing.\" // the goal\n",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("the conversion lost %q:\n%s", want, got)
		}
	}
	// The KDL is still the same model, comments and all.
	yamlModel, yamlFindings := Decode([]byte(convertPlanSource))
	if len(yamlFindings) > 0 {
		t.Fatalf("fixture does not decode: %v", yamlFindings)
	}
	kdlModel, findings, err := DecodeFile(kdlPath)
	if err != nil || len(findings) > 0 {
		t.Fatalf("KDL does not read: %v %v", err, findings)
	}
	if !equalPlans(yamlModel, kdlModel) {
		t.Fatalf("models differ\nYAML: %+v\n KDL: %+v", yamlModel, kdlModel)
	}
}

// A plan the model refuses stays YAML. The finding names the line, exactly as
// it did before the plan was ever offered for conversion.
func TestConvertLeavesARefusedPlanAsYAML(t *testing.T) {
	src := strings.Replace(convertPlanSource, "minion: w1", "minion: ghost", 1)
	yamlPath := writeConvertFixture(t, src)

	resolved, converted, err := Resolve(yamlPath)
	if err != nil || converted {
		t.Fatalf("a refused plan must not convert: %q %v %v", resolved, converted, err)
	}
	if resolved != yamlPath {
		t.Fatalf("resolved %q, want the YAML", resolved)
	}
	if _, err := Convert(yamlPath); err == nil || !strings.Contains(err.Error(), "ghost") {
		t.Fatalf("Convert should refuse with the finding: %v", err)
	}
	if _, err := os.Stat(yamlPath); err != nil {
		t.Fatalf("the YAML must stay: %v", err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(yamlPath), "plan.kdl")); !os.IsNotExist(err) {
		t.Fatalf("no KDL should be written: %v", err)
	}
}

func TestConvertRefusesAnAnchorOrAlias(t *testing.T) {
	src := strings.Replace(convertPlanSource, "repo: /repo", "repo: &r /repo", 1)
	src = strings.Replace(src, "base: main", "base: *r", 1)
	yamlPath := writeConvertFixture(t, src)
	_, _, err := Resolve(yamlPath)
	if err == nil || !strings.Contains(err.Error(), "anchor") {
		t.Fatalf("an anchor must refuse the conversion: %v", err)
	}
	if _, err := os.Stat(yamlPath); err != nil {
		t.Fatalf("the YAML must stay: %v", err)
	}
}

// A comment on one item of a paths list has no KDL node of its own: dropping it
// would lose what the operator said, so the conversion refuses.
func TestConvertRefusesAnUnplaceableComment(t *testing.T) {
	src := strings.Replace(convertPlanSource, "    paths: [src/**]", "    paths:\n      - src/** # keep this\n      - lib/**", 1)
	yamlPath := writeConvertFixture(t, src)
	_, _, err := Resolve(yamlPath)
	if err == nil || !strings.Contains(err.Error(), "keep this") && !strings.Contains(err.Error(), "cannot place") {
		t.Fatalf("an unplaceable comment must refuse the conversion: %v", err)
	}
	if _, err := os.Stat(yamlPath); err != nil {
		t.Fatalf("the YAML must stay: %v", err)
	}
}

func TestConvertMovesTheStateHash(t *testing.T) {
	yamlPath := writeConvertFixture(t, convertPlanSource)
	yamlData, err := os.ReadFile(yamlPath)
	if err != nil {
		t.Fatal(err)
	}
	statePath := StatePath(yamlPath)
	st, _ := LoadState(statePath)
	st.Encounter = "enc"
	st.PlanHash = HashPlan(yamlData)
	if err := SaveState(statePath, st); err != nil {
		t.Fatal(err)
	}

	kdlPath, err := Convert(yamlPath)
	if err != nil {
		t.Fatal(err)
	}
	kdlData, err := os.ReadFile(kdlPath)
	if err != nil {
		t.Fatal(err)
	}
	st, err = LoadState(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if st.PlanHash != HashPlan(kdlData) {
		t.Fatalf("state hash %q, want the KDL hash %q", st.PlanHash, HashPlan(kdlData))
	}
}

func TestConvertLeavesADifferingStateHashAlone(t *testing.T) {
	yamlPath := writeConvertFixture(t, convertPlanSource)
	statePath := StatePath(yamlPath)
	st, _ := LoadState(statePath)
	st.Encounter = "enc"
	st.PlanHash = "not-the-yaml-hash"
	if err := SaveState(statePath, st); err != nil {
		t.Fatal(err)
	}
	if _, err := Convert(yamlPath); err != nil {
		t.Fatal(err)
	}
	st, err := LoadState(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if st.PlanHash != "not-the-yaml-hash" {
		t.Fatalf("a differing hash names a real edit and must stay: %q", st.PlanHash)
	}
}

func TestResolveForms(t *testing.T) {
	t.Run("a kdl plan is itself", func(t *testing.T) {
		dir := t.TempDir()
		kdl := filepath.Join(dir, "plan.kdl")
		if err := os.WriteFile(kdl, []byte("version 1\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		got, converted, err := Resolve(kdl)
		if err != nil || converted || got != kdl {
			t.Fatalf("Resolve(%q) = %q, %v, %v", kdl, got, converted, err)
		}
	})

	t.Run("a yaml plan converts", func(t *testing.T) {
		yamlPath := writeConvertFixture(t, convertPlanSource)
		got, converted, err := Resolve(yamlPath)
		if err != nil || !converted {
			t.Fatalf("Resolve: %q %v %v", got, converted, err)
		}
		if got != filepath.Join(filepath.Dir(yamlPath), "plan.kdl") {
			t.Fatalf("resolved %q", got)
		}
	})

	t.Run("a directory finds plan.kdl", func(t *testing.T) {
		dir := t.TempDir()
		kdl := filepath.Join(dir, "plan.kdl")
		if err := os.WriteFile(kdl, []byte("version 1\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		got, converted, err := Resolve(dir)
		if err != nil || converted || got != kdl {
			t.Fatalf("Resolve(%q) = %q, %v, %v", dir, got, converted, err)
		}
	})

	t.Run("an extensionless path finds plan.yaml and converts it", func(t *testing.T) {
		yamlPath := writeConvertFixture(t, convertPlanSource)
		dir := filepath.Dir(yamlPath)
		got, converted, err := Resolve(dir)
		if err != nil || !converted {
			t.Fatalf("Resolve(%q) = %q, %v, %v", dir, got, converted, err)
		}
		if got != filepath.Join(dir, "plan.kdl") {
			t.Fatalf("resolved %q", got)
		}
	})

	t.Run("a stale yaml path finds the kdl beside it", func(t *testing.T) {
		yamlPath := writeConvertFixture(t, convertPlanSource)
		if _, err := Convert(yamlPath); err != nil {
			t.Fatal(err)
		}
		got, converted, err := Resolve(yamlPath)
		if err != nil || !converted {
			t.Fatalf("Resolve(stale) = %q, %v, %v", got, converted, err)
		}
		if got != filepath.Join(filepath.Dir(yamlPath), "plan.kdl") {
			t.Fatalf("resolved %q", got)
		}
	})

	t.Run("both formats are refused naming both", func(t *testing.T) {
		dir := t.TempDir()
		kdl := filepath.Join(dir, "plan.kdl")
		yamlPath := filepath.Join(dir, "plan.yaml")
		for _, path := range []string{kdl, yamlPath} {
			if err := os.WriteFile(path, []byte("version 1\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		_, _, err := Resolve(kdl)
		if err == nil || !strings.Contains(err.Error(), kdl) || !strings.Contains(err.Error(), yamlPath) {
			t.Fatalf("both formats must be refused naming both: %v", err)
		}
	})

	t.Run("no plan in a directory", func(t *testing.T) {
		_, _, err := Resolve(t.TempDir())
		if err == nil || !strings.Contains(err.Error(), "holds no plan") {
			t.Fatalf("an empty directory must say so: %v", err)
		}
	})
}

func TestResolveDepPlanFindsTheKDL(t *testing.T) {
	dir := t.TempDir()
	local := filepath.Join(dir, ".dungeon", "local", "plan.kdl")
	other := filepath.Join(dir, ".dungeon", "other")
	for _, path := range []string{local, filepath.Join(other, "plan.kdl"), filepath.Join(dir, ".dungeon", "yamlonly", "plan.yaml")} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("version 1\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	cases := []struct{ name, plan string }{
		{"a converted yaml path", "../other/plan.yaml"},
		{"a directory", "../other"},
		{"a kdl path", "../other/plan.kdl"},
		{"a yaml plan that is not converted", "../yamlonly/plan.yaml"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			want := filepath.Join(other, "plan.kdl")
			if c.name == "a yaml plan that is not converted" {
				want = filepath.Join(dir, ".dungeon", "yamlonly", "plan.yaml")
			}
			if got := ResolveDepPlan(local, Dep{Plan: c.plan, Unit: "u"}); got != want {
				t.Fatalf("got %q, want %q", got, want)
			}
		})
	}
}

func TestDiscoveryRefusesBothFormats(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, ".dungeon", "enc")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"plan.kdl", "plan.yaml"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("version 1\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	found := DiscoverPlansIn(root)
	if len(found) != 1 {
		t.Fatalf("found %d encounters, want 1: %+v", len(found), found)
	}
	if found[0].Err == nil {
		t.Fatal("both formats must be listed as unreadable")
	}
	msg := found[0].Err.Error()
	if !strings.Contains(msg, "plan.kdl") || !strings.Contains(msg, "plan.yaml") {
		t.Fatalf("the refusal must name both: %q", msg)
	}
}

// A goal written as prose becomes a multi-line string with no blank line before
// its closer, and reads back as the same prose. A YAML block scalar keeps one
// trailing newline the KDL block cannot write, so the goal reads back without
// it and the conversion still accepts the plan.
func TestConvertWritesAProseGoalAsABlock(t *testing.T) {
	src := `encounter: enc
repo: /repo
base: main
minions:
  - {id: w1, role: worker, worktree: w1}
units:
  - id: A
    minion: w1
    paths: [src/**]
    goal: |
      Hold the door open.
      Say why it stays open.
    accept: true
`
	kdlPath, err := Convert(writeConvertFixture(t, src))
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(kdlPath)
	if err != nil {
		t.Fatal(err)
	}
	want := `    goal """
        Hold the door open.
        Say why it stays open.
    """
`
	if !strings.Contains(string(data), want) {
		t.Fatalf("the goal should be a multi-line block:\n%s", data)
	}
	p, findings, err := DecodeFile(kdlPath)
	if err != nil || len(findings) > 0 {
		t.Fatalf("the KDL does not read: %v %v", err, findings)
	}
	if got := p.Units[0].Goal; got != "Hold the door open.\nSay why it stays open." {
		t.Fatalf("goal round trip: got %q", got)
	}
}

// A long plan header holds paragraphs, blank `#` separator lines and a Spec
// line, and YAML gives the first paragraph to the document rather than to the
// first field. Every line converts, in the order it was written, blank lines
// included.
func TestConvertCarriesAPlanHeader(t *testing.T) {
	src := `# the encounter: one gate, two units

# Why: the gate refuses what nothing proved.
#
# - land-strict: a done unit with no accept is unproved.
#
# Report: .dungeon/plan-gate-design/reports/design-questions.md
# Spec: ~/.agents/store/plans/specs/dm/plan-gate/README.md
encounter: enc
repo: /repo
base: main
minions:
  - {id: w1, role: worker, worktree: w1}
units:
  - id: A
    minion: w1
    paths: [src/**]
    goal: Do the thing.
    accept: true
`
	kdlPath, err := Convert(writeConvertFixture(t, src))
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(kdlPath)
	if err != nil {
		t.Fatal(err)
	}
	want := `// the encounter: one gate, two units
version 1
// Why: the gate refuses what nothing proved.
//
// - land-strict: a done unit with no accept is unproved.
//
// Report: .dungeon/plan-gate-design/reports/design-questions.md
// Spec: ~/.agents/store/plans/specs/dm/plan-gate/README.md
encounter "enc"
`
	if !strings.HasPrefix(string(data), want) {
		t.Fatalf("the header did not survive in order:\n%s\nwant prefix:\n%s", data, want)
	}
	yamlModel, yamlFindings := Decode([]byte(src))
	if len(yamlFindings) > 0 {
		t.Fatalf("fixture does not decode: %v", yamlFindings)
	}
	kdlModel, findings, err := DecodeFile(kdlPath)
	if err != nil || len(findings) > 0 {
		t.Fatalf("KDL does not read: %v %v", err, findings)
	}
	if !equalPlans(yamlModel, kdlModel) {
		t.Fatalf("models differ\nYAML: %+v\n KDL: %+v", yamlModel, kdlModel)
	}
}

// A comment after the last field, separated by a blank line, belongs to the
// document too. It converts after the plan, where it was written.
func TestConvertCarriesATrailingComment(t *testing.T) {
	src := convertPlanSource + `
# a note after the plan
`
	kdlPath, err := Convert(writeConvertFixture(t, src))
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(kdlPath)
	if err != nil {
		t.Fatal(err)
	}
	got := string(data)
	if !strings.HasSuffix(got, "\n// a note after the plan\n") {
		t.Fatalf("the trailing comment must close the plan:\n%s", got)
	}
}
