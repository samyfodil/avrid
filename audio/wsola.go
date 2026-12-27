package audio

import "math"

// The WSOLA search of media/filters/wsola_internals.cc, summing as its
// x86 paths do on CPUs with AVX2 and FMA, as Chrome does on them.

// fmaLanes adds x[j]*y[j] to acc[j] in eight lanes, each sum rounded
// once as _mm256_fmadd_ps rounds it. The product is exact in float64, so
// the float64 sum rounds right to float32 unless it lands on a float32
// tie, where the sum's own rounding error picks the side.
func fmaLanes(acc *[8]float32, x, y []float32) {
	x, y = x[:8], y[:8]
	for j := range 8 {
		p := float64(x[j]) * float64(y[j])
		s := p + float64(acc[j])
		if math.Float64bits(s)&0x1fffffff == 0x10000000 {
			acc[j] = fma32Tie(p, float64(acc[j]), s)
			continue
		}
		acc[j] = float32(s)
	}
}

func fma32Tie(p, c, s float64) float32 {
	v := s - p
	switch e := (p - (s - v)) + (c - v); {
	case e > 0:
		s = math.Nextafter(s, math.Inf(1))
	case e < 0:
		s = math.Nextafter(s, math.Inf(-1))
	}
	return float32(s)
}

// wsolaDot is MultiChannelDotProduct_AVX2 on one channel: eight lanes of
// fused multiply-adds, then three _mm256_hadd_ps, which add within each
// 128-bit half, so the result is twice the sum of lanes 0 to 3; the frames
// past the last eight are added one by one.
func wsolaDot(a, b []float32) float32 {
	n := len(a)
	last := n - n%8
	b = b[:n]
	var l [8]float32
	for s := 0; s < last; s += 8 {
		fmaLanes(&l, a[s:], b[s:])
	}
	h := float32(l[0]+l[1]) + float32(l[2]+l[3])
	d := h + h
	if last == n {
		return d
	}
	var r float32
	for i := last; i < n; i++ {
		r += float32(a[i] * b[i])
	}
	return d + r
}

// multiChannelDotProduct is MultiChannelDotProduct.
func multiChannelDotProduct(a [][]float32, offA int, b [][]float32, offB, n int, out []float32) {
	for k := range a {
		out[k] = wsolaDot(a[k][offA:offA+n], b[k][offB:offB+n])
	}
}

// movingBlockEnergies is MultiChannelMovingBlockEnergies: the energy of
// each block of frames frames in in, channel-interleaved in energy.
func movingBlockEnergies(in [][]float32, n, frames int, energy []float32) {
	blocks := n - (frames - 1)
	ch := len(in)
	for k, x := range in {
		var e float32
		for _, v := range x[:frames] {
			e += float32(v * v)
		}
		energy[k] = e
		for i := 1; i < blocks; i++ {
			so, si := x[i-1], x[i-1+frames]
			energy[k+i*ch] = float32(energy[k+(i-1)*ch]-float32(so*so)) + float32(si*si)
		}
	}
}

// similarity is MultiChannelSimilarityMeasure.
func similarity(dot, ea, eb []float32) float32 {
	var s float32
	for n := range dot {
		s += dot[n] / float32(math.Sqrt(float64(float32(ea[n]*eb[n])+1e-12)))
	}
	return s
}

// quadraticInterpolation is QuadraticInterpolation: the extremum of the
// parabola through (-1, y0), (0, y1), (1, y2) and its value.
func quadraticInterpolation(y [3]float32) (float32, float32) {
	a := float32(0.5*(y[2]+y[0])) - y[1]
	b := 0.5 * (y[2] - y[0])
	if a == 0 {
		return 0, y[1]
	}
	ext := -b / (2 * a)
	return ext, float32(float32(float32(a*ext)*ext)+float32(b*ext)) + y[1]
}

// excluded is InInterval with the interval as std::pair<size_t, size_t>
// holds it, a negative bound wrapping round.
func excluded(n, lo, hi int) bool {
	return uint64(n) >= uint64(lo) && uint64(n) <= uint64(hi)
}

// wsolaSearch holds what OptimalIndex works on: the masked channels of
// the target and search blocks, and its scratch.
type wsolaSearch struct {
	target, search [][]float32
	block, cands   int
	energyTarget   []float32
	energyCands    []float32
	dot            []float32
}

func (w *wsolaSearch) measure(n int) float32 {
	ch := len(w.target)
	multiChannelDotProduct(w.target, 0, w.search, n, w.block, w.dot)
	return similarity(w.dot, w.energyTarget, w.energyCands[n*ch:n*ch+ch])
}

// decimatedSearch is DecimatedSearch.
func (w *wsolaSearch) decimatedSearch(dec, lo, hi int) int {
	var sim [3]float32
	n := 0
	sim[0] = w.measure(n)
	best := sim[0]
	opt := 0
	n += dec
	if n >= w.cands {
		return 0
	}
	sim[1] = w.measure(n)
	n += dec
	if n >= w.cands {
		if sim[1] > sim[0] {
			return dec
		}
		return 0
	}
	for ; n < w.cands; n += dec {
		sim[2] = w.measure(n)
		if (sim[1] > sim[0] && sim[1] >= sim[2]) || (sim[1] >= sim[0] && sim[1] > sim[2]) {
			ext, val := quadraticInterpolation(sim)
			cand := n - dec + int(int32(float32(ext*float32(dec))+0.5))
			if val > best && !excluded(cand, lo, hi) {
				opt = cand
				best = val
			}
		} else if n+dec >= w.cands && sim[2] > best && !excluded(n, lo, hi) {
			opt = n
			best = sim[2]
		}
		sim[0] = sim[1]
		sim[1] = sim[2]
	}
	return opt
}

// fullSearch is FullSearch, which starts from the smallest normal float,
// so it keeps index 0 when no candidate is more similar than that.
func (w *wsolaSearch) fullSearch(low, high, lo, hi int) int {
	best := float32(0x1p-126)
	opt := 0
	for n := low; n <= high; n++ {
		if excluded(n, lo, hi) {
			continue
		}
		if s := w.measure(n); s > best {
			best = s
			opt = n
		}
	}
	return opt
}

// optimalIndex is OptimalIndex: the candidate block of the search block
// most like the target, excluding those in [lo, hi].
func (w *wsolaSearch) optimalIndex(lo, hi int) int {
	const decimation = 5
	movingBlockEnergies(w.search, w.cands+w.block-1, w.block, w.energyCands)
	multiChannelDotProduct(w.target, 0, w.target, 0, w.block, w.energyTarget)
	opt := w.decimatedSearch(decimation, lo, hi)
	low := 0
	if opt >= decimation {
		low = opt - decimation
	}
	high := min(w.cands-1, opt+decimation)
	return w.fullSearch(low, high, lo, hi)
}

// periodicHanning is GetPeriodicHanningWindow.
func periodicHanning(w []float32) {
	scale := float32(2*float32(math.Pi)) / float32(len(w))
	for n := range w {
		w[n] = 0.5 * (1 - cosf(float32(n)*scale))
	}
}
