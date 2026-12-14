package layout

import (
	"math"

	"github.com/samyfodil/avrid/dom"
)

// svgImageEl draws SVG <image> c, drawn under ct at opacity alpha: the
// raster image it loaded, fitted into its x, y, width and height as its
// preserveAspectRatio says (SVGImagePainter), where ct keeps to the axes
// without flipping them.
func (e *engine) svgImageEl(c dom.Ref, ct svgXform, alpha, vw, vh float32) {
	ref, img := e.loaded(c)
	if img == nil || img.W == 0 || img.H == 0 || alpha <= 0 || !ct.axes() || !(ct.a > 0 && ct.d > 0) {
		return
	}
	iw, ih := float32(img.W), float32(img.H)
	size := func(name string, base float32) (float32, bool) {
		v, has := e.doc.Attr(c, name)
		if !has || string(trimSpaces(v)) == "auto" {
			return 0, false
		}
		f, ok := e.svgLenOK(c, name, base)
		return f, ok
	}
	w, hasW := size("width", vw)
	h, hasH := size("height", vh)
	switch {
	case !hasW && !hasH:
		w, h = iw, ih
	case !hasW:
		w = h * iw / ih
	case !hasH:
		h = w * ih / iw
	}
	if !(w > 0 && h > 0) {
		return
	}
	x, y := e.svgLen(c, "x", vw), e.svgLen(c, "y", vh)
	// The image's part src is drawn onto the rectangle (dx, dy, dw, dh).
	dx, dy, dw, dh := x, y, w, h
	src := [4]float32{0, 0, iw, ih}
	if ax, ay, slice := e.svgAspect(c); ax >= 0 {
		s := min(w/iw, h/ih)
		if slice {
			s = max(w/iw, h/ih)
			src[2], src[3] = w/s, h/s
			src[0] = mul(iw-src[2], float32(ax)) / 2
			src[1] = mul(ih-src[3], float32(ay)) / 2
		} else {
			dw, dh = mul(iw, s), mul(ih, s)
			dx += mul(w-dw, float32(ax)) / 2
			dy += mul(h-dh, float32(ay)) / 2
		}
	}
	d := [4]float32{ct.x(dx), ct.y(dy), ct.x(dx + dw), ct.y(dy + dh)}
	b := e.svgBounds
	x0, y0 := int32(math.Floor(float64(max(d[0], b[0])))), int32(math.Floor(float64(max(d[1], b[1]))))
	x1, y1 := int32(math.Ceil(float64(min(d[2], b[2])))), int32(math.Ceil(float64(min(d[3], b[3]))))
	if x1 <= x0 || y1 <= y0 {
		return
	}
	key := e.list.key
	if alpha < 1 {
		g := e.newGroup(key/nPhases, uint8(key%nPhases), 0, uint8(min(max(math.Round(float64(alpha)*255), 0), 255)), false)
		e.list.setKey(g*nPhases + phaseInline)
	}
	whole := func(v float32) bool { return v == float32(math.Floor(float64(v))) }
	// Chrome antialiases the edges of an image drawn off whole pixels:
	// here it goes in a layer cut by the coverage of its rectangle.
	cut := e.svgClip.ok || !whole(d[0]) || !whole(d[1]) || !whole(d[2]) || !whole(d[3])
	var rec int
	var rkey uint32
	if cut {
		rec, rkey = e.svgLayerStart()
	}
	base, fit := ref, src
	if m, adj := e.mip(ref, [4]int32{0, 0, int32(img.W), int32(img.H)}, [2]float32{(d[2] - d[0]) / src[2], (d[3] - d[1]) / src[3]}); m != 0 {
		ref = m
		src = [4]float32{float32(src[0] * adj[0]), float32(src[1] * adj[1]), float32(src[2] * adj[0]), float32(src[3] * adj[1])}
	}
	bw, bh := x1-x0, y1-y0
	if !cut && src == [4]float32{0, 0, iw, ih} && d == [4]float32{float32(x0), float32(y0), float32(x1), float32(y1)} {
		e.list.add(CmdImage, x0, y0, bw, bh, 0, ref)
	} else if sh := e.shapeClip(x0, y0, x1, y1, &[4][2]float32{}, 0xffffffff, nil, 0); sh != nil {
		sh.Tile, sh.Lim = [4]int32{0, 0, bw, bh}, [4]int32{0, 0, bw, bh}
		sh.Img = [4]float32{d[0] - float32(x0), d[1] - float32(y0), d[2] - d[0], d[3] - d[1]}
		sh.Src = src
		sh.Fill, sh.FillImage = ref, 1
		if ref != base {
			sh.Base, sh.BaseFit = base, fit
		}
	}
	if cut {
		xf := e.svgLayerEnd(rec, rkey)
		mrec, mkey := e.svgLayerStart()
		if m := e.antiRect(d, x0, y0, x1, y1); m.ok {
			if e.svgClip.ok {
				e.svgApplyClip(m, e.svgClip)
			}
			e.list.add(CmdMask, m.x, m.y, m.w, m.h, 0xff000000, m.ref)
		}
		mx := e.svgLayerEnd(mrec, mkey)
		mx.MaskKind = MaskAlpha
		xf.MaskBy = e.list.Cmds.At(mrec).Mask
	}
	e.list.setKey(key)
}

