package layout

import (
	"cmp"
	_ "embed"
	"math"
	"slices"
	"unsafe"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/imgdec"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/style"
)

// Resources are a page's decoded subresources, in page memory.
type Resources struct {
	Images      pagemem.Vec[ImageEntry] // sorted by Node
	Backgrounds pagemem.Vec[BgEntry]    // sorted by Style
	// Fonts are the web font families, style.Env's Families.
	Fonts *WebFonts
	// CJK are the font cache faces, plus one, of the regular and bold
	// fonts Chinese, Japanese and Korean text falls back to; 0 if none.
	CJK [2]int
	// Emoji is the font cache face, plus one, of the colour emoji font
	// emoji fall back to; 0 for the system's.
	Emoji int
	// Palettes are the page's @font-palette-values rules, for the
	// font-palette of text in its web fonts; nil for none.
	Palettes *style.Palettes
	// Frame is what the document is: FramePage, or the document of a
	// frame, FrameLight or FrameDark.
	Frame uint8
	// Transparent leaves the canvas no color under the root's background,
	// as Chrome leaves it with its default background made transparent.
	Transparent bool
	// Boxes adds a CmdBox record for each element's box and each word, for
	// finding what is at a point of the page.
	Boxes bool
	// Sel is the selection of the focused text field.
	Sel Selection
	// DocSel is the document's selection, painted where Boxes is set.
	DocSel *DocSelection
	// Keep, if not nil, holds the mip levels made of images marked Kept,
	// for the layouts after this one.
	Keep *pagemem.Arena
	// Rasters, if not nil, keeps the coverage masks the layout fills for
	// the layouts after it.
	Rasters *Rasters
	// Flow, if not nil, keeps the boxes the layout placed, for Flow.Order
	// to order them for paint again with their transforms changed.
	Flow *Flow
	// Scrolled lays the page out to be shown through its viewport, which
	// draws its scroll bars over it: it leaves room for a vertical bar if
	// the viewport's overflow-y is scroll, or auto (as visible is) and Bar
	// is set, and for a horizontal one if its overflow-x is scroll, or
	// auto and HBar is set, and draws none. Its fixed boxes add nothing to
	// its height.
	Scrolled, Bar, HBar bool
	// ScrollX and ScrollY are how far across and down the viewport is
	// scrolled, px: its fixed boxes are placed there, and its sticky ones
	// stick to it.
	ScrollX, ScrollY int
	// OriginX is how far right a Scrolled page is laid out, for a
	// right-to-left viewport to scroll across what reaches past its left
	// edge: as far as that reaches. Layout sets it to how far the page
	// reaches, moving ScrollX with it, and lays the page out again if
	// that differs, as far as MaxCanvas lets the canvas be wide.
	OriginX int
	// MaxCanvas is how many pixels the page's canvas may hold, if not 0.
	MaxCanvas int
	// Layers, with Scrolled, places the fixed boxes in the viewport as if
	// it were not scrolled, for them to be painted apart from the rest and
	// drawn over it where it is scrolled to (see List.Fixed).
	Layers bool
	// Flat are the boxes sticky in the viewport a layout with Layers
	// places with the rest, where they stick as it is scrolled, rather than
	// apart: those painted under what is not apart (see List.Flatten).
	Flat map[dom.Ref]bool
	// Scrolls are where the boxes that scroll their overflow are scrolled
	// to, as their scrollLeft and scrollTop are, kept within their
	// content; those not in it are at the start.
	Scrolls map[dom.Ref][2]int32
	// ShowOption is the option each list box scrolls to show, as Blink's
	// ListBoxSelectType::ScrollToOption does.
	ShowOption map[dom.Ref]dom.Ref
	// RingOption is the option of the focused list box that shows the
	// focus ring, as Blink's :-internal-multi-select-focus matches it.
	RingOption dom.Ref
	// Shown are the boxes with content-visibility: auto near enough the
	// viewport to lay out their contents; the others skip them. Remembered
	// are the content box sizes of the boxes last laid out with their
	// contents, which a contain-intrinsic-size with auto sizes them as
	// while they skip them.
	Shown      map[dom.Ref]bool
	Remembered map[dom.Ref][2]float32
	// Look is how the scroll bars of a box the mouse is over or presses
	// look, Spin the spin button the main button holds, and Part the
	// range thumbs and file buttons the mouse is over and presses.
	Look BarLook
	Spin SpinPress
	Part PartState
}

