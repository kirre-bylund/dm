package ui

import (
	"bytes"
	"fmt"
	"math"
	"strings"

	"dm/internal/layout"
	"dm/internal/theme"
)

// squareGlyph is one square cell: an upper half block whose foreground is the
// cell's top subpixel and whose background is its bottom one. A rect of w cells
// by h rows therefore paints w by 2h square pixels, so a square field is twice
// as wide as it is tall.
const squareGlyph = "▀"

// Colour is the colour field's value: the square's cursor, one hue cell across
// and one lightness cell down, the saturation the whole square is pinned to,
// and the colour those three produce. The caller owns the value between frames
// and mutates it through the methods; Draw reads it and never writes it.
//
// The square's size is the caller's, set with Fit: a rect of w cells by h rows
// paints w by 2h square pixels, and a move that would leave the square stops on
// its edge. Nothing here holds a frame, a key byte or a keymap.
type Colour struct {
	hx, ly int       // hx and ly are the cursor's cell in the square.
	sat    float64   // sat is the square's pinned saturation, 0 to 1.
	rgb    theme.RGB // rgb is the colour the cursor's cell produces.
	w, h   int       // w and h are the square's cells, set by Fit.
	placed bool      // placed says the cursor has been projected onto the square.
}

// NewColour builds a colour from a #rrggbb string. The cursor is projected onto
// the square by the first Fit; until then the colour is the one the string
// names, exactly, and only its saturation is read back.
func NewColour(hex string) (Colour, error) {
	rgb, ok := parseColourHex(hex)
	if !ok {
		return Colour{}, fmt.Errorf("colour: %q is not #rrggbb", hex)
	}
	_, sat, _ := rgbToHSL(rgb)
	return Colour{rgb: rgb, sat: sat}, nil
}

// Hex is the colour as #rrggbb, the string a form carries.
func (c Colour) Hex() string { return c.rgb.Hex() }

// Fit sets the square's cell size and keeps the value paintable: the cursor is
// projected onto the square the first time, and clamped into it after a resize.
// A caller sets the same size it hands to Draw, so a press, a move and the
// painted cell always agree.
func (c *Colour) Fit(w, h int) {
	if w < 1 {
		w = 1
	}
	if h < 1 {
		h = 1
	}
	if c.placed && w == c.w && h == c.h {
		return
	}
	fresh := !c.placed
	c.w, c.h = w, h
	c.placed = true
	if fresh {
		// A picked colour keeps its exact value; the cursor only says where it
		// sits on this square.
		hue, sat, light := rgbToHSL(c.rgb)
		c.sat = sat
		c.hx = clampInt(int(hue/360*float64(w)), 0, w-1)
		c.ly = clampInt(int((1-light)*float64(h)), 0, h-1)
		return
	}
	c.hx = clampInt(c.hx, 0, w-1)
	c.ly = clampInt(c.ly, 0, h-1)
	c.rgb = c.colour()
}

// Left moves the cursor one hue cell towards the square's left edge.
func (c *Colour) Left() { c.step(-1, 0) }

// Right moves the cursor one hue cell towards the square's right edge.
func (c *Colour) Right() { c.step(1, 0) }

// Up moves the cursor one lightness cell towards the square's top edge.
func (c *Colour) Up() { c.step(0, -1) }

// Down moves the cursor one lightness cell towards the square's bottom edge.
func (c *Colour) Down() { c.step(0, 1) }

// PageLeft moves the cursor eight hue cells towards the left edge.
func (c *Colour) PageLeft() { c.step(-8, 0) }

// PageRight moves the cursor eight hue cells towards the right edge.
func (c *Colour) PageRight() { c.step(8, 0) }

// PageUp moves the cursor eight lightness cells towards the top edge.
func (c *Colour) PageUp() { c.step(0, -8) }

// PageDown moves the cursor eight lightness cells towards the bottom edge.
func (c *Colour) PageDown() { c.step(0, 8) }

// SetAt puts the cursor on the cell a press landed on, clamped to the square,
// and takes the colour of that cell.
func (c *Colour) SetAt(x, y int) {
	if c.w < 1 || c.h < 1 {
		return
	}
	c.hx = clampInt(x, 0, c.w-1)
	c.ly = clampInt(y, 0, c.h-1)
	c.rgb = c.colour()
}

// SetSaturation pins the whole square to f, clamped to 0..1, and takes the
// colour the cursor produces at that saturation.
func (c *Colour) SetSaturation(f float64) {
	if f < 0 {
		f = 0
	}
	if f > 1 {
		f = 1
	}
	c.sat = f
	c.rgb = c.colour()
}

