package av1

import (
	"math/rand/v2"
	"testing"
)

// The mcSpec functions are literal transcriptions of the specification's
// pseudo-code (7.11.3), on plain ints and 2D slices.

func mcSpecRound2(x, n int) int {
	if n == 0 {
		return x
	}
	return (x + (1 << (n - 1))) >> n
}

func mcSpecRound2Signed(x, n int) int {
	if x >= 0 {
		return mcSpecRound2(x, n)
	}
	return -mcSpecRound2(-x, n)
}

func mcSpecClip3(lo, hi, x int) int {
	if x < lo {
		return lo
	}
	if x > hi {
		return hi
	}
	return x
}

func mcSpecAbs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

func mcSpecFloorLog2(x int) int {
	s := 0
	for x > 1 {
		x >>= 1
		s++
	}
	return s
}

func mcSpec2D(h, w int) [][]int {
	a := make([][]int, h)
	for i := range a {
		a[i] = make([]int, w)
	}
	return a
}

func mcSpecRounding(isCompound bool, bitDepth int) (r0, r1, post int) {
	r0 = 3
	r1 = 11
	if isCompound {
		r1 = 7
	}
	if bitDepth == 12 {
		r0 = r0 + 2
	}
	if bitDepth == 12 && !isCompound {
		r1 = r1 - 2
	}
	post = 2*7 - (r0 + r1)
	return
}

func mcSpecScale(refUpscaledWidth, refFrameHeight, frameWidth, frameHeight, subX, subY, x, y int, mv [2]int) (startX, startY, stepX, stepY int) {
	xScale := ((refUpscaledWidth << 14) + (frameWidth / 2)) / frameWidth
	yScale := ((refFrameHeight << 14) + (frameHeight / 2)) / frameHeight
	halfSample := 1 << (4 - 1)
	origX := ((x << 4) + ((2 * mv[1]) >> subX) + halfSample)
	origY := ((y << 4) + ((2 * mv[0]) >> subY) + halfSample)
	baseX := (origX*xScale - (halfSample << 14))
	baseY := (origY*yScale - (halfSample << 14))
	off := ((1 << (10 - 4)) / 2)
	startX = (mcSpecRound2Signed(baseX, 14+4-10) + off)
	startY = (mcSpecRound2Signed(baseY, 14+4-10) + off)
	stepX = mcSpecRound2Signed(xScale, 14-10)
	stepY = mcSpecRound2Signed(yScale, 14-10)
	return
}

func mcSpecBlockInter(ref [][]int, lastX, lastY, x, y, xStep, yStep, w, h int, interpFilters [2]int, round0, round1 int) [][]int {
	intermediateHeight := (((h-1)*yStep + (1 << 10) - 1) >> 10) + 8
	intermediate := mcSpec2D(intermediateHeight, w)
	interpFilter := interpFilters[1]
	if w <= 4 {
		if interpFilter == FilterEightTap || interpFilter == FilterEightTapSharp {
			interpFilter = 4
		} else if interpFilter == FilterEightTapSmooth {
			interpFilter = 5
		}
	}
	for r := 0; r < intermediateHeight; r++ {
		for c := 0; c < w; c++ {
			s := 0
			p := x + xStep*c
			for t := 0; t < 8; t++ {
				s += int(subpelFilters[interpFilter][(p>>6)&15][t]) *
					ref[mcSpecClip3(0, lastY, (y>>10)+r-3)][mcSpecClip3(0, lastX, (p>>10)+t-3)]
			}
			intermediate[r][c] = mcSpecRound2(s, round0)
		}
	}
	interpFilter = interpFilters[0]
	if h <= 4 {
		if interpFilter == FilterEightTap || interpFilter == FilterEightTapSharp {
			interpFilter = 4
		} else if interpFilter == FilterEightTapSmooth {
			interpFilter = 5
		}
	}
	pred := mcSpec2D(h, w)
	for r := 0; r < h; r++ {
		for c := 0; c < w; c++ {
			s := 0
			p := (y & 1023) + yStep*r
			for t := 0; t < 8; t++ {
				s += int(subpelFilters[interpFilter][(p>>6)&15][t]) *
					intermediate[(p>>10)+t][c]
			}
			pred[r][c] = mcSpecRound2(s, round1)
		}
	}
	return pred
}

func mcSpecResolveDivisor(d int) (divShift, divFactor int) {
	n := mcSpecFloorLog2(mcSpecAbs(d))
	e := mcSpecAbs(d) - (1 << n)
	var f int
	if n > 8 {
		f = mcSpecRound2(e, n-8)
	} else {
		f = e << (8 - n)
	}
	divShift = n + 14
	if d < 0 {
		divFactor = -int(divLut[f])
	} else {
		divFactor = int(divLut[f])
	}
	return
}

func mcSpecSetupShear(warpParams [6]int) (warpValid bool, alpha, beta, gamma, delta int) {
	alpha0 := mcSpecClip3(-32768, 32767, warpParams[2]-(1<<16))
	beta0 := mcSpecClip3(-32768, 32767, warpParams[3])
	divShift, divFactor := mcSpecResolveDivisor(warpParams[2])
	v := (warpParams[4] << 16)
	gamma0 := mcSpecClip3(-32768, 32767, mcSpecRound2Signed(v*divFactor, divShift))
	w := (warpParams[3] * warpParams[4])
	delta0 := mcSpecClip3(-32768, 32767, warpParams[5]-mcSpecRound2Signed(w*divFactor, divShift)-(1<<16))
	alpha = mcSpecRound2Signed(alpha0, 6) << 6
	beta = mcSpecRound2Signed(beta0, 6) << 6
	gamma = mcSpecRound2Signed(gamma0, 6) << 6
	delta = mcSpecRound2Signed(delta0, 6) << 6
	warpValid = true
	if 4*mcSpecAbs(alpha)+7*mcSpecAbs(beta) >= (1 << 16) {
		warpValid = false
	}
	if 4*mcSpecAbs(gamma)+4*mcSpecAbs(delta) >= (1 << 16) {
		warpValid = false
	}
	return
}

