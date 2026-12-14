package style

import "github.com/samyfodil/avrid/css"

// colorMix reads the arguments of color-mix(): "in" an interpolation
// method, then two colors, each with an optional percentage before or
// after it. The colors are mixed in that space with premultiplied alpha,
// as Blink's Color::FromColorMix mixes them, the percentages scaled to sum
// to 100% and, summing to less, scaling the alpha.
func (l *lengths) colorMix(r *reader) (uint32, bool) {
	if !r.keyword("in") {
		return 0, false
	}
	space, hue, ok := interpolationMethod(r)
	if !ok || !r.comma() {
		return 0, false
	}
	c1, a1, p1, ok := l.mixArg(r)
	if !ok || !r.comma() {
		return 0, false
	}
	c2, a2, p2, ok := l.mixArg(r)
	if !ok || !r.done() {
		return 0, false
	}
	switch {
	case p1 < 0 && p2 < 0:
		p1, p2 = 50, 50
	case p1 < 0:
		p1 = 100 - p2
	case p2 < 0:
		p2 = 100 - p1
	}
	sum := p1 + p2
	if sum == 0 {
		return 0, false
	}
	scale := min(sum/100, 1)
	t := float32(p2 / sum)
	rgb, a, src := mixColors(space, hue, c1, a1, c2, a2, t, scale)
	l.exact = exactColor{src: src}
	l.keep(float64(rgb[0])*255, float64(rgb[1])*255, float64(rgb[2])*255, float64(a))
	// Rounded in float, as Skia makes the alpha a byte.
	ab := uint32(max(0, min(255, float32(a*255)+0.5)))
	return rgba(toByte(float64(rgb[0])*255), toByte(float64(rgb[1])*255), toByte(float64(rgb[2])*255), 0) | ab<<24, true
}

// mixColors mixes c1, of alpha a1, and c2, of alpha a2, in space with
// premultiplied alpha, t of the way to c2, the alpha then scaled by
// scale, as Blink's Color::FromColorMix mixes them: the sRGB components,
// the alpha and the color as Blink keeps it.
func mixColors(space, hue uint8, c1 srcColor, a1 float32, c2 srcColor, a2 float32, t float32, scale float64) (vec3, float32, srcColor) {
	v1, none1 := toMixSpace(c1, space)
	v2, none2 := toMixSpace(c2, space)
	h := -1
	switch space {
	case SpaceLch, SpaceOklch:
		h = 2
	case SpaceHSL, SpaceHWB:
		h = 0
	}
	if h >= 0 {
		switch {
		case none1 && none2:
			v1[h], v2[h] = 0, 0
		case none1:
			v1[h] = v2[h]
		case none2:
			v2[h] = v1[h]
		}
		d := v2[h] - v1[h]
		switch hue {
		case HueShorter:
			if d > 180 {
				v1[h] += 360
			} else if d < -180 {
				v2[h] += 360
			}
		case HueLonger:
			if 0 < d && d < 180 {
				v1[h] += 360
			} else if -180 < d && d <= 0 {
				v2[h] += 360
			}
		case HueIncreasing:
			if d < 0 {
				v2[h] += 360
			}
		case HueDecreasing:
			if d > 0 {
				v1[h] += 360
			}
		}
	}
	a := float32(a1*(1-t)) + float32(a2*t)
	var out vec3
	for i := range out {
		if i == h {
			out[i] = float32(v1[i]*(1-t)) + float32(v2[i]*t)
			continue
		}
		out[i] = float32(v1[i]*a1*(1-t)) + float32(v2[i]*a2*t)
		if a != 0 {
			out[i] /= a
		}
	}
	if h >= 0 {
		out[h] = unitDegrees(out[h])
	}
	a *= float32(scale)

	var src srcColor
	var rgb vec3
	switch space {
	case SpaceSRGB:
		rgb = out
	case SpaceHSL:
		rr, gg, bb := hslToRGB(float64(out[0]), float64(out[1])/100, float64(out[2])/100)
		rgb = vec3{float32(rr), float32(gg), float32(bb)}
	case SpaceHWB:
		rr, gg, bb := hwbToRGB(float64(out[0]), float64(out[1])/100, float64(out[2])/100)
		rgb = vec3{float32(rr), float32(gg), float32(bb)}
	default:
		src = srcColor{space, out}
		rgb = src.toSRGB()
	}
	if src.space == 0 {
		src = srcColor{spaceModernSRGB, rgb}
	}
	return rgb, a, src
}

// mixArg reads a color of color-mix() and its percentage, -1 if it has
// none, with its color as Blink keeps it and its alpha.
func (l *lengths) mixArg(r *reader) (srcColor, float32, float64, bool) {
	pct, ok := mixPct(l, r)
	if !ok {
		return srcColor{}, 0, 0, false
	}
	src, a, ok := l.colorOperand(r)
	if !ok {
		return srcColor{}, 0, 0, false
	}
	if pct < 0 {
		if pct, ok = mixPct(l, r); !ok {
			return srcColor{}, 0, 0, false
		}
	}
	return src, a, pct, true
}

