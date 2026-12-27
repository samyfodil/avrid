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

func vp9LoopFilterRef(s []byte, o, across, along, n, kind, lim, mblim, hev int) {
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
		flat := kind != 4 && vp9Flat(&v, 1, 3)
		switch {
		case !mask:
		case flat && kind == 16 && vp9Flat(&v, 4, 7):
			// Each output is the rounded mean of a 15-tap window, the
			// edge samples repeated past the end, with the centre sample
			// counted twice (filter16).
			w := 7 * v[0]
			for j := 1; j <= 8; j++ {
				w += v[j]
			}
			for i := 1; i < 15; i++ {
				s[o+(i-8)*across] = byte((w + v[i] + 8) >> 4)
				w += v[min(i+8, 15)] - v[max(i-7, 0)]
			}
		case flat:
			s[o-3*across] = byte((p3 + p3 + p3 + 2*p2 + p1 + p0 + q0 + 4) >> 3)
			s[o-2*across] = byte((p3 + p3 + p2 + 2*p1 + p0 + q0 + q1 + 4) >> 3)
			s[o-across] = byte((p3 + p2 + p1 + 2*p0 + q0 + q1 + q2 + 4) >> 3)
			s[o] = byte((p2 + p1 + p0 + 2*q0 + q1 + q2 + q3 + 4) >> 3)
			s[o+across] = byte((p1 + p0 + q0 + 2*q1 + q2 + q3 + q3 + 4) >> 3)
			s[o+2*across] = byte((p0 + q0 + q1 + 2*q2 + q3 + q3 + q3 + 4) >> 3)
		default:
			// filter4, in the signed bytes of libvpx's signed_char_clamp.
			c := func(v int) int { return min(max(v, -128), 127) }
			isHev := abs(p1-p0) > hev || abs(q1-q0) > hev
			f := 0
			if isHev {
				f = c(p1 - q1)
			}
			f = c(f + 3*(q0-p0))
			f1, f2 := c(f+4)>>3, c(f+3)>>3
			s[o] = byte(c(q0-128-f1) + 128)
			s[o-across] = byte(c(p0-128+f2) + 128)
			if !isHev {
				f = (f1 + 1) >> 1
				s[o+across] = byte(c(q1-128-f) + 128)
				s[o-2*across] = byte(c(p1-128+f) + 128)
			}
		}
		o += along
	}
}

// vp9Flat is flat_mask4 for from 1 to 3, flat_mask5's outer half for 4
// to 7: whether the samples that far from the edge are within 1 of p0
// and q0.
func vp9Flat(v *[16]int, from, to int) bool {
	for k := from; k <= to; k++ {
		if abs(v[7-k]-v[7]) > 1 || abs(v[8+k]-v[8]) > 1 {
			return false
		}
	}
	return true
}
