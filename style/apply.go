package style

import (
	"math"
	"strconv"
	"strings"
	"unsafe"

	"github.com/samyfodil/avrid/css"
	"github.com/samyfodil/avrid/font"
	"github.com/samyfodil/avrid/pagemem"
)

// tokens is a value kept for later: generated content and counters, which
// aren't part of the Style record.
type tokens struct {
	mem *pagemem.Memory
	t   []css.Token
}

// applier applies declarations to one element's style.
type applier struct {
	page     uint8 // the root element's Scheme, which the highlight colors follow
	colorSet bool  // color was declared
	// colorCurrent is set when color was declared currentcolor.
	colorCurrent bool
	// last, if not nil, gets the color the applier read last, as Blink
	// keeps it, and exacts holds the exact colors of the style's
	// properties, in the order of their Prop.
	last   *exactColor
	exacts [maxExact]ExactColor
	nexact int
	// parentText is the parent's exact color, if parentTextOK.
	parentText   ExactColor
	parentTextOK bool
	s, ps, ua    *Style
	x, uaX       *Ext                      // s's and ua's Ext properties
	xset         bool                      // x was written
	arena        *pagemem.Arena            // receives background images; nil only checks values
	progs        *pagemem.Vec[pagemem.Ref] // the Calc programs in arena
	blobs        *blobTable                // the records in arena, nil to keep each
	mark         pagemem.Mark              // arena before alloc
	rem          float32                   // the root's font size, unzoomed
	vw, vh       float32
	// zoom is the element's effective zoom and pzoom its parent's, 0 for 1.
	zoom, pzoom float32
	cqw, cqh    float32 // the sizes container units are relative to
	cqUsed      *bool
	lhUsed      *bool
	lh, plh     float32 // the element's line height and its parent's, once lh is in use
	root        rootUnits

	sizeKeyword bool // font-size is a keyword, medium, small and so on
	sizeMath    bool // font-size is math, which the cascade resolves once math-depth is known
	families    []Family
	builtin     func(face int) FontUnits
	famAt       int // where the last font shorthand's family list starts

	// In the late pass, font-relative lengths and currentColor resolve
	// against the font size, face and color the early pass computed, and
	// logical properties against its direction.
	late  bool
	rtl   bool
	wm    uint8
	em    float32
	color uint32
	face  uint8
	gen   uint8

	cs *counterStyles // nil only checks values

	content, quotes                            tokens
	anims                                      [8]animDecl // animation declarations, in cascade order
	nanims                                     int
	trans                                      [8]animDecl // transition declarations, in cascade order
	ntrans                                     int
	counterReset, counterIncrement, counterSet tokens

	valign, valignPct float32 // a vertical-align length, px up plus a percentage of the line height
}

// ext is the Ext record to write to.
func (a *applier) ext() *Ext {
	a.xset = true
	return a.x
}

func (a *applier) lengths(em float32) lengths {
	z := a.zoomFactor()
	l := lengths{sink: a.last, em: em, rem: a.rem * z, vw: a.vw, vh: a.vh, cqw: a.cqw, cqh: a.cqh, cqUsed: a.cqUsed, zoom: z,
		scheme: a.s.Scheme, page: a.page, vertical: a.s.Vertical(), current: a.currentColor(), hasCurrent: true}
	face, gen := a.face, a.gen
	if !a.late {
		face, gen = a.ps.Face, a.ps.Gen // font-size resolves in its parent's font
	}
	u := a.units(face, gen)
	l.ex, l.ch, l.cap, l.ic = u.Ex, u.Ch, u.Cap, u.Ic
	l.lh, l.lhUsed, l.root = a.lh, a.lhUsed, a.root.zoomed(z)
	l.stood, l.rootStood = a.stoodIn(face), a.stoodIn(a.root.face)
	if !a.late {
		l.lh = a.plh
	}
	return l
}

// rootUnits are the root element's font-relative units, in unzoomed px,
// which the root-relative units are, and its face.
type rootUnits struct {
	ex, ch, cap, ic, lh float32
	face                uint8
}

// zoomed is u in px zoomed by z.
func (u rootUnits) zoomed(z float32) rootUnits {
	if z != 1 {
		u.ex, u.ch, u.cap, u.ic, u.lh = u.ex*z, u.ch*z, u.cap*z, u.ic*z, u.lh*z
	}
	return u
}

// zoomFactor is the element's effective zoom.
func (a *applier) zoomFactor() float32 {
	if a.zoom == 0 {
		return 1
	}
	return a.zoom
}

// rezoom is the factor the parent's computed lengths, inherited, take to
// be in the element's zoom.
func (a *applier) rezoom() float32 {
	z, pz := a.zoomFactor(), a.pzoom
	if pz == 0 {
		pz = 1
	}
	return z / pz
}

// rootUnits is the root units of root style s.
func (a *applier) rootUnits(s *Style) rootUnits {
	u := a.units(s.Face, s.Gen)
	l := lengths{em: s.Size, ic: u.Ic}
	return rootUnits{ex: float32(l.part(u.Ex)), ch: float32(l.part(u.Ch)), cap: float32(l.part(u.Cap)),
		ic: float32(l.icPx()), lh: lineHeight(s, u), face: s.Face}
}

// stoodIn is StoodIn of the web font family of face while the units of
// its generic family stand in for its, or nil.
func (a *applier) stoodIn(face uint8) *bool {
	if f := int(face >> FamilyShift); f != 0 && f <= len(a.families) && a.families[f-1].Em == 0 {
		return &a.families[f-1].StoodIn
	}
	return nil
}

// standIn notes the units of the generic family standing in for those of
// the web font family of face were used.
func (a *applier) standIn(face uint8) {
	if p := a.stoodIn(face); p != nil {
		*p = true
	}
}

// lineHeight is the line height of style s in px, its primary font's
// units u, as Blink computes it: normal is the font's line spacing.
func lineHeight(s *Style, u FontUnits) float32 {
	switch {
	case s.Flags&LineHeightPx != 0:
		return s.LineHeight
	case s.LineHeight == 0:
		if u.Em == 0 {
			return 0
		}
		scale := float32(int32(float32(s.Size*100))) / 100 / u.Em
		round := func(v float32) float32 { return float32(math.Round(float64(v * scale))) }
		return round(u.Asc) + round(u.Desc) + round(u.Gap)
	}
	return layoutFloor(float32(float64(layoutFloor(s.Size)) * float64(s.LineHeight)))
}

// layoutFloor is v cut down to Blink's 64ths of a pixel.
func layoutFloor(v float32) float32 { return float32(math.Floor(float64(v)*64) / 64) }

// units is the units of the primary font of face in generic family gen,
// that of gen while the font of face's web font family is not loaded.
func (a *applier) units(face, gen uint8) FontUnits {
	if f := int(face >> FamilyShift); f != 0 && f <= len(a.families) && a.families[f-1].Em != 0 {
		return a.families[f-1].FontUnits
	} else if a.builtin != nil && gen < font.BuiltinFamilies {
		return a.builtin(int(gen)*4 + int(face&(bold|italic)))
	}
	return FontUnits{}
}

func (a *applier) emSize() float32 {
	if a.late {
		return a.em
	}
	return a.s.Size
}

func (a *applier) currentColor() uint32 {
	if a.late {
		return a.color
	}
	return a.s.Color
}

