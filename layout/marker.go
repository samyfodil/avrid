package layout

import (
	"math"
	"unicode/utf8"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/scan"
	"github.com/samyfodil/avrid/style"
)

// setMarker prepares the outside marker of list item n numbered ordinal
// to be drawn on its first line beside x, the start of
// its content: to the left, or in right-to-left text to the right, where
// the number reads after its suffix. An inside marker is text, with its
// suffix, that insideMarker puts at the start of the item's first line.
// The item's ::marker, if styled, gives the marker its style, and its
// content replaces the marker's text.
func (e *engine) setMarker(n dom.Ref, l style.ListStyle, ordinal int, x float32) {
	m := &e.marker
	s := e.aux(n)
	ls := e.style(s)
	*m = marker{active: true, item: n, s: s, x: x, list: l, inside: ls.Flags&style.ListInside != 0,
		fl0: e.bfc.base, fl1: int32(e.floats.Len()+e.waiting.Len()) - e.bfc.wait}
	m.rtl = ls.RTL() && !m.inside
	lx := ls.X(e.mem)
	if lx.Marker != 0 {
		m.s, m.styled = lx.Marker, true
	}
	tab := e.counterTable()
	b := m.text[:0]
	switch lx.MarkerKind {
	case style.MarkerNone:
		m.active = false
		return
	case style.MarkerContent:
		t := e.mem.Slice(lx.MarkerText, uint32(lx.MarkerLen))
		for i := 0; i < len(t); i++ {
			if t[i] == style.MarkerList && i+1 < len(t) {
				b = style.CounterText(e.mem, tab, style.ListStyle(t[i+1]), ordinal, b)
				i++
			} else if len(b) < cap(b) {
				b = append(b, t[i])
			}
		}
		m.n, m.rtl = uint8(len(b)), false
		m.active = m.n > 0
		if !m.active && !m.inside && e.hits && !e.dry {
			// An empty marker's box holds no line.
			e.list.Markers.Push(PseudoBox{N: n})
		}
		e.transformMarker()
		return
	}
	if ls.ListImage != 0 {
		if w, h, ok := e.listImageSize(ls.ListImage, e.style(m.s)); ok {
			m.image, m.iw, m.ih = ls.ListImage, w, h
			return
		}
	}
	switch l {
	case style.ListNone:
		m.active = false
	case style.ListDisc, style.ListCircle, style.ListSquare, style.ListDisclosureClosed, style.ListDisclosureOpen:
		m.symbol = true
	case style.ListDecimal, style.ListLowerAlpha, style.ListUpperAlpha, style.ListLowerRoman, style.ListUpperRoman:
		if m.rtl {
			b = append(b, " ."...)
			b = style.CounterText(e.mem, tab, l, ordinal, b)
			break
		}
		fallthrough
	default:
		b = style.MarkerText(e.mem, tab, l, ordinal, b)
	}
	m.n = uint8(len(b))
	m.active = m.active && (m.symbol || m.n > 0)
	e.transformMarker()
	if !m.inside && !m.rtl {
		visualRTL(m.text[:m.n])
	}
}

// listMarkerPad is the space Blink leaves between an image marker and
// the item's content, or its text when inside.
const listMarkerPad = 7

// listImageSize is the size of list-style-image ref as the marker of style
// s: a loaded image's natural size; for a gradient, or an SVG image short
// of one, half the ascent of s's font square, or what of that the image's
// ratio fills; none for an image still being fetched. ok is false if the
// image failed to load, which leaves the list-style-type marker.
func (e *engine) listImageSize(ref pagemem.Ref, s *style.Style) (w, h float32, ok bool) {
	asc, _, _ := e.vmetrics(s)
	d := asc / 2
	if img, _ := style.GetImage(e.mem, ref); img.Kind != style.ImageURL {
		return d, d, true
	}
	b := e.bgEntry(ref)
	switch {
	case b == nil:
		return 0, 0, false
	case b.Image != 0:
		im := (*Image)(e.mem.Ptr(b.Image))
		return float32(im.W), float32(im.H), true
	case b.SVG != 0:
		w, h := e.svgBgNatural(b.SVG, d, d)
		return w, h, true
	}
	return 0, 0, b.Loading
}

