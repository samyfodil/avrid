package style

import "math"

// spaceLegacy is the space Blink interpolates a hint's colors in when the
// gradient names none: legacy sRGB, its channels 0 to 255.
const spaceLegacy = 254

// HintColor is the color Blink gives the stop it puts at weight w of the
// way from stop l to stop r in place of the color hint between them,
// straight, in sRGB, with its alpha: l and r premultiplied and mixed in
// space with hue method hue, or in legacy sRGB if the gradient names no
// space (named false), as Color::InterpolateColors mixes them; and the
// color in space, if polar, as Blink keeps it.
func HintColor(l, r *Stop, space, hue uint8, named bool, w float32) ([4]float32, Polar) {
	if !named {
		space = spaceLegacy
	}
	p1, none1 := l.missing(space)
	p2, none2 := r.missing(space)
	a1, a2 := l.alpha, r.alpha
	hi := hueIndex(space)
	for k := range 3 {
		switch {
		case none1[k] && !none2[k]:
			p1[k], none1[k] = p2[k], false
		case none2[k] && !none1[k]:
			p2[k], none2[k] = p1[k], false
		}
		if k != hi {
			p1[k], p2[k] = p1[k]*a1, p2[k]*a2
		}
	}
	var p vec3
	for k := range 3 {
		switch {
		case none1[k] && none2[k]:
		case k == hi:
			p[k] = hueBlend(p1[k], p2[k], w, hue)
		default:
			p[k] = blend(p1[k], p2[k], w)
		}
	}
	a := min(max(blend(a1, a2, w), 0), 1)
	switch space {
	case SpaceLab, SpaceLch:
		p[0] = min(100, max(p[0], 0))
	case SpaceOklab, SpaceOklch:
		p[0] = min(1, max(p[0], 0))
	}
	if space == SpaceLch || space == SpaceOklch {
		p[1] = max(p[1], 0)
	}
	if a != 0 {
		for k := range 3 {
			if k != hi {
				p[k] /= a
			}
		}
	}
	pol := Polar{P: p, A: a}
	for k := range 3 {
		if none1[k] && none2[k] {
			pol.Miss |= 1 << k
		}
	}
	c := spaceToSRGB(space, p)
	return [4]float32{c[0], c[1], c[2], a}, pol
}

// Polar is a stop's color as Blink keeps it in the space its gradient is
// interpolated in, with its alpha, and which of its components are missing
// there: given as none, a powerless hue, or a hint's between two stops
// both missing it.
type Polar struct {
	P    [3]float32
	A    float32
	Miss uint8 // a bit for each component missing, alpha's 8
}

// Polar is s's color as Blink converts it into space to interpolate it.
func (s *Stop) Polar(space uint8) Polar {
	p, none := s.missing(space)
	pol := Polar{P: p, A: s.alpha}
	for k := range 3 {
		if none[k] {
			pol.Miss |= 1 << k
		}
	}
	if s.none&8 != 0 {
		pol.Miss |= 8
	}
	return pol
}

// HasNone reports whether any of stops has a component of none.
func HasNone(stops []Stop) bool {
	for i := range stops {
		if stops[i].none != 0 {
			return true
		}
	}
	return false
}

// missing is inSpace with the components of s given as none that carry
// forward to space missing there too, at 0, as
// Color::ConvertToColorSpaceForInterpolation has them.
func (s *Stop) missing(space uint8) (vec3, [3]bool) {
	p, none := s.inSpace(space)
	if s.none&7 == 0 {
		return p, none
	}
	m := analogous(s.noneIn, s.none&7, space)
	for k := range 3 {
		if m>>k&1 != 0 {
			p[k], none[k] = 0, true
		}
	}
	return p, none
}

