package canvas

import (
	"math"

	"github.com/samyfodil/avrid/font"
	"github.com/samyfodil/avrid/layout"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/scan"
)

// Line caps and joins, and text alignments and baselines, as the
// context's properties name them.
var (
	CapNames      = [...]string{"butt", "round", "square"}
	JoinNames     = [...]string{"miter", "round", "bevel"}
	AlignNames    = [...]string{"start", "end", "left", "right", "center"}
	BaselineNames = [...]string{"alphabetic", "top", "hanging", "middle", "ideographic", "bottom"}
)

const (
	alignStart = iota
	alignEnd
	alignLeft
	alignRight
	alignCenter
)

const (
	baseAlphabetic = iota
	baseTop
	baseHanging
	baseMiddle
	baseIdeographic
	baseBottom
)

// maxDepth bounds the saved states.
const maxDepth = 1 << 12

type state struct {
	m            Matrix
	fill, stroke Paint
	lineWidth    float64
	miter        float64
	cap          scan.Cap
	join         scan.Join
	dash         []float64
	dashOffset   float64
	alpha        float64
	op           Op
	shadowColor  uint32
	shadowBlur   float64
	shadowX      float64
	shadowY      float64
	font         Font
	align        uint8
	baseline     uint8
	rtl          bool
	smooth       bool
	quality      uint8
	letter, word float64
	filter       string
	clip         pagemem.Ref
	clipBox      irect
	clipped      bool
	// clipRect says the clip is just clipBox, with no mask, as Skia keeps
	// a clip to a rectangle on pixel edges.
	clipRect bool
	mark     pagemem.Mark
}

func defaultState() state {
	return state{
		m: Identity, fill: Paint{Color: 0xff000000}, stroke: Paint{Color: 0xff000000},
		lineWidth: 1, miter: 10, alpha: 1, smooth: true, filter: "none",
	}
}

// irect is a rectangle of pixels, [x0, x1)×[y0, y1).
type irect struct{ x0, y0, x1, y1 int }

func (r irect) empty() bool { return r.x0 >= r.x1 || r.y0 >= r.y1 }

func (r irect) and(o irect) irect {
	return irect{max(r.x0, o.x0), max(r.y0, o.y0), min(r.x1, o.x1), min(r.y1, o.y1)}
}

func (r irect) or(o irect) irect {
	if r.empty() {
		return o
	}
	if o.empty() {
		return r
	}
	return irect{min(r.x0, o.x0), min(r.y0, o.y0), max(r.x1, o.x1), max(r.y1, o.y1)}
}

// Context is a canvas's 2D context, drawing into its Surface.
type Context struct {
	s       *Surface
	fc      *font.Cache
	st      state
	stack   []state
	Path    Path
	filler  scan.Filler
	stroker scan.Stroker
	dasher  scan.Dasher
	blur    scan.MaskBlur
	dev     scan.Path
	out     scan.Path
	dashed  scan.Path
	shaper  *layout.TextShaper
	defFont Font
	glyphs  []layout.TextGlyph
	placed  []glyphAt
	colored []glyphAt // placed's color glyphs
}

// NewContext makes the 2D context of surface s, drawing text with the
// faces in fc.
func NewContext(s *Surface, fc *font.Cache) *Context {
	c := &Context{s: s, fc: fc}
	c.Reset()
	return c
}

// Surface is the bitmap the context draws into.
func (c *Context) Surface() *Surface { return c.s }

// Reset puts the context back in its default state with an empty path,
// as resizing its canvas does; the bitmap is the caller's to clear.
func (c *Context) Reset() {
	c.st = defaultState()
	c.st.mark = c.s.base
	c.stack = c.stack[:0]
	c.Path.Reset()
}

// Drawn keeps an Opaque surface opaque after a drawing operation that
// cleared pixels, or whose composite operation can lower their alpha.
func (c *Context) Drawn(cleared bool) {
	switch c.st.op {
	case OpSourceIn, OpSourceOut, OpDestinationIn, OpDestinationOut, OpDestinationAtop, OpCopy, OpXor:
		cleared = true
	}
	if cleared {
		c.s.opaque()
	}
}

// ResetAll is the context's reset(): a transparent bitmap and the
// default state.
func (c *Context) ResetAll() {
	c.s.Resize(c.s.W, c.s.H)
	c.Reset()
}

// Save pushes the drawing state.
func (c *Context) Save() {
	if len(c.stack) >= maxDepth {
		return
	}
	c.st.mark = c.s.a.Mark()
	c.stack = append(c.stack, c.st)
	c.st.dash = append([]float64(nil), c.st.dash...)
}

// Restore pops the drawing state.
func (c *Context) Restore() {
	if len(c.stack) == 0 {
		return
	}
	top := c.stack[len(c.stack)-1]
	c.stack = c.stack[:len(c.stack)-1]
	c.s.a.Release(top.mark)
	c.setMatrix(top.m)
	c.st = top
}

// Transforms.

// Matrix is the current transform.
func (c *Context) Matrix() Matrix { return c.st.m }

