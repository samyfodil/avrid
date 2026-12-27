package kern

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"testing"
)

// vp9IdctCase adds the inverse DCT of random coefficients, small as a
// stream's or of any size, to a random block, with the kernel and with
// the reference.
func vp9IdctCase(t testing.TB, r *rand.Rand, n int) {
	stride := n + r.IntN(16)
	p := make([]byte, stride*(n-1)+n+r.IntN(4))
	for i := range p {
		p[i] = byte(r.IntN(256))
	}
	coef := make([]int32, n*n)
	scale := []int64{1 << 6, 1 << 10, 1 << 15, 1 << 20, 1 << 31}[r.IntN(5)]
	for i := range coef {
		if r.IntN(3) == 0 {
			coef[i] = int32(r.Int64N(2*scale) - scale)
		}
	}
	want := bytes.Clone(p)
	VP9Idct(p, 0, stride, coef, n)
	vp9IdctRef(want, stride, coef, n)
	if !bytes.Equal(p, want) {
		for i := range p {
			if p[i] != want[i] {
				t.Fatalf("n %d coef %v: sample %d,%d is %d, want %d", n, coef, i%stride, i/stride, p[i], want[i])
			}
		}
	}
}

func TestVP9Idct(t *testing.T) {
	for _, on := range []bool{true, false} {
		withAVX2(on, func() {
			r := rand.New(rand.NewPCG(5, 5))
			for range 20000 {
				vp9IdctCase(t, r, 4<<r.IntN(2))
			}
		})
	}
}

func FuzzVP9Idct(f *testing.F) {
	f.Add(uint64(1), uint8(0))
	f.Add(uint64(2), uint8(1))
	f.Fuzz(func(t *testing.T, seed uint64, k uint8) {
		vp9IdctCase(t, rand.New(rand.NewPCG(seed, 3)), 4<<(k&1))
	})
}

func BenchmarkVP9Idct(b *testing.B) {
	p := make([]byte, 64*8)
	r := rand.New(rand.NewPCG(1, 1))
	for _, n := range []int{4, 8} {
		coef := make([]int32, n*n)
		for i := range coef {
			coef[i] = int32(r.IntN(512) - 256)
		}
		b.Run(fmt.Sprintf("%d/asm", n), func(b *testing.B) {
			for range b.N {
				VP9Idct(p, 0, 64, coef, n)
			}
		})
		b.Run(fmt.Sprintf("%d/ref", n), func(b *testing.B) {
			for range b.N {
				vp9IdctRef(p, 64, coef, n)
			}
		})
	}
}
