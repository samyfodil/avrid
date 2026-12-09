package scan

import "math"

// Curve geometry giving what the SkGeometry, SkCubics and SkQuads routines
// the edge builder and clipper use give. Every float product is converted explicitly so Go cannot
// fuse it into an FMA that Skia's x86 build does not do.

func mul(a, b float32) float32 { return float32(a * b) }

func isNotMonotonic(a, b, c float32) bool {
	ab := a - b
	bc := b - c
	if ab < 0 {
		bc = -bc
	}
	return ab == 0 || bc < 0
}

func validUnitDivide(numer, denom float32, ratio *float32) int {
	if numer < 0 {
		numer = -numer
		denom = -denom
	}
	if denom == 0 || numer == 0 || numer >= denom {
		return 0
	}
	r := numer / denom
	if r != r {
		return 0
	}
	if r == 0 {
		return 0
	}
	*ratio = r
	return 1
}

func findUnitQuadRoots(a, b, c float32, roots *[2]float32) int {
	if a == 0 {
		return validUnitDivide(-c, b, &roots[0])
	}
	dr := float64(float64(b)*float64(b)) - float64(4*float64(a)*float64(c))
	if dr < 0 {
		return 0
	}
	r := float32(math.Sqrt(dr))
	if !isFinite32(r) {
		return 0
	}
	var q float32
	if b < 0 {
		q = -(b - r) / 2
	} else {
		q = -(b + r) / 2
	}
	n := validUnitDivide(q, a, &roots[0])
	n += validUnitDivide(c, q, &roots[n])
	if n == 2 {
		if roots[0] > roots[1] {
			roots[0], roots[1] = roots[1], roots[0]
		} else if roots[0] == roots[1] {
			n--
		}
	}
	return n
}

func interp(v0, v1, t float32) float32 { return v0 + mul(v1-v0, t) }

func chopQuadAt(src []Point, dst []Point, t float32) {
	p0, p1, p2 := src[0], src[1], src[2]
	p01 := Point{interp(p0.X, p1.X, t), interp(p0.Y, p1.Y, t)}
	p12 := Point{interp(p1.X, p2.X, t), interp(p1.Y, p2.Y, t)}
	dst[0] = p0
	dst[1] = p01
	dst[2] = Point{interp(p01.X, p12.X, t), interp(p01.Y, p12.Y, t)}
	dst[3] = p12
	dst[4] = p2
}

// chopQuadAtYExtrema returns 0 for one quad in dst[0..2], 1 for two in dst[0..4].
func chopQuadAtYExtrema(src []Point, dst []Point) int {
	a, b, c := src[0].Y, src[1].Y, src[2].Y
	if isNotMonotonic(a, b, c) {
		var t float32
		if validUnitDivide(a-b, a-b-b+c, &t) != 0 {
			chopQuadAt(src, dst, t)
			dst[1].Y = dst[2].Y
			dst[3].Y = dst[2].Y
			return 1
		}
		if abs(a-b) < abs(b-c) {
			b = a
		} else {
			b = c
		}
	}
	dst[0] = Point{src[0].X, a}
	dst[1] = Point{src[1].X, b}
	dst[2] = Point{src[2].X, c}
	return 0
}

func chopQuadAtXExtrema(src []Point, dst []Point) int {
	a, b, c := src[0].X, src[1].X, src[2].X
	if isNotMonotonic(a, b, c) {
		var t float32
		if validUnitDivide(a-b, a-b-b+c, &t) != 0 {
			chopQuadAt(src, dst, t)
			dst[1].X = dst[2].X
			dst[3].X = dst[2].X
			return 1
		}
		if abs(a-b) < abs(b-c) {
			b = a
		} else {
			b = c
		}
	}
	dst[0] = Point{a, src[0].Y}
	dst[1] = Point{b, src[1].Y}
	dst[2] = Point{c, src[2].Y}
	return 0
}

func abs(f float32) float32 {
	return math.Float32frombits(math.Float32bits(f) &^ (1 << 31))
}

