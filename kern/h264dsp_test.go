package kern

import (
	"bytes"
	"math"
	"math/rand/v2"
	"testing"
)

// H.264's alpha, beta and tc0 tables (8.7.2.2), by indexA or indexB.
var (
	h264AlphaTable = [52]uint8{
		0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 4, 4, 5, 6, 7, 8, 9, 10, 12, 13,
		15, 17, 20, 22, 25, 28, 32, 36, 40, 45, 50, 56, 63, 71, 80, 90, 101, 113, 127, 144, 162, 182, 203, 226, 255, 255,
	}
	h264BetaTable = [52]uint8{
		0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 2, 2, 2, 3, 3, 3, 3, 4, 4, 4,
		6, 6, 7, 7, 8, 8, 9, 9, 10, 10, 11, 11, 12, 12, 13, 13, 14, 14, 15, 15, 16, 16, 17, 17, 18, 18,
	}
	h264TC0Table = [52][3]uint8{
		{}, {}, {}, {}, {}, {}, {}, {}, {}, {}, {}, {}, {}, {}, {}, {}, {},
		{0, 0, 1}, {0, 0, 1}, {0, 0, 1}, {0, 0, 1}, {0, 1, 1}, {0, 1, 1}, {1, 1, 1}, {1, 1, 1},
		{1, 1, 1}, {1, 1, 1}, {1, 1, 2}, {1, 1, 2}, {1, 1, 2}, {1, 1, 2}, {1, 2, 3}, {1, 2, 3},
		{2, 2, 3}, {2, 2, 4}, {2, 3, 4}, {2, 3, 4}, {3, 3, 5}, {3, 4, 6}, {3, 4, 6}, {4, 5, 7},
		{4, 5, 8}, {4, 6, 9}, {5, 7, 10}, {6, 8, 11}, {6, 8, 13}, {7, 10, 14}, {8, 11, 16},
		{9, 12, 18}, {10, 13, 20}, {11, 15, 23}, {13, 17, 25},
	}
)

// randDeblockParams picks alpha, beta and tc0 as a slice's QP and filter
// offsets make them, with a boundary strength per group, and sometimes
// anywhere, int32 wrapping and negative values included.
func randDeblockParams(r *rand.Rand) (alpha, beta int, tc0 [4]int8) {
	odd := []int{0, 1, 2, 255, 256, 257, -1, math.MaxInt32, math.MinInt32, 1<<32 + 5, 1<<32 - 1, 1000}
	switch r.IntN(10) {
	case 0:
		alpha, beta = r.IntN(600)-50, r.IntN(300)-50
		for i := range tc0 {
			tc0[i] = int8(r.Uint32())
		}
		return alpha, beta, tc0
	case 1:
		alpha, beta = odd[r.IntN(len(odd))], odd[r.IntN(len(odd))]
		for i := range tc0 {
			tc0[i] = []int8{-128, -1, 0, 1, 25, 126, 127}[r.IntN(7)]
		}
		return alpha, beta, tc0
	}
	ia := 15 + r.IntN(37)
	ib := min(max(ia+r.IntN(25)-12, 0), 51)
	alpha, beta = int(h264AlphaTable[ia]), int(h264BetaTable[ib])
	for i := range tc0 {
		if bs := r.IntN(4); bs == 0 {
			tc0[i] = -1
		} else {
			tc0[i] = int8(h264TC0Table[ia][bs-1])
		}
	}
	return alpha, beta, tc0
}

// deblockKernel is one of the exported edge filters, with its reference,
// the samples it reaches on either side and the line counts it takes.
type deblockKernel struct {
	name  string
	reach int
	lines []int
	run   func(p []byte, o, xs, ys, lines, alpha, beta int, tc0 *[4]int8)
	ref   func(p []byte, o, xs, ys, lines, alpha, beta int, tc0 *[4]int8)
}

