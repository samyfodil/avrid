package kern

import "math"

// BlendLCD composites color (RGBA, red in the low byte) through a w×h LCD
// coverage mask onto opaque RGBA pixels, as Skia's blend_lcd16 does: each
// mask pixel is three bytes, the red, green and blue coverage, and
// scale[ch] maps a channel's coverage to its weight, 0..32. Row y starts
// at dst[y*dstStride] and mask[y*maskStride].
func BlendLCD(dst []byte, dstStride int, mask []byte, maskStride, w, h int, color uint32, scale *[3][256]uint8) {
	if w <= 0 || h <= 0 {
		return
	}
	if dstStride < 0 || maskStride < 0 || (h-1)*dstStride+4*w > len(dst) || (h-1)*maskStride+3*w > len(mask) {
		panic("kern: BlendLCD outside its buffers")
	}
	// The kernel blends pixels with no coverage too, which leaves them as
	// they are where every channel's weight for 0 is 0.
	if !lcdAsm || w > chunk || scale[0][0]|scale[1][0]|scale[2][0] != 0 {
		blendLCDRef(dst, dstStride, mask, maskStride, w, h, color, scale)
		return
	}
	// The kernel reads a row's last block whole, past the row's end; the
	// rows before full do so inside the buffers, and the rest blend their
	// last block in a copy.
	last := (w - 1) &^ (lcdBlock - 1)
	full := h
	for full > 0 && ((full-1)*maskStride+3*(last+lcdBlock) > len(mask) || (full-1)*dstStride+4*(last+lcdBlock) > len(dst)) {
		full--
	}
	rows := chunk / w
	for y := 0; y < full; y += rows {
		blendLCDRows(&dst[y*dstStride], dstStride, &mask[y*maskStride], maskStride, w, min(rows, full-y), color, scale)
	}
	for y := full; y < h; y++ {
		d, m := dst[y*dstStride:y*dstStride+4*w], mask[y*maskStride:y*maskStride+3*w]
		if last > 0 {
			blendLCDRows(&d[0], 0, &m[0], 0, last, 1, color, scale)
		}
		var db [4 * lcdBlock]byte
		var mb [3 * lcdBlock]byte
		copy(db[:], d[4*last:])
		copy(mb[:], m[3*last:])
		blendLCDRows(&db[0], 0, &mb[0], 0, w-last, 1, color, scale)
		copy(d[4*last:], db[:])
	}
}

func blendLCDRef(dst []byte, dstStride int, mask []byte, maskStride, w, h int, color uint32, scale *[3][256]uint8) {
	sr, sg, sb := int32(color&0xff), int32(color>>8&0xff), int32(color>>16&0xff)
	for y := range h {
		d := dst[y*dstStride : y*dstStride+4*w]
		m := mask[y*maskStride : y*maskStride+3*w]
		for x := range w {
			p := d[4*x : 4*x+3 : 4*x+3]
			c := m[3*x : 3*x+3 : 3*x+3]
			if c[0]|c[1]|c[2] == 0 {
				continue
			}
			mr, mg, mb := int32(scale[0][c[0]]), int32(scale[1][c[1]]), int32(scale[2][c[2]])
			r, g, b := int32(p[0]), int32(p[1]), int32(p[2])
			p[0] = byte(r + (sr-r)*mr>>5)
			p[1] = byte(g + (sg-g)*mg>>5)
			p[2] = byte(b + (sb-b)*mb>>5)
		}
	}
}

