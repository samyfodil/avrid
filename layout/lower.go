package layout

import (
	"cmp"
	"math"
	"slices"
	"unsafe"

	"github.com/samyfodil/avrid/font"
	kernels "github.com/samyfodil/avrid/kern"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/scan"
	"github.com/samyfodil/avrid/style"
)

// maxLowered is the largest mask a rectangle drawn under a transform
// takes, in pixels.
const maxLowered = 1 << 22

// lowerDef is a transformed group inside another whose lowering waits for
// the outer one's, so that its commands go straight to the canvas under
// both matrices: its record, its matrix and its runs, defRuns[Lo:Hi].
type lowerDef struct {
	ri     uint32
	m      [6]float32
	Lo, Hi uint32
}

// lowerDefs are the groups waiting in a group, and their runs.
type lowerDefs struct {
	defs []lowerDef
	runs []Run
}

// of is the matrix command i goes under in a group lowered under m: m,
// or m after the matrix of the waiting group that holds it.
func (d *lowerDefs) of(i uint32, m [6]float32) ([6]float32, int) {
	for k := range d.defs {
		for _, r := range d.runs[d.defs[k].Lo:d.defs[k].Hi] {
			if r.Lo <= i && i < r.Hi {
				return mat6(m, d.defs[k].m), k
			}
		}
	}
	return m, -1
}

// lowerXform draws the transformed group whose commands are runs, but for
// its own record src[ri], straight onto the canvas under m, as Chrome
// paints a transformed box's content: each run of rectangles of a color
// filled as one antialiased path, and each glyph drawn from its outline
// under the transform. The commands of the groups waiting in it, defs, go
// under their matrices too. The commands keep their places, now in device space
// and clipped by clip. It reports false, changing nothing, when the group
// holds anything else.
func (e *engine) lowerXform(src []Cmd, runs []Run, ri uint32, m [6]float32, clip uint32, clips []Clip, defs lowerDefs, frame *pagemem.Arena) bool {
	if !e.canLower(src, runs, ri, m, clips, defs) {
		return false
	}
	e.liveClipRuns(src, runs, m, defs, frame)
	var groupRun *clipRun
	defer e.fillThrough(nil)
	pens := e.pens.Slice()
	var group *Cmd
	var sides lowSides
	gdef := -1
	// own is the group's record when m is its matrix put on the page:
	// what is drawn under it alone can be mapped as Chrome maps it, from
	// the border box's corner.
	var own *Xform
	if r := &src[ri]; r.Mask != 0 {
		if xf := (*Xform)(e.mem.Ptr(r.Mask)); recentred(xf.M, xf.BoxAt) == m && xf.Parts.M == xf.M {
			own = xf
		}
	}
	for _, r := range runs {
		for i := r.Lo; i < r.Hi; i++ {
			c := &src[i]
			whole, last, band := e.bandAt(src, i, r.Hi)
			if band && i != ri && !whole.Draws() {
				i = last
				continue
			}
			if i == ri || !c.Draws() && !band {
				continue
			}
			mm, d := defs.of(i, m)
			// A clip run stands for the overflow clip the command was
			// cut to, which goes.
			kept := c.Clip
			if band {
				kept = whole.Clip
			}
			if clip == keepClip && e.clipsRun(src, runs, i, kept) {
				kept = 0
			}
			// Skia fills what it draws through an antialiased clip in
			// runs.
			cr := e.rleAt(i)
			if group != nil && cr != groupRun {
				e.fillThrough(groupRun)
				group = e.lowerRects(group, &sides, frame)
			}
			e.fillThrough(cr)
			if band {
				group = e.lowerRects(group, &sides, frame)
				br := e.bandRunAt(src, i)
				e.lowerBands(src, br, e.bandRefill(src, br), &mm, frame)
				if clip != keepClip {
					kept = clip
				}
				for k := br.lo; k < br.hi; k++ {
					src[k].Clip = kept
				}
				br.raw, br.clip = kept, kept
				i = last
				continue
			}
			if ds := e.dashSideAt(src, i); ds != nil && ds.hi <= r.Hi {
				group = e.lowerRects(group, &sides, frame)
				e.lowerDashes(src, ds, &mm, frame)
				c.Clip = kept
				if clip != keepClip {
					c.Clip = clip
				}
				i = ds.hi - 1
				continue
			}
			if as := e.alphaSidesAt(src, i); as != nil && as.hi <= r.Hi {
				group = e.lowerRects(group, &sides, frame)
				sides.m, sides.at = rectSpace(mm, d, own)
				e.lowerAlphaSides(src, as, &sides, frame)
				c.Clip = kept
				if clip != keepClip {
					c.Clip = clip
				}
				i = as.hi - 1
				continue
			}
			switch c.Kind {
			case CmdLayer, CmdLayerEnd:
				group = e.lowerRects(group, &sides, frame)
				e.lowerLayer(c, &mm, frame)
			case CmdShape:
				group = e.lowerRects(group, &sides, frame)
				if !pixelMove(&mm) {
					// Filled again under the matrix, the shape covers what
					// the columns just outside it did.
					for k := int(i) + 1; k < min(int(i)+3, len(src)) && bleedSide(c, &src[k]) >= 0; k++ {
						src[k].W = 0
					}
				}
				switch sh := (*Shape)(e.mem.Ptr(c.Mask)); {
				case (sh.Repeated != 0 || sh.Grad != 0) && pixelMove(&mm):
					c.X += int32(mm[4])
					c.Y += int32(mm[5])
				case sh.Repeated != 0 || sh.Grad != 0:
					if d < 0 && own != nil {
						e.lowerGradientTiles(c, &mm, &own.Parts, own.BoxAt, frame)
					} else {
						e.lowerGradientTiles(c, &mm, nil, [2]int32{}, frame)
					}
				case sh.FillImage == 0 && d < 0 && own != nil:
					e.lowerShape(c, &mm, &own.Parts, own.BoxAt, frame)
				case sh.FillImage == 0:
					e.lowerShape(c, &mm, nil, [2]int32{}, frame)
				case pixelMove(&mm):
					c.X += int32(mm[4])
					c.Y += int32(mm[5])
				case d < 0 && own != nil:
					e.lowerImageShape(c, &mm, &own.Parts, own.BoxAt, frame)
				default:
					e.lowerImageShape(c, &mm, nil, [2]int32{}, frame)
				}
			case CmdShadow:
				group = e.lowerRects(group, &sides, frame)
				e.lowerShadow(c, &mm, mapScale(&mm), frame)
			case CmdMask, CmdMaskTwo, CmdMaskPipe:
				if c.Kind == CmdMaskTwo {
					// Moved, its pixels are no longer those Skia blitted.
					c.Kind = CmdMask
				}
				group = e.lowerRects(group, &sides, frame)
				if pr := e.patternOf(c); pr != nil && !pixelMove(&mm) {
					e.lowerPattern(c, pr, &mm, frame)
				} else if quarterTurn(&mm) {
					e.turnMask(c, &mm, frame)
				} else if moveOnly(&mm) {
					e.moveMask(c, &mm, frame)
				} else if rf := e.liftedRefill(src, i); rf != nil {
					e.lowerRefill(c, rf, &mm, frame)
				} else if q := e.sideQuadOf(c); q != nil {
					e.lowerSide(c, q, &mm, frame)
				} else {
					e.moveMask(c, &mm, frame)
				}
			case CmdImage:
				group = e.lowerRects(group, &sides, frame)
				switch {
				case quarterTurn(&mm):
					e.turnImage(c, &mm, frame)
				case pixelMove(&mm):
					c.X += int32(mm[4])
					c.Y += int32(mm[5])
				case d < 0 && own != nil:
					e.lowerImage(c, &mm, &own.Parts, own.BoxAt, frame)
				default:
					e.lowerImage(c, &mm, nil, [2]int32{}, frame)
				}
			case CmdRect:
				// Blink draws the four sides of a border of one color as
				// one, and any other rectangle by itself.
				if group != nil && (gdef != d || sides.n == len(sides.r)) {
					group = e.lowerRects(group, &sides, frame)
				}
				if group == nil {
					sides.n = 0
					sides.m, sides.at = rectSpace(mm, d, own)
				}
				q := [4]int32{c.X - sides.at[0], c.Y - sides.at[1], c.X + c.W - sides.at[0], c.Y + c.H - sides.at[1]}
				e.lowerQuad(&sides.m, q[0], q[1], q[2], q[3], group == nil)
				sides.r[sides.n] = q
				sides.n++
				switch {
				case group != nil:
					c.W, c.H = 0, 0
				case borderFrame(src, i, r.Hi):
					group, gdef, groupRun = c, d, cr
				default:
					e.lowerRects(c, &sides, frame)
				}
			default:
				group = e.lowerRects(group, &sides, frame)
				e.lowerGlyph(c, penOf(pens, i), &mm)
			}
			c.Clip = kept
			if clip != keepClip {
				c.Clip = clip
			}
		}
	}
	e.fillThrough(groupRun)
	e.lowerRects(group, &sides, frame)
	e.fillThrough(nil)
	e.clipLowered(src, runs, m, defs, frame)
	return true
}

// rectSpace is the matrix rectangles drawn under mm go under, and the
// point they are measured from: the corner of the box whose transforms
// make mm, own, which Chrome draws the box from, for those of no group
// waiting in it (d < 0), else the page's.
func rectSpace(mm [6]float32, d int, own *Xform) ([6]float32, [2]int32) {
	if d < 0 && own != nil {
		if cm, ok := own.Parts.Canvas([2]float32{float32(own.BoxAt[0]), float32(own.BoxAt[1])}); ok {
			return cm, own.BoxAt
		}
	}
	return mm, [2]int32{}
}

// keepClip, passed to lowerXform as the clip, leaves the commands' own.
const keepClip = ^uint32(0)

