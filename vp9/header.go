package vp9

const (
	keyFrame   = 0
	interFrame = 1

	switchable = 4

	txModeOnly4x4 = 0
	txModeAllow32 = 3
	txModeSelect  = 4

	singleRef   = 0
	compoundRef = 1
	refSelect   = 2

	// Segment features, SEG_LVL_*.
	segAltQ   = 0
	segAltLF  = 1
	segRef    = 2
	segSkip   = 3
	maxLFLvl  = 63
	maxQIndex = 255
)

// header is a frame's uncompressed and compressed headers.
type header struct {
	profile      int
	showExisting bool
	existing     int // the reference slot a frame shown again is in
	frameType    int
	show         bool
	errorRes     bool
	intraOnly    bool
	resetCtx     int
	depth        int
	colorSpace   int
	fullRange    bool
	ssx, ssy     int
	w, h         int
	renderW      int
	renderH      int
	refresh      int // refresh_frame_flags
	refIdx       [3]int
	signBias     [4]bool // by reference frame
	allowHP      bool
	interp       int
	refreshCtx   bool
	parallel     bool
	ctxIdx       int
	ctxRead      int // frame_context_idx as read, before past independence
	lfLevel      int
	sharpness    int
	baseQ        int
	dqYDC        int
	dqUVDC       int
	dqUVAC       int
	lossless     bool
	tileColsLog2 int
	tileRowsLog2 int
	firstSize    int

	txMode    int
	refMode   int
	fixedRef  int
	varRef    [2]int
	compAllow bool
}

func (h *header) intraOnlyFrame() bool { return h.frameType == keyFrame || h.intraOnly }

// segmentation is libvpx's struct segmentation.
type segmentation struct {
	enabled   bool
	updateMap bool
	temporal  bool
	absDelta  bool
	treeProbs [7]uint8
	predProbs [3]uint8
	mask      [8]uint8
	data      [8][4]int
}

func (s *segmentation) active(id, f int) bool { return s.enabled && s.mask[id]&(1<<f) != 0 }

var segMax = [4]int{maxQIndex, maxLFLvl, 3, 0}

// readColorConfig is read_bitdepth_colorspace_sampling.
func (d *Decoder) readColorConfig(r *bitReader) error {
	h := &d.h
	h.depth = 8
	if h.profile >= 2 {
		h.depth = 10
		if r.bit() != 0 {
			h.depth = 12
		}
	}
	h.colorSpace = r.lit(3)
	if h.colorSpace != 7 {
		h.fullRange = r.bit() != 0
		if h.profile == 1 || h.profile == 3 {
			h.ssx, h.ssy = r.bit(), r.bit()
			if h.ssx == 1 && h.ssy == 1 {
				return ErrUnsupported
			}
			if r.bit() != 0 {
				return ErrUnsupported
			}
		} else {
			h.ssx, h.ssy = 1, 1
		}
	} else {
		h.fullRange = true
		if h.profile != 1 && h.profile != 3 {
			return ErrUnsupported
		}
		h.ssx, h.ssy = 0, 0
		if r.bit() != 0 {
			return ErrUnsupported
		}
	}
	return nil
}

func readFrameSize(r *bitReader) (int, int) {
	w := r.lit(16) + 1
	return w, r.lit(16) + 1
}