// BlendGlyph composites color (straight-alpha RGBA, red in the low byte)
// through a w×h 8-bit glyph mask onto premultiplied RGBA pixels as Skia's
// blit_mask_d32_a8 does, each coverage first mapped through gamma.
func BlendGlyph(dst []byte, dstStride int, mask []byte, maskStride, w, h int, color uint32, gamma *[256]uint8) {
	if w <= 0 || h <= 0 {
		return
	}
	if dstStride < 0 || maskStride < 0 || (h-1)*dstStride+4*w > len(dst) || (h-1)*maskStride+w > len(mask) {
		panic("kern: BlendGlyph outside its buffers")
	}
	a := color >> 24
	var s [4]uint32
	for k := range 3 {
		s[k] = mulDiv255Round(color>>(8*k)&0xff, a)
	}
	s[3] = a
	// The kernel blends pixels with no coverage too, which leaves them as
	// they are where gamma maps 0 to 0.
	if !glyphAsm || w > chunk || gamma[0] != 0 {
		blendGlyphRef(dst, dstStride, mask, maskStride, w, h, &s, gamma)
		return
	}
	// A copy with room past its end, for the kernel's 4-byte reads.
	var g [256 + 4]byte
	copy(g[:], gamma[:])
	ps := s[0] | s[1]<<8 | s[2]<<16 | s[3]<<24
	// The kernel reads a row's last block whole, past the row's end, as
	// BlendLCD's does.
	last := (w - 1) &^ (glyphBlock - 1)
	full := h
	for full > 0 && ((full-1)*maskStride+last+glyphBlock > len(mask) || (full-1)*dstStride+4*(last+glyphBlock) > len(dst)) {
		full--
	}
	rows := chunk / w
	for y := 0; y < full; y += rows {
		blendGlyphRows(&dst[y*dstStride], dstStride, &mask[y*maskStride], maskStride, w, min(rows, full-y), ps, &g)
	}
	for y := full; y < h; y++ {
		d, m := dst[y*dstStride:y*dstStride+4*w], mask[y*maskStride:y*maskStride+w]
		if last > 0 {
			blendGlyphRows(&d[0], 0, &m[0], 0, last, 1, ps, &g)
		}
		var db [4 * glyphBlock]byte
		var mb [glyphBlock]byte
		copy(db[:], d[4*last:])
		copy(mb[:], m[last:])
		blendGlyphRows(&db[0], 0, &mb[0], 0, w-last, 1, ps, &g)
		copy(d[4*last:], db[:])
	}
}

// blendGlyphRef is BlendGlyph with s, color premultiplied.
func blendGlyphRef(dst []byte, dstStride int, mask []byte, maskStride, w, h int, s *[4]uint32, gamma *[256]uint8) {
	a := s[3]
	for y := range h {
		d := dst[y*dstStride : y*dstStride+4*w]
		m := mask[y*maskStride : y*maskStride+w]
		for x, v := range m {
			if v == 0 {
				continue
			}
			aa := uint32(gamma[v])
			p := d[4*x : 4*x+4 : 4*x+4]
			if a == 0xff {
				for k := range 4 {
					p[k] = byte(s[k]*(aa+1)>>8 + uint32(p[k])*(256-aa)>>8)
				}
				continue
			}
			var l [4]uint32
			for k := range 4 {
				l[k] = s[k] * (aa + 1) >> 8
			}
			inv := 256 - l[3]
			for k := range 4 {
				p[k] = byte(l[k] + uint32(p[k])*inv>>8)
			}
		}
	}
}

// mulDiv255Round matches SkMulDiv255Round: round(a*b/255) for bytes.
func mulDiv255Round(a, b uint32) uint32 {
	p := a*b + 128
	return (p + p>>8) >> 8
}

// RestoreLayer draws premultiplied layer src over dst at opacity alpha as
// Skia restores an opacity layer: src scaled by alpha/255, rounded, then
// dst by 256 less the scaled src's alpha, cut.
func RestoreLayer(dst, src []byte, alpha uint32) {
	px := len(dst) / 4
	src = src[:4*px]
	alpha &= 0xff
	n := px &^ 3
	for i := 0; i < n; i += chunk {
		m := min(chunk, n-i)
		restore4(&dst[4*i], &src[4*i], m, alpha)
	}
	restoreRef(dst[4*n:4*px], src[4*n:], alpha)
}

func restoreRef(dst, src []byte, alpha uint32) {
	n := len(dst) &^ 3
	src = src[:n]
	for i := 0; i < n; i += 4 {
		p := src[i : i+4 : i+4]
		if p[3] == 0 {
			continue
		}
		d := dst[i : i+4 : i+4]
		inv := 256 - mulDiv255Round(uint32(p[3]), alpha)
		for k := range 4 {
			d[k] = byte(mulDiv255Round(uint32(p[k]), alpha) + uint32(d[k])*inv>>8)
		}
	}
}

