package kern

// BlitMask lays color (straight alpha, r in the low byte) through the 8-bit
// coverage mask over the RGBA pixels dst as Skia's legacy blitters draw a
// path in it: the color premultiplied and rounded, scaled by coverage+1
// and laid over the pixel scaled by 256 less its alpha, as blitAntiH
// does, or, where two, if not nil, marks a pixel blitAntiH2 drew, as that
// does. len(dst) == 4*len(mask), and len(two) == len(mask) if not nil.
func BlitMask(dst, mask, two []byte, color uint32) {
	dst = dst[:4*len(mask)]
	pm, mode := premul(color), blitMode(two, color)
	if mode != 0 {
		two = two[:len(mask)]
	}
	n := len(mask) &^ 3
	for i := 0; i < n; i += chunk {
		m := min(chunk, n-i)
		var t *byte
		if mode != 0 {
			t = &two[i]
		}
		blit4(&dst[4*i], &mask[i], t, m, pm, mode)
	}
	if t := len(mask) - n; t > 0 {
		var px [16]byte
		var mk, tw [4]byte
		copy(px[:], dst[4*n:])
		copy(mk[:], mask[n:])
		if mode != 0 {
			copy(tw[:], two[n:])
		}
		blit4(&px[0], &mk[0], &tw[0], 4, pm, mode)
		copy(dst[4*n:], px[:4*t])
	}
}

// BlitSpan lays color (straight alpha) over every RGBA pixel of dst as
// Skia's legacy blitters fill a span: the color premultiplied and rounded,
// over each pixel scaled by 256 less its alpha. len(dst) is a multiple of
// 4.
func BlitSpan(dst []byte, color uint32) {
	if color>>24 == 0 {
		return
	}
	pm := premul(color)
	px := len(dst) / 4
	n := px &^ 3
	for i := 0; i < n; i += chunk {
		span4(&dst[4*i], min(chunk, n-i), pm)
	}
	spanRef(dst[4*n:4*px], pm)
}

// blitMode is blitRef's mode for color, two marking the pixels
// blitAntiH2 drew if not nil: Skia's blitter for black draws them as the
// others.
func blitMode(two []byte, color uint32) uint32 {
	switch {
	case two == nil || color == 0xff000000:
		return 0
	case color>>24 == 0xff:
		return 1
	}
	return 2
}

// premul is color premultiplied by its alpha as SkPreMultiplyARGB rounds
// it, its alpha kept.
func premul(color uint32) uint32 {
	a := color >> 24
	pm := a << 24
	for k := range 3 {
		pm |= mulDiv255Round(color>>(8*k)&0xff, a) << (8 * k)
	}
	return pm
}

// blitRef is the exact definition blit4 implements, for premultiplied
// color pm: mode 0 blends each pixel as blitAntiH does, 1 and 2 those two
// marks as blitAntiH2 does for an opaque color and a translucent one.
func blitRef(dst, mask, two []byte, pm, mode uint32) {
	ca := pm >> 24
	for i, m := range mask {
		d := dst[4*i : 4*i+4 : 4*i+4]
		s := uint32(m) + 1
		switch {
		case mode == 0 || two[i] == 0:
			inv := 256 - ca*s>>8
			for k := range 4 {
				d[k] = uint8((pm>>(8*k)&0xff)*s>>8 + uint32(d[k])*inv>>8)
			}
		case mode == 1:
			s = uint32(m) + uint32(m)>>7
			for k := range 4 {
				d[k] = uint8(((pm>>(8*k)&0xff)*s + uint32(d[k])*(256-s)) >> 8)
			}
		default:
			prod := 0xffff - ca*s
			ds := (prod + prod>>8) >> 8
			for k := range 4 {
				d[k] = uint8(((pm>>(8*k)&0xff)*s + uint32(d[k])*ds) >> 8)
			}
		}
	}
}

func spanRef(dst []byte, pm uint32) {
	inv := 256 - pm>>24
	for i := 0; i+4 <= len(dst); i += 4 {
		d := dst[i : i+4 : i+4]
		for k := range 4 {
			d[k] = uint8(pm>>(8*k)&0xff + uint32(d[k])*inv>>8)
		}
	}
}
