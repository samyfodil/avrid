package font

import "math"

// Synthetic styles, with which Chrome draws a font's glyphs in a weight or
// slant it lacks: FreeType's emboldening and Skia's skew.
// SynthUnhinted draws a glyph from its plain outline, as Chrome draws the
// glyphs of a font it falls back to. SynthWeb marks a web font's glyphs,
// which Skia draws through Fontations rather than FreeType: unhinted, from
// Skrifa's outline; a synthetic bold is the outline stroked and filled
// with a stroke fakeBoldScale of the size wide, and an italic slanted.
const (
	SynthBold     = 1
	SynthItalic   = 2
	SynthUnhinted = 4
	SynthWeb      = 8
)

// Synthetic is the key of glyph k drawn in the synthetic styles syn.
func Synthetic(k uint64, syn int) uint64 {
	return k | uint64(syn&3)<<56 | uint64(syn>>2&1)<<59 | uint64(syn>>3&1)<<60
}

// synthOf is the synthetic styles packed in key k.
func synthOf(k uint64) int { return int(k>>56&3) | int(k>>59&1)<<2 | int(k>>60&1)<<3 }

// boldStrength is the strength, in font units, the outline of a glyph of
// f drawn at size px is emboldened with in the synthetic styles syn.
func boldStrength(f *Font, size float32, syn int) float32 {
	if syn&SynthWeb == 0 {
		return f.UnitsPerEm / emboldenDivisor
	}
	return mul(f.UnitsPerEm, fakeBoldScale(size))
}

// fakeBoldScale matches Skia's fake bold stroke width over the text size: 1/24
// up to 9px, 1/32 from 36px, linear between.
func fakeBoldScale(size float32) float32 {
	const lo, hi = float32(1) / 24, float32(1) / 32
	switch {
	case size <= 9:
		return lo
	case size >= 36:
		return hi
	}
	return lo + mul((size-9)/27, hi-lo)
}

// synthSkew matches Skia's slant for a synthetic italic: x moves right by a
// quarter of the height.
const synthSkew = 0.25

// emboldenDivisor gives Skia's emboldening strength, the em over it.
const emboldenDivisor = 24

// embolden widens the contours of pts, which end at ends, as FreeType's
// FT_Outline_Embolden does with strength str: each point moves out along
// the bisector of its corner by str/2, limited where segments are short,
// and then, unless even, all move str/2 up and right.
func embolden(pts []Point, ends []uint16, str float32, even bool) {
	var area float32
	first := 0
	for _, e := range ends {
		last := int(e)
		if last >= len(pts) || last < first {
			return
		}
		prev := pts[last]
		for _, p := range pts[first : last+1] {
			area += mul(p.Y-prev.Y, p.X+prev.X)
			prev = p
		}
		first = last + 1
	}
	if area == 0 {
		return
	}
	tt := area < 0 // clockwise, TrueType's orientation
	s := str / 2
	shift := s
	if even {
		shift = 0
	}
	first = 0
	for _, e := range ends {
		last := int(e)
		next := func(i int) int {
			if i < last {
				return i + 1
			}
			return first
		}
		var in, out, anchor Point
		var lIn, lOut, lAnchor float32
		k := -1
		for i, j := last, first; j != i && i != k; j = next(j) {
			if j != k {
				out = Point{pts[j].X - pts[i].X, pts[j].Y - pts[i].Y}
				if lOut = unit(&out); lOut == 0 {
					continue
				}
			} else {
				out, lOut = anchor, lAnchor
			}
			if lIn != 0 {
				if k < 0 {
					k, anchor, lAnchor = i, in, lIn
				}
				var sh Point
				// Only turns of less than about 160 degrees shift.
				if d := mul(in.X, out.X) + mul(in.Y, out.Y); d > -0.9375 {
					d++
					sh = Point{in.Y + out.Y, in.X + out.X}
					q := mul(out.X, in.Y) - mul(out.Y, in.X)
					if tt {
						sh.X, q = -sh.X, -q
					} else {
						sh.Y = -sh.Y
					}
					if l := min(lIn, lOut); mul(s, q) <= mul(l, d) {
						sh = Point{sh.X * s / d, sh.Y * s / d}
					} else {
						sh = Point{sh.X * l / q, sh.Y * l / q}
					}
				}
				for ; i != j; i = next(i) {
					pts[i].X += shift + sh.X
					pts[i].Y += shift + sh.Y
				}
			} else {
				i = j
			}
			in, lIn = out, lOut
		}
		first = last + 1
	}
}

// unit scales v to length 1 and returns its length.
func unit(v *Point) float32 {
	l := float32(math.Hypot(float64(v.X), float64(v.Y)))
	if l > 0 {
		v.X, v.Y = v.X/l, v.Y/l
	}
	return l
}
