package host

import (
	"encoding/binary"
	"errors"
	"fmt"
	"sync"
	"unsafe"

	"github.com/samyfodil/avrid/h264"
	"github.com/samyfodil/avrid/media"
	"github.com/samyfodil/avrid/video"
	"github.com/samyfodil/jit/cfunc"
)

// Core Media's codec types and Core Video's pixel formats.
const (
	cmCodecH264 = 'a'<<24 | 'v'<<16 | 'c'<<8 | '1'
	cmCodecHEVC = 'h'<<24 | 'v'<<16 | 'c'<<8 | '1'
	cmCodecVP9  = 'v'<<24 | 'p'<<16 | '0'<<8 | '9'
	cmCodecAV1  = 'a'<<24 | 'v'<<16 | '0'<<8 | '1'

	cvNV12Video = '4'<<24 | '2'<<16 | '0'<<8 | 'v'
	cvNV12Full  = '4'<<24 | '2'<<16 | '0'<<8 | 'f'
	cvP010Video = 'x'<<24 | '4'<<16 | '2'<<8 | '0'
	cvP010Full  = 'x'<<24 | 'f'<<16 | '2'<<8 | '0'
	cvLockRead  = 1
	cfUTF8      = 0x08000100
)

type cmTime struct {
	value     int64
	timescale int32
	flags     uint32
	epoch     int64
}

type cmSampleTiming struct{ duration, pts, dts cmTime }

type vtCallbackRecord struct{ fn, refCon uintptr }

// vt is VideoToolbox and the Core Foundation, Core Media and Core Video
// functions avrid decodes with.
var vt struct {
	once sync.Once
	ok   bool

	release        func(uintptr) cfunc.Void
	retain         func(uintptr) uintptr
	dictCreate     func(alloc uintptr, capacity int64, keys, values uintptr) uintptr
	dictSet        func(d, k, v uintptr) cfunc.Void
	dataCreate     func(alloc uintptr, p *byte, n int64) uintptr
	numberCreate   func(alloc uintptr, typ int64, v *int32) uintptr
	arrayCreate    func(alloc uintptr, values *uintptr, n int64, callbacks uintptr) uintptr
	arrayCallbacks uintptr
	formatKey      uintptr
	stringCreate   func(alloc uintptr, s *byte, enc uint32) uintptr
	keyCallbacks   uintptr
	valueCallbacks uintptr
	boolTrue       uintptr

	formatCreate   func(alloc uintptr, codec uint32, w, h int32, ext uintptr, out *uintptr) int32
	formatFromH264 func(alloc uintptr, n uint64, sets *uintptr, sizes *uint64, nalLen int32, out *uintptr) int32
	formatFromHEVC func(alloc uintptr, n uint64, sets *uintptr, sizes *uint64, nalLen int32, ext uintptr, out *uintptr) int32
	blockCreate    func(alloc, block uintptr, blockLen uint64, blockAlloc, source uintptr, offset, n uint64, flags uint32, out *uintptr) int32
	blockReplace   func(src unsafe.Pointer, bb uintptr, offset, n uint64) int32
	sampleCreate   func(alloc, data, format uintptr, samples, timings int64, timing *cmSampleTiming, sizes int64, size *uint64, out *uintptr) int32
	extensionAtoms uintptr
	sessionCreate  func(alloc, format, spec, attrs uintptr, cb *vtCallbackRecord, out *uintptr) int32
	canAccept      func(session, format uintptr) uint8
	decodeFrame    func(session, sample uintptr, flags uint32, ref uintptr, info *uint32) int32
	finishDelayed  func(session uintptr) int32
	waitAsync      func(session uintptr) int32
	invalidate     func(session uintptr) cfunc.Void
	hwSupported    func(codec uint32) uint8
	registerVP9    func(codec uint32) cfunc.Void
	enableHW       uintptr
	requireHW      uintptr
	lock, unlock   func(pb uintptr, flags uint64) int32
	planeBase      func(pb uintptr, plane uint64) unsafe.Pointer
	planeStride    func(pb uintptr, plane uint64) uint64
	planeHeight    func(pb uintptr, plane uint64) uint64
	planeWidth     func(pb uintptr, plane uint64) uint64
	pixelFormat    func(pb uintptr) uint32
	planeCount     func(pb uintptr) uint64
	callback       uintptr
	sessions       sync.Map // refCon → *vtSession
	sessionsMu     sync.Mutex
	nextRef        uintptr
	supported      map[uint32]bool
}

