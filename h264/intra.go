package h264

// Intra prediction modes past those of the spec: DC with only the left or
// the top neighbours, or neither, as FFmpeg numbers them.
const (
	predLeftDC = 9
	predTopDC  = 10
	predDC128  = 11
)

// Chroma and 16×16 modes, in FFmpeg's numbering, which the chroma
// syntax uses.
const (
	pred8DC = iota
	pred8H
	pred8V
	pred8Plane
	pred8LeftDC
	pred8TopDC
	pred8DC128
	pred8DCLeft0Top // FFmpeg's ALZHEIMER_DC_L0T_PRED8x8 and the like, for MBAFF
	pred8DC0LT
	pred8DCL0T128
	pred8DC0L128
)

// checkI4 is ff_h264_check_intra4x4_pred_mode: the modes of the blocks on
// the edges of the macroblock whose neighbours are not available are
// replaced, or refused.
func (d *Decoder) checkI4() bool {
	s := &d.s
	for i := range 16 {
		s.i4Mode[i] = s.i4Cache[scan8[i]]
	}
	top := [12]int8{-1, 0, predLeftDC, -1, -1, -1, -1, -1, 0}
	left := [12]int8{0, -1, predTopDC, 0, -1, -1, -1, 0, -1, predDC128}
	if !s.topSamples {
		for _, b := range [4]int{0, 1, 4, 5} {
			m := s.i4Mode[b]
			st := top[m]
			if st < 0 {
				return false
			}
			if st > 0 {
				s.i4Mode[b] = st
			}
		}
	}
	for i, b := range [4]int{0, 2, 8, 10} {
		if i < 2 && s.leftSamplesTop || i >= 2 && s.leftSamplesBot {
			continue
		}
		st := left[s.i4Mode[b]]
		if st < 0 {
			return false
		}
		if st > 0 {
			s.i4Mode[b] = st
		}
	}
	return true
}

// predModeFor is ff_h264_check_intra_pred_mode for a 16×16 or chroma
// mode in FFmpeg's numbering.
func (d *Decoder) predModeFor(mode int, chroma bool) int {
	s := &d.s
	if mode > 3 {
		return -1
	}
	if !s.topSamples {
		mode = [4]int{pred8LeftDC, pred8H, -1, -1}[mode]
		if mode < 0 {
			return -1
		}
	}
	if !s.leftSamples {
		mode = [7]int{pred8TopDC, -1, pred8V, -1, pred8DC128, -1, -1}[mode]
		if mode < 0 {
			return -1
		}
		if chroma && s.leftSamplesTop != s.leftSamplesBot {
			// FFmpeg takes any chroma mode to a mad cow DC mode here.
			m := pred8DCLeft0Top
			if !s.leftSamplesTop {
				m++
			}
			if mode == pred8DC128 {
				m += 2
			}
			mode = m
		}
	}
	return mode
}

// i16ToFFmpeg maps Intra16x16PredMode (Table 8-4) to FFmpeg's numbering.
var i16ToFFmpeg = [4]int{pred8V, pred8H, pred8DC, pred8Plane}

func (d *Decoder) checkI16() bool {
	m := d.predModeFor(i16ToFFmpeg[d.s.i16], false)
	if m < 0 {
		return false
	}
	d.s.i16Mode = m
	return true
}

func (d *Decoder) checkChromaPred(m int) bool {
	s := &d.s
	s.chromaPred = m
	mm := d.predModeFor(m, true)
	if mm < 0 {
		return false
	}
	s.chromaMode = mm
	return true
}

