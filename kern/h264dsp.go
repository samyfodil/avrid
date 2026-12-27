package kern

// H264IDCT4Add adds the inverse 4×4 transform of H.264 (8.5.12) of the
// coefficients c, in raster order, to the 8-bit block at dst[o:], rows
// stride apart, clipping: rows first, then columns, with (x + 32) >> 6,
// as FFmpeg's ff_h264_idct_add. Coefficients are those a conforming
// stream gives, within 16 bits.
func H264IDCT4Add(dst []byte, o, stride int, c *[16]int32) {
	if !mcInside(len(dst), o, stride, 4, 4, 0, 0, 0, 0) {
		panic("kern: H264IDCT4Add outside its buffer")
	}
	if h264DSPAsm() && stride >= 4 {
		h264IDCT4(&dst[o], stride, c)
		return
	}
	h264IDCT4AddRef(dst, o, stride, c)
}

// H264IDCT8Add is H264IDCT4Add for the 8×8 transform (8.5.13,
// ff_h264_idct8_add).
func H264IDCT8Add(dst []byte, o, stride int, c *[64]int32) {
	if !mcInside(len(dst), o, stride, 8, 8, 0, 0, 0, 0) {
		panic("kern: H264IDCT8Add outside its buffer")
	}
	if h264DSPAsm() && stride >= 8 {
		h264IDCT8(&dst[o], stride, c)
		return
	}
	h264IDCT8AddRef(dst, o, stride, c)
}

func h264IDCT4AddRef(dst []byte, o, stride int, c *[16]int32) {
	var t [16]int32
	for i := range 4 {
		d0, d1, d2, d3 := c[i*4], c[i*4+1], c[i*4+2], c[i*4+3]
		e, f := d0+d2, d0-d2
		g, h := d1>>1-d3, d1+d3>>1
		t[i*4], t[i*4+1], t[i*4+2], t[i*4+3] = e+h, f+g, f-g, e-h
	}
	for i := range 4 {
		d0, d1, d2, d3 := t[i], t[4+i], t[8+i], t[12+i]
		e, f := d0+d2, d0-d2
		g, h := d1>>1-d3, d1+d3>>1
		p := dst[o+i:]
		p[0] = clip8(int32(p[0]) + (e+h+32)>>6)
		p[stride] = clip8(int32(p[stride]) + (f+g+32)>>6)
		p[2*stride] = clip8(int32(p[2*stride]) + (f-g+32)>>6)
		p[3*stride] = clip8(int32(p[3*stride]) + (e-h+32)>>6)
	}
}

func idct8Row(d *[8]int32) {
	e0 := d[0] + d[4]
	e1 := -d[3] + d[5] - d[7] - d[7]>>1
	e2 := d[0] - d[4]
	e3 := d[1] + d[7] - d[3] - d[3]>>1
	e4 := d[2]>>1 - d[6]
	e5 := -d[1] + d[7] + d[5] + d[5]>>1
	e6 := d[2] + d[6]>>1
	e7 := d[3] + d[5] + d[1] + d[1]>>1
	f0 := e0 + e6
	f1 := e1 + e7>>2
	f2 := e2 + e4
	f3 := e3 + e5>>2
	f4 := e2 - e4
	f5 := e3>>2 - e5
	f6 := e0 - e6
	f7 := e7 - e1>>2
	d[0], d[1], d[2], d[3] = f0+f7, f2+f5, f4+f3, f6+f1
	d[4], d[5], d[6], d[7] = f6-f1, f4-f3, f2-f5, f0-f7
}

func h264IDCT8AddRef(dst []byte, o, stride int, c *[64]int32) {
	var t [64]int32
	var row [8]int32
	for i := range 8 {
		copy(row[:], c[i*8:i*8+8])
		idct8Row(&row)
		copy(t[i*8:], row[:])
	}
	for i := range 8 {
		for k := range 8 {
			row[k] = t[k*8+i]
		}
		idct8Row(&row)
		for k := range 8 {
			p := &dst[o+k*stride+i]
			*p = clip8(int32(*p) + (row[k]+32)>>6)
		}
	}
}

// deblockInside reports whether an edge of lines lines at p[o:], xs
// across it and ys along it, with reach samples on either side, lies
// inside p.
func deblockInside(n, o, xs, ys, lines, reach int) bool {
	if xs <= 0 || ys <= 0 || lines <= 0 || lines > 16 {
		return false
	}
	return o-reach*xs >= 0 && o+(lines-1)*ys+(reach-1)*xs < n
}

