package font

import "errors"

var errCharstring = errors.New("font: bad CFF charstring")

// Type 2 charstring operators: one byte, or 100 plus the byte after the
// escape.
const (
	csHStem      = 1
	csVStem      = 3
	csVMoveTo    = 4
	csRLineTo    = 5
	csHLineTo    = 6
	csVLineTo    = 7
	csRRCurveTo  = 8
	csCallSubr   = 10
	csReturn     = 11
	csHsbw       = 13
	csEndChar    = 14
	csVSIndex    = 15
	csBlend      = 16
	csHStemHm    = 18
	csHintMask   = 19
	csCntrMask   = 20
	csRMoveTo    = 21
	csHMoveTo    = 22
	csVStemHm    = 23
	csRCurveLine = 24
	csRLineCurve = 25
	csVVCurveTo  = 26
	csHHCurveTo  = 27
	csCallGsubr  = 29
	csVHCurveTo  = 30
	csHVCurveTo  = 31

	csDotSection  = 100
	csVStem3      = 101
	csHStem3      = 102
	csSeac        = 106
	csSbw         = 107
	csDiv         = 112
	csCallOther   = 116
	csPop         = 117
	csSetCurPoint = 133
	csHFlex       = 134
	csFlex        = 135
	csHFlex1      = 136
	csFlex1       = 137
)

func csOperator(d []byte, p *int, b0 byte) (int, bool) {
	if b0 == 12 {
		if *p >= len(d) {
			return 0, false
		}
		b1 := d[*p]
		*p++
		switch b1 {
		case 0, 1, 2, 6, 7, 12, 16, 17, 33, 34, 35, 36, 37:
			return 100 + int(b1), true
		}
		return 0, false
	}
	switch b0 {
	case 0, 2, 9, 17:
		return 0, false
	}
	return int(b0), true
}

// Point modes of read-fonts' emit_curves.
const (
	pmDxDy = iota
	pmXDy
	pmDxY
	pmDxInitialY
	pmDLarger
	pmDxDy1 // DxMaybeDy(true)
	pmDx    // DxMaybeDy(false)
	pmDyDx  // MaybeDxDy(true)
	pmDy    // MaybeDxDy(false)
)

const csNestingLimit = 10

// maxCharstringOps bounds the operators one glyph runs, far above any real
// glyph, so that subroutines calling each other cannot fan out for long.
const maxCharstringOps = 1 << 18

// cffDraw evaluates a glyph's charstring as read-fonts' Evaluator does and
// passes the commands through Skrifa's sinks: the hinter or the scaling
// transform, then the filter of empty segments, then out.
type cffDraw struct {
	f     *cffFont
	sf    cffSubfont
	subrs cffIndex
	blend cffBlend
	hasBl bool

	stack                                   cffStack
	stackIx                                 int
	isOpen, isFlexing, seenWidth, readWidth bool
	inSeac                                  bool
	stemCount                               int
	x, y, sbx, wx                           fixed
	work                                    int

	hinted   bool
	scale    fixed
	hasScale bool
	m        fxMatrix
	hasM     bool
	hs       cffHintSink

	nfOpen     bool
	nfStart    [2]fixed
	nfHasStart bool
	nfPend     int // 0 none, 1 move, 2 line, 3 curve
	nfPt       [6]fixed

	pen  *ahPen
	penV ahPen
	rec  *Outliner
	// The bounds of the points, control points too, with neither pen
	// nor rec: lo and hi in x and y, set to +Inf and -Inf first.
	lo, hi [2]float32
}

