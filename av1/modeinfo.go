package av1

import "math/bits"

var intraModeContext = [13]uint8{0, 1, 2, 3, 4, 4, 4, 4, 3, 0, 1, 2, 0}

var compoundModeCtxMap = [3][5]uint8{{0, 1, 1, 1, 1}, {1, 2, 3, 4, 4}, {4, 4, 5, 6, 7}}

// intraFrameModeInfo is intra_frame_mode_info (5.11.7).
func (t *tileDec[T]) intraFrameModeInfo() {
	f := t.f
	b := &t.b
	h := f.h
	if h.Seg.PreSkip {
		t.intraSegmentID()
	}
	t.readSkip()
	if !h.Seg.PreSkip {
		t.intraSegmentID()
	}
	t.readCdef()
	t.readDeltaQIndex()
	t.readDeltaLF()
	t.readDeltas = false
	if h.AllowIntrabc {
		b.useIntrabc = t.s.bool(&t.cdf.intrabc) != 0
	}
	if b.useIntrabc {
		b.isInter = true
		b.yMode, b.uvMode = dcPred, dcPred
		b.motionMode = motionSimple
		b.compoundType = compoundAverage
		b.interp = [2]int{FilterBilinear, FilterBilinear}
		t.findMvStack(false)
		t.assignMv(false)
		return
	}
	above, left := dcPred, dcPred
	if b.availU {
		above = int(f.block(b.miRow-1, b.miCol).yMode)
	}
	if b.availL {
		left = int(f.block(b.miRow, b.miCol-1).yMode)
	}
	b.yMode = t.s.symbol(t.cdf.intraFrameYMode[intraModeContext[above]][intraModeContext[left]][:])
	t.intraAngleInfoY()
	if b.hasChroma {
		t.readUVMode()
	}
	t.paletteAndFilterIntra()
}

func (t *tileDec[T]) paletteAndFilterIntra() {
	b := &t.b
	bw, bh := 4*b.bw4, 4*b.bh4
	if b.miSize >= block8x8 && bw <= 64 && bh <= 64 && t.f.h.AllowScreenContentTools {
		t.paletteModeInfo()
	}
	t.filterIntraModeInfo()
}

func (t *tileDec[T]) readUVMode() {
	b := &t.b
	cflAllowed := false
	if b.lossless && t.f.planeResidualSize(b.miSize, 1) == block4x4 {
		cflAllowed = true
	} else if !b.lossless && max(b.bw4, b.bh4) <= 8 {
		cflAllowed = true
	}
	if cflAllowed {
		b.uvMode = t.s.symbol(t.cdf.uvModeCfl[b.yMode][:])
	} else {
		b.uvMode = t.s.symbol(t.cdf.uvModeCflNo[b.yMode][:])
	}
	if b.uvMode == uvCflPred {
		t.readCflAlphas()
	}
	t.intraAngleInfoUV()
}

func isDirectional(mode int) bool { return mode >= vPred && mode <= d67Pred }

func (t *tileDec[T]) intraAngleInfoY() {
	b := &t.b
	if b.miSize >= block8x8 && isDirectional(b.yMode) {
		b.angleDeltaY = t.s.symbol(t.cdf.angleDelta[b.yMode-vPred][:]) - 3
	}
}

func (t *tileDec[T]) intraAngleInfoUV() {
	b := &t.b
	if b.miSize >= block8x8 && isDirectional(b.uvMode) {
		b.angleDeltaUV = t.s.symbol(t.cdf.angleDelta[b.uvMode-vPred][:]) - 3
	}
}

// readCflAlphas is read_cfl_alphas (5.11.45).
func (t *tileDec[T]) readCflAlphas() {
	b := &t.b
	signs := t.s.symbol(t.cdf.cflSign[:])
	signU := (signs + 1) / 3
	signV := (signs + 1) % 3
	if signU != 0 {
		b.cflAlphaU = 1 + t.s.symbol(t.cdf.cflAlpha[(signU-1)*3+signV][:])
		if signU == 1 {
			b.cflAlphaU = -b.cflAlphaU
		}
	}
	if signV != 0 {
		b.cflAlphaV = 1 + t.s.symbol(t.cdf.cflAlpha[(signV-1)*3+signU][:])
		if signV == 1 {
			b.cflAlphaV = -b.cflAlphaV
		}
	}
}

// intraSegmentID is intra_segment_id (5.11.8).
func (t *tileDec[T]) intraSegmentID() {
	if t.f.h.Seg.Enabled {
		t.readSegmentID()
	} else {
		t.b.segID = 0
	}
	t.b.lossless = t.f.h.Lossless[t.b.segID]
}