// WebFace is a font cache face of a web font family, the synthetic styles
// (font.SynthBold, font.SynthItalic) it is drawn in, and the characters it
// draws, the first and last of each range of them; nil is all. Pending is
// set where the face is that of a rule whose font is not loaded yet (see
// WebRule.Load), and Face is not one.
type WebFace struct {
	Face    uint8
	Syn     uint8
	Pending bool
	family  uint8
	rule    uint16
	Ranges  []rune
}

// covers reports whether r is in ranges (see WebFace).
func covers(ranges []rune, r rune) bool { return style.InRanges(ranges, r) }

// PrimaryFace is the face of faces Blink takes a family's metrics from:
// the first that draws a space, or else the first.
func PrimaryFace(faces []WebFace) WebFace {
	for _, w := range faces {
		if covers(w.Ranges, ' ') {
			return w
		}
	}
	return faces[0]
}

// BgEntry is the image a background, mask or list-style-image url()
// loaded: Style is its style.Image record, Image the Ref of an Image
// record, or for an SVG image, SVG the root element of its document; both
// 0 if it failed or, when Loading is set, is still being fetched.
type BgEntry struct {
	Style   pagemem.Ref
	Image   pagemem.Ref
	SVG     dom.Ref
	Loading bool
}

// bgEntry is what background image record ref loaded, nil if it was not
// loaded.
func (e *engine) bgEntry(ref pagemem.Ref) *BgEntry {
	if e.res == nil {
		return nil
	}
	bgs := e.res.Backgrounds.Slice()
	i, ok := slices.BinarySearchFunc(bgs, ref, func(b BgEntry, r pagemem.Ref) int { return cmp.Compare(b.Style, r) })
	if !ok {
		return nil
	}
	return &bgs[i]
}

// bgLoaded is the decoded image of background image record ref, or the
// root element of the SVG image it loaded.
func (e *engine) bgLoaded(ref pagemem.Ref) (pagemem.Ref, *Image, dom.Ref) {
	b := e.bgEntry(ref)
	switch {
	case b == nil:
		return 0, nil, 0
	case b.Image == 0:
		return 0, nil, b.SVG
	}
	return b.Image, (*Image)(e.mem.Ptr(b.Image)), 0
}

// ImageEntry is the image element Node loaded: Image is the Ref of an Image
// record, or for an SVG image, SVG is the root element of its document;
// both are 0 if loading or decoding failed.
type ImageEntry struct {
	Node  dom.Ref
	Image pagemem.Ref
	SVG   dom.Ref
	// Loading is set for an image still being fetched, which has no
	// size of its own and draws nothing yet.
	Loading bool
	// Density is the image's pixel density, from a srcset descriptor;
	// its natural size is its pixel size divided by it. 0 means 1.
	Density float32
	// Doc is set for an object or embed that loaded a document, which
	// it shows as a frame.
	Doc bool
	// Failed is set for an object or embed whose image was not found: an
	// object shows its fallback content, an embed an empty box.
	Failed bool
	// Video is set for a video element that shows its video, not its
	// poster: VideoW×VideoH is the video's natural size, and Image its
	// frame, 0 while none is available.
	Video          bool
	VideoW, VideoH int32
}

func (e *engine) loaded(n dom.Ref) (pagemem.Ref, *Image) {
	ref, img, _ := e.loadedAt(n)
	return ref, img
}

// loadedAt is loaded with the image's pixel density.
func (e *engine) loadedAt(n dom.Ref) (pagemem.Ref, *Image, float32) {
	ie := e.imageEntry(n)
	if ie == nil || ie.Image == 0 {
		return 0, nil, 1
	}
	d := ie.Density
	if d <= 0 {
		d = 1
	}
	return ie.Image, (*Image)(e.mem.Ptr(ie.Image)), d
}

// svgImage is the root element of the SVG image element n shows, or 0.
func (e *engine) svgImage(n dom.Ref) dom.Ref {
	if ie := e.imageEntry(n); ie != nil {
		return ie.SVG
	}
	return 0
}

