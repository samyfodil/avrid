package h265

// ScalingList is scaling_list_data() (7.3.4) as ScalingFactor takes it:
// each matrix in raster order, as FFmpeg's and Chromium's VA-API
// accelerators hand VAIQMatrixBufferHEVC its lists.
type ScalingList struct {
	List4x4   [6][16]uint8
	List8x8   [6][64]uint8
	List16x16 [6][64]uint8
	List32x32 [6][64]uint8 // matrices 0 and 3
	DC16x16   [6]uint8
	DC32x32   [6]uint8
}

// StRPS is a short-term reference picture set (7.4.8): the POC deltas
// before and after the picture's, nearest first.
type StRPS struct {
	NumNegative, NumPositive int
	DeltaPocS0, DeltaPocS1   [16]int32
	UsedS0, UsedS1           [16]bool
}

// Colour is the colour description of a VUI (E.2.1).
type Colour struct {
	Primaries, Transfer, Matrix int
	FullRange                   bool
}

// SPS is a sequence parameter set (7.3.2.2) and the variables it gives.
type SPS struct {
	ID, VPSID                int
	MaxSubLayersMinus1       int
	ProfileIdc, Level        int
	ProfileCompatibility     uint32
	ChromaFormatIdc          int
	SeparateColourPlane      bool
	ChromaArrayType          int
	Width, Height            int // pic_{width,height}_in_luma_samples
	ConfLeft, ConfRight      int // the conformance window, in luma samples
	ConfTop, ConfBottom      int
	BitDepthLuma             int
	BitDepthChroma           int
	Log2MaxPocLsb            int
	MaxDecPicBufferingMinus1 [7]int
	MaxNumReorderPics        [7]int
	MaxLatencyIncreasePlus1  [7]int
	Log2MinCbSize            int
	Log2DiffMaxMinCbSize     int
	Log2MinTbSize            int
	Log2DiffMaxMinTbSize     int
	MaxTransformDepthInter   int
	MaxTransformDepthIntra   int
	ScalingListEnabled       bool
	ScalingList              ScalingList // the SPS's or the default
	AmpEnabled               bool
	SAOEnabled               bool
	PCMEnabled               bool
	PCMBitDepthLuma          int
	PCMBitDepthChroma        int
	Log2MinPCMCbSize         int
	Log2DiffMaxMinPCMCbSize  int
	PCMLoopFilterDisabled    bool
	NumShortTermRefPicSets   int
	StRPS                    [65]StRPS // the SPS's sets, and the slice's at NumShortTermRefPicSets
	LongTermRefPicsPresent   bool
	NumLongTermRefPicsSPS    int
	LtRefPicPocLsbSPS        [32]int
	UsedByCurrPicLtSPS       [32]bool
	TemporalMVPEnabled       bool
	StrongIntraSmoothing     bool
	Colour                   Colour
	HighPrecisionOffsets     bool
	ImplicitRdpcm            bool
	ExplicitRdpcm            bool
	ExtendedPrecision        bool
	IntraSmoothingDisabled   bool
	PersistentRiceAdaptation bool
	CabacBypassAlignment     bool
	TransformSkipRotation    bool
	TransformSkipContext     bool
	CtbLog2Size              int
	PicWidthInCtbs           int
	PicHeightInCtbs          int
	PicSizeInCtbs            int
	MaxDpbSize               int
}

