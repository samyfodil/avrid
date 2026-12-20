package style

import (
	"bytes"
	"slices"
	"strconv"
	"strings"

	"github.com/samyfodil/avrid/css"
	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/pagemem"
)

// PseudoNone is a kind Pseudo styles with no rules: a pseudo-element
// Chrome styles from its originating element alone.
const PseudoNone = 255

// Pseudo is the style of pseudo-element kind of element n, inheriting from
// style ps, as getComputedStyle gives it whether or not it generates a box,
// and its content value serialized, URLs made absolute by abs and images
// serialized by image. With kind
// css.PseudoElementNone it is n's own content value, ps its parent's style.
// It matches the elements from the root down to n again as the last Compute
// of d did, using scratch for working state, and gives 0 for a node not in
// d's tree.
func (k *Computer) Pseudo(d *dom.Document, n dom.Ref, ps pagemem.Ref, kind uint8, abs func(string) string,
	image func(pagemem.Ref) string, scratch *pagemem.Arena) (pagemem.Ref, string) {
	c := &k.c
	if ps == 0 {
		return 0, ""
	}
	d.Hold(true)
	defer d.Hold(false)
	kind, ok := k.pseudoAt(d, n, kind, scratch)
	if !ok {
		return 0, ""
	}
	c.hidden = true
	defer func() { c.hidden, c.hl = false, highlight{} }()
	var f frame
	pst := c.style(ps)
	switch kind {
	case css.PseudoFirstLetter:
		// Blink's first letter, if n has one, inherits from the first line
		// it is on; without one, getComputedStyle gives a style that
		// inherits from n.
		if !c.matchedPseudo(css.PseudoFirstLetter) || !blockContainer(pst) {
			break
		}
		t, _, _, _ := c.letterText(n, 0)
		if t == 0 {
			break
		}
		at := d.Parent(t)
		if s := c.style(d.Aux(at)); !blockContainer(s) || s.Display == DisplayInlineBlock && at != n {
			break
		}
		if fl := k.lineStyleAt(d, at, scratch); fl != 0 {
			pst = c.style(fl)
		}
		if kind, ok = k.pseudoAt(d, n, kind, scratch); !ok {
			return 0, ""
		}
	case css.PseudoFirstLine:
		// A block with a first letter of its own on the first line of a
		// block around it has that block's first line, inheriting from it,
		// as Blink caches it there styling the letter.
		if pst.Ext != 0 && pst.X(c.mem).FirstLine != 0 || !blockContainer(pst) || !c.matchedPseudo(css.PseudoFirstLetter) {
			break
		}
		if t, _, _, _ := c.letterText(n, 0); t == 0 || d.Parent(t) != n {
			break
		}
		if fl := k.lineStyleAt(d, n, scratch); fl != 0 {
			return fl, "normal"
		}
	}
	own := pst.Color
	if css.Highlight(kind) {
		pst = c.highlightParent(pst)
	}
	c.cascade(n, pst, kind, &f)
	s, a := &c.out, &c.app
	if css.Highlight(kind) && a.colorSet && a.colorCurrent {
		// A highlight's currentcolor is its originating element's color.
		s.Color = own
	}
	// Blink's ComputedStyleUtils::ValueForContentData: content that
	// generates no box of a ::before or ::after is none, and none is
	// normal but for a ::marker.
	content := "normal"
	if a.content.mem != nil {
		content = c.contentText(n, a.content, abs, image)
	}
	switch {
	case kind == css.PseudoBefore || kind == css.PseudoAfter:
		if content == "normal" {
			content = "none"
		}
	case content == "none" && kind != css.PseudoMarker:
		content = "normal"
	}
	switch kind {
	case css.PseudoPlaceholder:
		// Blink's TextControlElement::UpdatePlaceholderVisibility shows
		// the placeholder as a block while the field is empty.
		s.Display = DisplayBlock
		if len(d.Value(n)) > 0 {
			s.Display = DisplayNone
		}
	case css.PseudoMarker:
		// Blink's AdjustStyleForMarker: an outside marker is an inline
		// block whose spaces are kept, an inside one has the inline margins
		// of ListMarker::InlineMarginsForInside.
		if pst.Flags&ListInside == 0 {
			s.Display = DisplayInlineBlock
			s.WhiteSpace = WSPre
			break
		}
		var m [2]float32
		switch {
		case content != "normal":
		case pst.ListImage != 0:
			m[1] = 7 // kCMarkerPaddingPx
		case pst.List == ListDisclosureClosed || pst.List == ListDisclosureOpen:
			m[1] = LU(0.4 * s.Size)
		case pst.List == ListDisc || pst.List == ListCircle || pst.List == ListSquare:
			m = [2]float32{-1, LU(s.Size)}
		}
		start, end := Left, Right
		if s.Vertical() {
			start, end = Top, Bottom
		}
		if s.RTL() {
			start, end = end, start
		}
		s.Margin[start], s.Margin[end] = m[0], m[1]
		auto := [4]uint32{Top: AutoMarginTop, Right: AutoRight, Bottom: AutoMarginBottom, Left: AutoLeft}
		s.Flags &^= auto[start] | auto[end]
	case css.PseudoFirstLetter:
		// Blink's AdjustStyleForFirstLetter.
		s.Display = DisplayInline
		if s.Float != FloatNone {
			s.Display = DisplayBlock
		}
	case css.PseudoFirstLine:
		s.Display = DisplayInline
	case css.PseudoBackdrop:
		// Blink's StyleAdjuster puts a ::backdrop out of flow.
		if s.Display != DisplayNone && s.Position != PosAbsolute && s.Position != PosFixed {
			s.Position = PosAbsolute
			s.Display = DisplayBlock
		}
	}
	return c.intern(s), content
}

