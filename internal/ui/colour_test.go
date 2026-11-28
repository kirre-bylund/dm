package ui

import (
	"bytes"
	"testing"

	"dm/internal/layout"
	"dm/internal/theme"
	"dm/internal/vt"
)

// colourSquare is one drawn square and bar, small enough to read a cell.
func colourSquare() (layout.Rect, layout.Rect) {
	return layout.Rect{X: 3, Y: 2, W: 20, H: 10}, layout.Rect{X: 3, Y: 13, W: 20, H: 1}
}

// colourProps is one frame of the field: the theme's colours on the rail, with
// the field focused so the handles wear the bright colour.
func colourProps(th theme.Theme, sq, bar layout.Rect) ColourProps {
	return ColourProps{
		Rect:   sq,
		Bar:    bar,
		Ground: th.Palette.RailBG,
		Dim:    th.Palette.RailDim,
		Text:   th.Palette.RailText,
		Handle: th.Palette.BarAccent,
		Active: true,
	}
}

// colourTerm draws c into a terminal tall and wide enough for the frame.
func colourTerm(t *testing.T, c Colour, p ColourProps, cols, rows int) *vt.Term {
	t.Helper()
	var buf bytes.Buffer
	c.Draw(&buf, theme.DefaultTheme(), p)
	term := vt.NewTerm(cols, rows)
	term.Write(buf.Bytes())
	term.Flush()
	return term
}

// vtColour is a theme colour as the terminal grid stores it.
func vtColour(c theme.RGB) vt.Color { return vt.RGBColor(uint8(c.R), uint8(c.G), uint8(c.B)) }

// TestColourCellPaintsTheColourItNames: a cell of the square paints the hue of
// its column and the lightness of its subpixels, and the value's SetAt lands on
// exactly that colour.
func TestColourCellPaintsTheColourItNames(t *testing.T) {
	th := theme.DefaultTheme()
	c, err := NewColour("#bb9af7")
	if err != nil {
		t.Fatalf("NewColour: %v", err)
	}
	sq, bar := colourSquare()
	c.Fit(sq.W, sq.H)
	term := colourTerm(t, c, colourProps(th, sq, bar), 30, 16)

	// Every cell but the cursor paints its own hue and lightness. The cursor
	// is the one solid cell, so it is sampled apart.
	c.SetAt(6, 3)
	term = colourTerm(t, c, colourProps(th, sq, bar), 30, 16)
	for _, at := range []struct{ x, y int }{{0, 0}, {5, 2}, {19, 9}, {12, 7}} {
		cell := term.Grid().Cell(sq.X+at.x, sq.Y+at.y)
		top := hslToRGB(c.hueAt(at.x, sq.W), c.sat, colourLightAt(2*at.y, sq.H))
		bottom := hslToRGB(c.hueAt(at.x, sq.W), c.sat, colourLightAt(2*at.y+1, sq.H))
		if cell.Content != squareGlyph {
			t.Fatalf("cell %d,%d = %q, want the half block", at.x, at.y, cell.Content)
		}
		if cell.Style.Fg != vtColour(top) {
			t.Fatalf("cell %d,%d fg = %+v, want %+v", at.x, at.y, cell.Style.Fg, vtColour(top))
		}
		if cell.Style.Bg != vtColour(bottom) {
			t.Fatalf("cell %d,%d bg = %+v, want %+v", at.x, at.y, cell.Style.Bg, vtColour(bottom))
		}
	}

	// SetAt names the colour of the cell it landed on, and the painted cell
	// agrees with it.
	cursor := term.Grid().Cell(sq.X+c.hx, sq.Y+c.ly)
	if c.hx != 6 || c.ly != 3 {
		t.Fatalf("SetAt landed on %d,%d, want 6,3", c.hx, c.ly)
	}
	if cursor.Style.Fg != cursor.Style.Bg {
		t.Fatalf("the cursor is not one solid cell: fg %+v bg %+v", cursor.Style.Fg, cursor.Style.Bg)
	}
	if cursor.Style.Fg != vtColour(th.Palette.BarAccent) {
		t.Fatalf("the cursor is not the handle colour: %+v", cursor.Style.Fg)
	}
	want := hslToRGB(c.hueAt(6, sq.W), c.sat, colourLightAt(2*3, sq.H))
	if c.Hex() != want.Hex() {
		t.Fatalf("SetAt gave %s, want the cell's colour %s", c.Hex(), want.Hex())
	}
}

// TestColourPressOutsideClamps: a pointer outside the square lands on the
// nearest edge cell, never off the field.
func TestColourPressOutsideClamps(t *testing.T) {
	c, err := NewColour("#bb9af7")
	if err != nil {
		t.Fatalf("NewColour: %v", err)
	}
	c.Fit(20, 10)
	c.SetAt(-4, 99)
	if c.hx != 0 || c.ly != 9 {
		t.Fatalf("a press above and right landed on %d,%d, want 0,9", c.hx, c.ly)
	}
	if want := hslToRGB(c.hueAt(0, 20), c.sat, colourLightAt(2*9, 10)); c.rgb != want {
		t.Fatalf("clamped press gave %v, want %v", c.rgb, want)
	}
	c.SetAt(500, -500)
	if c.hx != 19 || c.ly != 0 {
		t.Fatalf("a press below and left landed on %d,%d, want 19,0", c.hx, c.ly)
	}
}

