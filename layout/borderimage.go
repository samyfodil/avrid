package layout

import (
	"math"
	"unsafe"

	kernels "github.com/samyfodil/avrid/kern"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/style"
)

// borderImage paints ex's border-image for the border box [x0, x1)×[y0,
// y1), unsnapped, with border widths bw, as Blink's NinePieceImagePainter
// paints it:
// the image's nine pieces, sliced by border-image-slice, onto the border
// image area, the box grown by border-image-outset, cut by
// border-image-width, the edges and the middle tiled by
// border-image-repeat. It reports false where the borders paint instead:
// the box has no image, or it failed to load. An image still loading
// paints nothing, as in Chrome; so does an SVG image.
func (e *engine) borderImage(ex *style.Ext, x0, y0, x1, y1 float32, bw [4]int32) bool {
	b := &ex.BorderImage
	if b.Source == 0 {
		return false
	}
	img, stops := style.GetImage(e.mem, b.Source)
	var out [4]float32
	for i := range 4 {
		out[i] = b.Outset[i]
		if b.OutsetNum&(1<<i) != 0 {
			out[i] *= float32(bw[i])
		}
	}
	a := [4]int32{snap(x0 - out[3]), snap(y0 - out[0]), snap(x1 + out[1]), snap(y1 + out[2])}
	aw, ah := a[2]-a[0], a[3]-a[1]
	var pix, grad pagemem.Ref
	iw, ih := float32(aw), float32(ah)
	switch img.Kind {
	case style.ImageURL:
		ent := e.bgEntry(b.Source)
		switch {
		case ent == nil:
			return false
		case ent.Loading:
			return true
		case ent.Image == 0:
			return ent.SVG != 0
		}
		pix = ent.Image
		im := (*Image)(e.mem.Ptr(pix))
		iw, ih = float32(im.W), float32(im.H)
	case style.ImageLinear, style.ImageRadial, style.ImageConic:
		if aw <= 0 || ah <= 0 {
			return true
		}
		grad = e.gradient(b.Source, img, stops, float32(aw), float32(ah))
	default:
		return false
	}
	if aw <= 0 || ah <= 0 || iw <= 0 || ih <= 0 {
		return true
	}
	// The slices in the image and the widths in the area, top, right,
	// bottom, left, as Blink's NinePieceImageGrid makes them.
	var sl [4]float32
	var wd [4]int32
	for i := range 4 {
		ext, box := ih, ah
		if i&1 == 1 {
			ext, box = iw, aw
		}
		v := b.Slice[i]
		if b.SlicePct&(1<<i) != 0 {
			v = float32(ext*v) / 100
		}
		// Blink rounds it to a LayoutUnit.
		sl[i] = float32(math.Round(float64(min(v, ext)*64))) / 64
		switch {
		case b.WidthAuto&(1<<i) != 0:
			wd[i] = snap(sl[i])
		case b.WidthNum&(1<<i) != 0:
			wd[i] = snap(float32(b.Width[i] * float32(bw[i])))
		default:
			wd[i] = snap(b.Width[i] + float32(b.WidthPct[i]*float32(box))/100)
		}
	}
	f := math.Inf(1)
	if s := wd[1] + wd[3]; s > 0 {
		f = float64(aw) / float64(s)
	}
	if s := wd[0] + wd[2]; s > 0 {
		f = min(f, float64(ah)/float64(s))
	}
	if f < 1 {
		for i := range wd {
			wd[i] = int32(float64(wd[i]) * f)
		}
	}
	draws := func(i int) bool { return sl[i] > 0 && wd[i] > 0 }
	scale := func(i int) float32 { return float32(wd[i]) / sl[i] }
	sw, sh := iw-(sl[1]+sl[3]), ih-(sl[0]+sl[2])
	dw, dh := aw-wd[1]-wd[3], ah-wd[0]-wd[2]
	piece := func(src [4]float32, dst [4]int32, h, v uint8, k [2]float32) {
		if h == style.ImageStretch && v == style.ImageStretch {
			e.imagePiece(pix, grad, src, [4]float32{float32(dst[0]), float32(dst[1]), float32(dst[2]), float32(dst[3])}, dst)
			return
		}
		e.imageTiles(pix, grad, src, dst, [2]uint8{h, v}, k)
	}
	st := uint8(style.ImageStretch)
	if draws(0) && draws(3) {
		piece([4]float32{0, 0, sl[3], sl[0]}, [4]int32{a[0], a[1], wd[3], wd[0]}, st, st, [2]float32{})
	}
	if draws(2) && draws(3) {
		piece([4]float32{0, ih - sl[2], sl[3], sl[2]}, [4]int32{a[0], a[3] - wd[2], wd[3], wd[2]}, st, st, [2]float32{})
	}
	if draws(3) && sh > 0 && dh > 0 {
		piece([4]float32{0, sl[0], sl[3], sh}, [4]int32{a[0], a[1] + wd[0], wd[3], dh}, st, b.Repeat[1], [2]float32{scale(3), scale(3)})
	}
	if draws(0) && draws(1) {
		piece([4]float32{iw - sl[1], 0, sl[1], sl[0]}, [4]int32{a[2] - wd[1], a[1], wd[1], wd[0]}, st, st, [2]float32{})
	}
	if draws(2) && draws(1) {
		piece([4]float32{iw - sl[1], ih - sl[2], sl[1], sl[2]}, [4]int32{a[2] - wd[1], a[3] - wd[2], wd[1], wd[2]}, st, st, [2]float32{})
	}
	if draws(1) && sh > 0 && dh > 0 {
		piece([4]float32{iw - sl[1], sl[0], sl[1], sh}, [4]int32{a[2] - wd[1], a[1] + wd[0], wd[1], dh}, st, b.Repeat[1], [2]float32{scale(1), scale(1)})
	}
	if draws(0) && sw > 0 && dw > 0 {
		piece([4]float32{sl[3], 0, sw, sl[0]}, [4]int32{a[0] + wd[3], a[1], dw, wd[0]}, b.Repeat[0], st, [2]float32{scale(0), scale(0)})
	}
	if draws(2) && sw > 0 && dw > 0 {
		piece([4]float32{sl[3], ih - sl[2], sw, sl[2]}, [4]int32{a[0] + wd[3], a[3] - wd[2], dw, wd[2]}, b.Repeat[0], st, [2]float32{scale(2), scale(2)})
	}
	if b.Fill && sw > 0 && sh > 0 && dw > 0 && dh > 0 {
		k := [2]float32{1, 1}
		switch {
		case draws(0):
			k[0] = scale(0)
		case draws(2):
			k[0] = scale(2)
		}
		switch {
		case draws(3):
			k[1] = scale(3)
		case draws(1):
			k[1] = scale(1)
		}
		if b.Repeat[0] == style.ImageStretch {
			k[0] = float32(dw) / sw
		}
		if b.Repeat[1] == style.ImageStretch {
			k[1] = float32(dh) / sh
		}
		piece([4]float32{sl[3], sl[0], sw, sh}, [4]int32{a[0] + wd[3], a[1] + wd[0], dw, dh}, b.Repeat[0], b.Repeat[1], k)
	}
	return true
}

