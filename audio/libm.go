package audio

import "math"

// logf, log10f, acosf and cosf return what glibc 2.39's x86-64 FMA
// builds return, which Chrome's audio code calls on CPUs with FMA.

var logfTab = [16][2]float64{
	{0x1.661ec79f8f3bep+0, -0x1.57bf7808caadep-2},
	{0x1.571ed4aaf883dp+0, -0x1.2bef0a7c06ddbp-2},
	{0x1.49539f0f010bp+0, -0x1.01eae7f513a67p-2},
	{0x1.3c995b0b80385p+0, -0x1.b31d8a68224e9p-3},
	{0x1.30d190c8864a5p+0, -0x1.6574f0ac07758p-3},
	{0x1.25e227b0b8eap+0, -0x1.1aa2bc79c81p-3},
	{0x1.1bb4a4a1a343fp+0, -0x1.a4e76ce8c0e5ep-4},
	{0x1.12358f08ae5bap+0, -0x1.1973c5a611cccp-4},
	{0x1.0953f419900a7p+0, -0x1.252f438e10c1ep-5},
	{0x1p+0, 0x0p+0},
	{0x1.e608cfd9a47acp-1, 0x1.aa5aa5df25984p-5},
	{0x1.ca4b31f026aap-1, 0x1.c5e53aa362eb4p-4},
	{0x1.b2036576afce6p-1, 0x1.526e57720db08p-3},
	{0x1.9c2d163a1aa2dp-1, 0x1.bc2860d22477p-3},
	{0x1.886e6037841edp-1, 0x1.1058bc8a07ee1p-2},
	{0x1.767dcf5534862p-1, 0x1.4043057b6ee09p-2},
}

var logfPoly = [3]float64{-0x1.00ea348b88334p-2, 0x1.5575b0be00b6ap-2, -0x1.ffffef20a4123p-2}

const logfLn2 = 0x1.62e42fefa39efp-1

func logf(x float32) float32 {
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
	k := int32(tmp) >> 23
	iz := ix - (tmp & (0x1ff << 23))
	invc, logc := logfTab[i][0], logfTab[i][1]
	z := float64(math.Float32frombits(iz))
	r := math.FMA(z, invc, -1)
	y0 := math.FMA(float64(k), logfLn2, logc)
	r2 := r * r
	y := math.FMA(logfPoly[1], r, logfPoly[2])
	y = math.FMA(logfPoly[0], r2, y)
	y = math.FMA(y, r2, y0+r)
	return float32(y)
}

// log10f is glibc's log10f, which is built without FMA but calls the FMA
// logf.
func log10f(x float32) float32 {
	const (
		two25   = 3.3554432000e+07
		ivln10  = float32(4.3429449201e-01)
		log10Hi = float32(3.0102920532e-01)
		log10Lo = float32(7.9034151668e-07)
	)
	hx := int32(math.Float32bits(x))
	k := int32(0)
	if hx < 0x00800000 {
		if hx&0x7fffffff == 0 {
			return float32(math.Inf(-1))
		}
		if hx < 0 {
			return float32(math.NaN())
		}
		k -= 25
		x *= two25
		hx = int32(math.Float32bits(x))
	}
	if hx >= 0x7f800000 {
		return x + x
	}
	k += (hx >> 23) - 127
	i := int32(uint32(k) & 0x80000000 >> 31)
	hx = (hx & 0x007fffff) | ((0x7f - i) << 23)
	y := float32(k + i)
	x = math.Float32frombits(uint32(hx))
	z := float32(y*log10Lo) + float32(ivln10*logf(x))
	return z + float32(y*log10Hi)
}

// acosf is glibc 2.39's acosf (the fdlibm float kernel).
func acosf(x float32) float32 {
	const (
		pi     = float32(3.1415925026e+00)
		pio2Hi = float32(1.5707962513e+00)
		pio2Lo = float32(7.5497894159e-08)
		pS0    = float32(1.6666667163e-01)
		pS1    = float32(-3.2556581497e-01)
		pS2    = float32(2.0121252537e-01)
		pS3    = float32(-4.0055535734e-02)
		pS4    = float32(7.9153501429e-04)
		pS5    = float32(3.4793309169e-05)
		qS1    = float32(-2.4033949375e+00)
		qS2    = float32(2.0209457874e+00)
		qS3    = float32(-6.8828397989e-01)
		qS4    = float32(7.7038154006e-02)
	)
	poly := func(z float32) float32 {
		p := float32(z * (pS0 + float32(z*(pS1+float32(z*(pS2+float32(z*(pS3+float32(z*(pS4+float32(z*pS5)))))))))))
		q := 1 + float32(z*(qS1+float32(z*(qS2+float32(z*(qS3+float32(z*qS4)))))))
		return p / q
	}
	hx := int32(math.Float32bits(x))
	ix := hx & 0x7fffffff
	switch {
	case ix == 0x3f800000:
		if hx > 0 {
			return 0
		}
		return pi + 2*pio2Lo
	case ix > 0x3f800000:
		return float32(math.NaN())
	case ix < 0x3f000000:
		if ix <= 0x32800000 {
			return pio2Hi + pio2Lo
		}
		r := poly(x * x)
		return pio2Hi - (x - (pio2Lo - float32(x*r)))
	case hx < 0:
		z := (1 + x) * 0.5
		s := float32(math.Sqrt(float64(z)))
		r := poly(z)
		w := float32(r*s) - pio2Lo
		return pi - 2*(s+w)
	}
	z := (1 - x) * 0.5
	s := float32(math.Sqrt(float64(z)))
	df := math.Float32frombits(math.Float32bits(s) & 0xfffff000)
	c := (z - float32(df*df)) / (s + df)
	r := poly(z)
	w := float32(r*s) + c
	return 2 * (df + w)
}