// setMatrix makes m the transform, keeping the path where it is on the
// canvas: the path is kept in the transform's coordinates.
func (c *Context) setMatrix(m Matrix) {
	if !finite(m[:]...) {
		return
	}
	if !c.Path.Empty() && m != c.st.m && m.Invertible() {
		c.Path.Transform(m.Inverse().Mul(c.st.m))
	}
	c.st.m = m
}

func (c *Context) SetTransform(a, b, cc, d, e, f float64) {
	c.setMatrix(Matrix{a, b, cc, d, e, f})
}

func (c *Context) Transform(a, b, cc, d, e, f float64) {
	if finite(a, b, cc, d, e, f) {
		c.setMatrix(c.st.m.Mul(Matrix{a, b, cc, d, e, f}))
	}
}

func (c *Context) Translate(x, y float64) { c.Transform(1, 0, 0, 1, x, y) }
func (c *Context) Scale(x, y float64)     { c.Transform(x, 0, 0, y, 0, 0) }
func (c *Context) Rotate(a float64) {
	s, co := math.Sincos(a)
	c.Transform(co, s, -s, co, 0, 0)
}

// State properties.

func (c *Context) Fill() Paint             { return c.st.fill }
func (c *Context) SetFill(p Paint)         { c.st.fill = p }
func (c *Context) Stroke() Paint           { return c.st.stroke }
func (c *Context) SetStroke(p Paint)       { c.st.stroke = p }
func (c *Context) LineWidth() float64      { return c.st.lineWidth }
func (c *Context) MiterLimit() float64     { return c.st.miter }
func (c *Context) Cap() scan.Cap           { return c.st.cap }
func (c *Context) Join() scan.Join         { return c.st.join }
func (c *Context) SetCap(v scan.Cap)       { c.st.cap = v }
func (c *Context) SetJoin(v scan.Join)     { c.st.join = v }
func (c *Context) Alpha() float64          { return c.st.alpha }
func (c *Context) Op() Op                  { return c.st.op }
func (c *Context) SetOp(o Op)              { c.st.op = o }
func (c *Context) ShadowColor() uint32     { return c.st.shadowColor }
func (c *Context) SetShadowColor(v uint32) { c.st.shadowColor = v }
func (c *Context) ShadowBlur() float64     { return c.st.shadowBlur }
func (c *Context) ShadowX() float64        { return c.st.shadowX }
func (c *Context) ShadowY() float64        { return c.st.shadowY }
func (c *Context) Dash() []float64         { return c.st.dash }
func (c *Context) DashOffset() float64     { return c.st.dashOffset }
func (c *Context) Smoothing() bool         { return c.st.smooth }
func (c *Context) SetSmoothing(v bool)     { c.st.smooth = v }
func (c *Context) Quality() uint8          { return c.st.quality }
func (c *Context) SetQuality(v uint8)      { c.st.quality = v }
func (c *Context) Align() uint8            { return c.st.align }
func (c *Context) SetAlign(v uint8)        { c.st.align = v }
func (c *Context) Baseline() uint8         { return c.st.baseline }
func (c *Context) SetBaseline(v uint8)     { c.st.baseline = v }
func (c *Context) RTL() bool               { return c.st.rtl }
func (c *Context) SetRTL(v bool)           { c.st.rtl = v }
func (c *Context) Filter() string          { return c.st.filter }
func (c *Context) SetFilter(v string)      { c.st.filter = v }
func (c *Context) LetterSpacing() float64  { return c.st.letter }
func (c *Context) WordSpacing() float64    { return c.st.word }

func (c *Context) SetLineWidth(v float64) {
	if v > 0 && finite(v) {
		c.st.lineWidth = v
	}
}

func (c *Context) SetMiterLimit(v float64) {
	if v > 0 && finite(v) {
		c.st.miter = v
	}
}

func (c *Context) SetAlpha(v float64) {
	if v >= 0 && v <= 1 {
		c.st.alpha = v
	}
}

func (c *Context) SetShadowBlur(v float64) {
	if v >= 0 && finite(v) {
		c.st.shadowBlur = v
	}
}

func (c *Context) SetShadowX(v float64) {
	if finite(v) {
		c.st.shadowX = v
	}
}

func (c *Context) SetShadowY(v float64) {
	if finite(v) {
		c.st.shadowY = v
	}
}

func (c *Context) SetDashOffset(v float64) {
	if finite(v) {
		c.st.dashOffset = v
	}
}

func (c *Context) SetLetterSpacing(v float64) { c.st.letter = v }
func (c *Context) SetWordSpacing(v float64)   { c.st.word = v }

// SetDash sets the line dash, doubled if odd, unless a value is negative
// or not finite.
func (c *Context) SetDash(d []float64) {
	for _, v := range d {
		if v < 0 || !finite(v) {
			return
		}
	}
	if len(d)%2 == 1 {
		d = append(d, d...)
	}
	c.st.dash = append(c.st.dash[:0:0], d...)
}

// Drawing.

// devicePath puts p, under the transform, in c.dev.
func (c *Context) devicePath(p *Path) {
	c.dev.Reset()
	c.dev.Verbs = append(c.dev.Verbs, p.P.Verbs...)
	c.dev.Points = append(c.dev.Points, p.P.Points...)
	c.dev.Weights = append(c.dev.Weights, p.P.Weights...)
	if c.st.m != Identity {
		c.dev.Transform(c.st.m.sk())
	}
}

