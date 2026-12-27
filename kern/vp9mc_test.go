package kern

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"testing"
)

// vp9Filters are VP9's regular, smooth, sharp and bilinear filters
// (vp9_filter.c), the copy filter first in each.
var vp9Filters = [4][16][8]int16{
	{{0, 0, 0, 128, 0, 0, 0, 0}, {0, 1, -5, 126, 8, -3, 1, 0}, {-1, 3, -10, 122, 18, -6, 2, 0}, {-1, 4, -13, 118, 27, -9, 3, -1}, {-1, 4, -16, 112, 37, -11, 4, -1}, {-1, 5, -18, 105, 48, -14, 4, -1}, {-1, 5, -19, 97, 58, -16, 5, -1}, {-1, 6, -19, 88, 68, -18, 5, -1}, {-1, 6, -19, 78, 78, -19, 6, -1}, {-1, 5, -18, 68, 88, -19, 6, -1}, {-1, 5, -16, 58, 97, -19, 5, -1}, {-1, 4, -14, 48, 105, -18, 5, -1}, {-1, 4, -11, 37, 112, -16, 4, -1}, {-1, 3, -9, 27, 118, -13, 4, -1}, {0, 2, -6, 18, 122, -10, 3, -1}, {0, 1, -3, 8, 126, -5, 1, 0}},
	{{0, 0, 0, 128, 0, 0, 0, 0}, {-3, -1, 32, 64, 38, 1, -3, 0}, {-2, -2, 29, 63, 41, 2, -3, 0}, {-2, -2, 26, 63, 43, 4, -4, 0}, {-2, -3, 24, 62, 46, 5, -4, 0}, {-2, -3, 21, 60, 49, 7, -4, 0}, {-1, -4, 18, 59, 51, 9, -4, 0}, {-1, -4, 16, 57, 53, 12, -4, -1}, {-1, -4, 14, 55, 55, 14, -4, -1}, {-1, -4, 12, 53, 57, 16, -4, -1}, {0, -4, 9, 51, 59, 18, -4, -1}, {0, -4, 7, 49, 60, 21, -3, -2}, {0, -4, 5, 46, 62, 24, -3, -2}, {0, -4, 4, 43, 63, 26, -2, -2}, {0, -3, 2, 41, 63, 29, -2, -2}, {0, -3, 1, 38, 64, 32, -1, -3}},
	{{0, 0, 0, 128, 0, 0, 0, 0}, {-1, 3, -7, 127, 8, -3, 1, 0}, {-2, 5, -13, 125, 17, -6, 3, -1}, {-3, 7, -17, 121, 27, -10, 5, -2}, {-4, 9, -20, 115, 37, -13, 6, -2}, {-4, 10, -23, 108, 48, -16, 8, -3}, {-4, 10, -24, 100, 59, -19, 9, -3}, {-4, 11, -24, 90, 70, -21, 10, -4}, {-4, 11, -23, 80, 80, -23, 11, -4}, {-4, 10, -21, 70, 90, -24, 11, -4}, {-3, 9, -19, 59, 100, -24, 10, -4}, {-3, 8, -16, 48, 108, -23, 10, -4}, {-2, 6, -13, 37, 115, -20, 9, -4}, {-2, 5, -10, 27, 121, -17, 7, -3}, {-1, 3, -6, 17, 125, -13, 5, -2}, {0, 1, -3, 8, 127, -7, 3, -1}},
	{{0, 0, 0, 128, 0, 0, 0, 0}, {0, 0, 0, 120, 8, 0, 0, 0}, {0, 0, 0, 112, 16, 0, 0, 0}, {0, 0, 0, 104, 24, 0, 0, 0}, {0, 0, 0, 96, 32, 0, 0, 0}, {0, 0, 0, 88, 40, 0, 0, 0}, {0, 0, 0, 80, 48, 0, 0, 0}, {0, 0, 0, 72, 56, 0, 0, 0}, {0, 0, 0, 64, 64, 0, 0, 0}, {0, 0, 0, 56, 72, 0, 0, 0}, {0, 0, 0, 48, 80, 0, 0, 0}, {0, 0, 0, 40, 88, 0, 0, 0}, {0, 0, 0, 32, 96, 0, 0, 0}, {0, 0, 0, 24, 104, 0, 0, 0}, {0, 0, 0, 16, 112, 0, 0, 0}, {0, 0, 0, 8, 120, 0, 0, 0}},
}