// colorOperand reads a color that a function of colors takes, with its
// color as Blink keeps it and its alpha.
func (l *lengths) colorOperand(r *reader) (srcColor, float32, bool) {
	l.exact = exactColor{}
	c, current, ok := l.color(r)
	if !ok || current && !l.hasCurrent {
		return srcColor{}, 0, false
	}
	if current {
		c = l.current
	}
	ex := l.exact
	src := srcColor{SpaceSRGB, vec3{float32(float64(c&0xff) / 255), float32(float64(c>>8&0xff) / 255), float32(float64(c>>16&0xff) / 255)}}
	a := float32(float64(c>>24) / 255)
	switch {
	case ex.src.space != 0:
		src, a = ex.src, float32(ex.v[3]/255)
	case ex.set:
		src.p, a = vec3{float32(ex.v[0] / 255), float32(ex.v[1] / 255), float32(ex.v[2] / 255)}, float32(ex.v[3]/255)
	}
	return src, a, true
}

// mixPct reads a percentage from 0 to 100, if one is next: -1 if not.
func mixPct(l *lengths, r *reader) (float64, bool) {
	t := r.peek()
	if t == nil || t.Kind != css.Percentage && t.Kind != css.Function {
		return -1, true
	}
	save := r.i
	v, pct, ok := l.length(r)
	if !ok || !pct {
		r.i = save
		return -1, true
	}
	if v < 0 || v > 100 {
		return 0, false
	}
	return float64(v), true
}

// toMixSpace is color s's components in space, and whether its hue there
// is powerless, as an achromatic color's is.
func toMixSpace(s srcColor, space uint8) (vec3, bool) {
	switch space {
	case SpaceSRGB:
		return s.toSRGB(), false
	case SpaceSRGBLinear, SpaceDisplayP3, SpaceA98RGB, SpaceProPhotoRGB, SpaceRec2020, SpaceXYZD50, SpaceXYZD65:
		if s.space == space {
			return s.p, false
		}
		return xyzD50ToRGB(space, s.toXYZD50()), false
	case SpaceLab, SpaceLch:
		lab := s.p
		switch s.space {
		case SpaceLch:
			lab = lchToLab(s.p[0], s.p[1], s.p[2])
		case SpaceLab:
		default:
			lab = xyzD50ToLab(s.toXYZD50())
		}
		if space == SpaceLab {
			return lab, false
		}
		if s.space == SpaceLch {
			return s.p, s.p[1] == 0
		}
		lch := labToLch(lab[0], lab[1], lab[2])
		lch[2] = unitDegrees(lch[2])
		return lch, abs32(lch[1]) < achromatic
	case SpaceOklab, SpaceOklch:
		lab := s.p
		switch s.space {
		case SpaceOklch:
			lab = lchToLab(s.p[0], s.p[1], s.p[2])
		case SpaceOklab:
		default:
			lab = xyzD50ToOklab(s.toXYZD50())
		}
		if space == SpaceOklab {
			return lab, false
		}
		if s.space == SpaceOklch {
			return s.p, s.p[1] == 0
		}
		lch := labToLch(lab[0], lab[1], lab[2])
		lch[2] = unitDegrees(lch[2])
		return lch, abs32(lch[1]) < achromatic
	}
	c := s.toSRGB()
	mx, mn := max(c[0], c[1], c[2]), min(c[0], c[1], c[2])
	var hue, sat float32
	light := (mn + mx) / 2
	d := mx - mn
	if d != 0 {
		if light != 0 && light != 1 {
			sat = (mx - light) / min(light, 1-light)
		}
		switch mx {
		case c[0]:
			hue = (c[1] - c[2]) / d
			if c[1] < c[2] {
				hue += 6
			}
		case c[1]:
			hue = (c[2]-c[0])/d + 2
		default:
			hue = (c[0]-c[1])/d + 4
		}
		hue *= 60
	}
	if space == SpaceHWB {
		if hue >= 360 {
			hue -= 360
		}
		return vec3{hue, mn * 100, (1 - mx) * 100}, d == 0
	}
	// A color far out of gamut can come to a negative saturation, which
	// Blink turns around the hue.
	if sat < 0 {
		hue, sat = hue+180, -sat
	}
	if hue >= 360 {
		hue -= 360
	}
	return vec3{hue, sat * 100, light * 100}, sat == 0
}

// achromatic is the chroma below which the hue of a color converted to
// Lch or Oklch is powerless, as Blink has it; a color given in the space
// has a powerless hue only at no chroma.
const achromatic = 0.02
