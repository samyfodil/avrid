package av1

// interRound holds the rounding variables of 7.11.3.2: InterRound0,
// InterRound1 and InterPostRound.
type interRound struct {
	round0, round1, postRound int
}

// newInterRound is the rounding variables derivation process (7.11.3.2).
func newInterRound(isCompound bool, bitDepth int) interRound {
	r := interRound{round0: 3, round1: 11}
	if isCompound {
		r.round1 = 7
	}
	if bitDepth == 12 {
		r.round0 += 2
		if !isCompound {
			r.round1 -= 2
		}
	}
	r.postRound = 2*7 - (r.round0 + r.round1)
	return r
}

// mvScale is the part of the motion vector scaling process (7.11.3.3)
// that depends only on the two frames' sizes: xScale, yScale and the
// output step sizes stepX, stepY. dav1d keeps the same per reference
// (f->svc).
type mvScale struct {
	xScale, yScale int
	stepX, stepY   int
}

// newMvScale derives mvScale from RefUpscaledWidth[refIdx],
// RefFrameHeight[refIdx], FrameWidth and FrameHeight (7.11.3.3). The
// caller has checked the conformance limits of 7.11.3.3, which bound the
// steps to 2048.
func newMvScale(refUpscaledWidth, refFrameHeight, frameWidth, frameHeight int) mvScale {
	xs := int((int64(refUpscaledWidth)<<14 + int64(frameWidth/2)) / int64(frameWidth))
	ys := int((int64(refFrameHeight)<<14 + int64(frameHeight/2)) / int64(frameHeight))
	return mvScale{
		xScale: xs, yScale: ys,
		stepX: int(round2Signed64(int64(xs), 14-10)),
		stepY: int(round2Signed64(int64(ys), 14-10)),
	}
}

// start is the rest of the motion vector scaling process (7.11.3.3), as
// dav1d's mc() computes pos_x and pos_y: the position startX, startY in
// 1/1024 sample of the block whose top-left sample is (x, y) in a plane
// with subsampling subX, subY, moved by the motion vector (mvRow, mvCol)
// in 1/8 luma sample.
func (s *mvScale) start(x, y, subX, subY, mvRow, mvCol int) (startX, startY int) {
	origX := int64(x<<4 + (2*mvCol)>>subX + 8)
	origY := int64(y<<4 + (2*mvRow)>>subY + 8)
	baseX := origX*int64(s.xScale) - 8<<14
	baseY := origY*int64(s.yScale) - 8<<14
	startX = int(round2Signed64(baseX, 14+4-10)) + 32
	startY = int(round2Signed64(baseY, 14+4-10)) + 32
	return
}

// refPlane is a plane of the frame inter prediction reads from: samples
// with their stride, and lastX, lastY, the coordinates of its bottom-right
// sample as 7.11.3.4 derives them (((RefUpscaledWidth + subX) >> subX) - 1
// and ((RefFrameHeight + subY) >> subY) - 1, or the intra block copy
// values of step 11 of 7.11.3.1).
type refPlane[T pixel] struct {
	pix          []T
	stride       int
	lastX, lastY int
}

// interMidRows is the largest intermediateHeight of 7.11.3.4: a 128-high
// block from a reference twice the size, ((127*2048 + 1023) >> 10) + 8.
const interMidRows = 262

// interScratch is the working memory of blockInterPrediction: the
// intermediate array of 7.11.3.4, which fits int16 (see the note of
// 7.11.3.2), as dav1d's mid.
type interScratch struct {
	mid [interMidRows * 128]int16
}

// reducedFilter is the interpolation filter 7.11.3.4 uses along a block
// dimension of 4 or less: the 4-tap variants of EIGHTTAP and EIGHTTAP_SMOOTH.
func reducedFilter(f int) int {
	switch f {
	case FilterEightTap, FilterEightTapSharp:
		return 4
	case FilterEightTapSmooth:
		return 5
	}
	return f
}

