package av1

import "github.com/samyfodil/avrid/kern"

// predictIntra is predict_intra: the intra prediction process (7.11.2) of
// the block at (x, y) of plane, for the transform blocks of intra blocks
// and the inter-intra prediction of inter blocks.
func (t *tileDec[T]) predictIntra(plane, x, y int, haveLeft, haveAbove, haveAboveRight, haveBelowLeft bool, mode, log2W, log2H int) {
	f := t.f
	b := &t.b
	p := &t.ip
	subX, subY := 0, 0
	if plane > 0 {
		subX, subY = f.subX, f.subY
	}
	p.x, p.y = x, y
	p.log2W, p.log2H = log2W, log2H
	p.maxX = (f.miCols*4)>>subX - 1
	p.maxY = (f.miRows*4)>>subY - 1
	p.haveLeft, p.haveAbove = haveLeft, haveAbove
	p.haveAboveRight, p.haveBelowLeft = haveAboveRight, haveBelowLeft
	p.mode = mode
	p.angleDelta = 0
	p.useFilterIntra = false
	if !b.isInter {
		p.angleDelta = b.angleDeltaY
		if plane > 0 {
			p.angleDelta = b.angleDeltaUV
		}
		p.useFilterIntra = plane == 0 && b.useFilterIntra
		p.filterIntraMode = b.filterIntraMode
	}
	p.enableEdgeFilter = f.seq.EnableIntraEdgeFilter
	p.smoothNeighbour = p.enableEdgeFilter && t.filterType(plane)
	p.bitDepth = f.bitDepth
	pix, stride := f.cur.plane(plane)
	predictIntra(&t.is, pix, stride, p)
}

// filterType is get_filter_type (7.11.2.8).
func (t *tileDec[T]) filterType(plane int) bool {
	f := t.f
	b := &t.b
	availU, availL := b.availU, b.availL
	if plane > 0 {
		availU, availL = b.availUChroma, b.availLChroma
	}
	if availU {
		r, c := b.miRow-1, b.miCol
		if plane > 0 {
			if f.subX == 1 && b.miCol&1 == 0 {
				c++
			}
			if f.subY == 1 && b.miRow&1 == 1 {
				r--
			}
		}
		if f.isSmooth(r, c, plane) {
			return true
		}
	}
	if availL {
		r, c := b.miRow, b.miCol-1
		if plane > 0 {
			if f.subX == 1 && b.miCol&1 == 1 {
				c--
			}
			if f.subY == 1 && b.miRow&1 == 0 {
				r++
			}
		}
		return f.isSmooth(r, c, plane)
	}
	return false
}

func (f *frameDec[T]) isSmooth(r, c, plane int) bool {
	b := f.block(r, c)
	mode := int(b.yMode)
	if plane > 0 {
		if b.refFrame[0] > refIntra {
			return false
		}
		mode = int(b.uvMode)
	}
	return mode == smoothPred || mode == smoothVPred || mode == smoothHPred
}

// predictPalette is predict_palette (7.11.4).
func (t *tileDec[T]) predictPalette(plane, startX, startY, x, y, txSz int) {
	b := &t.b
	pal, m := &b.paletteY, t.colorMapY[:]
	switch plane {
	case 1:
		pal, m = &b.paletteU, t.colorMapUV[:]
	case 2:
		pal, m = &b.paletteV, t.colorMapUV[:]
	}
	pix, stride := t.f.cur.plane(plane)
	predictPalette(pix, stride, startX, startY, txSz, pal, m, t.mapStride[min(plane, 1)], x, y)
}

// predictCfl is predict_chroma_from_luma (7.11.5).
func (t *tileDec[T]) predictCfl(plane, startX, startY, txSz int) {
	f := t.f
	b := &t.b
	c := &t.cp
	c.startX, c.startY = startX, startY
	c.txSz = txSz
	c.subX, c.subY = f.subX, f.subY
	c.maxLumaW, c.maxLumaH = b.maxLumaW, b.maxLumaH
	c.alpha = b.cflAlphaU
	if plane == 2 {
		c.alpha = b.cflAlphaV
	}
	c.bitDepth = f.bitDepth
	pix, stride := f.cur.plane(plane)
	luma, lumaStride := f.cur.plane(0)
	predictCfl(&t.is, pix, stride, luma, lumaStride, c)
}