// apply applies one longhand or shorthand from its value tokens and reports
// whether the value was valid.
func (a *applier) apply(p Prop, mem *pagemem.Memory, toks []css.Token) bool {
	r := reader{mem: mem, t: toks}
	if r.done() {
		return false
	}
	if a.last != nil {
		*a.last = exactColor{}
	}
	s := a.s
	l := a.lengths(a.emSize())
	switch p {
	case pDisplay:
		return a.display(&r)
	case pColorScheme:
		var buf [64]byte
		sc, text, ok := colorScheme(&r, buf[:0])
		if !ok {
			return false
		}
		s.Scheme = sc
		if a.late && (len(text) > 0 || a.x.Paint.Scheme != 0) {
			ref := pagemem.Ref(0)
			if len(text) > 0 {
				ref = a.text(text)
			}
			a.ext().Paint.Scheme = ref
		}
		return true
	case pColor:
		l.current = a.ps.Color
		c, current, ok := l.color(&r)
		if !ok || !r.done() {
			return false
		}
		if current {
			c = a.ps.Color
			a.putExact(ExactText, a.parentText, a.parentTextOK)
		} else {
			a.noteExact(ExactText, false)
		}
		s.Color, a.colorSet, a.colorCurrent = c, true, current
		return true
	case pBackgroundColor:
		c, current, ok := l.color(&r)
		if !ok || !r.done() {
			return false
		}
		if current {
			c = a.currentColor()
		}
		s.Background = c
		a.noteExact(ExactBackground, current)
		return true
	case pFontSize:
		return a.fontSize(&r) && r.done()
	case pFontWeight:
		w, ok := a.fontWeight(&r)
		if !ok || !r.done() {
			return false
		}
		a.setWeight(w)
		return true
	case pFontStyle:
		it, ok := fontStyle(&r)
		if !ok || !r.done() {
			return false
		}
		a.setItalic(it)
		return true
	case pFontFamily:
		start := r.i
		fl, ok := fontFamily(&r, a.families)
		if !ok {
			return false
		}
		fl.list = a.familyList(&r, start)
		a.setFamily(fl)
		return true
	case pLineHeight:
		return a.lineHeight(&r) && r.done()
	case pTextAlign:
		w, ok := r.ident()
		if !ok || !r.done() {
			return false
		}
		var v Align
		switch {
		case equalFold(w, "center"):
			v = AlignCenter
		case equalFold(w, "-webkit-center"):
			v = AlignCenter | AlignWebkit
		case equalFold(w, "-internal-center"):
			// A th's: centered unless its parent aligns otherwise.
			v = AlignCenter
			if pa := a.ps.Align & (AlignText | AlignWebkit); pa != AlignStart {
				v = pa
			}
		case equalFold(w, "right"):
			v = AlignRight
		case equalFold(w, "-webkit-right"):
			v = AlignRight | AlignWebkit
		case equalFold(w, "left"):
			v = AlignLeft
		case equalFold(w, "-webkit-left"):
			v = AlignLeft | AlignWebkit
		case equalFold(w, "start"):
			v = AlignStart
		case equalFold(w, "justify"):
			v = AlignJustify
		case equalFold(w, "end"):
			v = AlignEnd
		case equalFold(w, "match-parent"):
			v = a.ps.Align & (AlignText | AlignWebkit)
			if v == AlignStart || v == AlignEnd {
				end := v == AlignEnd
				v = AlignLeft
				if end != a.ps.RTL() {
					v = AlignRight
				}
			}
		default:
			return false
		}
		s.Align = s.Align&^(AlignText|AlignWebkit) | v
		return true
	case pFontKerning:
		w, ok := r.ident()
		if !ok || !r.done() {
			return false
		}
		var k uint8
		switch {
		case equalFold(w, "none"):
			k = KerningNone
		case equalFold(w, "normal"):
			k = KerningNormal
		case !equalFold(w, "auto"):
			return false
		}
		a.setFontVariants(s.Caps, a.x.Paint.Ligatures, k, a.x.Paint.Features)
		return true
	case pFontVariantLigatures:
		return a.ligatures(&r)
	case pFontFeatureSettings:
		return a.featureSettings(&r)
	case pFontVariantCaps:
		w, ok := r.ident()
		if !ok || !r.done() {
			return false
		}
		for i, n := range CapsNames {
			if equalFold(w, n) {
				s.Caps = uint8(i)
				return true
			}
		}
		return false
	case pFontVariantNumeric, pFontVariantEastAsian, pFontVariantAlternates, pFontVariantPosition, pFontVariantEmoji:
		return a.variant(&r, int(p-pFontVariantNumeric))
	case pFontVariant:
		return a.fontVariant(&r)
	case pTextAlignLast:
		w, ok := r.ident()
		if !ok || !r.done() {
			return false
		}
		var v Align
		switch {
		case equalFold(w, "auto"):
			s.AlignLast = 0
			return true
		case equalFold(w, "start"):
			v = AlignStart
		case equalFold(w, "end"):
			v = AlignEnd
		case equalFold(w, "left"):
			v = AlignLeft
		case equalFold(w, "right"):
			v = AlignRight
		case equalFold(w, "center"):
			v = AlignCenter
		case equalFold(w, "justify"):
			v = AlignJustify
		default:
			return false
		}
		s.AlignLast = v + 1
		return true
	case pUnicodeBidi:
		w, ok := r.ident()
		if !ok || !r.done() {
			return false
		}
		switch {
		case equalFold(w, "normal"):
			s.Bidi = BidiNormal
		case equalFold(w, "bidi-override"), equalFold(w, "isolate-override"):
			s.Align |= AlignOverride
			s.Align &^= AlignOverrideRTL
			if a.rtl {
				s.Align |= AlignOverrideRTL
			}
			s.Bidi = BidiOverride
			if equalFold(w, "isolate-override") {
				s.Bidi = BidiIsolateOverride
			}
		case equalFold(w, "embed"), equalFold(w, "isolate"), equalFold(w, "plaintext"):
			s.Align &^= AlignOverride | AlignOverrideRTL
			s.Bidi = BidiEmbed
			if equalFold(w, "isolate") {
				s.Bidi = BidiIsolate
			} else if equalFold(w, "plaintext") {
				s.Bidi = BidiPlaintext
			}
		default:
			return false
		}
		return true
	case pDirection:
		w, ok := r.ident()
		if !ok || !r.done() {
			return false
		}
		switch {
		case equalFold(w, "ltr"):
			s.Align &^= AlignRTL
		case equalFold(w, "rtl"):
			s.Align |= AlignRTL
		default:
			return false
		}
		return true
	case pWritingMode:
		w, ok := r.ident()
		if !ok || !r.done() {
			return false
		}
		var m uint8
		switch {
		case equalFold(w, "horizontal-tb"), equalFold(w, "lr"), equalFold(w, "lr-tb"), equalFold(w, "rl"), equalFold(w, "rl-tb"):
			m = WritingHorizontal
		case equalFold(w, "vertical-rl"), equalFold(w, "tb"), equalFold(w, "tb-rl"):
			m = WritingVerticalRL
		case equalFold(w, "vertical-lr"):
			m = WritingVerticalLR
		case equalFold(w, "sideways-rl"):
			m = WritingSidewaysRL
		case equalFold(w, "sideways-lr"):
			m = WritingSidewaysLR
		default:
			return false
		}
		s.Writing = s.Writing&^WritingMode | m
		return true
	case pTextOrientation:
		w, ok := r.ident()
		if !ok || !r.done() {
			return false
		}
		var o uint8
		switch {
		case equalFold(w, "mixed"):
			o = OrientMixed
		case equalFold(w, "upright"):
			o = OrientUpright
		case equalFold(w, "sideways"), equalFold(w, "sideways-right"):
			o = OrientSideways
		default:
			return false
		}
		s.Writing = s.Writing&^TextOrientation | o
		return true
	case pMathStyle, pMathShift:
		w, ok := r.ident()
		if !ok || !r.done() {
			return false
		}
		bit := uint8(MathCompact)
		if p == pMathShift {
			bit = MathShiftCompact
		}
		switch {
		case equalFold(w, "normal"):
			s.Math &^= bit
		case equalFold(w, "compact"):
			s.Math |= bit
		default:
			return false
		}
		return true
	case pMathDepth:
		return a.mathDepth(&r)
	case pTextDecorationLine:
		d, ok := decoLine(&r)
		if !ok || !r.done() {
			return false
		}
		s.Deco = s.Deco&DecoStyles | d
		return true
	case pTextDecorationStyle:
		d, ok := decoStyle(&r)
		if !ok || !r.done() {
			return false
		}
		s.Deco = s.Deco&^DecoStyles | d
		return true
	case pTextDecorationColor:
		c, ok := a.borderColor(&r)
		if !ok || !r.done() {
			return false
		}
		a.ext().DecoColor = c
		a.noteExact(ExactDeco, false)
		return true
	case pTextDecoration:
		return a.textDecoration(&r)
	case pTextDecorationThickness:
		v, ok := a.decoThickness(&r)
		if !ok || !r.done() {
			return false
		}
		a.ext().DecoThick = v
		return true
	case pTextUnderlineOffset:
		if r.keyword("auto") {
			s.Underline, s.UnderlineOffset = 0, 0
			return r.done()
		}
		l := a.lengths(a.emSize())
		v, pct, ok := l.length(&r)
		if !ok || !r.done() {
			return false
		}
		s.Underline, s.UnderlineOffset = UnderlineLength, v
		if pct {
			s.Underline = UnderlinePct
		}
		return true
	case pTextIndent:
		v, ok := l.lengthPct(&r, false)
		if !ok || v.prog != nil || !r.done() {
			return false
		}
		s.TextIndent, s.IndentPct = v.px, v.pct
		return true
	case pWhiteSpace, pWhiteSpaceCollapse:
		return a.whiteSpace(p, &r)
	case pVerticalAlign:
		if w, ok := r.ident(); ok {
			v, ok := valign(w)
			if !ok || !r.done() {
				return false
			}
			s.VAlign, a.valign, a.valignPct = v, 0, 0
			return true
		}
		if v, ok := l.lengthPct(&r, false); ok && r.done() {
			s.VAlign, a.valign, a.valignPct = VBaseline, v.px, v.pct
			return true
		}
		return false
	case pListStyleType:
		t, ok := listStyleType(&r, a.cs)
		if !ok || !r.done() {
			return false
		}
		s.List = t
		return true
	case pListStylePosition:
		inside, ok := listPosition(&r)
		if !ok || !r.done() {
			return false
		}
		a.setFlag(ListInside, inside)
		return true
	case pListStyleImage:
		ref, ok := a.listImage(&r)
		if !ok || !r.done() {
			return false
		}
		s.ListImage = ref
		return true
	case pListStyle:
		return a.listStyle(&r)
	case pVisibility:
		w, ok := r.ident()
		if !ok || !r.done() {
			return false
		}
		switch {
		case equalFold(w, "visible"):
			s.Flags &^= Hidden
		case equalFold(w, "hidden"), equalFold(w, "collapse"):
			s.Flags |= Hidden
		default:
			return false
		}
		return true
	case pBoxSizing:
		switch {
		case r.keyword("border-box"):
			s.Flags |= BorderBox
		case r.keyword("content-box"):
			s.Flags &^= BorderBox
		default:
			return false
		}
		return r.done()
	case pBorderSpacing:
		v, pct, ok := l.length(&r)
		if !ok || pct || v < 0 {
			return false
		}
		v2 := v
		if !r.done() {
			var pct2 bool
			v2, pct2, ok = l.length(&r)
			if !ok || pct2 || v2 < 0 || !r.done() {
				return false
			}
		}
		s.Spacing = [2]float32{v, v2}
		return true
	case pMarginTop, pMarginRight, pMarginBottom, pMarginLeft:
		return a.margin(int(p-pMarginTop), &r) && r.done()
	case pPaddingTop, pPaddingRight, pPaddingBottom, pPaddingLeft:
		return a.padding(int(p-pPaddingTop), &r) && r.done()
	case pBorderTopWidth, pBorderRightWidth, pBorderBottomWidth, pBorderLeftWidth:
		v, ok := a.lineWidth(&r)
		if !ok || !r.done() {
			return false
		}
		s.Border[p-pBorderTopWidth] = v
		return true
	case pBorderTopStyle, pBorderRightStyle, pBorderBottomStyle, pBorderLeftStyle:
		bs, ok := borderStyle(&r)
		if !ok || !r.done() {
			return false
		}
		s.SideStyle[p-pBorderTopStyle] = bs
		return true
	case pBorderTopColor, pBorderRightColor, pBorderBottomColor, pBorderLeftColor:
		c, ok := a.borderColor(&r)
		if !ok || !r.done() {
			return false
		}
		s.BorderColor[p-pBorderTopColor] = c
		a.noteExact(ExactBorderTop+uint8(p-pBorderTopColor), false)
		return true
	case pMargin, pMarginBlock, pMarginInline:
		return a.boxSides(p, &r)
	case pPadding, pPaddingBlock, pPaddingInline:
		return a.boxSides(p, &r)
	case pScrollMargin, pScrollMarginBlock, pScrollMarginInline, pScrollPadding, pScrollPaddingBlock, pScrollPaddingInline:
		return a.boxSides(p, &r)
	case pBorderImage, pBorderImageSource, pBorderImageSlice, pBorderImageWidth, pBorderImageOutset, pBorderImageRepeat:
		return a.borderImage(p, &r)
	case pBackgroundPositionX, pBackgroundPositionY:
		x := a.ext()
		l := x.Bg(0)
		if !a.positionAxis(&r, int(p-pBackgroundPositionX), &l) {
			return false
		}
		x.BgPos, x.BgPosPct, x.BgLists[0] = l.Pos, l.PosPct, l.Lists[0]
		x.BgFlags = x.BgFlags&^bgPos | l.Flags&bgPos
		return true
	case pMaskPositionX, pMaskPositionY:
		return a.positionAxis(&r, int(p-pMaskPositionX), &a.ext().Mask)
	case pOverscrollBehaviorX, pOverscrollBehaviorY, pOverscrollBehavior:
		var v [2]uint8
		n := 0
		for ; n < 2 && !r.done(); n++ {
			switch {
			case r.keyword("auto"):
				v[n] = OverscrollAuto
			case r.keyword("contain"):
				v[n] = OverscrollContain
			case r.keyword("none"):
				v[n] = OverscrollNone
			default:
				return false
			}
		}
		if n == 0 || !r.done() || n == 2 && p != pOverscrollBehavior {
			return false
		}
		x := a.ext()
		switch p {
		case pOverscrollBehavior:
			x.Overscroll = [2]uint8{v[0], v[n-1]}
		default:
			x.Overscroll[p-pOverscrollBehaviorX] = v[0]
		}
		return true
	case pScrollMarginTop, pScrollMarginRight, pScrollMarginBottom, pScrollMarginLeft,
		pScrollPaddingTop, pScrollPaddingRight, pScrollPaddingBottom, pScrollPaddingLeft:
		return a.side(p, sideOf(p), &r) && r.done()
	case pBorderWidth, pBorderBlockWidth, pBorderInlineWidth:
		return a.boxSides(p, &r)
	case pBorderStyle, pBorderBlockStyle, pBorderInlineStyle:
		return a.boxSides(p, &r)
	case pBorderColor, pBorderBlockColor, pBorderInlineColor:
		return a.boxSides(p, &r)
	case pBorder, pBorderTop, pBorderRight, pBorderBottom, pBorderLeft, pBorderBlock, pBorderInline:
		return a.border(p, &r)
	case pBorderTopLeftRadius, pBorderTopRightRadius, pBorderBottomRightRadius, pBorderBottomLeftRadius:
		var v, pct [2]float32
		n := 0
		for ; n < 2 && !r.done(); n++ {
			x, xp, ok := a.radius(&r)
			if !ok {
				return false
			}
			v[n], pct[n] = x, xp
		}
		if !r.done() {
			return false
		}
		if n == 1 {
			v[1], pct[1] = v[0], pct[0]
		}
		x := a.ext()
		x.Radius[p-pBorderTopLeftRadius], x.RadiusPct[p-pBorderTopLeftRadius] = v, pct
		return true
	case pBorderRadius:
		return a.borderRadius(&r)
	case pOutlineColor, pOutlineStyle, pOutlineWidth, pOutline:
		return a.outline(p, &r)
	case pColumnRuleColor, pColumnRuleStyle, pColumnRuleWidth, pColumnRule:
		return a.columnRule(p, &r)
	case pColumnCount, pColumnWidth, pColumns:
		return a.columns(p, &r)
	case pColumnFill:
		switch {
		case r.keyword("auto"):
			a.ext().ColumnFillAuto = true
		case r.keyword("balance"), r.keyword("balance-all"):
			a.ext().ColumnFillAuto = false
		default:
			return false
		}
		return r.done()
	case pColumnSpan:
		switch {
		case r.keyword("all"):
			a.ext().ColumnSpanAll = true
		case r.keyword("none"):
			a.ext().ColumnSpanAll = false
		default:
			return false
		}
		return r.done()
	case pBreakBefore, pBreakAfter, pBreakInside, pPageBreakBefore, pPageBreakAfter, pPageBreakInside:
		return a.breakProp(p, &r)
	case pOrphans, pWidows:
		n, calc, ok := l.integer(&r)
		if !ok || n < 1 && !calc || !r.done() {
			return false
		}
		v := uint32(max(1, min(n, math.MaxInt16)))
		if p == pOrphans {
			a.ext().Orphans = v
		} else {
			a.ext().Widows = v
		}
		return true
	case pFill, pStroke:
		c, server, none, ok := a.paint(&l, &r)
		if !ok {
			return false
		}
		x := a.ext()
		if p == pFill {
			x.Paint.Fill, x.Paint.FillServer = c, server
			x.Paint.Flags &^= FillNone
			if none {
				x.Paint.Flags |= FillNone
			}
		} else {
			x.Paint.Stroke, x.Paint.StrokeServer = c, server
			x.Paint.Flags &^= StrokePainted
			if !none {
				x.Paint.Flags |= StrokePainted
			}
		}
		return true
	case pAccentColor:
		if r.keyword("auto") {
			if !r.done() {
				return false
			}
			x := a.ext()
			x.Paint.Accent, x.Paint.Current = 0, x.Paint.Current&^CurrentAccent
			return true
		}
		c, current, ok := l.color(&r)
		if !ok || !r.done() {
			return false
		}
		x := a.ext()
		x.Paint.Accent, x.Paint.Current = c|0xff000000, x.Paint.Current&^CurrentAccent
		if current {
			x.Paint.Current |= CurrentAccent
		}
		return true
	case pScrollbarColor:
		const cur = CurrentBarThumb | CurrentBarTrack
		if r.keyword("auto") {
			if !r.done() {
				return false
			}
			if a.x.Paint.BarSet {
				x := a.ext()
				x.Paint.BarThumb, x.Paint.BarTrack, x.Paint.BarSet, x.Paint.Current = 0, 0, false, x.Paint.Current&^cur
			}
			return true
		}
		var cs [2]uint32
		var current uint8
		for i := range cs {
			c, cc, ok := l.color(&r)
			if !ok {
				return false
			}
			cs[i] = c
			if cc {
				current |= CurrentBarThumb << i
			}
		}
		if !r.done() {
			return false
		}
		x := a.ext()
		x.Paint.BarThumb, x.Paint.BarTrack, x.Paint.BarSet = cs[0], cs[1], true
		x.Paint.Current = x.Paint.Current&^cur | current
		return true
	case pCaretColor:
		if r.keyword("auto") {
			if !r.done() {
				return false
			}
			a.ext().Paint.Caret, a.ext().Paint.CaretSet = 0, false
			a.putExact(ExactCaret, ExactColor{}, false)
			return true
		}
		c, current, ok := l.color(&r)
		if !ok || !r.done() {
			return false
		}
		a.ext().Paint.Caret, a.ext().Paint.CaretSet = c, !current
		a.noteExact(ExactCaret, false)
		return true
	case pAppearance:
		w, ok := r.ident()
		if !ok || !r.done() {
			return false
		}
		for _, k := range appearances {
			if equalFold(w, k) {
				a.ext().NoAppearance = k == "none"
				return true
			}
		}
		return false
	case pIsolation:
		isolate := r.keyword("isolate")
		if !isolate && !r.keyword("auto") || !r.done() {
			return false
		}
		a.ext().Isolate = isolate
		return true
	case pScrollBehavior:
		smooth := r.keyword("smooth")
		if !smooth && !r.keyword("auto") || !r.done() {
			return false
		}
		a.ext().SmoothScroll = smooth
		return true
	case pMixBlendMode:
		w, ok := r.ident()
		if !ok || !r.done() {
			return false
		}
		for i, k := range BlendModes {
			if equalFold(w, k) {
				a.ext().Blend = uint8(i)
				return true
			}
		}
		return false
	case pBackgroundBlendMode:
		var modes uint32
		n := 0
		for {
			w, ok := r.ident()
			if !ok {
				return false
			}
			k := -1
			for i, m := range BlendModes[:16] {
				if equalFold(w, m) {
					k = i
				}
			}
			if k < 0 {
				return false
			}
			if n < 8 {
				modes |= uint32(k) << (4 * n)
				n++
			}
			if r.done() {
				break
			}
			if !r.comma() {
				return false
			}
		}
		x := a.ext()
		x.BgBlend, x.BgBlendN = modes, uint8(n)
		if modes == 0 {
			x.BgBlendN = 0
		}
		return true
	case pTextOverflow:
		ellipsis := r.keyword("ellipsis")
		if !ellipsis && !r.keyword("clip") || !r.done() {
			return false
		}
		a.ext().Ellipsis = ellipsis
		return true
	case pLineClamp:
		n := 0.0
		if !r.keyword("none") {
			v, calc, ok := l.integer(&r)
			if !ok || v < 1 && !calc {
				return false
			}
			n = max(1, v)
		}
		if !r.done() {
			return false
		}
		a.ext().LineClamp = uint16(min(n, math.MaxUint16))
		return true
	case pBoxOrient:
		w, ok := r.ident()
		if !ok || !r.done() {
			return false
		}
		switch {
		case equalFold(w, "vertical"), equalFold(w, "block-axis"):
			a.ext().BoxVertical = true
		case equalFold(w, "horizontal"), equalFold(w, "inline-axis"):
			a.ext().BoxVertical = false
		default:
			return false
		}
		return true
	case pResize:
		w, ok := r.ident()
		if !ok || !r.done() {
			return false
		}
		for _, k := range [...]string{"none", "both", "horizontal", "vertical", "block", "inline"} {
			if equalFold(w, k) {
				a.ext().NoResize = k == "none"
				return true
			}
		}
		return false
	case pAnimation, pAnimationName, pAnimationDuration, pAnimationTimingFunction, pAnimationDelay,
		pAnimationIterationCount, pAnimationDirection, pAnimationFillMode, pAnimationPlayState:
		if a.nanims == len(a.anims) {
			copy(a.anims[:], a.anims[1:])
			a.nanims--
		}
		a.anims[a.nanims] = animDecl{prop: p, toks: tokens{mem, toks}}
		a.nanims++
		return true
	case pTransition, pTransitionProperty, pTransitionDuration, pTransitionTimingFunction, pTransitionDelay, pTransitionBehavior:
		if a.ntrans == len(a.trans) {
			copy(a.trans[:], a.trans[1:])
			a.ntrans--
		}
		a.trans[a.ntrans] = animDecl{prop: p, toks: tokens{mem, toks}}
		a.ntrans++
		return true
	case pContainerType:
		w, ok := r.ident()
		if !ok || !r.done() {
			return false
		}
		switch {
		case equalFold(w, "normal"):
			a.ext().Container = 0
		case equalFold(w, "inline-size"):
			a.ext().Container = ContainInlineSize
		case equalFold(w, "size"):
			a.ext().Container = ContainSize
		default:
			return false
		}
		return true
	case pContainerName:
		names, text, ok := a.containerNames(&r)
		if !ok || !r.done() {
			return false
		}
		a.ext().ContainerNames, a.ext().ContainerText = names, text
		return true
	case pContainer:
		names, text, ok := a.containerNames(&r)
		if !ok {
			return false
		}
		typ := uint8(0)
		if t := r.peek(); t != nil && t.Kind == css.Delim && t.Ref == '/' {
			r.i++
			w, ok := r.ident()
			switch {
			case !ok:
				return false
			case equalFold(w, "normal"):
			case equalFold(w, "inline-size"):
				typ = ContainInlineSize
			case equalFold(w, "size"):
				typ = ContainSize
			default:
				return false
			}
		}
		if !r.done() {
			return false
		}
		a.ext().ContainerNames, a.ext().ContainerText, a.ext().Container = names, text, typ
		return true
	case pContain:
		var size, kinds uint8
		for i := 0; !r.done(); i++ {
			w, ok := r.ident()
			if !ok {
				return false
			}
			var bit uint8
			switch {
			case equalFold(w, "none"), equalFold(w, "strict"), equalFold(w, "content"):
				if i > 0 || !r.done() {
					return false
				}
				if !equalFold(w, "none") {
					kinds = ContainLayout | ContainStyle | ContainPaint
				}
				if equalFold(w, "strict") {
					size = ContainSize
				}
			case equalFold(w, "size"), equalFold(w, "inline-size"):
				if size != 0 {
					return false
				}
				size = ContainSize
				if equalFold(w, "inline-size") {
					size = ContainInlineSize
				}
			case equalFold(w, "layout"):
				bit = ContainLayout
			case equalFold(w, "style"):
				bit = ContainStyle
			case equalFold(w, "paint"):
				bit = ContainPaint
			default:
				return false
			}
			if kinds&bit != 0 {
				return false
			}
			kinds |= bit
		}
		a.ext().Contain, a.ext().Contains = size, kinds
		return true
	case pContainIntrinsicWidth, pContainIntrinsicHeight:
		v, auto, ok := l.intrinsicSize(&r)
		if !ok || !r.done() {
			return false
		}
		i := p - pContainIntrinsicWidth
		x := a.ext()
		x.Intrinsic[i] = v
		x.IntrinsicAuto = x.IntrinsicAuto&^(1<<i) | auto<<i
		return true
	case pContainIntrinsicSize:
		w, wa, ok := l.intrinsicSize(&r)
		if !ok {
			return false
		}
		h, ha := w, wa
		if !r.done() {
			if h, ha, ok = l.intrinsicSize(&r); !ok || !r.done() {
				return false
			}
		}
		a.ext().Intrinsic, a.ext().IntrinsicAuto = [2]float32{w, h}, wa|ha<<1
		return true
	case pContentVisibility:
		w, ok := r.ident()
		if !ok || !r.done() {
			return false
		}
		switch {
		case equalFold(w, "visible"):
			a.ext().ContentVis = 0
		case equalFold(w, "auto"):
			a.ext().ContentVis = CVAuto
		case equalFold(w, "hidden"):
			a.ext().ContentVis = CVHidden
		default:
			return false
		}
		return true
	case pStopColor, pFloodColor, pLightingColor:
		c, current, ok := l.color(&r)
		if !ok || !r.done() {
			return false
		}
		if current {
			c = a.currentColor()
		}
		switch p {
		case pFloodColor:
			a.ext().Paint.FloodColor = c
		case pLightingColor:
			a.ext().Paint.LightingColor = c
		default:
			a.ext().Paint.StopColor = c
		}
		a.noteExact(exactProp(p), current)
		return true
	case pColorInterpFilters:
		w, ok := r.ident()
		if !ok || !r.done() {
			return false
		}
		x := a.ext()
		switch {
		case equalFold(w, "linearrgb"):
			x.Paint.Flags &^= FilterSRGB
		case equalFold(w, "srgb"), equalFold(w, "auto"):
			x.Paint.Flags |= FilterSRGB
		default:
			return false
		}
		return true
	case pClipPath:
		if r.keyword("none") {
			x := a.ext()
			x.Paint.ClipPath, x.Paint.ClipShape = 0, 0
			return r.done()
		}
		if t := r.peek(); t != nil && t.Kind != css.URL && !(t.Kind == css.Function && equalFold(r.text(t), "url")) {
			ref, ok := a.clipShape(&r)
			if !ok {
				return false
			}
			x := a.ext()
			x.Paint.ClipPath, x.Paint.ClipShape = 0, ref
			return true
		}
		ref, ok := a.urlRef(&r)
		if !ok || !r.done() {
			return false
		}
		x := a.ext()
		x.Paint.ClipPath, x.Paint.ClipShape = ref, 0
		return true
	case pMask:
		return a.mask(&r)
	case pMaskImage:
		return a.maskImage(&r)
	case pMaskPosition, pMaskSize, pMaskRepeat, pMaskOrigin, pMaskClip:
		return a.maskList(p, &r)
	case pMaskMode, pMaskComposite:
		bits := uint32(MaskLuminance | MaskModeAlpha)
		if p == pMaskComposite {
			bits = maskComposite
		}
		var vals [8]uint32
		n := 0
		for {
			var l bgLayer
			if !maskKeyword(p, &r, &l) {
				return false
			}
			if n < len(vals) {
				vals[n] = l.flags & bits
				n++
			}
			if r.done() {
				break
			}
			if !r.comma() {
				return false
			}
		}
		a.maskItemFlags(&a.ext().Mask, bits, vals[:n])
		return true
	case pMarkerStart, pMarkerMid, pMarkerEnd, pMarker:
		var ref pagemem.Ref
		if !r.keyword("none") {
			var ok bool
			if ref, ok = a.urlRef(&r); !ok {
				return false
			}
		}
		if !r.done() {
			return false
		}
		x := a.ext()
		switch p {
		case pMarker:
			x.Paint.Markers = [3]pagemem.Ref{ref, ref, ref}
		default:
			x.Paint.Markers[p-pMarkerStart] = ref
		}
		return true
	case pMaskType:
		w, ok := r.ident()
		if !ok || !r.done() {
			return false
		}
		x := a.ext()
		switch {
		case equalFold(w, "alpha"):
			x.Paint.Flags |= MaskAlpha
		case equalFold(w, "luminance"):
			x.Paint.Flags &^= MaskAlpha
		default:
			return false
		}
		return true
	case pVectorEffect:
		w, ok := r.ident()
		if !ok || !r.done() {
			return false
		}
		x := a.ext()
		switch {
		case equalFold(w, "non-scaling-stroke"):
			x.Paint.Flags |= NonScalingStroke
		case equalFold(w, "none"):
			x.Paint.Flags &^= NonScalingStroke
		default:
			return false
		}
		return true
	case pDominantBaseline, pAlignmentBaseline:
		w, ok := r.ident()
		if !ok || !r.done() {
			return false
		}
		names := [...]string{"auto", "alphabetic", "ideographic", "middle", "central", "mathematical", "hanging",
			"text-before-edge", "text-after-edge", "baseline"}
		for i, k := range names {
			if equalFold(w, k) || p == pAlignmentBaseline && (i == BaselineTextBeforeEdge && equalFold(w, "before-edge") ||
				i == BaselineTextAfterEdge && equalFold(w, "after-edge")) {
				if p == pDominantBaseline && i == BaselineBaseline {
					return false
				}
				x := a.ext()
				if p == pDominantBaseline {
					x.Paint.Dominant = uint8(i)
				} else {
					x.Paint.Alignment = uint8(i)
				}
				return true
			}
		}
		return false
	case pStopOpacity, pFloodOpacity:
		t := r.peek()
		var v float64
		if t.Kind == css.Percentage {
			r.i++
			v = t.Num / 100
		} else {
			n, ok := l.number(&r)
			if !ok {
				return false
			}
			v = n
		}
		if !r.done() {
			return false
		}
		if p == pFloodOpacity {
			a.ext().Paint.FloodOpacity = float32(max(0, min(1, v)))
		} else {
			a.ext().Paint.StopOpacity = float32(max(0, min(1, v)))
		}
		return true
	case pStrokeWidth:
		var v float32
		if t := r.peek(); t.Kind == css.Number {
			r.i++
			v = float32(t.Num)
		} else {
			px, pct, ok := l.length(&r)
			if !ok || pct {
				return false
			}
			v = px
		}
		if v < 0 || !r.done() {
			return false
		}
		a.ext().Paint.StrokeWidth = v
		return true
	case pFillOpacity, pStrokeOpacity:
		t := r.peek()
		var v float64
		if t.Kind == css.Percentage {
			r.i++
			v = t.Num / 100
		} else {
			n, ok := l.number(&r)
			if !ok {
				return false
			}
			v = n
		}
		if !r.done() {
			return false
		}
		if p == pFillOpacity {
			a.ext().Paint.FillOpacity = float32(max(0, min(1, v)))
		} else {
			a.ext().Paint.StrokeOpacity = float32(max(0, min(1, v)))
		}
		return true
	case pFillRule, pStrokeLinecap, pStrokeLinejoin, pTextAnchor, pClipRule:
		w, ok := r.ident()
		if !ok || !r.done() {
			return false
		}
		var f, mask uint32
		switch p {
		case pFillRule, pClipRule:
			mask = EvenOdd
			if p == pClipRule {
				mask = ClipEvenOdd
			}
			switch {
			case equalFold(w, "evenodd"):
				f = mask
			case !equalFold(w, "nonzero"):
				return false
			}
		case pStrokeLinecap:
			mask = CapMask
			switch {
			case equalFold(w, "round"):
				f = CapRound
			case equalFold(w, "square"):
				f = CapSquare
			case !equalFold(w, "butt"):
				return false
			}
		case pTextAnchor:
			mask = AnchorMask
			switch {
			case equalFold(w, "middle"):
				f = AnchorMiddle
			case equalFold(w, "end"):
				f = AnchorEnd
			case !equalFold(w, "start"):
				return false
			}
		default:
			mask = JoinMask
			switch {
			case equalFold(w, "round"):
				f = JoinRound
			case equalFold(w, "bevel"):
				f = JoinBevel
			case !equalFold(w, "miter"):
				return false
			}
		}
		x := a.ext()
		x.Paint.Flags = x.Paint.Flags&^mask | f
		return true
	case pStrokeDasharray:
		return a.dashes(&l, &r)
	case pStrokeDashoffset:
		var v float32
		if t := r.peek(); t.Kind == css.Number {
			r.i++
			v = float32(t.Num)
		} else {
			px, pct, ok := l.length(&r)
			if !ok || pct {
				return false
			}
			v = px
		}
		if !r.done() {
			return false
		}
		a.ext().Paint.DashOffset = clampF(float64(v))
		return true
	case pStrokeMiterlimit:
		v, ok := l.number(&r)
		if !ok || v < 1 || !r.done() {
			return false
		}
		a.ext().Paint.MiterLimit = float32(min(v, 1e9))
		return true
	case pOutlineOffset:
		v, pct, ok := l.length(&r)
		if !ok || pct || !r.done() {
			return false
		}
		a.ext().OutlineOffset = v
		return true
	case pBoxShadow:
		return a.boxShadow(&r)
	case pTransform:
		return a.transform(&r)
	case pTranslate:
		return a.translate(&r)
	case pRotate:
		return a.rotate(&r)
	case pScale:
		return a.scale(&r)
	case pTransformOrigin:
		return a.transformOrigin(&r)
	case pPerspectiveOrigin:
		px, pct, _, pcts, ok := a.origin(&r, 2)
		if ok {
			x := a.ext()
			x.PerspOrigin, x.PerspOriginPct = px, pct
			x.OriginPcts = x.OriginPcts&^12 | pcts<<2
		}
		return ok
	case pPerspective:
		if r.keyword("none") {
			a.ext().Persp = 0
			return r.done()
		}
		l := a.lengths(a.emSize())
		v, p, ok := l.length(&r)
		if !ok || p || v < 0 || !r.done() {
			return false
		}
		a.ext().Persp = clampF(float64(max(v, 1)))
		return true
	case pWillChange:
		// It names properties Chrome knows, scroll-position or contents.
		v := uint8(0)
		var text []byte
		for i := 0; ; i++ {
			w, ok := r.ident()
			if !ok {
				return false
			}
			name := strings.ToLower(string(w))
			switch name {
			case "auto":
				if i > 0 || !r.done() {
					return false
				}
			case "will-change", "all", "initial", "inherit", "unset", "revert", "revert-layer", "default", "none":
				return false
			case "scroll-position", "contents":
			case "opacity":
				v |= WillComposite
			case "transform", "translate", "rotate", "scale":
				v |= WillComposite | WillTransform
			default:
				if !chromeProperty(name) {
					return false
				}
			}
			if name != "auto" {
				if len(text) > 0 {
					text = append(text, ", "...)
				}
				text = append(text, name...)
			}
			if r.done() {
				break
			}
			if !r.comma() {
				return false
			}
		}
		if v != 0 || a.x.Will != 0 {
			a.ext().Will = v
		}
		if len(text) > 0 || a.x.WillText != 0 {
			a.ext().WillText = a.text(text)
		}
		return true
	case pTransformBox:
		w, ok := r.ident()
		if !ok || !r.done() {
			return false
		}
		for i, name := range TransformBoxes {
			if equalFold(w, name) {
				x := a.ext()
				x.Space = x.Space&^TransformBoxMask | uint8(i)<<TransformBoxShift
				return true
			}
		}
		return false
	case pBackfaceVisibility, pTransformStyle:
		bit, on, off := uint8(BackfaceHidden), "hidden", "visible"
		if p == pTransformStyle {
			bit, on, off = Preserve3D, "preserve-3d", "flat"
		}
		set := r.keyword(on)
		if !set && !r.keyword(off) || !r.done() {
			return false
		}
		x := a.ext()
		x.Space &^= bit
		if set {
			x.Space |= bit
		}
		return true
	case pFilter:
		return a.filter(&r, false)
	case pBackdropFilter:
		return a.filter(&r, true)
	case pTextShadow:
		ref, ok := a.shadows(&r, true)
		if ok {
			s.TextShadow = ref
		}
		return ok
	case pWidth, pHeight, pMinWidth, pMaxWidth, pMinHeight, pMaxHeight:
		return a.size(p, &r) && r.done()
	case pFloat:
		w, ok := r.ident()
		if !ok || !r.done() {
			return false
		}
		switch {
		case equalFold(w, "none"):
			s.Float = FloatNone
		case equalFold(w, "left"), equalFold(w, "inline-start") && !a.rtl, equalFold(w, "inline-end") && a.rtl:
			s.Float = FloatLeft
		case equalFold(w, "right"), equalFold(w, "inline-end"), equalFold(w, "inline-start"):
			s.Float = FloatRight
		default:
			return false
		}
		return true
	case pClear:
		w, ok := r.ident()
		if !ok || !r.done() {
			return false
		}
		switch {
		case equalFold(w, "none"):
			s.Clear = ClearNone
		case equalFold(w, "left"), equalFold(w, "inline-start") && !a.rtl, equalFold(w, "inline-end") && a.rtl:
			s.Clear = ClearLeft
		case equalFold(w, "right"), equalFold(w, "inline-end"), equalFold(w, "inline-start"):
			s.Clear = ClearRight
		case equalFold(w, "both"):
			s.Clear = ClearBoth
		default:
			return false
		}
		return true
	case pPosition:
		w, ok := r.ident()
		if !ok || !r.done() {
			return false
		}
		switch {
		case equalFold(w, "static"):
			s.Position = PosStatic
		case equalFold(w, "relative"):
			s.Position = PosRelative
		case equalFold(w, "absolute"):
			s.Position = PosAbsolute
		case equalFold(w, "fixed"):
			s.Position = PosFixed
		case equalFold(w, "sticky"), equalFold(w, "-webkit-sticky"):
			s.Position = PosSticky
		default:
			return false
		}
		return true
	case pTop, pRight, pBottom, pLeft:
		return a.inset(int(p-pTop), &r) && r.done()
	case pInset, pInsetBlock, pInsetInline:
		return a.boxSides(p, &r)
	case pClip:
		if r.keyword("auto") {
			s.Flags &^= ClipRect
			return r.done()
		}
		name, args, ok := r.function()
		if !ok || !equalFold(name, "rect") || !r.done() {
			return false
		}
		var c [4]float32
		commas := false
		for i := range c {
			if i > 0 {
				if args.comma() {
					commas = true
				} else if commas {
					return false
				}
			}
			if args.keyword("auto") {
				c[i] = ClipAuto
				continue
			}
			v, pct, ok := l.length(&args)
			if !ok || pct {
				return false
			}
			c[i] = v
		}
		if !args.done() {
			return false
		}
		a.ext().Clip = c
		s.Flags |= ClipRect
		return true
	case pZIndex:
		if r.keyword("auto") {
			s.Flags |= ZAuto
			s.ZIndex = 0
			return r.done()
		}
		v, _, ok := l.integer(&r)
		if !ok || !r.done() {
			return false
		}
		s.ZIndex = int32(max(-1<<31, min(v, 1<<31-1)))
		s.Flags &^= ZAuto
		return true
	case pOpacity:
		t := r.peek()
		var v float64
		switch t.Kind {
		case css.Percentage:
			r.i++
			v = t.Num / 100
		default:
			n, ok := l.number(&r)
			if !ok {
				return false
			}
			v = n
		}
		if !r.done() {
			return false
		}
		s.Opacity = float32(max(0, min(1, v)))
		return true
	case pZoom:
		// Blink takes a zoom of 0 for normal.
		var v float64
		if t := r.peek(); t.Kind == css.Percentage {
			r.i++
			v = t.Num / 100
		} else if !r.keyword("normal") {
			n, ok := l.number(&r)
			if !ok {
				return false
			}
			v = n
		}
		if v < 0 || !r.done() {
			return false
		}
		a.ext().Zoom = float32(v)
		return true
	case pLetterSpacing, pWordSpacing:
		var v float32
		if !r.keyword("normal") {
			px, pct, ok := l.length(&r)
			if !ok || pct {
				return false
			}
			v = px
		}
		if !r.done() {
			return false
		}
		if p == pLetterSpacing {
			s.LetterSpacing = v
		} else {
			s.WordSpacing = v
		}
		return true
	case pTextTransform:
		w, ok := r.ident()
		if !ok || !r.done() {
			return false
		}
		switch {
		case equalFold(w, "none"), equalFold(w, "full-width"), equalFold(w, "full-size-kana"):
			s.TextTransform = TransformNone
		case equalFold(w, "uppercase"):
			s.TextTransform = TransformUppercase
		case equalFold(w, "lowercase"):
			s.TextTransform = TransformLowercase
		case equalFold(w, "capitalize"):
			s.TextTransform = TransformCapitalize
		case equalFold(w, "math-auto"):
			s.TextTransform = TransformMathAuto
		default:
			return false
		}
		return true
	case pOverflowX, pOverflowY, pOverflow:
		x, ok := overflow(&r)
		if !ok {
			return false
		}
		y := x
		if p == pOverflow && !r.done() {
			if y, ok = overflow(&r); !ok {
				return false
			}
		}
		if !r.done() {
			return false
		}
		switch p {
		case pOverflowX:
			s.Overflow = s.Overflow&0xf0 | x
		case pOverflowY:
			s.Overflow = s.Overflow&0x0f | x<<4
		default:
			s.Overflow = x | y<<4
		}
		return true
	case pBackground:
		return a.background(&r)
	case pBackgroundImage:
		ref, ok := a.imageLayers(&r)
		if ok {
			s.BgImage = ref
		}
		return ok
	case pBackgroundPosition, pBackgroundSize, pBackgroundRepeat, pBackgroundAttachment, pBackgroundOrigin, pBackgroundClip:
		var ls [8]bgLayer
		n, ok := a.bgList(p, &r, &ls)
		if !ok {
			return false
		}
		l, ex := &ls[0], a.ext()
		switch p {
		case pBackgroundPosition:
			ex.BgPos, ex.BgPosPct = l.pos, l.pct
			ex.BgFlags = ex.BgFlags&^bgPos | l.flags&bgPos
			ex.BgLists[0] = a.bgItems(ls[:n])
		case pBackgroundSize:
			ex.BgSize, ex.BgSizePct = l.size, l.sizePct
			ex.BgFlags = ex.BgFlags&^bgSize | l.flags&bgSize
			ex.BgLists[1] = a.bgItems(ls[:n])
		case pBackgroundRepeat:
			ex.BgFlags = ex.BgFlags&^bgRepeat | l.flags&bgRepeat
			ex.BgLists[2] = a.bgItems(ls[:n])
		case pBackgroundAttachment:
			ex.BgFlags = ex.BgFlags&^bgAttach | l.flags&bgAttach
			ex.BgLists[3] = a.bgItems(ls[:n])
		case pBackgroundOrigin:
			ex.BgFlags = ex.BgFlags&^bgOrigin | l.flags&bgOrigin
		case pBackgroundClip:
			ex.BgFlags = ex.BgFlags&^bgClip | l.flags&bgClip
		}
		return true
	case pBorderCollapse:
		w, ok := r.ident()
		if !ok || !r.done() {
			return false
		}
		switch {
		case equalFold(w, "collapse"):
			s.Flags |= Collapse
		case equalFold(w, "separate"):
			s.Flags &^= Collapse
		default:
			return false
		}
		return true
	case pCaptionSide:
		w, ok := r.ident()
		if !ok || !r.done() {
			return false
		}
		switch {
		case equalFold(w, "bottom"), equalFold(w, "block-end"):
			s.Flags |= CaptionBottom
		case equalFold(w, "top"), equalFold(w, "block-start"):
			s.Flags &^= CaptionBottom
		default:
			return false
		}
		return true
	case pFontStretch:
		v, ok := fontStretch(&l, &r)
		if !ok || !r.done() {
			return false
		}
		a.setStretch(v)
		return true
	case pFontVariationSettings:
		return a.variationSettings(&l, &r)
	case pFontPalette:
		return a.fontPalette(&l, &r)
	case pCursor:
		// The keyword after the images, which are not shown.
		from := r.i
		if !lenient(&r) {
			return false
		}
		var last []byte
		for i := from; i < r.i; i++ {
			if t := &r.t[i]; t.Kind == css.Ident {
				last = r.text(t)
			}
		}
		for i, c := range Cursors {
			if equalFold(last, c) {
				a.ext().Paint.Cursor = uint8(i)
			}
		}
		return true
	case pPointerEvents:
		w, ok := r.ident()
		if !ok || !r.done() {
			return false
		}
		k := -1
		for i, name := range PointerEvents {
			if equalFold(w, name) {
				k = i
			}
		}
		if k < 0 {
			return false
		}
		x := a.ext()
		x.Paint.Flags = x.Paint.Flags&^(PointerNone|PointerMask) | uint32(k)<<PointerShift
		if k == 1 {
			x.Paint.Flags |= PointerNone
		}
		return true
	case pUserSelect:
		w, ok := r.ident()
		if !ok || !r.done() {
			return false
		}
		var f uint32
		switch {
		case equalFold(w, "text"):
			f = UserSelectText
		case equalFold(w, "none"):
			f = UserSelectNone
		case equalFold(w, "all"):
			f = UserSelectAll
		case !equalFold(w, "auto"):
			return false
		}
		x := a.ext()
		x.Paint.Flags = x.Paint.Flags&^UserSelectMask | f
		return true
	case pInteractivity:
		w, ok := r.ident()
		if !ok || !r.done() {
			return false
		}
		switch {
		case equalFold(w, "inert"):
			a.ext().Paint.Flags |= InteractivityInert
		case equalFold(w, "auto"):
			a.ext().Paint.Flags &^= InteractivityInert
		default:
			return false
		}
		return true
	case pFont:
		return a.font(&r)
	case pFlexDirection, pFlexWrap, pFlexFlow:
		return a.flexFlow(p, &r)
	case pTextWrapMode, pTextWrapStyle, pTextWrap:
		return a.textWrap(p, &r)
	case pOverflowWrap, pWordBreak:
		w, ok := r.ident()
		if !ok || !r.done() {
			return false
		}
		names := []string{"normal", "break-word", "anywhere"}
		if p == pWordBreak {
			names = []string{"normal", "break-all", "keep-all", "break-word", "auto-phrase"}
		}
		for i, k := range names {
			if equalFold(w, k) {
				if p == pWordBreak {
					s.WordBreak = uint8(i)
				} else {
					s.OverflowWrap = uint8(i)
				}
				return true
			}
		}
		return false
	case pFlexGrow, pFlexShrink:
		fn := r.peek() != nil && r.peek().Kind == css.Function
		v, ok := l.number(&r)
		if !ok || v < 0 && !fn || !r.done() {
			return false
		}
		v = max(v, 0)
		if p == pFlexGrow {
			a.ext().Grow = clampF(v)
		} else {
			a.ext().Shrink = clampF(v)
		}
		return true
	case pFlexBasis:
		v, pct, kept, ok := a.flexBasis(&r)
		if !ok || !r.done() {
			return false
		}
		a.ext().Basis = v
		s.Flex = s.Flex&^FlexPctBasis | flexBit(FlexPctBasis, pct)
		a.calc(SlotBasis, kept)
		return true
	case pFlex:
		return a.flex(&r)
	case pAspectRatio:
		return a.aspectRatio(&r)
	case pScrollbarWidth:
		for i, k := range []string{"auto", "thin", "none"} {
			if r.keyword(k) && r.done() {
				s.Bars = uint8(i)
				return true
			}
		}
		return false
	case pTableLayout:
		fixed := r.keyword("fixed")
		if !fixed && !r.keyword("auto") || !r.done() {
			return false
		}
		a.ext().TableFixed = fixed
		return true
	case pObjectFit:
		for i, k := range []string{"fill", "contain", "cover", "none", "scale-down"} {
			if r.keyword(k) {
				if !r.done() {
					return false
				}
				a.ext().Fit = uint8(i) // FitFill and on, in order
				return true
			}
		}
		return false
	case pObjectPosition:
		var l bgLayer
		if !a.bgPosition(&r, &l, false) || !r.done() {
			return false
		}
		x := a.ext()
		x.FitPos, x.FitPosPct, x.FitPosSet, x.FitPosFlags = l.pos, l.pct, true, l.flags&bgPos
		return true
	case pOrder:
		v, _, ok := l.integer(&r)
		if !ok || !r.done() {
			return false
		}
		a.ext().Order = int32(max(-1<<31, min(v, 1<<31-1)))
		return true
	case pJustifyContent, pAlignItems, pAlignSelf, pAlignContent, pJustifyItems, pJustifySelf:
		v, ok := boxAlign(p, &r)
		if !ok || !r.done() {
			return false
		}
		a.setAlign(p, v)
		return true
	case pPlaceItems, pPlaceSelf, pPlaceContent:
		ap, jp := pAlignItems, pJustifyItems
		switch p {
		case pPlaceSelf:
			ap, jp = pAlignSelf, pJustifySelf
		case pPlaceContent:
			ap, jp = pAlignContent, pJustifyContent
		}
		save := r.i
		av, ok := boxAlign(ap, &r)
		if !ok {
			return false
		}
		jv := av
		if !r.done() {
			if jv, ok = boxAlign(jp, &r); !ok || !r.done() {
				return false
			}
		} else {
			// One value sets both, read again as the justify property.
			r.i = save
			if jv, ok = boxAlign(jp, &r); !ok {
				return false
			}
		}
		a.setAlign(ap, av)
		a.setAlign(jp, jv)
		return true
	case pGridTemplateColumns, pGridTemplateRows:
		ref, ok := a.gridTemplate(&r)
		if !ok {
			return false
		}
		a.ext().GridTemplate[p-pGridTemplateColumns] = ref
		return true
	case pGridAutoColumns, pGridAutoRows:
		ref, ok := a.gridAutoTracks(&r)
		if !ok {
			return false
		}
		a.ext().GridAuto[p-pGridAutoColumns] = ref
		return true
	case pGridTemplateAreas:
		ref, ok := a.gridAreaStrings(&r)
		if !ok {
			return false
		}
		a.ext().GridAreas = ref
		return true
	case pGridAutoFlow:
		flow, ok := gridAutoFlow(&r)
		if !ok {
			return false
		}
		a.ext().GridFlow = flow
		return true
	case pGridColumnStart, pGridColumnEnd, pGridRowStart, pGridRowEnd:
		g, ok := a.gridLine(&r)
		if !ok || !r.done() {
			return false
		}
		a.ext().GridPlace[p-pGridColumnStart] = g
		return true
	case pGridColumn, pGridRow, pGridArea:
		var lines [4]GridLine
		n := 2
		if p == pGridArea {
			n = 4
		}
		if !a.gridPlacement(&r, lines[:n]) {
			return false
		}
		x := a.ext()
		switch p {
		case pGridColumn:
			x.GridPlace[0], x.GridPlace[1] = lines[0], lines[1]
		case pGridRow:
			x.GridPlace[2], x.GridPlace[3] = lines[0], lines[1]
		default:
			x.GridPlace = [4]GridLine{lines[1], lines[3], lines[0], lines[2]}
		}
		return true
	case pGridTemplate, pGrid:
		t := *a.x
		var ok bool
		if p == pGrid {
			ok = a.gridShorthand(&r, &t)
		} else {
			ok = a.gridTemplateShorthand(&r, &t)
		}
		if !ok {
			return false
		}
		*a.ext() = t
		return true
	case pRowGap, pColumnGap, pGap:
		row, rowPct, rowSet, ok := a.gap(&r)
		if !ok {
			return false
		}
		col, colPct, colSet := row, rowPct, rowSet
		if p == pGap && !r.done() {
			if col, colPct, colSet, ok = a.gap(&r); !ok {
				return false
			}
		}
		if !r.done() {
			return false
		}
		if p != pColumnGap {
			a.ext().GapSet[1] = rowSet
			a.ext().RowGap = row
			s.Flex = s.Flex&^FlexPctRowGap | flexBit(FlexPctRowGap, rowPct)
		}
		if p != pRowGap {
			a.ext().GapSet[0] = colSet
			a.ext().ColumnGap = col
			s.Flex = s.Flex&^FlexPctColumnGap | flexBit(FlexPctColumnGap, colPct)
		}
		return true
	case pContent:
		if !validContent(&r) {
			return false
		}
		a.content = tokens{mem, toks}
		return true
	case pQuotes:
		if !validQuotes(&r) {
			return false
		}
		a.quotes = tokens{mem, toks}
		return true
	case pCounterReset, pCounterIncrement, pCounterSet:
		if !validCounters(&r, &l) {
			return false
		}
		switch p {
		case pCounterReset:
			a.counterReset = tokens{mem, toks}
		case pCounterIncrement:
			a.counterIncrement = tokens{mem, toks}
		default:
			a.counterSet = tokens{mem, toks}
		}
		return true
	}
	return false
}

