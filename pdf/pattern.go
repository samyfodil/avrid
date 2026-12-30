package pdf

import (
	"math"

	"github.com/samyfodil/avrid/canvas"
	"github.com/samyfodil/avrid/scan"
)

// deviceRect is the rectangle of device pixels path p, through m,
// covers within the clip's bounds.
func (r *renderer) deviceRect(p *canvas.Path, m canvas.Matrix) (x0, y0, w, h int) {
	cl := r.gs.clip
	lo, hi := [2]float64{math.Inf(1), math.Inf(1)}, [2]float64{math.Inf(-1), math.Inf(-1)}
	for _, q := range p.P.Points {
		x, y := m.Apply(float64(q.X), float64(q.Y))
		lo[0], lo[1], hi[0], hi[1] = min(lo[0], x), min(lo[1], y), max(hi[0], x), max(hi[1], y)
	}
	if lo[0] > hi[0] {
		return 0, 0, 0, 0
	}
	x0, y0 = max(int(max(math.Floor(lo[0]), -1<<30)), cl[0]), max(int(max(math.Floor(lo[1]), -1<<30)), cl[1])
	x1, y1 := min(int(min(math.Ceil(hi[0]), 1<<30))+1, cl[2]), min(int(min(math.Ceil(hi[1]), 1<<30))+1, cl[3])
	return x0, y0, max(x1-x0, 0), max(y1-y0, 0)
}

// fillPattern fills path p, through m, with the fill pattern (§8.7):
// the path clips the shading or the tiled cell.
func (r *renderer) fillPattern(p *canvas.Path, rule scan.FillRule, m canvas.Matrix) {
	x0, y0, w, h := r.deviceRect(p, m)
	if w == 0 || h == 0 {
		return
	}
	r.c.Save()
	defer r.c.Restore()
	r.setMatrix(m)
	r.c.Clip(p, rule)
	r.paintPattern(r.gs.fillPat, r.gs.fillCS, r.gs.fill, r.gs.fillA, x0, y0, w, h)
}

// stencilPattern paints the fill pattern where stencil mask pix, of w×h
// pixels over the unit square, paints (§8.9.6.2).
func (r *renderer) stencilPattern(dict Dict, pix []byte, w, h int) {
	r.layer(deviceBox(rect{0, 0, 1, 1}, r.mat()), nil, 1, r.gs.op, false, func() {
		var p canvas.Path
		p.Rect(0, 0, 1, 1)
		r.fillPattern(&p, scan.NonZero, r.mat())
		m := r.mat().Mul(canvas.Matrix{1, 0, 0, -1, 0, 1})
		r.setMatrix(m)
		r.c.SetOp(canvas.OpDestinationIn)
		r.c.SetSmoothing(smoothImage(dict, r.d, m, w, h))
		r.c.DrawImage(pix, w, h, 4*w, 0, 0, float64(w), float64(h), 0, 0, 1, 1)
		r.c.SetOp(canvas.OpSourceOver)
	})
}

// paintPattern paints pattern o over device rectangle x0, y0, w, h, under
// the clip. comps are the components of an uncolored pattern's color in
// cs's base color space.
func (r *renderer) paintPattern(o Object, cs *colorSpace, comps []float64, alpha float64, x0, y0, w, h int) {
	var dict Dict
	var stream *Stream
	switch v := r.d.resolve(o).(type) {
	case Dict:
		dict = v
	case *Stream:
		dict, stream = v.Dict, v
	default:
		return
	}
	pm := canvas.Identity
	if m := r.d.nums(dict["Matrix"]); len(m) == 6 {
		pm = canvas.Matrix{m[0], m[1], m[2], m[3], m[4], m[5]}
	}
	// Pattern space is mapped onto the default space of the content the
	// pattern is used in: the page's, or a form's.
	full := r.dev.Mul(r.base).Mul(pm)
	switch t, _ := num(r.d.resolve(dict["PatternType"])); t {
	case 2:
		if sh := r.d.loadShading(dict["Shading"]); sh != nil {
			r.paintShading(sh, full, x0, y0, w, h, alpha)
		}
	case 1:
		if stream != nil {
			r.paintTiling(stream, full, cs, comps, x0, y0, w, h)
		}
	}
}

