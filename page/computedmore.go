package page

import (
	"strconv"
	"strings"

	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/style"
)

// more is the value of a property value's switch leaves out, and whether
// it is one known.
func (c *computed) more(prop string) (string, bool) {
	v, ok := c.more1(prop)
	if !ok {
		return c.shorthand(prop)
	}
	switch prop {
	case "background-color", "background-image", "background-position", "background-size", "background-repeat", "background-attachment",
		"background-position-x", "background-position-y":
		return v, true
	}
	if strings.HasPrefix(prop, "background-") {
		n := 0
		for ref := c.s.BgImage; ref != 0; ref = c.imageNext(ref) {
			n++
		}
		v = strings.Repeat(v+", ", max(n, 1)-1) + v
	}
	return v, true
}

// bgLayers is background list k (0: position, 1: size, 2: repeat, 3:
// attachment), each image layer's item as v gives it.
func (c *computed) bgLayers(k int, v func(style.BgItem) string) string {
	n := 0
	for ref := c.s.BgImage; ref != 0; ref = c.imageNext(ref) {
		n++
	}
	l := c.x.Bg(c.s.BgImage)
	items := make([]string, max(n, 1))
	for i := range items {
		items[i] = v(l.Layer(c.n.p.mem, k, i))
	}
	return strings.Join(items, ", ")
}

// maskLayers is mask list k (0: position, 1: size, 2: repeat) as v gives
// each layer's item: one for each mask image, or the one of a mask
// element. With k -1, the items have the flags of each layer's origin,
// clip, mode and composite, each layer's own where the mask shorthand or
// a list of them gave it.
func (c *computed) maskLayers(k int, v func(style.BgItem) string) string {
	n := 0
	for ref := c.x.Mask.Image; ref != 0; ref = c.imageNext(ref) {
		n++
	}
	m := &c.x.Mask
	items := make([]string, max(n, 1))
	for i := range items {
		var it style.BgItem
		switch {
		case k >= 0:
			it = m.Layer(c.n.p.mem, k, i)
		case m.Lists[0] != 0 && m.Lists[0] == m.Lists[2]:
			it = m.Layer(c.n.p.mem, 2, i)
		default:
			it.Flags = m.Flags
		}
		items[i] = v(it)
	}
	return strings.Join(items, ", ")
}

func (c *computed) imageNext(ref pagemem.Ref) pagemem.Ref {
	img, _ := style.GetImage(c.n.p.mem, ref)
	return img.Next
}

