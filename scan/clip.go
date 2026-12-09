package scan

// Line and edge clipping, as SkLineClipper::ClipLine and SkEdgeClipper clip.

type rectF struct{ l, t, r, b float32 }

const scalarNearlyZero = 1.0 / (1 << 12)

func pinUnsorted64(v, l0, l1 float64) float64 {
	if l1 < l0 {
		l0, l1 = l1, l0
	}
	if v < l0 {
		v = l0
	} else if v > l1 {
		v = l1
	}
	return v
}

func pinUnsorted32(v, l0, l1 float32) float32 {
	if l1 < l0 {
		l0, l1 = l1, l0
	}
	if v < l0 {
		v = l0
	} else if v > l1 {
		v = l1
	}
	return v
}

func floatMidpoint(a, b float32) float32 { return float32(0.5 * (float64(a) + float64(b))) }

func sectWithHorizontal(src *[2]Point, y float32) float32 {
	dy := src[1].Y - src[0].Y
	if abs(dy) <= scalarNearlyZero {
		return floatMidpoint(src[0].X, src[1].X)
	}
	x0, y0 := float64(src[0].X), float64(src[0].Y)
	x1, y1 := float64(src[1].X), float64(src[1].Y)
	r := x0 + float64((float64(y)-y0)*(x1-x0))/(y1-y0)
	return float32(pinUnsorted64(r, x0, x1))
}

func sectWithVertical(src *[2]Point, x float32) float32 {
	dx := src[1].X - src[0].X
	if abs(dx) <= scalarNearlyZero {
		return floatMidpoint(src[0].Y, src[1].Y)
	}
	x0, y0 := float64(src[0].X), float64(src[0].Y)
	x1, y1 := float64(src[1].X), float64(src[1].Y)
	return float32(y0 + float64((float64(x)-x0)*(y1-y0))/(x1-x0))
}

func sectClampWithVertical(src *[2]Point, x float32) float32 {
	y := sectWithVertical(src, x)
	return pinUnsorted32(y, src[0].Y, src[1].Y)
}

// clipLine writes up to 3 segments as 4 points to lines and returns the
// segment count.
func clipLine(pts *[2]Point, clip *rectF, lines *[4]Point, canCullToTheRight bool) int {
	i0, i1 := 0, 1
	if !(pts[0].Y < pts[1].Y) {
		i0, i1 = 1, 0
	}
	if pts[i1].Y <= clip.t {
		return 0
	}
	if pts[i0].Y >= clip.b {
		return 0
	}
	tmp := *pts
	if pts[i0].Y < clip.t {
		tmp[i0] = Point{sectWithHorizontal(pts, clip.t), clip.t}
	}
	if tmp[i1].Y > clip.b {
		tmp[i1] = Point{sectWithHorizontal(pts, clip.b), clip.b}
	}

	var storage [4]Point
	var result []Point
	lineCount := 1
	reverse := false
	if pts[0].X < pts[1].X {
		i0, i1 = 0, 1
	} else {
		i0, i1 = 1, 0
		reverse = true
	}
	if tmp[i1].X <= clip.l {
		tmp[0].X, tmp[1].X = clip.l, clip.l
		result = tmp[:]
		reverse = false
	} else if tmp[i0].X >= clip.r {
		if canCullToTheRight {
			return 0
		}
		tmp[0].X, tmp[1].X = clip.r, clip.r
		result = tmp[:]
		reverse = false
	} else {
		n := 0
		if tmp[i0].X < clip.l {
			storage[n] = Point{clip.l, tmp[i0].Y}
			n++
			storage[n] = Point{clip.l, sectClampWithVertical(&tmp, clip.l)}
		} else {
			storage[n] = tmp[i0]
		}
		n++
		if tmp[i1].X > clip.r {
			storage[n] = Point{clip.r, sectClampWithVertical(&tmp, clip.r)}
			n++
			storage[n] = Point{clip.r, tmp[i1].Y}
		} else {
			storage[n] = tmp[i1]
		}
		lineCount = n
		result = storage[:]
	}
	if reverse {
		for i := 0; i <= lineCount; i++ {
			lines[lineCount-i] = result[i]
		}
	} else {
		copy(lines[:lineCount+1], result[:lineCount+1])
	}
	return lineCount
}