// calc keeps px plus pct percent in Ext.Calc slot if the value has a
// percentage, else clears the slot.
func (a *applier) calc(slot int, v lenPct) {
	bit := uint32(1) << slot
	if slot <= SlotMaxHeight && a.x.SizeFn[slot] != 0 {
		a.ext().SizeFn[slot] = 0
	}
	if slot == SlotHeight && a.x.FitHeight {
		a.ext().FitHeight = false
	}
	if slot <= SlotMaxHeight && a.x.SizeKw[slot] != 0 {
		a.ext().SizeKw[slot] = 0
	}
	if !v.has {
		if a.x.CalcSet&bit != 0 {
			x := a.ext()
			x.CalcSet &^= bit
			x.Calc[slot] = [2]float32{}
			x.Prog[slot] = 0
		}
		return
	}
	x := a.ext()
	x.CalcSet |= bit
	x.Calc[slot] = [2]float32{v.px, v.pct}
	x.Prog[slot] = 0
	if v.prog != nil && a.arena != nil {
		x.Calc[slot] = [2]float32{}
		x.Prog[slot] = a.internProg(v.prog)
	}
}

func (a *applier) setFlag(f uint32, on bool) {
	if on {
		a.s.Flags |= f
	} else {
		a.s.Flags &^= f
	}
}

// lenient accepts any value made of ordinary component values: for
// properties that are parsed but not rendered.
func lenient(r *reader) bool {
	for !r.done() {
		switch t := r.peek(); t.Kind {
		case css.BadString, css.BadURL, css.LBrace, css.RBrace, css.Semicolon:
			return false
		case css.Function, css.LParen, css.LBracket:
			r.i = matching(r.t, r.i) + 1
		default:
			r.i++
		}
	}
	return true
}

var displayKeywords = map[string]Display{
	"none": DisplayNone, "block": DisplayBlock, "inline": DisplayInline,
	"inline-block": DisplayInlineBlock, "list-item": DisplayListItem, "table": DisplayTable,
	"inline-table": DisplayInlineTable, "table-row-group": DisplayRowGroup,
	"table-header-group": DisplayHeaderGroup, "table-footer-group": DisplayFooterGroup,
	"table-row": DisplayRow, "table-cell": DisplayCell, "table-column": DisplayColumn,
	"table-column-group": DisplayColumnGroup, "table-caption": DisplayCaption,
	"contents": DisplayContents, "ruby": DisplayInline, "ruby-text": DisplayInline,
	"ruby-base": DisplayInline, "ruby-base-container": DisplayInline,
	"ruby-text-container": DisplayInline, "run-in": DisplayBlock,
}

func (a *applier) display(r *reader) bool {
	w, ok := r.ident()
	if !ok {
		return false
	}
	var lb [24]byte
	if len(w) > len(lb) {
		return false
	}
	k := string(lowerBytes(lb[:], w))
	d, bfc, flex, grid, mth, wbox := DisplayInline, false, false, false, false, false
	switch k {
	case "math":
		d, mth = DisplayInlineBlock, true
	case "flex", "-webkit-flex":
		d, bfc, flex = DisplayBlock, true, true
	case "inline-flex", "-webkit-inline-flex":
		d, flex = DisplayInlineBlock, true
	case "grid":
		d, bfc, flex, grid = DisplayBlock, true, true, true
	case "inline-grid":
		d, flex, grid = DisplayInlineBlock, true, true
	case "flow-root", "-ms-flexbox":
		d, bfc = DisplayBlock, true
	case "-webkit-box":
		d, bfc, wbox = DisplayBlock, true, true
	case "-webkit-inline-box":
		d, wbox = DisplayInlineBlock, true
	default:
		v, ok := displayKeywords[k]
		if !ok && k != "inline" && k != "flow" {
			return false
		}
		d = v
	}
	// Multi-keyword forms: an outer display type, an inner one and
	// list-item, in any order.
	if !r.done() {
		var outer, inner []byte
		item := false
		kws := [3][]byte{w}
		n := 1
		for !r.done() {
			k, ok := r.ident()
			if !ok || n == len(kws) {
				return false
			}
			kws[n] = k
			n++
		}
		for _, k := range kws[:n] {
			switch {
			case equalFold(k, "block"), equalFold(k, "inline"):
				if outer != nil {
					return false
				}
				outer = k
			case equalFold(k, "flow"), equalFold(k, "flow-root"), equalFold(k, "flex"),
				equalFold(k, "grid"), equalFold(k, "table"), equalFold(k, "math"):
				if inner != nil {
					return false
				}
				inner = k
			case equalFold(k, "list-item"):
				if item {
					return false
				}
				item = true
			default:
				return false
			}
		}
		block := outer == nil || equalFold(outer, "block")
		grid = inner != nil && equalFold(inner, "grid")
		flex = inner != nil && equalFold(inner, "flex") || grid
		mth = inner != nil && equalFold(inner, "math")
		switch {
		case item:
			if inner != nil && !equalFold(inner, "flow") && !equalFold(inner, "flow-root") {
				return false
			}
			d, bfc = DisplayListItem, inner != nil && equalFold(inner, "flow-root")
		case inner == nil, equalFold(inner, "flow"):
			d, bfc = DisplayInline, false
			if block {
				d = DisplayBlock
			}
		case equalFold(inner, "table"):
			d = DisplayInlineTable
			if block {
				d = DisplayTable
			}
		default: // flow-root, flex, grid, math
			d, bfc = DisplayInlineBlock, false
			if block {
				d, bfc = DisplayBlock, true
			}
		}
	}
	a.s.Display = d
	a.setFlag(NewBFC, bfc)
	a.setFlag(FlexBox, flex)
	a.s.Math &^= MathBox
	if mth {
		a.s.Math |= MathBox
	}
	if grid || a.x.Grid {
		a.ext().Grid = grid
	}
	if wbox || a.x.WebkitBox {
		a.ext().WebkitBox = wbox
	}
	return true
}

