//go:build linux && (amd64 || arm64)

package host

import (
	"errors"
	"unsafe"

	"github.com/samyfodil/avrid/av1"
	"github.com/samyfodil/avrid/h264"
	"github.com/samyfodil/avrid/media"
	"github.com/samyfodil/avrid/video"
)

// libva's AV1 profile (va.h); its 10-bit format and fourcc are HEVC's.
const vaProfileAV1Profile0 = 32

// The structs of va_dec_av1.h, field for field.
type vaSegmentationAV1 struct {
	fields      uint32
	featureData [8][8]int16
	featureMask [8]uint8
	_           [4]uint32
}

type vaFilmGrainAV1 struct {
	fields         uint32
	grainSeed      uint16
	numYPoints     uint8
	pointYValue    [14]uint8
	pointYScaling  [14]uint8
	numCbPoints    uint8
	pointCbValue   [10]uint8
	pointCbScaling [10]uint8
	numCrPoints    uint8
	pointCrValue   [10]uint8
	pointCrScaling [10]uint8
	arCoeffsY      [24]int8
	arCoeffsCb     [25]int8
	arCoeffsCr     [25]int8
	cbMult         uint8
	cbLumaMult     uint8
	cbOffset       uint16
	crMult         uint8
	crLumaMult     uint8
	crOffset       uint16
	_              [4]uint32
}

type vaWarpedMotionAV1 struct {
	wmtype  int32
	wmmat   [8]int32
	invalid uint8
	_       [4]uint32
}

type vaPicParamAV1 struct {
	profile             uint8
	orderHintBitsMinus1 uint8
	bitDepthIdx         uint8
	matrixCoefficients  uint8
	seqFields           uint32
	currentFrame        uint32
	currentDisplay      uint32
	anchorFramesNum     uint8
	anchorFramesList    uintptr
	frameWidthMinus1    uint16
	frameHeightMinus1   uint16
	outputWidthTiles    uint16
	outputHeightTiles   uint16
	refFrameMap         [8]uint32
	refFrameIdx         [7]uint8
	primaryRefFrame     uint8
	orderHint           uint8
	seg                 vaSegmentationAV1
	grain               vaFilmGrainAV1
	tileCols            uint8
	tileRows            uint8
	widthInSbsMinus1    [63]uint16
	heightInSbsMinus1   [63]uint16
	tileCountMinus1     uint16
	contextUpdateTileID uint16
	picFields           uint32
	superresDenom       uint8
	interpFilter        uint8
	filterLevel         [2]uint8
	filterLevelU        uint8
	filterLevelV        uint8
	loopFilterFields    uint8
	refDeltas           [8]int8
	modeDeltas          [2]int8
	baseQIndex          uint8
	yDcDeltaQ           int8
	uDcDeltaQ           int8
	uAcDeltaQ           int8
	vDcDeltaQ           int8
	vAcDeltaQ           int8
	qmatrixFields       uint16
	modeControlFields   uint32
	cdefDampingMinus3   uint8
	cdefBits            uint8
	cdefYStrengths      [8]uint8
	cdefUVStrengths     [8]uint8
	lrFields            uint16
	wm                  [7]vaWarpedMotionAV1
	_                   [8]uint32
}

type vaSliceParamAV1 struct {
	dataSize       uint32
	dataOffset     uint32
	dataFlag       uint32
	tileRow        uint16
	tileColumn     uint16
	tgStart        uint16
	tgEnd          uint16
	anchorFrameIdx uint8
	tileIdxInList  uint16
	_              [4]uint32
}

var (
	_ [156]byte  = [unsafe.Sizeof(vaSegmentationAV1{})]byte{}
	_ [176]byte  = [unsafe.Sizeof(vaFilmGrainAV1{})]byte{}
	_ [56]byte   = [unsafe.Sizeof(vaWarpedMotionAV1{})]byte{}
	_ [1160]byte = [unsafe.Sizeof(vaPicParamAV1{})]byte{}
	_ [40]byte   = [unsafe.Sizeof(vaSliceParamAV1{})]byte{}
	_ [84]byte   = [unsafe.Offsetof(vaPicParamAV1{}.seg)]byte{}
	_ [676]byte  = [unsafe.Offsetof(vaPicParamAV1{}.picFields)]byte{}
	_ [732]byte  = [unsafe.Offsetof(vaPicParamAV1{}.wm)]byte{}
)

