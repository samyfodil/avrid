package av1

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"
)

// intraSpecArray is a spec array with indices from -16; reading an entry
// that was never set panics.
type intraSpecArray struct {
	v  [400]int
	ok [400]bool
}

func (a *intraSpecArray) get(i int) int {
	if !a.ok[i+16] {
		panic(fmt.Sprintf("spec array entry %d read before being set", i))
	}
	return a.v[i+16]
}

func (a *intraSpecArray) set(i, v int) { a.v[i+16], a.ok[i+16] = v, true }

type intraSpecOps struct{ BitDepth int }

func (intraSpecOps) Round2(x, n int) int {
	if n == 0 {
		return x
	}
	return (x + (1 << (n - 1))) >> n
}

func (s intraSpecOps) Round2Signed(x, n int) int {
	if x >= 0 {
		return s.Round2(x, n)
	}
	return -s.Round2(-x, n)
}

func (intraSpecOps) Clip3(lo, hi, x int) int {
	if x < lo {
		return lo
	}
	if x > hi {
		return hi
	}
	return x
}

func (s intraSpecOps) Clip1(x int) int { return s.Clip3(0, (1<<s.BitDepth)-1, x) }

func (intraSpecOps) Abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

// intraSpecRef is a literal transcription of the intra prediction process
// of spec 7.11.2, the reference for predictIntra.
type intraSpecRef struct {
	intraSpecOps
	CurrFrame                 func(r, c int) int // of the plane, before prediction
	plane                     int
	maxX, maxY                int
	AngleDeltaY, AngleDeltaUV int
	use_filter_intra          bool
	filter_intra_mode         int
	enable_intra_edge_filter  bool
	filterTypeIn              int // what get_filter_type( plane ) returns
	AboveRow, LeftCol         intraSpecArray
	pred                      [][]int
}

func (s *intraSpecRef) predict_intra(x, y int, haveLeft, haveAbove, haveAboveRight, haveBelowLeft bool, mode, log2W, log2H int) {
	w := 1 << log2W
	h := 1 << log2H
	maxX, maxY := s.maxX, s.maxY
	s.AboveRow, s.LeftCol = intraSpecArray{}, intraSpecArray{}
	for i := 0; i <= w+h-1; i++ {
		if !haveAbove && haveLeft {
			s.AboveRow.set(i, s.CurrFrame(y, x-1))
		} else if !haveAbove && !haveLeft {
			s.AboveRow.set(i, (1<<(s.BitDepth-1))-1)
		} else {
			aw := w
			if haveAboveRight {
				aw = 2 * w
			}
			aboveLimit := min(maxX, x+aw-1)
			s.AboveRow.set(i, s.CurrFrame(y-1, min(aboveLimit, x+i)))
		}
	}
	for i := 0; i <= w+h-1; i++ {
		if !haveLeft && haveAbove {
			s.LeftCol.set(i, s.CurrFrame(y-1, x))
		} else if !haveLeft && !haveAbove {
			s.LeftCol.set(i, (1<<(s.BitDepth-1))+1)
		} else {
			lh := h
			if haveBelowLeft {
				lh = 2 * h
			}
			leftLimit := min(maxY, y+lh-1)
			s.LeftCol.set(i, s.CurrFrame(min(leftLimit, y+i), x-1))
		}
	}
	if haveAbove && haveLeft {
		s.AboveRow.set(-1, s.CurrFrame(y-1, x-1))
	} else if haveAbove {
		s.AboveRow.set(-1, s.CurrFrame(y-1, x))
	} else if haveLeft {
		s.AboveRow.set(-1, s.CurrFrame(y, x-1))
	} else {
		s.AboveRow.set(-1, 1<<(s.BitDepth-1))
	}
	s.LeftCol.set(-1, s.AboveRow.get(-1))
	s.pred = make([][]int, h)
	for i := range s.pred {
		s.pred[i] = make([]int, w)
	}
	if s.plane == 0 && s.use_filter_intra {
		s.recursive(w, h)
	} else if mode >= vPred && mode <= d67Pred {
		s.directional(x, y, haveLeft, haveAbove, mode, w, h, maxX, maxY)
	} else if mode == smoothPred || mode == smoothVPred || mode == smoothHPred {
		s.smooth(mode, log2W, log2H, w, h)
	} else if mode == dcPred {
		s.dc(haveLeft, haveAbove, log2W, log2H, w, h)
	} else {
		s.basic(w, h)
	}
}

func (s *intraSpecRef) basic(w, h int) {
	for i := 0; i <= h-1; i++ {
		for j := 0; j <= w-1; j++ {
			base := s.AboveRow.get(j) + s.LeftCol.get(i) - s.AboveRow.get(-1)
			pLeft := s.Abs(base - s.LeftCol.get(i))
			pTop := s.Abs(base - s.AboveRow.get(j))
			pTopLeft := s.Abs(base - s.AboveRow.get(-1))
			if pLeft <= pTop && pLeft <= pTopLeft {
				s.pred[i][j] = s.LeftCol.get(i)
			} else if pTop <= pTopLeft {
				s.pred[i][j] = s.AboveRow.get(j)
			} else {
				s.pred[i][j] = s.AboveRow.get(-1)
			}
		}
	}
}

func (s *intraSpecRef) recursive(w, h int) {
	w4 := w >> 2
	h2 := h >> 1
	for i2 := 0; i2 <= h2-1; i2++ {
		for j4 := 0; j4 <= w4-1; j4++ {
			var p [7]int
			for i := 0; i <= 6; i++ {
				if i < 5 {
					if i2 == 0 {
						p[i] = s.AboveRow.get((j4 << 2) + i - 1)
					} else if j4 == 0 && i == 0 {
						p[i] = s.LeftCol.get((i2 << 1) - 1)
					} else {
						p[i] = s.pred[(i2<<1)-1][(j4<<2)+i-1]
					}
				} else {
					if j4 == 0 {
						p[i] = s.LeftCol.get((i2 << 1) + i - 5)
					} else {
						p[i] = s.pred[(i2<<1)+i-5][(j4<<2)-1]
					}
				}
			}
			for i1 := 0; i1 <= 1; i1++ {
				for j1 := 0; j1 <= 3; j1++ {
					pr := 0
					for i := 0; i <= 6; i++ {
						pr += int(intraFilterTaps[s.filter_intra_mode][(i1<<2)+j1][i]) * p[i]
					}
					s.pred[(i2<<1)+i1][(j4<<2)+j1] = s.Clip1(s.Round2Signed(pr, 4))
				}
			}
		}
	}
}

