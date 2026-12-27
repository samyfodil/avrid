package h264

import (
	"unsafe"

	"github.com/samyfodil/avrid/kern"
)

// mcTmp holds the intermediate values of an interpolation.
type mcTmp struct {
	edge [21 * 21]uint16        // reference samples gathered past the picture's edges
	mid  [21 * 16]int32         // horizontal half-sample sums, before rounding
	pred [2][3 * 16 * 16]uint16 // the predictions of a partition from each list
	half [16 * 16]byte          // a second interpolation of 8-bit samples, to average
}

// bytesOf gives s as bytes if T is 8-bit.
func bytesOf[T pixel](s []T) ([]byte, bool) {
	var z T
	if unsafe.Sizeof(z) != 1 {
		return nil, false
	}
	return unsafe.Slice((*byte)(unsafe.Pointer(unsafe.SliceData(s))), len(s)), true
}

// lumaMC8 is lumaMC for 8-bit samples, with FFmpeg's h264_qpel
// functions: each quarter-sample position averages the half samples
// next to it, or a half and a full sample.
func lumaMC8(dst []byte, do, ds int, src []byte, so, ss, w, h, fx, fy int, t *mcTmp) {
	hb := t.half[:]
	switch fy<<2 | fx {
	case 1, 3:
		kern.H264LumaH(dst, do, ds, src, so, ss, w, h)
		kern.H264Avg(dst, do, ds, dst, do, ds, src, so+fx>>1, ss, w, h)
	case 2:
		kern.H264LumaH(dst, do, ds, src, so, ss, w, h)
	case 4, 12:
		kern.H264LumaV(dst, do, ds, src, so, ss, w, h)
		kern.H264Avg(dst, do, ds, dst, do, ds, src, so+fy>>1*ss, ss, w, h)
	case 8:
		kern.H264LumaV(dst, do, ds, src, so, ss, w, h)
	case 5, 7, 13, 15:
		kern.H264LumaH(hb, 0, w, src, so+fy>>1*ss, ss, w, h)
		kern.H264LumaV(dst, do, ds, src, so+fx>>1, ss, w, h)
		kern.H264Avg(dst, do, ds, dst, do, ds, hb, 0, w, w, h)
	case 10:
		kern.H264LumaHV(dst, do, ds, src, so, ss, w, h)
	case 6, 14:
		kern.H264LumaHV(dst, do, ds, src, so, ss, w, h)
		kern.H264LumaH(hb, 0, w, src, so+fy>>1*ss, ss, w, h)
		kern.H264Avg(dst, do, ds, dst, do, ds, hb, 0, w, w, h)
	case 9, 11:
		kern.H264LumaHV(dst, do, ds, src, so, ss, w, h)
		kern.H264LumaV(hb, 0, w, src, so+fx>>1, ss, w, h)
		kern.H264Avg(dst, do, ds, dst, do, ds, hb, 0, w, w, h)
	}
}

func tap6(a, b, c, d, e, f int32) int32 { return a - 5*b + 20*c + 20*d - 5*e + f }