func (c *computed) more1(prop string) (string, bool) {
	s, x := c.s, c.x
	if v, ok := c.logical(prop); ok {
		return v, true
	}
	switch prop {
	case "justify-content":
		return boxAlign(x.Justify, "normal"), true
	case "align-content":
		return boxAlign(x.AlignContent, "normal"), true
	case "align-items":
		return boxAlign(x.AlignItems, "normal"), true
	case "justify-items":
		return boxAlign(x.JustifyItems, "normal"), true
	case "align-self":
		return boxAlign(x.AlignSelf, "auto"), true
	case "justify-self":
		return boxAlign(x.JustifySelf, "auto"), true
	case "order":
		return num(float64(x.Order)), true
	case "flex-basis":
		switch {
		case x.Basis == style.Auto:
			return "auto", true
		case x.Basis == style.BasisContent:
			return "content", true
		case s.Flex&style.FlexPctBasis != 0:
			return num(x.Basis) + "%", true
		}
		return c.px(x.Basis), true
	case "row-gap", "column-gap":
		i, v, pct := 0, x.ColumnGap, s.Flex&style.FlexPctColumnGap != 0
		if prop == "row-gap" {
			i, v, pct = 1, x.RowGap, s.Flex&style.FlexPctRowGap != 0
		}
		switch {
		case !x.GapSet[i]:
			return "normal", true
		case pct:
			return num(v) + "%", true
		}
		return c.px(v), true
	case "gap":
		r, _ := c.more("row-gap")
		col, _ := c.more("column-gap")
		if r == col {
			return r, true
		}
		return r + " " + col, true
	case "grid-auto-flow":
		v := "row"
		if x.GridFlow&style.GridFlowColumn != 0 {
			v = "column"
		}
		if x.GridFlow&style.GridFlowDense != 0 {
			v += " dense"
		}
		return v, true
	case "grid-column-start", "grid-column-end", "grid-row-start", "grid-row-end":
		i := map[string]int{"grid-column-start": 0, "grid-column-end": 1, "grid-row-start": 2, "grid-row-end": 3}[prop]
		l := x.GridPlace[i]
		var v []string
		switch l.Kind {
		case style.GridAuto:
			return "auto", true
		case style.GridSpan:
			v = append(v, "span")
		}
		if l.Name == 0 || l.Num {
			v = append(v, strconv.Itoa(int(l.N)))
		}
		if l.Name != 0 {
			v = append(v, string(style.Text(c.n.p.mem, l.Text)))
		}
		return strings.Join(v, " "), true
	case "border-top-left-radius", "border-top-right-radius", "border-bottom-right-radius", "border-bottom-left-radius":
		i := map[string]int{"border-top-left-radius": 0, "border-top-right-radius": 1, "border-bottom-right-radius": 2,
			"border-bottom-left-radius": 3}[prop]
		h := c.lengthPct(x.Radius[i][0], x.RadiusPct[i][0], false)
		v := c.lengthPct(x.Radius[i][1], x.RadiusPct[i][1], false)
		if h == v {
			return h, true
		}
		return h + " " + v, true
	case "box-shadow":
		return c.shadows(x.Shadow, true), true
	case "text-shadow":
		return c.shadows(s.TextShadow, false), true
	case "outline-style":
		return borderStyles[x.OutlineStyle], true
	case "outline-width":
		if x.OutlineStyle == style.BorderNone {
			return "0px", true
		}
		return c.px(x.OutlineWidth), true
	case "outline-offset":
		return c.px(x.OutlineOffset), true
	case "outline-color":
		if x.OutlineColor == 0 {
			return c.current(0), true
		}
		return c.colorOf(style.ExactOutline, keptApart(x.OutlineColor)), true
	case "object-fit":
		return [...]string{"fill", "contain", "cover", "none", "scale-down"}[x.Fit], true
	case "object-position":
		if !x.FitPosSet {
			return "50% 50%", true
		}
		return c.position(x.FitPos, x.FitPosPct, x.FitPosFlags), true
	case "aspect-ratio":
		wh := x.RatioWH
		if wh == [2]float32{} {
			return "auto", true
		}
		v := num(wh[0]) + " / " + num(wh[1])
		if x.RatioAuto {
			v = "auto " + v
		}
		return v, true
	case "transform-origin":
		if c.values {
			v := c.lengthPct(x.Origin[0], x.OriginPct[0], x.OriginPcts&1 != 0) + " " + c.lengthPct(x.Origin[1], x.OriginPct[1], x.OriginPcts&2 != 0)
			if x.OriginZ != 0 {
				v += " " + c.px(x.OriginZ)
			}
			return v, true
		}
		_, _, w, h, _ := c.box()
		v := c.px(x.Origin[0]+x.OriginPct[0]*w/100) + " " + c.px(x.Origin[1]+x.OriginPct[1]*h/100)
		if x.OriginZ != 0 {
			v += " " + c.px(x.OriginZ)
		}
		return v, true
	case "perspective-origin":
		if c.values {
			return c.lengthPct(x.PerspOrigin[0], x.PerspOriginPct[0], x.OriginPcts&4 != 0) + " " + c.lengthPct(x.PerspOrigin[1], x.PerspOriginPct[1], x.OriginPcts&8 != 0), true
		}
		_, _, w, h, _ := c.box()
		return c.px(x.PerspOrigin[0]+x.PerspOriginPct[0]*w/100) + " " + c.px(x.PerspOrigin[1]+x.PerspOriginPct[1]*h/100), true
	case "perspective":
		if x.Persp == 0 {
			return "none", true
		}
		return c.px(x.Persp), true
	case "backface-visibility":
		if x.Space&style.BackfaceHidden != 0 {
			return "hidden", true
		}
		return "visible", true
	case "transform-box":
		return style.TransformBoxes[int(x.Space&style.TransformBoxMask)>>style.TransformBoxShift], true
	case "transform-style":
		if x.Space&style.Preserve3D != 0 {
			return "preserve-3d", true
		}
		return "flat", true
	case "table-layout":
		if x.TableFixed {
			return "fixed", true
		}
		return "auto", true
	case "caret-color":
		if x.Paint.CaretSet {
			return c.colorOf(style.ExactCaret, x.Paint.Caret), true
		}
		return c.colorOf(style.ExactText, s.Color), true
	case "accent-color":
		a := x.Paint.AccentColor(s.Color)
		if a == 0 {
			return "auto", true
		}
		return c.color(a), true
	case "scrollbar-color":
		thumb, track, ok := x.Paint.BarColors(s.Color)
		if !ok {
			return "auto", true
		}
		return c.color(thumb) + " " + c.color(track), true
	case "color-scheme":
		if x.Paint.Scheme == 0 {
			return "normal", true
		}
		return string(style.Text(c.n.p.mem, x.Paint.Scheme)), true
	case "column-count":
		if x.Columns == 0 {
			return "auto", true
		}
		return strconv.Itoa(int(x.Columns)), true
	case "column-width":
		if x.ColumnWidth == style.Auto {
			return "auto", true
		}
		return c.px(x.ColumnWidth), true
	case "column-rule-style":
		return borderStyles[x.RuleStyle], true
	case "column-rule-width":
		if x.RuleStyle == style.BorderNone {
			return "0px", true
		}
		return c.px(x.RuleWidth), true
	case "column-rule-color":
		return c.current(x.RuleColor), true
	case "column-span":
		if x.ColumnSpanAll {
			return "all", true
		}
		return "none", true
	case "column-fill":
		if x.ColumnFillAuto {
			return "auto", true
		}
		return "balance", true
	case "break-before":
		return breaks[x.BreakBefore], true
	case "break-after":
		return breaks[x.BreakAfter], true
	case "break-inside":
		return breaks[x.BreakInside], true
	case "orphans":
		return strconv.Itoa(int(x.Orphans)), true
	case "widows":
		return strconv.Itoa(int(x.Widows)), true
	case "container-type":
		return [...]string{"normal", "inline-size", "size"}[x.Container], true
	case "content-visibility":
		return [...]string{"visible", "auto", "hidden"}[x.ContentVis], true
	case "contain-intrinsic-width", "contain-intrinsic-inline-size":
		return c.intrinsicSize(x, 0), true
	case "contain-intrinsic-height", "contain-intrinsic-block-size":
		return c.intrinsicSize(x, 1), true
	case "contain-intrinsic-size":
		w, h := c.intrinsicSize(x, 0), c.intrinsicSize(x, 1)
		if w == h {
			return w, true
		}
		return w + " " + h, true
	case "scrollbar-width":
		return [...]string{"auto", "thin", "none"}[s.Bars], true
	case "text-wrap-style":
		return [...]string{"auto", "balance", "stable", "pretty"}[s.WrapStyle], true
	case "overflow-wrap", "word-wrap":
		return [...]string{"normal", "break-word", "anywhere"}[s.OverflowWrap], true
	case "word-break":
		return [...]string{"normal", "break-all", "keep-all", "break-word", "auto-phrase"}[s.WordBreak], true
	case "text-wrap-mode":
		if s.WhiteSpace == style.WSNoWrap || s.WhiteSpace == style.WSPre {
			return "nowrap", true
		}
		return "wrap", true
	case "white-space-collapse":
		switch s.WhiteSpace {
		case style.WSPre, style.WSPreWrap:
			return "preserve", true
		case style.WSPreLine:
			return "preserve-breaks", true
		}
		return "collapse", true
	case "text-align-last":
		if s.AlignLast == 0 {
			return "auto", true
		}
		return [...]string{"start", "left", "center", "right", "end", "justify"}[min(s.AlignLast-1, style.AlignJustify)], true
	case "user-select", "-webkit-user-select":
		switch x.Paint.Flags & style.UserSelectMask {
		case style.UserSelectText:
			return "text", true
		case style.UserSelectNone:
			return "none", true
		case style.UserSelectAll:
			return "all", true
		}
		return "auto", true
	case "writing-mode":
		return [...]string{"horizontal-tb", "vertical-rl", "vertical-lr", "sideways-rl", "sideways-lr"}[s.Writing&style.WritingMode], true
	case "border-spacing":
		if s.Spacing[0] == s.Spacing[1] {
			return c.px(s.Spacing[0]), true
		}
		return c.px(s.Spacing[0]) + " " + c.px(s.Spacing[1]), true
	case "text-decoration-line":
		return decoLines(x.DecoOwn), true
	case "text-decoration-style":
		switch {
		case x.DecoOwn&style.DecoDotted != 0:
			return "dotted", true
		case x.DecoOwn&style.DecoDashed != 0:
			return "dashed", true
		case x.DecoOwn&style.DecoDouble != 0:
			return "double", true
		case x.DecoOwn&style.DecoWavy != 0:
			return "wavy", true
		}
		return "solid", true
	case "text-decoration-thickness":
		switch x.DecoThick {
		case style.Auto:
			return "auto", true
		case style.DecoFromFont:
			return "from-font", true
		}
		return c.px(x.DecoThick), true
	case "text-underline-offset":
		switch s.Underline {
		case style.UnderlineLength:
			return c.px(s.UnderlineOffset), true
		case style.UnderlinePct:
			return num(s.UnderlineOffset) + "%", true
		}
		return "auto", true
	case "text-decoration-color":
		if x.DecoColor == 0 {
			return c.colorOf(style.ExactText, s.Color), true
		}
		return c.colorOf(style.ExactDeco, keptApart(x.DecoColor)), true
	case "background-position-x", "background-position-y", "mask-position-x", "mask-position-y":
		i := 0
		if strings.HasSuffix(prop, "-y") {
			i = 1
		}
		axis := func(it style.BgItem) string {
			return c.lengthPct(it.Pos[i], it.Pct[i], it.Flags&(style.BgPosLenX<<i) == 0)
		}
		if strings.HasPrefix(prop, "mask-") {
			return c.maskLayers(0, axis), true
		}
		return c.bgLayers(0, axis), true
	case "border-image":
		if x.BorderImage.Source == 0 {
			return "none", true
		}
		b := &x.BorderImage
		return c.images(b.Source) + " " + c.borderImagePart(b, "slice") + " / " + c.borderImagePart(b, "width") +
			" / " + c.borderImagePart(b, "outset") + " " + c.borderImagePart(b, "repeat"), true
	case "border-image-source":
		return c.images(x.BorderImage.Source), true
	case "border-image-slice", "border-image-width", "border-image-outset", "border-image-repeat":
		return c.borderImagePart(&x.BorderImage, prop[len("border-image-"):]), true
	case "overscroll-behavior-x", "overscroll-behavior-y", "overscroll-behavior-inline", "overscroll-behavior-block":
		i := 0
		if strings.HasSuffix(prop, "-y") || strings.HasSuffix(prop, "-block") {
			i = 1
		}
		if (strings.HasSuffix(prop, "-inline") || strings.HasSuffix(prop, "-block")) && c.s.Vertical() {
			i = 1 - i
		}
		return [...]string{"auto", "contain", "none"}[x.Overscroll[i]], true
	case "scroll-margin-top", "scroll-margin-right", "scroll-margin-bottom", "scroll-margin-left":
		return c.px(x.ScrollMargin[sideIndex(prop)]), true
	case "scroll-padding-top", "scroll-padding-right", "scroll-padding-bottom", "scroll-padding-left":
		i := sideIndex(prop)
		if x.ScrollPadSet&(1<<i) == 0 {
			return "auto", true
		}
		return c.lengthPct(x.ScrollPad[i], x.ScrollPadPct[i], false), true
	case "mask-position":
		return c.maskLayers(0, func(it style.BgItem) string {
			return c.position(it.Pos, it.Pct, it.Flags)
		}), true
	case "mask-size":
		return c.maskLayers(1, func(it style.BgItem) string { return c.bgSize(it.Flags, it.Size, it.SizePct) }), true
	case "mask-repeat":
		return c.maskLayers(2, func(it style.BgItem) string { return repeat(it.Flags) }), true
	case "mask-origin":
		return c.maskLayers(-1, func(it style.BgItem) string {
			switch {
			case it.Flags&style.BgOriginBorder != 0:
				return "border-box"
			case it.Flags&style.BgOriginContent != 0:
				return "content-box"
			}
			return "padding-box"
		}), true
	case "mask-clip":
		return c.maskLayers(-1, func(it style.BgItem) string {
			switch {
			case it.Flags&style.MaskNoClip != 0:
				return "no-clip"
			case it.Flags&style.BgClipPadding != 0:
				return "padding-box"
			case it.Flags&style.BgClipContent != 0:
				return "content-box"
			}
			return "border-box"
		}), true
	case "mask-mode":
		return c.maskLayers(-1, func(it style.BgItem) string {
			switch {
			case it.Flags&style.MaskLuminance != 0:
				return "luminance"
			case it.Flags&style.MaskModeAlpha != 0:
				return "alpha"
			}
			return "match-source"
		}), true
	case "mask-composite":
		return c.maskLayers(-1, func(it style.BgItem) string {
			if k := int(it.Flags >> style.MaskCompositeShift & 15); k < len(style.MaskComposites) {
				return style.MaskComposites[k]
			}
			return "add"
		}), true
	case "filter":
		return c.filters(x.Filter), true
	case "backdrop-filter":
		return c.filters(x.Backdrop), true
	case "background-attachment":
		return c.bgLayers(3, func(it style.BgItem) string {
			switch {
			case it.Flags&style.BgFixed != 0:
				return "fixed"
			case it.Flags&style.BgLocal != 0:
				return "local"
			}
			return "scroll"
		}), true
	case "background-repeat":
		return c.bgLayers(2, func(it style.BgItem) string { return repeat(it.Flags) }), true
	case "background-origin":
		switch {
		case x.BgFlags&style.BgOriginBorder != 0:
			return "border-box", true
		case x.BgFlags&style.BgOriginContent != 0:
			return "content-box", true
		}
		return "padding-box", true
	case "background-clip":
		if x.BgFlags&style.BgClipText != 0 {
			return "text", true
		}
		switch {
		case x.BgFlags&style.BgClipPadding != 0:
			return "padding-box", true
		case x.BgFlags&style.BgClipContent != 0:
			return "content-box", true
		}
		return "border-box", true
	case "background-position":
		return c.bgLayers(0, func(it style.BgItem) string {
			return c.position(it.Pos, it.Pct, it.Flags)
		}), true
	case "background-size":
		return c.bgLayers(1, func(it style.BgItem) string { return c.bgSize(it.Flags, it.Size, it.SizePct) }), true
	case "fill":
		return c.paint(x.Paint.Fill, x.Paint.FillServer), true
	case "stroke":
		return c.paint(x.Paint.Stroke, x.Paint.StrokeServer), true
	case "stroke-width":
		return c.px(x.Paint.StrokeWidth), true
	case "fill-opacity":
		return num(x.Paint.FillOpacity), true
	case "stroke-opacity":
		return num(x.Paint.StrokeOpacity), true
	case "stroke-miterlimit":
		return num(x.Paint.MiterLimit), true
	case "fill-rule":
		if x.Paint.Flags&style.EvenOdd != 0 {
			return "evenodd", true
		}
		return "nonzero", true
	case "clip-rule":
		if x.Paint.Flags&style.ClipEvenOdd != 0 {
			return "evenodd", true
		}
		return "nonzero", true
	case "stroke-linecap":
		switch {
		case x.Paint.Flags&style.CapRound != 0:
			return "round", true
		case x.Paint.Flags&style.CapSquare != 0:
			return "square", true
		}
		return "butt", true
	case "stroke-linejoin":
		switch {
		case x.Paint.Flags&style.JoinRound != 0:
			return "round", true
		case x.Paint.Flags&style.JoinBevel != 0:
			return "bevel", true
		}
		return "miter", true
	case "text-anchor":
		switch {
		case x.Paint.Flags&style.AnchorMiddle != 0:
			return "middle", true
		case x.Paint.Flags&style.AnchorEnd != 0:
			return "end", true
		}
		return "start", true
	case "stop-color":
		return c.colorOf(style.ExactStop, x.Paint.StopColor), true
	case "stop-opacity":
		return num(x.Paint.StopOpacity), true
	case "flood-color":
		return c.colorOf(style.ExactFlood, x.Paint.FloodColor), true
	case "flood-opacity":
		return num(x.Paint.FloodOpacity), true
	case "lighting-color":
		return c.colorOf(style.ExactLighting, x.Paint.LightingColor), true
	case "translate":
		if x.Transform&style.TransformMove == 0 || x.MoveProg != [2]pagemem.Ref{} {
			if x.Transform&style.TransformMove == 0 {
				return "none", true
			}
			return "", false
		}
		v := c.lengthPct(x.Move[0], x.MovePct[0], false)
		if y := c.lengthPct(x.Move[1], x.MovePct[1], false); y != "0px" || x.MoveZ != 0 {
			v += " " + y
		}
		if x.MoveZ != 0 {
			v += " " + c.px(x.MoveZ)
		}
		return v, true
	case "rotate":
		switch {
		case x.Transform&style.TransformRotate == 0:
			return "none", true
		case x.RotAxis != [3]float32{}:
			return "", false
		}
		return num(x.Rotate) + "deg", true
	case "scale":
		switch {
		case x.Transform&style.TransformScale == 0:
			return "none", true
		case x.ScaleZ != 1:
			return num(x.Scale[0]) + " " + num(x.Scale[1]) + " " + num(x.ScaleZ), true
		case x.Scale[0] != x.Scale[1]:
			return num(x.Scale[0]) + " " + num(x.Scale[1]), true
		}
		return num(x.Scale[0]), true
	case "appearance", "-webkit-appearance":
		if !x.NoAppearance {
			switch c.localName() {
			case "input", "textarea", "select", "button", "meter", "progress":
				return "auto", true
			}
			if c.fileInput() {
				return "auto", true
			}
		}
		return "none", true
	case "font-kerning":
		return [...]string{"auto", "normal", "none"}[x.Paint.Kerning], true
	case "font-variant-caps":
		return style.CapsNames[s.Caps], true
	case "font-variant-numeric", "font-variant-east-asian", "font-variant-alternates", "font-variant-position",
		"font-variant-emoji":
		for i := range style.VariantProps {
			if style.VariantProps[i].Name == prop {
				return style.VariantText(x.Paint.Variants, i), true
			}
		}
	case "font-variant-ligatures":
		switch v := x.Paint.Ligatures; v {
		case 0:
			return "normal", true
		case style.LigNone:
			return "none", true
		default:
			var w []string
			for i, names := range style.LigatureNames {
				if g := v >> (2 * i) & 3; g != 0 {
					w = append(w, names[g-1])
				}
			}
			return strings.Join(w, " "), true
		}
	case "font-feature-settings":
		fs := style.FontFeatures(c.n.p.mem, x.Paint.Features)
		if len(fs) == 0 {
			return "normal", true
		}
		var b []byte
		for i, f := range fs {
			if i > 0 {
				b = append(b, ", "...)
			}
			b = append(b, '"', byte(f.Tag>>24), byte(f.Tag>>16), byte(f.Tag>>8), byte(f.Tag), '"')
			if f.Value != 1 {
				b = append(b, ' ')
				b = append(b, num(float32(f.Value))...)
			}
		}
		return string(b), true
	case "overflow-block", "overflow-inline":
		if prop == "overflow-block" != s.Vertical() {
			return c.value("overflow-y"), true
		}
		return c.value("overflow-x"), true
	case "grid-template-areas":
		if x.GridAreas == 0 {
			return "none", true
		}
		return string(style.GridAreasText(c.n.p.mem, x.GridAreas)), true
	case "container-name":
		if x.ContainerText == 0 {
			return "none", true
		}
		return string(style.Text(c.n.p.mem, x.ContainerText)), true
	case "will-change":
		if x.WillText == 0 {
			return "auto", true
		}
		return string(style.Text(c.n.p.mem, x.WillText)), true
	case "contain":
		const all = style.ContainLayout | style.ContainStyle | style.ContainPaint
		switch {
		case x.Contains == all && x.Contain == style.ContainSize:
			return "strict", true
		case x.Contains == all && x.Contain == 0:
			return "content", true
		}
		var parts []string
		switch x.Contain {
		case style.ContainSize:
			parts = append(parts, "size")
		case style.ContainInlineSize:
			parts = append(parts, "inline-size")
		}
		for i, k := range []string{"layout", "style", "paint"} {
			if x.Contains&(1<<i) != 0 {
				parts = append(parts, k)
			}
		}
		if len(parts) == 0 {
			return "none", true
		}
		return strings.Join(parts, " "), true
	case "clip-path":
		if x.Paint.ClipPath == 0 && x.Paint.ClipShape == 0 {
			return "none", true
		}
		return c.clipPath(x), true
	case "marker-start", "marker-mid", "marker-end":
		ref := x.Paint.Markers[map[string]int{"marker-start": 0, "marker-mid": 1, "marker-end": 2}[prop]]
		if ref == 0 {
			return "none", true
		}
		return serverURL(c.n.p.mem, ref), true
	case "stroke-dasharray":
		d := style.Dashes(c.n.p.mem, x.Paint.Dash)
		if len(d) == 0 {
			return "none", true
		}
		v := make([]string, len(d))
		for i, l := range d {
			v[i] = c.px(l)
		}
		return strings.Join(v, ", "), true
	case "stroke-dashoffset":
		return c.px(x.Paint.DashOffset), true
	case "math-depth":
		return strconv.Itoa(int(s.MathDepth)), true
	case "zoom":
		if x.Zoom == 0 {
			return "1", true
		}
		return num(x.Zoom), true
	case "math-style":
		if s.Math&style.MathCompact != 0 {
			return "compact", true
		}
		return "normal", true
	case "math-shift":
		if s.Math&style.MathShiftCompact != 0 {
			return "compact", true
		}
		return "normal", true
	case "text-emphasis-color":
		return c.colorOf(style.ExactText, s.Color), true
	case "border-start-start-radius", "border-start-end-radius", "border-end-start-radius", "border-end-end-radius":
		corner := map[string]string{"border-start-start-radius": "top-left", "border-start-end-radius": "top-right",
			"border-end-start-radius": "bottom-left", "border-end-end-radius": "bottom-right"}[prop]
		if s.RTL() {
			corner = strings.NewReplacer("left", "right", "right", "left").Replace(corner)
		}
		return c.more("border-" + corner + "-radius")
	case "mask-type":
		if x.Paint.Flags&style.MaskAlpha != 0 {
			return "alpha", true
		}
		return "luminance", true
	case "vector-effect":
		if x.Paint.Flags&style.NonScalingStroke != 0 {
			return "non-scaling-stroke", true
		}
		return "none", true
	}
	if v, ok := unmodeled[prop]; ok {
		return v, true
	}
	return "", false
}