// listImage draws list-style-image ref as a marker, its box at (x, y),
// w×h, snapped to whole pixels.
func (e *engine) listImage(ref pagemem.Ref, x, y, w, h float32) {
	x0, y0, x1, y1 := snap(x), snap(y), snap(x+w), snap(y+h)
	if e.dry || x1 <= x0 || y1 <= y0 {
		return
	}
	img, stops := style.GetImage(e.mem, ref)
	if img.Kind != style.ImageURL {
		var r [4][2]float32
		if sh := e.shapeClip(x0, y0, x1, y1, &r, 0xffffffff, nil, 0); sh != nil {
			sh.Tile = [4]int32{0, 0, x1 - x0, y1 - y0}
			sh.Lim = [4]int32{0, 0, x1 - x0, y1 - y0}
			sh.Fill = e.gradient(ref, img, stops, float32(x1-x0), float32(y1-y0))
		}
		return
	}
	switch pix, im, root := e.bgLoaded(ref); {
	case root != 0:
		e.svg(root, x, y, w, h, true)
	case im != nil:
		e.list.add(CmdImage, x0, y0, x1-x0, y1-y0, 0, pix)
	}
}

// markerMetrics is how far the outside marker's line reaches above and
// below its baseline: the strut of its style, the ascent of the fonts that
// draw its text with a normal line height, or its image, which stands on
// the baseline.
func (e *engine) markerMetrics() (above, below float32) {
	m := &e.marker
	ms := e.style(m.s)
	asc, desc, lh := e.vmetrics(ms)
	half := float32(math.Floor(float64((lh - asc - desc) / 2)))
	above, below = half+asc, lh-half-asc
	switch {
	case m.image != 0:
		above = max(above, m.ih)
	case !m.symbol && ms.LineHeight == 0 && ms.Flags&style.LineHeightPx == 0:
		if fa, _, ok := e.fallbackMetrics(m.text[:m.n], ms); ok {
			above = max(above, fa)
		}
	}
	return above, below
}

// floatIn is how far the floats placed before the marker's item move its
// outside marker in from the item's content edge, its box starting at y.
func (e *engine) floatIn(y float32) float32 {
	m := &e.marker
	fs := e.floats.Slice()[m.fl0:min(int(m.fl1), e.floats.Len())]
	lo, hi := 0, len(fs)
	for lo < hi {
		h := int(uint(lo+hi) >> 1)
		if fs[h].bot <= y {
			lo = h + 1
		} else {
			hi = h
		}
	}
	l, r := m.x, m.x
	for _, f := range fs[lo:] {
		if f.y0 >= y+0.01 {
			break
		}
		if f.y1 <= y || f.x1 <= f.x0 {
			continue
		}
		if f.right {
			r = min(r, f.x0)
		} else {
			l = max(l, f.x1)
		}
	}
	if m.rtl {
		return m.x - r
	}
	return l - m.x
}

// outsideMarker draws the outside marker on the line with baseline, moved
// in by in, and is done with it.
func (e *engine) outsideMarker(baseline, in float32) {
	m := &e.marker
	if m.rtl {
		m.x -= in
	} else {
		m.x += in
	}
	ms := e.style(m.s)
	text := m.text[:m.n]
	w := e.measure(text, ms)
	mx := m.x - w
	if m.rtl {
		mx = m.x
	}
	// The size of the marker's box, as Blink's LayoutOutsideListMarker
	// gives it: one line of its symbol, image or text.
	switch {
	case m.image != 0:
		w = m.iw
	case m.symbol && (m.list == style.ListDisclosureClosed || m.list == style.ListDisclosureOpen):
		w = lu(mul(ms.Size, 0.66))
	case m.symbol:
		w = float32(e.bulletSize(ms) + 2)
	}
	if e.hits && !e.dry {
		_, _, lh := e.vmetrics(ms)
		e.list.Markers.Push(PseudoBox{m.item, ceil64(w), lh})
	}
	switch {
	case m.image != 0:
		// An image ends its padding before the content.
		mx = m.x - listMarkerPad - m.iw
		if m.rtl {
			mx = m.x + listMarkerPad
		}
		e.listImage(m.image, mx, baseline-m.ih, m.iw, m.ih)
	case m.symbol:
		// Blink draws a symbol marker as a shape in a box two thirds of
		// the ascent plus 8px before the content, the bullet and 2px
		// wide, the bullet 1px into it.
		asc, _, _ := e.vmetrics(ms)
		off := float32(int(asc)*2/3 + 8)
		mx = m.x - off
		if m.rtl {
			mx = m.x + off - float32(e.bulletSize(ms)+2)
		}
		if m.list == style.ListDisclosureClosed || m.list == style.ListDisclosureOpen {
			// A disclosure triangle's box, .66em square, ends 8px before
			// the content.
			mx = m.x - lu(mul(ms.Size, 0.66)) - 8
			if m.rtl {
				mx = m.x + 8
			}
			e.disclosure(m.list, ms, mx, baseline)
		} else {
			e.symbolMarker(m.list, ms, mx+1, baseline)
		}
	default:
		e.text(text, ms, mx, baseline)
	}
	m.active = false
}

