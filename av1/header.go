package av1

// TileInfo is a frame's tile_info (5.9.15), the tile edges in
// superblocks.
type TileInfo struct {
	Uniform             bool
	Cols, Rows          int
	ColsLog2, RowsLog2  int
	ColStartSb          [maxTileCols + 1]int // ColStartSb[Cols] is the frame's width in superblocks
	RowStartSb          [maxTileRows + 1]int
	ContextUpdateTileID int
	SizeBytes           int // TileSizeBytes
}

// Quant is a frame's quantization_params (5.9.12).
type Quant struct {
	BaseQIdx                        int
	DeltaQYDc, DeltaQUDc, DeltaQUAc int
	DeltaQVDc, DeltaQVAc            int
	DiffUVDelta                     bool
	UsingQmatrix                    bool
	QmY, QmU, QmV                   int
}

// Segmentation is a frame's segmentation_params (5.9.14), with the
// feature data of the frame it loads them from where it keeps them.
// LastActiveSegID is dav1d's last_active_segid: -1 where new data
// enables no feature.
type Segmentation struct {
	Enabled, UpdateMap, TemporalUpdate, UpdateData bool
	FeatureEnabled                                 [maxSegments][segLvlMax]bool
	FeatureData                                    [maxSegments][segLvlMax]int
	PreSkip                                        bool
	LastActiveSegID                                int
}

// LoopFilter is a frame's loop_filter_params (5.9.11): Level is
// loop_filter_level[0..3], luma vertical and horizontal, then U and V.
type LoopFilter struct {
	Level        [4]int
	Sharpness    int
	DeltaEnabled bool
	DeltaUpdate  bool
	RefDeltas    [numRefFrames]int
	ModeDeltas   [2]int
}

// Cdef is a frame's cdef_params (5.9.19), the secondary strengths of 3
// read as 4.
type Cdef struct {
	Damping      int
	Bits         int
	YPri, YSec   [8]int
	UVPri, UVSec [8]int
}

// Restoration is a frame's lr_params (5.9.20): Type is
// FrameRestorationType, Size LoopRestorationSize, per plane.
type Restoration struct {
	Type         [3]int
	Size         [3]int
	UnitShift    int // lr_unit_shift
	UVShift      int // lr_uv_shift
	UsesLr       bool
	UsesChromaLr bool
}

// GlobalMotion is a reference's global motion (5.9.24).
type GlobalMotion struct {
	Type   int
	Params [6]int32
}

// FilmGrain is a frame's film_grain_params (5.9.30). ArCoeffs are the
// coefficients less 128; the multipliers and offsets are as coded.
type FilmGrain struct {
	ApplyGrain            bool
	Seed                  int
	UpdateGrain           bool
	NumYPoints            int
	PointYValue           [14]uint8
	PointYScaling         [14]uint8
	ChromaScalingFromLuma bool
	NumCbPoints           int
	PointCbValue          [10]uint8
	PointCbScaling        [10]uint8
	NumCrPoints           int
	PointCrValue          [10]uint8
	PointCrScaling        [10]uint8
	ScalingShift          int // grain_scaling_minus_8 + 8
	ArCoeffLag            int
	ArCoeffsY             [24]int8
	ArCoeffsCb            [25]int8
	ArCoeffsCr            [25]int8
	ArCoeffShift          int // ar_coeff_shift_minus_6 + 6
	GrainScaleShift       int
	CbMult, CbLumaMult    int
	CbOffset              int
	CrMult, CrLumaMult    int
	CrOffset              int
	Overlap               bool
	ClipToRestrictedRange bool
}

