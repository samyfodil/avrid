package pdf

import (
	"fmt"
	"math"

	"github.com/samyfodil/avrid/canvas"
	"github.com/samyfodil/avrid/font"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/scan"
)

// Bounds on a page's drawing, so a hostile one ends.
const (
	maxOps       = 1 << 24 // operators run, forms and glyph procedures included
	maxFormDepth = 16
	maxSaves     = 1 << 10
)

// gstate is the graphics state (§8.4), with the text state (§9.3).
type gstate struct {
	ctm              canvas.Matrix
	fillCS, strokeCS *colorSpace
	fill, stroke     []float64
	// fillRef and strokeRef, when set, are the colors drawn with after
	// a cs or CS: Chrome 143's PDFium sets the space's initial color but
	// keeps drawing with the last color set until the next sc, rg and
	// the like.
	fillRef, strokeRef *colorRef
	// tr is the transfer function's table, nil for the identity.
	tr             *[3][256]byte
	fillA, strokeA float64
	lineWidth      float64
	cap            scan.Cap
	join           scan.Join
	miter          float64
	dash           []float64
	dashPhase      float64
	// Text state.
	font                                        *pdfFont
	size, charSp, wordSp, hScale, leading, rise float64
	render                                      int
	op                                          canvas.Op
	// The patterns of a Pattern color space's fill and stroke colors.
	fillPat, strokePat Object
	// clip bounds the clip in device pixels: x0, y0, x1, y1.
	clip [4]int
	// smask is the soft mask, if any.
	smask *softMask
}

// renderer draws one page.
type renderer struct {
	d     *Document
	focus [4]float64
	print bool
	c     *canvas.Context
	fc    *font.Cache
	mem   *pagemem.Memory
	dev   canvas.Matrix
	gs    gstate
	stack []gstate
	path  canvas.Path
	clip  int // pending clip rule + 1, 0 for none
	ops   int
	depth int
	fonts map[Ref]*pdfFont
	// Text object state.
	tm, tlm  canvas.Matrix
	textClip canvas.Path
	inText   bool
	outliner font.Outliner
	scratch  *pagemem.Arena
	// text collects the characters shown, when asked for; textOnly
	// draws nothing else.
	text     *PageText
	textOnly bool
	// base maps the default space of the content being run, the page's
	// or a form's, which patterns are placed in, to user space.
	base canvas.Matrix
	// uncolored is the color an uncolored tiling pattern's cell is drawn
	// in, whatever it sets.
	uncolored *uint32
	// pageRes are the page's resources, a soft mask group's if it has none.
	pageRes Dict
	masks   maskCache
}

// Render draws page i of the document onto surface s at scale device
// pixels a point, its top left at the surface's: white, then its content,
// as PDFium's CPDF_ProgressiveRenderer draws a page for Chrome's viewer.
// Fonts the file does not embed are drawn in fc's built-in faces, and
// images are decoded in mem.
func (d *Document) Render(i int, s *canvas.Surface, fc *font.Cache, mem *pagemem.Memory, scale float64) (err error) {
	return d.render(i, s, fc, mem, View{Scale: scale}, nil)
}

// A View is how RenderView shows a page: at Scale device pixels a point,
// turned Rotate more quarter turns clockwise, the device pixel X, Y of
// the page so turned at the surface's top left. With W and H, the page so
// turned is stretched to W×H device pixels instead, as PDFium's
// FPDF_RenderPageBitmap fits it to the size it is given. NoAnnotations
// leaves the page's annotations out, as FPDF_RenderPageBitmap does
// without FPDF_ANNOT.
type View struct {
	Scale         float64
	Rotate        int
	X, Y          float64
	W, H          int
	NoAnnotations bool
	// Focus is the rectangle, in default user space, of the form field
	// widget that has the focus, which is drawn without the tint the
	// others have, as CFFL_InteractiveFormFiller::OnDraw leaves it out,
	// and from its own appearance where the form asks for all of them to
	// be made, the form filler drawing the field being edited.
	Focus [4]float64
	// Overlays are drawn over the annotations, as the form filler draws
	// a field's focus ring and a combo box's list over the page.
	Overlays []Overlay
	// Print draws the page as PDFium prints it (FPDF_PRINTING): the
	// annotations flagged to print only, the form fields untinted.
	Print bool
}

// An Overlay is an appearance stream drawn fitted to Rect, in default
// user space.
type Overlay struct {
	Appearance *Stream
	Rect       [4]float64
}

// RenderView is Render, the page shown as v has it: the part of it a
// viewer shows at a zoom too large to draw whole.
func (d *Document) RenderView(i int, s *canvas.Surface, fc *font.Cache, mem *pagemem.Memory, v View) error {
	return d.render(i, s, fc, mem, v, nil)
}