// glyph evaluates glyph g's charstring, at ppem pixels per em (0 for font
// units), hinted or not. It fails, having drawn part of the glyph, where
// Skrifa fails.
func (d *cffDraw) glyph(f *cffFont, g uint16, ppem float32, hinted bool) error {
	d.f = f
	cs, ok := f.charstrings.get(int(g))
	if !ok {
		return errCharstring
	}
	if err := f.subfont(f.fdIndex(g), &d.sf); err != nil {
		return err
	}
	d.subrs = cffIndex{empty: true}
	if d.sf.hasSubrs {
		var sd []byte
		if d.sf.subrsAt <= uint64(len(f.data)) {
			sd = f.data[d.sf.subrsAt:]
		}
		var err error
		if d.subrs, err = newIndex(sd, f.cff2); err != nil {
			return err
		}
	}
	d.hasBl = f.vstore != nil
	if d.hasBl && !d.blend.init(f.vstore, d.sf.storeIndex) {
		return errCFF
	}
	d.scale, d.hasScale, d.m, d.hasM = f.scales(&d.sf, ppem)
	d.hinted = hinted && ppem > 0
	if d.hinted {
		hs := fxOne
		if d.hasScale {
			hs = d.scale
		}
		d.hs.reset(&d.sf, fixed(int32(min(int64(hs)+32, 1<<31-1))/64))
	}
	d.stack.top, d.stackIx = 0, 0
	d.isOpen, d.isFlexing, d.seenWidth, d.readWidth, d.inSeac = false, false, false, false, false
	d.stemCount, d.work = 0, 0
	d.x, d.y, d.sbx, d.wx = 0, 0, 0, 0
	d.nfOpen, d.nfHasStart, d.nfPend = false, false, 0
	seen, err := d.exec(cs, 0)
	if err != nil {
		return err
	}
	if !seen {
		if _, err := d.op(csEndChar, nil, nil, 0); err != nil {
			return err
		}
	}
	if d.isOpen {
		d.close()
	}
	d.finish()
	return nil
}

func (d *cffDraw) resetStack() { d.stack.top, d.stackIx = 0, 0 }

func (d *cffDraw) exec(cs []byte, depth int) (bool, error) {
	if depth > csNestingLimit {
		return false, errCharstring
	}
	seen := false
	for p := 0; p < len(cs); {
		b0 := cs[p]
		p++
		switch {
		case b0 == 28 || b0 >= 32 && b0 <= 254:
			v, ok := parseCFFInt(cs, &p, b0)
			if !ok {
				return false, errCharstring
			}
			if err := d.stack.push(v, false); err != nil {
				return false, err
			}
		case b0 == 255:
			if p+4 > len(cs) {
				return false, errCharstring
			}
			if err := d.stack.push(int32(be.Uint32(cs[p:])), true); err != nil {
				return false, err
			}
			p += 4
		default:
			op, ok := csOperator(cs, &p, b0)
			if !ok {
				d.resetStack()
				continue
			}
			if op == csEndChar {
				seen = true
			}
			if d.work++; d.work > maxCharstringOps {
				return false, errCharstring
			}
			more, err := d.op(op, cs, &p, depth)
			if err != nil {
				return false, err
			}
			if !more {
				return seen, nil
			}
		}
	}
	return seen, nil
}

func (d *cffDraw) readWidthArg() {
	d.wx = d.stack.getFixed(0)
	d.seenWidth, d.readWidth = true, true
}

// stems takes stem pairs off the stack, after a width if there is one,
// and returns how many values they were.
func (d *cffDraw) stems(horizontal bool) int {
	i, n := 0, d.stack.top
	if d.stack.top&1 != 0 && !d.seenWidth {
		d.readWidthArg()
		i, n = 1, d.stack.top-1
	}
	d.seenWidth = true
	var u fixed
	for ; i < d.stack.top; i += 2 {
		u += d.stack.fixedAt(i)
		v := u + d.stack.fixedAt(i+1)
		if horizontal {
			d.hstem(u, v)
		}
		u = v
	}
	return n
}

