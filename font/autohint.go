package font

import (
	"math"
	"sync"

	"github.com/samyfodil/avrid/scan"
)

// Chrome on Linux, with fontconfig's hintslight, draws TrueType glyphs
// through Skia's Fontations backend: Skrifa's autohinter in light mode
// (vertical hinting only for most scripts), then Skia's pen. This file and
// the other autohint*.go files hint as Skrifa 0.44's autohinter does, so
// the hinted outlines match Chrome's exactly.

// autohintFace is a face's autohinting state: the tables it reads, kept at
// Parse, and the glyph styles and per-style metrics computed on first use.
type autohintFace struct {
	gsub, cmap              []byte
	typoAscent, typoDescent int32

	once   sync.Once
	cm     ahCharmap
	styles *ahStyleMap

	mu      sync.Mutex
	metrics []*ahUnscaledMetrics // by metrics slot

	// italic is set for an italic or oblique face, fixedWidth for one
	// post calls fixed pitch, as skrifa reads them.
	italic, fixedWidth bool

	// The advances of glyphs hinted fully, by size and glyph, and the
	// Hinter finding them.
	advMu  sync.Mutex
	adv    map[uint64]float32
	hinter *Hinter
}

func newAutohintFace(tables map[string][]byte) *autohintFace {
	a := &autohintFace{gsub: tables["GSUB"], cmap: tables["cmap"]}
	if os2 := tables["OS/2"]; len(os2) >= 78 {
		a.typoAscent = int32(int16(be.Uint16(os2[68:])))
		a.typoDescent = int32(int16(be.Uint16(os2[70:])))
		a.italic = be.Uint16(os2[62:])&(1|1<<9) != 0
	} else if head := tables["head"]; len(head) >= 54 {
		a.italic = be.Uint16(head[44:])&2 != 0
	}
	if post := tables["post"]; len(post) >= 16 {
		a.fixedWidth = be.Uint32(post[12:]) != 0
	}
	return a
}

// fresh is a copy of a without the metrics it has computed, for a variable
// font's instance.
func (a *autohintFace) fresh() *autohintFace {
	return &autohintFace{gsub: a.gsub, cmap: a.cmap, typoAscent: a.typoAscent, typoDescent: a.typoDescent,
		italic: a.italic, fixedWidth: a.fixedWidth}
}

func (a *autohintFace) shaper(f *Font) *ahShaper {
	return &ahShaper{f: f, cmap: &a.cm, gsub: newAhGsub(a.gsub)}
}

func (a *autohintFace) init(f *Font) {
	a.once.Do(func() {
		a.cm = newAhCharmap(a.cmap, f.numGlyphs)
		a.styles = newAhStyleMap(a.shaper(f), f.numGlyphs)
		a.metrics = make([]*ahUnscaledMetrics, a.styles.metricsCount)
	})
}