// logical is a flow-relative property: the physical one its side is in
// the element's writing mode and direction.
func (c *computed) logical(prop string) (string, bool) {
	for _, k := range [...]struct {
		pre, post string
	}{{"margin-", ""}, {"padding-", ""}, {"border-", "-width"}, {"border-", "-style"}, {"border-", "-color"}, {"inset-", ""},
		{"scroll-margin-", ""}, {"scroll-padding-", ""}} {
		if !strings.HasPrefix(prop, k.pre) || !strings.HasSuffix(prop, k.post) {
			continue
		}
		side := -1
		switch prop[len(k.pre) : len(prop)-len(k.post)] {
		case "block-start":
			side = style.Top
		case "block-end":
			side = style.Bottom
		case "inline-start":
			side = style.Left
		case "inline-end":
			side = style.Right
		}
		if side < 0 {
			return "", false
		}
		pre := k.pre
		if pre == "inset-" {
			pre = ""
		}
		return c.value(pre + sides[style.PhysSide(side, c.s.Writing, c.s.RTL())] + k.post), true
	}
	v := c.s.Vertical()
	switch prop {
	case "block-size", "inline-size":
		if prop == "block-size" != v {
			return c.value("height"), true
		}
		return c.value("width"), true
	case "min-block-size", "min-inline-size":
		if prop == "min-block-size" != v {
			return c.value("min-height"), true
		}
		return c.value("min-width"), true
	case "max-block-size", "max-inline-size":
		if prop == "max-block-size" != v {
			return c.value("max-height"), true
		}
		return c.value("max-width"), true
	}
	return "", false
}

