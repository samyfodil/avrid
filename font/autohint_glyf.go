package font

import "errors"

// The unscaled glyf loader skrifa's autohinter reads outlines through: it
// mirrors skrifa's FreeTypeScaler at no size, so composites, anchors and
// the errors that make skrifa give up on a glyph come out the same.

var errAhGlyph = errors.New("font: glyph cannot be autohinted")

const (
	ahRecursionLimit = 32
	ahMaxPoints      = 0xFFFF
	// ahMaxRecords bounds the glyph records one outline may visit so a
	// hostile composite tree cannot fan out exponentially.
	ahMaxRecords = 4096
)

type ahPoint struct{ x, y int32 }

// ahUnscaled is a point in font units as skrifa's UnscaledPoint has it.
type ahUnscaled struct {
	x, y    int16
	on      bool
	contour bool // starts a contour
}

type ahGlyfLoader struct {
	f        *Font
	scaled   []ahPoint // 26.6 bits of font units, as skrifa stores unscaled outlines
	flags    []byte
	contours []uint16
	unscaled []ahPoint
	points   int
	ncont    int
	phantom  [4]ahPoint
	records  int
	// The deltas of a variable font instance's glyphs, as skrifa adds
	// them, rounded to whole units, to an unscaled outline.
	vs     varScratch
	deltas []fxPoint
}

func (f *Font) locaCount() int {
	if f.locaLong {
		return len(f.loca) / 4
	}
	return len(f.loca) / 2
}

// ahGlyph returns glyph g's glyf record, nil for an empty glyph, or an
// error where read-fonts' loca/glyf readers fail.
func (f *Font) ahGlyph(g uint32) ([]byte, error) {
	i := int(g)
	if i+1 >= f.locaCount() {
		return nil, errAhGlyph
	}
	var lo, hi uint32
	if f.locaLong {
		lo, hi = be.Uint32(f.loca[4*i:]), be.Uint32(f.loca[4*i+4:])
	} else {
		lo, hi = 2*uint32(be.Uint16(f.loca[2*i:])), 2*uint32(be.Uint16(f.loca[2*i+2:]))
	}
	if lo == hi {
		return nil, nil
	}
	if lo > hi || hi > uint32(len(f.glyf)) {
		return nil, errAhGlyph
	}
	d := f.glyf[lo:hi]
	if len(d) < 10 {
		return nil, errAhGlyph
	}
	return d, nil
}

func ahNumContours(d []byte) int { return int(int16(be.Uint16(d))) }

// ahSimple splits a simple glyph into its end points, flag/coordinate data
// and point count.
func ahSimple(d []byte) (ends []byte, data []byte, n int) {
	nc := ahNumContours(d)
	if 10+2*nc <= len(d) {
		ends = d[10 : 10+2*nc]
	}
	p := 10 + 2*nc
	ilen := 0
	if p+2 <= len(d) {
		ilen = int(be.Uint16(d[p:]))
	}
	p += 2 + ilen
	if p <= len(d) {
		data = d[p:]
	}
	if len(ends) >= 2 {
		n = int(be.Uint16(ends[len(ends)-2:])) + 1
	}
	return ends, data, n
}

// ahComponent is one parsed composite component.
type ahComponent struct {
	flags          uint16
	glyph          uint16
	isOffset       bool
	dx, dy         int32 // offset, or base and component point indices
	xx, yx, xy, yy int32 // F2Dot14 bits
}

const (
	ahArgWords      = 0x0001
	ahArgsXY        = 0x0002
	ahRoundXY       = 0x0004
	ahHaveScale     = 0x0008
	ahMore          = 0x0020
	ahXYScale       = 0x0040
	ahTwoByTwo      = 0x0080
	ahUseMyMetrics  = 0x0200
	ahScaledOffset  = 0x0800
	ahUnscaledOffst = 0x1000
)

