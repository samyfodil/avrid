package layout

import (
	"math"
	"unsafe"

	"unicode/utf8"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/font"
	"github.com/samyfodil/avrid/style"
)

// svgGlyph is a glyph of a <text> placed on its baseline at (x, y) in
// user units, drawn with el's style, turned by the angle of cosine cos
// and sine sin about that point if rot is set.
type svgGlyph struct {
	x, y     float32
	cos, sin float32
	el       dom.Ref
	g        uint16
	rot      bool
	// units is the character's length in UTF-16 code units, adv how far
	// it moved the pen, item the text item it is in, and off how far into
	// the item it starts.
	units uint8
	adv   float32
	item  int32
	off   float32
}

// at is the point (x, y) of the glyph's own space, its origin on its
// baseline, in user units.
func (g *svgGlyph) at(x, y float32) font.Point {
	if !g.rot {
		return font.Point{X: g.x + x, Y: g.y + y}
	}
	return font.Point{X: g.x + mul(g.cos, x) - mul(g.sin, y), Y: g.y + mul(g.sin, x) + mul(g.cos, y)}
}

// svgPosFrame holds the x, y, dx, dy and rotate lists of a text content
// element whose characters start at index start; num[i] is where list i
// starts in svgNums, and n[i] its length.
type svgPosFrame struct {
	start int32
	num   [5]int32
	n     [5]int32
}

// svgTextState is a <text> element being laid out.
type svgTextState struct {
	k          int32 // characters placed
	penX, penY float32
	pending    bool // a collapsed space waits for the next character
	started    bool
	prevChar   rune // the character before the next, as capitalize sees it
	chunk      int  // first glyph of the current text chunk
	chunkX     float32
	anchor     uint32
	itemEl     dom.Ref // element of the text item the pen is in
	itemX      float32 // where that item starts
	item       int32   // items ended
	prev       uint16
	prevFace   int
	vw, vh     float32
	newChunk   bool // the next character starts a text chunk
	onPath     bool // in a textPath, where each character is an item
}

// Limits on one <text>: glyphs placed and nested text content elements.
const (
	svgMaxGlyphs    = 1 << 14
	svgMaxTextDepth = 16
)