// bounds is the pixels p may cover, out a pixel, or empty.
func bounds(p *scan.Path) irect {
	if len(p.Points) == 0 {
		return irect{}
	}
	l, t := float32(math.Inf(1)), float32(math.Inf(1))
	r, b := float32(math.Inf(-1)), float32(math.Inf(-1))
	for _, q := range p.Points {
		if q.X != q.X || q.Y != q.Y {
			return irect{}
		}
		l, t, r, b = min(l, q.X), min(t, q.Y), max(r, q.X), max(b, q.Y)
	}
	clamp := func(v float32) int { return int(min(max(v, -1<<24), 1<<24)) }
	return irect{clamp(l) - 2, clamp(t) - 2, clamp(r) + 3, clamp(b) + 3}
}

func (c *Context) canvasRect() irect { return irect{0, 0, c.s.W, c.s.H} }

// clipRect is where drawing may change pixels.
func (c *Context) clipRect() irect {
	if c.st.clipped {
		return c.st.clipBox
	}
	return c.canvasRect()
}

// fillCover rasterizes device path p into the cover buffer in rect r.
func (c *Context) fillCover(p *scan.Path, rule scan.FillRule, aliased bool, cover []byte, r irect) {
	w := c.s.W
	c.filler.FillIn(p, rule, aliased, cover[r.y0*w+r.x0:], r.x1-r.x0, r.y1-r.y0, w, r.x0, r.y0, [4]int{r.x0, r.y0, r.x1, r.y1})
}

func zero(buf []byte, stride int, r irect) {
	for y := r.y0; y < r.y1; y++ {
		clear(buf[y*stride+r.x0 : y*stride+r.x1])
	}
}

// FillPath fills p with the fill style.
func (c *Context) FillPath(p *Path, rule scan.FillRule) {
	if c.s.img == 0 || p.Empty() || !c.st.m.Invertible() {
		return
	}
	c.devicePath(p)
	c.drawDevice(&c.dev, rule, c.st.fill, false)
}

// drawDevice draws device path d filled with paint.
func (c *Context) drawDevice(d *scan.Path, rule scan.FillRule, paint Paint, clearing bool) {
	if !clearing && paint.Grad == nil && paint.Pat == nil && c.st.op == OpSourceOver && (!c.st.clipped || c.st.clipRect) {
		src := newSource(paint, c.st.m, c.st.alpha, c.st.smooth)
		if src.none {
			return
		}
		if c.shadowing() {
			r := bounds(d).and(c.canvasRect())
			cover := c.s.mask(c.s.cover)
			zero(cover, c.s.W, r)
			if !r.empty() {
				c.fillCover(d, rule, false, cover, r)
				c.shadow(r, cover, &src)
				c.s.Drew()
			}
		}
		box := c.clipRect().and(c.canvasRect())
		if box.empty() {
			return
		}
		k := src.color8
		c.filler.FillColor(d, rule, c.s.Pix(), c.s.W, c.s.H, c.s.Stride()/4, [4]int{box.x0, box.y0, box.x1, box.y1}, [4]uint8{uint8(k[0]), uint8(k[1]), uint8(k[2]), uint8(k[3])})
		c.s.Drew()
		return
	}
	c.drawCover(bounds(d), func(cover []byte, r irect) {
		if c.st.clipRect && !c.shadowing() {
			r = r.and(c.st.clipBox)
		}
		if !r.empty() {
			c.fillCover(d, rule, clearing, cover, r)
		}
	}, paint, clearing)
}

// drawCover draws paint through the coverage cover fills in, within r.
func (c *Context) drawCover(r irect, fill func(cover []byte, r irect), paint Paint, clearing bool) {
	r = r.and(c.canvasRect())
	cover := c.s.mask(c.s.cover)
	box := r.and(c.clipRect())
	if c.st.op.unbounded() && !clearing {
		box = c.clipRect()
	}
	if box.empty() {
		return
	}
	zero(cover, c.s.W, r.or(box).and(c.canvasRect()))
	if !r.empty() {
		fill(cover, r)
	}
	c.paintCover(r, box, cover, paint, clearing)
}

// paintCover composites paint through coverage cover (canvas-sized) in
// box, its shadow first, r being where cover may be set.
func (c *Context) paintCover(r, box irect, cover []byte, paint Paint, clearing bool) {
	if clearing {
		c.composite(box, cover, 0, 0, c.s.W, &source{solid: [4]float32{0, 0, 0, 1}, color8: [4]uint32{0, 0, 0, 255}, alpha: 1}, OpDestinationOut)
		c.s.Drew()
		return
	}
	src := newSource(paint, c.st.m, c.st.alpha, c.st.smooth)
	c.shadow(r, cover, &src)
	if src.none && !c.st.op.unbounded() {
		return
	}
	c.composite(box, cover, 0, 0, c.s.W, &src, c.st.op)
	c.s.Drew()
}

// shadowing reports whether drawing casts a shadow.
func (c *Context) shadowing() bool {
	return c.st.shadowColor>>24 != 0 && (c.st.shadowBlur > 0 || c.st.shadowX != 0 || c.st.shadowY != 0)
}

