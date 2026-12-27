package av1

import "encoding/binary"

const (
	intraEdgeOff = 16
	intraEdgeLen = intraEdgeOff + 128
)

// intraScratch is the working memory of the intra prediction processes, so
// that no call allocates. Keep one per tile worker.
type intraScratch struct {
	// above[intraEdgeOff+i] is AboveRow[i] and left[intraEdgeOff+i] is
	// LeftCol[i]; the offset leaves room for index -2 after upsampling.
	above, left [intraEdgeLen]uint16
	edge        [129]uint16
	cfl         [32 * 32]int32
}

// intraParams is the decoder state read by the intra prediction process
// (spec 7.11.2) for one transform block of one plane.
type intraParams struct {
	// x, y: top-left sample of the block in the plane: startX, startY of
	// transform_block, or baseX, baseY for inter-intra.
	x, y int
	// log2W, log2H: Tx_Width_Log2[txSz], Tx_Height_Log2[txSz], or the
	// block's log2W, log2H for inter-intra.
	log2W, log2H int
	// maxX = ((MiCols * MI_SIZE) >> subX) - 1 and
	// maxY = ((MiRows * MI_SIZE) >> subY) - 1, with subX = subY = 0 for luma.
	maxX, maxY int
	// The four availabilities predict_intra is called with:
	// haveLeft = (plane == 0 ? AvailL : AvailLChroma) || x4 > 0 and
	// haveAbove = (plane == 0 ? AvailU : AvailUChroma) || y4 > 0 (no
	// "|| x4/y4 > 0" for inter-intra), haveAboveRight and haveBelowLeft
	// the BlockDecoded lookups of transform_block / compute_prediction.
	haveLeft, haveAbove, haveAboveRight, haveBelowLeft bool
	// mode: YMode for luma, UVMode for chroma with UV_CFL_PRED mapped to
	// DC_PRED, or the mode derived from interintra_mode.
	mode int
	// angleDelta: AngleDeltaY for luma, AngleDeltaUV for chroma (0 for
	// inter-intra).
	angleDelta int
	// useFilterIntra: plane == 0 && use_filter_intra (false for
	// inter-intra); filterIntraMode is filter_intra_mode.
	useFilterIntra  bool
	filterIntraMode int
	// enableEdgeFilter: enable_intra_edge_filter of the sequence header.
	enableEdgeFilter bool
	// smoothNeighbour is get_filter_type(plane) of spec 7.11.2.8: true if
	// the above block (when (plane == 0 ? AvailU : AvailUChroma)) or the
	// left block (when (plane == 0 ? AvailL : AvailLChroma)) is smooth.
	// For luma, smooth means YModes[r][c] is SMOOTH_PRED, SMOOTH_V_PRED or
	// SMOOTH_H_PRED at r, c = MiRow-1, MiCol (above) or MiRow, MiCol-1
	// (left). For chroma it means RefFrames[r][c][0] <= INTRA_FRAME and
	// UVModes[r][c] is one of those modes, with the position adjusted for
	// subsampling: above uses c+1 if subsampling_x and MiCol is even, r-1
	// if subsampling_y and MiRow is odd; left uses c-1 if subsampling_x
	// and MiCol is odd, r+1 if subsampling_y and MiRow is even. The
	// neighbours are those of the block, not of the transform block. Only
	// read for directional modes with enableEdgeFilter.
	smoothNeighbour bool
	bitDepth        int
}

