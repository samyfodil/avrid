package page

import (
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/layout"
	"github.com/samyfodil/avrid/style"
)

// InnerText is element n's innerText, as the HTML standard's rendered
// text collection steps give it and Chrome computes it: the text its
// rendered descendant text nodes show, white space collapsed as white-space
// collapses it in each inline formatting context and text-transform
// applied, nothing from what is hidden, a line break for each br, one
// before and after a block-level box and two around a p, a tab after each
// table cell but a row's last and a line break after each row but a
// table's last, and a select's options on lines of their own. An element
// that is not rendered gives its textContent.
func (n Node) InnerText() string {
	if !n.node() || !n.p.doc.IsElement(n.ref()) {
		return n.Text()
	}
	p := n.p
	if !n.inPage() || !p.styleNow() {
		return n.Text()
	}
	p.ungenerate()
	s := p.renderedStyle(n.ref())
	if s == nil || s.Display == style.DisplayNone {
		return n.Text()
	}
	c := textCollector{p: p, d: p.doc, levels: make([]textLevel, 1, 4)}
	c.children(n.ref())
	c.flush()
	return joinText(c.levels[0].out)
}

// RangeText is the text of the part of the document from boundary point
// (sn, so) to (en, eo), offsets in UTF-16 code units, as innerText has the
// text of an element: the text a selection copies.
func (p *Page) RangeText(sn Node, so int, en Node, eo int) string {
	if !sn.node() || !en.node() || !p.styleNow() {
		return ""
	}
	d := p.doc
	sp := &textSpan{sn: sn.ref(), en: en.ref(), so: so, eo: eo}
	if d.Kind(sp.sn) == dom.KindText {
		sp.so = byteAtUnit(d.Data(sp.sn), so)
	}
	if d.Kind(sp.en) == dom.KindText {
		sp.eo = byteAtUnit(d.Data(sp.en), eo)
	}
	if sp.sn == sp.en && sp.so >= sp.eo {
		return ""
	}
	sp.from, sp.to = boundary(d, sp.sn, sp.so), boundary(d, sp.en, sp.eo)
	// The element the range is in, whose text is collected within it.
	e := sp.en
	for e != 0 && !(d.IsElement(e) && hasKey(sp.from, e)) {
		e = d.Parent(e)
	}
	if e == 0 {
		return ""
	}
	p.ungenerate()
	c := textCollector{p: p, d: d, levels: make([]textLevel, 1, 4), span: sp}
	c.children(e)
	c.flush()
	return joinText(c.levels[0].out)
}

// renderedStyle is element e's computed style, or nil if it is not styled,
// as in a subtree display: none leaves out.
func (p *Page) renderedStyle(e dom.Ref) *style.Style {
	r := p.styleOf(e)
	if r == 0 {
		return nil
	}
	return style.Get(p.mem, r)
}

// textItem is text innerText gives, or if it is empty, a required line
// break count.
type textItem struct {
	s  string
	br int
}

// textSeg is a piece of an inline formatting context: text, its spaces
// collapsed unless keep and its line breaks kept if lines; a br; an atomic
// inline, whose text items are atom; or a float or an out-of-flow box,
// whose text items are atom too but which spaces collapse across.
type textSeg struct {
	kind  uint8
	s     string
	keep  bool
	lines bool
	atom  []textItem
}

const (
	segText = iota
	segBreak
	segAtom
	segFloat
)

// textLevel is the text of an atomic inline, or the element innerText is
// asked of: the items its finished inline formatting contexts gave and the
// one being gathered.
type textLevel struct {
	out []textItem
	ifc []textSeg
}

type textCollector struct {
	p      *Page
	d      *dom.Document
	levels []textLevel
	// span, if set, bounds what is collected to a range of the document.
	span *textSpan
}

// textSpan is a range: the nodes and offsets, bytes in text, of its
// ends, and the boundaries of the elements its ends are in.
type textSpan struct {
	sn, en   dom.Ref
	so, eo   int
	from, to map[dom.Ref]int
}

// boundary is where boundary point (n, o) is among the children of each
// element it is in, in half steps: 2i+1 for child i that holds it, 2o for
// the place o it is at in n's.
func boundary(d *dom.Document, n dom.Ref, o int) map[dom.Ref]int {
	at := map[dom.Ref]int{}
	if d.Kind(n) == dom.KindElement {
		at[n] = 2 * o
	}
	for p := d.Parent(n); p != 0; n, p = p, d.Parent(p) {
		i := 0
		for k := d.FirstChild(p); k != 0 && k != n; k = d.Next(k) {
			i++
		}
		at[p] = 2*i + 1
	}
	return at
}

func hasKey(m map[dom.Ref]int, k dom.Ref) bool {
	_, ok := m[k]
	return ok
}

// within reports whether child i of element e is in the span, at least
// in part.
func (t *textSpan) within(e dom.Ref, i int) bool {
	k := 2*i + 1
	if f, ok := t.from[e]; ok && k < f {
		return false
	}
	if to, ok := t.to[e]; ok && k > to {
		return false
	}
	return true
}