// lineStyleAt is the style of the first line of block container b, as
// Blink's LayoutObject::FirstLineStyleWithoutFallback gives it: b's own
// ::first-line, or that of the block whose first line b's is, matched
// against that block and inheriting from b; 0 if neither has one. It
// leaves the matching state at that block.
func (k *Computer) lineStyleAt(d *dom.Document, b dom.Ref, scratch *pagemem.Arena) pagemem.Ref {
	c := &k.c
	bs := c.style(d.Aux(b))
	if bs.Ext != 0 && bs.X(c.mem).FirstLine != 0 {
		return bs.X(c.mem).FirstLine
	}
	for a := b; ; {
		p := c.lineParent(d, a)
		if p == 0 {
			return 0
		}
		if ps := c.style(d.Aux(p)); ps.Ext != 0 && ps.X(c.mem).FirstLine != 0 {
			if _, ok := k.pseudoAt(d, p, css.PseudoFirstLine, scratch); !ok {
				return 0
			}
			var f frame
			c.cascade(p, bs, css.PseudoFirstLine, &f)
			c.out.Display, c.out.Position, c.out.Float = DisplayInline, PosStatic, FloatNone
			return c.intern(&c.out)
		}
		a = p
	}
}

// lineParent is the block container whose first line block a's first line
// is, as Blink's LayoutBlock::FirstLineStyleParentBlock finds it: a's
// parent, if a is a block in flow before anything else in flow in it; 0
// if none.
func (c *computer) lineParent(d *dom.Document, a dom.Ref) dom.Ref {
	s := c.style(d.Aux(a))
	if !s.Display.BlockLevel() || s.Float != FloatNone || s.Position == PosAbsolute || s.Position == PosFixed {
		return 0
	}
	p := d.Parent(a)
	if p == 0 || d.Kind(p) != dom.KindElement || d.Aux(p) == 0 || !blockContainer(c.style(d.Aux(p))) {
		return 0
	}
	for k := d.Prev(a); k != 0; k = d.Prev(k) {
		switch d.Kind(k) {
		case dom.KindText:
			if len(bytes.TrimLeft(d.Data(k), " \t\n\r\f")) != 0 {
				return 0
			}
		case dom.KindElement:
			if d.Aux(k) == 0 {
				continue
			}
			ks := c.style(d.Aux(k))
			if ks.Display != DisplayNone && ks.Float == FloatNone && ks.Position != PosAbsolute && ks.Position != PosFixed {
				return 0
			}
		}
	}
	return p
}

