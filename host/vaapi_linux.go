//go:build linux && (amd64 || arm64)

package host

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"unsafe"

	"github.com/samyfodil/avrid/h264"
	"github.com/samyfodil/avrid/media"
	"github.com/samyfodil/avrid/video"
	"github.com/samyfodil/jit/cfunc"
)

// libva's types and values (va.h).
const (
	vaProfileH264Main                = 6
	vaProfileH264High                = 7
	vaProfileH264ConstrainedBaseline = 13
	vaEntrypointVLD                  = 1
	vaConfigAttribRTFormat           = 0
	vaRTFormatYUV420                 = 1
	vaProgressive                    = 1
	vaPictureParameterBufferType     = 0
	vaIQMatrixBufferType             = 1
	vaSliceParameterBufferType       = 4
	vaSliceDataBufferType            = 5
	vaSurfaceAttribMaxWidth          = 3
	vaSurfaceAttribMaxHeight         = 5
	vaFourccNV12                     = 0x3231564e
	vaInvalidID                      = 0xffffffff
	vaPictureH264Invalid             = 0x01
	vaPictureH264TopField            = 0x02
	vaPictureH264BottomField         = 0x04
	vaPictureH264ShortTermReference  = 0x08
	vaPictureH264LongTermReference   = 0x10
)

type vaPictureH264 struct {
	pictureID         uint32
	frameIdx          uint32
	flags             uint32
	topPOC, bottomPOC int32
	_                 [4]uint32
}

type vaPicParamH264 struct {
	curr                                     vaPictureH264
	refs                                     [16]vaPictureH264
	widthMbsMinus1, heightMbsMinus1          uint16
	bitDepthLumaMinus8, bitDepthChromaMinus8 uint8
	numRefFrames                             uint8
	seqFields                                uint32
	numSliceGroupsMinus1, sliceGroupMapType  uint8
	sliceGroupChangeRateMinus1               uint16
	picInitQPMinus26, picInitQSMinus26       int8
	chromaQPIndexOffset, secondChromaOffset  int8
	picFields                                uint32
	frameNum                                 uint16
	_                                        [8]uint32
}

type vaIQMatrixH264 struct {
	scaling4x4 [6][16]uint8
	scaling8x8 [2][64]uint8
	_          [4]uint32
}

type vaSliceParamH264 struct {
	dataSize, dataOffset, dataFlag       uint32
	dataBitOffset, firstMb               uint16
	sliceType, directSpatial             uint8
	numRefIdxL0Minus1, numRefIdxL1Minus1 uint8
	cabacInitIdc                         uint8
	sliceQPDelta                         int8
	disableDeblock                       uint8
	alphaDiv2, betaDiv2                  int8
	refPicList                           [2][32]vaPictureH264
	lumaLog2Denom, chromaLog2Denom       uint8
	lumaWeightL0Flag                     uint8
	lumaWeightL0, lumaOffsetL0           [32]int16
	chromaWeightL0Flag                   uint8
	chromaWeightL0, chromaOffsetL0       [32][2]int16
	lumaWeightL1Flag                     uint8
	lumaWeightL1, lumaOffsetL1           [32]int16
	chromaWeightL1Flag                   uint8
	chromaWeightL1, chromaOffsetL1       [32][2]int16
	_                                    [4]uint32
}

type vaImageFormat struct {
	fourcc, byteOrder, bitsPerPixel, depth uint32
	red, green, blue, alpha                uint32
	_                                      [4]uint32
}

type vaImage struct {
	id                  uint32
	format              vaImageFormat
	buf                 uint32
	width, height       uint16
	dataSize, numPlanes uint32
	pitches, offsets    [3]uint32
	numPalette          int32
	entryBytes          int32
	order               [4]int8
	_                   [4]uint32
}

type vaConfigAttrib struct{ typ, value uint32 }

type vaSurfaceAttrib struct {
	typ, flags uint32
	valueType  uint32
	_          uint32
	value      uint64
}

// The sizes of the structs in va.h, which the ones above must have.
var (
	_ [672]byte  = [unsafe.Sizeof(vaPicParamH264{})]byte{}
	_ [240]byte  = [unsafe.Sizeof(vaIQMatrixH264{})]byte{}
	_ [3128]byte = [unsafe.Sizeof(vaSliceParamH264{})]byte{}
	_ [120]byte  = [unsafe.Sizeof(vaImage{})]byte{}
	_ [24]byte   = [unsafe.Sizeof(vaSurfaceAttrib{})]byte{}
)

