package font

import (
	"math"

	"github.com/samyfodil/avrid/kern"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/scan"
)

// colrCanvas is the SkCanvas over a glyph's N32 bitmap that Skia's
// ColorPainter paints a COLR version 1 glyph on: its matrix and save
// stack, the raster clips of its devices (rectangles, or SkAAClip
// coverage), layers composited as they are restored, and the blitter
// Skia picks for each draw. It is a colrPainter.
type colrCanvas struct {
	c     *Cache
	f     *Font
	pal   [][4]uint8
	fg    [4]uint8
	m     kern.SkMatrix // the canvas matrix, on the base device
	devs  []colrDev
	saves []colrSave
	mem   *pagemem.Arena // layers and clip masks
	path  scan.Path

	ink   uint8
	inkC  [4]uint8 // inkColor's premultiplied color
	pipe  colrPipe
	grad  colrGrad
	cb    scan.ColorBlitter
	wrap  colrAAClip
	stops []float32
	cols  [][4]float32
	st2   []float32
	co2   [][4]float32
	sc    [][4]float32
	sp    []float32
	sps   []float32
}

// colrClip is a device's raster clip, in its pixels: rectangle r (left,
// top, right, bottom), its pixels whole if aa is nil, else each covered
// aa[(y-r[1])*stride+x-r[0]], trimmed to its covered pixels as SkAAClip
// keeps it.
type colrClip struct {
	r      [4]int32
	aa     []uint8
	stride int32
}

func (k *colrClip) empty() bool { return k.r[2] <= k.r[0] || k.r[3] <= k.r[1] }

// at is the coverage of pixel (x, y), inside k.r.
func (k *colrClip) at(x, y int32) uint8 {
	if k.aa == nil {
		return 255
	}
	return k.aa[(y-k.r[1])*k.stride+x-k.r[0]]
}

// colrDev is a device: the glyph's bitmap or a layer, w×h premultiplied
// RGBA pixels at (ox, oy) on the glyph's, and its clip.
type colrDev struct {
	px     []byte
	ox, oy int32
	w, h   int32
	clip   colrClip
}

// colrSave is a save: the matrix and the top device's clip as they were,
// and if layer, the blend mode the layer it pushed is drawn back with.
type colrSave struct {
	m     kern.SkMatrix
	clip  colrClip
	layer bool
	mode  uint8
	mark  pagemem.Mark
}

// Inks: what a draw paints with.
const (
	inkNone  = iota // nothing: SkPaint::nothingToDraw, or a shader with no stages
	inkColor        // a color, by Skia's legacy N32 blitters
	inkPipe         // a shader, by its raster pipeline
)

// begin readies cv to paint glyph pixels px, w×h, whose top left is
// (left, top) at scale k from font units, in text color fg with palette
// pal.
func (cv *colrCanvas) begin(c *Cache, f *Font, px []byte, w, h, left, top int32, k float32, fg [4]uint8, pal [][4]uint8) {
	cv.c, cv.f, cv.fg, cv.pal, cv.mem = c, f, fg, pal, c.images
	cv.m = kern.SkMatrix{k, 0, float32(-left), 0, k, float32(-top)}
	cv.devs = append(cv.devs[:0], colrDev{px: px, w: w, h: h, clip: colrClip{r: [4]int32{0, 0, w, h}}})
	cv.saves = cv.saves[:0]
}

// end restores every save left, as SkAutoCanvasRestore does.
func (cv *colrCanvas) end() {
	for len(cv.saves) > 0 {
		cv.restore()
	}
	cv.pal = nil
}

func (cv *colrCanvas) top() *colrDev { return &cv.devs[len(cv.devs)-1] }

// devM is the matrix on the top device.
func (cv *colrCanvas) devM() kern.SkMatrix {
	d := cv.top()
	m := cv.m
	m[2] -= float32(d.ox)
	m[5] -= float32(d.oy)
	return m
}

func (cv *colrCanvas) alloc(n int32) []byte {
	return cv.c.mem.Slice(cv.mem.Alloc(uint32(n), 16), uint32(n))
}

func (cv *colrCanvas) save() {
	cv.saves = append(cv.saves, colrSave{m: cv.m, clip: cv.top().clip, mark: cv.mem.Mark()})
}

func (cv *colrCanvas) restore() {
	n := len(cv.saves)
	if n == 0 {
		return
	}
	s := cv.saves[n-1]
	cv.saves = cv.saves[:n-1]
	cv.m = s.m
	if s.layer {
		l := cv.devs[len(cv.devs)-1]
		cv.devs = cv.devs[:len(cv.devs)-1]
		cv.top().clip = s.clip
		cv.drawLayer(&l, s.mode)
	} else {
		cv.top().clip = s.clip
	}
	cv.mem.Release(s.mark)
}

// saveLayer is SkCanvas::saveLayer with no bounds and a paint of blend
// mode: a transparent layer over the top device's clip bounds, or, with
// nothing to draw (kDst), an empty clip.
func (cv *colrCanvas) saveLayer(mode uint8) {
	cv.save()
	d := cv.top()
	if mode == colrDst {
		d.clip = colrClip{}
		return
	}
	if d.clip.empty() {
		return
	}
	m := cv.devM()
	det := mul(m[0], m[4]) - mul(m[1], m[3])
	if det == 0 || det != det || math.IsInf(float64(det), 0) {
		d.clip = colrClip{}
		return
	}
	r := d.clip.r
	w, h := r[2]-r[0], r[3]-r[1]
	s := &cv.saves[len(cv.saves)-1]
	s.layer, s.mode = true, mode
	cv.devs = append(cv.devs, colrDev{px: cv.alloc(4 * w * h), ox: d.ox + r[0], oy: d.oy + r[1], w: w, h: h,
		clip: colrClip{r: [4]int32{0, 0, w, h}}})
}

// concat is SkCanvas::concat: m·t as SkM44 multiplies, skipped for an
// identity t.
func (cv *colrCanvas) concat(t kern.SkMatrix) {
	if t.Kind() == 0 {
		return
	}
	a := cv.m
	cv.m = kern.SkMatrix{
		mul(a[0], t[0]) + mul(a[1], t[3]), mul(a[0], t[1]) + mul(a[1], t[4]), mul(a[0], t[2]) + (mul(a[1], t[5]) + a[2]),
		mul(a[3], t[0]) + mul(a[4], t[3]), mul(a[3], t[1]) + mul(a[4], t[4]), mul(a[3], t[2]) + (mul(a[4], t[5]) + a[5]),
	}
}

// skMatrixOf is SkMatrixFromFontationsTransform: t with y flipped.
func skMatrixOf(t colrXform) kern.SkMatrix {
	return kern.SkMatrix{t.xx, -t.xy, t.dx, -t.yx, t.yy, -t.dy}
}

// pathM is m as Path.Transform takes it.
func pathM(m kern.SkMatrix) [6]float32 { return [6]float32{m[0], m[3], m[1], m[4], m[2], m[5]} }

