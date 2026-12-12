package paint

import (
	"math"

	"github.com/samyfodil/avrid/kern"
	"github.com/samyfodil/avrid/layout"
	"github.com/samyfodil/avrid/pagemem"
)

// xformReserve is page memory kept back from layers for the rest of
// painting.
const xformReserve = 16 << 20

// xformLayers draws each transformed group's commands into its layer,
// inner groups first, so that the canvas and outer layers can sample them:
// the layers of each level are painted together, then filtered.
func (p *painter) xformLayers(w, h int) {
	xfs := p.l.Xforms.Slice()
	if len(xfs) == 0 {
		return
	}
	p.needs(xfs, w, h)
	// A layer that would not fit in the page memory left, with what its
	// filters need, is not drawn.
	room, largest := p.mem.Room()
	budget := int64(room) - xformReserve
	workers := max(1, min(p.max, cap(p.pool)+1))
	keep := p.kept.begin(p.mem)
	top := uint32(0)
	for _, ref := range xfs {
		xf := (*layout.Xform)(p.mem.Ptr(ref))
		xf.Buf, xf.Under = 0, 0
		size := int64(4) * int64(xf.W) * int64(xf.H)
		if xf.Need == needOff || xf.W < 2 || xf.H < 2 || size >= 1<<32 {
			continue
		}
		var key uint64
		keyed := keep && xf.Backdrop == 0 && xf.Pattern == 0
		if keyed {
			key, keyed = layerKey(p.l, p.mem, xf)
		}
		if keyed {
			if buf, ok := p.kept.get(key, uint32(size)); ok {
				xf.Buf, xf.Need = buf, needKept
				continue
			}
		}
		need := size
		if xf.Filter != 0 {
			bufs, pad := filterNeeds(p.mem, xf)
			need += int64(bufs)*size + int64(workers*pad)
		}
		if need > budget || uint64(size)+xformReserve > largest {
			continue
		}
		if keyed {
			xf.Buf = p.kept.take(key, uint32(size))
		}
		if xf.Buf == 0 {
			budget -= need
			xf.Buf = p.scratch.AllocUninit(uint32(size), 64)
		} else {
			budget -= need - size
		}
		top = max(top, xf.Level)
	}
	outer := p.frame
	for level := range top + 1 {
		for _, ref := range xfs {
			xf := (*layout.Xform)(p.mem.Ptr(ref))
			if xf.Buf != 0 && xf.Need != needKept && xf.Level == level && xf.Backdrop == 0 {
				p.frame = frame{org: [2]int{int(xf.Org[0]), int(xf.Org[1])}, corner: [2]int{int(xf.Corner[0]), int(xf.Corner[1])}, reach: [2]int{int(xf.Reach[0]), int(xf.Reach[1])}, layer: true}
				if xf.Tiled != 0 {
					p.frame.shift = p.frame.org
				}
				p.frame.unbounded = xf.MaskKind == layout.MaskCSSLuminance || xf.MaskKind >= layout.MaskImageLayer
				p.frame.pipe = xf.Pattern != 0
				p.frame.lowp = xf.Pattern != 0
				p.add(p.l.Sub.Slice()[xf.Lo:xf.Hi], p.mem.Slice(xf.Buf, uint32(4*xf.W*xf.H)), int(xf.W), int(xf.H), 0)
				p.frame = outer
			}
		}
		p.run()
		for _, ref := range xfs {
			xf := (*layout.Xform)(p.mem.Ptr(ref))
			if xf.Buf != 0 && xf.Need != needKept && xf.Level == level && xf.Filter != 0 && xf.Backdrop == 0 {
				p.addFilter(xf)
			}
		}
		p.runFilters()
	}
	if keep {
		p.kept.done()
	}
}

// How the canvas needs a layer: unknown, drawn on it only off it, used
// otherwise, or used and kept drawn from an earlier paint.
const (
	needUnknown = iota
	needOff
	needUsed
	needKept
)

// needs sets the Need of each of layers xfs: needUsed for one drawn in
// the bands of the w×h canvas painted, or in or as the mask of a layer
// needed, or drawn elsewhere than its box, as a pattern's tile or lifted
// into 3D; needOff for the others, which need not be drawn.
func (p *painter) needs(xfs []pagemem.Ref, w, h int) {
	cmds := p.l.Cmds.Slice()
	at := func(ref pagemem.Ref) *layout.Xform { return (*layout.Xform)(p.mem.Ptr(ref)) }
	for _, ref := range xfs {
		at(ref).Need = needOff
	}
	for _, r := range p.l.Order.Slice() {
		for i := r.Lo; i < r.Hi; i++ {
			c := &cmds[i]
			if c.Kind != layout.CmdXform {
				continue
			}
			xf := at(c.Mask)
			if xf.Lift != 0 || xf.Pattern != 0 || xf.MaskKind != 0 || p.drawsInSet(c, w, h) {
				xf.Need = needUsed
			}
		}
	}
	use := func(ref pagemem.Ref) bool {
		if xf := at(ref); xf.Need != needUsed {
			xf.Need = needUsed
			return true
		}
		return false
	}
	for more := true; more; {
		more = false
		for _, ref := range xfs {
			xf := at(ref)
			if xf.Need != needUsed {
				continue
			}
			if xf.MaskBy != 0 && use(xf.MaskBy) {
				more = true
			}
			for _, r := range p.l.Sub.Slice()[xf.Lo:xf.Hi] {
				for i := r.Lo; i < r.Hi; i++ {
					if c := &cmds[i]; c.Kind == layout.CmdXform && use(c.Mask) {
						more = true
					}
				}
			}
		}
	}
}

