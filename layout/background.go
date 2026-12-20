package layout

import (
	"math"
	"unsafe"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/imgdec"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/style"
)

// bgImages draws s's background images in the border box [x0, x1)×[y0, y1)
// with corner radii r, the bottom layer first, those pick picks.
func (e *engine) bgImages(s *style.Style, x0, y0, x1, y1 int32, r *[4][2]float32, pick int) {
	x := s.X(e.mem)
	origin, clip, cr := e.bgAreas(x.BgFlags, s, [4]int32{x0, y0, x1, y1}, r)
	if e.decoCut != 0 {
		// A box broken across columns places its images on the whole
		// box, as Blink stitches its pieces together, less the borders
		// and padding of the sides this piece has, its top where the
		// pieces before put it, not snapped.
		wr := *r
		t := snap(e.decoWhole[0])
		origin, _, _ = e.bgAreas(x.BgFlags, s, [4]int32{x0, t, x1, snap(e.decoWhole[1])}, &wr)
		e.bgShift, e.bgExact = e.decoWhole[0]-float32(t), e.decoExact-float32(t)
		defer func() { e.bgShift, e.bgExact = 0, 0 }()
	}
	dest := clip
	if x.BgFlags&(style.BgClipPadding|style.BgClipContent) == 0 && s.Flags&style.Collapse == 0 {
		// Blink leaves out of an image's destination the borders that
		// hide it: opaque, and not dotted, dashed or double.
		bw, col := borderWidths(s), s.BorderRGBA()
		for i, st := range s.SideStyle {
			if bw[i] == 0 || col[i]>>24 != 255 || st == style.BorderDotted || st == style.BorderDashed || st == style.BorderDouble || st == style.BorderHidden {
				continue
			}
			switch i {
			case style.Top:
				dest[1] += bw[i]
			case style.Right:
				dest[2] -= bw[i]
			case style.Bottom:
				dest[3] -= bw[i]
			default:
				dest[0] += bw[i]
			}
		}
	}
	l := x.Bg(s.BgImage)
	e.bgLayers(&l, origin, clip, dest, &cr, false, pick)
}

// Which layers of a background bgLayers draws.
const (
	allLayers = iota
	// scrollLayers leaves out those of background-attachment: local.
	scrollLayers
	localLayers
	// oneLayer+i draws layer i alone.
	oneLayer
)

// maxBgLayers is the most layers of images a box draws.
const maxBgLayers = 8

// localBg reports whether s paints a background layer of
// background-attachment: local.
func (e *engine) localBg(s *style.Style) bool {
	if s.BgImage == 0 || s.Ext == 0 || s.Flags&style.Hidden != 0 || s.X(e.mem).BgFlags&style.BgClipText != 0 {
		return false
	}
	l := s.X(e.mem).Bg(s.BgImage)
	i := 0
	for ref := l.Image; ref != 0; i++ {
		if l.Layer(e.mem, 3, i).Flags&style.BgLocal != 0 {
			return true
		}
		img, _ := style.GetImage(e.mem, ref)
		ref = img.Next
	}
	return false
}

// localBgLayers draws the layers of background-attachment: local of
// scroller k, of style s, whose scrollport starts at (x, y), in its
// content, which they scroll with, as in Chrome: positioned and painted
// in what it scrolls as if that were its padding box, under its content.
func (e *engine) localBgLayers(bs *boxState, s *style.Style, k *Scroller, x, y int32) {
	a := [4]int32{x, y, x + k.ScrollW, y + k.ScrollH}
	if k.RevX {
		a[0], a[2] = x+k.W-k.ScrollW, x+k.W
	}
	if k.RevY {
		a[1], a[3] = y+k.H-k.ScrollH, y+k.H
	}
	bw := borderWidths(s)
	ex := s.X(e.mem)
	var r [4][2]float32
	origin, clip, cr := e.bgAreas(ex.BgFlags, s, [4]int32{a[0] - bw[3], a[1] - bw[0], a[2] + bw[1], a[3] + bw[2]}, &r)
	key := e.list.key
	e.list.setKey(e.own)
	lo := e.list.borders()
	l := ex.Bg(s.BgImage)
	e.bgLayers(&l, origin, clip, clip, &cr, false, localLayers)
	e.list.after(int(bs.localAt), lo)
	e.list.setKey(key)
	e.localDrawn = s
}

// bgAreas is the positioning and painting areas, and the painting area's
// radii, that the origin and clip of layer flags f pick in border box b
// (x0, y0, x1, y1) of a box with g's borders and padding and corner radii
// r.
func (e *engine) bgAreas(f uint32, g *style.Style, b [4]int32, r *[4][2]float32) (origin, clip [4]int32, cr [4][2]float32) {
	bw := borderWidths(g)
	var pad [4]int32
	for i, v := range g.Pad {
		pad[i] = bw[i] + snap(v)
	}
	box := func(in [4]int32) [4]int32 {
		return [4]int32{b[0] + in[3], b[1] + in[0], b[2] - in[1], b[3] - in[2]}
	}
	origin = box(bw)
	switch {
	case f&style.BgOriginBorder != 0:
		origin = b
	case f&style.BgOriginContent != 0:
		origin = box(pad)
	}
	clip, cr = b, *r
	switch {
	case f&style.BgClipPadding != 0:
		clip, cr = box(bw), insetRadii(r, bw)
	case f&style.BgClipContent != 0:
		clip, cr = box(pad), insetRadii(r, pad)
	}
	return origin, clip, cr
}