// canLower reports whether lowerXform can lower the group.
func (e *engine) canLower(src []Cmd, runs []Run, ri uint32, m [6]float32, clips []Clip, defs lowerDefs) bool {
	pens := e.pens.Slice()
	// A clip rectangle around the rounded rectangle that clips a layer
	// the command is in clips nothing more, and goes.
	var rounded [16]*LayerMask
	depth := 0
	inRounded := func(k uint32) bool {
		if k == 0 || int(k) > len(clips) {
			return k == 0
		}
		r := &clips[k-1]
		for d := depth - 1; d >= 0; d-- {
			if lm := rounded[d]; lm != nil {
				return float32(r.X0) <= lm.Box[0] && float32(r.Y0) <= lm.Box[1] && float32(r.X1) >= lm.Box[2] && float32(r.Y1) >= lm.Box[3]
			}
		}
		return false
	}
	fits := func(m *[6]float32, c *Cmd, side, area int64) bool {
		x0, y0, x1, y1 := lowerBounds(m, c)
		return x1-x0 < side && y1-y0 < side && (x1-x0)*(y1-y0) <= area && x0 > -1<<24 && y0 > -1<<24 && x1 < 1<<24 && y1 < 1<<24
	}
	for _, r := range runs {
		for i := r.Lo; i < r.Hi; i++ {
			c := &src[i]
			mm, _ := defs.of(i, m)
			if whole, last, ok := e.bandAt(src, i, r.Hi); ok && i != ri {
				br := e.bandRunAt(src, i)
				rf := e.bandRefill(src, br)
				// One too large to fill whole that is only moved or
				// turned is filled a part at a time, by fillRows.
				huge := br.lazy && int64(whole.W)*int64(whole.H) > svgMaxArea && (moveOnly(&mm) || quarterTurn(&mm))
				if whole.Draws() && (!inRounded(whole.Clip) && !e.clipsRun(src, runs, i, whole.Clip) || !moveOnly(&mm) && !quarterTurn(&mm) && (rf == nil || rf.hair) ||
					!invertible(mm) || !huge && !fits(&mm, &whole, 1<<15, maxLowered)) {
					return false
				}
				i = last
				continue
			}
			if ds := e.dashSideAt(src, i); ds != nil && ds.hi <= r.Hi && i != ri {
				if !inRounded(c.Clip) && !e.clipsRun(src, runs, i, c.Clip) || !invertible(mm) || !fits(&mm, &Cmd{X: ds.x, Y: ds.y, W: ds.w, H: ds.h}, 1<<14, maxLowered/4) {
					return false
				}
				i = ds.hi - 1
				continue
			}
			switch {
			case i == ri:
			case c.Kind == CmdXform:
				return false
			case !c.Draws():
			case !inRounded(c.Clip) && !e.clipsRun(src, runs, i, c.Clip):
				return false
			case c.Kind == CmdShape || c.Kind == CmdShadow:
				if c.Kind == CmdShape {
					sh := (*Shape)(e.mem.Ptr(c.Mask))
					if sh.FillImage != 0 && e.imageShape(c, sh) && (pixelMove(&mm) || invertible(mm)) {
						break
					}
					if (sh.Repeated != 0 && sh.FillImage == 0 || sh.Grad != 0) && plainShape(sh) && (pixelMove(&mm) || invertible(mm)) && fits(&mm, c, 1<<14, maxLowered/4) {
						break
					}
					if sh.Sides != 0 && !moveOnly(&mm) || sh.Fill != 0 && !e.movableFill(c, sh) {
						return false
					}
				} else if (*BoxShadow)(e.mem.Ptr(c.Mask)).Inset != 0 {
					return false
				}
				if !fits(&mm, c, 1<<14, maxLowered/4) {
					return false
				}
			case c.Kind == CmdLayer || c.Kind == CmdLayerEnd:
				if !fits(&mm, c, 1<<15, maxLowered) {
					return false
				}
				if c.Kind == CmdLayerEnd {
					depth = max(depth-1, 0)
					break
				}
				if depth == len(rounded) {
					return false
				}
				rounded[depth] = nil
				if c.Mask != 0 {
					rounded[depth] = (*LayerMask)(e.mem.Ptr(c.Mask))
				}
				depth++
			case c.Kind == CmdRect:
				if !fits(&mm, e.shownOf(&mm, c), 1<<15, maxLowered) {
					return false
				}
			case c.Kind == CmdMask || c.Kind == CmdMaskTwo || c.Kind == CmdMaskPipe:
				refill := c.Kind != CmdMaskPipe && e.liftedRefill(src, i) != nil
				if !quarterTurn(&mm) && !((moveOnly(&mm) || (c.Kind == CmdMask && (e.sideQuadOf(c) != nil || e.patternOf(c) != nil) || refill) && invertible(mm)) && fits(&mm, c, 1<<14, maxLowered/4)) {
					return false
				}
			case c.Kind == CmdImage:
				if !pixelMove(&mm) && !quarterTurn(&mm) && (!invertible(mm) || e.isFrame(c.Mask) || !fits(&mm, c, 1<<14, maxLowered/4)) {
					return false
				}
			case c.Kind == CmdGlyph || c.Kind == CmdGlyphLCD || c.Kind == CmdGlyphGray:
				p := penOf(pens, i)
				if p == nil || p.lowered || mul(p.size, mapScale(&mm)) > maxMaskText {
					return false
				}
			default:
				return false
			}
		}
	}
	return true
}

// penOf is the pen of glyph command i, if pens has it.
func penOf(pens []glyphPen, i uint32) *glyphPen {
	k, ok := slices.BinarySearchFunc(pens, i, func(p glyphPen, c uint32) int { return cmp.Compare(p.cmd, c) })
	if !ok {
		return nil
	}
	return &pens[k]
}

// mapScale is how much m scales lengths, the root of how much it scales
// areas.
func mapScale(m *[6]float32) float32 {
	return float32(math.Sqrt(math.Abs(float64(mul(m[0], m[3]) - mul(m[1], m[2])))))
}

// mat6 is the map that applies b, then a.
func mat6(a, b [6]float32) [6]float32 {
	return [6]float32{
		mul(a[0], b[0]) + mul(a[2], b[1]), mul(a[1], b[0]) + mul(a[3], b[1]),
		mul(a[0], b[2]) + mul(a[2], b[3]), mul(a[1], b[2]) + mul(a[3], b[3]),
		mul(a[0], b[4]) + mul(a[2], b[5]) + a[4], mul(a[1], b[4]) + mul(a[3], b[5]) + a[5],
	}
}

// lowerLayer moves layer command c under m: its bounds to the pixels they
// cover, and its rounded clip, if any, drawn as the coverage Skia clips
// with.
func (e *engine) lowerLayer(c *Cmd, m *[6]float32, frame *pagemem.Arena) {
	ox, oy := c.X, c.Y
	x0, y0, x1, y1 := lowerBounds(m, c)
	c.X, c.Y, c.W, c.H = int32(x0), int32(y0), int32(x1-x0), int32(y1-y0)
	if c.Mask == 0 {
		return
	}
	if c.Kind == CmdLayerEnd && c.Color&LayerSaved != 0 {
		for k, r := range LayerOpRects(e.mem, c.Mask) {
			op := Cmd{X: ox + r[0], Y: oy + r[1], W: r[2] - r[0], H: r[3] - r[1]}
			bx0, by0, bx1, by1 := lowerBounds(m, &op)
			LayerOpRects(e.mem, c.Mask)[k] = [4]int32{int32(bx0) - c.X, int32(by0) - c.Y, int32(bx1) - c.X, int32(by1) - c.Y}
		}
		return
	}
	lm := (*LayerMask)(e.mem.Ptr(c.Mask))
	if lm.Shape != 0 {
		e.lowerClipShape(lm, m, frame)
		return
	}
	if lm.Cov != 0 {
		return
	}
	p := &e.rast().path
	p.Reset()
	rrectPath(p, lm.Box[0], lm.Box[1], lm.Box[2], lm.Box[3], &lm.R)
	p.Transform(*m)
	fx0, fy0 := float32(math.Inf(1)), float32(math.Inf(1))
	fx1, fy1 := float32(math.Inf(-1)), float32(math.Inf(-1))
	for _, q := range p.Points {
		fx0, fy0, fx1, fy1 = min(fx0, q.X), min(fy0, q.Y), max(fx1, q.X), max(fy1, q.Y)
	}
	mx0, my0 := int32(math.Floor(float64(fx0))), int32(math.Floor(float64(fy0)))
	w, h := int32(math.Ceil(float64(fx1)))-mx0, int32(math.Ceil(float64(fy1)))-my0
	if w <= 0 || h <= 0 || int64(w)*int64(h) > maxLowered {
		lm.CovRect = [4]int32{}
		lm.Cov = frame.Alloc(1, 16)
		return
	}
	lm.Cov = frame.Alloc(uint32(w*h), 16)
	// Skia fills a clip's path in runs, as it keeps the clip.
	rs := e.rast()
	rs.fill.RLE = true
	e.fillDevice(p, scan.NonZero, e.mem.Slice(lm.Cov, uint32(w*h)), w, h, mx0, my0)
	rs.fill.RLE = false
	lm.CovRect = [4]int32{mx0, my0, mx0 + w, my0 + h}
}

// lowerShape turns shape command c, a rounded rectangle or the ring
// between two in one color, into the mask Skia fills its path with under
// m. If parts is not nil, m is made of its transforms on a box at at, and
// unless m only moves, the shape and its gradient are mapped as Chrome
// maps them, from the box's corner.
func (e *engine) lowerShape(c *Cmd, m *[6]float32, parts *style.Parts, at [2]int32, frame *pagemem.Arena) {
	sh := (*Shape)(e.mem.Ptr(c.Mask))
	cm, local := *m, false
	if parts != nil && !moveOnly(m) {
		cm, local = parts.Canvas([2]float32{float32(at[0]), float32(at[1])})
	}
	if !local {
		cm, at = *m, [2]int32{}
	}
	x0, y0, x1, y1 := float32(c.X-at[0]), float32(c.Y-at[1]), float32(c.X+c.W-at[0]), float32(c.Y+c.H-at[1])
	p := &e.rast().path
	p.Reset()
	rule := scan.NonZero
	if col := columns(&cm); sh.stroke > 1 && sh.Hole != 0 && max(col[0], col[1])*float32(sh.stroke) > 1 {
		// Blink strokes a border as wide all round down its middle, which
		// Skia strokes before it maps the outline, following curves as
		// closely as the matrix magnifies them.
		e.ringCenter(x0, y0, x1, y1, sh.stroke, &sh.R)
		e.rast().stroker.Stroke(p, &e.rast().center, float32(sh.stroke), 4, scan.ButtCap, scan.MiterJoin, max(col[0], col[1]))
	} else if in := sh.Bleed; in != ([4]float32{}) {
		ir := insetRadiiF(&sh.R, in)
		rrectPath(p, x0+in[3], y0+in[0], x1-in[1], y1-in[2], &ir)
	} else {
		if sh.Square {
			// Blink fills to the layer's bounds, past the clip that cuts it.
			const out = 4
			rectPath(p, x0-out, y0-out, x1+out, y1+out)
		} else {
			rrectPath(p, x0, y0, x1, y1, &sh.R)
		}
		if sh.Hole != 0 {
			rrectPath(p, x0+float32(sh.In[3]), y0+float32(sh.In[0]), x1-float32(sh.In[1]), y1-float32(sh.In[2]), &sh.HR)
			rule = scan.EvenOdd
		}
	}
	p.Transform(cm)
	pts := p.Points
	upright := sh.Hole == 0 && sh.Sides == 0 && len(pts) == 4 && pts[0].Y == pts[1].Y && pts[1].X == pts[2].X && pts[2].Y == pts[3].Y && pts[3].X == pts[0].X
	var mask pagemem.Ref
	var mx, my, w, h int32
	if upright {
		mask, mx, my, w, h = e.lowerUpright(frame)
	} else {
		mask, mx, my, w, h = e.lowerFill(rule, sh.Fill == 0, frame)
	}
	if sh.Sides != 0 && mask != 0 {
		// Only moved, the pixels nearest the sides kept are found as
		// where the shape lands.
		dx, dy := m[4], m[5]
		dst := e.mem.Slice(mask, uint32(w*h))
		for y := range h {
			for x := range w {
				if k := y*w + x; dst[k] != 0 && !sh.Nearest(x0+dx, y0+dy, x1+dx, y1+dy, float32(mx+x)+0.5, float32(my+y)+0.5) {
					dst[k] = 0
				}
			}
		}
	}
	if sh.Fill != 0 && mask != 0 {
		gr := frame.AllocUninit(uint32(unsafe.Sizeof(Gradient{})), 4)
		g := (*Gradient)(e.mem.Ptr(gr))
		*g = *(*Gradient)(e.mem.Ptr(sh.Fill))
		org := [2]int32{-mx, -my}
		if moveOnly(m) {
			// Only moved, the gradient moves with it: its tile's origin by
			// whole pixels, and the gradient by the fraction left.
			tx, ty := float32(math.Floor(float64(m[4]))), float32(math.Floor(float64(m[5])))
			g.Off = [2]float32{m[4] - tx, m[5] - ty}
			org = [2]int32{c.X + sh.Tile[0] + int32(tx) - mx, c.Y + sh.Tile[1] + int32(ty) - my}
		} else {
			// Skia maps the canvas's pixels to the gradient through its
			// matrix.
			g.Xf = kernels.SkMatrix{cm[0], cm[2], cm[4], cm[1], cm[3], cm[5]}
			g.Off = [2]float32{float32(c.X + sh.Tile[0] - at[0]), float32(c.Y + sh.Tile[1] - at[1])}
		}
		mf := frame.Alloc(uint32(unsafe.Sizeof(MaskFill{})), 4)
		*(*MaskFill)(e.mem.Ptr(mf)) = MaskFill{Cov: mask, Grad: gr, Org: org}
		c.Kind, c.X, c.Y, c.W, c.H, c.Mask, c.Color = CmdMaskFill, mx, my, w, h, mf, 0
		return
	}
	c.Kind, c.X, c.Y, c.W, c.H, c.Mask = CmdMaskTwo, mx, my, w, h, mask
	if upright {
		c.Kind = CmdMask
	}
}

