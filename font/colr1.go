package font

import (
	"errors"
	"math"
)

// COLR version 1: a base glyph's paint graph of layers, gradients,
// transforms, clips and composites, walked as skrifa walks it
// (skrifa/src/color/traversal.rs) for the painter Skia draws it with
// (SkTypeface_fontations.cpp's ColorPainter and BoundsPainter, through
// the fontations bridge's ColorPainterImpl).

var errCOLR = errors.New("font: bad COLR paint")

// colrStop is a gradient's color stop: its offset, palette entry and the
// alpha that entry is scaled by.
type colrStop struct {
	off   float32
	idx   uint16
	alpha float32
}

// Brush kinds.
const (
	brushSolid = iota
	brushLinear
	brushRadial
	brushSweep
)

// colrBrush is what a fill paints: a palette entry, or a gradient from p
// (linear: x0 y0 x1 y1; radial: x0 y0 r0 x1 y1 r1; sweep: cx cy start
// end, in degrees) through stops, extended by extend (0 pad, 1 repeat,
// 2 reflect).
type colrBrush struct {
	kind   uint8
	extend uint8
	idx    uint16
	alpha  float32
	p      [6]float32
	stops  []colrStop
}

// colrXform is an affine transform in font units, y up: x' = xx*x + xy*y
// + dx, y' = yx*x + yy*y + dy.
type colrXform struct{ xx, yx, xy, yy, dx, dy float32 }

var colrIdentity = colrXform{xx: 1, yy: 1}

// mul is a·b, rounded as skrifa's Transform multiplies.
func (a colrXform) mul(b colrXform) colrXform {
	mam := func(a, b, c, d float32) float32 { return float32(a*b) + float32(c*d) }
	return colrXform{
		xx: mam(a.xx, b.xx, a.xy, b.yx),
		xy: mam(a.xx, b.xy, a.xy, b.yy),
		dx: mam(a.xx, b.dx, a.xy, b.dy) + a.dx,
		yx: mam(a.yx, b.xx, a.yy, b.yx),
		yy: mam(a.yx, b.xy, a.yy, b.yy),
		dy: mam(a.yx, b.dx, a.yy, b.dy) + a.dy,
	}
}

// colrPainter takes a paint graph's drawing, as skrifa's ColorPainter.
type colrPainter interface {
	pushTransform(t colrXform)
	popTransform()
	pushClipGlyph(g uint16)
	pushClipBox(b [4]float32)
	popClip()
	fill(b *colrBrush)
	// fillGlyph fills glyph g with b, through brush transform t if not
	// nil.
	fillGlyph(g uint16, t *colrXform, b *colrBrush)
	pushLayer(mode uint8)
	popLayer()
}

// colrV1 is the offsets in f's COLR table of its version 1 lists, 0
// where it has none.
func (f *Font) colrV1() (base, layers, clips, varMap, store int) {
	t := f.colr
	if len(t) < 34 || u16(t, 0) != 1 {
		return
	}
	base, layers, clips, varMap, store = u32(t, 14), u32(t, 18), u32(t, 22), u32(t, 26), u32(t, 30)
	return
}

// colrBase is the offset of glyph g's version 1 paint in f's COLR table.
func (f *Font) colrBase(g uint16) (int, bool) {
	t := f.colr
	base, _, _, _, _ := f.colrV1()
	if base == 0 || base+4 > len(t) {
		return 0, false
	}
	n := u32(t, base)
	if n < 0 || n > (len(t)-base-4)/6 {
		return 0, false
	}
	i, j := 0, n
	for i < j {
		m := int(uint(i+j) >> 1)
		r := base + 4 + 6*m
		switch b := u16(t, r); {
		case b < int(g):
			i = m + 1
		case b > int(g):
			j = m
		default:
			return base + u32(t, r+2), true
		}
	}
	return 0, false
}

