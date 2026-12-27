package av1

var maxTxDepth = [blockSizes]uint8{0, 1, 1, 1, 2, 2, 2, 3, 3, 3, 4, 4, 4, 4, 4, 4, 2, 2, 3, 3, 4, 4}

var subsampledSize = [blockSizes][2][2]uint8{
	{{block4x4, block4x4}, {block4x4, block4x4}},
	{{block4x8, block4x4}, {blockInvalid, block4x4}},
	{{block8x4, blockInvalid}, {block4x4, block4x4}},
	{{block8x8, block8x4}, {block4x8, block4x4}},
	{{block8x16, block8x8}, {blockInvalid, block4x8}},
	{{block16x8, blockInvalid}, {block8x8, block8x4}},
	{{block16x16, block16x8}, {block8x16, block8x8}},
	{{block16x32, block16x16}, {blockInvalid, block8x16}},
	{{block32x16, blockInvalid}, {block16x16, block16x8}},
	{{block32x32, block32x16}, {block16x32, block16x16}},
	{{block32x64, block32x32}, {blockInvalid, block16x32}},
	{{block64x32, blockInvalid}, {block32x32, block32x16}},
	{{block64x64, block64x32}, {block32x64, block32x32}},
	{{block64x128, block64x64}, {blockInvalid, block32x64}},
	{{block128x64, blockInvalid}, {block64x64, block64x32}},
	{{block128x128, block128x64}, {block64x128, block64x64}},
	{{block4x16, block4x8}, {blockInvalid, block4x8}},
	{{block16x4, blockInvalid}, {block8x4, block8x4}},
	{{block8x32, block8x16}, {blockInvalid, block4x16}},
	{{block32x8, blockInvalid}, {block16x8, block16x4}},
	{{block16x64, block16x32}, {blockInvalid, block8x32}},
	{{block64x16, blockInvalid}, {block32x16, block32x8}},
}

// Transform sets (5.11.48, get_tx_set).
const (
	txSetDctOnly = iota
	txSetIntra1
	txSetIntra2
)

const (
	txSetInter1 = 1 + iota
	txSetInter2
	txSetInter3
)

var txTypeInSetIntra = [3][txTypes]bool{
	{true},
	{true, true, true, true, false, false, false, false, false, true, true, true},
	{true, true, true, true, false, false, false, false, false, true},
}

var txTypeInSetInter = [4][txTypes]bool{
	{true},
	{true, true, true, true, true, true, true, true, true, true, true, true, true, true, true, true},
	{true, true, true, true, true, true, true, true, true, true, true, true},
	{true, false, false, false, false, false, false, false, false, true},
}

var (
	txTypeIntraInvSet1 = [7]uint8{idtx, dctDct, vDct, hDct, adstAdst, adstDct, dctAdst}
	txTypeIntraInvSet2 = [5]uint8{idtx, dctDct, adstAdst, adstDct, dctAdst}
	txTypeInterInvSet1 = [16]uint8{idtx, vDct, hDct, vAdst, hAdst, vFlipadst, hFlipadst,
		dctDct, adstDct, dctAdst, flipadstDct, dctFlipadst, adstAdst, flipadstFlipadst, adstFlipadst, flipadstAdst}
	txTypeInterInvSet2 = [12]uint8{idtx, vDct, hDct, dctDct, adstDct, dctAdst, flipadstDct,
		dctFlipadst, adstAdst, flipadstFlipadst, adstFlipadst, flipadstAdst}
	txTypeInterInvSet3 = [2]uint8{idtx, dctDct}
)

var filterIntraModeToIntraDir = [5]uint8{dcPred, vPred, hPred, d157Pred, dcPred}

func (f *frameDec[T]) planeResidualSize(subSize, plane int) int {
	if plane == 0 {
		return subSize
	}
	return int(subsampledSize[subSize][f.subX][f.subY])
}

// readBlockTxSize is read_block_tx_size (5.11.16).
func (t *tileDec[T]) readBlockTxSize() {
	f := t.f
	b := &t.b
	if f.h.TxMode == TxModeSelect && b.miSize > block4x4 && b.isInter && !b.skip && !b.lossless {
		maxTxSz := int(maxTxSizeRect[b.miSize])
		txW4 := int(txWidth[maxTxSz]) / 4
		txH4 := int(txHeight[maxTxSz]) / 4
		for row := b.miRow; row < b.miRow+b.bh4; row += txH4 {
			for col := b.miCol; col < b.miCol+b.bw4; col += txW4 {
				t.readVarTxSize(row, col, maxTxSz, 0)
			}
		}
		return
	}
	t.readTxSize(!b.skip || !b.isInter)
	for row := b.miRow; row < min(b.miRow+b.bh4, f.miRows); row++ {
		o := row * f.miCols
		for col := b.miCol; col < min(b.miCol+b.bw4, f.miCols); col++ {
			f.interTxSize[o+col] = uint8(b.txSize)
		}
	}
}

// readTxSize is read_tx_size (5.11.15).
func (t *tileDec[T]) readTxSize(allowSelect bool) {
	f := t.f
	b := &t.b
	if b.lossless {
		b.txSize = tx4x4
		return
	}
	maxRect := int(maxTxSizeRect[b.miSize])
	depth := maxTxDepth[b.miSize]
	b.txSize = maxRect
	if b.miSize > block4x4 && allowSelect && f.h.TxMode == TxModeSelect {
		ctx := t.txDepthCtx(maxRect)
		var d int
		switch depth {
		case 4:
			d = t.s.symbol(t.cdf.tx64x64[ctx][:])
		case 3:
			d = t.s.symbol(t.cdf.tx32x32[ctx][:])
		case 2:
			d = t.s.symbol(t.cdf.tx16x16[ctx][:])
		default:
			d = t.s.symbol(t.cdf.tx8x8[ctx][:])
		}
		for range d {
			b.txSize = int(splitTxSize[b.txSize])
		}
	}
}

