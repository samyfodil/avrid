package paint

import (
	goimage "image"
	"math"
	"unsafe"

	"github.com/samyfodil/avrid/compose"
	"github.com/samyfodil/avrid/kern"
	"github.com/samyfodil/avrid/layout"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/style"
)

// nextBackdrop finds the first backdrop of runs outside any layer, a
// CmdBackdrop or the CmdXform of a transformed box with a backdrop
// filter, or a frame's image: in runs[k], command i. With skip, the first command of runs is
// passed over.
func (p *painter) nextBackdrop(runs []layout.Run, skip bool) (k int, i uint32, ok bool) {
	cmds := p.l.Cmds.Slice()
	depth := 0
	for k, r := range runs {
		lo := r.Lo
		if k == 0 && skip {
			lo++
		}
		for i := lo; i < r.Hi; i++ {
			switch c := &cmds[i]; c.Kind {
			case layout.CmdLayer:
				depth++
			case layout.CmdLayerEnd:
				depth--
			case layout.CmdBackdrop:
				if depth == 0 && c.Draws() {
					return k, i, true
				}
			case layout.CmdImage:
				if depth == 0 && p.frameOf(c) >= 0 {
					return k, i, true
				}
			case layout.CmdXform:
				if xf := (*layout.Xform)(p.mem.Ptr(c.Mask)); depth == 0 && c.Draws() && xf.Backdrop != 0 && xf.Buf != 0 {
					return k, i, true
				}
			}
		}
	}
	return 0, 0, false
}

// backdrop filters what fb, w×h, holds under backdrop c and draws it
// through c's rounded box. The filters read past the box's edges as if
// they were mirrors, as Chrome does.
func (p *painter) backdrop(c *layout.Cmd, fb []byte, w, h int) {
	bd := (*layout.Backdrop)(p.mem.Ptr(c.Mask))
	x0, y0 := max(int(c.X), 0), max(int(c.Y), 0)
	x1, y1 := min(int(c.X+c.W), w), min(int(c.Y+c.H), h)
	if c.Clip != 0 {
		k := &p.clips[c.Clip-1]
		x0, x1 = max(x0, int(k.X0)), min(x1, int(k.X1))
		y0, y1 = max(y0, int(k.Y0)), min(y1, int(k.Y1))
	}
	bw, bh := x1-x0, y1-y0
	sc, m, ok := p.backdropScratch(bd.Filter, bw, bh, float32(c.X-int32(x0)), float32(c.Y-int32(y0)))
	if !ok {
		return
	}
	stride, ls := 4*w, 4*int(sc.W)
	pix := p.mem.Slice(sc.Buf, uint32(ls*int(sc.H)))
	for y := range bh {
		copy(pix[(y+m)*ls+4*m:][:4*bw], fb[(y0+y)*stride+4*x0:])
	}
	p.filterScratch(sc, m, bw, bh)
	q := rrect{float32(c.X), float32(c.Y), float32(c.X + c.W), float32(c.Y + c.H), bd.R}
	p.maskScratch(&q, sc, m, fb, stride, x0, y0, bw, bh, c.Color>>24)
}

