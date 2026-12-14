package layout

import (
	"math"
	"unsafe"

	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/scan"
	"github.com/samyfodil/avrid/style"
)

// Blink's BoxBorderPainter for a square border whose sides differ in
// color or style: the sides are painted one at a time in a fixed order,
// each mitered against its neighbours where they meet in another color.

type miter uint8

const (
	noMiter miter = iota
	softMiter
	hardMiter
)

// stylePri and sidePri order the sides painted, after their alpha.
var stylePri = [...]uint8{
	style.BorderNone: 0, style.BorderHidden: 0,
	style.BorderInset: 2, style.BorderOutset: 2, style.BorderGroove: 2, style.BorderRidge: 2,
	style.BorderDotted: 1, style.BorderDashed: 1, style.BorderDouble: 1,
	style.BorderSolid: 3,
}

var sidePri = [4]uint8{0, 2, 1, 3}

// borderClip is a coverage mask the border drawn is seen through, if W
// is not 0.
type borderClip struct {
	ref        pagemem.Ref
	x, y, w, h int32
	// polys are the n polygons it is cut to, aa those antialiased; n is
	// 0 for a rounded border's clip.
	polys [2][4]pt
	aa    [2]bool
	n     int
}

// effStyle is the style a side w wide is drawn in.
func effStyle(bs style.BorderStyle, w int32) style.BorderStyle {
	if bs == style.BorderDouble && w < 3 || (bs == style.BorderGroove || bs == style.BorderRidge) && w <= 1 {
		return style.BorderSolid
	}
	return bs
}

func dotDash(bs style.BorderStyle) bool { return bs == style.BorderDotted || bs == style.BorderDashed }

// unmatchedAt reports whether sides a and b of style bs differ in shade
// where they meet: at the top right and bottom left corners.
func unmatchedAt(bs style.BorderStyle, a, b int) bool {
	switch bs {
	case style.BorderInset, style.BorderOutset, style.BorderGroove, style.BorderRidge:
		f := 1<<a | 1<<b
		return f == 1<<style.Top|1<<style.Right || f == 1<<style.Bottom|1<<style.Left
	}
	return false
}

// mitered paints the border of styles bs, colors color and widths bw in
// the box [x0, x1)×[y0, y1) with corner radii r side by side, as Blink
// does, and reports whether it did. It does not for a border Blink draws
// whole, of one color and style, solid or double, or square, solid and
// translucent, nor for a rounded one with dots or dashes.
func (e *engine) mitered(bs *[4]style.BorderStyle, color [4]uint32, x0, y0, x1, y1 int32, bw [4]int32, r *[4][2]float32) bool {
	var st [4]style.BorderStyle
	var vis [4]bool
	round := *r != [4][2]float32{}
	all, some, uniform := true, false, true
	for i := range 4 {
		bw[i] = max(bw[i], 0)
		st[i] = effStyle(bs[i], bw[i])
		vis[i] = bw[i] > 0 && st[i] != style.BorderNone && st[i] != style.BorderHidden && color[i]>>24 != 0
		all, some = all && vis[i], some || vis[i]
		uniform = uniform && st[i] == st[0] && color[i] == color[0]
	}
	if !some {
		return true
	}
	if all && uniform && (st[0] == style.BorderSolid || st[0] == style.BorderDouble) {
		return false
	}
	// Blink fills the sides of a translucent solid square border of one
	// color in one path, unless a side is there but transparent.
	if _, ok := translucentSides(bs, color, bw); ok && !round {
		return false
	}
	bw[0], bw[2] = min(bw[0], y1-y0), min(bw[2], y1-y0)
	bw[1], bw[3] = min(bw[1], x1-x0), min(bw[3], x1-x0)
	g := borderGeom{
		out: [4]float32{float32(x0), float32(y0), float32(x1), float32(y1)},
		in:  [4]float32{float32(x0 + bw[3]), float32(y0 + bw[0]), float32(x1 - bw[1]), float32(y1 - bw[2])},
		box: [4]int32{x0 - 1, y0 - 1, x1 + 1, y1 + 1},
		r:   *r,
	}
	if round {
		if int64(x1-x0+2)*int64(y1-y0+2) > maxLowered {
			return false
		}
		g.ir = insetRadii(r, bw)
		ir := &g.ir
		iw, ih := g.in[2]-g.in[0], g.in[3]-g.in[1]
		if iw <= 0 || ih <= 0 || ir[0][0]+ir[1][0] > iw || ir[3][0]+ir[2][0] > iw || ir[0][1]+ir[3][1] > ih || ir[1][1]+ir[2][1] > ih {
			return false
		}
	}
	if e.dry {
		return true
	}
	mark := e.scratch.Mark()
	defer e.scratch.Release(mark)
	if round {
		inner := e.rrectCov(&g, g.in, &g.ir)
		if e.bleeding {
			// The bleed layer's bounds are those of the border's outer
			// edge, which clips it.
			g.base = inner
			bw := g.box[2] - g.box[0]
			for k, v := range inner {
				x, y := g.box[0]+int32(k)%bw, g.box[1]+int32(k)/bw
				g.base[k] = 255 - v
				if x < int32(g.out[0]) || x >= int32(g.out[2]) || y < int32(g.out[1]) || y >= int32(g.out[3]) {
					g.base[k] = 0
				}
			}
		} else {
			g.base = e.rrectCov(&g, g.out, r)
			for k, v := range inner {
				g.base[k] = byte(mulDiv255(uint32(g.base[k]), 255-uint32(v)))
			}
		}
	}
	var order [4]int
	n := 0
	for i := range 4 {
		if !vis[i] {
			continue
		}
		j := n
		for ; j > 0; j-- {
			p := order[j-1]
			if ap, ai := color[p]>>24, color[i]>>24; ap != ai {
				if ap < ai {
					break
				}
			} else if stylePri[st[p]] < stylePri[st[i]] || stylePri[st[p]] == stylePri[st[i]] && sidePri[p] < sidePri[i] {
				break
			}
			order[j] = p
		}
		order[j] = i
		n++
	}
	// Blink takes the sides it does not draw as drawn already, so none
	// overdraws a corner.
	var done uint8
	for i := range 4 {
		if !vis[i] {
			done |= 1 << i
		}
	}
	matchAt := func(i, a int) bool { return vis[a] && color[i] == color[a] && !unmatchedAt(st[i], i, a) }
	miterOf := func(i, a int) miter {
		switch {
		case bw[a] == 0:
			return noMiter
		case done&(1<<a) == 0 && st[a] != style.BorderDotted && st[a] != style.BorderDashed && st[a] != style.BorderDouble:
			return noMiter
		case !matchAt(i, a):
			return softMiter
		case st[i] == style.BorderDouble || st[a] == style.BorderDouble || st[a] == style.BorderGroove || st[a] == style.BorderRidge,
			dotDash(st[i]) != dotDash(st[a]), st[i] != st[a]:
			return hardMiter
		}
		return noMiter
	}
	gs := opacityGroups(order[:n], color)
	base := g.base
	gs.top = -1
	if round && e.xformRec == 0 && e.svgPatterns == 0 && e.svgFilters == 0 {
		// Blink clips to the border's rounded edges before it opens the
		// layers, so the outermost is drawn through that clip and what is
		// drawn in it is not clipped by it.
		for k := gs.n - 1; k >= 0; k-- {
			if gs.layer[k] != 0 {
				gs.top, gs.clip, gs.box = k, base, g.box
				break
			}
		}
	}
	e.openBorderLayers(&gs)
	for k, i := range order[:n] {
		gs.start[k] = e.list.Cmds.Len()
		if k > 0 && gs.of[k] != gs.of[k-1] {
			e.closeBorderLayer(&gs, k-1, round)
			gs.start[k] = e.list.Cmds.Len()
		}
		if gs.top >= 0 {
			g.base = nil
			if int(gs.of[k]) > gs.top {
				g.base = base
			}
		}
		paint := color[i]&0xffffff | gs.alpha[gs.of[k]]<<24
		a1, a2 := style.Left, style.Right
		if i == style.Left || i == style.Right {
			a1, a2 = style.Top, style.Bottom
		}
		ca, cb := sideCorners(i)
		if round && (st[i] == style.BorderGroove || st[i] == style.BorderRidge || st[i] == style.BorderDouble ||
			g.ir[ca] != [2]float32{} || g.ir[cb] != [2]float32{}) {
			m1, m2 := softMiter, softMiter
			if matchAt(i, a1) {
				m1 = hardMiter
			}
			if matchAt(i, a2) {
				m2 = hardMiter
			}
			if dotDash(st[i]) {
				e.patternSide(i, m1, m2, st[i], paint, &g, bw, max(bw[i], bw[a1], bw[a2]))
			} else {
				e.curvedSide(i, m1, m2, st[i], paint, &g, bw)
			}
			done |= 1 << i
			continue
		}
		m1, m2 := miterOf(i, a1), miterOf(i, a2)
		sr := [4]int32{x0, y0, x1, y1}
		switch i {
		case style.Top:
			sr[3] = y0 + bw[0]
		case style.Bottom:
			sr[1] = y1 - bw[2]
		case style.Left:
			sr[2] = x0 + bw[3]
		case style.Right:
			sr[0] = x1 - bw[1]
		}
		if m1 == hardMiter || m2 == hardMiter || (m1 != noMiter || m2 != noMiter) && dotDash(st[i]) {
			e.sideClip(i, m1, m2, sr, &g)
			m1, m2 = noMiter, noMiter
		} else if round {
			e.sideClip(i, noMiter, noMiter, sr, &g)
		}
		var w1, w2 int32
		if m1 != noMiter {
			w1 = bw[a1]
		}
		if m2 != noMiter {
			w2 = bw[a2]
		}
		e.boxSide(i, sr[0], sr[1], sr[2], sr[3], paint, st[i], w1, w2)
		e.bclip = borderClip{}
		done |= 1 << i
	}
	e.closeBorderLayer(&gs, n-1, round)
	return true
}

