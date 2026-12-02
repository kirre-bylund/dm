package provision

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"dm/internal/provision/kit"
	"dm/internal/version"
)

// fixture is a temp home with a pi tree and a temp repo root holding the
// artefacts. Tests never touch the real home or the real repo. copy is the
// default install, link is the checkout's own: both plans name the same home.
type fixture struct {
	home    string
	repo    string
	harness Harness
	copy    Plan
	link    Plan
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	repo := t.TempDir()
	home := t.TempDir()
	writeArtefacts(t, repo)
	h := Pi(home)
	if err := os.MkdirAll(h.Dir, 0o755); err != nil {
		t.Fatalf("harness dir: %v", err)
	}
	copyPlan, err := New(repo, h, ModeCopy)
	if err != nil {
		t.Fatalf("New copy: %v", err)
	}
	linkPlan, err := New(repo, h, ModeLink)
	if err != nil {
		t.Fatalf("New link: %v", err)
	}
	return fixture{home: home, repo: repo, harness: h, copy: copyPlan, link: linkPlan}
}

func writeArtefacts(t *testing.T, repo string) {
	t.Helper()
	writeFile(t, filepath.Join(repo, extensionSource), "export {};\n")
	writeFile(t, filepath.Join(repo, dungeonWatchSource), "export {};\n")
	writeFile(t, filepath.Join(repo, skillSource, "SKILL.md"), "---\nname: dm-fleet\n---\n")
	writeFile(t, filepath.Join(repo, dungeonSource, "SKILL.md"), "---\nname: dungeon\n---\n")
}

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func statusOf(t *testing.T, statuses []Status, name string) Status {
	t.Helper()
	for _, s := range statuses {
		if s.Target.Name == name {
			return s
		}
	}
	t.Fatalf("no status for %s", name)
	return Status{}
}

func changeOf(t *testing.T, changes []Change, name string) Change {
	t.Helper()
	for _, c := range changes {
		if c.Target.Name == name {
			return c
		}
	}
	t.Fatalf("no change for %s", name)
	return Change{}
}

func actionsOf(changes []Change) []Action {
	out := make([]Action, 0, len(changes))
	for _, c := range changes {
		out = append(out, c.Action)
	}
	return out
}

// targetOf returns the plan target with the name a harness sees.
func targetOf(t *testing.T, p Plan, name string) Target {
	t.Helper()
	for _, target := range p.Targets {
		if target.Name == name {
			return target
		}
	}
	t.Fatalf("no target named %s", name)
	return Target{}
}

// installed reads a file the copy install wrote, under the harness directory.
func installed(t *testing.T, f fixture, file File) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(f.harness.Dir, filepath.FromSlash(file.Path)))
	if err != nil {
		t.Fatalf("read %s: %v", file.Path, err)
	}
	return b
}

// embedded reads the bytes the binary carries, the expectation a copy install
// must meet.
func embedded(t *testing.T, name string) []byte {
	t.Helper()
	b, err := fs.ReadFile(kit.FS, name)
	if err != nil {
		t.Fatalf("embed %s: %v", name, err)
	}
	return b
}

func readStampFile(t *testing.T, dir string) stamp {
	t.Helper()
	s, err := readStamp(dir)
	if err != nil {
		t.Fatalf("stamp: %v", err)
	}
	return s
}

func writeStampFile(t *testing.T, dir string, s stamp) {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, stampName), b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestProvisionNamesFourTargets(t *testing.T) {
	f := newFixture(t)
	if got := len(f.copy.Targets); got != 4 {
		t.Fatalf("targets = %d, want 4", got)
	}
	want := []struct{ name, link, source string }{
		{
			"dm-agent.ts",
			filepath.Join(f.home, ".pi/agent/extensions/dm-agent.ts"),
			filepath.Join(f.repo, "skills/dm-agent/dm-agent.ts"),
		},
		{
			"dungeon-watch.ts",
			filepath.Join(f.home, ".pi/agent/extensions/dungeon-watch.ts"),
			filepath.Join(f.repo, "skills/dungeon/dungeon-watch.ts"),
		},
		{
			"dm-fleet",
			filepath.Join(f.home, ".pi/agent/skills/dm-fleet"),
			filepath.Join(f.repo, "skills/dm-fleet"),
		},
		{
			"dungeon",
			filepath.Join(f.home, ".pi/agent/skills/dungeon"),
			filepath.Join(f.repo, "skills/dungeon"),
		},
	}
	for i, w := range want {
		got := f.copy.Targets[i]
		if got.Name != w.name || got.Link != w.link || got.Source != w.source {
			t.Errorf("target %d = %+v, want %s -> %s named %s", i, got, w.link, w.source, w.name)
		}
	}
	if f.copy.Mode != ModeCopy {
		t.Errorf("default plan mode = %s, want copy", f.copy.Mode)
	}
	if f.copy.RepoRoot != f.repo {
		t.Errorf("repo root = %s, want %s", f.copy.RepoRoot, f.repo)
	}
	// Every target names the files it installs, relative to the harness.
	for _, target := range f.copy.Targets {
		if len(target.Files) == 0 {
			t.Errorf("%s installs no file", target.Name)
		}
		for _, file := range target.Files {
			if filepath.IsAbs(file.Path) || strings.Contains(file.Path, "..") {
				t.Errorf("%s installs %q, want a path under the harness", target.Name, file.Path)
			}
			if len(file.Sum) != 64 {
				t.Errorf("%s/%s sum = %q, want a hex sha256", target.Name, file.Path, file.Sum)
			}
		}
	}
}

