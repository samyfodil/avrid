package layout

import (
	"math"

	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/scan"
)

// patternRec is a dotted or dashed side of a rounded border drawn in a
// transformed box into mask ref, w×h, which lowering strokes again under
// the matrix: side i of the border out to in with radii r and ir, mitered
// m1 and m2, the stroke along the rounded rectangle center with radii cr,
// width wide with caps lc, dashed at intervals if dashed, cut by cull;
// bare if a bleed layer clips it to the outer edge instead.
type patternRec struct {
	ref       pagemem.Ref
	w, h      int32
	i         int32
	m1, m2    miter
	lc        scan.Cap
	dashed    bool
	bare      bool
	out, in   [4]float32
	r, ir     [4][2]float32
	center    [4]float32
	cr        [4][2]float32
	intervals [2]float32
	width     float32
	cull      scan.Rect
}

// keepPattern keeps pr, whose mask is ref, w×h, for lowering, if a
// transform may draw it again.
func (e *engine) keepPattern(pr patternRec, ref pagemem.Ref, w, h int32) {
	if e.xformRec == 0 || e.dry || e.bclip.w != 0 {
		return
	}
	if e.patterns.Cap() == 0 {
		e.patterns = pagemem.NewVec[patternRec](e.frame, 8)
	}
	pr.ref, pr.w, pr.h = ref, w, h
	e.patterns.Push(pr)
}

// patternOf is the side mask command c was drawn as, if it is a rounded
// border's dotted or dashed side kept for lowering.
func (e *engine) patternOf(c *Cmd) *patternRec {
	ps := e.patterns.Slice()
	for k := range ps {
		if p := &ps[k]; p.ref == c.Mask && p.w == c.W && p.h == c.H {
			return p
		}
	}
	return nil
}

// patternStroke puts into e.rast().strokeOut the outline of pr's dashes,
// as Skia strokes them before mapping them, following curves as closely
// as resScale magnifies them.
func (e *engine) patternStroke(pr *patternRec, resScale float32) {
	rs := e.rast()
	center := &rs.center
	center.Reset()
	skRRectPath(center, pr.center[0], pr.center[1], pr.center[2], pr.center[3], &pr.cr)
	src := center
	fill := false
	if pr.dashed {
		cull := pr.cull
		var did bool
		if did, fill = rs.dasher.Dash(&rs.dashed, center, pr.intervals[:], 0, pr.width, 4, pr.lc, scan.MiterJoin, &cull, resScale); did {
			src = &rs.dashed
		}
	}
	out := &rs.strokeOut
	if fill {
		out.Verbs = append(out.Verbs[:0], src.Verbs...)
		out.Weights = append(out.Weights[:0], src.Weights...)
		out.Points = append(out.Points[:0], src.Points...)
		return
	}
	rs.stroker.Stroke(out, src, pr.width, 4, pr.lc, scan.MiterJoin, resScale)
}

// lowerPattern strokes the dashes of side c, kept as pr, under m as
// Chrome does: through the antialiased clip of the border's ring and the
// side's polygons, all under m.
func (e *engine) lowerPattern(c *Cmd, pr *patternRec, m *[6]float32, frame *pagemem.Arena) {
	col := columns(m)
	res := max(col[0], col[1])
	if !(res > 0) || math.IsInf(float64(res), 0) {
		res = 1
	}
	e.patternStroke(pr, res)
	rs := e.rast()
	out := &rs.strokeOut
	out.Transform(*m)
	x0, y0, w, h := pathPixels(out)
	p := &rs.path
	p.Reset()
	o := pr.out
	for k, v := range [4]pt{{o[0], o[1]}, {o[2], o[1]}, {o[2], o[3]}, {o[0], o[3]}} {
		if k == 0 {
			p.MoveTo(v[0], v[1])
		} else {
			p.LineTo(v[0], v[1])
		}
	}
	p.Transform(*m)
	bx, by, bw, bh := pathPixels(p)
	x1, y1 := min(x0+w, bx+bw), min(y0+h, by+bh)
	x0, y0 = max(x0, bx), max(y0, by)
	w, h = x1-x0, y1-y0
	if len(out.Points) == 0 || w <= 0 || h <= 0 || int64(w)*int64(h) > maxLowered {
		c.W, c.H = 0, 0
		return
	}
	n := uint32(w * h)
	mark := e.scratch.Mark()
	defer e.scratch.Release(mark)
	cov := e.scratch.Memory().Slice(e.scratch.Alloc(n, 16), n)
	buf := e.scratch.Memory().Slice(e.scratch.Alloc(n, 16), n)
	cut := func(aa bool, inv bool) {
		clear(buf)
		if aa {
			rs.fill.RLE = true
			e.fillDevice(p, scan.NonZero, buf, w, h, x0, y0)
			rs.fill.RLE = false
		} else {
			p.ScaleTranslate(1, 1, -float32(x0), -float32(y0))
			rs.fill.FillAliased(p, scan.NonZero, buf, int(w), int(h), int(w))
		}
		for k := range cov {
			v := uint32(buf[k])
			if inv {
				v = 255 - v
			}
			cov[k] = byte(mulDiv255(uint32(cov[k]), v))
		}
	}
	for k := range cov {
		cov[k] = 255
	}
	if !pr.bare {
		p.Reset()
		rrectPath(p, pr.out[0], pr.out[1], pr.out[2], pr.out[3], &pr.r)
		p.Transform(*m)
		cut(true, false)
	}
	p.Reset()
	rrectPath(p, pr.in[0], pr.in[1], pr.in[2], pr.in[3], &pr.ir)
	p.Transform(*m)
	cut(true, true)
	g := borderGeom{out: pr.out, in: pr.in, r: pr.r, ir: pr.ir}
	ps, aa, np := sideClips(int(pr.i), pr.m1, pr.m2, &g)
	for k := range np {
		p.Reset()
		for j, v := range ps[k] {
			x, y := xmap(m, v[0], v[1])
			if j == 0 {
				p.MoveTo(x, y)
			} else {
				p.LineTo(x, y)
			}
		}
		p.Close()
		cut(aa[k], false)
	}
	if b := e.lowClip; b != nil {
		for y := range h {
			for x := range w {
				if X, Y := x0+x, y0+y; X < b[0] || X >= b[2] || Y < b[1] || Y >= b[3] {
					cov[y*w+x] = 0
				}
			}
		}
	}
	// Skia cuts the stroke's edges at its clip's bounds.
	ref := e.lowerMask(w, h, false, frame)
	dst := e.mem.Slice(ref, n)
	rs.fill.RLE = true
	rs.fill.FillMasked(out, scan.NonZero, dst, int(w), int(h), int(w), int(x0), int(y0), cov, int(w))
	rs.fill.RLE = false
	for k := range dst {
		dst[k] = byte(mulDiv255(uint32(dst[k]), uint32(cov[k])))
	}
	c.Kind, c.X, c.Y, c.W, c.H, c.Mask = CmdMask, x0, y0, w, h, ref
}
