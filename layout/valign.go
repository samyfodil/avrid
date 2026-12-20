package layout

import (
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/style"
)

// vbox is an inline box on a line whose vertical-align places it once the
// content it aligns to is measured, as Blink places it when the box, or
// the one it aligns in, ends (InlineLayoutStateStack::ApplyBaselineShift):
// text-top, text-bottom and middle by its parent box, top and bottom by the
// nearest top or bottom box around it, or the line.
type vbox struct {
	style, parent pagemem.Ref // its style and its parent box's
	up            uint8       // 1 + the nearest such box around it, 0 for the line
	anchor        uint8       // 1 + the box it aligns in: up, or for top and bottom the nearest top or bottom box around it
	// asc and desc are its content's extent above and below its baseline,
	// and adj how far that content moves from where style shifts put it.
	asc, desc, adj float32
}

// vref is the style of content in vbox vb, whose shift was shift before
// the line moved it.
type vref struct {
	ref   pagemem.Ref
	vb    uint8
	shift float32
}

func lineAligned(v style.VAlign) bool {
	switch v {
	case style.VTop, style.VBottom, style.VTextTop, style.VTextBottom, style.VMiddle:
		return true
	}
	return false
}

func edgeAligned(v style.VAlign) bool { return v == style.VTop || v == style.VBottom }

// alignBoxes finds the inline boxes on the line of frags, in logical order,
// whose vertical-align is lineAligned, and gives each frag in vb the
// nearest one around it. It reports whether there are any.
func (e *engine) alignBoxes(l *liner, frags []frag, cref pagemem.Ref) bool {
	found := false
	for i := l.spanBase; i < e.spans.Len() && !found; i++ {
		found = lineAligned(e.style(e.spans.At(i).style).VAlign)
	}
	for i := 0; i < len(frags) && !found; i++ {
		found = frags[i].kind == itemOpen && lineAligned(e.style(frags[i].style).VAlign)
	}
	if !found {
		return false
	}
	e.vbox, e.vref = e.vbox[:0], e.vref[:0]
	type open = struct {
		ref pagemem.Ref
		vb  uint8
	}
	var stack [16]open
	n := 0
	inner := func() open {
		if n == 0 {
			return open{cref, 0}
		}
		return stack[min(n, len(stack))-1]
	}
	push := func(ref pagemem.Ref) {
		o := inner()
		vb := o.vb
		if s := e.style(ref); lineAligned(s.VAlign) && len(e.vbox) < 255 {
			anchor := vb
			if edgeAligned(s.VAlign) {
				for anchor != 0 && !edgeAligned(e.style(e.vbox[anchor-1].style).VAlign) {
					anchor = e.vbox[anchor-1].up
				}
			}
			e.vbox = append(e.vbox, vbox{style: ref, parent: o.ref, up: vb, anchor: anchor, asc: negInf, desc: negInf})
			vb = uint8(len(e.vbox))
		}
		e.addVref(ref, vb)
		if n < len(stack) {
			stack[n] = open{ref, vb}
		}
		n++
	}
	for i := l.spanBase; i < e.spans.Len(); i++ {
		push(e.spans.At(i).style)
	}
	for i := range frags {
		f := &frags[i]
		if f.kind == itemOpen {
			push(f.style)
		}
		f.vb = inner().vb
		switch f.kind {
		case itemClose:
			n = max(n-1, 0)
		case itemOpen:
		default:
			// A space stored after the word that follows it is in the box
			// whose style it has, which may have ended.
			if f.kind != itemAtomic {
				f.vb = e.vrefIn(f.style, stack[:min(n, len(stack))])
			}
			e.addVref(f.style, f.vb)
		}
	}
	return true
}

// vrefIn is the vbox around content of style ref: that of the innermost
// box open of that style, else of the first that was, else none.
func (e *engine) vrefIn(ref pagemem.Ref, open []struct {
	ref pagemem.Ref
	vb  uint8
}) uint8 {
	for k := len(open) - 1; k >= 0; k-- {
		if open[k].ref == ref {
			return open[k].vb
		}
	}
	for _, r := range e.vref {
		if r.ref == ref {
			return r.vb
		}
	}
	return 0
}

func (e *engine) addVref(ref pagemem.Ref, vb uint8) {
	if vb == 0 {
		return
	}
	for i := range e.vref {
		if e.vref[i].ref == ref {
			return
		}
	}
	e.vref = append(e.vref, vref{ref: ref, vb: vb})
}

