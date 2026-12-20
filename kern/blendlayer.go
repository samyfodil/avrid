package kern

import "math"

// The blend modes BlendLayer takes, in the order of CSS's <blend-mode>
// keywords, then plus-lighter.
const (
	BlendNormal uint8 = iota
	BlendMultiply
	BlendScreen
	BlendOverlay
	BlendDarken
	BlendLighten
	BlendColorDodge
	BlendColorBurn
	BlendHardLight
	BlendSoftLight
	BlendDifference
	BlendExclusion
	BlendHue
	BlendSaturation
	BlendColor
	BlendLuminosity
	BlendPlusLighter
)

// BlendLayer draws the premultiplied pixels of a layer, src, onto dst in
// blend mode mode with opacity alpha, as Skia's raster pipeline sprite
// blitter restores a layer saved with that mode and alpha: in 8 bits for
// the modes its lowp pipeline has, with its x86 division by 255, and in
// floats for color-dodge, color-burn, soft-light and the non-separable
// modes. len(dst) == len(src), a multiple of 4.
func BlendLayer(dst, src []byte, mode uint8, alpha float32) {
	if mode == BlendNormal || mode > BlendPlusLighter {
		mode = 0
	}
	switch mode {
	case BlendColorDodge, BlendColorBurn, BlendSoftLight, BlendHue, BlendSaturation, BlendColor, BlendLuminosity:
		blendLayerHighp(dst, src, mode, alpha)
	default:
		blendLayerLowp(dst, src, mode, alpha)
	}
}

// lowpDiv255 is lowp's division by 255 on x86, never more than 1 off;
// div255 is the exact one.
func lowpDiv255(v uint32) uint32 { return (v + 255) >> 8 }

func blendLayerLowp(dst, src []byte, mode uint8, alpha float32) {
	c := uint32(float32(alpha*255) + 0.5)
	n := min(len(dst), len(src)) &^ 3
	for i := 0; i < n; i += 4 {
		s := [4]uint32{uint32(src[i]), uint32(src[i+1]), uint32(src[i+2]), uint32(src[i+3])}
		if alpha != 1 {
			for k := range s {
				s[k] = lowpDiv255(s[k] * c)
			}
		}
		d := [4]uint32{uint32(dst[i]), uint32(dst[i+1]), uint32(dst[i+2]), uint32(dst[i+3])}
		sa, da := s[3], d[3]
		var o [4]uint32
		switch mode {
		case BlendMultiply:
			for k := range o {
				o[k] = lowpDiv255(s[k]*(255-da) + d[k]*(255-sa) + s[k]*d[k])
			}
		case BlendScreen:
			for k := range o {
				o[k] = s[k] + d[k] - div255(s[k]*d[k])
			}
		case BlendPlusLighter:
			for k := range o {
				o[k] = min(s[k]+d[k], 255)
			}
		case BlendNormal:
			for k := range o {
				o[k] = s[k] + lowpDiv255(d[k]*(255-sa))
			}
		default:
			for k := range 3 {
				cs, cd := s[k], d[k]
				switch mode {
				case BlendDarken:
					o[k] = cs + cd - lowpDiv255(max(cs*da, cd*sa))
				case BlendLighten:
					o[k] = cs + cd - lowpDiv255(min(cs*da, cd*sa))
				case BlendDifference:
					o[k] = cs + cd - 2*lowpDiv255(min(cs*da, cd*sa))
				case BlendExclusion:
					o[k] = cs + cd - 2*lowpDiv255(cs*cd)
				case BlendHardLight, BlendOverlay:
					v := cs*(255-da) + cd*(255-sa)
					if mode == BlendHardLight && 2*cs <= sa || mode == BlendOverlay && 2*cd <= da {
						v += 2 * cs * cd
					} else {
						v += sa*da - 2*(sa-cs)*(da-cd)
					}
					o[k] = lowpDiv255(v & 0xffff)
				}
			}
			o[3] = sa + lowpDiv255(da*(255-sa))
		}
		for k := range o {
			dst[i+k] = byte(o[k])
		}
	}
}