func mcSpecBlockWarp(pred [][]int, ref [][]int, lastX, lastY int, warpParams [6]int, x, y, i8, j8, w, h, subX, subY, round0, round1 int) {
	srcX := (x + j8*8 + 4) << subX
	srcY := (y + i8*8 + 4) << subY
	dstX := warpParams[2]*srcX + warpParams[3]*srcY + warpParams[0]
	dstY := warpParams[4]*srcX + warpParams[5]*srcY + warpParams[1]
	_, alpha, beta, gamma, delta := mcSpecSetupShear(warpParams)
	x4 := dstX >> subX
	y4 := dstY >> subY
	ix4 := x4 >> 16
	sx4 := x4 & ((1 << 16) - 1)
	iy4 := y4 >> 16
	sy4 := y4 & ((1 << 16) - 1)
	var intermediate [15][8]int
	for i1 := -7; i1 < 8; i1++ {
		for i2 := -4; i2 < 4; i2++ {
			sx := sx4 + alpha*i2 + beta*i1
			offs := mcSpecRound2(sx, 10) + 64
			s := 0
			for i3 := 0; i3 < 8; i3++ {
				s += int(warpedFilters[offs][i3]) *
					ref[mcSpecClip3(0, lastY, iy4+i1)][mcSpecClip3(0, lastX, ix4+i2-3+i3)]
			}
			intermediate[(i1 + 7)][(i2 + 4)] = mcSpecRound2(s, round0)
		}
	}
	for i1 := -4; i1 < min(4, h-i8*8-4); i1++ {
		for i2 := -4; i2 < min(4, w-j8*8-4); i2++ {
			sy := sy4 + gamma*i2 + delta*i1
			offs := mcSpecRound2(sy, 10) + 64
			s := 0
			for i3 := 0; i3 < 8; i3++ {
				s += int(warpedFilters[offs][i3]) * intermediate[(i1 + i3 + 4)][(i2+4)]
			}
			pred[i8*8+i1+4][j8*8+i2+4] = mcSpecRound2(s, round1)
		}
	}
}

func mcSpecLsProduct(a, b int) int {
	return ((a * b) >> 2) + (a + b)
}

func mcSpecWarpEstimation(candList [][4]int, miRow, miCol, miSize int, mv [2]int) (localWarpParams [6]int, localValid bool) {
	var A [2][2]int
	var Bx, By [2]int
	w4 := int(num4x4BlocksWide[miSize])
	h4 := int(num4x4BlocksHigh[miSize])
	midY := miRow*4 + h4*2 - 1
	midX := miCol*4 + w4*2 - 1
	suy := midY * 8
	sux := midX * 8
	duy := suy + mv[0]
	dux := sux + mv[1]
	for i := 0; i < len(candList); i++ {
		sy := candList[i][0] - suy
		sx := candList[i][1] - sux
		dy := candList[i][2] - duy
		dx := candList[i][3] - dux
		if mcSpecAbs(sx-dx) < 256 && mcSpecAbs(sy-dy) < 256 {
			A[0][0] += mcSpecLsProduct(sx, sx) + 8
			A[0][1] += mcSpecLsProduct(sx, sy) + 4
			A[1][1] += mcSpecLsProduct(sy, sy) + 8
			Bx[0] += mcSpecLsProduct(sx, dx) + 8
			Bx[1] += mcSpecLsProduct(sy, dx) + 4
			By[0] += mcSpecLsProduct(sx, dy) + 4
			By[1] += mcSpecLsProduct(sy, dy) + 8
		}
	}
	det := A[0][0]*A[1][1] - A[0][1]*A[0][1]
	if det == 0 {
		return localWarpParams, false
	}
	divShift, divFactor := mcSpecResolveDivisor(det)
	divShift -= 16
	if divShift < 0 {
		divFactor = divFactor << (-divShift)
		divShift = 0
	}
	nondiag := func(v int) int {
		return mcSpecClip3(-(1<<13)+1, (1<<13)-1, mcSpecRound2Signed(v*divFactor, divShift))
	}
	diag := func(v int) int {
		return mcSpecClip3((1<<16)-(1<<13)+1, (1<<16)+(1<<13)-1, mcSpecRound2Signed(v*divFactor, divShift))
	}
	localWarpParams[2] = diag(A[1][1]*Bx[0] - A[0][1]*Bx[1])
	localWarpParams[3] = nondiag(-A[0][1]*Bx[0] + A[0][0]*Bx[1])
	localWarpParams[4] = nondiag(A[1][1]*By[0] - A[0][1]*By[1])
	localWarpParams[5] = diag(-A[0][1]*By[0] + A[0][0]*By[1])
	mvx := mv[1]
	mvy := mv[0]
	vx := mvx*(1<<(16-3)) - (midX*(localWarpParams[2]-(1<<16)) + midY*localWarpParams[3])
	vy := mvy*(1<<(16-3)) - (midX*localWarpParams[4] + midY*(localWarpParams[5]-(1<<16)))
	localWarpParams[0] = mcSpecClip3(-(1 << 23), (1<<23)-1, vx)
	localWarpParams[1] = mcSpecClip3(-(1 << 23), (1<<23)-1, vy)
	return localWarpParams, true
}

func mcSpecObmcMask(length int) []int {
	var m []uint8
	switch length {
	case 2:
		m = obmcMask2[:]
	case 4:
		m = obmcMask4[:]
	case 8:
		m = obmcMask8[:]
	case 16:
		m = obmcMask16[:]
	default:
		m = obmcMask32[:]
	}
	out := make([]int, len(m))
	for i, v := range m {
		out[i] = int(v)
	}
	return out
}

// mcSpecOverlap is steps 7 and 8 of predict_overlap and the overlap
// blending process; curr is CurrFrame[plane].
func mcSpecOverlap(curr [][]int, predX, predY, predW, predH, pass int, obmcPred [][]int, mask []int, bitDepth int) {
	for i := 0; i < predH; i++ {
		for j := 0; j < predW; j++ {
			obmcPred[i][j] = mcSpecClip3(0, (1<<bitDepth)-1, obmcPred[i][j])
		}
	}
	for i := 0; i < predH; i++ {
		for j := 0; j < predW; j++ {
			var m int
			if pass == 0 {
				m = mask[i]
			} else {
				m = mask[j]
			}
			curr[predY+i][predX+j] = mcSpecRound2(m*curr[predY+i][predX+j]+(64-m)*obmcPred[i][j], 6)
		}
	}
}