// svgText draws <text> element n: its characters and those of the
// <tspan> and <a> elements inside, as glyph outlines filled and stroked
// like a path, under t at opacity alpha.
func (e *engine) svgText(n dom.Ref, t svgXform, alpha, vw, vh float32) {
	e.svgGlyphs.Truncate(0)
	e.svgNums.Truncate(0)
	e.svgFrames.Truncate(0)
	st := svgTextState{vw: vw, vh: vh, prevFace: -1, prevChar: ' '}
	e.svgTextNode(n, &st, 0)
	e.svgEndChunk(&st)

	glyphs := e.svgGlyphs.Slice()
	// Blink bounds text by each glyph's advance and the font's ascent and
	// descent, not by the glyphs' outlines.
	geom := e.svgGeom.on
	if geom {
		for _, g := range glyphs {
			s := e.svgStyle(g.el)
			f := e.fc.Face(e.face(s))
			asc, desc, _ := e.vmetrics(s)
			adv := mul(f.Advance(g.g), textScale(s.Size, f))
			for _, q := range [4]font.Point{g.at(0, -asc), g.at(adv, -asc), g.at(0, desc), g.at(adv, desc)} {
				q = t.apply(q)
				e.svgGeom.point(q.X, q.Y)
			}
		}
		e.svgGeom.on = false
	}
	for i := 0; i < len(glyphs); {
		el := glyphs[i].el
		s := e.svgStyle(el)
		f := e.fc.Face(e.face(s))
		scale := textScale(s.Size, f)
		p := e.svgPaintOf(el, 1)
		p.alpha = alpha
		stroked := p.stroke != 0 && p.width > 0
		upright := t.axes() && t.a == t.d && t.a > 0
		for k := i; k < len(glyphs) && glyphs[k].el == el && upright; k++ {
			upright = !glyphs[k].rot
		}
		if p.fillServer != 0 && !stroked && !e.svgClip.ok && upright && mul(s.Size, t.a) <= maxMaskText {
			if j, ok := e.svgServerText(i, t, p, vw, vh); ok {
				i = j
				continue
			}
		}
		if p.fillServer == 0 && (!e.svgClip.ok || upright && !stroked && mul(s.Size, t.a) <= maxMaskText) && t.scale() > 0 &&
			(upright || mul(s.Size, t.scale()) <= maxMaskText) &&
			(!stroked || p.strokeServer == 0 && (p.dash == nil || t.a == 1) && upright && mul(s.Size, t.a) <= maxMaskText) {
			// Chrome draws plainly painted text as it draws HTML text,
			// under the transform if there is one, and its stroke from
			// the glyphs' outlines stroked.
			j := i
			for j < len(glyphs) && glyphs[j].el == el {
				j++
			}
			fi := e.face(s)
			if c := svgAlpha(p.fill, p.alpha); c != 0 {
				for k := i; k < j; k++ {
					if upright {
						e.svgGlyphMask(fi, glyphs[k], mul(s.Size, t.a), t, c, nil)
						continue
					}
					o := t.apply(font.Point{X: glyphs[k].x, Y: glyphs[k].y})
					m := [4]float32{t.a, t.b, t.c, t.d}
					if gk := glyphs[k]; gk.rot {
						r := t.then(svgXform{a: gk.cos, b: gk.sin, c: -gk.sin, d: gk.cos})
						m = [4]float32{r.a, r.b, r.c, r.d}
					}
					x, y, g := e.xformGlyph(fi, glyphs[k].g, s.Size, 0, m, o.X, o.Y, false, 0)
					if g.W > 0 {
						e.list.add(CmdGlyphLCD, x, y, int32(g.W), int32(g.H), c, g.Mask)
					}
				}
			}
			if c := svgAlpha(p.stroke, p.alpha); stroked && c != 0 {
				for k := i; k < j; k++ {
					e.svgGlyphMask(fi, glyphs[k], mul(s.Size, t.a), t, c, &p)
				}
			}
			i = j
			continue
		}
		e.svgPathStart(0.2 / max(t.scale(), 1e-6))
		j := i
		// A long run is drawn in pieces, each well under the path's
		// point limit.
		for ; j < len(glyphs) && glyphs[j].el == el && e.svgPts.Len() < svgMaxPoints/2; j++ {
			e.svgGlyphPath(f, glyphs[j], scale)
		}
		p.flags &^= style.EvenOdd
		e.svgDraw(t, p, vw, vh)
		i = j
	}
	e.svgGeom.on = geom
}

// svgGlyphMask draws glyph g of face fi at size, under t, in color c,
// placed as glyphRun places glyphs, or its outline stroked as stroke
// strokes, if not nil.
func (e *engine) svgGlyphMask(fi int, g svgGlyph, size float32, t svgXform, c uint32, stroke *svgPaint) {
	x := t.x(g.x) + 0.5/font.SubpixelSteps
	ix := float32(math.Floor(float64(x)))
	iy := int32(math.Floor(float64(t.y(g.y) + 0.5)))
	sub := int((x - ix) * font.SubpixelSteps)
	var m font.Glyph
	if stroke != nil {
		cp, j := svgCapJoin(stroke.flags)
		m = e.fc.Stroked(fi, g.g, min(size, maxGlyph), sub, mul(stroke.width, t.a), stroke.miter, cp, j, stroke.dash, stroke.dashOff)
	} else {
		m = e.glyph(fi, g.g, size, sub, 0, 0)
	}
	if m.W == 0 {
		return
	}
	x0, y0 := int32(ix)+int32(m.Left), iy+int32(m.Top)
	if e.svgClip.ok {
		e.svgClippedGlyph(m, x0, y0, c)
		return
	}
	kind := CmdGlyph
	if m.LCD {
		kind = glyphKind(m, size)
	}
	e.list.add(kind, x0, y0, int32(m.W), int32(m.H), c, m.Mask)
}

