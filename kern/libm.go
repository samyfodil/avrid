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

// Log2f, Exp2f and Powf are glibc 2.39's log2f, exp2f and powf as x86-64
// runs them on CPUs with FMA, where Chrome's Web Audio and FFmpeg's AAC
// decoder call them.

var log2fTab = [16][2]float64{
	{0x1.661ec79f8f3bep+0, -0x1.efec65b963019p-2},
	{0x1.571ed4aaf883dp+0, -0x1.b0b6832d4fca4p-2},
	{0x1.49539f0f010bp+0, -0x1.7418b0a1fb77bp-2},
	{0x1.3c995b0b80385p+0, -0x1.39de91a6dcf7bp-2},
	{0x1.30d190c8864a5p+0, -0x1.01d9bf3f2b631p-2},
	{0x1.25e227b0b8eap+0, -0x1.97c1d1b3b7afp-3},
	{0x1.1bb4a4a1a343fp+0, -0x1.2f9e393af3c9fp-3},
	{0x1.12358f08ae5bap+0, -0x1.960cbbf788d5cp-4},
	{0x1.0953f419900a7p+0, -0x1.a6f9db6475fcep-5},
	{0x1p+0, 0x0p+0},
	{0x1.e608cfd9a47acp-1, 0x1.338ca9f24f53dp-4},
	{0x1.ca4b31f026aap-1, 0x1.476a9543891bap-3},
	{0x1.b2036576afce6p-1, 0x1.e840b4ac4e4d2p-3},
	{0x1.9c2d163a1aa2dp-1, 0x1.40645f0c6651cp-2},
	{0x1.886e6037841edp-1, 0x1.88e9c2c1b9ff8p-2},
	{0x1.767dcf5534862p-1, 0x1.ce0a44eb17bccp-2},
}

var log2fPoly = [4]float64{-0x1.712b6f70a7e4dp-2, 0x1.ecabf496832ep-2, -0x1.715479ffae3dep-1, 0x1.715475f35c8b8p0}

// Log2f is glibc 2.39's log2f in its x86-64 FMA build.
func Log2f(x float32) float32 {
	ix := math.Float32bits(x)
	if ix == 0x3f800000 {
		return 0
	}
	if ix-0x00800000 >= 0x7f800000-0x00800000 {
		switch {
		case ix*2 == 0:
			return float32(math.Inf(-1))
		case ix == 0x7f800000:
			return x
		case ix&0x80000000 != 0 || ix*2 >= 0xff000000:
			return float32(math.NaN())
		}
		ix = math.Float32bits(x * 0x1p23)
		ix -= 23 << 23
	}
	const off = 0x3f330000
	tmp := ix - off
	i := (tmp >> (23 - 4)) % 16
	top := tmp & 0xff800000
	iz := ix - top
	k := int32(tmp) >> 23
	invc, logc := log2fTab[i][0], log2fTab[i][1]
	z := float64(math.Float32frombits(iz))
	r := math.FMA(z, invc, -1)
	y0 := logc + float64(k)
	r2 := r * r
	y := math.FMA(log2fPoly[1], r, log2fPoly[2])
	y = math.FMA(log2fPoly[0], r2, y)
	p := math.FMA(log2fPoly[3], r, y0)
	y = math.FMA(y, r2, p)
	return float32(y)
}

var exp2fTab = [32]uint64{
	0x3ff0000000000000, 0x3fefd9b0d3158574, 0x3fefb5586cf9890f, 0x3fef9301d0125b51,
	0x3fef72b83c7d517b, 0x3fef54873168b9aa, 0x3fef387a6e756238, 0x3fef1e9df51fdee1,
	0x3fef06fe0a31b715, 0x3feef1a7373aa9cb, 0x3feedea64c123422, 0x3feece086061892d,
	0x3feebfdad5362a27, 0x3feeb42b569d4f82, 0x3feeab07dd485429, 0x3feea47eb03a5585,
	0x3feea09e667f3bcd, 0x3fee9f75e8ec5f74, 0x3feea11473eb0187, 0x3feea589994cce13,
	0x3feeace5422aa0db, 0x3feeb737b0cdc5e5, 0x3feec49182a3f090, 0x3feed503b23e255d,
	0x3feee89f995ad3ad, 0x3feeff76f2fb5e47, 0x3fef199bdd85529c, 0x3fef3720dcef9069,
	0x3fef5818dcfba487, 0x3fef7c97337b9b5f, 0x3fefa4afa2a490da, 0x3fefd0765b6e4540,
}

var exp2fPoly = [3]float64{0x1.c6af84b912394p-5, 0x1.ebfce50fac4f3p-3, 0x1.62e42ff0c52d6p-1}

// Exp2f is glibc 2.39's exp2f in its x86-64 FMA build.
func Exp2f(x float32) float32 {
	xd := float64(x)
	abstop := math.Float32bits(x) >> 20 & 0x7ff
	if abstop >= math.Float32bits(128)>>20 {
		switch {
		case x == float32(math.Inf(-1)):
			return 0
		case abstop >= math.Float32bits(float32(math.Inf(1)))>>20:
			return x + x
		case x > 0:
			return float32(math.Inf(1))
		case x <= -150:
			return 0
		}
	}
	const shift = 0x1.8p+52 / 32
	kd := xd + shift
	ki := math.Float64bits(kd)
	kd -= shift
	r := xd - kd
	t := exp2fTab[ki%32]
	t += ki << (52 - 5)
	s := math.Float64frombits(t)
	z := math.FMA(exp2fPoly[0], r, exp2fPoly[1])
	r2 := r * r
	y := math.FMA(exp2fPoly[2], r, 1)
	y = math.FMA(z, r2, y)
	y = y * s
	return float32(y)
}

