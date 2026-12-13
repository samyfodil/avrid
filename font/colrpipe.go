package font

import (
	"math"

	"github.com/samyfodil/avrid/kern"
)

// Skia's raster pipeline as it paints a COLR glyph's gradients, layers
// and their blend modes into its N32 bitmap: 8-bit lowp stages unless a
// stage has none (two-point conical gradients, the non-separable and
// dodge, burn and soft light modes), then float highp ones, whose mad
// is fused as on the CPUs Chrome picks its HSW stages for. Lowp float
// math is not fused: Chrome builds with -ffp-contract=off.

// COLR composite modes, as PaintComposite numbers them.
const (
	colrClear = iota
	colrSrc
	colrDst
	colrSrcOver
	colrDstOver
	colrSrcIn
	colrDstIn
	colrSrcOut
	colrDstOut
	colrSrcAtop
	colrDstAtop
	colrXor
	colrPlus
	colrScreen
	colrOverlay
	colrDarken
	colrLighten
	colrColorDodge
	colrColorBurn
	colrHardLight
	colrSoftLight
	colrDifference
	colrExclusion
	colrMultiply
	colrHue
	colrSaturation
	colrColor
	colrLuminosity
)

// colrHighpMode reports whether mode has no lowp stage.
func colrHighpMode(mode uint8) bool {
	switch mode {
	case colrColorDodge, colrColorBurn, colrSoftLight, colrHue, colrSaturation, colrColor, colrLuminosity:
		return true
	}
	return false
}

// colrPrescale is SkBlendMode_ShouldPreScaleCoverage without RGB
// coverage: whether coverage scales the source before the blend rather
// than lerping after it.
func colrPrescale(mode uint8) bool {
	switch mode {
	case colrDst, colrDstOver, colrPlus, colrDstOut, colrSrcAtop, colrSrcOver, colrXor:
		return true
	}
	return false
}

// Pipeline sources.
const (
	srcUniform = iota
	srcGrad
	srcImage
)

// colrPipe is SkRasterPipelineBlitter drawing into px, stride pixels a
// row: a uniform color, a gradient or an image (a layer, its pixel (0,
// 0) at (ix, iy), iw pixels a row) blended by mode. It is a
// scan.Blitter.
type colrPipe struct {
	px     []byte
	stride int32
	mode   uint8
	highp  bool
	kind   uint8
	u      [4]uint16
	g      *colrGrad
	img    []byte
	iw     int32
	ix, iy int32
}

func d255(v uint16) uint16 { return (v + 255) / 256 }

func d255a(v uint16) uint16 {
	v += 128
	return (v + v/256) / 256
}

func (p *colrPipe) lowSrc(x, y int32) [4]uint16 {
	switch p.kind {
	case srcUniform:
		return p.u
	case srcImage:
		i := 4 * ((y-p.iy)*p.iw + x - p.ix)
		return [4]uint16{uint16(p.img[i]), uint16(p.img[i+1]), uint16(p.img[i+2]), uint16(p.img[i+3])}
	}
	return p.g.low(x, y)
}

func (p *colrPipe) highSrc(x, y int32) [4]float32 {
	switch p.kind {
	case srcUniform:
		var c [4]float32
		for k := range c {
			c[k] = float32(p.u[k]) * (1.0 / 255)
		}
		return c
	case srcImage:
		i := 4 * ((y-p.iy)*p.iw + x - p.ix)
		var c [4]float32
		for k := range c {
			c[k] = float32(p.img[i+int32(k)]) * (1.0 / 255)
		}
		return c
	}
	return p.g.high(x, y)
}

func (p *colrPipe) at(x, y int32) []byte {
	i := 4 * (y*p.stride + x)
	return p.px[i : i+4 : i+4]
}

