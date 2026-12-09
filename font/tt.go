package font

import (
	"math"
	"sync"

	"github.com/samyfodil/avrid/scan"
)

// Chrome hints some faces with SkFontHinting::kNormal rather than kSlight.
// For a TrueType face with hinting programs, Skia's Fontations backend then
// runs the face's own instructions through Skrifa's interpreter, in its
// smooth target with FreeType's backward compatibility mode. This file and
// the other tt*.go files run instructions and load hinted glyf outlines as
// Skrifa 0.39 does, so those outlines match Chrome's exactly.

// ttMaxSizes bounds the hinting instances a face keeps.
const ttMaxSizes = 64

// ttFace is a glyf face's hinting programs and limits, kept at Parse, and
// its hinting instances by size.
type ttFace struct {
	fpgm, prep, cvt []byte
	maxFuncs        int
	maxIdefs        int
	maxTwilight     int
	maxStack        int
	maxStorage      int
	interpret       bool // the face has instructions, so Skrifa prefers its interpreter to the autohinter
	fractional      bool // head allows fractional ppem hinting
	axes            int  // gvar's axis count, which makes the interpreter variable
	cvar            []byte

	mu    sync.Mutex
	sizes map[uint32]*ttInstance
}

func newTTFace(tables map[string][]byte) *ttFace {
	t := &ttFace{fpgm: tables["fpgm"], prep: tables["prep"], cvt: tables["cvt "]}
	t.fractional = be.Uint16(tables["head"][16:])&8 == 0
	maxInstr := 0
	switch m := tables["maxp"]; {
	case be.Uint32(m) < 0x00010000:
		t.maxTwilight, t.maxStack = 4, 32
	case len(m) >= 32:
		t.maxTwilight = min(int(be.Uint16(m[16:]))+4, 0xFFFF)
		t.maxStorage = int(be.Uint16(m[18:]))
		t.maxFuncs = int(be.Uint16(m[20:]))
		t.maxIdefs = int(be.Uint16(m[22:]))
		t.maxStack = min(int(be.Uint16(m[24:]))+32, 0xFFFF)
		maxInstr = int(be.Uint16(m[26:]))
	}
	t.interpret = maxInstr != 0 || len(t.fpgm) != 0 || len(t.prep) != 0
	if gv := tables["gvar"]; len(gv) >= 6 {
		t.axes = int(be.Uint16(gv[4:]))
	}
	t.cvar = tables["cvar"]
	return t
}

// fresh is a copy of t without its hinting instances, for a variable
// font's instance.
func (t *ttFace) fresh() *ttFace {
	return &ttFace{fpgm: t.fpgm, prep: t.prep, cvt: t.cvt, maxFuncs: t.maxFuncs, maxIdefs: t.maxIdefs, maxTwilight: t.maxTwilight,
		maxStack: t.maxStack, maxStorage: t.maxStorage, interpret: t.interpret, fractional: t.fractional, axes: t.axes, cvar: t.cvar}
}

// scale is the 16.16 factor from font units to 26.6 pixels at ppem.
func (t *ttFace) scale(ppem float32, upem int32, hinted bool) int32 {
	if hinted && !t.fractional {
		r := int32(float64(ppem)*64 + 0.5)
		ppem = float32((r+32)&^63) / 64
	}
	return ttDiv(int32(ppem*64), upem)
}

// ttInstance is a face's hinting state at one size: the definitions fpgm
// made and the CVT, storage, twilight zone and graphics state prep left.
// It is not changed once made.
type ttInstance struct {
	ok           bool // fpgm and prep ran without error
	retained     ttRetained
	funcs, idefs []ttDef
	cvt, storage []int32
	twOrig       []ahPoint
	twPts        []ahPoint
	twFlags      []uint8
}