// readUncompressed reads the uncompressed header, as libvpx's
// read_uncompressed_header, applying what it says to the decoder's
// state but the reference slots.
func (d *Decoder) readUncompressed(r *bitReader) error {
	h := &d.h
	d.lastFrameType = h.frameType
	d.lastIntraOnly = h.intraOnly
	if r.lit(2) != 2 {
		return ErrFormat
	}
	h.profile = r.bit() | r.bit()<<1
	if h.profile > 2 {
		h.profile += r.bit()
	}
	if h.profile > 3 {
		return ErrUnsupported
	}
	h.showExisting = r.bit() != 0
	if h.showExisting {
		h.existing = r.lit(3)
		if r.err {
			return ErrFormat
		}
		if i := d.refMap[h.existing]; i < 0 || d.bufs[i].refs < 1 {
			return ErrFormat
		}
		h.show = true
		h.refresh = 0
		h.lfLevel = 0
		return nil
	}
	h.frameType = r.bit()
	h.show = r.bit() != 0
	h.errorRes = r.bit() != 0
	if h.frameType == keyFrame {
		if r.lit(24) != 0x498342 {
			return ErrUnsupported
		}
		if err := d.readColorConfig(r); err != nil {
			return err
		}
		h.refresh = 0xff
		if err := d.setupFrameSize(r); err != nil {
			return err
		}
		if d.needResync {
			d.dropRefs()
		}
	} else {
		h.intraOnly = false
		if !h.show {
			h.intraOnly = r.bit() != 0
		}
		h.resetCtx = 0
		if !h.errorRes {
			h.resetCtx = r.lit(2)
		}
		if h.intraOnly {
			if r.lit(24) != 0x498342 {
				return ErrUnsupported
			}
			if h.profile > 0 {
				if err := d.readColorConfig(r); err != nil {
					return err
				}
			} else {
				h.colorSpace, h.fullRange = 1, false
				h.ssx, h.ssy, h.depth = 1, 1, 8
			}
			h.refresh = r.lit(8)
			if err := d.setupFrameSize(r); err != nil {
				return err
			}
			if d.needResync {
				d.dropRefs()
			}
		} else if !d.needResync {
			h.refresh = r.lit(8)
			for i := range 3 {
				idx := r.lit(3)
				if d.refMap[idx] < 0 {
					return ErrFormat
				}
				h.refIdx[i] = idx
				h.signBias[1+i] = r.bit() != 0
			}
			if err := d.setupFrameSizeRefs(r); err != nil {
				return err
			}
			h.allowHP = r.bit() != 0
			if r.bit() != 0 {
				h.interp = switchable
			} else {
				h.interp = [4]int{1, 0, 2, 3}[r.lit(2)]
			}
		}
	}
	if d.needResync {
		return ErrFormat
	}
	if !h.errorRes {
		h.refreshCtx = r.bit() != 0
		h.parallel = r.bit() != 0
	} else {
		h.refreshCtx, h.parallel = false, true
	}
	h.ctxIdx = r.lit(2)
	h.ctxRead = h.ctxIdx
	if h.intraOnlyFrame() || h.errorRes {
		d.setupPastIndependence()
	}
	d.readLoopFilter(r)
	d.readQuant(r)
	d.readSegmentation(r)
	minLog2, maxLog2 := tileBits(d.miCols)
	h.tileColsLog2 = minLog2
	for n := maxLog2 - minLog2; n > 0 && r.bit() != 0; n-- {
		h.tileColsLog2++
	}
	if h.tileColsLog2 > 6 {
		return ErrFormat
	}
	h.tileRowsLog2 = r.bit()
	if h.tileRowsLog2 != 0 {
		h.tileRowsLog2 += r.bit()
	}
	h.firstSize = r.lit(16)
	if r.err || h.firstSize == 0 {
		return ErrFormat
	}
	return nil
}

// dropRefs empties the reference slots, as a key or intra-only frame
// does after an error (need_resync).
func (d *Decoder) dropRefs() {
	for i, b := range d.refMap {
		if b >= 0 {
			d.bufs[b].refs--
		}
		d.refMap[i] = -1
	}
	d.needResync = false
}

func tileBits(miCols int) (int, int) {
	sb := (miCols + 7) >> 3
	lo := 0
	for 64<<lo < sb {
		lo++
	}
	hi := 1
	for sb>>hi >= 4 {
		hi++
	}
	return lo, hi - 1
}

// tileOffset is get_tile_offset.
func tileOffset(i, mis, log2 int) int {
	sb := (mis + 7) >> 3
	return min((i*sb>>log2)<<3, mis)
}

// setupFrameSize is setup_frame_size.
func (d *Decoder) setupFrameSize(r *bitReader) error {
	w, h := readFrameSize(r)
	if err := d.resize(w, h); err != nil {
		return err
	}
	d.readRenderSize(r)
	return d.allocCur()
}

func (d *Decoder) readRenderSize(r *bitReader) {
	d.h.renderW, d.h.renderH = d.h.w, d.h.h
	if r.bit() != 0 {
		d.h.renderW, d.h.renderH = readFrameSize(r)
	}
}

// validRefSize is valid_ref_frame_size.
func validRefSize(rw, rh, w, h int) bool {
	return 2*w >= rw && 2*h >= rh && w <= 16*rw && h <= 16*rh
}

// setupFrameSizeRefs is setup_frame_size_with_refs.
func (d *Decoder) setupFrameSizeRefs(r *bitReader) error {
	h := &d.h
	w, ht := 0, 0
	found := false
	for i := range 3 {
		if r.bit() != 0 {
			b := &d.bufs[d.refMap[h.refIdx[i]]]
			w, ht = b.w, b.h
			found = true
			break
		}
	}
	if !found {
		w, ht = readFrameSize(r)
	}
	valid := false
	for i := range 3 {
		b := &d.bufs[d.refMap[h.refIdx[i]]]
		valid = valid || validRefSize(b.w, b.h, w, ht)
	}
	if !valid {
		return ErrFormat
	}
	for i := range 3 {
		b := &d.bufs[d.refMap[h.refIdx[i]]]
		if b.depth != h.depth || b.ssx != h.ssx || b.ssy != h.ssy {
			return ErrFormat
		}
	}
	if err := d.resize(w, ht); err != nil {
		return err
	}
	d.readRenderSize(r)
	return d.allocCur()
}