// PPS is a picture parameter set (7.3.2.3).
type PPS struct {
	ID, SPSID                       int
	DependentSliceSegmentsEnabled   bool
	OutputFlagPresent               bool
	NumExtraSliceHeaderBits         int
	SignDataHiding                  bool
	CabacInitPresent                bool
	NumRefIdxL0DefaultActiveMinus1  int
	NumRefIdxL1DefaultActiveMinus1  int
	InitQPMinus26                   int
	ConstrainedIntraPred            bool
	TransformSkipEnabled            bool
	CuQPDeltaEnabled                bool
	DiffCuQPDeltaDepth              int
	CbQPOffset, CrQPOffset          int
	SliceChromaQPOffsetsPresent     bool
	WeightedPred, WeightedBipred    bool
	TransquantBypassEnabled         bool
	TilesEnabled                    bool
	EntropyCodingSync               bool
	NumTileColumnsMinus1            int
	NumTileRowsMinus1               int
	UniformSpacing                  bool
	ColumnWidthMinus1               [20]int
	RowHeightMinus1                 [22]int
	LoopFilterAcrossTiles           bool
	LoopFilterAcrossSlices          bool
	DeblockingFilterOverrideEnabled bool
	DeblockingFilterDisabled        bool
	BetaOffsetDiv2, TcOffsetDiv2    int
	ScalingListPresent              bool
	ScalingList                     ScalingList
	ListsModificationPresent        bool
	Log2ParallelMergeLevelMinus2    int
	SliceHeaderExtensionPresent     bool
	Log2MaxTransformSkipSizeMinus2  int
	CrossComponentPrediction        bool
	ChromaQPOffsetListEnabled       bool
	DiffCuChromaQPOffsetDepth       int
	ChromaQPOffsetListLenMinus1     int
	CbQPOffsetList, CrQPOffsetList  [6]int
	Log2SAOOffsetScaleLuma          int
	Log2SAOOffsetScaleChroma        int
	SCC                             bool // has pps_scc_extension, which this package does not parse
}

// TileColumns is the width of each tile column in CTBs (6.5.1).
func (p *PPS) TileColumns(s *SPS) []int {
	return tileSizes(p.UniformSpacing, p.NumTileColumnsMinus1, p.ColumnWidthMinus1[:], s.PicWidthInCtbs)
}

// TileRows is the height of each tile row in CTBs (6.5.1).
func (p *PPS) TileRows(s *SPS) []int {
	return tileSizes(p.UniformSpacing, p.NumTileRowsMinus1, p.RowHeightMinus1[:], s.PicHeightInCtbs)
}

func tileSizes(uniform bool, minus1 int, given []int, ctbs int) []int {
	out := make([]int, minus1+1)
	n := minus1 + 1
	if uniform {
		for i := range out {
			out[i] = (i+1)*ctbs/n - i*ctbs/n
		}
		return out
	}
	rest := ctbs
	for i := range minus1 {
		out[i] = given[i] + 1
		rest -= out[i]
	}
	out[minus1] = rest
	return out
}

func parsePTL(r *reader, s *SPS, maxSubLayersMinus1 int) {
	r.u(3) // general_profile_space, general_tier_flag
	s.ProfileIdc = int(r.u(5))
	s.ProfileCompatibility = r.u(32)
	r.skip(4 + 43 + 1)
	s.Level = int(r.u(8))
	var profile, level [8]bool
	for i := range maxSubLayersMinus1 {
		profile[i], level[i] = r.flag(), r.flag()
	}
	if maxSubLayersMinus1 > 0 {
		r.skip(2 * (8 - maxSubLayersMinus1))
	}
	for i := range maxSubLayersMinus1 {
		if profile[i] {
			r.skip(88)
		}
		if level[i] {
			r.skip(8)
		}
	}
}

// Table 7-6's default 8×8 and larger lists, in up-right diagonal order.
var (
	defaultIntra = [64]uint8{
		16, 16, 16, 16, 16, 16, 16, 16, 16, 16, 17, 16, 17, 16, 17, 18,
		17, 18, 18, 17, 18, 21, 19, 20, 21, 20, 19, 21, 24, 22, 22, 24,
		24, 22, 22, 24, 25, 25, 27, 30, 27, 25, 25, 29, 31, 35, 35, 31,
		29, 36, 41, 44, 41, 36, 47, 54, 54, 47, 65, 70, 65, 88, 88, 115}
	defaultInter = [64]uint8{
		16, 16, 16, 16, 16, 16, 16, 16, 16, 16, 17, 17, 17, 17, 17, 18,
		18, 18, 18, 18, 18, 20, 20, 20, 20, 20, 20, 20, 24, 24, 24, 24,
		24, 24, 24, 24, 25, 25, 25, 25, 25, 25, 25, 28, 28, 28, 28, 28,
		28, 33, 33, 33, 33, 33, 41, 41, 41, 41, 54, 54, 54, 71, 71, 91}
	diag4x4, diag8x8 = diagScan(4), diagScan(8)
)