// shadow draws the shadow of coverage cover, set within r.
func (c *Context) shadow(r irect, cover []byte, src *source) {
	if !c.shadowing() || r.empty() {
		return
	}
	sigma := c.st.shadowBlur / 2
	b := scan.BlurBorder(sigma)
	w, h := r.x1-r.x0, r.y1-r.y0
	mk, buf := c.s.temp(w * h)
	defer c.s.release(mk)
	for y := 0; y < h; y++ {
		copy(buf[y*w:(y+1)*w], cover[(r.y0+y)*c.s.W+r.x0:])
	}
	dx, dy := int(math.Round(c.st.shadowX)), int(math.Round(c.st.shadowY))
	sr := irect{r.x0 + dx, r.y0 + dy, r.x1 + dx, r.y1 + dy}
	mask, stride := buf, w
	if b > 0 {
		_, out := c.s.temp((w + 2*b) * (h + 2*b))
		c.blur.Blur(sigma, buf, w, h, out)
		mask, stride = out, w+2*b
		sr = irect{sr.x0 - b, sr.y0 - b, sr.x1 + b, sr.y1 + b}
	}
	col := unpack(c.st.shadowColor)
	a := col[3] * float32(c.st.alpha)
	ss := source{solid: [4]float32{col[0] * a, col[1] * a, col[2] * a, a}, alpha: 1}
	ua := uint32(float32(a*255) + 0.5)
	ss.color8 = [4]uint32{mulDiv255(c.st.shadowColor&0xff, ua), mulDiv255(c.st.shadowColor>>8&0xff, ua), mulDiv255(c.st.shadowColor>>16&0xff, ua), ua}
	box := sr.and(c.clipRect())
	if box.empty() {
		return
	}
	c.composite(box, mask, sr.x0, sr.y0, stride, &ss, c.st.op)
}

// composite blends src into the canvas over box through coverage cov,
// whose first byte is pixel (cx, cy) and rows stride apart, and the clip.
func (c *Context) composite(box irect, cov []byte, cx, cy, stride int, src *source, op Op) {
	pix, ps, w := c.s.Pix(), c.s.Stride(), c.s.W
	var clip []byte
	if c.st.clipped && !c.st.clipRect {
		clip = c.s.mask(c.st.clip)
	}
	unbounded := op.unbounded()
	fast := op == OpSourceOver && src.solidColor()
	var div func(uint32) uint32
	if src.solidColor() || unbounded {
		div = op.div8()
	}
	// Skia blends image pixels source over as it does a solid color.
	legacy := src.pat != nil && op == OpSourceOver
	for y := box.y0; y < box.y1; y++ {
		row := pix[y*ps:]
		for x := box.x0; x < box.x1; x++ {
			m := uint32(cov[(y-cy)*stride+x-cx])
			cl := uint32(255)
			if clip != nil {
				cl = uint32(clip[y*w+x])
			}
			if !unbounded {
				m = mulDiv255(m, cl)
				if m == 0 {
					continue
				}
			} else if cl == 0 {
				continue
			}
			d := row[4*x : 4*x+4 : 4*x+4]
			if fast || legacy {
				sc := src.color8
				if legacy {
					f := src.at(x, y)
					for k := range sc {
						sc[k] = uint32(math.RoundToEven(float64(min(max(f[k], 0), 1) * 255)))
					}
				}
				if m < 255 {
					for k := range sc {
						sc[k] = sc[k] * (m + 1) >> 8
					}
				}
				inv := 256 - sc[3]
				for k := 0; k < 4; k++ {
					d[k] = uint8(min(sc[k]+uint32(d[k])*inv>>8, 255))
				}
				continue
			}
			if div != nil {
				s := src.color8
				switch {
				case src.none:
					s = [4]uint32{}
				case !src.solidColor():
					// Drawn into a layer of 8-bit pixels first.
					f, cov := src.at(x, y), float32(m)/255
					for k := range s {
						s[k] = uint32(math.RoundToEven(float64(min(max(f[k]*cov, 0), 1) * 255)))
					}
				case unbounded:
					for k := range s {
						s[k] = s[k] * (m + 1) >> 8
					}
				}
				if unbounded {
					m = cl
				}
				dc := [4]uint32{uint32(d[0]), uint32(d[1]), uint32(d[2]), uint32(d[3])}
				o := blend8(op, s, dc, div)
				for k := range o {
					if m < 255 {
						o[k] = div(dc[k]*(255-m) + o[k]*m)
					}
					d[k] = uint8(min(o[k], 255))
				}
				continue
			}
			s := src.at(x, y)
			if src.none {
				s = [4]float32{}
			}
			if unbounded {
				f := float32(m) / 255
				s = [4]float32{s[0] * f, s[1] * f, s[2] * f, s[3] * f}
				m = cl
			}
			dc := [4]float32{float32(d[0]) / 255, float32(d[1]) / 255, float32(d[2]) / 255, float32(d[3]) / 255}
			o := blend(op, s, dc)
			f := float32(m) / 255
			for k := 0; k < 4; k++ {
				v := dc[k] + float32((o[k]-dc[k])*f)
				d[k] = uint8(math.RoundToEven(float64(min(max(v, 0), 1) * 255)))
			}
			if d[3] < d[0] || d[3] < d[1] || d[3] < d[2] {
				d[0], d[1], d[2] = min(d[0], d[3]), min(d[1], d[3]), min(d[2], d[3])
			}
		}
	}
}

