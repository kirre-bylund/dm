package dispatch

import (
	"context"
	"strings"
	"testing"
)

// An accept command proves the checkout it runs in, not the pane that launched
// the sweep. A gate that is a guard test inside the repo would otherwise read a
// lane marker and refuse as a lane before it ever exercises the CLI.
func TestAcceptStripsLaneVars(t *testing.T) {
	t.Setenv("DM_ENCOUNTER", "enc")
	t.Setenv("DM_MINION", "w1")
	t.Setenv("DM_UNIT", "u1")
	t.Setenv("DM_CONTROL", "kept")

	out, err := AcceptCommand(context.Background(), t.TempDir(), "env")
	if err != nil {
		t.Fatalf("accept env failed: %v\n%s", err, out)
	}
	text := string(out)
	for _, name := range LaneVars {
		if hasEnvLine(text, name) {
			t.Fatalf("%s reached the accept command:\n%s", name, text)
		}
	}
	if !hasEnvLine(text, "DM_CONTROL") {
		t.Fatalf("a variable that is not a lane marker was stripped:\n%s", text)
	}
	if !hasEnvLine(text, "PATH") {
		t.Fatalf("PATH was stripped:\n%s", text)
	}
}

// hasEnvLine reports whether an `env` line sets name. The exit is already clean
// by the time this runs, so an empty list means the command ran and the marker
// was gone, not that the output was empty.
func hasEnvLine(out, name string) bool {
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, name+"=") {
			return true
		}
	}
	return false
}