func loadVT() bool {
	vt.once.Do(func() {
		const fw = "/System/Library/Frameworks/"
		cf, err1 := cfunc.Open(fw + "CoreFoundation.framework/CoreFoundation")
		cm, err2 := cfunc.Open(fw + "CoreMedia.framework/CoreMedia")
		cv, err3 := cfunc.Open(fw + "CoreVideo.framework/CoreVideo")
		vtb, err4 := cfunc.Open(fw + "VideoToolbox.framework/VideoToolbox")
		if errors.Join(err1, err2, err3, err4) != nil {
			return
		}
		sym := func(l *cfunc.Lib, name string) unsafe.Pointer {
			p, err := l.Symbol(name)
			if err != nil {
				panic(err)
			}
			return p
		}
		deref := func(l *cfunc.Lib, name string) uintptr { return *(*uintptr)(sym(l, name)) }
		if bindC(func() {
			vt.release = cfunc.Fn1[cfunc.Void, uintptr](cf, "CFRelease")
			vt.retain = cfunc.Fn1[uintptr, uintptr](cf, "CFRetain")
			vt.dictCreate = cfunc.Fn4[uintptr, uintptr, int64, uintptr, uintptr](cf, "CFDictionaryCreateMutable")
			vt.dictSet = cfunc.Fn3[cfunc.Void, uintptr, uintptr, uintptr](cf, "CFDictionarySetValue")
			vt.dataCreate = cfunc.Fn3[uintptr, uintptr, *byte, int64](cf, "CFDataCreate")
			vt.numberCreate = cfunc.Fn3[uintptr, uintptr, int64, *int32](cf, "CFNumberCreate")
			vt.arrayCreate = cfunc.Fn4[uintptr, uintptr, *uintptr, int64, uintptr](cf, "CFArrayCreate")
			vt.arrayCallbacks = uintptr(sym(cf, "kCFTypeArrayCallBacks"))
			vt.formatKey = deref(cv, "kCVPixelBufferPixelFormatTypeKey")
			vt.stringCreate = cfunc.Fn3[uintptr, uintptr, *byte, uint32](cf, "CFStringCreateWithCString")
			vt.keyCallbacks = uintptr(sym(cf, "kCFTypeDictionaryKeyCallBacks"))
			vt.valueCallbacks = uintptr(sym(cf, "kCFTypeDictionaryValueCallBacks"))
			vt.boolTrue = deref(cf, "kCFBooleanTrue")
			vt.formatCreate = cfunc.Fn6[int32, uintptr, uint32, int32, int32, uintptr, *uintptr](cm, "CMVideoFormatDescriptionCreate")
			vt.formatFromH264 = cfunc.Fn6[int32, uintptr, uint64, *uintptr, *uint64, int32, *uintptr](cm, "CMVideoFormatDescriptionCreateFromH264ParameterSets")
			vt.formatFromHEVC = cfunc.Fn7[int32, uintptr, uint64, *uintptr, *uint64, int32, uintptr, *uintptr](cm, "CMVideoFormatDescriptionCreateFromHEVCParameterSets")
			vt.blockCreate = cfunc.Fn9[int32, uintptr, uintptr, uint64, uintptr, uintptr, uint64, uint64, uint32, *uintptr](cm, "CMBlockBufferCreateWithMemoryBlock")
			vt.blockReplace = cfunc.Fn4[int32, unsafe.Pointer, uintptr, uint64, uint64](cm, "CMBlockBufferReplaceDataBytes")
			vt.sampleCreate = cfunc.Fn9[int32, uintptr, uintptr, uintptr, int64, int64, *cmSampleTiming, int64, *uint64, *uintptr](cm, "CMSampleBufferCreateReady")
			vt.extensionAtoms = deref(cm, "kCMFormatDescriptionExtension_SampleDescriptionExtensionAtoms")
			vt.sessionCreate = cfunc.Fn6[int32, uintptr, uintptr, uintptr, uintptr, *vtCallbackRecord, *uintptr](vtb, "VTDecompressionSessionCreate")
			vt.canAccept = cfunc.Fn2[uint8, uintptr, uintptr](vtb, "VTDecompressionSessionCanAcceptFormatDescription")
			vt.decodeFrame = cfunc.Fn5[int32, uintptr, uintptr, uint32, uintptr, *uint32](vtb, "VTDecompressionSessionDecodeFrame")
			vt.finishDelayed = cfunc.Fn1[int32, uintptr](vtb, "VTDecompressionSessionFinishDelayedFrames")
			vt.waitAsync = cfunc.Fn1[int32, uintptr](vtb, "VTDecompressionSessionWaitForAsynchronousFrames")
			vt.invalidate = cfunc.Fn1[cfunc.Void, uintptr](vtb, "VTDecompressionSessionInvalidate")
			vt.hwSupported = cfunc.Fn1[uint8, uint32](vtb, "VTIsHardwareDecodeSupported")
			if vtb.Has("VTRegisterSupplementalVideoDecoderIfAvailable") {
				vt.registerVP9 = cfunc.Fn1[cfunc.Void, uint32](vtb, "VTRegisterSupplementalVideoDecoderIfAvailable")
			}
			vt.enableHW = deref(vtb, "kVTVideoDecoderSpecification_EnableHardwareAcceleratedVideoDecoder")
			vt.requireHW = deref(vtb, "kVTVideoDecoderSpecification_RequireHardwareAcceleratedVideoDecoder")
			vt.lock = cfunc.Fn2[int32, uintptr, uint64](cv, "CVPixelBufferLockBaseAddress")
			vt.unlock = cfunc.Fn2[int32, uintptr, uint64](cv, "CVPixelBufferUnlockBaseAddress")
			vt.planeBase = cfunc.Fn2[unsafe.Pointer, uintptr, uint64](cv, "CVPixelBufferGetBaseAddressOfPlane")
			vt.planeStride = cfunc.Fn2[uint64, uintptr, uint64](cv, "CVPixelBufferGetBytesPerRowOfPlane")
			vt.planeHeight = cfunc.Fn2[uint64, uintptr, uint64](cv, "CVPixelBufferGetHeightOfPlane")
			vt.planeWidth = cfunc.Fn2[uint64, uintptr, uint64](cv, "CVPixelBufferGetWidthOfPlane")
			vt.pixelFormat = cfunc.Fn1[uint32, uintptr](cv, "CVPixelBufferGetPixelFormatType")
			vt.planeCount = cfunc.Fn1[uint64, uintptr](cv, "CVPixelBufferGetPlaneCount")
			vt.callback = uintptr(cfunc.Callback5(vtOutput))
		}) != nil {
			return
		}
		if vt.registerVP9 != nil {
			vt.registerVP9(cmCodecVP9)
		}
		vt.supported = map[uint32]bool{}
		for _, c := range []uint32{cmCodecH264, cmCodecHEVC, cmCodecVP9, cmCodecAV1} {
			vt.supported[c] = vt.hwSupported(c) != 0
		}
		vt.ok = vt.supported[cmCodecH264]
	})
	return vt.ok
}

