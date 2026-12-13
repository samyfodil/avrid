package page

import (
	"bytes"
	"math"
	"slices"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/layout"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/style"
)

// textShaping is what the page shapes its text with again, to find where
// the caret goes in a word layout placed: the fonts of its last layout.
// The shaper keeps its buffers from call to call, in an arena of their own
// that no render resets.
type textShaping struct {
	res    layout.Resources
	arena  pagemem.Arena
	shaper *layout.TextShaper
	pens   []layout.Pen
}

// placedWord is a word or space of a text node on a line, as layout placed
// it: its box, unsnapped, in px of the page, and its line's top and bottom.
type placedWord struct {
	cmd         int32
	node        dom.Ref
	w           layout.Word
	x, y, wd, h float64
	top, bottom float64
	line        uint32
}

// words calls f on each word and space of text node n, or of the text in
// n if it is an element, and on its <br>s and the atoms on its lines but
// text fields, as layout placed them, in the order it laid them out.
func (p *Page) words(n dom.Ref, f func(pw placedWord)) {
	if p.list == nil || p.list.Words.Len() == 0 {
		return
	}
	cmds := p.list.Cmds.Slice()
	var ht *hitter
	each := func(r dom.Ref) {
		for _, i := range p.boxesOf(r) {
			c := &cmds[i]
			if c.Color&layout.BoxGenerated != 0 {
				continue
			}
			w := *p.list.Words.At(int(c.Color >> 2))
			if w.Style == 0 || w.Off < 0 {
				continue
			}
			g := p.list.Box(c)
			box := [4]float64{float64(g[0]), float64(g[1]), float64(g[0] + g[2]), float64(g[1] + g[3])}
			line := [4]float64{box[0], float64(g[1] + w.Top), box[2], float64(g[1] + w.Bottom)}
			if len(p.list.Spaces.Slice()) > 0 || p.list.Fixed.Len() > 0 || p.list.Stickies.Len() > 0 {
				if ht == nil {
					ht = p.placing()
				}
				box, line = ht.place(uint32(i), box), ht.place(uint32(i), line)
			}
			f(placedWord{cmd: i, node: r, w: w, x: box[0], y: box[1], wd: box[2] - box[0], h: box[3] - box[1],
				top: line[1], bottom: line[3], line: w.Line})
		}
	}
	if p.doc.Kind(n) == dom.KindText {
		each(n)
		return
	}
	for r := n; r != 0; r = nextNode(p.doc, r, n) {
		if p.doc.Kind(r) == dom.KindText || p.doc.IsHTML(r, dom.TagBr) || p.atomic(r) && !p.node(r).IsTextField() {
			each(r)
		}
	}
}

// atomic reports whether element r is one the caret goes before or after
// as a whole, as the prelude's atoms are: an image, a control, a media
// element, a frame, a plugin, a meter or progress, or <svg> or <math>.
func (p *Page) atomic(r dom.Ref) bool {
	d := p.doc
	if !d.IsElement(r) {
		return false
	}
	switch d.NS(r) {
	case dom.NSHTML:
		switch d.Tag(r) {
		case dom.TagImg, dom.TagInput, dom.TagTextarea, dom.TagSelect, dom.TagButton, dom.TagVideo, dom.TagAudio,
			dom.TagCanvas, dom.TagIframe, dom.TagEmbed, dom.TagObject, dom.TagMeter, dom.TagProgress:
			return true
		}
	case dom.NSSVG:
		return d.Tag(r) == dom.TagSvg
	case dom.NSMathML:
		return d.Tag(r) == dom.TagMath
	}
	return false
}

// pensOf are where the caret goes in word pw, px from its box's left, at
// byte offsets of its node: a collapsed space is one space wide, the
// offsets past its first after it, and an atom has its start at its left
// and its end at its right.
func (p *Page) pensOf(pw placedWord) []layout.Pen {
	w := pw.w
	switch w.Kind {
	case layout.WordBreak:
		return append(p.shaping.pens[:0], layout.Pen{})
	case layout.WordSpace, layout.WordAtom:
		return append(p.shaping.pens[:0], layout.Pen{Off: w.Off}, layout.Pen{Off: w.Off + 1, X: float32(pw.wd)})
	}
	data := p.doc.Data(pw.node)
	if int(w.Off)+int(w.N) > len(data) {
		return nil
	}
	if p.shaping.shaper == nil {
		p.shaping.shaper = layout.NewTextShaper(p.fc, &p.shaping.res, &p.shaping.arena)
	}
	pens := p.shaping.shaper.Pens(p.shaping.pens[:0], data[w.Off:w.Off+int32(w.N)], style.Get(p.mem, w.Style), w.Level&1 != 0, w.Ctx)
	for i := range pens {
		pens[i].Off += w.Off
	}
	p.shaping.pens = pens
	return pens
}

