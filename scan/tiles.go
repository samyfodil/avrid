package scan

import "math"

// Grid is how Chrome cuts a layer into raster tiles (cc's TilingData):
// the layer W×H from canvas pixel (X, Y), in tiles TW×TH, 256 if 0, that
// overlap their neighbours by a pixel each side: tile i draws [(TW-2)i,
// (TW-2)i+TW) from the layer's corner and supplies the pixels of its
// core, [(TW-2)i+1, (TW-2)i+TW-1), the first from the corner and the
// last to the layer's end. A layer 0 long one way has as many tiles as it
// takes. Each tile draws a path clipped to its own rectangle, in its own
// pixels, and an edge clipped there is cut at a different point than one
// drawn whole, which changes its coverage. The zero Grid is the page's.
type Grid struct{ X, Y, W, H, TW, TH int }

// TileSize is the size of the tiles Chrome rasterizes a layer w×h in on
// the CPU: 256 pixels square, longer across a layer under 256 down or
// down one under 256 across, up to 512, and one tile over a layer under
// 512 both ways, each side cut to the layer's rounded up to 64.
func TileSize(w, h int) [2]int {
	const def, untiled, round = 256, 512, 64
	tw, th := def, def
	if w < def {
		th = untiled
	}
	if h < def {
		tw = untiled
	}
	if w < untiled && h < untiled {
		tw, th = untiled, untiled
	}
	if w < tw {
		tw = min((max(w, 1)+round-1)/round*round, tw)
	}
	if h < th {
		th = min((max(h, 1)+round-1)/round*round, th)
	}
	return [2]int{tw, th}
}

// span is a Grid along one axis: from o, n long, in tiles t long.
type span struct{ o, n, t int }

func (g *Grid) span(axis int) span {
	if axis == 0 {
		return span{g.X, g.W, tileLen(g.TW)}
	}
	return span{g.Y, g.H, tileLen(g.TH)}
}

func tileLen(t int) int {
	if t <= 2 {
		return 256
	}
	return t
}

// of is the tile whose core holds pixel v.
func (s span) of(v int) int {
	i := max(0, (v-s.o-1)/(s.t-2))
	if s.n > 0 {
		i = min(i, max(0, (s.n-3)/(s.t-2)))
	}
	return i
}

// start is where tile i's rectangle starts.
func (s span) start(i int) int { return s.o + i*(s.t-2) }

// core is where tile i's core starts, and end where it ends.
func (s span) core(i int) int {
	if i == 0 {
		return s.o
	}
	return s.o + i*(s.t-2) + 1
}

func (s span) end(i int) int {
	if s.n > 0 && i == s.of(s.o+s.n-1) {
		return math.MaxInt32
	}
	return s.core(i + 1)
}

// OneTile reports whether the w×h pixels from canvas pixel (x0, y0) lie
// in one tile's core, where FillTiles fills a path as Fill does.
func (g *Grid) OneTile(x0, y0, w, h int) bool {
	sx, sy := g.span(0), g.span(1)
	return sx.of(x0) == sx.of(x0+w-1) && sy.of(y0) == sy.of(y0+h-1)
}

// TileCut reports whether a tile's edge, where FillTiles clips a path,
// may lie strictly between canvas coordinates lo and hi along axis, lo at
// least the grid's start.
func (g *Grid) TileCut(axis, lo, hi int) bool {
	s := g.span(axis)
	in := s.t - 2
	for _, r := range [2]int{s.o, s.o + 2} {
		if lo-((lo-r)%in+in)%in+in < hi {
			return true
		}
	}
	return false
}

// TileOrigin is where the raster rectangle of the tile whose core holds
// pixel v along axis starts.
func (g *Grid) TileOrigin(axis, v int) int {
	s := g.span(axis)
	return s.start(s.of(v))
}

// TileRect is where the raster rectangle of the tile whose core holds
// pixel v along axis starts and ends.
func (g *Grid) TileRect(axis, v int) (int, int) {
	s := g.span(axis)
	lo := s.start(s.of(v))
	return lo, lo + s.t
}

// TileCoreEnd is where the core holding pixel v along axis ends.
func (g *Grid) TileCoreEnd(axis, v int) int {
	s := g.span(axis)
	return s.end(s.of(v))
}