// lumaMC interpolates a w×h luma block at quarter-sample offset (fx, fy)
// from the integer position src[so] (8.4.2.2.1), into dst.
func lumaMC[T pixel](dst []T, do, ds int, src []T, so, ss, w, h, fx, fy int, max int32, t *mcTmp) {
	if fx == 0 && fy == 0 {
		for y := range h {
			copy(dst[do+y*ds:do+y*ds+w], src[so+y*ss:so+y*ss+w])
		}
		return
	}
	if d8, ok := bytesOf(dst); ok {
		s8, _ := bytesOf(src)
		lumaMC8(d8, do, ds, s8, so, ss, w, h, fx, fy, t)
		return
	}
	px := func(x, y int) int32 { return int32(src[so+y*ss+x]) }
	hb := func(x, y int) int32 { // b, the half sample right of (x, y)
		return clip((tap6(px(x-2, y), px(x-1, y), px(x, y), px(x+1, y), px(x+2, y), px(x+3, y))+16)>>5, max)
	}
	vh := func(x, y int) int32 { // h, the half sample below (x, y)
		return clip((tap6(px(x, y-2), px(x, y-1), px(x, y), px(x, y+1), px(x, y+2), px(x, y+3))+16)>>5, max)
	}
	needJ := fx == 2 && fy != 0 || fy == 2 && fx != 0
	if needJ {
		// mid[(y+2)*16+x] is b1 at row y.
		for y := -2; y < h+3; y++ {
			for x := range w {
				t.mid[(y+2)*16+x] = tap6(px(x-2, y), px(x-1, y), px(x, y), px(x+1, y), px(x+2, y), px(x+3, y))
			}
		}
	}
	jc := func(x, y int) int32 {
		m := t.mid[:]
		i := (y+2)*16 + x
		return clip((tap6(m[i-32], m[i-16], m[i], m[i+16], m[i+32], m[i+48])+512)>>10, max)
	}
	for y := range h {
		for x := range w {
			var v int32
			switch fy<<2 | fx {
			case 1:
				v = (px(x, y) + hb(x, y) + 1) >> 1
			case 2:
				v = hb(x, y)
			case 3:
				v = (px(x+1, y) + hb(x, y) + 1) >> 1
			case 4:
				v = (px(x, y) + vh(x, y) + 1) >> 1
			case 8:
				v = vh(x, y)
			case 12:
				v = (px(x, y+1) + vh(x, y) + 1) >> 1
			case 5:
				v = (hb(x, y) + vh(x, y) + 1) >> 1
			case 7:
				v = (hb(x, y) + vh(x+1, y) + 1) >> 1
			case 13:
				v = (vh(x, y) + hb(x, y+1) + 1) >> 1
			case 15:
				v = (vh(x+1, y) + hb(x, y+1) + 1) >> 1
			case 10:
				v = jc(x, y)
			case 6:
				v = (hb(x, y) + jc(x, y) + 1) >> 1
			case 14:
				v = (jc(x, y) + hb(x, y+1) + 1) >> 1
			case 9:
				v = (vh(x, y) + jc(x, y) + 1) >> 1
			case 11:
				v = (jc(x, y) + vh(x+1, y) + 1) >> 1
			}
			dst[do+y*ds+x] = T(v)
		}
	}
}

// chromaMC interpolates a w×h chroma block at eighth-sample offset (fx,
// fy) (8.4.2.2.2).
func chromaMC[T pixel](dst []T, do, ds int, src []T, so, ss, w, h, fx, fy int) {
	a := int32((8 - fx) * (8 - fy))
	b := int32(fx * (8 - fy))
	if d8, ok := bytesOf(dst); ok {
		s8, _ := bytesOf(src)
		kern.H264ChromaMC(d8, do, ds, s8, so, ss, w, h, fx, fy)
		return
	}
	c := int32((8 - fx) * fy)
	e := int32(fx * fy)
	for y := range h {
		r0 := src[so+y*ss:]
		r1 := src[so+(y+1)*ss:]
		for x := range w {
			var v int32
			if e != 0 || b != 0 {
				v = a*int32(r0[x]) + b*int32(r0[x+1]) + c*int32(r1[x]) + e*int32(r1[x+1])
			} else if c != 0 {
				v = a*int32(r0[x]) + c*int32(r1[x])
			} else {
				v = a * int32(r0[x])
			}
			dst[do+y*ds+x] = T((v + 32) >> 6)
		}
	}
}

// refPlane is a plane of a reference frame or field as MC reads it.
type refPlane[T pixel] struct {
	s      []T
	off    int // sample (0, 0)
	stride int
	w, h   int
}