// render is RenderView, collecting the page's text into text if it is
// not nil, and drawing nothing else if s is nil.
func (d *Document) render(i int, s *canvas.Surface, fc *font.Cache, mem *pagemem.Memory, v View, text *PageText) (err error) {
	textOnly := s == nil
	if textOnly {
		s = canvas.NewSurface(mem, 1, 1)
		defer s.Close()
	}
	if i < 0 || i >= len(d.pages) {
		return fmt.Errorf("pdf: no page %d", i)
	}
	d.used = 0
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("pdf: page %d: %v", i, r)
		}
	}()
	c := canvas.NewContext(s, fc)
	c.SetFill(canvas.Paint{Color: 0xffffffff})
	c.FillRect(0, 0, float64(s.W), float64(s.H))
	b := d.box(i)
	rot := (v.Rotate%4 + 4) % 4
	sx, sy := v.Scale, v.Scale
	if v.W > 0 && v.H > 0 {
		w, h := b.x1-b.x0, b.y1-b.y0
		if (d.rotation(i)+rot)%2 == 1 {
			w, h = h, w
		}
		sx, sy = float64(v.W)/w, float64(v.H)/h
	}
	dev := d.pageMatrix(i, sx, sy, rot)
	dev[4] -= v.X
	dev[5] -= v.Y
	r := &renderer{d: d, c: c, fc: fc, mem: mem, dev: dev, fonts: map[Ref]*pdfFont{}, text: text, textOnly: textOnly,
		base: canvas.Identity}
	r.scratch = pagemem.NewArena(mem)
	defer r.scratch.Reset()
	r.outliner = font.NewOutliner(r.scratch)
	r.resetGS()
	// The page is clipped to its crop box.
	c.Save()
	var cp canvas.Path
	cp.Rect(b.x0, b.y0, b.x1-b.x0, b.y1-b.y0)
	c.SetTransform(dev[0], dev[1], dev[2], dev[3], dev[4], dev[5])
	c.Clip(&cp, scan.NonZero)
	res, _ := d.resolve(d.pages[i]["Resources"]).(Dict)
	r.pageRes = res
	r.run(d.contents(d.pages[i]["Contents"]), res)
	for len(r.stack) > 0 {
		r.stack = r.stack[:len(r.stack)-1]
		c.Restore()
	}
	if !textOnly && !v.NoAnnotations {
		r.focus, r.print = v.Focus, v.Print
		r.annotations(i)
		for _, o := range v.Overlays {
			if o.Appearance != nil {
				r.appearance(o.Appearance, rect{o.Rect[0], o.Rect[1], o.Rect[2], o.Rect[3]})
			}
		}
	}
	c.Restore()
	return nil
}

// contents is the page's content, its streams joined (§7.8.2).
func (d *Document) contents(o Object) []byte {
	switch v := d.resolve(o).(type) {
	case *Stream:
		b, _ := d.decode(v)
		return b
	case Array:
		var out []byte
		for _, x := range v {
			if s, ok := d.resolve(x).(*Stream); ok {
				b, _ := d.decode(s)
				out = append(out, b...)
				out = append(out, '\n')
			}
		}
		return out
	}
	return nil
}

type colorRef struct {
	cs    *colorSpace
	comps []float64
}

// fillColor is the color fills are drawn with.
func (r *renderer) fillColor() uint32 {
	if k := r.gs.fillRef; k != nil {
		return r.color(k.cs, k.comps, r.gs.fillA)
	}
	return r.color(r.gs.fillCS, r.gs.fill, r.gs.fillA)
}

// strokeColor is the color strokes are drawn with.
func (r *renderer) strokeColor() uint32 {
	if k := r.gs.strokeRef; k != nil {
		return r.color(k.cs, k.comps, r.gs.strokeA)
	}
	return r.color(r.gs.strokeCS, r.gs.stroke, r.gs.strokeA)
}

// mat is the transform from user space to device pixels.
func (r *renderer) mat() canvas.Matrix { return r.dev.Mul(r.gs.ctm) }

func (r *renderer) setMatrix(m canvas.Matrix) { r.c.SetTransform(m[0], m[1], m[2], m[3], m[4], m[5]) }

func (r *renderer) color(cs *colorSpace, v []float64, a float64) uint32 {
	if r.uncolored != nil {
		return *r.uncolored&0xffffff | uint32(clamp01(a)*255+0.5)<<24
	}
	if cs.kind == 'p' {
		// Patterns are not drawn yet: a mid gray stands for them.
		return rgba(0.5, 0.5, 0.5, a)
	}
	rr, g, b := cs.rgb(v)
	if t := r.gs.tr; t != nil {
		// CPDF_TransferFunc::TranslateColor, on the color's bytes.
		by := func(x float64) int { return int(min(max(x*255+0.5, 0), 255)) }
		rr, g, b = float64(t[0][by(rr)])/255, float64(t[1][by(g)])/255, float64(t[2][by(b)])/255
	}
	return rgba(rr, g, b, a)
}