// FillTiles is Fill into the zeroed buffer dst whose first pixel is the
// canvas pixel (x0, y0), as Chrome's tiles fill p, which is in canvas
// pixels less (x0, y0): each tile dst crosses fills the path clipped to
// the tile and supplies its core.
func (f *Filler) FillTiles(p *Path, rule FillRule, dst []byte, w, h, stride, x0, y0 int) {
	sx, sy := f.Grid.span(0), f.Grid.span(1)
	tx0, tx1 := sx.of(x0), sx.of(x0+w-1)
	ty0, ty1 := sy.of(y0), sy.of(y0+h-1)
	if tx0 == tx1 && ty0 == ty1 || w <= 0 || h <= 0 {
		f.Fill(p, rule, dst, w, h, stride)
		return
	}
	for ty := ty0; ty <= ty1; ty++ {
		for tx := tx0; tx <= tx1; tx++ {
			rx0, rx1 := max(sx.start(tx), x0), min(sx.start(tx)+sx.t, x0+w)
			ry0, ry1 := max(sy.start(ty), y0), min(sy.start(ty)+sy.t, y0+h)
			cx0, cx1 := max(sx.core(tx), x0), min(sx.end(tx), x0+w)
			cy0, cy1 := max(sy.core(ty), y0), min(sy.end(ty), y0+h)
			if rx1 <= rx0 || ry1 <= ry0 || cx1 <= cx0 || cy1 <= cy0 {
				continue
			}
			tw, th := rx1-rx0, ry1-ry0
			if cap(f.tile) < tw*th {
				f.tile = make([]byte, tw*th)
			}
			buf := f.tile[:tw*th]
			clear(buf)
			q := &f.tilePath
			q.Verbs = append(q.Verbs[:0], p.Verbs...)
			q.Weights = append(q.Weights[:0], p.Weights...)
			q.Points = append(q.Points[:0], p.Points...)
			q.ScaleTranslate(1, 1, float32(x0-rx0), float32(y0-ry0))
			f.Fill(q, rule, buf, tw, th, tw)
			for y := cy0; y < cy1; y++ {
				copy(dst[(y-y0)*stride+cx0-x0:(y-y0)*stride+cx1-x0], buf[(y-ry0)*tw+cx0-rx0:])
			}
		}
	}
}

// FillDevice is FillTiles for p in canvas pixels, which each tile fills
// in its own pixels, within the whole tile, as Chrome's tiles map a path
// to theirs: the float arithmetic of the path's curves, and so its
// coverage, depends on where it is, and on where the clip cuts it.
func (f *Filler) FillDevice(p *Path, rule FillRule, dst []byte, w, h, stride, x0, y0 int) {
	f.FillClipped(p, rule, dst, w, h, stride, x0, y0, [4]int{math.MinInt32, math.MinInt32, math.MaxInt32, math.MaxInt32})
}

// FillClipped is FillDevice with the tiles' clip cut to clip, x0, y0, x1,
// y1 in canvas pixels.
func (f *Filler) FillClipped(p *Path, rule FillRule, dst []byte, w, h, stride, x0, y0 int, clip [4]int) {
	if w <= 0 || h <= 0 {
		return
	}
	f.cut = clip
	sx, sy := f.Grid.span(0), f.Grid.span(1)
	tx0, tx1 := sx.of(x0), sx.of(x0+w-1)
	ty0, ty1 := sy.of(y0), sy.of(y0+h-1)
	if tx0 == tx1 && ty0 == ty1 {
		f.fillAt(p, rule, dst, w, h, stride, x0, y0, tx0, ty0)
		return
	}
	for ty := ty0; ty <= ty1; ty++ {
		for tx := tx0; tx <= tx1; tx++ {
			rx0, rx1 := max(sx.start(tx), x0), min(sx.start(tx)+sx.t, x0+w)
			ry0, ry1 := max(sy.start(ty), y0), min(sy.start(ty)+sy.t, y0+h)
			cx0, cx1 := max(sx.core(tx), x0), min(sx.end(tx), x0+w)
			cy0, cy1 := max(sy.core(ty), y0), min(sy.end(ty), y0+h)
			if rx1 <= rx0 || ry1 <= ry0 || cx1 <= cx0 || cy1 <= cy0 {
				continue
			}
			tw, th := rx1-rx0, ry1-ry0
			if cap(f.tile) < tw*th {
				f.tile = make([]byte, tw*th)
			}
			buf := f.tile[:tw*th]
			clear(buf)
			two, starts := f.two, f.starts
			if two != nil {
				if cap(f.tileTwo) < tw*th {
					f.tileTwo = make([]byte, tw*th)
				}
				f.two = f.tileTwo[:tw*th]
				clear(f.two)
			}
			if starts != nil {
				if cap(f.tileStarts) < tw*th {
					f.tileStarts = make([]byte, tw*th)
				}
				f.starts = f.tileStarts[:tw*th]
				clear(f.starts)
			}
			f.fillAt(p, rule, buf, tw, th, tw, rx0, ry0, tx, ty)
			for y := cy0; y < cy1; y++ {
				copy(dst[(y-y0)*stride+cx0-x0:(y-y0)*stride+cx1-x0], buf[(y-ry0)*tw+cx0-rx0:])
				if two != nil {
					copy(two[(y-y0)*stride+cx0-x0:(y-y0)*stride+cx1-x0], f.two[(y-ry0)*tw+cx0-rx0:])
				}
				if starts != nil {
					row := f.starts[(y-ry0)*tw : (y-ry0+1)*tw]
					d := starts[(y-y0)*stride+cx0-x0 : (y-y0)*stride+cx1-x0]
					copy(d, row[cx0-rx0:])
					if s := cx0 - rx0; d[0] == 0 && buf[(y-ry0)*tw+s] != 0 {
						for s > 0 && row[s] == 0 {
							s--
						}
						if row[s] != 0 {
							d[0] = byte(1 + cx0 - rx0 - s)
						}
					}
				}
			}
			f.two, f.starts = two, starts
		}
	}
}