// glyphPath puts glyph g's unhinted outline in cv.path, in font units, y
// down. It is false if the font has no glyph g.
func (cv *colrCanvas) glyphPath(g uint16) bool {
	cv.path.Reset()
	if int(g) >= cv.f.numGlyphs {
		return false
	}
	mark := cv.c.scratch.Mark()
	cv.c.layerPath(cv.f, g, 1, 0, &cv.path)
	cv.c.scratch.Release(mark)
	return true
}

// rectStaysRect is SkMatrix::rectStaysRect.
func rectStaysRect(m kern.SkMatrix) bool {
	if m[1] != 0 || m[3] != 0 {
		return m[0] == 0 && m[4] == 0 && m[1] != 0 && m[3] != 0
	}
	return m[0] != 0 && m[4] != 0
}

// clipPath is SkCanvas::clipPath, antialiased, of cv.path, in local
// coordinates.
func (cv *colrCanvas) clipPath() {
	if rectStaysRect(cv.m) {
		if r, ok := pathRect(&cv.path); ok {
			cv.clipRect(r)
			return
		}
	}
	m := cv.devM()
	cv.path.Transform(pathM(m))
	cv.clipDevPath(&cv.path)
}

// clipRect is SkCanvas::onClipRect, antialiased, of sorted r.
func (cv *colrCanvas) clipRect(r [4]float32) {
	m := cv.devM()
	if m.Kind() == 3 {
		p := &cv.path
		p.Reset()
		p.MoveTo(r[0], r[1])
		p.LineTo(r[2], r[1])
		p.LineTo(r[2], r[3])
		p.LineTo(r[0], r[3])
		p.Close()
		p.Transform(pathM(m))
		cv.clipDevPath(p)
		return
	}
	k := &cv.top().clip
	if k.empty() {
		return
	}
	dr := mapRect(m, r)
	if k.aa == nil {
		if nearlyIntegral(dr[0]) && nearlyIntegral(dr[1]) && nearlyIntegral(dr[2]) && nearlyIntegral(dr[3]) {
			k.r = isect(k.r, [4]int32{roundInt(dr[0]), roundInt(dr[1]), roundInt(dr[2]), roundInt(dr[3])})
			if k.empty() {
				*k = colrClip{}
			}
			return
		}
		cv.toAA(k)
	}
	pb := isect(k.r, roundOut(dr))
	if pb[2] <= pb[0] || pb[3] <= pb[1] {
		*k = colrClip{}
		return
	}
	if dr[0] <= float32(k.r[0]) && dr[1] <= float32(k.r[1]) && dr[2] >= float32(k.r[2]) && dr[3] >= float32(k.r[3]) {
		cv.settle(k)
		return
	}
	p := &cv.path
	p.Reset()
	p.MoveTo(dr[0], dr[1])
	p.LineTo(dr[2], dr[1])
	p.LineTo(dr[2], dr[3])
	p.LineTo(dr[0], dr[3])
	p.Close()
	o := cv.pathClip(p, pb)
	*k = cv.intersect(k, &o)
}

// toAA makes BW clip k all-covered coverage, as convertToAA does.
func (cv *colrCanvas) toAA(k *colrClip) {
	w, h := k.r[2]-k.r[0], k.r[3]-k.r[1]
	k.aa, k.stride = cv.alloc(w*h), w
	for i := range k.aa {
		k.aa[i] = 255
	}
}

// clipDevPath is SkRasterClip::op of device path p, antialiased.
func (cv *colrCanvas) clipDevPath(p *scan.Path) {
	k := &cv.top().clip
	if k.empty() {
		return
	}
	if k.aa == nil {
		*k = cv.pathClip(p, k.r)
		return
	}
	o := cv.pathClip(p, k.r)
	*k = cv.intersect(k, &o)
}

// pathClip is SkAAClip::setPath: p's coverage within bounds, settled.
func (cv *colrCanvas) pathClip(p *scan.Path, bounds [4]int32) colrClip {
	if len(p.Points) == 0 {
		return colrClip{}
	}
	l, t := float32(math.Inf(1)), float32(math.Inf(1))
	r, b := float32(math.Inf(-1)), float32(math.Inf(-1))
	for _, q := range p.Points {
		l, t, r, b = min(l, q.X), min(t, q.Y), max(r, q.X), max(b, q.Y)
	}
	if !(l >= -1<<30 && t >= -1<<30 && r <= 1<<30 && b <= 1<<30) {
		return colrClip{}
	}
	ib := isect(bounds, roundOut([4]float32{l, t, r, b}))
	if ib[2] <= ib[0] || ib[3] <= ib[1] {
		return colrClip{}
	}
	w, h := ib[2]-ib[0], ib[3]-ib[1]
	k := colrClip{r: ib, aa: cv.alloc(w * h), stride: w}
	f := &cv.c.filler
	f.RLE = true
	f.FillIn(p, scan.NonZero, false, k.aa, int(w), int(h), int(w), int(ib[0]), int(ib[1]),
		[4]int{int(ib[0]), int(ib[1]), int(ib[2]), int(ib[3])})
	f.RLE = false
	cv.settle(&k)
	return k
}

// intersect is SkAAClip::op(kIntersect) of clips a and b: their
// coverages multiplied, settled.
func (cv *colrCanvas) intersect(a, b *colrClip) colrClip {
	r := isect(a.r, b.r)
	if r[2] <= r[0] || r[3] <= r[1] {
		return colrClip{}
	}
	w, h := r[2]-r[0], r[3]-r[1]
	k := colrClip{r: r, aa: cv.alloc(w * h), stride: w}
	for y := r[1]; y < r[3]; y++ {
		row := k.aa[(y-r[1])*w : (y-r[1]+1)*w]
		for x := r[0]; x < r[2]; x++ {
			row[x-r[0]] = mulDiv255(a.at(x, y), uint32(b.at(x, y)))
		}
	}
	cv.settle(&k)
	return k
}

// settle trims AA clip k to its covered pixels, empties it if it covers
// none, and makes it a rectangle if it covers them all whole, as
// SkAAClip's builder and SkRasterClip's cache update do.
func (cv *colrCanvas) settle(k *colrClip) {
	if k.aa == nil {
		if k.empty() {
			*k = colrClip{}
		}
		return
	}
	t := [4]int32{k.r[2], k.r[3], k.r[0], k.r[1]}
	full := true
	for y := k.r[1]; y < k.r[3]; y++ {
		for x := k.r[0]; x < k.r[2]; x++ {
			if k.at(x, y) != 0 {
				t = [4]int32{min(t[0], x), min(t[1], y), max(t[2], x+1), max(t[3], y+1)}
			}
		}
	}
	if t[2] <= t[0] {
		*k = colrClip{}
		return
	}
	for y := t[1]; y < t[3] && full; y++ {
		for x := t[0]; x < t[2]; x++ {
			if k.at(x, y) != 255 {
				full = false
				break
			}
		}
	}
	if full {
		*k = colrClip{r: t}
		return
	}
	k.aa = k.aa[(t[1]-k.r[1])*k.stride+t[0]-k.r[0]:]
	k.r = t
}

