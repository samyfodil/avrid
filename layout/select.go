package layout

import (
	"math"
	"unicode/utf8"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/style"
)

// The colors Chrome paints a selection in: its background and the text
// in it. The background is the highlight color, #3367d1, as Blink blends
// it with white: rgba(0, 65, 197, 0.8), the least transparent color of
// those it tries that looks like it over white, which shows what is under
// it through.
const (
	selBackground = 0xccc54100
	selText       = 0xffffffff
)

// Selection is what is selected in the focused text field, in bytes of
// its value: [Start, End), with the caret at Caret, Start or End. Scroll
// is how far a text input's line is scrolled left, px, which with Reveal
// changes to show the caret, as after the user moved it.
type Selection struct {
	On                bool
	Start, End, Caret int32
	Scroll            float32
	Reveal            bool
	// Away is set while the field has focus and the document's selection
	// is elsewhere: it shows neither caret nor highlight.
	Away bool
}

// Stop is where the caret is drawn before byte Off of the focused text
// field's value: its left edge X and top Y from the corner of the
// field's border box, H high. RTL is set where the text it is in runs
// right to left.
type Stop struct {
	Off     int32
	X, Y, H float32
	RTL     bool
}

// selPen is the caret's x before byte off of a run of text.
type selPen struct {
	off int32
	x   float32
}

// selRun is a text node of the focused text area, at byte off of its
// value.
type selRun struct {
	ref pagemem.Ref
	n   uint32
	off int32
}

// selField reports whether text field n is the focused one, which shows
// the selection.
func (e *engine) selField(n dom.Ref) bool {
	return e.sel.On && n == e.focus
}

// pensOf is the caret's x before each character of t drawn from x, in
// order of offset, then after its last: within a cluster of several, the
// cluster's advance is shared out evenly.
func (e *engine) pensOf(t []byte, s *style.Style, x float32, rtl bool, ctx uint8) []selPen {
	if rtl {
		t = e.mirrored(t)
	}
	return e.pensFrom(e.shapeText(t, s, rtl, ctx), t, x, rtl)
}

// pensFrom is pensOf with t's glyphs gs.
func (e *engine) pensFrom(gs []shaped, t []byte, x float32, rtl bool) []selPen {
	e.resetPens()
	var total float32
	for i := range gs {
		total += gs[i].adv
	}
	// at is the caret's x before a glyph after glyphs that advance prefix.
	at := func(prefix float32) float32 {
		if rtl {
			return x + total - prefix
		}
		return x + prefix
	}
	// Each cluster's start, then the end: the characters of a cluster
	// share its advance.
	prev, prevX := int32(-1), float32(0)
	next := func(off int32, px float32) {
		if prev >= 0 {
			k := utf8.RuneCount(t[prev:off])
			for i, o := 0, int(prev); o < int(off); i++ {
				e.selPens.Push(selPen{int32(o), prevX + (px-prevX)*float32(i)/float32(k)})
				_, sz := utf8.DecodeRune(t[o:])
				o += sz
			}
		}
		prev, prevX = off, px
	}
	var prefix float32
	for i := range gs {
		if c := gs[i].cluster; c > prev && int(c) < len(t) {
			if prev < 0 && c > 0 {
				next(0, at(0))
			}
			next(c, at(prefix))
		}
		prefix += gs[i].adv
	}
	if prev < 0 && len(t) > 0 {
		next(0, at(0))
	}
	next(int32(len(t)), at(total))
	e.selPens.Push(selPen{int32(len(t)), prevX})
	return e.selPens.Slice()
}

func (e *engine) resetPens() {
	if e.selPens.Cap() == 0 {
		e.selPens = pagemem.NewVec[selPen](e.scratch, 64)
	}
	e.selPens.Truncate(0)
}

// penAt is the pen of pens before byte off, or the last before it.
func penAt(pens []selPen, off int32) float32 {
	x := pens[0].x
	for _, p := range pens {
		if p.off > off {
			break
		}
		x = p.x
	}
	return x
}

// selSpan is the part [a, b) of the selection in the run of bytes [lo, hi)
// of the field's value, in bytes of the run.
func (e *engine) selSpan(lo, hi int32) (a, b int32, ok bool) {
	sel := &e.sel
	a, b = max(sel.Start, lo), min(sel.End, hi)
	return a - lo, b - lo, a < b
}