func (s *intraSpecRef) directional(x, y int, haveLeft, haveAbove bool, mode, w, h, maxX, maxY int) {
	angleDelta := s.AngleDeltaY
	if s.plane != 0 {
		angleDelta = s.AngleDeltaUV
	}
	pAngle := int(modeToAngle[mode]) + angleDelta*3
	upsampleAbove, upsampleLeft := 0, 0
	filterType := s.filterTypeIn
	if s.enable_intra_edge_filter {
		if pAngle != 90 && pAngle != 180 {
			if pAngle > 90 && pAngle < 180 && w+h >= 24 {
				c := s.filterCorner()
				s.LeftCol.set(-1, c)
				s.AboveRow.set(-1, c)
			}
			if haveAbove {
				strength := s.edgeFilterStrength(w, h, filterType, pAngle-90)
				numPx := min(w, maxX-x+1) + 1
				if pAngle < 90 {
					numPx += h
				}
				s.edgeFilter(numPx, strength, 0)
			}
			if haveLeft {
				strength := s.edgeFilterStrength(w, h, filterType, pAngle-180)
				numPx := min(h, maxY-y+1) + 1
				if pAngle > 180 {
					numPx += w
				}
				s.edgeFilter(numPx, strength, 1)
			}
		}
		upsampleAbove = s.upsampleSelect(w, h, filterType, pAngle-90)
		numPx := w
		if pAngle < 90 {
			numPx += h
		}
		if upsampleAbove == 1 {
			s.upsample(numPx, 0)
		}
		upsampleLeft = s.upsampleSelect(w, h, filterType, pAngle-180)
		numPx = h
		if pAngle > 180 {
			numPx += w
		}
		if upsampleLeft == 1 {
			s.upsample(numPx, 1)
		}
	}
	var dx, dy int
	if pAngle < 90 {
		dx = int(drIntraDerivative[pAngle])
	} else if pAngle > 90 && pAngle < 180 {
		dx = int(drIntraDerivative[180-pAngle])
	}
	if pAngle > 90 && pAngle < 180 {
		dy = int(drIntraDerivative[pAngle-90])
	} else if pAngle > 180 {
		dy = int(drIntraDerivative[270-pAngle])
	}
	if pAngle < 90 {
		for i := 0; i <= h-1; i++ {
			for j := 0; j <= w-1; j++ {
				idx := (i + 1) * dx
				base := (idx >> (6 - upsampleAbove)) + (j << upsampleAbove)
				shift := ((idx << upsampleAbove) >> 1) & 0x1F
				maxBaseX := (w + h - 1) << upsampleAbove
				if base < maxBaseX {
					s.pred[i][j] = s.Round2(s.AboveRow.get(base)*(32-shift)+s.AboveRow.get(base+1)*shift, 5)
				} else {
					s.pred[i][j] = s.AboveRow.get(maxBaseX)
				}
			}
		}
	} else if pAngle > 90 && pAngle < 180 {
		for i := 0; i <= h-1; i++ {
			for j := 0; j <= w-1; j++ {
				idx := (j << 6) - (i+1)*dx
				base := idx >> (6 - upsampleAbove)
				if base >= -(1 << upsampleAbove) {
					shift := ((idx << upsampleAbove) >> 1) & 0x1F
					s.pred[i][j] = s.Round2(s.AboveRow.get(base)*(32-shift)+s.AboveRow.get(base+1)*shift, 5)
				} else {
					idx = (i << 6) - (j+1)*dy
					base = idx >> (6 - upsampleLeft)
					shift := ((idx << upsampleLeft) >> 1) & 0x1F
					s.pred[i][j] = s.Round2(s.LeftCol.get(base)*(32-shift)+s.LeftCol.get(base+1)*shift, 5)
				}
			}
		}
	} else if pAngle > 180 {
		for i := 0; i <= h-1; i++ {
			for j := 0; j <= w-1; j++ {
				idx := (j + 1) * dy
				base := (idx >> (6 - upsampleLeft)) + (i << upsampleLeft)
				shift := ((idx << upsampleLeft) >> 1) & 0x1F
				s.pred[i][j] = s.Round2(s.LeftCol.get(base)*(32-shift)+s.LeftCol.get(base+1)*shift, 5)
			}
		}
	} else if pAngle == 90 {
		for i := 0; i <= h-1; i++ {
			for j := 0; j <= w-1; j++ {
				s.pred[i][j] = s.AboveRow.get(j)
			}
		}
	} else if pAngle == 180 {
		for i := 0; i <= h-1; i++ {
			for j := 0; j <= w-1; j++ {
				s.pred[i][j] = s.LeftCol.get(i)
			}
		}
	}
}

func (s *intraSpecRef) dc(haveLeft, haveAbove bool, log2W, log2H, w, h int) {
	var v int
	if haveLeft && haveAbove {
		sum := 0
		for k := 0; k < h; k++ {
			sum += s.LeftCol.get(k)
		}
		for k := 0; k < w; k++ {
			sum += s.AboveRow.get(k)
		}
		sum += (w + h) >> 1
		v = sum / (w + h)
	} else if haveLeft && !haveAbove {
		sum := 0
		for k := 0; k < h; k++ {
			sum += s.LeftCol.get(k)
		}
		v = s.Clip1((sum + (h >> 1)) >> log2H)
	} else if !haveLeft && haveAbove {
		sum := 0
		for k := 0; k < w; k++ {
			sum += s.AboveRow.get(k)
		}
		v = s.Clip1((sum + (w >> 1)) >> log2W)
	} else {
		v = 1 << (s.BitDepth - 1)
	}
	for i := 0; i <= h-1; i++ {
		for j := 0; j <= w-1; j++ {
			s.pred[i][j] = v
		}
	}
}

