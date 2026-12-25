package page

import (
	"math"
	"strconv"
	"strings"

	"github.com/samyfodil/avrid/css"
	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/font"
	"github.com/samyfodil/avrid/layout"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/style"
)

// ComputedStyle is the value getComputedStyle gives property prop of
// element n, serialized as Chrome does: lengths that layout resolves, such
// as width or a percentage margin, are its used values, and a custom
// property, whose name is case-sensitive, its value with var() replaced.
// It is "" for a property it doesn't know and for an element not in the
// document. A changed document is rendered first.
func (n Node) ComputedStyle(prop string) string {
	if m, ok := n.viewed(); ok {
		var out string
		m.p.in(func() { out = m.ComputedStyle(prop) })
		return out
	}
	c, ok := n.computed(prop)
	if !ok {
		return ""
	}
	if strings.HasPrefix(prop, "--") {
		return n.p.customStyle(n.ref(), prop)
	}
	prop = strings.ToLower(strings.TrimSpace(prop))
	if prop == "content" {
		// Content is not inherited: any style does for the root's parent.
		ps := c.r
		if q := n.Parent(); !q.IsZero() && n.p.styleOf(q.ref()) != 0 {
			ps = n.p.styleOf(q.ref())
		}
		_, v := n.pseudoStyle(ps, css.PseudoElementNone)
		return v
	}
	return c.value(prop)
}

// ComputedValue is the computed value of property prop of element n, as
// Chrome's computedStyleMap() reifies it: ComputedStyle's value, but for
// the margins, insets, sizes and line height layout resolves, which it
// gives as they are set.
func (n Node) ComputedValue(prop string) string {
	if m, ok := n.viewed(); ok {
		var out string
		m.p.in(func() { out = m.ComputedValue(prop) })
		return out
	}
	prop = strings.TrimSpace(prop)
	if strings.HasPrefix(prop, "--") || strings.EqualFold(prop, "content") {
		return n.ComputedStyle(prop)
	}
	c, ok := n.computed(prop)
	if !ok {
		return ""
	}
	c.values = true
	return c.value(strings.ToLower(prop))
}

// UnitPx is the size in px of CSS length unit u, in any case, for
// element n, as its style resolves it; false if n has no style or u is
// no length unit.
func (n Node) UnitPx(u string) (float64, bool) {
	if m, ok := n.viewed(); ok {
		var px float64
		var good bool
		m.p.in(func() { px, good = m.UnitPx(u) })
		return px, good
	}
	c, ok := n.computed("font-size")
	if !ok {
		return 0, false
	}
	root := c.s
	if r := n.p.styleOf(n.p.DocumentElement().ref()); r != 0 {
		root = style.Get(n.p.mem, r)
	}
	return n.p.styler.UnitPx(c.s, root, u)
}

// CustomProperties is the names of the custom properties element n has a
// computed value for.
func (n Node) CustomProperties() []string {
	if m, ok := n.viewed(); ok {
		var out []string
		m.p.in(func() { out = m.CustomProperties() })
		return out
	}
	if _, ok := n.computed("--"); !ok {
		return nil
	}
	var out []string
	n.p.styleAgain(func() { out = n.p.styler.CustomNames(n.p.doc, n.ref(), &n.p.scratch) })
	return out
}

// PseudoStyle is the value getComputedStyle(n, pseudo) gives property
// prop: that of the pseudo-element pseudo names, as Blink's
// CSSSelectorParser::ParsePseudoElement reads it, ComputedStyle's for one
// that names n's own style, and "" for a string that names none. A
// pseudo-element has its style whether or not it generates a box; its
// sizes and insets are those layout gave the box, if it has one.
func (n Node) PseudoStyle(pseudo, prop string) string {
	if m, ok := n.viewed(); ok {
		var out string
		m.p.in(func() { out = m.PseudoStyle(pseudo, prop) })
		return out
	}
	if !n.node() {
		return ""
	}
	p := n.p
	kind, name, ok := p.pseudoArg(pseudo)
	if !ok {
		return ""
	}
	if kind == css.PseudoElementNone {
		return n.ComputedStyle(prop)
	}
	c, ok := n.computed(prop)
	if !ok {
		return ""
	}
	sk := kind
	if kind == css.PseudoOther {
		sk = style.PseudoNone
	}
	if strings.HasPrefix(prop, "--") {
		var v string
		p.styleAgain(func() { v = p.styler.PseudoCustom(p.doc, n.ref(), sk, prop, &p.scratch) })
		return v
	}
	r, content := n.pseudoStyle(c.r, sk)
	if r == 0 {
		return ""
	}
	prop = strings.ToLower(strings.TrimSpace(prop))
	pc := computed{n: n, s: style.Get(p.mem, r), r: r, pseudo: "::" + pseudoNames[kind]}
	// Blink's DisplayStyle::ContentPreventsBoxGeneration and
	// StyleAdjuster::AdjustStyleForDisplay, for the rules avrid does not
	// match.
	switch name {
	case "checkmark", "picker-icon":
		if content == "normal" {
			content = "none"
		}
	case "scroll-marker-group":
		s := *pc.s
		s.Display = style.DisplayBlock
		pc.s = &s
	}
	if prop == "content" {
		return content
	}
	pc.x = pc.s.X(p.mem)
	switch kind {
	case css.PseudoBefore, css.PseudoAfter:
		pc.boxed = content != "none"
	case css.PseudoFirstLetter:
		pc.boxed = true
	}
	pc.boxed = pc.boxed && pc.s.Display != style.DisplayNone && p.styleOf(n.ref()) != 0
	pc.node = p.styler.PseudoNode(n.ref(), kind)
	return pc.value(prop)
}