// predictIntra is the intra prediction process of spec 7.11.2: it builds
// AboveRow and LeftCol from the reconstructed samples around the block and
// writes the 1<<log2W by 1<<log2H prediction at (x, y) of the plane.
// dst[y*stride+x] is sample (x, y); the plane must hold every sample the
// block covers, also past maxX/maxY, as the frame buffers are padded to
// whole superblocks.
func predictIntra[T pixel](s *intraScratch, dst []T, stride int, p *intraParams) {
	const o = intraEdgeOff
	w, h := 1<<p.log2W, 1<<p.log2H
	n := w + h
	pos := p.y*stride + p.x
	switch {
	case p.haveAbove:
		lim := w
		if p.haveAboveRight {
			lim = 2 * w
		}
		lim = min(lim, p.maxX-p.x+1, n)
		for i, v := range dst[pos-stride : pos-stride+lim] {
			s.above[o+i] = uint16(v)
		}
		fillEdge(s.above[o+lim:o+n], s.above[o+lim-1])
	case p.haveLeft:
		fillEdge(s.above[o:o+n], uint16(dst[pos-1]))
	default:
		fillEdge(s.above[o:o+n], uint16(1<<(p.bitDepth-1)-1))
	}
	switch {
	case p.haveLeft:
		lim := h
		if p.haveBelowLeft {
			lim = 2 * h
		}
		lim = min(lim, p.maxY-p.y+1, n)
		for i := range lim {
			s.left[o+i] = uint16(dst[pos+i*stride-1])
		}
		fillEdge(s.left[o+lim:o+n], s.left[o+lim-1])
	case p.haveAbove:
		fillEdge(s.left[o:o+n], uint16(dst[pos-stride]))
	default:
		fillEdge(s.left[o:o+n], uint16(1<<(p.bitDepth-1)+1))
	}
	var corner uint16
	switch {
	case p.haveAbove && p.haveLeft:
		corner = uint16(dst[pos-stride-1])
	case p.haveAbove:
		corner = uint16(dst[pos-stride])
	case p.haveLeft:
		corner = uint16(dst[pos-1])
	default:
		corner = 1 << (p.bitDepth - 1)
	}
	s.above[o-1], s.left[o-1] = corner, corner

	switch mode := p.mode; {
	case p.useFilterIntra:
		predictFilterIntra(s, dst[pos:], stride, w, h, p.filterIntraMode, p.bitDepth)
	case mode >= vPred && mode <= d67Pred:
		predictDirectional(s, dst[pos:], stride, w, h, p)
	case mode == smoothPred:
		predictSmooth(s, dst[pos:], stride, p.log2W, p.log2H)
	case mode == smoothVPred:
		predictSmoothV(s, dst[pos:], stride, w, p.log2H)
	case mode == smoothHPred:
		predictSmoothH(s, dst[pos:], stride, p.log2W, h)
	case mode == dcPred:
		predictDC(s, dst[pos:], stride, p)
	default:
		predictPaeth(s, dst[pos:], stride, w, h)
	}
}

func fillEdge(e []uint16, v uint16) {
	for i := range e {
		e[i] = v
	}
}

// predictPaeth is the basic intra prediction process (spec 7.11.2.2).
func predictPaeth[T pixel](s *intraScratch, dst []T, stride, w, h int) {
	const o = intraEdgeOff
	tl := int(s.above[o-1])
	for i := range h {
		l := int(s.left[o+i])
		row := dst[i*stride : i*stride+w]
		for j := range row {
			a := int(s.above[o+j])
			base := a + l - tl
			pLeft, pTop, pTopLeft := base-l, base-a, base-tl
			if pLeft < 0 {
				pLeft = -pLeft
			}
			if pTop < 0 {
				pTop = -pTop
			}
			if pTopLeft < 0 {
				pTopLeft = -pTopLeft
			}
			switch {
			case pLeft <= pTop && pLeft <= pTopLeft:
				row[j] = T(l)
			case pTop <= pTopLeft:
				row[j] = T(a)
			default:
				row[j] = T(tl)
			}
		}
	}
}