func (t *tileDec[T]) txDepthCtx(maxRect int) int {
	f := t.f
	b := &t.b
	aboveW, leftH := 0, 0
	if b.availU {
		a := f.block(b.miRow-1, b.miCol)
		if a.isInter {
			aboveW = 4 * int(num4x4BlocksWide[a.size])
		} else {
			aboveW = t.aboveTxWidth(b.miRow, b.miCol)
		}
	}
	if b.availL {
		l := f.block(b.miRow, b.miCol-1)
		if l.isInter {
			leftH = 4 * int(num4x4BlocksHigh[l.size])
		} else {
			leftH = t.leftTxHeight(b.miRow, b.miCol)
		}
	}
	ctx := 0
	if aboveW >= int(txWidth[maxRect]) {
		ctx++
	}
	if leftH >= int(txHeight[maxRect]) {
		ctx++
	}
	return ctx
}

func (t *tileDec[T]) aboveTxWidth(row, col int) int {
	f := t.f
	b := &t.b
	if row == b.miRow {
		if !b.availU {
			return 64
		}
		if a := f.block(row-1, col); a.skip && a.isInter {
			return 4 * int(num4x4BlocksWide[a.size])
		}
	}
	return int(txWidth[f.interTxSize[(row-1)*f.miCols+col]])
}

func (t *tileDec[T]) leftTxHeight(row, col int) int {
	f := t.f
	b := &t.b
	if col == b.miCol {
		if !b.availL {
			return 64
		}
		if l := f.block(row, col-1); l.skip && l.isInter {
			return 4 * int(num4x4BlocksHigh[l.size])
		}
	}
	return int(txHeight[f.interTxSize[row*f.miCols+col-1]])
}

func findTxSize(w, h int) int {
	for s := range txSizesAll {
		if int(txWidth[s]) == w && int(txHeight[s]) == h {
			return s
		}
	}
	return txSizesAll
}

// readVarTxSize is read_var_tx_size (5.11.17).
func (t *tileDec[T]) readVarTxSize(row, col, txSz, depth int) {
	f := t.f
	b := &t.b
	if row >= f.miRows || col >= f.miCols {
		return
	}
	split := false
	if txSz != tx4x4 && depth != 2 {
		above := 0
		if t.aboveTxWidth(row, col) < int(txWidth[txSz]) {
			above = 1
		}
		left := 0
		if t.leftTxHeight(row, col) < int(txHeight[txSz]) {
			left = 1
		}
		size := min(64, 4*max(b.bw4, b.bh4))
		maxTxSz := findTxSize(size, size)
		ctx := (txsizesAllButOne-maxTxSz)*6 + above + left
		if int(txSizeSqrUp[txSz]) != maxTxSz {
			ctx += 3
		}
		split = t.s.bool(&t.cdf.txfmSplit[ctx]) != 0
	}
	w4 := int(txWidth[txSz]) / 4
	h4 := int(txHeight[txSz]) / 4
	if split {
		sub := int(splitTxSize[txSz])
		stepW := int(txWidth[sub]) / 4
		stepH := int(txHeight[sub]) / 4
		for i := 0; i < h4; i += stepH {
			for j := 0; j < w4; j += stepW {
				t.readVarTxSize(row+i, col+j, sub, depth+1)
			}
		}
		return
	}
	for i := range h4 {
		if row+i >= f.miRows {
			break
		}
		o := (row + i) * f.miCols
		for j := range w4 {
			if col+j < f.miCols {
				f.interTxSize[o+col+j] = uint8(txSz)
			}
		}
	}
	b.txSize = txSz
}

// txsizesAllButOne is TX_SIZES - 1.
const txsizesAllButOne = 4

// getTxSize is get_tx_size (5.11.37).
func (t *tileDec[T]) getTxSize(plane, txSz int) int {
	if plane == 0 {
		return txSz
	}
	uvTx := int(maxTxSizeRect[t.f.planeResidualSize(t.b.miSize, plane)])
	if txWidth[uvTx] == 64 || txHeight[uvTx] == 64 {
		if txWidth[uvTx] == 16 {
			return tx16x32
		}
		if txHeight[uvTx] == 16 {
			return tx32x16
		}
		return tx32x32
	}
	return uvTx
}

// residual is residual (5.11.34).
func (t *tileDec[T]) residual() {
	f := t.f
	b := &t.b
	bw, bh := 4*b.bw4, 4*b.bh4
	widthChunks := max(1, bw>>6)
	heightChunks := max(1, bh>>6)
	miSizeChunk := b.miSize
	if widthChunks > 1 || heightChunks > 1 {
		miSizeChunk = block64x64
	}
	nPlanes := 1
	if b.hasChroma {
		nPlanes = 3
	}
	for chunkY := range heightChunks {
		for chunkX := range widthChunks {
			miRowChunk := b.miRow + chunkY<<4
			miColChunk := b.miCol + chunkX<<4
			for plane := range nPlanes {
				txSz := tx4x4
				if !b.lossless {
					txSz = t.getTxSize(plane, b.txSize)
				}
				stepX := int(txWidth[txSz]) >> 2
				stepY := int(txHeight[txSz]) >> 2
				planeSz := f.planeResidualSize(miSizeChunk, plane)
				num4x4W := int(num4x4BlocksWide[planeSz])
				num4x4H := int(num4x4BlocksHigh[planeSz])
				subX, subY := 0, 0
				if plane > 0 {
					subX, subY = f.subX, f.subY
				}
				if b.isInter && !b.lossless && plane == 0 {
					t.transformTree((miColChunk>>subX)*4, (miRowChunk>>subY)*4, num4x4W*4, num4x4H*4)
					continue
				}
				baseX := (b.miCol >> subX) * 4
				baseY := (b.miRow >> subY) * 4
				for y := 0; y < num4x4H; y += stepY {
					for x := 0; x < num4x4W; x += stepX {
						t.transformBlock(plane, baseX, baseY, txSz, x+(chunkX<<4)>>subX, y+(chunkY<<4)>>subY)
					}
				}
			}
		}
	}
}