var pseudoNames = [...]string{css.PseudoBefore: "before", css.PseudoAfter: "after", css.PseudoMarker: "marker",
	css.PseudoFirstLine: "first-line", css.PseudoFirstLetter: "first-letter", css.PseudoBackdrop: "backdrop",
	css.PseudoPlaceholder: "placeholder", css.PseudoOther: "other", css.PseudoSelection: "selection",
	css.PseudoFileButton: "file-selector-button", css.PseudoTargetText: "target-text",
	css.PseudoSpellingError: "spelling-error", css.PseudoGrammarError: "grammar-error"}

// pseudoArg is the pseudo-element getComputedStyle's argument s names:
// see css.PseudoArg.
func (p *Page) pseudoArg(s string) (kind uint8, name string, ok bool) {
	defer p.scratch.Reset()
	return css.PseudoArg(&p.scratch, s)
}

// pseudoStyle is the style of pseudo-element kind of element n, whose
// style is es, as the last render styled n, and its content value.
func (n Node) pseudoStyle(es pagemem.Ref, kind uint8) (r pagemem.Ref, content string) {
	p := n.p
	c := &computed{n: n, s: style.Get(p.mem, es)}
	p.styleAgain(func() { r, content = p.styler.Pseudo(p.doc, n.ref(), es, kind, c.absURL, c.images, &p.scratch) })
	return r, content
}

// FontSizeKeyword is the font-size keyword element n's size comes from,
// set or inherited, as Chrome copies its style, or "" if a length or a
// relative size set it.
func (n Node) FontSizeKeyword() string {
	c, ok := n.computed("font-size")
	if !ok {
		return ""
	}
	k := c.s.FontBits >> style.FontKeywordShift
	if k == 0 || int(k) > len(sizeKeywords) {
		return ""
	}
	return sizeKeywords[k-1]
}

var sizeKeywords = []string{"xx-small", "x-small", "small", "medium", "large", "x-large", "xx-large", "xxx-large"}

// computed is element n's computed style, brought up to date for prop.
func (n Node) computed(prop string) (computed, bool) {
	if !n.node() || !n.p.doc.IsElement(n.ref()) {
		return computed{}, false
	}
	p := n.p
	if strings.HasPrefix(prop, "--") {
		if !n.inPage() || !p.styledFor(n.ref()) && !p.styleNow() {
			return computed{}, false
		}
		p.ungenerate()
		return computed{}, true
	}
	prop = strings.ToLower(strings.TrimSpace(prop))
	now := p.layoutNow
	if styleOnly(prop) {
		now = func() bool { return p.styledFor(n.ref()) || p.styleNow() }
	}
	if !now() {
		return computed{}, false
	}
	p.ungenerate()
	r := p.styleOf(n.ref())
	if r == 0 && n.inPage() {
		r = p.hiddenStyle(n.ref())
	}
	if r == 0 {
		return computed{}, false
	}
	c := computed{n: n, s: style.Get(p.mem, r), r: r}
	c.x = c.s.X(p.mem)
	return c, true
}

// styleOnly reports whether the value of computed property prop is the
// element's style alone, not its layout, as Blink answers it without
// laying the document out.
func styleOnly(prop string) bool {
	switch prop {
	case "display", "position", "float", "clear", "visibility", "color", "background-color", "opacity",
		"z-index", "font-size", "font-weight", "font-style", "font-stretch", "font-variation-settings", "font-palette", "line-height", "text-align", "direction",
		"unicode-bidi", "white-space", "vertical-align", "text-transform", "-webkit-text-decorations-in-effect", "list-style-type",
		"list-style-position", "overflow-x", "overflow-y", "overflow", "box-sizing", "border-collapse",
		"caption-side", "flex-direction", "flex-wrap", "flex-grow", "flex-shrink", "row-gap", "column-gap", "gap",
		"cursor", "pointer-events", "text-overflow", "-webkit-line-clamp", "-webkit-box-orient":
		return true
	}
	for _, post := range [...]string{"-style", "-color", "-width"} {
		if _, ok := sideOf(prop, "border-", post); ok {
			return true
		}
	}
	return false
}

type computed struct {
	n Node
	s *style.Style
	x *style.Ext
	r pagemem.Ref
	// pseudo names the pseudo-element of n the style is of, "" for n's
	// own, and boxed says it generates a box, which layout records only
	// if it is not inline.
	pseudo string
	boxed  bool
	// node is the pseudo-element's node, if styling kept it.
	node dom.Ref
	// values asks for computed values, as without layout.
	values bool
}

var sides = [4]string{"top", "right", "bottom", "left"}

