package layout

import (
	"math"

	kernels "github.com/samyfodil/avrid/kern"

	"github.com/samyfodil/avrid/style"
)

// skcms's sRGB transfer function and the inverse it computes for it, as
// g, a, b, c, d, e, f.
var (
	srgbTF    = [7]float32{2.4, float32(1 / 1.055), float32(0.055 / 1.055), float32(1 / 12.92), 0.04045, 0, 0}
	srgbTFInv = [7]float32{0.416666657, 1.137283325, 0, 12.920000076, 0.003130805, -0.054969788, 0}
)

// parametric matches Skia's parametric stage: v through transfer function tf,
// mirrored for negative v.
func parametric(v float32, tf *[7]float32) float32 {
	neg := math.Signbit(float64(v))
	v = abs32(v)
	if v <= tf[4] {
		v = kernels.FMA32(tf[3], v, tf[6])
	} else {
		v = float32(ApproxPowf(kernels.FMA32(tf[1], v, tf[2]), tf[0]) + tf[5])
	}
	if neg {
		v = -v
	}
	return v
}

// ApproxPowf matches Skia's approx_powf: x^y from approximations of log2 and
// exp2 that work on the float's bits.
func ApproxPowf(x, y float32) float32 {
	if x == 0 || x == 1 {
		return x
	}
	bits := math.Float32bits(x)
	e := float32(float32(bits) * (1.0 / (1 << 23)))
	m := math.Float32frombits(bits&0x007fffff | 0x3f000000)
	l := float32(kernels.FMA32(-m, 1.498030302, float32(e-124.225514990)) - float32(1.725879990/float32(0.3520887068+m)))
	p := float32(l * y)
	f := float32(p - float32(math.Floor(float64(p))))
	r := kernels.FMA32(-f, 1.490129070, float32(p+121.274057500))
	r = float32(r + float32(27.728023300/float32(4.84252568-f)))
	r = float32(r * (1 << 23))
	r = min(max(r, 0), float32(0x7f800000))
	return math.Float32frombits(uint32(math.RoundToEven(float64(r))))
}

// The sRGB gamut's matrix to XYZ D50, as skcms holds it from the ICC
// profile, column-major as Skia's matrix_3x3 stage takes it, and its
// inverse.
var srgbToXYZ, xyzToSRGB = func() ([9]float32, [9]float32) {
	m := [3][3]float64{
		{0x6FA2 / 65536.0, 0x6299 / 65536.0, 0x24A0 / 65536.0},
		{0x38F5 / 65536.0, 0xB785 / 65536.0, 0x0F84 / 65536.0},
		{0x0390 / 65536.0, 0x18DA / 65536.0, 0xB6CF / 65536.0},
	}
	for i := range m {
		for j := range m[i] {
			m[i][j] = float64(float32(m[i][j]))
		}
	}
	// skcms_Matrix3x3_invert works in doubles.
	a, b, c := m[0][0], m[0][1], m[0][2]
	d, e, f := m[1][0], m[1][1], m[1][2]
	g, h, i := m[2][0], m[2][1], m[2][2]
	k0, k1, k2 := float64(e*i)-float64(f*h), float64(f*g)-float64(d*i), float64(d*h)-float64(e*g)
	det := float64(a*k0) + float64(b*k1) + float64(c*k2)
	inv := [3][3]float64{
		{k0 / det, (float64(c*h) - float64(b*i)) / det, (float64(b*f) - float64(c*e)) / det},
		{k1 / det, (float64(a*i) - float64(c*g)) / det, (float64(c*d) - float64(a*f)) / det},
		{k2 / det, (float64(b*g) - float64(a*h)) / det, (float64(a*e) - float64(b*d)) / det},
	}
	var to, from [9]float32
	for r := range 3 {
		for col := range 3 {
			to[col*3+r] = float32(m[r][col])
			from[col*3+r] = float32(inv[r][col])
		}
	}
	return to, from
}()

// d50 is the D50 white point Skia's Lab conversions scale XYZ by, each
// step rounded to float.
var d50 = func() [3]float32 {
	x, y := float32(0.3457), float32(0.3585)
	one := float32(1)
	return [3]float32{x / y, 1, (one - x - y) / y}
}()

// matrix3x3 matches Skia's matrix_3x3 stage.
func matrix3x3(c *[4]float32, m *[9]float32) {
	r, g, b := c[0], c[1], c[2]
	c[0] = kernels.FMA32(r, m[0], kernels.FMA32(g, m[3], float32(b*m[6])))
	c[1] = kernels.FMA32(r, m[1], kernels.FMA32(g, m[4], float32(b*m[7])))
	c[2] = kernels.FMA32(r, m[2], kernels.FMA32(g, m[5], float32(b*m[8])))
}

