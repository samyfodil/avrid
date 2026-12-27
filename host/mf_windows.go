//go:build windows

package host

import (
	"encoding/binary"
	"fmt"
	"runtime"
	"slices"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/samyfodil/avrid/h264"
	"github.com/samyfodil/avrid/media"
	"github.com/samyfodil/avrid/video"
)

var (
	mfplat                      = windows.NewLazySystemDLL("mfplat.dll")
	d3d11DLL                    = windows.NewLazySystemDLL("d3d11.dll")
	mfStartup                   = mfplat.NewProc("MFStartup")
	mftEnumEx                   = mfplat.NewProc("MFTEnumEx")
	mfCreateMediaType           = mfplat.NewProc("MFCreateMediaType")
	mfCreateSample              = mfplat.NewProc("MFCreateSample")
	mfCreateMemoryBuffer        = mfplat.NewProc("MFCreateMemoryBuffer")
	mfCreateAlignedMemoryBuffer = mfplat.NewProc("MFCreateAlignedMemoryBuffer")
	mfCreateDXGIDeviceManager   = mfplat.NewProc("MFCreateDXGIDeviceManager")
	d3d11CreateDevice           = d3d11DLL.NewProc("D3D11CreateDevice")
)

func mfGUID(a uint32, b, c uint16, d [8]byte) windows.GUID {
	return windows.GUID{Data1: a, Data2: b, Data3: c, Data4: d}
}

// mfFourCC is the media type GUID of a FourCC code.
func mfFourCC(code string) windows.GUID {
	return mfGUID(binary.LittleEndian.Uint32([]byte(code)), 0, 0x10, [8]byte{0x80, 0, 0, 0xaa, 0, 0x38, 0x9b, 0x71})
}

var (
	mfVideo    = mfFourCC("vids")
	mfNV12     = mfFourCC("NV12")
	mfP010     = mfFourCC("P010")
	mfSubtypes = map[media.Codec]windows.GUID{
		media.H264: mfFourCC("H264"),
		media.HEVC: mfFourCC("HEVC"),
		media.VP9:  mfFourCC("VP90"),
		media.AV1:  mfFourCC("AV01"),
	}

	mftCategoryVideoDecoder = mfGUID(0xd6c02d4b, 0x6833, 0x45b4, [8]byte{0x97, 0x1a, 0x05, 0xa4, 0xb0, 0x4b, 0xab, 0x91})
	mfMTMajorType           = mfGUID(0x48eba18e, 0xf8c9, 0x4687, [8]byte{0xbf, 0x11, 0x0a, 0x74, 0xc9, 0xf9, 0x6a, 0x8f})
	mfMTSubtype             = mfGUID(0xf7e34c9a, 0x42e8, 0x4714, [8]byte{0xb7, 0x4b, 0xcb, 0x29, 0xd7, 0x2c, 0x35, 0xe5})
	mfMTFrameSize           = mfGUID(0x1652c33d, 0xd6b2, 0x4012, [8]byte{0xb8, 0x34, 0x72, 0x03, 0x08, 0x49, 0xa3, 0x7d})
	mfMTInterlaceMode       = mfGUID(0xe2724bb8, 0xe676, 0x4806, [8]byte{0xb4, 0xb2, 0xa8, 0xd6, 0xef, 0xb4, 0x4c, 0xcd})
	mfMTDefaultStride       = mfGUID(0x644b4e48, 0x1e02, 0x4516, [8]byte{0xb0, 0xeb, 0xc0, 0x1c, 0xa9, 0xd4, 0x9a, 0xc6})
	mfMTAperture            = mfGUID(0xd7388766, 0x18fe, 0x48c6, [8]byte{0xa1, 0x77, 0xee, 0x89, 0x48, 0x67, 0xc8, 0xc4})
	mfMTPrimaries           = mfGUID(0xdbfbe4d7, 0x0740, 0x4ee0, [8]byte{0x81, 0x92, 0x85, 0x0a, 0xb0, 0xe2, 0x19, 0x35})
	mfMTTransfer            = mfGUID(0x5fb0fce9, 0xbe5c, 0x4935, [8]byte{0xa8, 0x11, 0xec, 0x83, 0x8f, 0x8e, 0xed, 0x93})
	mfMTMatrix              = mfGUID(0x3e23d450, 0x2c75, 0x4d25, [8]byte{0xa0, 0x0e, 0xb9, 0x16, 0x70, 0xd1, 0x23, 0x27})
	mfMTNominalRange        = mfGUID(0xc21b8ee5, 0xb956, 0x4071, [8]byte{0x8d, 0xaf, 0x32, 0x5e, 0xdf, 0x5c, 0xab, 0x11})
	mfSAD3D11Aware          = mfGUID(0x206b4fc8, 0xfcf9, 0x4c51, [8]byte{0xaf, 0xe3, 0x97, 0x64, 0x36, 0x9e, 0x33, 0xa0})
	iidMFTransform          = mfGUID(0xbf94c121, 0x5b05, 0x4e6f, [8]byte{0x80, 0x00, 0xba, 0x59, 0x89, 0x61, 0x41, 0x4d})
	iidMF2DBuffer2          = mfGUID(0x33ae5ea6, 0x4316, 0x436f, [8]byte{0x8d, 0xdd, 0xd7, 0x3d, 0x22, 0xf8, 0x29, 0xec})
	iidMFDXGIBuffer         = mfGUID(0xe7174cfa, 0x1c9e, 0x48b1, [8]byte{0x88, 0x66, 0x62, 0x62, 0x26, 0xbf, 0xc2, 0x58})
	iidD3D11Texture2D       = mfGUID(0x6f15aaf2, 0xd208, 0x4e89, [8]byte{0x9a, 0xb4, 0x48, 0x95, 0x35, 0xd3, 0x4f, 0x9c})
	iidD3D10Multithread     = mfGUID(0x9b7e4e00, 0x342c, 0x4106, [8]byte{0xa1, 0x9f, 0x4f, 0x27, 0x04, 0xf6, 0x89, 0xf0})
	iidD3D11VideoDevice     = mfGUID(0x10ec4d5b, 0x975a, 0x4689, [8]byte{0xb9, 0xe4, 0xd0, 0xaa, 0xc3, 0x0f, 0xe3, 0x33})

	d3dProfileH264      = mfGUID(0x1b81be68, 0xa0c7, 0x11d3, [8]byte{0xb9, 0x84, 0x00, 0xc0, 0x4f, 0x2e, 0x73, 0xc5})
	d3dProfileHEVC      = mfGUID(0x5b11d51b, 0x2f4c, 0x4452, [8]byte{0xbc, 0xc3, 0x09, 0xf2, 0xa1, 0x16, 0x0c, 0xc0})
	d3dProfileHEVC10    = mfGUID(0x107af0e0, 0xef1a, 0x4d19, [8]byte{0xab, 0xa8, 0x67, 0xa1, 0x63, 0x07, 0x3d, 0x13})
	d3dProfileVP9       = mfGUID(0x463707f8, 0xa1d0, 0x4585, [8]byte{0x87, 0x6d, 0x83, 0xaa, 0x6d, 0x60, 0xb8, 0x9e})
	d3dProfileVP9Depth2 = mfGUID(0xa4c749ef, 0x6ecf, 0x48aa, [8]byte{0x84, 0x48, 0x50, 0xa7, 0xa1, 0x16, 0x5f, 0xf7})
	d3dProfileAV1       = mfGUID(0xb8be4ccb, 0xcf53, 0x46ba, [8]byte{0x8d, 0x59, 0xd6, 0xb8, 0xa6, 0xda, 0x5d, 0x2a})
)