func (c *computed) value(prop string) string {
	s, x := c.s, c.x
	if side, ok := sideOf(prop, "margin-", ""); ok {
		return c.margin(side)
	}
	if side, ok := sideOf(prop, "padding-", ""); ok {
		return c.px(c.given(4+side, c.pad(side)))
	}
	if side, ok := sideOf(prop, "border-", "-width"); ok {
		return c.px(s.Border[side])
	}
	if side, ok := sideOf(prop, "border-", "-style"); ok {
		return borderStyles[s.SideStyle[side]]
	}
	if side, ok := sideOf(prop, "border-", "-color"); ok {
		if s.BorderColor[side] == 0 {
			return c.colorOf(style.ExactText, s.Color)
		}
		return c.colorOf(style.ExactBorderTop+uint8(side), keptApart(s.BorderColor[side]))
	}
	if side, ok := sideOf(prop, "", ""); ok {
		return c.inset(side)
	}
	switch prop {
	case "margin", "padding", "border-width", "border-style", "border-color":
		var v [4]string
		for i, side := range sides {
			pre, post := prop, ""
			if k := strings.IndexByte(prop, '-'); k >= 0 {
				pre, post = prop[:k], prop[k:]
			}
			v[i] = c.value(pre + "-" + side + post)
		}
		return fourSides(v)
	case "display":
		return c.display()
	case "position":
		return [...]string{"static", "relative", "absolute", "fixed", "sticky"}[c.reported().Position]
	case "float":
		return [...]string{"none", "left", "right"}[c.reported().Float]
	case "clear":
		return [...]string{"none", "left", "right", "both"}[s.Clear]
	case "visibility":
		if s.Flags&style.Hidden != 0 {
			return "hidden"
		}
		return "visible"
	case "color":
		return c.colorOf(style.ExactText, s.Color)
	case "background-color":
		return c.colorOf(style.ExactBackground, s.Background)
	case "background-image":
		return c.images(s.BgImage)
	case "list-style-image":
		return c.images(s.ListImage)
	case "mask-image", "-webkit-mask-image":
		if x.Paint.Mask != 0 {
			return `url("#` + cssEscape(string(style.Server(c.n.p.mem, x.Paint.Mask))) + `")`
		}
		return c.images(x.Mask.Image)
	case "font-family":
		return c.fontFamily()
	case "isolation":
		if x.Isolate {
			return "isolate"
		}
		return "auto"
	case "mix-blend-mode":
		return style.BlendModes[x.Blend]
	case "scroll-behavior":
		if x.SmoothScroll {
			return "smooth"
		}
		return "auto"
	case "background-blend-mode":
		n := 0
		for ref := c.s.BgImage; ref != 0; ref = c.imageNext(ref) {
			n++
		}
		items := make([]string, max(n, 1))
		for i := range items {
			items[i] = style.BlendModes[x.BgBlendMode(i)]
		}
		return strings.Join(items, ", ")
	case "text-overflow":
		if x.Ellipsis {
			return "ellipsis"
		}
		return "clip"
	case "-webkit-line-clamp":
		if x.LineClamp == 0 {
			return "none"
		}
		return strconv.Itoa(int(x.LineClamp))
	case "-webkit-box-orient":
		if x.BoxVertical {
			return "vertical"
		}
		return "horizontal"
	case "grid-template-columns":
		return c.tracks(0)
	case "grid-template-rows":
		return c.tracks(1)
	case "grid-auto-columns":
		return c.autoTracks(0)
	case "grid-auto-rows":
		return c.autoTracks(1)
	case "opacity":
		return num(s.Opacity)
	case "clip":
		if s.Flags&style.ClipRect == 0 {
			return "auto"
		}
		var b strings.Builder
		b.WriteString("rect(")
		for i, v := range x.Clip {
			if i > 0 {
				b.WriteString(", ")
			}
			if v == style.ClipAuto {
				b.WriteString("auto")
			} else {
				b.WriteString(c.px(v))
			}
		}
		b.WriteString(")")
		return b.String()
	case "z-index":
		if s.Flags&style.ZAuto != 0 {
			return "auto"
		}
		return strconv.Itoa(int(s.ZIndex))
	case "font-size":
		return c.px(s.Size)
	case "font-weight":
		return strconv.Itoa(int(s.Weight))
	case "font-style":
		if s.Face&font.Italic != 0 {
			return "italic"
		}
		return "normal"
	case "font-stretch":
		return num(c.x.Paint.Stretch) + "%"
	case "font-palette":
		return style.FontPaletteText(c.n.p.mem, c.x.Paint.Palette)
	case "font-variation-settings":
		vs := style.FontVariations(c.n.p.mem, c.x.Paint.Variations)
		if len(vs) == 0 {
			return "normal"
		}
		var b []byte
		for i, v := range vs {
			if i > 0 {
				b = append(b, ", "...)
			}
			b = append(b, '"', byte(v.Tag>>24), byte(v.Tag>>16), byte(v.Tag>>8), byte(v.Tag), '"', ' ')
			b = append(b, num(v.Value)...)
		}
		return string(b)
	case "line-height":
		switch {
		case s.LineHeight == 0:
			return "normal"
		case s.Flags&style.LineHeightPx != 0:
			return c.px(s.LineHeight)
		case c.values:
			return num(s.LineHeight)
		}
		return c.px(s.LineHeight * s.Size)
	case "text-align":
		v := [...]string{"start", "left", "center", "right", "end", "justify"}[min(s.Align&style.AlignText, style.AlignJustify)]
		if s.Align&style.AlignWebkit != 0 {
			v = "-webkit-" + v
		}
		return v
	case "direction":
		if s.RTL() {
			return "rtl"
		}
		return "ltr"
	case "unicode-bidi":
		return [...]string{"normal", "embed", "isolate", "bidi-override", "isolate-override", "plaintext"}[s.Bidi]
	case "white-space":
		return [...]string{"normal", "nowrap", "pre", "pre-wrap", "pre-line"}[s.WhiteSpace]
	case "vertical-align":
		return [...]string{"baseline", "sub", "super", "top", "middle", "bottom", "text-top", "text-bottom"}[s.VAlign]
	case "text-transform":
		return [...]string{"none", "uppercase", "lowercase", "capitalize", "math-auto"}[s.TextTransform]
	case "-webkit-text-decorations-in-effect":
		return decoLines(s.Deco)
	case "list-style-type":
		return [...]string{"none", "disc", "circle", "square", "decimal", "lower-alpha", "upper-alpha",
			"lower-roman", "upper-roman", "disclosure-closed", "disclosure-open"}[s.List]
	case "list-style-position":
		if s.Flags&style.ListInside != 0 {
			return "inside"
		}
		return "outside"
	case "overflow-x":
		return c.overflow(s.OverflowX())
	case "overflow-y":
		return c.overflow(s.OverflowY())
	case "overflow":
		if s.OverflowX() == s.OverflowY() {
			return c.overflow(s.OverflowX())
		}
		return c.overflow(s.OverflowX()) + " " + c.overflow(s.OverflowY())
	case "box-sizing":
		if s.Flags&style.BorderBox != 0 {
			return "border-box"
		}
		return "content-box"
	case "border-collapse":
		if s.Flags&style.Collapse != 0 {
			return "collapse"
		}
		return "separate"
	case "caption-side":
		if s.Flags&style.CaptionBottom != 0 {
			return "bottom"
		}
		return "top"
	case "flex-direction":
		return [...]string{"row", "row-reverse", "column", "column-reverse"}[s.Flex&style.FlexDirection]
	case "flex-wrap":
		switch {
		case s.Flex&style.FlexWrapReverse != 0:
			return "wrap-reverse"
		case s.Flex&style.FlexWrap != 0:
			return "wrap"
		}
		return "nowrap"
	case "flex-grow":
		return num(x.Grow)
	case "flex-shrink":
		return num(x.Shrink)
	case "letter-spacing":
		if s.LetterSpacing == 0 {
			return "normal"
		}
		return c.px(s.LetterSpacing)
	case "word-spacing":
		return c.px(s.WordSpacing)
	case "text-indent":
		if s.IndentPct != 0 {
			if s.TextIndent == 0 {
				return num(s.IndentPct) + "%"
			}
			return "calc(" + num(s.IndentPct) + "% + " + c.px(s.TextIndent) + ")"
		}
		return c.px(s.TextIndent)
	case "cursor":
		return style.Cursors[x.Paint.Cursor]
	case "pointer-events":
		if k := int(x.Paint.Flags&style.PointerMask) >> style.PointerShift; k < len(style.PointerEvents) {
			return style.PointerEvents[k]
		}
		return "auto"
	case "interactivity":
		if x.Paint.Flags&style.InteractivityInert != 0 {
			return "inert"
		}
		return "auto"
	case "overlay":
		if c.n.p.doc.TopLayer != nil {
			if _, ok := c.n.p.doc.Layer(c.n.ref()); ok {
				return "auto"
			}
		}
		return "none"
	case "transform":
		return c.transform()
	case "width", "height":
		return c.size(prop == "height")
	case "min-width":
		if s.Flags&style.AutoMinWidth != 0 {
			return c.autoMin()
		}
		return c.length(s.MinWidth, s.Flags&style.PctMinWidth != 0, style.SlotMinWidth)
	case "max-width":
		if s.MaxWidth == style.Auto {
			return "none"
		}
		return c.length(s.MaxWidth, s.Flags&style.PctMaxWidth != 0, style.SlotMaxWidth)
	case "min-height":
		if s.Flags&style.AutoMinHeight != 0 {
			return c.autoMin()
		}
		return c.length(s.MinHeight, false, style.SlotMinHeight)
	case "max-height":
		if s.MaxHeight == style.Auto {
			return "none"
		}
		return c.length(s.MaxHeight, false, style.SlotMaxHeight)
	}
	v, _ := c.more(prop)
	return v
}