// bgLayers draws image layers x, the bottom one first, positioned in
// origin and painted in clip with corner radii cr; bitmap images only in
// its part dest. If tiles, each gradient's tile is drawn as an image of
// its own, as Blink draws a mask's. pick picks the layers drawn.
func (e *engine) bgLayers(x *style.Layers, origin, clip, dest [4]int32, cr *[4][2]float32, tiles bool, pick int) {
	var layers [maxBgLayers]pagemem.Ref
	n := 0
	for ref := x.Image; ref != 0 && n < len(layers); {
		layers[n] = ref
		n++
		img, _ := style.GetImage(e.mem, ref)
		ref = img.Next
	}
	if clip[2] <= clip[0] || clip[3] <= clip[1] {
		return
	}
	blend := -1
	defer e.bgBlendEnd(&blend)
	for i := n - 1; i >= 0; i-- {
		e.bgBlendEnd(&blend)
		switch {
		case pick >= oneLayer:
			if i != pick-oneLayer {
				continue
			}
		case pick != allLayers && (x.Layer(e.mem, 3, i).Flags&style.BgLocal != 0) != (pick == localLayers):
			continue
		}
		img, stops := style.GetImage(e.mem, layers[i])
		if img.Kind == 0 {
			continue
		}
		if e.bgBlend != nil {
			if m := e.bgBlend.BgBlendMode(i); m != 0 {
				blend = e.list.add(CmdLayer, clip[0], clip[1], clip[2]-clip[0], clip[3]-clip[1], 255<<24|LayerClipBounds, 0)
				e.list.Cmds.At(blend).Color |= uint32(m) << 8
			}
		}
		var pix pagemem.Ref
		var svg dom.Ref
		var nw, nh float32
		origin, dest := origin, dest
		if x.Layer(e.mem, 3, i).Flags&style.BgFixed != 0 && !e.xformed {
			// Chrome paints it only in the viewport, and fixes it there only
			// outside transformed boxes.
			origin = e.fixedArea()
			dest = [4]int32{max(clip[0], origin[0]), max(clip[1], origin[1]), min(clip[2], origin[2]), min(clip[3], origin[3])}
			if dest[2] <= dest[0] || dest[3] <= dest[1] {
				continue
			}
		}
		ow, oh := float32(origin[2]-origin[0]), float32(origin[3]-origin[1])
		if img.Kind == style.ImageURL {
			ref, im, root := e.bgLoaded(layers[i])
			switch {
			case im != nil:
				pix, nw, nh = ref, float32(im.W), float32(im.H)
			case root != 0:
				svg = root
				nw, nh = e.svgBgNatural(root, ow, oh)
			default:
				continue
			}
		}
		size := x.Layer(e.mem, 1, i)
		pos, rep := x.Layer(e.mem, 0, i), x.Layer(e.mem, 2, i).Flags
		if pix == 0 && svg == 0 {
			e.gradientLayer(layers[i], img, stops, size, pos, rep, origin, clip, dest, cr, tiles)
			continue
		}
		tw, th := bgSize(size, ow, oh, nw, nh)
		if tw < 1 || th < 1 {
			continue
		}
		iw, ih := max(snap(tw), 1), max(snap(th), 1)
		tx := float32(origin[0]) + pos.Pos[0] + mul(pos.Pct[0]/100, ow-float32(iw))
		shift := e.bgShift
		if rep&style.BgNoRepeatY != 0 {
			// Blink snaps where an image that does not repeat down goes.
			o := float32(origin[1]) + pos.Pos[1] + mul(pos.Pct[1]/100, oh-float32(ih))
			shift = float32(snap(o+e.bgExact) - snap(o))
		}
		ty := float32(origin[1]) + shift + pos.Pos[1] + mul(pos.Pct[1]/100, oh-float32(ih))
		ix, iy := snap(tx), snap(ty)
		lim := clip
		if rep&style.BgNoRepeatX != 0 {
			lim[0], lim[2] = max(lim[0], ix), min(lim[2], ix+iw)
		}
		if rep&style.BgNoRepeatY != 0 {
			lim[1], lim[3] = max(lim[1], iy), min(lim[3], iy+ih)
		}
		if lim[2] <= lim[0] || lim[3] <= lim[1] {
			continue
		}
		if svg != 0 {
			e.svgLayer(svg, size.Flags&style.BgContain != 0, size, pos, rep, tw, th, origin, clip, dest)
			continue
		}
		if pix != 0 {
			c0 := e.list.Cmds.Len()
			contain := size.Flags&style.BgContain != 0
			if rep&(style.BgSpaceX|style.BgSpaceY|style.BgRoundX|style.BgRoundY) != 0 {
				e.imageSpaced(pix, contain, size, pos, rep, tw, th, nw, nh, origin, clip, dest, cr)
			} else {
				e.imageLayer(pix, contain, tw, th, nw, nh,
					[2]float32{float32(origin[0]) + pos.Pos[0], float32(origin[1]) + shift + pos.Pos[1]},
					[2]float32{ow, oh}, [2]float32{pos.Pct[0] / 100, pos.Pct[1] / 100},
					rep, clip, dest, cr)
			}
			if e.bgBox > 0 && e.list.Cmds.Len() > c0 {
				d := [4]int32{max(dest[0], lim[0]), max(dest[1], lim[1]), min(dest[2], lim[2]), min(dest[3], lim[3])}
				r := [4]float32{float32(d[0]), float32(d[1]), float32(d[2]), float32(d[3])}
				e.media(c0, e.bgBox-1, pix, r, r)
			}
			continue
		}
	}
}

// bgBlendEnd ends the layer *open opened for a background layer with a
// blend mode, as Blink draws its image with the mode onto the layers
// under it, and sets *open to -1. A layer that drew nothing is dropped.
func (e *engine) bgBlendEnd(open *int) {
	if *open < 0 {
		return
	}
	at := *open
	*open = -1
	if e.list.Cmds.Len() == at+1 {
		e.list.Cmds.Truncate(at)
		return
	}
	if e.list.Cmds.Len() == at+2 {
		// A gradient alone is drawn with the mode, in floats, as Skia
		// draws it: the layer is left an empty draw.
		l, c := e.list.Cmds.At(at), e.list.Cmds.At(at+1)
		if c.Kind != CmdShape {
			c = nil
		}
		if sh := e.lone(c); sh != nil && sh.Fill != 0 && sh.FillImage == 0 && sh.Repeated == 0 && sh.Grad == 0 {
			g := e.frame.AllocUninit(uint32(unsafe.Sizeof(Gradient{})), 4)
			gr := (*Gradient)(e.mem.Ptr(g))
			*gr = *(*Gradient)(e.mem.Ptr(sh.Fill))
			gr.Blend = l.Color >> 8 & 0x1f
			sh.Fill = g
			*l = Cmd{Kind: CmdRect, X: l.X, Y: l.Y, Clip: l.Clip}
			return
		}
	}
	c := *e.list.Cmds.At(at)
	c.Kind, c.Color = CmdLayerEnd, 255<<24|LayerBlend|c.Color&0x1f00
	// Skia blends a gradient or an image it repeats in its highp pipeline,
	// an image it draws once in its lowp one.
	highp := false
	for i := at + 1; i < e.list.Cmds.Len(); i++ {
		k := e.list.Cmds.At(i)
		if k.Kind != CmdShape {
			continue
		}
		if sh := (*Shape)(e.mem.Ptr(k.Mask)); sh.FillImage == 0 || sh.Rep != 0 {
			highp = true
		}
	}
	if highp {
		c.Color |= LayerHighp
	}
	e.list.Cmds.At(at).Color &^= 0x1f00
	e.list.Cmds.Push(c)
}

// lone is the Shape of CmdShape c, or nil if c is nil.
func (e *engine) lone(c *Cmd) *Shape {
	if c == nil {
		return nil
	}
	return (*Shape)(e.mem.Ptr(c.Mask))
}

// fixedArea is the positioning area of a background fixed in the
// viewport: the viewport where it is scrolled to, without its scroll
// bars, less how far its box is moved after it is painted (see Layout).
// A scroll paints it again, which a layout with layers leaves to one
// without, as Chrome paints it.
func (e *engine) fixedArea() [4]int32 {
	if e.layered {
		e.list.Unlayered = true
	}
	e.list.FixedBg = true
	k := e.fixedBgs.Len()
	f := fixedBg{c: e.bgCmd - 1}
	if f.c >= 0 {
		c := e.list.Cmds.At(f.c)
		f.x, f.y = c.X, c.Y
	}
	e.fixedBgs.Push(f)
	x, y := snap(e.scrollX()), snap(e.scrollY())
	a := [4]int32{x, y, x + snap(e.vw), y + snap(e.vh)}
	if k < len(e.fixedShift) {
		d := e.fixedShift[k]
		a = [4]int32{a[0] - d[0], a[1] - d[1], a[2] - d[0], a[3] - d[1]}
	}
	return a
}

// fixedBg is where the box of a background fixed in the viewport was
// when it was painted: its background color's command c (-1 for the
// canvas's) at x, y.
type fixedBg struct {
	c    int
	x, y int32
}

