package canvas

import (
	"math"
	"strconv"
	"strings"

	"github.com/samyfodil/avrid/font"
	"github.com/samyfodil/avrid/kern"
	"github.com/samyfodil/avrid/layout"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/scan"
	"github.com/samyfodil/avrid/style"
)

// Font is a context's font: the style text is shaped in, and the font
// property's value, as Chrome serializes it.
type Font struct {
	S    style.Style
	Name string
	set  bool
}

// ParseFont parses src as a canvas font, a CSS font shorthand, with the
// page's web font families in env, nil for none, or reports false.
func ParseFont(a *pagemem.Arena, src string, env *style.Env) (Font, bool) {
	return parseFont(a, src, env, false)
}

// ParseOffscreenFont is ParseFont for an OffscreenCanvas (see
// style.OffscreenCanvasFont).
func ParseOffscreenFont(a *pagemem.Arena, src string, env *style.Env) (Font, bool) {
	return parseFont(a, src, env, true)
}

func parseFont(a *pagemem.Arena, src string, env *style.Env, offscreen bool) (Font, bool) {
	m := a.Mark()
	defer a.Release(m)
	switch strings.ToLower(strings.TrimSpace(src)) {
	case "caption", "icon", "menu", "message-box", "small-caption", "status-bar":
		src = "16px Arial"
	}
	var s style.Style
	var family int
	var ok bool
	if offscreen {
		s, family, ok = style.OffscreenCanvasFont(a, src, env)
	} else {
		s, family, ok = style.CanvasFont(a, src, nil, env)
	}
	if !ok {
		return Font{}, false
	}
	var b strings.Builder
	low := strings.ToLower(src[:family])
	if s.Face&font.Italic != 0 {
		b.WriteString("italic ")
	}
	if strings.Contains(low, "small-caps") {
		b.WriteString("small-caps ")
	}
	switch s.Weight {
	case 0, 400:
	case 700:
		b.WriteString("bold ")
	default:
		b.WriteString(strconv.Itoa(int(s.Weight)))
		b.WriteByte(' ')
	}
	b.WriteString(strconv.FormatFloat(float64(s.Size), 'g', 6, 32))
	b.WriteString("px ")
	if family >= len(src) {
		b.WriteString(strings.TrimSpace(src))
	} else {
		writeFamilies(&b, src[family:])
	}
	return Font{S: s, Name: b.String(), set: true}, true
}

// writeFamilies writes family list l as Chrome serializes it: names of
// more than one word, or given as strings, quoted.
func writeFamilies(b *strings.Builder, l string) {
	for i, f := range splitFamilies(l) {
		if i > 0 {
			b.WriteString(", ")
		}
		f = strings.TrimSpace(f)
		quoted := false
		if len(f) >= 2 && (f[0] == '"' || f[0] == '\'') && f[len(f)-1] == f[0] {
			f, quoted = f[1:len(f)-1], true
		}
		f = strings.ReplaceAll(f, "\\", "")
		if !quoted {
			f = strings.Join(strings.Fields(f), " ")
		}
		if quoted || strings.Contains(f, " ") {
			b.WriteByte('"')
			b.WriteString(strings.ReplaceAll(f, `"`, `\"`))
			b.WriteByte('"')
			continue
		}
		b.WriteString(f)
	}
}

func splitFamilies(l string) []string {
	var out []string
	start, q := 0, byte(0)
	for i := 0; i < len(l); i++ {
		switch c := l[i]; {
		case c == '\\':
			i++
		case q != 0:
			if c == q {
				q = 0
			}
		case c == '"' || c == '\'':
			q = c
		case c == ',':
			out = append(out, l[start:i])
			start = i + 1
		}
	}
	return append(out, l[start:])
}

// Font is the context's font.
func (c *Context) Font() Font {
	if !c.st.font.set {
		c.st.font = c.defFont
	}
	return c.st.font
}

// SetFont sets the context's font.
func (c *Context) SetFont(f Font) { c.st.font = f }

// SetText gives the context what it shapes text with.
func (c *Context) SetText(t *layout.TextShaper, def Font) {
	c.shaper, c.defFont = t, def
	if !c.st.font.set {
		c.st.font = def
	}
}

