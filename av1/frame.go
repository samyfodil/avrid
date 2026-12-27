package av1

import "github.com/samyfodil/avrid/pagemem"

// picture is a decoded frame and what later frames use of it: the spec's
// FrameStore, SavedRefFrames, SavedMvs, SavedSegmentIds and saved CDFs.
type picture[T pixel] struct {
	buf    []T
	off    [3]int
	size   [3]int
	stride [3]int
	hdr    FrameHeader

	w, h           int // UpscaledWidth and FrameHeight
	miRows, miCols int
	subX, subY     int
	bitDepth       int
	numPlanes      int
	newTU          bool // as dav1d's PICTURE_FLAG_NEW_TEMPORAL_UNIT
	color          ColorConfig

	// mfRef and mfMv are MfRefFrames and MfMvs at the odd 4x4 positions,
	// the only ones motion field estimation reads, one per 8x8.
	mfRef  []int8
	mfMv   []mvec
	segIDs []uint8
	cdf    cdfs

	refs int

	// pix holds buf, info mfRef, mfMv and segIDs, in page memory.
	pix, info pagemem.Arena
}

func (p *picture[T]) plane(i int) ([]T, int) {
	return p.buf[p.off[i]:], p.stride[i]
}

// alloc sizes p's planes for w x h samples, with rows and columns to spare
// for transform blocks and filters that run past the frame.
func (p *picture[T]) alloc(m *pagemem.Memory, w, h, subX, subY, numPlanes int) {
	aw := (w+127)&^127 + 64
	ah := (h+127)&^127 + 64
	cw, ch := aw>>subX, ah>>subY
	if numPlanes == 1 {
		cw, ch = 0, 0
	}
	p.stride = [3]int{aw, cw, cw}
	p.off = [3]int{0, aw * ah, aw*ah + cw*ch}
	p.size = [3]int{aw * ah, cw * ch, cw * ch}
	n := aw*ah + 2*cw*ch
	if cap(p.buf) < n {
		resetArena(&p.pix)
		p.buf = alloc[T](m, &p.pix, n, true)
	}
	p.buf = p.buf[:n]
}

// allocInfo sizes mfRef, mfMv and segIDs for miRows x miCols.
func (p *picture[T]) allocInfo(m *pagemem.Memory, miRows, miCols int) {
	n8, n := (miRows>>1)*(miCols>>1), miRows*miCols
	if cap(p.mfRef) < n8 || cap(p.segIDs) < n {
		resetArena(&p.info)
		c8, c := max(n8, cap(p.mfRef)), max(n, cap(p.segIDs))
		p.mfRef = alloc[int8](m, &p.info, c8, true)
		p.mfMv = alloc[mvec](m, &p.info, c8, true)
		p.segIDs = alloc[uint8](m, &p.info, c, true)
	}
	p.mfRef, p.mfMv, p.segIDs = p.mfRef[:n8], p.mfMv[:n8], p.segIDs[:n]
}

// free gives p's memory back.
func (p *picture[T]) free() {
	resetArena(&p.pix)
	resetArena(&p.info)
	p.buf, p.mfRef, p.mfMv, p.segIDs = nil, nil, nil, nil
}

// frameDec is the state of the frame being decoded.
type frameDec[T pixel] struct {
	h   *FrameHeader
	seq *SequenceHeader

	miRows, miCols int
	subX, subY     int
	numPlanes      int
	bitDepth       int
	sbSize         int

	// cur is CurrFrame, refs the pictures of ref_frame_idx.
	cur   picture[T]
	refs  [refsPerFrame]*picture[T]
	scale [refsPerFrame]mvScale

	cdefPic, upCdef, upCur picture[T]
	skips                  []bool
	lrs                    lrScratch

	cdf      cdfs
	savedCdf cdfs

	blocks      []blockInfo
	grid        []int32
	interTxSize []uint8
	txType      []uint8
	lfTxSize    [3][]uint8
	prevSegIDs  []uint8
	cdefIdx     []int8
	cdefStride  int
	lr          [3][]lrUnit
	lrRows      [3]int
	lrCols      [3]int

	aboveLevel, aboveDc [3][]uint8
	leftLevel, leftDc   [3][]uint8
	aboveSegPred        []uint8
	leftSegPred         []uint8

	// motionFieldMvs is MotionFieldMvs[ref][y8][x8], ref from LAST_FRAME.
	motionFieldMvs [7][]mvec

	// tabA holds the tables above, sized for capRows x capCols, and lrA
	// the loop restoration units.
	mem              *pagemem.Memory
	tabA, lrA        pagemem.Arena
	capRows, capCols int
}