// edgeClipper collects the clipped pieces of one segment.
type edgeClipper struct {
	verbs  [18]Verb
	pts    [54]Point
	nv, np int
	cull   bool
}

func (c *edgeClipper) reset() { c.nv, c.np = 0, 0 }

func (c *edgeClipper) appendLine(p0, p1 Point) {
	c.verbs[c.nv] = Line
	c.nv++
	c.pts[c.np], c.pts[c.np+1] = p0, p1
	c.np += 2
}

func (c *edgeClipper) appendVLine(x, y0, y1 float32, reverse bool) {
	if reverse {
		y0, y1 = y1, y0
	}
	c.appendLine(Point{x, y0}, Point{x, y1})
}

func (c *edgeClipper) appendQuad(p []Point, reverse bool) {
	c.verbs[c.nv] = Quad
	c.nv++
	if reverse {
		c.pts[c.np], c.pts[c.np+2] = p[2], p[0]
	} else {
		c.pts[c.np], c.pts[c.np+2] = p[0], p[2]
	}
	c.pts[c.np+1] = p[1]
	c.np += 3
}

func (c *edgeClipper) appendCubic(p []Point, reverse bool) {
	c.verbs[c.nv] = Cubic
	c.nv++
	if reverse {
		for i := 0; i < 4; i++ {
			c.pts[c.np+i] = p[3-i]
		}
	} else {
		copy(c.pts[c.np:c.np+4], p[:4])
	}
	c.np += 4
}

func (c *edgeClipper) clipLine(p0, p1 Point, clip *rectF) {
	c.reset()
	var lines [4]Point
	pts := [2]Point{p0, p1}
	n := clipLine(&pts, clip, &lines, c.cull)
	for i := 0; i < n; i++ {
		c.appendLine(lines[i], lines[i+1])
	}
}

func sortIncreasingY(dst, src []Point, n int) bool {
	if src[0].Y > src[n-1].Y {
		for i := 0; i < n; i++ {
			dst[i] = src[n-i-1]
		}
		return true
	}
	copy(dst[:n], src[:n])
	return false
}

func chopMonoQuadAt(c0, c1, c2, target float32, t *float32) bool {
	A := c0 - c1 - c1 + c2
	B := 2 * (c1 - c0)
	C := c0 - target
	var roots [2]float32
	if findUnitQuadRoots(A, B, C, &roots) != 0 {
		*t = roots[0]
		return true
	}
	return false
}

func chopQuadInY(pts []Point, clip *rectF) {
	var t float32
	var tmp [5]Point
	if pts[0].Y < clip.t {
		if chopMonoQuadAt(pts[0].Y, pts[1].Y, pts[2].Y, clip.t, &t) {
			chopQuadAt(pts, tmp[:], t)
			tmp[2].Y = clip.t
			if tmp[3].Y < clip.t {
				tmp[3].Y = clip.t
			}
			pts[0], pts[1] = tmp[2], tmp[3]
		} else {
			for i := 0; i < 3; i++ {
				if pts[i].Y < clip.t {
					pts[i].Y = clip.t
				}
			}
		}
	}
	if pts[2].Y > clip.b {
		if chopMonoQuadAt(pts[0].Y, pts[1].Y, pts[2].Y, clip.b, &t) {
			chopQuadAt(pts, tmp[:], t)
			if tmp[1].Y > clip.b {
				tmp[1].Y = clip.b
			}
			tmp[2].Y = clip.b
			pts[1], pts[2] = tmp[1], tmp[2]
		} else {
			for i := 0; i < 3; i++ {
				if pts[i].Y > clip.b {
					pts[i].Y = clip.b
				}
			}
		}
	}
}