// rect paints pixel (x, y) whole, as blitRect's pipeline does.
func (p *colrPipe) rect(x, y int32) {
	d := p.at(x, y)
	if p.highp {
		s := p.highSrc(x, y)
		for k := range s {
			s[k] = hClamp01(s[k])
		}
		switch p.mode {
		case colrSrcOver:
			ia := 1 - s[3]
			for k := range s {
				v := kern.FMA32(float32(d[k]), ia, mul(s[k], 255))
				d[k] = roundUnorm(hMin(hMax(0, v), 255))
			}
		case colrSrc:
			storeHigh(d, &s)
		default:
			dd := loadHigh(d)
			hBlend(p.mode, &s, &dd)
			storeHigh(d, &s)
		}
		return
	}
	s := p.lowSrc(x, y)
	for k := range s {
		s[k] = min(s[k], 255)
	}
	switch p.mode {
	case colrSrcOver:
		ia := 255 - s[3]
		for k := range s {
			d[k] = uint8(s[k] + d255(uint16(d[k])*ia))
		}
	case colrSrc:
		storeLow(d, &s)
	default:
		dd := loadLow(d)
		lBlend(p.mode, &s, &dd)
		storeLow(d, &s)
	}
}

// cover paints pixel (x, y) with coverage c, as blitAntiH's and
// blitMask's pipelines do.
func (p *colrPipe) cover(x, y int32, c uint8) {
	d := p.at(x, y)
	pre := colrPrescale(p.mode)
	if p.highp {
		s := p.highSrc(x, y)
		for k := range s {
			s[k] = hClamp01(s[k])
		}
		cf := float32(c) * (1.0 / 255)
		dd := loadHigh(d)
		if pre {
			for k := range s {
				s[k] *= cf
			}
			hBlend(p.mode, &s, &dd)
		} else {
			hBlend(p.mode, &s, &dd)
			for k := range s {
				s[k] = kern.FMA32(s[k]-dd[k], cf, dd[k])
			}
		}
		storeHigh(d, &s)
		return
	}
	s := p.lowSrc(x, y)
	for k := range s {
		s[k] = min(s[k], 255)
	}
	dd := loadLow(d)
	cv := uint16(c)
	if pre {
		for k := range s {
			s[k] = d255(s[k] * cv)
		}
		lBlend(p.mode, &s, &dd)
	} else {
		lBlend(p.mode, &s, &dd)
		for k := range s {
			s[k] = d255(dd[k]*(255-cv) + s[k]*cv)
		}
	}
	storeLow(d, &s)
}

func (p *colrPipe) BlitH(x, y, n int32) {
	for k := range n {
		p.rect(x+k, y)
	}
}

func (p *colrPipe) BlitRect(x, y, w, h int32) {
	for j := range h {
		p.BlitH(x, y+j, w)
	}
}

func (p *colrPipe) BlitAntiH(x, y, n int32, a uint8) {
	switch a {
	case 0:
	case 255:
		p.BlitH(x, y, n)
	default:
		for k := range n {
			p.cover(x+k, y, a)
		}
	}
}

// BlitV, BlitAntiH2 and BlitMask go through blitMask's pipeline even at
// full coverage.
func (p *colrPipe) BlitV(x, y, h int32, a uint8) {
	if a == 0 {
		return
	}
	for j := range h {
		p.cover(x, y+j, a)
	}
}

func (p *colrPipe) BlitAntiH2(x, y int32, a0, a1 uint8) {
	if a0 != 0 {
		p.cover(x, y, a0)
	}
	if a1 != 0 {
		p.cover(x+1, y, a1)
	}
}

func (p *colrPipe) BlitMask(x, y int32, m []uint8) {
	for k, a := range m {
		if a != 0 {
			p.cover(x+int32(k), y, a)
		}
	}
}

func loadLow(d []byte) [4]uint16 {
	return [4]uint16{uint16(d[0]), uint16(d[1]), uint16(d[2]), uint16(d[3])}
}

func storeLow(d []byte, s *[4]uint16) {
	for k := range s {
		d[k] = uint8(s[k])
	}
}

func loadHigh(d []byte) [4]float32 {
	var c [4]float32
	for k := range c {
		c[k] = float32(d[k]) * (1.0 / 255)
	}
	return c
}

// storeHigh is store_8888: each channel to_unorm'd by 255.
func storeHigh(d []byte, s *[4]float32) {
	for k := range s {
		d[k] = roundUnorm(hMin(hMax(0, mul(s[k], 255)), 255))
	}
}

// roundUnorm rounds v, in [0, 255], to the nearest integer, ties to even,
// as cvtps2dq does.
func roundUnorm(v float32) uint8 {
	if !(v > 0) {
		return 0
	}
	return uint8(math.RoundToEven(float64(v)))
}