func findCubicExtrema(a, b, c, d float32, t *[2]float32) int {
	A := d - a + mul(3, b-c)
	B := 2 * (a - b - b + c)
	C := b - a
	return findUnitQuadRoots(A, B, C, t)
}

func mix(a, b, t float32) float32 { return mul(b-a, t) + a }

func mixPt(a, b Point, t float32) Point { return Point{mix(a.X, b.X, t), mix(a.Y, b.Y, t)} }

func chopCubicAt(src []Point, dst []Point, t float32) {
	if t == 1 {
		copy(dst[:4], src[:4])
		dst[4], dst[5], dst[6] = src[3], src[3], src[3]
		return
	}
	p0, p1, p2, p3 := src[0], src[1], src[2], src[3]
	ab := mixPt(p0, p1, t)
	bc := mixPt(p1, p2, t)
	cd := mixPt(p2, p3, t)
	abc := mixPt(ab, bc, t)
	bcd := mixPt(bc, cd, t)
	abcd := mixPt(abc, bcd, t)
	dst[0], dst[1], dst[2], dst[3] = p0, ab, abc, abcd
	dst[4], dst[5], dst[6] = bcd, cd, p3
}

func chopCubicAt2(src []Point, dst []Point, t0, t1 float32) {
	if t1 == 1 {
		chopCubicAt(src, dst, t0)
		dst[7], dst[8], dst[9] = src[3], src[3], src[3]
		return
	}
	p0, p1, p2, p3 := src[0], src[1], src[2], src[3]
	ab0, ab1 := mixPt(p0, p1, t0), mixPt(p0, p1, t1)
	bc0, bc1 := mixPt(p1, p2, t0), mixPt(p1, p2, t1)
	cd0, cd1 := mixPt(p2, p3, t0), mixPt(p2, p3, t1)
	abc0, abc1 := mixPt(ab0, bc0, t0), mixPt(ab1, bc1, t1)
	bcd0, bcd1 := mixPt(bc0, cd0, t0), mixPt(bc1, cd1, t1)
	abcd0, abcd1 := mixPt(abc0, bcd0, t0), mixPt(abc1, bcd1, t1)
	dst[0], dst[1], dst[2], dst[3] = p0, ab0, abc0, abcd0
	dst[4] = mixPt(abc0, bcd0, t1)
	dst[5] = mixPt(abc1, bcd1, t0)
	dst[6], dst[7], dst[8], dst[9] = abcd1, bcd1, cd1, p3
}

func chopCubicAtT(src []Point, dst []Point, t *[2]float32, n int) {
	switch n {
	case 0:
		copy(dst[:4], src[:4])
	case 1:
		chopCubicAt(src, dst, t[0])
	default:
		chopCubicAt2(src, dst, t[0], t[1])
	}
}

func chopCubicAtYExtrema(src []Point, dst []Point) int {
	var t [2]float32
	n := findCubicExtrema(src[0].Y, src[1].Y, src[2].Y, src[3].Y, &t)
	chopCubicAtT(src, dst, &t, n)
	if n > 0 {
		dst[2].Y = dst[3].Y
		dst[4].Y = dst[3].Y
		if n == 2 {
			dst[5].Y = dst[6].Y
			dst[7].Y = dst[6].Y
		}
	}
	return n
}

func chopCubicAtXExtrema(src []Point, dst []Point) int {
	var t [2]float32
	n := findCubicExtrema(src[0].X, src[1].X, src[2].X, src[3].X, &t)
	chopCubicAtT(src, dst, &t, n)
	if n > 0 {
		dst[2].X = dst[3].X
		dst[4].X = dst[3].X
		if n == 2 {
			dst[5].X = dst[6].X
			dst[7].X = dst[6].X
		}
	}
	return n
}

// SkCubics / SkQuads, double precision.

func doubleNearlyZero(a float64) bool {
	return a == 0 || math.Abs(a) < 1.1920928955078125e-07
}