// lowerUpright fills into a new mask the rectangle whose corners are the
// four points of the path in e.rast().path, in canvas pixels, as Skia
// fills a rectangle its matrix keeps upright: the mask and its rectangle.
func (e *engine) lowerUpright(frame *pagemem.Arena) (pagemem.Ref, int32, int32, int32, int32) {
	p := &e.rast().path
	x0, y0, w, h := pathPixels(p)
	if !(w > 0 && h > 0 && int64(w)*int64(h) <= maxLowered) {
		return 0, 0, 0, 0, 0
	}
	ref := e.lowerMask(w, h, false, frame)
	q := p.Points
	antiFillRect(e.mem.Slice(ref, uint32(w*h)), w, x0, y0, min(q[0].X, q[2].X), min(q[0].Y, q[2].Y), max(q[0].X, q[2].X), max(q[0].Y, q[2].Y))
	return ref, x0, y0, w, h
}

// invertible reports whether m maps the plane onto itself.
func invertible(m [6]float32) bool {
	_, ok := invert6(m)
	return ok
}

// lowerSide fills mitered border side c, whose mask was filled from q,
// under m, as Blink fills its polygon.
func (e *engine) lowerSide(c *Cmd, q *sidePoly, m *[6]float32, frame *pagemem.Arena) {
	p := &e.rast().path
	p.Reset()
	for k, v := range q.q {
		x, y := float32(c.X+v[0]), float32(c.Y+v[1])
		if k == 0 {
			p.MoveTo(x, y)
		} else {
			p.LineTo(x, y)
		}
	}
	p.Close()
	p.Transform(*m)
	mask, mx, my, w, h := e.lowerFill(scan.NonZero, true, frame)
	c.Kind, c.X, c.Y, c.W, c.H, c.Mask = CmdMaskTwo, mx, my, w, h, mask
}

// liftedRefill is the kept path of SVG mask command i of src, if lowering
// can fill it again whole: a path its viewport's clip cuts nothing of,
// or one a clip run cuts as Skia clips it.
func (e *engine) liftedRefill(src []Cmd, i uint32) *svgRefill {
	c := &src[i]
	r := e.refillOf(c)
	if r == nil || !r.plain || r.region != 0 || r.hair || r.w != c.W || r.h != c.H || r.nv == 0 {
		return nil
	}
	cl := r.clip
	if cl[0] <= r.x-1 && cl[1] <= r.y-1 && cl[2] >= r.x+r.w+1 && cl[3] >= r.y+r.h+1 {
		return r
	}
	if cr := e.clipRunOf(src, i); cr != nil && cr.hasAA {
		return r
	}
	return nil
}

// lowerRefill fills SVG mask command c again from its kept path r under
// m, as Skia fills the shape on the canvas.
func (e *engine) lowerRefill(c *Cmd, r *svgRefill, m *[6]float32, frame *pagemem.Arena) {
	p, rule := e.refillPath(r)
	p.ScaleTranslate(1, 1, float32(c.X-r.x), float32(c.Y-r.y))
	p.Transform(*m)
	if r.rect && m[1] == 0 && m[2] == 0 {
		mask, mx, my, w, h := e.lowerUpright(frame)
		c.Kind, c.X, c.Y, c.W, c.H, c.Mask = CmdMask, mx, my, w, h, mask
		return
	}
	mask, mx, my, w, h := e.lowerFill(rule, true, frame)
	c.Kind, c.X, c.Y, c.W, c.H, c.Mask = CmdMaskTwo, mx, my, w, h, mask
}

// bandRefill is the kept path of the mask the run of bands br of src
// paints, if lowering can fill it again whole, as liftedRefill has it, or
// a hairline's, which only a move fills again.
func (e *engine) bandRefill(src []Cmd, br *bandRun) *svgRefill {
	r := e.runRefill(br)
	if r == nil || !r.plain || r.region != 0 || r.nv == 0 {
		return nil
	}
	cl := r.clip
	if cl[0] <= r.x-1 && cl[1] <= r.y-1 && cl[2] >= r.x+r.w+1 && cl[3] >= r.y+r.h+1 {
		return r
	}
	if cr := e.clipRunOf(src, br.lo); cr != nil && cr.hasAA {
		return r
	}
	return nil
}

// runRefill is the record of the path the mask the run of bands br
// paints was filled from, nil if none is kept.
func (e *engine) runRefill(br *bandRun) *svgRefill {
	if br.rec <= 0 || int(br.rec) > e.svgRefills.Len() {
		return nil
	}
	r := e.svgRefills.At(int(br.rec - 1))
	if (r.bands == 0 || uint32(r.cmd-1) != br.lo) && (r.overCmd == 0 || uint32(r.overCmd-1) != br.lo) {
		return nil
	}
	return r
}

// lowerBands fills the mask that the run of bands br of src paints again
// from its kept path r, if not nil, under m, as lowerRefill and moveMask
// fill a whole mask, or else moves the mask the bands cut under m, which
// only moves, as moveMask does, and cuts it anew into the run's bands. A
// quarter turn turns each band as turnMask turns a mask.
func (e *engine) lowerBands(src []Cmd, br *bandRun, r *svgRefill, m *[6]float32, frame *pagemem.Arena) {
	run := src[br.lo:br.hi]
	corner, bands := &run[0], run[1:]
	kind := CmdMaskTwo
	if moveOnly(m) || quarterTurn(m) {
		// Moved, its pixels are no longer those Skia blitted.
		kind = CmdMask
	}
	for k := range run {
		run[k].Kind = kind
	}
	c := Cmd{X: corner.X + br.box[0], Y: corner.Y + br.box[1], W: br.box[2] - br.box[0], H: br.box[3] - br.box[1]}
	tx, ty := float32(c.X)+m[4], float32(c.Y)+m[5]
	x0, y0 := int32(math.Floor(float64(tx))), int32(math.Floor(float64(ty)))
	w, h := c.W, c.H
	if moveOnly(m) && r != nil {
		if tx != float32(x0) {
			w++
		}
		if ty != float32(y0) {
			h++
		}
		dx, dy := c.X-r.x, c.Y-r.y
		if cl := r.clip; !(cl[0]+dx <= x0-1 && cl[1]+dy <= y0-1 && cl[2]+dx >= x0+w+1 && cl[3]+dy >= y0+h+1) {
			r = nil
		}
	}
	if br.lazy && (pixelMove(m) || quarterTurn(m) || r == nil) {
		e.fillBands(src, br, frame)
	}
	br.lazy = false
	if pixelMove(m) {
		for k := range run {
			run[k].X += int32(m[4])
			run[k].Y += int32(m[5])
		}
		return
	}
	if quarterTurn(m) {
		for k := range bands {
			e.turnMask(&bands[k], m, frame)
		}
		ex, ey := int32(m[4]), int32(m[5])
		if m[1] == 1 {
			corner.X, corner.Y = ex-c.Y-c.H, ey+c.X
		} else {
			corner.X, corner.Y = ex+c.Y, ey-c.X-c.W
		}
		br.box = [4]int32{0, 0, c.H, c.W}
		return
	}
	const far = 1 << 30
	switch {
	case r == nil:
		if c.W <= 0 || c.H <= 0 || int64(c.W)*int64(c.H) > svgMaxArea {
			// Too large to move whole, it is dropped, as svgRasterPath
			// drops a shape too large to fill.
			e.cutBands(frame, bands, nil, nil, c.X, c.Y, 0, 0)
			return
		}
		tmp := e.svgTmpArena()
		mark := tmp.Mark()
		defer tmp.Release(mark)
		c.Mask = e.unband(tmp, bands, c.X, c.Y, c.W, c.H)
		e.moveMask(&c, m, tmp)
		x0, y0, w, h = c.X, c.Y, c.W, c.H
		e.cutBands(frame, bands, e.mem.Slice(c.Mask, uint32(w*h)), nil, x0, y0, w, h)
	case moveOnly(m) && r.hair:
		tmp := e.svgTmpArena()
		mark := tmp.Mark()
		defer tmp.Release(mark)
		n := uint32(w * h)
		ref := tmp.Alloc(2*n, 16)
		mask := e.mem.Slice(ref, n)
		p, _ := e.refillPath(r)
		p.ScaleTranslate(1, 1, tx-float32(r.x)-float32(x0), ty-float32(r.y)-float32(y0))
		again := e.mem.Slice(ref+pagemem.Ref(n), n)
		e.rast().fill.HairTiles(p, scan.Cap(r.cap), r.alpha, mask, again, int(w), int(h), int(w), int(x0), int(y0), -far, -far, far, far)
		if uint32(r.overCmd-1) == br.lo {
			mask = again
		}
		e.cutBands(frame, bands, mask, nil, x0, y0, w, h)
	case moveOnly(m):
		p, rule := e.refillPath(r)
		p.ScaleTranslate(1, 1, tx-float32(r.x), ty-float32(r.y))
		e.fillRows(frame, bands, x0, y0, w, h, false, func(mask, _ []byte, y, rows int32) {
			e.fillClipped(p, rule, mask, w, rows, x0, y, [4]int32{-far, -far, far, far})
		})
	default:
		p, rule := e.refillPath(r)
		p.ScaleTranslate(1, 1, float32(c.X-r.x), float32(c.Y-r.y))
		p.Transform(*m)
		x0, y0, w, h = pathPixels(p)
		bx0, by0, bx1, by1 := lowerBounds(m, &c)
		if !(bx1-bx0 < 1<<15 && by1-by0 < 1<<15 && bx0 > -1<<24 && by0 > -1<<24 && bx1 < 1<<24 && by1 < 1<<24 && w > 0 && h > 0 && int64(w)*int64(h) <= maxLowered) {
			x0, y0, w, h = c.X, c.Y, 0, 0
		}
		e.fillRows(frame, bands, x0, y0, w, h, true, func(mask, marks []byte, y, rows int32) {
			e.fillMarkedInto(p, rule, mask, marks, w, rows, x0, y)
		})
	}
	corner.X, corner.Y = x0, y0
	br.box = [4]int32{0, 0, w, h}
}