// mfSoftware lets the MFTs decode in their own software where the GPU has
// no decoder for a stream, which tests on machines with no GPU have them
// do; else, as Chrome's D3D11VideoDecoder, a stream decodes on the GPU
// alone.
var mfSoftware bool

// d3dProfile is the D3D11 decoder profile of a codec's profile, which
// D3D11VideoDecoder looks for on the device, -1 being a stream whose
// profile is not known yet, which is the codec's first.
func d3dProfile(c media.Codec, profile int) (windows.GUID, bool) {
	switch {
	case c == media.H264 && (profile == 66 || profile == 77 || profile == 100 || profile < 0):
		return d3dProfileH264, true
	case c == media.HEVC && profile == 1:
		return d3dProfileHEVC, true
	case c == media.HEVC && profile == 2:
		return d3dProfileHEVC10, true
	case c == media.VP9 && profile <= 0:
		return d3dProfileVP9, true
	case c == media.VP9 && profile == 2:
		return d3dProfileVP9Depth2, true
	case c == media.AV1 && profile <= 0:
		return d3dProfileAV1, true
	}
	return windows.GUID{}, false
}

// The vtable slots of the methods called here: IUnknown's, IMFAttributes'
// (which IMFMediaType, IMFSample and IMFActivate start with), then each
// interface's own.
const (
	comQueryInterface = 0
	comRelease        = 2

	attrGetUINT32 = 7
	attrGetUINT64 = 8
	attrGetGUID   = 10
	attrGetBlob   = 15
	attrSetUINT32 = 21
	attrSetUINT64 = 22
	attrSetGUID   = 24

	activateObject   = 33
	activateShutdown = 34

	sampleGetTime      = 35
	sampleSetTime      = 36
	sampleToContiguous = 41
	sampleAddBuffer    = 42

	bufferLock             = 3
	bufferUnlock           = 4
	bufferSetCurrentLength = 6
	buffer2DUnlock         = 4
	buffer2DLockSize       = 10
	dxgiBufferGetResource  = 3
	textureGetDesc         = 10
	multithreadSetProtect  = 5
	managerResetDevice     = 7
	videoProfileCount      = 11
	videoProfile           = 12

	mftGetOutputStreamInfo    = 7
	mftGetAttributes          = 8
	mftGetOutputAvailableType = 14
	mftSetInputType           = 15
	mftSetOutputType          = 16
	mftProcessMessage         = 23
	mftProcessInput           = 24
	mftProcessOutput          = 25
)

const (
	mfVersion           = 0x20070
	mfStartupLite       = 1
	coinitMultithreaded = 0

	mftEnumSyncMFT       = 0x1
	mftEnumLocalMFT      = 0x10
	mftEnumSortAndFilter = 0x40

	mftFlush             = 0
	mftDrain             = 1
	mftSetD3DManager     = 2
	mftBeginStreaming    = 0x10000000
	mftEndStreaming      = 0x10000001
	mftEndOfStream       = 0x10000002
	mftStartOfStream     = 0x10000003
	mftProvidesSamples   = 0x100
	mftCanProvideSamples = 0x200
	mftNoSample          = 0x300

	mfInterlaceMixed = 7
	mf2DLockRead     = 1

	mfENotAccepting  = 0xc00d36b5
	mfENoMoreTypes   = 0xc00d36b9
	mfEStreamChange  = 0xc00d6d61
	mfENeedMoreInput = 0xc00d6d72

	d3dDriverTypeHardware = 1
	d3d11VideoSupport     = 0x800
	d3d11SDKVersion       = 7
)

type mftOutputStreamInfo struct{ flags, size, alignment uint32 }

type mftOutputDataBuffer struct {
	streamID uint32
	sample   uintptr
	status   uint32
	events   uintptr
}

type d3d11Texture2DDesc struct {
	width, height, mipLevels, arraySize, format, sampleCount, sampleQuality, usage, bind, cpuAccess, misc uint32
}

