package layout

import (
	"math"
	"slices"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/scan"
	"github.com/samyfodil/avrid/style"
)

// A box whose transforms leave the plane is seen in perspective when its
// transform list has a perspective() or its parent sets perspective. It
// is drawn as Chrome composites it: its layer, flattened, fills the quad
// its corners project to. The parent's perspective is known only once the
// parent is laid out, so the box waits for it in e.persps. A box seen in
// no perspective is drawn so too unless its transforms only move it.

// perspKid is the box whose cmdXform is at rec, waiting for its parent of
// style parent; hide if backface-visibility hides it.
type perspKid struct {
	rec    int32
	parent *style.Style
	hide   bool
}

// composited reports whether box n, of transforms x, is drawn as Chrome
// composites a layer whose transforms leave the plane: seen in
// perspective, or turned out of it. Its layer is flat, its paint offset
// rounded, and it is sampled through its matrix.
func (e *engine) composited(n dom.Ref, x *style.Ext) bool {
	if x.Transform != 0 && (x.Space&style.Preserve3D != 0 || e.lifted(n)) {
		return true
	}
	if !x.Is3D() {
		return false
	}
	flat := x.Transform&style.TransformRotate == 0 || x.RotAxis == [3]float32{}
	for _, f := range style.T3Fns(e.mem, x.T3) {
		switch {
		case f.Kind == style.T3Persp && f.V[0] > 0:
			return true
		case f.Kind != style.T3Translate && f.Kind != style.T3Scale && f.Kind != style.T3Persp:
			flat = false
		}
	}
	// Only scaled and moved, it is drawn as a 2D transform is.
	return !flat || e.perspParent(n) != nil
}

// lifted reports whether box n's parent is transformed and preserves 3D,
// so that n, transformed, shares its 3D space.
func (e *engine) lifted(n dom.Ref) bool {
	p := e.doc.Parent(n)
	if p == 0 || !e.isElement(p) {
		return false
	}
	ps := e.styleOf(p)
	if ps.Ext == 0 || ps.Display == style.DisplayContents || ps.Display == style.DisplayInline {
		return false
	}
	px := ps.X(e.mem)
	return px.Space&style.Preserve3D != 0 && px.Transform != 0
}

// perspParent is the style of n's parent if it sets perspective.
func (e *engine) perspParent(n dom.Ref) *style.Style {
	p := e.doc.Parent(n)
	if p == 0 || !e.isElement(p) {
		return nil
	}
	ps := e.styleOf(p)
	if ps.Ext == 0 || ps.X(e.mem).Persp <= 0 || ps.Display == style.DisplayContents || ps.Display == style.DisplayInline {
		return nil
	}
	return ps
}

// xform3D sets the matrices of xf, the layer of the box at cmdXform rec,
// w×h, whose transforms ex leave the plane: M the 2D one Chrome draws it
// with when it is not seen in perspective, else the projection, now or
// when the perspective it is seen in is known.
func (e *engine) xform3D(ex *style.Ext, xf *Xform, rec int32, w, h float32) {
	m4 := ex.Matrix4(e.mem, w, h)
	xf.M = [6]float32{float32(m4[0]), float32(m4[4]), float32(m4[1]), float32(m4[5]), float32(m4[3]), float32(m4[7])}
	hide := ex.Space&style.BackfaceHidden != 0
	xf.BoxWH = [2]float32{w, h}
	if e.xformP && e.lifted(e.xformN) {
		xf.Lift, hide = 1, false
		if ex.Space&style.BackfaceHidden != 0 {
			xf.HideBack = 1
		}
	}
	if !e.xformP {
		if hide && backVisible(&m4) {
			xf.Hidden = 1
		}
		return
	}
	if ps := e.perspParent(e.xformN); ps != nil && !e.dry {
		for i, v := range m4 {
			xf.M4[i] = float32(v)
		}
		if e.persps.Cap() == 0 {
			e.persps = pagemem.NewVec[perspKid](e.scratch, 8)
		}
		e.persps.Push(perspKid{rec: rec, parent: ps, hide: hide})
		return
	}
	project(xf, &m4, hide, w, h)
}