// loneMarker places the marker of list item n, its content from top to
// end, that none of its lines took, as Blink places one when there are
// none: an inside marker on a line of its own, an outside one on a line
// of its own at the top of the content, which the item grows to hold. It
// returns where the content ends.
func (e *engine) loneMarker(n dom.Ref, x, w, top, end float32) float32 {
	if e.marker.inside {
		base := e.items.Len()
		e.insideMarker(n)
		end = e.inline(n, x, w, max(top, end), base, e.items.Len(), true)
		e.items.Truncate(base)
		return end
	}
	above, below := e.markerMetrics()
	e.outsideMarker(float32(math.Round(float64(top+above))), 0)
	return max(end, top+above+below)
}

// visualRTL reverses the runs of right-to-left letters in t, which an
// outside marker draws in a left-to-right line, in their visual order.
func visualRTL(t []byte) {
	for i := 0; i < len(t); {
		r, n := utf8.DecodeRune(t[i:])
		if c := bidiClass(r); c != bR && c != bAL {
			i += n
			continue
		}
		j := i + n
		for j < len(t) {
			r, n := utf8.DecodeRune(t[j:])
			if c := bidiClass(r); c != bR && c != bAL {
				break
			}
			j += n
		}
		var tmp [128]byte
		k := j - i
		for p := i; p < j; {
			_, n := utf8.DecodeRune(t[p:])
			k -= n
			copy(tmp[k:], t[p:p+n])
			p += n
		}
		copy(t[i:j], tmp[:j-i])
		i = j
	}
}

// transformMarker applies the text-transform of a styled marker.
func (e *engine) transformMarker() {
	m := &e.marker
	t := e.style(m.s).TextTransform
	if !m.styled || m.n == 0 || t == style.TransformNone {
		return
	}
	ref := e.scratch.Bytes(m.text[:m.n])
	ref, n := e.transform(ref, uint32(m.n), t, ' ')
	m.n = uint8(len(appendText(m.text[:0], e.mem.Slice(ref, n))))
}

func appendText(b, s []byte) []byte {
	n := min(len(s), cap(b)-len(b))
	for n < len(s) && n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return append(b, s[:n]...)
}

// counterTable is the page's table of counter styles.
func (e *engine) counterTable() pagemem.Ref {
	return e.style(e.doc.Aux(e.doc.Root)).X(e.mem).Counters
}

// bulletSize is the side of the disc, circle or square Blink draws as an
// inside marker of style s, from its font's rounded ascent.
func (e *engine) bulletSize(s *style.Style) int {
	asc, _, _ := e.vmetrics(s)
	return (int(asc)*2/3 + 1) / 2
}

// markerWidth is the advance of inside marker it of style s: for a symbol,
// the bullet and 2px, less its 1px start margin, and its end margin of
// 1em; a disclosure triangle's box, .66em, and its end margin of .4em; or
// an image and its end margin.
func (e *engine) markerWidth(s *style.Style, it *item) float32 {
	if it.n == markerImage {
		w, _, _ := e.listImageSize(it.text, s)
		return w + listMarkerPad
	}
	if l := style.ListStyle(it.n); l == style.ListDisclosureClosed || l == style.ListDisclosureOpen {
		return lu(mul(s.Size, 0.66)) + lu(mul(s.Size, 0.4))
	}
	return float32(e.bulletSize(s)+1) + s.Size
}

