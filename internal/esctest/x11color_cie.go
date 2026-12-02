package esctest

// The CIE colour spaces: the parsers for CIEuvY, CIExyY, CIELab and CIELuv, the
// conversions that turn each into CIEXYZ, the RGB gamut compression they share
// and the vector helpers the matrices need.

import (
	"math"
)

func parseCIEXYZColor(s string) (rgb, bool) {
	v, ok := parseFloats(s[7:])
	if !ok || v[1] < -xlibEpsilon || v[1] > 1+xlibEpsilon {
		return rgb{}, false
	}
	return rgbFromXYZ(xyz{v[0], v[1], v[2]}), true
}

func parseCIEuvYColor(s string) (rgb, bool) {
	v, ok := parseFloats(s[7:])
	if !ok || v[2] < -xlibEpsilon || v[2] > 1+xlibEpsilon {
		return rgb{}, false
	}
	return rgbFromXYZ(uvYToXYZ(uvY{v[0], v[1], v[2]})), true
}

func parseCIExyYColor(s string) (rgb, bool) {
	v, ok := parseFloats(s[7:])
	if !ok || v[0] < -xlibEpsilon || v[0] > 1+xlibEpsilon ||
		v[1] < -xlibEpsilon || v[1] > 1+xlibEpsilon ||
		v[2] < -xlibEpsilon || v[2] > 1+xlibEpsilon {
		return rgb{}, false
	}
	return rgbFromXYZ(xyYToXYZ(v[0], v[1], v[2])), true
}

func parseCIELabColor(s string) (rgb, bool) {
	v, ok := parseFloats(s[7:])
	if !ok || v[0] < -xlibEpsilon || v[0] > 100+xlibEpsilon {
		return rgb{}, false
	}
	return rgbFromXYZ(labToXYZ(v[0], v[1], v[2])), true
}

func parseCIELuvColor(s string) (rgb, bool) {
	v, ok := parseFloats(s[7:])
	if !ok || v[0] < -xlibEpsilon || v[0] > 100+xlibEpsilon {
		return rgb{}, false
	}
	return rgbFromXYZ(luvToXYZ(v[0], v[1], v[2])), true
}

func parseTekHVCColor(s string) (rgb, bool) {
	v, ok := parseFloats(s[7:])
	if !ok {
		return rgb{}, false
	}
	h := checkModifyHVC(hvc{v[0], v[1], v[2]})
	return rgbFromXYZ(hvcToXYZ(h)), true
}

// rgbFromXYZ converts CIEXYZ to RGB, compressing the gamut the way Xlib's
// default XcmsTekHVCClipC does, then quantises to 8 bits.
func rgbFromXYZ(c xyz) rgb {
	rgbI, ok := xyzToRGBi(c)
	if !ok {
		return rgb{}
	}
	return quantiseRGB(rgbFromRGBi(rgbI))
}

// xyzToRGBi converts CIEXYZ to RGBi, compressing the gamut when the colour is
// outside the screen's range.
func xyzToRGBi(c xyz) ([3]float64, bool) {
	tmp := matVec(xyzToRGBMatrix, [3]float64{c.x, c.y, c.z})
	if min3(tmp) < -gamutEpsilon || max3(tmp) > 1+gamutEpsilon {
		c = gamutClipC(c)
		tmp = matVec(xyzToRGBMatrix, [3]float64{c.x, c.y, c.z})
		if min3(tmp) < -gamutEpsilon || max3(tmp) > 1+gamutEpsilon {
			return [3]float64{}, false
		}
	}
	for i := range tmp {
		tmp[i] = math.Max(0, math.Min(1, tmp[i]))
	}
	return tmp, true
}

// gamutClipC is Xlib's XcmsTekHVCClipC: reduce the chroma at the colour's hue
// and value until it lies on the gamut boundary.
func gamutClipC(c xyz) xyz {
	h := xyzToHVC(c)
	h = queryMaxC(h.h, h.v)
	return hvcToXYZ(h)
}

