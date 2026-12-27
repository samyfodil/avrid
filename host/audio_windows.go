package host

import (
	"errors"
	"fmt"
	"math/bits"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/samyfodil/avrid/audio"
)

var (
	avrt                            = windows.NewLazySystemDLL("avrt.dll")
	avSetMmThreadCharacteristics    = avrt.NewProc("AvSetMmThreadCharacteristicsW")
	avSetMmThreadPriority           = avrt.NewProc("AvSetMmThreadPriority")
	avRevertMmThreadCharacteristics = avrt.NewProc("AvRevertMmThreadCharacteristics")
	queryPerformanceCounter         = kernel32.NewProc("QueryPerformanceCounter")
	queryPerformanceFrequency       = kernel32.NewProc("QueryPerformanceFrequency")

	clsidMMDeviceEnumerator = mfGUID(0xbcde0395, 0xe52f, 0x467c, [8]byte{0x8e, 0x3d, 0xc4, 0x57, 0x92, 0x91, 0x69, 0x2e})
	iidIMMDeviceEnumerator  = mfGUID(0xa95664d2, 0x9614, 0x4f35, [8]byte{0xa7, 0x46, 0xde, 0x8d, 0xb6, 0x36, 0x17, 0xe6})
	iidIAudioClient         = mfGUID(0x1cb9ad4c, 0xdbfa, 0x4c32, [8]byte{0xb1, 0x78, 0xc2, 0xf5, 0x68, 0xa7, 0x03, 0xb2})
	iidIAudioClient3        = mfGUID(0x7ed4ee07, 0x8e67, 0x4cd4, [8]byte{0x8c, 0x1a, 0x2b, 0x7a, 0x59, 0x87, 0xad, 0x42})
	iidIAudioRenderClient   = mfGUID(0xf294acfc, 0x3146, 0x4483, [8]byte{0xa7, 0xbf, 0xad, 0xdc, 0xa7, 0xc2, 0x60, 0xe2})
	iidIAudioClock          = mfGUID(0xcd63314f, 0x3fba, 0x4a1b, [8]byte{0x81, 0x2c, 0xef, 0x96, 0x35, 0x87, 0x28, 0xe7})
	ksSubtypePCM            = mfGUID(1, 0, 0x10, [8]byte{0x80, 0, 0, 0xaa, 0, 0x38, 0x9b, 0x71})
	ksSubtypeFloat          = mfGUID(3, 0, 0x10, [8]byte{0x80, 0, 0, 0xaa, 0, 0x38, 0x9b, 0x71})

	wasapiProAudio = windows.StringToUTF16Ptr("Pro Audio")

	errNoAudioOutput = errors.New("wasapi: no audio output")
)

const (
	enumGetDefaultAudioEndpoint = 4
	deviceActivate              = 3
	deviceGetState              = 6

	clientInitialize                   = 3
	clientGetBufferSize                = 4
	clientGetCurrentPadding            = 6
	clientIsFormatSupported            = 7
	clientGetMixFormat                 = 8
	clientGetDevicePeriod              = 9
	clientStart                        = 10
	clientStop                         = 11
	clientReset                        = 12
	clientSetEventHandle               = 13
	clientGetService                   = 14
	client3GetSharedModeEnginePeriod   = 18
	client3InitializeSharedAudioStream = 20
	renderGetBuffer                    = 3
	renderReleaseBuffer                = 4
	clockGetFrequency                  = 3
	clockGetPosition                   = 4

	eRender            = 0
	eConsole           = 0
	deviceStateActive  = 1
	waveFormatPCM      = 1
	waveFormatFloat    = 3
	waveFormatExtended = 0xfffe

	streamFlagsEventCallback     = 0x00040000
	streamFlagsSRCDefaultQuality = 0x08000000
	streamFlagsAutoConvertPCM    = 0x80000000
	bufferFlagsSilent            = 2

	hrNotFound           = 0x80070490
	avrtPriorityCritical = 2

	// wasapiWatch is how many milliseconds the render loop waits for the
	// engine before it asks the client whether its device is still there.
	wasapiWatch = 500
)

