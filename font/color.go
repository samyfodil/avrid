package font

import (
	"math"

	"github.com/samyfodil/avrid/imgdec"
)

// Color bitmap glyphs: PNG images in the CBLC and CBDT tables, in strikes
// of a number of pixels per em, as Noto Color Emoji has its emoji
// (OpenType's CBDT and CBLC). Skia draws them through Fontations
// (SkTypeface_fontations.cpp, src/ports/fontations/src/bitmap.rs).

// bitmapGlyph is a glyph's PNG image in a strike of ppem pixels per em, its
// top left corner bx right of the pen and by above the baseline, and its
// advance, in the strike's pixels.
type bitmapGlyph struct {
	png         []byte
	bx, by, adv float32
	ppem        float32
}

// HasColor reports whether f has color glyphs, as Blink asks Skia
// whether a face has a color table it draws.
func (f *Font) HasColor() bool { return f.cbdt != nil || f.colr != nil || f.sbix != nil }

// bitmap is glyph g's image in the strike Fontations picks for size px:
// the smallest not smaller than px, else the largest. ok is false if
// that strike lacks g or its image is not a PNG.
func (f *Font) bitmap(g uint16, px float32) (bm bitmapGlyph, ok bool) {
	c := f.cblc
	if len(c) < 8 {
		if f.sbix != nil {
			return f.sbixBitmap(g, px)
		}
		return bm, false
	}
	n := int(be.Uint32(c[4:]))
	best := -1
	var bestPPEM float32
	for i := 0; i < n && 8+48*(i+1) <= len(c); i++ {
		ppem := float32(c[8+48*i+45])
		if best < 0 || ppem >= px && ppem < bestPPEM || bestPPEM < px && ppem > bestPPEM {
			best, bestPPEM = i, ppem
		}
	}
	if best < 0 {
		return bm, false
	}
	s := c[8+48*best:]
	if g < be.Uint16(s[40:]) || g > be.Uint16(s[42:]) {
		return bm, false
	}
	arr, count := int(be.Uint32(s)), int(be.Uint32(s[8:]))
	if arr > len(c) || count > (len(c)-arr)/8 {
		return bm, false
	}
	for i := range count {
		e := c[arr+8*i:]
		first, last := be.Uint16(e), be.Uint16(e[2:])
		if g < first || g > last {
			continue
		}
		sub := arr + int(be.Uint32(e[4:]))
		if sub < arr || sub+8 > len(c) {
			return bm, false
		}
		bm, ok = f.bitmapIn(c[sub:], g, first, last)
		bm.ppem = float32(s[45])
		return bm, ok
	}
	return bm, false
}

// bitmapIn is glyph g's image through index subtable h, of glyphs first
// to last.
func (f *Font) bitmapIn(h []byte, g, first, last uint16) (bm bitmapGlyph, ok bool) {
	format, imageFormat, base := be.Uint16(h), be.Uint16(h[2:]), int(be.Uint32(h[4:]))
	k := int(g - first)
	var off, end int
	var big []byte // the big metrics of formats 2 and 5
	switch format {
	case 1:
		if 8+4*(k+2) > len(h) {
			return bm, false
		}
		off, end = int(be.Uint32(h[8+4*k:])), int(be.Uint32(h[12+4*k:]))
	case 3:
		if 8+2*(k+2) > len(h) {
			return bm, false
		}
		off, end = int(be.Uint16(h[8+2*k:])), int(be.Uint16(h[10+2*k:]))
	case 2:
		if len(h) < 20 {
			return bm, false
		}
		size := int(be.Uint32(h[8:]))
		off, end, big = k*size, (k+1)*size, h[12:20]
	case 4:
		if len(h) < 12 {
			return bm, false
		}
		n := int(be.Uint32(h[8:]))
		if n > (len(h)-12)/4-1 {
			return bm, false
		}
		for i := range n {
			if be.Uint16(h[12+4*i:]) == g {
				off, end = int(be.Uint16(h[14+4*i:])), int(be.Uint16(h[18+4*i:]))
				ok = true
				break
			}
		}
		if !ok {
			return bm, false
		}
	case 5:
		if len(h) < 24 {
			return bm, false
		}
		size, n := int(be.Uint32(h[8:])), int(be.Uint32(h[20:]))
		if n > (len(h)-24)/2 {
			return bm, false
		}
		i := 0
		for i < n && be.Uint16(h[24+2*i:]) != g {
			i++
		}
		if i == n {
			return bm, false
		}
		off, end, big = i*size, (i+1)*size, h[12:20]
	default:
		return bm, false
	}
	d := f.cbdt
	if off < 0 || end < off || base < 0 || base > len(d) || end > len(d)-base {
		return bm, false
	}
	img := d[base+off : base+end]
	var data []byte
	switch imageFormat {
	case 17:
		if len(img) < 9 {
			return bm, false
		}
		bm.bx, bm.by, bm.adv = float32(int8(img[2])), float32(int8(img[3])), float32(img[4])
		data = img[9:]
		if n := int(be.Uint32(img[5:])); n <= len(data) {
			data = data[:n]
		}
	case 18:
		if len(img) < 12 {
			return bm, false
		}
		bm.bx, bm.by, bm.adv = float32(int8(img[2])), float32(int8(img[3])), float32(img[4])
		data = img[12:]
		if n := int(be.Uint32(img[8:])); n <= len(data) {
			data = data[:n]
		}
	case 19:
		if len(img) < 4 || big == nil {
			return bm, false
		}
		bm.bx, bm.by, bm.adv = float32(int8(big[2])), float32(int8(big[3])), float32(big[4])
		data = img[4:]
		if n := int(be.Uint32(img)); n <= len(data) {
			data = data[:n]
		}
	default:
		return bm, false
	}
	bm.png = data
	return bm, true
}

