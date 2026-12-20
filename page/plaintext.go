package page

import (
	"strings"
	"unicode/utf8"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/layout"
	"github.com/samyfodil/avrid/style"
)

// PlainText is the text of the range from boundary point (sn, so) to
// (en, eo), offsets in UTF-16 code units, as Chrome's text iterator gives
// it for a selection's toString: the text its laid out text nodes show,
// white space collapsed over each inline formatting context as a whole;
// a line break for each br, after each block-level box text came in when
// something laid out follows it, with another after a p, and before one
// unless a line break came just before it; and a tab before each table
// cell but its table's first. Unlike innerText, it keeps line breaks at
// either end.
func (p *Page) PlainText(sn Node, so int, en Node, eo int) string {
	return p.plainText(sn, so, en, eo, false)
}

// CopiedText is the text copying the range from boundary point (sn, so)
// to (en, eo) puts on the clipboard, as Chrome takes it: PlainText's,
// with each text field's value on a line of its own, an image's alt text,
// text as it is before text-transform, and none of what user-select: none
// keeps from being selected.
func (p *Page) CopiedText(sn Node, so int, en Node, eo int) string {
	return p.plainText(sn, so, en, eo, true)
}

func (p *Page) plainText(sn Node, so int, en Node, eo int, copying bool) string {
	if !sn.node() || !en.node() || !p.styleNow() {
		return ""
	}
	p.ungenerate()
	d := p.doc
	t := plainText{p: p, d: d, sc: sn.ref(), ec: en.ref(), so: so, eo: eo, copying: copying, shown: map[dom.Ref][]byte{}}
	if charData(d, t.sc) {
		t.so = byteAtUnit(d.Data(t.sc), so)
	}
	if charData(d, t.ec) {
		t.eo = byteAtUnit(d.Data(t.ec), eo)
	}
	t.run()
	return t.out.String()
}

type plainText struct {
	p      *Page
	d      *dom.Document
	sc, ec dom.Ref
	so, eo int
	// copying is set for CopiedText.
	copying bool
	out     strings.Builder
	// last is the last character written, 0 after a replaced element;
	// emitted whether anything was, and sawText whether a text node was
	// reached.
	last    byte
	emitted bool
	sawText bool
	// shown has for each text node whose inline formatting context was
	// laid out the byte each of its bytes shows as, 0 where it collapses.
	shown map[dom.Ref][]byte
}

func charData(d *dom.Document, n dom.Ref) bool {
	k := d.Kind(n)
	return k == dom.KindText || k == dom.KindComment || k == dom.KindPI
}

// nextSkipping is the node after n and its descendants in tree order.
func nextSkipping(d *dom.Document, n dom.Ref) dom.Ref {
	for ; n != 0; n = d.Parent(n) {
		if k := d.Next(n); k != 0 {
			return k
		}
	}
	return 0
}

// inside reports whether n is a descendant of a, not a itself.
func inside(d *dom.Document, n, a dom.Ref) bool {
	for n = d.Parent(n); n != 0; n = d.Parent(n) {
		if n == a {
			return true
		}
	}
	return false
}

func (t *plainText) run() {
	d := t.d
	node := t.startNode()
	past := t.pastLast()
	var endNode dom.Ref
	if !charData(d, t.ec) && t.eo > 0 {
		endNode = childAt(d, t.ec, t.eo-1)
	}
	for node != 0 && node != past {
		if node == t.ec && t.eo == 0 {
			t.offsetZero(node)
			return
		}
		descend := false
		switch {
		case !t.laidOut(node):
			descend = t.contents(node)
		case t.copying && t.p.unselectable(node):
			descend = d.Kind(node) == dom.KindElement
		case d.Kind(node) == dom.KindText:
			t.text(node)
		case t.copying && t.p.node(node).IsTextField():
			t.field(node)
		case t.replaced(node):
			t.replacedElement(node)
			descend = !d.IsHTML(node, dom.TagImg) && !t.p.node(node).IsTextField()
		default:
			if d.IsHTML(node, dom.TagBr) {
				t.emit('\n')
			} else {
				t.offsetZero(node)
			}
			descend = true
		}
		var next dom.Ref
		if descend {
			next = d.FirstChild(node)
		}
		if next == 0 {
			if past != 0 && inside(d, past, node) {
				return
			}
			next = d.Next(node)
			for parent := d.Parent(node); next == 0 && parent != 0; parent = d.Parent(node) {
				if node == endNode || inside(d, t.ec, parent) {
					return
				}
				had := t.laidOut(node)
				node = parent
				if had || t.block(node) {
					t.exit(node)
				}
				next = d.Next(node)
			}
		}
		node = next
	}
}