// waveFormatExtensible is WAVEFORMATEXTENSIBLE.
type waveFormatExtensible struct {
	formatTag, channels           uint16
	samplesPerSec, avgBytesPerSec uint32
	blockAlign, bitsPerSample     uint16
	size, validBitsPerSample      uint16
	channelMask                   uint32
	subFormat                     windows.GUID
}

// extensible is CoreAudioUtil::WaveFormatWrapper::IsExtensible.
func (f *waveFormatExtensible) extensible() bool {
	return f.formatTag == waveFormatExtended && f.size >= 22
}

func wasapiErr(what string, hr uint32) error { return fmt.Errorf("wasapi: %s %#x", what, hr) }

func audioDevice() audio.Device {
	// 32-bit Windows takes REFERENCE_TIME arguments in two words.
	if unsafe.Sizeof(uintptr(0)) != 8 {
		return nil
	}
	return wasapiDevice{}
}

type wasapiDevice struct{}

func (wasapiDevice) Preferred() (p audio.Params, err error) {
	err = onMTA(func() error {
		client, err := wasapiClient()
		if err != nil {
			return err
		}
		defer mfRelease(client)
		p, err = wasapiPreferred(client)
		return err
	})
	return p, err
}

func (wasapiDevice) Open(p audio.Params, r audio.Renderer) (audio.Stream, error) {
	s, err := openWASAPI(p, r, wasapiClient)
	if err != nil {
		return nil, err
	}
	return s, nil
}

// onMTA runs f on an OS thread of its own in COM's multithreaded
// apartment, where Chrome's audio thread is.
func onMTA(f func() error) error {
	done := make(chan error)
	go func() {
		// Never unlocked: the thread ends with the goroutine.
		runtime.LockOSThread()
		if hr, _, _ := coInitializeEx.Call(0, coinitMultithreaded); failed(uint32(hr)) {
			done <- wasapiErr("CoInitializeEx", uint32(hr))
			return
		}
		defer coUninitialize.Call()
		done <- f()
	}()
	return <-done
}

// wasapiClient is an IAudioClient on the default render endpoint, as
// CoreAudioUtil::CreateClient makes it for eRender and eConsole.
func wasapiClient() (uintptr, error) {
	var enum uintptr
	if hr, _, _ := coCreateInstance.Call(uintptr(unsafe.Pointer(&clsidMMDeviceEnumerator)), 0, clsctxInproc, uintptr(unsafe.Pointer(&iidIMMDeviceEnumerator)), uintptr(unsafe.Pointer(&enum))); failed(uint32(hr)) {
		return 0, wasapiErr("CoCreateInstance(MMDeviceEnumerator)", uint32(hr))
	}
	defer mfRelease(enum)
	var dev uintptr
	if hr := mfCall(enum, enumGetDefaultAudioEndpoint, eRender, eConsole, uintptr(unsafe.Pointer(&dev))); failed(hr) {
		if hr == hrNotFound {
			return 0, errNoAudioOutput
		}
		return 0, wasapiErr("GetDefaultAudioEndpoint", hr)
	}
	defer mfRelease(dev)
	var state uint32
	if hr := mfCall(dev, deviceGetState, uintptr(unsafe.Pointer(&state))); failed(hr) || state&deviceStateActive == 0 {
		return 0, errNoAudioOutput
	}
	var client uintptr
	if hr := mfCall(dev, deviceActivate, uintptr(unsafe.Pointer(&iidIAudioClient)), clsctxInproc, 0, uintptr(unsafe.Pointer(&client))); failed(hr) {
		return 0, wasapiErr("IMMDevice::Activate", hr)
	}
	return client, nil
}