func (s *intraSpecRef) smWeights(log2 int) []uint8 {
	switch log2 {
	case 2:
		return smWeightsTx4x4[:]
	case 3:
		return smWeightsTx8x8[:]
	case 4:
		return smWeightsTx16x16[:]
	case 5:
		return smWeightsTx32x32[:]
	case 6:
		return smWeightsTx64x64[:]
	}
	panic("bad log2")
}

func (s *intraSpecRef) smooth(mode, log2W, log2H, w, h int) {
	for i := 0; i <= h-1; i++ {
		for j := 0; j <= w-1; j++ {
			if mode == smoothPred {
				smWeightsX := s.smWeights(log2W)
				smWeightsY := s.smWeights(log2H)
				smoothPred := int(smWeightsY[i])*s.AboveRow.get(j) +
					(256-int(smWeightsY[i]))*s.LeftCol.get(h-1) +
					int(smWeightsX[j])*s.LeftCol.get(i) +
					(256-int(smWeightsX[j]))*s.AboveRow.get(w-1)
				s.pred[i][j] = s.Round2(smoothPred, 9)
			} else if mode == smoothVPred {
				smWeights := s.smWeights(log2H)
				smoothPred := int(smWeights[i])*s.AboveRow.get(j) +
					(256-int(smWeights[i]))*s.LeftCol.get(h-1)
				s.pred[i][j] = s.Round2(smoothPred, 8)
			} else {
				smWeights := s.smWeights(log2W)
				smoothPred := int(smWeights[j])*s.LeftCol.get(i) +
					(256-int(smWeights[j]))*s.AboveRow.get(w-1)
				s.pred[i][j] = s.Round2(smoothPred, 8)
			}
		}
	}
}

func (s *intraSpecRef) filterCorner() int {
	v := s.LeftCol.get(0)*5 + s.AboveRow.get(-1)*6 + s.AboveRow.get(0)*5
	return s.Round2(v, 4)
}

func (s *intraSpecRef) edgeFilterStrength(w, h, filterType, delta int) int {
	d := s.Abs(delta)
	blkWh := w + h
	strength := 0
	if filterType == 0 {
		if blkWh <= 8 {
			if d >= 56 {
				strength = 1
			}
		} else if blkWh <= 12 {
			if d >= 40 {
				strength = 1
			}
		} else if blkWh <= 16 {
			if d >= 40 {
				strength = 1
			}
		} else if blkWh <= 24 {
			if d >= 8 {
				strength = 1
			}
			if d >= 16 {
				strength = 2
			}
			if d >= 32 {
				strength = 3
			}
		} else if blkWh <= 32 {
			strength = 1
			if d >= 4 {
				strength = 2
			}
			if d >= 32 {
				strength = 3
			}
		} else {
			strength = 3
		}
	} else {
		if blkWh <= 8 {
			if d >= 40 {
				strength = 1
			}
			if d >= 64 {
				strength = 2
			}
		} else if blkWh <= 16 {
			if d >= 20 {
				strength = 1
			}
			if d >= 48 {
				strength = 2
			}
		} else if blkWh <= 24 {
			if d >= 4 {
				strength = 3
			}
		} else {
			strength = 3
		}
	}
	return strength
}

func (s *intraSpecRef) upsampleSelect(w, h, filterType, delta int) int {
	d := s.Abs(delta)
	blkWh := w + h
	useUpsample := false
	if d <= 0 || d >= 40 {
		useUpsample = false
	} else if filterType == 0 {
		useUpsample = blkWh <= 16
	} else {
		useUpsample = blkWh <= 8
	}
	if useUpsample {
		return 1
	}
	return 0
}

func (s *intraSpecRef) upsample(numPx, dir int) {
	buf := &s.AboveRow
	if dir == 1 {
		buf = &s.LeftCol
	}
	dup := make([]int, numPx+3)
	dup[0] = buf.get(-1)
	for i := -1; i < numPx; i++ {
		dup[i+2] = buf.get(i)
	}
	dup[numPx+2] = buf.get(numPx - 1)
	buf.set(-2, dup[0])
	for i := 0; i < numPx; i++ {
		v := -dup[i] + (9 * dup[i+1]) + (9 * dup[i+2]) - dup[i+3]
		v = s.Clip1(s.Round2(v, 4))
		buf.set(2*i-1, v)
		buf.set(2*i, dup[i+2])
	}
}

func (s *intraSpecRef) edgeFilter(sz, strength, left int) {
	if strength == 0 {
		return
	}
	edge := make([]int, sz)
	for i := 0; i < sz; i++ {
		if left == 1 {
			edge[i] = s.LeftCol.get(i - 1)
		} else {
			edge[i] = s.AboveRow.get(i - 1)
		}
	}
	for i := 1; i < sz; i++ {
		v := 0
		for j := 0; j < 5; j++ {
			k := s.Clip3(0, sz-1, i-2+j)
			v += int(intraEdgeKernel[strength-1][j]) * edge[k]
		}
		if left == 1 {
			s.LeftCol.set(i-1, (v+8)>>4)
		}
		if left == 0 {
			s.AboveRow.set(i-1, (v+8)>>4)
		}
	}
}

