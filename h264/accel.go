package h264

import "unsafe"

// An Accelerator decodes a Decoder's pictures on hardware, as FFmpeg's
// hwaccels do with its h264 decoder (FFHWAccel's start_frame, decode_slice
// and end_frame): the Decoder parses the stream, keeps the references and
// gives the pictures in output order, and the Accelerator decodes each
// picture's slices into the surface it keeps for the picture's slot. A
// Frame of a Decoder with an Accelerator has no planes, only its Slot.
type Accelerator interface {
	// StartFrame starts a frame or a field, after its first slice header.
	StartFrame(p *PictureParams) error
	// Slice decodes a slice of it.
	Slice(p *PictureParams, s *SliceParams) error
	// EndFrame ends it, once its references are marked.
	EndFrame() error
}

// MaxSlots is how many pictures a Decoder keeps, the slots a PicRef names.
const MaxSlots = maxPics

// PicRef is a picture as the one decoded or a reference, as VAPictureH264
// describes one.
type PicRef struct {
	// Slot is the picture's, -1 for none.
	Slot int
	// FrameIdx is frame_num, or LongTermFrameIdx for a long-term
	// reference.
	FrameIdx int
	// Top and Bottom are set when only that field is meant.
	Top, Bottom bool
	// ShortTerm and LongTerm are set for a reference picture.
	ShortTerm, LongTerm bool
	// TopPOC and BottomPOC are the fields' picture order counts, 0 for a
	// field not decoded.
	TopPOC, BottomPOC int32
}

// PictureParams are what an accelerator needs of the active parameter
// sets and the decoder's state for a picture, as FFmpeg's vaapi_h264
// start_frame takes them from its H264Context.
type PictureParams struct {
	Cur  PicRef
	Refs [16]PicRef // the reference frames, Slot -1 past the last
	// The SPS's.
	Profile, Level          int
	WidthInMbs, HeightInMbs int // frame macroblocks
	BitDepthLuma            int
	BitDepthChroma          int
	ChromaFormat            int
	NumRefFrames            int
	GapsAllowed             bool
	FrameMbsOnly            bool
	MbAdaptiveFrameField    bool
	Direct8x8Inference      bool
	Log2MaxFrameNum         int
	PicOrderCntType         int
	Log2MaxPicOrderCntLsb   int
	DeltaPicOrderAlwaysZero bool
	// The PPS's.
	PicInitQP, PicInitQS       int
	ChromaQPIndexOffset        [2]int
	EntropyCodingMode          bool
	WeightedPred               bool
	WeightedBipredIdc          int
	Transform8x8Mode           bool
	ConstrainedIntraPred       bool
	BottomFieldPicOrderInFrame bool
	DeblockingFilterControl    bool
	RedundantPicCntPresent     bool
	// The scaling lists in raster order, the PPS's where it has them, else
	// the SPS's or the flat ones, in FFmpeg's order: 8×8 list 0 is intra
	// Y's, 3 inter Y's.
	Scaling4x4 [6][16]uint8
	Scaling8x8 [6][64]uint8
	// The picture's.
	FieldPic  bool
	Reference bool // nal_ref_idc is not 0
	IDR       bool
	FrameNum  int
}

// SliceParams are a slice's, as FFmpeg's vaapi_h264 decode_slice takes
// them.
type SliceParams struct {
	// NAL is the slice's NAL unit, from its header byte, with its
	// emulation prevention bytes.
	NAL []byte
	// DataBitOffset is where slice_data starts in NAL, in bits after the
	// emulation prevention bytes are removed.
	DataBitOffset       int
	FirstMbInSlice      int
	SliceType           int // slice_type modulo 5: 0 P, 1 B, 2 I, 3 SP, 4 SI
	DirectSpatialMvPred bool
	NumRefIdxActive     [2]int // 0 for a list the slice does not use
	CabacInitIdc        int
	SliceQPDelta        int
	// DisableDeblockingFilterIdc is disable_deblocking_filter_idc.
	DisableDeblockingFilterIdc int
	SliceAlphaC0OffsetDiv2     int
	SliceBetaOffsetDiv2        int
	RefPicList                 [2][32]PicRef
	LumaLog2WeightDenom        int
	ChromaLog2WeightDenom      int
	// The explicit weights and offsets, with their inferred values for
	// the references the slice gives none (7.4.3.2).
	LumaWeightFlag   [2]bool
	LumaWeight       [2][32]int16
	LumaOffset       [2][32]int16
	ChromaWeightFlag [2]bool
	ChromaWeight     [2][32][2]int16
	ChromaOffset     [2][32][2]int16
}

