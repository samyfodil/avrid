// Package style computes each element's style with the CSS cascade: the
// user-agent style sheet, the presentational attributes the HTML standard
// maps to CSS, the page's style sheets and style="" attributes, and
// inheritance. Computed styles are fixed-size records in the page's style
// arena, shared between elements whose styles are equal; an element's Aux
// field holds its record's Ref.
package style

import (
	"math"
	"math/bits"
	"strings"
	"unsafe"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/font"
	"github.com/samyfodil/avrid/pagemem"
)

// Ext.Fit values, object-fit.
const (
	FitFill uint8 = iota
	FitContain
	FitCover
	FitNone
	FitScaleDown
)

const (
	bold   = font.Bold
	italic = font.Italic
	mono   = font.Mono
)

// A Style's Face holds, above its built-in face bits, 1 + the index in
// Env.Families of its web font family, or 0.
const (
	FamilyShift = 3
	MaxFamilies = 1<<(8-FamilyShift) - 1
)

// The fonts Chrome on Linux draws the families in, whose metrics lines
// with a built-in face take.
// FontBits record what Blink's rule that the monospace family alone draws
// text at 13/16 the size needs to know.
const (
	FontAbsSize   = 1 << iota // font-size is a length not relative to a font, here or on an ancestor
	FontMonospace             // font-family is just the monospace generic
	FontNoKern                // kerning is off: by font-feature-settings, else font-kerning: none
	FontNoLiga                // common ligatures are off: by font-feature-settings, else font-variant-ligatures
	// FontBits>>FontKeywordShift is the size keyword font-size took here or
	// inherited, 1 for xx-small to 8 for xxx-large, or 0.
	FontKeywordShift = 4
	fontKeyword      = 0xf << FontKeywordShift
)

// keywordSizes are the font-size keywords' sizes, xx-small to xxx-large,
// and Chrome's for the monospace family alone.
var keywordSizes = [2][8]float32{{9, 10, 13, 16, 18, 24, 32, 48}, {9, 10, 12, 13, 16, 20, 26, 39}}

// Style.Gen values, the built-in families.
const (
	GenSerif      = font.FamilySerif      // Liberation Serif, the default
	GenSans       = font.FamilySans       // Liberation Sans
	GenMono       = font.FamilyMono       // Liberation Mono
	GenDejaVuMono = font.FamilyDejaVuMono // DejaVu Sans Mono
	GenSystem     = font.FamilyNoto       // Noto Sans
	GenDejaVu     = font.FamilyDejaVu     // DejaVu Sans
)

type Display uint8

const (
	DisplayInline Display = iota
	DisplayBlock
	DisplayListItem
	DisplayInlineBlock
	DisplayNone
	DisplayTable
	DisplayInlineTable
	DisplayRowGroup
	DisplayHeaderGroup
	DisplayFooterGroup
	DisplayRow
	DisplayCell
	DisplayColumn
	DisplayColumnGroup
	DisplayCaption
	// DisplayContents makes no box: once styled, its element leaves the
	// tree and its children take its place (see dom.Document.Unwrap).
	DisplayContents
)

// BlockLevel reports whether boxes of display d stack vertically in a block
// container.
func (d Display) BlockLevel() bool {
	switch d {
	case DisplayBlock, DisplayListItem, DisplayTable:
		return true
	}
	return false
}

// TablePart reports whether d is internal to a table.
func (d Display) TablePart() bool { return d >= DisplayRowGroup && d <= DisplayCaption }

// Align is text-align in its low bits, with direction: rtl as AlignRTL
// and the bidi override its text is in.
type Align uint8

const (
	AlignStart Align = iota
	AlignLeft
	AlignCenter
	AlignRight
	AlignEnd
	AlignJustify

	AlignText Align = 0x07 // the bits text-align takes
	// AlignWebkit marks text-align's -webkit-left, -webkit-center and
	// -webkit-right, which align block-level children too.
	AlignWebkit Align = 0x08
	// AlignOverride marks text inside an element with unicode-bidi:
	// bidi-override or isolate-override, whose direction it takes, rtl
	// with AlignOverrideRTL.
	AlignOverrideRTL Align = 0x20
	AlignOverride    Align = 0x40
	AlignRTL         Align = 0x80
)

// Bidi is a unicode-bidi value.
type Bidi uint8

const (
	BidiNormal Bidi = iota
	BidiEmbed
	BidiIsolate
	BidiOverride
	BidiIsolateOverride
	BidiPlaintext
)

// RTL reports whether s has direction: rtl.
func (s *Style) RTL() bool { return s.Align&AlignRTL != 0 }

type WhiteSpace uint8

const (
	WSNormal WhiteSpace = iota
	WSNoWrap
	WSPre
	WSPreWrap
	WSPreLine
)

// withWrap is w with text-wrap-mode wrap if wrap, else nowrap, where the
// spaces it collapses or keeps have both.
func (w WhiteSpace) withWrap(wrap bool) WhiteSpace {
	switch {
	case wrap && w == WSNoWrap:
		return WSNormal
	case wrap && w == WSPre:
		return WSPreWrap
	case !wrap && w == WSNormal:
		return WSNoWrap
	case !wrap && w == WSPreWrap:
		return WSPre
	}
	return w
}

// Style.WrapStyle values, text-wrap-style.
const (
	WrapBalance = 1 + iota
	WrapStable
	WrapPretty
)

// Style.OverflowWrap values, overflow-wrap; 0 is normal.
const (
	WrapBreakWord = 1 + iota
	WrapAnywhere
)

// Style.WordBreak values, word-break; 0 is normal.
const (
	BreakAll = 1 + iota
	KeepAll
	BreakWord
	AutoPhrase
)

// Style.Caps values, font-variant-caps; 0 is normal.
const (
	CapsSmall = 1 + iota
	CapsAllSmall
	CapsPetite
	CapsAllPetite
	CapsUnicase
	CapsTitling
)

// CapsNames are font-variant-caps' keywords, by Style.Caps value.
var CapsNames = [...]string{"normal", "small-caps", "all-small-caps", "petite-caps", "all-petite-caps", "unicase", "titling-caps"}

// Paint.Ligatures holds two bits for each of font-variant-ligatures'
// groups, common, discretionary and historical ligatures and contextual
// alternates from the low bits up: LigOn or LigOff, 0 for normal.
const (
	LigOn   = 1
	LigOff  = 2
	LigNone = LigOff * 0x55 // none: every group off
)

// LigatureNames are the keywords of font-variant-ligatures' groups, on
// and off.
var LigatureNames = [4][2]string{{"common-ligatures", "no-common-ligatures"},
	{"discretionary-ligatures", "no-discretionary-ligatures"},
	{"historical-ligatures", "no-historical-ligatures"}, {"contextual", "no-contextual"}}

// Paint.Kerning values, font-kerning; 0 is auto.
const (
	KerningNormal = 1 + iota
	KerningNone
)

// VariantProps are the longhands of font-variant that avrid keeps but
// doesn't draw, and their keywords by group: a value takes one keyword
// of a group at most. Paint.Variants packs them in this order from the
// low bits, each group the index of its keyword plus one in as few bits
// as hold it, 0 for none.
var VariantProps = [...]struct {
	Name   string
	Groups [][]string
}{
	{"font-variant-numeric", [][]string{{"lining-nums", "oldstyle-nums"}, {"proportional-nums", "tabular-nums"},
		{"diagonal-fractions", "stacked-fractions"}, {"ordinal"}, {"slashed-zero"}}},
	{"font-variant-east-asian", [][]string{{"jis78", "jis83", "jis90", "jis04", "simplified", "traditional"},
		{"full-width", "proportional-width"}, {"ruby"}}},
	{"font-variant-alternates", [][]string{{"historical-forms"}}},
	{"font-variant-position", [][]string{{"sub", "super"}}},
	{"font-variant-emoji", [][]string{{"text", "emoji", "unicode"}}},
}

// VariantBits is where group g of VariantProps[p] is in Paint.Variants:
// its shift and mask.
func VariantBits(p, g int) (uint, uint32) {
	var shift uint
	for i := range VariantProps {
		for j, kws := range VariantProps[i].Groups {
			n := uint(bits.Len(uint(len(kws))))
			if i == p && j == g {
				return shift, (1<<n - 1) << shift
			}
			shift += n
		}
	}
	return 0, 0
}

// VariantMask is the bits of Paint.Variants VariantProps[p] takes.
func VariantMask(p int) uint32 {
	var m uint32
	for g := range VariantProps[p].Groups {
		_, gm := VariantBits(p, g)
		m |= gm
	}
	return m
}

// VariantText is VariantProps[p]'s value in v as Chrome computes it: its
// keywords in their groups' order, or normal.
func VariantText(v uint32, p int) string {
	var w []string
	for g, kws := range VariantProps[p].Groups {
		shift, m := VariantBits(p, g)
		if k := (v & m) >> shift; k != 0 {
			w = append(w, kws[k-1])
		}
	}
	if len(w) == 0 {
		return "normal"
	}
	return strings.Join(w, " ")
}

// Collapse reports whether runs of spaces and tabs collapse to one space.
func (w WhiteSpace) Collapse() bool { return w == WSNormal || w == WSNoWrap || w == WSPreLine }

// Wrap reports whether lines may break at spaces.
func (w WhiteSpace) Wrap() bool { return w != WSNoWrap && w != WSPre }

// KeepNewlines reports whether newlines force line breaks.
func (w WhiteSpace) KeepNewlines() bool { return w >= WSPre }

type VAlign uint8

const (
	VBaseline VAlign = iota
	VSub
	VSuper
	VTop
	VMiddle
	VBottom
	VTextTop
	VTextBottom
)

type BorderStyle uint8

const (
	BorderNone BorderStyle = iota
	BorderSolid
	BorderInset
	BorderOutset
	BorderGroove
	BorderRidge
	BorderDotted
	BorderDashed
	BorderDouble
	BorderHidden // as none, except that it wins in collapsed table borders
	BorderAuto   // outline-style: auto, Chrome's focus ring
)

const (
	DecoUnderline = 1
	DecoStrike    = 2
	DecoOverline  = 4
	DecoDotted    = 8
	DecoDashed    = 16
	DecoDouble    = 32
	DecoWavy      = 64
	// DecoStyles are the bits of text-decoration-style.
	DecoStyles = DecoDotted | DecoDashed | DecoDouble | DecoWavy
)

// DecoFromFont is text-decoration-thickness: from-font.
const DecoFromFont = -2

// The bits of Style.Underline: text-underline-offset is a length or a
// percentage of the font size, not auto.
const (
	UnderlineLength = 1 << iota
	UnderlinePct
)