// va is the VA-API display avrid decodes on: the first render node whose
// driver libva initializes, as Chrome's VADisplayStateSingleton picks one,
// skipping NVIDIA's, which Chrome leaves alone without kVaapiOnNvidiaGPUs.
// mu serializes the calls on it, as Chrome's VaapiWrapper does with its
// va_lock.
var va struct {
	once     sync.Once
	mu       sync.Mutex
	dpy      uintptr
	profiles map[int32]bool
	maxW     uint32
	maxH     uint32

	initialize       func(dpy uintptr, major, minor *int32) int32
	setInfoCallback  func(dpy, cb, ctx uintptr) uintptr
	setErrorCallback func(dpy, cb, ctx uintptr) uintptr
	terminate        func(dpy uintptr) int32
	maxNumProfiles   func(dpy uintptr) int32
	queryProfiles    func(dpy uintptr, list *int32, n *int32) int32
	getConfigAttribs func(dpy uintptr, profile, entry int32, attribs *vaConfigAttrib, n int32) int32
	createConfig     func(dpy uintptr, profile, entry int32, attribs *vaConfigAttrib, n int32, id *uint32) int32
	destroyConfig    func(dpy uintptr, id uint32) int32
	querySurfAttribs func(dpy uintptr, config uint32, attribs *vaSurfaceAttrib, n *uint32) int32
	createSurfaces   func(dpy uintptr, format, w, h uint32, ids *uint32, n uint32, attribs unsafe.Pointer, nattribs uint32) int32
	destroySurfaces  func(dpy uintptr, ids *uint32, n int32) int32
	createContext    func(dpy uintptr, config uint32, w, h, flag int32, targets *uint32, n int32, id *uint32) int32
	destroyContext   func(dpy uintptr, id uint32) int32
	createBuffer     func(dpy uintptr, ctx uint32, typ int32, size, n uint32, data unsafe.Pointer, id *uint32) int32
	destroyBuffer    func(dpy uintptr, id uint32) int32
	beginPicture     func(dpy uintptr, ctx, surface uint32) int32
	renderPicture    func(dpy uintptr, ctx uint32, bufs *uint32, n int32) int32
	endPicture       func(dpy uintptr, ctx uint32) int32
	syncSurface      func(dpy uintptr, surface uint32) int32
	deriveImage      func(dpy uintptr, surface uint32, img *vaImage) int32
	destroyImage     func(dpy uintptr, id uint32) int32
	mapBuffer        func(dpy uintptr, id uint32, p *unsafe.Pointer) int32
	unmapBuffer      func(dpy uintptr, id uint32) int32
}