// instance returns f's hinting instance at ppem, running its fpgm and prep
// on first use as Skrifa's HintInstance::reconfigure does.
func (t *ttFace) instance(f *Font, ppem float32) *ttInstance {
	k := math.Float32bits(ppem)
	t.mu.Lock()
	defer t.mu.Unlock()
	if in := t.sizes[k]; in != nil {
		return in
	}
	if t.sizes == nil || len(t.sizes) >= ttMaxSizes {
		t.sizes = make(map[uint32]*ttInstance)
	}
	upem := int32(f.UnitsPerEm)
	scale := t.scale(ppem, upem, true)
	in := &ttInstance{
		funcs:   make([]ttDef, t.maxFuncs),
		idefs:   make([]ttDef, t.maxIdefs),
		cvt:     make([]int32, len(t.cvt)/2),
		storage: make([]int32, t.maxStorage),
		twOrig:  make([]ahPoint, t.maxTwilight),
		twPts:   make([]ahPoint, t.maxTwilight),
		twFlags: make([]uint8, t.maxTwilight),
	}
	var deltas []fixed
	if t.cvar != nil && f.coords != nil {
		deltas = make([]fixed, len(in.cvt))
		cvtDeltas(t.cvar, t.axes, f.coords, deltas)
	}
	for i := range in.cvt {
		v := int32(int16(be.Uint16(t.cvt[2*i:]))) * 64
		if deltas != nil {
			v += deltas[i].to26Dot6()
		}
		in.cvt[i] = ahFixedMul(v, scale>>6)
	}
	e := &ttEngine{
		code:    [3][]byte{t.fpgm, t.prep, nil},
		funcs:   in.funcs,
		idefs:   in.idefs,
		defsMut: true,
		cvt:     ttCow{mut: in.cvt, useMut: true},
		storage: ttCow{mut: in.storage, useMut: true},
		stack:   make([]int32, t.maxStack),
		limit:   300 + 22*len(in.cvt),
		axes:    t.axes,
		coords:  f.coords,
	}
	e.g.ttRetained = ttDefaultRetained(scale, (ahFixedMul(scale, upem)+32)>>6)
	e.g.zones[0] = ttZone{original: in.twOrig, points: in.twPts, flags: in.twFlags, contours: []uint16{uint16(len(in.twPts))}}
	in.ok = e.runProgram(ttFont) == nil && e.runProgram(ttControlValue) == nil
	in.retained = e.g.ttRetained
	t.sizes[k] = in
	return in
}

// ttHinter matches Skrifa's FreeTypeScaler: it loads a glyph scaled to 26.6
// pixels, running the glyph programs of it and its composites. Its
// buffers are reused across glyphs.
type ttHinter struct {
	e          ttEngine
	f          *Font
	t          *ttFace
	in         *ttInstance // nil to load unhinted
	plain      bool        // load unhinted whatever the face's prep did
	scale      int32
	scaled     []ahPoint
	unscaled   []ahPoint
	orig       []ahPoint
	flags      []uint8
	contours   []uint16
	stack      []int32
	cvt        []int32
	storage    []int32
	twOrig     []ahPoint
	twPts      []ahPoint
	twFlags    []uint8
	twContours [1]uint16
	npoints    int
	ncont      int
	records    int
	phantom    [4]ahPoint
	deltas     []fxPoint
	cdeltas    []fxPoint // the component deltas of the composites being loaded
	vs         varScratch
}

// load reads glyph g of f at ppem into the hinter's points, hinted unless
// the face's prep failed or turned hinting off. l counts the glyph's
// points first.
func (h *ttHinter) load(f *Font, g uint32, ppem float32, l *ahGlyfLoader) error {
	t := f.tt
	h.f, h.t, h.in = f, t, nil
	var in *ttInstance
	if !h.plain {
		in = t.instance(f, ppem)
		if in.ok && in.retained.instructControl&1 == 0 {
			h.in = in
		}
	}
	h.scale = t.scale(ppem, int32(f.UnitsPerEm), h.in != nil)
	d, err := f.ahGlyph(g)
	if err != nil {
		return err
	}
	total, ncont := 0, 0
	if d != nil {
		l.f, l.records = f, 0
		if err := l.count(d, 0, &total, &ncont); err != nil {
			return err
		}
	}
	total += 4
	if total > ahMaxPoints {
		return errAhGlyph
	}
	h.scaled = ahGrow(h.scaled, total)
	h.unscaled = ahGrow(h.unscaled, total)
	h.orig = ahGrow(h.orig, total)
	h.flags = ahGrow(h.flags, total)
	h.contours = ahGrow(h.contours, ncont)
	clear(h.scaled)
	if h.in != nil {
		h.stack = ahGrow(h.stack, t.maxStack)
		h.cvt = ahGrow(h.cvt, len(in.cvt))
		h.storage = ahGrow(h.storage, len(in.storage))
		h.twOrig = ahGrow(h.twOrig, len(in.twOrig))
		h.twPts = ahGrow(h.twPts, len(in.twPts))
		h.twFlags = ahGrow(h.twFlags, len(in.twFlags))
	}
	h.npoints, h.ncont, h.records = 0, 0, 0
	h.cdeltas = h.cdeltas[:0]
	if err := h.loadGlyph(d, g, 0); err != nil {
		return err
	}
	if shift := h.phantom[0].x; shift != 0 {
		for i := range h.scaled[:h.npoints] {
			h.scaled[i].x -= shift
		}
	}
	return nil
}