// vp9ConvCase runs one call of the VP9 convolution kernel v (0 across,
// 1 down) on random planes and checks it against the reference.
func vp9ConvCase(t testing.TB, r *rand.Rand, v int, f *[8]int16, w, h int, avg bool) {
	before, after, above, below := 3, 4+16, 0, 0
	if v == 1 {
		before, after, above, below = 0, 8, 3, 4
	}
	ss := w + before + after + r.IntN(40)
	so := above*ss + before
	src := make([]byte, so+(h-1+below)*ss+w+after)
	randMCPlane(r, src)
	ds := w + r.IntN(40)
	dst := make([]byte, (h-1)*ds+w)
	randMCPlane(r, dst)
	want := bytes.Clone(dst)
	if v == 0 {
		VP9ConvH(dst, 0, ds, src, so, ss, f, w, h, avg)
		vp9ConvHRef(want, 0, ds, src, so, ss, f, w, h, avg)
	} else {
		VP9ConvV(dst, 0, ds, src, so, ss, f, w, h, avg)
		vp9ConvVRef(want, 0, ds, src, so, ss, f, w, h, avg)
	}
	if !bytes.Equal(dst, want) {
		for i := range dst {
			if dst[i] != want[i] {
				t.Fatalf("kernel %d filter %v %dx%d avg %v: sample %d,%d is %d, want %d", v, *f, w, h, avg, i%ds, i/ds, dst[i], want[i])
			}
		}
	}
}

// TestVP9Conv runs every VP9 filter through both kernels at every block
// width, on planes of runs of 0 and 255 that drive the sums to their
// extremes as well as on ordinary ones.
func TestVP9Conv(t *testing.T) {
	r := rand.New(rand.NewPCG(9, 9))
	for _, kind := range vp9Filters {
		for i := range kind {
			for _, w := range []int{4, 8, 16, 32, 64} {
				for v := range 2 {
					for range 4 {
						vp9ConvCase(t, r, v, &kind[i], w, 1+r.IntN(64), r.IntN(2) == 0)
					}
				}
			}
		}
	}
}

func FuzzVP9Conv(f *testing.F) {
	f.Add(uint64(1), uint8(0), uint8(0), uint8(0), uint8(0))
	f.Add(uint64(2), uint8(1), uint8(37), uint8(3), uint8(15))
	f.Fuzz(func(t *testing.T, seed uint64, v, filter, w, h uint8) {
		r := rand.New(rand.NewPCG(seed, 1))
		k := &vp9Filters[filter/16%4][filter%16]
		vp9ConvCase(t, r, int(v&1), k, []int{4, 8, 16, 32, 64, 1, 2, 24}[w%8], 1+int(h)%64, w&8 != 0)
	})
}

func BenchmarkVP9Conv(b *testing.B) {
	src := make([]byte, 80*80)
	dst := make([]byte, 64*64)
	randMCPlane(rand.New(rand.NewPCG(1, 2)), src)
	f := &vp9Filters[0][5]
	for _, w := range []int{8, 16, 64} {
		for v, name := range []string{"H", "V"} {
			for asm := range 2 {
				b.Run(fmt.Sprintf("%s%d/asm%d", name, w, asm), func(b *testing.B) {
					for range b.N {
						switch {
						case v == 0 && asm == 1:
							VP9ConvH(dst, 0, 64, src, 3*80+3, 80, f, w, w, false)
						case v == 0:
							vp9ConvHRef(dst, 0, 64, src, 3*80+3, 80, f, w, w, false)
						case asm == 1:
							VP9ConvV(dst, 0, 64, src, 3*80+3, 80, f, w, w, false)
						default:
							vp9ConvVRef(dst, 0, 64, src, 3*80+3, 80, f, w, w, false)
						}
					}
				})
			}
		}
	}
}