// skRGB holds, for each RGB space a gradient is interpolated in but sRGB
// and sRGB-linear, how Skia takes its colors there and back.
var skRGB = func() (t [style.SpaceRec2020 + 1]*rgbSteps) {
	for sp := range t {
		s := new(rgbSteps)
		var ok bool
		if s.tf, s.inv, s.from, s.to, ok = style.SkiaRGB(uint8(sp)); ok {
			t[sp] = s
		}
	}
	return t
}()

type rgbSteps struct {
	tf, inv  [7]float32
	from, to [9]float32
}

func rgbSpace(space uint8) *rgbSteps {
	if int(space) < len(skRGB) {
		return skRGB[space]
	}
	return nil
}

func polarSpace(space uint8) bool {
	return space == style.SpaceOklch || space == style.SpaceLch || space == style.SpaceHSL || space == style.SpaceHWB
}

// toSpace is straight sRGB color c in space, as SkColor4fXformer takes it
// there: through Skia's raster pipeline to the space's intermediate RGB
// space, then into the space itself; it reports whether the color's hue,
// if the space has one, is powerless.
func toSpace(c [4]float32, space uint8) ([4]float32, bool) {
	if s := rgbSpace(space); s != nil {
		for k := range 3 {
			c[k] = parametric(c[k], &srgbTF)
		}
		matrix3x3(&c, &s.from)
		for k := range 3 {
			c[k] = parametric(c[k], &s.inv)
		}
		return c, false
	}
	switch space {
	case style.SpaceSRGBLinear, style.SpaceOklab, style.SpaceOklch, style.SpaceLab, style.SpaceLch:
		for k := range 3 {
			c[k] = parametric(c[k], &srgbTF)
		}
	}
	if space == style.SpaceLab || space == style.SpaceLch {
		matrix3x3(&c, &srgbToXYZ)
	}
	switch space {
	case style.SpaceHSL:
		return srgbToHSL(c)
	case style.SpaceHWB:
		h, powerless := srgbToHSL(c)
		white := min(c[0], c[1], c[2])
		black := 1 - max(c[0], c[1], c[2])
		return [4]float32{h[0], white * 100, black * 100, c[3]}, powerless
	case style.SpaceLab:
		return xyzToLab(c), false
	case style.SpaceLch:
		lab := xyzToLab(c)
		h, ch := hueChroma(lab)
		return [4]float32{h, ch, lab[0], c[3]}, ch <= 1e-2
	case style.SpaceOklab:
		return linToOklab(c), false
	case style.SpaceOklch:
		lab := linToOklab(c)
		h, ch := hueChroma(lab)
		return [4]float32{h, ch, lab[0], c[3]}, ch <= 1e-6
	}
	return c, false
}

// The conversions Skia's gradient shader takes its stops into the spaces
// with, in plain float arithmetic and glibc's cbrtf and atan2f.

func srgbToHSL(c [4]float32) ([4]float32, bool) {
	mx, mn := max(c[0], c[1], c[2]), min(c[0], c[1], c[2])
	var hue, sat float32
	light := (mn + mx) / 2
	if d := mx - mn; d != 0 {
		if light != 0 && light != 1 {
			sat = (mx - light) / min(light, 1-light)
		}
		switch mx {
		case c[0]:
			hue = (c[1] - c[2]) / d
			if c[1] < c[2] {
				hue += 6
			}
		case c[1]:
			hue = (c[2]-c[0])/d + 2
		default:
			hue = (c[0]-c[1])/d + 4
		}
		hue *= 60
	}
	return [4]float32{hue, sat * 100, light * 100, c[3]}, sat == 0
}

func xyzToLab(c [4]float32) [4]float32 {
	const e, k = float32(216.0 / 24389), float32(24389.0 / 27)
	var f [3]float32
	for i := range 3 {
		v := c[i] / d50[i]
		if v > e {
			f[i] = kernels.Cbrtf(v)
		} else {
			f[i] = float32(float32(k*v)+16) / 116
		}
	}
	return [4]float32{float32(116*f[1]) - 16, 500 * (f[0] - f[1]), 200 * (f[1] - f[2]), c[3]}
}

func linToOklab(c [4]float32) [4]float32 {
	l := float32(float32(0.4122214708*c[0])+float32(0.5363325363*c[1])) + float32(0.0514459929*c[2])
	m := float32(float32(0.2119034982*c[0])+float32(0.6806995451*c[1])) + float32(0.1073969566*c[2])
	s := float32(float32(0.0883024619*c[0])+float32(0.2817188376*c[1])) + float32(0.6299787005*c[2])
	l, m, s = kernels.Cbrtf(l), kernels.Cbrtf(m), kernels.Cbrtf(s)
	return [4]float32{
		float32(float32(0.2104542553*l)+float32(0.7936177850*m)) - float32(0.0040720468*s),
		float32(float32(1.9779984951*l)-float32(2.4285922050*m)) + float32(0.4505937099*s),
		float32(float32(0.0259040371*l)+float32(0.7827717662*m)) - float32(0.8086757660*s),
		c[3],
	}
}

