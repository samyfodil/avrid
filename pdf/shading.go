package pdf

import (
	"math"

	"github.com/samyfodil/avrid/canvas"
)

// A shading is a smooth shading (§8.7.4.5): its type, color space and
// functions, and the geometry its type takes.
type shading struct {
	typ        int
	cs         *colorSpace
	fns        []*function
	coords     []float64
	domain     []float64
	extend     [2]bool
	matrix     canvas.Matrix // type 1's
	bbox       *rect
	background []float64
	tris       []meshTri // types 4 to 7, patches already cut
}

// A meshVertex is a point of a mesh shading and its color components,
// or its function's input in c[0].
type meshVertex struct {
	x, y float64
	c    [8]float64
}

type meshTri [3]meshVertex

// kShadingSteps is how many colors PDFium's CPDF_RenderShading samples
// an axial or radial shading's functions at.
const kShadingSteps = 256

const (
	maxMeshTris      = 1 << 18
	maxShadingPixels = 1 << 24
)

func (d *Document) loadShading(o Object) *shading {
	var dict Dict
	var stream *Stream
	switch v := d.resolve(o).(type) {
	case Dict:
		dict = v
	case *Stream:
		dict, stream = v.Dict, v
	default:
		return nil
	}
	t, _ := num(d.resolve(dict["ShadingType"]))
	sh := &shading{typ: int(t), cs: d.colorSpace(dict["ColorSpace"], nil, 0), matrix: canvas.Identity}
	if sh.typ < 1 || sh.typ > 7 || sh.cs.kind == 'p' {
		return nil
	}
	switch f := d.resolve(dict["Function"]).(type) {
	case Array:
		for _, x := range f {
			if fn := d.function(x, 0); fn != nil {
				sh.fns = append(sh.fns, fn)
			}
		}
	case nil:
	default:
		if fn := d.function(f, 0); fn != nil {
			sh.fns = append(sh.fns, fn)
		}
	}
	sh.coords = d.nums(dict["Coords"])
	sh.domain = d.nums(dict["Domain"])
	if e, ok := d.resolve(dict["Extend"]).(Array); ok && len(e) == 2 {
		sh.extend[0], _ = d.resolve(e[0]).(bool)
		sh.extend[1], _ = d.resolve(e[1]).(bool)
	}
	if b, ok := d.rectOf(dict["BBox"]); ok {
		sh.bbox = &b
	}
	sh.background = d.nums(dict["Background"])
	switch sh.typ {
	case 1:
		if len(sh.domain) != 4 {
			sh.domain = []float64{0, 1, 0, 1}
		}
		if m := d.nums(dict["Matrix"]); len(m) == 6 {
			sh.matrix = canvas.Matrix{m[0], m[1], m[2], m[3], m[4], m[5]}
		}
	case 2, 3:
		if len(sh.domain) != 2 {
			sh.domain = []float64{0, 1}
		}
		if sh.typ == 2 && len(sh.coords) != 4 || sh.typ == 3 && len(sh.coords) != 6 {
			return nil
		}
	default:
		if stream == nil {
			return nil
		}
		b, err := d.decode(stream)
		if err != nil {
			return nil
		}
		sh.readMesh(d, dict, b)
	}
	return sh
}

// color is the color of components (or function input) v, straight.
func (sh *shading) color(v []float64, sc *fnScratch, out *[]float64) (r, g, b float64) {
	if len(sh.fns) > 0 {
		o := (*out)[:0]
		for _, f := range sh.fns {
			o = f.evalTo(o, v, sc)
		}
		*out, v = o, o
	}
	if len(v) < sh.cs.n {
		return 0, 0, 0
	}
	return sh.cs.rgb(v)
}