// readSegmentID is read_segment_id (5.11.9).
func (t *tileDec[T]) readSegmentID() {
	f := t.f
	b := &t.b
	prevUL, prevU, prevL := -1, -1, -1
	if b.availU && b.availL {
		prevUL = int(f.block(b.miRow-1, b.miCol-1).segID)
	}
	if b.availU {
		prevU = int(f.block(b.miRow-1, b.miCol).segID)
	}
	if b.availL {
		prevL = int(f.block(b.miRow, b.miCol-1).segID)
	}
	var pred int
	switch {
	case prevU == -1:
		pred = max(prevL, 0)
	case prevL == -1:
		pred = prevU
	case prevUL == prevU:
		pred = prevU
	default:
		pred = prevL
	}
	if b.skip {
		b.segID = pred
		return
	}
	ctx := 0
	switch {
	case prevUL < 0:
	case prevUL == prevU && prevUL == prevL:
		ctx = 2
	case prevUL == prevU || prevUL == prevL || prevU == prevL:
		ctx = 1
	}
	v := t.s.symbol(t.cdf.segmentID[ctx][:])
	last := f.h.Seg.LastActiveSegID
	b.segID = negDeinterleave(v, pred, last+1)
	// dav1d takes segment 0 for an id past the last active one or out
	// of range.
	if last >= 0 && b.segID > last || b.segID < 0 || b.segID >= maxSegments {
		b.segID = 0
	}
}

func negDeinterleave(diff, ref, max int) int {
	if ref == 0 {
		return diff
	}
	if ref >= max-1 {
		return max - diff - 1
	}
	if 2*ref < max {
		if diff <= 2*ref {
			if diff&1 != 0 {
				return ref + (diff+1)>>1
			}
			return ref - diff>>1
		}
		return diff
	}
	if diff <= 2*(max-ref-1) {
		if diff&1 != 0 {
			return ref + (diff+1)>>1
		}
		return ref - diff>>1
	}
	return max - (diff + 1)
}

// readSkipMode is read_skip_mode (5.11.10).
func (t *tileDec[T]) readSkipMode() {
	f := t.f
	b := &t.b
	if t.segFeatureActive(SegLvlSkip) || t.segFeatureActive(SegLvlRefFrame) || t.segFeatureActive(SegLvlGlobalMv) ||
		!f.h.SkipModePresent || b.bw4 < 2 || b.bh4 < 2 {
		return
	}
	ctx := 0
	if b.availU && f.block(b.miRow-1, b.miCol).skipMode {
		ctx++
	}
	if b.availL && f.block(b.miRow, b.miCol-1).skipMode {
		ctx++
	}
	b.skipMode = t.s.bool(&t.cdf.skipMode[ctx]) != 0
}

// readSkip is read_skip (5.11.11).
func (t *tileDec[T]) readSkip() {
	f := t.f
	b := &t.b
	if f.h.Seg.PreSkip && t.segFeatureActive(SegLvlSkip) {
		b.skip = true
		return
	}
	ctx := 0
	if b.availU && f.block(b.miRow-1, b.miCol).skip {
		ctx++
	}
	if b.availL && f.block(b.miRow, b.miCol-1).skip {
		ctx++
	}
	b.skip = t.s.bool(&t.cdf.skip[ctx]) != 0
}

// readCdef is read_cdef (5.11.56).
func (t *tileDec[T]) readCdef() {
	f := t.f
	b := &t.b
	h := f.h
	if b.skip || h.CodedLossless || !f.seq.EnableCdef || h.AllowIntrabc {
		return
	}
	i := f.cdefIndex(b.miRow, b.miCol)
	if f.cdefIdx[i] != -1 {
		return
	}
	v := int8(t.s.literal(h.Cdef.Bits))
	r0, c0 := b.miRow&^15, b.miCol&^15
	for r := r0; r < r0+b.bh4; r += 16 {
		for c := c0; c < c0+b.bw4; c += 16 {
			f.cdefIdx[f.cdefIndex(r, c)] = v
		}
	}
}

// readDeltaQIndex is read_delta_qindex (5.11.12).
func (t *tileDec[T]) readDeltaQIndex() {
	f := t.f
	b := &t.b
	if b.miSize == f.sbSize && b.skip || !t.readDeltas {
		return
	}
	abs := t.s.symbol(t.cdf.deltaQ[:])
	if abs == 3 {
		n := t.s.literal(3) + 1
		abs = t.s.literal(n) + 1<<n + 1
	}
	if abs != 0 {
		if t.s.literal(1) != 0 {
			abs = -abs
		}
		t.currentQIndex = min(max(t.currentQIndex+abs<<f.h.DeltaQRes, 1), 255)
	}
}

// readDeltaLF is read_delta_lf (5.11.13).
func (t *tileDec[T]) readDeltaLF() {
	f := t.f
	b := &t.b
	h := f.h
	if b.miSize == f.sbSize && b.skip || !t.readDeltas || !h.DeltaLfPresent {
		return
	}
	n := 1
	if h.DeltaLfMulti {
		n = 2
		if f.numPlanes > 1 {
			n = 4
		}
	}
	for i := range n {
		cdf := t.cdf.deltaLF[:]
		if h.DeltaLfMulti {
			cdf = t.cdf.deltaLFMulti[i][:]
		}
		abs := t.s.symbol(cdf)
		if abs == 3 {
			k := t.s.literal(3) + 1
			abs = t.s.literal(k) + 1<<k + 1
		}
		if abs != 0 {
			if t.s.literal(1) != 0 {
				abs = -abs
			}
			t.deltaLF[i] = min(max(t.deltaLF[i]+abs<<h.DeltaLfRes, -63), 63)
		}
	}
}

