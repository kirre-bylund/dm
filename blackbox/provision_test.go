package blackbox

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// provisionKeep is what a user's own file holds when it stands where a copy
// would go. Uninstall must leave these bytes untouched.
const provisionKeep = "hand-written, not dm's\n"

// provisionHarness is a built dm and a temp HOME holding the pi harness tree.
//
// The binary runs with its working directory at the module root, because dm
// provision finds the checkout by walking up for skills/dm-agent/dm-agent.ts.
// HOME carries one fake harness: .pi/agent with both directories pi loads
// extensions and skills from, so the test never reads or writes the real home.
type provisionHarness struct {
	t    *testing.T
	bin  string
	env  []string
	root string
	home string
}

func newProvisionHarness(t *testing.T) *provisionHarness {
	t.Helper()
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatalf("module root: %v", err)
	}
	home := t.TempDir()
	for _, dir := range []string{
		filepath.Join(home, ".pi", "agent", "extensions"),
		filepath.Join(home, ".pi", "agent", "skills"),
	} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("fake harness: %v", err)
		}
	}
	// testEnv drops every dm and XDG override; HOME goes too, so the binary
	// is the only process that sees this home and no reader finds two values.
	env := make([]string, 0, len(os.Environ())+1)
	for _, e := range testEnv(os.Environ()) {
		if strings.HasPrefix(e, "HOME=") {
			continue
		}
		env = append(env, e)
	}
	env = append(env, "HOME="+home)
	return &provisionHarness{t: t, bin: buildOnce(t), env: env, root: root, home: home}
}