// Highp min and max are minps and maxps; lowp's, on floats, compare the
// other way round, which only NaN tells apart.
func hMax(a, b float32) float32 {
	if a > b {
		return a
	}
	return b
}

func hMin(a, b float32) float32 {
	if a < b {
		return a
	}
	return b
}

func lMax(a, b float32) float32 {
	if a < b {
		return b
	}
	return a
}

func lMin(a, b float32) float32 {
	if a < b {
		return a
	}
	return b
}

func hClamp01(v float32) float32 { return hMin(hMax(0, v), 1) }
func lClamp01(v float32) float32 { return lMin(lMax(0, v), 1) }

// lmad is lowp's mad, a + f*m, not fused.
func lmad(f, m, a float32) float32 { return a + mul(f, m) }

func sqrt32(v float32) float32 { return float32(math.Sqrt(float64(v))) }

func floor32(v float32) float32 { return float32(math.Floor(float64(v))) }

// lBlend is mode's lowp stage on source s over destination d, into s.
func lBlend(mode uint8, s, d *[4]uint16) {
	sa, da := s[3], d[3]
	each := func(f func(s, d uint16) uint16) {
		for k := range s {
			s[k] = f(s[k], d[k])
		}
	}
	// rgb blends with srcover's alpha.
	rgb := func(f func(s, d uint16) uint16) {
		for k := range 3 {
			s[k] = f(s[k], d[k])
		}
		s[3] = sa + d255(da*(255-sa))
	}
	switch mode {
	case colrClear:
		*s = [4]uint16{}
	case colrSrc:
	case colrDst:
		*s = *d
	case colrSrcOver:
		each(func(s, d uint16) uint16 { return s + d255a(d*(255-sa)) })
	case colrDstOver:
		each(func(s, d uint16) uint16 { return d + d255a(s*(255-da)) })
	case colrSrcIn:
		each(func(s, d uint16) uint16 { return d255a(s * da) })
	case colrDstIn:
		each(func(s, d uint16) uint16 { return d255a(d * sa) })
	case colrSrcOut:
		each(func(s, d uint16) uint16 { return d255a(s * (255 - da)) })
	case colrDstOut:
		each(func(s, d uint16) uint16 { return d255a(d * (255 - sa)) })
	case colrSrcAtop:
		each(func(s, d uint16) uint16 { return d255(s*da + d*(255-sa)) })
	case colrDstAtop:
		each(func(s, d uint16) uint16 { return d255(d*sa + s*(255-da)) })
	case colrXor:
		each(func(s, d uint16) uint16 { return d255(s*(255-da) + d*(255-sa)) })
	case colrPlus:
		each(func(s, d uint16) uint16 { return min(s+d, 255) })
	case colrScreen:
		each(func(s, d uint16) uint16 { return s + d - d255a(s*d) })
	case colrMultiply:
		each(func(s, d uint16) uint16 { return d255(s*(255-da) + d*(255-sa) + s*d) })
	case colrDarken:
		rgb(func(s, d uint16) uint16 { return s + d - d255(max(s*da, d*sa)) })
	case colrLighten:
		rgb(func(s, d uint16) uint16 { return s + d - d255(min(s*da, d*sa)) })
	case colrDifference:
		rgb(func(s, d uint16) uint16 { return s + d - 2*d255(min(s*da, d*sa)) })
	case colrExclusion:
		rgb(func(s, d uint16) uint16 { return s + d - 2*d255(s*d) })
	case colrHardLight:
		rgb(func(s, d uint16) uint16 {
			v := sa*da - 2*(sa-s)*(da-d)
			if 2*s <= sa {
				v = 2 * s * d
			}
			return d255(s*(255-da) + d*(255-sa) + v)
		})
	case colrOverlay:
		rgb(func(s, d uint16) uint16 {
			v := sa*da - 2*(sa-s)*(da-d)
			if 2*d <= da {
				v = 2 * s * d
			}
			return d255(s*(255-da) + d*(255-sa) + v)
		})
	}
}