// hueChroma is the hue, in degrees from 0 to 360, and chroma of Lab color
// lab.
func hueChroma(lab [4]float32) (float32, float32) {
	h := float32(kernels.Atan2f(lab[2], lab[1]) * (float32(180) / float32(math.Pi)))
	ch := float32(math.Sqrt(float64(float32(lab[1]*lab[1]) + float32(lab[2]*lab[2]))))
	if h < 0 {
		h += 360
	}
	return h, ch
}

// skSpaceStops fills in g's stage for colors cols, straight RGBA in sRGB
// unclamped, at positions pos, interpolated in space as Skia's gradient
// shader interpolates them: in the space, a powerless hue taking its
// neighbors', hues adjusted for method hue, premultiplied.
func skSpaceStops(g *Gradient, pos []float32, cols [][4]float32, space, hue uint8) {
	var cs [MaxStops][4]float32
	var ps [MaxStops]float32
	var powerless [MaxStops]bool
	some := false
	for i, c := range cols {
		cs[i], powerless[i] = toSpace(c, space)
		some = some || powerless[i]
	}
	n := len(cols)
	copy(ps[:], pos)
	if some && polarSpace(space) {
		var nc [MaxStops][4]float32
		var np [MaxStops]float32
		m := 0
		for i := 0; i < n && m+2 <= MaxStops-2; i++ {
			if !powerless[i] {
				nc[m], np[m] = cs[i], ps[i]
				m++
				continue
			}
			if i != 0 {
				nc[m], np[m] = cs[i], ps[i]
				nc[m][0] = cs[i-1][0]
				m++
			}
			if i != n-1 {
				nc[m], np[m] = cs[i], ps[i]
				nc[m][0] = cs[i+1][0]
				m++
			}
		}
		cs, ps, n = nc, np, m
	}
	if polarSpace(space) {
		var delta float32
		for i := 0; i < n-1; i++ {
			h1, h2 := cs[i][0], &cs[i+1][0]
			*h2 += delta
			d := *h2 - h1
			switch hue {
			case style.HueShorter:
				if d > 180 {
					*h2 -= 360
					delta -= 360
				} else if d < -180 {
					*h2 += 360
					delta += 360
				}
			case style.HueLonger:
				if 0 < d && d < 180 {
					*h2 -= 360
					delta -= 360
				} else if -180 < d && d <= 0 {
					*h2 += 360
					delta += 360
				}
			case style.HueIncreasing:
				if *h2 < h1 {
					*h2 += 360
					delta += 360
				}
			case style.HueDecreasing:
				if h1 < *h2 {
					*h2 -= 360
					delta -= 360
				}
			}
		}
	}
	g.Opaque = 1
	for i := range n {
		c := &cs[i]
		if c[3] != 1 {
			g.Opaque = 0
		}
		if !polarSpace(space) {
			c[0] *= c[3]
		}
		c[1] *= c[3]
		c[2] *= c[3]
	}
	g.Space = uint32(space)
	var scratch [MaxStops + 2][4]float32
	var t [MaxStops + 2]float32
	g.Stage, g.N = skStages(ps[:n], cs[:n], scratch[:], t[:], g.Ts[:], g.F[:], g.B[:])
}

// toSRGB takes color c of g's stage, premultiplied in g's space, to sRGB
// as the stages Skia appends after the gradient's do.
func (g *Gradient) toSRGB(c [4]float32) [4]float32 {
	space := uint8(g.Space)
	opaque := g.Opaque != 0
	premul := true
	unpremul := func(from int) {
		s := float32(1 / c[3])
		if s >= float32(math.Inf(1)) {
			s = 0
		}
		for k := from; k < 3; k++ {
			c[k] *= s
		}
		premul = false
	}
	if !opaque {
		switch space {
		case style.SpaceLab, style.SpaceOklab:
			unpremul(0)
		case style.SpaceLch, style.SpaceOklch, style.SpaceHSL, style.SpaceHWB:
			unpremul(1)
		}
	}
	switch space {
	case style.SpaceLab:
		labToXYZ(&c)
	case style.SpaceOklab:
		oklabToLinear(&c)
	case style.SpaceLch:
		hclToLab(&c)
		labToXYZ(&c)
	case style.SpaceOklch:
		hclToLab(&c)
		oklabToLinear(&c)
	case style.SpaceHSL:
		c[0], c[1], c[2] = hslToSRGB(c[0], c[1], c[2])
	case style.SpaceHWB:
		hwbToSRGB(&c)
	}
	switch space {
	case style.SpaceSRGB, style.SpaceHSL, style.SpaceHWB:
	default:
		if premul && !opaque {
			unpremul(0)
		}
		if space == style.SpaceLab || space == style.SpaceLch {
			matrix3x3(&c, &xyzToSRGB)
		}
		if s := rgbSpace(space); s != nil {
			for k := range 3 {
				c[k] = parametric(c[k], &s.tf)
			}
			matrix3x3(&c, &s.to)
		}
		for k := range 3 {
			c[k] = parametric(c[k], &srgbTFInv)
		}
	}
	if !opaque && !premul {
		for k := range 3 {
			c[k] *= c[3]
		}
	}
	return c
}

