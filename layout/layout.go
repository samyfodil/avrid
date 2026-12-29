package layout

import (
	"github.com/samyfodil/avrid/css"
	"math"
	"strings"
	"sync"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/font"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/scan"
	"github.com/samyfodil/avrid/style"
)

// engine's working state (inline items, line fragments, open inline boxes,
// table grids) lives in the scratch arena as pointer-free records, used as
// stacks so nested formatting contexts (an inline-block on a line, a table
// in a cell) push above their parent's entries and truncate back; the
// display list goes to the frame arena.
type engine struct {
	clamp     lineClamp           // the line clamp the lines being laid out count toward
	focus     dom.Ref             // the focused element, which shows a caret if a text field
	caretCmd  int                 // 1 + the command drawing its caret, if drawn
	natives   pagemem.Vec[uint32] // with a focus, the native backgrounds of form controls
	lcdKept   pagemem.Vec[uint32] // the glyphs of composited boxes that keep LCD text, sorted
	sel       Selection           // of the focused text field
	docSel    *DocSelection       // the document's, to paint
	lineNext  dom.Ref             // the block the next lines laid out are before, which they take
	docCaret  docCaret            // where its caret goes in the inline content being laid out
	docRuns   pagemem.Vec[docRun] // its text fragments on the line being placed
	docBreak  [2]float32          // the highlight of the line's end that is not a fragment's
	docTop    float32             // the line box's top
	docH      float32             // and height
	selPens   pagemem.Vec[selPen]
	selRuns   pagemem.Vec[selRun]   // the text nodes of the focused text area
	selClips  pagemem.Vec[[4]int32] // the highlight clipping each selected fragment of its line being placed
	selOrigin [2]float32            // the focused field's border box corner, which stops are from
	selBottom float32               // the bottom of the focused text area's last line
	selBase   float32               // and its baseline below its top
	stickies  pagemem.Vec[sticky]
	// imageMasks are the coverage masks the SVG images drawn draw, each
	// with its image's number from 1, which an opacity blends as Chrome
	// blends the one image it folds it into (see loneImage).
	imageMasks pagemem.Vec[[2]uint32]
	images     uint32
	// borderDepth is the deepest the layers of a border's opacity groups
	// nest.
	borderDepth int
	// canvasBase is the color the canvas is cleared to under the root's
	// background.
	canvasBase uint32
	// bgBlend is the style of the box whose background layers are drawn,
	// while they are, if any has a background-blend-mode.
	bgBlend *style.Ext
	// bleeding is set while borders are drawn in a box's bleed layer (see
	// bleedLayer), which alone clips them to the border box's edge.
	bleeding bool
	itemLast float32 // see layoutItem
	rclips   pagemem.Vec[roundClip]
	rwraps   pagemem.Vec[int32] // the cmdMasks of groups a rounded clip clips outside its own
	// wraps are those masks once their clips end, each with its clip's
	// cmdMask.
	wraps    pagemem.Vec[[2]int32]
	ports    pagemem.Vec[scrollPort]
	port     int32              // the scroll container being laid out in, or -1
	unplaced pagemem.Vec[int32] // the stickies without their containing block's room yet
	doc      *dom.Document
	mem      *pagemem.Memory
	fc       *font.Cache
	list     *List
	frame    *pagemem.Arena
	scratch  *pagemem.Arena
	res      *Resources
	items    pagemem.Vec[item]
	line     pagemem.Vec[frag]
	flMap    pagemem.Vec[[2]pagemem.Ref] // styles and their first-line variants
	// fl is the ::first-line style the next line placed takes, if not 0,
	// and flOwner the style of the element it is of.
	fl, flOwner pagemem.Ref
	// xformRec is 1 + the stream index of the cmdXform of the transformed
	// box being laid out, whose style is xformS; 0 if none.
	xformRec int32
	xformS   *style.Style
	// xformed is set while a transformed box and what is in it are laid
	// out.
	xformed bool
	// inlineBase is set while an inline-block's content is laid out in
	// block flow, whose last baseline is the inline-block's.
	inlineBase bool
	// xformN is that box, and xformP set if it is seen in perspective.
	xformN dom.Ref
	xformP bool
	// pinning is set while the boxes fixed in the viewport are placed;
	// pins are the commands of each, [c0, c1), which scrolling moves
	// unless layered, when they are placed as Resources.Layers says.
	pinning, layered bool
	pins             pagemem.Vec[[2]uint32]
	// moves are the transformed boxes' layers, and places the text
	// painted with gradients, kept for Flow.Move and Flow.Place.
	moves  pagemem.Vec[moved]
	places pagemem.Vec[placed]
	fades  pagemem.Vec[faded]
	// inks are the glyphs drawn in their styles' colors, kept for
	// Flow.Ink, and inkNode the text node whose glyphs are being drawn,
	// if known.
	inks    pagemem.Vec[ink]
	inkNode dom.Ref
	// corners are what boxes' radii and background colors drew, and
	// decoN the box decorate draws for them, if not 0.
	corners     pagemem.Vec[corner]
	cornerWraps pagemem.Vec[int32]
	redecos     pagemem.Vec[redeco]
	decoN       dom.Ref
	// bgBox is, as decorate paints backgrounds, 1 + the index of the
	// CmdBox of their element, or 0, and bgCmd 1 + the index of their
	// background color's command.
	bgBox, bgCmd int
	// localDrawn is the style of the scroller whose background layers of
	// background-attachment: local were drawn in its content, for decorate
	// to leave them out.
	localDrawn *style.Style
	// themed is set for the next decorate of a box whose theme paints in
	// place of its background and borders, as Chrome's paints a range
	// input's.
	themed bool
	// fixedBgs are, for each background layer fixed in the viewport in
	// the order they are painted, the background color's command of their
	// box and where it was then; fixedShift, in a second layout, is how far
	// the first moved each after.
	fixedBgs   pagemem.Vec[fixedBg]
	fixedShift [][2]int32
	// shifts are the boxes whose transforms move them by whole pixels,
	// for Flow.Move.
	shifts pagemem.Vec[shift]
	// persps are the boxes seen in perspective waiting for the box whose
	// perspective they are seen in to be laid out.
	persps pagemem.Vec[perspKid]
	// flats are the command ranges of composited boxes, whose glyphs
	// keep their place in the layer when the box moves by a fraction.
	flats pagemem.Vec[[2]uint32]
	// perspDone are the cmdXforms of the boxes projected in their
	// parent's perspective.
	perspDone pagemem.Vec[int32]
	// clipRec is 1 + the stream index of the cmdMask of the box with a
	// clip-path shape being laid out, whose style is clipS; 0 if none.
	clipRec int32
	clipS   *style.Style
	// backdropRec is the same for the cmdBackdrop of the box with a
	// backdrop-filter, whose style is backdropS.
	backdropRec int32
	backdropS   *style.Style
	backdrops   int32 // the cmdBackdrop records so far
	spans       pagemem.Vec[span]
	vbox        []vbox
	vref        []vref
	boxes       pagemem.Vec[placedSpan]
	cells       pagemem.Vec[cell]
	cols        pagemem.Vec[column]
	rows        pagemem.Vec[row]
	canvas      dom.Ref  // the element whose background is the canvas's
	root        dom.Ref  // the root element
	rootBox     [4]int32 // its border box, which positions the canvas's images
	marker      marker   // list marker waiting for its item's first line
	inSpace     bool     // collecting: the last item is a collapsible space
	base        float32
	hasBase     bool // a line was placed since the last reset; base is its baseline
	// around asks the next inline layout to space its line as ruby-align:
	// space-around, its inset capped at around; inset is what it was.
	around, inset float32
	rubyOver      [2]float32 // the last ruby's start and end overhang
	rubyAfter     rune       // the last character of a ruby just collected, or 0
	rubyEm        [2]float32 // the last ruby's annotation height above its bases' line and its bases' em descent
	rubyNotes     rubyNotes  // the last ruby's annotations
	// firstBase is the baseline of the first line placed since hasFirst was
	// cleared.
	firstBase float32
	hasFirst  bool

	groups pagemem.Vec[group]
	group  uint32 // the paint group commands go to
	sc     uint32 // the nearest stacking context, where positioned boxes paint
	own    uint32 // the key of the current box's own background and borders
	// hits is set when the layout adds CmdBox records; textOf is then the
	// text node each item came from, by index, and inText the text whose
	// items collect adds.
	hits   bool
	lines  uint32 // the lines laid out, with hits
	textOf pagemem.Vec[dom.Ref]
	// collapsedOf is, by index as textOf, the bytes [0]+[1] of its text a
	// collapsible space collapses, and collapsedAt those of the one push adds.
	collapsedOf pagemem.Vec[[2]uint32]
	collapsedAt [2]uint32
	inText      dom.Ref
	floats      pagemem.Vec[flt]
	bfc         bfc
	late        pagemem.Vec[floatBox] // floats waiting for the next line
	waiting     pagemem.Vec[waitFloat]
	pend        pagemem.Vec[pending] // absolute boxes waiting for their containing block
	defers      pagemem.Vec[deferral]
	dfr         uint32 // 1 + the deferral being laid out, 0 if none
	icbs        pagemem.Vec[inlineCB]
	binds       pagemem.Vec[binding]
	edges       pagemem.Vec[edge]  // collapsed table borders, made with the first such table
	slots       pagemem.Vec[int32] // the cell in each slot of a collapsed table
	vh, vw      float32            // viewport height and width
	// turn is how the frame being laid out turns (see turnOf), its
	// styles turned to match (rots maps them, rotUsed of its entries
	// set); turnRoot is the box whose lines cross its parent's that
	// started it, of style turnRef. In a central frame, lines stand on
	// the central baseline.
	turn     uint8
	central  bool
	turnRoot dom.Ref
	turnRef  pagemem.Ref
	rots     pagemem.Vec[rotEntry]
	rotUsed  int
	turns    pagemem.Vec[turnRange]
	rounds   pagemem.Vec[roundRec]
	// grid is the raster tiles of the layer what is drawn now is in.
	grid scan.Grid
	// viewH is the viewport's height, 0 if none.
	viewH int
	// rootWM is the root element's used writing mode: body's, in an
	// HTML document that has one.
	rootWM uint8
	// mips holds the last background image mip levels made, the next
	// one going at nmips modulo its length.
	mips  [8]mipEntry
	nmips uint32
	cbh   float32 // definite content height of the containing block, or style.Auto
	// ratioMain is the height the preferred aspect ratio gives the flex
	// container laid out next, when its content may still make it taller.
	ratioMain    float32
	hasRatioMain bool
	// viewportScroller and viewportBody are the elements whose overflow
	// applies to the viewport rather than to themselves.
	viewportScroller, viewportBody dom.Ref
	glyphs                         pagemem.Vec[glyphSlot]
	pals                           map[palKey]uint32 // the palettes text was drawn in
	palOv                          []font.PaletteOverride
	grads                          pagemem.Vec[gradSlot] // made on first use
	fitems                         pagemem.Vec[flexItem]
	flines                         pagemem.Vec[flexLine]
	gitems                         pagemem.Vec[gridItem]
	gtracks                        pagemem.Vec[gridTrack]
	gcells                         pagemem.Vec[uint8]
	gsubs                          pagemem.Vec[subItem]
	sub                            subgrid // what the grid container being laid out takes from its parent as a subgrid
	gsizes                         pagemem.Vec[gridSized]
	vline                          pagemem.Vec[frag] // a reordered line
	bunits                         pagemem.Vec[bidiUnit]
	funits                         pagemem.Vec[bidiUnit] // a text field's value's units
	fspans                         pagemem.Vec[fieldSpan]
	fboxes                         pagemem.Vec[fieldBox] // where its runs are, laid out with a caret
	fpens                          pagemem.Vec[selPen]   // and their caret pens
	bseq                           pagemem.Vec[bidiUnit] // an isolating run sequence's units
	bidx                           pagemem.Vec[int32]    // their indices in bunits
	bopen                          pagemem.Vec[int32]    // the inline boxes open around a paragraph's units
	punits                         pagemem.Vec[bidiUnit] // the units of an inline run's paragraphs
	pfirst                         pagemem.Vec[int32]    // each item's first unit in punits
	ppara                          pagemem.Vec[uint8]    // each paragraph's level
	border                         pagemem.Vec[int32]
	rtext                          pagemem.Vec[byte]
	runGlyphs                      pagemem.Vec[shaped]
	glyphStore                     pagemem.Vec[shaped]
	sides                          [256]sideMask // masks of mitered border sides, by shape
	// sideQuads are the quadrilaterals of the mitered border sides filled
	// in masks, by mask, for a transform to fill them again.
	sideQuads pagemem.Vec[sidePoly]
	// patterns are the dotted and dashed sides of rounded borders drawn
	// in transformed boxes, for lowering to stroke again.
	patterns pagemem.Vec[patternRec]
	// dashSides are the dashed and dotted sides drawn in transformed
	// boxes, for a transform to stroke them again.
	dashSides pagemem.Vec[dashSide]
	// alphaSides are the borders of a few translucent sides Blink fills
	// as one path.
	alphaSides pagemem.Vec[alphaSides]
	dashPts    pagemem.Vec[float32]
	// clipRuns are runs of commands in transformed boxes clipped as
	// Chrome clips them only once transformed.
	clipRuns pagemem.Vec[clipRun]
	// lowClip, if set, are the bounds of the antialiased clip lowered
	// fills are drawn through, which Skia cuts their paths at.
	lowClip *[4]int32
	// lowShown, if set, bounds what the clips around a group lowered onto
	// the canvas show of it, which its lowered rectangles keep alone.
	lowShown *[4]int32
	// clipDeco has decorate clip the box's background and border to its
	// border box, antialiased, under a transform, if it has a background.
	clipDeco bool
	shaper   font.Shaper
	shapeTmp [maxFonts + 1]pagemem.Vec[font.Shaped] // per font level, then the emoji font
	inEmoji  bool                                   // shapeTmp's emoji font glyphs are in use
	inShadow bool                                   // text shadows are being drawn: color glyphs as their alpha
	noShadow bool                                   // the text drawn has had its shadows drawn
	ctxText  pagemem.Vec[byte]
	// capsText is a run of text case mapped for small caps, and capsAt
	// the offset in the text it came from of each of its bytes.
	capsText pagemem.Vec[byte]
	capsAt   pagemem.Vec[int32]
	// featBuf is where fontFeatures writes, and featStr what it last gave.
	featBuf   []byte
	featStr   string
	leadAdv   float32
	widths    pagemem.Vec[widthEntry]
	fragOrder pagemem.Vec[int32]
	// colPieces are the pieces of the multi-column containers being laid
	// out, colFirst the first of each of their columns and spanners, colAt
	// where a column that begins inside its first piece begins, and
	// colFrags and colRows those and the rows of columns.
	colPieces pagemem.Vec[colPiece]
	colFirst  pagemem.Vec[int32]
	colAt     pagemem.Vec[float32]
	colFrags  pagemem.Vec[colFrag]
	colRows   pagemem.Vec[colRow]
	colFrac   pagemem.Vec[[2]float32]
	colPins   pagemem.Vec[colPin]
	colMap    colMap
	// colNode is the multi-column container whose flow is recorded, its
	// content box colX and colW, its pieces from colBase.
	colNode    dom.Ref
	colX, colW float32
	colBase    int
	// colRec is set while a multi-column container's content is laid out
	// in its flow, where its pieces are recorded. colPend is the top of the
	// boxes begun since the last piece, colForce and colAvoid a forced or
	// avoided break before the next, and colPara the paragraph its lines
	// are in.
	colRec, colForce, colAvoid bool
	colPend                    float32
	colPara                    int32
	colMerge                   int // the first piece of the box with break-inside: avoid being laid out, or -1
	// decoCut is the sides at which the box decorate draws is broken
	// across columns, decoWhole the top and bottom it would have whole,
	// from its piece's snapped top, and decoExact that top from where
	// the piece is in its column.
	decoCut   uint8
	decoWhole [2]float32
	decoExact float32
	// bgShift and bgExact are how far below its origin area's snapped top
	// a box's background images that repeat down and those that do not
	// are placed.
	bgShift, bgExact float32
	// colOOF is set while an absolute box, and the blocks in its flow, are
	// laid out in the columns of the multi-column container its containing
	// block is in.
	colOOF bool
	// The SVG shape being drawn (see svgpath.go), all made on first use.
	svgPts     pagemem.Vec[font.Point]
	svgSubs    pagemem.Vec[svgSub]
	svgCurve   pagemem.Vec[svgSeg] // the shape's segments as Skia keeps them, if svgCurveOK
	svgCurveOK bool
	// svgQuery, if set, measures the path data svgPathData reads.
	svgQuery *svgQuery
	// svgSpaces keeps the spaces of SVG text among its glyphs, which a
	// measure of its characters needs and drawing does not.
	svgSpaces    bool
	svgFrame     bool                 // a <rect> Blink strokes with drawRect, never as a hairline, is drawn
	svgFillRect  bool                 // a <rect> Blink fills with drawRect is drawn
	svgBounds    [4]float32           // the clip of the svg viewport, x0, y0, x1, y1
	svgHost      svgXform             // maps the root's box, unscaled, to the canvas
	svgIDs       pagemem.Vec[dom.Ref] // the elements with ids, by svgHash, made on first use
	svgIDsMade   bool
	svgScope     dom.Ref    // the document root svgIDs indexes
	svgDrawing   bool       // an SVG's elements are being drawn
	filterOrigin [2]float32 // user space's origin in a filtered box, in its units
	filterBox    [2]float32 // the bounding box's top left in a filtered box, likewise
	svgGeom      svgGeom
	svgPatterns  int // the patterns whose tiles are being drawn
	svgFilters   int // the filtered elements being drawn
	// The segments and marker positions of a markable shape (see
	// svgmarker.go), recorded while svgMarking.
	svgMarking     bool
	svgMarkSegs    pagemem.Vec[svgMarkSeg]
	svgMarkPos     pagemem.Vec[svgMarkPos]
	svgMarkerDepth int
	svgAliased     bool // svgRaster fills without antialiasing
	svgExact       bool // svgAt scales a document to its box, not its pixels
	svgMaskDepth   int  // the masks whose content is being drawn
	svgRegion      pagemem.Vec[byte]
	brokenImg      pagemem.Ref    // the broken image icon's Image, once drawn
	cancelImg      [4]pagemem.Ref // the search cancel button's Images, once drawn
	shapeBox       [4]float32     // the bounding box of the shape being painted
	shapeBoxOK     bool
	svgTol         float32
	// The clip SVG masks are drawn through, if ok, and the masks of the
	// clip being made (see svgclip.go); svgArena receives masks.
	svgClip      svgMask
	svgClipDepth int
	svgClipMasks pagemem.Vec[svgMask]
	svgArena     *pagemem.Arena
	svgRefills   pagemem.Vec[svgRefill]
	// svgBand, while set, has svgRasterPath fill a large mask painted in
	// a color into svgTmp, for svgMaskColor to keep in bands, the runs of
	// commands in svgBandRuns.
	svgBand     bool
	svgTmp      pagemem.Arena
	svgBandRuns pagemem.Vec[bandRun]
	// svgRoot is the inline <svg> root being drawn, 0 if none, and
	// svgUses the elements found by id and the roots that drew them,
	// kept for a Flow.
	svgRoot dom.Ref
	svgUses pagemem.Vec[[2]dom.Ref]
	// The <text> being drawn (see svgtext.go).
	svgGlyphs pagemem.Vec[svgGlyph]
	svgNums   pagemem.Vec[float32]
	svgFrames pagemem.Vec[svgPosFrame]
	svgOut    font.Outliner
	// Glyph outlines and the gaps they cut in an underline (see
	// decoration).
	inkOut  font.Outliner
	inkGaps pagemem.Vec[[2]int32]
	inkYs   [512]glyphYs // glyphs' outlines' heights, by glyph
	// pens are the glyphs drawn, for boxes placed at fractions of a pixel
	// (see repen).
	pens pagemem.Vec[glyphPen]
	// fillKeys are, while text is drawn, the styles whose backgrounds
	// clipped to text paint it, the innermost first, as textKeys gives
	// them; fills are its glyphs waiting for those boxes, and fillBoxes
	// the inline boxes placed before their text.
	fillKeys  [4]uintptr
	fills     pagemem.Vec[textFill]
	fillBoxes pagemem.Vec[fillBox]
	// rs fills the paths drawn as Skia fills them: see rast.
	rs *raster
	// bclip is the clip the border side being drawn is seen through.
	bclip borderClip
	// ringPath measures a rounded border's path, and ringClip holds its
	// clip, for a dashed or dotted rounded border.
	ringPath ringMeasure
	ringClip pagemem.Vec[byte]
	iconPens pagemem.Vec[iconPen]
	boxPens  pagemem.Vec[boxPen]
	// borderRecs are the borders drawn through masks, for retile.
	borderRecs pagemem.Vec[borderRec]
	snapPens   pagemem.Vec[snapPen]
	imagePens  pagemem.Vec[imagePen]
	bars       pagemem.Vec[barPen]
	mboxes     pagemem.Vec[mbox] // math children laid out, waiting for their places
	// mathT is the stretch target the next math box lays out to, and
	// mathAvail the width its children's percentages resolve against.
	mathT     mathTarget
	mathAvail float32
	// mathIC is the italics correction of the operator last laid out.
	mathIC    float32
	mathVars  [21]uint16
	mathParts [20]font.MathPart
	memos     pagemem.Vec[mathMemo]
	nmemos    int
	measures  pagemem.Vec[measured]  // made with the first flex container
	intrinsic pagemem.Vec[intrinsic] // made with the first contentSizes
	// sz, if set, keeps measures and intrinsic for later layouts, keyed
	// by the hashes of the subtrees measured, which hashes keeps.
	sz     *sizes
	hashes pagemem.Vec[nodeHash]
	// dry is set while flex items are measured: the commands are rewound,
	// so flex containers inside only size their items.
	dry bool
	// extent is the height of the content blockAt last laid out.
	extent float32
	// left and right are the left and right edges of the boxes and lines
	// laid out in the innermost scroll container, for its horizontal
	// scroll bar, and top and bottom their top and bottom edges, for its
	// vertical one.
	left, right, top, bottom float32
	// itemsTop and itemsEnd are the top and bottom of the margin boxes of
	// the items of flex container itemsOf, laid out last: what it scrolls
	// in its flow.
	itemsTop, itemsEnd float32
	itemsOf            dom.Ref
	// originX is where the page's left edge is laid out (see
	// Resources.OriginX).
	originX float32
	// shapeInset insets the outline of the shapes drawn while it is set,
	// at their rounded corners, as bleedInset does.
	shapeInset [4]float32
	// shapeStroke, while set, makes the ring shapes drawn the stroke that
	// wide along their middle, as Blink draws a ring of even width whose
	// corners are concentric circles.
	shapeStroke int32
	// shapeOwn, while set, fills the shapes drawn as cc fills a scroll
	// bar's thumb: in a bitmap of its own, from its corner.
	shapeOwn bool
	// shapeBleed, while set, has shapeTiles fill the columns just outside
	// a shape's left and right sides as well, into bleed: Skia's runs
	// cover a pixel there at some rows its rounded corners curve through.
	shapeBleed bool
	bleed      [2]pagemem.Ref
	bleedTry   pagemem.Vec[byte]
	// shapeCut, while set, is the clip shapeTiles fills a shape through.
	shapeCut *[4]int32
	// scrolled and scrollers are, with a focus, the commands of what text
	// areas scroll and the overflow clips the user scrolls, and areaBars
	// the scroll bars of those with a scroll node.
	scrolled  pagemem.Vec[scrolled]
	scrollers pagemem.Vec[uint32]
	areaBars  pagemem.Vec[barLayers]
	// phHost is the text area whose placeholder's lines are being laid
	// out, as a block of the placeholder's style phRef.
	phHost dom.Ref
	phRef  pagemem.Ref
}

