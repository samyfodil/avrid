package layout

import (
	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/style"
)

// corner is what a box's corner radii and background color drew, for
// Flow.Round and Flow.Recolor to draw again: its background as the
// CmdShape or CmdRect at stream index cmd, with Mask ref, nothing, or the
// cmdMask of its overflow's rounded clip, with the masks that clip boxes
// painting outside its group alike at cornerWraps[wraps[0]:wraps[1]], or
// its shadows or borders, as redecos[wraps[0]] has them. cornerOther is a
// box whose radii drew more, which only laying out again draws.
type corner struct {
	n     dom.Ref
	kind  uint8
	cmd   int32
	ref   pagemem.Ref
	bw    [4]int32
	wraps [2]int32
}

// shift is box n, w×h, whose transforms moved its commands [c0, c1) by
// whole pixels, by at with its relative offset rel.
type shift struct {
	n      dom.Ref
	c0, c1 uint32
	rel    [2]float32
	w, h   float32
	at     [2]int32
}

const (
	cornerShape uint8 = iota
	cornerRect
	cornerNone
	cornerMask
	cornerOther
	cornerShadow
	cornerInset
	cornerBorder
)

// redeco is what decorate drew a box's shadows or borders with, commands
// [c0, c1) from x, y: its border box, border widths, styles and colors,
// whether its background is opaque and whether their tiles were filled
// where they are drawn rather than where Chrome's raster tiles cut them.
type redeco struct {
	c0, c1 int32
	x, y   int32
	box    [4]int32
	bw     [4]int32
	bs     [4]style.BorderStyle
	color  [4]uint32
	opaque bool
	plain  bool
}

// redecorated records the commands [at[0], at[1]) of box n's shadows or
// borders, as kind, which d says how to draw again.
func (e *engine) redecorated(n dom.Ref, kind uint8, at [2]int, d redeco) {
	if e.corners.Cap() == 0 || e.dry || at[0] == at[1] {
		return
	}
	first := e.list.Cmds.At(at[0])
	d.c0, d.c1, d.x, d.y = int32(at[0]), int32(at[1]), first.X, first.Y
	e.corners.Push(corner{n: n, kind: kind, cmd: -1, wraps: [2]int32{int32(e.redecos.Len())}})
	e.redecos.Push(d)
}

// fillingAs calls fill with paths filled as they are where Chrome's raster
// tiles cut them, or whole if plain, as tileOrigin says the layout filled
// them, whatever is being laid out now.
func (e *engine) fillingAs(plain bool, fill func()) {
	xformRec, patterns, filters := e.xformRec, e.svgPatterns, e.svgFilters
	e.xformRec, e.svgPatterns, e.svgFilters = 0, 0, 0
	if plain {
		e.svgPatterns = 1
	}
	fill()
	e.xformRec, e.svgPatterns, e.svgFilters = xformRec, patterns, filters
}

// redecorate draws the shadows or borders of corner c again with the
// radii of ext, into the commands they were drawn as; it reports false if
// they then draw other commands or in other places.
func (f *Flow) redecorate(c *corner, ext *style.Ext) bool {
	e := &f.e
	d := e.redecos.At(int(c.wraps[0]))
	first := f.l.Cmds.At(int(d.c0))
	dx, dy := first.X-d.x, first.Y-d.y
	if d.plain && (dx != 0 || dy != 0) {
		return false
	}
	x0, y0, x1, y1 := d.box[0]+dx, d.box[1]+dy, d.box[2]+dx, d.box[3]+dy
	r, round := radii(ext, x1-x0, y1-y0)
	if !round {
		return false
	}
	n := int(d.c1 - d.c0)
	l := List{Cmds: pagemem.NewVec[Cmd](e.frame, n)}
	list := e.list
	e.list = &l
	e.fillingAs(d.plain, func() {
		switch c.kind {
		case cornerShadow, cornerInset:
			e.shadows(ext.Shadows(e.mem), c.kind == cornerInset, -1, d.opaque, d.bw, x0, y0, x1, y1, &r)
		case cornerBorder:
			e.borders(&d.bs, d.color, x0, y0, x1, y1, d.bw, &r)
		}
	})
	e.list = list
	if l.Cmds.Len() != n {
		return false
	}
	for k := range n {
		o, a := f.l.Cmds.At(int(d.c0)+k), l.Cmds.At(k)
		// A ring's column just outside its box, which bleedSide finds, is
		// empty or not as the ring's radii make it.
		column := o.Kind == CmdMaskTwo && o.W <= 1 && a.W <= 1
		if o.Kind != a.Kind || o.Color != a.Color || o.X != a.X || o.Y != a.Y || o.W != a.W && !column || o.H != a.H || a.Kind == CmdMask {
			return false
		}
	}
	for k := range n {
		o, a := f.l.Cmds.At(int(d.c0)+k), l.Cmds.At(k)
		o.Mask, o.W = a.Mask, a.W
	}
	return true
}