// mfCall calls method i of COM object obj with args, and is its HRESULT.
//
//go:uintptrescapes
func mfCall(obj uintptr, i int, args ...uintptr) uint32 {
	vtbl := (*[64]uintptr)(*(*unsafe.Pointer)(*(*unsafe.Pointer)(unsafe.Pointer(&obj))))
	r, _, _ := syscall.SyscallN(vtbl[i], append([]uintptr{obj}, args...)...)
	return uint32(r)
}

func failed(hr uint32) bool { return int32(hr) < 0 }

func mfRelease(obj uintptr) {
	if obj != 0 {
		mfCall(obj, comRelease)
	}
}

func mfQuery(obj uintptr, iid *windows.GUID) uintptr {
	var p uintptr
	if failed(mfCall(obj, comQueryInterface, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&p)))) {
		return 0
	}
	return p
}

func mfErr(what string, hr uint32) error {
	return fmt.Errorf("%w: %s %#x", errHWVideo, what, hr)
}

// mfThread is an OS thread in COM's multithreaded apartment that makes a
// decoder's calls. The page's goroutine moves between threads, some of
// which may be in a single-threaded apartment, as the window's are; a
// thread of its own keeps the MFT in the apartment it was made in, and
// keeps that apartment alive as long as the MFT.
type mfThread struct {
	calls chan func()
	done  chan struct{}
}

func newMFThread() (*mfThread, error) {
	th := &mfThread{calls: make(chan func()), done: make(chan struct{})}
	ready := make(chan uint32)
	go func() {
		// Never unlocked: the thread ends with the goroutine.
		runtime.LockOSThread()
		hr, _, _ := coInitializeEx.Call(0, coinitMultithreaded)
		ready <- uint32(hr)
		if failed(uint32(hr)) {
			return
		}
		for f := range th.calls {
			f()
			th.done <- struct{}{}
		}
		coUninitialize.Call()
	}()
	if hr := <-ready; failed(hr) {
		return nil, mfErr("CoInitializeEx", hr)
	}
	return th, nil
}

func (th *mfThread) run(f func()) {
	th.calls <- f
	<-th.done
}

func (th *mfThread) stop() { close(th.calls) }

// mf is Media Foundation, started once and never shut down, and the
// codecs it has a synchronous decoder MFT for.
var mf struct {
	once     sync.Once
	codecs   map[media.Codec]bool
	d3dOnce  sync.Once
	manager  uintptr
	profiles map[windows.GUID]bool // the device's decoder profiles
}

func loadMF() bool {
	mf.once.Do(func() {
		// 32-bit Windows takes the 64-bit arguments of some calls here in
		// two words, which they do not split.
		if unsafe.Sizeof(uintptr(0)) != 8 || mfplat.Load() != nil {
			return
		}
		th, err := newMFThread()
		if err != nil {
			return
		}
		th.run(func() {
			if hr, _, _ := mfStartup.Call(mfVersion, mfStartupLite); failed(uint32(hr)) {
				return
			}
			codecs := map[media.Codec]bool{}
			for c, sub := range mfSubtypes {
				acts := mfDecoders(&sub)
				if len(acts) > 0 {
					codecs[c] = true
				}
				for _, a := range acts {
					mfRelease(a)
				}
			}
			mf.codecs = codecs
		})
		th.stop()
	})
	return len(mf.codecs) > 0
}

// mfDecoders is the activation objects of the synchronous decoder MFTs
// for subtype sub, best first.
func mfDecoders(sub *windows.GUID) []uintptr {
	in := [2]windows.GUID{mfVideo, *sub}
	var list *uintptr
	var n uint32
	hr, _, _ := mftEnumEx.Call(uintptr(unsafe.Pointer(&mftCategoryVideoDecoder)), mftEnumSyncMFT|mftEnumLocalMFT|mftEnumSortAndFilter,
		uintptr(unsafe.Pointer(&in)), 0, uintptr(unsafe.Pointer(&list)), uintptr(unsafe.Pointer(&n)))
	if list == nil {
		return nil
	}
	defer coTaskMemFree.Call(uintptr(unsafe.Pointer(list)))
	if failed(uint32(hr)) {
		return nil
	}
	return slices.Clone(unsafe.Slice(list, n))
}

// mfD3DManager is the DXGI device manager of a D3D11 device with video
// support on the default adapter, which the decoders share, or 0 where
// there is none.
func mfD3DManager() uintptr {
	mf.d3dOnce.Do(func() {
		if d3d11DLL.Load() != nil || mfCreateDXGIDeviceManager.Find() != nil {
			return
		}
		var dev uintptr
		if hr, _, _ := d3d11CreateDevice.Call(0, d3dDriverTypeHardware, 0, d3d11VideoSupport, 0, 0, d3d11SDKVersion, uintptr(unsafe.Pointer(&dev)), 0, 0); failed(uint32(hr)) {
			return
		}
		defer mfRelease(dev)
		vd := mfQuery(dev, &iidD3D11VideoDevice)
		if vd == 0 {
			return
		}
		profiles := map[windows.GUID]bool{}
		for i := range mfCall(vd, videoProfileCount) {
			var g windows.GUID
			if !failed(mfCall(vd, videoProfile, uintptr(i), uintptr(unsafe.Pointer(&g)))) {
				profiles[g] = true
			}
		}
		mfRelease(vd)
		mt := mfQuery(dev, &iidD3D10Multithread)
		if mt == 0 {
			return
		}
		mfCall(mt, multithreadSetProtect, 1)
		mfRelease(mt)
		var token uint32
		var mgr uintptr
		if hr, _, _ := mfCreateDXGIDeviceManager.Call(uintptr(unsafe.Pointer(&token)), uintptr(unsafe.Pointer(&mgr))); failed(uint32(hr)) {
			return
		}
		if failed(mfCall(mgr, managerResetDevice, dev, uintptr(token))) {
			mfRelease(mgr)
			return
		}
		mf.manager, mf.profiles = mgr, profiles
	})
	return mf.manager
}

type mfAccelerator struct{}

