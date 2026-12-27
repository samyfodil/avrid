package av1

// mvStack is the state of the motion vector prediction processes (7.10.2):
// RefStackMv, WeightStack, NumMvFound, the contexts and the warp samples.
type mvStack struct {
	refStackMv    [8][2]mvec
	weightStack   [8]int
	numMvFound    int
	newMvCount    int
	globalMvs     [2]mvec
	foundMatch    bool
	closeMatches  int
	totalMatches  int
	newMvContext  int
	refMvContext  int
	zeroMvContext int
	drlCtxStack   [8]int

	refIDCount, refDiffCount [2]int
	refIDMvs, refDiffMvs     [2][2]mvec

	numSamples, numSamplesScanned int
	candList                      [8][4]int
}

const refCatLevel = 640

// findMvStack is the find MV stack process (7.10.2).
func (t *tileDec[T]) findMvStack(isCompound bool) {
	f := t.f
	b := &t.b
	ms := &t.mvs
	bw4, bh4 := b.bw4, b.bh4
	ms.numMvFound = 0
	ms.newMvCount = 0
	ms.weightStack = [8]int{}
	ms.globalMvs[0] = t.setupGlobalMv(0)
	if isCompound {
		ms.globalMvs[1] = t.setupGlobalMv(1)
	}
	ms.foundMatch = false
	t.scanRow(-1, isCompound)
	foundAbove := ms.foundMatch
	ms.foundMatch = false
	t.scanCol(-1, isCompound)
	foundLeft := ms.foundMatch
	ms.foundMatch = false
	if max(bw4, bh4) <= 16 {
		t.scanPoint(-1, bw4, isCompound)
	}
	if ms.foundMatch {
		foundAbove = true
	}
	ms.closeMatches = b2i(foundAbove) + b2i(foundLeft)
	numNearest := ms.numMvFound
	numNew := ms.newMvCount
	for i := range numNearest {
		ms.weightStack[i] += refCatLevel
	}
	ms.zeroMvContext = 0
	if f.h.UseRefFrameMvs {
		t.temporalScan(isCompound)
	}
	t.scanPoint(-1, -1, isCompound)
	if ms.foundMatch {
		foundAbove = true
	}
	ms.foundMatch = false
	t.scanRow(-3, isCompound)
	if ms.foundMatch {
		foundAbove = true
	}
	ms.foundMatch = false
	t.scanCol(-3, isCompound)
	if ms.foundMatch {
		foundLeft = true
	}
	ms.foundMatch = false
	if bh4 > 1 {
		t.scanRow(-5, isCompound)
	}
	if ms.foundMatch {
		foundAbove = true
	}
	ms.foundMatch = false
	if bw4 > 1 {
		t.scanCol(-5, isCompound)
	}
	if ms.foundMatch {
		foundLeft = true
	}
	ms.totalMatches = b2i(foundAbove) + b2i(foundLeft)
	ms.sort(0, numNearest, isCompound)
	ms.sort(numNearest, ms.numMvFound, isCompound)
	if ms.numMvFound < 2 {
		t.extraSearch(isCompound)
	}
	t.contextAndClamping(isCompound, numNew)
}

func b2i(v bool) int {
	if v {
		return 1
	}
	return 0
}

// setupGlobalMv is the setup global MV process (7.10.2.1).
func (t *tileDec[T]) setupGlobalMv(refList int) mvec {
	f := t.f
	b := &t.b
	h := f.h
	ref := b.refFrame[refList]
	var mv mvec
	typ := Identity
	if ref != refIntra {
		typ = h.GM[ref].Type
	}
	switch {
	case ref == refIntra || typ == Identity:
	case typ == Translation:
		p := &h.GM[ref].Params
		mv = mvec{p[0] >> (WarpedModelPrecBits - 3), p[1] >> (WarpedModelPrecBits - 3)}
	default:
		p := &h.GM[ref].Params
		x := int64(b.miCol*4 + b.bw4*2 - 1)
		y := int64(b.miRow*4 + b.bh4*2 - 1)
		xc := (int64(p[2])-(1<<WarpedModelPrecBits))*x + int64(p[3])*y + int64(p[0])
		yc := int64(p[4])*x + (int64(p[5])-(1<<WarpedModelPrecBits))*y + int64(p[1])
		if h.AllowHighPrecisionMv {
			mv = mvec{int32(round2Signed64(yc, WarpedModelPrecBits-3)), int32(round2Signed64(xc, WarpedModelPrecBits-3))}
		} else {
			mv = mvec{int32(round2Signed64(yc, WarpedModelPrecBits-2) * 2), int32(round2Signed64(xc, WarpedModelPrecBits-2) * 2)}
		}
	}
	t.lowerMvPrecision(&mv)
	return mv
}