func (e *engine) imageEntry(n dom.Ref) *ImageEntry {
	if e.res == nil {
		return nil
	}
	imgs := e.res.Images.Slice()
	lo, hi := 0, len(imgs)
	for lo < hi {
		m := (lo + hi) / 2
		if imgs[m].Node < n {
			lo = m + 1
		} else {
			hi = m
		}
	}
	if lo == len(imgs) || imgs[lo].Node != n {
		return nil
	}
	return &imgs[lo]
}

// imageSize is an image's natural size, or for one that did not load, the
// size of the box its alt text is shown in.
func (e *engine) imageSize(n dom.Ref, s *style.Style, cw float32) (w, h float32) {
	if _, img, d := e.loadedAt(n); img != nil {
		return float32(img.W) / d, float32(img.H) / d
	}
	if root := e.svgImage(n); root != 0 {
		// A missing natural width or height is the default object size's.
		w, h, ratio := e.svgNatural(root)
		if w == 0 && h == 0 && ratio > 0 {
			return 300, 300 / ratio
		}
		if w == 0 {
			w = 300
		}
		if h == 0 {
			h = 150
		}
		return w, h
	}
	if ie := e.imageEntry(n); ie != nil && ie.Loading {
		return 0, 0
	}
	if alt := e.brokenLabel(n); alt != nil {
		return 16 + ceil64(e.measure(alt, s)), max(e.lineHeight(s), 16)
	}
	if _, ok := e.doc.Attr(n, "alt"); ok || e.unnamed(n) != namedImage {
		return 0, 0
	}
	return 16, 16
}

// How an <img> names its image: by a source, not at all (no src, srcset
// or <picture> source), or by an empty src. Chrome gives an image of
// either of the last two no natural size, and draws no broken-image icon
// in one that names none.
const (
	namedImage = iota
	noImage
	emptyImage
)

func (e *engine) unnamed(n dom.Ref) uint8 {
	d := e.doc
	if !d.IsHTML(n, dom.TagImg) {
		return namedImage
	}
	if _, ok := d.Attr(n, "srcset"); ok {
		return namedImage
	}
	if p := d.Parent(n); p != 0 && d.IsHTML(p, dom.TagPicture) {
		return namedImage
	}
	src, ok := d.Attr(n, "src")
	switch {
	case !ok:
		return noImage
	case len(trimSpaces(src)) == 0:
		return emptyImage
	}
	return namedImage
}

// brokenLabel is the text Chrome shows after the broken-image icon in
// place of image n, which did not load, or nil: its alt text, or for an
// image button, "Submit" without one. Such an image is laid out as that
// line of text, whatever its size.
func (e *engine) brokenLabel(n dom.Ref) []byte {
	d := e.doc
	t := d.Tag(n)
	if t != dom.TagImg && (t != dom.TagInput || style.InputType(d, n) != "image") {
		return nil
	}
	if _, img := e.loaded(n); img != nil || e.svgImage(n) != 0 {
		return nil
	}
	alt, _ := d.Attr(n, "alt")
	if len(alt) == 0 && t == dom.TagInput {
		return submitText
	}
	if len(alt) == 0 {
		return nil
	}
	return alt
}

var submitText = []byte("Submit")

// brokenIcon reports whether n is an <img> whose image failed and that has
// no alt attribute: it shows the broken image icon.
func (e *engine) brokenIcon(n dom.Ref) bool {
	if !e.doc.IsHTML(n, dom.TagImg) {
		return false
	}
	if _, img := e.loaded(n); img != nil || e.svgImage(n) != 0 {
		return false
	}
	if ie := e.imageEntry(n); ie != nil && ie.Loading {
		return false
	}
	if _, ok := e.doc.Attr(n, "alt"); ok {
		return false
	}
	return e.unnamed(n) == namedImage
}

// brokenImage is Blink's broken image resource, IDR_BROKENIMAGE at 1x.
//
//go:embed broken_image.png
var brokenImage []byte

