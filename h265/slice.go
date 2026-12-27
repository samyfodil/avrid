package h265

import "errors"

// errNoPS is a slice whose parameter sets have not come: the decoder
// skips it, as H265Decoder does with kMissingParameterSet.
var errNoPS = errors.New("h265: missing parameter set")

// Slice types (Table 7-7).
const (
	SliceB = 0
	SliceP = 1
	SliceI = 2
)

// SliceHeader is a slice segment header (7.3.6.1), those of a dependent
// slice segment taken from the segment it depends on.
type SliceHeader struct {
	NALType, TemporalID   int
	FirstSliceSegment     bool
	NoOutputOfPriorPics   bool
	PPSID                 int
	DependentSliceSegment bool
	SegmentAddress        int
	Type                  int
	PicOutput             bool
	ColourPlaneID         int
	PocLsb                int
	ShortTermRefPicSetSPS bool
	ShortTermRefPicSetIdx int
	// RPS is the slice's short-term reference picture set, its own or
	// the SPS's it names, and StRPSBits the bits of its own.
	RPS                StRPS
	StRPSBits          int
	NumLongTermSPS     int
	NumLongTermPics    int
	PocLsbLt           [32]int
	UsedByCurrPicLt    [32]bool
	DeltaPocMsbPresent [32]bool
	DeltaPocMsbCycleLt [32]int
	TemporalMVP        bool
	SAOLuma, SAOChroma bool
	// NumRefIdxActive is num_ref_idx_lX_active_minus1 + 1, 0 for a list
	// the slice does not use.
	NumRefIdxActive  [2]int
	ListModification [2]bool
	ListEntry        [2][16]int
	MvdL1Zero        bool
	CabacInit        bool
	CollocatedFromL0 bool
	CollocatedRefIdx int
	// The pred_weight_table(), 0 where it has none.
	LumaLog2WeightDenom      int
	ChromaLog2WeightDenom    int
	DeltaLumaWeight          [2][16]int
	LumaOffset               [2][16]int
	DeltaChromaWeight        [2][16][2]int
	DeltaChromaOffset        [2][16][2]int
	FiveMinusMaxNumMergeCand int
	QPDelta                  int
	CbQPOffset, CrQPOffset   int
	CuChromaQPOffsetEnabled  bool
	DeblockingDisabled       bool
	BetaOffsetDiv2           int
	TcOffsetDiv2             int
	LoopFilterAcrossSlices   bool
	NumEntryPoints           int
	// NumPicTotalCurr is NumPicTotalCurr (7-55) for P and B slices.
	NumPicTotalCurr int
	// HeaderBytes is the bytes of the NAL unit before slice_data(),
	// with its header and without emulation prevention bytes, and
	// HeaderEPB those bytes' emulation prevention bytes, as
	// VASliceParameterBufferHEVC's slice_data_byte_offset and
	// slice_data_num_emu_prevn_bytes count them.
	HeaderBytes, HeaderEPB int
}

// IRAP is whether the slice is of an IRAP picture.
func (h *SliceHeader) IRAP() bool { return h.NALType >= BlaWLP && h.NALType <= 23 }

// IDR is whether the slice is of an IDR picture.
func (h *SliceHeader) IDR() bool { return h.NALType == IdrWRadl || h.NALType == IdrNLP }

// ChromaOffset is ChromaOffsetLX[i][j] (7-56).
func (h *SliceHeader) ChromaOffset(s *SPS, l, i, j int) int {
	half := 1 << 7
	if s.HighPrecisionOffsets {
		half = 1 << (s.BitDepthChroma - 1)
	}
	w := 1<<h.ChromaLog2WeightDenom + h.DeltaChromaWeight[l][i][j]
	return min(max(half+h.DeltaChromaOffset[l][i][j]-(half*w)>>h.ChromaLog2WeightDenom, -half), half-1)
}