// glyphSlot is an entry of the page's direct-mapped glyph cache, in front of
// the shared font.Cache and its lock. key has bit 63 set when in use.
type glyphSlot struct {
	key     uint64
	fg, pal uint32 // the text color and palette of a COLR glyph
	g       font.Glyph
}

const glyphBits = 10

// maxGlyph is the largest size glyphs are rasterized at, px: larger text
// keeps its metrics but draws glyphs of this size, so that no page fills
// the shared glyph cache.
const maxGlyph = 512

// maxMaskText is the largest text Chrome draws from glyph masks; larger
// text it fills as paths.
const maxMaskText = 256

// maxLCDText is the largest text Skia draws with LCD coverage: larger
// text it draws grayscale.
const maxLCDText = font.MaxLCDSize

// glyphKind is the command that draws glyph m of text size px on the
// canvas: an LCD glyph of text over maxLCDText through its grayscale
// coverage, as Skia's too_big_for_lcd has it.
func glyphKind(m font.Glyph, size float32) CmdKind {
	switch {
	case m.Color:
		return CmdGlyphColor
	case m.LCD && size > maxLCDText:
		return CmdGlyphGray
	case m.LCD:
		return CmdGlyphLCD
	}
	return CmdGlyph
}

func (e *engine) glyph(face int, g uint16, size float32, sub, blur, syn int) font.Glyph {
	return e.glyphKey(e.glyphKeyOf(face, g, size, sub, blur, syn))
}