// TestProvisionClaudeSkillsOnly proves the second adapter the spec asked for:
// Claude reads the skills layout, carries no extension, and installs both
// skills side by side.
func TestProvisionClaudeSkillsOnly(t *testing.T) {
	repo, home := t.TempDir(), t.TempDir()
	h := Claude(home)
	if err := os.MkdirAll(h.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p, err := New(repo, h, ModeCopy)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if len(p.Targets) != 2 {
		t.Fatalf("targets = %d, want the two skills", len(p.Targets))
	}
	for _, target := range p.Targets {
		if target.Kind != KindSkill {
			t.Errorf("%s kind = %s, want skill", target.Name, target.Kind)
		}
		if want := filepath.Join(home, ".claude", "skills", target.Name); target.Link != want {
			t.Errorf("%s link = %s, want %s", target.Name, target.Link, want)
		}
	}
	if _, err := Apply(p); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	for _, name := range []string{"dm-fleet", "dungeon"} {
		if _, err := os.Stat(filepath.Join(home, ".claude/skills", name, "SKILL.md")); err != nil {
			t.Errorf("claude skill %s: %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(home, ".claude/extensions")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("claude got an extension directory: %v", err)
	}
	if s := readStampFile(t, h.Dir); s.Harness != "claude" {
		t.Errorf("stamp harness = %q, want claude", s.Harness)
	}
}

func TestProvisionHarnessesListsEveryAdapter(t *testing.T) {
	got := Harnesses("/home/op")
	if len(got) != 2 {
		t.Fatalf("harnesses = %d, want pi and claude", len(got))
	}
	if got[0].Name != "pi" || got[1].Name != "claude" {
		t.Fatalf("harnesses = %s, %s; want pi, claude", got[0].Name, got[1].Name)
	}
	if want := filepath.Join("/home/op", ".claude"); got[1].Dir != want {
		t.Errorf("claude dir = %s, want %s", got[1].Dir, want)
	}
}

func TestProvisionRefusesUnknownMode(t *testing.T) {
	h := Pi(t.TempDir())
	if err := os.MkdirAll(h.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := New(t.TempDir(), h, Mode("teleport")); err == nil {
		t.Fatal("New with an unknown mode succeeded, want a refusal")
	}
}

func TestProvisionRefusesEmptyPlan(t *testing.T) {
	repo := t.TempDir()
	writeArtefacts(t, repo)
	if _, err := New(repo, Harness{Name: "acme", Dir: t.TempDir()}, ModeLink); err == nil {
		t.Fatal("New with no mount succeeded, want a refusal")
	}
	h := Harness{Name: "acme", Dir: t.TempDir(), Mounts: []Mount{{Kind: "widget", Dir: t.TempDir(), Name: "w"}}}
	if _, err := New(repo, h, ModeLink); err == nil {
		t.Fatal("New with an unknown artefact kind succeeded, want a refusal")
	}
}

func TestProvisionRefusesAbsentHarness(t *testing.T) {
	repo := t.TempDir()
	writeArtefacts(t, repo)
	for _, mode := range []Mode{ModeCopy, ModeLink} {
		if _, err := New(repo, Pi(t.TempDir()), mode); !errors.Is(err, ErrNoHarness) {
			t.Errorf("New %s with no harness dir = %v, want ErrNoHarness", mode, err)
		}
	}
}

func TestProvisionRefusesHarnessFile(t *testing.T) {
	repo := t.TempDir()
	writeArtefacts(t, repo)
	file := filepath.Join(t.TempDir(), "not-a-dir")
	writeFile(t, file, "x")
	h := Harness{Name: "pi", Dir: file, Mounts: []Mount{
		{Kind: KindExtension, Dir: filepath.Join(file, "ext"), Name: "dm-agent.ts"},
		{Kind: KindSkill, Dir: filepath.Join(file, "skills"), Name: "dm-fleet"},
	}}
	if _, err := New(repo, h, ModeCopy); !errors.Is(err, ErrNoHarness) {
		t.Fatalf("New over a file = %v, want ErrNoHarness", err)
	}
}

// TestProvisionCopyWritesTheKit proves the default install writes the bytes the
// binary carries, leaves the stamp the next run reads, and does it twice
// without touching anything the second time.
func TestProvisionCopyWritesTheKit(t *testing.T) {
	f := newFixture(t)
	changes, err := Apply(f.copy)
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if got := actionsOf(changes); len(got) != 4 {
		t.Fatalf("first apply = %v, want four changes", got)
	}
	for _, c := range changes {
		if c.Action != ActionCreated {
			t.Errorf("first apply of %s = %s, want created", c.Target.Name, c.Action)
		}
	}
	for _, target := range f.copy.Targets {
		for _, file := range target.Files {
			got := installed(t, f, file)
			if !strings.HasSuffix(file.from, filepath.Base(file.Path)) {
				t.Errorf("%s comes from %s, want a path that names it", file.Path, file.from)
			}
			want, err := fs.ReadFile(kit.FS, file.from)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != string(want) {
				t.Errorf("%s differs from the embedded %s", file.Path, file.from)
			}
		}
	}
	statuses, err := Check(f.copy)
	if err != nil || !OK(statuses) {
		t.Fatalf("check after apply = %+v, %v; want all ok", statuses, err)
	}
	changes, err = Apply(f.copy)
	if err != nil {
		t.Fatalf("second Apply: %v", err)
	}
	for _, c := range changes {
		if c.Action != ActionUnchanged {
			t.Errorf("second apply of %s = %s, want unchanged", c.Target.Name, c.Action)
		}
	}
}

// TestProvisionCopyRecordsAStamp proves one record per harness names the
// binary, every file and its digest, so an upgrade and dm doctor can read what
// was installed without a checkout.
func TestProvisionCopyRecordsAStamp(t *testing.T) {
	f := newFixture(t)
	if _, err := Apply(f.copy); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	s := readStampFile(t, f.harness.Dir)
	if s.Harness != "pi" {
		t.Errorf("stamp harness = %q, want pi", s.Harness)
	}
	if s.Version != version.Version || s.Commit != version.Commit {
		t.Errorf("stamp = %s+%s, want %s+%s", s.Version, s.Commit, version.Version, version.Commit)
	}
	want := 0
	for _, target := range f.copy.Targets {
		want += len(target.Files)
	}
	if len(s.Files) != want {
		t.Fatalf("stamp holds %d files, want %d", len(s.Files), want)
	}
	for i := 1; i < len(s.Files); i++ {
		if s.Files[i-1].Path >= s.Files[i].Path {
			t.Errorf("stamp files are not sorted: %q then %q", s.Files[i-1].Path, s.Files[i].Path)
		}
	}
	for _, file := range s.Files {
		b, err := os.ReadFile(filepath.Join(f.harness.Dir, filepath.FromSlash(file.Path)))
		if err != nil {
			t.Fatalf("stamp names %s: %v", file.Path, err)
		}
		if digest(b) != file.Sum {
			t.Errorf("stamp sum for %s does not match the file it names", file.Path)
		}
	}
}

// TestProvisionCopyCheckStaleWhenANewerBinaryRuns proves the stale state: files
// an older dm wrote read stale, and apply brings them up to the running kit.
func TestProvisionCopyCheckStaleWhenANewerBinaryRuns(t *testing.T) {
	f := newFixture(t)
	if _, err := Apply(f.copy); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	target := targetOf(t, f.copy, "dm-fleet")
	file := target.Files[0]
	old := []byte("---\nname: dm-fleet\nversion: old\n---\n")
	if err := os.WriteFile(filepath.Join(f.harness.Dir, filepath.FromSlash(file.Path)), old, 0o644); err != nil {
		t.Fatal(err)
	}
	s := readStampFile(t, f.harness.Dir)
	s.Version, s.Commit = "0.0.1", "deadbee"
	for i := range s.Files {
		if s.Files[i].Path == file.Path {
			s.Files[i].Sum = digest(old)
		}
	}
	writeStampFile(t, f.harness.Dir, s)

	statuses, err := Check(f.copy)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if got := statusOf(t, statuses, "dm-fleet").State; got != StateStale {
		t.Fatalf("dm-fleet after an older install = %s, want stale", got)
	}
	if OK(statuses) {
		t.Fatal("OK = true with a stale copy")
	}
	changes, err := Apply(f.copy)
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if got := changeOf(t, changes, "dm-fleet").Action; got != ActionReplaced {
		t.Errorf("apply over a stale copy = %s, want replaced", got)
	}
	if got, want := installed(t, f, file), embedded(t, "dm-fleet/SKILL.md"); string(got) != string(want) {
		t.Errorf("apply left %q, want the embedded bytes", got)
	}
	statuses, err = Check(f.copy)
	if err != nil || !OK(statuses) {
		t.Fatalf("check after refresh = %+v, %v; want all ok", statuses, err)
	}
}

// TestProvisionCopyRefusesAnEditedFile proves an operator edit is foreign: check
// names it, and apply refuses the whole plan rather than overwrite it.
func TestProvisionCopyRefusesAnEditedFile(t *testing.T) {
	f := newFixture(t)
	if _, err := Apply(f.copy); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	target := targetOf(t, f.copy, "dm-fleet")
	file := target.Files[0]
	dest := filepath.Join(f.harness.Dir, filepath.FromSlash(file.Path))
	writeFile(t, dest, "mine\n")
	statuses, err := Check(f.copy)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if got := statusOf(t, statuses, "dm-fleet").State; got != StateForeign {
		t.Fatalf("edited copy = %s, want foreign", got)
	}
	if _, err := Apply(f.copy); !errors.Is(err, ErrForeignTarget) {
		t.Fatalf("apply over an edited copy = %v, want ErrForeignTarget", err)
	}
	if b, err := os.ReadFile(dest); err != nil || string(b) != "mine\n" {
		t.Fatalf("edited file changed: %q, %v", b, err)
	}
	if got := installed(t, f, targetOf(t, f.copy, "dm-agent.ts").Files[0]); len(got) == 0 {
		t.Error("apply wrote nothing, but the extension file is empty")
	}
}

// TestProvisionCopyRestoresAMissingFile proves an incomplete install is stale,
// not foreign, and apply puts the missing file back.
func TestProvisionCopyRestoresAMissingFile(t *testing.T) {
	f := newFixture(t)
	if _, err := Apply(f.copy); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	target := targetOf(t, f.copy, "dungeon")
	file := target.Files[1]
	dest := filepath.Join(f.harness.Dir, filepath.FromSlash(file.Path))
	if err := os.Remove(dest); err != nil {
		t.Fatal(err)
	}
	statuses, err := Check(f.copy)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if got := statusOf(t, statuses, "dungeon").State; got != StateStale {
		t.Fatalf("a short install = %s, want stale", got)
	}
	if _, err := Apply(f.copy); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if got, want := installed(t, f, file), embedded(t, "dungeon/dungeon-watch.ts"); string(got) != string(want) {
		t.Error("apply did not restore the missing file")
	}
}

// TestProvisionCopyReplacesACheckoutLink proves the migration path: a link an
// older provision made is stale, and the copy install replaces it without
// writing through it into the checkout.
func TestProvisionCopyReplacesACheckoutLink(t *testing.T) {
	f := newFixture(t)
	if _, err := Apply(f.link); err != nil {
		t.Fatalf("link Apply: %v", err)
	}
	checkoutFile := filepath.Join(f.repo, extensionSource)
	before, err := os.ReadFile(checkoutFile)
	if err != nil {
		t.Fatal(err)
	}
	statuses, err := Check(f.copy)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if got := statusOf(t, statuses, "dm-agent.ts").State; got != StateStale {
		t.Fatalf("a checkout link where a copy belongs = %s, want stale", got)
	}
	changes, err := Apply(f.copy)
	if err != nil {
		t.Fatalf("copy Apply: %v", err)
	}
	if got := changeOf(t, changes, "dm-agent.ts").Action; got != ActionReplaced {
		t.Errorf("copy over a link = %s, want replaced", got)
	}
	link := filepath.Join(f.home, ".pi/agent/extensions/dm-agent.ts")
	fi, err := os.Lstat(link)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode()&fs.ModeSymlink != 0 {
		t.Error("the checkout link survived the copy install")
	}
	if after, err := os.ReadFile(checkoutFile); err != nil || string(after) != string(before) {
		t.Error("the copy install wrote through the link into the checkout")
	}
	if got, want := installed(t, f, targetOf(t, f.copy, "dm-agent.ts").Files[0]), embedded(t, "dm-agent/dm-agent.ts"); string(got) != string(want) {
		t.Error("the installed extension is not the embedded copy")
	}
}

// TestProvisionCopyUninstallRemovesWhatItWrote proves an uninstall takes the
// files and the stamp away, and leaves the harness directory in place.
func TestProvisionCopyUninstallRemovesWhatItWrote(t *testing.T) {
	f := newFixture(t)
	if _, err := Apply(f.copy); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	changes, err := Remove(f.copy)
	if err != nil {
		t.Fatalf("Remove: %v", err)
	}
	for _, c := range changes {
		if c.Action != ActionRemoved {
			t.Errorf("remove of %s = %s, want removed", c.Target.Name, c.Action)
		}
	}
	for _, target := range f.copy.Targets {
		if _, err := os.Lstat(target.Link); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s survived remove: %v", target.Link, err)
		}
		for _, file := range target.Files {
			if _, err := os.Lstat(filepath.Join(f.harness.Dir, filepath.FromSlash(file.Path))); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("%s survived remove: %v", file.Path, err)
			}
		}
	}
	if _, err := os.Lstat(filepath.Join(f.harness.Dir, stampName)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the stamp survived remove: %v", err)
	}
	if _, err := os.Stat(f.harness.Dir); err != nil {
		t.Errorf("remove took the harness directory away: %v", err)
	}
	// The repo artefacts are never touched by a copy removal.
	if _, err := os.Stat(filepath.Join(f.repo, extensionSource)); err != nil {
		t.Errorf("remove deleted the repo artefact: %v", err)
	}
}

// TestProvisionCopyUninstallKeepsAnEditedFile proves a file the operator
// changed stays, the stamp stays with it, and the rest still goes.
func TestProvisionCopyUninstallKeepsAnEditedFile(t *testing.T) {
	f := newFixture(t)
	if _, err := Apply(f.copy); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	target := targetOf(t, f.copy, "dm-fleet")
	dest := filepath.Join(f.harness.Dir, filepath.FromSlash(target.Files[0].Path))
	writeFile(t, dest, "mine\n")
	changes, err := Remove(f.copy)
	if err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if got := changeOf(t, changes, "dm-fleet").Action; got != ActionKept {
		t.Errorf("remove over an edited skill = %s, want kept", got)
	}
	if got := changeOf(t, changes, "dm-agent.ts").Action; got != ActionRemoved {
		t.Errorf("remove of an untouched extension = %s, want removed", got)
	}
	if b, err := os.ReadFile(dest); err != nil || string(b) != "mine\n" {
		t.Fatalf("remove took the edited file: %q, %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(f.harness.Dir, stampName)); err != nil {
		t.Errorf("remove dropped the stamp with a kept file: %v", err)
	}
}

// TestProvisionCopyPrunesAFileTheKitDropped proves a file an earlier dm wrote
// and this kit no longer holds goes on the next apply, while an edit of it
// stays.
func TestProvisionCopyPrunesAFileTheKitDropped(t *testing.T) {
	f := newFixture(t)
	if _, err := Apply(f.copy); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	dropped := "skills/dm-fleet/OLD.md"
	dest := filepath.Join(f.harness.Dir, filepath.FromSlash(dropped))
	writeFile(t, dest, "old\n")
	s := readStampFile(t, f.harness.Dir)
	s.Files = append(s.Files, File{Path: dropped, Sum: digest([]byte("old\n"))})
	writeStampFile(t, f.harness.Dir, s)

	if _, err := Apply(f.copy); err != nil {
		t.Fatalf("second Apply: %v", err)
	}
	if _, err := os.Lstat(dest); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a file the kit dropped survived apply: %v", err)
	}
	s = readStampFile(t, f.harness.Dir)
	for _, file := range s.Files {
		if file.Path == dropped {
			t.Error("the new stamp still names the dropped file")
		}
	}
}

func TestProvisionLinkCreatesThenLeavesAlone(t *testing.T) {
	f := newFixture(t)
	changes, err := Apply(f.link)
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if got := actionsOf(changes); len(got) != 4 {
		t.Fatalf("first apply = %v, want four changes", got)
	}
	for _, c := range changes {
		if c.Action != ActionCreated {
			t.Errorf("first apply of %s = %s, want created", c.Target.Name, c.Action)
		}
	}
	for _, target := range f.link.Targets {
		points, err := os.Readlink(target.Link)
		if err != nil {
			t.Fatalf("readlink %s: %v", target.Link, err)
		}
		if points != target.Source {
			t.Errorf("%s -> %s, want %s", target.Link, points, target.Source)
		}
	}
	statuses, err := Check(f.link)
	if err != nil || !OK(statuses) {
		t.Fatalf("check after apply = %+v, %v; want all ok", statuses, err)
	}
	changes, err = Apply(f.link)
	if err != nil {
		t.Fatalf("second Apply: %v", err)
	}
	for _, c := range changes {
		if c.Action != ActionUnchanged {
			t.Errorf("second apply of %s = %s, want unchanged", c.Target.Name, c.Action)
		}
	}
}

// TestProvisionLinkIsTheCheckout proves a link plan names the checkout, and that
// it refuses a checkout missing an artefact rather than link a path that is not
// there.
func TestProvisionLinkIsTheCheckout(t *testing.T) {
	f := newFixture(t)
	for _, target := range f.link.Targets {
		if want := filepath.Join(f.repo, filepath.FromSlash(strings.TrimPrefix(target.Source, f.repo+"/"))); target.Source != want {
			t.Errorf("%s source = %s, want %s", target.Name, target.Source, want)
		}
	}
	if err := os.RemoveAll(filepath.Join(f.repo, skillSource)); err != nil {
		t.Fatal(err)
	}
	if _, err := New(f.repo, f.harness, ModeLink); err == nil {
		t.Fatal("New link with no skill in the checkout succeeded, want a refusal")
	}
}

// TestProvisionSecondHarness proves the seam the docs promise: a harness that is
// not pi, with one mount and no extension, gets a plan the rules carry out.
func TestProvisionSecondHarness(t *testing.T) {
	repo := t.TempDir()
	writeArtefacts(t, repo)
	home := t.TempDir()
	h := Harness{
		Name:   "acme",
		Dir:    home,
		Mounts: []Mount{{Kind: KindSkill, Dir: filepath.Join(home, "skills"), Name: "dm-fleet"}},
	}
	p, err := New(repo, h, ModeLink)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if len(p.Targets) != 1 {
		t.Fatalf("targets = %d, want the one skill mount", len(p.Targets))
	}
	got := p.Targets[0]
	if want := filepath.Join(home, "skills", "dm-fleet"); got.Link != want {
		t.Errorf("link = %s, want %s", got.Link, want)
	}
	changes, err := Apply(p)
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if len(changes) != 1 || changes[0].Action != ActionCreated {
		t.Fatalf("Apply = %+v, want one created link", changes)
	}
	statuses, err := Check(p)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if len(statuses) != 1 || statuses[0].State != StateOK {
		t.Fatalf("Check = %+v, want one ok link", statuses)
	}
}

func TestProvisionLinkCheckReportsMissing(t *testing.T) {
	f := newFixture(t)
	statuses, err := Check(f.link)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	for _, s := range statuses {
		if s.State != StateMissing {
			t.Errorf("%s = %s, want missing", s.Target.Link, s.State)
		}
		if s.Points != "" {
			t.Errorf("%s points at %q, want empty", s.Target.Link, s.Points)
		}
	}
	if OK(statuses) {
		t.Fatal("OK = true on a missing install")
	}
}

func TestProvisionLinkReplacesLinkThatPointsElsewhere(t *testing.T) {
	f := newFixture(t)
	stray := filepath.Join(f.home, "stray.ts")
	writeFile(t, stray, "stray")
	if err := os.MkdirAll(filepath.Dir(f.link.Targets[0].Link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(stray, f.link.Targets[0].Link); err != nil {
		t.Fatal(err)
	}
	changes, err := Apply(f.link)
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if changes[0].Action != ActionReplaced {
		t.Errorf("foreign link = %s, want replaced", changes[0].Action)
	}
	if changes[1].Action != ActionCreated {
		t.Errorf("missing link = %s, want created", changes[1].Action)
	}
	if body, err := os.ReadFile(stray); err != nil || string(body) != "stray" {
		t.Errorf("replaced link damaged the stray file: %q, %v", body, err)
	}
	statuses, err := Check(f.link)
	if err != nil || !OK(statuses) {
		t.Fatalf("check after replace = %+v, %v; want all ok", statuses, err)
	}
}

func TestProvisionLinkRefusesRegularFileAndWritesNothing(t *testing.T) {
	f := newFixture(t)
	writeFile(t, f.link.Targets[0].Link, "hand written")
	_, err := Apply(f.link)
	if !errors.Is(err, ErrForeignTarget) {
		t.Fatalf("Apply over a regular file = %v, want ErrForeignTarget", err)
	}
	if body, err := os.ReadFile(f.link.Targets[0].Link); err != nil || string(body) != "hand written" {
		t.Fatalf("regular file changed: %q, %v", body, err)
	}
	if _, err := os.Lstat(f.link.Targets[1].Link); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("apply wrote the second target after refusing: %v", err)
	}
}

func TestProvisionLinkCheckReportsDangling(t *testing.T) {
	f := newFixture(t)
	if _, err := Apply(f.link); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if err := os.RemoveAll(filepath.Join(f.repo, skillSource)); err != nil {
		t.Fatal(err)
	}
	statuses, err := Check(f.link)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	s := statusOf(t, statuses, "dm-fleet")
	if s.State != StateDangling {
		t.Errorf("dm-fleet = %s, want dangling", s.State)
	}
	if !strings.HasSuffix(s.Points, filepath.Join("skills", "dm-fleet")) {
		t.Errorf("dangling points = %q, want the repo skill path", s.Points)
	}
	if OK(statuses) {
		t.Error("OK = true with a dangling link")
	}
}

func TestProvisionLinkCheckReportsForeign(t *testing.T) {
	t.Run("regular file", func(t *testing.T) {
		f := newFixture(t)
		writeFile(t, f.link.Targets[0].Link, "hand written")
		statuses, err := Check(f.link)
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		if s := statusOf(t, statuses, "dm-agent.ts"); s.State != StateForeign {
			t.Errorf("regular file = %s, want foreign", s.State)
		}
		if OK(statuses) {
			t.Error("OK = true with a regular file at a target")
		}
	})
	t.Run("link outside the repo", func(t *testing.T) {
		f := newFixture(t)
		outside := filepath.Join(f.home, "elsewhere.ts")
		writeFile(t, outside, "x")
		if err := os.MkdirAll(filepath.Dir(f.link.Targets[0].Link), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, f.link.Targets[0].Link); err != nil {
			t.Fatal(err)
		}
		statuses, err := Check(f.link)
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		if s := statusOf(t, statuses, "dm-agent.ts"); s.State != StateForeign {
			t.Errorf("outside link = %s, want foreign", s.State)
		}
	})
}

func TestProvisionLinkRemoveDeletesOwnLinks(t *testing.T) {
	f := newFixture(t)
	if _, err := Apply(f.link); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	changes, err := Remove(f.link)
	if err != nil {
		t.Fatalf("Remove: %v", err)
	}
	for _, c := range changes {
		if c.Action != ActionRemoved {
			t.Errorf("remove of %s = %s, want removed", c.Target.Name, c.Action)
		}
	}
	for _, target := range f.link.Targets {
		if _, err := os.Lstat(target.Link); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s survived remove: %v", target.Link, err)
		}
	}
	if _, err := os.Stat(filepath.Join(f.repo, extensionSource)); err != nil {
		t.Errorf("remove deleted the repo artefact: %v", err)
	}
}

func TestProvisionLinkRemoveDropsLinkTheRepoOutlived(t *testing.T) {
	f := newFixture(t)
	if _, err := Apply(f.link); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if err := os.RemoveAll(filepath.Join(f.repo, extensionSource)); err != nil {
		t.Fatal(err)
	}
	changes, err := Remove(f.link)
	if err != nil {
		t.Fatalf("Remove: %v", err)
	}
	for _, c := range changes {
		if c.Action != ActionRemoved {
			t.Errorf("remove of a dangling repo link %s = %s, want removed", c.Target.Link, c.Action)
		}
	}
}

func TestProvisionLinkRemoveLeavesForeignEntries(t *testing.T) {
	f := newFixture(t)
	writeFile(t, f.link.Targets[0].Link, "hand written")
	outside := filepath.Join(f.home, "elsewhere")
	if err := os.MkdirAll(filepath.Dir(f.link.Targets[1].Link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, f.link.Targets[1].Link); err != nil {
		t.Fatal(err)
	}
	changes, err := Remove(f.link)
	if err != nil {
		t.Fatalf("Remove: %v", err)
	}
	for i, c := range changes {
		want := ActionUnchanged
		if i < 2 {
			want = ActionKept
		}
		if c.Action != want {
			t.Errorf("remove of %s = %s, want %s", c.Target.Link, c.Action, want)
		}
	}
	if body, err := os.ReadFile(f.link.Targets[0].Link); err != nil || string(body) != "hand written" {
		t.Errorf("regular file changed: %q, %v", body, err)
	}
	points, err := os.Readlink(f.link.Targets[1].Link)
	if err != nil || points != outside {
		t.Errorf("outside link changed: %q, %v", points, err)
	}
}

func TestProvisionLinkRemoveOnCleanTreeSaysUnchanged(t *testing.T) {
	f := newFixture(t)
	changes, err := Remove(f.link)
	if err != nil {
		t.Fatalf("Remove: %v", err)
	}
	for _, c := range changes {
		if c.Action != ActionUnchanged {
			t.Errorf("remove with nothing installed at %s = %s, want unchanged", c.Target.Link, c.Action)
		}
	}
}

// TestProvisionLinksTwoSkills proves one provision links both skills side by
// side: two KindSkill mounts, each a link that resolves into the checkout.
func TestProvisionLinksTwoSkills(t *testing.T) {
	f := newFixture(t)
	skillDir := filepath.Join(f.home, ".pi/agent/skills")
	var mounts []Target
	for _, target := range f.link.Targets {
		if filepath.Dir(target.Link) == skillDir {
			mounts = append(mounts, target)
		}
	}
	if len(mounts) != 2 {
		t.Fatalf("skill mounts = %d, want 2: %+v", len(mounts), f.link.Targets)
	}
	if _, err := Apply(f.link); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	for _, mount := range mounts {
		points, err := os.Readlink(mount.Link)
		if err != nil {
			t.Fatalf("readlink %s: %v", mount.Link, err)
		}
		if points != mount.Source {
			t.Errorf("%s -> %s, want %s", mount.Link, points, mount.Source)
		}
	}
	statuses, err := Check(f.link)
	if err != nil || !OK(statuses) {
		t.Fatalf("check after apply = %+v, %v; want all ok", statuses, err)
	}
}

// TestProvisionLinkRemovesOnlyWhatItCreated proves an uninstall carries both
// skill links away and leaves what provision did not make: a hand-written skill
// directory beside them, and the checkout's own skill directories.
func TestProvisionLinkRemovesOnlyWhatItCreated(t *testing.T) {
	f := newFixture(t)
	mine := filepath.Join(f.home, ".pi/agent/skills/mine")
	writeFile(t, filepath.Join(mine, "SKILL.md"), "---\nname: mine\n---\n")
	if _, err := Apply(f.link); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	changes, err := Remove(f.link)
	if err != nil {
		t.Fatalf("Remove: %v", err)
	}
	removed := 0
	for _, c := range changes {
		if c.Action != ActionRemoved {
			continue
		}
		removed++
	}
	if removed != len(f.link.Targets) {
		t.Fatalf("removed %d links, want all %d", removed, len(f.link.Targets))
	}
	for _, dir := range []string{mine, filepath.Join(f.repo, skillSource), filepath.Join(f.repo, dungeonSource)} {
		if _, err := os.Stat(dir); err != nil {
			t.Errorf("remove touched %s, which provision did not create: %v", dir, err)
		}
	}
}

// TestProvisionInstalledStates proves the dm doctor seam: a harness directory
// with no kit is absent, an install this binary made is current, an older one
// is stale, and a hand edit is foreign.
func TestProvisionInstalledStates(t *testing.T) {
	f := newFixture(t)
	if got, err := Installed(f.harness); err != nil || got != HarnessAbsent {
		t.Fatalf("Installed before apply = %s, %v; want absent", got, err)
	}
	if _, err := Apply(f.copy); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if got, err := Installed(f.harness); err != nil || got != HarnessCurrent {
		t.Fatalf("Installed after apply = %s, %v; want current", got, err)
	}
	target := targetOf(t, f.copy, "dm-fleet")
	file := target.Files[0]
	dest := filepath.Join(f.harness.Dir, filepath.FromSlash(file.Path))
	old := []byte("old\n")
	writeFile(t, dest, string(old))
	s := readStampFile(t, f.harness.Dir)
	for i := range s.Files {
		if s.Files[i].Path == file.Path {
			s.Files[i].Sum = digest(old)
		}
	}
	writeStampFile(t, f.harness.Dir, s)
	if got, err := Installed(f.harness); err != nil || got != HarnessStale {
		t.Fatalf("Installed over an older install = %s, %v; want stale", got, err)
	}
	writeFile(t, dest, "mine\n")
	if got, err := Installed(f.harness); err != nil || got != HarnessForeign {
		t.Fatalf("Installed over an edit = %s, %v; want foreign", got, err)
	}
	if got, err := Installed(Claude(t.TempDir())); err != nil || got != HarnessAbsent {
		t.Fatalf("Installed into an absent harness = %s, %v; want absent", got, err)
	}
}