func isect(a, b [4]int32) [4]int32 {
	return [4]int32{max(a[0], b[0]), max(a[1], b[1]), min(a[2], b[2]), min(a[3], b[3])}
}

// roundOut is SkRect::roundOut, saturating.
func roundOut(r [4]float32) [4]int32 {
	return [4]int32{satInt(floor32(r[0])), satInt(floor32(r[1])), satInt(float32(math.Ceil(float64(r[2])))), satInt(float32(math.Ceil(float64(r[3]))))}
}

// roundInt is SkScalarRoundToInt.
func roundInt(v float32) int32 { return satInt(floor32(v + 0.5)) }

func satInt(v float32) int32 {
	switch {
	case v != v:
		return 0
	case v >= math.MaxInt32:
		return math.MaxInt32
	case v <= math.MinInt32:
		return math.MinInt32
	}
	return int32(v)
}

// nearlyIntegral is SkRasterClip's test of an edge within 1/8 of a pixel
// boundary.
func nearlyIntegral(v float32) bool {
	v += 1.0 / 8
	return v-floor32(v) < 1.0/4
}

// mapRect is SkMatrix::mapRect: r's corners mapped by m, sorted.
func mapRect(m kern.SkMatrix, r [4]float32) [4]float32 {
	if m.Kind() < 3 {
		l, t := mul(r[0], m[0])+m[2], mul(r[1], m[4])+m[5]
		rr, b := mul(r[2], m[0])+m[2], mul(r[3], m[4])+m[5]
		return [4]float32{min32(l, rr), min32(t, b), max32(rr, l), max32(b, t)}
	}
	out := [4]float32{float32(math.Inf(1)), float32(math.Inf(1)), float32(math.Inf(-1)), float32(math.Inf(-1))}
	for _, q := range [4][2]float32{{r[0], r[1]}, {r[2], r[1]}, {r[2], r[3]}, {r[0], r[3]}} {
		x := mul(q[0], m[0]) + mul(q[1], m[1]) + m[2]
		y := mul(q[0], m[3]) + mul(q[1], m[4]) + m[5]
		out = [4]float32{min(out[0], x), min(out[1], y), max(out[2], x), max(out[3], y)}
	}
	return out
}

// pathRect is SkPath::isRect: the rectangle p's one contour of lines
// draws, if it is one.
func pathRect(p *scan.Path) ([4]float32, bool) {
	vs, ps := p.Verbs, p.Points
	if len(ps) < 4 || len(vs) < 4 {
		return [4]float32{}, false
	}
	for _, v := range vs {
		if v != scan.Move && v != scan.Line && v != scan.Close {
			return [4]float32{}, false
		}
	}
	if len(ps) == 4 && len(vs) == 5 && vs[0] == scan.Move && vs[1] == scan.Line && vs[2] == scan.Line && vs[3] == scan.Line && vs[4] == scan.Close {
		v := [4][2]float32{
			{ps[1].X - ps[0].X, ps[1].Y - ps[0].Y}, {ps[2].X - ps[1].X, ps[2].Y - ps[1].Y},
			{ps[3].X - ps[2].X, ps[3].Y - ps[2].Y}, {ps[0].X - ps[3].X, ps[0].Y - ps[3].Y},
		}
		ortho := func(a, b [2]float32) bool { return (a[0] == 0) != (b[0] == 0) && (a[1] == 0) != (b[1] == 0) }
		if (v[0][0] == 0) != (v[0][1] == 0) && ortho(v[0], v[1]) && ortho(v[1], v[2]) && ortho(v[2], v[3]) {
			return sortRect(ps[0], ps[2]), true
		}
		return [4]float32{}, false
	}
	dirOf := func(dx, dy float32) int8 {
		d := int8(0)
		if dx != 0 {
			d = 1
		}
		if dx > 0 || dy > 0 {
			d |= 2
		}
		return d
	}
	corners := 0
	var lineStart, firstCorner, thirdCorner scan.Point
	first, last := -1, -1
	dirs := [5]int8{-1, -1, -1, -1, -1}
	closedOrMoved, autoClose := false, false
	pi := 0
	for _, v := range vs {
		switch v {
		case scan.Close, scan.Line:
			if v == scan.Close {
				autoClose = true
			} else {
				last = pi
			}
			var end scan.Point
			if v == scan.Close {
				if first < 0 {
					return [4]float32{}, false
				}
				end = ps[first]
			} else {
				end = ps[pi]
				pi++
			}
			dx, dy := end.X-lineStart.X, end.Y-lineStart.Y
			if dx != 0 && dy != 0 {
				return [4]float32{}, false
			}
			if !isFinite(dx) || !isFinite(dy) {
				return [4]float32{}, false
			}
			if lineStart == end {
				break
			}
			next := dirOf(dx, dy)
			if corners == 0 {
				dirs[0], corners, closedOrMoved, lineStart = next, 1, false, end
				break
			}
			if closedOrMoved {
				return [4]float32{}, false
			}
			if autoClose && next == dirs[0] {
				break
			}
			closedOrMoved = autoClose
			if dirs[corners-1] == next {
				if corners == 3 && v == scan.Line {
					thirdCorner = end
				}
				lineStart = end
				break
			}
			dirs[corners] = next
			corners++
			switch corners {
			case 2:
				firstCorner = lineStart
			case 3:
				if dirs[0]^dirs[2] != 2 {
					return [4]float32{}, false
				}
				thirdCorner = end
			case 4:
				if dirs[1]^dirs[3] != 2 {
					return [4]float32{}, false
				}
			default:
				return [4]float32{}, false
			}
			lineStart = end
		case scan.Move:
			if corners == 0 {
				first = pi
			} else if first >= 0 && last >= 0 {
				cx, cy := ps[first].X-ps[last].X, ps[first].Y-ps[last].Y
				if cx != 0 && cy != 0 {
					return [4]float32{}, false
				}
			}
			lineStart = ps[pi]
			pi++
			closedOrMoved = true
		}
	}
	if corners < 3 || corners > 4 || first < 0 || last < 0 {
		return [4]float32{}, false
	}
	if cx, cy := ps[first].X-ps[last].X, ps[first].Y-ps[last].Y; cx != 0 && cy != 0 {
		return [4]float32{}, false
	}
	return sortRect(firstCorner, thirdCorner), true
}

func sortRect(a, b scan.Point) [4]float32 {
	return [4]float32{min(a.X, b.X), min(a.Y, b.Y), max(a.X, b.X), max(a.Y, b.Y)}
}

func isFinite(v float32) bool { return v-v == 0 }

