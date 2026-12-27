package kern

// The H.264 motion compensation kernels work on 8-bit planes, a block of
// w×h samples at a time: w and h are 2, 4, 8 or 16. Each names the
// FFmpeg function whose result it gives (libavcodec/h264qpel_template.c,
// h264chroma_template.c, h264dsp_template.c). dst must not overlap the
// blocks read, but H264Avg's, H264Weight's and H264Biweight's may be one
// of them.

// mcInside reports whether a w×h block at b[o:], rows stride apart, and
// reach samples before and after each row and rows before and after it,
// lies inside b.
func mcInside(n, o, stride, w, h, before, after, above, below int) bool {
	if w <= 0 || h <= 0 || w > 16 || h > 16 || stride < 0 {
		return false
	}
	first := o - above*stride - before
	last := o + (h-1+below)*stride + w + after
	return first >= 0 && last <= n
}

func mcSize(w, h int) bool {
	return (w == 2 || w == 4 || w == 8 || w == 16) && (h == 2 || h == 4 || h == 8 || h == 16)
}

// H264LumaH writes the horizontal half samples of H.264's luma
// interpolation (b of 8.4.2.2.1, put_h264_qpel_h_lowpass): for each
// sample of the w×h block at dst[do:], rows ds apart,
// clip((E - 5F + 20G + 20H - 5I + J + 16) >> 5) of the six samples of src
// from two left of the same position at src[so:], rows ss apart, to three
// right of it.
func H264LumaH(dst []byte, do, ds int, src []byte, so, ss, w, h int) {
	if !mcSize(w, h) || !mcInside(len(dst), do, ds, w, h, 0, 0, 0, 0) || !mcInside(len(src), so, ss, w, h, 2, 3, 0, 0) {
		panic("kern: H264LumaH outside its buffers")
	}
	if h264MCAsm() && w >= 4 {
		h264LumaH(&dst[do], ds, &src[so], ss, w, h)
		return
	}
	h264LumaHRef(dst, do, ds, src, so, ss, w, h)
}

// H264LumaV is H264LumaH down the columns (h of 8.4.2.2.1,
// put_h264_qpel_v_lowpass), reading two rows above the block and three
// below it.
func H264LumaV(dst []byte, do, ds int, src []byte, so, ss, w, h int) {
	if !mcSize(w, h) || !mcInside(len(dst), do, ds, w, h, 0, 0, 0, 0) || !mcInside(len(src), so, ss, w, h, 0, 0, 2, 3) {
		panic("kern: H264LumaV outside its buffers")
	}
	if h264MCAsm() && w >= 4 {
		h264LumaV(&dst[do], ds, &src[so], ss, w, h)
		return
	}
	h264LumaVRef(dst, do, ds, src, so, ss, w, h)
}

// H264LumaHV writes the centre half samples (j of 8.4.2.2.1,
// put_h264_qpel_hv_lowpass): the 6-tap filter across, unrounded, of the
// rows from two above the block to three below it, then down those
// sums, clip((sum + 512) >> 10).
func H264LumaHV(dst []byte, do, ds int, src []byte, so, ss, w, h int) {
	if !mcSize(w, h) || !mcInside(len(dst), do, ds, w, h, 0, 0, 0, 0) || !mcInside(len(src), so, ss, w, h, 2, 3, 2, 3) {
		panic("kern: H264LumaHV outside its buffers")
	}
	if h264MCAsm() && w >= 4 {
		h264LumaHV(&dst[do], ds, &src[so], ss, w, h)
		return
	}
	h264LumaHVRef(dst, do, ds, src, so, ss, w, h)
}

// H264Avg writes (a + b + 1) >> 1 of the w×h blocks at a[ao:] and b[bo:]
// to the one at dst[do:] (avg_pixels, pixels_l2). dst may be a or b.
func H264Avg(dst []byte, do, ds int, a []byte, ao, as int, b []byte, bo, bs, w, h int) {
	if !mcSize(w, h) || !mcInside(len(dst), do, ds, w, h, 0, 0, 0, 0) || !mcInside(len(a), ao, as, w, h, 0, 0, 0, 0) || !mcInside(len(b), bo, bs, w, h, 0, 0, 0, 0) {
		panic("kern: H264Avg outside its buffers")
	}
	if h264MCAsm() && w >= 4 {
		h264Avg(&dst[do], ds, &a[ao], as, &b[bo], bs, w, h)
		return
	}
	h264AvgRef(dst, do, ds, a, ao, as, b, bo, bs, w, h)
}