// pred4x4 predicts a 4×4 block in mode (8.3.1.2), its top-right samples
// those above it, or the last of those repeated where tr is false.
func pred4x4[T pixel](dst []T, o, stride, mode int, tr bool, bitDepth int) {
	var t [8]int32
	var l [4]int32
	var tl int32
	top := func() {
		for i := range 4 {
			t[i] = int32(dst[o-stride+i])
		}
		for i := 4; i < 8; i++ {
			if tr {
				t[i] = int32(dst[o-stride+i])
			} else {
				t[i] = t[3]
			}
		}
	}
	lft := func() {
		for i := range 4 {
			l[i] = int32(dst[o+i*stride-1])
		}
	}
	set := func(x, y int, v int32) { dst[o+y*stride+x] = T(v) }
	switch mode {
	case 0:
		for y := range 4 {
			copy(dst[o+y*stride:o+y*stride+4], dst[o-stride:o-stride+4])
		}
	case 1:
		lft()
		for y := range 4 {
			for x := range 4 {
				set(x, y, l[y])
			}
		}
	case 2, predLeftDC, predTopDC, predDC128:
		var v int32
		switch mode {
		case 2:
			top()
			lft()
			v = (t[0] + t[1] + t[2] + t[3] + l[0] + l[1] + l[2] + l[3] + 4) >> 3
		case predLeftDC:
			lft()
			v = (l[0] + l[1] + l[2] + l[3] + 2) >> 2
		case predTopDC:
			top()
			v = (t[0] + t[1] + t[2] + t[3] + 2) >> 2
		default:
			v = 1 << (bitDepth - 1)
		}
		for y := range 4 {
			for x := range 4 {
				set(x, y, v)
			}
		}
	case 3:
		top()
		for y := range 4 {
			for x := range 4 {
				if x == 3 && y == 3 {
					set(x, y, (t[6]+3*t[7]+2)>>2)
				} else {
					set(x, y, (t[x+y]+2*t[x+y+1]+t[x+y+2]+2)>>2)
				}
			}
		}
	case 7:
		top()
		for y := range 4 {
			for x := range 4 {
				i := x + y>>1
				if y&1 == 0 {
					set(x, y, (t[i]+t[i+1]+1)>>1)
				} else {
					set(x, y, (t[i]+2*t[i+1]+t[i+2]+2)>>2)
				}
			}
		}
	case 8:
		lft()
		for y := range 4 {
			for x := range 4 {
				z := x + 2*y
				i := y + x>>1
				switch {
				case z > 5:
					set(x, y, l[3])
				case z == 5:
					set(x, y, (l[2]+3*l[3]+2)>>2)
				case z&1 == 0:
					set(x, y, (l[i]+l[i+1]+1)>>1)
				default:
					set(x, y, (l[i]+2*l[i+1]+l[i+2]+2)>>2)
				}
			}
		}
	default: // 4, 5, 6: they use the top-left sample
		top()
		lft()
		tl = int32(dst[o-stride-1])
		// e[4+k] is p[k, -1] for k >= -1, e[3-k] is p[-1, k].
		var e [9]int32
		e[4] = tl
		for i := range 4 {
			e[5+i] = t[i]
			e[3-i] = l[i]
		}
		px := func(x int) int32 { return e[5+x] } // p[x, -1], x >= -1
		py := func(y int) int32 { return e[3-y] } // p[-1, y], y >= -1
		for y := range 4 {
			for x := range 4 {
				var v int32
				switch mode {
				case 4:
					switch {
					case x > y:
						v = (px(x-y-2) + 2*px(x-y-1) + px(x-y) + 2) >> 2
					case x < y:
						v = (py(y-x-2) + 2*py(y-x-1) + py(y-x) + 2) >> 2
					default:
						v = (px(0) + 2*tl + py(0) + 2) >> 2
					}
				case 5:
					z := 2*x - y
					switch {
					case z >= 0 && z&1 == 0:
						v = (px(x-y>>1-1) + px(x-y>>1) + 1) >> 1
					case z >= 0:
						v = (px(x-y>>1-2) + 2*px(x-y>>1-1) + px(x-y>>1) + 2) >> 2
					case z == -1:
						v = (py(0) + 2*tl + px(0) + 2) >> 2
					default:
						v = (py(y-1) + 2*py(y-2) + py(y-3) + 2) >> 2
					}
				case 6:
					z := 2*y - x
					switch {
					case z >= 0 && z&1 == 0:
						v = (py(y-x>>1-1) + py(y-x>>1) + 1) >> 1
					case z >= 0:
						v = (py(y-x>>1-2) + 2*py(y-x>>1-1) + py(y-x>>1) + 2) >> 2
					case z == -1:
						v = (py(0) + 2*tl + px(0) + 2) >> 2
					default:
						v = (px(x-1) + 2*px(x-2) + px(x-3) + 2) >> 2
					}
				}
				set(x, y, v)
			}
		}
	}
}

