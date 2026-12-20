package layout

import (
	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/style"
)

// svgClipFor sets the clip that element c, drawn under transform ct,
// draws its masks through: the shapes of the clipPath its clip-path names,
// inside the clip around it. It reports false if that leaves nothing to
// draw. A clip-path naming no clipPath is ignored.
func (e *engine) svgClipFor(c dom.Ref, ct svgXform, vw, vh float32) bool {
	ref := e.svgStyle(c).X(e.mem).Paint.ClipPath
	if ref == 0 {
		return true
	}
	d := e.doc
	cp := e.svgByID(style.Server(e.mem, ref))
	if cp == 0 || d.NS(cp) != dom.NSSVG || string(d.Name(cp)) != "clipPath" || e.svgClipDepth >= 4 {
		return true
	}
	t := e.svgTransform(cp, ct, vw, vh)
	if v, _ := d.Attr(cp, "clipPathUnits"); string(trimSpaces(v)) == "objectBoundingBox" {
		name := d.Name(c)
		if _, _, ok := e.svgBoxOf(c, name, vw, vh); !ok && string(name) != "path" &&
			string(name) != "polygon" && string(name) != "polyline" {
			return true // the bounding box of a group or text is not computed
		}
		if !e.svgShape(c, name, ct, vw, vh) {
			return false
		}
		b, ok := e.svgBBox()
		if !ok {
			return false
		}
		t = t.then(svgXform{a: b[2], d: b[3], e: b[0], f: b[1]})
	}

	// Rasterize the clip's shapes, then take their union.
	outer := e.svgClip
	e.svgClip.ok = false
	e.svgClipDepth++
	arena := e.svgArena
	e.svgArena = e.scratch
	masks := e.svgClipMasks.Len()
	for k := d.FirstChild(cp); k != 0; k = d.Next(k) {
		e.svgClipShape(k, t, vw, vh, 0)
	}
	e.svgArena = arena
	e.svgClipDepth--
	ms := e.svgClipMasks.Slice()[masks:]
	defer e.svgClipMasks.Truncate(masks)
	if len(ms) == 0 {
		return false
	}
	x0, y0, x1, y1 := ms[0].x, ms[0].y, ms[0].x+ms[0].w, ms[0].y+ms[0].h
	for _, m := range ms[1:] {
		x0, y0 = min(x0, m.x), min(y0, m.y)
		x1, y1 = max(x1, m.x+m.w), max(y1, m.y+m.h)
	}
	if outer.ok {
		x0, y0 = max(x0, outer.x), max(y0, outer.y)
		x1, y1 = min(x1, outer.x+outer.w), min(y1, outer.y+outer.h)
	}
	w, h := x1-x0, y1-y0
	if w <= 0 || h <= 0 {
		return false
	}
	u := svgMask{ref: e.scratch.Alloc(uint32(w*h), 16), x: x0, y: y0, w: w, h: h, ok: true}
	cov := e.mem.Slice(u.ref, uint32(w*h))
	for _, m := range ms {
		src := e.mem.Slice(m.ref, uint32(m.w*m.h))
		for r := max(m.y, y0); r < min(m.y+m.h, y1); r++ {
			for x := max(m.x, x0); x < min(m.x+m.w, x1); x++ {
				i := (r-y0)*w + x - x0
				cov[i] = max(cov[i], src[(r-m.y)*m.w+x-m.x])
			}
		}
	}
	if outer.ok {
		e.svgApplyClip(u, outer)
	}
	e.svgClip = u
	b := &e.svgBounds
	b[0], b[1] = max(b[0], float32(x0)), max(b[1], float32(y0))
	b[2], b[3] = min(b[2], float32(x1)), min(b[3], float32(y1))
	return b[2] > b[0] && b[3] > b[1]
}

// svgClipShape adds the mask of clipPath child k, under t, to
// svgClipMasks.
func (e *engine) svgClipShape(k dom.Ref, t svgXform, vw, vh float32, depth int) {
	d := e.doc
	if d.Kind(k) != dom.KindElement || d.NS(k) != dom.NSSVG || depth > 8 {
		return
	}
	s := e.svgStyle(k)
	if s.Display == style.DisplayNone || s.Flags&style.Hidden != 0 {
		return
	}
	kt := e.svgTransform(k, t, vw, vh)
	name := d.Name(k)
	if string(name) == "use" {
		num := func(name string, base float32) float32 { return e.svgLen(k, name, base) }
		ut := kt.then(svgXform{a: 1, d: 1, e: num("x", vw), f: num("y", vh)})
		for g := d.FirstChild(k); g != 0; g = d.Next(g) {
			e.svgClipShape(g, ut, vw, vh, depth+1)
		}
		return
	}
	if string(name) == "line" || !e.svgShape(k, name, kt, vw, vh) {
		return
	}
	m := e.svgRaster(kt, e.svgPts.Slice(), e.svgSubs.Slice(), s.X(e.mem).Paint.Flags&style.ClipEvenOdd != 0)
	if m.ok {
		e.svgClipMasks.Push(m)
	}
}

// svgApplyClip scales mask m's coverage by that of clip c, where they
// meet, and clears it elsewhere.
func (e *engine) svgApplyClip(m, c svgMask) {
	cov := e.mem.Slice(m.ref, uint32(m.w*m.h))
	clip := e.mem.Slice(c.ref, uint32(c.w*c.h))
	for r := int32(0); r < m.h; r++ {
		row := cov[r*m.w : (r+1)*m.w]
		y := m.y + r - c.y
		if y < 0 || y >= c.h {
			clear(row)
			continue
		}
		crow := clip[y*c.w : (y+1)*c.w]
		for i := range row {
			x := m.x + int32(i) - c.x
			if x < 0 || x >= c.w {
				row[i] = 0
				continue
			}
			row[i] = uint8((uint32(row[i])*uint32(crow[x]) + 127) / 255)
		}
	}
}