// The painter.

func (cv *colrCanvas) pushTransform(t colrXform) {
	cv.save()
	cv.concat(skMatrixOf(t))
}

func (cv *colrCanvas) popTransform() { cv.restore() }

func (cv *colrCanvas) pushClipGlyph(g uint16) {
	cv.save()
	cv.glyphPath(g)
	cv.clipPath()
}

func (cv *colrCanvas) pushClipBox(b [4]float32) {
	cv.save()
	r := [4]float32{b[0], -b[1], b[2], -b[3]}
	for _, v := range r {
		if !isFinite(v) {
			return
		}
	}
	cv.clipRect([4]float32{min32(r[0], r[2]), min32(r[1], r[3]), max32(r[2], r[0]), max32(r[3], r[1])})
}

func (cv *colrCanvas) popClip() { cv.restore() }

func (cv *colrCanvas) pushLayer(mode uint8) {
	if mode > colrLuminosity {
		mode = colrDst
	}
	cv.saveLayer(mode)
}

func (cv *colrCanvas) popLayer() { cv.restore() }

func (cv *colrCanvas) fill(b *colrBrush) {
	cv.configure(b, nil)
	cv.drawPaint()
}

func (cv *colrCanvas) fillGlyph(g uint16, t *colrXform, b *colrBrush) {
	if !cv.glyphPath(g) {
		return
	}
	var local *kern.SkMatrix
	if b.kind != brushSolid {
		m := kern.SkMatrix{1, 0, 0, 0, 1, 0}
		if t != nil {
			m = skMatrixOf(*t)
		}
		local = &m
	}
	cv.configure(b, local)
	cv.drawPath()
}

// configure sets the ink of b through local, as ColorPainter's
// configure_*_paint do (which for a one-stop radial or sweep brush also
// draws).
func (cv *colrCanvas) configure(b *colrBrush, local *kern.SkMatrix) {
	if b.kind == brushSolid {
		c := cv.color(b.idx)
		c[3] *= b.alpha
		cv.setColor(c)
		return
	}
	cv.stops, cv.cols = cv.stops[:0], cv.cols[:0]
	for _, s := range b.stops {
		c := cv.color(s.idx)
		c[3] *= s.alpha
		cv.stops, cv.cols = append(cv.stops, s.off), append(cv.cols, c)
	}
	if len(cv.stops) == 1 {
		cv.setColor(cv.cols[0])
		if b.kind != brushLinear {
			cv.drawPaint()
		}
		return
	}
	ok := false
	switch b.kind {
	case brushLinear:
		ok = cv.makeLinear([4]float32{b.p[0], -b.p[1], b.p[2], -b.p[3]}, cv.cols, cv.stops, b.extend, local)
	case brushRadial:
		var done bool
		ok, done = cv.radialInk(b, local)
		if done {
			return
		}
	default:
		ok = cv.makeSweep(b.p[0], -b.p[1], cv.cols, cv.stops, b.extend, b.p[2], b.p[3], local)
	}
	if !ok {
		cv.setColor([4]float32{0, 0, 0, 1})
	}
}

// color is palette entry i, or the text color for 0xFFFF, as
// SkColor4f::FromColor has it.
func (cv *colrCanvas) color(i uint16) [4]float32 {
	c := [4]uint8{0, 0, 0, 255}
	switch {
	case i == 0xffff:
		c = cv.fg
	case int(i) < len(cv.pal):
		c = cv.pal[i]
	}
	return [4]float32{float32(c[0]) * (1.0 / 255), float32(c[1]) * (1.0 / 255), float32(c[2]) * (1.0 / 255), float32(c[3]) * (1.0 / 255)}
}

// setColor is SkPaint::setColor(SkColor4f) with no shader: c, its alpha
// pinned, for the legacy blitters, or nothing if it rounds transparent.
func (cv *colrCanvas) setColor(c [4]float32) {
	b := func(v float32) uint8 { return uint8(max32(0, min32(mul(v, 255)+0.5, 255))) }
	a := max32(0, min32(c[3], 1))
	p := [4]uint8{b(c[0]), b(c[1]), b(c[2]), b(a)}
	if p[3] == 0 {
		cv.ink = inkNone
		return
	}
	if p[3] != 255 {
		for k := range 3 {
			p[k] = mulDiv255(p[k], uint32(p[3]))
		}
	}
	cv.ink, cv.inkC = inkColor, p
}

// colorShader is SkShaders::Color(c) on a black paint, which the raster
// pipeline draws as a uniform color, Src if opaque; false if c is not
// finite, which makes no shader.
func (cv *colrCanvas) colorShader(c [4]float32) bool {
	for _, v := range c {
		if !isFinite(v) {
			return false
		}
	}
	a := max32(0, min32(c[3], 1))
	p := [4]float32{hClamp01(mul(c[0], a)), hClamp01(mul(c[1], a)), hClamp01(mul(c[2], a)), a}
	pp := &cv.pipe
	pp.kind, pp.highp, pp.mode = srcUniform, false, colrSrcOver
	for k := range p {
		pp.u[k] = uint16(int32(mul(p[k], 255) + 0.5))
	}
	if a == 1 {
		pp.mode = colrSrc
	}
	cv.ink = inkPipe
	return true
}

// skLength is SkPoint::Length.
func skLength(dx, dy float32) float32 {
	if m := mul(dx, dx) + mul(dy, dy); isFinite(m) {
		return sqrt32(m)
	}
	return float32(math.Sqrt(float64(float64(dx)*float64(dx)) + float64(float64(dy)*float64(dy))))
}

func postScale(m kern.SkMatrix, sx, sy float32) kern.SkMatrix {
	if sx == 1 && sy == 1 {
		return m
	}
	return kern.SkConcat(kern.SkMatrix{sx, 0, 0, 0, sy, 0}, m)
}

func invertible(m *kern.SkMatrix) bool {
	_, ok := kern.SkInvert(*m)
	return ok
}

// gradDegenerate is SkGradientBaseShader's kDegenerateThreshold.
const gradDegenerate = 1.0 / (1 << 15)

// makeLinear is SkGradientShader::MakeLinear from (pts[0], pts[1]) to
// (pts[2], pts[3]); false if it makes no shader.
func (cv *colrCanvas) makeLinear(pts [4]float32, cols [][4]float32, pos []float32, tile uint8, local *kern.SkMatrix) bool {
	dx, dy := pts[2]-pts[0], pts[3]-pts[1]
	l := skLength(dx, dy)
	if !isFinite(l) || len(cols) == 0 {
		return false
	}
	if len(cols) == 1 {
		return cv.colorShader(cols[0])
	}
	if local != nil && !invertible(local) {
		return false
	}
	if abs32(l) <= gradDegenerate {
		return cv.degenerate(cols, pos, tile)
	}
	var inv float32
	if l != 0 {
		inv = 1 / l
	}
	sin, cos := -mul(dy, inv), mul(dx, inv)
	px, py := pts[0], pts[1]
	k := 1 - cos
	m := kern.SkMatrix{cos, -sin, mul(sin, py) + mul(k, px), sin, cos, mul(-sin, px) + mul(k, py)}
	m[2] += -px
	m[5] += -py
	m = postScale(m, inv, inv)
	cv.grad.shape = gradLinear
	return cv.gradShader(m, cols, pos, tile, local, false)
}