// sincosfTab is glibc's __sincosf_table: the cosine polynomial c0 to c4
// and the sine polynomial s1 to s3, the second with the cosine negated.
var sincosfTab = [2][8]float64{
	{0x1p0, -0x1.ffffffd0c621cp-2, 0x1.55553e1068f19p-5, -0x1.6c087e89a359dp-10, 0x1.99343027bf8c3p-16,
		-0x1.555545995a603p-3, 0x1.1107605230bc4p-7, -0x1.994eb3774cf24p-13},
	{-0x1p0, 0x1.ffffffd0c621cp-2, -0x1.55553e1068f19p-5, 0x1.6c087e89a359dp-10, -0x1.99343027bf8c3p-16,
		-0x1.555545995a603p-3, 0x1.1107605230bc4p-7, -0x1.994eb3774cf24p-13},
}

var invPio4 = [24]uint32{
	0xa2, 0xa2f9, 0xa2f983, 0xa2f9836e, 0xf9836e4e, 0x836e4e44, 0x6e4e4415, 0x4e441529,
	0x441529fc, 0x1529fc27, 0x29fc2757, 0xfc2757d1, 0x2757d1f5, 0x57d1f534, 0xd1f534dd, 0xf534ddc0,
	0x34ddc0db, 0xddc0db62, 0xc0db6295, 0xdb629599, 0x6295993c, 0x95993c43, 0x993c4390, 0x3c439041,
}

// sinfPoly is glibc's sinf_poly: the sine polynomial for an even n, the
// cosine one for an odd.
func sinfPoly(x, x2 float64, p *[8]float64, n int) float32 {
	if n&1 == 0 {
		x3 := x * x2
		s1 := math.FMA(x2, p[7], p[6])
		x7 := x3 * x2
		s := math.FMA(x3, p[5], x)
		return float32(math.FMA(x7, s1, s))
	}
	x4 := x2 * x2
	c2 := math.FMA(x2, p[4], p[3])
	c1 := math.FMA(x2, p[1], p[0])
	x6 := x4 * x2
	c := math.FMA(x4, p[2], c1)
	return float32(math.FMA(x6, c2, c))
}

// cosf is glibc's cosf.
func cosf(y float32) float32 {
	sign := [4]float64{1, -1, -1, 1}
	top := func(f float32) uint32 { return math.Float32bits(f) >> 20 & 0x7ff }
	x := float64(y)
	switch t := top(y); {
	case t < top(0x1.921FB6p-1):
		if t < top(0x1p-12) {
			return 1
		}
		return sinfPoly(x, x*x, &sincosfTab[0], 1)
	case t < top(120):
		r := x * 0x1.45F306DC9C883p+23
		n := int(int32(r)+0x800000) >> 24
		x = math.FMA(-float64(n), 0x1.921FB54442D18p0, x)
		s := sign[n&3]
		return sinfPoly(x*s, x*x, &sincosfTab[n>>1&1], n^1)
	case t < top(float32(math.Inf(1))):
		xi := math.Float32bits(y)
		arr := invPio4[xi>>26&15:]
		shift := xi >> 23 & 7
		xi = (xi&0xffffff | 0x800000) << shift
		res0 := uint64(xi * arr[0])
		res1 := uint64(xi) * uint64(arr[4])
		res2 := uint64(xi) * uint64(arr[8])
		res0 = res2>>32 | res0<<32
		res0 += res1
		n := (res0 + 1<<61) >> 62
		res0 -= n << 62
		xr := float64(int64(res0)) * 0x1.921FB54442D18p-62
		q := int(n) + int(math.Float32bits(y)>>31)
		return sinfPoly(xr*sign[q&3], xr*xr, &sincosfTab[q>>1&1], int(n)^1)
	}
	return float32(math.NaN())
}
