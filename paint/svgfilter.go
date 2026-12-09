package paint

import (
	"math"
	"sync"

	"github.com/samyfodil/avrid/kern"
	"github.com/samyfodil/avrid/layout"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/style"
)

// svgBuffers is how many layer-sized buffers an SVG filter of n
// primitives needs besides the layer: a result each, the source's alpha
// and linear colors, two converted inputs (the second is scratch for
// primitives of one input) and a blur's scratch.
func svgBuffers(n int) int { return n + 5 }

// svgNeeds is the buffers and row padding SVG filter prog needs on a
// layer w pixels wide.
func svgNeeds(mem *pagemem.Memory, prog pagemem.Ref, w int) (bufs, pad int) {
	_, prims := layout.FilterPrims(mem, prog)
	box := 0
	for i := range prims {
		switch prims[i].Kind {
		case layout.PrimBlur:
			box = max(box, kern.BlurBox(prims[i].V[0]), kern.BlurBox(prims[i].V[1]))
		case layout.PrimDropShadow:
			box = max(box, kern.BlurBox(prims[i].V[2]), kern.BlurBox(prims[i].V[3]))
		}
	}
	return svgBuffers(len(prims)), blurPad(w, box)
}

// svgRun is an SVG filter running on a layer.
type svgRun struct {
	w, h   int
	n      int // bytes in a buffer
	mem    *pagemem.Memory
	f      *layout.SVGFilter
	pix    []byte
	bufs   []byte
	prims  []layout.FilterPrim
	linear []bool // whether each result is in linear RGB
	pad    []byte
	srcIn  bool // the source is in linear RGB
	srcLin bool // the source in the other space has been made
	srcA   bool // the source alpha has been made
}

func (r *svgRun) buf(i int) []byte { return r.bufs[i*r.n : (i+1)*r.n] }

func (r *svgRun) result(i int) []byte { return r.buf(i) }
func (r *svgRun) alphaBuf() []byte    { return r.buf(len(r.prims)) }
func (r *svgRun) linBuf() []byte      { return r.buf(len(r.prims) + 1) }
func (r *svgRun) tmpBuf(k int) []byte { return r.buf(len(r.prims) + 2 + k) }
func (r *svgRun) blurBuf() []byte     { return r.buf(len(r.prims) + 4) }

// svgFilter runs SVG filter prog on the layer's pixels pix, w×h, in
// linear RGB if linear, with bufs (svgBuffers of them) and a blur's row
// padding. It reports whether the result is in linear RGB: as in Chrome,
// it stays in its last primitive's space until the filter list ends.
func svgFilter(mem *pagemem.Memory, prog pagemem.Ref, pix []byte, w, h int, bufs, pad []byte, linear bool) bool {
	f, prims := layout.FilterPrims(mem, prog)
	var lin [64]bool
	r := svgRun{w: w, h: h, n: 4 * w * h, mem: mem, f: f, pix: pix, bufs: bufs, prims: prims, linear: lin[:len(prims)], pad: pad, srcIn: linear}
	for i := range prims {
		r.prim(i)
		r.cut(r.result(i), prims[i].Sub)
	}
	out := r.result(len(prims) - 1)
	r.cut(out, f.Region)
	copy(pix, out)
	return r.linear[len(prims)-1]
}

// input is input in in linear RGB or not, in a buffer not to be changed;
// a converted one goes in scratch buffer k.
func (r *svgRun) input(in int32, linear bool, k int) []byte {
	switch {
	case in == layout.InSource:
		if linear == r.srcIn {
			return r.pix
		}
		if !r.srcLin {
			copy(r.linBuf(), r.pix)
			if linear {
				toLinear(r.linBuf())
			} else {
				toSRGB(r.linBuf())
			}
			r.srcLin = true
		}
		return r.linBuf()
	case in == layout.InAlpha:
		if !r.srcA {
			a := r.alphaBuf()
			for i := 0; i < len(a); i += 4 {
				a[i], a[i+1], a[i+2], a[i+3] = 0, 0, 0, r.pix[i+3]
			}
			r.srcA = true
		}
		return r.alphaBuf()
	case in < 0:
		t := r.tmpBuf(k)
		clear(t)
		return t
	}
	b := r.result(int(in))
	if r.linear[in] == linear {
		return b
	}
	t := r.tmpBuf(k)
	copy(t, b)
	if linear {
		toLinear(t)
	} else {
		toSRGB(t)
	}
	return t
}

