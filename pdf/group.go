package pdf

import (
	"math"

	"github.com/samyfodil/avrid/canvas"
)

// maxLayerPixels bounds a transparency layer or soft mask.
const maxLayerPixels = 1 << 26

// softMask is a soft mask an ExtGState sets (§11.6.5.2): its dictionary,
// and the CTM it was set under, which places its group.
type softMask struct {
	dict Dict
	ctm  canvas.Matrix
}

// maskCache keeps the last soft mask drawn, which the objects after it
// that it masks over the same pixels use again.
type maskCache struct {
	sm     *softMask
	dev    canvas.Matrix
	x0, y0 int
	w, h   int
	pix    []byte
	ok     bool
}

// group is a form's transparency group (§11.6.6): whether it is one, and
// whether it is isolated.
func (d *Document) group(s *Stream) (isGroup, isolated bool) {
	g, ok := d.resolve(s.Dict["Group"]).(Dict)
	if !ok {
		return false, false
	}
	if n, _ := d.resolve(g["S"]).(Name); n != "Transparency" {
		return false, false
	}
	i, _ := d.resolve(g["I"]).(bool)
	return true, i
}

// layer draws what draw draws into a transparent layer over device box b
// within the clip, masks it by soft mask sm and alpha, and composites it
// with op: PDFium's CPDF_RenderStatus::ProcessTransparency. Inside, draw
// sees the device moved to the layer's origin and, unless inherit, no
// soft mask and normal blending.
func (r *renderer) layer(b [4]int, sm *softMask, alpha float64, op canvas.Op, inherit bool, draw func()) {
	r.layerMask(b, sm, alpha, op, inherit, nil, draw)
}

// layerMask is layer, the layer also multiplied by the coverage cover
// gives for its rectangle, if cover is not nil.
func (r *renderer) layerMask(b [4]int, sm *softMask, alpha float64, op canvas.Op, inherit bool, cover func(x0, y0, w, h int) []byte, draw func()) {
	cl := r.gs.clip
	x0, y0 := max(b[0], cl[0]), max(b[1], cl[1])
	x1, y1 := min(b[2], cl[2]), min(b[3], cl[3])
	if x1 <= x0 || y1 <= y0 || r.depth >= maxFormDepth {
		return
	}
	w, h := x1-x0, y1-y0
	if w*h > maxLayerPixels {
		return
	}
	s := canvas.NewSurface(r.mem, w, h)
	defer s.Close()
	c, dev, stack, gs := r.c, r.dev, r.stack, r.gs
	r.c = canvas.NewContext(s, r.fc)
	r.dev = canvas.Matrix{1, 0, 0, 1, -float64(x0), -float64(y0)}.Mul(dev)
	r.stack = nil
	r.gs.clip = [4]int{0, 0, w, h}
	if !inherit {
		r.gs.smask, r.gs.op = nil, canvas.OpSourceOver
	}
	r.depth++
	draw()
	r.depth--
	r.c, r.dev, r.stack = c, dev, stack
	r.gs.clip, r.gs.smask, r.gs.op = gs.clip, gs.smask, gs.op
	pix, stride := s.Pix(), s.Stride()
	if cover != nil {
		multiplyMask(pix, stride, w, h, cover(x0, y0, w, h))
	}
	if sm != nil {
		// A mask without a group hides nothing: PDFium makes no mask bitmap.
		if m := r.softMaskPixels(sm, x0, y0, w, h); m != nil {
			multiplyMask(pix, stride, w, h, m)
		}
	}
	r.c.Save()
	r.c.SetTransform(1, 0, 0, 1, 0, 0)
	r.c.SetOp(op)
	r.c.SetAlpha(alpha)
	r.c.Composite(pix, w, h, stride, x0, y0)
	r.c.Restore()
}

// multiplyMask multiplies the w×h premultiplied pixels pix by mask m, w
// a row.
func multiplyMask(pix []byte, stride, w, h int, m []byte) {
	for y := range h {
		row := pix[y*stride:]
		mrow := m[y*w:]
		for x := range w {
			k := uint32(mrow[x])
			if k == 255 {
				continue
			}
			p := row[4*x : 4*x+4 : 4*x+4]
			for i := range p {
				p[i] = uint8((uint32(p[i])*k + 127) / 255)
			}
		}
	}
}