// TextMetrics are measureText's results.
type TextMetrics struct {
	Width                            float64
	Left, Right                      float64
	FontAscent, FontDescent          float64
	Ascent, Descent                  float64
	EmAscent, EmDescent              float64
	Hanging, Alphabetic, Ideographic float64
}

// cleanText is text with its space characters made spaces, as canvas
// text replaces them.
func cleanText(text string) []byte {
	b := []byte(text)
	for i, ch := range b {
		switch ch {
		case '\t', '\n', '\f', '\r':
			b[i] = ' '
		}
	}
	return b
}

// shape shapes text in the context's font.
func (c *Context) shape(text []byte) (gs []layout.TextGlyph, width float64) {
	if c.shaper == nil {
		return nil, 0
	}
	f := c.Font()
	s := f.S
	s.LetterSpacing, s.WordSpacing = float32(c.st.letter), float32(c.st.word)
	c.glyphs = c.shaper.Shape(c.glyphs[:0], text, &s, c.st.rtl)
	var w float32
	for _, g := range c.glyphs {
		w += g.Adv
	}
	return c.glyphs, float64(w)
}

// baselineShift is how far below the text's alphabetic baseline the
// textBaseline puts y, as Blink's GetFontBaseline.
func (c *Context) baselineShift(m layout.TextMetrics) float64 {
	switch c.st.baseline {
	case baseTop:
		return float64(m.EmAscent)
	case baseHanging:
		return float64(m.Ascent * 80 / 100)
	case baseMiddle:
		return float64(m.EmAscent-m.EmDescent) / 2
	case baseIdeographic:
		return float64(-m.Descent)
	case baseBottom:
		return float64(-m.EmDescent)
	}
	return 0
}

// alignShift is how far left of x the textAlign starts text width wide.
func (c *Context) alignShift(width float64) float64 {
	switch a := c.st.align; {
	case a == alignCenter:
		return width / 2
	case a == alignRight, a == alignStart && c.st.rtl, a == alignEnd && !c.st.rtl:
		return width
	}
	return 0
}

// MeasureText measures text in the context's font.
func (c *Context) MeasureText(text string) TextMetrics {
	b := cleanText(text)
	gs, width := c.shape(b)
	var tm TextMetrics
	tm.Width = width
	if c.shaper == nil {
		return tm
	}
	f := c.Font()
	m := c.shaper.Metrics(&f.S)
	by := c.baselineShift(m)
	dx := c.alignShift(width)
	l, t, r, bt := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	pen := float32(0)
	size := f.S.Size
	for _, g := range gs {
		if gl, gt, gr, gb, ok := c.glyphBounds(g, size); ok {
			x := float64(pen + g.X)
			y := float64(-g.Y)
			l, r = min(l, x+gl), max(r, x+gr)
			t, bt = min(t, y+gt), max(bt, y+gb)
		}
		pen += g.Adv
	}
	if math.IsInf(l, 1) {
		l, r, t, bt = 0, 0, 0, 0
	}
	tm.Left, tm.Right = -l+dx, r-dx
	tm.FontAscent, tm.FontDescent = float64(m.Ascent)-by, float64(m.Descent)+by
	tm.Ascent, tm.Descent = -t-by, bt+by
	tm.EmAscent, tm.EmDescent = float64(m.EmAscent)-by, float64(m.EmDescent)+by
	tm.Hanging = float64(float32(m.Ascent)*80/100) - by
	tm.Alphabetic = -by
	tm.Ideographic = float64(-m.Descent) - by
	return tm
}

// glyphBounds is glyph g's ink box at size px, from its pen on the
// baseline, y down.
func (c *Context) glyphBounds(g layout.TextGlyph, size float32) (l, t, r, b float64, ok bool) {
	if size <= layout.MaxMaskText {
		off, gw, gh, stride, left, top, _ := c.grayGlyph(g, layout.GlyphSize(size), 0)
		if gw <= 0 {
			return 0, 0, 0, 0, false
		}
		mask := c.fc.Memory().Slice(pagemem.Ref(off), uint32(stride*(gh-1)+gw))
		x0, x1, y0, y1 := gw, -1, gh, -1
		for y := 0; y < gh; y++ {
			for x, v := range mask[y*stride : y*stride+gw] {
				if v != 0 {
					x0, x1, y0, y1 = min(x0, x), max(x1, x), min(y0, y), max(y1, y)
				}
			}
		}
		if x1 < 0 {
			return 0, 0, 0, 0, false
		}
		return float64(left + x0), float64(top + y0), float64(left + x1 + 1), float64(top + y1 + 1), true
	}
	fl, ft, fr, fb, ok := c.fc.PathBounds(int(g.Face), g.G, size)
	return float64(fl), float64(ft), float64(fr), float64(fb), ok
}