// wasapiMixFormat is the client's shared-mode mix format, as
// CoreAudioUtil::GetSharedModeMixFormat copies it.
func wasapiMixFormat(client uintptr) (waveFormatExtensible, error) {
	var f waveFormatExtensible
	var p unsafe.Pointer
	if hr := mfCall(client, clientGetMixFormat, uintptr(unsafe.Pointer(&p))); failed(hr) {
		return f, wasapiErr("GetMixFormat", hr)
	}
	defer coTaskMemFree.Call(uintptr(p))
	n := min(18+int((*waveFormatExtensible)(p).size), int(unsafe.Sizeof(f)))
	copy(unsafe.Slice((*byte)(unsafe.Pointer(&f)), n), unsafe.Slice((*byte)(p), n))
	pcm, float := f.formatTag == waveFormatPCM, f.formatTag == waveFormatFloat
	if f.extensible() {
		pcm, float = f.subFormat == ksSubtypePCM, f.subFormat == ksSubtypeFloat
	}
	if !pcm && !float {
		return f, wasapiErr("GetMixFormat: not PCM or float", 0x88890008)
	}
	return f, nil
}

// wasapiPreferred is GetPreferredAudioParametersInternal for an output,
// without offload, which Chrome 143 has off by default.
func wasapiPreferred(client uintptr) (audio.Params, error) {
	mix, err := wasapiMixFormat(client)
	if err != nil {
		return audio.Params{}, err
	}
	p := audio.Params{Rate: int(mix.samplesPerSec), Channels: wasapiChannels(&mix)}
	if def, lo, hi, ok := wasapiEnginePeriod(client, &mix); ok {
		p.Frames, p.MinFrames, p.MaxFrames = def, lo, hi
	} else {
		period, err := wasapiDevicePeriod(client)
		if err != nil {
			return audio.Params{}, err
		}
		p.Frames = wasapiPeriodFrames(period, p.Rate)
	}
	if p.Channels == 0 || p.Rate <= 0 || p.Frames <= 0 {
		return audio.Params{}, fmt.Errorf("wasapi: unusable mix format: %d Hz, %d channels, mask %#x", mix.samplesPerSec, mix.channels, mix.channelMask)
	}
	return p, nil
}

// wasapiEnginePeriod is IAudioClient3::GetSharedModeEnginePeriod for mix:
// the default, smallest and largest periods, in frames.
func wasapiEnginePeriod(client uintptr, mix *waveFormatExtensible) (def, lo, hi int, ok bool) {
	c3 := mfQuery(client, &iidIAudioClient3)
	if c3 == 0 {
		return
	}
	defer mfRelease(c3)
	var d, f, l, h uint32
	if failed(mfCall(c3, client3GetSharedModeEnginePeriod, uintptr(unsafe.Pointer(mix)), uintptr(unsafe.Pointer(&d)), uintptr(unsafe.Pointer(&f)), uintptr(unsafe.Pointer(&l)), uintptr(unsafe.Pointer(&h)))) {
		return
	}
	return int(d), int(l), int(h), true
}

// wasapiDevicePeriod is CoreAudioUtil::GetDevicePeriod in shared mode, in
// 100 ns units.
func wasapiDevicePeriod(client uintptr) (int64, error) {
	var def, lo int64
	if hr := mfCall(client, clientGetDevicePeriod, uintptr(unsafe.Pointer(&def)), uintptr(unsafe.Pointer(&lo))); failed(hr) {
		return 0, wasapiErr("GetDevicePeriod", hr)
	}
	return def, nil
}

// wasapiPeriodFrames is the frames in a device period as
// GetPreferredAudioParametersInternal rounds them, through the
// microseconds of CoreAudioUtil::ReferenceTimeToTimeDelta.
func wasapiPeriodFrames(period int64, rate int) int {
	us := int64(0.1*float64(period) + 0.5)
	return int(float64(rate)*(float64(us)/1e6) + 0.5)
}

