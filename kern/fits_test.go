package kern

import (
	"math"
	"testing"
)

func TestFits(t *testing.T) {
	for _, c := range []struct {
		n, step, width, length int
		want                   bool
	}{
		{0, 0, 0, 0, true},
		{1, 0, 4, 4, true},
		{1, 0, 5, 4, false},
		{3, 10, 4, 24, true},
		{3, 10, 4, 23, false},
		{math.MaxInt/15 + 2, 15, 16, 1 << 20, false},
		{2, math.MaxInt, 4, 1 << 20, false},
		{math.MaxInt, math.MaxInt, math.MaxInt, math.MaxInt, false},
		{5, -1, 4, 100, false},
	} {
		if got := fits(c.n, c.step, c.width, c.length); got != c.want {
			t.Errorf("fits(%d, %d, %d, %d) = %v", c.n, c.step, c.width, c.length, got)
		}
	}
}