// FrameHeader is a frame's uncompressed_header (5.9) with the values the
// decoding process derives from it and from the reference frames.
type FrameHeader struct {
	TemporalID, SpatialID int

	ShowExistingFrame  bool
	FrameToShowMapIdx  int
	FrameType          int
	ShowFrame          bool
	ShowableFrame      bool
	ErrorResilientMode bool

	DisableCdfUpdate        bool
	AllowScreenContentTools bool
	ForceIntegerMv          bool
	CurrentFrameID          int
	FrameSizeOverride       bool
	OrderHint               int
	PrimaryRefFrame         int
	RefreshFrameFlags       int
	RefFrameIdx             [refsPerFrame]int

	FrameWidth, FrameHeight   int
	UpscaledWidth             int
	RenderWidth, RenderHeight int
	UseSuperres               bool
	SuperresDenom             int
	MiCols, MiRows            int

	AllowIntrabc             bool
	AllowHighPrecisionMv     bool
	InterpFilter             int
	IsMotionModeSwitchable   bool
	UseRefFrameMvs           bool
	DisableFrameEndUpdateCdf bool
	// OrderHints and RefFrameSignBias are indexed by reference frame,
	// LastFrame to AltrefFrame.
	OrderHints       [numRefFrames]int
	RefFrameSignBias [numRefFrames]bool

	Tile  TileInfo
	Quant Quant
	Seg   Segmentation

	DeltaQPresent  bool
	DeltaQRes      int // log2
	DeltaLfPresent bool
	DeltaLfRes     int
	DeltaLfMulti   bool

	CodedLossless bool
	AllLossless   bool
	Lossless      [maxSegments]bool
	SegQMLevel    [3][maxSegments]int

	LoopFilter LoopFilter
	Cdef       Cdef
	LR         Restoration

	TxMode            int
	ReferenceSelect   bool
	SkipModePresent   bool
	SkipModeFrame     [2]int
	AllowWarpedMotion bool
	ReducedTxSet      bool
	// GM is indexed by reference frame.
	GM        [numRefFrames]GlobalMotion
	FilmGrain FilmGrain
}

// FrameIsIntra is FrameIsIntra: a key or intra-only frame.
func (h *FrameHeader) FrameIsIntra() bool {
	return h.FrameType == KeyFrame || h.FrameType == IntraOnlyFrame
}

var defaultRefDeltas = [numRefFrames]int{1, 0, 0, 0, -1, 0, -1, -1}

var (
	segFeatureBits   = [segLvlMax]int{8, 6, 6, 6, 6, 3, 0, 0}
	segFeatureSigned = [segLvlMax]bool{true, true, true, true, true}
	segFeatureMax    = [segLvlMax]int{255, 63, 63, 63, 63, 7, 0, 0}
)

// relDist is get_relative_dist (7.12.4... 5.9.27's helper).
func relDist(s *SequenceHeader, a, b int) int {
	if !s.EnableOrderHint {
		return 0
	}
	d := a - b
	m := 1 << (s.OrderHintBits - 1)
	return d&(m-1) - d&m
}

// RelDist is get_relative_dist for the sequence's order hints.
func (s *SequenceHeader) RelDist(a, b int) int { return relDist(s, a, b) }

func tileLog2(blk, target int) int {
	k := 0
	for blk<<k < target {
		k++
	}
	return k
}

