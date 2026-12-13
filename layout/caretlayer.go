package layout

import (
	"cmp"
	"math"
	"slices"

	"github.com/samyfodil/avrid/dom"
)

// caretMerge is how much larger, px², than the two together Chrome lets
// a layer grow as it takes in what is painted after it.
const caretMerge = 10000

// caretLayer is a layer Chrome puts what it paints in, or a chunk of what it
// paints: its bounds, the largest rectangle it knows to be opaque in it,
// whether it draws text, and whether that text is all on that rectangle,
// true too while it draws none.
type caretLayer struct {
	bounds, opaque [4]int32
	text, onOpaque bool
}

// merge takes guest into p, as Chrome does unless the two together would
// be too sparse, or would lose LCD text one of them keeps.
func (p *caretLayer) merge(guest *caretLayer) bool {
	u := spanRect(p.bounds, guest.bounds)
	if rectArea(u)-rectArea(p.bounds)-rectArea(guest.bounds) > caretMerge {
		return false
	}
	op := coveredRect(p.opaque, guest.opaque)
	on := p.onOpaque
	switch {
	case !p.onOpaque && guest.onOpaque:
		on = containsRect(op, p.bounds)
	case p.onOpaque && !guest.onOpaque:
		on = containsRect(op, guest.bounds)
	}
	if !on && (p.text && p.onOpaque || guest.text && guest.onOpaque) {
		return false
	}
	p.bounds, p.opaque, p.onOpaque, p.text = u, op, on, p.text || guest.text
	return true
}

// scrolled is commands [lo, hi) of what a form control scrolls, within
// its padding box, w×h from the static position marked at at.
type scrolled struct {
	lo, hi, at uint32
	w, h       float32
}

// lcd reports whether Chrome draws p's text LCD antialiased: all of p is
// opaque, or its text is on what is.
func (p *caretLayer) lcd() bool { return p.onOpaque || containsRect(p.opaque, p.bounds) }

