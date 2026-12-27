package vp9

// NumSlots is how many frame buffers a decoder keeps: the slots an
// Accelerator decodes frames into.
const NumSlots = numBufs

// An Accelerator decodes the frames of a Decoder that parses only their
// headers, as Chromium's VP9Decoder hands each to its VP9Accelerator
// (SubmitDecode).
type Accelerator interface {
	DecodeFrame(p *Picture) error
}

// Picture is a frame for an Accelerator to decode: its data and what
// Vp9Parser makes of its uncompressed header and of the stream before it.
type Picture struct {
	Data []byte // the frame, from its uncompressed header
	Slot int    // the buffer to decode it into
	// Refs are the slots of the eight reference frames, -1 where empty.
	Refs [numRefs]int

	Profile, BitDepth int
	W, H              int
	SubX, SubY        int
	Key, Show         bool
	ErrorResilient    bool
	IntraOnly         bool
	AllowHighPrecMV   bool
	Interp            int // as libvpx numbers them, 4 for switchable
	Parallel          bool
	ResetContext      int
	RefreshContext    bool
	// Context is frame_context_idx as read, the context the frame's
	// probabilities are saved to (frame_context_idx_to_save_probs).
	Context  int
	RefIdx   [3]int
	SignBias [3]bool
	Lossless bool

	FilterLevel, Sharpness     int
	TileColsLog2, TileRowsLog2 int
	HeaderSize                 int // the uncompressed header's bytes
	CompressedSize             int // the compressed header's

	SegEnabled, SegUpdateMap, SegTemporal bool
	TreeProbs                             [7]uint8
	PredProbs                             [3]uint8
	Seg                                   [8]Segment
}

// Segment is a segment's features and the loop filter levels and
// dequantizers they make, as Vp9Parser's SetupLoopFilter and
// SetupSegmentationDequant keep them.
type Segment struct {
	RefEnabled bool
	Ref        int
	Skip       bool
	// Filter is the loop filter level by reference frame and mode.
	Filter               [4][2]uint8
	YDC, YAC, UVDC, UVAC int16
}

// hwState is what VP9Decoder keeps of the stream for its accelerator.
type hwState struct {
	w, h           int // pic_size_
	profile, depth int
	sizeFails      int
	// dropping is set from a frame VP9Decoder drops for its new size to
	// the next key frame.
	dropping bool
	// decoded is whether the accelerator decoded the frame in each
	// buffer.
	decoded   [numBufs]bool
	lvl       [8][4][2]uint8
	treeProbs [7]uint8
	predProbs [3]uint8
	temporal  bool
	pic       Picture
}

// maxSizeFails is kVPxMaxNumOfSizeChangeFailures.
const maxSizeFails = 75