// fixedMoves is how far each box painted with backgrounds fixed in the
// viewport was moved after, in the order they were painted, or nil if
// none was.
func (e *engine) fixedMoves() [][2]int32 {
	var d [][2]int32
	for k := range e.fixedBgs.Len() {
		f := e.fixedBgs.At(k)
		if f.c < 0 || f.c >= e.list.Cmds.Len() {
			continue
		}
		if c := e.list.Cmds.At(f.c); c.X != f.x || c.Y != f.y {
			if d == nil {
				d = make([][2]int32, e.fixedBgs.Len())
			}
			d[k] = [2]int32{c.X - f.x, c.Y - f.y}
		}
	}
	return d
}

// imageLayer draws image pix of natural size nw×nh as a background layer
// of tiles tw×th, placed as Blink's BackgroundImageGeometry places them,
// unsnapped: at at plus the fraction pct of the room an area of size area
// leaves. It is painted in dest within clip, whose corner radii are cr.
// Blink rounds a contained tile's side that does not fit the area.
func (e *engine) imageLayer(pix pagemem.Ref, contain bool, tw, th, nw, nh float32, at, area, pct [2]float32, rep uint32, clip, dest [4]int32, cr *[4][2]float32) {
	n := imageTile(contain, tw, th)
	var p [2]float32
	for a := range 2 {
		p[a] = lu(at[a] + float32(pct[a]*(area[a]-n[a])))
	}
	e.imageAt(pix, n, p, [2]float32{nw, nh}, rep, clip, dest, cr)
}

// imageTile is the size Blink gives a background image's tile tw×th, in
// LayoutUnits; a contained tile's sides it rounds.
func imageTile(contain bool, tw, th float32) [2]float32 {
	n := [2]float32{lu(tw), lu(th)}
	if contain {
		n = [2]float32{max(float32(snap(n[0])), 1), max(float32(snap(n[1])), 1)}
	}
	return n
}

// imageAt draws image pix of natural size nat in tiles of size n, one at
// p, as imageLayer does.
func (e *engine) imageAt(pix pagemem.Ref, n, p, nat [2]float32, rep uint32, clip, dest [4]int32, cr *[4][2]float32) {
	var start, src [2][2]float32
	var lim [4]int32
	var mode uint32
	for a := range 2 {
		p := p[a]
		repeat := rep&(style.BgNoRepeatX<<a) == 0
		s, l0, l1, r := tileAxis(p, n[a], dest[a], dest[a+2], repeat)
		if l1 <= l0 {
			return
		}
		lim[a], lim[a+2] = l0, l1
		mode |= r << a
		// The image's part that Blink maps onto the snapped painted span
		// when one tile covers it, from the span's unsnapped length.
		size := float32(dest[a+2] - dest[a])
		if !repeat {
			size = min(p+n[a], float32(dest[a+2])) - max(p, float32(dest[a]))
		}
		scale := n[a] / nat[a]
		start[a] = [2]float32{s, n[a]}
		src[a] = [2]float32{(float32(l0) - s) / scale, size / scale}
	}
	sh := e.shapeClip(clip[0], clip[1], clip[2], clip[3], cr, 0xffffffff, nil, 0)
	if sh == nil {
		return
	}
	sh.Lim = [4]int32{lim[0] - clip[0], lim[1] - clip[1], lim[2] - clip[0], lim[3] - clip[1]}
	sh.Fill, sh.FillImage, sh.Rep = pix, 1, mode
	im := (*Image)(e.mem.Ptr(pix))
	if mode != 0 {
		sh.Img = [4]float32{start[0][0] - float32(clip[0]), start[1][0] - float32(clip[1]), start[0][1], start[1][1]}
		sh.Scale = [2]float32{n[0] / nat[0], n[1] / nat[1]}
		if ref, adj := e.mip(pix, [4]int32{0, 0, int32(im.W), int32(im.H)}, sh.Scale); ref != 0 {
			sh.Base, sh.BaseFit = sh.Fill, [4]float32{sh.Scale[0], sh.Scale[1]}
			sh.Fill = ref
			sh.Scale = [2]float32{float32(sh.Scale[0] * (1 / adj[0])), float32(sh.Scale[1] * (1 / adj[1]))}
		}
		return
	}
	sh.Img = [4]float32{float32(sh.Lim[0]), float32(sh.Lim[1]), float32(lim[2] - lim[0]), float32(lim[3] - lim[1])}
	r := snapSource([4]float32{src[0][0], src[1][0], src[0][1], src[1][1]})
	sh.Src = r
	x0, y0 := max(int32(math.Floor(float64(r[0]))), 0), max(int32(math.Floor(float64(r[1]))), 0)
	x1 := min(int32(math.Ceil(float64(r[0]+r[2]))), int32(im.W))
	y1 := min(int32(math.Ceil(float64(r[1]+r[3]))), int32(im.H))
	if x1 <= x0 || y1 <= y0 {
		return
	}
	k := [2]float32{sh.Img[2] / r[2], sh.Img[3] / r[3]}
	if ref, adj := e.mip(pix, [4]int32{x0, y0, x1 - x0, y1 - y0}, k); ref != 0 {
		// cc decodes only that part, and Skia draws the scaled source from it.
		sh.Base, sh.BaseFit = sh.Fill, sh.Src
		sh.Fill = ref
		l, t := r[0]-float32(x0), r[1]-float32(y0)
		rr, b := (r[0]+r[2])-float32(x0), (r[1]+r[3])-float32(y0)
		sh.Src = [4]float32{float32(l * adj[0]), float32(t * adj[1]), float32((rr - l) * adj[0]), float32((b - t) * adj[1])}
	}
	if e.shaderRRect(sh, clip[2]-clip[0], clip[3]-clip[1]) {
		e.wholeImage(sh)
		e.shapeStarts(sh, clip[0], clip[1], clip[2], clip[3])
	}
}

// wholeImage has shape sh, which Blink fills with its image's shader,
// sample the whole image, or the level of it cc decodes for the scale
// its part Src is drawn at.
func (e *engine) wholeImage(sh *Shape) {
	img, s := sh.Fill, sh.Src
	if sh.Base != 0 {
		img, s = sh.Base, sh.BaseFit
	}
	im := (*Image)(e.mem.Ptr(img))
	sh.Fill, sh.Src, sh.Base, sh.BaseFit, sh.Shader = img, s, 0, [4]float32{}, true
	k := [2]float32{sh.Img[2] / s[2], sh.Img[3] / s[3]}
	if r, adj := e.mip(img, [4]int32{0, 0, int32(im.W), int32(im.H)}, k); r != 0 {
		sh.Base, sh.BaseFit = img, s
		sh.Fill, sh.Src = r, [4]float32{float32(s[0] * adj[0]), float32(s[1] * adj[1]), float32(s[2] * adj[0]), float32(s[3] * adj[1])}
	}
}

// keptMip is an Image.Mips record: image out, made for the image's part
// box at mip level level, and the next record.
type keptMip struct {
	next, out pagemem.Ref
	box       [4]int32
	level     int32
}

// maxKeptMips is the most mip levels kept of an image, for a part that
// moves from layout to layout not to keep making more.
const maxKeptMips = 8

// mipEntry is image out, made for image src's part box at mip level
// level.
type mipEntry struct {
	src, out pagemem.Ref
	box      [4]int32
	level    int32
}

