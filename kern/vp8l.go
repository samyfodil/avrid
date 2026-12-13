package kern

// WebP lossless (VP8L) kernels: the inverse transforms libwebp applies after
// entropy decoding, and the conversion of its ARGB words, alpha in the top
// byte, to RGBA bytes.

// VP8LToRGBA writes the ARGB words of src to dst as RGBA bytes:
// len(dst) >= 4*len(src). Unless straight, the colors of pixels whose alpha
// is below 255 are premultiplied as libwebp does, c*a*32897>>23.
func VP8LToRGBA(dst []byte, src []uint32, straight bool) {
	dst = dst[:4*len(src)]
	m := len(src) &^ 15
	for i := 0; i < m; i += chunk {
		n := min(chunk, m-i)
		if straight {
			vp8lRGBA16(&dst[4*i], &src[i], n)
		} else {
			vp8lPremul16(&dst[4*i], &src[i], n)
		}
	}
	vp8lToRGBARef(dst[4*m:], src[m:], straight)
}

// VP8LAddGreen inverts the subtract-green transform in place: it adds each
// pixel's green to its red and blue, modulo 256.
func VP8LAddGreen(pix []uint32) {
	m := len(pix) &^ 15
	for i := 0; i < m; i += chunk {
		vp8lAddGreen16(&pix[i], min(chunk, m-i))
	}
	vp8lAddGreenRef(pix[m:])
}

// VP8LUncross inverts the color transform in place on a row whose pixels
// take their color code from codes, one per 1<<bits pixels, bits >= 2. A
// code holds green-to-red in its low byte, green-to-blue in the next and
// red-to-blue in the third, signed. Each adds to a channel the product of
// the code and a channel, signed, shifted right by 5: red from green, then
// blue from green and from the new red, all modulo 256.
func VP8LUncross(row, codes []uint32, bits int) {
	codes = codes[:(len(row)+1<<bits-1)>>bits]
	m := len(row) &^ 3
	for i := 0; i < m; i += chunk {
		vp8lUncross4(&row[i], &codes[i>>bits], min(chunk, m-i), bits)
	}
	if m < len(row) {
		vp8lUncrossRef(row[m:], codes[m>>bits:], bits)
	}
}

// VP8LPredict inverts the predictor transform for a run of pixels in a row
// that share mode: it adds to each pixel of row its prediction from the one
// to its left, starting with left, and from the row above, whose top-left,
// top and top-right pixels of row[i] are up[i], up[i+1] and up[i+2]:
// len(up) >= len(row)+2. Modes 0, 14 and 15 predict opaque black, as libwebp
// treats them.
func VP8LPredict(row, up []uint32, left uint32, mode int) {
	up = up[:len(row)+2]
	for i := 0; i < len(row); i += chunk {
		n := min(chunk, len(row)-i)
		if i > 0 {
			left = row[i-1]
		}
		switch {
		case mode == 11 && !selectAsm:
			vp8lPredictRef(row[i:i+n], up[i:i+n+2], left, mode)
		case mode == 1 || mode >= 5 && mode <= 7 || mode >= 10 && mode <= 13:
			vp8lPredictLeft(&row[i], &up[i], n, mode, left)
		default:
			vp8lPredictUp(&row[i], &up[i], n, mode)
		}
	}
}

// VP8LUnindex maps palette indexes to the colors of pal for a row of
// len(dst) pixels. With bits 0 each pixel of src holds one index in its
// green, and src may be dst; else each holds 1<<bits of them, 8>>bits bits
// each, the first pixel's lowest.
func VP8LUnindex(dst, src []uint32, pal *[256]uint32, bits int) {
	src = src[:(len(dst)+1<<bits-1)>>bits]
	m := 0
	if unindexAsm && bits > 0 {
		m = len(dst) &^ 15
		for i := 0; i < m; i += chunk {
			vp8lUnindex16(&dst[i], &src[i>>bits], pal, min(chunk, m-i), bits)
		}
	}
	vp8lUnindexRef(dst[m:], src[m>>bits:], pal, bits)
}

// ── references ─────────────────────────────────────────────────────────────

