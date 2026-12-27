package vp9

import "github.com/samyfodil/avrid/kern"

// Block sizes, BLOCK_*.
const (
	block4x4 = iota
	block4x8
	block8x4
	block8x8
	block8x16
	block16x8
	block16x16
	block16x32
	block32x16
	block32x32
	block32x64
	block64x32
	block64x64
	blockInvalid
)

var (
	sizeGroup   = [13]uint8{0, 0, 0, 1, 1, 1, 2, 2, 2, 3, 3, 3, 3}
	maxTxSize   = [13]uint8{0, 0, 0, 1, 1, 1, 2, 2, 2, 3, 3, 3, 3}
	txModeMax   = [5]uint8{0, 1, 2, 3, 3}
	num8x8Wide  = [13]uint8{1, 1, 1, 1, 1, 2, 2, 2, 4, 4, 4, 8, 8}
	num8x8High  = [13]uint8{1, 1, 1, 1, 2, 1, 2, 4, 2, 4, 8, 4, 8}
	txTypeIntra = [10]uint8{0, 1, 2, 0, 3, 1, 2, 2, 1, 3}

	mode2Counter     = [14]uint8{9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 0, 0, 3, 1}
	counterToContext = [19]uint8{2, 3, 4, 1, 3, 9, 0, 9, 9, 5, 5, 9, 5, 9, 9, 9, 9, 9, 6}
	subblockOfColumn = [4][2]uint8{{1, 2}, {1, 3}, {3, 2}, {3, 3}}
)

// mvRefBlocks is mv_ref_blocks: the neighbours, {row, col} in 8×8 units,
// motion vector prediction looks at for each block size.
var mvRefBlocks = [13][8][2]int8{
	{{-1, 0}, {0, -1}, {-1, -1}, {-2, 0}, {0, -2}, {-2, -1}, {-1, -2}, {-2, -2}},
	{{-1, 0}, {0, -1}, {-1, -1}, {-2, 0}, {0, -2}, {-2, -1}, {-1, -2}, {-2, -2}},
	{{-1, 0}, {0, -1}, {-1, -1}, {-2, 0}, {0, -2}, {-2, -1}, {-1, -2}, {-2, -2}},
	{{-1, 0}, {0, -1}, {-1, -1}, {-2, 0}, {0, -2}, {-2, -1}, {-1, -2}, {-2, -2}},
	{{0, -1}, {-1, 0}, {1, -1}, {-1, -1}, {0, -2}, {-2, 0}, {-2, -1}, {-1, -2}},
	{{-1, 0}, {0, -1}, {-1, 1}, {-1, -1}, {-2, 0}, {0, -2}, {-1, -2}, {-2, -1}},
	{{-1, 0}, {0, -1}, {-1, 1}, {1, -1}, {-1, -1}, {-3, 0}, {0, -3}, {-3, -3}},
	{{0, -1}, {-1, 0}, {2, -1}, {-1, -1}, {-1, 1}, {0, -3}, {-3, 0}, {-3, -3}},
	{{-1, 0}, {0, -1}, {-1, 2}, {-1, -1}, {1, -1}, {-3, 0}, {0, -3}, {-3, -3}},
	{{-1, 1}, {1, -1}, {-1, 2}, {2, -1}, {-1, -1}, {-3, 0}, {0, -3}, {-3, -3}},
	{{0, -1}, {-1, 0}, {4, -1}, {-1, 2}, {-1, -1}, {0, -3}, {-3, 0}, {2, -1}},
	{{-1, 0}, {0, -1}, {-1, 4}, {2, -1}, {-1, -1}, {-3, 0}, {0, -3}, {-1, 2}},
	{{-1, 3}, {3, -1}, {-1, 4}, {4, -1}, {-1, -1}, {-1, 0}, {0, -1}, {-1, 6}},
}

type bmode struct {
	mode uint8
	mv   [2]mv
}

// modeInfo is libvpx's MODE_INFO.
type modeInfo struct {
	sbType  uint8
	mode    uint8
	uvMode  uint8
	txSize  uint8
	skip    bool
	segID   uint8
	segPred bool
	interp  uint8
	ref     [2]int8
	mv      [2]mv
	bmi     [4]bmode
}

func (m *modeInfo) inter() bool    { return m.ref[0] > 0 }
func (m *modeInfo) compound() bool { return m.ref[1] > 0 }

