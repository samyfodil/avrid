package style

import (
	"math"
	"testing"
)

// TestSinCosDegrees checks that right angles are exact, as Chrome makes
// them, and other angles are the sine and cosine to within an ulp or two.
func TestSinCosDegrees(t *testing.T) {
	for _, c := range []struct{ deg, s, c float64 }{
		{0, 0, 1}, {90, 1, 0}, {180, 0, -1}, {270, -1, 0}, {-90, -1, 0}, {450, 1, 0}, {-450, -1, 0},
	} {
		if s, co := sinCosDegrees(c.deg); s != c.s || co != c.c {
			t.Errorf("%g°: (%g, %g), want (%g, %g)", c.deg, s, co, c.s, c.c)
		}
	}
	for _, d := range []float64{3, 30, 60, 100, 200, 300, -3, -170, 1e9} {
		s, c := sinCosDegrees(d)
		ws, wc := math.Sincos(math.Mod(d, 360) * math.Pi / 180)
		if math.Abs(s-ws) > 1e-15 || math.Abs(c-wc) > 1e-15 {
			t.Errorf("%g°: (%g, %g), want (%g, %g)", d, s, c, ws, wc)
		}
	}
}