// borderGroups is the opacity groups of a border's sides, painted in
// order: the sides of each alpha, in a layer of their own where Blink
// paints them so, nested from the most opaque.
type borderGroups struct {
	of    [4]uint8  // the group of each side painted
	alpha [4]uint32 // the alpha each group's sides are drawn in
	layer [4]uint32 // the opacity of each group's layer, 0 if it has none
	n     int
	open  [4]int // each group's CmdLayer
	start [4]int // the first command of each side painted
	top   int    // the group of the outermost layer drawn through clip, or -1
	clip  []byte // the border's rounded clip's coverage of box
	box   [4]int32
}

// opacityGroups is the groups of the sides painted in order, of ascending
// alpha, as Blink's ComplexBorderInfo builds them and PaintOpacityGroup
// draws them: a group has a layer if its sides meet or a group of less
// alpha is drawn in it, and its sides are drawn opaque there.
func opacityGroups(order []int, color [4]uint32) borderGroups {
	var gs borderGroups
	var edges [4]uint8
	for k, i := range order {
		a := color[i] >> 24
		if gs.n == 0 || gs.alpha[gs.n-1] != a {
			gs.alpha[gs.n] = a
			gs.n++
		}
		gs.of[k] = uint8(gs.n - 1)
		edges[gs.n-1] |= 1 << i
	}
	adjacent := func(f uint8) bool {
		for i := range 4 {
			if b := uint8(1<<i | 1<<((i+1)&3)); f&b == b {
				return true
			}
		}
		return false
	}
	eff := float32(1)
	for g := gs.n - 1; g >= 0; g-- {
		a := gs.alpha[g]
		paint := uint32(float32(a) / eff)
		if a != 255 && (adjacent(edges[g]) || g > 0) {
			op := float32(a) / 255
			gs.layer[g] = uint32(math.Round(float64(op / eff * 255)))
			eff, paint = op, 255
		}
		gs.alpha[g] = min(paint, 255)
	}
	return gs
}

// openBorderLayers adds the CmdLayer of each of gs's groups that has one,
// the most opaque first.
func (e *engine) openBorderLayers(gs *borderGroups) {
	if e.dry {
		return
	}
	depth := 0
	for g := gs.n - 1; g >= 0; g-- {
		if gs.layer[g] != 0 {
			c := gs.layer[g] << 24
			if g == gs.top {
				c |= LayerBleed
			}
			gs.open[g] = e.list.add(CmdLayer, 0, 0, 0, 0, c, 0)
			depth++
		}
	}
	e.borderDepth = max(e.borderDepth, depth)
}