func (m *modeInfo) yMode(b int) uint8 {
	if m.sbType < block8x8 {
		return m.bmi[b].mode
	}
	return m.mode
}

// tile is a tile's decoding state, libvpx's TileWorkerData and the
// MACROBLOCKD of the block being decoded.
type tile struct {
	d                *Decoder
	b                boolDec
	colStart, colEnd int
	left             [3][16]uint8
	leftSeg          [8]uint8
	coef             [32 * 32]int32
	txTmp            txScratch
	td               any // the tile's *tileDec, kept from frame to frame
	cache            [32 * 32]uint8

	miRow, miCol   int
	idx            int // of the block's mode info
	mi             *modeInfo
	above, leftMi  *modeInfo
	toLeft, toTop  int // mb_to_*_edge, in 1/8 samples
	toRight, toBot int
	bw, bh         int // in 8×8 units
	bwl, bhl       int // log2 in 4×4 units
	xmis, ymis     int
	bmodeWl        int
	bmodeHl        int
	maxWide        int
	maxHigh        int
	err            error
}

// decodeTiles is decode_tiles.
func (d *Decoder) decodeTiles(data []byte) (int, error) {
	h := &d.h
	cols, rows := 1<<h.tileColsLog2, 1<<h.tileRowsLog2
	for i := range d.aboveCtx {
		clear(d.aboveCtx[i])
	}
	clear(d.aboveSeg)
	if cap(d.tiles) < cols {
		d.tiles = make([]tile, cols)
	}
	d.tiles = d.tiles[:cols]
	end := 0
	for tr := range rows {
		rowStart, rowEnd := tileOffset(tr, d.miRows, h.tileRowsLog2), tileOffset(tr+1, d.miRows, h.tileRowsLog2)
		for tc := range cols {
			last := tr == rows-1 && tc == cols-1
			size := len(data)
			if !last {
				if len(data) < 4 {
					return 0, ErrFormat
				}
				size = int(data[0])<<24 | int(data[1])<<16 | int(data[2])<<8 | int(data[3])
				data = data[4:]
				end += 4
				if size > len(data) {
					return 0, ErrFormat
				}
			}
			if size == 0 {
				return 0, ErrFormat
			}
			t := &d.tiles[tc]
			*t = tile{d: d, td: t.td}
			t.colStart, t.colEnd = tileOffset(tc, d.miCols, h.tileColsLog2), tileOffset(tc+1, d.miCols, h.tileColsLog2)
			if !t.b.init(data[:size]) {
				return 0, ErrFormat
			}
			if !last {
				end += size
			}
			data = data[size:]
		}
		for tc := range cols {
			t := &d.tiles[tc]
			var err error
			if d.h.depth > 8 {
				err = decodeTileRows[uint16](t, rowStart, rowEnd)
			} else {
				err = decodeTileRows[uint8](t, rowStart, rowEnd)
			}
			if err != nil {
				return 0, err
			}
		}
	}
	return end + d.tiles[cols-1].b.end(), nil
}

// planes are a frame's planes as samples.
type planes[T pixel] struct {
	p      [3][]T
	stride [3]int
	buf    *frameBuf
}

func planesOf[T pixel](b *frameBuf) planes[T] {
	return planes[T]{p: [3][]T{pix[T](b.planes[0]), pix[T](b.planes[1]), pix[T](b.planes[2])}, stride: b.stride, buf: b}
}

type tileDec[T pixel] struct {
	*tile
	cur  planes[T]
	refs [3]planes[T]
	mc   mcScratch[T]
}

func decodeTileRows[T pixel](t *tile, rowStart, rowEnd int) error {
	d := t.d
	td, ok := t.td.(*tileDec[T])
	if !ok {
		td = &tileDec[T]{}
		t.td = td
	}
	td.tile, td.cur = t, planesOf[T](&d.bufs[d.cur])
	if !d.h.intraOnlyFrame() {
		for i := range 3 {
			td.refs[i] = planesOf[T](&d.bufs[d.refMap[d.h.refIdx[i]]])
		}
	}
	for miRow := rowStart; miRow < rowEnd; miRow += 8 {
		t.left = [3][16]uint8{}
		t.leftSeg = [8]uint8{}
		for miCol := t.colStart; miCol < t.colEnd; miCol += 8 {
			td.decodePartition(miRow, miCol, block64x64, 4)
			if t.err != nil {
				return t.err
			}
		}
		if t.b.overrun() {
			return ErrFormat
		}
	}
	return nil
}