func mcSpecWedgeMasks() map[[3]int][][]int {
	const size = 64
	var MasterMask [6][size][size]int
	w := size
	h := size
	for j := 0; j < w; j++ {
		shift := size / 4
		for i := 0; i < h; i += 2 {
			MasterMask[wedgeOblique63][i][j] = int(wedgeMasterObliqueEven[mcSpecClip3(0, size-1, j-shift)])
			shift -= 1
			MasterMask[wedgeOblique63][i+1][j] = int(wedgeMasterObliqueOdd[mcSpecClip3(0, size-1, j-shift)])
			MasterMask[wedgeVertical][i][j] = int(wedgeMasterVertical[j])
			MasterMask[wedgeVertical][i+1][j] = int(wedgeMasterVertical[j])
		}
	}
	for i := 0; i < h; i++ {
		for j := 0; j < w; j++ {
			msk := MasterMask[wedgeOblique63][i][j]
			MasterMask[wedgeOblique27][j][i] = msk
			MasterMask[wedgeOblique117][i][w-1-j] = 64 - msk
			MasterMask[wedgeOblique153][w-1-j][i] = 64 - msk
			MasterMask[wedgeHorizontal][j][i] = MasterMask[wedgeVertical][i][j]
		}
	}
	blockShape := func(bsize int) int {
		w4 := num4x4BlocksWide[bsize]
		h4 := num4x4BlocksHigh[bsize]
		if h4 > w4 {
			return 0
		} else if h4 < w4 {
			return 1
		}
		return 2
	}
	out := map[[3]int][][]int{}
	for bsize := block8x8; bsize < blockSizes; bsize++ {
		if wedgeBits[bsize] > 0 {
			w = 4 * int(num4x4BlocksWide[bsize])
			h = 4 * int(num4x4BlocksHigh[bsize])
			for wedge := 0; wedge < 16; wedge++ {
				cb := wedgeCodebook[blockShape(bsize)][wedge]
				dir := int(cb[0])
				xoff := size/2 - ((int(cb[1]) * w) >> 3)
				yoff := size/2 - ((int(cb[2]) * h) >> 3)
				sum := 0
				for i := 0; i < w; i++ {
					sum += MasterMask[dir][yoff][xoff+i]
				}
				for i := 1; i < h; i++ {
					sum += MasterMask[dir][yoff+i][xoff]
				}
				avg := (sum + (w+h-1)/2) / (w + h - 1)
				flipSign := 0
				if avg < 32 {
					flipSign = 1
				}
				a := mcSpec2D(h, w)
				b := mcSpec2D(h, w)
				for i := 0; i < h; i++ {
					for j := 0; j < w; j++ {
						a[i][j] = MasterMask[dir][yoff+i][xoff+j]
						b[i][j] = 64 - MasterMask[dir][yoff+i][xoff+j]
					}
				}
				out[[3]int{bsize, flipSign, wedge}] = a
				out[[3]int{bsize, 1 - flipSign, wedge}] = b
			}
		}
	}
	return out
}

func mcSpecDiffWeight(preds [2][][]int, w, h int, maskType bool, bitDepth, interPostRound int) [][]int {
	Mask := mcSpec2D(h, w)
	for i := 0; i < h; i++ {
		for j := 0; j < w; j++ {
			diff := mcSpecAbs(preds[0][i][j] - preds[1][i][j])
			diff = mcSpecRound2(diff, (bitDepth-8)+interPostRound)
			m := mcSpecClip3(0, 64, 38+diff/16)
			if maskType {
				Mask[i][j] = 64 - m
			} else {
				Mask[i][j] = m
			}
		}
	}
	return Mask
}

func mcSpecIntraVariant(mode, w, h int) [][]int {
	Mask := mcSpec2D(h, w)
	sizeScale := 128 / max(h, w)
	for i := 0; i < h; i++ {
		for j := 0; j < w; j++ {
			if mode == iiVPred {
				Mask[i][j] = int(iiWeights1d[i*sizeScale])
			} else if mode == iiHPred {
				Mask[i][j] = int(iiWeights1d[j*sizeScale])
			} else if mode == iiSmoothPred {
				Mask[i][j] = int(iiWeights1d[min(i, j)*sizeScale])
			} else {
				Mask[i][j] = 32
			}
		}
	}
	return Mask
}

// mcSpecMaskBlend is the mask blend process; curr is CurrFrame[plane]
// with the block at (0, 0).
func mcSpecMaskBlend(curr [][]int, preds [2][][]int, Mask [][]int, w, h, subX, subY int, interintra, wedgeInterintra bool, bitDepth, interPostRound int) {
	clip1 := func(v int) int { return mcSpecClip3(0, (1<<bitDepth)-1, v) }
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var m int
			if (subX == 0 && subY == 0) || (interintra && !wedgeInterintra) {
				m = Mask[y][x]
			} else if subX != 0 && subY == 0 {
				m = mcSpecRound2(Mask[y][2*x]+Mask[y][2*x+1], 1)
			} else {
				m = mcSpecRound2(Mask[2*y][2*x]+Mask[2*y][2*x+1]+
					Mask[2*y+1][2*x]+Mask[2*y+1][2*x+1], 2)
			}
			if interintra {
				pred0 := clip1(mcSpecRound2(preds[0][y][x], interPostRound))
				pred1 := curr[y][x]
				curr[y][x] = mcSpecRound2(m*pred1+(64-m)*pred0, 6)
			} else {
				pred0 := preds[0][y][x]
				pred1 := preds[1][y][x]
				curr[y][x] = clip1(mcSpecRound2(m*pred0+(64-m)*pred1, 6+interPostRound))
			}
		}
	}
}

func mcSpecDistanceWeights(rel [2]int) (FwdWeight, BckWeight int) {
	var dist [2]int
	for refList := 0; refList < 2; refList++ {
		dist[refList] = mcSpecClip3(0, 31, mcSpecAbs(rel[refList]))
	}
	d0 := dist[1]
	d1 := dist[0]
	order := 0
	if d0 <= d1 {
		order = 1
	}
	if d0 == 0 || d1 == 0 {
		FwdWeight = int(quantDistLookup[3][order])
		BckWeight = int(quantDistLookup[3][1-order])
	} else {
		i := 0
		for ; i < 3; i++ {
			c0 := quantDistWeight[i][order]
			c1 := quantDistWeight[i][1-order]
			if order != 0 {
				if d0*c0 > d1*c1 {
					break
				}
			} else {
				if d0*c0 < d1*c1 {
					break
				}
			}
		}
		FwdWeight = int(quantDistLookup[i][order])
		BckWeight = int(quantDistLookup[i][1-order])
	}
	return
}

// Helpers shared by the tests.

type mcTestPlane[T pixel] struct {
	ref  refPlane[T]
	grid [][]int
}

