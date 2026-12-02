package switcher

import (
	"strings"
	"unicode/utf8"

	"dm/internal/wire"
)

// pick is the row a query edit selects: the best-scoring match, with the
// distance to the row selected before breaking a tie, so an edit keeps the
// operator near where they were.
func (s *Switcher) pick(old int) int {
	if len(s.rows) == 0 {
		return -1
	}
	q := s.Query()
	if q == "" {
		if old < 0 {
			return 0
		}
		if old >= len(s.rows) {
			return len(s.rows) - 1
		}
		return old
	}
	best := -1
	var bestScore switcherScore
	bestDist := 0
	for i, p := range s.rows {
		sc, _ := matchPane(p, q)
		dist := i - old
		if old < 0 {
			dist = i
		}
		if dist < 0 {
			dist = -dist
		}
		if best < 0 || sc.better(bestScore) || (sc == bestScore && dist < bestDist) {
			best, bestScore, bestDist = i, sc, dist
		}
	}
	return best
}

// matchPane scores a pane against the query and reports whether it matches. The
// fields are the pane's own: its recorded name, its app, its OSC title, its
// branch, worktree and folder, its project and its id.
func matchPane(p wire.AllPane, q string) (switcherScore, bool) {
	if q == "" {
		return switcherScore{}, true
	}
	var best switcherScore
	found := false
	for _, field := range paneFields(p) {
		sc, ok := switcherField(field, q)
		if !ok {
			continue
		}
		if !found || sc.better(best) {
			best, found = sc, true
		}
	}
	return best, found
}

// paneFields are the strings a pane row matches on.
func paneFields(p wire.AllPane) []string {
	return []string{p.Name, p.App, p.Title, p.Branch, p.Worktree, p.Cwd, p.Project, p.ID}
}

// switcherScore ranks how well a pane matches: quality 0 is a field prefix, 1 a
// substring, 2 a subsequence, and a shorter field then an earlier match break a
// tie.
type switcherScore struct {
	quality int
	length  int
	at      int
}

// better reports whether a ranks above b.
func (a switcherScore) better(b switcherScore) bool {
	if a.quality != b.quality {
		return a.quality < b.quality
	}
	if a.length != b.length {
		return a.length < b.length
	}
	return a.at < b.at
}

const (
	switcherPrefix = iota
	switcherSubstring
	switcherSubsequence
)

// switcherField scores the query against one field, case-insensitively.
func switcherField(field, q string) (switcherScore, bool) {
	h := strings.ToLower(field)
	if h == "" {
		return switcherScore{}, false
	}
	if at := strings.Index(h, q); at == 0 {
		return switcherScore{quality: switcherPrefix, length: utf8.RuneCountInString(field)}, true
	} else if at > 0 {
		return switcherScore{
			quality: switcherSubstring,
			length:  utf8.RuneCountInString(field),
			at:      utf8.RuneCountInString(h[:at]),
		}, true
	}
	if at, ok := switcherSubseq(h, q); ok {
		return switcherScore{
			quality: switcherSubsequence,
			length:  utf8.RuneCountInString(field),
			at:      at,
		}, true
	}
	return switcherScore{}, false
}

// switcherSubseq reports whether q is a subsequence of h and the rune index of
// the first rune it matched.
func switcherSubseq(h, q string) (int, bool) {
	qr := []rune(q)
	first, n := -1, 0
	for at, r := range []rune(h) {
		if n < len(qr) && r == qr[n] {
			if first < 0 {
				first = at
			}
			n++
		}
	}
	return first, n == len(qr) && len(qr) > 0
}
