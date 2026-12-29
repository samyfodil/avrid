// Package layout turns a styled document into a display list: positioned
// rectangles, glyphs and images, stored as fixed records in the page's frame
// arena in tree order, and the runs of them to paint in paint order.
package layout

import (
	"math"
	"unsafe"

	"github.com/samyfodil/avrid/dom"
	kernels "github.com/samyfodil/avrid/kern"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/style"
)

type CmdKind uint32

const (
	CmdRect CmdKind = iota + 1
	CmdGlyph
	CmdImage
	// CmdLayer starts a group painted into a transparent layer; the matching
	// CmdLayerEnd composites it with opacity Color>>24. Both carry the
	// layer's bounds, and both the LayerMask in Mask of a layer clipped to
	// a rounded rectangle; a CmdLayerEnd with Color&LayerSaved has its
	// LayerOps there instead.
	CmdLayer
	CmdLayerEnd
	// CmdShape fills a rounded rectangle, or a ring between two, antialiased:
	// Mask is its Shape record, in page memory.
	CmdShape
	// CmdShadow is a box-shadow in Color, blurred: Mask is its BoxShadow
	// record, in page memory.
	CmdShadow
	// CmdMask is Color through an 8-bit coverage mask in page memory, its
	// stride W, like a glyph's.
	CmdMask
	// CmdMaskFill paints a gradient through a coverage mask: Mask is its
	// MaskFill record, in page memory.
	CmdMaskFill
	// CmdXform draws a transformed group's layer: Mask is its Xform
	// record, in page memory; its box bounds the transformed layer.
	CmdXform
	// CmdBackdrop filters what is painted under its box before it, and
	// draws that through the box's rounded corners at opacity Color>>24:
	// Mask is its Backdrop record, in page memory.
	CmdBackdrop
	// CmdGlyphLCD is an LCD glyph from the font cache (see font.LCD):
	// Color through its LCD coverage on an opaque layer, through its
	// grayscale coverage, W-2 wide from X+1, in any other.
	CmdGlyphLCD
	// CmdGlyphLCDMask is CmdGlyphLCD with its mask in page memory.
	CmdGlyphLCDMask
	// CmdGlyphGray and CmdGlyphGrayMask are CmdGlyphLCD and
	// CmdGlyphLCDMask drawn through their grayscale coverage on any layer.
	CmdGlyphGray
	CmdGlyphGrayMask
	// CmdGlyphColor is a color glyph from the font cache (see
	// font.Glyph): its premultiplied pixels at the opacity Color>>24.
	CmdGlyphColor
	// CmdMaskTwo is CmdMask with, after its mask, a byte for each of its
	// pixels, 1 where Skia's blitAntiH2 drew it, which blends otherwise.
	CmdMaskTwo
	// CmdMaskPipe is CmdMask blended as Skia's raster pipeline blends it,
	// in one rounding, as Chrome draws into the tile of an image it repeats.
	CmdMaskPipe
	// CmdImageXf draws an image under a transform, sampled through it:
	// Mask is its ImageXf record, in page memory.
	CmdImageXf

	// Layout-only records kept in the command stream so that moving a range
	// of commands moves them too. They draw nothing.
	cmdClip // an overflow clip: its rectangle, Color the enclosing clip
	cmdMark // a static position: X, Y plus the float32 bits in Color and Mask
	cmdMask // a rounded overflow clip or a clip-path: its box, Mask its LayerMask
	// cmdXform is a box with a transform other than a translation: its
	// border box, and Mask its Xform record. Ordering makes it a CmdXform.
	cmdXform
	// cmdBackdrop is a box with a backdrop-filter: its border box, and
	// Mask its Backdrop record. Ordering adds the CmdBackdrop for it.
	cmdBackdrop
	// cmdExtent is content reaching below its box, which the page's height
	// takes in as far as the clips around it show it.
	cmdExtent
	// CmdBox is an element's border box, or a word's box, where it paints
	// its background or its text: Mask is the element or the text node,
	// Color the index in List.Boxes of its unsnapped geometry << 2, plus
	// BoxNoHit if it does not take the mouse and BoxGenerated if it is a
	// generated box's or its text's. Only a layout with Resources.Boxes
	// adds them.
	CmdBox
)

// A Word is what the CmdBox of a word or a space of a text node holds:
// the node's bytes [Off, Off+N), Off -1 if it shows bytes of its own, as
// a transformed text does; the style it is drawn in, and for a word the
// spaces ctx it is shaped with and its bidirectional level; and its line,
// Line counting the lines laid out from 1, whose box reaches from Top to
// Bottom px below the word's box's top. A space is drawn as one, however
// many bytes it collapses. The empty box of a <br> that ends a line holds
// a Word too, of kind WordBreak with no bytes, and the box of an atomic
// inline one of kind WordAtom, one byte long, whose start is before it and
// end after it. Style is 0 for any other box.
type Word struct {
	Off         int32
	N           uint32
	Style       pagemem.Ref
	Line        uint32
	Top, Bottom float32
	Ctx, Level  uint8
	Kind        WordKind
}

// WordKind is what a Word is of: text, a space, a <br> or an atomic inline.
type WordKind uint8

const (
	WordText WordKind = iota
	WordSpace
	WordBreak
	WordAtom
)

// Box is CmdBox record c's box, unsnapped: x, y, width and height, px.
func (l *List) Box(c *Cmd) [4]float32 {
	x, y, w, h := float32(c.X), float32(c.Y), float32(c.W), float32(c.H)
	g := l.Boxes.At(int(c.Color >> 2))
	if math.Abs(float64(g[2]-w)) > 1 || math.Abs(float64(g[3]-h)) > 1 {
		return [4]float32{x, y, w, h}
	}
	return [4]float32{x + g[0], y + g[1], g[2], g[3]}
}

// CmdBox flags: BoxNoHit marks a box with visibility: hidden or
// pointer-events: none, BoxGenerated one of a ::before, ::after or
// ::marker, or its text, whose Mask is the element it is generated for.
const (
	BoxNoHit = 1 << iota
	BoxGenerated
)

// Cmd is one display command, a 32-byte record in page memory. A glyph's
// Mask is in the font cache's memory, its stride W; an image's is an Image
// record in page memory, scaled to W×H. Clip, if not 0, is 1 + the index in
// List.Clips of the rectangle the command is clipped to.
type Cmd struct {
	Kind       CmdKind
	X, Y, W, H int32
	Color      uint32
	Mask       pagemem.Ref
	Clip       uint32
}

// LayerSaved, in a CmdLayerEnd's Color, says Chrome may save the layer:
// it draws more than the one draw Chrome would fold its opacity into. A
// CmdLayer with it has its CmdLayerEnd right after it in Cmds.
const LayerSaved = 1

// LayerComposited, in a CmdLayerEnd's Color, says the layer is one Chrome
// composites, drawing it onto what is under it with its opacity as Skia
// blends an image with an alpha, after the layer is drawn whole.
const LayerComposited = 2

// LayerScaled, in a CmdLayerEnd's Color with LayerComposited, says the
// layer's one image is a bitmap drawn at another size, which Skia's
// bitmap shader filters before it scales it by the layer's opacity.
const LayerScaled = 8

// LayerSurface, in a CmdLayerEnd's Color with LayerComposited, says
// Chrome's compositor draws the layer, a box's it composites, onto what
// is under it as it draws a surface of more than one layer, with the
// opacity in its alpha (see kern.RestoreSurface).
const LayerSurface = 32

// LayerInit, in a CmdLayer's and its CmdLayerEnd's Color with
// LayerSaved, says Chrome starts the layer, in a tile it saves it in, as
// a copy of what is under it there, keeping text in it LCD antialiased.
const LayerInit = 16

// LayerBleed, in a CmdLayer's and its CmdLayerEnd's Color, with the
// LayerMask in both Masks, says the layer is one Blink opens inside an
// antialiased clip: the one it paints a rounded box's background and
// borders in when its borders do not hide the background's edge, or the
// outermost of a rounded border's opacity groups. It starts empty, what
// is drawn in it is not clipped, and at its end it is blended with its
// opacity through the mask as Skia restores a layer through such a clip.
const LayerBleed = 64

// LayerFold, in a CmdLayer's and its CmdLayerEnd's Color, says the layer
// draws only a gradient, a color through a mask or an image through a
// matrix, which Chrome draws with the layer's opacity rather than in a
// layer: paint draws it so, ignoring the layer, a gradient with the alpha
// in Folds and the others with the alpha folded into them.
const LayerFold = 4

// LayerBlend, in a CmdLayer's and its CmdLayerEnd's Color, says Skia
// saves the layer in every tile, and restores it with its opacity in a
// blend mode, a kern one, in the CmdLayerEnd's bits 8 to 12
// (LayerBlendMode): 0 for source over. The CmdLayerEnd is right after
// the CmdLayer in Cmds, and holds the layer's bounds; the CmdLayer's are
// those Blink gives the layer, from whose corner Skia dithers in it.
const LayerBlend = 128