// TestColourStepsOneAndEight: every move lands on the cell its step names, and
// every move stops at the edge.
func TestColourStepsOneAndEight(t *testing.T) {
	c, err := NewColour("#bb9af7")
	if err != nil {
		t.Fatalf("NewColour: %v", err)
	}
	c.Fit(20, 10)
	c.SetAt(10, 5)
	steps := []struct {
		name string
		op   func()
		hx   int
		ly   int
	}{
		{"right one", c.Right, 11, 5},
		{"left one", c.Left, 10, 5},
		{"down one", c.Down, 10, 6},
		{"up one", c.Up, 10, 5},
		{"right eight", c.PageRight, 18, 5},
		{"left eight", c.PageLeft, 10, 5},
		{"down eight", c.PageDown, 10, 9},
		{"up eight", c.PageUp, 10, 1},
	}
	for _, s := range steps {
		s.op()
		if c.hx != s.hx || c.ly != s.ly {
			t.Fatalf("%s: cursor %d,%d, want %d,%d", s.name, c.hx, c.ly, s.hx, s.ly)
		}
	}
	// Every move recolours from the cell it lands on.
	before := c.rgb
	c.Right()
	if c.rgb == before {
		t.Fatal("a hue step did not move the colour")
	}
	if want := hslToRGB(c.hueAt(c.hx, 20), c.sat, colourLightAt(2*c.ly, 10)); c.rgb != want {
		t.Fatalf("a step gave %v, want the cell's colour %v", c.rgb, want)
	}

	// The edges hold against a burst of moves in one direction.
	for i := 0; i < 40; i++ {
		c.PageRight()
		c.PageDown()
	}
	if c.hx != 19 || c.ly != 9 {
		t.Fatalf("a burst ran past the corner: %d,%d", c.hx, c.ly)
	}
	for i := 0; i < 40; i++ {
		c.PageLeft()
		c.PageUp()
	}
	if c.hx != 0 || c.ly != 0 {
		t.Fatalf("a burst ran past the origin: %d,%d", c.hx, c.ly)
	}
}

// TestColourSaturationBar: the pinned saturation moves with SetSaturation,
// clamps at both ends, and the bar's handle sits on the cell it names.
func TestColourSaturationBar(t *testing.T) {
	th := theme.DefaultTheme()
	c, err := NewColour("#bb9af7")
	if err != nil {
		t.Fatalf("NewColour: %v", err)
	}
	sq, bar := colourSquare()
	c.Fit(sq.W, sq.H)
	c.SetAt(10, 5)

	c.SetSaturation(1)
	if c.sat != 1 {
		t.Fatalf("saturation = %v, want 1", c.sat)
	}
	term := colourTerm(t, c, colourProps(th, sq, bar), 30, 16)
	last := term.Grid().Cell(bar.X+bar.W-1, bar.Y)
	if last.Style.Fg != vtColour(th.Palette.BarAccent) {
		t.Fatalf("the handle is not on the last cell: fg %+v", last.Style.Fg)
	}

	c.SetSaturation(0)
	if c.sat != 0 {
		t.Fatalf("saturation = %v, want 0", c.sat)
	}
	term = colourTerm(t, c, colourProps(th, sq, bar), 30, 16)
	first := term.Grid().Cell(bar.X, bar.Y)
	if first.Style.Fg != vtColour(th.Palette.BarAccent) {
		t.Fatalf("the handle is not on the first cell: fg %+v", first.Style.Fg)
	}
	// Zero saturation is grey everywhere, whatever the hue.
	for _, x := range []int{0, 7, 19} {
		cell := term.Grid().Cell(sq.X+x, sq.Y+2)
		if !grey(cell.Style.Fg) || !grey(cell.Style.Bg) {
			t.Fatalf("a grey cell %d kept a hue: fg %+v bg %+v", x, cell.Style.Fg, cell.Style.Bg)
		}
	}

	c.SetSaturation(2)
	if c.sat != 1 {
		t.Fatalf("saturation = %v, want it clamped to 1", c.sat)
	}
	c.SetSaturation(-1)
	if c.sat != 0 {
		t.Fatalf("saturation = %v, want it clamped to 0", c.sat)
	}
	c.SetSaturation(0.5)
	if want := hslToRGB(c.hueAt(c.hx, sq.W), 0.5, colourLightAt(2*c.ly, sq.H)); c.rgb != want {
		t.Fatalf("saturation 0.5 gave %v, want %v", c.rgb, want)
	}
}