type ListStyle uint8

const (
	ListNone ListStyle = iota
	ListDisc
	ListCircle
	ListSquare
	ListDecimal
	ListLowerAlpha
	ListUpperAlpha
	ListLowerRoman
	ListUpperRoman
	ListDisclosureClosed
	ListDisclosureOpen
)

// Flags mark lengths that are auto or percentages of the containing block,
// and a few keyword properties.
const (
	AutoLeft     = 1 << iota // margin-left: auto
	AutoRight                // margin-right: auto
	PctWidth                 // Width is a percentage
	PctHeight                // Height is a percentage
	PctMinWidth              // MinWidth is a percentage
	PctMaxWidth              // MaxWidth is a percentage
	BorderBox                // box-sizing: border-box
	Hidden                   // visibility: hidden
	FitContent               // width: fit-content
	LineHeightPx             // LineHeight is a length in px, not a multiple of Size
	NewBFC                   // display: flow-root, or overflow other than visible
	ListInside               // list-style-position: inside
	ZAuto                    // z-index: auto
	AutoTop                  // top: auto; AutoRight..AutoLeft follow as AutoTop<<side
	autoInsetRight
	autoInsetBottom
	autoInsetLeft
	PctTop // top is a percentage; the other sides follow as PctTop<<side
	pctInsetRight
	pctInsetBottom
	pctInsetLeft
	InlineStatic // absolutely positioned, and inline-level before blockification
	AutoMarginTop
	AutoMarginBottom
	ClipRect      // clip is a rect(); Clip holds its offsets
	FlexBox       // display: flex, inline-flex, grid or inline-grid (Ext.Grid)
	AutoMinWidth  // min-width: auto
	AutoMinHeight // min-height: auto
	FlexItem      // a child of a flex or grid container
	Calc          // some lengths are in Ext.Calc
	Collapse      // border-collapse: collapse
	CaptionBottom // caption-side: bottom
)

// Style.Scheme values.
const (
	SchemeLight = iota
	SchemeDark
)

// Ext.SizeKw values.
const (
	SizeMinContent = 1 + iota
	SizeMaxContent
)

// Ext.Calc slots.
const (
	SlotWidth = iota
	SlotHeight
	SlotMinWidth
	SlotMaxWidth
	SlotMinHeight
	SlotMaxHeight
	SlotMargin // + side
	SlotPad    = SlotMargin + 4
	SlotInset  = SlotPad + 4
	SlotBasis  = SlotInset + 4 // flex-basis
	NumSlots   = SlotBasis + 1
)

// Style.Flex holds flex-direction, flex-wrap and which flex lengths are
// percentages.
const (
	FlexRow           = 0
	FlexRowReverse    = 1
	FlexColumn        = 2
	FlexColumnReverse = 3
	FlexDirection     = 3 // the bits flex-direction takes
	FlexWrap          = 4
	FlexWrapReverse   = 8 // with FlexWrap
	FlexPctBasis      = 16
	FlexPctRowGap     = 32
	FlexPctColumnGap  = 64
)

// BreakKind is how break-before, break-after or break-inside breaks
// columns: a page break does not break them.
type BreakKind uint8

const (
	BreakAuto BreakKind = iota
	BreakAvoid
	BreakColumn
)

// BoxAlign is a value of justify-content, align-content, align-items or
// align-self. BoxNormal is the initial value of each, auto for align-self.
type BoxAlign uint8

const (
	BoxNormal BoxAlign = iota
	BoxStretch
	BoxStart
	BoxEnd
	BoxFlexStart
	BoxFlexEnd
	BoxCenter
	BoxRight
	BoxBaseline
	BoxLastBaseline
	BoxSpaceBetween
	BoxSpaceAround
	BoxSpaceEvenly
)

// BasisContent is the flex-basis content keyword.
const BasisContent = -2

// MaxContent is a max-height of an intrinsic size keyword (fit-content,
// min-content, max-content): the box's content height.
const MaxContent = -2

// ClipAuto marks an auto side of a clip rect.
const ClipAuto = float32(1 << 30)

type Float uint8

const (
	FloatNone Float = iota
	FloatLeft
	FloatRight
)

type Clear uint8

const (
	ClearNone Clear = iota
	ClearLeft
	ClearRight
	ClearBoth
)

type Position uint8

const (
	PosStatic Position = iota
	PosRelative
	PosAbsolute
	PosFixed
	PosSticky
)

type Transform uint8

const (
	TransformNone Transform = iota
	TransformUppercase
	TransformLowercase
	TransformCapitalize
	// TransformMathAuto draws a lone letter in its mathematical italic
	// form.
	TransformMathAuto
)

// Style.Math bits.
const (
	// MathBox marks a MathML element with display: math or block math,
	// laid out by the math layout (see Display, which tells which).
	MathBox = 1 << iota
	// MathCompact is math-style: compact, MathShiftCompact math-shift:
	// compact. Both are inherited.
	MathCompact
	MathShiftCompact
)

// Ext.MathLen indices: an operator's lspace and rspace (mpadded's lspace
// too), mpadded's and mspace's height and depth, mpadded's voffset, an
// operator's minsize and maxsize, and a fraction's linethickness.
const (
	MathLSpace = iota
	MathRSpace
	MathHeight
	MathDepth
	MathVOffset
	MathMinSize
	MathMaxSize
	MathThickness
	mathLens
)

// Overflow values, x in the low three bits of Style.Overflow and y in
// the three above the fourth.
const (
	OverflowVisible = iota
	OverflowHidden
	OverflowClip
	OverflowScroll
	OverflowAuto
)

// Style.Overflow bits marking the scroll bars whose room the padding
// includes: GutterBottom for a horizontal bar, GutterSide for a vertical.
const (
	GutterBottom = 0x08
	GutterSide   = 0x80
)

// OverflowX and OverflowY are s's overflow-x and overflow-y.
func (s *Style) OverflowX() uint8 { return s.Overflow & 7 }
func (s *Style) OverflowY() uint8 { return s.Overflow >> 4 & 7 }

// Size containment and container types.
const (
	ContainInlineSize = 1
	ContainSize       = 2
)

// The Ext.Contains bits: the containment contain applies but size's.
const (
	ContainLayout = 1 << iota
	ContainStyle
	ContainPaint
)

// Auto is the value of an unset width, height or max size.
const Auto = -1

// Sides index Margin, Pad and Border.
const (
	Top = iota
	Right
	Bottom
	Left
)

// Style is a computed style. It holds no pointers, so a record in page memory
// is read by casting.
type Style struct {
	Display       Display
	Face          uint8 // font.Bold | font.Italic | font.Mono, and a web font family << FamilyShift
	Gen           uint8 // for a built-in face, the font Chrome would draw in: Gen*
	FontBits      uint8 // FontAbsSize | FontMonospace | FontNoKern | FontNoLiga
	Align         Align
	AlignLast     Align // text-align-last plus one; 0 is auto
	WhiteSpace    WhiteSpace
	Deco          uint8
	List          ListStyle
	VAlign        VAlign
	BorderStyle   BorderStyle    // the style borders are drawn in: the first side's that has one
	SideStyle     [4]BorderStyle // each side's border-style
	Float         Float
	Clear         Clear
	Position      Position
	TextTransform Transform
	Overflow      uint8
	Flex          uint8
	Bidi          Bidi     // unicode-bidi, which is not inherited
	Scheme        uint8    // SchemeDark when color-scheme makes the element dark
	Writing       uint8    // writing-mode and text-orientation (see WritingMode)
	Weight        uint16   // font-weight, 1-1000
	MoreFaces     [2]uint8 // the web font families after Face's, which draw what it lacks
	Math          uint8    // MathBox | MathCompact | MathShiftCompact
	MathDepth     int8     // math-depth
	Bars          uint8    // scrollbar-width: BarsThin or BarsNone, 0 for auto
	WrapStyle     uint8    // text-wrap-style: WrapBalance, WrapStable or WrapPretty, 0 for auto
	PlainEdit     bool     // in contenteditable="plaintext-only" content, whose white space Chrome keeps
	Caps          uint8    // font-variant-caps: a Caps value, 0 for normal
	FontFeat      bool     // Paint sets font features besides caps, kerning and common ligatures
	Underline     uint8    // UnderlineLength or UnderlinePct when text-underline-offset is UnderlineOffset, 0 for auto
	OverflowWrap  uint8    // overflow-wrap: WrapBreakWord or WrapAnywhere, 0 for normal
	WordBreak     uint8    // word-break: BreakAll, KeepAll, BreakWord or AutoPhrase, 0 for normal
	Flags         uint32
	Size          float32   // font size, px
	LineHeight    float32   // multiple of Size (or px, see LineHeightPx); 0 is normal (the font's own line spacing)
	Color         uint32    // RGBA, r in the low byte
	Background    uint32    // 0: none
	BorderColor   [4]uint32 // 0: currentColor
	Margin        [4]float32
	Pad           [4]float32
	Border        [4]float32 // widths: 0 on sides whose style is none

	Width, Height        float32 // Auto, px, or a percentage (see Flags)
	MinWidth, MaxWidth   float32
	MinHeight, MaxHeight float32

	TextIndent float32 // px, plus IndentPct percent of the containing block's width
	IndentPct  float32
	Shift      float32    // baseline offset from the block's baseline (sub, super), px
	Spacing    [2]float32 // border-spacing, px: horizontal, vertical

	UnderlineOffset float32 // text-underline-offset (see Underline)

	Inset         [4]float32 // top, right, bottom, left: px or percentages (see Flags)
	ZIndex        int32
	Opacity       float32
	LetterSpacing float32 // px added after each character
	WordSpacing   float32 // px added to each space

	BgImage    pagemem.Ref // the top background layer's Image, 0: none
	ListImage  pagemem.Ref // list-style-image's Image, 0: none
	Ext        pagemem.Ref // the Ext record, 0: initial values
	TextShadow pagemem.Ref // the text-shadow list, as Ext.Shadow; 0: none
	// TextFill is the style of the nearest ancestor with background-clip:
	// text, whose background the text is painted with; 0: none.
	TextFill pagemem.Ref
	// Family is the font-family list as getComputedStyle prints it: a
	// uint32 length, then the text; 0 for the default family.
	Family pagemem.Ref
	// Decos is the list of the decorations drawn across the box's text
	// (see Decorations); 0: none.
	Decos pagemem.Ref
	// Zoom is the effective zoom: the product of the zoom of the element
	// and of its ancestors, 0 for 1. Lengths are computed zoomed by it.
	Zoom float32
}