// makeRadial is SkGradientShader::MakeRadial.
func (cv *colrCanvas) makeRadial(cx, cy, r float32, cols [][4]float32, pos []float32, tile uint8, local *kern.SkMatrix) bool {
	if r < 0 || len(cols) == 0 {
		return false
	}
	if len(cols) == 1 {
		return cv.colorShader(cols[0])
	}
	if local != nil && !invertible(local) {
		return false
	}
	if abs32(r) <= gradDegenerate {
		return cv.degenerate(cols, pos, tile)
	}
	inv := 1 / r
	m := postScale(kern.SkMatrix{1, 0, -cx, 0, 1, -cy}, inv, inv)
	cv.grad.shape = gradRadial
	return cv.gradShader(m, cols, pos, tile, local, false)
}

// makeConical is SkGradientShader::MakeTwoPointConical.
func (cv *colrCanvas) makeConical(c0 [2]float32, r0 float32, c1 [2]float32, r1 float32, cols [][4]float32, pos []float32, tile uint8, local *kern.SkMatrix) bool {
	if r0 < 0 || r1 < 0 || len(cols) == 0 {
		return false
	}
	if abs32(skLength(c0[0]-c1[0], c0[1]-c1[1])) <= gradDegenerate {
		if abs32(r0-r1) <= gradDegenerate {
			if tile == tileClamp && r1 > gradDegenerate {
				re := [3][4]float32{cols[0], cols[0], cols[len(cols)-1]}
				rp := [3]float32{0, 1, 1}
				return cv.makeRadial(c0[0], c0[1], r1, re[:], rp[:], tile, local)
			}
			return cv.degenerate(cols, pos, tile)
		} else if abs32(r0) <= gradDegenerate {
			return cv.makeRadial(c0[0], c0[1], r1, cols, pos, tile, local)
		}
	}
	if local != nil && !invertible(local) {
		return false
	}
	if len(cols) == 1 {
		two := [2][4]float32{cols[0], cols[0]}
		cols, pos = two[:], nil
	}
	g := &cv.grad
	const near = 1.0 / (1 << 12)
	var m kern.SkMatrix
	if abs32(skLength(c0[0]-c1[0], c0[1]-c1[1])) <= near {
		mx := max32(r0, r1)
		if abs32(mx) <= near || abs32(r0-r1) <= near {
			return false
		}
		s := 1 / mx
		m = postScale(kern.SkMatrix{1, 0, -c1[0], 0, 1, -c1[1]}, s, s)
		dr := r1 - r0
		g.shape, g.k, g.b = gradConicRadial, mx/dr, -r0/dr
	} else {
		var ok bool
		m, ok = polyToPoly2(c0, c1)
		if !ok {
			return false
		}
		if abs32(r1-r0) <= near {
			d := skLength(c1[0]-c0[0], c1[1]-c0[1])
			s := r0 / d
			g.shape, g.p0 = gradStrip, mul(s, s)
		} else {
			d := skLength(c0[0]-c1[0], c0[1]-c1[1])
			if !g.setFocal(r0/d, r1/d, &m) {
				return false
			}
			g.shape = gradFocal
		}
	}
	return cv.gradShader(m, cols, pos, tile, local, true)
}

// polyToPoly2 is SkMatrix::PolyToPoly mapping a to (0, 0) and b to (1, 0).
func polyToPoly2(a, b [2]float32) (kern.SkMatrix, bool) {
	src := kern.SkMatrix{b[1] - a[1], b[0] - a[0], a[0], a[0] - b[0], b[1] - a[1], a[1]}
	inv, ok := kern.SkInvert(src)
	if !ok {
		return kern.SkMatrix{}, false
	}
	return kern.SkConcat(kern.SkMatrix{0, 1, 0, -1, 0, 0}, inv), true
}

// setFocal is SkConicalGradient::FocalData::set for radii r0, r1 over
// the centers' distance, onto m, and the stages it picks.
func (g *colrGrad) setFocal(r0, r1 float32, m *kern.SkMatrix) bool {
	const near = 1.0 / (1 << 12)
	swapped := false
	f := r0 / (r0 - r1)
	if abs32(f-1) <= near {
		m[2] += -1
		*m = postScale(*m, -1, 1)
		r0, r1 = r1, r0
		f, swapped = 0, true
	}
	fm, ok := polyToPoly2([2]float32{f, 0}, [2]float32{1, 0})
	if !ok {
		return false
	}
	if fm.Kind() != 0 {
		*m = kern.SkConcat(fm, *m)
	}
	R1 := r1 / abs32(1-f)
	onCircle := abs32(1-R1) <= near
	if onCircle {
		*m = postScale(*m, 0.5, 0.5)
	} else {
		q := mul(R1, R1) - 1
		*m = postScale(*m, R1/q, 1/sqrt32(abs32(q)))
	}
	*m = postScale(*m, abs32(1-f), abs32(1-f))
	wellBehaved := !onCircle && R1 > 1
	switch {
	case onCircle:
		g.focal = focalOnCircle
	case wellBehaved:
		g.focal = focalWellBehaved
	case swapped || 1-f < 0:
		g.focal = focalSmaller
	default:
		g.focal = focalGreater
	}
	g.p0, g.p1 = 1/R1, f
	g.mask, g.negate, g.comp, g.unswp = !wellBehaved, 1-f < 0, abs32(f) > near, swapped
	return true
}

// makeSweep is SkGradientShader::MakeSweep from start to end degrees.
func (cv *colrCanvas) makeSweep(cx, cy float32, cols [][4]float32, pos []float32, tile uint8, start, end float32, local *kern.SkMatrix) bool {
	if len(cols) == 0 {
		return false
	}
	if len(cols) == 1 {
		return cv.colorShader(cols[0])
	}
	if !isFinite(start) || !isFinite(end) || start > end {
		return false
	}
	if local != nil && !invertible(local) {
		return false
	}
	if abs32(start-end) <= gradDegenerate {
		if tile == tileClamp && end > gradDegenerate {
			re := [3][4]float32{cols[0], cols[0], cols[len(cols)-1]}
			rp := [3]float32{0, 1, 1}
			return cv.makeSweep(cx, cy, re[:], rp[:], tile, 0, end, local)
		}
		return cv.degenerate(cols, pos, tile)
	}
	if start <= 0 && end >= 360 {
		tile = tileClamp
	}
	t0, t1 := start/360, end/360
	g := &cv.grad
	g.shape, g.k = gradSweep, 1/(t1-t0)
	g.b = mul(g.k, -t0)
	return cv.gradShader(kern.SkMatrix{1, 0, -cx, 0, 1, -cy}, cols, pos, tile, local, false)
}

