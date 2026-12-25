package page

import (
	"cmp"
	"math"
	"slices"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/layout"
	"github.com/samyfodil/avrid/style"
)

// LayoutShift is a shift of what a document shows, as Chrome scores it
// for its layout-shift entries.
type LayoutShift struct {
	// Value is the fraction of the viewport what moved covers, before and
	// after, times how far it moved for the viewport's size.
	Value float64
	// At is when the frame it is in was rendered, ms. Recent says it came
	// within 500 ms of input, Input the time of the last input, ms, 0 if
	// none.
	At     float64
	Recent bool
	Input  float64
	// Sources are up to five of the nodes that moved, those that moved
	// most of what the viewport shows.
	Sources []ShiftSource
}

// ShiftSource is a node that moved, in a shadow tree if Shadow, with what
// of it the viewport showed before and after: x and y in the viewport,
// width and height, px.
type ShiftSource struct {
	Node          Node
	Shadow        bool
	Before, After [4]float64
}

// shiftState is what the page's layout shifts are measured against: where
// the boxes and the text of the frame last rendered were, the boxes'
// geometry it was measured on, and the input the shifts after are not the
// page's doing.
type shiftState struct {
	list  uint64
	geom  uint64
	prev  map[dom.Ref]shiftPrev
	next  map[dom.Ref]shiftPrev
	texts map[dom.Ref]textPrev
	tnext map[dom.Ref]textPrev
	// The frame's boxes and text, indexed by node, and its moves.
	boxes  []shiftBox
	runs   []shiftText
	adds   []shiftAdd
	at     map[dom.Ref]int32
	textAt map[dom.Ref]int32
	spans  []scrollSpan
	open   []scrollSpan
	region [][4]int
	dist   float64
	attrs  [5]shiftAttr
	// pressed is how many mouse buttons are held, while shifts add up in
	// pending; input is when the last input came, ms, if any did.
	pressed  int
	pending  float64
	input    float64
	hadInput bool
	out      []LayoutShift
}

// shiftPrev is where a box was: its corner, its starting point, its visual
// overflow, x0, y0, x1, y1, all in its space and as if nothing around it
// scrolled, the transformed box whose space it was in, and whether it was
// tracked.
type shiftPrev struct {
	corner, start [2]float32
	rect          [4]float32
	space         dom.Ref
	tracked       bool
}

// textPrev is where text started: its block and its first box's corner
// from the block's.
type textPrev struct {
	block dom.Ref
	start [2]float32
}

type shiftBox struct {
	node          dom.Ref
	rec           int32
	corner, start [2]float32
	own, rect     [4]float32
	scroll        [2]float32
	parent        int32
	space         dom.Ref
	flags         uint16
	zero          int8
	// moves is how far layout moved it by translations, its own and those
	// of the boxes around it, once moved.
	moves [2]float32
	moved bool
}

// shiftBox flags.
const (
	shiftTracked = 1 << iota
	shiftSelf    // paints in a layer of its own
	shiftClips   // clips its contents
	shiftInline  // an inline box, not a block's
	shiftHidden  // visibility: hidden
	shiftChild   // has a box in it
	shiftDeco    // paints a background, border, shadow or outline, or scrolls
	shiftReplaced
	shiftSticky
	shiftClear // opacity: 0
)

type shiftText struct {
	node   dom.Ref
	rec    int32
	start  [2]float32
	bottom float32
	rect   [4]float32
	scroll [2]float32
	parent int32
}

// shiftAdd is the box of a generated box or its text, in the element n's.
type shiftAdd struct {
	n    dom.Ref
	rect [4]float32
}

type scrollSpan struct {
	lo, hi uint32
	d      [2]float32
}

type shiftAttr struct {
	node     dom.Ref
	old, new [4]float64
}

// shiftThreshold is how far a box moves, px, for Chrome to count it.
const shiftThreshold = 3

// MousePressed, MouseReleased and KeyPressed tell the page of input from
// the user, which Chrome tells the top-level document of, the layout
// shifts within 500 ms after not the page's doing; while a button is
// held, they wait to be reported as it is released.
func (p *Page) MousePressed() {
	p.shift.pressed++
	p.shiftInput()
}