// StrokePath strokes p with the stroke style.
func (c *Context) StrokePath(p *Path) {
	if c.s.img == 0 || p.Empty() || !c.st.m.Invertible() {
		return
	}
	c.strokeOutline(p)
}

// strokeOutline strokes p: as a hairline if it is thin enough on the
// canvas, else by filling its outline.
func (c *Context) strokeOutline(p *Path) {
	m := c.st.m
	lw := float32(c.st.lineWidth)
	src := &p.P
	if len(c.st.dash) > 0 {
		iv := make([]float32, len(c.st.dash))
		allZero := true
		for i, v := range c.st.dash {
			iv[i] = float32(v)
			allZero = allZero && v == 0
		}
		if !allZero {
			dashed, fill := c.dasher.Dash(&c.dashed, src, iv, float32(c.st.dashOffset), lw, float32(c.st.miter), c.st.cap, c.st.join, nil, resScale(m))
			if dashed {
				if fill {
					c.dev.Reset()
					c.dev.Verbs = append(c.dev.Verbs, c.dashed.Verbs...)
					c.dev.Points = append(c.dev.Points, c.dashed.Points...)
					c.dev.Weights = append(c.dev.Weights, c.dashed.Weights...)
					c.dev.Transform(m.sk())
					c.drawDevice(&c.dev, scan.NonZero, c.st.stroke, false)
					return
				}
				src = &c.dashed
			}
		}
	}
	if hair, scale := layout.Hairline(lw, [4]float32{float32(m[0]), float32(m[1]), float32(m[2]), float32(m[3])}); hair {
		c.hairline(src, scale)
		return
	}
	c.stroker.Stroke(&c.out, src, lw, float32(c.st.miter), c.st.cap, c.st.join, resScale(m))
	c.out.Transform(m.sk())
	c.drawDevice(&c.out, scan.NonZero, c.st.stroke, false)
}

// resScale is how much m magnifies, as Skia's stroker takes it.
func resScale(m Matrix) float32 {
	sx := math.Hypot(m[0], m[1])
	sy := math.Hypot(m[2], m[3])
	return float32(max(math.Sqrt(sx*sy), 1e-6))
}

// hairline draws user path p as a hairline, its alpha scaled by scale out
// of 256.
func (c *Context) hairline(p *scan.Path, scale uint32) {
	c.dev.Reset()
	c.dev.Verbs = append(c.dev.Verbs, p.Verbs...)
	c.dev.Points = append(c.dev.Points, p.Points...)
	c.dev.Weights = append(c.dev.Weights, p.Weights...)
	c.dev.Transform(c.st.m.sk())
	r := bounds(&c.dev).and(c.canvasRect())
	box := r.and(c.clipRect())
	if c.st.op.unbounded() {
		box = c.clipRect()
	}
	if box.empty() {
		return
	}
	cover, over := c.s.mask(c.s.cover), c.s.mask(c.s.over)
	z := r.or(box).and(c.canvasRect())
	zero(cover, c.s.W, z)
	zero(over, c.s.W, z)
	alpha := uint8(min(255*scale/256, 255))
	cr := c.canvasRect()
	twice := false
	if !r.empty() {
		twice = c.filler.Hair(&c.dev, c.st.cap, alpha, cover, over, c.s.W, c.s.H, c.s.W, int32(cr.x0), int32(cr.y0), int32(cr.x1), int32(cr.y1))
	}
	c.paintCover(r, box, cover, c.st.stroke, false)
	if twice {
		c.paintCover(r, box, over, c.st.stroke, false)
	}
}

// Rectangles.

func (c *Context) rectPath(x, y, w, h float64) *Path {
	var p Path
	p.Rect(x, y, w, h)
	return &p
}

func (c *Context) FillRect(x, y, w, h float64) {
	if !finite(x, y, w, h) || w == 0 || h == 0 {
		return
	}
	if l, t, r, b, ok := c.deviceRect(x, y, w, h); ok {
		if c.s.img != 0 {
			c.drawCover(rectBounds(l, t, r, b), func(cover []byte, _ irect) {
				layout.AntiFillRect(cover, int32(c.s.W), 0, 0, l, t, r, b)
			}, c.st.fill, false)
		}
		return
	}
	c.FillPath(c.rectPath(x, y, w, h), scan.NonZero)
}

// deviceRect is the rectangle (x, y, w, h) on the canvas, as Skia maps
// it, if the transform keeps it one.
func (c *Context) deviceRect(x, y, w, h float64) (l, t, r, b float32, ok bool) {
	m := c.st.m.sk()
	if !(m[1] == 0 && m[2] == 0 || m[0] == 0 && m[3] == 0) || float32(m[0]*m[3])-float32(m[1]*m[2]) == 0 {
		return 0, 0, 0, 0, false
	}
	x0, y0, x1, y1 := float32(x), float32(y), float32(x+w), float32(y+h)
	ax, ay := float32(m[0]*x0)+float32(m[2]*y0)+m[4], float32(m[1]*x0)+float32(m[3]*y0)+m[5]
	bx, by := float32(m[0]*x1)+float32(m[2]*y1)+m[4], float32(m[1]*x1)+float32(m[3]*y1)+m[5]
	l, t, r, b = min(ax, bx), min(ay, by), max(ax, bx), max(ay, by)
	lim := float32(1 << 24)
	if !(l > -lim && t > -lim && r < lim && b < lim) {
		return 0, 0, 0, 0, false
	}
	return l, t, r, b, true
}