// parseFrameHeader reads an uncompressed header (5.9.2) as dav1d's
// parse_frame_hdr does, against the reference frames' headers in p.
func (p *Parser) parseFrameHeader(r *bitReader, h *FrameHeader) error {
	s := &p.Seq
	idLen := s.FrameIDLength
	if s.ReducedStillPictureHeader {
		h.FrameType = KeyFrame
		h.ShowFrame = true
	} else {
		h.ShowExistingFrame = r.flag()
		if h.ShowExistingFrame {
			h.FrameToShowMapIdx = r.fi(3)
			if s.DecoderModelInfo && !s.EqualPictureInterval {
				r.f(s.FramePresentationTimeLength)
			}
			if s.FrameIDNumbers {
				id := r.fi(idLen)
				if !p.refOK[h.FrameToShowMapIdx] || p.refs[h.FrameToShowMapIdx].CurrentFrameID != id {
					return ErrFormat
				}
			}
			return nil
		}
		h.FrameType = r.fi(2)
		h.ShowFrame = r.flag()
	}
	if h.ShowFrame {
		if s.DecoderModelInfo && !s.EqualPictureInterval {
			r.f(s.FramePresentationTimeLength)
		}
		h.ShowableFrame = h.FrameType != KeyFrame
	} else {
		h.ShowableFrame = r.flag()
	}
	h.ErrorResilientMode = h.FrameType == KeyFrame && h.ShowFrame || h.FrameType == SwitchFrame ||
		s.ReducedStillPictureHeader || r.flag()
	intra := h.FrameIsIntra()

	h.DisableCdfUpdate = r.flag()
	if s.SeqForceScreenContentTools == selectScreenContentTools {
		h.AllowScreenContentTools = r.flag()
	} else {
		h.AllowScreenContentTools = s.SeqForceScreenContentTools != 0
	}
	if h.AllowScreenContentTools {
		if s.SeqForceIntegerMv == selectIntegerMv {
			h.ForceIntegerMv = r.flag()
		} else {
			h.ForceIntegerMv = s.SeqForceIntegerMv != 0
		}
	}
	if intra {
		h.ForceIntegerMv = true
	}
	if s.FrameIDNumbers {
		h.CurrentFrameID = r.fi(idLen)
	}
	if h.FrameType == SwitchFrame {
		h.FrameSizeOverride = true
	} else if !s.ReducedStillPictureHeader {
		h.FrameSizeOverride = r.flag()
	}
	if s.EnableOrderHint {
		h.OrderHint = r.fi(s.OrderHintBits)
	}
	h.PrimaryRefFrame = primaryRefNone
	if !intra && !h.ErrorResilientMode {
		h.PrimaryRefFrame = r.fi(3)
	}
	if s.DecoderModelInfo && r.flag() {
		for i := range s.NumOperatingPoints {
			op := &s.OperatingPoints[i]
			if !op.DecoderParams {
				continue
			}
			inT := op.IDC>>h.TemporalID&1 != 0
			inS := op.IDC>>(h.SpatialID+8)&1 != 0
			if op.IDC == 0 || inT && inS {
				r.f(s.BufferRemovalTimeLength)
			}
		}
	}
	if h.FrameType == SwitchFrame || h.FrameType == KeyFrame && h.ShowFrame {
		h.RefreshFrameFlags = 0xff
	} else {
		h.RefreshFrameFlags = r.fi(8)
	}
	if (!intra || h.RefreshFrameFlags != 0xff) && h.ErrorResilientMode && s.EnableOrderHint {
		// ref_order_hint: dav1d reads them and keeps its references.
		for range numRefFrames {
			r.f(s.OrderHintBits)
		}
	}
	if intra {
		if err := p.frameSize(r, h, false); err != nil {
			return err
		}
		// The spec reads it where UpscaledWidth == FrameWidth; the dav1d
		// Chrome 143 bundles where the frame does not use superres.
		if h.AllowScreenContentTools && !h.UseSuperres {
			h.AllowIntrabc = r.flag()
		}
	} else {
		short := s.EnableOrderHint && r.flag()
		if short {
			last, gold := r.fi(3), r.fi(3)
			if err := p.setFrameRefs(h, last, gold); err != nil {
				return err
			}
		}
		for i := range refsPerFrame {
			if !short {
				h.RefFrameIdx[i] = r.fi(3)
			}
			if s.FrameIDNumbers {
				delta := r.fi(s.DeltaFrameIDLength) + 1
				want := (h.CurrentFrameID + 1<<idLen - delta) & (1<<idLen - 1)
				ref := h.RefFrameIdx[i]
				if !p.refOK[ref] || p.refs[ref].CurrentFrameID != want {
					return ErrFormat
				}
			}
		}
		if err := p.frameSize(r, h, h.FrameSizeOverride && !h.ErrorResilientMode); err != nil {
			return err
		}
		if !h.ForceIntegerMv {
			h.AllowHighPrecisionMv = r.flag()
		}
		if r.flag() {
			h.InterpFilter = FilterSwitchable
		} else {
			h.InterpFilter = r.fi(2)
		}
		h.IsMotionModeSwitchable = r.flag()
		if !h.ErrorResilientMode && s.EnableRefFrameMvs {
			h.UseRefFrameMvs = r.flag()
		}
		for i := range refsPerFrame {
			ref := h.RefFrameIdx[i]
			if !p.refOK[ref] {
				return ErrFormat
			}
			hint := p.refs[ref].OrderHint
			h.OrderHints[LastFrame+i] = hint
			h.RefFrameSignBias[LastFrame+i] = relDist(s, hint, h.OrderHint) > 0
		}
	}
	h.DisableFrameEndUpdateCdf = true
	if !s.ReducedStillPictureHeader && !h.DisableCdfUpdate {
		h.DisableFrameEndUpdateCdf = r.flag()
	}
	var prev *FrameHeader
	if h.PrimaryRefFrame != primaryRefNone {
		ref := h.RefFrameIdx[h.PrimaryRefFrame]
		if !p.refOK[ref] {
			return ErrFormat
		}
		prev = &p.refs[ref]
	}
	if err := p.tileInfo(r, h); err != nil {
		return err
	}
	p.quantParams(r, h)
	p.segParams(r, h, prev)
	if h.Quant.BaseQIdx > 0 {
		h.DeltaQPresent = r.flag()
		if h.DeltaQPresent {
			h.DeltaQRes = r.fi(2)
		}
	}
	if h.DeltaQPresent && !h.AllowIntrabc {
		h.DeltaLfPresent = r.flag()
		if h.DeltaLfPresent {
			h.DeltaLfRes = r.fi(2)
			h.DeltaLfMulti = r.flag()
		}
	}
	q := &h.Quant
	h.CodedLossless = true
	for seg := range maxSegments {
		qi := h.QIndex(seg)
		h.Lossless[seg] = qi == 0 && q.DeltaQYDc == 0 && q.DeltaQUAc == 0 && q.DeltaQUDc == 0 && q.DeltaQVAc == 0 && q.DeltaQVDc == 0
		if !h.Lossless[seg] {
			h.CodedLossless = false
		}
		if q.UsingQmatrix {
			if h.Lossless[seg] {
				h.SegQMLevel[0][seg], h.SegQMLevel[1][seg], h.SegQMLevel[2][seg] = 15, 15, 15
			} else {
				h.SegQMLevel[0][seg], h.SegQMLevel[1][seg], h.SegQMLevel[2][seg] = q.QmY, q.QmU, q.QmV
			}
		}
	}
	// As dav1d's lr_params condition has it: the spec's AllLossless, with
	// UseSuperres for FrameWidth != UpscaledWidth.
	h.AllLossless = h.CodedLossless && !h.UseSuperres
	p.loopFilterParams(r, h, prev)
	p.cdefParams(r, h)
	p.lrParams(r, h)
	if !h.CodedLossless {
		h.TxMode = TxModeLargest
		if r.flag() {
			h.TxMode = TxModeSelect
		}
	}
	if !intra {
		h.ReferenceSelect = r.flag()
	}
	p.skipModeParams(r, h)
	if !intra && !h.ErrorResilientMode && s.EnableWarpedMotion {
		h.AllowWarpedMotion = r.flag()
	}
	h.ReducedTxSet = r.flag()
	p.globalMotionParams(r, h, prev)
	if err := p.filmGrainParams(r, h); err != nil {
		return err
	}
	if r.over {
		return ErrFormat
	}
	return nil
}