var breaks = [...]string{"auto", "avoid", "column"}

// current is color v, or currentColor if 0.
func (c *computed) current(v uint32) string {
	if v == 0 {
		return c.colorOf(style.ExactText, c.s.Color)
	}
	return c.color(keptApart(v))
}

func boxAlign(v style.BoxAlign, normal string) string {
	if v == style.BoxNormal {
		return normal
	}
	return [...]string{"normal", "stretch", "start", "end", "flex-start", "flex-end", "center", "right", "baseline",
		"last baseline", "space-between", "space-around", "space-evenly"}[v]
}

// shadows is a box-shadow (spread) or text-shadow list.
func (c *computed) shadows(ref pagemem.Ref, spread bool) string {
	sh := style.Shadows(c.n.p.mem, ref)
	if len(sh) == 0 {
		return "none"
	}
	v := make([]string, len(sh))
	for i, d := range sh {
		v[i] = c.color(d.Color) + " " + c.px(d.X) + " " + c.px(d.Y) + " " + c.px(d.Blur)
		if spread {
			v[i] += " " + c.px(d.Spread)
		}
		if d.Inset != 0 {
			v[i] += " inset"
		}
	}
	return strings.Join(v, ", ")
}

// filters is a filter list.
func (c *computed) filters(ref pagemem.Ref) string {
	ops := style.Filters(c.n.p.mem, ref)
	if len(ops) == 0 {
		return "none"
	}
	v := make([]string, 0, len(ops))
	for _, f := range ops {
		switch f.Kind {
		case style.FilterBlur:
			v = append(v, "blur("+c.px(f.A)+")")
		case style.FilterHueRotate:
			v = append(v, "hue-rotate("+num(f.A)+"deg)")
		case style.FilterDropShadow:
			v = append(v, "drop-shadow("+c.color(f.Color)+" "+c.px(f.X)+" "+c.px(f.Y)+" "+c.px(f.A)+")")
		case style.FilterURL, style.FilterSVG:
			return ""
		default:
			name := [...]string{"", "brightness", "contrast", "grayscale", "", "invert", "opacity", "saturate", "sepia"}[f.Kind]
			v = append(v, name+"("+num(f.A)+")")
		}
	}
	return strings.Join(v, " ")
}