func (d *cffDraw) op(op int, cs []byte, p *int, depth int) (bool, error) {
	st := &d.stack
	switch op {
	case csFlex:
		d.curves(6, [6]uint8{pmDxDy, pmDxDy, pmDxDy, pmDxDy, pmDxDy, pmDxDy})
		d.resetStack()
	case csHFlex:
		d.curves(6, [6]uint8{pmDxY, pmDxDy, pmDxY, pmDxY, pmDxInitialY, pmDxY})
		d.resetStack()
	case csHFlex1:
		d.curves(6, [6]uint8{pmDxDy, pmDxDy, pmDxY, pmDxY, pmDxDy, pmDxInitialY})
		d.resetStack()
	case csFlex1:
		d.curves(6, [6]uint8{pmDxDy, pmDxDy, pmDxDy, pmDxDy, pmDxDy, pmDLarger})
		d.resetStack()
	case csVSIndex:
		if !d.hasBl {
			return false, errCharstring
		}
		ix, err := st.popI32()
		if err != nil {
			return false, err
		}
		if !d.blend.setIndex(uint16(ix)) {
			return false, errCharstring
		}
	case csBlend:
		if !d.hasBl {
			return false, errCharstring
		}
		if err := d.blend.apply(st); err != nil {
			return false, err
		}
	case csReturn:
		return false, nil
	case csEndChar:
		n := st.top
		if (n == 1 || n == 5) && !d.seenWidth {
			d.readWidthArg()
		}
		d.seenWidth = true
		if n > 1 {
			if err := d.seac(false, depth); err != nil {
				return false, err
			}
		}
		return false, nil
	case csHStem, csVStem, csHStemHm, csVStemHm:
		d.stemCount += d.stems(op == csHStem || op == csHStemHm) / 2
		d.resetStack()
	case csHintMask, csCntrMask:
		d.stemCount += d.stems(false) / 2
		n := (d.stemCount + 7) / 8
		if *p+n > len(cs) {
			return false, errCharstring
		}
		mask := cs[*p : *p+n]
		*p += n
		if op == csHintMask {
			d.hintMask(mask)
		} else {
			d.counterMask(mask)
		}
		d.resetStack()
	case csRMoveTo:
		if st.top > 2 && !d.seenWidth {
			d.readWidthArg()
		}
		d.seenWidth = true
		if !d.isFlexing {
			dy := st.popFixed()
			dx := st.popFixed()
			d.x += dx
			d.y += dy
			d.openOrClose()
			d.moveTo(d.x, d.y)
			d.resetStack()
		}
	case csHMoveTo, csVMoveTo:
		if st.top > 1 && !d.seenWidth {
			d.readWidthArg()
		}
		d.seenWidth = true
		if d.isFlexing {
			if err := st.push(0, false); err != nil {
				return false, err
			}
			if op == csVMoveTo {
				if st.top < 2 {
					return false, errStack
				}
				a, b := st.top-1, st.top-2
				st.v[a], st.v[b] = st.v[b], st.v[a]
				st.fx[a], st.fx[b] = st.fx[b], st.fx[a]
			}
		} else {
			delta := st.popFixed()
			if op == csHMoveTo {
				d.x += delta
			} else {
				d.y += delta
			}
			d.openOrClose()
			d.moveTo(d.x, d.y)
			d.resetStack()
		}
	case csRLineTo:
		for i := 0; i < st.top; i += 2 {
			d.x += st.fixedAt(i)
			d.y += st.fixedAt(i + 1)
			d.line(d.x, d.y)
		}
		d.resetStack()
	case csHLineTo, csVLineTo:
		isX := op == csHLineTo
		for i := range st.top {
			if delta := st.getFixed(i); isX {
				d.x += delta
			} else {
				d.y += delta
			}
			isX = !isX
			d.line(d.x, d.y)
		}
		d.resetStack()
	case csHHCurveTo, csVVCurveTo:
		count1 := st.top
		count := count1 &^ 2
		d.stackIx = count1 - count
		for d.stackIx < count {
			if (count-d.stackIx)&1 != 0 {
				if op == csHHCurveTo {
					d.y += st.getFixed(d.stackIx)
				} else {
					d.x += st.getFixed(d.stackIx)
				}
				d.stackIx++
			}
			if op == csHHCurveTo {
				d.curves(3, [6]uint8{pmDxY, pmDxDy, pmDxY})
			} else {
				d.curves(3, [6]uint8{pmXDy, pmDxDy, pmXDy})
			}
		}
		d.resetStack()
	case csHVCurveTo, csVHCurveTo:
		count1 := st.top
		count := count1 &^ 2
		horiz := op == csHVCurveTo
		d.stackIx = count1 - count
		for d.stackIx < count {
			last := count-d.stackIx == 5
			if horiz {
				m := uint8(pmDy)
				if last {
					m = pmDyDx
				}
				d.curves(3, [6]uint8{pmDxY, pmDxDy, m})
			} else {
				m := uint8(pmDx)
				if last {
					m = pmDxDy1
				}
				d.curves(3, [6]uint8{pmXDy, pmDxDy, m})
			}
			horiz = !horiz
		}
		d.resetStack()
	case csRRCurveTo, csRCurveLine:
		for d.remaining() >= 6 {
			d.curves(3, [6]uint8{pmDxDy, pmDxDy, pmDxDy})
		}
		if op == csRCurveLine {
			d.x += st.fixedAt(d.stackIx)
			d.y += st.fixedAt(d.stackIx + 1)
			d.line(d.x, d.y)
		}
		d.resetStack()
	case csRLineCurve:
		for d.remaining() > 6 {
			d.x += st.fixedAt(d.stackIx)
			d.y += st.fixedAt(d.stackIx + 1)
			d.line(d.x, d.y)
			d.stackIx += 2
		}
		for d.remaining() >= 6 {
			d.curves(3, [6]uint8{pmDxDy, pmDxDy, pmDxDy})
		}
		d.resetStack()
	case csCallSubr, csCallGsubr:
		ix, err := st.popI32()
		if err != nil {
			return false, err
		}
		var sub []byte
		var ok bool
		if op == csCallSubr {
			sub, ok = d.subrs.get(int(ix + d.subrs.bias()))
		} else {
			sub, ok = d.f.gsubrs.get(int(ix + d.f.gsubrs.bias()))
		}
		if !ok {
			return false, errCharstring
		}
		if _, err := d.exec(sub, depth+1); err != nil {
			return false, err
		}
	case csSeac:
		if err := d.seac(true, depth); err != nil {
			return false, err
		}
	case csHStem3, csVStem3:
		d.resetStack()
	case csDiv:
		b := st.pop()
		a := st.pop()
		if err := st.pushFixed(st.getFixed(a).div(st.getFixed(b))); err != nil {
			return false, err
		}
	case csCallOther:
		idx, err := st.popI32()
		if err != nil {
			return false, err
		}
		n, err := st.popI32()
		if err != nil {
			return false, err
		}
		switch {
		case idx == 0 && n == 3:
			d.isFlexing = false
			d.ensureOpen()
			if err := d.flex(); err != nil {
				return false, err
			}
		case idx == 1 && n == 0:
			d.isFlexing = true
		case idx == 12 || idx == 13:
			d.resetStack()
		case n < 0:
			st.top = 0
		default:
			st.top = max(st.top-int(n), 0)
		}
	}
	return true, nil
}

