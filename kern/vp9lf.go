package kern

// VP9LoopFilter filters n samples, 8 or 16, along an edge of an 8-bit
// plane as vpx_lpf_horizontal_4_c, _8_c and _16_c and their vertical
// forms do for kind 4, 8 and 16: s[o] is the first sample past the edge
// (q0), across steps over the edge (1 for a vertical one, the stride for
// a horizontal one) and along steps along it. lim, mblim and hev are the
// edge's limits, thresh and the high edge variance threshold. The
// kernels work on the 8 samples at a time through scratch.
func VP9LoopFilter(s []byte, o, across, along, n, kind, lim, mblim, hev int, scratch *[256]byte) {
	if n != 8 && n != 16 || kind != 4 && kind != 8 && kind != 16 || across <= 0 || along <= 0 {
		panic("kern: VP9LoopFilter arguments")
	}
	thr := uint64(lim) | uint64(mblim)<<16 | uint64(hev)<<32
	reach := 4
	if kind == 16 {
		reach = 8
	}
	if vp9LFAsm() && lim|mblim|hev < 1<<15 && vp9LFInside(len(s), o, across, along, n, 8) {
		for i := 0; i < n; i += 8 {
			vp9LF(&s[o+i*along], across, along, kind, thr, &scratch[0])
		}
		return
	}
	if !vp9LFInside(len(s), o, across, along, n, reach) {
		panic("kern: VP9LoopFilter outside its buffer")
	}
	vp9LoopFilterRef(s, o, across, along, n, kind, lim, mblim, hev)
}

// vp9LFInside reports whether the reach samples on each side of n samples
// along an edge at s[o:] lie inside s.
func vp9LFInside(size, o, across, along, n, reach int) bool {
	first := o - reach*across
	last := o + (n-1)*along + (reach-1)*across
	return first >= 0 && last < size
}

// VP9LoopFilter16 is VP9LoopFilter on samples of bd bits, 8, 10 or 12, as
// vpx_highbd_lpf_horizontal_4_c and the rest do: lim, mblim and hev are
// the 8-bit limits, which it scales.
func VP9LoopFilter16(s []uint16, o, across, along, n, kind, lim, mblim, hev, bd int, scratch *[512]byte) {
	if n != 8 && n != 16 || kind != 4 && kind != 8 && kind != 16 || across <= 0 || along <= 0 || bd != 8 && bd != 10 && bd != 12 {
		panic("kern: VP9LoopFilter16 arguments")
	}
	shift := bd - 8
	thr := uint64(lim<<shift) | uint64(mblim<<shift)<<16 | uint64(hev<<shift)<<32
	reach := 4
	if kind == 16 {
		reach = 8
	}
	if vp9LFAsm() && lim|mblim|hev < 1<<10 && vp9LFInside(len(s), o, across, along, n, 8) {
		for i := 0; i < n; i += 8 {
			vp9LF16(&s[o+i*along], across, along, kind, thr, &scratch[0], bd)
		}
		return
	}
	if !vp9LFInside(len(s), o, across, along, n, reach) {
		panic("kern: VP9LoopFilter16 outside its buffer")
	}
	vp9LoopFilterRefT(s, o, across, along, n, kind, lim, mblim, hev, bd)
}

func vp9LoopFilterRef(s []byte, o, across, along, n, kind, lim, mblim, hev int) {
	vp9LoopFilterRefT(s, o, across, along, n, kind, lim, mblim, hev, 8)
}

// vp9LoopFilterRefT filters samples of bd bits as vpx_highbd_lpf_*_c do:
// the limits, the flatness threshold and the signed range of filter4
// scale with bd.
func vp9LoopFilterRefT[T byte | uint16](s []T, o, across, along, n, kind, lim, mblim, hev, bd int) {
	shift := bd - 8
	lim, mblim, hev = lim<<shift, mblim<<shift, hev<<shift
	one, half := 1<<shift, 128<<shift
	for range n {
		var v [16]int
		for k := range 16 {
			if k >= 4 && k < 12 || kind == 16 {
				v[k] = int(s[o+(k-8)*across])
			}
		}
		p3, p2, p1, p0 := v[4], v[5], v[6], v[7]
		q0, q1, q2, q3 := v[8], v[9], v[10], v[11]
		mask := abs(p3-p2) <= lim && abs(p2-p1) <= lim && abs(p1-p0) <= lim &&
			abs(q1-q0) <= lim && abs(q2-q1) <= lim && abs(q3-q2) <= lim &&
			abs(p0-q0)*2+abs(p1-q1)/2 <= mblim
		flat := kind != 4 && vp9Flat(&v, 1, 3, one)
		switch {
		case !mask:
		case flat && kind == 16 && vp9Flat(&v, 4, 7, one):
			// Each output is the rounded mean of a 15-tap window, the
			// edge samples repeated past the end, with the centre sample
			// counted twice (filter16).
			w := 7 * v[0]
			for j := 1; j <= 8; j++ {
				w += v[j]
			}
			for i := 1; i < 15; i++ {
				s[o+(i-8)*across] = T((w + v[i] + 8) >> 4)
				w += v[min(i+8, 15)] - v[max(i-7, 0)]
			}
		case flat:
			s[o-3*across] = T((p3 + p3 + p3 + 2*p2 + p1 + p0 + q0 + 4) >> 3)
			s[o-2*across] = T((p3 + p3 + p2 + 2*p1 + p0 + q0 + q1 + 4) >> 3)
			s[o-across] = T((p3 + p2 + p1 + 2*p0 + q0 + q1 + q2 + 4) >> 3)
			s[o] = T((p2 + p1 + p0 + 2*q0 + q1 + q2 + q3 + 4) >> 3)
			s[o+across] = T((p1 + p0 + q0 + 2*q1 + q2 + q3 + q3 + 4) >> 3)
			s[o+2*across] = T((p0 + q0 + q1 + 2*q2 + q3 + q3 + q3 + 4) >> 3)
		default:
			// filter4, in libvpx's signed_char_clamp (signed_char_clamp_high)
			// range.
			c := func(v int) int { return min(max(v, -half), half-1) }
			isHev := abs(p1-p0) > hev || abs(q1-q0) > hev
			f := 0
			if isHev {
				f = c(p1 - q1)
			}
			f = c(f + 3*(q0-p0))
			f1, f2 := c(f+4)>>3, c(f+3)>>3
			s[o] = T(c(q0-half-f1) + half)
			s[o-across] = T(c(p0-half+f2) + half)
			if !isHev {
				f = (f1 + 1) >> 1
				s[o+across] = T(c(q1-half-f) + half)
				s[o-2*across] = T(c(p1-half+f) + half)
			}
		}
		o += along
	}
}

// vp9Flat is flat_mask4 for from 1 to 3, flat_mask5's outer half for 4
// to 7: whether the samples that far from the edge are within one of p0
// and q0.
func vp9Flat(v *[16]int, from, to, one int) bool {
	for k := from; k <= to; k++ {
		if abs(v[7-k]-v[7]) > one || abs(v[8+k]-v[8]) > one {
			return false
		}
	}
	return true
}