var deblockKernels = []deblockKernel{
	{"H264LumaEdge", 3, []int{16},
		func(p []byte, o, xs, ys, lines, alpha, beta int, tc0 *[4]int8) {
			H264LumaEdge(p, o, xs, ys, alpha, beta, tc0)
		},
		func(p []byte, o, xs, ys, lines, alpha, beta int, tc0 *[4]int8) {
			h264LumaEdgeRef(p, o, xs, ys, int32(alpha), int32(beta), tc0)
		}},
	{"H264LumaEdgeIntra", 4, []int{16, 16, 8, 1, 4, 12},
		func(p []byte, o, xs, ys, lines, alpha, beta int, tc0 *[4]int8) {
			H264LumaEdgeIntra(p, o, xs, ys, lines, alpha, beta)
		},
		func(p []byte, o, xs, ys, lines, alpha, beta int, tc0 *[4]int8) {
			h264LumaEdgeIntraRef(p, o, xs, ys, lines, int32(alpha), int32(beta))
		}},
	{"H264ChromaEdge", 2, []int{8, 8, 4, 16},
		func(p []byte, o, xs, ys, lines, alpha, beta int, tc0 *[4]int8) {
			H264ChromaEdge(p, o, xs, ys, lines/4, alpha, beta, tc0)
		},
		func(p []byte, o, xs, ys, lines, alpha, beta int, tc0 *[4]int8) {
			h264ChromaEdgeRef(p, o, xs, ys, lines/4, int32(alpha), int32(beta), tc0)
		}},
	{"H264ChromaEdgeIntra", 2, []int{8, 8, 4, 16, 3},
		func(p []byte, o, xs, ys, lines, alpha, beta int, tc0 *[4]int8) {
			H264ChromaEdgeIntra(p, o, xs, ys, lines, alpha, beta)
		},
		func(p []byte, o, xs, ys, lines, alpha, beta int, tc0 *[4]int8) {
			h264ChromaEdgeIntraRef(p, o, xs, ys, lines, int32(alpha), int32(beta))
		}},
}

// checkDeblock filters a random edge with k and checks it against the
// reference: vertical and horizontal edges as frames and MBAFF pairs lay
// them out, and now and then any steps. With guard 1 the plane ends where
// the edge's reach ends, and with guard 2 it starts where it starts, next
// to unreadable pages; the reach is the reference's or the four samples
// the vertical kernels load. It reports whether the filter changed any
// sample.
func checkDeblock(t *testing.T, r *rand.Rand, k *deblockKernel, guard int) bool {
	t.Helper()
	lines := k.lines[r.IntN(len(k.lines))]
	stride := 16 + r.IntN(48)
	if r.IntN(16) == 0 {
		stride = 1000 + r.IntN(4000)
	}
	var xs, ys int
	switch r.IntN(8) {
	case 0, 1, 2:
		xs, ys = 1, stride
	case 3, 4, 5:
		xs, ys = stride, 1
	case 6:
		xs, ys = 2*stride, 1
		if r.IntN(2) == 0 {
			xs, ys = 1, 2*stride
		}
	default:
		xs, ys = 1+r.IntN(20), 1+r.IntN(20)
	}
	reach := k.reach
	if r.IntN(2) == 0 {
		reach = 4
	}
	o := reach * xs
	if guard != 2 {
		o += r.IntN(3) * r.IntN(2*stride)
	}
	size := o + (lines-1)*ys + (reach-1)*xs + 1
	if guard == 0 {
		size += r.IntN(3) * r.IntN(100)
	}
	alpha, beta, tc0 := randDeblockParams(r)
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
	want, before := bytes.Clone(p), bytes.Clone(p)
	tc := tc0
	k.run(p, o, xs, ys, lines, alpha, beta, &tc0)
	k.ref(want, o, xs, ys, lines, alpha, beta, &tc)
	if !bytes.Equal(p, want) {
		i := 0
		for p[i] == want[i] {
			i++
		}
		t.Fatalf("%s at %d of %d, xs %d, ys %d, %d lines, alpha %d, beta %d, tc0 %v: byte %d is %d, want %d (was %d)",
			k.name, o, size, xs, ys, lines, alpha, beta, tc, i, p[i], want[i], before[i])
	}
	return !bytes.Equal(p, before)
}

