package layout

import (
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/scan"
)

// clipRun is a run of commands [lo, hi), the first like first, drawn in a
// transformed box and clipped by Blink to rectangles of the page that
// clip nothing untransformed: to the pixels hard covers, as Skia clips
// without antialiasing, if hasHard, and to aa, rounded by r, antialiased,
// if hasAA. The rectangles are where first was drawn; live is set, and
// moved by how far the run was moved since, while it is lowered.
type clipRun struct {
	lo, hi         uint32
	first          Cmd
	hard, aa       [4]float32
	r              [4][2]float32
	hasHard, hasAA bool
	live           bool
	moved          [2]float32
	// rle is set while live if Skia draws the run through an
	// antialiased clip, filling its paths in runs. The clip's coverage is
	// then mask, over device pixels mbox (x0, y0, x1, y1), and box is the
	// bounds of its pixels, to which Skia cuts the paths it fills.
	rle       bool
	mask      pagemem.Ref
	mbox, box [4]int32
	// clip is the command opening the overflow clip the run is drawn in,
	// plus one, for a run that stands for it under the transform.
	clip uint32
}

// addClipRun keeps r as the run of commands [lo, hi), if a transform may
// clip it.
func (e *engine) addClipRun(lo, hi int, r clipRun) {
	if e.xformRec == 0 || e.dry || lo < 0 || hi <= lo || hi > e.list.Cmds.Len() {
		return
	}
	if e.clipRuns.Cap() == 0 {
		e.clipRuns = pagemem.NewVec[clipRun](e.frame, 8)
	}
	// Drop the runs of commands a layout took back.
	rs, n, k := e.clipRuns.Slice(), e.list.Cmds.Len(), 0
	for _, q := range rs {
		if int(q.hi) <= n {
			rs[k] = q
			k++
		}
	}
	e.clipRuns.Truncate(k)
	r.lo, r.hi, r.first = uint32(lo), uint32(hi), *e.list.Cmds.At(lo)
	e.clipRuns.Push(r)
}

// endClipRun keeps r as the run of the commands from lo drawn since, if
// any, dropping those of commands a layout took back.
func (e *engine) endClipRun(lo int, r clipRun) {
	e.addClipRun(lo, e.list.Cmds.Len(), r)
}

// clipRunOf is the clip run of src command i, if any.
func (e *engine) clipRunOf(src []Cmd, i uint32) *clipRun {
	rs := e.clipRuns.Slice()
	for k := range rs {
		r := &rs[k]
		if i >= r.lo && i < r.hi && int(r.hi) <= len(src) && sameCmd(&src[r.lo], &r.first) {
			return r
		}
	}
	return nil
}

// clipsRun reports whether clip k of command i of src, in runs, is the
// overflow clip of a clip run that clips it under the transform instead.
func (e *engine) clipsRun(src []Cmd, runs []Run, i, k uint32) bool {
	if k == 0 {
		return false
	}
	for _, r := range e.clipRuns.Slice() {
		if r.clip != 0 && i >= r.lo && i < r.hi && int(r.hi) <= len(src) && int(r.clip) <= len(src) &&
			uint32(src[r.clip-1].Mask) == k && sameCmd(&src[r.lo], &r.first) && inRuns(runs, i, i+1) {
			return true
		}
	}
	return false
}

// runClip reports whether clip command k of src, plus one, opens an
// overflow clip a clip run stands for under a transform.
func (e *engine) runClip(src []Cmd, k uint32) bool {
	for _, r := range e.clipRuns.Slice() {
		if r.clip == k && int(r.hi) <= len(src) && sameCmd(&src[r.lo], &r.first) {
			return true
		}
	}
	return false
}

func sameCmd(a, b *Cmd) bool {
	return a.Kind == b.Kind && a.Color == b.Color && a.Mask == b.Mask
}

