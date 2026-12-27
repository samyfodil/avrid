package vp9

import (
	"unsafe"

	"github.com/samyfodil/avrid/kern"
)

// scaleFactors is libvpx's struct scale_factors.
type scaleFactors struct {
	x, y         int // x_scale_fp and y_scale_fp, -1 if invalid
	xStep, yStep int
}

// newScale is vp9_setup_scale_factors_for_frame.
func newScale(otherW, otherH, w, h int) scaleFactors {
	if !validRefSize(otherW, otherH, w, h) {
		return scaleFactors{x: -1, y: -1}
	}
	s := scaleFactors{x: otherW << 14 / w, y: otherH << 14 / h}
	s.xStep, s.yStep = s.scaleX(16), s.scaleY(16)
	return s
}

func (s *scaleFactors) valid() bool  { return s.x != -1 && s.y != -1 }
func (s *scaleFactors) scaled() bool { return s.valid() && (s.x != 1<<14 || s.y != 1<<14) }

func (s *scaleFactors) scaleX(v int) int { return int(int64(v) * int64(s.x) >> 14) }
func (s *scaleFactors) scaleY(v int) int { return int(int64(v) * int64(s.y) >> 14) }

var kernels = [4]*[16][8]int16{&filtersRegular, &filtersSmooth, &filtersSharp, &filtersBilinear}

type mcScratch[T pixel] struct {
	border [(64*2 + 16) * (64*2 + 16)]T
	tmp    [64 * 135]T
}

// predictInter is dec_build_inter_predictors_sb.
func (t *tileDec[T]) predictInter() {
	d := t.d
	mi := t.mi
	kernel := kernels[mi.interp&3]
	miX, miY := t.miCol*8, t.miRow*8
	for r := range 1 + b2i(mi.compound()) {
		ri := int(mi.ref[r]) - 1
		sf := &d.scale[ri]
		if !sf.valid() {
			t.fail(ErrUnsupported)
			return
		}
		ref := &t.refs[ri]
		for p := range 3 {
			ssx, ssy := t.ss(p)
			n4w, n4h := (t.bw<<1)>>ssx, (t.bh<<1)>>ssy
			bw, bh := 4*n4w, 4*n4h
			if mi.sbType < block8x8 {
				i := 0
				for y := range n4h {
					for x := range n4w {
						m := t.splitMV(p, r, i)
						i++
						t.predict(p, ref, sf, kernel, bw, bh, 4*x, 4*y, 4, 4, miX, miY, m, r == 1)
					}
				}
			} else {
				t.predict(p, ref, sf, kernel, bw, bh, 0, 0, bw, bh, miX, miY, mi.mv[r], r == 1)
			}
		}
	}
}

// splitMV is average_split_mvs.
func (t *tile) splitMV(p, r, block int) mv {
	ssx, ssy := t.ss(p)
	b := &t.mi.bmi
	switch ssx<<1 | ssy {
	case 0:
		return b[block].mv[r]
	case 1:
		return avgMV2(b[block].mv[r], b[block+2].mv[r])
	case 2:
		return avgMV2(b[block].mv[r], b[block+1].mv[r])
	}
	q4 := func(v int) int16 {
		if v < 0 {
			return int16((v - 2) / 4)
		}
		return int16((v + 2) / 4)
	}
	return mv{
		q4(int(b[0].mv[r].row) + int(b[1].mv[r].row) + int(b[2].mv[r].row) + int(b[3].mv[r].row)),
		q4(int(b[0].mv[r].col) + int(b[1].mv[r].col) + int(b[2].mv[r].col) + int(b[3].mv[r].col)),
	}
}

func avgMV2(a, b mv) mv {
	q2 := func(v int) int16 {
		if v < 0 {
			return int16((v - 1) / 2)
		}
		return int16((v + 1) / 2)
	}
	return mv{q2(int(a.row) + int(b.row)), q2(int(a.col) + int(b.col))}
}