// degenerate is SkGradientBaseShader::MakeDegenerateGradient.
func (cv *colrCanvas) degenerate(cols [][4]float32, pos []float32, tile uint8) bool {
	if tile == tileClamp {
		return cv.colorShader(cols[len(cols)-1])
	}
	var blend [4]float32
	n := len(cols)
	for i := 0; i < n-1; i++ {
		c0, c1 := cols[i], cols[i+1]
		var w float32
		if pos != nil {
			p0 := max32(0, min32(pos[i], 1))
			p1 := max32(p0, min32(pos[i+1], 1))
			w = p1 - p0
			if i == 0 && p0 > 0 {
				for k := range blend {
					blend[k] += mul(p0, cols[0][k])
				}
			}
			if i == n-2 && p1 < 1 {
				for k := range blend {
					blend[k] += mul(1-p1, cols[n-1][k])
				}
			}
		} else {
			w = 1 / float32(n-1)
		}
		hw := mul(0.5, w)
		for k := range blend {
			blend[k] += mul(hw, c1[k]+c0[k])
		}
	}
	return cv.colorShader(blend)
}

// gradShader finishes cv.grad, whose shape is set, as the gradient
// shader's raster pipeline stages: the matrix from device pixels through
// local to the gradient's unit space (from pts), its stops, and the
// premul after for colors not all opaque; then makes it the ink.
func (cv *colrCanvas) gradShader(pts kern.SkMatrix, cols [][4]float32, pos []float32, tile uint8, local *kern.SkMatrix, conical bool) bool {
	ctm := cv.devM()
	if local != nil {
		ctm = kern.SkConcat(ctm, *local)
	}
	inv, ok := kern.SkInvert(ctm)
	if !ok {
		cv.ink = inkNone
		return true
	}
	g := &cv.grad
	g.m = kern.SkConcat(pts, inv)
	opaque := true
	for _, c := range cols {
		if c[3] != 1 {
			opaque = false
		}
	}
	if pos == nil {
		cv.sp = cv.sp[:0]
		for i := range cols {
			cv.sp = append(cv.sp, float32(i)/float32(len(cols)-1))
		}
		pos = cv.sp
	}
	if cap(cv.sc) < len(cols)+2 {
		cv.sc = make([][4]float32, len(cols)+2)
	}
	if cap(cv.sps) < len(cols)+2 {
		cv.sps = make([]float32, len(cols)+2)
	}
	g.setStops(cols, pos, tile, cv.sc[:len(cols)+2], cv.sps[:len(cols)+2])
	g.premul = !opaque
	p := &cv.pipe
	p.kind, p.g, p.mode = srcGrad, g, colrSrcOver
	if opaque && !conical {
		p.mode = colrSrc
	}
	p.highp = g.shape == gradStrip || g.shape == gradFocal
	cv.ink = inkPipe
	return true
}

// radialInk is configure_radial_paint after its one-stop case: the
// negative radii resolved as Skia resolves them, then the two-point
// conical gradient. done is set where it leaves a color that draws
// nothing.
func (cv *colrCanvas) radialInk(b *colrBrush, local *kern.SkMatrix) (ok, done bool) {
	start, end := [2]float32{b.p[0], -b.p[1]}, [2]float32{b.p[3], -b.p[4]}
	r0, r1 := b.p[2], b.p[5]
	cols, stops := cv.cols, cv.stops
	tile := b.extend
	if r0 < 0 || r1 < 0 {
		if r0 == r1 && r0 < 0 {
			cv.setColor([4]float32{})
			return true, true
		}
		if tile == tileClamp {
			se := [2]float32{end[0] - start[0], end[1] - start[1]}
			rd := r1 - r0
			var z float32
			atEnd := false
			if r0 < 0 {
				z = -r0 / (r1 - r0)
				r0 = 0
				d := [2]float32{mul(end[0]-start[0], z), mul(end[1]-start[1], z)}
				start = [2]float32{start[0] + d[0], start[1] + d[1]}
			}
			if r1 < 0 {
				atEnd = true
				z = -r0 / (r1 - r0)
				r1 = 0
				s := 1 - z
				d := [2]float32{mul(end[0]-start[0], s), mul(end[1]-start[1], s)}
				end = [2]float32{end[0] - d[0], end[1] - d[1]}
			}
			switch {
			case !(r0 == 0 && r1 == 0):
				cols, stops = cv.truncate(z, cols, stops, atEnd)
			case rd > 0:
				end = [2]float32{start[0] + se[0], start[1] + se[1]}
				r1 = rd
				cols, stops = cols[len(cols)-1:], stops[len(stops)-1:]
			default:
				start = [2]float32{start[0] - se[0], start[1] - se[1]}
				r0 = -rd
				cols, stops = cols[:1], stops[:1]
			}
		} else {
			se := [2]float32{end[0] - start[0], end[1] - start[1]}
			rd := r1 - r0
			fz := r0 / (r0 - r1)
			dir := float32(1)
			if 0 <= fz && fz <= 1 && rd < 0 {
				dir = -1
			}
			v := mul(fz, dir)
			var n int32
			if v > 0 {
				n = satInt(float32(math.Ceil(float64(v))))
			} else {
				n = satInt(floor32(v) - 1)
			}
			if tile == tileMirror && n%2 != 0 {
				if n < 0 {
					n--
				} else {
					n++
				}
			}
			f := float32(n)
			se = [2]float32{mul(se[0], f), mul(se[1], f)}
			r0 += mul(f, rd)
			r1 += mul(f, rd)
			start = [2]float32{start[0] + se[0], start[1] + se[1]}
			end = [2]float32{end[0] + se[0], end[1] + se[1]}
		}
	}
	return cv.makeConical(start, r0, end, r1, cols, stops, tile, local), false
}

// truncate is truncateToStopInterpolating: the stops cut at z, from the
// start or, if atEnd, the end, with the color there put in their place.
func (cv *colrCanvas) truncate(z float32, cols [][4]float32, stops []float32, atEnd bool) ([][4]float32, []float32) {
	n := len(stops)
	if n <= 1 || z < stops[0] || stops[n-1] < z {
		return cols, stops
	}
	i := 0
	for i < n && (stops[i] < z || atEnd && stops[i] == z) {
		i++
	}
	i = min(max(i, 1), n-1)
	t := (z - stops[i-1]) / (stops[i] - stops[i-1])
	var c [4]float32
	switch {
	case t < 0:
		c = cols[i-1]
	case t > 1:
		c = cols[i]
	default:
		for k := range c {
			c[k] = cols[i-1][k] + mul(cols[i][k]-cols[i-1][k], t)
		}
	}
	cv.co2, cv.st2 = cv.co2[:0], cv.st2[:0]
	if atEnd {
		cv.co2 = append(append(cv.co2, cols[:i]...), c)
		cv.st2 = append(append(cv.st2, stops[:i]...), 1)
	} else {
		cv.co2 = append(append(cv.co2, c), cols[i:]...)
		cv.st2 = append(append(cv.st2, 0), stops[i:]...)
	}
	return cv.co2, cv.st2
}