// imageTiles draws the part src of image pix, or of gradient grad, onto
// dst (x, y, w, h) in tiles by rules, scaled by k, as Blink's
// DrawImageTiled draws a border image's piece.
func (e *engine) imageTiles(pix, grad pagemem.Ref, src [4]float32, dst [4]int32, rules [2]uint8, k [2]float32) {
	// Each axis's scale, the canvas's point the image's origin is drawn
	// at, and the spacing between tiles, as NinePieceImagePainter
	// computes them.
	var scale, phase, space [2]float32
	for a := range 2 {
		ext, sext := float32(dst[a+2]), float32(src[a+2]*k[a])
		f, p := float32(1), float32(0)
		switch rules[a] {
		case style.ImageRound:
			n := max(1, float32(math.Round(float64(ext/sext))))
			f = ext / float32(sext*n)
		case style.ImageRepeat:
			p = (ext - sext) / 2
		case style.ImageSpace:
			n := float32(math.Floor(float64(ext / sext)))
			if n == 0 {
				return
			}
			space[a] = (ext - float32(sext*n)) / (n + 1)
			p = space[a]
		}
		scale[a] = float32(k[a] * f)
		phase[a] = float32(dst[a]) + (p - float32(src[a]*scale[a]))
	}
	clip := [4]int32{dst[0], dst[1], dst[0] + dst[2], dst[1] + dst[3]}
	if pix != 0 {
		e.pictureTiles(pix, src, clip, paintArea{clip: clip, lim: clip}, scale, phase, space, false)
		return
	}
	e.gradientTiles(grad, src, paintArea{clip: clip, lim: clip}, scale, phase, space)
}

