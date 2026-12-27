package vp9

type pixel interface{ ~uint8 | ~uint16 }

const (
	dcPred = iota
	vPred
	hPred
	d45Pred
	d135Pred
	d117Pred
	d153Pred
	d207Pred
	d63Pred
	tmPred
	nearestMV
	nearMV
	zeroMV
	newMV
)

const (
	needLeft = 1 << iota
	needAbove
	needAboveRight
)

var extendModes = [10]uint8{
	needAbove | needLeft, needAbove, needLeft, needAboveRight, needLeft | needAbove,
	needLeft | needAbove, needLeft | needAbove, needLeft, needAboveRight, needLeft | needAbove,
}

// intraEdge is where a transform block is and what of its neighbourhood
// prediction may use, as vp9_predict_intra_block works them out.
type intraEdge struct {
	x0, y0         int // in the plane
	frameW, frameH int // the plane's size aligned to 8 luma samples
	top, left      bool
	right          bool
	pastRight      bool // the block reaches past the frame's right edge
	pastBottom     bool
}

// predictIntra predicts the bs×bs transform block at p[off:], as libvpx's
// build_intra_predictors and build_intra_predictors_high.
func predictIntra[T pixel](p []T, stride, off, mode, txSize int, e *intraEdge, bd int) {
	bs := 4 << txSize
	base := 128 << (bd - 8)
	var left [32]T
	var ad [16 + 64]T
	above := ad[16:]
	ext := extendModes[mode]
	if ext&needLeft != 0 {
		if e.left {
			n := bs
			if e.pastBottom && e.y0+bs > e.frameH {
				n = e.frameH - e.y0
			}
			for i := range n {
				left[i] = p[off+i*stride-1]
			}
			for i := n; i < bs; i++ {
				left[i] = left[n-1]
			}
		} else {
			for i := range bs {
				left[i] = T(base + 1)
			}
		}
	}
	if ext&needAbove != 0 {
		if e.top {
			a := p[off-stride:]
			if e.pastRight && e.x0+bs > e.frameW {
				r := e.frameW - e.x0
				copy(above, a[:r])
				for i := r; i < bs; i++ {
					above[i] = above[r-1]
				}
			} else {
				copy(above, a[:bs])
			}
			if e.left {
				ad[15] = p[off-stride-1]
			} else {
				ad[15] = T(base + 1)
			}
		} else {
			for i := range bs {
				above[i] = T(base - 1)
			}
			ad[15] = T(base - 1)
		}
	}
	if ext&needAboveRight != 0 {
		if e.top {
			a := p[off-stride:]
			fourRight := e.right && bs == 4
			switch {
			case !e.pastRight || e.x0+2*bs <= e.frameW:
				if fourRight {
					copy(above, a[:8])
				} else {
					copy(above, a[:bs])
					for i := bs; i < 2*bs; i++ {
						above[i] = above[bs-1]
					}
				}
			case e.x0+bs <= e.frameW:
				if fourRight {
					r := e.frameW - e.x0
					copy(above, a[:r])
					for i := r; i < 2*bs; i++ {
						above[i] = above[r-1]
					}
				} else {
					copy(above, a[:bs])
					for i := bs; i < 2*bs; i++ {
						above[i] = above[bs-1]
					}
				}
			default:
				r := e.frameW - e.x0
				copy(above, a[:r])
				for i := r; i < 2*bs; i++ {
					above[i] = above[r-1]
				}
			}
			if e.left {
				ad[15] = p[off-stride-1]
			} else {
				ad[15] = T(base + 1)
			}
		} else {
			for i := range 2 * bs {
				above[i] = T(base - 1)
			}
			ad[15] = T(base - 1)
		}
	}
	dst := p[off:]
	switch mode {
	case dcPred:
		dcPredict(dst, stride, bs, above, left[:], e.top, e.left, base)
	case vPred:
		for r := range bs {
			copy(dst[r*stride:r*stride+bs], above[:bs])
		}
	case hPred:
		for r := range bs {
			row := dst[r*stride : r*stride+bs]
			for c := range row {
				row[c] = left[r]
			}
		}
	case tmPred:
		tl := int(ad[15])
		hi := 1<<bd - 1
		for r := range bs {
			row := dst[r*stride : r*stride+bs]
			for c := range row {
				row[c] = T(min(max(int(left[r])+int(above[c])-tl, 0), hi))
			}
		}
	case d45Pred:
		d45(dst, stride, bs, above)
	case d63Pred:
		d63(dst, stride, bs, above)
	case d117Pred:
		d117(dst, stride, bs, ad[15:], left[:])
	case d135Pred:
		d135(dst, stride, bs, ad[15:], left[:])
	case d153Pred:
		d153(dst, stride, bs, ad[15:], left[:])
	case d207Pred:
		d207(dst, stride, bs, left[:])
	}
}

func avg2[T pixel](a, b T) T    { return T((int(a) + int(b) + 1) >> 1) }
func avg3[T pixel](a, b, c T) T { return T((int(a) + 2*int(b) + int(c) + 2) >> 2) }

func fill[T pixel](dst []T, stride, bs int, v T) {
	for r := range bs {
		row := dst[r*stride : r*stride+bs]
		for c := range row {
			row[c] = v
		}
	}
}

func dcPredict[T pixel](dst []T, stride, bs int, above, left []T, top, haveLeft bool, base int) {
	sum, n := 0, 0
	if top {
		for _, v := range above[:bs] {
			sum += int(v)
		}
		n += bs
	}
	if haveLeft {
		for _, v := range left[:bs] {
			sum += int(v)
		}
		n += bs
	}
	v := base
	if n != 0 {
		v = (sum + n>>1) / n
	}
	fill(dst, stride, bs, T(v))
}