// glyphKeyOf is the font cache key of the glyph glyph draws.
func (e *engine) glyphKeyOf(face int, g uint16, size float32, sub, blur, syn int) uint64 {
	size = fontPx(min(size, maxGlyph))
	k := font.Synthetic(font.Blurred(font.Key(face, g, size, sub), blur), syn)
	if size <= maxMaskText {
		k = font.LCD(k)
	}
	return k
}

// glyphKey is the glyph of font cache key k.
func (e *engine) glyphKey(k uint64) font.Glyph { return e.glyphColor(k, font.DefaultFG, 0) }

// glyphColor is the glyph of font cache key k in text color fg and
// palette handle pal, which a COLR glyph may be drawn in.
func (e *engine) glyphColor(k uint64, fg, pal uint32) font.Glyph {
	k |= 1 << 63
	h := k
	if fg != font.DefaultFG || pal != 0 {
		h ^= uint64(fg)*0xbf58476d1ce4e5b9 ^ uint64(pal)<<32
	}
	sl := e.glyphs.At(int(h * 0x9e3779b97f4a7c15 >> (64 - glyphBits)))
	if sl.key != k || sl.fg != fg || sl.pal != pal {
		sl.key, sl.fg, sl.pal = k, fg, pal
		if fg == font.DefaultFG && pal == 0 {
			sl.g = e.fc.ByKey(k &^ (1 << 63))
		} else {
			sl.g = e.fc.ByKeyColor(k&^(1<<63), fg, pal)
		}
	}
	return sl.g
}

// palKey is what the palette a face draws text in depends on: the
// font-palette, the face and the web font families of the text's font.
type palKey struct {
	ref  pagemem.Ref
	face int32
	fams [3]uint8
}

// fontPalette is the palette handle face draws text of style s in: its
// font-palette as Blink resolves it for the web font family of s whose
// face it is; 0 for the face's own first palette.
func (e *engine) fontPalette(s *style.Style, face int32) uint32 {
	if e.res == nil || e.res.Palettes == nil || e.res.Fonts == nil {
		return 0
	}
	ref := s.X(e.mem).Paint.Palette
	if ref == 0 {
		return 0
	}
	fams := [3]uint8{s.Face >> style.FamilyShift, s.MoreFaces[0], s.MoreFaces[1]}
	key := palKey{ref, face, fams}
	if id, ok := e.pals[key]; ok {
		return id
	}
	fam := -1
	ws := e.webFaces(s)
	for i, f := range fams {
		if f == 0 || fam >= 0 {
			continue
		}
		for _, w := range ws[i] {
			if int32(w.Face) == face && !w.Pending {
				fam = int(f) - 1
				break
			}
		}
	}
	var id uint32
	if fam >= 0 {
		base, ov, ok := e.res.Palettes.FontPalette(e.mem, ref, fam, e.fc.Face(int(face)), e.palOv[:0])
		e.palOv = ov
		if ok {
			id = e.fc.Palette(int(face), base, ov)
		}
	}
	if e.pals == nil {
		e.pals = map[palKey]uint32{}
	}
	e.pals[key] = id
	return id
}

type marker struct {
	active bool
	item   dom.Ref
	n      uint8
	text   [128]byte
	s      pagemem.Ref // style record
	x      float32     // the item's content-box start edge: left, or right if rtl
	symbol bool        // disc, circle or square
	rtl    bool
	inside bool            // list-style-position: inside, so on the first line
	styled bool            // s is the item's ::marker style
	list   style.ListStyle // its style
	// image is the item's list-style-image, drawn iw×ih in place of the
	// text or symbol when it is not 0.
	image  pagemem.Ref
	iw, ih float32
	// The floats before the item, floats[fl0:fl1] once those waiting for
	// margins are placed, move its outside marker in; its own do not.
	fl0, fl1 int32
}

// strut is a pending collapsed vertical margin: the largest positive and the
// most negative margin seen. Blocks whose top margin collapses with their
// first child's arm it; the first content placed (resolve) marks the
// position where all those blocks' border boxes start.
type strut struct {
	pos, neg float32
	armed    bool
	// After an empty box with clearance, its margins and those of the
	// siblings that follow collapse together from its border, less its top
	// margin (credit), already spent above it, and don't collapse through
	// the parent's bottom (held; CSS 2.1 section 8.3.1).
	held   bool
	credit float32
	mark   float32
	// absorb: the margins until the first content collapse with a cleared
	// parent's top margin, spent above its border; they move nothing.
	absorb bool
}

func (s *strut) add(m float32) {
	if m > 0 {
		s.pos = max(s.pos, m)
	} else {
		s.neg = min(s.neg, m)
	}
}

func (s *strut) sum() float32 {
	if s.absorb {
		return 0
	}
	return s.pos + s.neg
}

func (s *strut) resolve(y float32) float32 {
	if s.held {
		y -= s.credit
	}
	y += s.sum()
	*s = strut{armed: s.armed, mark: s.mark}
	if s.armed {
		s.mark, s.armed = y, false
	}
	return y
}

// Layout lays the document out for a viewport of width by height pixels.
// The list is allocated in frame; scratch holds working state and may be
// reset after. res supplies decoded images; nil lays images out as unloaded.
//
// A background fixed in the viewport is placed where the viewport is
// when its box is painted, which boxes laid out first and moved after,
// as positioned boxes, floats and flex items are, are not yet. If any
// moved, the document is laid out again with each placed that much less.
func Layout(d *dom.Document, fc *font.Cache, frame, scratch *pagemem.Arena, width, height int, res *Resources) *List {
	fm, sm := frame.Mark(), scratch.Mark()
	l, again := layout(d, fc, frame, scratch, width, height, res, nil)
	if res != nil && res.Scrolled && l.reach != res.OriginX {
		// The page reaches further left, or less far, than it was laid
		// out for: the viewport stays scrolled as far from its origin.
		res.ScrollX = max(res.ScrollX+l.reach-res.OriginX, 0)
		res.OriginX = l.reach
		frame.Release(fm)
		scratch.Release(sm)
		fm, sm = frame.Mark(), scratch.Mark()
		l, again = layout(d, fc, frame, scratch, width, height, res, nil)
	}
	if again != nil {
		frame.Release(fm)
		scratch.Release(sm)
		l, _ = layout(d, fc, frame, scratch, width, height, res, again)
	}
	return l
}