// selGlyphs draws text t with its pen at (x, baseline) as Chrome paints a
// selection in a text: all its glyphs in their color outside the
// highlight's rectangle clip, then those of characters in bytes [a, b) of
// it in the selection's text color inside it. It returns the pen after it.
//
// Chrome paints the glyphs not selected whole before the highlight, which
// they then show through where they reach into it; these leave it out.
func (e *engine) selGlyphs(t []byte, s *style.Style, x, baseline float32, rtl bool, ctx uint8, a, b int32, clip [4]int32) float32 {
	if rtl {
		t = e.mirrored(t)
	}
	gs := e.shapeText(t, s, rtl, ctx)
	each := func(fn func(gl *shaped, pen float32)) float32 {
		pen := x
		if !rtl {
			for i := range gs {
				fn(&gs[i], pen)
				pen += gs[i].adv
			}
			return pen
		}
		for i := len(gs) - 1; i >= 0; i-- {
			fn(&gs[i], pen)
			pen += gs[i].adv
		}
		return pen
	}
	clipped := func(r [4]int32, fn func(gl *shaped, pen float32)) {
		if r[2] <= r[0] || r[3] <= r[1] {
			return
		}
		saved := e.list.clip
		k := e.list.Cmds.At(e.list.openClip(uint32(e.xformRec)))
		k.X, k.Y, k.W, k.H = r[0], r[1], r[2]-r[0], r[3]-r[1]
		each(fn)
		e.list.clip = saved
	}
	const far = 1 << 24
	x0, y0, x1, y1 := clip[0], clip[1], clip[2], clip[3]
	color := func(gl *shaped, pen float32) { e.drawGlyph(gl, s, pen, baseline, s.Color, 0) }
	for _, r := range [4][4]int32{{-far, -far, x0, far}, {x1, -far, far, far}, {x0, -far, x1, y0}, {x0, y1, x1, far}} {
		clipped(r, color)
	}
	clipped(clip, func(gl *shaped, pen float32) {
		if a <= gl.cluster && gl.cluster < b {
			e.drawGlyph(gl, s, pen, baseline, selText, 0)
		}
	})
	return each(func(*shaped, float32) {})
}

// highlight fills the selection's background over [x0, x1)×[y, y+h),
// snapped to pixels, and returns that rectangle.
func (e *engine) highlight(x0, x1, y, h float32) [4]int32 {
	r := [4]int32{snap(x0), snap(y), snap(x1), snap(y + h)}
	if r[2] > r[0] && r[3] > r[1] {
		e.list.add(CmdRect, r[0], r[1], r[2]-r[0], r[3]-r[1], selBackground, 0)
	}
	return r
}

// stop records a caret stop before byte off of the focused field, for
// a caret at x on a line, or with brk, before a line's forced break; its
// top y, h high; unless laying out to measure. Blink centers the caret on
// x but at a break.
func (e *engine) stop(off int32, x, y, h float32, brk bool) {
	if !brk {
		x -= 0.5
	}
	if !e.dry {
		e.list.Stops.Push(Stop{Off: off, X: x - e.selOrigin[0], Y: y - e.selOrigin[1], H: h})
	}
}

// stopDir marks the stop recorded last as in text that runs right to
// left if rtl.
func (e *engine) stopDir(rtl bool) {
	if !e.dry {
		e.list.Stops.At(e.list.Stops.Len() - 1).RTL = rtl
	}
}

// caretStop is the stop the caret is drawn at before byte off: the last
// one recorded there, as the caret at a line's wrap is at the start of
// the next line, or the last before it.
func (e *engine) caretStop(off int32) (Stop, bool) {
	var best Stop
	found := false
	for _, s := range e.list.Stops.Slice() {
		if s.Off <= off && (!found || s.Off >= best.Off) {
			best, found = s, true
		}
	}
	return best, found
}

