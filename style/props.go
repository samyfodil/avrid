package style

import (
	"sync"

	"github.com/samyfodil/avrid/css"
	"github.com/samyfodil/avrid/pagemem"
)

// Prop identifies a supported property. Longhands come first; shorthands
// expand to them.
type Prop uint16

const (
	pNone Prop = iota
	pDisplay
	pColor
	pBackgroundColor
	pFontSize
	pFontWeight
	pFontStyle
	pFontFamily
	pLineHeight
	pTextAlign
	pTextDecorationLine
	pTextDecorationStyle
	pTextIndent
	pWhiteSpace
	pVerticalAlign
	pListStyleType
	pListStylePosition
	pVisibility
	pBoxSizing
	pBorderSpacing
	pMarginTop
	pMarginRight
	pMarginBottom
	pMarginLeft
	pPaddingTop
	pPaddingRight
	pPaddingBottom
	pPaddingLeft
	pBorderTopWidth
	pBorderRightWidth
	pBorderBottomWidth
	pBorderLeftWidth
	pBorderTopStyle
	pBorderRightStyle
	pBorderBottomStyle
	pBorderLeftStyle
	pBorderTopColor
	pBorderRightColor
	pBorderBottomColor
	pBorderLeftColor
	pWidth
	pHeight
	pMinWidth
	pMaxWidth
	pMinHeight
	pMaxHeight
	pFloat
	pClear
	pPosition
	pTop
	pRight
	pBottom
	pLeft
	pZIndex
	pOpacity
	pClip
	pLetterSpacing
	pWordSpacing
	pTextTransform
	pOverflowX
	pOverflowY
	pContent
	pQuotes
	pCounterReset
	pCounterIncrement
	pCounterSet
	pBorderTopLeftRadius
	pBorderTopRightRadius
	pBorderBottomRightRadius
	pBorderBottomLeftRadius
	pFlexDirection
	pFlexWrap
	pFlexGrow
	pFlexShrink
	pFlexBasis
	pOrder
	pJustifyContent
	pAlignItems
	pAlignSelf
	pAlignContent
	pRowGap
	pColumnGap
	pOutlineColor
	pOutlineStyle
	pOutlineWidth
	pOutlineOffset
	pBoxShadow
	pTextShadow
	pTransform
	pTranslate
	pRotate
	pScale
	pTransformOrigin
	pFilter
	pBackdropFilter
	pAspectRatio
	pObjectFit
	pObjectPosition
	pGridTemplateColumns
	pGridTemplateRows
	pGridAutoColumns
	pGridAutoRows
	pGridTemplateAreas
	pGridAutoFlow
	pGridColumnStart
	pGridColumnEnd
	pGridRowStart
	pGridRowEnd
	pJustifyItems
	pJustifySelf
	pFill
	pStroke
	pStrokeWidth
	pFillOpacity
	pStrokeOpacity
	pFillRule
	pStrokeLinecap
	pStrokeLinejoin
	pStrokeMiterlimit
	pStrokeDasharray
	pStrokeDashoffset
	pStopColor
	pStopOpacity
	pFloodColor
	pFloodOpacity
	pLightingColor
	pColorInterpFilters
	pTextAnchor
	pClipPath
	pClipRule
	pMarkerStart
	pMarkerMid
	pMarkerEnd
	pMaskImage
	pMaskType
	pVectorEffect
	pMaskPosition
	pMaskSize
	pMaskRepeat
	pMaskOrigin
	pMaskClip
	pMaskMode
	pMaskComposite
	pDominantBaseline
	pAlignmentBaseline
	pAccentColor
	pCaretColor
	pAppearance
	pResize
	pIsolation
	pContainerType
	pContainerName
	pContain
	pContainIntrinsicWidth
	pContainIntrinsicHeight
	pContentVisibility
	pTextOverflow
	pLineClamp
	pBoxOrient
	pAnimationName
	pAnimationDuration
	pAnimationTimingFunction
	pAnimationDelay
	pAnimationIterationCount
	pAnimationDirection
	pAnimationFillMode
	pAnimationPlayState
	pTransitionProperty
	pTransitionDuration
	pTransitionTimingFunction
	pTransitionDelay
	pTransitionBehavior
	pColorScheme
	pColumnCount
	pColumnWidth
	pColumnRuleColor
	pColumnRuleStyle
	pColumnRuleWidth
	pColumnFill
	pColumnSpan
	pBreakBefore
	pBreakAfter
	pBreakInside
	pOrphans
	pWidows
	pPerspective
	pPerspectiveOrigin
	pBackfaceVisibility
	pTransformStyle
	pTransformBox
	pWillChange
	// Parsed and ignored: they only exist so shorthands reset them and
	// @supports knows them.
	pTextDecorationColor
	pListStyleImage
	pBackgroundImage
	pBackgroundPosition
	pBackgroundSize
	pBackgroundRepeat
	pBackgroundAttachment
	pBackgroundOrigin
	pBackgroundClip
	pFontVariantCaps
	pFontStretch
	pBorderCollapse
	pCaptionSide
	pTableLayout
	pDirection
	pUnicodeBidi
	pCursor
	pPointerEvents
	pTextAlignLast
	pFontKerning
	pFontFeatureSettings
	pFontVariantLigatures
	pWritingMode
	pTextOrientation
	pMathStyle
	pMathShift
	pMathDepth
	pScrollbarWidth
	pScrollbarColor
	pTextWrapMode
	pTextWrapStyle
	pWhiteSpaceCollapse
	pFontVariationSettings
	pInteractivity
	pUserSelect
	// The longhands of VariantProps, in its order.
	pFontVariantNumeric
	pFontVariantEastAsian
	pFontVariantAlternates
	pFontVariantPosition
	pFontVariantEmoji
	pTextDecorationThickness
	pTextUnderlineOffset
	pScrollMarginTop
	pScrollMarginRight
	pScrollMarginBottom
	pScrollMarginLeft
	pScrollPaddingTop
	pScrollPaddingRight
	pScrollPaddingBottom
	pScrollPaddingLeft
	pOverscrollBehaviorX
	pOverscrollBehaviorY
	pBackgroundPositionX
	pBackgroundPositionY
	pMaskPositionX
	pMaskPositionY
	pBorderImageSource
	pBorderImageSlice
	pBorderImageWidth
	pBorderImageOutset
	pBorderImageRepeat
	pFontPalette
	pOverflowWrap
	pWordBreak
	pMixBlendMode
	pBackgroundBlendMode
	pZoom
	pScrollBehavior

	numLonghands
)

// Shorthands.
const (
	pMargin Prop = 512 + iota
	pPadding
	pBorder
	pBorderTop
	pBorderRight
	pBorderBottom
	pBorderLeft
	pBorderWidth
	pBorderStyle
	pBorderColor
	pBackground
	pMask
	pFont
	pListStyle
	pTextDecoration
	pOverflow
	pInset
	pMarginBlock
	pMarginInline
	pPaddingBlock
	pPaddingInline
	pInsetBlock
	pInsetInline
	pBorderBlock
	pBorderInline
	pBorderBlockWidth
	pBorderInlineWidth
	pBorderBlockStyle
	pBorderInlineStyle
	pBorderBlockColor
	pBorderInlineColor
	pBorderRadius
	pAll
	pFlex
	pFlexFlow
	pTextWrap
	pGap
	pOutline
	pGridTemplate
	pGrid
	pGridColumn
	pGridRow
	pGridArea
	pPlaceItems
	pPlaceSelf
	pPlaceContent
	pContainer
	pContainIntrinsicSize
	pAnimation
	pTransition
	pMarker
	pColumns
	pColumnRule
	pPageBreakBefore
	pPageBreakAfter
	pPageBreakInside
	pFontVariant
	pScrollMargin
	pScrollPadding
	pScrollMarginBlock
	pScrollMarginInline
	pScrollPaddingBlock
	pScrollPaddingInline
	pOverscrollBehavior
	pBorderImage
)

