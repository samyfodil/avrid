package paint

import (
	"github.com/samyfodil/avrid/kern"
	"github.com/samyfodil/avrid/layout"
	"github.com/samyfodil/avrid/pagemem"
)

// imageXf draws a CmdImageXf's rows r0..r1, columns x0..x1, in each of
// Chrome's tiles as Skia draws the image on that tile's canvas.
func imageXf(c *layout.Cmd, mem *pagemem.Memory, dst []byte, stride, y0, x0, x1, r0, r1 int, fr *frame) {
	xi := (*layout.ImageXf)(mem.Ptr(c.Mask))
	im := (*layout.Image)(mem.Ptr(xi.Img))
	if im.W == 0 || im.H == 0 {
		return
	}
	src := xsrc{w: int(im.W), h: int(im.H), rowBytes: 4 * (int(im.W) + 1), alpha: uint16(xi.Alpha)}
	src.pix = mem.Slice(im.Pix, uint32(src.rowBytes*(src.h+1)))
	for y := r0; y < r1; y++ {
		py := y + fr.org[1]
		oy := fr.origin(py, 1)
		out := dst[(y-y0)*stride:]
		for x := x0; x < x1; {
			px := x + fr.org[0]
			ox := fr.origin(px, 0)
			n := min(x1-x, fr.grid.TileCoreEnd(0, px)-px)
			inv, rect, ok := xi.Inverse(float32(fr.org[0]-ox), float32(fr.org[1]-oy), im.W, im.H)
			if seg := out[4*x : 4*(x+n)]; !ok {
			} else if xi.Cov != 0 {
				cov := mem.Slice(xi.Cov+uint32((y-int(c.Y))*int(c.W)+x-int(c.X)), uint32(n))
				for i, a := range cov {
					if a != 0 {
						X, Y := float32(px-ox+i)+0.5, float32(py-oy)+0.5
						src.pipe(seg[4*i:4*i+4], fma32(X, inv[0], fma32(Y, inv[1], inv[2])), fma32(X, inv[3], fma32(Y, inv[4], inv[5])), a)
					}
				}
			} else {
				src.upright(seg, &inv, &rect, px-ox, py-oy, fr.pipe)
			}
			x += n
		}
	}
}

// xsrc is an image's premultiplied pixels, w×h, each row followed by a
// copy of its last pixel and the rows by a copy of the last.
type xsrc struct {
	pix         []byte
	w, h        int
	rowBytes    int
	fy          int32
	rowA, rowB  []byte
	wy          uint32
	isx, itx    float32
	spanX, span int
	alpha       uint16
}

// pipe blends the pixel at (u, v) in the image onto d at coverage a as
// Skia's lowp raster pipeline does: bilerp_clamp_8888, scaled by the
// paint's alpha and by the coverage, srcover.
func (s *xsrc) pipe(d []byte, u, v float32, a byte) {
	sx, tx := kern.LowpCoord(u)
	sy, ty := kern.LowpCoord(v)
	rowA := s.pix[min(max(sy, 0), s.h-1)*s.rowBytes:]
	rowB := s.pix[min(max(sy+1, 0), s.h-1)*s.rowBytes:]
	i, j := 4*min(max(sx, 0), s.w-1), 4*min(max(sx+1, 0), s.w-1)
	var p [4]uint16
	for k := range 4 {
		top := kern.LowpLerpX(uint16(rowA[i+k]), uint16(rowA[j+k]), tx)
		bot := kern.LowpLerpX(uint16(rowB[i+k]), uint16(rowB[j+k]), tx)
		p[k] = kern.LowpLerpY(top, bot, ty)
		if s.alpha != 255 {
			p[k] = (p[k]*s.alpha + 255) >> 8
		}
		if a != 255 {
			p[k] = (p[k]*uint16(a) + 255) >> 8
		}
	}
	for k := range 4 {
		d[k] = byte(p[k] + (uint16(d[k])*(255-p[3])+255)>>8)
	}
}