func (h *provisionHarness) run(args ...string) string {
	h.t.Helper()
	out, err := h.try(args...)
	if err != nil {
		h.t.Fatalf("dm %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return out
}

func (h *provisionHarness) try(args ...string) (string, error) {
	cmd := exec.Command(h.bin, args...)
	cmd.Env = h.env
	cmd.Dir = h.root
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// provisionLines compares whole output lines, so a verb that prints extra
// chatter fails rather than passes on a substring.
func provisionLines(t *testing.T, out string, want ...string) {
	t.Helper()
	got := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if !slices.Equal(got, want) {
		t.Fatalf("output = %q, want %q", got, want)
	}
}

// provisionFailed asserts a verb refused: exit status 1, and the output holds
// every line in want. A refusal names the harness and the target it stopped at,
// so a machine with two harnesses reads which one is wrong.
func provisionFailed(t *testing.T, out string, err error, want ...string) {
	t.Helper()
	if err == nil {
		t.Fatalf("command passed, want exit status 1:\n%s", out)
	}
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
		t.Fatalf("exit = %v, want exit status 1:\n%s", err, out)
	}
	for _, line := range want {
		if !strings.Contains(out, line) {
			t.Fatalf("output %q does not contain %q", out, line)
		}
	}
}

// provisionAssertCopy holds an installed target to the checkout it teaches:
// the same bytes, and a copy rather than a link into the repo. The kit is what
// the binary carries; TestKitMatchesSkills is what keeps it equal to the
// checkout, so a copy that still matches the checkout is a current copy.
func provisionAssertCopy(t *testing.T, dest, source string) {
	t.Helper()
	fi, err := os.Lstat(dest)
	if err != nil {
		t.Fatalf("copy %s: %v", dest, err)
	}
	if fi.Mode()&fs.ModeSymlink != 0 {
		t.Fatalf("%s is a symlink, want a copy", dest)
	}
	sfi, err := os.Stat(source)
	if err != nil {
		t.Fatalf("source %s: %v", source, err)
	}
	if sfi.IsDir() != fi.IsDir() {
		t.Fatalf("%s is a directory: %v, want %v like %s", dest, fi.IsDir(), sfi.IsDir(), source)
	}
	if !sfi.IsDir() {
		provisionAssertSameFile(t, dest, source)
		return
	}
	err = filepath.WalkDir(source, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		provisionAssertSameFile(t, filepath.Join(dest, rel), path)
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", source, err)
	}
}

// provisionAssertSameFile holds one copied file to the bytes of its source and
// requires the copy to be a regular file.
func provisionAssertSameFile(t *testing.T, dest, source string) {
	t.Helper()
	fi, err := os.Lstat(dest)
	if err != nil {
		t.Fatalf("copy %s: %v", dest, err)
	}
	if !fi.Mode().IsRegular() {
		t.Fatalf("%s is %s, want a regular file", dest, fi.Mode())
	}
	want, err := os.ReadFile(source)
	if err != nil {
		t.Fatalf("read source %s: %v", source, err)
	}
	got, err := os.ReadFile(dest)
	if err != nil {
		t.Fatalf("read copy %s: %v", dest, err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("%s does not hold the bytes of %s: %d bytes, want %d", dest, source, len(got), len(want))
	}
}

// provisionAssertKeptFile requires path to hold the operator's own bytes, as a
// regular file. Install and uninstall must both leave it alone.
func provisionAssertKeptFile(t *testing.T, path string) {
	t.Helper()
	fi, err := os.Lstat(path)
	if err != nil {
		t.Fatalf("kept file %s: %v", path, err)
	}
	if fi.Mode()&fs.ModeSymlink != 0 || !fi.Mode().IsRegular() {
		t.Fatalf("%s is %s, want a regular file", path, fi.Mode())
	}
	kept, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read kept file %s: %v", path, err)
	}
	if string(kept) != provisionKeep {
		t.Fatalf("kept file holds %q, want %q", kept, provisionKeep)
	}
}

// provisionTakeCopy replaces a copy with the operator's own file: the state in
// which a target is foreign. Install must refuse it and uninstall must keep it.
func provisionTakeCopy(t *testing.T, path string) {
	t.Helper()
	if err := os.Remove(path); err != nil {
		t.Fatalf("remove copy %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(provisionKeep), 0o644); err != nil {
		t.Fatalf("write user file %s: %v", path, err)
	}
}

// TestProvision walks the verb through its whole life against a real binary:
// install, install again, check, an install short of a file, a user file
// standing where a copy was, uninstall.
func TestProvision(t *testing.T) {
	h := newProvisionHarness(t)
	agent := filepath.Join(h.home, ".pi", "agent")
	ext := filepath.Join(agent, "extensions", "dm-agent.ts")
	watch := filepath.Join(agent, "extensions", "dungeon-watch.ts")
	skill := filepath.Join(agent, "skills", "dm-fleet")
	dungeon := filepath.Join(agent, "skills", "dungeon")
	dungeonFile := filepath.Join(dungeon, "SKILL.md")
	extSource := filepath.Join(h.root, "skills", "dm-agent", "dm-agent.ts")
	watchSource := filepath.Join(h.root, "skills", "dungeon", "dungeon-watch.ts")
	skillSource := filepath.Join(h.root, "skills", "dm-fleet")
	dungeonSource := filepath.Join(h.root, "skills", "dungeon")

	// Apply copies every artefact into the harness. Each line names the
	// harness, the action and the target, one line per target.
	provisionLines(t, h.run("provision"),
		"pi\tcreated\tdm-agent.ts\t"+ext,
		"pi\tcreated\tdungeon-watch.ts\t"+watch,
		"pi\tcreated\tdm-fleet\t"+skill,
		"pi\tcreated\tdungeon\t"+dungeon,
	)
	provisionAssertCopy(t, ext, extSource)
	provisionAssertCopy(t, watch, watchSource)
	provisionAssertCopy(t, skill, skillSource)
	provisionAssertCopy(t, dungeon, dungeonSource)

	// A second apply is idempotent: same copies, and it reports no change.
	provisionLines(t, h.run("provision"),
		"pi\tunchanged\tdm-agent.ts\t"+ext,
		"pi\tunchanged\tdungeon-watch.ts\t"+watch,
		"pi\tunchanged\tdm-fleet\t"+skill,
		"pi\tunchanged\tdungeon\t"+dungeon,
	)
	provisionAssertCopy(t, ext, extSource)
	provisionAssertCopy(t, skill, skillSource)

	// A clean harness passes check.
	provisionLines(t, h.run("provision", "--check"),
		"pi\tok\tdm-agent.ts\t"+ext,
		"pi\tok\tdungeon-watch.ts\t"+watch,
		"pi\tok\tdm-fleet\t"+skill,
		"pi\tok\tdungeon\t"+dungeon,
	)

	// A copy that is short a file is stale, not foreign: the stamp records what
	// dm wrote, so check tells a partial install from a hand edit. Apply then
	// restores the missing file and reports the target replaced.
	if err := os.Remove(dungeonFile); err != nil {
		t.Fatalf("remove copied file: %v", err)
	}
	out, err := h.try("provision", "--check")
	provisionFailed(t, out, err,
		"pi\tok\tdm-agent.ts\t"+ext,
		"pi\tok\tdungeon-watch.ts\t"+watch,
		"pi\tok\tdm-fleet\t"+skill,
		"pi\tstale\tdungeon\t"+dungeon,
		"dm: provision: pi/dungeon (stale)",
	)
	provisionLines(t, h.run("provision"),
		"pi\tunchanged\tdm-agent.ts\t"+ext,
		"pi\tunchanged\tdungeon-watch.ts\t"+watch,
		"pi\tunchanged\tdm-fleet\t"+skill,
		"pi\treplaced\tdungeon\t"+dungeon,
	)
	provisionAssertCopy(t, dungeonFile, filepath.Join(dungeonSource, "SKILL.md"))

	// A user file replaces one copy. Check reports it foreign, names the
	// harness with the target, and exits non-zero.
	provisionTakeCopy(t, ext)
	out, err = h.try("provision", "--check")
	provisionFailed(t, out, err,
		"pi\tforeign\tdm-agent.ts\t"+ext,
		"pi\tok\tdungeon-watch.ts\t"+watch,
		"pi\tok\tdm-fleet\t"+skill,
		"pi\tok\tdungeon\t"+dungeon,
		"dm: provision: pi/dm-agent.ts (foreign)",
	)
	// Apply refuses the whole plan rather than overwrite the user file, and
	// writes nothing at all.
	if err := os.Remove(watch); err != nil {
		t.Fatalf("remove copy: %v", err)
	}
	out, err = h.try("provision")
	provisionFailed(t, out, err, "dm: provision: target was not written by dm")
	provisionAssertKeptFile(t, ext)
	if _, err := os.Lstat(watch); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("copy %s after a refused apply: %v, want it left unwritten", watch, err)
	}
	// Put the user file and the removed copy back through a normal apply, so
	// uninstall meets a whole install.
	if err := os.Remove(ext); err != nil {
		t.Fatalf("remove user file: %v", err)
	}
	h.run("provision")
	provisionAssertCopy(t, ext, extSource)
	provisionAssertCopy(t, watch, watchSource)

	// Uninstall takes away the copy dm wrote and leaves the user file alone,
	// bytes and all. The repo artefacts are untouched either way.
	provisionTakeCopy(t, ext)
	provisionLines(t, h.run("provision", "--uninstall"),
		"pi\tkept\tdm-agent.ts\t"+ext,
		"pi\tremoved\tdungeon-watch.ts\t"+watch,
		"pi\tremoved\tdm-fleet\t"+skill,
		"pi\tremoved\tdungeon\t"+dungeon,
	)
	provisionAssertKeptFile(t, ext)
	for _, gone := range []string{watch, skill, dungeon} {
		if _, err := os.Lstat(gone); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("%s after uninstall: %v, want it removed", gone, err)
		}
	}
	for _, src := range []string{extSource, watchSource, skillSource, dungeonSource} {
		if _, err := os.Stat(src); err != nil {
			t.Fatalf("repo artefact %s: %v", src, err)
		}
	}
}