// advance is the glyph's hinted advance in 26.6, rounded to a pixel as
// Skrifa's hinted draw reports it.
func (h *ttHinter) advance() int32 { return ttRound(h.phantom[1].x - h.phantom[0].x) }

func (h *ttHinter) scalePoint(p ahPoint) ahPoint {
	return ahPoint{ahFixedMul(p.x, h.scale), ahFixedMul(p.y, h.scale)}
}

func (h *ttHinter) loadGlyph(d []byte, g uint32, depth int) error {
	if depth > ahRecursionLimit {
		return errAhGlyph
	}
	h.records++
	if h.records > ahMaxRecords {
		return errAhGlyph
	}
	var xMin, yMax int32
	if d != nil {
		xMin, yMax = int32(int16(be.Uint16(d[2:]))), int32(int16(be.Uint16(d[8:])))
	}
	lsb, adv := h.f.ahHMetrics(g)
	asc, desc := h.f.autohint.typoAscent, h.f.autohint.typoDescent
	h.phantom[0] = ahPoint{xMin - lsb, 0}
	h.phantom[1] = ahPoint{h.phantom[0].x + adv, 0}
	h.phantom[2] = ahPoint{0, yMax + (asc - yMax)}
	h.phantom[3] = ahPoint{0, h.phantom[2].y - (asc - desc)}
	switch {
	case d == nil:
		if h.f.varied() {
			pd := h.f.phantomDeltas(uint16(g), &h.vs)
			for i := range 2 {
				h.phantom[i].x += pd[i].x.toInt()
				h.phantom[i].y += pd[i].y.toInt()
			}
		}
		for i, p := range h.phantom {
			h.phantom[i] = h.scalePoint(p)
		}
		return nil
	case ahNumContours(d) >= 0:
		return h.loadSimple(d, g)
	}
	return h.loadComposite(d, g, depth)
}

// scaleVaried scales point p of a varied glyph, in font units, moved by
// delta d in 16.16 font units, as Skrifa does.
func (h *ttHinter) scaleVaried(p ahPoint, d fxPoint) ahPoint {
	return ahPoint{(ahFixedMul(p.x*64+d.x.to26Dot6(), h.scale) + 32) >> 6, (ahFixedMul(p.y*64+d.y.to26Dot6(), h.scale) + 32) >> 6}
}

func ttRoundPoint(p ahPoint) ahPoint { return ahPoint{ttRound(p.x), ttRound(p.y)} }

func (h *ttHinter) loadSimple(d []byte, g uint32) error {
	ends, data, n := ahSimple(d)
	start := h.npoints
	if start+n+4 > len(h.scaled) || n+4 > len(h.unscaled) {
		return errAhGlyph
	}
	scaled, flags, unscaled := h.scaled[start:start+n+4], h.flags[start:start+n+4], h.unscaled[:n+4]
	if err := ahReadPoints(data, unscaled[:n], flags[:n]); err != nil {
		return err
	}
	nc := len(ends) / 2
	if h.ncont+nc > len(h.contours) {
		return errAhGlyph
	}
	contours := h.contours[h.ncont : h.ncont+nc]
	var last uint16
	for i := range contours {
		e := be.Uint16(ends[2*i:])
		if e < last {
			return errAhGlyph
		}
		last = e
		contours[i] = e
	}
	h.npoints += n
	h.ncont += nc
	for i, p := range h.phantom {
		unscaled[n+i] = p
		flags[n+i] = 0
	}
	varied := false
	if h.f.varied() {
		h.deltas = ahGrow(h.deltas, n+4)
		varied = h.f.simpleDeltas(uint16(g), unscaled, contours, h.deltas, &h.vs)
	}
	if varied {
		for i, p := range unscaled {
			scaled[i] = h.scaleVaried(p, h.deltas[i])
		}
		if h.f.vary.hvar != nil {
			for i := n; i < n+4; i++ {
				d := h.deltas[i]
				scaled[i] = h.scaleVaried(ahPoint{unscaled[i].x + d.x.toInt(), unscaled[i].y + d.y.toInt()}, fxPoint{})
			}
		}
		if h.in != nil {
			for i, d := range h.deltas {
				unscaled[i].x += d.x.toInt()
				unscaled[i].y += d.y.toInt()
			}
		}
	} else {
		for i, p := range unscaled {
			scaled[i] = h.scalePoint(p)
		}
	}
	copy(h.phantom[:], scaled[n:])
	if h.in != nil {
		if ins := ttSimpleInstructions(d); len(ins) > 0 {
			orig := h.orig[:n+4]
			copy(orig, scaled)
			for i := n; i < n+4; i++ {
				scaled[i] = ttRoundPoint(scaled[i])
			}
			h.hint(ins, ttZone{unscaled, orig, scaled, flags, contours}, false)
		} else if h.in.retained.instructControl&4 != 0 {
			for i, p := range scaled[n:] {
				h.phantom[i] = ttRoundPoint(p)
			}
		}
	}
	if start != 0 {
		for i := range contours {
			contours[i] += uint16(start)
		}
	}
	return nil
}