func (p *Page) MouseReleased() {
	s := &p.shift
	if s.pressed > 0 {
		s.pressed--
	}
	if s.pressed > 0 {
		return
	}
	p.shiftInput()
	if s.pending > 0 {
		at := p.shiftClock()
		s.out = append(s.out, LayoutShift{Value: s.pending, At: at, Recent: true, Input: s.input})
		s.pending = 0
	}
}

func (p *Page) KeyPressed() { p.shiftInput() }

func (p *Page) shiftInput() {
	s := &p.shift
	s.input, s.hadInput = max(s.input, p.shiftClock()), true
}

func (p *Page) shiftClock() float64 {
	if p.events.clock == nil {
		return 0
	}
	return p.events.clock()
}

// LayoutShifts is the layout shifts of the document from the frame it
// last rendered to this one, rendered at now, ms, with those held while a
// button was, as Chrome finds them: the boxes that moved against the box
// they are in, and the text that moved in its block, by 3 px or more,
// not by scrolling or a change of transform, each by its visual overflow
// and where it starts. The slice is the page's until the next call.
func (p *Page) LayoutShifts(now float64) []LayoutShift {
	s := &p.shift
	s.out = s.out[:0:0]
	if v := p.measureShifts(); v > 0 {
		if s.pressed > 0 {
			s.pending += v
		} else {
			e := LayoutShift{Value: v, At: now, Recent: s.hadInput && now-s.input <= 500, Input: s.input}
			for _, a := range s.attrs {
				if a.node == 0 {
					break
				}
				e.Sources = append(e.Sources, ShiftSource{p.node(a.node), p.doc.ShadowHost(p.top(a.node)) != 0, xywh(a.old), xywh(a.new)})
			}
			s.out = append(s.out, e)
		}
	}
	return s.out
}

// measureShifts compares the boxes of the list last rendered with those
// of the one before, returning the score of what moved.
func (p *Page) measureShifts() float64 {
	s := &p.shift
	l := p.list
	if l == nil || l.Boxes.Len() == 0 || s.list == p.lcp.list {
		return 0
	}
	s.list = p.lcp.list
	cmds := l.Cmds.Slice()
	if g := p.boxGeometry(cmds); g == s.geom && s.prev != nil {
		return 0
	} else {
		s.geom = g
	}
	if s.prev == nil {
		s.prev, s.next, s.texts, s.tnext = map[dom.Ref]shiftPrev{}, map[dom.Ref]shiftPrev{}, map[dom.Ref]textPrev{}, map[dom.Ref]textPrev{}
		s.at, s.textAt = map[dom.Ref]int32{}, map[dom.Ref]int32{}
	}
	p.shiftBoxes(cmds)
	h := p.placing()
	cw, ch := p.ClientSize()
	view := [4]float64{float64(p.scrollX), float64(p.scroll), float64(p.scrollX + cw), float64(p.scroll + ch)}
	s.region, s.dist, s.attrs = s.region[:0], 0, [5]shiftAttr{}
	clear(s.next)
	clear(s.tnext)
	for i := range s.boxes {
		b := &s.boxes[i]
		tracked := b.flags&shiftTracked != 0
		s.next[b.node] = shiftPrev{b.corner, b.start, b.rect, b.space, tracked}
		old, ok := s.prev[b.node]
		if !tracked || !ok || !old.tracked || old.space != b.space || empty32(b.rect) || empty32(old.rect) {
			continue
		}
		report := b.flags&shiftSelf != 0 || b.parent < 0
		if !report {
			pb := &s.boxes[b.parent]
			pold, ok := s.prev[pb.node]
			report = pb.flags&shiftTracked == 0 || !ok || pb.space != b.space ||
				!near(b.corner[0]-old.corner[0], pb.corner[0]-pold.corner[0]) || !near(b.corner[1]-old.corner[1], pb.corner[1]-pold.corner[1])
		}
		if report {
			p.shifted(h, view, b.node, b.rec, b.scroll, old.start, b.start, old.rect, b.rect)
		}
	}
	for i := range s.runs {
		t := &s.runs[i]
		blk := t.parent
		for blk >= 0 && s.boxes[blk].flags&shiftInline != 0 {
			blk = s.boxes[blk].parent
		}
		if blk < 0 {
			continue
		}
		b := &s.boxes[blk]
		rel := [2]float32{t.start[0] - b.corner[0], t.start[1] - b.corner[1]}
		s.tnext[t.node] = textPrev{b.node, rel}
		old, ok := s.texts[t.node]
		if !ok || old.block != b.node || old.start == rel || b.flags&shiftTracked == 0 || s.boxes[t.parent].flags&shiftHidden != 0 {
			continue
		}
		bold, ok := s.prev[b.node]
		if !ok || !bold.tracked || bold.space != b.space {
			continue
		}
		os := [2]float32{bold.corner[0] + old.start[0], bold.corner[1] + old.start[1]}
		ns := [2]float32{b.corner[0] + rel[0], b.corner[1] + rel[1]}
		height := t.bottom - t.start[1]
		or := [4]float32{bold.rect[0], os[1], bold.rect[2], os[1] + height}
		nr := [4]float32{b.rect[0], ns[1], b.rect[2], ns[1] + height}
		if empty32(or) || empty32(nr) {
			continue
		}
		p.shifted(h, view, t.node, t.rec, t.scroll, os, ns, or, nr)
	}
	s.prev, s.next = s.next, s.prev
	s.texts, s.tnext = s.tnext, s.texts
	if len(s.region) == 0 || cw <= 0 || ch <= 0 {
		return 0
	}
	impact := regionArea(s.region) / (float64(cw) * float64(ch))
	return impact * min(s.dist/float64(max(cw, ch)), 1)
}

