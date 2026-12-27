package av1

import (
	"fmt"
	"math"
	"math/rand/v2"
	"testing"
)

// Helpers shared by the CDEF, upscaling and loop restoration tests. The
// reference planes are [y][x]int, as the specification indexes them.

func newRef(w, h int) [][]int {
	p := make([][]int, h)
	for y := range p {
		p[y] = make([]int, w)
	}
	return p
}

// fillPattern fills p with 16x16 patches of noise, oriented waves,
// gradients, flat areas and edges, so that every CDEF direction and a wide
// range of variances occur.
func fillPattern(rng *rand.Rand, p [][]int, pmax int) {
	h := len(p)
	if h == 0 {
		return
	}
	w := len(p[0])
	for by := 0; by < h; by += 16 {
		for bx := 0; bx < w; bx += 16 {
			kind := rng.IntN(6)
			base := rng.IntN(pmax + 1)
			amp := rng.IntN(pmax/2 + 1)
			ang := rng.Float64() * math.Pi
			dx, dy := math.Cos(ang), math.Sin(ang)
			period := 2 + rng.Float64()*10
			noise := rng.IntN(pmax/32 + 2)
			for y := by; y < min(by+16, h); y++ {
				for x := bx; x < min(bx+16, w); x++ {
					var v int
					t := float64(x)*dx + float64(y)*dy
					switch kind {
					case 0:
						v = rng.IntN(pmax + 1)
					case 1, 2:
						v = base + int(float64(amp)*math.Sin(t/period*2*math.Pi))
					case 3:
						v = base + int(t*float64(amp)/32)
					case 4:
						v = base
					case 5:
						v = base
						if t > float64(bx+by)*0.7+8 {
							v -= amp
						}
					}
					v += rng.IntN(2*noise+1) - noise
					p[y][x] = min(max(v, 0), pmax)
				}
			}
		}
	}
}

// toPix stores p in a plane of the given stride whose spare samples hold
// junk.
func toPix[T pixel](rng *rand.Rand, p [][]int, stride, pmax int) []T {
	buf := make([]T, max(len(p), 1)*stride)
	for i := range buf {
		buf[i] = T(rng.IntN(pmax + 1))
	}
	for y, row := range p {
		for x, v := range row {
			buf[y*stride+x] = T(v)
		}
	}
	return buf
}

func comparePlane[T pixel](t *testing.T, what string, got []T, stride int, want [][]int) bool {
	t.Helper()
	for y, row := range want {
		for x, v := range row {
			if g := int(got[y*stride+x]); g != v {
				t.Errorf("%s: sample (%d,%d) = %d, want %d", what, x, y, g, v)
				return false
			}
		}
	}
	return true
}

func refRound2(x, n int) int {
	if n == 0 {
		return x
	}
	return (x + 1<<(n-1)) >> n
}

func refFloorLog2(x int) int {
	s := 0
	for x > 1 {
		x >>= 1
		s++
	}
	return s
}

func refClip3(lo, hi, x int) int {
	if x < lo {
		return lo
	}
	if x > hi {
		return hi
	}
	return x
}

type layout struct {
	subX, subY, planes int
}

var layouts = []layout{{1, 1, 3}, {1, 0, 3}, {0, 0, 3}, {1, 1, 1}}

func (l layout) String() string {
	switch {
	case l.planes == 1:
		return "mono"
	case l.subY == 1:
		return "420"
	case l.subX == 1:
		return "422"
	}
	return "444"
}

// TestPostChain runs CDEF, upscaling and loop restoration in the decode
// frame wrapup order (7.4) and compares LrFrame with the chained
// references, checking that the planes each step writes cover what the next
// one reads.
func TestPostChain(t *testing.T) {
	rng := rand.New(rand.NewPCG(7, 7))
	var s lrScratch
	for iter := range 60 {
		l := layouts[iter%len(layouts)]
		bd := []int{8, 10, 12}[iter%3]
		pmax := 1<<bd - 1
		upW := 16 + rng.IntN(300)
		denom := superresDenMin + rng.IntN(8)
		frameW := max((upW*superresNum+denom/2)/denom, min(16, upW))
		frameH := 1 + rng.IntN(200)
		miCols := 2 * ((frameW + 7) >> 3)
		miRows := 2 * ((frameH + 7) >> 3)

		cr := randomCdefRef(rng, miRows, miCols, l, bd)
		cr.run()

		var lr lrRef
		lr.subX, lr.subY, lr.numPlanes, lr.bitDepth = l.subX, l.subY, l.planes, bd
		lr.upscaledWidth, lr.frameHeight = upW, frameH
		randomLrParams(rng, &lr)

		var cin cdefInput
		cr.input(&cin)
		var curr, cdef, upCurr, upCdef, out [3][]uint16
		var cs, us, os [3]int
		for p := range l.planes {
			sx, sy := 0, 0
			if p > 0 {
				sx, sy = l.subX, l.subY
			}
			cs[p] = (miCols*4)>>sx + 5
			curr[p] = toPix[uint16](rng, cr.curr[p], cs[p], pmax)
			cdef[p] = make([]uint16, len(curr[p]))
			pw, ph := (upW+sx)>>sx, (frameH+sy)>>sy
			us[p] = pw + 3
			upCurr[p] = make([]uint16, us[p]*ph)
			upCdef[p] = make([]uint16, us[p]*ph)
			os[p] = pw + 1
			out[p] = make([]uint16, os[p]*ph)

			lr.upCurr[p] = refUpscale(cr.curr[p], frameW, upW, frameH, miCols, sx, sy, bd)
			lr.upCdef[p] = refUpscale(cr.cdef[p], frameW, upW, frameH, miCols, sx, sy, bd)
		}
		cdefFrame(cdef, cs, curr, cs, &cin)
		for p := range l.planes {
			sx, sy := 0, 0
			if p > 0 {
				sx, sy = l.subX, l.subY
			}
			ph := (frameH + sy) >> sy
			superresPlane(upCurr[p], us[p], curr[p], cs[p], frameW, upW, ph, sx, bd)
			superresPlane(upCdef[p], us[p], cdef[p], cs[p], frameW, upW, ph, sx, bd)
		}
		lr.run()
		var in lrInput
		lr.input(&in)
		lrFrame(out, os, upCdef, us, upCurr, us, &in, &s)
		for p := range l.planes {
			if !comparePlane(t, fmt.Sprintf("iter %d %v %d-bit %dx%d->%d plane %d", iter, l, bd, frameW, frameH, upW, p), out[p], os[p], lr.lr[p]) {
				return
			}
		}
	}
}