func videoAccelerator() video.Accelerator {
	if !loadMF() || mfD3DManager() == 0 && !mfSoftware {
		return nil
	}
	return mfAccelerator{}
}

func (mfAccelerator) Decodes(c media.Codec, profile int) bool {
	g, ok := d3dProfile(c, profile)
	return ok && mf.codecs[c] && (mf.profiles[g] || mfSoftware)
}

func (mfAccelerator) Decoder(t *media.Track) (video.HWDecoder, error) {
	sub, ok := mfSubtypes[t.Codec]
	if !ok || !mf.codecs[t.Codec] {
		return nil, errHWVideo
	}
	profile, ok := d3dProfile(t.Codec, video.TrackProfile(t))
	if !ok {
		return nil, errHWVideo
	}
	d := &mfDecoder{codec: t.Codec, sub: sub, profile: profile, width: t.Width, height: t.Height, fresh: true,
		sps: map[int]h264.SPSInfo{}, pps: map[int]int{}, pending: map[int]mfPicture{}}
	if err := d.configure(t.Private); err != nil {
		return nil, err
	}
	th, err := newMFThread()
	if err != nil {
		return nil, err
	}
	d.th = th
	th.run(func() { err = d.open() })
	if err != nil {
		d.Close()
		return nil, err
	}
	return d, nil
}

// mfDecoder is a video.HWDecoder of a Media Foundation decoder MFT on
// D3D11 (in the MFT's own software where mfSoftware lets it).
// Each input sample's time is its frame's tag, which the MFT gives the
// picture it decodes, as Chrome's DXVAVideoDecodeAccelerator has it carry
// the bitstream buffer's id.
type mfDecoder struct {
	th       *mfThread
	codec    media.Codec
	sub      windows.GUID
	profile  windows.GUID // D3D11's
	act, tr  uintptr
	d3d      bool
	provides bool
	outSize  uint32
	outAlign uint32
	format   mfFormat

	width, height int
	// nalLen is the size of the length of the samples' NAL units, 0 for
	// Annex B; params is the track's parameter sets in Annex B (AV1's
	// configuration OBUs), which go before the first sample after open or
	// Reset and before each key frame.
	nalLen int
	params []byte
	deep   bool // the stream is 10-bit
	fresh  bool
	// drained is set after a drain, which the next input restarts.
	drained bool
	sps     map[int]h264.SPSInfo
	pps     map[int]int // SPS id of each PPS
	pending map[int]mfPicture
	in      []byte
	pics    []video.HWPicture
	mem     [][]byte
	err     error
}

// mfPicture is what the stream says of the picture of a frame: its size
// and colour, where w is 0 for those of the MFT's output type.
type mfPicture struct {
	w, h   int
	colour h264.Colour
}

// mfFormat is the MFT's output type.
type mfFormat struct {
	depth  int
	w, h   int
	stride int
	aw, ah int // the minimum display aperture's size
	colour h264.Colour
}

// configure takes the track's codec configuration.
func (d *mfDecoder) configure(p []byte) error {
	if len(p) == 0 {
		return nil
	}
	switch d.codec {
	case media.H264:
		if len(p) < 7 || p[0] != 1 || p[4]&3 == 2 {
			return errHWVideo
		}
		if pr := p[1]; pr != 66 && pr != 77 && pr != 100 {
			return errHWVideo
		}
		d.nalLen = int(p[4]&3) + 1
		r := p[5:]
		for set := range 2 {
			if len(r) == 0 {
				return errHWVideo
			}
			n := int(r[0])
			if set == 0 {
				n &= 31
			}
			var err error
			if r, err = d.paramSets(r[1:], n); err != nil {
				return err
			}
		}
		return d.scan(d.params, -1)
	case media.HEVC:
		if len(p) < 23 || p[0] != 1 || p[21]&3 == 2 {
			return errHWVideo
		}
		if pr := p[1] & 31; pr != 1 && pr != 2 || p[16]&3 != 1 || p[17]&7 != 0 && p[17]&7 != 2 {
			return errHWVideo
		}
		d.deep = p[17]&7 == 2
		d.nalLen = int(p[21]&3) + 1
		r := p[23:]
		for range int(p[22]) {
			if len(r) < 3 {
				return errHWVideo
			}
			var err error
			if r, err = d.paramSets(r[3:], int(binary.BigEndian.Uint16(r[1:]))); err != nil {
				return err
			}
		}
	case media.AV1:
		if len(p) < 4 || p[0] != 0x81 || p[1]>>5 != 0 || p[2]&0x30 != 0 {
			return errHWVideo
		}
		d.deep = p[2]&0x40 != 0
		d.params = p[4:]
	}
	return nil
}

// paramSets appends the n length-prefixed parameter sets at the start of
// r to params, and is the rest of r.
func (d *mfDecoder) paramSets(r []byte, n int) ([]byte, error) {
	for range n {
		if len(r) < 2 {
			return nil, errHWVideo
		}
		l := int(binary.BigEndian.Uint16(r))
		if l == 0 || l > len(r)-2 {
			return nil, errHWVideo
		}
		d.params = append(append(d.params, 0, 0, 0, 1), r[2:2+l]...)
		r = r[2+l:]
	}
	return r, nil
}

func (d *mfDecoder) open() error {
	acts := mfDecoders(&d.sub)
	manager := mfD3DManager()
	err := error(errHWVideo)
	for _, a := range acts {
		if d.act == 0 {
			if manager != 0 && mf.profiles[d.profile] {
				err = d.start(a, manager)
			}
			if err != nil && mfSoftware {
				err = d.start(a, 0)
			}
			if err == nil {
				d.act = a
				continue
			}
		}
		mfRelease(a)
	}
	return err
}