// mip is, for image ref's part box (x, y, w, h) drawn at scale k, the
// image cc's software decode cache draws instead, and its size relative
// to the part; 0 if that is the part itself. cc takes the smallest mip
// level not smaller than the drawn size, which Skia's mipmap makes by
// halving with a 2×2 box filter, rounding down. Only levels whose sides
// halve exactly at every step are made.
func (e *engine) mip(ref pagemem.Ref, box [4]int32, k [2]float32) (pagemem.Ref, [2]float32) {
	w, h := box[2], box[3]
	tw := int32(math.Round(float64(float32(float32(w) * k[0]))))
	th := int32(math.Round(float64(float32(float32(h) * k[1]))))
	if tw <= 0 || th <= 0 {
		return 0, [2]float32{}
	}
	// A side at level l is the part's, divided by 2^l rounding up.
	side := func(n, l int32) int32 { return max((n+1<<l-1)>>l, 1) }
	level := int32(0)
	for side(w, level+1) >= tw && side(h, level+1) >= th && (side(w, level) > 1 || side(h, level) > 1) {
		level++
	}
	if level == 0 || w%(1<<level) != 0 || h%(1<<level) != 0 {
		return 0, [2]float32{}
	}
	adj := [2]float32{float32(w>>level) / float32(w), float32(h>>level) / float32(h)}
	src := (*Image)(e.mem.Ptr(ref))
	e.list.Copied = e.list.Copied || !src.Kept
	a := e.frame
	if src.Kept && e.res != nil && e.res.Keep != nil {
		n := 0
		for r := src.Mips; r != 0; n++ {
			m := (*keptMip)(e.mem.Ptr(r))
			if m.box == box && m.level == level {
				return m.out, adj
			}
			r = m.next
		}
		if n < maxKeptMips {
			a = e.res.Keep
		}
	}
	if a == e.frame {
		for _, m := range e.mips {
			if m.src == ref && m.box == box && m.level == level {
				return m.out, adj
			}
		}
	}
	done := func(rec pagemem.Ref) (pagemem.Ref, [2]float32) {
		if a == e.frame {
			e.mips[e.nmips%uint32(len(e.mips))] = mipEntry{src: ref, out: rec, box: box, level: level}
			e.nmips++
			return rec, adj
		}
		k := a.Alloc(uint32(unsafe.Sizeof(keptMip{})), 4)
		*(*keptMip)(e.mem.Ptr(k)) = keptMip{next: src.Mips, out: rec, box: box, level: level}
		src.Mips = k
		return rec, adj
	}
	if src.JPEG != 0 && level <= 3 && box == [4]int32{0, 0, int32(src.W), int32(src.H)} {
		// cc has a JPEG decoded at the level's size, which libjpeg-turbo
		// does by scaling its IDCT.
		m := e.scratch.Mark()
		img, err := imgdec.DecodeScaled(e.mem.Slice(src.JPEG, src.N), a, e.scratch, int(src.W+1)*int(src.H+1), int(level))
		e.scratch.Release(m)
		if err == nil && img.W == uint32(w>>level) && img.H == uint32(h>>level) {
			rec := a.Alloc(uint32(unsafe.Sizeof(Image{})), 4)
			*(*Image)(e.mem.Ptr(rec)) = Image{Pix: img.Pix, W: img.W, H: img.H}
			return done(rec)
		}
	}
	stride := 4 * (int(src.W) + 1)
	pix := e.mem.Slice(src.Pix, uint32(stride*(int(src.H)+1)))[int(box[1])*stride+4*int(box[0]):]
	var out []byte
	var outRef pagemem.Ref
	for range level {
		w, h = w/2, h/2
		os := 4 * (int(w) + 1)
		outRef = a.AllocUninit(uint32(os*(int(h)+1)), 4)
		out = e.mem.Slice(outRef, uint32(os*(int(h)+1)))
		for y := range int(h) {
			a, b, d := pix[2*y*stride:], pix[(2*y+1)*stride:], out[y*os:]
			for i := range 4 * int(w) {
				j := i&^3*2 + i&3
				d[i] = byte((uint32(a[j]) + uint32(a[j+4]) + uint32(b[j]) + uint32(b[j+4])) >> 2)
			}
			copy(d[4*w:4*w+4], d[4*w-4:4*w])
		}
		copy(out[int(h)*os:], out[(int(h)-1)*os:int(h)*os])
		pix, stride = out, os
	}
	rec := a.Alloc(uint32(unsafe.Sizeof(Image{})), 4)
	*(*Image)(e.mem.Ptr(rec)) = Image{Pix: outRef, W: uint32(w), H: uint32(h)}
	return done(rec)
}

// snapSource matches Blink's SnapSourceRectIfNearIntegral: source rectangle r
// (x, y, w, h) rounded to whole pixels when all its edges are within 1/64
// of them.
func snapSource(r [4]float32) [4]float32 {
	edges := [4]float32{r[0], r[1], r[0] + r[2], r[1] + r[3]}
	var q [4]float32
	for i, v := range edges {
		q[i] = float32(math.Round(float64(v)))
		if math.Abs(float64(q[i]-v)) > 1.0/64 {
			return r
		}
	}
	if q[2] <= q[0] || q[3] <= q[1] {
		return r
	}
	return [4]float32{q[0], q[1], q[2] - q[0], q[3] - q[1]}
}

// tileAxis is where Blink's DrawPattern starts the tile of size n at
// position p, both in 1/64 px, along an axis on which it paints [d0, d1),
// the snapped span [l0, l1) it paints, and whether Skia repeats it there.
// A repeating tile is moved by whole tiles to start at or before d0, and
// repeats unless it then reaches d1. A tile that does not repeat starts
// at a whole pixel when it starts inside.
func tileAxis(p, n float32, d0, d1 int32, repeat bool) (start float32, l0, l1 int32, rep uint32) {
	if !repeat {
		start, l0 = p, d0
		if p > float32(d0) {
			l0 = snap(p)
			start = float32(l0)
		}
		return start, l0, min(snap(start+n), d1), 0
	}
	t := int64(n * 64)
	off := int64((p-float32(d0))*64) % t
	if off > 0 {
		off -= t
	}
	start = float32(d0) + float32(off)/64
	if start+n < float32(d1) {
		rep = 1
	}
	return start, d0, d1, rep
}

// svgBgNatural is the size SVG image root takes as a background in a
// positioning area ow×oh with an auto size: its natural size, the area
// fitted to its ratio, or the area where it has neither.
func (e *engine) svgBgNatural(root dom.Ref, ow, oh float32) (float32, float32) {
	w, h, ratio := e.svgNatural(root)
	switch {
	case w > 0 && h > 0:
		return w, h
	case ratio > 0 && ow > oh*ratio:
		return oh * ratio, oh
	case ratio > 0:
		return ow, ow / ratio
	case w > 0:
		return w, oh
	case h > 0:
		return ow, h
	}
	return ow, oh
}

// svgMaxTiles is how many tiles of an SVG background layer are drawn.
const svgMaxTiles = 64