// LayerHighp, in a CmdLayerEnd's Color with LayerBlend, says the layer is
// blended in Skia's highp pipeline whatever its mode, as Skia draws an
// image with a blend mode.
const LayerHighp = 1 << 13

// LayerClipBounds, in a CmdLayer's Color, says Blink gives the layer no
// bounds: Skia gives it the clip's, saving it where the layer around it
// is saved, and dithers in it from that layer's corner.
const LayerClipBounds = 1 << 14

// LayerBlendMode is the blend mode of CmdLayerEnd c with LayerBlend.
func LayerBlendMode(c *Cmd) uint8 { return uint8(c.Color >> 8 & 0x1f) }

// LayerOps, at a CmdLayerEnd's Mask with Color&LayerSaved, is a uint32 n
// then n rectangles, x0, y0, x1, y1 from the layer's corner: where each of
// the layer's draws is. Chrome culls them to each tile's rectangle grown
// by a pixel, and saves and restores the layer in a tile two of them
// reach, but draws one alone with the layer's opacity.
func LayerOpRects(mem *pagemem.Memory, ref pagemem.Ref) [][4]int32 {
	n := *(*uint32)(mem.Ptr(ref))
	return unsafe.Slice((*[4]int32)(mem.Ptr(ref+4)), n)
}

// Draws reports whether c puts pixels on the canvas: the runs in
// List.Order also hold records that do not.
func (c *Cmd) Draws() bool {
	if c.W <= 0 || c.H <= 0 {
		return false
	}
	switch c.Kind {
	case CmdRect:
		return c.Color>>24 != 0
	case CmdGlyph, CmdGlyphLCD, CmdGlyphLCDMask, CmdGlyphGray, CmdGlyphGrayMask, CmdGlyphColor, CmdImage, CmdLayer, CmdLayerEnd, CmdShape, CmdShadow, CmdMask, CmdMaskTwo, CmdMaskPipe, CmdMaskFill, CmdXform, CmdBackdrop, CmdImageXf:
		return true
	}
	return false
}

// Shape is a CmdShape's geometry, relative to the command's box: corner
// radii R (top left, top right, bottom right, bottom left; horizontal, then
// vertical), scaled so adjacent corners don't overlap. With Hole set, the
// box inset by In (top, right, bottom, left) with corner radii HR is left
// out. If Sides is not 0, only the pixels nearer (relative to In) to a side
// in it than to the others are drawn: bit i is side i. Fill, if not 0, is
// the Gradient record (or with FillImage, the Image record) the shape is
// painted with instead of a color, in tiles at Tile (origin relative to the
// command's box, then size), over the part Lim (x0, y0, x1, y1 relative to
// the box). An image is sampled with Skia's tile modes Rep: bit 0 repeats
// it horizontally, bit 1 vertically, and otherwise its edge pixels
// extend; with RepFloat, it is a picture shader's tile, at Img, scaled by
// Scale, its tile modes those bits.
// If it repeats, Img is its unsnapped tile (origin relative to the box,
// then size), which it is scaled by Scale to; otherwise its part Src (x,
// y, w, h) is mapped onto Img.
type Shape struct {
	R, HR     [4][2]float32
	In        [4]int32
	Hole      uint32
	Sides     uint32
	Fill      pagemem.Ref
	FillImage uint32
	Tile      [4]int32
	Lim       [4]int32
	Img       [4]float32
	Src       [4]float32
	Scale     [2]float32
	Rep       uint32
	// Base, if not 0, is the image Fill is a smaller level of, the one cc
	// decodes for the scale it is drawn at untransformed, and BaseFit the
	// Scale (tiles) or Src (otherwise) it is drawn with.
	Base    pagemem.Ref
	BaseFit [4]float32
	// Grad, if not 0, is the gradient a picture shader's tile Fill was
	// drawn from: its part GradSrc (x, y, w, h), with GradFit's scale
	// (x, y) and spacing (x, y), its tile at Img.
	Grad             pagemem.Ref
	GradSrc, GradFit [4]float32
	// Repeated says Blink draws a gradient's tile into an image of its
	// own and repeats it, as it does unless one tile covers the area the
	// background is drawn in.
	Repeated uint32
	// Tiles is the coverage, as Skia fills the shape's path, of the boxes
	// at its corners, TW[i]×TH[i] for corner i, one after another;
	// elsewhere the shape covers whole pixels. It is zero when the shape
	// was too big for them.
	Tiles  pagemem.Ref
	TW, TH [4]int32
	// Two, laid out as Tiles, is 1 where blitAntiH2 alone covered a
	// pixel, which Skia's legacy blitters blend apart from the others.
	Two pagemem.Ref
	// Starts, where Blink fills a rounded box with an image's shader,
	// marks the first pixel of each run Skia's legacy blitter shades on
	// the box's top SB[0] and bottom SB[1] rows, which its corners round,
	// SW pixels wide (see scan.Filler.Starts).
	Starts pagemem.Ref
	SB     [2]int32
	SW     int32
	// Shader says Blink fills the shape with a shader of its whole image,
	// which samples the image's pixels outside Src too, and which cc
	// decodes whole.
	Shader bool
	// Clip says Blink draws the image through the shape as an
	// antialiased clip, whose rows Skia keeps as runs of at most 255
	// pixels from its left, and its legacy blitter shades each apart.
	Clip bool
	// Bleed is how far in from the box's sides (top, right, bottom, left)
	// the shape is drawn, the rounded rectangle its corner tiles fill
	// inset alike, as Blink keeps a background from bleeding through the
	// edge of a border.
	Bleed [4]float32
	// AARect, if its right side is past its left, is a rectangle from the
	// box's origin (x0, y0, x1, y1) the shape is drawn in, its pixels
	// covered as Skia fills a rectangle antialiased.
	AARect [4]float32
	// Square says the ring's outer edge is its box's, its corners filled
	// outside the hole alone: Blink fills outside the inner rounded
	// rectangle in a layer its clip cuts to the outer one.
	Square bool
	tiled  tileOrigin
	stroke int32 // the engine's shapeStroke when Tiles were filled
	// layer, if not empty, is the layer Skia saves that the shape is
	// drawn in, x0, y0, x1, y1 from the box's origin, from whose corner
	// it fills the shape's tiles.
	layer [4]int32
	// cut, if cutOK, is the clip Skia chops the shape's path to, x0, y0,
	// x1, y1 from the box's origin, but for the canvas's edges (see
	// deviceClip); edge, if edgeOK, is that cut to the page's edges too.
	// A layer's edges are cut to as its tiles are filled.
	cut, edge     [4]int32
	cutOK, edgeOK bool
}

// Nearest reports whether (x, y) is nearer one of sh.Sides than the other
// sides of the box x0, y0, x1, y1, distances measured in each side's
// border width.
func (sh *Shape) Nearest(x0, y0, x1, y1, x, y float32) bool {
	d := [4]float32{y - y0, x1 - x, y1 - y, x - x0}
	best, side := float32(math.MaxFloat32), 0
	for i, v := range d {
		if sh.In[i] > 0 {
			if v /= float32(sh.In[i]); v < best {
				best, side = v, i
			}
		}
	}
	return sh.Sides&(1<<side) != 0
}

// tileOrigin is where on the canvas a command was when its corner tiles
// were filled, which decides where Chrome's raster tiles cut them, or
// plain if they were filled whole.
type tileOrigin struct {
	x, y  int32
	plain bool
}

// BoxShadow is a CmdShadow's geometry, relative to the command's box: the
// shadow's rounded rectangle, x0, y0, x1, y1 and radii R, and the box it
// is cut to, Clip and CR. An outer shadow paints outside the clip box, an
// inset one inside it and outside the shadow's rectangle. Sigma is the
// blur's standard deviation.
//
// Mask, if not 0, is the shadow's coverage as Skia blurs a rounded one, MW
// by MH, laid over the box MBox: as is if CX is -1, else as a nine-patch
// that repeats column CX and row CY to fill MBox. Tiles, if not 0, is the
// clip's coverage as Skia builds an antialiased clip, in the boxes its
// rounded corners span, as Shape's Tiles. BTiles, likewise, is the
// unblurred shadow's coverage as Skia fills its path.
type BoxShadow struct {
	Box    [4]float32
	R      [4][2]float32
	Clip   [4]float32
	CR     [4][2]float32
	Sigma  float32
	Inset  uint32
	Mask   pagemem.Ref
	MW, MH int32
	MBox   [4]int32
	CX, CY int32
	Tiles  pagemem.Ref
	TW, TH [4]int32
	BTiles pagemem.Ref
	BW, BH [4]int32
	Outer  [4]float32 // a sharp inset shadow's rectangle around Box
	tiled  tileOrigin
}