// lowerMvPrecision is the lower precision process (7.10.2.10).
func (t *tileDec[T]) lowerMvPrecision(mv *mvec) {
	h := t.f.h
	if h.AllowHighPrecisionMv {
		return
	}
	for i := range mv {
		if h.ForceIntegerMv {
			a := mv[i]
			if a < 0 {
				a = -a
			}
			aInt := (a + 3) >> 3
			if mv[i] > 0 {
				mv[i] = aInt << 3
			} else {
				mv[i] = -(aInt << 3)
			}
		} else if mv[i]&1 != 0 {
			if mv[i] > 0 {
				mv[i]--
			} else {
				mv[i]++
			}
		}
	}
}

// scanRow is the scan row process (7.10.2.2).
func (t *tileDec[T]) scanRow(deltaRow int, isCompound bool) {
	f := t.f
	b := &t.b
	bw4 := b.bw4
	end4 := min(bw4, f.miCols-b.miCol, 16)
	deltaCol := 0
	useStep16 := bw4 >= 16
	if abs(deltaRow) > 1 {
		deltaRow += b.miRow & 1
		deltaCol = 1 - b.miCol&1
	}
	for i := 0; i < end4; {
		mvRow := b.miRow + deltaRow
		mvCol := b.miCol + deltaCol + i
		if !t.isInside(mvRow, mvCol) {
			break
		}
		l := min(bw4, int(num4x4BlocksWide[f.block(mvRow, mvCol).size]))
		if abs(deltaRow) > 1 {
			l = max(2, l)
		}
		if useStep16 {
			l = max(4, l)
		}
		t.addRefMvCandidate(mvRow, mvCol, isCompound, l*2)
		i += l
	}
}

// scanCol is the scan col process (7.10.2.3).
func (t *tileDec[T]) scanCol(deltaCol int, isCompound bool) {
	f := t.f
	b := &t.b
	bh4 := b.bh4
	end4 := min(bh4, f.miRows-b.miRow, 16)
	deltaRow := 0
	useStep16 := bh4 >= 16
	if abs(deltaCol) > 1 {
		deltaRow = 1 - b.miRow&1
		deltaCol += b.miCol & 1
	}
	for i := 0; i < end4; {
		mvRow := b.miRow + deltaRow + i
		mvCol := b.miCol + deltaCol
		if !t.isInside(mvRow, mvCol) {
			break
		}
		l := min(bh4, int(num4x4BlocksHigh[f.block(mvRow, mvCol).size]))
		if abs(deltaCol) > 1 {
			l = max(2, l)
		}
		if useStep16 {
			l = max(4, l)
		}
		t.addRefMvCandidate(mvRow, mvCol, isCompound, l*2)
		i += l
	}
}

// scanPoint is the scan point process (7.10.2.4).
func (t *tileDec[T]) scanPoint(deltaRow, deltaCol int, isCompound bool) {
	b := &t.b
	mvRow := b.miRow + deltaRow
	mvCol := b.miCol + deltaCol
	if t.isInside(mvRow, mvCol) && t.f.written(mvRow, mvCol) {
		t.addRefMvCandidate(mvRow, mvCol, isCompound, 4)
	}
}