// fillBands fills the bands of run br of src, if they wait for it, from
// the kept path of the mask they cut, as svgRasterPath fills it in a
// transformed box.
func (e *engine) fillBands(src []Cmd, br *bandRun, frame *pagemem.Arena) {
	if !br.lazy {
		return
	}
	br.lazy = false
	r := e.runRefill(br)
	corner := &src[br.lo]
	x0, y0, w, h := corner.X+br.box[0], corner.Y+br.box[1], br.box[2]-br.box[0], br.box[3]-br.box[1]
	if r == nil || w <= 0 || h <= 0 {
		return
	}
	f := &e.rast().fill
	rle, low := f.RLE, e.lowClip
	f.RLE, e.lowClip = false, nil
	p, rule := e.refillPath(r)
	p.ScaleTranslate(1, 1, float32(corner.X-r.x-x0), float32(corner.Y-r.y-y0))
	at := y0
	e.fillRows(frame, src[br.lo+1:br.hi], x0, y0, w, h, r.two, func(mask, marks []byte, y, rows int32) {
		p.ScaleTranslate(1, 1, 0, float32(at-y))
		at = y
		f.Mark(marks)
		f.Fill(p, rule, mask, int(w), int(rows), int(w))
		f.Mark(nil)
	})
	f.RLE, e.lowClip = rle, low
}

// fillRows fills a mask w×h at (x, y), with its marks if two, into the
// bands that paint it by fill(mask, marks, y0, rows) for the rows from
// y0, as cutBands cuts the whole: whole if it is svgMaxArea pixels at
// most, else a part of whole bands' rows at a time, each of at most
// svgMaxArea pixels unless one band's rows are more. Its edges' coverage
// in the rows either side of a part's edge can differ from the whole's,
// which a mask that large has no whole to match.
func (e *engine) fillRows(frame *pagemem.Arena, bands []Cmd, x, y, w, h int32, two bool, fill func(mask, marks []byte, y0, rows int32)) {
	k := int32(len(bands))
	per := bandRows(h, k)
	if w <= 0 || h <= 0 || k == 0 || int64(w)*int64(per) > 4*svgMaxArea {
		e.cutBands(frame, bands, nil, nil, x, y, 0, 0)
		return
	}
	step := h
	if int64(w)*int64(h) > svgMaxArea {
		step = max(int32(svgMaxArea/(int64(w)*int64(per))), 1) * per
	}
	tmp := e.svgTmpArena()
	b := int32(0)
	for at := int32(0); at < h; at += step {
		rows := min(step, h-at)
		mark := tmp.Mark()
		n := uint32(w * rows)
		size := n
		if two {
			size = 2 * n
		}
		buf := e.mem.Slice(tmp.Alloc(size, 16), size)
		var marks []byte
		if two {
			marks = buf[n:]
		}
		fill(buf[:n], marks, y+at, rows)
		nb := min((rows+per-1)/per, k-b)
		e.cutBands(frame, bands[b:b+nb], buf[:n], marks, x, y+at, w, rows)
		b += nb
		tmp.Release(mark)
	}
	e.cutBands(frame, bands[b:], nil, nil, x, y+h, 0, 0)
}

// unband is a new mask in arena, w×h at (x, y), of the coverage bands
// cut.
func (e *engine) unband(arena *pagemem.Arena, bands []Cmd, x, y, w, h int32) pagemem.Ref {
	ref := arena.Alloc(uint32(w*h), 16)
	dst := e.mem.Slice(ref, uint32(w*h))
	for k := range bands {
		b := &bands[k]
		if b.W <= 0 || b.H <= 0 || b.Mask == 0 {
			continue
		}
		src := e.mem.Slice(b.Mask, uint32(b.W*b.H))
		for row := max(b.Y, y); row < min(b.Y+b.H, y+h); row++ {
			copy(dst[(row-y)*w+b.X-x:], src[(row-b.Y)*b.W:(row-b.Y+1)*b.W])
		}
	}
	return ref
}

// movableFill reports whether lowerShape can move shape command c's fill,
// sh's: a gradient Skia maps, drawn once over all the shape.
func (e *engine) movableFill(c *Cmd, sh *Shape) bool {
	if sh.FillImage != 0 || sh.Repeated != 0 || sh.Lim[0] > 0 || sh.Lim[1] > 0 || sh.Lim[2] < c.W || sh.Lim[3] < c.H {
		return false
	}
	return (*Gradient)(e.mem.Ptr(sh.Fill)).Skia != 0
}

// pixelMove reports whether m only moves, by whole pixels.
func pixelMove(m *[6]float32) bool {
	return m[0] == 1 && m[1] == 0 && m[2] == 0 && m[3] == 1 && m[4] == float32(math.Round(float64(m[4]))) && m[5] == float32(math.Round(float64(m[5])))
}

// moveOnly reports whether m only moves.
func moveOnly(m *[6]float32) bool {
	return m[0] == 1 && m[1] == 0 && m[2] == 0 && m[3] == 1
}

// moveMask moves mask command c by m, which only moves. A
// fraction of a pixel fills its kept path again where it lands, as Chrome
// draws it there, or else resamples its coverage as Skia's bilinear filter
// resamples the layer it would be drawn in.
func (e *engine) moveMask(c *Cmd, m *[6]float32, frame *pagemem.Arena) {
	tx, ty := float32(c.X)+m[4], float32(c.Y)+m[5]
	x0, y0 := int32(math.Floor(float64(tx))), int32(math.Floor(float64(ty)))
	fx, fy := tx-float32(x0), ty-float32(y0)
	if fx == 0 && fy == 0 || c.W <= 0 || c.H <= 0 {
		c.X, c.Y = x0, y0
		return
	}
	w, h := c.W, c.H
	if fx != 0 {
		w++
	}
	if fy != 0 {
		h++
	}
	ref := frame.Alloc(uint32(w*h), 16)
	dst := e.mem.Slice(ref, uint32(w*h))
	if r := e.refillOf(c); r != nil && r.plain && r.region == 0 && r.w == c.W && r.h == c.H {
		dx, dy := c.X-r.x, c.Y-r.y
		cl := r.clip
		if cl[0]+dx <= x0-1 && cl[1]+dy <= y0-1 && cl[2]+dx >= x0+w+1 && cl[3]+dy >= y0+h+1 {
			p, rule := e.refillPath(r)
			const far = 1 << 30
			if r.hair {
				p.ScaleTranslate(1, 1, tx-float32(r.x)-float32(x0), ty-float32(r.y)-float32(y0))
				rs := e.rast()
				n := int(w * h)
				if cap(rs.over) < n {
					rs.over = make([]byte, n)
				}
				again := rs.over[:n]
				clear(again)
				out := dst
				if c.Mask == r.over {
					out = e.mem.Slice(frame.Alloc(uint32(n), 16), uint32(n))
				}
				rs.fill.HairTiles(p, scan.Cap(r.cap), r.alpha, out, again, int(w), int(h), int(w), int(x0), int(y0), -far, -far, far, far)
				if c.Mask == r.over {
					copy(dst, again)
				}
			} else {
				p.ScaleTranslate(1, 1, tx-float32(r.x), ty-float32(r.y))
				e.fillClipped(p, rule, dst, w, h, x0, y0, [4]int32{-far, -far, far, far})
			}
			c.X, c.Y, c.W, c.H, c.Mask = x0, y0, w, h, ref
			return
		}
	}
	src := e.mem.Slice(c.Mask, uint32(c.W*c.H))
	// The sample at a pixel's center falls fx and fy past the source's:
	// the pixel before takes weight fx, Skia's low precision weights in
	// 256ths, the last tap the rest.
	w00 := uint32(mul(fx, fy) * 256)
	w10 := uint32(mul(1-fx, fy) * 256)
	w01 := uint32(mul(fx, 1-fy) * 256)
	w11 := 256 - w00 - w10 - w01
	kernels.Resample(dst, src, int(c.W), int(c.H), int(w), int(h), w00, w10, w01, w11)
	c.X, c.Y, c.W, c.H, c.Mask = x0, y0, w, h, ref
}

// quarterTurn reports whether m turns by a quarter, either way, and moves
// by whole pixels, so that it maps pixels to pixels.
func quarterTurn(m *[6]float32) bool {
	whole := func(v float32) bool { return v == float32(math.Floor(float64(v))) }
	return m[0] == 0 && m[3] == 0 && (m[1] == 1 && m[2] == -1 || m[1] == -1 && m[2] == 1) && whole(m[4]) && whole(m[5])
}

// turnImage moves image command c under m, a quarter turn: a copy of its
// image turned with it takes its place.
func (e *engine) turnImage(c *Cmd, m *[6]float32, frame *pagemem.Arena) {
	im := (*Image)(e.mem.Ptr(c.Mask))
	w, h := im.W, im.H
	if w == 0 || h == 0 {
		return
	}
	e.list.Copied = e.list.Copied || !im.Kept
	src := unsafe.Slice((*uint32)(e.mem.Ptr(im.Pix)), (w+1)*(h+1))
	pix := frame.AllocUninit(4*(w+1)*(h+1), 4)
	dst := unsafe.Slice((*uint32)(e.mem.Ptr(pix)), (w+1)*(h+1))
	// The turned image is h wide, its rows h+1 long.
	cw := m[1] == 1
	for j := range h {
		for i := range w {
			if cw {
				dst[i*(h+1)+h-1-j] = src[j*(w+1)+i]
			} else {
				dst[(w-1-i)*(h+1)+j] = src[j*(w+1)+i]
			}
		}
	}
	for i := range w {
		dst[i*(h+1)+h] = dst[i*(h+1)+h-1]
	}
	copy(dst[w*(h+1):], dst[(w-1)*(h+1):w*(h+1)])
	ref := frame.Alloc(uint32(unsafe.Sizeof(Image{})), 4)
	*(*Image)(e.mem.Ptr(ref)) = Image{Pix: pix, W: h, H: w}
	ex, ey := int32(m[4]), int32(m[5])
	if cw {
		c.X, c.Y = ex-c.Y-c.H, ey+c.X
	} else {
		c.X, c.Y = ex+c.Y, ey-c.X-c.W
	}
	c.W, c.H, c.Mask = c.H, c.W, ref
}

// lowerImage draws image command c under m, which neither moves it by
// whole pixels nor turns it a quarter, as Skia draws an image rect under
// a matrix: through the matrix, covered antialiased. If parts is not nil,
// m is made of its transforms on a box at at, and the image is mapped as
// Chrome maps it, from the box's corner.
func (e *engine) lowerImage(c *Cmd, m *[6]float32, parts *style.Parts, at [2]int32, frame *pagemem.Arena) {
	xi := ImageXf{Img: c.Mask, Xf: kernels.SkMatrix{m[0], m[2], m[4], m[1], m[3], m[5]},
		Dst: [4]float32{float32(c.X), float32(c.Y), float32(c.X + c.W), float32(c.Y + c.H)}, Alpha: 255}
	if parts != nil {
		if cm, ok := parts.Canvas([2]float32{float32(at[0]), float32(at[1])}); ok {
			xi.Xf = kernels.SkMatrix{cm[0], cm[2], cm[4], cm[1], cm[3], cm[5]}
			xi.Dst = [4]float32{float32(c.X - at[0]), float32(c.Y - at[1]), float32(c.X + c.W - at[0]), float32(c.Y + c.H - at[1])}
		}
	}
	// cc decodes the image for the scale the matrix draws it at, the
	// lengths of its columns.
	if im := (*Image)(e.mem.Ptr(c.Mask)); im.W > 0 && im.H > 0 {
		col := columns(m)
		k := [2]float32{float32(float32(c.W)/float32(im.W)) * col[0], float32(float32(c.H)/float32(im.H)) * col[1]}
		if r, _ := e.mip(c.Mask, [4]int32{0, 0, int32(im.W), int32(im.H)}, k); r != 0 {
			xi.Img = r
		}
	}
	if im := (*Image)(e.mem.Ptr(xi.Img)); im.W > 0 && im.H > 0 {
		xi.Local = rectToRect([4]float32{0, 0, float32(im.W), float32(im.H)}, xi.Dst)
	}
	e.lowerXfRect(c, &xi, nil, nil, frame)
}

