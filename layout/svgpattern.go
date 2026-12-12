package layout

import (
	"math"
	"unsafe"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/pagemem"
)

// Pattern is how the layer of a pattern's tile is drawn: repeated
// through coverage Cov, W×H at (X, Y) on the canvas (all of it if Cov is
// 0), each canvas point
// mapped by Map into the tile's TW×TH pixels, which start at the layer's
// pixel (1, 1).
type Pattern struct {
	Cov        pagemem.Ref
	X, Y, W, H int32
	TW, TH     int32
	Map        [6]float32
	LCD        bool // Cov is LCD coverage, three bytes a pixel
	Nearest    bool // sampled at the nearest pixel, not bilinearly
}

// move moves the pattern dx right and dy down on the canvas.
func (p *Pattern) move(dx, dy int32) {
	if dx == 0 && dy == 0 {
		return
	}
	p.X, p.Y = p.X+dx, p.Y+dy
	fx, fy := float32(dx), float32(dy)
	p.Map[4] -= mul(p.Map[0], fx) + mul(p.Map[2], fy)
	p.Map[5] -= mul(p.Map[1], fx) + mul(p.Map[3], fy)
}

// maxTile bounds the pixels of a pattern's tile; a larger one is drawn
// at a lower resolution.
const maxTile = 1 << 22

func (e *engine) svgIsPattern(n dom.Ref) bool {
	return e.doc.NS(n) == dom.NSSVG && string(e.doc.Name(n)) == "pattern"
}

// svgPatHref is the pattern pattern n's href references, or 0.
func (e *engine) svgPatHref(n dom.Ref) dom.Ref {
	if r := e.svgRef(n); r != n && e.svgIsPattern(r) {
		return r
	}
	return 0
}

// svgPatWith is the pattern in n's href chain that has attribute name,
// or 0.
func (e *engine) svgPatWith(n dom.Ref, name string) dom.Ref {
	for i := 0; n != 0 && i < 8; i++ {
		if _, ok := e.doc.Attr(n, name); ok {
			return n
		}
		n = e.svgPatHref(n)
	}
	return 0
}

// svgPattern paints mask m, of a shape drawn under t, with pattern n at
// opacity alpha: the pattern's tile is drawn once into a layer, which
// paint repeats through the mask, LCD coverage if lcd.
func (e *engine) svgPattern(n dom.Ref, t svgXform, alpha float32, m svgMask, vw, vh float32, lcd bool) {
	d := e.doc
	if e.svgPatterns >= 4 || alpha <= 0 {
		return
	}
	units := func(name string) bool {
		k := e.svgPatWith(n, name)
		if k == 0 {
			return name == "patternUnits"
		}
		v, _ := d.Attr(k, name)
		return string(trimSpaces(v)) == "objectBoundingBox"
	}
	bboxUnits, bboxContent := units("patternUnits"), units("patternContentUnits")
	var b [4]float32
	if bboxUnits || bboxContent {
		var ok bool
		if b, ok = e.shapeBox, e.shapeBoxOK; !ok {
			return
		}
	}
	num := func(name string, base, at float32) float32 {
		var v float32
		if k := e.svgPatWith(n, name); k != 0 {
			v, _ = e.svgUnitOK(k, name, base, bboxUnits)
		}
		if bboxUnits {
			v += at
		}
		return v
	}
	x, y := num("x", b[2], b[0]), num("y", b[3], b[1])
	w, h := num("width", b[2], 0), num("height", b[3], 0)
	if !(w > 0 && h > 0) {
		return
	}
	content := svgXform{a: 1, d: 1}
	if k := e.svgPatWith(n, "viewBox"); k != 0 {
		if _, ok := e.svgViewBox(k); ok {
			content = e.svgViewport(k, 0, 0, w, h)
		}
	} else if bboxContent {
		content = svgXform{a: b[2], d: b[3]}
	}
	p := t
	if k := e.svgPatWith(n, "patternTransform"); k != 0 {
		v, _ := d.Attr(k, "patternTransform")
		if pt, ok := svgParseTransform(v); ok {
			p = t.then(pt)
		}
	}
	inv, ok := p.invert()
	if !ok {
		return
	}
	s := float64(p.scale())
	tw, th := math.Ceil(float64(w)*s), math.Ceil(float64(h)*s)
	if tw*th > maxTile {
		f := math.Sqrt(maxTile / (tw * th))
		tw, th = math.Floor(tw*f), math.Floor(th*f)
	}
	if !(tw >= 1 && th >= 1) {
		return
	}
	kx, ky := float32(tw)/w, float32(th)/h
	tile := svgXform{a: kx, d: ky}
	kids := n
	for i := 0; kids != 0 && i < 8 && !e.svgHasElements(kids); i++ {
		kids = e.svgPatHref(kids)
	}
	if kids == 0 {
		return
	}

	key := e.list.key
	g := e.newGroup(key/nPhases, uint8(key%nPhases), 0, uint8(min(max(math.Round(float64(alpha)*255), 0), 255)), false)
	e.list.setKey(g*nPhases + phaseInline)
	rec := e.list.add(cmdXform, m.x, m.y, m.w, m.h, 0, 0)
	e.groups.At(int(g)).xform = uint32(rec + 1)
	bounds, clip, listClip, geom, box, boxOK := e.svgBounds, e.svgClip, e.list.clip, e.svgGeom, e.shapeBox, e.shapeBoxOK
	e.svgBounds = [4]float32{0, 0, float32(tw), float32(th)}
	e.svgClip, e.list.clip, e.svgGeom = svgMask{}, 0, svgGeom{}
	e.svgPatterns++
	e.svgChildren(kids, tile.then(content), 1, vw, vh, 1)
	// The tile, drawn from its origin as Skia draws it, goes to the corner
	// of the box it covers, so that it moves with the box wherever the
	// box's commands are moved to.
	e.list.translate(rec+1, e.list.Cmds.Len(), m.x, m.y)
	e.svgPatterns--
	e.svgBounds, e.svgClip, e.list.clip, e.svgGeom, e.shapeBox, e.shapeBoxOK = bounds, clip, listClip, geom, box, boxOK
	e.list.setKey(key)

	c := e.list.Cmds.At(rec)
	c.Mask = e.frame.Alloc(uint32(unsafe.Sizeof(Xform{})+unsafe.Sizeof(Pattern{})), 4)
	xf := (*Xform)(e.mem.Ptr(c.Mask))
	xf.M = [6]float32{1, 0, 0, 1, 0, 0}
	xf.Pattern = c.Mask + pagemem.Ref(unsafe.Sizeof(Xform{}))
	mp := tile.then(svgXform{a: 1, d: 1, e: -x, f: -y}).then(inv)
	*(*Pattern)(e.mem.Ptr(xf.Pattern)) = Pattern{
		Cov: m.ref, X: m.x, Y: m.y, W: m.w, H: m.h, TW: int32(tw), TH: int32(th),
		Map: [6]float32{mp.a, mp.b, mp.c, mp.d, mp.e, mp.f}, LCD: lcd,
	}
}

// svgHasElements reports whether n has an element child.
func (e *engine) svgHasElements(n dom.Ref) bool {
	for c := e.doc.FirstChild(n); c != 0; c = e.doc.Next(c) {
		if e.doc.Kind(c) == dom.KindElement {
			return true
		}
	}
	return false
}