var propNames = map[string]Prop{
	"scroll-margin-top": pScrollMarginTop, "scroll-margin-right": pScrollMarginRight,
	"scroll-margin-bottom": pScrollMarginBottom, "scroll-margin-left": pScrollMarginLeft,
	"scroll-margin-block-start": pScrollMarginTop | propLogical, "scroll-margin-block-end": pScrollMarginBottom | propLogical,
	"scroll-margin-inline-start": pScrollMarginLeft | propLogical, "scroll-margin-inline-end": pScrollMarginRight | propLogical,
	"scroll-padding-top": pScrollPaddingTop, "scroll-padding-right": pScrollPaddingRight,
	"scroll-padding-bottom": pScrollPaddingBottom, "scroll-padding-left": pScrollPaddingLeft,
	"scroll-padding-block-start": pScrollPaddingTop | propLogical, "scroll-padding-block-end": pScrollPaddingBottom | propLogical,
	"scroll-padding-inline-start": pScrollPaddingLeft | propLogical, "scroll-padding-inline-end": pScrollPaddingRight | propLogical,
	"scroll-margin": pScrollMargin, "scroll-padding": pScrollPadding,
	"scroll-margin-block": pScrollMarginBlock, "scroll-margin-inline": pScrollMarginInline,
	"scroll-padding-block": pScrollPaddingBlock, "scroll-padding-inline": pScrollPaddingInline,
	"overscroll-behavior": pOverscrollBehavior, "overscroll-behavior-x": pOverscrollBehaviorX, "overscroll-behavior-y": pOverscrollBehaviorY,
	"overscroll-behavior-inline": pOverscrollBehaviorX | propLogical, "overscroll-behavior-block": pOverscrollBehaviorY | propLogical,
	"background-position-x": pBackgroundPositionX, "background-position-y": pBackgroundPositionY,
	"-webkit-mask-position-x": pMaskPositionX, "-webkit-mask-position-y": pMaskPositionY,
	"border-image": pBorderImage, "border-image-source": pBorderImageSource, "border-image-slice": pBorderImageSlice,
	"border-image-width": pBorderImageWidth, "border-image-outset": pBorderImageOutset, "border-image-repeat": pBorderImageRepeat,
	"display": pDisplay, "color": pColor, "color-scheme": pColorScheme, "background-color": pBackgroundColor,
	"column-count": pColumnCount, "column-width": pColumnWidth, "column-rule-color": pColumnRuleColor,
	"column-rule-style": pColumnRuleStyle, "column-rule-width": pColumnRuleWidth, "column-fill": pColumnFill,
	"column-span": pColumnSpan, "columns": pColumns, "column-rule": pColumnRule,
	"break-before": pBreakBefore, "break-after": pBreakAfter, "break-inside": pBreakInside,
	"page-break-before": pPageBreakBefore, "page-break-after": pPageBreakAfter, "page-break-inside": pPageBreakInside,
	"orphans": pOrphans, "widows": pWidows,
	"font-size": pFontSize, "font-weight": pFontWeight, "font-style": pFontStyle,
	"font-family": pFontFamily, "line-height": pLineHeight, "text-align": pTextAlign, "text-align-last": pTextAlignLast,
	"font-kerning": pFontKerning, "font-feature-settings": pFontFeatureSettings, "font-variant-ligatures": pFontVariantLigatures,
	"font-variant-numeric": pFontVariantNumeric, "font-variant-east-asian": pFontVariantEastAsian,
	"font-variant-alternates": pFontVariantAlternates, "font-variant-position": pFontVariantPosition, "font-variant-emoji": pFontVariantEmoji,
	"text-decoration-line": pTextDecorationLine, "text-decoration-style": pTextDecorationStyle,
	"text-decoration-color": pTextDecorationColor, "text-decoration-thickness": pTextDecorationThickness,
	"text-underline-offset": pTextUnderlineOffset, "text-indent": pTextIndent,
	"white-space": pWhiteSpace, "vertical-align": pVerticalAlign,
	"list-style-type": pListStyleType, "list-style-position": pListStylePosition,
	"list-style-image": pListStyleImage, "visibility": pVisibility, "box-sizing": pBoxSizing,
	"border-spacing": pBorderSpacing,
	"margin-top":     pMarginTop, "margin-right": pMarginRight, "margin-bottom": pMarginBottom,
	"margin-left": pMarginLeft, "padding-top": pPaddingTop, "padding-right": pPaddingRight,
	"padding-bottom": pPaddingBottom, "padding-left": pPaddingLeft,
	"border-top-width": pBorderTopWidth, "border-right-width": pBorderRightWidth,
	"border-bottom-width": pBorderBottomWidth, "border-left-width": pBorderLeftWidth,
	"border-top-style": pBorderTopStyle, "border-right-style": pBorderRightStyle,
	"border-bottom-style": pBorderBottomStyle, "border-left-style": pBorderLeftStyle,
	"border-top-color": pBorderTopColor, "border-right-color": pBorderRightColor,
	"border-bottom-color": pBorderBottomColor, "border-left-color": pBorderLeftColor,
	"width": pWidth, "height": pHeight, "min-width": pMinWidth, "max-width": pMaxWidth,
	"min-height": pMinHeight, "max-height": pMaxHeight,
	"float": pFloat, "clear": pClear, "position": pPosition, "top": pTop, "right": pRight,
	"bottom": pBottom, "left": pLeft, "z-index": pZIndex, "opacity": pOpacity, "clip": pClip,
	"letter-spacing": pLetterSpacing, "word-spacing": pWordSpacing,
	"text-transform": pTextTransform, "overflow-x": pOverflowX, "overflow-y": pOverflowY,
	"content": pContent, "quotes": pQuotes, "counter-reset": pCounterReset,
	"counter-increment": pCounterIncrement, "counter-set": pCounterSet,
	"background-image": pBackgroundImage, "background-position": pBackgroundPosition,
	"background-size": pBackgroundSize, "background-repeat": pBackgroundRepeat,
	"background-attachment": pBackgroundAttachment, "background-origin": pBackgroundOrigin,
	"background-clip": pBackgroundClip, "-webkit-background-clip": pBackgroundClip, "font-variant": pFontVariant, "font-variant-caps": pFontVariantCaps,
	"font-stretch": pFontStretch, "font-variation-settings": pFontVariationSettings, "font-palette": pFontPalette, "border-collapse": pBorderCollapse, "caption-side": pCaptionSide,
	"table-layout": pTableLayout, "direction": pDirection, "unicode-bidi": pUnicodeBidi, "scrollbar-width": pScrollbarWidth, "scrollbar-color": pScrollbarColor,
	"text-wrap-mode": pTextWrapMode, "text-wrap-style": pTextWrapStyle, "text-wrap": pTextWrap, "white-space-collapse": pWhiteSpaceCollapse,
	"overflow-wrap": pOverflowWrap, "word-wrap": pOverflowWrap, "word-break": pWordBreak, "-epub-word-break": pWordBreak,
	"writing-mode": pWritingMode, "-webkit-writing-mode": pWritingMode, "text-orientation": pTextOrientation, "-webkit-text-orientation": pTextOrientation,
	"math-style": pMathStyle, "math-shift": pMathShift, "math-depth": pMathDepth, "zoom": pZoom,
	"cursor": pCursor, "pointer-events": pPointerEvents, "interactivity": pInteractivity,
	"user-select": pUserSelect, "-webkit-user-select": pUserSelect, "flex-direction": pFlexDirection, "flex-wrap": pFlexWrap,
	"aspect-ratio": pAspectRatio, "object-fit": pObjectFit, "object-position": pObjectPosition, "flex-grow": pFlexGrow, "flex-shrink": pFlexShrink, "flex-basis": pFlexBasis, "order": pOrder,
	"justify-content": pJustifyContent, "align-items": pAlignItems, "align-self": pAlignSelf,
	"align-content": pAlignContent, "row-gap": pRowGap, "column-gap": pColumnGap,
	"grid-row-gap": pRowGap, "grid-column-gap": pColumnGap,
	"-webkit-flex-direction": pFlexDirection, "-webkit-flex-wrap": pFlexWrap,
	"-webkit-flex-grow": pFlexGrow, "-webkit-flex-shrink": pFlexShrink,
	"-webkit-flex-basis": pFlexBasis, "-webkit-order": pOrder,
	"-webkit-justify-content": pJustifyContent, "-webkit-align-items": pAlignItems,
	"-webkit-align-self": pAlignSelf, "-webkit-align-content": pAlignContent,
	"border-top-left-radius":     pBorderTopLeftRadius,
	"border-top-right-radius":    pBorderTopRightRadius,
	"border-bottom-right-radius": pBorderBottomRightRadius,
	"border-bottom-left-radius":  pBorderBottomLeftRadius,

	// Logical properties, as the physical ones they are in horizontal
	// left-to-right text, marked to follow the writing mode and direction.
	"margin-block-start": pMarginTop | propLogical, "margin-block-end": pMarginBottom | propLogical,
	"margin-inline-start": pMarginLeft | propLogical, "margin-inline-end": pMarginRight | propLogical,
	"padding-block-start": pPaddingTop | propLogical, "padding-block-end": pPaddingBottom | propLogical,
	"padding-inline-start": pPaddingLeft | propLogical, "padding-inline-end": pPaddingRight | propLogical,
	"border-block-start-width": pBorderTopWidth | propLogical, "border-block-end-width": pBorderBottomWidth | propLogical,
	"border-inline-start-width": pBorderLeftWidth | propLogical, "border-inline-end-width": pBorderRightWidth | propLogical,
	"border-block-start-style": pBorderTopStyle | propLogical, "border-block-end-style": pBorderBottomStyle | propLogical,
	"border-inline-start-style": pBorderLeftStyle | propLogical, "border-inline-end-style": pBorderRightStyle | propLogical,
	"border-block-start-color": pBorderTopColor | propLogical, "border-block-end-color": pBorderBottomColor | propLogical,
	"border-inline-start-color": pBorderLeftColor | propLogical, "border-inline-end-color": pBorderRightColor | propLogical,
	"inset-block-start": pTop | propLogical, "inset-block-end": pBottom | propLogical, "inset-inline-start": pLeft | propLogical,
	"inset-inline-end": pRight | propLogical, "inline-size": pWidth | propLogical, "block-size": pHeight | propLogical,
	"min-inline-size": pMinWidth | propLogical, "max-inline-size": pMaxWidth | propLogical,
	"min-block-size": pMinHeight | propLogical, "max-block-size": pMaxHeight | propLogical,

	"margin": pMargin, "padding": pPadding, "border": pBorder, "border-top": pBorderTop,
	"border-right": pBorderRight, "border-bottom": pBorderBottom, "border-left": pBorderLeft,
	"border-width": pBorderWidth, "border-style": pBorderStyle, "border-color": pBorderColor,
	"background": pBackground, "font": pFont, "list-style": pListStyle,
	"text-decoration": pTextDecoration, "overflow": pOverflow, "inset": pInset,
	"margin-block": pMarginBlock, "margin-inline": pMarginInline,
	"padding-block": pPaddingBlock, "padding-inline": pPaddingInline,
	"inset-block": pInsetBlock, "inset-inline": pInsetInline,
	"border-block-start": pBorderTop | propLogical, "border-block-end": pBorderBottom | propLogical,
	"border-inline-start": pBorderLeft | propLogical, "border-inline-end": pBorderRight | propLogical,
	"border-block": pBorderBlock, "border-inline": pBorderInline,
	"border-block-width": pBorderBlockWidth, "border-inline-width": pBorderInlineWidth,
	"border-block-style": pBorderBlockStyle, "border-inline-style": pBorderInlineStyle,
	"border-block-color": pBorderBlockColor, "border-inline-color": pBorderInlineColor,
	"outline-color": pOutlineColor, "outline-style": pOutlineStyle, "outline-width": pOutlineWidth,
	"outline-offset": pOutlineOffset, "outline": pOutline, "box-shadow": pBoxShadow,
	"-webkit-box-shadow": pBoxShadow, "text-shadow": pTextShadow,
	"transform": pTransform, "-webkit-transform": pTransform, "translate": pTranslate,
	"rotate": pRotate, "scale": pScale, "transform-origin": pTransformOrigin, "-webkit-transform-origin": pTransformOrigin,
	"perspective": pPerspective, "-webkit-perspective": pPerspective, "perspective-origin": pPerspectiveOrigin,
	"-webkit-perspective-origin": pPerspectiveOrigin, "backface-visibility": pBackfaceVisibility,
	"-webkit-backface-visibility": pBackfaceVisibility, "transform-style": pTransformStyle, "transform-box": pTransformBox, "-webkit-transform-style": pTransformStyle,
	"will-change": pWillChange, "filter": pFilter, "-webkit-filter": pFilter, "backdrop-filter": pBackdropFilter,
	"border-radius": pBorderRadius, "border-start-start-radius": pBorderTopLeftRadius | propLogical,
	"border-start-end-radius": pBorderTopRightRadius | propLogical, "border-end-end-radius": pBorderBottomRightRadius | propLogical,
	"border-end-start-radius": pBorderBottomLeftRadius | propLogical,
	"all":                     pAll, "flex": pFlex, "flex-flow": pFlexFlow, "gap": pGap, "grid-gap": pGap,
	"-webkit-flex": pFlex, "-webkit-flex-flow": pFlexFlow,
	"grid-template-columns": pGridTemplateColumns, "grid-template-rows": pGridTemplateRows,
	"grid-auto-columns": pGridAutoColumns, "grid-auto-rows": pGridAutoRows,
	"grid-template-areas": pGridTemplateAreas, "grid-auto-flow": pGridAutoFlow,
	"grid-column-start": pGridColumnStart, "grid-column-end": pGridColumnEnd,
	"grid-row-start": pGridRowStart, "grid-row-end": pGridRowEnd,
	"justify-items": pJustifyItems, "justify-self": pJustifySelf,
	"grid-template": pGridTemplate, "grid": pGrid, "grid-column": pGridColumn, "grid-row": pGridRow,
	"fill": pFill, "stroke": pStroke, "stroke-width": pStrokeWidth,
	"fill-opacity": pFillOpacity, "stroke-opacity": pStrokeOpacity,
	"fill-rule": pFillRule, "stroke-linecap": pStrokeLinecap, "stroke-linejoin": pStrokeLinejoin,
	"stroke-miterlimit": pStrokeMiterlimit, "stroke-dasharray": pStrokeDasharray, "stroke-dashoffset": pStrokeDashoffset,
	"stop-color": pStopColor, "stop-opacity": pStopOpacity, "flood-color": pFloodColor, "flood-opacity": pFloodOpacity,
	"lighting-color": pLightingColor, "color-interpolation-filters": pColorInterpFilters, "text-anchor": pTextAnchor, "clip-path": pClipPath, "clip-rule": pClipRule,
	"marker-start": pMarkerStart, "marker-mid": pMarkerMid, "marker-end": pMarkerEnd, "marker": pMarker, "mask": pMask,
	"-webkit-mask": pMask, "mask-image": pMaskImage, "-webkit-mask-image": pMaskImage, "mask-position": pMaskPosition,
	"-webkit-mask-position": pMaskPosition, "mask-size": pMaskSize, "-webkit-mask-size": pMaskSize,
	"mask-repeat": pMaskRepeat, "-webkit-mask-repeat": pMaskRepeat, "mask-origin": pMaskOrigin,
	"-webkit-mask-origin": pMaskOrigin, "mask-clip": pMaskClip, "-webkit-mask-clip": pMaskClip,
	"mask-mode": pMaskMode, "mask-composite": pMaskComposite, "-webkit-mask-composite": pMaskComposite,
	"mask-type": pMaskType, "vector-effect": pVectorEffect, "dominant-baseline": pDominantBaseline, "alignment-baseline": pAlignmentBaseline,
	"accent-color": pAccentColor, "caret-color": pCaretColor, "appearance": pAppearance, "-webkit-appearance": pAppearance, "resize": pResize, "isolation": pIsolation, "scroll-behavior": pScrollBehavior, "mix-blend-mode": pMixBlendMode, "background-blend-mode": pBackgroundBlendMode,
	"text-overflow": pTextOverflow, "-webkit-line-clamp": pLineClamp, "-webkit-box-orient": pBoxOrient,
	"container-type": pContainerType, "container-name": pContainerName, "container": pContainer, "contain": pContain,
	"contain-intrinsic-width": pContainIntrinsicWidth, "contain-intrinsic-height": pContainIntrinsicHeight,
	"contain-intrinsic-inline-size": pContainIntrinsicWidth, "contain-intrinsic-block-size": pContainIntrinsicHeight,
	"contain-intrinsic-size": pContainIntrinsicSize, "content-visibility": pContentVisibility,
	"animation": pAnimation, "animation-name": pAnimationName, "animation-duration": pAnimationDuration,
	"animation-timing-function": pAnimationTimingFunction, "animation-delay": pAnimationDelay,
	"animation-iteration-count": pAnimationIterationCount, "animation-direction": pAnimationDirection,
	"animation-fill-mode": pAnimationFillMode, "animation-play-state": pAnimationPlayState,
	"-webkit-animation": pAnimation, "-webkit-animation-name": pAnimationName, "-webkit-animation-duration": pAnimationDuration,
	"-webkit-animation-timing-function": pAnimationTimingFunction, "-webkit-animation-delay": pAnimationDelay,
	"-webkit-animation-iteration-count": pAnimationIterationCount, "-webkit-animation-direction": pAnimationDirection,
	"-webkit-animation-fill-mode": pAnimationFillMode, "-webkit-animation-play-state": pAnimationPlayState,
	"transition": pTransition, "transition-property": pTransitionProperty, "transition-duration": pTransitionDuration,
	"transition-timing-function": pTransitionTimingFunction, "transition-delay": pTransitionDelay,
	"transition-behavior": pTransitionBehavior, "-webkit-transition": pTransition,
	"-webkit-transition-property": pTransitionProperty, "-webkit-transition-duration": pTransitionDuration,
	"-webkit-transition-timing-function": pTransitionTimingFunction, "-webkit-transition-delay": pTransitionDelay,
	"grid-area": pGridArea, "place-items": pPlaceItems, "place-self": pPlaceSelf, "place-content": pPlaceContent,
}