// H264ChromaMC writes the bilinear chroma interpolation at eighth-sample
// offset (fx, fy) (8.4.2.2.2, put_h264_chroma_mc):
// ((8-fx)(8-fy)A + fx(8-fy)B + (8-fx)fy C + fx fy D + 32) >> 6 of the
// sample of src at the same position, A, the one right of it, B, below
// it, C, and right of that, D. It reads a column and a row past the
// block.
func H264ChromaMC(dst []byte, do, ds int, src []byte, so, ss, w, h, fx, fy int) {
	if !mcSize(w, h) || fx < 0 || fx > 7 || fy < 0 || fy > 7 || !mcInside(len(dst), do, ds, w, h, 0, 0, 0, 0) || !mcInside(len(src), so, ss, w, h, 0, 1, 0, 1) {
		panic("kern: H264ChromaMC outside its buffers")
	}
	if h264MCAsm() {
		abcd := (8-fx)*(8-fy) | fx*(8-fy)<<8 | (8-fx)*fy<<16 | fx*fy<<24
		h264ChromaMC(&dst[do], ds, &src[so], ss, w, h, abcd)
		return
	}
	h264ChromaMCRef(dst, do, ds, src, so, ss, w, h, fx, fy)
}

// H264Weight weights the w×h prediction at p[po:] into dst (8.4.2.3.2,
// weight_h264_pixels): clip(((p*wt + 2^(denom-1)) >> denom) + o), or
// clip(p*wt + o) for denom 0. denom is at most 7, wt and o in [-128, 127].
func H264Weight(dst []byte, do, ds int, p []byte, po, ps, w, h, denom, wt, o int) {
	if !mcSize(w, h) || denom < 0 || denom > 7 || !mcInside(len(dst), do, ds, w, h, 0, 0, 0, 0) || !mcInside(len(p), po, ps, w, h, 0, 0, 0, 0) {
		panic("kern: H264Weight outside its buffers")
	}
	if h264MCAsm() && w >= 4 && wt >= -128 && wt <= 128 && o >= -128 && o <= 127 {
		h264Weight(&dst[do], ds, &p[po], ps, w, h, wt, 1<<denom>>1, denom, o)
		return
	}
	h264WeightRef(dst, do, ds, p, po, ps, w, h, denom, int32(wt), int32(o))
}

// H264Biweight weights the two predictions at a[ao:] and b[bo:] into dst
// (8.4.2.3.2, biweight_h264_pixels):
// clip(((a*w0 + b*w1 + 2^denom) >> (denom+1)) + o). denom is at most 7,
// w0 and w1 in [-128, 128], o in [-128, 127].
func H264Biweight(dst []byte, do, ds int, a []byte, ao, as int, b []byte, bo, bs, w, h, denom, w0, w1, o int) {
	if !mcSize(w, h) || denom < 0 || denom > 7 || !mcInside(len(dst), do, ds, w, h, 0, 0, 0, 0) || !mcInside(len(a), ao, as, w, h, 0, 0, 0, 0) || !mcInside(len(b), bo, bs, w, h, 0, 0, 0, 0) {
		panic("kern: H264Biweight outside its buffers")
	}
	if h264MCAsm() && w >= 4 && w0 >= -128 && w0 <= 128 && w1 >= -128 && w1 <= 128 && o >= -128 && o <= 127 {
		h264Biweight(&dst[do], ds, &a[ao], as, &b[bo], bs, w, h, w0, w1, denom, o)
		return
	}
	h264BiweightRef(dst, do, ds, a, ao, as, b, bo, bs, w, h, denom, int32(w0), int32(w1), int32(o))
}

func clip8(v int32) byte {
	if uint32(v) > 255 {
		if v < 0 {
			return 0
		}
		return 255
	}
	return byte(v)
}