// steps samples the functions of an axial or radial shading, or a mesh's
// with a function, at kShadingSteps inputs across t0 to t1, as PDFium's
// GetShadingSteps does: premultiplied, under alpha.
func (sh *shading) steps(t0, t1, alpha float64) *[kShadingSteps][4]byte {
	var lut [kShadingSteps][4]byte
	var sc fnScratch
	var in [1]float64
	var out []float64
	for i := range lut {
		in[0] = t0 + (t1-t0)*float64(i)/(kShadingSteps-1)
		r, g, b := sh.color(in[:], &sc, &out)
		lut[i] = premul(r, g, b, alpha)
	}
	return &lut
}

func premul(r, g, b, a float64) [4]byte {
	q := func(v float64) byte { return byte(math.Round(clamp01(v) * 255)) }
	al := q(a)
	m := func(c float64) byte { return byte((int(q(c))*int(al) + 127) / 255) }
	return [4]byte{m(r), m(g), m(b), al}
}

// paint draws shading sh through m (shading space to device pixels) into
// the device rectangle x0, y0, w, h of the renderer's surface, under its
// clip, with constant alpha.
func (r *renderer) paintShading(sh *shading, m canvas.Matrix, x0, y0, w, h int, alpha float64) {
	if sh.bbox != nil {
		// The BBox's box on the device, whole pixels outward
		// (CPDF_RenderShading::Draw).
		b := deviceBoxF(*sh.bbox, m)
		bx0, by0 := max(x0, int(math.Floor(max(b.x0, -1<<30)))), max(y0, int(math.Floor(max(b.y0, -1<<30))))
		bx1, by1 := min(x0+w, int(math.Ceil(min(b.x1, 1<<30)))), min(y0+h, int(math.Ceil(min(b.y1, 1<<30))))
		x0, y0, w, h = bx0, by0, bx1-bx0, by1-by0
	}
	if w <= 0 || h <= 0 || w*h > maxShadingPixels || !m.Invertible() {
		return
	}
	mark := r.scratch.Mark()
	defer r.scratch.Release(mark)
	ref := r.scratch.Alloc(uint32(4*w*h), 8)
	pix := r.mem.Slice(ref, uint32(4*w*h))
	inv := m.Inverse()
	put := func(x, y int, c [4]byte) { copy(pix[4*(y*w+x):], c[:]) }
	switch sh.typ {
	case 1:
		// CPDF_RenderShading's DrawFuncShading: the functions at each
		// pixel's point in their domain, sampled on a grid.
		dm := inv
		if sh.matrix.Invertible() {
			dm = sh.matrix.Inverse().Mul(inv)
		}
		dom := sh.domain
		// The grid is as fine as the domain is on the device, up to 256
		// samples a side.
		fm := m.Mul(sh.matrix)
		ext := 0.0
		for _, p := range [3][2]float64{{dom[1], dom[2]}, {dom[0], dom[3]}, {dom[1], dom[3]}} {
			x, y := fm.Apply(p[0], p[1])
			x0, y0 := fm.Apply(dom[0], dom[2])
			ext = max(ext, math.Abs(x-x0), math.Abs(y-y0))
		}
		n := max(2, min(256, int(ext)+1))
		grid := make([][4]byte, n*n)
		var sc fnScratch
		var in [2]float64
		var out []float64
		for j := range n {
			for i := range n {
				in[0] = dom[0] + (dom[1]-dom[0])*float64(i)/float64(n-1)
				in[1] = dom[2] + (dom[3]-dom[2])*float64(j)/float64(n-1)
				cr, cg, cb := sh.color(in[:], &sc, &out)
				grid[j*n+i] = premul(cr, cg, cb, alpha)
			}
		}
		for py := range h {
			for px := range w {
				x, y := dm.Apply(float64(x0+px), float64(y0+py))
				if x < dom[0] || x > dom[1] || y < dom[2] || y > dom[3] || dom[1] == dom[0] || dom[3] == dom[2] {
					continue
				}
				i := int((x - dom[0]) / (dom[1] - dom[0]) * float64(n-1))
				j := int((y - dom[2]) / (dom[3] - dom[2]) * float64(n-1))
				put(px, py, grid[j*n+i])
			}
		}
	case 2, 3:
		lut := sh.steps(sh.domain[0], sh.domain[1], alpha)
		c := sh.coords
		for py := range h {
			for px := range w {
				x, y := inv.Apply(float64(x0+px), float64(y0+py))
				var s float64
				var ok bool
				if sh.typ == 2 {
					s, ok = axialAt(c, x, y)
				} else {
					s, ok = radialAt(c, x, y, sh.extend)
				}
				if !ok {
					continue
				}
				i := int(s * (kShadingSteps - 1))
				if i < 0 {
					if !sh.extend[0] {
						continue
					}
					i = 0
				} else if i >= kShadingSteps {
					if !sh.extend[1] {
						continue
					}
					i = kShadingSteps - 1
				}
				put(px, py, lut[i])
			}
		}
	default:
		var lut *[kShadingSteps][4]byte
		t0, t1 := 0.0, 1.0
		if len(sh.fns) > 0 {
			if len(sh.domain) == 2 {
				t0, t1 = sh.domain[0], sh.domain[1]
			}
			lut = sh.steps(t0, t1, alpha)
		}
		for _, t := range sh.tris {
			r.gouraud(pix, w, h, x0, y0, m, &t, sh, lut, t0, t1, alpha)
		}
	}
	r.c.Save()
	r.c.SetTransform(1, 0, 0, 1, 0, 0)
	r.c.SetOp(r.gs.op)
	// Pixel for pixel: no filtering.
	r.c.SetSmoothing(false)
	r.c.DrawImage(pix, w, h, 4*w, 0, 0, float64(w), float64(h), float64(x0), float64(y0), float64(w), float64(h))
	r.c.Restore()
}