// computePrediction is compute_prediction (5.11.33) for inter blocks;
// intra blocks predict per transform block.
func (t *tileDec[T]) computePrediction() error {
	f := t.f
	b := &t.b
	if !b.isInter {
		return nil
	}
	sbMask := 15
	if f.seq.Use128 {
		sbMask = 31
	}
	sbRow, sbCol := b.miRow&sbMask, b.miCol&sbMask
	planes := 1
	if b.hasChroma {
		planes = f.numPlanes
	}
	for plane := range planes {
		planeSz := f.planeResidualSize(b.miSize, plane)
		num4x4W := int(num4x4BlocksWide[planeSz])
		num4x4H := int(num4x4BlocksHigh[planeSz])
		subX, subY := 0, 0
		if plane > 0 {
			subX, subY = f.subX, f.subY
		}
		baseX := (b.miCol >> subX) * 4
		baseY := (b.miRow >> subY) * 4
		candRow := (b.miRow >> subY) << subY
		candCol := (b.miCol >> subX) << subX
		if b.refFrame[1] == refIntra {
			mode := [...]int{dcPred, vPred, hPred, smoothPred}[b.interintraMode]
			availL, availU := b.availL, b.availU
			if plane > 0 {
				availL, availU = b.availLChroma, b.availUChroma
			}
			bd := &t.blockDecoded[plane]
			t.predictIntra(plane, baseX, baseY, availL, availU,
				bd[sbRow>>subY][sbCol>>subX+num4x4W+1], bd[sbRow>>subY+num4x4H+1][sbCol>>subX], mode,
				2+int(miWidthLog2[planeSz]), 2+int(miHeightLog2[planeSz]))
		}
		predW := 4 * int(num4x4BlocksWide[b.miSize]) >> subX
		predH := 4 * int(num4x4BlocksHigh[b.miSize]) >> subY
		someUseIntra := false
		for r := candRow; r < min(candRow+num4x4H<<subY, f.miRows); r++ {
			for c := candCol; c < min(candCol+num4x4W<<subX, f.miCols); c++ {
				if f.block(r, c).refFrame[0] == refIntra {
					someUseIntra = true
				}
			}
		}
		if someUseIntra {
			predW, predH = num4x4W*4, num4x4H*4
			candRow, candCol = b.miRow, b.miCol
		}
		r := 0
		for y := 0; y < num4x4H*4; y += predH {
			c := 0
			for x := 0; x < num4x4W*4; x += predW {
				if err := t.predictInter(plane, baseX+x, baseY+y, predW, predH, candRow+r, candCol+c); err != nil {
					return err
				}
				c++
			}
			r++
		}
	}
	return nil
}

// refPlane gives the plane of reference refFrame that inter prediction
// reads, with its scaling (7.11.3.1 steps 9 to 11).
func (t *tileDec[T]) refPlane(plane, refFrame int, rp *refPlane[T]) *mvScale {
	f := t.f
	subX, subY := 0, 0
	if plane > 0 {
		subX, subY = f.subX, f.subY
	}
	if t.b.useIntrabc {
		rp.pix, rp.stride = f.cur.plane(plane)
		rp.lastX = (f.miCols*4)>>subX - 1
		rp.lastY = (f.miRows*4)>>subY - 1
		return &unscaled
	}
	r := f.refs[refFrame-LastFrame]
	rp.pix, rp.stride = r.plane(plane)
	rp.lastX = (r.w+subX)>>subX - 1
	rp.lastY = (r.h+subY)>>subY - 1
	return &f.scale[refFrame-LastFrame]
}

var unscaled = mvScale{xScale: 1 << 14, yScale: 1 << 14, stepX: 1 << 10, stepY: 1 << 10}

// The ways predictInter blends its predictions into the frame.
const (
	blendPut = iota
	blendAvg
	blendDistance
	blendInterIntra
	blendMask
)

// mcSource gives the samples dav1d's put and prep functions read for the
// w×h block at (x0, y0) of rp: the plane itself where the block and the
// three samples before and four after it on each side lie inside it, else
// a copy of them in t.emu with the edges repeated, as emu_edge_c makes.
func (t *tileDec[T]) mcSource(rp *refPlane[T], x0, y0, w, h int) (src []byte, so, ss int) {
	if x0 >= 3 && y0 >= 3 && x0+w+3 <= rp.lastX && y0+h+3 <= rp.lastY {
		return asBytes(rp.pix), y0*rp.stride + x0, rp.stride
	}
	es := w + 7
	x := x0 - 3
	cs := min(max(-x, 0), es)
	ce := max(min(rp.lastX+1-x, es), cs)
	for r := range h + 7 {
		row := rp.pix[mcClip3(0, rp.lastY, y0-3+r)*rp.stride:][:rp.lastX+1]
		e := t.emu[r*es : r*es+es]
		for c := range e[:cs] {
			e[c] = row[0]
		}
		if cs < ce {
			copy(e[cs:ce], row[x+cs:])
		}
		for c := ce; c < es; c++ {
			e[c] = row[rp.lastX]
		}
	}
	return asBytes(t.emu[:]), 3*es + 3, es
}