// imagePiece draws the part src of image pix, or of gradient grad, onto
// the rectangle at (x, y, w, h), within clip (x, y, w, h), as Skia's
// drawImageRect draws an image with a strict source, and Blink a part of
// a gradient: its geometry mapped from src to at.
func (e *engine) imagePiece(pix, grad pagemem.Ref, src, at [4]float32, clip [4]int32) {
	if clip[2] <= 0 || clip[3] <= 0 || src[2] <= 0 || src[3] <= 0 {
		return
	}
	var none [4][2]float32
	sh := e.shapeClip(clip[0], clip[1], clip[0]+clip[2], clip[1]+clip[3], &none, 0xffffffff, nil, 0)
	if sh == nil {
		return
	}
	sh.Lim = [4]int32{0, 0, clip[2], clip[3]}
	kx, ky := at[2]/src[2], at[3]/src[3]
	// The part of src the clip shows.
	s := [4]float32{src[0] + (float32(clip[0])-at[0])/kx, src[1] + (float32(clip[1])-at[1])/ky, float32(clip[2]) / kx, float32(clip[3]) / ky}
	if grad != 0 {
		g := e.frame.AllocUninit(uint32(unsafe.Sizeof(Gradient{})), 4)
		gr := (*Gradient)(e.mem.Ptr(g))
		*gr = *(*Gradient)(e.mem.Ptr(grad))
		sh.Fill = g
		sh.Tile = [4]int32{0, 0, clip[2], clip[3]}
		if gr.Skia != 0 {
			// SkMatrix::RectToRect from src to at, the canvas's origin
			// the gradient's.
			var m [4]float32
			for a := range 2 {
				m[a] = ((at[a] + at[a+2]) - at[a]) / ((src[a] + src[a+2]) - src[a])
				m[a+2] = at[a] - float32(src[a]*m[a])
			}
			gr.Piece = m
			sh.Tile[0], sh.Tile[1] = -clip[0], -clip[1]
			return
		}
		mapGradient(gr, s[0], s[1], kx, ky)
		return
	}
	im := (*Image)(e.mem.Ptr(pix))
	sh.Fill, sh.FillImage, sh.Rep = pix, 1, 0
	sh.Img = [4]float32{0, 0, float32(clip[2]), float32(clip[3])}
	r := snapSource(s)
	sh.Src = r
	x0, y0 := max(int32(math.Floor(float64(r[0]))), 0), max(int32(math.Floor(float64(r[1]))), 0)
	x1 := min(int32(math.Ceil(float64(r[0]+r[2]))), int32(im.W))
	y1 := min(int32(math.Ceil(float64(r[1]+r[3]))), int32(im.H))
	if x1 <= x0 || y1 <= y0 {
		return
	}
	k := [2]float32{sh.Img[2] / r[2], sh.Img[3] / r[3]}
	if ref, adj := e.mip(pix, [4]int32{x0, y0, x1 - x0, y1 - y0}, k); ref != 0 {
		sh.Fill = ref
		l, t := r[0]-float32(x0), r[1]-float32(y0)
		rr, b := (r[0]+r[2])-float32(x0), (r[1]+r[3])-float32(y0)
		sh.Src = [4]float32{float32(l * adj[0]), float32(t * adj[1]), float32((rr - l) * adj[0]), float32((b - t) * adj[1])}
	}
}