// lowerXfRect makes c the CmdImageXf that draws xi: over the pixels Xf
// maps Dst to, rounded by r if not nil, through their coverage unless it
// is a rectangle Xf keeps upright. If box is not nil, Dst is drawn through
// box rounded by r as an antialiased clip, which Skia fills in runs: Cov
// is the clip's coverage, with the marks of its runs, where Xf keeps the
// rectangle upright, for paint to cut as Skia's SkAAClipBlitter does the
// rectangle's blits, and else the product of the clip's coverage and the
// rectangle's, which Skia fills in runs too under such a clip, its edges
// cut in each tile to the bounds of what the clip covers there.
func (e *engine) lowerXfRect(c *Cmd, xi *ImageXf, r *[4][2]float32, box *[4]float32, frame *pagemem.Arena) {
	if r == nil {
		r = &[4][2]float32{}
	}
	p := &e.rast().path
	p.Reset()
	xf := [6]float32{xi.Xf[0], xi.Xf[3], xi.Xf[1], xi.Xf[4], xi.Xf[2], xi.Xf[5]}
	if box != nil {
		rrectPath(p, box[0], box[1], box[2], box[3], r)
	} else {
		rrectPath(p, xi.Dst[0], xi.Dst[1], xi.Dst[2], xi.Dst[3], r)
	}
	p.Transform(xf)
	var x0, y0, w, h int32
	switch {
	case box != nil:
		xi.Clip, xi.box, xi.r = true, *box, *r
		x0, y0, w, h = pathPixels(p)
		if !(w > 0 && h > 0 && int64(w)*int64(h) <= maxLowered) {
			w, h = 0, 0
		} else {
			xi.Cov, xi.Starts = frame.Alloc(2*uint32(w*h), 16), xi.Xf.Kind() < 3
			e.fillXfClip(xi, x0, y0, w, h, [4]int{})
		}
	case xi.Xf.Kind() < 3 && *r == ([4][2]float32{}):
		x0, y0, w, h = pathPixels(p)
	case xi.Xf.Kind() < 3:
		// Skia's legacy blitter shades each run of the fill from its
		// first pixel.
		if x0, y0, w, h = pathPixels(p); w > 0 && h > 0 && int64(w)*int64(h) <= maxLowered {
			n := uint32(w * h)
			xi.Cov, xi.Starts = frame.Alloc(2*n, 16), true
			f := &e.rast().fill
			f.Starts(e.mem.Slice(xi.Cov+pagemem.Ref(n), n))
			e.fillClipped(p, scan.NonZero, e.mem.Slice(xi.Cov, n), w, h, x0, y0, [4]int32{max(x0, int32(e.grid.X)), max(y0, int32(e.grid.Y)), x0 + w, y0 + h})
			f.Starts(nil)
		} else {
			w, h = 0, 0
		}
	default:
		if xi.Cov, x0, y0, w, h = e.lowerFill(scan.NonZero, false, frame); xi.Cov == 0 {
			w, h = 0, 0
		}
	}
	ref := frame.Alloc(uint32(unsafe.Sizeof(ImageXf{})), 4)
	*(*ImageXf)(e.mem.Ptr(ref)) = *xi
	c.Kind, c.X, c.Y, c.W, c.H, c.Mask, c.Color = CmdImageXf, x0, y0, w, h, ref, 0
}

// fillXfClip fills in Cov, w×h from canvas pixel (x0, y0), of image xi
// drawn through a clip (see lowerXfRect), from the corner of layer, if
// it is not empty, the layer Skia saves that the image is drawn in.
func (e *engine) fillXfClip(xi *ImageXf, x0, y0, w, h int32, layer [4]int) {
	n := uint32(w * h)
	clear(e.mem.Slice(xi.Cov, 2*n))
	p := &e.rast().path
	p.Reset()
	rrectPath(p, xi.box[0], xi.box[1], xi.box[2], xi.box[3], &xi.r)
	xf := [6]float32{xi.Xf[0], xi.Xf[3], xi.Xf[1], xi.Xf[4], xi.Xf[2], xi.Xf[5]}
	p.Transform(xf)
	f := &e.rast().fill
	f.RLE, f.Layer = true, layer
	if xi.Starts {
		f.Starts(e.mem.Slice(xi.Cov+pagemem.Ref(n), n))
		e.fillMarked(p, scan.NonZero, xi.Cov, w, h, x0, y0, false)
		f.Starts(nil)
	} else {
		e.fillMarked(p, scan.NonZero, xi.Cov, w, h, x0, y0, false)
		p.Reset()
		rrectPath(p, xi.Dst[0], xi.Dst[1], xi.Dst[2], xi.Dst[3], &[4][2]float32{})
		p.Transform(xf)
		cov, in := e.mem.Slice(xi.Cov, n), e.mem.Slice(xi.Cov+pagemem.Ref(n), n)
		f.FillMasked(p, scan.NonZero, in, int(w), int(h), int(w), int(x0), int(y0), cov, int(w))
		for i, a := range in {
			cov[i] = mulDiv255Round(a, cov[i])
		}
	}
	f.RLE, f.Layer = false, [4]int{}
}

// saveClip fills again the clip image c is drawn through, a shape's or
// an image's under a matrix, from the corner of layer, x0, y0, x1, y1
// in canvas pixels, which Skia saves wherever c is drawn.
func (e *engine) saveClip(c *Cmd, layer [4]int32) {
	switch c.Kind {
	case CmdShape:
		sh := (*Shape)(e.mem.Ptr(c.Mask))
		if sh.Tiles == 0 {
			return
		}
		sh.layer = [4]int32{layer[0] - c.X, layer[1] - c.Y, layer[2] - c.X, layer[3] - c.Y}
		e.shapeStroke, e.shapeInset = sh.stroke, sh.Bleed
		e.shapeTiles(sh, c.X, c.Y, c.X+c.W, c.Y+c.H)
		e.shapeStroke, e.shapeInset = 0, [4]float32{}
	case CmdImageXf:
		if xi := (*ImageXf)(e.mem.Ptr(c.Mask)); xi.Clip && xi.Cov != 0 {
			e.fillXfClip(xi, c.X, c.Y, c.W, c.H, [4]int{int(layer[0]), int(layer[1]), int(layer[2]), int(layer[3])})
		}
	}
}

// saveShape fills again shape command i of cmds, filled in a color, from
// the corner of layer, x0, y0, x1, y1 in canvas pixels, which Skia saves
// wherever it is drawn and clips it to, where a side of the layer cuts
// through its edge.
func (e *engine) saveShape(cmds []Cmd, i int, layer [4]int32) {
	c := &cmds[i]
	sh := (*Shape)(e.mem.Ptr(c.Mask))
	if sh.Tiles == 0 || sh.Fill != 0 || sh.Clip || sh.Shader || sh.tiled.plain {
		return
	}
	sh.layer = [4]int32{layer[0] - c.X, layer[1] - c.Y, layer[2] - c.X, layer[3] - c.Y}
	e.refillShape(cmds, i)
}

// columns are the lengths of m's columns, how much it stretches each
// way, which cc decodes an image for.
func columns(m *[6]float32) [2]float32 {
	return [2]float32{length(m[0], m[1]), length(m[2], m[3])}
}

// length is the length of vector (x, y), as SkPoint::Length computes it.
func length(x, y float32) float32 {
	return float32(math.Sqrt(float64(float32(x*x) + float32(y*y))))
}

// plainShape reports whether shape sh is a rectangle, cut by no corners,
// hole or sides, over a part of it that is not empty.
func plainShape(sh *Shape) bool {
	return sh.R == [4][2]float32{} && sh.Tiles == 0 && uncut(sh)
}

// uncut reports whether shape sh is a box, its corners rounded or not,
// cut by no hole or sides, over a part of it that is not empty.
func uncut(sh *Shape) bool {
	return sh.Hole == 0 && sh.Sides == 0 && sh.Bleed == [4]float32{} && !(sh.AARect[2] > sh.AARect[0]) &&
		sh.Lim[0] < sh.Lim[2] && sh.Lim[1] < sh.Lim[3]
}

// shaderRRect reports whether Blink fills shape sh, w×h, with one image's
// shader through its rounded rectangle: the shape is a rounded box one
// tile covers, and the part of the image it shows is inside the image.
func (e *engine) shaderRRect(sh *Shape, w, h int32) bool {
	if sh.FillImage == 0 || sh.R == ([4][2]float32{}) || sh.Rep != 0 || sh.Lim != [4]int32{0, 0, w, h} || !uncut(sh) {
		return false
	}
	img, s := sh.Fill, sh.Src
	if sh.Base != 0 {
		img, s = sh.Base, sh.BaseFit
	}
	im := (*Image)(e.mem.Ptr(img))
	return s[2] > 0 && s[3] > 0 && s[0] >= 0 && s[1] >= 0 && s[0]+s[2] <= float32(im.W) && s[1]+s[3] <= float32(im.H)
}

// imageShape reports whether image shape sh, command c's, can be drawn
// through a matrix: a rectangle filled with tiles or with one tile's part,
// that part drawn through its rounded box as a clip, or Blink's fast path
// for a rounded box, which one tile covers with its source inside the
// image.
func (e *engine) imageShape(c *Cmd, sh *Shape) bool {
	if sh.Rep&RepFloat != 0 {
		return false
	}
	l := &sh.Lim
	switch {
	case clipRRect(sh):
	case sh.R != ([4][2]float32{}):
		return e.shaderRRect(sh, c.W, c.H)
	case !plainShape(sh):
		return false
	}
	return sh.Rep != 0 || sh.Img == [4]float32{float32(l[0]), float32(l[1]), float32(l[2] - l[0]), float32(l[3] - l[1])} && sh.Src[2] > 0 && sh.Src[3] > 0
}