func (d *cffDraw) openOrClose() {
	if !d.isOpen {
		d.isOpen = true
	} else {
		d.close()
	}
}

func (d *cffDraw) remaining() int { return max(d.stack.top-d.stackIx, 0) }

func (d *cffDraw) ensureOpen() {
	if !d.isOpen {
		d.moveTo(0, 0)
		d.isOpen = true
	}
}

func (d *cffDraw) line(x, y fixed) {
	d.ensureOpen()
	d.lineTo(x, y)
}

func (d *cffDraw) curves(n int, modes [6]uint8) {
	st := &d.stack
	ix, iy := d.x, d.y
	var pts [2][2]fixed
	count := 0
	d.ensureOpen()
	for _, m := range modes[:n] {
		i := d.stackIx
		used := 1
		switch m {
		case pmDxDy:
			d.x += st.getFixed(i)
			d.y += st.getFixed(i + 1)
			used = 2
		case pmXDy:
			d.y += st.getFixed(i)
		case pmDxY:
			d.x += st.getFixed(i)
		case pmDxInitialY:
			d.x += st.getFixed(i)
			d.y = iy
		case pmDLarger:
			delta := st.getFixed(i)
			if (d.x - ix).abs() > (d.y - iy).abs() {
				d.x += delta
				d.y = iy
			} else {
				d.y += delta
				d.x = ix
			}
		case pmDxDy1:
			d.x += st.getFixed(i)
			d.y += st.getFixed(i + 1)
			used = 2
		case pmDx:
			d.x += st.getFixed(i)
		case pmDyDx:
			d.y += st.getFixed(i)
			d.x += st.getFixed(i + 1)
			used = 2
		case pmDy:
			d.y += st.getFixed(i)
		}
		d.stackIx += used
		if count == 2 {
			d.curveTo(pts[0][0], pts[0][1], pts[1][0], pts[1][1], d.x, d.y)
			count = 0
		} else {
			pts[count] = [2]fixed{d.x, d.y}
			count++
		}
	}
}