// boxGeometry is a hash of where the list's boxes are and how far what
// scrolls is scrolled, for frames that moved nothing to skip measuring.
func (p *Page) boxGeometry(cmds []layout.Cmd) uint64 {
	h := uint64(14695981039346656037)
	mix := func(v uint64) { h = (h ^ v) * 1099511628211 }
	for i := range cmds {
		if c := &cmds[i]; c.Kind == layout.CmdBox {
			mix(uint64(c.Mask))
			mix(uint64(uint32(c.X))<<32 | uint64(uint32(c.Y)))
			mix(uint64(uint32(c.W))<<32 | uint64(uint32(c.H)))
		}
	}
	for _, k := range p.list.Scrollers.Slice() {
		mix(uint64(uint32(k.Left))<<32 | uint64(uint32(k.Top)))
	}
	return h
}

// shiftBoxes gathers the list's boxes, the elements' and the text's, with
// where they start and their visual overflow, as if nothing scrolled.
func (p *Page) shiftBoxes(cmds []layout.Cmd) {
	s := &p.shift
	d := p.doc
	l := p.list
	s.boxes, s.runs, s.adds = s.boxes[:0], s.runs[:0], s.adds[:0]
	clear(s.at)
	clear(s.textAt)
	s.spans = s.spans[:0]
	for _, k := range l.Scrollers.Slice() {
		if k.Left != 0 || k.Top != 0 {
			lo, hi := k.Content()
			s.spans = append(s.spans, scrollSpan{lo, hi, [2]float32{float32(k.Left), float32(k.Top)}})
		}
	}
	slices.SortFunc(s.spans, func(a, b scrollSpan) int {
		if c := cmp.Compare(a.lo, b.lo); c != 0 {
			return c
		}
		return cmp.Compare(b.hi, a.hi)
	})
	s.open = s.open[:0]
	var sc [2]float32
	next := 0
	var lastText dom.Ref
	var lastRun int32
	h := p.placing()
	spaces := map[int]dom.Ref{}
	spaceOf := func(i int) dom.Ref {
		k := h.in(uint32(i))
		for k >= 0 && h.spaces[k].fixed {
			k = int(h.encl[k])
		}
		if k < 0 {
			return 0
		}
		if n, ok := spaces[k]; ok {
			return n
		}
		var n dom.Ref
		for j := int(h.spaces[k].rec) + 1; j < len(cmds) && j < int(h.spaces[k].end); j++ {
			if cmds[j].Kind == layout.CmdBox {
				n = cmds[j].Mask
				break
			}
		}
		spaces[k] = n
		return n
	}
	for i := range cmds {
		c := &cmds[i]
		if c.Kind != layout.CmdBox {
			continue
		}
		for len(s.open) > 0 && s.open[len(s.open)-1].hi <= uint32(i) {
			o := s.open[len(s.open)-1]
			sc[0], sc[1] = sc[0]-o.d[0], sc[1]-o.d[1]
			s.open = s.open[:len(s.open)-1]
		}
		for next < len(s.spans) && s.spans[next].lo <= uint32(i) {
			if o := s.spans[next]; o.hi > uint32(i) {
				s.open = append(s.open, o)
				sc[0], sc[1] = sc[0]+o.d[0], sc[1]+o.d[1]
			}
			next++
		}
		g := l.Box(c)
		r := [4]float32{g[0] + sc[0], g[1] + sc[1], g[0] + g[2] + sc[0], g[1] + g[3] + sc[1]}
		n := c.Mask
		switch {
		case c.Color&layout.BoxGenerated != 0:
			s.adds = append(s.adds, shiftAdd{n, r})
		case n == lastText:
			t := &s.runs[lastRun]
			t.rect, t.bottom = union32(t.rect, r), r[3]
		case d.Kind(n) == dom.KindText:
			lastText = n
			if k, ok := s.textAt[n]; ok {
				lastRun = k
				t := &s.runs[k]
				t.rect, t.bottom = union32(t.rect, r), r[3]
				continue
			}
			lastRun = int32(len(s.runs))
			s.textAt[n] = lastRun
			s.runs = append(s.runs, shiftText{node: n, rec: int32(i), start: [2]float32{r[0], r[1]}, bottom: r[3], rect: r, scroll: sc})
		case d.Aux(n) == 0:
			// Taken out of the document since the list was rendered, as a
			// screenshot's mask is: it has no style left to read.
		default:
			if k, ok := s.at[n]; ok {
				b := &s.boxes[k]
				b.own = union32(b.own, r)
				continue
			}
			s.at[n] = int32(len(s.boxes))
			s.boxes = append(s.boxes, shiftBox{node: n, rec: int32(i), corner: [2]float32{r[0], r[1]}, own: r, scroll: sc, space: spaceOf(i)})
		}
	}
	rootClips := false
	for i := range s.boxes {
		b := &s.boxes[i]
		b.parent = s.boxParent(d, b.node)
		st := style.Of(d, b.node)
		b.flags |= p.shiftFlags(st, b.node)
		if b.parent < 0 && d.IsHTML(b.node, dom.TagHTML) {
			b.flags = b.flags&^shiftClips | shiftSelf
			rootClips = st.OverflowX() != style.OverflowVisible || st.OverflowY() != style.OverflowVisible
		}
		b.start = b.corner
		if st.Writing&style.WritingMode == style.WritingVerticalRL || st.RTL() && !st.Vertical() {
			b.start[0] = b.own[2]
		}
		if st.RTL() && st.Vertical() {
			b.start[1] = b.own[3]
		}
		b.rect = b.own
		if b.parent >= 0 {
			s.boxes[b.parent].flags |= shiftChild
		}
	}
	// Boxes and text are where they would be without the translations
	// layout moved them by, as transforms are.
	if l.Moved.Len() > 0 {
		for _, m := range l.Moved.Slice() {
			if k, ok := s.at[m.N]; ok {
				s.boxes[k].moves = [2]float32{m.DX, m.DY}
			}
		}
		for i := range s.boxes {
			s.move(int32(i))
		}
		for i := range s.boxes {
			b := &s.boxes[i]
			m := b.moves
			b.corner = [2]float32{b.corner[0] - m[0], b.corner[1] - m[1]}
			b.start = [2]float32{b.start[0] - m[0], b.start[1] - m[1]}
			b.own = [4]float32{b.own[0] - m[0], b.own[1] - m[1], b.own[2] - m[0], b.own[3] - m[1]}
			b.rect = b.own
			b.scroll = [2]float32{b.scroll[0] - m[0], b.scroll[1] - m[1]}
		}
		for i := range s.runs {
			t := &s.runs[i]
			if t.parent = s.boxParent(d, t.node); t.parent >= 0 {
				m := s.boxes[t.parent].moves
				t.start = [2]float32{t.start[0] - m[0], t.start[1] - m[1]}
				t.rect = [4]float32{t.rect[0] - m[0], t.rect[1] - m[1], t.rect[2] - m[0], t.rect[3] - m[1]}
				t.bottom -= m[1]
				t.scroll = [2]float32{t.scroll[0] - m[0], t.scroll[1] - m[1]}
			}
		}
		for i := range s.adds {
			a := &s.adds[i]
			if k, ok := s.at[a.n]; ok {
				m := s.boxes[k].moves
				a.rect = [4]float32{a.rect[0] - m[0], a.rect[1] - m[1], a.rect[2] - m[0], a.rect[3] - m[1]}
			}
		}
	}
	// The body's overflow is the viewport's, not its own, unless the root
	// has one.
	if body := p.Body().ref(); body != 0 && !rootClips {
		if k, ok := s.at[body]; ok {
			s.boxes[k].flags &^= shiftClips
		}
	}
	for i := range s.runs {
		t := &s.runs[i]
		if l.Moved.Len() == 0 {
			t.parent = s.boxParent(d, t.node)
		}
		if t.parent >= 0 {
			s.boxes[t.parent].flags |= shiftChild
			s.contents(t.parent, t.rect)
		}
	}
	for _, a := range s.adds {
		if k, ok := s.at[a.n]; ok {
			s.boxes[k].flags |= shiftChild
			s.contents(k, a.rect)
		}
	}
	for i := range s.boxes {
		s.overflow(int32(i), s.boxes[i].own)
	}
	for i := range s.boxes {
		b := &s.boxes[i]
		if b.flags&(shiftHidden|shiftInline|shiftSticky) != 0 || s.zero(int32(i)) {
			continue
		}
		if b.flags&shiftReplaced == 0 && b.flags&(shiftChild|shiftDeco) == 0 {
			continue
		}
		if b.rect[2]-b.rect[0] < 0.5 || b.rect[3]-b.rect[1] < 0.5 {
			continue
		}
		b.flags |= shiftTracked
	}
}