// ZoomFactor is s's effective zoom.
func (s *Style) ZoomFactor() float32 {
	if s.Zoom == 0 {
		return 1
	}
	return s.Zoom
}

// Decoration is a text decoration a decorating box draws across the text
// inside it, its descendants' included: the box's text-decoration-line,
// -style, -color and -thickness and its text-underline-offset, with its
// font size and baseline offset (see Style.Shift), which place the lines.
type Decoration struct {
	Lines     uint8 // DecoUnderline | DecoStrike | DecoOverline
	Style     uint8 // one of DecoStyles, 0 for solid
	Underline uint8 // as Style.Underline
	_         uint8
	Color     uint32  // RGBA
	Thickness float32 // px, or Auto or DecoFromFont
	Offset    float32 // as Style.UnderlineOffset
	Size      float32
	Shift     float32
}

// Decorations is the decoration list at ref, in m, the outermost
// decorating box's first.
func Decorations(m *pagemem.Memory, ref pagemem.Ref) []Decoration {
	if ref == 0 {
		return nil
	}
	return unsafe.Slice((*Decoration)(m.Ptr(ref+4)), m.U32(ref))
}

// BorderImage is border-image. Source is its image, 0 for none. Slice is
// border-image-slice's numbers, or percentages for the sides in SlicePct,
// and Fill its fill; Width is border-image-width's lengths plus WidthPct
// percent, or numbers for the sides in WidthNum, or auto for those in
// WidthAuto, with a percentage in those in WidthHasPct; Outset is
// border-image-outset's lengths, or numbers for the sides in OutsetNum;
// Repeat its horizontal and vertical rules. Sides are top, right, bottom,
// left.
type BorderImage struct {
	Source                                   pagemem.Ref
	Slice, Width, WidthPct, Outset           [4]float32
	SlicePct, WidthNum, WidthAuto, OutsetNum uint8
	WidthHasPct                              uint8
	Fill                                     bool
	Repeat                                   [2]uint8
}

// Border image rules.
const (
	ImageStretch = iota
	ImageRepeat
	ImageRound
	ImageSpace
)

// InitialBorderImage is border-image's initial value.
var InitialBorderImage = BorderImage{Slice: [4]float32{100, 100, 100, 100}, SlicePct: 15, Width: [4]float32{1, 1, 1, 1}, WidthNum: 15, OutsetNum: 15}

// Overscroll behaviors.
const (
	OverscrollAuto = iota
	OverscrollContain
	OverscrollNone
)

// Ext holds the properties few elements set, out of line so that Style,
// copied and hashed several times per element, stays small. Records are
// interned like styles.
type Ext struct {
	Zoom float32    // zoom, 0 for normal
	Clip [4]float32 // clip: rect() offsets from the border box's top left, or ClipAuto
	// Given is the margins, then the paddings, in px as given where Margin
	// or Pad holds them cut to a 64th of a pixel, else 0.
	Given [8]float32
	// Radius is the corner radii, top left, top right, bottom right, bottom
	// left, each horizontal then vertical: px plus RadiusPct percent of the
	// border box, at least 0.
	Radius    [4][2]float32
	RadiusPct [4][2]float32

	BgPos    [2]float32 // background-position: px offsets
	BgPosPct [2]float32 // plus percentages of the space the image leaves
	// BgSize is the background-size, px plus BgSizePct percent, of each
	// axis whose Bg flags aren't auto.
	BgSize    [2]float32
	BgSizePct [2]float32
	BgFlags   uint32
	// BgLists holds background-position, -size, -repeat and -attachment
	// when they list more than one layer: a uint32 count, then that many
	// BgItems. The fields above are the first.
	BgLists [4]pagemem.Ref
	// Mask is the mask-image layers and their mask-position, -size,
	// -repeat, -origin, -clip and -mode, kept as the background's are.
	Mask Layers

	Justify, AlignItems, AlignSelf, AlignContent BoxAlign
	JustifyItems, JustifySelf                    BoxAlign
	// Grid marks a grid container, display grid or inline-grid, which
	// also sets FlexBox. GridFlow is grid-auto-flow.
	Grid     bool
	GridFlow uint8
	// GridTemplate is grid-template-columns and -rows, GridAuto
	// grid-auto-columns and -rows: track lists (see GridTracks), 0 for none
	// or auto. GridAreas is grid-template-areas (see GridAreas).
	GridTemplate [2]pagemem.Ref
	GridAuto     [2]pagemem.Ref
	GridAreas    pagemem.Ref
	// GridPlace is grid-column-start, -end, grid-row-start and -end.
	GridPlace    [4]GridLine
	Grow, Shrink float32
	// Ratio is the preferred aspect ratio, width over height, 0 for auto;
	// RatioAuto keeps a replaced element's natural ratio when it has one;
	// with Ratio 0 it changes nothing.
	Ratio     float32
	RatioAuto bool
	// RatioWH is the ratio's width and height as given, for its computed
	// value; zero when the ratio is auto alone.
	RatioWH [2]float32
	// Fit is object-fit; FitPos and FitPosPct are object-position, px
	// plus percentages of the space the content leaves, when FitPosSet,
	// with its BgPosLenX and BgPosLenY in FitPosFlags.
	Fit         uint8
	FitPosSet   bool
	FitPosFlags uint32
	// TableFixed is table-layout: fixed.
	TableFixed bool
	// NoAppearance is appearance: none: a form control drops its native
	// look.
	NoAppearance bool
	// NoResize is resize: none.
	NoResize bool
	// Contain is the size containment contain applies: ContainSize or
	// ContainInlineSize, and Contains the rest of it. Container is
	// container-type, which applies the same containment, and
	// ContainerNames the hashes of container-name's first four names,
	// ContainerText all of them (see Text).
	Contain        uint8
	Contains       uint8
	Container      uint8
	ContainerNames [4]uint32
	ContainerText  pagemem.Ref
	// Anims and Trans are the text of the element's computed animation
	// and transition properties (see AnimText), 0 for their initial
	// values.
	Anims, Trans pagemem.Ref
	// DecoOwn is the element's own text-decoration line and style bits,
	// before those of its ancestors are added, DecoColor its
	// text-decoration-color, 0 for currentColor, and DecoThick its
	// text-decoration-thickness, px, or Auto or DecoFromFont.
	DecoOwn   uint8
	DecoColor uint32
	DecoThick float32
	// Intrinsic is contain-intrinsic-width and -height, px, or Auto for
	// none; IntrinsicAuto has bit 0 or 1 if the width or height is auto,
	// which takes the size last laid out while it was not skipped.
	Intrinsic     [2]float32
	IntrinsicAuto uint8
	// ContentVis is content-visibility: 0 for visible, CVAuto or CVHidden.
	ContentVis uint8
	// Native marks a text field or button drawn in its native look (see
	// NativeLook), which the author's border or background replaces.
	Native            uint8
	FitPos, FitPosPct [2]float32
	Basis             float32 // Auto, BasisContent, px or a percentage (see Flex)
	Order             int32
	RowGap, ColumnGap float32 // px or percentages (see Flex)

	OutlineColor  uint32 // 0: currentColor
	OutlineWidth  float32
	OutlineOffset float32
	OutlineStyle  BorderStyle // BorderNone: no outline; auto draws solid
	// ScrollMargin is scroll-margin's px for each side, and ScrollPad and
	// ScrollPadPct scroll-padding's px and percentages for the sides set
	// in ScrollPadSet; the others are auto.
	ScrollMargin, ScrollPad, ScrollPadPct [4]float32
	ScrollPadSet                          uint8
	// Overscroll is overscroll-behavior-x, then -y.
	Overscroll  [2]uint8
	BorderImage BorderImage
	// GapSet is set for column-gap, then row-gap, if not normal.
	GapSet [2]bool
	// ColumnFillAuto is column-fill: auto, ColumnSpanAll column-span: all.
	ColumnFillAuto bool
	ColumnSpanAll  bool
	// Columns is column-count, 0 for auto, and ColumnWidth column-width,
	// px or Auto. RuleColor (0: currentColor), RuleWidth and RuleStyle are
	// column-rule's.
	Columns     uint32
	ColumnWidth float32
	RuleColor   uint32
	RuleWidth   float32
	RuleStyle   BorderStyle
	// BreakBefore, BreakAfter and BreakInside are break-before, -after
	// and -inside, as they break columns. Orphans and Widows are
	// inherited.
	BreakBefore, BreakAfter, BreakInside BreakKind
	Orphans, Widows                      uint32
	// Shadow is the box-shadow list: a uint32 count, then that many
	// Shadows, the top one first. 0: none.
	Shadow pagemem.Ref
	// Filter is the filter list (see Filters); 0: none. Backdrop is
	// backdrop-filter's.
	Filter   pagemem.Ref
	Backdrop pagemem.Ref

	// Transform has TransformFn set if transform is not none: its
	// functions multiply to the 2D matrix Linear (a, b, c, d: x' = a x +
	// c y + e, y' = b x + d y + f), in doubles as Chrome multiplies
	// them, with e and f in TE and TF as px plus
	// multiples of the border box's width and height. TransformMove is set
	// if translate is not none, moving the box Move px plus MovePct
	// percent; TransformRotate if rotate is, by Rotate degrees, and
	// TransformScale if scale is, by Scale. MoveProg holds, for an axis
	// whose translation is not px plus a percentage, as min(10px, 50%) is
	// not, its Calc program of the border box's size there, Move then
	// being what it comes to on an empty box. They all act around the point
	// transform-origin puts Origin px plus OriginPct percent into the
	// border box. MoveZ, RotAxis (zero for z) and ScaleZ are what they do
	// out of the plane.
	Transform         uint32
	Linear            [4]float64
	TE, TF            [3]float32
	ListProg          [2]ProgTerm
	Move              [2]float32
	MovePct           [2]float32
	MoveProg          [2]pagemem.Ref
	Rotate            float32
	Scale             [2]float32
	Origin, OriginPct [2]float32
	MoveZ, ScaleZ     float32
	RotAxis           [3]float32
	// T3 is the transform list's functions (see T3Fns) if one of them is
	// 3D, else 0, and OriginZ transform-origin's z. Persp is perspective,
	// 0 for none, seen from PerspOrigin px plus PerspOriginPct percent
	// into the border box. Space holds backface-visibility and
	// transform-style.
	T3 pagemem.Ref
	// TList is the transform list's text as Chrome's computed style map
	// reifies it (see applier.transform), 0 if it has none.
	TList                       pagemem.Ref
	OriginZ                     float32
	Persp                       float32
	PerspOrigin, PerspOriginPct [2]float32
	// OriginPcts has a bit for each axis of transform-origin (bits 0
	// and 1) and perspective-origin (2 and 3) given as a percentage or a
	// keyword, for their computed values.
	OriginPcts uint8
	Space      uint8
	// Turn is how a box whose writing mode is orthogonal to its parent's
	// turns its content, laid out as horizontal text, with TransformTurn:
	// TurnCW or TurnCCW, before its own transforms.
	Turn uint8
	// Will has WillComposite if Chrome composites the box in a layer of
	// its own: will-change names opacity or a transform, or an animation
	// of one has not ended; and WillTransform if it is a transform.
	// WillText is what it names, as Chrome computes it (see Text), 0 for
	// auto.
	Will     uint8
	WillText pagemem.Ref
	// Isolate is isolation: isolate, which makes the box a stacking
	// context.
	Isolate bool
	// SmoothScroll is scroll-behavior smooth: the box, or the viewport for
	// the root, scrolls smoothly for a scroll whose behavior is auto.
	SmoothScroll bool
	// Blend is mix-blend-mode, as an index in BlendModes, 0 for normal: a
	// box with another is a stacking context, blended into what is under
	// it in the nearest one around it.
	Blend uint8
	// BgBlend is background-blend-mode, BgBlendN modes of 4 bits each
	// as indexes in BlendModes, the first lowest; 0 modes for normal.
	BgBlend  uint32
	BgBlendN uint8
	// Ellipsis is text-overflow: ellipsis.
	Ellipsis bool
	// WebkitBox is set if display is -webkit-box or -webkit-inline-box,
	// laid out as flow-root, BoxVertical if -webkit-box-orient is
	// vertical, and LineClamp is -webkit-line-clamp, 0 for none: the lines
	// a vertical -webkit-box is as tall as, the last ending in an ellipsis.
	WebkitBox, BoxVertical bool
	LineClamp              uint16

	Paint Paint // inherited

	// Calc holds the lengths with a percentage part that their Style
	// field can't: a margin, padding or inset percentage, a min-height or
	// max-height percentage, or a calc() that mixes px and percentages.
	// Slot i is px, then percent, if CalcSet has bit i; Style.Flags then
	// has Calc, and the Style field holds what applies when the
	// percentage can't be resolved: the px part for margins, paddings,
	// insets and minimums (as a percentage of zero would leave), else none.
	// A slot whose Prog is set holds the Calc program there instead.
	Calc    [NumSlots][2]float32
	CalcSet uint32
	Prog    [NumSlots]pagemem.Ref

	// SizeFn holds, for a width, height, min-width or min-height set to a
	// calc-size() of a size keyword, the Calc program of its calculation,
	// whose percentage base is the size the keyword gives.
	SizeFn [SlotMaxHeight + 1]pagemem.Ref
	// FitHeight says height is fit-content, min-content or max-content,
	// which sizes the box to its content where auto stretches it.
	FitHeight bool
	// SizeKw is, for a width, min-width, max-width or min-height of
	// min-content or max-content, SizeMinContent or SizeMaxContent, else 0.
	SizeKw [SlotMaxHeight + 1]uint8

	// FirstLine is the style of a block container's ::first-line, or 0.
	FirstLine pagemem.Ref

	// MathLen is the lengths MathML attributes give, indexed by MathLSpace
	// and the constants after it, px or Auto; those with their bit in
	// MathPct set are fractions of their default.
	MathLen [mathLens]float32
	MathPct uint8
	// BrDisplay, BrPosition and BrFloat are a <br>'s display, position
	// and float as it computes them; it is laid out as a line break all
	// the same, inline, static and not floated.
	BrDisplay  Display
	BrPosition Position
	BrFloat    Float

	// Marker is the style of a list item's ::marker, or 0. Its content,
	// when MarkerKind is MarkerContent, is the MarkerLen bytes at
	// MarkerText, where MarkerList and a ListStyle stand for
	// counter(list-item).
	Marker     pagemem.Ref
	MarkerText pagemem.Ref
	MarkerLen  uint16
	MarkerKind uint8
	_          uint8
	// Placeholder is the style of a text field's ::placeholder, or 0.
	Placeholder pagemem.Ref
	// Track and Thumb are the styles of a range input's
	// ::-webkit-slider-runnable-track and ::-webkit-slider-thumb, or 0,
	// and Inner that of a number input's ::-webkit-inner-spin-button or a
	// search field's ::-webkit-search-cancel-button.
	Track, Thumb, Inner pagemem.Ref
	// Counters, on the document's style, is the page's table of counter
	// styles (see ListCustom).
	Counters pagemem.Ref
	// Exact, if not 0, lists the colors given in a space other than
	// legacy sRGB (see ExactColor).
	Exact pagemem.Ref
}

