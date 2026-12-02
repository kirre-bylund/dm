package cli

// The provision verb end to end, against a temp home and a temp checkout:
// copy install, the idempotent second run, --print, --check with its stale and
// foreign states, --uninstall, the claude adapter, and the refusals. Every test
// moves HOME and the working directory, so none runs parallel and none touches
// the operator's harnesses.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"dm/internal/testutil"
)

// provisionFixture is a temp checkout and a temp home with a pi tree, entered
// as the working directory and HOME.
type provisionFixture struct {
	home string
	repo string
}

const (
	extensionPath    = "skills/dm-agent/dm-agent.ts"
	dungeonWatchPath = "skills/dungeon/dungeon-watch.ts"
	fleetSkillPath   = "skills/dm-fleet/SKILL.md"
	dungeonSkillPath = "skills/dungeon/SKILL.md"

	piDir         = ".pi/agent"
	extensionFile = ".pi/agent/extensions/dm-agent.ts"
	watchFile     = ".pi/agent/extensions/dungeon-watch.ts"
	fleetSkill    = ".pi/agent/skills/dm-fleet/SKILL.md"
	dungeonSkill  = ".pi/agent/skills/dungeon/SKILL.md"
	stampFile     = ".pi/agent/.dm-provision.json"
)

func newProvisionFixture(t *testing.T) provisionFixture {
	t.Helper()
	f := provisionFixture{home: t.TempDir(), repo: t.TempDir()}
	for _, path := range []string{extensionPath, dungeonWatchPath, fleetSkillPath, dungeonSkillPath} {
		full := filepath.Join(f.repo, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("kit\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(f.home, piDir), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", f.home)
	t.Chdir(f.repo)
	return f
}

// claude adds a Claude Code tree to the fixture home.
func (f provisionFixture) claude(t *testing.T) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(f.home, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
}

// read returns a file under the fixture home.
func (f provisionFixture) read(t *testing.T, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(f.home, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	return string(b)
}

// exists reports whether a path under the fixture home is there.
func (f provisionFixture) exists(rel string) bool {
	_, err := os.Lstat(filepath.Join(f.home, filepath.FromSlash(rel)))
	return err == nil
}

// stamp is the record a copy install leaves, as this test reads it.
type stamp struct {
	Harness string `json:"harness"`
	Version string `json:"version"`
	Commit  string `json:"commit"`
	Files   []struct {
		Path string `json:"path"`
		Sum  string `json:"sum"`
	} `json:"files"`
}

func (f provisionFixture) stamp(t *testing.T) stamp {
	t.Helper()
	var s stamp
	if err := json.Unmarshal([]byte(f.read(t, stampFile)), &s); err != nil {
		t.Fatalf("stamp: %v", err)
	}
	return s
}

func (f provisionFixture) writeStamp(t *testing.T, s stamp) {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.home, filepath.FromSlash(stampFile)), b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// digestOf is the sha256 a stamp records for a body. A test forges an older
// install by writing the file and recording the digest it has.
func digestOf(body string) string {
	sum := sha256.Sum256([]byte(body))
	return hex.EncodeToString(sum[:])
}

// runProvisionVerb runs the verb and keeps every line it printed.
func runProvisionVerb(t *testing.T, argv ...string) (string, error) {
	t.Helper()
	var runErr error
	out := testutil.CaptureStdout(t, func() { runErr = Run(argv) })
	return out, runErr
}

// TestProvisionCopiesTheKit proves the default run writes the embedded kit into
// the pi tree, stamps the harness, and that a second run changes nothing.
func TestProvisionCopiesTheKit(t *testing.T) {
	f := newProvisionFixture(t)
	out, err := runProvisionVerb(t, "provision")
	if err != nil {
		t.Fatalf("dm provision: %v", err)
	}
	if got := strings.Count(out, "created"); got != 4 {
		t.Errorf("dm provision printed %q, want four created lines", out)
	}
	if !strings.HasPrefix(out, "pi\t") {
		t.Errorf("dm provision does not name the harness: %q", out)
	}
	for _, rel := range []string{extensionFile, watchFile, fleetSkill, dungeonSkill} {
		if !f.exists(rel) {
			t.Errorf("dm provision did not write %s", rel)
		}
	}
	if got := f.read(t, fleetSkill); !strings.Contains(got, "dm-fleet") || strings.TrimSpace(got) == "kit" {
		t.Errorf("the installed skill is not the embedded one: %q", got)
	}
	s := f.stamp(t)
	if s.Harness != "pi" || s.Version == "" || s.Commit == "" {
		t.Errorf("stamp = %+v, want the harness and the binary", s)
	}
	// Six files: the two extensions, dm-fleet's two, and the dungeon skill's
	// SKILL.md and watch extension.
	if len(s.Files) != 6 {
		t.Errorf("stamp holds %d files, want 6", len(s.Files))
	}

	out, err = runProvisionVerb(t, "provision")
	if err != nil {
		t.Fatalf("second dm provision: %v", err)
	}
	if got := strings.Count(out, "unchanged"); got != 4 {
		t.Errorf("second dm provision printed %q, want four unchanged lines", out)
	}
	if strings.Contains(out, "created") || strings.Contains(out, "replaced") {
		t.Errorf("second dm provision claims a change: %q", out)
	}
}

// TestProvisionCopiesIntoClaudeToo proves the adapter seam: a machine with both
// harnesses gets the two skills in Claude and no extension there.
func TestProvisionCopiesIntoClaudeToo(t *testing.T) {
	f := newProvisionFixture(t)
	f.claude(t)
	out, err := runProvisionVerb(t, "provision")
	if err != nil {
		t.Fatalf("dm provision: %v", err)
	}
	if got := strings.Count(out, "created"); got != 6 {
		t.Errorf("dm provision printed %q, want six created lines", out)
	}
	for _, rel := range []string{".claude/skills/dm-fleet/SKILL.md", ".claude/skills/dungeon/SKILL.md"} {
		if !f.exists(rel) {
			t.Errorf("dm provision did not write %s", rel)
		}
	}
	if f.exists(".claude/extensions") {
		t.Error("dm provision gave claude an extension directory")
	}
	if got := f.read(t, ".claude/.dm-provision.json"); !strings.Contains(got, `"claude"`) {
		t.Errorf("claude stamp does not name claude: %q", got)
	}
}

// TestProvisionPrintWritesNothing proves --print reports both harnesses and
// leaves the targets alone.
func TestProvisionPrintWritesNothing(t *testing.T) {
	f := newProvisionFixture(t)
	f.claude(t)
	out, err := runProvisionVerb(t, "provision", "--print")
	if err != nil {
		t.Fatalf("dm provision --print: %v", err)
	}
	for _, rel := range []string{extensionFile, fleetSkill, ".claude/skills/dm-fleet/SKILL.md"} {
		if f.exists(rel) {
			t.Errorf("dm provision --print wrote %s", rel)
		}
	}
	for _, want := range []string{"pi\tmissing", "claude\tmissing", "the embedded kit"} {
		if !strings.Contains(out, want) {
			t.Errorf("dm provision --print does not carry %q: %q", want, out)
		}
	}
}

// TestProvisionCheckNamesEachBadTarget proves --check fails on a missing
// target, passes once the copy is in place, and names the harness.
func TestProvisionCheckNamesEachBadTarget(t *testing.T) {
	f := newProvisionFixture(t)
	out, err := runProvisionVerb(t, "provision", "--check")
	if err == nil {
		t.Fatal("dm provision --check passed on a missing install")
	}
	for _, want := range []string{"pi/dm-agent.ts (missing)", "pi/dm-fleet (missing)"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("check refusal misses %q: %v", want, err)
		}
	}
	if !strings.Contains(out, "missing") {
		t.Errorf("check printed no state line: %q", out)
	}

	// A regular file where the extension goes is foreign, never replaced.
	foreign := filepath.Join(f.home, extensionFile)
	if err := os.MkdirAll(filepath.Dir(foreign), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(foreign, []byte("mine\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := runProvisionVerb(t, "provision", "--check"); err == nil ||
		!strings.Contains(err.Error(), "pi/dm-agent.ts (foreign)") {
		t.Fatalf("check over a regular file = %v, want a foreign refusal", err)
	}
	if b, err := os.ReadFile(foreign); err != nil || string(b) != "mine\n" {
		t.Fatalf("check disturbed the regular file: %q, %v", b, err)
	}
	if _, err := runProvisionVerb(t, "provision"); err == nil {
		t.Fatal("dm provision overwrote a foreign file")
	}
}

// TestProvisionCheckReportsStale proves the new state reaches the verb: files
// an older dm wrote read stale, and the check refuses them by name.
func TestProvisionCheckReportsStale(t *testing.T) {
	f := newProvisionFixture(t)
	if _, err := runProvisionVerb(t, "provision"); err != nil {
		t.Fatalf("dm provision: %v", err)
	}
	fleet := filepath.Join(f.home, filepath.FromSlash(fleetSkill))
	if err := os.WriteFile(fleet, []byte("old skill\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := f.stamp(t)
	s.Version, s.Commit = "0.0.1", "deadbee"
	for i := range s.Files {
		if s.Files[i].Path == "skills/dm-fleet/SKILL.md" {
			s.Files[i].Sum = digestOf("old skill\n")
		}
	}
	f.writeStamp(t, s)

	if _, err := runProvisionVerb(t, "provision", "--check"); err == nil ||
		!strings.Contains(err.Error(), "pi/dm-fleet (stale)") {
		t.Fatalf("check over an older install = %v, want a stale refusal", err)
	}
	out, err := runProvisionVerb(t, "provision")
	if err != nil {
		t.Fatalf("dm provision: %v", err)
	}
	if !strings.Contains(out, "replaced") {
		t.Errorf("refresh printed %q, want a replaced line", out)
	}
	if got := f.read(t, fleetSkill); got == "old skill\n" {
		t.Error("dm provision left the stale skill in place")
	}
}

// TestProvisionCheckExitsClean proves every target in place is a silent success.
func TestProvisionCheckExitsClean(t *testing.T) {
	newProvisionFixture(t)
	if _, err := runProvisionVerb(t, "provision"); err != nil {
		t.Fatalf("dm provision: %v", err)
	}
	out, err := runProvisionVerb(t, "provision", "--check")
	if err != nil {
		t.Fatalf("dm provision --check after apply: %v", err)
	}
	if got := strings.Count(out, "ok"); got != 4 {
		t.Errorf("check printed %q, want four ok lines", out)
	}
}

// TestProvisionUninstallRemovesTheCopies proves --uninstall takes the files and
// the stamp away, and leaves a hand-written skill directory beside them.
func TestProvisionUninstallRemovesTheCopies(t *testing.T) {
	f := newProvisionFixture(t)
	mine := filepath.Join(f.home, ".pi/agent/skills/mine")
	if err := os.MkdirAll(mine, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mine, "SKILL.md"), []byte("mine\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := runProvisionVerb(t, "provision"); err != nil {
		t.Fatalf("dm provision: %v", err)
	}
	out, err := runProvisionVerb(t, "provision", "--uninstall")
	if err != nil {
		t.Fatalf("dm provision --uninstall: %v", err)
	}
	if got := strings.Count(out, "removed"); got != 4 {
		t.Errorf("uninstall printed %q, want four removed lines", out)
	}
	for _, rel := range []string{extensionFile, watchFile, fleetSkill, dungeonSkill, stampFile} {
		if f.exists(rel) {
			t.Errorf("uninstall left %s", rel)
		}
	}
	if !f.exists(".pi/agent/skills/mine/SKILL.md") {
		t.Error("uninstall removed a skill directory it did not make")
	}
}

// TestProvisionUninstallKeepsAFileItDidNotMake proves an edited file is kept and
// reported, and the stamp stays because a file it names is still there.
func TestProvisionUninstallKeepsAFileItDidNotMake(t *testing.T) {
	f := newProvisionFixture(t)
	if _, err := runProvisionVerb(t, "provision"); err != nil {
		t.Fatalf("dm provision: %v", err)
	}
	edited := filepath.Join(f.home, filepath.FromSlash(fleetSkill))
	if err := os.WriteFile(edited, []byte("mine\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := runProvisionVerb(t, "provision", "--uninstall")
	if err != nil {
		t.Fatalf("dm provision --uninstall: %v", err)
	}
	if !strings.Contains(out, "kept") || !strings.Contains(out, "removed") {
		t.Errorf("uninstall printed %q, want a kept and a removed line", out)
	}
	if b, err := os.ReadFile(edited); err != nil || string(b) != "mine\n" {
		t.Fatalf("uninstall took the edited file: %q, %v", b, err)
	}
	if !f.exists(stampFile) {
		t.Error("uninstall dropped the stamp with a kept file")
	}
}

// TestProvisionNeedsNoCheckout proves a tarball install works: the kit comes
// from the binary, so the verb runs anywhere.
func TestProvisionNeedsNoCheckout(t *testing.T) {
	f := newProvisionFixture(t)
	t.Chdir(t.TempDir())
	out, err := runProvisionVerb(t, "provision")
	if err != nil {
		t.Fatalf("dm provision outside a checkout: %v", err)
	}
	if got := strings.Count(out, "created"); got != 4 {
		t.Errorf("dm provision printed %q, want four created lines", out)
	}
	if !f.exists(dungeonSkill) {
		t.Error("dm provision outside a checkout installed no skill")
	}
}

// TestProvisionRefusesWithoutAHarness proves a machine with neither tree is a
// named refusal that says which directories it looked for.
func TestProvisionRefusesWithoutAHarness(t *testing.T) {
	newProvisionFixture(t)
	if err := os.RemoveAll(filepath.Join(os.Getenv("HOME"), ".pi")); err != nil {
		t.Fatal(err)
	}
	_, err := runProvisionVerb(t, "provision")
	if err == nil {
		t.Fatal("dm provision with no harness tree was accepted")
	}
	for _, want := range []string{"no harness directory", ".pi/agent", ".claude"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("refusal misses %q: %v", want, err)
		}
	}
}

// TestProvisionRefusesTwoActions proves the three flags are exclusive.
func TestProvisionRefusesTwoActions(t *testing.T) {
	newProvisionFixture(t)
	for _, argv := range [][]string{
		{"provision", "--check", "--print"},
		{"provision", "--check", "--uninstall"},
		{"provision", "--print", "--uninstall"},
	} {
		_, err := runProvisionVerb(t, argv...)
		if err == nil || !strings.Contains(err.Error(), "exclusive") {
			t.Fatalf("dm %v = %v, want an exclusivity refusal", argv, err)
		}
	}
}

// TestProvisionRefusesASurplusArgument proves the verb takes none.
func TestProvisionRefusesASurplusArgument(t *testing.T) {
	newProvisionFixture(t)
	_, err := runProvisionVerb(t, "provision", "extra")
	if err == nil || !strings.Contains(err.Error(), "unexpected argument") {
		t.Fatalf("dm provision extra = %v, want a surplus-positional refusal", err)
	}
}
