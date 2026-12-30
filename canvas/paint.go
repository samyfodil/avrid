package canvas

import (
	"math"
	"sort"

	"github.com/samyfodil/avrid/kern"
	"github.com/samyfodil/avrid/layout"
)

// Op is a globalCompositeOperation.
type Op uint8

const (
	OpSourceOver Op = iota
	OpSourceIn
	OpSourceOut
	OpSourceAtop
	OpDestinationOver
	OpDestinationIn
	OpDestinationOut
	OpDestinationAtop
	OpLighter
	OpCopy
	OpXor
	OpMultiply
	OpScreen
	OpOverlay
	OpDarken
	OpLighten
	OpColorDodge
	OpColorBurn
	OpHardLight
	OpSoftLight
	OpDifference
	OpExclusion
	OpHue
	OpSaturation
	OpColor
	OpLuminosity
)

// OpNames are the operations' names, by Op.
var OpNames = [...]string{"source-over", "source-in", "source-out", "source-atop", "destination-over",
	"destination-in", "destination-out", "destination-atop", "lighter", "copy", "xor", "multiply", "screen",
	"overlay", "darken", "lighten", "color-dodge", "color-burn", "hard-light", "soft-light", "difference",
	"exclusion", "hue", "saturation", "color", "luminosity"}

// unbounded reports whether op changes the canvas where the source is
// transparent, so draws it over the whole clip.
func (o Op) unbounded() bool {
	switch o {
	case OpSourceIn, OpSourceOut, OpDestinationIn, OpDestinationAtop, OpCopy:
		return true
	}
	return false
}

// Gradient is a CanvasGradient: linear from (X0, Y0) to (X1, Y1); radial
// from the circle at (X0, Y0) of radius R0 to the one at (X1, Y1) of R1;
// or conic around (X0, Y0) from angle R0.
type Gradient struct {
	Kind                   uint8
	X0, Y0, R0, X1, Y1, R1 float64
	stops                  []stop
	sk                     *layout.Stops
}

const (
	Linear = iota
	Radial
	Conic
)

type stop struct {
	at    float64
	color [4]float32
}

// AddStop adds a color stop at offset at, 0 to 1, of color c, straight
// RGBA from 0 to 1.
func (g *Gradient) AddStop(at float64, c [4]float32) {
	i := sort.Search(len(g.stops), func(i int) bool { return g.stops[i].at > at })
	g.stops = append(g.stops, stop{})
	copy(g.stops[i+1:], g.stops[i:])
	g.stops[i] = stop{at, c}
	g.sk = nil
}

func unpack(c uint32) [4]float32 {
	return [4]float32{float32(c&0xff) / 255, float32(c>>8&0xff) / 255, float32(c>>16&0xff) / 255, float32(c>>24) / 255}
}

// stage matches Skia's gradient stage for g's stops, interpolated
// unpremultiplied.
func (g *Gradient) stage() *layout.Stops {
	if g.sk != nil {
		return g.sk
	}
	pos := make([]float32, len(g.stops))
	cols := make([][4]float32, len(g.stops))
	for i, st := range g.stops {
		pos[i], cols[i] = float32(st.at), st.color
	}
	g.sk = layout.NewStops(pos, cols, false)
	return g.sk
}

// at is the gradient's parameter at user point (x, y), and false where it
// paints nothing.
func (g *Gradient) at(x, y float64) (float64, bool) {
	switch g.Kind {
	case Linear:
		dx, dy := g.X1-g.X0, g.Y1-g.Y0
		d := float64(dx*dx) + float64(dy*dy)
		if d == 0 {
			return 0, false
		}
		return (float64((x-g.X0)*dx) + float64((y-g.Y0)*dy)) / d, true
	case Conic:
		a := math.Atan2(y-g.Y0, x-g.X0) - g.R0
		t := a / (2 * math.Pi)
		return t - math.Floor(t), true
	}
	cdx, cdy, dr := g.X1-g.X0, g.Y1-g.Y0, g.R1-g.R0
	px, py := x-g.X0, y-g.Y0
	a := float64(cdx*cdx) + float64(cdy*cdy) - float64(dr*dr)
	b := float64(px*cdx) + float64(py*cdy) + float64(g.R0*dr)
	c := float64(px*px) + float64(py*py) - float64(g.R0*g.R0)
	if math.Abs(a) < 1e-12 {
		if b == 0 {
			return 0, false
		}
		t := c / (2 * b)
		if g.R0+float64(t*dr) < 0 {
			return 0, false
		}
		return t, true
	}
	disc := float64(b*b) - float64(a*c)
	if disc < 0 {
		return 0, false
	}
	s := math.Sqrt(disc)
	t1, t2 := (b+s)/a, (b-s)/a
	if t1 < t2 {
		t1, t2 = t2, t1
	}
	if g.R0+float64(t1*dr) >= 0 {
		return t1, true
	}
	if g.R0+float64(t2*dr) >= 0 {
		return t2, true
	}
	return 0, false
}