// interFrameModeInfo is inter_frame_mode_info (5.11.18).
func (t *tileDec[T]) interFrameModeInfo() {
	f := t.f
	b := &t.b
	b.leftRefFrame = [2]int{refIntra, refNone}
	b.aboveRefFrame = [2]int{refIntra, refNone}
	if b.availL {
		l := f.block(b.miRow, b.miCol-1)
		b.leftRefFrame = [2]int{int(l.refFrame[0]), int(l.refFrame[1])}
	}
	if b.availU {
		a := f.block(b.miRow-1, b.miCol)
		b.aboveRefFrame = [2]int{int(a.refFrame[0]), int(a.refFrame[1])}
	}
	b.leftIntra = b.leftRefFrame[0] <= refIntra
	b.aboveIntra = b.aboveRefFrame[0] <= refIntra
	b.leftSingle = b.leftRefFrame[1] <= refIntra
	b.aboveSingle = b.aboveRefFrame[1] <= refIntra
	t.interSegmentID(true)
	t.readSkipMode()
	if b.skipMode {
		b.skip = true
	} else {
		t.readSkip()
	}
	if !f.h.Seg.PreSkip {
		t.interSegmentID(false)
	}
	b.lossless = f.h.Lossless[b.segID]
	t.readCdef()
	t.readDeltaQIndex()
	t.readDeltaLF()
	t.readDeltas = false
	t.readIsInter()
	if b.isInter {
		t.interBlockModeInfo()
	} else {
		t.intraBlockModeInfo()
	}
}

// interSegmentID is inter_segment_id (5.11.19).
func (t *tileDec[T]) interSegmentID(preSkip bool) {
	f := t.f
	b := &t.b
	s := &f.h.Seg
	if !s.Enabled {
		b.segID = 0
		return
	}
	pred := t.predictedSegmentID()
	if !s.UpdateMap {
		b.segID = pred
		return
	}
	if preSkip && !s.PreSkip {
		b.segID = 0
		return
	}
	if !preSkip {
		if b.skip {
			t.setSegPred(0)
			t.readSegmentID()
			return
		}
	}
	if s.TemporalUpdate {
		ctx := f.leftSegPred[b.miRow] + f.aboveSegPred[b.miCol]
		p := t.s.bool(&t.cdf.segmentIDPred[ctx])
		if p != 0 {
			b.segID = pred
		} else {
			t.readSegmentID()
		}
		t.setSegPred(uint8(p))
		return
	}
	t.readSegmentID()
}

func (t *tileDec[T]) setSegPred(v uint8) {
	f := t.f
	b := &t.b
	for i := range b.bw4 {
		f.aboveSegPred[b.miCol+i] = v
	}
	for i := range b.bh4 {
		f.leftSegPred[b.miRow+i] = v
	}
}

// predictedSegmentID is get_segment_id (5.11.21).
func (t *tileDec[T]) predictedSegmentID() int {
	f := t.f
	b := &t.b
	if f.prevSegIDs == nil {
		return 0
	}
	xMis := min(f.miCols-b.miCol, b.bw4)
	yMis := min(f.miRows-b.miRow, b.bh4)
	seg := 7
	for y := range yMis {
		row := f.prevSegIDs[(b.miRow+y)*f.miCols+b.miCol:]
		for x := range xMis {
			seg = min(seg, int(row[x]))
		}
	}
	return seg
}

// readIsInter is read_is_inter (5.11.20).
func (t *tileDec[T]) readIsInter() {
	b := &t.b
	s := &t.f.h.Seg
	switch {
	case b.skipMode:
		b.isInter = true
	case t.segFeatureActive(SegLvlRefFrame):
		b.isInter = s.FeatureData[b.segID][SegLvlRefFrame] != IntraFrame
	case t.segFeatureActive(SegLvlGlobalMv):
		b.isInter = true
	default:
		ctx := 0
		switch {
		case b.availU && b.availL:
			if b.leftIntra && b.aboveIntra {
				ctx = 3
			} else if b.leftIntra || b.aboveIntra {
				ctx = 1
			}
		case b.availU:
			if b.aboveIntra {
				ctx = 2
			}
		case b.availL:
			if b.leftIntra {
				ctx = 2
			}
		}
		b.isInter = t.s.bool(&t.cdf.isInter[ctx]) != 0
	}
}

// intraBlockModeInfo is intra_block_mode_info (5.11.22).
func (t *tileDec[T]) intraBlockModeInfo() {
	b := &t.b
	b.refFrame = [2]int{refIntra, refNone}
	b.yMode = t.s.symbol(t.cdf.yMode[sizeGroup[b.miSize]][:])
	t.intraAngleInfoY()
	if b.hasChroma {
		t.readUVMode()
	}
	t.paletteAndFilterIntra()
}