// mapGradient makes g, a radial gradient Skia does not map laid out in an
// image, draw the image's point (sx, sy) at its origin, scaled by kx, ky:
// what Blink draws a part of a gradient's image with.
func mapGradient(g *Gradient, sx, sy, kx, ky float32) {
	g.P[0], g.P[1] = (g.P[0]-sx)*kx, (g.P[1]-sy)*ky
	g.P[2], g.P[3] = g.P[2]*kx, g.P[3]*ky
}

// pictureTiles draws the part src of image pix in tiles within area,
// painting dest (x0, y0, x1, y1), scaled by scale, from phase, spaced
// apart by space, as Blink's CreatePatternShader draws an image's part:
// it records drawing that part, strictly, into a tile with the spacing,
// and Skia's picture shader draws the recording, scaled, into an image of
// whole pixels it then samples, in floats with highp (see tileBitmap).
func (e *engine) pictureTiles(pix pagemem.Ref, src [4]float32, dest [4]int32, area paintArea, scale, phase, space [2]float32, highp bool) {
	sub := [4]int32{int32(math.Floor(float64(src[0]))), int32(math.Floor(float64(src[1])))}
	sub[2] = int32(math.Ceil(float64(src[0]+src[2]))) - sub[0]
	sub[3] = int32(math.Ceil(float64(src[1]+src[3]))) - sub[1]
	im := (*Image)(e.mem.Ptr(pix))
	if sub[0] < 0 || sub[1] < 0 || sub[2] <= 0 || sub[3] <= 0 || sub[0]+sub[2] > int32(im.W) || sub[1]+sub[3] > int32(im.H) {
		return
	}
	if space == [2]float32{} && sub == [4]int32{0, 0, int32(im.W), int32(im.H)} {
		// The whole image, unspaced, is Skia's image shader's tile.
		if sh := e.shaderTiles(pix, sub, dest, area, scale, phase, space, [2]float32{1, 1}); sh != nil {
			e.legacyTiles(sh, im)
		}
		return
	}
	// The tile, in the image's pixels and in the canvas's, and the image
	// it is drawn into.
	var tile, dev, k [2]float32
	var size [2]int32
	for a := range 2 {
		tile[a] = float32(sub[a+2]) + space[a]/scale[a]
		dev[a] = tile[a] * scale[a]
		size[a] = int32(math.Ceil(float64(dev[a])))
		if size[a] <= 0 || size[a] > 4096 {
			return
		}
		k[a] = float32(size[a]) / tile[a]
	}
	e.shaderTiles(e.tileBitmap(pix, sub, size, [2]float32{float32(sub[2]) * k[0], float32(sub[3]) * k[1]}, highp), sub, dest, area, scale, phase, space, k)
}

// shaderTiles draws bmp, the tile of the part sub of an image, within
// area as Blink's Image::DrawPattern places it to paint dest: at the
// canvas's point the part's origin scales to from phase, repeated along
// an axis unless dest is within the tile there, as its ComputeTileMode
// says. It returns the shape it drew, or nil.
func (e *engine) shaderTiles(bmp pagemem.Ref, sub, dest [4]int32, area paintArea, scale, phase, space, k [2]float32) *Shape {
	var at, dev [2]float32
	var rep uint32
	for a := range 2 {
		at[a] = float32(float32(sub[a])*scale[a]) + phase[a]
		dev[a] = float32(float32(sub[a+2])*scale[a]) + space[a]
		if float32(dest[a]) < at[a] || float32(dest[a+2]) > at[a]+dev[a] {
			rep |= 1 << a
		}
	}
	return e.repeatTile(bmp, area, at, dev, scale, k, rep)
}