// content-visibility values.
const (
	CVAuto = 1 + iota
	CVHidden
)

// SizeContained is the size containment x's box has: ContainSize,
// ContainInlineSize or 0.
func (x *Ext) SizeContained() uint8 { return max(x.Contain, x.Container) }

// Marker content kinds.
const (
	MarkerNormal = iota
	MarkerNone
	MarkerContent
)

// SizeOf applies the calc-size() calculation of size property slot, if
// it has one, to v, the size its keyword gives.
func (x *Ext) SizeOf(m *pagemem.Memory, slot int, v float32) float32 {
	if x.SizeFn[slot] == 0 {
		return v
	}
	return max(RunCalc(CalcProg(m, x.SizeFn[slot]), v), 0)
}

// Rounded reports whether any corner has a radius.
func (x *Ext) Rounded() bool {
	return x.Radius != [4][2]float32{} || x.RadiusPct != [4][2]float32{}
}

// CalcAt is the length in Calc slot i with percentages of base.
func (x *Ext) CalcAt(m *pagemem.Memory, i int, base float32) float32 {
	if x.Prog[i] != 0 {
		return RunCalc(CalcProg(m, x.Prog[i]), base)
	}
	return x.Calc[i][0] + x.Calc[i][1]*base/100
}

// Ext.Space bits, and transform-box's keyword, its index in
// TransformBoxes shifted up by TransformBoxShift.
const (
	BackfaceHidden = 1 << iota
	Preserve3D

	TransformBoxShift = 2
	TransformBoxMask  = 7 << TransformBoxShift
	// TransformAttr is set where an SVG element's transform attribute, a
	// presentation attribute of transform, is its value: no rule sets
	// transform.
	TransformAttr = 1 << 5
)

// TransformBoxes are transform-box's keywords, its initial value first.
var TransformBoxes = [...]string{"view-box", "content-box", "border-box", "fill-box", "stroke-box"}

// The Ext.Will bits: WillComposite, and WillTransform if it is for a
// transform, which keeps Chrome from drawing the box's text LCD
// antialiased.
const (
	WillComposite = 1 << iota
	WillTransform
)

// T3Fn is a function of a transform list with a 3D one, Kind one of the
// T3 constants, its arguments in V.
type T3Fn struct {
	Kind uint32
	V    [16]float32
}

// T3Fn kinds.
const (
	T3Translate = iota // x, y, z px; x and y fractions of the width and height
	T3Scale            // x, y, z
	T3Rotate           // the axis x, y, z; degrees
	T3Skew             // x and y degrees
	T3Matrix           // matrix3d's 16 values, column by column
	T3Persp            // the distance, 0 for none
)

// maxT3 is the most functions a list with a 3D one may have: a longer one
// draws flattened.
const maxT3 = 32

// T3Fns is the transform list at ref.
func T3Fns(m *pagemem.Memory, ref pagemem.Ref) []T3Fn {
	if ref == 0 {
		return nil
	}
	return unsafe.Slice((*T3Fn)(m.Ptr(ref+4)), m.U32(ref))
}

// Is3D reports whether x's transforms leave the plane.
func (x *Ext) Is3D() bool {
	return x.T3 != 0 || x.Transform&TransformMove != 0 && x.MoveZ != 0 ||
		x.Transform&TransformRotate != 0 && x.RotAxis != [3]float32{} ||
		x.Transform&TransformScale != 0 && x.ScaleZ != 1
}

// Matrix4 is the 4×4 matrix x's transforms map a border box w×h with,
// points measured from its top left, row by row for column vectors.
func (x *Ext) Matrix4(m *pagemem.Memory, w, h float32) [16]float64 {
	ox := float64(x.Origin[0] + x.OriginPct[0]*w/100)
	oy := float64(x.Origin[1] + x.OriginPct[1]*h/100)
	oz := float64(x.OriginZ)
	r := Translate4(ox, oy, oz)
	if x.Transform&TransformMove != 0 {
		tx, ty := x.move(m, w, h)
		r = Mul4(&r, Translate4(float64(tx), float64(ty), float64(x.MoveZ)))
	}
	if x.Transform&TransformRotate != 0 {
		if a := x.RotAxis; a != [3]float32{} {
			r = Mul4(&r, rotate4(float64(a[0]), float64(a[1]), float64(a[2]), float64(x.Rotate)))
		} else {
			r = Mul4(&r, rotate4(0, 0, 1, float64(x.Rotate)))
		}
	}
	if x.Transform&TransformScale != 0 {
		r = Mul4(&r, [16]float64{float64(x.Scale[0]), 0, 0, 0, 0, float64(x.Scale[1]), 0, 0, 0, 0, float64(x.ScaleZ), 0, 0, 0, 0, 1})
	}
	if x.Transform&TransformFn != 0 {
		if fns := T3Fns(m, x.T3); fns != nil {
			for i := range fns {
				r = Mul4(&r, fnMatrix(&fns[i], w, h))
			}
		} else {
			l := x.Linear
			tx, ty := x.ListMove(m, w, h)
			r = Mul4(&r, [16]float64{l[0], l[2], 0, float64(tx), l[1], l[3], 0, float64(ty), 0, 0, 1, 0, 0, 0, 0, 1})
		}
	}
	return Mul4(&r, Translate4(-ox, -oy, -oz))
}

func fnMatrix(f *T3Fn, w, h float32) [16]float64 {
	v := func(i int) float64 { return float64(f.V[i]) }
	switch f.Kind {
	case T3Translate:
		return Translate4(v(0)+float64(f.V[3]*w), v(1)+float64(f.V[4]*h), v(2))
	case T3Scale:
		return [16]float64{v(0), 0, 0, 0, 0, v(1), 0, 0, 0, 0, v(2), 0, 0, 0, 0, 1}
	case T3Rotate:
		return rotate4(v(0), v(1), v(2), v(3))
	case T3Skew:
		return [16]float64{1, math.Tan(v(0) * math.Pi / 180), 0, 0, math.Tan(v(1) * math.Pi / 180), 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1}
	case T3Matrix:
		var r [16]float64
		for c := range 4 {
			for k := range 4 {
				r[4*k+c] = v(4*c + k)
			}
		}
		return r
	case T3Persp:
		r := Translate4(0, 0, 0)
		if f.V[0] > 0 {
			r[14] = -1 / v(0)
		}
		return r
	}
	return Translate4(0, 0, 0)
}