// diagScan is the up-right diagonal scan of a n×n block (6.5.3): the
// raster position of each scan position.
func diagScan(n int) []int {
	out := make([]int, 0, n*n)
	for x, y := 0, 0; len(out) < n*n; {
		for y >= 0 {
			if x < n && y < n {
				out = append(out, y*n+x)
			}
			y--
			x++
		}
		y, x = x, 0
	}
	return out
}

// defaultScaling is the lists of an SPS or PPS without scaling_list_data
// (7.4.5).
func defaultScaling() ScalingList {
	var l ScalingList
	for m := range 6 {
		for i := range l.List4x4[m] {
			l.List4x4[m][i] = 16
		}
		def := &defaultIntra
		if m >= 3 {
			def = &defaultInter
		}
		for i, pos := range diag8x8 {
			l.List8x8[m][pos] = def[i]
			l.List16x16[m][pos] = def[i]
			l.List32x32[m][pos] = def[i]
		}
		l.DC16x16[m], l.DC32x32[m] = 16, 16
	}
	return l
}

// parseScaling is scaling_list_data() (7.3.4), as ParseScalingListData
// reads it.
func parseScaling(r *reader, l *ScalingList) {
	*l = defaultScaling()
	for size := range 4 {
		step := 1
		if size == 3 {
			step = 3
		}
		for m := 0; m < 6; m += step {
			list := func(id int) []uint8 {
				switch size {
				case 0:
					return l.List4x4[id][:]
				case 1:
					return l.List8x8[id][:]
				case 2:
					return l.List16x16[id][:]
				}
				return l.List32x32[id][:]
			}
			dc := func(id int) *uint8 {
				if size == 2 {
					return &l.DC16x16[id]
				}
				return &l.DC32x32[id]
			}
			if !r.flag() {
				delta := r.in(0, m/step)
				if delta != 0 {
					ref := m - delta*step
					copy(list(m), list(ref))
					if size > 1 {
						*dc(m) = *dc(ref)
					}
				}
				continue
			}
			next := 8
			if size > 1 {
				next = r.sin(-7, 247) + 8
				*dc(m) = uint8(next)
			}
			scan := diag8x8
			if size == 0 {
				scan = diag4x4
			}
			dst := list(m)
			for _, pos := range scan {
				next = (next + r.sin(-128, 127) + 256) % 256
				dst[pos] = uint8(next)
			}
		}
	}
}

