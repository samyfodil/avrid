package av1

import "github.com/samyfodil/avrid/kern"

// lrUnit is one loop restoration unit's parameters as read_lr_unit (5.11.58)
// stores them.
type lrUnit struct {
	typ    int       // LrType: RestoreNone, RestoreWiener or RestoreSgrproj
	wiener [2][3]int // LrWiener[pass][i]: pass 0 vertical, 1 horizontal
	sgrSet int       // LrSgrSet
	xqd    [2]int    // LrSgrXqd
}

// lrInput is the decoder state the loop restoration process (7.17) reads
// besides the sample planes.
type lrInput struct {
	params *Restoration // Type is FrameRestorationType, Size LoopRestorationSize

	// units holds each plane's units row-major: unit (unitRow, unitCol) is
	// units[p][unitRow*unitCols+unitCol], with unitCols and unitRows as
	// read_lr computes them: lrUnitCount(Size[p], Round2(UpscaledWidth,
	// subX)) and lrUnitCount(Size[p], Round2(FrameHeight, subY)).
	units [3][]lrUnit

	upscaledWidth, frameHeight int
	subX, subY                 int
	bitDepth                   int
	numPlanes                  int
}

// lrScratch is the loop restoration's working memory. It grows to the
// largest unit seen, under 400 by 70 samples, so one kept by the decoder
// makes lrFrame allocation-free after the first frame. The zero value is
// ready to use.
type lrScratch struct {
	src        []int16 // a stripe of a unit with a 3-sample border, and 8 to spare
	inter      []int16 // Wiener horizontal output
	sum, sumSq []int32 // horizontal box sums
	a, b       []int32 // A and B of the box filter process
	flt        [2][]int32
}

const (
	sgrprojPrjBits    = 7
	sgrprojRstBits    = 4
	sgrprojMtableBits = 20
	sgrprojRecipBits  = 12
	sgrprojSgrBits    = 8
)

// lrUnitCount is count_units_in_frame (5.11.57): the number of restoration
// units of unitSize samples across frameSize samples.
func lrUnitCount(unitSize, frameSize int) int {
	return max((frameSize+(unitSize>>1))/unitSize, 1)
}

// lrFrame is the loop restoration process (7.17). It reads the upscaled
// planes cdef (UpscaledCdefFrame) and curr (UpscaledCurrFrame) and writes
// lr (LrFrame) over Round2(upscaledWidth, subX) by Round2(frameHeight, subY)
// samples per plane; planes whose FrameRestorationType is RESTORE_NONE are
// copied. lr must not alias cdef or curr.
func lrFrame[T pixel](lr [3][]T, lrStride [3]int, cdef [3][]T, cdefStride [3]int, curr [3][]T, currStride [3]int, in *lrInput, s *lrScratch) {
	for p := range in.numPlanes {
		sx, sy := 0, 0
		if p > 0 {
			sx, sy = in.subX, in.subY
		}
		w := (in.upscaledWidth + sx) >> sx
		h := (in.frameHeight + sy) >> sy
		if in.params.Type[p] == RestoreNone {
			postCopy(lr[p], lrStride[p], cdef[p], cdefStride[p], w, h)
			continue
		}
		lrPlane(lr[p], lrStride[p], cdef[p], cdefStride[p], curr[p], currStride[p],
			in.units[p], in.params.Size[p], w, h, sy, in.bitDepth, s)
	}
}

// lrPlane restores one plane of width by height samples (7.17), filtering
// each 64-luma-row stripe of each unit at once: the output equals the
// spec's 4x4 block order since a sample's result depends only on its stripe
// and unit.
func lrPlane[T pixel](dst []T, dstStride int, cdef []T, cdefStride int, curr []T, currStride int, units []lrUnit, unitSize, width, height, subY, bitDepth int, s *lrScratch) {
	postCopy(dst, dstStride, cdef, cdefStride, width, height)
	unitRows := lrUnitCount(unitSize, height)
	unitCols := lrUnitCount(unitSize, width)
	planeEndX, planeEndY := width-1, height-1
	for stripe := 0; ; stripe++ {
		stripeStart := (-8 + stripe*64) >> subY
		stripeEnd := stripeStart + 64>>subY - 1
		y0 := max(stripeStart, 0)
		if y0 > planeEndY {
			break
		}
		y1 := min(stripeEnd, planeEndY)
		unitRow := min(unitRows-1, (stripe*64>>subY)/unitSize)
		for unitCol := range unitCols {
			u := &units[unitRow*unitCols+unitCol]
			if u.typ != RestoreWiener && u.typ != RestoreSgrproj {
				continue
			}
			x0 := unitCol * unitSize
			x1 := min((unitCol+1)*unitSize-1, planeEndX)
			if unitCol == unitCols-1 {
				x1 = planeEndX
			}
			w, h := x1-x0+1, y1-y0+1
			lrSource(s, cdef, cdefStride, curr, currStride, x0, y0, w, h, planeEndX, planeEndY, stripeStart, stripeEnd)
			out := dst[y0*dstStride+x0:]
			if u.typ == RestoreWiener {
				lrWiener(out, dstStride, s, u, w, h, bitDepth)
			} else {
				lrSgr(out, dstStride, s, u, y0, w, h, bitDepth)
			}
		}
	}
}