// wasapiChannels is the channel count GetPreferredAudioParametersInternal
// gives an output with mix format f, through GetChannelLayout, or 0 where
// Chrome has no layout for it.
func wasapiChannels(f *waveFormatExtensible) int {
	if f.extensible() {
		switch f.channelMask {
		case 0: // KSAUDIO_SPEAKER_DIRECTOUT, CHANNEL_LAYOUT_DISCRETE
			return int(f.channels)
		// The masks ChannelConfigToChannelLayout maps.
		case 0x4, 0x3, 0xb, 0x7, 0xf, 0x33, 0x107, 0x607, 0x3f, 0x60f, 0x637, 0xff, 0x63f:
			return bits.OnesCount32(f.channelMask)
		}
	}
	// GuessChannelLayout.
	switch n := int(f.channels); {
	case n >= 1 && n <= 8:
		return n
	case n == 10:
		return 6
	}
	return 0
}

// wasapiGuessMask is CoreAudioUtil's GuessChannelConfig, with no speaker
// positions past 8 channels rather than stereo's.
func wasapiGuessMask(channels int) uint32 {
	masks := [...]uint32{0, 0x4, 0x3, 0xb, 0x33, 0x607, 0x3f, 0x637, 0xff}
	if channels < len(masks) {
		return masks[channels]
	}
	return 0
}

// wasapiStream is a shared-mode, event-driven render stream, as Chrome's
// WASAPIAudioOutputStream is. One goroutine, locked to a thread in COM's
// multithreaded apartment, makes all its calls and renders between them.
type wasapiStream struct {
	p    audio.Params
	r    audio.Renderer
	mu   sync.Mutex
	cmds chan int
	// replies answers each command; Start's comes before rendering does.
	replies         chan error
	started, closed bool

	renderEvent, stopEvent windows.Handle
	waits                  [2]windows.Handle
	client, rc, clock      uintptr
	bufferFrames           uint32
	frequency              uint64
	qpcFrequency           int64
	written                uint64
	failure                error

	// What the render loop's calls write, in the heap so that the words
	// passed for them stay valid.
	padding       uint32
	data          uintptr
	position, qpc uint64
	qpcNow        int64
	mmIndex       uint32
}

const (
	wasapiStart = iota
	wasapiStop
	wasapiClose
)

func openWASAPI(p audio.Params, r audio.Renderer, client func() (uintptr, error)) (*wasapiStream, error) {
	if p.Rate < 3000 || p.Rate > 768000 || p.Channels < 1 || p.Channels > 32 || p.Frames < 1 || p.Frames > 768000 {
		return nil, fmt.Errorf("wasapi: unsupported format: %d Hz, %d channels, %d frames", p.Rate, p.Channels, p.Frames)
	}
	s := &wasapiStream{p: p, r: r, cmds: make(chan int), replies: make(chan error)}
	var err error
	if s.renderEvent, err = windows.CreateEvent(nil, 0, 0, nil); err != nil {
		return nil, err
	}
	if s.stopEvent, err = windows.CreateEvent(nil, 0, 0, nil); err != nil {
		windows.CloseHandle(s.renderEvent)
		return nil, err
	}
	s.waits = [2]windows.Handle{s.stopEvent, s.renderEvent}
	ready := make(chan error)
	go s.run(client, ready)
	if err := <-ready; err != nil {
		s.closeEvents()
		return nil, err
	}
	return s, nil
}

func (s *wasapiStream) Start() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return errors.New("wasapi: stream closed")
	}
	if s.started {
		return nil
	}
	s.cmds <- wasapiStart
	err := <-s.replies
	s.started = err == nil
	return err
}

func (s *wasapiStream) Stop() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || !s.started {
		return nil
	}
	s.started = false
	windows.SetEvent(s.stopEvent)
	s.cmds <- wasapiStop
	return <-s.replies
}

func (s *wasapiStream) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	if s.started {
		s.started = false
		windows.SetEvent(s.stopEvent)
	}
	s.cmds <- wasapiClose
	err := <-s.replies
	s.closeEvents()
	return err
}

func (s *wasapiStream) closeEvents() {
	windows.CloseHandle(s.renderEvent)
	windows.CloseHandle(s.stopEvent)
}