// slot is p's index in d.pics.
func (d *Decoder) slot(p *picture) int {
	return int((uintptr(unsafe.Pointer(p)) - uintptr(unsafe.Pointer(&d.pics[0]))) / unsafe.Sizeof(d.pics[0]))
}

// picRef is FFmpeg's fill_vaapi_pic: p as structure, or as the fields it
// is a reference with for 0.
func (d *Decoder) picRef(p *picture, structure int) PicRef {
	if structure == 0 {
		structure = p.reference
	}
	structure &= picFrame
	r := PicRef{Slot: d.slot(p), FrameIdx: p.frameNum}
	if p.long {
		r.FrameIdx = d.longIndex(p)
	}
	if structure != picFrame {
		r.Top = structure&picTop != 0
		r.Bottom = !r.Top
	}
	if p.reference != 0 {
		r.LongTerm = p.long
		r.ShortTerm = !p.long
	}
	if p.fieldPoc[0] != intMax {
		r.TopPOC = int32(p.fieldPoc[0])
	}
	if p.fieldPoc[1] != intMax {
		r.BottomPOC = int32(p.fieldPoc[1])
	}
	return r
}

func (d *Decoder) longIndex(p *picture) int {
	for i, q := range d.longRef[:16] {
		if q == p {
			return i
		}
	}
	return p.picID
}

// pictureParams fills d.pp for the current picture, as vaapi_h264's
// start_frame fills VAPictureParameterBufferH264 and VAIQMatrixBufferH264.
func (d *Decoder) pictureParams() *PictureParams {
	pp := &d.pp
	s, p := &d.sps, d.pps
	*pp = PictureParams{
		Cur:                        d.picRef(d.cur, d.structure),
		Profile:                    s.profile,
		Level:                      s.level,
		WidthInMbs:                 s.mbW,
		HeightInMbs:                s.mbH,
		BitDepthLuma:               s.bitDepth,
		BitDepthChroma:             s.bitDepth,
		ChromaFormat:               s.chromaFormat,
		NumRefFrames:               s.maxRefs,
		GapsAllowed:                s.gapsAllowed,
		FrameMbsOnly:               s.frameMbsOnly,
		MbAdaptiveFrameField:       s.mbaff,
		Direct8x8Inference:         s.direct8x8,
		Log2MaxFrameNum:            s.log2MaxFrameNum,
		PicOrderCntType:            s.pocType,
		Log2MaxPicOrderCntLsb:      s.log2MaxPocLsb,
		DeltaPicOrderAlwaysZero:    s.deltaPicOrderZero,
		PicInitQP:                  p.initQP,
		PicInitQS:                  p.initQS,
		ChromaQPIndexOffset:        p.chromaOffset,
		EntropyCodingMode:          p.cabac,
		WeightedPred:               p.weighted,
		WeightedBipredIdc:          p.bipred,
		Transform8x8Mode:           p.transform8x8,
		ConstrainedIntraPred:       p.constrainedIntr,
		BottomFieldPicOrderInFrame: p.bottomPresent,
		DeblockingFilterControl:    p.deblockControl,
		RedundantPicCntPresent:     p.redundant,
		Scaling4x4:                 p.scaling4,
		Scaling8x8:                 p.scaling8,
		FieldPic:                   d.structure != picFrame,
		Reference:                  !d.droppable,
		IDR:                        d.picIDR,
		FrameNum:                   d.poc.frameNum,
	}
	for i := range pp.Refs {
		pp.Refs[i] = PicRef{Slot: -1}
	}
	n := 0
	add := func(q *picture) {
		if q == nil || q.reference == 0 {
			return
		}
		r := d.picRef(q, 0)
		for i := range pp.Refs[:n] {
			if e := &pp.Refs[i]; e.Slot == r.Slot {
				// dpb_add merges the second field of a frame.
				if (e.Top || e.Bottom) && (e.Top != r.Top || e.Bottom != r.Bottom) {
					if r.Top {
						e.TopPOC = r.TopPOC
					} else {
						e.BottomPOC = r.BottomPOC
					}
					e.Top, e.Bottom = false, false
				}
				return
			}
		}
		if n < len(pp.Refs) {
			pp.Refs[n] = r
			n++
		}
	}
	for _, q := range d.shortRef[:d.nShort] {
		add(q)
	}
	for _, q := range d.longRef[:16] {
		add(q)
	}
	return pp
}