// transformTree is transform_tree (5.11.36).
func (t *tileDec[T]) transformTree(startX, startY, w, h int) {
	f := t.f
	if startX >= f.miCols*4 || startY >= f.miRows*4 {
		return
	}
	lumaTxSz := f.interTxSize[(startY>>2)*f.miCols+startX>>2]
	if w <= int(txWidth[lumaTxSz]) && h <= int(txHeight[lumaTxSz]) {
		t.transformBlock(0, startX, startY, findTxSize(w, h), 0, 0)
		return
	}
	switch {
	case w > h:
		t.transformTree(startX, startY, w/2, h)
		t.transformTree(startX+w/2, startY, w/2, h)
	case w < h:
		t.transformTree(startX, startY, w, h/2)
		t.transformTree(startX, startY+h/2, w, h/2)
	default:
		t.transformTree(startX, startY, w/2, h/2)
		t.transformTree(startX+w/2, startY, w/2, h/2)
		t.transformTree(startX, startY+h/2, w/2, h/2)
		t.transformTree(startX+w/2, startY+h/2, w/2, h/2)
	}
}

// transformBlock is transform_block (5.11.35).
func (t *tileDec[T]) transformBlock(plane, baseX, baseY, txSz, x, y int) {
	f := t.f
	b := &t.b
	startX := baseX + 4*x
	startY := baseY + 4*y
	subX, subY := 0, 0
	if plane > 0 {
		subX, subY = f.subX, f.subY
	}
	row := (startY << subY) >> 2
	col := (startX << subX) >> 2
	sbMask := 15
	if f.seq.Use128 {
		sbMask = 31
	}
	sbRow := (row & sbMask) >> subY
	sbCol := (col & sbMask) >> subX
	stepX := int(txWidth[txSz]) >> 2
	stepY := int(txHeight[txSz]) >> 2
	maxX := (f.miCols * 4) >> subX
	maxY := (f.miRows * 4) >> subY
	if startX >= maxX || startY >= maxY {
		return
	}
	if !b.isInter {
		if plane == 0 && b.paletteSizeY != 0 || plane != 0 && b.paletteSizeUV != 0 {
			t.predictPalette(plane, startX, startY, x, y, txSz)
		} else {
			isCfl := plane > 0 && b.uvMode == uvCflPred
			mode := b.yMode
			if plane > 0 {
				mode = b.uvMode
				if isCfl {
					mode = dcPred
				}
			}
			availL, availU := b.availL, b.availU
			if plane > 0 {
				availL, availU = b.availLChroma, b.availUChroma
			}
			bd := &t.blockDecoded[plane]
			t.predictIntra(plane, startX, startY, availL || x > 0, availU || y > 0,
				bd[sbRow][sbCol+stepX+1], bd[sbRow+stepY+1][sbCol], mode,
				int(txWidthLog2[txSz]), int(txHeightLog2[txSz]))
			if isCfl {
				t.predictCfl(plane, startX, startY, txSz)
			}
		}
		if plane == 0 {
			b.maxLumaW = startX + stepX*4
			b.maxLumaH = startY + stepY*4
		}
	}
	if !b.skip {
		if eob := t.coeffs(plane, startX, startY, txSz); eob > 0 {
			t.reconstruct(plane, startX, startY, txSz, eob)
		}
	}
	lf := f.lfTxSize[plane]
	for i := range stepY {
		r := row>>subY + i
		if r >= f.miRows {
			break
		}
		for j := range stepX {
			if c := col>>subX + j; c < f.miCols {
				lf[r*f.miCols+c] = uint8(txSz)
			}
		}
	}
	bd := &t.blockDecoded[plane]
	for i := range stepY {
		for j := range stepX {
			if sbRow+i+1 < len(bd) && sbCol+j+1 < len(bd[0]) {
				bd[sbRow+i+1][sbCol+j+1] = true
			}
		}
	}
}

// getTxSet is get_tx_set (5.11.48).
func (t *tileDec[T]) getTxSet(txSz int) int {
	sqr := txSizeSqr[txSz]
	sqrUp := txSizeSqrUp[txSz]
	if sqrUp > tx32x32 {
		return txSetDctOnly
	}
	if t.b.isInter {
		if t.f.h.ReducedTxSet || sqrUp == tx32x32 {
			return txSetInter3
		}
		if sqr == tx16x16 {
			return txSetInter2
		}
		return txSetInter1
	}
	if sqrUp == tx32x32 {
		return txSetDctOnly
	}
	if t.f.h.ReducedTxSet || sqr == tx16x16 {
		return txSetIntra2
	}
	return txSetIntra1
}