func layout(d *dom.Document, fc *font.Cache, frame, scratch *pagemem.Arena, width, height int, res *Resources, fixedShift [][2]int32) (*List, [][2]int32) {
	// Most pages draw fewer than eight commands a node; reserving that up
	// front saves growing the stream, which copies it into fresh memory.
	// d.Nodes also counts the nodes removed since the document was last
	// compacted, so a page laid out before reserves a quarter more than
	// its last layout drew instead.
	reserve := 8 * d.Nodes
	f := res.flow()
	if f != nil {
		if n := f.l.Cmds.Len(); n > 0 {
			reserve = n + n/4
		}
		scratch = f.begin(frame)
	}
	l := &List{Cmds: pagemem.NewVec[Cmd](frame, min(max(reserve, 1024), 1<<20)), runs: pagemem.NewVec[run](scratch, 64),
		clipCmd: pagemem.NewVec[uint32](scratch, 16), Containers: pagemem.NewVec[ContainerBox](frame, 0),
		Autos: pagemem.NewVec[AutoBox](frame, 0), Grids: pagemem.NewVec[GridBox](frame, 0), GridTracks: pagemem.NewVec[float32](frame, 0),
		Scrollers: pagemem.NewVec[Scroller](frame, 0), Width: width, Background: 0xffffffff}
	e := engine{
		doc: d, mem: d.Mem, fc: fc, list: l, frame: frame, scratch: scratch, res: res,
		items:  pagemem.NewVec[item](scratch, 256),
		glyphs: pagemem.MakeVec[glyphSlot](scratch, 1<<glyphBits),
		line:   pagemem.NewVec[frag](scratch, 64),
		spans:  pagemem.NewVec[span](scratch, 16),
		flMap:  pagemem.NewVec[[2]pagemem.Ref](scratch, 4),
		boxes:  pagemem.NewVec[placedSpan](scratch, 16),
		cells:  pagemem.NewVec[cell](scratch, 16),
		cols:   pagemem.NewVec[column](scratch, 16),
		rows:   pagemem.NewVec[row](scratch, 16),
		fitems: pagemem.NewVec[flexItem](scratch, 16),
		flines: pagemem.NewVec[flexLine](scratch, 4),

		groups:     pagemem.NewVec[group](scratch, 16),
		floats:     pagemem.NewVec[flt](scratch, 16),
		late:       pagemem.NewVec[floatBox](scratch, 4),
		waiting:    pagemem.NewVec[waitFloat](scratch, 4),
		pend:       pagemem.NewVec[pending](scratch, 4),
		defers:     pagemem.NewVec[deferral](scratch, 0),
		icbs:       pagemem.NewVec[inlineCB](scratch, 4),
		binds:      pagemem.NewVec[binding](scratch, 4),
		stickies:   pagemem.NewVec[sticky](scratch, 0),
		unplaced:   pagemem.NewVec[int32](scratch, 0),
		pins:       pagemem.NewVec[[2]uint32](scratch, 0),
		rclips:     pagemem.NewVec[roundClip](scratch, 0),
		rwraps:     pagemem.NewVec[int32](scratch, 0),
		wraps:      pagemem.NewVec[[2]int32](scratch, 0),
		ports:      pagemem.NewVec[scrollPort](scratch, 0),
		natives:    pagemem.NewVec[uint32](scratch, 0),
		fixedBgs:   pagemem.NewVec[fixedBg](scratch, 0),
		port:       -1,
		focus:      css.Autofocus(d),
		vh:         float32(height),
		viewH:      height,
		bfc:        bfc{top: negInf},
		fixedShift: fixedShift,
		left:       posInf,
		top:        posInf,
		bottom:     negInf,

		scrolled:  pagemem.NewVec[scrolled](scratch, 0),
		scrollers: pagemem.NewVec[uint32](scratch, 0),
		areaBars:  pagemem.NewVec[barLayers](scratch, 0),
	}
	if res != nil && res.Rasters != nil {
		res.Rasters.begin()
	}
	e.layered = res != nil && res.Scrolled && res.Layers
	if e.layered {
		l.Stickies = pagemem.NewVec[Sticky](frame, 0)
	}
	if f != nil {
		e.moves, e.places = pagemem.NewVec[moved](frame, 0), pagemem.NewVec[placed](frame, 0)
		e.fades = pagemem.NewVec[faded](frame, 0)
		e.inks = pagemem.NewVec[ink](frame, 0)
		e.corners, e.cornerWraps = pagemem.NewVec[corner](frame, 0), pagemem.NewVec[int32](frame, 0)
		e.redecos = pagemem.NewVec[redeco](frame, 0)
		e.shifts = pagemem.NewVec[shift](frame, 0)
		e.svgUses = pagemem.NewVec[[2]dom.Ref](frame, 0)
	}
	if res != nil && res.Boxes {
		e.docSel = res.DocSel
		e.hits, e.textOf = true, pagemem.NewVec[dom.Ref](scratch, 256)
		e.collapsedOf = pagemem.NewVec[[2]uint32](scratch, 256)
		l.Boxes = pagemem.NewVec[[4]float32](frame, 256)
		l.Words = pagemem.NewVec[Word](frame, 256)
		l.Spaces = pagemem.NewVec[pagemem.Ref](frame, 0)
		l.Moved = pagemem.NewVec[Moved](frame, 0)
		l.Collapsed = pagemem.NewVec[Collapsed](frame, 0)
		l.Generated = pagemem.NewVec[Generated](frame, 0)
		l.Markers = pagemem.NewVec[PseudoBox](frame, 0)
		l.Placeholders = pagemem.NewVec[PseudoBox](frame, 0)
		l.Media = pagemem.NewVec[Media](frame, 0)
	}
	if e.focus != 0 {
		// Without a selection, the caret is at the start.
		e.sel = Selection{On: true}
		if res != nil && res.Sel.On {
			e.sel = res.Sel
		}
		l.Stops = pagemem.NewVec[Stop](frame, 16)
		e.selRuns = pagemem.NewVec[selRun](scratch, 4)
	}
	e.groups.Push(group{alpha: 255})
	e.own, e.list.key = phaseBlock, phaseInline
	l.runs.Push(run{key: l.key})
	l.Background, e.canvas, e.root = e.canvasBackground()
	canvasBg := -1
	if e.canvas != 0 && e.styleOf(e.canvas).BgImage != 0 {
		l.setKey(phaseBg)
		canvasBg = l.background(0)
		l.setKey(phaseInline)
	}
	e.viewportScroller, e.viewportBody = e.viewportElements()
	rtl := false
	if e.root != 0 {
		e.rootWM, rtl = e.styleOf(e.root).Writing, e.styleOf(e.root).RTL()
		for b := d.FirstChild(e.root); b != 0; b = d.Next(b) {
			if d.IsHTML(b, dom.TagBody) && d.IsHTML(e.root, dom.TagHTML) {
				e.rootWM, rtl = e.styleOf(b).Writing, e.styleOf(b).RTL()
				break
			}
		}
	}
	gx, gy := e.viewportGutters()
	vw := max(float32(width)-gx, 0)
	e.vh, e.vw = max(e.vh-gy, 0), vw
	if res != nil && res.Scrolled {
		e.originX = float32(res.OriginX)
	}
	if f != nil {
		f.sizes.begin(&e, frame.Memory(), width, height)
		e.sz, e.intrinsic, e.measures = &f.sizes, f.sizes.intrinsic, f.sizes.measures
	}
	// The page's tiles, for a page taller than its tiles: its height is
	// not known until it is laid out.
	t := scan.TileSize(width, pageTall(0, 0))
	e.grid = scan.Grid{TW: t[0], TH: t[1]}
	var st strut
	e.cbh = e.vh
	y := e.flow(d.Root, e.originX, vw, 0, &st)
	// Fixed boxes are placed in the viewport where it is scrolled to.
	e.pinning = true
	e.placePending(0, true, e.originX, 0, vw, e.vh)
	e.pinning = false
	e.placeSticky(vw, e.vh, e.scrollX(), e.scrollY())
	l.Pinned = l.Pinned || e.pins.Len() > 0 && !e.layered
	l.Height = int(math.Round(float64(y + max(st.sum(), 0)))) // as Chrome rounds scrollHeight
	l.ScrollW = max(int(math.Round(float64(e.right-e.originX))), int(vw))
	l.RTL, l.OriginX = rtl, int(e.originX)
	if rtl {
		// A right-to-left viewport scrolls across what reaches past its
		// left edge instead.
		if e.left != posInf {
			l.reach = max(int(math.Round(float64(e.originX-e.left))), 0)
		}
		l.ScrollW = l.reach + int(vw)
		if res != nil && res.MaxCanvas > 0 {
			l.reach = min(l.reach, max(res.MaxCanvas/max(l.Height, height, 1)-width, 0))
		}
	}
	e.viewportBars(float32(width), float32(height), gx, gy, float32(l.Height))
	if canvasBg >= 0 {
		e.canvasImages(canvasBg, int32(max(l.OriginX+width, l.ScrollW)), int32(max(l.Height, height)))
	}
	var again [][2]int32
	if fixedShift == nil {
		again = e.fixedMoves()
	}
	if f != nil {
		// Kept filled again where boxes were moved after their tiles were
		// filled, which ordering the boxes again then need not do.
		e.retile(false)
		f.save(&e)
	}
	e.finish()
	return l, again
}

// scrollY is how far down the viewport is scrolled.
func (e *engine) scrollY() float32 {
	if e.res == nil {
		return 0
	}
	return float32(e.res.ScrollY)
}

// scrollX is how far across the viewport is scrolled.
func (e *engine) scrollX() float32 {
	if e.res == nil {
		return 0
	}
	return float32(e.res.ScrollX)
}

// pinY is how far down the viewport the boxes fixed in it are placed.
func (e *engine) pinY() float32 {
	if e.layered {
		return 0
	}
	return e.scrollY()
}

// pinX is how far across the viewport the boxes fixed in it are placed.
func (e *engine) pinX() float32 {
	if e.layered {
		return 0
	}
	return e.scrollX()
}

// finish orders the boxes placed for paint.
func (e *engine) finish() {
	e.roundTurned()
	e.retile(false)
	// Ordering draws the boxes under transforms in the page's tiles, for
	// its height so far.
	pre := pageGrid(max(e.list.Width, e.list.ScrollW), e.list.Height, e.viewH)
	moved := pre != e.grid
	e.grid = pre
	var clips []uint32
	if e.caretCmd != 0 {
		// The overflow clip each command is in, which ordering drops
		// from those it does not cut.
		v := pagemem.MakeVec[uint32](e.scratch, e.list.Cmds.Len())
		clips = v.Slice()
		for i, c := range e.list.Cmds.Slice() {
			clips[i] = c.Clip
		}
	}
	e.order(e.frame)
	e.list.Layers += e.borderDepth
	// Boxes under transforms may have made the page taller, and what the
	// viewport scrolls is wider than it where it overflows it.
	g := pageGrid(max(e.list.Width, e.list.ScrollW), e.list.Height, e.viewH)
	e.list.Tile = [2]int{g.TW, g.TH}
	moved = moved || g != pre
	if l := e.list; moved || l.FixedLayers.Len()+l.Composited.Len() > 0 {
		e.unlayer(1)
		if moved {
			e.grid = g
			e.retile(true)
		}
		e.retileLayers()
		e.unlayer(-1)
	}
	e.grayAfterCaret(clips)
	e.releaseRaster()
}

// pageGrid is the tiles of a page w wide and h tall in a viewport vh
// tall.
func pageGrid(w, h, vh int) scan.Grid {
	t := scan.TileSize(w, pageTall(h, vh))
	return scan.Grid{TW: t[0], TH: t[1]}
}

// pageTall is how tall Chrome's layer of a page h tall in a viewport vh
// tall is, for its tiles: the viewport's at least, and a viewport of no
// height tall enough that it does not matter.
func pageTall(h, vh int) int {
	if vh <= 0 {
		return 1 << 20
	}
	return max(h, vh)
}

// raster is a path and the filler that fills it as Skia does, kept from
// one layout to the next so that their buffers, once grown, are reused.
// fillMask fills p into dst, a zeroed w×h mask whose first pixel is the
// canvas pixel (x0, y0), as Chrome's raster tiles fill it. What Chrome
// draws apart from the page's tiles, a pattern's tile or a filter's
// layer, and what is drawn here before a transform moves it, is filled
// in one piece.
func (e *engine) fillMask(p *scan.Path, rule scan.FillRule, dst []byte, w, h, x0, y0 int32) {
	if e.svgPatterns > 0 || e.svgFilters > 0 || e.xformRec != 0 {
		e.rast().fill.Fill(p, rule, dst, int(w), int(h), int(w))
		return
	}
	e.rast().fill.FillTiles(p, rule, dst, int(w), int(h), int(w), int(x0), int(y0))
}

// fillDevice is fillMask for p in canvas pixels, clipped to dst.
func (e *engine) fillDevice(p *scan.Path, rule scan.FillRule, dst []byte, w, h, x0, y0 int32) {
	e.fillClipped(p, rule, dst, w, h, x0, y0, [4]int32{x0, y0, x0 + w, y0 + h})
}

// fillWhole is fillDevice for a path Chrome clips only to its tiles, from
// the left of the layer they tile: retile fills again a box drawn before it
// is placed that reached past it.
func (e *engine) fillWhole(p *scan.Path, rule scan.FillRule, dst []byte, w, h, x0, y0 int32) {
	e.fillWholeTwo(p, rule, dst, nil, w, h, x0, y0)
}

// fillWholeTwo is fillWhole marking in two, if not nil, the pixels
// blitAntiH2 alone covered.
func (e *engine) fillWholeTwo(p *scan.Path, rule scan.FillRule, dst, two []byte, w, h, x0, y0 int32) {
	if e.svgPatterns > 0 || e.svgFilters > 0 || e.xformRec != 0 {
		e.rast().fill.FillWindow(p, rule, dst, int(w), int(h), int(w), int(x0), int(y0))
		return
	}
	const far = 1 << 30
	clip := [4]int32{-far, -far, far, far}
	if e.shapeCut != nil {
		clip = *e.shapeCut
	}
	f := &e.rast().fill
	f.Mark(two)
	e.fillClipped(p, rule, dst, w, h, x0, y0, clip)
	f.Mark(nil)
}

// fillClipped is fillDevice clipped to clip, x0, y0, x1, y1 in canvas
// pixels, as well as to Chrome's tiles. dst, and the marks the filler
// makes if any, hold zeros.
func (e *engine) fillClipped(p *scan.Path, rule scan.FillRule, dst []byte, w, h, x0, y0 int32, clip [4]int32) {
	f := &e.rast().fill
	whole := e.svgPatterns > 0 || e.svgFilters > 0 || e.xformRec != 0
	// A mask filled as a layout before filled it is copied, with the
	// marks the fill made.
	var rs *Rasters
	var k rasterKey
	n := int(w) * int(h)
	if b := e.lowClip; b != nil {
		clip = [4]int32{max(clip[0], b[0]), max(clip[1], b[1]), min(clip[2], b[2]), min(clip[3], b[3])}
		if clip[2] <= clip[0] || clip[3] <= clip[1] {
			clip = [4]int32{x0, y0, x0, y0}
		}
	}
	cut := whole && e.lowClip != nil
	marks := f.Marks()
	if e.res != nil && e.res.Rasters != nil && (marks == nil || len(marks) == n) && !f.Starting() && f.Layer == [4]int{} {
		rs = e.res.Rasters
		mode := uint8(0)
		if whole {
			mode = 1
		}
		if marks != nil {
			mode |= 2
		}
		if f.RLE {
			mode |= 4
		}
		k = rs.key(p, rule, w, h, x0, y0, clip, mode, &f.Grid)
		k.size += uint32(len(marks))
		if rs.get(k, dst[:n], marks) {
			if whole {
				p.ScaleTranslate(1, 1, -float32(x0), -float32(y0))
			}
			return
		}
	}
	if cut {
		c := [4]int{int(clip[0]), int(clip[1]), int(clip[2]), int(clip[3])}
		f.FillIn(p, rule, false, dst, int(w), int(h), int(w), int(x0), int(y0), c)
		p.ScaleTranslate(1, 1, -float32(x0), -float32(y0))
	} else if whole {
		p.ScaleTranslate(1, 1, -float32(x0), -float32(y0))
		f.Fill(p, rule, dst, int(w), int(h), int(w))
	} else {
		c := [4]int{int(clip[0]), int(clip[1]), int(clip[2]), int(clip[3])}
		f.FillClipped(p, rule, dst, int(w), int(h), int(w), int(x0), int(y0), c)
	}
	if rs != nil {
		rs.put(k, dst[:n], marks)
	}
}