// TestColourRoundTrip: a theme accent survives the HSL round trip within one
// step per channel, which is what a declared default needs.
func TestColourRoundTrip(t *testing.T) {
	th := theme.DefaultTheme()
	for _, accent := range th.Accents {
		h, s, l := rgbToHSL(accent)
		got := hslToRGB(h, s, l)
		if abs(got.R-accent.R) > 1 || abs(got.G-accent.G) > 1 || abs(got.B-accent.B) > 1 {
			t.Fatalf("%v round-tripped to %v", accent, got)
		}
		c, err := NewColour(accent.Hex())
		if err != nil {
			t.Fatalf("NewColour(%s): %v", accent.Hex(), err)
		}
		if c.Hex() != accent.Hex() {
			t.Fatalf("%s became %s before the first Fit", accent.Hex(), c.Hex())
		}
		c.Fit(40, 20)
		if c.hx < 0 || c.hx > 39 || c.ly < 0 || c.ly > 19 {
			t.Fatalf("%s was projected off the square: %d,%d", accent.Hex(), c.hx, c.ly)
		}
	}
}

// TestColourGreyHasNoHue: a grey carries no hue and no saturation, so it never
// lands on a colour the square could not paint.
func TestColourGreyHasNoHue(t *testing.T) {
	for _, grey := range []theme.RGB{{R: 20, G: 20, B: 20}, {R: 0, G: 0, B: 0}, {R: 255, G: 255, B: 255}} {
		h, s, _ := rgbToHSL(grey)
		if h != 0 || s != 0 {
			t.Fatalf("%v has hue %v saturation %v, want none", grey, h, s)
		}
	}
	if got := hslToRGB(0, 0, 0.5); got.R != got.G || got.G != got.B {
		t.Fatalf("zero saturation gave %v, want grey", got)
	}
}

// TestColourRefusesABadHex: only #rrggbb builds a colour.
func TestColourRefusesABadHex(t *testing.T) {
	for _, bad := range []string{"", "#", "bb9af7", "#bb9af", "#bb9af77", "#gg9af7", "#bb9 f7", "red"} {
		if _, err := NewColour(bad); err == nil {
			t.Fatalf("NewColour(%q) built a colour", bad)
		}
	}
	for _, good := range []string{"#bb9af7", "#BB9AF7", "#000000", "#ffffff"} {
		if _, err := NewColour(good); err != nil {
			t.Fatalf("NewColour(%q): %v", good, err)
		}
	}
}

// TestColourDrawStaysInItsRect: Draw writes the square's cells and the bar's
// cells and not one cell outside either rect.
func TestColourDrawStaysInItsRect(t *testing.T) {
	th := theme.DefaultTheme()
	c, err := NewColour("#6edceb")
	if err != nil {
		t.Fatalf("NewColour: %v", err)
	}
	sq, bar := colourSquare()
	c.Fit(sq.W, sq.H)
	p := colourProps(th, sq, bar)
	cols, rows := 40, 20
	term := colourTerm(t, c, p, cols, rows)
	grid := term.Grid()
	inside := func(x, y int) bool {
		if x >= sq.X && x < sq.X+sq.W && y >= sq.Y && y < sq.Y+sq.H {
			return true
		}
		return x >= bar.X && x < bar.X+bar.W && y >= bar.Y && y < bar.Y+bar.H
	}
	for y := 0; y < rows; y++ {
		for x := 0; x < cols; x++ {
			cell := grid.Cell(x, y)
			if inside(x, y) {
				if cell.Content == " " {
					t.Fatalf("cell %d,%d inside a rect was left blank", x, y)
				}
				if cell.Style.Fg.Kind != vt.ColorRGB || cell.Style.Bg.Kind != vt.ColorRGB {
					t.Fatalf("cell %d,%d inside a rect kept a default colour: %+v", x, y, cell.Style)
				}
				continue
			}
			if cell.Content != " " || cell.Style != vt.DefaultStyle() {
				t.Fatalf("cell %d,%d outside both rects was written: %q %+v", x, y, cell.Content, cell.Style)
			}
		}
	}
}

// TestColourDrawNeedsARect: an unsized field paints nothing, so a caller that
// gives it no room leaves the ground alone.
func TestColourDrawNeedsARect(t *testing.T) {
	th := theme.DefaultTheme()
	c, err := NewColour("#bb9af7")
	if err != nil {
		t.Fatalf("NewColour: %v", err)
	}
	p := ColourProps{Ground: th.Palette.RailBG, Dim: th.Palette.RailDim,
		Text: th.Palette.RailText, Handle: th.Palette.BarAccent}
	var buf bytes.Buffer
	c.Draw(&buf, th, p)
	if buf.Len() != 0 {
		t.Fatalf("a field with no rect wrote %q", buf.String())
	}
}

// grey reports whether a terminal colour has no hue: its channels are equal.
func grey(c vt.Color) bool {
	return c.Kind == vt.ColorRGB && c.R == c.G && c.G == c.B
}

// abs is the distance of v from zero.
func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