// Mark has the fills and hairlines that follow, until Mark(nil), mark
// with 1 in two, laid out as their buffer and zeroed, each pixel only
// blitAntiH2 or blitAntiV2 blitted, which Skia's legacy blitters blend
// apart from the others.
func (f *Filler) Mark(two []byte) { f.two = two }

// Starts has the fills that follow, until Starts(nil), mark with 1 in
// starts, laid out as their buffer and zeroed, the first pixel of each
// run a blit covers, which a shader blitter shades from. The first pixel
// of a tile's core that a run from the tile's border covers is marked
// with 1 more than the run's distance to the left.
func (f *Filler) Starts(starts []byte) { f.starts = starts }

// Starting reports whether f marks runs' starts in a buffer Starts gave
// it.
func (f *Filler) Starting() bool { return f.starts != nil }

// Marking reports whether f marks a buffer Mark gave it.
func (f *Filler) Marking() bool { return f.two != nil }

// Marks is where f marks the pixels blitAntiH2 alone covered, if it does.
func (f *Filler) Marks() []byte { return f.two }

// FillMaskedAliased fills p without antialiasing, as Skia turns a path
// into a clip region: within the bounds of what the clip it cuts, mask,
// covers in each tile. mask, at stride mstride, has the pixels of dst.
func (f *Filler) FillMaskedAliased(p *Path, rule FillRule, dst []byte, w, h, stride, x0, y0 int, mask []byte, mstride int) {
	f.aliased = true
	defer func() { f.aliased = false }()
	f.FillMasked(p, rule, dst, w, h, stride, x0, y0, mask, mstride)
}

// FillMasked is FillDevice with each tile's clip cut to the bounds of
// what mask, a clip region at stride mstride with the pixels of dst,
// covers in the tile, as Skia cuts a path's edges to a complex clip's
// bounds.
func (f *Filler) FillMasked(p *Path, rule FillRule, dst []byte, w, h, stride, x0, y0 int, mask []byte, mstride int) {
	if w <= 0 || h <= 0 {
		return
	}
	sx, sy := f.Grid.span(0), f.Grid.span(1)
	tx0, tx1 := sx.of(x0), sx.of(x0+w-1)
	ty0, ty1 := sy.of(y0), sy.of(y0+h-1)
	if tx0 == tx1 && ty0 == ty1 {
		if c, ok := maskBounds(mask, mstride, 0, 0, w, h); ok {
			f.cut = [4]int{x0 + c[0], y0 + c[1], x0 + c[2], y0 + c[3]}
			f.fillAt(p, rule, dst, w, h, stride, x0, y0, tx0, ty0)
		}
		return
	}
	for ty := ty0; ty <= ty1; ty++ {
		for tx := tx0; tx <= tx1; tx++ {
			rx0, rx1 := max(sx.start(tx), x0), min(sx.start(tx)+sx.t, x0+w)
			ry0, ry1 := max(sy.start(ty), y0), min(sy.start(ty)+sy.t, y0+h)
			cx0, cx1 := max(sx.core(tx), x0), min(sx.end(tx), x0+w)
			cy0, cy1 := max(sy.core(ty), y0), min(sy.end(ty), y0+h)
			if rx1 <= rx0 || ry1 <= ry0 || cx1 <= cx0 || cy1 <= cy0 {
				continue
			}
			c, ok := maskBounds(mask, mstride, rx0-x0, ry0-y0, rx1-x0, ry1-y0)
			if !ok {
				continue
			}
			f.cut = [4]int{x0 + c[0], y0 + c[1], x0 + c[2], y0 + c[3]}
			tw, th := rx1-rx0, ry1-ry0
			if cap(f.tile) < tw*th {
				f.tile = make([]byte, tw*th)
			}
			buf := f.tile[:tw*th]
			clear(buf)
			f.fillAt(p, rule, buf, tw, th, tw, rx0, ry0, tx, ty)
			for y := cy0; y < cy1; y++ {
				copy(dst[(y-y0)*stride+cx0-x0:(y-y0)*stride+cx1-x0], buf[(y-ry0)*tw+cx0-rx0:])
			}
		}
	}
}