// parseSlice parses the header of slice segment NAL unit nal, whose
// header is nh, with prev the header of the segment before it in the
// picture, if any.
func parseSlice(nal []byte, nh nalHeader, spss *[16]*SPS, ppss *[64]*PPS, prev *SliceHeader) (*SliceHeader, *SPS, *PPS, error) {
	r := &reader{b: nal[2:]}
	h := &SliceHeader{NALType: nh.typ, TemporalID: nh.tid}
	h.FirstSliceSegment = r.flag()
	if h.IRAP() {
		h.NoOutputOfPriorPics = r.flag()
	}
	h.PPSID = r.in(0, 63)
	if r.bad {
		return nil, nil, nil, ErrStream
	}
	p := ppss[h.PPSID]
	if p == nil || spss[p.SPSID] == nil {
		return nil, nil, nil, errNoPS
	}
	s := spss[p.SPSID]
	if p.SCC || !checkPPS(p, s) {
		return nil, nil, nil, ErrStream
	}
	if !h.FirstSliceSegment {
		if p.DependentSliceSegmentsEnabled {
			h.DependentSliceSegment = r.flag()
		}
		h.SegmentAddress = int(r.u(ceilLog2(s.PicSizeInCtbs)))
		if h.SegmentAddress >= s.PicSizeInCtbs {
			return nil, nil, nil, ErrStream
		}
	}
	tid := min(h.TemporalID, s.MaxSubLayersMinus1)
	if h.DependentSliceSegment {
		if prev == nil || prev.PPSID != h.PPSID {
			return nil, nil, nil, ErrStream
		}
		own := *h
		*h = *prev
		h.NALType, h.TemporalID = own.NALType, own.TemporalID
		h.FirstSliceSegment, h.NoOutputOfPriorPics = own.FirstSliceSegment, own.NoOutputOfPriorPics
		h.DependentSliceSegment, h.SegmentAddress = true, own.SegmentAddress
	} else {
		h.PicOutput = true
		h.CollocatedFromL0 = true
		h.DeblockingDisabled = p.DeblockingFilterDisabled
		h.BetaOffsetDiv2, h.TcOffsetDiv2 = p.BetaOffsetDiv2, p.TcOffsetDiv2
		h.LoopFilterAcrossSlices = p.LoopFilterAcrossSlices
		r.skip(p.NumExtraSliceHeaderBits)
		h.Type = r.in(0, 2)
		if h.IRAP() || s.MaxDecPicBufferingMinus1[tid] == 0 {
			if h.Type != SliceI {
				return nil, nil, nil, ErrStream
			}
		}
		if p.OutputFlagPresent {
			h.PicOutput = r.flag()
		}
		if s.SeparateColourPlane {
			h.ColourPlaneID = int(r.u(2))
		}
		if !h.IDR() {
			h.PocLsb = int(r.u(s.Log2MaxPocLsb))
			h.ShortTermRefPicSetSPS = r.flag()
			if !h.ShortTermRefPicSetSPS {
				before := r.bitPos()
				parseStRPS(r, s, s.NumShortTermRefPicSets, true)
				h.RPS = s.StRPS[s.NumShortTermRefPicSets]
				h.StRPSBits = r.bitPos() - before
			} else {
				if s.NumShortTermRefPicSets == 0 {
					return nil, nil, nil, ErrStream
				}
				if s.NumShortTermRefPicSets > 1 {
					h.ShortTermRefPicSetIdx = int(r.u(ceilLog2(s.NumShortTermRefPicSets)))
					if h.ShortTermRefPicSetIdx >= s.NumShortTermRefPicSets {
						return nil, nil, nil, ErrStream
					}
				}
				h.RPS = s.StRPS[h.ShortTermRefPicSetIdx]
			}
			if r.bad {
				return nil, nil, nil, ErrStream
			}
			if s.LongTermRefPicsPresent {
				if s.NumLongTermRefPicsSPS > 0 {
					h.NumLongTermSPS = r.in(0, s.NumLongTermRefPicsSPS)
				}
				h.NumLongTermPics = r.in(0, 32-h.NumLongTermSPS)
				if r.bad || h.NumLongTermPics > s.MaxDecPicBufferingMinus1[tid]-h.RPS.NumNegative-h.RPS.NumPositive-h.NumLongTermSPS {
					return nil, nil, nil, ErrStream
				}
				for i := range h.NumLongTermSPS + h.NumLongTermPics {
					if i < h.NumLongTermSPS {
						idx := 0
						if s.NumLongTermRefPicsSPS > 1 {
							idx = int(r.u(ceilLog2(s.NumLongTermRefPicsSPS)))
							if idx >= s.NumLongTermRefPicsSPS {
								return nil, nil, nil, ErrStream
							}
						}
						h.PocLsbLt[i], h.UsedByCurrPicLt[i] = s.LtRefPicPocLsbSPS[idx], s.UsedByCurrPicLtSPS[idx]
					} else {
						h.PocLsbLt[i] = int(r.u(s.Log2MaxPocLsb))
						h.UsedByCurrPicLt[i] = r.flag()
					}
					h.DeltaPocMsbPresent[i] = r.flag()
					if h.DeltaPocMsbPresent[i] {
						h.DeltaPocMsbCycleLt[i] = r.in(0, 1<<(32-s.Log2MaxPocLsb))
						if i != 0 && i != h.NumLongTermSPS {
							h.DeltaPocMsbCycleLt[i] += h.DeltaPocMsbCycleLt[i-1]
						}
					}
				}
			}
			if s.TemporalMVPEnabled {
				h.TemporalMVP = r.flag()
			}
		}
		if s.SAOEnabled {
			h.SAOLuma = r.flag()
			if s.ChromaArrayType != 0 {
				h.SAOChroma = r.flag()
			}
		}
		if h.Type != SliceI {
			h.NumRefIdxActive[0] = p.NumRefIdxL0DefaultActiveMinus1 + 1
			if h.Type == SliceB {
				h.NumRefIdxActive[1] = p.NumRefIdxL1DefaultActiveMinus1 + 1
			}
			if r.flag() {
				h.NumRefIdxActive[0] = r.in(0, 14) + 1
				if h.Type == SliceB {
					h.NumRefIdxActive[1] = r.in(0, 14) + 1
				}
			}
			for i := range h.RPS.NumNegative {
				if h.RPS.UsedS0[i] {
					h.NumPicTotalCurr++
				}
			}
			for i := range h.RPS.NumPositive {
				if h.RPS.UsedS1[i] {
					h.NumPicTotalCurr++
				}
			}
			for i := range h.NumLongTermSPS + h.NumLongTermPics {
				if h.UsedByCurrPicLt[i] {
					h.NumPicTotalCurr++
				}
			}
			if h.NumPicTotalCurr == 0 {
				return nil, nil, nil, ErrStream
			}
			if p.ListsModificationPresent && h.NumPicTotalCurr > 1 {
				n := ceilLog2(h.NumPicTotalCurr)
				for l := range 2 {
					if h.NumRefIdxActive[l] == 0 {
						continue
					}
					if h.ListModification[l] = r.flag(); h.ListModification[l] {
						for i := range h.NumRefIdxActive[l] {
							if h.ListEntry[l][i] = int(r.u(n)); h.ListEntry[l][i] >= h.NumPicTotalCurr {
								return nil, nil, nil, ErrStream
							}
						}
					}
				}
			}
			if h.Type == SliceB {
				h.MvdL1Zero = r.flag()
			}
			if p.CabacInitPresent {
				h.CabacInit = r.flag()
			}
			if h.TemporalMVP {
				if h.Type == SliceB {
					h.CollocatedFromL0 = r.flag()
				}
				if l := 1 - bit(h.CollocatedFromL0); h.NumRefIdxActive[l] > 1 {
					h.CollocatedRefIdx = r.in(0, h.NumRefIdxActive[l]-1)
				}
			}
			if p.WeightedPred && h.Type == SliceP || p.WeightedBipred && h.Type == SliceB {
				parseWeights(r, s, h)
			}
			h.FiveMinusMaxNumMergeCand = r.in(0, 4)
		}
		h.QPDelta = r.se()
		if qp := 26 + p.InitQPMinus26 + h.QPDelta; qp < -6*(s.BitDepthLuma-8) || qp > 51 {
			return nil, nil, nil, ErrStream
		}
		if p.SliceChromaQPOffsetsPresent {
			h.CbQPOffset, h.CrQPOffset = r.sin(-12, 12), r.sin(-12, 12)
		}
		if p.ChromaQPOffsetListEnabled {
			h.CuChromaQPOffsetEnabled = r.flag()
		}
		if p.DeblockingFilterOverrideEnabled && r.flag() {
			h.DeblockingDisabled = r.flag()
			if !h.DeblockingDisabled {
				h.BetaOffsetDiv2, h.TcOffsetDiv2 = r.sin(-6, 6), r.sin(-6, 6)
			}
		}
		if p.LoopFilterAcrossSlices && (h.SAOLuma || h.SAOChroma || !h.DeblockingDisabled) {
			h.LoopFilterAcrossSlices = r.flag()
		}
	}
	h.NumEntryPoints = 0
	if p.TilesEnabled || p.EntropyCodingSync {
		h.NumEntryPoints = r.in(0, (p.NumTileColumnsMinus1+1)*s.PicHeightInCtbs-1)
		if h.NumEntryPoints > 0 {
			n := r.in(0, 31) + 1
			for range h.NumEntryPoints {
				if r.u(n); r.bad {
					break
				}
			}
		}
	}
	if p.SliceHeaderExtensionPresent {
		r.skip(8 * r.in(0, 256))
	}
	if r.u(1) != 1 {
		return nil, nil, nil, ErrStream
	}
	for !r.aligned() && !r.bad {
		r.u(1)
	}
	if r.bad {
		return nil, nil, nil, ErrStream
	}
	h.HeaderEPB = r.epb
	h.HeaderBytes = 2 + r.i - r.epb
	return h, s, p, nil
}