// legacyTiles has sh, image im's tiles as shaderTiles draws the whole
// image, sampled as cc and Skia sample an image shader's image: from the
// mip level cc's decode cache makes for the scale, by Skia's legacy
// bitmap shader where it repeats both ways, as imageAt draws a
// background's tiles, or neither, as wholeImage has a shader fill a box.
// With one tile mode each way, Skia's raster pipeline samples it in
// floats, as sh does.
func (e *engine) legacyTiles(sh *Shape, im *Image) {
	switch sh.Rep &^ RepFloat {
	case 3:
		sh.Rep = 3
		if ref, adj := e.mip(sh.Fill, [4]int32{0, 0, int32(im.W), int32(im.H)}, sh.Scale); ref != 0 {
			sh.Base, sh.BaseFit = sh.Fill, [4]float32{sh.Scale[0], sh.Scale[1]}
			sh.Fill = ref
			sh.Scale = [2]float32{float32(sh.Scale[0] * (1 / adj[0])), float32(sh.Scale[1] * (1 / adj[1]))}
		}
	case 0:
		sh.Rep, sh.Src = 0, [4]float32{0, 0, float32(im.W), float32(im.H)}
		e.wholeImage(sh)
	}
}

// gradientTiles draws the part src of gradient grad's image in tiles as
// pictureTiles draws an image's, as Blink's GeneratedImage::DrawPattern
// draws one: its tile is src with the spacing added unscaled, which cc
// records drawing the gradient over src into, antialiased.
func (e *engine) gradientTiles(grad pagemem.Ref, src [4]float32, area paintArea, scale, phase, space [2]float32) {
	ref := e.frame.AllocUninit(uint32(unsafe.Sizeof(Gradient{})), 4)
	g := (*Gradient)(e.mem.Ptr(ref))
	*g = *(*Gradient)(e.mem.Ptr(grad))
	var dev, d, k, at [2]float32
	var size [2]int32
	for a := range 2 {
		tile := (src[a] + (src[a+2] + space[a])) - src[a]
		dev[a] = scale[a] * tile
		size[a] = int32(math.Ceil(float64(dev[a])))
		if size[a] <= 0 || size[a] > 4096 {
			return
		}
		k[a] = float32(size[a]) / tile
		g.Piece[a], g.Piece[a+2] = k[a], float32(k[a]*-src[a])
		d[a] = float32((src[a]+src[a+2])*k[a]) + g.Piece[a+2]
		at[a] = float32(scale[a]*src[a]) + phase[a]
	}
	if sh := e.repeatTile(e.gradientBitmap(g, size, d), area, at, dev, scale, k, 3); sh != nil {
		sh.Grad, sh.GradSrc, sh.GradFit = grad, src, [4]float32{scale[0], scale[1], space[0], space[1]}
	}
}

// paintArea is where repeatTile draws: in clip (x0, y0, x1, y1), with
// corner radii cr if not nil, only its part lim.
type paintArea struct {
	clip, lim [4]int32
	cr        *[4][2]float32
}

// repeatTile draws a tile's image bmp within area, its origin at at and
// each tile dev in the canvas, repeated along the axes of bits rep,
// through the matrix Skia composes: the tile scaled by scale, the image
// by the inverse of k, the image's pixels to the tile's.
func (e *engine) repeatTile(bmp pagemem.Ref, area paintArea, at, dev, scale, k [2]float32, rep uint32) *Shape {
	clip, lim, cr := area.clip, area.lim, area.cr
	if cr == nil {
		cr = &[4][2]float32{}
	}
	sh := e.shapeClip(clip[0], clip[1], clip[2], clip[3], cr, 0xffffffff, nil, 0)
	if sh == nil {
		return nil
	}
	sh.Lim = [4]int32{lim[0] - clip[0], lim[1] - clip[1], lim[2] - clip[0], lim[3] - clip[1]}
	sh.Fill, sh.FillImage, sh.Rep = bmp, 1, rep|RepFloat
	sh.Img = [4]float32{at[0] - float32(clip[0]), at[1] - float32(clip[1]), dev[0], dev[1]}
	sh.Scale = [2]float32{float32(scale[0] * (1 / k[0])), float32(scale[1] * (1 / k[1]))}
	return sh
}