func lookupProp(name []byte) (uint16, bool) {
	var lb [48]byte
	if len(name) > len(lb) {
		return 0, false
	}
	p, ok := propNames[string(lowerBytes(lb[:], name))]
	return uint16(p), ok
}

func validProp(prop uint16, mem *pagemem.Memory, toks []css.Token) bool {
	if globalKeyword(mem, toks) != kwNone {
		return true
	}
	v := validating.Get().(*validation)
	defer validating.Put(v)
	v.ps = Root()
	v.s = inherit(&v.ps)
	v.x = initialExt
	a := applier{s: &v.s, ps: &v.ps, ua: &v.ps, x: &v.x, rem: 16, vw: 8, vh: 6}
	return a.apply(logical(Prop(prop), 0, false), mem, toks)
}

// A validation is the styles validProp applies a declaration to, which
// are too large to make for each.
type validation struct {
	s, ps Style
	x     Ext
}

var validating = sync.Pool{New: func() any { return new(validation) }}

// propLogical marks a property name given as the physical property it is
// in horizontal left-to-right text: its top side is the block-start one,
// its left side the inline-start one, its width the inline size.
const propLogical Prop = 0x4000

// logical is the physical property p, marked with propLogical, is in text
// of writing mode wm and direction rtl.
func logical(p Prop, wm uint8, rtl bool) Prop {
	p &^= propLogical
	for _, first := range [...]Prop{pMarginTop, pPaddingTop, pBorderTopWidth, pBorderTopStyle, pBorderTopColor, pTop, pBorderTop,
		pScrollMarginTop, pScrollPaddingTop} {
		if p >= first && p <= first+Left {
			return first + Prop(PhysSide(int(p-first), wm, rtl))
		}
	}
	if p >= pBorderTopLeftRadius && p <= pBorderBottomLeftRadius {
		c := p - pBorderTopLeftRadius
		b, i := Top, Left
		if c >= 2 {
			b = Bottom
		}
		if c == 1 || c == 2 {
			i = Right
		}
		return pBorderTopLeftRadius + Prop(corner(PhysSide(b, wm, rtl), PhysSide(i, wm, rtl)))
	}
	if wm&WritingMode != WritingHorizontal {
		switch p {
		case pWidth:
			return pHeight
		case pHeight:
			return pWidth
		case pMinWidth:
			return pMinHeight
		case pMinHeight:
			return pMinWidth
		case pMaxWidth:
			return pMaxHeight
		case pMaxHeight:
			return pMaxWidth
		case pOverscrollBehaviorX:
			return pOverscrollBehaviorY
		case pOverscrollBehaviorY:
			return pOverscrollBehaviorX
		}
	}
	return p
}