// accelFrame hands the frame in data, whose uncompressed header of n
// bytes the decoder has read, to its Accelerator, as VP9Decoder::Decode
// and DecodeAndOutputPicture do. The frame takes the whole of data, as
// Vp9Parser takes a buffer without a superframe index for one frame.
func (d *Decoder) accelFrame(data []byte, n int) (int, error) {
	h := &d.h
	if h.firstSize > len(data)-n {
		return 0, ErrFormat
	}
	hw := &d.hw
	key := h.frameType == keyFrame
	hw.decoded[d.cur] = false
	changed := h.w != hw.w || h.h != hw.h || h.profile != hw.profile || h.depth != hw.depth
	if key || h.intraOnly && hw.w == 0 {
		hw.w, hw.h, hw.profile, hw.depth, hw.sizeFails, hw.dropping = h.w, h.h, h.profile, h.depth, 0, false
	} else if changed || hw.dropping {
		// VP9Decoder takes a new size only at a key frame, or at an
		// intra-only frame that starts the stream, and drops other frames
		// that change it. Its parser keeps the frames' sizes in the slots
		// they refresh, so the frames after one, sized by their
		// references, change it too: they are dropped to the next key
		// frame.
		if hw.sizeFails++; hw.sizeFails > maxSizeFails {
			return 0, ErrFormat
		}
		hw.dropping = true
		h.show = false
		return len(data), nil
	}
	intra := h.intraOnlyFrame()
	if intra || h.errorRes {
		// Vp9UncompressedHeaderParser::SetupPastIndependence clears the
		// segmentation and loop filter parameters it keeps.
		hw.lvl, hw.treeProbs, hw.predProbs, hw.temporal = [8][4][2]uint8{}, [7]uint8{}, [3]uint8{}, false
	}
	if d.seg.updateMap {
		hw.treeProbs, hw.predProbs, hw.temporal = d.seg.treeProbs, d.seg.predProbs, d.seg.temporal
	}
	d.setupDequant()
	if h.lfLevel != 0 {
		d.hwLoopFilter()
	}
	p := &hw.pic
	*p = Picture{
		Data: data, Slot: d.cur, Refs: d.refMap,
		Profile: h.profile, BitDepth: h.depth, W: h.w, H: h.h, SubX: h.ssx, SubY: h.ssy,
		Key: key, Show: h.show, ErrorResilient: h.errorRes, IntraOnly: h.intraOnly && !key,
		Parallel: h.parallel, RefreshContext: h.refreshCtx, Context: h.ctxRead, Lossless: h.lossless,
		FilterLevel: h.lfLevel, Sharpness: h.sharpness,
		TileColsLog2: h.tileColsLog2, TileRowsLog2: h.tileRowsLog2,
		HeaderSize: n, CompressedSize: h.firstSize,
		SegEnabled: d.seg.enabled, SegUpdateMap: d.seg.updateMap, SegTemporal: hw.temporal,
		TreeProbs: hw.treeProbs, PredProbs: hw.predProbs,
	}
	if !key {
		p.ResetContext = h.resetCtx
	}
	if !intra {
		p.AllowHighPrecMV, p.Interp = h.allowHP, h.interp
		p.RefIdx = h.refIdx
		p.SignBias = [3]bool{h.signBias[1], h.signBias[2], h.signBias[3]}
	}
	for i := range p.Seg {
		s := &p.Seg[i]
		m := d.seg.mask[i]
		s.RefEnabled, s.Ref, s.Skip = m&(1<<segRef) != 0, d.seg.data[i][segRef], m&(1<<segSkip) != 0
		s.Filter = hw.lvl[i]
		s.YDC, s.YAC = int16(d.dq[i][0][0]), int16(d.dq[i][0][1])
		s.UVDC, s.UVAC = int16(d.dq[i][1][0]), int16(d.dq[i][1][1])
	}
	cur := &d.bufs[d.cur]
	cur.key, cur.tag = key, d.tag
	if err := d.Accel.DecodeFrame(p); err != nil {
		return 0, err
	}
	hw.decoded[d.cur] = true
	return len(data), nil
}

// hwLoopFilter is Vp9Parser::SetupLoopFilter, which takes a segment's
// loop filter feature where segmentation is off too.
func (d *Decoder) hwLoopFilter() {
	h := &d.h
	scale := 1 << (h.lfLevel >> 5)
	for i := range d.hw.lvl {
		lvl := h.lfLevel
		if d.seg.mask[i]&(1<<segAltLF) != 0 {
			v := d.seg.data[i][segAltLF]
			if !d.seg.absDelta {
				v += lvl
			}
			lvl = min(max(v, 0), maxLFLvl)
		}
		l := &d.hw.lvl[i]
		if !d.lfDeltaEnabled {
			for r := range l {
				l[r] = [2]uint8{uint8(lvl), uint8(lvl)}
			}
			continue
		}
		l[0] = [2]uint8{uint8(min(max(lvl+d.refDeltas[0]*scale, 0), maxLFLvl)), 0}
		for r := 1; r < 4; r++ {
			for m := range 2 {
				l[r][m] = uint8(min(max(lvl+d.refDeltas[r]*scale+d.modeDeltas[m]*scale, 0), maxLFLvl))
			}
		}
	}
}