func (t *tileDec[T]) fail(err error) {
	if t.err == nil {
		t.err = err
	}
}

// decodePartition is decode_partition.
func (t *tileDec[T]) decodePartition(miRow, miCol, bsize, n4l2 int) {
	d := t.d
	if miRow >= d.miRows || miCol >= d.miCols || t.err != nil {
		return
	}
	n8l2 := n4l2 - 1
	n8 := 1 << n8l2
	hbs := n8 >> 1
	hasRows := miRow+hbs < d.miRows
	hasCols := miCol+hbs < d.miCols
	ctx := int(d.aboveSeg[miCol]>>n8l2&1) + int(t.leftSeg[miRow&7]>>n8l2&1)*2 + n8l2*4
	var probs *[3]uint8
	if d.h.intraOnlyFrame() {
		probs = &kfPartitionProbs[ctx]
	} else {
		probs = &d.fc.partition[ctx]
	}
	var p int
	switch {
	case hasRows && hasCols:
		p = t.b.tree(partitionTree, probs[:])
	case hasCols:
		p = 1
		if t.b.bit(probs[1]) {
			p = 3
		}
	case hasRows:
		p = 2
		if t.b.bit(probs[2]) {
			p = 3
		}
	default:
		p = 3
	}
	d.counts.partition[ctx][p]++
	sub := int(subsizeLookup[p][bsize])
	if hbs == 0 {
		t.bmodeWl = 1 >> (p & 2 >> 1)
		t.bmodeHl = 1 >> (p & 1)
		t.decodeBlock(miRow, miCol, sub, 1, 1)
	} else {
		switch p {
		case 0:
			t.decodeBlock(miRow, miCol, sub, n4l2, n4l2)
		case 1:
			t.decodeBlock(miRow, miCol, sub, n4l2, n8l2)
			if hasRows {
				t.decodeBlock(miRow+hbs, miCol, sub, n4l2, n8l2)
			}
		case 2:
			t.decodeBlock(miRow, miCol, sub, n8l2, n4l2)
			if hasCols {
				t.decodeBlock(miRow, miCol+hbs, sub, n8l2, n4l2)
			}
		default:
			t.decodePartition(miRow, miCol, sub, n8l2)
			t.decodePartition(miRow, miCol+hbs, sub, n8l2)
			t.decodePartition(miRow+hbs, miCol, sub, n8l2)
			t.decodePartition(miRow+hbs, miCol+hbs, sub, n8l2)
		}
	}
	if bsize >= block8x8 && (bsize == block8x8 || p != 3) {
		a, l := partitionContextLookup[sub][0], partitionContextLookup[sub][1]
		for i := range n8 {
			if miCol+i < len(d.aboveSeg) {
				d.aboveSeg[miCol+i] = a
			}
			t.leftSeg[(miRow+i)&7] = l
		}
	}
}