func newMcTestPlane[T pixel](rng *rand.Rand, w, h, bitDepth int) *mcTestPlane[T] {
	stride := w + rng.IntN(17)
	p := &mcTestPlane[T]{ref: refPlane[T]{pix: make([]T, stride*h), stride: stride, lastX: w - 1, lastY: h - 1}}
	p.grid = mcSpec2D(h, w)
	smooth := rng.IntN(2) == 0
	for i := range h {
		for j := range w {
			var v int
			if smooth {
				v = ((i*7 + j*13) * (1 << (bitDepth - 8))) % (1 << bitDepth)
				v = mcSpecClip3(0, (1<<bitDepth)-1, v+rng.IntN(9)-4)
			} else {
				v = rng.IntN(1 << bitDepth)
			}
			p.ref.pix[i*stride+j] = T(v)
			p.grid[i][j] = v
		}
	}
	return p
}

func mcCompare(t *testing.T, what string, got []int32, want [][]int, w, h int) bool {
	t.Helper()
	for i := range h {
		for j := range w {
			if int(got[i*w+j]) != want[i][j] {
				t.Errorf("%s: [%d][%d] = %d, want %d", what, i, j, got[i*w+j], want[i][j])
				return false
			}
		}
	}
	return true
}

func mcComparePix[T pixel](t *testing.T, what string, got []T, stride int, want [][]int, w, h int) bool {
	t.Helper()
	for i := range h {
		for j := range w {
			if int(got[i*stride+j]) != want[i][j] {
				t.Errorf("%s: [%d][%d] = %d, want %d", what, i, j, got[i*stride+j], want[i][j])
				return false
			}
		}
	}
	return true
}

var mcSizes = []int{2, 4, 8, 16, 32, 64, 128}

func TestInterRoundingVariables(t *testing.T) {
	for _, bd := range []int{8, 10, 12} {
		for _, c := range []bool{false, true} {
			r := newInterRound(c, bd)
			r0, r1, post := mcSpecRounding(c, bd)
			if r.round0 != r0 || r.round1 != r1 || r.postRound != post {
				t.Errorf("bd %d compound %v: %+v, want %d %d %d", bd, c, r, r0, r1, post)
			}
		}
	}
}

func TestInterMvScaling(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 1))
	for range 200000 {
		fw, fh := 1+rng.IntN(4096), 1+rng.IntN(2304)
		var rw, rh int
		if rng.IntN(3) == 0 {
			rw, rh = fw, fh
		} else {
			rw = mcSpecClip3(1, 2*fw, (fw+15)/16+rng.IntN(2*fw))
			rh = mcSpecClip3(1, 2*fh, (fh+15)/16+rng.IntN(2*fh))
			if 16*rw < fw || 16*rh < fh {
				continue
			}
		}
		subX, subY := rng.IntN(2), rng.IntN(2)
		x, y := rng.IntN(fw+64)>>subX, rng.IntN(fh+64)>>subY
		mv := [2]int{rng.IntN(1<<15) - 1<<14, rng.IntN(1<<15) - 1<<14}
		s := newMvScale(rw, rh, fw, fh)
		sx, sy := s.start(x, y, subX, subY, mv[0], mv[1])
		wx, wy, wsx, wsy := mcSpecScale(rw, rh, fw, fh, subX, subY, x, y, mv)
		if sx != wx || sy != wy || s.stepX != wsx || s.stepY != wsy {
			t.Fatalf("ref %dx%d frame %dx%d sub %d,%d pos %d,%d mv %v: %d %d %d %d, want %d %d %d %d",
				rw, rh, fw, fh, subX, subY, x, y, mv, sx, sy, s.stepX, s.stepY, wx, wy, wsx, wsy)
		}
	}
}

func testBlockInter[T pixel](t *testing.T, bitDepth int) {
	rng := rand.New(rand.NewPCG(2, uint64(bitDepth)))
	s := new(interScratch)
	pred := make([]int32, 128*128)
	for iter := range 2400 {
		p := newMcTestPlane[T](rng, 1+rng.IntN(200), 1+rng.IntN(200), bitDepth)
		w, h := mcSizes[rng.IntN(len(mcSizes))], mcSizes[rng.IntN(len(mcSizes))]
		stepX, stepY := 1024, 1024
		if iter&16 != 0 {
			stepX, stepY = 64+rng.IntN(2048-64+1), 64+rng.IntN(2048-64+1)
			if rng.IntN(4) == 0 {
				stepX, stepY = 2048, 2048
			}
		}
		lx, ly := p.ref.lastX+1, p.ref.lastY+1
		startX := rng.IntN((lx+2*w+40)<<10) - (w+20)<<10
		startY := rng.IntN((ly+2*h+40)<<10) - (h+20)<<10
		comp := rng.IntN(2) == 0
		r := newInterRound(comp, bitDepth)
		fx, fy := iter&3, iter>>2&3
		blockInterPrediction(s, pred, &p.ref, startX, startY, stepX, stepY, w, h, fx, fy, r)
		want := mcSpecBlockInter(p.grid, p.ref.lastX, p.ref.lastY, startX, startY, stepX, stepY, w, h, [2]int{fy, fx}, r.round0, r.round1)
		if !mcCompare(t, "block inter", pred, want, w, h) {
			t.Fatalf("bd %d %dx%d start %d,%d step %d,%d filters %d,%d compound %v", bitDepth, w, h, startX, startY, stepX, stepY, fx, fy, comp)
		}
	}
}

func TestInterBlockPrediction(t *testing.T) {
	testBlockInter[uint8](t, 8)
	testBlockInter[uint16](t, 10)
	testBlockInter[uint16](t, 12)
}

