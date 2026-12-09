package font

import "math/bits"

// Skrifa's TrueType interpreter arithmetic: 26.6 coordinates, 16.16
// scales and 2.14 unit vectors, with FreeType's rounding throughout.

func ttFloor(x int32) int32 { return x &^ 63 }

func ttRound(x int32) int32 { return ttFloor(x + 32) }

func ttCeil(x int32) int32 { return ttFloor(x + 63) }

func ttRoundPad(x, n int32) int32 { return (x + n/2) &^ (n - 1) }

// ttDiv matches font-types' Fixed division, FreeType's FT_DivFix.
func ttDiv(a, b int32) int32 {
	neg := false
	if a < 0 {
		a, neg = -a, true
	}
	if b < 0 {
		b, neg = -b, !neg
	}
	q := uint32(0x7FFFFFFF)
	if b != 0 {
		q = uint32((uint64(a)<<16 + uint64(b)>>1) / uint64(b))
	}
	if neg {
		return -int32(q)
	}
	return int32(q)
}

// ttMulDiv matches font-types' Fixed::mul_div, FreeType's FT_MulDiv: a*b/c
// rounded.
func ttMulDiv(a, b, c int32) int32 {
	neg := false
	ua, ub, uc := uint64(a), uint64(b), uint64(c)
	if a < 0 {
		ua, neg = -ua, true
	}
	if b < 0 {
		ub, neg = -ub, !neg
	}
	if c < 0 {
		uc, neg = -uc, !neg
	}
	r := uint64(0x7FFFFFFF)
	if uc > 0 {
		r = (ua*ub + uc>>1) / uc
	}
	if neg {
		return -int32(r)
	}
	return int32(r)
}

// ttMulDivNoRound matches FreeType's FT_MulDiv_No_Round.
func ttMulDivNoRound(a, b, c int32) int32 {
	neg := false
	if a < 0 {
		a, neg = -a, true
	}
	if b < 0 {
		b, neg = -b, !neg
	}
	if c < 0 {
		c, neg = -c, !neg
	}
	d := int64(0x7FFFFFFF)
	if c > 0 {
		d = int64(a) * int64(b) / int64(c)
	}
	if neg {
		return -int32(d)
	}
	return int32(d)
}

func ttMul14(a, b int32) int32 {
	v := int64(a) * int64(b)
	v += 0x2000 + v>>63
	return int32(v >> 14)
}

func ttDot14(ax, ay, bx, by int32) int32 {
	v := int64(ax)*int64(bx) + int64(ay)*int64(by)
	v += 0x2000 + v>>63
	return int32(v >> 14)
}

// ttNormalize14 matches FreeType's FT_Vector_NormLen scaled to a 2.14 unit
// vector.
func ttNormalize14(x, y int32) ahPoint {
	sx, sy := int32(1), int32(1)
	ux, uy := uint32(x), uint32(y)
	if x < 0 {
		ux, sx = -ux, -1
	}
	if y < 0 {
		uy, sy = -uy, -1
	}
	if ux == 0 {
		r := ahPoint{x: x / 4}
		if uy > 0 {
			r.y = sy * 0x10000 / 4
		}
		return r
	}
	if uy == 0 {
		r := ahPoint{y: y / 4}
		if ux > 0 {
			r.x = sx * 0x10000 / 4
		}
		return r
	}
	var l uint32
	if ux > uy {
		l = ux + uy>>1
	} else {
		l = uy + ux>>1
	}
	shift := int32(bits.LeadingZeros32(l))
	if l >= 0xAAAAAAAA>>uint(shift) {
		shift -= 16
	} else {
		shift -= 15
	}
	if shift > 0 {
		ux <<= uint(shift)
		uy <<= uint(shift)
		if ux > uy {
			l = ux + uy>>1
		} else {
			l = uy + ux>>1
		}
	} else {
		ux >>= uint(-shift)
		uy >>= uint(-shift)
		l >>= uint(-shift)
	}
	b := 0x10000 - int32(l)
	xi, yi := int32(ux), int32(uy)
	var u, v uint32
	for {
		u = uint32(xi + (xi*b)>>16)
		v = uint32(yi + (yi*b)>>16)
		z := -int32(u*u+v*v) / 0x200
		z = z * ((0x10000 + b) >> 8) / 0x10000
		b += z
		if z <= 0 {
			break
		}
	}
	return ahPoint{int32(u) * sx / 4, int32(v) * sy / 4}
}

// Rounding modes.
const (
	ttRoundGrid = iota
	ttRoundHalfGrid
	ttRoundDoubleGrid
	ttRoundDownToGrid
	ttRoundUpToGrid
	ttRoundOff
	ttRoundSuper
	ttRoundSuper45
)

type ttRoundState struct {
	mode                     uint8
	threshold, phase, period int32
}

