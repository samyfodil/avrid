package kern

import (
	"bytes"
	"math/rand/v2"
	"testing"
)

// av1CdefCase filters a random block, near flat or not, with frame edges
// on random sides, with AV1Cdef and with the reference.
func av1CdefCase(t testing.TB, r *rand.Rand) {
	w, h := 8, 8
	switch r.IntN(3) {
	case 1:
		w, h = 4, 4
	case 2:
		w, h = 4, 8
	}
	var tmp [144]int16
	base, spread := r.IntN(256), 1+r.IntN(256)
	for i := range tmp {
		tmp[i] = int16(min(max(base+r.IntN(spread)-spread/2, 0), 255))
	}
	top, left := r.IntN(6) == 0, r.IntN(6) == 0
	bottom, right := r.IntN(6) == 0, r.IntN(6) == 0
	for i := range h + 4 {
		for j := range w + 4 {
			if top && i < 2 || bottom && i >= h+2 || left && j < 2 || right && j >= w+2 {
				tmp[i*AV1CdefStride+j] = AV1CdefUnavailable
			}
		}
	}
	priStr := r.IntN(16)
	secStr := []int{0, 1, 2, 4}[r.IntN(4)]
	if priStr|secStr == 0 {
		priStr = 1
	}
	damping, dir := 2+r.IntN(5), r.IntN(8)
	ds := w + r.IntN(8)
	dst := make([]byte, ds*h)
	want := make([]byte, ds*h)
	for i := range dst {
		dst[i] = byte(r.IntN(256))
	}
	copy(want, dst)
	AV1Cdef(dst, 0, ds, &tmp, w, h, priStr, secStr, damping, dir)
	av1CdefRef(want, 0, ds, &tmp, w, h, priStr, secStr, damping, dir)
	if !bytes.Equal(dst, want) {
		t.Fatalf("%dx%d pri %d sec %d damping %d dir %d: %v, want %v", w, h, priStr, secStr, damping, dir, dst, want)
	}
}

func TestAV1Cdef(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 5))
	for range 20000 {
		av1CdefCase(t, r)
	}
}

func FuzzAV1Cdef(f *testing.F) {
	f.Add(uint64(1))
	f.Fuzz(func(t *testing.T, seed uint64) {
		av1CdefCase(t, rand.New(rand.NewPCG(seed, 5)))
	})
}

func BenchmarkAV1Cdef(b *testing.B) {
	var tmp [144]int16
	r := rand.New(rand.NewPCG(1, 1))
	for i := range tmp {
		tmp[i] = int16(100 + r.IntN(30))
	}
	dst := make([]byte, 64*8)
	b.Run("asm", func(b *testing.B) {
		for range b.N {
			AV1Cdef(dst, 0, 64, &tmp, 8, 8, 9, 2, 5, 3)
		}
	})
	b.Run("ref", func(b *testing.B) {
		for range b.N {
			av1CdefRef(dst, 0, 64, &tmp, 8, 8, 9, 2, 5, 3)
		}
	})
}