func (c *edgeClipper) clipMonoQuad(src []Point, clip *rectF) {
	var pts [3]Point
	reverse := sortIncreasingY(pts[:], src, 3)
	if pts[2].Y <= clip.t || pts[0].Y >= clip.b {
		return
	}
	chopQuadInY(pts[:], clip)
	if pts[0].X > pts[2].X {
		pts[0], pts[2] = pts[2], pts[0]
		reverse = !reverse
	}
	if pts[2].X <= clip.l {
		c.appendVLine(clip.l, pts[0].Y, pts[2].Y, reverse)
		return
	}
	if pts[0].X >= clip.r {
		if !c.cull {
			c.appendVLine(clip.r, pts[0].Y, pts[2].Y, reverse)
		}
		return
	}
	var t float32
	var tmp [5]Point
	if pts[0].X < clip.l {
		if chopMonoQuadAt(pts[0].X, pts[1].X, pts[2].X, clip.l, &t) {
			chopQuadAt(pts[:], tmp[:], t)
			c.appendVLine(clip.l, tmp[0].Y, tmp[2].Y, reverse)
			tmp[2].X = clip.l
			if tmp[3].X < clip.l {
				tmp[3].X = clip.l
			}
			pts[0], pts[1] = tmp[2], tmp[3]
		} else {
			c.appendVLine(clip.l, pts[0].Y, pts[2].Y, reverse)
			return
		}
	}
	if pts[2].X > clip.r {
		if chopMonoQuadAt(pts[0].X, pts[1].X, pts[2].X, clip.r, &t) {
			chopQuadAt(pts[:], tmp[:], t)
			if tmp[1].X > clip.r {
				tmp[1].X = clip.r
			}
			tmp[2].X = clip.r
			c.appendQuad(tmp[:], reverse)
			c.appendVLine(clip.r, tmp[2].Y, tmp[4].Y, reverse)
		} else {
			if pts[1].X > clip.r {
				pts[1].X = clip.r
			}
			if pts[2].X > clip.r {
				pts[2].X = clip.r
			}
			c.appendQuad(pts[:], reverse)
		}
	} else {
		c.appendQuad(pts[:], reverse)
	}
}

func boundsOrEmpty(pts []Point) rectF {
	l, t, r, b := pts[0].X, pts[0].Y, pts[0].X, pts[0].Y
	var nx, ny float32
	for _, p := range pts {
		l = fminf(p.X, l)
		t = fminf(p.Y, t)
		r = fmaxf(p.X, r)
		b = fmaxf(p.Y, b)
		nx = mul(nx, p.X)
		ny = mul(ny, p.Y)
	}
	if !(nx == 0 && ny == 0) {
		return rectF{}
	}
	return rectF{l, t, r, b}
}

func (c *edgeClipper) clipQuad(src []Point, clip *rectF) {
	c.reset()
	bounds := boundsOrEmpty(src[:3])
	if bounds.t >= clip.b || bounds.b <= clip.t {
		return
	}
	var monoY [5]Point
	countY := chopQuadAtYExtrema(src, monoY[:])
	for y := 0; y <= countY; y++ {
		var monoX [5]Point
		countX := chopQuadAtXExtrema(monoY[y*2:], monoX[:])
		for x := 0; x <= countX; x++ {
			c.clipMonoQuad(monoX[x*2:], clip)
		}
	}
}

func monoCubicClosestT(src []Point, y bool, x float32) float32 {
	var s0, s1, s2, s3 float32
	if y {
		s0, s1, s2, s3 = src[0].Y, src[1].Y, src[2].Y, src[3].Y
	} else {
		s0, s1, s2, s3 = src[0].X, src[1].X, src[2].X, src[3].X
	}
	t := float32(0.5)
	var lastT, bestT float32
	step := float32(0.25)
	D := s0
	A := s3 + mul(3, s1-s2) - D
	B := mul(3, s2-s1-s1+D)
	C := mul(3, s1-D)
	x -= D
	closest := float32(3.40282346638528859811704183484516925440e+38)
	for {
		loc := mul(mul(mul(A, t)+B, t)+C, t)
		dist := abs(loc - x)
		if closest > dist {
			closest = dist
			bestT = t
		}
		lastT = t
		if loc < x {
			t += step
		} else {
			t -= step
		}
		step *= 0.5
		if !(closest > 0.25 && lastT != t) {
			break
		}
	}
	return bestT
}

