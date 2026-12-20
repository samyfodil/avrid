package layout

import (
	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/font"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/scan"
	"github.com/samyfodil/avrid/style"
)

// SVGMeasure measures the shapes of SVG geometry elements as Chrome's
// getTotalLength and getPointAtLength do, in their user units: a <path>'s
// data walked as Blink's SVGPathQuery walks it, any other shape built as
// layout draws it and measured as SkContourMeasure measures it.
type SVGMeasure struct {
	e    engine
	path scan.Path
	m    scan.ContourMeasure
}

// NewSVGMeasure measures shapes and text of document d, whose styles are
// computed, in the fonts of fc and res, with its buffers in scratch.
func NewSVGMeasure(d *dom.Document, fc *font.Cache, res *Resources, scratch *pagemem.Arena) *SVGMeasure {
	s := &SVGMeasure{}
	s.e.doc, s.e.mem, s.e.scratch, s.e.frame, s.e.fc, s.e.res = d, d.Mem, scratch, scratch, fc, res
	return s
}

// shape builds element n's shape, its percentages of a viewport vw by
// vh, and reports whether it has one.
func (s *SVGMeasure) shape(n dom.Ref, vw, vh float32) bool {
	e := &s.e
	if !e.doc.IsElement(n) || e.doc.NS(n) != dom.NSSVG {
		return false
	}
	e.svgReady()
	if !e.svgShape(n, e.doc.Name(n), svgXform{a: 1, d: 1}, vw, vh) || !e.svgCurveOK {
		return false
	}
	s.path.Reset()
	e.svgCurvePath(&s.path, svgXform{a: 1, d: 1})
	return true
}

// query walks the data of <path> n with q, and reports whether n is one.
func (s *SVGMeasure) query(n dom.Ref, q *svgQuery) bool {
	e := &s.e
	if !e.doc.IsElement(n) || e.doc.NS(n) != dom.NSSVG || string(e.doc.Name(n)) != "path" {
		return false
	}
	e.svgReady()
	v, _ := e.doc.Attr(n, "d")
	e.svgPathStart(1)
	e.svgQuery = q
	e.svgPathData(v)
	e.svgQuery = nil
	return true
}

// Length is the length of element n's shape, the sum of its contours'.
func (s *SVGMeasure) Length(n dom.Ref, vw, vh float32) float32 {
	var q svgQuery
	if s.query(n, &q) {
		return q.total
	}
	if !s.shape(n, vw, vh) {
		return 0
	}
	var total float32
	for s.m.Reset(&s.path, false, 1); s.m.Next(); {
		total += s.m.Length()
	}
	return total
}

// PointAt is the point at distance along element n's shape, clamped to
// its length, as Blink's Path::PointAtLength finds it: on the first
// contour that reaches it, or the shape's first point; not ok if it has
// none.
func (s *SVGMeasure) PointAt(n dom.Ref, vw, vh, distance float32) (x, y float32, ok bool) {
	var q svgQuery
	if s.query(n, &q) {
		if !q.any {
			return 0, 0, false
		}
		p := svgQuery{point: true, desired: min(max(distance, 0), q.total)}
		s.query(n, &p)
		return p.cur.X, p.cur.Y, true
	}
	if !s.shape(n, vw, vh) {
		return 0, 0, false
	}
	var total float32
	for s.m.Reset(&s.path, false, 1); s.m.Next(); {
		total += s.m.Length()
	}
	distance = min(max(distance, 0), total)
	for s.m.Reset(&s.path, false, 1); s.m.Next(); {
		l := s.m.Length()
		if distance <= l {
			if p, _, ok := s.m.PosTan(distance); ok {
				return p.X, p.Y, true
			}
		}
		distance -= l
	}
	if len(s.path.Points) == 0 {
		return 0, 0, false
	}
	return s.path.Points[0].X, s.path.Points[0].Y, true
}

// Transform is the transform of SVG element n into its parent's user
// space, as its CSS transform or transform attribute and its
// transform-origin make it; not ok where its transform attribute alone
// gives it.
func (s *SVGMeasure) Transform(n dom.Ref, vw, vh float32) (m [6]float32, ok bool) {
	e := &s.e
	if e.doc.Aux(n) == 0 {
		return m, false
	}
	x := e.svgStyle(n).X(e.mem)
	_, attr := e.doc.Attr(n, "transform")
	if x.Transform&(style.TransformFn|style.TransformMove|style.TransformRotate|style.TransformScale) == 0 &&
		x.Origin == [2]float32{} && x.OriginPct == [2]float32{} && (!attr || x.Space&style.TransformAttr != 0) {
		return m, false
	}
	e.svgReady()
	t := e.svgTransform(n, svgXform{a: 1, d: 1}, vw, vh)
	return [6]float32{t.a, t.b, t.c, t.d, t.e, t.f}, true
}