// LayerMask is the rounded rectangle a CmdLayerEnd composites its layer
// through, in canvas pixels: x0, y0, x1, y1 and the corner radii. Tiles,
// if not 0, is its coverage as Skia builds an antialiased clip, in the
// boxes its rounded corners span, as Shape's Tiles. Cov, if not 0, is its
// coverage instead, drawn under a transform: a byte for each pixel of
// CovRect (x0, y0, x1, y1), drawn under a transform or for a clip-path
// shape, whose ClipShape is Shape.
type LayerMask struct {
	Box     [4]float32
	R       [4][2]float32
	Tiles   pagemem.Ref
	TW, TH  [4]int32
	Cov     pagemem.Ref
	CovRect [4]int32
	Shape   pagemem.Ref
	tiled   tileOrigin
}

// move moves lm by dx, dy, as its layer's commands move.
func (lm *LayerMask) move(dx, dy int32) {
	fx, fy := float32(dx), float32(dy)
	lm.Box = [4]float32{lm.Box[0] + fx, lm.Box[1] + fy, lm.Box[2] + fx, lm.Box[3] + fy}
	lm.CovRect = [4]int32{lm.CovRect[0] + dx, lm.CovRect[1] + dy, lm.CovRect[2] + dx, lm.CovRect[3] + dy}
}

// Backdrop is a CmdBackdrop's corner radii, relative to its box, and its
// filter list.
type Backdrop struct {
	R      [4][2]float32
	Filter pagemem.Ref
}

// BackdropAt is the CmdBackdrop run k of Order is, if it is one.
func (l *List) BackdropAt(k int32) *Cmd {
	if r := l.Order.At(int(k)); r.Hi == r.Lo+1 && l.Cmds.At(int(r.Lo)).Kind == CmdBackdrop {
		return l.Cmds.At(int(r.Lo))
	}
	return nil
}

// ComposedFilters reports whether a compositor filters a backdrop with
// filter list ref, as compose.Backdrop does: color functions and at most
// one blur Skia blurs with its GaussPass.
func ComposedFilters(mem *pagemem.Memory, ref pagemem.Ref) bool {
	blurs := 0
	for _, op := range style.Filters(mem, ref) {
		switch {
		case op.Kind == style.FilterBlur:
			d := kernels.BlurBox(op.A)
			if d >= kernels.GaussMax || d >= 2 && blurs > 0 {
				return false
			}
			if d >= 2 {
				blurs++
			}
		case op.Kind < style.FilterBrightness || op.Kind > style.FilterSepia:
			return false
		}
	}
	return true
}

// MaxStops bounds the stops of a Gradient's stage: up to 64 color stops,
// one Skia adds at each end, and a constant color past each end.
const MaxStops = 68

// Gradient is a gradient fill in page memory for one tile size. At a
// pixel center (u, v) measured from its tile's top left, the position t
// along the gradient is P[0]*u + P[1]*v + P[2] for a linear one, and
// |((u-P[0])/P[2], (v-P[1])/P[3])| for a radial one; (t-T0)*K is the t
// of Skia's raster pipeline gradient stage, clamped or, if Repeat,
// wrapped, which gives the color.
type Gradient struct {
	Radial uint32
	Repeat uint32
	P      [4]float32
	T0, K  float32
	Opaque uint32
	// Lum is the color, RGB with red in the low byte, whose luminance
	// Skia corrects LCD text painted with the gradient for: the mean of
	// its stops' colors.
	Lum uint32
	// Stage is the stage Skia evaluates: StageTwo the two colors of
	// evenly_spaced_2_stop_gradient, StageEven N evenly spaced stops,
	// StageAny N stops from Ts. Stop i's color at t is F[i]*t + B[i], RGBA
	// premultiplied unless Unpremul, as Skia interpolates an SVG gradient.
	Stage, N, Unpremul uint32
	Ts                 [MaxStops]float32
	F, B               [MaxStops][4]float32
	// Space, if not 0, is the style.Space the stage's colors are in, which
	// Skia takes them to sRGB from per pixel.
	Space uint32
	// Skia, if not 0, says P holds what Skia maps pixels by: SkiaLinear
	// the x row of the matrix to a linear gradient's unit line, SkiaRadial
	// a radial one's center, inverse radius and vertical scale, SkiaConic a
	// conic one's center and the degrees Blink rotates Skia's sweep by.
	Skia uint32
	// Sweep is a SkiaConic gradient's t bias and scale, from the angles
	// Blink spreads its stops over, or 0 and 1.
	Sweep [2]float32
	// Off is the fraction of a pixel a transform that only moves the
	// gradient moves its tile's origin by, past the whole pixels given.
	Off [2]float32
	// Piece, if its scale is not 0, is the matrix (x scale, y scale, x
	// move, y move) Blink draws a gradient's image Skia maps with, as a
	// border image's piece, from the image to the canvas, its tile's origin
	// the canvas's.
	Piece [4]float32
	// Flat, if not 0, says g is one color, drawn undithered, as Skia fills
	// a radial gradient Blink gives no radius: FlatBytes that its lowp
	// pipeline draws, FlatColor, premultiplied and rounded to bytes, and
	// FlatFloats one outside [0, alpha] it draws in floats.
	Flat, FlatColor uint32
	// Xf, if not all 0, is the transform (x scale, x skew, x move, y skew,
	// y scale, y move) of the canvas Skia draws g with, to which the
	// canvas's move is prepended and the move to g's tile's origin, Off,
	// appended, as SkM44 composes them.
	Xf kernels.SkMatrix
	// Blend, if not 0, is the kern blend mode Skia draws g with onto what
	// is under it, in floats, then lerped by the coverage, as Blink draws
	// a background layer with a background-blend-mode.
	Blend uint32
}

// Kernel reports whether kern.GradientRow draws g.
func (g *Gradient) Kernel() bool {
	return (g.Space == 0 || g.Space == uint32(style.SpaceOklab)) && (g.Stage == StageTwo || g.N <= kernels.MaxGradStops)
}

const (
	SkiaLinear = 1 + iota
	SkiaRadial
	SkiaConic
)

// SkiaT is the t Skia's raster pipeline computes at pixel (x, y) of the
// bitmap it draws into, for g drawn with its tile's origin at (gx, gy) on
// a canvas moved by (mx, my) onto the bitmap: the matrix Skia composes
// from g's and the canvas's, in its float and double steps, applied with
// fused multiply-adds.
func (g *Gradient) SkiaT(x, y, gx, gy, mx, my int) float32 {
	px, py := float32(x)+0.5, float32(y)+0.5
	if g.Xf != (kernels.SkMatrix{}) {
		var t [1]float32
		g.xfRow(t[:], x, y, gx+mx, gy+my)
		return t[0]
	}
	switch g.Skia {
	case SkiaLinear:
		sx, kx, tx := g.linear(float32(gx+mx)+g.Off[0], float32(gy+my)+g.Off[1])
		return kernels.FMA32(px, sx, kernels.FMA32(py, kx, tx))
	case SkiaConic:
		return g.sweep(g.conic(gx, gy, mx, my).Apply(px, py))
	}
	sx, tx, sy, ty := g.radial(gx, gy, mx, my)
	u, v := kernels.FMA32(px, sx, tx), kernels.FMA32(py, sy, ty)
	return float32(math.Sqrt(float64(float32(u*u) + float32(v*v))))
}

// SkiaRow sets ts[i] to SkiaT(x+i, y, gx, gy, mx, my). It reports whether
// it set them to one value, as it does along a vertical linear gradient's
// rows.
func (g *Gradient) SkiaRow(ts []float32, x, y, gx, gy, mx, my int) bool {
	if g.Xf != (kernels.SkMatrix{}) {
		g.xfRow(ts, x, y, gx+mx, gy+my)
		return false
	}
	ox, oy := float32(gx+mx)+g.Off[0], float32(gy+my)+g.Off[1]
	py := float32(y) + 0.5
	if g.Skia == SkiaConic {
		g.polarRow(ts, x, py, g.conic(gx, gy, mx, my))
		return false
	}
	if g.Skia != SkiaLinear {
		sx, tx, sy, ty := g.radial(gx, gy, mx, my)
		v := kernels.FMA32(py, sy, ty)
		kernels.GradientTs(ts, x, sx, tx, float32(v*v), true)
		return false
	}
	sx, kx, tx := g.linear(ox, oy)
	row := kernels.FMA32(py, kx, tx)
	if sx == 0 {
		kernels.Fill(unsafe.Slice((*byte)(unsafe.Pointer(unsafe.SliceData(ts))), 4*len(ts)), math.Float32bits(row))
		return true
	}
	kernels.GradientTs(ts, x, sx, row, 0, false)
	return false
}