// resolvePersp projects the boxes waiting for the box of style s, whose
// border box is at x, y, w×h, to be laid out. Chrome sees them from the
// box's own place, a fraction of a pixel and all, and places each at its
// whole pixel.
func (e *engine) resolvePersp(s *style.Style, x, y, w, h float32) {
	ks := e.persps.Slice()
	k := 0
	ex := s.X(e.mem)
	for _, p := range ks {
		if p.parent != s {
			ks[k] = p
			k++
			continue
		}
		c := e.list.Cmds.At(int(p.rec))
		if c.Kind != cmdXform || c.Mask == 0 {
			continue
		}
		xf := (*Xform)(e.mem.Ptr(c.Mask))
		xf.PerspD = ex.Persp
		xf.PerspO = [2]float32{
			ex.PerspOrigin[0] + ex.PerspOriginPct[0]*w/100 - (float32(c.X) - x),
			ex.PerspOrigin[1] + ex.PerspOriginPct[1]*h/100 - (float32(c.Y) - y),
		}
		if e.perspDone.Cap() == 0 {
			e.perspDone = pagemem.NewVec[int32](e.scratch, 8)
		}
		e.perspDone.Push(p.rec)
		// In stream order: a box seen in perspective in another's is
		// projected first.
		ds := e.perspDone.Slice()
		for k := len(ds) - 1; k > 0 && ds[k-1] > ds[k]; k-- {
			ds[k-1], ds[k] = ds[k], ds[k-1]
		}
		e.perspProject(xf, p.hide && xf.Lift == 0, c.W, c.H)
	}
	e.persps.Truncate(k)
}

// perspProject projects the box of xf, w×h, by its matrix seen in its
// parent's perspective.
func (e *engine) perspProject(xf *Xform, hide bool, w, h int32) {
	pm := style.Perspective4(float64(xf.PerspD), float64(xf.PerspO[0]), float64(xf.PerspO[1]))
	var m4 [16]float64
	for i, v := range xf.M4 {
		m4[i] = float64(v)
	}
	m4 = style.Mul4(&pm, m4)
	project(xf, &m4, hide, float32(w), float32(h))
}

// repenPersp moves by (dx, dy) the perspective origin of the boxes in
// [c0, c1) seen in their parent's perspective: placed before it was laid
// out, they move only with it, by that fraction of a pixel.
func (e *engine) repenPersp(c0, c1 int, dx, dy float32) {
	ds := e.perspDone.Slice()
	k, _ := slices.BinarySearch(ds, int32(c0))
	for _, rec := range ds[k:] {
		if int(rec) >= c1 {
			break
		}
		c := e.list.Cmds.At(int(rec))
		if c.Kind != cmdXform || c.Mask == 0 {
			continue
		}
		xf := (*Xform)(e.mem.Ptr(c.Mask))
		xf.PerspO[0] += dx
		xf.PerspO[1] += dy
		e.perspProject(xf, xf.Hidden != 0 && xf.Lift == 0, c.W, c.H)
	}
}

// project makes xf draw its box, w×h, projected by m4, hidden if hide
// and its back faces the viewer.
func project(xf *Xform, m4 *[16]float64, hide bool, w, h float32) {
	xf.Projective, xf.PScale = 1, rasterScale3D(m4, w, h)
	for i, v := range m4 {
		xf.Full[i] = float32(v)
	}
	if hide && backVisible(m4) {
		xf.Hidden = 1
	}
	for i, k := range [9]int{0, 1, 3, 4, 5, 7, 12, 13, 15} {
		xf.Proj[i] = float32(m4[k])
	}
}

// rasterScale3D is the scale Chrome rasterizes a layer w×h at that m4
// projects, as LayerImpl::GetIdealContentsScale finds it: the lengths of
// its columns, over w, if it has no perspective in x or y, the larger
// unless five times the smaller is less; else what it scales the unit
// square at the layer's corner by, rounded, at least 1 and at most what
// five 256px tiles a side cover.
func rasterScale3D(m *[16]float64, w, h float32) float32 {
	if m[12] == 0 && m[13] == 0 && m[15] != 0 {
		ws := float32(1 / m[15])
		sx := mul(float32(math.Sqrt(float64(m[0]*m[0])+float64(m[4]*m[4])+float64(m[8]*m[8]))), ws)
		sy := mul(float32(math.Sqrt(float64(m[1]*m[1])+float64(m[5]*m[5])+float64(m[9]*m[9]))), ws)
		return min(5*min(sx, sy), max(sx, sy))
	}
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, c := range [4][2]float64{{0, 0}, {1, 0}, {1, 1}, {0, 1}} {
		px := float64(m[0]*c[0]) + float64(m[1]*c[1]) + m[3]
		py := float64(m[4]*c[0]) + float64(m[5]*c[1]) + m[7]
		pw := float64(m[12]*c[0]) + float64(m[13]*c[1]) + m[15]
		if !(pw > 0) {
			return 1
		}
		x0, y0, x1, y1 = min(x0, px/pw), min(y0, py/pw), max(x1, px/pw), max(y1, py/pw)
	}
	s := float32(max(x1-x0, y1-y0))
	if w > 0 && h > 0 {
		s = min(s, 254*5/w, 254*5/h)
	}
	return max(float32(math.Round(float64(s))), 1)
}