// boxParent is the index of the box of the element nearest node n among
// its ancestors, -1 if none has one.
func (s *shiftState) boxParent(d *dom.Document, n dom.Ref) int32 {
	for a := d.Parent(n); a != 0; a = d.Parent(a) {
		if !d.IsElement(a) {
			if a = d.ShadowHost(a); a == 0 {
				return -1
			}
		}
		if k, ok := s.at[a]; ok {
			return k
		}
	}
	return -1
}

// contents adds r, content of box k, to k's visual overflow and those of
// the boxes around it it overflows into.
func (s *shiftState) contents(k int32, r [4]float32) {
	if s.boxes[k].flags&shiftClips != 0 {
		return
	}
	s.boxes[k].rect = union32(s.boxes[k].rect, r)
	s.overflow(k, r)
}

// overflow adds r, of box k's visual overflow, to those of the boxes
// around k, up to one that clips it or the first whose own does not paint
// it.
func (s *shiftState) overflow(k int32, r [4]float32) {
	for {
		b := &s.boxes[k]
		if b.flags&shiftSelf != 0 || b.parent < 0 {
			return
		}
		k = b.parent
		pb := &s.boxes[k]
		if pb.flags&shiftClips != 0 || contains32(pb.rect, r) {
			return
		}
		pb.rect = union32(pb.rect, r)
	}
}

