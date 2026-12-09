package layout

import (
	"math"
	"unsafe"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/font"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/style"
)

// svgByID is the first element with id in the document being drawn, or 0.
// The table of ids is made on first use. Elements inside a display: none
// subtree are unstyled, and as in Chrome, their gradients and clip paths
// don't exist: they are left out.
func (e *engine) svgByID(id []byte) dom.Ref {
	d := e.doc
	if !e.svgIDsMade {
		e.svgIDsMade = true
		count := 0
		for n := d.FirstChild(e.svgScope); n != 0; n = e.svgNext(n) {
			if _, ok := d.Attr(n, "id"); ok && d.Kind(n) == dom.KindElement {
				count++
			}
		}
		size := 16
		for size < 2*count {
			size *= 2
		}
		e.svgIDs = pagemem.MakeVec[dom.Ref](e.scratch, size)
		slots := e.svgIDs.Slice()
		for n := d.FirstChild(e.svgScope); n != 0; n = e.svgNext(n) {
			if d.Kind(n) != dom.KindElement || d.Aux(n) == 0 {
				continue
			}
			v, ok := d.Attr(n, "id")
			if !ok || len(v) == 0 {
				continue
			}
			i := svgHash(v) & uint32(size-1)
			for ; slots[i] != 0; i = (i + 1) & uint32(size-1) {
				if w, _ := d.Attr(slots[i], "id"); string(w) == string(v) {
					break
				}
			}
			if slots[i] == 0 {
				slots[i] = n
			}
		}
	}
	slots := e.svgIDs.Slice()
	mask := uint32(len(slots) - 1)
	for i := svgHash(id) & mask; slots[i] != 0; i = (i + 1) & mask {
		if w, _ := d.Attr(slots[i], "id"); string(w) == string(id) {
			if u := [2]dom.Ref{slots[i], e.svgRoot}; e.svgUses.Cap() != 0 && (e.svgUses.Len() == 0 || *e.svgUses.Last() != u) {
				e.svgUses.Push(u)
			}
			return slots[i]
		}
	}
	return 0
}

// svgNext is the node after n in tree order.
func (e *engine) svgNext(n dom.Ref) dom.Ref {
	d := e.doc
	if c := d.FirstChild(n); c != 0 {
		return c
	}
	for ; n != 0; n = d.Parent(n) {
		if s := d.Next(n); s != 0 {
			return s
		}
	}
	return 0
}

func svgHash(b []byte) uint32 {
	h := uint32(2166136261)
	for _, c := range b {
		h = (h ^ uint32(c)) * 16777619
	}
	return h
}

// svgServer is the gradient element a paint server reference names, or 0.
func (e *engine) svgServer(ref pagemem.Ref) dom.Ref {
	n := e.svgByID(style.Server(e.mem, ref))
	if n == 0 || !e.svgIsGradient(n) && !e.svgIsPattern(n) {
		return 0
	}
	return n
}

func (e *engine) svgIsGradient(n dom.Ref) bool {
	if e.doc.NS(n) != dom.NSSVG {
		return false
	}
	name := e.doc.Name(n)
	return string(name) == "linearGradient" || string(name) == "radialGradient"
}

// svgHref is the gradient gradient n's href references, or 0.
func (e *engine) svgHref(n dom.Ref) dom.Ref {
	if r := e.svgRef(n); r != n && e.svgIsGradient(r) {
		return r
	}
	return 0
}

// svgRef is the element n's href references, or 0.
func (e *engine) svgRef(n dom.Ref) dom.Ref {
	d := e.doc
	v, ok := d.Attr(n, "href")
	if !ok {
		attrs := d.Attrs(n)
		for i := range attrs {
			if attrs[i].NS == dom.NSXLink && string(d.AttrName(&attrs[i])) == "href" {
				v, ok = d.AttrValue(&attrs[i]), true
				break
			}
		}
	}
	if !ok || len(v) < 2 || v[0] != '#' {
		return 0
	}
	return e.svgByID(v[1:])
}

