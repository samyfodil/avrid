package style

import (
	"math"

	"github.com/samyfodil/avrid/css"
)

// relChans are a relative color's origin channels, by name, in the space
// of its function.
type relChans struct {
	names [4]string
	v     [4]float32
}

// named is the value of the channel called name, if there is one.
func (c *relChans) named(name []byte) (float32, bool) {
	if c == nil {
		return 0, false
	}
	for i, n := range c.names {
		if equalFold(name, n) {
			return c.v[i], true
		}
	}
	return 0, false
}

// relSpace is the space a color function name works in, for a relative
// color, SpaceSRGB for rgb(), and spaceModernSRGB for color(), whose
// space follows its origin; fn is false if it takes none.
func relSpace(name []byte) (sp uint8, fn bool) {
	switch {
	case equalFold(name, "rgb"), equalFold(name, "rgba"):
		return SpaceSRGB, true
	case equalFold(name, "hsl"), equalFold(name, "hsla"):
		return SpaceHSL, true
	case equalFold(name, "hwb"):
		return SpaceHWB, true
	case equalFold(name, "lab"):
		return SpaceLab, true
	case equalFold(name, "lch"):
		return SpaceLch, true
	case equalFold(name, "oklab"):
		return SpaceOklab, true
	case equalFold(name, "oklch"):
		return SpaceOklch, true
	case equalFold(name, "color"):
		return spaceModernSRGB, true
	}
	return 0, false
}

// relativeColor reads the rest of a relative color, after "from": its
// origin color, color()'s space, then its channels and alpha, which may
// name the origin's in the function's space and compute with them. It
// resolves it as Blink's UnresolvedRelativeColor does: the origin
// converted to the space, its channels as floats, those of hsl() and
// hwb() in percent, the results not clamped but for alpha, lightness
// and chroma, and the hue wrapped. An rgb(), hsl() or hwb() one comes to
// a color(srgb) one.
func (l *lengths) relativeColor(sp uint8, r *reader) (uint32, bool, bool) {
	origin, oa, ok := l.colorOperand(r)
	if !ok {
		return 0, false, false
	}
	// Blink keeps an hsl() or hwb() color in its space.
	pol := l.exact.pol
	if pol.space != 0 {
		if pol.space == SpaceHSL {
			origin = srcColor{SpaceSRGB, hslToSRGB32(pol.p[0], pol.p[1], pol.p[2])}
		} else {
			origin = srcColor{SpaceSRGB, hwbToSRGB32(pol.p[0], pol.p[1], pol.p[2])}
		}
	}
	if sp == spaceModernSRGB {
		t := r.peek()
		if t == nil || t.Kind != css.Ident {
			return 0, false, false
		}
		if name := r.text(t); !equalFold(name, "srgb") {
			if sp = rgbSpaceNamed(name); sp == 0 {
				return 0, false, false
			}
		}
		r.i++
	}
	ch := relChans{names: [4]string{"r", "g", "b", "alpha"}}
	base := [3]float32{1, 1, 1}
	hue := -1
	nan := float32(math.NaN())
	switch sp {
	case SpaceSRGB:
		base = [3]float32{255, 255, 255}
	case SpaceXYZD50, SpaceXYZD65:
		ch.names = [4]string{"x", "y", "z", "alpha"}
	case SpaceLab:
		ch.names, base = [4]string{"l", "a", "b", "alpha"}, [3]float32{100, 125, 125}
	case SpaceOklab:
		ch.names, base = [4]string{"l", "a", "b", "alpha"}, [3]float32{1, 0.4, 0.4}
	case SpaceLch:
		ch.names, base, hue = [4]string{"l", "c", "h", "alpha"}, [3]float32{100, 150, nan}, 2
	case SpaceOklch:
		ch.names, base, hue = [4]string{"l", "c", "h", "alpha"}, [3]float32{1, 0.4, nan}, 2
	case SpaceHSL:
		ch.names, base, hue = [4]string{"h", "s", "l", "alpha"}, [3]float32{nan, 100, 100}, 0
	case SpaceHWB:
		ch.names, base, hue = [4]string{"h", "w", "b", "alpha"}, [3]float32{nan, 100, 100}, 0
	}
	switch sp {
	case SpaceSRGB:
		c := origin.toSRGB()
		for i := range c {
			ch.v[i] = float32(float64(c[i]) * 255)
		}
	case spaceModernSRGB:
		p := origin.toSRGB()
		copy(ch.v[:3], p[:])
	case pol.space:
		ch.v = [4]float32{pol.p[0], pol.p[1] * 100, pol.p[2] * 100}
	default:
		p, _ := toMixSpace(origin, sp)
		copy(ch.v[:3], p[:])
	}
	ch.v[3] = oa

	saved := l.chans
	l.chans = &ch
	defer func() { l.chans = saved }()
	var p [3]float64
	var none uint8
	for i := range 3 {
		v, isNone, ok := l.relChannel(r, i == hue, base[i])
		if !ok {
			return 0, false, false
		}
		if isNone {
			none |= 1 << i
		}
		p[i] = v
	}
	a := float64(oa)
	if r.delim('/') {
		v, isNone, ok := l.relChannel(r, false, 1)
		if !ok {
			return 0, false, false
		}
		if isNone {
			none |= 8
		}
		a = v
	}
	if !r.done() {
		return 0, false, false
	}

	// Blink's MakePerColorSpaceAdjustments, then Color::FromColorSpace.
	if hue >= 0 {
		if math.IsNaN(p[hue]) {
			p[hue] = 0
		}
		p[hue] = math.Mod(math.Mod(p[hue], 360)+360, 360)
	}
	if sp == SpaceSRGB {
		for i, v := range p {
			if math.IsNaN(v) {
				p[i] = 0
			}
		}
	}
	if sp == SpaceHSL || sp == SpaceHWB {
		p[1], p[2] = p[1]/100, p[2]/100
	}
	var v vec3
	for i := range v {
		if none>>i&1 == 0 {
			v[i] = float32(p[i])
		}
	}
	alpha := float32(0)
	if none&8 == 0 {
		alpha = min(max(float32(a), 0), 1)
	}
	switch sp {
	case SpaceLab, SpaceLch:
		v[0] = min(100, max(v[0], 0))
	case SpaceOklab, SpaceOklch:
		v[0] = min(1, max(v[0], 0))
	}
	if sp == SpaceLch || sp == SpaceOklch {
		v[1] = max(v[1], 0)
	}

	var src srcColor
	switch sp {
	case SpaceSRGB:
		src = srcColor{spaceModernSRGB, vec3{float32(float64(v[0]) / 255), float32(float64(v[1]) / 255), float32(float64(v[2]) / 255)}}
	case SpaceHSL:
		src = srcColor{spaceModernSRGB, hslToSRGB32(v[0], v[1], v[2])}
		none &= 8
	case SpaceHWB:
		src = srcColor{spaceModernSRGB, hwbToSRGB32(v[0], v[1], v[2])}
		none &= 8
	default:
		src = srcColor{sp, v}
	}
	l.exact.src, l.exact.none = src, none
	c := src.toSRGB()
	l.keep(float64(c[0])*255, float64(c[1])*255, float64(c[2])*255, float64(alpha))
	// Rounded in float, as Skia makes the alpha a byte.
	ab := uint32(max(0, min(255, float32(alpha*255)+0.5)))
	return rgba(toByte(float64(c[0])*255), toByte(float64(c[1])*255), toByte(float64(c[2])*255), 0) | ab<<24, false, true
}