// disclosure draws the triangle of disclosure marker l of style s, its box
// starting at x on the line with baseline, as TextFragmentPainter::
// PaintSymbol fills it: pointing to the inline end when closed, down when
// open, in a square .66em on a side standing on the baseline.
func (e *engine) disclosure(l style.ListStyle, s *style.Style, x, baseline float32) {
	if e.dry || s.Color>>24 == 0 {
		return
	}
	size := lu(mul(s.Size, 0.66))
	if !(size > 0 && size < 1<<12) {
		return
	}
	pts := [3][2]float32{{0, 0}, {0.86, 0.5}, {0, 1}}
	switch {
	case l == style.ListDisclosureOpen:
		pts = [3][2]float32{{0, 0.07}, {0.5, 0.93}, {1, 0.07}}
	case s.RTL():
		pts = [3][2]float32{{1, 0}, {0.14, 0.5}, {1, 1}}
	}
	top := baseline - size
	x0, y0 := int32(math.Floor(float64(x))), int32(math.Floor(float64(top)))
	w, h := int32(math.Ceil(float64(x+size)))-x0, int32(math.Ceil(float64(top+size)))-y0
	p := &e.rast().path
	p.Reset()
	for i, q := range pts {
		px, py := x+mul(q[0], size)-float32(x0), top+mul(q[1], size)-float32(y0)
		if i == 0 {
			p.MoveTo(px, py)
		} else {
			p.LineTo(px, py)
		}
	}
	p.Close()
	ref := e.frame.Alloc(uint32(w*h), 16)
	e.fillMask(p, scan.NonZero, e.mem.Slice(ref, uint32(w*h)), w, h, x0, y0)
	e.list.add(CmdMask, x0, y0, w, h, s.Color, ref)
}

// symbolMarker draws inside marker l of style s, its box starting at x on
// the line with baseline: a filled disc, a circle or a filled square, as
// Blink places it in the marker's box.
func (e *engine) symbolMarker(l style.ListStyle, s *style.Style, x, baseline float32) {
	if l == style.ListDisclosureClosed || l == style.ListDisclosureOpen {
		e.disclosure(l, s, x, baseline)
		return
	}
	asc, _, _ := e.vmetrics(s)
	a := int(asc)
	b := e.bulletSize(s)
	x0 := int32(math.Round(float64(x)))
	y0 := int32(math.Round(float64(baseline))) - int32(a) + int32(3*(a-a*2/3)/2)
	x1, y1 := x0+int32(b), y0+int32(b)
	r := float32(b) / 2
	radii := [4][2]float32{{r, r}, {r, r}, {r, r}, {r, r}}
	switch l {
	case style.ListDisc:
		e.shape(x0, y0, x1, y1, &radii, s.Color, nil, 0)
	case style.ListCircle:
		e.circleMarker(x0, y0, x1, y1, s.Color)
	case style.ListSquare:
		e.rect(float32(x0), float32(y0), float32(b), float32(b), s.Color)
	}
}

// circleMarker draws the circle in (x0, y0)–(x1, y1) as Blink strokes it
// a pixel wide: drawOval, which Skia draws as a hairline.
func (e *engine) circleMarker(x0, y0, x1, y1 int32, color uint32) {
	if e.dry || color>>24 == 0 || x1 <= x0 || y1 <= y0 || x1-x0 > 1<<10 || y1-y0 > 1<<10 {
		return
	}
	bx, by := x0-2, y0-2
	w, h := x1-x0+4, y1-y0+4
	p := &e.rast().path
	p.Reset()
	skOvalPath(p, 2, 2, float32(x1-bx), float32(y1-by))
	ref := e.frame.Alloc(uint32(w*h), 16)
	e.hairMask(p, e.mem.Slice(ref, uint32(w*h)), nil, w, h, bx, by)
	e.list.add(CmdMask, bx, by, w, h, color, ref)
}