// svgLayer draws SVG image root as a background layer of tiles tw×th,
// laid out as Blink lays out an image's, spaced or rounded: each tile the
// image laid out at its natural size, if it has one and no viewBox, and
// scaled to the tile, as Chrome draws an SVG image.
func (e *engine) svgLayer(root dom.Ref, contain bool, size, pos style.BgItem, rep uint32, tw, th float32, origin, clip, dest [4]int32) {
	n := imageTile(contain, tw, th)
	t, ok := layTiles([2]int32{int32(n[0] * 64), int32(n[1] * 64)}, size, pos, rep, origin, clip, dest)
	if !ok {
		return
	}
	lim, ok := t.lim(clip)
	lim = [4]int32{max(lim[0], t.dest[0]), max(lim[1], t.dest[1]), min(lim[2], t.dest[2]), min(lim[3], t.dest[3])}
	if !ok || lim[2] <= lim[0] || lim[3] <= lim[1] {
		return
	}
	at, space := t.floats()
	cs := [2]float32{float32(t.tile[0]) / 64, float32(t.tile[1]) / 64}
	ref := [2]float32{float32(t.ref[0]) / 64, float32(t.ref[1]) / 64}
	vw, vh := cs[0], cs[1]
	if nw, nh, _ := e.svgNatural(root); nw > 0 && nh > 0 {
		if _, ok := e.svgViewBox(root); !ok {
			vw, vh = nw, nh
		}
	}
	if !t.one && e.xformRec == 0 && e.svgPatterns == 0 && e.svgFilters == 0 && e.svgTile(root, lim, at, ref, space, vw, vh) {
		return
	}
	var first [2]float32
	for a := range 2 {
		first[a] = at[a]
		if step := ref[a] + space[a]; !t.once[a] && step > 0 {
			first[a] -= mul(float32(math.Ceil(float64((at[a]-float32(lim[a]))/step))), step)
		}
	}
	saved := e.list.clip
	k := e.list.Cmds.At(e.list.openClip(uint32(e.xformRec)))
	k.X, k.Y, k.W, k.H = lim[0], lim[1], lim[2]-lim[0], lim[3]-lim[1]
	n0, c0 := 0, e.list.Cmds.Len()
	for y := first[1]; y < float32(lim[3]) && n0 < svgMaxTiles; y += ref[1] + space[1] {
		for x := first[0]; x < float32(lim[2]) && n0 < svgMaxTiles; x += ref[0] + space[0] {
			if x+ref[0] > float32(lim[0]) && y+ref[1] > float32(lim[1]) {
				e.svgAt(root, x, y, ref[0], ref[1], vw, vh, true)
				n0++
			}
			if t.once[0] {
				break
			}
		}
		if t.once[1] {
			break
		}
	}
	if n0 > 1 {
		// Chrome repeats the image as a shader, its tile drawn through
		// Skia's raster pipeline.
		for i := c0; i < e.list.Cmds.Len(); i++ {
			if c := e.list.Cmds.At(i); c.Kind == CmdMask || c.Kind == CmdMaskTwo {
				c.Kind = CmdMaskPipe
			}
		}
	}
	e.list.clip = saved
}

// svgTile draws SVG image root's background tiles, ref apart plus space
// and one at at, within lim, as Blink's DrawPatternForContainer draws
// them: a picture shader, which Skia draws into a bitmap of the spaced
// tile's size rounded up to whole pixels, the image laid out at vw×vh
// and scaled to fill the tile in it, and repeats, sampled at the nearest
// pixel.
func (e *engine) svgTile(root dom.Ref, lim [4]int32, at, ref, space [2]float32, vw, vh float32) bool {
	sw, sh := ref[0]+space[0], ref[1]+space[1]
	tw, th := math.Ceil(float64(sw)), math.Ceil(float64(sh))
	if !(tw >= 1 && th >= 1) || tw*th > maxTile {
		return false
	}
	kx, ky := float32(tw)/sw, float32(th)/sh

	key := e.list.key
	g := e.newGroup(key/nPhases, uint8(key%nPhases), 0, 255, false)
	e.list.setKey(g*nPhases + phaseInline)
	rec := e.list.add(cmdXform, lim[0], lim[1], lim[2]-lim[0], lim[3]-lim[1], 0, 0)
	e.groups.At(int(g)).xform = uint32(rec + 1)
	bounds, clip, listClip, geom := e.svgBounds, e.svgClip, e.list.clip, e.svgGeom
	e.svgClip, e.list.clip, e.svgGeom = svgMask{}, 0, svgGeom{}
	e.svgPatterns++
	e.svgExact = true
	e.svgAt(root, 0, 0, mul(ref[0], kx), mul(ref[1], ky), vw, vh, true)
	e.svgExact = false
	// The tile, drawn from its origin as Skia draws it, goes to the corner
	// of the area it covers, so that it moves with the box.
	e.list.translate(rec+1, e.list.Cmds.Len(), lim[0], lim[1])
	e.svgPatterns--
	e.svgBounds, e.svgClip, e.list.clip, e.svgGeom = bounds, clip, listClip, geom
	e.list.setKey(key)

	// SkPictureShader's image shader maps by the inverse of the
	// pattern's translation and the scale 1/k.
	ix, iy := 1/(1/kx), 1/(1/ky)
	c := e.list.Cmds.At(rec)
	c.Mask = e.frame.Alloc(uint32(unsafe.Sizeof(Xform{})+unsafe.Sizeof(Pattern{})), 4)
	xf := (*Xform)(e.mem.Ptr(c.Mask))
	xf.M = [6]float32{1, 0, 0, 1, 0, 0}
	xf.Pattern = c.Mask + pagemem.Ref(unsafe.Sizeof(Xform{}))
	*(*Pattern)(e.mem.Ptr(xf.Pattern)) = Pattern{
		X: lim[0], Y: lim[1], W: lim[2] - lim[0], H: lim[3] - lim[1], TW: int32(tw), TH: int32(th),
		Map: [6]float32{ix, 0, 0, iy, -mul(at[0], ix), -mul(at[1], iy)}, Nearest: true,
	}
	return true
}

// gradSlot caches the Gradient made for an image at one tile size.
type gradSlot struct {
	image    pagemem.Ref
	w, h     float32
	gradient pagemem.Ref
}

const gradSlots = 64

// gradient is the Gradient record for image ref in a w×h tile, shared by
// the boxes that draw the same one.
func (e *engine) gradient(ref pagemem.Ref, img *style.Image, stops []style.Stop, w, h float32) pagemem.Ref {
	if e.grads.Len() == 0 {
		e.grads = pagemem.MakeVec[gradSlot](e.scratch, gradSlots)
	}
	slot := e.grads.At(int((uint32(ref)*0x9e3779b1 ^ math.Float32bits(w)*31 ^ math.Float32bits(h)) % gradSlots))
	if slot.image == ref && slot.w == w && slot.h == h {
		return slot.gradient
	}
	gref := e.frame.AllocUninit(uint32(unsafe.Sizeof(Gradient{})), 4)
	g := (*Gradient)(e.mem.Ptr(gref))
	*g = Gradient{}
	gradient(g, img, stops, w, h)
	*slot = gradSlot{ref, w, h, gref}
	return gref
}

// bgSize is the size of one tile of a background image of natural size
// nw×nh (0×0 for a gradient, which has none) in a w×h positioning area.
func bgSize(it style.BgItem, w, h, nw, nh float32) (float32, float32) {
	f := it.Flags
	if nw <= 0 || nh <= 0 {
		nw, nh = w, h
	}
	switch {
	case f&style.BgCover != 0:
		k := max(w/nw, h/nh)
		return nw * k, nh * k
	case f&style.BgContain != 0:
		k := min(w/nw, h/nh)
		return nw * k, nh * k
	}
	tw, th := float32(-1), float32(-1)
	if f&(style.BgSizePxX|style.BgSizePctX) != 0 {
		tw = max(it.Size[0]+it.SizePct[0]*w/100, 0)
	}
	if f&(style.BgSizePxY|style.BgSizePctY) != 0 {
		th = max(it.Size[1]+it.SizePct[1]*h/100, 0)
	}
	switch {
	case tw < 0 && th < 0:
		return nw, nh
	case tw < 0:
		return th * nw / nh, th
	case th < 0:
		return tw, tw * nh / nw
	}
	return tw, th
}