// transformType is transform_type (5.11.47).
func (t *tileDec[T]) transformType(x4, y4, txSz int) {
	f := t.f
	b := &t.b
	set := t.getTxSet(txSz)
	txType := dctDct
	q := f.h.Quant.BaseQIdx
	if f.h.Seg.Enabled {
		q = f.h.QIndex(b.segID)
	}
	if set > 0 && q > 0 {
		sqr := txSizeSqr[txSz]
		if b.isInter {
			switch set {
			case txSetInter1:
				txType = int(txTypeInterInvSet1[t.s.symbol(t.cdf.interTxSet1[sqr][:])])
			case txSetInter2:
				txType = int(txTypeInterInvSet2[t.s.symbol(t.cdf.interTxSet2[:])])
			default:
				txType = int(txTypeInterInvSet3[t.s.bool(&t.cdf.interTxSet3[sqr])])
			}
		} else {
			intraDir := b.yMode
			if b.useFilterIntra {
				intraDir = int(filterIntraModeToIntraDir[b.filterIntraMode])
			}
			if set == txSetIntra1 {
				txType = int(txTypeIntraInvSet1[t.s.symbol(t.cdf.intraTxSet1[sqr][intraDir][:])])
			} else {
				txType = int(txTypeIntraInvSet2[t.s.symbol(t.cdf.intraTxSet2[sqr][intraDir][:])])
			}
		}
	}
	t.setTxTypes(x4, y4, txSz, txType)
}

func (t *tileDec[T]) setTxTypes(x4, y4, txSz, txType int) {
	f := t.f
	for j := range int(txHeight[txSz]) >> 2 {
		if y4+j >= f.miRows {
			break
		}
		o := (y4 + j) * f.miCols
		for i := range int(txWidth[txSz]) >> 2 {
			if x4+i < f.miCols {
				f.txType[o+x4+i] = uint8(txType)
			}
		}
	}
}

// computeTxType is compute_tx_type (5.11.40).
func (t *tileDec[T]) computeTxType(plane, txSz, blockX, blockY int) int {
	f := t.f
	b := &t.b
	if b.lossless || txSizeSqrUp[txSz] > tx32x32 {
		return dctDct
	}
	set := t.getTxSet(txSz)
	if plane == 0 {
		return int(f.txType[blockY*f.miCols+blockX])
	}
	var txType int
	if b.isInter {
		x4 := max(b.miCol, blockX<<f.subX)
		y4 := max(b.miRow, blockY<<f.subY)
		txType = int(f.txType[y4*f.miCols+x4])
		if !txTypeInSetInter[set][txType] {
			return dctDct
		}
		return txType
	}
	txType = int(modeToTxfm[b.uvMode])
	if !txTypeInSetIntra[set][txType] {
		return dctDct
	}
	return txType
}

// Transform classes.
const (
	txClass2D = iota
	txClassHoriz
	txClassVert
)

func txClass(txType int) int {
	switch txType {
	case vDct, vAdst, vFlipadst:
		return txClassVert
	case hDct, hAdst, hFlipadst:
		return txClassHoriz
	}
	return txClass2D
}

// getScan is get_scan (5.11.41).
func getScan(txSz, txType int) []uint16 {
	switch {
	case txSz == tx16x64:
		return defaultScan16x32[:]
	case txSz == tx64x16:
		return defaultScan32x16[:]
	case txSizeSqrUp[txSz] == tx64x64:
		return defaultScan32x32[:]
	}
	switch txType {
	case vDct, vAdst, vFlipadst:
		switch txSz {
		case tx4x4:
			return mrowScan4x4[:]
		case tx4x8:
			return mrowScan4x8[:]
		case tx8x4:
			return mrowScan8x4[:]
		case tx8x8:
			return mrowScan8x8[:]
		case tx8x16:
			return mrowScan8x16[:]
		case tx16x8:
			return mrowScan16x8[:]
		case tx16x16:
			return mrowScan16x16[:]
		case tx4x16:
			return mrowScan4x16[:]
		}
		return mrowScan16x4[:]
	case hDct, hAdst, hFlipadst:
		switch txSz {
		case tx4x4:
			return mcolScan4x4[:]
		case tx4x8:
			return mcolScan4x8[:]
		case tx8x4:
			return mcolScan8x4[:]
		case tx8x8:
			return mcolScan8x8[:]
		case tx8x16:
			return mcolScan8x16[:]
		case tx16x8:
			return mcolScan16x8[:]
		case tx16x16:
			return mcolScan16x16[:]
		case tx4x16:
			return mcolScan4x16[:]
		}
		return mcolScan16x4[:]
	}
	switch txSz {
	case tx4x4:
		return defaultScan4x4[:]
	case tx4x8:
		return defaultScan4x8[:]
	case tx8x4:
		return defaultScan8x4[:]
	case tx8x8:
		return defaultScan8x8[:]
	case tx8x16:
		return defaultScan8x16[:]
	case tx16x8:
		return defaultScan16x8[:]
	case tx16x16:
		return defaultScan16x16[:]
	case tx16x32:
		return defaultScan16x32[:]
	case tx32x16:
		return defaultScan32x16[:]
	case tx4x16:
		return defaultScan4x16[:]
	case tx16x4:
		return defaultScan16x4[:]
	case tx8x32:
		return defaultScan8x32[:]
	case tx32x8:
		return defaultScan32x8[:]
	}
	return defaultScan32x32[:]
}

