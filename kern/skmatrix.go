package kern

import "math"

// SkMatrix is an affine SkMatrix, sx kx tx / ky sy ty, whose products,
// inverse and rotations round as Skia's do.
type SkMatrix [6]float32

var SkIdentity = SkMatrix{1, 0, 0, 0, 1, 0}

// Kind is m's SkMatrix type: 0 identity, 1 translate, 2 scale and
// translate, 3 affine.
func (m SkMatrix) Kind() int {
	switch {
	case m[1] != 0 || m[3] != 0:
		return 3
	case m[0] != 1 || m[4] != 1:
		return 2
	case m[2] != 0 || m[5] != 0:
		return 1
	}
	return 0
}

// SkConcat is a·b, as SkMatrix::setConcat computes it.
func SkConcat(a, b SkMatrix) SkMatrix {
	ka, kb := a.Kind(), b.Kind()
	switch {
	case ka == 0:
		return b
	case kb == 0:
		return a
	case ka < 3 && kb < 3:
		return SkMatrix{float32(a[0] * b[0]), 0, float32(a[0]*b[2]) + a[2], 0, float32(a[4] * b[4]), float32(a[4]*b[5]) + a[5]}
	}
	mm := func(a, b, c, d float32) float32 { return float32(float64(a)*float64(b) + float64(c)*float64(d)) }
	return SkMatrix{
		mm(a[0], b[0], a[1], b[3]), mm(a[0], b[1], a[1], b[4]), mm(a[0], b[2], a[1], b[5]) + a[2],
		mm(a[3], b[0], a[4], b[3]), mm(a[3], b[1], a[4], b[4]), mm(a[3], b[2], a[4], b[5]) + a[5],
	}
}

// SkInvert is m's inverse as SkMatrix::invert computes it, and whether
// there is one.
func SkInvert(m SkMatrix) (SkMatrix, bool) {
	switch m.Kind() {
	case 0:
		return m, true
	case 1:
		return SkMatrix{1, 0, -m[2], 0, 1, -m[5]}, true
	case 2:
		ix, iy := 1/m[0], 1/m[4]
		if math.IsInf(float64(ix), 0) || math.IsInf(float64(iy), 0) || ix != ix || iy != iy {
			return m, false
		}
		return SkMatrix{ix, 0, float32(-m[2] * ix), 0, iy, float32(-m[5] * iy)}, true
	}
	cross := func(a, b, c, d float32) float64 { return float64(a)*float64(b) - float64(c)*float64(d) }
	det := cross(m[0], m[4], m[1], m[3])
	if math.Abs(float64(float32(det))) <= 1.0/4096/4096/4096 {
		return m, false
	}
	inv := 1 / det
	return SkMatrix{
		float32(float64(m[4]) * inv), float32(float64(-m[1]) * inv), float32(cross(m[1], m[5], m[4], m[2]) * inv),
		float32(float64(-m[3]) * inv), float32(float64(m[0]) * inv), float32(cross(m[3], m[2], m[0], m[5]) * inv),
	}, true
}

// SkRotate is SkMatrix::setRotate: deg degrees about (px, py), its sine
// and cosine, from the C library's sinf and cosf, snapped to zero when
// nearly so.
func SkRotate(deg, px, py float32) SkMatrix {
	const perDeg = float32(math.Pi) / 180
	rad := float32(deg * perDeg)
	snap := func(v float32) float32 {
		if float32(math.Abs(float64(v))) <= 1.0/4096 {
			return 0
		}
		return v
	}
	sin, cos := snap(Sinf(rad)), snap(Cosf(rad))
	k := 1 - cos
	return SkMatrix{cos, -sin, float32(sin*py) + float32(k*px), sin, cos, float32(-sin*px) + float32(k*py)}
}

// Apply maps (x, y) by m as Skia's matrix_2x3 stage does.
func (m SkMatrix) Apply(x, y float32) (float32, float32) {
	return FMA32(x, m[0], FMA32(y, m[1], m[2])), FMA32(x, m[3], FMA32(y, m[4], m[5]))
}
