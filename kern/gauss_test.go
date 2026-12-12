package kern

import (
	"bytes"
	"math/rand/v2"
	"testing"
)

// checkGaussLines blurs the n samples of l lanes of src, step apart, by
// box size d with GaussLines and its reference, and compares them.
func checkGaussLines(t *testing.T, src []byte, n, step, l, d int) {
	t.Helper()
	border, factor, half := GaussParams(d)
	got, want := make([]byte, len(src)), make([]byte, len(src))
	GaussLines(got, src, n, step, l, d, border, factor, half, make([]uint32, 3*d*l))
	p := d - 1
	q := p + 1 - d%2
	sc := gaussScratch{}
	for k := range l {
		sc.s2[k] = half
	}
	gaussLinesRef(want, src, n, step, l, p, q, border, factor, make([]uint32, (2*p+q)*l), &sc)
	if !bytes.Equal(got, want) {
		i := firstDiff(got, want)
		t.Fatalf("d %d n %d l %d step %d: byte %d got %d, want %d", d, n, l, step, i, got[i], want[i])
	}
}

func TestGaussLines(t *testing.T) {
	r := rand.New(rand.NewPCG(7, 8))
	for range 3000 {
		d := 2 + r.IntN(60)
		l := 4 * (1 + r.IntN(8))
		step := l + 4*r.IntN(3)
		n := r.IntN(300)
		src := make([]byte, max(n*step, 1))
		for i := range src {
			src[i] = byte(r.Uint32())
			if r.IntN(3) == 0 {
				src[i] = 255
			}
		}
		checkGaussLines(t, src, n, step, l, d)
	}
}

func FuzzGaussLines(f *testing.F) {
	f.Add([]byte{1, 2, 3, 4, 255, 255, 255, 255, 9, 10, 11, 12}, uint8(3), uint8(1), uint8(0))
	f.Fuzz(func(t *testing.T, src []byte, d, lanes, gap uint8) {
		dd := 2 + int(d)%(GaussMax-1)
		l := 4 * (1 + int(lanes)%8)
		step := l + 4*int(gap%3)
		n := len(src) / step
		if n == 0 {
			return
		}
		checkGaussLines(t, src[:n*step], n, step, l, dd)
	})
}

func BenchmarkGaussLines(b *testing.B) {
	const n, l, d = 512, 32, 21
	src, dst := make([]byte, n*l), make([]byte, n*l)
	for i := range src {
		src[i] = byte(i * 7)
	}
	border, factor, half := GaussParams(d)
	ring := make([]uint32, 3*d*l)
	for b.Loop() {
		GaussLines(dst, src, n, l, l, d, border, factor, half, ring)
	}
}

func BenchmarkGaussLinesRef(b *testing.B) {
	const n, l, d = 512, 32, 21
	src, dst := make([]byte, n*l), make([]byte, n*l)
	for i := range src {
		src[i] = byte(i * 7)
	}
	border, factor, half := GaussParams(d)
	p := d - 1
	q := p + 1 - d%2
	ring := make([]uint32, (2*p+q)*l)
	for b.Loop() {
		clear(ring)
		var sc gaussScratch
		for k := range l {
			sc.s2[k] = half
		}
		gaussLinesRef(dst, src, n, l, l, p, q, border, factor, ring, &sc)
	}
}