// gradient fills g's geometry and colors for img in a w×h tile, as Blink
// hands them to Skia.
func gradient(g *Gradient, img *style.Image, stops []style.Stop, w, h float32) {
	g.Repeat = uint32(img.Repeating)
	if img.Kind == style.ImageLinear {
		angle := img.Angle
		if img.Corner != 0 {
			// The 50% line runs through the two other corners.
			rise, run := w, h
			if img.Corner&style.ToLeft != 0 {
				run = -run
			}
			if img.Corner&style.ToBottom != 0 {
				rise = -rise
			}
			angle = 90 - float32(float32(math.Atan2(float64(rise), float64(run)))*180)/math.Pi
		}
		p0, p1 := endPoints(angle, w, h)
		vx, vy := float64(p1[0]-p0[0]), float64(p1[1]-p0[1])
		length := float32(math.Sqrt(mul64(vx, vx) + mul64(vy, vy)))
		if first, last, spread := gradientStops(g, stops, length, img); spread {
			// Blink moves the gradient line to the stops instead.
			dx, dy := p1[0]-p0[0], p1[1]-p0[1]
			p1 = [2]float32{p0[0] + mul(dx, last), p0[1] + mul(dy, last)}
			p0 = [2]float32{p0[0] + mul(dx, first), p0[1] + mul(dy, first)}
			g.T0, g.K = 0, 1
		}
		g.Skia = SkiaLinear
		g.P[0], g.P[1], g.P[2] = ptsToUnit(p0, p1)

		return
	}
	// As Blink places a percentage: a hundredth of it, in float, of the box.
	cx, cy := img.At[0]+float32(img.AtPct[0]/100*w), img.At[1]+float32(img.AtPct[1]/100*h)
	if img.Kind == style.ImageConic {
		conic(g, img, stops, cx, cy)
		return
	}
	g.Radial = 1
	rx, ry := radialExtent(img, cx, cy, w, h)
	if rx == 0 || ry == 0 {
		g.Flat, g.Skia = FlatFloats, SkiaRadial
		g.P = [4]float32{cx, cy, 1, 1}
		gradientStops(g, stops, 0, img)
		return
	}
	rx, ry = max(rx, 1e-3), max(ry, 1e-3)
	g.P = [4]float32{cx, cy, rx, ry}
	if _, _, spread := gradientStops(g, stops, rx, img); !spread {
		g.Skia = SkiaRadial
		g.P = [4]float32{cx, cy, 1 / rx, 1 / (rx / ry)}
	}
}

// conic fills g for conic gradient img centered at (cx, cy), as Blink's
// ConicGradient hands it to Skia's sweep gradient: rotated by its start
// angle less 90 degrees, Skia's sweep starting along x, its stops at
// fractions of a turn, and, spread over [0, 1], the angles of the first
// and last as the sweep's start and end. A sweep over at least a whole
// turn Skia clamps rather than repeats.
func conic(g *Gradient, img *style.Image, stops []style.Stop, cx, cy float32) {
	g.Skia = SkiaConic
	g.P = [4]float32{cx, cy, img.Angle - 90}
	g.Sweep = [2]float32{0, 1}
	first, last, spread := gradientStops(g, stops, 360, img)
	g.T0, g.K = 0, 1
	if !spread {
		return
	}
	t0, t1 := float32(first*360)/360, float32(last*360)/360
	g.Sweep = [2]float32{-t0, 1 / (t1 - t0)}
	if first <= 0 && last >= 1 {
		g.Repeat = 0
	}
}

// endPoints matches Blink's EndPointsFromAngle: the start and end of the
// gradient line at angle degrees clockwise from up in a w×h box, through
// the center and ending where a line square to it meets a corner.
func endPoints(angle, w, h float32) (p0, p1 [2]float32) {
	angle = float32(math.Mod(float64(angle), 360))
	if angle < 0 {
		angle += 360
	}
	switch angle {
	case 0:
		return [2]float32{0, h}, [2]float32{0, 0}
	case 90:
		return [2]float32{0, 0}, [2]float32{w, 0}
	case 180:
		return [2]float32{0, 0}, [2]float32{0, h}
	case 270:
		return [2]float32{w, 0}, [2]float32{0, 0}
	}
	slope := float32(math.Tan(float64(float32(float32(90-angle)*math.Pi) / 180)))
	perp := -1 / slope
	hw, hh := w/2, h/2
	corner := [2]float32{-hw, hh}
	switch {
	case angle < 90:
		corner = [2]float32{hw, hh}
	case angle < 180:
		corner = [2]float32{hw, -hh}
	case angle < 270:
		corner = [2]float32{-hw, -hh}
	}
	c := corner[1] - mul(perp, corner[0])
	ex := c / (slope - perp)
	ey := mul(perp, ex) + c
	return [2]float32{hw - ex, hh + ey}, [2]float32{hw + ex, hh - ey}
}

// ptsToUnit is the row of Skia's matrix taking a linear gradient from p0
// to p1 to its unit line that gives t: rotated about p0, translated to
// it and scaled by the line's inverse length.
func ptsToUnit(p0, p1 [2]float32) (sx, kx, tx float32) {
	vx, vy := p1[0]-p0[0], p1[1]-p0[1]
	mag := float32(math.Sqrt(float64(mul(vx, vx) + mul(vy, vy))))
	inv := float32(0)
	if mag != 0 {
		inv = 1 / mag
	}
	vx, vy = mul(vx, inv), mul(vy, inv)
	sin, cos := -vy, vx
	tx = mul(sin, p0[1]) + mul(1-cos, p0[0]) - p0[0]
	return mul(cos, inv), mul(-sin, inv), mul(tx, inv)
}