// paint is fill or stroke: a color, none, or a paint server.
func (c *computed) paint(v uint32, server pagemem.Ref) string {
	if server != 0 {
		// No fallback and a fallback of none are both kept as 0, printed
		// as no fallback.
		u := serverURL(c.n.p.mem, server)
		if v != 0 {
			u += " " + c.color(v)
		}
		return u
	}
	if v == 0 {
		return "none"
	}
	return c.color(v)
}

func repeat(f uint32) string {
	var k [2]string
	for a := range 2 {
		switch {
		case f&(style.BgNoRepeatX<<a) != 0:
			k[a] = "no-repeat"
		case f&(style.BgSpaceX<<a) != 0:
			k[a] = "space"
		case f&(style.BgRoundX<<a) != 0:
			k[a] = "round"
		default:
			k[a] = "repeat"
		}
	}
	switch {
	case k[0] == k[1]:
		return k[0]
	case k == [2]string{"repeat", "no-repeat"}:
		return "repeat-x"
	case k == [2]string{"no-repeat", "repeat"}:
		return "repeat-y"
	}
	return k[0] + " " + k[1]
}

func (c *computed) bgSize(f uint32, v, pct [2]float32) string {
	switch {
	case f&style.BgCover != 0:
		return "cover"
	case f&style.BgContain != 0:
		return "contain"
	}
	axis := func(pxBit, pctBit uint32, i int) string {
		switch {
		case f&pctBit != 0 && f&pxBit != 0:
			return c.lengthPct(v[i], pct[i], true)
		case f&pctBit != 0:
			return num(pct[i]) + "%"
		case f&pxBit != 0:
			return c.px(v[i])
		}
		return "auto"
	}
	x, y := axis(style.BgSizePxX, style.BgSizePctX, 0), axis(style.BgSizePxY, style.BgSizePctY, 1)
	if y == "auto" {
		return x
	}
	return x + " " + y
}