// deblockAsm reports whether the kernels take alpha and beta, which they
// compare in 16 bits: as int32, both positive, and then clamped to 256,
// past every difference of two samples.
func deblockAsm(alpha, beta int) (a, b int, ok bool) {
	a32, b32 := int32(alpha), int32(beta)
	if !h264DSPAsm() || a32 <= 0 || b32 <= 0 {
		return 0, 0, false
	}
	return int(min(a32, 256)), int(min(b32, 256)), true
}

// H264LumaEdge runs H.264's normal luma deblocking filter (8.7.2.3 for
// bS < 4, h264_loop_filter_luma) on 16 lines of an 8-bit edge at p[o:],
// the first sample after the edge, xs apart across it and ys along it:
// line k takes tc0[k/4], none where that is negative. A line is filtered
// where |p0-q0| < alpha, |p1-p0| < beta and |q1-q0| < beta; p1 and q1
// move too where |p2-p0| and |q2-q0| are under beta.
func H264LumaEdge(p []byte, o, xs, ys, alpha, beta int, tc0 *[4]int8) {
	if !deblockInside(len(p), o, xs, ys, 16, 3) {
		panic("kern: H264LumaEdge outside its buffer")
	}
	if a, b, ok := deblockAsm(alpha, beta); ok {
		if ys == 1 && xs >= 16 {
			h264DeblockLumaH(&p[o], xs, a, b, tc0)
			return
		}
		if xs == 1 && ys >= 8 && deblockInside(len(p), o, 1, ys, 16, 4) {
			h264DeblockLumaV(&p[o], ys, a, b, tc0)
			return
		}
	}
	h264LumaEdgeRef(p, o, xs, ys, int32(alpha), int32(beta), tc0)
}

// H264LumaEdgeIntra runs the strong luma filter (bS 4,
// h264_loop_filter_luma_intra) on lines lines of an edge.
func H264LumaEdgeIntra(p []byte, o, xs, ys, lines, alpha, beta int) {
	if !deblockInside(len(p), o, xs, ys, lines, 4) {
		panic("kern: H264LumaEdgeIntra outside its buffer")
	}
	if a, b, ok := deblockAsm(alpha, beta); ok && lines == 16 {
		a2 := int(min(int32(alpha)>>2+2, 256))
		if ys == 1 && xs >= 16 {
			h264DeblockLumaIntraH(&p[o], xs, a, b, a2)
			return
		}
		if xs == 1 && ys >= 8 {
			h264DeblockLumaIntraV(&p[o], ys, a, b, a2)
			return
		}
	}
	h264LumaEdgeIntraRef(p, o, xs, ys, lines, int32(alpha), int32(beta))
}

// H264ChromaEdge runs the chroma filter for bS < 4
// (h264_loop_filter_chroma) on 4n lines of an edge, line k taking
// tc0[k/n] + 1, none where tc0[k/n] is negative.
func H264ChromaEdge(p []byte, o, xs, ys, n, alpha, beta int, tc0 *[4]int8) {
	if n < 1 || n > 4 || !deblockInside(len(p), o, xs, ys, 4*n, 2) {
		panic("kern: H264ChromaEdge outside its buffer")
	}
	if a, b, ok := deblockAsm(alpha, beta); ok && n == 2 {
		if ys == 1 && xs >= 8 {
			h264DeblockChromaH(&p[o], xs, a, b, tc0)
			return
		}
		if xs == 1 && ys >= 4 {
			h264DeblockChromaV(&p[o], ys, a, b, tc0)
			return
		}
	}
	h264ChromaEdgeRef(p, o, xs, ys, n, int32(alpha), int32(beta), tc0)
}

// H264ChromaEdgeIntra runs the chroma filter for bS 4
// (h264_loop_filter_chroma_intra) on lines lines of an edge.
func H264ChromaEdgeIntra(p []byte, o, xs, ys, lines, alpha, beta int) {
	if !deblockInside(len(p), o, xs, ys, lines, 2) {
		panic("kern: H264ChromaEdgeIntra outside its buffer")
	}
	if a, b, ok := deblockAsm(alpha, beta); ok && lines == 8 {
		if ys == 1 && xs >= 8 {
			h264DeblockChromaIntraH(&p[o], xs, a, b)
			return
		}
		if xs == 1 && ys >= 4 {
			h264DeblockChromaIntraV(&p[o], ys, a, b)
			return
		}
	}
	h264ChromaEdgeIntraRef(p, o, xs, ys, lines, int32(alpha), int32(beta))
}

func iabs32(v int32) int32 {
	if v < 0 {
		return -v
	}
	return v
}

func clamp32(v, lo, hi int32) int32 { return min(max(v, lo), hi) }