// sbixBitmap is glyph g's PNG image in the strike of Apple's sbix table
// picked for size px as bitmap picks one, following one dupe record: its
// bottom left corner is the glyph's origin offset, and it advances by the
// glyph's hmtx advance. ok is false if the strike has no PNG for g.
func (f *Font) sbixBitmap(g uint16, px float32) (bm bitmapGlyph, ok bool) {
	t := f.sbix
	n := int(be.Uint32(t[4:]))
	if n > (len(t)-8)/4 {
		return bm, false
	}
	var s []byte
	var ppem float32
	for i := range n {
		off := int(be.Uint32(t[8+4*i:]))
		if off < 0 || off > len(t)-4 {
			continue
		}
		p := float32(be.Uint16(t[off:]))
		if s == nil || p >= px && p < ppem || ppem < px && p > ppem {
			s, ppem = t[off:], p
		}
	}
	if s == nil || ppem == 0 {
		return bm, false
	}
	for range 2 {
		if int(g) >= f.numGlyphs || 4+4*(int(g)+2) > len(s) {
			return bm, false
		}
		start, end := int(be.Uint32(s[4+4*int(g):])), int(be.Uint32(s[8+4*int(g):]))
		if start < 0 || end > len(s) || end-start < 8 {
			return bm, false
		}
		d := s[start:end]
		switch string(d[4:8]) {
		case "dupe":
			if len(d) < 10 {
				return bm, false
			}
			g = be.Uint16(d[8:])
			continue
		case "png ":
			png := d[8:]
			if len(png) < 24 || string(png[12:16]) != "IHDR" {
				return bm, false
			}
			h := float32(be.Uint32(png[20:]))
			ox, oy := float32(int16(be.Uint16(d))), float32(int16(be.Uint16(d[2:])))
			return bitmapGlyph{png: png, bx: ox, by: oy + h, adv: f.Advance(g) * ppem / f.UnitsPerEm, ppem: ppem}, true
		}
		return bm, false
	}
	return bm, false
}

// bitmapAdvance is the advance of glyph g at size px if it has a color
// bitmap: the bitmap's, scaled from its strike.
func (f *Font) bitmapAdvance(g uint16, px float32) (float32, bool) {
	if f.cblc == nil {
		return 0, false
	}
	bm, ok := f.bitmap(g, px)
	if !ok {
		return 0, false
	}
	return mul(bm.adv, px/bm.ppem), true
}

// colorGlyph is glyph g of f at size px, its pen dx right of a whole
// pixel, if it is a color glyph: a COLR glyph in text color fg and
// palette pal, or a bitmap.
func (c *Cache) colorGlyph(f *Font, g uint16, px, dx float32, fg [4]uint8, pal [][4]uint8) (Glyph, bool) {
	if f.colr != nil {
		if gl, ok := c.renderCOLRv1(f, g, px, dx, fg, pal); ok {
			return gl, true
		}
		if gl, ok := c.renderCOLR(f, g, px, dx, fg, pal); ok {
			return gl, true
		}
	}
	if f.cbdt == nil && f.sbix == nil {
		return Glyph{}, false
	}
	return c.renderBitmap(f, g, px, dx)
}