// predictInter is predict_inter: the inter prediction process (7.11.3.1).
func (t *tileDec[T]) predictInter(plane, x, y, w, h, candRow, candCol int) error {
	f := t.f
	b := &t.b
	hdr := f.h
	cand := f.block(candRow, candCol)
	isCompound := cand.refFrame[1] > refIntra
	bd := f.bitDepth
	rnd := newInterRound(isCompound, bd)
	if plane == 0 && b.motionMode == motionLocalWarp {
		params, ok := warpEstimation(t.mvs.candList[:t.mvs.numSamples], b.miRow, b.miCol, b.miSize, int(b.mv[0][0]), int(b.mv[0][1]))
		t.localValid = ok
		if ok {
			t.localWarp, t.localValid = newWarpModel(&params)
		}
	}
	subX, subY := 0, 0
	if plane > 0 {
		subX, subY = f.subX, f.subY
	}
	isGlobal := b.yMode == globalMv || b.yMode == globalGlobalMv
	n := 1
	if isCompound {
		n = 2
	}
	isInterIntra := b.refFrame[1] == refIntra
	blend := blendMask
	switch {
	case !isCompound && !isInterIntra:
		blend = blendPut
	case b.compoundType == compoundAverage:
		blend = blendAvg
	case b.compoundType == compoundDistance:
		blend = blendDistance
	case isInterIntra:
		blend = blendInterIntra
	}
	// 8-bit blocks of unscaled references that do not warp take dav1d's
	// put and prep functions, which give the same.
	fast := bytePixels[T]() && (blend == blendPut || isCompound && (blend == blendAvg || blend == blendDistance))
	var models [2]*warpModel
	var rps [2]refPlane[T]
	var scs [2]*mvScale
	for refList := range n {
		refFrame := int(cand.refFrame[refList])
		var model *warpModel
		switch {
		case w < 8 || h < 8 || hdr.ForceIntegerMv:
		case b.motionMode == motionLocalWarp && t.localValid:
			model = &t.localWarp
		case isGlobal && hdr.GM[refFrame].Type > Translation && !f.isScaled(refFrame):
			m, ok := newWarpModel(&hdr.GM[refFrame].Params)
			if ok {
				t.globalWarp[refList] = m
				model = &t.globalWarp[refList]
			}
		}
		models[refList] = model
		scs[refList] = t.refPlane(plane, refFrame, &rps[refList])
		if model != nil || scs[refList].stepX != 1<<10 || scs[refList].stepY != 1<<10 {
			fast = false
		}
	}
	pix, stride := f.cur.plane(plane)
	if fast {
		dst := asBytes(pix)
		fx, fy := int(cand.interp[1]), int(cand.interp[0])
		if w <= 4 {
			fx = reducedFilter(fx)
		}
		if h <= 4 {
			fy = reducedFilter(fy)
		}
		for refList := range n {
			mv := cand.mv[refList]
			sx, sy := scs[refList].start(x, y, subX, subY, int(mv[0]), int(mv[1]))
			src, so, ss := t.mcSource(&rps[refList], sx>>10, sy>>10, w, h)
			mx, my := (sx>>6)&15, (sy>>6)&15
			if blend == blendPut {
				kern.AV1Put(dst, y*stride+x, stride, src, so, ss, w, h, mx, my, fx, fy, t.ms.mid[:])
			} else {
				kern.AV1Prep(t.tmp[refList][:w*h], src, so, ss, w, h, mx, my, fx, fy, t.ms.mid[:])
			}
		}
		switch blend {
		case blendAvg:
			kern.AV1Avg(dst, y*stride+x, stride, t.tmp[0][:w*h], t.tmp[1][:w*h], w, h)
		case blendDistance:
			fwd, _ := distanceWeights(relDist(f.seq, hdr.OrderHints[cand.refFrame[0]], hdr.OrderHint),
				relDist(f.seq, hdr.OrderHints[cand.refFrame[1]], hdr.OrderHint))
			kern.AV1WAvg(dst, y*stride+x, stride, t.tmp[0][:w*h], t.tmp[1][:w*h], w, h, fwd)
		}
	} else {
		for refList := range n {
			pred := t.preds[refList][:w*h]
			if m := models[refList]; m != nil {
				warpPredict(pred, w, h, &rps[refList], m, x, y, subX, subY, rnd)
				continue
			}
			mv := cand.mv[refList]
			sc := scs[refList]
			sx, sy := sc.start(x, y, subX, subY, int(mv[0]), int(mv[1]))
			blockInterPrediction(&t.ms, pred, &rps[refList], sx, sy, sc.stepX, sc.stepY, w, h, int(cand.interp[1]), int(cand.interp[0]), rnd)
		}
		dst := pix[y*stride+x:]
		p0, p1 := t.preds[0][:w*h], t.preds[1][:w*h]
		switch blend {
		case blendPut:
			putInterPred(dst, stride, p0, w, h, bd)
		case blendAvg:
			putInterAvg(dst, stride, p0, p1, w, h, rnd, bd)
		case blendDistance:
			fwd, bck := distanceWeights(relDist(f.seq, hdr.OrderHints[cand.refFrame[0]], hdr.OrderHint),
				relDist(f.seq, hdr.OrderHints[cand.refFrame[1]], hdr.OrderHint))
			putInterDistance(dst, stride, p0, p1, w, h, fwd, bck, rnd, bd)
		case blendInterIntra:
			if b.compoundType == compoundWedge {
				bw := 4 * int(num4x4BlocksWide[b.miSize])
				maskBlendInterIntra(dst, stride, p0, wedgeMasks[b.miSize][0][b.wedgeIndex], bw, w, h, subX, subY, rnd, bd)
			} else {
				interIntraMask(t.mask[:w*h], b.interintraMode, w, h)
				maskBlendInterIntra(dst, stride, p0, t.mask[:w*h], w, w, h, 0, 0, rnd, bd)
			}
		default:
			bw := 4 * int(num4x4BlocksWide[b.miSize])
			mask := t.mask[:]
			if b.compoundType == compoundWedge {
				mask = wedgeMasks[b.miSize][b.wedgeSign][b.wedgeIndex]
			} else if plane == 0 {
				diffWeightMask(mask, p0, p1, w, h, b.maskType == 1, rnd, bd)
			}
			maskBlend(dst, stride, p0, p1, mask, bw, w, h, subX, subY, rnd, bd)
		}
	}
	if b.motionMode == motionObmc {
		t.overlappedMC(plane, w, h)
	}
	return nil
}