// interBlockModeInfo is inter_block_mode_info (5.11.23).
func (t *tileDec[T]) interBlockModeInfo() {
	f := t.f
	b := &t.b
	h := f.h
	t.readRefFrames()
	isCompound := b.refFrame[1] > refIntra
	t.findMvStack(isCompound)
	ms := &t.mvs
	switch {
	case b.skipMode:
		b.yMode = nearestNearestMv
	case t.segFeatureActive(SegLvlSkip) || t.segFeatureActive(SegLvlGlobalMv):
		b.yMode = globalMv
	case isCompound:
		ctx := compoundModeCtxMap[ms.refMvContext>>1][min(ms.newMvContext, 4)]
		b.yMode = nearestNearestMv + t.s.symbol(t.cdf.compoundMode[ctx][:])
	default:
		if t.s.bool(&t.cdf.newMv[ms.newMvContext]) == 0 {
			b.yMode = newMv
		} else if t.s.bool(&t.cdf.zeroMv[ms.zeroMvContext]) == 0 {
			b.yMode = globalMv
		} else if t.s.bool(&t.cdf.refMv[ms.refMvContext]) == 0 {
			b.yMode = nearestMv
		} else {
			b.yMode = nearMv
		}
	}
	b.refMvIdx = 0
	if b.yMode == newMv || b.yMode == newNewMv {
		for idx := range 2 {
			if ms.numMvFound > idx+1 {
				if t.s.bool(&t.cdf.drlMode[ms.drlCtxStack[idx]]) == 0 {
					b.refMvIdx = idx
					break
				}
				b.refMvIdx = idx + 1
			}
		}
	} else if b.yMode == nearMv || b.yMode == nearNearMv || b.yMode == nearNewMv || b.yMode == newNearMv {
		b.refMvIdx = 1
		for idx := 1; idx < 3; idx++ {
			if ms.numMvFound > idx+1 {
				if t.s.bool(&t.cdf.drlMode[ms.drlCtxStack[idx]]) == 0 {
					b.refMvIdx = idx
					break
				}
				b.refMvIdx = idx + 1
			}
		}
	}
	t.assignMv(isCompound)
	t.readInterintraMode(isCompound)
	t.readMotionMode(isCompound)
	t.readCompoundType(isCompound)
	if h.InterpFilter == FilterSwitchable {
		n := 1
		if f.seq.EnableDualFilter {
			n = 2
		}
		for dir := range n {
			if t.needsInterpFilter() {
				b.interp[dir] = t.s.symbol(t.cdf.interpFilter[t.interpFilterCtx(dir)][:])
			} else {
				b.interp[dir] = 0
			}
		}
		if n == 1 {
			b.interp[1] = b.interp[0]
		}
	} else {
		b.interp = [2]int{h.InterpFilter, h.InterpFilter}
	}
}

func (t *tileDec[T]) needsInterpFilter() bool {
	b := &t.b
	h := t.f.h
	large := min(b.bw4, b.bh4) >= 2
	switch {
	case b.skipMode || b.motionMode == motionLocalWarp:
		return false
	case large && b.yMode == globalMv:
		return h.GM[b.refFrame[0]].Type == Translation
	case large && b.yMode == globalGlobalMv:
		return h.GM[b.refFrame[0]].Type == Translation || h.GM[b.refFrame[1]].Type == Translation
	}
	return true
}

func (t *tileDec[T]) interpFilterCtx(dir int) int {
	f := t.f
	b := &t.b
	ctx := (dir & 1) * 2
	if b.refFrame[1] > refIntra {
		ctx++
	}
	ctx *= 4
	leftType, aboveType := 3, 3
	if b.availL {
		l := f.block(b.miRow, b.miCol-1)
		if int(l.refFrame[0]) == b.refFrame[0] || int(l.refFrame[1]) == b.refFrame[0] {
			leftType = int(l.interp[dir])
		}
	}
	if b.availU {
		a := f.block(b.miRow-1, b.miCol)
		if int(a.refFrame[0]) == b.refFrame[0] || int(a.refFrame[1]) == b.refFrame[0] {
			aboveType = int(a.interp[dir])
		}
	}
	switch {
	case leftType == aboveType:
		ctx += leftType
	case leftType == 3:
		ctx += aboveType
	case aboveType == 3:
		ctx += leftType
	default:
		ctx += 3
	}
	return ctx
}

// filterIntraModeInfo is filter_intra_mode_info (5.11.24).
func (t *tileDec[T]) filterIntraModeInfo() {
	b := &t.b
	if t.f.seq.EnableFilterIntra && b.yMode == dcPred && b.paletteSizeY == 0 && max(b.bw4, b.bh4) <= 8 {
		b.useFilterIntra = t.s.bool(&t.cdf.filterIntra[b.miSize]) != 0
		if b.useFilterIntra {
			b.filterIntraMode = t.s.symbol(t.cdf.filterIntraMode[:])
		}
	}
}

func (t *tileDec[T]) countRefs(frameType int) int {
	b := &t.b
	c := 0
	if b.availU {
		if b.aboveRefFrame[0] == frameType {
			c++
		}
		if b.aboveRefFrame[1] == frameType {
			c++
		}
	}
	if b.availL {
		if b.leftRefFrame[0] == frameType {
			c++
		}
		if b.leftRefFrame[1] == frameType {
			c++
		}
	}
	return c
}

func refCountCtx(c0, c1 int) int {
	if c0 < c1 {
		return 0
	}
	if c0 == c1 {
		return 1
	}
	return 2
}

func checkBackward(ref int) bool { return ref >= BwdrefFrame && ref <= AltrefFrame }