// drawsInSet reports whether top-level command c draws in a band of the
// w×h canvas painted.
func (p *painter) drawsInSet(c *layout.Cmd, w, h int) bool {
	b0, b1, ok := bandSpan(c, w, h)
	if !ok {
		return false
	}
	for b := b0; b <= b1; b++ {
		if has(p.set, b) {
			return true
		}
	}
	return false
}

// xform draws rows r0..r1, columns x0..x1 of a transformed layer: each
// pixel center, mapped back into the layer, samples it bilinearly. The
// layer's transparent outer ring makes everything sampled outside it
// transparent, so only the pixels whose samples land inside it are drawn.
// rgba is scratch for a row.
func xform(xf *layout.Xform, mem *pagemem.Memory, dst []byte, stride, y0, x0, x1, r0, r1 int, rgba []byte) {
	if xf.Buf == 0 {
		return
	}
	if xf.Projective != 0 {
		projected(xf, mem, dst, stride, y0, x0, x1, r0, r1)
		return
	}
	if xf.Pattern != 0 {
		tiled(xf, mem, dst, stride, y0, x0, x1, r0, r1, rgba)
		return
	}
	if xf.MaskKind == layout.MaskImageLayer || xf.MaskKind == layout.MaskLumaLayer {
		maskOpXform(xf, mem, dst, stride, y0, x0, x1, r0, r1)
		return
	}
	if xf.MaskKind != 0 {
		return
	}
	if xf.MaskBy != 0 {
		maskedXform(xf, mem, dst, stride, y0, x0, x1, r0, r1, rgba)
		return
	}
	if xf.Under != 0 {
		xformBuf(xf, xf.Under, mem, dst, stride, y0, x0, x1, r0, r1, rgba)
	}
	xformBuf(xf, xf.Buf, mem, dst, stride, y0, x0, x1, r0, r1, rgba)
}

// xformBuf is xform for layer pixels buf.
func xformBuf(xf *layout.Xform, buf pagemem.Ref, mem *pagemem.Memory, dst []byte, stride, y0, x0, x1, r0, r1 int, rgba []byte) {
	lw, lh := int(xf.W), int(xf.H)
	pix := mem.Slice(buf, uint32(4*lw*lh))
	m := &xf.Inv
	if m[0] == 1 && m[1] == 0 && m[2] == 0 && m[3] == 1 && m[4] == float32(math.Floor(float64(m[4]))) &&
		m[5] == float32(math.Floor(float64(m[5]))) && math.Abs(float64(m[4])) < 1<<30 && math.Abs(float64(m[5])) < 1<<30 {
		// Untransformed, as when only filtered: the layer's pixels are
		// the canvas's, moved by whole pixels.
		ex, ey := int(m[4]), int(m[5])
		lo, hi := max(x0, -ex), min(x1, lw-ex)
		if lo >= hi {
			return
		}
		for y := max(r0, -ey); y < min(r1, lh-ey); y++ {
			d, s := (y-y0)*stride, (y+ey)*4*lw
			kern.Composite(dst[d+4*lo:d+4*hi], pix[s+4*(lo+ex):s+4*(hi+ex)], xf.Alpha)
		}
		return
	}
	du, dv := fixed(float64(m[0])), fixed(float64(m[1]))
	n := x1 - x0
	cx := float64(x0) + 0.5
	for y := r0; y < r1; y++ {
		cy := float64(y) + 0.5
		u := fixed(mul64(float64(m[0]), cx) + mul64(float64(m[2]), cy) + float64(m[4]) - 0.5)
		v := fixed(mul64(float64(m[1]), cx) + mul64(float64(m[3]), cy) + float64(m[5]) - 0.5)
		ulo, uhi := span(u, du, (lw-1)<<16, n)
		vlo, vhi := span(v, dv, (lh-1)<<16, n)
		lo, hi := max(ulo, vlo), min(uhi, vhi)
		if lo >= hi {
			continue
		}
		row := rgba[4*lo : 4*hi]
		kern.SampleAffine(row, pix, 4*lw, u+lo*du, v+lo*dv, du, dv)
		d := (y-y0)*stride + 4*x0
		kern.Composite(dst[d+4*lo:d+4*hi], row, xf.Alpha)
	}
}