// Props is what the CSS parser needs to know about this package's
// properties.
var Props = css.Props{Lookup: lookupProp, Valid: validProp}

var inheritedProps = [numLonghands]bool{
	pColor: true, pFontSize: true, pFontWeight: true, pFontStyle: true, pFontFamily: true,
	pLineHeight: true, pTextAlign: true, pTextAlignLast: true, pFontKerning: true, pFontFeatureSettings: true, pFontVariantLigatures: true, pTextIndent: true, pWhiteSpace: true,
	pListStyleType: true, pListStylePosition: true, pListStyleImage: true, pVisibility: true,
	pBorderSpacing: true, pLetterSpacing: true, pWordSpacing: true, pTextTransform: true,
	pQuotes: true, pCursor: true, pPointerEvents: true, pInteractivity: true, pUserSelect: true, pDirection: true, pWritingMode: true, pTextOrientation: true, pBorderCollapse: true, pCaptionSide: true, pFontVariantCaps: true,
	pFontVariantNumeric: true, pFontVariantEastAsian: true, pFontVariantAlternates: true, pFontVariantPosition: true, pFontVariantEmoji: true,
	pFontStretch: true, pFontVariationSettings: true, pFontPalette: true, pTextShadow: true, pFill: true, pStroke: true, pStrokeWidth: true,
	pFillOpacity: true, pStrokeOpacity: true, pFillRule: true, pStrokeLinecap: true, pStrokeLinejoin: true,
	pStrokeMiterlimit: true, pStrokeDasharray: true, pStrokeDashoffset: true, pTextAnchor: true, pClipRule: true,
	pAccentColor: true, pCaretColor: true, pScrollbarColor: true, pColorScheme: true, pMarkerStart: true, pMarkerMid: true, pMarkerEnd: true, pDominantBaseline: true,
	pOrphans: true, pWidows: true, pMathStyle: true, pMathShift: true, pMathDepth: true, pTextWrapMode: true, pTextWrapStyle: true, pWhiteSpaceCollapse: true,
	pTextUnderlineOffset: true, pOverflowWrap: true, pWordBreak: true,
}