// hBlend is mode's highp stage on source s over destination d, into s.
func hBlend(mode uint8, s, d *[4]float32) {
	sa, da := s[3], d[3]
	isa, ida := 1-sa, 1-da
	each := func(f func(s, d float32) float32) {
		for k := range s {
			s[k] = f(s[k], d[k])
		}
	}
	rgb := func(f func(s, d float32) float32) {
		for k := range 3 {
			s[k] = f(s[k], d[k])
		}
		s[3] = kern.FMA32(da, isa, sa)
	}
	two := func(v float32) float32 { return v + v }
	switch mode {
	case colrClear:
		*s = [4]float32{}
	case colrSrc:
	case colrDst:
		*s = *d
	case colrSrcOver:
		each(func(s, d float32) float32 { return kern.FMA32(d, isa, s) })
	case colrDstOver:
		each(func(s, d float32) float32 { return kern.FMA32(s, ida, d) })
	case colrSrcIn:
		each(func(s, d float32) float32 { return s * da })
	case colrDstIn:
		each(func(s, d float32) float32 { return d * sa })
	case colrSrcOut:
		each(func(s, d float32) float32 { return s * ida })
	case colrDstOut:
		each(func(s, d float32) float32 { return d * isa })
	case colrSrcAtop:
		each(func(s, d float32) float32 { return kern.FMA32(s, da, mul(d, isa)) })
	case colrDstAtop:
		each(func(s, d float32) float32 { return kern.FMA32(d, sa, mul(s, ida)) })
	case colrXor:
		each(func(s, d float32) float32 { return kern.FMA32(s, ida, mul(d, isa)) })
	case colrPlus:
		each(func(s, d float32) float32 { return hMin(s+d, 1) })
	case colrScreen:
		each(func(s, d float32) float32 { return kern.FMA32(-s, d, s+d) })
	case colrMultiply:
		each(func(s, d float32) float32 { return kern.FMA32(s, d, kern.FMA32(s, ida, mul(d, isa))) })
	case colrDarken:
		rgb(func(s, d float32) float32 { return s + d - hMax(mul(s, da), mul(d, sa)) })
	case colrLighten:
		rgb(func(s, d float32) float32 { return s + d - hMin(mul(s, da), mul(d, sa)) })
	case colrDifference:
		rgb(func(s, d float32) float32 { return s + d - two(hMin(mul(s, da), mul(d, sa))) })
	case colrExclusion:
		rgb(func(s, d float32) float32 { return s + d - two(mul(s, d)) })
	case colrColorBurn:
		rgb(func(s, d float32) float32 {
			switch {
			case d == da:
				return d + mul(s, ida)
			case s == 0:
				return mul(d, isa)
			}
			q := mul(mul(da-d, sa), kern.RcpFast(s))
			return mul(sa, da-hMin(da, q)) + mul(s, ida) + mul(d, isa)
		})
	case colrColorDodge:
		rgb(func(s, d float32) float32 {
			switch {
			case d == 0:
				return mul(s, ida)
			case s == sa:
				return s + mul(d, isa)
			}
			q := mul(mul(d, sa), kern.RcpFast(sa-s))
			return mul(sa, hMin(da, q)) + mul(s, ida) + mul(d, isa)
		})
	case colrHardLight:
		rgb(func(s, d float32) float32 {
			v := mul(sa, da) - two(mul(da-d, sa-s))
			if two(s) <= sa {
				v = two(mul(s, d))
			}
			return mul(s, ida) + mul(d, isa) + v
		})
	case colrOverlay:
		rgb(func(s, d float32) float32 {
			v := mul(sa, da) - two(mul(da-d, sa-s))
			if two(d) <= da {
				v = two(mul(s, d))
			}
			return mul(s, ida) + mul(d, isa) + v
		})
	case colrSoftLight:
		rgb(func(s, d float32) float32 {
			var m float32
			if da > 0 {
				m = d / da
			}
			s2, m4 := two(s), two(two(m))
			darkSrc := mul(d, sa+mul(s2-sa, 1-m))
			darkDst := mul(mul(m4, m4)+m4, m-1) + mul(7, m)
			liteDst := sqrt32(m) - m
			x := liteDst
			if two(two(d)) <= da {
				x = darkDst
			}
			liteSrc := mul(d, sa) + mul(mul(da, s2-sa), x)
			v := liteSrc
			if s2 <= sa {
				v = darkSrc
			}
			return mul(s, ida) + mul(d, isa) + v
		})
	case colrHue, colrSaturation, colrColor, colrLuminosity:
		hNonSeparable(mode, s, d)
	}
}