// inputSel draws the text of focused text input n, its value t in style
// ts with its pen at x on baseline b, with the selection and its caret,
// and records its caret stops, its line scrolled to keep the caret in
// [cx, cx+cw) if the selection says to reveal it. The line's box is
// lineTop, lh high; (ox, oy) is the field's border box's corner and caret
// the caret's top and height. A password's t is its bullets, one for each
// character of value.
func (e *engine) inputSel(n dom.Ref, t, value []byte, ts *style.Style, cx, cw, b, lineTop, lh, ox, oy float32, caret [2]float32) {
	sel := &e.sel
	e.selOrigin = [2]float32{ox, oy}
	if !e.dry {
		e.list.Stops.Truncate(0)
	}
	// The value's offsets of t's: the same unless t is bullets.
	toValue := func(o int32) int32 { return o }
	fromValue := func(o int32) int32 { return o }
	if value != nil {
		toValue = func(o int32) int32 {
			k, i := o/3, 0
			for ; k > 0 && i < len(value); k-- {
				_, sz := utf8.DecodeRune(value[i:])
				i += sz
			}
			return int32(i)
		}
		fromValue = func(o int32) int32 { return 3 * int32(utf8.RuneCount(value[:min(int(o), len(value))])) }
	}
	// The line is laid out in the runs the bidi algorithm makes of it, a
	// password's of its bullets, in the field's direction.
	rtl := ts.RTL()
	sp := e.fieldSpans(t, rtl)
	one := [1]fieldSpan{{0, uint32(len(t)), 0}}
	if sp == nil {
		sp = one[:]
	}
	w := ceil64(e.fieldLine(t, sp, ts))
	o := fieldAlign(ts, cw, w)
	cl := caretLeft(ts, cw, o, w, o+e.fieldCaretX(sp, fromValue(sel.Caret), rtl))
	// The line scrolls as far as it overflows the box, an overflowing
	// right-to-left one from its end, to bring the caret into view if the
	// selection says to reveal it.
	lo, hi := float32(0), max(float32(math.Round(float64(o+w-cw))), 0)
	if rtl {
		lo, hi = min(-float32(math.Round(float64(-o))), 0), 0
	}
	scroll := min(max(sel.Scroll, lo), hi)
	if sel.Reveal {
		if cl < scroll {
			scroll = cl
		}
		if cl+1 > scroll+cw {
			scroll = cl + 1 - cw
		}
		scroll = min(max(scroll, lo), hi)
	}
	if !e.dry {
		e.list.Scroll = scroll
	}
	x := cx + o - scroll
	for _, p := range e.fpens.Slice() {
		k, o := fieldCaret(sp, uint32(p.off), rtl)
		e.stop(toValue(p.off), x+penAt(e.runPens(k), int32(o)), caret[0], caret[1], false)
		e.stopDir(sp[k].level&1 != 0)
	}
	// Each run paints its part of the selection, as Blink paints a text
	// fragment's.
	a, z := fromValue(sel.Start), fromValue(sel.End)
	for k, r := range sp {
		seg, bx, odd := t[r.lo:r.hi], x+e.fboxes.At(k).x, r.level&1 != 0
		if lo, hi := max(a, int32(r.lo)), min(z, int32(r.hi)); lo < hi {
			// Blink's FragmentItem::LocalRect widens it to LayoutUnits
			// in the fragment.
			pens, rx := e.runPens(k), e.fboxes.At(k).x
			pa, pz := penAt(pens, lo)-rx, penAt(pens, hi)-rx
			rx += x
			rect := e.highlight(rx+floor64(min(pa, pz)), rx+ceil64(max(pa, pz)), lineTop, lh)
			e.selGlyphs(seg, ts, bx, b, odd, 0, lo-int32(r.lo), hi-int32(r.lo), rect)
		} else {
			e.textDir(seg, ts, bx, b, odd, 0)
		}
	}
	if sel.Start == sel.End && e.editing(n) {
		e.caret(ts, cx+cl-scroll, caret[0], caret[1])
	}
}

// selOffset is the offset in the focused text area's value of byte ref
// of its text, or -1.
func (e *engine) selOffset(ref pagemem.Ref) int32 {
	for _, r := range e.selRuns.Slice() {
		if ref >= r.ref && ref <= r.ref+pagemem.Ref(r.n) {
			return r.off + int32(ref-r.ref)
		}
	}
	return -1
}

// fragRange is the bytes [lo, hi) of the focused text area's value that
// word, space or tab f is.
func (e *engine) fragRange(f *frag) (lo, hi int32, ok bool) {
	var ref pagemem.Ref
	var n uint32
	switch f.kind {
	case itemWord:
		ref, n = f.text, f.n
	case itemSpace:
		it := e.items.At(int(f.src))
		ref, n = it.text, it.n
	case itemTab:
		ref, n = e.items.At(int(f.src)).text, 1
	default:
		return 0, 0, false
	}
	if ref == 0 {
		return 0, 0, false
	}
	if lo = e.selOffset(ref); lo < 0 {
		return 0, 0, false
	}
	return lo, lo + int32(n), true
}