// hasCOLRv1 reports whether glyph g is a version 1 base glyph of f.
func (f *Font) hasCOLRv1(g uint16) bool {
	_, ok := f.colrBase(g)
	return ok
}

// colrRead reads COLR table t, remembering whether a read fell outside.
type colrRead struct {
	t   []byte
	bad bool
}

func (r *colrRead) in(o, n int) bool {
	if o < 0 || o+n > len(r.t) {
		r.bad = true
		return false
	}
	return true
}

func (r *colrRead) u8(o int) int {
	if !r.in(o, 1) {
		return 0
	}
	return int(r.t[o])
}

func (r *colrRead) u16(o int) int {
	if !r.in(o, 2) {
		return 0
	}
	return int(r.t[o])<<8 | int(r.t[o+1])
}

func (r *colrRead) i16(o int) float32 { return float32(int16(r.u16(o))) }

func (r *colrRead) u24(o int) int {
	if !r.in(o, 3) {
		return 0
	}
	return int(r.t[o])<<16 | int(r.t[o+1])<<8 | int(r.t[o+2])
}

func (r *colrRead) u32(o int) int {
	if !r.in(o, 4) {
		return 0
	}
	return int(uint32(r.t[o])<<24 | uint32(r.t[o+1])<<16 | uint32(r.t[o+2])<<8 | uint32(r.t[o+3]))
}

// f2 is the F2DOT14 at o.
func (r *colrRead) f2(o int) float32 { return float32(int16(r.u16(o))) / 16384 }

// fixed is the Fixed at o.
func (r *colrRead) fixed(o int) float32 {
	return float32(int32(uint32(r.u32(o)))) / 65536
}

// sub is the table at offset24 o from table at, which must not be null.
func (r *colrRead) sub(at, o int) int {
	v := r.u24(o)
	if v == 0 {
		r.bad = true
	}
	return at + v
}

// colrWalk walks a glyph's paint graph.
type colrWalk struct {
	f     *Font
	r     colrRead
	store int
	vmap  int
	// ids and depth are skrifa's Decycler: the paints entered, by offset.
	ids   [colrMaxDepth]int
	depth int
	stops []colrStop
}

const colrMaxDepth = 64

var (
	errCOLRCycle = errors.New("font: COLR paint cycle")
	errCOLRDepth = errors.New("font: COLR paint too deep")
)

// enter is Decycler::enter: it fails on a cycle, which it finds as
// skrifa does, comparing with the paint half as deep.
func (w *colrWalk) enter(id int) error {
	if w.depth >= colrMaxDepth {
		return errCOLRDepth
	}
	if w.depth != 0 && w.ids[w.depth/2] == id {
		return errCOLRCycle
	}
	w.ids[w.depth] = id
	w.depth++
	return nil
}

func (w *colrWalk) leave() { w.depth-- }

// paintCOLRv1 walks glyph g's version 1 paint graph at f's variation
// location into p, as skrifa's ColorGlyph::paint does. found reports
// whether g has one, ok whether it walked whole: a graph that fails
// stops where it fails, what it painted kept and its clips not popped.
func (f *Font) paintCOLRv1(g uint16, p colrPainter) (found, ok bool) {
	off, found := f.colrBase(g)
	if !found {
		return false, false
	}
	_, _, _, vmap, store := f.colrV1()
	w := &colrWalk{f: f, r: colrRead{t: f.colr}, store: store, vmap: vmap}
	box, hasBox := w.clipBox(g)
	if hasBox {
		p.pushClipBox(box)
	}
	err := w.enter(off)
	if err == nil {
		err = w.paint(p, off, 0)
		w.leave()
	}
	if err != nil {
		return true, false
	}
	if hasBox {
		p.popClip()
	}
	return true, true
}

// colrClipBox is glyph g's clip box, x_min y_min x_max y_max in font
// units at f's variation location, if it has one.
func (f *Font) colrClipBox(g uint16) ([4]float32, bool) {
	_, _, _, vmap, store := f.colrV1()
	w := &colrWalk{f: f, r: colrRead{t: f.colr}, store: store, vmap: vmap}
	return w.clipBox(g)
}