func colrLum(r, g, b float32) float32 {
	return kern.FMA32(r, 0.30, kern.FMA32(g, 0.59, mul(b, 0.11)))
}

func colrSat(r, g, b float32) float32 {
	return hMax(r, hMax(g, b)) - hMin(r, hMin(g, b))
}

func colrSetSat(c *[3]float32, s float32) {
	mn := hMin(c[0], hMin(c[1], c[2]))
	mx := hMax(c[0], hMax(c[1], c[2]))
	sat := mx - mn
	if sat == 0 {
		s = 0
	} else {
		s = mul(s, kern.RcpFast(sat))
	}
	for k := range c {
		c[k] = mul(c[k]-mn, s)
	}
}

func colrSetLum(c *[3]float32, l float32) {
	diff := l - colrLum(c[0], c[1], c[2])
	for k := range c {
		c[k] += diff
	}
}

func colrClipColor(c *[3]float32, a float32) {
	mn := hMin(c[0], hMin(c[1], c[2]))
	mx := hMax(c[0], hMax(c[1], c[2]))
	l := colrLum(c[0], c[1], c[2])
	mnScale := mul(l, kern.RcpFast(l-mn))
	mxScale := mul(a-l, kern.RcpFast(mx-l))
	low := mn < 0 && l != mn
	high := mx > a && l != mx
	for k := range c {
		v := c[k]
		if low {
			v = kern.FMA32(mnScale, v-l, l)
		}
		if high {
			v = kern.FMA32(mxScale, v-l, l)
		}
		c[k] = hMax(v, 0)
	}
}

// hNonSeparable is the hue, saturation, color and luminosity stages.
func hNonSeparable(mode uint8, s, d *[4]float32) {
	a, da := s[3], d[3]
	var c [3]float32
	switch mode {
	case colrHue:
		c = [3]float32{mul(s[0], a), mul(s[1], a), mul(s[2], a)}
		colrSetSat(&c, mul(colrSat(d[0], d[1], d[2]), a))
		colrSetLum(&c, mul(colrLum(d[0], d[1], d[2]), a))
	case colrSaturation:
		c = [3]float32{mul(d[0], a), mul(d[1], a), mul(d[2], a)}
		colrSetSat(&c, mul(colrSat(s[0], s[1], s[2]), da))
		colrSetLum(&c, mul(colrLum(d[0], d[1], d[2]), a))
	case colrColor:
		c = [3]float32{mul(s[0], da), mul(s[1], da), mul(s[2], da)}
		colrSetLum(&c, mul(colrLum(d[0], d[1], d[2]), a))
	default:
		c = [3]float32{mul(d[0], a), mul(d[1], a), mul(d[2], a)}
		colrSetLum(&c, mul(colrLum(s[0], s[1], s[2]), da))
	}
	colrClipColor(&c, mul(a, da))
	for k := range 3 {
		s[k] = kern.FMA32(s[k], 1-da, kern.FMA32(d[k], 1-a, c[k]))
	}
	s[3] = a + kern.FMA32(-a, da, da)
}

// Gradient shapes: what the stages after the matrix make of (x, y).
const (
	gradLinear      = iota
	gradRadial      // xy_to_radius
	gradConicRadial // xy_to_radius, then t*k + b
	gradSweep       // xy_to_unit_angle, then t*k + b
	gradStrip       // xy_to_2pt_conical_strip
	gradFocal       // one of the focal xy_to_2pt_conical stages
)

// Focal stages.
const (
	focalOnCircle = iota
	focalWellBehaved
	focalGreater
	focalSmaller
)

// Gradient fill stages.
const (
	stageTwo  = iota // evenly_spaced_2_stop_gradient
	stageEven        // evenly_spaced_gradient
	stageAny         // gradient
)

// Tile modes, as COLR's extend numbers them.
const (
	tileClamp = iota
	tileRepeat
	tileMirror
)