// vaAV1Decodes reports whether the display decodes AV1 of profile, as
// Chrome's VA-API supported profiles have AV1 Main where the driver has
// VAProfileAV1Profile0.
func vaAV1Decodes(profile int) bool {
	return profile <= 0 && va.profiles[vaProfileAV1Profile0]
}

// vaAV1 is a video.HWDecoder of AV1 on the VA-API display, as Chrome's
// AV1Decoder drives AV1VaapiVideoDecoderDelegate: an av1.Parser reads the
// frames, whose parameters it hands the driver, and it shows the frames
// they show, with film grain the driver applies to a surface of its own.
type vaAV1 struct {
	p           av1.Parser
	config, ctx uint32
	depth       int
	w, h        int // the context's size, the sequence's largest frame
	free        []uint32
	slots       [8]*vaAV1Pic
	held        []*vaAV1Pic // shown by the last Decode
	pics        []video.HWPicture
	images      []vaImage
	bufs        []uint32
	data        []byte
	tag         int
	colour      h264.Colour
	pp          vaPicParamAV1
	sp          []vaSliceParamAV1
}

// vaAV1Pic is a decoded frame: its reconstruction, which later frames
// refer to, and, with film grain, the surface shown.
type vaAV1Pic struct {
	recon, display uint32
	refs           int
	w, h           int
}

func newVAAV1(t *media.Track) (video.HWDecoder, error) {
	if len(t.Private) > 1 && !vaAV1Decodes(int(t.Private[1]>>5)) || !vaAV1Decodes(0) {
		return nil, errHWVideo
	}
	if t.Width > int(va.maxW) || t.Height > int(va.maxH) {
		return nil, errHWVideo
	}
	d := &vaAV1{config: vaInvalidID, ctx: vaInvalidID}
	// An av1C's configOBUs, a sequence header, configure the parser
	// before the first frame, as AV1Decoder takes the config's.
	if len(t.Private) > 4 {
		d.p.Parse(t.Private[4:], func(*av1.Frame) error { return errHWVideo })
	}
	return d, nil
}

func (d *vaAV1) Decode(data []byte, tag int, pts media.Time) error {
	d.release()
	d.data, d.tag = data, tag
	err := d.p.Parse(data, d.frame)
	if errors.Is(err, av1.ErrNoSequence) {
		// AV1Decoder skips the frames before a sequence header.
		return nil
	}
	return err
}

func (d *vaAV1) Flush() error {
	d.release()
	return nil
}

func (d *vaAV1) Pictures() int                 { return len(d.pics) }
func (d *vaAV1) Picture(i int) video.HWPicture { return d.pics[i] }

func (d *vaAV1) Reset() {
	d.release()
	d.dropRefs()
	d.p.Reset()
}

func (d *vaAV1) Close() {
	d.Reset()
	va.mu.Lock()
	defer va.mu.Unlock()
	d.dropBuffers()
	d.closeContext()
}

// frame decodes or shows a frame the parser completed, as
// AV1Decoder::DecodeInternal does.
func (d *vaAV1) frame(f *av1.Frame) error {
	h := f.Header
	if f.NewSequence {
		if err := d.sequence(h); err != nil {
			return err
		}
	}
	if f.ShowExisting {
		pic := d.slots[f.Slot]
		if pic == nil {
			return errHWVideo
		}
		if err := d.show(pic); err != nil {
			return err
		}
		if h.FrameType == av1.KeyFrame {
			for i := range d.slots {
				d.setSlot(i, pic)
			}
		}
		return nil
	}
	if h.UseSuperres || h.FrameWidth > d.w || h.FrameHeight > d.h {
		return errHWVideo
	}
	pic, err := d.newPic(h.FilmGrain.ApplyGrain)
	if err != nil {
		return err
	}
	pic.w, pic.h = h.FrameWidth, h.FrameHeight
	pic.refs++
	defer d.unref(pic)
	if err := d.submit(f, pic); err != nil {
		return err
	}
	for i := range d.slots {
		if h.RefreshFrameFlags>>i&1 != 0 {
			d.setSlot(i, pic)
		}
	}
	if h.ShowFrame {
		return d.show(pic)
	}
	return nil
}