// Pattern is a CanvasPattern: premultiplied RGBA pixels, W×H, repeated
// along x and y as asked, under its own transform M.
type Pattern struct {
	Pix        []byte
	W, H       int
	RepX, RepY bool
	M          Matrix
	clamp      bool
	// stride is the bytes between rows of Pix, 4×W if 0.
	stride int
}

// NewPattern makes a pattern of a copy of pix, w×h at stride.
func NewPattern(pix []byte, w, h, stride int, repetition string) (*Pattern, bool) {
	p := &Pattern{W: w, H: h, M: Identity}
	switch repetition {
	case "", "repeat":
		p.RepX, p.RepY = true, true
	case "repeat-x":
		p.RepX = true
	case "repeat-y":
		p.RepY = true
	case "no-repeat":
	default:
		return nil, false
	}
	p.Pix = make([]byte, 4*w*h)
	for y := 0; y < h; y++ {
		copy(p.Pix[4*w*y:4*w*(y+1)], pix[stride*y:])
	}
	return p, true
}

// sample is the pattern's premultiplied color at pattern point (x, y).
func (p *Pattern) sample(x, y float64, smooth bool) [4]float32 {
	if !smooth {
		ix, iy := int(math.Floor(x)), int(math.Floor(y))
		return p.texel(ix, iy)
	}
	x, y = x-0.5, y-0.5
	fx, fy := math.Floor(x), math.Floor(y)
	ix, iy := int(fx), int(fy)
	ax, ay := float32(x-fx), float32(y-fy)
	c00, c10 := p.texel(ix, iy), p.texel(ix+1, iy)
	c01, c11 := p.texel(ix, iy+1), p.texel(ix+1, iy+1)
	var c [4]float32
	for k := range c {
		top := c00[k] + float32((c10[k]-c00[k])*ax)
		bot := c01[k] + float32((c11[k]-c01[k])*ax)
		c[k] = top + float32((bot-top)*ay)
	}
	return c
}

func (p *Pattern) texel(x, y int) [4]float32 {
	if p.clamp {
		x, y = min(max(x, 0), p.W-1), min(max(y, 0), p.H-1)
	}
	if p.RepX {
		x %= p.W
		if x < 0 {
			x += p.W
		}
	} else if x < 0 || x >= p.W {
		return [4]float32{}
	}
	if p.RepY {
		y %= p.H
		if y < 0 {
			y += p.H
		}
	} else if y < 0 || y >= p.H {
		return [4]float32{}
	}
	stride := p.stride
	if stride == 0 {
		stride = 4 * p.W
	}
	i := y*stride + 4*x
	return [4]float32{float32(p.Pix[i]) / 255, float32(p.Pix[i+1]) / 255, float32(p.Pix[i+2]) / 255, float32(p.Pix[i+3]) / 255}
}

// Paint is what a fill or stroke draws with: a color (0xAABBGGRR), or a
// gradient or pattern if set.
type Paint struct {
	Color uint32
	Grad  *Gradient
	Pat   *Pattern
}

// source gives the premultiplied color a paint draws at each pixel of a
// row, under transform m (user to device) and global alpha.
type source struct {
	solid  [4]float32
	color8 [4]uint32
	grad   *Gradient
	stage  *layout.Stops
	pat    *Pattern
	smooth bool
	inv    Matrix
	alpha  float32
	none   bool
}

