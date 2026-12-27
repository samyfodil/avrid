package kern

// The edges of a macroblock VP8FilterLuma and VP8FilterChroma filter.
const (
	VP8Left  = 1 << iota // the left edge, against the macroblock before
	VP8Top               // the top edge, against the macroblock above
	VP8Inner             // the inner edges, every 4 pixels
)

// VP8FilterLuma runs VP8's normal loop filter (RFC 6386 section 15.3, as
// libwebp's FilterLoop26 and FilterLoop24) on the 16×16 luma macroblock
// whose top-left pixel is y[i], rows stride apart: its left edge and inner
// vertical edges, then its top edge and inner horizontal edges. Macroblock
// edges take the 6-tap filter and edge limit limit+4, inner edges the
// 4-tap filter and limit. A pixel is filtered where
// 4|p0-q0| + |p1-q1| <= 2*limit+1 and every step from p3 to q3 is at most
// ilevel; hev is the high edge variance threshold. y holds the four rows
// above the macroblock for VP8Top and the four columns left of it for
// VP8Left.
func VP8FilterLuma(y []byte, i, stride, edges, limit, ilevel, hev int) {
	if !vp8FilterInside(len(y), i, stride, 16, edges) {
		panic("kern: VP8FilterLuma outside its buffer")
	}
	if vp8FilterAsm && vp8FilterFits(limit, ilevel, hev) {
		vp8FilterY(&y[i], stride, edges, limit, ilevel, hev)
		return
	}
	vp8FilterLumaRef(y, i, stride, edges, limit, ilevel, hev)
}

// VP8FilterChroma is VP8FilterLuma for the 8×8 chroma macroblocks at u[i]
// and v[i], separate planes with the same stride, whose inner edges are
// the ones at 4.
func VP8FilterChroma(u, v []byte, i, stride, edges, limit, ilevel, hev int) {
	if !vp8FilterInside(len(u), i, stride, 8, edges) || !vp8FilterInside(len(v), i, stride, 8, edges) {
		panic("kern: VP8FilterChroma outside its buffers")
	}
	if vp8FilterAsm && vp8FilterFits(limit, ilevel, hev) {
		vp8FilterUV(&u[i], &v[i], stride, edges, limit, ilevel, hev)
		return
	}
	vp8FilterChromaRef(u, v, i, stride, edges, limit, ilevel, hev)
}

// VP8SimpleFilter runs VP8's simple loop filter (RFC 6386 section 15.2,
// as libvpx's vp8_loop_filter_simple_mbv, bv, mbh and bh) on the 16×16
// luma macroblock at y[i], edges as VP8FilterLuma takes them and in its
// order: a pixel pair across an edge is filtered where
// 4|p0-q0| + |p1-q1| <= 2*limit+1, limit+4 on macroblock edges, moving p0
// and q0 alone. y holds what VP8FilterLuma needs.
func VP8SimpleFilter(y []byte, i, stride, edges, limit int) {
	if !vp8FilterInside(len(y), i, stride, 16, edges) {
		panic("kern: VP8SimpleFilter outside its buffer")
	}
	if vp8FilterAsm && vp8FilterFits(limit, 0, 0) {
		vp8SimpleY(&y[i], stride, edges, limit)
		return
	}
	vp8SimpleRef(y, i, stride, edges, limit)
}

func vp8SimpleRef(y []byte, i, stride, edges, limit int) {
	if edges&VP8Left != 0 {
		vp8SimpleEdge(y, i, stride, 1, limit+4)
	}
	if edges&VP8Inner != 0 {
		for k := 4; k < 16; k += 4 {
			vp8SimpleEdge(y, i+k, stride, 1, limit)
		}
	}
	if edges&VP8Top != 0 {
		vp8SimpleEdge(y, i, 1, stride, limit+4)
	}
	if edges&VP8Inner != 0 {
		for k := 4; k < 16; k += 4 {
			vp8SimpleEdge(y, i+k*stride, 1, stride, limit)
		}
	}
}

// vp8SimpleEdge is the simple filter across the 16 edge pixels from index,
// iStep apart, with jStep across the edge.
func vp8SimpleEdge(pix []byte, index, iStep, jStep, limit int) {
	for n := 16; n > 0; n, index = n-1, index+iStep {
		p1, p0 := int(pix[index-2*jStep]), int(pix[index-jStep])
		q0, q1 := int(pix[index]), int(pix[index+jStep])
		if 4*lfAbs(p0-q0)+lfAbs(p1-q1) > 2*limit+1 {
			continue
		}
		a := 3*(q0-p0) + lfClamp(p1-q1, -128, 127)
		a1, a2 := lfClamp((a+4)>>3, -16, 15), lfClamp((a+3)>>3, -16, 15)
		pix[index-jStep] = lfPixel(p0 + a2)
		pix[index] = lfPixel(q0 - a1)
	}
}

func vp8FilterInside(n, i, stride, size, edges int) bool {
	if i < 0 || stride < size || stride > n || i+(size-1)*stride+size > n {
		return false
	}
	return (edges&VP8Left == 0 || i >= 4) && (edges&VP8Top == 0 || i >= 4*stride)
}