// replacedElement writes what element n, taken as a whole, gives: an
// image's alt text when copying, else nothing.
func (t *plainText) replacedElement(n dom.Ref) {
	if s := t.p.renderedStyle(n); s.Flags&style.Hidden != 0 {
		return
	}
	d := t.d
	t.emitted, t.last = true, 0
	if !t.copying || !d.IsHTML(n, dom.TagImg) && !(d.IsHTML(n, dom.TagInput) && strings.EqualFold(t.attr(n, "type"), "image")) {
		return
	}
	if alt := t.attr(n, "alt"); alt != "" {
		t.out.WriteString(alt)
		t.last = alt[len(alt)-1]
	}
}

func (t *plainText) attr(n dom.Ref, name string) string {
	v, _ := t.p.node(n).Attr(name)
	return v
}

// field writes the value of text field n, as copying enters it: in the
// block of its own the field shows it in, a password's masked.
func (t *plainText) field(n dom.Ref) {
	f := t.p.node(n)
	if s := t.p.renderedStyle(n); s.Flags&style.Hidden != 0 {
		return
	}
	v := f.Value()
	if t.d.IsHTML(n, dom.TagInput) && strings.EqualFold(t.attr(n, "type"), "password") {
		v = strings.Repeat("\u2022", utf8.RuneCountInString(v))
	}
	if t.last != '\n' {
		t.emit('\n')
	}
	if v == "" {
		return
	}
	t.out.WriteString(v)
	t.last, t.sawText = v[len(v)-1], true
	t.emit('\n')
}

func (t *plainText) startNode() dom.Ref {
	d := t.d
	if charData(d, t.sc) {
		return t.sc
	}
	if k := childAt(d, t.sc, t.so); k != 0 {
		return k
	}
	if t.so == 0 {
		return t.sc
	}
	return nextSkipping(d, t.sc)
}

// pastLast is the first node after the range that is laid out.
func (t *plainText) pastLast() dom.Ref {
	d := t.d
	if !charData(d, t.ec) && t.notSkipped(t.ec) {
		for k := childAt(d, t.ec, t.eo); k != 0; k = d.Next(k) {
			if t.notSkipped(k) {
				return k
			}
		}
	}
	for n := t.ec; n != 0; {
		parent := d.Parent(n)
		if parent != 0 && t.notSkipped(parent) {
			if k := d.Next(n); k != 0 {
				return k
			}
		}
		n = parent
	}
	return 0
}

func (t *plainText) notSkipped(n dom.Ref) bool { return t.laidOut(n) || t.contents(n) }

func (t *plainText) contents(n dom.Ref) bool {
	if t.d.Kind(n) != dom.KindElement {
		return false
	}
	s := t.p.renderedStyle(n)
	return s != nil && s.Display == style.DisplayContents
}

// laidOut reports whether node n has a box, as a layout object in Chrome.
func (t *plainText) laidOut(n dom.Ref) bool {
	d := t.d
	switch d.Kind(n) {
	case dom.KindDocument:
		return true
	case dom.KindElement:
		s := t.p.renderedStyle(n)
		return s != nil && s.Display != style.DisplayNone && s.Display != style.DisplayContents && t.inBox(n)
	case dom.KindText:
		if !t.inBox(n) {
			return false
		}
		for _, c := range d.Data(n) {
			if !isCollapsible(c) {
				return true
			}
		}
		s := t.p.renderedStyle(t.parentBox(n))
		if s == nil {
			return false
		}
		if ws := s.WhiteSpace; ws == style.WSPre || ws == style.WSPreWrap || ws == style.WSPreLine {
			return len(d.Data(n)) > 0
		}
		for k := d.Prev(n); k != 0; k = d.Prev(k) {
			if t.laidOut(k) {
				return t.inlineLevel(k)
			}
		}
		return false
	}
	return false
}