// liveClipRuns notes where the clip runs in runs are, before they are
// lowered.
func (e *engine) liveClipRuns(src []Cmd, runs []Run, m [6]float32, defs lowerDefs, frame *pagemem.Arena) {
	rs := e.clipRuns.Slice()
	for k := range rs {
		cr := &rs[k]
		cr.live = int(cr.hi) <= len(src) && sameCmd(&src[cr.lo], &cr.first) && meetsRuns(runs, cr.lo, cr.hi)
		if cr.live {
			cr.moved = [2]float32{float32(src[cr.lo].X - cr.first.X), float32(src[cr.lo].Y - cr.first.Y)}
			mm := cr.matrix(m, defs)
			cr.rle = cr.hasAA && (cr.r != [4][2]float32{} || !(mm[1] == 0 && mm[2] == 0 && integralRect(&mm, cr.aa)))
			if cr.rle {
				e.buildClip(cr, &mm, frame)
			}
		}
	}
}

// buildClip makes the coverage of rle clip run cr under m as SkRasterClip
// does: the hard rectangle a region of the pixels whose centers it covers,
// then the antialiased one a path filled in runs within that region's
// bounds, its edges cut at them, the two multiplied, and the bounds
// trimmed to the pixels the clip keeps.
func (e *engine) buildClip(cr *clipRun, m *[6]float32, frame *pagemem.Arena) {
	const far = 1 << 28
	rs := e.rast()
	b := [4]int32{-far, -far, far, far}
	var hard []byte
	var hbox [4]int32
	if cr.hasHard {
		if m[1] == 0 && m[2] == 0 {
			b = roundRect(m, cr.hard)
		} else {
			quadPath(&rs.path, m, cr.hard)
			x0, y0, w, h := pathPixels(&rs.path)
			hbox = [4]int32{x0, y0, x0 + w, y0 + h}
			hard = e.mem.Slice(frame.Alloc(uint32(w*h), 16), uint32(w*h))
			rs.fill.FillIn(&rs.path, scan.NonZero, true, hard, int(w), int(h), int(w), int(x0), int(y0), [4]int{int(x0), int(y0), int(x0 + w), int(y0 + h)})
			b = trimmed(hard, hbox)
		}
	}
	if cr.r != ([4][2]float32{}) {
		rs.path.Reset()
		rrectPath(&rs.path, cr.aa[0], cr.aa[1], cr.aa[2], cr.aa[3], &cr.r)
		rs.path.Transform(*m)
	} else {
		quadPath(&rs.path, m, cr.aa)
	}
	x0, y0, w, h := pathPixels(&rs.path)
	mb := [4]int32{max(x0, b[0]), max(y0, b[1]), min(x0+w, b[2]), min(y0+h, b[3])}
	cr.mask, cr.mbox, cr.box = 0, mb, [4]int32{}
	if mb[2] <= mb[0] || mb[3] <= mb[1] {
		cr.mbox = [4]int32{}
		return
	}
	mw, mh := mb[2]-mb[0], mb[3]-mb[1]
	cr.mask = frame.Alloc(uint32(mw*mh), 16)
	cov := e.mem.Slice(cr.mask, uint32(mw*mh))
	rs.fill.RLE = true
	rs.fill.FillIn(&rs.path, scan.NonZero, false, cov, int(mw), int(mh), int(mw), int(mb[0]), int(mb[1]), [4]int{int(mb[0]), int(mb[1]), int(mb[2]), int(mb[3])})
	rs.fill.RLE = false
	if hard != nil {
		hw := hbox[2] - hbox[0]
		for y := mb[1]; y < mb[3]; y++ {
			for x := mb[0]; x < mb[2]; x++ {
				if x < hbox[0] || x >= hbox[2] || y < hbox[1] || y >= hbox[3] || hard[(y-hbox[1])*hw+x-hbox[0]] == 0 {
					cov[(y-mb[1])*mw+x-mb[0]] = 0
				}
			}
		}
	}
	cr.box = trimmed(cov, mb)
}

// quadPath makes p rectangle r under m.
func quadPath(p *scan.Path, m *[6]float32, r [4]float32) {
	p.Reset()
	for j, v := range [4][2]float32{{r[0], r[1]}, {r[2], r[1]}, {r[2], r[3]}, {r[0], r[3]}} {
		x, y := xmap(m, v[0], v[1])
		if j == 0 {
			p.MoveTo(x, y)
		} else {
			p.LineTo(x, y)
		}
	}
	p.Close()
}