// sequence sets the decoder up for a new sequence, refusing what
// AV1Decoder refuses: spatial layers, chroma other than 4:2:0 (the
// display decodes profile 0 alone), and depths past 10 bits.
func (d *vaAV1) sequence(h *av1.FrameHeader) error {
	s := &d.p.Seq
	c := &s.Color
	if s.OperatingPoints[0].IDC>>8&15 > 1 || c.Mono || c.SubX != 1 || c.SubY != 1 || s.Profile != 0 || c.BitDepth > 10 {
		return errHWVideo
	}
	if c.Matrix == 3 || c.Matrix > 14 {
		// FillAV1PictureParameter takes libgav1's matrices alone.
		return errHWVideo
	}
	d.colour = h264.Colour{Primaries: c.Primaries, Transfer: c.Transfer, Matrix: c.Matrix, FullRange: c.FullRange}
	d.dropRefs()
	va.mu.Lock()
	defer va.mu.Unlock()
	w, h2 := s.MaxFrameWidth, s.MaxFrameHeight
	if d.ctx != vaInvalidID && w == d.w && h2 == d.h && c.BitDepth == d.depth {
		return nil
	}
	if w > int(va.maxW) || h2 > int(va.maxH) {
		return errHWVideo
	}
	d.closeContext()
	rt := uint32(vaRTFormatYUV420)
	if c.BitDepth == 10 {
		rt = vaRTFormatYUV420_10
	}
	attr := vaConfigAttrib{typ: vaConfigAttribRTFormat}
	if va.getConfigAttribs(va.dpy, vaProfileAV1Profile0, vaEntrypointVLD, &attr, 1) != 0 || attr.value&rt == 0 {
		return errHWVideo
	}
	attr.value = rt
	if st := va.createConfig(va.dpy, vaProfileAV1Profile0, vaEntrypointVLD, &attr, 1, &d.config); st != 0 {
		d.config = vaInvalidID
		return vaErr("vaCreateConfig", st)
	}
	if st := va.createContext(va.dpy, d.config, int32(w), int32(h2), vaProgressive, nil, 0, &d.ctx); st != 0 {
		d.ctx = vaInvalidID
		return vaErr("vaCreateContext", st)
	}
	d.w, d.h, d.depth = w, h2, c.BitDepth
	return nil
}

func (d *vaAV1) closeContext() {
	if len(d.free) > 0 {
		va.destroySurfaces(va.dpy, &d.free[0], int32(len(d.free)))
		d.free = d.free[:0]
	}
	if d.ctx != vaInvalidID {
		va.destroyContext(va.dpy, d.ctx)
		d.ctx = vaInvalidID
	}
	if d.config != vaInvalidID {
		va.destroyConfig(va.dpy, d.config)
		d.config = vaInvalidID
	}
}

// surface is a free surface of the context's size.
func (d *vaAV1) surface() (uint32, error) {
	if n := len(d.free); n > 0 {
		id := d.free[n-1]
		d.free = d.free[:n-1]
		return id, nil
	}
	rt := uint32(vaRTFormatYUV420)
	if d.depth == 10 {
		rt = vaRTFormatYUV420_10
	}
	var id uint32
	if st := va.createSurfaces(va.dpy, rt, uint32(d.w), uint32(d.h), &id, 1, nil, 0); st != 0 {
		return 0, vaErr("vaCreateSurfaces", st)
	}
	return id, nil
}