const (
	StageAny = iota
	StageEven
	StageTwo
)

// MaskFill is a CmdMaskFill's coverage mask, its stride the command's W,
// or, if LCD, an LCD glyph mask (see font.LCD), and the Gradient painted
// through it, measured from Org past the command's top left.
type MaskFill struct {
	Cov, Grad pagemem.Ref
	LCD       bool
	// Gray draws an LCD mask by its gray coverage on any layer, and Font
	// says a gray Cov is a glyph's, in the font cache.
	Gray, Font bool
	Org        [2]int32
}

// ImageXf is a CmdImageXf's image, Img, filling the rectangle Dst (x0,
// y0, x1, y1) under Xf, the matrix from the page to the canvas, as Skia
// fills a rectangle with an image shader: each pixel is mapped to the
// image through the inverse of Xf after Local, the shader's matrix from
// the image to Dst's space (a scale and a translation), and filtered
// bilinearly. Rep repeats the image, bit 0 across and bit 1 down, and
// with RepFloat, samples it in floats as a picture shader's tile;
// otherwise its edge pixels extend, those of its part Sub (x0, y0, x1,
// y1) if that is not empty, as Skia extracts the pixels a source
// rectangle touches. Where Xf keeps rectangles upright, Skia's legacy
// blitters fill the rectangle Xf maps Dst to, antialiased, or blit the
// image through Cov, the coverage of a rounded Dst over the command's
// box; otherwise its raster pipeline draws the image through Cov. Alpha is the paint's, the opacity cc folds into
// the image when it is a layer's one draw.
type ImageXf struct {
	Img, Cov  pagemem.Ref
	Xf, Local kernels.SkMatrix
	Dst       [4]float32
	Sub       [4]int32
	Alpha     uint8
	Rep       uint8
	// Starts says Cov is followed, laid out as it, by the marks of the
	// first pixel of each run Skia's legacy blitter shades.
	Starts bool
	// Clip says Cov is an antialiased clip Dst is drawn through, which
	// paint cuts the rectangle's coverage by where Xf keeps it upright.
	Clip bool
	// box rounded by r is the clip, x0, y0, x1, y1 before Xf.
	box [4]float32
	r   [4][2]float32
}

// rectToRect is SkMatrix::RectToRect from src to dst, each x0, y0, x1, y1.
func rectToRect(src, dst [4]float32) kernels.SkMatrix {
	sx := float32(dst[2]-dst[0]) / float32(src[2]-src[0])
	sy := float32(dst[3]-dst[1]) / float32(src[3]-src[1])
	return kernels.SkMatrix{sx, 0, dst[0] - float32(src[0]*sx), 0, sy, dst[1] - float32(src[1]*sy)}
}

// Upright reports whether Xf keeps rectangles upright.
func (x *ImageXf) Upright() bool { return x.Xf.Kind() < 3 }

// Inverse is, for a canvas whose pixels are (dx, dy) from the page's, the
// matrix Skia maps its pixels to the image by, as kernels.SkMatrix lays it out,
// and, for an upright one, the rectangle it fills on the canvas; ok is
// false if there is no matrix.
func (x *ImageXf) Inverse(dx, dy float32) (inv [6]float32, rect [4]float32, ok bool) {
	ctm := x.Xf
	ctm[2], ctm[5] = ctm[2]+dx, ctm[5]+dy
	d := &x.Dst
	m, ok := kernels.SkInvert(kernels.SkConcat(ctm, x.Local))
	if ctm.Kind() < 3 {
		rect = [4]float32{float32(ctm[0]*d[0]) + ctm[2], float32(ctm[4]*d[1]) + ctm[5], float32(ctm[0]*d[2]) + ctm[2], float32(ctm[4]*d[3]) + ctm[5]}
		if rect[0] > rect[2] {
			rect[0], rect[2] = rect[2], rect[0]
		}
		if rect[1] > rect[3] {
			rect[1], rect[3] = rect[3], rect[1]
		}
	}
	return m, rect, ok
}

// Clip is a clip rectangle, [X0, X1)×[Y0, Y1).
type Clip struct{ X0, Y0, X1, Y1 int32 }

// RepFloat is the Shape.Rep bit of an image Skia samples in its raster
// pipeline as a picture shader's tile.
const RepFloat = 4

// Image is decoded pixels in page memory: premultiplied RGBA, W×H, with one
// extra column and row repeating the last so bilinear sampling never reads
// past the edge. Stride is 4*(W+1). JPEG, if not 0, is the JPEG file it
// was decoded from, N bytes long, which cc decodes again at a smaller
// scale to draw it smaller. Mips, for an image whose pixels never change
// and outlive the layout (see Resources.Keep), lists the mip levels made of
// it so far. Ver, if not 0, names the pixels of an image drawn on, as a
// canvas's are: it changes when they do, and no other record has it.
type Image struct {
	Pix  pagemem.Ref
	W, H uint32
	JPEG pagemem.Ref
	N    uint32
	Mips pagemem.Ref
	Ver  uint32
	Kept bool
	// Unclamped is set for a bitmap with colors above their alpha, as a
	// WebGL canvas's may be: drawn, they add to what is under them, as in
	// Chrome's compositor.
	Unclamped bool
	// Video is set for a video's frame, which Chrome's compositor draws,
	// filtered by Skia's raster pipeline and never from a mipmap.
	Video bool
	// Alpha is set for a video frame with an alpha channel, which the
	// compositor blends over what is under it.
	Alpha bool
}

// Xform is a transformed group. Until ordering, M is the matrix its
// box's transforms map the border box with (points measured from its top
// left). Then the group's runs move to List.Sub[Lo:Hi], drawn into a W×H
// layer, Buf, before the canvas, inside its outermost pixels, which stay
// transparent. Inv maps canvas points to layer points, and Alpha is the
// opacity it is composited with. Level is 0 for a layer with no layers
// inside it, else one more than theirs. Filter, if not 0, is the filter
// list (see style.Filters) paint applies to the layer. Backdrop, if not
// 0, is the backdrop filter list of a box that transforms other than by
// moving: paint draws the layer when it reaches it on the canvas, starting
// with what is under it, mapped into the layer, filtered and cut to the
// border box Box (x0, y0, x1, y1 in layer pixels) with radii R. Under
// opacity that goes in a layer of its own, Under, composited first.
type Xform struct {
	// Parts are the box's transforms as Chrome keeps them, while M is
	// the matrix they make.
	Parts    style.Parts
	M, Inv   [6]float32
	Lo, Hi   uint32
	W, H     int32
	Alpha    uint32
	Buf      pagemem.Ref
	Need     uint32 // paint's: needOff if only drawn off the canvas
	Level    uint32
	Filter   pagemem.Ref
	Backdrop pagemem.Ref
	Box      [4]float32
	R        [4][2]float32
	Under    pagemem.Ref
	Pattern  pagemem.Ref // a Pattern: the layer is a pattern's tile
	// MaskBy, if not 0, is the Xform of the layer of an SVG mask the
	// layer is composited through, as Chrome draws the mask's layer into
	// it with blend mode dst-in: its pixels' luminance, or for MaskAlpha
	// their alpha, scales the layer's. A mask's own layer has MaskKind
	// MaskLuminance or MaskAlpha, and draws nothing itself.
	MaskBy   pagemem.Ref
	MaskKind uint16
	MaskOp   uint16
	// Tiled says Chrome draws the layer's content in the page's tiles,
	// as it does an SVG mask's.
	Tiled uint32
	// Org is where the layer's first pixel is in what it is drawn onto,
	// and Corner the border box's corner there.
	Org, Corner [2]int32
	// Reach is how far left of and above a pixel its filters read.
	Reach [2]int32
	// BdMask is the coverage, BdRect's size, of the border box with its
	// corners under the matrix in the canvas, for a backdrop filtered in
	// the canvas's pixels; 0 if not.
	BdMask pagemem.Ref
	BdRect [4]int32
	// BdSurf is BdRect mapped back into the box's surface, whose origin
	// is the border box's corner, and enclosed: Chrome filters the
	// backdrop in a bitmap that size, BdRect's corner at its first pixel.
	BdSurf [4]int32
	// Projective is set for a composited box: Proj, row by row, projects
	// its border box from its top left as M would map it, and PInv maps
	// the canvas back into the layer, rasterized at scale PScale. Paint
	// fills the quad the layer's corners project to, whose coverage is
	// Cov, CovRect's size, sampling the layer through PInv. M4 is the
	// box's own 4×4 matrix until the perspective it is seen in is known.
	// Hidden is set if its back faces the viewer and backface-visibility
	// hides it.
	Projective, Hidden uint32
	PScale             float32
	// PerspD and PerspO are the perspective the box is seen in from its
	// parent and its origin from the box's corner.
	PerspD float32
	PerspO [2]float32
	// Full is the 4×4 matrix, row by row, Proj is taken from, for points
	// from the border box's corner at BoxAt, BoxWH in size. Lift is set
	// if the box's parent is transformed and preserves 3D: it is drawn
	// outside the parent's layer, its matrix the parent's times its own,
	// and HideBack hides it if the product turns its back to the viewer.
	// LiftO and LiftScaled are the projectLayer arguments it was drawn
	// with.
	Full           [16]float32
	BoxAt          [2]int32
	BoxWH          [2]float32
	Lift, HideBack uint32
	LiftO          [2]float32
	LiftScaled     uint32
	M4             [16]float32
	Proj, PInv     [9]float32
	Cov            pagemem.Ref
	CovRect        [4]int32
	// Rec and End are, in a layout with CmdBox records, the stream
	// indices of the box's record and after its content.
	Rec, End uint32
}