func (c *textCollector) cur() *textLevel { return &c.levels[len(c.levels)-1] }

func (c *textCollector) children(e dom.Ref) {
	d := c.d
	_, host := d.ShadowRoot(e)
	i := -1
	for k := d.FirstChild(e); k != 0; k = d.Next(k) {
		i++
		if host && d.AssignedSlot(k) == 0 || c.span != nil && !c.span.within(e, i) {
			continue
		}
		switch d.Kind(k) {
		case dom.KindText:
			c.text(k, e)
		case dom.KindElement:
			c.element(k)
		}
	}
}

func (c *textCollector) text(k, parent dom.Ref) {
	s := c.p.renderedStyle(parent)
	if s == nil || s.Flags&style.Hidden != 0 || c.d.IsHTML(parent, dom.TagTextarea) {
		return
	}
	l := c.cur()
	b := c.d.Data(k)
	prev := rune(-1)
	if sp := c.span; sp != nil {
		from, to := 0, len(b)
		if k == sp.en {
			to = min(sp.eo, len(b))
		}
		if k == sp.sn {
			from = min(sp.so, to)
		}
		if from > 0 {
			prev, _ = utf8.DecodeLastRune(b[:from])
		}
		b = b[from:to]
	}
	switch t := s.TextTransform; t {
	case style.TransformCapitalize:
		if prev < 0 {
			prev = layout.PrevChar(c.d, c.p.renderedStyle, k)
		}
		b = layout.CaseText(nil, b, t, prev)
	case style.TransformUppercase, style.TransformLowercase:
		b = layout.CaseText(nil, b, t, ' ')
	}
	ws := s.WhiteSpace
	l.ifc = append(l.ifc, textSeg{kind: segText, s: string(b), keep: ws == style.WSPre || ws == style.WSPreWrap, lines: ws == style.WSPreLine})
}

