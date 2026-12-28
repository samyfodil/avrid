package paint

import (
	"math"
	"unsafe"

	"github.com/samyfodil/avrid/kern"
	"github.com/samyfodil/avrid/layout"
	"github.com/samyfodil/avrid/pagemem"
)

// rrect is a rounded rectangle in canvas pixels.
type rrect struct {
	x0, y0, x1, y1 float32
	r              [4][2]float32
}

// span is the part of the horizontal line at y inside q.
func (q *rrect) span(y float32) (l, r float32, ok bool) {
	if y <= q.y0 || y >= q.y1 {
		return 0, 0, false
	}
	l, r = q.x0, q.x1
	in := func(c [2]float32, d float32) float32 {
		d /= c[1]
		return mul32(c[0], 1-float32(math.Sqrt(float64(1-mul32(d, d)))))
	}
	if c := q.r[0]; y < q.y0+c[1] {
		l = q.x0 + in(c, q.y0+c[1]-y)
	}
	if c := q.r[3]; y > q.y1-c[1] {
		l = max(l, q.x0+in(c, y-q.y1+c[1]))
	}
	if c := q.r[1]; y < q.y0+c[1] {
		r = q.x1 - in(c, q.y0+c[1]-y)
	}
	if c := q.r[2]; y > q.y1-c[1] {
		r = min(r, q.x1-in(c, y-q.y1+c[1]))
	}
	return l, r, l < r
}

// straight reports whether the row [y, y+1) crosses no corner of q: it is
// wholly outside q, or inside from x0 to x1.
func (q *rrect) straight(y float32) bool {
	return y+1 <= q.y0 || y >= q.y1 ||
		y >= q.y0+max(q.r[0][1], q.r[1][1]) && y+1 <= q.y1-max(q.r[2][1], q.r[3][1])
}

// fillSpan paints row with color, blended as fr's pipeline blends it.
func fillSpan(row []byte, color uint32, fr *frame) {
	switch {
	case color>>24 == 0xff:
		kern.Fill(row, color)
	case fr != nil && fr.lowp:
		for len(row) > 0 {
			n := min(len(row)/4, len(opaque))
			kern.BlendMaskLowp(row, opaque[:n], color)
			row = row[4*n:]
		}
	case fr != nil && fr.pipe:
		for len(row) > 0 {
			n := min(len(row)/4, len(opaque))
			kern.BlendRect(row, 0, opaque[:n], 0, n, 1, color)
			row = row[4*n:]
		}
	default:
		kern.BlitSpan(row, color)
	}
}

// filler is what a shape is painted with: its command's color, a
// gradient g, or an image im with pixels pix, tiled.
type filler struct {
	c   *layout.Cmd
	sh  *layout.Shape
	g   *layout.Gradient
	kg  *kern.Grad
	im  *layout.Image
	pix []byte
	// tiled says whether the shape is drawn on the page's canvas, in
	// tiles, rather than in a layer, or in a layer Skia saves.
	tiled bool
	fr    *frame
	// sv is the layer the shape is drawn in if Skia saves it.
	sv *saved
}

// origin is the column and row of the first pixel of the bitmap Skia
// draws pixel (x, y) of f's shape into, both from the band's: its
// tile's when f is drawn in tiles, else 0, or the corner of the layer
// Skia saves there if that is further.
func (f *filler) origin(x, y int) (ox, oy int) {
	if !f.tiled {
		return 0, 0
	}
	g, s := &f.fr.grid, f.fr.shift
	ox, oy = g.TileOrigin(0, x+s[0])-s[0], g.TileOrigin(1, y+s[1])-s[1]
	if f.sv != nil && f.sv.in(f.fr, x, y) {
		ox, oy = max(ox, int(f.sv.end.X)), max(oy, int(f.sv.end.Y))
	}
	return ox, oy
}

// colors writes the premultiplied colors of the pixels from column x on row
// y into dst.
func (f *filler) colors(dst []byte, x, y int) {
	if f.g != nil {
		gradientColors(f.g, f.kg, f.sh, f.c, dst, x, y, f.fr, f.sv)
	} else {
		clear(dst)
		imageOver(f, dst, x, y)
	}
}

// span paints row, the pixels from column x on row y; rgba is scratch.
func (f *filler) span(row, rgba []byte, x, y int) {
	switch {
	case f.g != nil:
		gradientSpan(f.g, f.kg, f.sh, f.c, row, rgba, x, y, f.fr, f.sv)
	case f.im != nil:
		imageOver(f, row, x, y)
	default:
		fillSpan(row, f.c.Color, f.fr)
	}
}