func ttSimpleInstructions(d []byte) []byte {
	p := 10 + 2*ahNumContours(d)
	if p+2 > len(d) {
		return nil
	}
	n := int(be.Uint16(d[p:]))
	p += 2
	if p+n > len(d) {
		return nil
	}
	return d[p : p+n]
}

// ttCompositeInstructions returns the instructions after a composite's
// components, as read-fonts finds them.
func ttCompositeInstructions(d []byte) []byte {
	p := 10
	var flags uint16
	for p+2 <= len(d) {
		flags = be.Uint16(d[p:])
		if p+4 > len(d) {
			return nil
		}
		p += 4
		if flags&ahArgWords != 0 {
			p += 4
		} else {
			p += 2
		}
		switch {
		case flags&ahHaveScale != 0:
			p += 2
		case flags&ahXYScale != 0:
			p += 4
		case flags&ahTwoByTwo != 0:
			p += 8
		}
		if flags&ahMore == 0 {
			break
		}
	}
	if flags&0x0100 == 0 || p+2 > len(d) {
		return nil
	}
	n := int(be.Uint16(d[p:]))
	p += 2
	if p+n > len(d) {
		return nil
	}
	return d[p : p+n]
}

func (h *ttHinter) loadComposite(d []byte, g uint32, depth int) error {
	pointBase, contourBase := h.npoints, h.ncont
	deltaBase, varied := len(h.cdeltas), h.f.varied()
	if varied {
		var c ahComponent
		n := 4
		for p := 10; ; {
			if p = ahNextComponent(d, p, &c); p < 0 {
				break
			}
			n++
			if c.flags&ahMore == 0 {
				break
			}
		}
		h.cdeltas = append(h.cdeltas, make([]fxPoint, n)...)
		ds := h.cdeltas[deltaBase:]
		h.f.compositeDeltas(uint16(g), ds, &h.vs)
		for i := range h.phantom {
			h.phantom[i].x += ds[n-4+i].x.toInt()
			h.phantom[i].y += ds[n-4+i].y.toInt()
		}
	}
	for i, p := range h.phantom {
		h.phantom[i] = h.scalePoint(p)
	}
	var c ahComponent
	for p, ci := 10, 0; ; ci++ {
		if p = ahNextComponent(d, p, &c); p < 0 {
			break
		}
		phantom := h.phantom
		start := h.npoints
		cd, err := h.f.ahGlyph(uint32(c.glyph))
		if err != nil {
			return err
		}
		if err := h.loadGlyph(cd, uint32(c.glyph), depth+1); err != nil {
			return err
		}
		end := h.npoints
		if c.flags&ahUseMyMetrics == 0 {
			h.phantom = phantom
		}
		xx, yx, xy, yy := c.xx*4, c.yx*4, c.xy*4, c.yy*4
		haveXform := c.flags&(ahHaveScale|ahXYScale|ahTwoByTwo) != 0
		if haveXform {
			for i := start; i < end; i++ {
				pt := &h.scaled[i]
				pt.x, pt.y = ahFixedMul(pt.x, xx)+ahFixedMul(pt.y, xy), ahFixedMul(pt.x, yx)+ahFixedMul(pt.y, yy)
			}
		}
		var off ahPoint
		if c.isOffset {
			x, y := c.dx, c.dy
			if haveXform && c.flags&(ahScaledOffset|ahUnscaledOffst) == ahScaledOffset {
				x = ahFixedMul(x, ahHypot(xx, xy))
				y = ahFixedMul(y, ahHypot(yy, yx))
			}
			if varied {
				dl := h.cdeltas[deltaBase+ci]
				x += dl.x.toInt()
				y += dl.y.toInt()
			}
			off = h.scalePoint(ahPoint{x, y})
			if h.in != nil && c.flags&ahRoundXY != 0 {
				off.y = ttRound(off.y)
			}
		} else {
			bi, ci := pointBase+int(c.dx), start+int(c.dy)
			if bi >= len(h.scaled) || ci >= len(h.scaled) {
				return errAhGlyph
			}
			b, cp := h.scaled[bi], h.scaled[ci]
			off = ahPoint{b.x - cp.x, b.y - cp.y}
		}
		if off.x != 0 || off.y != 0 {
			for i := start; i < end; i++ {
				h.scaled[i].x += off.x
				h.scaled[i].y += off.y
			}
		}
		if c.flags&ahMore == 0 {
			break
		}
	}
	if h.in == nil {
		return nil
	}
	ins := ttCompositeInstructions(d)
	if len(ins) == 0 {
		return nil
	}
	scaled, flags := h.scaled[pointBase:h.npoints+4], h.flags[pointBase:h.npoints+4]
	n := len(scaled)
	if n > len(h.unscaled) {
		return errAhGlyph
	}
	for i, p := range h.phantom {
		scaled[n-4+i] = p
		flags[n-4+i] = 0
	}
	unscaled, orig := h.unscaled[:n], h.orig[:n]
	copy(unscaled, scaled)
	copy(orig, scaled)
	for i := n - 4; i < n; i++ {
		scaled[i] = ttRoundPoint(scaled[i])
	}
	for i := range flags {
		flags[i] &^= ttTouched
	}
	contours := h.contours[contourBase:h.ncont]
	for i := range contours {
		contours[i] -= uint16(pointBase)
	}
	h.hint(ins, ttZone{unscaled, orig, scaled, flags, contours}, true)
	for i := range contours {
		contours[i] += uint16(pointBase)
	}
	return nil
}