// HitInv is the matrix, row by row, that maps the space the box is drawn
// in (its parent's, or for a box lifted into the 3D space of its parent,
// the parent's) to its layout space, where its CmdBox records are.
func (xf *Xform) HitInv() ([9]float64, bool) {
	f := xf.Hit()
	return invert9(&f)
}

// Hit is the matrix, row by row, that maps the box's layout space to the
// space it is drawn in, HitInv's inverse.
func (xf *Xform) Hit() [9]float64 {
	bx, by := float64(xf.BoxAt[0]), float64(xf.BoxAt[1])
	if xf.Projective != 0 {
		var f [9]float64
		for i := range f {
			f[i] = float64(xf.Proj[i])
		}
		// T(corner) Proj T(-corner).
		for c := range 3 {
			f[c] += float64(bx * f[6+c])
			f[3+c] += float64(by * f[6+c])
		}
		for r := range 3 {
			f[3*r+2] -= float64(bx*f[3*r]) + float64(by*f[3*r+1])
		}
		return f
	}
	m := xf.M
	a, b, c, d := float64(m[0]), float64(m[1]), float64(m[2]), float64(m[3])
	return [9]float64{a, c, float64(m[4]) + bx - (float64(a*bx) + float64(c*by)), b, d, float64(m[5]) + by - (float64(b*bx) + float64(d*by)), 0, 0, 1}
}

// Xform.MaskKind values: an SVG mask's, by luminance or alpha, and a CSS
// mask's, which Chrome multiplies by rounding exactly rather than as Skia's
// 8-bit pipeline does, as it does an SVG mask's luminance. MaskImageLayer
// and MaskLumaLayer are layers inside a CSS mask's of one of its images,
// drawn over the images below as their MaskOp says: its pixels, or for
// MaskLumaLayer black whose alpha is each pixel's luminance, as through
// a luma color filter.
const (
	MaskLuminance = 1 + iota
	MaskAlpha
	MaskCSSLuminance
	MaskCSSAlpha
	MaskImageLayer
	MaskLumaLayer
)

// Xform.MaskOp values, the blend mode a MaskImageLayer or MaskLumaLayer
// is drawn with, as mask-composite says: source over (add, 0), source
// out (subtract), source in (intersect) or xor (exclude). MaskOpOut and
// MaskOpIn draw over all the box's border box, clearing what the layer
// does not cover.
const (
	MaskOpOut = 1 + iota
	MaskOpIn
	MaskOpXor
)

// Maximum size of a transformed group's layer, in pixels; paint draws
// only the layers that fit in page memory.
const MaxXformPixels = 1 << 28

// List is a display list. Cmds holds the commands in tree order, along with
// records that draw nothing; Order lists runs of them in paint order.
// Xforms lists the Xform records of the CmdXform commands, each after
// those inside it, whose runs are in Sub.
type List struct {
	Cmds   pagemem.Vec[Cmd]
	Order  pagemem.Vec[Run]
	Sub    pagemem.Vec[Run]
	Xforms pagemem.Vec[pagemem.Ref]
	Clips  pagemem.Vec[Clip]
	Width  int
	Height int
	// Tile is the size of the tiles Chrome rasterizes the page in, as a
	// layer at least the viewport tall.
	Tile       [2]int
	Background uint32 // the canvas color
	Layers     int    // the deepest nesting of CmdLayer
	Backdrops  int    // the CmdBackdrop commands
	// GrayText is set when Chrome draws the page's text grayscale, not LCD
	// antialiased: when a backdrop filter is one whose result it cannot
	// bound, a reference filter or a color matrix with a negative entry.
	GrayText bool
	// Copied is set when layout copied the pixels of an image not marked
	// Kept, such as a canvas's: one drawn on since must lay out again to
	// show it.
	Copied bool
	// Containers is the content box size of each query container
	// (container-type other than normal), for container queries.
	Containers pagemem.Vec[ContainerBox]
	// Autos are the boxes with content-visibility: auto or a
	// contain-intrinsic-size with auto, for the page to say which are
	// near enough the viewport to lay out their contents and to remember
	// the sizes of those it does.
	Autos pagemem.Vec[AutoBox]
	// Grids are the track sizes of each grid container, as
	// getComputedStyle gives grid-template-columns and -rows: the
	// columns' and rows' in GridTracks.
	Grids      pagemem.Vec[GridBox]
	GridTracks pagemem.Vec[float32]
	// Frames are the frames the page paints documents into, in the
	// order of their commands.
	Frames pagemem.Vec[Frame]
	// Spaces are, with CmdBox records, the Xforms of the transformed
	// boxes, for hit testing.
	Spaces pagemem.Vec[pagemem.Ref]
	// Boxes are the CmdBox records' unsnapped boxes: x and y less the
	// record's, then width and height, px (see Box).
	Boxes pagemem.Vec[[4]float32]
	// Words are, at the same index as Boxes, what the box of a word or a
	// space of a text node holds.
	Words pagemem.Vec[Word]
	// Moved, with Boxes, are the boxes whose transforms moved them by
	// whole pixels where layout placed them, and by how much.
	Moved pagemem.Vec[Moved]
	// Collapsed, with Boxes, are the border widths of the tables and cells
	// laid out in the collapsing border model, half their edges'.
	Collapsed pagemem.Vec[Collapsed]
	// Generated, with Boxes, are the boxes of the pseudo-elements whose
	// CmdBox records name the element they are generated for, such as a
	// ::before laid out as a block, by their pseudo-element nodes.
	Generated pagemem.Vec[Generated]
	// Markers are the sizes of the outside list markers drawn, and
	// Placeholders those of the text fields' placeholders shown.
	Markers, Placeholders pagemem.Vec[PseudoBox]
	// Media, with Boxes, are the images of elements and their
	// backgrounds the commands draw.
	Media pagemem.Vec[Media]
	// Stops are where the focused text field's caret goes, and Scroll how
	// far its line is scrolled if it is an input.
	Stops  pagemem.Vec[Stop]
	Scroll float32
	// OverflowX and OverflowY are the viewport's overflow-x and
	// overflow-y, the root's or body's that it takes.
	OverflowX, OverflowY uint8
	// ScrollW is how wide the content the viewport scrolls is, as the
	// root element's scrollWidth is: from the page's left to the right
	// edge of the boxes and lines laid out in it, not in a box that clips
	// them nor fixed in the viewport, where their offsets and transforms
	// move them, rounded; in a right-to-left viewport, from their left
	// edge to the page's right.
	ScrollW int
	// RTL is set for a right-to-left viewport, which scrolls across to
	// the left from OriginX, Resources.OriginX for the list: where the
	// page's left edge is on it.
	RTL     bool
	OriginX int
	// reach is how far a right-to-left viewport's content reaches past
	// its left edge, as far as the canvas may be wide.
	reach int
	// BarWidth is the thickness of the viewport's scroll bars, which the
	// root's scrollbar-width sets, and DarkBars is set where the root's used
	// color scheme is dark, which has them dark. BarColors are the colors
	// the root's scrollbar-color gives them.
	BarWidth  int32
	DarkBars  bool
	BarColors BarColors
	// Pinned is set when the list holds boxes fixed or sticky in the
	// viewport, which scrolling it moves.
	Pinned bool
	// FixedBg is set when the list paints backgrounds fixed in the
	// viewport, where it is scrolled to, which scrolling paints again.
	FixedBg bool
	// Fixed, for a layout with Resources.Layers, are the commands of each
	// box fixed in the viewport, [c0, c1), placed in it as if it were not
	// scrolled, to be painted apart and drawn over what is under them
	// where it is scrolled to. FixedLayers are the runs of Order that draw
	// them and the boxes sticky in the viewport, Stickies, placed apart
	// from the page, wherever they are painted, by box, as Chrome
	// composites each. They are empty, with Unlayered set, if one is in a
	// layer with anything else, which a layout without Layers paints as
	// it must be.
	Fixed       pagemem.Vec[[2]uint32]
	FixedLayers pagemem.Vec[FixedLayer]
	Stickies    pagemem.Vec[Sticky]
	Unlayered   bool
	// Flatten, with Unlayered, are boxes sticky in the viewport that were
	// placed apart but are painted under what is not, which the page may
	// lay out again with Resources.Flat rather than without layers.
	Flatten pagemem.Vec[dom.Ref]
	// Composited, for a scrolled layout that paints the boxes fixed or
	// sticky in the viewport with the rest, are those boxes, which Chrome
	// composites in layers of their own all the same, sorted.
	Composited pagemem.Vec[Composited]
	// Planes, for a layout with Resources.Layers, are the boxes of
	// Composited a page draws apart, on planes of its own, and the content
	// Chrome composites in a layer of its own as it paints over one of
	// FixedLayers, sorted: the page is painted without their runs, and
	// each plane drawn over what is painted before it with its opacity, as
	// Chrome draws its layer.
	Planes pagemem.Vec[Plane]
	// Folds are the opacities of the LayerFold layers, by their CmdLayer,
	// and of the LayerBlend layers, by their CmdLayerEnd, sorted.
	Folds pagemem.Vec[Fold]
	// Scrollers are the boxes that scroll their overflow, each listed as
	// it ends, after those inside it.
	Scrollers pagemem.Vec[Scroller]

	// While laying out, the stream is cut into runs of commands with the same
	// paint group and phase (key), from which order builds Order.
	runs    pagemem.Vec[run]
	clipCmd pagemem.Vec[uint32] // the cmdClip records
	key     uint32
	clip    uint32 // the stream index + 1 of the innermost open cmdClip
}

