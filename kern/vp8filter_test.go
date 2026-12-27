package kern

import (
	"bytes"
	"math"
	"math/rand/v2"
	"testing"
)

// randFilterPlane fills p with a gradient plus noise, a step and outliers at
// 0, 255 or anywhere, so most edges pass the filter's tests and some fail.
func randFilterPlane(r *rand.Rand, p []byte, stride int) {
	amp := []int{0, 1, 2, 3, 6, 12, 40, 255}[r.IntN(8)]
	c, dx, dy := r.IntN(256), r.IntN(9)-4, r.IntN(9)-4
	step, sx, sy := r.IntN(61)-30, r.IntN(24), r.IntN(24)
	odd := 1 + r.IntN(64)
	for i := range p {
		x, y := i%stride, i/stride
		v := c + (dx*x+dy*y)/4 + r.IntN(amp+1) - amp/2
		if x >= sx {
			v += step
		}
		if y >= sy {
			v -= step
		}
		if r.IntN(odd*8) == 0 {
			v = []int{0, 255, r.IntN(256)}[r.IntN(3)]
		}
		p[i] = byte(max(0, min(v, 255)))
	}
}

// randFilterThresholds picks thresholds as VP8's filter levels make them,
// sometimes anywhere the kernels take, and sometimes outside, which the
// reference handles.
func randFilterThresholds(r *rand.Rand) (limit, ilevel, hev int) {
	switch r.IntN(16) {
	case 0:
		return r.IntN(251), r.IntN(256), r.IntN(256)
	case 1:
		return r.IntN(600) - 50, r.IntN(400) - 50, r.IntN(400) - 50
	case 2:
		return []int{0, 249, 250, 251}[r.IntN(4)], []int{0, 254, 255, 256}[r.IntN(4)], []int{0, 254, 255, 256}[r.IntN(4)]
	}
	lv := 1 + r.IntN(63)
	ilevel = 1 + r.IntN(lv)
	if r.IntN(4) == 0 {
		ilevel = min(ilevel, 1+r.IntN(9))
	}
	hev = []int{0, 0, 1, 2}[r.IntN(4)]
	return 2*lv + ilevel, ilevel, hev
}

// checkVP8Filter filters a random macroblock through VP8FilterLuma or
// VP8FilterChroma and checks it against the reference.
// With guard 1 the planes end where the kernel's reach ends, and with
// guard 2 they start where it starts, next to unreadable pages. It reports
// whether the filter changed any pixel.
func checkVP8Filter(t *testing.T, r *rand.Rand, guard int) bool {
	t.Helper()
	luma := r.IntN(2) == 0
	n := 8
	if luma {
		n = 16
	}
	edges := r.IntN(8)
	stride := n + r.IntN(71)
	if r.IntN(16) == 0 {
		stride = n + 1000 + r.IntN(4000)
	}
	i := 0
	if edges&VP8Top != 0 {
		i = 4 * stride
	}
	if edges&VP8Left != 0 {
		i = max(i, 4)
	}
	if guard != 2 {
		i += r.IntN(3) * r.IntN(2*stride)
	}
	size := i + (n-1)*stride + n
	if guard == 0 {
		size += r.IntN(3) * r.IntN(100)
	}
	limit, ilevel, hev := randFilterThresholds(r)
	plane := func() ([]byte, []byte) {
		var p []byte
		switch guard {
		case 1:
			p = guarded(t, size)
		case 2:
			p = guardedFront(t, size)
		default:
			p = make([]byte, size)
		}
		randFilterPlane(r, p, stride)
		return p, bytes.Clone(p)
	}
	y, wantY := plane()
	before := bytes.Clone(y)
	if luma {
		VP8FilterLuma(y, i, stride, edges, limit, ilevel, hev)
		vp8FilterLumaRef(wantY, i, stride, edges, limit, ilevel, hev)
		if !bytes.Equal(y, wantY) {
			t.Fatalf("VP8FilterLuma stride %d at %d, edges %d, limit %d, ilevel %d, hev %d: differs from the reference", stride, i, edges, limit, ilevel, hev)
		}
		return !bytes.Equal(y, before)
	}
	v, wantV := plane()
	VP8FilterChroma(y, v, i, stride, edges, limit, ilevel, hev)
	vp8FilterChromaRef(wantY, wantV, i, stride, edges, limit, ilevel, hev)
	if !bytes.Equal(y, wantY) || !bytes.Equal(v, wantV) {
		t.Fatalf("VP8FilterChroma stride %d at %d, edges %d, limit %d, ilevel %d, hev %d: differs from the reference", stride, i, edges, limit, ilevel, hev)
	}
	return !bytes.Equal(y, before)
}

func TestVP8Filter(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	changed := 0
	const runs = 4000
	for k := range runs {
		if checkVP8Filter(t, r, k%3) {
			changed++
		}
	}
	if changed < runs/4 {
		t.Errorf("the filter changed only %d of %d macroblocks", changed, runs)
	}
}

func TestVP8FilterOutside(t *testing.T) {
	y := make([]byte, 4*40+15*40+16)
	for _, c := range []struct {
		i, stride, edges int
	}{
		{4*40 - 1, 40, VP8Top},
		{3, 40, VP8Left},
		{4 * 40, 15, VP8Inner},
		{4*40 + 1, 40, VP8Inner},
		{-1, 40, 0},
		{0, math.MaxInt/15 + 1, VP8Inner},
		{4, math.MaxInt/4 + 1, VP8Top | VP8Inner},
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("VP8FilterLuma at %d, stride %d, edges %d: no panic", c.i, c.stride, c.edges)
				}
			}()
			VP8FilterLuma(y, c.i, c.stride, c.edges, 10, 5, 1)
		}()
	}
}

