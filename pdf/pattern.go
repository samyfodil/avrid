package pdf

import (
	"math"

	"github.com/samyfodil/avrid/canvas"
	"github.com/samyfodil/avrid/scan"
)

// maxTileSide bounds the pixels a tiling pattern's cell is drawn at.
const maxTileSide = 2048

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
			r.paintTiling(stream, full, cs, comps, alpha, x0, y0, w, h)
		}
	}
}

// paintTiling draws a tiling pattern's cell (§8.7.3) once at device
// resolution, overlapping parts of its neighbours included, and tiles it.
func (r *renderer) paintTiling(s *Stream, full canvas.Matrix, cs *colorSpace, comps []float64, alpha float64, x0, y0, w, h int) {
	if r.depth >= maxFormDepth {
		return
	}
	d := r.d
	bbox, ok := d.rectOf(s.Dict["BBox"])
	xs, _ := num(d.resolve(s.Dict["XStep"]))
	ys, _ := num(d.resolve(s.Dict["YStep"]))
	if !ok || xs == 0 || ys == 0 || math.IsNaN(xs) || math.IsNaN(ys) {
		return
	}
	tw := min(max(int(math.Ceil(math.Hypot(full[0]*xs, full[1]*xs))), 1), maxTileSide)
	th := min(max(int(math.Ceil(math.Hypot(full[2]*ys, full[3]*ys))), 1), maxTileSide)
	// Tile pixels to pattern space, the cell's top left at the first.
	cell := canvas.Matrix{math.Abs(xs) / float64(tw), 0, 0, -math.Abs(ys) / float64(th), bbox.x0, bbox.y0 + math.Abs(ys)}
	data, err := d.decode(s)
	if err != nil {
		return
	}
	res, _ := d.resolve(s.Dict["Resources"]).(Dict)
	tile := canvas.NewSurface(r.mem, tw, th)
	defer tile.Close()
	sub := r.sub(canvas.NewContext(tile, r.fc), cell.Inverse())
	if pt, _ := num(d.resolve(s.Dict["PaintType"])); pt == 2 && cs.base != nil {
		c := r.color(cs.base, comps, 1)
		sub.uncolored = &c
	}
	for dy := -1; dy <= 1; dy++ {
		for dx := -1; dx <= 1; dx++ {
			sub.resetGS()
			sub.gs.ctm = canvas.Matrix{1, 0, 0, 1, float64(dx) * math.Abs(xs), float64(dy) * math.Abs(ys)}
			sub.base = sub.gs.ctm
			sub.c.Save()
			var clip canvas.Path
			clip.Rect(bbox.x0, bbox.y0, bbox.x1-bbox.x0, bbox.y1-bbox.y0)
			sub.setMatrix(sub.mat())
			sub.c.Clip(&clip, scan.NonZero)
			sub.run(data, res)
			for len(sub.stack) > 0 {
				sub.stack = sub.stack[:len(sub.stack)-1]
				sub.c.Restore()
			}
			sub.c.Restore()
		}
	}
	r.ops = sub.ops
	pat, ok := canvas.NewPattern(tile.Pix(), tw, th, tile.Stride(), "repeat")
	if !ok {
		return
	}
	pat.M = full.Mul(cell)
	r.c.Save()
	r.c.SetTransform(1, 0, 0, 1, 0, 0)
	r.c.SetOp(r.gs.op)
	r.c.SetAlpha(alpha)
	r.c.SetFill(canvas.Paint{Pat: pat})
	r.c.FillRect(float64(x0), float64(y0), float64(w), float64(h))
	r.c.Restore()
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
	m := r.mat()
	if sh.bbox != nil {
		var p canvas.Path
		b := sh.bbox
		p.Rect(b.x0, b.y0, b.x1-b.x0, b.y1-b.y0)
		x0, y0, w, h = r.deviceRect(&p, m)
		r.c.Save()
		defer r.c.Restore()
		r.setMatrix(m)
		r.c.Clip(&p, scan.NonZero)
	}
	r.paintShading(sh, m, x0, y0, w, h, r.gs.fillA)
}
