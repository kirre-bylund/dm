package cli

// The refresh dm upgrade runs after it replaces the binary. The download needs
// the network, so the refresh is the half under test: every harness that
// carries a stamp follows the new binary, and one dm did not write is left
// alone.

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"dm/internal/provision"
	"dm/internal/version"
)

// upgradeHome is a home with both harness roots present.
func upgradeHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	for _, dir := range []string{
		filepath.Join(home, ".pi", "agent"),
		filepath.Join(home, ".claude"),
	} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return home
}

// copyInstall runs the copy install a release tarball does.
func copyInstall(t *testing.T, h provision.Harness) {
	t.Helper()
	p, err := provision.New("", h, provision.ModeCopy)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provision.Apply(p); err != nil {
		t.Fatal(err)
	}
}

// stampVersion reads the version the harness stamp records.
func stampVersion(t *testing.T, dir string) string {
	t.Helper()
	var s struct {
		Version string `json:"version"`
	}
	b, err := os.ReadFile(filepath.Join(dir, ".dm-provision.json"))
	if err != nil {
		t.Fatalf("read stamp: %v", err)
	}
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatalf("parse stamp: %v", err)
	}
	return s.Version
}

// setStampVersion ages the stamp, the way a binary that was replaced by a newer
// one leaves the version it wrote behind.
func setStampVersion(t *testing.T, dir, v string) {
	t.Helper()
	path := filepath.Join(dir, ".dm-provision.json")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read stamp: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("parse stamp: %v", err)
	}
	m["version"] = v
	out, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(out, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
}

// lineFor returns the first refresh line for a harness and artefact name.
func lineFor(t *testing.T, lines []refreshLine, harness, name string) refreshLine {
	t.Helper()
	for _, l := range lines {
		if l.Harness == harness && l.Name == name {
			return l
		}
	}
	t.Fatalf("no %s line for %q in %+v", harness, name, lines)
	return refreshLine{}
}

// TestUpgradeRefreshFollowsTheBinary is the main case: a stamped harness short
// a file is restored, a current one has its stamp moved to the new binary, and
// a foreign one is skipped without failing the upgrade.
func TestUpgradeRefreshFollowsTheBinary(t *testing.T) {
	home := upgradeHome(t)
	pi, claude := provision.Pi(home), provision.Claude(home)
	copyInstall(t, pi)
	copyInstall(t, claude)

	// pi loses one artefact: an install an older dm left short reads stale,
	// and the refresh restores it.
	gone := filepath.Join(pi.Dir, "extensions", "dm-agent.ts")
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}
	setStampVersion(t, pi.Dir, "0.0.1")

	// claude holds an edit: a hand copy, or a file the operator changed.
	edited := filepath.Join(claude.Dir, "skills", "dm-fleet", "SKILL.md")
	if err := os.WriteFile(edited, []byte("my own notes\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	lines, err := refreshProvision(home)
	if err != nil {
		t.Fatalf("refreshProvision: %v", err)
	}

	if got := lineFor(t, lines, "pi", "dm-agent.ts"); got.Action != string(provision.ActionCreated) {
		t.Errorf("pi dm-agent.ts is %q, want created: %+v", got.Action, lines)
	}
	if got := lineFor(t, lines, "claude", string(provision.HarnessForeign)); got.Action != refreshSkipped {
		t.Errorf("claude is %q, want skipped: %+v", got.Action, lines)
	}
	if state, err := provision.Installed(pi); err != nil || state != provision.HarnessCurrent {
		t.Errorf("pi is %q (%v), want current", state, err)
	}
	if state, err := provision.Installed(claude); err != nil || state != provision.HarnessForeign {
		t.Errorf("claude is %q (%v), want foreign", state, err)
	}
	if b, err := os.ReadFile(edited); err != nil || string(b) != "my own notes\n" {
		t.Errorf("the refresh touched an edited file: %q (%v)", b, err)
	}
	if got := stampVersion(t, pi.Dir); got != version.Version {
		t.Errorf("pi stamp version %q, want %q", got, version.Version)
	}
}

// TestUpgradeRefreshMovesACurrentStamp proves a harness whose files already
// match is still stamped with the binary that refreshed it: that is what stops
// the next upgrade from reading it as stale.
func TestUpgradeRefreshMovesACurrentStamp(t *testing.T) {
	home := upgradeHome(t)
	pi := provision.Pi(home)
	copyInstall(t, pi)
	setStampVersion(t, pi.Dir, "0.0.1")

	lines, err := refreshProvision(home)
	if err != nil {
		t.Fatalf("refreshProvision: %v", err)
	}
	if len(lines) == 0 {
		t.Fatal("a current harness printed no refresh line")
	}
	for _, l := range lines {
		if l.Action != string(provision.ActionUnchanged) {
			t.Errorf("%s is %q, want unchanged", l.Name, l.Action)
		}
	}
	if got := stampVersion(t, pi.Dir); got != version.Version {
		t.Errorf("stamp version %q, want %q", got, version.Version)
	}
}

// TestUpgradeRefreshLeavesAnAbsentHarnessAlone proves a harness dm never
// installed is skipped, and nothing is created there.
func TestUpgradeRefreshLeavesAnAbsentHarnessAlone(t *testing.T) {
	home := upgradeHome(t)
	lines, err := refreshProvision(home)
	if err != nil {
		t.Fatalf("refreshProvision: %v", err)
	}
	if len(lines) != 0 {
		t.Fatalf("lines %+v, want none", lines)
	}
	if _, err := os.Stat(filepath.Join(home, ".claude", "skills")); !os.IsNotExist(err) {
		t.Fatalf("the refresh created a skills directory in an uninstalled harness: %v", err)
	}
}

// TestUpgradeRefreshIsNotFatalOnAForeignHarness is the brief's rule in one
// assertion: an edited install does not make the upgrade fail.
func TestUpgradeRefreshIsNotFatalOnAForeignHarness(t *testing.T) {
	home := upgradeHome(t)
	pi := provision.Pi(home)
	copyInstall(t, pi)
	edited := filepath.Join(pi.Dir, "skills", "dungeon", "SKILL.md")
	if err := os.WriteFile(edited, []byte("edited\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	lines, err := refreshProvision(home)
	if err != nil {
		t.Fatalf("a foreign harness failed the refresh: %v", err)
	}
	if len(lines) != 1 || lines[0].Action != refreshSkipped {
		t.Fatalf("lines %+v, want one skipped row", lines)
	}
	if b, err := os.ReadFile(edited); err != nil || string(b) != "edited\n" {
		t.Errorf("the refresh wrote through an edited file: %q (%v)", b, err)
	}
}

// TestUpgradeRefreshPrintsOneRowPerArtefact proves the printed shape: the
// harness, the action, the artefact and the path, tab separated.
func TestUpgradeRefreshPrintsOneRowPerArtefact(t *testing.T) {
	lines := []refreshLine{
		{Harness: "pi", Action: "created", Name: "dm-agent.ts", Path: "/h/.pi/agent/extensions/dm-agent.ts"},
		{Harness: "claude", Action: refreshSkipped, Name: "foreign", Path: "/h/.claude"},
	}
	var buf bytes.Buffer
	printRefresh(&buf, lines)
	want := "pi\tcreated\tdm-agent.ts\t/h/.pi/agent/extensions/dm-agent.ts\n" +
		"claude\tskipped\tforeign\t/h/.claude\n"
	if got := buf.String(); got != want {
		t.Fatalf("printed\n%s\nwant\n%s", got, want)
	}
}