// closeBorderLayer ends the layer of the group of the k-th side painted,
// its last: around what it draws, a draw for each side and two for a
// layer in it, as Chrome may save it, unless clipped to the border's
// rounded edge, through which it is drawn with its opacity.
func (e *engine) closeBorderLayer(gs *borderGroups, k int, clipped bool) {
	g := gs.of[k]
	if e.dry || gs.layer[g] == 0 {
		return
	}
	li := gs.open[g]
	cmds := e.list.Cmds.Slice()
	const far = 1 << 30
	box := [4]int32{far, far, -far, -far}
	grow := func(b *[4]int32, c *Cmd) {
		*b = [4]int32{min(b[0], c.X), min(b[1], c.Y), max(b[2], c.X+c.W), max(b[3], c.Y+c.H)}
	}
	var ops [6][4]int32
	var sides [4][4]int32
	for i := range sides {
		sides[i] = [4]int32{far, far, -far, -far}
	}
	nops, depth := 0, 0
	for i := li + 1; i < len(cmds); i++ {
		c := &cmds[i]
		switch {
		case c.Kind == CmdLayerEnd:
			depth--
			continue
		case !c.Draws():
			if c.Kind == CmdLayer {
				depth++
			}
			continue
		}
		grow(&box, c)
		switch {
		case c.Kind == CmdLayer:
			if depth == 0 && nops+2 <= len(ops) {
				ops[nops], ops[nops+1] = [4]int32{c.X, c.Y, c.X + c.W, c.Y + c.H}, [4]int32{c.X, c.Y, c.X + c.W, c.Y + c.H}
				nops += 2
			}
			depth++
		case depth == 0:
			s := k
			for s > 0 && gs.start[s] > i {
				s--
			}
			grow(&sides[s], c)
		}
	}
	for _, b := range sides {
		if b[2] > b[0] && nops < len(ops) {
			ops[nops] = b
			nops++
		}
	}
	l := &cmds[li]
	end := *l
	end.Kind = CmdLayerEnd
	if box[2] <= box[0] || box[3] <= box[1] {
		e.list.Cmds.Push(end)
		return
	}
	l.X, l.Y, l.W, l.H = box[0], box[1], box[2]-box[0], box[3]-box[1]
	end.X, end.Y, end.W, end.H = l.X, l.Y, l.W, l.H
	if int(g) == gs.top {
		l.Mask = e.borderClipMask(gs, box)
		end.Mask = l.Mask
		e.list.Cmds.Push(end)
		return
	}
	if nops >= 2 && !clipped {
		ref := e.frame.Alloc(uint32(4+16*nops), 4)
		*(*uint32)(e.mem.Ptr(ref)) = uint32(nops)
		rects := LayerOpRects(e.mem, ref)
		for j, b := range ops[:nops] {
			rects[j] = [4]int32{b[0] - box[0], b[1] - box[1], b[2] - box[0], b[3] - box[1]}
		}
		end.Color |= LayerSaved
		end.Mask = ref
	}
	e.list.Cmds.Push(end)
}

// borderClipMask is the LayerMask of the outermost layer of gs, of bounds
// box: the coverage of the border's rounded clip.
func (e *engine) borderClipMask(gs *borderGroups, box [4]int32) pagemem.Ref {
	b := gs.box
	n := uint32((b[2] - b[0]) * (b[3] - b[1]))
	cov := e.frame.Alloc(n, 16)
	copy(e.mem.Slice(cov, n), gs.clip)
	ref := e.frame.Alloc(uint32(unsafe.Sizeof(LayerMask{})), 4)
	*(*LayerMask)(e.mem.Ptr(ref)) = LayerMask{
		Box: [4]float32{float32(box[0]), float32(box[1]), float32(box[2]), float32(box[3])},
		Cov: cov, CovRect: b,
	}
	return ref
}

// borderGeom is a border's outer and inner edges (left, top, right,
// bottom), its outer and inner radii, the box a pixel past its outer
// edge, and, if it is rounded, its coverage over that box: inside the
// outer rounded rectangle and outside the inner one.
type borderGeom struct {
	out, in [4]float32
	r, ir   [4][2]float32
	box     [4]int32
	base    []byte
}

// sideCorners is the corners (top left, top right, bottom right, bottom
// left) at the start and end of side i, clockwise.
func sideCorners(i int) (int, int) {
	return [4]int{0, 1, 2, 3}[i], [4]int{1, 2, 3, 0}[i]
}

// rrectCov is the antialiased coverage of the rounded rectangle e (left,
// top, right, bottom) with radii r over g's box, in scratch memory.
func (e *engine) rrectCov(g *borderGeom, b [4]float32, r *[4][2]float32) []byte {
	w, h := g.box[2]-g.box[0], g.box[3]-g.box[1]
	ref := e.scratch.Alloc(uint32(w*h), 16)
	m := e.scratch.Memory().Slice(ref, uint32(w*h))
	if b[2] <= b[0] || b[3] <= b[1] {
		return m
	}
	ox, oy := float32(g.box[0]), float32(g.box[1])
	p := &e.rast().path
	p.Reset()
	rrectPath(p, b[0]-ox, b[1]-oy, b[2]-ox, b[3]-oy, r)
	e.rast().fill.RLE = true
	e.fillMask(p, scan.NonZero, m, w, h, g.box[0], g.box[1])
	e.rast().fill.RLE = false
	return m
}

type pt = [2]float32

// sideQuad is the quadrilateral Blink's ClipBorderSidePolygon clips side i
// to: from the outer corner at its start to the inner one, along the
// inner edge, and out to the outer corner at its end, the inner corners
// pulled in along the diagonals to where they cross a rounded inner
// corner's chord. b1 and b2 bound it on its inner side, and x is the way
// its first corner is pushed out where it is mitered alone.
func sideQuad(i int, g *borderGeom) (q [4]pt, b1, b2, x pt) {
	out, in := g.out, g.in
	o := [4]pt{{out[0], out[1]}, {out[2], out[1]}, {out[2], out[3]}, {out[0], out[3]}}
	n := [4]pt{{in[0], in[1]}, {in[2], in[1]}, {in[2], in[3]}, {in[0], in[3]}}
	ca, cb := sideCorners(i)
	q = [4]pt{o[ca], n[ca], n[cb], o[cb]}
	sx, sy := [4]float32{1, -1, -1, 1}, [4]float32{1, 1, -1, -1}
	pull := func(k int, p pt) pt {
		rk := g.ir[k]
		if rk == ([2]float32{}) {
			return p
		}
		c := lineCross(o[k], p, pt{p[0] + float32(sx[k]*rk[0]), p[1]}, pt{p[0], p[1] + float32(sy[k]*rk[1])})
		oy := in[3]
		if sy[k] < 0 {
			oy = in[1]
		}
		if (c[1]-oy)*sy[k] > 0 {
			c = lineCross(o[k], c, pt{in[0], oy}, pt{in[2], oy})
		}
		ox := in[2]
		if sx[k] < 0 {
			ox = in[0]
		}
		if (c[0]-ox)*sx[k] > 0 {
			c = lineCross(o[k], c, pt{ox, in[1]}, pt{ox, in[3]})
		}
		return c
	}
	q[1], q[2] = pull(ca, q[1]), pull(cb, q[2])
	const ext = 0.1
	switch i {
	case style.Top:
		by := max(in[1], q[1][1], q[2][1])
		b1, b2, x = pt{q[0][0], by}, pt{q[3][0], by}, pt{-ext, 0}
	case style.Right:
		bx := min(in[2], q[1][0], q[2][0])
		b1, b2, x = pt{bx, q[0][1]}, pt{bx, q[3][1]}, pt{0, -ext}
	case style.Bottom:
		by := min(in[3], q[1][1], q[2][1])
		b1, b2, x = pt{q[0][0], by}, pt{q[3][0], by}, pt{ext, 0}
	case style.Left:
		bx := max(in[0], q[1][0], q[2][0])
		b1, b2, x = pt{bx, q[0][1]}, pt{bx, q[3][1]}, pt{0, ext}
	}
	return
}