// hairMask puts in dst, w×h from the canvas pixel (x0, y0), the coverage
// of Skia's antialiased hairline of p, which is in canvas pixels less
// (x0, y0): a pixel the line crosses twice is covered as by both blends.
func (e *engine) hairMask(p *scan.Path, dst, two []byte, w, h, x0, y0 int32) {
	r := e.rast()
	n := int(w * h)
	if cap(r.over) < n {
		r.over = make([]byte, n)
	}
	over := r.over[:n]
	clear(over)
	clear(dst)
	clear(two)
	const far = 1 << 20
	var used bool
	if e.svgPatterns > 0 || e.svgFilters > 0 || e.xformRec != 0 {
		used = r.fill.Hair(p, scan.ButtCap, 255, dst, over, int(w), int(h), int(w), -far, -far, far, far)
	} else {
		r.fill.Mark(two)
		used = r.fill.HairTiles(p, scan.ButtCap, 255, dst, over, int(w), int(h), int(w), int(x0), int(y0), -far, -far, far, far)
		r.fill.Mark(nil)
	}
	if used {
		for i, b := range over {
			a := uint32(dst[i])
			dst[i] = byte(a + uint32(b) - (a*uint32(b)+127)/255)
		}
	}
}

type raster struct {
	fill                         scan.Filler
	path                         scan.Path
	stroker                      scan.Stroker
	dasher                       scan.Dasher
	strokeSrc, strokeOut, dashed scan.Path
	center                       scan.Path
	measure                      scan.ContourMeasure
	blur                         scan.MaskBlur
	blurSrc                      []byte
	over                         []byte
}

var rasters struct {
	sync.Mutex
	free []*raster
}

// rast is the engine's raster, taken from those kept when first needed.
func (e *engine) rast() *raster {
	if e.rs == nil {
		rasters.Lock()
		if n := len(rasters.free); n > 0 {
			e.rs = rasters.free[n-1]
			rasters.free = rasters.free[:n-1]
		}
		rasters.Unlock()
		if e.rs == nil {
			e.rs = new(raster)
		}
	}
	e.rs.fill.Grid = e.grid
	return e.rs
}

func (e *engine) style(r pagemem.Ref) *style.Style { return style.Get(e.mem, r) }

func (e *engine) styleOf(n dom.Ref) *style.Style { return style.Get(e.mem, e.ref(n)) }

// inlineLevel reports whether child n of a block container takes part in
// its inline formatting context (text, comments and inline-level elements).
func (e *engine) inlineLevel(n dom.Ref) bool {
	if e.doc.Kind(n) != dom.KindElement {
		return true
	}
	if e.outOfFlow(e.styleOf(n)) {
		return true
	}
	switch e.styleOf(n).Display {
	case style.DisplayInline, style.DisplayInlineBlock, style.DisplayInlineTable, style.DisplayNone:
		return true
	}
	return false
}

// skipped reports whether n generates no box: display none, columns, an
// embed without src or type, and the content of a closed details element
// other than its summary.
func (e *engine) skipped(parent, n dom.Ref) bool {
	d := e.doc
	if d.Kind(n) == dom.KindElement {
		switch e.styleOf(n).Display {
		case style.DisplayNone, style.DisplayColumn, style.DisplayColumnGroup:
			return true
		}
		if e.noEmbed(n) {
			return true
		}
	}
	if d.IsHTML(parent, dom.TagDetails) {
		if _, open := d.Attr(parent, "open"); !open {
			return !(d.IsHTML(n, dom.TagSummary) && e.firstSummary(parent) == n)
		}
	}
	return false
}

func (e *engine) firstSummary(details dom.Ref) dom.Ref {
	for c := e.doc.FirstChild(details); c != 0; c = e.doc.Next(c) {
		if e.doc.IsHTML(c, dom.TagSummary) {
			return c
		}
	}
	return 0
}

// flow lays out the children of block container n in the content box at x,
// width w, from y, with st the margin pending above them. It returns the
// bottom of the last content; the margin below it is left in st.
// lineClamp counts the lines of root, a vertical -webkit-box with
// -webkit-line-clamp: left more go before the one that ends in an
// ellipsis if content follows, line is set while that one is placed, and
// once done, bottom is where it ends, which the box's content ends at.
// next is the node after the inline run being laid out among its
// siblings.
type lineClamp struct {
	root, next dom.Ref
	left       int32
	line, done bool
	bottom     float32
}

// clampLines is the lines a box with style s clamps its content to, 0 if
// none.
func (e *engine) clampLines(s *style.Style) int32 {
	if s.Ext == 0 {
		return 0
	}
	if x := s.X(e.mem); x.WebkitBox && x.BoxVertical {
		return int32(x.LineClamp)
	}
	return 0
}

// flow lays out the content of block container n. The lines of a box
// that clamps them count toward its clamp, and the box ends at the line
// that ends it, but those of formatting contexts inside it do not.
func (e *engine) flow(n dom.Ref, x, w, y float32, st *strut) float32 {
	var k int32
	if e.isElement(n) {
		s := e.styleOf(n)
		if k = e.clampLines(s); k == 0 && e.clamp.left > 0 && (e.bfcRoot(n, s) || s.Flags&style.FlexBox != 0) {
			k = -1
		}
	}
	if k == 0 {
		next := e.clamp.next
		end := e.flowContent(n, x, w, y, st)
		e.clamp.next = next
		return end
	}
	outer := e.clamp
	e.clamp = lineClamp{root: n, left: max(k, 0)}
	end := e.flowContent(n, x, w, y, st)
	if k > 0 && e.clamp.done {
		end = e.clamp.bottom
	}
	e.clamp = outer
	return end
}

func (e *engine) flowContent(n dom.Ref, x, w, y float32, st *strut) float32 {
	armed := st.armed
	end := e.flowChildren(n, x, w, y, st)
	if e.marker.active && e.isElement(n) && e.styleOf(n).Display == style.DisplayListItem {
		// The content starts where its first box placed resolved the
		// margins above it.
		top := y
		switch {
		case end == y:
			top = e.resolve(st, y)
		case armed && !st.armed:
			top = st.mark
		}
		end = e.loneMarker(n, x, w, top, end)
	}
	if end == y && e.editingRoot(n) {
		// Blink gives the empty root its line but collapses the margins
		// above it with those below it all the same.
		pos, neg := st.pos, st.neg
		top := e.resolve(st, end)
		st.pos, st.neg = pos, neg
		s := e.styleOf(n)
		asc, desc, lh := e.vmetrics(s)
		end = top + lh
		// Its baseline is the font's, the line's leading split around it,
		// in whole px.
		e.base, e.hasBase = top+float32(math.Trunc(float64(asc+fixedHalf(lh-asc-desc)))), true
		if d := e.docSel; d != nil && d.Caret == n && !e.dry {
			e.emptyCaret(s, x, w, top)
		}
	}
	return end
}

func (e *engine) flowChildren(n dom.Ref, x, w, y float32, st *strut) float32 {
	if e.isElement(n) && e.styleOf(n).Flags&style.FlexBox != 0 {
		ib := e.inlineBase
		e.inlineBase = false
		defer func() { e.inlineBase = ib }()
		if e.isGrid(n) {
			return e.gridLayout(n, x, w, y)
		}
		return e.flexLayout(n, x, w, y)
	}
	d := e.doc
	counter := e.listCounter(n)
	first := true
	if e.isMtd(n) {
		return e.mtdRow(n, x, w, e.resolve(st, y))
	}
	// deep is the end of the lowest child, which a later one's negative
	// margin may start above.
	deep := float32(negInf)
	defer func() { e.reachDown(x, w, y, deep) }()
	for c := d.FirstChild(n); c != 0; {
		if e.inlineLevel(c) {
			base := e.items.Len()
			e.inSpace = true
			if first {
				e.insideMarker(n)
			}
			for ; c != 0 && e.inlineLevel(c); c = d.Next(c) {
				if !e.skipped(n, c) {
					e.collect(c)
				}
				if e.isElement(c) && e.styleOf(c).Display == style.DisplayListItem {
					// A floated list item counts.
					counter.next(d, c)
				}
			}
			e.clamp.next = c
			y = e.inlineRun(n, c, x, w, y, st, base, &first, &counter)
			deep = max(deep, y)
			e.items.Truncate(base)
			continue
		}
		if e.skipped(n, c) || e.isLegendOf(n, c) {
			c = d.Next(c)
			continue
		}
		if m := &e.marker; m.active && m.inside {
			// An inside marker before a block is a line of its own.
			base := e.items.Len()
			e.insideMarker(n)
			y = e.resolve(st, y)
			y = e.inline(n, x, w, y, base, e.items.Len(), first)
			e.items.Truncate(base)
			first = false
		}
		cs := e.styleOf(c)
		item := cs.Display == style.DisplayListItem
		if item {
			e.setMarker(c, cs.List, counter.next(d, c), contentStart(cs, x, w))
		}
		pend := e.marker.active && !e.marker.inside && !item
		fb, hf := e.firstBase, e.hasFirst
		if pend {
			e.hasFirst = false
		}
		y = e.blockBox(c, x, w, y, st)
		deep = max(deep, y)
		switch {
		case item:
			e.marker.active = false
		case pend:
			// A marker no line of the block took stands on its first
			// baseline, as a flex container's, or goes to the next block.
			if e.marker.active && e.hasFirst {
				base := float32(math.Round(float64(e.firstBase)))
				above, _ := e.markerMetrics()
				e.outsideMarker(base, e.floatIn(base-above))
			}
			if hf {
				e.firstBase, e.hasFirst = fb, hf
			}
		}
		c = d.Next(c)
	}
	return y
}

func (e *engine) isElement(n dom.Ref) bool { return e.doc.Kind(n) == dom.KindElement }

// reachDown has the page grow to deep, below the end y of content laid
// out from x, w wide, as Chrome's scrollable overflow takes in boxes that
// later ones' margins moved back over.
func (e *engine) reachDown(x, w, y, deep float32) {
	if deep > y && e.xformRec == 0 && !e.dry {
		y0 := snap(y)
		e.list.add(cmdExtent, snap(x), y0, max(snap(x+w)-snap(x), 1), snap(deep)-y0, 0, 0)
	}
}

// editingRoot reports whether n is an element a contenteditable attribute
// makes editable that is not in another such, which Chrome gives a line
// for the caret even when it is empty.
func (e *engine) editingRoot(n dom.Ref) bool {
	editable := func(n dom.Ref) (bool, bool) {
		v, ok := e.doc.Attr(n, "contenteditable")
		if !ok {
			return false, false
		}
		switch strings.ToLower(strings.TrimSpace(string(v))) {
		case "", "true", "plaintext-only":
			return true, true
		case "false":
			return false, true
		}
		return false, false
	}
	if !e.isElement(n) {
		return false
	}
	if on, ok := editable(n); !on || !ok {
		return false
	}
	for p := e.doc.Parent(n); p != 0 && e.isElement(p); p = e.doc.Parent(p) {
		if on, ok := editable(p); ok {
			return !on
		}
	}
	return true
}

// outOfFlow reports whether a box with style s is a float or absolutely
// positioned.
func (e *engine) outOfFlow(s *style.Style) bool {
	return s.Display != style.DisplayNone &&
		(s.Float != style.FloatNone || s.Position == style.PosAbsolute || s.Position == style.PosFixed)
}

// inlineRun lays out items [base, len) collected from consecutive
// inline-level children of n before its child after, or zero at its end;
// block boxes inside inlines split it.
func (e *engine) inlineRun(n, after dom.Ref, x, w, y float32, st *strut, base int, first *bool, counter *listCounter) float32 {
	end := e.items.Len()
	for i := base; i < end; {
		j := i
		for j < end && e.items.At(j).kind != itemBlock {
			j++
		}
		if e.hasContent(i, j) {
			y = e.resolve(st, y)
			e.lineNext = after
			if j < end {
				e.lineNext = e.items.At(j).text
			}
			y = e.inline(n, x, w, y, i, j, *first)
			*first = false
		} else {
			e.outOfFlowItems(n, x, w, y+st.sum(), i, j, st.armed, *first)
		}
		if j < end {
			b := e.items.At(j).text
			var rel relStack
			e.openRel(&rel, n, b, w)
			if bs := e.styleOf(b); bs.Display == style.DisplayListItem {
				e.setMarker(b, bs.List, counter.next(e.doc, b), contentStart(bs, x, w))
			}
			y = e.blockBox(b, x, w, y, st)
			e.marker.active = false
			for rel.n > 0 {
				rel.close(e, rel.s[rel.n-1].style)
			}
		}
		i = j + 1
	}
	return y
}