func (d *cffDraw) flex() error {
	st := &d.stack
	var v [17]fixed
	for i := 16; i >= 0; i-- {
		v[i] = st.popFixed()
	}
	// v: rpx rpy bcp1x bcp1y bcp2x bcp2y p2x p2y bcp3x bcp3y bcp4x bcp4y p3x p3y _ finalx finaly
	d.resetStack()
	for _, x := range [6]fixed{v[2] + v[0], v[3] + v[1], v[4], v[5], v[6], v[7]} {
		if err := st.pushFixed(x); err != nil {
			return err
		}
	}
	d.curves(3, [6]uint8{pmDxDy, pmDxDy, pmDxDy})
	d.resetStack()
	for _, x := range v[8:14] {
		if err := st.pushFixed(x); err != nil {
			return err
		}
	}
	d.curves(3, [6]uint8{pmDxDy, pmDxDy, pmDxDy})
	d.resetStack()
	if err := st.pushFixed(v[15]); err != nil {
		return err
	}
	return st.pushFixed(v[16])
}

func (d *cffDraw) seac(explicit bool, depth int) error {
	if d.inSeac {
		return errCharstring
	}
	d.inSeac = true
	st := &d.stack
	accent, err := st.popI32()
	if err != nil {
		return err
	}
	base, err := st.popI32()
	if err != nil {
		return err
	}
	ag, bg := d.f.seacGlyph(accent), d.f.seacGlyph(base)
	if ag < 0 || bg < 0 {
		return errCharstring
	}
	acs, ok := d.f.charstrings.get(ag)
	if !ok {
		return errCharstring
	}
	bcs, ok := d.f.charstrings.get(bg)
	if !ok {
		return errCharstring
	}
	dy := st.popFixed()
	dx := st.popFixed()
	if st.top != 0 && !d.seenWidth {
		d.wx = st.popFixed()
		d.seenWidth = true
	}
	sbx, wx, seenW, readW := d.sbx, d.wx, d.seenWidth, d.readWidth
	type comp struct {
		cs      []byte
		x, y    fixed
		metrics bool
	}
	c := [2]comp{{bcs, 0, 0, explicit}, {acs, dx + d.sbx, dy, false}}
	if !explicit {
		c[0].x, c[0].y = d.x, d.y
		c[0], c[1] = c[1], c[0]
	}
	for _, k := range c {
		d.resetStack()
		d.seenWidth = false
		d.clearHints()
		d.stemCount = 0
		d.x, d.y = k.x, k.y
		if _, err := d.exec(k.cs, depth+1); err != nil {
			return err
		}
		if k.metrics && !seenW {
			sbx, wx = d.sbx, d.wx
		}
	}
	d.seenWidth, d.readWidth, d.sbx, d.wx = seenW, readW, sbx, wx
	d.inSeac = false
	return nil
}

// The sink chain. hstem, hintMask, counterMask and clearHints only reach
// the hinter.

func (d *cffDraw) hstem(u, v fixed) {
	if d.hinted {
		d.hs.addStem(u, v)
	}
}

func (d *cffDraw) hintMask(m []byte) {
	if d.hinted {
		d.hs.hintMask(m)
	}
}

func (d *cffDraw) counterMask(m []byte) {
	if d.hinted {
		d.hs.counterMask(m)
	}
}

func (d *cffDraw) clearHints() {
	if d.hinted {
		d.hs.clearHints()
	}
}

// xform matches read-fonts' TransformSink.
func (d *cffDraw) xform(x, y fixed) (fixed, fixed) {
	const oneOver64 = fixed(0x400)
	bx, by := x.mul(oneOver64)>>10, y.mul(oneOver64)>>10
	if d.hasM {
		bx, by = d.m.apply(bx, by)
	}
	if d.hasScale {
		return bx.mul(d.scale) << 10, by.mul(d.scale) << 10
	}
	return bx << 16, by << 16
}

func (d *cffDraw) moveTo(x, y fixed) {
	if d.hinted {
		d.hs.moveTo(d, x, y)
		return
	}
	x, y = d.xform(x, y)
	d.nfMove(x, y)
}

