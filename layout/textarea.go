package layout

import (
	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/style"
)

// textArea lays out text area n of style s, its commands from start on,
// its border box (x0, y0) bw by bh and its content box (cx, cy) cw by ch:
// its text, wrapped at cw, in a scroll container clipped to its padding
// box and scrolled where Resources has it, the caret moved into view if
// the selection says to reveal it, with its scroll bars and its resizer.
func (e *engine) textArea(n dom.Ref, s *style.Style, start uint32, x0, y0, bw, bh, cx, cy, cw, ch float32) {
	d := e.doc
	b := &s.Border
	px, py := x0+b[style.Left], y0+b[style.Top]
	pw, ph := bw-b[style.Left]-b[style.Right], bh-b[style.Top]-b[style.Bottom]
	clip := e.list.clip
	bs := boxState{node: n, clipAt: int32(e.list.openClip(uint32(e.xformRec))), maskAt: -1, localAt: -1, itemsTop: posInf, port: e.port}
	outer := [4]float32{e.left, e.right, e.top, e.bottom}
	e.left, e.right, e.top, e.bottom = posInf, negInf, posInf, negInf
	base := e.items.Len()
	e.inSpace = false
	sel := e.selField(n)
	if sel {
		e.areaSel(n, x0, y0)
	}
	var last byte
	collect := func(c dom.Ref) {
		if t := d.Data(c); len(t) > 0 {
			last = t[len(t)-1]
		}
		e.collect(c)
	}
	if vn := d.ValueText(n); vn != 0 {
		collect(vn)
	} else {
		for c := d.FirstChild(n); c != 0; c = d.Next(c) {
			if d.Kind(c) == dom.KindText {
				collect(c)
			} else {
				e.collect(c)
			}
		}
	}
	if e.hasContent(base, e.items.Len()) {
		hb, hasBase := e.base, e.hasBase
		bs.extent = e.inline(n, cx, cw, cy, base, e.items.Len(), false) - cy
		e.base, e.hasBase = hb, hasBase
	}
	if last == '\n' {
		// The line after a last line break holds the caret.
		_, _, lh := e.vmetrics(s)
		bs.extent += lh
	}
	e.items.Truncate(base)
	if sel {
		e.areaCaret(n, s, cx, cy)
	}
	e.overflowExtent(&bs, s, py)
	if pr := e.placeholderOf(n, s); pr != 0 && !e.dry {
		h := e.areaPlaceholder(n, pr, cx, cw, cy)
		bs.extent = max(bs.extent, h)
		e.overflowExtent(&bs, s, py)
		if e.hits {
			ps := e.style(pr)
			e.list.Placeholders.Push(PseudoBox{n, cw - ps.Margin[style.Left] - ps.Margin[style.Right], h + vExtra(ps)})
		}
	}
	// Its lines are in a block of its own, which its padding does not
	// follow across.
	gx, _ := s.Gutters()
	switch {
	case s.RTL() && e.left < posInf:
		e.left += s.Pad[style.Left] - gx
	case !s.RTL() && e.right > negInf:
		e.right -= s.Pad[style.Right] - gx
	}
	c := e.list.Cmds.At(int(bs.clipAt))
	c.X, c.Y = snap(px), snap(py)
	c.W, c.H = max(snap(px+pw)-c.X, 0), max(snap(py+ph)-c.Y, 0)
	if e.dry {
		// A measure keeps none of it, and no scroller.
		e.left, e.right, e.top, e.bottom = outer[0], outer[1], outer[2], outer[3]
		e.list.clip = clip
		return
	}
	x := s.X(e.mem)
	ki := e.scrollContent(&bs, s, px, py, pw, ph)
	k := e.list.Scrollers.At(ki)
	k.resizer = !x.NoResize
	// Blink bounds what one the user can scroll paints by its scrollport,
	// but gives it a scroll node only along an axis it overflows that does
	// not hide its overflow, and paints an opaque background of one that
	// has one again under what it scrolls, the native one's rounded
	// corners 2px.
	auto := func(o uint8) bool { return o == style.OverflowAuto || o == style.OverflowScroll }
	node := auto(s.OverflowX()) && k.ScrollW > k.W || auto(s.OverflowY()) && k.ScrollH > k.H
	sc := -1
	if e.focus != 0 && !(s.OverflowX() == style.OverflowHidden && s.OverflowY() == style.OverflowHidden) {
		area := scrolled{lo: k.c0, hi: k.c1, k: uint32(ki), inset: -1, node: node}
		switch {
		case !node || s.Background>>24 != 0xff:
		case x.Native&style.NativeLook != 0:
			area.inset = 1
		case !x.Rounded():
			area.inset = 0
		}
		sc = e.scrolled.Len()
		e.scrolled.Push(area)
	}
	if sel && e.sel.Reveal {
		e.revealCaret(k, b[style.Left], b[style.Top])
	}
	var looks [2][2]BarPart
	if e.res != nil && e.res.Look.Box == n {
		i := 1
		if e.res.Look.Vertical {
			i = 0
		}
		looks[i] = [2]BarPart{e.res.Look.Hover, e.res.Look.Press}
	}
	b0 := uint32(e.list.Cmds.Len())
	k.thumbs = e.scrollBars(s, px, py, pw, ph, bs.extent, k, looks, k.resizer)
	e.left, e.right, e.top, e.bottom = outer[0], outer[1], outer[2], outer[3]
	e.list.clip = clip
	if k.resizer {
		// Its corner is the padding box's, inside the border.
		e.resizeGrip(snap(x0+bw-s.Border[style.Right])+1, snap(y0+bh-s.Border[style.Bottom])+1, s.Scheme == style.SchemeDark)
	}
	if sc >= 0 && node {
		e.areaBars.Push(barLayers{start: start, lo: b0, hi: uint32(e.list.Cmds.Len()), k: uint32(ki), sc: uint32(sc)})
	}
}