func h264LumaHRef(dst []byte, do, ds int, src []byte, so, ss, w, h int) {
	for y := range h {
		s := src[so+y*ss-2 : so+y*ss+w+3]
		d := dst[do+y*ds : do+y*ds+w]
		for x := range d {
			v := int32(s[x]) + int32(s[x+5]) - 5*(int32(s[x+1])+int32(s[x+4])) + 20*(int32(s[x+2])+int32(s[x+3]))
			d[x] = clip8((v + 16) >> 5)
		}
	}
}

func h264LumaVRef(dst []byte, do, ds int, src []byte, so, ss, w, h int) {
	for y := range h {
		o := so + y*ss
		r0, r1, r2 := src[o-2*ss:o-2*ss+w], src[o-ss:o-ss+w], src[o:o+w]
		r3, r4, r5 := src[o+ss:o+ss+w], src[o+2*ss:o+2*ss+w], src[o+3*ss:o+3*ss+w]
		d := dst[do+y*ds : do+y*ds+w]
		for x := range d {
			v := int32(r0[x]) + int32(r5[x]) - 5*(int32(r1[x])+int32(r4[x])) + 20*(int32(r2[x])+int32(r3[x]))
			d[x] = clip8((v + 16) >> 5)
		}
	}
}

func h264LumaHVRef(dst []byte, do, ds int, src []byte, so, ss, w, h int) {
	var t [21 * 16]int32
	for y := range h + 5 {
		s := src[so+(y-2)*ss-2 : so+(y-2)*ss+w+3]
		r := t[y*16 : y*16+w]
		for x := range r {
			r[x] = int32(s[x]) + int32(s[x+5]) - 5*(int32(s[x+1])+int32(s[x+4])) + 20*(int32(s[x+2])+int32(s[x+3]))
		}
	}
	for y := range h {
		d := dst[do+y*ds : do+y*ds+w]
		r := t[y*16:]
		for x := range d {
			v := r[x] + r[x+80] - 5*(r[x+16]+r[x+64]) + 20*(r[x+32]+r[x+48])
			d[x] = clip8((v + 512) >> 10)
		}
	}
}

func h264AvgRef(dst []byte, do, ds int, a []byte, ao, as int, b []byte, bo, bs, w, h int) {
	for y := range h {
		d := dst[do+y*ds : do+y*ds+w]
		p, q := a[ao+y*as:ao+y*as+w], b[bo+y*bs:bo+y*bs+w]
		for x := range d {
			d[x] = byte((uint16(p[x]) + uint16(q[x]) + 1) >> 1)
		}
	}
}

func h264ChromaMCRef(dst []byte, do, ds int, src []byte, so, ss, w, h, fx, fy int) {
	a := int32((8 - fx) * (8 - fy))
	b := int32(fx * (8 - fy))
	c := int32((8 - fx) * fy)
	e := int32(fx * fy)
	for y := range h {
		r0 := src[so+y*ss : so+y*ss+w+1]
		r1 := src[so+(y+1)*ss : so+(y+1)*ss+w+1]
		d := dst[do+y*ds : do+y*ds+w]
		for x := range d {
			d[x] = byte((a*int32(r0[x]) + b*int32(r0[x+1]) + c*int32(r1[x]) + e*int32(r1[x+1]) + 32) >> 6)
		}
	}
}

func h264WeightRef(dst []byte, do, ds int, p []byte, po, ps, w, h, denom int, wt, o int32) {
	round := int32(0)
	if denom >= 1 {
		round = 1 << (denom - 1)
	}
	for y := range h {
		d := dst[do+y*ds : do+y*ds+w]
		s := p[po+y*ps : po+y*ps+w]
		for x := range d {
			d[x] = clip8((int32(s[x])*wt+round)>>denom + o)
		}
	}
}

func h264BiweightRef(dst []byte, do, ds int, a []byte, ao, as int, b []byte, bo, bs, w, h, denom int, w0, w1, o int32) {
	for y := range h {
		d := dst[do+y*ds : do+y*ds+w]
		p, q := a[ao+y*as:ao+y*as+w], b[bo+y*bs:bo+y*bs+w]
		for x := range d {
			d[x] = clip8((int32(p[x])*w0+int32(q[x])*w1+int32(1)<<denom)>>(denom+1) + o)
		}
	}
}