// ComposedBackdrop is backdrop c as a compositor filters it under the
// layer it starts, whose pixels are those of a w×h buffer whose first row
// is canvas row top: its box cut to its clip and the buffer, in the
// buffer's pixels, the coverage of its rounded box there, its opacity and
// its filters; nil if it filters nothing or as a compositor does not
// (see layout.ComposedFilters).
func ComposedBackdrop(l *layout.List, mem *pagemem.Memory, c *layout.Cmd, w, h, top int) *compose.Backdrop {
	bd := (*layout.Backdrop)(mem.Ptr(c.Mask))
	if !c.Draws() || !layout.ComposedFilters(mem, bd.Filter) {
		return nil
	}
	x0, y0 := max(int(c.X), 0), max(int(c.Y), top)
	x1, y1 := min(int(c.X+c.W), w), min(int(c.Y+c.H), top+h)
	if c.Clip != 0 {
		k := l.Clips.At(int(c.Clip - 1))
		x0, x1 = max(x0, int(k.X0)), min(x1, int(k.X1))
		y0, y1 = max(y0, int(k.Y0)), min(y1, int(k.Y1))
	}
	if x1 <= x0 || y1 <= y0 {
		return nil
	}
	bw := x1 - x0
	b := &compose.Backdrop{Rect: goimage.Rect(x0, y0-top, x1, y1-top), Mask: make([]byte, bw*(y1-y0)), Alpha: uint8(c.Color >> 24)}
	acc := make([]uint16, bw)
	q := rrect{float32(c.X), float32(c.Y), float32(c.X + c.W), float32(c.Y + c.H), bd.R}
	for y := y0; y < y1; y++ {
		cover(&q, float32(y), x0, x1, acc)
		row := b.Mask[(y-y0)*bw:]
		for i, v := range acc {
			row[i] = byte(min(v, 255))
		}
	}
	for _, op := range style.Filters(mem, bd.Filter) {
		if op.Kind != style.FilterBlur {
			b.Ops = append(b.Ops, compose.FilterOp{M: colorMatrix(&op)})
		} else if d := kern.BlurBox(op.A); d >= 2 {
			b.Ops = append(b.Ops, compose.FilterOp{Box: d})
		}
	}
	return b
}

// layerRuns paints the commands of backdrop layer xf into pix, lw×lh, as
// Skia draws into the layer it filters: through its raster pipeline.
func (p *painter) layerRuns(xf *layout.Xform, pix []byte, lw, lh int) {
	outer := p.frame
	p.frame.pipe = true
	p.addRuns(p.l.Sub.Slice()[xf.Lo:xf.Hi], pix, lw, lh, 0, true)
	p.run()
	p.frame = outer
}

// backdropLayer draws the layer of transformed box xf, with a backdrop
// filter, now that fb, w×h, holds what is under it: that, mapped into the
// layer, filtered and cut to the box, then the box's own commands and
// filters. The CmdXform has clip record clip.
func (p *painter) backdropLayer(xf *layout.Xform, clip uint32, fb []byte, w, h int) {
	lw, lh := int(xf.W), int(xf.H)
	n := uint32(4 * lw * lh)
	pix := p.mem.Slice(xf.Buf, n)
	clear(pix)
	xf.Under = 0
	fwd, inv := invert(xf.Inv)
	if inv && (xf.BdMask != 0 && p.backdropCanvas(xf, fwd, clip, fb, w, h) || p.backdropScaled(xf, fwd, clip, fb, w, h)) {
		p.layerRuns(xf, pix, lw, lh)
		return
	}
	// As in Chrome, opacity applies to the backdrop and the box's content
	// one after the other.
	under := pix
	if xf.Alpha < 255 {
		if room, largest := p.mem.Room(); uint64(n)+xformReserve <= min(room, largest) {
			xf.Under = p.scratch.AllocUninit(n, 64)
			under = p.mem.Slice(xf.Under, n)
			clear(under)
		}
	}
	x0, y0 := max(int(math.Floor(float64(xf.Box[0]))), 0), max(int(math.Floor(float64(xf.Box[1]))), 0)
	x1, y1 := min(int(math.Ceil(float64(xf.Box[2]))), lw), min(int(math.Ceil(float64(xf.Box[3]))), lh)
	if bw, bh := x1-x0, y1-y0; inv && bw > 0 && bh > 0 {
		if sc, m, ok := p.backdropScratch(xf.Backdrop, bw, bh, xf.Box[0]-float32(x0), xf.Box[1]-float32(y0)); ok {
			ls := 4 * int(sc.W)
			spix := p.mem.Slice(sc.Buf, uint32(ls*int(sc.H)))
			du, dv := fixed(float64(fwd[0])), fixed(float64(fwd[1]))
			for y := range bh {
				row := spix[(y+m)*ls+4*m:][:4*bw]
				clear(row)
				cx, cy := float64(x0)+0.5, float64(y0+y)+0.5
				u := fixed(mul64(float64(fwd[0]), cx) + mul64(float64(fwd[2]), cy) + float64(fwd[4]) - 0.5)
				v := fixed(mul64(float64(fwd[1]), cx) + mul64(float64(fwd[3]), cy) + float64(fwd[5]) - 0.5)
				ulo, uhi := span(u, du, (w-1)<<16, bw)
				vlo, vhi := span(v, dv, (h-1)<<16, bw)
				if lo, hi := max(ulo, vlo), min(uhi, vhi); lo < hi {
					kern.SampleAffine(row[4*lo:4*hi], fb, 4*w, u+lo*du, v+lo*dv, du, dv)
				}
			}
			p.filterScratch(sc, m, bw, bh)
			q := rrect{xf.Box[0], xf.Box[1], xf.Box[2], xf.Box[3], xf.R}
			p.maskScratch(&q, sc, m, under, 4*lw, x0, y0, bw, bh, 255)
		}
	}
	p.layerRuns(xf, pix, lw, lh)
	if xf.Filter != 0 {
		p.addFilter(xf)
		if xf.Under != 0 {
			u := *xf
			u.Buf = xf.Under
			p.addFilter((*layout.Xform)(p.mem.Ptr(p.scratchXform(u))))
		}
		p.runFilters()
	}
}