// run interprets content stream src with resources res (§8, §9).
func (r *renderer) run(src []byte, res Dict) {
	p := parser{lexer: lexer{b: src}}
	var args []Object
	for r.ops < maxOps {
		o, op, ok := p.object(0)
		if !ok {
			return
		}
		if op == nil {
			if len(args) < 64 {
				args = append(args, o)
			}
			continue
		}
		r.ops++
		if string(op) == "BI" {
			r.inlineImage(&p, res)
			args = args[:0]
			continue
		}
		r.op(string(op), args, res)
		args = args[:0]
	}
}

func (r *renderer) op(op string, a []Object, res Dict) {
	f := func(i int) float64 {
		if i < len(a) {
			v, _ := num(a[i])
			return v
		}
		return 0
	}
	n := len(a)
	gs := &r.gs
	switch op {
	case "q":
		if len(r.stack) < maxSaves {
			r.stack = append(r.stack, r.gs)
			r.stack[len(r.stack)-1].dash = append([]float64(nil), r.gs.dash...)
			r.c.Save()
		}
	case "Q":
		if k := len(r.stack); k > 0 {
			r.gs = r.stack[k-1]
			r.stack = r.stack[:k-1]
			r.c.Restore()
		}
	case "cm":
		if n >= 6 {
			gs.ctm = gs.ctm.Mul(canvas.Matrix{f(0), f(1), f(2), f(3), f(4), f(5)})
		}
	case "w":
		gs.lineWidth = f(0)
	case "J":
		gs.cap = scan.Cap(max(0, min(2, int(f(0)))))
	case "j":
		gs.join = scan.Join(max(0, min(2, int(f(0)))))
	case "M":
		gs.miter = f(0)
	case "d":
		if n >= 2 {
			gs.dash = r.d.nums(a[0])
			gs.dashPhase = f(1)
		}
	case "gs":
		if n >= 1 {
			name, _ := a[0].(Name)
			eg, _ := r.d.resolve(r.d.resolveDict(res["ExtGState"])[name]).(Dict)
			r.extGState(eg)
		}
	case "m":
		r.path.MoveTo(f(0), f(1))
	case "l":
		r.path.LineTo(f(0), f(1))
	case "c":
		r.path.CubicTo(f(0), f(1), f(2), f(3), f(4), f(5))
	case "v":
		x, y := r.current()
		r.path.CubicTo(x, y, f(0), f(1), f(2), f(3))
	case "y":
		r.path.CubicTo(f(0), f(1), f(2), f(3), f(2), f(3))
	case "h":
		r.path.Close()
	case "re":
		x, y, w, h := f(0), f(1), f(2), f(3)
		r.path.MoveTo(x, y)
		r.path.LineTo(x+w, y)
		r.path.LineTo(x+w, y+h)
		r.path.LineTo(x, y+h)
		r.path.Close()
	case "S":
		r.paintPath(false, 0, true)
	case "s":
		r.path.Close()
		r.paintPath(false, 0, true)
	case "f", "F":
		r.paintPath(true, scan.NonZero, false)
	case "f*":
		r.paintPath(true, scan.EvenOdd, false)
	case "B":
		r.paintPath(true, scan.NonZero, true)
	case "B*":
		r.paintPath(true, scan.EvenOdd, true)
	case "b":
		r.path.Close()
		r.paintPath(true, scan.NonZero, true)
	case "b*":
		r.path.Close()
		r.paintPath(true, scan.EvenOdd, true)
	case "n":
		r.endPath()
	case "W":
		r.clip = 1 + int(scan.NonZero)
	case "W*":
		r.clip = 1 + int(scan.EvenOdd)
	case "CS", "cs":
		if n < 1 {
			return
		}
		cs := r.d.colorSpace(a[0], res, 0)
		if op == "CS" {
			if gs.strokeRef == nil {
				gs.strokeRef = &colorRef{gs.strokeCS, gs.stroke}
			}
			gs.strokeCS, gs.stroke = cs, cs.initial()
		} else {
			if gs.fillRef == nil {
				gs.fillRef = &colorRef{gs.fillCS, gs.fill}
			}
			gs.fillCS, gs.fill = cs, cs.initial()
		}
	case "SC", "SCN", "sc", "scn":
		var v []float64
		for _, x := range a {
			if y, ok := num(x); ok {
				v = append(v, y)
			}
		}
		var pat Object
		if n > 0 {
			if name, ok := a[n-1].(Name); ok {
				pat = r.d.resolveDict(res["Pattern"])[name]
			}
		}
		if op[0] == 'S' {
			gs.stroke, gs.strokePat, gs.strokeRef = v, pat, nil
		} else {
			gs.fill, gs.fillPat, gs.fillRef = v, pat, nil
		}
	case "G":
		gs.strokeCS, gs.stroke, gs.strokeRef = csGray, []float64{f(0)}, nil
	case "g":
		gs.fillCS, gs.fill, gs.fillRef = csGray, []float64{f(0)}, nil
	case "RG":
		gs.strokeCS, gs.stroke, gs.strokeRef = csRGB, []float64{f(0), f(1), f(2)}, nil
	case "rg":
		gs.fillCS, gs.fill, gs.fillRef = csRGB, []float64{f(0), f(1), f(2)}, nil
	case "K":
		gs.strokeCS, gs.stroke, gs.strokeRef = csCMYK, []float64{f(0), f(1), f(2), f(3)}, nil
	case "k":
		gs.fillCS, gs.fill, gs.fillRef = csCMYK, []float64{f(0), f(1), f(2), f(3)}, nil
	case "sh":
		if n >= 1 {
			name, _ := a[0].(Name)
			o := r.d.resolveDict(res["Shading"])[name]
			if gs.smask != nil && !r.textOnly {
				r.layer(gs.clip, gs.smask, 1, gs.op, false, func() { r.shade(o) })
			} else {
				r.shade(o)
			}
		}
	case "Do":
		if n >= 1 {
			name, _ := a[0].(Name)
			r.xobject(r.d.resolveDict(res["XObject"])[name], res)
		}
	case "BT":
		r.inText, r.tm, r.tlm = true, canvas.Identity, canvas.Identity
		r.textClip.Reset()
	case "ET":
		r.inText = false
		if gs.render >= 4 {
			r.clipPath(&r.textClip, scan.NonZero, canvas.Identity)
		}
	case "Tc":
		gs.charSp = f(0)
	case "Tw":
		gs.wordSp = f(0)
	case "Tz":
		gs.hScale = f(0) / 100
	case "TL":
		gs.leading = f(0)
	case "Ts":
		gs.rise = f(0)
	case "Tr":
		gs.render = int(f(0))
	case "Tf":
		if n >= 2 {
			name, _ := a[0].(Name)
			gs.font = r.font(r.d.resolveDict(res["Font"])[name])
			gs.size = f(1)
		}
	case "Td":
		r.tlm = r.tlm.Mul(canvas.Matrix{1, 0, 0, 1, f(0), f(1)})
		r.tm = r.tlm
	case "TD":
		gs.leading = -f(1)
		r.tlm = r.tlm.Mul(canvas.Matrix{1, 0, 0, 1, f(0), f(1)})
		r.tm = r.tlm
	case "Tm":
		if n >= 6 {
			r.tlm = canvas.Matrix{f(0), f(1), f(2), f(3), f(4), f(5)}
			r.tm = r.tlm
		}
	case "T*":
		r.tlm = r.tlm.Mul(canvas.Matrix{1, 0, 0, 1, 0, -gs.leading})
		r.tm = r.tlm
	case "Tj":
		if n >= 1 {
			s, _ := a[0].(String)
			if gs.smask != nil && !r.textOnly {
				r.layer(r.textBox(a[:1]), gs.smask, 1, gs.op, false, func() { r.show(s, res) })
				return
			}
			r.show(s, res)
		}
	case "'":
		r.op("T*", nil, res)
		r.op("Tj", a, res)
	case "\"":
		if n >= 3 {
			gs.wordSp, gs.charSp = f(0), f(1)
			r.op("T*", nil, res)
			r.op("Tj", a[2:], res)
		}
	case "TJ":
		if n >= 1 {
			arr, _ := a[0].(Array)
			if gs.smask != nil && !r.textOnly {
				r.layer(r.textBox(arr), gs.smask, 1, gs.op, false, func() { r.op("TJ", a, res) })
				return
			}
			for _, x := range arr {
				switch v := x.(type) {
				case String:
					r.show(v, res)
				default:
					if adj, ok := num(v); ok && gs.font != nil && gs.font.vert != nil {
						r.tm = r.tm.Mul(canvas.Matrix{1, 0, 0, 1, 0, -adj / 1000 * gs.size})
						if r.text != nil {
							r.text.kern = -adj / 1000 * gs.size
						}
					} else if ok {
						r.advance(-adj / 1000 * gs.size * gs.hScale)
					}
				}
			}
		}
	case "d0", "d1":
		// A Type 3 glyph's width and bounds: the glyph procedure draws.
	}
}