var powfTab = [16][2]float64{
	{0x1.661ec79f8f3bep+0, -0x1.efec65b963019p-2},
	{0x1.571ed4aaf883dp+0, -0x1.b0b6832d4fca4p-2},
	{0x1.49539f0f010bp+0, -0x1.7418b0a1fb77bp-2},
	{0x1.3c995b0b80385p+0, -0x1.39de91a6dcf7bp-2},
	{0x1.30d190c8864a5p+0, -0x1.01d9bf3f2b631p-2},
	{0x1.25e227b0b8eap+0, -0x1.97c1d1b3b7afp-3},
	{0x1.1bb4a4a1a343fp+0, -0x1.2f9e393af3c9fp-3},
	{0x1.12358f08ae5bap+0, -0x1.960cbbf788d5cp-4},
	{0x1.0953f419900a7p+0, -0x1.a6f9db6475fcep-5},
	{0x1p+0, 0x0p+0},
	{0x1.e608cfd9a47acp-1, 0x1.338ca9f24f53dp-4},
	{0x1.ca4b31f026aap-1, 0x1.476a9543891bap-3},
	{0x1.b2036576afce6p-1, 0x1.e840b4ac4e4d2p-3},
	{0x1.9c2d163a1aa2dp-1, 0x1.40645f0c6651cp-2},
	{0x1.886e6037841edp-1, 0x1.88e9c2c1b9ff8p-2},
	{0x1.767dcf5534862p-1, 0x1.ce0a44eb17bccp-2},
}

var powfPoly = [5]float64{0x1.27616c9496e0bp-2, -0x1.71969a075c67ap-2, 0x1.ec70a6ca7baddp-2, -0x1.7154748bef6c8p-1, 0x1.71547652ab82bp0}

func powfCheckInt(iy uint32) int {
	e := iy >> 23 & 0xff
	switch {
	case e < 0x7f:
		return 0
	case e > 0x7f+23:
		return 2
	case iy&(1<<(0x7f+23-e)-1) != 0:
		return 0
	case iy&(1<<(0x7f+23-e)) != 0:
		return 1
	}
	return 2
}

func zeroInfNaN(ix uint32) bool { return 2*ix-1 >= 2*0x7f800000-1 }

// Powf is glibc 2.39's powf in its x86-64 FMA build.
func Powf(x, y float32) float32 {
	signBias := uint64(0)
	ix, iy := math.Float32bits(x), math.Float32bits(y)
	if ix-0x00800000 >= 0x7f800000-0x00800000 || zeroInfNaN(iy) {
		if zeroInfNaN(iy) {
			switch {
			case 2*iy == 0, ix == 0x3f800000:
				return 1
			case 2*ix > 2*0x7f800000 || 2*iy > 2*0x7f800000:
				return x + y
			case 2*ix == 2*0x3f800000:
				return 1
			case (2*ix < 2*0x3f800000) == (iy&0x80000000 == 0):
				return 0
			}
			return y * y
		}
		if zeroInfNaN(ix) {
			x2 := x * x
			if ix&0x80000000 != 0 && powfCheckInt(iy) == 1 {
				x2 = -x2
			}
			if iy&0x80000000 != 0 {
				return 1 / x2
			}
			return x2
		}
		if ix&0x80000000 != 0 {
			switch powfCheckInt(iy) {
			case 0:
				return float32(math.NaN())
			case 1:
				signBias = 1 << (5 + 11)
			}
			ix &= 0x7fffffff
		}
		if ix < 0x00800000 {
			ix = math.Float32bits(x * 0x1p23)
			ix &= 0x7fffffff
			ix -= 23 << 23
		}
	}
	const off = 0x3f330000
	tmp := ix - off
	i := (tmp >> (23 - 4)) % 16
	top := tmp & 0xff800000
	iz := ix - top
	k := int32(top) >> 23
	invc, logc := powfTab[i][0], powfTab[i][1]
	z := float64(math.Float32frombits(iz))
	r := math.FMA(z, invc, -1)
	y0 := logc + float64(k)
	r2 := r * r
	yy := math.FMA(powfPoly[0], r, powfPoly[1])
	p := math.FMA(powfPoly[2], r, powfPoly[3])
	r4 := r2 * r2
	q := math.FMA(powfPoly[4], r, y0)
	q = math.FMA(p, r2, q)
	logx := math.FMA(yy, r4, q)
	ylogx := float64(float64(y) * logx)
	if math.Float64bits(ylogx)>>47&0xffff >= math.Float64bits(126.0)>>47 {
		if ylogx > 0x1.fffffffd1d571p+6 {
			if signBias != 0 {
				return float32(math.Inf(-1))
			}
			return float32(math.Inf(1))
		}
		if ylogx <= -150.0 {
			if signBias != 0 {
				return float32(math.Copysign(0, -1))
			}
			return 0
		}
	}
	const shift = 0x1.8p+52 / 32
	kd := ylogx + shift
	ki := math.Float64bits(kd)
	kd -= shift
	rr := ylogx - kd
	t := exp2fTab[ki%32]
	t += (ki + signBias) << (52 - 5)
	s := math.Float64frombits(t)
	zz := math.FMA(exp2fPoly[0], rr, exp2fPoly[1])
	rr2 := rr * rr
	yv := math.FMA(exp2fPoly[2], rr, 1)
	yv = math.FMA(zz, rr2, yv)
	return float32(yv * s)
}