// shape draws a CmdShape's rows r0..r1, columns x0..x1, with f. Rows that
// cross a corner are sampled at four heights; acc and mask hold a row's
// coverage, and rgba its colors.
func shape(f *filler, mem *pagemem.Memory, dst []byte, stride, y0, x0, x1, r0, r1 int, acc []uint16, mask, rgba []byte) {
	c, sh := f.c, f.sh
	plain := f.g == nil && f.im == nil
	if !plain {
		x0, x1 = max(x0, int(c.X+sh.Lim[0])), min(x1, int(c.X+sh.Lim[2]))
		r0, r1 = max(r0, int(c.Y+sh.Lim[1])), min(r1, int(c.Y+sh.Lim[3]))
		if x0 >= x1 || r0 >= r1 {
			return
		}
	}
	fill := func(row []byte, x, y int) { f.span(row, rgba, x, y) }
	out := rrect{float32(c.X), float32(c.Y), float32(c.X + c.W), float32(c.Y + c.H), sh.R}
	hole := rrect{out.x0 + float32(sh.In[3]), out.y0 + float32(sh.In[0]), out.x1 - float32(sh.In[1]), out.y1 - float32(sh.In[2]), sh.HR}
	holed := sh.Hole != 0 && hole.x0 < hole.x1 && hole.y0 < hole.y1
	n := x1 - x0
	acc, mask = acc[:n], mask[:n]
	bleed, aa := sh.Bleed != [4]float32{}, sh.AARect[2] > sh.AARect[0]
	in := [4]float32{out.x0 + sh.Bleed[3], out.y0 + sh.Bleed[0], out.x1 - sh.Bleed[1], out.y1 - sh.Bleed[2]}
	var rect [4]int32
	if aa {
		o := [4]float32{out.x0, out.y0, out.x0, out.y0}
		for i, v := range sh.AARect {
			rect[i] = (int32(float32(v+o[i])*65536) + 0x80) >> 8
		}
	}
	cut := func(y int, mask []byte) {
		if bleed {
			cutRow(&in, y, x0, mask)
		}
		if aa {
			antiRectRow(rect, y, x0, mask)
		}
	}
	for y := r0; y < r1; y++ {
		row := dst[(y-y0)*stride+4*x0 : (y-y0)*stride+4*x1]
		fy := float32(y)
		flat := out.straight(fy) && (!holed || hole.straight(fy))
		if flat && sh.Sides == 0 && !bleed && !aa {
			l, r, _ := out.span(fy + 0.5)
			a, b := max(int(l), x0), min(int(r), x1)
			if holed {
				if hl, hr, ok := hole.span(fy + 0.5); ok {
					ha, hb := max(int(hl), a), min(int(hr), b)
					if ha < hb {
						if a < ha {
							fill(row[4*(a-x0):4*(ha-x0)], a, y)
						}
						a = max(a, hb)
					}
				}
			}
			if a < b {
				fill(row[4*(a-x0):4*(b-x0)], a, y)
			}
			continue
		}
		if sh.Tiles != 0 {
			two := unsafe.Slice((*byte)(unsafe.Pointer(unsafe.SliceData(acc))), n)
			tileRow(sh, c, mem, &hole, holed, y, x0, mask, two)
			cut(y, mask)
			lo, hi := n, 0
			for i, m := range mask {
				if m != 0 && sh.Sides != 0 && !sh.Nearest(out.x0, out.y0, out.x1, out.y1, float32(x0+i)+0.5, fy+0.5) {
					mask[i], m = 0, 0
				}
				if m != 0 {
					lo, hi = min(lo, i), i+1
				}
			}
			switch starts := f.startsRow(mem, y); {
			case plain && lo < hi:
				blitMask(f, row[4*lo:4*hi], mask[lo:hi], two[lo:hi])
			case plain:
			case starts != nil && lo < hi:
				imageRuns(f, row[4*lo:4*hi], mask[lo:hi], starts, x0+lo, y)
			default:
				coverRow(f, row, mask, rgba, plain, x0, y, lo, hi)
			}
			continue
		}
		clear(acc)
		steps, weight := 4, float32(64)
		if flat {
			steps, weight = 1, 255
		}
		add := func(a, b float32) {
			a, b = max(a, float32(x0)), min(b, float32(x1))
			if b <= a {
				return
			}
			ia, ib := int(a), int(b)
			if ia == ib {
				acc[ia-x0] += uint16(weight * (b - a))
				return
			}
			acc[ia-x0] += uint16(weight * (float32(ia+1) - a))
			for i := ia + 1; i < ib; i++ {
				acc[i-x0] += uint16(weight)
			}
			if ib < x1 {
				acc[ib-x0] += uint16(weight * (b - float32(ib)))
			}
		}
		for s := range steps {
			yy := fy + (float32(s)+0.5)/float32(steps)
			l, r, ok := out.span(yy)
			if !ok {
				continue
			}
			if holed {
				if hl, hr, ok := hole.span(yy); ok {
					add(l, hl)
					add(hr, r)
					continue
				}
			}
			add(l, r)
		}
		lo, hi := n, 0
		for i, v := range acc {
			m := byte(min(v, 255))
			if m != 0 && sh.Sides != 0 && !sh.Nearest(out.x0, out.y0, out.x1, out.y1, float32(x0+i)+0.5, fy+0.5) {
				m = 0
			}
			mask[i] = m
		}
		cut(y, mask)
		for i, m := range mask {
			if m != 0 {
				lo, hi = min(lo, i), i+1
			}
		}
		coverRow(f, row, mask, rgba, plain, x0, y, lo, hi)
	}
}

// cutRow limits mask, the coverage of row y from column x0, to how much
// of each pixel the rectangle in covers.
func cutRow(in *[4]float32, y, x0 int, mask []byte) {
	fy := min(float32(y+1), in[3]) - max(float32(y), in[1])
	for i := range mask {
		x := float32(x0 + i)
		fx := min(x+1, in[2]) - max(x, in[0])
		v := byte(0)
		if fx > 0 && fy > 0 {
			v = byte(mul32(mul32(min(fx, 1), min(fy, 1)), 255) + 0.5)
		}
		mask[i] = min(mask[i], v)
	}
}

// antiRectRow limits mask, the coverage of row y from column x0, to how
// SkScan::AntiFillRect covers each pixel of the rectangle r, its sides in
// 256ths of a pixel (FDot8): a row it crosses partly has its coverage a,
// which scales that of the row's partly covered pixels.
func antiRectRow(r [4]int32, y, x0 int, mask []byte) {
	l, t, rt, b := r[0], r[1], r[2], r[3]
	a := int32(-1)
	switch top, yy := t>>8, int32(y); {
	case l >= rt || t >= b:
		clear(mask)
		return
	case yy == top && top == (b-1)>>8:
		a = b - t - 1
	case yy == top && t&0xff != 0:
		a = 256 - t&0xff
	case yy == b>>8 && b&0xff != 0:
		a = b & 0xff
	case yy < top || yy >= b>>8:
		clear(mask)
		return
	}
	left, right := l>>8, (rt-1)>>8
	for i := range mask {
		x := int32(x0 + i)
		var v int32
		switch {
		case x < left || x > right:
		case left == right && a < 0:
			v = rt - l - 1
		case left == right:
			v = a * (rt - l) >> 8
		case x == left && l&0xff != 0:
			v = 256 - l&0xff
		case x == right && rt&0xff != 0:
			v = rt & 0xff
		default:
			v = 255
			if a >= 0 {
				v = a
			}
		}
		if a >= 0 && left != right && (x == left && l&0xff != 0 || x == right && rt&0xff != 0) {
			v = a * v >> 8
		}
		mask[i] = min(mask[i], byte(v))
	}
}

// blitMask blends f's color into row through coverage mask, and two if
// not nil, as Skia's legacy blitter does, or its lowp raster pipeline in
// a frame it draws through that.
func blitMask(f *filler, row, mask, two []byte) {
	if f.fr != nil && f.fr.lowp {
		kern.BlendMaskLowp(row, mask, f.c.Color)
		return
	}
	kern.BlitMask(row, mask, two, f.c.Color)
}

