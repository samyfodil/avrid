//go:build linux && (amd64 || arm64)

package host

import (
	"unsafe"

	"github.com/samyfodil/avrid/h264"
	"github.com/samyfodil/avrid/h265"
	"github.com/samyfodil/avrid/media"
	"github.com/samyfodil/avrid/video"
)

// libva's HEVC types and values (va.h, va_dec_hevc.h).
const (
	vaProfileHEVCMain               = 17
	vaProfileHEVCMain10             = 18
	vaRTFormatYUV420_10             = 0x100
	vaFourccP010                    = 0x30313050
	vaPictureHEVCInvalid            = 0x01
	vaPictureHEVCLongTerm           = 0x08
	vaPictureHEVCStCurrBefore       = 0x10
	vaPictureHEVCStCurrAfter        = 0x20
	vaPictureHEVCLtCurr             = 0x40
	vaSliceDataFlagAll              = 0
	vaInvalidRefIdx           uint8 = 0xff
)

type vaPictureHEVC struct {
	pictureID uint32
	poc       int32
	flags     uint32
	_         [4]uint32
}

type vaPicParamHEVC struct {
	curr                                           vaPictureHEVC
	refs                                           [15]vaPictureHEVC
	width, height                                  uint16
	picFields                                      uint32
	maxDecPicBufferingMinus1                       uint8
	bitDepthLumaMinus8, bitDepthChromaMinus8       uint8
	pcmBitDepthLumaMinus1, pcmBitDepthChromaMinus1 uint8
	log2MinCbMinus3, log2DiffMaxMinCb              uint8
	log2MinTbMinus2, log2DiffMaxMinTb              uint8
	log2MinPCMCbMinus3, log2DiffMaxMinPCMCb        uint8
	maxTransformDepthIntra, maxTransformDepthInter uint8
	initQPMinus26                                  int8
	diffCuQPDeltaDepth                             uint8
	cbQPOffset, crQPOffset                         int8
	log2ParallelMergeLevelMinus2                   uint8
	numTileColumnsMinus1, numTileRowsMinus1        uint8
	columnWidthMinus1                              [19]uint16
	rowHeightMinus1                                [21]uint16
	sliceParsingFields                             uint32
	log2MaxPocLsbMinus4                            uint8
	numShortTermRefPicSets, numLongTermRefPicsSPS  uint8
	numRefIdxL0DefaultMinus1                       uint8
	numRefIdxL1DefaultMinus1                       uint8
	betaOffsetDiv2, tcOffsetDiv2                   int8
	numExtraSliceHeaderBits                        uint8
	stRPSBits                                      uint32
	_                                              [8]uint32
}

type vaSliceParamHEVC struct {
	dataSize, dataOffset, dataFlag    uint32
	dataByteOffset, segmentAddress    uint32
	refPicList                        [2][15]uint8
	longSliceFlags                    uint32
	collocatedRefIdx                  uint8
	numRefIdxL0Minus1                 uint8
	numRefIdxL1Minus1                 uint8
	qpDelta, cbQPOffset, crQPOffset   int8
	betaOffsetDiv2, tcOffsetDiv2      int8
	lumaLog2WeightDenom               uint8
	deltaChromaLog2WeightDenom        int8
	weights                           [2]vaWeightsHEVC
	fiveMinusMaxNumMergeCand          uint8
	numEntryPoints, entryOffsetSubset uint16
	numEmuPrevnBytes                  uint16
	_                                 [2]uint32
}

// vaWeightsHEVC are a list's weights in VASliceParameterBufferHEVC.
type vaWeightsHEVC struct {
	deltaLumaWeight, lumaOffset     [15]int8
	deltaChromaWeight, chromaOffset [15][2]int8
}

type vaIQMatrixHEVC struct {
	list4x4   [6][16]uint8
	list8x8   [6][64]uint8
	list16x16 [6][64]uint8
	list32x32 [2][64]uint8
	dc16x16   [6]uint8
	dc32x32   [2]uint8
	_         [4]uint32
}

