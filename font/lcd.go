package font

import (
	"math"

	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/scan"
)

// LCD is the key of glyph k drawn as Chrome draws text on an opaque
// layer: subpixel antialiased, each pixel's red, green and blue covered
// apart. Its mask rows hold the LCD coverage, three bytes for each of its
// W pixels, then the coverage Chrome draws the glyph with in a layer that
// is not opaque, W-2 bytes from the second pixel: see LCDStride.
func LCD(k uint64) uint64 { return k | 1<<58 }

// MaxLCDSize is the largest text Skia draws with LCD coverage,
// SK_MAX_SIZE_FOR_LCDTEXT: it draws larger text from the grayscale
// coverage an LCD glyph keeps.
const MaxLCDSize = 48

// LCDStride is the length of a row of an LCD glyph's mask, w pixels wide.
func LCDStride(w int) int { return 4*w - 2 }

// lcdFIR are the filters Skia's pack4xHToMask makes each channel of a
// pixel from four samples a pixel of the glyph drawn four times as wide,
// reaching a pixel to each side.
var lcdFIR = [3][12]uint32{
	{0x03, 0x0b, 0x1c, 0x33, 0x40, 0x39, 0x24, 0x10, 0x05, 0x01, 0x00, 0x00},
	{0x00, 0x02, 0x08, 0x16, 0x2b, 0x3d, 0x3d, 0x2b, 0x16, 0x08, 0x02, 0x00},
	{0x00, 0x00, 0x01, 0x05, 0x10, 0x24, 0x39, 0x40, 0x33, 0x1c, 0x0b, 0x03},
}

// renderLCD draws glyph g as Chrome on Linux does: hinted by Skrifa, with
// its light autohinting or, for a face Chrome hints fully, its LCD mode,
// or the plain outline under a synthetic style other than a
// web font's bold, moved dx right, stroked for that bold, filled by Skia's
// rasterizer at four times the width, and the samples filtered to each
// pixel's channels.
func (c *Cache) renderLCD(f *Font, g uint16, size, dx float32, syn int) Glyph {
	c.scratch.Reset()
	p := &c.path
	p.Reset()
	bold := c.outline(f, g, size, syn, true, p)
	if len(p.Points) == 0 {
		return Glyph{}
	}
	if dx != 0 {
		for i := range p.Points {
			p.Points[i].X += dx
		}
	}
	if bold {
		p = c.fakeBold(p, size)
	}
	return c.rasterLCD(p)
}

// outline puts glyph g's outline at size under the synthetic styles syn
// in p: hinted if hint and no synthetic style forbids it; else Skrifa's
// unhinted outline, without a synthetic style or, for a web font
// (SynthWeb), slanted for an italic as Skia slants it; else the plain
// outline. It reports whether the outline
// is still to be emboldened by fakeBold, as Skia emboldens a web font.
func (c *Cache) outline(f *Font, g uint16, size float32, syn int, hint bool, p *scan.Path) (bold bool) {
	web := syn&SynthWeb != 0
	if web {
		syn &^= SynthWeb
		bold = syn&SynthBold != 0
		syn &^= SynthBold
	}
	switch {
	case syn == 0 && hint && c.hinter.Outline(f, g, size, p):
	case syn == 0 && !hint && c.hinter.Plain(f, g, size, p):
	case web && syn&^SynthItalic == 0 && c.hinter.Plain(f, g, size, p):
		if syn != 0 {
			for i, q := range p.Points {
				p.Points[i].X = q.X + mul(-synthSkew, q.Y)
			}
		}
	default:
		p.Reset()
		c.plainPath(f, g, size, syn, p)
	}
	return bold
}

// fakeBold is outline p, at text size px, as Skia's fake bold strokes
// and fills it: a mitered stroke fakeBoldScale of the size wide.
func (c *Cache) fakeBold(p *scan.Path, size float32) *scan.Path {
	c.stroker.StrokeAndFill(&c.stroked, p, mul(size, fakeBoldScale(size)), 4, scan.ButtCap, scan.MiterJoin, 1)
	return &c.stroked
}