// axialAt is where (x, y) falls along an axial shading's axis, 0 at its
// start and 1 at its end (PDFium's DrawAxialShading).
func axialAt(c []float64, x, y float64) (float64, bool) {
	dx, dy := c[2]-c[0], c[3]-c[1]
	l := dx*dx + dy*dy
	if l == 0 {
		// Chrome 143's PDFium divides by the zero length: the NaN it
		// gets converts to the most negative int, before the start.
		return -1, true
	}
	return ((x-c[0])*dx + (y-c[1])*dy) / l, true
}

// radialAt is the largest s whose circle passes through (x, y), as
// PDFium's DrawRadialShading picks it.
func radialAt(c []float64, x, y float64, extend [2]bool) (float64, bool) {
	// In float32, with PDFium's FXSYS_IsFloatZero, as DrawRadialShading
	// works: a start circle touching the end one gives a near zero a.
	f := func(v float64) float32 { return float32(v) }
	sx, sy, sr, ex, ey, er := f(c[0]), f(c[1]), f(c[2]), f(c[3]), f(c[4]), f(c[5])
	dx, dy, dr := ex-sx, ey-sy, er-sr
	a := dx*dx + dy*dy - dr*dr
	zero := func(v float32) bool { return v < 0.0001 && v > -0.0001 }
	decreasing := dr < 0 && float32(int(math.Hypot(float64(dx), float64(dy)))) < -dr
	px, py := f(x)-sx, f(y)-sy
	b := -2 * (px*dx + py*dy + sr*dr)
	cc := px*px + py*py - sr*sr
	var s float32
	switch {
	case zero(b):
		s = float32(math.Sqrt(float64(-cc / a)))
	case zero(a):
		s = -cc / b
	default:
		d := b*b - 4*(a*cc)
		if d < 0 {
			return 0, false
		}
		root := float32(math.Sqrt(float64(d)))
		s1, s2 := (-b-root)/(2*a), (-b+root)/(2*a)
		if a <= 0 {
			s1, s2 = s2, s1
		}
		if decreasing {
			s = s2
			if s1 >= 0 || extend[0] {
				s = s1
			}
		} else {
			s = s1
			if s2 <= 1 || extend[1] {
				s = s2
			}
		}
		if sr+s*dr < 0 {
			return 0, false
		}
	}
	if s != s {
		return 0, false
	}
	return float64(s), true
}