func testDeblock(t *testing.T, k *deblockKernel) {
	for _, on := range []bool{true, false} {
		withAVX2(on, func() {
			r := rand.New(rand.NewPCG(1, 2))
			changed := 0
			const runs = 3000
			for i := range runs {
				if checkDeblock(t, r, k, i%3) {
					changed++
				}
			}
			if changed < runs/4 {
				t.Errorf("%s changed only %d of %d edges", k.name, changed, runs)
			}
		})
	}
}

func TestH264LumaEdge(t *testing.T)        { testDeblock(t, &deblockKernels[0]) }
func TestH264LumaEdgeIntra(t *testing.T)   { testDeblock(t, &deblockKernels[1]) }
func TestH264ChromaEdge(t *testing.T)      { testDeblock(t, &deblockKernels[2]) }
func TestH264ChromaEdgeIntra(t *testing.T) { testDeblock(t, &deblockKernels[3]) }

func fuzzDeblock(f *testing.F, k *deblockKernel) {
	f.Add(uint64(1))
	f.Fuzz(func(t *testing.T, seed uint64) {
		for _, on := range []bool{true, false} {
			withAVX2(on, func() {
				checkDeblock(t, rand.New(rand.NewPCG(seed, 11)), k, int(seed%3))
			})
		}
	})
}

func FuzzH264LumaEdge(f *testing.F)        { fuzzDeblock(f, &deblockKernels[0]) }
func FuzzH264LumaEdgeIntra(f *testing.F)   { fuzzDeblock(f, &deblockKernels[1]) }
func FuzzH264ChromaEdge(f *testing.F)      { fuzzDeblock(f, &deblockKernels[2]) }
func FuzzH264ChromaEdgeIntra(f *testing.F) { fuzzDeblock(f, &deblockKernels[3]) }

// randIDCTCoeffs fills c as a stream's residual makes it, mostly small and
// sparse, or anywhere in 16 bits, or anywhere in int32.
func randIDCTCoeffs(r *rand.Rand, c []int32) {
	mode := r.IntN(8)
	for i := range c {
		switch mode {
		case 0:
			c[i] = int32(r.Uint32())
		case 1:
			c[i] = []int32{math.MaxInt32, math.MinInt32, math.MaxInt32 - 31, math.MinInt32 + 1, -1, 1 << 30, -1 << 30, 0}[r.IntN(8)]
		case 2, 3:
			c[i] = int32(int16(r.Uint32()))
		default:
			if r.IntN(3) == 0 {
				c[i] = int32(r.IntN(4097) - 2048)
			} else {
				c[i] = 0
			}
		}
	}
}