// RestoreSaved draws premultiplied layer src over dst at opacity alpha as
// Skia's sprite blitter restores a saved layer: src scaled by alpha+1 and
// dst by what that leaves of 256, SkAlphaMulInv256, summed and cut.
func RestoreSaved(dst, src []byte, alpha uint32) {
	restoreBy(dst, src, alpha&0xff+1, restoreSaved4, restoreSavedRef)
}

func restoreSavedRef(dst, src []byte, scale uint32) {
	for i := 0; i < len(dst); i += 4 {
		p := src[i : i+4 : i+4]
		if p[3] == 0 {
			continue
		}
		d := dst[i : i+4 : i+4]
		prod := 0xffff - uint32(p[3])*scale
		inv := (prod + prod>>8) >> 8
		for k := range 4 {
			d[k] = byte((uint32(p[k])*scale + uint32(d[k])*inv) >> 8)
		}
	}
}

// RestoreSurface draws premultiplied layer src over dst at opacity alpha
// as Chrome's compositor draws a surface, through Skia's legacy bitmap
// shader: each channel scaled by alpha+1 and cut, then blended srcover,
// dst scaled by 255 less the scaled alpha over 255, rounded.
func RestoreSurface(dst, src []byte, alpha uint32) {
	if alpha > 0xff {
		n := len(dst) &^ 3
		restoreSurfaceRef(dst[:n], src[:n], alpha+1)
		return
	}
	restoreBy(dst, src, alpha+1, restoreSurface4, restoreSurfaceRef)
}

func restoreSurfaceRef(dst, src []byte, scale uint32) {
	for i := 0; i < len(dst); i += 4 {
		p := src[i : i+4 : i+4]
		if p[3] == 0 {
			continue
		}
		d := dst[i : i+4 : i+4]
		inv := 255 - uint32(p[3])*scale>>8
		for k := range 4 {
			d[k] = byte(uint32(p[k])*scale>>8 + div255(uint32(d[k])*inv))
		}
	}
}

// RestoreScaled draws premultiplied layer src over dst at opacity alpha
// as Skia's legacy bitmap shader draws an image it scales with a paint's
// alpha: each filtered pixel scaled by alpha+1 and cut, then blended
// srcover, dst scaled by 256 less its alpha and cut.
func RestoreScaled(dst, src []byte, alpha uint32) {
	restoreBy(dst, src, alpha&0xff+1, restoreScaled4, restoreScaledRef)
}

func restoreScaledRef(dst, src []byte, scale uint32) {
	for i := 0; i < len(dst); i += 4 {
		p := src[i : i+4 : i+4]
		if p[3] == 0 {
			continue
		}
		d := dst[i : i+4 : i+4]
		inv := 256 - uint32(p[3])*scale>>8
		for k := range 4 {
			d[k] = byte(uint32(p[k])*scale>>8 + uint32(d[k])*inv>>8)
		}
	}
}

// restoreBy runs a restore's kernel, for scale 1..256, on dst's whole
// pixels in blocks of 4, and its reference on the rest.
func restoreBy(dst, src []byte, scale uint32, kernel func(dst, src *byte, n int, scale uint32), ref func(dst, src []byte, scale uint32)) {
	px := len(dst) / 4
	src = src[:4*px]
	n := px &^ 3
	for i := 0; i < n; i += chunk {
		kernel(&dst[4*i], &src[4*i], min(chunk, n-i), scale)
	}
	ref(dst[4*n:4*px], src[4*n:], scale)
}