func flexBit(bit uint8, on bool) uint8 {
	if on {
		return bit
	}
	return 0
}

// flexFlow reads flex-direction, flex-wrap or the flex-flow shorthand.
// textWrap applies text-wrap, or its longhand p, from r: the mode sets
// whether s.WhiteSpace wraps.
// whiteSpace applies white-space, a keyword of it or its collapse and
// wrap mode in either order, or white-space-collapse, which keeps the
// wrap mode.
func (a *applier) whiteSpace(p Prop, r *reader) bool {
	s := a.s
	if p == pWhiteSpace {
		save := r.i
		if w, ok := r.ident(); ok && r.done() {
			for _, k := range [...]struct {
				name string
				ws   WhiteSpace
			}{{"normal", WSNormal}, {"nowrap", WSNoWrap}, {"pre", WSPre}, {"pre-wrap", WSPreWrap}, {"break-spaces", WSPreWrap}, {"pre-line", WSPreLine}} {
				if equalFold(w, k.name) {
					s.WhiteSpace = k.ws
					return true
				}
			}
		}
		r.i = save
	}
	collapse, wrap := WhiteSpace(255), -1
	for !r.done() {
		w, ok := r.ident()
		if !ok {
			return false
		}
		c, m := WhiteSpace(255), -1
		switch {
		case equalFold(w, "collapse"):
			c = WSNormal
		case equalFold(w, "preserve"), equalFold(w, "break-spaces"):
			c = WSPreWrap
		case equalFold(w, "preserve-breaks"):
			c = WSPreLine
		case equalFold(w, "wrap"):
			m = 1
		case equalFold(w, "nowrap"):
			m = 0
		default:
			return false
		}
		switch {
		case c != 255 && collapse == 255:
			collapse = c
		case m >= 0 && wrap < 0 && p == pWhiteSpace:
			wrap = m
		default:
			return false
		}
	}
	switch {
	case collapse == 255 && wrap < 0:
		return false
	case p == pWhiteSpaceCollapse:
		s.WhiteSpace = collapse.withWrap(s.WhiteSpace.Wrap())
		return true
	case collapse == 255:
		collapse = WSNormal
	}
	s.WhiteSpace = collapse.withWrap(wrap != 0)
	return true
}

func (a *applier) textWrap(p Prop, r *reader) bool {
	mode, ws := -1, -1
	for !r.done() {
		w, ok := r.ident()
		if !ok {
			return false
		}
		m, st := -1, -1
		switch {
		case equalFold(w, "wrap"):
			m = 1
		case equalFold(w, "nowrap"):
			m = 0
		case equalFold(w, "auto"):
			st = 0
		case equalFold(w, "balance"):
			st = WrapBalance
		case equalFold(w, "stable"):
			st = WrapStable
		case equalFold(w, "pretty"):
			st = WrapPretty
		default:
			return false
		}
		switch {
		case m >= 0 && mode < 0 && p != pTextWrapStyle:
			mode = m
		case st >= 0 && ws < 0 && p != pTextWrapMode:
			ws = st
		default:
			return false
		}
	}
	if mode < 0 && ws < 0 {
		return false
	}
	s := a.s
	if p != pTextWrapStyle {
		s.WhiteSpace = s.WhiteSpace.withWrap(mode != 0)
	}
	if p != pTextWrapMode {
		s.WrapStyle = uint8(max(ws, 0))
	}
	return true
}

func (a *applier) flexFlow(p Prop, r *reader) bool {
	dir, wrap := -1, -1
	for !r.done() {
		w, ok := r.ident()
		if !ok {
			return false
		}
		d, wr := -1, -1
		switch {
		case equalFold(w, "row"):
			d = FlexRow
		case equalFold(w, "row-reverse"):
			d = FlexRowReverse
		case equalFold(w, "column"):
			d = FlexColumn
		case equalFold(w, "column-reverse"):
			d = FlexColumnReverse
		case equalFold(w, "nowrap"):
			wr = 0
		case equalFold(w, "wrap"):
			wr = FlexWrap
		case equalFold(w, "wrap-reverse"):
			wr = FlexWrap | FlexWrapReverse
		default:
			return false
		}
		switch {
		case d >= 0 && dir < 0 && p != pFlexWrap:
			dir = d
		case wr >= 0 && wrap < 0 && p != pFlexDirection:
			wrap = wr
		default:
			return false
		}
	}
	s := a.s
	if p != pFlexWrap {
		s.Flex = s.Flex&^FlexDirection | uint8(max(dir, 0))
	}
	if p != pFlexDirection {
		s.Flex = s.Flex&^(FlexWrap|FlexWrapReverse) | uint8(max(wrap, 0))
	}
	return true
}

// flexBasis reads a flex-basis value: auto, content or a non-negative
// length-percentage. One that mixes lengths and percentages is kept,
// for Calc slot SlotBasis, v being what applies when its percentage
// can't be resolved: content, as for a percentage.
func (a *applier) flexBasis(r *reader) (v float32, pct bool, kept lenPct, ok bool) {
	if w, ok := r.ident(); ok {
		switch {
		case equalFold(w, "auto"):
			return Auto, false, lenPct{}, true
		case equalFold(w, "content"), equalFold(w, "max-content"), equalFold(w, "min-content"),
			equalFold(w, "fit-content"):
			return BasisContent, false, lenPct{}, true
		}
		return 0, false, lenPct{}, false
	}
	l := a.lengths(a.emSize())
	lp, ok := l.lengthPct(r, true)
	switch {
	case !ok:
		return 0, false, lenPct{}, false
	case !lp.has:
		return lp.px, false, lenPct{}, lp.px >= 0
	case lp.pure():
		return lp.pct, true, lenPct{}, lp.pct >= 0
	}
	return BasisContent, false, lp, true
}

// flex reads the flex shorthand: none, or the grow and shrink factors and
// the basis in either order, the factors defaulting to 1 and the basis to 0%.
// A unitless zero is a factor unless both factors came before it.
func (a *applier) flex(r *reader) bool {
	s := a.s
	if r.keyword("none") {
		if !r.done() {
			return false
		}
		ex := a.ext()
		ex.Grow, ex.Shrink, ex.Basis = 0, 0, Auto
		s.Flex &^= FlexPctBasis
		a.calc(SlotBasis, lenPct{})
		return true
	}
	grow, shrink, basis, pct := float32(1), float32(1), float32(0), true
	var kept lenPct
	l := a.lengths(a.emSize())
	factors, hasBasis := false, false
	for !r.done() {
		if !factors && a.isNumber(r) {
			v, ok := l.number(r)
			if !ok || v < 0 {
				return false
			}
			grow, factors = clampF(v), true
			if a.isNumber(r) {
				if v, ok = l.number(r); !ok || v < 0 {
					return false
				}
				shrink = clampF(v)
			}
			continue
		}
		if hasBasis {
			return false
		}
		v, p, k, ok := a.flexBasis(r)
		if !ok {
			return false
		}
		basis, pct, kept, hasBasis = v, p, k, true
	}
	ex := a.ext()
	ex.Grow, ex.Shrink, ex.Basis = grow, shrink, basis
	s.Flex = s.Flex&^FlexPctBasis | flexBit(FlexPctBasis, pct)
	a.calc(SlotBasis, kept)
	return true
}

// isNumber reports whether a number, or a math function resolving to one,
// is next.
func (a *applier) isNumber(r *reader) bool {
	t := r.peek()
	switch {
	case t == nil:
		return false
	case t.Kind == css.Number:
		return true
	case t.Kind != css.Function:
		return false
	}
	l := a.lengths(a.emSize())
	save := r.i
	c, ok := l.math(r)
	r.i = save
	return ok && c.typ == typNumber
}

// setAlign sets box alignment property p to v.
func (a *applier) setAlign(p Prop, v BoxAlign) {
	x := a.ext()
	switch p {
	case pJustifyContent:
		x.Justify = v
	case pAlignItems:
		x.AlignItems = v
	case pAlignSelf:
		x.AlignSelf = v
	case pAlignContent:
		x.AlignContent = v
	case pJustifyItems:
		x.JustifyItems = v
	case pJustifySelf:
		x.JustifySelf = v
	}
}

// boxAlign reads a value of the box alignment property p.
func boxAlign(p Prop, r *reader) (BoxAlign, bool) {
	w, ok := r.ident()
	if !ok {
		return 0, false
	}
	positional := false
	if equalFold(w, "safe") || equalFold(w, "unsafe") {
		if w, ok = r.ident(); !ok {
			return 0, false
		}
		positional = true
	}
	content := p == pJustifyContent || p == pAlignContent
	var v BoxAlign
	switch {
	case equalFold(w, "auto") && p == pAlignSelf && !positional:
		v = BoxNormal
	case equalFold(w, "normal") && !positional:
		v = BoxNormal
		if p == pAlignSelf {
			v = BoxStretch
		}
	case equalFold(w, "stretch") && !positional:
		v = BoxStretch
	case equalFold(w, "start"):
		v = BoxStart
	case equalFold(w, "end"):
		v = BoxEnd
	case equalFold(w, "self-start") && !content:
		v = BoxStart
	case equalFold(w, "self-end") && !content:
		v = BoxEnd
	case equalFold(w, "flex-start"):
		v = BoxFlexStart
	case equalFold(w, "flex-end"):
		v = BoxFlexEnd
	case equalFold(w, "center"):
		v = BoxCenter
	case equalFold(w, "left") && (p == pJustifyContent || p == pJustifyItems || p == pJustifySelf):
		v = BoxStart
	case equalFold(w, "right") && (p == pJustifyContent || p == pJustifyItems || p == pJustifySelf):
		v = BoxRight
	case equalFold(w, "legacy") && p == pJustifyItems && !positional:
		v = BoxNormal
		if t := r.peek(); t != nil && t.Kind == css.Ident {
			if !r.keyword("left") && !r.keyword("right") && !r.keyword("center") {
				return 0, false
			}
		}
	case equalFold(w, "auto") && p == pJustifySelf && !positional:
		v = BoxNormal
	case equalFold(w, "baseline") && p != pJustifyContent && !positional:
		v = BoxBaseline
	case equalFold(w, "first") && p != pJustifyContent && !positional:
		if !r.keyword("baseline") {
			return 0, false
		}
		v = BoxBaseline
	case equalFold(w, "last") && p != pJustifyContent && !positional:
		if !r.keyword("baseline") {
			return 0, false
		}
		v = BoxLastBaseline
	case equalFold(w, "space-between") && content && !positional:
		v = BoxSpaceBetween
	case equalFold(w, "space-around") && content && !positional:
		v = BoxSpaceAround
	case equalFold(w, "space-evenly") && content && !positional:
		v = BoxSpaceEvenly
	default:
		return 0, false
	}
	return v, true
}

// gap reads a row-gap or column-gap: normal or a non-negative length or
// percentage.
func (a *applier) gap(r *reader) (v float32, pct, set, ok bool) {
	if r.keyword("normal") {
		return 0, false, false, true
	}
	l := a.lengths(a.emSize())
	v, pct, ok = l.length(r)
	return v, pct, true, ok && v >= 0
}

var fontKeywords = map[string]uint8{
	"xx-small": 1, "x-small": 2, "small": 3, "medium": 4, "large": 5, "x-large": 6,
	"xx-large": 7, "xxx-large": 8,
}

// maxFontSize caps font sizes, px, within what glyph cache keys hold.
const maxFontSize = 10000

func (a *applier) fontSize(r *reader) bool {
	ps := a.ps.Size * a.rezoom()
	if w, ok := r.ident(); ok {
		var lb [16]byte
		if len(w) > len(lb) {
			return false
		}
		a.sizeKeyword = false
		a.sizeMath = false
		switch k := string(lowerBytes(lb[:], w)); k {
		case "smaller":
			a.s.Size = ps / 1.2
			a.s.FontBits &^= fontKeyword
		case "larger":
			a.s.Size = min(ps*1.2, maxFontSize)
			a.s.FontBits &^= fontKeyword
		case "math":
			a.s.Size = ps
			a.s.FontBits &^= fontKeyword
			a.sizeMath = true
		default:
			i, ok := fontKeywords[k]
			if !ok {
				return false
			}
			a.s.Size = keywordSizes[0][i-1] * a.zoomFactor()
			a.s.FontBits = a.s.FontBits&^(FontAbsSize|fontKeyword) | i<<FontKeywordShift
			a.sizeKeyword = true
		}
		return true
	}
	abs := true
	if t := r.peek(); t != nil {
		switch t.Kind {
		case css.Percentage, css.Function:
			abs = false
		case css.Dimension:
			abs = !fontRelative(r.text(t))
		}
	}
	l := a.lengths(ps)
	l.lh = a.plh
	px, pct, ok := l.length(r)
	if !ok || px < 0 {
		return false
	}
	if pct {
		px = px * ps / 100
	}
	a.s.Size = min(px, maxFontSize)
	a.sizeKeyword = false
	a.sizeMath = false
	a.s.FontBits &^= fontKeyword
	if abs {
		a.s.FontBits |= FontAbsSize
	}
	return true
}

// fontRelative reports whether unit u is relative to the parent's font,
// which keeps a font size as absolute as its parent's. In Chrome rem does
// not.
func fontRelative(u []byte) bool {
	var b [8]byte
	if len(u) > len(b) {
		return false
	}
	switch string(lowerBytes(b[:], u)) {
	case "em", "ex", "ch", "ic", "cap", "lh":
		return true
	}
	return false
}

func (a *applier) fontWeight(r *reader) (uint16, bool) {
	pw := a.ps.Weight
	if w, ok := r.ident(); ok {
		switch {
		case equalFold(w, "normal"):
			return 400, true
		case equalFold(w, "bold"):
			return 700, true
		case equalFold(w, "bolder"):
			switch {
			case pw < 350:
				return 400, true
			case pw < 550:
				return 700, true
			case pw < 900:
				return 900, true
			}
			return pw, true
		case equalFold(w, "lighter"):
			switch {
			case pw < 100:
				return pw, true
			case pw < 550:
				return 100, true
			case pw < 750:
				return 400, true
			}
			return 700, true
		}
		return 0, false
	}
	l := a.lengths(a.emSize())
	fn := r.peek().Kind == css.Function
	n, ok := l.number(r)
	switch {
	case !ok:
		return 0, false
	case fn:
		n = max(1, min(n, 1000))
	case n < 1 || n > 1000:
		return 0, false
	}
	return uint16(n + 0.5), true
}

func (a *applier) setWeight(w uint16) {
	a.s.Weight = w
	if w >= 600 {
		a.s.Face |= bold
	} else {
		a.s.Face &^= bold
	}
}

func fontStyle(r *reader) (italic, ok bool) {
	switch {
	case r.keyword("normal"):
		return false, true
	case r.keyword("italic"):
		return true, true
	case r.keyword("oblique"):
		if t := r.peek(); t != nil && t.Kind == css.Dimension {
			if _, ok := angle(r.text(t)); ok {
				r.i++
			}
		}
		return true, true
	}
	return false, false
}

func (a *applier) setItalic(it bool) {
	if it {
		a.s.Face |= italic
	} else {
		a.s.Face &^= italic
	}
}

// families is a font-family list as layout draws it: fam, the first family
// that is one of the page's web font families, or else 0 for a built-in
// face (a generic family, or a named family installed or clearly
// monospaced, coming first picks that), and more, the web families after
// fam before the next generic or installed one, which draw what fam lacks.
// gen is the font Chrome on Linux draws a built-in face's text in, and
// what the web families lack: that of the first generic or installed
// family. list is the list as getComputedStyle prints it (see
// Style.Family).
type families struct {
	fam, gen            uint8
	more                [2]uint8
	isMono, monoGeneric bool
	list                pagemem.Ref
}

// fontFamily reads a family list.
func fontFamily(r *reader, webFamilies []Family) (fl families, ok bool) {
	decided, genSet, stop := false, false, false
	fl.gen = GenSerif
	first := true
	var buf [64]byte
	for {
		t := r.peek()
		if t == nil {
			return families{}, false
		}
		var name []byte
		generic := false
		switch t.Kind {
		case css.String:
			name = r.text(t)
			r.i++
		case css.Ident:
			name = r.text(t)
			r.i++
			// A family name may be several identifiers, one space apart.
			joined := append(buf[:0], name...)
			for {
				t2 := r.peek()
				if t2 == nil || t2.Kind != css.Ident {
					break
				}
				joined = append(append(joined, ' '), r.text(t2)...)
				r.i++
			}
			generic = true
			switch {
			case equalFold(name, "monospace"), equalFold(name, "ui-monospace"):
				if !decided {
					fl.isMono = true
					fl.monoGeneric = first && equalFold(name, "monospace")
				}
			case equalFold(name, "serif"), equalFold(name, "sans-serif"), equalFold(name, "system-ui"),
				equalFold(name, "cursive"), equalFold(name, "fantasy"), equalFold(name, "math"),
				equalFold(name, "ui-serif"), equalFold(name, "ui-sans-serif"), equalFold(name, "ui-rounded"),
				equalFold(name, "emoji"), equalFold(name, "fangsong"), equalFold(name, "-apple-system"):
			default:
				generic = false
			}
			name = joined
		default:
			return families{}, false
		}
		web := uint8(0)
		for i, f := range webFamilies {
			if equalFoldBytes(name, f.Name) {
				web = uint8(i + 1)
				break
			}
		}
		g, installed := genOf(name, t.Kind == css.Ident)
		if installed && !genSet {
			fl.gen, genSet = g, true
		}
		switch {
		case decided:
			if web != 0 && fl.fam != 0 && !stop && web != fl.fam && web != fl.more[0] {
				if fl.more[0] == 0 {
					fl.more[0] = web
				} else if fl.more[1] == 0 {
					fl.more[1] = web
				}
			}
			stop = stop || generic || installed
		case generic:
			decided = true
		case web != 0:
			fl.fam, decided = web, true
		case installed:
			fl.isMono, decided = monoName(name), true
		case monoName(name):
			fl.isMono, decided = true, true
		}
		if r.done() {
			// Blink's monospace generic is that family alone.
			fl.monoGeneric = fl.monoGeneric && first
			return fl, true
		}
		first = false
		if !r.comma() {
			return families{}, false
		}
	}
}

// familyList is the font-family list src read from token from, as Blink
// serializes it: generic families as keywords, other names as
// identifiers if they are one, else as strings, joined by commas.
func (a *applier) familyList(src *reader, from int) pagemem.Ref {
	if a.arena == nil {
		return 0
	}
	var buf [128]byte
	b := buf[:0]
	r := reader{mem: src.mem, t: src.t[from:src.i]}
	start := len(b)
	for !r.done() {
		if r.comma() {
			b = append(b, ", "...)
			start = len(b)
			continue
		}
		tk := r.peek()
		r.i++
		if len(b) > start {
			b = append(b, ' ')
		}
		b = append(b, r.text(tk)...)
		if tk.Kind != css.String && (r.done() || r.peek().Kind == css.Comma) && len(b) > start && genericFamily(b[start:]) {
			for i := start; i < len(b); i++ {
				if 'A' <= b[i] && b[i] <= 'Z' {
					b[i] += 'a' - 'A'
				}
			}
			continue
		}
		if r.done() || r.peek().Kind == css.Comma {
			if name := b[start:]; !familyIdent(name) {
				b = appendCSSString(b[:start], string(name))
			}
		}
	}
	return a.text(b)
}

// text is b kept in style memory as a uint32 length, then the bytes.
func (a *applier) text(b []byte) pagemem.Ref {
	if a.arena == nil {
		return 0
	}
	size := 4 + uint32(len(b))
	ref := a.alloc(size)
	m := a.arena.Memory()
	*(*uint32)(m.Ptr(ref)) = uint32(len(b))
	copy(m.Slice(ref+4, uint32(len(b))), b)
	return a.kept(ref, size)
}

// A targ is an argument of a transform function as Chrome's computed
// style map writes it: a number, an angle in degrees, a length or
// percentage, or none.
type targ struct {
	kind uint8
	v    float64
	l    lenPct
}

const (
	targNum = iota
	targDeg
	targLen
	targNone
)

// append appends v to b, a length unzoomed by z.
func (v targ) append(b []byte, z float32) []byte {
	pct := func(b []byte) []byte { return append(strconv.AppendFloat(b, float64(v.l.pct), 'g', -1, 32), '%') }
	px := func(b []byte, p float32) []byte {
		return append(strconv.AppendFloat(b, float64(p/z), 'g', -1, 32), "px"...)
	}
	switch v.kind {
	case targNum:
		return strconv.AppendFloat(b, v.v, 'g', -1, 64)
	case targDeg:
		return append(strconv.AppendFloat(b, v.v, 'g', -1, 64), "deg"...)
	case targNone:
		return append(b, "none"...)
	}
	l := v.l
	switch {
	case !l.has:
		return px(b, l.px)
	case l.px == 0:
		return pct(b)
	case l.px < 0:
		return append(px(append(pct(append(b, "calc("...)), " - "...), -l.px), ')')
	}
	return append(px(append(pct(append(b, "calc("...)), " + "...), l.px), ')')
}

// Text is the text at ref that applier.text kept.
func Text(m *pagemem.Memory, ref pagemem.Ref) []byte {
	if ref == 0 {
		return nil
	}
	return m.Slice(ref+4, m.U32(ref))
}