func loadVA() bool {
	va.once.Do(func() {
		lib, err := cfunc.Open("libva.so.2")
		if err != nil {
			return
		}
		drm, err := cfunc.Open("libva-drm.so.2")
		if err != nil {
			return
		}
		var getDisplay func(fd int32) uintptr
		if bindC(func() {
			getDisplay = cfunc.Fn1[uintptr, int32](drm, "vaGetDisplayDRM")
			va.initialize = cfunc.Fn3[int32, uintptr, *int32, *int32](lib, "vaInitialize")
			va.setInfoCallback = cfunc.Fn3[uintptr, uintptr, uintptr, uintptr](lib, "vaSetInfoCallback")
			va.setErrorCallback = cfunc.Fn3[uintptr, uintptr, uintptr, uintptr](lib, "vaSetErrorCallback")
			va.terminate = cfunc.Fn1[int32, uintptr](lib, "vaTerminate")
			va.maxNumProfiles = cfunc.Fn1[int32, uintptr](lib, "vaMaxNumProfiles")
			va.queryProfiles = cfunc.Fn3[int32, uintptr, *int32, *int32](lib, "vaQueryConfigProfiles")
			va.getConfigAttribs = cfunc.Fn5[int32, uintptr, int32, int32, *vaConfigAttrib, int32](lib, "vaGetConfigAttributes")
			va.createConfig = cfunc.Fn6[int32, uintptr, int32, int32, *vaConfigAttrib, int32, *uint32](lib, "vaCreateConfig")
			va.destroyConfig = cfunc.Fn2[int32, uintptr, uint32](lib, "vaDestroyConfig")
			va.querySurfAttribs = cfunc.Fn4[int32, uintptr, uint32, *vaSurfaceAttrib, *uint32](lib, "vaQuerySurfaceAttributes")
			va.createSurfaces = cfunc.Fn8[int32, uintptr, uint32, uint32, uint32, *uint32, uint32, unsafe.Pointer, uint32](lib, "vaCreateSurfaces")
			va.destroySurfaces = cfunc.Fn3[int32, uintptr, *uint32, int32](lib, "vaDestroySurfaces")
			va.createContext = cfunc.Fn8[int32, uintptr, uint32, int32, int32, int32, *uint32, int32, *uint32](lib, "vaCreateContext")
			va.destroyContext = cfunc.Fn2[int32, uintptr, uint32](lib, "vaDestroyContext")
			va.createBuffer = cfunc.Fn7[int32, uintptr, uint32, int32, uint32, uint32, unsafe.Pointer, *uint32](lib, "vaCreateBuffer")
			va.destroyBuffer = cfunc.Fn2[int32, uintptr, uint32](lib, "vaDestroyBuffer")
			va.beginPicture = cfunc.Fn3[int32, uintptr, uint32, uint32](lib, "vaBeginPicture")
			va.renderPicture = cfunc.Fn4[int32, uintptr, uint32, *uint32, int32](lib, "vaRenderPicture")
			va.endPicture = cfunc.Fn2[int32, uintptr, uint32](lib, "vaEndPicture")
			va.syncSurface = cfunc.Fn2[int32, uintptr, uint32](lib, "vaSyncSurface")
			va.deriveImage = cfunc.Fn3[int32, uintptr, uint32, *vaImage](lib, "vaDeriveImage")
			va.destroyImage = cfunc.Fn2[int32, uintptr, uint32](lib, "vaDestroyImage")
			va.mapBuffer = cfunc.Fn3[int32, uintptr, uint32, *unsafe.Pointer](lib, "vaMapBuffer")
			va.unmapBuffer = cfunc.Fn2[int32, uintptr, uint32](lib, "vaUnmapBuffer")
		}) != nil {
			return
		}
		nodes, _ := filepath.Glob("/dev/dri/renderD*")
		for _, n := range nodes {
			if drv, err := os.Readlink("/sys/class/drm/" + filepath.Base(n) + "/device/driver"); err == nil && filepath.Base(drv) == "nvidia" {
				continue
			}
			fd, err := syscall.Open(n, syscall.O_RDWR|syscall.O_CLOEXEC, 0)
			if err != nil {
				continue
			}
			dpy := getDisplay(int32(fd))
			if dpy == 0 {
				syscall.Close(fd)
				continue
			}
			va.setInfoCallback(dpy, 0, 0)
			va.setErrorCallback(dpy, 0, 0)
			var major, minor int32
			if va.initialize(dpy, &major, &minor) != 0 {
				va.terminate(dpy)
				syscall.Close(fd)
				continue
			}
			va.dpy = dpy
			va.profiles = queryVAProfiles(dpy)
			return
		}
	})
	return va.dpy != 0
}

// queryVAProfiles is the profiles the driver decodes 4:2:0 in, as
// VaapiWrapper::GetSupportedDecodeProfiles asks for them, with the size of
// the largest picture of H.264 High.
func queryVAProfiles(dpy uintptr) map[int32]bool {
	list := make([]int32, max(va.maxNumProfiles(dpy), 1))
	n := int32(len(list))
	if va.queryProfiles(dpy, &list[0], &n) != 0 {
		return nil
	}
	m := map[int32]bool{}
	for _, p := range list[:n] {
		a := vaConfigAttrib{typ: vaConfigAttribRTFormat}
		if va.getConfigAttribs(dpy, p, vaEntrypointVLD, &a, 1) == 0 && a.value&(vaRTFormatYUV420|vaRTFormatYUV420_10) != 0 {
			m[p] = true
		}
	}
	va.maxW, va.maxH = 4096, 4096
	var cfg uint32
	a := vaConfigAttrib{typ: vaConfigAttribRTFormat, value: vaRTFormatYUV420}
	if m[vaProfileH264High] && va.createConfig(dpy, vaProfileH264High, vaEntrypointVLD, &a, 1, &cfg) == 0 {
		var count uint32
		if va.querySurfAttribs(dpy, cfg, nil, &count) == 0 && count > 0 {
			attrs := make([]vaSurfaceAttrib, count)
			if va.querySurfAttribs(dpy, cfg, &attrs[0], &count) == 0 {
				for _, at := range attrs[:count] {
					switch at.typ {
					case vaSurfaceAttribMaxWidth:
						va.maxW = uint32(at.value)
					case vaSurfaceAttribMaxHeight:
						va.maxH = uint32(at.value)
					}
				}
			}
		}
		va.destroyConfig(dpy, cfg)
	}
	return m
}