func refPlaneOf[T pixel](r *ref, c int, d *Decoder) refPlane[T] {
	p := r.pic
	s := planeAs[T](p, c)
	stride := p.stride[c] >> d.pixShift
	w := p.f.mbW * 16
	h := p.planeH[c]
	if c > 0 {
		w = d.cw * p.f.mbW
	}
	rp := refPlane[T]{s: s, stride: stride, w: w, h: h}
	if r.structure != picFrame {
		if r.structure == picBottom {
			rp.off = stride
		}
		rp.stride *= 2
		rp.h /= 2
	}
	return rp
}

// fetch gives the samples of p from (x, y), w×h of them, as src and its
// offset and stride: p itself where they lie inside it, a copy whose
// samples past its edges repeat its edges otherwise.
func fetch[T pixel](p *refPlane[T], x, y, w, h int, t *mcTmp) ([]T, int, int) {
	if x >= 0 && y >= 0 && x+w <= p.w && y+h <= p.h {
		return p.s, p.off + y*p.stride + x, p.stride
	}
	e := asT[T](t.edge[:])
	for j := range h {
		yy := min(max(y+j, 0), p.h-1)
		row := p.s[p.off+yy*p.stride:]
		for i := range w {
			e[j*w+i] = row[min(max(x+i, 0), p.w-1)]
		}
	}
	return e, 0, w
}

func asT[T pixel](b []uint16) []T {
	var z T
	n := len(b) * 2 / int(unsafe.Sizeof(z))
	return unsafe.Slice((*T)(unsafe.Pointer(unsafe.SliceData(b))), n)
}

// interMB predicts an inter macroblock, a partition at a time, as
// FFmpeg's hl_motion does.
func interMB[T pixel](d *Decoder, planes [3][]T, off, stride [3]int, max int32) {
	s := &d.s
	switch {
	case s.typ&mb16x16 != 0:
		mcPart(d, planes, off, stride, 0, 0, 4, 4, max)
	case s.typ&mb16x8 != 0:
		mcPart(d, planes, off, stride, 0, 0, 4, 2, max)
		mcPart(d, planes, off, stride, 0, 2, 4, 2, max)
	case s.typ&mb8x16 != 0:
		mcPart(d, planes, off, stride, 0, 0, 2, 4, max)
		mcPart(d, planes, off, stride, 2, 0, 2, 4, max)
	default:
		for i := range 4 {
			x, y := (i&1)*2, (i>>1)*2
			switch st := s.sub[i]; {
			case st&mb16x16 != 0:
				mcPart(d, planes, off, stride, x, y, 2, 2, max)
			case st&mb16x8 != 0:
				mcPart(d, planes, off, stride, x, y, 2, 1, max)
				mcPart(d, planes, off, stride, x, y+1, 2, 1, max)
			case st&mb8x16 != 0:
				mcPart(d, planes, off, stride, x, y, 1, 2, max)
				mcPart(d, planes, off, stride, x+1, y, 1, 2, max)
			default:
				for j := range 4 {
					mcPart(d, planes, off, stride, x+j&1, y+j>>1, 1, 1, max)
				}
			}
		}
	}
}

