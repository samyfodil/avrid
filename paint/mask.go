package paint

import (
	"encoding/binary"
	"math"

	"github.com/samyfodil/avrid/kern"
	"github.com/samyfodil/avrid/layout"
	"github.com/samyfodil/avrid/pagemem"
)

// maskedXform draws rows r0..r1, columns x0..x1 of the layer of an
// element with a mask: each pixel scaled, as blend mode dst-in scales it,
// by the luminance or alpha of the mask layer's pixel there, then
// composited. rgba is scratch for a row.
func maskedXform(xf *layout.Xform, mem *pagemem.Memory, dst []byte, stride, y0, x0, x1, r0, r1 int, rgba []byte) {
	mx := (*layout.Xform)(mem.Ptr(xf.MaskBy))
	ex, ey, ok := layerShift(xf)
	if !ok {
		xformBuf(xf, xf.Buf, mem, dst, stride, y0, x0, x1, r0, r1, rgba)
		return
	}
	// A mask that draws nothing has no layer, and hides all.
	mex, mey, mok := layerShift(mx)
	if !mok || mx.Buf == 0 {
		return
	}
	lw, lh, mw, mh := int(xf.W), int(xf.H), int(mx.W), int(mx.H)
	pix := mem.Slice(xf.Buf, uint32(4*lw*lh))
	mpix := mem.Slice(mx.Buf, uint32(4*mw*mh))
	lo, hi := max(x0, -ex), min(x1, lw-ex)
	if lo >= hi {
		return
	}
	for y := max(r0, -ey); y < min(r1, lh-ey); y++ {
		my := y + mey
		if my < 0 || my >= mh {
			// The mask hides the row.
			continue
		}
		s := (y + ey) * 4 * lw
		d := (y-y0)*stride + 4*lo
		maskedRow(dst[d:d+4*(hi-lo)], pix[s+4*(lo+ex):s+4*(hi+ex)], mpix[4*my*mw:4*(my+1)*mw], lo+mex, mx.MaskKind, xf.Alpha, rgba)
	}
}

// maskedRow composites src onto out with alpha xfAlpha, each pixel i of src
// scaled by the luminance or alpha, as kind says, of pixel off+i of mask
// row mrow, or by 0 outside it. rgba is scratch for a row.
func maskedRow(out, src, mrow []byte, off int, kind uint16, xfAlpha uint32, rgba []byte) {
	alpha := kind == layout.MaskAlpha || kind == layout.MaskCSSAlpha
	exact := kind >= layout.MaskCSSLuminance
	n, mw := len(out)/4, len(mrow)/4
	if alpha && off >= 0 && off+n <= mw {
		if a, ok := evenAlpha(mrow[4*off : 4*(off+n)]); ok {
			// Scaling by a and then compositing is compositing with a, and
			// scaling by 255 keeps the pixel in both roundings.
			switch {
			case a == 0:
				return
			case a == 255:
				kern.Composite(out, src, xfAlpha)
				return
			case exact && xfAlpha == 255:
				kern.Composite(out, src, a)
				return
			case exact:
				row := rgba[:4*n]
				clear(row)
				kern.Composite(row, src, a)
				kern.Composite(out, row, xfAlpha)
				return
			}
		}
	}
	if lo, hi := max(off, 0), min(off+n, mw); !alpha && (lo >= hi || zeroRGB(mrow[4*lo:4*hi])) {
		// A mask with no luminance where the row is masks all of it.
		return
	}
	row := rgba[:4*n]
	copy(row, src)
	for i := range n {
		o := row[4*i : 4*i+4 : 4*i+4]
		if o[3] == 0 {
			continue
		}
		mxp := off + i
		var a uint32
		if mxp >= 0 && mxp < mw {
			p := mrow[4*mxp:][:4:4]
			if !alpha && p[0]|p[1]|p[2] == 0 {
				clear(o)
				continue
			}
			switch {
			case alpha:
				a = uint32(p[3])
			case p[0] == p[1] && p[1] == p[2]:
				a = uint32(grayAlpha[p[0]])
			default:
				a = lumaAlpha(p)
			}
		}
		// Chrome scales by a mask's luminance stored to 8 bits, as the layer
		// Blink draws a box's mask through with a luma color filter
		// (ScopedMaskLuminanceLayer) stores it, and by an SVG mask's as by a
		// CSS mask, rounding exactly.
		if exact || !alpha {
			for k := range o {
				o[k] = uint8((uint32(o[k])*a + 127) / 255)
			}
			continue
		}
		for k := range o {
			o[k] = uint8((uint32(o[k])*a + 255) >> 8)
		}
	}
	kern.Composite(out, row, xfAlpha)
}