// newPic is a frame's surfaces: a second one to show where the driver
// applies film grain, as CreateAV1Picture makes them.
func (d *vaAV1) newPic(grain bool) (*vaAV1Pic, error) {
	va.mu.Lock()
	defer va.mu.Unlock()
	if d.ctx == vaInvalidID {
		return nil, errHWVideo
	}
	disp, err := d.surface()
	if err != nil {
		return nil, err
	}
	pic := &vaAV1Pic{recon: disp, display: disp}
	if grain {
		if pic.recon, err = d.surface(); err != nil {
			d.free = append(d.free, disp)
			return nil, err
		}
	}
	return pic, nil
}

func (d *vaAV1) unref(p *vaAV1Pic) {
	p.refs--
	if p.refs > 0 {
		return
	}
	d.free = append(d.free, p.display)
	if p.recon != p.display {
		d.free = append(d.free, p.recon)
	}
}

func (d *vaAV1) setSlot(i int, p *vaAV1Pic) {
	p.refs++
	if old := d.slots[i]; old != nil {
		d.unref(old)
	}
	d.slots[i] = p
}

func (d *vaAV1) dropRefs() {
	for i, p := range d.slots {
		if p != nil {
			d.unref(p)
			d.slots[i] = nil
		}
	}
}

func (d *vaAV1) buffer(typ int32, p unsafe.Pointer, size int) error {
	var id uint32
	if st := va.createBuffer(va.dpy, d.ctx, typ, uint32(size), 1, p, &id); st != 0 {
		return vaErr("vaCreateBuffer", st)
	}
	d.bufs = append(d.bufs, id)
	return nil
}

func (d *vaAV1) dropBuffers() {
	for _, b := range d.bufs {
		va.destroyBuffer(va.dpy, b)
	}
	d.bufs = d.bufs[:0]
}

// submit decodes frame f into pic, its buffers given as SubmitDecode
// gives them.
func (d *vaAV1) submit(f *av1.Frame, pic *vaAV1Pic) error {
	if err := d.fill(f, pic); err != nil {
		return err
	}
	va.mu.Lock()
	defer va.mu.Unlock()
	defer d.dropBuffers()
	pp := &d.pp
	if err := d.buffer(vaPictureParameterBufferType, unsafe.Pointer(pp), int(unsafe.Sizeof(*pp))); err != nil {
		return err
	}
	if err := d.buffer(vaSliceDataBufferType, unsafe.Pointer(&d.data[0]), len(d.data)); err != nil {
		return err
	}
	for i := range d.sp {
		if err := d.buffer(vaSliceParameterBufferType, unsafe.Pointer(&d.sp[i]), int(unsafe.Sizeof(d.sp[i]))); err != nil {
			return err
		}
	}
	if st := va.beginPicture(va.dpy, d.ctx, pic.recon); st != 0 {
		return vaErr("vaBeginPicture", st)
	}
	st := va.renderPicture(va.dpy, d.ctx, &d.bufs[0], int32(len(d.bufs)))
	if st2 := va.endPicture(va.dpy, d.ctx); st == 0 {
		st = st2
	}
	if st != 0 {
		return vaErr("vaRenderPicture", st)
	}
	return nil
}