// decorated records what decorate drew of box n's background: a CmdShape
// at shape if it is not -1, else the rectangle reserved at bg if it is
// not -1; plain says that nothing else drew the box's radii or color.
func (e *engine) decorated(n dom.Ref, bg, shape int, plain, round bool) {
	if e.corners.Cap() == 0 || e.dry || n == 0 {
		return
	}
	c := corner{n: n, kind: cornerOther, cmd: -1}
	switch {
	case !plain:
	case shape >= 0:
		c.kind, c.cmd = cornerShape, int32(shape)
	case round && bg >= 0:
	case bg >= 0:
		c.kind, c.cmd = cornerRect, int32(bg)
	default:
		c.kind = cornerNone
	}
	if c.cmd >= 0 {
		c.ref = e.list.Cmds.At(int(c.cmd)).Mask
	}
	e.corners.Push(c)
}

// clippedRound records the rounded clip of box n's overflow, its cmdMask
// at mask and those that clip alike at wraps.
func (e *engine) clippedRound(n dom.Ref, mask int32, bw [4]int32, wraps []int32) {
	if e.corners.Cap() == 0 || e.dry {
		return
	}
	w0 := int32(e.cornerWraps.Len())
	for _, w := range wraps {
		e.cornerWraps.Push(w)
	}
	e.corners.Push(corner{n: n, kind: cornerMask, cmd: mask, ref: e.list.Cmds.At(int(mask)).Mask, bw: bw, wraps: [2]int32{w0, int32(e.cornerWraps.Len())}})
}

// cornersOf are the corners f keeps of box n, nil if any drew more than
// Round and Recolor draw again or none was decorated.
func (f *Flow) cornersOf(n dom.Ref) []int32 {
	cs := f.e.corners.Slice()
	at := those(f.cornerAt, n, func(i int32) dom.Ref { return cs[i].n })
	decorated := false
	for _, i := range at {
		c := &cs[i]
		if c.kind == cornerOther {
			return nil
		}
		if c.cmd >= 0 {
			if cmd := f.l.Cmds.At(int(c.cmd)); cmd.Mask != c.ref || !cornerCmd(c.kind, cmd.Kind) {
				return nil
			}
		}
		decorated = decorated || c.kind != cornerMask
	}
	if !decorated {
		return nil
	}
	return at
}

func cornerCmd(kind uint8, k CmdKind) bool {
	switch kind {
	case cornerShape:
		return k == CmdShape
	case cornerRect:
		return k == CmdRect
	case cornerMask:
		return k == cmdMask
	}
	return true
}

// Round gives box n the corner radii of ext, from those it was placed
// with; it reports false if that changes more than its background's
// shape and the rounded clip of its overflow, so that the page must be
// laid out again.
func (f *Flow) Round(n dom.Ref, ext *style.Ext) bool {
	at := f.cornersOf(n)

	if at == nil {
		return false
	}
	e := &f.e
	cs := e.corners.Slice()
	for _, i := range at {
		c := &cs[i]
		switch c.kind {
		case cornerRect:
			return false
		case cornerShape:
			cmd := f.l.Cmds.At(int(c.cmd))
			sh := (*Shape)(e.mem.Ptr(cmd.Mask))
			r, round := radii(ext, cmd.W, cmd.H)
			if !round || sh.Hole != 0 || sh.Sides != 0 || sh.stroke != 0 {
				return false
			}
			tiled := sh.tiled
			sh.R = r
			var ok bool
			e.fillingAs(tiled.plain, func() { ok = e.refillShape(f.l.Cmds.Slice(), int(c.cmd)) })
			sh.tiled = tiled
			if !ok {
				return false
			}
		case cornerShadow, cornerInset, cornerBorder:
			if !f.redecorate(c, ext) {
				return false
			}
		case cornerMask:
			m := f.l.Cmds.At(int(c.cmd))
			bw := c.bw
			r, round := radii(ext, m.W+bw[1]+bw[3], m.H+bw[0]+bw[2])
			if !round {
				return false
			}
			lm := (*LayerMask)(e.mem.Ptr(m.Mask))
			ir := insetRadii(&r, bw)
			lm.R = ir
			e.fillingAs(lm.tiled.plain, func() {
				lm.Tiles, lm.TW, lm.TH = e.clipTiles([4]float32{float32(m.X), float32(m.Y), float32(m.X + m.W), float32(m.Y + m.H)}, &ir)
			})
			for _, w := range e.cornerWraps.Slice()[c.wraps[0]:c.wraps[1]] {
				wc := f.l.Cmds.At(int(w))
				*(*LayerMask)(e.mem.Ptr(wc.Mask)) = *lm
			}
		}
	}
	e.releaseRaster()
	return true
}