// coverage is pixel i's coverage in 256ths along an axis an antialiased
// rectangle covers from 0 to c, in 24.8.
func coverage(i int, c int32) uint32 {
	switch {
	case int32(i) < c>>8:
		return 256
	case int32(i) == c>>8:
		return uint32(c & 0xff)
	}
	return 0
}

// edges are a rectangle's edge d in 24.8, as Skia's antialiased fill
// takes it from 16.16.
func edges(d [2]float32) [2]int32 {
	return [2]int32{(int32(d[0]*65536) + 0x80) >> 8, (int32(d[1]*65536) + 0x80) >> 8}
}

// gradientBitmap is the image of size whole pixels Skia's picture shader
// draws a gradient's tile into: g, mapped by its Piece, filling the
// rectangle from the origin to d, antialiased, dithered at the image's
// pixels, each partly covered pixel scaled by its coverage.
func (e *engine) gradientBitmap(g *Gradient, size [2]int32, d [2]float32) pagemem.Ref {
	w, h := int(size[0]), int(size[1])
	os := 4 * (w + 1)
	ref := e.frame.Alloc(uint32(os*(h+1)), 4)
	out := e.mem.Slice(ref, uint32(os*(h+1)))
	cover := edges(d)
	for y := range h {
		cy := coverage(y, cover[1])
		if cy == 0 {
			break
		}
		row := out[y*os:]
		for x := range w {
			cx := coverage(x, cover[0])
			if cx == 0 {
				break
			}
			c := g.Float(g.tileT(x, y), x, y)
			if a := cx * cy >> 8; a < 256 {
				k := float32(a) * (1.0 / 255)
				for ch := range c {
					c[ch] = float32(c[ch] * k)
				}
			}
			for ch := range c {
				row[4*x+ch] = byte(Unorm(c[ch]))
			}
		}
		copy(row[4*w:4*w+4], row[4*w-4:4*w])
	}
	return e.tileImage(ref, out, w, h)
}

// tileImage is the image record of a tile's pixels out, w×h, its last row
// repeated past it.
func (e *engine) tileImage(ref pagemem.Ref, out []byte, w, h int) pagemem.Ref {
	os := 4 * (w + 1)
	copy(out[h*os:], out[(h-1)*os:h*os])
	rec := e.frame.Alloc(uint32(unsafe.Sizeof(Image{})), 4)
	*(*Image)(e.mem.Ptr(rec)) = Image{Pix: ref, W: uint32(w), H: uint32(h)}
	return rec
}