func (t *tileDec[T]) compModeCtx() int {
	b := &t.b
	bw := func(ref int) int {
		if checkBackward(ref) {
			return 1
		}
		return 0
	}
	switch {
	case b.availU && b.availL:
		switch {
		case b.aboveSingle && b.leftSingle:
			return bw(b.aboveRefFrame[0]) ^ bw(b.leftRefFrame[0])
		case b.aboveSingle:
			if checkBackward(b.aboveRefFrame[0]) || b.aboveIntra {
				return 3
			}
			return 2
		case b.leftSingle:
			if checkBackward(b.leftRefFrame[0]) || b.leftIntra {
				return 3
			}
			return 2
		}
		return 4
	case b.availU:
		if b.aboveSingle {
			return bw(b.aboveRefFrame[0])
		}
		return 3
	case b.availL:
		if b.leftSingle {
			return bw(b.leftRefFrame[0])
		}
		return 3
	}
	return 1
}

func sameDir(r0, r1 int) bool { return (r0 >= BwdrefFrame) == (r1 >= BwdrefFrame) }

func (t *tileDec[T]) compRefTypeCtx() int {
	b := &t.b
	above0, above1 := b.aboveRefFrame[0], b.aboveRefFrame[1]
	left0, left1 := b.leftRefFrame[0], b.leftRefFrame[1]
	aboveCompInter := b.availU && !b.aboveIntra && !b.aboveSingle
	leftCompInter := b.availL && !b.leftIntra && !b.leftSingle
	aboveUniComp := aboveCompInter && sameDir(above0, above1)
	leftUniComp := leftCompInter && sameDir(left0, left1)
	bi := func(v bool) int {
		if v {
			return 1
		}
		return 0
	}
	switch {
	case b.availU && !b.aboveIntra && b.availL && !b.leftIntra:
		samedir := bi(sameDir(above0, left0))
		switch {
		case !aboveCompInter && !leftCompInter:
			return 1 + 2*samedir
		case !aboveCompInter:
			if !leftUniComp {
				return 1
			}
			return 3 + samedir
		case !leftCompInter:
			if !aboveUniComp {
				return 1
			}
			return 3 + samedir
		}
		switch {
		case !aboveUniComp && !leftUniComp:
			return 0
		case !aboveUniComp || !leftUniComp:
			return 2
		}
		return 3 + bi((above0 == BwdrefFrame) == (left0 == BwdrefFrame))
	case b.availU && b.availL:
		switch {
		case aboveCompInter:
			return 1 + 2*bi(aboveUniComp)
		case leftCompInter:
			return 1 + 2*bi(leftUniComp)
		}
		return 2
	case aboveCompInter:
		return 4 * bi(aboveUniComp)
	case leftCompInter:
		return 4 * bi(leftUniComp)
	}
	return 2
}

// readRefFrames is read_ref_frames (5.11.25).
func (t *tileDec[T]) readRefFrames() {
	f := t.f
	b := &t.b
	h := f.h
	switch {
	case b.skipMode:
		b.refFrame = [2]int{h.SkipModeFrame[0], h.SkipModeFrame[1]}
		return
	case t.segFeatureActive(SegLvlRefFrame):
		b.refFrame = [2]int{h.Seg.FeatureData[b.segID][SegLvlRefFrame], refNone}
		return
	case t.segFeatureActive(SegLvlSkip) || t.segFeatureActive(SegLvlGlobalMv):
		b.refFrame = [2]int{LastFrame, refNone}
		return
	}
	last12 := t.countRefs(LastFrame) + t.countRefs(Last2Frame)
	last3Gold := t.countRefs(Last3Frame) + t.countRefs(GoldenFrame)
	compRefCtx := refCountCtx(last12, last3Gold)
	compRefP1Ctx := refCountCtx(t.countRefs(LastFrame), t.countRefs(Last2Frame))
	compRefP2Ctx := refCountCtx(t.countRefs(Last3Frame), t.countRefs(GoldenFrame))
	brfarf2 := t.countRefs(BwdrefFrame) + t.countRefs(Altref2Frame)
	compBwdCtx := refCountCtx(brfarf2, t.countRefs(AltrefFrame))
	compBwdP1Ctx := refCountCtx(t.countRefs(BwdrefFrame), t.countRefs(Altref2Frame))
	singleP1Ctx := refCountCtx(last12+last3Gold, brfarf2+t.countRefs(AltrefFrame))
	compound := false
	if h.ReferenceSelect && min(b.bw4, b.bh4) >= 2 {
		compound = t.s.bool(&t.cdf.compMode[t.compModeCtx()]) != 0
	}
	if compound {
		if t.s.bool(&t.cdf.compRefType[t.compRefTypeCtx()]) == 0 {
			if t.s.bool(&t.cdf.uniCompRef[singleP1Ctx][0]) != 0 {
				b.refFrame = [2]int{BwdrefFrame, AltrefFrame}
			} else {
				ctx1 := refCountCtx(t.countRefs(Last2Frame), last3Gold)
				if t.s.bool(&t.cdf.uniCompRef[ctx1][1]) != 0 {
					if t.s.bool(&t.cdf.uniCompRef[compRefP2Ctx][2]) != 0 {
						b.refFrame = [2]int{LastFrame, GoldenFrame}
					} else {
						b.refFrame = [2]int{LastFrame, Last3Frame}
					}
				} else {
					b.refFrame = [2]int{LastFrame, Last2Frame}
				}
			}
			return
		}
		if t.s.bool(&t.cdf.compRef[compRefCtx][0]) == 0 {
			if t.s.bool(&t.cdf.compRef[compRefP1Ctx][1]) != 0 {
				b.refFrame[0] = Last2Frame
			} else {
				b.refFrame[0] = LastFrame
			}
		} else {
			if t.s.bool(&t.cdf.compRef[compRefP2Ctx][2]) != 0 {
				b.refFrame[0] = GoldenFrame
			} else {
				b.refFrame[0] = Last3Frame
			}
		}
		if t.s.bool(&t.cdf.compBwdRef[compBwdCtx][0]) == 0 {
			if t.s.bool(&t.cdf.compBwdRef[compBwdP1Ctx][1]) != 0 {
				b.refFrame[1] = Altref2Frame
			} else {
				b.refFrame[1] = BwdrefFrame
			}
		} else {
			b.refFrame[1] = AltrefFrame
		}
		return
	}
	b.refFrame[1] = refNone
	if t.s.bool(&t.cdf.singleRef[singleP1Ctx][0]) != 0 {
		if t.s.bool(&t.cdf.singleRef[compBwdCtx][1]) == 0 {
			if t.s.bool(&t.cdf.singleRef[compBwdP1Ctx][5]) != 0 {
				b.refFrame[0] = Altref2Frame
			} else {
				b.refFrame[0] = BwdrefFrame
			}
		} else {
			b.refFrame[0] = AltrefFrame
		}
		return
	}
	if t.s.bool(&t.cdf.singleRef[compRefCtx][2]) != 0 {
		if t.s.bool(&t.cdf.singleRef[compRefP2Ctx][4]) != 0 {
			b.refFrame[0] = GoldenFrame
		} else {
			b.refFrame[0] = Last3Frame
		}
	} else {
		if t.s.bool(&t.cdf.singleRef[compRefP1Ctx][3]) != 0 {
			b.refFrame[0] = Last2Frame
		} else {
			b.refFrame[0] = LastFrame
		}
	}
}