func (d *Document) resolveDict(o Object) Dict {
	v, _ := d.resolve(o).(Dict)
	return v
}

// current is the path's current point.
func (r *renderer) current() (float64, float64) {
	pts := r.path.P.Points
	if len(pts) == 0 {
		return 0, 0
	}
	p := pts[len(pts)-1]
	return float64(p.X), float64(p.Y)
}

// endPath ends the path, making it the clip if W asked.
func (r *renderer) endPath() {
	if r.clip != 0 {
		r.clipPath(&r.path, scan.FillRule(r.clip-1), r.mat())
		r.clip = 0
	}
	r.path.Reset()
}

// clipPath clips to path p through m. A rectangle upright on the device
// clips to the whole pixels it touches, unantialiased, as PDFium's
// CPDF_RenderStatus::ProcessClipPath clips to its outer integer box.
func (r *renderer) clipPath(p *canvas.Path, rule scan.FillRule, m canvas.Matrix) {
	bx, by, bw, bh := r.deviceRect(p, m)
	r.gs.clip = [4]int{bx, by, bx + bw, by + bh}
	if x0, y0, x1, y1, ok := uprightRect(p, m); ok {
		var q canvas.Path
		q.Rect(math.Floor(x0), math.Floor(y0), math.Ceil(x1)-math.Floor(x0), math.Ceil(y1)-math.Floor(y0))
		r.c.SetTransform(1, 0, 0, 1, 0, 0)
		r.c.Clip(&q, scan.NonZero)
		return
	}
	r.setMatrix(m)
	r.c.Clip(p, rule)
}