// drawBrokenIcon draws Chrome's broken image icon with its top left at
// (x, y): the resource stretched to the 16px square Blink's fallback
// content gives it.
func (e *engine) drawBrokenIcon(x, y int32) {
	if e.brokenImg == 0 {
		img, err := imgdec.Decode(brokenImage, e.frame, e.scratch, 1<<10)
		if err != nil {
			return
		}
		e.brokenImg = e.frame.Alloc(uint32(unsafe.Sizeof(Image{})), 4)
		*(*Image)(e.mem.Ptr(e.brokenImg)) = Image{Pix: img.Pix, W: img.W, H: img.H}
	}
	e.list.add(CmdImage, x, y, 16, 16, 0, e.brokenImg)
}

// objectFit is where object-fit and object-position put image img in the
// content box at (x, y), w×h, whose pixel box starts at (x0, y0): its
// origin relative to that, then its size.
func (e *engine) objectFit(x *style.Ext, img *Image, density, bx, by, w, h float32, x0, y0 int32) [4]int32 {
	ox, oy, dw, dh := objectFitRect(x, float32(img.W)/density, float32(img.H)/density, bx, by, w, h)
	return [4]int32{snap(ox) - x0, snap(oy) - y0, snap(ox+dw) - snap(ox), snap(oy+dh) - snap(oy)}
}

// objectFitRect is where object-fit and object-position x put content of
// natural size iw×ih in the box at (bx, by), w×h: its origin and size.
func objectFitRect(x *style.Ext, iw, ih, bx, by, w, h float32) (ox, oy, dw, dh float32) {
	dw, dh = w, h
	if x.Fit != style.FitFill && iw > 0 && ih > 0 {
		k := float32(1)
		switch x.Fit {
		case style.FitContain:
			k = min(w/iw, h/ih)
		case style.FitCover:
			k = max(w/iw, h/ih)
		case style.FitScaleDown:
			k = min(w/iw, h/ih, 1)
		}
		dw, dh = iw*k, ih*k
	}
	pos, pct := x.FitPos, x.FitPosPct
	if !x.FitPosSet {
		pos, pct = [2]float32{}, [2]float32{50, 50}
	}
	ox = bx + pos[0] + pct[0]*(w-dw)/100
	oy = by + pos[1] + pct[1]*(h-dh)/100
	return ox, oy, dw, dh
}