// QIndex is get_qindex(1, seg) (7.12.2).
func (h *FrameHeader) QIndex(seg int) int {
	if h.Seg.Enabled && h.Seg.FeatureEnabled[seg][SegLvlAltQ] {
		return min(max(h.Quant.BaseQIdx+h.Seg.FeatureData[seg][SegLvlAltQ], 0), 255)
	}
	return h.Quant.BaseQIdx
}

// frameSize reads frame_size and render_size, or frame_size_with_refs
// where withRefs (5.9.5-5.9.7), as dav1d's read_frame_size does.
func (p *Parser) frameSize(r *bitReader, h *FrameHeader, withRefs bool) error {
	s := &p.Seq
	if withRefs {
		for i := range refsPerFrame {
			if !r.flag() {
				continue
			}
			ref := h.RefFrameIdx[i]
			if !p.refOK[ref] {
				return ErrFormat
			}
			rh := &p.refs[ref]
			h.UpscaledWidth, h.FrameHeight = rh.UpscaledWidth, rh.FrameHeight
			h.RenderWidth, h.RenderHeight = rh.RenderWidth, rh.RenderHeight
			p.superres(r, h)
			return nil
		}
	}
	if h.FrameSizeOverride {
		h.UpscaledWidth = r.fi(s.FrameWidthBits) + 1
		h.FrameHeight = r.fi(s.FrameHeightBits) + 1
	} else {
		h.UpscaledWidth, h.FrameHeight = s.MaxFrameWidth, s.MaxFrameHeight
	}
	p.superres(r, h)
	if r.flag() {
		h.RenderWidth = r.fi(16) + 1
		h.RenderHeight = r.fi(16) + 1
	} else {
		h.RenderWidth, h.RenderHeight = h.UpscaledWidth, h.FrameHeight
	}
	return nil
}

// superres reads superres_params and computes the image size (5.9.8,
// 7.? compute_image_size); the downscaled width is at least
// min(16, UpscaledWidth), as dav1d and libaom have it.
func (p *Parser) superres(r *bitReader, h *FrameHeader) {
	h.SuperresDenom = superresNum
	h.UseSuperres = p.Seq.EnableSuperres && r.flag()
	h.FrameWidth = h.UpscaledWidth
	if h.UseSuperres {
		d := r.fi(superresDenBits) + superresDenMin
		h.SuperresDenom = d
		h.FrameWidth = max((h.UpscaledWidth*superresNum+d/2)/d, min(16, h.UpscaledWidth))
	}
	h.MiCols = 2 * ((h.FrameWidth + 7) >> 3)
	h.MiRows = 2 * ((h.FrameHeight + 7) >> 3)
}