// uprightRect is the device box of p through m if p is one rectangle
// that stays upright.
func uprightRect(p *canvas.Path, m canvas.Matrix) (x0, y0, x1, y1 float64, ok bool) {
	v, pts := p.P.Verbs, p.P.Points
	if len(pts) < 4 || len(pts) > 5 || len(v) < 4 || v[0] != scan.Move {
		return
	}
	for _, x := range v[1:] {
		if x != scan.Line && x != scan.Close {
			return
		}
	}
	var q [4][2]float64
	for i := range 4 {
		q[i][0], q[i][1] = m.Apply(float64(pts[i].X), float64(pts[i].Y))
	}
	if len(pts) == 5 && (pts[4] != pts[0]) {
		return
	}
	upright := q[0][0] == q[1][0] && q[1][1] == q[2][1] && q[2][0] == q[3][0] && q[3][1] == q[0][1] ||
		q[0][1] == q[1][1] && q[1][0] == q[2][0] && q[2][1] == q[3][1] && q[3][0] == q[0][0]
	if !upright {
		return
	}
	x0, x1 = min(q[0][0], q[2][0]), max(q[0][0], q[2][0])
	y0, y1 = min(q[0][1], q[2][1]), max(q[0][1], q[2][1])
	// PDFium's device rectangles are floats: a coordinate a rounding error
	// past a whole pixel is that pixel.
	f := func(v float64) float64 { return float64(float32(v)) }
	return f(x0), f(y0), f(x1), f(y1), true
}

// paintPath fills and strokes the path as asked and ends it, in a layer
// if a soft mask is set: one path object.
func (r *renderer) paintPath(fill bool, rule scan.FillRule, stroke bool) {
	draw := func() {
		if fill {
			r.fillPath(rule)
		}
		if stroke {
			r.strokePath()
		}
	}
	if r.gs.smask != nil && !r.textOnly && !r.path.Empty() {
		m := r.mat()
		b := r.strokeBox(m)
		if !stroke {
			x0, y0, w, h := r.deviceRect(&r.path, m)
			b = [4]int{x0, y0, x0 + w, y0 + h}
		}
		r.layer(b, r.gs.smask, 1, r.gs.op, false, draw)
	} else {
		draw()
	}
	r.endPath()
}

func (r *renderer) fillPath(rule scan.FillRule) {
	if r.textOnly {
		return
	}
	if r.path.Empty() {
		return
	}
	if r.gs.fillCS.kind == 'p' && r.gs.fillPat != nil && r.uncolored == nil {
		r.fillPattern(&r.path, rule, r.mat())
		return
	}
	m := r.mat()
	r.c.SetOp(r.gs.op)
	r.c.SetFill(canvas.Paint{Color: r.fillColor()})
	// A rectangle upright on the device fills whole pixels, unantialiased,
	// as PDFium's CFX_RenderDevice::DrawPath fills it: its outer integer
	// box, cut to its size rounded up (at least one) on the side it covers
	// less.
	if x0, y0, x1, y1, ok := uprightRect(&r.path, m); ok {
		bx, bw := snapSpan(x0, x1)
		by, bh := snapSpan(y0, y1)
		var q canvas.Path
		q.Rect(bx, by, bw, bh)
		r.c.SetTransform(1, 0, 0, 1, 0, 0)
		r.c.FillPath(&q, scan.NonZero)
		return
	}
	r.setMatrix(m)
	r.c.FillPath(&r.path, rule)
}

// snapSpan is the start and length in whole pixels a filled rectangle
// from a to b covers (CFX_RenderDevice::DrawPath).
func snapSpan(a, b float64) (float64, float64) {
	lo, hi := math.Floor(a), math.Ceil(b)
	n := max(math.Ceil(float64(float32(b)-float32(a))), 1)
	if lo == hi {
		hi++
	}
	if hi-lo > n {
		if float32(a)-float32(lo) > float32(hi)-float32(b) {
			lo++
		} else {
			hi--
		}
	}
	return lo, hi - lo
}