// mcPart predicts the partition of bw×bh 4×4 blocks at block (bx, by)
// (8.4.2).
func mcPart[T pixel](d *Decoder, planes [3][]T, off, stride [3]int, bx, by, bw, bh int, max int32) {
	s := &d.s
	t := &d.mc
	field := d.structure != picFrame || s.mbField
	idx := c8(bx, by)
	var refs [2]int
	n := 0
	for l := range 2 {
		refs[l] = -1
		if l >= s.sh.listCount {
			continue
		}
		r := int(s.refCache[l][idx])
		if r < 0 {
			continue
		}
		if s.mbaff && s.mbField {
			r = (16 + r) ^ (s.mbY & 1)
		}
		refs[l] = r
		n++
	}
	if n == 0 {
		return
	}
	x := s.mbX*16 + bx*4
	y := by * 4
	if field {
		y += s.mbY >> 1 * 16
	} else {
		y += s.mbY * 16
	}
	w, h := bw*4, bh*4
	cw, ch := w/2, h/2
	switch d.chroma {
	case 2:
		ch = h
	case 3:
		cw, ch = w, h
	}
	var pos [3]int
	for c := range 3 {
		switch {
		case c == 0 || d.chroma == 3:
			pos[c] = off[c] + by*4*stride[c] + bx*4
		case d.chroma == 2:
			pos[c] = off[c] + by*4*stride[c] + bx*2
		default:
			pos[c] = off[c] + by*2*stride[c] + bx*2
		}
	}
	// A partition predicted from one list without explicit weights goes
	// straight to the picture, as FFmpeg's mc_part_std puts it.
	direct := n == 1 && s.sh.wt.use != 1
	for l := range 2 {
		r := refs[l]
		if r < 0 {
			continue
		}
		ref := &s.refList[l][r]
		if ref.pic == nil {
			return
		}
		mv := s.mvCache[l][idx]
		pred := asT[T](t.pred[l][:])
		mx, my := int(mv[0]), int(mv[1])
		lp := refPlaneOf[T](ref, 0, d)
		if direct {
			lumaBlock(planes[0], pos[0], stride[0], &lp, x, y, w, h, mx, my, max, t)
		} else {
			lumaBlock(pred, 0, w, &lp, x, y, w, h, mx, my, max, t)
		}
		if d.chroma == 3 {
			for c := 1; c < 3; c++ {
				cp := refPlaneOf[T](ref, c, d)
				if direct {
					lumaBlock(planes[c], pos[c], stride[c], &cp, x, y, w, h, mx, my, max, t)
				} else {
					lumaBlock(pred, c*256, w, &cp, x, y, w, h, mx, my, max, t)
				}
			}
			continue
		}
		if d.chroma == 0 {
			continue
		}
		// Chroma positions in eighths of a chroma sample across, and
		// down for 4:2:0; 4:2:2 has luma's rows (8.4.1.4, 8.4.2.2.2).
		ax, ay := x*4+mx, y*4+my
		var iy, fy int
		if d.chroma == 1 {
			if field {
				ay += 2 * ((s.mbY & 1) - (ref.structure - 1))
			}
			iy, fy = ay>>3, ay&7
		} else {
			iy, fy = ay>>2, (ay&3)<<1
		}
		for c := 1; c < 3; c++ {
			cp := refPlaneOf[T](ref, c, d)
			src, so, ss := fetch(&cp, ax>>3, iy, cw+1, ch+1, t)
			if direct {
				chromaMC(planes[c], pos[c], stride[c], src, so, ss, cw, ch, ax&7, fy)
			} else {
				chromaMC(pred, c*256, cw, src, so, ss, cw, ch, ax&7, fy)
			}
		}
	}
	if direct {
		return
	}
	wt := &s.sh.wt
	p0 := asT[T](t.pred[0][:])
	p1 := asT[T](t.pred[1][:])
	np := 3
	if d.chroma == 0 {
		np = 1
	}
	bd := d.bitDepth
	for c := range np {
		pw, ph := w, h
		if c > 0 {
			pw, ph = cw, ch
		}
		po := c * 256
		dst, do, ds := planes[c], pos[c], stride[c]
		chromaW := c > 0
		denom := wt.lumaDenom
		if chromaW {
			denom = wt.chromaDenom
		}
		weightOf := func(l, r int) (int32, int32) {
			var v [2]int16
			if chromaW {
				v = wt.chroma[l][r][c-1]
			} else {
				v = wt.luma[l][r]
			}
			return int32(v[0]), int32(v[1]) << (bd - 8)
		}
		if d8, ok := bytesOf(dst); ok {
			a8, _ := bytesOf(p0)
			b8, _ := bytesOf(p1)
			switch {
			case n == 2 && wt.use == 2:
				w0 := int(s.implicit[refs[0]][refs[1]][s.mbY&1])
				kern.H264Biweight(d8, do, ds, a8, po, pw, b8, po, pw, pw, ph, 5, w0, 64-w0, 0)
			case n == 2 && wt.use == 1:
				w0, o0 := weightOf(0, refs[0])
				w1, o1 := weightOf(1, refs[1])
				kern.H264Biweight(d8, do, ds, a8, po, pw, b8, po, pw, pw, ph, denom, int(w0), int(w1), int((o0+o1+1)>>1))
			case n == 2:
				kern.H264Avg(d8, do, ds, a8, po, pw, b8, po, pw, pw, ph)
			default:
				p := a8
				l := 0
				if refs[0] < 0 {
					p, l = b8, 1
				}
				w0, o0 := weightOf(l, refs[l])
				kern.H264Weight(d8, do, ds, p, po, pw, pw, ph, denom, int(w0), int(o0))
			}
			continue
		}
		switch {
		case n == 2 && wt.use == 2:
			w0 := int32(s.implicit[refs[0]][refs[1]][s.mbY&1])
			biweight(dst, do, ds, p0[po:], p1[po:], pw, ph, 5, w0, 64-w0, 0, max)
		case n == 2 && wt.use == 1:
			w0, o0 := weightOf(0, refs[0])
			w1, o1 := weightOf(1, refs[1])
			biweight(dst, do, ds, p0[po:], p1[po:], pw, ph, denom, w0, w1, (o0+o1+1)>>1, max)
		case n == 2:
			for j := range ph {
				row := dst[do+j*ds : do+j*ds+pw]
				a, b := p0[po+j*pw:], p1[po+j*pw:]
				for i := range row {
					row[i] = T((int32(a[i]) + int32(b[i]) + 1) >> 1)
				}
			}
		default:
			l := 0
			if refs[0] < 0 {
				l = 1
			}
			p := asT[T](t.pred[l][:])[po:]
			w0, o0 := weightOf(l, refs[l])
			weight(dst, do, ds, p, pw, ph, denom, w0, o0, max)
		}
	}
}