// lowerImageShape draws image shape command c under m, which neither
// moves it by whole pixels nor leaves it as it is, as Skia fills a
// rectangle with an image shader under a matrix: through the matrix,
// covered antialiased. Tiles are the image scaled onto one at their
// phase, as Blink makes a pattern; otherwise Skia maps the source
// rectangle onto the part drawn, sampling the pixels it touches. If parts
// is not nil, m is made of its transforms on a box at at, and the image is
// mapped as Chrome maps it, from the box's corner.
func (e *engine) lowerImageShape(c *Cmd, m *[6]float32, parts *style.Parts, at [2]int32, frame *pagemem.Arena) {
	sh := (*Shape)(e.mem.Ptr(c.Mask))
	img, scale, s := sh.Fill, sh.Scale, sh.Src
	if sh.Base != 0 {
		// Drawn at another scale, cc decodes another level of the image.
		img = sh.Base
		if sh.Rep != 0 {
			scale = [2]float32{sh.BaseFit[0], sh.BaseFit[1]}
		} else {
			s = sh.BaseFit
		}
	}
	xi := ImageXf{Img: img, Xf: kernels.SkMatrix{m[0], m[2], m[4], m[1], m[3], m[5]}, Alpha: 255, Rep: uint8(sh.Rep & 3)}
	if parts == nil {
		at = [2]int32{}
	} else if cm, ok := parts.Canvas([2]float32{float32(at[0]), float32(at[1])}); ok {
		xi.Xf = kernels.SkMatrix{cm[0], cm[2], cm[4], cm[1], cm[3], cm[5]}
	} else {
		at = [2]int32{}
	}
	bx, by := float32(c.X-at[0]), float32(c.Y-at[1])
	l := &sh.Lim
	xi.Dst = [4]float32{bx + float32(l[0]), by + float32(l[1]), bx + float32(l[2]), by + float32(l[3])}
	im := (*Image)(e.mem.Ptr(img))
	col := columns(m)
	clip := clipRRect(sh)
	if sh.R != ([4][2]float32{}) && !clip {
		// Blink fills the rounded box with a shader of the whole image,
		// clamped, mapping the source onto the box, which cc decodes at
		// the scale the matrix draws it at.
		k := [2]float32{float32(sh.Img[2]/s[2]) * col[0], float32(sh.Img[3]/s[3]) * col[1]}
		if r, adj := e.mip(img, [4]int32{0, 0, int32(im.W), int32(im.H)}, k); r != 0 {
			xi.Img = r
			s = [4]float32{float32(s[0] * adj[0]), float32(s[1] * adj[1]), float32(s[2] * adj[0]), float32(s[3] * adj[1])}
		}
		xi.Local = rectToRect([4]float32{s[0], s[1], s[0] + s[2], s[1] + s[3]}, xi.Dst)
		e.lowerXfRect(c, &xi, &sh.R, nil, frame)
		return
	}
	if xi.Rep != 0 {
		if r, adj := e.mip(img, [4]int32{0, 0, int32(im.W), int32(im.H)}, [2]float32{float32(scale[0] * col[0]), float32(scale[1] * col[1])}); r != 0 {
			xi.Img = r
			scale = [2]float32{float32(scale[0] * (1 / adj[0])), float32(scale[1] * (1 / adj[1]))}
		}
		xi.Local = kernels.SkMatrix{scale[0], 0, bx + sh.Img[0], 0, scale[1], by + sh.Img[1]}
	} else {
		x0, y0 := max(int32(math.Floor(float64(s[0]))), 0), max(int32(math.Floor(float64(s[1]))), 0)
		x1 := min(int32(math.Ceil(float64(s[0]+s[2]))), int32(im.W))
		y1 := min(int32(math.Ceil(float64(s[1]+s[3]))), int32(im.H))
		if x1 <= x0 || y1 <= y0 {
			c.W, c.H = 0, 0
			return
		}
		k := [2]float32{float32(sh.Img[2]/s[2]) * col[0], float32(sh.Img[3]/s[3]) * col[1]}
		if r, adj := e.mip(img, [4]int32{x0, y0, x1 - x0, y1 - y0}, k); r != 0 {
			// cc decodes only that part, and Skia draws the scaled source
			// from it.
			xi.Img, im = r, (*Image)(e.mem.Ptr(r))
			l, t := s[0]-float32(x0), s[1]-float32(y0)
			rr, b := (s[0]+s[2])-float32(x0), (s[1]+s[3])-float32(y0)
			s = [4]float32{float32(l * adj[0]), float32(t * adj[1]), float32((rr - l) * adj[0]), float32((b - t) * adj[1])}
			x0, y0 = max(int32(math.Floor(float64(s[0]))), 0), max(int32(math.Floor(float64(s[1]))), 0)
			x1 = min(int32(math.Ceil(float64(s[0]+s[2]))), int32(im.W))
			y1 = min(int32(math.Ceil(float64(s[1]+s[3]))), int32(im.H))
		}
		xi.Local = rectToRect([4]float32{s[0], s[1], s[0] + s[2], s[1] + s[3]}, xi.Dst)
		if x0 > 0 || y0 > 0 || x1 < int32(im.W) || y1 < int32(im.H) {
			// Skia draws from the pixels the source touches, their edges
			// extended.
			xi.Sub = [4]int32{x0, y0, max(x1, x0+1), max(y1, y0+1)}
			xi.Local[2] += float32(xi.Local[0] * float32(x0))
			xi.Local[5] += float32(xi.Local[4] * float32(y0))
		}
	}
	if clip {
		// Blink draws the image through its rounded content box.
		e.lowerXfRect(c, &xi, &sh.R, &[4]float32{bx, by, bx + float32(c.W), by + float32(c.H)}, frame)
		return
	}
	e.lowerXfRect(c, &xi, nil, nil, frame)
}

// lowerGradientTiles draws shape command c, a gradient Blink repeats in
// tiles, under m, which does more than move it by whole pixels, as Skia
// draws Blink's picture shader of the tile under a matrix: the tile drawn
// into a bitmap as large as the matrix stretches it, rounded up, which is
// repeated through the matrix and sampled in floats. If parts is not nil,
// m is made of its transforms on a box at at, mapped from the box's
// corner.
func (e *engine) lowerGradientTiles(c *Cmd, m *[6]float32, parts *style.Parts, at [2]int32, frame *pagemem.Arena) {
	sh := (*Shape)(e.mem.Ptr(c.Mask))
	xi := ImageXf{Xf: kernels.SkMatrix{m[0], m[2], m[4], m[1], m[3], m[5]}, Alpha: 255, Rep: 3 | RepFloat}
	if parts == nil {
		at = [2]int32{}
	} else if cm, ok := parts.Canvas([2]float32{float32(at[0]), float32(at[1])}); ok {
		xi.Xf = kernels.SkMatrix{cm[0], cm[2], cm[4], cm[1], cm[3], cm[5]}
	} else {
		at = [2]int32{}
	}
	bx, by := float32(c.X-at[0]), float32(c.Y-at[1])
	l := &sh.Lim
	xi.Dst = [4]float32{bx + float32(l[0]), by + float32(l[1]), bx + float32(l[2]), by + float32(l[3])}
	// A tile on whole pixels is the gradient over it, unscaled, at Tile;
	// another, the part of it Blink's pattern draws, at Img.
	grad, src, scale, space := sh.Fill, [4]float32{0, 0, float32(sh.Tile[2]), float32(sh.Tile[3])}, [2]float32{1, 1}, [2]float32{}
	tileAt := [2]float32{bx + float32(sh.Tile[0]), by + float32(sh.Tile[1])}
	if sh.Grad != 0 {
		grad, src = sh.Grad, sh.GradSrc
		scale, space = [2]float32{sh.GradFit[0], sh.GradFit[1]}, [2]float32{sh.GradFit[2], sh.GradFit[3]}
		tileAt = [2]float32{bx + sh.Img[0], by + sh.Img[1]}
	}
	ref := e.frame.AllocUninit(uint32(unsafe.Sizeof(Gradient{})), 4)
	g := (*Gradient)(e.mem.Ptr(ref))
	*g = *(*Gradient)(e.mem.Ptr(grad))
	// Skia sizes the bitmap by how much the matrix and the pattern's
	// scale stretch each way.
	x := xi.Xf
	stretch := [2]float32{length(float32(x[0]*scale[0]), float32(x[3]*scale[0])), length(float32(x[1]*scale[1]), float32(x[4]*scale[1]))}
	var size [2]int32
	var k, d [2]float32
	for a := range 2 {
		tile := (src[a] + (src[a+2] + space[a])) - src[a]
		size[a] = int32(math.Ceil(float64(float32(stretch[a] * tile))))
		if size[a] <= 0 || size[a] > 4096 {
			c.W, c.H = 0, 0
			return
		}
		k[a] = float32(size[a]) / tile
		g.Piece[a], g.Piece[a+2] = k[a], float32(k[a]*-src[a])
		d[a] = float32((src[a]+src[a+2])*k[a]) + g.Piece[a+2]
	}
	xi.Img = e.gradientBitmap(g, size, d)
	xi.Local = kernels.SkMatrix{float32(scale[0] * (1 / k[0])), 0, tileAt[0], 0, float32(scale[1] * (1 / k[1])), tileAt[1]}
	e.lowerXfRect(c, &xi, nil, nil, frame)
}

// isFrame reports whether image ref is one a frame's document is painted
// into.
func (e *engine) isFrame(ref pagemem.Ref) bool {
	for _, f := range e.list.Frames.Slice() {
		if f.Image == ref {
			return true
		}
	}
	return false
}

// turnMask moves mask command c under m, a quarter turn: its pixels turn
// with it.
func (e *engine) turnMask(c *Cmd, m *[6]float32, frame *pagemem.Arena) {
	w, h := c.W, c.H
	if w <= 0 || h <= 0 {
		return
	}
	src := e.mem.Slice(c.Mask, uint32(w*h))
	ref := frame.AllocUninit(uint32(w*h), 16)
	dst := e.mem.Slice(ref, uint32(w*h))
	ex, ey := int32(m[4]), int32(m[5])
	if m[1] == 1 {
		// (x, y) goes to (e - y, x + f): row j becomes column h-1-j.
		for j := range h {
			for i := range w {
				dst[i*h+(h-1-j)] = src[j*w+i]
			}
		}
		c.X, c.Y = ex-c.Y-h, ey+c.X
	} else {
		// (x, y) goes to (y + e, f - x): column i becomes row w-1-i.
		for j := range h {
			for i := range w {
				dst[(w-1-i)*h+j] = src[j*w+i]
			}
		}
		c.X, c.Y = ex+c.Y, ey-c.X-w
	}
	c.W, c.H, c.Mask = h, w, ref
}

// lowerShadow turns outer box-shadow command c into the mask Chrome draws
// it with under m, whose areas scale by scale squared: the shadow's
// rounded rectangle filled under m, blurred in the canvas's pixels with
// the blur scaled as Skia scales it, and cut outside the box it is clipped
// out of.
func (e *engine) lowerShadow(c *Cmd, m *[6]float32, scale float32, frame *pagemem.Arena) {
	bs := (*BoxShadow)(e.mem.Ptr(c.Mask))
	ox, oy := float32(c.X), float32(c.Y)
	sigma := float64(mul(bs.Sigma, scale))
	b := int32(max(scan.BlurBorder(sigma), 0))
	p := &e.rast().path
	p.Reset()
	rrectPath(p, bs.Box[0]+ox, bs.Box[1]+oy, bs.Box[2]+ox, bs.Box[3]+oy, &bs.R)
	p.Transform(*m)
	// A shadow lowered as a layout or order before lowered it is copied.
	var rs *Rasters
	var k rasterKey
	if sx, sy, sw, sh := pathPixels(p); e.res != nil && e.res.Rasters != nil && sw > 0 && sh > 0 && int64(sw)*int64(sh) <= maxLowered {
		rs = e.res.Rasters
		x0, y0, w, h := sx-b, sy-b, sw+2*b, sh+2*b
		whole := e.svgPatterns > 0 || e.svgFilters > 0 || e.xformRec != 0
		k = rs.shadowKey(bs, ox, oy, m, sigma, x0, y0, w, h, whole, &e.rast().fill)
		mask := frame.AllocUninit(uint32(w*h), 16)
		if rs.get(k, e.mem.Slice(mask, uint32(w*h)), nil) {
			c.Kind, c.X, c.Y, c.W, c.H, c.Mask = CmdMask, x0, y0, w, h, mask
			return
		}
	}
	src, sx, sy, sw, sh := e.lowerFill(scan.NonZero, false, frame)
	c.W, c.H = 0, 0
	if sw <= 0 || sh <= 0 {
		return
	}
	mask, w, h := src, sw, sh
	if b > 0 {
		w, h = sw+2*b, sh+2*b
		mask = frame.Alloc(uint32(w*h), 16)
		e.blur(sigma, e.mem.Slice(src, uint32(sw*sh)), sw, sh, e.mem.Slice(mask, uint32(w*h)))
	}
	x0, y0 := sx-b, sy-b
	p.Reset()
	rrectPath(p, bs.Clip[0]+ox, bs.Clip[1]+oy, bs.Clip[2]+ox, bs.Clip[3]+oy, &bs.CR)
	p.Transform(*m)
	p.ScaleTranslate(1, 1, -float32(x0), -float32(y0))
	cut := frame.Alloc(uint32(w*h), 16)
	cov := e.mem.Slice(cut, uint32(w*h))
	e.rast().fill.Fill(p, scan.NonZero, cov, int(w), int(h), int(w))
	out := e.mem.Slice(mask, uint32(w*h))
	for i, v := range cov {
		out[i] = byte((uint32(out[i])*(255-uint32(v)) + 127) / 255)
	}
	if rs != nil {
		rs.put(k, out, nil)
	}
	c.Kind, c.X, c.Y, c.W, c.H, c.Mask = CmdMask, x0, y0, w, h, mask
}