// vp8FilterFits reports whether the kernels take these thresholds: they
// compare 2|p0-q0| + |p1-q1|>>1 with limit+4 in saturating bytes, exact
// while it stays below 255.
func vp8FilterFits(limit, ilevel, hev int) bool {
	return limit >= 0 && limit <= 250 && ilevel >= 0 && ilevel <= 255 && hev >= 0 && hev <= 255
}

func vp8FilterLumaRef(y []byte, i, stride, edges, limit, ilevel, hev int) {
	if edges&VP8Left != 0 {
		vp8FilterEdge(y, 16, i, stride, 1, limit+4, ilevel, hev, false)
	}
	if edges&VP8Inner != 0 {
		for k := 4; k < 16; k += 4 {
			vp8FilterEdge(y, 16, i+k, stride, 1, limit, ilevel, hev, true)
		}
	}
	if edges&VP8Top != 0 {
		vp8FilterEdge(y, 16, i, 1, stride, limit+4, ilevel, hev, false)
	}
	if edges&VP8Inner != 0 {
		for k := 4; k < 16; k += 4 {
			vp8FilterEdge(y, 16, i+k*stride, 1, stride, limit, ilevel, hev, true)
		}
	}
}

func vp8FilterChromaRef(u, v []byte, i, stride, edges, limit, ilevel, hev int) {
	for _, p := range [2][]byte{u, v} {
		if edges&VP8Left != 0 {
			vp8FilterEdge(p, 8, i, stride, 1, limit+4, ilevel, hev, false)
		}
		if edges&VP8Inner != 0 {
			vp8FilterEdge(p, 8, i+4, stride, 1, limit, ilevel, hev, true)
		}
		if edges&VP8Top != 0 {
			vp8FilterEdge(p, 8, i, 1, stride, limit+4, ilevel, hev, false)
		}
		if edges&VP8Inner != 0 {
			vp8FilterEdge(p, 8, i+4*stride, 1, stride, limit, ilevel, hev, true)
		}
	}
}

// vp8FilterEdge filters the n pixels from index, iStep apart, across the edge
// before each, jStep across: inner edges change up to four pixels,
// macroblock edges six, and high edge variance only two.
func vp8FilterEdge(pix []byte, n, index, iStep, jStep, limit, ilevel, hev int, inner bool) {
	for ; n > 0; n, index = n-1, index+iStep {
		p3, p2 := int(pix[index-4*jStep]), int(pix[index-3*jStep])
		p1, p0 := int(pix[index-2*jStep]), int(pix[index-jStep])
		q0, q1 := int(pix[index]), int(pix[index+jStep])
		q2, q3 := int(pix[index+2*jStep]), int(pix[index+3*jStep])
		if 4*lfAbs(p0-q0)+lfAbs(p1-q1) > 2*limit+1 {
			continue
		}
		if lfAbs(p3-p2) > ilevel || lfAbs(p2-p1) > ilevel || lfAbs(p1-p0) > ilevel ||
			lfAbs(q1-q0) > ilevel || lfAbs(q2-q1) > ilevel || lfAbs(q3-q2) > ilevel {
			continue
		}
		switch {
		case lfAbs(p1-p0) > hev || lfAbs(q1-q0) > hev:
			a := 3*(q0-p0) + lfClamp(p1-q1, -128, 127)
			a1, a2 := lfClamp((a+4)>>3, -16, 15), lfClamp((a+3)>>3, -16, 15)
			pix[index-jStep] = lfPixel(p0 + a2)
			pix[index] = lfPixel(q0 - a1)
		case inner:
			a := 3 * (q0 - p0)
			a1, a2 := lfClamp((a+4)>>3, -16, 15), lfClamp((a+3)>>3, -16, 15)
			a3 := (a1 + 1) >> 1
			pix[index-2*jStep] = lfPixel(p1 + a3)
			pix[index-jStep] = lfPixel(p0 + a2)
			pix[index] = lfPixel(q0 - a1)
			pix[index+jStep] = lfPixel(q1 - a3)
		default:
			a := lfClamp(3*(q0-p0)+lfClamp(p1-q1, -128, 127), -128, 127)
			a1, a2, a3 := (27*a+63)>>7, (18*a+63)>>7, (9*a+63)>>7
			pix[index-3*jStep] = lfPixel(p2 + a3)
			pix[index-2*jStep] = lfPixel(p1 + a2)
			pix[index-jStep] = lfPixel(p0 + a1)
			pix[index] = lfPixel(q0 - a1)
			pix[index+jStep] = lfPixel(q1 - a2)
			pix[index+2*jStep] = lfPixel(q2 - a3)
		}
	}
}

func lfAbs(x int) int { return max(x, -x) }

func lfClamp(x, lo, hi int) int { return max(lo, min(x, hi)) }

func lfPixel(x int) uint8 { return uint8(max(0, min(x, 255))) }