// svgClippedGlyph draws glyph mask m at (x0, y0) in color c through the
// clip path's coverage, as Skia clips a glyph to an antialiased path:
// each of an LCD glyph's subpixels too, so that it stays LCD.
func (e *engine) svgClippedGlyph(m font.Glyph, x0, y0 int32, c uint32) {
	w, h := int32(m.W), int32(m.H)
	stride := w
	if m.LCD {
		stride = int32(font.LCDStride(int(w)))
	}
	n := uint32(stride * h)
	src := e.fc.Memory().Slice(m.Mask, n)
	ref := e.frame.Alloc(n, 16)
	dst := e.mem.Slice(ref, n)
	k := e.svgClip
	clip := e.mem.Slice(k.ref, uint32(k.w*k.h))
	scale := func(o int32, v uint32) { dst[o] = byte((uint32(src[o])*v + 127) / 255) }
	for r := range h {
		y := y0 + r - k.y
		for i := range w {
			x := x0 + i - k.x
			v := uint32(0)
			if x >= 0 && y >= 0 && x < k.w && y < k.h {
				v = uint32(clip[y*k.w+x])
			}
			o := r * stride
			switch {
			case !m.LCD:
				scale(o+i, v)
			default:
				scale(o+3*i, v)
				scale(o+3*i+1, v)
				scale(o+3*i+2, v)
				if i >= 1 && i < w-1 {
					scale(o+3*w+i-1, v)
				}
			}
		}
	}
	kind := CmdMask
	if m.LCD {
		kind = CmdGlyphLCDMask
	}
	e.list.add(kind, x0, y0, w, h, c, ref)
}

// svgGlyphPath adds glyph g's outline at font scale to the shape.
func (e *engine) svgGlyphPath(f *font.Font, g svgGlyph, scale float32) {
	o := &e.svgOut
	o.Segs.Truncate(0)
	f.Outline(g.g, o)
	tr := func(p font.Point) font.Point { return g.at(mul(p.X, scale), -mul(p.Y, scale)) }
	var last font.Point
	for i, sg := range o.Segs.Slice() {
		p0, p1 := tr(sg.P0), tr(sg.P1)
		if i == 0 || p0 != last {
			e.svgClose()
			e.svgMove(p0)
		}
		switch {
		case sg.Quad:
			e.svgQuad(p0, tr(sg.C), p1)
		case sg.Cubic:
			e.svgCubic(p0, tr(sg.C), tr(sg.C2), p1)
		default:
			e.svgLine(p1)
		}
		last = p1
	}
	e.svgClose()
}

// svgTextNode lays out the characters inside text content element n.
func (e *engine) svgTextNode(n dom.Ref, st *svgTextState, depth int) {
	d := e.doc
	if depth >= svgMaxTextDepth {
		return
	}
	e.svgPushFrame(n, st)
	for c := d.FirstChild(n); c != 0; c = d.Next(c) {
		switch d.Kind(c) {
		case dom.KindText:
			e.svgTextRun(n, d.Data(c), st)
		case dom.KindElement:
			if d.NS(c) != dom.NSSVG || e.svgStyle(c).Display == style.DisplayNone {
				continue
			}
			if name := d.Name(c); string(name) == "tspan" || string(name) == "a" {
				if st.pending {
					// A space before the element is its parent's
					// character, ahead of the element's positions.
					st.pending = false
					s := e.svgStyle(n)
					fi := e.face(s)
					f := e.fc.Face(fi)
					e.svgPlace(n, ' ', f, fi, textScale(s.Size, f), s, st)
				}
				e.svgTextNode(c, st, depth+1)
			} else if string(name) == "textPath" && depth == 0 {
				st.pending = false
				e.svgTextPath(c, st, depth+1)
			}
		}
	}
	e.svgFrames.Truncate(e.svgFrames.Len() - 1)
}