// The stages Skia converts a gradient's colors back to RGB with. Chromium
// builds Skia without contracting multiply-adds, so only its mad and nmad
// are fused.

func labToXYZ(c *[4]float32) {
	const k, e = float32(24389.0 / 27), float32(216.0 / 24389)
	var f [3]float32
	f[1] = float32(float32(c[0]+16) * (1 / float32(116)))
	f[0] = float32(c[1]*(1/float32(500))) + f[1]
	f[2] = f[1] - float32(c[2]*(1/float32(200)))
	var xyz [3]float32
	for i := range 3 {
		cube := float32(float32(f[i]*f[i]) * f[i])
		switch {
		case i == 1 && c[0] > float32(k*e):
			xyz[i] = cube
		case i == 1:
			xyz[i] = c[0] * (1 / k)
		case cube > e:
			xyz[i] = cube
		default:
			xyz[i] = float32(float32(116*f[i])-16) * (1 / k)
		}
	}
	c[0], c[1], c[2] = xyz[0]*d50[0], xyz[1]*d50[1], xyz[2]*d50[2]
}

func oklabToLinear(c *[4]float32) {
	r, g, b := c[0], c[1], c[2]
	l := float32(r+float32(0.3963377774*g)) + float32(0.2158037573*b)
	m := float32(r-float32(0.1055613458*g)) - float32(0.0638541728*b)
	s := float32(r-float32(0.0894841775*g)) - float32(1.2914855480*b)
	l, m, s = float32(float32(l*l)*l), float32(float32(m*m)*m), float32(float32(s*s)*s)
	c[0] = float32(float32(4.0767416621*l)-float32(3.3077115913*m)) + float32(0.2309699292*s)
	c[1] = float32(float32(-1.2684380046*l)+float32(2.6097574011*m)) - float32(0.3413193965*s)
	c[2] = float32(float32(-0.0041960863*l)-float32(0.7034186147*m)) + float32(1.7076147010*s)
}

func hclToLab(c *[4]float32) {
	h, ch, l := c[0], c[1], c[2]
	rad := h * (float32(math.Pi) / 180)
	c[0], c[1], c[2] = l, float32(ch*skCos(rad)), float32(ch*skSin(rad))
}

// sin5q matches Skia's sin5q_: sin(x·2π) for x in [-1/4, 1/4].
func sin5q(x float32) float32 {
	x2 := x * x
	return x * kernels.FMA32(kernels.FMA32(x2, 74.4388885, -41.1693687), x2, 6.28230858)
}

func skSin(x float32) float32 {
	x = kernels.FMA32(x, -(1 / (2 * float32(math.Pi))), 0.25)
	x = 0.25 - abs32(x-float32(math.Floor(float64(x+0.5))))
	return sin5q(x)
}

func skCos(x float32) float32 {
	x = float32(x * (1 / (2 * float32(math.Pi))))
	x = 0.25 - abs32(x-float32(math.Floor(float64(x+0.5))))
	return sin5q(x)
}

// skMod matches Skia's mod_.
func skMod(x, y float32) float32 {
	return kernels.FMA32(-y, float32(math.Floor(float64(x*(1/y)))), x)
}

func hslToSRGB(h, s, l float32) (float32, float32, float32) {
	h = skMod(h, 360)
	s, l = float32(s*0.01), float32(l*0.01)
	a := s * min(l, 1-l)
	ch := func(n float32) float32 {
		k := skMod(n+float32(h*(1/float32(30))), 12)
		return l - float32(a*max(-1, min(k-3, 9-k, 1)))
	}
	return ch(0), ch(8), ch(4)
}

func hwbToSRGB(c *[4]float32) {
	w, b := float32(c[1]*0.01), float32(c[2]*0.01)
	gray := w / (w + b)
	r, g, bl := hslToSRGB(c[0], 100, 50)
	k := 1 - w - b
	r, g, bl = float32(r*k)+w, float32(g*k)+w, float32(bl*k)+w
	if w+b >= 1 {
		r, g, bl = gray, gray, gray
	}
	c[0], c[1], c[2] = r, g, bl
}
