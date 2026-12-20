package layout

import (
	"math"
	"unsafe"

	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/scan"
	"github.com/samyfodil/avrid/style"
)

// ClipShape is the path a clip-path basic shape clips its box's layer to,
// in frame memory: NV verbs, NP points and NW conic weights, the points
// relative to the cmdMask's top left, and the enclosing rectangle of its
// bounds, Bounds, which Blink clips it to. Blink clips to a polygon or a
// path() as to a path, inside that rectangle, set in Boxed, and to the
// other shapes as to a rounded rectangle.
type ClipShape struct {
	Verbs, Pts, Weights pagemem.Ref
	NV, NP, NW          uint32
	EvenOdd             uint32
	Bounds              [4]int32
	Boxed               uint32
	lowered             uint32
}

// clipBox sets the cmdMask of the box being laid out with a clip-path
// shape, ex's, to the box's snapped border box [x0, x1)×[y0, y1) and the
// path Blink clips it with, for its border box at (x, y), w×h, with
// corner radii r.
func (e *engine) clipBox(s *style.Style, ex *style.Ext, x, y, w, h float32, x0, y0, x1, y1 int32, r *[4][2]float32) {
	c := e.list.Cmds.At(int(e.clipRec - 1))
	if c.W > 0 || e.dry {
		return
	}
	c.X, c.Y, c.W, c.H = x0, y0, max(x1-x0, 1), max(y1-y0, 1)
	cs, vals, data := style.Shape(e.mem, ex.Paint.ClipShape)
	// Blink lays boxes out in 64ths of a pixel.
	x, y = lu(x), lu(y)
	box := [4]float32{x, y, x + lu(w), y + lu(h)}
	rr := *r
	bw := borderWidths(s)
	switch cs.Box {
	case style.GeomPadding:
		box = [4]float32{box[0] + float32(bw[3]), box[1] + float32(bw[0]), box[2] - float32(bw[1]), box[3] - float32(bw[2])}
		rr = insetRadii(r, bw)
	case style.GeomContent:
		in := [4]float32{float32(bw[0]) + s.Pad[0], float32(bw[1]) + s.Pad[1], float32(bw[2]) + s.Pad[2], float32(bw[3]) + s.Pad[3]}
		box = [4]float32{box[0] + in[3], box[1] + in[0], box[2] - in[1], box[3] - in[2]}
		rr = insetRadiiF(r, in)
	case style.GeomMargin:
		m := s.Margin
		box = [4]float32{box[0] - m[3], box[1] - m[0], box[2] + m[1], box[3] + m[2]}
		rr = outsetRadii(r, m)
	}
	p := &e.rast().path
	evenOdd := cs.EvenOdd != 0
	e.shapePath(p, cs, vals, data, box, &rr, true)
	lm := (*LayerMask)(e.mem.Ptr(c.Mask))
	lm.Shape = e.frame.Alloc(uint32(unsafe.Sizeof(ClipShape{})), 4)
	sh := (*ClipShape)(e.mem.Ptr(lm.Shape))
	sh.EvenOdd = uint32(bit(evenOdd))
	sh.Boxed = uint32(bit(cs.Kind == style.ShapePolygon || cs.Kind == style.ShapePath))
	fx0, fy0 := float32(math.Inf(1)), float32(math.Inf(1))
	fx1, fy1 := float32(math.Inf(-1)), float32(math.Inf(-1))
	for _, q := range p.Points {
		fx0, fy0, fx1, fy1 = min(fx0, q.X), min(fy0, q.Y), max(fx1, q.X), max(fy1, q.Y)
	}
	if !(fx1 > fx0 && fy1 > fy0) || fx0 < -1<<24 || fy0 < -1<<24 || fx1 > 1<<24 || fy1 > 1<<24 {
		return
	}
	ox, oy := float32(x0), float32(y0)
	sh.Bounds = [4]int32{int32(math.Floor(float64(fx0 - ox))), int32(math.Floor(float64(fy0 - oy))),
		int32(math.Ceil(float64(fx1 - ox))), int32(math.Ceil(float64(fy1 - oy)))}
	sh.NV, sh.NP, sh.NW = uint32(len(p.Verbs)), uint32(len(p.Points)), uint32(len(p.Weights))
	sh.Verbs = e.frame.Alloc(sh.NV, 4)
	sh.Pts = e.frame.Alloc(8*sh.NP, 4)
	sh.Weights = e.frame.Alloc(4*max(sh.NW, 1), 4)
	copy(unsafe.Slice((*scan.Verb)(e.mem.Ptr(sh.Verbs)), sh.NV), p.Verbs)
	pts := unsafe.Slice((*scan.Point)(e.mem.Ptr(sh.Pts)), sh.NP)
	for i, q := range p.Points {
		pts[i] = scan.Point{X: q.X - ox, Y: q.Y - oy}
	}
	copy(unsafe.Slice((*float32)(e.mem.Ptr(sh.Weights)), sh.NW), p.Weights)
}