// vtOutput is the sessions' VTDecompressionOutputCallback; the CMTimes
// that follow image are not read.
func vtOutput(refCon, frameRef uintptr, status int32, flags uint32, image uintptr) cfunc.Void {
	if s, ok := vt.sessions.Load(refCon); ok {
		s.(*vtSession).output(frameRef, status, image)
	}
	return cfunc.Void{}
}

type vtAccelerator struct{}

func videoAccelerator() video.Accelerator {
	if !loadVT() {
		return nil
	}
	return vtAccelerator{}
}

func (vtAccelerator) Decodes(c media.Codec, profile int) bool {
	switch c {
	case media.H264:
		return profile == 66 || profile == 77 || profile == 100
	case media.HEVC:
		return vt.supported[cmCodecHEVC] && (profile == 1 || profile == 2)
	case media.VP9:
		return vt.supported[cmCodecVP9] && (profile == 0 || profile == 2 || profile < 0)
	case media.AV1:
		return vt.supported[cmCodecAV1] && profile <= 0
	}
	return false
}

func (vtAccelerator) Decoder(t *media.Track) (video.HWDecoder, error) {
	switch t.Codec {
	case media.H264:
		a := &vtH264{}
		if len(t.Private) > 0 {
			if len(t.Private) < 7 || t.Private[4]&3 == 2 {
				return nil, errHWVideo
			}
			if p := t.Private[1]; p != 66 && p != 77 && p != 100 {
				return nil, errHWVideo
			}
			a.nalLen = int(t.Private[4]&3) + 1
			a.params(avcCSets(t.Private))
		}
		return newH264HW(a, t.Private)
	case media.HEVC:
		if len(t.Private) < 23 || !(vtAccelerator{}).Decodes(media.HEVC, int(t.Private[1]&31)) {
			return nil, errHWVideo
		}
		d, err := newVTStream(cmCodecHEVC, "hvcC", t, hevcReorder(t.Private))
		if err != nil {
			return nil, err
		}
		d.hevc = newVTHEVC(t.Private)
		return d, nil
	case media.VP9:
		if len(t.Private) > 4 && !(vtAccelerator{}).Decodes(media.VP9, int(t.Private[4])) || !vt.supported[cmCodecVP9] {
			return nil, errHWVideo
		}
		return newVTStream(cmCodecVP9, "vpcC", t, 0)
	case media.AV1:
		if len(t.Private) < 4 || !(vtAccelerator{}).Decodes(media.AV1, int(t.Private[1]>>5)) {
			return nil, errHWVideo
		}
		return newVTStream(cmCodecAV1, "av1C", t, 0)
	}
	return nil, errHWVideo
}