// relChannel reads a channel of a relative color, a hue if hue, its
// percentages of base: none, a number, a percentage, an angle for a hue,
// one of the origin's channels or a math function of them. It comes to a
// float, as Blink evaluates it, infinities to the largest; NaN stays.
func (l *lengths) relChannel(r *reader, hue bool, base float32) (v float64, none, ok bool) {
	v, none, ok = l.relChannelValue(r, hue, base)
	f := float32(v)
	if math.IsInf(float64(f), 0) {
		f = float32(math.Copysign(math.MaxFloat32, float64(f)))
	}
	return float64(f), none, ok
}

func (l *lengths) relChannelValue(r *reader, hue bool, base float32) (v float64, none, ok bool) {
	t := r.peek()
	if t == nil {
		return 0, false, false
	}
	pct := func(p float64) (float64, bool, bool) {
		if hue {
			return 0, false, false
		}
		return float64(float32(p) / 100 * base), false, true
	}
	switch t.Kind {
	case css.Ident:
		name := r.text(t)
		if equalFold(name, "none") {
			r.i++
			return 0, true, true
		}
		if v, ok := l.chans.named(name); ok {
			r.i++
			return float64(v), false, true
		}
	case css.Number:
		r.i++
		return t.Num, false, true
	case css.Percentage:
		r.i++
		return pct(t.Num)
	case css.Dimension:
		if a, ok := angle(r.text(t)); ok && hue {
			r.i++
			return t.Num * a, false, true
		}
	case css.Function:
		noPct := l.noPct
		l.noPct = false
		c, ok := l.math(r)
		l.noPct = noPct
		if !ok {
			return 0, false, false
		}
		switch {
		case c.typ == typNumber, c.typ == typAngle && hue:
			return c.num, false, true
		case c.typ == typLength && c.px == 0 && c.hasPct && c.prog == nil:
			return pct(c.pct)
		}
	}
	return 0, false, false
}

// hslToSRGB32 is gfx::HSLToSRGB, in float.
func hslToSRGB32(h, s, l float32) vec3 {
	if s == 0 {
		return vec3{l, l, l}
	}
	f := func(n float32) float32 {
		k := float32(math.Mod(float64(n+h/30), 12))
		a := s * min(l, 1-l)
		return l - a*max(-1, min(k-3, 9-k, 1))
	}
	return vec3{f(0), f(8), f(4)}
}

// hwbToSRGB32 is gfx::HWBToSRGB, in float.
func hwbToSRGB32(h, w, b float32) vec3 {
	if w+b >= 1 {
		g := w / (w + b)
		return vec3{g, g, g}
	}
	c := hslToSRGB32(h, 1, 0.5)
	for i := range c {
		c[i] += w - (w+b)*c[i]
	}
	return c
}
