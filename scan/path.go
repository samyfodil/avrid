// Package scan fills paths with antialiasing exactly as Skia's CPU
// rasterizer does.
package scan

// Verb is a path command.
type Verb uint8

const (
	Move Verb = iota
	Line
	Quad
	Cubic
	Close
	Conic
)

// Point is a point in device space, y down.
type Point struct{ X, Y float32 }

// Path is a sequence of contours as Skia's SkPath holds them: each verb
// takes 1 (Move, Line), 2 (Quad, Conic), 3 (Cubic) or 0 (Close) points,
// and each Conic takes one weight. The slices are kept across Reset, so a
// reused Path does not allocate.
type Path struct {
	Verbs   []Verb
	Points  []Point
	Weights []float32
}

func (p *Path) Reset() {
	p.Verbs, p.Points, p.Weights = p.Verbs[:0], p.Points[:0], p.Weights[:0]
}

func (p *Path) MoveTo(x, y float32) {
	p.Verbs = append(p.Verbs, Move)
	p.Points = append(p.Points, Point{x, y})
}

func (p *Path) LineTo(x, y float32) {
	p.Verbs = append(p.Verbs, Line)
	p.Points = append(p.Points, Point{x, y})
}

func (p *Path) QuadTo(cx, cy, x, y float32) {
	p.Verbs = append(p.Verbs, Quad)
	p.Points = append(p.Points, Point{cx, cy}, Point{x, y})
}

// ConicTo adds a conic as SkPathBuilder::conicTo does: a weight that is
// not positive makes a line to the end, a weight of 1 a quad, and an
// infinite or NaN weight two lines.
func (p *Path) ConicTo(cx, cy, x, y, w float32) {
	switch {
	case w <= 0:
		p.LineTo(x, y)
	case w == 1:
		p.QuadTo(cx, cy, x, y)
	case isFinite32(w):
		p.Verbs = append(p.Verbs, Conic)
		p.Points = append(p.Points, Point{cx, cy}, Point{x, y})
		p.Weights = append(p.Weights, w)
	default:
		p.LineTo(cx, cy)
		p.LineTo(x, y)
	}
}

func (p *Path) CubicTo(c0x, c0y, c1x, c1y, x, y float32) {
	p.Verbs = append(p.Verbs, Cubic)
	p.Points = append(p.Points, Point{c0x, c0y}, Point{c1x, c1y}, Point{x, y})
}

func (p *Path) Close() {
	p.Verbs = append(p.Verbs, Close)
}

// Transform maps the points through affine matrix m (a, b, c, d, e, f),
// each product rounded to float32 before the sums.
func (p *Path) Transform(m [6]float32) {
	for i, q := range p.Points {
		p.Points[i] = Point{mul(m[0], q.X) + mul(m[2], q.Y) + m[4], mul(m[1], q.X) + mul(m[3], q.Y) + m[5]}
	}
}

// ScaleTranslate maps the points through a scale and translate matrix the
// way SkMatrix does: the product is rounded before the translation is added.
func (p *Path) ScaleTranslate(sx, sy, tx, ty float32) {
	for i, q := range p.Points {
		p.Points[i] = Point{mul(q.X, sx) + tx, mul(q.Y, sy) + ty}
	}
}
