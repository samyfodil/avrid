package paint

import (
	"hash/maphash"
	"reflect"
	"sync/atomic"
	"unsafe"

	"github.com/samyfodil/avrid/font"
	"github.com/samyfodil/avrid/layout"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/style"
)

// Bands is the number of bands of a canvas h pixels tall.
func Bands(h int) int { return (h + BandRows - 1) / BandRows }

// Hashes sets out[b] to a hash of what l draws in band b of its w×h
// canvas: the same for two lists that paint the band the same, in all
// likelihood different otherwise. A band that draws what cannot be told
// apart this way, an SVG filter's or pattern's, hashes to vary always.
// out holds Bands(h) entries.
func Hashes(l *layout.List, mem *pagemem.Memory, w, h int, out []uint64) {
	hs := hasher{l: l, mem: mem, cmds: l.Cmds.Slice(), clips: l.Clips.Slice()}
	// What every band is drawn with: its background and how its text is
	// antialiased.
	all := uint64(l.Background)
	if l.GrayText {
		all |= 1 << 32
	}
	for b := range out {
		out[b] = all
	}
	for _, r := range l.Order.Slice() {
		for i := r.Lo; i < r.Hi; i++ {
			c := &hs.cmds[i]
			b0, b1, ok := bandSpan(c, w, h)
			if !ok {
				continue
			}
			v := hs.cmd(c, 0)
			for b := b0; b <= min(b1, len(out)-1); b++ {
				out[b] = mix(out[b], v)
			}
		}
	}
}

var (
	hashSeed = maphash.MakeSeed()
	// volatile counts the hashes made to vary.
	volatile atomic.Uint64
)

func nextVolatile() uint64 { return volatile.Add(1) }

// vary is a hash made to vary, for what cannot be told apart by its
// records.
func (hs *hasher) vary() uint64 {
	hs.varied = true
	return nextVolatile()
}

type hasher struct {
	l     *layout.List
	mem   *pagemem.Memory
	cmds  []layout.Cmd
	clips []layout.Clip
	// frames are the images of l's frames' documents, once one is asked
	// for.
	frames map[pagemem.Ref]bool
	// varied is set once a hash is made to vary.
	varied bool
	// masks are the hashes of the layer masks of the layers open, which
	// their CmdLayerEnds share.
	masks []maskHash
}

type maskHash struct {
	ref pagemem.Ref
	v   uint64
}

func mix(h, v uint64) uint64 {
	h ^= v + 0x9e3779b97f4a7c15 + h<<6 + h>>2
	return h * 0xbf58476d1ce4e5b9
}

func bytesOf[T any](v *T) []byte {
	return unsafe.Slice((*byte)(unsafe.Pointer(v)), unsafe.Sizeof(*v))
}

// hashOf hashes *v, a value with no padding, whose bytes are all its.
func hashOf[T any](v *T) uint64 { return maphash.Bytes(hashSeed, bytesOf(v)) }

// The fields of the records with padding between or after them, which
// holds what page memory held before them.
var (
	layerMaskFields = fieldsOf[layout.LayerMask]()
	shadowFields    = fieldsOf[layout.BoxShadow]()
	maskFillFields  = fieldsOf[layout.MaskFill]()
	shapeFields     = fieldsOf[layout.Shape]()
	imageFields     = fieldsOf[layout.Image]()
	imageXfFields   = fieldsOf[layout.ImageXf]()
)

// hashFields hashes the bytes of *v in spans, its fields'.
func hashFields[T any](v *T, spans [][2]uintptr) uint64 {
	b := bytesOf(v)
	var h maphash.Hash
	h.SetSeed(hashSeed)
	for _, s := range spans {
		h.Write(b[s[0]:s[1]])
	}
	return h.Sum64()
}