// sideClip clips what is drawn next, over the rectangle r, to the part of
// the border side i paints, as Blink clips it: inside a rounded border's
// edges, and, where it is mitered at a corner, to the side of the
// corner's diagonal it is on, antialiased if the miter is soft.
func (e *engine) sideClip(i int, m1, m2 miter, r [4]int32, g *borderGeom) {
	if r[2] <= r[0] || r[3] <= r[1] {
		return
	}
	// The mask runs a pixel past the side so that the clip's edges are
	// not cut where they overhang it.
	r = [4]int32{max(r[0]-1, g.box[0]), max(r[1]-1, g.box[1]), min(r[2]+1, g.box[2]), min(r[3]+1, g.box[3])}
	w, h := r[2]-r[0], r[3]-r[1]
	ref := e.frame.Alloc(uint32(w*h), 16)
	dst := e.mem.Slice(ref, uint32(w*h))
	e.sideMask(dst, i, m1, m2, r, g)
	e.bclip = borderClip{ref: ref, x: r[0], y: r[1], w: w, h: h}
	if g.base == nil {
		e.bclip.polys, e.bclip.aa, e.bclip.n = sideClips(i, m1, m2, g)
	}
}

// sideClips is the polygons, at most two, that cut side i where it is
// mitered, each antialiased if its miter is soft.
func sideClips(i int, m1, m2 miter, g *borderGeom) (p [2][4]pt, aa [2]bool, n int) {
	if m1 == noMiter && m2 == noMiter {
		return p, aa, 0
	}
	q, b1, b2, x := sideQuad(i, g)
	if i == style.Bottom || i == style.Left {
		m1, m2 = m2, m1
	}
	add := func(a, b pt) pt { return pt{a[0] + b[0], a[1] + b[1]} }
	subp := func(a, b pt) pt { return pt{a[0] - b[0], a[1] - b[1]} }
	if m1 == m2 {
		p[0], aa[0] = q, m1 == softMiter
		return p, aa, 1
	}
	if m1 != noMiter {
		p[n], aa[n] = [4]pt{add(q[0], x), add(lineCross(q[0], q[1], b1, b2), x), b2, q[3]}, m1 == softMiter
		n++
	}
	if m2 != noMiter {
		p[n], aa[n] = [4]pt{q[0], b1, subp(lineCross(q[2], q[3], b1, b2), x), subp(q[3], x)}, m2 == softMiter
		n++
	}
	return p, aa, n
}

// sideMask writes into dst, over r, the coverage of side i's clip.
func (e *engine) sideMask(dst []byte, i int, m1, m2 miter, r [4]int32, g *borderGeom) {
	w, h := r[2]-r[0], r[3]-r[1]
	if g.base != nil {
		bw := g.box[2] - g.box[0]
		for y := range h {
			copy(dst[y*w:(y+1)*w], g.base[(r[1]-g.box[1]+y)*bw+r[0]-g.box[0]:])
		}
	} else if g.r == ([4][2]float32{}) {
		for k := range dst {
			dst[k] = 255
		}
	} else {
		// In a layer opened in the border's rounded clip, the clip's
		// bounds are the layer's.
		clear(dst)
		for y := max(r[1], int32(g.out[1])); y < min(r[3], int32(g.out[3])); y++ {
			row := dst[(y-r[1])*w:]
			for x := max(r[0], int32(g.out[0])); x < min(r[2], int32(g.out[2])); x++ {
				row[x-r[0]] = 255
			}
		}
	}
	size := uint32(w * h)
	clip := func(p [4]pt, aa bool) {
		rs := e.rast()
		if uint32(cap(rs.over)) < size {
			rs.over = make([]byte, size)
		}
		buf := rs.over[:size]
		clear(buf)
		path := &rs.path
		path.Reset()
		if e.svgPatterns == 0 && e.svgFilters == 0 && e.xformRec == 0 {
			// Skia cuts the polygon's edges at the bounds of the clip it
			// cuts, the border's, in each tile, an aliased one to a region
			// within them.
			path.MoveTo(p[0][0], p[0][1])
			for _, v := range p[1:] {
				path.LineTo(v[0], v[1])
			}
			path.Close()
			if aa {
				rs.fill.RLE = true
				rs.fill.FillMasked(path, scan.NonZero, buf, int(w), int(h), int(w), int(r[0]), int(r[1]), dst, int(w))
				rs.fill.RLE = false
			} else {
				rs.fill.FillMaskedAliased(path, scan.NonZero, buf, int(w), int(h), int(w), int(r[0]), int(r[1]), dst, int(w))
			}
		} else {
			path.MoveTo(p[0][0]-float32(r[0]), p[0][1]-float32(r[1]))
			for _, v := range p[1:] {
				path.LineTo(v[0]-float32(r[0]), v[1]-float32(r[1]))
			}
			path.Close()
			if aa {
				rs.fill.RLE = true
				e.fillMask(path, scan.NonZero, buf, w, h, r[0], r[1])
				rs.fill.RLE = false
			} else {
				rs.fill.FillAliased(path, scan.NonZero, buf, int(w), int(h), int(w))
			}
		}
		for k := range dst {
			dst[k] = byte(mulDiv255(uint32(dst[k]), uint32(buf[k])))
		}
	}
	ps, aa, n := sideClips(i, m1, m2, g)
	for k := range n {
		clip(ps[k], aa[k])
	}
}

