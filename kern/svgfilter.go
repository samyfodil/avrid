package kern

import "math"

// MorphLine erodes or dilates the n pixels of src, step bytes apart, into
// dst, over r pixels either side, as feMorphology does by van Herk's
// method: blocks of 2r+1 pixels from -r, their running extremes forwards
// (g) and backwards (h) in gh, 8n bytes, and each window the extreme of h
// at its start and g at its end. Pixels off the line take no part.
func MorphLine(dst, src []byte, n, step, r int, dilate bool, gh []byte) {
	if n <= 0 {
		return
	}
	if !morphAsm || step < 4 || r < 1 {
		morphLineRef(dst, src, n, step, r, dilate, gh)
		return
	}
	if (n-1)*step+4 > len(src) || (n-1)*step+4 > len(dst) || len(gh) < 8*n {
		panic("kern: MorphLine outside its buffers")
	}
	r = min(r, n)
	k := 2*r + 1
	g, h := gh[:4*n], gh[4*n:8*n]
	d := uint32(0)
	if dilate {
		d = 1
	}
	copy(g[:4], src[:4])
	for i := 1; i < n; i += chunk {
		morphRun(&g[4*i], 4, &src[i*step], step, min(chunk, n-i), (k-(i+r)%k)%k, k, d)
	}
	copy(h[4*(n-1):], src[(n-1)*step:(n-1)*step+4])
	for i := n - 2; i >= 0; i -= chunk {
		morphRun(&h[4*i], -4, &src[i*step], -step, min(chunk, i+1), (i+r+1)%k, k, d)
	}
	for i := r; i < n-r; i += chunk {
		morphPick(&dst[i*step], step, &h[4*(i-r)], &g[4*(i+r)], min(chunk, n-r-i), d)
	}
	for i := range min(r, n) {
		morphOut(dst, g, h, i, n, step, r, dilate)
	}
	for i := max(n-r, r); i < n; i++ {
		morphOut(dst, g, h, i, n, step, r, dilate)
	}
}

func morphLineRef(dst, src []byte, n, step, r int, dilate bool, gh []byte) {
	r = min(r, n)
	k := 2*r + 1
	g, h := gh[:4*n], gh[4*n:8*n]
	for i := range n {
		o := i * step
		if i == 0 || (i+r)%k == 0 {
			copy(g[4*i:4*i+4], src[o:o+4])
			continue
		}
		for c := range 4 {
			g[4*i+c] = pick(g[4*i-4+c], src[o+c], dilate)
		}
	}
	for i := n - 1; i >= 0; i-- {
		o := i * step
		if i == n-1 || (i+r+1)%k == 0 {
			copy(h[4*i:4*i+4], src[o:o+4])
			continue
		}
		for c := range 4 {
			h[4*i+c] = pick(h[4*i+4+c], src[o+c], dilate)
		}
	}
	for i := range n {
		morphOut(dst, g, h, i, n, step, r, dilate)
	}
}

// morphOut sets pixel i of dst to the extreme of its window.
func morphOut(dst, g, h []byte, i, n, step, r int, dilate bool) {
	k := 2*r + 1
	lo, hi, o := max(i-r, 0), i+r, i*step
	switch {
	case hi < n:
	case (hi+r)/k == (n-1+r)/k:
		hi = n - 1
	default:
		copy(dst[o:o+4], h[4*lo:4*lo+4])
		return
	}
	for c := range 4 {
		dst[o+c] = pick(h[4*lo+c], g[4*hi+c], dilate)
	}
}

// pick is the larger of a and b if max, else the smaller.
func pick(a, b byte, max bool) byte {
	if max == (a > b) {
		return a
	}
	return b
}

// Arithmetic is feComposite's arithmetic operator on premultiplied a and
// b into out, as Chrome computes it in doubles: each channel
// k1·a·b + k2·a + k3·b + k4 of a and b in 0..1, cut to 0..1, the colors
// then to the alpha, rounded to bytes half away from zero.
func Arithmetic(out, a, b []byte, k *[4]float64) {
	n := len(out) &^ 3
	a, b = a[:n], b[:n]
	finite := true
	for _, v := range k {
		finite = finite && !math.IsInf(v, 0) && !math.IsNaN(v)
	}
	if !finite || !arithAsm {
		arithmeticRef(out[:n], a, b, k)
		return
	}
	px := n / 4
	for i := 0; i < px; i += chunk {
		arithmetic4(&out[4*i], &a[4*i], &b[4*i], min(chunk, px-i), k, &unit255)
	}
}

// unit255 is each byte over 255.
var unit255 = func() (t [256]float64) {
	for i := range t {
		t[i] = float64(i) / 255
	}
	return
}()

func arithmeticRef(out, a, b []byte, k *[4]float64) {
	k1, k2, k3, k4 := k[0], k[1], k[2], k[3]
	for i := 0; i < len(out); i += 4 {
		var v [4]float64
		for ch := range 4 {
			x, y := float64(a[i+ch])/255, float64(b[i+ch])/255
			v[ch] = min(max(float64(k1*x*y)+float64(k2*x)+float64(k3*y)+k4, 0), 1)
		}
		for ch := range 3 {
			v[ch] = min(v[ch], v[3])
		}
		for ch := range 4 {
			out[i+ch] = byte(math.Round(v[ch] * 255))
		}
	}
}