// genericFamily reports whether name is a generic family keyword.
func genericFamily(name []byte) bool {
	for _, k := range [...]string{"serif", "sans-serif", "cursive", "fantasy", "monospace", "system-ui", "math",
		"ui-serif", "ui-sans-serif", "ui-monospace", "ui-rounded", "emoji", "fangsong"} {
		if equalFold(name, k) {
			return true
		}
	}
	return false
}

// familyIdent reports whether family name serializes as an identifier:
// it is one, and not a keyword the identifier would mean instead.
func familyIdent(name []byte) bool {
	i := 0
	if i < len(name) && name[i] == '-' {
		i++
	}
	if i == len(name) || !(name[i] == '_' || name[i] >= 0x80 || 'a' <= name[i]|0x20 && name[i]|0x20 <= 'z') {
		return false
	}
	for i++; i < len(name); i++ {
		c := name[i]
		if !(c == '_' || c == '-' || c >= 0x80 || 'a' <= c|0x20 && c|0x20 <= 'z' || '0' <= c && c <= '9') {
			return false
		}
	}
	if genericFamily(name) {
		return false
	}
	for _, k := range [...]string{"inherit", "initial", "unset", "default", "revert", "revert-layer"} {
		if equalFold(name, k) {
			return false
		}
	}
	return true
}

// appendCSSString appends s as a CSS string, as Blink serializes one.
func appendCSSString(b []byte, s string) []byte {
	b = append(b, '"')
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '"' || c == '\\':
			b = append(b, '\\', c)
		case c < 0x20 || c == 0x7f:
			b = append(b, '\\')
			b = strconv.AppendInt(b, int64(c), 16)
			b = append(b, ' ')
		default:
			b = append(b, c)
		}
	}
	return append(b, '"')
}

// genOf is the font Chrome on Linux draws family name in, if it is a
// generic family (ident) or one of the families installed with it.
func genOf(name []byte, ident bool) (uint8, bool) {
	if ident {
		switch {
		case equalFold(name, "serif"):
			return GenSerif, true
		case equalFold(name, "sans-serif"):
			return GenSans, true
		case equalFold(name, "monospace"):
			return GenDejaVuMono, true
		case equalFold(name, "system-ui"):
			return GenSystem, true
		}
	}
	for _, f := range installedFonts {
		if equalFold(name, f.name) {
			return f.gen, true
		}
	}
	return 0, false
}

// installedFonts are families Chrome on Linux finds, by the font it draws
// them in.
var installedFonts = [...]struct {
	name string
	gen  uint8
}{
	{"arial", GenSans}, {"helvetica", GenSans}, {"liberation sans", GenSans}, {"arimo", GenSans},
	{"times new roman", GenSerif}, {"times", GenSerif}, {"liberation serif", GenSerif}, {"tinos", GenSerif},
	{"courier new", GenMono}, {"courier", GenMono}, {"liberation mono", GenMono}, {"cousine", GenMono},
	{"dejavu sans mono", GenDejaVuMono}, {"dejavu sans", GenDejaVu},
	{"noto sans", GenSystem},
}

func monoName(b []byte) bool {
	for _, k := range [...]string{"mono", "courier", "consol", "menlo", "monaco", "typewriter"} {
		if containsFold(b, k) {
			return true
		}
	}
	return false
}

func (a *applier) setFamily(fl families) {
	a.s.Face = a.s.Face&(bold|italic) | fl.fam<<FamilyShift
	a.s.Gen = fl.gen
	a.s.MoreFaces = fl.more
	a.s.Family = fl.list
	if fl.isMono {
		a.s.Face |= mono
	}
	a.s.FontBits &^= FontMonospace
	if fl.monoGeneric {
		a.s.FontBits |= FontMonospace
	}
}

func (a *applier) lineHeight(r *reader) bool {
	s := a.s
	if r.keyword("normal") {
		s.LineHeight = 0
		s.Flags &^= LineHeightPx
		return true
	}
	l := a.lengths(a.emSize())
	l.lh = a.plh
	if t := r.peek(); t != nil && (t.Kind == css.Number || t.Kind == css.Function) {
		save := r.i
		if n, ok := l.number(r); ok {
			if n < 0 {
				return false
			}
			s.LineHeight = float32(n)
			s.Flags &^= LineHeightPx
			if n == 0 {
				s.Flags |= LineHeightPx // 0 is normal as a multiple
			}
			return true
		}
		r.i = save
	}
	px, pct, ok := l.length(r)
	if !ok || px < 0 {
		return false
	}
	if pct {
		px = px * s.Size / 100
	}
	s.LineHeight = px
	s.Flags |= LineHeightPx
	return true
}

func decoLine(r *reader) (uint8, bool) {
	if r.keyword("none") {
		return 0, true
	}
	var d uint8
	n := 0
	for {
		t := r.peek()
		if t == nil || t.Kind != css.Ident {
			break
		}
		w := r.text(t)
		switch {
		case equalFold(w, "underline"):
			d |= DecoUnderline
		case equalFold(w, "line-through"):
			d |= DecoStrike
		case equalFold(w, "overline"):
			d |= DecoOverline
		case equalFold(w, "blink"), equalFold(w, "spelling-error"), equalFold(w, "grammar-error"):
		default:
			return d, n > 0
		}
		r.i++
		n++
	}
	return d, n > 0
}

func decoStyle(r *reader) (uint8, bool) {
	switch {
	case r.keyword("dotted"):
		return DecoDotted, true
	case r.keyword("dashed"):
		return DecoDashed, true
	case r.keyword("double"):
		return DecoDouble, true
	case r.keyword("wavy"):
		return DecoWavy, true
	case r.keyword("solid"):
		return 0, true
	}
	return 0, false
}

// decorations is the decoration list base with d added after it, if not
// nil. Without d it is base for a box laid out on lines of its own, whose
// baseline the decorations' offsets then count from.
func (a *applier) decorations(base pagemem.Ref, d *Decoration) pagemem.Ref {
	if a.arena == nil {
		return base
	}
	old := Decorations(a.arena.Memory(), base)
	n := uint32(len(old))
	if d != nil {
		n++
	} else {
		shifted := false
		for _, o := range old {
			shifted = shifted || o.Shift != 0
		}
		if !shifted {
			return base
		}
	}
	size := 4 + n*uint32(unsafe.Sizeof(Decoration{}))
	ref := a.alloc(size)
	m := a.arena.Memory()
	m.SetU32(ref, n)
	list := unsafe.Slice((*Decoration)(m.Ptr(ref+4)), n)
	copy(list, Decorations(m, base))
	if d != nil {
		list[n-1] = *d
	} else {
		for i := range list {
			list[i].Shift = 0
		}
	}
	return a.kept(ref, size)
}

// decoThickness reads a text-decoration-thickness: px, a percentage
// resolved against the font size, Auto or DecoFromFont.
func (a *applier) decoThickness(r *reader) (float32, bool) {
	switch {
	case r.keyword("auto"):
		return Auto, true
	case r.keyword("from-font"):
		return DecoFromFont, true
	}
	em := a.emSize()
	l := a.lengths(em)
	v, pct, ok := l.length(r)
	if !ok || v < 0 {
		return 0, false
	}
	if pct {
		v *= em / 100
	}
	return v, true
}

func (a *applier) textDecoration(r *reader) bool {
	s := a.s
	var line, style uint8
	var color uint32
	thick := float32(Auto)
	var haveLine, haveStyle, haveColor, haveThick bool
	var ex ExactColor
	var exOK bool
	for !r.done() {
		save := r.i
		if !haveLine {
			if d, ok := decoLine(r); ok {
				line, haveLine = d, true
				continue
			}
			r.i = save
		}
		if !haveStyle {
			if d, ok := decoStyle(r); ok {
				style, haveStyle = d, true
				continue
			}
		}
		if !haveThick {
			if v, ok := a.decoThickness(r); ok {
				thick, haveThick = v, true
				continue
			}
			r.i = save
		}
		if !haveColor {
			if c, ok := a.borderColor(r); ok {
				color, haveColor = c, true
				ex, exOK = a.took(false)
				continue
			}
		}
		return false
	}
	s.Deco = line | style
	if color != a.x.DecoColor {
		a.ext().DecoColor = color
	}
	a.putExact(ExactDeco, ex, exOK)
	if thick != a.x.DecoThick {
		a.ext().DecoThick = thick
	}
	return true
}

func valign(w []byte) (VAlign, bool) {
	for _, v := range [...]struct {
		name string
		v    VAlign
	}{{"baseline", VBaseline}, {"sub", VSub}, {"super", VSuper}, {"top", VTop}, {"middle", VMiddle},
		{"bottom", VBottom}, {"text-top", VTextTop}, {"text-bottom", VTextBottom}} {
		if equalFold(w, v.name) {
			return v.v, true
		}
	}
	return 0, false
}

// listStyleType reads a counter style name; unknown names are valid and
// fall back to decimal. A string makes a style of its own; symbols(),
// which Chrome doesn't take, is not valid.
func listStyleType(r *reader, cs *counterStyles) (ListStyle, bool) {
	t := r.peek()
	if t == nil {
		return 0, false
	}
	switch t.Kind {
	case css.Ident:
		r.i++
		w := r.text(t)
		if equalFold(w, "inherit") || equalFold(w, "initial") || equalFold(w, "unset") ||
			equalFold(w, "default") || equalFold(w, "inside") || equalFold(w, "outside") {
			return 0, false
		}
		return cs.named(w), true
	case css.String:
		r.i++
		return cs.anonymous(reader{mem: r.mem, t: r.t[r.i-1 : r.i]})
	case css.Function:

	}
	return 0, false
}

func listPosition(r *reader) (inside, ok bool) {
	switch {
	case r.keyword("inside"):
		return true, true
	case r.keyword("outside"):
		return false, true
	}
	return false, false
}

// dashes reads stroke-dasharray: none, or lengths and numbers separated
// by commas or spaces, of which an odd count repeats. All zeros draw a
// solid stroke.
func (a *applier) dashes(l *lengths, r *reader) bool {
	var list [32]float32
	n := 0
	var sum float32
	if !r.keyword("none") {
		for !r.done() {
			var v float32
			if t := r.peek(); t.Kind == css.Number {
				r.i++
				v = float32(t.Num)
			} else {
				px, pct, ok := l.length(r)
				if !ok || pct {
					return false
				}
				v = px
			}
			if v < 0 || n == len(list)/2 {
				return false
			}
			list[n] = clampF(float64(v))
			sum += list[n]
			n++
			r.comma()
		}
		if n == 0 {
			return false
		}
	} else if !r.done() {
		return false
	}
	x := a.ext()
	x.Paint.Dash = 0
	if sum <= 0 || a.arena == nil {
		return true
	}
	if n%2 == 1 {
		copy(list[n:], list[:n])
		n *= 2
	}
	ref := a.alloc(4 + 4*uint32(n))
	m := a.arena.Memory()
	m.SetU32(ref, uint32(n))
	copy(unsafe.Slice((*float32)(m.Ptr(ref+4)), n), list[:n])
	x.Paint.Dash = a.kept(ref, 4+4*uint32(n))
	return true
}

// paint reads a fill or stroke: none, a color, or a url() to a paint
// server with an optional fallback, which server is a reference to the
// fragment it names (see Server); 0 for none.
// paint reads an SVG paint: its color, its paint server, and whether it
// is none, with no server.
func (a *applier) paint(l *lengths, r *reader) (c uint32, server pagemem.Ref, none, ok bool) {
	if t := r.peek(); t.Kind == css.URL || t.Kind == css.Function && equalFold(r.text(t), "url") {
		if server, ok = a.urlRef(r); !ok {
			return 0, 0, false, false
		}
		if r.done() {
			return 0, server, false, true
		}
	}
	if r.keyword("none") {
		return 0, server, server == 0, r.done()
	}
	c, current, ok := l.color(r)
	if !ok || !r.done() {
		return 0, 0, false, false
	}
	if current {
		c = a.currentColor()
	}
	return c, server, false, true
}

// image reads none, a url() or an image function.
func image(r *reader) bool {
	t := r.peek()
	switch {
	case t.Kind == css.Ident && equalFold(r.text(t), "none"):
		r.i++
		return true
	case t.Kind == css.URL:
		r.i++
		return true
	case t.Kind == css.Function:
		r.function()
		return true
	}
	return false
}

// listImage reads list-style-image's none, url() or gradient, as an Image
// record (0 for none), or another image function, valid but not drawn.
func (a *applier) listImage(r *reader) (pagemem.Ref, bool) {
	save := r.i
	if ref, ok := a.imageValue(r); ok {
		return ref, true
	}
	r.i = save
	return 0, image(r)
}

func (a *applier) listStyle(r *reader) bool {
	var typ ListStyle
	var img pagemem.Ref
	var haveType, havePos, haveImage, inside bool
	nones := 0
	for !r.done() {
		if r.keyword("none") {
			nones++
			continue
		}
		save := r.i
		if !havePos {
			if in, ok := listPosition(r); ok {
				inside, havePos = in, true
				continue
			}
		}
		if !haveImage {
			if ref, ok := a.listImage(r); ok {
				img, haveImage = ref, true
				continue
			}
			r.i = save
		}
		if !haveType {
			if l, ok := listStyleType(r, a.cs); ok {
				typ, haveType = l, true
				continue
			}
			r.i = save
		}
		return false
	}
	switch {
	case nones > 2, nones == 2 && (haveType || haveImage), nones == 1 && haveType && haveImage:
		return false
	case !haveType && nones > 0:
		typ = ListNone
	case !haveType:
		typ = ListDisc
	}
	a.s.List, a.s.ListImage = typ, img
	a.setFlag(ListInside, inside)
	return true
}

// scrollMargin applies a length of scroll-margin to side.
func (a *applier) scrollMargin(side int, r *reader) bool {
	l := a.lengths(a.emSize())
	v, pct, ok := l.length(r)
	if !ok || pct {
		return false
	}
	a.ext().ScrollMargin[side] = v
	return true
}

// scrollPadding applies auto or a length or percentage of scroll-padding
// to side.
func (a *applier) scrollPadding(side int, r *reader) bool {
	x := a.ext()
	if r.keyword("auto") {
		x.ScrollPad[side], x.ScrollPadPct[side] = 0, 0
		x.ScrollPadSet &^= 1 << side
		return true
	}
	l := a.lengths(a.emSize())
	v, ok := l.lengthPct(r, false)
	if !ok || v.px < 0 && v.pct == 0 || v.pct < 0 && v.px == 0 {
		return false
	}
	x.ScrollPad[side], x.ScrollPadPct[side] = v.px, v.pct
	x.ScrollPadSet |= 1 << side
	return true
}

func (a *applier) margin(side int, r *reader) bool {
	s := a.s
	auto := uint32(0)
	switch side {
	case Left:
		auto = AutoLeft
	case Right:
		auto = AutoRight
	case Top:
		auto = AutoMarginTop
	case Bottom:
		auto = AutoMarginBottom
	}
	if r.keyword("auto") {
		s.Margin[side] = 0
		s.Flags |= auto
		a.calc(SlotMargin+side, lenPct{})
		a.given(side, lenPct{}, 0)
		return true
	}
	l := a.lengths(a.emSize())
	v, ok := l.lengthPct(r, true)
	if !ok {
		return false
	}
	s.Margin[side] = layoutUnit(v)
	s.Flags &^= auto
	a.calc(SlotMargin+side, v)
	a.given(side, v, s.Margin[side])
	return true
}

// given keeps length v, of Given's slot i, where it was cut to cut.
func (a *applier) given(i int, v lenPct, cut float32) {
	e := float32(0)
	if !v.has && v.prog == nil && cut != v.px {
		e = v.px
	}
	if a.x.Given[i] != e {
		a.ext().Given[i] = e
	}
}

func (a *applier) padding(side int, r *reader) bool {
	l := a.lengths(a.emSize())
	v, ok := l.lengthPct(r, true)
	if ok {
		v, ok = v.nonNegative()
	}
	if !ok {
		return false
	}
	a.s.Pad[side] = max(layoutUnit(v), 0)
	a.calc(SlotPad+side, v)
	a.given(4+side, v, a.s.Pad[side])
	return true
}

// layoutUnit is v's length as Blink lays it out, cut toward zero to a 64th
// of a pixel, when no percentage goes into it.
func layoutUnit(v lenPct) float32 {
	if v.has || v.prog != nil {
		return v.px
	}
	return float32(math.Trunc(float64(v.px)*64) / 64)
}

func (a *applier) lineWidth(r *reader) (float32, bool) {
	var v float32
	switch {
	case r.keyword("thin"):
		v = 1 * a.zoomFactor()
	case r.keyword("medium"):
		v = 3 * a.zoomFactor()
	case r.keyword("thick"):
		v = 5 * a.zoomFactor()
	default:
		l := a.lengths(a.emSize())
		px, pct, ok := l.length(r)
		if !ok || pct || px < 0 {
			return 0, false
		}
		v = px
	}
	return lineSnap(v), true
}

// lineSnap is width v snapped as a border width: a fraction of a pixel up
// to one, more down to whole pixels.
func lineSnap(v float32) float32 {
	if v > 0 && v < 1 {
		return 1
	}
	return float32(math.Floor(float64(v)))
}

func borderStyle(r *reader) (BorderStyle, bool) {
	w, ok := r.ident()
	if !ok {
		return 0, false
	}
	switch {
	case equalFold(w, "none"):
		return BorderNone, true
	case equalFold(w, "hidden"):
		return BorderHidden, true
	case equalFold(w, "solid"):
		return BorderSolid, true
	case equalFold(w, "dotted"):
		return BorderDotted, true
	case equalFold(w, "dashed"):
		return BorderDashed, true
	case equalFold(w, "double"):
		return BorderDouble, true
	case equalFold(w, "inset"):
		return BorderInset, true
	case equalFold(w, "outset"):
		return BorderOutset, true
	case equalFold(w, "groove"):
		return BorderGroove, true
	case equalFold(w, "ridge"):
		return BorderRidge, true
	}
	r.i--
	return 0, false
}

// borderColor reads a border color: 0 is currentColor, and transparent is
// kept apart from it as 1.
func (a *applier) borderColor(r *reader) (uint32, bool) {
	l := a.lengths(a.emSize())
	c, current, ok := l.color(r)
	if !ok {
		return 0, false
	}
	if current {
		return 0, true
	}
	return max(c, 1), true
}

// boxSides applies a 1-4 value shorthand (2 for the logical pairs), all or
// nothing.
func (a *applier) boxSides(p Prop, r *reader) bool {
	set := func(side int, r *reader) bool { return a.side(p, side, r) }
	var buf [16]Prop
	lh := longhands(p, &buf)
	saved := *a.s
	restore := func() { *a.s = saved }
	if p >= pScrollMargin && p <= pScrollPaddingInline {
		x := a.ext()
		m, pad, pct, on := x.ScrollMargin, x.ScrollPad, x.ScrollPadPct, x.ScrollPadSet
		restore = func() {
			*a.s = saved
			x.ScrollMargin, x.ScrollPad, x.ScrollPadPct, x.ScrollPadSet = m, pad, pct, on
		}
	}
	var starts [4]int
	n := 0
	for !r.done() {
		if n == 4 {
			restore()
			return false
		}
		starts[n] = r.i
		if !set(Top, r) {
			restore()
			return false
		}
		n++
	}
	restore()
	sides := [4]int{Top, Right, Bottom, Left}
	var idx [4]int
	if len(lh) == 2 {
		if n > 2 {
			return false
		}
		sides = [4]int{PhysSide(sideOf(lh[0]), a.wm, a.rtl), PhysSide(sideOf(lh[1]), a.wm, a.rtl)}
		idx = [4]int{0, n - 1}
		for i := range 2 {
			q := reader{mem: r.mem, t: r.t, i: starts[idx[i]]}
			set(sides[i], &q)
		}
		return true
	}
	switch n {
	case 1:
		idx = [4]int{0, 0, 0, 0}
	case 2:
		idx = [4]int{0, 1, 0, 1}
	case 3:
		idx = [4]int{0, 1, 2, 1}
	default:
		idx = [4]int{0, 1, 2, 3}
	}
	for i := range 4 {
		q := reader{mem: r.mem, t: r.t, i: starts[idx[i]]}
		set(sides[i], &q)
	}
	return true
}

// side applies one value of a box shorthand to one side.
func (a *applier) side(p Prop, side int, r *reader) bool {
	s := a.s
	switch p {
	case pMargin, pMarginBlock, pMarginInline:
		return a.margin(side, r)
	case pPadding, pPaddingBlock, pPaddingInline:
		return a.padding(side, r)
	case pScrollMargin, pScrollMarginBlock, pScrollMarginInline,
		pScrollMarginTop, pScrollMarginRight, pScrollMarginBottom, pScrollMarginLeft:
		return a.scrollMargin(side, r)
	case pScrollPadding, pScrollPaddingBlock, pScrollPaddingInline,
		pScrollPaddingTop, pScrollPaddingRight, pScrollPaddingBottom, pScrollPaddingLeft:
		return a.scrollPadding(side, r)
	case pBorderWidth, pBorderBlockWidth, pBorderInlineWidth:
		v, ok := a.lineWidth(r)
		if ok {
			s.Border[side] = v
		}
		return ok
	case pBorderStyle, pBorderBlockStyle, pBorderInlineStyle:
		bs, ok := borderStyle(r)
		if ok {
			s.SideStyle[side] = bs
		}
		return ok
	case pBorderColor, pBorderBlockColor, pBorderInlineColor:
		c, ok := a.borderColor(r)
		if ok {
			s.BorderColor[side] = c
			a.noteExact(ExactBorderTop+uint8(side), false)
		}
		return ok
	}
	return a.inset(side, r)
}

// sideOf is the side a per-side longhand applies to.
func sideOf(p Prop) int {
	switch {
	case p >= pScrollMarginTop && p <= pScrollMarginLeft:
		return int(p - pScrollMarginTop)
	case p >= pScrollPaddingTop && p <= pScrollPaddingLeft:
		return int(p - pScrollPaddingTop)
	case p >= pMarginTop && p <= pMarginLeft:
		return int(p - pMarginTop)
	case p >= pPaddingTop && p <= pPaddingLeft:
		return int(p - pPaddingTop)
	case p >= pBorderTopWidth && p <= pBorderLeftWidth:
		return int(p - pBorderTopWidth)
	case p >= pBorderTopStyle && p <= pBorderLeftStyle:
		return int(p - pBorderTopStyle)
	case p >= pBorderTopColor && p <= pBorderLeftColor:
		return int(p - pBorderTopColor)
	case p >= pTop && p <= pLeft:
		return int(p - pTop)
	}
	return 0
}