// BlendLCDLayer is BlendLCD into an opacity layer, as Chrome draws text
// into one keeping its LCD antialiasing: over pixels the layer already
// covers, the channels' coverage, and elsewhere, as BlendGlyph, the gray
// coverage, corrected by gamma. A mask row starts at
// the glyph's first pixel, glyphW wide, its gray coverage after the
// channels covering pixels 1..glyphW-1; dst's first pixel is the glyph's
// pixel gx0.
func BlendLCDLayer(dst []byte, dstStride int, mask []byte, maskStride, gx0, glyphW, w, h int, color uint32, scale *[3][256]uint8, gamma *[256]uint8) {
	if w <= 0 || h <= 0 {
		return
	}
	if gx0 < 0 || gx0+w > glyphW || dstStride < 0 || maskStride < lcdStride(glyphW) ||
		(h-1)*dstStride+4*w > len(dst) || (h-1)*maskStride+lcdStride(glyphW) > len(mask) {
		panic("kern: BlendLCDLayer outside its buffers")
	}
	sr, sg, sb := int32(color&0xff), int32(color>>8&0xff), int32(color>>16&0xff)
	a := color >> 24
	var s [4]uint32
	for k := range 3 {
		s[k] = mulDiv255Round(color>>(8*k)&0xff, a)
	}
	s[3] = a
	for y := range h {
		d := dst[y*dstStride : y*dstStride+4*w]
		m := mask[y*maskStride : y*maskStride+lcdStride(glyphW)]
		g := m[3*glyphW:]
		for x := range w {
			p := d[4*x : 4*x+4 : 4*x+4]
			gx := gx0 + x
			if p[3] == 255 {
				c := m[3*gx : 3*gx+3 : 3*gx+3]
				if c[0]|c[1]|c[2] == 0 {
					continue
				}
				mr, mg, mb := int32(scale[0][c[0]]), int32(scale[1][c[1]]), int32(scale[2][c[2]])
				r, gg, b := int32(p[0]), int32(p[1]), int32(p[2])
				p[0] = byte(r + (sr-r)*mr>>5)
				p[1] = byte(gg + (sg-gg)*mg>>5)
				p[2] = byte(b + (sb-b)*mb>>5)
				continue
			}
			if gx < 1 || gx >= glyphW-1 || g[gx-1] == 0 {
				continue
			}
			aa := uint32(gamma[g[gx-1]])
			if a == 0xff {
				for k := range 4 {
					p[k] = byte(s[k]*(aa+1)>>8 + uint32(p[k])*(256-aa)>>8)
				}
				continue
			}
			var l [4]uint32
			for k := range 4 {
				l[k] = s[k] * (aa + 1) >> 8
			}
			inv := 256 - l[3]
			for k := range 4 {
				p[k] = byte(l[k] + uint32(p[k])*inv>>8)
			}
		}
	}
}

// lcdStride is font.LCDStride: the length of a row of an LCD glyph mask w
// pixels wide.
func lcdStride(w int) int { return 4*w - 2 }

// LerpLCD blends premultiplied src over opaque dst through the LCD
// coverage mask, three bytes a pixel, as Skia's raster pipeline blits an
// LCD16 mask in floats on x86-64 (with fused multiply-adds): each
// channel's coverage corrected by gamma[ch] and kept to 5 bits (6 for
// green), source over, then the result lerped from dst by the channel's
// coverage, rounded to even.
func LerpLCD(dst, src, mask []byte, gamma *[3]*[256]uint8) {
	n := len(dst) / 4
	src, mask = src[:4*n], mask[:3*n]
	fma := FMA32
	for i := range n {
		m := mask[3*i : 3*i+3 : 3*i+3]
		if m[0]|m[1]|m[2] == 0 {
			continue
		}
		d := dst[4*i : 4*i+4 : 4*i+4]
		s := src[4*i : 4*i+4 : 4*i+4]
		r5, g6, b5 := uint32(gamma[0][m[0]]>>3), uint32(gamma[1][m[1]]>>2), uint32(gamma[2][m[2]]>>3)
		cov := [3]float32{float32(r5) * (1.0 / 31), float32(g6) * (1.0 / 63), float32(b5) * (1.0 / 31)}
		inv := 1 - float32(float32(s[3])*(1.0/255))
		for k := range 3 {
			dv := float32(float32(d[k]) * (1.0 / 255))
			v := fma(dv, inv, float32(s[k])*(1.0/255))
			d[k] = byte(math.RoundToEven(float64(float32(fma(v-dv, cov[k], dv) * 255))))
		}
	}
}

// LCDScale sets s[i] to the weight 0..32 that BlendLCD blends with for
// corrected coverage t[i] and alpha a, in 1..256: t[i] cut to 5 bits,
// scaled to 0..32, then by a/256.
func LCDScale(s, t *[256]uint8, a uint32) {
	if a > 256 {
		panic("kern: LCDScale alpha past 256")
	}
	if lcdScaleAsm {
		lcdScale256(s, t, a)
		return
	}
	lcdScaleRef(s, t, a)
}

func lcdScaleRef(s, t *[256]uint8, a uint32) {
	for i, v := range t {
		m := uint32(v >> 3)
		m += m >> 4
		s[i] = uint8(m * a >> 8)
	}
}