func (s *wasapiStream) run(client func() (uintptr, error), ready chan<- error) {
	// Never unlocked: the thread ends with the goroutine.
	runtime.LockOSThread()
	if hr, _, _ := coInitializeEx.Call(0, coinitMultithreaded); failed(uint32(hr)) {
		ready <- wasapiErr("CoInitializeEx", uint32(hr))
		return
	}
	defer coUninitialize.Call()
	if err := s.open(client); err != nil {
		s.release()
		ready <- err
		return
	}
	ready <- nil
	for c := range s.cmds {
		switch c {
		case wasapiStart:
			err := s.start()
			s.replies <- err
			if err == nil {
				s.render()
			}
		case wasapiStop:
			s.replies <- s.stop()
		case wasapiClose:
			err := s.stop()
			s.release()
			s.replies <- err
			return
		}
	}
}

// open is WASAPIAudioOutputStream::Open in shared mode, with the engine
// converting p.Rate and p.Channels where they are not the mix format's.
func (s *wasapiStream) open(client func() (uintptr, error)) error {
	c, err := client()
	if err != nil {
		return err
	}
	s.client = c
	p := s.p
	// SetupWaveFormat, with the channel mask of the endpoint where p has
	// its channels, as CoreAudioUtil::GetChannelConfig gives it.
	f := waveFormatExtensible{
		formatTag:          waveFormatExtended,
		channels:           uint16(p.Channels),
		samplesPerSec:      uint32(p.Rate),
		avgBytesPerSec:     uint32(p.Rate * 4 * p.Channels),
		blockAlign:         uint16(4 * p.Channels),
		bitsPerSample:      32,
		size:               22,
		validBitsPerSample: 32,
		channelMask:        wasapiGuessMask(p.Channels),
		subFormat:          ksSubtypeFloat,
	}
	mix, mixErr := wasapiMixFormat(c)
	native := false
	if mixErr == nil {
		mask := wasapiGuessMask(int(mix.channels))
		if mix.extensible() {
			mask = mix.channelMask
		}
		if bits.OnesCount32(mask) == p.Channels || mask == 0 && int(mix.channels) == p.Channels {
			f.channelMask = mask
		}
		if int(mix.samplesPerSec) == p.Rate && int(mix.channels) == p.Channels {
			var closest unsafe.Pointer
			native = mfCall(c, clientIsFormatSupported, 0, uintptr(unsafe.Pointer(&f)), uintptr(unsafe.Pointer(&closest))) == 0
			if closest != nil {
				coTaskMemFree.Call(uintptr(closest))
			}
		}
	}
	period, err := wasapiDevicePeriod(c)
	if err != nil {
		return err
	}
	flags := uintptr(streamFlagsEventCallback)
	if !native {
		flags |= streamFlagsAutoConvertPCM | streamFlagsSRCDefaultQuality
	}
	// CoreAudioUtil::SharedModeInitialize: IAudioClient3 at the engine's
	// smallest period where p asks for that and not the default one.
	initialized := false
	if native {
		if def, lo, _, ok := wasapiEnginePeriod(c, &mix); ok && p.Frames == lo && p.Frames != def {
			c3 := mfQuery(c, &iidIAudioClient3)
			hr := mfCall(c3, client3InitializeSharedAudioStream, flags, uintptr(p.Frames), uintptr(unsafe.Pointer(&f)), 0)
			mfRelease(c3)
			if failed(hr) {
				return wasapiErr("InitializeSharedAudioStream", hr)
			}
			initialized = true
		}
	}
	if !initialized {
		// Chrome's buffers are never longer than a device period, so the
		// engine's smallest endpoint buffer takes two of them; p's may be
		// longer, and get room for two periods more.
		var duration int64
		if pf := wasapiPeriodFrames(period, p.Rate); p.Frames > pf {
			duration = (int64(p.Frames+2*pf)*10_000_000 + int64(p.Rate) - 1) / int64(p.Rate)
		}
		if hr := mfCall(c, clientInitialize, 0, flags, uintptr(duration), 0, uintptr(unsafe.Pointer(&f)), 0); failed(hr) {
			return wasapiErr("IAudioClient::Initialize", hr)
		}
	}
	if hr := mfCall(c, clientSetEventHandle, uintptr(s.renderEvent)); failed(hr) {
		return wasapiErr("SetEventHandle", hr)
	}
	if hr := mfCall(c, clientGetBufferSize, uintptr(unsafe.Pointer(&s.bufferFrames))); failed(hr) {
		return wasapiErr("GetBufferSize", hr)
	}
	if int(s.bufferFrames) < p.Frames {
		return fmt.Errorf("wasapi: %d-frame buffers do not fit the %d-frame endpoint buffer", p.Frames, s.bufferFrames)
	}
	if hr := mfCall(c, clientGetService, uintptr(unsafe.Pointer(&iidIAudioRenderClient)), uintptr(unsafe.Pointer(&s.rc))); failed(hr) {
		return wasapiErr("GetService(IAudioRenderClient)", hr)
	}
	if hr := mfCall(c, clientGetService, uintptr(unsafe.Pointer(&iidIAudioClock)), uintptr(unsafe.Pointer(&s.clock))); failed(hr) {
		return wasapiErr("GetService(IAudioClock)", hr)
	}
	if r, _, _ := queryPerformanceFrequency.Call(uintptr(unsafe.Pointer(&s.qpcFrequency))); r == 0 || s.qpcFrequency <= 0 {
		return errors.New("wasapi: no performance counter")
	}
	return nil
}