// grayAfterCaret draws grayscale the LCD glyphs Chrome paints in a layer
// over the caret's. Chrome composites the caret for its blinking, and
// takes what it paints after it in chunks: those of a box with a layer of
// its own, or within an overflow clip, apart from the rest. A chunk whose
// bounds reach the caret's, or a layer over it, goes in a layer over the
// page's, as does one that layer can take; the rest goes on the page,
// which keeps LCD text. What the user can scroll is a chunk as large as
// its scrollport, and Blink knows the native background of a form
// control to be opaque within its rounded corners only. inClip is the
// overflow clip of each command as laid out.
func (e *engine) grayAfterCaret(inClip []uint32) {
	if e.caretCmd == 0 {
		return
	}
	l := e.list
	cmds, runs, groups, clips := l.Cmds.Slice(), l.runs.Slice(), e.groups.Slice(), l.Clips.Slice()
	at := uint32(e.caretCmd - 1)
	natives, scrolls, scrollers := e.natives.Slice(), e.scrolled.Slice(), e.scrollers.Slice()
	slices.Sort(natives)
	rect := func(c *Cmd) [4]int32 {
		r := [4]int32{c.X, c.Y, c.X + c.W, c.Y + c.H}
		if c.Clip != 0 {
			k := clips[c.Clip-1]
			r = [4]int32{max(r[0], k.X0), max(r[1], k.Y0), min(r[2], k.X1), min(r[3], k.Y1)}
		}
		return r
	}
	// laidOut is rectangle b of command i within its overflow clip as laid
	// out, for those that draw nothing, whose clip ordering leaves as it
	// was.
	laidOut := func(i uint32, b [4]int32) [4]int32 {
		if int(i) < len(inClip) && inClip[i] != 0 {
			k := &cmds[inClip[i]-1]
			b = [4]int32{max(b[0], k.X), max(b[1], k.Y), min(b[2], k.X+k.W), min(b[3], k.Y+k.H)}
		}
		return b
	}
	// layerOf is the group of the nearest box with a layer of its own
	// that command i is painted in, the page's 0.
	layerOf := func(i uint32) uint32 {
		r, _ := slices.BinarySearchFunc(runs, i+1, func(r run, i uint32) int { return cmp.Compare(r.start, i) })
		if r == 0 {
			return 0
		}
		g := runs[r-1].key / nPhases
		for g != 0 {
			gr := &groups[g]
			if gr.pos || gr.phase == phasePos || gr.phase == phaseNeg || gr.alpha != 255 || gr.comp ||
				gr.xform != 0 || gr.mask != 0 || gr.backdrop != 0 {
				break
			}
			g = gr.parent
		}
		return g
	}
	cc := &cmds[at]
	caret := laidOut(at, [4]int32{cc.X, cc.Y, cc.X + cc.W, cc.Y + cc.H})
	// The layers over the caret's, the last on top, and the glyphs each
	// draws.
	var over []caretLayer
	var glyphs [][]uint32
	none := caretLayer{bounds: [4]int32{1 << 30, 1 << 30, -1 << 30, -1 << 30}, onOpaque: true}
	chunk := none
	var inChunk []uint32
	key := [2]uint32{^uint32(0), 0}
	flush := func() {
		if chunk.bounds[0] >= chunk.bounds[2] {
			return
		}
		// The layer over the caret's the chunk goes in, if any: the last
		// that takes it, or a new one over one it reaches first.
		in := -1
		for k := len(over) - 1; k >= 0 && in < 0; k-- {
			switch {
			case over[k].merge(&chunk):
				in = k
			case overlap(over[k].bounds, chunk.bounds):
				in = len(over)
			}
		}
		if in < 0 && overlap(caret, chunk.bounds) {
			in = len(over)
		}
		if in == len(over) {
			over, glyphs = append(over, chunk), append(glyphs, nil)
		}
		if in >= 0 {
			glyphs[in] = append(glyphs[in], inChunk...)
		}
		chunk, inChunk = none, inChunk[:0]
	}
	after := false
	for _, r := range l.Order.Slice() {
		for i := r.Lo; i < r.Hi; i++ {
			c := &cmds[i]
			if !after {
				after = i == at
				continue
			}
			switch c.Kind {
			case CmdLayer, CmdLayerEnd, CmdXform, CmdBackdrop:
				flush()
				key[0] = ^uint32(0)
				continue
			}
			word := c.Kind == CmdBox && e.doc.Kind(dom.Ref(c.Mask)) == dom.KindText && l.Words.At(int(c.Color>>2)).Kind == WordText
			if !c.Draws() && !word {
				continue
			}
			var b [4]int32
			if word {
				b = laidOut(i, [4]int32{c.X, c.Y, c.X + c.W, c.Y + c.H})
			} else {
				b = rect(c)
			}
			if b[0] >= b[2] || b[1] >= b[3] {
				continue
			}
			k := [2]uint32{layerOf(i), c.Clip}
			if int(i) < len(inClip) {
				k[1] = inClip[i]
			}
			sc, _ := slices.BinarySearchFunc(scrolls, i+1, func(r scrolled, i uint32) int { return cmp.Compare(r.lo, i) })
			if sc--; sc >= 0 && i >= scrolls[sc].hi {
				sc = -1
			}
			if sc >= 0 {
				k[1] = 1<<31 | uint32(sc)
			}
			if k != key {
				flush()
				key = k
			}
			chunk.bounds = spanRect(chunk.bounds, b)
			if int(i) < len(inClip) && inClip[i] != 0 {
				if _, ok := slices.BinarySearch(scrollers, inClip[i]-1); ok {
					m := &cmds[inClip[i]-1]
					chunk.bounds = [4]int32{m.X, m.Y, m.X + m.W, m.Y + m.H}
				}
			}
			if sc >= 0 {
				r := &scrolls[sc]
				m := &cmds[r.at]
				x, y := float32(m.X)+math.Float32frombits(m.Color), float32(m.Y)+math.Float32frombits(uint32(m.Mask))
				chunk.bounds = [4]int32{snap(x), snap(y), snap(x + r.w), snap(y + r.h)}
			}
			if e.takeIn(&chunk, c, i, b, natives) {
				inChunk = append(inChunk, i)
			}
		}
	}
	flush()
	for k := range over {
		if over[k].lcd() {
			continue
		}
		for _, i := range glyphs[k] {
			switch c := &cmds[i]; c.Kind {
			case CmdGlyphLCD:
				c.Kind = CmdGlyphGray
			case CmdGlyphLCDMask:
				c.Kind = CmdGlyphGrayMask
			}
		}
	}
}