// deviceBox is the device box of rectangle b through m, its outer
// pixels.
func deviceBox(b rect, m canvas.Matrix) [4]int {
	lo, hi := [2]float64{math.Inf(1), math.Inf(1)}, [2]float64{math.Inf(-1), math.Inf(-1)}
	for _, p := range [4][2]float64{{b.x0, b.y0}, {b.x1, b.y0}, {b.x1, b.y1}, {b.x0, b.y1}} {
		x, y := m.Apply(p[0], p[1])
		lo[0], lo[1], hi[0], hi[1] = min(lo[0], x), min(lo[1], y), max(hi[0], x), max(hi[1], y)
	}
	if !(lo[0] <= hi[0] && lo[1] <= hi[1]) {
		return [4]int{}
	}
	clampi := func(v float64) int { return int(max(min(v, 1<<30), -1<<30)) }
	return [4]int{clampi(math.Floor(lo[0])), clampi(math.Floor(lo[1])), clampi(math.Ceil(hi[0])), clampi(math.Ceil(hi[1]))}
}

// softMaskPixels draws soft mask sm over the device rectangle x0, y0,
// w×h and gives its values a pixel, w a row: the luminosity of its group
// over its backdrop color, or the group's alpha, through its transfer
// function, as PDFium's CPDF_RenderStatus::LoadSMask has them. It is nil
// if the mask has no group.
func (r *renderer) softMaskPixels(sm *softMask, x0, y0, w, h int) []byte {
	mc := &r.masks
	if mc.ok && mc.sm == sm && mc.dev == r.dev && mc.x0 == x0 && mc.y0 == y0 && mc.w == w && mc.h == h {
		return mc.pix
	}
	g, ok := r.d.resolve(sm.dict["G"]).(*Stream)
	if !ok {
		return nil
	}
	lum := true
	if n, _ := r.d.resolve(sm.dict["S"]).(Name); n == "Alpha" {
		lum = false
	}
	s := canvas.NewSurface(r.mem, w, h)
	defer s.Close()
	c := canvas.NewContext(s, r.fc)
	if lum {
		c.SetFill(canvas.Paint{Color: r.maskBackdrop(sm.dict, g)})
		c.FillRect(0, 0, float64(w), float64(h))
	}
	sub := r.sub(c, canvas.Matrix{1, 0, 0, 1, -float64(x0), -float64(y0)}.Mul(r.dev))
	sub.pageRes = r.pageRes
	sub.gs.ctm = sm.ctm
	sub.form(g, r.pageRes)
	r.ops = sub.ops
	var tr [256]byte
	for i := range tr {
		tr[i] = byte(i)
	}
	if fo := r.d.resolve(sm.dict["TR"]); fo != nil {
		switch fo.(type) {
		case Dict, *Stream:
			if fn := r.d.function(fo, 0); fn != nil {
				for i := range tr {
					out := fn.eval([]float64{float64(i) / 255})
					if len(out) > 0 {
						tr[i] = byte(min(max(math.Round(out[0]*255), 0), 255))
					}
				}
			}
		}
	}
	ref := r.scratch.Alloc(uint32(w*h), 8)
	out := r.scratch.Memory().Slice(ref, uint32(w*h))
	pix, stride := s.Pix(), s.Stride()
	for y := range h {
		row := pix[y*stride:]
		o := out[y*w : (y+1)*w]
		for x := range o {
			p := row[4*x : 4*x+4 : 4*x+4]
			if lum {
				// FXRGB2GRAY.
				o[x] = tr[(uint32(p[2])*11+uint32(p[1])*59+uint32(p[0])*30)/100]
			} else {
				o[x] = tr[p[3]]
			}
		}
	}
	*mc = maskCache{sm: sm, dev: r.dev, x0: x0, y0: y0, w: w, h: h, pix: out, ok: true}
	return out
}

// maskBackdrop is the color a luminosity soft mask's group is drawn
// over: its BC in the group's color space, else black, as PDFium's
// CPDF_RenderStatus::GetBackgroundColor gives it.
func (r *renderer) maskBackdrop(sm Dict, g *Stream) uint32 {
	const black = 0xff000000
	bc := r.d.nums(sm["BC"])
	if len(bc) == 0 {
		return black
	}
	gd, _ := r.d.resolve(g.Dict["Group"]).(Dict)
	if gd == nil || gd["CS"] == nil {
		return black
	}
	cs := r.d.colorSpace(gd["CS"], nil, 0)
	if cs == nil {
		return black
	}
	switch cs.kind {
	case 'g', 'r', 'k':
	default:
		return black
	}
	v := make([]float64, max(cs.n, len(bc)))
	copy(v, bc)
	rr, gg, bb := cs.rgb(v[:cs.n])
	return 0xff000000 | uint32(rr*255)&0xff | (uint32(gg*255)&0xff)<<8 | (uint32(bb*255)&0xff)<<16
}