func (s *wasapiStream) release() {
	mfRelease(s.clock)
	mfRelease(s.rc)
	mfRelease(s.client)
	s.clock, s.rc, s.client = 0, 0, 0
}

// start is WASAPIAudioOutputStream::Start's: the endpoint buffer filled
// with silence, which counts as written.
func (s *wasapiStream) start() error {
	if s.failure != nil {
		return s.failure
	}
	windows.ResetEvent(s.stopEvent)
	if hr := wasapiCall(s.client, clientGetCurrentPadding, uintptr(unsafe.Pointer(&s.padding)), 0); failed(hr) {
		return wasapiErr("GetCurrentPadding", hr)
	}
	n := uintptr(s.bufferFrames - s.padding)
	if hr := wasapiCall(s.rc, renderGetBuffer, n, uintptr(unsafe.Pointer(&s.data))); failed(hr) {
		return wasapiErr("GetBuffer", hr)
	}
	if hr := wasapiCall(s.rc, renderReleaseBuffer, n, bufferFlagsSilent); failed(hr) {
		return wasapiErr("ReleaseBuffer", hr)
	}
	s.written = uint64(s.bufferFrames)
	if hr := wasapiCall(s.clock, clockGetFrequency, uintptr(unsafe.Pointer(&s.frequency)), 0); failed(hr) || s.frequency == 0 {
		return wasapiErr("IAudioClock::GetFrequency", hr)
	}
	if hr := wasapiCall(s.client, clientStart, 0, 0); failed(hr) {
		return wasapiErr("IAudioClient::Start", hr)
	}
	return nil
}

// stop is the rest of WASAPIAudioOutputStream::Stop once the render loop
// has ended.
func (s *wasapiStream) stop() error {
	hr := wasapiCall(s.client, clientStop, 0, 0)
	if rhr := wasapiCall(s.client, clientReset, 0, 0); !failed(hr) {
		hr = rhr
	}
	if failed(hr) && s.failure == nil {
		return wasapiErr("IAudioClient::Stop", hr)
	}
	return nil
}