// image draws n's image into the content box at (x, y), w×h, or its alt
// text in a light frame when it did not load.
func (e *engine) image(n dom.Ref, s *style.Style, x, y, w, h float32) {
	x0, y0, x1, y1 := snap(x), snap(y), snap(x+w), snap(y+h)
	if x1 <= x0 || y1 <= y0 {
		return
	}
	if root := e.svgImage(n); root != 0 {
		if bg := e.svgStyle(root).Background; bg>>24 != 0 {
			e.list.add(CmdRect, x0, y0, x1-x0, y1-y0, bg, 0)
		}
		// One without a viewBox is laid out at its natural size and
		// scaled to the box, as Chrome draws it.
		c0 := e.list.Cmds.Len()
		vw, vh, _ := e.svgNatural(root)
		if _, ok := e.svgViewBox(root); ok || vw <= 0 || vh <= 0 {
			vw, vh = w, h
		}
		e.svgAt(root, x, y, w, h, vw, vh, true)
		e.markImage(c0)
		// Blink clips an SVG image to the content box's pixels without
		// antialiasing, and the image's paint to its viewport with.
		e.endClipRun(c0, clipRun{
			hard: [4]float32{float32(x0), float32(y0), float32(x1), float32(y1)}, hasHard: true,
			aa: [4]float32{x, y, x + w, y + h}, hasAA: true,
		})
		return
	}
	if ie := e.imageEntry(n); ie != nil && ie.Video {
		e.videoFrame(ie, s, x, y, w, h, x0, y0, x1, y1)
		return
	}
	if ref, img, density := e.loadedAt(n); img != nil {
		bw, bh := x1-x0, y1-y0
		tile := [4]int32{0, 0, bw, bh}
		if s.Ext != 0 {
			tile = e.objectFit(s.X(e.mem), img, density, x, y, w, h, x0, y0)
		}
		lim := [4]int32{max(tile[0], 0), max(tile[1], 0), min(tile[0]+tile[2], bw), min(tile[1]+tile[3], bh)}
		if lim[2] <= lim[0] || lim[3] <= lim[1] {
			return
		}
		cr, round := imageRadii(e.mem, s, bw, bh)
		n0 := e.list.Cmds.Len()
		if !round && tile == [4]int32{0, 0, bw, bh} {
			fill, _ := e.imageLevel(ref, img, tile)
			e.list.add(CmdImage, x0, y0, bw, bh, 0, fill)
			e.boxPen(-1, n0, [4]float32{x, y, x + w, y + h}, [4]int32{x0, y0, x1, y1})
			if b := e.boxOf(n); b >= 0 {
				e.media(n0, b, ref, [4]float32{x, y, x + w, y + h}, [4]float32{x, y, x + w, y + h})
			}
			return
		}
		if sh := e.shapeClip(x0, y0, x1, y1, &cr, 0xffffffff, nil, 0); sh != nil {
			e.fillShape(sh, [4]int32{x0, y0, x1, y1}, ref, img, tile, lim)
			if b := e.boxOf(n); b >= 0 {
				e.media(n0, b, ref, [4]float32{float32(x0 + tile[0]), float32(y0 + tile[1]), float32(x0 + tile[0] + tile[2]), float32(y0 + tile[1] + tile[3])},
					[4]float32{x, y, x + w, y + h})
			}
			if !e.dry {
				if e.imagePens.Cap() == 0 {
					e.imagePens = pagemem.NewVec[imagePen](e.scratch, 4)
				}
				e.imagePens.Push(imagePen{cmd: uint32(n0), n: n, box: [4]float32{x, y, x + w, y + h}})
			}
		}
		return
	}
	if e.doc.Tag(n) == dom.TagVideo {
		return
	}
	if ie := e.imageEntry(n); ie != nil && ie.Loading {
		return
	}
	if alt := e.brokenLabel(n); alt != nil {
		e.drawBrokenIcon(x0, y0)
		e.text(alt, s, x+16, e.brokenBase(s, y, h))
		return
	}
	if w == 16 && h == 16 {
		e.drawBrokenIcon(x0, y0)
		return
	}
	const frame = 0xffc0c0c0
	e.list.add(CmdRect, x0, y0, x1-x0, 1, frame, 0)
	e.list.add(CmdRect, x0, y1-1, x1-x0, 1, frame, 0)
	e.list.add(CmdRect, x0, y0+1, 1, y1-y0-2, frame, 0)
	e.list.add(CmdRect, x1-1, y0+1, 1, y1-y0-2, frame, 0)
	if e.unnamed(n) == noImage {
		return
	}
	c0 := e.list.Cmds.Len()
	e.drawBrokenIcon(x0+2, y0+2)
	e.clip(c0, x+1, y+1, x+w-1, y+h-1)
}

// videoFrame draws the frame of a video element, as VideoPainter has the
// compositor draw it: scaled to the rectangle object-fit and
// object-position give it, snapped to pixels, cut to the content box.
func (e *engine) videoFrame(ie *ImageEntry, s *style.Style, x, y, w, h float32, x0, y0, x1, y1 int32) {
	if ie.Image == 0 {
		return
	}
	tile := [4]int32{0, 0, x1 - x0, y1 - y0}
	if s.Ext != 0 {
		// LayoutVideo::ReplacedContentRectFrom rounds the size first, so
		// that it does not change as the box moves.
		ox, oy, dw, dh := objectFitRect(s.X(e.mem), float32(ie.VideoW), float32(ie.VideoH), x, y, w, h)
		dw, dh = float32(math.Floor(float64(dw)+0.5)), float32(math.Floor(float64(dh)+0.5))
		tile = [4]int32{snap(ox) - x0, snap(oy) - y0, snap(ox+dw) - snap(ox), snap(oy+dh) - snap(oy)}
	}
	if tile[2] <= 0 || tile[3] <= 0 {
		return
	}
	if tile[0] >= 0 && tile[1] >= 0 && tile[0]+tile[2] <= x1-x0 && tile[1]+tile[3] <= y1-y0 {
		e.list.add(CmdImage, x0+tile[0], y0+tile[1], tile[2], tile[3], 0, ie.Image)
		return
	}
	saved := e.list.clip
	k := e.list.Cmds.At(e.list.openClip(uint32(e.xformRec)))
	k.X, k.Y, k.W, k.H = x0, y0, x1-x0, y1-y0
	e.list.add(CmdImage, x0+tile[0], y0+tile[1], tile[2], tile[3], 0, ie.Image)
	e.list.clip = saved
}

