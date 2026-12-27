package av1

// loopFilter is the loop filter process (7.14) over the whole frame.
func loopFilter[T pixel](f *frameDec[T]) {
	h := f.h
	for plane := range f.numPlanes {
		if plane > 0 && h.LoopFilter.Level[1+plane] == 0 {
			continue
		}
		rowStep, colStep := 1, 1
		if plane > 0 {
			rowStep, colStep = 1<<f.subY, 1<<f.subX
		}
		for pass := range 2 {
			for row := 0; row < f.miRows; row += rowStep {
				for col := 0; col < f.miCols; col += colStep {
					loopFilterEdge(f, plane, pass, row, col)
				}
			}
		}
	}
}

// loopFilterEdge is the edge loop filter process (7.14.2).
func loopFilterEdge[T pixel](f *frameDec[T], plane, pass, row, col int) {
	h := f.h
	subX, subY := 0, 0
	if plane > 0 {
		subX, subY = f.subX, f.subY
	}
	dx, dy := 1, 0
	if pass == 1 {
		dx, dy = 0, 1
	}
	x, y := col*4, row*4
	row |= subY
	col |= subX
	switch {
	case x >= h.FrameWidth, y >= h.FrameHeight:
		return
	case pass == 0 && x == 0, pass == 1 && y == 0:
		return
	}
	xP, yP := x>>subX, y>>subY
	prevRow := row - dy<<subY
	prevCol := col - dx<<subX
	b := f.block(row, col)
	txSz := f.lfTxSize[plane][(row>>subY)*f.miCols+col>>subX]
	planeSize := f.planeResidualSize(int(b.size), plane)
	prevTxSz := f.lfTxSize[plane][(prevRow>>subY)*f.miCols+prevCol>>subX]
	var isBlockEdge, isTxEdge bool
	var baseSize int
	if pass == 0 {
		isBlockEdge = xP%(4*int(num4x4BlocksWide[planeSize])) == 0
		isTxEdge = xP%int(txWidth[txSz]) == 0
		baseSize = int(min(txWidth[prevTxSz], txWidth[txSz]))
	} else {
		isBlockEdge = yP%(4*int(num4x4BlocksHigh[planeSize])) == 0
		isTxEdge = yP%int(txHeight[txSz]) == 0
		baseSize = int(min(txHeight[prevTxSz], txHeight[txSz]))
	}
	if !isTxEdge || !(isBlockEdge || !b.skip || b.refFrame[0] <= refIntra) {
		return
	}
	filterSize := min(16, baseSize)
	if plane > 0 {
		filterSize = min(8, baseSize)
	}
	lvl := f.filterLevel(b, plane, pass)
	if lvl == 0 {
		lvl = f.filterLevel(f.block(prevRow, prevCol), plane, pass)
	}
	if lvl == 0 {
		return
	}
	shift := 0
	sharp := h.LoopFilter.Sharpness
	if sharp > 4 {
		shift = 2
	} else if sharp > 0 {
		shift = 1
	}
	limit := max(1, lvl>>shift)
	if sharp > 0 {
		limit = min(max(lvl>>shift, 1), 9-sharp)
	}
	blimit := 2*(lvl+2) + limit
	thresh := lvl >> 4
	pix, stride := f.cur.plane(plane)
	step := dx + dy*stride
	along := dy + dx*stride
	o := yP*stride + xP
	for i := range 4 {
		filterSample(pix, o+i*along, step, plane, limit, blimit, thresh, filterSize, f.bitDepth)
	}
}

// filterLevel is the adaptive filter strength selection process (7.14.5)
// for the block b, as 7.14.4 derives its inputs.
func (f *frameDec[T]) filterLevel(b *blockInfo, plane, pass int) int {
	h := f.h
	lf := &h.LoopFilter
	i := plane + 1
	if plane == 0 {
		i = pass
	}
	deltaLF := int(b.deltaLF[0])
	if h.DeltaLfMulti {
		deltaLF = int(b.deltaLF[i])
	}
	lvl := min(max(deltaLF+lf.Level[i], 0), 63)
	seg := int(b.segID)
	if h.Seg.Enabled && h.Seg.FeatureEnabled[seg][SegLvlAltLfYV+i] {
		lvl = min(max(lvl+h.Seg.FeatureData[seg][SegLvlAltLfYV+i], 0), 63)
	}
	if lf.DeltaEnabled {
		nShift := lvl >> 5
		ref := int(b.refFrame[0])
		if ref == IntraFrame {
			lvl += lf.RefDeltas[IntraFrame] << nShift
		} else {
			modeType := 0
			if m := int(b.yMode); m >= nearestMv && m != globalMv && m != globalGlobalMv {
				modeType = 1
			}
			lvl += lf.RefDeltas[ref]<<nShift + lf.ModeDeltas[modeType]<<nShift
		}
		lvl = min(max(lvl, 0), 63)
	}
	return lvl
}