// FixedLayer is a box fixed or sticky in the viewport that a list draws
// apart: Order[Lo:Hi] draw it, within Rect. Org is its layer's origin,
// where Chrome's tiles of it start: the corner of what it draws but for
// the antialiasing of glyphs past their outlines.
type FixedLayer struct {
	Lo, Hi int32
	Rect   [4]int32
	Org    [2]int32
	// Sticky is the index in Stickies of the box if it is sticky, else -1.
	Sticky int32
}

// Plane is a box Chrome composites for its opacity that a page draws on
// a plane of its own: Order[Lo:Hi], from the CmdLayer to the CmdLayerEnd
// of its layer, which draws it opaque, draw it within Rect, x0, y0, x1
// and y1, and Alpha is its opacity, as kern.RestoreSaved takes it, or
// kern.RestoreSurface with Surface (see LayerSurface). With
// Content, it is instead the content Chrome composites in a layer as it
// paints over one of FixedLayers, of opacity 255, whose layer starts at
// Org, as FixedLayer's.
type Plane struct {
	Lo, Hi  int32
	Rect    [4]int32
	Alpha   uint8
	Surface bool
	Content bool
	Org     [2]int32
}

// Without is l without the runs of its planes and fixed layers: what is
// painted on the page's canvas.
func (l *List) Without(a *pagemem.Arena) List {
	under := *l
	ps, fs := l.Planes.Slice(), l.FixedLayers.Slice()
	if len(ps)+len(fs) == 0 {
		return under
	}
	under.Order = pagemem.NewVec[Run](a, l.Order.Len())
	k, j := 0, 0
	for i, r := range l.Order.Slice() {
		for k < len(ps) && int(ps[k].Hi) <= i {
			k++
		}
		for j < len(fs) && int(fs[j].Hi) <= i {
			j++
		}
		if k < len(ps) && int(ps[k].Lo) <= i || j < len(fs) && int(fs[j].Lo) <= i {
			continue
		}
		under.Order.Push(r)
	}
	return under
}

// PlaneList is the list of plane i alone, drawn on a transparent canvas:
// a compositor filters the backdrop it may start with.
func (l *List) PlaneList(i int) List {
	q := l.Planes.At(i)
	one := *l
	one.Order = l.Order.From(int(q.Lo))
	one.Order.Truncate(int(q.Hi - q.Lo))
	one.Background, one.Backdrops, one.Frames = 0, 0, pagemem.Vec[Frame]{}
	return one
}

// Fold is the opacity of LayerFold layer Cmds[Cmd], as Chrome scales the
// colors of the gradient it draws by it.
type Fold struct {
	Cmd   uint32
	Alpha float32
}

// Composited is a box Chrome composites in a layer of its own that a list
// paints with the page: its commands [Lo, Hi), and its layer's origin on
// the page, as FixedLayer's Org, and size.
type Composited struct {
	Lo, Hi    uint32
	Org, Size [2]int32
}

// Moved is box N's transforms moving it by DX, DY px where it is laid
// out.
type Moved struct {
	N      dom.Ref
	DX, DY float32
}

// Generated is the box at index Box of Boxes, of pseudo-element node N.
type Generated struct {
	N   dom.Ref
	Box uint32
}

// PseudoBox is the size of the box of a pseudo-element of element N.
type PseudoBox struct {
	N    dom.Ref
	W, H float32
}

// Collapsed is box N's border widths, top, right, bottom and left, as a
// table or cell laid out in the collapsing border model.
type Collapsed struct {
	N dom.Ref
	W [4]float32
}

// Sticky is a box sticky in the viewport that a list draws apart, as
// Chrome composites it: its commands [Lo, Hi) are placed with their
// origin at page pixel At when the box is where the flow put it. Y and H
// are its border box's top there and its height, Inset its top and
// bottom insets, NaN if auto, and Room how far its containing block lets
// it move up and down in the viewport, VH high.
type Sticky struct {
	Lo, Hi   uint32
	At       [2]int32
	Y, H, VH float32
	Inset    [2]float32
	Room     [2]float32
}

// DY is how far down the box sticks from where the flow put it, with
// the viewport scrolled to y.
func (k *Sticky) DY(y float32) int32 {
	return int32(math.Round(float64(stickDY(k.Y, k.H, y, k.VH, k.Inset, k.Room))))
}

// stickDY is how far down a box at y, h high, moves to stay within the
// scrollport from py, ph high, inset by its top and bottom insets, NaN if
// auto, as far as room up and down lets it, the top winning.
func stickDY(y, h, py, ph float32, inset, room [2]float32) float32 {
	var dy float32
	if b := inset[1]; b == b {
		if over := y + h - (py + ph - b); over > 0 {
			dy = -min(over, room[0])
		}
	}
	if t := inset[0]; t == t {
		if need := py + t - y; need > 0 {
			dy = min(need, room[1])
		}
	}
	return dy
}

// Layer is the list of fixed layer i alone, drawn on a transparent
// canvas: a compositor filters the backdrop it may start with.
func (l *List) Layer(i int) List {
	k := l.FixedLayers.At(i)
	one := *l
	one.Order = l.Order.From(int(k.Lo))
	one.Order.Truncate(int(k.Hi - k.Lo))
	one.Background, one.Backdrops, one.Frames = 0, 0, pagemem.Vec[Frame]{}
	return one
}

// ContainerBox is the content box size of query container Node.
type ContainerBox struct {
	Node dom.Ref
	W, H float32
}

// AutoBox is the content box size of box Node, and whether
// content-visibility skipped its contents.
type AutoBox struct {
	Node dom.Ref
	W, H float32
	// Auto is set if Node has content-visibility: auto.
	Auto, Skipped bool
}

// GridBox is grid container Node's tracks: N[a] sizes in GridTracks from
// At[a], columns then rows, Off[a] of them implicit tracks before the
// explicit grid.
type GridBox struct {
	Node       dom.Ref
	At, N, Off [2]uint32
}

// Media is an image command Cmd draws for element Node, whose CmdBox
// record is Box: its Image record, not one scaled down for it, the
// rectangle it is drawn in and the one that clips it, x0, y0, x1, y1 from
// the record's corner. They are in the box's space, as its record is,
// where a transform may have moved Cmd to the canvas.
type Media struct {
	Cmd, Box   uint32
	Node       dom.Ref
	Image      pagemem.Ref
	Rect, Clip [4]float32
}

// Run is the commands Cmds[Lo:Hi].
type Run struct{ Lo, Hi uint32 }

// Len is the number of records in Order's and Sub's runs.
func (l *List) Len() int {
	n := 0
	for _, r := range l.Order.Slice() {
		n += int(r.Hi - r.Lo)
	}
	for _, r := range l.Sub.Slice() {
		n += int(r.Hi - r.Lo)
	}
	return n
}

// run is the commands from start to the next run's start, all with key.
// A box's borders are drawn after its content but paint right after its
// background: their run is moved there. anchor is 1 + the background's
// index for a moved run, else 0; after is 1 + the index of the first run
// moved after this one, or of the next run moved after the same one.
type run struct{ start, key, after, anchor uint32 }