// intraDav1dDirectional models dav1d_prepare_intra_edges followed by
// ipred_v_c, ipred_h_c or ipred_z{1,2,3}_c of dav1d 1.6.0 for a directional
// mode, all in pixels: the frame is frameW by frameH, haveTR and haveBL are
// the EDGE_I444_TOP_HAS_RIGHT and EDGE_I444_LEFT_HAS_BOTTOM flags.
func intraDav1dDirectional(cf func(r, c int) int, x, y, w, h, frameW, frameH int,
	haveLeft, haveTop, haveTR, haveBL bool, mode, delta int, isSm, filt bool, bd int) [][]int {
	var buf [400]int
	const tl = 200
	angle := int(modeToAngle[mode]) + 3*delta
	const (
		vert = iota
		hor
		z1
		z2
		z3
	)
	var m int
	switch {
	case angle <= 90:
		m = vert
		if angle < 90 && haveTop {
			m = z1
		}
	case angle < 180:
		m = z2
	default:
		m = hor
		if angle > 180 && haveLeft {
			m = z3
		}
	}
	if m == hor || m == z2 || m == z3 {
		sz := h
		if haveLeft {
			pxHave := min(sz, frameH-y)
			for i := range pxHave {
				buf[tl-1-i] = cf(y+i, x-1)
			}
			for i := pxHave; i < sz; i++ {
				buf[tl-1-i] = buf[tl-pxHave]
			}
		} else {
			v := (1<<bd)>>1 + 1
			if haveTop {
				v = cf(y-1, x)
			}
			for i := range sz {
				buf[tl-1-i] = v
			}
		}
		if m == z3 {
			if haveLeft && y+h < frameH && haveBL {
				pxHave := min(sz, frameH-y-h)
				for i := range pxHave {
					buf[tl-sz-1-i] = cf(y+sz+i, x-1)
				}
				for i := pxHave; i < sz; i++ {
					buf[tl-sz-1-i] = buf[tl-sz-pxHave]
				}
			} else {
				for i := range sz {
					buf[tl-sz-1-i] = buf[tl-sz]
				}
			}
		}
	}
	if m == vert || m == z1 || m == z2 {
		sz := w
		if haveTop {
			pxHave := min(sz, frameW-x)
			for i := range pxHave {
				buf[tl+1+i] = cf(y-1, x+i)
			}
			for i := pxHave; i < sz; i++ {
				buf[tl+1+i] = buf[tl+pxHave]
			}
		} else {
			v := (1<<bd)>>1 - 1
			if haveLeft {
				v = cf(y, x-1)
			}
			for i := range sz {
				buf[tl+1+i] = v
			}
		}
		if m == z1 {
			if haveTop && x+w < frameW && haveTR {
				pxHave := min(sz, frameW-x-w)
				for i := range pxHave {
					buf[tl+1+sz+i] = cf(y-1, x+sz+i)
				}
				for i := pxHave; i < sz; i++ {
					buf[tl+1+sz+i] = buf[tl+sz+pxHave]
				}
			} else {
				for i := range sz {
					buf[tl+1+sz+i] = buf[tl+sz]
				}
			}
		}
	}
	if m == z1 || m == z2 || m == z3 {
		switch {
		case haveLeft && haveTop:
			buf[tl] = cf(y-1, x-1)
		case haveLeft:
			buf[tl] = cf(y, x-1)
		case haveTop:
			buf[tl] = cf(y-1, x)
		default:
			buf[tl] = (1 << bd) >> 1
		}
		if m == z2 && w+h >= 24 && filt {
			buf[tl] = ((buf[tl-1]+buf[tl+1])*5 + buf[tl]*6 + 8) >> 4
		}
	}

	out := make([][]int, h)
	for i := range out {
		out[i] = make([]int, w)
	}
	clip := func(v, lo, hi int) int { return min(max(v, lo), hi) }
	strengthOf := func(wh, angle int) int {
		if !filt {
			return 0
		}
		if isSm {
			switch {
			case wh <= 8:
				if angle >= 64 {
					return 2
				}
				if angle >= 40 {
					return 1
				}
			case wh <= 16:
				if angle >= 48 {
					return 2
				}
				if angle >= 20 {
					return 1
				}
			case wh <= 24:
				if angle >= 4 {
					return 3
				}
			default:
				return 3
			}
		} else {
			switch {
			case wh <= 8:
				if angle >= 56 {
					return 1
				}
			case wh <= 16:
				if angle >= 40 {
					return 1
				}
			case wh <= 24:
				if angle >= 32 {
					return 3
				}
				if angle >= 16 {
					return 2
				}
				if angle >= 8 {
					return 1
				}
			case wh <= 32:
				if angle >= 32 {
					return 3
				}
				if angle >= 4 {
					return 2
				}
				return 1
			default:
				return 3
			}
		}
		return 0
	}
	upsampleOf := func(wh, angle int) int {
		lim := 16
		if isSm {
			lim = 8
		}
		if filt && angle < 40 && wh <= lim {
			return 1
		}
		return 0
	}
	kernel := [3][5]int{{0, 4, 8, 4, 0}, {0, 5, 6, 5, 0}, {2, 4, 4, 4, 2}}
	// in[i] of dav1d is buf[inAt+i].
	filterEdge := func(out []int, sz, limFrom, limTo, inAt, from, to, strength int) {
		i := 0
		for ; i < min(sz, limFrom); i++ {
			out[i] = buf[inAt+clip(i, from, to-1)]
		}
		for ; i < min(limTo, sz); i++ {
			s := 0
			for j := range 5 {
				s += buf[inAt+clip(i-2+j, from, to-1)] * kernel[strength-1][j]
			}
			out[i] = (s + 8) >> 4
		}
		for ; i < sz; i++ {
			out[i] = buf[inAt+clip(i, from, to-1)]
		}
	}
	upsampleEdge := func(out []int, hsz, inAt, from, to int) {
		k := [4]int{-1, 9, 9, -1}
		i := 0
		for ; i < hsz-1; i++ {
			out[i*2] = buf[inAt+clip(i, from, to-1)]
			s := 0
			for j := range 4 {
				s += buf[inAt+clip(i+j-1, from, to-1)] * k[j]
			}
			out[i*2+1] = clip((s+8)>>4, 0, 1<<bd-1)
		}
		out[i*2] = buf[inAt+clip(i, from, to-1)]
	}
	maxWidth, maxHeight := frameW-x, frameH-y

	switch m {
	case vert:
		for i := range h {
			for j := range w {
				out[i][j] = buf[tl+1+j]
			}
		}
	case hor:
		for i := range h {
			for j := range w {
				out[i][j] = buf[tl-1-i]
			}
		}
	case z1:
		dx := int(drIntraDerivative[angle])
		var topOut [128]int
		var top []int
		var maxBaseX int
		upsampleAbove := upsampleOf(w+h, 90-angle)
		if upsampleAbove == 1 {
			upsampleEdge(topOut[:], w+h, tl+1, -1, w+min(w, h))
			top = topOut[:]
			maxBaseX = 2*(w+h) - 2
			dx <<= 1
		} else if st := strengthOf(w+h, 90-angle); st != 0 {
			filterEdge(topOut[:], w+h, 0, w+h, tl+1, -1, w+min(w, h), st)
			top = topOut[:]
			maxBaseX = w + h - 1
		} else {
			top = buf[tl+1:]
			maxBaseX = w + min(w, h) - 1
		}
		baseInc := 1 + upsampleAbove
		for y, xpos := 0, dx; y < h; y, xpos = y+1, xpos+dx {
			frac := xpos & 0x3E
			for x, base := 0, xpos>>6; x < w; x, base = x+1, base+baseInc {
				if base < maxBaseX {
					v := top[base]*(64-frac) + top[base+1]*frac
					out[y][x] = (v + 32) >> 6
				} else {
					for ; x < w; x++ {
						out[y][x] = top[maxBaseX]
					}
					break
				}
			}
		}
	case z2:
		dy := int(drIntraDerivative[angle-90])
		dx := int(drIntraDerivative[180-angle])
		upsampleLeft := upsampleOf(w+h, 180-angle)
		upsampleAbove := upsampleOf(w+h, angle-90)
		var edge [64 + 64 + 1]int
		const etl = 64
		if upsampleAbove == 1 {
			upsampleEdge(edge[etl:], w+1, tl, 0, w+1)
			dx <<= 1
		} else if st := strengthOf(w+h, angle-90); st != 0 {
			filterEdge(edge[etl+1:], w, 0, maxWidth, tl+1, -1, w, st)
		} else {
			copy(edge[etl+1:etl+1+w], buf[tl+1:tl+1+w])
		}
		if upsampleLeft == 1 {
			upsampleEdge(edge[etl-h*2:], h+1, tl-h, 0, h+1)
			dy <<= 1
		} else if st := strengthOf(w+h, 180-angle); st != 0 {
			filterEdge(edge[etl-h:], h, h-maxHeight, h, tl-h, 0, h+1, st)
		} else {
			copy(edge[etl-h:etl], buf[tl-h:tl])
		}
		edge[etl] = buf[tl]
		baseIncX := 1 + upsampleAbove
		left := etl - (1 + upsampleLeft)
		for y, xpos := 0, ((1+upsampleAbove)<<6)-dx; y < h; y, xpos = y+1, xpos-dx {
			baseX := xpos >> 6
			fracX := xpos & 0x3E
			for x, ypos := 0, (y<<(6+upsampleLeft))-dy; x < w; x, baseX, ypos = x+1, baseX+baseIncX, ypos-dy {
				var v int
				if baseX >= 0 {
					v = edge[etl+baseX]*(64-fracX) + edge[etl+baseX+1]*fracX
				} else {
					baseY := ypos >> 6
					fracY := ypos & 0x3E
					v = edge[left-baseY]*(64-fracY) + edge[left-(baseY+1)]*fracY
				}
				out[y][x] = (v + 32) >> 6
			}
		}
	case z3:
		dy := int(drIntraDerivative[270-angle])
		var leftOut [128]int
		var l []int
		var lAt, maxBaseY int
		upsampleLeft := upsampleOf(w+h, angle-180)
		if upsampleLeft == 1 {
			upsampleEdge(leftOut[:], w+h, tl-(w+h), max(w-h, 0), w+h+1)
			l, lAt = leftOut[:], 2*(w+h)-2
			maxBaseY = 2*(w+h) - 2
			dy <<= 1
		} else if st := strengthOf(w+h, angle-180); st != 0 {
			filterEdge(leftOut[:], w+h, 0, w+h, tl-(w+h), max(w-h, 0), w+h+1, st)
			l, lAt = leftOut[:], w+h-1
			maxBaseY = w + h - 1
		} else {
			l, lAt = buf[:], tl-1
			maxBaseY = h + min(w, h) - 1
		}
		baseInc := 1 + upsampleLeft
		for x, ypos := 0, dy; x < w; x, ypos = x+1, ypos+dy {
			frac := ypos & 0x3E
			for y, base := 0, ypos>>6; y < h; y, base = y+1, base+baseInc {
				if base < maxBaseY {
					v := l[lAt-base]*(64-frac) + l[lAt-(base+1)]*frac
					out[y][x] = (v + 32) >> 6
				} else {
					for ; y < h; y++ {
						out[y][x] = l[lAt-maxBaseY]
					}
					break
				}
			}
		}
	}
	return out
}