// patternSide paints dotted or dashed side i of a rounded border as
// Blink's DrawCurvedDashedDottedBoxSide does: the dashes of the whole
// border's middle line, stroked thick enough to fill the side, through
// the side's clip. Dots wider than 3px are round caps on dashes of no
// length, the stroke the side's width. thick is the widest of the side
// and its neighbours.
func (e *engine) patternSide(i int, m1, m2 miter, bs style.BorderStyle, c uint32, g *borderGeom, bw [4]int32, thick int32) {
	q, b1, b2, _ := sideQuad(i, g)
	r := quadRegion(q, b1, b2, g)
	w, h := r[2]-r[0], r[3]-r[1]
	if w <= 0 || h <= 0 {
		return
	}
	mark := e.scratch.Mark()
	defer e.scratch.Release(mark)
	ref := e.scratch.Alloc(uint32(w*h), 16)
	m := e.scratch.Memory().Slice(ref, uint32(w*h))
	e.sideMask(m, i, m1, m2, r, g)
	// Skia cuts the stroke's edges at its clip's bounds.
	tx0, ty0, tx1, ty1 := w, h, int32(-1), int32(-1)
	for y := range h {
		for x := range w {
			if m[y*w+x] != 0 {
				tx0, ty0, tx1, ty1 = min(tx0, x), min(ty0, y), max(tx1, x), max(ty1, y)
			}
		}
	}
	if tx1 < 0 {
		return
	}
	tw, th := tx1-tx0+1, ty1-ty0+1
	ox, oy := r[0]+tx0, r[1]+ty0

	half := [4]int32{bw[0] / 2, bw[1] / 2, bw[2] / 2, bw[3] / 2}
	cr := insetRadii(&g.r, half)
	rs := e.rast()
	center := &rs.center
	center.Reset()
	skRRectPath(center, g.out[0]+float32(half[3]), g.out[1]+float32(half[0]), g.out[2]-float32(half[1]), g.out[3]-float32(half[2]), &cr)
	length := float32(0)
	rs.measure.Reset(center, false, 1)
	for rs.measure.Next() {
		length += rs.measure.Length()
	}
	t := float32(bw[i])
	dashed := bs == style.BorderDashed || t <= 3
	width, lc := t, scan.RoundCap
	if dashed {
		width, lc = float32(thick)*(2*1.1), scan.ButtCap
	}
	intervals, ok := dashIntervals(bs, t, float32(int32(length)), true)
	if !ok {
		lc = scan.ButtCap
	}
	src := center
	fill := false
	cull := scan.Rect{Left: float32(ox) - 1, Top: float32(oy) - 1, Right: float32(ox+tw) + 1, Bottom: float32(oy+th) + 1}
	if ok {
		var did bool
		if did, fill = rs.dasher.Dash(&rs.dashed, center, intervals[:], 0, width, 4, lc, scan.MiterJoin, &cull, 1); did {
			src = &rs.dashed
		}
	}
	out := &rs.strokeOut
	if fill {
		out.Verbs = append(out.Verbs[:0], src.Verbs...)
		out.Weights = append(out.Weights[:0], src.Weights...)
		out.Points = append(out.Points[:0], src.Points...)
	} else {
		rs.stroker.Stroke(out, src, width, 4, lc, scan.MiterJoin, 1)
	}
	if len(out.Points) == 0 {
		return
	}
	size := uint32(tw * th)
	sref := e.frame.Alloc(size, 16)
	sm := e.mem.Slice(sref, size)
	rs.fill.RLE = true
	e.fillDevice(out, scan.NonZero, sm, tw, th, ox, oy)
	rs.fill.RLE = false
	any := false
	for y := range th {
		row := m[(ty0+y)*w+tx0:]
		for x := range tw {
			k := y*tw + x
			sm[k] = byte(mulDiv255(uint32(sm[k]), uint32(row[x])))
			any = any || sm[k] != 0
		}
	}
	if any {
		e.list.add(CmdMask, ox, oy, tw, th, c, sref)
		e.keepPattern(patternRec{
			i: int32(i), m1: m1, m2: m2, lc: lc, dashed: ok, bare: e.bleeding,
			out: g.out, in: g.in, r: g.r, ir: g.ir,
			center:    [4]float32{g.out[0] + float32(half[3]), g.out[1] + float32(half[0]), g.out[2] - float32(half[1]), g.out[3] - float32(half[2])},
			cr:        cr,
			intervals: intervals,
			width:     width,
			cull:      cull,
		}, sref, tw, th)
	}
}

// dashIntervals is the dash and gap Blink's StyledStrokeData strokes a
// line of style bs t thick and length long with, or false if it strokes
// it solid. Dots of a line more than 3px thick are dashes of no length.
func dashIntervals(bs style.BorderStyle, t, length float32, closed bool) ([2]float32, bool) {
	if bs == style.BorderDashed || t <= 3 {
		dash, gap := t, t
		if bs == style.BorderDashed {
			if t >= 3 {
				dash, gap = 2*t, t
			} else {
				dash, gap = 3*t, 2*t
			}
		}
		if length <= dash*2 {
			return [2]float32{}, false
		}
		two := 2*dash + gap
		if closed {
			two += gap
		}
		if length <= two {
			k := length / two
			return [2]float32{mul(dash, k), mul(gap, k)}, true
		}
		if bs == style.BorderDashed {
			gap = bestDashGapClosed(length, dash, gap, closed)
		}
		return [2]float32{dash, gap}, true
	}
	if length < 2*t {
		return [2]float32{0, 2 * t}, true
	}
	return [2]float32{0, bestDashGapClosed(length, t, t, closed) + t - 0.01}, true
}

// bestDashGapClosed matches Blink's SelectBestDashGap.
func bestDashGapClosed(length, dash, gap float32, closed bool) float32 {
	avail := length
	if !closed {
		avail += gap
	}
	minN := float32(math.Floor(float64(avail / (dash + gap))))
	maxN := minN + 1
	minG, maxG := minN, maxN
	if !closed {
		minG, maxG = minN-1, maxN-1
	}
	minGap := (length - mul(minN, dash)) / minG
	maxGap := (length - mul(maxN, dash)) / maxG
	if maxGap <= 0 || math.Abs(float64(minGap-gap)) < math.Abs(float64(maxGap-gap)) {
		return minGap
	}
	return maxGap
}