// penX is the caret's x in pens before byte off, or the last before it.
func penX(pens []layout.Pen, off int32) float64 {
	x := pens[0].X
	for _, q := range pens {
		if q.Off > off {
			break
		}
		x = q.X
	}
	return float64(x)
}

// TextRects are the client rects of the characters of text node n from
// UTF-16 offset start to end, as a range's are: one on each line they are
// on, from the caret's place before the first to its place after the last,
// its edges on 64ths of a pixel outside them, as tall as the text's
// font. A changed document is laid out first.
func (n Node) TextRects(start, end int) [][4]float64 {
	if m, ok := n.viewed(); ok {
		var out [][4]float64
		m.p.in(func() { out = m.TextRects(start, end) })
		return out
	}
	if !n.node() || n.p.doc.Kind(n.ref()) != dom.KindText || !n.p.layoutNow() {
		return nil
	}
	p := n.p
	p.ungenerate()
	data := p.doc.Data(n.ref())
	a, b := int32(byteAtUnit(data, start)), int32(byteAtUnit(data, end))
	var out [][4]float64
	line := uint32(0)
	p.words(n.ref(), func(pw placedWord) {
		lo, hi := pw.w.Off, pw.w.Off+int32(pw.w.N)
		if hi < a || lo > b || a < b && (hi == a || lo == b) {
			return
		}
		pens := p.pensOf(pw)
		if len(pens) == 0 {
			return
		}
		x0, x1 := pw.x+penX(pens, max(a, lo)), pw.x+penX(pens, min(b, hi))
		x0, x1 = min(x0, x1), max(x0, x1)
		if k := len(out); k > 0 && line == pw.line {
			r := &out[k-1]
			r[0], r[2] = min(r[0], x0), max(r[2], x1)
			return
		}
		if a == b && len(out) > 0 {
			return
		}
		line = pw.line
		out = append(out, [4]float64{x0, pw.y, x1, pw.y + pw.h})
	})
	for i, r := range out {
		l, rt := math.Floor(r[0]*64)/64, math.Ceil(r[2]*64-1e-6)/64
		out[i] = [4]float64{l, r[1], rt - l, r[3] - r[1]}
	}
	return out
}

// byteAtUnit is the byte offset in UTF-8 text t of UTF-16 offset u, at
// the start of the character it is in, or the end.
func byteAtUnit(t []byte, u int) int {
	for i := 0; i < len(t); {
		r, sz := utf8.DecodeRune(t[i:])
		k := utf16.RuneLen(r)
		if k < 0 {
			k = 1
		}
		if u < k {
			return i
		}
		u -= k
		i += sz
	}
	return len(t)
}

// unitAtByte is the UTF-16 offset in UTF-8 text t of byte offset b.
func unitAtByte(t []byte, b int) int {
	u := 0
	for i := 0; i < len(t) && i < b; {
		r, sz := utf8.DecodeRune(t[i:])
		k := utf16.RuneLen(r)
		if k < 0 {
			k = 1
		}
		u += k
		i += sz
	}
	return u
}