// hint runs a glyph program over zone z. A program that fails leaves the
// points where it stopped, as Skrifa does when not pedantic.
func (h *ttHinter) hint(ins []byte, z ttZone, composite bool) {
	in := h.in
	copy(h.twOrig, in.twOrig)
	copy(h.twPts, in.twPts)
	copy(h.twFlags, in.twFlags)
	h.twContours[0] = uint16(len(h.twPts))
	e := &h.e
	*e = ttEngine{
		code:    [3][]byte{h.t.fpgm, h.t.prep, ins},
		funcs:   in.funcs,
		idefs:   in.idefs,
		cvt:     ttCow{data: in.cvt, mut: h.cvt},
		storage: ttCow{data: in.storage, mut: h.storage},
		stack:   h.stack,
		limit:   max(len(z.points)*10, 50) + max(len(in.cvt)/10, 50),
		axes:    h.t.axes,
		coords:  h.f.coords,
	}
	e.g.ttRetained = in.retained
	e.g.isComposite = composite
	e.g.zones = [2]ttZone{{original: h.twOrig, points: h.twPts, flags: h.twFlags, contours: h.twContours[:]}, z}
	if e.runProgram(ttGlyph) == nil && !e.g.backCompat {
		copy(h.phantom[:], z.points[len(z.points)-4:])
	}
}

// ttPath replaces p's contents with glyph g of f at ppem pixels per em as
// Chrome hints it with kNormal, in pixels with y down and the origin on
// the baseline. It reports false, leaving p empty, where Skrifa fails to
// draw the glyph.
func (h *Hinter) ttPath(f *Font, g uint16, ppem float32, p *scan.Path) bool {
	return h.glyfPath(f, g, ppem, false, p)
}

// glyfPath is ttPath, unhinted if plain.
func (h *Hinter) glyfPath(f *Font, g uint16, ppem float32, plain bool, p *scan.Path) bool {
	if h.tt == nil {
		h.tt = new(ttHinter)
	}
	t := h.tt
	t.plain = plain
	if t.load(f, uint32(g), ppem, &h.loader) != nil {
		return false
	}
	o := &h.outline
	o.points, o.contours = o.points[:0], o.contours[:0]
	start := 0
	for _, c := range t.contours[:t.ncont] {
		end := int(c)
		if end < start || end >= t.npoints {
			return false
		}
		o.contours = append(o.contours, ahContour{uint16(start), uint16(end)})
		start = end + 1
	}
	for i, q := range t.scaled[:t.npoints] {
		o.points = append(o.points, ahOutlinePoint{flags: t.flags[i] & ahOnCurve, x: q.x, y: q.y})
	}
	o.toPath(p)
	return true
}