// clipBox is glyph g's clip box, x_min y_min x_max y_max in font units at
// the variation location, if it has one.
func (w *colrWalk) clipBox(g uint16) ([4]float32, bool) {
	_, _, clips, _, _ := w.f.colrV1()
	r := colrRead{t: w.f.colr}
	if clips == 0 {
		return [4]float32{}, false
	}
	n := r.u32(clips + 1)
	if r.bad || n > (len(r.t)-clips-5)/7 {
		return [4]float32{}, false
	}
	i, j := 0, n
	for i < j {
		m := int(uint(i+j) >> 1)
		c := clips + 5 + 7*m
		switch start, end := r.u16(c), r.u16(c+2); {
		case int(g) < start:
			j = m
		case int(g) > end:
			i = m + 1
		default:
			o := clips + r.u24(c+4)
			format := r.u8(o)
			b := [4]float32{r.i16(o + 1), r.i16(o + 3), r.i16(o + 5), r.i16(o + 7)}
			switch format {
			case 1:
			case 2:
				var d [4]float64
				w.deltas(d[:], r.u32(o+9))
				for k := range b {
					b[k] += float32(d[k])
				}
			default:
				return [4]float32{}, false
			}
			if r.bad {
				return [4]float32{}, false
			}
			return b, true
		}
	}
	return [4]float32{}, false
}

// deltas fills d with the deltas of variation indices base, base+1, …
// at the font's location, as skrifa's ColrInstance::var_deltas.
func (w *colrWalk) deltas(d []float64, base int) {
	clear(d)
	coords := w.f.coords
	if len(coords) == 0 || w.store == 0 || base == 0xFFFFFFFF {
		return
	}
	t := w.f.colr
	if w.store >= len(t) {
		return
	}
	s := t[w.store:]
	for i := range d {
		v := uint32(base) + uint32(i)
		outer, inner := int(v>>16), int(v&0xFFFF)
		if w.vmap != 0 {
			var ok bool
			if outer, inner, ok = colrIndex(t, w.vmap, v); !ok {
				continue
			}
		}
		d[i] = floatItemDelta(s, outer, inner, coords)
	}
}

// colrIndex is entry i of the DeltaSetIndexMap at offset m of t, the last
// entry for an i past them, as read-fonts' DeltaSetIndexMap::get.
func colrIndex(t []byte, m int, i uint32) (outer, inner int, ok bool) {
	if m+2 > len(t) {
		return 0, 0, false
	}
	format, entry := t[m], t[m+1]
	var count uint32
	p := m + 4
	switch format {
	case 0:
		if m+4 > len(t) {
			return 0, 0, false
		}
		count = uint32(u16(t, m+2))
	case 1:
		if m+6 > len(t) {
			return 0, 0, false
		}
		count, p = uint32(u32(t, m+2)), m+6
	default:
		return 0, 0, false
	}
	if count > 0 {
		i = min(i, count-1)
	} else {
		i = 0
	}
	size := int(entry>>4&3) + 1
	at := p + int(i)*size
	if at < p || at+size > len(t) || count == 0 {
		return 0, 0, false
	}
	e := 0
	for j := range size {
		e = e<<8 | int(t[at+j])
	}
	bits := uint(entry&0xF) + 1
	return int(uint16(e >> bits)), int(uint16(e & (1<<bits - 1))), true
}