// openRel opens the relatively positioned inline boxes between container n
// and block b inside them, outermost first, so that b moves with them.
func (e *engine) openRel(rel *relStack, n, b dom.Ref, cbw float32) {
	d := e.doc
	a := d.Parent(b)
	if a == n || a == 0 {
		return
	}
	e.openRel(rel, n, a, cbw)
	if e.inlineGroup(e.styleOf(a)) {
		rel.open(e, e.aux(a), cbw)
	}
}

// outOfFlowItems places the floats and absolute boxes among items [i, j),
// a run without line content in container n, at y. While an ancestor's top
// margin is still collapsing (armed), the floats wait to go where it
// resolves.
func (e *engine) outOfFlowItems(n dom.Ref, x, w, y float32, i, j int, armed, first bool) {
	wait := e.waiting.Len()
	// The offset of the relatively positioned inline boxes open here.
	var dx, dy float32
	for k := i; k < j; k++ {
		it := *e.items.At(k)
		switch it.kind {
		case itemFloat:
			fb := e.layoutFloat(it.text, w)
			if armed {
				e.waiting.Push(waitFloat{fb: fb, cx: x, cw: w})
			} else {
				e.placeFloat(fb, x, w, y)
			}
		case itemAbs:
			sx, rtl := x, e.styleOf(n).RTL()
			if rtl {
				sx = x + w
			}
			if e.styleOf(it.text).Flags&style.InlineStatic != 0 {
				sx = e.lineStart(n, x, w, y, wait, 0)
			}
			e.staticPos(it.text, sx+dx, y+dy, rtl)
		case itemOpen, itemClose:
			s := e.style(it.style)
			var ox, oy float32
			if s.Position == style.PosRelative {
				ox, oy = RelOffset(s, e.styleOf(n).RTL(), w, e.cbh)
			}
			if it.kind == itemClose {
				if positioned(s) {
					dx, dy = dx-ox, dy-oy
				}
				continue
			}
			dx, dy = dx+ox, dy+oy
			if e.hits {
				// The boxes on an empty line have no size and stand at its
				// start, as Blink places the box fragments of an empty
				// line box.
				h := e.hitNode(it.text)
				cs := e.styleOf(n)
				indent := float32(0)
				if first {
					indent = textIndent(cs, w)
				}
				e.addBox(s, e.lineStart(n, x, w, y, wait, indent)+dx, y+dy, 0, 0, h, h != it.text)
			}
			if positioned(s) {
				m := e.mark(e.lineStart(n, x, w, y, wait, 0)+dx, y+dy)
				e.icbs.Push(inlineCB{n: it.text, m0: m, m1: m, l1: m, r0: m})
			} else {
				dx, dy = dx-ox, dy-oy
			}
		}
	}
}

// lineStart is where an empty line at y in container n starts: beside the
// floats there and those waiting from waiting[wait:] on, indented by
// indent, aligned as n aligns its lines.
func (e *engine) lineStart(n dom.Ref, x, w, y float32, wait int, indent float32) float32 {
	lo, hi, _ := e.space(y, 0, x, x+w)
	for _, f := range e.waiting.Slice()[wait:] {
		if f.fb.w > hi-lo {
			continue
		}
		if e.styleOf(f.fb.n).Float == style.FloatRight {
			hi -= f.fb.w
		} else {
			lo += f.fb.w
		}
	}
	if e.styleOf(n).RTL() {
		hi -= indent
	} else {
		lo += indent
	}
	switch lineAlign(e.styleOf(n)) {
	case style.AlignCenter:
		return (lo + hi) / 2
	case style.AlignRight:
		return hi
	}
	return lo
}

// contentStart is where the content box of a block with style s, in a
// containing block [x, x+w), starts: its left edge, or its right edge in
// right-to-left text.
func contentStart(s *style.Style, x, w float32) float32 {
	if s.RTL() {
		return x + w - s.Margin[style.Right] - s.Border[style.Right] - s.Pad[style.Right]
	}
	return x + s.Margin[style.Left] + s.Border[style.Left] + s.Pad[style.Left]
}

// lineAlign is how s aligns its lines: text-align resolved against its
// direction to left, center or right.
func lineAlign(s *style.Style) style.Align {
	a := s.Align & style.AlignText
	if a == style.AlignJustify {
		a = style.AlignStart
	}
	return alignOf(a, s)
}

// lastAlign is the alignment of a block's last line and of lines ending at
// a forced break: text-align-last, or if auto text-align, start for
// justify.
func lastAlign(s *style.Style) style.Align {
	if s.AlignLast != 0 {
		return s.AlignLast - 1
	}
	if a := s.Align & style.AlignText; a != style.AlignJustify {
		return a
	}
	return style.AlignStart
}

// alignOf is text alignment a as left, right, center or justify.
func alignOf(a style.Align, s *style.Style) style.Align {
	switch a {
	case style.AlignStart, style.AlignEnd:
		if (a == style.AlignEnd) != s.RTL() {
			return style.AlignRight
		}
		return style.AlignLeft
	default:
		return a
	}
}

// parentRTL reports whether n's parent, the containing block of an in-flow
// box, has direction: rtl.
func (e *engine) parentRTL(n dom.Ref) bool {
	if p := e.doc.Parent(n); p != 0 && e.isElement(p) {
		return e.styleOf(p).RTL()
	}
	return e.styleOf(n).RTL()
}

// parentAlign is the Align of n's parent, the containing block of an
// in-flow box: its direction and text-align.
func (e *engine) parentAlign(n dom.Ref) style.Align {
	if p := e.doc.Parent(n); p != 0 && e.isElement(p) {
		return e.styleOf(p).Align
	}
	return e.styleOf(n).Align & style.AlignRTL
}

// boxOffset is the left margin a block-level box with style s, border-box
// width bw and margins ml and mr takes in a containing block cw wide and
// aligned pa (CSS 2.1 10.3.3): auto margins share the free space, else
// the containing block's -webkit- text-align places it as Blink does, and
// if there is none to share, the margin at the end of the containing
// block's direction, rtl or not, gives way.
func boxOffset(s *style.Style, pa style.Align, cw, bw, ml, mr float32) float32 {
	free := cw - bw - ml - mr
	auto := s.Flags & (style.AutoLeft | style.AutoRight)
	if free > 0 {
		switch auto {
		case style.AutoLeft | style.AutoRight:
			return ml + luHalf(free)
		case style.AutoLeft:
			return ml + free
		case style.AutoRight:
			return ml
		}
	}
	rtl := pa&style.AlignRTL != 0
	if pa&style.AlignWebkit != 0 && auto == 0 {
		f := max(free, 0)
		var off float32
		switch pa & style.AlignText {
		case style.AlignLeft:
			if rtl {
				off = f
			}
		case style.AlignCenter:
			off = luHalf(f)
		case style.AlignRight:
			if !rtl {
				off = f
			}
		}
		if rtl {
			return ml + free - off
		}
		return ml + off
	}
	if rtl {
		return ml + free
	}
	return ml
}

// bfcRoot reports whether n establishes a block formatting context: its
// margins stay inside it, it contains its floats and it doesn't overlap
// floats outside it.
func (e *engine) bfcRoot(n dom.Ref, s *style.Style) bool {
	if s.Flags&style.NewBFC != 0 || e.containsBox(s) || s.Math&style.MathBox != 0 || scrolls(s) && n != e.viewportBody || e.outOfFlow(s) || e.isMulticol(n, s) || e.isSpanner(n, s) {
		return true
	}
	switch s.Display {
	case style.DisplayInlineBlock, style.DisplayTable, style.DisplayInlineTable, style.DisplayCell,
		style.DisplayCaption:
		return true
	}
	if e.doc.NS(n) == dom.NSHTML {
		switch e.doc.Tag(n) {
		case dom.TagHTML, dom.TagFieldset, dom.TagDialog, dom.TagButton:
			return true
		}
	}
	return false
}

// specWidth is the content width s specifies in a containing block of
// width cw, or style.Auto.
func specWidth(s *style.Style, cw float32) float32 {
	w := style.Resolve(s.Width, s.Flags&style.PctWidth != 0, cw)
	if w == style.Auto {
		return w
	}
	return max(w-hSizing(s), 0)
}

// hSizing and vSizing are what s's width and height include besides the
// content: the padding and border with box-sizing: border-box, and the
// room for scroll bars, which comes out of the content, either way.
func hSizing(s *style.Style) float32 {
	if s.Flags&style.BorderBox != 0 {
		return hExtra(s)
	}
	gx, _ := s.Gutters()
	return gx
}

func vSizing(s *style.Style) float32 {
	if s.Flags&style.BorderBox != 0 {
		return vExtra(s)
	}
	_, gy := s.Gutters()
	return gy
}

// clampWidth applies min-width and max-width to content width w.
func clampWidth(s *style.Style, w, cw float32) float32 {
	bb := hSizing(s)
	if mx := style.Resolve(s.MaxWidth, s.Flags&style.PctMaxWidth != 0, cw); mx != style.Auto {
		w = min(w, max(mx-bb, 0))
	}
	mn := style.Resolve(s.MinWidth, s.Flags&style.PctMinWidth != 0, cw)
	return max(w, mn-bb)
}

// clampHeight applies height, min-height and max-height to content height h.
func clampHeight(s *style.Style, h float32) float32 {
	bb := vSizing(s)
	if s.Height != style.Auto && s.Flags&style.PctHeight == 0 {
		h = max(style.LU(s.Height)-bb, 0)
	}
	if s.MaxHeight >= 0 {
		h = min(h, max(style.LU(s.MaxHeight)-bb, 0))
	}
	return max(h, style.LU(s.MinHeight)-bb)
}

// fitHeight applies a max-height of the content height ext to content
// height h.
func fitHeight(s *style.Style, h, ext float32) float32 {
	if s.MaxHeight != style.MaxContent || h <= ext {
		return h
	}
	bb := vSizing(s)
	return max(ext, s.MinHeight-bb)
}

// specHeight is s's definite content height: a length, or a percentage of
// a definite containing block height; style.Auto otherwise, and when a
// max-height of its content height may lower it.
func (e *engine) specHeight(s *style.Style) float32 {
	h := e.heightOf(s)
	if h == style.Auto || s.MaxHeight == style.MaxContent {
		return style.Auto
	}
	return clampHeight(s, h)
}

// heightOf is the content height s's height property gives: a length, or a
// percentage of a definite containing block height; style.Auto otherwise.
func (e *engine) heightOf(s *style.Style) float32 {
	h := s.Height
	if h == style.Auto {
		return h
	}
	pct := s.Flags&style.PctHeight != 0
	if pct && e.cbh == style.Auto {
		return style.Auto
	}
	return max(style.Resolve(h, pct, e.cbh)-vSizing(s), 0)
}

// hExtra is the horizontal padding and border.
func hExtra(s *style.Style) float32 {
	return s.Pad[style.Left] + s.Pad[style.Right] + s.Border[style.Left] + s.Border[style.Right]
}

func vExtra(s *style.Style) float32 {
	return s.Pad[style.Top] + s.Pad[style.Bottom] + s.Border[style.Top] + s.Border[style.Bottom]
}