// DrawText fills, or strokes, text at (x, y), squeezed to maxWidth if
// that is ≥ 0 and narrower.
func (c *Context) DrawText(text string, x, y, maxWidth float64, stroke bool) {
	if c.s.img == 0 || c.shaper == nil || !finite(x, y) || !c.st.m.Invertible() || math.IsNaN(maxWidth) || maxWidth == 0 {
		return
	}
	b := cleanText(text)
	gs, width := c.shape(b)
	if len(gs) == 0 {
		return
	}
	f := c.Font()
	m := c.shaper.Metrics(&f.S)
	ox := x - c.alignShift(width)
	oy := y + c.baselineShift(m)
	sx := 1.0
	if maxWidth > 0 && !math.IsInf(maxWidth, 1) && width > maxWidth {
		sx = maxWidth / width
		ox = x - float64(c.alignShift(width)*sx)
	}
	tm := c.st.m.Mul(Matrix{sx, 0, 0, 1, ox, oy})
	size := f.S.Size
	paint := c.st.fill
	if stroke {
		paint = c.st.stroke
	}
	if !stroke && tm[0] == 1 && tm[1] == 0 && tm[2] == 0 && tm[3] == 1 && size <= layout.MaxMaskText {
		c.maskText(gs, tm[4], tm[5], size, paint)
		return
	}
	var p Path
	pen := float32(0)
	for _, g := range gs {
		n := len(p.P.Points)
		c.fc.Path(int(g.Face), g.G, size, int(g.Syn), &p.P)
		for i := n; i < len(p.P.Points); i++ {
			p.P.Points[i].X = float32(float64(float64(p.P.Points[i].X)*sx) + ox + float64(float64(pen+g.X)*sx))
			p.P.Points[i].Y = float32(float64(p.P.Points[i].Y) + oy - float64(g.Y))
		}
		pen += g.Adv
	}
	if p.Empty() {
		return
	}
	if stroke {
		c.StrokePath(&p)
		return
	}
	c.FillPath(&p, scan.NonZero)
}