type vaapi struct{}

func videoAccelerator() video.Accelerator {
	if !loadVA() {
		return nil
	}
	return vaapi{}
}

// vaH264Profile is the VAProfile Chrome decodes an H.264 profile_idc with
// (VaapiWrapper's ProfileToVAProfile), -1 for none.
func vaH264Profile(idc int) int32 {
	var p int32
	switch idc {
	case 66:
		p = vaProfileH264ConstrainedBaseline
	case 77:
		p = vaProfileH264Main
	case 100:
		p = vaProfileH264High
	default:
		return -1
	}
	if va.profiles[p] {
		return p
	}
	return -1
}

func (vaapi) Decodes(c media.Codec, profile int) bool {
	switch c {
	case media.H264:
		return vaH264Profile(profile) >= 0
	case media.HEVC:
		return vaHEVCProfile(profile) >= 0
	case media.VP9:
		return vaVP9Profile(profile) >= 0
	case media.AV1:
		return vaAV1Decodes(profile)
	}
	return false
}

func (vaapi) Decoder(t *media.Track) (video.HWDecoder, error) {
	switch t.Codec {
	case media.HEVC:
		d, err := newVAHEVC(t)
		if err != nil {
			return nil, err
		}
		return vaDecoder{d}, nil
	case media.VP9:
		d, err := newVAVP9(t)
		if err != nil {
			return nil, err
		}
		return vaDecoder{d}, nil
	case media.AV1:
		d, err := newVAAV1(t)
		if err != nil {
			return nil, err
		}
		return vaDecoder{d}, nil
	}
	if t.Codec != media.H264 {
		return nil, errHWVideo
	}
	if len(t.Private) > 1 && vaH264Profile(int(t.Private[1])) < 0 {
		return nil, errHWVideo
	}
	if t.Width > int(va.maxW) || t.Height > int(va.maxH) {
		return nil, errHWVideo
	}
	d, err := newH264HW(&vaAccel{ctx: vaInvalidID, config: vaInvalidID}, t.Private)
	if err != nil {
		return nil, err
	}
	return vaDecoder{d}, nil
}

// vaAccel decodes an h264.Decoder's pictures on the VA-API display, as
// FFmpeg's vaapi_h264 does: the buffers of a picture are made as it is
// parsed, and decoded at its end.
type vaAccel struct {
	config, ctx uint32
	profile     int32
	rt          uint32 // the surfaces' VA_RT_FORMAT
	w, h        int    // the context's coded size
	surf        [h264.MaxSlots]vaSurface
	cur         uint32
	bufs        []uint32
	images      []vaImage // mapped by read
	retired     []uint32  // surfaces of an older size, destroyed at release
	pp          vaPicParamH264
	iq          vaIQMatrixH264
	sp          vaSliceParamH264
}

type vaSurface struct {
	id   uint32
	w, h int
	rt   uint32
}

func vaErr(what string, st int32) error {
	return fmt.Errorf("host: VA-API %s: status %d", what, st)
}

func (a *vaAccel) buffer(typ int32, p unsafe.Pointer, size int) error {
	var id uint32
	if st := va.createBuffer(va.dpy, a.ctx, typ, uint32(size), 1, p, &id); st != 0 {
		return vaErr("vaCreateBuffer", st)
	}
	a.bufs = append(a.bufs, id)
	return nil
}

func (a *vaAccel) dropBuffers() {
	for _, b := range a.bufs {
		va.destroyBuffer(va.dpy, b)
	}
	a.bufs = a.bufs[:0]
}