func getMode(yMode, refList int) int {
	if refList == 0 {
		switch {
		case yMode < nearestNearestMv:
			return yMode
		case yMode == newNewMv || yMode == newNearestMv || yMode == newNearMv:
			return newMv
		case yMode == nearestNearestMv || yMode == nearestNewMv:
			return nearestMv
		case yMode == nearNearMv || yMode == nearNewMv:
			return nearMv
		}
		return globalMv
	}
	switch yMode {
	case newNewMv, nearestNewMv, nearNewMv:
		return newMv
	case nearestNearestMv, newNearestMv:
		return nearestMv
	case nearNearMv, newNearMv:
		return nearMv
	}
	return globalMv
}

// assignMv is assign_mv (5.11.26).
func (t *tileDec[T]) assignMv(isCompound bool) {
	f := t.f
	b := &t.b
	ms := &t.mvs
	n := 1
	if isCompound {
		n = 2
	}
	for i := range n {
		compMode := newMv
		if !b.useIntrabc {
			compMode = getMode(b.yMode, i)
		}
		switch {
		case b.useIntrabc:
			b.predMv[0] = ms.refStackMv[0][0]
			if b.predMv[0] == (mvec{}) {
				b.predMv[0] = ms.refStackMv[1][0]
			}
			if b.predMv[0] == (mvec{}) {
				sb4 := int(num4x4BlocksHigh[f.sbSize])
				if b.miRow-sb4 < t.miRowStart {
					b.predMv[0] = mvec{0, int32(-(sb4*4 + 256) * 8)}
				} else {
					b.predMv[0] = mvec{int32(-(sb4 * 4 * 8)), 0}
				}
			}
		case compMode == globalMv:
			b.predMv[i] = ms.globalMvs[i]
		default:
			pos := b.refMvIdx
			if compMode == nearestMv {
				pos = 0
			}
			if compMode == newMv && ms.numMvFound <= 1 {
				pos = 0
			}
			b.predMv[i] = ms.refStackMv[pos][i]
		}
		if compMode == newMv {
			t.readMv(i)
		} else {
			b.mv[i] = b.predMv[i]
		}
	}
}

// readMv is read_mv (5.11.32).
func (t *tileDec[T]) readMv(ref int) {
	b := &t.b
	ctx := 0
	if b.useIntrabc {
		ctx = 1
	}
	c := &t.cdf.mv[ctx]
	var diff mvec
	joint := t.s.symbol(c.joint[:])
	if joint == 2 || joint == 3 {
		diff[0] = int32(t.readMvComponent(&c.comp[0]))
	}
	if joint == 1 || joint == 3 {
		diff[1] = int32(t.readMvComponent(&c.comp[1]))
	}
	b.mv[ref] = mvec{b.predMv[ref][0] + diff[0], b.predMv[ref][1] + diff[1]}
}

// readMvComponent is read_mv_component (5.11.33).
func (t *tileDec[T]) readMvComponent(c *mvCompCdfs) int {
	h := t.f.h
	sign := t.s.bool(&c.sign)
	class := t.s.symbol(c.class[:])
	var mag int
	if class == 0 {
		bit := t.s.bool(&c.class0Bit)
		fr, hp := 3, 1
		if !h.ForceIntegerMv {
			fr = t.s.symbol(c.class0Fr[bit][:])
		}
		if h.AllowHighPrecisionMv {
			hp = t.s.bool(&c.class0Hp)
		}
		mag = (bit<<3 | fr<<1 | hp) + 1
	} else {
		d := 0
		for i := range class {
			d |= t.s.bool(&c.bits[i]) << i
		}
		mag = 2 << (class + 2)
		fr, hp := 3, 1
		if !h.ForceIntegerMv {
			fr = t.s.symbol(c.fr[:])
		}
		if h.AllowHighPrecisionMv {
			hp = t.s.bool(&c.hp)
		}
		mag += (d<<3 | fr<<1 | hp) + 1
	}
	if sign != 0 {
		return -mag
	}
	return mag
}