// predictFilterIntra is the recursive intra prediction process (spec
// 7.11.2.3). It predicts in place, reading back the samples it wrote.
func predictFilterIntra[T pixel](s *intraScratch, dst []T, stride, w, h, mode, bitDepth int) {
	const o = intraEdgeOff
	maxV := 1<<bitDepth - 1
	taps := &intraFilterTaps[mode]
	var p [7]int
	for i2 := 0; i2 < h>>1; i2++ {
		r := i2 << 1
		for j4 := 0; j4 < w>>2; j4++ {
			c := j4 << 2
			for i := range 5 {
				switch {
				case i2 == 0:
					p[i] = int(s.above[o+c+i-1])
				case j4 == 0 && i == 0:
					p[i] = int(s.left[o+r-1])
				default:
					p[i] = int(dst[(r-1)*stride+c+i-1])
				}
			}
			for i := 5; i < 7; i++ {
				if j4 == 0 {
					p[i] = int(s.left[o+r+i-5])
				} else {
					p[i] = int(dst[(r+i-5)*stride+c-1])
				}
			}
			for i1 := range 2 {
				for j1 := range 4 {
					t := &taps[i1<<2+j1]
					pr := 0
					for i := range 7 {
						pr += int(t[i]) * p[i]
					}
					if pr >= 0 {
						pr = (pr + 8) >> 4
					} else {
						pr = -((-pr + 8) >> 4)
					}
					dst[(r+i1)*stride+c+j1] = T(min(max(pr, 0), maxV))
				}
			}
		}
	}
}

// predictDirectional is the directional intra prediction process (spec
// 7.11.2.4), including the corner filter, edge filter and upsampling of
// AboveRow and LeftCol.
func predictDirectional[T pixel](s *intraScratch, dst []T, stride, w, h int, p *intraParams) {
	const o = intraEdgeOff
	pAngle := int(modeToAngle[p.mode]) + p.angleDelta*3
	upA, upL := 0, 0
	if p.enableEdgeFilter {
		ft := p.smoothNeighbour
		if pAngle != 90 && pAngle != 180 {
			if pAngle > 90 && pAngle < 180 && w+h >= 24 {
				c := (int(s.left[o])*5 + int(s.above[o-1])*6 + int(s.above[o])*5 + 8) >> 4
				s.left[o-1], s.above[o-1] = uint16(c), uint16(c)
			}
			if p.haveAbove {
				numPx := min(w, p.maxX-p.x+1) + 1
				if pAngle < 90 {
					numPx += h
				}
				intraEdgeFilter(&s.edge, s.above[o-1:], numPx, intraEdgeFilterStrength(w, h, ft, pAngle-90))
			}
			if p.haveLeft {
				numPx := min(h, p.maxY-p.y+1) + 1
				if pAngle > 180 {
					numPx += w
				}
				intraEdgeFilter(&s.edge, s.left[o-1:], numPx, intraEdgeFilterStrength(w, h, ft, pAngle-180))
			}
		}
		if intraEdgeUseUpsample(w, h, ft, pAngle-90) {
			upA = 1
			numPx := w
			if pAngle < 90 {
				numPx += h
			}
			intraEdgeUpsample(s.above[o-2:], numPx, p.bitDepth)
		}
		if intraEdgeUseUpsample(w, h, ft, pAngle-180) {
			upL = 1
			numPx := h
			if pAngle > 180 {
				numPx += w
			}
			intraEdgeUpsample(s.left[o-2:], numPx, p.bitDepth)
		}
	}
	a, l := &s.above, &s.left
	switch {
	case pAngle < 90:
		dx := int(drIntraDerivative[pAngle])
		maxBaseX := (w + h - 1) << upA
		for i := range h {
			idx := (i + 1) * dx
			base0 := idx >> (6 - upA)
			shift := ((idx << upA) >> 1) & 0x1f
			row := dst[i*stride : i*stride+w]
			for j := range row {
				base := base0 + j<<upA
				if base < maxBaseX {
					row[j] = T((int(a[o+base])*(32-shift) + int(a[o+base+1])*shift + 16) >> 5)
				} else {
					row[j] = T(a[o+maxBaseX])
				}
			}
		}
	case pAngle > 90 && pAngle < 180:
		dx := int(drIntraDerivative[180-pAngle])
		dy := int(drIntraDerivative[pAngle-90])
		for i := range h {
			row := dst[i*stride : i*stride+w]
			for j := range row {
				idx := j<<6 - (i+1)*dx
				base := idx >> (6 - upA)
				if base >= -(1 << upA) {
					shift := ((idx << upA) >> 1) & 0x1f
					row[j] = T((int(a[o+base])*(32-shift) + int(a[o+base+1])*shift + 16) >> 5)
				} else {
					idx = i<<6 - (j+1)*dy
					base = idx >> (6 - upL)
					shift := ((idx << upL) >> 1) & 0x1f
					row[j] = T((int(l[o+base])*(32-shift) + int(l[o+base+1])*shift + 16) >> 5)
				}
			}
		}
	case pAngle > 180:
		dy := int(drIntraDerivative[270-pAngle])
		for j := range w {
			idx := (j + 1) * dy
			base0 := idx >> (6 - upL)
			shift := ((idx << upL) >> 1) & 0x1f
			for i := range h {
				base := base0 + i<<upL
				dst[i*stride+j] = T((int(l[o+base])*(32-shift) + int(l[o+base+1])*shift + 16) >> 5)
			}
		}
	case pAngle == 90:
		for i := range h {
			row := dst[i*stride : i*stride+w]
			for j := range row {
				row[j] = T(a[o+j])
			}
		}
	default:
		for i := range h {
			fill(dst[i*stride:i*stride+w], T(l[o+i]))
		}
	}
}