// longhands lists the longhands a shorthand sets.
func longhands(p Prop, buf *[16]Prop) []Prop {
	n := 0
	add := func(ps ...Prop) {
		for _, x := range ps {
			buf[n] = x
			n++
		}
	}
	sides := func(top Prop) { add(top, top+1, top+2, top+3) }
	switch p {
	case pMargin:
		sides(pMarginTop)
	case pPadding:
		sides(pPaddingTop)
	case pBorderWidth:
		sides(pBorderTopWidth)
	case pBorderStyle:
		sides(pBorderTopStyle)
	case pBorderColor:
		sides(pBorderTopColor)
	case pBorder:
		sides(pBorderTopWidth)
		sides(pBorderTopStyle)
		sides(pBorderTopColor)
	case pBorderTop, pBorderRight, pBorderBottom, pBorderLeft:
		i := Prop(p - pBorderTop)
		add(pBorderTopWidth+i, pBorderTopStyle+i, pBorderTopColor+i)
	case pBorderBlock:
		add(pBorderTopWidth, pBorderBottomWidth, pBorderTopStyle, pBorderBottomStyle, pBorderTopColor, pBorderBottomColor)
	case pBorderInline:
		add(pBorderLeftWidth, pBorderRightWidth, pBorderLeftStyle, pBorderRightStyle, pBorderLeftColor, pBorderRightColor)
	case pBorderBlockWidth:
		add(pBorderTopWidth, pBorderBottomWidth)
	case pBorderInlineWidth:
		add(pBorderLeftWidth, pBorderRightWidth)
	case pBorderBlockStyle:
		add(pBorderTopStyle, pBorderBottomStyle)
	case pBorderInlineStyle:
		add(pBorderLeftStyle, pBorderRightStyle)
	case pBorderBlockColor:
		add(pBorderTopColor, pBorderBottomColor)
	case pBorderInlineColor:
		add(pBorderLeftColor, pBorderRightColor)
	case pBorderRadius:
		add(pBorderTopLeftRadius, pBorderTopRightRadius, pBorderBottomRightRadius, pBorderBottomLeftRadius)
	case pBackground:
		add(pBackgroundColor, pBackgroundImage, pBackgroundPosition, pBackgroundSize, pBackgroundRepeat,
			pBackgroundAttachment, pBackgroundOrigin, pBackgroundClip)
	case pMask:
		add(pMaskImage, pMaskPosition, pMaskSize, pMaskRepeat, pMaskOrigin, pMaskClip, pMaskMode, pMaskComposite)
	case pFont:
		add(pFontStyle, pFontVariantCaps, pFontVariantLigatures, pFontWeight, pFontStretch, pFontSize, pLineHeight, pFontFamily,
			pFontVariationSettings, pFontKerning, pFontFeatureSettings, pFontVariantNumeric, pFontVariantEastAsian,
			pFontVariantAlternates, pFontVariantPosition, pFontVariantEmoji)
	case pFontVariant:
		add(pFontVariantCaps, pFontVariantLigatures, pFontVariantNumeric, pFontVariantEastAsian, pFontVariantAlternates,
			pFontVariantPosition, pFontVariantEmoji)
	case pListStyle:
		add(pListStyleType, pListStylePosition, pListStyleImage)
	case pTextDecoration:
		add(pTextDecorationLine, pTextDecorationThickness, pTextDecorationStyle, pTextDecorationColor)
	case pOverflow:
		add(pOverflowX, pOverflowY)
	case pInset:
		add(pTop, pRight, pBottom, pLeft)
	case pMarginBlock:
		add(pMarginTop, pMarginBottom)
	case pMarginInline:
		add(pMarginLeft, pMarginRight)
	case pScrollMargin:
		sides(pScrollMarginTop)
	case pScrollPadding:
		sides(pScrollPaddingTop)
	case pScrollMarginBlock:
		add(pScrollMarginTop, pScrollMarginBottom)
	case pScrollMarginInline:
		add(pScrollMarginLeft, pScrollMarginRight)
	case pScrollPaddingBlock:
		add(pScrollPaddingTop, pScrollPaddingBottom)
	case pScrollPaddingInline:
		add(pScrollPaddingLeft, pScrollPaddingRight)
	case pOverscrollBehavior:
		add(pOverscrollBehaviorX, pOverscrollBehaviorY)
	case pBorderImage:
		add(pBorderImageSource, pBorderImageSlice, pBorderImageWidth, pBorderImageOutset, pBorderImageRepeat)
	case pPaddingBlock:
		add(pPaddingTop, pPaddingBottom)
	case pPaddingInline:
		add(pPaddingLeft, pPaddingRight)
	case pInsetBlock:
		add(pTop, pBottom)
	case pInsetInline:
		add(pLeft, pRight)
	case pFlex:
		add(pFlexGrow, pFlexShrink, pFlexBasis)
	case pFlexFlow:
		add(pFlexDirection, pFlexWrap)
	case pTextWrap:
		add(pTextWrapMode, pTextWrapStyle)
	case pGap:
		add(pRowGap, pColumnGap)
	case pMarker:
		add(pMarkerStart, pMarkerMid, pMarkerEnd)
	case pGridTemplate:
		add(pGridTemplateColumns, pGridTemplateRows, pGridTemplateAreas)
	case pGrid:
		add(pGridTemplateColumns, pGridTemplateRows, pGridTemplateAreas, pGridAutoColumns, pGridAutoRows, pGridAutoFlow)
	case pGridColumn:
		add(pGridColumnStart, pGridColumnEnd)
	case pGridRow:
		add(pGridRowStart, pGridRowEnd)
	case pGridArea:
		add(pGridRowStart, pGridColumnStart, pGridRowEnd, pGridColumnEnd)
	case pPlaceItems:
		add(pAlignItems, pJustifyItems)
	case pPlaceSelf:
		add(pAlignSelf, pJustifySelf)
	case pContainer:
		add(pContainerType, pContainerName)
	case pContainIntrinsicSize:
		add(pContainIntrinsicWidth, pContainIntrinsicHeight)
	case pAnimation:
		add(pAnimationName, pAnimationDuration, pAnimationTimingFunction, pAnimationDelay, pAnimationIterationCount,
			pAnimationDirection, pAnimationFillMode, pAnimationPlayState)
	case pTransition:
		add(pTransitionProperty, pTransitionDuration, pTransitionTimingFunction, pTransitionDelay, pTransitionBehavior)
	case pPlaceContent:
		add(pAlignContent, pJustifyContent)
	case pOutline:
		add(pOutlineColor, pOutlineStyle, pOutlineWidth)
	case pColumns:
		add(pColumnWidth, pColumnCount)
	case pColumnRule:
		add(pColumnRuleWidth, pColumnRuleStyle, pColumnRuleColor)
	case pPageBreakBefore:
		add(pBreakBefore)
	case pPageBreakAfter:
		add(pBreakAfter)
	case pPageBreakInside:
		add(pBreakInside)
	default:
		if p < numLonghands {
			add(p)
		}
	}
	return buf[:n]
}

// calcSlot is the Ext.Calc slot of longhand p, if it has one.
func calcSlot(p Prop) (int, bool) {
	switch {
	case p >= pWidth && p <= pMaxHeight:
		return SlotWidth + int(p-pWidth), true
	case p >= pMarginTop && p <= pMarginLeft:
		return SlotMargin + int(p-pMarginTop), true
	case p >= pPaddingTop && p <= pPaddingLeft:
		return SlotPad + int(p-pPaddingTop), true
	case p >= pTop && p <= pLeft:
		return SlotInset + int(p-pTop), true
	}
	return 0, false
}