// matchedPseudo reports whether the element last matched has rules for
// pseudo-element kind.
func (c *computer) matchedPseudo(kind uint8) bool {
	for i := range c.matched.Slice() {
		if c.matched.At(i).pseudo == kind {
			return true
		}
	}
	return false
}

// PseudoCustom is Custom for pseudo-element kind of element n.
func (k *Computer) PseudoCustom(d *dom.Document, n dom.Ref, kind uint8, name string, scratch *pagemem.Arena) string {
	d.Hold(true)
	defer d.Hold(false)
	kind, ok := k.pseudoAt(d, n, kind, scratch)
	if !ok {
		return ""
	}
	defer func() { k.c.hl = highlight{} }()
	k.c.customProps(n, kind)
	return k.c.customValue(name)
}

// highlight is what of a highlight's style, such as a ::selection's, the
// same highlight of a descendant inherits, in Blink's highlight
// inheritance: its color, and background color, text shadow and
// decoration lines though they are not inherited properties. Its color is
// current when it is currentcolor, declared or by default, which each
// originating element resolves to its own color.
type highlight struct {
	set     bool
	current bool
	deco    uint8
	color   uint32
	bg      uint32
	shadow  pagemem.Ref
}

// highlightOf makes c.hl the style of highlight kind the descendants of
// element e inherit: e's own, if rules style it, inheriting from c.hl.
func (c *computer) highlightOf(e dom.Ref, kind uint8) {
	r := c.doc.Aux(e)
	if r == 0 || !slices.ContainsFunc(c.matched.Slice(), func(m match) bool { return m.pseudo == kind }) {
		return
	}
	var f frame
	c.hidden = true
	c.cascade(e, c.highlightParent(c.style(r)), kind, &f)
	c.hidden = false
	o, a := &c.out, &c.app
	h := highlight{set: true, deco: o.Deco, color: o.Color, bg: o.Background, shadow: o.TextShadow}
	switch {
	case a.colorSet:
		h.current = a.colorCurrent
	case c.hl.set:
		h.current = c.hl.current
	default:
		h.current = true
	}
	c.hl = h
}

// highlightParent is element style es with c.hl's color, the style a
// highlight inherits from.
func (c *computer) highlightParent(es *Style) *Style {
	if !c.hl.set || c.hl.current {
		return es
	}
	s := *es
	s.Color = c.hl.color
	return &s
}