func (r *renderer) strokePath() {
	if r.textOnly {
		return
	}
	if r.path.Empty() {
		return
	}
	m := r.mat()
	if r.gs.strokeCS.kind == 'p' && r.gs.strokePat != nil && r.uncolored == nil {
		r.strokePattern(m)
		return
	}
	r.setMatrix(m)
	r.strokeStyle(r.c, m)
	r.c.SetOp(r.gs.op)
	r.c.SetStroke(canvas.Paint{Color: r.strokeColor()})
	r.c.StrokePath(&r.path)
}

// strokeStyle sets c's line style to the graphics state's, for a path
// drawn through m. A line thinner than a device pixel, or of width 0, is
// drawn a pixel wide, as PDFium draws a hairline (§8.4.3.2).
func (r *renderer) strokeStyle(c *canvas.Context, m canvas.Matrix) {
	lw := r.gs.lineWidth
	sc := math.Sqrt(math.Abs(m[0]*m[3] - m[1]*m[2]))
	if lw*sc < 1 && sc > 0 {
		lw = 1 / sc
	}
	c.SetLineWidth(lw)
	c.SetCap(r.gs.cap)
	c.SetJoin(r.gs.join)
	c.SetMiterLimit(max(1, r.gs.miter))
	c.SetDash(r.gs.dash)
	c.SetDashOffset(r.gs.dashPhase)
}

// strokeBox is the device box the path's stroke through m may cover.
func (r *renderer) strokeBox(m canvas.Matrix) [4]int {
	x0, y0, w, h := r.deviceRect(&r.path, m)
	sc := math.Sqrt(math.Abs(m[0]*m[3] - m[1]*m[2]))
	// Half the width past the path, a miter further.
	e := 1 + int(math.Ceil(min(max(r.gs.lineWidth*sc, 1)*max(r.gs.miter, 1), 1<<20)))
	return [4]int{x0 - e, y0 - e, x0 + w + e, y0 + h + e}
}

// strokePattern strokes the path through m with the stroke pattern: the
// pattern painted through the stroke's outline, as PDFium's
// CPDF_RenderStatus::ClipPattern clips it to the stroke.
func (r *renderer) strokePattern(m canvas.Matrix) {
	b, cl := r.strokeBox(m), r.gs.clip
	bx0, by0 := max(b[0], cl[0]), max(b[1], cl[1])
	bw, bh := min(b[2], cl[2])-bx0, min(b[3], cl[3])-by0
	if bw <= 0 || bh <= 0 || bw*bh > maxLayerPixels {
		return
	}
	s := canvas.NewSurface(r.mem, bw, bh)
	defer s.Close()
	c := canvas.NewContext(s, r.fc)
	d := canvas.Matrix{1, 0, 0, 1, -float64(bx0), -float64(by0)}.Mul(m)
	c.SetTransform(d[0], d[1], d[2], d[3], d[4], d[5])
	r.strokeStyle(c, m)
	c.SetStroke(canvas.Paint{Color: 0xff000000})
	c.StrokePath(&r.path)
	// The pattern is drawn over the stroke's own bounds, the clip box
	// ClipPattern leaves, which decides how its cells are drawn.
	pix, stride := s.Pix(), s.Stride()
	tx0, ty0, tx1, ty1 := bw, bh, 0, 0
	for y := range bh {
		for x := range bw {
			if pix[y*stride+4*x+3] != 0 {
				tx0, ty0, tx1, ty1 = min(tx0, x), min(ty0, y), max(tx1, x+1), max(ty1, y+1)
			}
		}
	}
	if tx1 <= tx0 {
		return
	}
	cover := func(x0, y0, w, h int) []byte {
		ref := r.scratch.Alloc(uint32(w*h), 8)
		out := r.scratch.Memory().Slice(ref, uint32(w*h))
		for y := range h {
			row := pix[(y0-by0+y)*stride+4*(x0-bx0):]
			for x := range w {
				out[y*w+x] = row[4*x+3]
			}
		}
		return out
	}
	gs := r.gs
	r.layerMask([4]int{bx0 + tx0, by0 + ty0, bx0 + tx1, by0 + ty1}, nil, 1, gs.op, false, cover, func() {
		cl := r.gs.clip
		r.paintPattern(gs.strokePat, gs.strokeCS, gs.stroke, gs.strokeA, cl[0], cl[1], cl[2]-cl[0], cl[3]-cl[1])
	})
}

