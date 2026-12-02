package blackbox

// The alias: `dungeon` is a name for dm, not a second binary. main.go reads
// argv[0] and sends the whole run through the plan group, so the old spelling
// and the new one must print the same bytes and exit with the same code. These
// tests own that claim: the install links the name and the tarball carries the
// link, and neither is worth anything if the two spellings disagree.

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"dm/internal/clidoc"
)

// aliasHarness builds dm once, links the old name beside it, and hands back the
// environment a run needs. The link is relative, the way `make install` and the
// tarball write it: a link to "dm" in the same directory.
func aliasHarness(t *testing.T) (bin, alias string, env []string) {
	t.Helper()
	h := newHarness(t)
	alias = filepath.Join(filepath.Dir(h.bin), "dungeon")
	if err := os.Symlink(filepath.Base(h.bin), alias); err != nil {
		t.Fatalf("symlink %s: %v", alias, err)
	}
	return h.bin, alias, h.env
}

// runVerb runs one argv and reports the combined output and the exit code. A
// verb's usage goes to stderr, so comparing stdout alone would compare two
// empty strings and pass.
func runVerb(t *testing.T, bin string, env []string, args ...string) (string, int) {
	t.Helper()
	cmd := exec.Command(bin, args...)
	cmd.Env = env
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	var exited *exec.ExitError
	switch {
	case err == nil:
		return out.String(), 0
	case errors.As(err, &exited):
		return out.String(), exited.ExitCode()
	default:
		t.Fatalf("%s %s: %v", bin, strings.Join(args, " "), err)
		return "", -1
	}
}

// TestDungeonAliasIsDmPlan pins the named case: `dungeon up --help` and
// `dm plan up --help` are the same run, so they agree on every byte and on the
// exit code.
func TestDungeonAliasIsDmPlan(t *testing.T) {
	bin, alias, env := aliasHarness(t)
	gotOut, gotCode := runVerb(t, alias, env, "up", "--help")
	wantOut, wantCode := runVerb(t, bin, env, "plan", "up", "--help")
	if gotOut != wantOut || gotCode != wantCode {
		t.Fatalf("dungeon up --help (exit %d) and dm plan up --help (exit %d) differ:\n--- dungeon\n%s\n--- dm plan\n%s",
			gotCode, wantCode, gotOut, wantOut)
	}
	// Two empty prints would also be equal. This is the up verb's usage: the
	// flag package heads it with the set's name.
	if !strings.Contains(gotOut, "Usage of up:") || !strings.Contains(gotOut, "no-dispatch") {
		t.Fatalf("dungeon up --help printed no up usage:\n%s", gotOut)
	}
}

// TestDungeonAliasMatchesEveryVerb walks the clidoc table, so a verb added
// later cannot skip the alias: whatever `dm plan <verb> --help` prints, the old
// name prints too. A table row with no dungeon verb behind it is covered as
// well, because both spellings must refuse it the same way.
func TestDungeonAliasMatchesEveryVerb(t *testing.T) {
	bin, alias, env := aliasHarness(t)
	verbs := clidoc.Verbs()
	if len(verbs) == 0 {
		t.Fatal("clidoc lists no verb, so this test would pass over nothing")
	}
	for _, verb := range verbs {
		words := strings.Fields(verb)
		oldArgs := append(words, "--help")
		newArgs := append(append([]string{"plan"}, words...), "--help")
		gotOut, gotCode := runVerb(t, alias, env, oldArgs...)
		wantOut, wantCode := runVerb(t, bin, env, newArgs...)
		if gotOut != wantOut || gotCode != wantCode {
			t.Errorf("dungeon %s --help (exit %d) and dm plan %s --help (exit %d) differ:\n--- dungeon\n%s\n--- dm plan\n%s",
				verb, gotCode, verb, wantCode, gotOut, wantOut)
		}
	}
}
