package style

import "math"

// Blink's color conversions, in its float steps, for the stops it gives
// Skia a gradient interpolated in a space other than sRGB: each stop is
// converted to the space and back to sRGB, unclamped.

type vec3 [3]float32

type mat3 [3]vec3

// apply matches skcms::Matrix3x3_apply.
func (m *mat3) apply(v vec3) vec3 {
	var r vec3
	for i := range 3 {
		r[i] = float32(float32(m[i][0]*v[0])+float32(m[i][1]*v[1])) + float32(m[i][2]*v[2])
	}
	return r
}

// invert matches skcms_Matrix3x3_invert, which works in doubles.
func (m *mat3) invert() mat3 {
	a00, a01, a02 := float64(m[0][0]), float64(m[1][0]), float64(m[2][0])
	a10, a11, a12 := float64(m[0][1]), float64(m[1][1]), float64(m[2][1])
	a20, a21, a22 := float64(m[0][2]), float64(m[1][2]), float64(m[2][2])
	b0 := float64(a00*a11) - float64(a01*a10)
	b1 := float64(a00*a12) - float64(a02*a10)
	b2 := float64(a01*a12) - float64(a02*a11)
	b3, b4, b5 := a20, a21, a22
	det := float64(float64(b0*b5)-float64(b1*b4)) + float64(b2*b3)
	inv := 1 / det
	b0, b1, b2, b3, b4, b5 = b0*inv, b1*inv, b2*inv, b3*inv, b4*inv, b5*inv
	var d mat3
	d[0][0] = float32(float64(a11*b5) - float64(a12*b4))
	d[1][0] = float32(float64(a02*b4) - float64(a01*b5))
	d[2][0] = float32(b2)
	d[0][1] = float32(float64(a12*b3) - float64(a10*b5))
	d[1][1] = float32(float64(a00*b5) - float64(a02*b3))
	d[2][1] = float32(-b1)
	d[0][2] = float32(float64(a10*b4) - float64(a11*b3))
	d[1][2] = float32(float64(a01*b3) - float64(a00*b4))
	d[2][2] = float32(b0)
	return d
}

// concat matches skcms_Matrix3x3_concat: a·b.
func concat(a, b *mat3) mat3 {
	var m mat3
	for r := range 3 {
		for c := range 3 {
			m[r][c] = float32(float32(a[r][0]*b[0][c])+float32(a[r][1]*b[1][c])) + float32(a[r][2]*b[2][c])
		}
	}
	return m
}

// tf is a transfer function as skcms holds one: g, a, b, c, d, e, f.
type tf [7]float32

var (
	tfSRGB = tf{2.4, float32(1 / 1.055), float32(0.055 / 1.055), float32(1 / 12.92), 0.04045, 0, 0}
	// tfSRGBInv matches skcms_TransferFunction_invert's inverse of tfSRGB,
	// worked out with its approximate powf.
	tfSRGBInv = tf{0.416666657, 1.137283325, 0, 12.920000076, 0.003130805, -0.054969788, 0}
	// tfSRGBExactInv is the inverse Chromium works out with std::pow.
	tfSRGBExactInv = invertExact(&tfSRGB)
)

func powf(x, y float32) float32 { return float32(math.Pow(float64(x), float64(y))) }

// eval matches Chromium's skcms::TransferFunction_eval, with std::pow.
func (t *tf) eval(x float32) float32 {
	sign := float32(1)
	if x < 0 {
		sign = -1
	}
	ax := abs32(x)
	if ax <= t[4] {
		return sign * (float32(t[3]*ax) + t[6])
	}
	base := max(float32(t[1]*ax)+t[2], 0)
	if t[0] == 1 {
		return sign * (base + t[5])
	}
	return sign * (powf(base, t[0]) + t[5])
}

// invertExact matches Chromium's skcms::TransferFunction_invert.
func invertExact(src *tf) tf { return invertTF(src, powf, (*tf).eval) }

// skcmsInvert matches skcms_TransferFunction_invert, with skcms's
// approximate powf, as Skia inverts a color space's transfer function.
func skcmsInvert(src *tf) tf { return invertTF(src, skcmsPowf, (*tf).skcmsEval) }