// fragSel is the part [a, b) of the selection in word f, in bytes of it,
// if on a line of the focused text area (in).
func (e *engine) fragSel(f *frag, in bool) (a, b int32, ok bool) {
	if !in || f.kind != itemWord {
		return 0, 0, false
	}
	lo, hi, ok := e.fragRange(f)
	if !ok {
		return 0, 0, false
	}
	return e.selSpan(lo, hi)
}

// lineSel records the caret stops of line l of the focused text area,
// its fragments placed from dx on baseline exact in a paragraph of
// direction rtl, its box from top, h high, and fills its part of the
// selection's highlight, which a selected forced break at its end widens
// by a space. Each fragment's highlight rectangle, less the break's,
// which its selected glyphs are clipped to, is in the engine's selClips.
func (e *engine) lineSel(l *liner, frags []frag, dx, exact, top, h float32, rtl bool) {
	sel := &e.sel
	if e.fboxes.Cap() == 0 {
		e.fboxes = pagemem.NewVec[fieldBox](e.scratch, 8)
		e.fpens = pagemem.NewVec[selPen](e.scratch, 64)
	}
	if e.fspans.Cap() == 0 {
		e.fspans = pagemem.NewVec[fieldSpan](e.scratch, 8)
	}
	if e.selClips.Cap() == 0 {
		e.selClips = pagemem.NewVec[[4]int32](e.scratch, 64)
	}
	e.fboxes.Truncate(0)
	e.fpens.Truncate(0)
	e.fspans.Truncate(0)
	e.selClips.Truncate(0)
	for range frags {
		e.selClips.Push([4]int32{})
	}
	end := dx
	for i := range frags {
		f := &frags[i]
		lo, hi, ok := e.fragRange(f)
		if !ok {
			continue
		}
		fx := dx + f.x
		end = max(end, fx+f.w)
		p0 := int32(e.fpens.Len())
		if f.kind == itemWord {
			for _, p := range e.pensOf(e.bytes(f.text, f.n), e.style(f.style), fx, f.level&1 != 0, f.ctx) {
				e.fpens.Push(selPen{lo + p.off, p.x})
			}
		} else {
			for k := int32(0); k <= hi-lo; k++ {
				dx := f.w * float32(k) / float32(hi-lo)
				if f.level&1 != 0 {
					dx = f.w - dx
				}
				e.fpens.Push(selPen{lo + k, fx + dx})
			}
		}
		e.fspans.Push(fieldSpan{uint32(lo), uint32(hi), f.level})
		e.fboxes.Push(fieldBox{fx, p0, int32(e.fpens.Len()), int32(i)})
	}
	// The caret at each offset is where it is in a text field's line of
	// the same runs, its fragments
	// in visual order.
	sp, bs := e.fspans.Slice(), e.fboxes.Slice()
	for i := 1; i < len(bs); i++ {
		for j := i; j > 0 && bs[j].x < bs[j-1].x; j-- {
			bs[j], bs[j-1] = bs[j-1], bs[j]
			sp[j], sp[j-1] = sp[j-1], sp[j]
		}
	}
	for _, p := range e.fpens.Slice() {
		k, o := fieldCaret(sp, uint32(p.off), rtl)
		ct, ch := e.caretBox(e.style(frags[e.fboxes.At(k).i].style), exact)
		e.stop(p.off, penAt(e.runPens(k), int32(o)), ct, ch, false)
		e.stopDir(sp[k].level&1 != 0)
	}
	// Each fragment paints its part of the selection, in LayoutUnits
	// from the left of the run of its level it is in, as Blink's
	// FragmentItem::LocalRect gives it for the run's item; parts that
	// meet paint as one.
	x0, x1, from := float32(negInf), float32(negInf), 0
	flush := func(to int) {
		if x0 == negInf || x0 >= x1 {
			return
		}
		r := e.highlight(x0, x1, top, h)
		for k := from; k < min(to, len(bs)); k++ {
			*e.selClips.At(int(bs[k].i)) = r
		}
	}
	grow := func(k int, a, b float32) {
		if x0 != negInf && a <= x1 && b >= x0 {
			x0, x1 = min(x0, a), max(x1, b)
			return
		}
		flush(k)
		x0, x1, from = a, b, k
	}
	for k, r := range sp {
		if a, b, ok := e.selSpan(int32(r.lo), int32(r.hi)); ok {
			left := k
			for left > 0 && sp[left-1].level == r.level {
				left--
			}
			rx := bs[left].x
			pens := e.runPens(k)
			pa, pb := penAt(pens, int32(r.lo)+a)-rx, penAt(pens, int32(r.lo)+b)-rx
			grow(k, rx+floor64(min(pa, pb)), rx+ceil64(max(pa, pb)))
		}
	}
	spaced := false
	if l.hasSpace && !e.style(l.space.style).WhiteSpace.Collapse() {
		// Preserved spaces ending the line hang past its last word, so
		// the line does not place them; their stops are there all the
		// same, clamped into the line as caret_rect.cc's
		// ComputeLocalCaretRectAtTextOffset clamps the caret.
		if lo, hi, ok := e.fragRange(&l.space); ok && hi > lo {
			right := max(l.x+l.w-1, end)
			e.resetPens()
			for k := int32(0); k <= hi-lo; k++ {
				e.selPens.Push(selPen{k, min(end+l.space.w*float32(k)/float32(hi-lo), right)})
			}
			pens := e.selPens.Slice()
			ct, ch := e.caretBox(e.style(l.space.style), exact)
			for _, p := range pens {
				e.stop(lo+p.off, p.x, ct, ch, false)
			}
			if a, b, ok := e.selSpan(lo, hi); ok {
				pa, pb := penAt(pens, a), penAt(pens, b)
				grow(len(bs), min(pa, pb), max(pa, pb))
			}
			end, spaced = pens[len(pens)-1].x, true
		}
	}
	flush(len(bs))
	if l.brk != 0 {
		it := e.items.At(int(l.brk - 1))
		if o := e.selOffset(it.text); it.text != 0 && o >= 0 {
			if !spaced {
				ct, ch := e.caretBox(e.style(it.style), exact)
				e.stop(o, end, ct, ch, true)
			}
			if sel.Start <= o && o < sel.End {
				e.highlight(end, end+e.spaceWidth(e.style(it.style)), top, h)
			}
		}
	}
	e.selBottom = top + h
	e.selBase = exact - top
}