// blitter is the blitter of the ink on the top device, nil for none.
func (cv *colrCanvas) blitter() scan.Blitter {
	d := cv.top()
	switch cv.ink {
	case inkColor:
		cv.cb.Reset(d.px, int(d.w), cv.inkC)
		return &cv.cb
	case inkPipe:
		cv.pipe.px, cv.pipe.stride = d.px, d.w
		return &cv.pipe
	}
	return nil
}

// drawPaint is SkCanvas::drawPaint: the ink over the clip.
func (cv *colrCanvas) drawPaint() {
	b := cv.blitter()
	k := &cv.top().clip
	if b == nil || k.empty() {
		return
	}
	r := k.r
	if k.aa == nil {
		b.BlitRect(r[0], r[1], r[2]-r[0], r[3]-r[1])
		return
	}
	cv.wrap = colrAAClip{k: k, inner: b}
	cv.wrap.BlitRect(r[0], r[1], r[2]-r[0], r[3]-r[1])
}

// drawPath is SkCanvas::drawPath, antialiased, of cv.path in local
// coordinates.
func (cv *colrCanvas) drawPath() {
	b := cv.blitter()
	d := cv.top()
	k := &d.clip
	if b == nil || k.empty() {
		return
	}
	p := &cv.path
	p.Transform(pathM(cv.devM()))
	f := &cv.c.filler
	clip := [4]int{int(k.r[0]), int(k.r[1]), int(k.r[2]), int(k.r[3])}
	if k.aa == nil {
		f.FillBlit(p, scan.NonZero, b, int(d.w), int(d.h), clip)
		return
	}
	cv.wrap = colrAAClip{k: k, inner: b}
	f.RLE = true
	f.FillBlit(p, scan.NonZero, &cv.wrap, int(d.w), int(d.h), clip)
	f.RLE = false
}

// drawLayer draws layer l back onto the top device with blend mode, as
// SkBitmapDevice::drawSpecial draws it: a sprite through a rectangular
// clip, else an image-shaded rectangle through the antialiased one.
func (cv *colrCanvas) drawLayer(l *colrDev, mode uint8) {
	d := cv.top()
	k := &d.clip
	if k.empty() {
		return
	}
	ix, iy := l.ox-d.ox, l.oy-d.oy
	r := isect(k.r, [4]int32{ix, iy, ix + l.w, iy + l.h})
	if r[2] <= r[0] || r[3] <= r[1] {
		return
	}
	p := &cv.pipe
	p.px, p.stride = d.px, d.w
	p.kind, p.img, p.iw, p.ix, p.iy = srcImage, l.px, l.w, ix, iy
	p.mode, p.highp = mode, colrHighpMode(mode)
	if k.aa == nil {
		switch mode {
		case colrSrcOver:
			for y := r[1]; y < r[3]; y++ {
				for x := r[0]; x < r[2]; x++ {
					s := l.px[4*((y-iy)*l.w+x-ix):]
					o := d.px[4*(y*d.w+x):]
					ia := 256 - uint32(s[3])
					for c := range 4 {
						o[c] = uint8(uint32(s[c]) + uint32(o[c])*ia>>8)
					}
				}
			}
		case colrSrc:
			for y := r[1]; y < r[3]; y++ {
				copy(d.px[4*(y*d.w+r[0]):4*(y*d.w+r[2])], l.px[4*((y-iy)*l.w+r[0]-ix):])
			}
		default:
			p.BlitRect(r[0], r[1], r[2]-r[0], r[3]-r[1])
		}
		return
	}
	if mode == colrClear {
		p.kind, p.u, p.mode, p.highp = srcUniform, [4]uint16{}, colrSrc, false
	}
	cv.wrap = colrAAClip{k: k, inner: p}
	w, h := r[2]-r[0], r[3]-r[1]
	switch {
	case w == 1:
		cv.wrap.BlitV(r[0], r[1], h, 255)
	case h == 1:
		cv.wrap.BlitAntiH(r[0], r[1], w, 255)
	default:
		cv.wrap.BlitRect(r[0], r[1], w, h)
	}
}

// colrAAClip is SkAAClipBlitter: blits through antialiased clip k, their
// coverage scaled by its, handed on to inner.
type colrAAClip struct {
	k     *colrClip
	inner scan.Blitter
	mask  []uint8
}

// runs hands inner the span of n pixels from (x, y) at coverage a scaled
// by the clip's, in runs of equal coverage.
func (w *colrAAClip) runs(x, y, n int32, a uint8) {
	for i := int32(0); i < n; {
		c := mulDiv255(a, uint32(w.k.at(x+i, y)))
		j := i + 1
		for j < n && mulDiv255(a, uint32(w.k.at(x+j, y))) == c {
			j++
		}
		w.inner.BlitAntiH(x+i, y, j-i, c)
		i = j
	}
}

func (w *colrAAClip) BlitH(x, y, n int32) {
	c := w.k.at(x, y)
	same := true
	for i := int32(1); i < n && same; i++ {
		same = w.k.at(x+i, y) == c
	}
	switch {
	case same && c == 0:
	case same && c == 255:
		w.inner.BlitH(x, y, n)
	default:
		w.runs(x, y, n, 255)
	}
}

func (w *colrAAClip) BlitAntiH(x, y, n int32, a uint8) { w.runs(x, y, n, a) }

func (w *colrAAClip) BlitV(x, y, h int32, a uint8) {
	for j := range h {
		if c := mulDiv255(a, uint32(w.k.at(x, y+j))); c != 0 {
			w.inner.BlitV(x, y+j, 1, c)
		}
	}
}

func (w *colrAAClip) BlitRect(x, y, wd, h int32) {
	for j := range h {
		w.BlitH(x, y+j, wd)
	}
}

func (w *colrAAClip) BlitAntiH2(x, y int32, a0, a1 uint8) {
	w.runs(x, y, 1, a0)
	w.runs(x+1, y, 1, a1)
}

func (w *colrAAClip) BlitMask(x, y int32, m []uint8) {
	w.mask = append(w.mask[:0], m...)
	for i, a := range w.mask {
		w.mask[i] = mulDiv255(a, uint32(w.k.at(x+int32(i), y)))
	}
	w.inner.BlitMask(x, y, w.mask)
}

// colrBounds is Skia's BoundsPainter under the bridge's bounds mode: the
// bounds of the clips the paint graph sets at its top level, under its
// transforms, from matrix stack[0].
type colrBounds struct {
	cv    *colrCanvas
	stack []kern.SkMatrix
	level int
	b     [4]float32
}