// Translate4 is the 4×4 matrix of a translation.
func Translate4(x, y, z float64) [16]float64 {
	return [16]float64{1, 0, 0, x, 0, 1, 0, y, 0, 0, 1, z, 0, 0, 0, 1}
}

// Perspective4 is the 4×4 matrix of perspective d seen from (x, y).
func Perspective4(d, x, y float64) [16]float64 {
	p := Translate4(0, 0, 0)
	p[14] = -1 / d
	t, u := Translate4(x, y, 0), Translate4(-x, -y, 0)
	r := Mul4(&t, p)
	return Mul4(&r, u)
}

// rotate4 is the rotation by deg degrees about the axis (x, y, z), as
// Chrome builds it.
func rotate4(x, y, z, deg float64) [16]float64 {
	n := math.Sqrt(float64(x*x) + float64(y*y) + float64(z*z))
	if n == 0 {
		return Translate4(0, 0, 0)
	}
	x, y, z = x/n, y/n, z/n
	s, c := SinCosDegrees(deg)
	switch {
	case x == 0 && y == 0:
		if z < 0 {
			s = -s
		}
		return [16]float64{c, -s, 0, 0, s, c, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1}
	case y == 0 && z == 0:
		if x < 0 {
			s = -s
		}
		return [16]float64{1, 0, 0, 0, 0, c, -s, 0, 0, s, c, 0, 0, 0, 0, 1}
	case x == 0 && z == 0:
		if y < 0 {
			s = -s
		}
		return [16]float64{c, 0, s, 0, 0, 1, 0, 0, -s, 0, c, 0, 0, 0, 0, 1}
	}
	p := func(a, b float64) float64 { return float64(a * b) }
	t := 1 - c
	return [16]float64{
		p(t, p(x, x)) + c, p(t, p(x, y)) - p(s, z), p(t, p(x, z)) + p(s, y), 0,
		p(t, p(x, y)) + p(s, z), p(t, p(y, y)) + c, p(t, p(y, z)) - p(s, x), 0,
		p(t, p(x, z)) - p(s, y), p(t, p(y, z)) + p(s, x), p(t, p(z, z)) + c, 0,
		0, 0, 0, 1,
	}
}

// Mul4 is a times b: b applied first. Each product is rounded on its own.
func Mul4(a *[16]float64, b [16]float64) [16]float64 {
	var r [16]float64
	for i := range 4 {
		for j := range 4 {
			var v float64
			for k := range 4 {
				v += float64(a[4*i+k] * b[4*k+j])
			}
			r[4*i+j] = v
		}
	}
	return r
}

// Ext.Transform bits.
const (
	TransformFn = 1 << iota
	TransformMove
	TransformRotate
	TransformScale
	TransformTurn
)

// Ext.Turn values.
const (
	TurnCW = 1 + iota
	TurnCCW
)

// Moves reports whether x's transforms only move the box: no rotation,
// scale, skew or other function.
func (x *Ext) Moves() bool {
	return x.Transform&(TransformRotate|TransformScale|TransformTurn) == 0 &&
		(x.Transform&TransformFn == 0 || x.Linear == [4]float64{1, 0, 0, 1})
}

// Offset is how far x's transforms move a border box w×h, if they only
// move it.
func (x *Ext) Offset(m *pagemem.Memory, w, h float32) (dx, dy float32) {
	if x.Transform&TransformFn != 0 {
		dx, dy = x.ListMove(m, w, h)
	}
	if x.Transform&TransformMove != 0 {
		mx, my := x.move(m, w, h)
		dx, dy = dx+mx, dy+my
	}
	return dx, dy
}

// ProgTerm is a translation of the transform list that is not px plus a
// percentage, as min(10px, 50%) is not: K times what Calc program Prog
// gives for the border box's width, or its height if Axis is 1, added to
// its e and f.
type ProgTerm struct {
	Prog pagemem.Ref
	Axis uint32
	K    [2]float32
}

// ListMove is the translation of the transform list, for a border box w×h.
func (x *Ext) ListMove(m *pagemem.Memory, w, h float32) (dx, dy float32) {
	dx, dy = x.TE[0]+float32(x.TE[1]*w)+float32(x.TE[2]*h), x.TF[0]+float32(x.TF[1]*w)+float32(x.TF[2]*h)
	for _, t := range x.ListProg {
		if t.Prog != 0 {
			v := RunCalc(CalcProg(m, t.Prog), [2]float32{w, h}[t.Axis])
			dx, dy = dx+float32(t.K[0]*v), dy+float32(t.K[1]*v)
		}
	}
	return dx, dy
}

// move is the translate property's translation, for a border box w×h.
func (x *Ext) move(m *pagemem.Memory, w, h float32) (dx, dy float32) {
	d := [2]float32{x.Move[0] + x.MovePct[0]*w/100, x.Move[1] + x.MovePct[1]*h/100}
	for i, base := range [2]float32{w, h} {
		if x.MoveProg[i] != 0 {
			d[i] = RunCalc(CalcProg(m, x.MoveProg[i]), base)
		}
	}
	return d[0], d[1]
}

// Parts is a box's transforms as Chrome's property trees keep them: Ops,
// the matrix of the transforms alone, in floats where they keep the box
// upright and else in doubles, and Pivot, the transform origin from the
// border box's top left, which Chrome applies where the box is on the
// page. M is Affine's matrix. Ops is zero for a turned box.
type Parts struct {
	Ops   [6]float64
	Pivot [2]float32
	M     [6]float32
}

// Affine is the matrix x's transforms map a border box w×h with, points
// measured from its top left: a, b, c, d, e, f, mapping (x, y) to
// (a x + c y + e, b x + d y + f). A turned box is w×h before it turns.
func (x *Ext) Affine(mem *pagemem.Memory, w, h float32) [6]float32 {
	return x.AffineParts(mem, w, h).M
}

// AffineParts is Affine's matrix and the Parts it is made of.
func (x *Ext) AffineParts(mem *pagemem.Memory, w, h float32) Parts {
	var turn [6]float64
	switch {
	case x.Transform&TransformTurn == 0:
	case x.Turn == TurnCCW:
		turn = [6]float64{0, -1, 1, 0, 0, float64(w)}
		w, h = h, w
	default:
		turn = [6]float64{0, 1, -1, 0, float64(h), 0}
		w, h = h, w
	}
	ox := x.Origin[0] + x.OriginPct[0]*w/100
	oy := x.Origin[1] + x.OriginPct[1]*h/100
	if turn == [6]float64{} && x.Transform&TransformRotate == 0 && (x.Transform&TransformFn == 0 || x.Linear[1] == 0 && x.Linear[2] == 0) {
		// Chrome keeps these as a gfx::AxisTransform2d, in floats: each
		// transform applied in turn, then the origin, moved to before
		// moving back.
		sx, sy, tx, ty := float32(1), float32(1), float32(0), float32(0)
		pre := func(dx, dy float32) {
			tx, ty = tx+float32(sx*dx), ty+float32(sy*dy)
		}
		if x.Transform&TransformMove != 0 {
			pre(x.move(mem, w, h))
		}
		if x.Transform&TransformScale != 0 {
			sx, sy = float32(sx*x.Scale[0]), float32(sy*x.Scale[1])
		}
		if x.Transform&TransformFn != 0 {
			pre(x.ListMove(mem, w, h))
			sx, sy = float32(sx*float32(x.Linear[0])), float32(sy*float32(x.Linear[3]))
		}
		p := Parts{Ops: [6]float64{float64(sx), 0, 0, float64(sy), float64(tx), float64(ty)}, Pivot: [2]float32{ox, oy}}
		p.M = AxisAbout(&p.Ops, ox, oy)
		return p
	}
	m := [6]float64{1, 0, 0, 1, 0, 0}
	ops := m
	mul := func(n [6]float64) {
		m = compose(m, n)
		ops = compose(ops, n)
	}
	m = compose(m, [6]float64{1, 0, 0, 1, float64(ox), float64(oy)})
	if x.Transform&TransformMove != 0 {
		tx, ty := x.move(mem, w, h)
		mul([6]float64{1, 0, 0, 1, float64(tx), float64(ty)})
	}
	if x.Transform&TransformRotate != 0 {
		s, c := SinCosDegrees(float64(x.Rotate))
		mul([6]float64{c, s, -s, c, 0, 0})
	}
	if x.Transform&TransformScale != 0 {
		mul([6]float64{float64(x.Scale[0]), 0, 0, float64(x.Scale[1]), 0, 0})
	}
	if x.Transform&TransformFn != 0 {
		l := x.Linear
		tx, ty := x.ListMove(mem, w, h)
		mul([6]float64{l[0], l[1], l[2], l[3], float64(tx), float64(ty)})
	}
	m = compose(m, [6]float64{1, 0, 0, 1, float64(-ox), float64(-oy)})
	var p Parts
	if turn != [6]float64{} {
		m = compose(m, turn)
	} else {
		p.Ops, p.Pivot = ops, [2]float32{ox, oy}
	}
	for i, v := range m {
		p.M[i] = float32(v)
	}
	return p
}

// AxisAbout is matrix ops, which keeps boxes upright, applied about
// (ox, oy) as gfx::Transform::ApplyTransformOrigin applies it to a
// gfx::AxisTransform2d, in floats.
func AxisAbout(ops *[6]float64, ox, oy float32) [6]float32 {
	sx, sy := float32(ops[0]), float32(ops[3])
	return [6]float32{sx, 0, 0, sy, float32(float32(ops[4])+ox) + float32(sx*-ox), float32(float32(ops[5])+oy) + float32(sy*-oy)}
}

// Canvas is the matrix Chrome draws the box's content with, from the
// border box's top left, its paint offset po on the canvas: its
// transforms applied about their origin, then moved by po, as the
// property trees' paint offset translation moves them: in floats where
// they keep the box upright, else in doubles, rounded to floats. ok is
// false if p has no transforms.
func (p *Parts) Canvas(po [2]float32) (m [6]float32, ok bool) {
	ops := &p.Ops
	if *ops == ([6]float64{}) {
		return m, false
	}
	if ops[1] == 0 && ops[2] == 0 {
		m = AxisAbout(ops, p.Pivot[0], p.Pivot[1])
		m[4], m[5] = po[0]+m[4], po[1]+m[5]
		return m, true
	}
	X, Y := float64(p.Pivot[0]), float64(p.Pivot[1])
	tx := float64(float64(ops[0]*-X)+float64(ops[2]*-Y)) + float64(ops[4]+X)
	ty := float64(float64(ops[1]*-X)+float64(ops[3]*-Y)) + float64(ops[5]+Y)
	return [6]float32{float32(ops[0]), float32(ops[1]), float32(ops[2]), float32(ops[3]),
		float32(tx + float64(po[0])), float32(ty + float64(po[1]))}, true
}