// BlendLayerHighp is BlendLayer in Skia's highp pipeline for every mode,
// as it draws an image with a blend mode.
func BlendLayerHighp(dst, src []byte, mode uint8, alpha float32) {
	if mode > BlendLuminosity {
		mode = 0
	}
	blendLayerHighp(dst, src, mode, alpha)
}

func blendLayerHighp(dst, src []byte, mode uint8, alpha float32) {
	const inv = float32(1.0 / 255)
	n := min(len(dst), len(src)) &^ 3
	for i := 0; i < n; i += 4 {
		var s, d [4]float32
		for k := range 4 {
			s[k], d[k] = float32(src[i+k])*inv, float32(dst[i+k])*inv
			if alpha != 1 {
				s[k] = float32(s[k] * alpha)
			}
		}
		o := blendHighp(mode, s, d)
		for k := range o {
			dst[i+k] = byte(math.RoundToEven(float64(min(max(float32(o[k]*255), 0), 255))))
		}
	}
}

// blendF is Skia's highp blend stage for mode, on premultiplied colors,
// with its mad() fused as Chrome's AVX2 build fuses it and every other
// product rounded.
func blendF(mode uint8, s, d [4]float32) [4]float32 {
	sa, da := s[3], d[3]
	var o [4]float32
	switch mode {
	case BlendHue, BlendSaturation, BlendColor, BlendLuminosity:
		return nonSeparable(mode, s, d)
	}
	for k := range 3 {
		cs, cd := s[k], d[k]
		a, b := float32(cs*(1-da)), float32(cd*(1-sa))
		switch mode {
		case BlendColorDodge:
			switch {
			case cd == 0:
				o[k] = a
			case cs == sa:
				o[k] = cs + b
			default:
				o[k] = float32(sa*min(da, float32(float32(cd*sa)*RcpFast(sa-cs)))) + a + b
			}
		case BlendColorBurn:
			switch {
			case cd == da:
				o[k] = cd + a
			case cs == 0:
				o[k] = b
			default:
				o[k] = float32(sa*(da-min(da, float32(float32((da-cd)*sa)*RcpFast(cs))))) + a + b
			}
		case BlendSoftLight:
			var m float32
			if da > 0 {
				m = cd / da
			}
			s2, m4 := cs+cs, (m+m)+(m+m)
			darkSrc := float32(cd * (sa + float32((s2-sa)*(1-m))))
			darkDst := float32(float32(float32(m4*m4)+m4)*(m-1)) + float32(7*m)
			liteDst := float32(math.Sqrt(float64(m))) - m
			x := liteDst
			if (cd+cd)+(cd+cd) <= da {
				x = darkDst
			}
			liteSrc := float32(cd*sa) + float32(float32(da*(s2-sa))*x)
			if s2 <= sa {
				o[k] = a + b + darkSrc
			} else {
				o[k] = a + b + liteSrc
			}
		}
	}
	o[3] = FMA32(da, 1-sa, sa)
	return o
}

func lum(c [3]float32) float32 { return FMA32(c[0], 0.30, FMA32(c[1], 0.59, float32(c[2]*0.11))) }

func setSat(c *[3]float32, s float32) {
	mn, mx := min(c[0], c[1], c[2]), max(c[0], c[1], c[2])
	if sat := mx - mn; sat == 0 {
		s = 0
	} else {
		s = float32(s * RcpFast(sat))
	}
	for k := range c {
		c[k] = float32((c[k] - mn) * s)
	}
}

func setLum(c *[3]float32, l float32) {
	diff := l - lum(*c)
	for k := range c {
		c[k] += diff
	}
}

func clipColor(c *[3]float32, a float32) {
	mn, mx, l := min(c[0], c[1], c[2]), max(c[0], c[1], c[2]), lum(*c)
	mnScale, mxScale := float32(l*RcpFast(l-mn)), float32((a-l)*RcpFast(mx-l))
	low, high := mn < 0 && l != mn, mx > a && l != mx
	for k := range c {
		if low {
			c[k] = FMA32(mnScale, c[k]-l, l)
		}
		if high {
			c[k] = FMA32(mxScale, c[k]-l, l)
		}
		c[k] = max(c[k], 0)
	}
}