func h264LumaEdgeRef(p []byte, o, xs, ys int, alpha, beta int32, tc0 *[4]int8) {
	for k := range 16 {
		tco := int32(tc0[k>>2])
		if tco < 0 {
			continue
		}
		q := o + k*ys
		p0, p1, p2 := int32(p[q-xs]), int32(p[q-2*xs]), int32(p[q-3*xs])
		q0, q1, q2 := int32(p[q]), int32(p[q+xs]), int32(p[q+2*xs])
		if iabs32(p0-q0) >= alpha || iabs32(p1-p0) >= beta || iabs32(q1-q0) >= beta {
			continue
		}
		tc := tco
		if iabs32(p2-p0) < beta {
			if tco != 0 {
				p[q-2*xs] = byte(p1 + clamp32((p2+(p0+q0+1)>>1)>>1-p1, -tco, tco))
			}
			tc++
		}
		if iabs32(q2-q0) < beta {
			if tco != 0 {
				p[q+xs] = byte(q1 + clamp32((q2+(p0+q0+1)>>1)>>1-q1, -tco, tco))
			}
			tc++
		}
		delta := clamp32(((q0-p0)*4+(p1-q1)+4)>>3, -tc, tc)
		p[q-xs] = clip8(p0 + delta)
		p[q] = clip8(q0 - delta)
	}
}

func h264LumaEdgeIntraRef(p []byte, o, xs, ys, lines int, alpha, beta int32) {
	for k := range lines {
		q := o + k*ys
		p0, p1, p2 := int32(p[q-xs]), int32(p[q-2*xs]), int32(p[q-3*xs])
		q0, q1, q2 := int32(p[q]), int32(p[q+xs]), int32(p[q+2*xs])
		if iabs32(p0-q0) >= alpha || iabs32(p1-p0) >= beta || iabs32(q1-q0) >= beta {
			continue
		}
		if iabs32(p0-q0) < alpha>>2+2 {
			if iabs32(p2-p0) < beta {
				p3 := int32(p[q-4*xs])
				p[q-xs] = byte((p2 + 2*p1 + 2*p0 + 2*q0 + q1 + 4) >> 3)
				p[q-2*xs] = byte((p2 + p1 + p0 + q0 + 2) >> 2)
				p[q-3*xs] = byte((2*p3 + 3*p2 + p1 + p0 + q0 + 4) >> 3)
			} else {
				p[q-xs] = byte((2*p1 + p0 + q1 + 2) >> 2)
			}
			if iabs32(q2-q0) < beta {
				q3 := int32(p[q+3*xs])
				p[q] = byte((p1 + 2*p0 + 2*q0 + 2*q1 + q2 + 4) >> 3)
				p[q+xs] = byte((p0 + q0 + q1 + q2 + 2) >> 2)
				p[q+2*xs] = byte((2*q3 + 3*q2 + q1 + q0 + p0 + 4) >> 3)
			} else {
				p[q] = byte((2*q1 + q0 + p1 + 2) >> 2)
			}
		} else {
			p[q-xs] = byte((2*p1 + p0 + q1 + 2) >> 2)
			p[q] = byte((2*q1 + q0 + p1 + 2) >> 2)
		}
	}
}

func h264ChromaEdgeRef(p []byte, o, xs, ys, n int, alpha, beta int32, tc0 *[4]int8) {
	for k := range 4 * n {
		t := int32(tc0[k/n])
		if t < 0 {
			continue
		}
		tc := t + 1
		q := o + k*ys
		p0, p1 := int32(p[q-xs]), int32(p[q-2*xs])
		q0, q1 := int32(p[q]), int32(p[q+xs])
		if iabs32(p0-q0) < alpha && iabs32(p1-p0) < beta && iabs32(q1-q0) < beta {
			delta := clamp32(((q0-p0)*4+(p1-q1)+4)>>3, -tc, tc)
			p[q-xs] = clip8(p0 + delta)
			p[q] = clip8(q0 - delta)
		}
	}
}

func h264ChromaEdgeIntraRef(p []byte, o, xs, ys, lines int, alpha, beta int32) {
	for k := range lines {
		q := o + k*ys
		p0, p1 := int32(p[q-xs]), int32(p[q-2*xs])
		q0, q1 := int32(p[q]), int32(p[q+xs])
		if iabs32(p0-q0) < alpha && iabs32(p1-p0) < beta && iabs32(q1-q0) < beta {
			p[q-xs] = byte((2*p1 + p0 + q1 + 2) >> 2)
			p[q] = byte((2*q1 + q0 + p1 + 2) >> 2)
		}
	}
}
