package dungeon

import (
	"dm/internal/plan"
	"path/filepath"
	"strings"
	"testing"
)

func TestLinkRecordsAForgeAgnosticURL(t *testing.T) {
	pp := writePlan(t, statusPlan)
	state := filepath.Join(t.TempDir(), "state.json")

	code, stdout, stderr := runCLI("link", "A", "https://gitlab.example.com/g/p/-/merge_requests/7",
		"--plan", pp, "--state", state)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	if !strings.Contains(stdout, "merge_requests/7") {
		t.Fatalf("output %q", stdout)
	}
	st, _ := plan.LoadState(state)
	if got := st.Units["A"].Link; !strings.Contains(got, "gitlab.example.com") {
		t.Fatalf("link %q", got)
	}
}

func TestLinkRefusesAnythingButHTTP(t *testing.T) {
	plan := writePlan(t, statusPlan)
	state := filepath.Join(t.TempDir(), "state.json")
	for _, bad := range []string{"file:///etc/passwd", "javascript:alert(1)", "not a url", "ftp://x/y"} {
		code, _, _ := runCLI("link", "A", bad, "--plan", plan, "--state", state)
		if code != 2 {
			t.Fatalf("%q: exit %d, want 2", bad, code)
		}
	}
	if code, _, _ := runCLI("link", "nope", "https://x/y", "--plan", plan, "--state", state); code != 2 {
		t.Fatalf("unknown unit: exit %d, want 2", code)
	}
}

func TestLinkClear(t *testing.T) {
	p := writePlan(t, statusPlan)
	state := filepath.Join(t.TempDir(), "state.json")
	if code, _, _ := runCLI("link", "A", "https://x/y", "--plan", p, "--state", state); code != 0 {
		t.Fatal("link failed")
	}
	code, stdout, _ := runCLI("link", "A", "--clear", "--plan", p, "--state", state)
	if code != 0 || !strings.Contains(stdout, "cleared") {
		t.Fatalf("exit %d: %q", code, stdout)
	}
	st, _ := plan.LoadState(state)
	if st.Units["A"].Link != "" {
		t.Fatalf("link %q, want empty", st.Units["A"].Link)
	}
}