// coverRow paints row, the pixels from column x0 on row y, with f through
// coverage mask, which is zero outside [lo, hi).
func coverRow(f *filler, row, mask, rgba []byte, plain bool, x0, y, lo, hi int) {
	switch {
	case lo >= hi:
	case plain:
		blitMask(f, row[4*lo:4*hi], mask[lo:hi], nil)
	case f.g != nil && f.g.Blend != 0 && f.sh.Repeated == 0:
		gradientBlend(f.g, f.sh, f.c, row[4*lo:4*hi], mask[lo:hi], rgba, x0+lo, y, f.fr, f.sv)
	case f.g != nil && f.sh.Repeated == 0 && f.g.Flat == layout.FlatBytes && (f.kg == nil || f.kg.Faded == 0):
		kern.BlendMaskLowpPremul(row[4*lo:4*hi], mask[lo:hi], f.g.FlatColor)
	case f.g != nil && f.kg != nil && f.sh.Repeated == 0:
		// In floats, as Skia draws a gradient; a repeated one is drawn
		// from its tile's pixels.
		seg, cov := row[4*lo:4*hi], mask[lo:hi]
		ts := floats(rgba[:len(seg)])
		gradientTs(f.g, f.sh, f.c, ts, x0+lo, y, f.fr)
		d := newDither(f.g, f.sh, f.c, x0+lo, y, f.fr, f.sv)
		var ds [256]float32
		for i := 0; i < len(ts); i += len(ds) {
			n := min(len(ds), len(ts)-i)
			d.fill(ds[:n])
			kern.GradientCoverRow(seg[4*i:4*(i+n)], ts[i:i+n], ds[:n], cov[i:i+n], f.kg)
		}
	case f.im != nil && f.sh.Rep&layout.RepFloat != 0:
		// Skia scales the samples by the coverage in floats.
		pipeRepeat(f, row[4*lo:4*hi], x0+lo, y, mask[lo:hi])
	case f.g != nil && f.sh.Repeated == 0:
		gradientCovered(f.g, f.sh, f.c, row[4*lo:4*hi], mask[lo:hi], rgba, x0+lo, y, f.fr, f.sv)
	default:
		src := rgba[:4*(hi-lo)]
		f.colors(src, x0+lo, y)
		for i, m := range mask[lo:hi] {
			if m != 255 {
				p := src[4*i : 4*i+4]
				for k := range p {
					p[k] = byte((uint32(p[k])*uint32(m) + 127) / 255)
				}
			}
		}
		kern.Composite(row[4*lo:4*hi], src, 255)
	}
}

// tileRow writes into mask the coverage of shape sh, command c, of the
// pixels from column x0 on row y: its corner tiles' where they reach, and
// elsewhere whole pixels inside its box and outside its hole.
func tileRow(sh *layout.Shape, c *layout.Cmd, mem *pagemem.Memory, hole *rrect, holed bool, y, x0 int, mask, two []byte) {
	clear(two)
	bx0, bx1 := int(c.X), int(c.X+c.W)
	hx0, hx1 := bx1, bx1
	if holed && float32(y) >= hole.y0 && float32(y) < hole.y1 {
		hx0, hx1 = int(hole.x0), int(hole.x1)
	}
	if y >= int(c.Y) && y < int(c.Y+c.H) {
		boxMask(mask, x0, bx0, bx1, hx0, hx1)
	} else {
		clear(mask)
	}
	off := sh.Tiles
	for i := range 4 {
		tw, th := int(sh.TW[i]), int(sh.TH[i])
		if tw == 0 {
			continue
		}
		tx, ty := bx0, int(c.Y)
		if i == 1 || i == 2 {
			tx = bx1 - tw
		}
		if i >= 2 {
			ty = int(c.Y+c.H) - th
		}
		if y >= ty && y < ty+th {
			a, b := max(tx, x0), min(tx+tw, x0+len(mask))
			if a < b {
				at := off + uint32((y-ty)*tw+a-tx)
				copy(mask[a-x0:b-x0], mem.Slice(at, uint32(b-a)))
				if sh.Two != 0 {
					copy(two[a-x0:b-x0], mem.Slice(sh.Two+at-sh.Tiles, uint32(b-a)))
				}
			}
		}
		off += uint32(tw * th)
	}
}

// boxMask sets mask, the row from column x0, to 255 in columns bx0..bx1
// outside the hole hx0..hx1, and to 0 elsewhere.
func boxMask(mask []byte, x0, bx0, bx1, hx0, hx1 int) {
	clear(mask)
	lo, hi := max(bx0-x0, 0), min(bx1-x0, len(mask))
	for a := lo; a < hi; {
		a += copy(mask[a:hi], opaque)
	}
	if hl, hh := max(hx0-x0, lo), min(hx1-x0, hi); hl < hh {
		clear(mask[hl:hh])
	}
}

// gradientSpan paints row, the pixels from column x on row y, with g, in
// layer sv if Skia saves it.
func gradientSpan(g *layout.Gradient, kg *kern.Grad, sh *layout.Shape, c *layout.Cmd, row, rgba []byte, x, y int, fr *frame, sv *saved) {
	if g.Blend != 0 {
		gradientBlend(g, sh, c, row, nil, rgba, x, y, fr, sv)
		return
	}
	if p, ok := flatBytes(g, kg); ok {
		if p>>24 == 0xff {
			kern.Fill(row, p)
			return
		}
		for len(row) > 0 {
			n := min(len(row)/4, len(opaque))
			kern.BlendMaskLowpPremul(row, opaque[:n], p)
			row = row[4*n:]
		}
		return
	}
	if g.Opaque != 0 && (kg == nil || kg.Faded == 0) {
		gradientColors(g, kg, sh, c, row, x, y, fr, sv)
		return
	}
	ts := floats(rgba[:len(row)])
	gradientTs(g, sh, c, ts, x, y, fr)
	d := newDither(g, sh, c, x, y, fr, sv)
	if kg != nil {
		kernGradient(row, ts, kg, &d, true)
		return
	}
	for i, t := range ts {
		layout.SrcOver(row[4*i:4*i+4], g.Float(t, d.x, d.y))
		d.next()
	}
}

// gradientBlend draws g over row, the pixels from column x on row y, in
// its blend mode, each pixel lerped by its coverage in cov, if not nil.
func gradientBlend(g *layout.Gradient, sh *layout.Shape, c *layout.Cmd, row, cov, rgba []byte, x, y int, fr *frame, sv *saved) {
	ts := floats(rgba[:len(row)])
	gradientTs(g, sh, c, ts, x, y, fr)
	d := newDither(g, sh, c, x, y, fr, sv)
	for i, t := range ts {
		k := float32(1)
		if cov != nil {
			k = float32(cov[i]) * (1.0 / 255)
		}
		if k != 0 {
			kern.BlendOverF(row[4*i:4*i+4], g.Float(t, d.x, d.y), uint8(g.Blend), k)
		}
		d.next()
	}
}

// flatBytes is the color Skia's lowp pipeline draws Flat gradient g in,
// premultiplied in bytes, unless it draws g in floats, as it does one
// faded by an opacity.
func flatBytes(g *layout.Gradient, kg *kern.Grad) (uint32, bool) {
	return g.FlatColor, g.Flat == layout.FlatBytes && (kg == nil || kg.Faded == 0)
}

// kernGradient runs kg's kernel over the pixels of row at positions ts,
// dithered from d on, storing or, if over, drawing over them. ts may be
// row's own bytes.
func kernGradient(row []byte, ts []float32, kg *kern.Grad, d *dither, over bool) {
	var ds [256]float32
	for i := 0; i < len(ts); i += len(ds) {
		n := min(len(ds), len(ts)-i)
		d.fill(ds[:n])
		kern.GradientRow(row[4*i:4*(i+n)], ts[i:i+n], ds[:n], kg, over)
	}
}