// rectBounds is the pixels the rectangle [l, r)×[t, b) touches.
func rectBounds(l, t, r, b float32) irect {
	return irect{int(math.Floor(float64(l))), int(math.Floor(float64(t))), int(math.Ceil(float64(r))), int(math.Ceil(float64(b)))}
}

func (c *Context) StrokeRect(x, y, w, h float64) {
	if !finite(x, y, w, h) {
		return
	}
	if w == 0 && h == 0 {
		return
	}
	if w != 0 && h != 0 && c.st.join == scan.MiterJoin && c.st.miter >= math.Sqrt2 && c.st.lineWidth > 0 && len(c.st.dash) == 0 {
		if l, t, r, b, ok := c.deviceRect(x, y, w, h); ok {
			if c.s.img != 0 {
				m := c.st.m.sk()
				lw := float32(c.st.lineWidth)
				sw, sh := abs32(float32(m[0]*lw)+float32(m[2]*lw)), abs32(float32(m[1]*lw)+float32(m[3]*lw))
				c.drawCover(rectBounds(l-sw/2, t-sh/2, r+sw/2, b+sh/2), func(cover []byte, _ irect) {
					layout.AntiFrameRect(cover, int32(c.s.W), 0, 0, l, t, r, b, sw, sh)
				}, c.st.stroke, false)
			}
			return
		}
	}
	var p Path
	if w == 0 || h == 0 {
		p.MoveTo(x, y)
		p.LineTo(x+w, y+h)
	} else {
		p.Rect(x, y, w, h)
	}
	c.StrokePath(&p)
}

func abs32(v float32) float32 { return float32(math.Abs(float64(v))) }

func (c *Context) ClearRect(x, y, w, h float64) {
	if c.s.img == 0 || !finite(x, y, w, h) || w == 0 || h == 0 || !c.st.m.Invertible() {
		return
	}
	if l, t, r, b, ok := c.deviceRect(x, y, w, h); ok {
		round := func(v float32) int { return int(math.Floor(float64(v) + 0.5)) }
		ir := irect{round(l), round(t), round(r), round(b)}
		if !c.st.clipped || c.st.clipRect {
			// Cleared through no mask, its pixels are transparent black.
			box := ir.and(c.canvasRect()).and(c.clipRect())
			if box.empty() {
				return
			}
			pix, ps := c.s.Pix(), c.s.Stride()
			for y := box.y0; y < box.y1; y++ {
				clear(pix[y*ps+4*box.x0 : y*ps+4*box.x1])
			}
			c.s.Drew()
			return
		}
		c.drawCover(ir, func(cover []byte, r irect) {
			for y := r.y0; y < r.y1; y++ {
				row := cover[y*c.s.W+r.x0 : y*c.s.W+r.x1]
				for i := range row {
					row[i] = 255
				}
			}
		}, Paint{}, true)
		return
	}
	c.devicePath(c.rectPath(x, y, w, h))
	c.drawDevice(&c.dev, scan.NonZero, Paint{}, true)
}

// Clip intersects the clip with p.
func (c *Context) Clip(p *Path, rule scan.FillRule) {
	if c.s.img == 0 {
		return
	}
	ok := !p.Empty() && c.st.m.Invertible()
	if ok {
		c.devicePath(p)
		if ir, isRect := pixelRect(&c.dev); isRect && (!c.st.clipped || c.st.clipRect) {
			box := ir.and(c.canvasRect())
			if c.st.clipped {
				box = box.and(c.st.clipBox)
			}
			if box.empty() {
				box = irect{}
			}
			c.st.clipBox, c.st.clipped, c.st.clipRect = box, true, true
			return
		}
	}
	// A clip mask is read only within its box: what lies outside is left
	// unset.
	w, h := c.s.W, c.s.H
	r := c.s.a.AllocUninit(uint32(w*h), 16)
	mask := c.s.a.Memory().Slice(r, uint32(w*h))
	box := irect{}
	if ok {
		box = bounds(&c.dev).and(c.canvasRect())
		if c.st.clipped {
			box = box.and(c.st.clipBox)
		}
		if !box.empty() {
			zero(mask, w, box)
			c.fillCover(&c.dev, rule, false, mask, box)
		}
	}
	if c.st.clipped {
		box = box.and(c.st.clipBox)
	}
	if box.empty() {
		box = irect{}
	}
	if c.st.clipped && !c.st.clipRect {
		old := c.s.mask(c.st.clip)
		for y := box.y0; y < box.y1; y++ {
			m, o := mask[y*w+box.x0:y*w+box.x1], old[y*w+box.x0:y*w+box.x1]
			for i := range m {
				m[i] = uint8(mulDiv255(uint32(m[i]), uint32(o[i])))
			}
		}
	}
	c.st.clip, c.st.clipBox, c.st.clipped, c.st.clipRect = r, box, true, false
}