// floatItemDelta is item (outer, inner) of item variation store s at
// coords, as read-fonts' compute_float_delta sums it, in float64.
func floatItemDelta(s []byte, outer, inner int, coords []int16) float64 {
	if len(s) < 8 {
		return 0
	}
	rl, n := u32(s, 2), u16(s, 6)
	if outer >= n || 8+4*n > len(s) || rl+4 > len(s) {
		return 0
	}
	do := u32(s, 8+4*outer)
	if do+6 > len(s) {
		return 0
	}
	d := s[do:]
	items, words, nreg := u16(d, 0), u16(d, 2), u16(d, 4)
	if inner >= items || 6+2*nreg > len(d) {
		return 0
	}
	long := words&0x8000 != 0
	words &= 0x7FFF
	ws, ss := 2, 1
	if long {
		ws, ss = 4, 2
	}
	p := 6 + 2*nreg + inner*(words*ws+max(nreg-words, 0)*ss)
	list := s[rl:]
	axes, regions := u16(list, 0), u16(list, 2)
	var acc float64
	for i := range nreg {
		sz := ss
		if i < words {
			sz = ws
		}
		if p+sz > len(d) {
			return acc
		}
		var v int32
		switch sz {
		case 1:
			v = int32(int8(d[p]))
		case 2:
			v = int32(int16(u16(d, p)))
		case 4:
			v = int32(uint32(u32(d, p)))
		}
		p += sz
		r := u16(d, 6+2*i)
		if r >= regions || 4+(r+1)*axes*6 > len(list) {
			return acc
		}
		acc += float64(float64(v) * float64(regionScalarF32(list[4+r*axes*6:], axes, coords)))
	}
	return acc
}

// regionScalarF32 is read-fonts' VariationRegion::compute_scalar_f32.
func regionScalarF32(reg []byte, axes int, coords []int16) float32 {
	scalar := float32(1)
	for a := range axes {
		c := reg[6*a:]
		peak := float32(int16(u16(c, 2))) / 16384
		if peak == 0 {
			continue
		}
		start, end := float32(int16(u16(c, 0)))/16384, float32(int16(u16(c, 4)))/16384
		if start > peak || peak > end || start < 0 && end > 0 {
			continue
		}
		var coord float32
		if a < len(coords) {
			coord = float32(coords[a]) / 16384
		}
		switch {
		case coord < start || coord > end:
			return 0
		case coord == peak:
			continue
		case coord < peak:
			scalar = float32(scalar*(coord-start)) / (peak - start)
		default:
			scalar = float32(scalar*(end-coord)) / (end - peak)
		}
	}
	return scalar
}

// varF2 is F2DOT14 v moved by delta, as read-fonts applies a float delta.
func varF2(v float32, delta float64) float32 { return v + float32(delta/16384) }

// varFixed is Fixed v moved by delta.
func varFixed(v float32, delta float64) float32 { return v + float32(delta/65536) }

// varFWord is FWORD or UFWORD v moved by delta.
func varFWord(v float32, delta float64) float32 { return v + float32(delta) }

// colorLine reads the color line at offset o, its stops variable if v,
// sorted by offset into w.stops, and returns its extend mode.
func (w *colrWalk) colorLine(o int, v bool) uint8 {
	r := &w.r
	extend := uint8(r.u8(o))
	n := r.u16(o + 1)
	w.stops = w.stops[:0]
	size := 6
	if v {
		size = 10
	}
	if !r.in(o+3, n*size) {
		return 0
	}
	var d [2]float64
	for i := range n {
		s := o + 3 + i*size
		st := colrStop{off: r.f2(s), idx: uint16(r.u16(s + 2)), alpha: r.f2(s + 4)}
		if v {
			w.deltas(d[:], r.u32(s+6))
			st.off, st.alpha = varF2(st.off, d[0]), varF2(st.alpha, d[1])
		}
		w.stops = append(w.stops, st)
	}
	stops := w.stops
	for i := 1; i < len(stops); i++ {
		for j := i; j > 0 && stops[j].off < stops[j-1].off; j-- {
			stops[j], stops[j-1] = stops[j-1], stops[j]
		}
	}
	if extend > 2 {
		extend = 0
	}
	return extend
}