// dict is a CFDictionary of CF objects.
func dict(kv ...uintptr) uintptr {
	d := vt.dictCreate(0, 0, vt.keyCallbacks, vt.valueCallbacks)
	for i := 0; i+1 < len(kv); i += 2 {
		vt.dictSet(d, kv[i], kv[i+1])
	}
	return d
}

// vtSession is a VTDecompressionSession that decodes on the hardware
// only, as Chrome's VTVideoDecodeAccelerator requires it
// (kVTVideoDecoderSpecification_RequireHardwareAcceleratedVideoDecoder),
// giving its pictures in the decoder's native format.
type vtSession struct {
	session, format uintptr
	ref             uintptr
	record          vtCallbackRecord
	mu              sync.Mutex
	out             []vtImage
}

type vtImage struct {
	ref    uintptr
	image  uintptr
	failed bool // no image for a failure, rather than a frame not shown
}

func newVTSession(format uintptr) (*vtSession, error) {
	s := &vtSession{format: format}
	vt.sessionsMu.Lock()
	vt.nextRef++
	s.ref = vt.nextRef
	vt.sessionsMu.Unlock()
	vt.sessions.Store(s.ref, s)
	s.record = vtCallbackRecord{fn: vt.callback, refCon: s.ref}
	spec := dict(vt.enableHW, vt.boolTrue, vt.requireHW, vt.boolTrue)
	defer vt.release(spec)
	// The formats pictures are read in, of which the decoder picks the
	// nearest its own: a 10-bit one's is packed.
	var nums [4]uintptr
	for i, f := range [4]int32{cvNV12Video, cvNV12Full, cvP010Video, cvP010Full} {
		nums[i] = vt.numberCreate(0, 3, &f)
	}
	formats := vt.arrayCreate(0, &nums[0], int64(len(nums)), vt.arrayCallbacks)
	for _, n := range nums {
		vt.release(n)
	}
	attrs := dict(vt.formatKey, formats)
	vt.release(formats)
	defer vt.release(attrs)
	if st := vt.sessionCreate(0, format, spec, attrs, &s.record, &s.session); st != 0 {
		vt.sessions.Delete(s.ref)
		vt.release(format)
		return nil, fmt.Errorf("host: VTDecompressionSessionCreate: %d", st)
	}
	return s, nil
}

func (s *vtSession) output(ref uintptr, status int32, image uintptr) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if status != 0 || image == 0 {
		s.out = append(s.out, vtImage{ref: ref, failed: status != 0})
		return
	}
	s.out = append(s.out, vtImage{ref: ref, image: vt.retain(image)})
}

// decode decodes one sample, ref given back with its picture.
func (s *vtSession) decode(data []byte, ref uintptr, pts media.Time, flags uint32) error {
	if len(data) == 0 {
		return errHWVideo
	}
	var bb, sb uintptr
	n := uint64(len(data))
	if st := vt.blockCreate(0, 0, n, 0, 0, 0, n, 1, &bb); st != 0 {
		return fmt.Errorf("host: CMBlockBufferCreateWithMemoryBlock: %d", st)
	}
	defer vt.release(bb)
	if st := vt.blockReplace(unsafe.Pointer(&data[0]), bb, 0, n); st != 0 {
		return fmt.Errorf("host: CMBlockBufferReplaceDataBytes: %d", st)
	}
	timing := cmSampleTiming{pts: cmTime{value: int64(pts), timescale: 1e6, flags: 1}}
	if st := vt.sampleCreate(0, bb, s.format, 1, 1, &timing, 1, &n, &sb); st != 0 {
		return fmt.Errorf("host: CMSampleBufferCreateReady: %d", st)
	}
	defer vt.release(sb)
	var info uint32
	if st := vt.decodeFrame(s.session, sb, flags, ref, &info); st != 0 {
		return fmt.Errorf("host: VTDecompressionSessionDecodeFrame: %d", st)
	}
	return nil
}