// setFrameRefs is set_frame_refs (7.8), the references of a frame that
// signals only its last and golden ones.
func (p *Parser) setFrameRefs(h *FrameHeader, last, gold int) error {
	s := &p.Seq
	var shifted [numRefFrames]int
	var used [numRefFrames]bool
	cur := 1 << (s.OrderHintBits - 1)
	for i := range numRefFrames {
		if !p.refOK[i] {
			return ErrFormat
		}
		shifted[i] = cur + relDist(s, p.refs[i].OrderHint, h.OrderHint)
	}
	for i := range h.RefFrameIdx {
		h.RefFrameIdx[i] = -1
	}
	h.RefFrameIdx[0] = last
	h.RefFrameIdx[GoldenFrame-LastFrame] = gold
	used[last], used[gold] = true, true
	find := func(backward, latest bool) int {
		ref, best := -1, 0
		for i, hint := range shifted {
			if used[i] || (hint >= cur) != backward {
				continue
			}
			if ref < 0 || latest && hint >= best || !latest && hint < best {
				ref, best = i, hint
			}
		}
		return ref
	}
	if ref := find(true, true); ref >= 0 {
		h.RefFrameIdx[AltrefFrame-LastFrame] = ref
		used[ref] = true
	}
	if ref := find(true, false); ref >= 0 {
		h.RefFrameIdx[BwdrefFrame-LastFrame] = ref
		used[ref] = true
	}
	if ref := find(true, false); ref >= 0 {
		h.RefFrameIdx[Altref2Frame-LastFrame] = ref
		used[ref] = true
	}
	for _, rf := range [...]int{Last2Frame, Last3Frame, BwdrefFrame, Altref2Frame, AltrefFrame} {
		if h.RefFrameIdx[rf-LastFrame] < 0 {
			if ref := find(false, true); ref >= 0 {
				h.RefFrameIdx[rf-LastFrame] = ref
				used[ref] = true
			}
		}
	}
	ref, earliest := -1, 0
	for i, hint := range shifted {
		if ref < 0 || hint < earliest {
			ref, earliest = i, hint
		}
	}
	for i := range h.RefFrameIdx {
		if h.RefFrameIdx[i] < 0 {
			h.RefFrameIdx[i] = ref
		}
	}
	return nil
}

func (p *Parser) tileInfo(r *bitReader, h *FrameHeader) error {
	t := &h.Tile
	sbShift := 4
	if p.Seq.Use128 {
		sbShift = 5
	}
	sbSize := sbShift + 2
	sbCols := (h.MiCols + 1<<sbShift - 1) >> sbShift
	sbRows := (h.MiRows + 1<<sbShift - 1) >> sbShift
	maxWidthSb := maxTileWidth >> sbSize
	maxAreaSb := maxTileArea >> (2 * sbSize)
	minLog2Cols := tileLog2(maxWidthSb, sbCols)
	maxLog2Cols := tileLog2(1, min(sbCols, maxTileCols))
	maxLog2Rows := tileLog2(1, min(sbRows, maxTileRows))
	minLog2Tiles := max(minLog2Cols, tileLog2(maxAreaSb, sbRows*sbCols))
	t.Uniform = r.flag()
	if t.Uniform {
		t.ColsLog2 = minLog2Cols
		for t.ColsLog2 < maxLog2Cols && r.flag() {
			t.ColsLog2++
		}
		w := (sbCols + 1<<t.ColsLog2 - 1) >> t.ColsLog2
		t.Cols = 0
		for sb := 0; sb < sbCols; sb += w {
			t.ColStartSb[t.Cols] = sb
			t.Cols++
		}
		t.RowsLog2 = max(minLog2Tiles-t.ColsLog2, 0)
		for t.RowsLog2 < maxLog2Rows && r.flag() {
			t.RowsLog2++
		}
		hh := (sbRows + 1<<t.RowsLog2 - 1) >> t.RowsLog2
		t.Rows = 0
		for sb := 0; sb < sbRows; sb += hh {
			t.RowStartSb[t.Rows] = sb
			t.Rows++
		}
	} else {
		widest := 0
		t.Cols = 0
		for sb := 0; sb < sbCols && t.Cols < maxTileCols; t.Cols++ {
			t.ColStartSb[t.Cols] = sb
			size := r.ns(min(sbCols-sb, maxWidthSb)) + 1
			widest = max(widest, size)
			sb += size
		}
		t.ColsLog2 = tileLog2(1, t.Cols)
		area := sbRows * sbCols
		if minLog2Tiles > 0 {
			area >>= minLog2Tiles + 1
		}
		maxHeightSb := max(area/widest, 1)
		t.Rows = 0
		for sb := 0; sb < sbRows && t.Rows < maxTileRows; t.Rows++ {
			t.RowStartSb[t.Rows] = sb
			sb += r.ns(min(sbRows-sb, maxHeightSb)) + 1
		}
		t.RowsLog2 = tileLog2(1, t.Rows)
	}
	t.ColStartSb[t.Cols] = sbCols
	t.RowStartSb[t.Rows] = sbRows
	t.ContextUpdateTileID, t.SizeBytes = 0, 0
	if t.ColsLog2 > 0 || t.RowsLog2 > 0 {
		t.ContextUpdateTileID = r.fi(t.ColsLog2 + t.RowsLog2)
		if t.ContextUpdateTileID >= t.Cols*t.Rows {
			return ErrFormat
		}
		t.SizeBytes = r.fi(2) + 1
	}
	return nil
}