var coeffBaseCtxOffset = [txSizesAll][5][5]uint8{
	{{0, 1, 6, 6, 0}, {1, 6, 6, 21, 0}, {6, 6, 21, 21, 0}, {6, 21, 21, 21, 0}, {0, 0, 0, 0, 0}},
	{{0, 1, 6, 6, 21}, {1, 6, 6, 21, 21}, {6, 6, 21, 21, 21}, {6, 21, 21, 21, 21}, {21, 21, 21, 21, 21}},
	{{0, 1, 6, 6, 21}, {1, 6, 6, 21, 21}, {6, 6, 21, 21, 21}, {6, 21, 21, 21, 21}, {21, 21, 21, 21, 21}},
	{{0, 1, 6, 6, 21}, {1, 6, 6, 21, 21}, {6, 6, 21, 21, 21}, {6, 21, 21, 21, 21}, {21, 21, 21, 21, 21}},
	{{0, 1, 6, 6, 21}, {1, 6, 6, 21, 21}, {6, 6, 21, 21, 21}, {6, 21, 21, 21, 21}, {21, 21, 21, 21, 21}},
	{{0, 11, 11, 11, 0}, {11, 11, 11, 11, 0}, {6, 6, 21, 21, 0}, {6, 21, 21, 21, 0}, {21, 21, 21, 21, 0}},
	{{0, 16, 6, 6, 21}, {16, 16, 6, 21, 21}, {16, 16, 21, 21, 21}, {16, 16, 21, 21, 21}, {0, 0, 0, 0, 0}},
	{{0, 11, 11, 11, 11}, {11, 11, 11, 11, 11}, {6, 6, 21, 21, 21}, {6, 21, 21, 21, 21}, {21, 21, 21, 21, 21}},
	{{0, 16, 6, 6, 21}, {16, 16, 6, 21, 21}, {16, 16, 21, 21, 21}, {16, 16, 21, 21, 21}, {16, 16, 21, 21, 21}},
	{{0, 11, 11, 11, 11}, {11, 11, 11, 11, 11}, {6, 6, 21, 21, 21}, {6, 21, 21, 21, 21}, {21, 21, 21, 21, 21}},
	{{0, 16, 6, 6, 21}, {16, 16, 6, 21, 21}, {16, 16, 21, 21, 21}, {16, 16, 21, 21, 21}, {16, 16, 21, 21, 21}},
	{{0, 11, 11, 11, 11}, {11, 11, 11, 11, 11}, {6, 6, 21, 21, 21}, {6, 21, 21, 21, 21}, {21, 21, 21, 21, 21}},
	{{0, 16, 6, 6, 21}, {16, 16, 6, 21, 21}, {16, 16, 21, 21, 21}, {16, 16, 21, 21, 21}, {16, 16, 21, 21, 21}},
	{{0, 11, 11, 11, 0}, {11, 11, 11, 11, 0}, {6, 6, 21, 21, 0}, {6, 21, 21, 21, 0}, {21, 21, 21, 21, 0}},
	{{0, 16, 6, 6, 21}, {16, 16, 6, 21, 21}, {16, 16, 21, 21, 21}, {16, 16, 21, 21, 21}, {0, 0, 0, 0, 0}},
	{{0, 11, 11, 11, 11}, {11, 11, 11, 11, 11}, {6, 6, 21, 21, 21}, {6, 21, 21, 21, 21}, {21, 21, 21, 21, 21}},
	{{0, 16, 6, 6, 21}, {16, 16, 6, 21, 21}, {16, 16, 21, 21, 21}, {16, 16, 21, 21, 21}, {16, 16, 21, 21, 21}},
	{{0, 11, 11, 11, 11}, {11, 11, 11, 11, 11}, {6, 6, 21, 21, 21}, {6, 21, 21, 21, 21}, {21, 21, 21, 21, 21}},
	{{0, 16, 6, 6, 21}, {16, 16, 6, 21, 21}, {16, 16, 21, 21, 21}, {16, 16, 21, 21, 21}, {16, 16, 21, 21, 21}},
}

var coeffBasePosCtxOffset = [3]uint8{26, 31, 36}

var magRefOffsetWithTxClass = [3][3][2]int8{
	{{0, 1}, {1, 0}, {1, 1}},
	{{0, 1}, {1, 0}, {0, 2}},
	{{0, 1}, {1, 0}, {2, 0}},
}