// filterSample is the sample filtering process (7.14.6) at o, across the
// edge between o-step and o.
func filterSample[T pixel](p []T, o, step, plane, limit, blimit, thresh, filterSize, bd int) {
	at := func(k int) int { return int(p[o+k*step]) }
	q0, q1, q2, q3 := at(0), at(1), at(2), at(3)
	p0, p1, p2, p3 := at(-1), at(-2), at(-3), at(-4)
	sh := uint(bd - 8)
	threshBd := thresh << sh
	hev := abs(p1-p0) > threshBd || abs(q1-q0) > threshBd
	filterLen := 16
	switch {
	case filterSize == 4:
		filterLen = 4
	case plane != 0:
		filterLen = 6
	case filterSize == 8:
		filterLen = 8
	}
	limitBd := limit << sh
	blimitBd := blimit << sh
	mask := abs(p1-p0) > limitBd || abs(q1-q0) > limitBd || abs(p0-q0)*2+abs(p1-q1)/2 > blimitBd
	if filterLen >= 6 {
		mask = mask || abs(p2-p1) > limitBd || abs(q2-q1) > limitBd
	}
	if filterLen >= 8 {
		mask = mask || abs(p3-p2) > limitBd || abs(q3-q2) > limitBd
	}
	if mask {
		return
	}
	one := 1 << sh
	flat := false
	if filterSize >= 8 {
		flat = !(abs(p1-p0) > one || abs(q1-q0) > one || abs(p2-p0) > one || abs(q2-q0) > one)
		if flat && filterLen >= 8 {
			flat = !(abs(p3-p0) > one || abs(q3-q0) > one)
		}
	}
	flat2 := false
	if filterSize >= 16 {
		flat2 = true
		for k := 4; k <= 6; k++ {
			if abs(at(-1-k)-p0) > one || abs(at(k)-q0) > one {
				flat2 = false
			}
		}
	}
	switch {
	case filterSize == 4 || !flat:
		narrowFilter(p, o, step, hev, bd)
	case filterSize == 8 || !flat2:
		wideFilter(p, o, step, plane, 3)
	default:
		wideFilter(p, o, step, plane, 4)
	}
}

// narrowFilter is the narrow filter process (7.14.6.3).
func narrowFilter[T pixel](p []T, o, step int, hev bool, bd int) {
	lo, hi := -(1 << (bd - 1)), 1<<(bd-1)-1
	c4 := func(v int) int { return min(max(v, lo), hi) }
	off := 0x80 << (bd - 8)
	ps1 := int(p[o-2*step]) - off
	ps0 := int(p[o-step]) - off
	qs0 := int(p[o]) - off
	qs1 := int(p[o+step]) - off
	filter := 0
	if hev {
		filter = c4(ps1 - qs1)
	}
	filter = c4(filter + 3*(qs0-ps0))
	filter1 := c4(filter+4) >> 3
	filter2 := c4(filter+3) >> 3
	p[o] = T(c4(qs0-filter1) + off)
	p[o-step] = T(c4(ps0+filter2) + off)
	if !hev {
		filter = (filter1 + 1) >> 1
		p[o+step] = T(c4(qs1-filter) + off)
		p[o-2*step] = T(c4(ps1+filter) + off)
	}
}

// wideFilter is the wide filter process (7.14.6.4).
func wideFilter[T pixel](p []T, o, step, plane, log2Size int) {
	n := 6
	switch {
	case log2Size == 4:
	case plane == 0:
		n = 3
	default:
		n = 2
	}
	n2 := 1
	if log2Size == 3 && plane == 0 {
		n2 = 0
	}
	var in [14]int
	for k := -(n + 1); k < n+1; k++ {
		in[k+7] = int(p[o+k*step])
	}
	// The taps are 1 from -n to n and 2 from -n2 to n2, so each output
	// is the sum of a window over the clamped samples, slid along, plus
	// the samples by it.
	s := 0
	for j := -n; j <= n; j++ {
		s += in[max(j-n, -(n+1))+7]
	}
	var out [12]int
	for i := -n; i < n; i++ {
		t := s + in[i+7]
		if n2 == 1 {
			t += in[i+6] + in[i+8]
		}
		out[i+6] = (t + 1<<(log2Size-1)) >> log2Size
		s += in[min(i+n+1, n)+7] - in[max(i-n, -(n+1))+7]
	}
	for i := -n; i < n; i++ {
		p[o+i*step] = T(out[i+6])
	}
}