// shapePath sets p to the path of clip shape cs, with its values vals or
// its path data, in reference box box, x0, y0, x1 and y1, whose corners
// are rounded rr; snap has an inset whose edges are near whole pixels
// meet them, as Skia's clip to a rectangle does.
func (e *engine) shapePath(p *scan.Path, cs *style.ClipShape, vals [][2]float32, data []byte, box [4]float32, rr *[4][2]float32, snap bool) {
	bx, by := box[0], box[1]
	W, H := max(box[2]-box[0], 0), max(box[3]-box[1], 0)
	res := func(v [2]float32, base float32) float32 {
		if v[1] == 0 {
			return v[0]
		}
		return v[0] + v[1]*base/100
	}
	p.Reset()
	switch cs.Kind {
	case style.ShapeBox:
		rrectPath(p, box[0], box[1], box[0]+W, box[1]+H, rr)
	case style.ShapeInset:
		left, top := res(vals[3], W), res(vals[0], H)
		iw := max(W-left-res(vals[1], W), 0)
		ih := max(H-top-res(vals[2], H), 0)
		var ir [4][2]float32
		for i := range ir {
			ir[i] = [2]float32{res(vals[4+2*i], W), res(vals[5+2*i], H)}
		}
		constrainRadii(&ir, iw, ih)
		ix0, iy0 := left+bx, top+by
		ix1, iy1 := ix0+iw, iy0+ih
		if snap && ir == ([4][2]float32{}) && nearlyIntegral(ix0) && nearlyIntegral(iy0) && nearlyIntegral(ix1) && nearlyIntegral(iy1) {
			// Skia clips to a rectangle this close to whole pixels
			// without antialiasing.
			ix0, iy0 = float32(math.Floor(float64(ix0)+0.5)), float32(math.Floor(float64(iy0)+0.5))
			ix1, iy1 = float32(math.Floor(float64(ix1)+0.5)), float32(math.Floor(float64(iy1)+0.5))
		}
		rrectPath(p, ix0, iy0, ix1, iy1, &ir)
	case style.ShapeCircle:
		cx, cy := res(vals[1], W), res(vals[2], H)
		var rad float32
		switch cs.Radii & 3 {
		case style.RadiusClosest:
			rad = min(min(abs32(cx), abs32(W-cx)), min(abs32(cy), abs32(H-cy)))
		case style.RadiusFarthest:
			rad = max(max(cx, abs32(W-cx)), max(cy, abs32(H-cy)))
		default:
			rad = res(vals[0], float32(math.Hypot(float64(W), float64(H)))/float32(math.Sqrt2))
		}
		ovalPath(p, cx+bx, cy+by, rad, rad)
	case style.ShapeEllipse:
		cx, cy := res(vals[2], W), res(vals[3], H)
		radius := func(i int, c, side float32) float32 {
			switch cs.Radii >> (2 * i) & 3 {
			case style.RadiusClosest:
				return min(abs32(c), abs32(side-c))
			case style.RadiusFarthest:
				return max(c, abs32(side-c))
			}
			return res(vals[i], side)
		}
		ovalPath(p, cx+bx, cy+by, radius(0, cx, W), radius(1, cy, H))
	case style.ShapePolygon:
		for i := 0; i+1 < len(vals); i += 2 {
			px, py := res(vals[i], W)+bx, res(vals[i+1], H)+by
			if i == 0 {
				p.MoveTo(px, py)
			} else {
				p.LineTo(px, py)
			}
		}
		p.Close()
	case style.ShapePath:
		e.svgReady()
		e.svgPathStart(0.25)
		e.svgPathData(data)
		if e.svgCurveOK {
			e.svgCurvePath(p, svgXform{a: 1, d: 1, e: bx, f: by})
		}
	}
}

func bit(b bool) uint8 {
	if b {
		return 1
	}
	return 0
}