// border applies border and its per-side and logical shorthands: width,
// style and color in any order, missing ones reset to their initial values.
func (a *applier) border(p Prop, r *reader) bool {
	var w float32 = 3
	bs, c := BorderNone, uint32(0)
	var haveW, haveS, haveC bool
	var ex ExactColor
	var exOK bool
	for !r.done() {
		if !haveW {
			if v, ok := a.lineWidth(r); ok {
				w, haveW = v, true
				continue
			}
		}
		if !haveS {
			if v, ok := borderStyle(r); ok {
				bs, haveS = v, true
				continue
			}
		}
		if !haveC {
			if v, ok := a.borderColor(r); ok {
				c, haveC = v, true
				ex, exOK = a.took(false)
				continue
			}
		}
		return false
	}
	var buf [16]Prop
	for _, lp := range longhands(p, &buf) {
		side := sideOf(lp)
		if p >= pBorderBlock && p <= pBorderInlineColor {
			side = PhysSide(side, a.wm, a.rtl)
		}
		switch {
		case lp >= pBorderTopWidth && lp <= pBorderLeftWidth:
			a.s.Border[side] = w
		case lp >= pBorderTopStyle && lp <= pBorderLeftStyle:
			a.s.SideStyle[side] = bs
		case lp >= pBorderTopColor && lp <= pBorderLeftColor:
			a.s.BorderColor[side] = c
			a.putExact(ExactBorderTop+uint8(side), ex, exOK)
		}
	}
	if p == pBorder && a.x.BorderImage != InitialBorderImage {
		a.ext().BorderImage = InitialBorderImage
	}
	return true
}

// borderImage reads border-image or one of its longhands.
func (a *applier) borderImage(p Prop, r *reader) bool {
	b := a.x.BorderImage
	var ok bool
	switch p {
	case pBorderImageSource:
		b.Source, ok = a.imageValue(r)
	case pBorderImageSlice:
		ok = imageSlice(r, &b)
	case pBorderImageWidth:
		ok = a.imageQuad(r, &b.Width, &b.WidthPct, &b.WidthNum, &b.WidthAuto, &b.WidthHasPct)
	case pBorderImageOutset:
		ok = a.imageQuad(r, &b.Outset, nil, &b.OutsetNum, nil, nil)
	case pBorderImageRepeat:
		ok = imageRepeat(r, &b)
	default:
		b = InitialBorderImage
		ok = a.borderImageAll(r, &b)
	}
	if !ok || !r.done() {
		return false
	}
	if b != a.x.BorderImage {
		a.ext().BorderImage = b
	}
	return true
}

// borderImageAll reads the border-image shorthand into b: a source, a
// slice optionally followed by / and a width and / and an outset, and a
// repeat, in any order.
func (a *applier) borderImageAll(r *reader, b *BorderImage) bool {
	var src, slice, rep bool
	for !r.done() {
		save := r.i
		if !src {
			if ref, ok := a.imageValue(r); ok {
				b.Source, src = ref, true
				continue
			}
			r.i = save
		}
		if !slice && imageSlice(r, b) {
			slice = true
			if r.delim('/') {
				width := a.imageQuad(r, &b.Width, &b.WidthPct, &b.WidthNum, &b.WidthAuto, &b.WidthHasPct)
				if r.delim('/') {
					if !a.imageQuad(r, &b.Outset, nil, &b.OutsetNum, nil, nil) {
						return false
					}
				} else if !width {
					return false
				}
			}
			continue
		}
		if !rep && imageRepeat(r, b) {
			rep = true
			continue
		}
		return false
	}
	return src || slice || rep
}

// imageSlice reads a border-image-slice: one to four numbers or
// percentages, with fill before or after them.
func imageSlice(r *reader, b *BorderImage) bool {
	save := r.i
	fill := r.keyword("fill")
	var v [4]float32
	var pct uint8
	n := 0
	for ; n < 4; n++ {
		t := r.peek()
		if t == nil || t.Kind != css.Number && t.Kind != css.Percentage || t.Num < 0 {
			break
		}
		r.i++
		// Chrome rounds a number to whole pixels of the image.
		v[n] = float32(math.Round(t.Num))
		if t.Kind == css.Percentage {
			v[n], pct = float32(t.Num), pct|1<<n
		}
	}
	if n == 0 {
		r.i = save
		return false
	}
	if !fill {
		fill = r.keyword("fill")
	}
	b.Slice, b.SlicePct, b.Fill = quad(v, n), quadBits(pct, n), fill
	return true
}

// imageQuad reads one to four border-image-width values, into v, pct and
// the bits of the sides given as numbers, as auto and with a percentage
// in them, or with pct nil,
// border-image-outset values: numbers or lengths.
func (a *applier) imageQuad(r *reader, v, pct *[4]float32, num, auto, hasPct *uint8) bool {
	var px, pc [4]float32
	var nb, ab, hb uint8
	l := a.lengths(a.emSize())
	n := 0
	for ; n < 4; n++ {
		t := r.peek()
		if t == nil {
			break
		}
		if t.Kind == css.Number {
			if t.Num < 0 {
				return false
			}
			r.i++
			px[n] = float32(t.Num)
			nb |= 1 << n
			continue
		}
		if auto != nil && r.keyword("auto") {
			ab |= 1 << n
			continue
		}
		save := r.i
		if pct == nil {
			if x, isPct, ok := l.length(r); ok && !isPct && x >= 0 {
				px[n] = x
				continue
			}
		} else if x, ok := l.lengthPct(r, false); ok && x.px >= 0 && x.pct >= 0 {
			px[n], pc[n] = x.px, x.pct
			if x.has {
				hb |= 1 << n
			}
			continue
		}
		r.i = save
		break
	}
	if n == 0 {
		return false
	}
	*v, *num = quad(px, n), quadBits(nb, n)
	if pct != nil {
		*pct, *auto, *hasPct = quad(pc, n), quadBits(ab, n), quadBits(hb, n)
	}
	return true
}

// imageRepeat reads a border-image-repeat: one or two rules.
func imageRepeat(r *reader, b *BorderImage) bool {
	rule := func() (uint8, bool) {
		for i, w := range [...]string{"stretch", "repeat", "round", "space"} {
			if r.keyword(w) {
				return uint8(i), true
			}
		}
		return 0, false
	}
	h, ok := rule()
	if !ok {
		return false
	}
	v, ok := rule()
	if !ok {
		v = h
	}
	b.Repeat = [2]uint8{h, v}
	return true
}

// quad is the four sides n values give, as margin's do.
func quad(v [4]float32, n int) [4]float32 {
	switch n {
	case 1:
		return [4]float32{v[0], v[0], v[0], v[0]}
	case 2:
		return [4]float32{v[0], v[1], v[0], v[1]}
	case 3:
		return [4]float32{v[0], v[1], v[2], v[1]}
	}
	return v
}

// quadBits is quad for a bit per side.
func quadBits(b uint8, n int) uint8 {
	var v [4]float32
	for i := range 4 {
		v[i] = float32(b >> i & 1)
	}
	q, out := quad(v, n), uint8(0)
	for i := range 4 {
		if q[i] != 0 {
			out |= 1 << i
		}
	}
	return out
}

// columns reads column-count, column-width or columns.
func (a *applier) columns(p Prop, r *reader) bool {
	count, width := uint32(0), float32(Auto)
	var haveC, haveW bool
	l := a.lengths(a.emSize())
	for n := 0; !r.done(); n++ {
		if n == 2 {
			return false
		}
		if r.keyword("auto") {
			continue
		}
		if !haveC && p != pColumnWidth {
			if v, calc, ok := l.integer(r); ok {
				if v < 1 && !calc {
					return false
				}
				count, haveC = uint32(max(1, min(v, math.MaxUint16))), true
				continue
			}
		}
		if haveW || p == pColumnCount {
			return false
		}
		v, pct, ok := l.length(r)
		if !ok || pct || v < 0 {
			return false
		}
		width, haveW = v, true
	}
	x := a.ext()
	if p != pColumnWidth {
		x.Columns = count
	}
	if p != pColumnCount {
		x.ColumnWidth = width
	}
	return true
}

// columnRule reads column-rule or one of its longhands p.
func (a *applier) columnRule(p Prop, r *reader) bool {
	w, bs, c := float32(3), BorderNone, uint32(0)
	var haveW, haveS, haveC bool
	for !r.done() {
		if !haveW && p != pColumnRuleStyle && p != pColumnRuleColor {
			if v, ok := a.lineWidth(r); ok {
				w, haveW = v, true
				continue
			}
		}
		if !haveS && p != pColumnRuleWidth && p != pColumnRuleColor {
			if r.keyword("hidden") {
				bs, haveS = BorderNone, true
				continue
			}
			if v, ok := borderStyle(r); ok {
				bs, haveS = v, true
				continue
			}
		}
		if !haveC && p != pColumnRuleWidth && p != pColumnRuleStyle {
			if v, ok := a.borderColor(r); ok {
				c, haveC = v, true
				continue
			}
		}
		return false
	}
	if !haveW && !haveS && !haveC {
		return false
	}
	x := a.ext()
	if p == pColumnRule || p == pColumnRuleWidth {
		x.RuleWidth = w
	}
	if p == pColumnRule || p == pColumnRuleStyle {
		x.RuleStyle = bs
	}
	if p == pColumnRule || p == pColumnRuleColor {
		x.RuleColor = c
	}
	return true
}

// breakProp reads break-before, -after or -inside, or their page-break-
// aliases, as they break columns.
func (a *applier) breakProp(p Prop, r *reader) bool {
	w, ok := r.ident()
	if !ok || !r.done() {
		return false
	}
	inside := p == pBreakInside || p == pPageBreakInside
	legacy := p >= pPageBreakBefore
	var k BreakKind
	switch {
	case equalFold(w, "auto"), equalFold(w, "avoid-page"):
	case equalFold(w, "avoid"):
		k = BreakAvoid
	case equalFold(w, "avoid-column"):
		if legacy {
			return false
		}
		k = BreakAvoid
	case inside:
		return false
	case !legacy && (equalFold(w, "column") || equalFold(w, "always") || equalFold(w, "all")):
		k = BreakColumn
	case equalFold(w, "page"), equalFold(w, "left"), equalFold(w, "right"), equalFold(w, "recto"), equalFold(w, "verso"):
		if legacy && (equalFold(w, "page") || equalFold(w, "recto") || equalFold(w, "verso")) {
			return false
		}
	case legacy && equalFold(w, "always"):
	default:
		return false
	}
	x := a.ext()
	switch p {
	case pBreakBefore, pPageBreakBefore:
		x.BreakBefore = k
	case pBreakAfter, pPageBreakAfter:
		x.BreakAfter = k
	default:
		x.BreakInside = k
	}
	return true
}

// outline reads outline or one of its longhands p: outline-style takes
// auto as well as the border styles but not hidden, and outline-color
// invert, drawn as currentColor.
func (a *applier) outline(p Prop, r *reader) bool {
	w, bs, c := float32(3), BorderNone, uint32(0)
	var haveW, haveS, haveC bool
	var ex ExactColor
	var exOK bool
	for !r.done() {
		if !haveW && p != pOutlineStyle && p != pOutlineColor {
			if v, ok := a.lineWidth(r); ok {
				w, haveW = v, true
				continue
			}
		}
		if !haveS && p != pOutlineWidth && p != pOutlineColor {
			if r.keyword("auto") {
				bs, haveS = BorderAuto, true
				continue
			}
			if t := r.peek(); t.Kind == css.Ident && equalFold(r.text(t), "hidden") {
				return false
			}
			if v, ok := borderStyle(r); ok {
				bs, haveS = v, true
				continue
			}
		}
		if !haveC && p != pOutlineWidth && p != pOutlineStyle {
			if r.keyword("invert") {
				haveC = true
				continue
			}
			if v, ok := a.borderColor(r); ok {
				c, haveC = v, true
				ex, exOK = a.took(false)
				continue
			}
		}
		return false
	}
	if !haveW && !haveS && !haveC {
		return false
	}
	x := a.ext()
	if p == pOutline || p == pOutlineWidth {
		x.OutlineWidth = w
	}
	if p == pOutline || p == pOutlineStyle {
		x.OutlineStyle = bs
	}
	if p == pOutline || p == pOutlineColor {
		x.OutlineColor = c
		a.putExact(ExactOutline, ex, exOK)
	}
	return true
}

const maxShadows = 16

// boxShadow reads box-shadow into the Ext record.
func (a *applier) boxShadow(r *reader) bool {
	ref, ok := a.shadows(r, false)
	if ok {
		a.ext().Shadow = ref
	}
	return ok
}

// transform reads none or a list of transform functions, multiplying
// them into a 2D matrix. Of the 3D functions, rotations about x or y
// flatten to scales and the others to nothing, as without perspective.
func (a *applier) transform(r *reader) bool {
	x := a.x
	if x.Space&TransformAttr != 0 {
		x = a.ext()
		x.Space &^= TransformAttr
	}
	if r.keyword("none") {
		if !r.done() {
			return false
		}
		if x.Transform&TransformFn != 0 || x.T3 != 0 || x.TList != 0 {
			x = a.ext()
			x.Transform &^= TransformFn
			x.Linear, x.TE, x.TF, x.ListProg, x.T3, x.TList = initialExt.Linear, [3]float32{}, [3]float32{}, [2]ProgTerm{}, 0, 0
		}
		return true
	}
	l := a.lengths(a.emSize())
	lin := [4]float64{1, 0, 0, 1}
	var te, tf [3]float64
	// apply multiplies the matrix so far by n, translated by tx, ty.
	apply := func(n [4]float64, tx, ty [3]float64) {
		p := func(a, b float64) float64 { return float64(a * b) }
		for k := range 3 {
			te[k] += p(lin[0], tx[k]) + p(lin[2], ty[k])
			tf[k] += p(lin[1], tx[k]) + p(lin[3], ty[k])
		}
		lin = [4]float64{p(lin[0], n[0]) + p(lin[2], n[1]), p(lin[1], n[0]) + p(lin[3], n[1]),
			p(lin[0], n[2]) + p(lin[2], n[3]), p(lin[1], n[2]) + p(lin[3], n[3])}
	}
	id := [4]float64{1, 0, 0, 1}
	var terms [2]ProgTerm
	nterms := 0
	// text is the list as Chrome's computed style map gives it, each
	// function in its 2D or 3D form, lengths in px or percent unzoomed and
	// angles in degrees; it is not kept if a translation is not linear.
	var buf [384]byte
	text := buf[:0]
	keep := a.arena != nil
	z := a.zoom
	if z == 0 {
		z = 1
	}
	var lv lenPct
	fn := func(name string, args ...targ) {
		if len(text) > 0 {
			text = append(text, ' ')
		}
		text = append(text, name...)
		text = append(text, '(')
		for i, v := range args {
			if i > 0 {
				text = append(text, ", "...)
			}
			text = v.append(text, z)
		}
		text = append(text, ')')
	}
	nm := func(v float64) targ { return targ{kind: targNum, v: v} }
	deg := func(v float64) targ { return targ{kind: targDeg, v: v} }
	px := func(v float32) targ { return targ{kind: targLen, l: lenPct{px: v}} }
	lp := func(v lenPct) targ { return targ{kind: targLen, l: v} }
	// length reads a translation along axis: px, or a percentage of the
	// border box's width or height, or a calculation of them that is
	// neither, kept as a term moving e and f by the factors the matrix so
	// far gives it.
	length := func(args *reader, axis int) ([3]float64, bool) {
		v, ok := l.lengthPct(args, a.arena != nil)
		lv = v
		var t [3]float64
		if ok && v.prog != nil {
			keep = false
			if nterms == len(terms) {
				return t, false
			}
			terms[nterms] = ProgTerm{Prog: a.internProg(v.prog), Axis: uint32(axis),
				K: [2]float32{clampF(lin[2*axis]), clampF(lin[2*axis+1])}}
			nterms++
			return t, true
		}
		t[0], t[1+axis] = float64(v.px), float64(v.pct)/100
		return t, ok
	}
	factor := func(args *reader) (float64, bool) {
		if t := args.peek(); t != nil && t.Kind == css.Percentage {
			args.i++
			return t.Num / 100, true
		}
		return l.number(args)
	}
	numbers := func(args *reader, m []float64) bool {
		for i := range m {
			if i > 0 && !args.comma() {
				return false
			}
			v, ok := l.number(args)
			if !ok {
				return false
			}
			m[i] = v
		}
		return true
	}
	// The functions are kept as they are too, for a list with a 3D one.
	var fns [maxT3]T3Fn
	is3D := false
	n := 0
	push := func(k uint32, v ...float64) {
		if n <= len(fns) {
			fns[n-1].Kind = k
			for i, f := range v {
				fns[n-1].V[i] = float32(clampF(f))
			}
		}
	}
	for !r.done() {
		name, args, ok := r.function()
		if !ok {
			return false
		}
		n++
		var zero [3]float64
		switch {
		case equalFold(name, "translate"), equalFold(name, "translatex"):
			tx, ok := length(&args, 0)
			if !ok {
				return false
			}
			lx, ly := lv, lenPct{}
			var ty [3]float64
			if equalFold(name, "translate") && args.comma() {
				if ty, ok = length(&args, 1); !ok {
					return false
				}
				ly = lv
			}
			fn("translate", lp(lx), lp(ly))
			apply(id, tx, ty)
			push(T3Translate, tx[0], ty[0], 0, tx[1], ty[2])
		case equalFold(name, "translatey"):
			ty, ok := length(&args, 1)
			if !ok {
				return false
			}
			fn("translate", px(0), lp(lv))
			apply(id, zero, ty)
			push(T3Translate, 0, ty[0], 0, 0, ty[2])
		case equalFold(name, "translate3d"):
			tx, ok1 := length(&args, 0)
			if !ok1 || !args.comma() {
				return false
			}
			lx := lv
			ty, ok2 := length(&args, 1)
			if !ok2 || !args.comma() {
				return false
			}
			tz, p, ok := l.length(&args)
			if !ok || p {
				return false
			}
			fn("translate3d", lp(lx), lp(lv), px(tz))
			apply(id, tx, ty)
			push(T3Translate, tx[0], ty[0], float64(tz), tx[1], ty[2])
			is3D = is3D || tz != 0
		case equalFold(name, "translatez"):
			tz, p, ok := l.length(&args)
			if !ok || p {
				return false
			}
			fn("translate3d", px(0), px(0), px(tz))
			push(T3Translate, 0, 0, float64(tz))
			is3D = is3D || tz != 0
		case equalFold(name, "scale"), equalFold(name, "scalex"), equalFold(name, "scaley"), equalFold(name, "scale3d"):
			sx, ok := factor(&args)
			if !ok {
				return false
			}
			sy := sx
			switch {
			case equalFold(name, "scalex"):
				sy = 1
			case equalFold(name, "scaley"):
				sx, sy = 1, sx
			case equalFold(name, "scale3d"):
				if !args.comma() {
					return false
				}
				if sy, ok = factor(&args); !ok || !args.comma() {
					return false
				}
				var sz float64
				if sz, ok = factor(&args); !ok {
					return false
				}
				push(T3Scale, sx, sy, sz)
				fn("scale3d", nm(sx), nm(sy), nm(sz))
				is3D = is3D || sz != 1
			default:
				if args.comma() {
					if sy, ok = factor(&args); !ok {
						return false
					}
				}
			}
			apply([4]float64{sx, 0, 0, sy}, zero, zero)
			if !equalFold(name, "scale3d") {
				push(T3Scale, sx, sy, 1)
				fn("scale", nm(sx), nm(sy))
			}
		case equalFold(name, "scalez"):
			sz, ok := factor(&args)
			if !ok {
				return false
			}
			push(T3Scale, 1, 1, sz)
			fn("scale3d", nm(1), nm(1), nm(sz))
			is3D = is3D || sz != 1
		case equalFold(name, "rotate"), equalFold(name, "rotatez"):
			t, ok := a.angle(&args)
			if !ok {
				return false
			}
			s, c := SinCosDegrees(t)
			apply([4]float64{c, s, -s, c}, zero, zero)
			push(T3Rotate, 0, 0, 1, t)
			if equalFold(name, "rotate") {
				fn("rotate", deg(t))
			} else {
				fn("rotate3d", nm(0), nm(0), nm(1), deg(t))
			}
		case equalFold(name, "rotatex"), equalFold(name, "rotatey"):
			t, ok := a.angle(&args)
			if !ok {
				return false
			}
			c := math.Cos(t * math.Pi / 180)
			if equalFold(name, "rotatex") {
				apply([4]float64{1, 0, 0, c}, zero, zero)
				push(T3Rotate, 1, 0, 0, t)
				fn("rotate3d", nm(1), nm(0), nm(0), deg(t))
			} else {
				apply([4]float64{c, 0, 0, 1}, zero, zero)
				push(T3Rotate, 0, 1, 0, t)
				fn("rotate3d", nm(0), nm(1), nm(0), deg(t))
			}
			is3D = true
		case equalFold(name, "rotate3d"):
			var v [3]float64
			if !numbers(&args, v[:]) || !args.comma() {
				return false
			}
			t, ok := a.angle(&args)
			if !ok {
				return false
			}
			fn("rotate3d", nm(v[0]), nm(v[1]), nm(v[2]), deg(t))
			if v[0] == 0 && v[1] == 0 && v[2] != 0 {
				if v[2] < 0 {
					t = -t
				}
				s, c := SinCosDegrees(t)
				apply([4]float64{c, s, -s, c}, zero, zero)
				push(T3Rotate, 0, 0, 1, t)
			} else {
				push(T3Rotate, v[0], v[1], v[2], t)
				is3D = true
			}
		case equalFold(name, "skew"), equalFold(name, "skewx"), equalFold(name, "skewy"):
			ax, ok := a.angle(&args)
			if !ok {
				return false
			}
			ay := 0.0
			switch {
			case equalFold(name, "skewy"):
				ax, ay = 0, ax
				fn("skewY", deg(ay))
			case equalFold(name, "skewx"):
				fn("skewX", deg(ax))
			default:
				if args.comma() {
					if ay, ok = a.angle(&args); !ok {
						return false
					}
				}
				fn("skew", deg(ax), deg(ay))
			}
			apply([4]float64{1, math.Tan(ay * math.Pi / 180), math.Tan(ax * math.Pi / 180), 1}, zero, zero)
			push(T3Skew, ax, ay)
		case equalFold(name, "matrix"):
			var m [6]float64
			if !numbers(&args, m[:]) {
				return false
			}
			apply([4]float64{m[0], m[1], m[2], m[3]}, [3]float64{m[4]}, [3]float64{m[5]})
			fn("matrix", nm(m[0]), nm(m[1]), nm(m[2]), nm(m[3]), nm(m[4]), nm(m[5]))
			push(T3Matrix, m[0], m[1], 0, 0, m[2], m[3], 0, 0, 0, 0, 1, 0, m[4], m[5], 0, 1)
		case equalFold(name, "matrix3d"):
			var m [16]float64
			if !numbers(&args, m[:]) {
				return false
			}
			apply([4]float64{m[0], m[1], m[4], m[5]}, [3]float64{m[12]}, [3]float64{m[13]})
			var vs [16]targ
			for i, v := range m {
				vs[i] = nm(v)
			}
			fn("matrix3d", vs[:]...)
			push(T3Matrix, m[:]...)
			is3D = is3D || m[2] != 0 || m[3] != 0 || m[6] != 0 || m[7] != 0 || m[8] != 0 || m[9] != 0 ||
				m[10] != 1 || m[11] != 0 || m[14] != 0 || m[15] != 1
		case equalFold(name, "perspective"):
			d, p, ok := l.length(&args)
			switch {
			case ok && !p && d >= 0:
				push(T3Persp, float64(max(d, 1)))
				fn("perspective", px(d))
				is3D = true
			case !ok && args.keyword("none"):
				push(T3Persp, 0)
				fn("perspective", targ{kind: targNone})
			default:
				return false
			}
		default:
			return false
		}
		if !args.done() {
			return false
		}
	}
	if n == 0 || is3D && nterms > 0 {
		return false
	}
	x = a.ext()
	x.Transform |= TransformFn
	x.ListProg = terms
	x.T3, x.TList = 0, 0
	if keep {
		x.TList = a.text(text)
	}
	if is3D && n <= len(fns) && a.arena != nil {
		size := uint32(unsafe.Sizeof(T3Fn{}))
		x.T3 = a.alloc(4 + uint32(n)*size)
		m := a.arena.Memory()
		m.SetU32(x.T3, uint32(n))
		copy(unsafe.Slice((*T3Fn)(m.Ptr(x.T3+4)), n), fns[:n])
		x.T3 = a.kept(x.T3, 4+uint32(n)*size)
	}
	for i, v := range lin {
		x.Linear[i] = max(-1e7, min(1e7, v))
	}
	for k := range 3 {
		x.TE[k], x.TF[k] = clampF(te[k]), clampF(tf[k])
	}
	return true
}

