package layout

import (
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/scan"
)

// dashSide is a dashed or dotted border side drawn in a transformed box as
// commands [lo, hi), the first like first: Blink strokes its dashes along
// its middle, each [a, b) along it from dashPts[d0:d1] in threes, the
// third 1 for a rectangle Blink fills without antialiasing, across the
// rectangle (x, y) w×h, through clip's polygons. If dots, the dashes are
// of no length, with round caps, a dot across the side at each.
type dashSide struct {
	lo, hi     uint32
	first      Cmd
	d0, d1     uint32
	horizontal bool
	dots       bool
	x, y, w, h int32
	clip       borderClip
}

// dashSide starts recording into ds the side drawn next, horizontal or
// not, across (x, y) w×h, if a transform may stroke it again, and
// returns ds, or nil.
func (e *engine) dashSide(ds *dashSide, horizontal bool, x, y, w, h int32) *dashSide {
	if e.xformRec == 0 || e.dry || e.bclip.w != 0 && e.bclip.n == 0 {
		return nil
	}
	if e.dashPts.Cap() == 0 {
		e.dashPts = pagemem.NewVec[float32](e.frame, 64)
		e.dashSides = pagemem.NewVec[dashSide](e.frame, 8)
	}
	*ds = dashSide{lo: uint32(e.list.Cmds.Len()), d0: uint32(e.dashPts.Len()), horizontal: horizontal, x: x, y: y, w: w, h: h, clip: e.bclip}
	return ds
}

// endDashSide keeps side ds, if it drew anything, dropping those a
// layout measuring boxes drew and took back.
func (e *engine) endDashSide(ds *dashSide) {
	if ds == nil {
		return
	}
	ds.hi, ds.d1 = uint32(e.list.Cmds.Len()), uint32(e.dashPts.Len())
	n := e.dashSides.Len()
	for n > 0 && e.dashSides.At(n-1).lo >= ds.lo {
		n--
	}
	e.dashSides.Truncate(n)
	if ds.hi == ds.lo || ds.d1 == ds.d0 {
		return
	}
	ds.first = *e.list.Cmds.At(int(ds.lo))
	e.dashSides.Push(*ds)
}

// dashSideAt is the dashed side whose commands in src start at i, if
// there is one.
func (e *engine) dashSideAt(src []Cmd, i uint32) *dashSide {
	ds := e.dashSides.Slice()
	lo, hi := 0, len(ds)
	for lo < hi {
		k := (lo + hi) / 2
		if ds[k].lo < i {
			lo = k + 1
		} else {
			hi = k
		}
	}
	if lo == len(ds) || ds[lo].lo != i {
		return nil
	}
	d := &ds[lo]
	if c := &src[i]; int(d.hi) > len(src) || c.Kind != d.first.Kind || c.Color != d.first.Color || c.Mask != d.first.Mask {
		return nil
	}
	return d
}