func (p *Parser) quantParams(r *bitReader, h *FrameHeader) {
	q := &h.Quant
	c := &p.Seq.Color
	q.BaseQIdx = r.fi(8)
	delta := func() int {
		if r.flag() {
			return r.su(7)
		}
		return 0
	}
	q.DeltaQYDc = delta()
	if !c.Mono {
		if c.SeparateUVDeltaQ {
			q.DiffUVDelta = r.flag()
		}
		q.DeltaQUDc = delta()
		q.DeltaQUAc = delta()
		if q.DiffUVDelta {
			q.DeltaQVDc = delta()
			q.DeltaQVAc = delta()
		} else {
			q.DeltaQVDc, q.DeltaQVAc = q.DeltaQUDc, q.DeltaQUAc
		}
	}
	q.UsingQmatrix = r.flag()
	if q.UsingQmatrix {
		q.QmY = r.fi(4)
		q.QmU = r.fi(4)
		if c.SeparateUVDeltaQ {
			q.QmV = r.fi(4)
		} else {
			q.QmV = q.QmU
		}
	}
}

// segParams reads segmentation_params (5.9.14); data not updated is the
// primary reference frame's, as dav1d copies it.
func (p *Parser) segParams(r *bitReader, h *FrameHeader, prev *FrameHeader) {
	sg := &h.Seg
	sg.Enabled = r.flag()
	if !sg.Enabled {
		return
	}
	if prev == nil {
		sg.UpdateMap, sg.UpdateData = true, true
	} else {
		sg.UpdateMap = r.flag()
		if sg.UpdateMap {
			sg.TemporalUpdate = r.flag()
		}
		sg.UpdateData = r.flag()
	}
	if !sg.UpdateData {
		ps := &prev.Seg
		sg.FeatureEnabled, sg.FeatureData = ps.FeatureEnabled, ps.FeatureData
		sg.PreSkip, sg.LastActiveSegID = ps.PreSkip, ps.LastActiveSegID
		return
	}
	sg.LastActiveSegID = -1
	for i := range maxSegments {
		for j := range segLvlMax {
			if !r.flag() {
				continue
			}
			sg.FeatureEnabled[i][j] = true
			lim := segFeatureMax[j]
			v := 0
			if segFeatureSigned[j] {
				v = min(max(r.su(1+segFeatureBits[j]), -lim), lim)
			} else {
				v = min(r.fi(segFeatureBits[j]), lim)
			}
			sg.FeatureData[i][j] = v
			sg.LastActiveSegID = i
			if j >= SegLvlRefFrame {
				sg.PreSkip = true
			}
		}
	}
}

func (p *Parser) loopFilterParams(r *bitReader, h *FrameHeader, prev *FrameHeader) {
	lf := &h.LoopFilter
	if h.CodedLossless || h.AllowIntrabc {
		lf.DeltaEnabled, lf.DeltaUpdate = true, true
		lf.RefDeltas = defaultRefDeltas
		return
	}
	lf.Level[0] = r.fi(6)
	lf.Level[1] = r.fi(6)
	if !p.Seq.Color.Mono && (lf.Level[0] != 0 || lf.Level[1] != 0) {
		lf.Level[2] = r.fi(6)
		lf.Level[3] = r.fi(6)
	}
	lf.Sharpness = r.fi(3)
	if prev == nil {
		lf.RefDeltas = defaultRefDeltas
	} else {
		lf.RefDeltas, lf.ModeDeltas = prev.LoopFilter.RefDeltas, prev.LoopFilter.ModeDeltas
	}
	lf.DeltaEnabled = r.flag()
	if !lf.DeltaEnabled {
		return
	}
	lf.DeltaUpdate = r.flag()
	if !lf.DeltaUpdate {
		return
	}
	for i := range lf.RefDeltas {
		if r.flag() {
			lf.RefDeltas[i] = r.su(7)
		}
	}
	for i := range lf.ModeDeltas {
		if r.flag() {
			lf.ModeDeltas[i] = r.su(7)
		}
	}
}