// backdropScaled draws the backdrop of transformed box xf straight on fb,
// w×h, if the box only scales evenly and moves, by fwd from its layer, and
// has no filter of its own: Chrome then draws the box's surface in the
// canvas's pixels, filtering the backdrop there with the filters scaled.
// The CmdXform has clip record clip.
func (p *painter) backdropScaled(xf *layout.Xform, fwd [6]float32, clip uint32, fb []byte, w, h int) bool {
	s := fwd[0]
	if fwd[1] != 0 || fwd[2] != 0 || !(s > 0) || fwd[3] != s || xf.Filter != 0 {
		return false
	}
	ops := style.Filters(p.mem, xf.Backdrop)
	for i := range ops {
		if _, ok := svgOp(&ops[i]); ok {
			return false
		}
	}
	at := func(v float32, k int) float32 { return mul32(s, v) + fwd[4+k] }
	q := rrect{at(xf.Box[0], 0), at(xf.Box[1], 1), at(xf.Box[2], 0), at(xf.Box[3], 1), xf.R}
	// Chrome puts the box's surface on whole pixels, which moves the
	// backdrop's edges up and left by the fraction its corner lies past
	// them.
	fx, fy := q.x0-float32(math.Floor(float64(q.x0))), q.y0-float32(math.Floor(float64(q.y0)))
	q.x0, q.y0, q.x1, q.y1 = q.x0-fx, q.y0-fy, q.x1-fx, q.y1-fy
	for i := range q.r {
		q.r[i] = [2]float32{mul32(s, xf.R[i][0]), mul32(s, xf.R[i][1])}
	}
	x0, y0 := max(int(math.Floor(float64(q.x0))), 0), max(int(math.Floor(float64(q.y0))), 0)
	x1, y1 := min(int(math.Ceil(float64(q.x1))), w), min(int(math.Ceil(float64(q.y1))), h)
	if clip != 0 {
		k := &p.clips[clip-1]
		x0, x1 = max(x0, int(k.X0)), min(x1, int(k.X1))
		y0, y1 = max(y0, int(k.Y0)), min(y1, int(k.Y1))
	}
	bw, bh := x1-x0, y1-y0
	if bw <= 0 || bh <= 0 {
		return true
	}
	opSize := uint32(unsafe.Sizeof(style.FilterOp{}))
	ref := p.scratch.Alloc(4+uint32(len(ops))*opSize, 4)
	p.mem.SetU32(ref, uint32(len(ops)))
	list := unsafe.Slice((*style.FilterOp)(p.mem.Ptr(ref+4)), len(ops))
	copy(list, ops)
	for i := range list {
		if k := list[i].Kind; k == style.FilterBlur || k == style.FilterDropShadow {
			list[i].A, list[i].X, list[i].Y = mul32(s, list[i].A), mul32(s, list[i].X), mul32(s, list[i].Y)
		}
	}
	sc, m, ok := p.backdropScratch(ref, bw, bh, q.x0-float32(x0), q.y0-float32(y0))
	if !ok {
		return true
	}
	stride, ls := 4*w, 4*int(sc.W)
	pix := p.mem.Slice(sc.Buf, uint32(ls*int(sc.H)))
	for y := range bh {
		copy(pix[(y+m)*ls+4*m:][:4*bw], fb[(y0+y)*stride+4*x0:])
	}
	p.filterScratch(sc, m, bw, bh)
	p.maskScratch(&q, sc, m, fb, stride, x0, y0, bw, bh, xf.Alpha)
	return true
}