// colrGrad is a gradient shader's stages: the matrix from the device to
// the gradient's space, its shape, the tiling, the fill stage's factors
// and biases (f, b) and thresholds (ts), and the premul after.
type colrGrad struct {
	m     kern.SkMatrix
	shape uint8
	k, b  float32
	// focal: the stage, its context (p0 = 1/r1, p1 = focal x) and the
	// stages after it.
	focal                     uint8
	p0, p1                    float32
	mask, negate, comp, unswp bool
	tile                      uint8
	clampX                    bool
	stage                     uint8
	n                         int
	ts                        []float32
	f, bb                     [][4]float32
	premul                    bool
}

// stops is the fill stage's stop for t.
func (g *colrGrad) stop(t float32) int {
	switch g.stage {
	case stageEven:
		i := int(int32(mul(t, float32(g.n-1))))
		return min(max(i, 0), g.n-1)
	case stageAny:
		i := 0
		for k := 1; k < g.n; k++ {
			if t >= g.ts[k] {
				i++
			}
		}
		return i
	}
	return 0
}

func (g *colrGrad) low(px, py int32) [4]uint16 {
	x, y := float32(px)+0.5, float32(py)+0.5
	m := &g.m
	x, y = lmad(x, m[0], lmad(y, m[1], m[2])), lmad(x, m[3], lmad(y, m[4], m[5]))
	t := x
	switch g.shape {
	case gradRadial:
		t = sqrt32(mul(x, x) + mul(y, y))
	case gradConicRadial:
		t = lmad(sqrt32(mul(x, x)+mul(y, y)), g.k, g.b)
	case gradSweep:
		t = lmad(kern.SweepTurn(x, y), g.k, g.b)
	}
	switch g.tile {
	case tileRepeat:
		t = lClamp01(t - floor32(t))
	case tileMirror:
		u := t - 1
		t = lClamp01(abs32(u - 2*floor32(mul(u, 0.5)) - 1))
	default:
		if g.clampX {
			t = lClamp01(t)
		}
	}
	i := g.stop(t)
	f, b := &g.f[i], &g.bb[i]
	var c [4]uint16
	for k := range 3 {
		c[k] = uint16(int32(mul(lClamp01(lmad(t, f[k], b[k])), 255) + 0.5))
	}
	c[3] = uint16(int32(mul(lmad(t, f[3], b[3]), 255) + 0.5))
	if g.premul {
		for k := range 3 {
			c[k] = d255a(c[k] * c[3])
		}
	}
	return c
}

func (g *colrGrad) high(px, py int32) [4]float32 {
	x, y := float32(px)+0.5, float32(py)+0.5
	x, y = g.m.Apply(x, y)
	t := x
	masked := false
	switch g.shape {
	case gradRadial:
		t = sqrt32(mul(x, x) + mul(y, y))
	case gradConicRadial:
		t = kern.FMA32(sqrt32(mul(x, x)+mul(y, y)), g.k, g.b)
	case gradSweep:
		t = kern.FMA32(kern.SweepTurn(x, y), g.k, g.b)
	case gradStrip:
		t = x + sqrt32(g.p0-mul(y, y))
		if t != t {
			t, masked = 0, true
		}
	case gradFocal:
		switch g.focal {
		case focalOnCircle:
			t = x + mul(y, y)/x
		case focalWellBehaved:
			t = sqrt32(mul(x, x)+mul(y, y)) - mul(x, g.p0)
		case focalGreater:
			t = sqrt32(mul(x, x)-mul(y, y)) - mul(x, g.p0)
		default:
			t = -sqrt32(mul(x, x)-mul(y, y)) - mul(x, g.p0)
		}
		if g.mask && (t <= 0 || t != t) {
			t, masked = 0, true
		}
		if g.negate {
			t = -t
		}
		if g.comp {
			t += g.p1
		}
		if g.unswp {
			t = 1 - t
		}
	}
	switch g.tile {
	case tileRepeat:
		t = hClamp01(t - floor32(t))
	case tileMirror:
		u := t - 1
		t = hClamp01(abs32(u - 2*floor32(mul(u, 0.5)) - 1))
	default:
		if g.clampX {
			t = hClamp01(t)
		}
	}
	i := g.stop(t)
	f, b := &g.f[i], &g.bb[i]
	var c [4]float32
	for k := range c {
		c[k] = kern.FMA32(t, f[k], b[k])
	}
	if g.premul {
		for k := range 3 {
			c[k] *= c[3]
		}
	}
	if masked {
		c = [4]float32{}
	}
	return c
}