// gradientStops fills in g's stage from stops, at positions along a
// gradient line of length px. Blink spreads a CSS gradient's stops over
// [0, 1] when it repeats or they reach past either end; SVG's are there
// already, and Skia interpolates them unpremultiplied.
//
// The stops of CSS gradient img are interpolated in its space, with its
// hue method, as Blink asks Skia to; SVG's, img nil, in sRGB.
func gradientStops(g *Gradient, stops []style.Stop, length float32, img *style.Image) (first, last float32, spread bool) {
	css := img != nil
	space, hue := uint8(style.SpaceSRGB), uint8(0)
	if css {
		space, hue = img.PaintSpace(), img.Hue
	}
	var pos [MaxStops - 2]float32
	var cols [MaxStops - 2]uint32
	var fc [MaxStops - 2][4]float32
	var pol [MaxStops - 2]style.Polar
	n := min(len(stops), 64)
	missing := css && (space == style.SpaceLch || space == style.SpaceOklch || space == style.SpaceHSL || space == style.SpaceHWB || style.HasNone(stops[:n]))
	exact, hinted := false, false
	var front [4]float32
	for i, st := range stops[:n] {
		switch {
		case length != 0:
			pos[i] = st.Pos/length + st.Pct/100
		case st.Pos != 0:
			// Blink places a length on a line of no length at 0.
			pos[i] = 0
		default:
			pos[i] = st.Pct / 100
		}
		if st.Kind == style.StopAuto {
			pos[i] = float32(math.NaN())
		}
		cols[i] = st.Color
		fc[i] = skColor(st.Color, false)
		if st.Exact != 0 {
			fc[i] = [4]float32{st.RGB[0], st.RGB[1], st.RGB[2], st.ExactAlpha()}
			exact = true
			if i == 0 {
				front = st.SRGB()
			}
			if missing {
				pol[i] = st.Polar(space)
			}
		}
		hinted = hinted || st.Kind&style.StopHint != 0
	}
	if pos[0] != pos[0] {
		pos[0] = 0
	}
	if pos[n-1] != pos[n-1] {
		pos[n-1] = 1
	}
	for i := 1; i < n; i++ {
		if pos[i] != pos[i] {
			j := i
			for pos[j] != pos[j] {
				j++
			}
			for k := i; k < j; k++ {
				pos[k] = pos[i-1] + (pos[j]-pos[i-1])*float32(k-i+1)/float32(j-i+1)
			}
		}
		pos[i] = max(pos[i], pos[i-1])
	}
	if hinted {
		n = hintStops(stops[:n], img, pos[:], cols[:], fc[:], pol[:])
	}
	g.Opaque = 1
	for _, c := range cols[:n] {
		if c>>24 != 0xff {
			g.Opaque = 0
		}
	}
	g.T0, g.K = 0, 1
	first, last = pos[0], pos[n-1]
	if css && n > 1 && (g.Repeat != 0 || first < 0 || last > 1) {
		span := last - first
		if span < 0x1p-23 {
			// The stops meet at one offset: a repeating gradient is its
			// last color, any other its first before it and last after.
			c := min(max(first, 0), 1)
			if g.Repeat != 0 {
				pos[0], cols[0], fc[0], pol[0], n = c, cols[n-1], fc[n-1], pol[n-1], 1
				front = fc[0]
			} else {
				pos[0], pos[1], cols[1], fc[1], pol[1], n = c, c, cols[n-1], fc[n-1], pol[n-1], 2
			}
		} else {
			for i := range n {
				pos[i] = (pos[i] - first) / span
			}
			g.T0, g.K, spread = first, 1/span, true
		}
	}
	g.Unpremul, g.Space = 0, 0
	if !css {
		g.Unpremul = 1
	}
	switch {
	case css && hinted && space == style.SpaceSRGB && !exact:
		var in [MaxStops][4]float32
		for i, c := range fc[:n] {
			in[i] = [4]float32{c[0] * c[3], c[1] * c[3], c[2] * c[3], c[3]}
		}
		var c [MaxStops][4]float32
		var t [MaxStops]float32
		g.Stage, g.N = skStages(pos[:n], in[:n], c[:], t[:], g.Ts[:], g.F[:], g.B[:])
	case !css || space == style.SpaceSRGB && !exact:
		skStops(g, pos[:n], cols[:n])
	default:
		if missing {
			n = splitMissing(pos[:], fc[:], pol[:n], space)
		}
		// Blink pads the gradient with its first stop's color as it was
		// given, unconverted, unless hue goes the longer way round.
		if pos[0] > 0 && hue != style.HueLonger && n < len(pos) {
			copy(pos[1:n+1], pos[:n])
			copy(fc[1:n+1], fc[:n])
			pos[0], fc[0] = 0, front
			n++
		}
		skSpaceStops(g, pos[:n], fc[:n], space, hue)
	}
	if g.Flat != 0 {
		flatStage(g, pos[:n], fc[:n])
	}
	return first, last, spread
}

// flatStage sets g's stage to the one color Skia fills a gradient of no
// size with, for colors fc at positions pos as Blink gives them to Skia:
// the last, or if g repeats, their mean along it.
func flatStage(g *Gradient, pos []float32, fc [][4]float32) {
	n := len(fc)
	c := fc[n-1]
	if g.Repeat != 0 {
		// Blink adds stops at 0 and 1 if there are none.
		var ps [MaxStops]float32
		var cs [MaxStops][4]float32
		m := 0
		if pos[0] > 0 {
			cs[0], m = fc[0], 1
		}
		copy(ps[m:], pos)
		copy(cs[m:], fc)
		if m += n; ps[m-1] < 1 {
			ps[m], cs[m] = 1, fc[n-1]
			m++
		}
		c = [4]float32{}
		for i := range m - 1 {
			p0 := min(max(ps[i], 0), 1)
			p1 := min(max(ps[i+1], p0), 1)
			w := float32(0.5 * (p1 - p0))
			for k := range c {
				c[k] += float32(w * (cs[i+1][k] + cs[i][k]))
			}
		}
	}
	a := min(max(c[3], 0), 1)
	p := [4]float32{float32(c[0] * a), float32(c[1] * a), float32(c[2] * a), a}
	var cs [MaxStops][4]float32
	var t [MaxStops]float32
	g.Stage, g.N = skStages([]float32{0, 1}, [][4]float32{p, p}, cs[:], t[:], g.Ts[:], g.F[:], g.B[:])
	g.Space, g.Unpremul, g.Opaque = 0, 0, 0
	if a == 1 {
		g.Opaque = 1
	}
	g.Flat, g.FlatColor = FlatFloats, 0
	if min(p[0], p[1], p[2]) >= 0 && max(p[0], p[1], p[2]) <= a {
		g.Flat = FlatBytes
		for k, v := range p {
			g.FlatColor |= uint32(float32(float32(v*255)+0.5)) << (8 * k)
		}
	}
}

// splitMissing gives each stop of colors fc at positions pos that Blink
// finds missing components of in space, with pol its colors there, those
// of each of its neighbors in turn, as two stops at its position, as
// Gradient::FillSkiaStops does before it gives Skia the stops.
func splitMissing(pos []float32, fc [][4]float32, pol []style.Polar, space uint8) int {
	n := len(pol)
	some := false
	for _, p := range pol {
		some = some || p.Miss != 0
	}
	if !some {
		return n
	}
	var np [MaxStops - 2]float32
	var nc [MaxStops - 2][4]float32
	m := 0
	put := func(i int, nb *style.Polar) {
		if m == len(np) {
			return
		}
		np[m], nc[m] = pos[i], fc[i]
		if nb != nil {
			nc[m] = pol[i].Resolved(space, *nb)
		}
		m++
	}
	for i := range n {
		switch {
		case pol[i].Miss == 0:
			put(i, nil)
		case n == 1:
			put(i, &style.Polar{A: 1})
		default:
			if i != 0 {
				put(i, &pol[i-1])
			}
			if i != n-1 {
				put(i, &pol[i+1])
			}
		}
	}
	copy(pos, np[:m])
	copy(fc, nc[:m])
	return m
}

// SetStops fills in g's stage for colors cols, straight RGBA, at positions
// pos, in order within [0, 1], as Skia's gradient shader does, its colors
// interpolated unpremultiplied unless premul.
func (g *Gradient) SetStops(pos []float32, cols []uint32, premul bool) {
	g.Unpremul = 1
	if premul {
		g.Unpremul = 0
	}
	g.Opaque = 1
	for _, c := range cols {
		if c>>24 != 0xff {
			g.Opaque = 0
		}
	}
	g.T0, g.K = 0, 1
	skStops(g, pos, cols)
}