// nearlyIntegral matches Skia's test for an edge of a rectangle clip close
// enough to a whole pixel to clip without antialiasing.
func nearlyIntegral(v float32) bool {
	const domain = float32(1) / 4
	v += domain / 2
	return v-float32(math.Floor(float64(v))) < domain
}

// ovalPath adds the ellipse around (cx, cy) with radii rx, ry, if it is
// not empty, as SkPath adds an oval rounded rectangle: clockwise from its
// left end.
func ovalPath(p *scan.Path, cx, cy, rx, ry float32) {
	if !(rx > 0 && ry > 0) {
		return
	}
	x0, y0 := cx-rx, cy-ry
	x1, y1 := x0+rx*2, y0+ry*2
	// SkRect's center is the midpoint in double.
	mx, my := float32(0.5*(float64(x0)+float64(x1))), float32(0.5*(float64(y0)+float64(y1)))
	p.MoveTo(x0, my)
	p.ConicTo(x0, y0, mx, y0, conicWeight)
	p.ConicTo(x1, y0, x1, my, conicWeight)
	p.ConicTo(x1, y1, mx, y1, conicWeight)
	p.ConicTo(x0, y1, x0, my, conicWeight)
	p.Close()
}

// constrainRadii scales radii r down together until adjacent ones fit a
// w×h rectangle, as Blink's FloatRoundedRect::ConstrainRadii does, a
// corner left with a zero radius losing both.
func constrainRadii(r *[4][2]float32, w, h float32) {
	f := 1.0
	fit := func(a, b, side float32) {
		if sum := float64(a) + float64(b); sum > float64(side) {
			f = min(f, float64(side)/sum)
		}
	}
	fit(r[0][0], r[1][0], w)
	fit(r[3][0], r[2][0], w)
	fit(r[0][1], r[3][1], h)
	fit(r[1][1], r[2][1], h)
	for i := range r {
		if f != 1 {
			r[i] = [2]float32{r[i][0] * float32(f), r[i][1] * float32(f)}
		}
		if r[i][0] <= 0 || r[i][1] <= 0 {
			r[i] = [2]float32{}
		}
	}
}

// outsetRadii is r grown by margins m (top, right, bottom, left) as a
// shadow's spread grows them.
func outsetRadii(r *[4][2]float32, m [4]float32) [4][2]float32 {
	h := [4]float32{m[3], m[1], m[1], m[3]}
	v := [4]float32{m[0], m[0], m[2], m[2]}
	grow := func(c, s float32) float32 {
		if c <= 0 {
			return 0
		}
		if s > 0 && c < s {
			k := c/s - 1
			return c + mul(s, 1+mul(mul(k, k), k))
		}
		return max(c+s, 0)
	}
	var o [4][2]float32
	for i, c := range r {
		o[i] = [2]float32{grow(c[0], h[i]), grow(c[1], v[i])}
		if o[i][0] == 0 || o[i][1] == 0 {
			o[i] = [2]float32{}
		}
	}
	return o
}

// maxClipCover is the most pixels a clip-path's coverage takes; a larger
// one leaves nothing drawn.
const maxClipCover = 1 << 24

// clipCover fills the coverage of clip shape lm.Shape, its cmdMask at
// (ox, oy), as Skia builds the antialiased clip it is, in lm.Cov over
// the part of it within lim (x0, y0, x1, y1), filled whole if plain and
// otherwise in Chrome's tiles.
func (e *engine) clipCover(lm *LayerMask, ox, oy int32, lim [4]int32, plain bool, frame *pagemem.Arena) {
	sh := (*ClipShape)(e.mem.Ptr(lm.Shape))
	grow := 1 - int32(sh.Boxed)
	b := [4]int32{sh.Bounds[0] + ox - grow, sh.Bounds[1] + oy - grow, sh.Bounds[2] + ox + grow, sh.Bounds[3] + oy + grow}
	x0, y0, x1, y1 := max(b[0], lim[0]), max(b[1], lim[1]), min(b[2], lim[2]), min(b[3], lim[3])
	w, h := x1-x0, y1-y0
	if sh.NV == 0 || w <= 0 || h <= 0 || int64(w)*int64(h) > maxClipCover {
		lm.CovRect = [4]int32{}
		lm.Cov = frame.Alloc(1, 16)
		return
	}
	p, rule := e.clipShapePath(sh, ox, oy)
	lm.Cov = frame.Alloc(uint32(w*h), 16)
	dst := e.mem.Slice(lm.Cov, uint32(w*h))
	clear(dst)
	ras := e.rast()
	ras.fill.RLE = true
	if plain {
		ras.fill.FillWindow(p, rule, dst, int(w), int(h), int(w), int(x0), int(y0))
	} else {
		ras.fill.FillClipped(p, rule, dst, int(w), int(h), int(w), int(x0), int(y0), [4]int{int(b[0]), int(b[1]), int(b[2]), int(b[3])})
	}
	ras.fill.RLE = false
	lm.CovRect = [4]int32{x0, y0, x1, y1}
}