// revealCaret scrolls k, the focused text area's scroll container, as
// little as brings its caret into view, its padding box (bl, bt) from its
// border box's corner, which its caret stops are from.
func (e *engine) revealCaret(k *Scroller, bl, bt float32) {
	st, ok := e.caretStop(e.sel.Caret)
	if !ok {
		return
	}
	left, top := k.Left, k.Top
	x0, y0 := snap(st.X-bl), snap(st.Y-bt)
	x1, y1 := x0+1, snap(st.Y-bt+st.H)
	switch {
	case y0 < top:
		top = y0
	case y1 > top+k.H:
		top = y1 - k.H
	}
	switch {
	case x0 < left:
		left = x0
	case x1 > left+k.W:
		left = x1 - k.W
	}
	e.list.rescroll(k, left, top)
}

// placeholderOf is the style of the placeholder text area n of style s
// shows, 0 if none: one shows while its value is empty and its
// placeholder attribute is not, as Blink's PlaceholderShouldBeVisible has
// it.
func (e *engine) placeholderOf(n dom.Ref, s *style.Style) pagemem.Ref {
	if s.Ext == 0 || e.hasValue(n) {
		return 0
	}
	if p, ok := e.doc.Attr(n, "placeholder"); !ok || len(p) == 0 {
		return 0
	}
	return s.X(e.mem).Placeholder
}

// areaPlaceholder lays out the placeholder of text area n, of style pr, as
// Blink's HandleTextControlPlaceholder does: a block at the start of its
// content box (cx, cy), cw wide, its lines wrapped and aligned by its own
// style, which neither selects nor sets the text area's baseline. It
// returns the block's height.
func (e *engine) areaPlaceholder(n dom.Ref, pr pagemem.Ref, cx, cw, cy float32) float32 {
	p, _ := e.doc.Attr(n, "placeholder")
	k := uint32(len(p))
	ref := e.scratch.AllocUninit(k, 1)
	copy(e.scratch.Memory().Slice(ref, k), p)
	if t := e.style(pr).TextTransform; t != style.TransformNone {
		ref, k = e.transform(ref, k, t, ' ')
	}
	base := e.items.Len()
	e.inSpace = false
	e.words(ref, k, pr)
	on, hb, hasBase := e.sel.On, e.base, e.hasBase
	e.sel.On, e.phHost, e.phRef = false, n, pr
	y := e.inline(n, cx, cw, cy, base, e.items.Len(), false)
	e.sel.On, e.phHost, e.base, e.hasBase = on, 0, hb, hasBase
	e.items.Truncate(base)
	return y - cy
}