// prim runs primitive i into its result.
func (r *svgRun) prim(i int) {
	p := &r.prims[i]
	lin := p.Linear != 0
	r.linear[i] = lin
	out := r.result(i)
	switch p.Kind {
	case layout.PrimFlood:
		c := p.Color
		if lin {
			c = linearColor(c)
		}
		kern.Fill(out, premultiply(c))
		return
	case layout.PrimMerge:
		clear(out)
		ins := r.mem.Slice(p.Ins+4, 4*r.mem.U32(p.Ins))
		for k := 0; k < len(ins); k += 4 {
			in := int32(uint32(ins[k]) | uint32(ins[k+1])<<8 | uint32(ins[k+2])<<16 | uint32(ins[k+3])<<24)
			src := r.input(in, lin, 0)
			r.over(out, src)
		}
		return
	case layout.PrimTurbulence:
		clear(out)
		r.turbulence(out, p)
		return
	case layout.PrimImage:
		r.linear[i] = false
		r.drawImage(out, p)
		return
	case layout.PrimTile:
		r.linear[i] = r.space(p.In[0], lin)
		r.tile(out, r.input(p.In[0], r.linear[i], 0), r.inArea(p.In[0]), r.area(p.Sub))
		return
	case layout.PrimDiffuse, layout.PrimSpecular:
		r.light(out, r.input(p.In[0], r.space(p.In[0], lin), 0), p, lin)
		return
	case layout.PrimDisplace:
		// The map is read in the primitive's color space, and the
		// pixels it moves stay in theirs.
		r.linear[i] = r.space(p.In[0], lin)
		r.displace(out, r.input(p.In[0], r.linear[i], 0), r.input(p.In[1], lin, 1), p)
		return
	case layout.PrimMorph:
		r.morph(out, r.input(p.In[0], lin, 0), p)
		return
	case layout.PrimConvolve:
		r.convolve(out, r.input(p.In[0], lin, 0), p, r.inArea(p.In[0]))
		return
	case layout.PrimComposite, layout.PrimBlend:
		a := r.input(p.In[0], lin, 0)
		b := r.input(p.In[1], lin, 1)
		if p.Kind == layout.PrimBlend {
			blendModes(out, a, b, p.Mode)
		} else {
			composite(out, a, b, p)
		}
		return
	}
	src := r.input(p.In[0], lin, 0)
	copy(out, src)
	switch p.Kind {
	case layout.PrimBlur:
		r.blur(out, p.V[0], p.V[1])
	case layout.PrimOffset:
		r.offset(out, p.V[0], p.V[1])
	case layout.PrimMatrix:
		m := matrixFixed(&p.V)
		for y := range r.h {
			kern.ColorMatrix(out[4*r.w*y:4*r.w*(y+1)], &m)
		}
	case layout.PrimTransfer:
		transfer(out, r.mem.Slice(p.LUT, 4*256))
	case layout.PrimDropShadow:
		// The shadow is the flood color through the blurred, offset
		// alpha, under the input.
		sh := r.tmpBuf(1)
		c := p.Color
		if lin {
			c = linearColor(c)
		}
		pc := premultiply(c)
		for k := 0; k < len(sh); k += 4 {
			a := uint32(out[k+3])
			for ch := range 4 {
				sh[k+ch] = byte((uint32(pc>>(8*ch)&0xff)*a + 127) / 255)
			}
		}
		r.blur(sh, p.V[2], p.V[3])
		r.offset(sh, p.V[0], p.V[1])
		r.over(sh, out)
		copy(out, sh)
	}
}

// cut clears b outside rectangle s (x0, y0, x1, y1).
func (r *svgRun) cut(b []byte, s [4]float32) {
	q := r.pixRect(s)
	x0, y0, x1, y1 := q[0], q[1], q[2], q[3]
	stride := 4 * r.w
	if x1 <= x0 || y1 <= y0 {
		clear(b)
		return
	}
	clear(b[:stride*y0])
	clear(b[stride*y1:])
	for y := y0; y < y1; y++ {
		clear(b[stride*y : stride*y+4*x0])
		clear(b[stride*y+4*x1 : stride*(y+1)])
	}
}

func clampInt(v float64, n int) int { return int(min(max(v, 0), float64(n))) }

// blur blurs b with standard deviations sx across and sy down, as
// feGaussianBlur does.
func (r *svgRun) blur(b []byte, sx, sy float32) {
	dx, dy := kern.BlurBox(sx), kern.BlurBox(sy)
	tmp := r.blurBuf()
	s := stage{w: r.w, h: r.h, buf: b, tmp: tmp}
	if dx >= 2 {
		s.kind, s.boxes = stBlurRows, kern.GaussBoxes(dx)
		for u := range s.units() {
			s.run(u, r.pad)
		}
		if dy < 2 {
			copy(b, tmp)
			return
		}
	} else if dy >= 2 {
		copy(tmp, b)
	}
	if dy >= 2 {
		s.kind, s.boxes = stBlurCols, kern.GaussBoxes(dy)
		for u := range s.units() {
			s.run(u, r.pad)
		}
	}
}

