package layout

import (
	"math"
	"unicode/utf8"

	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/scan"
	"github.com/samyfodil/avrid/style"
)

// setMarker prepares the outside marker of a list item numbered ordinal,
// its style record s, to be drawn on its first line beside x, the start of
// its content: to the left, or in right-to-left text to the right, where
// the number reads after its suffix. An inside marker is text, with its
// suffix, that insideMarker puts at the start of the item's first line.
// The item's ::marker, if styled, gives the marker its style, and its
// content replaces the marker's text.
func (e *engine) setMarker(l style.ListStyle, ordinal int, s pagemem.Ref, x float32) {
	m := &e.marker
	ls := e.style(s)
	*m = marker{active: true, s: s, x: x, list: l, inside: ls.Flags&style.ListInside != 0}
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
		e.transformMarker()
		return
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

// markerWidth is the advance of an inside symbol marker of list style l:
// the bullet and 2px, less its 1px start margin, and its end margin of
// 1em; or a disclosure triangle's box, .66em, and its end margin of .4em.
func (e *engine) markerWidth(s *style.Style, l style.ListStyle) float32 {
	if l == style.ListDisclosureClosed || l == style.ListDisclosureOpen {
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
