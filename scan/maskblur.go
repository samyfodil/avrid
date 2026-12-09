package scan

import "math"

// MaskBlur blurs A8 masks as Skia's SkMaskBlurFilter does with the same
// sigma on both axes: a Gaussian kernel of up to nine taps in 8.8 fixed
// point below sigma 2, else three box blurs. It keeps its buffers between
// calls.
type MaskBlur struct {
	tmp []byte
	buf []uint32
}

// noBlurSigma is the sigma below which Skia does not blur at all.
const noBlurSigma = 1.0 / 3

// BlurBorder is how far a blur of sigma grows a mask on each side, or -1
// if Skia does not blur with it.
func BlurBorder(sigma float64) int {
	sigma = min(max(sigma, 0), 135)
	if sigma < noBlurSigma {
		return -1
	}
	if sigma < 2 {
		var g gauss
		return g.init(sigma)
	}
	return newBoxPlan(sigma).border
}

// Blur blurs the w×h mask src into dst, (w+2b)×(h+2b) with b
// BlurBorder(sigma), which must not be -1.
func (m *MaskBlur) Blur(sigma float64, src []byte, w, h int, dst []byte) {
	sigma = min(max(sigma, 0), 135)
	if sigma < 2 {
		m.small(sigma, src, w, h, dst)
		return
	}
	p := newBoxPlan(sigma)
	dw, dh := w+2*p.border, h+2*p.border
	m.tmp = grow(m.tmp, h*dw)
	if n := p.p0 + p.p1 + p.p2; cap(m.buf) < n {
		m.buf = make([]uint32, n)
	}
	buf := m.buf[:p.p0+p.p1+p.p2]
	// Rows into the columns of tmp, then tmp's rows into dst's columns.
	for y := range h {
		p.scan(src[y*w:], 1, w, m.tmp[y:], h, dw, buf)
	}
	for x := range dw {
		p.scan(m.tmp[x*h:], 1, h, dst[x:], dw, dh, buf)
	}
}

func grow(b []byte, n int) []byte {
	if cap(b) < n {
		return make([]byte, n)
	}
	return b[:n]
}

// boxPlan matches Skia's PlanGauss: three running sums over windows of p0+1,
// p1+1 and p2+1 pixels, scaled by weight/2^32.
type boxPlan struct {
	weight     uint64
	border     int
	sliding    int
	p0, p1, p2 int
}

func newBoxPlan(sigma float64) boxPlan {
	window := max(1, int(math.Floor(float64(float64(sigma*3)*math.Sqrt(2*math.Pi))/4+0.5)))
	p := boxPlan{p0: window - 1, p1: window - 1, p2: window}
	div := window * window * (window + 1)
	p.border = 3*(window/2) - 1
	if window&1 == 1 {
		p.p2 = window - 1
		div = window * window * window
		p.border = 3 * ((window - 1) / 2)
	}
	p.sliding = 2*p.border + 1
	p.weight = uint64(math.Round(float64(1/float64(div)) * (1 << 32)))
	return p
}

// scan blurs the n pixels src[i*ss] into the n+2*border pixels dst[j*ds],
// dn of them, as Skia's PlanGauss::Scan does: forwards while the source
// lasts, then backwards from the end.
func (p *boxPlan) scan(src []byte, ss, n int, dst []byte, ds, dn int, buf []uint32) {
	r0, r1, r2 := buf[:p.p0], buf[p.p0:p.p0+p.p1], buf[p.p0+p.p1:]
	var c0, c1, c2 int
	var s0, s1, s2 uint32
	step := func(lead uint32) byte {
		s0 += lead
		s1 += s0
		s2 += s1
		v := byte((p.weight*uint64(s2) + 1<<31) >> 32)
		s2 -= r2[c2]
		r2[c2] = s1
		if c2++; c2 == len(r2) {
			c2 = 0
		}
		s1 -= r1[c1]
		r1[c1] = s0
		if c1++; c1 == len(r1) {
			c1 = 0
		}
		s0 -= r0[c0]
		r0[c0] = lead
		if c0++; c0 == len(r0) {
			c0 = 0
		}
		return v
	}
	clear(buf)
	d := 0
	for i := range n {
		dst[d*ds] = step(uint32(src[i*ss]))
		d++
	}
	for range max(p.sliding-n, 0) {
		dst[d*ds] = step(0)
		d++
	}
	clear(buf)
	s0, s1, s2 = 0, 0, 0
	for j, i := dn, n; j > d; {
		j--
		i--
		dst[j*ds] = step(uint32(src[i*ss]))
	}
}

// gauss matches Skia's SkGaussFilter: the discrete Gaussian kernel's taps from
// the centre out, in 0.16 fixed point.
type gauss struct {
	g [6]uint16
	n int
}

// init sets g for sigma, 0 <= sigma < 2, and returns its radius.
func (g *gauss) init(sigma float64) int {
	v := float64(sigma * sigma)
	i0 := func(t float64) float64 {
		q := float64(t*t) / 4
		sum, f := 1.0, 1.0
		for k := 1; f > 1.0/1000000; k++ {
			f = float64(f * (q / float64(k*k)))
			sum += f
		}
		return sum
	}
	i1 := func(t float64) float64 {
		q := float64(t*t) / 4
		sum := t / 2
		f := sum
		for k := 1; f > 1.0/1000000; k++ {
			f = float64(f * (q / float64(k*(k+1))))
			sum += f
		}
		return sum
	}
	d := math.Exp(v)
	var b, w [6]float64
	b[0], b[1] = i0(v), i1(v)
	w[0], w[1] = b[0]/d, b[1]/d
	n := 1
	for w[n] > 1.0/100 {
		b[n+1] = float64(-(float64(2*n)/v)*b[n]) + b[n-1]
		w[n+1] = b[n+1] / d
		n++
	}
	sum := 0.0
	for i := n - 1; i >= 1; i-- {
		sum += 2 * w[i]
	}
	sum += w[0]
	for i := range n {
		w[i] /= sum
	}
	sum = 0
	for i := n - 1; i >= 1; i-- {
		sum += 2 * w[i]
	}
	w[0] = 1 - sum
	for i := range n {
		g.g[i] = uint16(math.Round(w[i] * (1 << 16)))
	}
	g.n = n
	return n - 1
}

// tap is source value s's share by weight g, in 8.8 fixed point.
func tap(s byte, g uint16) uint16 { return uint16(uint32(s) << 8 * uint32(g) >> 16) }

// small matches Skia's small_blur: columns, then rows, each output starting
// from half a unit and rounding down.
func (m *MaskBlur) small(sigma float64, src []byte, w, h int, dst []byte) {
	var g gauss
	r := g.init(sigma)
	th, dw := h+2*r, w+2*r
	m.tmp = grow(m.tmp, w*th)
	t := m.tmp
	for x := range w {
		for j := range th {
			v := uint16(0x80)
			for i := max(0, j-2*r); i <= min(h-1, j); i++ {
				k := j - i - r
				v += tap(src[i*w+x], g.g[max(k, -k)])
			}
			t[j*w+x] = byte(v >> 8)
		}
	}
	for y := range th {
		row := t[y*w : (y+1)*w]
		out := dst[y*dw : (y+1)*dw]
		for n := range dw {
			v := uint16(0x80)
			for i := max(0, n-2*r); i <= min(w-1, n); i++ {
				k := n - i - r
				v += tap(row[i], g.g[max(k, -k)])
			}
			out[n] = byte(v >> 8)
		}
	}
}