// fill fills the parameters of frame f, decoded into pic, as
// FillAV1PictureParameter and FillAV1SliceParameters fill them.
func (d *vaAV1) fill(f *av1.Frame, pic *vaAV1Pic) error {
	h := f.Header
	s := &d.p.Seq
	pp := &d.pp
	*pp = vaPicParamAV1{
		profile:            uint8(s.Profile),
		bitDepthIdx:        uint8((s.Color.BitDepth - 8) / 2),
		matrixCoefficients: uint8(s.Color.Matrix),
		currentFrame:       pic.recon,
		currentDisplay:     vaInvalidID,
		frameWidthMinus1:   uint16(h.FrameWidth - 1),
		frameHeightMinus1:  uint16(h.FrameHeight - 1),
		primaryRefFrame:    uint8(h.PrimaryRefFrame),
		orderHint:          uint8(h.OrderHint),
		superresDenom:      uint8(h.SuperresDenom),
		interpFilter:       uint8(h.InterpFilter),
		baseQIndex:         uint8(h.Quant.BaseQIdx),
		yDcDeltaQ:          int8(h.Quant.DeltaQYDc),
		uDcDeltaQ:          int8(h.Quant.DeltaQUDc),
		uAcDeltaQ:          int8(h.Quant.DeltaQUAc),
		vDcDeltaQ:          int8(h.Quant.DeltaQVDc),
		vAcDeltaQ:          int8(h.Quant.DeltaQVAc),
	}
	if s.EnableOrderHint {
		pp.orderHintBitsMinus1 = uint8(s.OrderHintBits - 1)
	}
	c := &s.Color
	pp.seqFields = bit(s.StillPicture) | bit(s.Use128)<<1 | bit(s.EnableFilterIntra)<<2 |
		bit(s.EnableIntraEdgeFilter)<<3 | bit(s.EnableInterintraCompound)<<4 |
		bit(s.EnableMaskedCompound)<<5 | bit(s.EnableDualFilter)<<6 | bit(s.EnableOrderHint)<<7 |
		bit(s.EnableJntComp)<<8 | bit(s.EnableCdef)<<9 | bit(c.Mono)<<10 | bit(c.FullRange)<<11 |
		uint32(c.SubX)<<12 | uint32(c.SubY)<<13 | bit(s.FilmGrainParamsPresent)<<15
	if h.FilmGrain.ApplyGrain {
		pp.currentDisplay = pic.display
	}
	for i, p := range d.slots {
		pp.refFrameMap[i] = vaInvalidID
		if p != nil {
			pp.refFrameMap[i] = p.recon
		}
	}
	if !h.FrameIsIntra() {
		for i, r := range h.RefFrameIdx {
			if d.slots[r] == nil {
				return errHWVideo
			}
			pp.refFrameIdx[i] = uint8(r)
		}
	}
	sg := &h.Seg
	pp.seg.fields = bit(sg.Enabled) | bit(sg.UpdateMap)<<1 | bit(sg.TemporalUpdate)<<2 | bit(sg.UpdateData)<<3
	for i := range 8 {
		for j := range 8 {
			pp.seg.featureData[i][j] = int16(sg.FeatureData[i][j])
			if sg.FeatureEnabled[i][j] {
				pp.seg.featureMask[i] |= 1 << j
			}
		}
	}
	fillGrainAV1(&pp.grain, &h.FilmGrain)
	t := &h.Tile
	pp.tileCols, pp.tileRows = uint8(t.Cols), uint8(t.Rows)
	if !t.Uniform {
		for i := range min(t.Cols, 63) {
			pp.widthInSbsMinus1[i] = uint16(t.ColStartSb[i+1] - t.ColStartSb[i] - 1)
		}
		for i := range min(t.Rows, 63) {
			pp.heightInSbsMinus1[i] = uint16(t.RowStartSb[i+1] - t.RowStartSb[i] - 1)
		}
	}
	pp.contextUpdateTileID = uint16(t.ContextUpdateTileID)
	pp.picFields = uint32(h.FrameType) | bit(h.ShowFrame)<<2 | bit(h.ShowableFrame)<<3 |
		bit(h.ErrorResilientMode)<<4 | bit(h.DisableCdfUpdate)<<5 | bit(h.AllowScreenContentTools)<<6 |
		bit(h.ForceIntegerMv)<<7 | bit(h.AllowIntrabc)<<8 | bit(h.UseSuperres)<<9 |
		bit(h.AllowHighPrecisionMv)<<10 | bit(h.IsMotionModeSwitchable)<<11 | bit(h.UseRefFrameMvs)<<12 |
		bit(h.DisableFrameEndUpdateCdf)<<13 | bit(t.Uniform)<<14 | bit(h.AllowWarpedMotion)<<15
	lf := &h.LoopFilter
	pp.filterLevel = [2]uint8{uint8(lf.Level[0]), uint8(lf.Level[1])}
	pp.filterLevelU, pp.filterLevelV = uint8(lf.Level[2]), uint8(lf.Level[3])
	if !h.CodedLossless && !h.AllowIntrabc {
		// libgav1 leaves the delta flags unset on frames without a loop
		// filter, where dav1d, whose values the parser keeps, sets them.
		pp.loopFilterFields = uint8(lf.Sharpness) | uint8(bit(lf.DeltaEnabled))<<3 | uint8(bit(lf.DeltaUpdate))<<4
	}
	for i := range pp.refDeltas {
		pp.refDeltas[i] = int8(lf.RefDeltas[i])
	}
	pp.modeDeltas = [2]int8{int8(lf.ModeDeltas[0]), int8(lf.ModeDeltas[1])}
	q := &h.Quant
	if q.UsingQmatrix {
		pp.qmatrixFields = 1 | uint16(q.QmY)<<1 | uint16(q.QmU)<<5 | uint16(q.QmV)<<9
	}
	pp.modeControlFields = bit(h.DeltaQPresent) | uint32(h.DeltaQRes)<<1 | bit(h.DeltaLfPresent)<<3 |
		uint32(h.DeltaLfRes)<<4 | bit(h.DeltaLfMulti)<<6 | uint32(h.TxMode)<<7 |
		bit(h.ReferenceSelect)<<9 | bit(h.ReducedTxSet)<<10 | bit(h.SkipModePresent)<<11
	cd := &h.Cdef
	pp.cdefDampingMinus3 = uint8(cd.Damping - 3)
	pp.cdefBits = uint8(cd.Bits)
	sec := func(v int) uint8 { return uint8(min(v, 3)) }
	for i := range 1 << cd.Bits {
		pp.cdefYStrengths[i] = uint8(cd.YPri[i])<<2 | sec(cd.YSec[i])
		pp.cdefUVStrengths[i] = uint8(cd.UVPri[i])<<2 | sec(cd.UVSec[i])
	}
	lr := &h.LR
	pp.lrFields = uint16(lr.Type[0]) | uint16(lr.Type[1])<<2 | uint16(lr.Type[2])<<4
	if lr.Type != [3]int{} {
		pp.lrFields |= uint16(lr.UnitShift)<<6 | uint16(lr.UVShift)<<8
	}
	for i := range pp.wm {
		g := &h.GM[av1.LastFrame+i]
		w := &pp.wm[i]
		w.wmtype = int32(g.Type)
		for j, v := range g.Params {
			w.wmmat[j] = v
		}
		if _, _, _, _, ok := av1.Shear(&g.Params); !ok {
			w.invalid = 1
		}
	}

	d.sp = d.sp[:0]
	for _, t := range f.Tiles {
		d.sp = append(d.sp, vaSliceParamAV1{dataSize: uint32(len(t.Data)), dataOffset: uint32(t.Off),
			tileRow: uint16(t.Row), tileColumn: uint16(t.Col)})
	}
	if len(d.sp) == 0 || len(d.data) == 0 {
		return errHWVideo
	}
	return nil
}