// ahNextComponent parses the component at d[p:], returning the position
// after it, or -1 when the data ends.
func ahNextComponent(d []byte, p int, c *ahComponent) int {
	rd := func(n int) bool { return p+n <= len(d) }
	if !rd(4) {
		return -1
	}
	c.flags, c.glyph = be.Uint16(d[p:]), be.Uint16(d[p+2:])
	p += 4
	words, xy := c.flags&ahArgWords != 0, c.flags&ahArgsXY != 0
	c.isOffset = xy
	switch {
	case xy && words:
		if !rd(4) {
			return -1
		}
		c.dx, c.dy = int32(int16(be.Uint16(d[p:]))), int32(int16(be.Uint16(d[p+2:])))
		p += 4
	case xy:
		if !rd(2) {
			return -1
		}
		c.dx, c.dy = int32(int8(d[p])), int32(int8(d[p+1]))
		p += 2
	case words:
		if !rd(4) {
			return -1
		}
		c.dx, c.dy = int32(be.Uint16(d[p:])), int32(be.Uint16(d[p+2:]))
		p += 4
	default:
		if !rd(2) {
			return -1
		}
		c.dx, c.dy = int32(d[p]), int32(d[p+1])
		p += 2
	}
	c.xx, c.yx, c.xy, c.yy = 1<<14, 0, 0, 1<<14
	f2 := func(i int) int32 { return int32(int16(be.Uint16(d[i:]))) }
	switch {
	case c.flags&ahHaveScale != 0:
		if !rd(2) {
			return -1
		}
		c.xx = f2(p)
		c.yy = c.xx
		p += 2
	case c.flags&ahXYScale != 0:
		if !rd(4) {
			return -1
		}
		c.xx, c.yy = f2(p), f2(p+2)
		p += 4
	case c.flags&ahTwoByTwo != 0:
		if !rd(8) {
			return -1
		}
		c.xx, c.yx, c.xy, c.yy = f2(p), f2(p+2), f2(p+4), f2(p+6)
		p += 8
	}
	return p
}

// ahComponentGlyphs walks the components' glyph ids the way read-fonts'
// id-and-flags iterator does.
func ahComponentGlyphs(d []byte, fn func(g uint16) error) error {
	p := 10
	for {
		if p+4 > len(d) {
			return nil
		}
		flags, g := be.Uint16(d[p:]), be.Uint16(d[p+2:])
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
		if err := fn(g); err != nil {
			return err
		}
		if flags&ahMore == 0 {
			return nil
		}
	}
}

// count totals the points and contours of glyph d's tree as skrifa's
// outline_rec does, failing where it fails.
func (l *ahGlyfLoader) count(d []byte, depth int, points, contours *int) error {
	if depth > ahRecursionLimit {
		return errAhGlyph
	}
	l.records++
	if l.records > ahMaxRecords {
		return errAhGlyph
	}
	if ahNumContours(d) >= 0 {
		ends, _, n := ahSimple(d)
		*points += n
		*contours += len(ends) / 2
		if *points > 1<<20 {
			return errAhGlyph
		}
		return nil
	}
	return ahComponentGlyphs(d, func(g uint16) error {
		cd, err := l.f.ahGlyph(uint32(g))
		if err != nil {
			return err
		}
		if cd == nil {
			return nil
		}
		return l.count(cd, depth+1, points, contours)
	})
}

// load reads glyph g, appending its points to out as skrifa's
// draw_unscaled feeds an UnscaledOutlineSink. It returns the advance.
func (l *ahGlyfLoader) load(f *Font, g uint32, out func(ahUnscaled) error) (int32, error) {
	l.f = f
	d, err := f.ahGlyph(g)
	if err != nil {
		return 0, err
	}
	total, ncont := 0, 0
	l.records = 0
	if d != nil {
		if err := l.count(d, 0, &total, &ncont); err != nil {
			return 0, err
		}
	}
	total += 4
	if total > ahMaxPoints {
		return 0, errAhGlyph
	}
	l.scaled = ahGrow(l.scaled, total)
	l.flags = ahGrow(l.flags, total)
	l.unscaled = ahGrow(l.unscaled, total)
	l.contours = ahGrow(l.contours, ncont)
	clear(l.scaled)
	clear(l.flags)
	l.points, l.ncont = 0, 0
	l.records = 0
	if err := l.loadGlyph(d, g, 0); err != nil {
		return 0, err
	}
	if shift := l.phantom[0].x; shift != 0 {
		for i := range l.scaled[:l.points] {
			l.scaled[i].x -= shift
		}
	}
	start := 0
	for _, end := range l.contours[:l.ncont] {
		e := int(end)
		if e >= start && e < l.points {
			for i := start; i <= e; i++ {
				p := l.scaled[i]
				if err := out(ahUnscaled{int16(p.x >> 6), int16(p.y >> 6), l.flags[i]&1 != 0, i == start}); err != nil {
					return 0, err
				}
			}
		}
		start = e + 1
	}
	return (l.phantom[1].x - l.phantom[0].x) >> 6, nil
}

func ahGrow[T any](s []T, n int) []T {
	if cap(s) < n {
		return make([]T, n)
	}
	return s[:n]
}

