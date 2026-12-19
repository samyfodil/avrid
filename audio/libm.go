package audio

import "math"

// log2f, exp2f, logf, log10f, powf and acosf return what glibc 2.39's
// x86-64 FMA builds return, which Chrome's audio code calls on CPUs with
// FMA.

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

func exp2f(x float32) float32 {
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

// powf is glibc's powf in its FMA build.
func powf(x, y float32) float32 {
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