// paintTiling paints tiling pattern s (§8.7.3) over device rectangle x0,
// y0, w×h as PDFium's CPDF_RenderTiling::Draw does: the cell's BBox is
// drawn once into a bitmap of its device size, rounded up, and that is
// put down unscaled at each step's position, rounded; a cell larger than
// the rectangle is drawn as vectors at each step instead. A colored
// pattern's cell is drawn with the object's alphas; an uncolored one is a
// mask of the fill color.
func (r *renderer) paintTiling(s *Stream, full canvas.Matrix, cs *colorSpace, comps []float64, x0, y0, w, h int) {
	if r.depth >= maxFormDepth || w <= 0 || h <= 0 {
		return
	}
	d := r.d
	bbox, ok := d.rectOf(s.Dict["BBox"])
	xs, _ := num(d.resolve(s.Dict["XStep"]))
	ys, _ := num(d.resolve(s.Dict["YStep"]))
	xs, ys = math.Abs(xs), math.Abs(ys)
	if !ok || xs == 0 || ys == 0 || math.IsNaN(xs) || math.IsNaN(ys) || math.IsInf(xs, 0) || math.IsInf(ys, 0) || !full.Invertible() {
		return
	}
	data, err := d.decode(s)
	if err != nil {
		return
	}
	res, _ := d.resolve(s.Dict["Resources"]).(Dict)
	var color *uint32
	if pt, _ := num(d.resolve(s.Dict["PaintType"])); pt == 2 {
		// The fill's color, as CPDF_RenderStatus::GetFillArgb gives it.
		fcs, fill := r.gs.fillCS, r.gs.fill
		if fcs.kind == 'p' {
			fcs = fcs.base
		}
		if fcs == nil {
			return
		}
		c := r.color(fcs, fill, r.gs.fillA)
		color = &c
	}
	cell := deviceBoxF(bbox, full)
	cwf, chf := math.Ceil(cell.x1-cell.x0), math.Ceil(cell.y1-cell.y0)
	// CPDF_RenderTiling::Draw draws nothing for a cell whose pixel count
	// does not fit a 32-bit int, however small the area it fills.
	if !(cwf < math.MaxInt32 && chf < math.MaxInt32) || max(chf, 1) > float64(math.MaxInt32/max(int(cwf), 1)) {
		return
	}
	cw, ch := max(int(cwf), 1), max(int(chf), 1)
	// The steps that reach the rectangle (in pattern space).
	clip := deviceBoxF(rect{float64(x0), float64(y0), float64(x0 + w), float64(y0 + h)}, full.Inverse())
	minCol, maxCol := math.Ceil((clip.x0-bbox.x1)/xs), math.Floor((clip.x1-bbox.x0)/xs)
	minRow, maxRow := math.Ceil((clip.y0-bbox.y1)/ys), math.Floor((clip.y1-bbox.y0)/ys)
	if maxCol < minCol || maxRow < minRow || (maxCol-minCol+1)*(maxRow-minRow+1) > 1<<22 {
		return
	}
	gs := r.gs
	run := func(c *canvas.Context, dev canvas.Matrix) {
		sub := r.sub(c, dev)
		sub.uncolored = color
		// The cell starts from the object's alphas, blend mode and transfer
		// (CPDF_TilingPattern::Load).
		sub.gs.fillA, sub.gs.strokeA, sub.gs.op, sub.gs.tr = gs.fillA, gs.strokeA, gs.op, gs.tr
		sub.c.Save()
		var cp canvas.Path
		cp.Rect(bbox.x0, bbox.y0, bbox.x1-bbox.x0, bbox.y1-bbox.y0)
		sub.clipPath(&cp, scan.NonZero, sub.mat())
		sub.run(data, res)
		for len(sub.stack) > 0 {
			sub.stack = sub.stack[:len(sub.stack)-1]
			sub.c.Restore()
		}
		sub.c.Restore()
		r.ops = sub.ops
	}
	if cw > w || ch > h || cw*ch > w*h {
		if color != nil && cs != nil && cs.base != nil {
			// Drawn as vectors, an uncolored cell takes the color the
			// pattern was set with, the stroke's when stroking
			// (CPDF_RenderStatus::CloneObjStates).
			c := r.color(cs.base, comps, r.gs.fillA)
			color = &c
		}
		for col := minCol; col <= maxCol; col++ {
			for row := minRow; row <= maxRow; row++ {
				if r.ops >= maxOps {
					return
				}
				ox, oy := full.Apply(col*xs, row*ys)
				dev := canvas.Matrix{1, 0, 0, 1, ox - full[4], oy - full[5]}.Mul(full)
				r.c.Save()
				run(r.c, dev)
				r.c.Restore()
			}
		}
		return
	}
	// The cell's bitmap: its device box stretched to whole pixels, drawn
	// at 8×8 and shrunk when smaller than 16 pixels.
	bw, bh := cw, ch
	if cw*ch < 16 {
		bw, bh = 8, 8
	}
	tile := canvas.NewSurface(r.mem, bw, bh)
	defer tile.Close()
	adjust := canvas.Matrix{float64(bw) / (cell.x1 - cell.x0), 0, 0, float64(bh) / (cell.y1 - cell.y0), 0, 0}
	adjust[4], adjust[5] = -cell.x0*adjust[0], -cell.y0*adjust[3]
	if math.IsInf(adjust[0], 0) || math.IsInf(adjust[3], 0) || math.IsNaN(adjust[0]+adjust[3]) {
		return
	}
	run(canvas.NewContext(tile, r.fc), adjust.Mul(full))
	tpix, tstride := tile.Pix(), tile.Stride()
	if bw != cw || bh != ch {
		small := canvas.NewSurface(r.mem, cw, ch)
		defer small.Close()
		boxResample(tpix, bw, bh, tstride, small.Pix(), cw, ch, small.Stride())
		tpix, tstride = small.Pix(), small.Stride()
	}
	if color != nil {
		// An uncolored cell is a mask of the color.
		k := *color
		cr, cg, cb, ca := k&0xff, k>>8&0xff, k>>16&0xff, k>>24
		for y := range ch {
			row := tpix[y*tstride:]
			for x := range cw {
				p := row[4*x : 4*x+4 : 4*x+4]
				a := uint32(p[3]) * ca / 255
				p[0], p[1], p[2], p[3] = uint8((cr*a+127)/255), uint8((cg*a+127)/255), uint8((cb*a+127)/255), uint8(a)
			}
		}
	}
	screen := canvas.NewSurface(r.mem, w, h)
	defer screen.Close()
	sc := canvas.NewContext(screen, r.fc)
	// A cell whose BBox is its step, upright, steps by its bitmap's size
	// from the rounded origin.
	// (CFX_Matrix::IsScaled, Is90Rotated.)
	scaled := math.Abs(full[1]*1000) < math.Abs(full[0]) && math.Abs(full[2]*1000) < math.Abs(full[3])
	rotated := math.Abs(full[0]*1000) < math.Abs(full[1]) && math.Abs(full[3]*1000) < math.Abs(full[2])
	aligned := bbox.x0 == 0 && bbox.y0 == 0 && bbox.x1 == xs && bbox.y1 == ys && (scaled || rotated)
	if aligned {
		ox, oy := int(math.Round(full[4])), int(math.Round(full[5]))
		minCol, maxCol = float64(floorDiv(x0-ox, cw)), float64(floorDiv(x0+w-ox-1, cw))
		minRow, maxRow = float64(floorDiv(y0-oy, ch)), float64(floorDiv(y0+h-oy-1, ch))
	}
	for col := minCol; col <= maxCol; col++ {
		for row := minRow; row <= maxRow; row++ {
			var sx, sy int
			if aligned {
				sx = int(math.Round(full[4])) + int(col)*cw - x0
				sy = int(math.Round(full[5])) + int(row)*ch - y0
			} else {
				ox, oy := full.Apply(col*xs, row*ys)
				sx = int(math.Round(ox+cell.x0-full[4])) - x0
				sy = int(math.Round(oy+cell.y0-full[5])) - y0
			}
			sc.Composite(tpix, cw, ch, tstride, sx, sy)
		}
	}
	r.c.Save()
	r.c.SetTransform(1, 0, 0, 1, 0, 0)
	r.c.SetOp(canvas.OpSourceOver)
	r.c.SetAlpha(1)
	r.c.Composite(screen.Pix(), w, h, screen.Stride(), x0, y0)
	r.c.Restore()
}