// TestInterScaledChain runs motion vector scaling into block prediction
// for scaled references, as 7.11.3.1 chains them.
func TestInterScaledChain(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 3))
	s := new(interScratch)
	pred := make([]int32, 128*128)
	for range 300 {
		fw, fh := 16+rng.IntN(300), 16+rng.IntN(300)
		rw := mcSpecClip3((fw+15)/16, 2*fw, fw/2+rng.IntN(2*fw))
		rh := mcSpecClip3((fh+15)/16, 2*fh, fh/2+rng.IntN(2*fh))
		subX, subY := rng.IntN(2), rng.IntN(2)
		subY &= subX
		p := newMcTestPlane[uint16](rng, (rw+subX)>>subX, (rh+subY)>>subY, 10)
		w, h := mcSizes[rng.IntN(len(mcSizes))], mcSizes[rng.IntN(len(mcSizes))]
		x, y := rng.IntN(fw)>>subX, rng.IntN(fh)>>subY
		mv := [2]int{rng.IntN(2048) - 1024, rng.IntN(2048) - 1024}
		sc := newMvScale(rw, rh, fw, fh)
		sx, sy := sc.start(x, y, subX, subY, mv[0], mv[1])
		r := newInterRound(false, 10)
		f := [2]int{rng.IntN(4), rng.IntN(4)}
		blockInterPrediction(s, pred, &p.ref, sx, sy, sc.stepX, sc.stepY, w, h, f[1], f[0], r)
		wx, wy, wsx, wsy := mcSpecScale(rw, rh, fw, fh, subX, subY, x, y, mv)
		want := mcSpecBlockInter(p.grid, p.ref.lastX, p.ref.lastY, wx, wy, wsx, wsy, w, h, f, r.round0, r.round1)
		if !mcCompare(t, "scaled chain", pred, want, w, h) {
			t.Fatalf("frame %dx%d ref %dx%d", fw, fh, rw, rh)
		}
	}
}

// TestInterIntegerCopy checks a zero motion vector between same-sized
// frames copies the reference, single and compound.
func TestInterIntegerCopy(t *testing.T) {
	rng := rand.New(rand.NewPCG(4, 4))
	for _, bd := range []int{8, 10, 12} {
		p := newMcTestPlane[uint16](rng, 100, 80, bd)
		sc := newMvScale(100, 80, 100, 80)
		if sc.stepX != 1024 || sc.stepY != 1024 {
			t.Fatalf("steps %d %d", sc.stepX, sc.stepY)
		}
		x, y, w, h := 30, 20, 16, 8
		sx, sy := sc.start(x, y, 0, 0, 0, 0)
		if sx != x<<10+32 || sy != y<<10+32 {
			t.Fatalf("start %d %d", sx, sy)
		}
		var s interScratch
		pred := make([]int32, w*h)
		pred1 := make([]int32, w*h)
		dst := make([]uint16, w*h)
		for _, f := range []int{FilterEightTap, FilterEightTapSmooth, FilterEightTapSharp, FilterBilinear} {
			blockInterPrediction(&s, pred, &p.ref, sx, sy, 1024, 1024, w, h, f, f, newInterRound(false, bd))
			putInterPred(dst, w, pred, w, h, bd)
			for i := range h {
				for j := range w {
					if int(pred[i*w+j]) != p.grid[y+i][x+j] || int(dst[i*w+j]) != p.grid[y+i][x+j] {
						t.Fatalf("bd %d filter %d: [%d][%d] = %d/%d, want %d", bd, f, i, j, pred[i*w+j], dst[i*w+j], p.grid[y+i][x+j])
					}
				}
			}
			rc := newInterRound(true, bd)
			blockInterPrediction(&s, pred, &p.ref, sx, sy, 1024, 1024, w, h, f, f, rc)
			copy(pred1, pred)
			putInterAvg(dst, w, pred, pred1, w, h, rc, bd)
			sub := make([][]int, h)
			for i := range sub {
				sub[i] = p.grid[y+i][x:]
			}
			if !mcComparePix(t, "compound copy", dst, w, sub, w, h) {
				t.Fatalf("bd %d filter %d", bd, f)
			}
		}
	}
}

func mcRandomWarp(rng *rand.Rand, lastX, lastY int) (warpModel, [6]int) {
	for {
		var p [6]int32
		p[2] = int32(1<<16 + rng.IntN(1<<14) - 1<<13)
		p[3] = int32(rng.IntN(1<<14) - 1<<13)
		p[4] = int32(rng.IntN(1<<14) - 1<<13)
		p[5] = int32(1<<16 + rng.IntN(1<<14) - 1<<13)
		if rng.IntN(4) == 0 {
			p[2] = int32(1<<16 + rng.IntN(1<<11) - 1<<10)
			p[3] = int32(rng.IntN(1<<11) - 1<<10)
			p[4] = int32(rng.IntN(1<<11) - 1<<10)
			p[5] = int32(1<<16 + rng.IntN(1<<11) - 1<<10)
		}
		p[0] = int32(rng.IntN((lastX+80)<<16) - 40<<16 - int(p[2]-1<<16)*lastX/2)
		p[1] = int32(rng.IntN((lastY+80)<<16) - 40<<16 - int(p[5]-1<<16)*lastY/2)
		if rng.IntN(8) == 0 {
			p[0] = int32(rng.IntN(1<<24) - 1<<23)
			p[1] = int32(rng.IntN(1<<24) - 1<<23)
		}
		m, valid := newWarpModel(&p)
		sv, a, b, g, d := mcSpecSetupShear([6]int{int(p[0]), int(p[1]), int(p[2]), int(p[3]), int(p[4]), int(p[5])})
		if sv != valid || (valid && (a != m.alpha || b != m.beta || g != m.gamma || d != m.delta)) {
			panic("Shear disagrees with the specification's setup shear process")
		}
		if valid {
			return m, [6]int{int(p[0]), int(p[1]), int(p[2]), int(p[3]), int(p[4]), int(p[5])}
		}
	}
}

func testBlockWarp[T pixel](t *testing.T, bitDepth int) {
	rng := rand.New(rand.NewPCG(5, uint64(bitDepth)))
	pred := make([]int32, 128*128)
	warpSizes := []int{8, 16, 32, 64, 128}
	for range 1000 {
		subX := rng.IntN(2)
		subY := rng.IntN(2) & subX
		p := newMcTestPlane[T](rng, 8+rng.IntN(200), 8+rng.IntN(200), bitDepth)
		m, wp := mcRandomWarp(rng, p.ref.lastX<<subX, p.ref.lastY<<subY)
		w, h := warpSizes[rng.IntN(5)], warpSizes[rng.IntN(5)]
		x, y := rng.IntN(p.ref.lastX+1), rng.IntN(p.ref.lastY+1)
		r := newInterRound(rng.IntN(2) == 0, bitDepth)
		warpPredict(pred, w, h, &p.ref, &m, x, y, subX, subY, r)
		want := mcSpec2D(h, w)
		for i8 := 0; i8 <= (h-1)>>3; i8++ {
			for j8 := 0; j8 <= (w-1)>>3; j8++ {
				mcSpecBlockWarp(want, p.grid, p.ref.lastX, p.ref.lastY, wp, x, y, i8, j8, w, h, subX, subY, r.round0, r.round1)
			}
		}
		if !mcCompare(t, "warp", pred, want, w, h) {
			t.Fatalf("bd %d %dx%d at %d,%d sub %d,%d params %v", bitDepth, w, h, x, y, subX, subY, wp)
		}
	}
}