// backdropCanvas draws the backdrop of transformed box xf straight on fb,
// w×h, filtered in its pixels, with the blur scaled by how much fwd
// scales areas, and cut to the box under the matrix by its mask. The
// CmdXform has clip record clip.
func (p *painter) backdropCanvas(xf *layout.Xform, fwd [6]float32, clip uint32, fb []byte, w, h int) bool {
	r, c := xf.BdRect, xf.BdSurf
	x0, y0 := max(int(r[0]), 0), max(int(r[1]), 0)
	x1, y1 := min(int(r[2]), int(r[0]+c[2]-c[0]), w), min(int(r[3]), int(r[1]+c[3]-c[1]), h)
	if clip != 0 {
		k := &p.clips[clip-1]
		x0, x1 = max(x0, int(k.X0)), min(x1, int(k.X1))
		y0, y1 = max(y0, int(k.Y0)), min(y1, int(k.Y1))
	}
	bw, bh := x1-x0, y1-y0
	if bw <= 0 || bh <= 0 {
		return true
	}
	s := float32(math.Sqrt(math.Abs(mul64(float64(fwd[0]), float64(fwd[3])) - mul64(float64(fwd[1]), float64(fwd[2])))))
	ops := style.Filters(p.mem, xf.Backdrop)
	opSize := uint32(unsafe.Sizeof(style.FilterOp{}))
	ref := p.scratch.Alloc(4+uint32(len(ops))*opSize, 4)
	p.mem.SetU32(ref, uint32(len(ops)))
	list := unsafe.Slice((*style.FilterOp)(p.mem.Ptr(ref+4)), len(ops))
	copy(list, ops)
	for i := range list {
		if k := list[i].Kind; k == style.FilterBlur || k == style.FilterDropShadow {
			list[i].A, list[i].X, list[i].Y = mul32(s, list[i].A), mul32(s, list[i].X), mul32(s, list[i].Y)
		}
	}
	sc, m, ok := p.backdropScratch(ref, bw, bh, float32(int(r[0]-c[0])-x0), float32(int(r[1]-c[1])-y0))
	if !ok {
		return true
	}
	stride, ls := 4*w, 4*int(sc.W)
	pix := p.mem.Slice(sc.Buf, uint32(ls*int(sc.H)))
	for y := range bh {
		copy(pix[(y+m)*ls+4*m:][:4*bw], fb[(y0+y)*stride+4*x0:])
	}
	p.filterScratch(sc, m, bw, bh)
	mw := int(r[2] - r[0])
	mask := p.mem.Slice(xf.BdMask, uint32(mw*int(r[3]-r[1])))
	for y := range bh {
		row := pix[(y+m)*ls+4*m:][:4*bw]
		cov := mask[(y0+y-int(r[1]))*mw+x0-int(r[0]):][:bw]
		lo, hi := bw, 0
		for i, v := range cov {
			switch {
			case v == 0:
				clear(row[4*i : 4*i+4])
			case v < 255:
				q := row[4*i : 4*i+4]
				for k := range q {
					q[k] = byte((uint32(q[k])*uint32(v) + 127) / 255)
				}
			}
			if v != 0 {
				lo, hi = min(lo, i), i+1
			}
		}
		if lo < hi {
			o := (y0+y)*stride + 4*x0
			kern.Composite(fb[o+4*lo:o+4*hi], row[4*lo:4*hi], xf.Alpha)
		}
	}
	return true
}

// scratchXform is a copy of xf in scratch.
func (p *painter) scratchXform(xf layout.Xform) pagemem.Ref {
	ref := p.scratch.Alloc(uint32(unsafe.Sizeof(layout.Xform{})), 4)
	*(*layout.Xform)(p.mem.Ptr(ref)) = xf
	return ref
}

