package av1

// mvec is a motion vector: row then column, in eighths of a sample.
type mvec [2]int32

// blockInfo is what the spec keeps per 4x4 position of a decoded block
// (decode_block's YModes, RefFrames, Mvs, IsInters, ...), once per block;
// the frame's grid points each position at its block.
type blockInfo struct {
	size          uint8
	skip          bool
	skipMode      bool
	isInter       bool
	useIntrabc    bool
	segID         uint8
	yMode         uint8
	uvMode        uint8
	refFrame      [2]int8
	mv            [2]mvec
	interp        [2]uint8
	compGroupIdx  uint8
	compoundIdx   uint8
	motionMode    uint8
	txSize        uint8
	paletteSize   [2]uint8
	paletteColors [2][8]uint16
	deltaLF       [4]int8
}

// blockState is the current block's syntax elements and derived values
// (the spec's MiRow, MiSize, YMode, ... while decode_block runs).
type blockState struct {
	miRow, miCol, miSize int
	bw4, bh4             int
	hasChroma            bool
	availU, availL       bool
	availUChroma         bool
	availLChroma         bool

	skip, skipMode, isInter, useIntrabc bool
	segID                               int
	lossless                            bool
	yMode, uvMode                       int
	angleDeltaY, angleDeltaUV           int
	cflAlphaU, cflAlphaV                int
	useFilterIntra                      bool
	filterIntraMode                     int
	paletteSizeY, paletteSizeUV         int
	paletteY, paletteU, paletteV        [8]uint16
	refFrame                            [2]int
	mv                                  [2]mvec
	predMv                              [2]mvec
	interp                              [2]int
	motionMode                          int
	interintra                          bool
	interintraMode                      int
	wedgeInterintra                     bool
	wedgeIndex, wedgeSign               int
	maskType                            int
	compoundType                        int
	compGroupIdx, compoundIdx           int
	refMvIdx                            int
	txSize                              int
	maxLumaW, maxLumaH                  int

	leftRefFrame, aboveRefFrame [2]int
	leftIntra, aboveIntra       bool
	leftSingle, aboveSingle     bool

	info *blockInfo
}

// tileDec decodes one tile (decode_tile): the symbol decoder, the tile's
// CDFs and the contexts the spec keeps across its blocks.
type tileDec[T pixel] struct {
	f   *frameDec[T]
	s   msac
	cdf cdfs

	miRowStart, miRowEnd int
	miColStart, miColEnd int
	currentQIndex        int
	deltaLF              [4]int
	readDeltas           bool
	refSgrXqd            [3][2]int
	refLrWiener          [3][2][3]int

	// blockDecoded[plane][y+1][x+1] is the spec's BlockDecoded within the
	// superblock.
	blockDecoded [3][34][34]bool

	b blockState

	// Scratch.
	quant      [1024]int32
	levels     [(32 + levelPad) * (32 + levelPad)]uint8
	colorMapY  [64 * 64]uint8
	colorMapUV [64 * 64]uint8
	mapStride  [2]int
	mvs        mvStack
	itx        itx
	txp        txParams
	is         intraScratch
	ip         intraParams
	cp         cflParams
	ms         interScratch
	preds      [2][128 * 128]int32
	tmp        [2][128 * 128]int16
	emu        [135*135 + 16]T
	obmcPred   [128 * 32]int32
	mask       [128 * 128]uint8

	localValid bool
	localWarp  warpModel
	globalWarp [2]warpModel

	planeTxType int
}

const (
	refNone  = -1
	refIntra = 0
)

// decodeTile is decode_tile (5.11.2).
func (t *tileDec[T]) decodeTile() error {
	f := t.f
	f.clearAboveContext(t.miColStart, t.miColEnd)
	t.deltaLF = [4]int{}
	for p := range f.numPlanes {
		for pass := range 2 {
			t.refSgrXqd[p] = [2]int{-32, 31}
			t.refLrWiener[p][pass] = [3]int{3, -7, 15}
		}
	}
	sbSize := block64x64
	if f.seq.Use128 {
		sbSize = block128x128
	}
	sb4 := int(num4x4BlocksWide[sbSize])
	for r := t.miRowStart; r < t.miRowEnd; r += sb4 {
		f.clearLeftContext(r, sb4)
		for c := t.miColStart; c < t.miColEnd; c += sb4 {
			t.readDeltas = f.h.DeltaQPresent
			f.clearCdef(r, c)
			t.clearBlockDecoded(r, c, sb4)
			t.readLR(r, c, sbSize)
			if err := t.decodePartition(r, c, sbSize); err != nil {
				return err
			}
		}
	}
	return nil
}