func (r *reader) bitPos() int { return 8*(r.i-r.epb) + r.bit }

func bit(b bool) int {
	if b {
		return 1
	}
	return 0
}

// parseWeights is pred_weight_table() (7.3.6.3).
func parseWeights(r *reader, s *SPS, h *SliceHeader) {
	h.LumaLog2WeightDenom = r.in(0, 7)
	if s.ChromaArrayType != 0 {
		h.ChromaLog2WeightDenom = h.LumaLog2WeightDenom + r.se()
		if h.ChromaLog2WeightDenom < 0 || h.ChromaLog2WeightDenom > 7 {
			r.bad = true
			return
		}
	}
	halfY, halfC := 1<<7, 1<<7
	if s.HighPrecisionOffsets {
		halfY, halfC = 1<<(s.BitDepthLuma-1), 1<<(s.BitDepthChroma-1)
	}
	for l := range 2 {
		n := h.NumRefIdxActive[l]
		var luma, chroma [16]bool
		for i := range n {
			luma[i] = r.flag()
		}
		if s.ChromaArrayType != 0 {
			for i := range n {
				chroma[i] = r.flag()
			}
		}
		for i := range n {
			if luma[i] {
				h.DeltaLumaWeight[l][i] = r.sin(-128, 127)
				h.LumaOffset[l][i] = r.sin(-halfY, halfY-1)
			}
			if chroma[i] {
				for j := range 2 {
					h.DeltaChromaWeight[l][i][j] = r.sin(-128, 127)
					h.DeltaChromaOffset[l][i][j] = r.sin(-4*halfC, 4*halfC-1)
				}
			}
		}
	}
}