// backdropScratch allocates the layer a backdrop of bw×bh pixels is
// filtered in, with margins m wide on each side for the reach of filter
// list ref and the regions of its SVG filters, whose user space starts
// at (ox, oy) in the backdrop; ok is false if there is nothing to filter
// or no room.
func (p *painter) backdropScratch(ref pagemem.Ref, bw, bh int, ox, oy float32) (sc *layout.Xform, m int, ok bool) {
	ops := style.Filters(p.mem, ref)
	if bw <= 0 || bh <= 0 || len(ops) == 0 {
		return nil, 0, false
	}
	l, t, r, b := layout.FilterOutset(ops)
	m = int(max(l, t, r, b))
	for i := range ops {
		if prog, ok := svgOp(&ops[i]); ok {
			f, _ := layout.FilterPrims(p.mem, prog)
			g := f.Region
			out := max(-(g[0] + ox), -(g[1] + oy), g[2]+ox-float32(bw), g[3]+oy-float32(bh))
			m = max(m, int(math.Ceil(float64(min(out, maxBackdropMargin)))))
		}
	}
	lw, lh := bw+2*m, bh+2*m
	size := int64(4) * int64(lw) * int64(lh)
	xf := layout.Xform{W: int32(lw), H: int32(lh), Filter: p.moveFilters(ref, float32(m)+ox, float32(m)+oy)}
	bufs, pad := filterNeeds(p.mem, &xf)
	room, largest := p.mem.Room()
	need := int64(1+bufs)*size + int64(max(1, min(p.max, cap(p.pool)+1))*pad)
	if need+xformReserve > int64(room) || uint64(size)+xformReserve > largest || size >= 1<<32 {
		return nil, 0, false
	}
	xf.Buf = p.scratch.AllocUninit(uint32(size), 64)
	sc = (*layout.Xform)(p.mem.Ptr(p.scratchXform(xf)))
	return sc, m, true
}

// maxBackdropMargin bounds the margins an SVG filter's region gives a
// backdrop.
const maxBackdropMargin = 512

// moveFilters is filter list ref with its SVG filters copied to scratch
// and moved so that their user space starts at (dx, dy).
func (p *painter) moveFilters(ref pagemem.Ref, dx, dy float32) pagemem.Ref {
	ops := style.Filters(p.mem, ref)
	svg := false
	for i := range ops {
		_, ok := svgOp(&ops[i])
		svg = svg || ok
	}
	if !svg {
		return ref
	}
	opSize := uint32(unsafe.Sizeof(style.FilterOp{}))
	out := p.scratch.Alloc(4+uint32(len(ops))*opSize, 4)
	p.mem.SetU32(out, uint32(len(ops)))
	list := unsafe.Slice((*style.FilterOp)(p.mem.Ptr(out+4)), len(ops))
	copy(list, ops)
	for i := range list {
		prog, ok := svgOp(&list[i])
		if !ok {
			continue
		}
		f, prims := layout.FilterPrims(p.mem, prog)
		head, primSize := uint32(unsafe.Sizeof(layout.SVGFilter{})), uint32(unsafe.Sizeof(layout.FilterPrim{}))
		moved := p.scratch.Alloc(head+f.N*primSize, 4)
		g := (*layout.SVGFilter)(p.mem.Ptr(moved))
		*g = *f
		g.Region = [4]float32{f.Region[0] + dx, f.Region[1] + dy, f.Region[2] + dx, f.Region[3] + dy}
		g.Origin = [2]float32{f.Origin[0] + dx, f.Origin[1] + dy}
		_, to := layout.FilterPrims(p.mem, moved)
		for j := range to {
			to[j] = prims[j]
			s := &to[j].Sub
			*s = [4]float32{s[0] + dx, s[1] + dy, s[2] + dx, s[3] + dy}
		}
		list[i].Color = uint32(moved)
	}
	return out
}