// decodeBlock is decode_block.
func (t *tileDec[T]) decodeBlock(miRow, miCol, bsize, bwl, bhl int) {
	if t.err != nil {
		return
	}
	d := t.d
	h := &d.h
	bw, bh := 1<<(bwl-1), 1<<(bhl-1)
	t.miRow, t.miCol = miRow, miCol
	t.bw, t.bh, t.bwl, t.bhl = bw, bh, bwl, bhl
	t.xmis, t.ymis = min(bw, d.miCols-miCol), min(bh, d.miRows-miRow)
	t.idx = miRow*d.miCols + miCol
	mi := &d.mis[t.idx]
	*mi = modeInfo{sbType: uint8(bsize)}
	t.mi = mi
	for y := range t.ymis {
		g := d.grid[t.idx+y*d.miCols : t.idx+y*d.miCols+t.xmis]
		for x := range g {
			g[x] = int32(t.idx)
		}
	}
	t.toTop = -miRow * 64
	t.toBot = (d.miRows - bh - miRow) * 64
	t.toLeft = -miCol * 64
	t.toRight = (d.miCols - bw - miCol) * 64
	t.above, t.leftMi = nil, nil
	if miRow != 0 {
		t.above = &d.mis[d.grid[t.idx-d.miCols]]
	}
	if miCol > t.colStart {
		t.leftMi = &d.mis[d.grid[t.idx-1]]
	}
	if bsize >= block8x8 && (h.ssx != 0 || h.ssy != 0) && ssSizeLookup[bsize][h.ssx][h.ssy] == blockInvalid {
		t.fail(ErrFormat)
		return
	}
	t.readModeInfo()
	if t.err != nil {
		return
	}
	if mi.skip {
		for p := range 3 {
			ssx, ssy := t.ss(p)
			a := d.aboveCtx[p][(miCol*2)>>ssx:]
			clear(a[:min(len(a), (bw<<1)>>ssx)])
			l := t.left[p][((miRow*2)&15)>>ssy:]
			clear(l[:min(len(l), (bh<<1)>>ssy)])
		}
	}
	if !mi.inter() {
		for p := range 3 {
			t.reconIntraPlane(p)
		}
	} else {
		t.predictInter()
		if !mi.skip {
			eobs := 0
			for p := range 3 {
				eobs += t.reconInterPlane(p)
			}
			if bsize >= block8x8 && eobs == 0 {
				mi.skip = true
			}
		}
	}
	if t.b.overrun() {
		t.fail(ErrFormat)
	}
}

func (t *tile) ss(p int) (int, int) {
	if p == 0 {
		return 0, 0
	}
	return t.d.h.ssx, t.d.h.ssy
}

func (t *tile) txSizeOf(p int) int {
	if p == 0 {
		return int(t.mi.txSize)
	}
	h := &t.d.h
	if t.mi.sbType < block8x8 {
		return 0
	}
	return int(uvTxSizeLookup[t.mi.sbType][t.mi.txSize][h.ssx][h.ssy])
}

// planeBlocks are the 4×4 blocks of plane p the block covers, and those
// inside the frame (max_blocks_wide and max_blocks_high).
func (t *tile) planeBlocks(p int) (n4w, n4h, maxW, maxH int) {
	ssx, ssy := t.ss(p)
	n4w, n4h = (t.bw<<1)>>ssx, (t.bh<<1)>>ssy
	maxW, maxH = n4w, n4h
	t.maxWide, t.maxHigh = 0, 0
	if t.toRight < 0 {
		maxW += t.toRight >> (5 + ssx)
		t.maxWide = maxW
	}
	if t.toBot < 0 {
		maxH += t.toBot >> (5 + ssy)
		t.maxHigh = maxH
	}
	return
}

func (t *tileDec[T]) reconIntraPlane(p int) {
	d := t.d
	mi := t.mi
	tx := t.txSizeOf(p)
	n4w, _, maxW, maxH := t.planeBlocks(p)
	ssx, ssy := t.ss(p)
	step := 1 << tx
	plane, stride := t.cur.p[p], t.cur.stride[p]
	px, py := (t.miCol*8)>>ssx, (t.miRow*8)>>ssy
	buf := t.cur.buf
	e := intraEdge{frameW: buf.alW >> ssx, frameH: buf.alH >> ssy, pastRight: t.toRight < 0, pastBottom: t.toBot < 0}
	for row := 0; row < maxH; row += step {
		for col := 0; col < maxW; col += step {
			mode := int(mi.uvMode)
			if p == 0 {
				mode = int(mi.mode)
				if mi.sbType < block8x8 {
					mode = int(mi.bmi[row<<1+col].mode)
				}
			}
			e.x0, e.y0 = px+4*col, py+4*row
			e.top = row != 0 || t.above != nil
			e.left = col != 0 || t.leftMi != nil
			e.right = col+step < n4w
			off := e.y0*stride + e.x0
			predictIntra(plane, stride, off, mode, tx, &e, d.h.depth)
			if mi.skip {
				continue
			}
			txType := 0
			if p == 0 && !d.h.lossless {
				txType = int(txTypeIntra[mode])
			}
			eob := t.tokens(p, col, row, tx, txType)
			if eob > 0 {
				t.inverse(plane[off:], stride, tx, txType, eob)
			}
		}
	}
}