// checkH264IDCT adds a random 4×4 or 8×8 transform with H264IDCT4Add or
// H264IDCT8Add, near the ends of the buffer as checkDeblock's guard
// places it, and checks it against the reference.
func checkH264IDCT(t *testing.T, r *rand.Rand, n, guard int) {
	t.Helper()
	stride := n + r.IntN(40)
	if r.IntN(8) == 0 {
		stride = r.IntN(n)
	}
	o := 0
	if guard != 2 {
		o = r.IntN(3) * r.IntN(2*stride+1)
	}
	size := o + (n-1)*stride + n
	if guard == 0 {
		size += r.IntN(3) * r.IntN(100)
	}
	var p []byte
	switch guard {
	case 1:
		p = guarded(t, size)
	case 2:
		p = guardedFront(t, size)
	default:
		p = make([]byte, size)
	}
	for i := range p {
		p[i] = byte(r.Uint32())
	}
	if r.IntN(4) == 0 {
		for i := range p {
			p[i] = []byte{0, 1, 254, 255}[r.IntN(4)]
		}
	}
	want := bytes.Clone(p)
	if n == 4 {
		var c [16]int32
		randIDCTCoeffs(r, c[:])
		c0 := c
		H264IDCT4Add(p, o, stride, &c)
		h264IDCT4AddRef(want, o, stride, &c0)
		if c != c0 {
			t.Fatalf("H264IDCT4Add changed its coefficients")
		}
		if !bytes.Equal(p, want) {
			t.Fatalf("H264IDCT4Add at %d, stride %d, coefficients %v: differs from the reference", o, stride, c)
		}
		return
	}
	var c [64]int32
	randIDCTCoeffs(r, c[:])
	c0 := c
	H264IDCT8Add(p, o, stride, &c)
	h264IDCT8AddRef(want, o, stride, &c0)
	if c != c0 {
		t.Fatalf("H264IDCT8Add changed its coefficients")
	}
	if !bytes.Equal(p, want) {
		t.Fatalf("H264IDCT8Add at %d, stride %d, coefficients %v: differs from the reference", o, stride, c)
	}
}

func TestH264IDCTAdd(t *testing.T) {
	for _, on := range []bool{true, false} {
		withAVX2(on, func() {
			r := rand.New(rand.NewPCG(3, 4))
			for i := range 4000 {
				checkH264IDCT(t, r, 4<<(i&1), i%3)
			}
		})
	}
}

func FuzzH264IDCT4Add(f *testing.F) { fuzzIDCT(f, 4) }
func FuzzH264IDCT8Add(f *testing.F) { fuzzIDCT(f, 8) }

func fuzzIDCT(f *testing.F, n int) {
	f.Add(uint64(1))
	f.Fuzz(func(t *testing.T, seed uint64) {
		for _, on := range []bool{true, false} {
			withAVX2(on, func() {
				checkH264IDCT(t, rand.New(rand.NewPCG(seed, 13)), n, int(seed%3))
			})
		}
	})
}

// The benchmarks filter every edge of a strip of 80 macroblocks, 16 rows
// of them, with the parameters of QP 32 and boundary strength 2 (normal)
// or 4 (intra), copying the strip back before each pass.

const benchMBs = 80

func benchDeblock(b *testing.B, mb int, f func(p []byte, stride int) int) {
	r := rand.New(rand.NewPCG(5, 6))
	stride := mb*benchMBs + 32
	p := make([]byte, stride*(mb+8))
	randFilterPlane(r, p, stride)
	p0 := bytes.Clone(p)
	edges := 0
	for b.Loop() {
		b.StopTimer()
		copy(p, p0)
		b.StartTimer()
		edges = f(p, stride)
	}
	b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N*edges), "ns/edge")
}

// deblockStrip runs edge on every vertical (v) or horizontal edge of the
// strip, 4 samples apart in each macroblock of size mb, and returns their
// number.
func deblockStrip(p []byte, stride, mb int, v bool, edge func(p []byte, o, xs, ys int)) int {
	n := 0
	for m := range benchMBs {
		for e := 0; e < mb; e += 4 {
			if v {
				edge(p, 4*stride+16+m*mb+e, 1, stride)
			} else {
				edge(p, (4+e)*stride+16+m*mb, stride, 1)
			}
			n++
		}
	}
	return n
}

func benchDeblockKernel(b *testing.B, mb int, edge func(p []byte, o, xs, ys int)) {
	b.Run("V", func(b *testing.B) {
		benchDeblock(b, mb, func(p []byte, stride int) int { return deblockStrip(p, stride, mb, true, edge) })
	})
	b.Run("H", func(b *testing.B) {
		benchDeblock(b, mb, func(p []byte, stride int) int { return deblockStrip(p, stride, mb, false, edge) })
	})
}

