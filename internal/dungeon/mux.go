package dungeon

import (
	"fmt"
	"io"

	"dm/internal/fleet"
)

// muxGuard refuses a retired --mux name in one line, before any work runs. Any
// other name is carried through: a command that never reads the fleet still
// runs, and one that does says what it wanted when the fleet refuses it.
func muxGuard(name string, stderr io.Writer) int {
	if !fleet.Retired(name) {
		return 0
	}
	fmt.Fprintf(stderr, "dungeon: %v\n", fleet.RetiredError(name))
	return 2
}