// d45 is vpx_d45_predictor: d45_predictor, and the 4×4 one.
func d45[T pixel](dst []T, stride, bs int, a []T) {
	if bs == 4 {
		var row [7]T
		for i := range 6 {
			row[i] = avg3(a[i], a[i+1], a[i+2])
		}
		row[6] = a[7]
		for r := range 4 {
			copy(dst[r*stride:r*stride+4], row[r:r+4])
		}
		return
	}
	var row0 [32]T
	for x := 0; x < bs-1; x++ {
		row0[x] = avg3(a[x], a[x+1], a[x+2])
	}
	ar := a[bs-1]
	row0[bs-1] = ar
	for r := range bs {
		row := dst[r*stride : r*stride+bs]
		for c := range row {
			if r+c < bs-1 {
				row[c] = row0[r+c]
			} else {
				row[c] = ar
			}
		}
	}
}

// d63 is vpx_d63_predictor: d63_predictor, and the 4×4 one.
func d63[T pixel](dst []T, stride, bs int, a []T) {
	if bs == 4 {
		var r0, r1 [6]T
		for i := range 5 {
			r0[i] = avg2(a[i], a[i+1])
			r1[i] = avg3(a[i], a[i+1], a[i+2])
		}
		copy(dst[0:4], r0[0:4])
		copy(dst[stride:stride+4], r1[0:4])
		copy(dst[2*stride:2*stride+4], r0[1:5])
		copy(dst[3*stride:3*stride+4], r1[1:5])
		return
	}
	for c := range bs {
		dst[c] = avg2(a[c], a[c+1])
		dst[stride+c] = avg3(a[c], a[c+1], a[c+2])
	}
	for r, size := 2, bs-2; r < bs; r, size = r+2, size-1 {
		for k := 0; k < 2; k++ {
			row := dst[(r+k)*stride : (r+k)*stride+bs]
			src := dst[k*stride+r>>1:]
			copy(row[:size], src[:size])
			for c := size; c < bs; c++ {
				row[c] = a[bs-1]
			}
		}
	}
}

// d117, d135 and d153 take the above row from its top-left sample.
func d117[T pixel](dst []T, stride, bs int, ad, left []T) {
	a := func(i int) T { return ad[i+1] }
	for c := range bs {
		dst[c] = avg2(a(c-1), a(c))
	}
	d := dst[stride:]
	d[0] = avg3(left[0], a(-1), a(0))
	for c := 1; c < bs; c++ {
		d[c] = avg3(a(c-2), a(c-1), a(c))
	}
	d = dst[2*stride:]
	d[0] = avg3(a(-1), left[0], left[1])
	for r := 3; r < bs; r++ {
		d[(r-2)*stride] = avg3(left[r-3], left[r-2], left[r-1])
	}
	for r := 2; r < bs; r++ {
		row := dst[r*stride:]
		for c := 1; c < bs; c++ {
			row[c] = dst[(r-2)*stride+c-1]
		}
	}
}

func d135[T pixel](dst []T, stride, bs int, ad, left []T) {
	a := func(i int) T { return ad[i+1] }
	var border [63]T
	for i := 0; i < bs-2; i++ {
		border[i] = avg3(left[bs-3-i], left[bs-2-i], left[bs-1-i])
	}
	border[bs-2] = avg3(a(-1), left[0], left[1])
	border[bs-1] = avg3(left[0], a(-1), a(0))
	border[bs] = avg3(a(-1), a(0), a(1))
	for i := 0; i < bs-2; i++ {
		border[bs+1+i] = avg3(a(i), a(i+1), a(i+2))
	}
	for i := range bs {
		copy(dst[i*stride:i*stride+bs], border[bs-1-i:])
	}
}

func d153[T pixel](dst []T, stride, bs int, ad, left []T) {
	a := func(i int) T { return ad[i+1] }
	dst[0] = avg2(a(-1), left[0])
	for r := 1; r < bs; r++ {
		dst[r*stride] = avg2(left[r-1], left[r])
	}
	dst[1] = avg3(left[0], a(-1), a(0))
	dst[stride+1] = avg3(a(-1), left[0], left[1])
	for r := 2; r < bs; r++ {
		dst[r*stride+1] = avg3(left[r-2], left[r-1], left[r])
	}
	for c := 0; c < bs-2; c++ {
		dst[2+c] = avg3(a(c-1), a(c), a(c+1))
	}
	for r := 1; r < bs; r++ {
		for c := 0; c < bs-2; c++ {
			dst[r*stride+2+c] = dst[(r-1)*stride+c]
		}
	}
}

func d207[T pixel](dst []T, stride, bs int, left []T) {
	for r := 0; r < bs-1; r++ {
		dst[r*stride] = avg2(left[r], left[r+1])
	}
	dst[(bs-1)*stride] = left[bs-1]
	for r := 0; r < bs-2; r++ {
		dst[r*stride+1] = avg3(left[r], left[r+1], left[r+2])
	}
	dst[(bs-2)*stride+1] = avg3(left[bs-2], left[bs-1], left[bs-1])
	dst[(bs-1)*stride+1] = left[bs-1]
	for c := 0; c < bs-2; c++ {
		dst[(bs-1)*stride+2+c] = left[bs-1]
	}
	for r := bs - 2; r >= 0; r-- {
		for c := 0; c < bs-2; c++ {
			dst[r*stride+2+c] = dst[(r+1)*stride+c]
		}
	}
}
