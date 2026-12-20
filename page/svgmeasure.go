package page

import (
	"strconv"
	"strings"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/layout"
)

// TotalLength is the length of SVG geometry element n's shape in its user
// units, as getTotalLength gives it: 0 for an element without one.
func (n Node) TotalLength() float64 {
	var l float32
	n.measure(func(m *layout.SVGMeasure, vw, vh float32) { l = m.Length(n.ref(), vw, vh) })
	return float64(l)
}

// PointAtLength is the point at distance along SVG geometry element n's
// shape, clamped to its length, as getPointAtLength gives it; not ok for
// a shape without points.
func (n Node) PointAtLength(distance float64) (x, y float64, ok bool) {
	n.measure(func(m *layout.SVGMeasure, vw, vh float32) {
		px, py, k := m.PointAt(n.ref(), vw, vh, float32(distance))
		x, y, ok = float64(px), float64(py), k
	})
	return x, y, ok
}

// BBox is SVG element n's bounding box in its user space, as getBBox
// gives it: x, y, width and height; not ok for an element with none.
func (n Node) BBox() (box [4]float64, ok bool) {
	n.measure(func(m *layout.SVGMeasure, vw, vh float32) {
		b, k := m.BBox(n.ref(), vw, vh)
		box, ok = [4]float64{float64(b[0]), float64(b[1]), float64(b[2]), float64(b[3])}, k
	})
	return box, ok
}

// TextChars is the characters of SVG text content element n, laid out.
func (n Node) TextChars() []layout.SVGChar {
	var cs []layout.SVGChar
	n.measure(func(m *layout.SVGMeasure, vw, vh float32) { cs = m.Chars(nil, n.ref(), vw, vh) })
	return cs
}

// Hit reports whether point (x, y) of SVG geometry element n's user
// space is in its fill, or with stroke, in its stroke.
func (n Node) Hit(x, y float64, stroke bool) bool {
	var in bool
	n.measure(func(m *layout.SVGMeasure, vw, vh float32) {
		in = m.Hit(n.ref(), vw, vh, float32(x), float32(y), stroke)
	})
	return in
}

// SVGTransform is SVG element n's transform into its parent's user space
// where CSS sets it, by its transform or transform-origin: a, b, c, d, e
// and f; not ok where its transform attribute alone gives it.
func (n Node) SVGTransform() (m [6]float64, ok bool) {
	n.measure(func(s *layout.SVGMeasure, vw, vh float32) {
		var t [6]float32
		if t, ok = s.Transform(n.ref(), vw, vh); ok {
			for i, v := range t {
				m[i] = float64(v)
			}
		}
	})
	return m, ok
}

// measure calls f with a measure of the document's shapes, and the size
// of the viewport n's percentages resolve against.
func (n Node) measure(f func(m *layout.SVGMeasure, vw, vh float32)) {
	if !n.node() || n.p.doc.NS(n.ref()) != dom.NSSVG || !n.p.layoutNow() {
		return
	}
	p := n.p
	p.ungenerate()
	vw, vh := n.svgViewport()
	mark := p.scratch.Mark()
	defer p.scratch.Release(mark)
	// What <use> elements show is measured with them.
	p.attachUses(false)
	defer p.detachUses()
	f(layout.NewSVGMeasure(p.doc, p.fc, &p.shaping.res, &p.scratch), vw, vh)
}

// svgViewport is the size of the viewport of n's nearest <svg> ancestor:
// its viewBox's, or its box's.
func (n Node) svgViewport() (w, h float32) {
	d := n.p.doc
	for a := d.Parent(n.ref()); a != 0; a = d.Parent(a) {
		if d.NS(a) != dom.NSSVG || string(d.Name(a)) != "svg" {
			continue
		}
		if v, ok := d.Attr(a, "viewBox"); ok {
			f := strings.FieldsFunc(string(v), func(r rune) bool { return r == ',' || r == ' ' || r == '\t' || r == '\n' || r == '\r' })
			if len(f) == 4 {
				vw, err1 := strconv.ParseFloat(f[2], 32)
				vh, err2 := strconv.ParseFloat(f[3], 32)
				if err1 == nil && err2 == nil && vw > 0 && vh > 0 {
					return float32(vw), float32(vh)
				}
			}
		}
		_, _, bw, bh, _ := n.p.node(a).LayoutBounds()
		return float32(bw), float32(bh)
	}
	return 0, 0
}