// coeffs is coeffs (5.11.39): it reads a transform block's coefficients
// into t.quant and returns eob.
func (t *tileDec[T]) coeffs(plane, startX, startY, txSz int) int {
	f := t.f
	x4 := startX >> 2
	y4 := startY >> 2
	w4 := int(txWidth[txSz]) >> 2
	h4 := int(txHeight[txSz]) >> 2
	txSzCtx := (int(txSizeSqr[txSz]) + int(txSizeSqrUp[txSz]) + 1) >> 1
	ptype := 0
	if plane > 0 {
		ptype = 1
	}
	segEob := min(1024, int(txWidth[txSz])*int(txHeight[txSz]))
	if txSz == tx16x64 || txSz == tx64x16 {
		segEob = 512
	}
	quant := t.quant[:segEob]
	clear(quant)
	maxX4, maxY4 := f.miCols, f.miRows
	if plane > 0 {
		maxX4 >>= f.subX
		maxY4 >>= f.subY
	}
	eob := 0
	culLevel := 0
	dcCategory := 0
	if t.s.bool(&t.cdf.txbSkip[txSzCtx][t.allZeroCtx(plane, txSz, x4, y4, w4, h4, maxX4, maxY4)]) != 0 {
		if plane == 0 {
			t.setTxTypes(x4, y4, txSz, dctDct)
		}
	} else {
		if plane == 0 {
			t.transformType(x4, y4, txSz)
		}
		txType := t.computeTxType(plane, txSz, x4, y4)
		t.planeTxType = txType
		scan := getScan(txSz, txType)
		class := txClass(txType)
		eobMultisize := min(int(txWidthLog2[txSz]), 5) + min(int(txHeightLog2[txSz]), 5) - 4
		ctx := 0
		if class != txClass2D {
			ctx = 1
		}
		var eobPt int
		switch eobMultisize {
		case 0:
			eobPt = t.s.symbol(t.cdf.eobPt16[ptype][ctx][:]) + 1
		case 1:
			eobPt = t.s.symbol(t.cdf.eobPt32[ptype][ctx][:]) + 1
		case 2:
			eobPt = t.s.symbol(t.cdf.eobPt64[ptype][ctx][:]) + 1
		case 3:
			eobPt = t.s.symbol(t.cdf.eobPt128[ptype][ctx][:]) + 1
		case 4:
			eobPt = t.s.symbol(t.cdf.eobPt256[ptype][ctx][:]) + 1
		case 5:
			eobPt = t.s.symbol(t.cdf.eobPt512[ptype][:]) + 1
		default:
			eobPt = t.s.symbol(t.cdf.eobPt1024[ptype][:]) + 1
		}
		eob = eobPt
		if eobPt >= 2 {
			eob = 1<<(eobPt-2) + 1
		}
		if eobShift := eobPt - 3; eobShift >= 0 {
			if t.s.bool(&t.cdf.eobExtra[txSzCtx][ptype][eobPt-3]) != 0 {
				eob += 1 << eobShift
			}
			for i := 1; i < max(0, eobPt-2); i++ {
				if t.s.literal(1) != 0 {
					eob += 1 << (max(0, eobPt-2) - 1 - i)
				}
			}
		}
		adj := adjustedTxSize[txSz]
		bwl := int(txWidthLog2[adj])
		height := int(txHeight[adj])
		width := 1 << bwl
		brCtxSz := min(txSzCtx, tx32x32)
		stride := width + levelPad
		levels := t.levels[:stride*(height+levelPad)]
		clear(levels)
		var sigOff [5]int
		for i, o := range sigRefDiffOffset[class] {
			sigOff[i] = int(o[0])*stride + int(o[1])
		}
		var brOff [3]int
		for i, o := range magRefOffsetWithTxClass[class] {
			brOff[i] = int(o[0])*stride + int(o[1])
		}
		for c := eob - 1; c >= 0; c-- {
			pos := int(scan[c])
			row, col := pos>>bwl, pos&(width-1)
			li := row*stride + col
			var level int
			if c == eob-1 {
				ctx := 3
				switch {
				case c == 0:
					ctx = 0
				case c <= (height<<bwl)/8:
					ctx = 1
				case c <= (height<<bwl)/4:
					ctx = 2
				}
				level = t.s.symbol(t.cdf.coeffBaseEob[txSzCtx][ptype][ctx][:]) + 1
			} else {
				level = t.s.symbol(t.cdf.coeffBase[txSzCtx][ptype][coeffBaseCtx(levels[li:], &sigOff, txSz, class, row, col)][:])
			}
			if level > 2 {
				brCdf := t.cdf.coeffBr[brCtxSz][ptype][coeffBrCtx(levels[li:], &brOff, class, row, col)][:]
				for range 4 {
					br := t.s.symbol(brCdf)
					level += br
					if br < 3 {
						break
					}
				}
			}
			levels[li] = uint8(level)
			quant[pos] = int32(level)
		}
		for c := range eob {
			pos := int(scan[c])
			q := quant[pos]
			sign := 0
			if q != 0 {
				if c == 0 {
					sign = t.s.bool(&t.cdf.dcSign[ptype][t.dcSignCtx(plane, x4, y4, w4, h4, maxX4, maxY4)])
				} else {
					sign = t.s.literal(1)
				}
			}
			if q > 14 {
				q = int32(t.s.golomb()) + 15
			}
			if pos == 0 && q > 0 {
				dcCategory = 2 - sign
			}
			q &= 0xfffff
			culLevel += int(q)
			if sign != 0 {
				q = -q
			}
			quant[pos] = q
		}
		culLevel = min(63, culLevel)
	}
	for i := range w4 {
		f.aboveLevel[plane][x4+i] = uint8(culLevel)
		f.aboveDc[plane][x4+i] = uint8(dcCategory)
	}
	for i := range h4 {
		f.leftLevel[plane][y4+i] = uint8(culLevel)
		f.leftDc[plane][y4+i] = uint8(dcCategory)
	}
	return eob
}

// levelPad is the margin of zeros the levels of a transform block keep
// past its right and bottom edges, as far as the contexts look.
const levelPad = 4

// coeffBaseCtx is the context of coeff_base (spec 8.3.2) for the level at
// l[0] of a block whose levels are padded by levelPad, its neighbours at
// the offsets off.
func coeffBaseCtx(l []uint8, off *[5]int, txSz, class, row, col int) int {
	mag := 0
	for _, o := range off {
		mag += int(min(l[o], 3))
	}
	ctx := min((mag+1)>>1, 4)
	if class == txClass2D {
		if row|col == 0 {
			return 0
		}
		return ctx + int(coeffBaseCtxOffset[txSz][min(row, 4)][min(col, 4)])
	}
	idx := col
	if class == txClassVert {
		idx = row
	}
	return ctx + int(coeffBasePosCtxOffset[min(idx, 2)])
}

// coeffBrCtx is the context of coeff_br (spec 8.3.2), as coeffBaseCtx.
func coeffBrCtx(l []uint8, off *[3]int, class, row, col int) int {
	mag := int(l[off[0]]) + int(l[off[1]]) + int(l[off[2]])
	mag = min((mag+1)>>1, 6)
	switch {
	case row|col == 0:
		return mag
	case class == txClass2D:
		if row < 2 && col < 2 {
			return mag + 7
		}
	case class == txClassHoriz:
		if col == 0 {
			return mag + 7
		}
	default:
		if row == 0 {
			return mag + 7
		}
	}
	return mag + 14
}