// lowerFill fills the path in e.rast().path, in canvas pixels, by rule
// into a new mask, followed if two by its marks (see CmdMaskTwo): the
// mask and its rectangle.
func (e *engine) lowerFill(rule scan.FillRule, two bool, frame *pagemem.Arena) (pagemem.Ref, int32, int32, int32, int32) {
	p := &e.rast().path
	x0, y0, w, h := pathPixels(p)
	if !(w > 0 && h > 0 && int64(w)*int64(h) <= maxLowered) {
		return 0, 0, 0, 0, 0
	}
	ref := e.lowerMask(w, h, two, frame)
	e.fillMarked(p, rule, ref, w, h, x0, y0, two)
	return ref, x0, y0, w, h
}

// pathPixels is the rectangle of whole pixels p's points span: its left,
// top, width and height.
func pathPixels(p *scan.Path) (x0, y0, w, h int32) {
	fx0, fy0 := float32(math.Inf(1)), float32(math.Inf(1))
	fx1, fy1 := float32(math.Inf(-1)), float32(math.Inf(-1))
	for _, q := range p.Points {
		fx0, fy0, fx1, fy1 = min(fx0, q.X), min(fy0, q.Y), max(fx1, q.X), max(fy1, q.Y)
	}
	x0, y0 = int32(math.Floor(float64(fx0))), int32(math.Floor(float64(fy0)))
	return x0, y0, int32(math.Ceil(float64(fx1))) - x0, int32(math.Ceil(float64(fy1))) - y0
}

// lowerMask is a new w×h mask, followed if two by room for its marks.
func (e *engine) lowerMask(w, h int32, two bool, frame *pagemem.Arena) pagemem.Ref {
	if two {
		return frame.Alloc(uint32(2*w*h), 16)
	}
	return frame.Alloc(uint32(w*h), 16)
}

// fillMarked is fillDevice into mask ref, marking after it, if two, the
// pixels Skia's filler draws with blitAntiH2.
//
// A box drawn under a transform is drawn in place, so its first tiles clip
// it at the canvas's top and left.
func (e *engine) fillMarked(p *scan.Path, rule scan.FillRule, ref pagemem.Ref, w, h, x0, y0 int32, two bool) {
	n := uint32(w * h)
	var marks []byte
	if two {
		marks = e.mem.Slice(ref+pagemem.Ref(n), n)
	}
	e.fillMarkedInto(p, rule, e.mem.Slice(ref, n), marks, w, h, x0, y0)
}

// fillMarkedInto is fillMarked into mask, with marks if not nil.
func (e *engine) fillMarkedInto(p *scan.Path, rule scan.FillRule, mask, marks []byte, w, h, x0, y0 int32) {
	clip := [4]int32{max(x0, int32(e.grid.X)), max(y0, int32(e.grid.Y)), x0 + w, y0 + h}
	if marks == nil {
		e.fillClipped(p, rule, mask, w, h, x0, y0, clip)
		return
	}
	f := &e.rast().fill
	f.Mark(marks)
	e.fillClipped(p, rule, mask, w, h, x0, y0, clip)
	f.Mark(nil)
}

// lowerBounds is the pixels rectangle c covers under m.
func lowerBounds(m *[6]float32, c *Cmd) (x0, y0, x1, y1 int64) {
	fx0, fy0, fx1, fy1 := float32(math.Inf(1)), float32(math.Inf(1)), float32(math.Inf(-1)), float32(math.Inf(-1))
	for _, q := range [4][2]int32{{c.X, c.Y}, {c.X + c.W, c.Y}, {c.X, c.Y + c.H}, {c.X + c.W, c.Y + c.H}} {
		x, y := xmap(m, float32(q[0]), float32(q[1]))
		fx0, fy0, fx1, fy1 = min(fx0, x), min(fy0, y), max(fx1, x), max(fy1, y)
	}
	if !(fx0 <= fx1 && fy0 <= fy1) {
		return 0, 0, 1 << 30, 1 << 30
	}
	return int64(math.Floor(float64(fx0))), int64(math.Floor(float64(fy0))), int64(math.Ceil(float64(fx1))), int64(math.Ceil(float64(fy1)))
}

// shownOf is c, or, if a group lowered onto the canvas shows only part
// of it, the bounds of that part in c's space under m.
func (e *engine) shownOf(m *[6]float32, c *Cmd) *Cmd {
	v := e.lowShown
	inv, ok := invert6(*m)
	if v == nil || !ok {
		return c
	}
	u0, w0, u1, w1 := float32(math.Inf(1)), float32(math.Inf(1)), float32(math.Inf(-1)), float32(math.Inf(-1))
	for _, q := range [4][2]int32{{v[0], v[1]}, {v[2], v[1]}, {v[0], v[3]}, {v[2], v[3]}} {
		u, w := xmap(&inv, float32(q[0]), float32(q[1]))
		u0, w0, u1, w1 = min(u0, u), min(w0, w), max(u1, u), max(w1, w)
	}
	if !(u0 > -1<<30 && w0 > -1<<30 && u1 < 1<<30 && w1 < 1<<30) {
		return c
	}
	x0, y0 := max(c.X, floor32(u0)-1), max(c.Y, floor32(w0)-1)
	x1, y1 := min(c.X+c.W, int32(math.Ceil(float64(u1)))+1), min(c.Y+c.H, int32(math.Ceil(float64(w1)))+1)
	return &Cmd{X: x0, Y: y0, W: max(x1-x0, 0), H: max(y1-y0, 0)}
}

// xmap is point (x, y) under m.
func xmap(m *[6]float32, x, y float32) (float32, float32) {
	return mul(m[0], x) + mul(m[2], y) + m[4], mul(m[1], x) + mul(m[3], y) + m[5]
}

// lowerQuad adds rectangle [x0, x1)×[y0, y1) under m to e.rast().path, first
// emptying it if fresh.
func (e *engine) lowerQuad(m *[6]float32, x0, y0, x1, y1 int32, fresh bool) {
	if fresh {
		e.rast().path.Reset()
	}
	for k, q := range [4][2]int32{{x0, y0}, {x1, y0}, {x1, y1}, {x0, y1}} {
		x, y := xmap(m, float32(q[0]), float32(q[1]))
		if k == 0 {
			e.rast().path.MoveTo(x, y)
		} else {
			e.rast().path.LineTo(x, y)
		}
	}
	e.rast().path.Close()
}

// lowSides are the rectangles of the group lowerRects fills, before
// matrix m maps them, in the order they are drawn, n of them, measured
// from at: from the corner of the box whose transforms m is made of, as
// Chrome draws a box from its corner, or from the page's. The path holds
// them mapped.
type lowSides struct {
	r  [4][4]int32
	n  int
	m  [6]float32
	at [2]int32
}

// frame is the border box o (x0, y0, x1, y1) and widths w (top, right,
// bottom, left) of the border the rectangles draw if they are its four
// sides as borders lower them: top, bottom, left and right.
func (s *lowSides) frame() (o [4]int32, w [4]int32, ok bool) {
	if s.n != 4 {
		return o, w, false
	}
	t, b, l, r := s.r[0], s.r[1], s.r[2], s.r[3]
	if t[0] != b[0] || t[2] != b[2] || l[0] != t[0] || r[2] != t[2] || l[1] != t[3] || r[1] != t[3] || l[3] != b[1] || r[3] != b[1] ||
		!(l[2] < r[0]) || !(t[3] < b[1]) || t[1] >= t[3] || b[1] >= b[3] || l[0] >= l[2] || r[0] >= r[2] {
		return o, w, false
	}
	return [4]int32{t[0], t[1], t[2], b[3]}, [4]int32{t[3] - t[1], r[2] - r[0], b[3] - b[1], l[2] - l[0]}, true
}

// lowerRects turns rectangle command c, if any, into the mask of the path
// in e.rast().path, the rectangles of s under its matrix, filled as one,
// and returns nil.
func (e *engine) lowerRects(c *Cmd, s *lowSides, frame *pagemem.Arena) *Cmd {
	if c == nil {
		return nil
	}
	p := &e.rast().path
	o, bw, framed := s.frame()
	uniform := framed && bw[0] == bw[1] && bw[1] == bw[2] && bw[2] == bw[3]
	m := &s.m
	axis := m[1] == 0 && m[2] == 0
	if framed && !(uniform && axis) {
		// Blink fills a border of one color as a rectangle stroked down
		// its middle, if as wide all round, which Skia strokes as an outer
		// rectangle and an inner one the other way round, else as the
		// rectangles between its edges.
		p.Reset()
		in := [4]int32{o[0] + bw[3], o[1] + bw[0], o[2] - bw[1], o[3] - bw[2]}
		for k, r := range [2][4]int32{o, in} {
			q := [4][2]int32{{r[0], r[1]}, {r[2], r[1]}, {r[2], r[3]}, {r[0], r[3]}}
			if k == 1 && uniform {
				q[1], q[3] = q[3], q[1]
			}
			for j, v := range q {
				x, y := xmap(m, float32(v[0]), float32(v[1]))
				if j == 0 {
					p.MoveTo(x, y)
				} else {
					p.LineTo(x, y)
				}
			}
			p.Close()
		}
	}
	fx0, fy0 := float32(math.Inf(1)), float32(math.Inf(1))
	fx1, fy1 := float32(math.Inf(-1)), float32(math.Inf(-1))
	for _, q := range p.Points {
		fx0, fy0, fx1, fy1 = min(fx0, q.X), min(fy0, q.Y), max(fx1, q.X), max(fy1, q.Y)
	}
	x0, y0 := int32(math.Floor(float64(fx0))), int32(math.Floor(float64(fy0)))
	x1, y1 := int32(math.Ceil(float64(fx1))), int32(math.Ceil(float64(fy1)))
	pts := p.Points
	upright := len(pts) == 4 && pts[0].Y == pts[1].Y && pts[1].X == pts[2].X && pts[2].Y == pts[3].Y && pts[3].X == pts[0].X
	two := !upright && !(uniform && axis)
	if v := e.lowShown; v != nil && (!two || int64(x1-x0)*int64(y1-y0) > maxLowered) {
		// Each pixel of a rectangle or a frame is covered alone, and a
		// path too big to fill whole is filled where it shows.
		x0, y0, x1, y1 = max(x0, v[0]), max(y0, v[1]), min(x1, v[2]), min(y1, v[3])
	}
	w, h := x1-x0, y1-y0
	if w <= 0 || h <= 0 || int64(w)*int64(h) > maxLowered {
		c.W, c.H = 0, 0
		return nil
	}
	ref := e.lowerMask(w, h, two, frame)
	mask := e.mem.Slice(ref, uint32(w*h))
	c.Kind = CmdMask
	switch {
	case upright:
		// A rectangle the map keeps upright, which Skia fills as one.
		antiFillRect(mask, w, x0, y0, fx0, fy0, fx1, fy1)
	case uniform && axis:
		// A border as wide all round, which Skia strokes, the matrix
		// keeping it upright, as AntiFrameRect frames the rectangle down
		// its middle.
		half := float32(bw[0]) / 2
		l, t := xmap(m, float32(o[0])+half, float32(o[1])+half)
		r, b := xmap(m, float32(o[2])-half, float32(o[3])-half)
		AntiFrameRect(mask, w, x0, y0, min(l, r), min(t, b), max(l, r), max(t, b), abs32(m[0]*float32(bw[0])), abs32(m[3]*float32(bw[0])))
	default:
		rule := scan.NonZero
		if framed && !uniform {
			rule = scan.EvenOdd
		}
		e.fillMarked(p, rule, ref, w, h, x0, y0, true)
		c.Kind = CmdMaskTwo
	}
	c.X, c.Y, c.W, c.H, c.Mask = x0, y0, w, h, ref
	return nil
}