// paint walks the paint at offset off, recursion depth deep.
func (w *colrWalk) paint(p colrPainter, off, depth int) error {
	if depth >= colrMaxDepth {
		return errCOLRDepth
	}
	r := &w.r
	format := r.u8(off)
	if r.bad {
		return errCOLR
	}
	var d [6]float64
	switch format {
	case 1:
		n, first := r.u8(off+1), r.u32(off+2)
		_, layers, _, _, _ := w.f.colrV1()
		if r.bad || layers == 0 {
			return errCOLR
		}
		count := r.u32(layers)
		for i := first; i < first+n; i++ {
			if i >= count {
				return errCOLR
			}
			lo := layers + r.u32(layers+4+4*i)
			if r.bad {
				return errCOLR
			}
			if err := w.enter(lo); err != nil {
				return err
			}
			err := w.paint(p, lo, depth+1)
			w.leave()
			if err != nil {
				return err
			}
		}
		return nil
	case 2, 3:
		b := colrBrush{kind: brushSolid, idx: uint16(r.u16(off + 1)), alpha: r.f2(off + 3)}
		if format == 3 {
			w.deltas(d[:1], r.u32(off+5))
			b.alpha = varF2(b.alpha, d[0])
		}
		if r.bad {
			return errCOLR
		}
		p.fill(&b)
		return nil
	case 4, 5:
		return w.linear(p, off, format == 5)
	case 6, 7:
		return w.radial(p, off, format == 7)
	case 8, 9:
		return w.sweep(p, off, format == 9)
	case 10:
		child, g := r.sub(off, off+1), uint16(r.u16(off+4))
		if r.bad {
			return errCOLR
		}
		c := &colrCollect{parent: p, g: g, ok: true}
		err := w.paint(c, child, depth+1)
		if !c.ok {
			p.pushClipGlyph(g)
			err = w.paint(p, child, depth+1)
			p.popClip()
		}
		return err
	case 11:
		g := uint16(r.u16(off + 1))
		if r.bad {
			return errCOLR
		}
		base, ok := w.f.colrBase(g)
		if !ok {
			return errCOLR
		}
		if err := w.enter(base); err != nil {
			return err
		}
		defer w.leave()
		box, hasBox := w.clipBox(g)
		if hasBox {
			p.pushClipBox(box)
		}
		err := w.paint(p, base, depth+1)
		if hasBox {
			p.popClip()
		}
		return err
	case 32:
		src, mode, back := r.sub(off, off+1), uint8(r.u8(off+4)), r.sub(off, off+5)
		if r.bad {
			return errCOLR
		}
		p.pushLayer(3)
		if err := w.paint(p, back, depth+1); err != nil {
			return err
		}
		p.pushLayer(mode)
		err := w.paint(p, src, depth+1)
		p.popLayer()
		p.popLayer()
		return err
	}
	if format < 12 || format > 31 {
		return errCOLR
	}
	child := r.sub(off, off+1)
	t, ok := w.transform(off, format)
	if r.bad || !ok {
		return errCOLR
	}
	p.pushTransform(t)
	err := w.paint(p, child, depth+1)
	p.popTransform()
	return err
}