// gouraud fills triangle t, its corners' colors interpolated across it
// (PDFium's DrawGouraud), into pix, w×h at device x0, y0.
func (r *renderer) gouraud(pix []byte, w, h, x0, y0 int, m canvas.Matrix, t *meshTri, sh *shading,
	lut *[kShadingSteps][4]byte, t0, t1, alpha float64) {
	var p [3][2]float64
	for i := range 3 {
		p[i][0], p[i][1] = m.Apply(t[i].x, t[i].y)
	}
	area := (p[1][0]-p[0][0])*(p[2][1]-p[0][1]) - (p[2][0]-p[0][0])*(p[1][1]-p[0][1])
	if area == 0 || math.IsNaN(area) {
		return
	}
	minX := max(int(math.Floor(min(p[0][0], p[1][0], p[2][0]))), x0)
	maxX := min(int(math.Ceil(max(p[0][0], p[1][0], p[2][0]))), x0+w-1)
	minY := max(int(math.Floor(min(p[0][1], p[1][1], p[2][1]))), y0)
	maxY := min(int(math.Ceil(max(p[0][1], p[1][1], p[2][1]))), y0+h-1)
	n := sh.cs.n
	if lut != nil {
		n = 1
	}
	var c [8]float64
	for y := minY; y <= maxY; y++ {
		for x := minX; x <= maxX; x++ {
			fx, fy := float64(x)+0.5, float64(y)+0.5
			l1 := ((p[2][0]-p[1][0])*(fy-p[1][1]) - (p[2][1]-p[1][1])*(fx-p[1][0])) / area
			l2 := ((p[0][0]-p[2][0])*(fy-p[2][1]) - (p[0][1]-p[2][1])*(fx-p[2][0])) / area
			l3 := 1 - l1 - l2
			if l1 < 0 || l2 < 0 || l3 < 0 {
				continue
			}
			for k := range n {
				c[k] = l1*t[0].c[k] + l2*t[1].c[k] + l3*t[2].c[k]
			}
			var px [4]byte
			if lut != nil {
				i := 0
				if t1 != t0 {
					i = int((c[0] - t0) / (t1 - t0) * (kShadingSteps - 1))
				}
				px = lut[max(0, min(kShadingSteps-1, i))]
			} else {
				cr, cg, cb := sh.cs.rgb(c[:n])
				px = premul(cr, cg, cb, alpha)
			}
			copy(pix[4*((y-y0)*w+x-x0):], px[:])
		}
	}
}

// bitReader reads a mesh shading's packed values (§8.7.4.5.5).
type bitReader struct {
	b    []byte
	pos  int // bits
	fail bool
}

func (br *bitReader) read(n int) uint32 {
	if n <= 0 || n > 32 || br.pos+n > 8*len(br.b) {
		br.fail = true
		return 0
	}
	var v uint64
	for k := 0; k < n; k++ {
		bit := br.b[(br.pos+k)>>3] >> (7 - (br.pos+k)&7) & 1
		v = v<<1 | uint64(bit)
	}
	br.pos += n
	return uint32(v)
}

func (br *bitReader) align() { br.pos = (br.pos + 7) &^ 7 }