func TestInterBlockWarp(t *testing.T) {
	testBlockWarp[uint8](t, 8)
	testBlockWarp[uint16](t, 10)
	testBlockWarp[uint16](t, 12)
}

// TestInterIdentityWarp checks the identity model reproduces a plane that
// is linear in x and y away from the edges: the warp filter at phase 0 is
// {0, 0, 0, 127, 1, 0, 0, 0}, which rounding absorbs there.
func TestInterIdentityWarp(t *testing.T) {
	p := &refPlane[uint8]{pix: make([]uint8, 64*64), stride: 64, lastX: 63, lastY: 63}
	for i := range 64 {
		for j := range 64 {
			p.pix[i*64+j] = uint8(2*i + j)
		}
	}
	id := [6]int32{0, 0, 1 << 16, 0, 0, 1 << 16}
	m, valid := newWarpModel(&id)
	if !valid || m.alpha != 0 || m.beta != 0 || m.gamma != 0 || m.delta != 0 {
		t.Fatalf("identity shear %+v %v", m, valid)
	}
	pred := make([]int32, 16*16)
	warpPredict(pred, 16, 16, p, &m, 20, 24, 0, 0, newInterRound(false, 8))
	for i := range 16 {
		for j := range 16 {
			if want := int32(2*(24+i) + 20 + j); pred[i*16+j] != want {
				t.Fatalf("[%d][%d] = %d, want %d", i, j, pred[i*16+j], want)
			}
		}
	}
}

func TestInterWarpEstimation(t *testing.T) {
	rng := rand.New(rand.NewPCG(6, 6))
	cands := make([][4]int, 8)
	valid := 0
	for range 300000 {
		bs := rng.IntN(blockSizes)
		miRow, miCol := rng.IntN(600), rng.IntN(1100)
		mv := [2]int{rng.IntN(4096) - 2048, rng.IntN(4096) - 2048}
		if rng.IntN(8) == 0 {
			mv = [2]int{rng.IntN(1<<15) - 1<<14, rng.IntN(1<<15) - 1<<14}
		}
		w4, h4 := int(num4x4BlocksWide[bs]), int(num4x4BlocksHigh[bs])
		suy := (miRow*4 + h4*2 - 1) * 8
		sux := (miCol*4 + w4*2 - 1) * 8
		n := 1 + rng.IntN(8)
		spread := 8 << rng.IntN(8)
		jitter := 1 << rng.IntN(10)
		for i := range n {
			sy := suy + rng.IntN(2*spread+1) - spread
			sx := sux + rng.IntN(2*spread+1) - spread
			cands[i] = [4]int{sy, sx, sy + mv[0] + rng.IntN(2*jitter+1) - jitter, sx + mv[1] + rng.IntN(2*jitter+1) - jitter}
		}
		got, ok := warpEstimation(cands[:n], miRow, miCol, bs, mv[0], mv[1])
		want, wok := mcSpecWarpEstimation(cands[:n], miRow, miCol, bs, mv)
		if ok != wok {
			t.Fatalf("valid %v, want %v (cands %v)", ok, wok, cands[:n])
		}
		if !ok {
			continue
		}
		valid++
		for i := range 6 {
			if int(got[i]) != want[i] {
				t.Fatalf("bs %d at %d,%d mv %v cands %v: %v, want %v", bs, miRow, miCol, mv, cands[:n], got, want)
			}
		}
	}
	if valid < 100000 {
		t.Errorf("only %d valid estimations", valid)
	}
}

func testOverlap[T pixel](t *testing.T, bitDepth int) {
	rng := rand.New(rand.NewPCG(7, uint64(bitDepth)))
	const stride = 140
	dst := make([]T, stride*130)
	obmc := make([]int32, 128*128)
	lens := []int{2, 4, 8, 16, 32}
	for range 1200 {
		above := rng.IntN(2) == 0
		var pw, ph int
		if above {
			pw, ph = mcSizes[rng.IntN(len(mcSizes))], lens[rng.IntN(len(lens))]
		} else {
			pw, ph = lens[rng.IntN(len(lens))], mcSizes[rng.IntN(len(mcSizes))]
		}
		px, py := rng.IntN(stride-pw+1), rng.IntN(130-ph+1)
		curr := mcSpec2D(130, stride)
		for i := range 130 {
			for j := range stride {
				v := rng.IntN(1 << bitDepth)
				dst[i*stride+j] = T(v)
				curr[i][j] = v
			}
		}
		op := mcSpec2D(ph, pw)
		for i := range ph {
			for j := range pw {
				v := rng.IntN(3<<bitDepth) - 1<<bitDepth
				obmc[i*pw+j] = int32(v)
				op[i][j] = v
			}
		}
		pass, length := 1, pw
		if above {
			pass, length = 0, ph
		}
		overlapBlend(dst[py*stride+px:], stride, obmc, pw, ph, above, bitDepth)
		mcSpecOverlap(curr, px, py, pw, ph, pass, op, mcSpecObmcMask(length), bitDepth)
		if !mcComparePix(t, "overlap", dst, stride, curr, stride, 130) {
			t.Fatalf("bd %d %dx%d above %v", bitDepth, pw, ph, above)
		}
	}
}

func TestInterOverlapBlend(t *testing.T) {
	testOverlap[uint8](t, 8)
	testOverlap[uint16](t, 10)
	testOverlap[uint16](t, 12)
}

func TestInterWedgeMasks(t *testing.T) {
	want := mcSpecWedgeMasks()
	n := 0
	for bs := range blockSizes {
		w, h := 4*int(num4x4BlocksWide[bs]), 4*int(num4x4BlocksHigh[bs])
		for sign := range 2 {
			for wedge := range 16 {
				got := wedgeMasks[bs][sign][wedge]
				m, ok := want[[3]int{bs, sign, wedge}]
				if !ok {
					if got != nil {
						t.Errorf("bsize %d has a mask", bs)
					}
					continue
				}
				n++
				if len(got) != w*h {
					t.Fatalf("bsize %d mask size %d", bs, len(got))
				}
				for i := range h {
					for j := range w {
						if int(got[i*w+j]) != m[i][j] {
							t.Fatalf("bsize %d sign %d wedge %d [%d][%d] = %d, want %d", bs, sign, wedge, i, j, got[i*w+j], m[i][j])
						}
					}
				}
			}
		}
	}
	if n != 9*2*16 {
		t.Errorf("%d masks, want %d", n, 9*2*16)
	}
}

