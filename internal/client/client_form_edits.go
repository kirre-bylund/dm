package client

// The form's edits: the focus walk inside a section, and the one keypress that
// moves or takes the value of the focused row.

import (
	"strings"

	"dm/internal/form"
	"dm/internal/wire"
)

// focusable reports whether a field takes the focus. A note is prose, so it does
// not.
func (v *formView) focusable(i int) bool {
	if i < 0 || i >= len(v.form.Fields) {
		return false
	}
	switch v.form.Fields[i].Kind {
	case form.KindText, form.KindNumber, form.KindRange,
		form.KindToggle, form.KindChoice, form.KindMulti, form.KindColour:
		return true
	}
	return false
}

// lastFocusable is the field enter submits from, -1 when the form has none.
func (v *formView) lastFocusable() int {
	for i := len(v.form.Fields) - 1; i >= 0; i-- {
		if v.focusable(i) {
			return i
		}
	}
	return -1
}

// stepFocus moves the focus d focusable rows inside the section on screen,
// wrapping the way the section does. The notes between two rows are stepped
// over, because they take no focus. A section with no row to fill takes no
// keystroke of its own, so the move carries the reader to the next section that
// has one, wrapping the strip.
func (v *formView) stepFocus(d int) {
	if len(v.form.Fields) == 0 {
		return
	}
	start, end := v.sectionBounds(v.sec)
	if v.focus < 0 || v.focus < start || v.focus >= end {
		if s := v.sectionWithFocus(v.sec, d); s >= 0 {
			v.goSection(s)
		}
		return
	}
	n := end - start
	if n <= 0 {
		return
	}
	for i := 1; i < n; i++ {
		j := start + (((v.focus-start)+d*i)%n+n)%n
		if v.focusable(j) {
			v.focus = j
			v.secFocus[v.sec] = j
			v.note = ""
			return
		}
	}
}

// adjust moves the focused row's value one step: the caret of a text row, the
// step of a number or a range, the option cursor of a choice or a multi, and the
// hue of a colour. A toggle takes no adjust: space or enter turns it.
func (v *formView) adjust(d int) {
	if !v.focusable(v.focus) {
		return
	}
	f := v.form.Fields[v.focus]
	switch f.Kind {
	case form.KindText:
		switch {
		case d < 0:
			v.texts[v.focus].Left()
		case d > 0:
			v.texts[v.focus].Right()
		}
	case form.KindNumber, form.KindRange:
		switch {
		case d < 0:
			v.stepNumber(f, v.focus, -1)
		case d > 0:
			v.stepNumber(f, v.focus, 1)
		}
	case form.KindChoice, form.KindMulti:
		n := len(f.Options)
		if n == 0 {
			return
		}
		j := v.sel[v.focus] + d
		if j < 0 {
			j = 0
		}
		if j >= n {
			j = n - 1
		}
		v.sel[v.focus] = j
	case form.KindColour:
		switch {
		case d < 0:
			v.colours[v.focus].Left()
		case d > 0:
			v.colours[v.focus].Right()
		}
	}
}

// colourLight moves a colour row's lightness, the second axis of a two-axis
// picker. j and k take it, because the arrows leave the row.
func (v *formView) colourLight(d int) {
	if !v.focusable(v.focus) || v.form.Fields[v.focus].Kind != form.KindColour {
		return
	}
	switch {
	case d < 0:
		v.colours[v.focus].Up()
	case d > 0:
		v.colours[v.focus].Down()
	}
}

// stepNumber moves a number or range value by the field's step, one step at a
// time, and stops on its bounds.
func (v *formView) stepNumber(f wire.FormField, i, dir int) {
	step := 1
	if f.Step != nil && *f.Step > 0 {
		step = *f.Step
	}
	v.nums[i] = formClampInt(v.nums[i]+dir*step, f)
}

// pickRow takes the pick inside the focused field: it flips a toggle, sets the
// choice to the option under the cursor, or flips that option of a multi.
func (v *formView) pickRow() {
	if !v.focusable(v.focus) {
		return
	}
	i := v.focus
	f := v.form.Fields[i]
	switch f.Kind {
	case form.KindToggle:
		v.on[i] = !v.on[i]
		return
	case form.KindChoice, form.KindMulti:
		if len(f.Options) == 0 {
			return
		}
		j := v.sel[i]
		if j < 0 || j >= len(f.Options) {
			j = 0
			v.sel[i] = 0
		}
		if f.Kind == form.KindChoice {
			v.pick[i] = j
			return
		}
		v.multi[i][j] = !v.multi[i][j]
	}
}

// pickDigit takes the option the digit names on the focused choice or multi.
// The choice sets its one pick; the multi flips that option alone, so a second
// digit adds a pick instead of replacing the first.
func (v *formView) pickDigit(n int) {
	if !v.focusable(v.focus) {
		return
	}
	i := v.focus
	f := v.form.Fields[i]
	if n < 0 || n >= len(f.Options) {
		return
	}
	v.sel[i] = n
	if f.Kind == form.KindChoice {
		v.pick[i] = n
		return
	}
	v.multi[i][n] = !v.multi[i][n]
}

// typeRune appends a printable key to a text field. Only text takes typing: a
// number and a range are moved with the arrows, so no draft can fail to parse
// under the reader.
func (v *formView) typeRune(r rune) {
	if !v.focusable(v.focus) {
		return
	}
	if v.form.Fields[v.focus].Kind != form.KindText {
		return
	}
	v.texts[v.focus].InsertRune(r)
}

// deleteRune removes the rune at the caret of a text field.
func (v *formView) deleteRune() {
	if v.focusable(v.focus) && v.form.Fields[v.focus].Kind == form.KindText {
		v.texts[v.focus].Delete()
	}
}

// backspaceRune removes the rune before the caret of a text field.
func (v *formView) backspaceRune() {
	if v.focusable(v.focus) && v.form.Fields[v.focus].Kind == form.KindText {
		v.texts[v.focus].Backspace()
	}
}

// focusFieldNamed moves the focus to the first focusable field the daemon's
// message names between quotes. A refusal that names no field leaves the focus
// where the reader left it.
func (v *formView) focusFieldNamed(msg string) {
	for i, f := range v.form.Fields {
		if v.focusable(i) && strings.Contains(msg, `"`+f.Name+`"`) {
			v.focusAt(i)
			return
		}
	}
}

// focusText reports whether the focused row takes typing.
func (v *formView) focusText() bool {
	return v.focusKind(form.KindText)
}

// focusKind reports whether the focused row is a field of one kind.
func (v *formView) focusKind(kind string) bool {
	return v.focusable(v.focus) && v.form.Fields[v.focus].Kind == kind
}