// step moves the cursor by whole cells and takes the colour it lands on. Every
// move clamps at the edge, so no move leaves the square.
func (c *Colour) step(dx, dy int) {
	if c.w < 1 || c.h < 1 {
		return
	}
	c.hx = clampInt(c.hx+dx, 0, c.w-1)
	c.ly = clampInt(c.ly+dy, 0, c.h-1)
	c.rgb = c.colour()
}

// colour is the cursor cell's colour: its hue across, its top subpixel down, on
// the pinned saturation. A value Fit has not sized keeps the colour it was built
// with.
func (c Colour) colour() theme.RGB {
	if c.w < 1 || c.h < 1 {
		return c.rgb
	}
	return hslToRGB(c.hueAt(c.hx, c.w), c.sat, colourLightAt(2*c.ly, c.h))
}

// ColourProps is one frame of a colour field: the rects it paints and the
// colours it paints with. The caller builds it and Draw reads it; nothing in it
// survives the frame.
type ColourProps struct {
	Rect   layout.Rect // Rect is the square: w cells by h rows paint w by 2h pixels.
	Bar    layout.Rect // Bar is the saturation bar; a zero size paints no bar.
	Ground theme.RGB   // Ground is the bar's ground.
	Dim    theme.RGB   // Dim is the bar's empty track and an inactive cursor.
	Text   theme.RGB   // Text is the cursor while the field is not Active.
	Handle theme.RGB   // Handle is the cursor and the bar's handle while Active.
	Active bool        // Active says whether the handles wear the Handle colour.
}

// Draw paints the square, one upper half block per cell, and the saturation bar
// under it. It writes the cells of both rects and nothing else, so a caller's
// ground, label and neighbours are left alone.
//
// The cursor is one solid cell: a gradient neighbour is too close in colour to
// read as a marker, so the marker wins over the pixel. The bar's filled share is
// the colour itself, its handle is one cell at the pinned saturation and the
// track behind it is the dim shadow.
func (c Colour) Draw(buf *bytes.Buffer, th theme.Theme, p ColourProps) {
	if p.Rect.W > 0 && p.Rect.H > 0 {
		c.drawSquare(buf, p, p.Rect)
	}
	if p.Bar.W > 0 && p.Bar.H > 0 {
		c.drawBar(buf, th, p, p.Bar)
	}
}

// drawSquare paints the gradient and the cursor.
func (c Colour) drawSquare(buf *bytes.Buffer, p ColourProps, r layout.Rect) {
	cx, cy := c.hx, c.ly
	if cx > r.W-1 {
		cx = r.W - 1
	}
	if cy > r.H-1 {
		cy = r.H - 1
	}
	if cx < 0 {
		cx = 0
	}
	if cy < 0 {
		cy = 0
	}
	handle := p.Text
	if p.Active {
		handle = p.Handle
	}
	for y := 0; y < r.H; y++ {
		fmt.Fprintf(buf, "\x1b[%d;%dH", r.Y+y+1, r.X+1)
		for x := 0; x < r.W; x++ {
			if x == cx && y == cy {
				buf.WriteString(theme.Style{
					Fg: styleColor(handle), Bg: styleColor(handle),
				}.SGR())
				buf.WriteString(squareGlyph)
				continue
			}
			top := hslToRGB(c.hueAt(x, r.W), c.sat, colourLightAt(2*y, r.H))
			bottom := hslToRGB(c.hueAt(x, r.W), c.sat, colourLightAt(2*y+1, r.H))
			// Coalesce the run of neighbours that share both subpixels, and
			// stop at the cursor so it is never painted over.
			end := x + 1
			for end < r.W && !(end == cx && y == cy) {
				if hslToRGB(c.hueAt(end, r.W), c.sat, colourLightAt(2*y, r.H)) != top ||
					hslToRGB(c.hueAt(end, r.W), c.sat, colourLightAt(2*y+1, r.H)) != bottom {
					break
				}
				end++
			}
			buf.WriteString(theme.Style{
				Fg: styleColor(top), Bg: styleColor(bottom),
			}.SGR())
			buf.WriteString(strings.Repeat(squareGlyph, end-x))
			x = end - 1
		}
	}
	buf.WriteString("\x1b[0m")
}