// imageRadii are the corners of the content box of an image of style s,
// bw×bh snapped, and whether any is rounded: a rounded image is a shape
// filled with it.
func imageRadii(mem *pagemem.Memory, s *style.Style, bw, bh int32) (cr [4][2]float32, round bool) {
	if s.Ext == 0 {
		return cr, false
	}
	in := borderWidths(s)
	for i, v := range s.Pad {
		in[i] += snap(v)
	}
	r, round := radii(s.X(mem), bw+in[1]+in[3], bh+in[0]+in[2])
	if round {
		cr = insetRadii(&r, in)
	}
	return cr, round
}

// imageLevel is the level of image ref, img, that cc decodes to draw it
// as tile, and the part of it that is the whole image.
func (e *engine) imageLevel(ref pagemem.Ref, img *Image, tile [4]int32) (pagemem.Ref, [4]float32) {
	src := [4]float32{0, 0, float32(img.W), float32(img.H)}
	full := [4]int32{0, 0, int32(img.W), int32(img.H)}
	if m, adj := e.mip(ref, full, [2]float32{float32(tile[2]) / float32(img.W), float32(tile[3]) / float32(img.H)}); m != 0 {
		return m, [4]float32{0, 0, src[2] * adj[0], src[3] * adj[1]}
	}
	return ref, src
}

// fillShape fills shape sh, drawn at box, with image ref, img, drawn as
// tile of it and shown within lim. Where the box cuts the tile, Blink
// draws the part of the image it shows onto that part of the box. A
// rounded box is a clip the image is drawn through.
func (e *engine) fillShape(sh *Shape, box [4]int32, ref pagemem.Ref, img *Image, tile, lim [4]int32) {
	w, h := box[2]-box[0], box[3]-box[1]
	dst := [4]float32{float32(tile[0]), float32(tile[1]), float32(tile[2]), float32(tile[3])}
	src := [4]float32{0, 0, float32(img.W), float32(img.H)}
	if tile[0] < 0 || tile[1] < 0 || tile[0]+tile[2] > w || tile[1]+tile[3] > h {
		in := [4]float32{float32(lim[0]), float32(lim[1]), float32(lim[2] - lim[0]), float32(lim[3] - lim[1])}
		src, dst = mapRect(in, dst, src), in
	}
	sh.Tile, sh.Lim, sh.Img, sh.Src = tile, lim, dst, src
	sh.Fill, sh.FillImage = ref, 1
	sh.Base, sh.BaseFit, sh.Shader, sh.Starts = 0, [4]float32{}, false, 0
	k := [2]float32{dst[2] / src[2], dst[3] / src[3]}
	if m, adj := e.mip(ref, [4]int32{0, 0, int32(img.W), int32(img.H)}, k); m != 0 {
		sh.Base, sh.BaseFit = ref, src
		sh.Fill, sh.Src = m, [4]float32{float32(src[0] * adj[0]), float32(src[1] * adj[1]), float32(src[2] * adj[0]), float32(src[3] * adj[1])}
	}
	if sh.Clip = sh.R != [4][2]float32{}; sh.Clip {
		stroke, inset := e.shapeStroke, e.shapeInset
		e.shapeStroke, e.shapeInset = 0, [4]float32{}
		e.shapeTiles(sh, box[0], box[1], box[2], box[3])
		e.shapeStroke, e.shapeInset = stroke, inset
	}
}

// mapRect is rectangle r (x, y, w, h) of rectangle from mapped onto
// rectangle to, in floats as gfx::MapRect maps it.
func mapRect(r, from, to [4]float32) [4]float32 {
	sx, sy := to[2]/from[2], to[3]/from[3]
	return [4]float32{to[0] + float32((r[0]-from[0])*sx), to[1] + float32((r[1]-from[1])*sy), float32(r[2] * sx), float32(r[3] * sy)}
}

// clipRRect reports whether Blink draws the image of shape sh through
// it, a rounded box, as an antialiased clip.
func clipRRect(sh *Shape) bool {
	return sh.Clip && sh.FillImage != 0 && sh.R != [4][2]float32{} && sh.Rep == 0 && uncut(sh)
}