func doublesNearlyEqualUlps(a, b float64) bool {
	const mask = 0x7FF0000000000000
	mag := func(x float64) float64 { return math.Float64frombits(math.Float64bits(x) & mask) }
	maxMag := math.Max(math.Max(mag(a), 2.2250738585072014e-308), mag(b))
	tolerance := maxMag * (2.220446049250313e-16 * 17)
	return a == b || math.Abs(b-a) < tolerance
}

func quadDiscriminant(a, b, c float64) float64 {
	b2 := float64(b * b)
	ac := float64(a * c)
	rough := b2 - ac
	if float64(3*math.Abs(rough)) >= b2+ac {
		return rough
	}
	b2err := math.FMA(b, b, -b2)
	acerr := math.FMA(a, c, -ac)
	return (b2 - ac) + (b2err - acerr)
}

func quadRoots(A, B, C float64) (float64, float64, float64) {
	disc := quadDiscriminant(A, B, C)
	if A == 0 {
		var root float64
		if B == 0 {
			if C == 0 {
				root = math.Inf(1)
			} else {
				root = math.NaN()
			}
		} else {
			root = C / float64(2*B)
		}
		return disc, root, root
	}
	if disc == 0 {
		return disc, B / A, B / A
	}
	if disc > 0 {
		D := math.Sqrt(disc)
		var R float64
		if B > 0 {
			R = B + D
		} else {
			R = B - D
		}
		return disc, R / A, C / R
	}
	return disc, math.NaN(), math.NaN()
}

func zeroIfTiny(x float64) float64 {
	if doubleNearlyZero(x) {
		return 0
	}
	return x
}

func quadRootsReal(A, B, C float64, sol []float64) int {
	closeToLinear := true
	if A != 0 {
		closeToLinear = math.Abs(B/A) >= 1.0e+16
	}
	if closeToLinear {
		if doubleNearlyZero(B) {
			sol[0] = 0
			if doubleNearlyZero(C) {
				return 1
			}
			return 0
		}
		sol[0] = -C / B
		if math.IsInf(sol[0], 0) || math.IsNaN(sol[0]) {
			return 0
		}
		return 1
	}
	disc, r0, r1 := quadRoots(A, float64(-0.5*B), C)
	if math.IsInf(disc, 0) || math.IsNaN(disc) || disc < 0 {
		return 0
	}
	n := 0
	if r := zeroIfTiny(r0); !math.IsInf(r, 0) && !math.IsNaN(r) {
		sol[n] = r
		n++
	}
	if r := zeroIfTiny(r1); !math.IsInf(r, 0) && !math.IsNaN(r) {
		sol[n] = r
		n++
	}
	if n == 2 && doublesNearlyEqualUlps(sol[0], sol[1]) {
		n = 1
	}
	return n
}

func nearlyEqual(x, y float64) bool {
	if doubleNearlyZero(x) {
		return doubleNearlyZero(y)
	}
	return doublesNearlyEqualUlps(x, y)
}