// fieldsOf is the spans of bytes T's fields hold, those next to each other
// joined.
func fieldsOf[T any]() [][2]uintptr {
	var spans [][2]uintptr
	var walk func(t reflect.Type, at uintptr)
	walk = func(t reflect.Type, at uintptr) {
		switch {
		case t.Kind() == reflect.Struct:
			for i := range t.NumField() {
				walk(t.Field(i).Type, at+t.Field(i).Offset)
			}
		case t.Kind() == reflect.Array && padded(t.Elem()):
			for i := range t.Len() {
				walk(t.Elem(), at+uintptr(i)*t.Elem().Size())
			}
		case t.Size() > 0:
			if n := len(spans); n > 0 && spans[n-1][1] == at {
				spans[n-1][1] = at + t.Size()
			} else {
				spans = append(spans, [2]uintptr{at, at + t.Size()})
			}
		}
	}
	walk(reflect.TypeFor[T](), 0)
	return spans
}

// padded reports whether a value of type t has bytes no field holds.
func padded(t reflect.Type) bool {
	switch t.Kind() {
	case reflect.Struct:
		end := uintptr(0)
		for i := range t.NumField() {
			f := t.Field(i)
			if f.Offset != end || padded(f.Type) {
				return true
			}
			end = f.Offset + f.Type.Size()
		}
		return end != t.Size()
	case reflect.Array:
		return padded(t.Elem())
	}
	return false
}

func (hs *hasher) bytes(ref pagemem.Ref, n int) uint64 {
	if ref == 0 || n <= 0 {
		return 0
	}
	return maphash.Bytes(hashSeed, hs.mem.Slice(ref, uint32(n)))
}

// maxDepth bounds the layers nested in layers hashed.
const maxDepth = 32

// cmd hashes command c and what it refers to that it is not made from:
// a record's own fields, which buffers made from them follow, a
// gradient, an image's pixels unless they never change, a filter list, a
// layer's commands.
func (hs *hasher) cmd(c *layout.Cmd, depth int) uint64 {
	x := *c
	var v uint64
	if x.Clip != 0 {
		v = mix(v, hashOf(&hs.clips[x.Clip-1]))
		x.Clip = 1
	}
	mem := hs.mem
	switch x.Kind {
	case layout.CmdMask, layout.CmdMaskPipe:
		v = mix(v, hs.bytes(x.Mask, int(x.W)*int(x.H)))
		x.Mask = 0
	case layout.CmdMaskTwo:
		v = mix(v, hs.bytes(x.Mask, 2*int(x.W)*int(x.H)))
		x.Mask = 0
	case layout.CmdGlyphLCDMask, layout.CmdGlyphGrayMask:
		v = mix(v, hs.bytes(x.Mask, font.LCDStride(int(x.W))*int(x.H)))
		x.Mask = 0
	case layout.CmdImage:
		if hs.frame(x.Mask) {
			// A frame's document is painted into its image as paint
			// reaches it.
			return hs.vary()
		}
		v = mix(v, hs.image(x.Mask))
		x.Mask = 0
	case layout.CmdLayer, layout.CmdLayerEnd:
		if x.Kind == layout.CmdLayerEnd && x.Color&layout.LayerSaved != 0 {
			v = mix(v, hs.bytes(x.Mask, 4+16*len(layout.LayerOpRects(mem, x.Mask))))
			x.Mask = 0
		} else if x.Mask != 0 {
			v = mix(v, hs.layerMask(x.Mask, x.Kind == layout.CmdLayerEnd))
			x.Mask = 0
		}
	case layout.CmdShape:
		v = mix(v, hs.shape(x.Mask))
		x.Mask = 0
	case layout.CmdShadow:
		bs := *(*layout.BoxShadow)(mem.Ptr(x.Mask))
		v = mix(v, hs.bytes(bs.Mask, int(bs.MW)*int(bs.MH)))
		v = mix(v, hs.bytes(bs.Tiles, corners(bs.TW, bs.TH)))
		v = mix(v, hs.bytes(bs.BTiles, corners(bs.BW, bs.BH)))
		bs.Mask, bs.Tiles, bs.BTiles = 0, 0, 0
		v = mix(v, hashFields(&bs, shadowFields))
		x.Mask = 0
	case layout.CmdMaskFill:
		mf := *(*layout.MaskFill)(mem.Ptr(x.Mask))
		if mf.Grad != 0 {
			v = mix(v, hashOf((*layout.Gradient)(mem.Ptr(mf.Grad))))
			mf.Grad = 0
		}
		if mf.Cov != 0 && !mf.LCD && !mf.Font {
			v = mix(v, hs.bytes(mf.Cov, int(x.W)*int(x.H)))
			mf.Cov = 0
		}
		v = mix(v, hashFields(&mf, maskFillFields))
		x.Mask = 0
	case layout.CmdImageXf:
		xi := *(*layout.ImageXf)(mem.Ptr(x.Mask))
		v = mix(v, hs.image(xi.Img))
		if xi.Cov != 0 {
			v = mix(v, hs.bytes(xi.Cov, int(x.W)*int(x.H)))
		}
		xi.Img, xi.Cov = 0, 0
		v = mix(v, hashFields(&xi, imageXfFields))
		x.Mask = 0
	case layout.CmdXform:
		v = mix(v, hs.xform(x.Mask, depth))
		x.Mask = 0
	case layout.CmdBackdrop:
		bd := *(*layout.Backdrop)(mem.Ptr(x.Mask))
		v = mix(v, hs.filters(bd.Filter))
		bd.Filter = 0
		v = mix(v, hashOf(&bd))
		x.Mask = 0
	}
	return mix(v, hashOf(&x))
}