func mcRandomPreds(rng *rand.Rand, w, h, bitDepth int, r interRound) ([]int32, []int32, [2][][]int) {
	p0, p1 := make([]int32, w*h), make([]int32, w*h)
	g := [2][][]int{mcSpec2D(h, w), mcSpec2D(h, w)}
	scale := 1 << r.postRound
	lo, span := -(1<<bitDepth)*scale/4, (1<<bitDepth)*scale*3/2
	close := rng.IntN(2) == 0
	for i := range h {
		for j := range w {
			a := lo + rng.IntN(span)
			b := lo + rng.IntN(span)
			if close {
				b = a + rng.IntN(64*scale+1) - 32*scale
			}
			p0[i*w+j], p1[i*w+j] = int32(a), int32(b)
			g[0][i][j], g[1][i][j] = a, b
		}
	}
	return p0, p1, g
}

func testCompoundBlends[T pixel](t *testing.T, bitDepth int) {
	rng := rand.New(rand.NewPCG(8, uint64(bitDepth)))
	compSizes := []int{8, 16, 32, 64, 128}
	mask := make([]uint8, 128*128)
	for range 400 {
		lw, lh := compSizes[rng.IntN(5)], compSizes[rng.IntN(5)]
		r := newInterRound(true, bitDepth)
		lp0, lp1, lg := mcRandomPreds(rng, lw, lh, bitDepth, r)
		maskType := rng.IntN(2) == 0
		diffWeightMask(mask, lp0, lp1, lw, lh, maskType, r, bitDepth)
		wantMask := mcSpecDiffWeight(lg, lw, lh, maskType, bitDepth, r.postRound)
		for i := range lh {
			for j := range lw {
				if int(mask[i*lw+j]) != wantMask[i][j] {
					t.Fatalf("diff weight bd %d %dx%d [%d][%d] = %d, want %d", bitDepth, lw, lh, i, j, mask[i*lw+j], wantMask[i][j])
				}
			}
		}
		var maskSrc [][]int
		var maskBuf []uint8
		switch rng.IntN(3) {
		case 0:
			maskSrc, maskBuf = wantMask, mask[:lw*lh]
		case 1:
			bs := []int{block8x8, block8x16, block16x8, block16x16, block16x32, block32x16, block32x32, block8x32, block32x8}[rng.IntN(9)]
			lw, lh = 4*int(num4x4BlocksWide[bs]), 4*int(num4x4BlocksHigh[bs])
			maskBuf = wedgeMasks[bs][rng.IntN(2)][rng.IntN(16)]
		default:
			maskBuf = make([]uint8, lw*lh)
			for i := range maskBuf {
				maskBuf[i] = uint8(rng.IntN(65))
			}
		}
		if maskSrc == nil {
			maskSrc = mcSpec2D(lh, lw)
			for i := range lh {
				for j := range lw {
					maskSrc[i][j] = int(maskBuf[i*lw+j])
				}
			}
		}
		for _, sub := range [][2]int{{0, 0}, {1, 0}, {1, 1}} {
			w, h := lw>>sub[0], lh>>sub[1]
			p0, p1, g := mcRandomPreds(rng, w, h, bitDepth, r)
			dst := make([]T, (w+3)*h)
			curr := mcSpec2D(h, w)
			maskBlend(dst, w+3, p0, p1, maskBuf, lw, w, h, sub[0], sub[1], r, bitDepth)
			mcSpecMaskBlend(curr, g, maskSrc, w, h, sub[0], sub[1], false, false, bitDepth, r.postRound)
			if !mcComparePix(t, "mask blend", dst, w+3, curr, w, h) {
				t.Fatalf("bd %d %dx%d sub %v", bitDepth, w, h, sub)
			}
			fwd, bck := distanceWeights(rng.IntN(64)-32, rng.IntN(64)-32)
			putInterDistance(dst, w+3, p0, p1, w, h, fwd, bck, r, bitDepth)
			avg := make([]T, w*h)
			putInterAvg(avg, w, p0, p1, w, h, r, bitDepth)
			for i := range h {
				for j := range w {
					d := mcSpecClip3(0, (1<<bitDepth)-1, mcSpecRound2(fwd*g[0][i][j]+bck*g[1][i][j], 4+r.postRound))
					a := mcSpecClip3(0, (1<<bitDepth)-1, mcSpecRound2(g[0][i][j]+g[1][i][j], 1+r.postRound))
					if int(dst[i*(w+3)+j]) != d {
						t.Fatalf("distance bd %d [%d][%d] = %d, want %d", bitDepth, i, j, dst[i*(w+3)+j], d)
					}
					if int(avg[i*w+j]) != a {
						t.Fatalf("average bd %d [%d][%d] = %d, want %d", bitDepth, i, j, avg[i*w+j], a)
					}
				}
			}
		}
	}
}

func TestInterCompoundBlends(t *testing.T) {
	testCompoundBlends[uint8](t, 8)
	testCompoundBlends[uint16](t, 10)
	testCompoundBlends[uint16](t, 12)
}

func testInterIntra[T pixel](t *testing.T, bitDepth int) {
	rng := rand.New(rand.NewPCG(9, uint64(bitDepth)))
	iiSizes := []int{block8x8, block8x16, block16x8, block16x16, block16x32, block32x16, block32x32, block8x32, block32x8}
	mask := make([]uint8, 32*32)
	for range 600 {
		bs := iiSizes[rng.IntN(len(iiSizes))]
		lw, lh := 4*int(num4x4BlocksWide[bs]), 4*int(num4x4BlocksHigh[bs])
		r := newInterRound(false, bitDepth)
		for _, sub := range [][2]int{{0, 0}, {1, 0}, {1, 1}} {
			w, h := lw>>sub[0], lh>>sub[1]
			p0, _, g := mcRandomPreds(rng, w, h, bitDepth, r)
			dst := make([]T, w*h)
			curr := mcSpec2D(h, w)
			for i := range h {
				for j := range w {
					v := rng.IntN(1 << bitDepth)
					dst[i*w+j] = T(v)
					curr[i][j] = v
				}
			}
			wedge := wedgeBits[bs] > 0 && rng.IntN(2) == 0
			var want [][]int
			if wedge {
				m := wedgeMasks[bs][0][rng.IntN(16)]
				want = mcSpec2D(lh, lw)
				for i := range lh {
					for j := range lw {
						want[i][j] = int(m[i*lw+j])
					}
				}
				maskBlendInterIntra(dst, w, p0, m, lw, w, h, sub[0], sub[1], r, bitDepth)
			} else {
				mode := rng.IntN(4)
				interIntraMask(mask, mode, w, h)
				want = mcSpecIntraVariant(mode, w, h)
				for i := range h {
					for j := range w {
						if int(mask[i*w+j]) != want[i][j] {
							t.Fatalf("intra variant mode %d %dx%d [%d][%d] = %d, want %d", mode, w, h, i, j, mask[i*w+j], want[i][j])
						}
					}
				}
				maskBlendInterIntra(dst, w, p0, mask, w, w, h, 0, 0, r, bitDepth)
			}
			mcSpecMaskBlend(curr, g, want, w, h, sub[0], sub[1], true, wedge, bitDepth, r.postRound)
			if !mcComparePix(t, "interintra blend", dst, w, curr, w, h) {
				t.Fatalf("bd %d bsize %d sub %v wedge %v", bitDepth, bs, sub, wedge)
			}
		}
	}
}