func (p *Parser) cdefParams(r *bitReader, h *FrameHeader) {
	c := &h.Cdef
	c.Damping = 3
	if h.CodedLossless || h.AllowIntrabc || !p.Seq.EnableCdef {
		return
	}
	c.Damping = r.fi(2) + 3
	c.Bits = r.fi(2)
	sec := func() int {
		if v := r.fi(2); v != 3 {
			return v
		}
		return 4
	}
	for i := range 1 << c.Bits {
		c.YPri[i] = r.fi(4)
		c.YSec[i] = sec()
		if !p.Seq.Color.Mono {
			c.UVPri[i] = r.fi(4)
			c.UVSec[i] = sec()
		}
	}
}

var remapLrType = [4]int{RestoreNone, RestoreSwitchable, RestoreWiener, RestoreSgrproj}

func (p *Parser) lrParams(r *bitReader, h *FrameHeader) {
	lr := &h.LR
	s := &p.Seq
	if h.AllLossless || h.AllowIntrabc || !s.EnableRestoration {
		return
	}
	planes := 3
	if s.Color.Mono {
		planes = 1
	}
	for i := range planes {
		lr.Type[i] = remapLrType[r.fi(2)]
		if lr.Type[i] != RestoreNone {
			lr.UsesLr = true
			if i > 0 {
				lr.UsesChromaLr = true
			}
		}
	}
	if !lr.UsesLr {
		return
	}
	if s.Use128 {
		lr.UnitShift = r.fi(1) + 1
	} else {
		lr.UnitShift = r.fi(1)
		if lr.UnitShift != 0 {
			lr.UnitShift += r.fi(1)
		}
	}
	lr.Size[0] = 256 >> (2 - lr.UnitShift)
	if s.Color.SubX != 0 && s.Color.SubY != 0 && lr.UsesChromaLr {
		lr.UVShift = r.fi(1)
	}
	lr.Size[1] = lr.Size[0] >> lr.UVShift
	lr.Size[2] = lr.Size[1]
}

func (p *Parser) skipModeParams(r *bitReader, h *FrameHeader) {
	s := &p.Seq
	if h.FrameIsIntra() || !h.ReferenceSelect || !s.EnableOrderHint {
		return
	}
	fwd, bwd := -1, -1
	var fwdHint, bwdHint int
	for i := range refsPerFrame {
		hint := p.refs[h.RefFrameIdx[i]].OrderHint
		if d := relDist(s, hint, h.OrderHint); d < 0 {
			if fwd < 0 || relDist(s, hint, fwdHint) > 0 {
				fwd, fwdHint = i, hint
			}
		} else if d > 0 {
			if bwd < 0 || relDist(s, hint, bwdHint) < 0 {
				bwd, bwdHint = i, hint
			}
		}
	}
	if fwd < 0 {
		return
	}
	second := bwd
	if bwd < 0 {
		var secondHint int
		for i := range refsPerFrame {
			hint := p.refs[h.RefFrameIdx[i]].OrderHint
			if relDist(s, hint, fwdHint) < 0 && (second < 0 || relDist(s, hint, secondHint) > 0) {
				second, secondHint = i, hint
			}
		}
		if second < 0 {
			return
		}
	}
	h.SkipModeFrame = [2]int{LastFrame + min(fwd, second), LastFrame + max(fwd, second)}
	h.SkipModePresent = r.flag()
}

func defaultGM() GlobalMotion {
	return GlobalMotion{Params: [6]int32{0, 0, 1 << WarpedModelPrecBits, 0, 0, 1 << WarpedModelPrecBits}}
}

// globalMotionParams reads global_motion_params (5.9.24) against the
// primary reference frame's parameters, as dav1d does.
func (p *Parser) globalMotionParams(r *bitReader, h *FrameHeader, prev *FrameHeader) {
	for i := range h.GM {
		h.GM[i] = defaultGM()
	}
	if h.FrameIsIntra() {
		return
	}
	for ref := LastFrame; ref <= AltrefFrame; ref++ {
		g := &h.GM[ref]
		switch {
		case !r.flag():
			g.Type = Identity
			continue
		case r.flag():
			g.Type = RotZoom
		case r.flag():
			g.Type = Translation
		default:
			g.Type = Affine
		}
		pm := defaultGM().Params
		if prev != nil {
			pm = prev.GM[ref].Params
		}
		read := func(idx int) {
			absBits, precBits := 12, 15
			if idx < 2 {
				if g.Type == Translation {
					hp := 0
					if !h.AllowHighPrecisionMv {
						hp = 1
					}
					absBits, precBits = 9-hp, 3-hp
				} else {
					absBits, precBits = 12, 6
				}
			}
			precDiff := WarpedModelPrecBits - precBits
			round, sub := 0, 0
			if idx%3 == 2 {
				round, sub = 1<<WarpedModelPrecBits, 1<<precBits
			}
			ref := int(pm[idx])>>precDiff - sub
			g.Params[idx] = int32(r.subexp(ref, absBits)<<precDiff + round)
		}
		if g.Type >= RotZoom {
			read(2)
			read(3)
			if g.Type == Affine {
				read(4)
				read(5)
			} else {
				g.Params[4] = -g.Params[3]
				g.Params[5] = g.Params[2]
			}
		}
		read(0)
		read(1)
	}
}