// predict is dec_build_inter_predictors: it predicts the w×h samples at
// (x, y) of the block's bw×bh in plane p.
func (t *tileDec[T]) predict(p int, ref *planes[T], sf *scaleFactors, kernel *[16][8]int16, bw, bh, x, y, w, h, miX, miY int, m mv, avg bool) {
	d := t.d
	ssx, ssy := t.ss(p)
	rb := ref.buf
	fw, fh := rb.w, rb.h
	if p > 0 {
		fw, fh = rb.cw, rb.ch
	}
	var x0, y0, x016, y016, mvr, mvc, xs, ys int
	if sf.scaled() {
		// clamp_mv_to_umv_border_sb
		spelLeft := (4 + bw) << 4
		spelRight := spelLeft - 16
		spelTop := (4 + bh) << 4
		spelBottom := spelTop - 16
		r := int(int16(int(m.row) * (1 << (1 - ssy))))
		c := int(int16(int(m.col) * (1 << (1 - ssx))))
		c = min(max(c, t.toLeft*(1<<(1-ssx))-spelLeft), t.toRight*(1<<(1-ssx))+spelRight)
		r = min(max(r, t.toTop*(1<<(1-ssy))-spelTop), t.toBot*(1<<(1-ssy))+spelBottom)
		xStart := (-t.toLeft) >> (3 + ssx)
		yStart := (-t.toTop) >> (3 + ssy)
		x016 = sf.scaleX((xStart + x) << 4)
		y016 = sf.scaleY((yStart + y) << 4)
		x0 = sf.scaleX(xStart + x)
		y0 = sf.scaleY(yStart + y)
		// vp9_scale_mv
		xOff := sf.scaleX((miX+x)<<4) & 15
		yOff := sf.scaleY((miY+y)<<4) & 15
		mvr = sf.scaleY(r) + yOff
		mvc = sf.scaleX(c) + xOff
		xs, ys = sf.xStep, sf.yStep
	} else {
		x0 = (-t.toLeft)>>(3+ssx) + x
		y0 = (-t.toTop)>>(3+ssy) + y
		x016, y016 = x0<<4, y0<<4
		mvr = int(m.row) * (1 << (1 - ssy))
		mvc = int(m.col) * (1 << (1 - ssx))
		xs, ys = 16, 16
	}
	subX, subY := mvc&15, mvr&15
	x0 += mvc >> 4
	y0 += mvr >> 4
	x016 += mvc
	y016 += mvr
	src, sstride := ref.p[p], ref.stride[p]
	so := 0
	// The block reads [x0, x1]×[y0, y1] of the reference, with the
	// filter taps around it; where that leaves the frame, it reads a copy
	// with the frame's edge samples repeated (build_mc_border).
	x1 := (x016+(w-1)*xs)>>4 + 1
	y1 := (y016+(h-1)*ys)>>4 + 1
	bx0, by0 := x0, y0
	xPad, yPad := 0, 0
	if subX != 0 || sf.xStep != 16 && sf.scaled() {
		bx0 -= 3
		x1 += 4
		xPad = 1
	}
	if subY != 0 || sf.yStep != 16 && sf.scaled() {
		by0 -= 3
		y1 += 4
		yPad = 1
	}
	if bx0 < 0 || bx0 > fw-1 || x1 < 0 || x1 > fw-1 || by0 < 0 || by0 > fh-1 || y1 < 0 || y1 > fh-1 {
		bW, bH := x1-bx0+1, y1-by0+1
		buf := t.mc.border[:]
		if bW*bH > len(buf) {
			t.fail(ErrFormat)
			return
		}
		left := min(max(-bx0, 0), bW)
		right := min(max(bx0+bW-fw, 0), bW-left)
		for r := range bH {
			sy := min(max(by0+r, 0), fh-1) * sstride
			row := buf[r*bW : r*bW+bW]
			edge := src[sy : sy+fw]
			for c := range left {
				row[c] = edge[0]
			}
			if left+right < bW {
				copy(row[left:bW-right], edge[bx0+left:])
			}
			for c := bW - right; c < bW; c++ {
				row[c] = edge[fw-1]
			}
		}
		src, sstride = buf, bW
		so = yPad*3*bW + xPad*3
	} else {
		so = y0*sstride + x0
	}
	dst := t.cur.p[p]
	dstride := t.cur.stride[p]
	doff := ((miY>>ssy)+y)*dstride + (miX >> ssx) + x
	convolve(dst[doff:], dstride, src, sstride, so, kernel, subX, xs, subY, ys, w, h, avg, d.h.depth, t.mc.tmp[:])
}

// convolve is vpx_convolve8 and its avg, copy, one-pass and scaled
// variants, which the identity filter of a whole sample position makes
// one: it filters horizontally into a 64-wide buffer of samples, then
// vertically.
func convolve[T pixel](dst []T, dstride int, src []T, sstride, so int, k *[16][8]int16, x0q4, xstep, y0q4, ystep, w, h int, avg bool, bd int, tmp []T) {
	hi := 1<<bd - 1
	horiz := x0q4 != 0 || xstep != 16
	vert := y0q4 != 0 || ystep != 16
	switch {
	case !horiz && !vert:
		for r := range h {
			s := src[so+r*sstride : so+r*sstride+w]
			dr := dst[r*dstride : r*dstride+w]
			if avg {
				s = s[:len(dr)]
				for c := range dr {
					dr[c] = T((int(dr[c]) + int(s[c]) + 1) >> 1)
				}
			} else {
				copy(dr, s)
			}
		}
	case !vert:
		hconv(dst, dstride, src, sstride, so, k, x0q4, xstep, w, h, avg, hi)
	case !horiz:
		vconv(dst, dstride, src, sstride, so, k, y0q4, ystep, w, h, avg, hi)
	default:
		ih := ((h-1)*ystep+y0q4)>>4 + 8
		hconv(tmp, 64, src, sstride, so-3*sstride, k, x0q4, xstep, w, ih, false, hi)
		vconv(dst, dstride, tmp, 64, 3*64, k, y0q4, ystep, w, h, avg, hi)
	}
}