const (
	intraTestW      = 208
	intraTestH      = 208
	intraTestStride = 216
)

// intraTestPlane fills a plane with one of several kinds of content: noise,
// only extreme values, a gradient with noise, or a constant.
func intraTestPlane[T pixel](rng *rand.Rand, p []T, bitDepth int) {
	maxV := 1<<bitDepth - 1
	kind := rng.IntN(4)
	c := rng.IntN(maxV + 1)
	for r := range intraTestH {
		for k := range intraTestW {
			var v int
			switch kind {
			case 0:
				v = rng.IntN(maxV + 1)
			case 1:
				v = maxV * rng.IntN(2)
			case 2:
				v = min(max((r*3+k*5)<<(bitDepth-8)+rng.IntN(9)-4, 0), maxV)
			default:
				v = c
			}
			p[r*intraTestStride+k] = T(v)
		}
	}
}

type intraTestCase struct {
	bitDepth, txSz, mode, angleDelta int
	avail                            int // bit 0 left, 1 above, 2 above right, 3 below left
	useFilterIntra                   bool
	filterIntraMode                  int
	edgeFilter, smooth               bool
	plane                            int
}

func (c intraTestCase) String() string {
	return fmt.Sprintf("bd=%d tx=%d mode=%d delta=%d avail=%04b fi=%v/%d edge=%v smooth=%v plane=%d",
		c.bitDepth, c.txSz, c.mode, c.angleDelta, c.avail, c.useFilterIntra, c.filterIntraMode,
		c.edgeFilter, c.smooth, c.plane)
}

// intraTestPos picks a block position and maxX/maxY: sometimes at the plane
// origin when an edge is unavailable, and sometimes with the frame edge
// inside the block or its above-right/below-left extension.
func intraTestPos(rng *rand.Rand, have bool, size int) (pos, maxPos int) {
	if have {
		pos = 4 + 4*rng.IntN(16)
	} else {
		pos = 4 * rng.IntN(17)
	}
	switch rng.IntN(3) {
	case 0:
		maxPos = pos + rng.IntN(2*size+8)
	case 1:
		maxPos = pos + 4*(1+rng.IntN(2*size/4+2)) - 1
	default:
		maxPos = 4096
	}
	return pos, maxPos
}

