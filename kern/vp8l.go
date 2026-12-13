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