// setStops fills in g's fill stage for unpremultiplied colors cols at
// positions pos, tiled by tile, as SkGradientBaseShader's constructor
// keeps them (a stop added at 0 and at 1 where there is none, positions
// pinned in order, evenly spaced ones within 1/4096 taken for none, and
// repeated positions deduplicated) and AppendGradientFillStages lays
// them out. col and ps are scratch, with room for len(cols)+2.
func (g *colrGrad) setStops(cols [][4]float32, pos []float32, tile uint8, col [][4]float32, ps []float32) {
	n := len(cols)
	firstImplicit, lastImplicit := pos[0] > 0, pos[n-1] != 1
	count := 0
	if firstImplicit {
		col[count] = cols[0]
		count++
	}
	count += copy(col[count:], cols)
	if lastImplicit {
		col[count] = cols[n-1]
		count++
	}
	col = col[:count]
	ps = ps[:count]
	prev := float32(0)
	ps[0] = 0
	k := 1
	start := 1
	if firstImplicit {
		start = 0
	}
	end := n
	if lastImplicit {
		end++
	}
	uniform := true
	step := pos[start] - prev
	for i := start; i < end; i++ {
		cur := float32(1)
		if i != n {
			cur = max32(prev, min32(pos[i], 1))
		}
		uniform = uniform && abs32(step-(cur-prev)) <= 1.0/4096
		ps[k], prev = cur, cur
		k++
	}
	if !uniform {
		i, m := 0, 0
		for j := 1; j <= count; j++ {
			if j == count || ps[i] != ps[j] {
				dup := j-i > 1
				if !(dup && tile != tileClamp && ps[i] == 0) {
					ps[m], col[m] = ps[i], col[i]
					m++
				}
				if dup && !(tile != tileClamp && ps[j-1] == 1) {
					ps[m], col[m] = ps[j-1], col[j-1]
					m++
				}
				i = j
			}
		}
		count = m
		col, ps = col[:m], ps[:m]
	}
	g.tile = tile
	g.clampX = uniform
	g.ts = g.ts[:0]
	g.f, g.bb = g.f[:0], g.bb[:0]
	add := func(f, b [4]float32, t float32) {
		g.f, g.bb, g.ts = append(g.f, f), append(g.bb, b), append(g.ts, t)
	}
	switch {
	case uniform && count == 2:
		g.stage = stageTwo
		var f [4]float32
		for c := range f {
			f[c] = col[1][c] - col[0][c]
		}
		add(f, col[0], 0)
	case uniform:
		g.stage = stageEven
		gaps := float32(count - 1)
		for s := 0; s < count-1; s++ {
			var f, b [4]float32
			for c := range f {
				f[c] = mul(col[s+1][c]-col[s][c], gaps)
				b[c] = col[s][c] - mul(f[c], float32(s)/gaps)
			}
			add(f, b, 0)
		}
		add([4]float32{}, col[count-1], 0)
	default:
		g.stage = stageAny
		first, last := 0, 1
		if count > 2 {
			if col[0] == col[1] {
				first = 1
			}
			last = count - 1
			if col[count-2] == col[count-1] {
				last = count - 2
			}
		}
		tl, cl := ps[first], col[first]
		add([4]float32{}, cl, 0)
		for i := first; i < last; i++ {
			tr, cr := ps[i+1], col[i+1]
			if tl < tr {
				scale := 1 / (tr - tl)
				if !math.IsInf(float64(scale), 0) && scale == scale {
					var f, b [4]float32
					for c := range f {
						f[c] = mul(cr[c]-cl[c], scale)
						b[c] = cl[c] - mul(f[c], tl)
					}
					add(f, b, tl)
				}
			}
			tl, cl = tr, cr
		}
		add([4]float32{}, cl, tl)
	}
	g.n = len(g.f)
}

// min32 and max32 are std::min and std::max, as SkTPin pins with them.
func min32(a, b float32) float32 {
	if b < a {
		return b
	}
	return a
}

func max32(a, b float32) float32 {
	if a < b {
		return b
	}
	return a
}