// allocTables sizes the frame's tables for miRows x miCols, growing them
// to the largest frame yet.
func (f *frameDec[T]) allocTables() {
	if f.miRows > f.capRows || f.miCols > f.capCols {
		resetArena(&f.tabA)
		f.capRows, f.capCols = max(f.capRows, f.miRows), max(f.capCols, f.miCols)
		m, a := f.mem, &f.tabA
		n := f.capRows * f.capCols
		f.blocks = alloc[blockInfo](m, a, n, false)
		f.grid = alloc[int32](m, a, n, false)
		f.interTxSize = alloc[uint8](m, a, n, false)
		f.txType = alloc[uint8](m, a, n, false)
		f.skips = alloc[bool](m, a, n, false)
		for p := range 3 {
			f.lfTxSize[p] = alloc[uint8](m, a, n, false)
			f.aboveLevel[p] = alloc[uint8](m, a, f.capCols+32, false)
			f.aboveDc[p] = alloc[uint8](m, a, f.capCols+32, false)
			f.leftLevel[p] = alloc[uint8](m, a, f.capRows+32, false)
			f.leftDc[p] = alloc[uint8](m, a, f.capRows+32, false)
		}
		f.aboveSegPred = alloc[uint8](m, a, f.capCols+32, false)
		f.leftSegPred = alloc[uint8](m, a, f.capRows+32, false)
		f.cdefIdx = alloc[int8](m, a, ((f.capCols+15)>>4)*((f.capRows+15)>>4), false)
		for i := range f.motionFieldMvs {
			f.motionFieldMvs[i] = alloc[mvec](m, a, (f.capRows>>1)*(f.capCols>>1), false)
		}
	}
	n := f.miRows * f.miCols
	f.blocks = f.blocks[:0]
	f.grid = f.grid[:n]
	f.interTxSize = f.interTxSize[:n]
	f.txType = f.txType[:n]
	f.skips = f.skips[:n]
	for p := range 3 {
		f.lfTxSize[p] = f.lfTxSize[p][:n]
		f.aboveLevel[p] = f.aboveLevel[p][:f.miCols+32]
		f.aboveDc[p] = f.aboveDc[p][:f.miCols+32]
		f.leftLevel[p] = f.leftLevel[p][:f.miRows+32]
		f.leftDc[p] = f.leftDc[p][:f.miRows+32]
	}
	f.aboveSegPred = f.aboveSegPred[:f.miCols+32]
	f.leftSegPred = f.leftSegPred[:f.miRows+32]
	f.cdefStride = (f.miCols + 15) >> 4
	f.cdefIdx = f.cdefIdx[:f.cdefStride*((f.miRows+15)>>4)]
	for i := range f.motionFieldMvs {
		f.motionFieldMvs[i] = f.motionFieldMvs[i][:(f.miRows>>1)*(f.miCols>>1)]
	}
}

// allocLr sizes the loop restoration units of each plane.
func (f *frameDec[T]) allocLr(n [3]int) {
	for p := range 3 {
		if cap(f.lr[p]) < n[p] {
			resetArena(&f.lrA)
			for q := range 3 {
				f.lr[q] = alloc[lrUnit](f.mem, &f.lrA, max(n[q], cap(f.lr[q])), false)
			}
			break
		}
	}
	for p := range 3 {
		f.lr[p] = f.lr[p][:n[p]]
	}
}

