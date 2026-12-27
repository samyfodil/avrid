package kern

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"
)

// vp9IdctHiCase is vp9IdctCase on samples of bd bits.
func vp9IdctHiCase(t testing.TB, r *rand.Rand, n, bd int) {
	stride := n + r.IntN(16)
	p := make([]uint16, stride*(n-1)+n+r.IntN(4))
	for i := range p {
		p[i] = uint16(r.IntN(1 << bd))
	}
	coef := make([]int32, n*n)
	scale := []int64{1 << 6, 1 << 12, 1 << 18, 1 << 25, 1 << 31}[r.IntN(5)]
	for i := range coef {
		if r.IntN(3) == 0 {
			coef[i] = int32(r.Int64N(2*scale) - scale)
		}
	}
	want := slices.Clone(p)
	VP9Idct16(p, 0, stride, coef, n, bd)
	vp9IdctHiRef(want, stride, coef, n, 1<<bd-1)
	for i := range p {
		if p[i] != want[i] {
			t.Fatalf("n %d bd %d coef %v: sample %d,%d is %d, want %d", n, bd, coef, i%stride, i/stride, p[i], want[i])
		}
	}
}

func TestVP9Idct16(t *testing.T) {
	for _, on := range []bool{true, false} {
		withAVX2(on, func() {
			r := rand.New(rand.NewPCG(6, 6))
			for range 20000 {
				vp9IdctHiCase(t, r, 4<<r.IntN(2), []int{8, 10, 12}[r.IntN(3)])
			}
		})
	}
}

func FuzzVP9Idct16(f *testing.F) {
	f.Add(uint64(1), uint8(0))
	f.Add(uint64(2), uint8(3))
	f.Fuzz(func(t *testing.T, seed uint64, k uint8) {
		vp9IdctHiCase(t, rand.New(rand.NewPCG(seed, 4)), 4<<(k&1), []int{10, 12}[k>>1&1])
	})
}

func BenchmarkVP9Idct16(b *testing.B) {
	p := make([]uint16, 64*8)
	r := rand.New(rand.NewPCG(1, 1))
	for _, n := range []int{4, 8} {
		coef := make([]int32, n*n)
		for i := range coef {
			coef[i] = int32(r.IntN(4096) - 2048)
		}
		b.Run(fmt.Sprintf("%d/asm", n), func(b *testing.B) {
			for range b.N {
				VP9Idct16(p, 0, 64, coef, n, 10)
			}
		})
		b.Run(fmt.Sprintf("%d/ref", n), func(b *testing.B) {
			for range b.N {
				vp9IdctHiRef(p, 64, coef, n, 1023)
			}
		})
	}
}