// readMotionMode is read_motion_mode (5.11.27).
func (t *tileDec[T]) readMotionMode(isCompound bool) {
	f := t.f
	b := &t.b
	h := f.h
	b.motionMode = motionSimple
	if b.skipMode || !h.IsMotionModeSwitchable || min(b.bw4, b.bh4) < 2 {
		return
	}
	if !h.ForceIntegerMv && (b.yMode == globalMv || b.yMode == globalGlobalMv) && h.GM[b.refFrame[0]].Type > Translation {
		return
	}
	if isCompound || b.refFrame[1] == refIntra || !t.hasOverlappableCandidates() {
		return
	}
	t.findWarpSamples()
	if h.ForceIntegerMv || t.mvs.numSamples == 0 || !h.AllowWarpedMotion || f.isScaled(b.refFrame[0]) {
		if t.s.bool(&t.cdf.useObmc[b.miSize]) != 0 {
			b.motionMode = motionObmc
		}
		return
	}
	b.motionMode = t.s.symbol(t.cdf.motionMode[b.miSize][:])
}

// readInterintraMode is read_interintra_mode (5.11.28).
func (t *tileDec[T]) readInterintraMode(isCompound bool) {
	b := &t.b
	if b.skipMode || !t.f.seq.EnableInterintraCompound || isCompound || b.miSize < block8x8 || b.miSize > block32x32 {
		return
	}
	ctx := sizeGroup[b.miSize] - 1
	b.interintra = t.s.bool(&t.cdf.interIntra[ctx]) != 0
	if !b.interintra {
		return
	}
	b.interintraMode = t.s.symbol(t.cdf.interIntraMode[ctx][:])
	b.refFrame[1] = refIntra
	b.angleDeltaY, b.angleDeltaUV = 0, 0
	b.useFilterIntra = false
	b.wedgeInterintra = t.s.bool(&t.cdf.wedgeInterIntra[b.miSize]) != 0
	if b.wedgeInterintra {
		b.wedgeIndex = t.s.symbol(t.cdf.wedgeIndex[b.miSize][:])
		b.wedgeSign = 0
	}
}

// readCompoundType is read_compound_type (5.11.29).
func (t *tileDec[T]) readCompoundType(isCompound bool) {
	f := t.f
	b := &t.b
	b.compGroupIdx = 0
	b.compoundIdx = 1
	if b.skipMode {
		b.compoundType = compoundAverage
		return
	}
	if !isCompound {
		switch {
		case b.interintra && b.wedgeInterintra:
			b.compoundType = compoundWedge
		case b.interintra:
			b.compoundType = compoundIntra
		default:
			b.compoundType = compoundAverage
		}
		return
	}
	n := wedgeBits[b.miSize]
	if f.seq.EnableMaskedCompound {
		b.compGroupIdx = t.s.bool(&t.cdf.compGroupIdx[t.compGroupIdxCtx()])
	}
	if b.compGroupIdx == 0 {
		if f.seq.EnableJntComp {
			b.compoundIdx = t.s.bool(&t.cdf.compoundIdx[t.compoundIdxCtx()])
			if b.compoundIdx != 0 {
				b.compoundType = compoundAverage
			} else {
				b.compoundType = compoundDistance
			}
		} else {
			b.compoundType = compoundAverage
		}
	} else if n == 0 {
		b.compoundType = compoundDiffwtd
	} else {
		b.compoundType = t.s.bool(&t.cdf.compoundType[b.miSize])
	}
	switch b.compoundType {
	case compoundWedge:
		b.wedgeIndex = t.s.symbol(t.cdf.wedgeIndex[b.miSize][:])
		b.wedgeSign = t.s.literal(1)
	case compoundDiffwtd:
		b.maskType = t.s.literal(1)
	}
}

func (t *tileDec[T]) compGroupIdxCtx() int {
	f := t.f
	b := &t.b
	ctx := 0
	if b.availU {
		if !b.aboveSingle {
			ctx += int(f.block(b.miRow-1, b.miCol).compGroupIdx)
		} else if b.aboveRefFrame[0] == AltrefFrame {
			ctx += 3
		}
	}
	if b.availL {
		if !b.leftSingle {
			ctx += int(f.block(b.miRow, b.miCol-1).compGroupIdx)
		} else if b.leftRefFrame[0] == AltrefFrame {
			ctx += 3
		}
	}
	return min(5, ctx)
}