// styleMetrics returns the unscaled metrics of style si, computing them on
// first use.
func (a *autohintFace) styleMetrics(f *Font, si int) *ahUnscaledMetrics {
	slot := a.styles.metricsMap[si]
	if slot == ahUnmapped || int(slot) >= len(a.metrics) {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if m := a.metrics[slot]; m != nil {
		return m
	}
	b := ahMetricsBuilder{f: f, shaper: a.shaper(f)}
	m := b.compute(si)
	a.metrics[slot] = m
	return m
}

// Hinter autohints glyph outlines. Its buffers are reused across calls, so
// a Hinter must not be used concurrently.
type Hinter struct {
	loader  ahGlyfLoader
	outline ahOutline
	axis    ahAxis
	axes    [2]ahScaledAxis
	cff     *cffDraw
	tt      *ttHinter
}

// Outline replaces p's contents with glyph g of f at ppem pixels per em,
// hinted as Chrome hints it, in pixels with y down and the origin on the
// baseline. It reports false, leaving p empty, where Skrifa fails to draw
// the glyph.
func (h *Hinter) Outline(f *Font, g uint16, ppem float32, p *scan.Path) bool {
	p.Reset()
	if f.cff != nil {
		return h.cffPath(f, g, ppem, f.cff.hintable, p)
	}
	if f.autohint == nil {
		return false
	}
	if f.hintNormal && f.tt.interpret {
		return h.ttPath(f, g, ppem, p)
	}
	target := ahLight
	if f.hintNormal {
		target = ahLCD
	}
	shift, _, ok := h.autohint(f, g, ppem, target)
	if !ok {
		return false
	}
	o := &h.outline
	if shift != 0 {
		for i := range o.points {
			o.points[i].x -= shift
		}
	}
	o.toPath(p)
	return true
}

// autohint fills h.outline with glyph g of f hinted by skrifa's
// autohinter at ppem pixels per em for target. For a target other than
// light it also gives the shift of the glyph's origin and its advance, in
// 26.6 pixels, as skrifa adjusts the metrics of a hinted outline.
func (h *Hinter) autohint(f *Font, g uint16, ppem float32, target int) (shift, adv int32, ok bool) {
	a := f.autohint
	a.init(f)
	if int(g) >= len(a.styles.styles) {
		return 0, 0, false
	}
	style := a.styles.styles[g]
	si := int(style & ahStyleMask)
	if si >= len(ahStyles) {
		return 0, 0, false
	}
	m := a.styleMetrics(f, si)
	if m == nil {
		return 0, 0, false
	}
	if !f.ahOutlineOK(uint32(g), &h.loader) {
		return 0, 0, false
	}
	o := &h.outline
	if o.fill(f, uint32(g), &h.loader) != nil {
		return 0, 0, false
	}
	scale := newAhScale(ppem, int32(f.UnitsPerEm), ahScripts[ahStyles[m.style].script].group, target, a.italic)
	hm := h.hint(m, scale, style)
	if target == ahLight {
		return 0, 0, true
	}
	pp1x, pp2x := int32(0), ahFixedMul(o.advance, hm.xScale)
	if scale.flags&ahNoAdvance == 0 && hm.edges {
		oldRsb, oldLsb, newLsb := pp2x-hm.rightOpos, hm.leftOpos, hm.leftPos
		pp1xUh, pp2xUh := newLsb-oldLsb, hm.rightPos+oldRsb
		if oldLsb < 24 {
			pp1xUh -= 8
		}
		if oldRsb < 24 {
			pp2xUh += 8
		}
		pp1x, pp2x = ahPixRound(pp1xUh), ahPixRound(pp2xUh)
		if pp1x >= newLsb && oldLsb > 0 {
			pp1x -= 64
		}
		if pp2x <= hm.rightPos && oldRsb > 0 {
			pp2x += 64
		}
	} else {
		pp2x = ahPixRound(pp2x)
	}
	switch {
	case a.fixedWidth || m.digitsSameWidth && style&ahDigit != 0:
		adv = ahFixedMul(o.advance, scale.xScale)
	case o.advance != 0:
		adv = pp2x - pp1x
	}
	return pp1x, ahPixRound(adv), true
}

// autohintAdvance is the advance of glyph g of f at ppem pixels per em, in
// pixels, where Chrome hints the face fully with skrifa's autohinter, as
// Skia takes it from the outline hinted for its measure, which is not LCD
// text: in normal mode. It reports false for any other face, or a glyph
// the autohinter does not draw.
func (f *Font) autohintAdvance(g uint16, ppem float32) (float32, bool) {
	a := f.autohint
	if a == nil || !f.hintNormal || f.cff != nil || f.tt != nil && f.tt.interpret {
		return 0, false
	}
	k := uint64(math.Float32bits(ppem))<<16 | uint64(g)
	a.advMu.Lock()
	defer a.advMu.Unlock()
	if v, ok := a.adv[k]; ok {
		return v, !math.IsNaN(float64(v))
	}
	if a.hinter == nil {
		a.hinter, a.adv = new(Hinter), make(map[uint64]float32)
	}
	v := float32(math.NaN())
	if _, adv, ok := a.hinter.autohint(f, g, ppem, ahNormal); ok {
		v = float32(adv) / 64
	}
	a.adv[k] = v
	return v, !math.IsNaN(float64(v))
}

// Plain replaces p's contents with glyph g of f at ppem pixels per em,
// unhinted, as Skrifa scales it: to 26.6 pixels. It reports false, leaving
// p empty, where Skrifa fails to draw the glyph.
func (h *Hinter) Plain(f *Font, g uint16, ppem float32, p *scan.Path) bool {
	p.Reset()
	if f.cff != nil {
		return h.cffPath(f, g, ppem, false, p)
	}
	if f.tt == nil {
		return false
	}
	return h.glyfPath(f, g, ppem, true, p)
}

// cffPath replaces p's contents with glyph g of CFF font f at ppem pixels
// per em, hinted by Skrifa's PostScript hinter or not, through Skia's pen.
// It reports false, leaving p empty, where Skrifa fails to draw the glyph.
func (h *Hinter) cffPath(f *Font, g uint16, ppem float32, hinted bool, p *scan.Path) bool {
	if h.cff == nil {
		h.cff = new(cffDraw)
	}
	d := h.cff
	p.Reset()
	d.penV = ahPen{p: p}
	d.pen, d.rec = &d.penV, nil
	err := d.glyph(f.cff, g, ppem, hinted)
	d.pen, d.penV.p = nil, nil
	if err != nil {
		p.Reset()
		return false
	}
	return true
}

// ahHinted matches skrifa's HintedMetrics: the horizontal scale hinting used
// and, if it found two or more vertical edges, the original and hinted
// positions of the first and last.
type ahHinted struct {
	xScale                                 int32
	edges                                  bool
	leftOpos, leftPos, rightOpos, rightPos int32
}

// hint matches skrifa's hint_outline.
func (h *Hinter) hint(m *ahUnscaledMetrics, scale ahScale, style uint16) (hm ahHinted) {
	h.scaleMetrics(m, &scale)
	o := &h.outline
	sc := &ahScripts[ahStyles[m.style].script]
	o.scale(&scale)
	hm.xScale = scale.xScale
	group := sc.group
	if group == ahGroupDefault && len(h.axes[ahDimV].blues) == 0 {
		return hm
	}
	a := &h.axis
	for dim := range 2 {
		if dim == ahDimH && scale.flags&ahNoHorizontal != 0 || dim == ahDimV && scale.flags&ahNoVertical != 0 {
			continue
		}
		a.reset(dim, o.orientation)
		a.computeSegments(o)
		var maxWidth int32
		if w := m.axes[dim].widths; len(w) > 0 {
			maxWidth = w[len(w)-1]
		}
		a.linkSegments(o, h.axes[dim].scale, group, maxWidth)
		a.computeEdges(&h.axes[dim], sc.topToBottom, scale.yScale, group)
		if dim == ahDimV && (group != ahGroupDefault || style&ahNonBase == 0) {
			a.computeBlueEdges(&scale, m.axes[dim].blues, h.axes[dim].blues, group)
		}
		if dim == ahDimH {
			hm.xScale = h.axes[dim].scale
		}
		a.hintEdges(&h.axes[dim], group, &scale, sc.topToBottom)
		o.alignEdgePoints(a, group, &scale)
		o.alignStrongPoints(a)
		o.alignWeakPoints(dim)
		if e := a.edges; dim == ahDimH && len(e) > 1 {
			l, r := &e[0], &e[len(e)-1]
			hm.edges, hm.leftOpos, hm.leftPos, hm.rightOpos, hm.rightPos = true, l.opos, l.pos, r.opos, r.pos
		}
	}
	return hm
}

// ahPen matches Skia's VerbsPointsPen: it flips y, drops degenerate segments
// and only emits a contour's move once something is drawn.
type ahPen struct {
	p       *scan.Path
	started bool
	cx, cy  float32
}

func (q *ahPen) moveTo(x, y float32) {
	if q.started {
		q.close()
		q.started = false
	}
	q.cx, q.cy = x, -y
}

func (q *ahPen) goingTo(x, y float32) {
	if !q.started {
		q.started = true
		q.p.MoveTo(q.cx, q.cy)
	}
	q.cx, q.cy = x, y
}

func (q *ahPen) lineTo(x, y float32) {
	y = -y
	if q.cx != x || q.cy != y {
		q.goingTo(x, y)
		q.p.LineTo(x, y)
	}
}

func (q *ahPen) quadTo(cx, cy, x, y float32) {
	cy, y = -cy, -y
	if q.cx != cx || q.cy != cy || q.cx != x || q.cy != y {
		q.goingTo(x, y)
		q.p.QuadTo(cx, cy, x, y)
	}
}

func (q *ahPen) cubicTo(c0x, c0y, c1x, c1y, x, y float32) {
	c0y, c1y, y = -c0y, -c1y, -y
	if q.cx != c0x || q.cy != c0y || q.cx != c1x || q.cy != c1y || q.cx != x || q.cy != y {
		q.goingTo(x, y)
		q.p.CubicTo(c0x, c0y, c1x, c1y, x, y)
	}
}

func (q *ahPen) close() {
	if n := len(q.p.Verbs); n > 0 {
		switch q.p.Verbs[n-1] {
		case scan.Quad, scan.Conic, scan.Cubic, scan.Line, scan.Move:
			q.p.Close()
		}
	}
}

func ah26dot6(v int32) float32 { return float32(v) * (1.0 / 64) }

func ahMid(a, b int32) int32 { return (a + b) / 2 }

// toPath matches skrifa's FreeType-style contour to path conversion, through
// Skia's pen.
func (o *ahOutline) toPath(p *scan.Path) {
	pen := ahPen{p: p}
	for _, c := range o.contours {
		if int(c.last) >= len(o.points) {
			continue
		}
		pts := o.points[c.first : int(c.last)+1]
		first, last := &pts[0], &pts[len(pts)-1]
		var sx, sy int32
		from, to := 0, len(pts)
		switch {
		case first.flags&ahOnCurve != 0:
			sx, sy = first.x, first.y
			from = 1
		case last.flags&ahOnCurve != 0:
			sx, sy = last.x, last.y
			to = len(pts) - 1
		default:
			sx, sy = ahMid(last.x, first.x), ahMid(last.y, first.y)
		}
		pen.moveTo(ah26dot6(sx), ah26dot6(sy))
		pending := false
		var qx, qy int32
		emit := func(x, y int32, on bool) {
			switch {
			case !pending && on:
				pen.lineTo(ah26dot6(x), ah26dot6(y))
			case !pending:
				qx, qy, pending = x, y, true
			case on:
				pen.quadTo(ah26dot6(qx), ah26dot6(qy), ah26dot6(x), ah26dot6(y))
				pending = false
			default:
				pen.quadTo(ah26dot6(qx), ah26dot6(qy), ah26dot6(ahMid(qx, x)), ah26dot6(ahMid(qy, y)))
				qx, qy = x, y
			}
		}
		for i := from; i < to; i++ {
			emit(pts[i].x, pts[i].y, pts[i].flags&ahOnCurve != 0)
		}
		if pending {
			emit(sx, sy, true)
		}
		pen.close()
	}
}
