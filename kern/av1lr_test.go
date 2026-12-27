package kern

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"testing"
)

// av1WienerTaps are random Wiener taps in the ranges the AV1 syntax
// codes (5.11.58) and their centre tap (7.17.5).
func av1WienerTaps(r *rand.Rand) *[7]int16 {
	var f [7]int16
	f[0] = int16(-5 + r.IntN(16))
	f[1] = int16(-23 + r.IntN(32))
	f[2] = int16(-17 + r.IntN(64))
	f[3] = 128 - 2*(f[0]+f[1]+f[2])
	f[4], f[5], f[6] = f[2], f[1], f[0]
	return &f
}

func av1WienerCase(t testing.TB, r *rand.Rand) {
	w := 1 + r.IntN(64)
	if r.IntN(3) == 0 {
		w = 1 + r.IntN(400)
	}
	h := 1 + r.IntN(64)
	ss := w + 6 + r.IntN(4)
	src := make([]int16, ss*(h+6)+r.IntN(10))
	base, spread := r.IntN(256), 1+r.IntN(256)
	for i := range src {
		src[i] = int16(min(max(base+r.IntN(spread)-spread/2, 0), 255))
	}
	hf, vf := av1WienerTaps(r), av1WienerTaps(r)
	ds := w + r.IntN(8)
	dst := make([]byte, ds*h)
	want := make([]byte, ds*h)
	mid := make([]int16, w*(h+6))
	av1Wiener(dst, 0, ds, src, ss, w, h, hf, vf, mid, av1Asm())
	av1Wiener(want, 0, ds, src, ss, w, h, hf, vf, mid, false)
	if !bytes.Equal(dst, want) {
		t.Fatalf("%dx%d hf %v vf %v: %v, want %v", w, h, hf, vf, dst, want)
	}
}

func TestAV1Wiener(t *testing.T) {
	r := rand.New(rand.NewPCG(7, 7))
	for range 3000 {
		av1WienerCase(t, r)
	}
}

func FuzzAV1Wiener(f *testing.F) {
	f.Add(uint64(1))
	f.Fuzz(func(t *testing.T, seed uint64) {
		av1WienerCase(t, rand.New(rand.NewPCG(seed, 7)))
	})
}

func BenchmarkAV1Wiener(b *testing.B) {
	r := rand.New(rand.NewPCG(1, 1))
	w, h := 256, 64
	ss := w + 6
	src := make([]int16, ss*(h+6)+8)
	for i := range src {
		src[i] = int16(r.IntN(256))
	}
	hf, vf := av1WienerTaps(r), av1WienerTaps(r)
	dst := make([]byte, w*h)
	mid := make([]int16, w*(h+6))
	for _, asm := range []bool{true, false} {
		b.Run(fmt.Sprintf("asm=%v", asm), func(b *testing.B) {
			for range b.N {
				av1Wiener(dst, 0, w, src, ss, w, h, hf, vf, mid, asm && av1Asm())
			}
		})
	}
}
