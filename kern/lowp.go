package kern

import "math"

// LowpCoord is coordinate c in 16.16, moved half a pixel up, as Skia's
// lowp bilerp_clamp_8888 stage takes it: the pixel it falls in and its
// fraction there in Q15, from -1.
func LowpCoord(c float32) (int, int16) {
	qc := int32(math.Floor(float64(float32(65536*c)+0.5))) - 32768
	return int(qc >> 16), int16(qc ^ 0x8000)
}

func mulhrs(a, b int16) int16 { return int16((int32(a)*int32(b) + 1<<14) >> 15) }

// LowpLerpX is that stage's lerp of channel values l and r by fraction t
// (see LowpCoord), in 9.7 fixed point.
func LowpLerpX(l, r uint16, t int16) uint16 {
	return (uint16(mulhrs(t, int16((int32(r)-int32(l))<<7))) + (r+l)<<7 + 1) >> 1
}

// LowpLerpY is that stage's lerp of LowpLerpX's results top and bot by
// fraction t, back to 8 bits.
func LowpLerpY(top, bot uint16, t int16) uint16 {
	return (uint16(mulhrs(t, int16(int32(bot)-int32(top)))) + bot + top + 0x80) >> 8
}

// BlendMaskLowp composites color (straight-alpha RGBA, r in the low byte)
// through an 8-bit mask onto RGBA pixels as Skia's lowp raster pipeline
// does, each product divided by 256 after adding 255: an opaque color,
// whose source-over Skia draws as source, lerped to by the coverage; any
// other premultiplied in floats and rounded to bytes, scaled by the
// coverage, then laid over the pixel. len(dst) == 4*len(mask).
func BlendMaskLowp(dst, mask []byte, color uint32) {
	dst = dst[:4*len(mask)]
	a := float32(color>>24) * (1.0 / 255)
	var s [4]uint32
	for k := range 3 {
		s[k] = uint32(float32(float32(float32(color>>(8*k)&0xff)*(1.0/255))*a*255) + 0.5)
	}
	s[3] = uint32(float32(a*255) + 0.5)
	blendMaskLowp(dst, mask, &s)
}

// BlendMaskLowpPremul is BlendMaskLowp for a color Skia has already
// premultiplied and rounded to bytes, p, each channel no more than its
// alpha.
func BlendMaskLowpPremul(dst, mask []byte, p uint32) {
	s := [4]uint32{p & 0xff, p >> 8 & 0xff, p >> 16 & 0xff, p >> 24}
	blendMaskLowp(dst[:4*len(mask)], mask, &s)
}

func blendMaskLowp(dst, mask []byte, s *[4]uint32) {
	// A color channel no more than the alpha keeps every sum within 16
	// bits and every result a byte.
	if lowpAsm && max(s[0], s[1], s[2]) <= s[3] {
		ps := s[0] | s[1]<<8 | s[2]<<16 | s[3]<<24
		for len(mask) >= lowpBlock {
			n := min(chunk, len(mask)) &^ (lowpBlock - 1)
			blendLowp(&dst[0], &mask[0], n, ps)
			dst, mask = dst[4*n:], mask[n:]
		}
	}
	blendMaskLowpRef(dst, mask, s)
}

// blendMaskLowpRef is BlendMaskLowp for the color premultiplied and
// rounded, s.
func blendMaskLowpRef(dst, mask []byte, s *[4]uint32) {
	for i, m := range mask {
		if m == 0 {
			continue
		}
		p := dst[4*i : 4*i+4 : 4*i+4]
		c := uint32(m)
		if s[3] == 255 {
			for k := range 4 {
				p[k] = byte((uint32(p[k])*(255-c) + s[k]*c + 255) >> 8)
			}
			continue
		}
		var t [4]uint32
		for k := range 4 {
			t[k] = (s[k]*c + 255) >> 8
		}
		inv := 255 - t[3]
		for k := range 4 {
			p[k] = byte(t[k] + (uint32(p[k])*inv+255)>>8)
		}
	}
}