// copyExt copies the part of longhand p's computed value that is in Ext
// from src to dst, and reports whether it has one.
func copyExt(p Prop, dst, src *Ext) bool {
	switch {
	case p == pZoom:
		dst.Zoom = src.Zoom
		return true
	case p >= pScrollMarginTop && p <= pScrollMarginLeft:
		i := p - pScrollMarginTop
		dst.ScrollMargin[i] = src.ScrollMargin[i]
		return true
	case p >= pScrollPaddingTop && p <= pScrollPaddingLeft:
		i := p - pScrollPaddingTop
		dst.ScrollPad[i], dst.ScrollPadPct[i] = src.ScrollPad[i], src.ScrollPadPct[i]
		dst.ScrollPadSet = dst.ScrollPadSet&^(1<<i) | src.ScrollPadSet&(1<<i)
		return true
	case p >= pBorderImageSource && p <= pBorderImageRepeat:
		d, s := &dst.BorderImage, &src.BorderImage
		switch p {
		case pBorderImageSource:
			d.Source = s.Source
		case pBorderImageSlice:
			d.Slice, d.SlicePct, d.Fill = s.Slice, s.SlicePct, s.Fill
		case pBorderImageWidth:
			d.Width, d.WidthPct, d.WidthNum, d.WidthAuto, d.WidthHasPct = s.Width, s.WidthPct, s.WidthNum, s.WidthAuto, s.WidthHasPct
		case pBorderImageOutset:
			d.Outset, d.OutsetNum = s.Outset, s.OutsetNum
		default:
			d.Repeat = s.Repeat
		}
		return true
	case p >= pBackgroundPositionX && p <= pMaskPositionY:
		i := (p - pBackgroundPositionX) % 2
		d, s := dst.Bg(0), src.Bg(0)
		if p >= pMaskPositionX {
			d, s = dst.Mask, src.Mask
		}
		if d.Lists[0] != 0 || s.Lists[0] != 0 {
			// An axis of a list is copied with the other.
			d.Pos, d.PosPct, d.Lists[0] = s.Pos, s.PosPct, s.Lists[0]
			d.Flags = d.Flags&^bgPos | s.Flags&bgPos
		} else {
			d.Pos[i], d.PosPct[i] = s.Pos[i], s.PosPct[i]
			d.Flags = d.Flags&^(BgPosLenX<<i) | s.Flags&(BgPosLenX<<i)
		}
		if p >= pMaskPositionX {
			dst.Mask = d
		} else {
			dst.BgPos, dst.BgPosPct, dst.BgLists[0] = d.Pos, d.PosPct, d.Lists[0]
			dst.BgFlags = dst.BgFlags&^bgPos | d.Flags&bgPos
		}
		return true
	case p == pOverscrollBehaviorX || p == pOverscrollBehaviorY:
		i := p - pOverscrollBehaviorX
		dst.Overscroll[i] = src.Overscroll[i]
		return true
	}
	switch p {
	case pTextDecorationColor:
		dst.DecoColor = src.DecoColor
		return true
	case pTextDecorationThickness:
		dst.DecoThick = src.DecoThick
		return true
	}
	if slot, ok := calcSlot(p); ok {
		bit := uint32(1) << slot
		fn := slot <= SlotMaxHeight && (dst.SizeFn[slot]|src.SizeFn[slot]) != 0
		fit := slot == SlotHeight && (dst.FitHeight || src.FitHeight)
		kw := slot <= SlotMaxHeight && (dst.SizeKw[slot]|src.SizeKw[slot]) != 0
		if (dst.CalcSet|src.CalcSet)&bit == 0 && !fn && !fit && !kw {
			return false
		}
		if kw {
			dst.SizeKw[slot] = src.SizeKw[slot]
		}
		dst.CalcSet = dst.CalcSet&^bit | src.CalcSet&bit
		dst.Calc[slot], dst.Prog[slot] = src.Calc[slot], src.Prog[slot]
		if fn {
			dst.SizeFn[slot] = src.SizeFn[slot]
		}
		if fit {
			dst.FitHeight = src.FitHeight
		}
		return true
	}
	switch p {
	case pFill:
		dst.Paint.Fill, dst.Paint.FillServer = src.Paint.Fill, src.Paint.FillServer
		dst.Paint.Flags = dst.Paint.Flags&^FillNone | src.Paint.Flags&FillNone
	case pStroke:
		dst.Paint.Stroke, dst.Paint.StrokeServer = src.Paint.Stroke, src.Paint.StrokeServer
		dst.Paint.Flags = dst.Paint.Flags&^StrokePainted | src.Paint.Flags&StrokePainted
	case pStopColor:
		dst.Paint.StopColor = src.Paint.StopColor
	case pStopOpacity:
		dst.Paint.StopOpacity = src.Paint.StopOpacity
	case pFloodColor:
		dst.Paint.FloodColor = src.Paint.FloodColor
	case pFloodOpacity:
		dst.Paint.FloodOpacity = src.Paint.FloodOpacity
	case pLightingColor:
		dst.Paint.LightingColor = src.Paint.LightingColor
	case pColorInterpFilters:
		dst.Paint.Flags = dst.Paint.Flags&^FilterSRGB | src.Paint.Flags&FilterSRGB
	case pPointerEvents:
		dst.Paint.Flags = dst.Paint.Flags&^(PointerNone|PointerMask) | src.Paint.Flags&(PointerNone|PointerMask)
	case pInteractivity:
		dst.Paint.Flags = dst.Paint.Flags&^InteractivityInert | src.Paint.Flags&InteractivityInert
	case pUserSelect:
		dst.Paint.Flags = dst.Paint.Flags&^UserSelectMask | src.Paint.Flags&UserSelectMask
	case pCursor:
		dst.Paint.Cursor = src.Paint.Cursor
	case pClipPath:
		dst.Paint.ClipPath, dst.Paint.ClipShape = src.Paint.ClipPath, src.Paint.ClipShape
	case pMarkerStart:
		dst.Paint.Markers[0] = src.Paint.Markers[0]
	case pMarkerMid:
		dst.Paint.Markers[1] = src.Paint.Markers[1]
	case pMarkerEnd:
		dst.Paint.Markers[2] = src.Paint.Markers[2]
	case pMaskImage:
		dst.Paint.Mask, dst.Mask.Image = src.Paint.Mask, src.Mask.Image
	case pMaskPosition:
		dst.Mask.Pos, dst.Mask.PosPct, dst.Mask.Lists[0] = src.Mask.Pos, src.Mask.PosPct, src.Mask.Lists[0]
		dst.Mask.Flags = dst.Mask.Flags&^bgPos | src.Mask.Flags&bgPos
	case pMaskSize:
		dst.Mask.Size, dst.Mask.SizePct, dst.Mask.Lists[1] = src.Mask.Size, src.Mask.SizePct, src.Mask.Lists[1]
		dst.Mask.Flags = dst.Mask.Flags&^bgSize | src.Mask.Flags&bgSize
	case pMaskRepeat:
		dst.Mask.Flags = dst.Mask.Flags&^bgRepeat | src.Mask.Flags&bgRepeat
		dst.Mask.Lists[2] = src.Mask.Lists[2]
	case pMaskOrigin:
		dst.Mask.Flags = dst.Mask.Flags&^bgOrigin | src.Mask.Flags&bgOrigin
	case pMaskClip:
		dst.Mask.Flags = dst.Mask.Flags&^bgClip | src.Mask.Flags&bgClip
	case pMaskMode:
		dst.Mask.Flags = dst.Mask.Flags&^(MaskLuminance|MaskModeAlpha) | src.Mask.Flags&(MaskLuminance|MaskModeAlpha)
	case pMaskComposite:
		dst.Mask.Flags = dst.Mask.Flags&^maskComposite | src.Mask.Flags&maskComposite
	case pMaskType:
		dst.Paint.Flags = dst.Paint.Flags&^MaskAlpha | src.Paint.Flags&MaskAlpha
	case pVectorEffect:
		dst.Paint.Flags = dst.Paint.Flags&^NonScalingStroke | src.Paint.Flags&NonScalingStroke
	case pDominantBaseline:
		dst.Paint.Dominant = src.Paint.Dominant
	case pAlignmentBaseline:
		dst.Paint.Alignment = src.Paint.Alignment
	case pClipRule:
		dst.Paint.Flags = dst.Paint.Flags&^ClipEvenOdd | src.Paint.Flags&ClipEvenOdd
	case pStrokeWidth:
		dst.Paint.StrokeWidth = src.Paint.StrokeWidth
	case pFillOpacity:
		dst.Paint.FillOpacity = src.Paint.FillOpacity
	case pStrokeOpacity:
		dst.Paint.StrokeOpacity = src.Paint.StrokeOpacity
	case pFillRule:
		dst.Paint.Flags = dst.Paint.Flags&^EvenOdd | src.Paint.Flags&EvenOdd
	case pStrokeLinecap:
		dst.Paint.Flags = dst.Paint.Flags&^CapMask | src.Paint.Flags&CapMask
	case pStrokeLinejoin:
		dst.Paint.Flags = dst.Paint.Flags&^JoinMask | src.Paint.Flags&JoinMask
	case pTextAnchor:
		dst.Paint.Flags = dst.Paint.Flags&^AnchorMask | src.Paint.Flags&AnchorMask
	case pFontStretch:
		dst.Paint.Stretch = src.Paint.Stretch
	case pFontVariationSettings:
		dst.Paint.Variations = src.Paint.Variations
	case pFontPalette:
		dst.Paint.Palette = src.Paint.Palette
	case pFontKerning:
		dst.Paint.Kerning = src.Paint.Kerning
	case pFontVariantLigatures:
		dst.Paint.Ligatures = src.Paint.Ligatures
	case pFontFeatureSettings:
		dst.Paint.Features = src.Paint.Features
	case pFontVariantNumeric, pFontVariantEastAsian, pFontVariantAlternates, pFontVariantPosition, pFontVariantEmoji:
		m := VariantMask(int(p - pFontVariantNumeric))
		dst.Paint.Variants = dst.Paint.Variants&^m | src.Paint.Variants&m
	case pAccentColor:
		dst.Paint.Accent = src.Paint.Accent
		dst.Paint.Current = dst.Paint.Current&^CurrentAccent | src.Paint.Current&CurrentAccent
	case pScrollbarColor:
		const cur = CurrentBarThumb | CurrentBarTrack
		dst.Paint.BarThumb, dst.Paint.BarTrack, dst.Paint.BarSet = src.Paint.BarThumb, src.Paint.BarTrack, src.Paint.BarSet
		dst.Paint.Current = dst.Paint.Current&^cur | src.Paint.Current&cur
	case pColorScheme:
		dst.Paint.Scheme = src.Paint.Scheme
	case pCaretColor:
		dst.Paint.Caret = src.Paint.Caret
	case pAppearance:
		dst.NoAppearance = src.NoAppearance
	case pResize:
		dst.NoResize = src.NoResize
	case pIsolation:
		dst.Isolate = src.Isolate
	case pScrollBehavior:
		dst.SmoothScroll = src.SmoothScroll
	case pMixBlendMode:
		dst.Blend = src.Blend
	case pBackgroundBlendMode:
		dst.BgBlend, dst.BgBlendN = src.BgBlend, src.BgBlendN
	case pTextOverflow:
		dst.Ellipsis = src.Ellipsis
	case pLineClamp:
		dst.LineClamp = src.LineClamp
	case pBoxOrient:
		dst.BoxVertical = src.BoxVertical
	case pContainerType:
		dst.Container = src.Container
	case pContainerName:
		dst.ContainerNames, dst.ContainerText = src.ContainerNames, src.ContainerText
	case pContain:
		dst.Contain, dst.Contains = src.Contain, src.Contains
	case pContainIntrinsicWidth:
		dst.Intrinsic[0] = src.Intrinsic[0]
		dst.IntrinsicAuto = dst.IntrinsicAuto&^1 | src.IntrinsicAuto&1
	case pContainIntrinsicHeight:
		dst.Intrinsic[1] = src.Intrinsic[1]
		dst.IntrinsicAuto = dst.IntrinsicAuto&^2 | src.IntrinsicAuto&2
	case pContentVisibility:
		dst.ContentVis = src.ContentVis
	case pStrokeMiterlimit:
		dst.Paint.MiterLimit = src.Paint.MiterLimit
	case pStrokeDasharray:
		dst.Paint.Dash = src.Paint.Dash
	case pStrokeDashoffset:
		dst.Paint.DashOffset = src.Paint.DashOffset
	case pBackgroundPosition:
		dst.BgPos, dst.BgPosPct, dst.BgLists[0] = src.BgPos, src.BgPosPct, src.BgLists[0]
		dst.BgFlags = dst.BgFlags&^bgPos | src.BgFlags&bgPos
	case pBackgroundSize:
		dst.BgSize, dst.BgSizePct, dst.BgLists[1] = src.BgSize, src.BgSizePct, src.BgLists[1]
		dst.BgFlags = dst.BgFlags&^bgSize | src.BgFlags&bgSize
	case pBackgroundRepeat:
		dst.BgFlags = dst.BgFlags&^bgRepeat | src.BgFlags&bgRepeat
		dst.BgLists[2] = src.BgLists[2]
	case pBackgroundAttachment:
		dst.BgFlags = dst.BgFlags&^bgAttach | src.BgFlags&bgAttach
		dst.BgLists[3] = src.BgLists[3]
	case pBackgroundOrigin:
		dst.BgFlags = dst.BgFlags&^bgOrigin | src.BgFlags&bgOrigin
	case pBackgroundClip:
		dst.BgFlags = dst.BgFlags&^bgClip | src.BgFlags&bgClip
	case pClip:
		dst.Clip = src.Clip
	case pBorderTopLeftRadius, pBorderTopRightRadius, pBorderBottomRightRadius, pBorderBottomLeftRadius:
		i := p - pBorderTopLeftRadius
		dst.Radius[i], dst.RadiusPct[i] = src.Radius[i], src.RadiusPct[i]
	case pFlexGrow:
		dst.Grow = src.Grow
	case pFlexShrink:
		dst.Shrink = src.Shrink
	case pFlexBasis:
		dst.Basis = src.Basis
		bit := uint32(1) << SlotBasis
		dst.CalcSet = dst.CalcSet&^bit | src.CalcSet&bit
		dst.Calc[SlotBasis], dst.Prog[SlotBasis] = src.Calc[SlotBasis], src.Prog[SlotBasis]
	case pOrder:
		dst.Order = src.Order
	case pAspectRatio:
		dst.Ratio, dst.RatioAuto, dst.RatioWH = src.Ratio, src.RatioAuto, src.RatioWH
	case pObjectFit:
		dst.Fit = src.Fit
	case pTableLayout:
		dst.TableFixed = src.TableFixed
	case pObjectPosition:
		dst.FitPos, dst.FitPosPct, dst.FitPosSet, dst.FitPosFlags = src.FitPos, src.FitPosPct, src.FitPosSet, src.FitPosFlags
	case pJustifyContent:
		dst.Justify = src.Justify
	case pAlignItems:
		dst.AlignItems = src.AlignItems
	case pAlignSelf:
		dst.AlignSelf = src.AlignSelf
	case pAlignContent:
		dst.AlignContent = src.AlignContent
	case pJustifyItems:
		dst.JustifyItems = src.JustifyItems
	case pJustifySelf:
		dst.JustifySelf = src.JustifySelf
	case pDisplay:
		dst.Grid, dst.WebkitBox = src.Grid, src.WebkitBox
	case pGridTemplateColumns, pGridTemplateRows:
		dst.GridTemplate[p-pGridTemplateColumns] = src.GridTemplate[p-pGridTemplateColumns]
	case pGridAutoColumns, pGridAutoRows:
		dst.GridAuto[p-pGridAutoColumns] = src.GridAuto[p-pGridAutoColumns]
	case pGridTemplateAreas:
		dst.GridAreas = src.GridAreas
	case pGridAutoFlow:
		dst.GridFlow = src.GridFlow
	case pGridColumnStart, pGridColumnEnd, pGridRowStart, pGridRowEnd:
		dst.GridPlace[p-pGridColumnStart] = src.GridPlace[p-pGridColumnStart]
	case pRowGap:
		dst.RowGap, dst.GapSet[1] = src.RowGap, src.GapSet[1]
	case pColumnGap:
		dst.ColumnGap, dst.GapSet[0] = src.ColumnGap, src.GapSet[0]
	case pOutlineColor:
		dst.OutlineColor = src.OutlineColor
	case pColumnCount:
		dst.Columns = src.Columns
	case pColumnWidth:
		dst.ColumnWidth = src.ColumnWidth
	case pColumnRuleColor:
		dst.RuleColor = src.RuleColor
	case pColumnRuleStyle:
		dst.RuleStyle = src.RuleStyle
	case pColumnRuleWidth:
		dst.RuleWidth = src.RuleWidth
	case pColumnFill:
		dst.ColumnFillAuto = src.ColumnFillAuto
	case pColumnSpan:
		dst.ColumnSpanAll = src.ColumnSpanAll
	case pBreakBefore:
		dst.BreakBefore = src.BreakBefore
	case pBreakAfter:
		dst.BreakAfter = src.BreakAfter
	case pBreakInside:
		dst.BreakInside = src.BreakInside
	case pOrphans:
		dst.Orphans = src.Orphans
	case pWidows:
		dst.Widows = src.Widows
	case pOutlineStyle:
		dst.OutlineStyle = src.OutlineStyle
	case pOutlineWidth:
		dst.OutlineWidth = src.OutlineWidth
	case pOutlineOffset:
		dst.OutlineOffset = src.OutlineOffset
	case pBoxShadow:
		dst.Shadow = src.Shadow
	case pTransform:
		dst.Transform = dst.Transform&^TransformFn | src.Transform&TransformFn
		dst.Space = dst.Space&^TransformAttr | src.Space&TransformAttr
		dst.Linear, dst.TE, dst.TF, dst.ListProg, dst.T3, dst.TList = src.Linear, src.TE, src.TF, src.ListProg, src.T3, src.TList
	case pRotate:
		dst.Transform = dst.Transform&^TransformRotate | src.Transform&TransformRotate
		dst.Rotate, dst.RotAxis = src.Rotate, src.RotAxis
	case pScale:
		dst.Transform = dst.Transform&^TransformScale | src.Transform&TransformScale
		dst.Scale, dst.ScaleZ = src.Scale, src.ScaleZ
	case pTransformOrigin:
		dst.Origin, dst.OriginPct, dst.OriginZ = src.Origin, src.OriginPct, src.OriginZ
		dst.OriginPcts = dst.OriginPcts&^3 | src.OriginPcts&3
	case pPerspective:
		dst.Persp = src.Persp
	case pPerspectiveOrigin:
		dst.PerspOrigin, dst.PerspOriginPct = src.PerspOrigin, src.PerspOriginPct
		dst.OriginPcts = dst.OriginPcts&^12 | src.OriginPcts&12
	case pBackfaceVisibility:
		dst.Space = dst.Space&^BackfaceHidden | src.Space&BackfaceHidden
	case pTransformStyle:
		dst.Space = dst.Space&^Preserve3D | src.Space&Preserve3D
	case pTransformBox:
		dst.Space = dst.Space&^TransformBoxMask | src.Space&TransformBoxMask
	case pFilter:
		dst.Filter = src.Filter
	case pBackdropFilter:
		dst.Backdrop = src.Backdrop
	case pWillChange:
		dst.Will, dst.WillText = src.Will, src.WillText
	case pTranslate:
		dst.Transform = dst.Transform&^TransformMove | src.Transform&TransformMove
		dst.Move, dst.MovePct, dst.MoveProg, dst.MoveZ = src.Move, src.MovePct, src.MoveProg, src.MoveZ
	default:
		return false
	}
	return true
}