// rotate reads none, or an angle with, before or after it, an axis: x,
// y, z or three numbers.
func (a *applier) rotate(r *reader) bool {
	t, ok := 0.0, true
	var axis [3]float64
	none := r.keyword("none")
	if !none {
		l := a.lengths(a.emSize())
		readAxis := func() bool {
			switch {
			case r.keyword("x"):
				axis = [3]float64{1, 0, 0}
			case r.keyword("y"):
				axis = [3]float64{0, 1, 0}
			case r.keyword("z"):
			default:
				v := r.peek()
				if v == nil || v.Kind != css.Number {
					return true
				}
				for i := range axis {
					var ok bool
					if axis[i], ok = l.number(r); !ok {
						return false
					}
				}
				if axis == [3]float64{} {
					return false
				}
			}
			return true
		}
		at := r.i
		if ok = readAxis(); ok && r.i > at {
			t, ok = a.angle(r)
		} else {
			r.i, axis = at, [3]float64{}
			if t, ok = a.angle(r); ok {
				ok = readAxis()
			}
		}
		if !ok {
			return false
		}
		if axis[0] == 0 && axis[1] == 0 {
			if axis[2] < 0 {
				t = -t
			}
			axis = [3]float64{}
		}
	}
	if !r.done() {
		return false
	}
	x := a.ext()
	x.Transform |= TransformRotate
	if none {
		x.Transform &^= TransformRotate
	}
	x.Rotate = float32(math.Mod(t, 360))
	x.RotAxis = [3]float32{float32(axis[0]), float32(axis[1]), float32(axis[2])}
	return true
}

// scale reads none, or one to three numbers or percentages: x, y
// (x if missing) and z.
func (a *applier) scale(r *reader) bool {
	sc := [3]float32{1, 1, 1}
	none := r.keyword("none")
	if !none {
		l := a.lengths(a.emSize())
		n := 0
		for ; n < 3 && !r.done(); n++ {
			var v float64
			if t := r.peek(); t.Kind == css.Percentage {
				r.i++
				v = t.Num / 100
			} else if f, ok := l.number(r); ok {
				v = f
			} else {
				return false
			}
			sc[n] = clampF(v)
		}
		if n == 0 {
			return false
		}
		if n == 1 {
			sc[1] = sc[0]
		}
	}
	if !r.done() {
		return false
	}
	x := a.ext()
	x.Transform |= TransformScale
	if none {
		x.Transform &^= TransformScale
	}
	x.Scale, x.ScaleZ = [2]float32{sc[0], sc[1]}, sc[2]
	return true
}

// transformOrigin reads one to three positions: x and y as lengths,
// percentages or keywords (top and bottom place y even first), and a z
// length.
func (a *applier) transformOrigin(r *reader) bool {
	px, pct, z, pcts, ok := a.origin(r, 3)
	if ok {
		x := a.ext()
		x.Origin, x.OriginPct, x.OriginZ = px, pct, z
		x.OriginPcts = x.OriginPcts&^3 | pcts
	}
	return ok
}

// origin reads up to max positions of transformOrigin.
func (a *applier) origin(r *reader, most int) (px, pct [2]float32, z float32, pcts uint8, ok bool) {
	px, pct, pcts = [2]float32{}, [2]float32{50, 50}, 3
	l := a.lengths(a.emSize())
	set := [2]bool{}
	n := 0
	for ; n < most && !r.done(); n++ {
		if n == 2 {
			v, p, ok := l.length(r)
			if !ok || p {
				return px, pct, 0, 0, false
			}
			z = clampF(float64(v))
			continue
		}
		if w, ok := r.ident(); ok {
			axis, v := -1, float32(0)
			switch {
			case equalFold(w, "left"):
				axis, v = 0, 0
			case equalFold(w, "right"):
				axis, v = 0, 100
			case equalFold(w, "top"):
				axis, v = 1, 0
			case equalFold(w, "bottom"):
				axis, v = 1, 100
			case equalFold(w, "center"):
				axis, v = n, 50
				if set[axis] {
					axis = 1 - axis
				}
			default:
				return px, pct, 0, 0, false
			}
			if set[axis] {
				return px, pct, 0, 0, false
			}
			set[axis] = true
			px[axis], pct[axis] = 0, v
			continue
		}
		axis := n
		if set[axis] {
			return px, pct, 0, 0, false
		}
		v, ok := l.lengthPct(r, false)
		if !ok {
			return px, pct, 0, 0, false
		}
		set[axis] = true
		px[axis], pct[axis] = v.px, v.pct
		if !v.has {
			pcts &^= 1 << axis
		}
	}
	return px, pct, z, pcts, n > 0 && r.done()
}

// translate reads none, or one or two lengths or percentages and a
// length for z, which is dropped.
func (a *applier) translate(r *reader) bool {
	var px, pct [2]float32
	var prog [2]pagemem.Ref
	var z float32
	none := r.keyword("none")
	if !none {
		l := a.lengths(a.emSize())
		n := 0
		for ; n < 3 && !r.done(); n++ {
			v, ok := l.lengthPct(r, a.arena != nil)
			if !ok || n == 2 && v.has {
				return false
			}
			if n < 2 {
				px[n], pct[n] = v.px, v.pct
				if v.prog != nil {
					pct[n], prog[n] = 0, a.internProg(v.prog)
				}
			} else {
				z = v.px
			}
		}
		if n == 0 {
			return false
		}
	}
	if !r.done() {
		return false
	}
	x := a.ext()
	x.Transform |= TransformMove
	if none {
		x.Transform &^= TransformMove
	}
	x.Move, x.MovePct, x.MoveProg, x.MoveZ = px, pct, prog, z
	return true
}

// shadows reads none or a list of shadows: two to four lengths for the
// offsets, blur and spread, with inset and a color before or after them;
// for text, two or three lengths and no inset. It returns the list's
// record (see Ext.Shadow), 0 for none.
func (a *applier) shadows(r *reader, text bool) (pagemem.Ref, bool) {
	if r.keyword("none") {
		return 0, r.done()
	}
	var list [maxShadows]Shadow
	n := 0
	l := a.lengths(a.emSize())
	for {
		sh := Shadow{Color: a.currentColor()}
		var v [4]float32
		nv, haveC := 0, false
		for t := r.peek(); t != nil && t.Kind != css.Comma; t = r.peek() {
			switch {
			case !text && sh.Inset == 0 && r.keyword("inset"):
				sh.Inset = 1
				continue
			case !haveC:
				if c, current, ok := l.color(r); ok {
					if !current {
						sh.Color = c
					}
					haveC = true
					continue
				}
			}
			// The lengths come together.
			if nv > 0 {
				return 0, false
			}
			most := 4
			if text {
				most = 3
			}
			for nv < most {
				x, pct, ok := l.length(r)
				if !ok {
					break
				}
				if pct || nv == 2 && x < 0 {
					return 0, false
				}
				v[nv] = x
				nv++
			}
			if nv < 2 {
				return 0, false
			}
		}
		if nv < 2 {
			return 0, false
		}
		sh.X, sh.Y, sh.Blur, sh.Spread = v[0], v[1], v[2], v[3]
		if n < len(list) {
			list[n] = sh
			n++
		}
		if r.done() {
			break
		}
		if !r.comma() {
			return 0, false
		}
	}
	if a.arena == nil {
		return 0, true
	}
	size := uint32(unsafe.Sizeof(Shadow{}))
	ref := a.alloc(4 + uint32(n)*size)
	m := a.arena.Memory()
	m.SetU32(ref, uint32(n))
	copy(unsafe.Slice((*Shadow)(m.Ptr(ref+4)), n), list[:n])
	return a.kept(ref, 4+uint32(n)*size), true
}

func (a *applier) size(p Prop, r *reader) bool {
	slot := SlotWidth + int(p-pWidth)
	var v float32
	var autoMinimum bool
	if w, ok := r.ident(); ok {
		switch {
		case equalFold(w, "auto") && p != pMaxWidth && p != pMaxHeight,
			equalFold(w, "none") && (p == pMaxWidth || p == pMaxHeight):
			v = Auto
			if p == pMinWidth || p == pMinHeight {
				v, autoMinimum = 0, true
			}
		case equalFold(w, "fit-content"), equalFold(w, "max-content"), equalFold(w, "min-content"),
			equalFold(w, "-webkit-fit-content"), equalFold(w, "-moz-fit-content"), equalFold(w, "stretch"),
			equalFold(w, "-webkit-fill-available"):
			a.intrinsic(p, slot, !equalFold(w, "stretch") && !equalFold(w, "-webkit-fill-available"))
			if p == pWidth || p == pMinWidth || p == pMaxWidth || p == pMinHeight {
				switch {
				case equalFold(w, "min-content"):
					a.ext().SizeKw[slot] = SizeMinContent
				case equalFold(w, "max-content"):
					a.ext().SizeKw[slot] = SizeMaxContent
				}
			}
			return true
		default:
			return false
		}
	} else if t := r.peek(); t.Kind == css.Function && equalFold(r.text(t), "fit-content") {
		r.function()
		a.intrinsic(p, slot, true)
		return true
	} else if t.Kind == css.Function && equalFold(r.text(t), "calc-size") {
		return a.calcSize(p, slot, r)
	} else {
		l := a.lengths(a.emSize())
		lp, ok := l.lengthPct(r, true)
		if !ok {
			return false
		}
		return a.sizeLen(p, slot, lp)
	}
	return a.setSize(p, slot, v, false, autoMinimum, lenPct{})
}

// calcSize sets sizing property p to the calc-size() at r. With a size
// keyword for basis, the property takes the keyword, and Ext.SizeFn the
// calculation, which layout runs on the size the keyword gives; a minimum
// keeps the size of a zero basis for where its automatic size is zero.
func (a *applier) calcSize(p Prop, slot int, r *reader) bool {
	save := r.i
	_, args, _ := r.function()
	l := a.lengths(a.emSize())
	l.prog = true
	kw, c, ok := l.calcSize(&args, 0)
	if !ok {
		r.i = save
		return false
	}
	if kw == nil {
		lp, ok := lenPctOf(c)
		if !ok || !a.sizeLen(p, slot, lp) {
			r.i = save
			return false
		}
		return true
	}
	kr := reader{mem: r.mem, t: kw}
	if name := r.text(&kw[0]); p == pMaxWidth || p == pMaxHeight || name[0] == '-' || !a.size(p, &kr) {
		r.i = save
		return false
	}
	if a.arena == nil {
		return true
	}
	var buf [3]uint32
	prog := c.prog
	if prog == nil {
		buf = [3]uint32{opPush, math.Float32bits(clampF(c.px)), math.Float32bits(clampF(c.pct))}
		prog = buf[:]
	}
	if len(prog) > maxProg || progDepth(prog) > maxStack {
		r.i = save
		return false
	}
	a.ext().SizeFn[slot] = a.internProg(prog)
	switch zero := max(RunCalc(prog, 0), 0); p {
	case pMinWidth:
		a.s.MinWidth = zero
	case pMinHeight:
		a.s.MinHeight = zero
	}
	return true
}

// sizeLen sets sizing property p to length-percentage lp.
func (a *applier) sizeLen(p Prop, slot int, lp lenPct) bool {
	lp, ok := lp.nonNegative()
	if !ok {
		return false
	}
	var v float32
	var pct bool
	var kept lenPct
	switch {
	case !lp.has:
		v = lp.px
	case lp.pure() && p != pMinHeight && p != pMaxHeight:
		v, pct = lp.pct, true
	default:
		// Kept in Ext; the field holds what applies when the
		// percentage can't be resolved.
		v, kept = Auto, lp
		if p == pMinWidth || p == pMinHeight {
			v = max(lp.px, 0) // the percentage of zero
		}
	}
	return a.setSize(p, slot, v, pct, false, kept)
}

func (a *applier) setSize(p Prop, slot int, v float32, pct, autoMinimum bool, kept lenPct) bool {
	s := a.s
	a.calc(slot, kept)
	set := func(dst *float32, flag uint32) {
		*dst = v
		a.setFlag(flag, pct)
	}
	if p == pMinWidth || p == pMinHeight {
		a.setFlag(autoMin(p), autoMinimum)
	}
	switch p {
	case pWidth:
		set(&s.Width, PctWidth)
		s.Flags &^= FitContent
	case pHeight:
		set(&s.Height, PctHeight)
	case pMinWidth:
		set(&s.MinWidth, PctMinWidth)
	case pMaxWidth:
		set(&s.MaxWidth, PctMaxWidth)
	case pMinHeight:
		s.MinHeight = v
	case pMaxHeight:
		s.MaxHeight = v
	}
	return true
}

// intrinsic sets sizing property p to an intrinsic size keyword, fit for
// content-sized or else stretch: a width that shrinks to fit or fills, a
// max-height of the content height, a min size as auto when content-sized,
// and a height or max-width as auto.
func (a *applier) intrinsic(p Prop, slot int, fit bool) {
	s := a.s
	a.calc(slot, lenPct{})
	switch p {
	case pWidth:
		s.Width = Auto
		s.Flags &^= PctWidth | FitContent
		if fit {
			s.Flags |= FitContent
		}
	case pHeight:
		s.Height = Auto
		s.Flags &^= PctHeight
		if fit {
			a.ext().FitHeight = true
		}
	case pMinWidth:
		s.MinWidth = 0
		s.Flags &^= PctMinWidth
		a.setFlag(AutoMinWidth, fit)
	case pMinHeight:
		s.MinHeight = 0
		a.setFlag(AutoMinHeight, fit)
	case pMaxWidth:
		s.MaxWidth = Auto
		s.Flags &^= PctMaxWidth
	case pMaxHeight:
		s.MaxHeight = Auto
		if fit {
			s.MaxHeight = MaxContent
		}
	}
}

func autoMin(p Prop) uint32 {
	if p == pMinWidth {
		return AutoMinWidth
	}
	return AutoMinHeight
}

func (a *applier) inset(side int, r *reader) bool {
	s := a.s
	auto, pctFlag := uint32(AutoTop)<<side, uint32(PctTop)<<side
	if r.keyword("auto") {
		s.Inset[side] = 0
		s.Flags = s.Flags&^pctFlag | auto
		a.calc(SlotInset+side, lenPct{})
		return true
	}
	l := a.lengths(a.emSize())
	v, ok := l.lengthPct(r, true)
	if !ok {
		return false
	}
	s.Flags &^= auto
	if v.pure() {
		s.Inset[side] = v.pct
		s.Flags |= pctFlag
		a.calc(SlotInset+side, lenPct{})
		return true
	}
	s.Inset[side] = v.px
	s.Flags &^= pctFlag
	a.calc(SlotInset+side, v)
	return true
}

func overflow(r *reader) (uint8, bool) {
	w, ok := r.ident()
	if !ok {
		return 0, false
	}
	switch {
	case equalFold(w, "visible"):
		return OverflowVisible, true
	case equalFold(w, "hidden"):
		return OverflowHidden, true
	case equalFold(w, "clip"):
		return OverflowClip, true
	case equalFold(w, "scroll"):
		return OverflowScroll, true
	case equalFold(w, "auto"), equalFold(w, "overlay"):
		return OverflowAuto, true
	}
	return 0, false
}

// background sets every background longhand: the color from the final
// layer, the images from all, and position, size, repeat, origin and clip
// from the top one.
func (a *applier) background(r *reader) bool {
	var ls [8]bgLayer
	var refs [8]pagemem.Ref
	var bgEx ExactColor
	var bgExOK bool
	n := 0
	color := uint32(0)
	for {
		var l bgLayer
		if !a.bgLayer(r, &l) {
			return false
		}
		if n < len(refs) {
			refs[n], ls[n] = l.image, l
		}
		n++
		last := r.done()
		if l.colorSet {
			if !last {
				return false
			}
			color = l.color
			bgEx, bgExOK = l.exact, l.exactOK
		}
		if last {
			break
		}
		if !r.comma() {
			return false
		}
	}
	s := a.s
	s.BgImage = a.layers(refs[:min(n, len(refs))])
	s.Background = color
	a.putExact(ExactBackground, bgEx, bgExOK)
	top, ex := &ls[0], a.ext()
	ex.BgPos, ex.BgPosPct, ex.BgSize, ex.BgSizePct = top.pos, top.pct, top.size, top.sizePct
	ex.BgFlags = top.flags
	items := a.bgItems(ls[:min(n, len(ls))])
	ex.BgLists = [4]pagemem.Ref{items, items, items, items}
	return true
}

// bgLayer reads one layer of the background shorthand: its components in
// any order, up to a comma.
func (a *applier) bgLayer(r *reader, l *bgLayer) bool {
	lens := a.lengths(a.emSize())
	got := false
	for !r.done() {
		t := r.peek()
		if t.Kind == css.Comma {
			break
		}
		got = true
		if !l.imageSet && (t.Kind == css.URL || t.Kind == css.Function || t.Kind == css.Ident && equalFold(r.text(t), "none")) {
			save := r.i
			if ref, ok := a.imageValue(r); ok {
				l.image, l.imageSet = ref, true
				continue
			}
			r.i = save
		}
		if !l.posSet {
			save := r.i
			if a.bgPosition(r, l, true) {
				if r.delim('/') && !a.bgSize(r, l) {
					return false
				}
				continue
			}
			r.i = save
			l.posSet = false
		}
		if !l.repeatSet {
			save, flags := r.i, l.flags
			if readRepeat(r, l) {
				continue
			}
			r.i, l.flags, l.repeatSet = save, flags, false
		}
		if !l.attachment && readAttachment(r, l) {
			continue
		}
		if !l.clipSet {
			save, flags := r.i, l.flags
			if !l.originSet {
				if bgBox(r, l, false) {
					r.i = save
					bgBox(r, l, true)
					l.clipSet = false
					continue
				}
			} else if bgBox(r, l, true) {
				continue
			}
			r.i, l.flags = save, flags
		}
		if !l.colorSet {
			if c, current, ok := lens.color(r); ok {
				if current {
					c = a.currentColor()
				}
				l.color, l.colorSet = c, true
				l.exact, l.exactOK = a.took(current)
				continue
			}
		}
		return false
	}
	return got
}

var systemFonts = [...]string{"caption", "icon", "menu", "message-box", "small-caption", "status-bar"}

