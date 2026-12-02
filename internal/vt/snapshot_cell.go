package vt

// This file owns the snapshot's cell and style codecs: the packed colours, the
// protection bits, and the compact cell form.

import (
	"encoding/json"
	"fmt"
)

// rgbColorFlag marks an RGB colour in the packed uint32. Palette indices stay
// below it, so a packed value is unambiguous.
const rgbColorFlag = 1 << 24

// encodeColor packs a Color into a uint32: 0 is the default, 1+n a palette
// index, and rgbColorFlag|RGB an RGB colour.
func encodeColor(c Color) uint32 {
	switch c.Kind {
	case ColorPalette:
		return uint32(c.Index) + 1
	case ColorRGB:
		return rgbColorFlag | uint32(c.R)<<16 | uint32(c.G)<<8 | uint32(c.B)
	}
	return 0
}

// decodeColor unpacks a uint32 written by encodeColor.
func decodeColor(v uint32) Color {
	switch {
	case v == 0:
		return DefaultColor()
	case v&rgbColorFlag != 0:
		return RGBColor(uint8(v>>16), uint8(v>>8), uint8(v))
	default:
		return PaletteColor(uint8(v - 1))
	}
}

// encodeStyle converts a Style to its wire form.
func encodeStyle(s Style) SnapshotStyle {
	return SnapshotStyle{
		Fg:             encodeColor(s.Fg),
		Bg:             encodeColor(s.Bg),
		UnderlineColor: encodeColor(s.UnderlineColor),
		Underline:      s.Underline,
		Attrs:          s.Attrs,
	}
}

// style converts a wire style back to a Style.
func (s SnapshotStyle) style() Style {
	return Style{
		Fg:             decodeColor(s.Fg),
		Bg:             decodeColor(s.Bg),
		UnderlineColor: decodeColor(s.UnderlineColor),
		Underline:      s.Underline,
		Attrs:          s.Attrs,
	}
}

// encodeProtection packs the two protection bits.
func encodeProtection(p Protection) uint8 {
	var v uint8
	if p.DECSCA {
		v |= 1
	}
	if p.ISO {
		v |= 2
	}
	return v
}

// decodeProtection unpacks the two protection bits.
func decodeProtection(v uint8) Protection {
	return Protection{DECSCA: v&1 != 0, ISO: v&2 != 0}
}

// newSnapshotCell converts one grid cell to its wire form. style indexes the
// snapshot's style table.
func newSnapshotCell(c Cell, style uint16) SnapshotCell {
	return SnapshotCell{
		Text:         c.Content,
		Width:        c.Width,
		Style:        style,
		Link:         c.Link,
		Protected:    c.Protected,
		ISOProtected: c.ISOProtected,
	}
}

// cell converts a wire cell back to a grid cell, resolving its style index.
func (c SnapshotCell) cell(styles []SnapshotStyle) Cell {
	text := c.Text
	width := c.Width
	if width == WidthContinuation {
		return Continuation()
	}
	if text == "" {
		text = " "
	}
	if width != WidthWide {
		width = WidthNormal
	}
	st := DefaultStyle()
	if int(c.Style) < len(styles) {
		st = styles[c.Style].style()
	}
	return Cell{
		Content:      text,
		Width:        width,
		Style:        st,
		Link:         c.Link,
		Protected:    c.Protected,
		ISOProtected: c.ISOProtected,
	}
}

// cloneBytes copies b, so a snapshot and the terminal do not share a buffer.
func cloneBytes(b []byte) []byte {
	if len(b) == 0 {
		return nil
	}
	return append([]byte(nil), b...)
}

// isDefaultBlank reports whether c paints nothing and carries no state a
// restore would lose.
func isDefaultBlank(c Cell) bool {
	return c.Width == WidthNormal && c.Content == " " && c.Style == DefaultStyle() &&
		c.Link == "" && !c.Protected && !c.ISOProtected
}

// MarshalJSON writes the compact form: a string for a plain or blank cell, an
// object for everything else.
func (c SnapshotCell) MarshalJSON() ([]byte, error) {
	plain := c.Width == WidthNormal && c.Style == 0 &&
		c.Link == "" && !c.Protected && !c.ISOProtected
	if plain {
		if c.Text == " " {
			return []byte(`""`), nil
		}
		return json.Marshal(c.Text)
	}
	o := snapshotCellJSON{
		Text:  c.Text,
		Style: c.Style,
		Link:  c.Link,
		Prot:  encodeProtection(Protection{DECSCA: c.Protected, ISO: c.ISOProtected}),
	}
	switch c.Width {
	case WidthContinuation:
		o.Text = ""
		o.Cont = true
	case WidthWide:
		o.Wide = true
	}
	return json.Marshal(o)
}

// UnmarshalJSON reads either the string form or the object form.
func (c *SnapshotCell) UnmarshalJSON(b []byte) error {
	if len(b) == 0 {
		return fmt.Errorf("%w: empty cell", ErrSnapshotShape)
	}
	if b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		if s == "" {
			*c = SnapshotCell{Text: " ", Width: WidthNormal}
			return nil
		}
		*c = SnapshotCell{Text: s, Width: WidthNormal}
		return nil
	}
	var o snapshotCellJSON
	if err := json.Unmarshal(b, &o); err != nil {
		return err
	}
	*c = SnapshotCell{
		Text:         o.Text,
		Width:        WidthNormal,
		Style:        o.Style,
		Link:         o.Link,
		Protected:    o.Prot&1 != 0,
		ISOProtected: o.Prot&2 != 0,
	}
	if o.Cont {
		*c = SnapshotCell{Width: WidthContinuation}
		return nil
	}
	if o.Wide {
		c.Width = WidthWide
	}
	if c.Text == "" {
		c.Text = " "
	}
	return nil
}