// backVisible reports whether m turns a plane's back to the viewer, as
// Chrome finds it: the sign of the z its normal maps to.
func backVisible(m *[16]float64) bool {
	p := func(a, b, c float64) float64 { return float64(float64(a*b) * c) }
	det := det4(m)
	if det == 0 {
		return false
	}
	c33 := p(m[0], m[5], m[15]) + p(m[1], m[7], m[12]) + p(m[3], m[4], m[13]) -
		p(m[0], m[7], m[13]) - p(m[1], m[4], m[15]) - p(m[3], m[5], m[12])
	return float64(c33*det) < -1e-8
}

// det4 is the determinant of m.
func det4(m *[16]float64) float64 {
	p := func(a, b float64) float64 { return float64(a * b) }
	s0 := p(m[0], m[5]) - p(m[4], m[1])
	s1 := p(m[0], m[6]) - p(m[4], m[2])
	s2 := p(m[0], m[7]) - p(m[4], m[3])
	s3 := p(m[1], m[6]) - p(m[5], m[2])
	s4 := p(m[1], m[7]) - p(m[5], m[3])
	s5 := p(m[2], m[7]) - p(m[6], m[3])
	c5 := p(m[10], m[15]) - p(m[14], m[11])
	c4 := p(m[9], m[15]) - p(m[13], m[11])
	c3 := p(m[9], m[14]) - p(m[13], m[10])
	c2 := p(m[8], m[15]) - p(m[12], m[11])
	c1 := p(m[8], m[14]) - p(m[12], m[10])
	c0 := p(m[8], m[13]) - p(m[12], m[9])
	return p(s0, c5) - p(s1, c4) + p(s2, c3) + p(s3, c2) - p(s4, c1) + p(s5, c0)
}

// maxCover is the most pixels a projected layer's quad may cover.
const maxCover = 1 << 26