// CaretAt is where the caret goes for point (x, y) of the page, as
// document.caretPositionFromPoint has it in Chrome. Text whose rect, on
// whole pixels, a pixel at the point overlaps, and whose rect grown out to
// whole pixels holds the point, takes it, as Blink hit tests text.
// Otherwise the block the element there is in does, or in it the block
// beside or above the point, or before or after it where one of them is
// editable and the other is not; and in a block's lines, the line the
// point is on, or the start of the next one below it, or the end of the
// one above; and on a line, the text over the point, or the nearest after
// it or before it. In text, the caret goes between the characters
// nearest the point. It is the text node and its UTF-16 offset, or a node
// and the index of a child in it.
func (p *Page) CaretAt(x, y float64) (Node, int, bool) {
	hit := p.ElementAt(x, y)
	if hit.IsZero() || !p.layoutNow() {
		return Node{}, 0, false
	}
	p.ungenerate()
	if f := p.fieldOf(hit.ref()); f != 0 {
		return p.node(p.doc.Parent(f)), p.childIndex(f), true
	}
	x, y = math.Floor(x*64)/64, math.Floor(y*64)/64
	b := hit.ref()
	for b != 0 && p.doc.IsElement(b) && p.inlineLevel(b) {
		b = p.doc.Parent(b)
	}
	for depth := 0; b != 0 && depth < 512; depth++ {
		ws := p.lineWords(b)
		if items := p.withFields(b, caretItems(ws)); len(items) > 0 {
			if depth == 0 {
				if it, ok := textHit(items, x, y); ok {
					return p.caretIn(ws, it, x)
				}
			}
			return p.caretInLines(ws, items, x, y)
		}
		c := p.childBlockAt(b, y)
		if c == 0 {
			return p.node(b), 0, true
		}
		if b != p.DocumentElement().ref() && p.node(c).IsContentEditable() != p.node(b).IsContentEditable() {
			i := p.childIndex(c)
			if bx, _, bw, _, ok := p.node(c).bounds(true); ok && x-bx >= bw/2 {
				i++
			}
			return p.node(b), i, true
		}
		b = c
	}
	return Node{}, 0, false
}

// inlineLevel reports whether element n lays out in its parent's lines.
func (p *Page) inlineLevel(n dom.Ref) bool {
	r := p.styleOf(n)
	if r == 0 {
		return false
	}
	switch style.Get(p.mem, r).Display {
	case style.DisplayInline, style.DisplayContents:
		return true
	}
	return false
}

// blockOf is the block whose lines text node or element n is on.
func (p *Page) blockOf(n dom.Ref) dom.Ref {
	b := p.doc.Parent(n)
	for b != 0 && p.doc.IsElement(b) && p.inlineLevel(b) {
		b = p.doc.Parent(b)
	}
	return b
}

// lineWords are the words on the lines of block b.
func (p *Page) lineWords(b dom.Ref) []placedWord {
	var ws []placedWord
	p.words(b, func(pw placedWord) {
		if p.blockOf(pw.node) == b {
			ws = append(ws, pw)
		}
	})
	return ws
}

// childBlockAt is the child box of block b whose content point y goes
// in, as Blink has it: the first whose bottom is below y, or else the
// last; 0 if b has none that is shown.
func (p *Page) childBlockAt(b dom.Ref, y float64) dom.Ref {
	last := dom.Ref(0)
	for c := p.doc.FirstChild(b); c != 0; c = p.doc.Next(c) {
		if !p.doc.IsElement(c) {
			continue
		}
		r := p.styleOf(c)
		if r == 0 {
			continue
		}
		s := style.Get(p.mem, r)
		if s.Float != style.FloatNone || s.Position == style.PosAbsolute || s.Position == style.PosFixed || s.Flags&style.Hidden != 0 {
			continue
		}
		_, by, _, bh, ok := p.node(c).bounds(true)
		if !ok || bh <= 0 {
			continue
		}
		if y < by+bh {
			return c
		}
		last = c
	}
	return last
}

// childIndex is the index of node n among its parent's children.
func (p *Page) childIndex(n dom.Ref) int {
	i := 0
	for c := p.doc.FirstChild(p.doc.Parent(n)); c != 0 && c != n; c = p.doc.Next(c) {
		i++
	}
	return i
}

// caretItem is a text node's words on a line, Blink's text item: words
// ws[from:to], with its rect and its line's top and bottom; or a text
// field on a line, from and to -1.
type caretItem struct {
	node                     dom.Ref
	from, to                 int
	line                     uint32
	left, top, right, bottom float64
	lineTop, lineBottom      float64
}