// decoLines is the text-decoration lines of decoration bits deco.
func decoLines(deco uint8) string {
	var v []string
	for _, d := range [...]struct {
		bit  uint8
		name string
	}{{style.DecoUnderline, "underline"}, {style.DecoOverline, "overline"}, {style.DecoStrike, "line-through"}} {
		if deco&d.bit != 0 {
			v = append(v, d.name)
		}
	}
	if len(v) == 0 {
		return "none"
	}
	return strings.Join(v, " ")
}

// sideOf is the side prop names between pre and post, as in
// margin-left.
func sideOf(prop, pre, post string) (int, bool) {
	if !strings.HasPrefix(prop, pre) || !strings.HasSuffix(prop, post) || len(prop) < len(pre)+len(post) {
		return 0, false
	}
	for i, s := range sides {
		if prop[len(pre):len(prop)-len(post)] == s {
			return i, true
		}
	}
	return 0, false
}

// fourSides is the shorthand of four sides' values.
func fourSides(v [4]string) string {
	switch {
	case v[1] != v[3]:
		return strings.Join(v[:], " ")
	case v[0] != v[2]:
		return strings.Join(v[:3], " ")
	case v[0] != v[1]:
		return v[0] + " " + v[1]
	}
	return v[0]
}

var borderStyles = [...]string{"none", "solid", "inset", "outset", "groove", "ridge", "dotted", "dashed", "double", "hidden", "auto"}

var overflows = [...]string{"visible", "hidden", "clip", "scroll", "auto", "visible", "visible", "visible"}