var benchTC0 = [4]int8{1, 1, 1, 1}

func BenchmarkH264LumaEdge(b *testing.B) {
	benchDeblockKernel(b, 16, func(p []byte, o, xs, ys int) { H264LumaEdge(p, o, xs, ys, 36, 9, &benchTC0) })
}

func BenchmarkH264LumaEdgeRef(b *testing.B) {
	benchDeblockKernel(b, 16, func(p []byte, o, xs, ys int) { h264LumaEdgeRef(p, o, xs, ys, 36, 9, &benchTC0) })
}

func BenchmarkH264LumaEdgeIntra(b *testing.B) {
	benchDeblockKernel(b, 16, func(p []byte, o, xs, ys int) { H264LumaEdgeIntra(p, o, xs, ys, 16, 36, 9) })
}

func BenchmarkH264LumaEdgeIntraRef(b *testing.B) {
	benchDeblockKernel(b, 16, func(p []byte, o, xs, ys int) { h264LumaEdgeIntraRef(p, o, xs, ys, 16, 36, 9) })
}

func BenchmarkH264ChromaEdge(b *testing.B) {
	benchDeblockKernel(b, 8, func(p []byte, o, xs, ys int) { H264ChromaEdge(p, o, xs, ys, 2, 36, 9, &benchTC0) })
}

func BenchmarkH264ChromaEdgeRef(b *testing.B) {
	benchDeblockKernel(b, 8, func(p []byte, o, xs, ys int) { h264ChromaEdgeRef(p, o, xs, ys, 2, 36, 9, &benchTC0) })
}

func BenchmarkH264ChromaEdgeIntra(b *testing.B) {
	benchDeblockKernel(b, 8, func(p []byte, o, xs, ys int) { H264ChromaEdgeIntra(p, o, xs, ys, 8, 36, 9) })
}

func BenchmarkH264ChromaEdgeIntraRef(b *testing.B) {
	benchDeblockKernel(b, 8, func(p []byte, o, xs, ys int) { h264ChromaEdgeIntraRef(p, o, xs, ys, 8, 36, 9) })
}

// benchIDCT adds 64 blocks of residual, as a stream's quantizer leaves it,
// across a strip.
func benchIDCT(b *testing.B, n int, add func(dst []byte, o, stride int, c []int32)) {
	r := rand.New(rand.NewPCG(7, 8))
	const blocks = 64
	stride := n * blocks
	dst := make([]byte, stride*n)
	for i := range dst {
		dst[i] = byte(r.Uint32())
	}
	d0 := bytes.Clone(dst)
	c := make([]int32, blocks*n*n)
	for i := range c {
		if r.IntN(3) == 0 {
			c[i] = int32(r.IntN(1025) - 512)
		}
	}
	for b.Loop() {
		copy(dst, d0)
		for k := range blocks {
			add(dst, k*n, stride, c[k*n*n:(k+1)*n*n])
		}
	}
	b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N*blocks), "ns/block")
}

func BenchmarkH264IDCT4Add(b *testing.B) {
	benchIDCT(b, 4, func(dst []byte, o, stride int, c []int32) { H264IDCT4Add(dst, o, stride, (*[16]int32)(c)) })
}

func BenchmarkH264IDCT4AddRef(b *testing.B) {
	benchIDCT(b, 4, func(dst []byte, o, stride int, c []int32) { h264IDCT4AddRef(dst, o, stride, (*[16]int32)(c)) })
}

func BenchmarkH264IDCT8Add(b *testing.B) {
	benchIDCT(b, 8, func(dst []byte, o, stride int, c []int32) { H264IDCT8Add(dst, o, stride, (*[64]int32)(c)) })
}

func BenchmarkH264IDCT8AddRef(b *testing.B) {
	benchIDCT(b, 8, func(dst []byte, o, stride int, c []int32) { h264IDCT8AddRef(dst, o, stride, (*[64]int32)(c)) })
}