// move adds to the translation box k moved by those of the boxes around
// it.
func (s *shiftState) move(k int32) [2]float32 {
	b := &s.boxes[k]
	if !b.moved {
		b.moved = true
		if b.parent >= 0 {
			m := s.move(b.parent)
			b.moves[0], b.moves[1] = b.moves[0]+m[0], b.moves[1]+m[1]
		}
	}
	return b.moves
}

// zero reports whether box k or one around it has opacity 0.
func (s *shiftState) zero(k int32) bool {
	b := &s.boxes[k]
	if b.zero == 0 {
		b.zero = -1
		if b.flags&shiftClear != 0 || b.parent >= 0 && s.zero(b.parent) {
			b.zero = 1
		}
	}
	return b.zero > 0
}

// shiftFlags is what style st of element n says of its box.
func (p *Page) shiftFlags(st *style.Style, n dom.Ref) uint16 {
	d := p.doc
	var f uint16
	pos := st.Position != style.PosStatic
	zItem := !pos && st.Flags&(style.FlexItem|style.ZAuto) == style.FlexItem
	if pos || zItem || st.Opacity < 1 {
		f |= shiftSelf
	}
	if st.Position == style.PosSticky {
		f |= shiftSticky
	}
	if st.Opacity == 0 {
		f |= shiftClear
	}
	if st.Flags&style.Hidden != 0 {
		f |= shiftHidden
	}
	if st.OverflowX() != style.OverflowVisible || st.OverflowY() != style.OverflowVisible {
		f |= shiftClips | shiftDeco
	}
	if st.Background>>24 != 0 || st.BgImage != 0 || st.Border != [4]float32{} {
		f |= shiftDeco
	}
	if st.Ext != 0 {
		x := st.X(d.Mem)
		if x.Transform != 0 || x.Filter != 0 || x.Backdrop != 0 || x.Paint.ClipShape != 0 || x.Mask.Image != 0 ||
			x.Will&style.WillComposite != 0 || x.Isolate || x.Blend != 0 || x.ContentVis != 0 {
			f |= shiftSelf
		}
		if x.Shadow != 0 || x.OutlineStyle != style.BorderNone && x.OutlineWidth > 0 {
			f |= shiftDeco
		}
	}
	switch d.Tag(n) {
	case dom.TagImg, dom.TagVideo, dom.TagCanvas, dom.TagIframe, dom.TagEmbed, dom.TagObject, dom.TagAudio, dom.TagInput,
		dom.TagTextarea, dom.TagSelect, dom.TagButton:
		f |= shiftReplaced
	case dom.TagSvg:
		if !d.IsElement(d.Parent(n)) || d.Tag(d.Parent(n)) != dom.TagSvg {
			f |= shiftReplaced
		}
	}
	if st.Display == style.DisplayInline && f&shiftReplaced == 0 {
		f |= shiftInline
	}
	return f
}