// pixelRect is the rectangle device path d is, if it is one whose edges
// are within an eighth of a pixel edge, which Skia clips to without
// antialiasing.
func pixelRect(d *scan.Path) (irect, bool) {
	v, q := d.Verbs, d.Points
	if len(v) == 6 && v[4] == scan.Line && len(q) == 5 && q[4] == q[0] {
		v, q = append(v[:4:4], v[5]), q[:4]
	}
	if len(v) != 5 || v[0] != scan.Move || v[1] != scan.Line || v[2] != scan.Line || v[3] != scan.Line || v[4] != scan.Close || len(q) != 4 {
		return irect{}, false
	}
	if !(q[0].Y == q[1].Y && q[1].X == q[2].X && q[2].Y == q[3].Y && q[3].X == q[0].X) &&
		!(q[0].X == q[1].X && q[1].Y == q[2].Y && q[2].X == q[3].X && q[3].Y == q[0].Y) {
		return irect{}, false
	}
	l, t := min(q[0].X, q[2].X), min(q[0].Y, q[2].Y)
	r, b := max(q[0].X, q[2].X), max(q[0].Y, q[2].Y)
	var e [4]int
	for i, x := range [4]float32{l, t, r, b} {
		x += 1.0 / 8
		f := float32(math.Floor(float64(x)))
		if !(x-f < 1.0/4) || math.Abs(float64(f)) > 1<<24 {
			return irect{}, false
		}
		e[i] = int(f)
	}
	return irect{e[0], e[1], e[2], e[3]}, true
}

// Hit testing.

// contains reports whether device path d covers device point (x, y).
func (c *Context) contains(d *scan.Path, rule scan.FillRule, x, y float64) bool {
	if !finite(x, y) {
		return false
	}
	return scan.Contains(d, rule, float32(x), float32(y))
}

// InPath reports whether p, under the transform, covers canvas point
// (x, y).
func (c *Context) InPath(p *Path, rule scan.FillRule, x, y float64) bool {
	if p.Empty() || !c.st.m.Invertible() {
		return false
	}
	c.devicePath(p)
	return c.contains(&c.dev, rule, x, y)
}

// InStroke reports whether p's stroke covers canvas point (x, y).
func (c *Context) InStroke(p *Path, x, y float64) bool {
	if p.Empty() || !c.st.m.Invertible() {
		return false
	}
	c.stroker.Stroke(&c.out, &p.P, float32(c.st.lineWidth), float32(c.st.miter), c.st.cap, c.st.join, 1)
	c.out.Transform(c.st.m.sk())
	return c.contains(&c.out, scan.NonZero, x, y)
}

// Pixels.

// GetImageData puts the unpremultiplied pixels of the rectangle (x, y,
// w, h) in dst, 4*w*h bytes, transparent outside the canvas.
func (c *Context) GetImageData(dst []byte, x, y, w, h int) {
	pix, ps := c.s.Pix(), c.s.Stride()
	for j := 0; j < h; j++ {
		sy := y + j
		for i := 0; i < w; i++ {
			sx := x + i
			o := dst[4*(j*w+i) : 4*(j*w+i)+4 : 4*(j*w+i)+4]
			if sx < 0 || sy < 0 || sx >= c.s.W || sy >= c.s.H {
				o[0], o[1], o[2], o[3] = 0, 0, 0, 0
				continue
			}
			p := pix[sy*ps+4*sx:]
			a := uint32(p[3])
			if a == 0 {
				o[0], o[1], o[2], o[3] = 0, 0, 0, 0
				continue
			}
			inv := 1 / (float32(a) * (1.0 / 255))
			for k := 0; k < 3; k++ {
				v := min(float32(p[k])*(1.0/255)*inv, 1) * 255
				o[k] = uint8(math.RoundToEven(float64(v)))
			}
			o[3] = uint8(a)
		}
	}
}

// PutImageData writes the unpremultiplied w×h pixels src at (dx, dy),
// within the dirty rectangle (rx, ry, rw, rh) of them.
func (c *Context) PutImageData(src []byte, w, h, dx, dy, rx, ry, rw, rh int) {
	if rw < 0 {
		rx, rw = rx+rw, -rw
	}
	if rh < 0 {
		ry, rh = ry+rh, -rh
	}
	r := irect{max(rx, 0), max(ry, 0), min(rx+rw, w), min(ry+rh, h)}
	pix, ps := c.s.Pix(), c.s.Stride()
	for j := r.y0; j < r.y1; j++ {
		ty := dy + j
		if ty < 0 || ty >= c.s.H {
			continue
		}
		for i := r.x0; i < r.x1; i++ {
			tx := dx + i
			if tx < 0 || tx >= c.s.W {
				continue
			}
			s := src[4*(j*w+i):]
			a := uint32(s[3])
			d := pix[ty*ps+4*tx:]
			for k := 0; k < 3; k++ {
				d[k] = uint8(mulDiv255(uint32(s[k]), a))
			}
			d[3] = uint8(a)
		}
	}
	c.s.Drew()
}

// Images.

