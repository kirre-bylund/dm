package keymap

import (
	"fmt"
	"strconv"

	"dm/internal/kdl"
)

// tabWidthFloor is the smallest tab width the config accepts: one padding
// cell, one name cell and one padding cell.
const tabWidthFloor = 3

// defaultTabMin and defaultTabMax are the built-in tab width bounds in cells.
const (
	defaultTabMin = 8
	defaultTabMax = 20
)

// parseTabWidth reads the integer value of a tab width node. It accepts a bare
// number or a quoted one and rejects a value below the floor.
func parseTabWidth(toks []kdl.Token, i int, name string) (int, int, error) {
	if i+1 >= len(toks) || (toks[i+1].Kind != kdl.Ident && toks[i+1].Kind != kdl.String) {
		return 0, i, fmt.Errorf("line %d: expected a number after %s", toks[i].Line, name)
	}
	v := toks[i+1]
	n, err := strconv.Atoi(v.Value)
	if err != nil {
		return 0, i, fmt.Errorf("line %d: %s must be a number, got %q", v.Line, name, v.Value)
	}
	if n < tabWidthFloor {
		return 0, i, fmt.Errorf("line %d: %s must be at least %d, got %d", v.Line, name, tabWidthFloor, n)
	}
	return n, i + 2, nil
}