// blockInterPrediction is the block inter prediction process (7.11.3.4),
// as dav1d's put_8tap_scaled_c and prep_8tap_scaled_c compute it (its
// unscaled functions give the same result for steps of 1024). startX,
// startY, stepX and stepY come from 7.11.3.3; filterX and filterY are
// InterpFilters[candRow][candCol][1] (horizontal) and [0] (vertical),
// before the reduction for small blocks, which this applies. pred gets the
// w×h array pred of 7.11.3.4 with stride w; w and h are at most 128.
func blockInterPrediction[T pixel](s *interScratch, pred []int32, ref *refPlane[T], startX, startY, stepX, stepY, w, h, filterX, filterY int, r interRound) {
	if w <= 4 {
		filterX = reducedFilter(filterX)
	}
	if h <= 4 {
		filterY = reducedFilter(filterY)
	}
	midH := (((h-1)*stepY + 1<<10 - 1) >> 10) + 8
	mid := s.mid[:midH*w]
	fx := &subpelFilters[filterX]
	lastX, lastY := ref.lastX, ref.lastY
	rnd0, sh0 := int32(1)<<r.round0>>1, uint(r.round0)
	y0 := startY>>10 - 3
	for i := range midH {
		yy := mcClip3(0, lastY, y0+i)
		row := ref.pix[yy*ref.stride : yy*ref.stride+lastX+1]
		out := mid[i*w : i*w+w]
		p := startX
		for c := range out {
			f := &fx[(p>>6)&15]
			x0 := p>>10 - 3
			var sum int32
			if x0 >= 0 && x0+8 <= len(row) {
				src := row[x0 : x0+8 : x0+8]
				sum = int32(f[0])*int32(src[0]) + int32(f[1])*int32(src[1]) +
					int32(f[2])*int32(src[2]) + int32(f[3])*int32(src[3]) +
					int32(f[4])*int32(src[4]) + int32(f[5])*int32(src[5]) +
					int32(f[6])*int32(src[6]) + int32(f[7])*int32(src[7])
			} else {
				for t := range 8 {
					sum += int32(f[t]) * int32(row[mcClip3(0, lastX, x0+t)])
				}
			}
			out[c] = int16((sum + rnd0) >> sh0)
			p += stepX
		}
	}
	fy := &subpelFilters[filterY]
	rnd1, sh1 := int32(1)<<r.round1>>1, uint(r.round1)
	for i := range h {
		p := startY&1023 + stepY*i
		f := &fy[(p>>6)&15]
		m := mid[(p>>10)*w:]
		out := pred[i*w : i*w+w]
		for c := range out {
			sum := int32(f[0])*int32(m[c]) + int32(f[1])*int32(m[w+c]) +
				int32(f[2])*int32(m[2*w+c]) + int32(f[3])*int32(m[3*w+c]) +
				int32(f[4])*int32(m[4*w+c]) + int32(f[5])*int32(m[5*w+c]) +
				int32(f[6])*int32(m[6*w+c]) + int32(f[7])*int32(m[7*w+c])
			out[c] = (sum + rnd1) >> sh1
		}
	}
}

// putInterPred writes a single prediction (isCompound and IsInterIntra 0,
// 7.11.3.1): Clip1(pred) for the w×h pred of stride w. InterPostRound is 0
// for single predictions. dav1d's put functions clip the same.
func putInterPred[T pixel](dst []T, dstStride int, pred []int32, w, h, bitDepth int) {
	maxV := int32(1)<<bitDepth - 1
	for i := range h {
		d := dst[i*dstStride : i*dstStride+w]
		p := pred[i*w : i*w+w]
		for j := range d {
			d[j] = T(min(max(p[j], 0), maxV))
		}
	}
}

// putInterAvg writes a COMPOUND_AVERAGE prediction (7.11.3.1):
// Clip1(Round2(p0 + p1, 1 + InterPostRound)), as dav1d's avg_c.
func putInterAvg[T pixel](dst []T, dstStride int, p0, p1 []int32, w, h int, r interRound, bitDepth int) {
	maxV := int32(1)<<bitDepth - 1
	sh := uint(1 + r.postRound)
	rnd := int32(1) << sh >> 1
	for i := range h {
		d := dst[i*dstStride : i*dstStride+w]
		a := p0[i*w : i*w+w]
		b := p1[i*w : i*w+w]
		for j := range d {
			d[j] = T(min(max((a[j]+b[j]+rnd)>>sh, 0), maxV))
		}
	}
}

// putInterDistance writes a COMPOUND_DISTANCE prediction (7.11.3.1):
// Clip1(Round2(fwd*p0 + bck*p1, 4 + InterPostRound)) with FwdWeight and
// BckWeight from distanceWeights, as dav1d's w_avg_c.
func putInterDistance[T pixel](dst []T, dstStride int, p0, p1 []int32, w, h, fwd, bck int, r interRound, bitDepth int) {
	maxV := int32(1)<<bitDepth - 1
	sh := uint(4 + r.postRound)
	rnd := int32(1) << sh >> 1
	f, b := int32(fwd), int32(bck)
	for i := range h {
		d := dst[i*dstStride : i*dstStride+w]
		a := p0[i*w : i*w+w]
		c := p1[i*w : i*w+w]
		for j := range d {
			d[j] = T(min(max((f*a[j]+b*c[j]+rnd)>>sh, 0), maxV))
		}
	}
}

// distanceWeights is the distance weights process (7.11.3.15). rel0 and
// rel1 are get_relative_dist(OrderHints[RefFrames[candRow][candCol][i]],
// OrderHint) for i = 0, 1; it returns FwdWeight and BckWeight. dav1d
// computes the same per reference pair in dav1d_decode_frame_init.
func distanceWeights(rel0, rel1 int) (fwd, bck int) {
	d0 := mcClip3(0, 31, abs(rel1))
	d1 := mcClip3(0, 31, abs(rel0))
	order := 0
	if d0 <= d1 {
		order = 1
	}
	if d0 == 0 || d1 == 0 {
		return int(quantDistLookup[3][order]), int(quantDistLookup[3][1-order])
	}
	i := 0
	for ; i < 3; i++ {
		c0 := quantDistWeight[i][order]
		c1 := quantDistWeight[i][1-order]
		if order == 1 {
			if d0*c0 > d1*c1 {
				break
			}
		} else if d0*c0 < d1*c1 {
			break
		}
	}
	return int(quantDistLookup[i][order]), int(quantDistLookup[i][1-order])
}

func mcClip3(lo, hi, v int) int {
	return min(max(v, lo), hi)
}