// areaSel starts laying out focused text area n, its border box's corner
// at (ox, oy): the offset of each of its texts in its value.
func (e *engine) areaSel(n dom.Ref, ox, oy float32) {
	d := e.doc
	e.selOrigin = [2]float32{ox, oy}
	if !e.dry {
		e.list.Stops.Truncate(0)
	}
	e.selRuns.Truncate(0)
	e.selBottom = negInf
	if vn := d.ValueText(n); vn != 0 {
		ref, k := d.DataRef(vn)
		e.selRuns.Push(selRun{ref: ref, n: k})
		return
	}
	var off int32
	for c := d.FirstChild(n); c != 0; c = d.Next(c) {
		if d.Kind(c) == dom.KindText {
			ref, k := d.DataRef(c)
			e.selRuns.Push(selRun{ref: ref, n: k, off: off})
			off += int32(k)
		}
	}
}

// areaCaret ends laying out focused text area n in style s, its content
// from (cx, cy): a stop at the start of the line after a last forced
// break or of an empty text area, then the caret.
func (e *engine) areaCaret(n dom.Ref, s *style.Style, cx, cy float32) {
	sel := &e.sel
	var length int32
	var last byte
	for _, r := range e.selRuns.Slice() {
		if length += int32(r.n); r.n > 0 {
			last = e.mem.Slice(r.ref, r.n)[r.n-1]
		}
	}
	a, d, lh := e.vmetrics(s)
	switch {
	case e.selBottom == negInf:
		// Blink centers the caret in an empty field's line.
		e.stop(0, cx, cy+(lh-a-d)/2, a+d, false)
	case last == '\n':
		ct, ch := e.caretBox(s, e.selBottom+e.selBase)
		e.stop(length, cx, ct, ch, true)
	}
	if sel.Start != sel.End || !e.editing(n) {
		return
	}
	if st, ok := e.caretStop(sel.Caret); ok {
		e.caret(s, e.selOrigin[0]+st.X, e.selOrigin[1]+st.Y, st.H)
	}
}

// emptyCaret draws the caret of the document's selection in an empty
// editing root of style s, whose content box reaches from x, w wide, its
// line from top, as Blink places it: as high as its font, in the middle
// of the line, past the indent at the start of the box, or in its middle
// or at its end as text-align has it.
func (e *engine) emptyCaret(s *style.Style, x, w, top float32) {
	asc, desc, lh := e.vmetrics(s)
	indent := textIndent(s, w)
	rtl := s.RTL()
	end := x + max(w-1, 0)
	cx := x
	switch a := s.Align & style.AlignText; {
	case a == style.AlignCenter:
		cx = x + w/2
		if rtl {
			cx -= indent / 2
		} else {
			cx += indent / 2
		}
	case a == style.AlignRight, a == style.AlignEnd && !rtl, (a == style.AlignStart || a == style.AlignJustify) && rtl:
		cx = end
		if rtl {
			cx -= indent
		}
	case !rtl:
		cx += indent
	}
	e.caret(s, min(cx, end), top+fixedHalf(lh-asc-desc), asc+desc)
}