// lrSource gathers the w by h area at (x0, y0) with a 3-sample border into
// s.src, each sample as the get source sample process (7.17.6) returns it
// for the stripe from stripeStart to stripeEnd.
func lrSource[T pixel](s *lrScratch, cdef []T, cdefStride int, curr []T, currStride int, x0, y0, w, h, planeEndX, planeEndY, stripeStart, stripeEnd int) {
	pw, ph := w+6, h+6
	s.src = lrGrow(s.src, pw*ph+8)
	for i := range ph {
		y := min(max(y0+i-3, 0), planeEndY)
		var row []T
		switch {
		case y < stripeStart:
			y = max(stripeStart-2, y)
			row = curr[y*currStride:]
		case y > stripeEnd:
			y = min(stripeEnd+2, y)
			row = curr[y*currStride:]
		default:
			row = cdef[y*cdefStride:]
		}
		out := s.src[i*pw : (i+1)*pw]
		for j := range out {
			out[j] = int16(row[min(max(x0+j-3, 0), planeEndX)])
		}
	}
}

// lrWiener is the Wiener filter process (7.17.4) over the w by h area
// gathered in s.src, writing dst.
func lrWiener[T pixel](dst []T, dstStride int, s *lrScratch, u *lrUnit, w, h, bitDepth int) {
	round0, round1 := 3, 11
	if bitDepth == 12 {
		round0, round1 = 5, 9
	}
	vf := lrWienerTaps(&u.wiener[0])
	hf := lrWienerTaps(&u.wiener[1])
	s.inter = lrGrow(s.inter, w*(h+6))
	if bytePixels[T]() {
		var hk, vk [7]int16
		for i := range hk {
			hk[i], vk[i] = int16(hf[i]), int16(vf[i])
		}
		kern.AV1Wiener(asBytes(dst), 0, dstStride, s.src, w+6, w, h, &hk, &vk, s.inter)
		return
	}
	offset := 1 << (bitDepth + 7 - round0 - 1)
	limit := 1<<(bitDepth+1+7-round0) - 1
	pw := w + 6
	for r := range h + 6 {
		in := s.src[r*pw : (r+1)*pw]
		out := s.inter[r*w : (r+1)*w]
		for c := range out {
			v := 0
			for t := range 7 {
				v += hf[t] * int(in[c+t])
			}
			v = (v + 1<<(round0-1)) >> round0
			out[c] = int16(min(max(v, -offset), limit-offset))
		}
	}
	pmax := 1<<bitDepth - 1
	for r := range h {
		out := dst[r*dstStride : r*dstStride+w]
		for c := range out {
			v := 0
			for t := range 7 {
				v += vf[t] * int(s.inter[(r+t)*w+c])
			}
			v = (v + 1<<(round1-1)) >> round1
			out[c] = T(min(max(v, 0), pmax))
		}
	}
}

// lrWienerTaps is the Wiener coefficient process (7.17.5).
func lrWienerTaps(coeff *[3]int) [7]int {
	var f [7]int
	f[3] = 128
	for i, c := range coeff {
		f[i] = c
		f[6-i] = c
		f[3] -= 2 * c
	}
	return f
}

// lrSgr is the self guided filter process (7.17.2) over the w by h area at
// plane row y0 gathered in s.src, writing dst.
func lrSgr[T pixel](dst []T, dstStride int, s *lrScratch, u *lrUnit, y0, w, h, bitDepth int) {
	params := &sgrParams[u.sgrSet]
	r0, r1 := int(params[0]), int(params[2])
	if r0 != 0 {
		lrBoxFilter(s, 0, int(params[0]), int(params[1]), y0, w, h, bitDepth)
	}
	if r1 != 0 {
		lrBoxFilter(s, 1, int(params[2]), int(params[3]), y0, w, h, bitDepth)
	}
	w0, w1 := u.xqd[0], u.xqd[1]
	w2 := 1<<sgrprojPrjBits - w0 - w1
	const shift = sgrprojRstBits + sgrprojPrjBits
	pmax := 1<<bitDepth - 1
	pw := w + 6
	for i := range h {
		in := s.src[(i+3)*pw+3:]
		out := dst[i*dstStride : i*dstStride+w]
		for j := range out {
			px := int(in[j]) << sgrprojRstBits
			v := w1 * px
			if r0 != 0 {
				v += w0 * int(s.flt[0][i*w+j])
			} else {
				v += w0 * px
			}
			if r1 != 0 {
				v += w2 * int(s.flt[1][i*w+j])
			} else {
				v += w2 * px
			}
			v = (v + 1<<(shift-1)) >> shift
			out[j] = T(min(max(v, 0), pmax))
		}
	}
}