// caretItems are the text items of words ws, in the order laid out.
func caretItems(ws []placedWord) []caretItem {
	lu := func(v float64) float64 { return math.Round(v*64) / 64 }
	var items []caretItem
	for i, w := range ws {
		l, t, r, b := lu(w.x), lu(w.y), lu(w.x+w.wd), lu(w.y+w.h)
		if k := len(items) - 1; k >= 0 && items[k].node == w.node && items[k].line == w.line && items[k].to == i {
			it := &items[k]
			it.to = i + 1
			it.left, it.top, it.right, it.bottom = min(it.left, l), min(it.top, t), max(it.right, r), max(it.bottom, b)
			continue
		}
		items = append(items, caretItem{node: w.node, from: i, to: i + 1, line: w.line, left: l, top: t, right: r, bottom: b,
			lineTop: lu(w.top), lineBottom: lu(w.bottom)})
	}
	return items
}

// textHit is the text item that takes point (x, y), as Blink hit tests
// text: of the last items whose rect on whole pixels a pixel at the point
// overlaps, the first of its node's whose rect out to whole pixels holds
// the point.
func textHit(items []caretItem, x, y float64) (caretItem, bool) {
	for i := len(items) - 1; i >= 0; i-- {
		it := items[i]
		l, t, r, b := math.Round(it.left), math.Round(it.top), math.Round(it.right), math.Round(it.bottom)
		if l >= r || t >= b || x+1 <= l || x >= r || y+1 <= t || y >= b {
			continue
		}
		fx, fy := math.Floor(x), math.Floor(y)
		for _, o := range items {
			if o.node == it.node && fx >= math.Floor(o.left) && fx < math.Ceil(o.right) && fy >= math.Floor(o.top) && fy < math.Ceil(o.bottom) {
				return o, true
			}
		}
		break
	}
	return caretItem{}, false
}

// caretInLines is where the caret goes for point (x, y) in the lines of
// words ws, laid out as items.
func (p *Page) caretInLines(ws []placedWord, items []caretItem, x, y float64) (Node, int, bool) {
	below, above := -1, -1
	for i, it := range items {
		switch {
		case y < it.lineTop:
			if below < 0 || it.lineTop < items[below].lineTop {
				below = i
			}
		case y >= it.lineBottom:
			if above < 0 || it.lineBottom > items[above].lineBottom {
				above = i
			}
		default:
			return p.caretOnLine(ws, items, it.line, x, false)
		}
	}
	if below >= 0 {
		return p.caretIn(ws, lineEnd(items, items[below].line, true), math.Inf(-1))
	}
	return p.caretIn(ws, lineEnd(items, items[above].line, false), math.Inf(1))
}

// lineEnd is the item on line line of items that the caret goes to for a
// point before the line, if first, or after it: its first text item in
// layout order, or its last, unless a text field on it is farther out.
func lineEnd(items []caretItem, line uint32, first bool) caretItem {
	k := -1
	for i, it := range items {
		if it.line == line && it.from >= 0 && (!first || k < 0) {
			k = i
		}
	}
	for i, it := range items {
		if it.line == line && it.from < 0 && (k < 0 || first && it.left < items[k].left || !first && it.right > items[k].right) {
			k = i
		}
	}
	return items[k]
}

// fieldOf is text field r, or the one r is in, or 0.
func (p *Page) fieldOf(r dom.Ref) dom.Ref {
	for ; r != 0; r = p.doc.Parent(r) {
		if p.doc.IsElement(r) && p.node(r).IsTextField() {
			return r
		}
	}
	return 0
}

// withFields is items with an item for each text field on block b's
// lines, which the caret goes before or after as a whole, as in Blink: on
// the line of the text it is level with, or else on one with the fields
// it is level with, whose boxes make the line's height.
func (p *Page) withFields(b dom.Ref, items []caretItem) []caretItem {
	words := len(items)
	for r := p.doc.FirstChild(b); r != 0; r = nextNode(p.doc, r, b) {
		if !p.doc.IsElement(r) || !p.node(r).IsTextField() || p.blockOf(r) != b {
			continue
		}
		x, y, w, h, ok := p.node(r).bounds(true)
		if !ok || w <= 0 || h <= 0 {
			continue
		}
		it := caretItem{node: r, from: -1, to: -1, line: ^uint32(0) - uint32(len(items)), left: x, top: y, right: x + w, bottom: y + h, lineTop: y, lineBottom: y + h}
		for i, o := range items {
			if y >= o.lineBottom || y+h <= o.lineTop {
				continue
			}
			it.line, it.lineTop, it.lineBottom = o.line, o.lineTop, o.lineBottom
			if i >= words {
				it.lineTop, it.lineBottom = min(o.lineTop, y), max(o.lineBottom, y+h)
				for k := words; k < len(items); k++ {
					if items[k].line == it.line {
						items[k].lineTop, items[k].lineBottom = it.lineTop, it.lineBottom
					}
				}
			}
			break
		}
		items = append(items, it)
	}
	return items
}