// take gives the pictures the session output since it last did.
func (s *vtSession) take() []vtImage {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.out
	s.out = nil
	return out
}

func (s *vtSession) close() {
	vt.waitAsync(s.session)
	vt.invalidate(s.session)
	vt.release(s.session)
	vt.release(s.format)
	vt.sessions.Delete(s.ref)
	for _, im := range s.take() {
		if im.image != 0 {
			vt.release(im.image)
		}
	}
}

// vtPicture maps a decoded CVPixelBuffer, NV12 or P010, w×h from its
// top-left; vt.unlock(pb, cvLockRead) unmaps it.
func vtPicture(pb uintptr, w, h int) (video.HWPicture, error) {
	depth := 8
	switch vt.pixelFormat(pb) {
	case cvNV12Video, cvNV12Full:
	case cvP010Video, cvP010Full:
		depth = 10
	default:
		return video.HWPicture{}, errHWVideo
	}
	if vt.planeCount(pb) != 2 || int(vt.planeWidth(pb, 0)) < w || int(vt.planeHeight(pb, 0)) < h {
		return video.HWPicture{}, errHWVideo
	}
	if vt.lock(pb, cvLockRead) != 0 {
		return video.HWPicture{}, errHWVideo
	}
	plane := func(i uint64) ([]byte, int) {
		stride := int(vt.planeStride(pb, i))
		return unsafe.Slice((*byte)(vt.planeBase(pb, i)), stride*int(vt.planeHeight(pb, i))), stride
	}
	y, ys := plane(0)
	uv, cs := plane(1)
	return video.HWPicture{Y: y, U: uv, YStride: ys, CStride: cs, W: w, H: h, Chroma: 1, Depth: depth, MSB: depth > 8}, nil
}

// vtH264 decodes the access units an h264.Decoder parses on
// VideoToolbox, as FFmpeg's videotoolbox hwaccel does: each picture's
// access unit is decoded whole, with no reordering, and the decoder puts
// the pictures in order. The format description is made from the
// parameter sets the stream gave last, again at an IDR picture when they
// change, as VTVideoDecodeAccelerator configures a new session.
type vtH264 struct {
	s       *vtSession
	nalLen  int
	sps     map[int][]byte
	pps     map[int][]byte
	changed bool
	au      []byte
	done    bool // the access unit decoded
	cur     int
	surf    [h264.MaxSlots]uintptr
	locked  []uintptr
}

// avcCSets are the parameter sets of an avcC.
func avcCSets(avcC []byte) [][]byte {
	var out [][]byte
	p := avcC[5:]
	for set := range 2 {
		if len(p) == 0 {
			break
		}
		n := int(p[0])
		if set == 0 {
			n &= 31
		}
		p = p[1:]
		for range n {
			if len(p) < 2 {
				return out
			}
			l := int(binary.BigEndian.Uint16(p))
			if l > len(p)-2 {
				return out
			}
			out = append(out, p[2:2+l])
			p = p[2+l:]
		}
	}
	return out
}

// params takes the SPS and PPS NAL units among nals.
func (a *vtH264) params(nals [][]byte) {
	if a.sps == nil {
		a.sps, a.pps = map[int][]byte{}, map[int][]byte{}
	}
	for _, n := range nals {
		if len(n) < 2 {
			continue
		}
		m := a.sps
		switch n[0] & 31 {
		case 7:
		case 8:
			m = a.pps
		default:
			continue
		}
		id := firstUE(n[1:])
		if id < 0 || string(m[id]) == string(n) {
			continue
		}
		m[id] = append([]byte(nil), n...)
		a.changed = true
	}
}

// firstUE reads the ue(v) a parameter set starts with, its id.
func firstUE(b []byte) int {
	var bits uint64
	n := 0
	for i := 0; i < len(b) && n < 64; i++ {
		if i >= 2 && b[i] == 3 && b[i-1] == 0 && b[i-2] == 0 {
			continue
		}
		bits = bits<<8 | uint64(b[i])
		n += 8
	}
	if n == 0 {
		return -1
	}
	bits <<= 64 - n
	z := 0
	for z < n && bits&(1<<63) == 0 {
		bits <<= 1
		z++
	}
	if 2*z+1 > n || z > 30 {
		return -1
	}
	return int(bits>>(63-z)) - 1
}