// hintStops puts in place of each color hint among stops, at positions pos
// and with colors cols, straight fc and in a polar space pol, the stops
// Blink puts there (ReplaceColorHintsWithColorStops): none for a hint
// halfway between its stops, one with the color of the stop it sits on,
// and nine others, their colors mixed in img's space along the curve that
// meets half and half at the hint. It returns how many stops there are
// then, whose room limits how many hints are kept.
func hintStops(stops []style.Stop, img *style.Image, pos []float32, cols []uint32, fc [][4]float32, pol []style.Polar) int {
	n := len(stops)
	var hp [MaxStops - 2]float32
	var hc [MaxStops - 2]uint32
	var hf [MaxStops - 2][4]float32
	var hl [MaxStops - 2]style.Polar
	near := func(a, b float32) bool { return abs32(a-b) <= 1.0/4096 }
	m := 0
	keep := func(i int) {
		hp[m], hc[m], hf[m], hl[m] = pos[i], cols[i], fc[i], pol[i]
		m++
	}
	for i := range n {
		if stops[i].Kind&style.StopHint == 0 {
			keep(i)
			continue
		}
		left, at, right := pos[i-1], pos[i], pos[i+1]
		ld, rd, td := at-left, right-at, right-left
		switch {
		case near(ld, rd) || m+9 > len(hp)-(n-1-i):
			continue
		case near(ld, 0):
			keep(i + 1)
			hp[m-1] = at
			continue
		case near(rd, 0):
			keep(i - 1)
			hp[m-1] = at
			continue
		}
		var ts [9]float32
		if ld > rd {
			for y := range 7 {
				ts[y] = left + float32(ld*((7+float32(y))/13))
			}
			ts[7], ts[8] = at+float32(rd*(1.0/3)), at+float32(rd*(2.0/3))
		} else {
			ts[0], ts[1] = left+float32(ld*(1.0/3)), left+float32(ld*(2.0/3))
			for y := range 7 {
				ts[y+2] = at + float32(rd*(float32(y)/13))
			}
		}
		e := float32(math.Log(0.5)) / float32(math.Log(float64(ld/td)))
		for _, t := range ts {
			w := float32(math.Pow(float64((t-left)/td), float64(e)))
			var c [4]float32
			var l style.Polar
			if !math.IsInf(float64(w), 0) && w == w {
				c, l = style.HintColor(&stops[i-1], &stops[i+1], img.Space, img.Hue, img.In != 0, w)
			}
			hp[m], hf[m], hc[m], hl[m] = t, c, uint32(math.Round(float64(c[3])*255))<<24, l
			m++
		}
	}
	copy(pos, hp[:m])
	copy(cols, hc[:m])
	copy(fc, hf[:m])
	copy(pol, hl[:m])
	return m
}

// skStops fills in g's stage for colors cols at positions pos as Skia's
// gradient shader does: a stop at 0 and at 1 added if there is none, the
// positions pinned in order to [0, 1], and evenly spaced ones, within
// 1/4096, as if they had none.
func skStops(g *Gradient, pos []float32, cols []uint32) {
	var c, in [MaxStops][4]float32
	var t [MaxStops]float32
	for i, v := range cols {
		in[i] = skColor(v, g.Unpremul == 0)
	}
	g.Stage, g.N = skStages(pos, in[:len(cols)], c[:], t[:], g.Ts[:], g.F[:], g.B[:])
}

// skStages is skStops for colors cols as Skia takes them, into ts, f and
// b, with c and t for scratch, each with room for two stops more than pos
// has; it returns the stage and its N.
func skStages(pos []float32, cols [][4]float32, c [][4]float32, t, ts []float32, f, b [][4]float32) (stage, N uint32) {
	n := 0
	if pos[0] != 0 {
		c[0], n = cols[0], 1
	}
	for _, v := range cols {
		c[n] = v
		n++
	}
	if pos[len(pos)-1] != 1 {
		c[n] = c[n-1]
		n++
	}
	k, prev := 1, float32(0)
	src := pos
	if pos[0] == 0 {
		src = pos[1:]
	}
	uniform, step := true, float32(1)
	if len(src) > 0 {
		step = src[0]
	}
	for ; k < n; k++ {
		cur := float32(1)
		if k-1 < len(src) {
			cur = min(max(src[k-1], prev), 1)
		}
		uniform = uniform && abs32(step-(cur-prev)) <= 1.0/4096
		t[k], prev = cur, cur
	}
	switch {
	case uniform && n == 2:
		stage, N = StageTwo, 2
		for i := range 4 {
			f[0][i], b[0][i] = c[1][i]-c[0][i], c[0][i]
		}
	case uniform:
		stage, N = StageEven, uint32(n)
		gaps := float32(n - 1)
		for s := 0; s < n-1; s++ {
			for i := range 4 {
				v := (c[s+1][i] - c[s][i]) * gaps
				f[s][i], b[s][i] = v, c[s][i]-v*float32(s)/gaps
			}
		}
		f[n-1], b[n-1] = [4]float32{}, c[n-1]
	default:
		stage = StageAny
		lo, hi := 0, n-1
		if n > 2 {
			if c[0] == c[1] {
				lo = 1
			}
			if c[n-2] == c[n-1] {
				hi = n - 2
			}
		}
		m := 0
		f[m], b[m] = [4]float32{}, c[lo]
		m++
		tl, cl := t[lo], c[lo]
		for s := lo; s < hi; s++ {
			tr, cr := t[s+1], c[s+1]
			if tl < tr {
				for i := range 4 {
					v := (cr[i] - cl[i]) / (tr - tl)
					f[m][i], b[m][i] = v, cl[i]-mul(v, tl)
				}
				ts[m] = tl
				m++
			}
			tl, cl = tr, cr
		}
		ts[m] = tl
		f[m], b[m] = [4]float32{}, cl
		N = uint32(m + 1)
	}
	return stage, N
}

// skColor is color c, RGBA with red in the low byte, as Blink hands it to
// Skia, premultiplied if premul.
func skColor(c uint32, premul bool) [4]float32 {
	a := float32(c>>24) / 255
	var v [4]float32
	for k := range 3 {
		v[k] = float32(c>>(8*k)&0xff) / 255
		if premul {
			v[k] *= a
		}
	}
	v[3] = a
	return v
}

// radialExtent is a radial gradient's radii for center (cx, cy) in a w×h
// tile.
func radialExtent(img *style.Image, cx, cy, w, h float32) (float32, float32) {
	if img.Extent == style.ExtentExplicit {
		rx, ry := img.R[0], img.R[1]
		if img.Pct&1 != 0 {
			rx = rx * w / 100
		}
		if img.Pct&2 != 0 {
			ry = ry * h / 100
		}
		return rx, ry
	}
	sx := [2]float32{abs32(cx), abs32(w - cx)}
	sy := [2]float32{abs32(cy), abs32(h - cy)}
	far := img.Extent == style.ExtentFarthestSide || img.Extent == style.ExtentFarthestCorner
	pick := func(p [2]float32) float32 {
		if far {
			return max(p[0], p[1])
		}
		return min(p[0], p[1])
	}
	rx, ry := pick(sx), pick(sy)
	corner := img.Extent == style.ExtentFarthestCorner || img.Extent == style.ExtentClosestCorner
	if img.Ellipse == 0 {
		if corner {
			r := float32(math.Hypot(float64(rx), float64(ry)))
			return r, r
		}
		r := min(rx, ry)
		if far {
			r = max(rx, ry)
		}
		return r, r
	}
	if corner {
		return rx * math.Sqrt2, ry * math.Sqrt2
	}
	return rx, ry
}