// lrBoxFilter is the box filter process (7.17.3) for one pass over the w by
// h area at plane row y0 gathered in s.src, writing s.flt[pass]. A and B
// are kept for rows -1 to h and columns -1 to w; pass 0 only computes the
// odd plane rows it reads.
func lrBoxFilter(s *lrScratch, pass, r, eps, y0, w, h, bitDepth int) {
	pw, ph := w+6, h+6
	aw := w + 2
	s.sum = lrGrow(s.sum, ph*aw)
	s.sumSq = lrGrow(s.sumSq, ph*aw)
	s.a = lrGrow(s.a, (h+2)*aw)
	s.b = lrGrow(s.b, (h+2)*aw)
	s.flt[pass] = lrGrow(s.flt[pass], w*h)

	// Horizontal sums of 2r+1 samples centred on columns -1 to w.
	for ry := range ph {
		in := s.src[ry*pw : (ry+1)*pw]
		sum := s.sum[ry*aw : (ry+1)*aw]
		sq := s.sumSq[ry*aw : (ry+1)*aw]
		for j := range aw {
			a, b := 0, 0
			for _, c := range in[j+2-r : j+3+r] {
				a += int(c) * int(c)
				b += int(c)
			}
			sum[j] = int32(b)
			sq[j] = int32(a)
		}
	}

	n := (2*r + 1) * (2*r + 1)
	n2e := n * n * eps
	sc := (1<<sgrprojMtableBits + n2e/2) / n2e
	oneOverN := (1<<sgrprojRecipBits + n/2) / n
	sqShift := 2 * (bitDepth - 8)
	sumShift := bitDepth - 8
	for i := -1; i <= h; i++ {
		if pass == 0 && (y0+i)&1 == 0 {
			continue
		}
		ar := s.a[(i+1)*aw : (i+2)*aw]
		br := s.b[(i+1)*aw : (i+2)*aw]
		for j := range aw {
			a, b := 0, 0
			for ry := i + 3 - r; ry <= i+3+r; ry++ {
				a += int(s.sumSq[ry*aw+j])
				b += int(s.sum[ry*aw+j])
			}
			a = (a + (1<<sqShift)>>1) >> sqShift
			d := (b + (1<<sumShift)>>1) >> sumShift
			p := max(0, a*n-d*d)
			z := (p*sc + 1<<(sgrprojMtableBits-1)) >> sgrprojMtableBits
			var a2 int
			switch {
			case z >= 255:
				a2 = 256
			case z == 0:
				a2 = 1
			default:
				a2 = (z<<sgrprojSgrBits + z/2) / (z + 1)
			}
			b2 := (1<<sgrprojSgrBits - a2) * b * oneOverN
			ar[j] = int32(a2)
			br[j] = int32((b2 + 1<<(sgrprojRecipBits-1)) >> sgrprojRecipBits)
		}
	}

	A, B := s.a, s.b
	for i := range h {
		in := s.src[(i+3)*pw+3:]
		out := s.flt[pass][i*w : (i+1)*w]
		up, mid, dn := i*aw+1, (i+1)*aw+1, (i+2)*aw+1
		shift := 5
		for j := range out {
			var a, b int
			switch {
			case pass == 1:
				a = 4*int(A[mid+j]+A[up+j]+A[dn+j]+A[mid+j-1]+A[mid+j+1]) +
					3*int(A[up+j-1]+A[up+j+1]+A[dn+j-1]+A[dn+j+1])
				b = 4*int(B[mid+j]+B[up+j]+B[dn+j]+B[mid+j-1]+B[mid+j+1]) +
					3*int(B[up+j-1]+B[up+j+1]+B[dn+j-1]+B[dn+j+1])
			case (y0+i)&1 != 0:
				shift = 4
				a = 6*int(A[mid+j]) + 5*int(A[mid+j-1]+A[mid+j+1])
				b = 6*int(B[mid+j]) + 5*int(B[mid+j-1]+B[mid+j+1])
			default:
				a = 6*int(A[up+j]+A[dn+j]) + 5*int(A[up+j-1]+A[up+j+1]+A[dn+j-1]+A[dn+j+1])
				b = 6*int(B[up+j]+B[dn+j]) + 5*int(B[up+j-1]+B[up+j+1]+B[dn+j-1]+B[dn+j+1])
			}
			v := a*int(in[j]) + b
			sh := sgrprojSgrBits + shift - sgrprojRstBits
			out[j] = int32((v + 1<<(sh-1)) >> sh)
		}
	}
}

// lrGrow returns buf resized to n, reusing its storage when large enough.
func lrGrow[E int16 | int32](buf []E, n int) []E {
	if cap(buf) < n {
		return make([]E, n)
	}
	return buf[:n]
}