// setup makes the config and context for pictures of p's profile and
// size, again where they change, as VaapiVideoDecoder does at a new
// configuration.
func (a *vaAccel) setup(p *h264.PictureParams) error {
	if p.ChromaFormat != 1 || p.BitDepthLuma != 8 {
		return errHWVideo
	}
	prof := vaH264Profile(p.Profile)
	if prof < 0 {
		return errHWVideo
	}
	return a.open(prof, vaRTFormatYUV420, p.WidthInMbs*16, p.HeightInMbs*16)
}

// open makes the config and context for pictures of VA profile prof,
// surface format rt and size w×h, unless they are the open ones.
func (a *vaAccel) open(prof int32, rt uint32, w, h int) error {
	if a.ctx != vaInvalidID && prof == a.profile && rt == a.rt && w == a.w && h == a.h {
		return nil
	}
	if w > int(va.maxW) || h > int(va.maxH) {
		return errHWVideo
	}
	a.closeContext()
	attr := vaConfigAttrib{typ: vaConfigAttribRTFormat, value: rt}
	if st := va.createConfig(va.dpy, prof, vaEntrypointVLD, &attr, 1, &a.config); st != 0 {
		a.config = vaInvalidID
		return vaErr("vaCreateConfig", st)
	}
	if st := va.createContext(va.dpy, a.config, int32(w), int32(h), vaProgressive, nil, 0, &a.ctx); st != 0 {
		a.ctx = vaInvalidID
		return vaErr("vaCreateContext", st)
	}
	a.profile, a.rt, a.w, a.h = prof, rt, w, h
	return nil
}

func (a *vaAccel) closeContext() {
	if a.ctx != vaInvalidID {
		va.destroyContext(va.dpy, a.ctx)
		a.ctx = vaInvalidID
	}
	if a.config != vaInvalidID {
		va.destroyConfig(va.dpy, a.config)
		a.config = vaInvalidID
	}
}

// surface is the surface of slot, made for the context's size.
func (a *vaAccel) surface(slot int) (uint32, error) {
	s := &a.surf[slot]
	if s.w == a.w && s.h == a.h && s.rt == a.rt && s.w > 0 {
		return s.id, nil
	}
	if s.w > 0 {
		a.retired = append(a.retired, s.id)
		*s = vaSurface{}
	}
	var id uint32
	if st := va.createSurfaces(va.dpy, a.rt, uint32(a.w), uint32(a.h), &id, 1, nil, 0); st != 0 {
		return 0, vaErr("vaCreateSurfaces", st)
	}
	*s = vaSurface{id: id, w: a.w, h: a.h, rt: a.rt}
	return id, nil
}

// vaPic is FFmpeg's fill_vaapi_pic.
func (a *vaAccel) vaPic(r *h264.PicRef) vaPictureH264 {
	if r.Slot < 0 || a.surf[r.Slot].w == 0 {
		return vaPictureH264{pictureID: vaInvalidID, flags: vaPictureH264Invalid}
	}
	v := vaPictureH264{pictureID: a.surf[r.Slot].id, frameIdx: uint32(r.FrameIdx), topPOC: r.TopPOC, bottomPOC: r.BottomPOC}
	switch {
	case r.Top:
		v.flags |= vaPictureH264TopField
	case r.Bottom:
		v.flags |= vaPictureH264BottomField
	}
	switch {
	case r.ShortTerm:
		v.flags |= vaPictureH264ShortTermReference
	case r.LongTerm:
		v.flags |= vaPictureH264LongTermReference
	}
	return v
}

func bit(b bool) uint32 {
	if b {
		return 1
	}
	return 0
}