// AntiFillRect is antiFillRect, for a canvas filling a rectangle.
func AntiFillRect(mask []byte, w, x0, y0 int32, l, t, r, b float32) {
	antiFillRect(mask, w, x0, y0, l, t, r, b)
}

// AntiFrameRect covers in mask, w wide, whose first pixel is (x0, y0),
// the frame Skia's AntiFrameRect strokes around [l, r)×[t, b) sw wide and
// sh high in device pixels, its edges in 256ths of a pixel.
func AntiFrameRect(mask []byte, w, x0, y0 int32, l, t, r, b, sw, sh float32) {
	set := func(x, y, a int32) {
		x, y = x-x0, y-y0
		if x >= 0 && x < w && y >= 0 && int(y*w+x) < len(mask) {
			mask[y*w+x] = byte(min(a, 255))
		}
	}
	vline := func(x, y, n, a int32) {
		for i := range n {
			set(x, y+i, a)
		}
	}
	hline := func(x, y, n, a int32) {
		for i := range n {
			set(x+i, y, a)
		}
	}
	fill := func(l, t, r, b int32) {
		for y := t; y < b; y++ {
			hline(l, y, r-l, 255)
		}
	}
	scanline := func(L, y, R, alpha int32) {
		if L>>8 == (R-1)>>8 {
			set(L>>8, y, alpha*(R-L)>>8)
			return
		}
		left := L >> 8
		if L&0xff != 0 {
			set(left, y, alpha*(256-L&0xff)>>8)
			left++
		}
		rite := R >> 8
		hline(left, y, rite-left, alpha)
		if R&0xff != 0 {
			set(rite, y, alpha*(R&0xff)>>8)
		}
	}
	inv := func(a, b int32) int32 {
		p := a*b + 128
		return a + b - (p+p>>8)>>8
	}
	inner := func(L, y, R, alpha int32) {
		if L>>8 == (R-1)>>8 {
			wd := R - L
			set(L>>8, y, inv(alpha, wd-wd>>8))
			return
		}
		left := L >> 8
		if L&0xff != 0 {
			set(left, y, inv(alpha, L&0xff))
			left++
		}
		rite := R >> 8
		hline(left, y, rite-left, alpha)
		if R&0xff != 0 {
			set(rite, y, inv(alpha, ^R&0xff))
		}
	}
	// Unlike a filled rectangle's, the frame's edges are cut to 256ths.
	dot8 := func(v float32) int32 { return int32(float32(v * 256)) }
	rx, ry := sw/2, sh/2
	if r-l == 0 {
		ry = 0
	}
	if b-t == 0 {
		rx = 0
	}
	oL, oT, oR, oB := dot8(l-rx), dot8(t-ry), dot8(r+rx), dot8(b+ry)
	rx, ry = sw-rx, sh-ry
	iL, iT, iR, iB := dot8(l+rx), dot8(t+ry), dot8(r-rx), dot8(b-ry)
	align := func(e1, e2 *int32) {
		if *e1>>8 == *e2>>8 {
			*e2 -= *e1 & 0xff
			*e1 &^= 0xff
		}
	}
	if sw < 1 || sh < 1 {
		align(&oL, &iL)
		align(&oT, &iT)
		align(&iR, &oR)
		align(&iB, &oB)
	}
	if oL < oR && oT < oB {
		top := oT >> 8
		if top == (oB-1)>>8 {
			scanline(oL, top, oR, oB-oT-1)
		} else {
			if oT&0xff != 0 {
				scanline(oL, top, oR, 256-oT&0xff)
				top++
			}
			bot := oB >> 8
			if n := bot - top; n > 0 {
				left := oL >> 8
				if left == (oR-1)>>8 {
					vline(left, top, n, oR-oL-1)
				} else {
					if oL&0xff != 0 {
						vline(left, top, n, 256-oL&0xff)
					}
					if oR&0xff != 0 {
						vline(oR>>8, top, n, oR&0xff)
					}
				}
			}
			if oB&0xff != 0 {
				scanline(oL, bot, oR, oB&0xff)
			}
		}
	}
	ceil := func(v int32) int32 { return (v + 0xff) >> 8 }
	ol, ot, or, ob := ceil(oL), ceil(oT), oR>>8, oB>>8
	if iL >= iR || iT >= iB {
		fill(ol, ot, or, ob)
		return
	}
	il, it, ir, ib := iL>>8, iT>>8, ceil(iR), ceil(iB)
	fill(ol, ot, or, it)
	fill(ol, it, il, ib)
	fill(ir, it, or, ib)
	fill(ol, ib, or, ob)
	top := iT >> 8
	if top == (iB-1)>>8 {
		if a := 256 - (iB - iT); a != 0 {
			inner(iL, top, iR, a)
		}
		return
	}
	if iT&0xff != 0 {
		inner(iL, top, iR, iT&0xff)
		top++
	}
	bot := iB >> 8
	if n := bot - top; n > 0 {
		if iL&0xff != 0 {
			vline(iL>>8, top, n, iL&0xff)
		}
		if iR&0xff != 0 {
			vline(iR>>8, top, n, ^iR&0xff)
		}
	}
	if iB&0xff != 0 {
		inner(iL, bot, iR, ^iB&0xff)
	}
}

// antiFillRect covers [l, r)×[t, b) in mask, w wide, whose first pixel is
// (x0, y0), as Skia's antifillrect does: the edges in 256ths of a pixel,
// partial rows and columns covered by how much of them the rectangle
// takes.
func antiFillRect(mask []byte, w, x0, y0 int32, l, t, r, b float32) {
	L, T, R, B := fdot8(l)-x0<<8, fdot8(t)-y0<<8, fdot8(r)-x0<<8, fdot8(b)-y0<<8
	if L >= R || T >= B {
		return
	}
	set := func(x, y, a int32) {
		if x >= 0 && x < w && y >= 0 && int(y*w+x) < len(mask) {
			mask[y*w+x] = byte(min(a, 255))
		}
	}
	scanline := func(y, alpha int32) {
		if L>>8 == (R-1)>>8 {
			set(L>>8, y, alpha*(R-L)>>8)
			return
		}
		left := L >> 8
		if L&0xff != 0 {
			set(left, y, alpha*(256-L&0xff)>>8)
			left++
		}
		rite := R >> 8
		for x := max(left, 0); x < min(rite, w); x++ {
			set(x, y, alpha)
		}
		if R&0xff != 0 {
			set(rite, y, alpha*(R&0xff)>>8)
		}
	}
	top := T >> 8
	if top == (B-1)>>8 {
		scanline(top, B-T-1)
		return
	}
	if T&0xff != 0 {
		scanline(top, 256-T&0xff)
		top++
	}
	bot := B >> 8
	for y := max(top, 0); y < min(bot, int32(len(mask))/w); y++ {
		left := L >> 8
		if left == (R-1)>>8 {
			set(left, y, R-L-1)
			continue
		}
		if L&0xff != 0 {
			set(left, y, 256-L&0xff)
			left++
		}
		rite := R >> 8
		for x := max(left, 0); x < min(rite, w); x++ {
			set(x, y, 255)
		}
		if R&0xff != 0 {
			set(rite, y, R&0xff)
		}
	}
	if B&0xff != 0 {
		scanline(bot, B&0xff)
	}
}

// lowerGlyph redraws glyph command c, drawn with pen p, under m: from its
// outline, with its origin on the quarter pixel Skia rounds it to, along
// the axes the transform keeps the baseline on.
func (e *engine) lowerGlyph(c *Cmd, p *glyphPen, m *[6]float32) {
	p.lowered = true
	ix, sub := glyphAt(p.x, p.round)
	g0 := e.glyph(int(p.face), p.g, p.size, sub, int(p.blur), int(p.syn))
	ox := float32(c.X-int32(g0.Left)) + (p.x - float32(ix))
	oy := float32(c.Y - int32(g0.Top))
	dx, dy := xmap(m, ox, oy)
	x, y, g := e.xformGlyph(int(p.face), p.g, p.size, int(p.syn), [4]float32{m[0], m[1], m[2], m[3]}, dx, dy, p.round, float32(p.blur)/4)
	c.Kind, c.X, c.Y, c.W, c.H, c.Mask = glyphKind(g, mul(p.size, mapScale(m))), x, y, int32(g.W), int32(g.H), g.Mask
	if p.blur != 0 {
		c.Kind = CmdGlyph
	}
}

// xformGlyph is glyph g of face at size under linear map t, blurred for a
// shadow of blur radius blur px, its origin
// at (dx, dy) on the canvas, and where its mask goes: Skia rounds the
// origin to quarter pixels along the axes the baseline may lie off whole
// pixels on, and to whole pixels across a baseline the map keeps level
// or upright.
func (e *engine) xformGlyph(face int, g uint16, size float32, syn int, t [4]float32, dx, dy float32, round bool, blur float32) (x, y int32, gl font.Glyph) {
	qx, fx := quarterPx(dx)
	qy, fy := quarterPx(dy)
	switch {
	case round:
		qx, fx = int32(math.Floor(float64(dx)+0.5)), 0
		qy, fy = int32(math.Floor(float64(dy)+0.5)), 0
	case t[1] == 0:
		qy, fy = int32(math.Floor(float64(dy)+0.5)), 0
	case t[0] == 0:
		qx, fx = int32(math.Floor(float64(dx)+0.5)), 0
	}
	gl = e.fc.Transformed(face, g, min(size, maxGlyph), t, fx, fy, syn, blur)
	return qx + int32(gl.Left), qy + int32(gl.Top), gl
}

// quarterPx is v rounded to the nearest quarter pixel: its whole pixel and
// quarters past it.
func quarterPx(v float32) (int32, int) {
	q := math.Floor(float64(v)*4 + 0.5)
	f := math.Floor(q / 4)
	return int32(f), int(q - 4*f)
}