// xyzToUVY converts CIEXYZ to CIEuvY.
func xyzToUVY(c xyz) (u, v, y float64) {
	div := c.x + 15*c.y + 3*c.z
	if div == 0 {
		div = xlibEpsilon
	}
	return 4 * c.x / div, 9 * c.y / div, c.y
}

// uvYToXYZ converts CIEuvY to CIEXYZ.
func uvYToXYZ(c uvY) xyz {
	div := 6*c.u - 16*c.v + 12
	if div == 0 {
		wu, wv, _ := xyzToUVY(xyz{screenWhite[0], screenWhite[1], screenWhite[2]})
		div = 6*wu - 16*wv + 12
		if div == 0 {
			div = xlibEpsilon
		}
		x := 9 * wu / div
		y := 4 * wv / div
		z := 1 - x - y
		return xyz{x * c.y / y, c.y, z * c.y / y}
	}
	x := 9 * c.u / div
	y := 4 * c.v / div
	z := 1 - x - y
	if y == 0 {
		return xyz{x, c.y, z}
	}
	return xyz{x * c.y / y, c.y, z * c.y / y}
}

// xyYToXYZ converts CIExyY to CIEXYZ.
func xyYToXYZ(x, y, bigY float64) xyz {
	div := -2*x + 12*y + 3
	if div == 0 {
		return xyz{}
	}
	u := 4 * x / div
	v := 9 * y / div
	div = 6*u - 16*v + 12
	var sx, sy float64
	if div == 0 {
		wu, wv, _ := xyzToUVY(xyz{screenWhite[0], screenWhite[1], screenWhite[2]})
		div = 6*wu - 16*wv + 12
		if div == 0 {
			div = xlibEpsilon
		}
		sx = 9 * wu / div
		sy = 4 * wu / div
	} else {
		sx = 9 * u / div
		sy = 4 * v / div
	}
	z := 1 - sx - sy
	if sy == 0 {
		sy = xlibEpsilon
	}
	return xyz{sx * bigY / sy, bigY, z * bigY / sy}
}

// labToXYZ converts CIELab to CIEXYZ. Xlib assumes Yn = 1.0.
func labToXYZ(l, a, b float64) xyz {
	tmpL := (l + 16) / 116
	y := tmpL * tmpL * tmpL
	if y < 0.008856 {
		tmpL = l / 9.03292
		return xyz{
			screenWhite[0] * ((a / 3893.5) + tmpL),
			tmpL,
			screenWhite[2] * (tmpL - (b / 1557.4)),
		}
	}
	tf := tmpL + a/5
	x := screenWhite[0] * tf * tf * tf
	tf = tmpL - b/2
	z := screenWhite[2] * tf * tf * tf
	return xyz{x, y, z}
}

// luvToXYZ converts CIELuv to CIEXYZ through CIEuvY.
func luvToXYZ(l, u, v float64) xyz {
	var y float64
	if l < 7.99953624 {
		y = l / 903.29
	} else {
		t := (l + 16) / 116
		y = t * t * t
	}
	wu, wv, _ := xyzToUVY(xyz{screenWhite[0], screenWhite[1], screenWhite[2]})
	var up, vp float64
	if l == 0 {
		up, vp = wu, wv
	} else {
		t := 13 * (l / 100)
		up = u/t + wu
		vp = v/t + wv
	}
	return uvYToXYZ(uvY{up, vp, y})
}

func xyzFromVec(v [3]float64) xyz { return xyz{v[0], v[1], v[2]} }

func vecFromXYZ(c xyz) [3]float64 { return [3]float64{c.x, c.y, c.z} }

func matVec(m [3][3]float64, v [3]float64) [3]float64 {
	var out [3]float64
	for i := 0; i < 3; i++ {
		out[i] = m[i][0]*v[0] + m[i][1]*v[1] + m[i][2]*v[2]
	}
	return out
}

func min3(v [3]float64) float64 {
	return math.Min(v[0], math.Min(v[1], v[2]))
}

func max3(v [3]float64) float64 {
	return math.Max(v[0], math.Max(v[1], v[2]))
}

func min64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

func degrees(r float64) float64 {
	return r * 180 / math.Pi
}