func cubicRootsReal(A, B, C, D float64, sol *[3]float64) int {
	closeToQuad := false
	if doubleNearlyZero(B) {
		closeToQuad = doubleNearlyZero(A)
	} else {
		closeToQuad = math.Abs(A/B) < 1.0e-7
	}
	if closeToQuad {
		return quadRootsReal(B, C, D, sol[:])
	}
	if doubleNearlyZero(D) {
		n := quadRootsReal(A, B, C, sol[:])
		for i := 0; i < n; i++ {
			if doubleNearlyZero(sol[i]) {
				return n
			}
		}
		sol[n] = 0
		return n + 1
	}
	if doubleNearlyZero(A + B + C + D) {
		n := quadRootsReal(A, A+B, -D, sol[:])
		for i := 0; i < n; i++ {
			if doublesNearlyEqualUlps(sol[i], 1) {
				return n
			}
		}
		sol[n] = 1
		return n + 1
	}
	invA := 1 / A
	a := float64(B * invA)
	b := float64(C * invA)
	c := float64(D * invA)
	a2 := float64(a * a)
	Q := (a2 - float64(b*3)) / 9
	R := (float64(float64(2*a2)*a) - float64(float64(9*a)*b) + float64(27*c)) / 54
	R2 := float64(R * R)
	Q3 := float64(float64(Q*Q) * Q)
	R2MinusQ3 := R2 - Q3
	if math.IsInf(R2MinusQ3, 0) || math.IsNaN(R2MinusQ3) {
		return 0
	}
	adiv3 := a / 3
	n := 0
	if R2MinusQ3 < 0 {
		v := R / math.Sqrt(Q3)
		if 1 < v {
			v = 1
		}
		if !(-1 < v) {
			v = -1
		}
		theta := math.Acos(v)
		neg2RootQ := -2 * math.Sqrt(Q)
		sol[n] = float64(neg2RootQ*math.Cos(theta/3)) - adiv3
		n++
		r := float64(neg2RootQ*math.Cos((theta+2*math.Pi)/3)) - adiv3
		if !nearlyEqual(sol[0], r) {
			sol[n] = r
			n++
		}
		r = float64(neg2RootQ*math.Cos((theta-2*math.Pi)/3)) - adiv3
		if !nearlyEqual(sol[0], r) && (n == 1 || !nearlyEqual(sol[1], r)) {
			sol[n] = r
			n++
		}
	} else {
		sq := math.Sqrt(R2MinusQ3)
		A = math.Abs(R) + sq
		A = math.Cbrt(A)
		if R > 0 {
			A = -A
		}
		if !doubleNearlyZero(A) {
			A += Q / A
		}
		sol[n] = A - adiv3
		n++
		if !doubleNearlyZero(R2) && doublesNearlyEqualUlps(R2, Q3) {
			r := float64(-A/2) - adiv3
			if !nearlyEqual(sol[0], r) {
				sol[n] = r
				n++
			}
		}
	}
	return n
}

func cubicRootsValidT(A, B, C, D float64, sol *[3]float64) int {
	var all [3]float64
	real := cubicRootsReal(A, B, C, D, &all)
	found := 0
	for i := 0; i < real; i++ {
		t := all[i]
		if t <= 1.00005 && (t >= 1.0 || doublesNearlyEqualUlps(t, 1.0)) {
			if (found < 1 || !doublesNearlyEqualUlps(sol[0], 1)) &&
				(found < 2 || !doublesNearlyEqualUlps(sol[1], 1)) {
				sol[found] = 1
				found++
			}
		} else if t >= -0.00005 && (t <= 0.0 || doubleNearlyZero(t)) {
			if (found < 1 || !doubleNearlyZero(sol[0])) &&
				(found < 2 || !doubleNearlyZero(sol[1])) {
				sol[found] = 0
				found++
			}
		} else if t > 0.0 && t < 1.0 {
			sol[found] = t
			found++
		}
	}
	return found
}

func cubicEval(A, B, C, D, t float64) float64 {
	return math.FMA(t, math.FMA(t, math.FMA(t, A, B), C), D)
}

func approximatelyZero(x float64) bool { return math.Abs(x) < 0.00000001 }

func isFinite64(x float64) bool { return x-x == 0 }

func cubicBinarySearch(A, B, C, D, start, stop float64) float64 {
	left := cubicEval(A, B, C, D, start)
	if approximatelyZero(left) {
		return start
	}
	right := cubicEval(A, B, C, D, stop)
	if !isFinite64(left) || !isFinite64(right) {
		return -1
	}
	if (left > 0 && right > 0) || (left < 0 && right < 0) {
		return -1
	}
	for i := 0; i < 1000; i++ {
		step := (start + stop) / 2
		curr := cubicEval(A, B, C, D, step)
		if approximatelyZero(curr) {
			return step
		}
		if (curr < 0 && left < 0) || (curr > 0 && left > 0) {
			start = step
		} else {
			stop = step
		}
	}
	return -1
}

