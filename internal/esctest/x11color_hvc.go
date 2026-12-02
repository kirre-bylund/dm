package esctest

// The TekHVC colour space: its two conversions through CIEuvY, and Xlib's gamut
// queries that keep a hue inside the RGB cube.

import (
	"math"
)

// queryMaxC is Xlib's XcmsTekHVCQueryMaxC.
func queryMaxC(hue, value float64) hvc {
	maxVC, rgbSaved := queryMaxVCRGB(hue)
	if value <= maxVC.v {
		return checkModifyHVC(hvc{hue, value, value * maxVC.c / maxVC.v})
	}

	nValue := value
	savedValue := value
	lastChroma := -1.0
	lastValue := -1.0
	maxDist := 100.0 - maxVC.v
	rFactor := 1.0
	tmp := hvc{hue, value, 100.0}
	prevValue := 0.0

	for n := 0; n < 100; n++ {
		prevValue = lastValue
		lastValue = tmp.v
		lastChroma = tmp.c
		nT := (nValue - maxVC.v) / maxDist * rFactor
		rgb := [3]float64{
			rgbSaved[0]*(1-nT) + nT,
			rgbSaved[1]*(1-nT) + nT,
			rgbSaved[2]*(1-nT) + nT,
		}
		tmp = xyzToHVC(xyzFromVec(matVec(rgbToXYZMatrix, rgb)))
		if tmp.v <= savedValue+hvcEpsilon && tmp.v >= savedValue-hvcEpsilon {
			tmp.h = hue
			return checkModifyHVC(tmp)
		}
		nValue += savedValue - tmp.v
		if nValue < maxVC.v {
			nValue = maxVC.v
			rFactor *= 0.5
		} else if nValue > 100.0 {
			tmp.h = hue
			if math.Abs(lastValue-savedValue) < math.Abs(tmp.v-savedValue) {
				tmp.v = lastValue
				tmp.c = lastChroma
			}
			return checkModifyHVC(tmp)
		} else if tmp.v <= prevValue+hvcEpsilon && tmp.v >= prevValue-hvcEpsilon {
			rFactor *= 0.5
		}
	}
	tmp.h = hue
	if math.Abs(lastValue-savedValue) < math.Abs(tmp.v-savedValue) {
		tmp.v = lastValue
		tmp.c = lastChroma
	}
	return checkModifyHVC(tmp)
}

// queryMaxVCRGB is Xlib's _XcmsTekHVCQueryMaxVCRGB.
func queryMaxVCRGB(hue float64) (hvc, [3]float64) {
	tmp := hvc{hue, 40.0, 120.0}
	rgb := matVec(xyzToRGBMatrix, vecFromXYZ(hvcToXYZ(tmp)))
	nSmall := min3(rgb)
	for i := range rgb {
		rgb[i] -= nSmall
	}
	nLarge := max3(rgb)
	for i := range rgb {
		rgb[i] /= nLarge
	}
	h := xyzToHVC(xyzFromVec(matVec(rgbToXYZMatrix, rgb)))
	h.h = hue
	return h, rgb
}

// checkModifyHVC is Xlib's _XcmsTekHVC_CheckModify.
func checkModifyHVC(h hvc) hvc {
	if h.v < 0 {
		h.v = xlibEpsilon
	} else if h.v > 100 {
		h.v = 100 - xlibEpsilon
	}
	if h.c < 0 {
		h.c = -xlibEpsilon
	}
	if h.h < 0 {
		n := -h.h / 360.0
		h.h += (n + 1) * 360.0
		if h.h >= 360.0 {
			h.h -= 360.0
		}
	} else if h.h >= 360.0 {
		n := h.h / 360.0
		h.h -= n * 360.0
	}
	return h
}

// xyzToHVC converts CIEXYZ to TekHVC through CIEuvY.
func xyzToHVC(c xyz) hvc {
	u, v, y := xyzToUVY(c)
	wu, wv, _ := xyzToUVY(xyz{screenWhite[0], screenWhite[1], screenWhite[2]})
	thetaOffset := degrees(math.Atan((0.4931 - wv) / (0.7127 - wu)))

	uu := u - wu
	vv := v - wv
	var theta float64
	if uu != 0 {
		theta = degrees(math.Atan(vv / uu))
	}
	lo, hi := 0.0, 360.0
	switch {
	case uu > 0 && vv > 0:
		lo, hi = 0, 90
	case uu < 0 && vv > 0:
		lo, hi = 90, 180
	case uu < 0 && vv < 0:
		lo, hi = 180, 270
	case uu > 0 && vv < 0:
		lo, hi = 270, 360
	}
	for theta < lo {
		theta += 90
	}
	for theta >= hi {
		theta -= 90
	}

	l2 := y * 903.29
	if y >= 0.008856 {
		l2 = math.Cbrt(y)*116.0 - 16.0
	}
	chroma := l2 * chromaScaleFactor * math.Sqrt(uu*uu+vv*vv)
	if chroma < 0 {
		theta = 0
	}
	h := theta - thetaOffset
	for h < -hvcEpsilon {
		h += 360
	}
	for h >= 360+hvcEpsilon {
		h -= 360
	}
	return hvc{h, l2, chroma}
}

// hvcToXYZ converts TekHVC to CIEXYZ through CIEuvY.
func hvcToXYZ(h hvc) xyz {
	wu, wv, _ := xyzToUVY(xyz{screenWhite[0], screenWhite[1], screenWhite[2]})
	thetaOffset := degrees(math.Atan((0.4931 - wv) / (0.7127 - wu)))

	var up, vp, y float64
	if h.v == 0 || h.v == 100 {
		if h.v == 100 {
			y = 1
		}
		up, vp = wu, wv
	} else {
		tempHue := h.h + thetaOffset
		for tempHue < 0 {
			tempHue += 360
		}
		for tempHue >= 360 {
			tempHue -= 360
		}
		rad := tempHue * math.Pi / 180
		u := math.Cos(rad) * h.c / (h.v * chromaScaleFactor)
		v := math.Sin(rad) * h.c / (h.v * chromaScaleFactor)
		up = u + wu
		vp = v + wv
		if h.v < 7.99953624 {
			y = h.v / 903.29
		} else {
			t := (h.v + 16) / 116
			y = t * t * t
		}
	}
	return uvYToXYZ(uvY{up, vp, y})
}