func (p *colrBounds) reset(cv *colrCanvas, m kern.SkMatrix) {
	p.cv, p.stack, p.level, p.b = cv, append(p.stack[:0], m), 0, [4]float32{}
}

func (p *colrBounds) top() kern.SkMatrix { return p.stack[len(p.stack)-1] }

// join is SkRect::join.
func (p *colrBounds) join(r [4]float32) {
	if !(r[0] < r[2] && r[1] < r[3]) {
		return
	}
	if !(p.b[0] < p.b[2] && p.b[1] < p.b[3]) {
		p.b = r
		return
	}
	p.b = [4]float32{min32(p.b[0], r[0]), min32(p.b[1], r[1]), max32(p.b[2], r[2]), max32(p.b[3], r[3])}
}

func (p *colrBounds) pushTransform(t colrXform) {
	if p.level == 0 {
		p.stack = append(p.stack, kern.SkConcat(p.top(), skMatrixOf(t)))
	}
}

func (p *colrBounds) popTransform() {
	if p.level == 0 && len(p.stack) > 1 {
		p.stack = p.stack[:len(p.stack)-1]
	}
}

func (p *colrBounds) pushClipGlyph(g uint16) {
	if p.level == 0 && p.cv.glyphPath(g) {
		path := &p.cv.path
		path.Transform(pathM(p.top()))
		if len(path.Points) > 0 {
			r := [4]float32{float32(math.Inf(1)), float32(math.Inf(1)), float32(math.Inf(-1)), float32(math.Inf(-1))}
			finite := true
			for _, q := range path.Points {
				finite = finite && isFinite(q.X) && isFinite(q.Y)
				r = [4]float32{min(r[0], q.X), min(r[1], q.Y), max(r[2], q.X), max(r[3], q.Y)}
			}
			if finite {
				p.join(r)
			}
		}
	}
	p.level++
}

func (p *colrBounds) pushClipBox(b [4]float32) {
	if p.level == 0 {
		p.join(mapRect(p.top(), [4]float32{b[0], -b[1], b[2], -b[3]}))
	}
	p.level++
}

func (p *colrBounds) popClip() { p.level-- }

func (p *colrBounds) fill(*colrBrush) {}

func (p *colrBounds) fillGlyph(g uint16, _ *colrXform, _ *colrBrush) {
	p.pushClipGlyph(g)
	p.popClip()
}

func (p *colrBounds) pushLayer(uint8) {}
func (p *colrBounds) popLayer()       {}

// colrUses is a painter that notes what a paint graph paints with: the
// text color, and the palette at all.
type colrUses struct{ fg, pal bool }

func (u *colrUses) brush(b *colrBrush) {
	if b.kind == brushSolid {
		u.fg = u.fg || b.idx == 0xffff
		u.pal = u.pal || b.idx != 0xffff
		return
	}
	for _, s := range b.stops {
		u.fg = u.fg || s.idx == 0xffff
		u.pal = u.pal || s.idx != 0xffff
	}
}

func (u *colrUses) pushTransform(colrXform)                        {}
func (u *colrUses) popTransform()                                  {}
func (u *colrUses) pushClipGlyph(uint16)                           {}
func (u *colrUses) pushClipBox([4]float32)                         {}
func (u *colrUses) popClip()                                       {}
func (u *colrUses) fill(b *colrBrush)                              { u.brush(b) }
func (u *colrUses) fillGlyph(_ uint16, _ *colrXform, b *colrBrush) { u.brush(b) }
func (u *colrUses) pushLayer(uint8)                                {}
func (u *colrUses) popLayer()                                      {}

// renderCOLRv1 draws glyph g's version 1 paint graph at size px, its pen
// dx right of a whole pixel, into premultiplied RGBA, as Skia's
// Fontations scaler draws it: bounded by its clip box, else by the clips
// its graph sets, then painted on a canvas scaled from font units, in
// text color fg and palette pal. ok is false if g has no paint graph.
func (c *Cache) renderCOLRv1(f *Font, g uint16, px, dx float32, fg [4]uint8, pal [][4]uint8) (Glyph, bool) {
	if !f.hasCOLRv1(g) {
		return Glyph{}, false
	}
	if f.UnitsPerEm <= 0 {
		return Glyph{}, true
	}
	c.scratch.Reset()
	c.images.Reset()
	cv := &c.colrCv
	cv.c, cv.f = c, f
	k := px * (1 / f.UnitsPerEm)
	var b [4]float32
	if box, ok := f.colrClipBox(g); ok {
		s := px / f.UnitsPerEm
		b = [4]float32{mul(box[0], s), -mul(box[3], s), mul(box[2], s), -mul(box[1], s)}
	} else {
		bp := &c.colrB
		bp.reset(cv, kern.SkMatrix{k, 0, 0, 0, k, 0})
		if _, ok := f.paintCOLRv1(g, bp); !ok {
			return Glyph{}, true
		}
		b = bp.b
	}
	b[0], b[2] = b[0]+dx, b[2]+dx
	if !(b[0] < b[2] && b[1] < b[3]) || !(b[0] >= math.MinInt16 && b[1] >= math.MinInt16 && b[2] <= math.MaxInt16 && b[3] <= math.MaxInt16) {
		return Glyph{}, true
	}
	r := roundOut(b)
	w, h := int(r[2]-r[0]), int(r[3]-r[1])
	if w <= 0 || h <= 0 || w > maxGlyphSide || h > maxGlyphSide || w*h > maxGlyphArea/4 {
		return Glyph{}, true
	}
	ref := c.arena.Alloc(uint32(4*w*h), 16)
	out := c.mem.Slice(ref, uint32(4*w*h))
	cv.begin(c, f, out, int32(w), int32(h), r[0], r[1], k, fg, pal)
	cv.m[2] += dx
	f.paintCOLRv1(g, cv)
	cv.end()
	return Glyph{Mask: ref, W: int16(w), H: int16(h), Left: int16(r[0]), Top: int16(r[1]), Color: true}, true
}

// Uses of the text color and the palette by a color glyph.
const (
	usesFG = 1 << iota
	usesPalette
)

// colrUses is what glyph g of f paints with: usesFG if a layer or stop
// takes the text color, usesPalette if one takes a palette entry.
func (f *Font) colrUses(g uint16) uint8 {
	var u colrUses
	if f.hasCOLRv1(g) {
		f.paintCOLRv1(g, &u)
	} else {
		layers := f.colrLayers(g)
		for i := 0; i+4 <= len(layers); i += 4 {
			idx := uint16(u16(layers, i+2))
			u.fg = u.fg || idx == 0xffff
			u.pal = u.pal || idx != 0xffff
		}
	}
	var r uint8
	if u.fg {
		r |= usesFG
	}
	if u.pal {
		r |= usesPalette
	}
	return r
}
