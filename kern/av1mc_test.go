package kern

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"
)

// av1MCCase predicts a random block of a random plane, smooth or noisy,
// with the kernels and with the reference: single, compound and both
// blends.
func av1MCCase(t testing.TB, r *rand.Rand) {
	sizes := []int{2, 4, 8, 16, 32, 64, 128}
	w, h := sizes[r.IntN(len(sizes))], sizes[r.IntN(len(sizes))]
	if r.IntN(2) == 0 {
		w, h = min(w, 16), min(h, 16)
	}
	ss := w + 8 + r.IntN(40)
	rows := h + 8 + r.IntN(4)
	src := make([]byte, ss*rows)
	if r.IntN(2) == 0 {
		for i := range src {
			src[i] = byte(r.IntN(256))
		}
	} else {
		randMCPlane(r, src)
	}
	so := 3*ss + 3 + r.IntN(2)
	mx, my := r.IntN(16), r.IntN(16)
	if r.IntN(4) == 0 {
		mx = 0
	}
	if r.IntN(4) == 0 {
		my = 0
	}
	fx, fy := r.IntN(6), r.IntN(6)
	mid := make([]int16, AV1MidLen)
	ds := w + r.IntN(9)
	dst := make([]byte, ds*h)
	want := make([]byte, ds*h)
	what := fmt.Sprintf("%dx%d mx %d my %d fx %d fy %d", w, h, mx, my, fx, fy)
	av1Put(dst, 0, ds, src, so, ss, w, h, mx, my, fx, fy, mid, av1Asm())
	av1Put(want, 0, ds, src, so, ss, w, h, mx, my, fx, fy, mid, false)
	if !bytes.Equal(dst, want) {
		t.Fatalf("put %s: %v, want %v", what, dst, want)
	}
	var tmp, tmpWant [2][]int16
	for i := range tmp {
		tmp[i] = make([]int16, w*h)
		tmpWant[i] = make([]int16, w*h)
		av1Prep(tmp[i], src, so+i, ss, w, h, mx, my, fx, fy, mid, av1Asm())
		av1Prep(tmpWant[i], src, so+i, ss, w, h, mx, my, fx, fy, mid, false)
		if !slices.Equal(tmp[i], tmpWant[i]) {
			t.Fatalf("prep %s: %v, want %v", what, tmp[i], tmpWant[i])
		}
	}
	av1Avg(dst, 0, ds, tmp[0], tmp[1], w, h, av1Asm())
	av1Avg(want, 0, ds, tmp[0], tmp[1], w, h, false)
	if !bytes.Equal(dst, want) {
		t.Fatalf("avg %s: %v, want %v", what, dst, want)
	}
	fwd := []int{2, 3, 4, 5, 11, 12, 13, 14}[r.IntN(8)]
	av1WAvg(dst, 0, ds, tmp[0], tmp[1], w, h, fwd, av1Asm())
	av1WAvg(want, 0, ds, tmp[0], tmp[1], w, h, fwd, false)
	if !bytes.Equal(dst, want) {
		t.Fatalf("w_avg %d %s: %v, want %v", fwd, what, dst, want)
	}
}

func TestAV1MC(t *testing.T) {
	r := rand.New(rand.NewPCG(6, 6))
	for range 3000 {
		av1MCCase(t, r)
	}
}

func FuzzAV1MC(f *testing.F) {
	f.Add(uint64(1))
	f.Fuzz(func(t *testing.T, seed uint64) {
		av1MCCase(t, rand.New(rand.NewPCG(seed, 6)))
	})
}

func BenchmarkAV1MC(b *testing.B) {
	src := make([]byte, 160*160)
	randMCPlane(rand.New(rand.NewPCG(1, 1)), src)
	mid := make([]int16, AV1MidLen)
	dst := make([]byte, 160*160)
	tmp := make([]int16, 128*128)
	for _, w := range []int{8, 16, 64} {
		for _, asm := range []bool{true, false} {
			name := "ref"
			if asm {
				name = "asm"
			}
			b.Run(fmt.Sprintf("put%d/%s", w, name), func(b *testing.B) {
				for range b.N {
					av1Put(dst, 0, 160, src, 3*160+3, 160, w, w, 5, 9, 0, 0, mid, asm && av1Asm())
				}
			})
			b.Run(fmt.Sprintf("prep%d/%s", w, name), func(b *testing.B) {
				for range b.N {
					av1Prep(tmp, src, 3*160+3, 160, w, w, 5, 9, 0, 0, mid, asm && av1Asm())
				}
			})
		}
	}
}
