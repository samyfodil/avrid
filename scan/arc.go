package scan

import "math"

// LastPt is the path's last point, if it has one.
func (p *Path) LastPt() (Point, bool) {
	if len(p.Points) == 0 {
		return Point{}, false
	}
	return p.Points[len(p.Points)-1], true
}

func nearlyEqual32(a, b float32) bool { return abs(a-b) <= scalarNearlyZero }

func sinSnap(rad float32) float32 {
	v := float32(math.Sin(float64(rad)))
	if abs(v) <= scalarNearlyZero {
		return 0
	}
	return v
}

func cosSnap(rad float32) float32 {
	v := float32(math.Cos(float64(rad)))
	if abs(v) <= scalarNearlyZero {
		return 0
	}
	return v
}

func degToRad(d float32) float32 { return mul(d, float32(math.Pi/180)) }

// ArcTo adds the arc of the ellipse inscribed in l, t, r, b from
// startDeg, sweeping sweepDeg degrees, as SkPath::arcTo(oval, start,
// sweep, forceMoveTo) does: it starts with a move to its first point if
// forceMoveTo or the path is empty, else a line there unless the path
// already ends there.
func (p *Path) ArcTo(l, t, r, b, startDeg, sweepDeg float32, forceMoveTo bool) {
	if r-l < 0 || b-t < 0 {
		return
	}
	startDeg = float32(math.Mod(float64(startDeg), 360))
	if len(p.Verbs) == 0 {
		forceMoveTo = true
	}
	cx, cy := float32((float64(l)+float64(r))*0.5), float32((float64(t)+float64(b))*0.5)
	add := func(q Point) {
		if last, ok := p.LastPt(); forceMoveTo {
			p.MoveTo(q.X, q.Y)
		} else if !ok || !nearlyEqual32(last.X, q.X) || !nearlyEqual32(last.Y, q.Y) {
			p.LineTo(q.X, q.Y)
		}
	}
	switch {
	case sweepDeg == 0 && (startDeg == 0 || startDeg == 360):
		add(Point{r, cy})
		return
	case r-l == 0 && b-t == 0:
		add(Point{r, t})
		return
	}
	startRad, stopRad := degToRad(startDeg), degToRad(startDeg+sweepDeg)
	start := Point{cosSnap(startRad), sinSnap(startRad)}
	stop := Point{cosSnap(stopRad), sinSnap(stopRad)}
	if start == stop {
		if sw := abs(sweepDeg); sw < 360 && sw > 359 {
			delta := float32(math.Copysign(1.0/512, float64(sweepDeg)))
			for start == stop {
				stopRad -= delta
				stop = Point{cosSnap(stopRad), sinSnap(stopRad)}
			}
		}
	}
	rx, ry := mul(r-l, 0.5), mul(b-t, 0.5)
	if start == stop {
		end := degToRad(startDeg + sweepDeg)
		add(Point{cx + mul(rx, float32(math.Cos(float64(end)))), cy + mul(ry, float32(math.Sin(float64(end))))})
		return
	}
	var cs [5]conic
	n := buildOvalArc(start, stop, sweepDeg <= 0, rx, ry, Point{cx, cy}, &cs)
	if n == 0 {
		add(Point{mul(stop.X, rx) + cx, mul(stop.Y, ry) + cy})
		return
	}
	add(cs[0].pts[0])
	for _, c := range cs[:n] {
		p.ConicTo(c.pts[1].X, c.pts[1].Y, c.pts[2].X, c.pts[2].Y, c.w)
	}
}