// fillGrainAV1 is FillFilmGrainInfo.
func fillGrainAV1(v *vaFilmGrainAV1, g *av1.FilmGrain) {
	if !g.ApplyGrain {
		return
	}
	v.fields = 1 | bit(g.ChromaScalingFromLuma)<<1 | uint32(g.ScalingShift-8)<<2 | uint32(g.ArCoeffLag)<<4 |
		uint32(g.ArCoeffShift-6)<<6 | uint32(g.GrainScaleShift)<<8 | bit(g.Overlap)<<10 | bit(g.ClipToRestrictedRange)<<11
	v.grainSeed = uint16(g.Seed)
	v.numYPoints = uint8(g.NumYPoints)
	copy(v.pointYValue[:g.NumYPoints], g.PointYValue[:])
	copy(v.pointYScaling[:g.NumYPoints], g.PointYScaling[:])
	v.numCbPoints = uint8(g.NumCbPoints)
	copy(v.pointCbValue[:g.NumCbPoints], g.PointCbValue[:])
	copy(v.pointCbScaling[:g.NumCbPoints], g.PointCbScaling[:])
	v.numCrPoints = uint8(g.NumCrPoints)
	copy(v.pointCrValue[:g.NumCrPoints], g.PointCrValue[:])
	copy(v.pointCrScaling[:g.NumCrPoints], g.PointCrScaling[:])
	posY := 2 * g.ArCoeffLag * (g.ArCoeffLag + 1)
	posUV := posY
	if g.NumYPoints > 0 {
		posUV++
		copy(v.arCoeffsY[:posY], g.ArCoeffsY[:])
	}
	if g.ChromaScalingFromLuma || g.NumCbPoints > 0 {
		copy(v.arCoeffsCb[:posUV], g.ArCoeffsCb[:])
	}
	if g.ChromaScalingFromLuma || g.NumCrPoints > 0 {
		copy(v.arCoeffsCr[:posUV], g.ArCoeffsCr[:])
	}
	if g.NumCbPoints > 0 {
		v.cbMult, v.cbLumaMult, v.cbOffset = uint8(g.CbMult), uint8(g.CbLumaMult), uint16(g.CbOffset)
	}
	if g.NumCrPoints > 0 {
		v.crMult, v.crLumaMult, v.crOffset = uint8(g.CrMult), uint8(g.CrLumaMult), uint16(g.CrOffset)
	}
}

