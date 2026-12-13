package kern

import (
	"bytes"
	"math/rand/v2"
	"testing"
)

func randBytes(r *rand.Rand, b []byte) {
	for i := range b {
		switch r.IntN(4) {
		case 0:
			b[i] = 0
		case 1:
			b[i] = 255
		default:
			b[i] = byte(r.IntN(256))
		}
	}
}

func checkMorph(t *testing.T, r *rand.Rand, n, step, rad int, dilate bool) {
	t.Helper()
	size := (n-1)*step + 4
	src := guarded(t, size)
	randBytes(r, src)
	got, want := guardedFront(t, size), make([]byte, size)
	randBytes(r, want)
	copy(got, want)
	gh, ghRef := guarded(t, 8*n), make([]byte, 8*n)
	MorphLine(got, src, n, step, rad, dilate, gh)
	morphLineRef(want, src, n, step, rad, dilate, ghRef)
	if !bytes.Equal(got, want) {
		t.Fatalf("MorphLine n=%d step=%d r=%d dilate=%v differs", n, step, rad, dilate)
	}
}

func TestMorphLine(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for n := 1; n <= 70; n++ {
		for _, rad := range []int{1, 2, 3, 5, 17, n - 1, n, n + 3} {
			for _, step := range []int{4, 12} {
				checkMorph(t, r, n, step, rad, true)
				checkMorph(t, r, n, step, rad, false)
			}
		}
	}
	for _, n := range []int{chunk - 1, chunk, chunk + 1, 2*chunk + 37} {
		for _, rad := range []int{1, 4, 100, chunk + 5} {
			checkMorph(t, r, n, 4, rad, true)
			checkMorph(t, r, n, 8, rad, false)
		}
	}
}

func FuzzMorphLine(f *testing.F) {
	f.Add([]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12}, uint8(1), uint8(4), true)
	f.Fuzz(func(t *testing.T, src []byte, rad, step uint8, dilate bool) {
		st := 4 + int(step)%16
		n := 1 + max(len(src)-4, 0)/st
		if len(src) < 4 {
			return
		}
		src = src[:(n-1)*st+4]
		got, want := make([]byte, len(src)), make([]byte, len(src))
		MorphLine(got, src, n, st, int(rad), dilate, make([]byte, 8*n))
		morphLineRef(want, src, n, st, int(rad), dilate, make([]byte, 8*n))
		if !bytes.Equal(got, want) {
			t.Fatalf("MorphLine n=%d step=%d r=%d differs", n, st, rad)
		}
	})
}

func BenchmarkMorphLine(b *testing.B) {
	r := rand.New(rand.NewPCG(5, 6))
	const n = 512
	for _, c := range []struct {
		name string
		step int
	}{{"row", 4}, {"column", 4 * n}} {
		src := make([]byte, (n-1)*c.step+4)
		randBytes(r, src)
		dst, gh := make([]byte, len(src)), make([]byte, 8*n)
		b.Run(c.name, func(b *testing.B) {
			b.SetBytes(4 * n)
			for b.Loop() {
				MorphLine(dst, src, n, c.step, 3, true, gh)
			}
		})
		b.Run(c.name+"-ref", func(b *testing.B) {
			b.SetBytes(4 * n)
			for b.Loop() {
				morphLineRef(dst, src, n, c.step, 3, true, gh)
			}
		})
	}
}