// intraEdgeFilterStrength is the intra edge filter strength selection
// process (spec 7.11.2.9).
func intraEdgeFilterStrength(w, h int, filterType bool, delta int) int {
	d := delta
	if d < 0 {
		d = -d
	}
	blkWh := w + h
	strength := 0
	if !filterType {
		switch {
		case blkWh <= 8:
			if d >= 56 {
				strength = 1
			}
		case blkWh <= 16:
			if d >= 40 {
				strength = 1
			}
		case blkWh <= 24:
			if d >= 8 {
				strength = 1
			}
			if d >= 16 {
				strength = 2
			}
			if d >= 32 {
				strength = 3
			}
		case blkWh <= 32:
			strength = 1
			if d >= 4 {
				strength = 2
			}
			if d >= 32 {
				strength = 3
			}
		default:
			strength = 3
		}
	} else {
		switch {
		case blkWh <= 8:
			if d >= 40 {
				strength = 1
			}
			if d >= 64 {
				strength = 2
			}
		case blkWh <= 16:
			if d >= 20 {
				strength = 1
			}
			if d >= 48 {
				strength = 2
			}
		case blkWh <= 24:
			if d >= 4 {
				strength = 3
			}
		default:
			strength = 3
		}
	}
	return strength
}

// intraEdgeUseUpsample is the intra edge upsample selection process (spec
// 7.11.2.10).
func intraEdgeUseUpsample(w, h int, filterType bool, delta int) bool {
	d := delta
	if d < 0 {
		d = -d
	}
	if d <= 0 || d >= 40 {
		return false
	}
	if filterType {
		return w+h <= 8
	}
	return w+h <= 16
}

// intraEdgeUpsample is the intra edge upsample process (spec 7.11.2.11) on
// buf, where buf[1] is AboveRow[-1] or LeftCol[-1]; afterwards buf[0] holds
// entry -2. numPx is at most 16.
func intraEdgeUpsample(buf []uint16, numPx, bitDepth int) {
	var dup [19]int
	dup[0] = int(buf[1])
	for i := -1; i < numPx; i++ {
		dup[i+2] = int(buf[i+2])
	}
	dup[numPx+2] = int(buf[numPx+1])
	maxV := 1<<bitDepth - 1
	buf[0] = uint16(dup[0])
	for i := range numPx {
		s := -dup[i] + 9*dup[i+1] + 9*dup[i+2] - dup[i+3]
		s = min(max((s+8)>>4, 0), maxV)
		buf[2*i+1] = uint16(s)
		buf[2*i+2] = uint16(dup[i+2])
	}
}