// projectLayer finds where the layer of xf, its first pixel at canvas
// (lx, ly), lands for the box whose border box corner is at (bx, by): it
// sets PInv, and the coverage of the quad the layer less its ring projects
// to, whose bounds it returns. A quad reaching behind the viewer is cut
// where it would. If scaled, the layer is rasterized at xf.PScale from
// canvas (ox, oy).
func (e *engine) projectLayer(xf *Xform, bx, by, lx, ly int32, ox, oy float32, scaled bool) (x0, y0, x1, y1 float32, ok bool) {
	p := func(a, b float64) float64 { return float64(a * b) }
	var f [9]float64
	for i := range f {
		f[i] = float64(xf.Proj[i])
	}
	tx, ty := float64(bx), float64(by)
	for c := range 3 {
		f[c] += p(tx, f[6+c])
		f[3+c] += p(ty, f[6+c])
	}
	k, dx, dy := 1.0, float64(lx-bx), float64(ly-by)
	if scaled {
		k = 1 / float64(xf.PScale)
		dx = float64(ox) + p(float64(lx), k) - float64(bx)
		dy = float64(oy) + p(float64(ly), k) - float64(by)
	}
	for r := range 3 {
		f[3*r+2] += p(dx, f[3*r]) + p(dy, f[3*r+1])
		f[3*r], f[3*r+1] = p(f[3*r], k), p(f[3*r+1], k)
	}
	inv, ok := invert9(&f)
	if !ok {
		return 0, 0, 0, 0, false
	}
	for i, v := range inv {
		xf.PInv[i] = float32(v)
	}
	w, h := float64(xf.W-1), float64(xf.H-1)
	var in [4][3]float64
	for i, c := range [4][2]float64{{1, 1}, {w, 1}, {w, h}, {1, h}} {
		for r := range 3 {
			in[i][r] = p(f[3*r], c[0]) + p(f[3*r+1], c[1]) + f[3*r+2]
		}
	}
	// Cut at w = eps, the plane just before the viewer.
	const eps = 1.0 / (1 << 20)
	var pts [8][2]float64
	n := 0
	for i := range 4 {
		a, b := in[i], in[(i+1)%4]
		if a[2] >= eps {
			pts[n] = [2]float64{a[0] / a[2], a[1] / a[2]}
			n++
		}
		if (a[2] >= eps) != (b[2] >= eps) {
			t := (eps - a[2]) / (b[2] - a[2])
			x, y := a[0]+p(t, b[0]-a[0]), a[1]+p(t, b[1]-a[1])
			pts[n] = [2]float64{x / eps, y / eps}
			n++
		}
	}
	if n < 3 {
		return 0, 0, 0, 0, false
	}
	fx0, fy0, fx1, fy1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, q := range pts[:n] {
		fx0, fy0, fx1, fy1 = min(fx0, q[0]), min(fy0, q[1]), max(fx1, q[0]), max(fy1, q[1])
	}
	const far = 1 << 24
	fx0, fy0, fx1, fy1 = max(fx0, -far), max(fy0, -far), min(fx1, far), min(fy1, far)
	if !(fx1 > fx0 && fy1 > fy0) {
		return 0, 0, 0, 0, false
	}
	ix0, iy0 := int32(math.Floor(fx0)), int32(math.Floor(fy0))
	ix1, iy1 := int32(math.Ceil(fx1)), int32(math.Ceil(fy1))
	cw, ch := ix1-ix0, iy1-iy0
	if int64(cw)*int64(ch) > maxCover {
		return 0, 0, 0, 0, false
	}
	xf.Cov = e.frame.Alloc(uint32(cw*ch), 1)
	out := e.mem.Slice(xf.Cov, uint32(cw*ch))
	clear(out)
	if q := pts[:n]; n == 4 && q[0][1] == q[1][1] && q[1][0] == q[2][0] && q[2][1] == q[3][1] && q[3][0] == q[0][0] {
		// Upright, it is filled as Skia fills a rectangle.
		antiFillRect(out, cw, ix0, iy0, float32(fx0), float32(fy0), float32(fx1), float32(fy1))
		xf.CovRect = [4]int32{ix0, iy0, ix1, iy1}
		return float32(fx0), float32(fy0), float32(fx1), float32(fy1), true
	}
	r := e.rast()
	path := &r.path
	path.Reset()
	for i, q := range pts[:n] {
		x, y := float32(q[0]-float64(ix0)), float32(q[1]-float64(iy0))
		if i == 0 {
			path.MoveTo(x, y)
		} else {
			path.LineTo(x, y)
		}
	}
	path.Close()
	r.fill.Fill(path, scan.NonZero, out, int(cw), int(ch), int(cw))
	xf.CovRect = [4]int32{ix0, iy0, ix1, iy1}
	return float32(fx0), float32(fy0), float32(fx1), float32(fy1), true
}

// invert9 is the inverse of the 3×3 matrix m, row by row.
func invert9(m *[9]float64) ([9]float64, bool) {
	p := func(a, b float64) float64 { return float64(a * b) }
	c0 := p(m[4], m[8]) - p(m[5], m[7])
	c1 := p(m[5], m[6]) - p(m[3], m[8])
	c2 := p(m[3], m[7]) - p(m[4], m[6])
	det := p(m[0], c0) + p(m[1], c1) + p(m[2], c2)
	if !(math.Abs(det) > 1e-12) {
		return [9]float64{}, false
	}
	d := 1 / det
	return [9]float64{
		p(c0, d), p(p(m[2], m[7])-p(m[1], m[8]), d), p(p(m[1], m[5])-p(m[2], m[4]), d),
		p(c1, d), p(p(m[0], m[8])-p(m[2], m[6]), d), p(p(m[2], m[3])-p(m[0], m[5]), d),
		p(c2, d), p(p(m[1], m[6])-p(m[0], m[7]), d), p(p(m[0], m[4])-p(m[1], m[3]), d),
	}, true
}