// temporalScan is the temporal scan process (7.10.2.5).
func (t *tileDec[T]) temporalScan(isCompound bool) {
	b := &t.b
	bw4, bh4 := b.bw4, b.bh4
	stepW4 := 2
	if bw4 >= 16 {
		stepW4 = 4
	}
	stepH4 := 2
	if bh4 >= 16 {
		stepH4 = 4
	}
	for dr := 0; dr < min(bh4, 16); dr += stepH4 {
		for dc := 0; dc < min(bw4, 16); dc += stepW4 {
			t.addTplRefMv(dr, dc, isCompound)
		}
	}
	if bh4 >= 2 && bh4 < 16 && bw4 >= 2 && bw4 < 16 {
		pos := [3][2]int{{bh4, -2}, {bh4, bw4}, {bh4 - 2, bw4}}
		for _, p := range pos {
			row := b.miRow&15 + p[0]
			col := b.miCol&15 + p[1]
			if row >= 0 && row < 16 && col >= 0 && col < 16 {
				t.addTplRefMv(p[0], p[1], isCompound)
			}
		}
	}
}

const invalidMv = -1 << 15

// addTplRefMv is the temporal sample process (7.10.2.6).
func (t *tileDec[T]) addTplRefMv(deltaRow, deltaCol int, isCompound bool) {
	f := t.f
	b := &t.b
	ms := &t.mvs
	mvRow := (b.miRow + deltaRow) | 1
	mvCol := (b.miCol + deltaCol) | 1
	if !t.isInside(mvRow, mvCol) {
		return
	}
	x8, y8 := mvCol>>1, mvRow>>1
	if deltaRow == 0 && deltaCol == 0 {
		ms.zeroMvContext = 1
	}
	far := func(a, g mvec) bool {
		return abs(int(a[0]-g[0])) >= 16 || abs(int(a[1]-g[1])) >= 16
	}
	if !isCompound {
		cand := f.motionField(b.refFrame[0], y8, x8)
		if cand[0] == invalidMv {
			return
		}
		t.lowerMvPrecision(&cand)
		if deltaRow == 0 && deltaCol == 0 {
			ms.zeroMvContext = b2i(far(cand, ms.globalMvs[0]))
		}
		idx := 0
		for ; idx < ms.numMvFound; idx++ {
			if cand == ms.refStackMv[idx][0] {
				break
			}
		}
		if idx < ms.numMvFound {
			ms.weightStack[idx] += 2
		} else if ms.numMvFound < 8 {
			ms.refStackMv[ms.numMvFound][0] = cand
			ms.weightStack[ms.numMvFound] = 2
			ms.numMvFound++
		}
		return
	}
	cand0 := f.motionField(b.refFrame[0], y8, x8)
	if cand0[0] == invalidMv {
		return
	}
	cand1 := f.motionField(b.refFrame[1], y8, x8)
	if cand1[0] == invalidMv {
		return
	}
	t.lowerMvPrecision(&cand0)
	t.lowerMvPrecision(&cand1)
	if deltaRow == 0 && deltaCol == 0 {
		ms.zeroMvContext = b2i(far(cand0, ms.globalMvs[0]) || far(cand1, ms.globalMvs[1]))
	}
	idx := 0
	for ; idx < ms.numMvFound; idx++ {
		if cand0 == ms.refStackMv[idx][0] && cand1 == ms.refStackMv[idx][1] {
			break
		}
	}
	if idx < ms.numMvFound {
		ms.weightStack[idx] += 2
	} else if ms.numMvFound < 8 {
		ms.refStackMv[ms.numMvFound] = [2]mvec{cand0, cand1}
		ms.weightStack[ms.numMvFound] = 2
		ms.numMvFound++
	}
}

func hasNewMv(mode int) bool {
	switch mode {
	case newMv, newNewMv, nearNewMv, newNearMv, nearestNewMv, newNearestMv:
		return true
	}
	return false
}