// svgPushFrame parses n's position lists into a frame.
func (e *engine) svgPushFrame(n dom.Ref, st *svgTextState) {
	fr := svgPosFrame{start: st.k}
	size := e.svgStyle(n).Size
	for i, name := range [5]string{"x", "y", "dx", "dy", "rotate"} {
		fr.num[i] = int32(e.svgNums.Len())
		v, ok := e.doc.Attr(n, name)
		if !ok {
			continue
		}
		base := st.vw
		if i&1 == 1 {
			base = st.vh
		}
		for k := svgSkip(v, 0); k < len(v); k = svgSkip(v, k) {
			f, m, ok := style.Number(v[k:])
			if !ok {
				break
			}
			k += m
			u := k
			for k < len(v) && v[k] != ' ' && v[k] != ',' && v[k] != '\t' && v[k] != '\n' && v[k] != '\r' {
				k++
			}
			switch unit := v[u:k]; string(unit) {
			case "", "px":
			case "%":
				f *= float64(base) / 100
			case "em":
				f *= float64(size)
			default:
				f = 0
			}
			e.svgNums.Push(svgClamp(f))
			fr.n[i]++
		}
	}
	e.svgFrames.Push(fr)
}

// svgPos is the value list i (x, y, dx, dy) gives character k, from the
// innermost element whose list reaches it.
func (e *engine) svgPos(i int, k int32) (float32, bool) {
	frames := e.svgFrames.Slice()
	for j := len(frames) - 1; j >= 0; j-- {
		fr := &frames[j]
		if at := k - fr.start; at >= 0 && at < fr.n[i] {
			return *e.svgNums.At(int(fr.num[i] + at)), true
		}
	}
	return 0, false
}

// svgRotate is the angle in degrees character k is turned by: from the
// rotate list of the innermost element with one that holds it, the
// list's last value past its end; not ok if no list gives it one.
func (e *engine) svgRotate(k int32) (float32, bool) {
	frames := e.svgFrames.Slice()
	for j := len(frames) - 1; j >= 0; j-- {
		fr := &frames[j]
		if at := k - fr.start; at >= 0 && fr.n[4] > 0 {
			return *e.svgNums.At(int(fr.num[4] + min(at, fr.n[4]-1))), true
		}
	}
	return 0, false
}

// svgTextRun lays out text, a child of element el, collapsing white space.
func (e *engine) svgTextRun(el dom.Ref, text []byte, st *svgTextState) {
	s := e.svgStyle(el)
	fi := e.face(s)
	f := e.fc.Face(fi)
	scale := textScale(s.Size, f)
	prev := st.prevChar
	if len(text) > 0 {
		st.prevChar, _ = utf8.DecodeLastRune(text)
	}
	if t := s.TextTransform; t != style.TransformNone && t != style.TransformMathAuto {
		text = CaseText(nil, text, t, prev)
	}
	for i := 0; i < len(text); {
		r, w := utf8.DecodeRune(text[i:])
		i += w
		if r == ' ' || r == '\t' || r == '\n' || r == '\r' {
			st.pending = st.started
			continue
		}
		if st.pending {
			st.pending = false
			e.svgPlace(el, ' ', f, fi, scale, s, st)
		}
		st.started = true
		e.svgPlace(el, r, f, fi, scale, s, st)
	}
}