func invertTF(src *tf, powf func(x, y float32) float32, eval func(*tf, float32) float32) tf {
	var inv tf
	inv[4] = float32(src[3]*src[4]) + src[6]
	if inv[4] > 0 {
		inv[3] = 1 / src[3]
		inv[6] = -src[6] / src[3]
	}
	k := powf(src[1], -src[0])
	inv[0] = 1 / src[0]
	inv[1] = k
	inv[2] = float32(-k * src[5])
	inv[5] = -src[2] / src[1]
	if float32(inv[1]*inv[4])+inv[2] < 0 {
		inv[2] = -inv[1] * inv[4]
	}
	s := eval(src, 1)
	sign := float32(1)
	if s < 0 {
		sign = -1
	}
	s *= sign
	if s < inv[4] {
		inv[6] = 1 - float32(float32(sign*inv[3])*s)
	} else {
		inv[5] = 1 - float32(sign*powf(float32(inv[1]*s)+inv[2], inv[0]))
	}
	return inv
}

// skcmsEval matches skcms_TransferFunction_eval, with skcms's approximate
// powf.
func (t *tf) skcmsEval(x float32) float32 {
	sign := float32(1)
	if x < 0 {
		sign = -1
	}
	x *= sign
	if x < t[4] {
		return sign * (float32(t[3]*x) + t[6])
	}
	return sign * (skcmsPowf(float32(t[1]*x)+t[2], t[0]) + t[5])
}

func skcmsPowf(x, y float32) float32 {
	if x <= 0 {
		return 0
	}
	if x == 1 {
		return 1
	}
	return skcmsExp2(float32(skcmsLog2(x) * y))
}

func skcmsLog2(x float32) float32 {
	bits := int32(math.Float32bits(x))
	e := float32(float32(bits) * (1.0 / (1 << 23)))
	m := math.Float32frombits(uint32(bits)&0x007fffff | 0x3f000000)
	return float32(float32(e-124.225514990)-float32(1.498030302*m)) - float32(1.725879990/float32(0.3520887068+m))
}

func skcmsExp2(x float32) float32 {
	if x > 128 {
		return float32(math.Inf(1))
	} else if x < -127 {
		return 0
	}
	fract := x - float32(math.Floor(float64(x)))
	fbits := float32(1<<23) * (float32(float32(x+121.274057500)-float32(1.490129070*fract)) + float32(27.728023300/float32(4.84252568-fract)))
	if fbits >= float32(math.MaxInt32) {
		return float32(math.Inf(1))
	} else if fbits < 0 {
		return 0
	}
	return math.Float32frombits(uint32(int32(fbits)))
}

var (
	// gamutSRGB matches SkNamedGamut::kSRGB, from the ICC profile's 16.16 fixed
	// point.
	gamutSRGB = mat3{
		{0x6FA2 / 65536.0, 0x6299 / 65536.0, 0x24A0 / 65536.0},
		{0x38F5 / 65536.0, 0xB785 / 65536.0, 0x0F84 / 65536.0},
		{0x0390 / 65536.0, 0x18DA / 65536.0, 0xB6CF / 65536.0},
	}
	gamutSRGBInv = gamutSRGB.invert()
	xyzD65ToLMS  = mat3{
		{0.8190224432164319, 0.3619062562801221, -0.12887378261216414},
		{0.0329836671980271, 0.9292868468965546, 0.03614466816999844},
		{0.048177199566046255, 0.26423952494422764, 0.6335478258136937},
	}
	xyzD65ToLMSInv = xyzD65ToLMS.invert()
	oklabToLMS     = mat3{
		{0.99999999845051981432, 0.39633779217376785678, 0.21580375806075880339},
		{1.0000000088817607767, -0.1055613423236563494, -0.063854174771705903402},
		{1.0000000546724109177, -0.089484182094965759684, -1.2914855378640917399},
	}
	oklabToLMSInv = oklabToLMS.invert()
	d65ToD50      = adaptToD50(0.3127, 0.3290)
	d65ToD50Inv   = d65ToD50.invert()

	// The gamuts and transfer functions of SkNamedGamut and
	// SkNamedTransferFn Blink converts color() spaces with.
	gamutDisplayP3 = mat3{
		{0.515102, 0.291965, 0.157153},
		{0.241182, 0.692236, 0.0665819},
		{-0.00104941, 0.0418818, 0.784378},
	}
	gamutAdobeRGB = mat3{
		{0x9c18 / 65536.0, 0x348d / 65536.0, 0x2631 / 65536.0},
		{0x4fa5 / 65536.0, 0xa02c / 65536.0, 0x102f / 65536.0},
		{0x04fc / 65536.0, 0x0f95 / 65536.0, 0xbe9c / 65536.0},
	}
	gamutRec2020 = mat3{
		{0.673459, 0.165661, 0.125100},
		{0.279033, 0.675338, 0.0456288},
		{-0.00193139, 0.0299794, 0.797162},
	}
	gamutProPhoto = primariesToD50(0.7347, 0.2653, 0.1596, 0.8404, 0.0366, 0.0001, 0.34567, 0.35850)
	gamutXYZ      = mat3{{1, 0, 0}, {0, 1, 0}, {0, 0, 1}}
	tfLinear      = tf{1, 1, 0, 0, 0, 0, 0}
	tf2Dot2       = tf{2.2, 1, 0, 0, 0, 0, 0}
	tfProPhoto    = tf{1.8, 1, 0, 0, 0, 0, 0}
	tfRec2020     = tf{2.22222, 0.909672, 0.0903276, 0.222222, 0.0812429, 0, 0}
)