// caretOnLine is where the caret goes for x on line line of items: in
// the item x is in, or the nearest after it, or before it; before it if
// it is an atom and the caret moves there by lines, as Blink has it.
func (p *Page) caretOnLine(ws []placedWord, items []caretItem, line uint32, x float64, move bool) (Node, int, bool) {
	in := func(it caretItem) (Node, int, bool) {
		if move && it.from >= 0 && ws[it.from].w.Kind == layout.WordAtom {
			return p.place(it.node, 0)
		}
		return p.caretIn(ws, it, x)
	}
	after, before := -1, -1
	for i, it := range items {
		switch {
		case it.line != line:
		case x < it.left:
			if after < 0 || it.left < items[after].left {
				after = i
			}
		case x >= it.right:
			if before < 0 || it.right > items[before].right {
				before = i
			}
		default:
			return in(it)
		}
	}
	if after >= 0 {
		return in(items[after])
	}
	return in(items[before])
}

// caretIn is the place in text item it nearest x, or before text field
// item it or after it.
func (p *Page) caretIn(ws []placedWord, it caretItem, x float64) (Node, int, bool) {
	if it.from < 0 {
		i := p.childIndex(it.node)
		if x >= (it.left+it.right)/2 {
			i++
		}
		return p.node(p.doc.Parent(it.node)), i, true
	}
	x = max(it.left, min(it.right, x))
	off, near := int32(-1), math.Inf(1)
	for _, w := range ws[it.from:it.to] {
		for _, q := range p.pensOf(w) {
			if d := math.Abs(w.x + float64(q.X) - x); d < near || off < 0 {
				off, near = q.Off, d
			}
		}
	}
	if off < 0 {
		off = ws[it.from].w.Off
	}
	return p.place(it.node, off)
}

// place is the caret's place at byte off of text node n, or before n if
// it is an element, or after it if an atom and off is 1.
func (p *Page) place(n dom.Ref, off int32) (Node, int, bool) {
	if p.doc.IsElement(n) {
		return p.node(p.doc.Parent(n)), p.childIndex(n) + int(off), true
	}
	return p.node(n), unitAtByte(p.doc.Data(n), int(off)), true
}

// LineMove is where the caret at UTF-16 offset off of text node n, or
// before <br> n, or before atom n if off is 0 or after it if 1, goes by
// the lines layout has in its editing host, or the document: on the line
// before if dir is -1 or after if 1, at x, or at
// the caret's own x if x is NaN; or at the start of its line if dir is
// -2, or the end if 2. The caret is on the line a wrap ends, not the one
// it starts, if upstream. Past the first or last line it goes to the
// start or end of the host. It is the node and offset, or a node and the
// index of a child in it, whether the caret is on the line before a wrap
// there, and the caret's x before the move.
func (p *Page) LineMove(n Node, off int, upstream bool, dir int, x float64) (Node, int, bool, float64, bool) {
	if m, ok := n.viewed(); ok {
		return p.lineMoveIn(m, off, upstream, dir, x)
	}
	if n.IsZero() || !p.layoutNow() {
		return Node{}, 0, false, 0, false
	}
	p.ungenerate()
	root := n.EditingHost()
	if root.IsZero() {
		root = p.DocumentElement()
	}
	var ws []placedWord
	p.words(root.ref(), func(pw placedWord) { ws = append(ws, pw) })
	b := int32(0)
	switch {
	case p.doc.Kind(n.ref()) == dom.KindText:
		b = int32(byteAtUnit(p.doc.Data(n.ref()), off))
	case p.atomic(n.ref()):
		b = int32(min(off, 1))
	}
	at := caretWord(ws, n.ref(), b, upstream)
	if at < 0 {
		return Node{}, 0, false, 0, false
	}
	pw := ws[at]
	if pens := p.pensOf(pw); math.IsNaN(x) && len(pens) > 0 {
		x = pw.x + penX(pens, b)
	}
	items := caretItems(ws)
	lines := lineOrder(ws)
	k := slices.Index(lines, pw.line)
	switch dir {
	case -2, 2:
		var first, last int = -1, -1
		for i, it := range items {
			if it.line == pw.line {
				if first < 0 {
					first = i
				}
				last = i
			}
		}
		if dir < 0 {
			rn, ro, ok := p.caretIn(ws, items[first], math.Inf(-1))
			return rn, ro, false, x, ok
		}
		rn, ro, up := p.lineEnd(ws, items, lines, k, last)
		return rn, ro, up, x, true
	}
	if k+dir < 0 {
		return root, 0, false, x, true
	}
	if k+dir >= len(lines) {
		kids := 0
		for c := p.doc.FirstChild(root.ref()); c != 0; c = p.doc.Next(c) {
			kids++
		}
		return root, kids, false, x, true
	}
	rn, ro, ok := p.caretOnLine(ws, items, lines[k+dir], x, true)
	return rn, ro, ok && p.wrapsAt(ws, lines, k+dir, rn.ref(), ro), x, ok
}