// svgPlace places character r of element el at the pen.
func (e *engine) svgPlace(el dom.Ref, r rune, f *font.Font, fi int, scale float32, s *style.Style, st *svgTextState) {
	x, hasX := e.svgPos(0, st.k)
	y, hasY := e.svgPos(1, st.k)
	dx, hasDx := e.svgPos(2, st.k)
	dy, hasDy := e.svgPos(3, st.k)
	rot, hasRot := e.svgRotate(st.k)
	// A character placed or turned on its own is a text item of its own,
	// as Blink makes it a fragment.
	item := true
	if hasX || hasY || st.k == 0 || st.newChunk {
		st.newChunk = false
		e.svgEndChunk(st)
		if hasX {
			st.penX = x
		}
		if hasY {
			st.penY = y
		}
		st.chunk, st.chunkX = e.svgGlyphs.Len(), st.penX
		st.anchor = s.X(e.mem).Paint.Flags & style.AnchorMask
		st.prevFace = -1
		st.itemEl = el
	} else if el != st.itemEl || hasDx || hasDy || hasRot {
		svgEndItem(st)
		st.itemEl = el
	} else {
		item = false
	}
	if hasDx {
		st.penX += dx
	}
	if hasDy {
		st.penY += dy
	}
	if item {
		st.itemX = st.penX
	}
	st.k++
	g := f.Index(r)
	if st.prevFace == fi && s.FontBits&style.FontNoKern == 0 {
		k := mul(f.Kern(st.prev, g), scale)
		st.penX += k
		if n := e.svgGlyphs.Len(); e.svgSpaces && n > 0 {
			// Blink's shaper puts kerning in the first glyph's advance.
			e.svgGlyphs.At(n - 1).adv += k
		}
	}
	adv := mul(f.Advance(g), scale) + spacing(r, s)
	if (r != ' ' || e.svgSpaces) && e.svgGlyphs.Len() < svgMaxGlyphs {
		units := uint8(1)
		if r >= 0x10000 {
			units = 2
		}
		gl := svgGlyph{x: st.penX, y: st.penY + e.svgBaseline(el, s), el: el, g: g, units: units, adv: adv, cos: 1,
			item: st.item, off: st.penX - st.itemX}
		if rot != 0 {
			sin, cos := math.Sincos(float64(rot) * math.Pi / 180)
			gl.cos, gl.sin, gl.rot = float32(cos), float32(sin), true
		}
		e.svgGlyphs.Push(gl)
	}
	st.penX = svgClamp(float64(st.penX + adv))
	st.prev, st.prevFace = g, fi
	if st.onPath {
		svgEndItem(st)
	}
}

// svgEndChunk moves the glyphs of the text chunk ending as its
// text-anchor says.
func (e *engine) svgEndChunk(st *svgTextState) {
	svgEndItem(st)
	var dx float32
	switch w := st.penX - st.chunkX; st.anchor {
	case style.AnchorMiddle:
		dx = -w / 2
	case style.AnchorEnd:
		dx = -w
	default:
		return
	}
	glyphs := e.svgGlyphs.Slice()
	for i := st.chunk; i < len(glyphs); i++ {
		glyphs[i].x += dx
	}
}

// svgEndItem ends the text item at the pen: Chrome lays text items out in
// 64ths of a pixel, each as wide as its glyphs rounded up.
func svgEndItem(st *svgTextState) {
	w := float64(st.penX - st.itemX)
	st.penX = svgClamp(float64(st.itemX) + math.Ceil(w*64)/64)
	st.itemX = st.penX
	st.item++
}