// svgGradAttr is attribute name of gradient n or, failing that, of the
// gradients its href chain references.
func (e *engine) svgGradAttr(n dom.Ref, name string) ([]byte, bool) {
	for i := 0; n != 0 && i < 8; i++ {
		if v, ok := e.doc.Attr(n, name); ok {
			return v, true
		}
		n = e.svgHref(n)
	}
	return nil, false
}

// svgCoord is a gradient coordinate attribute: a number in user units, or
// a percentage of base; def if missing or invalid.
func (e *engine) svgCoord(n dom.Ref, name string, base, def float32) float32 {
	v, ok := e.svgGradAttr(n, name)
	if !ok {
		return def
	}
	v = trimSpaces(v)
	f, k, ok := style.Number(v)
	if !ok {
		return def
	}
	switch u := v[k:]; {
	case len(u) == 0, string(u) == "px":
	case string(u) == "%":
		f *= float64(base) / 100
	default:
		return def
	}
	return svgClamp(f)
}

// svgGradient is the Gradient record that gradient element n paints a
// shape with, under t at opacity alpha, its pixel positions measured from
// (ox, oy), in a viewport vw by vh. With one stop it is 0 and solid is the
// color to paint; with none, or a degenerate geometry, both are 0.
func (e *engine) svgGradient(n dom.Ref, t svgXform, alpha, vw, vh, ox, oy float32) (gref pagemem.Ref, solid uint32) {
	d := e.doc
	// The stops are those of the first gradient in the chain that has any.
	var stops [64]style.Stop
	ns := 0
	for g, i := n, 0; g != 0 && i < 8 && ns == 0; g, i = e.svgHref(g), i+1 {
		last := float32(0)
		for c := d.FirstChild(g); c != 0 && ns < len(stops)-2; c = d.Next(c) {
			if d.Kind(c) != dom.KindElement || d.NS(c) != dom.NSSVG || string(d.Name(c)) != "stop" {
				continue
			}
			off := float32(0)
			if v, ok := d.Attr(c, "offset"); ok {
				v = trimSpaces(v)
				if f, k, ok := style.Number(v); ok {
					if string(v[k:]) == "%" {
						f /= 100
					}
					off = float32(min(max(f, 0), 1))
				}
			}
			last = max(last, off)
			x := e.svgStyle(c).X(e.mem).Paint
			col := svgAlpha(x.StopColor, x.StopOpacity*alpha)
			stops[ns] = style.Stop{Color: col, Pct: last * 100, Kind: style.StopAt}
			ns++
		}
	}
	switch ns {
	case 0:
		return 0, 0
	case 1:
		return 0, stops[0].Color
	}
	// The table spans offsets 0 to 1, as a repeating gradient's period.
	if stops[0].Pct > 0 {
		copy(stops[1:ns+1], stops[:ns])
		stops[0].Pct = 0
		ns++
	}
	if stops[ns-1].Pct < 100 {
		stops[ns] = stops[ns-1]
		stops[ns].Pct = 100
		ns++
	}

	m := svgXform{a: 1, d: 1}
	bx, by := vw, vh
	if v, _ := e.svgGradAttr(n, "gradientUnits"); string(trimSpaces(v)) != "userSpaceOnUse" {
		b, ok := e.shapeBox, e.shapeBoxOK
		if !ok {
			return 0, 0
		}
		m = svgXform{a: b[2], d: b[3], e: b[0], f: b[1]}
		bx, by = 1, 1
	}
	if v, ok := e.svgGradAttr(n, "gradientTransform"); ok {
		if gt, ok := svgParseTransform(v); ok {
			m = m.then(gt)
		}
	}
	full := t.then(m)
	inv, ok := full.invert()
	if !ok {
		return 0, 0
	}
	g := Gradient{}
	if v, _ := e.svgGradAttr(n, "spreadMethod"); string(trimSpaces(v)) == "repeat" {
		g.Repeat = 1
	}
	if string(d.Name(n)) == "linearGradient" {
		x1, y1 := e.svgCoord(n, "x1", bx, 0), e.svgCoord(n, "y1", by, 0)
		x2, y2 := e.svgCoord(n, "x2", bx, bx), e.svgCoord(n, "y2", by, 0)
		vx, vy := x2-x1, y2-y1
		l2 := mul(vx, vx) + mul(vy, vy)
		if !(l2 > 0) {
			return 0, stops[ns-1].Color
		}
		// t at a canvas point u is (inv(u) - p1)·v / |v|², affine in u.
		p0 := (mul(inv.a, vx) + mul(inv.b, vy)) / l2
		p1 := (mul(inv.c, vx) + mul(inv.d, vy)) / l2
		p2 := (mul(inv.e-x1, vx) + mul(inv.f-y1, vy)) / l2
		g.P = [4]float32{p0, p1, p2 + mul(p0, ox) + mul(p1, oy)}
	} else {
		diag := float32(math.Sqrt(float64(mul(bx, bx)+mul(by, by)) / 2))
		cx, cy := e.svgCoord(n, "cx", bx, bx/2), e.svgCoord(n, "cy", by, by/2)
		r := e.svgCoord(n, "r", diag, diag/2)
		if !(r > 0) {
			return 0, stops[ns-1].Color
		}
		c := full.apply(font.Point{X: cx, Y: cy})
		rx, ry := mul(r, full.scale()), mul(r, full.scale())
		if full.axes() {
			rx, ry = mul(r, abs32(full.a)), mul(r, abs32(full.d))
		}
		if !(rx > 1e-3 && ry > 1e-3) {
			return 0, stops[ns-1].Color
		}
		g.Radial = 1
		g.P = [4]float32{c.X - ox, c.Y - oy, rx, ry}
	}
	for _, v := range g.P {
		if v != v || v > 1e30 || v < -1e30 {
			return 0, 0
		}
	}
	gradientStops(&g, stops[:ns], 1, false, style.SpaceSRGB, 0)
	var sum [3]float32
	for _, s := range stops[:ns] {
		for k := range sum {
			sum[k] += float32(s.Color>>(8*k)&0xff) / 255
		}
	}
	for k, v := range sum {
		g.Lum |= uint32(math.Round(float64(mul(mul(v, 1/float32(ns)), 255)))) << (8 * k)
	}
	gref = e.frame.AllocUninit(uint32(unsafe.Sizeof(Gradient{})), 4)
	*(*Gradient)(e.mem.Ptr(gref)) = g
	return gref, 0
}

// svgBBox is the bounding box of the shape built since svgPathStart, in
// user units: x, y, width, height, ok if it has an area.
func (e *engine) svgBBox() ([4]float32, bool) {
	minX, minY := float32(math.Inf(1)), float32(math.Inf(1))
	maxX, maxY := float32(math.Inf(-1)), float32(math.Inf(-1))
	for _, p := range e.svgPts.Slice() {
		minX, maxX = min(minX, p.X), max(maxX, p.X)
		minY, maxY = min(minY, p.Y), max(maxY, p.Y)
	}
	return [4]float32{minX, minY, maxX - minX, maxY - minY}, maxX > minX && maxY > minY
}

// invert is t's inverse, ok unless t flattens the plane.
func (t svgXform) invert() (svgXform, bool) {
	det := mul(t.a, t.d) - mul(t.b, t.c)
	if !(abs32(det) > 1e-12) {
		return svgXform{}, false
	}
	return svgXform{
		a: t.d / det, b: -t.b / det, c: -t.c / det, d: t.a / det,
		e: (mul(t.c, t.f) - mul(t.d, t.e)) / det, f: (mul(t.b, t.e) - mul(t.a, t.f)) / det,
	}, true
}