// parseStRPS is st_ref_pic_set(idx) (7.3.7), its variables derived as
// 7.4.8 does.
func parseStRPS(r *reader, s *SPS, idx int, inSlice bool) {
	rps := &s.StRPS[idx]
	*rps = StRPS{}
	maxPics := s.MaxDecPicBufferingMinus1[s.MaxSubLayersMinus1]
	if idx != 0 && r.flag() {
		delta := 1
		if inSlice {
			delta = r.in(0, idx-1) + 1
		}
		ref := &s.StRPS[idx-delta]
		sign := r.flag()
		deltaRps := int32(r.in(0, 1<<15-1) + 1)
		if sign {
			deltaRps = -deltaRps
		}
		n := ref.NumNegative + ref.NumPositive
		var used, use [17]bool
		for j := 0; j <= n; j++ {
			used[j] = r.flag()
			use[j] = true
			if !used[j] {
				use[j] = r.flag()
			}
		}
		add := func(neg bool, d int32, u bool) {
			if neg {
				if rps.NumNegative < 16 {
					rps.DeltaPocS0[rps.NumNegative], rps.UsedS0[rps.NumNegative] = d, u
				}
				rps.NumNegative++
				return
			}
			if rps.NumPositive < 16 {
				rps.DeltaPocS1[rps.NumPositive], rps.UsedS1[rps.NumPositive] = d, u
			}
			rps.NumPositive++
		}
		for j := ref.NumPositive - 1; j >= 0; j-- {
			if d := ref.DeltaPocS1[j] + deltaRps; d < 0 && use[ref.NumNegative+j] {
				add(true, d, used[ref.NumNegative+j])
			}
		}
		if deltaRps < 0 && use[n] {
			add(true, deltaRps, used[n])
		}
		for j := range ref.NumNegative {
			if d := ref.DeltaPocS0[j] + deltaRps; d < 0 && use[j] {
				add(true, d, used[j])
			}
		}
		for j := ref.NumNegative - 1; j >= 0; j-- {
			if d := ref.DeltaPocS0[j] + deltaRps; d > 0 && use[j] {
				add(false, d, used[j])
			}
		}
		if deltaRps > 0 && use[n] {
			add(false, deltaRps, used[n])
		}
		for j := range ref.NumPositive {
			if d := ref.DeltaPocS1[j] + deltaRps; d > 0 && use[ref.NumNegative+j] {
				add(false, d, used[ref.NumNegative+j])
			}
		}
		if rps.NumNegative+rps.NumPositive > 16 || rps.NumNegative > maxPics || rps.NumPositive > maxPics {
			r.bad = true
		}
		return
	}
	rps.NumNegative = r.in(0, maxPics)
	rps.NumPositive = r.in(0, maxPics-rps.NumNegative)
	if r.bad {
		rps.NumNegative, rps.NumPositive = 0, 0
		return
	}
	var poc int32
	for i := range rps.NumNegative {
		poc -= int32(r.in(0, 1<<15-1) + 1)
		rps.DeltaPocS0[i], rps.UsedS0[i] = poc, r.flag()
	}
	poc = 0
	for i := range rps.NumPositive {
		poc += int32(r.in(0, 1<<15-1) + 1)
		rps.DeltaPocS1[i], rps.UsedS1[i] = poc, r.flag()
	}
}

func parseHRD(r *reader, common bool, maxSubLayersMinus1 int) {
	nal, vcl, subPic := false, false, false
	if common {
		nal, vcl = r.flag(), r.flag()
		if nal || vcl {
			subPic = r.flag()
			if subPic {
				r.skip(8 + 5 + 1 + 5)
			}
			r.skip(8)
			if subPic {
				r.skip(4)
			}
			r.skip(15)
		}
	}
	for range maxSubLayersMinus1 + 1 {
		fixed := r.flag()
		if !fixed {
			fixed = r.flag()
		}
		low := false
		if fixed {
			r.ue()
		} else {
			low = r.flag()
		}
		cpb := 0
		if !low {
			cpb = r.in(0, 31)
		}
		for _, on := range []bool{nal, vcl} {
			if !on {
				continue
			}
			for range cpb + 1 {
				r.ue()
				r.ue()
				if subPic {
					r.ue()
					r.ue()
				}
				r.u(1)
			}
		}
		if r.bad {
			return
		}
	}
}

func parseVUI(r *reader, s *SPS) {
	if r.flag() && r.u(8) == 255 {
		r.skip(32)
	}
	if r.flag() {
		r.u(1)
	}
	if r.flag() {
		r.u(3)
		s.Colour.FullRange = r.flag()
		if r.flag() {
			s.Colour.Primaries, s.Colour.Transfer, s.Colour.Matrix = int(r.u(8)), int(r.u(8)), int(r.u(8))
		}
	}
	if r.flag() {
		r.ue()
		r.ue()
	}
	r.skip(3)
	if r.flag() {
		for range 4 {
			r.ue()
		}
	}
	if r.flag() {
		r.skip(64)
		if r.flag() {
			r.ue()
		}
		if r.flag() {
			parseHRD(r, true, s.MaxSubLayersMinus1)
		}
	}
	if r.flag() {
		r.skip(3)
		for range 5 {
			r.ue()
		}
	}
}