func (d *cffDraw) lineTo(x, y fixed) {
	if d.hinted {
		d.hs.lineTo(d, x, y)
		return
	}
	x, y = d.xform(x, y)
	d.nfLine(x, y)
}

func (d *cffDraw) curveTo(x1, y1, x2, y2, x, y fixed) {
	if d.hinted {
		d.hs.curveTo(d, x1, y1, x2, y2, x, y)
		return
	}
	x1, y1 = d.xform(x1, y1)
	x2, y2 = d.xform(x2, y2)
	x, y = d.xform(x, y)
	d.nfCurve(x1, y1, x2, y2, x, y)
}

func (d *cffDraw) close() {
	if !d.hinted {
		d.nfClose()
	}
}

func (d *cffDraw) finish() {
	if d.hinted {
		d.hs.closeSubpath(d)
	}
	d.nfClose()
}

// hxform matches Skrifa's HintedTransformingSink, between the hinter and the
// filter.
func (d *cffDraw) hxform(x, y fixed) (fixed, fixed) {
	if !d.hasM {
		return x, y
	}
	x, y = d.m.apply(x>>10, y>>10)
	return x << 10, y << 10
}

func (d *cffDraw) innerMove(x, y fixed) {
	x, y = d.hxform(x, y)
	d.nfMove(x, y)
}

func (d *cffDraw) innerLine(x, y fixed) {
	x, y = d.hxform(x, y)
	d.nfLine(x, y)
}

func (d *cffDraw) innerCurve(x1, y1, x2, y2, x, y fixed) {
	x1, y1 = d.hxform(x1, y1)
	x2, y2 = d.hxform(x2, y2)
	x, y = d.hxform(x, y)
	d.nfCurve(x1, y1, x2, y2, x, y)
}

// The filter matches read-fonts' NopFilterSink: it drops lines to where the
// pen is, and closing lines.

func (d *cffDraw) nfMove(x, y fixed) {
	d.nfPend, d.nfPt[0], d.nfPt[1] = 1, x, y
}

func (d *cffDraw) nfTarget() (fixed, fixed) {
	if d.nfPend == 3 {
		return d.nfPt[4], d.nfPt[5]
	}
	return d.nfPt[0], d.nfPt[1]
}

func (d *cffDraw) nfLine(x, y fixed) {
	if d.nfPend != 0 {
		if tx, ty := d.nfTarget(); tx == x && ty == y {
			return
		}
	}
	d.nfFlush(false)
	d.nfPend, d.nfPt[0], d.nfPt[1] = 2, x, y
}

func (d *cffDraw) nfCurve(x1, y1, x2, y2, x, y fixed) {
	d.nfFlush(false)
	d.nfPend, d.nfPt = 3, [6]fixed{x1, y1, x2, y2, x, y}
}

func (d *cffDraw) nfClose() {
	d.nfFlush(true)
	if d.nfOpen {
		d.outClose()
		d.nfOpen = false
	}
}

func (d *cffDraw) nfFlush(forClose bool) {
	p := d.nfPt
	switch d.nfPend {
	case 1:
		if !forClose {
			d.nfOpen = true
			d.outMove(p[0], p[1])
			d.nfStart, d.nfHasStart = [2]fixed{p[0], p[1]}, true
		}
	case 2:
		if !forClose || !d.nfHasStart || d.nfStart != [2]fixed{p[0], p[1]} {
			d.outLine(p[0], p[1])
		}
	case 3:
		d.outCurve(p[0], p[1], p[2], p[3], p[4], p[5])
	}
	d.nfPend = 0
}

func (d *cffDraw) outPoint(x, y fixed, flag byte) {
	if d.rec != nil {
		d.rec.cffPoint(x.f32(), y.f32(), flag)
	} else {
		px, py := x.f32(), y.f32()
		d.lo = [2]float32{min(d.lo[0], px), min(d.lo[1], py)}
		d.hi = [2]float32{max(d.hi[0], px), max(d.hi[1], py)}
	}
}

func (d *cffDraw) outMove(x, y fixed) {
	if d.pen != nil {
		d.pen.moveTo(x.f32(), y.f32())
	} else {
		d.outPoint(x, y, cffMove)
	}
}

