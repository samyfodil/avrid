package paint

import (
	"math"

	"github.com/samyfodil/avrid/kern"
	"github.com/samyfodil/avrid/layout"
	"github.com/samyfodil/avrid/pagemem"
)

// imageXf draws a CmdImageXf's rows r0..r1, columns x0..x1, in each of
// Chrome's tiles as Skia draws the image on that tile's canvas, or into
// layer sv where Skia saves it.
func imageXf(c *layout.Cmd, mem *pagemem.Memory, dst []byte, stride, y0, x0, x1, r0, r1 int, fr *frame, sv *saved) {
	xi := (*layout.ImageXf)(mem.Ptr(c.Mask))
	im := (*layout.Image)(mem.Ptr(xi.Img))
	if im.W == 0 || im.H == 0 {
		return
	}
	src := xsrc{rowBytes: 4 * (int(im.W) + 1), alpha: uint16(xi.Alpha),
		ax: axis{n: int(im.W), rep: xi.Rep&1 != 0}, ay: axis{n: int(im.H), rep: xi.Rep&2 != 0}}
	if s := xi.Sub; s[2] > s[0] && s[3] > s[1] {
		src.ax.off, src.ax.n = int(s[0]), int(s[2]-s[0])
		src.ay.off, src.ay.n = int(s[1]), int(s[3]-s[1])
	}
	// Skia's legacy shader repeats an image only if it does both ways and
	// draws it upright, and its lowp raster pipeline only clamps one; a
	// picture shader's tile it samples in floats.
	src.high = xi.Rep&layout.RepFloat != 0 || src.ax.rep != src.ay.rep || src.ax.rep && (fr.pipe || xi.Cov != 0)
	src.pix = mem.Slice(im.Pix, uint32(src.rowBytes*(int(im.H)+1)))
	for y := r0; y < r1; y++ {
		py := y + fr.org[1]
		out := dst[(y-y0)*stride:]
		for x := x0; x < x1; {
			px := x + fr.org[0]
			ox, oy := fr.origin(px, 0), fr.origin(py, 1)
			if sv != nil && sv.in(fr, x, y) {
				ox, oy = max(ox, int(sv.end.X)+fr.org[0]), max(oy, int(sv.end.Y)+fr.org[1])
			}
			n := min(x1-x, fr.grid.TileCoreEnd(0, px)-px)
			inv, rect, ok := xi.Inverse(float32(fr.org[0]-ox), float32(fr.org[1]-oy))
			if ok && src.ax.rep && !src.high {
				// It wraps coordinates of the whole image.
				sx, sy := 1/float32(src.ax.n), 1/float32(src.ay.n)
				inv[0], inv[1], inv[2] = float32(inv[0]*sx), float32(inv[1]*sx), float32(inv[2]*sx)
				inv[3], inv[4], inv[5] = float32(inv[3]*sy), float32(inv[4]*sy), float32(inv[5]*sy)
			}
			if seg := out[4*x : 4*(x+n)]; !ok {
			} else if xi.Clip && xi.Upright() {
				k := xi.Cov + uint32((y-int(c.Y))*int(c.W)+x-int(c.X))
				row := k - uint32(x-int(c.X))
				src.clipped(seg, mem.Slice(k, uint32(n)), mem.Slice(row+uint32(c.W*c.H), uint32(x-int(c.X)+n)), &inv, &rect, px-ox, py-oy, fr.pipe || src.high)
			} else if xi.Starts && !src.high && !fr.pipe {
				k := xi.Cov + uint32((y-int(c.Y))*int(c.W)+x-int(c.X))
				row := k - uint32(x-int(c.X))
				src.runs(seg, mem.Slice(k, uint32(n)), mem.Slice(row+uint32(c.W*c.H), uint32(x-int(c.X)+n)), &inv, px-ox, py-oy)
			} else if xi.Cov != 0 {
				cov := mem.Slice(xi.Cov+uint32((y-int(c.Y))*int(c.W)+x-int(c.X)), uint32(n))
				for i, a := range cov {
					if a != 0 {
						X, Y := float32(px-ox+i)+0.5, float32(py-oy)+0.5
						u, v := kern.FMA32(X, inv[0], kern.FMA32(Y, inv[1], inv[2])), kern.FMA32(X, inv[3], kern.FMA32(Y, inv[4], inv[5]))
						if src.high {
							src.floats(seg[4*i:4*i+4], u, v, a)
						} else {
							src.pipe(seg[4*i:4*i+4], u, v, a)
						}
					}
				}
			} else {
				src.upright(seg, &inv, &rect, px-ox, py-oy, fr.pipe || src.high)
			}
			x += n
		}
	}
}