// compose is affine matrix m times n: n applied first. Each product is
// rounded on its own, so that no fused multiply-add makes the result differ
// between platforms.
func compose(m, n [6]float64) [6]float64 {
	p := func(a, b float64) float64 { return float64(a * b) }
	return [6]float64{
		p(m[0], n[0]) + p(m[2], n[1]), p(m[1], n[0]) + p(m[3], n[1]),
		p(m[0], n[2]) + p(m[2], n[3]), p(m[1], n[2]) + p(m[3], n[3]),
		p(m[0], n[4]) + p(m[2], n[5]) + m[4], p(m[1], n[4]) + p(m[3], n[5]) + m[5],
	}
}

// Shadow is one box-shadow, its color resolved.
type Shadow struct {
	X, Y, Blur, Spread float32
	Color              uint32
	Inset              uint32
}

// Shadows is the box-shadow list of x, in m.
func (x *Ext) Shadows(m *pagemem.Memory) []Shadow { return Shadows(m, x.Shadow) }

// Shadows is the shadow list at ref, in m.
func Shadows(m *pagemem.Memory, ref pagemem.Ref) []Shadow {
	if ref == 0 {
		return nil
	}
	return unsafe.Slice((*Shadow)(m.Ptr(ref+4)), m.U32(ref))
}

// BlendModes are the values of mix-blend-mode, by Ext.Blend.
var BlendModes = [...]string{"normal", "multiply", "screen", "overlay", "darken", "lighten", "color-dodge",
	"color-burn", "hard-light", "soft-light", "difference", "exclusion", "hue", "saturation", "color",
	"luminosity", "plus-lighter"}

// Paint is the fill and stroke SVG shapes are drawn with. A color of 0 is
// none.
type Paint struct {
	Fill, Stroke               uint32
	StrokeWidth                float32 // px
	FillOpacity, StrokeOpacity float32
	MiterLimit                 float32
	Flags                      uint32 // fill-rule, stroke-linecap and stroke-linejoin
	// Dash is stroke-dasharray, px: a uint32 count, even, then the
	// lengths; 0 for none. DashOffset is stroke-dashoffset.
	Dash       pagemem.Ref
	DashOffset float32
	// FillServer and StrokeServer are the paint servers fill and stroke
	// name (see Server), 0 for none; Fill and Stroke are their fallbacks.
	FillServer, StrokeServer pagemem.Ref
	// StopColor and StopOpacity, for gradient stops, aren't inherited,
	// nor is ClipPath, the clipPath element clip-path names (see Server),
	// 0 for none, or ClipShape, the basic shape or box it names instead
	// (see Shape).
	StopColor   uint32
	StopOpacity float32
	ClipPath    pagemem.Ref
	ClipShape   pagemem.Ref
	// Markers are the markers marker-start, marker-mid and marker-end
	// name (see Server), 0 for none; they are inherited. Mask, the mask
	// mask names, isn't.
	Markers [3]pagemem.Ref
	Mask    pagemem.Ref
	// Dominant is dominant-baseline, inherited, and Alignment
	// alignment-baseline, not: a Baseline value.
	Dominant, Alignment uint8
	// Cursor is cursor, inherited: an index in Cursors.
	Cursor uint8
	// FloodColor and FloodOpacity, for filter primitives, aren't
	// inherited either.
	FloodColor   uint32
	FloodOpacity float32
	// LightingColor, for lighting filter primitives, isn't inherited.
	LightingColor uint32
	// Accent is accent-color, 0 for auto, or currentColor with
	// CurrentAccent in Current. It is inherited.
	Accent uint32
	// Caret is caret-color, set in CaretSet, unset for auto and
	// currentColor. It is inherited.
	Caret    uint32
	CaretSet bool
	// Ligatures is font-variant-ligatures (see LigOn) and Kerning
	// font-kerning, a Kerning value. Variants holds font-variant's
	// other longhands (see VariantProps). All are inherited.
	Ligatures, Kerning uint8
	Variants           uint32
	// Stretch is font-stretch, percent. Variations is
	// font-variation-settings: a uint32 count, then that many
	// FontVariations, sorted by tag, each tag once; 0 for normal. Both
	// are inherited.
	Stretch    float32
	Variations pagemem.Ref
	// Features is font-feature-settings: a uint32 count, then that many
	// FontFeatures, sorted by tag, each tag once; 0 for normal. It is
	// inherited.
	Features pagemem.Ref
	// Palette is font-palette, as palette.go keeps it; 0 for normal. It
	// is inherited.
	Palette pagemem.Ref
	// BarThumb and BarTrack are scrollbar-color's thumb and track colors,
	// set in BarSet, unset for auto; either may be currentColor (see
	// Current). They are inherited.
	BarThumb, BarTrack uint32
	BarSet             bool
	// Current marks the colors that are currentColor, which each element
	// takes in its own color, as Chrome inherits them.
	Current uint8
	// Scheme is color-scheme's keywords as Chrome serializes them, kept
	// as Text keeps text; 0 for normal. It is inherited.
	Scheme pagemem.Ref
}

// Paint.Current bits.
const (
	CurrentAccent = 1 << iota
	CurrentBarThumb
	CurrentBarTrack
)

// AccentColor is accent-color for an element of color color; 0 for auto.
func (p *Paint) AccentColor(color uint32) uint32 {
	if p.Current&CurrentAccent != 0 {
		return color | 0xff000000
	}
	return p.Accent
}

// BarColors are scrollbar-color's thumb and track colors for an element
// of color color; ok is false for auto.
func (p *Paint) BarColors(color uint32) (thumb, track uint32, ok bool) {
	if !p.BarSet {
		return 0, 0, false
	}
	thumb, track = p.BarThumb, p.BarTrack
	if p.Current&CurrentBarThumb != 0 {
		thumb = color
	}
	if p.Current&CurrentBarTrack != 0 {
		track = color
	}
	return thumb, track, true
}

// FontFeature is a feature font-feature-settings sets: its tag, four
// characters as a big-endian number, and its value.
type FontFeature struct {
	Tag   uint32
	Value int32
}

// FontFeatures is the font-feature-settings list at ref, in m.
func FontFeatures(m *pagemem.Memory, ref pagemem.Ref) []FontFeature {
	if ref == 0 {
		return nil
	}
	return unsafe.Slice((*FontFeature)(m.Ptr(ref+4)), m.U32(ref))
}

// FontVariation is an axis font-variation-settings sets: its tag, four
// characters as a big-endian number, and its value.
type FontVariation struct {
	Tag   uint32
	Value float32
}

// FontVariations is the font-variation-settings list at ref, in m.
func FontVariations(m *pagemem.Memory, ref pagemem.Ref) []FontVariation {
	if ref == 0 {
		return nil
	}
	return unsafe.Slice((*FontVariation)(m.Ptr(ref+4)), m.U32(ref))
}

// Server is the id of the element a paint server reference at ref names.
func Server(m *pagemem.Memory, ref pagemem.Ref) []byte {
	return m.Slice(ref+4, m.U32(ref))
}

// Dashes is the dash list at ref, in m.
func Dashes(m *pagemem.Memory, ref pagemem.Ref) []float32 {
	if ref == 0 {
		return nil
	}
	return unsafe.Slice((*float32)(m.Ptr(ref+4)), m.U32(ref))
}

// Ext.Native values.
const (
	NativeLook     = 1 << iota // a 1px rounded edge instead of the border
	NativeDisabled             // in the disabled colors
	NativeEdge                 // the edge in the border's color: a select's
	NativeButton               // a button's, whose dark edge is ButtonFace
	NativeCorner               // a control the theme draws, its focus ring's corners 2px
)

// Cursors are the cursor keywords, Paint.Cursor's values.
var Cursors = [...]string{"auto", "default", "none", "context-menu", "help", "pointer", "progress", "wait",
	"cell", "crosshair", "text", "vertical-text", "alias", "copy", "move", "no-drop", "not-allowed", "grab",
	"grabbing", "all-scroll", "col-resize", "row-resize", "n-resize", "e-resize", "s-resize", "w-resize",
	"ne-resize", "nw-resize", "se-resize", "sw-resize", "ew-resize", "ns-resize", "nesw-resize",
	"nwse-resize", "zoom-in", "zoom-out"}

// PointerEvents are pointer-events' keywords, auto first. The SVG ones
// tell how SVG content hits; an HTML box takes all but none as auto.
var PointerEvents = [...]string{"auto", "none", "visiblepainted", "visiblefill", "visiblestroke", "visible",
	"painted", "fill", "stroke", "all", "bounding-box"}

// Paint.Flags.
const (
	EvenOdd          = 1 << iota // fill-rule: evenodd
	CapRound                     // stroke-linecap
	CapSquare                    //
	JoinRound                    // stroke-linejoin
	JoinBevel                    //
	AnchorMiddle                 // text-anchor
	AnchorEnd                    //
	ClipEvenOdd                  // clip-rule: evenodd
	FilterSRGB                   // color-interpolation-filters: sRGB or auto
	MaskAlpha                    // mask-type: alpha
	PointerNone                  // pointer-events: none
	NonScalingStroke             // vector-effect: non-scaling-stroke

	InteractivityInert // interactivity: inert
	// Inert marks an element that takes no input: one with the inert
	// attribute or interactivity: inert, inside one, or outside the
	// modal dialog while one is open.
	Inert

	// UserSelectText, UserSelectNone and UserSelectAll are user-select:
	// text, none and all; auto is none of them.
	UserSelectText
	UserSelectNone
	UserSelectAll

	// FillNone is fill: none, and StrokePainted stroke other than none,
	// which hit as a transparent paint does where none does not.
	FillNone
	StrokePainted

	CapMask    = CapRound | CapSquare
	JoinMask   = JoinRound | JoinBevel
	AnchorMask = AnchorMiddle | AnchorEnd

	UserSelectMask = UserSelectText | UserSelectNone | UserSelectAll

	// PointerMask holds pointer-events' keyword, its index in
	// PointerEvents shifted up by PointerShift.
	PointerShift = 19
	PointerMask  = 0xf << PointerShift
)