// lowerDashes strokes dashed side ds under m as Chrome does, into its
// first command, emptying the others: its dashes as one path, filled,
// through the polygons of its clip.
func (e *engine) lowerDashes(src []Cmd, ds *dashSide, m *[6]float32, frame *pagemem.Arena) {
	c := &src[ds.lo]
	for k := ds.lo + 1; k < ds.hi; k++ {
		src[k].W, src[k].H = 0, 0
	}
	rs := e.rast()
	p := &rs.path
	pts := e.dashPts.Slice()[ds.d0:ds.d1]
	dashes := func(rects float32) {
		p.Reset()
		if ds.dots {
			if rects == 0 {
				e.dotsUnder(p, ds, pts, m)
			}
			return
		}
		for k := 0; k+2 < len(pts); k += 3 {
			if pts[k+2] != rects {
				continue
			}
			r := [4]float32{pts[k], float32(ds.y), pts[k+1], float32(ds.y + ds.h)}
			if !ds.horizontal {
				r = [4]float32{float32(ds.x), pts[k], float32(ds.x + ds.w), pts[k+1]}
			}
			for j, v := range [4][2]float32{{r[0], r[1]}, {r[2], r[1]}, {r[2], r[3]}, {r[0], r[3]}} {
				x, y := xmap(m, v[0], v[1])
				if j == 0 {
					p.MoveTo(x, y)
				} else {
					p.LineTo(x, y)
				}
			}
			p.Close()
		}
	}
	// The pixels of all the dashes, rectangles too.
	dashes(1)
	rects := len(p.Points) > 0
	rx0, ry0, rw, rh := pathPixels(p)
	dashes(0)
	n := len(p.Points)
	x0, y0, w, h := pathPixels(p)
	switch {
	case rects && n == 0:
		x0, y0, w, h = rx0, ry0, rw, rh
	case rects:
		x1, y1 := max(x0+w, rx0+rw), max(y0+h, ry0+rh)
		x0, y0 = min(x0, rx0), min(y0, ry0)
		w, h = x1-x0, y1-y0
	}
	if w <= 0 || h <= 0 || int64(w)*int64(h) > maxLowered {
		c.W, c.H = 0, 0
		return
	}
	if ds.dots && ds.clip.n > 0 && !rects {
		e.lowerClippedDots(c, ds, m, x0, y0, w, h, frame)
		return
	}
	points := !ds.dots && m[1] == 0 && m[2] == 0 && dashPoints(pts)
	two := ds.clip.n == 0 && !rects && !points
	ref := e.lowerMask(w, h, two, frame)
	switch {
	case points:
		// Skia draws dashes as long as their gaps, whole pixels, each as
		// a rectangle, which the matrix keeps upright.
		mask := e.mem.Slice(ref, uint32(w*h))
		for k := 0; k < n; k += 4 {
			q := p.Points[k : k+4]
			antiFillRect(mask, w, x0, y0, min(q[0].X, q[2].X), min(q[0].Y, q[2].Y), max(q[0].X, q[2].X), max(q[0].Y, q[2].Y))
		}
	case n > 0:
		e.fillMarked(p, scan.NonZero, ref, w, h, x0, y0, two)
	}
	c.Kind, c.X, c.Y, c.W, c.H, c.Mask = CmdMask, x0, y0, w, h, ref
	if two {
		c.Kind = CmdMaskTwo
		return
	}
	cov := e.mem.Slice(ref, uint32(w*h))
	size := int(w * h)
	if cap(rs.over) < size {
		rs.over = make([]byte, size)
	}
	buf := rs.over[:size]
	if rects {
		clear(buf)
		dashes(1)
		for j := range p.Points {
			p.Points[j].X -= float32(x0)
			p.Points[j].Y -= float32(y0)
		}
		rs.fill.FillAliased(p, scan.NonZero, buf, int(w), int(h), int(w))
		for j := range cov {
			cov[j] = byte(uint32(cov[j]) + mulDiv255(uint32(buf[j]), 255-uint32(cov[j])))
		}
	}
	for k := range ds.clip.n {
		clear(buf)
		p.Reset()
		for j, v := range ds.clip.polys[k] {
			x, y := xmap(m, v[0], v[1])
			if j == 0 {
				p.MoveTo(x-float32(x0), y-float32(y0))
			} else {
				p.LineTo(x-float32(x0), y-float32(y0))
			}
		}
		p.Close()
		if ds.clip.aa[k] {
			e.fillMask(p, scan.NonZero, buf, w, h, x0, y0)
		} else {
			rs.fill.FillAliased(p, scan.NonZero, buf, int(w), int(h), int(w))
		}
		for j := range cov {
			cov[j] = byte(mulDiv255(uint32(cov[j]), uint32(buf[j])))
		}
	}
}