// alpha is gl's coverage: a color glyph's alpha, as Skia takes the alpha
// of a color glyph a mask filter blurs.
func (c *Cache) alpha(gl Glyph) Glyph {
	if !gl.Color {
		return gl
	}
	n := uint32(gl.W) * uint32(gl.H)
	ref := c.arena.AllocUninit(n, 16)
	a, src := c.mem.Slice(ref, n), c.mem.Slice(gl.Mask, 4*n)
	for i := range a {
		a[i] = src[4*i+3]
	}
	gl.Mask, gl.Color = ref, false
	return gl
}

// renderBitmap draws glyph g's color bitmap at size px, its pen dx right of
// a whole pixel, into premultiplied RGBA, as Skia's scaler draws it: the
// image placed by the strike's metrics, scaled from its strike to px with
// a linear filter between the pixels of the nearest mip level
// (SkSamplingOptions(kLinear, kNearest)), as the legacy bitmap shader
// samples. ok is false if g has no bitmap.
func (c *Cache) renderBitmap(f *Font, g uint16, px, dx float32) (Glyph, bool) {
	bm, ok := f.bitmap(g, px)
	if !ok {
		return Glyph{}, false
	}
	c.scratch.Reset()
	c.images.Reset()
	img, err := imgdec.Decode(bm.png, c.images, c.scratch, maxGlyphArea)
	if err != nil || img.W == 0 || img.H == 0 {
		return Glyph{}, true
	}
	k := px / bm.ppem
	tx := float32(k*bm.bx) + dx
	ty := float32(k * -bm.by)
	w, h := float32(img.W), float32(img.H)
	l, t := math.Floor(float64(tx)), math.Floor(float64(ty))
	r, b := math.Ceil(float64(float32(w*k)+tx)), math.Ceil(float64(float32(h*k)+ty))
	if !(l >= math.MinInt16 && t >= math.MinInt16 && r <= math.MaxInt16 && b <= math.MaxInt16) {
		return Glyph{}, true
	}
	gw, gh := int(r-l), int(b-t)
	if gw <= 0 || gh <= 0 || gw > maxGlyphSide || gh > maxGlyphSide || gw*gh > maxGlyphArea/4 {
		return Glyph{}, true
	}
	ref := c.arena.Alloc(uint32(4*gw*gh), 16)
	out := c.mem.Slice(ref, uint32(4*gw*gh))
	// The canvas maps the image by scale k from (ox, oy) in the glyph's
	// pixels.
	ox, oy := float32(-float32(l)+dx)+mul(k, bm.bx), float32(-float32(t))+mul(k, -bm.by)
	c.sampleBitmap(out, gw, gh, img, k, ox, oy)
	return Glyph{Mask: ref, W: int16(gw), H: int16(gh), Left: int16(l), Top: int16(t), Color: true}, true
}

// sampleBitmap fills the gw×gh premultiplied pixels out with image img
// drawn scaled by k with its origin at (ox, oy): the pixels whose centers
// the drawn image covers, rounded as SkScan::FillRect rounds a rect, each
// sampled through the inverse of the mapping, from the mip level
// SkMipmapAccessor picks, as SkBitmapProcState's ClampX_ClampY_filter_scale
// and Filter_32_opaque do in spans of 127.
func (c *Cache) sampleBitmap(out []byte, gw, gh int, img imgdec.Image, k, ox, oy float32) {
	w, h := int(img.W), int(img.H)
	pix, stride := c.mem.Slice(img.Pix, uint32(img.Stride()*(h+1))), img.Stride()
	inv := 1 / k
	isx, isy, itx, ity := inv, inv, mul(-ox, inv), mul(-oy, inv)
	if level := mipLevel(k); level > 0 {
		pix, stride, w, h = c.mip(pix, stride, w, h, level)
		lx, ly := float32(w)/float32(img.W), float32(h)/float32(img.H)
		isx, isy, itx, ity = mul(lx, isx), mul(ly, isy), mul(lx, itx), mul(ly, ity)
	}
	c.fill(out, gw, gh, pix, stride, w, h, k, ox, oy, isx, itx, isy, ity, float32(img.W), float32(img.H))
}