// skRRectPath adds to p the rounded rectangle (x0, y0)–(x1, y1) with
// radii r as SkPath::addRRect does from its first point, clockwise: a
// rectangle or an ellipse if it is one, else lines and conics from the
// top edge's start.
func skRRectPath(p *scan.Path, x0, y0, x1, y1 float32, r *[4][2]float32) {
	if x1 <= x0 || y1 <= y0 {
		return
	}
	if *r == ([4][2]float32{}) {
		p.MoveTo(x0, y0)
		p.LineTo(x1, y0)
		p.LineTo(x1, y1)
		p.LineTo(x0, y1)
		p.Close()
		return
	}
	hw, hh := (x1-x0)/2, (y1-y0)/2
	if r[0] == r[1] && r[0] == r[2] && r[0] == r[3] && r[0][0] >= hw && r[0][1] >= hh {
		cx, cy := x0+hw, y0+hh
		p.MoveTo(cx, y0)
		p.ConicTo(x1, y0, x1, cy, conicWeight)
		p.ConicTo(x1, y1, cx, y1, conicWeight)
		p.ConicTo(x0, y1, x0, cy, conicWeight)
		p.ConicTo(x0, y0, cx, y0, conicWeight)
		p.Close()
		return
	}
	p.MoveTo(x0+r[0][0], y0)
	p.LineTo(x1-r[1][0], y0)
	p.ConicTo(x1, y0, x1, y0+r[1][1], conicWeight)
	p.LineTo(x1, y1-r[2][1])
	p.ConicTo(x1, y1, x1-r[2][0], y1, conicWeight)
	p.LineTo(x0+r[3][0], y1)
	p.ConicTo(x0, y1, x0, y1-r[3][1], conicWeight)
	p.LineTo(x0, y0+r[0][1])
	p.ConicTo(x0, y0, x0+r[0][0], y0, conicWeight)
	p.Close()
}

// skOvalPath adds to p the ellipse in (x0, y0)–(x1, y1) as SkPath::Oval
// makes it: four conics clockwise from its right end.
func skOvalPath(p *scan.Path, x0, y0, x1, y1 float32) {
	cx, cy := x0+(x1-x0)/2, y0+(y1-y0)/2
	p.MoveTo(x1, cy)
	p.ConicTo(x1, y1, cx, y1, conicWeight)
	p.ConicTo(x0, y1, x0, cy, conicWeight)
	p.ConicTo(x0, y0, cx, y0, conicWeight)
	p.ConicTo(x1, y0, x1, cy, conicWeight)
	p.Close()
}

// quadRegion is the box around side quad q and its bounds b1 and b2, a
// pixel past them, within g's box.
func quadRegion(q [4]pt, b1, b2 pt, g *borderGeom) [4]int32 {
	l, t, rr, b := q[0][0], q[0][1], q[0][0], q[0][1]
	for _, p := range [5]pt{q[1], q[2], q[3], b1, b2} {
		l, t, rr, b = min(l, p[0]), min(t, p[1]), max(rr, p[0]), max(b, p[1])
	}
	// Also rejects NaN, which fails every comparison.
	if !(l <= rr && t <= b) {
		return [4]int32{}
	}
	clamp := func(v float64, lo, hi int32) int32 { return int32(min(max(v, float64(lo)), float64(hi))) }
	return [4]int32{
		clamp(math.Floor(float64(l))-1, g.box[0], g.box[2]), clamp(math.Floor(float64(t))-1, g.box[1], g.box[3]),
		clamp(math.Ceil(float64(rr))+1, g.box[0], g.box[2]), clamp(math.Ceil(float64(b))+1, g.box[1], g.box[3]),
	}
}

// curvedSide paints side i of a rounded border as Blink's
// DrawCurvedBoxSide does: the whole box through the side's clip, in
// stripes for grooves, ridges and double borders.
func (e *engine) curvedSide(i int, m1, m2 miter, bs style.BorderStyle, c uint32, g *borderGeom, bw [4]int32) {
	q, b1, b2, _ := sideQuad(i, g)
	r := quadRegion(q, b1, b2, g)
	w, h := r[2]-r[0], r[3]-r[1]
	if w <= 0 || h <= 0 {
		return
	}
	size := uint32(w * h)
	ref := e.frame.Alloc(size, 16)
	m := e.mem.Slice(ref, size)
	e.sideMask(m, i, m1, m2, r, g)
	inset := func(k func(int32) int32) [4]float32 {
		return [4]float32{g.out[0] + float32(k(bw[3])), g.out[1] + float32(k(bw[0])), g.out[2] - float32(k(bw[1])), g.out[3] - float32(k(bw[2]))}
	}
	// stripe paints c through the clip and inside, or outside, the
	// border's edge inset by k of each side's width.
	stripe := func(c uint32, k func(int32) int32, outside bool) {
		e2 := inset(k)
		in := [4]int32{k(bw[0]), k(bw[1]), k(bw[2]), k(bw[3])}
		ir := insetRadii(&g.r, in)
		ref2 := e.frame.Alloc(size, 16)
		m2 := e.mem.Slice(ref2, size)
		if e.svgPatterns == 0 && e.svgFilters == 0 && e.xformRec == 0 {
			// Skia cuts the rounded rectangle's edges at the bounds of the
			// side's clip, which it narrows.
			rs := e.rast()
			p := &rs.path
			p.Reset()
			rrectPath(p, e2[0], e2[1], e2[2], e2[3], &ir)
			clear(m2)
			rs.fill.RLE = true
			rs.fill.FillMasked(p, scan.NonZero, m2, int(w), int(h), int(w), int(r[0]), int(r[1]), m, int(w))
			rs.fill.RLE = false
		} else {
			cov := e.rrectCov(g, e2, &ir)
			bw := g.box[2] - g.box[0]
			for y := range h {
				copy(m2[y*w:(y+1)*w], cov[(r[1]-g.box[1]+y)*bw+r[0]-g.box[0]:])
			}
		}
		for k, v := range m2 {
			if outside {
				v = 255 - v
			}
			m2[k] = byte(mulDiv255(uint32(m[k]), uint32(v)))
		}
		e.list.add(CmdMask, r[0], r[1], w, h, c, ref2)
	}
	switch bs {
	case style.BorderGroove, style.BorderRidge:
		s1, s2 := style.BorderInset, style.BorderOutset
		if bs == style.BorderRidge {
			s1, s2 = s2, s1
		}
		e.list.add(CmdMask, r[0], r[1], w, h, sideColor(s1, i, c), ref)
		stripe(sideColor(s2, i, c), func(v int32) int32 { return v / 2 }, false)
	case style.BorderDouble:
		stripe(c, func(v int32) int32 { return int32(math.Round(float64(v) * 2 / 3)) }, false)
		stripe(c, func(v int32) int32 { return int32(math.Round(float64(v) / 3)) }, true)
	default:
		e.list.add(CmdMask, r[0], r[1], w, h, sideColor(bs, i, c), ref)
	}
}

// lineCross is where the line through p1 and p2 crosses that through d1
// and d2, as gfx::LineF::IntersectionWith finds it, or p2 if they are
// parallel.
func lineCross(p1, p2, d1, d2 [2]float32) [2]float32 {
	v := [2]float32{p2[0] - p1[0], p2[1] - p1[1]}
	o := [2]float32{d2[0] - d1[0], d2[1] - d1[1]}
	den := float64(float64(v[0])*float64(o[1])) - float64(float64(v[1])*float64(o[0]))
	if den == 0 {
		return p2
	}
	dx, dy := d1[0]-p1[0], d1[1]-p1[1]
	t := float32((float64(float64(dx)*float64(o[1])) - float64(float64(dy)*float64(o[0]))) / den)
	return [2]float32{p1[0] + mul(v[0], t), p1[1] + mul(v[1], t)}
}