func runIntraCase[T pixel](t *testing.T, rng *rand.Rand, s *intraScratch, orig, work []T, c intraTestCase) {
	t.Helper()
	w, h := int(txWidth[c.txSz]), int(txHeight[c.txSz])
	p := intraParams{
		log2W:            int(txWidthLog2[c.txSz]),
		log2H:            int(txHeightLog2[c.txSz]),
		haveLeft:         c.avail&1 != 0,
		haveAbove:        c.avail&2 != 0,
		haveAboveRight:   c.avail&4 != 0,
		haveBelowLeft:    c.avail&8 != 0,
		mode:             c.mode,
		angleDelta:       c.angleDelta,
		useFilterIntra:   c.plane == 0 && c.useFilterIntra,
		filterIntraMode:  c.filterIntraMode,
		enableEdgeFilter: c.edgeFilter,
		smoothNeighbour:  c.smooth,
		bitDepth:         c.bitDepth,
	}
	p.x, p.maxX = intraTestPos(rng, p.haveLeft, w)
	p.y, p.maxY = intraTestPos(rng, p.haveAbove, h)

	ref := intraSpecRef{
		intraSpecOps:             intraSpecOps{BitDepth: c.bitDepth},
		CurrFrame:                func(r, k int) int { return int(orig[r*intraTestStride+k]) },
		plane:                    c.plane,
		maxX:                     p.maxX,
		maxY:                     p.maxY,
		use_filter_intra:         c.useFilterIntra,
		filter_intra_mode:        c.filterIntraMode,
		enable_intra_edge_filter: c.edgeFilter,
	}
	if c.plane == 0 {
		ref.AngleDeltaY, ref.AngleDeltaUV = c.angleDelta, 9
	} else {
		ref.AngleDeltaY, ref.AngleDeltaUV = 9, c.angleDelta
	}
	if c.smooth {
		ref.filterTypeIn = 1
	}
	ref.predict_intra(p.x, p.y, p.haveLeft, p.haveAbove, p.haveAboveRight, p.haveBelowLeft, c.mode, p.log2W, p.log2H)

	predictIntra(s, work, intraTestStride, &p)
	checkIntraBlock(t, orig, work, p.x, p.y, ref.pred, fmt.Sprintf("%v x=%d y=%d maxX=%d maxY=%d", c, p.x, p.y, p.maxX, p.maxY))
}

// checkIntraBlock compares the block at x, y of work with want and the rest
// of the rows around it with orig, then restores work from orig.
func checkIntraBlock[T pixel](t *testing.T, orig, work []T, x, y int, want [][]int, desc string) {
	t.Helper()
	h, w := len(want), len(want[0])
	for r := max(y-1, 0); r <= min(y+h, intraTestH-1); r++ {
		row := work[r*intraTestStride : (r+1)*intraTestStride]
		orow := orig[r*intraTestStride : (r+1)*intraTestStride]
		if r < y || r >= y+h {
			if !slices.Equal(row, orow) {
				t.Fatalf("%s: row %d outside the block changed", desc, r-y)
			}
			continue
		}
		if !slices.Equal(row[:x], orow[:x]) || !slices.Equal(row[x+w:], orow[x+w:]) {
			t.Fatalf("%s: row %d changed outside the block", desc, r-y)
		}
		for k, v := range row[x : x+w] {
			if int(v) != want[r-y][k] {
				t.Fatalf("%s: sample (%d,%d) of the block = %d, want %d", desc, k, r-y, v, want[r-y][k])
			}
		}
		copy(row[x:x+w], orow[x:x+w])
	}
}

func testIntraAgainstSpec[T pixel](t *testing.T, bitDepth int) {
	rng := rand.New(rand.NewPCG(uint64(bitDepth), 1))
	orig := make([]T, intraTestStride*intraTestH)
	work := make([]T, len(orig))
	s := new(intraScratch)
	reps := 1
	if bitDepth == 8 && !testing.Short() {
		reps = 2
	}
	n := 0
	for txSz := range txSizesAll {
		for rep := range reps {
			intraTestPlane(rng, orig, bitDepth)
			copy(work, orig)
			for avail := range 16 {
				c := intraTestCase{bitDepth: bitDepth, txSz: txSz, avail: avail}
				for mode := dcPred; mode <= paethPred; mode++ {
					c.mode = mode
					c.useFilterIntra = false
					c.plane = rng.IntN(2)
					if mode >= vPred && mode <= d67Pred {
						for delta := -3; delta <= 3; delta++ {
							for fl := range 4 {
								c.angleDelta = delta
								c.edgeFilter, c.smooth = fl&1 != 0, fl&2 != 0
								runIntraCase(t, rng, s, orig, work, c)
								n++
							}
						}
						continue
					}
					c.angleDelta = rng.IntN(7) - 3
					c.edgeFilter, c.smooth = rng.IntN(2) == 0, rng.IntN(2) == 0
					runIntraCase(t, rng, s, orig, work, c)
					n++
				}
				for fm := range 5 {
					c.useFilterIntra, c.filterIntraMode = true, fm
					c.mode = rng.IntN(paethPred + 1)
					c.angleDelta = rng.IntN(7) - 3
					c.plane = 0
					if rep == reps-1 && fm == 0 {
						c.plane = 1
					}
					runIntraCase(t, rng, s, orig, work, c)
					n++
				}
			}
		}
	}
	t.Logf("%d-bit: %d cases", bitDepth, n)
}

func TestIntraAgainstSpec(t *testing.T) {
	t.Run("8", func(t *testing.T) { testIntraAgainstSpec[uint8](t, 8) })
	t.Run("10", func(t *testing.T) { testIntraAgainstSpec[uint16](t, 10) })
	t.Run("12", func(t *testing.T) { testIntraAgainstSpec[uint16](t, 12) })
}