// pred8x8l predicts an 8×8 luma block in mode (8.3.2.2), after filtering
// its neighbours as 8.3.2.2.1 does; hasTL and hasTR are whether the
// top-left and top-right samples are available, hasT and hasL the top and
// left ones (only DC modes are used without them).
func pred8x8l[T pixel](dst []T, o, stride, mode int, hasTL, hasTR, hasT, hasL bool, bitDepth int) {
	var t [16]int32 // p'[x, -1]
	var l [8]int32  // p'[-1, y]
	var tl int32    // p'[-1, -1]
	if hasT {
		var p [17]int32 // p[x-1, -1]
		for i := range 8 {
			p[1+i] = int32(dst[o-stride+i])
		}
		for i := 8; i < 16; i++ {
			if hasTR {
				p[1+i] = int32(dst[o-stride+i])
			} else {
				p[1+i] = p[8]
			}
		}
		if hasTL {
			p[0] = int32(dst[o-stride-1])
			t[0] = (p[0] + 2*p[1] + p[2] + 2) >> 2
		} else {
			t[0] = (3*p[1] + p[2] + 2) >> 2
		}
		for x := 1; x < 15; x++ {
			t[x] = (p[x] + 2*p[x+1] + p[x+2] + 2) >> 2
		}
		t[15] = (p[15] + 3*p[16] + 2) >> 2
	}
	if hasL {
		var p [9]int32 // p[-1, y-1]
		for i := range 8 {
			p[1+i] = int32(dst[o+i*stride-1])
		}
		if hasTL {
			p[0] = int32(dst[o-stride-1])
			l[0] = (p[0] + 2*p[1] + p[2] + 2) >> 2
		} else {
			l[0] = (3*p[1] + p[2] + 2) >> 2
		}
		for y := 1; y < 7; y++ {
			l[y] = (p[y] + 2*p[y+1] + p[y+2] + 2) >> 2
		}
		l[7] = (p[7] + 3*p[8] + 2) >> 2
	}
	if hasTL {
		c := int32(dst[o-stride-1])
		switch {
		case hasT && hasL:
			tl = (int32(dst[o-stride]) + 2*c + int32(dst[o-1]) + 2) >> 2
		case hasT:
			tl = (3*c + int32(dst[o-stride]) + 2) >> 2
		case hasL:
			tl = (3*c + int32(dst[o-1]) + 2) >> 2
		default:
			tl = c
		}
	}
	set := func(x, y int, v int32) { dst[o+y*stride+x] = T(v) }
	px := func(x int) int32 {
		if x < 0 {
			return tl
		}
		return t[x]
	}
	py := func(y int) int32 {
		if y < 0 {
			return tl
		}
		return l[y]
	}
	for y := range 8 {
		for x := range 8 {
			var v int32
			switch mode {
			case 0:
				v = t[x]
			case 1:
				v = l[y]
			case 2, predLeftDC, predTopDC, predDC128:
				var sum int32
				switch mode {
				case 2:
					for i := range 8 {
						sum += t[i] + l[i]
					}
					v = (sum + 8) >> 4
				case predLeftDC:
					for i := range 8 {
						sum += l[i]
					}
					v = (sum + 4) >> 3
				case predTopDC:
					for i := range 8 {
						sum += t[i]
					}
					v = (sum + 4) >> 3
				default:
					v = 1 << (bitDepth - 1)
				}
			case 3:
				if x == 7 && y == 7 {
					v = (t[14] + 3*t[15] + 2) >> 2
				} else {
					v = (t[x+y] + 2*t[x+y+1] + t[x+y+2] + 2) >> 2
				}
			case 4:
				switch {
				case x > y:
					v = (px(x-y-2) + 2*px(x-y-1) + px(x-y) + 2) >> 2
				case x < y:
					v = (py(y-x-2) + 2*py(y-x-1) + py(y-x) + 2) >> 2
				default:
					v = (px(0) + 2*tl + py(0) + 2) >> 2
				}
			case 5:
				z := 2*x - y
				switch {
				case z >= 0 && z&1 == 0:
					v = (px(x-y>>1-1) + px(x-y>>1) + 1) >> 1
				case z >= 0:
					v = (px(x-y>>1-2) + 2*px(x-y>>1-1) + px(x-y>>1) + 2) >> 2
				case z == -1:
					v = (py(0) + 2*tl + px(0) + 2) >> 2
				default:
					v = (py(y-2*x-1) + 2*py(y-2*x-2) + py(y-2*x-3) + 2) >> 2
				}
			case 6:
				z := 2*y - x
				switch {
				case z >= 0 && z&1 == 0:
					v = (py(y-x>>1-1) + py(y-x>>1) + 1) >> 1
				case z >= 0:
					v = (py(y-x>>1-2) + 2*py(y-x>>1-1) + py(y-x>>1) + 2) >> 2
				case z == -1:
					v = (py(0) + 2*tl + px(0) + 2) >> 2
				default:
					v = (px(x-2*y-1) + 2*px(x-2*y-2) + px(x-2*y-3) + 2) >> 2
				}
			case 7:
				i := x + y>>1
				if y&1 == 0 {
					v = (t[i] + t[i+1] + 1) >> 1
				} else {
					v = (t[i] + 2*t[i+1] + t[i+2] + 2) >> 2
				}
			case 8:
				z := x + 2*y
				i := y + x>>1
				switch {
				case z > 13:
					v = l[7]
				case z == 13:
					v = (l[6] + 3*l[7] + 2) >> 2
				case z&1 == 0:
					v = (l[i] + l[i+1] + 1) >> 1
				default:
					v = (l[i] + 2*l[i+1] + l[i+2] + 2) >> 2
				}
			}
			set(x, y, v)
		}
	}
}