// gradCache is the kernel's form of the last gradient asked for, by its
// reference in page memory.
type gradCache struct {
	ref pagemem.Ref
	ok  bool
	kg  kern.Grad
}

// get is g in the form kern.GradientRow takes, or nil if it cannot take
// g: its colors convert from a color space other than Oklab, or it has
// over kern.MaxGradStops stops.
func (k *gradCache) get(ref pagemem.Ref, g *layout.Gradient) *kern.Grad {
	if ref != k.ref {
		k.ref = ref
		k.ok = g.Kernel()
		if k.ok {
			k.fill(g)
		}
	}
	if !k.ok {
		return nil
	}
	return &k.kg
}

func (k *gradCache) fill(g *layout.Gradient) {
	kg := &k.kg
	*kg = kern.Grad{Stage: g.Stage, N: g.N, Unpremul: g.Unpremul, Opaque: g.Opaque}
	if g.Space != 0 {
		kg.Space = kern.GradOklab
	}
	switch {
	case g.Repeat != 0:
		kg.Wrap = kern.GradRepeat
	case g.Stage != layout.StageAny:
		kg.Wrap = kern.GradClamp
	}
	stops := min(int(g.N), kern.MaxGradStops)
	if g.Stage == layout.StageTwo {
		stops = 1
	}
	for l := range 8 {
		kg.T0[l], kg.K[l], kg.Steps[l] = g.T0, g.K, float32(g.N-1)
		for j := range stops {
			kg.Ts[j][l] = g.Ts[j]
			for ch := range 4 {
				kg.F[ch][j], kg.B[ch][j] = g.F[j][ch], g.B[j][ch]
			}
		}
	}
}

// dither steps through the pixel coordinates Skia dithers a gradient
// with: those of the bitmap Chrome draws in, a tile or a layer Skia saves
// in it, sv, or, where Blink repeats a background's tile, those of the
// tile, which it draws into an image of its own to repeat. Skia's dither
// stage (SkRasterPipeline's dither) takes the column and row in that
// bitmap, from its corner, which in a layer reaching left of the page is
// at a negative page column.
type dither struct {
	x, y, w int // w is the width of a repeated tile, 0 outside one
	flat    bool
	page    int // the page column, outside a repeated tile
	fr      *frame
	sv      *saved
	row     int // the frame's row
}

func newDither(g *layout.Gradient, sh *layout.Shape, c *layout.Cmd, x, y int, fr *frame, sv *saved) dither {
	if sh.Repeated == 0 {
		px, py := x+fr.org[0], y+fr.org[1]
		d := dither{page: px, fr: fr, sv: sv, row: y, flat: g.Flat != 0}
		d.x, d.y = px-d.origin(px, 0), py-d.origin(py, 1)
		return d
	}
	t := &sh.Tile
	tw, th := int(t[2]), int(t[3])
	return dither{x: wrap(x-int(c.X)-int(t[0]), tw), y: wrap(y-int(c.Y)-int(t[1]), th), w: tw, fr: fr, flat: g.Flat != 0}
}

// offsets is the dither offsets of d's row.
func (d *dither) offsets() *[8]float32 {
	if d.flat {
		return &layout.NoDither
	}
	return layout.DitherRow(d.y)
}

// origin is the first page column, or row, of the bitmap Skia draws the
// pixel at page column d.page in: its tile's, or the corner of the layer
// Skia saves in that tile if that is further.
func (d *dither) origin(v, axis int) int {
	o := d.fr.origin(v, axis)
	if sv := d.sv; sv != nil && sv.in(d.fr, d.page-d.fr.org[0], d.row) {
		o = max(o, int([2]int32{sv.end.X, sv.end.Y}[axis])+d.fr.org[axis])
	}
	return o
}

func (d *dither) next() {
	if d.w == 0 {
		d.page++
		d.x = d.page - d.origin(d.page, 0)
	} else if d.x++; d.x == d.w {
		d.x = 0
	}
}

// fill sets ds to the dither offsets from d on, and steps d past them.
func (d *dither) fill(ds []float32) { ditherFill(d, ds, d.offsets()) }

// ditherFill sets out[i] to by[k], k the dither column of the pixel i
// from d on, mod 8, and steps d past them: d.x counts up by one until the
// page column enters another tile, or the repeated tile wraps.
func ditherFill[T any](d *dither, out []T, by *[8]T) {
	for i := 0; i < len(out); {
		n := d.w - d.x
		if d.w == 0 {
			n = d.fr.grid.TileCoreEnd(0, d.page) - d.page
		}
		n = min(n, len(out)-i)
		var pat [8]T
		for j := range pat {
			pat[j] = by[(d.x+j)&7]
		}
		seg := out[i : i+n]
		for len(seg) >= 8 {
			*(*[8]T)(seg) = pat
			seg = seg[8:]
		}
		copy(seg, pat[:])
		i += n
		if d.w == 0 {
			d.page += n
			d.x = d.page - d.fr.origin(d.page, 0)
		} else if d.x += n; d.x == d.w {
			d.x = 0
		}
	}
}

// floats is b's bytes as float32s.
func floats(b []byte) []float32 {
	return unsafe.Slice((*float32)(unsafe.Pointer(unsafe.SliceData(b))), len(b)/4)
}

// gradientColors writes g's premultiplied colors for the pixels from
// column x on row y into dst, in layer sv if Skia saves it.
func gradientColors(g *layout.Gradient, kg *kern.Grad, sh *layout.Shape, c *layout.Cmd, dst []byte, x, y int, fr *frame, sv *saved) {
	if p, ok := flatBytes(g, kg); ok {
		kern.Fill(dst, p)
		return
	}
	ts := floats(dst)
	one := gradientTs(g, sh, c, ts, x, y, fr)
	d := newDither(g, sh, c, x, y, fr, sv)
	px := unsafe.Slice((*uint32)(unsafe.Pointer(unsafe.SliceData(dst))), len(dst)/4)
	if kg != nil && len(ts) >= 16 && (one || g.Skia == 0 && flat(ts)) {
		// A pixel's color is that of its t and dither offset, 8 along
		// the row.
		var memo [8]uint32
		t8 := [8]float32{ts[0], ts[0], ts[0], ts[0], ts[0], ts[0], ts[0], ts[0]}
		kern.GradientRow(unsafe.Slice((*byte)(unsafe.Pointer(&memo)), 32), t8[:], d.offsets()[:], kg, false)
		ditherFill(&d, px, &memo)
		return
	}
	if kg != nil {
		kernGradient(dst, ts, kg, &d, false)
		return
	}
	// The dither repeats every 8 columns, so along a run of one t, as a
	// gradient's rows are, there are 8 colors.
	var memo [8]uint32
	var have uint8
	last := float32(math.NaN())
	for i, t := range ts {
		if t != last {
			last, have = t, 0
		}
		k := d.x & 7
		if have&(1<<k) == 0 {
			memo[k] = g.At(t, d.x, d.y)
			have |= 1 << k
		}
		px[i] = memo[k]
		d.next()
	}
}