// show reads pic's shown surface back, as VaapiVideoDecoder outputs a
// frame of AV1Picture's visible rectangle, the frame's size.
func (d *vaAV1) show(pic *vaAV1Pic) error {
	va.mu.Lock()
	defer va.mu.Unlock()
	if st := va.syncSurface(va.dpy, pic.display); st != 0 {
		return vaErr("vaSyncSurface", st)
	}
	var img vaImage
	if st := va.deriveImage(va.dpy, pic.display, &img); st != 0 {
		return vaErr("vaDeriveImage", st)
	}
	want := uint32(vaFourccNV12)
	if d.depth == 10 {
		want = vaFourccP010
	}
	if img.format.fourcc != want || img.numPlanes < 2 {
		va.destroyImage(va.dpy, img.id)
		return errHWVideo
	}
	var p unsafe.Pointer
	if st := va.mapBuffer(va.dpy, img.buf, &p); st != 0 {
		va.destroyImage(va.dpy, img.id)
		return vaErr("vaMapBuffer", st)
	}
	d.images = append(d.images, img)
	ps := 1
	if d.depth > 8 {
		ps = 2
	}
	data := unsafe.Slice((*byte)(p), img.dataSize)
	ys, cs := int(img.pitches[0]), int(img.pitches[1])
	yo, co := int(img.offsets[0]), int(img.offsets[1])
	w, h := pic.w, pic.h
	if yo+ys*(h-1)+w*ps > len(data) || co+cs*((h+1)/2-1)+(w+1)/2*2*ps > len(data) {
		return errHWVideo
	}
	pic.refs++
	d.held = append(d.held, pic)
	d.pics = append(d.pics, video.HWPicture{Y: data[yo:], U: data[co:], YStride: ys, CStride: cs, W: w, H: h,
		Chroma: 1, Depth: d.depth, MSB: d.depth > 8, Tag: d.tag, Colour: d.colour})
	return nil
}

// release unmaps the pictures the last Decode showed.
func (d *vaAV1) release() {
	va.mu.Lock()
	for _, img := range d.images {
		va.unmapBuffer(va.dpy, img.buf)
		va.destroyImage(va.dpy, img.id)
	}
	va.mu.Unlock()
	d.images = d.images[:0]
	for _, p := range d.held {
		d.unref(p)
	}
	d.held = d.held[:0]
	d.pics = d.pics[:0]
}