// lineMoveIn is LineMove for m, a node homed in the view of the document
// of an about:blank frame that holds it, by the view's lines.
func (p *Page) lineMoveIn(m Node, off int, upstream bool, dir int, x float64) (to Node, at int, up bool, from float64, ok bool) {
	m.p.in(func() { to, at, up, from, ok = m.p.LineMove(m, off, upstream, dir, x) })
	return p.node(to.ref()).orZero(), at, up, from, ok
}

// caretWord is the index of the word in ws the caret at byte b of node n
// is in or by: the word it is in, or the one it starts if downstream, or
// ends if upstream; failing those, if upstream, the last that ends before
// it, or else one it starts or ends, or the last that ends before it.
func caretWord(ws []placedWord, n dom.Ref, b int32, upstream bool) int {
	in, before := -1, -1
	for i, w := range ws {
		if w.node != n {
			continue
		}
		if w.w.Kind == layout.WordBreak {
			return i
		}
		lo, hi := w.w.Off, w.w.Off+int32(w.w.N)
		switch {
		case b > lo && b < hi, b == lo && !upstream, b == hi && upstream:
			return i
		case b >= lo && b <= hi:
			if in < 0 {
				in = i
			}
		case hi < b:
			before = i
		}
	}
	if upstream && before >= 0 {
		return before
	}
	if in >= 0 {
		return in
	}
	if before >= 0 {
		return before
	}
	for i, w := range ws {
		if w.node == n {
			return i
		}
	}
	return -1
}

// lineOrder are the lines of words ws in the order layout made them.
func lineOrder(ws []placedWord) []uint32 {
	var lines []uint32
	for _, w := range ws {
		lines = append(lines, w.line)
	}
	slices.Sort(lines)
	return slices.Compact(lines)
}

// lineEnd is the end of line lines[k], whose last item is items[last]:
// past the spaces its text wraps after, the place the next line starts,
// on the line before it.
func (p *Page) lineEnd(ws []placedWord, items []caretItem, lines []uint32, k, last int) (Node, int, bool) {
	it := items[last]
	rn, ro, _ := p.caretIn(ws, it, math.Inf(1))
	if p.doc.IsElement(it.node) || k+1 >= len(lines) {
		return rn, ro, false
	}
	for _, w := range ws {
		if w.line != lines[k+1] {
			continue
		}
		if w.node != it.node {
			break
		}
		data := p.doc.Data(it.node)
		from := byteAtUnit(data, ro)
		if int(w.w.Off) > from && len(bytes.TrimLeft(data[from:w.w.Off], " \t\n\r\f")) == 0 {
			return rn, unitAtByte(data, int(w.w.Off)), true
		}
		break
	}
	return rn, ro, false
}

// wrapsAt reports whether (n, off) is where line lines[k] wraps into the
// next: the start of the next line's first word.
func (p *Page) wrapsAt(ws []placedWord, lines []uint32, k int, n dom.Ref, off int) bool {
	if k+1 >= len(lines) || p.doc.Kind(n) != dom.KindText {
		return false
	}
	for _, w := range ws {
		if w.line == lines[k+1] {
			return w.node == n && w.w.Kind != layout.WordBreak && unitAtByte(p.doc.Data(n), int(w.w.Off)) == off
		}
	}
	return false
}