// trimmed is the bounds of the pixels mask, over box, covers at all.
func trimmed(mask []byte, box [4]int32) [4]int32 {
	w := box[2] - box[0]
	t := [4]int32{box[2], box[3], box[0], box[1]}
	for y := box[1]; y < box[3]; y++ {
		row := mask[(y-box[1])*w : (y-box[1]+1)*w]
		for x, v := range row {
			if v != 0 {
				px := box[0] + int32(x)
				t = [4]int32{min(t[0], px), min(t[1], y), max(t[2], px+1), max(t[3], y+1)}
			}
		}
	}
	if t[2] <= t[0] {
		return [4]int32{}
	}
	return t
}

// matrix is the map, from m, of the rectangles of live run cr.
func (cr *clipRun) matrix(m [6]float32, defs lowerDefs) [6]float32 {
	mm, _ := defs.of(cr.lo, m)
	d := cr.moved
	mm[4] += mul(mm[0], d[0]) + mul(mm[2], d[1])
	mm[5] += mul(mm[1], d[0]) + mul(mm[3], d[1])
	return mm
}

// integralRect reports whether upright map m puts r's edges near enough
// whole pixels for Skia to clip to it without antialiasing.
func integralRect(m *[6]float32, r [4]float32) bool {
	a, b := xmap(m, r[0], r[1])
	p, q := xmap(m, r[2], r[3])
	return nearlyIntegral(a) && nearlyIntegral(b) && nearlyIntegral(p) && nearlyIntegral(q)
}

// rleAt is the live clip run Skia fills command i through in runs, if
// any.
func (e *engine) rleAt(i uint32) *clipRun {
	rs := e.clipRuns.Slice()
	for k := range rs {
		if cr := &rs[k]; cr.live && cr.rle && i >= cr.lo && i < cr.hi {
			return cr
		}
	}
	return nil
}

// clipLowered cuts what the commands of the live clip runs drew, lowered
// under m, as Skia clips them on the canvas.
func (e *engine) clipLowered(src []Cmd, runs []Run, m [6]float32, defs lowerDefs, frame *pagemem.Arena) {
	rs := e.clipRuns.Slice()
	for k := range rs {
		cr := &rs[k]
		if !cr.live {
			continue
		}
		cr.live = false
		mm := cr.matrix(m, defs)
		for i := cr.lo; i < cr.hi; i++ {
			if c := &src[i]; c.Draws() && c.W > 0 && c.H > 0 && inRuns(runs, i, i+1) {
				e.clipCmd(c, cr, &mm, frame)
			}
		}
	}
}

// meetsRuns reports whether runs hold any of commands [lo, hi).
func meetsRuns(runs []Run, lo, hi uint32) bool {
	for _, r := range runs {
		if lo < r.Hi && hi > r.Lo {
			return true
		}
	}
	return false
}

func inRuns(runs []Run, lo, hi uint32) bool {
	for _, r := range runs {
		if lo >= r.Lo && hi <= r.Hi {
			return true
		}
	}
	return false
}

// clipCmd cuts lowered command c to clip run cr's rectangles under m:
// through the coverage of its antialiased clip, or else to the pixels its
// rectangles cover, rounded to whole ones where m keeps them upright.
func (e *engine) clipCmd(c *Cmd, cr *clipRun, m *[6]float32, frame *pagemem.Arena) {
	switch c.Kind {
	case CmdRect, CmdMask, CmdMaskTwo:
	default:
		return
	}
	if cr.rle {
		e.maskCmd(c, cr, frame)
		return
	}
	if m[1] != 0 || m[2] != 0 {
		if cr.hasHard {
			e.regionCmd(c, cr.hard, m, frame)
		}
		return
	}
	x0, y0, x1, y1 := c.X, c.Y, c.X+c.W, c.Y+c.H
	for _, r := range [2]struct {
		on bool
		r  [4]float32
	}{{cr.hasHard, cr.hard}, {cr.hasAA, cr.aa}} {
		if r.on {
			q := roundRect(m, r.r)
			x0, y0, x1, y1 = max(x0, q[0]), max(y0, q[1]), min(x1, q[2]), min(y1, q[3])
		}
	}
	if x1 <= x0 || y1 <= y0 {
		c.W, c.H = 0, 0
		return
	}
	e.cutCmd(c, x0, y0, x1, y1)
}

