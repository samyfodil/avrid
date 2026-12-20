package style

import (
	"unsafe"

	"github.com/samyfodil/avrid/css"
	"github.com/samyfodil/avrid/pagemem"
)

// ClipShape is a clip-path basic shape or reference box, in page memory,
// N values following it: for ShapePath N bytes of path data, for the
// others N lengths, each px then a percentage of the reference box's width
// (even values) or height (odd ones). An inset has its top, right, bottom
// and left offsets, then the top left, top right, bottom right and bottom
// left radii, each horizontal then vertical; a circle its radius, then its
// center; an ellipse its two radii, then its center; a polygon its points.
// The radius of a circle counts as horizontal: it is a percentage of the
// box's diagonal over √2.
type ClipShape struct {
	Kind uint8
	Box  uint8 // the reference box, a GeomBox
	// EvenOdd is a polygon's or path's fill rule.
	EvenOdd uint8
	// Radii says, two bits per radius of a circle or an ellipse, which are
	// a RadiusClosest or RadiusFarthest side keyword instead, and has
	// ShapeAt set if the shape's center is given.
	Radii uint8
	N     uint32
}

// ClipShape kinds.
const (
	ShapeBox = iota
	ShapeInset
	ShapeCircle
	ShapeEllipse
	ShapePolygon
	ShapePath
)

// Reference boxes. A CSS box takes fill-box, stroke-box and view-box as
// its border box; an SVG element takes padding-box and content-box as its
// fill-box, and border-box and margin-box as its stroke-box.
const (
	GeomBorder = iota
	GeomPadding
	GeomContent
	GeomMargin
	GeomFill
	GeomStroke
	GeomView
)

// Radius keywords, in ClipShape.Radii, and the flag of a center given.
const (
	RadiusClosest  = 1
	RadiusFarthest = 2
	ShapeAt        = 1 << 4
)

// Shape is the clip-path shape at ref, in m, and its values.
func Shape(m *pagemem.Memory, ref pagemem.Ref) (*ClipShape, [][2]float32, []byte) {
	cs := (*ClipShape)(m.Ptr(ref))
	at := ref + pagemem.Ref(unsafe.Sizeof(ClipShape{}))
	if cs.Kind == ShapePath {
		return cs, nil, m.Slice(at, cs.N)
	}
	if cs.N == 0 {
		return cs, nil, nil
	}
	return cs, unsafe.Slice((*[2]float32)(m.Ptr(at)), cs.N), nil
}

// clipShape reads a basic shape, a reference box, or both, in either
// order, into a ClipShape.
func (a *applier) clipShape(r *reader) (pagemem.Ref, bool) {
	var cs ClipShape
	var vals [maxShapeValues][2]float32
	var data []byte
	box, shape := false, false
	for !r.done() {
		if w, ok := r.ident(); ok {
			b, ok := geomBox(w)
			if !ok || box {
				return 0, false
			}
			cs.Box, box = b, true
			continue
		}
		name, args, ok := r.function()
		if !ok || shape {
			return 0, false
		}
		shape = true
		var n int
		switch {
		case equalFold(name, "inset"):
			cs.Kind = ShapeInset
			n, ok = a.insetShape(&args, &vals)
		case equalFold(name, "rect"):
			cs.Kind = ShapeInset
			n, ok = a.rectShape(&args, &vals)
		case equalFold(name, "xywh"):
			cs.Kind = ShapeInset
			n, ok = a.xywh(&args, &vals)
		case equalFold(name, "circle"):
			cs.Kind = ShapeCircle
			n, ok = a.circle(&args, &vals, &cs)
		case equalFold(name, "ellipse"):
			cs.Kind = ShapeEllipse
			n, ok = a.ellipse(&args, &vals, &cs)
		case equalFold(name, "polygon"):
			cs.Kind = ShapePolygon
			n, ok = a.polygon(&args, &vals, &cs)
		case equalFold(name, "path"):
			cs.Kind = ShapePath
			data, ok = pathShape(&args, &cs)
			n = len(data)
		default:
			ok = false
		}
		if !ok || !args.done() {
			return 0, false
		}
		cs.N = uint32(n)
	}
	if !box && !shape {
		return 0, false
	}
	if a.arena == nil {
		return 0, true
	}
	head := uint32(unsafe.Sizeof(ClipShape{}))
	size := cs.N * 8
	if cs.Kind == ShapePath {
		size = cs.N
	}
	ref := a.alloc(head + size)
	m := a.arena.Memory()
	*(*ClipShape)(m.Ptr(ref)) = cs
	if cs.Kind == ShapePath {
		copy(m.Slice(ref+pagemem.Ref(head), cs.N), data)
	} else if cs.N > 0 {
		copy(unsafe.Slice((*[2]float32)(m.Ptr(ref+pagemem.Ref(head))), cs.N), vals[:cs.N])
	}
	return a.kept(ref, head+size), true
}

// maxShapeValues bounds a shape's lengths: a polygon of up to 512 points.
const maxShapeValues = 1024