// fixedHalf is half of v cut to the 64ths of a px Blink keeps lengths in.
func fixedHalf(v float32) float32 {
	return float32(math.Trunc(float64(v)*32) / 64)
}

// caretBox is the top and height of the caret in text of style s on
// baseline exact: its ascent and descent.
func (e *engine) caretBox(s *style.Style, exact float32) (top, h float32) {
	a, d, _ := e.vmetrics(s)
	return exact - a, a + d
}

// DocSelection is the document's selection as layout paints it: Texts
// are the selected bytes [a, b) of each text node it has some of, and
// [0, 1) of each <br> in it; Ends are the elements whose content's end it
// has, so that their last line's end is selected. Caret is the text node
// or <br> a caret is drawn in, before byte CaretAt, on the line before
// a wrap there with Upstream, or the atomic inline it is drawn before, or
// after if CaretAt is 1, for a collapsed selection in focused editable
// content, or 0.
type DocSelection struct {
	Texts map[dom.Ref][2]int32
	Ends  map[dom.Ref]bool
	// Starts are the elements whose start the selection has, before the
	// last of it that shows.
	Starts   map[dom.Ref]bool
	Caret    dom.Ref
	CaretAt  int32
	Upstream bool
}

// docCaret is where the caret of the document's selection goes in the
// inline content being laid out: x, top, height, its style, and rank, 0
// if nowhere yet, 1 at a word's end that the next line may start from, 2
// if there.
type docCaret struct {
	x, y, h float32
	style   pagemem.Ref
	rank    int
}

// fragNode is the text node word or space f is of and its bytes [lo, hi)
// in it, -1 if not found.
func (e *engine) fragNode(f *frag) (m dom.Ref, lo, hi int32, ok bool) {
	if f.kind != itemWord && f.kind != itemSpace {
		return 0, 0, 0, false
	}
	m = *e.textOf.At(int(f.src))
	if m == 0 || e.doc.Kind(m) != dom.KindText {
		return 0, 0, 0, false
	}
	ref, n := f.text, f.n
	if f.kind == itemSpace {
		it := e.items.At(int(f.src))
		ref, n = it.text, it.n
		if src := *e.collapsedOf.At(int(f.src)); ref == 0 {
			ref, n = pagemem.Ref(src[0]), src[1]
		}
	}
	data, k := e.doc.DataRef(m)
	if ref == 0 || ref < data || ref+pagemem.Ref(n) > data+pagemem.Ref(k) {
		return m, -1, -1, true
	}
	lo = int32(ref - data)
	return m, lo, lo + int32(n), true
}

// fragDocSel is the bytes [a, b) of word f that are selected in the
// document, from its start; whether all of its text fragment is, the run
// of its text node on the line; and the clip of its selected glyphs,
// which its others are drawn outside of, when it has some selected.
func (e *engine) fragDocSel(f *frag, in bool) (a, b int32, whole bool, clip [4]int32, ok bool) {
	if !in || f.kind != itemWord {
		return 0, 0, false, clip, false
	}
	m, lo, hi, ok := e.fragNode(f)
	if !ok {
		return 0, 0, false, clip, false
	}
	r, ok := e.docSel.Texts[m]
	if !ok {
		return 0, 0, false, clip, false
	}
	if k := e.docRunOf(m); k >= 0 {
		r := e.docRuns.At(k)
		whole, clip = r.whole, r.clip
	}
	if lo < 0 {
		return 0, int32(f.n), whole, clip, true
	}
	a, b = max(r[0], lo), min(r[1], hi)
	return a - lo, b - lo, whole, clip, a < b || clip[0] < clip[2]
}

// selOnly draws text t with its pen at (x, baseline) in the selection's
// text color, as Chrome paints a text fragment that is all selected,
// unclipped. It returns the pen after it.
func (e *engine) selOnly(t []byte, s *style.Style, x, baseline float32, rtl bool, ctx uint8) float32 {
	if rtl {
		t = e.mirrored(t)
	}
	gs := e.shapeText(t, s, rtl, ctx)
	pen := x
	for i := range gs {
		k := i
		if rtl {
			k = len(gs) - 1 - i
		}
		e.drawGlyph(&gs[k], s, pen, baseline, selText, 0)
		pen += gs[k].adv
	}
	return pen
}