var (
	_ [604]byte  = [unsafe.Sizeof(vaPicParamHEVC{})]byte{}
	_ [264]byte  = [unsafe.Sizeof(vaSliceParamHEVC{})]byte{}
	_ [1016]byte = [unsafe.Sizeof(vaIQMatrixHEVC{})]byte{}
)

// vaHEVCProfile is the VAProfile Chrome decodes an HEVC
// general_profile_idc with (VaapiWrapper's GetProfileCodecMap: Main and
// Main Still Picture on HEVCMain, Main 10 on HEVCMain10), -1 for none.
func vaHEVCProfile(idc int) int32 {
	var p int32
	switch idc {
	case 1, 3:
		p = vaProfileHEVCMain
	case 2:
		p = vaProfileHEVCMain10
	default:
		return -1
	}
	if va.profiles[p] {
		return p
	}
	return -1
}

// vaHEVC decodes an h265.Decoder's pictures on the VA-API display, as
// Chromium's H265VaapiVideoDecoderDelegate does.
type vaHEVC struct {
	vaAccel
	hpp   vaPicParamHEVC
	hiq   vaIQMatrixHEVC
	slice vaSliceParamHEVC
	data  []byte // the slice data of slice, submitted with the next
}

// hevcHW is a video.HWDecoder of an h265.Decoder whose pictures a vaHEVC
// decodes.
type hevcHW struct {
	dec  h265.Decoder
	acc  *vaHEVC
	pics []video.HWPicture
}

func newVAHEVC(t *media.Track) (*hevcHW, error) {
	if len(t.Private) > 1 && vaHEVCProfile(int(t.Private[1]&31)) < 0 {
		return nil, errHWVideo
	}
	if t.Width > int(va.maxW) || t.Height > int(va.maxH) {
		return nil, errHWVideo
	}
	d := &hevcHW{acc: &vaHEVC{vaAccel: vaAccel{ctx: vaInvalidID, config: vaInvalidID}}}
	d.dec.Accel = d.acc
	if len(t.Private) > 0 && d.dec.Configure(t.Private) != nil {
		return nil, errHWVideo
	}
	return d, nil
}

func (d *hevcHW) Decode(data []byte, tag int, pts media.Time) error {
	d.acc.release()
	d.pics = d.pics[:0]
	if err := d.dec.Decode(data, int64(tag)); err != nil {
		return err
	}
	return d.collect()
}

func (d *hevcHW) Flush() error {
	d.acc.release()
	d.pics = d.pics[:0]
	if err := d.dec.Flush(); err != nil {
		return err
	}
	return d.collect()
}

func (d *hevcHW) collect() error {
	for i := range d.dec.Frames() {
		f := d.dec.Frame(i)
		p, err := d.acc.readAt(f.Slot, f.X, f.Y, f.W, f.H)
		if err != nil {
			return err
		}
		p.W, p.H, p.Chroma, p.Tag, p.Colour = f.W, f.H, 1, int(f.Tag), h264.Colour(f.Colour)
		if p.MSB {
			p.Depth = f.BitDepth
		}
		d.pics = append(d.pics, p)
	}
	return nil
}

func (d *hevcHW) Pictures() int                 { return len(d.pics) }
func (d *hevcHW) Picture(i int) video.HWPicture { return d.pics[i] }

func (d *hevcHW) Reset() {
	d.acc.release()
	d.pics = d.pics[:0]
	d.dec.Reset()
}

func (d *hevcHW) Close() {
	d.acc.release()
	d.pics = nil
	d.dec.Reset()
	d.acc.close()
}

func (a *vaHEVC) vaPic(r *h265.PicRef) vaPictureHEVC {
	v := vaPictureHEVC{pictureID: a.surf[r.Slot].id, poc: r.POC}
	if r.LongTerm {
		v.flags |= vaPictureHEVCLongTerm
	}
	switch {
	case r.StCurrBefore:
		v.flags |= vaPictureHEVCStCurrBefore
	case r.StCurrAfter:
		v.flags |= vaPictureHEVCStCurrAfter
	case r.LtCurr:
		v.flags |= vaPictureHEVCLtCurr
	}
	return v
}

