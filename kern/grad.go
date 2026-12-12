package kern

import "math"

// Grad is the gradient stage of Skia's raster pipeline for a gradient of
// up to 8 stops, as GradientRow runs it, each value repeated across the
// 8 lanes of a vector. At position t, s = (t - T0) * K, wrapped to [0, 1]
// if Wrap is GradRepeat or clamped to it if GradClamp; the stop is 0 for
// StageTwo, int(s * Steps) for StageEven, and for StageAny the number of
// the N-1 thresholds Ts after the first that s is at or past; and channel
// k is s*F[k][stop] + B[k][stop], rounded once, premultiplied by alpha
// after if Unpremul. If Space is GradOklab, the color is then taken from
// Oklab to sRGB as Skia's stages after the gradient's do: unpremultiplied
// first and premultiplied again after unless Opaque; its stops' colors
// are then finite, as the curve reads the sign of a NaN, which the order
// of operations decides.
type Grad struct {
	T0, K, Steps  [8]float32
	Ts            [8][8]float32
	F, B          [4][8]float32
	Wrap, Stage   uint32
	N, Unpremul   uint32
	Space, Opaque uint32
	// Faded, if not 0, says the colors are scaled by Alpha before they
	// are dithered, as Skia applies a paint's alpha to a shader's colors.
	Faded uint32
	Alpha [8]float32
}

// Grad.Space values.
const (
	GradSRGB = iota
	GradOklab
)

// Grad.Wrap values.
const (
	GradNone = iota
	GradClamp
	GradRepeat
)

// Grad.Stage values, as layout numbers its stages.
const (
	StageAny = iota
	StageEven
	StageTwo
)

// MaxGradStops is the most stops a Grad holds.
const MaxGradStops = 8

// GradientRow evaluates g at positions ts, adds to each color's channels
// but alpha the dither offset ds[i]/255, clamped to [0, alpha], and over
// false stores the colors into the premultiplied RGBA pixels dst, over
// true draws them over them, as Skia's raster pipeline does in floats,
// rounding to 8 bits as the CPU does. len(ts) == len(ds) == len(dst)/4.
func GradientRow(dst []byte, ts, ds []float32, g *Grad, over bool) {
	gradientRow(dst, ts, ds, nil, g, over)
}

// GradientCoverRow is GradientRow drawing over dst, each color first
// scaled by its pixel's coverage cov[i]/255, as Skia's raster pipeline
// draws source over through coverage, and leaving the pixels not covered.
// len(cov) == len(ts).
func GradientCoverRow(dst []byte, ts, ds []float32, cov []byte, g *Grad) {
	gradientRow(dst, ts, ds, cov[:len(ts)], g, true)
}

func gradientRow(dst []byte, ts, ds []float32, cov []byte, g *Grad, over bool) {
	n := len(ts)
	dst, ds = dst[:4*n], ds[:n]
	if !gradAsm {
		gradRow(dst, ts, ds, cov, g, over)
		return
	}
	m := n &^ 7
	for i := 0; i < m; i += chunk {
		var c *byte
		if cov != nil {
			c = &cov[i]
		}
		gradRow8(&dst[4*i], &ts[i], &ds[i], c, min(chunk, m-i), g, over)
	}
	if m < n {
		// The last pixels go through the kernel too, padded to 8, each
		// lane being on its own; the padding is not covered.
		var t8, d8 [8]float32
		var p8 [32]byte
		var c8 [8]byte
		copy(t8[:], ts[m:])
		copy(d8[:], ds[m:])
		copy(p8[:], dst[4*m:])
		var c *byte
		if cov != nil {
			copy(c8[:], cov[m:])
			c = &c8[0]
		}
		gradRow8(&p8[0], &t8[0], &d8[0], c, 8, g, over)
		copy(dst[4*m:], p8[:])
	}
}

func fma32(a, b, c float32) float32 {
	return float32(math.FMA(float64(a), float64(b), float64(c)))
}

func unorm(v float32) uint32 {
	if !(v > 0) {
		return 0
	}
	return math.Float32bits(float32(min(v, 1)*255)+0x1p23) - 0x4b000000
}

func gradRowRef(dst []byte, ts, ds []float32, g *Grad, over bool) {
	gradRow(dst, ts, ds, nil, g, over)
}