// layerMask hashes LayerMask ref once for a layer and its end.
func (hs *hasher) layerMask(ref pagemem.Ref, end bool) uint64 {
	for i := len(hs.masks) - 1; i >= 0; i-- {
		if m := hs.masks[i]; m.ref == ref {
			if end {
				hs.masks = hs.masks[:i]
			}
			return m.v
		}
	}
	lm := *(*layout.LayerMask)(hs.mem.Ptr(ref))
	var v uint64
	if lm.Shape != 0 {
		v = mix(v, hs.clipShape(lm.Shape))
	}
	if lm.Cov != 0 {
		v = mix(v, hs.bytes(lm.Cov, int(lm.CovRect[2]-lm.CovRect[0])*int(lm.CovRect[3]-lm.CovRect[1])))
	}
	v = mix(v, hs.bytes(lm.Tiles, corners(lm.TW, lm.TH)))
	lm.Shape, lm.Cov, lm.Tiles = 0, 0, 0
	v = mix(v, hashFields(&lm, layerMaskFields))
	if !end {
		hs.masks = append(hs.masks, maskHash{ref, v})
	}
	return v
}

func (hs *hasher) frame(ref pagemem.Ref) bool {
	if hs.l.Frames.Len() == 0 {
		return false
	}
	if hs.frames == nil {
		hs.frames = make(map[pagemem.Ref]bool, hs.l.Frames.Len())
		for _, fr := range hs.l.Frames.Slice() {
			hs.frames[fr.Image] = true
		}
	}
	return hs.frames[ref]
}

func (hs *hasher) clipShape(ref pagemem.Ref) uint64 {
	cs := *(*layout.ClipShape)(hs.mem.Ptr(ref))
	v := mix(mix(hs.bytes(cs.Verbs, int(cs.NV)), hs.bytes(cs.Pts, 8*int(cs.NP))), hs.bytes(cs.Weights, 4*int(cs.NW)))
	cs.Verbs, cs.Pts, cs.Weights = 0, 0, 0
	return mix(v, hashOf(&cs))
}