// sliceParams fills d.sp for the slice in d.s, as vaapi_h264's
// decode_slice fills VASliceParameterBufferH264.
func (d *Decoder) sliceParams(nal []byte, bitOffset int) *SliceParams {
	sp := &d.sp
	s := &d.s
	sh := &s.sh
	deblock := sh.deblock
	if deblock < 2 {
		deblock ^= 1
	}
	*sp = SliceParams{
		NAL:                        nal,
		DataBitOffset:              bitOffset,
		FirstMbInSlice:             sh.firstMB,
		SliceType:                  sh.typ,
		DirectSpatialMvPred:        sh.nos == sliceB && sh.directSpatial,
		CabacInitIdc:               sh.cabacInit,
		SliceQPDelta:               sh.qp - d.pps.initQP - 6*(d.bitDepth-8),
		DisableDeblockingFilterIdc: deblock,
		SliceAlphaC0OffsetDiv2:     sh.alphaOff / 2,
		SliceBetaOffsetDiv2:        sh.betaOff / 2,
		LumaLog2WeightDenom:        sh.wt.lumaDenom,
		ChromaLog2WeightDenom:      sh.wt.chromaDenom,
	}
	for l := range 2 {
		for i := range sp.RefPicList[l] {
			sp.RefPicList[l][i] = PicRef{Slot: -1}
		}
		if l >= sh.listCount {
			continue
		}
		sp.NumRefIdxActive[l] = sh.refCount[l]
		n := 0
		for i := range sh.refCount[l] {
			if r := &s.refList[l][i]; r.pic != nil && r.pic.reference != 0 {
				sp.RefPicList[l][n] = d.picRef(r.pic, r.structure)
				n++
			}
		}
		sp.LumaWeightFlag[l] = sh.wt.lumaFlag[l]
		sp.ChromaWeightFlag[l] = sh.wt.chromaFlag[l]
		for i := range min(sh.refCount[l], 32) {
			if sh.wt.lumaFlag[l] {
				sp.LumaWeight[l][i] = sh.wt.luma[l][i][0]
				sp.LumaOffset[l][i] = sh.wt.luma[l][i][1]
			} else {
				sp.LumaWeight[l][i] = 1 << sh.wt.lumaDenom
			}
			for c := range 2 {
				if sh.wt.chromaFlag[l] {
					sp.ChromaWeight[l][i][c] = sh.wt.chroma[l][i][c][0]
					sp.ChromaOffset[l][i][c] = sh.wt.chroma[l][i][c][1]
				} else {
					sp.ChromaWeight[l][i][c] = 1 << sh.wt.chromaDenom
				}
			}
		}
	}
	return sp
}

// accelSlice hands the slice in d.s to the accelerator, starting the
// picture at its first slice, as FFmpeg's decode_nal_units calls the
// hwaccel.
func (d *Decoder) accelSlice(r *bitReader) error {
	if d.curSlice == 1 {
		if err := d.Accel.StartFrame(d.pictureParams()); err != nil {
			d.accelErr = err
			return err
		}
		d.accelOn = true
	}
	if !d.accelOn {
		return ErrFormat
	}
	if err := d.Accel.Slice(&d.pp, d.sliceParams(d.nal, 8+r.pos)); err != nil {
		d.accelErr = err
		return err
	}
	return nil
}

// SPSInfo is what a sequence parameter set says of a stream's pictures.
type SPSInfo struct {
	ID, Profile, Level     int
	ChromaFormat, BitDepth int
	// Width and Height are a Frame's: the cropped picture, but for a left
	// crop FFmpeg cannot align.
	Width, Height int
	FrameMbsOnly  bool
	Colour        Colour
	// NumReorderFrames is max_num_reorder_frames, -1 where the VUI does
	// not give it.
	NumReorderFrames int
}

// ParseSPS parses an SPS NAL unit, from its header byte.
func ParseSPS(nal []byte) (SPSInfo, bool) {
	if len(nal) < 2 || nal[0]&31 != 7 {
		return SPSInfo{}, false
	}
	var buf []byte
	rbsp, n := unescape(&buf, nal[1:])
	var r bitReader
	r.init(rbsp)
	r.setEnd(max(n, 0))
	var s sps
	if !parseSPS(&r, &s) {
		return SPSInfo{}, false
	}
	ps, sx := 1, 1
	if s.bitDepth > 8 {
		ps = 2
	}
	if s.chromaFormat != 3 {
		sx = 2
	}
	cl := alignedCropLeft(s.cropL, sx, ps)
	info := SPSInfo{
		ID: s.id, Profile: s.profile, Level: s.level, ChromaFormat: s.chromaFormat, BitDepth: s.bitDepth,
		Width: s.mbW*16 - cl - s.cropR, Height: s.mbH*16 - s.cropT - s.cropB,
		FrameMbsOnly: s.frameMbsOnly, Colour: s.colour, NumReorderFrames: -1,
	}
	if s.restriction {
		info.NumReorderFrames = s.numReorder
	}
	return info, true
}