func newSource(p Paint, m Matrix, alpha float64, smooth bool) source {
	s := source{alpha: float32(alpha), smooth: smooth}
	switch {
	case p.Grad != nil:
		g := p.Grad
		if len(g.stops) == 0 || !m.Invertible() {
			s.none = true
			return s
		}
		if g.Kind == Linear && g.X0 == g.X1 && g.Y0 == g.Y1 || g.Kind == Radial && g.X0 == g.X1 && g.Y0 == g.Y1 && g.R0 == g.R1 {
			s.none = true
			return s
		}
		s.grad, s.stage, s.inv = g, g.stage(), m.Inverse()
	case p.Pat != nil:
		pm := m.Mul(p.Pat.M)
		if !pm.Invertible() || p.Pat.W == 0 || p.Pat.H == 0 {
			s.none = true
			return s
		}
		s.pat, s.inv = p.Pat, pm.Inverse()
	default:
		c := unpack(p.Color)
		a := c[3] * s.alpha
		s.solid = [4]float32{c[0] * a, c[1] * a, c[2] * a, a}
		ua := uint32(float32(a*255) + 0.5)
		s.color8 = [4]uint32{mulDiv255(uint32(p.Color&0xff), ua), mulDiv255(uint32(p.Color>>8&0xff), ua), mulDiv255(uint32(p.Color>>16&0xff), ua), ua}
		if ua == 0 {
			s.none = true
		}
	}
	return s
}

func mulDiv255(a, b uint32) uint32 {
	p := a*b + 128
	return (p + p>>8) >> 8
}

func div255(v uint32) uint32 { return (v + 255) >> 8 }

func (s *source) solidColor() bool { return s.grad == nil && s.pat == nil }

// at is the paint's premultiplied color at device pixel (x, y)'s center.
func (s *source) at(x, y int) [4]float32 {
	if s.solidColor() {
		return s.solid
	}
	ux, uy := s.inv.Apply(float64(x)+0.5, float64(y)+0.5)
	var c [4]float32
	if s.grad != nil {
		t, ok := s.grad.at(ux, uy)
		if !ok || math.IsNaN(t) {
			return [4]float32{}
		}
		c = s.stage.Color(float32(t))
		for k := range c {
			c[k] *= s.alpha
		}
		return layout.Dither(c, x, y)
	}
	c = s.pat.sample(ux, uy, s.smooth)
	for k := range c {
		c[k] *= s.alpha
	}
	return c
}

// div8 is how Skia divides by 255 blending op with a solid color in
// 8 bits: its 8-bit pipeline's approximation for most modes, exactly for
// the ones it computes in floats, and nil for those it blends otherwise.
func (op Op) div8() func(uint32) uint32 {
	switch op {
	case OpSourceIn, OpSourceOut, OpDestinationOver, OpDestinationIn, OpDestinationOut, OpScreen:
		return divRound255
	case OpColorDodge, OpColorBurn, OpSoftLight, OpHue, OpSaturation, OpColor, OpLuminosity:
		return nil
	}
	return div255
}

func divRound255(v uint32) uint32 { return (v + 127) / 255 }