// maskBounds is the bounds of the pixels mask covers in [x0, x1)×[y0, y1).
func maskBounds(mask []byte, stride, x0, y0, x1, y1 int) ([4]int, bool) {
	b := [4]int{x1, y1, x0, y0}
	for y := y0; y < y1; y++ {
		row := mask[y*stride:]
		for x := x0; x < x1; x++ {
			if row[x] != 0 {
				b = [4]int{min(b[0], x), min(b[1], y), max(b[2], x+1), max(b[3], y+1)}
			}
		}
	}
	return b, b[0] < b[2]
}

// FillWindow fills p into dst, whose first pixel is (x0, y0) in p's
// pixels, as a canvas holding all of p fills it: unclipped, as a layer
// draws what lies within it.
func (f *Filler) FillWindow(p *Path, rule FillRule, dst []byte, w, h, stride, x0, y0 int) {
	if bounds, ok := f.prepare(p, dst, w, h, stride); ok {
		r := roundOut(bounds)
		f.real.ox, f.real.oy = int32(x0), int32(y0)
		f.clip = irect{r.l - 1, r.t - 1, r.r + 1, r.b + 1}
		f.antiFillPath(bounds, rule == EvenOdd)
	}
}

// fillAt fills p, in canvas pixels, into dst, whose first pixel is the
// canvas pixel (x0, y0), as tile (tx, ty) fills it within f.cut,
// antialiased unless f.aliased.
func (f *Filler) fillAt(p *Path, rule FillRule, dst []byte, w, h, stride, x0, y0, tx, ty int) {
	sx, sy := f.Grid.span(0), f.Grid.span(1)
	ox, oy := sx.start(tx), sy.start(ty)
	// The first tiles reach past the canvas's top, where a box is drawn
	// before it is placed.
	c := f.cut
	// A clip too far out for the edges' fixed point is none: the canvas's,
	// from the layer's corner.
	if c[0] < -1<<15 {
		c[0] = sx.o
	}
	cl := [4]int{c[0], c[1], min(c[2], ox+sx.t), min(c[3], oy+sy.t)}
	if tx > 0 {
		cl[0] = max(c[0], ox)
	}
	if ty > 0 {
		cl[1] = max(c[1], oy)
	}
	if l := f.Layer; l[2] > l[0] && l[3] > l[1] {
		ox, oy = max(ox, l[0]), max(oy, l[1])
		cl = [4]int{max(cl[0], l[0]), max(cl[1], l[1]), min(cl[2], l[2]), min(cl[3], l[3])}
	}
	if cl[2] <= cl[0] || cl[3] <= cl[1] || cl[2] <= x0 || cl[0] >= x0+w || cl[3] <= y0 || cl[1] >= y0+h {
		return
	}
	if ox != 0 || oy != 0 {
		q := &f.tilePath
		q.Verbs = append(q.Verbs[:0], p.Verbs...)
		q.Weights = append(q.Weights[:0], p.Weights...)
		q.Points = append(q.Points[:0], p.Points...)
		q.ScaleTranslate(1, 1, -float32(ox), -float32(oy))
		p = q
	}
	if bounds, ok := f.prepare(p, dst, w, h, stride); ok {
		f.real.ox, f.real.oy = int32(x0-ox), int32(y0-oy)
		top := int32(max(cl[1]-oy, math.MinInt32))
		f.clip = irect{int32(cl[0] - ox), top, int32(cl[2] - ox), int32(cl[3] - oy)}
		if f.aliased {
			f.fillPathBW(bounds, rule == EvenOdd)
		} else {
			f.antiFillPath(bounds, rule == EvenOdd)
		}
	}
}
