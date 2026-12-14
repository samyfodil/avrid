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

// sincosf holds glibc's sinf and cosf polynomials, the cosine's negated in
// the second.
type sincosf struct {
	sign               [4]float64
	hpiInv, hpi        float64
	c0, c1, c2, c3, c4 float64
	s1, s2, s3         float64
}

var sincosfTable = [2]sincosf{
	{[4]float64{1, -1, -1, 1}, 0x1.45F306DC9C883p+23, 0x1.921FB54442D18p0,
		0x1p0, -0x1.ffffffd0c621cp-2, 0x1.55553e1068f19p-5, -0x1.6c087e89a359dp-10, 0x1.99343027bf8c3p-16,
		-0x1.555545995a603p-3, 0x1.1107605230bc4p-7, -0x1.994eb3774cf24p-13},
	{[4]float64{1, -1, -1, 1}, 0x1.45F306DC9C883p+23, 0x1.921FB54442D18p0,
		-0x1p0, 0x1.ffffffd0c621cp-2, -0x1.55553e1068f19p-5, 0x1.6c087e89a359dp-10, -0x1.99343027bf8c3p-16,
		-0x1.555545995a603p-3, 0x1.1107605230bc4p-7, -0x1.994eb3774cf24p-13},
}

// invPio4 is 4/π to 192 bits, 8 new bits an entry.
var invPio4 = [24]uint32{
	0xa2, 0xa2f9, 0xa2f983, 0xa2f9836e,
	0xf9836e4e, 0x836e4e44, 0x6e4e4415, 0x4e441529,
	0x441529fc, 0x1529fc27, 0x29fc2757, 0xfc2757d1,
	0x2757d1f5, 0x57d1f534, 0xd1f534dd, 0xf534ddc0,
	0x34ddc0db, 0xddc0db62, 0xc0db6295, 0xdb629599,
	0x6295993c, 0x95993c43, 0x993c4390, 0x3c439041,
}

func abstop12(x float32) uint32 { return math.Float32bits(x) >> 20 & 0x7ff }

// sincosArgs reduces y as glibc's sinf and cosf do: to x within π/4 of a
// multiple n of π/2, x's sign set for its quadrant, and the polynomials for
// it; small is set, with x y, for y within π/4.
func sincosArgs(y float32) (x float64, n int, p *sincosf, small bool) {
	x, p = float64(y), &sincosfTable[0]
	sign := 0
	switch top := abstop12(y); {
	case top < abstop12(0x1.921FB6p-1):
		return x, 0, p, true
	case top < abstop12(120):
		r := float64(x * p.hpiInv)
		n = int((int32(r) + 0x800000) >> 24)
		x = math.FMA(-float64(n), p.hpi, x)
	default:
		xi := math.Float32bits(y)
		sign = int(xi >> 31)
		arr := invPio4[xi>>26&15:]
		m := (xi&0xffffff | 0x800000) << (xi >> 23 & 7)
		res0 := uint64(m * arr[0])
		res1 := uint64(m) * uint64(arr[4])
		res2 := uint64(m) * uint64(arr[8])
		res0 = (res2 >> 32) | res0<<32
		res0 += res1
		q := (res0 + 1<<61) >> 62
		res0 -= q << 62
		x, n = float64(float64(int64(res0))*0x1.921FB54442D18p-62), int(q)
	}
	x *= p.sign[(n+sign)&3]
	if (n+sign)&2 != 0 {
		p = &sincosfTable[1]
	}
	return x, n, p, false
}

// sinfPoly is glibc's sinf_poly, its multiply-adds fused as the build of
// it x86-64 runs on CPUs with FMA fuses them.
func sinfPoly(x, x2 float64, p *sincosf, n int) float32 {
	if n&1 == 0 {
		x3 := float64(x * x2)
		s1 := math.FMA(x2, p.s3, p.s2)
		x7 := float64(x3 * x2)
		s := math.FMA(x3, p.s1, x)
		return float32(math.FMA(x7, s1, s))
	}
	x4 := float64(x2 * x2)
	c2 := math.FMA(x2, p.c4, p.c3)
	c1 := math.FMA(x2, p.c1, p.c0)
	x6 := float64(x4 * x2)
	c := math.FMA(x4, p.c2, c1)
	return float32(math.FMA(x6, c2, c))
}

// Sinf is glibc 2.39's sinf, as x86-64 runs it on a CPU with FMA.
func Sinf(y float32) float32 {
	if abstop12(y) >= abstop12(float32(math.Inf(1))) {
		return y - y
	}
	x, n, p, small := sincosArgs(y)
	if small && abstop12(y) < abstop12(0x1p-12) {
		return y
	}
	return sinfPoly(x, float64(x*x), p, n)
}

// Cosf is glibc 2.39's cosf, as x86-64 runs it on a CPU with FMA.
func Cosf(y float32) float32 {
	if abstop12(y) >= abstop12(float32(math.Inf(1))) {
		return y - y
	}
	x, n, p, small := sincosArgs(y)
	if small && abstop12(y) < abstop12(0x1p-12) {
		return 1
	}
	return sinfPoly(x, float64(x*x), p, n^1)
}