// start makes the transform of act and sets it up, on manager's device
// unless it is 0.
func (d *mfDecoder) start(act, manager uintptr) error {
	if hr := mfCall(act, activateObject, uintptr(unsafe.Pointer(&iidMFTransform)), uintptr(unsafe.Pointer(&d.tr))); failed(hr) {
		d.tr = 0
		return mfErr("ActivateObject", hr)
	}
	if err := d.setup(manager); err != nil {
		mfRelease(d.tr)
		d.tr = 0
		mfCall(act, activateShutdown)
		return err
	}
	return nil
}

func (d *mfDecoder) setup(manager uintptr) error {
	d.d3d = false
	if manager != 0 {
		var attrs uintptr
		if failed(mfCall(d.tr, mftGetAttributes, uintptr(unsafe.Pointer(&attrs)))) || attrs == 0 {
			return errHWVideo
		}
		var aware uint32
		mfCall(attrs, attrGetUINT32, uintptr(unsafe.Pointer(&mfSAD3D11Aware)), uintptr(unsafe.Pointer(&aware)))
		mfRelease(attrs)
		if aware == 0 {
			return errHWVideo
		}
		if hr := mfCall(d.tr, mftProcessMessage, mftSetD3DManager, manager); failed(hr) {
			return mfErr("MFT_MESSAGE_SET_D3D_MANAGER", hr)
		}
		d.d3d = true
	}
	var in uintptr
	if hr, _, _ := mfCreateMediaType.Call(uintptr(unsafe.Pointer(&in))); failed(uint32(hr)) {
		return mfErr("MFCreateMediaType", uint32(hr))
	}
	mfCall(in, attrSetGUID, uintptr(unsafe.Pointer(&mfMTMajorType)), uintptr(unsafe.Pointer(&mfVideo)))
	mfCall(in, attrSetGUID, uintptr(unsafe.Pointer(&mfMTSubtype)), uintptr(unsafe.Pointer(&d.sub)))
	mfCall(in, attrSetUINT32, uintptr(unsafe.Pointer(&mfMTInterlaceMode)), mfInterlaceMixed)
	if d.width > 0 && d.height > 0 {
		mfCall(in, attrSetUINT64, uintptr(unsafe.Pointer(&mfMTFrameSize)), uintptr(d.width)<<32|uintptr(d.height))
	}
	hr := mfCall(d.tr, mftSetInputType, 0, in, 0)
	mfRelease(in)
	if failed(hr) {
		return mfErr("SetInputType", hr)
	}
	if err := d.setOutputType(); err != nil {
		return err
	}
	if hr := mfCall(d.tr, mftProcessMessage, mftBeginStreaming, 0); failed(hr) {
		return mfErr("MFT_MESSAGE_NOTIFY_BEGIN_STREAMING", hr)
	}
	if hr := mfCall(d.tr, mftProcessMessage, mftStartOfStream, 0); failed(hr) {
		return mfErr("MFT_MESSAGE_NOTIFY_START_OF_STREAM", hr)
	}
	return nil
}

// setOutputType sets the first output type the MFT offers whose samples
// are NV12, or P010 for a codec with 10-bit profiles, and takes its
// stream's sample sizes.
func (d *mfDecoder) setOutputType() error {
	for i := 0; ; i++ {
		var t uintptr
		hr := mfCall(d.tr, mftGetOutputAvailableType, 0, uintptr(i), uintptr(unsafe.Pointer(&t)))
		if hr == mfENoMoreTypes {
			return fmt.Errorf("%w: no NV12 or P010 output", errHWVideo)
		}
		if failed(hr) {
			return mfErr("GetOutputAvailableType", hr)
		}
		var sub windows.GUID
		depth := 0
		if !failed(mfCall(t, attrGetGUID, uintptr(unsafe.Pointer(&mfMTSubtype)), uintptr(unsafe.Pointer(&sub)))) {
			switch {
			case sub == mfNV12 && !d.deep:
				depth = 8
			case sub == mfP010 && d.codec != media.H264:
				depth = 10
			}
		}
		if depth == 0 {
			mfRelease(t)
			continue
		}
		hr = mfCall(d.tr, mftSetOutputType, 0, t, 0)
		if failed(hr) {
			mfRelease(t)
			return mfErr("SetOutputType", hr)
		}
		d.format = mfReadFormat(t, depth)
		mfRelease(t)
		break
	}
	var info mftOutputStreamInfo
	if hr := mfCall(d.tr, mftGetOutputStreamInfo, 0, uintptr(unsafe.Pointer(&info))); failed(hr) {
		return mfErr("GetOutputStreamInfo", hr)
	}
	d.provides = info.flags&(mftProvidesSamples|mftCanProvideSamples) != 0
	if !d.provides && info.size == 0 {
		return fmt.Errorf("%w: no output sample size", errHWVideo)
	}
	d.outSize, d.outAlign = info.size, info.alignment
	return nil
}

func mfReadFormat(t uintptr, depth int) mfFormat {
	f := mfFormat{depth: depth}
	var size uint64
	if !failed(mfCall(t, attrGetUINT64, uintptr(unsafe.Pointer(&mfMTFrameSize)), uintptr(unsafe.Pointer(&size)))) {
		f.w, f.h = int(size>>32), int(uint32(size))
	}
	var stride uint32
	if !failed(mfCall(t, attrGetUINT32, uintptr(unsafe.Pointer(&mfMTDefaultStride)), uintptr(unsafe.Pointer(&stride)))) {
		f.stride = int(int32(stride))
	}
	// MFVideoArea: two MFOffsets, then the area's SIZE.
	var area [4]int32
	var n uint32
	if !failed(mfCall(t, attrGetBlob, uintptr(unsafe.Pointer(&mfMTAperture)), uintptr(unsafe.Pointer(&area)), 16, uintptr(unsafe.Pointer(&n)))) && n == 16 {
		f.aw, f.ah = int(area[2]), int(area[3])
	} else {
		f.aw, f.ah = f.w, f.h
	}
	f.colour = mfColour(t)
	return f
}