func nonSeparable(mode uint8, s, d [4]float32) [4]float32 {
	sa, da := s[3], d[3]
	sc, dc := [3]float32{s[0], s[1], s[2]}, [3]float32{d[0], d[1], d[2]}
	scale := func(c [3]float32, f float32) [3]float32 {
		return [3]float32{float32(c[0] * f), float32(c[1] * f), float32(c[2] * f)}
	}
	var b [3]float32
	switch mode {
	case BlendHue:
		b = scale(sc, sa)
		setSat(&b, float32((max(dc[0], dc[1], dc[2])-min(dc[0], dc[1], dc[2]))*sa))
		setLum(&b, float32(lum(dc)*sa))
	case BlendSaturation:
		b = scale(dc, sa)
		setSat(&b, float32((max(sc[0], sc[1], sc[2])-min(sc[0], sc[1], sc[2]))*da))
		setLum(&b, float32(lum(dc)*sa))
	case BlendColor:
		b = scale(sc, da)
		setLum(&b, float32(lum(dc)*sa))
	default:
		b = scale(dc, sa)
		setLum(&b, float32(lum(sc)*da))
	}
	clipColor(&b, float32(sa*da))
	var o [4]float32
	for k := range 3 {
		o[k] = FMA32(s[k], 1-da, FMA32(d[k], 1-sa, b[k]))
	}
	o[3] = sa + FMA32(-sa, da, da)
	return o
}

// BlendOverF draws premultiplied color s over pixel p in blend mode, as
// Skia's highp raster pipeline blends a shader's color, and lerps the
// result from p by coverage k, rounding to bytes.
func BlendOverF(p []byte, s [4]float32, mode uint8, k float32) {
	var d [4]float32
	for i := range d {
		d[i] = float32(p[i]) * (1.0 / 255)
	}
	o := blendHighp(mode, s, d)
	for i, v := range o {
		if k != 1 {
			v = FMA32(v-d[i], k, d[i])
		}
		p[i] = byte(unorm(v))
	}
}

// blendHighp is Skia's highp blend stage for any mode but plus-lighter.
func blendHighp(mode uint8, s, d [4]float32) [4]float32 {
	sa, da := s[3], d[3]
	var o [4]float32
	switch mode {
	case BlendMultiply:
		for k := range o {
			o[k] = float32(float32(s[k]*(1-da))+float32(d[k]*(1-sa))) + float32(s[k]*d[k])
		}
		return o
	case BlendScreen:
		for k := range o {
			o[k] = FMA32(-s[k], d[k], s[k]+d[k])
		}
		return o
	case BlendDarken, BlendLighten, BlendDifference, BlendExclusion, BlendHardLight, BlendOverlay:
	case BlendNormal:
		for k := range o {
			o[k] = FMA32(d[k], 1-sa, s[k])
		}
		return o
	default:
		return blendF(mode, s, d)
	}
	for k := range 3 {
		cs, cd := s[k], d[k]
		sd := float32(cs * cd)
		switch mode {
		case BlendDarken:
			o[k] = (cs + cd) - max(float32(cs*da), float32(cd*sa))
		case BlendLighten:
			o[k] = (cs + cd) - min(float32(cs*da), float32(cd*sa))
		case BlendDifference:
			m := min(float32(cs*da), float32(cd*sa))
			o[k] = (cs + cd) - (m + m)
		case BlendExclusion:
			o[k] = (cs + cd) - (sd + sd)
		default:
			v := sd + sd
			if mode == BlendHardLight && cs+cs > sa || mode == BlendOverlay && cd+cd > da {
				m := float32((da - cd) * (sa - cs))
				v = float32(sa*da) - (m + m)
			}
			o[k] = float32(float32(cs*(1-da))+float32(cd*(1-sa))) + v
		}
	}
	o[3] = FMA32(da, 1-sa, sa)
	return o
}