func hconv[T pixel](dst []T, dstride int, src []T, sstride, so int, k *[16][8]int16, x0q4, xstep, w, h int, avg bool, hi int) {
	if d, ok := bytesOf(dst); ok && xstep == 16 {
		s, _ := bytesOf(src)
		kern.VP9ConvH(d, 0, dstride, s, so, sstride, &k[x0q4&15], w, h, avg)
		return
	}
	f := &k[x0q4&15]
	f0, f1, f2, f3 := int(f[0]), int(f[1]), int(f[2]), int(f[3])
	f4, f5, f6, f7 := int(f[4]), int(f[5]), int(f[6]), int(f[7])
	for r := range h {
		s := src[so+r*sstride-3:]
		dr := dst[r*dstride : r*dstride+w]
		if xstep != 16 {
			xq := x0q4
			for c := range dr {
				f := &k[xq&15]
				sx := s[xq>>4:]
				sum := int(sx[0])*int(f[0]) + int(sx[1])*int(f[1]) + int(sx[2])*int(f[2]) + int(sx[3])*int(f[3]) +
					int(sx[4])*int(f[4]) + int(sx[5])*int(f[5]) + int(sx[6])*int(f[6]) + int(sx[7])*int(f[7])
				v := min(max((sum+64)>>7, 0), hi)
				if avg {
					v = (int(dr[c]) + v + 1) >> 1
				}
				dr[c] = T(v)
				xq += xstep
			}
			continue
		}
		s = s[:w+7]
		for c := range dr {
			sx := s[c : c+8 : c+8]
			sum := int(sx[0])*f0 + int(sx[1])*f1 + int(sx[2])*f2 + int(sx[3])*f3 +
				int(sx[4])*f4 + int(sx[5])*f5 + int(sx[6])*f6 + int(sx[7])*f7
			v := min(max((sum+64)>>7, 0), hi)
			if avg {
				v = (int(dr[c]) + v + 1) >> 1
			}
			dr[c] = T(v)
		}
	}
}

func vconv[T pixel](dst []T, dstride int, src []T, sstride, so int, k *[16][8]int16, y0q4, ystep, w, h int, avg bool, hi int) {
	if d, ok := bytesOf(dst); ok && ystep == 16 {
		s, _ := bytesOf(src)
		kern.VP9ConvV(d, 0, dstride, s, so, sstride, &k[y0q4&15], w, h, avg)
		return
	}
	yq := y0q4
	for r := range h {
		f := &k[yq&15]
		f0, f1, f2, f3 := int(f[0]), int(f[1]), int(f[2]), int(f[3])
		f4, f5, f6, f7 := int(f[4]), int(f[5]), int(f[6]), int(f[7])
		o := so + ((yq>>4)-3)*sstride
		dr := dst[r*dstride : r*dstride+w]
		n := len(dr)
		s0 := src[o:][:n]
		s1 := src[o+sstride:][:n]
		s2 := src[o+2*sstride:][:n]
		s3 := src[o+3*sstride:][:n]
		s4 := src[o+4*sstride:][:n]
		s5 := src[o+5*sstride:][:n]
		s6 := src[o+6*sstride:][:n]
		s7 := src[o+7*sstride:][:n]
		for c := range dr {
			sum := int(s0[c])*f0 + int(s1[c])*f1 + int(s2[c])*f2 + int(s3[c])*f3 +
				int(s4[c])*f4 + int(s5[c])*f5 + int(s6[c])*f6 + int(s7[c])*f7
			v := min(max((sum+64)>>7, 0), hi)
			if avg {
				v = (int(dr[c]) + v + 1) >> 1
			}
			dr[c] = T(v)
		}
		yq += ystep
	}
}

// bytesOf gives s as bytes if T is 8-bit.
func bytesOf[T pixel](s []T) ([]byte, bool) {
	var z T
	if unsafe.Sizeof(z) != 1 {
		return nil, false
	}
	return unsafe.Slice((*byte)(unsafe.Pointer(unsafe.SliceData(s))), len(s)), true
}