// checkVP8Simple filters a random luma macroblock through VP8SimpleFilter
// and checks it against the reference, guarded as checkVP8Filter is. It
// reports whether the filter changed any pixel.
func checkVP8Simple(t *testing.T, r *rand.Rand, guard int) bool {
	t.Helper()
	edges := r.IntN(8)
	stride := 16 + r.IntN(71)
	i := 0
	if edges&VP8Top != 0 {
		i = 4 * stride
	}
	if edges&VP8Left != 0 {
		i = max(i, 4)
	}
	if guard != 2 {
		i += r.IntN(3) * r.IntN(2*stride)
	}
	size := i + 15*stride + 16
	if guard == 0 {
		size += r.IntN(3) * r.IntN(100)
	}
	var y []byte
	switch guard {
	case 1:
		y = guarded(t, size)
	case 2:
		y = guardedFront(t, size)
	default:
		y = make([]byte, size)
	}
	randFilterPlane(r, y, stride)
	limit, _, _ := randFilterThresholds(r)
	want, before := bytes.Clone(y), bytes.Clone(y)
	VP8SimpleFilter(y, i, stride, edges, limit)
	vp8SimpleRef(want, i, stride, edges, limit)
	if !bytes.Equal(y, want) {
		t.Fatalf("VP8SimpleFilter stride %d at %d, edges %d, limit %d: differs from the reference", stride, i, edges, limit)
	}
	return !bytes.Equal(y, before)
}

func TestVP8Simple(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	changed := 0
	const runs = 3000
	for k := range runs {
		if checkVP8Simple(t, r, k%3) {
			changed++
		}
	}
	if changed < runs/4 {
		t.Errorf("the filter changed only %d of %d macroblocks", changed, runs)
	}
}

func FuzzVP8Simple(f *testing.F) {
	f.Add(uint64(1))
	f.Fuzz(func(t *testing.T, seed uint64) {
		checkVP8Simple(t, rand.New(rand.NewPCG(seed, 10)), 0)
	})
}

func FuzzVP8Filter(f *testing.F) {
	f.Add(uint64(1))
	f.Fuzz(func(t *testing.T, seed uint64) {
		r := rand.New(rand.NewPCG(seed, 9))
		checkVP8Filter(t, r, 0)
	})
}

// benchVP8Filter runs f on a strip of 40 macroblocks with four rows above.
func benchVP8Filter(b *testing.B, f func(y, u, v []byte, ys, cs int)) {
	r := rand.New(rand.NewPCG(3, 4))
	const ys, cs = 16 * 40, 8 * 40
	y, u, v := make([]byte, 20*ys), make([]byte, 12*cs), make([]byte, 12*cs)
	randFilterPlane(r, y, ys)
	randFilterPlane(r, u, cs)
	randFilterPlane(r, v, cs)
	y0, u0, v0 := bytes.Clone(y), bytes.Clone(u), bytes.Clone(v)
	b.SetBytes(int64(16*ys + 16*cs))
	for b.Loop() {
		b.StopTimer()
		copy(y, y0)
		copy(u, u0)
		copy(v, v0)
		b.StartTimer()
		f(y, u, v, ys, cs)
	}
}

type (
	vp8FilterLumaFunc func(y []byte, i, stride, edges, limit, ilevel, hev int)
	vp8FilterUVFunc   func(u, v []byte, i, stride, edges, limit, ilevel, hev int)
)

// vp8FilterStrip filters every edge of benchVP8Filter's macroblocks but the
// first one's left, as a frame's second row of macroblocks has them.
func vp8FilterStrip(y, u, v []byte, ys, cs int, luma vp8FilterLumaFunc, chroma vp8FilterUVFunc) {
	for mbx := range 40 {
		e := VP8Top | VP8Inner
		if mbx > 0 {
			e |= VP8Left
		}
		luma(y, 4*ys+16*mbx, ys, e, 40, 8, 1)
		chroma(u, v, 4*cs+8*mbx, cs, e, 40, 8, 1)
	}
}

func BenchmarkVP8Filter(b *testing.B) {
	benchVP8Filter(b, func(y, u, v []byte, ys, cs int) {
		vp8FilterStrip(y, u, v, ys, cs, VP8FilterLuma, VP8FilterChroma)
	})
}

func BenchmarkVP8FilterRef(b *testing.B) {
	benchVP8Filter(b, func(y, u, v []byte, ys, cs int) {
		vp8FilterStrip(y, u, v, ys, cs, vp8FilterLumaRef, vp8FilterChromaRef)
	})
}

func BenchmarkVP8Simple(b *testing.B) {
	benchVP8Filter(b, func(y, u, v []byte, ys, cs int) {
		for mbx := range 40 {
			VP8SimpleFilter(y, 4*ys+16*mbx, ys, VP8Top|VP8Inner|VP8Left*min(mbx, 1), 40)
		}
	})
}

func BenchmarkVP8SimpleRef(b *testing.B) {
	benchVP8Filter(b, func(y, u, v []byte, ys, cs int) {
		for mbx := range 40 {
			vp8SimpleRef(y, 4*ys+16*mbx, ys, VP8Top|VP8Inner|VP8Left*min(mbx, 1), 40)
		}
	})
}