// TestIntraDirectionalDav1d checks that following the spec gives the output
// of dav1d's directional predictors, frame edges included.
func testIntraDirectionalDav1d[T pixel](t *testing.T, bitDepth int) {
	rng := rand.New(rand.NewPCG(uint64(bitDepth), 2))
	orig := make([]T, intraTestStride*intraTestH)
	work := make([]T, len(orig))
	s := new(intraScratch)
	for txSz := range txSizesAll {
		w, h := int(txWidth[txSz]), int(txHeight[txSz])
		for range 3 {
			intraTestPlane(rng, orig, bitDepth)
			copy(work, orig)
			for mode := vPred; mode <= d67Pred; mode++ {
				for delta := -3; delta <= 3; delta++ {
					for fl := range 4 {
						avail := rng.IntN(16)
						p := intraParams{
							log2W:            int(txWidthLog2[txSz]),
							log2H:            int(txHeightLog2[txSz]),
							haveLeft:         avail&1 != 0,
							haveAbove:        avail&2 != 0,
							mode:             mode,
							angleDelta:       delta,
							enableEdgeFilter: fl&1 != 0,
							smoothNeighbour:  fl&2 != 0,
							bitDepth:         bitDepth,
						}
						p.x, p.y = 4*rng.IntN(17), 4*rng.IntN(17)
						if p.haveLeft && p.x == 0 {
							p.x = 4
						}
						if p.haveAbove && p.y == 0 {
							p.y = 4
						}
						frameW := p.x + 4*(1+rng.IntN(2*w/4+2))
						frameH := p.y + 4*(1+rng.IntN(2*h/4+2))
						if rng.IntN(2) == 0 {
							frameW, frameH = 4096, 4096
						}
						p.maxX, p.maxY = frameW-1, frameH-1
						tr, bl := avail&4 != 0, avail&8 != 0
						p.haveAboveRight = p.haveAbove && p.x+w < frameW && tr
						p.haveBelowLeft = p.haveLeft && p.y+h < frameH && bl
						want := intraDav1dDirectional(func(r, k int) int { return int(orig[r*intraTestStride+k]) },
							p.x, p.y, w, h, frameW, frameH, p.haveLeft, p.haveAbove, tr, bl,
							mode, delta, p.smoothNeighbour, p.enableEdgeFilter, bitDepth)
						predictIntra(s, work, intraTestStride, &p)
						checkIntraBlock(t, orig, work, p.x, p.y, want,
							fmt.Sprintf("bd=%d tx=%d mode=%d delta=%d avail=%04b edge=%v smooth=%v x=%d y=%d frame=%dx%d",
								bitDepth, txSz, mode, delta, avail, p.enableEdgeFilter, p.smoothNeighbour, p.x, p.y, frameW, frameH))
					}
				}
			}
		}
	}
}

func TestIntraDirectionalDav1d(t *testing.T) {
	t.Run("8", func(t *testing.T) { testIntraDirectionalDav1d[uint8](t, 8) })
	t.Run("10", func(t *testing.T) { testIntraDirectionalDav1d[uint16](t, 10) })
	t.Run("12", func(t *testing.T) { testIntraDirectionalDav1d[uint16](t, 12) })
}

func TestIntraSimple(t *testing.T) {
	s := new(intraScratch)
	const stride = 160
	plane := make([]uint16, stride*160)
	for _, bd := range []int{8, 10, 12} {
		for txSz := range txSizesAll {
			w, h := int(txWidth[txSz]), int(txHeight[txSz])
			for i := range plane {
				plane[i] = uint16(i*7) & (1<<bd - 1)
			}
			p := intraParams{x: 8, y: 8, log2W: int(txWidthLog2[txSz]), log2H: int(txHeightLog2[txSz]),
				maxX: 4095, maxY: 4095, haveLeft: true, haveAbove: true, bitDepth: bd, enableEdgeFilter: true}
			at := func(r, k int) uint16 { return plane[(p.y+r)*stride+p.x+k] }
			block := func(f func(r, k int) uint16, what string) {
				t.Helper()
				for r := range h {
					for k := range w {
						if got, want := at(r, k), f(r, k); got != want {
							t.Fatalf("bd=%d tx=%d %s: (%d,%d) = %d, want %d", bd, txSz, what, k, r, got, want)
						}
					}
				}
			}

			p.mode = vPred
			predictIntra(s, plane, stride, &p)
			block(func(r, k int) uint16 { return plane[(p.y-1)*stride+p.x+k] }, "V_PRED")
			p.mode = hPred
			predictIntra(s, plane, stride, &p)
			block(func(r, k int) uint16 { return plane[(p.y+r)*stride+p.x-1] }, "H_PRED")

			c := uint16(1<<(bd-1) + 37)
			for k := -1; k < 2*w; k++ {
				plane[(p.y-1)*stride+p.x+k] = c
			}
			for r := range 2 * h {
				plane[(p.y+r)*stride+p.x-1] = c
			}
			for _, m := range []int{dcPred, smoothPred, smoothVPred, smoothHPred, paethPred, d45Pred, d135Pred, d203Pred} {
				p.mode = m
				predictIntra(s, plane, stride, &p)
				block(func(r, k int) uint16 { return c }, fmt.Sprintf("mode %d on constant edges", m))
			}
			p.useFilterIntra = true
			predictIntra(s, plane, stride, &p)
			block(func(r, k int) uint16 { return c }, "filter intra on constant edges")
			p.useFilterIntra = false

			p.haveLeft, p.haveAbove, p.mode = false, false, dcPred
			predictIntra(s, plane, stride, &p)
			block(func(r, k int) uint16 { return 1 << (bd - 1) }, "DC_PRED without edges")
			p.mode = paethPred
			predictIntra(s, plane, stride, &p)
			block(func(r, k int) uint16 { return 1 << (bd - 1) }, "PAETH_PRED without edges")
			p.mode = vPred
			predictIntra(s, plane, stride, &p)
			block(func(r, k int) uint16 { return 1<<(bd-1) - 1 }, "V_PRED without edges")
			p.mode = hPred
			predictIntra(s, plane, stride, &p)
			block(func(r, k int) uint16 { return 1<<(bd-1) + 1 }, "H_PRED without edges")
		}
	}
}