// primariesToD50 matches skcms_PrimariesToXYZD50: the matrix from linear
// RGB of primaries (rx, ry), (gx, gy), (bx, by) and white point (wx, wy)
// to XYZ D50.
func primariesToD50(rx, ry, gx, gy, bx, by, wx, wy float32) mat3 {
	p := mat3{{rx, gx, bx}, {ry, gy, by}, {1 - rx - ry, 1 - gx - gy, 1 - bx - by}}
	inv := p.invert()
	w := inv.apply(vec3{wx / wy, 1, (1 - wx - wy) / wy})
	d := mat3{{w[0], 0, 0}, {0, w[1], 0}, {0, 0, w[2]}}
	toXYZ := concat(&p, &d)
	adapt := adaptToD50(wx, wy)
	return concat(&adapt, &toXYZ)
}

// rgbSpace is the gamut and transfer function of color() space sp but
// sRGB, as Blink's GetSkColorSpaceParams gives them; ok if it is one.
func rgbSpace(sp uint8) (m mat3, t tf, ok bool) {
	switch sp {
	case SpaceSRGBLinear:
		return gamutSRGB, tfLinear, true
	case SpaceDisplayP3:
		return gamutDisplayP3, tfSRGB, true
	case SpaceA98RGB:
		return gamutAdobeRGB, tf2Dot2, true
	case SpaceProPhotoRGB:
		return gamutProPhoto, tfProPhoto, true
	case SpaceRec2020:
		return gamutRec2020, tfRec2020, true
	case SpaceXYZD50:
		return gamutXYZ, tfLinear, true
	case SpaceXYZD65:
		return d65ToD50, tfLinear, true
	}
	return mat3{}, tf{}, false
}

// SkiaRGB is how Skia's raster pipeline takes a gradient's colors between
// sRGB and RGB interpolation space sp, as SkColorSpaceXformSteps does: sp's
// transfer function and skcms's inverse of it, and the matrices from
// linear sRGB to linear sp and back, column-major as its matrix_3x3 stage
// takes them. ok is false for other spaces.
func SkiaRGB(sp uint8) (t, inv [7]float32, from, to [9]float32, ok bool) {
	switch sp {
	case SpaceDisplayP3, SpaceA98RGB, SpaceProPhotoRGB, SpaceRec2020:
	default:
		return t, inv, from, to, false
	}
	m, f, _ := rgbSpace(sp)
	mInv := m.invert()
	fm, tm := concat(&mInv, &gamutSRGB), concat(&gamutSRGBInv, &m)
	for r := range 3 {
		for c := range 3 {
			from[c*3+r], to[c*3+r] = fm[r][c], tm[r][c]
		}
	}
	return f, skcmsInvert(&f), from, to, true
}

// rgbSpaceNamed is the color() space but sRGB named name, or 0.
func rgbSpaceNamed(name []byte) uint8 {
	switch {
	case equalFold(name, "srgb-linear"):
		return SpaceSRGBLinear
	case equalFold(name, "display-p3"):
		return SpaceDisplayP3
	case equalFold(name, "a98-rgb"):
		return SpaceA98RGB
	case equalFold(name, "prophoto-rgb"):
		return SpaceProPhotoRGB
	case equalFold(name, "rec2020"):
		return SpaceRec2020
	case equalFold(name, "xyz-d50"):
		return SpaceXYZD50
	case equalFold(name, "xyz"), equalFold(name, "xyz-d65"):
		return SpaceXYZD65
	}
	return 0
}