func chopMonoCubicAtAxis(src []Point, v float32, y bool, dst []Point) {
	if chopMonoCubicAt(src, v, y, dst) {
		return
	}
	chopCubicAt(src, dst, monoCubicClosestT(src, y, v))
}

func chopCubicInY(pts []Point, clip *rectF) {
	if pts[0].Y < clip.t {
		var tmp [7]Point
		chopMonoCubicAtAxis(pts, clip.t, true, tmp[:])
		if tmp[3].Y < clip.t && tmp[4].Y < clip.t && tmp[5].Y < clip.t {
			var tmp2 [4]Point
			copy(tmp2[:], tmp[3:7])
			chopMonoCubicAtAxis(tmp2[:], clip.t, true, tmp[:])
		}
		tmp[3].Y = clip.t
		if tmp[4].Y < clip.t {
			tmp[4].Y = clip.t
		}
		pts[0], pts[1], pts[2] = tmp[3], tmp[4], tmp[5]
	}
	if pts[3].Y > clip.b {
		var tmp [7]Point
		chopMonoCubicAtAxis(pts, clip.b, true, tmp[:])
		tmp[3].Y = clip.b
		if tmp[2].Y > clip.b {
			tmp[2].Y = clip.b
		}
		pts[1], pts[2], pts[3] = tmp[1], tmp[2], tmp[3]
	}
}

func (c *edgeClipper) clipMonoCubic(src []Point, clip *rectF) {
	var pts [4]Point
	reverse := sortIncreasingY(pts[:], src, 4)
	if pts[3].Y <= clip.t || pts[0].Y >= clip.b {
		return
	}
	chopCubicInY(pts[:], clip)
	if pts[0].X > pts[3].X {
		pts[0], pts[3] = pts[3], pts[0]
		pts[1], pts[2] = pts[2], pts[1]
		reverse = !reverse
	}
	if pts[3].X <= clip.l {
		c.appendVLine(clip.l, pts[0].Y, pts[3].Y, reverse)
		return
	}
	if pts[0].X >= clip.r {
		if !c.cull {
			c.appendVLine(clip.r, pts[0].Y, pts[3].Y, reverse)
		}
		return
	}
	if pts[0].X < clip.l {
		var tmp [7]Point
		chopMonoCubicAtAxis(pts[:], clip.l, false, tmp[:])
		c.appendVLine(clip.l, tmp[0].Y, tmp[3].Y, reverse)
		tmp[3].X = clip.l
		if tmp[4].X < clip.l {
			tmp[4].X = clip.l
		}
		pts[0], pts[1], pts[2] = tmp[3], tmp[4], tmp[5]
	}
	if pts[3].X > clip.r {
		var tmp [7]Point
		chopMonoCubicAtAxis(pts[:], clip.r, false, tmp[:])
		tmp[3].X = clip.r
		if tmp[2].X > clip.r {
			tmp[2].X = clip.r
		}
		c.appendCubic(tmp[:], reverse)
		c.appendVLine(clip.r, tmp[3].Y, tmp[6].Y, reverse)
	} else {
		c.appendCubic(pts[:], reverse)
	}
}

func (c *edgeClipper) clipCubic(src []Point, clip *rectF) {
	c.reset()
	bounds := boundsOrEmpty(src[:4])
	if bounds.b > clip.t && bounds.t < clip.b {
		const limit = 1 << 22
		if bounds.l < -limit || bounds.t < -limit || bounds.r > limit || bounds.b > limit {
			c.clipLine(src[0], src[3], clip)
			return
		}
		var monoY [10]Point
		countY := chopCubicAtYExtrema(src, monoY[:])
		for y := 0; y <= countY; y++ {
			var monoX [10]Point
			countX := chopCubicAtXExtrema(monoY[y*3:], monoX[:])
			for x := 0; x <= countX; x++ {
				c.clipMonoCubic(monoX[x*3:], clip)
			}
		}
	}
}