func (t *tileDec[T]) compoundIdxCtx() int {
	f := t.f
	b := &t.b
	h := f.h
	fwd := abs(f.seq.RelDist(h.OrderHints[b.refFrame[0]], h.OrderHint))
	bck := abs(f.seq.RelDist(h.OrderHints[b.refFrame[1]], h.OrderHint))
	ctx := 0
	if fwd == bck {
		ctx = 3
	}
	if b.availU {
		if !b.aboveSingle {
			ctx += int(f.block(b.miRow-1, b.miCol).compoundIdx)
		} else if b.aboveRefFrame[0] == AltrefFrame {
			ctx++
		}
	}
	if b.availL {
		if !b.leftSingle {
			ctx += int(f.block(b.miRow, b.miCol-1).compoundIdx)
		} else if b.leftRefFrame[0] == AltrefFrame {
			ctx++
		}
	}
	return ctx
}

// paletteModeInfo is palette_mode_info (5.11.46).
func (t *tileDec[T]) paletteModeInfo() {
	f := t.f
	b := &t.b
	bd := f.bitDepth
	bsizeCtx := int(miWidthLog2[b.miSize]+miHeightLog2[b.miSize]) - 2
	if b.yMode == dcPred {
		ctx := 0
		if b.availU && f.block(b.miRow-1, b.miCol).paletteSize[0] > 0 {
			ctx++
		}
		if b.availL && f.block(b.miRow, b.miCol-1).paletteSize[0] > 0 {
			ctx++
		}
		if t.s.bool(&t.cdf.paletteYMode[bsizeCtx][ctx]) != 0 {
			b.paletteSizeY = t.s.symbol(t.cdf.paletteYSize[bsizeCtx][:]) + 2
			t.readPalette(0, b.paletteY[:b.paletteSizeY], bd)
		}
	}
	if b.hasChroma && b.uvMode == dcPred {
		ctx := 0
		if b.paletteSizeY > 0 {
			ctx = 1
		}
		if t.s.bool(&t.cdf.paletteUVMode[ctx]) != 0 {
			b.paletteSizeUV = t.s.symbol(t.cdf.paletteUVSize[bsizeCtx][:]) + 2
			n := b.paletteSizeUV
			t.readPalette(1, b.paletteU[:n], bd)
			if t.s.literal(1) != 0 {
				minBits := bd - 4
				maxVal := 1 << bd
				bitsV := minBits + t.s.literal(2)
				b.paletteV[0] = uint16(t.s.literal(bd))
				for idx := 1; idx < n; idx++ {
					d := t.s.literal(bitsV)
					if d != 0 && t.s.literal(1) != 0 {
						d = -d
					}
					val := int(b.paletteV[idx-1]) + d
					if val < 0 {
						val += maxVal
					}
					if val >= maxVal {
						val -= maxVal
					}
					b.paletteV[idx] = uint16(min(max(val, 0), maxVal-1))
				}
			} else {
				for idx := range n {
					b.paletteV[idx] = uint16(t.s.literal(bd))
				}
			}
		}
	}
}

// readPalette reads the colors of the Y (plane 0) or U palette.
func (t *tileDec[T]) readPalette(plane int, colors []uint16, bd int) {
	var cache [16]uint16
	cacheN := t.paletteCache(plane, &cache)
	n := len(colors)
	idx := 0
	for i := 0; i < cacheN && idx < n; i++ {
		if t.s.literal(1) != 0 {
			colors[idx] = cache[i]
			idx++
		}
	}
	if idx < n {
		colors[idx] = uint16(t.s.literal(bd))
		idx++
	}
	paletteBits := 0
	if idx < n {
		paletteBits = bd - 3 + t.s.literal(2)
	}
	maxV := 1<<bd - 1
	for ; idx < n; idx++ {
		delta := t.s.literal(paletteBits)
		if plane == 0 {
			delta++
		}
		colors[idx] = uint16(min(int(colors[idx-1])+delta, maxV))
		rng := 1<<bd - int(colors[idx])
		if plane == 0 {
			rng--
		}
		paletteBits = min(paletteBits, ceilLog2(rng))
	}
	sortColors(colors)
}

func ceilLog2(x int) int {
	if x < 2 {
		return 0
	}
	return bits.Len(uint(x - 1))
}

func sortColors(c []uint16) {
	for i := 1; i < len(c); i++ {
		for j := i; j > 0 && c[j] < c[j-1]; j-- {
			c[j], c[j-1] = c[j-1], c[j]
		}
	}
}

// paletteCache is get_palette_cache (5.11.46).
func (t *tileDec[T]) paletteCache(plane int, cache *[16]uint16) int {
	f := t.f
	b := &t.b
	var above, left []uint16
	if (b.miRow*4)%64 != 0 {
		a := f.block(b.miRow-1, b.miCol)
		above = a.paletteColors[plane][:a.paletteSize[plane]]
	}
	if b.availL {
		l := f.block(b.miRow, b.miCol-1)
		left = l.paletteColors[plane][:l.paletteSize[plane]]
	}
	n := 0
	add := func(v uint16) {
		if n == 0 || v != cache[n-1] {
			cache[n] = v
			n++
		}
	}
	ai, li := 0, 0
	for ai < len(above) && li < len(left) {
		ac, lc := above[ai], left[li]
		if lc < ac {
			add(lc)
			li++
		} else {
			add(ac)
			ai++
			if lc == ac {
				li++
			}
		}
	}
	for ; ai < len(above); ai++ {
		add(above[ai])
	}
	for ; li < len(left); li++ {
		add(left[li])
	}
	return n
}