// transform is the transform of PaintTransform … PaintVarSkewAroundCenter
// paint off of format, as skrifa's Transform::try_from has it.
func (w *colrWalk) transform(off, format int) (colrXform, bool) {
	r := &w.r
	v := format&1 == 1
	var d [6]float64
	t := colrIdentity
	switch format {
	case 12, 13:
		a := r.sub(off, off+4)
		t = colrXform{xx: r.fixed(a), yx: r.fixed(a + 4), xy: r.fixed(a + 8), yy: r.fixed(a + 12), dx: r.fixed(a + 16), dy: r.fixed(a + 20)}
		if v {
			w.deltas(d[:6], r.u32(a+24))
			t = colrXform{xx: varFixed(t.xx, d[0]), yx: varFixed(t.yx, d[1]), xy: varFixed(t.xy, d[2]),
				yy: varFixed(t.yy, d[3]), dx: varFixed(t.dx, d[4]), dy: varFixed(t.dy, d[5])}
		}
	case 14, 15:
		t.dx, t.dy = r.i16(off+4), r.i16(off+6)
		if v {
			w.deltas(d[:2], r.u32(off+8))
			t.dx, t.dy = varFWord(t.dx, d[0]), varFWord(t.dy, d[1])
		}
	case 16, 17, 18, 19, 20, 21, 22, 23:
		uniform := format >= 20
		var sx, sy float32
		o := off + 4
		if uniform {
			sx = r.f2(o)
			sy, o = sx, o+2
		} else {
			sx, sy, o = r.f2(o), r.f2(o+2), o+4
		}
		center := format == 18 || format == 19 || format == 22 || format == 23
		var cx, cy float32
		if center {
			cx, cy, o = r.i16(o), r.i16(o+2), o+4
		}
		if v {
			n := 1
			if !uniform {
				n = 2
			}
			if center {
				n += 2
			}
			w.deltas(d[:n], r.u32(o))
			k := 1
			if uniform {
				sx = varF2(sx, d[0])
				sy = sx
			} else {
				sx, sy, k = varF2(sx, d[0]), varF2(sy, d[1]), 2
			}
			if center {
				cx, cy = varFWord(cx, d[k]), varFWord(cy, d[k+1])
			}
		}
		t.xx, t.yy = sx, sy
		if center {
			t.dx, t.dy = cx-float32(sx*cx), cy-float32(sy*cy)
		}
	case 24, 25, 26, 27:
		a := r.f2(off + 4)
		center := format >= 26
		var cx, cy float32
		o := off + 6
		if center {
			cx, cy, o = r.i16(o), r.i16(o+2), o+4
		}
		if v {
			w.deltas(d[:3], r.u32(o))
			a = varF2(a, d[0])
			if center {
				cx, cy = varFWord(cx, d[1]), varFWord(cy, d[2])
			}
		}
		sin, cos := sinCos32(radians32(float32(a * 180)))
		t = colrXform{xx: cos, xy: -sin, yx: sin, yy: cos}
		if center {
			t.dx = float32(sin*cy) + float32((1-cos)*cx)
			t.dy = float32(-sin*cx) + float32((1-cos)*cy)
		}
	case 28, 29, 30, 31:
		ax, ay := r.f2(off+4), r.f2(off+6)
		center := format >= 30
		var cx, cy float32
		o := off + 8
		if center {
			cx, cy, o = r.i16(o), r.i16(o+2), o+4
		}
		if v {
			w.deltas(d[:4], r.u32(o))
			ax, ay = varF2(ax, d[0]), varF2(ay, d[1])
			if center {
				cx, cy = varFWord(cx, d[2]), varFWord(cy, d[3])
			}
		}
		tx := float32(math.Tan(float64(radians32(float32(ax * 180)))))
		ty := float32(math.Tan(float64(radians32(float32(ay * 180)))))
		t = colrXform{xx: 1, xy: -tx, yx: ty, yy: 1}
		if center {
			t.dx, t.dy = float32(tx*cy), float32(-ty*cx)
		}
	}
	return t, true
}

// radians32 is Rust's f32::to_radians.
func radians32(deg float32) float32 { return deg * radsPerDeg }

// radsPerDeg is Rust's f32 PI / 180.0.
var radsPerDeg = func() float32 {
	pi := float32(math.Pi)
	return pi / 180
}()

// sinCos32 is the sine and cosine of x rounded to float32, as libm's
// sinf and cosf give them.
func sinCos32(x float32) (float32, float32) {
	s, c := math.Sincos(float64(x))
	return float32(s), float32(c)
}