func (hs *hasher) shape(ref pagemem.Ref) uint64 {
	sh := *(*layout.Shape)(hs.mem.Ptr(ref))
	var v uint64
	switch {
	case sh.Fill != 0 && sh.FillImage != 0:
		v = hs.image(sh.Fill)
		sh.Fill = 0
	case sh.Fill != 0:
		v = hashOf((*layout.Gradient)(hs.mem.Ptr(sh.Fill)))
		sh.Fill = 0
	}
	if sh.Base != 0 {
		v = mix(v, hs.image(sh.Base))
		sh.Base = 0
	}
	if sh.Grad != 0 {
		v = mix(v, hashOf((*layout.Gradient)(hs.mem.Ptr(sh.Grad))))
		sh.Grad = 0
	}
	n := corners(sh.TW, sh.TH)
	v = mix(mix(v, hs.bytes(sh.Tiles, n)), hs.bytes(sh.Two, n))
	v = mix(v, hs.bytes(sh.Starts, int(sh.SW*(sh.SB[0]+sh.SB[1]))))
	sh.Tiles, sh.Two, sh.Starts = 0, 0, 0
	return mix(v, hashFields(&sh, shapeFields))
}

// corners is the size of corner tiles w[i]×h[i] laid one after another.
func corners(w, h [4]int32) int {
	n := 0
	for i := range w {
		n += int(w[i]) * int(h[i])
	}
	return n
}

// image hashes Image record ref: its pixels too unless they never change
// or its version names them.
func (hs *hasher) image(ref pagemem.Ref) uint64 {
	if ref == 0 {
		return 0
	}
	im := *(*layout.Image)(hs.mem.Ptr(ref))
	v := uint64(0)
	if !im.Kept && im.Ver == 0 {
		v = hs.bytes(im.Pix, 4*(int(im.W)+1)*(int(im.H)+1))
		im.Pix, im.JPEG = 0, 0
	}
	im.Mips, im.Kept = 0, false
	return mix(v, hashFields(&im, imageFields))
}

func (hs *hasher) filters(ref pagemem.Ref) uint64 {
	ops := style.Filters(hs.mem, ref)
	if len(ops) == 0 {
		return 0
	}
	var v uint64
	for _, op := range ops {
		if op.Kind == style.FilterSVG {
			v = mix(v, hs.svgFilter(pagemem.Ref(op.Color)))
			op.Color = 0
		}
		v = mix(v, hashOf(&op))
	}
	return v
}

// svgFilter hashes SVG filter program prog, with the tables, inputs and
// images its primitives refer to.
func (hs *hasher) svgFilter(prog pagemem.Ref) uint64 {
	f, prims := layout.FilterPrims(hs.mem, prog)
	v := hashOf(f)
	for _, p := range prims {
		if p.Ins != 0 {
			v = mix(v, hs.bytes(p.Ins, 4+4*int(hs.mem.U32(p.Ins))))
		}
		switch {
		case p.LUT == 0:
		case p.Kind == layout.PrimTransfer:
			v = mix(v, hs.bytes(p.LUT, 4*256))
		case p.Kind == layout.PrimConvolve:
			v = mix(v, hs.bytes(p.LUT, 4*int(p.V[layout.ConvW])*int(p.V[layout.ConvH])))
		case p.Kind == layout.PrimImage:
			v = mix(v, hs.image(p.LUT))
		default:
			return hs.vary()
		}
		p.Ins, p.LUT = 0, 0
		v = mix(v, hashOf(&p))
	}
	return v
}

// xform hashes layer ref, its commands included.
func (hs *hasher) xform(ref pagemem.Ref, depth int) uint64 {
	xf := *(*layout.Xform)(hs.mem.Ptr(ref))
	if depth >= maxDepth || xf.Pattern != 0 {
		return hs.vary()
	}
	v := mix(hs.filters(xf.Filter), hs.filters(xf.Backdrop))
	if xf.MaskBy != 0 {
		v = mix(v, hs.xform(xf.MaskBy, depth+1))
	}
	if xf.Cov != 0 {
		v = mix(v, hs.bytes(xf.Cov, int(xf.CovRect[2]-xf.CovRect[0])*int(xf.CovRect[3]-xf.CovRect[1])))
	}
	if xf.BdMask != 0 {
		v = mix(v, hs.bytes(xf.BdMask, int(xf.BdRect[2]-xf.BdRect[0])*int(xf.BdRect[3]-xf.BdRect[1])))
	}
	if xf.Lo < xf.Hi {
		for _, r := range hs.l.Sub.Slice()[xf.Lo:xf.Hi] {
			for i := r.Lo; i < r.Hi; i++ {
				if c := &hs.cmds[i]; c.Draws() {
					v = mix(v, hs.cmd(c, depth+1))
				}
			}
		}
	}
	xf.Lo, xf.Hi, xf.Buf, xf.Need, xf.Under = 0, 0, 0, 0, 0
	xf.Filter, xf.Backdrop, xf.MaskBy, xf.Cov, xf.BdMask = 0, 0, 0, 0, 0
	xf.Rec, xf.End = 0, 0
	return mix(v, hashOf(&xf))
}