// Baseline values of dominant-baseline and alignment-baseline.
const (
	BaselineAuto = iota
	BaselineAlphabetic
	BaselineIdeographic
	BaselineMiddle
	BaselineCentral
	BaselineMathematical
	BaselineHanging
	BaselineTextBeforeEdge
	BaselineTextAfterEdge
	BaselineBaseline // alignment-baseline: baseline
)

var initialExt = Ext{MathLen: [mathLens]float32{Auto, Auto, Auto, Auto, Auto, Auto, Auto, Auto}, Shrink: 1, Basis: Auto, OutlineWidth: 3, Intrinsic: [2]float32{Auto, Auto}, DecoThick: Auto,
	ColumnWidth: Auto, RuleWidth: 3, Orphans: 2, Widows: 2,
	Linear: [4]float64{1, 0, 0, 1}, Scale: [2]float32{1, 1}, ScaleZ: 1, OriginPct: [2]float32{50, 50}, PerspOriginPct: [2]float32{50, 50}, OriginPcts: 15,
	Paint: Paint{Fill: 0xff000000, StrokeWidth: 1, FillOpacity: 1, StrokeOpacity: 1, MiterLimit: 4,
		StopColor: 0xff000000, StopOpacity: 1, FloodColor: 0xff000000, FloodOpacity: 1,
		LightingColor: 0xffffffff, Stretch: 100}, Mask: Layers{Flags: BgOriginBorder}, BorderImage: InitialBorderImage}

// X is s's Ext record, in m. It is shared: don't write to it.
func (s *Style) X(m *pagemem.Memory) *Ext {
	if s.Ext == 0 {
		return &initialExt
	}
	return (*Ext)(m.Ptr(s.Ext))
}

// Layers is a list of image layers, Image the top one's (0: none), with
// the position, size, repeat and attachment of each, the first in the
// fields, all in Lists when there are more, and the flags of the first.
type Layers struct {
	Image         pagemem.Ref
	Pos, PosPct   [2]float32
	Size, SizePct [2]float32
	Flags         uint32
	Lists         [4]pagemem.Ref
}

// Layer is the item of layer i for list k (0: position, 1: size, 2:
// repeat, 3: attachment).
func (l *Layers) Layer(m *pagemem.Memory, k, i int) BgItem {
	if ref := l.Lists[k]; ref != 0 {
		n := int(m.U32(ref))
		return *(*BgItem)(m.Ptr(ref + 4 + uint32(i%n)*uint32(unsafe.Sizeof(BgItem{}))))
	}
	return BgItem{Pos: l.Pos, Pct: l.PosPct, Size: l.Size, SizePct: l.SizePct, Flags: l.Flags}
}

// BgBlendMode is the background-blend-mode of background layer i, an
// index in BlendModes.
func (s *Ext) BgBlendMode(i int) uint8 {
	if s.BgBlendN == 0 {
		return 0
	}
	return uint8(s.BgBlend >> (4 * (i % int(s.BgBlendN))) & 15)
}

// Bg is s's background as Layers, whose top layer is image.
func (s *Ext) Bg(image pagemem.Ref) Layers {
	return Layers{Image: image, Pos: s.BgPos, PosPct: s.BgPosPct, Size: s.BgSize, SizePct: s.BgSizePct, Flags: s.BgFlags, Lists: s.BgLists}
}

// BgItem is one layer's background-position, -size, -repeat or
// -attachment.
type BgItem struct {
	Pos, Pct, Size, SizePct [2]float32
	Flags                   uint32
}

// Layer is the background item of layer i for list k (0: position, 1: size,
// 2: repeat, 3: attachment): from BgLists[k], cycling, or the fields of x.
func (s *Ext) Layer(m *pagemem.Memory, k, i int) BgItem {
	l := s.Bg(0)
	return l.Layer(m, k, i)
}

// BgFlags bits.
const (
	BgNoRepeatX = 1 << iota
	BgNoRepeatY
	BgSizePxX
	BgSizePctX
	BgSizePxY
	BgSizePctY
	BgCover
	BgContain
	BgOriginBorder
	BgOriginContent
	BgClipPadding
	BgClipContent
	// BgClipText clips the background to the glyphs of the element's
	// text, which carries the element's style in TextFill.
	BgClipText
	// MaskLuminance is mask-mode: luminance, MaskNoClip mask-clip:
	// no-clip.
	MaskLuminance
	MaskNoClip
	// BgFixed is background-attachment: fixed, BgLocal local.
	BgFixed
	BgLocal
	// MaskModeAlpha is mask-mode: alpha.
	MaskModeAlpha
	// BgPosLenX and BgPosLenY mark a position's x and y given as a
	// length alone, with no percentage, which it prints as.
	BgPosLenX
	BgPosLenY
	// BgSpaceX and BgRoundX are background-repeat: space and round along
	// x, BgSpaceY and BgRoundY along y.
	BgSpaceX
	BgSpaceY
	BgRoundX
	BgRoundY

	// MaskCompositeShift is where a mask layer's flags hold its
	// mask-composite, the index of its keyword in MaskComposites.
	MaskCompositeShift = 24
	maskComposite      = 15 << MaskCompositeShift

	bgRepeat = BgNoRepeatX | BgNoRepeatY | BgSpaceX | BgSpaceY | BgRoundX | BgRoundY
	bgSize   = BgSizePxX | BgSizePctX | BgSizePxY | BgSizePctY | BgCover | BgContain
	bgOrigin = BgOriginBorder | BgOriginContent
	bgClip   = BgClipPadding | BgClipContent | BgClipText | MaskNoClip
	bgAttach = BgFixed | BgLocal
	bgPos    = BgPosLenX | BgPosLenY
)

const recordSize = uint32(unsafe.Sizeof(Style{}))

// The hash reads a record as whole words.
var _ = [1]struct{}{}[recordSize%4]

// Get reads the style record at ref.
func Get(m *pagemem.Memory, ref pagemem.Ref) *Style { return (*Style)(m.Ptr(ref)) }

// Of is the computed style of element n.
func Of(d *dom.Document, n dom.Ref) *Style { return Get(d.Mem, d.Aux(n)) }

// Root is the style of the document itself.
func Root() Style {
	s := Style{Display: DisplayBlock, Size: 16, Color: 0xff000000, List: ListDisc, Weight: 400, FontBits: fontKeywords["medium"] << FontKeywordShift}
	s.reset()
	return s
}

// reset sets the non-inherited properties whose initial value isn't zero.
func (s *Style) reset() {
	s.Width, s.Height, s.MaxWidth, s.MaxHeight = Auto, Auto, Auto, Auto
	s.Border = [4]float32{3, 3, 3, 3}
	s.Opacity = 1
	s.Flags |= ZAuto | AutoTop | autoInsetRight | autoInsetBottom | autoInsetLeft | AutoMinWidth | AutoMinHeight
}

// BorderRGBA is the colors the four borders are drawn in.
func (s *Style) BorderRGBA() [4]uint32 {
	c := s.BorderColor
	for i := range c {
		if c[i] == 0 {
			c[i] = s.Color
			// Chrome shades a 3D border in currentColor from light gray,
			// whatever the text's color.
			switch s.SideStyle[i] {
			case BorderInset, BorderOutset, BorderGroove, BorderRidge:
				c[i] = 0xffeeeeee
			}
		}
	}
	return c
}

// SetBorderColor gives all four sides color c.
func (s *Style) SetBorderColor(c uint32) { s.BorderColor = [4]uint32{c, c, c, c} }

// SetBorder gives all four sides width w and style bs.
func (s *Style) SetBorder(w float32, bs BorderStyle) {
	s.SideStyle = [4]BorderStyle{bs, bs, bs, bs}
	s.Border = [4]float32{w, w, w, w}
}

// Resolve is v if it is a length, or that percentage of base, in Blink's
// LayoutUnits, 64ths of a pixel cut toward zero, as Chrome converts a
// length to lay it out. Auto stays Auto.
func Resolve(v float32, pct bool, base float32) float32 {
	if v == Auto {
		return Auto
	}
	if pct {
		v = v * base / 100
	}
	return LU(v)
}

// LU is v in LayoutUnits, cut toward zero.
func LU(v float32) float32 { return float32(math.Trunc(float64(v*64))) / 64 }

// words views a style as the 32-bit words it is made of.
type words = [recordSize / 4]uint32

func hash(s *Style) uint32 {
	h := uint32(2166136261)
	for _, w := range (*words)(unsafe.Pointer(s)) {
		h = (h ^ w) * 16777619
	}
	return h ^ h>>15
}

func (c *computer) intern(s *Style) pagemem.Ref {
	mem := c.arena.Memory()
	slots := c.table.Slice()
	mask := uint32(len(slots) - 1)
	for i := hash(s) & mask; ; i = (i + 1) & mask {
		r := slots[i]
		if r == 0 {
			r = c.arena.Alloc(recordSize, 8)
			*Get(mem, r) = *s
			slots[i] = r
			c.count++
			if 2*c.count > len(slots) {
				c.rehash()
			}
			return r
		}
		if *Get(mem, r) == *s {
			return r
		}
	}
}

func (c *computer) rehash() {
	mem := c.arena.Memory()
	old := c.table.Slice()
	c.table = pagemem.MakeVec[pagemem.Ref](c.tabs, 2*len(old))
	slots := c.table.Slice()
	mask := uint32(len(slots) - 1)
	for _, r := range old {
		if r == 0 {
			continue
		}
		i := hash(Get(mem, r)) & mask
		for slots[i] != 0 {
			i = (i + 1) & mask
		}
		slots[i] = r
	}
}

const extSize = uint32(unsafe.Sizeof(Ext{}))

var _ = [1]struct{}{}[extSize%4]

func hashExt(x *Ext) uint32 {
	h := uint32(2166136261)
	for _, w := range (*[extSize / 4]uint32)(unsafe.Pointer(x)) {
		h = (h ^ w) * 16777619
	}
	return h ^ h>>15
}