// xyzD50ToRGB is XYZ D50 color c in RGB color() space sp, as Blink's
// ConvertToColorSpace converts it.
func xyzD50ToRGB(sp uint8, c vec3) vec3 {
	m, t, _ := rgbSpace(sp)
	if m != gamutXYZ {
		inv := m.invert()
		c = inv.apply(c)
	}
	if t != tfLinear {
		inv := invertExact(&t)
		for i := range c {
			c[i] = inv.eval(c[i])
		}
	}
	return c
}

// adaptToXYZD50 matches skcms_AdaptToXYZD50: Bradford adaptation from white
// point (wx, wy) to D50.
func adaptToD50(wx, wy float32) mat3 {
	w := vec3{wx / wy, 1, (1 - wx - wy) / wy}
	d50 := vec3{0.96422, 1, 0.82521}
	toLMS := mat3{{0.8951, 0.2664, -0.1614}, {-0.7502, 1.7135, 0.0367}, {0.0389, -0.0685, 1.0296}}
	fromLMS := mat3{{0.9869929, -0.1470543, 0.1599627}, {0.4323053, 0.5183603, 0.0492912}, {-0.0085287, 0.0400428, 0.9684867}}
	src, dst := toLMS.apply(w), toLMS.apply(d50)
	m := mat3{{dst[0] / src[0], 0, 0}, {0, dst[1] / src[1], 0}, {0, 0, dst[2] / src[2]}}
	m = concat(&m, &toLMS)
	return concat(&fromLMS, &m)
}

func srgbToXYZD50(c vec3) vec3 {
	for i := range c {
		c[i] = tfSRGB.eval(c[i])
	}
	return gamutSRGB.apply(c)
}

func xyzD50ToSRGB(c vec3) vec3 {
	c = gamutSRGBInv.apply(c)
	for i := range c {
		c[i] = tfSRGBExactInv.eval(c[i])
	}
	return c
}

const d50X, d50Y, d50Z = float32(0.9642), float32(1), float32(0.8251)

func labToXYZD50(l, a, b float32) vec3 {
	y := (l + 16) / 116
	x := y + a/500
	z := y - b/200
	inv := func(t float32) float32 {
		if t <= float32(24.0/116) {
			return float32(108.0/841) * (t - float32(16.0/116))
		}
		return float32(t*t) * t
	}
	return vec3{inv(x) * d50X, inv(y) * d50Y, inv(z) * d50Z}
}

// labDelta is (24/116)³, each step rounded to float.
var labDelta = func() float32 {
	d := float32(24.0 / 116)
	return d * d * d
}()

func xyzD50ToLab(c vec3) vec3 {
	f := func(t float32) float32 {
		if t <= labDelta {
			return float32(float32(841.0/108)*t) + float32(16.0/116)
		}
		return powf(t, float32(1.0)/3)
	}
	x, y, z := f(c[0]/d50X), f(c[1]/d50Y), f(c[2]/d50Z)
	return vec3{float32(116*y) - 16, 500 * (x - y), 200 * (y - z)}
}

func oklabToXYZD50(l, a, b float32) vec3 {
	lms := oklabToLMS.apply(vec3{l, a, b})
	for i := range lms {
		lms[i] = float32(lms[i]*lms[i]) * lms[i]
	}
	xyz := xyzD65ToLMSInv.apply(lms)
	return d65ToD50.apply(xyz)
}

func xyzD50ToOklab(c vec3) vec3 {
	lms := xyzD65ToLMS.apply(d65ToD50Inv.apply(c))
	for i := range lms {
		if lms[i] < 0 {
			lms[i] = -powf(-lms[i], float32(1.0)/3)
		} else {
			lms[i] = powf(lms[i], float32(1.0)/3)
		}
	}
	return oklabToLMSInv.apply(lms)
}

func lchToLab(l, c, h float32) vec3 {
	r := float32(h*float32(math.Pi)) / 180
	return vec3{l, c * float32(math.Cos(float64(r))), c * float32(math.Sin(float64(r)))}
}

func labToLch(l, a, b float32) vec3 {
	c := float32(math.Sqrt(float64(float32(a*a) + float32(b*b))))
	h := float32(float32(math.Atan2(float64(b), float64(a)))*180) / float32(math.Pi)
	return vec3{l, c, h}
}

