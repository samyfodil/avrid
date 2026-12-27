package host

import (
	"errors"
	"fmt"
	"sync"
	"time"
	"unsafe"

	"github.com/samyfodil/avrid/audio"
)

func audioDevice() audio.Device {
	if loadCA() != nil {
		return nil
	}
	return caDevice{}
}

// caDevice is the default output through a HAL output unit, as Chrome's
// AudioManagerMac plays it with AUHALStream.
type caDevice struct{}

func (caDevice) Preferred() (audio.Params, error) {
	rate, channels, frames, minFrames, maxFrames, err := caPreferred()
	if err != nil {
		return audio.Params{}, err
	}
	return audio.Params{Rate: rate, Channels: channels, Frames: frames, MinFrames: minFrames, MaxFrames: maxFrames}, nil
}

func (caDevice) Open(p audio.Params, r audio.Renderer) (audio.Stream, error) {
	// AudioParameters::IsValid.
	if p.Rate < crMinSampleRate || p.Rate > crMaxSampleRate || p.Channels < 1 || p.Channels > crMaxChannels || p.Frames < 1 || p.Frames > crMaxSampleRate {
		return nil, fmt.Errorf("audio: cannot open a stream of %d channels at %d Hz in %d frames", p.Channels, p.Rate, p.Frames)
	}
	device, err := caDefaultOutput()
	if err != nil {
		return nil, err
	}
	s := &caStream{device: device, p: p, r: r, fifo: make([]float32, p.Frames*p.Channels), fifoPos: p.Frames}
	ca.mu.Lock()
	ca.nextRef++
	s.ref = ca.nextRef
	ca.open[s] = struct{}{}
	ca.mu.Unlock()
	if err := s.configure(); err != nil {
		s.release()
		return nil, err
	}
	ca.streams.Store(s.ref, s)
	for i := range s.listens {
		ca.addListener(s.listens[i].obj, &s.listens[i].addr, ca.listenerProc, s.ref)
	}
	return s, nil
}

// caStream is AUHALStream: a HAL output unit on the default output that
// pulls p.Frames at a time from its renderer, through a FIFO where the
// unit asks for other counts.
type caStream struct {
	ref     uintptr
	device  uint32
	unit    uintptr
	p       audio.Params
	r       audio.Renderer
	latency int64 // microseconds
	listens [2]struct {
		obj  uint32
		addr caAddress
	}

	ctl     sync.Mutex // Start, Stop and Close
	started bool
	closed  bool

	mu      sync.Mutex // held while rendering
	running bool
	failed  bool
	useFifo bool
	fifo    []float32
	fifoPos int
	playout int64
}

// configure is AUHALStream::ConfigureAUHAL, with an interleaved format.
func (s *caStream) configure() error {
	unit, err := newHALUnit(s.device)
	if err != nil {
		return err
	}
	s.unit = unit
	ch := uint32(s.p.Channels)
	format := caStreamFormat{
		sampleRate: float64(s.p.Rate), formatID: auFormatLinearPCM, formatFlags: auFormatFloatPacked,
		bytesPerPacket: 4 * ch, framesPerPacket: 1, bytesPerFrame: 4 * ch, channelsPerFrame: ch, bitsPerChan: 32,
	}
	if st := ca.setProperty(unit, auStreamFormat, auScopeInput, 0, unsafe.Pointer(&format), uint32(unsafe.Sizeof(format))); st != 0 {
		return caError("set stream format", st)
	}
	if err := setBufferSize(s, s.p.Frames); err != nil {
		return err
	}
	cb := auCallback{proc: ca.renderProc, refCon: s.ref}
	if st := ca.setProperty(unit, auRenderCallback, auScopeInput, 0, unsafe.Pointer(&cb), uint32(unsafe.Sizeof(cb))); st != 0 {
		return caError("set render callback", st)
	}
	if st := ca.initialize(unit); st != 0 {
		return caError("AudioUnitInitialize", st)
	}
	s.latency = caHardwareLatency(unit, s.device, s.p.Rate)
	s.listens[0].obj, s.listens[0].addr = s.device, caAddress{caDeviceIsAlive, caScopeGlobal, 0}
	s.listens[1].obj, s.listens[1].addr = caSystemObject, caAddress{caDefaultOutputDevice, caScopeGlobal, 0}
	return nil
}

func (s *caStream) release() {
	if s.unit != 0 {
		disposeUnit(s.unit)
		s.unit = 0
	}
	ca.mu.Lock()
	delete(ca.open, s)
	ca.mu.Unlock()
}

// Start is AUHALStream::Start.
func (s *caStream) Start() error {
	s.ctl.Lock()
	defer s.ctl.Unlock()
	if s.closed {
		return errors.New("audio: stream closed")
	}
	if s.started {
		return nil
	}
	s.mu.Lock()
	failed := s.failed
	s.running = !failed
	s.mu.Unlock()
	if failed {
		return errors.New("audio: stream failed")
	}
	if st := ca.start(s.unit); st != 0 {
		s.mu.Lock()
		s.running = false
		s.mu.Unlock()
		return caError("AudioOutputUnitStart", st)
	}
	s.started = true
	return nil
}

