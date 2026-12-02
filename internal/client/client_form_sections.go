package client

// The form's sections: the tab strip, the field range each tab owns, and the
// focus that moves between them.

import (
	"strings"

	"dm/internal/segment"
	"dm/internal/theme"
)

// buildSections names the tabs in declaration order and maps every field to its
// section. A form that names no section gets one empty name, so the rest of the
// float walks and submits the way it always did and the painter draws no strip.
// A hand-built snapshot that breaks the contiguity rule groups a repeated name
// under its first tab; the store refuses such a form before it is listed.
func (v *formView) buildSections() {
	v.secNames = nil
	v.fieldSec = make([]int, len(v.form.Fields))
	for i, f := range v.form.Fields {
		name := strings.TrimSpace(f.Section)
		if name == "" {
			if len(v.secNames) == 0 {
				v.secNames = []string{""}
			}
			v.fieldSec[i] = 0
			continue
		}
		at := -1
		for j, n := range v.secNames {
			if n == name {
				at = j
				break
			}
		}
		if at < 0 {
			v.secNames = append(v.secNames, name)
			at = len(v.secNames) - 1
		}
		v.fieldSec[i] = at
	}
	if len(v.secNames) == 0 {
		v.secNames = []string{""}
	}
}

// hasStrip reports whether the form draws a tab strip. One section or none
// paints no strip and takes no row.
func (v *formView) hasStrip() bool { return len(v.secNames) > 1 }

// stripRows is how many interior rows the strip takes above the fields.
func (v *formView) stripRows() int {
	if v.hasStrip() {
		return 1
	}
	return 0
}

// strip is the painted tab strip and the cell span of every tab.
func (v *formView) strip(th theme.Theme, width int) ([]segment.Seg, []stripSpan) {
	tabs := make([]stripTab, len(v.secNames))
	for i, name := range v.secNames {
		tabs[i] = stripTab{label: name, active: i == v.sec}
	}
	return stripRow(th, width, tabs, stripOpts{count: stripCount(v.sec, len(tabs))})
}

// sectionBounds is the half-open field range of one section.
func (v *formView) sectionBounds(s int) (int, int) {
	start := -1
	for i := range v.form.Fields {
		if v.fieldSec[i] == s {
			if start < 0 {
				start = i
			}
			continue
		}
		if start >= 0 {
			return start, i
		}
	}
	if start < 0 {
		return 0, 0
	}
	return start, len(v.form.Fields)
}

// firstFocusableIn is the first field tab lands on inside one section, -1 when
// the section has none.
func (v *formView) firstFocusableIn(s int) int {
	start, end := v.sectionBounds(s)
	for i := start; i < end; i++ {
		if v.focusable(i) {
			return i
		}
	}
	return -1
}

// lastFocusableIn is the field enter moves on from inside one section, -1 when
// the section has none.
func (v *formView) lastFocusableIn(s int) int {
	start, end := v.sectionBounds(s)
	for i := end - 1; i >= start; i-- {
		if v.focusable(i) {
			return i
		}
	}
	return -1
}

// goSection puts one section on screen and restores its focus and scroll top.
// A section with no focusable field carries no focus, so the reader sees its
// prose and moves on with the strip.
func (v *formView) goSection(s int) {
	if s < 0 || s >= len(v.secNames) || s == v.sec {
		return
	}
	v.secFocus[v.sec] = v.focus
	v.secTop[v.sec] = v.top
	v.sec = s
	v.focus = v.secFocus[s]
	if v.focus < 0 {
		v.focus = v.firstFocusableIn(s)
	}
	v.top = v.secTop[s]
	v.secFocus[s] = v.focus
}

// switchSection moves d sections and wraps, so tab and shift-tab walk the strip.
func (v *formView) switchSection(d int) {
	n := len(v.secNames)
	if n < 2 {
		return
	}
	v.goSection(((v.sec+d)%n + n) % n)
}

// stepSection moves to the next or previous section on a form that draws a
// strip, and to the next or previous row on a form that does not. One key, one
// meaning: tab is the section key, and a form with no section keeps the row
// meaning it always had.
func (v *formView) stepSection(d int) {
	if v.hasStrip() {
		v.switchSection(d)
		return
	}
	v.stepFocus(d)
}

// nextSectionWithFocus is the next section enter may land on: the next one that
// has a field to fill, -1 when none is left.
func (v *formView) nextSectionWithFocus(s int) int {
	for i := s + 1; i < len(v.secNames); i++ {
		if v.firstFocusableIn(i) >= 0 {
			return i
		}
	}
	return -1
}

// sectionWithFocus is the section tab lands on from s: the next one in the
// direction d that has a field, wrapping the strip, -1 when the form holds no
// field at all. It is how tab leaves a section that carries only prose.
func (v *formView) sectionWithFocus(s, d int) int {
	n := len(v.secNames)
	if n < 2 || d == 0 {
		return -1
	}
	for i := 1; i < n; i++ {
		j := ((s+d*i)%n + n) % n
		if v.firstFocusableIn(j) >= 0 {
			return j
		}
	}
	return -1
}

// focusAt puts the focus on one field and takes its section on screen, so a
// refusal lands on the tab that carries the field.
func (v *formView) focusAt(i int) {
	if i < 0 || i >= len(v.form.Fields) {
		return
	}
	v.goSection(v.fieldSec[i])
	v.focus = i
	v.secFocus[v.sec] = i
}