func gradRow(dst []byte, ts, ds []float32, cov []byte, g *Grad, over bool) {
	for i, t := range ts {
		if cov != nil && cov[i] == 0 {
			continue
		}
		s := float32((t - g.T0[0]) * g.K[0])
		switch g.Wrap {
		case GradRepeat:
			s = min(max(s-float32(math.Floor(float64(s))), 0), 1)
		case GradClamp:
			s = min(max(s, 0), 1)
		}
		var k uint32
		switch g.Stage {
		case StageEven:
			k = uint32(int32(s * g.Steps[0]))
		case StageAny:
			for j := uint32(1); j < g.N; j++ {
				if s >= g.Ts[j][0] {
					k++
				}
			}
		}
		k = min(k, MaxGradStops-1)
		var c [4]float32
		for j := range c {
			c[j] = fma32(s, g.F[j][k], g.B[j][k])
		}
		if g.Unpremul != 0 {
			c[0], c[1], c[2] = c[0]*c[3], c[1]*c[3], c[2]*c[3]
		}
		if g.Space == GradOklab {
			oklabToSRGB(&c, g.Opaque != 0)
		}
		if g.Faded != 0 {
			for j := range c {
				c[j] *= g.Alpha[0]
			}
		}
		for j := range 3 {
			c[j] = min(max(fma32(ds[i], 1.0/255, c[j]), 0), c[3])
		}
		if cov != nil {
			k := float32(cov[i]) * (1.0 / 255)
			for j := range c {
				c[j] *= k
			}
		}
		p := dst[4*i : 4*i+4]
		if over {
			ia := 1 - c[3]
			for j := range c {
				c[j] = fma32(float32(p[j])*(1.0/255), ia, c[j])
			}
		}
		for j := range c {
			p[j] = byte(unorm(c[j]))
		}
	}
}

// GradientTs sets ts[i], at pixel column x+i, its center px = x+i+0.5,
// to fma(px, a, b), or if radial to the length of (fma(px, a, b), v),
// vv the rounded v*v: Skia's position for a linear or radial gradient
// along a row.
func GradientTs(ts []float32, x int, a, b, vv float32, radial bool) {
	n := len(ts)
	m := 0
	if gradAsm {
		m = n &^ 7
		for i := 0; i < m; i += chunk {
			k := min(chunk, m-i)
			gradTs8(&ts[i], k, int32(x+i), a, b, vv, radial)
		}
	}
	gradTsRef(ts[m:], x+m, a, b, vv, radial)
}

func gradTsRef(ts []float32, x int, a, b, vv float32, radial bool) {
	for i := range ts {
		u := fma32(float32(x+i)+0.5, a, b)
		if radial {
			u = float32(math.Sqrt(float64(float32(u*u) + vv)))
		}
		ts[i] = u
	}
}

// oklabToSRGB takes premultiplied Oklab color c to sRGB as Skia's stages
// do: unpremultiplied unless opaque, to linear sRGB, through the sRGB
// transfer function, and premultiplied again.
func oklabToSRGB(c *[4]float32, opaque bool) {
	if !opaque {
		s := float32(1 / c[3])
		if s >= float32(math.Inf(1)) {
			s = 0
		}
		c[0], c[1], c[2] = c[0]*s, c[1]*s, c[2]*s
	}
	r, g, b := c[0], c[1], c[2]
	l := float32(r+float32(0.3963377774*g)) + float32(0.2158037573*b)
	m := float32(r-float32(0.1055613458*g)) - float32(0.0638541728*b)
	s := float32(r-float32(0.0894841775*g)) - float32(1.2914855480*b)
	l, m, s = float32(float32(l*l)*l), float32(float32(m*m)*m), float32(float32(s*s)*s)
	c[0] = float32(float32(4.0767416621*l)-float32(3.3077115913*m)) + float32(0.2309699292*s)
	c[1] = float32(float32(-1.2684380046*l)+float32(2.6097574011*m)) - float32(0.3413193965*s)
	c[2] = float32(float32(-0.0041960863*l)-float32(0.7034186147*m)) + float32(1.7076147010*s)
	for k := range 3 {
		c[k] = toSRGBCurve(c[k])
		if !opaque {
			c[k] *= c[3]
		}
	}
}

// toSRGBCurve matches Skia's parametric stage for skcms's inverse of the sRGB
// transfer function, mirrored for negative v.
func toSRGBCurve(v float32) float32 {
	neg := math.Signbit(float64(v))
	if v < 0 {
		v = -v
	}
	if v <= 0.003130805 {
		v = fma32(12.920000076, v, 0)
	} else {
		v = float32(approxPowf(fma32(1.137283325, v, 0), 0.416666657) + -0.054969788)
	}
	if neg {
		v = -v
	}
	return v
}

// approxPowf matches Skia's approx_powf: x^y from approximations of log2 and
// exp2 that work on the float's bits.
func approxPowf(x, y float32) float32 {
	if x == 0 || x == 1 {
		return x
	}
	bits := math.Float32bits(x)
	e := float32(float32(bits) * (1.0 / (1 << 23)))
	m := math.Float32frombits(bits&0x007fffff | 0x3f000000)
	l := float32(fma32(-m, 1.498030302, float32(e-124.225514990)) - float32(1.725879990/float32(0.3520887068+m)))
	p := float32(l * y)
	f := float32(p - float32(math.Floor(float64(p))))
	r := fma32(-f, 1.490129070, float32(p+121.274057500))
	r = float32(r + float32(27.728023300/float32(4.84252568-f)))
	r = float32(r * (1 << 23))
	r = min(max(r, 0), float32(0x7f800000))
	return math.Float32frombits(uint32(math.RoundToEven(float64(r))))
}