// flat reports whether ts holds one value throughout.
func flat(ts []float32) bool {
	b := math.Float32bits(ts[0])
	for _, t := range ts[1:] {
		if math.Float32bits(t) != b {
			return false
		}
	}
	return true
}

// gradientTs writes into ts g's positions for the pixels from column x on
// row y. For Skia's gradients it reports whether it knows them to be one
// value throughout; the rest it does not look at.
func gradientTs(g *layout.Gradient, sh *layout.Shape, c *layout.Cmd, ts []float32, x, y int, fr *frame) bool {
	tw, th := int(sh.Tile[2]), int(sh.Tile[3])
	if g.Skia != 0 {
		one := len(ts) > 0
		same := func(i int) bool { return math.Float32bits(ts[i]) == math.Float32bits(ts[0]) }
		if sh.Repeated != 0 {
			u, v := wrap(x-int(c.X)-int(sh.Tile[0]), tw), wrap(y-int(c.Y)-int(sh.Tile[1]), th)
			for i := 0; i < len(ts); {
				n := min(len(ts)-i, tw-u)
				one = g.SkiaRow(ts[i:i+n], u, v, 0, 0, 0, 0) && one && same(i)
				i, u = i+n, 0
			}
			return one
		}
		gx, gy := int(c.X)+int(sh.Tile[0])+fr.org[0], int(c.Y)+int(sh.Tile[1])+fr.org[1]
		py := y + fr.org[1]
		oy := fr.origin(py, 1)
		for i := 0; i < len(ts); {
			px := x + i + fr.org[0]
			ox := fr.origin(px, 0)
			n := min(len(ts)-i, fr.grid.TileCoreEnd(0, px)-px)
			one = g.SkiaRow(ts[i:i+n], px-ox, py-oy, gx, gy, -ox, -oy) && one && same(i)
			i += n
		}
		return one
	}
	u := wrap(x-int(c.X)-int(sh.Tile[0]), tw)
	v := float32(wrap(y-int(c.Y)-int(sh.Tile[1]), th)) + 0.5
	if g.Radial == 0 {
		// Products are rounded on their own, so that no fused
		// multiply-add makes pixels differ between platforms.
		base := float32(g.P[1]*v) + g.P[2]
		t := float32(g.P[0]*(float32(u)+0.5)) + base
		for i := range ts {
			ts[i] = t
			t += g.P[0]
			if u++; u == tw {
				u, t = 0, float32(g.P[0]*0.5)+base
			}
		}
		return false
	}
	ry := (v - g.P[1]) / g.P[3]
	ry2 := mul32(ry, ry)
	for i := range ts {
		rx := (float32(u) + 0.5 - g.P[0]) / g.P[2]
		ts[i] = float32(math.Sqrt(float64(float32(rx*rx) + ry2)))
		if u++; u == tw {
			u = 0
		}
	}
	return false
}

func wrap(v, n int) int {
	v %= n
	if v < 0 {
		v += n
	}
	return v
}

func unpremultiply(c uint32) uint32 {
	a := c >> 24
	out := c & 0xff000000
	for k := 0; k < 24; k += 8 {
		out |= min((c>>k&0xff*255+a/2)/a, 255) << k
	}
	return out
}

// imageOver composites f's image onto dst, the pixels from column x on
// row y, as Skia's legacy bitmap shader samples it (see image). With a
// tile mode that repeats, the inverse matrix is divided by the image's
// size and tiles wrap in 16.16 coordinates of the whole image. Otherwise
// the image's part Src is drawn onto Img as Skia's drawImageRect draws it:
// from the pixels Src touches, whose edge pixels extend.
func imageOver(f *filler, dst []byte, x, y int) {
	sh, c := f.sh, f.c
	if sh.Rep&layout.RepFloat != 0 {
		pipeRepeat(f, dst, x, y, nil)
		return
	}
	ax := axis{n: int(f.im.W), rep: sh.Rep&1 != 0}
	ay := axis{n: int(f.im.H), rep: sh.Rep&2 != 0}
	rowBytes := 4 * (ax.n + 1)
	ax.place(float32(c.X)+sh.Img[0], sh.Img[2], sh.Src[0], sh.Src[2], sh.Scale[0], sh.Rep != 0, sh.Shader)
	ay.place(float32(c.Y)+sh.Img[1], sh.Img[3], sh.Src[1], sh.Src[3], sh.Scale[1], sh.Rep != 0, sh.Shader)
	end := x + len(dst)/4
	if ax.s == 1 && ay.s == 1 && ax.t == float32(int(ax.t)) && ay.t == float32(int(ay.t)) {
		row := f.pix[ay.whole(y-int(ay.t))*rowBytes:]
		for i := x; i < end; i++ {
			v := 4 * ax.whole(i-int(ax.t))
			srcOver(dst[4*(i-x):4*(i-x)+4], row[v:v+4])
		}
		return
	}
	if f.fr != nil && f.fr.pipe && sh.Rep == 0 {
		pipeImage(f, &ax, &ay, rowBytes, dst, x, y)
		return
	}
	isx, isy := ax.inverse(), ay.inverse()
	dx := fixed3232(isx)
	var rowA, rowB []byte
	var wy uint32
	at := math.MinInt
	for i := x; i < end; {
		ox, oy := f.origin(i, y)
		stop := end
		if f.tiled {
			stop = min(end, f.fr.grid.TileCoreEnd(0, i+f.fr.shift[0])-f.fr.shift[0])
		}
		if oy != at {
			at = oy
			py := float32(float32(float32(y-oy)+0.5)*isy) + ay.translate(oy)
			yA, yB, w := ay.pack(int32((fixed3232(py) - ay.bias()) >> 16))
			rowA, rowB, wy = f.pix[yA*rowBytes:], f.pix[yB*rowBytes:], w
		}
		start := max(x, ox)
		if sh.Clip {
			l := max(int(c.X), ox)
			l += (i - l) / clipRun * clipRun
			start, stop = max(start, l), min(stop, l+clipRun)
		}
		s0 := start + (i-start)/127*127
		stop = min(stop, s0+127)
		px := float32(float32(float32(s0-ox)+0.5)*isx) + ax.translate(ox)
		fx := fixed3232(px) - ax.bias() + int64(i-s0)*dx
		for ; i < stop; i++ {
			xA, xB, wx := ax.pack(int32(fx >> 16))
			var s [4]byte
			bilerp(&s, rowA[4*xA:4*xA+4], rowA[4*xB:4*xB+4], rowB[4*xA:4*xA+4], rowB[4*xB:4*xB+4], wx, wy)
			srcOver(dst[4*(i-x):4*(i-x)+4], s[:])
			fx += dx
		}
	}
}

// clipRun is the most pixels an antialiased clip keeps in one run: Skia's
// SkAAClip stores a run's length in a byte.
const clipRun = 255