// parseSPS parses an SPS NAL unit's payload, after its header.
func parseSPS(b []byte) (*SPS, error) {
	r := &reader{b: b}
	s := &SPS{Colour: Colour{Primaries: 2, Transfer: 2, Matrix: 2}}
	s.VPSID = int(r.u(4))
	s.MaxSubLayersMinus1 = int(r.u(3))
	if s.MaxSubLayersMinus1 > 6 {
		return nil, ErrStream
	}
	r.u(1)
	parsePTL(r, s, s.MaxSubLayersMinus1)
	s.ID = r.in(0, 15)
	s.ChromaFormatIdc = r.in(0, 3)
	if s.ChromaFormatIdc == 3 {
		s.SeparateColourPlane = r.flag()
	}
	s.ChromaArrayType = s.ChromaFormatIdc
	if s.SeparateColourPlane {
		s.ChromaArrayType = 0
	}
	s.Width, s.Height = r.in(1, 16888), r.in(1, 16888)
	subW, subH := 1, 1
	switch s.ChromaArrayType {
	case 1:
		subW, subH = 2, 2
	case 2:
		subW = 2
	}
	if r.flag() {
		s.ConfLeft, s.ConfRight = r.in(0, s.Width)*subW, r.in(0, s.Width)*subW
		s.ConfTop, s.ConfBottom = r.in(0, s.Height)*subH, r.in(0, s.Height)*subH
		if s.ConfLeft+s.ConfRight >= s.Width || s.ConfTop+s.ConfBottom >= s.Height {
			return nil, ErrStream
		}
	}
	s.BitDepthLuma, s.BitDepthChroma = r.in(0, 8)+8, r.in(0, 8)+8
	s.Log2MaxPocLsb = r.in(0, 12) + 4
	all := r.flag()
	from := s.MaxSubLayersMinus1
	if all {
		from = 0
	}
	for i := from; i <= s.MaxSubLayersMinus1; i++ {
		s.MaxDecPicBufferingMinus1[i] = r.in(0, 15)
		s.MaxNumReorderPics[i] = r.in(0, s.MaxDecPicBufferingMinus1[i])
		s.MaxLatencyIncreasePlus1[i] = r.ue()
	}
	for i := range from {
		s.MaxDecPicBufferingMinus1[i] = s.MaxDecPicBufferingMinus1[from]
		s.MaxNumReorderPics[i] = s.MaxNumReorderPics[from]
		s.MaxLatencyIncreasePlus1[i] = s.MaxLatencyIncreasePlus1[from]
	}
	s.Log2MinCbSize = r.in(0, 3) + 3
	s.Log2DiffMaxMinCbSize = r.in(0, 3)
	s.Log2MinTbSize = r.in(0, 3) + 2
	s.Log2DiffMaxMinTbSize = r.in(0, 3)
	s.MaxTransformDepthInter = r.in(0, 4)
	s.MaxTransformDepthIntra = r.in(0, 4)
	s.CtbLog2Size = s.Log2MinCbSize + s.Log2DiffMaxMinCbSize
	if r.bad || s.CtbLog2Size > 6 || s.CtbLog2Size < 4 || s.Log2MinTbSize >= s.Log2MinCbSize || s.Log2MinTbSize+s.Log2DiffMaxMinTbSize > min(s.CtbLog2Size, 5) ||
		s.Width%(1<<s.Log2MinCbSize) != 0 || s.Height%(1<<s.Log2MinCbSize) != 0 {
		return nil, ErrStream
	}
	s.ScalingListEnabled = r.flag()
	s.ScalingList = defaultScaling()
	if s.ScalingListEnabled && r.flag() {
		parseScaling(r, &s.ScalingList)
	}
	s.AmpEnabled = r.flag()
	s.SAOEnabled = r.flag()
	s.PCMEnabled = r.flag()
	if s.PCMEnabled {
		s.PCMBitDepthLuma, s.PCMBitDepthChroma = int(r.u(4))+1, int(r.u(4))+1
		s.Log2MinPCMCbSize = r.in(0, 2) + 3
		s.Log2DiffMaxMinPCMCbSize = r.in(0, 2)
		s.PCMLoopFilterDisabled = r.flag()
		if s.PCMBitDepthLuma > s.BitDepthLuma || s.PCMBitDepthChroma > s.BitDepthChroma || s.Log2MinPCMCbSize+s.Log2DiffMaxMinPCMCbSize > min(s.CtbLog2Size, 5) {
			return nil, ErrStream
		}
	}
	s.NumShortTermRefPicSets = r.in(0, 64)
	for i := range s.NumShortTermRefPicSets {
		if parseStRPS(r, s, i, false); r.bad {
			return nil, ErrStream
		}
	}
	s.LongTermRefPicsPresent = r.flag()
	if s.LongTermRefPicsPresent {
		s.NumLongTermRefPicsSPS = r.in(0, 32)
		for i := range s.NumLongTermRefPicsSPS {
			s.LtRefPicPocLsbSPS[i] = int(r.u(s.Log2MaxPocLsb))
			s.UsedByCurrPicLtSPS[i] = r.flag()
		}
	}
	s.TemporalMVPEnabled = r.flag()
	s.StrongIntraSmoothing = r.flag()
	if r.flag() {
		parseVUI(r, s)
	}
	if r.flag() {
		rext := r.flag()
		r.u(7)
		if rext {
			s.TransformSkipRotation = r.flag()
			s.TransformSkipContext = r.flag()
			s.ImplicitRdpcm = r.flag()
			s.ExplicitRdpcm = r.flag()
			s.ExtendedPrecision = r.flag()
			s.IntraSmoothingDisabled = r.flag()
			s.HighPrecisionOffsets = r.flag()
			s.PersistentRiceAdaptation = r.flag()
			s.CabacBypassAlignment = r.flag()
		}
	}
	if r.bad {
		return nil, ErrStream
	}
	ctb := 1 << s.CtbLog2Size
	s.PicWidthInCtbs = (s.Width + ctb - 1) / ctb
	s.PicHeightInCtbs = (s.Height + ctb - 1) / ctb
	s.PicSizeInCtbs = s.PicWidthInCtbs * s.PicHeightInCtbs
	s.MaxDpbSize = s.MaxDecPicBufferingMinus1[s.MaxSubLayersMinus1] + 1
	return s, nil
}