// offset moves b by dx, dy, rounded to whole pixels.
func (r *svgRun) offset(b []byte, fx, fy float32) {
	dx := int(math.Round(float64(min(max(fx, -1<<20), 1<<20))))
	dy := int(math.Round(float64(min(max(fy, -1<<20), 1<<20))))
	if dx == 0 && dy == 0 {
		return
	}
	stride := 4 * r.w
	tmp := r.blurBuf()
	clear(tmp)
	x0, x1 := max(dx, 0), min(r.w+dx, r.w)
	for y := max(dy, 0); y < min(r.h+dy, r.h) && x0 < x1; y++ {
		copy(tmp[stride*y+4*x0:stride*y+4*x1], b[stride*(y-dy)+4*(x0-dx):])
	}
	copy(b, tmp)
}

// over draws src over dst.
func (r *svgRun) over(dst, src []byte) {
	stride := 4 * r.w
	for y := range r.h {
		kern.Composite(dst[stride*y:stride*(y+1)], src[stride*y:stride*(y+1)], 255)
	}
}

// matrixFixed is color matrix m in kern.ColorMatrix's fixed point.
func matrixFixed(m *[20]float32) [20]int32 {
	var out [20]int32
	for i, v := range m {
		f := float64(v)
		if i%5 == 4 {
			f *= 255
		}
		out[i] = int32(math.Round(min(max(f, -kern.MatrixMax), kern.MatrixMax) * kern.MatrixOne))
	}
	return out
}

// composite is feComposite's operator on premultiplied a over b.
func composite(out, a, b []byte, p *layout.FilterPrim) {
	if p.Mode == layout.OpArithmetic {
		k1, k2, k3, k4 := float64(p.V[0]), float64(p.V[1]), float64(p.V[2]), float64(p.V[3])
		for i := 0; i < len(out); i += 4 {
			var v [4]float64
			for ch := range 4 {
				x, y := float64(a[i+ch])/255, float64(b[i+ch])/255
				v[ch] = min(max(float64(k1*x*y)+float64(k2*x)+float64(k3*y)+k4, 0), 1)
			}
			for ch := range 3 {
				v[ch] = min(v[ch], v[3])
			}
			for ch := range 4 {
				out[i+ch] = byte(math.Round(v[ch] * 255))
			}
		}
		return
	}
	for i := 0; i < len(out); i += 4 {
		aa, ba := uint32(a[i+3]), uint32(b[i+3])
		var fa, fb uint32 // a's and b's weights, of 255
		switch p.Mode {
		case layout.OpOver:
			fa, fb = 255, 255-aa
		case layout.OpIn:
			fa = ba
		case layout.OpOut:
			fa = 255 - ba
		case layout.OpAtop:
			fa, fb = ba, 255-aa
		case layout.OpXor:
			fa, fb = 255-ba, 255-aa
		case layout.OpLighter:
			fa, fb = 255, 255
		}
		for ch := range 4 {
			out[i+ch] = byte(min((uint32(a[i+ch])*fa+uint32(b[i+ch])*fb+127)/255, 255))
		}
	}
}

// blendModes is feBlend's mode with premultiplied a over b.
func blendModes(out, a, b []byte, mode uint32) {
	for i := 0; i < len(out); i += 4 {
		as, ab := uint32(a[i+3]), uint32(b[i+3])
		for ch := range 3 {
			cs, cb := uint32(a[i+ch]), uint32(b[i+ch])
			// Products are of 255².
			src, dst := cs*(255-ab), cb*(255-as)
			var mix uint32
			switch mode {
			case layout.BlendMultiply:
				mix = cs * cb
			case layout.BlendScreen:
				mix = cs*ab + cb*as - cs*cb
			case layout.BlendDarken:
				mix = min(cs*ab, cb*as)
			case layout.BlendLighten:
				mix = max(cs*ab, cb*as)
			case layout.BlendDifference:
				mix = cs*ab + cb*as - 2*min(cs*ab, cb*as)
			case layout.BlendExclusion:
				mix = cs*ab + cb*as - 2*cs*cb
			default:
				mix = cs * ab
			}
			out[i+ch] = byte(min((src+dst+mix+127)/255, 255))
		}
		out[i+3] = byte(as + ab - (as*ab+127)/255)
	}
}