// linear walks a PaintLinearGradient, or PaintVarLinearGradient if v.
func (w *colrWalk) linear(p colrPainter, off int, v bool) error {
	r := &w.r
	line := r.sub(off, off+1)
	pt := [6]float32{r.i16(off + 4), r.i16(off + 6), r.i16(off + 8), r.i16(off + 10), r.i16(off + 12), r.i16(off + 14)}
	if v {
		var d [6]float64
		w.deltas(d[:], r.u32(off+16))
		for i := range pt {
			pt[i] = varFWord(pt[i], d[i])
		}
	}
	if r.bad {
		return errCOLR
	}
	extend := w.colorLine(line, v)
	if r.bad {
		return errCOLR
	}
	x0, y0, x1, y1, x2, y2 := pt[0], pt[1], pt[2], pt[3], pt[4], pt[5]
	cross := func(ax, ay, bx, by float32) float32 { return float32(ax*by) - float32(ay*bx) }
	if x1 == x0 && y1 == y0 || x2 == x0 && y2 == y0 || cross(x1-x0, y1-y0, x2-x0, y2-y0) == 0 {
		if len(w.stops) > 0 {
			p.fill(&colrBrush{kind: brushSolid, idx: w.stops[0].idx, alpha: w.stops[0].alpha})
		}
		return nil
	}
	// p3 is p0 plus p0p1 projected onto the perpendicular to p0p2.
	px, py := y2-y0, -(x2 - x0)
	vx, vy := x1-x0, y1-y0
	var qx, qy float32
	if l := float32(math.Sqrt(float64(float32(px*px) + float32(py*py)))); l != 0 {
		s := (float32(vx*px) + float32(vy*py)) / l
		qx, qy = float32(px/l)*s, float32(py/l)*s
	}
	x3, y3 := x0+qx, y0+qy
	if len(w.stops) == 0 {
		return nil
	}
	stops, ok := w.spread(extend)
	if !ok {
		return nil
	}
	first, last := w.stops[0].off, stops.last
	if stops.rng != 1 || first != 0 {
		dx, dy := x3-x0, y3-y0
		x3, y3 = x0+float32(dx*last), y0+float32(dy*last)
		x0, y0 = x0+float32(dx*first), y0+float32(dy*first)
		w.rescale(first, stops.rng)
	}
	p.fill(&colrBrush{kind: brushLinear, extend: extend, p: [6]float32{x0, y0, x3, y3}, stops: w.stops})
	return nil
}

// colrRange is a color line's first and last offsets' span and its last
// offset, before an extra stop Pad may add.
type colrRange struct{ rng, last float32 }

// spread is the span of w.stops, with the stop Pad adds after the last
// where they all share an offset; ok is false where skrifa draws nothing.
func (w *colrWalk) spread(extend uint8) (colrRange, bool) {
	first, last := w.stops[0], w.stops[len(w.stops)-1]
	rng := last.off - first.off
	if rng == 0 {
		if extend != 0 {
			return colrRange{}, false
		}
		extra := last
		extra.off++
		w.stops = append(w.stops, extra)
		rng = 1
	}
	return colrRange{rng: rng, last: last.off}, true
}

// rescale maps the stops' offsets from [first, first+rng] to [0, 1].
func (w *colrWalk) rescale(first, rng float32) {
	k := 1 / rng
	for i := range w.stops {
		w.stops[i].off = (w.stops[i].off - first) * k
	}
}

// radial walks a PaintRadialGradient, or PaintVarRadialGradient if v.
func (w *colrWalk) radial(p colrPainter, off int, v bool) error {
	r := &w.r
	line := r.sub(off, off+1)
	pt := [6]float32{r.i16(off + 4), r.i16(off + 6), float32(r.u16(off + 8)), r.i16(off + 10), r.i16(off + 12), float32(r.u16(off + 14))}
	if v {
		var d [6]float64
		w.deltas(d[:], r.u32(off+16))
		for i := range pt {
			pt[i] = varFWord(pt[i], d[i])
		}
	}
	if r.bad {
		return errCOLR
	}
	extend := w.colorLine(line, v)
	if r.bad {
		return errCOLR
	}
	if len(w.stops) == 0 {
		return nil
	}
	x0, y0, r0, x1, y1, r1 := pt[0], pt[1], pt[2], pt[3], pt[4], pt[5]
	stops, ok := w.spread(extend)
	if !ok {
		return nil
	}
	first, last := w.stops[0].off, stops.last
	if stops.rng != 1 || first != 0 {
		dx, dy, dr := x1-x0, y1-y0, r1-r0
		x1, y1 = x0+float32(dx*last), y0+float32(dy*last)
		x0, y0 = x0+float32(dx*first), y0+float32(dy*first)
		r1 = r0 + float32(dr*last)
		r0 += float32(dr * first)
		w.rescale(first, stops.rng)
	}
	p.fill(&colrBrush{kind: brushRadial, extend: extend, p: [6]float32{x0, y0, r0, x1, y1, r1}, stops: w.stops})
	return nil
}