func (l *List) add(k CmdKind, x, y, w, h int32, color uint32, mask pagemem.Ref) int {
	l.Cmds.Push(Cmd{Kind: k, X: x, Y: y, W: w, H: h, Color: color, Mask: mask, Clip: l.clip})
	return l.Cmds.Len() - 1
}

// setKey gives the commands added from now on key k.
func (l *List) setKey(k uint32) {
	if k != l.key {
		l.key = k
		l.split()
	}
}

// split starts a run at the end of the stream.
func (l *List) split() {
	n := uint32(l.Cmds.Len())
	if r := l.runs.Last(); r.start == n {
		r.key = l.key
		return
	}
	l.runs.Push(run{start: n, key: l.key})
}

// background adds a box's background, ending its run so that the box's
// borders can be moved after it. Its Mask is 1 + the run's index.
func (l *List) background(color uint32) int {
	i := l.add(CmdRect, 0, 0, 0, 0, color, pagemem.Ref(l.runs.Len()))
	l.split()
	return i
}

// borders starts a run for a box's borders and returns where it starts.
func (l *List) borders() int {
	l.split()
	return l.Cmds.Len()
}

// after moves the borders drawn since lo to paint right after background
// bg.
func (l *List) after(bg, lo int) {
	n := l.Cmds.Len()
	if bg < 0 || n == lo {
		return
	}
	m := uint32(l.runs.Len())
	r := l.runs.Last()
	r.anchor = uint32(bg + 1)
	p := &l.runs.At(int(l.Cmds.At(bg).Mask - 1)).after
	for *p != 0 {
		p = &l.runs.At(int(*p - 1)).after
	}
	*p = m
	l.split()
}

// anchor moves the run of background slot, and what paints after it, to
// paint after background bg.
func (l *List) anchor(slot, bg int) {
	ri := int(l.Cmds.At(slot).Mask - 1)
	l.runs.At(ri).anchor = uint32(bg + 1)
	p := &l.runs.At(int(l.Cmds.At(bg).Mask - 1)).after
	for *p != 0 {
		p = &l.runs.At(int(*p - 1)).after
	}
	*p = uint32(ri + 1)
	l.split()
}

// openClip starts a clip inside the current one; its rectangle is set when
// the box ends. xform is 1 + the stream index of the cmdXform of the
// transformed box the clip is in, if any; a clip in one opened inside the
// current clip keeps it as its Clip, since the current clip, in other
// coordinates, then clips the transformed box and not this one.
func (l *List) openClip(xform uint32) int {
	i := l.add(cmdClip, 0, 0, 0, 0, l.clip, 0)
	c := l.Cmds.At(i)
	c.Clip = 0
	if xform > l.clip {
		c.Clip = xform
	}
	l.clipCmd.Push(uint32(i))
	l.clip = uint32(i + 1)
	return i
}

// MoveLayers moves what fixed layers [lo, hi) draw by whole pixels, with
// the clips it is drawn in, as a draw of them past the viewport's top or
// left edge needs, and reports whether it could: not when they hold what
// a record of its own places, a transformed box or image, a backdrop or a
// rounded clip's mask. MoveLayers by -dx, -dy puts them back.
func (l *List) MoveLayers(lo, hi int, dx, dy int32) bool {
	cmds := l.Cmds.Slice()
	var runs []Run
	if lo < hi {
		runs = l.Order.Slice()[l.FixedLayers.At(lo).Lo:l.FixedLayers.At(hi-1).Hi]
	}
	clips := map[uint32]bool{}
	for _, r := range runs {
		for i := range cmds[r.Lo:r.Hi] {
			c := &cmds[int(r.Lo)+i]
			switch {
			case c.Kind == CmdXform || c.Kind == cmdXform || c.Kind == CmdBackdrop || c.Kind == cmdBackdrop || c.Kind == CmdImageXf:
				return false
			case (c.Kind == CmdLayer || c.Kind == CmdLayerEnd) && c.Mask != 0 && c.Color&LayerSaved == 0:
				return false
			}
			if c.Clip != 0 && c.Kind < cmdClip && c.Draws() {
				clips[c.Clip] = true
			}
		}
	}
	for _, r := range runs {
		l.translate(int(r.Lo), int(r.Hi), dx, dy)
	}
	for k := range clips {
		c := l.Clips.At(int(k - 1))
		c.X0, c.Y0, c.X1, c.Y1 = c.X0+dx, c.Y0+dy, c.X1+dx, c.Y1+dy
	}
	return true
}

// translate moves commands [from, to) by whole pixels.
func (l *List) translate(from, to int, dx, dy int32) {
	if dx == 0 && dy == 0 {
		return
	}
	for i := from; i < to; i++ {
		c := l.Cmds.At(i)
		c.X += dx
		c.Y += dy
	}
}

// At is the premultiplied color Skia's raster pipeline stores for position
// t at pixel (dx, dy) of the bitmap it draws into.
func (g *Gradient) At(t float32, dx, dy int) uint32 {
	c := g.Float(t, dx, dy)
	return Unorm(c[0]) | Unorm(c[1])<<8 | Unorm(c[2])<<16 | Unorm(c[3])<<24
}

// Float is the premultiplied color Skia's raster pipeline blends for
// position t at pixel (dx, dy) of the bitmap it draws into: the gradient
// stage, then the dither every gradient Blink paints is drawn with, an 8×8
// ordered dither of under half a level.
func (g *Gradient) Float(t float32, dx, dy int) [4]float32 {
	if g.Flat != 0 {
		return dither(g.Color(t), 0)
	}
	return Dither(g.Color(t), dx, dy)
}

// Color is the premultiplied sRGB color of Skia's gradient stage at
// position t, and of the stages that take it from g's Space.
func (g *Gradient) Color(t float32) [4]float32 {
	s := float32((t - g.T0) * g.K)
	if g.Repeat != 0 {
		s = min(max(s-float32(math.Floor(float64(s))), 0), 1)
	} else if g.Stage != StageAny {
		s = min(max(s, 0), 1)
	}
	c := stageColor(g.Stage, g.N, g.Ts[:], g.F[:], g.B[:], g.Unpremul != 0, s)
	if g.Space != 0 {
		c = g.toSRGB(c)
	}
	return c
}

// stageColor is the color of Skia's gradient stage at position s.
func stageColor(stage, n uint32, ts []float32, f, b [][4]float32, unpremul bool, s float32) [4]float32 {
	var i uint32
	switch stage {
	case StageEven:
		i = uint32(int32(s * float32(n-1)))
	case StageAny:
		for k := uint32(1); k < n; k++ {
			if s >= ts[k] {
				i++
			}
		}
	}
	i = min(i, uint32(len(f)-1))
	var c [4]float32
	for k := range c {
		c[k] = kernels.FMA32(s, f[i][k], b[i][k])
	}
	if unpremul {
		c[0], c[1], c[2] = c[0]*c[3], c[1]*c[3], c[2]*c[3]
	}
	return c
}

// Stops is the stage Skia evaluates for a gradient of any number of
// stops, as Gradient holds it for up to MaxStops.
type Stops struct {
	stage, n uint32
	ts       []float32
	f, b     [][4]float32
	unpremul bool
}

// NewStops is the stage for colors cols, straight RGBA from 0 to 1, at
// positions pos, in order within [0, 1], interpolated unpremultiplied
// unless premul.
func NewStops(pos []float32, cols [][4]float32, premul bool) *Stops {
	m := len(pos) + 2
	s := &Stops{ts: make([]float32, m), f: make([][4]float32, m), b: make([][4]float32, m), unpremul: !premul}
	in := make([][4]float32, len(cols))
	for i, c := range cols {
		in[i] = c
		if premul {
			in[i] = [4]float32{c[0] * c[3], c[1] * c[3], c[2] * c[3], c[3]}
		}
	}
	s.stage, s.n = skStages(pos, in, make([][4]float32, m), make([]float32, m), s.ts, s.f, s.b)
	return s
}

// Color is the premultiplied color at position t, clamped to [0, 1].
func (s *Stops) Color(t float32) [4]float32 {
	return stageColor(s.stage, s.n, s.ts, s.f, s.b, s.unpremul, min(max(t, 0), 1))
}

// Dither adds Skia's 8×8 ordered dither for device pixel (dx, dy) to the
// premultiplied color c.
func Dither(c [4]float32, dx, dy int) [4]float32 {
	return dither(c, ditherD[(dy&7)<<3|dx&7])
}

func dither(c [4]float32, d float32) [4]float32 {
	for k := range 3 {
		c[k] = min(max(kernels.FMA32(d, 1.0/255, c[k]), 0), c[3])
	}
	return c
}