// DrawImage draws the sw×sh rectangle at (sx, sy) of the w×h
// premultiplied pixels pix, rows stride apart, into the dw×dh rectangle at
// (dx, dy).
func (c *Context) DrawImage(pix []byte, w, h, stride int, sx, sy, sw, sh, dx, dy, dw, dh float64) {
	if c.s.img == 0 || w <= 0 || h <= 0 || !finite(sx, sy, sw, sh, dx, dy, dw, dh) || sw == 0 || sh == 0 || dw == 0 || dh == 0 {
		return
	}
	if sw < 0 {
		sx, sw = sx+sw, -sw
	}
	if sh < 0 {
		sy, sh = sy+sh, -sh
	}
	if dw < 0 {
		dx, dw = dx+dw, -dw
	}
	if dh < 0 {
		dy, dh = dy+dh, -dh
	}
	// Cut the source to the image, and the destination with it.
	kx, ky := dw/sw, dh/sh
	if sx < 0 {
		dx -= float64(sx * kx)
		dw += float64(sx * kx)
		sw += sx
		sx = 0
	}
	if sy < 0 {
		dy -= float64(sy * ky)
		dh += float64(sy * ky)
		sh += sy
		sy = 0
	}
	if sx+sw > float64(w) {
		dw -= float64((sx + sw - float64(w)) * kx)
		sw = float64(w) - sx
	}
	if sy+sh > float64(h) {
		dh -= float64((sy + sh - float64(h)) * ky)
		sh = float64(h) - sy
	}
	if sw <= 0 || sh <= 0 || dw <= 0 || dh <= 0 {
		return
	}
	x0, y0 := int(math.Floor(sx)), int(math.Floor(sy))
	x1, y1 := int(math.Ceil(sx+sw)), int(math.Ceil(sy+sh))
	pw, ph := x1-x0, y1-y0
	// The pattern reads pix in place: it lives only for this fill.
	pat := &Pattern{Pix: pix[stride*y0+4*x0:], W: pw, H: ph, M: Matrix{kx, 0, 0, ky, dx - float64((sx-float64(x0))*kx), dy - float64((sy-float64(y0))*ky)}, clamp: true, stride: stride}
	saved := c.st.fill
	c.st.fill = Paint{Pat: pat}
	c.FillPath(c.rectPath(dx, dy, dw, dh), scan.NonZero)
	c.st.fill = saved
}

// Composite draws the w×h premultiplied pixels pix, rows stride apart,
// untransformed with their top left at device pixel (dx, dy), through the
// clip with the global alpha and composite operation: a layer put back.
// Unbounded operations are not supported: pixels it does not cover are
// left as they are.
func (c *Context) Composite(pix []byte, w, h, stride, dx, dy int) {
	if c.s.img == 0 || w <= 0 || h <= 0 {
		return
	}
	box := irect{dx, dy, dx + w, dy + h}.and(c.canvasRect()).and(c.clipRect())
	if box.empty() {
		return
	}
	var clip []byte
	if c.st.clipped && !c.st.clipRect {
		clip = c.s.mask(c.st.clip)
	}
	a := uint32(c.st.alpha*255 + 0.5)
	op := c.st.op
	div := op.div8()
	dst, ds, cw := c.s.Pix(), c.s.Stride(), c.s.W
	for y := box.y0; y < box.y1; y++ {
		srow := pix[(y-dy)*stride:]
		drow := dst[y*ds:]
		for x := box.x0; x < box.x1; x++ {
			m := a
			if clip != nil {
				m = mulDiv255(m, uint32(clip[y*cw+x]))
			}
			si := 4 * (x - dx)
			sp := srow[si : si+4 : si+4]
			if m == 0 || sp[3] == 0 {
				continue
			}
			s := [4]uint32{uint32(sp[0]), uint32(sp[1]), uint32(sp[2]), uint32(sp[3])}
			if m < 255 {
				for k := range s {
					s[k] = mulDiv255(s[k], m)
				}
			}
			d := drow[4*x : 4*x+4 : 4*x+4]
			if op == OpSourceOver {
				inv := 255 - s[3]
				for k := range 4 {
					d[k] = uint8(min(s[k]+mulDiv255(uint32(d[k]), inv), 255))
				}
				continue
			}
			if div != nil {
				o := blend8(op, s, [4]uint32{uint32(d[0]), uint32(d[1]), uint32(d[2]), uint32(d[3])}, div)
				for k := range 4 {
					d[k] = uint8(min(o[k], 255))
				}
				continue
			}
			sf := [4]float32{float32(s[0]) / 255, float32(s[1]) / 255, float32(s[2]) / 255, float32(s[3]) / 255}
			df := [4]float32{float32(d[0]) / 255, float32(d[1]) / 255, float32(d[2]) / 255, float32(d[3]) / 255}
			o := blend(op, sf, df)
			for k := range 4 {
				d[k] = uint8(math.RoundToEven(float64(min(max(o[k], 0), 1) * 255)))
			}
			if d[3] < d[0] || d[3] < d[1] || d[3] < d[2] {
				d[0], d[1], d[2] = min(d[0], d[3]), min(d[1], d[3]), min(d[2], d[3])
			}
		}
	}
	c.s.Drew()
}