// free gives the frame state's memory back.
func (f *frameDec[T]) free() {
	resetArena(&f.tabA)
	resetArena(&f.lrA)
	for _, p := range []*picture[T]{&f.cur, &f.cdefPic, &f.upCdef, &f.upCur} {
		p.free()
	}
}

// block gives the mode info of the block at (r, c).
func (f *frameDec[T]) block(r, c int) *blockInfo {
	return &f.blocks[f.grid[r*f.miCols+c]]
}

// written is whether the block at (r, c) is decoded in this frame.
func (f *frameDec[T]) written(r, c int) bool {
	return f.grid[r*f.miCols+c] >= 0
}

// newBlock adds a block at (r, c) of bw4 x bh4.
func (f *frameDec[T]) newBlock(r, c, bw4, bh4 int) *blockInfo {
	idx := int32(len(f.blocks))
	f.blocks = append(f.blocks, blockInfo{})
	for y := r; y < min(r+bh4, f.miRows); y++ {
		row := f.grid[y*f.miCols:]
		for x := c; x < min(c+bw4, f.miCols); x++ {
			row[x] = idx
		}
	}
	return &f.blocks[idx]
}

func (f *frameDec[T]) cdefIndex(r, c int) int {
	return (r>>4)*f.cdefStride + c>>4
}

// clearCdef is clear_cdef (5.11.55).
func (f *frameDec[T]) clearCdef(r, c int) {
	f.cdefIdx[f.cdefIndex(r, c)] = -1
	if f.seq.Use128 {
		if c+16 < f.miCols {
			f.cdefIdx[f.cdefIndex(r, c+16)] = -1
		}
		if r+16 < f.miRows {
			f.cdefIdx[f.cdefIndex(r+16, c)] = -1
			if c+16 < f.miCols {
				f.cdefIdx[f.cdefIndex(r+16, c+16)] = -1
			}
		}
	}
}

func (f *frameDec[T]) clearAboveContext(c0, c1 int) {
	for p := range 3 {
		clear(f.aboveLevel[p])
		clear(f.aboveDc[p])
	}
	clear(f.aboveSegPred)
}

func (f *frameDec[T]) clearLeftContext(r, sb4 int) {
	for p := range 3 {
		clear(f.leftLevel[p])
		clear(f.leftDc[p])
	}
	clear(f.leftSegPred)
}

// isScaled is is_scaled (5.11.27).
func (f *frameDec[T]) isScaled(ref int) bool {
	r := f.refs[ref-LastFrame]
	h := f.h
	xScale := ((r.w << 14) + h.FrameWidth/2) / h.FrameWidth
	yScale := ((r.h << 14) + h.FrameHeight/2) / h.FrameHeight
	return xScale != 1<<14 || yScale != 1<<14
}

func (f *frameDec[T]) motionField(ref, y8, x8 int) mvec {
	return f.motionFieldMvs[ref-LastFrame][y8*(f.miCols>>1)+x8]
}

// setup prepares the frame state for a frame of header h.
func (f *frameDec[T]) setup(seq *SequenceHeader, h *FrameHeader) {
	f.h, f.seq = h, seq
	f.miRows, f.miCols = h.MiRows, h.MiCols
	c := &seq.Color
	f.subX, f.subY = c.SubX, c.SubY
	f.numPlanes = 3
	if c.Mono {
		f.numPlanes = 1
	}
	f.bitDepth = c.BitDepth
	f.sbSize = block64x64
	if seq.Use128 {
		f.sbSize = block128x128
	}
	f.allocTables()
	for i := range f.grid {
		f.grid[i] = -1
	}
	var lrN [3]int
	for p := range f.numPlanes {
		if h.LR.Type[p] == RestoreNone {
			continue
		}
		subX, subY := 0, 0
		if p > 0 {
			subX, subY = f.subX, f.subY
		}
		size := h.LR.Size[p]
		f.lrRows[p] = lrUnitCount(size, (h.FrameHeight+subY)>>subY)
		f.lrCols[p] = lrUnitCount(size, (h.UpscaledWidth+subX)>>subX)
		lrN[p] = f.lrRows[p] * f.lrCols[p]
	}
	f.allocLr(lrN)
	f.cur.alloc(f.mem, h.FrameWidth, h.FrameHeight, f.subX, f.subY, f.numPlanes)
}