// shifted measures the shift of node n, whose first box is stream record
// rec, scrolled by sc, from starting point os and visual overflow or to
// ns and nr, all as if nothing around it scrolled, as Chrome does: by
// how far its starting point moved in the viewport and what of it the
// viewport showed before and after, as the boxes around it clip it.
func (p *Page) shifted(h *hitter, view [4]float64, n dom.Ref, rec int32, sc [2]float32, os, ns [2]float32, or, nr [4]float32) {
	s := &p.shift
	if math.Abs(float64(os[0]-ns[0])) < shiftThreshold && math.Abs(float64(os[1]-ns[1])) < shiftThreshold {
		return
	}
	place := func(r [4]float32) [4]float64 {
		return h.place(uint32(rec), [4]float64{float64(r[0] - sc[0]), float64(r[1] - sc[1]), float64(r[2] - sc[0]), float64(r[3] - sc[1])})
	}
	o := place([4]float32{os[0], os[1], os[0], os[1]})
	e := place([4]float32{ns[0], ns[1], ns[0], ns[1]})
	dx, dy := math.Abs(o[0]-e[0]), math.Abs(o[1]-e[1])
	if dx < shiftThreshold && dy < shiftThreshold {
		return
	}
	shown := func(r [4]float32) [4]float64 {
		c := intersect(p.clipBox(h, int(rec), place(r)), view)
		if c[2] <= c[0] || c[3] <= c[1] {
			return [4]float64{}
		}
		return [4]float64{c[0] - view[0], c[1] - view[1], c[2] - view[0], c[3] - view[1]}
	}
	vo, vn := shown(or), shown(nr)
	ro, rn := rounded(vo), rounded(vn)
	eo, en := ro[2] <= ro[0] || ro[3] <= ro[1], rn[2] <= rn[0] || rn[3] <= rn[1]
	if eo && en {
		return
	}
	// Moving into or out of view along the line is not a shift.
	if (eo || en) && dy < shiftThreshold {
		return
	}
	s.dist = max(s.dist, dx, dy)
	if !eo {
		s.region = append(s.region, ro)
	}
	if !en {
		s.region = append(s.region, rn)
	}
	s.attribute(shiftAttr{n, vo, vn})
}