// mipLevel is the mip level SkMipmapAccessor draws an image scaled by k
// from in nearest mode: SkMipmap::ComputeLevel's log2 of the reduction
// less half a level, rounded.
func mipLevel(k float32) int {
	if !(k < 1 && k > 0) {
		return 0
	}
	l := max(-float32(math.Log2(float64(k)))-0.5, 0)
	return int(math.Floor(float64(l) + 0.5))
}

// mip is level level of the image pix (w×h, rows stride bytes apart), as
// SkMipmap builds its levels: each half the one above, rounded down, a 2×2
// box filtering each pixel from an even side and a 1-2-1 triangle from an
// odd one, rounding down. Its rows hold one pixel more, as imgdec's do.
func (c *Cache) mip(pix []byte, stride, w, h, level int) ([]byte, int, int, int) {
	for range level {
		if w == 1 && h == 1 {
			break
		}
		dw, dh := max(w>>1, 1), max(h>>1, 1)
		ds := 4 * (dw + 1)
		ref := c.images.AllocUninit(uint32(ds*(dh+1)), 4)
		d := c.mem.Slice(ref, uint32(ds*(dh+1)))
		// The pixel at x, y of the level above, its edges repeated.
		at := func(x, y, k int) uint32 { return uint32(pix[min(y, h-1)*stride+4*min(x, w-1)+k]) }
		for y := range dh {
			for x := range dw {
				for k := range 4 {
					var sum uint32
					var shift uint
					cols := func(y int) uint32 {
						switch {
						case w == 1:
							return at(0, y, k)
						case w&1 == 1:
							return at(2*x, y, k) + 2*at(2*x+1, y, k) + at(2*x+2, y, k)
						}
						return at(2*x, y, k) + at(2*x+1, y, k)
					}
					switch {
					case h == 1:
						sum = cols(0)
					case h&1 == 1:
						sum = cols(2*y) + 2*cols(2*y+1) + cols(2*y+2)
						shift = 2
					default:
						sum = cols(2*y) + cols(2*y+1)
						shift = 1
					}
					switch {
					case w == 1:
					case w&1 == 1:
						shift += 2
					default:
						shift++
					}
					d[y*ds+4*x+k] = byte(sum >> shift)
				}
			}
			copy(d[y*ds+4*dw:y*ds+4*dw+4], d[y*ds+4*dw-4:])
		}
		copy(d[dh*ds:], d[(dh-1)*ds:dh*ds])
		pix, stride, w, h = d, ds, dw, dh
	}
	return pix, stride, w, h
}

// fill samples image pix (w×h) into out through the inverse mapping
// x' = x·isx + itx, y' = y·isy + ity, over the pixels the image of
// size iw×ih, drawn by scale k at (ox, oy), covers.
func (c *Cache) fill(out []byte, gw, gh int, pix []byte, stride, w, h int, k, ox, oy, isx, itx, isy, ity, iw, ih float32) {
	round := func(v float32) int { return int(math.Floor(float64(v) + 0.5)) }
	x0, x1 := max(round(ox), 0), min(round(float32(mul(iw, k)+ox)), gw)
	y0, y1 := max(round(oy), 0), min(round(float32(mul(ih, k)+oy)), gh)
	fixed := func(v float32) int64 { return int64(float32(v * (1 << 32))) }
	dx := fixed(isx)
	for y := y0; y < y1; y++ {
		fy := int32((fixed(float32(mul(float32(y)+0.5, isy)+ity)) - 1<<31) >> 16)
		yA, yB := min(max(int(fy>>16), 0), h-1), min(max(int((fy+1<<16)>>16), 0), h-1)
		wy := uint32(fy>>12) & 15
		rowA, rowB := pix[yA*stride:], pix[yB*stride:]
		for s0 := x0; s0 < x1; s0 += 127 {
			fx := fixed(float32(mul(float32(s0)+0.5, isx)+itx)) - 1<<31
			for x := s0; x < min(s0+127, x1); x++ {
				f := int32(fx >> 16)
				xA, xB := min(max(int(f>>16), 0), w-1), min(max(int((f+1<<16)>>16), 0), w-1)
				wx := uint32(f>>12) & 15
				o := out[4*(y*gw+x):]
				for ch := range 4 {
					top := uint32(rowA[4*xA+ch])*(16-wx) + uint32(rowA[4*xB+ch])*wx
					bot := uint32(rowB[4*xA+ch])*(16-wx) + uint32(rowB[4*xB+ch])*wx
					o[ch] = byte((top*(16-wy) + bot*wy) >> 8)
				}
				fx += dx
			}
		}
	}
}