// overlappedMC is the overlapped motion compensation process (7.11.3.9).
func (t *tileDec[T]) overlappedMC(plane, w, h int) {
	f := t.f
	b := &t.b
	subX, subY := 0, 0
	if plane > 0 {
		subX, subY = f.subX, f.subY
	}
	if b.availU && f.planeResidualSize(b.miSize, plane) >= block8x8 {
		w4 := b.bw4
		nLimit := min(4, int(miWidthLog2[b.miSize]))
		for n, x4 := 0, b.miCol; n < nLimit && x4 < min(f.miCols, b.miCol+w4); {
			cand := f.block(b.miRow-1, x4|1)
			step4 := min(max(int(num4x4BlocksWide[cand.size]), 2), 16)
			if cand.refFrame[0] > refIntra {
				n++
				predW := min(w, (step4*4)>>subX)
				predH := min(h>>1, 32>>subY)
				t.predictOverlap(plane, cand, (x4*4)>>subX, (b.miRow*4)>>subY, predW, predH, true)
			}
			x4 += step4
		}
	}
	if b.availL {
		h4 := b.bh4
		nLimit := min(4, int(miHeightLog2[b.miSize]))
		for n, y4 := 0, b.miRow; n < nLimit && y4 < min(f.miRows, b.miRow+h4); {
			cand := f.block(y4|1, b.miCol-1)
			step4 := min(max(int(num4x4BlocksHigh[cand.size]), 2), 16)
			if cand.refFrame[0] > refIntra {
				n++
				predW := min(w>>1, 32>>subX)
				predH := min(h, (step4*4)>>subY)
				t.predictOverlap(plane, cand, (b.miCol*4)>>subX, (y4*4)>>subY, predW, predH, false)
			}
			y4 += step4
		}
	}
}

// predictOverlap is predict_overlap of 7.11.3.9.
func (t *tileDec[T]) predictOverlap(plane int, cand *blockInfo, predX, predY, predW, predH int, above bool) {
	f := t.f
	subX, subY := 0, 0
	if plane > 0 {
		subX, subY = f.subX, f.subY
	}
	var rp refPlane[T]
	sc := t.refPlane(plane, int(cand.refFrame[0]), &rp)
	mv := cand.mv[0]
	sx, sy := sc.start(predX, predY, subX, subY, int(mv[0]), int(mv[1]))
	pred := t.obmcPred[:predW*predH]
	blockInterPrediction(&t.ms, pred, &rp, sx, sy, sc.stepX, sc.stepY, predW, predH, int(cand.interp[1]), int(cand.interp[0]), newInterRound(false, f.bitDepth))
	pix, stride := f.cur.plane(plane)
	overlapBlend(pix[predY*stride+predX:], stride, pred, predW, predH, above, f.bitDepth)
}
