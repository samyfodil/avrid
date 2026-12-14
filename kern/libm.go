package kern

import "math"

// Skia converts a gradient's stops into Lab, Oklab and their polar forms
// with the C library's cbrtf and atan2f. Chrome on Linux gets glibc's,
// which are not correctly rounded before glibc 2.41: Cbrtf and Atan2f
// give what glibc 2.39's do, bit for bit.

var cbrtFactor = func() [5]float64 {
	c, s := 1.2599210498948731648, 1.5874010519681994748
	return [5]float64{1 / s, 1 / c, 1, c, s}
}()

// Cbrtf is glibc 2.39's cbrtf: a first guess from a quadratic in the
// mantissa, one Halley step in double, and the exponent's third.
func Cbrtf(x float32) float32 {
	if x == 0 || x != x || math.IsInf(float64(x), 0) {
		return x + x
	}
	xm, xe := math.Frexp(math.Abs(float64(x)))
	u := float32(0.492659620528969547 + float64(float64(0.697570460207922770-float64(0.191502161678719066*xm))*xm))
	t2 := float32(float32(u*u) * u)
	d := float64(t2)
	ym := float32(float64(float64(float64(u)*(d+2*xm))/(2*d+xm)) * cbrtFactor[2+xe%3])
	if x < 0 {
		ym = -ym
	}
	return float32(math.Ldexp(float64(ym), xe/3))
}

const (
	piO4  = float32(7.8539818525e-01)
	piO2  = float32(1.5707963705e+00)
	piF   = float32(3.1415927410e+00)
	piLoF = float32(-8.7422776573e-08)
)

// Atan2f is glibc 2.39's atan2f, the angle of (x, y) in radians.
func Atan2f(y, x float32) float32 {
	hx, hy := int32(math.Float32bits(x)), int32(math.Float32bits(y))
	ix, iy := hx&0x7fffffff, hy&0x7fffffff
	if ix > 0x7f800000 || iy > 0x7f800000 {
		return x + y
	}
	if hx == 0x3f800000 {
		return atanf(y)
	}
	m := (hy>>31)&1 | (hx>>30)&2
	if iy == 0 {
		switch m {
		case 0, 1:
			return y
		case 2:
			return piF
		}
		return -piF
	}
	if ix == 0 {
		if hy < 0 {
			return -piO2
		}
		return piO2
	}
	if ix == 0x7f800000 {
		if iy == 0x7f800000 {
			return [4]float32{piO4, -piO4, 3 * piO4, -3 * piO4}[m]
		}
		return [4]float32{0, float32(math.Copysign(0, -1)), piF, -piF}[m]
	}
	if iy == 0x7f800000 {
		if hy < 0 {
			return -piO2
		}
		return piO2
	}
	var z float32
	switch k := (iy - ix) >> 23; {
	case k > 60:
		z = piO2 + float32(0.5*piLoF)
	case hx < 0 && k < -60:
		z = 0
	default:
		z = atanf(abs32(y / x))
	}
	switch m {
	case 0:
		return z
	case 1:
		return -z
	case 2:
		return piF - (z - piLoF)
	}
	return (z - piLoF) - piF
}

var (
	atanHi = [4]float32{4.6364760399e-01, 7.8539812565e-01, 9.8279368877e-01, 1.5707962513e+00}
	atanLo = [4]float32{5.0121582440e-09, 3.7748947079e-08, 3.4473217170e-08, 7.5497894159e-08}
	atanT  = [11]float32{
		3.3333334327e-01, -2.0000000298e-01, 1.4285714924e-01, -1.1111110449e-01,
		9.0908870101e-02, -7.6918758452e-02, 6.6610731184e-02, -5.8335702866e-02,
		4.9768779427e-02, -3.6531571299e-02, 1.6285819933e-02,
	}
)

// atanf is glibc 2.39's atanf.
func atanf(x float32) float32 {
	hx := int32(math.Float32bits(x))
	ix := hx & 0x7fffffff
	id := -1
	switch {
	case ix >= 0x4c000000:
		if ix > 0x7f800000 {
			return x + x
		}
		if hx > 0 {
			return atanHi[3] + atanLo[3]
		}
		return -atanHi[3] - atanLo[3]
	case ix < 0x3ee00000:
		if ix < 0x31000000 {
			return x
		}
	default:
		x = abs32(x)
		switch {
		case ix < 0x3f300000:
			id, x = 0, float32(float32(2*x)-1)/(2+x)
		case ix < 0x3f980000:
			id, x = 1, (x-1)/(x+1)
		case ix < 0x401c0000:
			id, x = 2, (x-1.5)/float32(1+float32(1.5*x))
		default:
			id, x = 3, -1/x
		}
	}
	z := float32(x * x)
	w := float32(z * z)
	t := atanT
	s1 := float32(w * t[10])
	s1 = float32(w * (t[8] + s1))
	s1 = float32(w * (t[6] + s1))
	s1 = float32(w * (t[4] + s1))
	s1 = float32(w * (t[2] + s1))
	s1 = float32(z * (t[0] + s1))
	s2 := float32(w * t[9])
	s2 = float32(w * (t[7] + s2))
	s2 = float32(w * (t[5] + s2))
	s2 = float32(w * (t[3] + s2))
	s2 = float32(w * (t[1] + s2))
	if id < 0 {
		return x - float32(x*(s1+s2))
	}
	z = atanHi[id] - (float32(float32(x*(s1+s2))-atanLo[id]) - x)
	if hx < 0 {
		return -z
	}
	return z
}

func abs32(v float32) float32 { return math.Float32frombits(math.Float32bits(v) &^ (1 << 31)) }