// maskOpXform draws rows r0..r1, columns x0..x1 of the layer of one of a
// box's mask images, of MaskKind layout.MaskImageLayer or
// layout.MaskLumaLayer: its pixels, or black whose alpha is each pixel's
// luminance, unrounded, as Skia restores a layer through a luma color
// filter, drawn over the canvas with the blend mode its MaskOp names, in
// floats rounded once, and nothing where the layer has no pixels.
func maskOpXform(xf *layout.Xform, mem *pagemem.Memory, dst []byte, stride, y0, x0, x1, r0, r1 int) {
	ex, ey, ok := layerShift(xf)
	if !ok || xf.Buf == 0 {
		return
	}
	lw, lh := int(xf.W), int(xf.H)
	pix := mem.Slice(xf.Buf, uint32(4*lw*lh))
	lumaOf := xf.MaskKind == layout.MaskLumaLayer
	keep := xf.MaskOp == 0 || xf.MaskOp == layout.MaskOpXor
	for y := r0; y < r1; y++ {
		d := (y - y0) * stride
		for x := x0; x < x1; x++ {
			var c [4]float32
			if lx, ly := x+ex, y+ey; lx >= 0 && lx < lw && ly >= 0 && ly < lh {
				p := pix[4*(ly*lw+lx):][:4:4]
				switch {
				case !lumaOf:
					for k := range c {
						c[k] = float32(p[k]) * (1.0 / 255)
					}
				case p[0]|p[1]|p[2] != 0:
					c[3] = luma(p)
				}
			}
			if c[3] == 0 && keep {
				continue
			}
			maskBlend(dst[d+4*x:][:4:4], &c, xf.MaskOp)
		}
	}
}

// maskBlend draws premultiplied color c over pixel o with blend mode op,
// a layout.Xform.MaskOp, as Skia's raster pipeline blends it.
func maskBlend(o []byte, c *[4]float32, op uint16) {
	const k = 1.0 / 255
	da, ia := float32(o[3])*k, 1-c[3]
	for i := range o {
		d := float32(o[i]) * k
		var v float32
		switch op {
		case layout.MaskOpOut:
			v = c[i] * (1 - da)
		case layout.MaskOpIn:
			v = c[i] * da
		case layout.MaskOpXor:
			v = kern.FMA32(c[i], 1-da, d*ia)
		default:
			v = kern.FMA32(d, ia, c[i])
		}
		o[i] = unorm8(v)
	}
}

// unorm8 is v, clamped to [0, 1], stored to 8 bits as Skia's raster
// pipeline stores it.
func unorm8(v float32) byte {
	return byte(math.RoundToEven(float64(min(max(v, 0), 1) * 255)))
}

// evenAlpha reports whether every pixel of px has the same alpha, and
// that alpha.
func evenAlpha(px []byte) (uint32, bool) {
	if len(px) < 4 {
		return 0, false
	}
	a := uint64(px[3])
	w := a<<24 | a<<56
	const m = 0xff000000ff000000
	i := 0
	for ; i+32 <= len(px); i += 32 {
		q := px[i : i+32 : i+32]
		d := (binary.LittleEndian.Uint64(q) ^ w) | (binary.LittleEndian.Uint64(q[8:]) ^ w) |
			(binary.LittleEndian.Uint64(q[16:]) ^ w) | (binary.LittleEndian.Uint64(q[24:]) ^ w)
		if d&m != 0 {
			return 0, false
		}
	}
	for ; i+8 <= len(px); i += 8 {
		if binary.LittleEndian.Uint64(px[i:])&m != w {
			return 0, false
		}
	}
	if i < len(px) && uint64(px[i+3]) != a {
		return 0, false
	}
	return uint32(a), true
}

// zeroRGB reports whether every pixel of px has no color.
func zeroRGB(px []byte) bool {
	const m = 0x00ffffff00ffffff
	var d uint64
	i := 0
	for ; i+8 <= len(px); i += 8 {
		d |= binary.LittleEndian.Uint64(px[i:])
	}
	if i < len(px) {
		d |= uint64(binary.LittleEndian.Uint32(px[i:]))
	}
	return d&m == 0
}

// grayAlpha is lumaAlpha of the gray pixels, by their channel.
var grayAlpha = func() (a [256]uint8) {
	for v := range 256 {
		a[v] = uint8(lumaAlpha([]byte{byte(v), byte(v), byte(v), 255}))
	}
	return a
}()

// lumaAlpha is the alpha SkLumaColorFilter gives premultiplied pixel p,
// stored to 8 bits as Skia's float pipeline stores it.
func lumaAlpha(p []byte) uint32 {
	return uint32(math.RoundToEven(float64(float32(luma(p) * 255))))
}

// luma is the alpha, 0 to 1, SkLumaColorFilter gives premultiplied pixel
// p.
func luma(p []byte) float32 {
	const k = 1.0 / 255
	r, g, b := float32(p[0])*k, float32(p[1])*k, float32(p[2])*k
	return min(max(kern.FMA32(r, 0.2126, kern.FMA32(g, 0.7152, kern.FMA32(b, 0.0722, 0))), 0), 1)
}

// layerShift is the whole-pixel offset from the canvas to the layer of
// xf, ok if xf only moves it so.
func layerShift(xf *layout.Xform) (ex, ey int, ok bool) {
	m := &xf.Inv
	if m[0] != 1 || m[1] != 0 || m[2] != 0 || m[3] != 1 || m[4] != float32(math.Floor(float64(m[4]))) ||
		m[5] != float32(math.Floor(float64(m[5]))) || math.Abs(float64(m[4])) >= 1<<30 || math.Abs(float64(m[5])) >= 1<<30 {
		return 0, 0, false
	}
	return int(m[4]), int(m[5]), true
}