func (d *cffDraw) outLine(x, y fixed) {
	if d.pen != nil {
		d.pen.lineTo(x.f32(), y.f32())
	} else {
		d.outPoint(x, y, onCurve)
	}
}

func (d *cffDraw) outCurve(x1, y1, x2, y2, x, y fixed) {
	if d.pen != nil {
		d.pen.cubicTo(x1.f32(), y1.f32(), x2.f32(), y2.f32(), x.f32(), y.f32())
		return
	}
	d.outPoint(x1, y1, cffCubic)
	d.outPoint(x2, y2, cffCubic)
	d.outPoint(x, y, onCurve)
}

func (d *cffDraw) outClose() {
	if d.pen != nil {
		d.pen.close()
	} else if d.rec != nil {
		d.rec.cffClose()
	}
}

// cffBlend matches read-fonts' BlendState at the default instance, where each
// region's scalar is 1 if it peaks on no axis and 0 otherwise.
type cffBlend struct {
	store   []byte
	regions []byte // the item variation data's region indices
	list    []byte // the region list
	index   uint16
	axes    int
	nreg    int
}

func (b *cffBlend) init(store []byte, index uint16) bool {
	b.store = store
	if len(store) < 8 {
		return false
	}
	lo := be.Uint32(store[2:])
	if uint64(lo)+4 > uint64(len(store)) {
		return false
	}
	b.list = store[lo:]
	b.axes, b.nreg = int(be.Uint16(b.list)), int(be.Uint16(b.list[2:]))
	return b.load(index)
}

func (b *cffBlend) setIndex(index uint16) bool {
	if index == b.index && b.regions != nil {
		return true
	}
	return b.load(index)
}

func (b *cffBlend) load(index uint16) bool {
	b.index, b.regions = index, nil
	s := b.store
	n := int(be.Uint16(s[6:]))
	if int(index) >= n || 8+4*n > len(s) {
		return false
	}
	off := be.Uint32(s[8+4*int(index):])
	if off == 0 || uint64(off)+6 > uint64(len(s)) {
		return false
	}
	d := s[off:]
	rc := int(be.Uint16(d[4:]))
	if 6+2*rc > len(d) {
		b.regions = d[6:6]
	} else {
		b.regions = d[6 : 6+2*rc]
	}
	for i := range min(len(b.regions)/2, 16) {
		if _, ok := b.scalar(i); !ok {
			b.regions = nil
			return false
		}
	}
	return true
}

func (b *cffBlend) scalar(i int) (fixed, bool) {
	r := int(be.Uint16(b.regions[2*i:]))
	if r >= b.nreg || 4+(r+1)*b.axes*6 > len(b.list) {
		return 0, false
	}
	reg := b.list[4+r*b.axes*6:]
	sc := fxOne
	for a := range b.axes {
		c := reg[6*a:]
		start, peak, end := fixed(int16(be.Uint16(c)))<<2, fixed(int16(be.Uint16(c[2:])))<<2, fixed(int16(be.Uint16(c[4:])))<<2
		if peak == 0 || start > peak || peak > end || start < 0 && end > 0 {
			continue
		}
		switch {
		case 0 < start || 0 > end:
			return 0, true
		case 0 < peak:
			sc = sc.mulDiv(-start, peak-start)
		default:
			sc = sc.mulDiv(end, end-peak)
		}
	}
	return sc, true
}

func (b *cffBlend) apply(s *cffStack) error {
	n32, err := s.popI32()
	if err != nil {
		return err
	}
	if n32 < 0 || int(n32) > s.top {
		return errStack
	}
	n, rc := int(n32), len(b.regions)/2
	cnt := n * (rc + 1)
	if s.top < cnt {
		return errStack
	}
	start := s.top - cnt
	for i := start; i < start+cnt; i++ {
		if !s.fx[i] {
			s.v[i], s.fx[i] = int32(fxInt(s.v[i])), true
		}
	}
	for r := range rc {
		sc, ok := b.scalar(r)
		if !ok {
			return errStack
		}
		if sc == 0 {
			continue
		}
		for v := range n {
			di := start + n + rc*v + r
			if di >= cffMaxStack {
				return errStack
			}
			s.v[start+v] = int32(fixed(s.v[start+v]) + fixed(s.v[di]).mul(sc))
		}
	}
	s.top = start + n
	return nil
}