// sample takes an access unit: its parameter sets, and the rest as the
// length-prefixed sample VideoToolbox decodes.
func (a *vtH264) sample(data []byte) error {
	a.au, a.done = a.au[:0], false
	var nals [][]byte
	for p := data; len(p) > 0; {
		var nal []byte
		if a.nalLen > 0 {
			if len(p) < a.nalLen {
				break
			}
			n := 0
			for i := range a.nalLen {
				n = n<<8 | int(p[i])
			}
			if n > len(p)-a.nalLen {
				return errHWVideo
			}
			nal, p = p[a.nalLen:a.nalLen+n], p[a.nalLen+n:]
		} else {
			nal, p = nextStart(p)
		}
		if len(nal) == 0 {
			continue
		}
		switch nal[0] & 31 {
		case 9, 10, 11, 12:
			continue
		case 7, 8:
			nals = append(nals, nal)
		}
		a.au = binary.BigEndian.AppendUint32(a.au, uint32(len(nal)))
		a.au = append(a.au, nal...)
	}
	a.params(nals)
	return nil
}

// nextStart splits the first NAL unit off an Annex B stream.
func nextStart(p []byte) (nal, rest []byte) {
	i := 0
	for i+2 < len(p) && !(p[i] == 0 && p[i+1] == 0 && p[i+2] == 1) {
		i++
	}
	if i+2 >= len(p) {
		return nil, nil
	}
	p = p[i+3:]
	j := 0
	for j+2 < len(p) && !(p[j] == 0 && p[j+1] == 0 && (p[j+2] == 1 || p[j+2] == 0)) {
		j++
	}
	if j+2 >= len(p) {
		j = len(p)
	}
	return p[:j], p[j:]
}

func (a *vtH264) StartFrame(p *h264.PictureParams) error {
	if p.FieldPic || p.ChromaFormat != 1 || p.BitDepthLuma != 8 || a.done {
		return errHWVideo
	}
	if a.s == nil || a.changed && p.IDR {
		if err := a.session(); err != nil {
			return err
		}
	}
	a.cur = p.Cur.Slot
	return nil
}

// session makes the format description and session for the parameter
// sets, the SPSs first.
func (a *vtH264) session() error {
	if a.s != nil {
		a.s.close()
		a.s = nil
	}
	if len(a.sps) == 0 || len(a.pps) == 0 {
		return errHWVideo
	}
	var sets []uintptr
	var sizes []uint64
	for _, m := range []map[int][]byte{a.sps, a.pps} {
		for _, n := range m {
			sets = append(sets, uintptr(unsafe.Pointer(&n[0])))
			sizes = append(sizes, uint64(len(n)))
		}
	}
	var format uintptr
	if st := vt.formatFromH264(0, uint64(len(sets)), &sets[0], &sizes[0], 4, &format); st != 0 {
		return fmt.Errorf("host: CMVideoFormatDescriptionCreateFromH264ParameterSets: %d", st)
	}
	s, err := newVTSession(format)
	if err != nil {
		return err
	}
	a.s, a.changed = s, false
	return nil
}

func (a *vtH264) Slice(*h264.PictureParams, *h264.SliceParams) error { return nil }

func (a *vtH264) EndFrame() error {
	if a.done {
		return errHWVideo
	}
	a.done = true
	if err := a.s.decode(a.au, uintptr(a.cur), 0, 0); err != nil {
		return err
	}
	vt.waitAsync(a.s.session)
	out := a.s.take()
	if len(out) != 1 || out[0].image == 0 || out[0].ref != uintptr(a.cur) {
		for _, im := range out {
			if im.image != 0 {
				vt.release(im.image)
			}
		}
		return errHWVideo
	}
	if old := a.surf[a.cur]; old != 0 {
		vt.release(old)
	}
	a.surf[a.cur] = out[0].image
	return nil
}

func (a *vtH264) read(slot, w, h int) (video.HWPicture, error) {
	pb := a.surf[slot]
	if pb == 0 {
		return video.HWPicture{}, errHWVideo
	}
	p, err := vtPicture(pb, w, h)
	if err == nil {
		a.locked = append(a.locked, pb)
	}
	return p, err
}

func (a *vtH264) release() {
	for _, pb := range a.locked {
		vt.unlock(pb, cvLockRead)
	}
	a.locked = a.locked[:0]
}

func (a *vtH264) close() {
	a.release()
	for i, pb := range a.surf {
		if pb != 0 {
			vt.release(pb)
			a.surf[i] = 0
		}
	}
	if a.s != nil {
		a.s.close()
		a.s = nil
	}
}