// StartFrame fills VAPictureParameterBufferH264 and VAIQMatrixBufferH264
// as vaapi_h264_start_frame does.
func (a *vaAccel) StartFrame(p *h264.PictureParams) error {
	va.mu.Lock()
	defer va.mu.Unlock()
	a.dropBuffers()
	if err := a.setup(p); err != nil {
		return err
	}
	cur, err := a.surface(p.Cur.Slot)
	if err != nil {
		return err
	}
	a.cur = cur
	pp := &a.pp
	*pp = vaPicParamH264{
		curr:                 a.vaPic(&p.Cur),
		widthMbsMinus1:       uint16(p.WidthInMbs - 1),
		heightMbsMinus1:      uint16(p.HeightInMbs - 1),
		bitDepthLumaMinus8:   uint8(p.BitDepthLuma - 8),
		bitDepthChromaMinus8: uint8(p.BitDepthChroma - 8),
		numRefFrames:         uint8(p.NumRefFrames),
		picInitQPMinus26:     int8(p.PicInitQP - 26),
		picInitQSMinus26:     int8(p.PicInitQS - 26),
		chromaQPIndexOffset:  int8(p.ChromaQPIndexOffset[0]),
		secondChromaOffset:   int8(p.ChromaQPIndexOffset[1]),
		frameNum:             uint16(p.FrameNum),
	}
	for i := range pp.refs {
		pp.refs[i] = a.vaPic(&p.Refs[i])
	}
	pp.seqFields = uint32(p.ChromaFormat) | bit(p.GapsAllowed)<<3 | bit(p.FrameMbsOnly)<<4 |
		bit(p.MbAdaptiveFrameField)<<5 | bit(p.Direct8x8Inference)<<6 | bit(p.Level >= 31)<<7 |
		uint32(p.Log2MaxFrameNum-4)<<8 | uint32(p.PicOrderCntType)<<12 |
		uint32(max(p.Log2MaxPicOrderCntLsb-4, 0))<<14 | bit(p.DeltaPicOrderAlwaysZero)<<18
	pp.picFields = bit(p.EntropyCodingMode) | bit(p.WeightedPred)<<1 | uint32(p.WeightedBipredIdc)<<2 |
		bit(p.Transform8x8Mode)<<4 | bit(p.FieldPic)<<5 | bit(p.ConstrainedIntraPred)<<6 |
		bit(p.BottomFieldPicOrderInFrame)<<7 | bit(p.DeblockingFilterControl)<<8 |
		bit(p.RedundantPicCntPresent)<<9 | bit(p.Reference)<<10
	a.iq.scaling4x4 = p.Scaling4x4
	a.iq.scaling8x8 = [2][64]uint8{p.Scaling8x8[0], p.Scaling8x8[3]}
	if err := a.buffer(vaPictureParameterBufferType, unsafe.Pointer(pp), int(unsafe.Sizeof(*pp))); err != nil {
		return err
	}
	return a.buffer(vaIQMatrixBufferType, unsafe.Pointer(&a.iq), int(unsafe.Sizeof(a.iq)))
}

// Slice fills VASliceParameterBufferH264 as vaapi_h264_decode_slice does.
func (a *vaAccel) Slice(p *h264.PictureParams, s *h264.SliceParams) error {
	va.mu.Lock()
	defer va.mu.Unlock()
	if len(s.NAL) == 0 {
		return errHWVideo
	}
	sp := &a.sp
	*sp = vaSliceParamH264{
		dataSize:          uint32(len(s.NAL)),
		dataBitOffset:     uint16(s.DataBitOffset),
		firstMb:           uint16(s.FirstMbInSlice),
		sliceType:         uint8(s.SliceType),
		directSpatial:     uint8(bit(s.DirectSpatialMvPred)),
		numRefIdxL0Minus1: uint8(max(s.NumRefIdxActive[0]-1, 0)),
		numRefIdxL1Minus1: uint8(max(s.NumRefIdxActive[1]-1, 0)),
		cabacInitIdc:      uint8(s.CabacInitIdc),
		sliceQPDelta:      int8(s.SliceQPDelta),
		disableDeblock:    uint8(s.DisableDeblockingFilterIdc),
		alphaDiv2:         int8(s.SliceAlphaC0OffsetDiv2),
		betaDiv2:          int8(s.SliceBetaOffsetDiv2),
		lumaLog2Denom:     uint8(s.LumaLog2WeightDenom),
		chromaLog2Denom:   uint8(s.ChromaLog2WeightDenom),
		lumaWeightL0Flag:  uint8(bit(s.LumaWeightFlag[0])),
		lumaWeightL1Flag:  uint8(bit(s.LumaWeightFlag[1])),
		lumaWeightL0:      s.LumaWeight[0],
		lumaOffsetL0:      s.LumaOffset[0],
		lumaWeightL1:      s.LumaWeight[1],
		lumaOffsetL1:      s.LumaOffset[1],
		chromaWeightL0:    s.ChromaWeight[0],
		chromaOffsetL0:    s.ChromaOffset[0],
		chromaWeightL1:    s.ChromaWeight[1],
		chromaOffsetL1:    s.ChromaOffset[1],
	}
	sp.chromaWeightL0Flag = uint8(bit(s.ChromaWeightFlag[0]))
	sp.chromaWeightL1Flag = uint8(bit(s.ChromaWeightFlag[1]))
	for l := range 2 {
		for i := range sp.refPicList[l] {
			sp.refPicList[l][i] = a.vaPic(&s.RefPicList[l][i])
		}
	}
	if err := a.buffer(vaSliceParameterBufferType, unsafe.Pointer(sp), int(unsafe.Sizeof(*sp))); err != nil {
		return err
	}
	return a.buffer(vaSliceDataBufferType, unsafe.Pointer(&s.NAL[0]), len(s.NAL))
}

