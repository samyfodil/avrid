package audio

import "math"

// log2f, logf, log10f and acosf return what glibc 2.39's x86-64 FMA
// builds return, which Chrome's audio code calls on CPUs with FMA.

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

func log2f(x float32) float32 {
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