// Recolor gives box n's background the color c, from the one it was
// placed with, as opaque; it reports false if that changes more than the
// color it is filled with, so that the page must be laid out again.
func (f *Flow) Recolor(n dom.Ref, c uint32) bool {
	at := f.cornersOf(n)
	if at == nil {
		return false
	}
	cs := f.e.corners.Slice()
	found := false
	for _, i := range at {
		k := &cs[i]
		switch k.kind {
		case cornerShape, cornerRect:
			cmd := f.l.Cmds.At(int(k.cmd))
			if cmd.Color>>24 != c>>24 {
				return false
			}
			for j := int(k.cmd) + 1; j < min(int(k.cmd)+3, f.l.Cmds.Len()); j++ {
				if b := f.l.Cmds.At(j); bleedSide(cmd, b) >= 0 {
					b.Color = c
				}
			}
			cmd.Color, found = c, true
		case cornerNone:
			return false
		}
	}
	return found
}

// refillShape fills again the corner tiles of shape command i of cmds,
// and the columns just outside it drawn after it; it reports false if
// those are now on other sides.
func (e *engine) refillShape(cmds []Cmd, i int) bool {
	c := &cmds[i]
	sh := (*Shape)(e.mem.Ptr(c.Mask))
	e.shapeStroke, e.shapeInset = sh.stroke, sh.Bleed
	e.shapeBleed = i+1 < len(cmds) && bleedSide(c, &cmds[i+1]) >= 0
	e.shapeTiles(sh, c.X, c.Y, c.X+c.W, c.Y+c.H)
	e.shapeStroke, e.shapeInset, e.shapeBleed = 0, [4]float32{}, false
	b := e.bleed
	e.bleed = [2]pagemem.Ref{}
	for k := i + 1; k < min(i+3, len(cmds)); k++ {
		d := &cmds[k]
		side := bleedSide(c, d)
		if side < 0 {
			break
		}
		d.Mask, d.W, b[side] = b[side], min(int32(b[side]), 1), 0
	}
	return b == [2]pagemem.Ref{}
}

// shapeColumn reports whether command i of cmds is the column just outside a
// shape drawn before it, which draws as part of the shape.
func shapeColumn(cmds []Cmd, i int) bool {
	for j := i - 1; j >= max(i-2, 0); j-- {
		if s := &cmds[j]; s.Kind == CmdShape {
			return bleedSide(s, &cmds[i]) >= 0
		}
	}
	return false
}

// bleedSide is the side, 0 left and 1 right, of shape command sh whose
// column just outside c is, empty or not, -1 if c is not one.
func bleedSide(sh, c *Cmd) int {
	if c.Kind != CmdMaskTwo || c.W > 1 || c.Y != sh.Y || c.H != sh.H || c.Color != sh.Color {
		return -1
	}
	switch c.X {
	case sh.X - 1:
		return 0
	case sh.X + sh.W:
		return 1
	}
	return -1
}

// rewrap puts the masks that clip boxes painting outside the groups of
// rounded clips back over those clips, as the clips' boxes put them when
// they end, for those boxes moved since.
func (f *Flow) rewrap() {
	e := &f.e
	ws := e.cornerWraps.Slice()
	for _, c := range e.corners.Slice() {
		if c.kind != cornerMask || c.wraps[0] == c.wraps[1] {
			continue
		}
		m := f.l.Cmds.At(int(c.cmd))
		lm := (*LayerMask)(e.mem.Ptr(m.Mask))
		for _, i := range ws[c.wraps[0]:c.wraps[1]] {
			w := f.l.Cmds.At(int(i))
			w.X, w.Y, w.W, w.H = m.X, m.Y, m.W, m.H
			*(*LayerMask)(e.mem.Ptr(w.Mask)) = *lm
		}
	}
}

// releaseRaster gives back the rasterizer the layout took.
func (e *engine) releaseRaster() {
	if e.rs != nil {
		rasters.Lock()
		rasters.free = append(rasters.free, e.rs)
		rasters.Unlock()
		e.rs = nil
	}
}