func (t *tileDec[T]) reconInterPlane(p int) int {
	tx := t.txSizeOf(p)
	_, _, maxW, maxH := t.planeBlocks(p)
	ssx, ssy := t.ss(p)
	step := 1 << tx
	plane, stride := t.cur.p[p], t.cur.stride[p]
	px, py := (t.miCol*8)>>ssx, (t.miRow*8)>>ssy
	eobs := 0
	for row := 0; row < maxH; row += step {
		for col := 0; col < maxW; col += step {
			eob := t.tokens(p, col, row, tx, 0)
			if eob > 0 {
				off := (py+4*row)*stride + px + 4*col
				t.inverse(plane[off:], stride, tx, 0, eob)
			}
			eobs += eob
		}
	}
	return eobs
}

func scanOf(tx, txType int) (scan, nb []int16) {
	switch tx {
	case 0:
		switch txType {
		case 1:
			return rowScan4x4[:], rowScan4x4Neighbors[:]
		case 2:
			return colScan4x4[:], colScan4x4Neighbors[:]
		}
		return defaultScan4x4[:], defaultScan4x4Neighbors[:]
	case 1:
		switch txType {
		case 1:
			return rowScan8x8[:], rowScan8x8Neighbors[:]
		case 2:
			return colScan8x8[:], colScan8x8Neighbors[:]
		}
		return defaultScan8x8[:], defaultScan8x8Neighbors[:]
	case 2:
		switch txType {
		case 1:
			return rowScan16x16[:], rowScan16x16Neighbors[:]
		case 2:
			return colScan16x16[:], colScan16x16Neighbors[:]
		}
		return defaultScan16x16[:], defaultScan16x16Neighbors[:]
	}
	return defaultScan32x32[:], defaultScan32x32Neighbors[:]
}

// inverse adds the inverse transform of the block's coefficients to dst
// and clears them.
func (t *tileDec[T]) inverse(dst []T, stride, tx, txType, eob int) {
	d := t.d
	switch {
	case d.h.lossless:
		iwht4x4(dst, stride, t.coef[:16], d.h.depth)
	case eob == 1 && (txType == 0 || tx == 3):
		inverseDC(dst, stride, t.coef[0], tx, d.h.depth)
	case tx <= 1 && txType == 0:
		if b, ok := bytesOf(dst); ok {
			kern.VP9Idct(b, 0, stride, t.coef[:16<<(2*tx)], 4<<tx)
		} else {
			w, _ := wordsOf(dst)
			kern.VP9Idct16(w, 0, stride, t.coef[:16<<(2*tx)], 4<<tx, d.h.depth)
		}
	default:
		inverseTransform(dst, stride, t.coef[:16<<(2*tx)], tx, txType, txRows(tx, txType, eob), d.h.depth, &t.txTmp)
	}
	scan, _ := scanOf(tx, txType)
	for _, s := range scan[:eob] {
		t.coef[s] = 0
	}
}

// tokens reads a transform block's coefficients into t.coef, as
// vp9_decode_block_tokens and decode_coefs, and returns its end of block.
func (t *tile) tokens(p, x, y, tx, txType int) int {
	d := t.d
	ssx, ssy := t.ss(p)
	a := d.aboveCtx[p][(t.miCol*2)>>ssx+x:]
	l := t.left[p][((t.miRow*2)&15)>>ssy+y:]
	n := 1 << tx
	ctx := 0
	for i := 0; i < n && i < len(a); i++ {
		if a[i] != 0 {
			ctx++
			break
		}
	}
	for i := 0; i < n && i < len(l); i++ {
		if l[i] != 0 {
			ctx++
			break
		}
	}
	scan, nb := scanOf(tx, txType)
	if p != 0 || d.h.lossless {
		scan, nb = scanOf(tx, 0)
	}
	eob := t.decodeCoefs(p, tx, ctx, scan, nb)
	v := uint8(0)
	if eob > 0 {
		v = 1
	}
	na, nl := n, n
	if t.maxWide != 0 && x+n > t.maxWide {
		na = t.maxWide - x
	}
	if t.maxHigh != 0 && y+n > t.maxHigh {
		nl = t.maxHigh - y
	}
	for i := 0; i < n && i < len(a); i++ {
		if i < na {
			a[i] = v
		} else {
			a[i] = 0
		}
	}
	for i := 0; i < n && i < len(l); i++ {
		if i < nl {
			l[i] = v
		} else {
			l[i] = 0
		}
	}
	return eob
}