// pseudoAt matches the elements from the root down to n again, as the
// last Compute of d did, d held, with n's custom properties in scope but
// for its own if kind is css.PseudoElementNone, and reports false for a
// node not in d's tree. It gives the kind to style n's pseudo-element kind
// as, with the rules matched that style it.
func (k *Computer) pseudoAt(d *dom.Document, n dom.Ref, kind uint8, scratch *pagemem.Arena) (uint8, bool) {
	c := &k.c
	if d != c.doc {
		return 0, false
	}
	path := c.path[:0]
	for e := n; e != 0 && d.Kind(e) == dom.KindElement; e = d.Parent(e) {
		if css.IsPseudo(d, e) {
			return 0, false
		}
		path = append(path, e)
	}
	c.path = path
	c.scratch, c.mc, c.hl = scratch, nil, highlight{}
	if !c.env.Retain {
		c.tabs = scratch
		c.tables(cacheSize)
		c.cs.init(c.arena, scratch, c.ua, c.author)
	}
	if c.author != nil && c.author.Properties.Len() > 0 {
		c.register(c.author)
	}
	c.working()
	for i := len(path) - 1; i >= 0; i-- {
		e := path[i]
		c.match(e)
		c.inlineDecls(e)
		c.subst.Truncate(0)
		c.elem = e
		c.ownVars = c.vars.Len()
		if i == 0 {
			break
		}
		c.customProps(e, css.PseudoElementNone)
		if css.Highlight(kind) {
			c.highlightOf(e, kind)
		}
		c.ancestor(e, 1)
	}
	if kind != css.PseudoElementNone {
		c.customProps(n, css.PseudoElementNone)
	}
	switch {
	case kind == css.PseudoPlaceholder && !placeholderHost(d, n),
		kind == css.PseudoFileButton && (!d.IsHTML(n, dom.TagInput) || inputType(d, n) != "file"):
		// Chrome styles the ::placeholder or ::file-selector-button of an
		// element that has none from no rules.
		kind = PseudoNone
		c.matched.Truncate(0)
	case kind == PseudoNone:
		c.matched.Truncate(0)
	case kind == css.PseudoBackdrop && !inTopLayer(d, n):
		// Chrome's sheet styles the ::backdrop of an element in the top
		// layer alone.
		ms := c.matched.Slice()
		k := 0
		for _, m := range ms {
			if m.origin != originUA || m.pseudo != css.PseudoBackdrop {
				ms[k] = m
				k++
			}
		}
		c.matched.Truncate(k)
	}
	return kind, true
}

// contentText serializes content value v of element n or its
// pseudo-element as Blink's ComputedStyleUtils::ValueForContentData does:
// strings quoted, attr() replaced by the attribute's value and joined to
// the strings next to it, URLs made absolute by abs, gradients serialized
// by image, and an alternative text after " / ".
func (c *computer) contentText(n dom.Ref, v tokens, abs func(string) string, image func(pagemem.Ref) string) string {
	r := reader{mem: v.mem, t: v.t}
	if r.keyword("none") {
		return "none"
	}
	if r.keyword("normal") {
		return "normal"
	}
	var items, alt []string
	cur := &items
	// text is the strings at the end of items, which Blink keeps as one.
	var text strings.Builder
	str := false
	addText := func(s string) {
		if cur == &alt {
			alt = append(alt, cssString(s))
			return
		}
		text.WriteString(s)
		str = true
	}
	flush := func() {
		if str {
			items = append(items, cssString(text.String()))
			text.Reset()
			str = false
		}
	}
	for !r.done() {
		t := r.peek()
		if k := t.Kind; k != css.String && !(k == css.Function && equalFold(r.text(t), "attr")) {
			flush()
		}
		switch t.Kind {
		case css.String:
			addText(string(r.text(t)))
			r.i++
		case css.URL:
			*cur = append(*cur, "url("+cssString(abs(string(r.text(t))))+")")
			r.i++
		case css.Delim:
			cur = &alt
			r.i++
		case css.Ident:
			*cur = append(*cur, strings.ToLower(string(r.text(t))))
			r.i++
		case css.Function:
			if bytes.HasSuffix(bytes.ToLower(r.text(t)), []byte("gradient")) {
				if ref, ok := c.app.imageValue(&r); ok && ref != 0 {
					*cur = append(*cur, image(ref))
					continue
				}
			}
			name, args, _ := r.function()
			switch {
			case equalFold(name, "image-set"), equalFold(name, "-webkit-image-set"):
				if v := c.imageSet(args, abs, image); v != "" {
					*cur = append(*cur, v)
				}
			case equalFold(name, "url"):
				if t := args.peek(); t != nil && t.Kind == css.String {
					*cur = append(*cur, "url("+cssString(abs(string(args.text(t))))+")")
				}
			case equalFold(name, "attr"):
				an, _ := args.ident()
				val, ok := c.doc.Attr(n, strings.ToLower(string(an)))
				if !ok {
					for !args.done() && args.peek().Kind != css.Comma {
						args.i++
					}
					if args.comma() {
						if t := args.peek(); t != nil && t.Kind == css.String {
							val = args.text(t)
						}
					}
				}
				addText(string(val))
			case equalFold(name, "counter"), equalFold(name, "counters"):
				cn, _ := args.ident()
				b := strings.ToLower(string(name)) + "(" + string(cn)
				if equalFold(name, "counters") && args.comma() {
					if t := args.peek(); t != nil && t.Kind == css.String {
						b += ", " + cssString(string(args.text(t)))
						args.i++
					}
				}
				if args.comma() {
					if l, ok := args.ident(); ok && !equalFold(l, "decimal") {
						b += ", " + string(l)
					}
				}
				*cur = append(*cur, b+")")
			}
		default:
			r.i++
		}
	}
	flush()
	out := strings.Join(items, " ")
	if len(alt) > 0 {
		out += " / " + strings.Join(alt, " ")
	}
	return out
}