func (a *applier) font(r *reader) bool {
	s := a.s
	if w, ok := r.ident(); ok && r.done() {
		for _, f := range systemFonts {
			if equalFold(w, f) {
				s.Size = ControlSize
				s.FontBits = s.FontBits&^fontKeyword | FontAbsSize
				a.sizeKeyword = false
				a.sizeMath = false
				a.setWeight(400)
				a.setItalic(false)
				a.setFamily(families{gen: GenSans, list: a.text([]byte("Arial"))})
				a.setStretch(100)
				if a.x.Paint.Variations != 0 {
					a.ext().Paint.Variations = 0
				}
				a.setFontVariants(0, 0, 0, 0)
				a.setVariants(0)
				s.LineHeight = 0
				s.Flags &^= LineHeightPx
				return true
			}
		}
		return false
	}
	r.i = 0
	weight, it, stretch := uint16(400), false, float32(100)
	var caps uint8
	n := 0
	for n < 4 {
		save := r.i
		if r.keyword("normal") {
			n++
			continue
		}
		if v, ok := fontStyle(r); ok {
			it = v
			n++
			continue
		}
		r.i = save
		if r.keyword("small-caps") {
			caps = CapsSmall
			n++
			continue
		}
		if t := r.peek(); t != nil && (t.Kind == css.Ident || t.Kind == css.Number) {
			if w, ok := a.fontWeight(r); ok {
				weight = w
				n++
				continue
			}
			r.i = save
		}
		if v, ok := stretchKeyword(r); ok {
			stretch = v
			n++
			continue
		}
		break
	}
	saved := *s
	if !a.fontSize(r) {
		*s = saved
		return false
	}
	lhSet := false
	if r.delim('/') {
		if !a.lineHeight(r) {
			*s = saved
			return false
		}
		lhSet = true
	}
	r.skip()
	start := r.i
	a.famAt = start
	fl, ok := fontFamily(r, a.families)
	if !ok || r.i == start {
		*s = saved
		return false
	}
	fl.list = a.familyList(r, start)
	a.setWeight(weight)
	a.setItalic(it)
	a.setFamily(fl)
	a.setStretch(stretch)
	if a.x.Paint.Variations != 0 {
		a.ext().Paint.Variations = 0
	}
	a.setFontVariants(caps, 0, 0, 0)
	a.setVariants(0)
	if !lhSet {
		s.LineHeight = 0
		s.Flags &^= LineHeightPx
	}
	return true
}

// validContent checks a content value: normal, none, or a list of strings,
// counters, attr(), quotes and images, with an optional "/ alt".
// validImageSet reports whether args are the options of an image-set():
// each an image, then a resolution and a type() in either order, if any.
func validImageSet(args reader) bool {
	for {
		img, res, typ := false, false, false
		for t := args.peek(); t != nil && t.Kind != css.Comma; t = args.peek() {
			switch {
			case !img && (t.Kind == css.String || t.Kind == css.URL):
				img = true
				args.i++
			case !res && t.Kind == css.Dimension:
				switch strings.ToLower(string(args.text(t))) {
				case "x", "dppx", "dpi", "dpcm":
				default:
					return false
				}
				res = true
				args.i++
			case t.Kind == css.Function && !typ && equalFold(args.text(t), "type"):
				typ = true
				args.function()
			case t.Kind == css.Function && !img:
				img = true
				args.function()
			default:
				return false
			}
		}
		if !img {
			return false
		}
		if !args.comma() {
			return args.done()
		}
	}
}

func validContent(r *reader) bool {
	if r.keyword("normal") || r.keyword("none") {
		return r.done()
	}
	n := 0
	for !r.done() {
		t := r.peek()
		switch t.Kind {
		case css.String, css.URL:
			r.i++
		case css.Ident:
			w := r.text(t)
			if !equalFold(w, "open-quote") && !equalFold(w, "close-quote") &&
				!equalFold(w, "no-open-quote") && !equalFold(w, "no-close-quote") {
				return false
			}
			r.i++
		case css.Function:
			name, args, _ := r.function()
			switch {
			case equalFold(name, "counter"), equalFold(name, "counters"):
				if _, ok := args.ident(); !ok {
					return false
				}
				if equalFold(name, "counters") {
					if !args.comma() {
						return false
					}
					if t := args.peek(); t == nil || t.Kind != css.String {
						return false
					}
					args.i++
				}
				if args.comma() {
					if _, ok := args.ident(); !ok {
						return false
					}
				}
				if !args.done() {
					return false
				}
			case equalFold(name, "attr"):
				if _, ok := args.ident(); !ok {
					return false
				}
			case equalFold(name, "image-set"), equalFold(name, "-webkit-image-set"):
				if !validImageSet(args) {
					return false
				}
			case equalFold(name, "url"), equalFold(name, "image"), equalFold(name, "linear-gradient"),
				equalFold(name, "radial-gradient"), equalFold(name, "conic-gradient"),
				equalFold(name, "repeating-linear-gradient"), equalFold(name, "repeating-radial-gradient"),
				equalFold(name, "repeating-conic-gradient"):
			default:
				return false
			}
		case css.Delim:
			if t.Ref != '/' || n == 0 {
				return false
			}
			r.i++
			for !r.done() {
				if t := r.peek(); t.Kind != css.String && !(t.Kind == css.Function && equalFold(r.text(t), "attr")) {
					return false
				}
				if r.peek().Kind == css.Function {
					r.function()
				} else {
					r.i++
				}
			}
			return true
		default:
			return false
		}
		n++
	}
	return n > 0
}

func validQuotes(r *reader) bool {
	if r.keyword("none") || r.keyword("auto") || r.keyword("match-parent") {
		return r.done()
	}
	n := 0
	for !r.done() {
		if r.peek().Kind != css.String {
			return false
		}
		r.i++
		n++
	}
	return n > 0 && n%2 == 0
}

func validCounters(r *reader, l *lengths) bool {
	if r.keyword("none") {
		return r.done()
	}
	n := 0
	for !r.done() {
		w, ok := r.ident()
		if !ok || equalFold(w, "none") || equalFold(w, "initial") || equalFold(w, "inherit") ||
			equalFold(w, "unset") || equalFold(w, "default") {
			return false
		}
		if t := r.peek(); t != nil && (t.Kind == css.Number || t.Kind == css.Function) {
			if _, _, ok := l.integer(r); !ok {
				return false
			}
		}
		n++
	}
	return n > 0
}

// radius reads one corner radius: px plus a percentage. A math function's
// negative result clamps to 0, when the radius is resolved if it has both.
func (a *applier) radius(r *reader) (px, pct float32, ok bool) {
	l := a.lengths(a.emSize())
	fn := r.peek().Kind == css.Function
	v, ok := l.lengthPct(r, false)
	if !ok || v.prog != nil || !fn && (v.px < 0 || v.pct < 0) {
		return 0, 0, false
	}
	if v.px <= 0 && v.pct <= 0 {
		return 0, 0, true
	}
	if v.pct == 0 || v.px == 0 {
		return max(v.px, 0), max(v.pct, 0), true
	}
	return v.px, v.pct, true
}

// borderRadius reads one to four horizontal radii, then optionally a slash
// and one to four vertical ones, each list expanding like margin's.
func (a *applier) borderRadius(r *reader) bool {
	var v, pct [2][4]float32
	var n [2]int
	for k := range 2 {
		for n[k] < 4 && !r.done() {
			if t := r.peek(); t.Kind == css.Delim && t.Ref == '/' {
				break
			}
			x, xp, ok := a.radius(r)
			if !ok {
				return false
			}
			v[k][n[k]], pct[k][n[k]] = x, xp
			n[k]++
		}
		if n[k] == 0 {
			return false
		}
		for _, q := range []*[4]float32{&v[k], &pct[k]} {
			switch n[k] {
			case 1:
				q[1], q[2], q[3] = q[0], q[0], q[0]
			case 2:
				q[2], q[3] = q[0], q[1]
			case 3:
				q[3] = q[1]
			}
		}
		if r.done() {
			if k == 0 {
				v[1], pct[1], n[1] = v[0], pct[0], n[0]
			}
			break
		}
		if t := r.peek(); k == 1 || t.Kind != css.Delim || t.Ref != '/' {
			return false
		}
		r.i++
	}
	x := a.ext()
	for i := range 4 {
		x.Radius[i] = [2]float32{v[0][i], v[1][i]}
		x.RadiusPct[i] = [2]float32{pct[0][i], pct[1][i]}
	}
	return true
}

// aspectRatio reads auto, a <ratio> (a width, then optionally a slash and
// a height), or both. A ratio with a zero term acts as auto.
func (a *applier) aspectRatio(r *reader) bool {
	auto, ratio := false, float32(-1)
	var wh [2]float32
	for !r.done() {
		if r.keyword("auto") {
			if auto {
				return false
			}
			auto = true
			continue
		}
		if ratio >= 0 {
			return false
		}
		num := func() (float64, bool) {
			l := a.lengths(a.emSize())
			if t := r.peek(); t != nil && t.Kind == css.Function {
				c, ok := l.math(r)
				return c.px, ok && c.typ == typNumber && c.px >= 0
			}
			t := r.peek()
			if t == nil || t.Kind != css.Number || t.Num < 0 {
				return 0, false
			}
			r.i++
			return t.Num, true
		}
		w, ok := num()
		if !ok {
			return false
		}
		h := 1.0
		if r.delim('/') {
			if h, ok = num(); !ok {
				return false
			}
		}
		ratio, wh = 0, [2]float32{float32(w), float32(h)}
		if w > 0 && h > 0 && !math.IsInf(w/h, 0) {
			ratio = float32(w / h)
		}
	}
	if !auto && ratio < 0 {
		return false
	}
	x := a.ext()
	x.Ratio, x.RatioAuto, x.RatioWH = max(ratio, 0), auto, wh
	return true
}

// urlRef reads a url() naming an element by id, which it keeps as a u32
// length and the id's bytes (see Server); 0 for a URL that names none.
func (a *applier) urlRef(r *reader) (ref pagemem.Ref, ok bool) {
	t := r.peek()
	var u []byte
	switch {
	case t != nil && t.Kind == css.URL:
		r.i++
		u = r.text(t)
	case t != nil && t.Kind == css.Function && equalFold(r.text(t), "url"):
		_, args, _ := r.function()
		s := args.peek()
		if s == nil || s.Kind != css.String {
			return 0, false
		}
		args.i++
		if !args.done() {
			return 0, false
		}
		u = args.text(s)
	default:
		return 0, false
	}
	if len(u) > 1 && u[0] == '#' && a.arena != nil {
		ref = a.alloc(4 + uint32(len(u)-1))
		m := a.arena.Memory()
		m.SetU32(ref, uint32(len(u)-1))
		copy(m.Slice(ref+4, uint32(len(u)-1)), u[1:])
		ref = a.kept(ref, 4+uint32(len(u)-1))
	}
	return ref, true
}

// appearances are the values of appearance: none, auto and the
// keywords that compute to auto.
var appearances = [...]string{"none", "auto", "textfield", "menulist-button", "searchfield", "textarea",
	"push-button", "slider-horizontal", "checkbox", "radio", "square-button", "menulist", "listbox",
	"meter", "progress-bar", "button"}

// ligatures applies font-variant-ligatures.
func (a *applier) ligatures(r *reader) bool {
	var v uint8
	switch {
	case r.keyword("normal"):
	case r.keyword("none"):
		v = LigNone
	default:
		for !r.done() {
			w, ok := r.ident()
			if !ok || !addLigature(&v, w) {
				return false
			}
		}
		if v == 0 {
			return false
		}
	}
	if !r.done() {
		return false
	}
	a.setFontVariants(a.s.Caps, v, a.x.Paint.Kerning, a.x.Paint.Features)
	return true
}

// addLigature adds font-variant-ligatures keyword w to v, reporting
// whether it is one whose group v doesn't set yet.
func addLigature(v *uint8, w []byte) bool {
	for i, names := range LigatureNames {
		for j, n := range names {
			if equalFold(w, n) {
				if *v>>(2*i)&3 != 0 {
					return false
				}
				*v |= uint8(j+1) << (2 * i)
				return true
			}
		}
	}
	return false
}

// addVariant adds keyword w of VariantProps[p] to v (see Paint.Variants),
// reporting whether it is one whose group v doesn't set yet.
func addVariant(v *uint32, p int, w []byte) bool {
	for g, kws := range VariantProps[p].Groups {
		for k, n := range kws {
			if equalFold(w, n) {
				shift, m := VariantBits(p, g)
				if *v&m != 0 {
					return false
				}
				*v |= uint32(k+1) << shift
				return true
			}
		}
	}
	return false
}

// variant applies VariantProps[p]: normal, or its keywords, each group's
// once.
func (a *applier) variant(r *reader, p int) bool {
	var v uint32
	if !r.keyword("normal") {
		for !r.done() {
			w, ok := r.ident()
			if !ok || !addVariant(&v, p, w) {
				return false
			}
		}
		if v == 0 {
			return false
		}
	}
	if !r.done() {
		return false
	}
	a.setVariants(a.x.Paint.Variants&^VariantMask(p) | v)
	return true
}

func (a *applier) setVariants(v uint32) {
	if a.x.Paint.Variants != v {
		a.ext().Paint.Variants = v
	}
	a.fontFeat()
}

// fontVariant applies the font-variant shorthand: normal, none, or
// keywords of its longhands, each group's once.
func (a *applier) fontVariant(r *reader) bool {
	var caps, lig uint8
	var vs uint32
	switch {
	case r.keyword("normal"):
	case r.keyword("none"):
		lig = LigNone
	default:
		capsSet := false
	words:
		for !r.done() {
			w, ok := r.ident()
			if !ok {
				return false
			}
			if addLigature(&lig, w) {
				continue
			}
			for i, n := range CapsNames[1:] {
				if equalFold(w, n) {
					if capsSet {
						return false
					}
					caps, capsSet = uint8(i+1), true
					continue words
				}
			}
			for p := range VariantProps {
				if addVariant(&vs, p, w) {
					continue words
				}
			}
			return false
		}
		if lig == 0 && !capsSet && vs == 0 {
			return false
		}
	}
	if !r.done() {
		return false
	}
	a.setFontVariants(caps, lig, a.x.Paint.Kerning, a.x.Paint.Features)
	a.setVariants(vs)
	return true
}

// featureSettings applies font-feature-settings: normal, or a list of
// four-character tags and their values, kept sorted by tag with the last
// value given each.
func (a *applier) featureSettings(r *reader) bool {
	if r.keyword("normal") {
		if !r.done() {
			return false
		}
		a.setFontVariants(a.s.Caps, a.x.Paint.Ligatures, a.x.Paint.Kerning, 0)
		return true
	}
	l := a.lengths(a.emSize())
	var list [64]FontFeature
	n := 0
	for {
		t := r.peek()
		if t == nil || t.Kind != css.String {
			return false
		}
		r.i++
		tag := r.text(t)
		if len(tag) != 4 {
			return false
		}
		var k uint32
		for _, c := range tag {
			if c < 0x20 || c > 0x7e {
				return false
			}
			k = k<<8 | uint32(c)
		}
		v := int32(1)
		if x, _, ok := l.integer(r); ok {
			v = int32(max(min(x, math.MaxInt32), math.MinInt32))
		} else if r.keyword("off") {
			v = 0
		} else {
			r.keyword("on")
		}
		i := 0
		for i < n && list[i].Tag < k {
			i++
		}
		switch {
		case i < n && list[i].Tag == k:
			list[i].Value = v
		case n == len(list):
			return false
		default:
			copy(list[i+1:n+1], list[i:n])
			list[i] = FontFeature{k, v}
			n++
		}
		if r.done() {
			break
		}
		if !r.comma() {
			return false
		}
	}
	if a.arena == nil {
		return true
	}
	size := 4 + 8*uint32(n)
	ref := a.alloc(size)
	m := a.arena.Memory()
	m.SetU32(ref, uint32(n))
	copy(unsafe.Slice((*FontFeature)(m.Ptr(ref+4)), n), list[:n])
	a.setFontVariants(a.s.Caps, a.x.Paint.Ligatures, a.x.Paint.Kerning, a.kept(ref, size))
	return true
}

// setFontVariants sets font-variant-caps, font-variant-ligatures,
// font-kerning and font-feature-settings, and from them whether kerning
// and common ligatures are off: font-feature-settings' kern and liga
// decide over the others.
func (a *applier) setFontVariants(caps, lig, kerning uint8, features pagemem.Ref) {
	if p := &a.x.Paint; p.Ligatures != lig || p.Kerning != kerning || p.Features != features {
		p = &a.ext().Paint
		p.Ligatures, p.Kerning, p.Features = lig, kerning, features
	}
	s := a.s
	s.Caps = caps
	noKern, noLiga := kerning == KerningNone, lig&3 == LigOff
	if features != 0 && a.arena != nil {
		for _, f := range FontFeatures(a.arena.Memory(), features) {
			switch f.Tag {
			case 'k'<<24 | 'e'<<16 | 'r'<<8 | 'n':
				noKern = f.Value == 0
			case 'l'<<24 | 'i'<<16 | 'g'<<8 | 'a':
				noLiga = f.Value == 0
			}
		}
	}
	s.FontBits = s.FontBits&^(FontNoKern|FontNoLiga) | FontNoKern*bit(noKern) | FontNoLiga*bit(noLiga)
	a.fontFeat()
}

// fontFeat sets the style's FontFeat from its Paint.
func (a *applier) fontFeat() {
	p := &a.x.Paint
	a.s.FontFeat = p.Ligatures>>2 != 0 || p.Variants != 0 || p.Features != 0
}

// stretchKeywords are font-stretch's keywords, narrowest first, and
// stretchPercents the widths they stand for.
var (
	stretchKeywords = [...]string{"ultra-condensed", "extra-condensed", "condensed", "semi-condensed", "normal",
		"semi-expanded", "expanded", "extra-expanded", "ultra-expanded"}
	stretchPercents = [...]float32{50, 62.5, 75, 87.5, 100, 112.5, 125, 150, 200}
)

// stretchKeyword reads a font-stretch keyword as a percentage.
func stretchKeyword(r *reader) (float32, bool) {
	t := r.peek()
	if t == nil || t.Kind != css.Ident {
		return 0, false
	}
	w := r.text(t)
	for i, k := range stretchKeywords {
		if equalFold(w, k) {
			r.i++
			return stretchPercents[i], true
		}
	}
	return 0, false
}

// fontStretch reads a font-stretch value, a keyword or a percentage not
// below zero, as a percentage.
func fontStretch(l *lengths, r *reader) (float32, bool) {
	if v, ok := stretchKeyword(r); ok {
		return v, true
	}
	t := r.peek()
	if t == nil {
		return 0, false
	}
	var v float64
	switch t.Kind {
	case css.Percentage:
		r.i++
		v = t.Num
	case css.Function:
		save := r.i
		c, ok := l.math(r)
		if !ok || c.typ != typLength || !c.hasPct || c.px != 0 || c.prog != nil {
			r.i = save
			return 0, false
		}
		v = c.pct
	default:
		return 0, false
	}
	if v < 0 {
		return 0, false
	}
	return clampF(v), true
}

// setStretch sets font-stretch, leaving Ext alone where it has it.
func (a *applier) setStretch(v float32) {
	if a.x.Paint.Stretch != v {
		a.ext().Paint.Stretch = v
	}
}

// variationSettings reads font-variation-settings: normal, or a list of
// four-character tags and their values, kept sorted by tag with the last
// value given each.
func (a *applier) variationSettings(l *lengths, r *reader) bool {
	if r.keyword("normal") {
		if !r.done() {
			return false
		}
		if a.x.Paint.Variations != 0 {
			a.ext().Paint.Variations = 0
		}
		return true
	}
	var list [64]FontVariation
	n := 0
	for {
		t := r.peek()
		if t == nil || t.Kind != css.String {
			return false
		}
		r.i++
		tag := r.text(t)
		if len(tag) != 4 {
			return false
		}
		var k uint32
		for _, c := range tag {
			if c < 0x20 || c > 0x7e {
				return false
			}
			k = k<<8 | uint32(c)
		}
		v, ok := l.number(r)
		if !ok {
			return false
		}
		i := 0
		for i < n && list[i].Tag < k {
			i++
		}
		switch {
		case i < n && list[i].Tag == k:
			list[i].Value = clampF(v)
		case n == len(list):
			return false
		default:
			copy(list[i+1:n+1], list[i:n])
			list[i] = FontVariation{k, clampF(v)}
			n++
		}
		if r.done() {
			break
		}
		if !r.comma() {
			return false
		}
	}
	if a.arena == nil {
		return true
	}
	size := 4 + 8*uint32(n)
	ref := a.alloc(size)
	m := a.arena.Memory()
	m.SetU32(ref, uint32(n))
	copy(unsafe.Slice((*FontVariation)(m.Ptr(ref+4)), n), list[:n])
	if ref = a.kept(ref, size); a.x.Paint.Variations != ref {
		a.ext().Paint.Variations = ref
	}
	return true
}

// bit is 1 for true.
func bit(b bool) uint8 {
	if b {
		return 1
	}
	return 0
}

// containerNames reads container-name's value: none or identifiers, the
// hashes of at most four kept, and the text of all.
func (a *applier) containerNames(r *reader) (names [4]uint32, text pagemem.Ref, ok bool) {
	if r.keyword("none") {
		return names, 0, true
	}
	var buf [256]byte
	b := buf[:0]
	n := 0
	for {
		t := r.peek()
		if t == nil || t.Kind != css.Ident {
			break
		}
		w := r.text(t)
		if equalFold(w, "none") || equalFold(w, "and") || equalFold(w, "or") || equalFold(w, "not") || equalFold(w, "default") {
			return names, 0, false
		}
		r.i++
		if n < len(names) {
			names[n] = css.HashExact(w)
		}
		if n > 0 {
			b = append(b, ' ')
		}
		b = append(b, w...)
		n++
	}
	if n == 0 {
		return names, 0, false
	}
	return names, a.text(b), true
}

// intrinsicSize reads one contain-intrinsic-size value: none, a length,
// or auto with either, which auto reports as 1.
func (l *lengths) intrinsicSize(r *reader) (float32, uint8, bool) {
	auto := uint8(0)
	if r.keyword("auto") {
		auto = 1
	}
	if r.keyword("none") {
		return Auto, auto, true
	}
	v, pct, ok := l.length(r)
	if !ok || pct || v < 0 {
		return 0, 0, false
	}
	return v, auto, true
}

// mathDepth reads math-depth: auto-add, add(<integer>) or an integer.
func (a *applier) mathDepth(r *reader) bool {
	l := a.lengths(a.emSize())
	d := float64(a.ps.MathDepth)
	if w, ok := r.ident(); ok {
		if !equalFold(w, "auto-add") || !r.done() {
			return false
		}
		if a.ps.Math&MathCompact != 0 {
			d++
		}
	} else if t := r.peek(); t != nil && t.Kind == css.Function && equalFold(r.text(t), "add") {
		_, args, _ := r.function()
		n, _, ok := l.integer(&args)
		if !ok || !args.done() || !r.done() {
			return false
		}
		d += max(min(n, math.MaxInt32), math.MinInt32)
	} else {
		n, _, ok := l.integer(r)
		if !ok || !r.done() {
			return false
		}
		d = max(min(n, math.MaxInt32), math.MinInt32)
	}
	a.s.MathDepth = int8(max(min(d, math.MaxInt8), math.MinInt8))
	return true
}