// svgServerText draws the glyphs from i of one element, filled with a
// paint server, as Chrome draws text painted with a shader: each glyph's
// LCD mask filled with the gradient or pattern, measured from the box
// Blink bounds SVG text with, each glyph's advance by the font's ascent
// and descent. It returns the next glyph, or false if the element's fill
// is no paint server.
func (e *engine) svgServerText(i int, t svgXform, p svgPaint, vw, vh float32) (int, bool) {
	n := e.svgServer(p.fillServer)
	if n == 0 {
		return i, false
	}
	glyphs := e.svgGlyphs.Slice()
	el := glyphs[i].el
	s := e.svgStyle(el)
	fi := e.face(s)
	f := e.fc.Face(fi)
	asc, desc, _ := e.vmetrics(s)
	scale := textScale(s.Size, f)
	j := i
	box := [4]float32{float32(math.Inf(1)), float32(math.Inf(1)), float32(math.Inf(-1)), float32(math.Inf(-1))}
	for ; j < len(glyphs) && glyphs[j].el == el; j++ {
		g := glyphs[j]
		box = [4]float32{min(box[0], g.x), min(box[1], g.y-asc), max(box[2], g.x+mul(f.Advance(g.g), scale)), max(box[3], g.y+desc)}
	}
	e.shapeBox = [4]float32{box[0], box[1], box[2] - box[0], box[3] - box[1]}
	e.shapeBoxOK = box[2] > box[0] && box[3] > box[1]
	size := mul(s.Size, t.a)
	place := func(g svgGlyph) (int32, int32, font.Glyph) {
		x := t.x(g.x) + 0.5/font.SubpixelSteps
		ix := float32(math.Floor(float64(x)))
		iy := int32(math.Floor(float64(t.y(g.y) + 0.5)))
		m := e.glyph(fi, g.g, size, int((x-ix)*font.SubpixelSteps), 0, 0)
		return int32(ix) + int32(m.Left), iy + int32(m.Top), m
	}
	if e.svgIsPattern(n) {
		// The glyphs' LCD coverage, gathered into one mask.
		x0, y0, x1, y1 := int32(math.MaxInt32), int32(math.MaxInt32), int32(math.MinInt32), int32(math.MinInt32)
		for k := i; k < j; k++ {
			if gx, gy, m := place(glyphs[k]); m.W > 0 && m.LCD {
				x0, y0, x1, y1 = min(x0, gx), min(y0, gy), max(x1, gx+int32(m.W)), max(y1, gy+int32(m.H))
			}
		}
		w, h := x1-x0, y1-y0
		if w <= 0 || h <= 0 || int64(w)*int64(h) > svgMaxArea {
			return j, true
		}
		ref := e.frame.Alloc(uint32(3*w*h), 16)
		cov := e.mem.Slice(ref, uint32(3*w*h))
		for k := i; k < j; k++ {
			gx, gy, m := place(glyphs[k])
			if m.W == 0 || !m.LCD {
				continue
			}
			ms := font.LCDStride(int(m.W))
			src := e.fc.Memory().Slice(m.Mask, uint32((int(m.H)-1)*ms+3*int(m.W)))
			for y := range int32(m.H) {
				row := cov[3*((gy-y0+y)*w+gx-x0):][:3*int(m.W)]
				for x, v := range src[int(y)*ms:][:3*int(m.W)] {
					row[x] = max(row[x], v)
				}
			}
		}
		e.svgPattern(n, t, p.alpha*p.fillOpacity, svgMask{ref, x0, y0, w, h, true, false, false, false, false, false, 0}, vw, vh, true)
		return j, true
	}
	for k := i; k < j; k++ {
		gx, gy, m := place(glyphs[k])
		if m.W == 0 {
			continue
		}
		gr, solid := e.svgGradient(n, t, p.alpha*p.fillOpacity, vw, vh, float32(gx), float32(gy))
		switch {
		case gr != 0:
			mf := e.frame.Alloc(uint32(unsafe.Sizeof(MaskFill{})), 4)
			*(*MaskFill)(e.mem.Ptr(mf)) = MaskFill{Cov: m.Mask, Grad: gr, LCD: m.LCD}
			e.list.add(CmdMaskFill, gx, gy, int32(m.W), int32(m.H), 0, mf)
		case solid != 0:
			kind := CmdGlyph
			if m.LCD {
				kind = glyphKind(m, size)
			}
			e.list.add(kind, gx, gy, int32(m.W), int32(m.H), solid, m.Mask)
		}
	}
	return j, true
}

// svgBaseline is how far below the pen the alphabetic baseline of
// element el's glyphs is, as its alignment-baseline or else its
// dominant-baseline picks the baseline the pen is on (Blink's
// FontMetrics::FloatAscent for that baseline).
func (e *engine) svgBaseline(el dom.Ref, s *style.Style) float32 {
	x := s.X(e.mem).Paint
	b := x.Alignment
	if b == style.BaselineAuto || b == style.BaselineBaseline {
		b = x.Dominant
	}
	if b == style.BaselineAuto || b == style.BaselineAlphabetic {
		return 0
	}
	asc, desc, _ := e.vmetrics(s)
	switch b {
	case style.BaselineCentral:
		return (asc - desc) / 2
	case style.BaselineMiddle:
		return float32(math.Floor(float64(e.xHeight(s)) / 2))
	case style.BaselineHanging:
		return mul(asc, 0.8)
	case style.BaselineMathematical:
		return asc / 2
	case style.BaselineTextBeforeEdge:
		return asc
	case style.BaselineTextAfterEdge, style.BaselineIdeographic:
		return -desc
	}
	return 0
}