// boxResample resamples the sw×sh pixels src to dw×dh in dst, each
// destination pixel the average of the source it covers weighted by area,
// as PDFium's CStretchEngine weighs them without interpolation.
func boxResample(src []byte, sw, sh, sstride int, dst []byte, dw, dh, dstride int) {
	type tap struct {
		i int
		w float64
	}
	weights := func(sn, dn int) [][]tap {
		out := make([][]tap, dn)
		k := float64(sn) / float64(dn)
		for d := range dn {
			a, b := float64(d)*k, float64(d+1)*k
			for j := int(a); j < sn && float64(j) < b; j++ {
				if w := (min(float64(j+1), b) - max(float64(j), a)) / k; w > 0 {
					out[d] = append(out[d], tap{j, w})
				}
			}
		}
		return out
	}
	wx, wy := weights(sw, dw), weights(sh, dh)
	for y := range dh {
		for x := range dw {
			var acc [4]float64
			for _, ty := range wy[y] {
				for _, tx := range wx[x] {
					p := src[ty.i*sstride+4*tx.i:]
					for k := range acc {
						acc[k] += float64(p[k]) * tx.w * ty.w
					}
				}
			}
			q := dst[y*dstride+4*x:]
			for k := range acc {
				q[k] = uint8(min(math.Round(acc[k]), 255))
			}
		}
	}
}