// readMesh reads a free-form or lattice triangle mesh, or a Coons or
// tensor-product patch mesh, cutting patches into triangles.
func (sh *shading) readMesh(d *Document, dict Dict, b []byte) {
	bpc, _ := num(d.resolve(dict["BitsPerCoordinate"]))
	bpcomp, _ := num(d.resolve(dict["BitsPerComponent"]))
	bpf, _ := num(d.resolve(dict["BitsPerFlag"]))
	dec := d.nums(dict["Decode"])
	nc := sh.cs.n
	if len(sh.fns) > 0 {
		nc = 1
	}
	if len(dec) < 4+2*nc || nc > 8 || bpc < 1 || bpc > 32 || bpcomp < 1 || bpcomp > 16 {
		return
	}
	br := &bitReader{b: b}
	val := func(bits int, lo, hi float64) float64 {
		v := br.read(bits)
		return lo + float64(v)*(hi-lo)/(math.Pow(2, float64(bits))-1)
	}
	vertex := func() meshVertex {
		var v meshVertex
		v.x = val(int(bpc), dec[0], dec[1])
		v.y = val(int(bpc), dec[2], dec[3])
		for k := range nc {
			v.c[k] = val(int(bpcomp), dec[4+2*k], dec[5+2*k])
		}
		return v
	}
	switch sh.typ {
	case 4:
		// PDFium's DrawFreeGouraudShading: flag 0 starts a triangle of
		// three vertices; 1 and 2 add one to the last triangle's edge
		// bc or ac. Each vertex starts on a byte.
		var t meshTri
		next := func() (uint32, meshVertex) {
			f := br.read(int(bpf))
			v := vertex()
			br.align()
			return f, v
		}
		for len(sh.tris) < maxMeshTris {
			f, v := next()
			if br.fail {
				return
			}
			if f == 0 {
				t[0] = v
				_, t[1] = next()
				_, t[2] = next()
				if br.fail {
					return
				}
			} else {
				if f == 1 {
					t[0] = t[1]
				}
				t[1], t[2] = t[2], v
			}
			sh.tris = append(sh.tris, t)
		}
	case 5:
		per, _ := num(d.resolve(dict["VerticesPerRow"]))
		if per < 2 || per > 1<<16 {
			return
		}
		var prev, row []meshVertex
		for !br.fail && len(sh.tris) < maxMeshTris {
			row = row[:0]
			for range int(per) {
				v := vertex()
				if br.fail {
					return
				}
				row = append(row, v)
			}
			if prev != nil {
				for i := 0; i+1 < len(row); i++ {
					sh.tris = append(sh.tris, meshTri{prev[i], prev[i+1], row[i]}, meshTri{prev[i+1], row[i+1], row[i]})
				}
			}
			prev = append(prev[:0], row...)
		}
	case 6, 7:
		sh.readPatches(br, int(bpf), val, int(bpc), dec, nc, int(bpcomp))
	}
}

// readPatches reads Coons (6) and tensor-product (7) patches, each cut
// into a grid of triangles (§8.7.4.5.7–8).
func (sh *shading) readPatches(br *bitReader, bpf int, val func(int, float64, float64) float64, bpc int, dec []float64,
	nc, bpcomp int) {
	var prevP [4][4][2]float64
	var prevC [4][8]float64 // c00, c03, c33, c30
	have := false
	for !br.fail && len(sh.tris) < maxMeshTris {
		flag := br.read(bpf)
		if br.fail {
			return
		}
		var p [4][4][2]float64
		var c [4][8]float64
		pt := func() [2]float64 { return [2]float64{val(bpc, dec[0], dec[1]), val(bpc, dec[2], dec[3])} }
		col := func() (v [8]float64) {
			for k := range nc {
				v[k] = val(bpcomp, dec[4+2*k], dec[5+2*k])
			}
			return
		}
		// The boundary in stream order: p00 p01 p02 p03 p13 p23 p33 p32
		// p31 p30 p20 p10.
		order := [12][2]int{{0, 0}, {0, 1}, {0, 2}, {0, 3}, {1, 3}, {2, 3}, {3, 3}, {3, 2}, {3, 1}, {3, 0}, {2, 0}, {1, 0}}
		first := 0
		if flag != 0 {
			if !have || flag > 3 {
				return
			}
			var e [4][2]float64
			var c0, c1 [8]float64
			switch flag {
			case 1:
				e = [4][2]float64{prevP[0][3], prevP[1][3], prevP[2][3], prevP[3][3]}
				c0, c1 = prevC[1], prevC[2]
			case 2:
				e = [4][2]float64{prevP[3][3], prevP[3][2], prevP[3][1], prevP[3][0]}
				c0, c1 = prevC[2], prevC[3]
			case 3:
				e = [4][2]float64{prevP[3][0], prevP[2][0], prevP[1][0], prevP[0][0]}
				c0, c1 = prevC[3], prevC[0]
			}
			for k := range 4 {
				p[0][k] = e[k]
			}
			c[0], c[1] = c0, c1
			first = 4
		}
		for k := first; k < 12; k++ {
			p[order[k][0]][order[k][1]] = pt()
		}
		if sh.typ == 7 {
			p[1][1], p[1][2], p[2][2], p[2][1] = pt(), pt(), pt(), pt()
		}
		for k := first / 2; k < 4; k++ {
			c[k] = col()
		}
		br.align()
		if br.fail {
			return
		}
		if sh.typ == 6 {
			coonsInterior(&p)
		}
		sh.cutPatch(&p, &c, nc)
		prevP, prevC, have = p, c, true
	}
}