// lowerClippedDots fills the dots of side ds, in the path e.rast().path
// over x0, y0, w, h, through its clip's polygons under m as Skia fills a
// path through a clip: its edges cut at the clip's bounds, in runs if the
// clip is antialiased, the coverages multiplied.
func (e *engine) lowerClippedDots(c *Cmd, ds *dashSide, m *[6]float32, x0, y0, w, h int32, frame *pagemem.Arena) {
	rs := e.rast()
	p, out := &rs.path, &rs.strokeOut
	out.Verbs = append(out.Verbs[:0], p.Verbs...)
	out.Weights = append(out.Weights[:0], p.Weights...)
	out.Points = append(out.Points[:0], p.Points...)
	n := uint32(w * h)
	mark := e.scratch.Mark()
	defer e.scratch.Release(mark)
	reg := e.scratch.Memory().Slice(e.scratch.Alloc(n, 16), n)
	buf := e.scratch.Memory().Slice(e.scratch.Alloc(n, 16), n)
	for j := range reg {
		reg[j] = 255
	}
	aa := false
	for k := range ds.clip.n {
		clear(buf)
		p.Reset()
		for j, v := range ds.clip.polys[k] {
			x, y := xmap(m, v[0], v[1])
			if j == 0 {
				p.MoveTo(x, y)
			} else {
				p.LineTo(x, y)
			}
		}
		p.Close()
		if ds.clip.aa[k] {
			aa = true
			rs.fill.RLE = true
			e.fillDevice(p, scan.NonZero, buf, w, h, x0, y0)
			rs.fill.RLE = false
		} else {
			p.ScaleTranslate(1, 1, -float32(x0), -float32(y0))
			rs.fill.FillAliased(p, scan.NonZero, buf, int(w), int(h), int(w))
		}
		for j := range reg {
			reg[j] = byte(mulDiv255(uint32(reg[j]), uint32(buf[j])))
		}
	}
	ref := e.lowerMask(w, h, false, frame)
	dst := e.mem.Slice(ref, n)
	rs.fill.RLE = aa
	rs.fill.FillMasked(out, scan.NonZero, dst, int(w), int(h), int(w), int(x0), int(y0), reg, int(w))
	rs.fill.RLE = false
	for j := range dst {
		dst[j] = byte(mulDiv255(uint32(dst[j]), uint32(reg[j])))
	}
	c.Kind, c.X, c.Y, c.W, c.H, c.Mask = CmdMask, x0, y0, w, h, ref
}

// dotsUnder adds to p the dots of side ds at pts under m, as Skia strokes
// a dash of no length with round caps: from the right of its center, two
// conics round each cap, mapped by the matrix as a path is.
func (e *engine) dotsUnder(p *scan.Path, ds *dashSide, pts []float32, m *[6]float32) {
	r := float32(ds.h) / 2
	if !ds.horizontal {
		r = float32(ds.w) / 2
	}
	for k := 0; k+2 < len(pts); k += 3 {
		cx, cy := pts[k], float32(ds.y)+r
		if !ds.horizontal {
			cx, cy = float32(ds.x)+r, pts[k]
		}
		p.MoveTo(cx+r, cy)
		for _, q := range [4][4]float32{{r, r, 0, r}, {-r, r, -r, 0}, {-r, -r, 0, -r}, {r, -r, r, 0}} {
			p.ConicTo(cx+q[0], cy+q[1], cx+q[2], cy+q[3], conicWeight)
		}
		p.Close()
	}
	p.Transform(*m)
}

// dashPoints reports whether the antialiased dashes of pts, in threes,
// are as long as the gaps between them, a whole number of pixels, which
// Skia's dash path effect draws as points.
func dashPoints(pts []float32) bool {
	d, prev := float32(-1), float32(-1)
	for k := 0; k+2 < len(pts); k += 3 {
		if pts[k+2] != 0 {
			continue
		}
		a, b := pts[k], pts[k+1]
		if d < 0 {
			d = b - a
			if d != float32(int32(d)) || d <= 0 {
				return false
			}
		} else if b-a != d || a-prev != d {
			return false
		}
		prev = b
	}
	return d > 0
}