// docRun is a text fragment of a line as Chrome paints the document's
// selection in it: the words and spaces of text node m on the line, the
// first of them frags[first], its bytes [lo, hi), its highlight from x0
// to x1, whether all of it is selected, and the highlight's rectangle
// once drawn, which its selected glyphs are clipped to.
type docRun struct {
	m      dom.Ref
	first  int
	lo, hi int32
	x0, x1 float32
	whole  bool
	clip   [4]int32
}

func (r *docRun) grow(a, b float32) {
	if r.x0 == negInf {
		r.x0, r.x1 = a, b
		return
	}
	r.x0, r.x1 = min(r.x0, a), max(r.x1, b)
}

// docLineSel lays out the document's selection on line l, its frags
// placed from dx on baseline exact, its box from top, h high, as Chrome
// paints it: in each text fragment, from the caret's place before its
// first selected character to after its last, a space wider where the
// line's end is selected after it, the line box high, in whole pixels,
// drawn before the fragment's text; or a space at the end, drawn after
// the line's text, for a forced break or an end with no text before it.
// It notes where the caret goes on the line.
func (e *engine) docLineSel(l *liner, frags []frag, dx, exact, top, h float32) {
	sel := e.docSel
	if e.docRuns.Cap() == 0 {
		e.docRuns = pagemem.NewVec[docRun](e.scratch, 8)
	}
	e.docRuns.Truncate(0)
	e.docTop, e.docH, e.docBreak = top, h, [2]float32{negInf, negInf}
	end, last := dx, -1
	// visit lays out the selection and caret in frags[i], or with i < 0
	// in f, the preserved spaces ending the line that it does not place,
	// their pens clamped to right.
	visit := func(f *frag, i int, right float32) {
		m, lo, hi, ok := e.fragNode(f)
		if !ok {
			return
		}
		fx := dx + f.x
		if i >= 0 && fx+f.w >= end {
			end, last = fx+f.w, i
		}
		k := e.docRunOf(m)
		if k < 0 {
			k = e.docRuns.Len()
			e.docRuns.Push(docRun{m: m, first: max(i, last), lo: lo, hi: hi, x0: negInf, x1: negInf})
		}
		run := e.docRuns.At(k)
		run.lo, run.hi = min(run.lo, lo), max(run.hi, hi)
		r, in := sel.Texts[m]
		rank := 0
		if c := sel.CaretAt; m == sel.Caret && lo >= 0 && lo <= c && c <= hi {
			rank = 2
			if c == lo && sel.Upstream || c == hi && !sel.Upstream {
				rank = 1
			}
		}
		if !in && rank <= e.docCaret.rank || lo < 0 {
			return
		}
		var pens []selPen
		if f.kind == itemWord {
			pens = e.pensOf(e.bytes(f.text, f.n), e.style(f.style), fx, f.level&1 != 0, f.ctx)
		} else if e.style(f.style).WhiteSpace.Collapse() || hi-lo < 2 && i >= 0 {
			e.resetPens()
			e.selPens.Push(selPen{0, fx})
			e.selPens.Push(selPen{hi - lo, fx + f.w})
			pens = e.selPens.Slice()
		} else {
			// Preserved spaces each have their place, a caret between
			// them too.
			e.resetPens()
			for k := int32(0); k <= hi-lo; k++ {
				e.selPens.Push(selPen{k, min(fx+f.w*float32(k)/float32(hi-lo), right)})
			}
			pens = e.selPens.Slice()
		}
		if rank > e.docCaret.rank {
			ct, ch := e.caretBox(e.style(f.style), exact)
			e.docCaret = docCaret{x: penAt(pens, sel.CaretAt-lo), y: ct, h: ch, style: f.style, rank: rank}
		}
		if a, b := max(r[0], lo), min(r[1], hi); in && a < b {
			pa, pb := penAt(pens, a-lo), penAt(pens, b-lo)
			run.grow(min(pa, pb), max(pa, pb))
		}
	}
	for i := range frags {
		visit(&frags[i], i, posInf)
	}
	if l.hasSpace && !e.style(l.space.style).WhiteSpace.Collapse() {
		// Preserved spaces ending the line hang past its last word, so
		// the line does not place them; the caret goes among them all the
		// same, clamped into the border box of the line's block as
		// caret_rect.cc's ComputeLocalCaretRectAtTextOffset clamps it.
		sp := l.space
		sp.x = end - dx
		cs := e.styleOf(l.container)
		right := max(l.cx+l.cw+cs.Pad[style.Right]+cs.Border[style.Right], l.x+l.w) - 1
		right = max(right, end)
		visit(&sp, -1, right)
		end = min(end+sp.w, right)
	}
	runs := e.docRuns.Slice()
	for k := range runs {
		run := &runs[k]
		r, in := sel.Texts[run.m]
		run.whole = in && run.lo >= 0 && r[0] <= run.lo && run.hi <= r[1]
	}
	e.wrapCaret(l, frags, last, end, exact)
	if !e.lineEndSelected(l, frags, last) {
		return
	}
	s := e.styleOf(l.container)
	if last >= 0 {
		s = e.style(frags[last].style)
	}
	k := -1
	if last >= 0 {
		m, _, _, _ := e.fragNode(&frags[last])
		k = e.docRunOf(m)
	}
	if l.brk > 0 || k < 0 {
		e.docBreak = [2]float32{end, end + e.spaceWidth(s)}
		return
	}
	e.docRuns.At(k).grow(end, end+e.spaceWidth(s))
}