func geomBox(w []byte) (uint8, bool) {
	switch {
	case equalFold(w, "border-box"):
		return GeomBorder, true
	case equalFold(w, "fill-box"):
		return GeomFill, true
	case equalFold(w, "stroke-box"):
		return GeomStroke, true
	case equalFold(w, "view-box"):
		return GeomView, true
	case equalFold(w, "padding-box"):
		return GeomPadding, true
	case equalFold(w, "content-box"):
		return GeomContent, true
	case equalFold(w, "margin-box"):
		return GeomMargin, true
	}
	return 0, false
}

func pair(v lenPct) [2]float32 { return [2]float32{v.px, v.pct} }

// insetShape reads inset()'s one to four offsets and its optional round radii.
func (a *applier) insetShape(r *reader, vals *[maxShapeValues][2]float32) (int, bool) {
	l := a.lengths(a.emSize())
	var side [4]lenPct
	n := 0
	for n < 4 && !r.done() {
		if t := r.peek(); t.Kind == css.Ident {
			break
		}
		v, ok := l.lengthPct(r, false)
		if !ok {
			return 0, false
		}
		side[n] = v
		n++
	}
	if n == 0 {
		return 0, false
	}
	switch n {
	case 1:
		side[1], side[2], side[3] = side[0], side[0], side[0]
	case 2:
		side[2], side[3] = side[0], side[1]
	case 3:
		side[3] = side[1]
	}
	for i, v := range side {
		vals[i] = pair(v)
	}
	return 12, a.round(r, vals)
}

// round reads an optional round and border-radius list into vals[4:12].
func (a *applier) round(r *reader, vals *[maxShapeValues][2]float32) bool {
	if r.done() {
		return true
	}
	if !r.keyword("round") {
		return false
	}
	var v, pct [2][4]float32
	var n [2]int
	for k := range 2 {
		for n[k] < 4 && !r.done() {
			if t := r.peek(); t.Kind == css.Delim && t.Ref == '/' {
				break
			}
			x, xp, ok := a.radius(r)
			if !ok {
				return false
			}
			v[k][n[k]], pct[k][n[k]] = x, xp
			n[k]++
		}
		if n[k] == 0 {
			return false
		}
		for _, q := range []*[4]float32{&v[k], &pct[k]} {
			switch n[k] {
			case 1:
				q[1], q[2], q[3] = q[0], q[0], q[0]
			case 2:
				q[2], q[3] = q[0], q[1]
			case 3:
				q[3] = q[1]
			}
		}
		if r.done() {
			if k == 0 {
				v[1], pct[1] = v[0], pct[0]
			}
			break
		}
		if k == 1 || !r.delim('/') {
			return false
		}
	}
	for i := range 4 {
		vals[4+2*i] = [2]float32{v[0][i], pct[0][i]}
		vals[5+2*i] = [2]float32{v[1][i], pct[1][i]}
	}
	return true
}

// rectShape reads rect(top right bottom left), each a length, a
// percentage or auto, as the inset it is.
func (a *applier) rectShape(r *reader, vals *[maxShapeValues][2]float32) (int, bool) {
	l := a.lengths(a.emSize())
	for i := range 4 {
		v := lenPct{}
		if !r.keyword("auto") {
			var ok bool
			if v, ok = l.lengthPct(r, false); !ok {
				return 0, false
			}
		} else if i == 1 || i == 2 {
			v.pct = 100
		}
		if i == 1 || i == 2 {
			v = lenPct{px: -v.px, pct: 100 - v.pct}
		}
		vals[i] = pair(v)
	}
	return 12, a.round(r, vals)
}

// xywh reads xywh(x y width height) as the inset it is.
func (a *applier) xywh(r *reader, vals *[maxShapeValues][2]float32) (int, bool) {
	l := a.lengths(a.emSize())
	var v [4]lenPct
	for i := range v {
		var ok bool
		if v[i], ok = l.lengthPct(r, false); !ok || i >= 2 && (v[i].px < 0 || v[i].pct < 0) {
			return 0, false
		}
	}
	vals[0], vals[3] = pair(v[1]), pair(v[0])
	vals[1] = [2]float32{-v[0].px - v[2].px, 100 - v[0].pct - v[2].pct}
	vals[2] = [2]float32{-v[1].px - v[3].px, 100 - v[1].pct - v[3].pct}
	return 12, a.round(r, vals)
}

// shapeRadius reads a circle's or an ellipse's radius: a length, a
// percentage or a side keyword.
func (a *applier) shapeRadius(r *reader, l *lengths) (v [2]float32, kw uint8, ok bool) {
	switch {
	case r.keyword("closest-side"):
		return v, RadiusClosest, true
	case r.keyword("farthest-side"):
		return v, RadiusFarthest, true
	}
	x, ok := l.lengthPct(r, false)
	if !ok || x.px < 0 || x.pct < 0 {
		return v, 0, false
	}
	return pair(x), 0, true
}