func isCollapsible(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' }

// inBox reports whether n's parent lays out its children: it has a box,
// or display: contents in one, that is not replaced, and n is not a
// child of a shadow host that no slot takes.
func (t *plainText) inBox(n dom.Ref) bool {
	d := t.d
	e := d.Parent(n)
	if e == 0 {
		return false
	}
	if d.Kind(e) == dom.KindDocument {
		return d.Kind(n) == dom.KindElement
	}
	if d.Kind(e) != dom.KindElement || layout.AtomicLeaf(d, e) {
		return false
	}
	if _, host := d.ShadowRoot(e); host && d.AssignedSlot(n) == 0 {
		return false
	}
	return t.laidOut(e) || t.contents(e) && t.inBox(e)
}

// parentBox is the element whose box n is in, past display: contents.
func (t *plainText) parentBox(n dom.Ref) dom.Ref {
	e := t.d.Parent(n)
	for e != 0 && t.contents(e) {
		e = t.d.Parent(e)
	}
	return e
}

// replaced reports whether element n is one the text iterator takes as a
// whole: an image, a frame, a form control or a legend.
func (t *plainText) replaced(n dom.Ref) bool {
	d := t.d
	if d.Kind(n) != dom.KindElement {
		return false
	}
	if layout.AtomicLeaf(d, n) {
		return true
	}
	if d.NS(n) != dom.NSHTML {
		return false
	}
	switch d.Tag(n) {
	case dom.TagButton, dom.TagFieldset, dom.TagOutput, dom.TagLegend:
		return true
	}
	return false
}

func (t *plainText) inlineLevel(n dom.Ref) bool {
	if t.d.Kind(n) == dom.KindText {
		return true
	}
	s := t.p.renderedStyle(n)
	if s == nil || s.Float != style.FloatNone || s.Position == style.PosAbsolute || s.Position == style.PosFixed {
		return false
	}
	return s.Display == style.DisplayInline || s.Display == style.DisplayInlineBlock || s.Display == style.DisplayInlineTable
}

// block reports whether element n has a block container's box, or a
// table's.
func (t *plainText) block(n dom.Ref) bool {
	d := t.d
	if d.Kind(n) != dom.KindElement || !t.laidOut(n) || layout.AtomicLeaf(d, n) {
		return false
	}
	switch t.p.renderedStyle(n).Display {
	case style.DisplayBlock, style.DisplayListItem, style.DisplayTable, style.DisplayCaption, style.DisplayCell,
		style.DisplayInlineBlock, style.DisplayInlineTable:
		return true
	}
	return false
}

// newlines reports whether the text iterator puts a line break before
// and after node n.
func (t *plainText) newlines(n dom.Ref) bool {
	d := t.d
	if d.Kind(n) != dom.KindElement {
		return false
	}
	if !t.laidOut(n) {
		if t.contents(n) || d.NS(n) != dom.NSHTML {
			return false
		}
		switch d.Tag(n) {
		case dom.TagBlockquote, dom.TagDd, dom.TagDiv, dom.TagDl, dom.TagDt, dom.TagH1, dom.TagH2, dom.TagH3,
			dom.TagH4, dom.TagH5, dom.TagH6, dom.TagHr, dom.TagLi, dom.TagListing, dom.TagOl, dom.TagP,
			dom.TagPre, dom.TagTr, dom.TagUl:
			return true
		}
		return false
	}
	if d.IsHTML(n, dom.TagOption) || d.IsHTML(n, dom.TagOptgroup) || d.IsHTML(n, dom.TagBody) {
		return false
	}
	s := t.p.renderedStyle(n)
	switch s.Display {
	case style.DisplayCell:
		return false
	case style.DisplayRow:
		tb := t.tableOf(n)
		return tb != 0 && t.p.renderedStyle(tb).Display != style.DisplayInlineTable
	}
	return t.block(n) && !t.inlineLevel(n) && s.Float == style.FloatNone && s.Position != style.PosAbsolute && s.Position != style.PosFixed
}

func (t *plainText) tableOf(n dom.Ref) dom.Ref {
	for e := t.d.Parent(n); e != 0 && t.d.Kind(e) == dom.KindElement; e = t.d.Parent(e) {
		if s := t.p.renderedStyle(e); s != nil && (s.Display == style.DisplayTable || s.Display == style.DisplayInlineTable) {
			return e
		}
	}
	return 0
}

// firstCell reports whether table cell n is its table's first.
func (t *plainText) firstCell(n dom.Ref) bool {
	tb := t.tableOf(n)
	if tb == 0 {
		return true
	}
	d := t.d
	for k := d.FirstChild(tb); k != 0; k = nextIn(d, tb, k) {
		if d.Kind(k) == dom.KindElement && t.laidOut(k) && t.p.renderedStyle(k).Display == style.DisplayCell {
			return k == n
		}
	}
	return true
}

func (t *plainText) emit(c byte) {
	t.out.WriteByte(c)
	t.last, t.emitted = c, true
}

// offsetZero writes what the text iterator writes on reaching node n: a
// tab before a table cell, a line break before a block-level box or a
// space before an inline table, where it shows where n begins.
func (t *plainText) offsetZero(n dom.Ref) {
	d := t.d
	var c byte
	switch s := t.p.renderedStyle(n); {
	case d.Kind(n) == dom.KindElement && t.laidOut(n) && s.Display == style.DisplayCell:
		if t.firstCell(n) {
			return
		}
		c = '\t'
	case t.newlines(n):
		c = '\n'
	case d.Kind(n) == dom.KindElement && t.laidOut(n) && s.Display == style.DisplayInlineTable:
		c = ' '
	default:
		return
	}
	if t.showsStart(n) {
		t.emit(c)
	}
}

// showsStart reports whether a character is needed to show where node n
// begins: unless a line break came just before it, if anything came
// before it, or the range starts out of n, or before it after content
// with text in its parent, on a line before n.
func (t *plainText) showsStart(n dom.Ref) bool {
	d := t.d
	switch {
	case t.last == '\n':
		return false
	case t.emitted:
		return true
	case n == t.sc:
		return false
	case !inside(d, n, t.sc):
		return true
	case t.so == 0:
		return false
	}
	for k := childAt(d, t.sc, t.so-1); k != 0; k = d.Prev(k) {
		if t.laidOut(k) {
			return t.hasText(k)
		}
	}
	return false
}

// hasText reports whether node n shows text or is replaced content.
func (t *plainText) hasText(n dom.Ref) bool {
	d := t.d
	if d.Kind(n) == dom.KindText {
		return t.laidOut(n) && strings.IndexFunc(string(d.Data(n)), func(r rune) bool { return r > ' ' }) >= 0
	}
	if t.replaced(n) {
		return true
	}
	for k := d.FirstChild(n); k != 0; k = d.Next(k) {
		if t.laidOut(k) && t.hasText(k) {
			return true
		}
	}
	return false
}

// exit writes what the text iterator writes on leaving node n: a line
// break after a block-level box, and another after a p, if text came
// before and something laid out follows; or a space after an inline
// table.
func (t *plainText) exit(n dom.Ref) {
	if !t.emitted {
		return
	}
	d := t.d
	wrote := false
	if t.sawText && t.newlines(n) && t.followed(n) {
		extra := d.IsHTML(n, dom.TagP) && t.laidOut(n) && !t.inlineLevel(n)
		if t.last != '\n' {
			t.emit('\n')
			wrote = true
		}
		if extra {
			t.emit('\n')
			wrote = true
		}
	}
	if !wrote && d.Kind(n) == dom.KindElement && t.laidOut(n) && t.p.renderedStyle(n).Display == style.DisplayInlineTable {
		t.emit(' ')
	}
}

// followed reports whether anything laid out comes after node n and its
// descendants.
func (t *plainText) followed(n dom.Ref) bool {
	for k := nextSkipping(t.d, n); k != 0; k = nextSkipping(t.d, k) {
		if t.laidOut(k) {
			return true
		}
	}
	return false
}

// text writes what text node k shows in the range.
func (t *plainText) text(k dom.Ref) {
	t.sawText = true
	d := t.d
	e := t.parentBox(k)
	s := t.p.renderedStyle(e)
	if s == nil || s.Flags&style.Hidden != 0 {
		return
	}
	data := d.Data(k)
	from, to := 0, len(data)
	if k == t.ec {
		to = min(t.eo, len(data))
	}
	if k == t.sc {
		from = min(t.so, to)
	}
	shown := t.shownIn(k)
	var b []byte
	for i := from; i < to; i++ {
		if c := shown[i]; c != 0 {
			b = append(b, c)
		}
	}
	if len(b) == 0 {
		return
	}
	switch tr := s.TextTransform; {
	case t.copying:
	case tr == style.TransformCapitalize:
		prev, _ := utf8.DecodeLastRune(data[:from])
		if from == 0 {
			prev = layout.PrevChar(d, t.p.renderedStyle, k)
		}
		b = layout.CaseText(nil, b, tr, prev)
	case tr == style.TransformUppercase || tr == style.TransformLowercase:
		b = layout.CaseText(nil, b, tr, ' ')
	}
	t.out.Write(b)
	t.last, t.emitted = b[len(b)-1], true
}

// shownIn is what each byte of text node k shows as, 0 where its white
// space collapses, from the whole of its inline formatting context.
func (t *plainText) shownIn(k dom.Ref) []byte {
	if s, ok := t.shown[k]; ok {
		return s
	}
	root := t.parentBox(k)
	for root != 0 && t.d.Kind(root) == dom.KindElement && t.inlineLevel(root) && t.p.renderedStyle(root).Display == style.DisplayInline {
		root = t.parentBox(root)
	}
	c := collapser{t: t, lineStart: true}
	c.walk(root)
	if s, ok := t.shown[k]; ok {
		return s
	}
	s := make([]byte, len(t.d.Data(k)))
	t.shown[k] = s
	return s
}

// collapser collapses white space over an inline formatting context as
// CSS does: a run of collapsible spaces shows as its first, as a space,
// and none at the start or the end of a line.
type collapser struct {
	t         *plainText
	pending   []byte
	at        int
	lineStart bool
}

func (c *collapser) space() {
	if c.pending != nil {
		c.pending[c.at] = ' '
		c.pending = nil
	}
}

func (c *collapser) walk(e dom.Ref) {
	t, d := c.t, c.t.d
	for k := d.FirstChild(e); k != 0; k = d.Next(k) {
		switch d.Kind(k) {
		case dom.KindText:
			c.text(k)
		case dom.KindElement:
			s := t.p.renderedStyle(k)
			switch {
			case s == nil || s.Display == style.DisplayNone:
			case s.Display == style.DisplayContents:
				c.walk(k)
			case d.IsHTML(k, dom.TagBr):
				c.pending, c.lineStart = nil, true
			case s.Float != style.FloatNone || s.Position == style.PosAbsolute || s.Position == style.PosFixed:
			case s.Display == style.DisplayInline && !layout.AtomicLeaf(d, k):
				c.walk(k)
			case t.inlineLevel(k):
				c.space()
				c.lineStart = false
			default:
				c.pending, c.lineStart = nil, true
			}
		}
	}
}

func (c *collapser) text(k dom.Ref) {
	t := c.t
	data := t.d.Data(k)
	out := make([]byte, len(data))
	t.shown[k] = out
	s := t.p.renderedStyle(t.parentBox(k))
	if s == nil {
		return
	}
	ws := s.WhiteSpace
	keep, lines := ws == style.WSPre || ws == style.WSPreWrap, ws == style.WSPre || ws == style.WSPreWrap || ws == style.WSPreLine
	for i, ch := range data {
		switch {
		case keep:
			c.space()
			out[i], c.lineStart = ch, ch == '\n'
		case ch == '\n' && lines:
			out[i], c.pending, c.lineStart = '\n', nil, true
		case isCollapsible(ch):
			if c.pending == nil && !c.lineStart {
				c.pending, c.at = out, i
			}
		default:
			c.space()
			out[i], c.lineStart = ch, false
		}
	}
}