// takeIn adds to chunk what command c, stream index i, drawn over b,
// knows to be opaque and the text it draws: what Blink knows of a paint
// chunk, which knows a native control's background to be opaque within
// its rounded corners only, natives sorted. It reports whether c is a
// glyph.
func (e *engine) takeIn(chunk *caretLayer, c *Cmd, i uint32, b [4]int32, natives []uint32) bool {
	switch c.Kind {
	case CmdRect:
		if _, ok := slices.BinarySearch(natives, i); ok {
			b = [4]int32{b[0] + 1, b[1] + 1, b[2] - 1, b[3] - 1}
		}
		if c.Color>>24 == 0xff {
			chunk.opaque = coveredRect(chunk.opaque, b)
		}
	case CmdShape:
		// Blink knows the rectangle a rounded one keeps 0.3 of each
		// radius clear of to be opaque.
		if sh := (*Shape)(e.mem.Ptr(c.Mask)); c.Color>>24 == 0xff && sh.Hole == 0 && sh.Sides == 0 && sh.Fill == 0 {
			r := &sh.R
			in := func(a, b float32) int32 { return int32(math.Ceil(float64(0.3 * max(a, b)))) }
			o := [4]int32{c.X + in(r[0][0], r[3][0]), c.Y + in(r[0][1], r[1][1]), c.X + c.W - in(r[1][0], r[2][0]), c.Y + c.H - in(r[2][1], r[3][1])}
			if o[0] < o[2] && o[1] < o[3] {
				chunk.opaque = coveredRect(chunk.opaque, o)
			}
		}
	case CmdBox:
		chunk.text = true
		chunk.onOpaque = chunk.onOpaque && containsRect(chunk.opaque, b)
	case CmdGlyph, CmdGlyphLCD, CmdGlyphLCDMask, CmdGlyphGray, CmdGlyphGrayMask, CmdGlyphColor:
		ink := [4]int32{b[0] + 1, b[1] + 1, b[2] - 1, b[3] - 1}
		if c.Kind == CmdGlyphColor {
			ink = b
		}
		chunk.text = true
		chunk.onOpaque = chunk.onOpaque && containsRect(chunk.opaque, ink)
		return true
	}
	return false
}

// overlap reports whether rectangles a and b, x0, y0, x1, y1, share an
// area.
func overlap(a, b [4]int32) bool { return a[0] < b[2] && b[0] < a[2] && a[1] < b[3] && b[1] < a[3] }

func spanRect(a, b [4]int32) [4]int32 {
	return [4]int32{min(a[0], b[0]), min(a[1], b[1]), max(a[2], b[2]), max(a[3], b[3])}
}

func rectArea(r [4]int32) int64 { return int64(max(r[2]-r[0], 0)) * int64(max(r[3]-r[1], 0)) }

// containsRect reports whether a holds all of b.
func containsRect(a, b [4]int32) bool {
	return a[0] <= b[0] && a[1] <= b[1] && b[2] <= a[2] && b[3] <= a[3] && a[0] < a[2] && a[1] < a[3]
}

// coveredRect is the largest rectangle a and b together cover, of
// themselves and their intersection stretched across both.
func coveredRect(a, b [4]int32) [4]int32 {
	m := a
	if rectArea(b) > rectArea(m) {
		m = b
	}
	i := [4]int32{max(a[0], b[0]), max(a[1], b[1]), min(a[2], b[2]), min(a[3], b[3])}
	if i[0] > i[2] || i[1] > i[3] {
		return m
	}
	for _, r := range [2][4]int32{{i[0], min(a[1], b[1]), i[2], max(a[3], b[3])}, {min(a[0], b[0]), i[1], max(a[2], b[2]), i[3]}} {
		if rectArea(r) > rectArea(m) {
			m = r
		}
	}
	return m
}