// copyProp copies longhand p's computed value from src to dst.
func copyProp(p Prop, dst, src *Style) {
	flag := func(f uint32) { dst.Flags = dst.Flags&^f | src.Flags&f }
	switch p {
	case pDisplay:
		dst.Display = src.Display
		dst.Math = dst.Math&^MathBox | src.Math&MathBox
		flag(NewBFC | FlexBox)
	case pColor:
		dst.Color = src.Color
	case pBackgroundColor:
		dst.Background = src.Background
	case pBackgroundImage:
		dst.BgImage = src.BgImage
	case pFontSize:
		dst.Size = src.Size
		dst.FontBits = dst.FontBits&^(FontAbsSize|fontKeyword) | src.FontBits&(FontAbsSize|fontKeyword)
	case pFontWeight:
		dst.Weight = src.Weight
		dst.Face = dst.Face&^bold | src.Face&bold
	case pFontStyle:
		dst.Face = dst.Face&^italic | src.Face&italic
	case pFontFamily:
		dst.Face = dst.Face&(bold|italic) | src.Face&^(bold|italic)
		dst.Gen = src.Gen
		dst.MoreFaces = src.MoreFaces
		dst.FontBits = dst.FontBits&^FontMonospace | src.FontBits&FontMonospace
	case pLineHeight:
		dst.LineHeight = src.LineHeight
		flag(LineHeightPx)
	case pTextAlign:
		dst.Align = dst.Align&^(AlignText|AlignWebkit) | src.Align&(AlignText|AlignWebkit)
	case pTextAlignLast:
		dst.AlignLast = src.AlignLast
	case pFontVariantCaps:
		dst.Caps = src.Caps
	case pDirection:
		dst.Align = dst.Align&^AlignRTL | src.Align&AlignRTL
	case pWritingMode:
		dst.Writing = dst.Writing&^WritingMode | src.Writing&WritingMode
	case pTextOrientation:
		dst.Writing = dst.Writing&^TextOrientation | src.Writing&TextOrientation
	case pMathStyle:
		dst.Math = dst.Math&^MathCompact | src.Math&MathCompact
	case pMathShift:
		dst.Math = dst.Math&^MathShiftCompact | src.Math&MathShiftCompact
	case pMathDepth:
		dst.MathDepth = src.MathDepth
	case pUnicodeBidi:
		dst.Bidi = src.Bidi
	case pScrollbarWidth:
		dst.Bars = src.Bars
	case pColorScheme:
		dst.Scheme = src.Scheme
	case pTextWrapMode:
		dst.WhiteSpace = dst.WhiteSpace.withWrap(src.WhiteSpace.Wrap())
	case pWhiteSpaceCollapse:
		dst.WhiteSpace = src.WhiteSpace.withWrap(dst.WhiteSpace.Wrap())
	case pTextWrapStyle:
		dst.WrapStyle = src.WrapStyle
	case pOverflowWrap:
		dst.OverflowWrap = src.OverflowWrap
	case pWordBreak:
		dst.WordBreak = src.WordBreak
	case pTextDecorationLine:
		dst.Deco = dst.Deco&DecoStyles | src.Deco&^DecoStyles
	case pTextDecorationStyle:
		dst.Deco = dst.Deco&^DecoStyles | src.Deco&DecoStyles
	case pTextUnderlineOffset:
		dst.Underline, dst.UnderlineOffset = src.Underline, src.UnderlineOffset
	case pTextIndent:
		dst.TextIndent, dst.IndentPct = src.TextIndent, src.IndentPct
	case pWhiteSpace:
		dst.WhiteSpace = src.WhiteSpace
	case pVerticalAlign:
		dst.VAlign = src.VAlign
	case pListStyleType:
		dst.List = src.List
	case pListStylePosition:
		flag(ListInside)
	case pListStyleImage:
		dst.ListImage = src.ListImage
	case pVisibility:
		flag(Hidden)
	case pBorderCollapse:
		flag(Collapse)
	case pCaptionSide:
		flag(CaptionBottom)
	case pBoxSizing:
		flag(BorderBox)
	case pBorderSpacing:
		dst.Spacing = src.Spacing
	case pMarginTop:
		dst.Margin[Top] = src.Margin[Top]
		flag(AutoMarginTop)
	case pMarginBottom:
		dst.Margin[Bottom] = src.Margin[Bottom]
		flag(AutoMarginBottom)
	case pMarginRight:
		dst.Margin[Right] = src.Margin[Right]
		flag(AutoRight)
	case pMarginLeft:
		dst.Margin[Left] = src.Margin[Left]
		flag(AutoLeft)
	case pPaddingTop, pPaddingRight, pPaddingBottom, pPaddingLeft:
		dst.Pad[p-pPaddingTop] = src.Pad[p-pPaddingTop]
	case pBorderTopWidth, pBorderRightWidth, pBorderBottomWidth, pBorderLeftWidth:
		dst.Border[p-pBorderTopWidth] = src.Border[p-pBorderTopWidth]
	case pBorderTopStyle, pBorderRightStyle, pBorderBottomStyle, pBorderLeftStyle:
		dst.SideStyle[p-pBorderTopStyle] = src.SideStyle[p-pBorderTopStyle]
	case pBorderTopColor, pBorderRightColor, pBorderBottomColor, pBorderLeftColor:
		dst.BorderColor[p-pBorderTopColor] = src.BorderColor[p-pBorderTopColor]
	case pWidth:
		dst.Width = src.Width
		flag(PctWidth | FitContent)
	case pHeight:
		dst.Height = src.Height
		flag(PctHeight)
	case pMinWidth:
		dst.MinWidth = src.MinWidth
		flag(PctMinWidth | AutoMinWidth)
	case pMaxWidth:
		dst.MaxWidth = src.MaxWidth
		flag(PctMaxWidth)
	case pMinHeight:
		dst.MinHeight = src.MinHeight
		flag(AutoMinHeight)
	case pMaxHeight:
		dst.MaxHeight = src.MaxHeight
	case pFloat:
		dst.Float = src.Float
	case pClear:
		dst.Clear = src.Clear
	case pPosition:
		dst.Position = src.Position
	case pTop, pRight, pBottom, pLeft:
		i := p - pTop
		dst.Inset[i] = src.Inset[i]
		flag((AutoTop | PctTop) << i)
	case pZIndex:
		dst.ZIndex = src.ZIndex
		flag(ZAuto)
	case pOpacity:
		dst.Opacity = src.Opacity
	case pClip:
		flag(ClipRect)
	case pLetterSpacing:
		dst.LetterSpacing = src.LetterSpacing
	case pTextShadow:
		dst.TextShadow = src.TextShadow
	case pWordSpacing:
		dst.WordSpacing = src.WordSpacing
	case pTextTransform:
		dst.TextTransform = src.TextTransform
	case pOverflowX:
		dst.Overflow = dst.Overflow&0xf0 | src.Overflow&0x0f
	case pOverflowY:
		dst.Overflow = dst.Overflow&0x0f | src.Overflow&0xf0
	case pFlexDirection:
		dst.Flex = dst.Flex&^FlexDirection | src.Flex&FlexDirection
	case pFlexWrap:
		dst.Flex = dst.Flex&^(FlexWrap|FlexWrapReverse) | src.Flex&(FlexWrap|FlexWrapReverse)
	case pFlexBasis:
		dst.Flex = dst.Flex&^FlexPctBasis | src.Flex&FlexPctBasis
	case pRowGap:
		dst.Flex = dst.Flex&^FlexPctRowGap | src.Flex&FlexPctRowGap
	case pColumnGap:
		dst.Flex = dst.Flex&^FlexPctColumnGap | src.Flex&FlexPctColumnGap
	}
}