// analogous is which of the components of none, missing in a color of
// space from, carry forward to space to (Color::GetAnalogousMissingComponents).
func analogous(from, none, to uint8) uint8 {
	if from == to {
		return none
	}
	rgb := func(s uint8) bool {
		switch s {
		case SpaceSRGB, spaceModernSRGB, spaceLegacy, SpaceSRGBLinear, SpaceDisplayP3, SpaceA98RGB, SpaceProPhotoRGB, SpaceRec2020, SpaceXYZD50, SpaceXYZD65:
			return true
		}
		return false
	}
	lab := func(s uint8) bool { return s == SpaceLab || s == SpaceOklab }
	lch := func(s uint8) bool { return s == SpaceLch || s == SpaceOklch }
	b := func(k int) uint8 { return none >> k & 1 }
	swap := b(2) | b(1)<<1 | b(0)<<2
	switch {
	case rgb(from):
		if rgb(to) {
			return none
		}
	case lab(from):
		switch {
		case lab(to):
			return none
		case lch(to):
			return b(0)
		case to == SpaceHSL:
			return b(0) << 2
		}
	case lch(from):
		switch {
		case lch(to):
			return none
		case to == SpaceHSL:
			return swap
		case lab(to):
			return b(0)
		}
	case from == SpaceHSL:
		switch {
		case lch(to):
			return swap
		case lab(to):
			return b(2)
		case to == SpaceHWB:
			return b(0)
		}
	case from == SpaceHWB:
		switch {
		case to == SpaceHSL:
			return b(0)
		case lch(to):
			return b(0) << 2
		}
	}
	return 0
}

// Resolved is the sRGB color and alpha Blink gives Skia for p with the
// components it is missing taken from n, a stop beside it, as
// ResolveStopColorWithMissingParams makes it: its lightness and chroma
// clamped as Color::FromColorSpace clamps them.
func (p Polar) Resolved(space uint8, n Polar) [4]float32 {
	c, a := p.P, p.A
	for k := range 3 {
		if p.Miss>>k&1 != 0 {
			c[k] = n.P[k]
		}
	}
	if p.Miss&8 != 0 {
		a = n.A
	}
	switch space {
	case SpaceLab, SpaceLch:
		c[0] = min(100, max(c[0], 0))
	case SpaceOklab, SpaceOklch:
		c[0] = min(1, max(c[0], 0))
	}
	if space == SpaceLch || space == SpaceOklch {
		c[1] = max(c[1], 0)
	}
	s := spaceToSRGB(space, c)
	return [4]float32{s[0], s[1], s[2], min(max(a, 0), 1)}
}

// spaceToSRGB is color p of interpolation space space in sRGB.
func spaceToSRGB(space uint8, p vec3) vec3 {
	var c vec3
	switch space {
	case spaceLegacy:
		for k := range 3 {
			c[k] = float32(float64(p[k]) / 255)
		}
	case SpaceSRGB:
		c = p
	case SpaceSRGBLinear:
		for k := range 3 {
			c[k] = tfSRGBInv.skcmsEval(p[k])
		}
	case SpaceHSL:
		c = blinkHSLToSRGB(p[0], p[1], p[2])
	case SpaceHWB:
		c = blinkHWBToSRGB(p[0], p[1], p[2])
	default:
		c = srcColor{space, p}.toSRGB()
	}
	return c
}

// SRGB is s's color in sRGB as Blink gives it to Skia unconverted, as it
// does a gradient's first stop to pad the gradient with before it.
func (s *Stop) SRGB() [4]float32 {
	c := s.src.toSRGB()
	return [4]float32{c[0], c[1], c[2], s.ExactAlpha()}
}

// inSpace is s's color as Blink converts it into space to interpolate it,
// and which of its components are missing there, a hue it has none of.
func (s *Stop) inSpace(space uint8) (p vec3, none [3]bool) {
	src := s.src
	legacy := src.space == SpaceSRGB
	switch {
	case legacy && space == spaceLegacy:
		for k := range 3 {
			p[k] = float32(float64(src.p[k]) * 255)
		}
		return p, none
	case src.space == space, src.space == spaceModernSRGB && space == SpaceSRGB:
		return src.p, none
	}
	switch space {
	case spaceLegacy:
		c := src.toSRGB()
		for k := range 3 {
			p[k] = float32(float64(c[k]) * 255)
		}
	case SpaceSRGB:
		p = src.toSRGB()
	case SpaceSRGBLinear:
		p = gamutSRGBInv.apply(src.toXYZD50())
	case SpaceDisplayP3, SpaceA98RGB, SpaceProPhotoRGB, SpaceRec2020, SpaceXYZD50, SpaceXYZD65:
		p = xyzD50ToRGB(space, src.toXYZD50())
	case SpaceLab:
		if src.space == SpaceLch {
			p = lchToLab(src.p[0], src.p[1], src.p[2])
		} else {
			p = xyzD50ToLab(src.toXYZD50())
		}
	case SpaceOklab:
		if src.space == SpaceOklch {
			p = lchToLab(src.p[0], src.p[1], src.p[2])
		} else {
			p = xyzD50ToOklab(src.toXYZD50())
		}
	case SpaceLch:
		lab := src.p
		if src.space != SpaceLab {
			lab = xyzD50ToLab(src.toXYZD50())
		}
		p = labToLch(lab[0], lab[1], lab[2])
		p[2] = unitDegrees(p[2])
		none[2] = p[1] <= achromatic
	case SpaceOklch:
		if src.space == SpaceOklab {
			p = labToLch(src.p[0], src.p[1], src.p[2])
		} else {
			lab := xyzD50ToOklab(src.toXYZD50())
			p = labToLch(lab[0], lab[1], lab[2])
			p[2] = unitDegrees(p[2])
		}
		none[2] = p[1] <= achromatic
	case SpaceHSL:
		p = blinkSRGBToHSL(src.toSRGB())
		none[0] = p[1] == 0
	case SpaceHWB:
		c := src.toSRGB()
		p = vec3{blinkSRGBToHue(c), min(c[0], c[1], c[2]), 1 - max(c[0], c[1], c[2])}
		none[0] = p[1]+p[2] >= 1
	}
	return p, none
}