// mfColour is the colour description of a media type in the codes of
// ISO/IEC 23091-2, unspecified for what it does not give.
func mfColour(t uintptr) h264.Colour {
	get := func(key *windows.GUID, codes []int) int {
		var v uint32
		if failed(mfCall(t, attrGetUINT32, uintptr(unsafe.Pointer(key)), uintptr(unsafe.Pointer(&v)))) || int(v) >= len(codes) || codes[v] == 0 {
			return 2
		}
		return codes[v]
	}
	var r uint32
	mfCall(t, attrGetUINT32, uintptr(unsafe.Pointer(&mfMTNominalRange)), uintptr(unsafe.Pointer(&r)))
	return h264.Colour{
		Primaries: get(&mfMTPrimaries, []int{2: 1, 3: 4, 4: 5, 5: 6, 6: 7, 7: 22, 8: 6, 9: 9, 10: 10, 11: 11}),
		Transfer:  get(&mfMTTransfer, []int{1: 8, 4: 4, 5: 1, 6: 7, 7: 13, 8: 5, 9: 9, 10: 10, 13: 14, 14: 17, 15: 16, 16: 18}),
		Matrix:    get(&mfMTMatrix, []int{1: 1, 2: 6, 3: 7, 4: 9, 5: 9}),
		FullRange: r == 1,
	}
}

func (d *mfDecoder) Decode(data []byte, tag int, pts media.Time) error {
	var err error
	d.th.run(func() { err = d.decode(data, tag) })
	return err
}

func (d *mfDecoder) decode(data []byte, tag int) error {
	d.pics = d.pics[:0]
	if d.err != nil {
		return d.err
	}
	au, err := d.input(data)
	if err != nil || len(au) == 0 {
		return err
	}
	if d.codec == media.H264 {
		if err := d.scan(au, tag); err != nil {
			return err
		}
	} else {
		d.pending[tag] = mfPicture{}
	}
	d.fresh = false
	sample, err := mfInputSample(au, tag)
	if err != nil {
		return err
	}
	defer mfRelease(sample)
	if d.drained {
		mfCall(d.tr, mftProcessMessage, mftStartOfStream, 0)
		d.drained = false
	}
	hr := mfCall(d.tr, mftProcessInput, 0, sample, 0)
	if hr == mfENotAccepting {
		if err := d.output(); err != nil {
			return err
		}
		hr = mfCall(d.tr, mftProcessInput, 0, sample, 0)
	}
	if failed(hr) {
		return mfErr("ProcessInput", hr)
	}
	return d.output()
}

// input is a sample as the MFT takes it: H.264 and HEVC in Annex B, with
// the track's parameter sets after the access unit delimiter of each key
// frame, as Chrome's MP4StreamParser hands avc1 and hvc1 samples on, and
// of the first sample after open or Reset.
func (d *mfDecoder) input(data []byte) ([]byte, error) {
	if d.codec != media.H264 && d.codec != media.HEVC || d.nalLen == 0 {
		if d.fresh && len(d.params) > 0 {
			d.in = append(append(d.in[:0], d.params...), data...)
			return d.in, nil
		}
		return data, nil
	}
	out := d.in[:0]
	at, key := -1, false
	for r := data; len(r) > 0; {
		if len(r) < d.nalLen {
			return nil, errHWVideo
		}
		l := 0
		for _, c := range r[:d.nalLen] {
			l = l<<8 | int(c)
		}
		r = r[d.nalLen:]
		if l > len(r) || l == 0 && d.nalLen != 4 {
			return nil, errHWVideo
		}
		nal := r[:l]
		r = r[l:]
		if l == 0 {
			continue
		}
		var aud bool
		if d.codec == media.H264 {
			t := nal[0] & 31
			aud, key = t == 9, key || t == 5
		} else {
			t := nal[0] >> 1 & 63
			aud, key = t == 35, key || t >= 16 && t <= 23
		}
		if at < 0 && !aud {
			at = len(out)
		}
		out = append(append(out, 0, 0, 0, 1), nal...)
	}
	if at < 0 {
		at = len(out)
	}
	if d.fresh || key {
		out = slices.Insert(out, at, d.params...)
	}
	d.in = out
	return out, nil
}

// scan takes the parameter sets of H.264 access unit au and notes the
// size and colour of the picture of its first slice as frame tag's.
func (d *mfDecoder) scan(au []byte, tag int) error {
	first := true
	for nal := range mfNALs(au) {
		switch nal[0] & 31 {
		case 7:
			s, ok := h264.ParseSPS(nal)
			if !ok {
				return errHWVideo
			}
			if s.Profile != 66 && s.Profile != 77 && s.Profile != 100 || s.ChromaFormat != 1 || s.BitDepth != 8 {
				return fmt.Errorf("%w: H.264 profile %d, chroma format %d, depth %d", errHWVideo, s.Profile, s.ChromaFormat, s.BitDepth)
			}
			d.sps[s.ID] = s
		case 8:
			v, ok := mfExpGolomb(nal, 2)
			if !ok || v[0] > 255 {
				return errHWVideo
			}
			d.pps[v[0]] = v[1]
		case 1, 5:
			if !first || tag < 0 {
				continue
			}
			first = false
			v, ok := mfExpGolomb(nal, 3)
			if !ok {
				return errHWVideo
			}
			id, ok := d.pps[v[2]]
			s, ok2 := d.sps[id]
			if !ok || !ok2 {
				return errHWVideo
			}
			d.pending[tag] = mfPicture{w: s.Width, h: s.Height, colour: s.Colour}
		}
	}
	return nil
}