// svgTextPath lays out the characters of textPath element n along the
// path it references, as Blink places them: each glyph's middle at its
// distance along the path, the glyph turned to the path's direction
// there, and glyphs whose middle is off the path not drawn.
func (e *engine) svgTextPath(n dom.Ref, st *svgTextState, depth int) {
	e.svgEndChunk(st)
	from := e.svgGlyphs.Len()
	st.penX, st.penY, st.newChunk, st.onPath = 0, 0, true, true
	e.svgTextNode(n, st, depth)
	e.svgEndChunk(st)
	st.newChunk, st.onPath = true, false
	p := e.svgRef(n)
	rs := e.rast()
	path := &rs.center
	path.Reset()
	if p != 0 && p != n && e.doc.NS(p) == dom.NSSVG && string(e.doc.Name(p)) == "path" {
		id := svgXform{a: 1, d: 1}
		e.svgShape(p, e.doc.Name(p), id, st.vw, st.vh)
		if e.svgCurveOK {
			e.svgCurvePath(path, e.svgTransform(p, id, st.vw, st.vh))
		}
	}
	m := &rs.measure
	total := float32(0)
	m.Reset(path, false, 1)
	for m.Next() {
		total += m.Length()
	}
	offset := float32(0)
	if v, ok := e.doc.Attr(n, "startOffset"); ok {
		v = trimSpaces(v)
		if f, k, ok := style.Number(v); ok {
			switch string(v[k:]) {
			case "", "px":
				offset = svgClamp(f)
			case "%":
				offset = svgClamp(f * float64(total) / 100)
			case "em":
				offset = svgClamp(f * float64(e.svgStyle(n).Size))
			}
		}
	}
	glyphs := e.svgGlyphs.Slice()
	keep := from
	m.Reset(path, false, 1)
	has, base := m.Next(), float32(0)
	for i := from; i < len(glyphs); i++ {
		g := glyphs[i]
		s := e.svgStyle(g.el)
		f := e.fc.Face(e.face(s))
		half := mul(f.Advance(g.g), textScale(s.Size, f)) / 2
		mid := g.x + half + offset
		if !(mid >= 0 && mid <= total) {
			continue
		}
		if mid < base {
			m.Reset(path, false, 1)
			has, base = m.Next(), 0
		}
		for has && mid > base+m.Length() {
			base += m.Length()
			has = m.Next()
		}
		if !has {
			continue
		}
		pos, tan, ok := m.PosTan(mid - base)
		if !ok {
			continue
		}
		angle := float32(math.Atan2(float64(tan.Y), float64(tan.X)) * 180 / math.Pi)
		if g.rot {
			angle += float32(math.Atan2(float64(g.sin), float64(g.cos)) * 180 / math.Pi)
		}
		sin, cos := math.Sincos(float64(angle) * math.Pi / 180)
		g.cos, g.sin, g.rot = float32(cos), float32(sin), angle != 0
		if !g.rot {
			g.cos, g.sin = 1, 0
		}
		x, y := pos.X-mul(half, g.cos)-mul(g.y, g.sin), pos.Y-mul(half, g.sin)+mul(g.y, g.cos)
		g.x, g.y = x, y
		glyphs[keep] = g
		keep++
	}
	e.svgGlyphs.Truncate(keep)
	if keep > from {
		g := glyphs[keep-1]
		s := e.svgStyle(g.el)
		f := e.fc.Face(e.face(s))
		end := g.at(mul(f.Advance(g.g), textScale(s.Size, f)), 0)
		st.penX, st.penY = end.X, end.Y
	}
	st.chunkX, st.itemX = st.penX, st.penX
}
