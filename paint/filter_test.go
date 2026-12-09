package paint

import (
	"math/rand/v2"
	"testing"

	"github.com/samyfodil/avrid/kern"
)

// TestGaussPass checks the running sums against the blur they stand for:
// the three boxes convolved into one kernel, each output its sum plus
// half the kernel's total, times the 32-bit reciprocal, shifted down.
func TestGaussPass(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	for _, d := range []int{2, 3, 4, 5, 6, 7, 10, 31, 64, 127, 200, 254} {
		kernel := []uint64{1}
		reach := 0
		for _, b := range kern.GaussBoxes(d) {
			next := make([]uint64, len(kernel)+b[0]+b[1])
			for i, k := range kernel {
				for j := range b[0] + b[1] + 1 {
					next[i+j] += k
				}
			}
			kernel, reach = next, reach+b[0]
		}
		var g gaussPass
		g.init(d, make([]byte, gaussRing(d)))
		for _, n := range []int{1, 5, d, 3 * d, 700} {
			src := make([]byte, n)
			// Three lanes, interleaved, blurred together.
			const l = 3
			lanes := make([]byte, l*n)
			for i := range lanes {
				lanes[i] = byte(rng.IntN(256))
			}
			copy(src, lanes)
			for i := range n {
				lanes[l*i+1] = src[i]
			}
			got := make([]byte, l*n)
			g.lines(got, lanes, n, l, l)
			for i := range n {
				sum := uint64(g.half)
				for k, w := range kernel {
					if j := i + k - reach; j >= 0 && j < n {
						sum += w * uint64(src[j])
					}
				}
				if want := byte(sum * g.factor >> 32); got[l*i+1] != want {
					t.Fatalf("d %d n %d: pixel %d is %d, want %d", d, n, i, got[l*i+1], want)
				}
			}
		}
	}
}