// mfNALs is the NAL units of Annex B stream b.
func mfNALs(b []byte) func(func([]byte) bool) {
	return func(yield func([]byte) bool) {
		start := -1
		emit := func(end int) bool {
			nal := b[start:end]
			for len(nal) > 0 && nal[len(nal)-1] == 0 {
				nal = nal[:len(nal)-1]
			}
			return len(nal) == 0 || yield(nal)
		}
		for i := 0; i+2 < len(b); i++ {
			if b[i] != 0 || b[i+1] != 0 || b[i+2] != 1 {
				continue
			}
			if start >= 0 && !emit(i) {
				return
			}
			start = i + 3
			i += 2
		}
		if start >= 0 {
			emit(len(b))
		}
	}
}

// mfExpGolomb is the first n ue(v) codes of NAL unit nal's payload.
func mfExpGolomb(nal []byte, n int) ([3]int, bool) {
	var v [3]int
	var buf [32]byte
	m, zeros := 0, 0
	for _, c := range nal[1:] {
		if m == len(buf) {
			break
		}
		if zeros >= 2 && c == 3 {
			zeros = 0
			continue
		}
		if c == 0 {
			zeros++
		} else {
			zeros = 0
		}
		buf[m] = c
		m++
	}
	pos := 0
	bit := func() (int, bool) {
		if pos >= m*8 {
			return 0, false
		}
		b := int(buf[pos>>3]>>(7-pos&7)) & 1
		pos++
		return b, true
	}
	for i := range n {
		lead := 0
		for {
			b, ok := bit()
			if !ok || lead > 30 {
				return v, false
			}
			if b == 1 {
				break
			}
			lead++
		}
		x := 0
		for range lead {
			b, ok := bit()
			if !ok {
				return v, false
			}
			x = x<<1 | b
		}
		v[i] = x + 1<<lead - 1
	}
	return v, true
}

func mfInputSample(b []byte, tag int) (uintptr, error) {
	var buf uintptr
	if hr, _, _ := mfCreateMemoryBuffer.Call(uintptr(len(b)), uintptr(unsafe.Pointer(&buf))); failed(uint32(hr)) {
		return 0, mfErr("MFCreateMemoryBuffer", uint32(hr))
	}
	defer mfRelease(buf)
	var p *byte
	if hr := mfCall(buf, bufferLock, uintptr(unsafe.Pointer(&p)), 0, 0); failed(hr) {
		return 0, mfErr("IMFMediaBuffer.Lock", hr)
	}
	copy(unsafe.Slice(p, len(b)), b)
	mfCall(buf, bufferUnlock)
	mfCall(buf, bufferSetCurrentLength, uintptr(len(b)))
	var s uintptr
	if hr, _, _ := mfCreateSample.Call(uintptr(unsafe.Pointer(&s))); failed(uint32(hr)) {
		return 0, mfErr("MFCreateSample", uint32(hr))
	}
	if hr := mfCall(s, sampleAddBuffer, buf); failed(hr) {
		mfRelease(s)
		return 0, mfErr("IMFSample.AddBuffer", hr)
	}
	mfCall(s, sampleSetTime, uintptr(tag))
	return s, nil
}

// output takes the pictures the MFT completes until it needs input.
func (d *mfDecoder) output() error {
	for idle := 0; idle < 64; idle++ {
		buf := mftOutputDataBuffer{}
		if !d.provides {
			s, err := d.outputSample()
			if err != nil {
				return err
			}
			buf.sample = s
		}
		var status uint32
		hr := mfCall(d.tr, mftProcessOutput, 0, 1, uintptr(unsafe.Pointer(&buf)), uintptr(unsafe.Pointer(&status)))
		mfRelease(buf.events)
		var err error
		switch {
		case hr == mfENeedMoreInput:
			mfRelease(buf.sample)
			return nil
		case hr == mfEStreamChange:
			err = d.setOutputType()
		case failed(hr):
			err = mfErr("ProcessOutput", hr)
		case buf.sample != 0 && buf.status&mftNoSample != mftNoSample:
			err = d.take(buf.sample)
			idle = 0
		}
		mfRelease(buf.sample)
		if err != nil {
			return err
		}
	}
	return fmt.Errorf("%w: ProcessOutput gives nothing", errHWVideo)
}

// outputSample is a sample for the MFT to put a picture in, where it does
// not provide them. The Microsoft H.264 decoder fails to output in one it
// output in before.
func (d *mfDecoder) outputSample() (uintptr, error) {
	var buf uintptr
	var hr uintptr
	if d.outAlign > 1 {
		hr, _, _ = mfCreateAlignedMemoryBuffer.Call(uintptr(d.outSize), uintptr(d.outAlign-1), uintptr(unsafe.Pointer(&buf)))
	} else {
		hr, _, _ = mfCreateMemoryBuffer.Call(uintptr(d.outSize), uintptr(unsafe.Pointer(&buf)))
	}
	if failed(uint32(hr)) {
		return 0, mfErr("MFCreateMemoryBuffer", uint32(hr))
	}
	defer mfRelease(buf)
	var s uintptr
	if hr, _, _ := mfCreateSample.Call(uintptr(unsafe.Pointer(&s))); failed(uint32(hr)) {
		return 0, mfErr("MFCreateSample", uint32(hr))
	}
	if hr := mfCall(s, sampleAddBuffer, buf); failed(hr) {
		mfRelease(s)
		return 0, mfErr("IMFSample.AddBuffer", hr)
	}
	return s, nil
}