func cubicBinarySearchRootsValidT(A, B, C, D float64, sol *[3]float64) int {
	if !isFinite64(A) || !isFinite64(B) || !isFinite64(C) || !isFinite64(D) {
		return 0
	}
	regions := [4]float64{0, 0, 0, 1}
	var mm [2]float64
	var roots [2]float64
	nr := quadRootsReal(float64(3*A), float64(2*B), C, roots[:])
	ext := 0
	for i := 0; i < nr; i++ {
		if roots[i] >= 0 && roots[i] <= 1.0 {
			mm[ext] = roots[i]
			ext++
		}
	}
	start := 2 - ext
	if ext == 1 {
		regions[start+1] = mm[0]
	}
	if ext == 2 {
		regions[start+1] = math.Min(mm[0], mm[1])
		regions[start+2] = math.Max(mm[0], mm[1])
	}
	found := 0
	for ; start < 3; start++ {
		root := cubicBinarySearch(A, B, C, D, regions[start], regions[start+1])
		if root >= 0 {
			if (found < 1 || !approximatelyZero(sol[0]-root)) &&
				(found < 2 || !approximatelyZero(sol[1]-root)) {
				sol[found] = root
				found++
			}
		}
	}
	return found
}

func closeEnoughToZero(x float64) bool { return math.Abs(x) < 0.00001 }

func firstAxisIntersection(c *[8]float64, y bool, intercept float64, solution *float64) bool {
	o := 0
	if y {
		o = 1
	}
	p0, p1, p2, p3 := c[o], c[o+2], c[o+4], c[o+6]
	A := -p0 + float64(3*p1) - float64(3*p2) + p3
	B := float64(3*p0) - float64(6*p1) + float64(3*p2)
	C := float64(-3*p0) + float64(3*p1)
	D := p0
	D -= intercept
	var roots [3]float64
	n := cubicRootsValidT(A, B, C, D, &roots)
	if n == 0 {
		return false
	}
	for i := 0; i < n; i++ {
		if closeEnoughToZero(cubicEval(A, B, C, D, roots[i])) {
			*solution = roots[i]
			return true
		}
	}
	roots = [3]float64{}
	n = cubicBinarySearchRootsValidT(A, B, C, D, &roots)
	for i := 0; i < n; i++ {
		if closeEnoughToZero(cubicEval(A, B, C, D, roots[i])) {
			*solution = roots[i]
			return true
		}
	}
	return false
}

func interpD(a, b, t float64) float64 { return a + float64((b-a)*t) }

func chopMonoCubicAt(src []Point, v float32, y bool, dst []Point) bool {
	c := [8]float64{
		float64(src[0].X), float64(src[0].Y), float64(src[1].X), float64(src[1].Y),
		float64(src[2].X), float64(src[2].Y), float64(src[3].X), float64(src[3].Y),
	}
	var t float64
	if !firstAxisIntersection(&c, y, float64(v), &t) {
		return false
	}
	var out [14]float64
	out[0], out[1] = c[0], c[1]
	out[12], out[13] = c[6], c[7]
	x01, y01 := interpD(c[0], c[2], t), interpD(c[1], c[3], t)
	x12, y12 := interpD(c[2], c[4], t), interpD(c[3], c[5], t)
	x23, y23 := interpD(c[4], c[6], t), interpD(c[5], c[7], t)
	out[2], out[3] = x01, y01
	out[10], out[11] = x23, y23
	out[4], out[5] = interpD(x01, x12, t), interpD(y01, y12, t)
	out[8], out[9] = interpD(x12, x23, t), interpD(y12, y23, t)
	out[6], out[7] = interpD(out[4], out[8], t), interpD(out[5], out[9], t)
	for i := 0; i < 7; i++ {
		dst[i] = Point{float32(out[2*i]), float32(out[2*i+1])}
	}
	return true
}

// evalQuadAt matches SkEvalQuadAt through SkQuadCoeff.
func evalQuadAt(p []Point, t float32) Point {
	ev := func(p0, p1, p2 float32) float32 {
		b := (p1 - p0) + (p1 - p0)
		a := p2 - (p1 + p1) + p0
		return mul(mul(a, t)+b, t) + p0
	}
	return Point{ev(p[0].X, p[1].X, p[2].X), ev(p[0].Y, p[1].Y, p[2].Y)}
}