func (d *Decoder) readLoopFilter(r *bitReader) {
	h := &d.h
	h.lfLevel = r.lit(6)
	h.sharpness = r.lit(3)
	d.lfDeltaEnabled = r.bit() != 0
	if d.lfDeltaEnabled && r.bit() != 0 {
		for i := range 4 {
			if r.bit() != 0 {
				d.refDeltas[i] = r.signed(6)
			}
		}
		for i := range 2 {
			if r.bit() != 0 {
				d.modeDeltas[i] = r.signed(6)
			}
		}
	}
}

func (d *Decoder) readQuant(r *bitReader) {
	h := &d.h
	h.baseQ = r.lit(8)
	delta := func() int {
		if r.bit() != 0 {
			return r.signed(4)
		}
		return 0
	}
	h.dqYDC, h.dqUVDC, h.dqUVAC = delta(), delta(), delta()
	h.lossless = h.baseQ == 0 && h.dqYDC == 0 && h.dqUVDC == 0 && h.dqUVAC == 0
}

func (d *Decoder) readSegmentation(r *bitReader) {
	s := &d.seg
	s.updateMap = false
	s.enabled = r.bit() != 0
	if !s.enabled {
		return
	}
	s.updateMap = r.bit() != 0
	if s.updateMap {
		for i := range s.treeProbs {
			s.treeProbs[i] = 255
			if r.bit() != 0 {
				s.treeProbs[i] = uint8(r.lit(8))
			}
		}
		s.temporal = r.bit() != 0
		for i := range s.predProbs {
			s.predProbs[i] = 255
			if s.temporal && r.bit() != 0 {
				s.predProbs[i] = uint8(r.lit(8))
			}
		}
	}
	if r.bit() != 0 {
		s.absDelta = r.bit() != 0
		s.mask = [8]uint8{}
		s.data = [8][4]int{}
		for i := range 8 {
			for j := range 4 {
				if r.bit() == 0 {
					continue
				}
				s.mask[i] |= 1 << j
				bits := 0
				for segMax[j]>>bits != 0 {
					bits++
				}
				v := min(r.lit(bits), segMax[j])
				if j < 2 && r.bit() != 0 {
					v = -v
				}
				s.data[i][j] = v
			}
		}
	}
}

// qIndex is vp9_get_qindex.
func (d *Decoder) qIndex(seg int) int {
	if d.seg.active(seg, segAltQ) {
		v := d.seg.data[seg][segAltQ]
		if !d.seg.absDelta {
			v += d.h.baseQ
		}
		return min(max(v, 0), maxQIndex)
	}
	return d.h.baseQ
}

func qLookup(q, delta, depth int, dc bool) int32 {
	i := min(max(q+delta, 0), maxQIndex)
	switch {
	case depth == 10 && dc:
		return dcQLookup10[i]
	case depth == 10:
		return acQLookup10[i]
	case depth == 12 && dc:
		return dcQLookup12[i]
	case depth == 12:
		return acQLookup12[i]
	case dc:
		return dcQLookup[i]
	}
	return acQLookup[i]
}

// setupDequant is setup_segmentation_dequant.
func (d *Decoder) setupDequant() {
	h := &d.h
	n := 1
	if d.seg.enabled {
		n = 8
	}
	for i := range n {
		q := d.qIndex(i)
		if !d.seg.enabled {
			q = h.baseQ
		}
		d.dq[i][0] = [2]int32{qLookup(q, h.dqYDC, h.depth, true), qLookup(q, 0, h.depth, false)}
		d.dq[i][1] = [2]int32{qLookup(q, h.dqUVDC, h.depth, true), qLookup(q, h.dqUVAC, h.depth, false)}
	}
}

// setupPastIndependence is vp9_setup_past_independence.
func (d *Decoder) setupPastIndependence() {
	h := &d.h
	d.seg.mask = [8]uint8{}
	d.seg.data = [8][4]int{}
	d.seg.absDelta = false
	clear(d.segMaps[0])
	clear(d.segMaps[1])
	d.lfDeltaEnabled = true
	d.refDeltas = [4]int{1, 0, -1, -1}
	d.modeDeltas = [2]int{0, 0}
	d.fc.setDefaults()
	if h.frameType == keyFrame || h.errorRes || h.resetCtx == 3 {
		for i := range d.ctxs {
			d.ctxs[i] = d.fc
			d.ctxReady[i] = true
		}
	} else if h.resetCtx == 2 {
		d.ctxs[h.ctxIdx] = d.fc
		d.ctxReady[h.ctxIdx] = true
	}
	h.signBias = [4]bool{}
	h.ctxIdx = 0
}