// hueIndex is which component of a color in space is its hue, or -1.
func hueIndex(space uint8) int {
	switch space {
	case SpaceHSL, SpaceHWB:
		return 0
	case SpaceLch, SpaceOklch:
		return 2
	}
	return -1
}

// blend is blink::Blend for floats: from to to by w, in doubles.
func blend(from, to, w float32) float32 {
	return float32(float64(from) + float64((float64(to)-float64(from))*float64(w)))
}

// hueBlend is Color::HueInterpolation: hues a and b, from 0 to 360,
// mixed by w the way method goes round.
func hueBlend(a, b, w float32, method uint8) float32 {
	switch method {
	case HueShorter:
		if d := b - a; d > 180 {
			a += 360
		} else if d < -180 {
			b += 360
		}
	case HueLonger:
		if d := b - a; d > 0 && d < 180 {
			a += 360
		} else if d > -180 && d <= 0 {
			b += 360
		}
	case HueIncreasing:
		if b < a {
			b += 360
		}
	case HueDecreasing:
		if a < b {
			a += 360
		}
	}
	return unitDegrees(blend(a, b, w))
}

// blinkSRGBToHSL is gfx::SRGBToHSL: hue in degrees, saturation and
// lightness from 0 to 1.
func blinkSRGBToHSL(c vec3) vec3 {
	lo, hi := min(c[0], c[1], c[2]), max(c[0], c[1], c[2])
	var h, s float32
	l := (lo + hi) / 2
	if d := hi - lo; d != 0 {
		if l != 0 && l != 1 {
			s = (hi - l) / min(l, 1-l)
		}
		h = blinkHue(c, lo, hi)
	}
	if s < 0 {
		h += 180
		s = -s
	}
	if h >= 360 {
		h -= 360
	}
	return vec3{h, s, l}
}

// blinkSRGBToHue is gfx's SRGBToHue, the hue of HWB.
func blinkSRGBToHue(c vec3) float32 {
	lo, hi := min(c[0], c[1], c[2]), max(c[0], c[1], c[2])
	var h float32
	if hi-lo != 0 {
		h = blinkHue(c, lo, hi)
	}
	if h >= 360 {
		h -= 360
	}
	return h
}

func blinkHue(c vec3, lo, hi float32) float32 {
	r, g, b := c[0], c[1], c[2]
	d := hi - lo
	var h float32
	switch hi {
	case r:
		h = (g - b) / d
		if g < b {
			h += 6
		}
	case g:
		h = (b-r)/d + 2
	default:
		h = (r-g)/d + 4
	}
	return h * 60
}

// blinkHSLToSRGB is gfx::HSLToSRGB.
func blinkHSLToSRGB(h, s, l float32) vec3 {
	if s == 0 {
		return vec3{l, l, l}
	}
	f := func(n float32) float32 {
		k := float32(math.Mod(float64(n+h/30), 12))
		a := s * min(l, 1-l)
		return l - float32(a*max(-1, min(k-3, 9-k, 1)))
	}
	return vec3{f(0), f(8), f(4)}
}

// blinkHWBToSRGB is gfx::HWBToSRGB.
func blinkHWBToSRGB(h, w, b float32) vec3 {
	if w+b >= 1 {
		g := w / (w + b)
		return vec3{g, g, g}
	}
	c := blinkHSLToSRGB(h, 1, 0.5)
	for k := range c {
		c[k] += w - float32((w+b)*c[k])
	}
	return c
}