// evalQuadTangentAt matches SkEvalQuadTangentAt.
func evalQuadTangentAt(p []Point, t float32) Point {
	if (t == 0 && p[0] == p[1]) || (t == 1 && p[1] == p[2]) {
		return sub(p[2], p[0])
	}
	ev := func(p0, p1, p2 float32) float32 {
		b := p1 - p0
		a := p2 - p1 - b
		tt := mul(a, t) + b
		return tt + tt
	}
	return Point{ev(p[0].X, p[1].X, p[2].X), ev(p[0].Y, p[1].Y, p[2].Y)}
}

// evalCubicAt matches SkEvalCubicAt's point, through SkCubicCoeff.
func evalCubicAt(p []Point, t float32) Point {
	ev := func(p0, p1, p2, p3 float32) float32 {
		a := p3 + mul(3, p1-p2) - p0
		b := mul(3, p2-(p1+p1)+p0)
		c := mul(3, p1-p0)
		return mul(mul(mul(a, t)+b, t)+c, t) + p0
	}
	return Point{ev(p[0].X, p[1].X, p[2].X, p[3].X), ev(p[0].Y, p[1].Y, p[2].Y, p[3].Y)}
}

func evalCubicDerivative(p []Point, t float32) Point {
	ev := func(p0, p1, p2, p3 float32) float32 {
		a := p3 + mul(3, p1-p2) - p0
		b := p2 - (p1 + p1) + p0
		b += b
		c := p1 - p0
		return mul(mul(a, t)+b, t) + c
	}
	return Point{ev(p[0].X, p[1].X, p[2].X, p[3].X), ev(p[0].Y, p[1].Y, p[2].Y, p[3].Y)}
}

// evalCubicTangentAt matches SkEvalCubicAt's tangent.
func evalCubicTangentAt(p []Point, t float32) Point {
	if (t == 0 && p[0] == p[1]) || (t == 1 && p[2] == p[3]) {
		var tan Point
		if t == 0 {
			tan = sub(p[2], p[0])
		} else {
			tan = sub(p[3], p[1])
		}
		if tan.X == 0 && tan.Y == 0 {
			tan = sub(p[3], p[0])
		}
		return tan
	}
	return evalCubicDerivative(p, t)
}

// findQuadMaxCurvature matches SkFindQuadMaxCurvature.
func findQuadMaxCurvature(p []Point) float32 {
	ax := p[1].X - p[0].X
	ay := p[1].Y - p[0].Y
	bx := p[0].X - p[1].X - p[1].X + p[2].X
	by := p[0].Y - p[1].Y - p[1].Y + p[2].Y
	numer := -(mul(ax, bx) + mul(ay, by))
	denom := mul(bx, bx) + mul(by, by)
	if denom < 0 {
		numer, denom = -numer, -denom
	}
	if numer <= 0 {
		return 0
	}
	if numer >= denom {
		return 1
	}
	return numer / denom
}

// findCubicInflections matches SkFindCubicInflections.
func findCubicInflections(p []Point, t *[2]float32) int {
	ax := p[1].X - p[0].X
	ay := p[1].Y - p[0].Y
	bx := p[2].X - 2*p[1].X + p[0].X
	by := p[2].Y - 2*p[1].Y + p[0].Y
	cx := p[3].X + mul(3, p[1].X-p[2].X) - p[0].X
	cy := p[3].Y + mul(3, p[1].Y-p[2].Y) - p[0].Y
	return findUnitQuadRoots(mul(bx, cy)-mul(by, cx), mul(ax, cy)-mul(ay, cx), mul(ax, by)-mul(ay, bx), t)
}

func pinf(x, lo, hi float32) float32 {
	return maxf(lo, minf(x, hi))
}

func cosf(x float32) float32 { return float32(math.Cos(float64(x))) }

