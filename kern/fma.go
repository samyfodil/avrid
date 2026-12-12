package kern

import "math"

// FMA32 is a*b+c rounded once to float32, as a CPU's fused multiply-add
// and Skia's mad give it, where float32(math.FMA(...)) rounds twice and
// can tie the wrong way. The product is exact in float64. The sum can only
// round wrong to float32 where it lands on a tie, whose low 28 bits are
// zero; there it is moved a float64 step toward its error t, which
// rounding to float32 then leaves right. An infinite s, whose t is NaN,
// steps down to the largest float64, which is infinite as a float32. It
// is written to stay within Go's inlining budget.
func FMA32(a, b, c float32) float32 {
	p := float64(a) * float64(b)
	s := p + float64(c)
	if u := math.Float64bits(s); u<<36 == 0 {
		v := s - p
		if t := (p - (s - v)) + (float64(c) - v); t != 0 {
			if t*s > 0 {
				u += 2
			}
			s = math.Float64frombits(u - 1)
		}
	}
	return float32(s)
}