// hsize resolves a block box's left margin and border-box width in a
// containing block of width cw.
func (e *engine) hsize(n dom.Ref, s *style.Style, cw float32) (ml, bw float32) {
	hx := hExtra(s)
	ml, mr := s.Margin[style.Left], s.Margin[style.Right]
	w := specWidth(s, cw)
	if w == style.Auto && s.Ext != 0 {
		w = e.ratioAutoWidth(n, s, e.specHeight(s))
	}
	if w == style.Auto {
		w = cw - ml - mr - hx
		// A button's automatic width is its fit-content width, as the
		// HTML rendering rules have it.
		if s.Flags&style.FitContent != 0 || e.doc.IsHTML(n, dom.TagButton) {
			mn, mx := e.contentSizes(n)
			w = e.fitWidth(s, mn, mx, w)
		}
		if s.Ext != 0 {
			w = e.ratioClampWidth(s, w, e.specHeight(s))
		}
	}
	if s.Width == style.Auto {
		w = e.sized(s, style.SlotWidth, w)
	}
	w = max(e.kwClamp(n, s, clampWidth(s, w, cw)), 0)
	bw = w + hx
	return boxOffset(s, e.parentAlign(n), cw, bw, ml, mr), bw
}

// blockBox lays out block-level box n in the containing block [cx, cx+cw)
// from y, with st the margin pending above it, and returns the bottom of its
// border box; its bottom margin is left in st.
func (e *engine) blockBox(n dom.Ref, cx, cw, y float32, st *strut) float32 {
	mark := e.bind(n, cw, e.cbh)
	y = e.boundBlock(n, cx, cw, y, st)
	e.unbind(mark)
	return y
}

func (e *engine) boundBlock(n dom.Ref, cx, cw, y float32, st *strut) float32 {
	s := e.styleOf(n)
	floor := float32(negInf)
	// Floats waiting on the margins above would move down with them, so a
	// box that clears them has clearance (CSS 2.1 section 9.5.2).
	forced := s.Clear != style.ClearNone && e.waitingCleared(s.Clear)
	fc := s.Display == style.DisplayTable || e.isReplaced(n) || e.bfcRoot(n, s) || e.orthogonal(n, s)
	// A formatting context root that doesn't fit beside the floats waiting
	// on its margin goes below them, as if cleared, its margin dropped.
	separated := false
	if s.Clear != style.ClearNone || fc && !e.besideWaiting(n, s, cx, cw, y, st) {
		separated = fc && s.Clear == style.ClearNone && e.waiting.Len() > int(e.bfc.wait)
		e.flushWaiting(y + st.sum())
	}
	if e.hasFloats() {
		if s.Clear != style.ClearNone {
			floor = e.clearY(s.Clear)
		}
		if fc {
			m := *st
			if !separated {
				m.add(s.Margin[style.Top])
			}
			var f float32
			cx, cw, f = e.avoidFloats(n, s, cx, cw, max(y+m.sum(), floor))
			floor = max(floor, f)
		}
	}
	m := *st
	m.add(s.Margin[style.Top])
	if floor != negInf && s.Clear != style.ClearNone && e.collapsesTop(n, s) {
		e.leadingMargins(n, &m)
	}
	cleared := forced || separated || floor > y+m.sum()
	if e.colRec {
		return e.colBlock(n, s, fc, cx, cw, y, st, max(y+m.sum(), floor), floor, cleared, separated)
	}
	if e.colOOF && (fc || s.Math&style.MathBox != 0) {
		// In an absolute box broken across columns, a box not broken
		// inside goes whole into the column its top is in.
		c0, top := e.list.Cmds.Len(), max(y+m.sum(), floor)
		e.colOOF = false
		y = e.placeBlock(n, s, cx, cw, y, st, floor, cleared, separated)
		e.colOOF = true
		e.colWhole(c0, top)
		return y
	}
	return e.placeBlock(n, s, cx, cw, y, st, floor, cleared, separated)
}

// placeBlock lays out block-level box n, as boundBlock found it.
func (e *engine) placeBlock(n dom.Ref, s *style.Style, cx, cw, y float32, st *strut, floor float32, cleared, separated bool) float32 {
	switch {
	case s.Display == style.DisplayTable:
		base, hasBase := e.base, e.hasBase
		y = e.tableBlock(n, cx, cw, y, st, floor, cleared && (s.Clear != style.ClearNone || separated))
		if e.inlineBase {
			// A table gives an inline-block no baseline.
			e.base, e.hasBase = base, hasBase
		}
		return y
	case e.orthogonal(n, s):
		return e.turnedBlock(n, s, cx, cw, y, st, floor, cleared && (s.Clear != style.ClearNone || separated))
	case e.isReplaced(n):
		return e.replacedBlock(n, cx, cw, y, st, floor, cleared && (s.Clear != style.ClearNone || separated))
	case s.Math&style.MathBox != 0:
		return e.mathBlock(n, cx, cw, y, st, floor, cleared && (s.Clear != style.ClearNone || separated))
	}
	return e.flowBox(n, cx, cw, y, st, floor, cleared)
}

// collapsesTop reports whether block box n's top margin may collapse with
// its first child's.
func (e *engine) collapsesTop(n dom.Ref, s *style.Style) bool {
	return s.Border[style.Top] == 0 && s.Pad[style.Top] == 0 && s.Display != style.DisplayTable &&
		!e.isReplaced(n) && !e.bfcRoot(n, s)
}

// leadingMargins adds to st the top margins of n's first in-flow children
// that collapse with its own, down the chain of first children.
func (e *engine) leadingMargins(n dom.Ref, st *strut) {
	d := e.doc
	for c := d.FirstChild(n); c != 0; c = d.Next(c) {
		if !e.isElement(c) {
			if d.Kind(c) == dom.KindText && !blank(d.Data(c)) {
				return
			}
			continue
		}
		cs := e.styleOf(c)
		if cs.Display == style.DisplayNone || e.outOfFlow(cs) {
			continue
		}
		if e.inlineLevel(c) {
			return
		}
		st.add(cs.Margin[style.Top])
		if e.collapsesTop(c, cs) {
			e.leadingMargins(c, st)
		}
		return
	}
}

func blank(b []byte) bool {
	for _, c := range b {
		if !isSpace(c) {
			return false
		}
	}
	return true
}

// besideWaiting places the floats waiting on the margins above formatting
// context root n where its own top margin, collapsing with them, puts it,
// and keeps them there if n fits beside them; else it takes them back and
// reports false, and they go above that margin, n below them.
func (e *engine) besideWaiting(n dom.Ref, s *style.Style, cx, cw, y float32, st *strut) bool {
	w0, w1 := int(e.bfc.wait), e.waiting.Len()
	if w0 == w1 || s.Clear != style.ClearNone {
		return false
	}
	m := *st
	m.add(s.Margin[style.Top])
	hyp := y + m.sum()
	f0, top := e.floats.Len(), e.bfc.top
	for i := w0; i < w1; i++ {
		w := *e.waiting.At(i)
		e.placeFloat(w.fb, w.cx, w.cw, hyp)
	}
	if _, _, at := e.avoidFloats(n, s, cx, cw, hyp); at <= hyp {
		e.waiting.Truncate(w0)
		return true
	}
	for i := w0; i < w1; i++ {
		w, f := e.waiting.At(i), e.floats.At(f0+i-w0)
		e.list.translate(int(w.fb.c0), int(w.fb.c1), -snap(f.x0), -snap(f.y0))
		e.repenFrom(int(w.fb.c0), int(w.fb.c1), -f.pen[0], -f.pen[1], int(w.fb.c0), true)
	}
	e.floats.Truncate(f0)
	e.bfc.top = top
	return false
}

// waitingCleared reports whether a float waiting for the margins above to
// resolve is one that clear c moves a box below.
func (e *engine) waitingCleared(c style.Clear) bool {
	for _, w := range e.waiting.Slice()[e.bfc.wait:] {
		right := e.styleOf(w.fb.n).Float == style.FloatRight
		if c == style.ClearBoth || right == (c == style.ClearRight) {
			return true
		}
	}
	return false
}

// clearTop resolves the margins above a box at y and returns the top of
// its border box. With clearance its own top margin, added to st after
// the margins above it, doesn't collapse with them, and its border box
// goes at floor (CSS 2.1 section 9.5.2).
func (e *engine) clearTop(st *strut, above strut, y, floor float32, cleared bool) float32 {
	if !cleared {
		return max(e.resolve(st, y), floor)
	}
	st.pos, st.neg = above.pos, above.neg
	e.resolve(st, y)
	return floor
}

// flowBox lays out a block container box whose border box starts no higher
// than floor; cleared reports whether it has clearance.
func (e *engine) flowBox(n dom.Ref, cx, cw, y float32, st *strut, floor float32, cleared bool) float32 {
	sr := e.ref(n)
	s := e.style(sr)
	ml, bw := e.hsize(n, s, cw)
	x := cx + ml
	p0 := e.colPieces.Len()
	if s.Display == style.DisplayListItem && e.marker.active {
		// Beside floats, a root moves.
		e.marker.x = x + s.Border[style.Left] + s.Pad[style.Left]
		if s.RTL() {
			e.marker.x = x + bw - s.Border[style.Right] - s.Pad[style.Right]
		}
	}
	above := *st
	st.add(s.Margin[style.Top])
	bfc := e.bfcRoot(n, s)
	collapseTop := !bfc && !cleared && s.Border[style.Top] == 0 && s.Pad[style.Top] == 0
	bs := e.enter(n, s, kindFlow, cw)
	bg := e.background(n, s)
	e.clipStart(&bs, n, s)
	wasArmed, mark, wasHeld := st.armed, st.mark, st.held
	y0 := y
	var top float32
	cs := st
	var local strut
	if collapseTop {
		st.armed = true
	} else {
		y = e.clearTop(st, above, y, floor, cleared)
		top = y
		y += s.Border[style.Top] + s.Pad[style.Top]
		cs = &local
		local.absorb = cleared && e.collapsesTop(n, s)
	}
	cx0 := x + s.Border[style.Left] + s.Pad[style.Left]
	var lg legendBox
	if e.doc.IsHTML(n, dom.TagFieldset) {
		lg = e.layLegend(n, cx0, bw-hExtra(s), top)
		y = top + max(lg.h, s.Border[style.Top]) + s.Pad[style.Top]
	}
	cbh := e.cbh
	e.cbh = e.specHeight(s)
	definite := e.cbh
	byRatio := false
	if r, border := e.ratio(s); r > 0 && definite == style.Auto {
		definite, byRatio = clampHeight(s, e.sized(s, style.SlotHeight, ratioHeight(s, r, border, bw-hExtra(s)))), true
		// A flex container's content floors the ratio's height before
		// its items are sized, unless it clips or sets min-height.
		if s.Flags&style.FlexBox == 0 || e.ratioFloor(s, definite, posInf) == definite {
			e.cbh = definite
		} else {
			e.ratioMain, e.hasRatioMain = definite, true
		}
	}
	if e.colRec && !collapseTop {
		if d := e.colBreakShift(); d != 0 {
			top, y = top+d, y+d
		}
		e.colPend = min(e.colPend, top)
	}
	var mc multicol
	rows := -1
	var end float32
	btn := e.buttonMark()
	if e.isMulticol(n, s) {
		mc = e.columnsOf(s, bw-hExtra(s))
		end, rows = e.columns(n, s, mc, cx0, y, definite, cs)
	} else {
		end = e.flow(n, cx0, bw-hExtra(s), y, cs)
	}
	e.cbh = cbh
	collapseBottom := !bfc && s.Border[style.Bottom] == 0 && s.Pad[style.Bottom] == 0 &&
		s.Height == style.Auto && s.MinHeight == 0 && !byRatio && !e.hasSizeFn(s, style.SlotHeight)
	if !collapseBottom || cs.held && (cs != st || !wasHeld) {
		end = e.resolve(cs, end)
	} else if !st.armed || !collapseTop {
		e.flushWaiting(end + cs.sum())
	}
	if bfc {
		end = max(end, e.floatBottom())
	}
	empty := false
	if collapseTop {
		if st.armed {
			empty = true
			top = y0 + st.sum()
			st.armed = wasArmed
		} else {
			top = st.mark
			if !wasArmed {
				st.mark = mark // an ancestor may still read the mark it waited for
			}
		}
	}
	contentTop := top + s.Border[style.Top] + s.Pad[style.Top]
	if lg.h > 0 {
		contentTop = top + max(lg.h, s.Border[style.Top]) + s.Pad[style.Top]
	}
	h := max(end-contentTop, 0)
	if ch, ok := e.containedSize(n, 1); ok {
		h = ch
	}
	content := h
	switch {
	case byRatio:
		h = e.ratioFloor(s, definite, h)
	case definite != style.Auto:
		h = definite
	default:
		h = e.sized(s, style.SlotHeight, h)
	}
	h = e.minContentHeight(s, fitHeight(s, clampHeight(s, h), content), content, byRatio)
	if d := e.centerButton(n, s, btn, content, h); d > 0 {
		end += d
	}
	bottom := contentTop + h + s.Pad[style.Bottom] + s.Border[style.Bottom]
	if e.colRec && h > content && s.Float == style.FloatNone && !e.outOfFlow(s) {
		bottom = e.colSlack(p0, contentTop, contentTop+h, bottom)
	}
	if end > contentTop+h && e.xformRec == 0 {
		// Content taller than the box overflows it, and the page grows.
		y0 := snap(contentTop)
		e.list.add(cmdExtent, snap(x), y0, max(snap(x+bw)-snap(x), 1), snap(end)-y0, 0, 0)
	}
	bs.extent = max(end-contentTop, 0)
	e.contentEnd(&bs, s, x+s.Border[style.Left], top+s.Border[style.Top],
		bw-s.Border[style.Left]-s.Border[style.Right], bottom-top-s.Border[style.Top]-s.Border[style.Bottom])
	if lg.h > 0 {
		e.fieldsetBorder(s, bg, x, top, bw, bottom-top, lg)
	} else if !e.colSlices(s, bg, x, top, bw, bottom) {
		e.decoN = n
		e.decorate(s, bg, x+e.colBoxShift(top, bottom), top, bw, bottom-top)
		e.decoN = 0
	}
	if rows >= 0 {
		e.columnRules(s, bg, mc, rows, cx0)
	}
	if n == e.root {
		e.rootBox = [4]int32{snap(x), snap(top), snap(x + bw), snap(bottom)}
	}
	if s.Ext != 0 && e.xformRec == 0 && !bs.proj && wholeMove(e.mem, s.X(e.mem), bs.bw, bs.bh) {
		if _, ty := s.X(e.mem).Offset(e.mem, bs.bw, bs.bh); ty > 0 {
			// Moved down, the box reaches lower, as far as leave moves
			// this along.
			e.list.add(cmdExtent, snap(x), snap(top), max(snap(x+bw)-snap(x), 1), snap(bottom)-snap(top), 0, 0)
		}
	}
	e.leave(&bs, s)
	if e.inlineBase && s.Flags&style.FlexBox == 0 && scrolls(s) {
		// A scroll container gives an inline-block its bottom margin
		// edge as its baseline, not its last line's.
		e.base, e.hasBase = bottom+s.Margin[style.Bottom], true
	}
	if collapseBottom {
		if cs != st {
			st.pos, st.neg = cs.pos, cs.neg
			if cs.absorb {
				st.pos, st.neg = 0, 0
			}
		}
	} else {
		st.pos, st.neg = 0, 0
	}
	st.add(s.Margin[style.Bottom])
	if cleared && bottom == top && collapseBottom {
		st.add(s.Margin[style.Top])
		st.held, st.credit = true, s.Margin[style.Top]
	}
	if empty {
		return y0
	}
	return bottom
}