func (c *computed) display() string {
	s, x := c.reported(), c.x
	if s.Math&style.MathBox != 0 {
		if s.Display == style.DisplayBlock {
			return "block math"
		}
		return "math"
	}
	if x.WebkitBox {
		// A vertical box that clamps its lines is laid out, and
		// computes, as a flow root.
		switch inline := s.Display == style.DisplayInlineBlock; {
		case x.BoxVertical && x.LineClamp > 0 && inline:
			return "inline-block"
		case x.BoxVertical && x.LineClamp > 0:
			return "flow-root"
		case inline:
			return "-webkit-inline-box"
		}
		return "-webkit-box"
	}
	switch s.Display {
	case style.DisplayBlock:
		switch {
		case x.Grid:
			return "grid"
		case s.Flags&style.FlexBox != 0:
			return "flex"
		case s.Flags&style.NewBFC != 0 && s.Overflow&0x77 == 0 && s.Float == style.FloatNone &&
			s.Position != style.PosAbsolute && s.Position != style.PosFixed:
			return "flow-root"
		}
		return "block"
	case style.DisplayInlineBlock:
		switch {
		case x.Grid:
			return "inline-grid"
		case s.Flags&style.FlexBox != 0:
			return "inline-flex"
		}
		return "inline-block"
	}
	return [...]string{"inline", "block", "list-item", "inline-block", "none", "table", "inline-table",
		"table-row-group", "table-header-group", "table-footer-group", "table-row", "table-cell",
		"table-column", "table-column-group", "table-caption", "contents"}[s.Display]
}

// reported is the element's style with the display, position and float
// it computes, which a <br>, laid out as a line break, keeps apart.
func (c *computed) reported() *style.Style {
	x := c.x
	if x.BrDisplay == 0 && x.BrPosition == 0 && x.BrFloat == 0 {
		return c.s
	}
	s := *c.s
	s.Display, s.Position, s.Float = x.BrDisplay, x.BrPosition, x.BrFloat
	return &s
}

// colorOf serializes color v of the property whose exact color is prop:
// as it was given, if not as a legacy sRGB color.
func (c *computed) colorOf(prop uint8, v uint32) string {
	if e, ok := c.x.ExactColor(c.n.p.mem, prop); ok {
		return e.CSS()
	}
	return c.color(v)
}

// keptApart is border, outline or decoration color v, which keeps
// transparent apart from currentColor as 1.
func keptApart(v uint32) uint32 {
	if v == 1 {
		return 0
	}
	return v
}

// color serializes RGBA v.
func (c *computed) color(v uint32) string {
	a := v >> 24
	rgb := strconv.Itoa(int(v&0xff)) + ", " + strconv.Itoa(int(v>>8&0xff)) + ", " + strconv.Itoa(int(v>>16&0xff))
	if a == 255 {
		return "rgb(" + rgb + ")"
	}
	f := math.Round(float64(a)/255*100) / 100
	if math.Round(f*255) != float64(a) {
		f = math.Round(float64(a)/255*1000) / 1000
	}
	return "rgba(" + rgb + ", " + strconv.FormatFloat(f, 'g', -1, 64) + ")"
}

// box is n's border box from layout, and whether it has one.
func (c *computed) box() (x, y, w, h float32, ok bool) {
	if c.values {
		return
	}
	if c.fileInput() {
		return c.fileButton()
	}
	if p := c.n.p; p.list != nil {
		switch c.pseudo {
		case "::marker":
			return sized(p.list.Markers.Slice(), c.n.ref())
		case "::placeholder":
			return sized(p.list.Placeholders.Slice(), c.n.ref())
		}
	}
	if c.pseudo != "" {
		return c.n.p.pseudoBox(c.n.ref(), c.pseudo, c.node)
	}
	bx, by, bw, bh, ok := c.n.LayoutBounds()
	return float32(bx), float32(by), float32(bw), float32(bh), ok
}

// sized is the size layout last gave the box of element n's
// pseudo-element among bs, and whether it gave one.
func sized(bs []layout.PseudoBox, n dom.Ref) (x, y, w, h float32, ok bool) {
	for i := len(bs) - 1; i >= 0; i-- {
		if bs[i].N == n {
			return 0, 0, bs[i].W, bs[i].H, true
		}
	}
	return
}

// fileInput reports whether the style is the ::file-selector-button of a
// file input.
func (c *computed) fileInput() bool {
	n := c.n
	return c.pseudo == "::file-selector-button" && n.isHTML() && n.p.doc.IsHTML(n.ref(), dom.TagInput) && n.InputType() == "file"
}

// fileButton is the border box of a file input's ::file-selector-button:
// where layout puts the button, which it draws as wide and tall as its
// label padded 1px 6px in a 2px border, made as wide and tall as the
// pseudo-element's own padding and border make it.
func (c *computed) fileButton() (x, y, w, h float32, ok bool) {
	s := c.s
	bx, by, bw, bh, ok := c.n.p.fileButton(c.n)
	if !ok || s.Display == style.DisplayNone {
		return 0, 0, 0, 0, false
	}
	w = float32(bw) - 16 + s.Border[style.Left] + s.Border[style.Right] + c.rawPad(style.Left) + c.rawPad(style.Right)
	h = float32(bh) - 6 + s.Border[style.Top] + s.Border[style.Bottom] + c.rawPad(style.Top) + c.rawPad(style.Bottom)
	return float32(bx), float32(by), w, h, true
}

// parent is the element whose content box holds the box: n's parent, or
// n for a pseudo-element.
func (c *computed) parent() Node {
	if c.pseudo != "" {
		return c.n
	}
	return c.n.Parent()
}

