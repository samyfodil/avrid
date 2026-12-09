package kern

import (
	"bytes"
	"math"
	"math/rand/v2"
	"testing"
)

func TestGaussLines(t *testing.T) {
	r := rand.New(rand.NewPCG(7, 8))
	for range 3000 {
		d := 2 + r.IntN(60)
		div := d * d * d
		border := 3 * ((d - 1) / 2)
		if d%2 == 0 {
			div += d * d
			border = 3*(d/2) - 1
		}
		factor := uint64(math.Round(1 / float64(div) * (1 << 32)))
		half := uint32(div+1) >> 1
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
		got, want := make([]byte, len(src)), make([]byte, len(src))
		ring := make([]uint32, 3*d*l)
		GaussLines(got, src, n, step, l, d, border, factor, half, ring)
		p := d - 1
		q := p + 1 - d%2
		sc := gaussScratch{}
		for k := range l {
			sc.s2[k] = half
		}
		ring2 := make([]uint32, (2*p+q)*l)
		gaussLinesRef(want, src, n, step, l, p, q, border, factor, ring2, &sc)
		if !bytes.Equal(got, want) {
			i := firstDiff(got, want)
			t.Fatalf("d %d n %d l %d step %d: byte %d got %d, want %d", d, n, l, step, i, got[i], want[i])
		}
	}
}