// unmodeled are the initial values of the properties Chrome computes that
// avrid doesn't model: what it draws as.
var unmodeled = map[string]string{
	"animation-composition": "replace", "app-region": "none", "background-blend-mode": "normal",
	"baseline-source": "auto", "border-image-outset": "0", "border-image-repeat": "stretch",
	"border-image-slice": "100%", "border-image-source": "none", "border-image-width": "1",
	"box-decoration-break": "slice", "buffered-rendering": "auto", "caret-animation": "auto",
	"color-interpolation": "srgb", "color-rendering": "auto", "dynamic-range-limit": "no-limit",
	"empty-cells": "show", "field-sizing": "fixed", "font-language-override": "normal",
	"font-optical-sizing": "auto", "font-size-adjust": "none",
	"hyphenate-character": "auto", "hyphenate-limit-chars": "auto", "image-orientation": "from-image",
	"image-rendering": "auto", "initial-letter": "normal", "interactivity": "auto",
	"interpolate-size": "numeric-only", "line-break": "auto",
	"object-view-box": "none", "overflow-anchor": "auto", "overlay": "none",
	"paint-order": "normal", "print-color-adjust": "economy", "reading-flow": "normal", "reading-order": "0",
	"ruby-align": "space-around", "ruby-position": "over", "scrollbar-gutter": "auto",
	"shape-image-threshold": "0", "shape-margin": "0px", "shape-outside": "none", "shape-rendering": "auto",
	"speak": "normal", "text-autospace": "no-autospace", "text-emphasis-position": "over",
	"text-emphasis-style": "none", "text-size-adjust": "auto", "text-spacing-trim": "normal",
	"text-underline-position": "auto", "timeline-scope": "none",
	"view-timeline-axis": "block", "view-timeline-inset": "auto", "view-timeline-name": "none",
	"view-transition-class": "none", "view-transition-group": "normal", "view-transition-name": "none",
	"hyphens": "manual", "tab-size": "8",
	"text-overflow": "clip", "touch-action": "auto", "text-rendering": "auto", "text-decoration-skip-ink": "auto",
	"font-synthesis-weight": "auto", "font-synthesis-style": "auto", "font-synthesis-small-caps": "auto",
	"offset-path": "none", "offset-distance": "0px", "offset-position": "normal", "offset-rotate": "auto 0deg",
	"offset-anchor": "auto", "animation-timeline": "auto", "animation-range-start": "normal",
	"animation-range-end": "normal",
	"mask-composite":      "add", "-webkit-text-stroke-width": "0px",
	"baseline-shift": "0px",
}