func vp8lToRGBARef(dst []byte, src []uint32, straight bool) {
	for i, p := range src {
		r, g, b, a := p>>16&0xff, p>>8&0xff, p&0xff, p>>24
		if a != 255 && !straight {
			m := a * 32897
			r, g, b = r*m>>23, g*m>>23, b*m>>23
		}
		o := dst[4*i : 4*i+4]
		o[0], o[1], o[2], o[3] = byte(r), byte(g), byte(b), byte(a)
	}
}

func vp8lAddGreenRef(pix []uint32) {
	for i, p := range pix {
		g := p >> 8 & 0xff
		pix[i] = p&0xff00ff00 | (p+g<<16)&0xff0000 | (p+g)&0xff
	}
}

func vp8lUncrossRef(row, codes []uint32, bits int) {
	for x, p := range row {
		c := codes[x>>bits]
		g := p >> 8
		r := (p>>16 + colorDelta(c, g)) & 0xff
		b := (p + colorDelta(c>>8, g) + colorDelta(c>>16, r)) & 0xff
		row[x] = p&0xff00ff00 | r<<16 | b
	}
}

func colorDelta(m, c uint32) uint32 { return uint32(int32(int8(m)) * int32(int8(c)) >> 5) }

func vp8lUnindexRef(dst, src []uint32, pal *[256]uint32, bits int) {
	if bits == 0 {
		for i, p := range src[:len(dst)] {
			dst[i] = pal[p>>8&0xff]
		}
		return
	}
	bpp := uint(8 >> bits)
	var packed uint32
	for x := range dst {
		if x&(1<<bits-1) == 0 {
			packed = src[x>>bits] >> 8 & 0xff
		}
		dst[x] = pal[packed&(1<<bpp-1)]
		packed >>= bpp
	}
}

func vp8lPredictRef(row, up []uint32, left uint32, mode int) {
	L := left
	for i, p := range row {
		TL, T, TR := up[i], up[i+1], up[i+2]
		var q uint32
		switch mode {
		case 1:
			q = L
		case 2:
			q = T
		case 3:
			q = TR
		case 4:
			q = TL
		case 5:
			q = avgPx(avgPx(L, TR), T)
		case 6:
			q = avgPx(L, TL)
		case 7:
			q = avgPx(L, T)
		case 8:
			q = avgPx(TL, T)
		case 9:
			q = avgPx(T, TR)
		case 10:
			q = avgPx(avgPx(L, TL), avgPx(T, TR))
		case 11:
			q = selectPx(T, L, TL)
		case 12:
			q = clampAddFull(L, T, TL)
		case 13:
			q = clampAddHalf(avgPx(L, T), TL)
		default:
			q = 0xff000000
		}
		L = addPixels(p, q)
		row[i] = L
	}
}

// addPixels adds a and b channel by channel, modulo 256.
func addPixels(a, b uint32) uint32 {
	return ((a&0xff00ff00)+(b&0xff00ff00))&0xff00ff00 | ((a&0x00ff00ff)+(b&0x00ff00ff))&0x00ff00ff
}

// avgPx averages a and b channel by channel, rounding down.
func avgPx(a, b uint32) uint32 { return ((a^b)&0xfefefefe)>>1 + a&b }

func clampAddFull(a, b, c uint32) uint32 {
	var o uint32
	for s := 0; s < 32; s += 8 {
		x := int32(a>>s&0xff) + int32(b>>s&0xff) - int32(c>>s&0xff)
		o |= uint32(clamp255(x)) << s
	}
	return o
}

// clampAddHalf is a + (a-b)/2 by channel, clamped, the division rounding
// toward zero.
func clampAddHalf(a, b uint32) uint32 {
	var o uint32
	for s := 0; s < 32; s += 8 {
		x, y := int32(a>>s&0xff), int32(b>>s&0xff)
		o |= uint32(clamp255(x+(x-y)/2)) << s
	}
	return o
}

// selectPx picks t or l, whichever is nearer tl's prediction l+t-tl in the
// sum of channel distances, t on a tie.
func selectPx(t, l, tl uint32) uint32 {
	s := 0
	for sh := 0; sh < 32; sh += 8 {
		c := int(tl >> sh & 0xff)
		s += abs(int(l>>sh&0xff)-c) - abs(int(t>>sh&0xff)-c)
	}
	if s <= 0 {
		return t
	}
	return l
}