// vtStream decodes a track's samples on VideoToolbox, which puts the
// pictures in the order of their times (kVTDecodeFrame_EnableTemporalProcessing),
// for the codecs avrid parses none of: its format description holds a
// decoder configuration record as an atom, the track's or, for VP9, one
// made from the key frames.
type vtStream struct {
	s       *vtSession
	codec   uint32
	atom    string
	track   *media.Track
	reorder int
	config  []byte // the decoder configuration record
	w, h    int    // the coded size the format description gives
	times   map[uintptr]media.Time
	held    []vtHeld // decoded, waiting to be given in time order
	pics    []video.HWPicture
	locked  []uintptr
	hevc    *vtHEVC
}

type vtHeld struct {
	tag   int
	pts   media.Time
	image uintptr
}

// newVTStream decodes on VideoToolbox, which gives the pictures in
// decode order: they are put in time order, holding back reorder of
// them, as VTVideoDecodeAccelerator's reorder queue does. A VP9 stream's
// format description is made at its first key frame.
func newVTStream(codec uint32, atom string, t *media.Track, reorder int) (*vtStream, error) {
	if reorder < 0 {
		reorder = 16
	}
	d := &vtStream{codec: codec, atom: atom, track: t, reorder: reorder, times: map[uintptr]media.Time{}, w: t.Width, h: t.Height}
	if codec != cmCodecVP9 {
		d.config = t.Private
	}
	if len(d.config) > 0 {
		if err := d.open(); err != nil {
			return nil, err
		}
	}
	return d, nil
}

func (d *vtStream) open() error {
	c := d.config
	if len(c) == 0 {
		return errHWVideo
	}
	data := vt.dataCreate(0, &c[0], int64(len(c)))
	key := cfString(d.atom)
	atoms := dict(key, data)
	ext := dict(vt.extensionAtoms, atoms)
	vt.release(data)
	vt.release(key)
	vt.release(atoms)
	defer vt.release(ext)
	var format uintptr
	if st := vt.formatCreate(0, d.codec, int32(d.w), int32(d.h), ext, &format); st != 0 {
		return fmt.Errorf("host: CMVideoFormatDescriptionCreate: %d", st)
	}
	return d.reformat(format)
}

// reformat has the stream decode with format: in its session where that
// takes it, else in a new session once the old one has given its
// pictures, as VideoToolboxDecompressionSessionManager::Process does.
func (d *vtStream) reformat(format uintptr) error {
	if d.s != nil {
		if vt.canAccept(d.s.session, format) != 0 {
			vt.release(d.s.format)
			d.s.format = format
			return nil
		}
		vt.finishDelayed(d.s.session)
		vt.waitAsync(d.s.session)
		err := d.collect(d.reorder)
		d.s.close()
		d.s = nil
		if err != nil {
			vt.release(format)
			return err
		}
	}
	s, err := newVTSession(format)
	if err != nil {
		return err
	}
	d.s = s
	return nil
}

func cfString(s string) uintptr {
	b := append([]byte(s), 0)
	return vt.stringCreate(0, &b[0], cfUTF8)
}

func (d *vtStream) Decode(data []byte, tag int, pts media.Time) error {
	d.release()
	if d.codec == cmCodecVP9 {
		if err := d.vp9Key(data); err != nil {
			return err
		}
	}
	if d.s == nil {
		return errHWVideo
	}
	if d.hevc != nil {
		if !d.hevc.decodes(data, tag) {
			return d.collect(d.reorder)
		}
		format, err := d.hevc.format()
		if err != nil {
			return err
		}
		if format != 0 {
			if err := d.reformat(format); err != nil {
				return err
			}
		}
	}
	d.times[uintptr(tag)] = pts
	if err := d.s.decode(data, uintptr(tag), pts, 0); err != nil {
		return err
	}
	return d.collect(d.reorder)
}

func (d *vtStream) Flush() error {
	d.release()
	if d.s == nil {
		return errHWVideo
	}
	vt.finishDelayed(d.s.session)
	vt.waitAsync(d.s.session)
	return d.collect(0)
}