// render is WASAPIAudioOutputStream::Run: it renders at each of the
// engine's events until the stop event is set or the stream fails. Run
// waits on the engine without end and hears of a lost device from
// IAudioSessionEvents; this asks the client instead when the engine has
// been quiet for wasapiWatch.
func (s *wasapiStream) render() {
	if task, _, _ := syscall.SyscallN(avSetMmThreadCharacteristics.Addr(), uintptr(unsafe.Pointer(wasapiProAudio)), uintptr(unsafe.Pointer(&s.mmIndex))); task != 0 {
		syscall.SyscallN(avSetMmThreadPriority.Addr(), task, avrtPriorityCritical)
		defer syscall.SyscallN(avRevertMmThreadCharacteristics.Addr(), task)
	}
	for {
		ev, err := windows.WaitForMultipleObjects(s.waits[:], false, wasapiWatch)
		switch {
		case err != nil:
			s.fail(err)
			return
		case ev == windows.WAIT_OBJECT_0:
			return
		case ev == windows.WAIT_OBJECT_0+1:
			if err := s.renderPackets(); err != nil {
				s.fail(err)
				return
			}
		case ev == uint32(windows.WAIT_TIMEOUT):
			if hr := wasapiCall(s.client, clientGetCurrentPadding, uintptr(unsafe.Pointer(&s.padding)), 0); failed(hr) {
				s.fail(wasapiErr("GetCurrentPadding", hr))
				return
			}
		}
	}
}

func (s *wasapiStream) fail(err error) {
	wasapiCall(s.client, clientStop, 0, 0)
	s.failure = err
	s.r.Failed(err)
}

// renderPackets is WASAPIAudioOutputStream::RenderAudioFromSource in
// shared mode: as many whole buffers as the endpoint buffer has room for.
func (s *wasapiStream) renderPackets() error {
	if hr := wasapiCall(s.client, clientGetCurrentPadding, uintptr(unsafe.Pointer(&s.padding)), 0); failed(hr) {
		return wasapiErr("GetCurrentPadding", hr)
	}
	frames := uint32(s.p.Frames)
	for n := (s.bufferFrames - s.padding) / frames; n > 0; n-- {
		if hr := wasapiCall(s.rc, renderGetBuffer, uintptr(frames), uintptr(unsafe.Pointer(&s.data))); failed(hr) {
			return wasapiErr("GetBuffer", hr)
		}
		delay, at := s.delay()
		out := unsafe.Slice((*float32)(*(*unsafe.Pointer)(unsafe.Pointer(&s.data))), s.p.Frames*s.p.Channels)
		clear(out)
		s.r.Render(out, delay, at)
		if hr := wasapiCall(s.rc, renderReleaseBuffer, uintptr(frames), 0); failed(hr) {
			return wasapiErr("ReleaseBuffer", hr)
		}
		s.written += uint64(frames)
	}
	return nil
}

// delay is the time until the next frame written plays, and when that
// held, as RenderAudioFromSource has them from IAudioClock::GetPosition:
// the frames written less those played, at the performance counter time
// of the position.
func (s *wasapiStream) delay() (time.Duration, time.Time) {
	hr := wasapiCall(s.clock, clockGetPosition, uintptr(unsafe.Pointer(&s.position)), uintptr(unsafe.Pointer(&s.qpc)))
	syscall.SyscallN(queryPerformanceCounter.Addr(), uintptr(unsafe.Pointer(&s.qpcNow)))
	now := time.Now()
	if failed(hr) {
		return 0, now
	}
	var played uint64
	if hi, lo := bits.Mul64(uint64(s.p.Rate), s.position); hi < s.frequency {
		played, _ = bits.Div64(hi, lo, s.frequency)
	}
	var d time.Duration
	if s.written > played {
		d = time.Duration((s.written-played)*1_000_000/uint64(s.p.Rate)) * time.Microsecond
	}
	// AudioOutputStream::BoundedDelay.
	d = min(d, 10*time.Second)
	f, c := uint64(s.qpcFrequency), uint64(s.qpcNow)
	now100 := c/f*10_000_000 + c%f*10_000_000/f
	return d, now.Add(-time.Duration(int64(now100-s.qpc)) * 100)
}

// wasapiCall calls method i of COM object obj with up to two arguments,
// and is its HRESULT. Unlike comCall and mfCall it allocates nothing, so
// what a and b point to must be in the heap already.
func wasapiCall(obj uintptr, i int, a, b uintptr) uint32 {
	vtbl := (*[64]uintptr)(*(*unsafe.Pointer)(*(*unsafe.Pointer)(unsafe.Pointer(&obj))))
	r, _, _ := syscall.SyscallN(vtbl[i], obj, a, b)
	return uint32(r)
}