func (t *tileDec[T]) allZeroCtx(plane, txSz, x4, y4, w4, h4, maxX4, maxY4 int) int {
	f := t.f
	w := int(txWidth[txSz])
	h := int(txHeight[txSz])
	bsize := f.planeResidualSize(t.b.miSize, plane)
	bw := 4 * int(num4x4BlocksWide[bsize])
	bh := 4 * int(num4x4BlocksHigh[bsize])
	if plane == 0 {
		top, left := 0, 0
		for k := range w4 {
			if x4+k < maxX4 {
				top = max(top, int(f.aboveLevel[plane][x4+k]))
			}
		}
		for k := range h4 {
			if y4+k < maxY4 {
				left = max(left, int(f.leftLevel[plane][y4+k]))
			}
		}
		top = min(top, 255)
		left = min(left, 255)
		switch {
		case bw == w && bh == h:
			return 0
		case top == 0 && left == 0:
			return 1
		case top == 0 || left == 0:
			if max(top, left) > 3 {
				return 3
			}
			return 2
		case max(top, left) <= 3:
			return 4
		case min(top, left) <= 3:
			return 5
		}
		return 6
	}
	above, left := uint8(0), uint8(0)
	for i := range w4 {
		if x4+i < maxX4 {
			above |= f.aboveLevel[plane][x4+i] | f.aboveDc[plane][x4+i]
		}
	}
	for i := range h4 {
		if y4+i < maxY4 {
			left |= f.leftLevel[plane][y4+i] | f.leftDc[plane][y4+i]
		}
	}
	ctx := 7
	if above != 0 {
		ctx++
	}
	if left != 0 {
		ctx++
	}
	if bw*bh > w*h {
		ctx += 3
	}
	return ctx
}

func (t *tileDec[T]) dcSignCtx(plane, x4, y4, w4, h4, maxX4, maxY4 int) int {
	f := t.f
	dcSign := 0
	for k := range w4 {
		if x4+k < maxX4 {
			switch f.aboveDc[plane][x4+k] {
			case 1:
				dcSign--
			case 2:
				dcSign++
			}
		}
	}
	for k := range h4 {
		if y4+k < maxY4 {
			switch f.leftDc[plane][y4+k] {
			case 1:
				dcSign--
			case 2:
				dcSign++
			}
		}
	}
	switch {
	case dcSign < 0:
		return 1
	case dcSign > 0:
		return 2
	}
	return 0
}

// paletteTokens is palette_tokens (5.11.49).
func (t *tileDec[T]) paletteTokens() {
	f := t.f
	b := &t.b
	bh, bw := 4*b.bh4, 4*b.bw4
	onH := min(bh, (f.miRows-b.miRow)*4)
	onW := min(bw, (f.miCols-b.miCol)*4)
	if b.paletteSizeY != 0 {
		t.colorMap(t.colorMapY[:], bw, bh, onW, onH, b.paletteSizeY, 0)
		t.mapStride[0] = bw
	}
	if b.paletteSizeUV != 0 {
		bh >>= f.subY
		bw >>= f.subX
		onH >>= f.subY
		onW >>= f.subX
		if bw < 4 {
			bw += 2
			onW += 2
		}
		if bh < 4 {
			bh += 2
			onH += 2
		}
		t.colorMap(t.colorMapUV[:], bw, bh, onW, onH, b.paletteSizeUV, 1)
		t.mapStride[1] = bw
	}
}

// colorMap reads a color index map, stored with a stride of bw.
func (t *tileDec[T]) colorMap(m []uint8, bw, bh, onW, onH, n, plane int) {
	m[0] = uint8(t.s.uniform(n))
	for i := 1; i < onH+onW-1; i++ {
		for j := min(i, onW-1); j >= max(0, i-onH+1); j-- {
			var order [8]uint8
			hash := paletteColorContextOf(m, bw, i-j, j, n, &order)
			ctx := int(paletteColorContext[hash])
			var idx int
			switch {
			case plane == 0 && n == 2:
				idx = t.s.symbol(t.cdf.paletteYColor2[ctx][:])
			case plane == 0 && n == 3:
				idx = t.s.symbol(t.cdf.paletteYColor3[ctx][:])
			case plane == 0 && n == 4:
				idx = t.s.symbol(t.cdf.paletteYColor4[ctx][:])
			case plane == 0 && n == 5:
				idx = t.s.symbol(t.cdf.paletteYColor5[ctx][:])
			case plane == 0 && n == 6:
				idx = t.s.symbol(t.cdf.paletteYColor6[ctx][:])
			case plane == 0 && n == 7:
				idx = t.s.symbol(t.cdf.paletteYColor7[ctx][:])
			case plane == 0:
				idx = t.s.symbol(t.cdf.paletteYColor8[ctx][:])
			case n == 2:
				idx = t.s.symbol(t.cdf.paletteUVColor2[ctx][:])
			case n == 3:
				idx = t.s.symbol(t.cdf.paletteUVColor3[ctx][:])
			case n == 4:
				idx = t.s.symbol(t.cdf.paletteUVColor4[ctx][:])
			case n == 5:
				idx = t.s.symbol(t.cdf.paletteUVColor5[ctx][:])
			case n == 6:
				idx = t.s.symbol(t.cdf.paletteUVColor6[ctx][:])
			case n == 7:
				idx = t.s.symbol(t.cdf.paletteUVColor7[ctx][:])
			default:
				idx = t.s.symbol(t.cdf.paletteUVColor8[ctx][:])
			}
			m[(i-j)*bw+j] = order[idx]
		}
	}
	for i := range onH {
		for j := onW; j < bw; j++ {
			m[i*bw+j] = m[i*bw+onW-1]
		}
	}
	for i := onH; i < bh; i++ {
		copy(m[i*bw:i*bw+bw], m[(onH-1)*bw:])
	}
}