// solveCubicPoly is solve_cubic_poly: the distinct roots in [0, 1] of the
// cubic with coefficients c, in increasing order.
func solveCubicPoly(c *[4]float32, t *[3]float32) int {
	if abs(c[0]) <= scalarNearlyZero {
		var r [2]float32
		n := findUnitQuadRoots(c[1], c[2], c[3], &r)
		t[0], t[1] = r[0], r[1]
		return n
	}
	inva := 1 / c[0]
	a := mul(c[1], inva)
	b := mul(c[2], inva)
	cc := mul(c[3], inva)
	q := (mul(a, a) - mul(b, 3)) / 9
	r := (mul(mul(2*a, a), a) - mul(mul(9, a), b) + mul(27, cc)) / 54
	q3 := mul(mul(q, q), q)
	r2MinusQ3 := mul(r, r) - q3
	adiv3 := a / 3
	if r2MinusQ3 < 0 {
		theta := float32(math.Acos(float64(pinf(r/float32(math.Sqrt(float64(q3))), -1, 1))))
		neg2RootQ := -2 * float32(math.Sqrt(float64(q)))
		const pi = float32(3.14159265)
		t[0] = pinf(mul(neg2RootQ, cosf(theta/3))-adiv3, 0, 1)
		t[1] = pinf(mul(neg2RootQ, cosf((theta+2*pi)/3))-adiv3, 0, 1)
		t[2] = pinf(mul(neg2RootQ, cosf((theta-2*pi)/3))-adiv3, 0, 1)
		for i := 2; i > 0; i-- {
			for j := i; j > 0; j-- {
				if t[j] < t[j-1] {
					t[j], t[j-1] = t[j-1], t[j]
				}
			}
		}
		count := 3
		arr := t[:]
		for n := 3; n > 1; n-- {
			if arr[0] == arr[1] {
				copy(arr[0:n-1], arr[1:n])
				count--
			} else {
				arr = arr[1:]
			}
		}
		return count
	}
	A := abs(r) + float32(math.Sqrt(float64(r2MinusQ3)))
	A = float32(math.Pow(float64(A), float64(float32(0.3333333))))
	if r > 0 {
		A = -A
	}
	if A != 0 {
		A += q / A
	}
	t[0] = pinf(A-adiv3, 0, 1)
	return 1
}

func formulateF1DotF2(s0, s2, s4, s6 float32, coeff *[4]float32) {
	a := s2 - s0
	b := s4 - 2*s2 + s0
	c := s6 + mul(3, s2-s4) - s0
	coeff[0] = mul(c, c)
	coeff[1] = mul(mul(3, b), c)
	coeff[2] = mul(2*b, b) + mul(c, a)
	coeff[3] = mul(a, b)
}

// findCubicMaxCurvature matches SkFindCubicMaxCurvature.
func findCubicMaxCurvature(p []Point, t *[3]float32) int {
	var cx, cy [4]float32
	formulateF1DotF2(p[0].X, p[1].X, p[2].X, p[3].X, &cx)
	formulateF1DotF2(p[0].Y, p[1].Y, p[2].Y, p[3].Y, &cy)
	for i := range cx {
		cx[i] += cy[i]
	}
	return solveCubicPoly(&cx, t)
}

func onSameSide(p []Point, testIndex, lineIndex int) bool {
	origin := p[lineIndex]
	line := sub(p[lineIndex+1], origin)
	c0 := cross(line, sub(p[testIndex], origin))
	c1 := cross(line, sub(p[testIndex+1], origin))
	return mul(c0, c1) >= 0
}

// findCubicCusp matches SkFindCubicCusp: where the cubic has a cusp, or -1.
func findCubicCusp(p []Point) float32 {
	if p[0] == p[1] || p[2] == p[3] {
		return -1
	}
	if onSameSide(p, 0, 2) || onSameSide(p, 2, 0) {
		return -1
	}
	var maxCurvature [3]float32
	roots := findCubicMaxCurvature(p, &maxCurvature)
	for _, testT := range maxCurvature[:roots] {
		if 0 >= testT || testT >= 1 {
			continue
		}
		d := evalCubicDerivative(p, testT)
		mag := dot(d, d)
		precision := mul(distanceToSqd(p[1], p[0])+distanceToSqd(p[2], p[1])+distanceToSqd(p[3], p[2]), 1e-8)
		if mag < precision {
			return testT
		}
	}
	return -1
}