// blend8 is op's result for 8-bit premultiplied source s over destination
// d, as Skia's 8-bit pipeline gives it with div dividing by 255.
func blend8(op Op, s, d [4]uint32, div func(uint32) uint32) [4]uint32 {
	sa, da := s[3], d[3]
	var o [4]uint32
	each := func(f func(s, d uint32) uint32) [4]uint32 {
		for k := range o {
			o[k] = f(s[k], d[k])
		}
		return o
	}
	sep := func(f func(s, d uint32) uint32) [4]uint32 {
		for k := range 3 {
			o[k] = f(s[k], d[k])
		}
		o[3] = sa + div(da*(255-sa))
		return o
	}
	switch op {
	case OpSourceOver:
		return each(func(s, d uint32) uint32 { return s + div(d*(255-sa)) })
	case OpSourceIn:
		return each(func(s, d uint32) uint32 { return div(s * da) })
	case OpSourceOut:
		return each(func(s, d uint32) uint32 { return div(s * (255 - da)) })
	case OpSourceAtop:
		return each(func(s, d uint32) uint32 { return div(s*da + d*(255-sa)) })
	case OpDestinationOver:
		return each(func(s, d uint32) uint32 { return d + div(s*(255-da)) })
	case OpDestinationIn:
		return each(func(s, d uint32) uint32 { return div(d * sa) })
	case OpDestinationOut:
		return each(func(s, d uint32) uint32 { return div(d * (255 - sa)) })
	case OpDestinationAtop:
		return each(func(s, d uint32) uint32 { return div(d*sa + s*(255-da)) })
	case OpLighter:
		return each(func(s, d uint32) uint32 { return min(s+d, 255) })
	case OpCopy:
		return s
	case OpXor:
		return each(func(s, d uint32) uint32 { return div(s*(255-da) + d*(255-sa)) })
	case OpMultiply:
		return each(func(s, d uint32) uint32 { return div(s*(255-da) + d*(255-sa) + s*d) })
	case OpScreen:
		return each(func(s, d uint32) uint32 { return s + d - div(s*d) })
	case OpDarken:
		return sep(func(s, d uint32) uint32 { return s + d - div(max(s*da, d*sa)) })
	case OpLighten:
		return sep(func(s, d uint32) uint32 { return s + d - div(min(s*da, d*sa)) })
	case OpDifference:
		return sep(func(s, d uint32) uint32 { return s + d - 2*div(min(s*da, d*sa)) })
	case OpExclusion:
		return sep(func(s, d uint32) uint32 { return s + d - 2*div(s*d) })
	case OpHardLight, OpOverlay:
		return sep(func(s, d uint32) uint32 {
			v := s*(255-da) + d*(255-sa)
			if op == OpHardLight && 2*s <= sa || op == OpOverlay && 2*d <= da {
				v += 2 * s * d
			} else {
				v += sa*da - 2*(sa-s)*(da-d)
			}
			return div(v)
		})
	}
	return d
}

// blend is op's result for premultiplied source s over destination d.
func blend(op Op, s, d [4]float32) [4]float32 {
	sa, da := s[3], d[3]
	var o [4]float32
	pd := func(fs, fd float32) [4]float32 {
		return [4]float32{float32(s[0]*fs) + float32(d[0]*fd), float32(s[1]*fs) + float32(d[1]*fd), float32(s[2]*fs) + float32(d[2]*fd), float32(sa*fs) + float32(da*fd)}
	}
	switch op {
	case OpSourceOver:
		return pd(1, 1-sa)
	case OpSourceIn:
		return pd(da, 0)
	case OpSourceOut:
		return pd(1-da, 0)
	case OpSourceAtop:
		return pd(da, 1-sa)
	case OpDestinationOver:
		return pd(1-da, 1)
	case OpDestinationIn:
		return pd(0, sa)
	case OpDestinationOut:
		return pd(0, 1-sa)
	case OpDestinationAtop:
		return pd(1-da, sa)
	case OpLighter:
		o = pd(1, 1)
		for k := range o {
			o[k] = min(o[k], 1)
		}
		return o
	case OpCopy:
		return s
	case OpXor:
		return pd(1-da, 1-sa)
	}
	o[3] = sa + da - float32(sa*da)
	if op >= OpHue {
		return nonSeparable(op, s, d)
	}
	for k := 0; k < 3; k++ {
		cs, cd := s[k], d[k]
		rest := float32(cs*(1-da)) + float32(cd*(1-sa))
		switch op {
		case OpMultiply:
			o[k] = float32(cs*cd) + rest
		case OpScreen:
			o[k] = cs + cd - float32(cs*cd)
		case OpOverlay:
			o[k] = hardLight(cd, da, cs, sa) + rest
		case OpDarken:
			o[k] = min(cs*da, cd*sa) + rest
		case OpLighten:
			o[k] = max(cs*da, cd*sa) + rest
		case OpColorDodge:
			o[k] = colorDodge(cs, sa, cd, da)
		case OpColorBurn:
			o[k] = colorBurn(cs, sa, cd, da)
		case OpHardLight:
			o[k] = hardLight(cs, sa, cd, da) + rest
		case OpSoftLight:
			o[k] = softLight(cs, sa, cd, da) + rest
		case OpDifference:
			o[k] = cs + cd - 2*min(cs*da, cd*sa)
		case OpExclusion:
			o[k] = cs + cd - float32(2*cs*cd)
		}
	}
	return o
}