// addRefMvCandidate is the add reference motion vector process (7.10.2.7)
// with the search stack processes (7.10.2.8, 7.10.2.9).
func (t *tileDec[T]) addRefMvCandidate(mvRow, mvCol int, isCompound bool, weight int) {
	f := t.f
	b := &t.b
	ms := &t.mvs
	cand := f.block(mvRow, mvCol)
	if !cand.isInter {
		return
	}
	h := f.h
	candMode := int(cand.yMode)
	isGlobal := candMode == globalMv || candMode == globalGlobalMv
	if !isCompound {
		for candList := range 2 {
			if int(cand.refFrame[candList]) != b.refFrame[0] {
				continue
			}
			large := min(num4x4BlocksWide[cand.size], num4x4BlocksHigh[cand.size]) >= 2
			mv := cand.mv[candList]
			if isGlobal && h.GM[b.refFrame[0]].Type > Translation && large {
				mv = ms.globalMvs[0]
			}
			t.lowerMvPrecision(&mv)
			if hasNewMv(candMode) {
				ms.newMvCount++
			}
			ms.foundMatch = true
			idx := 0
			for ; idx < ms.numMvFound; idx++ {
				if mv == ms.refStackMv[idx][0] {
					break
				}
			}
			if idx < ms.numMvFound {
				ms.weightStack[idx] += weight
			} else if ms.numMvFound < 8 {
				ms.refStackMv[ms.numMvFound][0] = mv
				ms.weightStack[ms.numMvFound] = weight
				ms.numMvFound++
			}
		}
		return
	}
	if int(cand.refFrame[0]) != b.refFrame[0] || int(cand.refFrame[1]) != b.refFrame[1] {
		return
	}
	mvs := cand.mv
	if candMode == globalGlobalMv {
		for l := range 2 {
			if h.GM[b.refFrame[l]].Type > Translation {
				mvs[l] = ms.globalMvs[l]
			}
		}
	}
	t.lowerMvPrecision(&mvs[0])
	t.lowerMvPrecision(&mvs[1])
	ms.foundMatch = true
	idx := 0
	for ; idx < ms.numMvFound; idx++ {
		if mvs == ms.refStackMv[idx] {
			break
		}
	}
	if idx < ms.numMvFound {
		ms.weightStack[idx] += weight
	} else if ms.numMvFound < 8 {
		ms.refStackMv[ms.numMvFound] = mvs
		ms.weightStack[ms.numMvFound] = weight
		ms.numMvFound++
	}
	if hasNewMv(candMode) {
		ms.newMvCount++
	}
}

// sort is the sorting process (7.10.2.11).
func (ms *mvStack) sort(start, end int, isCompound bool) {
	for end > start {
		newEnd := start
		for idx := start + 1; idx < end; idx++ {
			if ms.weightStack[idx-1] < ms.weightStack[idx] {
				ms.weightStack[idx-1], ms.weightStack[idx] = ms.weightStack[idx], ms.weightStack[idx-1]
				n := 1
				if isCompound {
					n = 2
				}
				for l := range n {
					ms.refStackMv[idx-1][l], ms.refStackMv[idx][l] = ms.refStackMv[idx][l], ms.refStackMv[idx-1][l]
				}
				newEnd = idx
			}
		}
		end = newEnd
	}
}

// extraSearch is the extra search process (7.10.2.12).
func (t *tileDec[T]) extraSearch(isCompound bool) {
	f := t.f
	b := &t.b
	ms := &t.mvs
	ms.refIDCount = [2]int{}
	ms.refDiffCount = [2]int{}
	w4 := min(16, b.bw4, f.miCols-b.miCol)
	h4 := min(16, b.bh4, f.miRows-b.miRow)
	num4x4 := min(w4, h4)
	for pass := range 2 {
		for idx := 0; idx < num4x4 && ms.numMvFound < 2; {
			mvRow, mvCol := b.miRow-1, b.miCol+idx
			if pass == 1 {
				mvRow, mvCol = b.miRow+idx, b.miCol-1
			}
			if !t.isInside(mvRow, mvCol) {
				break
			}
			t.addExtraMvCandidate(mvRow, mvCol, isCompound)
			if pass == 0 {
				idx += int(num4x4BlocksWide[f.block(mvRow, mvCol).size])
			} else {
				idx += int(num4x4BlocksHigh[f.block(mvRow, mvCol).size])
			}
		}
	}
	if !isCompound {
		for idx := ms.numMvFound; idx < 2; idx++ {
			ms.refStackMv[idx][0] = ms.globalMvs[0]
		}
		return
	}
	var combined [2][2]mvec
	for l := range 2 {
		n := 0
		for idx := 0; idx < ms.refIDCount[l]; idx++ {
			combined[n][l] = ms.refIDMvs[l][idx]
			n++
		}
		for idx := 0; idx < ms.refDiffCount[l] && n < 2; idx++ {
			combined[n][l] = ms.refDiffMvs[l][idx]
			n++
		}
		for ; n < 2; n++ {
			combined[n][l] = ms.globalMvs[l]
		}
	}
	if ms.numMvFound == 1 {
		if combined[0] == ms.refStackMv[0] {
			ms.refStackMv[1] = combined[1]
		} else {
			ms.refStackMv[1] = combined[0]
		}
		ms.weightStack[1] = 2
		ms.numMvFound++
		return
	}
	for idx := range 2 {
		ms.refStackMv[ms.numMvFound] = combined[idx]
		ms.weightStack[ms.numMvFound] = 2
		ms.numMvFound++
	}
}