// take reads the picture of output sample s back into memory of the
// decoder's: the picture's size from the top-left of the MFT's surface.
func (d *mfDecoder) take(s uintptr) error {
	var t int64
	if hr := mfCall(s, sampleGetTime, uintptr(unsafe.Pointer(&t))); failed(hr) {
		return mfErr("IMFSample.GetSampleTime", hr)
	}
	tag := int(t)
	p, ok := d.pending[tag]
	if !ok {
		return fmt.Errorf("%w: picture of no frame (%d)", errHWVideo, t)
	}
	delete(d.pending, tag)
	d.prune(tag)
	f := &d.format
	if p.w == 0 {
		p = mfPicture{w: f.aw, h: f.ah, colour: f.colour}
	}
	if p.w <= 0 || p.h <= 0 || p.w > f.w || p.h > f.h {
		return fmt.Errorf("%w: %dx%d picture in %dx%d output", errHWVideo, p.w, p.h, f.w, f.h)
	}
	var buf uintptr
	if hr := mfCall(s, sampleToContiguous, uintptr(unsafe.Pointer(&buf))); failed(hr) {
		return mfErr("IMFSample.ConvertToContiguousBuffer", hr)
	}
	defer mfRelease(buf)
	// A D3D11 surface's chroma follows its texture's rows, which may be
	// more than the output type's.
	planeH := f.h
	if dx := mfQuery(buf, &iidMFDXGIBuffer); dx != 0 {
		var tex uintptr
		hr := mfCall(dx, dxgiBufferGetResource, uintptr(unsafe.Pointer(&iidD3D11Texture2D)), uintptr(unsafe.Pointer(&tex)))
		mfRelease(dx)
		if failed(hr) {
			return mfErr("IMFDXGIBuffer.GetResource", hr)
		}
		var desc d3d11Texture2DDesc
		mfCall(tex, textureGetDesc, uintptr(unsafe.Pointer(&desc)))
		mfRelease(tex)
		planeH = int(desc.height)
	}
	var start, scan0 *byte
	var pitch int32
	var length uint32
	if b2 := mfQuery(buf, &iidMF2DBuffer2); b2 != 0 {
		defer mfRelease(b2)
		if hr := mfCall(b2, buffer2DLockSize, mf2DLockRead, uintptr(unsafe.Pointer(&scan0)), uintptr(unsafe.Pointer(&pitch)),
			uintptr(unsafe.Pointer(&start)), uintptr(unsafe.Pointer(&length))); failed(hr) {
			return mfErr("IMF2DBuffer2.Lock2DSize", hr)
		}
		defer mfCall(b2, buffer2DUnlock)
	} else {
		if hr := mfCall(buf, bufferLock, uintptr(unsafe.Pointer(&start)), 0, uintptr(unsafe.Pointer(&length))); failed(hr) {
			return mfErr("IMFMediaBuffer.Lock", hr)
		}
		defer mfCall(buf, bufferUnlock)
		scan0 = start
		pitch = int32(f.stride)
		if pitch == 0 {
			pitch = int32(f.w * (f.depth + 7) / 8)
		}
	}
	bps := (f.depth + 7) / 8
	yRow, cRow, ch := p.w*bps, (p.w+1)/2*2*bps, (p.h+1)/2
	off, pt := int(uintptr(unsafe.Pointer(scan0))-uintptr(unsafe.Pointer(start))), int(pitch)
	if start == nil || pt < max(yRow, cRow) || p.h > planeH || off < 0 || off+pt*(planeH+ch-1)+cRow > int(length) {
		return fmt.Errorf("%w: %dx%d picture in a %d-byte buffer of pitch %d", errHWVideo, p.w, p.h, length, pitch)
	}
	src := unsafe.Slice(start, length)
	i := len(d.pics)
	if i == len(d.mem) {
		d.mem = append(d.mem, nil)
	}
	m := d.mem[i]
	if need := yRow*p.h + cRow*ch; cap(m) < need {
		m = make([]byte, need)
	} else {
		m = m[:need]
	}
	d.mem[i] = m
	for r := range p.h {
		copy(m[r*yRow:(r+1)*yRow], src[off+r*pt:])
	}
	uv, base := m[yRow*p.h:], off+pt*planeH
	for r := range ch {
		copy(uv[r*cRow:(r+1)*cRow], src[base+r*pt:])
	}
	d.pics = append(d.pics, video.HWPicture{Y: m[:yRow*p.h], U: uv, YStride: yRow, CStride: cRow, W: p.w, H: p.h,
		Chroma: 1, Depth: f.depth, MSB: f.depth > 8, Tag: tag, Colour: p.colour})
	return nil
}

// prune forgets frames decoded long before tag, whose pictures the MFT
// dropped.
func (d *mfDecoder) prune(tag int) {
	if len(d.pending) < 512 {
		return
	}
	for t := range d.pending {
		if t < tag-256 {
			delete(d.pending, t)
		}
	}
}

func (d *mfDecoder) Flush() error {
	var err error
	d.th.run(func() {
		d.pics = d.pics[:0]
		if d.err != nil {
			err = d.err
			return
		}
		mfCall(d.tr, mftProcessMessage, mftEndOfStream, 0)
		if hr := mfCall(d.tr, mftProcessMessage, mftDrain, 0); failed(hr) {
			err = mfErr("MFT_MESSAGE_COMMAND_DRAIN", hr)
			return
		}
		d.drained = true
		err = d.output()
		clear(d.pending)
	})
	return err
}

func (d *mfDecoder) Pictures() int                 { return len(d.pics) }
func (d *mfDecoder) Picture(i int) video.HWPicture { return d.pics[i] }

func (d *mfDecoder) Reset() {
	d.th.run(func() {
		d.pics = d.pics[:0]
		clear(d.pending)
		d.fresh = true
		if hr := mfCall(d.tr, mftProcessMessage, mftFlush, 0); failed(hr) {
			d.err = mfErr("MFT_MESSAGE_COMMAND_FLUSH", hr)
		}
	})
}

func (d *mfDecoder) Close() {
	if d.th == nil {
		return
	}
	d.th.run(func() {
		if d.tr != 0 {
			mfCall(d.tr, mftProcessMessage, mftEndStreaming, 0)
			mfRelease(d.tr)
			d.tr = 0
		}
		if d.act != 0 {
			mfCall(d.act, activateShutdown)
			mfRelease(d.act)
			d.act = 0
		}
	})
	d.th.stop()
	d.th = nil
	d.pics, d.mem = nil, nil
}