func (r *ttRoundState) round(d int32) int32 {
	switch r.mode {
	case ttRoundHalfGrid:
		if d >= 0 {
			return max(ttFloor(d)+32, 0)
		}
		return min(-(ttFloor(-d) + 32), 0)
	case ttRoundGrid:
		if d >= 0 {
			return max(ttRound(d), 0)
		}
		return min(-ttRound(-d), 0)
	case ttRoundDoubleGrid:
		if d >= 0 {
			return max(ttRoundPad(d, 32), 0)
		}
		return min(-ttRoundPad(-d, 32), 0)
	case ttRoundDownToGrid:
		if d >= 0 {
			return max(ttFloor(d), 0)
		}
		return min(-ttFloor(-d), 0)
	case ttRoundUpToGrid:
		if d >= 0 {
			return max(ttCeil(d), 0)
		}
		return min(-ttCeil(-d), 0)
	case ttRoundSuper:
		if d >= 0 {
			if v := (d+(r.threshold-r.phase))&-r.period + r.phase; v >= 0 {
				return v
			}
			return r.phase
		}
		if v := -(((r.threshold - r.phase) - d) & -r.period) - r.phase; v <= 0 {
			return v
		}
		return -r.phase
	case ttRoundSuper45:
		if d >= 0 {
			if v := (d+(r.threshold-r.phase))/r.period*r.period + r.phase; v >= 0 {
				return v
			}
			return r.phase
		}
		if v := -(((r.threshold - r.phase) - d) / r.period * r.period) - r.phase; v <= 0 {
			return v
		}
		return -r.phase
	}
	return d
}

// Coordinate axes a vector can lie along.
const (
	ttBoth = iota
	ttAxisX
	ttAxisY
)

// Touched markers in point flags, beside the on-curve bit.
const (
	ttTouchedX = 0x10
	ttTouchedY = 0x20
	ttTouched  = ttTouchedX | ttTouchedY
)

func ttTouchMarker(axis uint8) uint8 {
	switch axis {
	case ttAxisX:
		return ttTouchedX
	case ttAxisY:
		return ttTouchedY
	}
	return ttTouched
}

// ttRetained is the graphics state that persists from the control value
// program into each glyph program.
type ttRetained struct {
	autoFlip              bool
	cvtCutin              int32
	deltaBase, deltaShift uint16
	instructControl       uint8
	minDistance           int32
	scanControl           bool
	scanType              int32
	singleWidthCutin      int32
	singleWidth           int32
	scale, ppem           int32
	isRotated             bool
	isStretched           bool
}

func ttDefaultRetained(scale, ppem int32) ttRetained {
	return ttRetained{autoFlip: true, cvtCutin: 68, deltaBase: 9, deltaShift: 3, minDistance: 64, scale: scale, ppem: ppem}
}

// ttGraphics is the interpreter's graphics state.
type ttGraphics struct {
	ttRetained
	pv, dpv, fv          ahPoint
	pAxis, dpAxis, fAxis uint8
	fdotp                int32
	rs                   ttRoundState
	rp0, rp1, rp2        uint
	loop                 uint32
	zp0, zp1, zp2        uint8
	zones                [2]ttZone
	isComposite          bool
	backCompat           bool
	didIUPX, didIUPY     bool
}

// reset restores the defaults of the state that does not persist between
// programs.
func (g *ttGraphics) reset() {
	*g = ttGraphics{ttRetained: g.ttRetained, zones: g.zones, isComposite: g.isComposite}
	g.pv, g.dpv, g.fv = ahPoint{0x4000, 0}, ahPoint{0x4000, 0}, ahPoint{0x4000, 0}
	g.fdotp = 0x4000
	g.rs.period = 64
	g.loop = 1
	g.zp0, g.zp1, g.zp2 = 1, 1, 1
	g.backCompat = true
	g.updateProjection()
}

func (g *ttGraphics) unscaledToPixels() int32 {
	if g.isComposite {
		return 1 << 16
	}
	return g.scale
}

func (g *ttGraphics) updateProjection() {
	const one = 0x4000
	switch {
	case g.fv.x == one:
		g.fdotp = g.pv.x
	case g.fv.y == one:
		g.fdotp = g.pv.y
	default:
		g.fdotp = (g.pv.x*g.fv.x + g.pv.y*g.fv.y) >> 14
	}
	g.pAxis = ttBoth
	if g.pv.x == one {
		g.pAxis = ttAxisX
	} else if g.pv.y == one {
		g.pAxis = ttAxisY
	}
	g.dpAxis = ttBoth
	if g.dpv.x == one {
		g.dpAxis = ttAxisX
	} else if g.dpv.y == one {
		g.dpAxis = ttAxisY
	}
	g.fAxis = ttBoth
	if g.fdotp == one {
		if g.fv.x == one {
			g.fAxis = ttAxisX
		} else if g.fv.y == one {
			g.fAxis = ttAxisY
		}
	}
	if ahAbs(g.fdotp) < 0x400 {
		g.fdotp = one
	}
}

func ttProject(axis uint8, v ahPoint, a, b ahPoint) int32 {
	switch axis {
	case ttAxisX:
		return a.x - b.x
	case ttAxisY:
		return a.y - b.y
	}
	return ttDot14(a.x-b.x, a.y-b.y, v.x, v.y)
}

func (g *ttGraphics) project(a, b ahPoint) int32 { return ttProject(g.pAxis, g.pv, a, b) }

func (g *ttGraphics) dualProject(a, b ahPoint) int32 { return ttProject(g.dpAxis, g.dpv, a, b) }