// clearBlockDecoded is clear_block_decoded_flags (5.11.3).
func (t *tileDec[T]) clearBlockDecoded(r, c, sb4 int) {
	f := t.f
	for p := range f.numPlanes {
		subX, subY := 0, 0
		if p > 0 {
			subX, subY = f.subX, f.subY
		}
		sbW4 := (t.miColEnd - c) >> subX
		sbH4 := (t.miRowEnd - r) >> subY
		bd := &t.blockDecoded[p]
		for y := -1; y <= sb4>>subY; y++ {
			row := bd[y+1][:sb4>>subX+2]
			clear(row)
			n := 0
			switch {
			case y < 0:
				n = min(max(sbW4+1, 0), len(row))
			case y < sbH4:
				n = 1
			}
			for x := range row[:n] {
				row[x] = true
			}
		}
		bd[sb4>>subY+1][0] = false
	}
}

func (t *tileDec[T]) isInside(r, c int) bool {
	return c >= t.miColStart && c < t.miColEnd && r >= t.miRowStart && r < t.miRowEnd
}

// decodePartition is decode_partition (5.11.4).
func (t *tileDec[T]) decodePartition(r, c, bSize int) error {
	f := t.f
	if r >= f.miRows || c >= f.miCols {
		return nil
	}
	availU := t.isInside(r-1, c)
	availL := t.isInside(r, c-1)
	num4x4 := int(num4x4BlocksWide[bSize])
	half := num4x4 >> 1
	quarter := half >> 1
	hasRows := r+half < f.miRows
	hasCols := c+half < f.miCols
	partition := partitionSplit
	switch {
	case bSize < block8x8:
		partition = partitionNone
	case hasRows && hasCols:
		partition = t.s.symbol(t.partitionCdf(r, c, bSize, availU, availL))
	case hasCols:
		if t.s.boolProb(t.splitOrHorzProb(r, c, bSize, availU, availL)) == 0 {
			partition = partitionHorz
		}
	case hasRows:
		if t.s.boolProb(t.splitOrVertProb(r, c, bSize, availU, availL)) == 0 {
			partition = partitionVert
		}
	}
	// dav1d fails a 4:2:2 frame on a partition that splits a block
	// vertically into halves or quarters.
	if f.subX == 1 && f.subY == 0 && f.numPlanes > 1 {
		switch partition {
		case partitionVert, partitionVert4, partitionVertA, partitionVertB:
			return ErrFormat
		}
	}
	subSize := int(partitionSubsize[partition][bSize])
	splitSize := int(partitionSubsize[partitionSplit][bSize])
	var err error
	block := func(r, c, s int) {
		if err == nil {
			err = t.decodeBlock(r, c, s)
		}
	}
	switch partition {
	case partitionNone:
		block(r, c, subSize)
	case partitionHorz:
		block(r, c, subSize)
		if hasRows {
			block(r+half, c, subSize)
		}
	case partitionVert:
		block(r, c, subSize)
		if hasCols {
			block(r, c+half, subSize)
		}
	case partitionSplit:
		for _, o := range [4][2]int{{0, 0}, {0, half}, {half, 0}, {half, half}} {
			if err == nil {
				err = t.decodePartition(r+o[0], c+o[1], subSize)
			}
		}
	case partitionHorzA:
		block(r, c, splitSize)
		block(r, c+half, splitSize)
		block(r+half, c, subSize)
	case partitionHorzB:
		block(r, c, subSize)
		block(r+half, c, splitSize)
		block(r+half, c+half, splitSize)
	case partitionVertA:
		block(r, c, splitSize)
		block(r+half, c, splitSize)
		block(r, c+half, subSize)
	case partitionVertB:
		block(r, c, subSize)
		block(r, c+half, splitSize)
		block(r+half, c+half, splitSize)
	case partitionHorz4:
		for i := range 4 {
			if i < 3 || r+quarter*3 < f.miRows {
				block(r+quarter*i, c, subSize)
			}
		}
	case partitionVert4:
		for i := range 4 {
			if i < 3 || c+quarter*3 < f.miCols {
				block(r, c+quarter*i, subSize)
			}
		}
	}
	return err
}

// partitionCtx is the partition context of 8.3.2.
func (t *tileDec[T]) partitionCtx(r, c, bSize int, availU, availL bool) int {
	f := t.f
	bsl := miWidthLog2[bSize]
	ctx := 0
	if availU && miWidthLog2[f.block(r-1, c).size] < bsl {
		ctx++
	}
	if availL && miHeightLog2[f.block(r, c-1).size] < bsl {
		ctx += 2
	}
	return ctx
}

func (t *tileDec[T]) partitionCdf(r, c, bSize int, availU, availL bool) []uint16 {
	ctx := t.partitionCtx(r, c, bSize, availU, availL)
	switch miWidthLog2[bSize] {
	case 1:
		return t.cdf.partitionW8[ctx][:]
	case 2:
		return t.cdf.partitionW16[ctx][:]
	case 3:
		return t.cdf.partitionW32[ctx][:]
	case 4:
		return t.cdf.partitionW64[ctx][:]
	}
	return t.cdf.partitionW128[ctx][:]
}

// symProb is the probability of symbol k of an inverted CDF.
func symProb(cdf []uint16, k int) uint32 {
	if k == 0 {
		return 32768 - uint32(cdf[0])
	}
	return uint32(cdf[k-1]) - uint32(cdf[k])
}