// rasterLCD fills outline p, in pixels from the pen, as Chrome fills LCD
// glyphs: by Skia's rasterizer at four times the width, the samples
// filtered to each pixel's channels.
func (c *Cache) rasterLCD(p *scan.Path) Glyph {
	minX, minY := float32(math.Inf(1)), float32(math.Inf(1))
	maxX, maxY := float32(math.Inf(-1)), float32(math.Inf(-1))
	for _, q := range p.Points {
		minX, maxX = min(minX, q.X), max(maxX, q.X)
		minY, maxY = min(minY, q.Y), max(maxY, q.Y)
	}
	if !(minX >= math.MinInt16 && minY >= math.MinInt16 && maxX <= math.MaxInt16-2 && maxY <= math.MaxInt16) {
		return Glyph{}
	}
	l, t := int(math.Floor(float64(minX))), int(math.Floor(float64(minY)))
	w, h := int(math.Ceil(float64(maxX)))-l, int(math.Ceil(float64(maxY)))-t
	if w <= 0 || h <= 0 || w+2 > maxGlyphSide || h > maxGlyphSide || 4*w*h > maxGlyphArea {
		return Glyph{}
	}
	sw := 4 * w
	wv := pagemem.MakeVec[byte](c.scratch, sw*h)
	gv := pagemem.MakeVec[byte](c.scratch, w*h)
	wide, gray := wv.Slice(), gv.Slice()
	q := &c.path2
	q.Verbs, q.Points = append(q.Verbs[:0], p.Verbs...), append(q.Points[:0], p.Points...)
	q.ScaleTranslate(1, 1, float32(-l), float32(-t))
	c.filler.Fill(q, scan.NonZero, gray, w, h, w)
	p.ScaleTranslate(4, 1, float32(-4*l), float32(-t))
	c.filler.Fill(p, scan.NonZero, wide, sw, h, sw)
	W := w + 2
	stride := LCDStride(W)
	ref := c.arena.Alloc(uint32(stride*h), 16)
	dst := c.mem.Slice(ref, uint32(stride*h))
	for y := range h {
		src := wide[y*sw : (y+1)*sw]
		out := dst[y*stride : y*stride+3*W]
		for j := range W {
			x := 4 * (j - 1)
			var r, gg, b uint32
			for i := max(0, x-4); i < min(x+8, sw); i++ {
				v := uint32(src[i])
				k := i - (x - 4)
				r += lcdFIR[0][k] * v
				gg += lcdFIR[1][k] * v
				b += lcdFIR[2][k] * v
			}
			out[3*j], out[3*j+1], out[3*j+2] = byte(min(r>>8, 255)), byte(min(gg>>8, 255)), byte(min(b>>8, 255))
		}
		copy(dst[y*stride+3*W:(y+1)*stride], gray[y*w:(y+1)*w])
	}
	return Glyph{Mask: ref, W: int16(W), H: int16(h), Left: int16(l - 1), Top: int16(t), LCD: true}
}

// plainPath is glyph g's outline at size, unhinted, under the synthetic
// styles syn.
func (c *Cache) plainPath(f *Font, g uint16, size float32, syn int, p *scan.Path) {
	o := NewOutliner(c.scratch)
	if syn&SynthItalic != 0 {
		o.Skew = synthSkew
	}
	if syn&SynthBold != 0 {
		o.Bold, o.Even = boldStrength(f, size, syn), syn&SynthWeb != 0
	}
	f.Outline(g, &o)
	s := size / f.UnitsPerEm
	var cur Point
	open := false
	for _, sg := range o.Segs.Slice() {
		p0 := Point{mul(sg.P0.X, s), -mul(sg.P0.Y, s)}
		p1 := Point{mul(sg.P1.X, s), -mul(sg.P1.Y, s)}
		if !open || p0 != cur {
			if open {
				p.Close()
			}
			p.MoveTo(p0.X, p0.Y)
			open = true
		}
		switch {
		case sg.Quad:
			p.QuadTo(mul(sg.C.X, s), -mul(sg.C.Y, s), p1.X, p1.Y)
		case sg.Cubic:
			p.CubicTo(mul(sg.C.X, s), -mul(sg.C.Y, s), mul(sg.C2.X, s), -mul(sg.C2.Y, s), p1.X, p1.Y)
		default:
			p.LineTo(p1.X, p1.Y)
		}
		cur = p1
	}
	if open {
		p.Close()
	}
}

