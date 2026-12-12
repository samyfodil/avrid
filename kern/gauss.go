package kern

import "math"

// gaussScratch holds GaussLines' running sums, by lane, and the zero
// samples past a line's end and the outputs before its first.
type gaussScratch struct {
	s0, s1, s2 [32]uint32
	zero, sink [32]byte
}

// GaussMax bounds the box sizes Skia's GaussPass blurs with; larger ones
// it blurs with a TentPass, which three box passes stand in for.
const GaussMax = 255

// BlurBox is the box size of a blur of standard deviation sigma, at most
// one less than the largest box the kernels take, as the last box of an
// even size is a pixel wider.
func BlurBox(sigma float32) int {
	return int(min(math.Floor(float64(sigma)*3*math.Sqrt(2*math.Pi)/4+0.5), MaxBox-1))
}

// GaussBoxes are the three boxes, left and right reach, of a blur of box
// size d: an odd size is centered three times; an even one is centered on
// the pixel's left edge, then its right, then once more a pixel wider.
func GaussBoxes(d int) [3][2]int {
	if d%2 == 0 {
		return [3][2]int{{d / 2, d/2 - 1}, {d/2 - 1, d / 2}, {d / 2, d / 2}}
	}
	return [3][2]int{{d / 2, d / 2}, {d / 2, d / 2}, {d / 2, d / 2}}
}

// GaussParams are GaussLines' border, factor and half for box size d.
func GaussParams(d int) (border int, factor uint64, half uint32) {
	div := d * d * d
	border = 3 * ((d - 1) / 2)
	if d%2 == 0 {
		div += d * d
		border = 3*(d/2) - 1
	}
	return border, uint64(math.Round(1 / float64(div) * (1 << 32))), uint32(div+1) >> 1
}

// GaussLines blurs the n samples of each of the l adjacent byte lanes of
// src, step apart, into dst, those beyond its ends being 0, by a box of
// size d three times over: three running sums, the third starting at half
// and its result scaled by factor, the 32-bit reciprocal of the kernel's
// total, and taken border samples late. ring is scratch of at least
// 3*d*l values. Each lane is blurred on its own.
func GaussLines(dst, src []byte, n, step, l, d, border int, factor uint64, half uint32, ring []uint32) {
	p := d - 1
	q := p + 1 - d%2
	if gaussAsm && l%4 == 0 && l <= 32 && factor < 1<<32 && n > 0 {
		_ = src[(n-1)*step+l-1]
		_ = dst[(n-1)*step+l-1]
		k := 0
		if gaussBlockAsm && l >= 16 {
			r := ring[:(2*p+q)*16]
			for ; k+16 <= l; k += 16 {
				clear(r)
				gaussBlock16(&dst[k], &src[k], step, 4, n, border, &r[0], 64*p, 64*q, half, uint32(factor))
			}
		}
		if k < l {
			r := ring[:(2*p+q)*(l-k)]
			clear(r)
			var sc gaussScratch
			for i := range l - k {
				sc.s2[i] = half
			}
			gaussLines4(&dst[k], &src[k], n, step, l-k, border, &r[0], 4*p*(l-k), 4*q*(l-k), &sc, uint32(factor))
		}
		return
	}
	ring = ring[:(2*p+q)*l]
	clear(ring)
	var sc gaussScratch
	for k := range l {
		sc.s2[k] = half
	}
	gaussLinesRef(dst, src, n, step, l, p, q, border, factor, ring, &sc)
}

// GaussRows blurs h rows of n RGBA pixels, row i at i*stride of src and
// dst, along the rows: GaussLines with 4 lanes, 4 apart, on each. ring
// must hold 48*d words.
func GaussRows(dst, src []byte, stride, h, n, d, border int, factor uint64, half uint32, ring []uint32) {
	y := 0
	if gaussBlockAsm && factor < 1<<32 && n > 0 && h >= 4 {
		p := d - 1
		q := p + 1 - d%2
		r := ring[:(2*p+q)*16]
		for ; y+4 <= h; y += 4 {
			_ = src[(y+3)*stride+4*n-1]
			_ = dst[(y+3)*stride+4*n-1]
			clear(r)
			gaussBlock16(&dst[y*stride], &src[y*stride], 4, stride, n, border, &r[0], 64*p, 64*q, half, uint32(factor))
		}
	}
	for ; y < h; y++ {
		GaussLines(dst[y*stride:], src[y*stride:], n, 4, 4, d, border, factor, half, ring)
	}
}

func gaussLinesRef(dst, src []byte, n, step, l, p, q, border int, factor uint64, ring []uint32, sc *gaussScratch) {
	b0, b1, b2 := ring[:p*l], ring[p*l:2*p*l], ring[2*p*l:]
	var c0, c2 int
	for j := range n + border {
		in, out := sc.zero[:l], sc.sink[:l]
		if j < n {
			in = src[j*step : j*step+l]
		}
		if i := j - border; i >= 0 {
			out = dst[i*step : i*step+l]
		}
		r0, r1, r2 := b0[c0*l:c0*l+l], b1[c0*l:c0*l+l], b2[c2*l:c2*l+l]
		s0, s1, s2 := sc.s0[:l], sc.s1[:l], sc.s2[:l]
		for k, v := range in {
			lead := uint32(v)
			a0 := s0[k] + lead
			a1 := s1[k] + a0
			a2 := s2[k] + a1
			out[k] = byte(uint64(a2) * factor >> 32)
			s2[k] = a2 - r2[k]
			r2[k] = a1
			s1[k] = a1 - r1[k]
			r1[k] = a0
			s0[k] = a0 - r0[k]
			r0[k] = lead
		}
		if c2++; c2 == q {
			c2 = 0
		}
		if c0++; c0 == p {
			c0 = 0
		}
	}
}