// parsePPS parses a PPS NAL unit's payload, after its header.
func parsePPS(b []byte) (*PPS, error) {
	r := &reader{b: b}
	p := &PPS{LoopFilterAcrossTiles: true}
	p.ID = r.in(0, 63)
	p.SPSID = r.in(0, 15)
	p.DependentSliceSegmentsEnabled = r.flag()
	p.OutputFlagPresent = r.flag()
	p.NumExtraSliceHeaderBits = int(r.u(3))
	p.SignDataHiding = r.flag()
	p.CabacInitPresent = r.flag()
	p.NumRefIdxL0DefaultActiveMinus1 = r.in(0, 14)
	p.NumRefIdxL1DefaultActiveMinus1 = r.in(0, 14)
	p.InitQPMinus26 = r.sin(-(26 + 6*8), 25)
	p.ConstrainedIntraPred = r.flag()
	p.TransformSkipEnabled = r.flag()
	p.CuQPDeltaEnabled = r.flag()
	if p.CuQPDeltaEnabled {
		p.DiffCuQPDeltaDepth = r.in(0, 3)
	}
	p.CbQPOffset, p.CrQPOffset = r.sin(-12, 12), r.sin(-12, 12)
	p.SliceChromaQPOffsetsPresent = r.flag()
	p.WeightedPred, p.WeightedBipred = r.flag(), r.flag()
	p.TransquantBypassEnabled = r.flag()
	p.TilesEnabled, p.EntropyCodingSync = r.flag(), r.flag()
	if p.TilesEnabled {
		p.NumTileColumnsMinus1 = r.in(0, 19)
		p.NumTileRowsMinus1 = r.in(0, 21)
		if r.bad || p.NumTileColumnsMinus1 == 0 && p.NumTileRowsMinus1 == 0 {
			return nil, ErrStream
		}
		p.UniformSpacing = r.flag()
		if !p.UniformSpacing {
			for i := range p.NumTileColumnsMinus1 {
				p.ColumnWidthMinus1[i] = r.in(0, 1<<16)
			}
			for i := range p.NumTileRowsMinus1 {
				p.RowHeightMinus1[i] = r.in(0, 1<<16)
			}
		}
		p.LoopFilterAcrossTiles = r.flag()
	}
	p.LoopFilterAcrossSlices = r.flag()
	if r.flag() {
		p.DeblockingFilterOverrideEnabled = r.flag()
		p.DeblockingFilterDisabled = r.flag()
		if !p.DeblockingFilterDisabled {
			p.BetaOffsetDiv2, p.TcOffsetDiv2 = r.sin(-6, 6), r.sin(-6, 6)
		}
	}
	p.ScalingListPresent = r.flag()
	if p.ScalingListPresent {
		parseScaling(r, &p.ScalingList)
	}
	p.ListsModificationPresent = r.flag()
	p.Log2ParallelMergeLevelMinus2 = r.in(0, 4)
	p.SliceHeaderExtensionPresent = r.flag()
	if r.flag() {
		rext := r.flag()
		r.u(2)
		p.SCC = r.flag()
		r.u(4)
		if rext {
			if p.TransformSkipEnabled {
				p.Log2MaxTransformSkipSizeMinus2 = r.in(0, 3)
			}
			p.CrossComponentPrediction = r.flag()
			p.ChromaQPOffsetListEnabled = r.flag()
			if p.ChromaQPOffsetListEnabled {
				p.DiffCuChromaQPOffsetDepth = r.in(0, 3)
				p.ChromaQPOffsetListLenMinus1 = r.in(0, 5)
				for i := 0; i <= p.ChromaQPOffsetListLenMinus1; i++ {
					p.CbQPOffsetList[i], p.CrQPOffsetList[i] = r.sin(-12, 12), r.sin(-12, 12)
				}
			}
			p.Log2SAOOffsetScaleLuma = r.in(0, 6)
			p.Log2SAOOffsetScaleChroma = r.in(0, 6)
		}
	}
	if r.bad {
		return nil, ErrStream
	}
	return p, nil
}

// checkPPS checks p goes with s, as H265Parser::ParsePPS does once it has
// both.
func checkPPS(p *PPS, s *SPS) bool {
	if p.InitQPMinus26 < -(26+6*(s.BitDepthLuma-8)) || p.TilesEnabled && (p.NumTileColumnsMinus1 >= s.PicWidthInCtbs || p.NumTileRowsMinus1 >= s.PicHeightInCtbs) {
		return false
	}
	if p.TilesEnabled && !p.UniformSpacing {
		for _, w := range p.TileColumns(s) {
			if w <= 0 {
				return false
			}
		}
		for _, h := range p.TileRows(s) {
			if h <= 0 {
				return false
			}
		}
	}
	return p.DiffCuQPDeltaDepth <= s.Log2DiffMaxMinCbSize
}
