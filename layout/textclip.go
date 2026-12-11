package layout

import (
	"unsafe"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/font"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/style"
)

// A background with background-clip: text is painted through the glyphs
// of the box's text, as Blink paints it into a layer the text then masks
// with its gray coverage. Each glyph gets a CmdMaskFill under it, which
// draws nothing until the box's background is known: a block's once it is
// laid out, an inline box's once its lines are, its fragments' areas laid
// side by side as box-decoration-break: slice lays them.

// textFill is the fill of a glyph drawn at cmd, w×h, waiting for the box
// of style key.
type textFill struct {
	cmd  uint32
	mf   pagemem.Ref
	w, h int32
	key  uintptr
}

// fillBox is a box whose background is clipped to its text: its style,
// border box, and its paint, the gradient Grad tiled from Org or Color.
// An inline box's fragment has its element n.
type fillBox struct {
	key   uintptr
	s     *style.Style
	n     dom.Ref
	box   [4]int32
	grad  pagemem.Ref
	org   [2]int32
	color uint32
	// area and tile are the positioning area and tile size grad was
	// placed with at org.
	area [4]int32
	tile [2]int32
}

// textKeys sets fillKeys to the styles of the boxes whose backgrounds
// text in style s is painted with: s's own if it clips its background to
// text, then those of its ancestors that do, nearest first.
func (e *engine) textKeys(s *style.Style) {
	n := 0
	if s.Ext != 0 && s.X(e.mem).BgFlags&style.BgClipText != 0 {
		e.fillKeys[0], n = uintptr(unsafe.Pointer(s)), 1
	}
	for ref := s.TextFill; ref != 0 && n < len(e.fillKeys); n++ {
		o := (*style.Style)(e.mem.Ptr(ref))
		e.fillKeys[n] = uintptr(unsafe.Pointer(o))
		ref = o.TextFill
	}
}

// fillGlyph adds the fills of glyph m at (x, y), the outermost box's
// first, each painted when its box is placed.
func (e *engine) fillGlyph(x, y int32, m font.Glyph) {
	if e.fills.Cap() == 0 {
		e.fills = pagemem.NewVec[textFill](e.scratch, 64)
	}
	for i := len(e.fillKeys) - 1; i >= 0; i-- {
		if e.fillKeys[i] == 0 {
			continue
		}
		mf := e.frame.Alloc(uint32(unsafe.Sizeof(MaskFill{})), 4)
		*(*MaskFill)(e.mem.Ptr(mf)) = MaskFill{Cov: m.Mask, LCD: m.LCD, Gray: true, Font: !m.LCD}
		e.fills.Push(textFill{cmd: uint32(e.list.add(CmdMaskFill, x, y, 0, 0, 0, mf)), mf: mf, w: int32(m.W), h: int32(m.H), key: e.fillKeys[i]})
	}
}

// fillIn paints fill f with b's background if its glyph is in b's box.
func (e *engine) fillIn(f *textFill, b *fillBox) bool {
	if int(f.cmd) >= e.list.Cmds.Len() {
		return false
	}
	c := e.list.Cmds.At(int(f.cmd))
	if c.Kind != CmdMaskFill || c.Mask != f.mf {
		return false
	}
	cx, cy := c.X+f.w/2, c.Y+f.h/2
	if cx < b.box[0] || cx >= b.box[2] || cy < b.box[1] || cy >= b.box[3] {
		return false
	}
	mf := (*MaskFill)(e.mem.Ptr(f.mf))
	switch {
	case b.grad != 0:
		mf.Grad, mf.Org = b.grad, [2]int32{b.org[0] - c.X, b.org[1] - c.Y}
		c.W, c.H = f.w, f.h
		if e.places.Cap() > 0 {
			e.places.Push(placed{key: b.key, mf: f.mf, org: b.org, area: b.area, tile: b.tile})
		}
	case b.color>>24 != 0:
		c.Kind, c.Mask, c.Color, c.W, c.H = CmdGlyph, mf.Cov, b.color, f.w, f.h
		if mf.LCD {
			c.Kind = CmdGlyphGray
		}
	}
	return true
}

// textBox paints the fills of the text of the block of style s, border
// box b with radii r, or of inline box n's fragment b, once its lines are
// placed (see textFragments).
func (e *engine) textBox(s *style.Style, b [4]int32, r *[4][2]float32, n dom.Ref) {
	if e.dry {
		return
	}
	fb := fillBox{key: uintptr(unsafe.Pointer(s)), s: s, n: n, box: b, color: s.Background}
	if n != 0 {
		if e.fillBoxes.Cap() == 0 {
			e.fillBoxes = pagemem.NewVec[fillBox](e.scratch, 8)
		}
		e.fillBoxes.Push(fb)
		return
	}
	origin, _, _ := e.bgAreas(s.X(e.mem).BgFlags, s, b, r)
	e.textPaint(s, origin, &fb)
	e.paintFills(&fb)
}

// textFragments paints the fills of the inline boxes whose fragments were
// placed since from, each fragment's background positioned in an area as
// wide as all of them, offset by the widths of those before it.
func (e *engine) textFragments(from int) {
	bs := e.fillBoxes.Slice()[from:]
	for i := range bs {
		if bs[i].n == 0 {
			continue
		}
		var before, total int32
		for j := range bs {
			if bs[j].n == bs[i].n && bs[j].key == bs[i].key {
				if j < i {
					before += bs[j].box[2] - bs[j].box[0]
				}
				total += bs[j].box[2] - bs[j].box[0]
			}
		}
		fb := bs[i]
		s := fb.s
		x0 := fb.box[0] - before
		var r [4][2]float32
		origin, _, _ := e.bgAreas(s.X(e.mem).BgFlags, s, [4]int32{x0, fb.box[1], x0 + total, fb.box[3]}, &r)
		e.textPaint(s, origin, &fb)
		e.paintFills(&fb)
	}
	e.fillBoxes.Truncate(from)
}

// paintFills paints the fills waiting for b that its box holds.
func (e *engine) paintFills(b *fillBox) {
	fs := e.fills.Slice()
	n := 0
	for i := range fs {
		if fs[i].key == b.key && e.fillIn(&fs[i], b) {
			continue
		}
		fs[n] = fs[i]
		n++
	}
	e.fills.Truncate(n)
}

// textPaint sets b's paint to the top layer of s's background images if
// it is a gradient, placed in positioning area origin as bgLayers places
// it.
func (e *engine) textPaint(s *style.Style, origin [4]int32, b *fillBox) {
	if s.BgImage == 0 {
		return
	}
	img, stops := style.GetImage(e.mem, s.BgImage)
	if img.Kind != style.ImageLinear && img.Kind != style.ImageRadial && img.Kind != style.ImageConic {
		return
	}
	x := s.X(e.mem)
	ow, oh := float32(origin[2]-origin[0]), float32(origin[3]-origin[1])
	tw, th := bgSize(x.Layer(e.mem, 1, 0), ow, oh, 0, 0)
	if tw < 1 || th < 1 {
		return
	}
	pos := x.Layer(e.mem, 0, 0)
	iw, ih := max(snap(tw), 1), max(snap(th), 1)
	tx := float32(origin[0]) + pos.Pos[0] + mul(pos.Pct[0]/100, ow-float32(iw))
	ty := float32(origin[1]) + pos.Pos[1] + mul(pos.Pct[1]/100, oh-float32(ih))
	b.grad = e.gradient(s.BgImage, img, stops, float32(iw), float32(ih))
	b.org = [2]int32{snap(tx), snap(ty)}
	b.area, b.tile = origin, [2]int32{iw, ih}
}