// Path appends glyph g of face's outline at size px, unhinted, under the
// synthetic styles syn, to p, its origin at the pen on the baseline, y
// growing down.
func (c *Cache) Path(face int, g uint16, size float32, syn int, p *scan.Path) {
	c.mu.Lock()
	defer c.mu.Unlock()
	f := c.face(int(uint8(face)))
	if f == nil {
		return
	}
	c.scratch.Reset()
	q := &c.path
	q.Reset()
	bold := syn&(SynthBold|SynthWeb) == SynthBold|SynthWeb
	if bold {
		syn &^= SynthBold | SynthWeb
	}
	c.plainPath(f, g, size, syn, q)
	if bold {
		q = c.fakeBold(q, size)
	}
	p.Verbs = append(p.Verbs, q.Verbs...)
	p.Points = append(p.Points, q.Points...)
	p.Weights = append(p.Weights, q.Weights...)
}

// xformKey is a glyph drawn under a linear map: its Key, the map and the
// pen's offset from a whole pixel in quarters.
type xformKey struct {
	k      uint64
	t      [4]float32
	fx, fy uint8
	sigma  float32
}

// Transformed is LCD glyph g of face at size px drawn under the linear map
// t (x' = t[0]x + t[2]y, y' = t[1]x + t[3]y) with the pen fx and fy
// quarters of a pixel right of and below a whole pixel, as Chrome's
// Fontations scaler draws text under a transform: the outline taken at the
// map's vertical scale, hinted only if the map keeps the axes, then
// mapped by the rest of it. Skia rounds the map to 1/1024 first. A glyph
// of a text shadow of blur radius blur px is blurred as Skia blurs it
// under the map, with the map's mean scale of blur/2 as its standard
// deviation.
func (c *Cache) Transformed(face int, g uint16, size float32, t [4]float32, fx, fy, syn int, blur float32) Glyph {
	for i, v := range t {
		t[i] = float32(math.Floor(float64(v*1024+0.5))) / 1024
	}
	var sigma float32
	if blur > 0 {
		sigma = min(mapRadius(t, blur*0.5), 128)
	}
	k := xformKey{Synthetic(Key(face, g, size, 0), syn), t, uint8(fx), uint8(fy), sigma}
	c.mu.Lock()
	defer c.mu.Unlock()
	if gl, ok := c.xm[k]; ok {
		return gl
	}
	gl := c.renderXform(c.face(int(uint8(face))), g, keySize(k.k), t, float32(fx)/4, float32(fy)/4, syn)
	if sigma > 0 {
		gl = c.blur(c.lcdAlpha(gl), float64(sigma))
	}
	if c.xm == nil {
		c.xm = map[xformKey]Glyph{}
	}
	c.xm[k] = gl
	return gl
}

func (c *Cache) renderXform(f *Font, g uint16, size float32, t [4]float32, dx, dy float32, syn int) Glyph {
	a, b, cc, d := mul(size, t[0]), mul(size, t[1]), mul(size, t[2]), mul(size, t[3])
	base := float32(math.Hypot(float64(a), float64(b)))
	sy := float32(math.Abs(float64(mul(a, d)-mul(b, cc)))) / base
	if !(sy > 0 && sy <= maxXformText) {
		return Glyph{}
	}
	c.scratch.Reset()
	p := &c.path
	p.Reset()
	aligned := b == 0 && cc == 0 || a == 0 && d == 0
	bold := c.outline(f, g, sy, syn, aligned, p)
	if len(p.Points) == 0 {
		return Glyph{}
	}
	if bold {
		k := size / sy
		for i := range p.Points {
			p.Points[i] = scan.Point{X: mul(p.Points[i].X, k), Y: mul(p.Points[i].Y, k)}
		}
		p, sy = c.fakeBold(p, size), size
	}
	a, b, cc, d = a/sy, b/sy, cc/sy, d/sy
	for i, q := range p.Points {
		p.Points[i] = scan.Point{X: mul(a, q.X) + mul(cc, q.Y) + dx, Y: mul(b, q.X) + mul(d, q.Y) + dy}
	}
	return c.rasterLCD(p)
}

// maxXformText is the largest size a transformed glyph is drawn at, px.
const maxXformText = 256

// strokeKey is a glyph drawn stroked: its Key, the stroke, and a hash of
// its dashes.
type strokeKey struct {
	k                   uint64
	width, miter, phase float32
	cap                 scan.Cap
	join                scan.Join
	dash                uint64
}