// brect fills the rectangle (x, y), w×h, with c through the border clip.
func (e *engine) brect(x, y, w, h int32, c uint32) {
	k := e.bclip
	if k.w == 0 || e.dry {
		e.list.add(CmdRect, x, y, w, h, c, 0)
		return
	}
	l, t, r, b := max(x, k.x), max(y, k.y), min(x+w, k.x+k.w), min(y+h, k.y+k.h)
	if r <= l || b <= t {
		return
	}
	mw, mh := r-l, b-t
	ref := e.frame.Alloc(uint32(mw*mh), 16)
	m, src := e.mem.Slice(ref, uint32(mw*mh)), e.mem.Slice(k.ref, uint32(k.w*k.h))
	for row := range mh {
		copy(m[row*mw:(row+1)*mw], src[(t-k.y+row)*k.w+l-k.x:])
	}
	e.list.add(CmdMask, l, t, mw, mh, c, ref)
}

// bmask paints c through the w×h coverage mask ref at (x, y) and the
// border clip.
func (e *engine) bmask(x, y, w, h int32, c uint32, ref pagemem.Ref) {
	if k := e.bclip; k.w != 0 && !e.dry {
		m, src := e.mem.Slice(ref, uint32(w*h)), e.mem.Slice(k.ref, uint32(k.w*k.h))
		for row := range h {
			for col := range w {
				px, py := x+col, y+row
				i := row*w + col
				if px < k.x || py < k.y || px >= k.x+k.w || py >= k.y+k.h {
					m[i] = 0
				} else {
					m[i] = byte(mulDiv255(uint32(m[i]), uint32(src[(py-k.y)*k.w+px-k.x])))
				}
			}
		}
	}
	e.list.add(CmdMask, x, y, w, h, c, ref)
}

// boxSide draws side i of a border in [x1, x2)×[y1, y2) in style bs, its
// ends mitered against neighbours a1 and a2 wide at its start and end,
// if not 0, as Blink's DrawLineForBoxSide does.
func (e *engine) boxSide(i int, x1, y1, x2, y2 int32, c uint32, bs style.BorderStyle, a1, a2 int32) {
	horiz := i == style.Top || i == style.Bottom
	t, l := y2-y1, x2-x1
	if !horiz {
		t, l = l, t
	}
	if l <= 0 || t <= 0 {
		return
	}
	switch bs = effStyle(bs, t); bs {
	case style.BorderDotted, style.BorderDashed:
		if horiz {
			e.side(bs, true, x1, y1, l, t, x1, x2, c)
		} else {
			e.side(bs, false, x1, y1, t, l, y1, y2, c)
		}
	case style.BorderDouble:
		e.doubleSide(i, x1, y1, x2, y2, c, t, l, a1, a2)
	case style.BorderGroove, style.BorderRidge:
		e.grooveSide(i, x1, y1, x2, y2, c, bs, a1, a2)
	case style.BorderInset, style.BorderOutset:
		e.solidSide(i, x1, y1, x2, y2, sideColor(bs, i, c), a1, a2)
	case style.BorderSolid:
		e.solidSide(i, x1, y1, x2, y2, c, a1, a2)
	}
}

// solidSide matches Blink's DrawSolidBoxSide: a rectangle, or the trapezoid
// its miters cut it to, antialiased.
func (e *engine) solidSide(i int, x1, y1, x2, y2 int32, c uint32, a1, a2 int32) {
	if c>>24 == 0 {
		return
	}
	if a1 == 0 && a2 == 0 {
		// Under a transform a side cut at its corners Blink fills whole,
		// through the polygons that cut it.
		var rec dashSide
		var ds *dashSide
		horiz := i == style.Top || i == style.Bottom
		if e.bclip.n > 0 {
			ds = e.dashSide(&rec, horiz, x1, y1, x2-x1, y2-y1)
		}
		if ds != nil {
			a, b := x1, x2
			if !horiz {
				a, b = y1, y2
			}
			e.dashPts.Push(float32(a))
			e.dashPts.Push(float32(b))
			e.dashPts.Push(0)
		}
		e.brect(x1, y1, x2-x1, y2-y1, c)
		e.endDashSide(ds)
		return
	}
	var q [4][2]int32
	switch i {
	case style.Top:
		q = [4][2]int32{{x1 + max(-a1, 0), y1}, {x1 + max(a1, 0), y2}, {x2 - max(a2, 0), y2}, {x2 - max(-a2, 0), y1}}
	case style.Bottom:
		q = [4][2]int32{{x1 + max(a1, 0), y1}, {x1 + max(-a1, 0), y2}, {x2 - max(-a2, 0), y2}, {x2 - max(a2, 0), y1}}
	case style.Left:
		q = [4][2]int32{{x1, y1 + max(-a1, 0)}, {x1, y2 - max(-a2, 0)}, {x2, y2 - max(a2, 0)}, {x2, y1 + max(a1, 0)}}
	case style.Right:
		q = [4][2]int32{{x1, y1 + max(a1, 0)}, {x1, y2 - max(a2, 0)}, {x2, y2 - max(-a2, 0)}, {x2, y1 + max(-a1, 0)}}
	}
	if e.dry {
		return
	}
	// Sides of one shape share a mask where it depends on nothing else,
	// and no clip writes into it.
	w, h := x2-x1, y2-y1
	key := sideKey{int32(i), w, h, a1, a2}
	slot := &e.sides[uint32(i+int(w)*31+int(h)*977+int(a1)*7919+int(a2)*104729)%uint32(len(e.sides))]
	share := e.bclip.w == 0 && sideShared(&e.grid, i, x1, y1, x2, y2, a1, a2)
	if share && slot.ref != 0 && slot.key == key {
		e.bmask(x1, y1, w, h, c, slot.ref)
		return
	}
	p := &e.rast().path
	p.Reset()
	for k, v := range q {
		if k == 0 {
			p.MoveTo(float32(v[0]-x1), float32(v[1]-y1))
		} else {
			p.LineTo(float32(v[0]-x1), float32(v[1]-y1))
		}
	}
	p.Close()
	ref := e.frame.Alloc(uint32(w*h), 16)
	e.fillMask(p, scan.NonZero, e.mem.Slice(ref, uint32(w*h)), w, h, x1, y1)
	if share {
		slot.key, slot.ref = key, ref
	}
	if e.bclip.w == 0 {
		if e.sideQuads.Cap() == 0 {
			e.sideQuads = pagemem.NewVec[sidePoly](e.frame, 16)
		}
		sq := sidePoly{ref: ref, w: w, h: h}
		for k, v := range q {
			sq.q[k] = [2]int32{v[0] - x1, v[1] - y1}
		}
		e.sideQuads.Push(sq)
	}
	e.bmask(x1, y1, w, h, c, ref)
}