// startsRow is the marks of where the runs Skia's legacy blitter shades
// start on row y of f's shape, from its box's left side, or nil if it has
// none there.
func (f *filler) startsRow(mem *pagemem.Memory, y int) []byte {
	sh, c := f.sh, f.c
	if sh.Starts == 0 || f.im == nil || f.fr != nil && f.fr.pipe {
		return nil
	}
	i := y - int(c.Y)
	if b := i - int(c.H-sh.SB[1]); b >= 0 {
		i = int(sh.SB[0]) + b
	} else if i >= int(sh.SB[0]) {
		return nil
	}
	if i < 0 || i >= int(sh.SB[0]+sh.SB[1]) {
		return nil
	}
	return mem.Slice(sh.Starts+pagemem.Ref(i)*pagemem.Ref(sh.SW), uint32(sh.SW))
}

// imageRuns is imageOver through coverage cov as Skia's legacy shader
// blitter blits a row of antialiased runs: each shaded on from its first
// pixel, which starts marks from the box's left side, and blended by its
// coverage.
func imageRuns(f *filler, dst, cov, starts []byte, x, y int) {
	sh, c := f.sh, f.c
	ax := axis{n: int(f.im.W)}
	ay := axis{n: int(f.im.H)}
	rowBytes := 4 * (ax.n + 1)
	ax.place(float32(c.X)+sh.Img[0], sh.Img[2], sh.Src[0], sh.Src[2], sh.Scale[0], false, sh.Shader)
	ay.place(float32(c.Y)+sh.Img[1], sh.Img[3], sh.Src[1], sh.Src[3], sh.Scale[1], false, sh.Shader)
	var p [4]byte
	if ax.s == 1 && ay.s == 1 && ax.t == float32(int(ax.t)) && ay.t == float32(int(ay.t)) {
		row := f.pix[ay.whole(y-int(ay.t))*rowBytes:]
		for i, a := range cov {
			if a != 0 {
				v := 4 * ax.whole(x+i-int(ax.t))
				blendAA(dst[4*i:4*i+4], row[v:v+4], a)
			}
		}
		return
	}
	isx, isy := ax.inverse(), ay.inverse()
	dx := fixed3232(isx)
	var rowA, rowB []byte
	var wy uint32
	at := math.MinInt
	bx := int(c.X)
	run := x
	for j := x - bx; j >= 0; j-- {
		if v := starts[j]; v != 0 {
			run = bx + j - int(v) + 1
			break
		}
	}
	for i, a := range cov {
		px := x + i
		if v := starts[px-bx]; v != 0 {
			run = px - int(v) + 1
		}
		if a == 0 {
			continue
		}
		ox, oy := f.origin(px, y)
		if oy != at {
			at = oy
			py := float32(float32(float32(y-oy)+0.5)*isy) + ay.translate(oy)
			yA, yB, w := ay.pack(int32((fixed3232(py) - ay.bias()) >> 16))
			rowA, rowB, wy = f.pix[yA*rowBytes:], f.pix[yB*rowBytes:], w
		}
		start := max(run, ox)
		if sh.Clip {
			start += (px - start) / clipRun * clipRun
			start = max(start, bx+int(sh.Lim[0]))
		}
		s0 := start + (px-start)/127*127
		fx := fixed3232(float32(float32(float32(s0-ox)+0.5)*isx)+ax.translate(ox)) - ax.bias() + int64(px-s0)*dx
		xA, xB, wx := ax.pack(int32(fx >> 16))
		bilerp(&p, rowA[4*xA:4*xA+4], rowA[4*xB:4*xB+4], rowB[4*xA:4*xA+4], rowB[4*xB:4*xB+4], wx, wy)
		blendAA(dst[4*i:4*i+4], p[:], a)
	}
}

// pipeRepeat is imageOver of a picture shader's tile as Skia's raster
// pipeline samples it: each pixel center is mapped by the inverse
// matrix; where the tile repeats either way, in floats, the four image
// pixels around it, each wrapped into the image on an axis it repeats
// along and clamped to it on the other, weighed by its fractions, the sum
// scaled by coverage cov if not nil, blended srcover and rounded to even;
// where it extends both ways, as the lowp pipeline's bilerp_clamp_8888
// stage samples it.
func pipeRepeat(f *filler, dst []byte, x, y int, cov []byte) {
	sh, c := f.sh, f.c
	w, h := int(f.im.W), int(f.im.H)
	rowBytes := 4 * (w + 1)
	var org [2]int
	if f.fr != nil {
		org = f.fr.org
	}
	isx, isy := 1/sh.Scale[0], 1/sh.Scale[1]
	tx := -float32(float32(float32(c.X)+sh.Img[0]+float32(org[0])) * isx)
	ty := -float32(float32(float32(c.Y)+sh.Img[1]+float32(org[1])) * isy)
	cy := kern.FMA32(float32(y+org[1])+0.5, isy, ty)
	if sh.Rep&3 == 0 {
		pipeBilerp(dst, f.pix, rowBytes, 0, w, 0, h, x+org[0], isx, tx, cy, cov)
		return
	}
	index := func(v float32, n int, rep bool) int {
		if rep {
			return repeatIndex(v, n)
		}
		return min(int(max(v, 0)), n-1)
	}
	repX, repY := sh.Rep&1 != 0, sh.Rep&2 != 0
	fy := fract(cy + 0.5)
	wy := [2]float32{1 - fy, fy}
	rows := [2][]byte{f.pix[index(cy-0.5, h, repY)*rowBytes:], f.pix[index(cy+0.5, h, repY)*rowBytes:]}
	for i := range len(dst) / 4 {
		cx := kern.FMA32(float32(x+i+org[0])+0.5, isx, tx)
		fx := fract(cx + 0.5)
		wx := [2]float32{1 - fx, fx}
		cols := [2]int{4 * index(cx-0.5, w, repX), 4 * index(cx+0.5, w, repX)}
		var s [4]float32
		for j := range 2 {
			for k := range 2 {
				p := rows[j][cols[k]:]
				wt := float32(wx[k] * wy[j])
				for ch := range 4 {
					s[ch] = kern.FMA32(wt, float32(p[ch])*(1/255.0), s[ch])
				}
			}
		}
		if cov != nil && cov[i] != 255 {
			k := float32(cov[i]) * (1 / 255.0)
			for ch := range s {
				s[ch] *= k
			}
		}
		d := dst[4*i : 4*i+4]
		for ch := range 4 {
			v := kern.FMA32(float32(d[ch])*(1/255.0), 1-s[3], s[ch])
			d[ch] = byte(math.RoundToEven(float64(float32(min(max(v, 0), 1) * 255))))
		}
	}
}

// repeatIndex is the pixel coordinate v samples in an image n pixels
// across repeated, as Skia's raster pipeline wraps and gathers it.
func repeatIndex(v float32, n int) int {
	fn := float32(n)
	v -= float32(float32(math.Floor(float64(float32(v*(1/fn))))) * fn)
	return min(max(int(v), 0), n-1)
}