// addExtraMvCandidate is the add extra MV candidate process (7.10.2.13).
func (t *tileDec[T]) addExtraMvCandidate(mvRow, mvCol int, isCompound bool) {
	f := t.f
	b := &t.b
	ms := &t.mvs
	h := f.h
	cand := f.block(mvRow, mvCol)
	for candList := range 2 {
		candRef := int(cand.refFrame[candList])
		if candRef <= refIntra {
			continue
		}
		if isCompound {
			for l := range 2 {
				mv := cand.mv[candList]
				if candRef == b.refFrame[l] && ms.refIDCount[l] < 2 {
					ms.refIDMvs[l][ms.refIDCount[l]] = mv
					ms.refIDCount[l]++
				} else if ms.refDiffCount[l] < 2 {
					if h.RefFrameSignBias[candRef] != h.RefFrameSignBias[b.refFrame[l]] {
						mv = mvec{-mv[0], -mv[1]}
					}
					ms.refDiffMvs[l][ms.refDiffCount[l]] = mv
					ms.refDiffCount[l]++
				}
			}
			continue
		}
		mv := cand.mv[candList]
		if h.RefFrameSignBias[candRef] != h.RefFrameSignBias[b.refFrame[0]] {
			mv = mvec{-mv[0], -mv[1]}
		}
		idx := 0
		for ; idx < ms.numMvFound; idx++ {
			if mv == ms.refStackMv[idx][0] {
				break
			}
		}
		if idx == ms.numMvFound {
			ms.refStackMv[idx][0] = mv
			ms.weightStack[idx] = 2
			ms.numMvFound++
		}
	}
}

// contextAndClamping is the context and clamping process (7.10.2.14).
func (t *tileDec[T]) contextAndClamping(isCompound bool, numNew int) {
	b := &t.b
	ms := &t.mvs
	for idx := range ms.numMvFound {
		z := 0
		if idx+1 < ms.numMvFound {
			w0, w1 := ms.weightStack[idx], ms.weightStack[idx+1]
			if w0 >= refCatLevel {
				if w1 < refCatLevel {
					z = 1
				}
			} else {
				z = 2
			}
		}
		ms.drlCtxStack[idx] = z
	}
	n := 1
	if isCompound {
		n = 2
	}
	for l := range n {
		for idx := range ms.numMvFound {
			mv := &ms.refStackMv[idx][l]
			mv[0] = t.clampMvRow(mv[0], 128+b.bh4*4*8)
			mv[1] = t.clampMvCol(mv[1], 128+b.bw4*4*8)
		}
	}
	switch ms.closeMatches {
	case 0:
		ms.newMvContext = min(ms.totalMatches, 1)
		ms.refMvContext = ms.totalMatches
	case 1:
		ms.newMvContext = 3 - min(numNew, 1)
		ms.refMvContext = 2 + ms.totalMatches
	default:
		ms.newMvContext = 5 - min(numNew, 1)
		ms.refMvContext = 5
	}
}

func (t *tileDec[T]) clampMvRow(v int32, border int) int32 {
	f := t.f
	b := &t.b
	toTop := -(b.miRow * 4 * 8)
	toBottom := (f.miRows - b.bh4 - b.miRow) * 4 * 8
	return int32(min(max(int(v), toTop-border), toBottom+border))
}

func (t *tileDec[T]) clampMvCol(v int32, border int) int32 {
	f := t.f
	b := &t.b
	toLeft := -(b.miCol * 4 * 8)
	toRight := (f.miCols - b.bw4 - b.miCol) * 4 * 8
	return int32(min(max(int(v), toLeft-border), toRight+border))
}