// Stroked is LCD glyph g of face at size px, its pen sub/SubpixelSteps
// right of a whole pixel, as Skia draws text with a stroking paint: the
// outline the glyph is filled with, moved to the pen, cut into dash, if
// any, phase into it, as Skia's dash path effect cuts it, stroked width
// px wide with miter limit, cap and join, and the stroke filled as LCD
// text.
func (c *Cache) Stroked(face int, g uint16, size float32, sub int, width, miter float32, cp scan.Cap, j scan.Join, dash []float32, phase float32) Glyph {
	h := uint64(len(dash))
	for _, v := range dash {
		h = (h ^ uint64(math.Float32bits(v))) * 0x100000001b3
	}
	k := strokeKey{Key(face, g, size, sub), width, miter, phase, cp, j, h}
	c.mu.Lock()
	defer c.mu.Unlock()
	if gl, ok := c.sm[k]; ok {
		return gl
	}
	f := c.face(int(uint8(face)))
	c.scratch.Reset()
	p := &c.path
	p.Reset()
	size = keySize(k.k)
	if !c.hinter.Outline(f, g, size, p) {
		p.Reset()
		c.plainPath(f, g, size, 0, p)
	}
	var gl Glyph
	if len(p.Points) > 0 {
		if dx := float32(sub) / SubpixelSteps; dx != 0 {
			for i := range p.Points {
				p.Points[i].X += dx
			}
		}
		src, fill := p, false
		if dash != nil {
			var dashed bool
			if dashed, fill = c.dasher.Dash(&c.dashed, p, dash, phase, width, miter, cp, j, nil, 1); dashed {
				src = &c.dashed
			}
		}
		if fill {
			gl = c.rasterLCD(src)
		} else {
			c.stroker.Stroke(&c.stroked, src, width, miter, cp, j, 1)
			gl = c.rasterLCD(&c.stroked)
		}
	}
	if c.sm == nil {
		c.sm = map[strokeKey]Glyph{}
	}
	c.sm[k] = gl
	return gl
}

// lcdGray is the grayscale coverage LCD glyph gl keeps after its
// channels, as a glyph of its own.
func (c *Cache) lcdGray(gl Glyph) Glyph {
	if !gl.LCD {
		return gl
	}
	W, h := int(gl.W), int(gl.H)
	w, stride := W-2, LCDStride(W)
	n := uint32(w * h)
	ref := c.arena.AllocUninit(n, 16)
	dst, src := c.mem.Slice(ref, n), c.mem.Slice(gl.Mask, uint32(stride*h))
	for y := range h {
		copy(dst[y*w:(y+1)*w], src[y*stride+3*W:(y+1)*stride])
	}
	return Glyph{Mask: ref, W: int16(w), H: int16(h), Left: gl.Left + 1, Top: gl.Top}
}

// lcdAlpha is LCD glyph gl's coverage as Skia's mask blur reads an LCD16
// mask: each channel cut to its bits in RGB565 and widened back, the
// three averaged.
func (c *Cache) lcdAlpha(gl Glyph) Glyph {
	if !gl.LCD {
		return gl
	}
	w, h := int(gl.W), int(gl.H)
	ms := LCDStride(w)
	n := uint32(w * h)
	ref := c.arena.AllocUninit(n, 16)
	a, src := c.mem.Slice(ref, n), c.mem.Slice(gl.Mask, uint32(ms*h))
	for y := range h {
		row := src[y*ms : y*ms+3*w]
		for x := range w {
			r, g, b := uint32(row[3*x]), uint32(row[3*x+1]), uint32(row[3*x+2])
			a[y*w+x] = uint8(((r&^7 | r>>5) + (g&^3 | g>>6) + (b&^7 | b>>5)) / 3)
		}
	}
	gl.Mask, gl.LCD = ref, false
	return gl
}

// mapRadius is r under the linear map t as SkMatrix::mapRadius takes it:
// the geometric mean of the lengths the map gives the axes' vectors of
// length r.
func mapRadius(t [4]float32, r float32) float32 {
	d0 := float32(math.Sqrt(float64(mul(mul(t[0], r), mul(t[0], r)) + mul(mul(t[1], r), mul(t[1], r)))))
	d1 := float32(math.Sqrt(float64(mul(mul(t[2], r), mul(t[2], r)) + mul(mul(t[3], r), mul(t[3], r)))))
	return float32(math.Sqrt(float64(mul(d0, d1))))
}