func TestPostNoAlloc(t *testing.T) {
	rng := rand.New(rand.NewPCG(8, 8))
	l := layouts[0]
	cr := randomCdefRef(rng, 32, 40, l, 10)
	var cin cdefInput
	cr.input(&cin)
	var curr, cdef, out [3][]uint16
	var cs [3]int
	for p := range 3 {
		cs[p] = len(cr.curr[p][0])
		curr[p] = toPix[uint16](rng, cr.curr[p], cs[p], 1023)
		cdef[p] = make([]uint16, len(curr[p]))
		out[p] = make([]uint16, len(curr[p]))
	}
	var lr lrRef
	lr.subX, lr.subY, lr.numPlanes, lr.bitDepth = 1, 1, 3, 10
	lr.upscaledWidth, lr.frameHeight = 160, 128
	randomLrParams(rng, &lr)
	var in lrInput
	lr.input(&in)
	var s lrScratch
	n := testing.AllocsPerRun(5, func() {
		cdefFrame(cdef, cs, curr, cs, &cin)
		superresPlane(out[0], cs[0], cdef[0], cs[0], 100, 160, 128, 0, 10)
		lrFrame(out, cs, cdef, cs, curr, cs, &in, &s)
	})
	if n != 0 {
		t.Errorf("%v allocations per frame with a warm scratch", n)
	}
}

// bench1080 is a 1920x1080 4:2:0 8-bit frame of CDEF-filtered 8x8 blocks
// and restoration units of every type.
func bench1080(b *testing.B) (cin cdefInput, lin lrInput, curr, out [3][]uint8, st [3]int) {
	rng := rand.New(rand.NewPCG(1, 1))
	const w, h = 1920, 1080
	miCols, miRows := 2*((w+7)>>3), 2*((h+7)>>3)
	for p := range 3 {
		sx := min(p, 1)
		st[p] = (miCols * 4) >> sx
		ref := newRef(st[p], (miRows*4)>>sx)
		fillPattern(rng, ref, 255)
		curr[p] = toPix[uint8](rng, ref, st[p], 255)
		out[p] = make([]uint8, len(curr[p]))
	}
	cin = cdefInput{
		params:    &Cdef{Damping: 5, YPri: [8]int{6}, YSec: [8]int{2}, UVPri: [8]int{3}, UVSec: [8]int{1}},
		idxStride: (miCols + 15) >> 4,
		skips:     make([]bool, miRows*miCols),
		miRows:    miRows, miCols: miCols, subX: 1, subY: 1, bitDepth: 8, numPlanes: 3,
	}
	cin.idx = make([]int8, ((miRows+15)>>4)*cin.idxStride)
	var r lrRef
	r.subX, r.subY, r.numPlanes, r.bitDepth = 1, 1, 3, 8
	r.upscaledWidth, r.frameHeight = w, h
	randomLrParams(rng, &r)
	for p := range 3 {
		r.frameRestorationType[p] = RestoreSwitchable
		for i := range r.units[p] {
			r.units[p][i].typ = 1 + i%2
		}
	}
	r.input(&lin)
	return
}

func BenchmarkCdef1080p(b *testing.B) {
	cin, _, curr, out, st := bench1080(b)
	for b.Loop() {
		cdefFrame(out, st, curr, st, &cin)
	}
}

func BenchmarkLr1080p(b *testing.B) {
	_, lin, curr, out, st := bench1080(b)
	var s lrScratch
	for b.Loop() {
		lrFrame(out, st, curr, st, curr, st, &lin, &s)
	}
}

func BenchmarkSuperres1080p(b *testing.B) {
	_, _, curr, out, st := bench1080(b)
	for b.Loop() {
		superresPlane(out[0], st[0], curr[0], st[0], 1280, 1920, 1080, 0, 8)
	}
}