// StartFrame fills VAPictureParameterBufferHEVC, and VAIQMatrixBufferHEVC
// where the SPS enables scaling lists, as SubmitFrameMetadata does.
func (a *vaHEVC) StartFrame(p *h265.PictureParams) error {
	va.mu.Lock()
	defer va.mu.Unlock()
	a.dropBuffers()
	a.data = nil
	s, pps := p.SPS, p.PPS
	prof := vaHEVCProfile(s.ProfileIdc)
	rt := uint32(vaRTFormatYUV420)
	if s.BitDepthLuma == 10 {
		rt = vaRTFormatYUV420_10
	}
	// H265VaapiVideoDecoderDelegate::IsChromaSamplingSupported takes 4:2:0
	// only.
	if prof < 0 || s.ChromaFormatIdc != 1 || s.BitDepthLuma > 10 || s.BitDepthLuma == 10 && prof != vaProfileHEVCMain10 {
		return errHWVideo
	}
	if s.Width > int(va.maxW) || s.Height > int(va.maxH) {
		return errHWVideo
	}
	if err := a.open(prof, rt, s.Width, s.Height); err != nil {
		return err
	}
	for _, r := range p.Refs {
		if a.surf[r.Slot].w != a.w || a.surf[r.Slot].h != a.h {
			return errHWVideo
		}
	}
	cur, err := a.surface(p.Cur.Slot)
	if err != nil {
		return err
	}
	a.cur = cur
	top := s.MaxSubLayersMinus1
	pp := &a.hpp
	*pp = vaPicParamHEVC{
		curr:                         a.vaPic(&p.Cur),
		width:                        uint16(s.Width),
		height:                       uint16(s.Height),
		maxDecPicBufferingMinus1:     uint8(s.MaxDecPicBufferingMinus1[top]),
		bitDepthLumaMinus8:           uint8(s.BitDepthLuma - 8),
		bitDepthChromaMinus8:         uint8(s.BitDepthChroma - 8),
		pcmBitDepthLumaMinus1:        uint8(max(s.PCMBitDepthLuma-1, 0)),
		pcmBitDepthChromaMinus1:      uint8(max(s.PCMBitDepthChroma-1, 0)),
		log2MinCbMinus3:              uint8(s.Log2MinCbSize - 3),
		log2DiffMaxMinCb:             uint8(s.Log2DiffMaxMinCbSize),
		log2MinTbMinus2:              uint8(s.Log2MinTbSize - 2),
		log2DiffMaxMinTb:             uint8(s.Log2DiffMaxMinTbSize),
		log2MinPCMCbMinus3:           uint8(max(s.Log2MinPCMCbSize-3, 0)),
		log2DiffMaxMinPCMCb:          uint8(s.Log2DiffMaxMinPCMCbSize),
		maxTransformDepthIntra:       uint8(s.MaxTransformDepthIntra),
		maxTransformDepthInter:       uint8(s.MaxTransformDepthInter),
		initQPMinus26:                int8(pps.InitQPMinus26),
		diffCuQPDeltaDepth:           uint8(pps.DiffCuQPDeltaDepth),
		cbQPOffset:                   int8(pps.CbQPOffset),
		crQPOffset:                   int8(pps.CrQPOffset),
		log2ParallelMergeLevelMinus2: uint8(pps.Log2ParallelMergeLevelMinus2),
		log2MaxPocLsbMinus4:          uint8(s.Log2MaxPocLsb - 4),
		numShortTermRefPicSets:       uint8(s.NumShortTermRefPicSets),
		numLongTermRefPicsSPS:        uint8(s.NumLongTermRefPicsSPS),
		numRefIdxL0DefaultMinus1:     uint8(pps.NumRefIdxL0DefaultActiveMinus1),
		numRefIdxL1DefaultMinus1:     uint8(pps.NumRefIdxL1DefaultActiveMinus1),
		betaOffsetDiv2:               int8(pps.BetaOffsetDiv2),
		tcOffsetDiv2:                 int8(pps.TcOffsetDiv2),
		numExtraSliceHeaderBits:      uint8(pps.NumExtraSliceHeaderBits),
		stRPSBits:                    uint32(p.StRPSBits),
	}
	for i := range pp.refs {
		pp.refs[i] = vaPictureHEVC{pictureID: vaInvalidID, flags: vaPictureHEVCInvalid}
	}
	for i := range min(len(p.Refs), len(pp.refs)) {
		pp.refs[i] = a.vaPic(&p.Refs[i])
	}
	pp.picFields = uint32(s.ChromaFormatIdc) | bit(s.SeparateColourPlane)<<2 | bit(s.PCMEnabled)<<3 |
		bit(s.ScalingListEnabled)<<4 | bit(pps.TransformSkipEnabled)<<5 | bit(s.AmpEnabled)<<6 |
		bit(s.StrongIntraSmoothing)<<7 | bit(pps.SignDataHiding)<<8 | bit(pps.ConstrainedIntraPred)<<9 |
		bit(pps.CuQPDeltaEnabled)<<10 | bit(pps.WeightedPred)<<11 | bit(pps.WeightedBipred)<<12 |
		bit(pps.TransquantBypassEnabled)<<13 | bit(pps.TilesEnabled)<<14 | bit(pps.EntropyCodingSync)<<15 |
		bit(pps.LoopFilterAcrossSlices)<<16 | bit(pps.LoopFilterAcrossTiles)<<17 |
		bit(s.PCMLoopFilterDisabled)<<18 | bit(s.MaxNumReorderPics[top] == 0)<<19
	pp.sliceParsingFields = bit(pps.ListsModificationPresent) | bit(s.LongTermRefPicsPresent)<<1 |
		bit(s.TemporalMVPEnabled)<<2 | bit(pps.CabacInitPresent)<<3 | bit(pps.OutputFlagPresent)<<4 |
		bit(pps.DependentSliceSegmentsEnabled)<<5 | bit(pps.SliceChromaQPOffsetsPresent)<<6 |
		bit(s.SAOEnabled)<<7 | bit(pps.DeblockingFilterOverrideEnabled)<<8 |
		bit(pps.DeblockingFilterDisabled)<<9 | bit(pps.SliceHeaderExtensionPresent)<<10 |
		bit(p.NALType >= h265.BlaWLP && p.NALType <= h265.CraNut)<<11 |
		bit(p.NALType == h265.IdrWRadl || p.NALType == h265.IdrNLP)<<12 | bit(p.IRAP)<<13
	if pps.TilesEnabled {
		pp.numTileColumnsMinus1, pp.numTileRowsMinus1 = uint8(pps.NumTileColumnsMinus1), uint8(pps.NumTileRowsMinus1)
		for i, w := range pps.TileColumns(s)[:min(pps.NumTileColumnsMinus1+1, 19)] {
			pp.columnWidthMinus1[i] = uint16(w - 1)
		}
		for i, h := range pps.TileRows(s)[:min(pps.NumTileRowsMinus1+1, 21)] {
			pp.rowHeightMinus1[i] = uint16(h - 1)
		}
	}
	if err := a.buffer(vaPictureParameterBufferType, unsafe.Pointer(pp), int(unsafe.Sizeof(*pp))); err != nil {
		return err
	}
	if !s.ScalingListEnabled {
		return nil
	}
	l := &s.ScalingList
	if pps.ScalingListPresent {
		l = &pps.ScalingList
	}
	iq := &a.hiq
	iq.list4x4, iq.list8x8, iq.list16x16 = l.List4x4, l.List8x8, l.List16x16
	iq.list32x32 = [2][64]uint8{l.List32x32[0], l.List32x32[3]}
	iq.dc16x16 = l.DC16x16
	iq.dc32x32 = [2]uint8{l.DC32x32[0], l.DC32x32[3]}
	return a.buffer(vaIQMatrixBufferType, unsafe.Pointer(iq), int(unsafe.Sizeof(*iq)))
}

