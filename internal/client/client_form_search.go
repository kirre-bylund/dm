package client

// The form's search row: the query, the rows it matches and the jump between
// them.

import (
	"strings"
)

// openSearch puts the search row up and remembers the focus it started from, so
// esc can put it back. The row opens on an empty query and the focus stays where
// it was, because a search the reader has not narrowed yet has not moved them.
func (v *formView) openSearch() {
	if v.search != nil {
		return
	}
	v.search = &formSearch{
		originFocus: v.focus, originSec: v.sec, originTop: v.top, at: -1,
	}
	v.refreshSearch()
}

// refreshSearch narrows the focusable rows by label, case insensitive, and jumps
// to the first match. An empty query has no match to jump to, so the focus stays
// put until the first rune; a query that matches nothing leaves it there too,
// and the row says so.
func (v *formView) refreshSearch() {
	s := v.search
	if s == nil {
		return
	}
	q := strings.ToLower(s.input.String())
	s.matches = s.matches[:0]
	if q == "" {
		s.at = -1
		return
	}
	for i, f := range v.form.Fields {
		if !v.focusable(i) {
			continue
		}
		if !strings.Contains(strings.ToLower(formLabel(f)), q) {
			continue
		}
		s.matches = append(s.matches, i)
	}
	if len(s.matches) == 0 {
		s.at = -1
		return
	}
	s.at = 0
	v.jumpSearch()
}

// jumpSearch puts the focus on the match on screen and takes its section with
// it, so the view follows the match across sections.
func (v *formView) jumpSearch() {
	s := v.search
	if s == nil || s.at < 0 || s.at >= len(s.matches) {
		return
	}
	v.focusAt(s.matches[s.at])
}

// stepSearch moves among the matches and wraps.
func (v *formView) stepSearch(d int) {
	s := v.search
	if s == nil || len(s.matches) == 0 {
		return
	}
	n := len(s.matches)
	s.at = ((s.at+d)%n + n) % n
	v.jumpSearch()
}

// acceptSearch keeps the jump and closes the row. An empty result keeps the
// focus where it was, because the search never moved it.
func (v *formView) acceptSearch() {
	if v.search == nil {
		return
	}
	v.search = nil
}

// cancelSearch closes the row and restores the focus, the section and the scroll
// top the search started from.
func (v *formView) cancelSearch() {
	s := v.search
	if s == nil {
		return
	}
	v.search = nil
	v.goSection(s.originSec)
	v.focus = s.originFocus
	if v.focus >= 0 && v.focus < len(v.form.Fields) {
		v.secFocus[v.sec] = v.focus
	}
	v.top = s.originTop
}

// searchKey applies one printable key to the open search row. Every printable
// rune belongs to the query, j and k included, so a label they spell is found by
// name. Up and down are the only keys that move among the matches.
func (v *formView) searchKey(r rune) {
	s := v.search
	if s == nil {
		return
	}
	s.input.InsertRune(r)
	v.refreshSearch()
}