// intrinsicSize is contain-intrinsic-width (axis 0) or -height as Chrome
// computes it, content-visibility: auto adding auto.
func (c *computed) intrinsicSize(x *style.Ext, axis int) string {
	v := "none"
	if x.Intrinsic[axis] != style.Auto {
		v = c.px(x.Intrinsic[axis])
	}
	if x.IntrinsicAuto>>axis&1 != 0 || x.ContentVis == style.CVAuto {
		v = "auto " + v
	}
	return v
}

// sideIndex is the side a property named for one ends with.
func sideIndex(prop string) int {
	for i, s := range sides {
		if strings.HasSuffix(prop, "-"+s) {
			return i
		}
	}
	return 0
}

// position is a background, mask or object position as Blink prints it:
// an axis given as a length alone in px, else as a percentage.
func (c *computed) position(pos, pct [2]float32, flags uint32) string {
	return c.lengthPct(pos[0], pct[0], flags&style.BgPosLenX == 0) + " " + c.lengthPct(pos[1], pct[1], flags&style.BgPosLenY == 0)
}

// borderImagePart is border-image longhand border-image-<name>'s value in
// b, but for the source.
func (c *computed) borderImagePart(b *style.BorderImage, name string) string {
	var v [4]string
	for i := range v {
		bit := uint8(1) << i
		switch {
		case name == "slice" && b.SlicePct&bit != 0:
			v[i] = num(b.Slice[i]) + "%"
		case name == "slice":
			v[i] = num(b.Slice[i])
		case name == "width" && b.WidthAuto&bit != 0:
			v[i] = "auto"
		case name == "width" && b.WidthNum&bit != 0:
			v[i] = num(b.Width[i])
		case name == "width" && b.WidthHasPct&bit != 0 && b.WidthPct[i] == 0 && b.Width[i] != 0:
			v[i] = "calc(0% + " + c.px(b.Width[i]) + ")"
		case name == "width":
			v[i] = c.lengthPct(b.Width[i], b.WidthPct[i], b.WidthHasPct&bit != 0)
		case b.OutsetNum&bit != 0:
			v[i] = num(b.Outset[i])
		default:
			v[i] = c.px(b.Outset[i])
		}
	}
	switch name {
	case "repeat":
		rules := [...]string{"stretch", "repeat", "round", "space"}
		if b.Repeat[0] == b.Repeat[1] {
			return rules[b.Repeat[0]]
		}
		return rules[b.Repeat[0]] + " " + rules[b.Repeat[1]]
	case "slice":
		if b.Fill {
			return fourSides(v) + " fill"
		}
	}
	return fourSides(v)
}