func (l *ahGlyfLoader) setupPhantom(d []byte, g uint32) {
	f := l.f
	var xMin, yMax int32
	if d != nil {
		xMin, yMax = int32(int16(be.Uint16(d[2:]))), int32(int16(be.Uint16(d[8:])))
	}
	lsb, adv := f.ahHMetrics(g)
	asc, desc := f.autohint.typoAscent, f.autohint.typoDescent
	l.phantom[0] = ahPoint{xMin - lsb, 0}
	l.phantom[1] = ahPoint{l.phantom[0].x + adv, 0}
	l.phantom[2] = ahPoint{0, yMax + (asc - yMax)}
	l.phantom[3] = ahPoint{0, l.phantom[2].y - (asc - desc)}
}

// ahHMetrics matches skrifa's GlyphHMetrics lsb and advance for g.
func (f *Font) ahHMetrics(g uint32) (lsb, adv int32) {
	i := int(g)
	n := f.numHMetrics
	if i < n {
		adv = int32(be.Uint16(f.hmtx[4*i:]))
		lsb = int32(int16(be.Uint16(f.hmtx[4*i+2:])))
		return lsb, adv
	}
	adv = int32(be.Uint16(f.hmtx[4*(n-1):]))
	if j := 4*n + 2*(i-n); j+2 <= len(f.hmtx) {
		lsb = int32(int16(be.Uint16(f.hmtx[j:])))
	}
	return lsb, adv
}

func (l *ahGlyfLoader) loadGlyph(d []byte, g uint32, depth int) error {
	if depth > ahRecursionLimit {
		return errAhGlyph
	}
	l.records++
	if l.records > ahMaxRecords {
		return errAhGlyph
	}
	l.setupPhantom(d, g)
	switch {
	case d == nil:
		if l.f.varied() {
			pd := l.f.phantomDeltas(uint16(g), &l.vs)
			for i := range 2 {
				l.phantom[i].x += pd[i].x.toInt()
				l.phantom[i].y += pd[i].y.toInt()
			}
		}
		for i := range l.phantom {
			l.phantom[i] = ahPoint{l.phantom[i].x << 6, l.phantom[i].y << 6}
		}
		return nil
	case ahNumContours(d) >= 0:
		return l.loadSimple(d, uint16(g))
	}
	return l.loadComposite(d, uint16(g), depth)
}

func (l *ahGlyfLoader) loadSimple(d []byte, g uint16) error {
	ends, data, n := ahSimple(d)
	start := l.points
	if start+n+4 > len(l.scaled) || n+4 > len(l.unscaled) {
		return errAhGlyph
	}
	scaled, flags := l.scaled[start:start+n+4], l.flags[start:start+n+4]
	unscaled := l.unscaled[:n+4]
	if err := ahReadPoints(data, unscaled[:n], flags[:n]); err != nil {
		return err
	}
	nc := len(ends) / 2
	if l.ncont+nc > len(l.contours) {
		return errAhGlyph
	}
	contours := l.contours[l.ncont : l.ncont+nc]
	var last uint16
	for i := range contours {
		e := be.Uint16(ends[2*i:])
		if e < last {
			return errAhGlyph
		}
		last = e
		contours[i] = e
	}
	l.points += n
	l.ncont += nc
	for i, p := range l.phantom {
		unscaled[n+i] = p
		flags[n+i] = 0
	}
	if l.f.varied() {
		l.deltas = ahGrow(l.deltas, n+4)
		if l.f.simpleDeltas(g, unscaled, contours, l.deltas, &l.vs) {
			for i, dp := range l.deltas {
				unscaled[i].x += dp.x.toInt()
				unscaled[i].y += dp.y.toInt()
			}
		}
	}
	for i, p := range unscaled {
		scaled[i] = ahPoint{p.x << 6, p.y << 6}
	}
	copy(l.phantom[:], scaled[n:])
	if start != 0 {
		for i := range contours {
			contours[i] += uint16(start)
		}
	}
	return nil
}