// xsrc is an image's premultiplied pixels, each row followed by a copy of
// its last pixel and the rows by a copy of the last, sampled along ax and
// ay; in floats if high.
type xsrc struct {
	pix         []byte
	ax, ay      axis
	rowBytes    int
	fy          int32
	rowA, rowB  []byte
	wy          uint32
	isx, itx    float32
	spanX, span int
	alpha       uint16
	high        bool
}

// pipe blends the pixel at (u, v) in the image onto d at coverage a as
// Skia's lowp raster pipeline does: bilerp_clamp_8888, scaled by the
// paint's alpha and by the coverage, srcover.
func (s *xsrc) pipe(d []byte, u, v float32, a byte) {
	sx, tx := kern.LowpCoord(u)
	sy, ty := kern.LowpCoord(v)
	ax, ay := &s.ax, &s.ay
	rowA := s.pix[(ay.off+min(max(sy, 0), ay.n-1))*s.rowBytes:]
	rowB := s.pix[(ay.off+min(max(sy+1, 0), ay.n-1))*s.rowBytes:]
	i, j := 4*(ax.off+min(max(sx, 0), ax.n-1)), 4*(ax.off+min(max(sx+1, 0), ax.n-1))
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

// floats blends the pixel at (u, v) in the image onto d at coverage a as
// Skia's highp raster pipeline does: the four pixels around it, each
// wrapped into the image along an axis it repeats and clamped to it
// along the other, weighed in floats, scaled by the paint's alpha and the
// coverage, blended srcover and rounded to even.
func (s *xsrc) floats(d []byte, u, v float32, a byte) {
	index := func(v float32, ax *axis) int {
		if ax.rep {
			return repeatIndex(v, ax.n)
		}
		return ax.off + min(int(max(v, 0)), ax.n-1)
	}
	fx, fy := fract(u+0.5), fract(v+0.5)
	wx, wy := [2]float32{1 - fx, fx}, [2]float32{1 - fy, fy}
	rows := [2][]byte{s.pix[index(v-0.5, &s.ay)*s.rowBytes:], s.pix[index(v+0.5, &s.ay)*s.rowBytes:]}
	cols := [2]int{4 * index(u-0.5, &s.ax), 4 * index(u+0.5, &s.ax)}
	var p [4]float32
	for j := range 2 {
		for k := range 2 {
			q := rows[j][cols[k]:]
			wt := float32(wx[k] * wy[j])
			for ch := range 4 {
				p[ch] = kern.FMA32(wt, float32(q[ch])*(1/255.0), p[ch])
			}
		}
	}
	for _, k := range [2]uint16{s.alpha, uint16(a)} {
		if k != 255 {
			f := float32(k) * (1 / 255.0)
			for ch := range p {
				p[ch] *= f
			}
		}
	}
	for ch := range 4 {
		v := kern.FMA32(float32(d[ch])*(1/255.0), 1-p[3], p[ch])
		d[ch] = byte(math.RoundToEven(float64(float32(min(max(v, 0), 1) * 255))))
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
		s.fy = int32((fixed3232(py) - s.ay.bias()) >> 16)
		yA, yB, wy := s.ay.pack(s.fy)
		s.rowA, s.rowB, s.wy = s.pix[yA*s.rowBytes:], s.pix[yB*s.rowBytes:], wy
	}
	put := func(x int32, a int32, start, span int) {
		i := int(x) - X
		if i < 0 || i >= len(seg)/4 {
			return
		}
		d := seg[4*i : 4*i+4]
		if pipe {
			u := kern.FMA32(float32(x)+0.5, inv[0], kern.FMA32(float32(Y)+0.5, inv[1], inv[2]))
			v := kern.FMA32(float32(x)+0.5, inv[3], kern.FMA32(float32(Y)+0.5, inv[4], inv[5]))
			if s.high {
				s.floats(d, u, v, byte(min(a, 255)))
			} else {
				s.pipe(d, u, v, byte(min(a, 255)))
			}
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

// clipped draws seg as upright does through an antialiased clip of
// coverage cov, whose runs' first pixels starts marks as runs takes them,
// as Skia's SkAAClipBlitter passes the rectangle's blits on: their
// coverage multiplied by the clip's, each run shaded from the later of
// its start and that of the clip's run, which the clip breaks every 255
// pixels.
func (s *xsrc) clipped(seg, cov, starts []byte, inv *[6]float32, rect *[4]float32, X, Y int, pipe bool) {
	L, T, R, B := fdot8(max(rect[0], 0)), fdot8(max(rect[1], 0)), fdot8(rect[2]), fdot8(rect[3])
	if L >= R || T >= B {
		return
	}
	y := int32(Y)
	top, bot := T>>8, B>>8
	alpha, full := int32(255), false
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
		s.fy = int32((fixed3232(py) - s.ay.bias()) >> 16)
		yA, yB, wy := s.ay.pack(s.fy)
		s.rowA, s.rowB, s.wy = s.pix[yA*s.rowBytes:], s.pix[yB*s.rowBytes:], wy
	}
	edge := func(f int32) int32 {
		if full {
			return f
		}
		return alpha * f >> 8
	}
	left, rite := L>>8, R>>8
	one := left == (R-1)>>8
	inner, run := left, 1<<30
	if !one && L&0xff != 0 {
		inner++
	}
	if !full {
		run = 100
	}
	starts, first := starts[len(starts)-len(cov):], starts[:len(starts)-len(cov)]
	cs := X
	if len(cov) > 0 && starts[0] == 0 {
		for j := len(first) - 1; j >= 0; j-- {
			if v := first[j]; v != 0 {
				cs = X - len(first) + j - int(v) + 1
				break
			}
		}
	}
	for i, c := range cov {
		if v := starts[i]; v != 0 {
			cs = X + i - int(v) + 1
		}
		x := int32(X + i)
		var a int32
		start := int(x)
		switch {
		case c == 0:
			continue
		case one:
			if x != left {
				continue
			}
			a = R - L - 1
			if !full {
				a = alpha * (R - L) >> 8
			}
		case x == left && inner > left:
			a = edge(256 - L&0xff)
		case x == rite && R&0xff != 0:
			a = edge(R & 0xff)
		case x >= inner && x < rite:
			a, start = alpha, int(inner)+(int(x-inner))/run*run
		default:
			continue
		}
		m := byte(mulDiv255Round(uint32(min(a, 255)), uint32(c)))
		if m == 0 {
			continue
		}
		d := seg[4*i : 4*i+4]
		if pipe {
			u := kern.FMA32(float32(x)+0.5, inv[0], kern.FMA32(float32(Y)+0.5, inv[1], inv[2]))
			v := kern.FMA32(float32(x)+0.5, inv[3], kern.FMA32(float32(Y)+0.5, inv[4], inv[5]))
			if s.high {
				s.floats(d, u, v, m)
			} else {
				s.pipe(d, u, v, m)
			}
			continue
		}
		s.spanX = max(start, cs+(int(x)-cs)/clipRun*clipRun)
		s.legacy(d, int(x), m)
	}
}

// runs draws seg, the pixels from column X of row Y of a tile, as Skia's
// legacy shader blitter blits a row of antialiased runs with the image's
// shader of inverse inv, each shaded on from its first pixel. cov is
// seg's coverage, and starts the marks of the runs' first pixels in the
// command's row up to seg's end (see scan.Filler.Starts).
func (s *xsrc) runs(seg, cov, starts []byte, inv *[6]float32, X, Y int) {
	s.isx, s.itx = inv[0], inv[2]
	py := float32(float32(float32(Y)+0.5)*inv[4]) + inv[5]
	s.fy = int32((fixed3232(py) - s.ay.bias()) >> 16)
	yA, yB, wy := s.ay.pack(s.fy)
	s.rowA, s.rowB, s.wy = s.pix[yA*s.rowBytes:], s.pix[yB*s.rowBytes:], wy
	starts, first := starts[len(starts)-len(cov):], starts[:len(starts)-len(cov)]
	s.spanX = X
	if len(cov) > 0 && starts[0] == 0 {
		for j := len(first) - 1; j >= 0; j-- {
			if v := first[j]; v != 0 {
				s.spanX = X - len(first) + j - int(v) + 1
				break
			}
		}
	}
	for i, a := range cov {
		if v := starts[i]; v != 0 {
			s.spanX = X + i - int(v) + 1
		}
		if a != 0 {
			s.legacy(seg[4*i:4*i+4], X+i, a)
		}
	}
}

// legacy blends onto d the image's pixel x of the row upright set up, as
// Skia's legacy bitmap shader filters it and scales it by the paint's
// alpha and its blitter blends it at coverage a: srcover where it covers
// the pixel, else SkBlendARGB32.
func (s *xsrc) legacy(d []byte, x int, a byte) {
	s0 := s.spanX + (x-s.spanX)/127*127
	px := float32(float32(float32(s0)+0.5)*s.isx) + s.itx
	f := int32((fixed3232(px) - s.ax.bias() + int64(x-s0)*fixed3232(s.isx)) >> 16)
	xA, xB, wx := s.ax.pack(f)
	var p [4]byte
	bilerp(&p, s.rowA[4*xA:4*xA+4], s.rowA[4*xB:4*xB+4], s.rowB[4*xA:4*xA+4], s.rowB[4*xB:4*xB+4], wx, s.wy)
	if s.alpha != 255 {
		for k := range 4 {
			p[k] = byte(uint32(p[k]) * uint32(s.alpha+1) >> 8)
		}
	}
	blendAA(d, p[:], a)
}

// blendAA blends p over d at coverage a as Skia's legacy blitters blend a
// shaded run: srcover, or SkBlendARGB32 for a run partly covered.
func blendAA(d, p []byte, a byte) {
	if a == 255 {
		srcOver(d, p)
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