// extGState applies graphics state parameter dictionary eg (§8.4.5).
func (r *renderer) extGState(eg Dict) {
	gs := &r.gs
	for k, v := range eg {
		v = r.d.resolve(v)
		f, _ := num(v)
		switch k {
		case "LW":
			gs.lineWidth = f
		case "LC":
			gs.cap = scan.Cap(max(0, min(2, int(f))))
		case "LJ":
			gs.join = scan.Join(max(0, min(2, int(f))))
		case "ML":
			gs.miter = f
		case "D":
			if a, ok := v.(Array); ok && len(a) == 2 {
				gs.dash = r.d.nums(a[0])
				gs.dashPhase, _ = num(r.d.resolve(a[1]))
			}
		case "CA":
			gs.strokeA = clamp01(f)
		case "ca":
			gs.fillA = clamp01(f)
		case "Font":
			if a, ok := v.(Array); ok && len(a) == 2 {
				gs.font = r.font(a[0])
				gs.size, _ = num(r.d.resolve(a[1]))
			}
		case "TR", "TR2":
			// TR2 wins over TR (CPDF_AllStates::ProcessExtGS).
			if _, ok := eg["TR2"]; k == "TR2" || !ok {
				gs.tr = r.d.transfer(v)
			}
		case "SMask":
			gs.smask = nil
			if sm, ok := v.(Dict); ok {
				gs.smask = &softMask{dict: sm, ctm: gs.ctm}
			}
		case "BM":
			name, _ := v.(Name)
			if arr, ok := v.(Array); ok && len(arr) > 0 {
				name, _ = r.d.resolve(arr[0]).(Name)
			}
			gs.op = blendOp(name)
		}
	}
}

// blendOp is the canvas operation of blend mode name (§11.3.5).
func blendOp(name Name) canvas.Op {
	switch name {
	case "Multiply":
		return canvas.OpMultiply
	case "Screen":
		return canvas.OpScreen
	case "Overlay":
		return canvas.OpOverlay
	case "Darken":
		return canvas.OpDarken
	case "Lighten":
		return canvas.OpLighten
	case "ColorDodge":
		return canvas.OpColorDodge
	case "ColorBurn":
		return canvas.OpColorBurn
	case "HardLight":
		return canvas.OpHardLight
	case "SoftLight":
		return canvas.OpSoftLight
	case "Difference":
		return canvas.OpDifference
	case "Exclusion":
		return canvas.OpExclusion
	case "Hue":
		return canvas.OpHue
	case "Saturation":
		return canvas.OpSaturation
	case "Color":
		return canvas.OpColor
	case "Luminosity":
		return canvas.OpLuminosity
	}
	return canvas.OpSourceOver
}

// font is the font o names, loaded once a page.
func (r *renderer) font(o Object) *pdfFont {
	ref, isRef := o.(Ref)
	if f, ok := r.fonts[ref]; ok && isRef {
		return f
	}
	fd, ok := r.d.resolve(o).(Dict)
	if !ok {
		return nil
	}
	f := r.d.loadFont(fd, r.fc)
	if isRef {
		r.fonts[ref] = f
	}
	return f
}

// textBox bounds in device pixels the glyphs the strings of a, a TJ
// operand, draw from the current text position: the line they advance
// along, a font size above and below it and before and after.
func (r *renderer) textBox(a []Object) [4]int {
	gs := &r.gs
	f := gs.font
	if f == nil {
		return [4]int{}
	}
	x, lo, hi := 0.0, 0.0, 0.0
	for _, o := range a {
		s, ok := o.(String)
		if !ok {
			if adj, ok := num(o); ok {
				x -= adj / 1000 * gs.size * gs.hScale
				lo, hi = min(lo, x), max(hi, x)
			}
			continue
		}
		for i := 0; i < len(s); {
			var w float64
			code, step := uint32(s[i]), 1
			if f.composite {
				code, step = f.enc.next(s[i:])
				_, w = f.codeGlyph(code, step)
			} else {
				w = f.width[code]
			}
			if f.type3 != nil {
				w = 0
				if p := f.type3.procs[byte(code)]; p != nil {
					w = r.type3Width(p) * f.type3.matrix[0] * 1000
				}
			}
			i += step
			if f.vert != nil {
				w1, _, _ := f.vert.vertical(int(f.enc.cid(code, step)), w)
				w = w1
			}
			x += (w/1000*gs.size + gs.charSp) * gs.hScale
			if step == 1 && code == ' ' {
				x += gs.wordSp * gs.hScale
			}
			lo, hi = min(lo, x), max(hi, x)
		}
	}
	sz := math.Abs(gs.size)
	if f.type3 != nil {
		// A Type 3 glyph may draw anywhere; its bounds are not read.
		sz *= 4
	}
	b := rect{lo - sz, gs.rise - sz, hi + sz, gs.rise + 1.5*sz}
	if f.vert != nil {
		b = rect{-1.5 * sz, lo - 2*sz, 1.5 * sz, hi + sz}
	}
	return deviceBox(b, r.mat().Mul(r.tm))
}

// advance moves the text matrix tx along the line.
func (r *renderer) advance(tx float64) {
	r.tm = r.tm.Mul(canvas.Matrix{1, 0, 0, 1, tx, 0})
}