func TestInterIntraBlend(t *testing.T) {
	testInterIntra[uint8](t, 8)
	testInterIntra[uint16](t, 10)
	testInterIntra[uint16](t, 12)
}

func TestInterIntraVariantMaskSizes(t *testing.T) {
	mask := make([]uint8, 128*128)
	for _, w := range []int{2, 4, 8, 16, 32, 64, 128} {
		for _, h := range []int{2, 4, 8, 16, 32, 64, 128} {
			for mode := range 4 {
				interIntraMask(mask, mode, w, h)
				want := mcSpecIntraVariant(mode, w, h)
				for i := range h {
					for j := range w {
						if int(mask[i*w+j]) != want[i][j] {
							t.Fatalf("mode %d %dx%d [%d][%d]", mode, w, h, i, j)
						}
					}
				}
			}
		}
	}
}

func TestInterDistanceWeights(t *testing.T) {
	for a := -40; a <= 40; a++ {
		for b := -40; b <= 40; b++ {
			f, k := distanceWeights(a, b)
			wf, wk := mcSpecDistanceWeights([2]int{a, b})
			if f != wf || k != wk || f+k != 16 {
				t.Fatalf("%d,%d: %d %d, want %d %d", a, b, f, k, wf, wk)
			}
		}
	}
}

func testSinglePut[T pixel](t *testing.T, bitDepth int) {
	rng := rand.New(rand.NewPCG(10, uint64(bitDepth)))
	for range 200 {
		w, h := mcSizes[rng.IntN(len(mcSizes))], mcSizes[rng.IntN(len(mcSizes))]
		p0, _, g := mcRandomPreds(rng, w, h, bitDepth, newInterRound(false, bitDepth))
		dst := make([]T, (w+5)*h)
		putInterPred(dst, w+5, p0, w, h, bitDepth)
		for i := range h {
			for j := range w {
				if want := mcSpecClip3(0, (1<<bitDepth)-1, g[0][i][j]); int(dst[i*(w+5)+j]) != want {
					t.Fatalf("bd %d [%d][%d] = %d, want %d", bitDepth, i, j, dst[i*(w+5)+j], want)
				}
			}
		}
	}
}

func TestInterSinglePut(t *testing.T) {
	testSinglePut[uint8](t, 8)
	testSinglePut[uint16](t, 10)
	testSinglePut[uint16](t, 12)
}

// TestInterIntermediateFitsInt16 checks the horizontal filters' outputs
// fit the int16 intermediate arrays for every filter and bit depth.
func TestInterIntermediateFitsInt16(t *testing.T) {
	for _, bd := range []int{8, 10, 12} {
		r := newInterRound(false, bd)
		maxPix := 1<<bd - 1
		check := func(taps []int) {
			pos, neg := 0, 0
			for _, c := range taps {
				if c > 0 {
					pos += c
				} else {
					neg -= c
				}
			}
			hi := mcSpecRound2(pos*maxPix, r.round0)
			lo := mcSpecRound2(-neg*maxPix, r.round0)
			if hi > 32767 || lo < -32768 {
				t.Errorf("bd %d taps %v: range %d..%d", bd, taps, lo, hi)
			}
		}
		for f := range subpelFilters {
			for p := range subpelFilters[f] {
				taps := make([]int, 8)
				for i, c := range subpelFilters[f][p] {
					taps[i] = int(c)
				}
				check(taps)
			}
		}
		for p := range warpedFilters {
			taps := make([]int, 8)
			for i, c := range warpedFilters[p] {
				taps[i] = int(c)
			}
			check(taps)
		}
	}
}

func TestInterNoAllocs(t *testing.T) {
	rng := rand.New(rand.NewPCG(11, 11))
	p := newMcTestPlane[uint8](rng, 100, 100, 8)
	s := new(interScratch)
	p0, p1 := make([]int32, 128*128), make([]int32, 128*128)
	dst := make([]uint8, 128*128)
	mask := make([]uint8, 128*128)
	r := newInterRound(true, 8)
	m, _ := mcRandomWarp(rng, 99, 99)
	cands := [][4]int{{100, 120, 110, 130}, {140, 90, 150, 95}}
	n := testing.AllocsPerRun(10, func() {
		blockInterPrediction(s, p0, &p.ref, 5000, 7000, 1024, 1024, 64, 64, 0, 1, r)
		blockInterPrediction(s, p1, &p.ref, -5000, 7000, 1500, 900, 64, 64, 2, 3, r)
		warpPredict(p0, 64, 64, &p.ref, &m, 10, 10, 0, 0, r)
		warpEstimation(cands, 1, 2, block16x16, 3, 4)
		diffWeightMask(mask, p0, p1, 64, 64, true, r, 8)
		maskBlend(dst, 128, p0, p1, mask, 64, 32, 32, 1, 1, r, 8)
		putInterAvg(dst, 128, p0, p1, 64, 64, r, 8)
		putInterDistance(dst, 128, p0, p1, 64, 64, 9, 7, r, 8)
		overlapBlend(dst, 128, p0, 32, 16, true, 8)
		interIntraMask(mask, iiSmoothPred, 32, 32)
		maskBlendInterIntra(dst, 128, p0, mask, 32, 32, 32, 0, 0, newInterRound(false, 8), 8)
	})
	if n != 0 {
		t.Errorf("%v allocations per run", n)
	}
}