// has reports whether set holds band b; a nil set holds them all.
func has(set []uint64, b int) bool { return set == nil || set[b>>6]&(1<<(b&63)) != 0 }

// widen adds to set the bands of each backdrop or frame at the top level
// that has one of its bands in it: it reads all it covers, drawn up to
// Widen adds to bands set, of l drawn on a w×h buffer, those Paint paints
// with them: all the bands of a backdrop or frame that some are in.
func Widen(l *layout.List, mem *pagemem.Memory, set []uint64, w, h int) {
	p := painter{l: l, mem: mem}
	p.widen(set, w, h)
}

// it.
func (p *painter) widen(set []uint64, w, h int) {
	if p.l.Backdrops == 0 && p.l.Frames.Len() == 0 {
		// Then each band is painted from its own commands alone.
		return
	}
	cmds := p.l.Cmds.Slice()
	for changed := true; changed; {
		changed = false
		depth := 0
		for _, r := range p.l.Order.Slice() {
			for i := r.Lo; i < r.Hi; i++ {
				c := &cmds[i]
				switch c.Kind {
				case layout.CmdLayer:
					depth++
					continue
				case layout.CmdLayerEnd:
					depth--
					continue
				case layout.CmdBackdrop:
				case layout.CmdImage:
					if p.frameOf(c) < 0 {
						continue
					}
				case layout.CmdXform:
					if (*layout.Xform)(p.mem.Ptr(c.Mask)).Backdrop == 0 {
						continue
					}
				default:
					continue
				}
				b0, b1, ok := bandSpan(c, w, h)
				if depth != 0 || !ok {
					continue
				}
				any, all := false, true
				for b := b0; b <= b1; b++ {
					in := has(set, b)
					any, all = any || in, all && in
				}
				if any && !all {
					for b := b0; b <= b1; b++ {
						set[b>>6] |= 1 << (b & 63)
					}
					changed = true
				}
			}
		}
	}
}

// drawsIn reports whether backdrop or frame c, on fb, is in the bands
// painted.
func (p *painter) drawsIn(c *layout.Cmd, fb []byte, w, h int) bool {
	if p.set == nil || len(fb) == 0 || len(p.top) == 0 || &fb[0] != &p.top[0] {
		return true
	}
	b0, _, ok := bandSpan(c, w, h)
	return ok && has(p.set, b0)
}

// layerKey hashes what layer xf of l holds, drawn and filtered, whatever
// its matrix and opacity: false if that cannot be told apart this way.
func layerKey(l *layout.List, mem *pagemem.Memory, xf *layout.Xform) (uint64, bool) {
	hs := hasher{l: l, mem: mem, cmds: l.Cmds.Slice(), clips: l.Clips.Slice()}
	v := hs.filters(xf.Filter)
	for _, r := range l.Sub.Slice()[xf.Lo:xf.Hi] {
		for i := r.Lo; i < r.Hi; i++ {
			if c := &hs.cmds[i]; c.Draws() {
				v = mix(v, hs.cmd(c, 1))
			}
		}
	}
	k := struct {
		W, H                  int32
		Org, Corner, Reach    [2]int32
		Tiled, MaskKind, Gray uint32
	}{xf.W, xf.H, xf.Org, xf.Corner, xf.Reach, xf.Tiled, uint32(xf.MaskKind)<<16 | uint32(xf.MaskOp), 0}
	if l.GrayText {
		k.Gray = 1
	}
	return mix(v, hashOf(&k)), !hs.varied
}