// clipShapePath is the path of clip shape sh, its cmdMask at (ox, oy), in
// e.rast().path, and its fill rule.
func (e *engine) clipShapePath(sh *ClipShape, ox, oy int32) (*scan.Path, scan.FillRule) {
	p := &e.rast().path
	p.Reset()
	p.Verbs = append(p.Verbs, unsafe.Slice((*scan.Verb)(e.mem.Ptr(sh.Verbs)), sh.NV)...)
	fx, fy := float32(ox), float32(oy)
	for _, q := range unsafe.Slice((*scan.Point)(e.mem.Ptr(sh.Pts)), sh.NP) {
		p.Points = append(p.Points, scan.Point{X: q.X + fx, Y: q.Y + fy})
	}
	p.Weights = append(p.Weights, unsafe.Slice((*float32)(e.mem.Ptr(sh.Weights)), sh.NW)...)
	if sh.EvenOdd != 0 {
		return p, scan.EvenOdd
	}
	return p, scan.NonZero
}

// lowerClipShape fills lm.Cov with the coverage of its clip shape drawn
// under m, as Skia clips to it: if Boxed, to the antialiased rectangle
// around it that Blink clips to first, then to the path, the two
// multiplied.
func (e *engine) lowerClipShape(lm *LayerMask, m *[6]float32, frame *pagemem.Arena) {
	sh := (*ClipShape)(e.mem.Ptr(lm.Shape))
	if sh.lowered != 0 {
		return
	}
	sh.lowered = 1
	lm.CovRect = [4]int32{}
	lm.Cov = frame.Alloc(1, 16)
	if sh.NV == 0 {
		return
	}
	ox, oy := int32(lm.Box[0]), int32(lm.Box[1])
	b := sh.Bounds
	p := &e.rast().path
	p.Reset()
	rrectPath(p, float32(b[0]+ox), float32(b[1]+oy), float32(b[2]+ox), float32(b[3]+oy), &[4][2]float32{})
	p.Transform(*m)
	fx0, fy0 := float32(math.Inf(1)), float32(math.Inf(1))
	fx1, fy1 := float32(math.Inf(-1)), float32(math.Inf(-1))
	for _, q := range p.Points {
		fx0, fy0, fx1, fy1 = min(fx0, q.X), min(fy0, q.Y), max(fx1, q.X), max(fy1, q.Y)
	}
	// Without the rectangle, the antialiased edge may reach a pixel past
	// the shape's bounds.
	grow := 1 - int32(sh.Boxed)
	mx0, my0 := int32(math.Floor(float64(fx0)))-grow, int32(math.Floor(float64(fy0)))-grow
	w, h := int32(math.Ceil(float64(fx1)))+grow-mx0, int32(math.Ceil(float64(fy1)))+grow-my0
	if w <= 0 || h <= 0 || int64(w)*int64(h) > maxLowered/2 {
		return
	}
	n := uint32(w * h)
	box := frame.Alloc(n, 16)
	cov := frame.Alloc(n, 16)
	ras := e.rast()
	ras.fill.RLE = true
	e.fillDevice(p, scan.NonZero, e.mem.Slice(box, n), w, h, mx0, my0)
	q, rule := e.clipShapePath(sh, ox, oy)
	q.Transform(*m)
	e.fillDevice(q, rule, e.mem.Slice(cov, n), w, h, mx0, my0)
	ras.fill.RLE = false
	if sh.Boxed != 0 {
		c := e.mem.Slice(cov, n)
		for i, v := range e.mem.Slice(box, n) {
			c[i] = mulDiv255Round(c[i], v)
		}
	}
	lm.Cov, lm.CovRect = cov, [4]int32{mx0, my0, mx0 + w, my0 + h}
}

// mulDiv255Round matches Skia's SkMulDiv255Round, how it intersects
// antialiased clips.
func mulDiv255Round(a, b byte) byte {
	p := uint32(a)*uint32(b) + 128
	return byte((p + p>>8) >> 8)
}

var clipOut = float32(100)