// filterScratch fills the margins of backdrop layer sc by mirroring its
// bw×bh middle, then filters it.
func (p *painter) filterScratch(sc *layout.Xform, m, bw, bh int) {
	lw, lh := int(sc.W), int(sc.H)
	ls := 4 * lw
	pix := p.mem.Slice(sc.Buf, uint32(ls*lh))
	for y := m; y < m+bh; y++ {
		row := pix[y*ls : (y+1)*ls]
		for x := range m {
			sx := m + mirror(x-m, bw)
			copy(row[4*x:4*x+4], row[4*sx:4*sx+4])
			sx = m + mirror(bw+x, bw)
			copy(row[4*(m+bw+x):4*(m+bw+x)+4], row[4*sx:4*sx+4])
		}
	}
	for y := range m {
		copy(pix[y*ls:(y+1)*ls], pix[(m+mirror(y-m, bh))*ls:])
		copy(pix[(m+bh+y)*ls:(m+bh+y+1)*ls], pix[(m+mirror(bh+y, bh))*ls:])
	}
	if lw*lh >= bigLayer {
		p.filterBig(sc)
	} else {
		j := p.newFilterJob(sc, 1)
		j.filter(p.mem)
	}
}

// maskScratch composites the bw×bh middle of backdrop layer sc into dst
// at (x0, y0) through rounded rectangle q, at opacity alpha.
func (p *painter) maskScratch(q *rrect, sc *layout.Xform, m int, dst []byte, stride, x0, y0, bw, bh int, alpha uint32) {
	ls := 4 * int(sc.W)
	pix := p.mem.Slice(sc.Buf, uint32(ls*int(sc.H)))
	accV := p.scratch.AllocUninit(uint32(2*bw), 2)
	acc := unsafe.Slice((*uint16)(p.mem.Ptr(accV)), bw)
	for y := range bh {
		s := pix[(y+m)*ls+4*m:][:4*bw]
		o := (y0+y)*stride + 4*x0
		cover(q, float32(y0+y), x0, x0+bw, acc)
		maskRow(acc, dst[o:o+4*bw], s, alpha)
	}
}

// invert is the inverse of affine matrix m, if it has one.
func invert(m [6]float32) ([6]float32, bool) {
	a, b, c, d, e, f := float64(m[0]), float64(m[1]), float64(m[2]), float64(m[3]), float64(m[4]), float64(m[5])
	det := mul64(a, d) - mul64(b, c)
	if !(math.Abs(det) > 1e-9) {
		return [6]float32{}, false
	}
	return [6]float32{
		float32(d / det), float32(-b / det), float32(-c / det), float32(a / det),
		float32((mul64(c, f) - mul64(d, e)) / det), float32((mul64(b, e) - mul64(a, f)) / det),
	}, true
}

// mirror maps i onto [0, n), reflecting at the edges, which repeat.
func mirror(i, n int) int {
	i %= 2 * n
	if i < 0 {
		i += 2 * n
	}
	if i >= n {
		i = 2*n - 1 - i
	}
	return i
}

// frameOf is the frame whose image c draws, or -1.
func (p *painter) frameOf(c *layout.Cmd) int {
	for f, fr := range p.l.Frames.Slice() {
		if fr.Image == c.Mask {
			return f
		}
	}
	return -1
}

// layerFrames paints the documents of the frames drawn in layers, which
// painting does not stop at, over nothing.
func (p *painter) layerFrames() {
	n := p.l.Frames.Len()
	if n == 0 || p.onFrame == nil {
		return
	}
	topV := pagemem.MakeVec[int32](p.scratch, 2*n)
	at := topV.Slice()
	topB := pagemem.MakeVec[bool](p.scratch, n)
	top := topB.Slice()
	cmds := p.l.Cmds.Slice()
	depth := 0
	for _, r := range p.l.Order.Slice() {
		for i := r.Lo; i < r.Hi; i++ {
			switch c := &cmds[i]; c.Kind {
			case layout.CmdLayer:
				depth++
			case layout.CmdLayerEnd:
				depth--
			case layout.CmdImage:
				if f := p.frameOf(c); f >= 0 && depth == 0 {
					top[f] = true
				}
			}
		}
	}
	for _, r := range p.l.Sub.Slice() {
		for i := r.Lo; i < r.Hi; i++ {
			if c := &cmds[i]; c.Kind == layout.CmdImage {
				if f := p.frameOf(c); f >= 0 {
					at[2*f], at[2*f+1] = c.X, c.Y
				}
			}
		}
	}
	for f, t := range top {
		if !t {
			p.onFrame(f, at[2*f], at[2*f+1], nil, 0, 0, false)
		}
	}
}