// intraSpecCfl is a literal transcription of the predict chroma from luma
// process (spec 7.11.5); it returns the new chroma samples of the block.
func intraSpecCfl(ops intraSpecOps, lumaFrame, chromaFrame func(r, c int) int, startX, startY, txSz,
	subX, subY, MaxLumaW, MaxLumaH, alpha int) [][]int {
	w := int(txWidth[txSz])
	h := int(txHeight[txSz])
	L := make([][]int, h)
	lumaAvg := 0
	for i := 0; i < h; i++ {
		L[i] = make([]int, w)
		lumaY := (startY + i) << subY
		lumaY = min(lumaY, MaxLumaH-(1<<subY))
		for j := 0; j < w; j++ {
			lumaX := (startX + j) << subX
			lumaX = min(lumaX, MaxLumaW-(1<<subX))
			t := 0
			for dy := 0; dy <= subY; dy += 1 {
				for dx := 0; dx <= subX; dx += 1 {
					t += lumaFrame(lumaY+dy, lumaX+dx)
				}
			}
			v := t << (3 - subX - subY)
			L[i][j] = v
			lumaAvg += v
		}
	}
	lumaAvg = ops.Round2(lumaAvg, int(txWidthLog2[txSz])+int(txHeightLog2[txSz]))
	out := make([][]int, h)
	for i := 0; i < h; i++ {
		out[i] = make([]int, w)
		for j := 0; j < w; j++ {
			dc := chromaFrame(startY+i, startX+j)
			scaledLuma := ops.Round2Signed(alpha*(L[i][j]-lumaAvg), 6)
			out[i][j] = ops.Clip1(dc + scaledLuma)
		}
	}
	return out
}

func testCflAgainstSpec[T pixel](t *testing.T, bitDepth int) {
	rng := rand.New(rand.NewPCG(uint64(bitDepth), 3))
	luma := make([]T, intraTestStride*intraTestH)
	orig := make([]T, len(luma))
	work := make([]T, len(luma))
	s := new(intraScratch)
	ops := intraSpecOps{BitDepth: bitDepth}
	for txSz := range txSizesAll {
		w, h := int(txWidth[txSz]), int(txHeight[txSz])
		if w > 32 || h > 32 {
			continue
		}
		for _, sub := range [][2]int{{0, 0}, {1, 0}, {1, 1}} {
			for range 40 {
				intraTestPlane(rng, luma, bitDepth)
				intraTestPlane(rng, orig, bitDepth)
				copy(work, orig)
				c := cflParams{
					startX: 4 * rng.IntN(9), startY: 4 * rng.IntN(9), txSz: txSz,
					subX: sub[0], subY: sub[1], alpha: rng.IntN(33) - 16, bitDepth: bitDepth,
				}
				fullW, fullH := (c.startX+w)<<c.subX, (c.startY+h)<<c.subY
				c.maxLumaW, c.maxLumaH = fullW, fullH
				if rng.IntN(2) == 0 {
					c.maxLumaW = (c.startX << c.subX) + 4*(1+rng.IntN((fullW-(c.startX<<c.subX))/4))
					c.maxLumaH = (c.startY << c.subY) + 4*(1+rng.IntN((fullH-(c.startY<<c.subY))/4))
				}
				want := intraSpecCfl(ops,
					func(r, k int) int { return int(luma[r*intraTestStride+k]) },
					func(r, k int) int { return int(orig[r*intraTestStride+k]) },
					c.startX, c.startY, txSz, c.subX, c.subY, c.maxLumaW, c.maxLumaH, c.alpha)
				predictCfl(s, work, intraTestStride, luma, intraTestStride, &c)
				checkIntraBlock(t, orig, work, c.startX, c.startY, want, fmt.Sprintf("cfl %+v", c))
			}
		}
	}
}

func TestCflAgainstSpec(t *testing.T) {
	t.Run("8", func(t *testing.T) { testCflAgainstSpec[uint8](t, 8) })
	t.Run("10", func(t *testing.T) { testCflAgainstSpec[uint16](t, 10) })
	t.Run("12", func(t *testing.T) { testCflAgainstSpec[uint16](t, 12) })
}

func TestPalette(t *testing.T) {
	rng := rand.New(rand.NewPCG(4, 4))
	const mapStride = 64
	colorMap := make([]uint8, mapStride*64)
	orig := make([]uint16, intraTestStride*intraTestH)
	work := make([]uint16, len(orig))
	for txSz := range txSizesAll {
		w, h := int(txWidth[txSz]), int(txHeight[txSz])
		for range 20 {
			var palette [8]uint16
			n := 2 + rng.IntN(7)
			for i := range n {
				palette[i] = uint16(rng.IntN(1 << 12))
			}
			for i := range colorMap {
				colorMap[i] = uint8(rng.IntN(n))
			}
			intraTestPlane(rng, orig, 12)
			copy(work, orig)
			startX, startY := 4*rng.IntN(20), 4*rng.IntN(20)
			x, y := rng.IntN((64-w)/4+1), rng.IntN((64-h)/4+1)
			want := make([][]int, h)
			for i := range want {
				want[i] = make([]int, w)
				for j := range want[i] {
					want[i][j] = int(palette[colorMap[(y*4+i)*mapStride+x*4+j]])
				}
			}
			predictPalette(work, intraTestStride, startX, startY, txSz, &palette, colorMap, mapStride, x, y)
			checkIntraBlock(t, orig, work, startX, startY, want, fmt.Sprintf("palette tx=%d", txSz))
		}
	}
}

func TestIntraNoAlloc(t *testing.T) {
	s := new(intraScratch)
	plane := make([]uint8, intraTestStride*intraTestH)
	p := intraParams{x: 64, y: 64, log2W: 4, log2H: 3, maxX: 4095, maxY: 4095, haveLeft: true,
		haveAbove: true, haveAboveRight: true, mode: d67Pred, angleDelta: -2, enableEdgeFilter: true, bitDepth: 8}
	c := cflParams{startX: 8, startY: 8, txSz: tx16x8, subX: 1, subY: 1, maxLumaW: 64, maxLumaH: 64, alpha: 5, bitDepth: 8}
	var palette [8]uint16
	colorMap := make([]uint8, 64*64)
	allocs := testing.AllocsPerRun(10, func() {
		for m := dcPred; m <= paethPred; m++ {
			p.mode = m
			predictIntra(s, plane, intraTestStride, &p)
		}
		predictCfl(s, plane, intraTestStride, plane, intraTestStride, &c)
		predictPalette(plane, intraTestStride, 8, 8, tx16x16, &palette, colorMap, 64, 0, 0)
	})
	if allocs != 0 {
		t.Fatalf("%v allocations per run", allocs)
	}
}