// maskText fills glyphs gs from their masks, the pen at device (x, y).
func (c *Context) maskText(gs []layout.TextGlyph, x, y float64, size float32, paint Paint) {
	w := c.s.W
	cover := c.s.mask(c.s.cover)
	r := irect{}
	list, colored := c.placed[:0], c.colored[:0]
	pen := x
	gsize := layout.GlyphSize(size)
	for _, g := range gs {
		px := pen + float64(g.X)
		pen += float64(g.Adv)
		q := px + 0.5/font.SubpixelSteps
		fx := math.Floor(q)
		sub := int((q - fx) * font.SubpixelSteps)
		off, gw, gh, stride, left, top, color := c.grayGlyph(g, gsize, sub)
		if gw <= 0 || !finite(fx) || math.Abs(fx) > 1<<24 || math.Abs(y) > 1<<24 {
			continue
		}
		iy := int(math.Floor(y+0.5)) + int(math.Floor(float64(-g.Y)+0.5))
		gx, gy := int(fx)+left, iy+top
		if color {
			colored = append(colored, glyphAt{off, gw, gh, stride, gx, gy})
		} else {
			list = append(list, glyphAt{off, gw, gh, stride, gx, gy})
		}
		r = r.or(irect{gx, gy, gx + gw, gy + gh})
	}
	c.placed, c.colored = list, colored
	r = r.and(c.canvasRect())
	box := r.and(c.clipRect())
	if c.st.op.unbounded() {
		box = c.clipRect()
	}
	if box.empty() {
		return
	}
	zero(cover, w, r.or(box).and(c.canvasRect()))
	mem := c.fc.Memory()
	lum := 0
	if paint.Grad == nil && paint.Pat == nil {
		lum = font.Luminance(paint.Color)
	}
	gamma := &font.MaskGamma[lum]
	for _, p := range list {
		mask := mem.Slice(pagemem.Ref(p.off), uint32(p.stride*(p.h-1)+p.w))
		for j := max(0, r.y0-p.y); j < p.h && p.y+j < r.y1; j++ {
			row := cover[(p.y+j)*w:]
			for i := max(0, r.x0-p.x); i < p.w && p.x+i < r.x1; i++ {
				if v := mask[j*p.stride+i]; v != 0 {
					row[p.x+i] = uint8(min(uint32(row[p.x+i])+uint32(gamma[v]), 255))
				}
			}
		}
	}
	if paint.Grad != nil || paint.Pat != nil || c.st.op != OpSourceOver || c.st.clipped && !c.st.clipRect {
		c.paintCover(r, box, cover, paint, false)
		return
	}
	// Skia blits each glyph's mask in turn, which differs from blending
	// their sum where two glyphs share a pixel.
	src := newSource(paint, c.st.m, c.st.alpha, c.st.smooth)
	c.shadow(r, cover, &src)
	if src.none {
		return
	}
	pix, ps := c.s.Pix(), c.s.Stride()
	for _, p := range list {
		mask := mem.Slice(pagemem.Ref(p.off), uint32(p.stride*(p.h-1)+p.w))
		for j := max(0, box.y0-p.y); j < p.h && p.y+j < box.y1; j++ {
			row := pix[(p.y+j)*ps:]
			for i := max(0, box.x0-p.x); i < p.w && p.x+i < box.x1; i++ {
				if v := mask[j*p.stride+i]; v != 0 {
					over(row[4*(p.x+i):4*(p.x+i)+4:4*(p.x+i)+4], src.color8, uint32(gamma[v]))
				}
			}
		}
	}
	// Skia draws a color glyph as a sprite through the paint's alpha,
	// untinted.
	a := src.color8[3]
	for _, p := range colored {
		img := mem.Slice(pagemem.Ref(p.off), uint32(4*p.w*p.h))
		x0, x1 := max(0, box.x0-p.x), min(p.w, box.x1-p.x)
		for j := max(0, box.y0-p.y); x0 < x1 && j < p.h && p.y+j < box.y1; j++ {
			out := pix[(p.y+j)*ps+4*(p.x+x0) : (p.y+j)*ps+4*(p.x+x1)]
			if row := img[4*(j*p.w+x0) : 4*(j*p.w+x1)]; a == 0xff {
				kern.RestoreLayer(out, row, a)
			} else {
				kern.RestoreSaved(out, row, a)
			}
		}
	}
	c.s.Changed = true
}

// over paints color c, 8-bit premultiplied, over pixel d covered a, as
// Skia's legacy blitters blit a mask.
func over(d []byte, c [4]uint32, a uint32) {
	sa := c[3] * (a + 1) >> 8
	for k := range 4 {
		d[k] = uint8(c[k]*(a+1)>>8 + uint32(d[k])*(256-sa)>>8)
	}
}

// glyphAt is a glyph's gray mask placed on the canvas: w×h at (x, y),
// rows stride apart from off in the font cache's memory.
type glyphAt struct {
	off                uint32
	w, h, stride, x, y int
}

// grayGlyph is glyph g's mask at size px and subpixel step sub as Chrome
// draws canvas text, hinted and gray: the gray plane of its LCD glyph, or
// if color its premultiplied pixels. left and top place it from the pen.
func (c *Context) grayGlyph(g layout.TextGlyph, size float32, sub int) (off uint32, w, h, stride, left, top int, color bool) {
	gl := c.fc.ByKey(font.LCD(font.Synthetic(font.Key(int(g.Face), g.G, size, sub), int(g.Syn))))
	if gl.W <= 0 || gl.H <= 0 || gl.W <= 2 && !gl.Color {
		return 0, 0, 0, 0, 0, 0, false
	}
	if !gl.LCD {
		return uint32(gl.Mask), int(gl.W), int(gl.H), int(gl.W), int(gl.Left), int(gl.Top), gl.Color
	}
	W := int(gl.W)
	return uint32(gl.Mask) + uint32(3*W), W - 2, int(gl.H), font.LCDStride(W), int(gl.Left) + 1, int(gl.Top), false
}