// coonsInterior sets a Coons patch's four inner control points from its
// boundary, making it the tensor-product patch it equals (§8.7.4.5.8).
func coonsInterior(p *[4][4][2]float64) {
	for k := range 2 {
		f := func(i, j int) float64 { return p[i][j][k] }
		p[1][1][k] = (-4*f(0, 0) + 6*(f(0, 1)+f(1, 0)) - 2*(f(0, 3)+f(3, 0)) + 3*(f(3, 1)+f(1, 3)) - f(3, 3)) / 9
		p[1][2][k] = (-4*f(0, 3) + 6*(f(0, 2)+f(1, 3)) - 2*(f(0, 0)+f(3, 3)) + 3*(f(3, 2)+f(1, 0)) - f(3, 0)) / 9
		p[2][1][k] = (-4*f(3, 0) + 6*(f(3, 1)+f(2, 0)) - 2*(f(3, 3)+f(0, 0)) + 3*(f(0, 1)+f(2, 3)) - f(0, 3)) / 9
		p[2][2][k] = (-4*f(3, 3) + 6*(f(3, 2)+f(2, 3)) - 2*(f(3, 0)+f(0, 3)) + 3*(f(0, 2)+f(2, 0)) - f(0, 0)) / 9
	}
}

// cutPatch cuts tensor-product patch p, its corner colors c00, c03, c33
// and c30, into a grid of triangles whose colors are the patch's.
func (sh *shading) cutPatch(p *[4][4][2]float64, c *[4][8]float64, nc int) {
	const n = 16
	bern := func(t float64) [4]float64 {
		s := 1 - t
		return [4]float64{s * s * s, 3 * t * s * s, 3 * t * t * s, t * t * t}
	}
	var grid [n + 1][n + 1]meshVertex
	for i := 0; i <= n; i++ {
		u := float64(i) / n
		bu := bern(u)
		for j := 0; j <= n; j++ {
			v := float64(j) / n
			bv := bern(v)
			var x, y float64
			for a := range 4 {
				for b := range 4 {
					x += bu[a] * bv[b] * p[a][b][0]
					y += bu[a] * bv[b] * p[a][b][1]
				}
			}
			g := &grid[i][j]
			g.x, g.y = x, y
			for k := range nc {
				g.c[k] = (1-u)*(1-v)*c[0][k] + (1-u)*v*c[1][k] + u*v*c[2][k] + u*(1-v)*c[3][k]
			}
		}
	}
	for i := range n {
		for j := range n {
			if len(sh.tris)+2 > maxMeshTris {
				return
			}
			sh.tris = append(sh.tris, meshTri{grid[i][j], grid[i+1][j], grid[i+1][j+1]}, meshTri{grid[i][j], grid[i+1][j+1], grid[i][j+1]})
		}
	}
}
