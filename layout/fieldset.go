package layout

import (
	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/style"
)

// legendBox is where a fieldset's legend went.
type legendBox struct {
	x, w, h float32
}

// legendOf is the fieldset's first child legend, which sits in its top
// border rather than in its content.
func (e *engine) legendOf(fieldset dom.Ref) dom.Ref {
	d := e.doc
	for c := d.FirstChild(fieldset); c != 0; c = d.Next(c) {
		if d.IsHTML(c, dom.TagLegend) && e.styleOf(c).Display != style.DisplayNone {
			return c
		}
	}
	return 0
}

func (e *engine) isLegendOf(parent, n dom.Ref) bool {
	return e.doc.IsHTML(parent, dom.TagFieldset) && e.doc.IsHTML(n, dom.TagLegend) && e.legendOf(parent) == n
}

// layLegend lays out a fieldset's legend at the top of its border box.
func (e *engine) layLegend(fieldset dom.Ref, x, w, top float32) legendBox {
	lg := e.legendOf(fieldset)
	if lg == 0 {
		return legendBox{}
	}
	ls := e.styleOf(lg)
	ml, bw := e.hsize(lg, ls, w)
	var st strut
	bottom := e.flowBox(lg, x, w, top, &st, negInf, false)
	return legendBox{x: x + ml, w: bw, h: bottom - top + max(st.sum(), 0)}
}

// fieldsetBorder draws a fieldset's background and border with the top
// edge through the legend's middle, broken where the legend is.
func (e *engine) fieldsetBorder(s *style.Style, bg int, x, top, w, h float32, lg legendBox) {
	edge := top
	if bt := s.Border[style.Top]; lg.h > bt {
		edge = top + (lg.h-bt)/2
	}
	x0, y0, x1, y1 := snap(x), snap(edge), snap(x+w), snap(top+h)
	if bg >= 0 {
		c := e.list.Cmds.At(bg)
		c.X, c.Y, c.W, c.H = x0, y0, max(x1-x0, 0), max(y1-y0, 0)
	}
	if s.BorderStyle == style.BorderNone || s.Flags&style.Hidden != 0 {
		return
	}
	bw := borderWidths(s)
	var square [4][2]float32
	colors := s.BorderRGBA()
	gx0, gx1 := snap(lg.x), snap(lg.x+lg.w)
	key := e.list.key
	e.list.setKey(e.own)
	lo := e.list.borders()
	e.borders(&s.SideStyle, colors, x0, y0, x1, y1, [4]int32{0, bw[1], bw[2], bw[3]}, &square)
	topOnly := [4]int32{bw[0], 0, 0, 0}
	e.borders(&s.SideStyle, colors, x0, y0, max(gx0, x0), y1, topOnly, &square)
	e.borders(&s.SideStyle, colors, min(gx1, x1), y0, x1, y1, topOnly, &square)
	e.list.after(bg, lo)
	e.list.setKey(key)
}