// ahReadPoints decodes a simple glyph's flags and coordinates as
// read-fonts' read_points_fast does, keeping only the on-curve bit.
func ahReadPoints(d []byte, pts []ahPoint, flags []byte) error {
	n := len(pts)
	clear(flags)
	i, p := 0, 0
	for p < len(d) && i < n {
		fl := d[p]
		p++
		if fl&repeat != 0 {
			if p >= len(d) {
				return errAhGlyph
			}
			c := min(int(d[p])+1, n-i)
			p++
			for k := range c {
				flags[i+k] = fl
			}
			i += c
		} else {
			flags[i] = fl
			i++
		}
	}
	var x int32
	for k := range pts {
		fl := flags[k]
		var delta int32
		if fl&xShort != 0 {
			if p >= len(d) {
				return errAhGlyph
			}
			delta = int32(d[p])
			p++
			if fl&xSame == 0 {
				delta = -delta
			}
		} else if fl&xSame == 0 {
			if p+2 > len(d) {
				return errAhGlyph
			}
			delta = int32(int16(be.Uint16(d[p:])))
			p += 2
		}
		x += delta
		pts[k].x = x
	}
	var y int32
	for k := range pts {
		fl := flags[k]
		var delta int32
		if fl&yShort != 0 {
			if p >= len(d) {
				return errAhGlyph
			}
			delta = int32(d[p])
			p++
			if fl&ySame == 0 {
				delta = -delta
			}
		} else if fl&ySame == 0 {
			if p+2 > len(d) {
				return errAhGlyph
			}
			delta = int32(int16(be.Uint16(d[p:])))
			p += 2
		}
		y += delta
		pts[k].y = y
		flags[k] &= onCurve
	}
	return nil
}

// ahFixedMul matches font-types' Fixed multiplication.
func ahFixedMul(a, b int32) int32 {
	ab := int64(a) * int64(b)
	if ab < 0 {
		ab--
	}
	return int32((ab + 0x8000) >> 16)
}

func (l *ahGlyfLoader) loadComposite(d []byte, g uint16, depth int) error {
	pointBase := l.points
	var deltas []fxPoint
	if l.f.varied() {
		n := 0
		ahComponentGlyphs(d, func(uint16) error { n++; return nil })
		deltas = make([]fxPoint, n+4)
		l.f.compositeDeltas(g, deltas, &l.vs)
		for i, dp := range deltas[n:] {
			l.phantom[i].x += dp.x.toInt()
			l.phantom[i].y += dp.y.toInt()
		}
	}
	for i := range l.phantom {
		l.phantom[i] = ahPoint{l.phantom[i].x << 6, l.phantom[i].y << 6}
	}
	var c ahComponent
	for k, p := 0, 10; ; k++ {
		if p = ahNextComponent(d, p, &c); p < 0 {
			return nil
		}
		phantom := l.phantom
		start := l.points
		cd, err := l.f.ahGlyph(uint32(c.glyph))
		if err != nil {
			return err
		}
		if err := l.loadGlyph(cd, uint32(c.glyph), depth+1); err != nil {
			return err
		}
		end := l.points
		if c.flags&ahUseMyMetrics == 0 {
			l.phantom = phantom
		}
		xx, yx, xy, yy := c.xx*4, c.yx*4, c.xy*4, c.yy*4
		haveXform := c.flags&(ahHaveScale|ahXYScale|ahTwoByTwo) != 0
		if haveXform {
			for i := start; i < end; i++ {
				pt := &l.scaled[i]
				ux, uy := (pt.x+32)>>6, (pt.y+32)>>6
				x := ahFixedMul(ux, xx) + ahFixedMul(uy, xy)
				y := ahFixedMul(ux, yx) + ahFixedMul(uy, yy)
				pt.x, pt.y = x<<6, y<<6
			}
		}
		var off ahPoint
		if c.isOffset {
			x, y := c.dx, c.dy
			if haveXform && c.flags&(ahScaledOffset|ahUnscaledOffst) == ahScaledOffset {
				x = ahFixedMul(x, ahHypot(xx, xy))
				y = ahFixedMul(y, ahHypot(yy, yx))
			}
			if k < len(deltas) {
				x += deltas[k].x.toInt()
				y += deltas[k].y.toInt()
			}
			off = ahPoint{x << 6, y << 6}
		} else {
			bi, ci := pointBase+int(c.dx), start+int(c.dy)
			if bi >= len(l.scaled) || ci >= len(l.scaled) {
				return errAhGlyph
			}
			b, cp := l.scaled[bi], l.scaled[ci]
			off = ahPoint{b.x - cp.x, b.y - cp.y}
		}
		if off.x != 0 || off.y != 0 {
			for i := start; i < end; i++ {
				l.scaled[i].x += off.x
				l.scaled[i].y += off.y
			}
		}
		if c.flags&ahMore == 0 {
			return nil
		}
	}
}

func ahHypot(a, b int32) int32 {
	a, b = ahAbs(a), ahAbs(b)
	if a > b {
		return a + (3*b)>>3
	}
	return b + (3*a)>>3
}

func ahAbs(a int32) int32 {
	if a < 0 {
		return -a
	}
	return a
}