// pipeImage is imageOver into a layer Skia draws through its raster
// pipeline.
func pipeImage(f *filler, ax, ay *axis, rowBytes int, dst []byte, x, y int) {
	org := f.fr.org
	v := kern.FMA32(float32(y+org[1])+0.5, ay.inverse(), ay.translate(-org[1]))
	pipeBilerp(dst, f.pix, rowBytes, ax.off, ax.n, ay.off, ay.n, x+org[0], ax.inverse(), ax.translate(-org[0]), v, nil)
}

// pipeBilerp composites onto dst, pixels from device column d0 on, the
// image in pix of w×h pixels at (offX, offY) as Skia's raster pipeline
// draws it from a layer's origin: each pixel center mapped by the inverse
// matrix, x' = x·isx + tx on row v, samples the image with the lowp
// bilerp_clamp_8888 stage, scaled by coverage cov if not nil, and
// srcover blends it.
func pipeBilerp(dst, pix []byte, rowBytes, offX, w, offY, h, d0 int, isx, tx, v float32, cov []byte) {
	sy, ty := kern.LowpCoord(v)
	rowA := pix[(offY+min(max(sy, 0), h-1))*rowBytes:]
	rowB := pix[(offY+min(max(sy+1, 0), h-1))*rowBytes:]
	for i := range len(dst) / 4 {
		sx, t := kern.LowpCoord(kern.FMA32(float32(d0+i)+0.5, isx, tx))
		a, b := 4*(offX+min(max(sx, 0), w-1)), 4*(offX+min(max(sx+1, 0), w-1))
		var s [4]uint16
		for k := range 4 {
			top := kern.LowpLerpX(uint16(rowA[a+k]), uint16(rowA[b+k]), t)
			bot := kern.LowpLerpX(uint16(rowB[a+k]), uint16(rowB[b+k]), t)
			s[k] = kern.LowpLerpY(top, bot, ty)
		}
		if cov != nil && cov[i] != 255 {
			for k := range s {
				s[k] = (s[k]*uint16(cov[i]) + 255) >> 8
			}
		}
		d := dst[4*i : 4*i+4]
		for k := range 4 {
			d[k] = byte(s[k] + (uint16(d[k])*(255-s[3])+255)>>8)
		}
	}
}

// videoBilerp is pipeBilerp for an opaque video frame, as Chrome's
// compositor samples it: its matrix maps coordinates by a multiply and
// then an add, rounded apart.
func videoBilerp(dst, pix []byte, rowBytes, w, h, d0 int, isx, tx, v float32) {
	sy, ty := kern.LowpCoord(v)
	rowA := pix[min(max(sy, 0), h-1)*rowBytes:]
	rowB := pix[min(max(sy+1, 0), h-1)*rowBytes:]
	for i := range len(dst) / 4 {
		sx, t := kern.LowpCoord(float32(float32(float32(d0+i)+0.5)*isx) + tx)
		a, b := 4*min(max(sx, 0), w-1), 4*min(max(sx+1, 0), w-1)
		d := dst[4*i : 4*i+4 : 4*i+4]
		for k := range 3 {
			top := kern.LowpLerpX(uint16(rowA[a+k]), uint16(rowA[b+k]), t)
			bot := kern.LowpLerpX(uint16(rowB[a+k]), uint16(rowB[b+k]), t)
			d[k] = byte(kern.LowpLerpY(top, bot, ty))
		}
		d[3] = 255
	}
}

// axis is one direction of an image in Skia's legacy bitmap shader: the
// n pixels from off that it samples, repeated or with the edge ones
// extended, and the matrix's scale s and translation t onto the page.
type axis struct {
	n, off int
	rep    bool
	s, t   float32
}

// place sets a's matrix: the whole image scaled by scale onto the tile at
// d0 if tiled, otherwise the part of size sn at s0 onto the span of size
// dn at d0, sampling the pixels it touches, or with whole those of the
// whole image.
func (a *axis) place(d0, dn, s0, sn, scale float32, tiled, whole bool) {
	if tiled {
		a.s, a.t = scale, d0
		return
	}
	a.s = float32((d0+dn)-d0) / float32((s0+sn)-s0)
	a.t = d0 - float32(s0*a.s)
	if whole {
		return
	}
	lo := max(int(math.Floor(float64(s0))), 0)
	hi := min(int(math.Ceil(float64(s0+sn))), a.n)
	if lo > 0 || hi < a.n {
		if lo > 0 {
			a.t += float32(a.s * float32(lo))
		}
		a.off, a.n = lo, max(hi-lo, 1)
	}
}

// whole is the pixel that integer coordinate v samples.
func (a *axis) whole(v int) int {
	if a.rep {
		return wrap(v, a.n)
	}
	return a.off + min(max(v, 0), a.n-1)
}

// inverse is the inverse matrix's scale.
func (a *axis) inverse() float32 {
	v := 1 / a.s
	if a.rep {
		v = float32(v * (1 / float32(a.n)))
	}
	return v
}

// translate is the inverse matrix's translation on a raster tile at o.
func (a *axis) translate(o int) float32 {
	v := float32(-float32(a.t-float32(o)) * (1 / a.s))
	if a.rep {
		v = float32(v * (1 / float32(a.n)))
	}
	return v
}

// one is the distance from a pixel to the next in 16.16 coordinates.
func (a *axis) one() int32 {
	if a.rep {
		return int32(1 << 16 / a.n)
	}
	return 1 << 16
}

// bias is half a pixel in 32.32 coordinates, which a sample is moved left
// or up by.
func (a *axis) bias() int64 { return int64(a.one()>>1) << 16 }

// pack is the two pixels that 16.16 coordinate f falls between and the
// top four bits of its fraction between them.
func (a *axis) pack(f int32) (lo, hi int, w uint32) {
	if !a.rep {
		return a.off + min(max(int(f>>16), 0), a.n-1), a.off + min(max(int((f+1<<16)>>16), 0), a.n-1), uint32(f>>12) & 15
	}
	n := uint32(a.n)
	u := (uint32(f) & 0xffff) * n
	return int(u >> 16), int(((uint32(f+a.one()) & 0xffff) * n) >> 16), (u >> 12) & 15
}

// masked composites the rows r0..r1, columns x0..x1, of layer src onto dst
// with opacity alpha through mask lm, scaling src's pixels on its
// antialiased edge in place; acc holds a row's coverage.
func masked(lm *layout.LayerMask, mem *pagemem.Memory, dst, src []byte, stride, y0, x0, x1, r0, r1 int, alpha uint32, acc []uint16) {
	x0, x1, r0, r1 = maskBounds(lm, x0, x1, r0, r1)
	for y := r0; y < r1; y++ {
		o := (y-y0)*stride + 4*x0
		a := acc[:x1-x0]
		maskCover(lm, mem, y, x0, x1, a)
		maskRow(a, dst[o:o+4*(x1-x0)], src[o:o+4*(x1-x0)], alpha)
	}
}

