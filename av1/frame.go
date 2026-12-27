package av1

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
}

func (p *picture[T]) plane(i int) ([]T, int) {
	return p.buf[p.off[i]:], p.stride[i]
}

// alloc sizes p's planes for w x h samples, with rows and columns to spare
// for transform blocks and filters that run past the frame.
func (p *picture[T]) alloc(w, h, subX, subY, numPlanes int) {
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
		p.buf = make([]T, n)
	}
	p.buf = p.buf[:n]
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
}

func resize[E any](s []E, n int) []E {
	if cap(s) < n {
		return make([]E, n)
	}
	return s[:n]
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
	n := f.miRows * f.miCols
	f.blocks = f.blocks[:0]
	if cap(f.blocks) < n {
		f.blocks = make([]blockInfo, 0, n)
	}
	f.grid = resize(f.grid, n)
	for i := range f.grid {
		f.grid[i] = -1
	}
	f.interTxSize = resize(f.interTxSize, n)
	f.txType = resize(f.txType, n)
	for p := range 3 {
		f.lfTxSize[p] = resize(f.lfTxSize[p], n)
		f.aboveLevel[p] = resize(f.aboveLevel[p], f.miCols+32)
		f.aboveDc[p] = resize(f.aboveDc[p], f.miCols+32)
		f.leftLevel[p] = resize(f.leftLevel[p], f.miRows+32)
		f.leftDc[p] = resize(f.leftDc[p], f.miRows+32)
	}
	f.aboveSegPred = resize(f.aboveSegPred, f.miCols+32)
	f.leftSegPred = resize(f.leftSegPred, f.miRows+32)
	f.cdefStride = (f.miCols + 15) >> 4
	f.cdefIdx = resize(f.cdefIdx, f.cdefStride*((f.miRows+15)>>4))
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
		f.lr[p] = resize(f.lr[p], f.lrRows[p]*f.lrCols[p])
	}
	f.cur.alloc(h.FrameWidth, h.FrameHeight, f.subX, f.subY, f.numPlanes)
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
		f.cdefPic.alloc(h.FrameWidth, h.FrameHeight, f.subX, f.subY, f.numPlanes)
		f.skips = resize(f.skips, len(f.grid))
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
		f.upCdef.alloc(h.UpscaledWidth, h.FrameHeight, f.subX, f.subY, f.numPlanes)
		f.upscale(&f.upCdef, out)
		out = &f.upCdef
		if h.LR.UsesLr {
			f.upCur.alloc(h.UpscaledWidth, h.FrameHeight, f.subX, f.subY, f.numPlanes)
			f.upscale(&f.upCur, &f.cur)
			curr = &f.upCur
		}
	}
	if h.LR.UsesLr {
		p.alloc(h.UpscaledWidth, h.FrameHeight, f.subX, f.subY, f.numPlanes)
		in := lrInput{params: &h.LR, units: f.lr, upscaledWidth: h.UpscaledWidth, frameHeight: h.FrameHeight,
			subX: f.subX, subY: f.subY, bitDepth: f.bitDepth, numPlanes: f.numPlanes}
		lrFrame(p.planes(), p.stride, out.planes(), out.stride, curr.planes(), curr.stride, &in, &f.lrs)
		return
	}
	p.buf, out.buf = out.buf, p.buf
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
