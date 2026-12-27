package kern

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"
)

// randMCPlane16 fills p with samples of bd bits: random, in runs of 0 and
// the largest, or smooth.
func randMCPlane16(r *rand.Rand, p []uint16, bd int) {
	hi := 1<<bd - 1
	switch r.IntN(3) {
	case 0:
		for i := range p {
			p[i] = uint16(r.IntN(hi + 1))
		}
	case 1:
		for i := range p {
			p[i] = uint16(-r.IntN(2) & hi)
		}
	default:
		v := r.IntN(hi + 1)
		for i := range p {
			v = min(max(v+r.IntN(9)-4, 0), hi)
			p[i] = uint16(v)
		}
	}
}

// vp9Conv16Case runs one call of the 16-bit VP9 convolution kernel v (0
// across, 1 down) and checks it against the reference.
func vp9Conv16Case(t testing.TB, r *rand.Rand, v int, f *[8]int16, w, h int, avg bool, bd int) {
	before, after, above, below := 3, 4+8, 0, 0
	if v == 1 {
		before, after, above, below = 0, 0, 3, 4
	}
	ss := w + before + after + r.IntN(40)
	so := above*ss + before
	src := make([]uint16, so+(h-1+below)*ss+w+after)
	randMCPlane16(r, src, bd)
	ds := w + r.IntN(40)
	dst := make([]uint16, (h-1)*ds+w)
	randMCPlane16(r, dst, bd)
	want := slices.Clone(dst)
	if v == 0 {
		VP9ConvH16(dst, 0, ds, src, so, ss, f, w, h, avg, bd)
		vp9ConvH16Ref(want, 0, ds, src, so, ss, f, w, h, avg, bd)
	} else {
		VP9ConvV16(dst, 0, ds, src, so, ss, f, w, h, avg, bd)
		vp9ConvV16Ref(want, 0, ds, src, so, ss, f, w, h, avg, bd)
	}
	for i := range dst {
		if dst[i] != want[i] {
			t.Fatalf("kernel %d filter %v %dx%d avg %v bd %d: sample %d,%d is %d, want %d", v, *f, w, h, avg, bd, i%ds, i/ds, dst[i], want[i])
		}
	}
}

func TestVP9Conv16(t *testing.T) {
	r := rand.New(rand.NewPCG(9, 16))
	for _, kind := range vp9Filters {
		for i := range kind {
			for _, w := range []int{4, 8, 16, 32, 64} {
				for v := range 2 {
					for range 3 {
						vp9Conv16Case(t, r, v, &kind[i], w, 1+r.IntN(64), r.IntN(2) == 0, []int{10, 12}[r.IntN(2)])
					}
				}
			}
		}
	}
}

func FuzzVP9Conv16(f *testing.F) {
	f.Add(uint64(1), uint8(0), uint8(0), uint8(0), uint8(0))
	f.Add(uint64(2), uint8(1), uint8(37), uint8(3), uint8(15))
	f.Fuzz(func(t *testing.T, seed uint64, v, filter, w, h uint8) {
		r := rand.New(rand.NewPCG(seed, 16))
		k := &vp9Filters[filter/16%4][filter%16]
		vp9Conv16Case(t, r, int(v&1), k, []int{4, 8, 16, 32, 64, 1, 2, 24}[w%8], 1+int(h)%64, w&8 != 0, 10+2*int(v>>1&1))
	})
}

func BenchmarkVP9Conv16(b *testing.B) {
	src := make([]uint16, 80*80)
	dst := make([]uint16, 64*64)
	randMCPlane16(rand.New(rand.NewPCG(1, 2)), src, 10)
	f := &vp9Filters[0][5]
	for _, w := range []int{8, 16, 64} {
		for v, name := range []string{"H", "V"} {
			for asm := range 2 {
				b.Run(fmt.Sprintf("%s%d/asm%d", name, w, asm), func(b *testing.B) {
					for range b.N {
						switch {
						case v == 0 && asm == 1:
							VP9ConvH16(dst, 0, 64, src, 3*80+3, 80, f, w, w, false, 10)
						case v == 0:
							vp9ConvH16Ref(dst, 0, 64, src, 3*80+3, 80, f, w, w, false, 10)
						case asm == 1:
							VP9ConvV16(dst, 0, 64, src, 3*80+3, 80, f, w, w, false, 10)
						default:
							vp9ConvV16Ref(dst, 0, 64, src, 3*80+3, 80, f, w, w, false, 10)
						}
					}
				})
			}
		}
	}
}