// collect takes the pictures decoded and gives those of the earliest
// times while more than keep are held.
func (d *vtStream) collect(keep int) error {
	var err error
	for _, im := range d.s.take() {
		if im.image == 0 && !im.failed {
			delete(d.times, im.ref)
			continue
		}
		if im.image == 0 || err != nil {
			err = errHWVideo
			if im.image != 0 {
				vt.release(im.image)
			}
			continue
		}
		d.held = append(d.held, vtHeld{tag: int(im.ref), pts: d.times[im.ref], image: im.image})
		delete(d.times, im.ref)
	}
	for err == nil && len(d.held) > keep {
		k := 0
		for i, h := range d.held {
			if h.pts < d.held[k].pts {
				k = i
			}
		}
		h := d.held[k]
		d.held = append(d.held[:k], d.held[k+1:]...)
		pb := h.image
		p, e := vtPicture(pb, int(vt.planeWidth(pb, 0)), int(vt.planeHeight(pb, 0)))
		if e != nil {
			vt.release(pb)
			err = e
			continue
		}
		p.Tag = h.tag
		if d.hevc != nil {
			d.hevc.crop(&p, h.tag)
		}
		p.Colour = h264.Colour{Primaries: 2, Transfer: 2, Matrix: 2}
		switch vt.pixelFormat(pb) {
		case cvNV12Full, cvP010Full:
			p.Colour.FullRange = true
		}
		d.pics = append(d.pics, p)
		d.locked = append(d.locked, pb)
	}
	return err
}

func (d *vtStream) release() {
	for _, pb := range d.locked {
		vt.unlock(pb, cvLockRead)
		vt.release(pb)
	}
	d.locked = d.locked[:0]
	d.pics = d.pics[:0]
}

func (d *vtStream) Pictures() int                 { return len(d.pics) }
func (d *vtStream) Picture(i int) video.HWPicture { return d.pics[i] }

// Reset starts a new session: VideoToolbox has no flush that drops the
// pictures held back.
func (d *vtStream) Reset() {
	d.release()
	d.drop()
	if d.hevc != nil {
		d.hevc.reset()
	}
	if d.s != nil {
		d.s.close()
		d.s = nil
	}
	// A failure shows as the next Decode's.
	d.open()
}

func (d *vtStream) Close() {
	d.release()
	d.drop()
	if d.s != nil {
		d.s.close()
		d.s = nil
	}
}

// drop forgets the pictures held back.
func (d *vtStream) drop() {
	for _, h := range d.held {
		vt.release(h.image)
	}
	d.held = d.held[:0]
	clear(d.times)
}

// vp9Key opens the stream's session at a VP9 sample that starts with a
// key frame, and goes on in a new format where a key frame changes the
// coded size, profile, bit depth or color, as
// VideoToolboxVP9Accelerator::ProcessFormat makes a new format
// description from the frame header where they change.
func (d *vtStream) vp9Key(data []byte) error {
	c, w, h := vp9Format(data, d.track)
	if c == nil || d.s != nil && string(c) == string(d.config) && w == d.w && h == d.h {
		return nil
	}
	if !(vtAccelerator{}).Decodes(media.VP9, int(c[4])) {
		return errHWVideo
	}
	d.config, d.w, d.h = c, w, h
	return d.open()
}

// vp9Format is the vpcC (VP Codec ISO Media File Format Binding 2.2) and
// the coded size of a VP9 sample that starts with a key frame, from its
// uncompressed header (VP9 6.2): its color_config's profile, bit depth,
// subsampling and range, and its frame_size; nil if data is no key frame.
func vp9Format(data []byte, t *media.Track) (config []byte, w, h int) {
	r := &rbspReader{b: data, raw: true}
	if r.u(2) != 2 {
		return nil, 0, 0
	}
	lo := r.u(1)
	profile := int(r.u(1)<<1 | lo)
	if profile == 3 {
		r.u(1)
	}
	if r.u(1) == 1 || r.u(1) != 0 {
		return nil, 0, 0 // show_existing_frame, or not a key frame
	}
	r.u(2)
	if r.u(24) != 0x498342 {
		return nil, 0, 0
	}
	depth := 8
	if profile >= 2 {
		depth = 10 + 2*int(r.u(1))
	}
	sub, full := 1, uint32(1) // 4:2:0 colocated with luma
	if cs := r.u(3); cs != 7 {
		full = r.u(1)
		if profile == 1 || profile == 3 {
			x, y := r.u(1), r.u(1)
			switch {
			case x == 1 && y == 0:
				sub = 2
			case x == 0 && y == 0:
				sub = 3
			default:
				return nil, 0, 0
			}
			r.u(1)
		}
	} else if profile == 1 || profile == 3 {
		sub = 3
		r.u(1)
	}
	w, h = int(r.u(16))+1, int(r.u(16))+1
	if r.bad {
		return nil, 0, 0
	}
	c := t.Color
	prim, trc, mat := c.Primaries, c.Transfer, c.Matrix
	if prim == 0 {
		prim, trc, mat = 2, 2, 2
	}
	return []byte{1, 0, 0, 0, byte(profile), 0, byte(depth<<4|sub<<1) | byte(full), prim, trc, mat, 0, 0}, w, h
}