// DitherRow is the offsets, in 1/255ths, Skia's dither adds on device
// row dy, at column dx&7.
func DitherRow(dy int) *[8]float32 { return (*[8]float32)(ditherD[(dy&7)<<3:]) }

// NoDither is DitherRow for a Flat gradient.
var NoDither [8]float32

// Kinds of Flat gradient.
const (
	FlatFloats = 1 + iota
	FlatBytes
)

// ditherD is the dither offset of pixel (x, y), at (y&7)<<3 | x&7.
var ditherD = func() (t [64]float32) {
	for i := range t {
		x, y := uint32(i&7), uint32(i>>3)
		y ^= x
		m := (y&1)<<5 | (x&1)<<4 | (y&2)<<2 | (x&2)<<1 | (y&4)>>1 | (x&4)>>2
		t[i] = kernels.FMA32(float32(m), 2.0/128, -63.0/128)
	}
	return
}()

// SrcOver matches Skia's raster pipeline drawing premultiplied color c over
// the 8-bit premultiplied pixel p, in floats, and storing the result.
func SrcOver(p []byte, c [4]float32) {
	ia := 1 - c[3]
	for k := range 4 {
		p[k] = byte(Unorm(kernels.FMA32(float32(p[k])*(1.0/255), ia, c[k])))
	}
}

// Unorm is v clamped to [0, 1] in 8 bits, rounded to even as the CPU
// rounds: adding 2^23 leaves the rounded value in the mantissa.
func Unorm(v float32) uint32 {
	if !(v > 0) {
		return 0
	}
	return math.Float32bits(float32(min(v, 1)*255)+0x1p23) - 0x4b000000
}

// linear is the x row of the matrix Skia maps pixels to a SkiaLinear
// gradient's unit line by, drawn with its tile's origin at (ox, oy): the
// canvas's move, concatenated with g's Piece if it has one, inverted, then
// concatenated with g's.
func (g *Gradient) linear(ox, oy float32) (sx, kx, tx float32) {
	if g.Piece[0] == 0 {
		return g.P[0], g.P[1], float32(float64(float64(g.P[0])*float64(-ox))+float64(float64(g.P[1])*float64(-oy))) + g.P[2]
	}
	ix, iy := 1/g.Piece[0], 1/g.Piece[1]
	mx, my := float32(g.Piece[2]+ox), float32(g.Piece[3]+oy)
	itx, ity := float32(-mx*ix), float32(-my*iy)
	sx, kx = float32(float64(g.P[0])*float64(ix)), float32(float64(g.P[1])*float64(iy))
	return sx, kx, float32(float64(float64(g.P[0])*float64(itx))+float64(float64(g.P[1])*float64(ity))) + g.P[2]
}

// xfRow is SkiaRow for g drawn under its Xf: the matrix Skia maps pixels
// by, from the canvas's matrix concatenated with g's own, inverted, then
// concatenated with its points' matrix, applied as the matrix_2x3 stage
// does.
func (g *Gradient) xfRow(ts []float32, x, y, gx, gy int) {
	ctm := g.Xf
	ctm[2], ctm[5] = ctm[2]+float32(gx), ctm[5]+float32(gy)
	dx, dy := g.Off[0], g.Off[1]
	ctm[2] = float32(ctm[0]*dx) + (float32(ctm[1]*dy) + ctm[2])
	ctm[5] = float32(ctm[3]*dx) + (float32(ctm[4]*dy) + ctm[5])
	local := kernels.SkIdentity
	if p := g.Piece; p[0] != 0 {
		local = kernels.SkMatrix{p[0], 0, p[2], 0, p[1], p[3]}
	}
	var pts kernels.SkMatrix
	switch g.Skia {
	case SkiaLinear:
		pts = kernels.SkMatrix{g.P[0], g.P[1], g.P[2], -g.P[1], g.P[0], 0}
	case SkiaRadial:
		cx, cy, inv, ky := g.P[0], g.P[1], g.P[2], g.P[3]
		local = kernels.SkConcat(local, kernels.SkMatrix{1, 0, 0, 0, ky, cy - float32(ky*cy)})
		pts = kernels.SkMatrix{inv, 0, float32(inv * -cx), 0, inv, float32(inv * -cy)}
	case SkiaConic:
		cx, cy := g.P[0], g.P[1]
		if g.P[2] != 0 {
			local = kernels.SkConcat(local, kernels.SkRotate(g.P[2], cx, cy))
		}
		pts = kernels.SkMatrix{1, 0, -cx, 0, 1, -cy}
	}
	inv, ok := kernels.SkInvert(kernels.SkConcat(ctm, local))
	if !ok {
		clear(ts)
		return
	}
	m := kernels.SkConcat(pts, inv)
	py := float32(y) + 0.5
	if g.Skia == SkiaLinear {
		kernels.GradientTs(ts, x, m[0], kernels.FMA32(py, m[1], m[2]), 0, false)
		return
	}
	g.polarRow(ts, x, py, m)
}

// polarRow sets ts to the radial or conic t of g at the pixels from
// column x of the row whose center is py, which m maps to g's center.
func (g *Gradient) polarRow(ts []float32, x int, py float32, m kernels.SkMatrix) {
	u, v := kernels.FMA32(py, m[1], m[2]), kernels.FMA32(py, m[4], m[5])
	kernels.GradientPolarTs(ts, x, m[0], u, m[3], v, g.Skia == SkiaConic, g.Sweep[0], g.Sweep[1])
}

// conic is the matrix Skia maps pixels to a SkiaConic gradient's center
// by, drawn with its tile's origin at (gx, gy) on a canvas moved by (mx,
// my): g's Piece, if it has one, or else its move to its tile, as Blink
// gives it to the shader, rotated about the center as Blink rotates
// Skia's sweep, after the canvas's move, inverted, then moved by the
// center.
func (g *Gradient) conic(gx, gy, mx, my int) kernels.SkMatrix {
	cx, cy := g.P[0], g.P[1]
	m := kernels.SkMatrix{1, 0, float32(gx), 0, 1, float32(gy)}
	ox, oy := float32(mx)+g.Off[0], float32(my)+g.Off[1]
	if p := g.Piece; p[0] != 0 {
		m = kernels.SkMatrix{p[0], 0, p[2], 0, p[1], p[3]}
		ox, oy = float32(gx+mx)+g.Off[0], float32(gy+my)+g.Off[1]
	}
	if g.P[2] != 0 {
		m = kernels.SkConcat(m, kernels.SkRotate(g.P[2], cx, cy))
	}
	inv, ok := kernels.SkInvert(kernels.SkConcat(kernels.SkMatrix{1, 0, ox, 0, 1, oy}, m))
	if !ok {
		return kernels.SkMatrix{}
	}
	return kernels.SkConcat(kernels.SkMatrix{1, 0, -cx, 0, 1, -cy}, inv)
}

// sweep is the t of Skia's sweep gradient at (x, y) from its center: the
// xy_to_unit_angle stage's turn, biased and scaled by g's Sweep.
func (g *Gradient) sweep(x, y float32) float32 {
	phi := kernels.SweepTurn(x, y)
	if b, k := g.Sweep[0], g.Sweep[1]; b != 0 || k != 1 {
		phi = kernels.FMA32(phi, k, float32(k*b))
	}
	return phi
}

// radial is the matrix Skia maps pixels to a SkiaRadial gradient's unit
// circle by, drawn with its tile's origin at (gx, gy) on a canvas moved by
// (mx, my), as x scale and move and y scale and move: the ellipse scaled
// about its center to a circle, after g's Piece if it has one, or else
// its move to its tile, then the canvas's move, inverted, then
// concatenated with the center and radius.
func (g *Gradient) radial(gx, gy, mx, my int) (sx, tx, sy, ty float32) {
	cx, cy, inv, ky := g.P[0], g.P[1], g.P[2], g.P[3]
	ady := cy - float32(ky*cy)
	ox, oy := float32(mx)+g.Off[0], float32(my)+g.Off[1]
	msx, msy, mtx, mty := float32(1), ky, float32(gx)+ox, float32(ady+float32(gy))+oy
	if p := g.Piece; p[0] != 0 {
		ox, oy = float32(gx+mx)+g.Off[0], float32(gy+my)+g.Off[1]
		msx, msy = p[0], float32(p[1]*ky)
		mtx, mty = float32(p[2]+ox), float32(float32(float32(p[1]*ady)+p[3])+oy)
	}
	ix, iy := 1/msx, 1/msy
	sx, sy = float32(inv*ix), float32(inv*iy)
	tx = float32(inv*float32(-mtx*ix)) + float32(inv*-cx)
	ty = float32(inv*float32(-mty*iy)) + float32(inv*-cy)
	return sx, tx, sy, ty
}