// drawBar paints the saturation bar: the filled share in the colour, the handle
// one cell wide, the track behind it in the dim shadow.
func (c Colour) drawBar(buf *bytes.Buffer, th theme.Theme, p ColourProps, r layout.Rect) {
	handle := p.Text
	if p.Active {
		handle = p.Handle
	}
	filled := 0
	if r.W > 1 {
		filled = int(c.sat*float64(r.W-1) + 0.5)
	}
	if filled < 0 {
		filled = 0
	}
	if filled > r.W-1 {
		filled = r.W - 1
	}
	for y := 0; y < r.H; y++ {
		fmt.Fprintf(buf, "\x1b[%d;%dH", r.Y+y+1, r.X+1)
		for x := 0; x < r.W; x++ {
			fg, glyph := p.Dim, th.Glyphs.Shadow
			switch {
			case x == filled:
				fg, glyph = handle, squareGlyph
			case x < filled:
				fg, glyph = c.rgb, squareGlyph
			}
			end := x + 1
			for end < r.W {
				fgNext, glyphNext := p.Dim, th.Glyphs.Shadow
				switch {
				case end == filled:
					fgNext, glyphNext = handle, squareGlyph
				case end < filled:
					fgNext, glyphNext = c.rgb, squareGlyph
				}
				if fgNext != fg || glyphNext != glyph {
					break
				}
				end++
			}
			buf.WriteString(theme.Style{
				Fg: styleColor(fg), Bg: styleColor(p.Ground),
			}.SGR())
			buf.WriteString(strings.Repeat(glyph, end-x))
			x = end - 1
		}
	}
	buf.WriteString("\x1b[0m")
}

// hueAt is the hue in degrees of the xth cell of a w cell square: the cell's
// centre sits on its share of the circle.
func (c Colour) hueAt(x, w int) float64 {
	return (float64(x) + 0.5) / float64(w) * 360
}

// colourLightAt is the lightness of one subpixel row of a h row square: the
// top subpixel is the lightest, the last bottom subpixel the darkest.
func colourLightAt(sub, h int) float64 {
	return 1 - (float64(sub)+0.5)/(2*float64(h))
}

// parseColourHex reads #rrggbb, either case. It refuses every other shape, so a
// caller can tell a real default from a typo.
func parseColourHex(s string) (theme.RGB, bool) {
	if len(s) != 7 || s[0] != '#' {
		return theme.RGB{}, false
	}
	var out [3]int
	for i := 0; i < 3; i++ {
		hi, ok := hexDigit(s[1+i*2])
		if !ok {
			return theme.RGB{}, false
		}
		lo, ok := hexDigit(s[2+i*2])
		if !ok {
			return theme.RGB{}, false
		}
		out[i] = int(hi)<<4 | int(lo)
	}
	return theme.RGB{R: out[0], G: out[1], B: out[2]}, true
}

// hexDigit is one hex digit of either case.
func hexDigit(b byte) (uint8, bool) {
	switch {
	case b >= '0' && b <= '9':
		return b - '0', true
	case b >= 'a' && b <= 'f':
		return b - 'a' + 10, true
	case b >= 'A' && b <= 'F':
		return b - 'A' + 10, true
	}
	return 0, false
}

// hslToRGB converts hue in degrees and saturation and lightness in 0..1.
func hslToRGB(h, s, l float64) theme.RGB {
	h = math.Mod(h, 360)
	if h < 0 {
		h += 360
	}
	chroma := (1 - math.Abs(2*l-1)) * s
	x := chroma * (1 - math.Abs(math.Mod(h/60, 2)-1))
	m := l - chroma/2
	var r, g, b float64
	switch {
	case h < 60:
		r, g, b = chroma, x, 0
	case h < 120:
		r, g, b = x, chroma, 0
	case h < 180:
		r, g, b = 0, chroma, x
	case h < 240:
		r, g, b = 0, x, chroma
	case h < 300:
		r, g, b = x, 0, chroma
	default:
		r, g, b = chroma, 0, x
	}
	return theme.RGB{R: to255(r + m), G: to255(g + m), B: to255(b + m)}
}

// rgbToHSL is the inverse. A grey has no hue and no saturation.
func rgbToHSL(c theme.RGB) (h, s, l float64) {
	r, g, b := float64(c.R)/255, float64(c.G)/255, float64(c.B)/255
	max := math.Max(r, math.Max(g, b))
	min := math.Min(r, math.Min(g, b))
	l = (max + min) / 2
	if max == min {
		return 0, 0, l
	}
	d := max - min
	if l > 0.5 {
		s = d / (2 - max - min)
	} else {
		s = d / (max + min)
	}
	switch max {
	case r:
		h = math.Mod((g-b)/d, 6)
	case g:
		h = (b-r)/d + 2
	default:
		h = (r-g)/d + 4
	}
	h *= 60
	if h < 0 {
		h += 360
	}
	return h, s, l
}

// to255 rounds a 0..1 channel to its 8-bit value and holds it in range.
func to255(v float64) int {
	n := int(math.Round(v * 255))
	if n < 0 {
		return 0
	}
	if n > 255 {
		return 255
	}
	return n
}

// clampInt holds v in [lo, hi].
func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