// internExt is the record holding x, 0 if x is all initial values.
func (c *computer) internExt(x *Ext) pagemem.Ref {
	if *x == initialExt {
		return 0
	}
	mem := c.arena.Memory()
	if c.xtable.Len() == 0 {
		c.xtable = pagemem.MakeVec[pagemem.Ref](c.tabs, 16)
	}
	slots := c.xtable.Slice()
	mask := uint32(len(slots) - 1)
	i := hashExt(x) & mask
	for ; slots[i] != 0; i = (i + 1) & mask {
		if *(*Ext)(mem.Ptr(slots[i])) == *x {
			return slots[i]
		}
	}
	r := c.arena.Alloc(extSize, 8)
	*(*Ext)(mem.Ptr(r)) = *x
	slots[i] = r
	if c.xcount++; 2*c.xcount > len(slots) {
		c.xtable = pagemem.MakeVec[pagemem.Ref](c.tabs, 2*len(slots))
		grown := c.xtable.Slice()
		mask = uint32(len(grown) - 1)
		for _, r := range slots {
			if r == 0 {
				continue
			}
			k := hashExt((*Ext)(mem.Ptr(r))) & mask
			for grown[k] != 0 {
				k = (k + 1) & mask
			}
			grown[k] = r
		}
	}
	return r
}

// finish derives the values that depend on the others once all rules applied.
func finish(s, ps *Style) {
	if s.Display == DisplayContents {
		// Its children are the items of the flex or grid container it
		// is in.
		s.Flags = s.Flags&^FlexBox | ps.Flags&FlexBox
	}
	if s.Position == PosAbsolute || s.Position == PosFixed {
		s.Float = FloatNone
	}
	if ps.Math&MathBox != 0 && s.Display != DisplayNone && s.Display != DisplayContents {
		// The children of a math box are laid out by it. An absolutely
		// positioned one in a token's flow keeps an inline-level box's
		// static position.
		s.Float = FloatNone
		blockify(s)
		if s.Position != PosAbsolute && s.Position != PosFixed {
			s.Flags &^= InlineStatic
		}
	} else if ps.Flags&FlexBox != 0 && s.Display != DisplayNone && s.Display != DisplayContents {
		s.Flags |= FlexItem
		s.Float = FloatNone
		blockify(s)
		s.Flags &^= InlineStatic
	} else if s.Float != FloatNone || s.Position == PosAbsolute || s.Position == PosFixed {
		blockify(s)
	} else if s.Display == DisplayInline && s.Writing&WritingMode != ps.Writing&WritingMode {
		// An inline box set across its parent's lines is an inline-block,
		// as Blink adjusts it.
		s.Display = DisplayInlineBlock
	}
	if s.Flags&FlexBox != 0 {
		s.Flags |= NewBFC
	}
	s.BorderStyle = BorderNone
	for i, bs := range s.SideStyle {
		if bs == BorderNone || bs == BorderHidden {
			s.Border[i] = 0
		} else if s.BorderStyle == BorderNone {
			s.BorderStyle = bs
		}
	}
	if inlineLevel(s.Display) {
		// Blink divides the parent's font size in 64ths of a pixel,
		// rounding down.
		fixed := int32(math.Round(float64(ps.Size) * 64))
		switch s.VAlign {
		case VSub:
			s.Shift += float32(fixed/5+64) / 64
		case VSuper:
			s.Shift -= float32(fixed/3+64) / 64
		}
	} else {
		s.Shift = 0
	}
}

// ScrollbarWidth is the thickness of a scroll bar, px.
const ScrollbarWidth = 15

// Style.Bars values: scrollbar-width thin, whose bars are thinner, and
// none, which has none.
const (
	BarsThin = 1 + iota
	BarsNone
)

// thinScrollbarWidth is the thickness of a scroll bar of scrollbar-width
// thin, px.
const thinScrollbarWidth = 10

// BarWidth is the thickness of the scroll bars of a box of style s, px.
func (s *Style) BarWidth() float32 {
	switch s.Bars {
	case BarsThin:
		return thinScrollbarWidth
	case BarsNone:
		return 0
	}
	return ScrollbarWidth
}

// Gutters is the room the padding of a box of style s includes for its
// scroll bars: the width of its vertical bar, on the right (the left in
// right-to-left text), and the height of its horizontal one, at the
// bottom.
func (s *Style) Gutters() (x, y float32) {
	if s.Overflow&GutterSide != 0 {
		x = s.BarWidth()
	}
	if s.Overflow&GutterBottom != 0 {
		y = s.BarWidth()
	}
	return x, y
}

// scrollBars marks the scroll bars overflow: scroll gives a box of style
// s, a block container, and overflow: auto those in bars, in s.Overflow
// and adds their room to its padding.
func scrollBars(s *Style, bars uint8) {
	s.Overflow &^= GutterSide | GutterBottom
	switch s.Display {
	case DisplayBlock, DisplayListItem, DisplayInlineBlock:
	default:
		return
	}
	if y := s.OverflowY(); y == OverflowScroll || y == OverflowAuto && bars&BarVertical != 0 {
		s.Overflow |= GutterSide
		if s.RTL() {
			s.Pad[Left] += s.BarWidth()
		} else {
			s.Pad[Right] += s.BarWidth()
		}
	}
	if x := s.OverflowX(); x == OverflowScroll || x == OverflowAuto && bars&BarHorizontal != 0 {
		s.Overflow |= GutterBottom
		s.Pad[Bottom] += s.BarWidth()
	}
}

// inlineLevel reports whether boxes of display d sit on a line, raised or
// lowered by vertical-align.
func inlineLevel(d Display) bool {
	return d == DisplayInline || d == DisplayInlineBlock || d == DisplayInlineTable
}

// inherit carries the inherited properties down and resets the others.
func inherit(p *Style) Style {
	s := Style{
		Face: p.Face, Gen: p.Gen, MoreFaces: p.MoreFaces, FontBits: p.FontBits, Align: p.Align, AlignLast: p.AlignLast, WhiteSpace: p.WhiteSpace, Deco: p.Deco, Size: p.Size,
		LineHeight: p.LineHeight, Color: p.Color, List: p.List, ListImage: p.ListImage, TextIndent: p.TextIndent, IndentPct: p.IndentPct,
		Shift: p.Shift, Spacing: p.Spacing, Underline: p.Underline, UnderlineOffset: p.UnderlineOffset, Decos: p.Decos, Flags: p.Flags & (Hidden | LineHeightPx | ListInside | Collapse | CaptionBottom),
		Weight: p.Weight, Writing: p.Writing, Zoom: p.Zoom, LetterSpacing: p.LetterSpacing, WordSpacing: p.WordSpacing,
		TextTransform: p.TextTransform, TextShadow: p.TextShadow, TextFill: p.TextFill, Family: p.Family, Scheme: p.Scheme,
		Math: p.Math & (MathCompact | MathShiftCompact), MathDepth: p.MathDepth, PlainEdit: p.PlainEdit, Caps: p.Caps, FontFeat: p.FontFeat,
		OverflowWrap: p.OverflowWrap, WordBreak: p.WordBreak,
	}
	if p.Display != DisplayInline {
		s.Shift = 0 // inside an inline-block, lines start from its baseline
	}
	s.reset()
	return s
}

// blockify gives a float or an absolutely positioned box its block-level
// display (CSS 2.1 section 9.7).
func blockify(s *Style) {
	switch s.Display {
	case DisplayInline, DisplayInlineBlock:
		if s.Float == FloatNone {
			s.Flags |= InlineStatic
		}
		s.Display = DisplayBlock
	case DisplayInlineTable:
		if s.Float == FloatNone {
			s.Flags |= InlineStatic
		}
		s.Display = DisplayTable
	case DisplayRowGroup, DisplayHeaderGroup, DisplayFooterGroup, DisplayRow, DisplayCell,
		DisplayColumn, DisplayColumnGroup, DisplayCaption:
		s.Display = DisplayBlock
	}
}

// Writing is writing-mode in its WritingMode bits and text-orientation in
// its TextOrientation bits.
const (
	WritingMode       = 7
	WritingHorizontal = 0
	WritingVerticalRL = 1
	WritingVerticalLR = 2
	WritingSidewaysRL = 3
	WritingSidewaysLR = 4

	TextOrientation = 3 << 3
	OrientMixed     = 0
	OrientUpright   = 1 << 3
	OrientSideways  = 2 << 3
)

// Vertical reports whether s's writing mode sets lines top to bottom.
func (s *Style) Vertical() bool { return s.Writing&WritingMode != WritingHorizontal }

// PhysSide is the physical side that side, a side of horizontal
// left-to-right text (top the block start, left the inline start), is in
// writing mode wm and direction rtl.
func PhysSide(side int, wm uint8, rtl bool) int {
	inline := side == Left || side == Right
	end := side == Bottom || side == Right
	if inline && rtl {
		end = !end
	}
	var start, stop int
	switch wm & WritingMode {
	case WritingVerticalRL, WritingSidewaysRL:
		if inline {
			start, stop = Top, Bottom
		} else {
			start, stop = Right, Left
		}
	case WritingVerticalLR:
		if inline {
			start, stop = Top, Bottom
		} else {
			start, stop = Left, Right
		}
	case WritingSidewaysLR:
		if inline {
			start, stop = Bottom, Top
		} else {
			start, stop = Left, Right
		}
	default:
		if inline {
			start, stop = Left, Right
		} else {
			start, stop = Top, Bottom
		}
	}
	if end {
		return stop
	}
	return start
}

// corner is the index, top left first and clockwise, of the corner sides
// a and b meet at.
func corner(a, b int) int {
	if a == Left || a == Right {
		a, b = b, a
	}
	switch {
	case a == Top && b == Left:
		return 0
	case a == Top:
		return 1
	case b == Right:
		return 2
	}
	return 3
}

// pi64 is π as a float64, so that degToRad divides it as C++ does.
var pi64 float64 = math.Pi

// degToRad is base::DegToRad's factor: the double π over 180.
var degToRad = pi64 / 180

// SinCosDegrees is the sine and cosine of deg degrees as Chrome's
// gfx::SinCosDegrees takes them: exact at multiples of 45 degrees, and
// otherwise of the angle reduced to [0, 45].
func SinCosDegrees(deg float64) (s, c float64) {
	if !(deg > -90000000 && deg < 90000000) {
		return math.Sincos(math.Mod(deg, 360) * degToRad)
	}
	n45 := deg / 45
	octant := int(n45)
	if float64(octant) == n45 {
		const h = math.Sqrt2 / 2
		t := [8][2]float64{{0, 1}, {h, h}, {1, 0}, {h, -h}, {0, -1}, {-h, -h}, {-1, 0}, {-h, h}}[octant&7]
		return t[0], t[1]
	}
	if deg < 0 {
		octant--
	}
	deg -= float64(float64(octant) * 45)
	if octant&1 != 0 {
		deg = 45 - deg
	}
	s, c = math.Sincos(deg * degToRad)
	if (octant+1)&2 != 0 {
		s, c = c, s
	}
	if octant&4 != 0 {
		s = -s
	}
	if (octant+2)&4 != 0 {
		c = -c
	}
	return s, c
}