// roundRect is rectangle r under upright map m rounded to whole pixels, as
// SkRect::round rounds it.
func roundRect(m *[6]float32, r [4]float32) [4]int32 {
	a, b := xmap(m, r[0], r[1])
	p, q := xmap(m, r[2], r[3])
	return [4]int32{roundPx(min(a, p)), roundPx(min(b, q)), roundPx(max(a, p)), roundPx(max(b, q))}
}

// regionCmd cuts lowered command c to the pixels whose centers rectangle
// r covers under m, as Skia clips to a region.
func (e *engine) regionCmd(c *Cmd, r [4]float32, m *[6]float32, frame *pagemem.Arena) {
	w, h := c.W, c.H
	cov := e.coverageOf(c, frame)
	rs := e.rast()
	size := int(w * h)
	if cap(rs.over) < size {
		rs.over = make([]byte, size)
	}
	buf := rs.over[:size]
	clear(buf)
	quadPath(&rs.path, m, r)
	rs.fill.FillIn(&rs.path, scan.NonZero, true, buf, int(w), int(h), int(w), int(c.X), int(c.Y), [4]int{int(c.X), int(c.Y), int(c.X + w), int(c.Y + h)})
	for j := range cov {
		if buf[j] == 0 {
			cov[j] = 0
		}
	}
}

// maskCmd multiplies lowered command c's coverage by rle clip run cr's,
// as SkAAClipBlitter does.
func (e *engine) maskCmd(c *Cmd, cr *clipRun, frame *pagemem.Arena) {
	b := cr.box
	if c.X >= b[2] || c.Y >= b[3] || c.X+c.W <= b[0] || c.Y+c.H <= b[1] {
		c.W, c.H = 0, 0
		return
	}
	w, h := c.W, c.H
	cov := e.coverageOf(c, frame)
	mb := cr.mbox
	mw := mb[2] - mb[0]
	clip := e.mem.Slice(cr.mask, uint32(mw*(mb[3]-mb[1])))
	for y := c.Y; y < c.Y+h; y++ {
		row := cov[(y-c.Y)*w : (y-c.Y+1)*w]
		for x := c.X; x < c.X+w; x++ {
			k := byte(0)
			if x >= mb[0] && x < mb[2] && y >= mb[1] && y < mb[3] {
				k = clip[(y-mb[1])*mw+x-mb[0]]
			}
			row[x-c.X] = mulDiv255Round(row[x-c.X], k)
		}
	}
}

// coverageOf turns lowered command c into a coverage mask Skia blends
// through an antialiased clip, and returns its coverage.
func (e *engine) coverageOf(c *Cmd, frame *pagemem.Arena) []byte {
	n := uint32(c.W * c.H)
	if c.Kind == CmdRect {
		c.Mask = e.lowerMask(c.W, c.H, false, frame)
		cov := e.mem.Slice(c.Mask, n)
		for j := range cov {
			cov[j] = 255
		}
		c.Kind = CmdMask
		return cov
	}
	c.Kind = CmdMask
	return e.mem.Slice(c.Mask, n)
}

// cutCmd cuts lowered command c to [x0, x1)×[y0, y1), inside it.
func (e *engine) cutCmd(c *Cmd, x0, y0, x1, y1 int32) {
	if x0 == c.X && y0 == c.Y && x1 == c.X+c.W && y1 == c.Y+c.H {
		return
	}
	if c.Kind == CmdRect {
		c.X, c.Y, c.W, c.H = x0, y0, x1-x0, y1-y0
		return
	}
	cov := e.mem.Slice(c.Mask, uint32(c.W*c.H))
	for y := c.Y; y < c.Y+c.H; y++ {
		for x := c.X; x < c.X+c.W; x++ {
			if x < x0 || x >= x1 || y < y0 || y >= y1 {
				cov[(y-c.Y)*c.W+x-c.X] = 0
			}
		}
	}
}

// roundPx is v rounded as SkScalarRoundToInt rounds it.
func roundPx(v float32) int32 {
	return floor32(v + 0.5)
}

// fillThrough has the fills that follow fill as Skia does through clip
// run cr's clip, or through none if nil: in runs, cut at its bounds.
func (e *engine) fillThrough(cr *clipRun) {
	e.rast().fill.RLE = cr != nil
	e.lowClip = nil
	if cr != nil {
		e.lowClip = &cr.box
	}
}