// localName is n's local name, "" for a pseudo-element.
func (c *computed) localName() string {
	if c.pseudo != "" {
		return ""
	}
	return c.n.LocalName()
}

// pseudoBox is the border box layout gave the pseudo-element named name
// of element n, before transforms, and whether it has one: one of those
// Generated records, of node if it is not 0, which finds it wherever
// display: contents moved it.
func (p *Page) pseudoBox(n dom.Ref, name string, node dom.Ref) (x, y, w, h float32, ok bool) {
	if p.list == nil {
		return
	}
	gs := p.list.Generated.Slice()
	cmds := p.list.Cmds.Slice()
	at := p.boxesOf(n)
	if node != 0 {
		at = p.boxes
	}
	var ht *hitter
	var b [4]float64
	for _, i := range at {
		if cmds[i].Color&layout.BoxGenerated == 0 {
			continue
		}
		for _, g := range gs {
			if g.Box != cmds[i].Color>>2 || node != 0 && g.N != node || string(p.doc.Name(g.N)) != name {
				continue
			}
			r := p.boxRect(int(i), false, &ht)
			if ok {
				r = [4]float64{min(b[0], r[0]), min(b[1], r[1]), max(b[2], r[2]), max(b[3], r[3])}
			}
			b, ok = r, true
		}
	}
	return float32(b[0]), float32(b[1]), float32(b[2] - b[0]), float32(b[3] - b[1]), ok
}

// cbWidth is the width percentages of n's lengths take: its parent's
// content box's.
func (c *computed) cbWidth() float32 {
	p := c.parent()
	if p.IsZero() || !p.p.doc.IsElement(p.ref()) || p.p.doc.Aux(p.ref()) == 0 {
		w, _ := c.n.p.Viewport()
		return float32(w)
	}
	_, _, w, _, ok := p.LayoutBounds()
	if !ok {
		return 0
	}
	s := style.Of(p.p.doc, p.ref())
	return float32(w) - s.Border[style.Left] - s.Border[style.Right] - s.Pad[style.Left] - s.Pad[style.Right]
}

// slot is the length in Ext.Calc slot i resolved, as a LayoutUnit, or v.
func (c *computed) slot(v float32, i int) float32 {
	if c.s.Flags&style.Calc != 0 && c.x.CalcSet&(1<<i) != 0 {
		return unit(c.x.CalcAt(c.n.p.mem, i, c.cbWidth()))
	}
	return v
}

// given is v, the margin or padding of Ext.Given's slot i, as given in
// px, as Chrome gives a fixed length.
func (c *computed) given(i int, v float32) float32 {
	if e := c.x.Given[i]; e != 0 && unit(e) == v {
		return e
	}
	return v
}

// unit is v as Blink's LayoutUnit holds it: in 1/64 px, toward zero.
func unit(v float32) float32 { return float32(math.Trunc(float64(v)*64)) / 64 }

// autoMin is min-width or min-height: auto, which is 0 but on a flex or
// grid item.
func (c *computed) autoMin() string {
	if c.values || c.s.Flags&style.FlexItem != 0 {
		return "auto"
	}
	return "0px"
}

// overflow is overflow value v: an image, video or canvas clips what
// would be visible.
func (c *computed) overflow(v uint8) string {
	if v == style.OverflowVisible {
		switch c.localName() {
		case "img", "video", "canvas":
			return "clip"
		}
	}
	return overflows[v]
}

func (c *computed) pad(side int) float32 { return c.slot(c.s.Pad[side], style.SlotPad+side) }

// rawPad is padding side as layout resolves it.
func (c *computed) rawPad(side int) float32 {
	if i := style.SlotPad + side; c.s.Flags&style.Calc != 0 && c.x.CalcSet&(1<<i) != 0 {
		return style.LU(c.x.CalcAt(c.n.p.mem, i, c.cbWidth()))
	}
	return c.s.Pad[side]
}

// Boxes is n's border box and content box sizes as layout gives them,
// before transforms, and its left and top padding; ok is false for no box
// or an inline box that is not replaced.
func (n Node) Boxes() (border, content [2]float64, left, top float64, ok bool) {
	if m, in := n.viewed(); in {
		m.p.in(func() { border, content, left, top, ok = m.Boxes() })
		return
	}
	if n.Type() != ElementNode {
		return
	}
	_, _, w, h, ok := n.LayoutBounds()
	p := n.p
	r := p.styleOf(n.ref())
	if !ok || r == 0 {
		return border, content, 0, 0, false
	}
	c := computed{n: n, s: style.Get(p.mem, r)}
	c.x = c.s.X(p.mem)
	s := c.s
	if s.Display == style.DisplayInline && !replaced[n.LocalName()] {
		return border, content, 0, 0, false
	}
	l, t := c.rawPad(style.Left), c.rawPad(style.Top)
	cw := w - float64(s.Border[style.Left]+s.Border[style.Right]+l+c.rawPad(style.Right))
	ch := h - float64(s.Border[style.Top]+s.Border[style.Bottom]+t+c.rawPad(style.Bottom))
	return [2]float64{w, h}, [2]float64{max(cw, 0), max(ch, 0)}, float64(l), float64(t), true
}