// imageSet serializes the options of an image-set() whose arguments are
// args as Blink's CSSImageSetValue gives its computed value, "" if one is
// invalid: each image with its resolution in dppx, then its type.
func (c *computer) imageSet(args reader, abs func(string) string, image func(pagemem.Ref) string) string {
	var opts []string
	str := func(r *reader) (string, bool) {
		t := r.peek()
		if t == nil || t.Kind != css.String {
			return "", false
		}
		r.i++
		return string(r.text(t)), r.done()
	}
	for {
		var img, typ string
		res, hasRes := 1.0, false
		for t := args.peek(); t != nil && t.Kind != css.Comma; t = args.peek() {
			name := args.text(t)
			switch {
			case img == "" && (t.Kind == css.String || t.Kind == css.URL):
				img = "url(" + cssString(abs(string(name))) + ")"
				args.i++
			case !hasRes && t.Kind == css.Dimension:
				per := map[string]float64{"x": 1, "dppx": 1, "dpi": 1.0 / 96, "dpcm": 2.54 / 96}[strings.ToLower(string(name))]
				if per == 0 {
					return ""
				}
				res, hasRes = t.Num*per, true
				args.i++
			case t.Kind == css.Function && typ == "" && equalFold(name, "type"):
				_, sub, _ := args.function()
				v, ok := str(&sub)
				if !ok {
					return ""
				}
				typ = cssString(v)
			case t.Kind == css.Function && img == "" && equalFold(name, "url"):
				_, sub, _ := args.function()
				v, ok := str(&sub)
				if !ok {
					return ""
				}
				img = "url(" + cssString(abs(v)) + ")"
			case t.Kind == css.Function && img == "":
				ref, ok := c.app.imageValue(&args)
				if !ok || ref == 0 {
					return ""
				}
				img = image(ref)
			default:
				return ""
			}
		}
		if img == "" {
			return ""
		}
		o := img + " " + strconv.FormatFloat(res, 'g', 6, 64) + "dppx"
		if typ != "" {
			o += " type(" + typ + ")"
		}
		opts = append(opts, o)
		if !args.comma() {
			break
		}
	}
	if !args.done() {
		return ""
	}
	return "image-set(" + strings.Join(opts, ", ") + ")"
}

// cssString serializes s as a CSS string, as Blink's SerializeString does.
func cssString(s string) string {
	b := []byte{'"'}
	for i := 0; i < len(s); i++ {
		switch ch := s[i]; {
		case ch == '"' || ch == '\\':
			b = append(b, '\\', ch)
		case ch < 0x20 || ch == 0x7f:
			b = append(b, '\\')
			b = strconv.AppendInt(b, int64(ch), 16)
			b = append(b, ' ')
		default:
			b = append(b, ch)
		}
	}
	return string(append(b, '"'))
}