// sidePoly is the quadrilateral a mitered side was filled from in mask
// ref, w×h, from the mask's corner.
type sidePoly struct {
	ref  pagemem.Ref
	w, h int32
	q    [4][2]int32
}

// sideQuadOf is the quadrilateral mask command c was filled from, if it is
// a mitered side's.
func (e *engine) sideQuadOf(c *Cmd) *sidePoly {
	qs := e.sideQuads.Slice()
	for k := range qs {
		if q := &qs[k]; q.ref == c.Mask && q.w == c.W && q.h == c.H {
			return q
		}
	}
	return nil
}

// sideShared reports whether the mask of a mitered side in [x1, x2)×[y1,
// y2) depends only on its shape: it is in one of Chrome's tiles, or the
// tiles cut it only across its straight middle, which they cover whole.
func sideShared(g *scan.Grid, i int, x1, y1, x2, y2, a1, a2 int32) bool {
	if g.OneTile(int(x1), int(y1), int(x2-x1), int(y2-y1)) {
		return true
	}
	if int(x1) < g.X || int(y1) < g.Y {
		return false
	}
	along, lo, hi, t0, t1 := 0, int(x1), int(x2), int(y1), int(y2)
	if i == style.Left || i == style.Right {
		along, lo, hi, t0, t1 = 1, t0, t1, lo, hi
	}
	return g.TileOrigin(1-along, t0) == g.TileOrigin(1-along, t1-1) && !g.TileCut(along, lo, lo+int(max(a1, -a1))) && !g.TileCut(along, hi-int(max(a2, -a2)), hi)
}

// sideKey is the shape of a mitered border side: which side, its size
// and its miters.
type sideKey struct{ i, w, h, a1, a2 int32 }

// sideMask is a mask a mitered side of shape key was filled in.
type sideMask struct {
	key sideKey
	ref pagemem.Ref
}

// grooveSide matches Blink's DrawRidgeOrGrooveBoxSide: an inset and an outset
// half, the first half the larger.
func (e *engine) grooveSide(i int, x1, y1, x2, y2 int32, c uint32, bs style.BorderStyle, a1, a2 int32) {
	s1, s2 := style.BorderInset, style.BorderOutset
	if bs == style.BorderRidge {
		s1, s2 = s2, s1
	}
	big := func(a int32) int32 {
		if a > 0 {
			return (a + 1) / 2
		}
		return (a - 1) / 2
	}
	b1, b2 := big(a1), big(a2)
	switch i {
	case style.Top:
		e.boxSide(i, x1+max(-a1, 0)/2, y1, x2-max(-a2, 0)/2, (y1+y2+1)/2, c, s1, b1, b2)
		e.boxSide(i, x1+max(a1+1, 0)/2, (y1+y2+1)/2, x2-max(a2+1, 0)/2, y2, c, s2, a1/2, a2/2)
	case style.Left:
		e.boxSide(i, x1, y1+max(-a1, 0)/2, (x1+x2+1)/2, y2-max(-a2, 0)/2, c, s1, b1, b2)
		e.boxSide(i, (x1+x2+1)/2, y1+max(a1+1, 0)/2, x2, y2-max(a2+1, 0)/2, c, s2, a1/2, a2/2)
	case style.Bottom:
		e.boxSide(i, x1+max(a1, 0)/2, y1, x2-max(a2, 0)/2, (y1+y2+1)/2, c, s2, b1, b2)
		e.boxSide(i, x1+max(-a1+1, 0)/2, (y1+y2+1)/2, x2-max(-a2+1, 0)/2, y2, c, s1, a1/2, a2/2)
	case style.Right:
		e.boxSide(i, x1, y1+max(a1, 0)/2, (x1+x2+1)/2, y2-max(a2, 0)/2, c, s2, b1, b2)
		e.boxSide(i, (x1+x2+1)/2, y1+max(-a1+1, 0)/2, x2, y2-max(-a2+1, 0)/2, c, s1, a1/2, a2/2)
	}
}

// doubleSide matches Blink's DrawDoubleBoxSide: two solid stripes a third of
// the side thick, rounded up.
func (e *engine) doubleSide(i int, x1, y1, x2, y2 int32, c uint32, t, l, a1, a2 int32) {
	third := (t + 1) / 3
	if a1 == 0 && a2 == 0 {
		if i == style.Top || i == style.Bottom {
			e.solidSide(i, x1, y1, x2, y1+third, c, 0, 0)
			e.solidSide(i, x1, y2-third, x2, y2, c, 0, 0)
		} else {
			e.solidSide(i, x1, y1, x1+third, y2, c, 0, 0)
			e.solidSide(i, x2-third, y1, x2, y2, c, 0, 0)
		}
		return
	}
	big := func(a int32) int32 {
		if a > 0 {
			return (a + 1) / 3
		}
		return (a - 1) / 3
	}
	b1, b2 := big(a1), big(a2)
	n := func(a int32) int32 { return max((-a*2+1)/3, 0) }
	p := func(a int32) int32 { return max((a*2+1)/3, 0) }
	solid := style.BorderSolid
	switch i {
	case style.Top:
		e.boxSide(i, x1+n(a1), y1, x2-n(a2), y1+third, c, solid, b1, b2)
		e.boxSide(i, x1+p(a1), y2-third, x2-p(a2), y2, c, solid, b1, b2)
	case style.Left:
		e.boxSide(i, x1, y1+n(a1), x1+third, y2-n(a2), c, solid, b1, b2)
		e.boxSide(i, x2-third, y1+p(a1), x2, y2-p(a2), c, solid, b1, b2)
	case style.Bottom:
		e.boxSide(i, x1+p(a1), y1, x2-p(a2), y1+third, c, solid, b1, b2)
		e.boxSide(i, x1+n(a1), y2-third, x2-n(a2), y2, c, solid, b1, b2)
	case style.Right:
		e.boxSide(i, x1, y1+p(a1), x1+third, y2-p(a2), c, solid, b1, b2)
		e.boxSide(i, x2-third, y1+n(a1), x2, y2-n(a2), c, solid, b1, b2)
	}
}