// postFilter runs the loop filter, CDEF, superres upscaling and loop
// restoration (decode_frame_wrapup steps 1 to 5, 7.4) and gives LrFrame
// to p.
func (f *frameDec[T]) postFilter(p *picture[T]) {
	h := f.h
	if h.LoopFilter.Level[0] != 0 || h.LoopFilter.Level[1] != 0 {
		loopFilter(f)
	}
	out := &f.cur
	if f.cdefActive() {
		f.cdefPic.alloc(f.mem, h.FrameWidth, h.FrameHeight, f.subX, f.subY, f.numPlanes)
		for i, idx := range f.grid {
			f.skips[i] = f.blocks[idx].skip
		}
		in := cdefInput{params: &h.Cdef, idx: f.cdefIdx, idxStride: f.cdefStride, skips: f.skips,
			miRows: f.miRows, miCols: f.miCols, subX: f.subX, subY: f.subY, bitDepth: f.bitDepth, numPlanes: f.numPlanes}
		cdefFrame(f.cdefPic.planes(), f.cdefPic.stride, f.cur.planes(), f.cur.stride, &in)
		out = &f.cdefPic
	}
	curr := &f.cur
	// dav1d and libaom upscale only where the widths differ: the spec's
	// filter at equal widths moves the frame a sample right.
	if h.FrameWidth != h.UpscaledWidth {
		f.upCdef.alloc(f.mem, h.UpscaledWidth, h.FrameHeight, f.subX, f.subY, f.numPlanes)
		f.upscale(&f.upCdef, out)
		out = &f.upCdef
		if h.LR.UsesLr {
			f.upCur.alloc(f.mem, h.UpscaledWidth, h.FrameHeight, f.subX, f.subY, f.numPlanes)
			f.upscale(&f.upCur, &f.cur)
			curr = &f.upCur
		}
	}
	if h.LR.UsesLr {
		p.alloc(f.mem, h.UpscaledWidth, h.FrameHeight, f.subX, f.subY, f.numPlanes)
		in := lrInput{params: &h.LR, units: f.lr, upscaledWidth: h.UpscaledWidth, frameHeight: h.FrameHeight,
			subX: f.subX, subY: f.subY, bitDepth: f.bitDepth, numPlanes: f.numPlanes}
		lrFrame(p.planes(), p.stride, out.planes(), out.stride, curr.planes(), curr.stride, &in, &f.lrs)
		return
	}
	p.buf, out.buf = out.buf, p.buf
	p.pix, out.pix = out.pix, p.pix
	p.off, p.size, p.stride = out.off, out.size, out.stride
}

func (f *frameDec[T]) cdefActive() bool {
	c := &f.h.Cdef
	if c.Bits > 0 {
		return true
	}
	return c.YPri[0] != 0 || c.YSec[0] != 0 || f.numPlanes > 1 && (c.UVPri[0] != 0 || c.UVSec[0] != 0)
}

func (f *frameDec[T]) upscale(dst, src *picture[T]) {
	h := f.h
	for i := range f.numPlanes {
		subX, subY := 0, 0
		if i > 0 {
			subX, subY = f.subX, f.subY
		}
		d, ds := dst.plane(i)
		s, ss := src.plane(i)
		superresPlane(d, ds, s, ss, h.FrameWidth, h.UpscaledWidth, (h.FrameHeight+subY)>>subY, subX, f.bitDepth)
	}
}

func (p *picture[T]) planes() [3][]T {
	var s [3][]T
	for i := range 3 {
		s[i] = p.buf[p.off[i] : p.off[i]+p.size[i]]
	}
	return s
}
