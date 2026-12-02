package switcher

import (
	"sort"
	"strings"

	"dm/internal/wire"
)

// SortMode is how the table orders its rows.
type SortMode int

const (
	// SortRecent puts the newest agent status change first. It is the default.
	SortRecent SortMode = iota
	// SortProject groups the rows by project name, then by pane id inside a
	// group. A pane outside a project sorts last.
	SortProject
	// SortStatus puts the states that want attention first: blocked, error,
	// working, done, idle, unknown, then a shell.
	SortStatus
)

// String is the mode's footer label.
func (m SortMode) String() string {
	switch m {
	case SortProject:
		return "project"
	case SortStatus:
		return "status"
	}
	return "recent"
}

// nextSort is the mode CycleSort lands on.
func (m SortMode) nextSort() SortMode { return (m + 1) % 3 }

// ParseSortMode maps a saved mode name to its mode: "recent", "project" and
// "status" take their own, and anything else is the default. The client reads
// the mode the config saved and calls SetSort with it; the switcher itself
// never reads or writes a file.
func ParseSortMode(s string) SortMode {
	switch s {
	case "project":
		return SortProject
	case "status":
		return SortStatus
	}
	return SortRecent
}

// sortRows orders the matched source rows for the current sort mode. The
// matches carry the order, so Matches and the pane rows never disagree. Every
// mode is stable, so panes the mode cannot tell apart keep the snapshot's
// order.
func (s *Switcher) sortRows() {
	matches := s.Search.Matches
	// The shelf sorts after every live pane whatever the mode's comparator
	// says, so the section stays one block at the end of the table.
	switch s.mode {
	case SortProject:
		sort.SliceStable(matches, func(i, j int) bool {
			a, b := s.all[matches[i]], s.all[matches[j]]
			if a.Shelf != b.Shelf {
				return !a.Shelf
			}
			if (a.Project == "") != (b.Project == "") {
				return a.Project != ""
			}
			if pa, pb := strings.ToLower(a.Project), strings.ToLower(b.Project); pa != pb {
				return pa < pb
			}
			return paneIDLess(a.ID, b.ID)
		})
	case SortStatus:
		sort.SliceStable(matches, func(i, j int) bool {
			a, b := s.all[matches[i]], s.all[matches[j]]
			if a.Shelf != b.Shelf {
				return !a.Shelf
			}
			return statusRank(a.Status) < statusRank(b.Status)
		})
	default:
		sort.SliceStable(matches, func(i, j int) bool {
			a, b := s.all[matches[i]], s.all[matches[j]]
			if a.Shelf != b.Shelf {
				return !a.Shelf
			}
			return a.StatusChangedAt > b.StatusChangedAt
		})
	}
}

// shelfRow is the index of the first shelved row, -1 when none is shelved.
func shelfRow(rows []wire.AllPane) int {
	for i, p := range rows {
		if p.Shelf {
			return i
		}
	}
	return -1
}

// paneIDLess orders two pane ids the way the project sort shows them inside a
// group: a run of digits compares as a number, so w9p1 sorts before w10p1, and
// the rest compares as text. Equal ids are never less than each other, so the
// sort stays stable.
func paneIDLess(a, b string) bool {
	for a != "" && b != "" {
		if isDigit(a[0]) && isDigit(b[0]) {
			var ra, rb string
			ra, a = splitDigits(a)
			rb, b = splitDigits(b)
			if c := numberCompare(ra, rb); c != 0 {
				return c < 0
			}
			continue
		}
		if a[0] != b[0] {
			return a[0] < b[0]
		}
		a, b = a[1:], b[1:]
	}
	return len(a) < len(b)
}

// isDigit reports whether c is an ASCII digit, which is the whole of a pane
// id's number.
func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// splitDigits cuts the digit run off the front of s and returns the run and
// what follows it.
func splitDigits(s string) (string, string) {
	i := 0
	for i < len(s) && isDigit(s[i]) {
		i++
	}
	return s[:i], s[i:]
}

// numberCompare orders two digit runs as numbers. It drops the leading zeros,
// then compares the length before the digits, so a long run never overflows.
func numberCompare(a, b string) int {
	a, b = strings.TrimLeft(a, "0"), strings.TrimLeft(b, "0")
	if len(a) != len(b) {
		if len(a) < len(b) {
			return -1
		}
		return 1
	}
	return strings.Compare(a, b)
}

// statusRank orders the states for SortStatus: what wants attention first,
// then the reported states, then the ones that report nothing.
func statusRank(status string) int {
	switch status {
	case "blocked":
		return 0
	case "error":
		return 1
	case "working":
		return 2
	case "done":
		return 3
	case "idle":
		return 4
	case "unknown":
		return 5
	}
	return 6
}