// filmGrainParams reads film_grain_params (5.9.30), refusing what dav1d
// refuses.
func (p *Parser) filmGrainParams(r *bitReader, h *FrameHeader) error {
	s := &p.Seq
	fg := &h.FilmGrain
	if !s.FilmGrainParamsPresent || !h.ShowFrame && !h.ShowableFrame {
		return nil
	}
	fg.ApplyGrain = r.flag()
	if !fg.ApplyGrain {
		return nil
	}
	seed := r.fi(16)
	fg.UpdateGrain = h.FrameType != InterFrame || r.flag()
	if !fg.UpdateGrain {
		idx := r.fi(3)
		found := false
		for _, ref := range h.RefFrameIdx {
			found = found || ref == idx
		}
		if !found || !p.refOK[idx] {
			return ErrFormat
		}
		*fg = p.refs[idx].FilmGrain
		fg.ApplyGrain, fg.UpdateGrain, fg.Seed = true, false, seed
		return nil
	}
	fg.Seed = seed
	points := func(n int, v, sc []uint8) error {
		for i := range n {
			v[i] = uint8(r.f(8))
			if i > 0 && v[i-1] >= v[i] {
				return ErrFormat
			}
			sc[i] = uint8(r.f(8))
		}
		return nil
	}
	fg.NumYPoints = r.fi(4)
	if fg.NumYPoints > 14 {
		return ErrFormat
	}
	if err := points(fg.NumYPoints, fg.PointYValue[:], fg.PointYScaling[:]); err != nil {
		return err
	}
	c := &s.Color
	if !c.Mono {
		fg.ChromaScalingFromLuma = r.flag()
	}
	if !c.Mono && !fg.ChromaScalingFromLuma && !(c.SubX == 1 && c.SubY == 1 && fg.NumYPoints == 0) {
		fg.NumCbPoints = r.fi(4)
		if fg.NumCbPoints > 10 {
			return ErrFormat
		}
		if err := points(fg.NumCbPoints, fg.PointCbValue[:], fg.PointCbScaling[:]); err != nil {
			return err
		}
		fg.NumCrPoints = r.fi(4)
		if fg.NumCrPoints > 10 {
			return ErrFormat
		}
		if err := points(fg.NumCrPoints, fg.PointCrValue[:], fg.PointCrScaling[:]); err != nil {
			return err
		}
		if c.SubX == 1 && c.SubY == 1 && (fg.NumCbPoints == 0) != (fg.NumCrPoints == 0) {
			return ErrFormat
		}
	}
	fg.ScalingShift = r.fi(2) + 8
	fg.ArCoeffLag = r.fi(2)
	numPosLuma := 2 * fg.ArCoeffLag * (fg.ArCoeffLag + 1)
	numPosChroma := numPosLuma
	if fg.NumYPoints > 0 {
		numPosChroma++
		for i := range numPosLuma {
			fg.ArCoeffsY[i] = int8(r.fi(8) - 128)
		}
	}
	if fg.ChromaScalingFromLuma || fg.NumCbPoints > 0 {
		for i := range numPosChroma {
			fg.ArCoeffsCb[i] = int8(r.fi(8) - 128)
		}
	}
	if fg.ChromaScalingFromLuma || fg.NumCrPoints > 0 {
		for i := range numPosChroma {
			fg.ArCoeffsCr[i] = int8(r.fi(8) - 128)
		}
	}
	fg.ArCoeffShift = r.fi(2) + 6
	fg.GrainScaleShift = r.fi(2)
	if fg.NumCbPoints > 0 {
		fg.CbMult = r.fi(8)
		fg.CbLumaMult = r.fi(8)
		fg.CbOffset = r.fi(9)
	}
	if fg.NumCrPoints > 0 {
		fg.CrMult = r.fi(8)
		fg.CrLumaMult = r.fi(8)
		fg.CrOffset = r.fi(9)
	}
	fg.Overlap = r.flag()
	fg.ClipToRestrictedRange = r.flag()
	return nil
}