// Slice fills VASliceParameterBufferHEVC as SubmitSlice does, and submits
// the slice before it: the last of a picture's is marked as such.
func (a *vaHEVC) Slice(p *h265.PictureParams, sl *h265.SliceParams) error {
	va.mu.Lock()
	defer va.mu.Unlock()
	if err := a.submitSlice(false); err != nil {
		return err
	}
	h := sl.Header
	sp := &a.slice
	*sp = vaSliceParamHEVC{
		dataSize:                   uint32(len(sl.NAL)),
		dataFlag:                   vaSliceDataFlagAll,
		dataByteOffset:             uint32(h.HeaderBytes),
		segmentAddress:             uint32(h.SegmentAddress),
		qpDelta:                    int8(h.QPDelta),
		cbQPOffset:                 int8(h.CbQPOffset),
		crQPOffset:                 int8(h.CrQPOffset),
		betaOffsetDiv2:             int8(h.BetaOffsetDiv2),
		tcOffsetDiv2:               int8(h.TcOffsetDiv2),
		lumaLog2WeightDenom:        uint8(h.LumaLog2WeightDenom),
		deltaChromaLog2WeightDenom: int8(h.ChromaLog2WeightDenom - h.LumaLog2WeightDenom),
		fiveMinusMaxNumMergeCand:   uint8(h.FiveMinusMaxNumMergeCand),
		numEmuPrevnBytes:           uint16(h.HeaderEPB),
		collocatedRefIdx:           vaInvalidRefIdx,
		numRefIdxL0Minus1:          uint8(max(h.NumRefIdxActive[0]-1, 0)),
		numRefIdxL1Minus1:          uint8(max(h.NumRefIdxActive[1]-1, 0)),
	}
	if h.TemporalMVP {
		sp.collocatedRefIdx = uint8(h.CollocatedRefIdx)
	}
	sp.longSliceFlags = bit(h.DependentSliceSegment)<<1 | uint32(h.Type)<<2 | uint32(h.ColourPlaneID)<<4 |
		bit(h.SAOLuma)<<6 | bit(h.SAOChroma)<<7 | bit(h.MvdL1Zero)<<8 | bit(h.CabacInit)<<9 |
		bit(h.TemporalMVP)<<10 | bit(h.DeblockingDisabled)<<11 | bit(h.CollocatedFromL0)<<12 |
		bit(h.LoopFilterAcrossSlices)<<13
	for l := range 2 {
		for i := range sp.refPicList[l] {
			sp.refPicList[l][i] = vaInvalidRefIdx
			if i < h.NumRefIdxActive[l] && sl.RefPicList[l][i] >= 0 && sl.RefPicList[l][i] < 15 {
				sp.refPicList[l][i] = uint8(sl.RefPicList[l][i])
			}
		}
		if l == 1 && h.Type != h265.SliceB {
			continue
		}
		w := &sp.weights[l]
		for i := range 15 {
			w.deltaLumaWeight[i] = int8(h.DeltaLumaWeight[l][i])
			w.lumaOffset[i] = int8(h.LumaOffset[l][i])
			for j := range 2 {
				w.deltaChromaWeight[i][j] = int8(h.DeltaChromaWeight[l][i][j])
				w.chromaOffset[i][j] = int8(h.ChromaOffset(p.SPS, l, i, j))
			}
		}
	}
	a.data = sl.NAL
	return nil
}

func (a *vaHEVC) submitSlice(last bool) error {
	if a.data == nil {
		return nil
	}
	if last {
		a.slice.longSliceFlags |= 1
	}
	data := a.data
	a.data = nil
	if err := a.buffer(vaSliceParameterBufferType, unsafe.Pointer(&a.slice), int(unsafe.Sizeof(a.slice))); err != nil {
		return err
	}
	return a.buffer(vaSliceDataBufferType, unsafe.Pointer(&data[0]), len(data))
}

// EndFrame submits the last slice and decodes the picture, as
// SubmitDecode does.
func (a *vaHEVC) EndFrame() error {
	va.mu.Lock()
	if err := a.submitSlice(true); err != nil {
		va.mu.Unlock()
		return err
	}
	va.mu.Unlock()
	return a.vaAccel.EndFrame()
}
