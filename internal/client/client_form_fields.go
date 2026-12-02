package client

// The form's field state: the draft each field opens on, and the answer map the
// reader's draft becomes.

import (
	"fmt"
	"strings"

	"dm/internal/form"
	"dm/internal/theme"
	"dm/internal/ui"
	"dm/internal/wire"
)

// reset sizes the per-field draft to the form's fields and fills each one from
// the declared value, so a form opened with defaults shows them and a fresh form
// never inherits another form's draft. A colour default that is not #rrggbb is
// refused here, as a note on the field, and the field starts from the first
// theme accent: one bad default never fails the whole form.
func (v *formView) reset(th theme.Theme) {
	v.buildSections()
	n := len(v.form.Fields)
	v.texts = make([]ui.Input, n)
	v.on = make([]bool, n)
	v.pick = make([]int, n)
	v.multi = make([][]bool, n)
	v.sel = make([]int, n)
	v.nums = make([]int, n)
	v.colours = make([]ui.Colour, n)
	v.colourNote = make([]string, n)
	for i := range v.form.Fields {
		v.pick[i] = -1
		f := v.form.Fields[i]
		switch f.Kind {
		case form.KindText:
			if s, ok := f.Value.(string); ok {
				v.texts[i].SetValue(s)
			}
		case form.KindToggle:
			if b, ok := f.Value.(bool); ok {
				v.on[i] = b
			}
		case form.KindChoice:
			if s, ok := f.Value.(string); ok {
				for j, o := range f.Options {
					if string(o) == s {
						v.pick[i] = j
						v.sel[i] = j
					}
				}
			}
		case form.KindMulti:
			v.multi[i] = make([]bool, len(f.Options))
			for _, s := range formStrings(f.Value) {
				for j, o := range f.Options {
					if string(o) == s {
						v.multi[i][j] = true
						v.sel[i] = j
					}
				}
			}
		case form.KindNumber, form.KindRange:
			v.nums[i] = formClampInt(formFieldInt(f), f)
		case form.KindColour:
			v.colours[i], v.colourNote[i] = formColour(f, th)
		}
	}
	v.sec = 0
	v.secFocus = make([]int, len(v.secNames))
	for i := range v.secFocus {
		v.secFocus[i] = -1
	}
	v.secTop = make([]int, len(v.secNames))
	// The opening focus belongs to the section on screen. A section that
	// holds only prose carries none, and its keys are the strip's.
	v.focus = v.firstFocusableIn(v.sec)
	v.top = 0
	v.note = ""
	v.pending = false
	v.secFocus[v.sec] = v.focus
}

// formColour is one colour field's starting value: the declared #rrggbb, or the
// first theme accent when the field declares none. A declared value that is not
// #rrggbb is refused as the note the field wears, and the accent stands in for
// it, so a caller's typo costs one row and not the whole form.
func formColour(f wire.FormField, th theme.Theme) (ui.Colour, string) {
	accent, _ := ui.NewColour(th.Accents[0].Hex())
	s, ok := f.Value.(string)
	if !ok || strings.TrimSpace(s) == "" {
		return accent, ""
	}
	c, err := ui.NewColour(s)
	if err != nil {
		return accent, fmt.Sprintf("%s is not #rrggbb, starting from the theme accent", s)
	}
	return c, ""
}

// formStrings reads a multi field's declared value, which arrives as []string
// from a hand-built snapshot and as []any from the wire.
func formStrings(v any) []string {
	switch ss := v.(type) {
	case []string:
		return ss
	case []any:
		out := make([]string, 0, len(ss))
		for _, e := range ss {
			if s, ok := e.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

// formFieldInt is a number or range field's declared value. encoding/json
// decodes every number into float64, so the two shapes are both read.
func formFieldInt(f wire.FormField) int {
	switch n := f.Value.(type) {
	case int:
		return n
	case int64:
		return int(n)
	case float64:
		return int(n)
	}
	if f.Kind == form.KindRange && f.Min != nil {
		return *f.Min
	}
	if f.Min != nil && *f.Min > 0 {
		return *f.Min
	}
	return 0
}

// formClampInt holds a value inside the field's declared bounds.
func formClampInt(n int, f wire.FormField) int {
	if f.Min != nil && n < *f.Min {
		n = *f.Min
	}
	if f.Max != nil && n > *f.Max {
		n = *f.Max
	}
	return n
}

// values is the answer the reader has given: one entry per field that carries
// one. A note carries none, so it is never sent; a blank optional text and an
// empty optional multi are left out, and a required one the reader left blank is
// left out too so the daemon names it in its refusal. A colour always carries
// #rrggbb, because the field has no empty state.
func (v *formView) values() form.Values {
	vals := form.Values{}
	for i, f := range v.form.Fields {
		switch f.Kind {
		case form.KindText:
			if s := v.texts[i].String(); strings.TrimSpace(s) != "" {
				vals[f.Name] = s
			}
		case form.KindNumber, form.KindRange:
			vals[f.Name] = v.nums[i]
		case form.KindToggle:
			vals[f.Name] = v.on[i]
		case form.KindChoice:
			if j := v.pick[i]; j >= 0 && j < len(f.Options) {
				vals[f.Name] = string(f.Options[j])
			}
		case form.KindMulti:
			picks := make([]string, 0, len(f.Options))
			for j, on := range v.multi[i] {
				if on && j < len(f.Options) {
					picks = append(picks, string(f.Options[j]))
				}
			}
			if len(picks) > 0 {
				vals[f.Name] = picks
			}
		case form.KindColour:
			vals[f.Name] = v.colours[i].Hex()
		}
	}
	return vals
}