// listCounter numbers the list items among n's children.
type listCounter struct {
	v, step int
}

func (e *engine) listCounter(n dom.Ref) listCounter {
	d := e.doc
	c := listCounter{v: 0, step: 1}
	if !e.isElement(n) || !d.IsHTML(n, dom.TagOl) {
		return c
	}
	if _, ok := d.Attr(n, "reversed"); ok {
		c.step = -1
		count := 0
		for k := d.FirstChild(n); k != 0; k = d.Next(k) {
			if e.isElement(k) && e.styleOf(k).Display == style.DisplayListItem {
				count++
			}
		}
		c.v = count + 1
	}
	if v, ok := d.Attr(n, "start"); ok {
		if s, ok := parseInt(v); ok {
			c.v = s - c.step
		}
	}
	return c
}

// ordinal is the number of list item n among its parent's children.
func (e *engine) ordinal(n dom.Ref) int {
	d := e.doc
	p := d.Parent(n)
	c := e.listCounter(p)
	v := 0
	for k := d.FirstChild(p); k != 0; k = d.Next(k) {
		if e.isElement(k) && e.styleOf(k).Display == style.DisplayListItem {
			v = c.next(d, k)
		}
		if k == n {
			break
		}
	}
	return v
}

func (c *listCounter) next(d *dom.Document, li dom.Ref) int {
	c.v += c.step
	if d.IsHTML(li, dom.TagLi) {
		if v, ok := d.Attr(li, "value"); ok {
			if s, ok := parseInt(v); ok {
				c.v = s
			}
		}
	}
	return c.v
}

// parseInt is the standard's rules for parsing integers.
func parseInt(v []byte) (int, bool) {
	i := 0
	for i < len(v) && (v[i] == ' ' || v[i] == '\t' || v[i] == '\n' || v[i] == '\r' || v[i] == '\f') {
		i++
	}
	neg := false
	if i < len(v) && (v[i] == '-' || v[i] == '+') {
		neg = v[i] == '-'
		i++
	}
	start, n := i, 0
	for i < len(v) && v[i] >= '0' && v[i] <= '9' {
		n = min(n*10+int(v[i]-'0'), 1<<30)
		i++
	}
	if i == start {
		return 0, false
	}
	if neg {
		n = -n
	}
	return n, true
}

// viewportElements are the root element and, when the root's overflow is
// visible, body: the elements whose overflow applies to the viewport.
func (e *engine) viewportElements() (root, body dom.Ref) {
	d := e.doc
	for html := d.FirstChild(d.Root); html != 0; html = d.Next(html) {
		// The elements in one of display: none have no style.
		if !d.IsHTML(html, dom.TagHTML) || e.styleOf(html).Display == style.DisplayNone {
			continue
		}
		if e.styleOf(html).Overflow != 0 {
			return html, 0
		}
		for b := d.FirstChild(html); b != 0; b = d.Next(b) {
			if d.IsHTML(b, dom.TagBody) {
				return html, b
			}
		}
		return html, 0
	}
	return 0, 0
}

// viewportGutters is the room the viewport's scroll bars take: the width
// of its vertical one and the height of its horizontal one.
func (e *engine) viewportGutters() (gx, gy float32) {
	n := e.viewportScroller
	if e.viewportBody != 0 {
		n = e.viewportBody
	}
	e.list.BarWidth = style.ScrollbarWidth
	e.list.DarkBars = e.root != 0 && e.styleOf(e.root).Scheme == style.SchemeDark
	e.list.BarColors = BarColors{}
	if e.root != 0 {
		e.list.BarColors = e.barColorsOf(e.styleOf(e.root))
	}
	if n == 0 {
		return 0, 0
	}
	s := e.styleOf(n)
	e.list.OverflowX, e.list.OverflowY = s.OverflowX(), s.OverflowY()
	// The root's scrollbar-width sets them, not body's.
	bw := e.styleOf(e.viewportScroller).BarWidth()
	e.list.BarWidth = int32(bw)
	if y := s.OverflowY(); y == style.OverflowScroll ||
		e.res != nil && e.res.Scrolled && e.res.Bar && (y == style.OverflowAuto || y == style.OverflowVisible) {
		gx = bw
	}
	if x := s.OverflowX(); x == style.OverflowScroll ||
		e.res != nil && e.res.Scrolled && e.res.HBar && (x == style.OverflowAuto || x == style.OverflowVisible) {
		gy = bw
	}
	return gx, gy
}

// canvasBackground is the canvas color and the element whose background
// the canvas takes: the root element's, or body's when the root has none.
// That element then doesn't paint it again. root is the root element.
func (e *engine) canvasBackground() (color uint32, from, root dom.Ref) {
	d := e.doc
	has := func(s *style.Style) bool { return s.Background>>24 != 0 || s.BgImage != 0 }
	for html := d.FirstChild(d.Root); html != 0; html = d.Next(html) {
		if !d.IsHTML(html, dom.TagHTML) || e.styleOf(html).Display == style.DisplayNone {
			continue
		}
		base := uint32(0xffffffff)
		dark := e.styleOf(html).Scheme == style.SchemeDark
		if dark {
			base = 0xff121212
		}
		if e.res != nil && (e.res.Transparent || e.res.Frame != FramePage && dark == (e.res.Frame == FrameDark)) {
			base = 0
		}
		e.canvasBase = base
		if s := e.styleOf(html); has(s) {
			return blendOver(s.Background, base), html, html
		}
		for b := d.FirstChild(html); b != 0; b = d.Next(b) {
			if d.IsHTML(b, dom.TagBody) && e.styleOf(b).Display != style.DisplayNone {
				if s := e.styleOf(b); has(s) {
					return blendOver(s.Background, base), b, html
				}
			}
		}
		return base, 0, html
	}
	return 0xffffffff, 0, 0
}

// canvasImages draws the canvas element's background images over the w×h
// canvas, positioned against the root element's box, after reserved
// command bg.
func (e *engine) canvasImages(bg int, w, h int32) {
	s := e.styleOf(e.canvas)
	b := e.rootBox
	if b == ([4]int32{}) {
		b = [4]int32{0, 0, w, h}
	}
	var r [4][2]float32
	x := s.X(e.mem)
	origin, _, _ := e.bgAreas(x.BgFlags, e.styleOf(e.root), b, &r)
	key := e.list.key
	e.list.setKey(phaseBg)
	lo := e.list.borders()
	l := x.Bg(s.BgImage)
	// ViewPainter::PaintRootElementGroup blends the root's layers onto
	// the canvas, in a layer of their own over the base color unless the
	// root's color is opaque.
	iso := -1
	if x.BgBlendN != 0 && !e.dry {
		e.bgBlend = x
		e.borderDepth = max(e.borderDepth, 1)
		if s.Background>>24 != 255 && e.canvasBase>>24 != 0 {
			e.list.Background = e.canvasBase
			iso = e.list.add(CmdLayer, 0, 0, w, h, 255<<24|LayerClipBounds, 0)
			if s.Background>>24 != 0 {
				e.list.add(CmdRect, 0, 0, w, h, s.Background, 0)
			}
			e.borderDepth = max(e.borderDepth, 2)
		}
	}
	e.bgLayers(&l, origin, [4]int32{0, 0, w, h}, [4]int32{0, 0, w, h}, &r, false, allLayers)
	e.bgBlend = nil
	if iso >= 0 {
		e.list.add(CmdLayerEnd, 0, 0, w, h, 255<<24, 0)
	}
	e.list.after(bg, lo)
	e.list.setKey(key)
}

// blendOver composites straight-alpha color c over opaque color under,
// or over nothing, which leaves it as it is.
func blendOver(c, under uint32) uint32 {
	if under == 0 {
		return c
	}
	a := c >> 24
	out := uint32(0xff000000)
	for k := 0; k < 24; k += 8 {
		v := (((c>>k)&0xff)*a + ((under>>k)&0xff)*(255-a) + 127) / 255
		out |= v << k
	}
	return out
}

// buttonMark is where a button's content starts: the next command and
// the baselines set before it.
type buttonMark struct {
	c0                int
	base, first       float32
	hasBase, hasFirst bool
}

func (e *engine) buttonMark() buttonMark {
	return buttonMark{e.list.Cmds.Len(), e.base, e.firstBase, e.hasBase, e.hasFirst}
}

// centerButton moves the content of button n laid out since m, content
// high, and the baselines it set, down to the middle of its content box,
// h high, if it fits, as Chrome centers a button's content. It returns
// how far it moved it.
func (e *engine) centerButton(n dom.Ref, s *style.Style, m buttonMark, content, h float32) float32 {
	if h <= content || s.Flags&style.FlexBox != 0 || !e.doc.IsHTML(n, dom.TagButton) {
		return 0
	}
	d := (h - content) / 2
	e.shiftY(m.c0, e.list.Cmds.Len(), d)
	if e.hasBase && (!m.hasBase || e.base != m.base) {
		e.base += d
	}
	if e.hasFirst && (!m.hasFirst || e.firstBase != m.first) {
		e.firstBase += d
	}
	return d
}