// alignSwitch moves the line's measure from the content of box cur to that
// of box to, 0 for the line itself, whose extent it keeps in line, and
// returns the shift to's content is measured from.
func (e *engine) alignSwitch(cur, to uint8, above, below *float32, line *[2]float32) float32 {
	if cur == 0 {
		line[0], line[1] = *above, *below
	} else {
		b := &e.vbox[cur-1]
		b.asc, b.desc = *above, *below
	}
	if to == 0 {
		*above, *below = line[0], line[1]
		return 0
	}
	b := &e.vbox[to-1]
	*above, *below = b.asc, b.desc
	return e.style(b.style).Shift
}

// alignNested places the boxes alignBoxes found in one another, deepest
// first, and adds those the line holds, but for its top and bottom ones,
// to its extent above and below its baseline. It returns how tall the
// tallest of the line's top and bottom boxes are.
func (e *engine) alignNested(above, below *float32) (topH, bottomH float32) {
	for k := len(e.vbox) - 1; k >= 0; k-- {
		b := &e.vbox[k]
		if b.asc == negInf || b.desc == negInf {
			b.asc, b.desc = 0, 0
		}
		e.alignEdges(uint8(k+1), &b.asc, &b.desc)
		bs := e.style(b.style)
		if edgeAligned(bs.VAlign) {
			if b.anchor == 0 && bs.VAlign == style.VTop {
				topH = max(topH, b.asc+b.desc)
			} else if b.anchor == 0 {
				bottomH = max(bottomH, b.asc+b.desc)
			}
			continue
		}
		ps := e.style(b.parent)
		switch bs.VAlign {
		case style.VTextTop:
			asc, _, _ := e.vmetrics(ps)
			b.adj = b.asc - asc
		case style.VTextBottom:
			_, desc, _ := e.vmetrics(ps)
			b.adj = desc - b.desc
		default:
			b.adj = luHalf(b.asc-b.desc) - e.halfX(ps)
		}
		off := bs.Shift + b.adj
		ua, ub := above, below
		if b.up != 0 {
			u := &e.vbox[b.up-1]
			off -= e.style(u.style).Shift
			ua, ub = &u.asc, &u.desc
		}
		*ua, *ub = max(*ua, b.asc-off), max(*ub, b.desc+off)
	}
	return topH, bottomH
}

// alignEdges places the top and bottom boxes that align in box t, whose
// content is above and below its baseline, at the edges of that content,
// which they extend if taller, as Blink's MetricsForTopAndBottomAlign has
// it.
func (e *engine) alignEdges(t uint8, above, below *float32) {
	ma, md := *above, *below
	for c := int(t); c < len(e.vbox); c++ {
		b := &e.vbox[c]
		v := e.style(b.style).VAlign
		if b.anchor != t || !edgeAligned(v) || b.asc+b.desc <= ma+md {
			continue
		}
		if v == style.VTop {
			ma, md = *above, b.asc+b.desc-*above
		} else {
			ma, md = b.asc+b.desc-*below, *below
		}
	}
	for c := int(t); c < len(e.vbox); c++ {
		b := &e.vbox[c]
		v := e.style(b.style).VAlign
		if b.anchor != t || !edgeAligned(v) {
			continue
		}
		if v == style.VTop {
			b.adj = b.asc - ma
		} else {
			b.adj = md - b.desc
		}
		*above, *below = max(*above, b.asc-b.adj), max(*below, b.desc+b.adj)
	}
}

// alignToLine places the line's top and bottom boxes at its edges, above and
// below its baseline, then moves the content of every box found by how far
// it and the boxes it aligns in moved, until alignRestore.
func (e *engine) alignToLine(above, below float32) {
	for k := range e.vbox {
		b := &e.vbox[k]
		switch v := e.style(b.style).VAlign; {
		case b.anchor != 0:
			b.adj += e.vbox[b.anchor-1].adj
		case v == style.VTop:
			b.adj = b.asc - above
		case v == style.VBottom:
			b.adj = below - b.desc
		}
	}
	for i := range e.vref {
		r := &e.vref[i]
		s := e.style(r.ref)
		r.shift = s.Shift
		s.Shift += e.vbox[r.vb-1].adj
	}
}

func (e *engine) alignRestore() {
	for _, r := range e.vref {
		e.style(r.ref).Shift = r.shift
	}
}