func (c *computed) margin(side int) string {
	s := c.s
	auto := side == style.Left && s.Flags&style.AutoLeft != 0 || side == style.Right && s.Flags&style.AutoRight != 0 ||
		side == style.Top && s.Flags&style.AutoMarginTop != 0 || side == style.Bottom && s.Flags&style.AutoMarginBottom != 0
	if c.values {
		if auto {
			return "auto"
		}
		return c.setLength(s.Margin[side], false, style.SlotMargin+side)
	}
	if !auto {
		return c.px(c.given(side, c.slot(s.Margin[side], style.SlotMargin+side)))
	}
	if side == style.Top || side == style.Bottom || !s.Display.BlockLevel() || s.Float != style.FloatNone {
		return "0px"
	}
	x, _, w, _, ok := c.box()
	p := c.parent()
	if !ok || p.IsZero() || !p.p.doc.IsElement(p.ref()) || p.p.doc.Aux(p.ref()) == 0 {
		return "0px"
	}
	px0, _, pw, _, ok := p.LayoutBounds()
	if !ok {
		return "0px"
	}
	ps := style.Of(p.p.doc, p.ref())
	left := float32(px0) + ps.Border[style.Left] + ps.Pad[style.Left]
	if side == style.Left {
		return c.px(x - left)
	}
	right := float32(px0+pw) - ps.Border[style.Right] - ps.Pad[style.Right]
	return c.px(right - x - w)
}

// inset is top, right, bottom or left: for a positioned box, where it is
// put.
func (c *computed) inset(side int) string {
	s := c.s
	if c.values {
		if s.Flags&(style.AutoTop<<side) != 0 {
			return "auto"
		}
		return c.setLength(s.Inset[side], s.Flags&(style.PctTop<<side) != 0, style.SlotInset+side)
	}
	switch s.Position {
	case style.PosStatic:
		return c.staticInset(side)
	case style.PosAbsolute, style.PosFixed:
		if s.Flags&(style.AutoTop<<side) != 0 {
			return c.placed(side)
		}
	}
	// Blink's ComputedStyleUtils::ValueForPositionOffset gives the
	// computed value of a pseudo-element without a box, and a relatively
	// positioned inline box's percentages as they are.
	if c.pseudo != "" && !c.boxed {
		if _, _, _, _, ok := c.box(); !ok {
			return c.staticInset(side)
		}
	}
	inline := s.Position == style.PosRelative && s.Display == style.DisplayInline && !replaced[c.localName()]
	relative := func(side int) bool {
		return s.Flags&(style.PctTop<<side) != 0 || s.Flags&style.Calc != 0 && c.x.CalcSet&(1<<(style.SlotInset+side)) != 0
	}
	if s.Flags&(style.AutoTop<<side) == 0 {
		if inline && relative(side) {
			return c.staticInset(side)
		}
		// Chrome resolves a percentage or calc() against the containing
		// block in layout units, and gives a length as it is.
		v := c.insetPx(side)
		if relative(side) {
			v = unit(v)
		}
		return c.px(v)
	}
	if o := side ^ 2; s.Position == style.PosRelative && s.Flags&(style.AutoTop<<o) == 0 {
		if inline && relative(o) {
			return "auto"
		}
		return c.px(-c.insetPx(o))
	}
	if s.Position == style.PosRelative {
		return "0px"
	}
	return "auto"
}

// insetPx is the px a set inset side resolves to.
func (c *computed) insetPx(side int) float32 {
	s := c.s
	if s.Flags&style.Calc != 0 && c.x.CalcSet&(1<<(style.SlotInset+side)) != 0 {
		return c.x.CalcAt(c.n.p.mem, style.SlotInset+side, c.cbSize(side))
	}
	if s.Flags&(style.PctTop<<side) != 0 {
		return s.Inset[side] * c.cbSize(side) / 100
	}
	return s.Inset[side]
}

// cbSize is the size percentages of inset side take: the width or height
// of n's parent's content box, or of the containing block's padding box
// of an absolutely positioned or fixed box.
func (c *computed) cbSize(side int) float32 {
	if c.s.Position == style.PosAbsolute || c.s.Position == style.PosFixed {
		_, _, w, h := c.outOfFlowCB()
		if side == style.Left || side == style.Right {
			return w
		}
		return h
	}
	if side == style.Left || side == style.Right {
		return c.cbWidth()
	}
	p := c.parent()
	if p.IsZero() || !p.p.doc.IsElement(p.ref()) || p.p.doc.Aux(p.ref()) == 0 {
		_, h := c.n.p.Viewport()
		return float32(h)
	}
	_, _, _, h, ok := p.LayoutBounds()
	if !ok {
		return 0
	}
	s := style.Of(p.p.doc, p.ref())
	return float32(h) - s.Border[style.Top] - s.Border[style.Bottom] - s.Pad[style.Top] - s.Pad[style.Bottom]
}

// outOfFlowCB is the padding box of an absolutely positioned or fixed
// box's containing block: the viewport, or its nearest positioned or
// transformed ancestor's.
func (c *computed) outOfFlowCB() (cx, cy, cw, ch float32) {
	vw, vh := c.n.p.Viewport()
	cw, ch = float32(vw), float32(vh)
	if c.s.Position == style.PosFixed {
		return
	}
	for q := c.parent(); !q.IsZero() && q.p.doc.IsElement(q.ref()) && q.p.doc.Aux(q.ref()) != 0; q = q.Parent() {
		qs := style.Of(q.p.doc, q.ref())
		if qs.Position == style.PosStatic && (qs.Ext == 0 || qs.X(q.p.mem).Transform == 0) {
			continue
		}
		bx, by, bw, bh, ok := q.LayoutBounds()
		if !ok {
			break
		}
		b := qs.Border
		cx, cy = float32(bx)+b[style.Left], float32(by)+b[style.Top]
		cw, ch = float32(bw)-b[style.Left]-b[style.Right], float32(bh)-b[style.Top]-b[style.Bottom]
		if k := q.p.scrollerOf(q.ref()); k != nil {
			// The boxes it holds are where it scrolls them to.
			cx, cy = cx-float32(k.Left), cy-float32(k.Top)
		}
		break
	}
	return
}