// tileBitmap is the image of size whole pixels Skia's picture shader
// draws a tile into: the part sub (x, y, w, h) of image pix drawn by
// drawImageRect, strictly, onto the rectangle from the origin to d,
// antialiased, each partly covered pixel, from the rectangle's edges in
// 24.8, scaled by its coverage: with highp, as Chrome draws a background
// image's tile, sampled in floats (see highpSample); else as it draws a
// border image's, by the lowp bilerp_clamp_8888 stage, a partly covered
// pixel lerped from transparent.
func (e *engine) tileBitmap(pix pagemem.Ref, sub [4]int32, size [2]int32, d [2]float32, highp bool) pagemem.Ref {
	src := (*Image)(e.mem.Ptr(pix))
	e.list.Copied = e.list.Copied || !src.Kept
	w, h := int(size[0]), int(size[1])
	stride, os := 4*(int(src.W)+1), 4*(w+1)
	in := e.mem.Slice(src.Pix, uint32(stride*(int(src.H)+1)))
	ref := e.frame.Alloc(uint32(os*(h+1)), 4)
	out := e.mem.Slice(ref, uint32(os*(h+1)))
	var inv [2]float32
	for a := range 2 {
		inv[a] = 1 / float32(float32(d[a])/float32(sub[a+2]))
	}
	cover := edges(d)
	clampTo := func(i int, off, n int32) int { return int(off + min(max(int32(i), 0), n-1)) }
	for y := range h {
		cy := coverage(y, cover[1])
		if cy == 0 {
			break
		}
		v := kernels.FMA32(float32(y)+0.5, inv[1], 0)
		sy, ty := kernels.LowpCoord(v)
		rowA, rowB := in[clampTo(sy, sub[1], sub[3])*stride:], in[clampTo(sy+1, sub[1], sub[3])*stride:]
		row := out[y*os:]
		for x := range w {
			cx := coverage(x, cover[0])
			if cx == 0 {
				break
			}
			u, p, c := kernels.FMA32(float32(x)+0.5, inv[0], 0), row[4*x:4*x+4], cx*cy>>8
			if highp {
				highpSample(p, in, stride, sub, u, v, c)
				continue
			}
			sx, t := kernels.LowpCoord(u)
			a, b := 4*clampTo(sx, sub[0], sub[2]), 4*clampTo(sx+1, sub[0], sub[2])
			for ch := range 4 {
				top := kernels.LowpLerpX(uint16(rowA[a+ch]), uint16(rowA[b+ch]), t)
				bot := kernels.LowpLerpX(uint16(rowB[a+ch]), uint16(rowB[b+ch]), t)
				p[ch] = byte(kernels.LowpLerpY(top, bot, ty))
			}
			if c < 256 {
				for ch := range 4 {
					p[ch] = byte((uint32(p[ch])*c + 255) >> 8)
				}
			}
		}
		copy(row[4*w:4*w+4], row[4*w-4:4*w])
	}
	return e.tileImage(ref, out, w, h)
}

// highpSample sets p to the part sub (x, y, w, h) of image pixels in, rows
// stride bytes apart, sampled at (u, v) as Skia's highp bilinear stages
// sample it, clamped to the part, and scaled by coverage c in 256ths in
// floats unless it is whole.
func highpSample(p, in []byte, stride int, sub [4]int32, u, v float32, c uint32) {
	at := func(f float32, off, n int32) int {
		return int(off + min(max(int32(math.Floor(float64(f))), 0), n-1))
	}
	fx, fy := u+0.5, v+0.5
	fx, fy = fx-float32(math.Floor(float64(fx))), fy-float32(math.Floor(float64(fy)))
	wx, wy := [2]float32{1 - fx, fx}, [2]float32{1 - fy, fy}
	xs := [2]int{4 * at(u-0.5, sub[0], sub[2]), 4 * at(u+0.5, sub[0], sub[2])}
	ys := [2]int{at(v-0.5, sub[1], sub[3]) * stride, at(v+0.5, sub[1], sub[3]) * stride}
	var s [4]float32
	for j := range 2 {
		for k := range 2 {
			wt := wx[k] * wy[j]
			for ch := range 4 {
				s[ch] = kernels.FMA32(wt, float32(in[ys[j]+xs[k]+ch])*(1/255.0), s[ch])
			}
		}
	}
	if c < 256 {
		k := float32(c) * (1 / 255.0)
		for ch := range s {
			s[ch] *= k
		}
	}
	for ch := range 4 {
		p[ch] = byte(math.RoundToEven(float64(s[ch] * 255)))
	}
}

// tileT is g's position at pixel (x, y) of the bitmap of a tile, which
// g's Piece maps the gradient's image to; a radial gradient Skia does not
// draw (see Gradient.Skia) is measured from its center in its radii.
func (g *Gradient) tileT(x, y int) float32 {
	if g.Skia != 0 {
		return g.SkiaT(x, y, 0, 0, 0, 0)
	}
	u := (float32(x) + 0.5 - g.Piece[2]) / g.Piece[0]
	v := (float32(y) + 0.5 - g.Piece[3]) / g.Piece[1]
	rx, ry := (u-g.P[0])/g.P[2], (v-g.P[1])/g.P[3]
	return float32(math.Sqrt(float64(float32(rx*rx) + float32(ry*ry))))
}
