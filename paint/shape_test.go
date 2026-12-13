package paint

import (
	"bytes"
	"math/rand/v2"
	"testing"
)

// boxMaskRef is boxMask one pixel at a time.
func boxMaskRef(mask []byte, x0, bx0, bx1, hx0, hx1 int) {
	for i := range mask {
		x := x0 + i
		var v byte
		if x >= bx0 && x < bx1 && (x < hx0 || x >= hx1) {
			v = 255
		}
		mask[i] = v
	}
}

func TestBoxMask(t *testing.T) {
	r := rand.New(rand.NewPCG(11, 12))
	for range 50000 {
		n := r.IntN(80)
		if r.IntN(20) == 0 {
			n = len(opaque) + r.IntN(3*len(opaque))
		}
		x0 := r.IntN(200) - 100
		at := func() int { return x0 - 10 + r.IntN(n+20) }
		bx0, bx1, hx0, hx1 := at(), at(), at(), at()
		if r.IntN(3) == 0 {
			hx0, hx1 = bx1, bx1
		}
		got, want := make([]byte, n), make([]byte, n)
		for i := range got {
			got[i] = byte(r.IntN(256))
		}
		boxMask(got, x0, bx0, bx1, hx0, hx1)
		boxMaskRef(want, x0, bx0, bx1, hx0, hx1)
		if !bytes.Equal(got, want) {
			t.Fatalf("%d at %d, box %d..%d, hole %d..%d: got %v, want %v", n, x0, bx0, bx1, hx0, hx1, got, want)
		}
	}
}

func BenchmarkBoxMask(b *testing.B) {
	mask := make([]byte, 1200)
	b.Run("go", func(b *testing.B) {
		for b.Loop() {
			boxMaskRef(mask, 100, 110, 1250, 300, 900)
		}
	})
	b.Run("new", func(b *testing.B) {
		for b.Loop() {
			boxMask(mask, 100, 110, 1250, 300, 900)
		}
	})
}