// antiRect is the coverage, in the pixels x0, y0 to x1, y1, of rectangle
// r (x0, y0, x1, y1) as SkScan::AntiFillRect covers it: its edges in
// 1/256 of a pixel, each partial row and column scaled by its fraction.
func (e *engine) antiRect(r [4]float32, x0, y0, x1, y1 int32) svgMask {
	w, h := x1-x0, y1-y0
	if w <= 0 || h <= 0 || int64(w)*int64(h) > svgMaxArea {
		return svgMask{}
	}
	dot8 := func(v float32) int32 { return int32((int64(float64(v)*65536) + 0x80) >> 8) }
	L, T, R, B := dot8(r[0])-x0<<8, dot8(r[1])-y0<<8, dot8(r[2])-x0<<8, dot8(r[3])-y0<<8
	L, T, R, B = max(L, 0), max(T, 0), min(R, w<<8), min(B, h<<8)
	m := svgMask{ref: e.frame.Alloc(uint32(w*h), 16), x: x0, y: y0, w: w, h: h, ok: true}
	if L >= R || T >= B {
		return m
	}
	cov := e.mem.Slice(m.ref, uint32(w*h))
	put := func(x, y, a int32) {
		cov[y*w+x] = uint8(min(a, 255))
	}
	row := func(y, a int32) {
		if L>>8 == (R-1)>>8 {
			put(L>>8, y, a*(R-L)>>8)
			return
		}
		left := L >> 8
		if L&0xff != 0 {
			put(left, y, a*(256-L&0xff)>>8)
			left++
		}
		rite := R >> 8
		for x := left; x < rite; x++ {
			put(x, y, a)
		}
		if R&0xff != 0 {
			put(rite, y, a*(R&0xff)>>8)
		}
	}
	top := T >> 8
	if top == (B-1)>>8 {
		row(top, B-T-1)
		return m
	}
	if T&0xff != 0 {
		row(top, 256-T&0xff)
		top++
	}
	bot := B >> 8
	for y := top; y < bot; y++ {
		left := L >> 8
		if left == (R-1)>>8 {
			put(left, y, R-L-1)
			continue
		}
		if L&0xff != 0 {
			put(left, y, 256-L&0xff)
			left++
		}
		rite := R >> 8
		for x := left; x < rite; x++ {
			put(x, y, 255)
		}
		if R&0xff != 0 {
			put(rite, y, R&0xff)
		}
	}
	if B&0xff != 0 {
		row(bot, B&0xff)
	}
	return m
}