func (t *tile) decodeCoefs(p, tx, ctx int, scan, nb []int16) int {
	d := t.d
	b := &t.b
	ptype := min(p, 1)
	ref := 0
	if t.mi.inter() {
		ref = 1
	}
	probs := &d.fc.coef[tx][ptype][ref]
	cnt := &d.counts.coef[tx][ptype][ref]
	eobCnt := &d.counts.eob[tx][ptype][ref]
	maxEOB := 16 << (2 * tx)
	band := bandTrans8x8plus[:]
	if tx == 0 {
		band = bandTrans4x4[:]
	}
	dqShift := 0
	if tx == 3 {
		dqShift = 1
	}
	dq := &d.dq[t.mi.segID][ptype]
	dqv := int(dq[0])
	cat6 := cat6Prob[:]
	switch d.h.depth {
	case 10:
		cat6 = cat6ProbHigh12[2:]
	case 12:
		cat6 = cat6ProbHigh12[:]
	}
	coef := t.coef[:]
	cache := t.cache[:]
	r := b.reader()
	var bit bool
	c := 0
	for c < maxEOB {
		bd := band[c]
		prob := &probs[bd][ctx]
		eobCnt[bd][ctx]++
		if r.count < 0 {
			r = b.refill(r)
		}
		if r, bit = r.read(prob[0]); !bit {
			cnt[bd][ctx][3]++
			break
		}
		for {
			if r.count < 0 {
				r = b.refill(r)
			}
			if r, bit = r.read(prob[1]); bit {
				break
			}
			cnt[bd][ctx][0]++
			dqv = int(dq[1])
			cache[scan[c]] = 0
			c++
			if c >= maxEOB {
				b.set(r)
				return c
			}
			ctx = (1 + int(cache[nb[2*c]]) + int(cache[nb[2*c+1]])) >> 1
			bd = band[c]
			prob = &probs[bd][ctx]
		}
		if r.count < 0 {
			r = b.refill(r)
		}
		var v int
		if r, bit = r.read(prob[2]); !bit {
			cnt[bd][ctx][1]++
			cache[scan[c]] = 1
			v = dqv >> dqShift
		} else {
			cnt[bd][ctx][2]++
			b.set(r)
			var tok uint8
			v, tok = bigToken(b, &pareto8Full[prob[2]-1], cat6, dqv, dqShift)
			cache[scan[c]] = tok
			r = b.reader()
		}
		if r.count < 0 {
			r = b.refill(r)
		}
		var neg int
		r, neg = r.sign()
		coef[scan[c]] = int32((v ^ neg) - neg)
		c++
		ctx = (1 + int(cache[nb[2*c]]) + int(cache[nb[2*c+1]])) >> 1
		dqv = int(dq[1])
	}
	b.set(r)
	return c
}

// bigToken reads the rest of a token above ONE_TOKEN, as decode_coefs
// does with the pareto probabilities pp, and returns its dequantized
// magnitude and its token cache entry.
func bigToken(b *boolDec, pp *[8]uint8, cat6 []uint8, dqv, dqShift int) (int, uint8) {
	if !b.bit(pp[0]) {
		if b.bit(pp[1]) {
			return ((3 + b.bitInt(pp[2])) * dqv) >> dqShift, 3
		}
		return (2 * dqv) >> dqShift, 2
	}
	var val int
	tok := uint8(4)
	switch {
	case !b.bit(pp[3]):
		if b.bit(pp[4]) {
			val = 7 + readCoef(b, cat2Prob[:])
		} else {
			val = 5 + readCoef(b, cat1Prob[:])
		}
	case b.bit(pp[5]):
		tok = 5
		if b.bit(pp[7]) {
			val = 67 + readCoef(b, cat6)
		} else {
			val = 35 + readCoef(b, cat5Prob[:])
		}
	case b.bit(pp[6]):
		tok = 5
		val = 19 + readCoef(b, cat4Prob[:])
	default:
		tok = 5
		val = 11 + readCoef(b, cat3Prob[:])
	}
	return int(int32((val * dqv) >> dqShift)), tok
}

func readCoef(b *boolDec, probs []uint8) int {
	v := 0
	for _, p := range probs {
		v = v<<1 | b.bitInt(p)
	}
	return v
}