// splitOrHorzProb is the probability of split_or_horz being 1 (8.3.2), as
// dav1d's gather_top_partition_prob computes it.
func (t *tileDec[T]) splitOrHorzProb(r, c, bSize int, availU, availL bool) uint32 {
	cdf := t.partitionCdf(r, c, bSize, availU, availL)
	p := symProb(cdf, partitionVert) + symProb(cdf, partitionSplit) + symProb(cdf, partitionHorzA) +
		symProb(cdf, partitionVertA) + symProb(cdf, partitionVertB)
	if bSize != block128x128 {
		p += symProb(cdf, partitionVert4)
	}
	return p
}

func (t *tileDec[T]) splitOrVertProb(r, c, bSize int, availU, availL bool) uint32 {
	cdf := t.partitionCdf(r, c, bSize, availU, availL)
	p := symProb(cdf, partitionHorz) + symProb(cdf, partitionSplit) + symProb(cdf, partitionHorzA) +
		symProb(cdf, partitionHorzB) + symProb(cdf, partitionVertA)
	if bSize != block128x128 {
		p += symProb(cdf, partitionHorz4)
	}
	return p
}

// decodeBlock is decode_block (5.11.5).
func (t *tileDec[T]) decodeBlock(r, c, subSize int) error {
	f := t.f
	b := &t.b
	*b = blockState{}
	b.miRow, b.miCol, b.miSize = r, c, subSize
	b.bw4 = int(num4x4BlocksWide[subSize])
	b.bh4 = int(num4x4BlocksHigh[subSize])
	switch {
	case b.bh4 == 1 && f.subY != 0 && r&1 == 0:
	case b.bw4 == 1 && f.subX != 0 && c&1 == 0:
	default:
		b.hasChroma = f.numPlanes > 1
	}
	b.availU = t.isInside(r-1, c)
	b.availL = t.isInside(r, c-1)
	if b.hasChroma {
		b.availUChroma, b.availLChroma = b.availU, b.availL
		if f.subY != 0 && b.bh4 == 1 {
			b.availUChroma = t.isInside(r-2, c)
		}
		if f.subX != 0 && b.bw4 == 1 {
			b.availLChroma = t.isInside(r, c-2)
		}
	}
	b.info = f.newBlock(r, c, b.bw4, b.bh4)
	b.refFrame = [2]int{refIntra, refNone}
	if f.h.FrameIsIntra() {
		t.intraFrameModeInfo()
	} else {
		t.interFrameModeInfo()
	}
	t.paletteTokens()
	t.readBlockTxSize()
	if b.skip {
		t.resetBlockContext()
	}
	t.storeModes()
	if err := t.computePrediction(); err != nil {
		return err
	}
	t.residual()
	return nil
}

// storeModes fills the block's entry of the frame's mode info.
func (t *tileDec[T]) storeModes() {
	b := &t.b
	in := b.info
	in.size = uint8(b.miSize)
	in.skip, in.skipMode, in.isInter, in.useIntrabc = b.skip, b.skipMode, b.isInter, b.useIntrabc
	in.segID = uint8(b.segID)
	in.yMode, in.uvMode = uint8(b.yMode), uint8(b.uvMode)
	in.refFrame = [2]int8{int8(b.refFrame[0]), int8(b.refFrame[1])}
	in.mv = b.mv
	in.interp = [2]uint8{uint8(b.interp[0]), uint8(b.interp[1])}
	in.compGroupIdx, in.compoundIdx = uint8(b.compGroupIdx), uint8(b.compoundIdx)
	in.motionMode = uint8(b.motionMode)
	in.txSize = uint8(b.txSize)
	in.paletteSize = [2]uint8{uint8(b.paletteSizeY), uint8(b.paletteSizeUV)}
	copy(in.paletteColors[0][:], b.paletteY[:b.paletteSizeY])
	copy(in.paletteColors[1][:], b.paletteU[:b.paletteSizeUV])
	for i := range 4 {
		in.deltaLF[i] = int8(t.deltaLF[i])
	}
}

// resetBlockContext is reset_block_context (5.11.5).
func (t *tileDec[T]) resetBlockContext() {
	f := t.f
	b := &t.b
	n := 1
	if b.hasChroma {
		n = 3
	}
	for p := range n {
		subX, subY := 0, 0
		if p > 0 {
			subX, subY = f.subX, f.subY
		}
		for i := b.miCol >> subX; i < (b.miCol+b.bw4)>>subX; i++ {
			f.aboveLevel[p][i] = 0
			f.aboveDc[p][i] = 0
		}
		for i := b.miRow >> subY; i < (b.miRow+b.bh4)>>subY; i++ {
			f.leftLevel[p][i] = 0
			f.leftDc[p][i] = 0
		}
	}
}

func (t *tileDec[T]) segFeatureActive(feature int) bool {
	s := &t.f.h.Seg
	return s.Enabled && s.FeatureEnabled[t.b.segID][feature]
}