func (c *textCollector) element(e dom.Ref) {
	d := c.d
	s := c.p.renderedStyle(e)
	if s == nil || s.Display == style.DisplayNone {
		return
	}
	if s.Display == style.DisplayContents {
		c.children(e)
		return
	}
	visible := s.Flags&style.Hidden == 0
	if d.IsHTML(e, dom.TagBr) {
		if visible {
			l := c.cur()
			l.ifc = append(l.ifc, textSeg{kind: segBreak})
		}
		return
	}
	leaf := layout.AtomicLeaf(d, e)
	if s.Float != style.FloatNone || s.Position == style.PosAbsolute || s.Position == style.PosFixed {
		c.box(segFloat, func() {
			n := b2i(visible)
			if d.IsHTML(e, dom.TagP) {
				n *= 2
			}
			c.lines(n)
			if !leaf {
				c.children(e)
			}
			c.lines(n)
		})
		return
	}
	if leaf {
		if d.IsHTML(e, dom.TagSelect) {
			c.atom(func() { c.options(e) })
		} else {
			c.atom(nil)
		}
		return
	}
	switch disp := s.Display; disp {
	case style.DisplayInline:
		if d.IsHTML(e, dom.TagP) {
			c.lines(2 * b2i(visible))
			c.children(e)
			c.lines(2 * b2i(visible))
			return
		}
		c.children(e)
	case style.DisplayInlineBlock, style.DisplayInlineTable:
		c.atom(func() { c.children(e) })
	default:
		n := 0
		if visible && (disp.BlockLevel() || disp == style.DisplayCaption) {
			n = 1
			if d.IsHTML(e, dom.TagP) {
				n = 2
			}
		}
		c.lines(n)
		c.children(e)
		c.lines(n)
		switch {
		case visible && disp == style.DisplayCell && !c.lastOf(e, style.DisplayCell):
			l := c.cur()
			l.out = append(l.out, textItem{s: "\t"})
		case visible && disp == style.DisplayRow && !c.lastRow(e):
			l := c.cur()
			l.out = append(l.out, textItem{s: "\n"})
		}
	}
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// lines ends the inline formatting context being gathered and adds n
// required line breaks if n is not 0.
func (c *textCollector) lines(n int) {
	c.flush()
	if n > 0 {
		l := c.cur()
		l.out = append(l.out, textItem{br: n})
	}
}

// atom gathers what f adds as the text of an atomic inline.
func (c *textCollector) atom(f func()) { c.box(segAtom, f) }

// box gathers what f adds as the text of a box of its own, an atomic
// inline or a float or out-of-flow box as kind says.
func (c *textCollector) box(kind uint8, f func()) {
	c.levels = append(c.levels, textLevel{})
	if f != nil {
		f()
	}
	c.flush()
	out := c.cur().out
	c.levels = c.levels[:len(c.levels)-1]
	l := c.cur()
	l.ifc = append(l.ifc, textSeg{kind: kind, atom: out})
}

// options adds the text of select e's options, each on a line of its own.
func (c *textCollector) options(e dom.Ref) {
	d := c.d
	for k := d.FirstChild(e); k != 0; k = d.Next(k) {
		switch {
		case d.IsHTML(k, dom.TagOption):
			c.option(k)
		case d.IsHTML(k, dom.TagOptgroup):
			for o := d.FirstChild(k); o != 0; o = d.Next(o) {
				if d.IsHTML(o, dom.TagOption) {
					c.option(o)
				}
			}
		}
	}
}

// option adds option o's text, its white space stripped and collapsed, as
// the text IDL attribute has it.
func (c *textCollector) option(o dom.Ref) {
	d := c.d
	var b []byte
	for k := d.FirstChild(o); k != 0; k = nextIn(d, o, k) {
		if d.IsHTML(k, dom.TagScript) || d.Is(k, dom.NSSVG, dom.TagScript) {
			for l := d.LastChild(k); l != 0; l = d.LastChild(k) {
				k = l
			}
			continue
		}
		if d.Kind(k) == dom.KindText {
			b = append(b, d.Data(k)...)
		}
	}
	c.lines(1)
	if t := strings.Join(strings.FieldsFunc(string(b), isASCIISpace), " "); t != "" {
		l := c.cur()
		l.out = append(l.out, textItem{s: t})
	}
	c.lines(1)
}

func isASCIISpace(r rune) bool {
	return r == ' ' || r == '\t' || r == '\n' || r == '\f' || r == '\r'
}

// lastOf reports whether no rendered sibling after element e has display
// disp.
func (c *textCollector) lastOf(e dom.Ref, disp style.Display) bool {
	for k := c.d.Next(e); k != 0; k = c.d.Next(k) {
		if c.d.IsElement(k) {
			if s := c.p.renderedStyle(k); s != nil && s.Display == disp {
				return false
			}
		}
	}
	return true
}

// lastRow reports whether table row e is its table's last: no row follows
// it in its row group or in the row groups after that.
func (c *textCollector) lastRow(e dom.Ref) bool {
	if !c.lastOf(e, style.DisplayRow) {
		return false
	}
	g := c.d.Parent(e)
	s := c.p.renderedStyle(g)
	if s == nil || s.Display != style.DisplayRowGroup && s.Display != style.DisplayHeaderGroup && s.Display != style.DisplayFooterGroup {
		return true
	}
	for k := c.d.Next(g); k != 0; k = c.d.Next(k) {
		if !c.d.IsElement(k) {
			continue
		}
		if s := c.p.renderedStyle(k); s != nil && s.Display == style.DisplayRow {
			return false
		}
		for r := c.d.FirstChild(k); r != 0; r = c.d.Next(r) {
			if c.d.IsElement(r) {
				if s := c.p.renderedStyle(r); s != nil && s.Display == style.DisplayRow {
					return false
				}
			}
		}
	}
	return true
}

// flush ends the inline formatting context being gathered: a collapsible
// space is dropped after another, at the start of a line and at its end,
// where a br, a kept line break or the context ends it.
func (c *textCollector) flush() {
	l := c.cur()
	if len(l.ifc) == 0 {
		return
	}
	var b []byte
	pending, lineStart := false, true
	// A collapsible space is kept where it is, before the floats and
	// out-of-flow boxes that may come between it and what keeps it.
	spaceAt := -1
	space := func() {
		if spaceAt >= 0 {
			l.out = slices.Insert(l.out, spaceAt, textItem{s: " "})
		} else {
			b = append(b, ' ')
		}
		pending, spaceAt = false, -1
	}
	for _, g := range l.ifc {
		switch g.kind {
		case segText:
			if g.keep {
				if g.s == "" {
					continue
				}
				if pending {
					space()
				}
				b = append(b, g.s...)
				lineStart = g.s[len(g.s)-1] == '\n'
				continue
			}
			for i := 0; i < len(g.s); i++ {
				switch ch := g.s[i]; {
				case ch == '\n' && g.lines:
					b, pending, spaceAt, lineStart = append(b, '\n'), false, -1, true
				case ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r':
					pending = pending || !lineStart
				default:
					if pending {
						space()
					}
					b, lineStart = append(b, ch), false
				}
			}
		case segBreak:
			b, pending, spaceAt, lineStart = append(b, '\n'), false, -1, true
		case segAtom, segFloat:
			if pending && g.kind == segAtom {
				space()
			}
			if len(b) > 0 {
				l.out = append(l.out, textItem{s: string(b)})
				b = b[:0]
			}
			if pending && spaceAt < 0 {
				spaceAt = len(l.out)
			}
			l.out = append(l.out, g.atom...)
			lineStart = lineStart && g.kind == segFloat
		}
	}
	if len(b) > 0 {
		l.out = append(l.out, textItem{s: string(b)})
	}
	l.ifc = l.ifc[:0]
}

// joinText joins items, a run of required line break counts between texts
// as that many line breaks as the largest, and none at either end.
func joinText(items []textItem) string {
	var b strings.Builder
	brk, started := 0, false
	for _, it := range items {
		if it.s == "" {
			brk = max(brk, it.br)
			continue
		}
		if started {
			for range brk {
				b.WriteByte('\n')
			}
		}
		brk, started = 0, true
		b.WriteString(it.s)
	}
	return b.String()
}