// fixed is f in 16.16 fixed point, kept within ±2^40 so that a row's
// steps cannot overflow.
func fixed(f float64) int {
	return int(math.Round(min(max(f*65536, -1<<40), 1<<40)))
}

// span is the pixels i in [0, n) with 0 <= u + i*du < lim.
func span(u, du, lim, n int) (lo, hi int) {
	switch {
	case du > 0:
		lo, hi = ceilDiv(-u, du), ceilDiv(lim-u, du)
	case du < 0:
		lo, hi = floorDiv(u-lim, -du)+1, floorDiv(u, -du)+1
	case u >= 0 && u < lim:
		return 0, n
	default:
		return 0, 0
	}
	return max(lo, 0), min(hi, n)
}

func floorDiv(a, b int) int {
	q := a / b
	if a%b != 0 && a < 0 {
		q--
	}
	return q
}

func ceilDiv(a, b int) int { return -floorDiv(-a, b) }

// mul64 is a product rounded on its own, so that no fused multiply-add
// makes pixels differ between platforms.
func mul64(a, b float64) float64 { return float64(a * b) }

// projected draws rows r0..r1, columns x0..x1 of a layer seen in
// perspective, as Skia's raster pipeline draws an image through a
// perspective matrix, antialiased: each pixel center, mapped back into the
// layer, samples it bilinearly, clamped to the layer less its ring, and
// the quad's coverage scales the sample.
func projected(xf *layout.Xform, mem *pagemem.Memory, dst []byte, stride, y0, x0, x1, r0, r1 int) {
	cr := xf.CovRect
	cw := int(cr[2] - cr[0])
	if cw <= 0 {
		return
	}
	cov := mem.Slice(xf.Cov, uint32(cw*int(cr[3]-cr[1])))
	lw, lh := int(xf.W), int(xf.H)
	pix := mem.Slice(xf.Buf, uint32(4*lw*lh))
	m := &xf.PInv
	mf := func(a, b float32) float32 { return float32(a * b) }
	// The image is the layer less its ring: (1, 1) to (lw-1, lh-1).
	iw := math.Float32frombits(math.Float32bits(float32(lw-2)) - 1)
	ih := math.Float32frombits(math.Float32bits(float32(lh-2)) - 1)
	alpha := uint32(min(xf.Alpha, 255))
	for y := max(r0, int(cr[1])); y < min(r1, int(cr[3])); y++ {
		row := cov[(y-int(cr[1]))*cw:]
		fy := float32(y) + 0.5
		d := dst[(y-y0)*stride:]
		for x := max(x0, int(cr[0])); x < min(x1, int(cr[2])); x++ {
			c := uint32(row[x-int(cr[0])])
			if c == 0 {
				continue
			}
			fx := float32(x) + 0.5
			z := mf(m[6], fx) + (mf(m[7], fy) + m[8])
			u := mf(mf(m[0], fx)+(mf(m[1], fy)+m[2]), 1/z) - 1
			v := mf(mf(m[3], fx)+(mf(m[4], fy)+m[5]), 1/z) - 1
			var s [4]uint32
			bilerpLow(&s, pix, lw, u, v, iw, ih)
			if alpha < 255 {
				a := (alpha*255 + 127) / 255
				for k := range s {
					s[k] = (s[k]*a + 255) >> 8
				}
			}
			if c < 255 {
				for k := range s {
					s[k] = (s[k]*c + 255) >> 8
				}
			}
			o := d[4*x:]
			inv := 255 - s[3]
			for k := range 4 {
				o[k] = byte(min(255, s[k]+(uint32(o[k])*inv+255)>>8))
			}
		}
	}
}

// bilerpLow matches Skia's low precision bilinear sample of the image in the
// layer pix, lw wide, less its ring, at (u, v), clamped to [0, iw]×[0, ih].
func bilerpLow(out *[4]uint32, pix []byte, lw int, u, v, iw, ih float32) {
	fx := fract(u + 0.5)
	fy := fract(v + 0.5)
	remaining := uint32(256)
	for _, dy := range [2]float32{-0.5, 0.5} {
		for _, dx := range [2]float32{-0.5, 0.5} {
			x := min(max(u+dx, 0), iw)
			y := min(max(v+dy, 0), ih)
			p := 4 * ((int(y)+1)*lw + int(x) + 1)
			sx, sy := 1-fx, 1-fy
			if dx > 0 {
				sx = fx
			}
			if dy > 0 {
				sy = fy
			}
			area := remaining
			if dx < 0 || dy < 0 {
				area = uint32(float32(sx*sy) * 256)
			}
			remaining -= area
			for k := range 4 {
				out[k] += uint32(pix[p+k]) * area
			}
		}
	}
	for k := range out {
		out[k] = (out[k] + 128) >> 8
	}
}

func fract(f float32) float32 { return f - float32(math.Floor(float64(f))) }