// EndFrame decodes the picture, as ff_vaapi_decode_issue does.
func (a *vaAccel) EndFrame() error {
	va.mu.Lock()
	defer va.mu.Unlock()
	defer a.dropBuffers()
	if len(a.bufs) < 3 {
		return errHWVideo
	}
	if st := va.beginPicture(va.dpy, a.ctx, a.cur); st != 0 {
		return vaErr("vaBeginPicture", st)
	}
	st := va.renderPicture(va.dpy, a.ctx, &a.bufs[0], int32(len(a.bufs)))
	if st2 := va.endPicture(va.dpy, a.ctx); st == 0 {
		st = st2
	}
	if st != 0 {
		return vaErr("vaRenderPicture", st)
	}
	return nil
}

func (a *vaAccel) read(slot, w, h int) (video.HWPicture, error) {
	return a.readAt(slot, 0, 0, w, h)
}

// readAt maps the surface of slot, as FFmpeg's vaapi_map_frame does with
// vaDeriveImage, giving its w×h picture from (x, y), x and y even: NV12,
// or P010 for 10-bit surfaces.
func (a *vaAccel) readAt(slot, x, y, w, h int) (video.HWPicture, error) {
	va.mu.Lock()
	defer va.mu.Unlock()
	s := &a.surf[slot]
	if s.w == 0 || x+w > s.w || y+h > s.h {
		return video.HWPicture{}, errHWVideo
	}
	if st := va.syncSurface(va.dpy, s.id); st != 0 {
		return video.HWPicture{}, vaErr("vaSyncSurface", st)
	}
	var img vaImage
	if st := va.deriveImage(va.dpy, s.id, &img); st != 0 {
		return video.HWPicture{}, vaErr("vaDeriveImage", st)
	}
	var p unsafe.Pointer
	bps := 1
	if img.format.fourcc == vaFourccP010 {
		bps = 2
	}
	if img.format.fourcc != vaFourccNV12 && bps == 1 || img.numPlanes < 2 {
		va.destroyImage(va.dpy, img.id)
		return video.HWPicture{}, errHWVideo
	}
	if st := va.mapBuffer(va.dpy, img.buf, &p); st != 0 {
		va.destroyImage(va.dpy, img.id)
		return video.HWPicture{}, vaErr("vaMapBuffer", st)
	}
	a.images = append(a.images, img)
	data := unsafe.Slice((*byte)(p), img.dataSize)
	ys, cs := int(img.pitches[0]), int(img.pitches[1])
	yo, co := int(img.offsets[0])+y*ys+x*bps, int(img.offsets[1])+y/2*cs+x*bps
	if yo+ys*(h-1)+w*bps > len(data) || co+cs*((h+1)/2-1)+(w+1)/2*2*bps > len(data) {
		return video.HWPicture{}, errHWVideo
	}
	return video.HWPicture{Y: data[yo:], U: data[co:], YStride: ys, CStride: cs, Depth: 8 * bps, MSB: bps == 2}, nil
}

func (a *vaAccel) release() {
	va.mu.Lock()
	defer va.mu.Unlock()
	for _, img := range a.images {
		va.unmapBuffer(va.dpy, img.buf)
		va.destroyImage(va.dpy, img.id)
	}
	a.images = a.images[:0]
	if len(a.retired) > 0 {
		va.destroySurfaces(va.dpy, &a.retired[0], int32(len(a.retired)))
		a.retired = a.retired[:0]
	}
}

func (a *vaAccel) close() {
	a.release()
	va.mu.Lock()
	defer va.mu.Unlock()
	a.dropBuffers()
	for i := range a.surf {
		if s := &a.surf[i]; s.w > 0 {
			va.destroySurfaces(va.dpy, &s.id, 1)
			*s = vaSurface{}
		}
	}
	a.closeContext()
}