// transfer runs straight color through lut's four tables.
func transfer(b, lut []byte) {
	for i := 0; i < len(b); i += 4 {
		a := uint32(b[i+3])
		var c [3]uint32
		if a != 0 {
			for ch := range 3 {
				c[ch] = min((uint32(b[i+ch])*255+a/2)/a, 255)
			}
		}
		na := uint32(lut[768+a])
		for ch := range 3 {
			b[i+ch] = byte((uint32(lut[256*ch+int(c[ch])])*na + 127) / 255)
		}
		b[i+3] = byte(na)
	}
}

// premultiply is straight color c (alpha in the top byte) premultiplied.
func premultiply(c uint32) uint32 {
	a := c >> 24
	out := a << 24
	for ch := range 3 {
		v := (c >> (8 * ch)) & 0xff
		out |= ((v*a + 127) / 255) << (8 * ch)
	}
	return out
}

// linearColor is straight sRGB color c in linear RGB.
func linearColor(c uint32) uint32 {
	out := c & 0xff000000
	for ch := range 3 {
		out |= uint32(srgbToLinear[c>>(8*ch)&0xff]) << (8 * ch)
	}
	return out
}

var srgbToLinear, linearToSRGB = func() (s2l, l2s [256]byte) {
	for i := range 256 {
		c := float64(i) / 255
		var l, s float64
		if c <= 0.04045 {
			l = c / 12.92
		} else {
			l = math.Pow((c+0.055)/1.055, 2.4)
		}
		if c <= 0.0031308 {
			s = c * 12.92
		} else {
			s = mul64(1.055, math.Pow(c, 1/2.4)) - 0.055
		}
		s2l[i], l2s[i] = byte(math.Round(l*255)), byte(math.Round(s*255))
	}
	return
}()

func toLinear(b []byte) { convert(b, &skLinear().toLinear) }
func toSRGB(b []byte)   { convert(b, &skLinear().toSRGB) }

// convert maps premultiplied pixels' colors through t, indexed by alpha
// and color.
func convert(b []byte, t *[256 * 256]byte) {
	for i := 0; i < len(b); i += 4 {
		a := int(b[i+3])
		if a == 0 {
			continue
		}
		row := t[a<<8 : a<<8+256]
		b[i], b[i+1], b[i+2] = row[b[i]], row[b[i+1]], row[b[i+2]]
	}
}

// skConversions match Skia's conversions of premultiplied 8-bit colors
// between sRGB and linear RGB, by alpha and color.
type skConversions struct{ toLinear, toSRGB [256 * 256]byte }

var skLinear = sync.OnceValue(func() *skConversions {
	// skcms's sRGB transfer function and the inverse it computes for it:
	// g, a, b, c, d, e, f.
	srgb := [7]float32{2.4, float32(1 / 1.055), float32(0.055 / 1.055), float32(1 / 12.92), 0.04045, 0, 0}
	inv := [7]float32{0.416666657, 1.137283325, 0, 12.920000076, 0.003130805, -0.054969788, 0}
	t := new(skConversions)
	for a := 1; a < 256; a++ {
		for c := range 256 {
			t.toLinear[a<<8|c] = skXform(byte(c), byte(a), &srgb)
			t.toSRGB[a<<8|c] = skXform(byte(c), byte(a), &inv)
		}
	}
	return t
})

// skXform matches Skia's raster pipeline taking a channel c of alpha a
// through transfer function tf: loaded as floats, unpremultiplied, the
// parametric curve, premultiplied and stored, rounding once. Its
// multiply-adds are fused, as on the x86-64 machines Chrome runs it on.
func skXform(c, a byte, tf *[7]float32) byte {
	const inv255 = float32(1.0 / 255)
	af := float32(float32(a) * inv255)
	v := float32(float32(c) * inv255)
	if s := 1 / af; s < float32(math.Inf(1)) {
		v = float32(v * s)
	} else {
		v = 0
	}
	if v <= tf[4] {
		v = fma32(tf[3], v, tf[6])
	} else {
		v = float32(layout.ApproxPowf(fma32(tf[1], v, tf[2]), tf[0]) + tf[5])
	}
	v = float32(v * af)
	return byte(math.RoundToEven(float64(float32(min(max(v, 0), 1) * 255))))
}

func fma32(a, b, c float32) float32 { return float32(math.FMA(float64(a), float64(b), float64(c))) }

// svgOp reports whether op is an SVG filter, and its program.
func svgOp(op *style.FilterOp) (pagemem.Ref, bool) {
	return pagemem.Ref(op.Color), op.Kind == style.FilterSVG
}