// wrapCaret notes the caret where it is on line l before a wrap at the
// spaces the line ends with, after them; frags[last] is the line's last
// word or space, which ends at end.
func (e *engine) wrapCaret(l *liner, frags []frag, last int, end, exact float32) {
	sel := e.docSel
	if !sel.Upstream || last < 0 || l.brk > 0 || l.last || e.docCaret.rank == 2 {
		return
	}
	m, _, hi, ok := e.fragNode(&frags[last])
	if !ok || m != sel.Caret || hi < 0 || hi >= sel.CaretAt {
		return
	}
	data := e.doc.Data(m)
	if int(sel.CaretAt) > len(data) {
		return
	}
	for _, c := range data[hi:sel.CaretAt] {
		if !isSpace(c) {
			return
		}
	}
	f := &frags[last]
	s := e.style(f.style)
	ct, ch := e.caretBox(s, exact)
	e.docCaret = docCaret{x: end, y: ct, h: ch, style: f.style, rank: 2}
}

// docRunOf is the index of the run of text node m on the line, or -1.
func (e *engine) docRunOf(m dom.Ref) int {
	for k, r := range e.docRuns.Slice() {
		if r.m == m {
			return k
		}
	}
	return -1
}

// docRunAt draws the highlight of the run that starts at frag i of the
// line, if one does, before its text.
func (e *engine) docRunAt(i int) {
	runs := e.docRuns.Slice()
	for k := range runs {
		if r := &runs[k]; r.first == i && r.x0 != negInf && r.x0 < r.x1 {
			r.clip = e.highlight(r.x0, r.x1, e.docTop, e.docH)
		}
	}
}

// docBreakAt draws the highlight of the line's selected end that is not
// a text fragment's, after its text.
func (e *engine) docBreakAt() {
	if b := e.docBreak; b[0] != negInf {
		e.highlight(b[0], b[1], e.docTop, e.docH)
	}
}

// lineEndSelected reports whether the document's selection has the end
// of line l, whose last word or space is frags[last]: its forced break,
// the space its text wraps at, the start of the block it is before, or
// the end of its block.
func (e *engine) lineEndSelected(l *liner, frags []frag, last int) bool {
	sel := e.docSel
	if l.brk > 0 {
		_, ok := sel.Texts[*e.textOf.At(int(l.brk - 1))]
		return ok
	}
	if l.last && l.next != 0 {
		return sel.Starts[l.next]
	}
	if l.last {
		return sel.Ends[l.container]
	}
	if last < 0 {
		return false
	}
	m, _, hi, ok := e.fragNode(&frags[last])
	if !ok || hi < 0 {
		return false
	}
	r, ok := sel.Texts[m]
	data := e.doc.Data(m)
	return ok && int(hi) < len(data) && isSpace(data[hi]) && r[0] <= int32(hi) && int32(hi) < r[1]
}

// drawDocCaret draws the caret of the document's selection where the
// inline content just laid out has it, after all its lines as Chrome
// paints it, centered on its place, 1px wide and as high as its font.
func (e *engine) drawDocCaret() {
	c := e.docCaret
	if c.rank == 0 || e.dry {
		return
	}
	e.caret(e.style(c.style), c.x-0.5, c.y, c.h)
}