// sweep walks a PaintSweepGradient, or PaintVarSweepGradient if v.
func (w *colrWalk) sweep(p colrPainter, off int, v bool) error {
	r := &w.r
	line := r.sub(off, off+1)
	cx, cy, a0, a1 := r.i16(off+4), r.i16(off+6), r.f2(off+8), r.f2(off+10)
	if v {
		var d [4]float64
		w.deltas(d[:], r.u32(off+12))
		cx, cy, a0, a1 = varFWord(cx, d[0]), varFWord(cy, d[1]), varF2(a0, d[2]), varF2(a1, d[3])
	}
	if r.bad {
		return errCOLR
	}
	extend := w.colorLine(line, v)
	if r.bad {
		return errCOLR
	}
	start, end := float32(a0*180)+180, float32(a1*180)+180
	sector := end - start
	if len(w.stops) == 0 {
		return nil
	}
	first, last := w.stops[0].off, w.stops[len(w.stops)-1].off
	s0, s1 := start+float32(sector*first), start+float32(sector*last)
	stops, ok := w.spread(extend)
	if !ok {
		return nil
	}
	w.rescale(first, stops.rng)
	s0, s1 = 360-s0, 360-s1
	if s0 >= s1 {
		s0, s1 = s1, s0
		st := w.stops
		for i, j := 0, len(st)-1; i < j; i, j = i+1, j-1 {
			st[i], st[j] = st[j], st[i]
		}
		for i := range st {
			st[i].off = 1 - st[i].off
		}
	}
	if s0 == s1 && extend != 0 {
		return nil
	}
	p.fill(&colrBrush{kind: brushSweep, extend: extend, p: [6]float32{cx, cy, s0, s1}, stops: w.stops})
	return nil
}

// colrCollect is skrifa's CollectFillGlyphPainter: under a PaintGlyph, it
// passes fills on as fills of the glyph while the paint below has no
// clip or layer, gathering its transforms into the brush's.
type colrCollect struct {
	parent colrPainter
	g      uint16
	t      colrXform
	hasT   bool
	ok     bool
}

func (c *colrCollect) pushTransform(t colrXform) {
	if !c.ok {
		return
	}
	if c.hasT {
		c.t = c.t.mul(t)
	} else {
		c.t, c.hasT = t, true
	}
}

func (c *colrCollect) popTransform() {}

func (c *colrCollect) fill(b *colrBrush) {
	if !c.ok {
		return
	}
	if c.hasT {
		t := c.t
		c.parent.fillGlyph(c.g, &t, b)
		return
	}
	c.parent.fillGlyph(c.g, nil, b)
}

// fillGlyph is ColorPainter's default fill_glyph, whose clip ends the
// collecting.
func (c *colrCollect) fillGlyph(uint16, *colrXform, *colrBrush) { c.ok = false }

func (c *colrCollect) pushClipGlyph(uint16)   { c.ok = false }
func (c *colrCollect) pushClipBox([4]float32) { c.ok = false }
func (c *colrCollect) popClip()               { c.ok = false }
func (c *colrCollect) pushLayer(uint8)        { c.ok = false }
func (c *colrCollect) popLayer()              { c.ok = false }