// unitDegrees matches Blink's AngleToUnitCircleDegrees.
func unitDegrees(h float32) float32 {
	return float32(math.Mod(float64(float32(math.Mod(float64(h), 360))+360), 360))
}

// srcColor is a stop's color as Blink keeps it: legacy sRGB, 0 to 1, or
// the parameters of a lab(), lch(), oklab() or oklch() color.
type srcColor struct {
	space uint8 // SpaceSRGB for legacy colors, spaceModernSRGB for color(srgb)
	p     vec3
}

// spaceModernSRGB is the space of an sRGB color that is not a legacy one,
// as a color-mix() is, which a gradient interpolates in Oklab by default.
const spaceModernSRGB = 255

func (s srcColor) toXYZD50() vec3 {
	switch s.space {
	case SpaceLab:
		return labToXYZD50(s.p[0], s.p[1], s.p[2])
	case SpaceLch:
		lab := lchToLab(s.p[0], s.p[1], s.p[2])
		return labToXYZD50(lab[0], lab[1], lab[2])
	case SpaceOklab:
		return oklabToXYZD50(s.p[0], s.p[1], s.p[2])
	case SpaceOklch:
		lab := lchToLab(s.p[0], s.p[1], s.p[2])
		return oklabToXYZD50(lab[0], lab[1], lab[2])
	}
	if m, t, ok := rgbSpace(s.space); ok {
		c := s.p
		for i := range c {
			c[i] = t.eval(c[i])
		}
		return m.apply(c)
	}
	return srgbToXYZD50(s.p)
}

func (s srcColor) toSRGB() vec3 {
	switch s.space {
	case SpaceSRGB, spaceModernSRGB:
		return s.p
	case SpaceSRGBLinear:
		// Blink's ToSRGB, with skcms's inverse of the sRGB curve.
		c := s.p
		for i := range c {
			c[i] = tfSRGBInv.skcmsEval(c[i])
		}
		return c
	}
	return xyzD50ToSRGB(s.toXYZD50())
}

// stopSRGB is the sRGB color Blink gives Skia for a stop of color s in a
// gradient interpolated in space: s converted to the space, then back.
func stopSRGB(s srcColor, space uint8) vec3 {
	if s.space == space {
		return s.toSRGB()
	}
	switch space {
	case SpaceSRGBLinear:
		c := gamutSRGBInv.apply(s.toXYZD50())
		for i := range c {
			c[i] = tfSRGBInv.skcmsEval(c[i])
		}
		return c
	case SpaceLab:
		var lab vec3
		if s.space == SpaceLch {
			lab = lchToLab(s.p[0], s.p[1], s.p[2])
		} else {
			lab = xyzD50ToLab(s.toXYZD50())
		}
		return srcColor{SpaceLab, lab}.toSRGB()
	case SpaceOklab:
		var lab vec3
		if s.space == SpaceOklch {
			lab = lchToLab(s.p[0], s.p[1], s.p[2])
		} else {
			lab = xyzD50ToOklab(s.toXYZD50())
		}
		return srcColor{SpaceOklab, lab}.toSRGB()
	case SpaceLch:
		lab := s.p
		if s.space != SpaceLab {
			lab = xyzD50ToLab(s.toXYZD50())
		}
		lch := labToLch(lab[0], lab[1], lab[2])
		lch[2] = unitDegrees(lch[2])
		return srcColor{SpaceLch, lch}.toSRGB()
	case SpaceDisplayP3, SpaceA98RGB, SpaceProPhotoRGB, SpaceRec2020, SpaceXYZD50, SpaceXYZD65:
		return srcColor{space, xyzD50ToRGB(space, s.toXYZD50())}.toSRGB()
	case SpaceOklch:
		if s.space == SpaceOklab {
			return srcColor{SpaceOklch, labToLch(s.p[0], s.p[1], s.p[2])}.toSRGB()
		}
		lab := xyzD50ToOklab(s.toXYZD50())
		lch := labToLch(lab[0], lab[1], lab[2])
		lch[2] = unitDegrees(lch[2])
		return srcColor{SpaceOklch, lch}.toSRGB()
	}
	return s.toSRGB()
}

func abs32(v float32) float32 { return float32(math.Abs(float64(v))) }