// intraEdgeFilter is the intra edge filter process (spec 7.11.2.12) on buf,
// where buf[0] is AboveRow[-1] or LeftCol[-1]; sz is at most 129.
func intraEdgeFilter(edge *[129]uint16, buf []uint16, sz, strength int) {
	if strength == 0 {
		return
	}
	copy(edge[:sz], buf[:sz])
	k := &intraEdgeKernel[strength-1]
	for i := 1; i < sz; i++ {
		s := 0
		for j := range 5 {
			s += int(k[j]) * int(edge[min(max(i-2+j, 0), sz-1)])
		}
		buf[i] = uint16((s + 8) >> 4)
	}
}

// predictDC is the DC intra prediction process (spec 7.11.2.5).
func predictDC[T pixel](s *intraScratch, dst []T, stride int, p *intraParams) {
	const o = intraEdgeOff
	w, h := 1<<p.log2W, 1<<p.log2H
	var v int
	switch {
	case p.haveLeft && p.haveAbove:
		sum := 0
		for _, e := range s.left[o : o+h] {
			sum += int(e)
		}
		for _, e := range s.above[o : o+w] {
			sum += int(e)
		}
		v = (sum + (w+h)>>1) / (w + h)
	case p.haveLeft:
		sum := 0
		for _, e := range s.left[o : o+h] {
			sum += int(e)
		}
		v = min((sum+h>>1)>>p.log2H, 1<<p.bitDepth-1)
	case p.haveAbove:
		sum := 0
		for _, e := range s.above[o : o+w] {
			sum += int(e)
		}
		v = min((sum+w>>1)>>p.log2W, 1<<p.bitDepth-1)
	default:
		v = 1 << (p.bitDepth - 1)
	}
	for i := range h {
		fill(dst[i*stride:i*stride+w], T(v))
	}
}

// fill sets row, at least 4 samples long and a multiple of 4, to v.
func fill[T pixel](row []T, v T) {
	if bytePixels[T]() {
		b := asBytes(row)
		p := uint64(v) * 0x0101010101010101
		for len(b) >= 8 {
			binary.LittleEndian.PutUint64(b, p)
			b = b[8:]
		}
		if len(b) >= 4 {
			binary.LittleEndian.PutUint32(b, uint32(p))
		}
		return
	}
	for j := range row {
		row[j] = v
	}
}

func smWeights(log2 int) []uint8 {
	switch log2 {
	case 2:
		return smWeightsTx4x4[:]
	case 3:
		return smWeightsTx8x8[:]
	case 4:
		return smWeightsTx16x16[:]
	case 5:
		return smWeightsTx32x32[:]
	}
	return smWeightsTx64x64[:]
}

// predictSmooth is the smooth intra prediction process (spec 7.11.2.6) for
// SMOOTH_PRED.
func predictSmooth[T pixel](s *intraScratch, dst []T, stride, log2W, log2H int) {
	const o = intraEdgeOff
	w, h := 1<<log2W, 1<<log2H
	wx, wy := smWeights(log2W)[:w], smWeights(log2H)[:h]
	bottom, right := int(s.left[o+h-1]), int(s.above[o+w-1])
	for i := range h {
		y := int(wy[i])
		l := int(s.left[o+i])
		row := dst[i*stride : i*stride+w]
		for j := range row {
			x := int(wx[j])
			v := y*int(s.above[o+j]) + (256-y)*bottom + x*l + (256-x)*right
			row[j] = T((v + 256) >> 9)
		}
	}
}

// predictSmoothV is the smooth intra prediction process (spec 7.11.2.6) for
// SMOOTH_V_PRED.
func predictSmoothV[T pixel](s *intraScratch, dst []T, stride, w, log2H int) {
	const o = intraEdgeOff
	h := 1 << log2H
	wy := smWeights(log2H)[:h]
	bottom := int(s.left[o+h-1])
	for i := range h {
		y := int(wy[i])
		row := dst[i*stride : i*stride+w]
		for j := range row {
			row[j] = T((y*int(s.above[o+j]) + (256-y)*bottom + 128) >> 8)
		}
	}
}