// lumaBlock predicts a w×h block from luma-like plane p at (x, y) moved
// by the quarter-sample vector (mx, my), into dst[do:], rows ds apart.
func lumaBlock[T pixel](dst []T, do, ds int, p *refPlane[T], x, y, w, h, mx, my int, max int32, t *mcTmp) {
	fx, fy := mx&3, my&3
	x += mx >> 2
	y += my >> 2
	x0, x1, y0, y1 := x, x+w, y, y+h
	if fx != 0 {
		x0, x1 = x-2, x+w+3
	}
	if fy != 0 {
		y0, y1 = y-2, y+h+3
	}
	src, so, ss := fetch(p, x0, y0, x1-x0, y1-y0, t)
	so += (x - x0) + (y-y0)*ss
	lumaMC(dst, do, ds, src, so, ss, w, h, fx, fy, max, t)
}

// weight is the explicit weighted prediction of one list (8.4.2.3.2).
func weight[T pixel](dst []T, do, ds int, p []T, w, h, denom int, wt, o, max int32) {
	for j := range h {
		row := dst[do+j*ds : do+j*ds+w]
		a := p[j*w:]
		for i := range row {
			var v int32
			if denom >= 1 {
				v = (int32(a[i])*wt+int32(1)<<(denom-1))>>denom + o
			} else {
				v = int32(a[i])*wt + o
			}
			row[i] = T(clip(v, max))
		}
	}
}

// biweight is the weighted prediction of two lists (8.4.2.3.2), o the
// sum of their offsets halved.
func biweight[T pixel](dst []T, do, ds int, p0, p1 []T, w, h, denom int, w0, w1, o, max int32) {
	for j := range h {
		row := dst[do+j*ds : do+j*ds+w]
		a, b := p0[j*w:], p1[j*w:]
		for i := range row {
			v := (int32(a[i])*w0+int32(b[i])*w1+int32(1)<<denom)>>(denom+1) + o
			row[i] = T(clip(v, max))
		}
	}
}