// bled draws the rows r0..r1, columns x0..x1, of layer src onto dst with
// opacity alpha through mask lm, as Skia restores a layer through an
// antialiased clip: its legacy shader scales each channel by alpha+1 and
// cuts it, and its blitter blends each pixel with SkBlendARGB32 at the
// clip's coverage. acc holds a row's coverage.
func bled(lm *layout.LayerMask, mem *pagemem.Memory, dst, src []byte, stride, y0, x0, x1, r0, r1 int, alpha uint32, acc []uint16) {
	x0, x1, r0, r1 = maskBounds(lm, x0, x1, r0, r1)
	for y := r0; y < r1; y++ {
		o := (y-y0)*stride + 4*x0
		d, s := dst[o:o+4*(x1-x0)], src[o:o+4*(x1-x0)]
		a := acc[:x1-x0]
		maskCover(lm, mem, y, x0, x1, a)
		for i := 0; i < len(a); i++ {
			v := min(a[i], 255)
			if v == 0 {
				continue
			}
			j := i + 1
			for j < len(a) && min(a[j], 255) == v {
				j++
			}
			if alpha < 255 {
				for k := 4 * i; k < 4*j; k++ {
					s[k] = byte(uint32(s[k]) * (alpha + 1) >> 8)
				}
			}
			kern.RestoreSaved(d[4*i:4*j], s[4*i:4*j], uint32(v))
			i = j - 1
		}
	}
}

// clipped puts the rows r0..r1, columns x0..x1, of layer src, which
// started as a copy of dst, back onto dst through mask lm, each pixel
// moved from dst toward src by the mask's coverage; acc holds a row's
// coverage.
func clipped(lm *layout.LayerMask, mem *pagemem.Memory, dst, src []byte, stride, y0, x0, x1, r0, r1 int, acc []uint16) {
	x0, x1, r0, r1 = maskBounds(lm, x0, x1, r0, r1)
	for y := r0; y < r1; y++ {
		o := (y-y0)*stride + 4*x0
		d, s := dst[o:o+4*(x1-x0)], src[o:o+4*(x1-x0)]
		a := acc[:x1-x0]
		maskCover(lm, mem, y, x0, x1, a)
		for i := 0; i < len(a); i++ {
			switch v := a[i]; {
			case v >= 255:
				j := i + 1
				for j < len(a) && a[j] >= 255 {
					j++
				}
				copy(d[4*i:4*j], s[4*i:4*j])
				i = j - 1
			case v > 0:
				for k := 4 * i; k < 4*i+4; k++ {
					diff := int32(s[k]) - int32(d[k])
					d[k] = byte(int32(d[k]) + (diff*int32(v)+127*sign(diff))/255)
				}
			}
		}
	}
}

// drawn puts what a command drew in layer src, rows r0..r1 and columns
// x0..x1, onto dst through clip-path mask lm where it covers part of a
// pixel, then copies that back into src: each command inside a clip-path
// is clipped on its own. Elsewhere the layer's end composites it.
func drawn(lm *layout.LayerMask, mem *pagemem.Memory, dst, src []byte, stride, y0, x0, x1, r0, r1 int) {
	x0, x1, r0, r1 = maskBounds(lm, x0, x1, r0, r1)
	r := &lm.CovRect
	cw := int(r[2] - r[0])
	for y := r0; y < r1; y++ {
		o := (y-y0)*stride + 4*x0
		d, s := dst[o:o+4*(x1-x0)], src[o:o+4*(x1-x0)]
		row := mem.Slice(lm.Cov+pagemem.Ref((y-int(r[1]))*cw+x0-int(r[0])), uint32(x1-x0))
		for i, v := range row {
			if v == 0 || v == 255 {
				continue
			}
			for k := 4 * i; k < 4*i+4; k++ {
				diff := int32(s[k]) - int32(d[k])
				d[k] = byte(int32(d[k]) + (diff*int32(v)+127*sign(diff))/255)
				s[k] = d[k]
			}
		}
	}
}

// maskBounds is the columns x0..x1 and rows r0..r1 cut to those mask lm
// covers any of.
func maskBounds(lm *layout.LayerMask, x0, x1, r0, r1 int) (int, int, int, int) {
	if lm.Cov != 0 {
		r := &lm.CovRect
		x0, x1, r0, r1 = max(x0, int(r[0])), min(x1, int(r[2])), max(r0, int(r[1])), min(r1, int(r[3]))
	} else {
		x0, x1 = max(x0, int(math.Floor(float64(lm.Box[0])))), min(x1, int(math.Ceil(float64(lm.Box[2]))))
		r0, r1 = max(r0, int(math.Floor(float64(lm.Box[1])))), min(r1, int(math.Ceil(float64(lm.Box[3]))))
	}
	if x0 >= x1 {
		r1 = r0
	}
	return x0, x1, r0, r1
}

// maskCover is mask lm's coverage of row y's pixels x0..x1, in acc.
func maskCover(lm *layout.LayerMask, mem *pagemem.Memory, y, x0, x1 int, acc []uint16) {
	if lm.Cov == 0 {
		q := rrect{lm.Box[0], lm.Box[1], lm.Box[2], lm.Box[3], lm.R}
		cover(&q, float32(y), x0, x1, acc)
		if lm.Tiles != 0 {
			box := [4]int{int(lm.Box[0]), int(lm.Box[1]), int(lm.Box[2]), int(lm.Box[3])}
			cornerTiles(lm.Tiles, &lm.TW, &lm.TH, box, mem, y, x0, acc)
		}
		return
	}
	r := &lm.CovRect
	w := int(r[2] - r[0])
	row := mem.Slice(lm.Cov+pagemem.Ref((y-int(r[1]))*w+x0-int(r[0])), uint32(x1-x0))
	for i, v := range row {
		acc[i] = uint16(v)
	}
}

func sign(v int32) int32 {
	if v < 0 {
		return -1
	}
	return 1
}

// maskRow composites s into d at opacity alpha through coverage acc,
// scaling s by it in place.
func maskRow(acc []uint16, d, s []byte, alpha uint32) {
	lo, hi := len(acc), 0
	for i, v := range acc {
		switch {
		case v == 0:
			clear(s[4*i : 4*i+4])
		case v < 255:
			p := s[4*i : 4*i+4]
			for k := range p {
				p[k] = byte((uint32(p[k])*uint32(v) + 127) / 255)
			}
		}
		if v != 0 {
			lo, hi = min(lo, i), i+1
		}
	}
	if lo < hi {
		kern.Composite(d[4*lo:4*hi], s[4*lo:4*hi], alpha)
	}
}

func mulDiv255Round(a, b uint32) uint32 {
	p := a*b + 128
	return (p + p>>8) >> 8
}