// predictSmoothH is the smooth intra prediction process (spec 7.11.2.6) for
// SMOOTH_H_PRED.
func predictSmoothH[T pixel](s *intraScratch, dst []T, stride, log2W, h int) {
	const o = intraEdgeOff
	w := 1 << log2W
	wx := smWeights(log2W)[:w]
	right := int(s.above[o+w-1])
	for i := range h {
		l := int(s.left[o+i])
		row := dst[i*stride : i*stride+w]
		for j := range row {
			x := int(wx[j])
			row[j] = T((x*l + (256-x)*right + 128) >> 8)
		}
	}
}

// predictPalette is the palette prediction process (spec 7.11.4): sample
// (startX+j, startY+i) of the plane becomes
// palette[colorMap[(y*4+i)*mapStride+x*4+j]] for the Tx_Width[txSz] by
// Tx_Height[txSz] transform block. palette is palette_colors_y/u/v of the
// plane, colorMap is ColorMapY for luma and ColorMapUV for chroma, indexed
// from the block's top-left sample, and x, y are the transform block's
// position in the block in 4x4 units, as passed to predict_palette.
func predictPalette[T pixel](dst []T, stride, startX, startY, txSz int, palette *[8]uint16, colorMap []uint8, mapStride, x, y int) {
	w, h := int(txWidth[txSz]), int(txHeight[txSz])
	for i := range h {
		m := colorMap[(y*4+i)*mapStride+x*4:][:w]
		row := dst[(startY+i)*stride+startX:][:w]
		for j := range row {
			row[j] = T(palette[m[j]])
		}
	}
}

// cflParams is the decoder state read by the predict chroma from luma
// process (spec 7.11.5) for one chroma transform block.
type cflParams struct {
	// startX, startY: top-left sample of the chroma transform block.
	startX, startY int
	// txSz: the chroma transform size; CFL blocks are at most 32x32.
	txSz int
	// subX, subY: subsampling_x, subsampling_y.
	subX, subY int
	// maxLumaW, maxLumaH: MaxLumaW, MaxLumaH as last set by
	// transform_block for luma (startX + stepX*4, startY + stepY*4 of the
	// last luma transform block predicted), in luma samples.
	maxLumaW, maxLumaH int
	// alpha: CflAlphaU for plane 1, CflAlphaV for plane 2.
	alpha    int
	bitDepth int
}

// predictCfl is the predict chroma from luma process (spec 7.11.5). It runs
// after predictIntra has written the DC_PRED prediction of the block into
// dst, and adds alpha times the AC part of the reconstructed luma plane
// luma (indexed luma[y*lumaStride+x]) to it.
func predictCfl[T pixel](s *intraScratch, dst []T, stride int, luma []T, lumaStride int, c *cflParams) {
	w, h := int(txWidth[c.txSz]), int(txHeight[c.txSz])
	subX, subY := c.subX, c.subY
	lumaL := s.cfl[:w*h]
	sum := 0
	for i := range h {
		ly := min((c.startY+i)<<subY, c.maxLumaH-(1<<subY))
		for j := range w {
			lx := min((c.startX+j)<<subX, c.maxLumaW-(1<<subX))
			t := 0
			for dy := 0; dy <= subY; dy++ {
				for dx := 0; dx <= subX; dx++ {
					t += int(luma[(ly+dy)*lumaStride+lx+dx])
				}
			}
			v := t << (3 - subX - subY)
			lumaL[i*w+j] = int32(v)
			sum += v
		}
	}
	sh := int(txWidthLog2[c.txSz] + txHeightLog2[c.txSz])
	avg := (sum + 1<<(sh-1)) >> sh
	maxV := 1<<c.bitDepth - 1
	for i := range h {
		row := dst[(c.startY+i)*stride+c.startX:][:w]
		lr := lumaL[i*w : i*w+w]
		for j := range row {
			d := c.alpha * (int(lr[j]) - avg)
			if d >= 0 {
				d = (d + 32) >> 6
			} else {
				d = -((-d + 32) >> 6)
			}
			row[j] = T(min(max(int(row[j])+d, 0), maxV))
		}
	}
}