// ArcToTangent adds the arc of radius between the lines from the last
// point to (x1, y1) and on to (x2, y2), as SkPath::arcTo(x1, y1, x2, y2,
// radius) does: a line to where it starts, then the arc.
func (p *Path) ArcToTangent(x1, y1, x2, y2, radius float32) {
	start, ok := p.LastPt()
	if !ok {
		p.MoveTo(0, 0)
	}
	if radius == 0 {
		p.LineTo(x1, y1)
		return
	}
	norm := func(x, y float64) (float64, float64) {
		l := math.Sqrt(float64(x*x) + float64(y*y))
		return x / l, y / l
	}
	bx, by := norm(float64(x1-start.X), float64(y1-start.Y))
	ax, ay := norm(float64(x2-x1), float64(y2-y1))
	cosh := float64(bx*ax) + float64(by*ay)
	sinh := float64(bx*ay) - float64(by*ax)
	finite := func(v ...float64) bool {
		for _, f := range v {
			if math.IsNaN(f) || math.IsInf(f, 0) {
				return false
			}
		}
		return true
	}
	if !finite(bx, by, ax, ay) || abs(float32(sinh)) <= scalarNearlyZero {
		p.LineTo(x1, y1)
		return
	}
	dist := abs(float32(float64(radius) * (1 - cosh) / sinh))
	xx, yy := x1-mul(dist, float32(bx)), y1-mul(dist, float32(by))
	after := setLength(float32(ax), float32(ay), dist)
	p.LineTo(xx, yy)
	w := float32(math.Sqrt(float64(float32(0.5 + cosh*0.5))))
	p.ConicTo(x1, y1, x1+after.X, y1+after.Y, w)
}

// FillColor fills p with antialiasing, painting the premultiplied color c
// over px, w×h premultiplied RGBA pixels whose rows are stride pixels
// apart, within clip (x0, y0, x1, y1), as Skia's legacy blitters paint a
// solid color source over an N32 bitmap.
func (f *Filler) FillColor(p *Path, rule FillRule, px []byte, w, h, stride int, clip [4]int, c [4]uint8) {
	if len(px) < 4*((h-1)*stride+w) {
		return
	}
	bounds, ok := f.prepare(p, px, w, h, stride)
	if !ok {
		return
	}
	f.clip = irect{int32(clip[0]), int32(clip[1]), int32(clip[2]), int32(clip[3])}
	if f.clip.isEmpty() {
		return
	}
	f.color = argb{px: px, c: [4]uint32{uint32(c[0]), uint32(c[1]), uint32(c[2]), uint32(c[3])}}
	switch {
	case c == [4]uint8{0, 0, 0, 255}:
		f.color.kind = argbBlack
	case c[3] == 255:
		f.color.kind = argbOpaque
	}
	f.real.argb = &f.color
	f.antiFillPath(bounds, rule == EvenOdd)
	f.real.argb = nil
	f.color.px = nil
}

// FillBlit fills p with antialiasing within clip (x0, y0, x1, y1), which
// is inside the w×h pixels from (0, 0), handing b the blits, as Skia's
// scan converters hand a path's to the blitter under them.
func (f *Filler) FillBlit(p *Path, rule FillRule, b Blitter, w, h int, clip [4]int) {
	bounds, ok := f.prepareSize(p, w, h, w)
	if !ok {
		return
	}
	f.clip = irect{int32(clip[0]), int32(clip[1]), int32(clip[2]), int32(clip[3])}
	if f.clip.isEmpty() {
		return
	}
	f.real.sink = b
	f.antiFillPath(bounds, rule == EvenOdd)
	f.real.sink = nil
}

// FillIn is Fill into dst, whose first pixel is (x0, y0) in p's pixels,
// as a device clipped to clip (x0, y0, x1, y1 in p's pixels) fills p, in
// one piece, not in tiles. dst must be zeroed where p may cover it.
func (f *Filler) FillIn(p *Path, rule FillRule, aliased bool, dst []byte, w, h, stride, x0, y0 int, clip [4]int) {
	bounds, ok := f.prepare(p, dst, w, h, stride)
	if !ok {
		return
	}
	f.real.ox, f.real.oy = int32(x0), int32(y0)
	f.clip = irect{int32(clip[0]), int32(clip[1]), int32(clip[2]), int32(clip[3])}
	if f.clip.isEmpty() {
		return
	}
	if aliased {
		f.fillPathBW(bounds, rule == EvenOdd)
	} else {
		f.antiFillPath(bounds, rule == EvenOdd)
	}
}