// deviceBoxF is the box of rectangle b through m.
func deviceBoxF(b rect, m canvas.Matrix) rect {
	out := rect{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
	for _, p := range [4][2]float64{{b.x0, b.y0}, {b.x1, b.y0}, {b.x1, b.y1}, {b.x0, b.y1}} {
		x, y := m.Apply(p[0], p[1])
		out.x0, out.y0, out.x1, out.y1 = min(out.x0, x), min(out.y0, y), max(out.x1, x), max(out.y1, y)
	}
	return out
}

func floorDiv(a, b int) int {
	q := a / b
	if a%b != 0 && (a < 0) != (b < 0) {
		q--
	}
	return q
}

// sub is a renderer drawing onto c through dev for r: a pattern's cell,
// or a soft mask's group.
func (r *renderer) sub(c *canvas.Context, dev canvas.Matrix) *renderer {
	s := &renderer{d: r.d, c: c, fc: r.fc, mem: r.mem, dev: dev, fonts: r.fonts, scratch: r.scratch,
		outliner: r.outliner, ops: r.ops, depth: r.depth + 1, base: canvas.Identity}
	s.resetGS()
	return s
}

// resetGS sets the initial graphics state, its clip the surface.
func (r *renderer) resetGS() {
	s := r.c.Surface()
	r.gs = gstate{ctm: canvas.Identity, fillCS: csGray, strokeCS: csGray, fill: []float64{0}, stroke: []float64{0},
		fillA: 1, strokeA: 1, lineWidth: 1, miter: 10, hScale: 1, clip: [4]int{0, 0, s.W, s.H}}
}

// shade paints shading o over the clip (the sh operator, §8.7.4.2).
func (r *renderer) shade(o Object) {
	sh := r.d.loadShading(o)
	if sh == nil || r.textOnly {
		return
	}
	cl := r.gs.clip
	x0, y0, w, h := cl[0], cl[1], cl[2]-cl[0], cl[3]-cl[1]
	r.paintShading(sh, r.mat(), x0, y0, w, h, r.gs.fillA)
}
