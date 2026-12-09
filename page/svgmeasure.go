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
	f(layout.NewSVGMeasure(p.doc, &p.scratch), vw, vh)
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