// show draws string s (§9.4.3).
func (r *renderer) show(s String, res Dict) {
	gs := &r.gs
	f := gs.font
	if f == nil {
		return
	}
	for i := 0; i < len(s); {
		var g uint16
		var w float64
		code, step := uint32(s[i]), 1
		if f.composite {
			code, step = f.enc.next(s[i:])
			g, w = f.codeGlyph(code, step)
		} else {
			g, w = f.glyph[code], f.width[code]
		}
		i += step
		// Glyph space to user space: the text rendering matrix (§9.4.4).
		trm := r.tm.Mul(canvas.Matrix{gs.size * gs.hScale, 0, 0, gs.size, 0, gs.rise})
		var w1, vy float64
		if f.vert != nil {
			// Vertical writing: the glyph's vertical origin is on the line.
			var vx float64
			w1, vx, vy = f.vert.vertical(int(f.enc.cid(code, step)), w)
			trm = r.tm.Mul(canvas.Matrix{gs.size * gs.hScale, 0, 0, gs.size, -vx / 1000 * gs.size * gs.hScale, gs.rise - vy/1000*gs.size})
		}
		if f.type3 != nil {
			if !r.textOnly {
				r.type3Glyph(f, byte(code), trm, res)
			}
			m := f.type3.matrix
			w = 0
			if p := f.type3.procs[byte(code)]; p != nil {
				w = r.type3Width(p) * m[0] * 1000
			}
		} else if gs.render != 3 && gs.render != 7 && !r.textOnly {
			if f.spaced {
				r.glyph(f, g, f.fit(g, w, trm))
			} else {
				r.glyph(f, g, trm)
			}
		}
		if r.text != nil {
			r.addText(f, code, w, trm, w1, vy)
		}
		if f.vert != nil {
			ty := w1/1000*gs.size + gs.charSp
			if step == 1 && code == ' ' {
				ty += gs.wordSp
			}
			r.tm = r.tm.Mul(canvas.Matrix{1, 0, 0, 1, 0, ty})
			continue
		}
		tx := (w/1000*gs.size + gs.charSp) * gs.hScale
		if step == 1 && code == ' ' {
			tx += gs.wordSp * gs.hScale
		}
		r.advance(tx)
	}
}

// glyph draws glyph g of f, its outline scaled from font units through
// text rendering matrix trm.
func (r *renderer) glyph(f *pdfFont, g uint16, trm canvas.Matrix) {
	if f.face == nil && f.t1 == nil || f.upem <= 0 {
		return
	}
	o := &r.outliner
	o.Segs.Truncate(0)
	if f.t1 != nil {
		f.t1.outline(g, o)
	} else {
		f.face.Outline(g, o)
	}
	if o.Segs.Len() == 0 {
		return
	}
	var p canvas.Path
	var last font.Point
	first := true
	for _, sg := range o.Segs.Slice() {
		if first || sg.P0 != last {
			p.MoveTo(float64(sg.P0.X), float64(sg.P0.Y))
			first = false
		}
		switch {
		case sg.Cubic:
			p.CubicTo(float64(sg.C.X), float64(sg.C.Y), float64(sg.C2.X), float64(sg.C2.Y), float64(sg.P1.X), float64(sg.P1.Y))
		case sg.Quad:
			p.QuadTo(float64(sg.C.X), float64(sg.C.Y), float64(sg.P1.X), float64(sg.P1.Y))
		default:
			p.LineTo(float64(sg.P1.X), float64(sg.P1.Y))
		}
		last = sg.P1
	}
	u := 1 / f.upem
	m := r.mat().Mul(trm).Mul(canvas.Matrix{u, 0, 0, u, 0, 0})
	mode := r.gs.render
	if mode >= 4 {
		// The glyph adds to the text clip, in device space.
		p.Transform(m)
		r.textClip.AddPath(&p, canvas.Identity)
		mode -= 4
	}
	r.setMatrix(m)
	r.c.SetOp(r.gs.op)
	if (mode == 0 || mode == 2) && r.gs.fillCS.kind == 'p' && r.gs.fillPat != nil && r.uncolored == nil {
		r.fillPattern(&p, scan.NonZero, m)
	} else if mode == 0 || mode == 2 {
		r.c.SetFill(canvas.Paint{Color: r.fillColor()})
		r.c.FillPath(&p, scan.NonZero)
	}
	if mode == 1 || mode == 2 {
		// The outline is stroked with the line width in user space.
		g := trm.Mul(canvas.Matrix{u, 0, 0, u, 0, 0})
		saved, lw := r.gs.ctm, r.gs.lineWidth
		r.gs.ctm = r.gs.ctm.Mul(g)
		r.gs.lineWidth = lw / math.Max(math.Sqrt(math.Abs(g[0]*g[3]-g[1]*g[2])), 1e-12)
		r.path = p
		r.strokePath()
		r.gs.ctm, r.gs.lineWidth = saved, lw
		r.path.Reset()
	}
}