// imagePen is an image drawn as shape command cmd, for element n with
// content box box: Chrome snaps the box, and the rectangle object-fit
// places the image in, where they end up, so moving it a fraction of a
// pixel may make either a pixel larger or smaller, or move the image a
// pixel in the box.
type imagePen struct {
	cmd uint32
	n   dom.Ref
	box [4]float32
}

// repenImages moves the edges of the images drawn as shapes among
// commands [c0, c1) to where they snap once moved dx right and dy down,
// under a pixel each, and fills those whose size or image's place in
// them changes again.
func (e *engine) repenImages(c0, c1 int, dx, dy float32) {
	ps := e.imagePens.Slice()
	i, _ := slices.BinarySearchFunc(ps, uint32(c0), func(p imagePen, c uint32) int { return cmp.Compare(p.cmd, c) })
	for ; i < len(ps) && ps[i].cmd < uint32(c1); i++ {
		p := &ps[i]
		var d [4]int32
		for k, v := range p.box {
			off := dx
			if k&1 != 0 {
				off = dy
			}
			d[k] = snap(v+off) - snap(v)
			p.box[k] = v + off
		}
		c := e.list.Cmds.At(int(p.cmd))
		c.X, c.Y = c.X+d[0], c.Y+d[1]
		sized := d[2] != d[0] || d[3] != d[1]
		if sized {
			c.W, c.H = max(c.W+d[2]-d[0], 0), max(c.H+d[3]-d[1], 0)
		}
		e.refill(p, c, sized)
	}
}

// refill fills image p, now drawn as c, again where object-fit places
// it, if that moved or if sized.
func (e *engine) refill(p *imagePen, c *Cmd, sized bool) {
	s := e.styleOf(p.n)
	if !sized && s.Ext == 0 {
		return
	}
	ref, img, density := e.loadedAt(p.n)
	if img == nil || c.W <= 0 || c.H <= 0 {
		return
	}
	x0, y0 := snap(p.box[0]), snap(p.box[1])
	tile := [4]int32{0, 0, c.W, c.H}
	if s.Ext != 0 {
		tile = e.objectFit(s.X(e.mem), img, density, p.box[0], p.box[1], p.box[2]-p.box[0], p.box[3]-p.box[1], x0, y0)
	}
	sh := (*Shape)(e.mem.Ptr(c.Mask))
	if !sized && tile == sh.Tile {
		return
	}
	lim := [4]int32{max(tile[0], 0), max(tile[1], 0), min(tile[0]+tile[2], c.W), min(tile[1]+tile[3], c.H)}
	sh.R, _ = imageRadii(e.mem, s, c.W, c.H)
	sh.Tiles, sh.Two, sh.TW, sh.TH = 0, 0, [4]int32{}, [4]int32{}
	e.fillShape(sh, [4]int32{c.X, c.Y, c.X + c.W, c.Y + c.H}, ref, img, tile, lim)
}

// media notes that command c draws image img, of the element whose
// CmdBox record is box, in rectangle r clipped to clip.
func (e *engine) media(c, box int, img pagemem.Ref, r, clip [4]float32) {
	at := e.list.Cmds.At(box)
	x, y := float32(at.X), float32(at.Y)
	e.list.Media.Push(Media{uint32(c), uint32(box), at.Mask, img, [4]float32{r[0] - x, r[1] - y, r[2] - x, r[3] - y},
		[4]float32{clip[0] - x, clip[1] - y, clip[2] - x, clip[3] - y}})
}

// boxOf is the index of the CmdBox record of element n laid out last, -1
// if there is none or boxes are not recorded: replaced content is drawn
// soon after it.
func (e *engine) boxOf(n dom.Ref) int {
	if !e.hits {
		return -1
	}
	for i := e.list.Cmds.Len() - 1; i >= max(e.list.Cmds.Len()-64, 0); i-- {
		if c := e.list.Cmds.At(i); c.Kind == CmdBox && c.Mask == n && c.Color&BoxGenerated == 0 {
			return i
		}
	}
	return -1
}

// brokenBase is the baseline of a broken image's label in its content box
// at y, h tall.
func (e *engine) brokenBase(s *style.Style, y, h float32) float32 {
	a, desc, _ := e.vmetrics(s)
	return y + float32(math.Floor(float64((h-a-desc)/2))) + a
}