// Stop is AUHALStream::Stop: once the unit stops, a callback still
// running finishes before running is cleared, and the FIFO is dropped.
func (s *caStream) Stop() error {
	s.ctl.Lock()
	defer s.ctl.Unlock()
	return s.stop()
}

func (s *caStream) stop() error {
	if !s.started {
		return nil
	}
	st := ca.stop(s.unit)
	s.mu.Lock()
	s.running = false
	s.useFifo = false
	s.fifoPos = s.p.Frames
	s.mu.Unlock()
	s.started = false
	if st != 0 {
		return caError("AudioOutputUnitStop", st)
	}
	return nil
}

// Close is AUHALStream::Close.
func (s *caStream) Close() error {
	s.ctl.Lock()
	defer s.ctl.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	err := s.stop()
	for i := range s.listens {
		ca.delListener(s.listens[i].obj, &s.listens[i].addr, ca.listenerProc, s.ref)
	}
	// Clearing the render callback keeps a late one from coming in after
	// Stop (crbug.com/737527).
	var cb auCallback
	ca.setProperty(s.unit, auRenderCallback, auScopeInput, 0, unsafe.Pointer(&cb), uint32(unsafe.Sizeof(cb)))
	s.mu.Lock()
	s.failed = true
	s.mu.Unlock()
	ca.streams.Delete(s.ref)
	s.release()
	return err
}

// caRender is the streams' AURenderCallback.
func caRender(refCon uintptr, flags *uint32, ts *caTimeStamp, bus, frames uint32, data *caBufferList) int32 {
	if v, ok := ca.streams.Load(refCon); ok {
		return v.(*caStream).render(ts, int(frames), data)
	}
	silence(data)
	return auErrUninitialized
}

func silence(data *caBufferList) {
	if data == nil {
		return
	}
	bufs := unsafe.Slice(&data.buffers[0], data.count)
	for i := range bufs {
		if bufs[i].data != nil {
			clear(unsafe.Slice((*byte)(bufs[i].data), bufs[i].size))
		}
	}
}

// render is AUHALStream::Render, with AudioPullFifo::Consume where the
// unit asks for other than p.Frames.
func (s *caStream) render(ts *caTimeStamp, frames int, data *caBufferList) int32 {
	ch := s.p.Channels
	if data == nil || data.count != 1 || data.buffers[0].data == nil || int(data.buffers[0].size) < 4*ch*frames {
		silence(data)
		return auErrUninitialized
	}
	out := unsafe.Slice((*float32)(data.buffers[0].data), ch*frames)
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.running || s.failed {
		clear(out)
		return auErrUninitialized
	}
	s.playout = s.playoutTime(ts)
	if frames != s.p.Frames {
		s.useFifo = true
	}
	if !s.useFifo {
		s.provide(out, 0)
		return 0
	}
	for at := 0; at < frames; {
		if s.fifoPos == s.p.Frames {
			s.provide(s.fifo, at)
			s.fifoPos = 0
		}
		n := min(frames-at, s.p.Frames-s.fifoPos)
		copy(out[at*ch:(at+n)*ch], s.fifo[s.fifoPos*ch:(s.fifoPos+n)*ch])
		at += n
		s.fifoPos += n
	}
	return 0
}

// playoutTime is AUHALStream::GetPlayoutTime, in microseconds: when the
// callback's first frame plays, never before now.
func (s *caStream) playoutTime(ts *caTimeStamp) int64 {
	now := caMicros(ca.machTime())
	if ts == nil || ts.flags&caHostTimeValid == 0 {
		return now
	}
	return max(caMicros(ts.hostTime), now) + s.latency
}

// provide is AUHALStream::ProvideInput: dest's first frame plays delay
// frames after the callback's.
func (s *caStream) provide(dest []float32, delay int) {
	playout := s.playout + framesToTime(int64(delay), s.p.Rate)
	now := caMicros(ca.machTime())
	at := time.Now()
	s.r.Render(dest, boundedDelay(playout-now), at)
}

// caListen is the streams' AudioObjectPropertyListenerProc: a device
// that is gone, or a default output that moved to another, fails the
// stream, as AudioManagerMac::HandleDeviceChanges restarts Chrome's.
func caListen(obj, n uint32, addrs *caAddress, refCon uintptr) int32 {
	v, ok := ca.streams.Load(refCon)
	if !ok {
		return 0
	}
	s := v.(*caStream)
	if obj == s.device {
		if alive, st := caGetU32(s.device, caDeviceIsAlive, caScopeGlobal); st != 0 || alive == 0 {
			s.fail(errors.New("audio: the output device went away"))
		}
		return 0
	}
	if d, err := caDefaultOutput(); err != nil || d != s.device {
		s.fail(errors.New("audio: the default output changed"))
	}
	return 0
}

// fail stops the renderer's calls and tells it, off CoreAudio's
// notification thread, so that it may close the stream.
func (s *caStream) fail(err error) {
	s.mu.Lock()
	failed := s.failed
	s.failed = true
	s.mu.Unlock()
	if !failed {
		go s.r.Failed(err)
	}
}