// hardLight is the premultiplied hard-light term for source s (alpha sa)
// over destination d (alpha da).
func hardLight(s, sa, d, da float32) float32 {
	if 2*s <= sa {
		return 2 * s * d
	}
	return float32(sa*da) - float32(2*(da-d)*(sa-s))
}

// colorDodge and colorBurn are Skia's raster pipeline stages, whole
// channel results.
func colorDodge(s, sa, d, da float32) float32 {
	switch {
	case d == 0:
		return s * (1 - da)
	case s == sa:
		return s + float32(d*(1-sa))
	}
	return float32(sa*min(da, (d*sa)*kern.RcpFast(sa-s))) + float32(s*(1-da)) + float32(d*(1-sa))
}

func colorBurn(s, sa, d, da float32) float32 {
	switch {
	case d == da:
		return d + float32(s*(1-da))
	case s == 0:
		return d * (1 - sa)
	}
	return float32(sa*(da-min(da, (da-d)*sa*kern.RcpFast(s)))) + float32(s*(1-da)) + float32(d*(1-sa))
}

func softLight(s, sa, d, da float32) float32 {
	if da == 0 || sa == 0 {
		return 0
	}
	cs, cd := s/sa, d/da
	var r float32
	if cs <= 0.5 {
		r = cd - float32((1-2*cs)*cd*(1-cd))
	} else {
		var dd float32
		if cd <= 0.25 {
			dd = float32((float32((16*cd-12)*cd) + 4) * cd)
		} else {
			dd = float32(math.Sqrt(float64(cd)))
		}
		r = cd + float32((2*cs-1)*(dd-cd))
	}
	return r * sa * da
}

// The non-separable modes as Skia's raster pipeline computes them, on
// premultiplied colors.
func lum(c [3]float32) float32 { return kern.FMA32(c[0], 0.30, kern.FMA32(c[1], 0.59, c[2]*0.11)) }

func sat(c [3]float32) float32 { return max(c[0], c[1], c[2]) - min(c[0], c[1], c[2]) }

func setSat(c [3]float32, s float32) [3]float32 {
	mn, mx := min(c[0], c[1], c[2]), max(c[0], c[1], c[2])
	st := mx - mn
	var o [3]float32
	if st != 0 {
		for k := range c {
			o[k] = (c[k] - mn) * s / st
		}
	}
	return o
}

func setLum(c [3]float32, l float32) [3]float32 {
	d := l - lum(c)
	return [3]float32{c[0] + d, c[1] + d, c[2] + d}
}

func clipColor(c [3]float32, a float32) [3]float32 {
	mn, mx, l := min(c[0], c[1], c[2]), max(c[0], c[1], c[2]), lum(c)
	mnScale, mxScale := l*kern.RcpFast(l-mn), (a-l)*kern.RcpFast(mx-l)
	low, high := mn < 0 && l-mn != 0, mx > a && mx-l != 0
	for k := range c {
		if low {
			c[k] = kern.FMA32(mnScale, c[k]-l, l)
		}
		if high {
			c[k] = kern.FMA32(mxScale, c[k]-l, l)
		}
		c[k] = max(c[k], 0)
	}
	return c
}

func nonSeparable(op Op, s, d [4]float32) [4]float32 {
	sa, da := s[3], d[3]
	src, dst := [3]float32{s[0], s[1], s[2]}, [3]float32{d[0], d[1], d[2]}
	scale := func(c [3]float32, f float32) [3]float32 { return [3]float32{c[0] * f, c[1] * f, c[2] * f} }
	var b [3]float32
	switch op {
	case OpHue:
		b = setLum(setSat(scale(src, sa), sat(dst)*sa), lum(dst)*sa)
	case OpSaturation:
		b = setLum(setSat(scale(dst, sa), sat(src)*da), lum(dst)*sa)
	case OpColor:
		b = setLum(scale(src, da), lum(dst)*sa)
	default:
		b = setLum(scale(dst, sa), lum(src)*da)
	}
	b = clipColor(b, sa*da)
	var o [4]float32
	for k := 0; k < 3; k++ {
		o[k] = float32(s[k]*(1-da)) + float32(d[k]*(1-sa)) + b[k]
	}
	o[3] = sa + da - float32(sa*da)
	return o
}