// upright draws seg, the pixels from column X of row Y of a tile, as
// Skia's legacy blitters fill rect on it, antialiased, with the image's
// bitmap shader of inverse inv (a scale and a translation), or with its
// raster pipeline if pipe. The rectangle is cut to the tile, its edges in
// 256ths of a pixel; a row partly covered is blitted in runs of 100
// pixels, a column partly covered a pixel at a time and the rest of a row
// as one span, and the shader maps each span's first pixel and steps in
// 32.32 fixed point from there, 127 pixels at most.
func (s *xsrc) upright(seg []byte, inv *[6]float32, rect *[4]float32, X, Y int, pipe bool) {
	L, T, R, B := fdot8(max(rect[0], 0)), fdot8(max(rect[1], 0)), fdot8(rect[2]), fdot8(rect[3])
	if L >= R || T >= B {
		return
	}
	y := int32(Y)
	top, bot := T>>8, B>>8
	alpha, full := int32(0), false
	switch {
	case top == (B-1)>>8:
		if y != top {
			return
		}
		alpha = B - T - 1
	case y == top && T&0xff != 0:
		alpha = 256 - T&0xff
	case y == bot && B&0xff != 0:
		alpha = B & 0xff
	case y >= top && y < bot:
		full = true
	default:
		return
	}
	s.isx, s.itx = inv[0], inv[2]
	py := float32(float32(float32(Y)+0.5)*inv[4]) + inv[5]
	if !pipe {
		s.fy = int32((fixed3232(py) - 1<<31) >> 16)
		yA, yB := min(max(int(s.fy>>16), 0), s.h-1), min(max(int((s.fy+1<<16)>>16), 0), s.h-1)
		s.rowA, s.rowB, s.wy = s.pix[yA*s.rowBytes:], s.pix[yB*s.rowBytes:], uint32(s.fy>>12)&15
	}
	put := func(x int32, a int32, start, span int) {
		i := int(x) - X
		if i < 0 || i >= len(seg)/4 {
			return
		}
		d := seg[4*i : 4*i+4]
		if pipe {
			px := fma32(float32(x)+0.5, inv[0], fma32(float32(Y)+0.5, inv[1], inv[2]))
			s.pipe(d, px, fma32(float32(x)+0.5, inv[3], fma32(float32(Y)+0.5, inv[4], inv[5])), byte(min(a, 255)))
			return
		}
		s.spanX, s.span = start, span
		s.legacy(d, int(x), byte(min(a, 255)))
	}
	left, rite := L>>8, R>>8
	if left == (R-1)>>8 {
		if full {
			put(left, R-L-1, int(left), 1)
		} else {
			put(left, alpha*(R-L)>>8, int(left), 1)
		}
		return
	}
	if L&0xff != 0 {
		if full {
			put(left, 256-L&0xff, int(left), 1)
		} else {
			put(left, alpha*(256-L&0xff)>>8, int(left), 1)
		}
		left++
	}
	if R&0xff != 0 {
		if full {
			put(rite, R&0xff, int(rite), 1)
		} else {
			put(rite, alpha*(R&0xff)>>8, int(rite), 1)
		}
	}
	lo, hi := max(left, int32(X)), min(rite, int32(X+len(seg)/4))
	a, run := int32(255), 1<<30
	if !full {
		a, run = alpha, 100
	}
	for x := lo; x < hi; x++ {
		start := int(left) + (int(x)-int(left))/run*run
		put(x, a, start, run)
	}
}

// legacy blends onto d the image's pixel x of the row upright set up, as
// Skia's legacy bitmap shader filters it and scales it by the paint's
// alpha and its blitter blends it at coverage a: srcover where it covers
// the pixel, else SkBlendARGB32.
func (s *xsrc) legacy(d []byte, x int, a byte) {
	s0 := s.spanX + (x-s.spanX)/127*127
	px := float32(float32(float32(s0)+0.5)*s.isx) + s.itx
	f := int32((fixed3232(px) - 1<<31 + int64(x-s0)*fixed3232(s.isx)) >> 16)
	xA, xB := min(max(int(f>>16), 0), s.w-1), min(max(int((f+1<<16)>>16), 0), s.w-1)
	var p [4]byte
	bilerp(&p, s.rowA[4*xA:4*xA+4], s.rowA[4*xB:4*xB+4], s.rowB[4*xA:4*xA+4], s.rowB[4*xB:4*xB+4], uint32(f>>12)&15, s.wy)
	if s.alpha != 255 {
		for k := range 4 {
			p[k] = byte(uint32(p[k]) * uint32(s.alpha+1) >> 8)
		}
	}
	if a == 255 {
		srcOver(d, p[:])
		return
	}
	scale := uint32(a) + 1
	prod := 0xffff - uint32(p[3])*scale
	inv := (prod + prod>>8) >> 8
	for k := range 4 {
		d[k] = byte((uint32(p[k])*scale + uint32(d[k])*inv) >> 8)
	}
}

// fdot8 is v in 256ths of a pixel, as Skia turns a rectangle's edge to
// SkFixed and then to FDot8.
func fdot8(v float32) int32 {
	return (int32(min(max(v, -30000), 30000)*65536) + 0x80) >> 8
}