// attribute keeps a, if it moved more than one of the five kept, in its
// place, or the place of one it encloses.
func (s *shiftState) attribute(a shiftAttr) {
	var smallest *shiftAttr
	for i := range s.attrs {
		slot := &s.attrs[i]
		if slot.node == 0 || encloses(a, *slot) {
			*slot = a
			return
		}
		if encloses(*slot, a) {
			return
		}
		if smallest == nil || attrArea(*smallest) > attrArea(*slot) {
			smallest = slot
		}
	}
	if attrArea(a) > attrArea(*smallest) {
		*smallest = a
	}
}

func encloses(a, b shiftAttr) bool { return contains64(a.old, b.old) && contains64(a.new, b.new) }

func attrArea(a shiftAttr) uint64 {
	area := func(r [4]float64) float32 { return float32(float32(r[2]-r[0]) * float32(r[3]-r[1])) }
	return uint64(area(a.old) + area(a.new) - area(intersect(a.old, a.new)))
}

// regionArea is the area the rectangles rs cover, x0, y0, x1, y1.
func regionArea(rs [][4]int) float64 {
	xs := make([]int, 0, 2*len(rs))
	for _, r := range rs {
		xs = append(xs, r[0], r[2])
	}
	slices.Sort(xs)
	xs = slices.Compact(xs)
	var ys [][2]int
	total := 0.0
	for k := 0; k+1 < len(xs); k++ {
		x0, x1 := xs[k], xs[k+1]
		ys = ys[:0]
		for _, r := range rs {
			if r[0] <= x0 && r[2] >= x1 {
				ys = append(ys, [2]int{r[1], r[3]})
			}
		}
		slices.SortFunc(ys, func(a, b [2]int) int { return cmp.Compare(a[0], b[0]) })
		covered, end := 0, math.MinInt
		for _, y := range ys {
			if y[0] > end {
				covered += y[1] - y[0]
				end = y[1]
			} else if y[1] > end {
				covered += y[1] - end
				end = y[1]
			}
		}
		total += float64(float64(covered) * float64(x1-x0))
	}
	return total
}

func rounded(r [4]float64) [4]int {
	return [4]int{int(math.Round(r[0])), int(math.Round(r[1])), int(math.Round(r[2])), int(math.Round(r[3]))}
}

func xywh(r [4]float64) [4]float64 {
	if r[2] <= r[0] || r[3] <= r[1] {
		return [4]float64{}
	}
	return [4]float64{r[0], r[1], r[2] - r[0], r[3] - r[1]}
}

func near(a, b float32) bool { return math.Abs(float64(a-b)) < 1.0/64 }

func empty32(r [4]float32) bool { return r[2] <= r[0] || r[3] <= r[1] }

func union32(a, b [4]float32) [4]float32 {
	return [4]float32{min(a[0], b[0]), min(a[1], b[1]), max(a[2], b[2]), max(a[3], b[3])}
}

func contains32(a, b [4]float32) bool {
	return b[0] >= a[0] && b[1] >= a[1] && b[2] <= a[2] && b[3] <= a[3]
}

func contains64(a, b [4]float64) bool {
	return b[0] >= a[0] && b[1] >= a[1] && b[2] <= a[2] && b[3] <= a[3]
}