// paletteColorContextOf is get_palette_color_context (5.11.50); it returns
// ColorContextHash and fills order with ColorOrder.
func paletteColorContextOf(m []uint8, stride, r, c, n int, order *[8]uint8) int {
	var scores [8]int
	for i := range order {
		order[i] = uint8(i)
	}
	if c > 0 {
		scores[m[r*stride+c-1]] += 2
	}
	if r > 0 && c > 0 {
		scores[m[(r-1)*stride+c-1]]++
	}
	if r > 0 {
		scores[m[(r-1)*stride+c]] += 2
	}
	for i := range 3 {
		maxScore := scores[i]
		maxIdx := i
		for j := i + 1; j < n; j++ {
			if scores[j] > maxScore {
				maxScore = scores[j]
				maxIdx = j
			}
		}
		if maxIdx != i {
			maxScore = scores[maxIdx]
			maxOrder := order[maxIdx]
			for k := maxIdx; k > i; k-- {
				scores[k] = scores[k-1]
				order[k] = order[k-1]
			}
			scores[i] = maxScore
			order[i] = maxOrder
		}
	}
	return scores[0]*1 + scores[1]*2 + scores[2]*2
}

var (
	wienerTapsMin = [3]int{-5, -23, -17}
	wienerTapsMax = [3]int{10, 8, 46}
	wienerTapsK   = [3]int{1, 2, 3}
	sgrprojXqdMin = [2]int{-96, -32}
	sgrprojXqdMax = [2]int{31, 95}
)

// readLR is read_lr (5.11.57).
func (t *tileDec[T]) readLR(r, c, bSize int) {
	f := t.f
	h := f.h
	if h.AllowIntrabc {
		return
	}
	w := int(num4x4BlocksWide[bSize])
	hh := int(num4x4BlocksHigh[bSize])
	for plane := range f.numPlanes {
		if h.LR.Type[plane] == RestoreNone {
			continue
		}
		subX, subY := 0, 0
		if plane > 0 {
			subX, subY = f.subX, f.subY
		}
		unitSize := h.LR.Size[plane]
		unitRows, unitCols := f.lrRows[plane], f.lrCols[plane]
		rowStart := (r*(4>>subY) + unitSize - 1) / unitSize
		rowEnd := min(unitRows, ((r+hh)*(4>>subY)+unitSize-1)/unitSize)
		num, den := 4>>subX, unitSize
		if h.UseSuperres {
			num = (4 >> subX) * h.SuperresDenom
			den = unitSize * 8
		}
		colStart := (c*num + den - 1) / den
		colEnd := min(unitCols, ((c+w)*num+den-1)/den)
		for ur := rowStart; ur < rowEnd; ur++ {
			for uc := colStart; uc < colEnd; uc++ {
				t.readLRUnit(plane, ur, uc)
			}
		}
	}
}

// readLRUnit is read_lr_unit (5.11.58).
func (t *tileDec[T]) readLRUnit(plane, row, col int) {
	f := t.f
	u := &f.lr[plane][row*f.lrCols[plane]+col]
	var typ int
	switch f.h.LR.Type[plane] {
	case RestoreWiener:
		if t.s.bool(&t.cdf.useWiener) != 0 {
			typ = RestoreWiener
		}
	case RestoreSgrproj:
		if t.s.bool(&t.cdf.useSgrproj) != 0 {
			typ = RestoreSgrproj
		}
	default:
		typ = t.s.symbol(t.cdf.restorationType[:])
	}
	*u = lrUnit{typ: typ}
	switch typ {
	case RestoreWiener:
		for pass := range 2 {
			first := 0
			if plane > 0 {
				first = 1
			}
			for j := first; j < 3; j++ {
				v := t.signedSubexpBool(wienerTapsMin[j], wienerTapsMax[j]+1, wienerTapsK[j], t.refLrWiener[plane][pass][j])
				u.wiener[pass][j] = v
				t.refLrWiener[plane][pass][j] = v
			}
		}
	case RestoreSgrproj:
		set := t.s.literal(4)
		u.sgrSet = set
		for i := range 2 {
			radius := sgrParams[set][i*2]
			lo, hi := sgrprojXqdMin[i], sgrprojXqdMax[i]
			v := 0
			if radius != 0 {
				v = t.signedSubexpBool(lo, hi+1, 4, t.refSgrXqd[plane][i])
			} else if i == 1 {
				v = min(max(1<<7-t.refSgrXqd[plane][0], lo), hi)
			}
			u.xqd[i] = v
			t.refSgrXqd[plane][i] = v
		}
	}
}

// signedSubexpBool is decode_signed_subexp_with_ref_bool (5.11.58).
func (t *tileDec[T]) signedSubexpBool(low, high, k, r int) int {
	mx := high - low
	r -= low
	v := t.subexpBool(mx, k)
	if r<<1 <= mx {
		return inverseRecenter(r, v) + low
	}
	return mx - 1 - inverseRecenter(mx-1-r, v) + low
}

func (t *tileDec[T]) subexpBool(numSyms, k int) int {
	i, mk := 0, 0
	for {
		b2 := k
		if i != 0 {
			b2 = k + i - 1
		}
		a := 1 << b2
		if numSyms <= mk+3*a {
			return t.s.uniform(numSyms-mk) + mk
		}
		if t.s.literal(1) == 0 {
			return t.s.literal(b2) + mk
		}
		i++
		mk += a
	}
}