// placed is auto inset side of an absolutely positioned box: its margin
// box's distance from that side of its containing block's padding box.
func (c *computed) placed(side int) string {
	s := c.s
	x, y, w, h, ok := c.box()
	if !ok {
		return "auto"
	}
	cx, cy, cw, ch := c.outOfFlowCB()
	m := s.Margin
	switch side {
	case style.Top:
		return c.px(y - m[style.Top] - cy)
	case style.Bottom:
		return c.px(cy + ch - y - h - m[style.Bottom])
	case style.Left:
		return c.px(x - m[style.Left] - cx)
	}
	return c.px(cx + cw - x - w - m[style.Right])
}

// setLength is length v, or the calc() in slot i, as it is set: a
// percentage as one, and a sum of a length and a percentage as Chrome
// writes it.
func (c *computed) setLength(v float32, pct bool, slot int) string {
	if c.s.Flags&style.Calc != 0 && c.x.CalcSet&(1<<slot) != 0 {
		if c.x.Prog[slot] != 0 {
			return c.px(c.x.CalcAt(c.n.p.mem, slot, 0))
		}
		return c.lengthPct(c.x.Calc[slot][0], c.x.Calc[slot][1], false)
	}
	if pct {
		return c.lengthPct(0, v, true)
	}
	return c.px(v)
}

// length is a min or max size that layout doesn't resolve.
func (c *computed) length(v float32, pct bool, slot int) string {
	switch {
	case c.s.Flags&style.Calc != 0 && c.x.CalcSet&(1<<slot) != 0:
		if c.x.Prog[slot] == 0 && c.x.Calc[slot][0] == 0 {
			return num(c.x.Calc[slot][1]) + "%"
		}
		return c.px(c.x.CalcAt(c.n.p.mem, slot, c.cbWidth()))
	case pct:
		return num(v) + "%"
	}
	return c.px(v)
}

// replaced are the elements whose width and height apply inline.
var replaced = map[string]bool{"img": true, "video": true, "canvas": true, "iframe": true, "embed": true,
	"object": true, "svg": true, "audio": true, "input": true, "textarea": true, "select": true}

// size is the used width or height, with box-sizing.
func (c *computed) size(height bool) string {
	s := c.s
	_, _, w, h, ok := c.box()
	if !ok || s.Display == style.DisplayInline && !replaced[c.localName()] || s.Display == style.DisplayContents {
		v, pct := s.Width, s.Flags&style.PctWidth != 0
		if height {
			v, pct = s.Height, s.Flags&style.PctHeight != 0
		}
		// Blink's ComputedStyleUtils::UsedBoxSize: without a box, or for
		// an inline box that is not replaced, Chrome gives the size set.
		switch {
		case v != style.Auto && v >= 0 && !pct:
			return c.px(v)
		case pct:
			return num(v) + "%"
		}
		return "auto"
	}
	v := w
	a, b := style.Left, style.Right
	if height {
		v, a, b = h, style.Top, style.Bottom
	}
	if s.Flags&style.BorderBox == 0 {
		v -= s.Border[a] + s.Border[b] + c.rawPad(a) + c.rawPad(b)
	}
	return c.px(float32(math.Round(float64(max(v, 0))*64) / 64))
}

func (c *computed) transform() string {
	x := c.x
	if x.Transform&style.TransformFn == 0 {
		// The attribute of an SVG element is a presentation attribute of
		// transform.
		if x.Space&style.TransformAttr != 0 {
			if v, ok := c.n.p.doc.Attr(c.n.ref(), "transform"); ok {
				if m, ok := layout.SVGTransformAttr(v); ok {
					return "matrix(" + num(m[0]) + ", " + num(m[1]) + ", " + num(m[2]) + ", " + num(m[3]) + ", " + num(m[4]) + ", " + num(m[5]) + ")"
				}
			}
		}
		return "none"
	}
	if c.values && x.TList != 0 {
		return string(style.Text(c.n.p.mem, x.TList))
	}
	if x.T3 != 0 {
		return ""
	}
	_, _, w, h, _ := c.box()
	l := x.Linear
	e, f := x.ListMove(c.n.p.mem, w, h)
	if z := c.s.ZoomFactor(); z != 1 {
		e, f = e/z, f/z
	}
	return "matrix(" + num(l[0]) + ", " + num(l[1]) + ", " + num(l[2]) + ", " + num(l[3]) + ", " + num(e) + ", " + num(f) + ")"
}

// num is v as Chrome prints a number: at most six significant digits.
func num[F float32 | float64](v F) string {
	if v == 0 {
		return "0"
	}
	return strconv.FormatFloat(float64(v), 'g', 6, 64)
}

func px(v float32) string { return num(v) + "px" }

// px is length v, computed zoomed, as getComputedStyle gives it: divided
// by the element's effective zoom, as Blink's ZoomAdjustedPixelValue.
func (c *computed) px(v float32) string {
	if z := c.s.ZoomFactor(); z != 1 {
		v /= z
	}
	return px(v)
}