// center reads an optional at <position> into vals[at:at+2], 50% 50% if
// there is none.
func (a *applier) center(r *reader, vals *[maxShapeValues][2]float32, at int) bool {
	vals[at], vals[at+1] = [2]float32{0, 50}, [2]float32{0, 50}
	if r.done() {
		return true
	}
	if !r.keyword("at") {
		return false
	}
	var px, pct [2]float32
	if !a.shapePosition(r, &px, &pct) {
		return false
	}
	vals[at], vals[at+1] = [2]float32{px[0], pct[0]}, [2]float32{px[1], pct[1]}
	return true
}

// shapePosition reads a position, also in its three- and four-value forms
// of keywords with offsets, that ends r.
func (a *applier) shapePosition(r *reader, px, pct *[2]float32) bool {
	return a.edgePosition(r, px, pct, true) && r.done()
}

// edgePosition reads a position, also in its four-value form of keywords
// with offsets and, if three, its three-value one, up to the end of r, a
// comma or "in".
func (a *applier) edgePosition(r *reader, px, pct *[2]float32, three bool) bool {
	end := func() bool {
		t := r.peek()
		return t == nil || t.Kind == css.Comma || t.Kind == css.Ident && equalFold(r.text(t), "in")
	}
	save := r.i
	if a.position(r, px, pct) && end() {
		return true
	}
	r.i = save
	l := a.lengths(a.emSize())
	set := [2]bool{}
	offsets := 0
	for k := 0; k < 2; k++ {
		w, ok := r.ident()
		if !ok {
			return false
		}
		axis, edge := 0, float32(0)
		switch {
		case equalFold(w, "left"):
		case equalFold(w, "right"):
			edge = 100
		case equalFold(w, "top"):
			axis = 1
		case equalFold(w, "bottom"):
			axis, edge = 1, 100
		case equalFold(w, "center"):
			axis, edge = k, 50
			if set[axis] {
				axis = 1 - axis
			}
		default:
			return false
		}
		if set[axis] {
			return false
		}
		set[axis] = true
		px[axis], pct[axis] = 0, edge
		if t := r.peek(); !end() && t.Kind != css.Ident && edge != 50 {
			v, ok := l.lengthPct(r, false)
			if !ok {
				return false
			}
			if edge == 100 {
				v = lenPct{px: -v.px, pct: 100 - v.pct}
			}
			px[axis], pct[axis] = v.px, v.pct
			offsets++
		}
	}
	return (three || offsets == 2) && end()
}

func (a *applier) circle(r *reader, vals *[maxShapeValues][2]float32, cs *ClipShape) (int, bool) {
	l := a.lengths(a.emSize())
	if t := r.peek(); t != nil && !(t.Kind == css.Ident && equalFold(r.text(t), "at")) {
		v, kw, ok := a.shapeRadius(r, &l)
		if !ok {
			return 0, false
		}
		vals[0], cs.Radii = v, kw
	} else {
		cs.Radii = RadiusClosest
	}
	if !r.done() {
		cs.Radii |= ShapeAt
	}
	return 3, a.center(r, vals, 1)
}

func (a *applier) ellipse(r *reader, vals *[maxShapeValues][2]float32, cs *ClipShape) (int, bool) {
	l := a.lengths(a.emSize())
	if t := r.peek(); t != nil && !(t.Kind == css.Ident && equalFold(r.text(t), "at")) {
		for i := range 2 {
			v, kw, ok := a.shapeRadius(r, &l)
			if !ok {
				return 0, false
			}
			vals[i] = v
			cs.Radii |= kw << (2 * i)
		}
	} else {
		cs.Radii = RadiusClosest | RadiusClosest<<2
	}
	if !r.done() {
		cs.Radii |= ShapeAt
	}
	return 4, a.center(r, vals, 2)
}

// fillRule reads an optional fill rule and the comma after it.
func fillRule(r *reader, cs *ClipShape) bool {
	t := r.peek()
	if t == nil || t.Kind != css.Ident {
		return true
	}
	switch {
	case r.keyword("evenodd"):
		cs.EvenOdd = 1
	case r.keyword("nonzero"):
	default:
		return false
	}
	return r.comma()
}

func (a *applier) polygon(r *reader, vals *[maxShapeValues][2]float32, cs *ClipShape) (int, bool) {
	if !fillRule(r, cs) {
		return 0, false
	}
	l := a.lengths(a.emSize())
	n := 0
	for {
		for range 2 {
			v, ok := l.lengthPct(r, false)
			if !ok || n == maxShapeValues {
				return 0, false
			}
			vals[n] = pair(v)
			n++
		}
		if r.done() {
			return n, true
		}
		if !r.comma() {
			return 0, false
		}
	}
}

func pathShape(r *reader, cs *ClipShape) ([]byte, bool) {
	if !fillRule(r, cs) {
		return nil, false
	}
	t := r.peek()
	if t == nil || t.Kind != css.String || !validPath(r.text(t)) {
		return nil, false
	}
	r.i++
	return r.text(t), true
}