// readCompressed reads the compressed header, read_compressed_header.
func (d *Decoder) readCompressed(data []byte) error {
	h := &d.h
	fc := &d.fc
	var b boolDec
	if !b.init(data) {
		return ErrFormat
	}
	if h.lossless {
		h.txMode = txModeOnly4x4
	} else {
		h.txMode = b.lit(2)
		if h.txMode == txModeAllow32 {
			h.txMode += b.bitInt(128)
		}
	}
	if h.txMode == txModeSelect {
		for i := range 2 {
			diffUpdate(&b, &fc.tx8[i][0])
		}
		for i := range 2 {
			for j := range 2 {
				diffUpdate(&b, &fc.tx16[i][j])
			}
		}
		for i := range 2 {
			for j := range 3 {
				diffUpdate(&b, &fc.tx32[i][j])
			}
		}
	}
	maxTx := min(h.txMode, 3)
	for t := 0; t <= maxTx; t++ {
		if !b.bit(128) {
			continue
		}
		for i := range 2 {
			for j := range 2 {
				for k := range 6 {
					n := 6
					if k == 0 {
						n = 3
					}
					for l := range n {
						for m := range 3 {
							diffUpdate(&b, &fc.coef[t][i][j][k][l][m])
						}
					}
				}
			}
		}
	}
	for i := range 3 {
		diffUpdate(&b, &fc.skip[i])
	}
	if !h.intraOnlyFrame() {
		for i := range 7 {
			for j := range 3 {
				diffUpdate(&b, &fc.interMode[i][j])
			}
		}
		if h.interp == switchable {
			for i := range 4 {
				for j := range 2 {
					diffUpdate(&b, &fc.interp[i][j])
				}
			}
		}
		for i := range 4 {
			diffUpdate(&b, &fc.intraInter[i])
		}
		h.compAllow = h.signBias[2] != h.signBias[1] || h.signBias[3] != h.signBias[1]
		h.refMode = singleRef
		if h.compAllow && b.bit(128) {
			h.refMode = compoundRef
			if b.bit(128) {
				h.refMode = refSelect
			}
		}
		if h.refMode != singleRef {
			// vp9_setup_compound_reference_mode
			switch {
			case h.signBias[1] == h.signBias[2]:
				h.fixedRef, h.varRef = 3, [2]int{1, 2}
			case h.signBias[1] == h.signBias[3]:
				h.fixedRef, h.varRef = 2, [2]int{1, 3}
			default:
				h.fixedRef, h.varRef = 1, [2]int{2, 3}
			}
		}
		if h.refMode == refSelect {
			for i := range 5 {
				diffUpdate(&b, &fc.compInter[i])
			}
		}
		if h.refMode != compoundRef {
			for i := range 5 {
				diffUpdate(&b, &fc.singleRef[i][0])
				diffUpdate(&b, &fc.singleRef[i][1])
			}
		}
		if h.refMode != singleRef {
			for i := range 5 {
				diffUpdate(&b, &fc.compRef[i])
			}
		}
		for j := range 4 {
			for i := range 9 {
				diffUpdate(&b, &fc.yMode[j][i])
			}
		}
		for j := range 16 {
			for i := range 3 {
				diffUpdate(&b, &fc.partition[j][i])
			}
		}
		d.readMVProbs(&b)
	}
	if b.overrun() {
		return ErrFormat
	}
	return nil
}

func mvUpdate(b *boolDec, p []uint8) {
	for i := range p {
		if b.bit(252) {
			p[i] = uint8(b.lit(7)<<1 | 1)
		}
	}
}

func (d *Decoder) readMVProbs(b *boolDec) {
	m := &d.fc.mv
	mvUpdate(b, m.joints[:])
	for i := range 2 {
		mvUpdate(b, m.sign[i:i+1])
		mvUpdate(b, m.classes[i][:])
		mvUpdate(b, m.class0[i][:])
		mvUpdate(b, m.bits[i][:])
	}
	for i := range 2 {
		for j := range 2 {
			mvUpdate(b, m.class0Fp[i][j][:])
		}
		mvUpdate(b, m.fp[i][:])
	}
	if d.h.allowHP {
		for i := range 2 {
			mvUpdate(b, m.class0Hp[i:i+1])
			mvUpdate(b, m.hp[i:i+1])
		}
	}
}