// predPlane fills a w×h block (16×16 luma, or chroma) with the plane
// prediction of 8.3.3.4 and 8.3.4.4.
func predPlane[T pixel](dst []T, o, stride, w, h int, max int32) {
	p := func(x, y int) int32 { return int32(dst[o+y*stride+x]) }
	hx, hy := w/2, h/2
	var H, V int32
	for i := range hx {
		H += int32(i+1) * (p(hx+i, -1) - p(hx-2-i, -1))
	}
	for i := range hy {
		V += int32(i+1) * (p(-1, hy+i) - p(-1, hy-2-i))
	}
	bm, cm := int32(5), int32(5)
	if w == 8 {
		bm = 34
	}
	if h == 8 {
		cm = 34
	}
	a := 16 * (p(-1, h-1) + p(w-1, -1))
	b := (bm*H + 32) >> 6
	c := (cm*V + 32) >> 6
	for y := range h {
		for x := range w {
			v := (a + b*int32(x-hx+1) + c*int32(y-hy+1) + 16) >> 5
			dst[o+y*stride+x] = T(clip(v, max))
		}
	}
}

// predFlat fills a w×h block: vertically from the row above, horizontally
// from the column left, or with DC values, the 16×16 and chroma modes in
// FFmpeg's numbering other than plane.
func predFlat[T pixel](dst []T, o, stride, w, h, mode, bitDepth int, chroma bool) {
	switch mode {
	case pred8V:
		for y := range h {
			copy(dst[o+y*stride:o+y*stride+w], dst[o-stride:o-stride+w])
		}
		return
	case pred8H:
		for y := range h {
			v := dst[o+y*stride-1]
			r := dst[o+y*stride : o+y*stride+w]
			for x := range r {
				r[x] = v
			}
		}
		return
	}
	if !chroma {
		var sum, n int32
		if mode == pred8DC || mode == pred8TopDC {
			for x := range 16 {
				sum += int32(dst[o-stride+x])
			}
			n += 16
		}
		if mode == pred8DC || mode == pred8LeftDC {
			for y := range 16 {
				sum += int32(dst[o+y*stride-1])
			}
			n += 16
		}
		v := int32(1) << (bitDepth - 1)
		switch n {
		case 32:
			v = (sum + 16) >> 5
		case 16:
			v = (sum + 8) >> 4
		}
		fill(dst, o, stride, w, h, T(v))
		return
	}
	// Chroma DC, a 4×4 block at a time (8.3.4.1 to 8.3.4.3), with FFmpeg's
	// variants for neighbours not available.
	top := func(bx int) int32 {
		var s int32
		for x := range 4 {
			s += int32(dst[o-stride+4*bx+x])
		}
		return s
	}
	left := func(by int) int32 {
		var s int32
		for y := range 4 {
			s += int32(dst[o+(4*by+y)*stride-1])
		}
		return s
	}
	for by := range h / 4 {
		for bx := range w / 4 {
			var v int32
			switch mode {
			case pred8DC:
				switch {
				case bx == 0 && by == 0, bx > 0 && by > 0:
					v = (top(bx) + left(by) + 4) >> 3
				case bx > 0:
					v = (top(bx) + 2) >> 2
				default:
					v = (left(by) + 2) >> 2
				}
			case pred8LeftDC:
				v = (left(by) + 2) >> 2
			case pred8TopDC:
				v = (top(bx) + 2) >> 2
			case pred8DC128:
				v = 1 << (bitDepth - 1)
			case pred8DCLeft0Top, pred8DC0LT, pred8DCL0T128, pred8DC0L128:
				v = mbaffChromaDC(mode, bx, by, top, left, bitDepth)
			}
			fill(dst, o+4*by*stride+4*bx, stride, 4, 4, T(v))
		}
	}
}

func fill[T pixel](dst []T, o, stride, w, h int, v T) {
	for y := range h {
		r := dst[o+y*stride : o+y*stride+w]
		for x := range r {
			r[x] = v
		}
	}
}

// mbaffChromaDC is FFmpeg's pred8x8_mad_cow_dc_* for MBAFF macroblocks
// with constrained intra prediction whose left pair is half intra.
func mbaffChromaDC(mode, bx, by int, top func(int) int32, left func(int) int32, bitDepth int) int32 {
	switch mode {
	case pred8DCLeft0Top:
		if bx == 0 && by == 0 {
			return (top(0) + left(0) + 4) >> 3
		}
		return (top(bx) + 2) >> 2
	case pred8DC0LT:
		switch {
		case bx == 0 && by == 0:
			return (top(0) + 2) >> 2
		case bx > 0 && by > 0:
			return (top(bx) + left(by) + 4) >> 3
		case bx > 0:
			return (top(bx) + 2) >> 2
		}
		return (left(by) + 2) >> 2
	case pred8DCL0T128:
		if by == 1 {
			return 1 << (bitDepth - 1)
		}
	case pred8DC0L128:
		if by == 0 {
			return 1 << (bitDepth - 1)
		}
	}
	return (left(by) + 2) >> 2
}