// hasOverlappableCandidates is the has overlappable candidates process
// (7.10.3).
func (t *tileDec[T]) hasOverlappableCandidates() bool {
	f := t.f
	b := &t.b
	if b.availU {
		for x4 := b.miCol; x4 < min(f.miCols, b.miCol+b.bw4); x4 += 2 {
			if f.block(b.miRow-1, x4|1).refFrame[0] > refIntra {
				return true
			}
		}
	}
	if b.availL {
		for y4 := b.miRow; y4 < min(f.miRows, b.miRow+b.bh4); y4 += 2 {
			if f.block(y4|1, b.miCol-1).refFrame[0] > refIntra {
				return true
			}
		}
	}
	return false
}

// findWarpSamples is the find warp samples process (7.10.4).
func (t *tileDec[T]) findWarpSamples() {
	f := t.f
	b := &t.b
	ms := &t.mvs
	ms.numSamples, ms.numSamplesScanned = 0, 0
	w4, h4 := b.bw4, b.bh4
	doTopLeft, doTopRight := true, true
	if b.availU {
		srcW := int(num4x4BlocksWide[f.block(b.miRow-1, b.miCol).size])
		if w4 <= srcW {
			colOffset := -(b.miCol & (srcW - 1))
			if colOffset < 0 {
				doTopLeft = false
			}
			if colOffset+srcW > w4 {
				doTopRight = false
			}
			t.addSample(-1, 0)
		} else {
			for i := 0; i < min(w4, f.miCols-b.miCol); {
				srcW := int(num4x4BlocksWide[f.block(b.miRow-1, b.miCol+i).size])
				t.addSample(-1, i)
				i += min(w4, srcW)
			}
		}
	}
	if b.availL {
		srcH := int(num4x4BlocksHigh[f.block(b.miRow, b.miCol-1).size])
		if h4 <= srcH {
			if -(b.miRow & (srcH - 1)) < 0 {
				doTopLeft = false
			}
			t.addSample(0, -1)
		} else {
			for i := 0; i < min(h4, f.miRows-b.miRow); {
				srcH := int(num4x4BlocksHigh[f.block(b.miRow+i, b.miCol-1).size])
				t.addSample(i, -1)
				i += min(h4, srcH)
			}
		}
	}
	if doTopLeft {
		t.addSample(-1, -1)
	}
	if doTopRight && max(w4, h4) <= 16 {
		t.addSample(-1, w4)
	}
	if ms.numSamples == 0 && ms.numSamplesScanned > 0 {
		ms.numSamples = 1
	}
}

// addSample is the add sample process (7.10.4.2).
func (t *tileDec[T]) addSample(deltaRow, deltaCol int) {
	f := t.f
	b := &t.b
	ms := &t.mvs
	if ms.numSamplesScanned >= 8 {
		return
	}
	mvRow := b.miRow + deltaRow
	mvCol := b.miCol + deltaCol
	if !t.isInside(mvRow, mvCol) || !f.written(mvRow, mvCol) {
		return
	}
	cand := f.block(mvRow, mvCol)
	if int(cand.refFrame[0]) != b.refFrame[0] || int(cand.refFrame[1]) != refNone {
		return
	}
	candW4 := int(num4x4BlocksWide[cand.size])
	candH4 := int(num4x4BlocksHigh[cand.size])
	candRow := mvRow &^ (candH4 - 1)
	candCol := mvCol &^ (candW4 - 1)
	midY := candRow*4 + candH4*2 - 1
	midX := candCol*4 + candW4*2 - 1
	threshold := min(max(4*max(b.bw4, b.bh4), 16), 112)
	cmv := f.block(candRow, candCol).mv[0]
	mvDiffRow := abs(int(cmv[0] - b.mv[0][0]))
	mvDiffCol := abs(int(cmv[1] - b.mv[0][1]))
	valid := mvDiffRow+mvDiffCol <= threshold
	ms.numSamplesScanned++
	if !valid && ms.numSamplesScanned > 1 {
		return
	}
	ms.candList[ms.numSamples] = [4]int{midY * 8, midX * 8, midY*8 + int(cmv[0]), midX*8 + int(cmv[1])}
	if valid {
		ms.numSamples++
	}
}
